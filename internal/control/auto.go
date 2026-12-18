package control

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/engine"
	"github.com/mkred/xray-client-windows/internal/geo"
)

// Пороги и интервалы — как в Android-версии (ServerSelector.kt, XrayVpnService.kt).
const (
	// Переключаться на «более быстрый», только если он заметно быстрее — без дёрганья.
	minGainMs    = 50
	minGainRatio = 0.7
	// В режиме «Качество» — выигрыш хотя бы в 10 баллов.
	minGainQuality = 10
	// Сколько серверов проверять одновременно.
	pingParallel = 6
)

var (
	// Пинг всех серверов — по TLS-рукопожатию на каждый, поэтому часто проверяем только
	// текущий, а все — не чаще раза в три минуты. Упавший текущий — сразу полная проверка.
	fullCheck = 180 * time.Second
	// checkEvery — пауза между проверками текущего сервера (в тестах короче).
	checkEvery = func(sec int) time.Duration { return time.Duration(max(sec, 10)) * time.Second }
)

// choice — решение селектора.
type choice struct {
	tag, reason string
}

// startMonitorLocked запускает фоновую проверку для только что запущенного ядра.
func (c *Controller) startMonitorLocked(e *engine.Engine) {
	c.mon = make(chan struct{})
	go c.monitor(e, c.mon)
	c.startSamplerLocked(e, c.mon)
	go c.autoLoop(e, c.mon)
	if c.s.Mode != api.ModeManual {
		// Как pick(current = null) в Android-версии: при подключении сразу лучший по режиму.
		// Ядро уже работает на прошлом сервере, так что интернет есть всё время проверки.
		c.checking++ // окно сразу видит «Проверяю», ещё до запуска горутины
		go func() {
			c.reselect(e, "", true)
			c.mu.Lock()
			c.checking--
			c.mu.Unlock()
		}()
	}
}

// monitor — фоновая проверка: каждые CheckSec текущий сервер, раз в fullCheck — все.
func (c *Controller) monitor(e *engine.Engine, stop chan struct{}) {
	lastFull := time.Now()
	for {
		c.mu.Lock()
		interval := checkEvery(c.s.CheckSec)
		c.mu.Unlock()
		select {
		case <-stop:
			return
		case <-time.After(interval):
		}
		c.mu.Lock()
		mode := c.s.Mode
		c.mu.Unlock()
		if mode != api.ModeManual && time.Since(lastFull) >= max(fullCheck, interval) {
			lastFull = time.Now()
			c.reselect(e, "", false)
			continue
		}
		// Текущий сервер, а в «Маршрутах» — серверы всех маршрутов
		c.mu.Lock()
		tags := c.activeTagsLocked(e)
		c.mu.Unlock()
		for _, cur := range tags {
			if cur == "" {
				continue
			}
			if d := c.measure(e, cur); d <= 0 && mode != api.ModeManual {
				slog.Info("сервер не ответил — повторяю выбор", "mode", mode, "server", c.name(e, cur))
				lastFull = time.Now()
				c.reselect(e, "", false)
				break
			}
		}
	}
}

// measure — задержка через сервер tag в мс, -1 — не ответил. Запоминается для окна.
func (c *Controller) measure(e *engine.Engine, tag string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	ms := -1
	d, err := e.Ping(ctx, tag)
	if err == nil {
		ms = max(1, int(d.Milliseconds()))
	}
	p, ok := e.Profile(tag)
	if !ok {
		return ms
	}
	if err != nil {
		slog.Debug("пинг: недоступен", "server", p.Name, "addr", fmt.Sprintf("%s:%d", p.Address, p.Port), "err", err)
	} else {
		slog.Debug("пинг", "server", p.Name, "ms", ms)
	}
	c.mu.Lock()
	c.pings[p.Key()] = ms
	delete(c.probing, p.Key()) // пинг этого сервера уже есть — значок проверки убирается
	c.recordPingLocked(p.ID(), ms, time.Now())
	c.mu.Unlock()
	return ms
}

// measureAll проверяет серверы параллельно, не больше pingParallel одновременно.
func (c *Controller) measureAll(e *engine.Engine, tags []string) map[string]int {
	c.mu.Lock()
	c.checking++
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.checking--
		c.mu.Unlock()
	}()
	slog.Info("проверка серверов", "count", len(tags))
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		gate = make(chan struct{}, pingParallel)
		res  = make(map[string]int, len(tags))
	)
	for _, t := range tags {
		wg.Add(1)
		go func() {
			defer wg.Done()
			gate <- struct{}{}
			d := c.measure(e, t)
			<-gate
			mu.Lock()
			res[t] = d
			mu.Unlock()
		}()
	}
	wg.Wait()
	ok := 0
	for _, d := range res {
		if d > 0 {
			ok++
		}
	}
	slog.Info("проверка завершена", "available", ok, "of", len(res))
	return res
}

// scorer — качество сервера tag при пинге ms (режим «Качество»); nil — оценка по пингу.
type scorer func(tag string, ms int) int

// better — a лучше b по метрике (оба отвечают).
func better(a, b string, delays map[string]int, sc scorer) bool {
	if sc != nil {
		return sc(a, delays[a]) > sc(b, delays[b])
	}
	return delays[a] < delays[b]
}

// fastest — выбор режима «Быстрый» («Лучший» в режиме «Качество»).
// first — подключение: берём лучший без порогов.
func fastest(cur string, tags []string, delays map[string]int, first bool, sc scorer) *choice {
	best := ""
	for _, t := range tags {
		if d := delays[t]; d > 0 && (best == "" || better(t, best, delays, sc)) {
			best = t
		}
	}
	if first {
		if best == "" {
			return nil
		}
		if sc != nil {
			return &choice{best, "лучшее качество"}
		}
		return &choice{best, "самый быстрый"}
	}
	return betterInGroup(cur, best, delays, sc)
}

// betterInGroup — правило «заметно быстрее» (или «качество выше на 10») либо «текущий не отвечает».
func betterInGroup(cur, best string, delays map[string]int, sc scorer) *choice {
	if best == "" || best == cur {
		return nil
	}
	c, ok := delays[cur]
	if !ok {
		c = -1
	}
	b := delays[best]
	if c <= 0 {
		return &choice{best, "не отвечал"}
	}
	if sc != nil {
		qc, qb := sc(cur, c), sc(best, b)
		if qb >= qc+minGainQuality {
			return &choice{best, fmt.Sprintf("качество %d против %d", qb, qc)}
		}
		return nil
	}
	if float64(b) < float64(c)*minGainRatio && c-b > minGainMs {
		return &choice{best, fmt.Sprintf("быстрее на %d мс", c-b)}
	}
	return nil
}

// reselect выбирает сервер по режиму и переключает на него новые соединения.
// cause — внеплановая причина (смена режима); first — сразу после подключения.
func (c *Controller) reselect(e *engine.Engine, cause string, first bool) {
	c.selMu.Lock()
	defer c.selMu.Unlock()
	c.mu.Lock()
	if c.e != e {
		c.mu.Unlock()
		return
	}
	mode, selected := c.s.Mode, c.s.Selected
	// «Проверяю» в окне — пока не принято решение, а не только пока идут замеры
	c.checking++
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.checking--
		c.mu.Unlock()
	}()

	if mode == api.ModeRoutes {
		defer c.saveStats()
		c.selectRoutes(e, cause, first)
		return
	}
	cur := e.Current()
	var ch *choice
	switch mode {
	case api.ModeManual:
		c.mu.Lock()
		tag := c.tagByIDLocked(selected)
		c.mu.Unlock()
		if tag == "" {
			if tags := e.Tags(); len(tags) > 0 {
				tag = tags[0]
			}
		}
		if tag != "" {
			ch = &choice{tag, "ручной выбор"}
		}
	case api.ModePriority:
		ch = c.priority(e, cur, first, cause != "", c.scorer(e))
	default:
		tags := e.Tags()
		ch = fastest(cur, tags, c.measureAll(e, tags), first, c.scorer(e))
	}
	defer c.saveStats()
	if ch == nil || ch.tag == cur {
		slog.Debug("автовыбор: остаёмся", "mode", mode, "server", c.name(e, cur))
		return
	}
	reason := ch.reason
	if cause != "" {
		reason = cause + " · " + reason
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.e != e || e.Current() != cur {
		return // за время проверки отключились или выбрали сервер вручную
	}
	if err := e.Use(ch.tag); err != nil {
		slog.Warn("автовыбор: не переключился", "err", err)
		return
	}
	c.sw = &api.Switch{At: time.Now(), From: c.nameLocked(cur), To: c.nameLocked(ch.tag), Reason: reason}
	c.recordSwitchLocked(api.SwitchEvent{At: c.sw.At, From: c.sw.From, To: c.sw.To, Kind: switchKind(ch.reason, cause), Reason: reason})
	slog.Info("автовыбор: новые соединения идут через другой сервер, открытые и TUN не тронуты",
		"mode", mode, "from", c.sw.From, "to", c.sw.To, "reason", reason)
}

func (c *Controller) name(e *engine.Engine, tag string) string {
	if p, ok := e.Profile(tag); ok {
		return p.Name
	}
	return tag
}

// SetMode меняет режим выбора и сразу применяет его.
func (c *Controller) SetMode(mode string) error {
	if mode != api.ModeFastest && mode != api.ModePriority && mode != api.ModeManual && mode != api.ModeRoutes {
		return fmt.Errorf("неизвестный режим %q", mode)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.s.Mode == mode {
		return nil
	}
	was := c.s.Mode
	c.s.Mode = mode
	if was == api.ModeRoutes || mode == api.ModeRoutes {
		// Правила меняются на ходу, TUN и открытые соединения не трогаются
		if err := c.applyRoutesLocked(); err != nil {
			c.s.Mode = was
			return fmt.Errorf("режим не сменился: %w", err)
		}
		if c.e != nil {
			c.presetRoutesLocked(c.e)
		}
	}
	if mode == api.ModeRoutes && c.e != nil {
		slog.Info("режим выбора сервера", "mode", mode, "routes", c.routeSummaryLocked())
	} else {
		slog.Info("режим выбора сервера", "mode", mode)
	}
	if err := c.saveLocked(); err != nil {
		return err
	}
	if c.e != nil {
		go c.reselect(c.e, "изменены настройки", false)
	}
	return nil
}

// SetBypassRu включает обход российских сайтов на лету. Базы при необходимости
// скачиваются; без них включение не проходит.
func (c *Controller) SetBypassRu(ctx context.Context, on bool) error {
	if on && !geo.Have(c.dir) {
		if err := c.UpdateGeo(ctx); err != nil {
			return fmt.Errorf("базы российских сайтов не скачались: %w", err)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.e != nil {
		if err := c.e.SetBypassRu(on); err != nil {
			return err
		}
	}
	c.s.BypassRu = on
	slog.Info("российские сайты напрямую", "on", on)
	return c.saveLocked()
}

// UpdateGeo скачивает свежие базы и перечитывает их в работающем ядре.
func (c *Controller) UpdateGeo(ctx context.Context) error {
	c.mu.Lock()
	if c.geo.Busy {
		c.mu.Unlock()
		return errors.New("базы уже обновляются")
	}
	c.geo.Busy, c.geoTried = true, time.Now()
	c.mu.Unlock()

	err := geo.Update(ctx, c.dir)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.geo.Busy = false
	if err != nil {
		c.geo.Error = err.Error()
		slog.Warn("базы российских сайтов не обновились", "err", err)
		return err
	}
	c.geo.Error = ""
	c.s.GeoUpdatedAt = time.Now()
	if c.e != nil && c.s.BypassRu {
		if err := c.e.ReloadGeo(); err != nil {
			slog.Warn("базы не перечитаны", "err", err)
		}
	}
	return c.saveLocked()
}

// geoDue — пора обновить базы: обход включён, базы старше трёх дней, последняя попытка
// не раньше часа назад.
func (c *Controller) geoDue() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.s.BypassRu && !c.geo.Busy && time.Since(c.s.GeoUpdatedAt) >= geo.MaxAge && time.Since(c.geoTried) >= time.Hour
}
