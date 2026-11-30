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
	"time"

	"github.com/xtls/xray-core/common/geodata"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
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

type Engine struct {
	mu      sync.Mutex
	inst    *core.Instance
	router  routing.Router
	ohm     outbound.Manager
	opts    xconf.Options
	servers map[string]links.Profile // тег → профиль
	nextID  int
	started time.Time
	routes  []string // теги правил RouteRules в ядре
	gen     int      // поколение этих правил
}

// Start запускает ядро со всеми серверами. Первый сервер становится текущим.
func Start(o xconf.Options, profiles []links.Profile) (*Engine, error) {
	e := &Engine{opts: o, servers: map[string]links.Profile{}, nextID: 1}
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
	if err := inst.Start(); err != nil {
		inst.Close()
		return nil, fmt.Errorf("запуск ядра: %w", err)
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

// ReloadGeo перечитывает базы geoip/geosite в уже действующих правилах после их обновления.
func (e *Engine) ReloadGeo() error {
	return errors.Join(geodata.IPReg.Reload(), geodata.DomainReg.Reload())
}

// setRoutesLocked заменяет правила RouteRules. Новые добавляются в конец раньше, чем
// снимаются старые, поэтому ни одно новое соединение не проскочит мимо правил. Решение о
// маршруте принимается при открытии соединения, уже открытые это не затрагивает.
func (e *Engine) setRoutesLocked(o xconf.Options) error {
	rules, tags := xconf.TaggedRouteRules(o, e.gen+1)
	if len(rules) > 0 {
		raw, _ := json.Marshal(xconf.M{"rules": rules})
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
	for _, t := range e.routes {
		_ = e.router.RemoveRule(t)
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
// переключения на первый из оставшихся.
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

	// Добавить новые
	for k, p := range want {
		if _, ok := have[k]; ok {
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

	// Если текущий исчез — сначала переключиться
	cur := e.Current()
	if p, ok := e.Profile(cur); ok {
		if _, still := want[p.Key()]; !still {
			for _, t := range e.Tags() {
				if q, _ := e.Profile(t); t != cur && hasKey(want, q.Key()) {
					_ = e.Use(t)
					break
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

// Ping меряет задержку HTTP-запроса через сервер tag прямо в работающем ядре,
// как measureOutboundDelay в libv2ray, но без временного экземпляра.
func (e *Engine) Ping(ctx context.Context, tag string) (time.Duration, error) {
	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dest, err := xnet.ParseDestination(network + ":" + addr)
			if err != nil {
				return nil, err
			}
			e.mu.Lock()
			inst := e.inst
			e.mu.Unlock()
			if inst == nil {
				return nil, errors.New("ядро остановлено")
			}
			return core.Dial(session.SetForcedOutboundTagToContext(ctx, tag), inst, dest)
		},
	}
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
	// Первый запрос открывает соединение и TLS к серверу, замеряем второй
	if _, err := get(); err != nil {
		return 0, err
	}
	return get()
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
