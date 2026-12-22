// Package control — логика службы: настройки, подключение, серверы, подписка.
// Окно управляет ей через ipc; само ядро живёт только здесь.
package control

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/engine"
	"github.com/mkred/xray-client-windows/internal/geo"
	"github.com/mkred/xray-client-windows/internal/lanroute"
	"github.com/mkred/xray-client-windows/internal/links"
	"github.com/mkred/xray-client-windows/internal/logx"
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
	started  time.Time // запуск службы
	logPath  string

	mu    sync.Mutex
	s     Settings
	e     *engine.Engine
	state string
	err   string
	lists map[string][]links.Profile // серверы подписок по id подписки (кэш в servers.json)
	tried map[string]time.Time       // последняя попытка обновить подписку

	refreshSeq uint64
	refreshing map[string]uint64 // номер последнего запроса каждой подписки
	// Без сети (offline.go): когда повторить подписку и с каким шагом
	retryAt   map[string]time.Time
	retryStep map[string]time.Duration
	updStep   time.Duration  // то же для проверки обновлений
	pings     map[string]int // по ключу профиля, чтобы не терять после обновления подписки
	stop      chan struct{}

	// Автовыбор сервера
	mon      chan struct{}   // останавливает фоновую проверку текущего ядра
	selMu    sync.Mutex      // один выбор сервера за раз
	selGen   uint64          // версия правил выбора под mu, включая смену режима
	checking int             // сколько проверок всех серверов идёт сейчас
	probing  map[string]bool // ключи серверов, которых ещё ждёт проверка по кнопке «Пинг»
	sw       *api.Switch
	geo      api.Geo
	geoTried time.Time

	// «Приоритет» и маршруты: блок выше, который ждёт подтверждения (ключ "" — «Приоритет»,
	// иначе id маршрута)
	pends      map[string]pend
	stats      map[string][]pingBucket                    // проверки по часам, по id сервера
	hist       history                                    // остальная статистика (stats.go)
	pending    map[*api.ConnectionCount][]*engine.Closure // завершения в истории переключений
	smp        *sampler                                   // скорость и трафик текущего подключения
	saveMu     sync.Mutex                                 // сериализует запись stats.json через один временный файл
	statsDirty bool                                       // есть несохранённая статистика

	// «Качество» (quality.go)
	run   *speedRun       // идущий тест скорости
	auto  *api.AutoStatus // что сейчас говорит автопроверка
	acWin [][2]int64      // трафик текущего сервера по секундам: [загрузка, отдача]
	acTag string          // чей это трафик

	// Обновление программы
	// Installer ставит скачанный .msi (установщик Windows). Он останавливает эту службу
	// и запускает новую, так что при успехе не возвращается. nil — обновление выключено.
	Installer  func(msi string) error
	UpdateAPI  string // список релизов (для тестов)
	upd        api.Update
	rel        *update.Release
	dlCancel   context.CancelFunc // останавливает идущее скачивание обновления
	staged     string             // скачанный установщик, ждёт «Обновить»
	badVersion string             // версия, которая не запустилась и была откачена
}

// New читает настройки из dir/settings.json. Лог ожидается в dir/logs/app.log.
func New(dir, version string, elevated bool) *Controller {
	c := &Controller{Version: version, Elevated: elevated, dir: dir, started: time.Now(),
		logPath: filepath.Join(dir, "logs", "app.log"), state: "off", pings: map[string]int{},
		pends: map[string]pend{}, lists: map[string][]links.Profile{}, tried: map[string]time.Time{}, refreshing: map[string]uint64{},
		retryAt: map[string]time.Time{}, retryStep: map[string]time.Duration{}, stats: map[string][]pingBucket{}, stop: make(chan struct{}),
		UpdateAPI: update.DefaultAPI, upd: api.Update{State: "idle"}}
	// Ядро ищет ext:-файлы (базы российских сайтов) здесь
	os.Setenv("XRAY_LOCATION_ASSET", dir)
	s, err := loadSettings(c.settingsPath())
	if err != nil {
		slog.Error("настройки не прочитаны, использую стандартные", "err", err)
	}
	c.s = s
	update.Dial = c.updateDial
	c.loadCache()
	c.loadStats()
	if f := update.ReadFailed(dir); f != nil {
		c.badVersion = f.To
		c.upd.Failed = fmt.Sprintf("v%s не установилась, осталась v%s: %s", f.To, f.From, f.Reason)
		slog.Error("обновление откачено", "to", f.To, "from", f.From, "reason", f.Reason)
	}
	if s.LegacyMigrated {
		slog.Info("настройки перенесены: подписка и ссылки стали источниками")
		c.saveLocked()
	}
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
		go c.refreshMissing(context.Background())
	}
	if c.Installer != nil {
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
			// Отменённое скачивание само не возобновляется: только по кнопке «Проверить»
			due := c.Installer != nil && !c.busyUpdate() && c.upd.State != "cancelled" && time.Since(c.upd.CheckedAt) >= 6*time.Hour
			c.mu.Unlock()
			if due {
				go c.CheckUpdate(context.Background())
			}
			c.refreshDue()
			c.mu.Lock()
			c.trimStatsLocked(time.Now())
			dirty := c.statsDirty
			c.mu.Unlock()
			if dirty {
				c.saveStats()
			}
			if c.geoDue() {
				go c.UpdateGeo(context.Background())
			}
		}
	}
}

// Close останавливает ядро и фоновые задачи.
func (c *Controller) Close() {
	select {
	case <-c.stop:
	default:
		close(c.stop)
	}
	c.Disconnect()
	c.saveStats()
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

	// Серверы берём из кэша; качаем (без блокировки, чтобы окно видело «Подключение…»)
	// только подписки, у которых списка ещё нет. Остальные обновятся по расписанию.
	c.refreshMissing(ctx)

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != "connecting" {
		return errors.New("подключение отменено")
	}
	profiles := c.usableLocked()
	if len(profiles) == 0 && c.s.Mode != api.ModePriority {
		msg := "нет серверов: добавьте подписку или сервер во вкладке «Источники»"
		for _, sb := range c.s.Subscriptions {
			if sb.Error != "" {
				msg = "нет серверов: подписка «" + sb.Name + "» не загрузилась: " + sb.Error
				break
			}
		}
		return c.failLocked(errors.New(msg))
	}
	s = c.s
	port, user, pass := s.LocalProxy()
	o := xconf.Options{Tun: s.Tun, ProxyPort: port, ProxyUser: user, ProxyPass: pass, Verbose: s.Verbose,
		Split: s.Split, Apps: s.Apps, BlockQuic: s.BlockQuic, BypassRu: s.BypassRu && geo.Have(c.dir), Routes: c.routesLocked()}
	start := time.Now()
	tags := map[string]string{}
	for i, p := range profiles {
		tags[p.ID()] = xconf.ServerTag(i + 1)
		if p.Key() == s.Selected {
			tags[s.Selected] = xconf.ServerTag(i + 1)
		}
	}
	targets := c.routeTargetsLocked(nil, tags)
	if tag := tags[s.Selected]; tag != "" && s.Mode != api.ModeRoutes {
		targets = map[string]string{xconf.BalancerTag: tag}
	}
	if s.Mode == api.ModePriority {
		target := cmp.Or(tags[c.priorityReplacementLocked()], fallbackTarget(s.PriorityFallback))
		targets = map[string]string{xconf.BalancerTag: target}
	}
	e, err := engine.StartWithRoutes(o, profiles, targets)
	if err != nil {
		if s.Tun && strings.Contains(err.Error(), "failed to start proxy") {
			slog.Error("TUN не создан", "err", err)
			return c.failLocked(errors.New("Windows не смог создать сетевой адаптер TUN. Перезагрузите компьютер; если не поможет, выключите TUN в настройках и пришлите лог"))
		}
		return c.failLocked(err)
	}
	logx.CaptureXray()
	c.e, c.state = e, "on"
	if s.Tun {
		c.setLanLocked(s.LanDirect)
	}

	started := slog.With("servers", len(profiles), "tun", s.Tun, "proxy", port, "proxyAuth", user != "",
		"mode", s.Mode, "bypassRu", o.BypassRu, "took", logx.Since(start))
	var to string
	if s.Mode == api.ModeRoutes {
		to = c.routeSummaryLocked()
		started.Info("ядро запущено", "routes", to)
	} else {
		to = c.targetNameLocked(e.Current())
		started.Info("ядро запущено", "split", s.Split, "apps", strings.Join(s.Apps, ","))
		slog.Info("текущий сервер", "server", to)
	}
	c.recordSwitchLocked(api.SwitchEvent{At: time.Now(), To: to, Kind: api.SwitchConnect, Reason: "подключение"})
	if s.BypassRu && !o.BypassRu {
		// Баз нет (первый запуск или удалены): качаем и включаем обход на ходу
		go func() {
			if c.UpdateGeo(context.Background()) != nil {
				return
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.e == e && c.s.BypassRu {
				if err := e.SetBypassRu(true); err != nil {
					slog.Warn("обход российских сайтов не включён", "err", err)
				}
			}
		}()
	}
	c.startMonitorLocked(e)
	return nil
}

// setLanLocked снимает маршруты частных сетей с TUN (direct) или ставит их обратно.
// Ошибка не мешает работе VPN, поэтому только пишется в лог.
// applyInputsLocked меняет входы ядра на ходу: блокировку QUIC, порт прокси, включение TUN.
// Ядро не перезапускается, соединения через локальный прокси (PuTTY) живут.
func (c *Controller) applyInputsLocked(old, n Settings) error {
	e := c.e
	if old.BlockQuic != n.BlockQuic {
		if err := e.SetBlockQuic(n.BlockQuic); err != nil {
			return fmt.Errorf("блокировка QUIC: %w", err)
		}
		slog.Info("блокировка QUIC на ходу", "on", n.BlockQuic)
	}
	op, ou, opw := old.LocalProxy()
	np, nu, npw := n.LocalProxy()
	if op != np || ou != nu || opw != npw {
		if err := e.SetLocal(np, nu, npw); err != nil {
			return fmt.Errorf("локальный прокси: %w", err)
		}
		slog.Info("локальный прокси на ходу", "from", op, "to", np, "auth", nu != "")
	}
	if old.Tun && !n.Tun {
		// Выключение TUN — перезапуском: на ходу ядро осталось бы привязанным к последнему
		// адаптеру (autoOutboundsInterface не снимается) и не заметило бы смену сети
		return errors.New("TUN выключается перезапуском ядра")
	}
	if old.Tun != n.Tun {
		if n.Tun && !c.Elevated {
			return errors.New("для TUN нужны права администратора")
		}
		start := time.Now()
		if err := e.SetTun(n.Tun); err != nil {
			return fmt.Errorf("TUN: %w", err)
		}
		if n.Tun {
			c.setLanLocked(n.LanDirect)
		}
		slog.Info("TUN на ходу, локальный прокси не тронут", "on", n.Tun, "took", logx.Since(start))
	}
	return nil
}

func (c *Controller) setLanLocked(direct bool) {
	if err := lanroute.Set(xconf.TunName, !direct); err != nil {
		slog.Warn("маршруты локальной сети не изменены", "direct", direct, "err", err)
		return
	}
	slog.Info("локальная сеть мимо VPN", "on", direct)
}

func (c *Controller) failLocked(err error) error {
	c.state, c.err = "error", err.Error()
	slog.Error("подключение", "err", err)
	return err
}

// Disconnect останавливает ядро.
func (c *Controller) Disconnect() {
	c.mu.Lock()
	was := c.e != nil
	c.stopLocked()
	// Ядро уже остановлено. Даём последним Dispatch вернуть управление
	// до сохранения, не задерживая другие команды или сам переход.
	var pending []*engine.Closure
	for _, batch := range c.pending {
		pending = append(pending, batch...)
	}
	c.state, c.err = "off", ""
	c.mu.Unlock()
	if was {
		if len(pending) > 0 {
			timeout := time.NewTimer(250 * time.Millisecond)
			defer timeout.Stop()
		wait:
			for _, r := range pending {
				if r == nil {
					continue
				}
				select {
				case <-r.Done():
				case <-timeout.C:
					break wait
				}
			}
		}
		c.saveStats()
	}
}

func (c *Controller) stopLocked() {
	if c.e == nil {
		return
	}
	close(c.mon)
	c.sw, c.auto = nil, nil
	if c.run != nil {
		c.run.cancel()
		c.run = nil
	}
	c.collectTrafficLocked(time.Now(), false)
	c.e.Close()
	c.e = nil
	slog.Info("ядро остановлено")
}

// tagByIDLocked — тег сервера в ядре. До 0.2.3 выбор хранился как Key, его тоже узнаём.
func (c *Controller) tagByIDLocked(id string) string {
	if id == "" || c.e == nil {
		return ""
	}
	for _, t := range c.e.Tags() {
		if p, ok := c.e.Profile(t); ok && (p.ID() == id || p.Key() == id) {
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

// Use меняет сервер без пересоздания TUN. При смене цели старые соединения закрываются.
// Без запущенного ядра просто запоминает выбор.
func (c *Controller) Use(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var found *entry
	for _, e := range c.entriesLocked() {
		if e.p.ID() == id {
			found = &e
			break
		}
	}
	if found == nil {
		return errors.New("сервер не найден")
	}
	if found.off != "" {
		return errors.New("сервер выключен; включите его во вкладке «Источники»")
	}
	// При выходе из «Маршрутов» назначаем общую цель до снятия правил.
	tag := ""
	if c.e != nil {
		tag = c.tagByIDLocked(id)
		if tag == "" {
			return errors.New("сервер ещё не в ядре, попробуйте через секунду")
		}
	}
	if err := c.changeModeLocked(api.ModeManual, tag, api.SwitchManual, "выбран вручную"); err != nil {
		return err
	}
	c.s.Selected = id
	return c.saveLocked()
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
		if c.s.Mode == api.ModeRoutes {
			slog.Info("параметры раздельного туннелирования изменены, в режиме «Маршруты» они не действуют", "mode", mode)
		} else {
			slog.Info("раздельное туннелирование изменено без переподключения", "mode", mode, "apps", strings.Join(apps, ","))
		}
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

// Ping проверяет задержку всех серверов через запущенное ядро.
func (c *Controller) Ping(ctx context.Context) error { return c.PingSome(ctx, "", "") }

// PingSome проверяет пинг: sub — только серверы этой подписки (страница подписки),
// id — только этот сервер (страница сервера), оба пустые — все серверы.
func (c *Controller) PingSome(ctx context.Context, sub, id string) error {
	run, err := c.startPing(sub, id)
	if err != nil {
		return err
	}
	run()
	return nil
}

// startPing отмечает серверы как проверяемые и возвращает саму проверку. Окно вызывает
// её в фоне: ответ уходит сразу, а пинги приходят в статус по одному, пока идёт проверка.
// Иначе канал окна со службой занят до конца проверки и статус не обновляется.
func (c *Controller) startPing(sub, id string) (func(), error) {
	c.mu.Lock()
	e := c.e
	c.mu.Unlock()
	if e == nil {
		return nil, errors.New("сначала подключитесь: проверка идёт через ядро")
	}
	// Окно показывает значок проверки у каждого сервера, пока до него не дошла очередь.
	// Только для проверки по кнопке: фоновые раз в 30 с не мигают значками.
	c.mu.Lock()
	tags := e.Tags()
	if sub != "" || id != "" {
		want := map[string]bool{}
		for _, en := range c.entriesLocked() {
			if en.off == "" && (id != "" && en.p.ID() == id || id == "" && en.source == sub) {
				want[en.p.Key()] = true
			}
		}
		tags = slices.DeleteFunc(tags, func(t string) bool {
			p, ok := e.Profile(t)
			return !ok || !want[p.Key()]
		})
	}
	var keys []string
	if c.probing == nil {
		c.probing = map[string]bool{}
	}
	for _, t := range tags {
		if p, ok := e.Profile(t); ok {
			c.probing[p.Key()] = true
			keys = append(keys, p.Key())
		}
	}
	c.mu.Unlock()
	return func() {
		defer func() {
			c.mu.Lock()
			for _, k := range keys {
				delete(c.probing, k)
			}
			c.mu.Unlock()
		}()
		c.measureAll(e, tags)
	}, nil
}

// Status — снимок состояния.
func (c *Controller) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := Status{Version: c.Version, State: c.state, Error: c.err, Settings: c.s, Elevated: c.Elevated, Update: c.upd,
		Servers: []Server{}, Checking: c.checking > 0, Switch: c.sw, Geo: c.geo, Auto: c.auto,
		Service: api.Service{StartedAt: c.started, DataDir: c.dir}}
	// Обновление подписки меняет метаданные на месте, пока окно читает предыдущий снимок.
	st.Settings.Subscriptions = slices.Clone(c.s.Subscriptions)
	if r := c.run; r != nil {
		sr := r.SpeedRun
		st.Speed = &sr
	}
	now := time.Now()
	traffic := map[string][2]int64{} // по id
	if c.e != nil {
		st.UptimeSec = int64(c.e.Uptime().Seconds())
		for _, t := range c.e.Tags() {
			p, _ := c.e.Profile(t)
			up, down := c.e.Traffic(t)
			traffic[p.ID()] = [2]int64{up, down}
			st.Up += up
			st.Down += down
			if t == c.e.Current() {
				st.Current = p.ID()
			}
		}
	}
	firstOn := ""
	for _, e := range c.entriesLocked() {
		ping := c.pings[e.p.Key()]
		srv := server(e, ping)
		srv.Up, srv.Down = traffic[srv.ID][0], traffic[srv.ID][1]
		srv.Q = c.qualityLocked(srv.ID, ping, now)
		srv.NoSpeed = !c.speedAllowedLocked(e.source)
		srv.Checking = c.probing[e.p.Key()]
		st.Servers = append(st.Servers, srv)
		if e.off == "" && firstOn == "" {
			firstOn = srv.ID
		}
		if c.e == nil && e.off == "" && (srv.ID == c.s.Selected || e.p.Key() == c.s.Selected) {
			st.Current = srv.ID
		}
	}
	if c.s.Mode == api.ModePriority {
		// Во время отказа не показываем произвольный сервер как действующий.
		if c.e == nil {
			st.Current = ""
		} else if st.Current == "" {
			st.PriorityFallback = c.e.Current()
		}
	} else if st.Current == "" {
		st.Current = firstOn
	}
	cur := ""
	if c.e != nil {
		cur = st.Current
	}
	st.Blocks = c.blockStatesLocked(cur)
	st.Routes = c.routeStatesLocked()
	pool := c.poolLocked()
	ids := make([]string, len(pool))
	for i, p := range pool {
		ids[i] = p.id
	}
	st.Stable = c.mostStableLocked(ids, len(ids), time.Now())
	return st
}

func server(e entry, ping int) Server {
	p := e.p
	return Server{ID: p.ID(), Source: e.source, Off: e.off, Name: p.Name, Protocol: string(p.Protocol),
		Network: p.Network, Security: p.Security, Address: p.Address, Port: p.Port, SNI: p.SNI,
		Finger: p.Fingerprint, Path: cmp.Or(p.Path, p.ServiceName), Flow: p.Flow, Method: p.Method,
		Secret: maskSecret(p.Secret), PingMs: ping}
}

// SaveSettings сохраняет настройки и применяет их. Список программ, подписка и локальная сеть
// применяются на лету; TUN, порт, QUIC и подробный лог — перезапуском ядра.
func (c *Controller) SaveSettings(ctx context.Context, n Settings) (restarted bool, err error) {
	n.Normalize()
	n.Apps = cleanApps(n.Apps)
	c.mu.Lock()
	old := c.s
	// источники и выбор меняются своими методами
	n.Selected, n.Subscriptions, n.Manual, n.Excluded = old.Selected, old.Subscriptions, old.Manual, old.Excluded
	n.Mode, n.CheckSec, n.BypassRu, n.GeoUpdatedAt, n.Blocks = old.Mode, old.CheckSec, old.BypassRu, old.GeoUpdatedAt, old.Blocks
	n.PriorityFallback = old.PriorityFallback
	n.Routes, n.RestRoute, n.ProxyRoute = old.Routes, old.RestRoute, old.ProxyRoute
	n.SweepLastAt = old.SweepLastAt
	c.s = n
	if err := saveSettings(c.settingsPath(), n); err != nil {
		c.mu.Unlock()
		return false, err
	}
	logx.SetVerbose(n.Verbose)
	slog.Info("настройки сохранены")
	on := c.e != nil
	if on && needsRestart(old, n) {
		err := c.applyInputsLocked(old, n)
		if err == nil {
			c.mu.Unlock()
			return false, nil
		}
		// Запасной путь — как раньше: ядро заново со всеми настройками
		slog.Warn("перезапускаю ядро", "why", err)
		c.stopLocked()
		c.state = "off"
		c.mu.Unlock()
		return true, c.Connect(ctx)
	}
	if on && n.Tun && old.LanDirect != n.LanDirect {
		c.setLanLocked(n.LanDirect)
	}
	if old.Metric != n.Metric {
		slog.Info("оценка серверов", "metric", n.Metric)
	}
	// Сменилась оценка или её шкала — сразу выбор заново
	if on && n.Mode != api.ModeManual && (old.Metric != n.Metric ||
		n.Metric == api.MetricQuality && (old.QSpeedMax != n.QSpeedMax || old.QPingFull != n.QPingFull || old.QPingZero != n.QPingZero)) {
		c.resetSelectionLocked()
		go c.reselect(c.selectionLocked(), "изменены настройки", false)
	}
	c.mu.Unlock()
	if old.Split != n.Split || !slices.Equal(old.Apps, n.Apps) {
		if err := c.SetSplit(n.Split, n.Apps); err != nil {
			return false, err
		}
	}
	return false, nil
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
	case "stats":
		return c.Stats(), nil
	case "qualityHist":
		return c.QualityHist(), nil
	case "speedTest":
		var p struct {
			IDs   []string
			Title string
			All   bool
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, c.SpeedTest(p.IDs, p.Title, p.All)
	case "stopSpeed":
		c.StopSpeed()
		return nil, nil
	case "clearStats":
		c.ClearStats()
		return nil, nil
	case "connect":
		return nil, c.Connect(ctx)
	case "disconnect":
		c.Disconnect()
		return nil, nil
	case "use":
		var p struct{ ID string }
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, c.Use(p.ID)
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
		var p struct{ Sub, ID string }
		if len(params) > 0 {
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, err
			}
		}
		run, err := c.startPing(p.Sub, p.ID)
		if err == nil {
			go run()
		}
		return nil, err
	case "setMode":
		var p struct{ Mode string }
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, c.SetMode(p.Mode)
	case "setBypassRu":
		var p struct{ On bool }
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, c.SetBypassRu(ctx, p.On)
	case "updateGeo":
		return nil, c.UpdateGeo(ctx)
	case "exportLogs":
		return c.ExportLogs()
	case "setPriorityFallback":
		var p struct{ Fallback string }
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, c.SetPriorityFallback(p.Fallback)
	case "saveBlock":
		var b api.Block
		if err := json.Unmarshal(params, &b); err != nil {
			return nil, err
		}
		id, err := c.SaveBlock(b)
		return map[string]string{"id": id}, err
	case "deleteBlock":
		var p struct{ ID string }
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, c.DeleteBlock(p.ID)
	case "moveBlock":
		var p struct {
			ID  string
			Dir int
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, c.MoveBlock(p.ID, p.Dir)
	case "saveRoute":
		var r api.Route
		if err := json.Unmarshal(params, &r); err != nil {
			return nil, err
		}
		id, err := c.SaveRoute(r)
		return map[string]string{"id": id}, err
	case "deleteRoute":
		var p struct{ ID string }
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, c.DeleteRoute(p.ID)
	case "moveRoute":
		var p struct {
			ID  string
			Dir int
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, c.MoveRoute(p.ID, p.Dir)
	case "setRestRoutes":
		var p struct{ Rest, Proxy string }
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, c.SetRestRoutes(p.Rest, p.Proxy)
	case "refresh":
		var p struct{ ID string }
		if len(params) > 0 {
			json.Unmarshal(params, &p)
		}
		return c.Refresh(ctx, p.ID)
	case "addSubscription":
		var p struct{ URL, Name string }
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		id, err := c.AddSubscription(ctx, p.URL, p.Name)
		if id != "" && err != nil {
			// подписка добавлена, но не скачалась: окно покажет ошибку в её строке
			return map[string]string{"id": id, "error": err.Error()}, nil
		}
		return map[string]string{"id": id}, err
	case "updateSubscription":
		var p SubPatch
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		changed, err := c.updateSubscription(p)
		if err != nil || !changed {
			return nil, err
		}
		// новая ссылка: серверы сразу скачиваются по ней. Не скачалась — ссылка
		// всё равно сохранена, старые серверы остаются, окно покажет ошибку
		if _, err := c.refreshOne(ctx, p.ID); err != nil {
			return map[string]string{"error": err.Error()}, nil
		}
		return map[string]string{}, nil
	case "removeSubscription":
		var p struct{ ID string }
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, c.RemoveSubscription(p.ID)
	case "addLinks":
		var p struct{ Text string }
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		n, err := c.AddLinks(p.Text)
		return map[string]int{"added": n}, err
	case "updateServer":
		var p ServerPatch
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, c.UpdateServer(p)
	case "removeServer":
		var p struct{ ID string }
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, c.RemoveServer(p.ID)
	case "serverLink":
		var p struct{ ID string }
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return c.ServerLink(p.ID)
	case "saveSettings":
		var s Settings
		if err := json.Unmarshal(params, &s); err != nil {
			return nil, err
		}
		restarted, err := c.SaveSettings(ctx, s)
		return map[string]bool{"restarted": restarted}, err
	case "windowLog":
		// Ошибки окна: само окно своего лога не ведёт, пишем в лог службы
		var p struct{ Msg string }
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		slog.Warn("окно", "err", p.Msg)
		return nil, nil
	case "logs":
		var p struct{ N int }
		if len(params) > 0 {
			json.Unmarshal(params, &p)
		}
		return c.Logs(p.N)
	case "logDir":
		return c.LogDir(), nil
	case "checkUpdate", "applyUpdate":
		return c.checkUpdate(ctx, method == "applyUpdate")
	case "cancelUpdate":
		c.CancelUpdate()
		return nil, nil
	case "dismissUpdate":
		c.DismissUpdate()
		return nil, nil
	}
	return nil, fmt.Errorf("неизвестный метод %q", method)
}

// CheckUpdate ищет новую версию на GitHub и, если она есть, сразу скачивает
// её в фоне. Ставится она только по кнопке «Обновить».
func (c *Controller) CheckUpdate(ctx context.Context) {
	c.checkUpdate(ctx, false)
}

// Устанавливаем только ту версию, которую пользователь уже подтвердил.
// Если за это время появился новый релиз, он сначала скачивается.
func (c *Controller) checkUpdate(ctx context.Context, apply bool) (api.Update, error) {
	c.mu.Lock()
	if c.Installer == nil || c.busyUpdate() {
		c.mu.Unlock()
		return api.Update{}, errors.New("проверка обновлений сейчас недоступна")
	}
	if apply && (c.upd.State != "ready" || c.staged == "") {
		c.mu.Unlock()
		return api.Update{}, errors.New("обновление ещё не скачано")
	}
	prev := c.upd
	c.upd.State, c.upd.Error = "checking", ""
	api_, cur := c.UpdateAPI, c.Version
	c.mu.Unlock()

	r, err := update.Latest(ctx, api_, cur)

	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if err == nil {
		c.updStep = 0
	}
	switch {
	case err != nil:
		if prev.State == "ready" { // уже скачанное не теряем из-за сбоя сети
			c.upd = prev
		} else {
			c.upd.State, c.upd.Error = "error", err.Error()
		}
		c.upd.CheckedAt = now
		if offline(err) {
			// Следующая проверка не через 6 часов, а как только появится сеть
			c.updStep = backoff(c.updStep)
			c.upd.CheckedAt = now.Add(c.updStep - 6*time.Hour)
			slog.Log(context.Background(), offlineLevel(c.updStep), "проверка обновлений: нет сети, повтор", "через", c.updStep, "err", err)
		} else {
			c.updStep = 0
			slog.Warn("проверка обновлений", "err", err)
		}
	case r == nil || r.Version == c.badVersion:
		c.upd = api.Update{State: "idle", CheckedAt: now, Failed: prev.Failed}
		c.rel, c.staged = nil, ""
	case prev.State == "ready" && prev.Version == r.Version && c.staged != "":
		c.upd = prev
		c.upd.CheckedAt = now
		if apply {
			c.upd.State, c.upd.Stage, c.upd.Error = "installing", "install", ""
			go c.install(r.Version, c.staged)
		}
	default:
		if c.rel == nil || c.rel.Version != r.Version {
			slog.Info("найдено обновление", "version", r.Version)
		}
		dismissed := prev.Dismissed && prev.Version == r.Version
		if c.badVersion != "" {
			// Вышла версия новее неудачной: про откат можно забыть
			update.ClearFailed(c.dir)
			c.badVersion = ""
		}
		c.rel, c.staged = r, ""
		c.upd = api.Update{State: "downloading", Stage: "download", Version: r.Version, Notes: r.Notes, Page: r.Page,
			Dismissed: dismissed, CheckedAt: now}
		go c.download(r)
	}
	return c.upd, err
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
	c.mu.Lock()
	c.dlCancel = cancel
	via := c.updateRouteLocked()
	c.mu.Unlock()
	slog.Info("обновление: скачиваю", "version", r.Version, "via", via)
	start := time.Now()
	staged, err := update.Download(ctx, r, filepath.Join(c.dir, "update"), c.setStage)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dlCancel = nil
	if c.upd.State == "cancelled" {
		slog.Info("обновление: скачивание отменено", "version", r.Version)
		return
	}
	if err != nil {
		c.upd.State, c.upd.Stage, c.upd.Progress, c.upd.Error = "error", "", 0, err.Error()
		slog.Error("обновление: скачивание", "version", r.Version, "err", err)
		return
	}
	c.staged = staged
	c.upd.State, c.upd.Stage, c.upd.Progress = "ready", "", 100
	slog.Info("обновление скачано, ждёт подтверждения", "version", r.Version, "took", logx.Since(start))
}

// CancelUpdate останавливает скачивание обновления. Само оно не возобновится до кнопки
// «Проверить» или перезапуска службы.
func (c *Controller) CancelUpdate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.upd.State != "downloading" {
		return
	}
	c.upd.State, c.upd.Stage, c.upd.Progress, c.upd.Error = "cancelled", "", 0, ""
	if c.dlCancel != nil {
		c.dlCancel()
	}
}

// updateDial — соединения за обновлениями: через текущий сервер VPN, если так
// выбрано в настройках и VPN включён, иначе напрямую мимо VPN (при работающем ядре —
// его исходящим direct, он привязан к основному адаптеру, а не к TUN).
func (c *Controller) updateDial(ctx context.Context, network, addr string) (net.Conn, error) {
	c.mu.Lock()
	e := c.e
	tag, balancer := "", ""
	if e != nil {
		tag = c.updateTagLocked(e)
		if c.s.UpdateViaVPN {
			balancer = xconf.BalancerTag
			if c.s.Mode == api.ModeRoutes {
				balancer = xconf.RouteTag(c.s.UpdateRoute)
			}
		}
	}
	c.mu.Unlock()
	if e == nil {
		return (&net.Dialer{Timeout: 30 * time.Second}).DialContext(ctx, network, addr)
	}
	if tag == "" {
		return nil, errors.New("выберите доступный маршрут для обновлений")
	}
	if tag == xconf.BlockTag {
		return nil, errors.New("выбранный маршрут блокирует обновления без активного сервера")
	}
	if balancer != "" {
		return e.DialRoute(ctx, balancer, network, addr)
	}
	return e.Dial(ctx, tag, network, addr)
}

// updateTagLocked — исходящий ядра для обновлений.
func (c *Controller) updateTagLocked(e *engine.Engine) string {
	if !c.s.UpdateViaVPN {
		return xconf.DirectTag
	}
	if c.s.Mode == api.ModeRoutes {
		if c.s.UpdateRoute == "" {
			return ""
		}
		// Тот же сервер или запасное действие, что и у приложений маршрута.
		return e.RouteTarget(xconf.RouteTag(c.s.UpdateRoute))
	}
	if t := e.Current(); t != "" {
		return t
	}
	return xconf.DirectTag
}

// updateRouteLocked — для лога: как пойдёт обновление.
func (c *Controller) updateRouteLocked() string {
	if c.e == nil {
		return "напрямую (VPN выключен)"
	}
	t := c.updateTagLocked(c.e)
	if t == "" {
		return "маршрут обновлений не выбран или недоступен"
	}
	if t == xconf.BlockTag {
		return "заблокировано маршрутом"
	}
	if t != xconf.DirectTag {
		return "через VPN: " + c.nameLocked(t)
	}
	return "напрямую, мимо VPN"
}

// DismissUpdate прячет предложение обновиться до следующей версии
// (или до перезапуска службы). Скачанные файлы остаются, кнопка есть в настройках.
func (c *Controller) DismissUpdate() {
	c.mu.Lock()
	c.upd.Dismissed = true
	c.mu.Unlock()
}

func (c *Controller) install(version, msi string) {
	// Окно увидит «Устанавливаю», а служба при остановке попросит его закрыться
	if err := update.WritePending(c.dir, update.Pending{From: c.Version, To: version}); err != nil {
		slog.Warn("обновление: pending", "err", err)
	}
	slog.Info("обновление: запускаю установщик Windows", "version", version)
	err := c.Installer(msi)
	// Вернулись — значит, служба не остановлена и новая версия не встала
	update.ClearPending(c.dir)
	if err == nil {
		err = errors.New("установщик завершился, но служба не перезапустилась")
	}
	c.mu.Lock()
	c.upd.State, c.upd.Stage, c.upd.Error = "ready", "", err.Error()
	c.mu.Unlock()
	slog.Error("обновление", "version", version, "err", err)
}
