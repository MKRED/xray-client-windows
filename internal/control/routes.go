package control

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/engine"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Режим «Маршруты» — перенос маршрутов Android-версии. У каждого маршрута в ядре свой
// балансировщик r-<id>: сервер маршрута меняется его целью, программы — заменой правил.
// TUN не пересоздаётся ни при выборе сервера, ни при правке маршрутов, ни при смене режима.

// routesLocked — маршруты для ядра; nil — сейчас не режим «Маршруты».
func (c *Controller) routesLocked() *xconf.Routes {
	if c.s.Mode != api.ModeRoutes {
		return nil
	}
	r := &xconf.Routes{List: []xconf.Route{}}
	for _, rt := range c.s.Routes {
		r.List = append(r.List, xconf.Route{Tag: xconf.RouteTag(rt.ID), Apps: rt.Apps})
	}
	if c.s.RestRoute != api.RouteDirect {
		r.Rest = xconf.RouteTag(c.s.RestRoute)
	}
	if p := c.s.ProxyRouteID(); p != api.RouteDirect {
		r.Proxy = xconf.RouteTag(p)
	}
	return r
}

// applyRoutesLocked передаёт ядру маршруты после смены режима или правки маршрутов.
func (c *Controller) applyRoutesLocked() (engine.Changes, error) {
	routes := c.routesLocked()
	if routes == nil {
		return c.e.ApplyRoutes(nil, nil)
	}
	tags := make(map[string]string)
	for _, tag := range c.e.Tags() {
		if p, ok := c.e.Profile(tag); ok {
			tags[p.ID()] = tag
		}
	}
	return c.e.ApplyRoutes(routes, c.routeTargetsLocked(c.e, tags))
}

// cleanRouteApps убирает пустые строки и повторы, сохраняя написание для показа.
func cleanRouteApps(in []string) []string {
	out := []string{}
	for _, a := range in {
		a = strings.TrimSpace(a)
		if a != "" && !slices.ContainsFunc(out, func(x string) bool { return strings.EqualFold(x, a) }) {
			out = append(out, a)
		}
	}
	return out
}

// targetNameLocked — название цели маршрута для журнала: сервер или запасной вариант.
func (c *Controller) targetNameLocked(tag string) string {
	switch tag {
	case "":
		return "не назначено"
	case xconf.DirectTag:
		return "напрямую"
	case xconf.BlockTag:
		return "без интернета"
	}
	return c.nameLocked(tag)
}

// routeSummaryLocked читает фактические цели в порядке маршрутов, в том числе
// когда несколько маршрутов используют один сервер. Общий балансировщик не участвует.
func (c *Controller) routeSummaryLocked() string {
	name := func(s string) string {
		if strings.ContainsAny(s, ",=[]\"\r\n") {
			return strconv.Quote(s)
		}
		return s
	}
	pairs := make([]string, 0, len(c.s.Routes))
	for _, r := range c.s.Routes {
		target := c.e.RouteTarget(xconf.RouteTag(r.ID))
		pairs = append(pairs, name(r.Name)+"="+name(c.targetNameLocked(target)))
	}
	return "[" + strings.Join(pairs, ", ") + "]"
}

func fallbackTag(r api.Route) string { return fallbackTarget(r.Fallback) }

func fallbackTarget(fallback string) string {
	if fallback == api.FallbackDirect {
		return xconf.DirectTag
	}
	return xconf.BlockTag
}

// selectRoutes — выбор сервера для каждого маршрута, как reselect для одного «Приоритета».
// Маршрут без рабочих серверов уходит на запасной вариант; как только рабочий появился —
// сразу на него.
func (c *Controller) selectRoutes(sel selection, cause string, first bool) {
	e := sel.e
	c.mu.Lock()
	routes := slices.Clone(c.s.Routes)
	c.mu.Unlock()
	sc := c.scorer(e)
	delays := map[string]int{} // замеры этого выбора, общие для всех маршрутов
	for _, r := range routes {
		btag := xconf.RouteTag(r.ID)
		cur := e.RouteTarget(btag)
		ch, none := c.pickBlocks(sel, r.Blocks, cur, first, cause != "", sc, r.ID, delays)
		if none {
			if fb := fallbackTag(r); cur != fb {
				ch = &choice{fb, "нет рабочих серверов"}
			}
		}
		c.mu.Lock()
		if sel != c.selectionLocked() {
			c.mu.Unlock()
			return
		}
		if ch == nil || ch.tag == cur || e.RouteTarget(btag) != cur {
			c.mu.Unlock()
			continue
		}
		reason := ch.reason
		if cause != "" {
			reason = cause + " · " + reason
		}
		if report, err := e.SwitchRoute(btag, ch.tag); err != nil {
			slog.Warn("маршрут: не переключился", "route", r.Name, "err", err)
		} else {
			kind := switchKind(ch.reason, cause)
			if none {
				kind = api.SwitchFail
			}
			c.recordRouteSwitchLocked(r.Name, c.targetNameLocked(cur), c.targetNameLocked(ch.tag), kind, reason, report)
		}
		c.mu.Unlock()
	}
}

func (c *Controller) recordRouteSwitchLocked(route, from, to, kind, reason string, report *engine.Closure) {
	c.recordHandoverLocked(api.SwitchEvent{At: time.Now(), From: from, To: to, Kind: kind, Reason: "«" + route + "» · " + reason}, report)
}

// routeTagsLocked — серверы, на которых сейчас стоят маршруты (без запасных вариантов).
func (c *Controller) routeTagsLocked(e *engine.Engine) []string {
	var out []string
	for _, r := range c.s.Routes {
		if t := e.RouteTarget(xconf.RouteTag(r.ID)); t != xconf.DirectTag && t != xconf.BlockTag && t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// activeTagsLocked — серверы, через которые сейчас идут новые соединения: в «Маршрутах» —
// серверы маршрутов, иначе текущий. Им статистика начисляет время.
func (c *Controller) activeTagsLocked(e *engine.Engine) []string {
	if c.s.Mode == api.ModeRoutes {
		return c.routeTagsLocked(e)
	}
	if tag := e.Current(); tag != "" && tag != xconf.BlockTag && tag != xconf.DirectTag {
		return []string{tag}
	}
	return nil
}

// routeStatesLocked — маршруты для окна.
func (c *Controller) routeStatesLocked() []api.RouteState {
	out := make([]api.RouteState, 0, len(c.s.Routes))
	for _, r := range c.s.Routes {
		st := api.RouteState{ID: r.ID}
		cur := ""
		if c.e != nil && c.s.Mode == api.ModeRoutes {
			t := c.e.RouteTarget(xconf.RouteTag(r.ID))
			st.Fallback = t == xconf.DirectTag || t == xconf.BlockTag
			if p, ok := c.e.Profile(t); ok {
				cur = p.ID()
			}
		}
		st.Current = cur
		st.Blocks = c.blockStatesOfLocked(r.Blocks, cur)
		out = append(out, st)
	}
	return out
}

// SaveRoute добавляет маршрут (пустой ID) или меняет существующий. Программы, которые
// уже были в других маршрутах, оттуда убираются: одна программа — один маршрут.
func (c *Controller) SaveRoute(r api.Route) (string, error) {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		r.Name = "Маршрут"
	}
	r.Apps = cleanRouteApps(r.Apps)
	if r.Blocks == nil {
		r.Blocks = []api.Block{}
	}
	for i := range r.Blocks {
		b := &r.Blocks[i]
		if err := checkBlock(b); err != nil {
			return "", err
		}
		if b.ID == "" || b.ID == api.AnyBlock {
			b.ID = api.NewID()
		}
	}
	if r.Fallback != api.FallbackDirect {
		r.Fallback = api.FallbackBlock
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// Окно само придумывает id нового маршрута, чтобы показать его сразу, до ответа службы
	if !validID(r.ID) {
		r.ID = api.NewID()
	}
	if i := slices.IndexFunc(c.s.Routes, func(x api.Route) bool { return x.ID == r.ID }); i >= 0 {
		c.s.Routes[i] = r
	} else {
		c.s.Routes = append(c.s.Routes, r)
	}
	for i := range c.s.Routes {
		if o := &c.s.Routes[i]; o.ID != r.ID {
			o.Apps = slices.DeleteFunc(o.Apps, func(a string) bool {
				return slices.ContainsFunc(r.Apps, func(x string) bool { return strings.EqualFold(x, a) })
			})
		}
	}
	slog.Info("маршрут сохранён", "route", r.Name, "apps", strings.Join(r.Apps, ","), "blocks", len(r.Blocks), "fallback", r.Fallback)
	return r.ID, c.routesChangedLocked()
}

// validID — id маршрута годится для тега ядра: 1–16 латинских букв и цифр.
func validID(id string) bool {
	if id == "" || len(id) > 16 {
		return false
	}
	for _, ch := range id {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9') {
			return false
		}
	}
	return true
}

// DeleteRoute удаляет маршрут; его программы переходят к остальным.
func (c *Controller) DeleteRoute(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var removed *sourceTarget
	if c.e != nil && c.s.Mode == api.ModeRoutes {
		for _, r := range c.sourceTargetsLocked() {
			if r.balancer == xconf.RouteTag(id) {
				removed = &r
				break
			}
		}
	}
	n := len(c.s.Routes)
	c.s.Routes = slices.DeleteFunc(c.s.Routes, func(x api.Route) bool { return x.ID == id })
	if len(c.s.Routes) == n {
		return errors.New("маршрут не найден")
	}
	delete(c.pends, id)
	c.s.Normalize() // остальные программы и прокси, если шли этим маршрутом
	return c.routesChangedWithRemovalLocked(removed)
}

// MoveRoute сдвигает маршрут в списке на dir позиций.
func (c *Controller) MoveRoute(id string, dir int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.s.Routes, func(x api.Route) bool { return x.ID == id })
	j := i + dir
	if i < 0 || j < 0 || j >= len(c.s.Routes) {
		return errors.New("маршрут нельзя сдвинуть")
	}
	c.s.Routes[i], c.s.Routes[j] = c.s.Routes[j], c.s.Routes[i]
	return c.routesChangedLocked()
}

// SetRestRoutes задаёт, куда идут остальные программы TUN и остальные клиенты локального
// прокси: RouteDirect или id маршрута. Пустая строка — не менять.
func (c *Controller) SetRestRoutes(rest, proxy string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	ok := func(id string) bool {
		return id == api.RouteDirect || slices.ContainsFunc(c.s.Routes, func(x api.Route) bool { return x.ID == id })
	}
	if rest != "" {
		if !ok(rest) {
			return errors.New("маршрут не найден")
		}
		c.s.RestRoute = rest
	}
	if proxy != "" {
		if !ok(proxy) {
			return errors.New("маршрут не найден")
		}
		c.s.ProxyRoute = proxy
	}
	slog.Info("остальные программы и прокси", "rest", c.s.RestRoute, "proxy", c.s.ProxyRouteID())
	return c.routesChangedLocked()
}

// routesChangedLocked сохраняет маршруты и в режиме «Маршруты» применяет их на ходу.
func (c *Controller) routesChangedLocked() error {
	return c.routesChangedWithRemovalLocked(nil)
}

func (c *Controller) routesChangedWithRemovalLocked(removed *sourceTarget) error {
	if err := c.saveLocked(); err != nil {
		return err
	}
	if c.e == nil || c.s.Mode != api.ModeRoutes {
		return nil
	}
	before := c.sourceTargetsLocked()
	changes, err := c.applyRoutesLocked()
	if err != nil {
		return fmt.Errorf("маршруты не применились: %w", err)
	}
	// Предварительный выбор меняет цель до фонового замера, который уже
	// увидит новое значение и не запишет эту смену.
	for _, old := range before {
		if report := changes[old.balancer]; report != nil && old.tag != "" {
			c.recordRouteSwitchLocked(old.route, old.name, c.targetNameLocked(c.e.RouteTarget(old.balancer)), api.SwitchSettings, "изменены маршруты", report)
		}
	}
	if removed != nil {
		c.recordRouteSwitchLocked(removed.route, removed.name, "маршрут удалён", api.SwitchSettings, "удалён маршрут", changes[removed.balancer])
	}
	slog.Info("маршруты применены без переподключения", "routes", c.routeSummaryLocked())
	c.resetSelectionLocked()
	go c.reselect(c.selectionLocked(), "изменены маршруты", false)
	return nil
}

// Для запуска и изменений на ходу используем одни и те же блоки.
// При запуске текущих целей ещё нет. При изменениях сохраняем допустимые.
func (c *Controller) routeTargetsLocked(e *engine.Engine, tags map[string]string) map[string]string {
	if c.s.Mode != api.ModeRoutes {
		return nil
	}
	targets := make(map[string]string)
	pool := c.poolLocked()
	pings := c.pingByIDLocked()
	for _, r := range c.s.Routes {
		btag := xconf.RouteTag(r.ID)
		curID := ""
		if e != nil {
			if p, ok := e.Profile(e.RouteTarget(btag)); ok {
				curID = p.ID()
			}
		}
		pick, first, inBlocks := "", "", false
		for _, b := range r.Blocks {
			best := ""
			for _, p := range c.candidatesLocked(b, pool) {
				if p.id == curID {
					inBlocks = true
				}
				if first == "" {
					first = p.id
				}
				if passes(b, pings[p.id]) && (best == "" || pings[p.id] < pings[best]) {
					best = p.id
				}
			}
			if pick == "" && best != "" {
				pick = best
			}
		}
		if inBlocks {
			continue
		}
		if pick == "" {
			pick = first
		}
		target := fallbackTag(r)
		if t := tags[pick]; t != "" {
			target = t
		}
		targets[btag] = target
	}
	return targets
}
