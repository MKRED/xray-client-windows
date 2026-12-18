package control

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/engine"
)

// «Качество» 0.5 — перенос Quality.kt, SpeedTest.kt, SpeedSweep.kt и AutoCheck.kt из Android-версии.
// Главное отличие: тест идёт не через временное ядро, а через нужный сервер прямо в работающем
// (принудительный исходящий, как у пинга). Текущий сервер, TUN и открытые соединения не трогаются,
// а скачанное тестом вычитается из статистики трафика.

const (
	speedHist   = 30               // замеров скорости на сервер
	speedFresh  = 24 * time.Hour   // замер старше не входит в качество
	speedLimit  = 15 * time.Second // дольше одного сервера не качаем
	autoFresh   = 10 * time.Minute // свежий замер: повторно сервер не меряем
	probeBytes  = 150_000          // лёгкая проверка текущего
	probeLimit  = 8 * time.Second  // её предел
	freezeSec   = 8                // столько секунд отдаём без ответа — «заморозка»
	busyBps     = 125_000          // ~1 Мбит/с: идёт загрузка, скорость видна без тестов
	maxCands    = 6                // сколько непроверенных кандидатов мерить за поиск
	sweepIdle   = 20               // плановая проверка ждёт столько секунд простоя
	sweepBusy   = 100_000          // байт/с: человек что-то качает
	sweepPeriod = 60 * time.Second // как часто планировщик смотрит, не пора ли
	searchPause = 2 * time.Minute  // «заморозка» ищет замену не чаще
	autoWin     = freezeSec + 2
)

var (
	// probeEvery — пауза между лёгкими проверками при простое (в тестах короче).
	probeEvery = 30 * time.Second
	autoTick   = time.Second
)

// speedRun — идущий тест скорости.
type speedRun struct {
	api.SpeedRun
	cancel context.CancelFunc
}

// ---- качество ----

func (c *Controller) qualityOn() bool { return c.s.Metric == api.MetricQuality }

// qualityLocked — оценка сервера id при пинге ping (0 — не проверялся, -1 — не ответил).
func (c *Controller) qualityLocked(id string, ping int, now time.Time) api.Quality {
	s := c.s
	speedMax := float64(max(s.QSpeedMax, 1))
	full := float64(s.QPingFull)
	zero := max(float64(s.QPingZero), full+1)
	q := api.Quality{Uptime: -1}

	var fresh *api.SpeedPoint
	if pts := c.histLocked().Speeds[id]; len(pts) > 0 {
		last := pts[len(pts)-1]
		q.At = last.At
		if last.Mbps > 0 {
			q.Mbps, q.SizeMb = last.Mbps, last.Mb
			if now.UnixMilli()-last.At < speedFresh.Milliseconds() {
				fresh = &last
			}
		}
	}
	since := now.Add(-24 * time.Hour).Truncate(time.Hour).Unix()
	ok, total := 0, 0
	for _, b := range c.stats[id] {
		if b.Hour >= since {
			ok, total = ok+b.OK, total+b.OK+b.Fail
		}
	}
	stab := 0.0
	switch {
	case total > 0:
		q.Uptime = ok * 100 / total
		stab = float64(ok) / float64(total)
	case ping > 0:
		stab = 1 // истории нет, но сейчас отвечает
	}
	if ping > 0 {
		q.PingPts = int(clamp01((zero-float64(ping))/(zero-full)) * 30)
	}
	q.StabPts = int(stab * 20)
	if fresh != nil {
		q.SpeedPts = int(clamp01(fresh.Mbps/speedMax) * 50)
		q.Complete = true
	}
	if ping >= 0 {
		q.Score = min(q.SpeedPts+q.PingPts+q.StabPts, 100)
	}
	return q
}

func clamp01(v float64) float64 { return min(max(v, 0), 1) }

// scorer — оценка для выбора сервера в режиме «Качество», nil в режиме «Задержка».
func (c *Controller) scorer(e *engine.Engine) scorer {
	c.mu.Lock()
	on := c.qualityOn()
	c.mu.Unlock()
	if !on {
		return nil
	}
	return func(tag string, ms int) int {
		p, ok := e.Profile(tag)
		if !ok {
			return 0
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.qualityLocked(p.ID(), ms, time.Now()).Score
	}
}

// recordSpeedLocked запоминает замер скорости сервера id (0 — не удалось).
func (c *Controller) recordSpeedLocked(id string, mbps float64, mb int, now time.Time) {
	h := c.histLocked()
	list := append(h.Speeds[id], api.SpeedPoint{At: now.UnixMilli(), Mbps: float64(int(mbps*10+0.5)) / 10, Mb: mb})
	if len(list) > speedHist {
		list = slices.Clone(list[len(list)-speedHist:])
	}
	h.Speeds[id] = list
	c.statsDirty = true
}

// freshMbpsLocked — скорость по замеру не старше autoFresh, ok=false — такого нет.
func (c *Controller) freshMbpsLocked(id string, now time.Time) (float64, bool) {
	pts := c.histLocked().Speeds[id]
	if len(pts) == 0 || now.UnixMilli()-pts[len(pts)-1].At >= autoFresh.Milliseconds() {
		return 0, false
	}
	return pts[len(pts)-1].Mbps, true
}

// speedAllowedLocked — у сервера id можно мерить скорость: подписка не запрещает.
func (c *Controller) speedAllowedLocked(source string) bool {
	if source == "" {
		return true
	}
	s := c.subLocked(source)
	return s == nil || !s.NoSpeedTest
}

// QualityHist — замеры скорости и последние проверки пинга всех серверов, для экрана «Качество».
func (c *Controller) QualityHist() api.QualityHist {
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.histLocked()
	out := api.QualityHist{Speeds: map[string][]api.SpeedPoint{}, Pings: map[string][]int{}}
	for _, e := range c.entriesLocked() {
		id := e.p.ID()
		if s := h.Speeds[id]; len(s) > 0 {
			out.Speeds[id] = slices.Clone(s)
		}
		if p := h.Pings[id]; len(p) > 0 {
			if len(p) > 30 {
				p = p[len(p)-30:]
			}
			pts := make([]int, len(p))
			for i, x := range p {
				pts[i] = int(x[1])
			}
			out.Pings[id] = pts
		}
	}
	return out
}

// ---- тест скорости ----

// SpeedTest проверяет скорость серверов ids по одному. all — «Проверить все»: недоступные
// по пингу пропускаются, а время плановой проверки сдвигается. Возвращается сразу,
// ход виден в Status().Speed.
func (c *Controller) SpeedTest(ids []string, title string, all bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.e == nil {
		return errors.New("сначала подключитесь: скорость меряется через ядро")
	}
	if c.run != nil {
		if !c.run.Sweep {
			return errors.New("тест скорости уже идёт")
		}
		c.run.cancel() // плановая проверка уступает ручной
		c.run = nil
	}
	list := c.speedListLocked(ids)
	if len(list) == 0 {
		return errors.New("нет серверов, у которых можно проверить скорость")
	}
	c.startRunLocked(c.e, list, title, all, false)
	return nil
}

// speedListLocked — id из ids (все, если пусто), которые включены, есть в ядре и разрешают тест.
func (c *Controller) speedListLocked(ids []string) []string {
	var out []string
	for _, e := range c.entriesLocked() {
		id := e.p.ID()
		if e.off != "" || !c.speedAllowedLocked(e.source) || slices.Contains(out, id) || c.tagByIDLocked(id) == "" {
			continue
		}
		if len(ids) == 0 || slices.Contains(ids, id) {
			out = append(out, id)
		}
	}
	return out
}

// StopSpeed останавливает тест скорости. Уже сделанные замеры остаются.
func (c *Controller) StopSpeed() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.run != nil {
		c.run.cancel()
		c.run = nil
		slog.Info("тест скорости остановлен")
	}
}

func (c *Controller) startRunLocked(e *engine.Engine, ids []string, title string, all, sweep bool) {
	ctx, cancel := context.WithCancel(context.Background())
	mb := c.s.SpeedTestMb
	size := int64(mb) * 1_000_000
	r := &speedRun{SpeedRun: api.SpeedRun{Title: title, IDs: ids, Planned: size * int64(len(ids)), Sweep: sweep}, cancel: cancel}
	c.run = r
	slog.Info("тест скорости", "title", title, "servers", len(ids), "mb", mb)
	go func() {
		defer cancel()
		measured, finished := 0, false
		defer func() {
			c.mu.Lock()
			if c.run == r {
				c.run = nil
			}
			if finished && all {
				c.s.SweepLastAt = time.Now()
				c.saveLocked()
			}
			c.mu.Unlock()
			c.saveStats()
			if finished {
				slog.Info("тест скорости завершён", "title", title, "measured", measured)
			} else {
				slog.Info("тест скорости прерван", "title", title, "measured", measured)
			}
		}()
		for i, id := range ids {
			if ctx.Err() != nil {
				return
			}
			c.mu.Lock()
			if c.e != e || c.run != r {
				c.mu.Unlock()
				return
			}
			tag := c.tagByIDLocked(id)
			r.Index, r.Current, r.Bytes, r.Live = i, id, 0, 0
			c.mu.Unlock()
			if tag == "" {
				continue
			}
			// Свежий пинг — для качества; недоступный в прогоне по всем не ждёт тайм-аута
			if d := c.measure(e, tag); d <= 0 && all {
				c.mu.Lock()
				r.Planned -= size
				c.mu.Unlock()
				continue
			}
			mbps, err := e.Download(ctx, tag, size, speedLimit, func(b int64, live float64) {
				c.mu.Lock()
				r.Bytes, r.Live = b, live
				c.mu.Unlock()
			})
			if ctx.Err() != nil {
				return
			}
			name := c.name(e, tag)
			if err != nil {
				slog.Warn("тест скорости: не удалось", "server", name, "err", err)
			} else {
				slog.Info("тест скорости", "server", name, "mbps", fmt.Sprintf("%.1f", mbps))
			}
			c.mu.Lock()
			c.recordSpeedLocked(id, mbps, mb, time.Now())
			r.Done += r.Bytes
			r.Bytes, r.Live = 0, 0
			c.mu.Unlock()
			measured++
		}
		finished = true
	}()
}

// ---- автопроверка и плановая проверка ----

// feedAutoLocked — каждую секунду из sampleLocked: трафик текущего сервера без тестов скорости.
func (c *Controller) feedAutoLocked(cur string, down, up int64) {
	if cur != c.acTag {
		c.acTag, c.acWin = cur, nil // новый сервер — новое окно
	}
	c.acWin = append(c.acWin, [2]int64{down, up})
	if len(c.acWin) > autoWin {
		c.acWin = slices.Clone(c.acWin[len(c.acWin)-autoWin:])
	}
}

// autoCheck привязывает поиск по скорости к серверу и правилам на момент замера.
type autoCheck struct {
	selection
	cur string
}

func (c *Controller) autoCheckValidLocked(check autoCheck) bool {
	return check.selection == c.selectionLocked() && c.qualityOn() && c.s.AutoCheck && c.run == nil &&
		check.mode != api.ModeManual && check.mode != api.ModeRoutes && check.e.Current() == check.cur
}

func (c *Controller) setAuto(check autoCheck, kind, text string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.autoCheckValidLocked(check) {
		return false
	}
	c.auto = &api.AutoStatus{Kind: kind, Text: text, At: time.Now()}
	return true
}

// autoLoop — автопроверка текущего сервера и плановая проверка всех, пока ядро e работает.
func (c *Controller) autoLoop(e *engine.Engine, stop chan struct{}) {
	nextProbe := time.Now().Add(15 * time.Second)
	nextSweep := time.Now().Add(sweepPeriod)
	var lastSearch time.Time
	t := time.NewTicker(autoTick)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		c.mu.Lock()
		if c.e != e {
			c.mu.Unlock()
			return
		}
		on, auto := c.qualityOn(), c.s.AutoCheck
		if !on || !auto {
			c.auto = nil
		}
		c.mu.Unlock()
		if on && time.Now().After(nextSweep) {
			nextSweep = time.Now().Add(sweepPeriod)
			c.sweepTick(e)
		}
		if on && auto {
			c.autoTick(e, &nextProbe, &lastSearch)
		}
	}
}

// sweepTick — пора ли плановая проверка. Идущая плановая уступает, если человек начал качать.
func (c *Controller) sweepTick(e *engine.Engine) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.e != e {
		return
	}
	busy := true
	if s := c.smp; s != nil && len(s.speed) >= sweepIdle {
		busy = slices.ContainsFunc(s.speed[len(s.speed)-sweepIdle:], func(x [2]int64) bool { return x[0] > sweepBusy })
	}
	if r := c.run; r != nil {
		if r.Sweep && busy {
			slog.Info("идёт загрузка — плановая проверка приостановлена, продолжу позже")
			r.cancel()
			c.run = nil
		}
		return
	}
	s := c.s
	if !s.Sweep || busy || time.Now().Before(s.SweepLastAt.Add(time.Duration(s.SweepHours)*time.Hour)) {
		return
	}
	// Меряем тех, чей замер старше половины интервала: прерванный обход продолжается с места
	stale := time.Now().Add(-time.Duration(s.SweepHours) * time.Hour / 2).UnixMilli()
	var ids []string
	for _, id := range c.speedListLocked(nil) {
		if pts := c.histLocked().Speeds[id]; len(pts) == 0 || pts[len(pts)-1].At < stale {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		c.s.SweepLastAt = time.Now()
		c.saveLocked()
		return
	}
	slog.Info("плановая проверка скорости", "servers", len(ids))
	c.startRunLocked(e, ids, "Плановая проверка", true, true)
}

// autoTick — одна секунда автопроверки, как AutoCheck.tick в Android-версии.
func (c *Controller) autoTick(e *engine.Engine, nextProbe *time.Time, lastSearch *time.Time) {
	now := time.Now()
	c.mu.Lock()
	if c.e != e {
		c.mu.Unlock()
		return
	}
	cur := e.Current()
	check := autoCheck{c.selectionLocked(), cur}
	if !c.autoCheckValidLocked(check) {
		c.mu.Unlock()
		return
	}
	win := slices.Clone(c.acWin)
	if c.acTag != cur {
		win = nil
	}
	slow := float64(c.s.SlowMbps)
	mb := c.s.SpeedTestMb
	curID, curName, allowed := "", "", false
	if p, ok := e.Profile(cur); ok {
		curID, curName = p.ID(), p.Name
		for _, en := range c.entriesLocked() {
			if en.p.ID() == curID {
				allowed = c.speedAllowedLocked(en.source)
				break
			}
		}
	}
	c.mu.Unlock()
	if curID == "" {
		return
	}

	// «Заморозка»: отдаём, а в ответ тишина. Большая отдача (загрузка файла) — не заморозка.
	freeze := false
	if len(win) >= freezeSec {
		var up, down int64
		for _, x := range win[len(win)-freezeSec:] {
			down, up = down+x[0], up+x[1]
		}
		if up > 4000 && up <= 200_000 && down < 1000 && now.Sub(*lastSearch) >= searchPause {
			slog.Warn("автопроверка: похоже на заморозку — проверяю", "server", curName, "up", up, "down", down)
			freeze = true
			c.mu.Lock()
			c.acWin = nil
			c.mu.Unlock()
		}
	}

	// Идёт загрузка — скорость видна без тестов
	if !freeze && len(win) >= 5 {
		last := win[len(win)-5:]
		if !slices.ContainsFunc(last, func(x [2]int64) bool { return x[0] < busyBps }) {
			var sum int64
			for _, x := range last {
				sum += x[0]
			}
			if mbps := float64(sum) * 8 / 1e6 / 5; mbps >= slow {
				c.setAuto(check, "ok", "Скорость в норме · "+fmtMbps(mbps))
				*nextProbe = now.Add(probeEvery)
				return
			}
		}
	}

	// Простой — лёгкая проверка по расписанию
	if !freeze && now.Before(*nextProbe) {
		return
	}
	*nextProbe = now.Add(probeEvery)
	probe, _ := e.Download(context.Background(), cur, probeBytes, probeLimit, nil)
	c.mu.Lock()
	valid := c.autoCheckValidLocked(check)
	c.mu.Unlock()
	if !valid {
		return
	}
	slog.Debug("автопроверка: лёгкая проверка", "server", curName, "mbps", fmt.Sprintf("%.1f", probe))
	if freeze && probe > 0 {
		slog.Info("автопроверка: заморозка не подтвердилась", "server", curName, "mbps", fmt.Sprintf("%.1f", probe))
	}
	switch {
	case probe <= 0:
		why := "не отвечает на проверку"
		kind := api.SwitchSlow
		if freeze {
			why, kind = "заморозка: данные не идут", api.SwitchFreeze
		}
		// Неудачный замер роняет качество сервера: выбор по качеству на него не вернётся
		c.mu.Lock()
		c.recordSpeedLocked(curID, 0, mb, now)
		c.mu.Unlock()
		if now.Sub(*lastSearch) < searchPause {
			return
		}
		*lastSearch = now
		c.search(check, curID, curName, 0, kind, why)
	case probe < slow && allowed:
		// Маленький пакет занижает скорость — подтверждаем полным замером
		c.mu.Lock()
		full, ok := c.freshMbpsLocked(curID, now)
		c.mu.Unlock()
		if !ok || full >= slow {
			full, _ = e.Download(context.Background(), cur, int64(mb)*1_000_000, speedLimit, nil)
			c.mu.Lock()
			c.recordSpeedLocked(curID, full, mb, time.Now())
			c.mu.Unlock()
		}
		if full < slow {
			*lastSearch = now
			c.search(check, curID, curName, full, api.SwitchSlow, "медленно: "+fmtMbps(full))
		} else {
			c.setAuto(check, "ok", "Скорость в норме · "+fmtMbps(full))
		}
	default:
		c.setAuto(check, "ok", "Сервер отвечает · проверено")
	}
	*nextProbe = time.Now().Add(probeEvery)
}

// autoCand — кандидат на замену при поиске.
type autoCand struct {
	id, tag string
}

// candidatesLocked для автопроверки: рабочие по последнему пингу, с разрешённым тестом, лучшие
// по качеству сначала. В «Приоритете» — блок текущего, а блоки ниже, только если текущий мёртв.
func (c *Controller) autoCandsLocked(curID string, dead bool) []autoCand {
	now := time.Now()
	pings := c.pingByIDLocked()
	allowed := map[string]bool{}
	for _, e := range c.entriesLocked() {
		if e.off == "" && c.speedAllowedLocked(e.source) {
			allowed[e.p.ID()] = true
		}
	}
	ok := func(id string) bool { return id != curID && pings[id] > 0 && allowed[id] && c.tagByIDLocked(id) != "" }
	rank := func(list []cand, b *api.Block) []cand {
		var out []cand
		for _, p := range list {
			if ok(p.id) && (b == nil || passes(*b, pings[p.id])) {
				out = append(out, p)
			}
		}
		slices.SortStableFunc(out, func(a, z cand) int {
			return c.qualityLocked(z.id, pings[z.id], now).Score - c.qualityLocked(a.id, pings[a.id], now).Score
		})
		return out
	}
	pool := c.poolLocked()
	var picked []cand
	if c.s.Mode == api.ModePriority {
		blocks := c.blocksLocked()
		idx := slices.IndexFunc(blocks, func(b api.Block) bool {
			return slices.ContainsFunc(c.candidatesLocked(b, pool), func(p cand) bool { return p.id == curID })
		})
		if idx < 0 {
			picked = rank(pool, nil) // текущий не входит ни в один блок
		} else {
			picked = rank(c.candidatesLocked(blocks[idx], pool), &blocks[idx])
			for i := idx + 1; dead && i < len(blocks); i++ {
				picked = append(picked, rank(c.candidatesLocked(blocks[i], pool), &blocks[i])...)
			}
		}
	} else {
		picked = rank(pool, nil)
	}
	var out []autoCand
	seen := map[string]bool{}
	for _, p := range picked {
		if !seen[p.id] {
			seen[p.id] = true
			out = append(out, autoCand{p.id, c.tagByIDLocked(p.id)})
		}
	}
	return out
}

// search ищет сервер быстрее порога и переключает на него новые соединения.
func (c *Controller) search(check autoCheck, curID, curName string, curMbps float64, kind, why string) {
	c.mu.Lock()
	if !c.autoCheckValidLocked(check) {
		c.mu.Unlock()
		return
	}
	slow := float64(c.s.SlowMbps)
	mb := c.s.SpeedTestMb
	cands := c.autoCandsLocked(curID, curMbps < 1)
	now := time.Now()
	type best struct {
		c    autoCand
		mbps float64
	}
	var known *best
	var todo []autoCand
	for _, a := range cands {
		if m, ok := c.freshMbpsLocked(a.id, now); ok {
			if known == nil || m > known.mbps {
				known = &best{a, m}
			}
		} else if len(todo) < maxCands {
			todo = append(todo, a)
		}
	}
	c.mu.Unlock()
	title := why
	if r := []rune(why); len(r) > 0 {
		title = strings.ToUpper(string(r[0])) + string(r[1:])
	}

	// switchTo вызывается под selMu: иначе выбор по качеству успеет переключить первым
	// по только что записанному замеру, и в «Статистике» не будет видно, что ушли из-за медленного.
	switchTo := func(b best, note string) {
		c.autoSwitchSelLocked(check, b.c.tag, kind, why+" → "+fmtMbps(b.mbps)+note, b.mbps)
	}
	// 1. Уже знаем быстрый сервер по свежему замеру — переходим без тестов
	if known != nil && known.mbps >= slow {
		c.selMu.Lock()
		switchTo(*known, " (замер за 10 мин)")
		c.selMu.Unlock()
		return
	}
	// 2. Меряем тех, кого давно не проверяли; первый быстрее порога — наш
	slog.Info("автопроверка: ищу сервер быстрее", "server", curName, "why", why, "candidates", len(todo))
	top := known
	for i, a := range todo {
		if !c.setAuto(check, "searching", fmt.Sprintf("%s — ищем сервер быстрее · %d из %d", title, i+1, len(todo))) {
			return
		}
		m, _ := check.e.Download(context.Background(), a.tag, int64(mb)*1_000_000, speedLimit, nil)
		c.selMu.Lock()
		c.mu.Lock()
		c.recordSpeedLocked(a.id, m, mb, time.Now())
		c.mu.Unlock()
		if top == nil || m > top.mbps {
			top = &best{a, m}
		}
		if m >= slow {
			switchTo(best{a, m}, "")
			c.selMu.Unlock()
			return
		}
		c.selMu.Unlock()
	}
	// 3. До порога не дотянул никто — лучший, если он заметно быстрее текущего
	if top != nil && top.mbps >= curMbps*1.5 && top.mbps >= curMbps+1 {
		c.selMu.Lock()
		switchTo(*top, " (лучший из проверенных)")
		c.selMu.Unlock()
		return
	}
	if len(todo) == 0 {
		c.setAuto(check, "network", fmt.Sprintf("Медленно (%s) · быстрее нет среди проверенных за 10 мин", fmtMbps(curMbps)))
		return
	}
	c.mu.Lock()
	if !c.autoCheckValidLocked(check) {
		c.mu.Unlock()
		return
	}
	c.auto = &api.AutoStatus{Kind: "network", At: time.Now(), Text: fmt.Sprintf("Проверено %d — все не быстрее. Похоже, проблема в сети", len(todo))}
	c.recordSwitchLocked(api.SwitchEvent{At: time.Now(), To: fmt.Sprintf("Проверено %d · остаёмся на «%s»", len(todo), curName),
		Kind: api.SwitchNetwork, Reason: "похоже, проблема в сети"})
	c.mu.Unlock()
	c.saveStats()
}

// autoSwitchSelLocked переключает новые соединения с cur на tag, если за время поиска ничего не поменялось.
// Как и любое переключение, меняет только цель балансировщика: TUN и открытые соединения живут.
// Вызывается под selMu, чтобы не столкнуться с выбором по режиму.
func (c *Controller) autoSwitchSelLocked(check autoCheck, tag, kind, reason string, mbps float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.autoCheckValidLocked(check) {
		return
	}
	if err := check.e.Use(tag); err != nil {
		slog.Warn("автопроверка: не переключился", "err", err)
		return
	}
	c.recordServerSwitchLocked(c.nameLocked(check.cur), c.nameLocked(tag), kind, reason)
	c.auto = &api.AutoStatus{Kind: "ok", Text: "Переключились · " + fmtMbps(mbps), At: c.sw.At}
	slog.Info("автопроверка: новые соединения идут через другой сервер, открытые и TUN не тронуты",
		"from", c.sw.From, "to", c.sw.To, "reason", reason)
	go c.saveStats()
}

func fmtMbps(v float64) string {
	if v >= 10 {
		return fmt.Sprintf("%d Мбит/с", int(v))
	}
	return strings.Replace(fmt.Sprintf("%.1f Мбит/с", v), ".", ",", 1)
}
