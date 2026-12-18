// Package engine держит запущенное ядро Xray и меняет его на ходу, не пересоздавая TUN:
// смена сервера — цель балансировщика, подписка — добавление/удаление исходящих,
// раздельное туннелирование — замена правил маршрутизации.
package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xtls/xray-core/common/geodata"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/inbound"
	"github.com/xtls/xray-core/features/outbound"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/features/stats"
	"github.com/xtls/xray-core/infra/conf"

	xnet "github.com/xtls/xray-core/common/net"
	_ "github.com/xtls/xray-core/main/distro/all"
	"net"

	"github.com/mkred/xray-client-windows/internal/links"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Сборка со старым vendor/ потеряла бы ранний поиск процесса и сравнение
// без учёта регистра после удаления вариантов имён из xconf (правка 0005).
var _ session.Process

type Engine struct {
	mu      sync.Mutex
	inst    *core.Instance
	router  routing.Router
	ohm     outbound.Manager
	opts    xconf.Options
	servers map[string]links.Profile // тег → профиль
	nextID  int
	started time.Time
	routes  []string              // теги правил RouteRules в ядре
	gen     int                   // поколение этих правил
	self    map[string]*selfCount // тег → трафик самой службы: пинг, тест скорости, обновления
	bal     map[string]bool       // балансировщики маршрутов, уже созданные в ядре
}

// Start запускает ядро со всеми серверами. Первый сервер становится текущим.
func Start(o xconf.Options, profiles []links.Profile) (*Engine, error) {
	return StartWithRoutes(o, profiles, nil)
}

// StartWithRoutes задаёт цели до открытия входящих соединений.
// Маршруты без указанной цели закрыты до назначения серверов службой.
func StartWithRoutes(o xconf.Options, profiles []links.Profile, targets map[string]string) (*Engine, error) {
	e := &Engine{opts: o, servers: map[string]links.Profile{}, nextID: 1, self: map[string]*selfCount{}, bal: map[string]bool{}}
	for _, t := range o.Routes.Balancers() {
		e.bal[t] = true
	}
	for _, p := range profiles {
		e.servers[xconf.ServerTag(e.nextID)] = p
		e.nextID++
	}
	raw, err := json.Marshal(xconf.Full(o, e.servers))
	if err != nil {
		return nil, err
	}
	cfg, err := core.LoadConfig("json", bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("конфиг Xray: %w", err)
	}
	inst, err := core.New(cfg)
	if err != nil {
		return nil, fmt.Errorf("создание ядра: %w", err)
	}
	e.inst = inst
	e.router = inst.GetFeature(routing.RouterType()).(routing.Router)
	e.ohm = inst.GetFeature(outbound.ManagerType()).(outbound.Manager)
	e.started = time.Now()
	_, e.routes = xconf.TaggedRouteRules(o, 0)
	if tags := e.Tags(); len(tags) > 0 {
		if err := e.Use(tags[0]); err != nil {
			e.Close()
			return nil, err
		}
	}
	for t := range e.bal {
		target := targets[t]
		if target == "" {
			target = xconf.BlockTag
		}
		if err := e.UseRoute(t, target); err != nil {
			e.Close()
			return nil, err
		}
	}
	if err := inst.Start(); err != nil {
		inst.Close()
		return nil, fmt.Errorf("запуск ядра: %w", err)
	}
	return e, nil
}

func (e *Engine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.inst == nil {
		return nil
	}
	err := e.inst.Close()
	e.inst = nil
	return err
}

func (e *Engine) Uptime() time.Duration { return time.Since(e.started) }

// Tags — теги серверов по порядку.
func (e *Engine) Tags() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	tags := make([]string, 0, len(e.servers))
	for t := range e.servers {
		tags = append(tags, t)
	}
	sort.Slice(tags, func(i, j int) bool {
		if len(tags[i]) != len(tags[j]) {
			return len(tags[i]) < len(tags[j])
		}
		return tags[i] < tags[j]
	})
	return tags
}

func (e *Engine) Profile(tag string) (links.Profile, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p, ok := e.servers[tag]
	return p, ok
}

// Current — сервер, на который сейчас идут новые соединения.
func (e *Engine) Current() string {
	t, _ := e.router.(routing.BalancerOverrider).GetOverrideTarget(xconf.BalancerTag)
	return t
}

// Use переключает новые соединения на сервер tag. Открытые соединения не трогаются.
func (e *Engine) Use(tag string) error {
	if _, ok := e.Profile(tag); !ok {
		return fmt.Errorf("нет сервера %s", tag)
	}
	return e.router.(routing.BalancerOverrider).SetOverrideTarget(xconf.BalancerTag, tag)
}

// RouteTarget — куда сейчас идут новые соединения маршрута с балансировщиком btag:
// тег сервера, DirectTag или BlockTag.
func (e *Engine) RouteTarget(btag string) string {
	t, _ := e.router.(routing.BalancerOverrider).GetOverrideTarget(btag)
	return t
}

// UseRoute направляет новые соединения маршрута btag на сервер tag, или напрямую
// (DirectTag), или в никуда (BlockTag). Открытые соединения не трогаются.
func (e *Engine) UseRoute(btag, tag string) error {
	if _, ok := e.Profile(tag); !ok && tag != xconf.DirectTag && tag != xconf.BlockTag {
		return fmt.Errorf("нет сервера %s", tag)
	}
	e.mu.Lock()
	ok := e.bal[btag]
	e.mu.Unlock()
	if !ok {
		return fmt.Errorf("нет маршрута %s", btag)
	}
	return e.router.(routing.BalancerOverrider).SetOverrideTarget(btag, tag)
}

// SetRoutes включает режим «Маршруты» (или выключает, r == nil) и меняет его на ходу:
// новые маршруты получают свой балансировщик, правила заменяются. TUN и открытые
// соединения не трогаются.
func (e *Engine) SetRoutes(r *xconf.Routes) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.opts
	o.Routes = r
	return e.setRoutesLocked(o)
}

// SetSplit меняет раздельное туннелирование, не трогая TUN и открытые соединения.
func (e *Engine) SetSplit(mode xconf.SplitMode, apps []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.opts
	o.Split, o.Apps = mode, apps
	return e.setRoutesLocked(o)
}

// SetBypassRu включает и выключает обход российских сайтов на ходу.
func (e *Engine) SetBypassRu(on bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.opts
	o.BypassRu = on
	return e.setRoutesLocked(o)
}

// SetBlockQuic включает и выключает блокировку QUIC на ходу. Уже открытые соединения
// QUIC при включении не обрываются, новые блокируются.
func (e *Engine) SetBlockQuic(on bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.opts
	o.BlockQuic = on
	return e.setRoutesLocked(o)
}

// SetLocal меняет локальный прокси на ходу: порт (0 — выключает), логин и пароль (пустой
// логин — без них). Ядро и TUN не перезапускаются. Если новый порт занят, остаётся старый.
func (e *Engine) SetLocal(port int, user, pass string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.opts
	if o.ProxyPort == port && o.ProxyUser == user && o.ProxyPass == pass {
		return nil
	}
	ihm := e.inst.GetFeature(inbound.ManagerType()).(inbound.Manager)
	if o.ProxyPort > 0 {
		if err := ihm.RemoveHandler(context.Background(), xconf.LocalTag); err != nil {
			return fmt.Errorf("старый порт %d: %w", o.ProxyPort, err)
		}
	}
	if port > 0 {
		if err := e.addInbound(xconf.LocalInbound(port, user, pass)); err != nil {
			if o.ProxyPort > 0 {
				if err2 := e.addInbound(xconf.LocalInbound(o.ProxyPort, o.ProxyUser, o.ProxyPass)); err2 != nil {
					e.opts.ProxyPort = 0
					return fmt.Errorf("порт %d: %w; прежний %d тоже не открылся: %v", port, err, o.ProxyPort, err2)
				}
			}
			return fmt.Errorf("порт %d: %w", port, err)
		}
	}
	e.opts.ProxyPort, e.opts.ProxyUser, e.opts.ProxyPass = port, user, pass
	return nil
}

// SetTun добавляет или убирает TUN на ходу. Остальное ядро не перезапускается, поэтому
// соединения через локальный прокси (PuTTY) живут. Соединения через TUN при выключении
// рвутся: программы уходят на основной адаптер с другим адресом.
func (e *Engine) SetTun(on bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.opts.Tun == on {
		return nil
	}
	if on {
		if err := e.addInbound(xconf.TunInbound()); err != nil {
			return err
		}
	} else {
		ihm := e.inst.GetFeature(inbound.ManagerType()).(inbound.Manager)
		if err := ihm.RemoveHandler(context.Background(), xconf.TunTag); err != nil {
			return err
		}
	}
	e.opts.Tun = on
	return nil
}

func (e *Engine) addInbound(m xconf.M) error {
	raw, _ := json.Marshal(m)
	ic := new(conf.InboundDetourConfig)
	if err := json.Unmarshal(raw, ic); err != nil {
		return err
	}
	built, err := ic.Build()
	if err != nil {
		return err
	}
	return core.AddInboundHandler(e.inst, built)
}

// ReloadGeo перечитывает базы geoip/geosite в уже действующих правилах после их обновления.
func (e *Engine) ReloadGeo() error {
	return errors.Join(geodata.IPReg.Reload(), geodata.DomainReg.Reload())
}

// setRoutesLocked заменяет правила RouteRules. Новые добавляются в конец раньше, чем
// снимаются старые, поэтому ни одно новое соединение не проскочит мимо правил. Решение о
// маршруте принимается при открытии соединения, уже открытые это не затрагивает.
func (e *Engine) setRoutesLocked(o xconf.Options) error {
	rules, tags := xconf.TaggedRouteRules(o, e.gen+1)
	// Блокировка QUIC должна стоять раньше правил «в VPN»: включённая на ходу, она идёт
	// первой в том же наборе, что и новые правила, а старые правила снимаются следом.
	quicOn := o.BlockQuic && !e.opts.BlockQuic
	if quicOn {
		rules = append([]any{xconf.QuicRule()}, rules...)
	}
	// Балансировщик нельзя добавить второй раз, поэтому созданные остаются в ядре навсегда
	// (удалённый маршрут просто перестаёт получать соединения), а новые идут вместе с правилами.
	var fresh []string
	for _, t := range o.Routes.Balancers() {
		if !e.bal[t] {
			fresh = append(fresh, t)
		}
	}
	if len(rules) > 0 || len(fresh) > 0 {
		cfg := xconf.M{"rules": rules}
		if len(fresh) > 0 {
			cfg["balancers"] = xconf.Balancers(fresh)[1:]
		}
		raw, _ := json.Marshal(cfg)
		rc := new(conf.RouterConfig)
		if err := json.Unmarshal(raw, rc); err != nil {
			return err
		}
		c, err := rc.Build()
		if err != nil {
			return fmt.Errorf("правила: %w", err)
		}
		if err := e.router.AddRule(serial.ToTypedMessage(c), true); err != nil {
			return err
		}
	}
	for _, t := range fresh {
		e.bal[t] = true
		if err := e.router.(routing.BalancerOverrider).SetOverrideTarget(t, xconf.BlockTag); err != nil {
			return err
		}
	}
	for _, t := range e.routes {
		_ = e.router.RemoveRule(t)
	}
	if !o.BlockQuic && e.opts.BlockQuic {
		_ = e.router.RemoveRule(xconf.QuicTag)
	}
	e.gen++
	e.routes, e.opts = tags, o
	return nil
}

// Rules — теги правил маршрутизации по порядку (для тестов).
func (e *Engine) Rules() []string {
	var out []string
	for _, r := range e.router.ListRule() {
		out = append(out, r.GetRuleTag())
	}
	return out
}

func (e *Engine) Split() (xconf.SplitMode, []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.opts.Split, e.opts.Apps
}

// Diff — итог обновления подписки.
type Diff struct{ Added, Removed, Kept int }

// SyncServers приводит набор серверов к profiles без перезапуска: новые добавляет,
// исчезнувшие убирает. Текущий сервер, если исчез, убирается последним — после
// переключения общей цели. Маршруты ждут назначения своей замены.
func (e *Engine) SyncServers(profiles []links.Profile) (Diff, error) {
	var d Diff
	want := map[string]links.Profile{}
	for _, p := range profiles {
		want[p.Key()] = p
	}
	have := map[string]string{} // key → tag
	for _, t := range e.Tags() {
		p, _ := e.Profile(t)
		have[p.Key()] = t
	}

	// У сохранённых серверов может измениться название в подписке. Обновляем
	// профиль для журнала, не пересоздавая исходящее соединение.
	for k, p := range want {
		if tag, ok := have[k]; ok {
			e.mu.Lock()
			e.servers[tag] = p
			e.mu.Unlock()
			d.Kept++
			continue
		}
		e.mu.Lock()
		tag := xconf.ServerTag(e.nextID)
		e.nextID++
		e.mu.Unlock()
		if err := e.addOutbound(tag, p); err != nil {
			return d, fmt.Errorf("%s: %w", p.Name, err)
		}
		d.Added++
	}

	// Если текущий сервер (общий или маршрута) исчез — сначала переключиться
	ov := e.router.(routing.BalancerOverrider)
	e.mu.Lock()
	bals := []string{xconf.BalancerTag}
	for t := range e.bal {
		bals = append(bals, t)
	}
	e.mu.Unlock()
	for _, b := range bals {
		cur, _ := ov.GetOverrideTarget(b)
		if p, ok := e.Profile(cur); ok {
			if _, still := want[p.Key()]; !still {
				if b != xconf.BalancerTag {
					// Конкретную замену из блоков маршрута выберет контроллер.
					if err := ov.SetOverrideTarget(b, xconf.BlockTag); err != nil {
						return d, err
					}
					continue
				}
				for _, t := range e.Tags() {
					if q, _ := e.Profile(t); t != cur && hasKey(want, q.Key()) {
						_ = ov.SetOverrideTarget(b, t)
						break
					}
				}
			}
		}
	}

	// Убрать исчезнувшие. RemoveHandler не закрывает уже открытые через них соединения.
	for k, tag := range have {
		if _, ok := want[k]; ok {
			continue
		}
		if err := e.ohm.RemoveHandler(context.Background(), tag); err != nil {
			return d, err
		}
		e.mu.Lock()
		delete(e.servers, tag)
		e.mu.Unlock()
		d.Removed++
	}
	return d, nil
}

func (e *Engine) addOutbound(tag string, p links.Profile) error {
	raw, _ := json.Marshal(xconf.Outbound(tag, p))
	oc := new(conf.OutboundDetourConfig)
	if err := json.Unmarshal(raw, oc); err != nil {
		return err
	}
	built, err := oc.Build()
	if err != nil {
		return err
	}
	if err := core.AddOutboundHandler(e.inst, built); err != nil {
		return err
	}
	e.mu.Lock()
	e.servers[tag] = p
	e.mu.Unlock()
	return nil
}

// PingURL — адрес проверки задержки, как в Android-версии отвечает 204.
var PingURL = "https://www.gstatic.com/generate_204"

// client — HTTP-клиент, все соединения которого идут через сервер tag прямо в работающем
// ядре, как measureOutboundDelay в libv2ray, но без временного экземпляра.
func (e *Engine) client(tag string) *http.Transport {
	return &http.Transport{
		DisableKeepAlives:     true,
		ResponseHeaderTimeout: 10 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return e.Dial(ctx, tag, network, addr)
		},
	}
}

// selfCount — байты, которые служба сама гоняет через исходящий: их видят счётчики ядра,
// но это не трафик человека.
type selfCount struct{ up, down atomic.Int64 }

type countedConn struct {
	net.Conn
	n *selfCount
}

func (c countedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.n.down.Add(int64(n))
	return n, err
}

func (c countedConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.n.up.Add(int64(n))
	return n, err
}

// Dial открывает соединение через исходящий tag работающего ядра: сервер, DirectTag
// (напрямую; при TUN — через основной адаптер, мимо TUN) или BlockTag. Всё, что по нему
// прошло, попадает в SelfBytes.
func (e *Engine) Dial(ctx context.Context, tag, network, addr string) (net.Conn, error) {
	dest, err := xnet.ParseDestination(network + ":" + addr)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	inst := e.inst
	cnt := e.self[tag]
	if cnt == nil {
		cnt = new(selfCount)
		e.self[tag] = cnt
	}
	e.mu.Unlock()
	if inst == nil {
		return nil, errors.New("ядро остановлено")
	}
	cn, err := core.Dial(session.SetForcedOutboundTagToContext(ctx, tag), inst, dest)
	if err != nil {
		return nil, err
	}
	return countedConn{cn, cnt}, nil
}

// Ping меряет задержку HTTP-запроса через сервер tag.
func (e *Engine) Ping(ctx context.Context, tag string) (time.Duration, error) {
	// Оба запроса идут по одному соединению, как в Android-версии (xraycore/delay.go):
	// второй меряет только путь запроса через уже открытый туннель. Раньше соединение
	// не переиспользовалось, и второй замер снова включал рукопожатие с сервером, TCP и
	// TLS до gstatic — пинг выходил в 4–6 раз больше, чем на телефоне, и сильно зависел
	// от транспорта (gRPC держит соединение с сервером сам, TCP и WS — нет).
	tr := e.client(tag)
	tr.DisableKeepAlives = false
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: 6 * time.Second}
	get := func() (time.Duration, error) {
		start := time.Now()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, PingURL, nil)
		resp, err := c.Do(req)
		if err != nil {
			return 0, err
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
			return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		return time.Since(start), nil
	}
	// Первый запрос открывает соединение с сервером и TLS до PingURL, замеряем второй
	if _, err := get(); err != nil {
		return 0, err
	}
	return get()
}

// SpeedURL — адрес теста скорости, %d — сколько байт отдать. Как в Android-версии.
var SpeedURL = "https://speed.cloudflare.com/__down?bytes=%d"

// Download скачивает size байт через сервер tag и возвращает Мбит/с (0 — не удалось).
// Время считается от первого байта, чтобы не учитывать рукопожатие; через limit после
// первого байта загрузка обрывается и скорость считается по тому, что успело прийти.
// Соединение отдельное: TUN, текущий сервер и чужие соединения не затрагиваются.
// Скачанное учитывается в SelfBytes, чтобы статистика не считала его трафиком человека.
func (e *Engine) Download(ctx context.Context, tag string, size int64, limit time.Duration, progress func(bytes int64, mbps float64)) (float64, error) {
	c := &http.Client{Transport: e.client(tag)}
	outer := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf(SpeedURL, size), nil)
	resp, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	mbps := func(b int64, d time.Duration) float64 {
		if d <= 0 {
			return 0
		}
		return float64(b) * 8 / 1e6 / d.Seconds()
	}
	buf := make([]byte, 64<<10)
	var got int64
	var start, last time.Time
	var deadline *time.Timer
	for {
		n, rerr := resp.Body.Read(buf)
		now := time.Now()
		if n > 0 {
			if start.IsZero() {
				start = now
				// Медленный сервер не держит проверку дольше limit
				deadline = time.AfterFunc(limit, cancel)
				defer deadline.Stop()
			}
			got += int64(n)
			if progress != nil && now.Sub(last) >= 250*time.Millisecond {
				last = now
				progress(got, mbps(got, now.Sub(start)))
			}
		}
		if rerr != nil {
			break
		}
	}
	if err := outer.Err(); err != nil {
		return 0, err // проверку остановили: замер не считается
	}
	elapsed := time.Since(start)
	if progress != nil && got > 0 {
		progress(got, mbps(got, elapsed))
	}
	if got < min(64<<10, size/2) {
		return 0, fmt.Errorf("скачано только %d Б", got)
	}
	return mbps(got, elapsed), nil
}

// SelfBytes — сколько отдала и получила через tag сама служба (пинг, тест скорости,
// обновления) с запуска ядра.
func (e *Engine) SelfBytes(tag string) (up, down int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if c := e.self[tag]; c != nil {
		return c.up.Load(), c.down.Load()
	}
	return 0, 0
}

func hasKey(m map[string]links.Profile, k string) bool {
	_, ok := m[k]
	return ok
}

// Traffic — байты, отправленные и полученные через исходящий tag с запуска ядра.
func (e *Engine) Traffic(tag string) (up, down int64) {
	sm, ok := e.inst.GetFeature(stats.ManagerType()).(stats.Manager)
	if !ok {
		return 0, 0
	}
	get := func(dir string) int64 {
		if c := sm.GetCounter("outbound>>>" + tag + ">>>traffic>>>" + dir); c != nil {
			return c.Value()
		}
		return 0
	}
	return get("uplink"), get("downlink")
}
