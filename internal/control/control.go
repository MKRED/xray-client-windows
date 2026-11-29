// Package control — логика службы: настройки, подключение, серверы, подписка.
// Окно управляет ей через ipc; само ядро живёт только здесь.
package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/engine"
	"github.com/mkred/xray-client-windows/internal/links"
	"github.com/mkred/xray-client-windows/internal/logx"
	"github.com/mkred/xray-client-windows/internal/sub"
	"github.com/mkred/xray-client-windows/internal/update"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Типы ответа живут в api.
type (
	Server = api.Server
	Status = api.Status
)

// Controller — единственный владелец ядра.
type Controller struct {
	Version  string
	Elevated bool
	dir      string
	logPath  string

	mu       sync.Mutex
	s        Settings
	e        *engine.Engine
	state    string
	err      string
	profiles []links.Profile // последний известный список (для окна, когда ядро выключено)
	pings    map[string]int  // по ключу профиля, чтобы не терять после обновления подписки
	subAt    time.Time
	subErr   string
	stop     chan struct{}

	// Обновление программы
	InstallDir string       // папка с exe; пусто — обновление выключено
	UpdateAPI  string       // список релизов (для тестов)
	Restart    func() error // перезапуск службы после подмены файлов
	upd        api.Update
	rel        *update.Release
	staged     string // распакованная новая версия, ждёт «Обновить»
}

// New читает настройки из dir/settings.json. Лог ожидается в dir/logs/app.log.
func New(dir, version string, elevated bool) *Controller {
	c := &Controller{Version: version, Elevated: elevated, dir: dir,
		logPath: filepath.Join(dir, "logs", "app.log"), state: "off", pings: map[string]int{}, stop: make(chan struct{}),
		UpdateAPI: update.DefaultAPI, upd: api.Update{State: "idle"}}
	s, err := loadSettings(c.settingsPath())
	if err != nil {
		slog.Error("настройки не прочитаны, использую стандартные", "err", err)
	}
	c.s = s
	logx.SetVerbose(s.Verbose)
	return c
}

func (c *Controller) settingsPath() string { return filepath.Join(c.dir, "settings.json") }

// Run — фоновые задачи: автоподключение и автообновление подписки. Блокирует до Close.
func (c *Controller) Run() {
	c.mu.Lock()
	auto := c.s.AutoConnect
	c.mu.Unlock()
	if auto {
		if err := c.Connect(context.Background()); err != nil {
			slog.Error("автоподключение", "err", err)
		}
	} else {
		go c.refreshList()
	}
	if c.InstallDir != "" {
		update.Cleanup(c.InstallDir)
		os.RemoveAll(filepath.Join(c.dir, "update")) // скачанное до перезапуска службы
		go c.CheckUpdate(context.Background())
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-c.stop:
			return
		case <-t.C:
			c.mu.Lock()
			due := c.InstallDir != "" && !c.busyUpdate() && time.Since(c.upd.CheckedAt) >= 6*time.Hour
			c.mu.Unlock()
			if due {
				go c.CheckUpdate(context.Background())
			}
			c.mu.Lock()
			h, at, on := c.s.SubUpdateHours, c.subAt, c.e != nil
			hasSub := c.s.Subscription != ""
			c.mu.Unlock()
			if on && hasSub && h > 0 && time.Since(at) >= time.Duration(h)*time.Hour {
				if _, err := c.RefreshSubscription(context.Background()); err != nil {
					slog.Warn("автообновление подписки", "err", err)
				}
			}
		}
	}
}

// refreshList загружает серверы для показа, не запуская ядро.
func (c *Controller) refreshList() {
	c.mu.Lock()
	s := c.s
	c.mu.Unlock()
	if s.Subscription == "" && len(s.Links) == 0 {
		return
	}
	p, err := sub.Collect(context.Background(), s.Subscription, s.Links)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.subErr = err.Error()
		return
	}
	c.profiles, c.subAt, c.subErr = p, time.Now(), ""
}

// Close останавливает ядро и фоновые задачи.
func (c *Controller) Close() {
	select {
	case <-c.stop:
	default:
		close(c.stop)
	}
	c.Disconnect()
}

// Connect запускает ядро; если уже запущено — ничего не делает.
func (c *Controller) Connect(ctx context.Context) error {
	c.mu.Lock()
	if c.e != nil || c.state == "connecting" {
		c.mu.Unlock()
		return nil
	}
	s := c.s
	if s.Tun && !c.Elevated {
		defer c.mu.Unlock()
		return c.failLocked(errors.New("для TUN нужны права администратора"))
	}
	c.state, c.err = "connecting", ""
	c.mu.Unlock()

	// подписку качаем без блокировки, чтобы окно видело «Подключение…»
	profiles, err := sub.Collect(ctx, s.Subscription, s.Links)

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != "connecting" {
		return errors.New("подключение отменено")
	}
	if err != nil {
		if len(c.profiles) == 0 {
			return c.failLocked(err)
		}
		// подписка недоступна — работаем с последним известным списком
		slog.Warn("подписка недоступна, использую прошлый список", "err", err)
		c.subErr = err.Error()
		profiles = c.profiles
	} else {
		c.subAt, c.subErr = time.Now(), ""
	}
	if len(profiles) == 0 {
		return c.failLocked(errors.New("нет серверов: добавьте подписку или ссылку"))
	}
	c.profiles = profiles
	s = c.s
	o := xconf.Options{Tun: s.Tun, ProxyPort: s.ProxyPort, Verbose: s.Verbose,
		Split: s.Split, Apps: s.Apps, BlockQuic: s.BlockQuic}
	start := time.Now()
	e, err := engine.Start(o, profiles)
	if err != nil {
		if s.Tun && strings.Contains(err.Error(), "failed to start proxy") {
			slog.Error("TUN не создан", "err", err)
			return c.failLocked(errors.New("Windows не смог создать сетевой адаптер TUN. Перезагрузите компьютер; если не поможет, выключите TUN в настройках и пришлите лог"))
		}
		return c.failLocked(err)
	}
	logx.CaptureXray()
	c.e, c.state = e, "on"
	if tag := c.tagByKeyLocked(s.Selected); tag != "" {
		e.Use(tag)
	}
	slog.Info("ядро запущено", "servers", len(profiles), "tun", s.Tun, "proxy", s.ProxyPort,
		"split", s.Split, "apps", strings.Join(s.Apps, ","), "took", logx.Since(start))
	slog.Info("текущий сервер", "server", c.nameLocked(e.Current()))
	return nil
}

func (c *Controller) failLocked(err error) error {
	c.state, c.err = "error", err.Error()
	slog.Error("подключение", "err", err)
	return err
}

// Disconnect останавливает ядро.
func (c *Controller) Disconnect() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopLocked()
	c.state, c.err = "off", ""
}

func (c *Controller) stopLocked() {
	if c.e == nil {
		return
	}
	c.e.Close()
	c.e = nil
	slog.Info("ядро остановлено")
}

func (c *Controller) tagByKeyLocked(key string) string {
	if key == "" || c.e == nil {
		return ""
	}
	for _, t := range c.e.Tags() {
		if p, ok := c.e.Profile(t); ok && p.Key() == key {
			return t
		}
	}
	return ""
}

func (c *Controller) nameLocked(tag string) string {
	if c.e == nil {
		return tag
	}
	if p, ok := c.e.Profile(tag); ok {
		return p.Name
	}
	return tag
}

// Use переключает новые соединения на сервер. Открытые соединения и TUN не трогаются.
// Без запущенного ядра просто запоминает выбор.
func (c *Controller) Use(tag string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.e == nil {
		key, ok := c.offlineKeyLocked(tag)
		if !ok {
			return fmt.Errorf("нет сервера %s", tag)
		}
		c.s.Selected = key
		return saveSettings(c.settingsPath(), c.s)
	}
	p, ok := c.e.Profile(tag)
	if !ok {
		return fmt.Errorf("нет сервера %s", tag)
	}
	from := c.e.Current()
	if err := c.e.Use(tag); err != nil {
		return err
	}
	slog.Info("переключение: новые соединения идут через другой сервер, открытые и TUN не тронуты",
		"from", c.nameLocked(from), "to", p.Name)
	c.s.Selected = p.Key()
	return saveSettings(c.settingsPath(), c.s)
}

// offlineTag — тег сервера в списке при выключенном ядре: off-N по порядку.
func offlineTag(i int) string { return fmt.Sprintf("off-%d", i+1) }

func (c *Controller) offlineKeyLocked(tag string) (string, bool) {
	for i, p := range c.profiles {
		if offlineTag(i) == tag {
			return p.Key(), true
		}
	}
	return "", false
}

// SetSplit меняет раздельное туннелирование без переподключения.
func (c *Controller) SetSplit(mode xconf.SplitMode, apps []string) error {
	switch mode {
	case xconf.SplitAll, xconf.SplitOnly, xconf.SplitExcept:
	default:
		return fmt.Errorf("неизвестный режим %q", mode)
	}
	apps = cleanApps(apps)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.e != nil {
		if err := c.e.SetSplit(mode, apps); err != nil {
			return err
		}
		slog.Info("раздельное туннелирование изменено без переподключения", "mode", mode, "apps", strings.Join(apps, ","))
	}
	c.s.Split, c.s.Apps = mode, apps
	return saveSettings(c.settingsPath(), c.s)
}

func cleanApps(in []string) []string {
	var out []string
	for _, a := range in {
		a = strings.ToLower(strings.TrimSpace(a))
		if a != "" && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// RefreshSubscription перечитывает подписку и меняет список серверов без перезапуска.
func (c *Controller) RefreshSubscription(ctx context.Context) (engine.Diff, error) {
	c.mu.Lock()
	s := c.s
	c.mu.Unlock()
	profiles, err := sub.Collect(ctx, s.Subscription, s.Links)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.subErr = err.Error()
		return engine.Diff{}, err
	}
	c.subAt, c.subErr = time.Now(), ""
	if len(profiles) == 0 {
		return engine.Diff{}, errors.New("в подписке нет серверов, список не изменён")
	}
	c.profiles = profiles
	if c.e == nil {
		return engine.Diff{Added: len(profiles)}, nil
	}
	d, err := c.e.SyncServers(profiles)
	if err != nil {
		return d, err
	}
	slog.Info("подписка обновлена без перезапуска", "added", d.Added, "removed", d.Removed, "kept", d.Kept,
		"current", c.nameLocked(c.e.Current()))
	return d, nil
}

// Ping проверяет задержку всех серверов через запущенное ядро.
func (c *Controller) Ping(ctx context.Context) error {
	c.mu.Lock()
	e := c.e
	c.mu.Unlock()
	if e == nil {
		return errors.New("сначала подключитесь: проверка идёт через ядро")
	}
	tags := e.Tags()
	var wg sync.WaitGroup
	res := make([]int, len(tags))
	for i, t := range tags {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			d, err := e.Ping(ctx, t)
			if err != nil {
				res[i] = -1
				slog.Debug("пинг", "tag", t, "err", err)
				return
			}
			res[i] = max(1, int(d.Milliseconds()))
		}()
	}
	wg.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, t := range tags {
		if p, ok := e.Profile(t); ok {
			c.pings[p.Key()] = res[i]
		}
	}
	return nil
}

// Status — снимок состояния.
func (c *Controller) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := Status{Version: c.Version, State: c.state, Error: c.err, SubAt: c.subAt, SubError: c.subErr,
		Settings: c.s, Elevated: c.Elevated, Update: c.upd}
	if c.e == nil {
		for i, p := range c.profiles {
			srv := server(offlineTag(i), p, c.pings[p.Key()])
			if p.Key() == c.s.Selected {
				st.Current = srv.Tag
			}
			st.Servers = append(st.Servers, srv)
		}
		if st.Current == "" && len(st.Servers) > 0 {
			st.Current = st.Servers[0].Tag
		}
		return st
	}
	st.UptimeSec = int64(c.e.Uptime().Seconds())
	st.Current = c.e.Current()
	for _, t := range c.e.Tags() {
		p, _ := c.e.Profile(t)
		srv := server(t, p, c.pings[p.Key()])
		srv.Up, srv.Down = c.e.Traffic(t)
		st.Up += srv.Up
		st.Down += srv.Down
		st.Servers = append(st.Servers, srv)
	}
	return st
}

func server(tag string, p links.Profile, ping int) Server {
	return Server{Tag: tag, Name: p.Name, Protocol: string(p.Protocol), Network: p.Network, Security: p.Security,
		Address: p.Address, PingMs: ping}
}

// SaveSettings сохраняет настройки и применяет их. Список программ и подписка
// применяются на лету; TUN, порт, QUIC и подробный лог — перезапуском ядра.
func (c *Controller) SaveSettings(ctx context.Context, n Settings) (restarted bool, err error) {
	n.Normalize()
	n.Apps = cleanApps(n.Apps)
	c.mu.Lock()
	old := c.s
	n.Selected = old.Selected
	c.s = n
	if err := saveSettings(c.settingsPath(), n); err != nil {
		c.mu.Unlock()
		return false, err
	}
	logx.SetVerbose(n.Verbose)
	slog.Info("настройки сохранены")
	on := c.e != nil
	if on && needsRestart(old, n) {
		slog.Info("перезапуск ядра: изменились TUN, порт или параметры ядра")
		c.stopLocked()
		c.state = "off"
		c.mu.Unlock()
		return true, c.Connect(ctx)
	}
	c.mu.Unlock()
	if old.Split != n.Split || !slices.Equal(old.Apps, n.Apps) {
		if err := c.SetSplit(n.Split, n.Apps); err != nil {
			return false, err
		}
	}
	if old.Subscription != n.Subscription || !slices.Equal(old.Links, n.Links) {
		if on {
			_, err = c.RefreshSubscription(ctx)
		} else {
			go c.refreshList()
		}
	}
	return false, err
}

// Logs — последние n строк лога (не больше 2000).
func (c *Controller) Logs(n int) ([]string, error) {
	if n <= 0 || n > 2000 {
		n = 500
	}
	raw, err := os.ReadFile(c.logPath)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines, nil
}

// LogDir — папка логов, чтобы окно могло открыть её в проводнике.
func (c *Controller) LogDir() string { return filepath.Dir(c.logPath) }

// Handle — диспетчер методов для ipc.
func (c *Controller) Handle(ctx context.Context, method string, params json.RawMessage) (any, error) {
	switch method {
	case "status":
		return c.Status(), nil
	case "connect":
		return nil, c.Connect(ctx)
	case "disconnect":
		c.Disconnect()
		return nil, nil
	case "use":
		var p struct{ Tag string }
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, c.Use(p.Tag)
	case "split":
		var p struct {
			Mode xconf.SplitMode
			Apps []string
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, c.SetSplit(p.Mode, p.Apps)
	case "ping":
		return nil, c.Ping(ctx)
	case "refresh":
		return c.RefreshSubscription(ctx)
	case "saveSettings":
		var s Settings
		if err := json.Unmarshal(params, &s); err != nil {
			return nil, err
		}
		restarted, err := c.SaveSettings(ctx, s)
		return map[string]bool{"restarted": restarted}, err
	case "logs":
		var p struct{ N int }
		if len(params) > 0 {
			json.Unmarshal(params, &p)
		}
		return c.Logs(p.N)
	case "logDir":
		return c.LogDir(), nil
	case "checkUpdate":
		c.CheckUpdate(ctx)
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.upd.State == "error" {
			return nil, errors.New(c.upd.Error)
		}
		return c.upd, nil
	case "applyUpdate":
		return nil, c.ApplyUpdate(ctx)
	case "dismissUpdate":
		c.DismissUpdate()
		return nil, nil
	}
	return nil, fmt.Errorf("неизвестный метод %q", method)
}

// CheckUpdate ищет новую версию на GitHub и, если она есть, сразу скачивает
// её в фоне. Ставится она только по кнопке «Обновить» (ApplyUpdate).
func (c *Controller) CheckUpdate(ctx context.Context) {
	c.mu.Lock()
	if c.InstallDir == "" || c.busyUpdate() {
		c.mu.Unlock()
		return
	}
	prev := c.upd
	c.upd.State, c.upd.Error = "checking", ""
	api_, cur := c.UpdateAPI, c.Version
	c.mu.Unlock()

	r, err := update.Latest(ctx, api_, cur)

	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	switch {
	case err != nil:
		if prev.State == "ready" { // уже скачанное не теряем из-за сбоя сети
			c.upd = prev
		} else {
			c.upd.State, c.upd.Error = "error", err.Error()
		}
		c.upd.CheckedAt = now
		slog.Warn("проверка обновлений", "err", err)
	case r == nil:
		c.upd = api.Update{State: "idle", CheckedAt: now}
		c.rel, c.staged = nil, ""
	case prev.State == "ready" && prev.Version == r.Version && c.staged != "":
		c.upd = prev
		c.upd.CheckedAt = now
	default:
		if c.rel == nil || c.rel.Version != r.Version {
			slog.Info("найдено обновление", "version", r.Version)
		}
		dismissed := prev.Dismissed && prev.Version == r.Version
		c.rel, c.staged = r, ""
		c.upd = api.Update{State: "downloading", Stage: "download", Version: r.Version, Notes: r.Notes, Page: r.Page,
			Dismissed: dismissed, CheckedAt: now}
		go c.download(r)
	}
}

// busyUpdate: идёт проверка, скачивание или установка. Вызывать под c.mu.
func (c *Controller) busyUpdate() bool {
	switch c.upd.State {
	case "checking", "downloading", "installing":
		return true
	}
	return false
}

func (c *Controller) setStage(stage string, pct int) {
	c.mu.Lock()
	c.upd.Stage, c.upd.Progress = stage, pct
	c.mu.Unlock()
}

func (c *Controller) download(r *update.Release) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	slog.Info("обновление: скачиваю", "version", r.Version)
	start := time.Now()
	staged, err := update.Download(ctx, r, filepath.Join(c.dir, "update"), c.setStage)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.upd.State, c.upd.Stage, c.upd.Progress, c.upd.Error = "error", "", 0, err.Error()
		slog.Error("обновление: скачивание", "version", r.Version, "err", err)
		return
	}
	c.staged = staged
	c.upd.State, c.upd.Stage, c.upd.Progress = "ready", "", 100
	slog.Info("обновление скачано, ждёт подтверждения", "version", r.Version, "took", logx.Since(start))
}

// DismissUpdate прячет предложение обновиться до следующей версии
// (или до перезапуска службы). Скачанные файлы остаются, кнопка есть в настройках.
func (c *Controller) DismissUpdate() {
	c.mu.Lock()
	c.upd.Dismissed = true
	c.mu.Unlock()
}

// ApplyUpdate ставит скачанную версию в фоне и сразу возвращается;
// ход виден в Status().Update (stage). VPN на время перезапуска отключается.
func (c *Controller) ApplyUpdate(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.upd.State != "ready" || c.staged == "" {
		return errors.New("обновление ещё не скачано")
	}
	c.upd.State, c.upd.Stage, c.upd.Error = "installing", "install", ""
	go c.install(c.rel.Version, c.staged)
	return nil
}

func (c *Controller) install(version, staged string) {
	fail := func(err error) {
		c.mu.Lock()
		c.upd.State, c.upd.Stage, c.upd.Error = "ready", "", err.Error()
		c.mu.Unlock()
		slog.Error("обновление", "version", version, "err", err)
	}
	if err := update.Install(staged, c.InstallDir); err != nil {
		fail(err)
		return
	}
	slog.Info("обновление: файлы заменены, перезапускаю службу", "version", version)
	c.setStage("restart", 100)
	if c.Restart == nil {
		fail(errors.New("перезапуск службы недоступен"))
		return
	}
	if err := c.Restart(); err != nil {
		fail(fmt.Errorf("перезапуск службы: %w", err))
	}
}
