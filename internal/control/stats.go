package control

import (
	"cmp"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/engine"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Статистика, как Stats.kt в Android-версии: скорость, трафик по дням, время на серверах,
// история пинга и переключений. Скорость живёт только в памяти, остальное — в stats.json.
// Проверки по часам (pingBucket) нужны ещё и блоку «Самые стабильные».

const (
	statsDays    = 7   // проверки и время на серверах
	trafficDays  = 62  // трафик по дням
	speedPoints  = 60  // секунд на графике скорости
	pingPoints   = 120 // проверок каждого сервера
	switchEvents = 100
)

type pingBucket struct {
	Hour     int64 `json:"hour"` // начало часа, unix-секунды
	OK       int   `json:"ok"`
	Fail     int   `json:"fail"`
	SumDelay int64 `json:"sumDelay"` // мс, по успешным
}

// usageBucket — сколько секунд сервер был текущим и сколько через него прошло за час.
type usageBucket struct {
	Hour    int64 `json:"hour"`
	Seconds int64 `json:"sec"`
	Down    int64 `json:"down"`
	Up      int64 `json:"up"`
}

// history — сохраняемая часть статистики, кроме проверок по часам (они в Controller.stats).
type history struct {
	Pings    map[string][][2]int64       `json:"pings"` // id → [unix-секунды, мс]
	Daily    map[string][2]int64         `json:"daily"` // день → [загрузка, отдача]
	Usage    map[string][]usageBucket    `json:"usage"`
	Names    map[string]string           `json:"names"` // id → название, чтобы топ не терял удалённые серверы
	Switches []api.SwitchEvent           `json:"switches"`
	Speeds   map[string][]api.SpeedPoint `json:"speeds"` // замеры скорости, с 0.5
}

// statsFile — stats.json. До 0.4.6 файл был просто картой проверок по часам.
type statsFile struct {
	V       int                     `json:"v"`
	Buckets map[string][]pingBucket `json:"buckets"`
	history
}

type retiredServer struct {
	id, name string
	reports  []*engine.Closure
}

// sampler — счётчики ядра на прошлой секунде, чтобы считать прирост.
type sampler struct {
	retired map[string]retiredServer
	e       *engine.Engine
	prev    map[string][2]int64 // тег → [отдача, загрузка] по счётчикам ядра
	self    map[string][2]int64 // тег → [отдача, загрузка] самой службы
	speed   [][2]int64
	session [2]int64
}

func (c *Controller) statsPath() string { return filepath.Join(c.dir, "stats.json") }

func (c *Controller) histLocked() *history {
	h := &c.hist
	if h.Pings == nil {
		h.Pings = map[string][][2]int64{}
	}
	if h.Daily == nil {
		h.Daily = map[string][2]int64{}
	}
	if h.Usage == nil {
		h.Usage = map[string][]usageBucket{}
	}
	if h.Names == nil {
		h.Names = map[string]string{}
	}
	if h.Switches == nil {
		h.Switches = []api.SwitchEvent{}
	}
	if h.Speeds == nil {
		h.Speeds = map[string][]api.SpeedPoint{}
	}
	return h
}

func (c *Controller) loadStats() {
	raw, err := os.ReadFile(c.statsPath())
	if err != nil {
		return
	}
	var f statsFile
	if json.Unmarshal(raw, &f) == nil && f.V >= 2 {
		if f.Buckets != nil {
			c.stats = f.Buckets
		}
		c.hist = f.history
		return
	}
	var m map[string][]pingBucket
	if json.Unmarshal(raw, &m) == nil {
		c.stats = m
	}
}

// saveStats пишет статистику на диск (после проверки всех серверов, раз в минуту и при остановке).
func (c *Controller) saveStats() {
	c.saveMu.Lock()
	defer c.saveMu.Unlock()
	c.mu.Lock()
	c.updateClosuresLocked()
	raw, err := json.Marshal(statsFile{V: 2, Buckets: c.stats, history: *c.histLocked()})
	c.statsDirty = false
	c.mu.Unlock()
	if err != nil {
		return
	}
	tmp := c.statsPath() + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		os.Rename(tmp, c.statsPath())
	}
}

// recordPingLocked учитывает проверку сервера id (по id профиля): ms > 0 — ответил.
func (c *Controller) recordPingLocked(id string, ms int, now time.Time) {
	hour := now.Truncate(time.Hour).Unix()
	list := c.stats[id]
	if n := len(list); n == 0 || list[n-1].Hour != hour {
		list = append(list, pingBucket{Hour: hour})
	}
	b := &list[len(list)-1]
	if ms > 0 {
		b.OK++
		b.SumDelay += int64(ms)
	} else {
		b.Fail++
	}
	cut := now.Add(-statsDays * 24 * time.Hour).Unix()
	for len(list) > 0 && list[0].Hour < cut {
		list = list[1:]
	}
	c.stats[id] = list

	h := c.histLocked()
	pts := append(h.Pings[id], [2]int64{now.Unix(), int64(ms)})
	if len(pts) > pingPoints {
		pts = slices.Clone(pts[len(pts)-pingPoints:])
	}
	h.Pings[id] = pts
	c.statsDirty = true
}

// recordSwitchLocked добавляет переключение в историю.
func (c *Controller) recordSwitchLocked(ev api.SwitchEvent) {
	h := c.histLocked()
	h.Switches = append([]api.SwitchEvent{ev}, h.Switches...)
	if len(h.Switches) > switchEvents {
		delete(c.pending, h.Switches[switchEvents].Connections)
		h.Switches = h.Switches[:switchEvents]
	}
	c.statsDirty = true
}

// recordServerSwitchLocked обновляет последнее переключение службой и историю вместе.
func (c *Controller) recordServerSwitchLocked(from, to, kind, reason string, reports ...*engine.Closure) {
	c.sw = &api.Switch{At: time.Now(), From: from, To: to, Reason: reason}
	c.recordHandoverLocked(api.SwitchEvent{At: c.sw.At, From: from, To: to, Kind: kind, Reason: reason}, reports...)
}

func closureCounts(reports []*engine.Closure) *api.ConnectionCount {
	count := new(api.ConnectionCount)
	for _, r := range reports {
		if r != nil {
			count.Total += r.Total()
			count.Closed += r.Closed()
		}
	}
	return count
}

func (c *Controller) recordHandoverLocked(ev api.SwitchEvent, reports ...*engine.Closure) {
	count := closureCounts(reports)
	ev.Connections = count
	c.recordSwitchLocked(ev)
	slog.Info("смена цели", "from", ev.From, "to", ev.To, "reason", ev.Reason, "mode", c.s.Mode, "switch", ev.At.UnixNano(), "total", count.Total, "closed", count.Closed)
	if count.Closed < count.Total {
		if c.pending == nil {
			c.pending = make(map[*api.ConnectionCount][]*engine.Closure)
		}
		c.pending[count] = reports
	}
}

// Опрашиваем только незавершённые смены вместе со статистикой. Снимки,
// уже отданные интерфейсу, остаются неизменными. У двух быстрых переходов
// могут совпасть и время, и серверы, но не указатель на снимок.
func (c *Controller) updateClosuresLocked() {
	if len(c.pending) == 0 {
		return
	}
	for i := range c.hist.Switches {
		ev := &c.hist.Switches[i]
		batch, ok := c.pending[ev.Connections]
		if !ok {
			continue
		}
		next := closureCounts(batch)
		if next.Closed == ev.Connections.Closed {
			continue
		}
		delete(c.pending, ev.Connections)
		ev.Connections = next
		c.statsDirty = true
		if next.Closed == next.Total {
			slog.Info("соединения закрыты", "switch", ev.At.UnixNano(), "total", next.Total, "closed", next.Closed)
		} else {
			c.pending[next] = batch
		}
	}
}

// switchKind — вид переключения по причине, которую дал селектор.
func switchKind(reason, cause string) string {
	switch {
	case cause != "":
		return api.SwitchSettings
	case reason == "не отвечал" || reason == "нет рабочих серверов":
		return api.SwitchFail
	case reason == "самый быстрый" || strings.HasPrefix(reason, "быстрее") ||
		reason == "лучшее качество" || strings.HasPrefix(reason, "качество"):
		return api.SwitchFaster
	}
	return api.SwitchPriority
}

// startSamplerLocked начинает считать скорость и трафик нового подключения.
func (c *Controller) startSamplerLocked(e *engine.Engine, stop chan struct{}) {
	c.smp = &sampler{e: e, prev: map[string][2]int64{}, self: map[string][2]int64{}}
	c.acWin, c.acTag = nil, ""
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-t.C:
				c.mu.Lock()
				if c.e == e {
					c.sampleLocked(now)
				}
				c.mu.Unlock()
			}
		}
	}()
}

// sampleLocked — раз в секунду: прирост счётчиков ядра по каждому серверу.
// Трафик учитывается тому серверу, через который он прошёл, время — текущему.
func (c *Controller) sampleLocked(now time.Time) {
	c.updateClosuresLocked()
	c.collectTrafficLocked(now, true)
}

func (c *Controller) collectTrafficLocked(now time.Time, tick bool) {
	s := c.smp
	if s == nil {
		return
	}
	h := c.histLocked()
	cur := s.e.Current()
	active := c.activeTagsLocked(s.e) // время — серверам, через которые идут новые соединения
	routes := c.s.Mode == api.ModeRoutes
	hour := now.Truncate(time.Hour).Unix()
	var down, up int64
	seen := map[string]bool{}
	tags := s.e.Tags()
	for tag := range s.retired {
		tags = append(tags, tag)
	}
	for _, tag := range tags {
		var id, name string
		if retired, ok := s.retired[tag]; ok {
			id, name = retired.id, retired.name
			// Проверка до чтения счётчика исключает потерю последних байтов.
			pending := slices.ContainsFunc(retired.reports, func(r *engine.Closure) bool { return r != nil && r.Closed() < r.Total() })
			if !pending {
				delete(s.retired, tag)
			}
		} else if p, ok := s.e.Profile(tag); ok {
			id, name = p.ID(), p.Name
		} else {
			continue
		}
		seen[tag] = true
		// Пинг, тест скорости и обновления идут через этот же сервер — это не трафик человека
		// Ядро считает байты не точно так же, как служба свои: отданного по счётчику ядра
		// выходит меньше, чем записала служба, и вычитание съедало бы отдачу программ.
		// Поэтому вычитается только загрузка (пинг, тест скорости, обновления) —
		// посекундно и не ниже нуля; отдача пинга — сотни байт, она остаётся в счёте
		su, sd := s.e.SelfBytes(tag)
		u, d := s.e.Traffic(tag)
		old, was := s.prev[tag], s.self[tag]
		s.prev[tag], s.self[tag] = [2]int64{u, d}, [2]int64{su, sd}
		selfNow := su - was[0] + sd - was[1]
		du, dd := max(0, u-old[0]), max(0, d-old[1]-(sd-was[1]))
		up, down = up+du, down+dd
		if tick && tag == cur {
			c.feedAutoLocked(cur, dd, du)
		}
		on := tick && slices.Contains(active, tag)
		if routes && (du+dd == 0 || selfNow > 0 && du+dd < 2048+selfNow/2) {
			// В «Маршрутах» серверов несколько сразу: время — только секундам, когда
			// программы маршрута что-то передавали, иначе сумма набегает больше суток.
			// Ядро считает байты не совсем так, как служба свои (пинг), поэтому в секунду
			// проверки мелкий остаток за трафик программ не принимается
			on = false
		}
		if !on && du == 0 && dd == 0 {
			continue
		}
		h.Names[id] = name
		list := h.Usage[id]
		if n := len(list); n == 0 || list[n-1].Hour != hour {
			list = append(list, usageBucket{Hour: hour})
		}
		b := &list[len(list)-1]
		b.Down += dd
		b.Up += du
		if on {
			b.Seconds++
		}
		h.Usage[id] = list
	}
	for tag := range s.prev {
		if !seen[tag] {
			delete(s.prev, tag) // сервер убран из ядра при обновлении подписки
			delete(s.self, tag)
		}
	}
	if tick {
		s.speed = append(s.speed, [2]int64{down, up})
	}
	if len(s.speed) > speedPoints {
		s.speed = slices.Clone(s.speed[len(s.speed)-speedPoints:])
	}
	if down == 0 && up == 0 {
		return
	}
	s.session[0] += down
	s.session[1] += up
	day := now.Format(time.DateOnly)
	t := h.Daily[day]
	h.Daily[day] = [2]int64{t[0] + down, t[1] + up}
	c.statsDirty = true
}

// trimStatsLocked убирает старое: дни трафика и часы использования.
func (c *Controller) trimStatsLocked(now time.Time) {
	h := c.histLocked()
	if len(h.Daily) > trafficDays {
		days := make([]string, 0, len(h.Daily))
		for d := range h.Daily {
			days = append(days, d)
		}
		sort.Strings(days)
		for _, d := range days[:len(days)-trafficDays] {
			delete(h.Daily, d)
		}
	}
	cut := now.Add(-statsDays * 24 * time.Hour).Unix()
	for id, list := range h.Usage {
		i := 0
		for i < len(list) && list[i].Hour < cut {
			i++
		}
		if i == len(list) {
			delete(h.Usage, id)
		} else if i > 0 {
			h.Usage[id] = slices.Clone(list[i:])
		}
	}
	for id := range h.Pings {
		if len(c.stats[id]) == 0 && len(h.Usage[id]) == 0 {
			delete(h.Pings, id)
		}
	}
	for id := range h.Names {
		if len(h.Usage[id]) == 0 {
			delete(h.Names, id)
		}
	}
	cutMs := now.Add(-statsDays * 24 * time.Hour).UnixMilli()
	for id, list := range h.Speeds {
		i := 0
		for i < len(list) && list[i].At < cutMs {
			i++
		}
		if i == len(list) {
			delete(h.Speeds, id)
		} else if i > 0 {
			h.Speeds[id] = slices.Clone(list[i:])
		}
	}
}

// Stats — снимок для экрана «Статистика».
func (c *Controller) Stats() api.Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.updateClosuresLocked()
	now := time.Now()
	h := c.histLocked()
	out := api.Stats{On: c.e != nil, Speed: [][2]int64{}, Daily: map[string][2]int64{},
		Periods: map[string]api.StatPeriod{}, Checks: c.s.CheckSec, Switch: slices.Clone(h.Switches)}
	if s := c.smp; s != nil {
		out.Speed = slices.Clone(s.speed)
		out.Session = s.session
	}
	since := now.AddDate(0, 0, -35).Format(time.DateOnly) // окну хватает месяца и недели
	for d, t := range h.Daily {
		if d >= since {
			out.Daily[d] = t
		}
	}
	names := map[string]string{}
	var order []string
	cur := ""
	for _, e := range c.entriesLocked() {
		id := e.p.ID()
		if _, ok := names[id]; !ok {
			order = append(order, id)
		}
		names[id] = e.p.Name
	}
	pingOf := func(id string) api.StatPing {
		pts := h.Pings[id]
		if len(pts) > 60 {
			pts = pts[len(pts)-60:]
		}
		ping := api.StatPing{ID: id, Name: cmp.Or(names[id], h.Names[id]), Points: make([]int, len(pts))}
		for i, p := range pts {
			ping.Points[i] = int(p[1])
		}
		return ping
	}
	switch {
	case c.s.Mode == api.ModeRoutes:
		// «Текущий сервер» обычных режимов маршрутам не нужен: у каждого свой
		if c.e != nil {
			for _, r := range c.s.Routes {
				t := c.e.RouteTarget(xconf.RouteTag(r.ID))
				var ping api.StatPing
				if p, ok := c.e.Profile(t); ok {
					ping = pingOf(p.ID())
				} else {
					ping = api.StatPing{Points: []int{}, Fallback: api.FallbackBlock}
					if t == xconf.DirectTag {
						ping.Fallback = api.FallbackDirect
					}
				}
				ping.Route, ping.RouteID, ping.Color = r.Name, r.ID, r.Color
				out.Pings = append(out.Pings, ping)
			}
		}
	case c.e != nil:
		if p, ok := c.e.Profile(c.e.Current()); ok {
			cur = p.ID()
		}
	default:
		if _, ok := names[c.s.Selected]; ok {
			cur = c.s.Selected
		}
	}
	if cur != "" {
		ping := pingOf(cur)
		out.Ping = &ping
	}
	for _, hours := range []int{24, 168} {
		from := now.Add(-time.Duration(hours) * time.Hour).Truncate(time.Hour).Unix()
		var per api.StatPeriod
		for id, list := range h.Usage {
			u := api.StatUsage{ID: id, Name: cmp.Or(names[id], h.Names[id], "Удалённый сервер")}
			for _, b := range list {
				if b.Hour >= from {
					u.Seconds, u.Down, u.Up = u.Seconds+b.Seconds, u.Down+b.Down, u.Up+b.Up
				}
			}
			per.TotalSec += u.Seconds
			if u.Seconds > 0 {
				per.Top = append(per.Top, u)
			}
		}
		sort.Slice(per.Top, func(i, j int) bool {
			a, b := per.Top[i], per.Top[j]
			return a.Seconds > b.Seconds || a.Seconds == b.Seconds && a.ID < b.ID
		})
		if len(per.Top) > 5 {
			per.Top = per.Top[:5]
		}
		for _, id := range order {
			ok, fail, sum := 0, 0, int64(0)
			for _, b := range c.stats[id] {
				if b.Hour >= from {
					ok, fail, sum = ok+b.OK, fail+b.Fail, sum+b.SumDelay
				}
			}
			if ok+fail == 0 {
				continue
			}
			r := api.StatUptime{ID: id, Name: names[id], Uptime: ok * 100 / (ok + fail), AvgMs: -1, Checks: ok + fail}
			if ok > 0 {
				r.AvgMs = sum / int64(ok)
			}
			per.Servers = append(per.Servers, r)
		}
		sort.SliceStable(per.Servers, func(i, j int) bool {
			a, b := per.Servers[i], per.Servers[j]
			if a.Uptime != b.Uptime {
				return a.Uptime > b.Uptime
			}
			return uint64(a.AvgMs) < uint64(b.AvgMs) // -1 — в конец
		})
		if per.Top == nil {
			per.Top = []api.StatUsage{}
		}
		if per.Servers == nil {
			per.Servers = []api.StatUptime{}
		}
		out.Periods[strconv.Itoa(hours)] = per
	}
	return out
}

// ClearStats стирает всю статистику, в том числе для блока «Самые стабильные».
func (c *Controller) ClearStats() {
	c.mu.Lock()
	c.stats = map[string][]pingBucket{}
	c.pending = nil
	c.hist = history{Speeds: c.hist.Speeds} // замеры скорости — это «Качество», они остаются
	if s := c.smp; s != nil {
		s.speed, s.session = nil, [2]int64{}
	}
	c.mu.Unlock()
	slog.Info("статистика очищена")
	c.saveStats()
}

// mostStableLocked — топ-n из ids по доступности за 24 ч (при равенстве — по среднему
// пингу). Нужно хотя бы 3 проверки сервера.
func (c *Controller) mostStableLocked(ids []string, n int, now time.Time) []string {
	since := now.Add(-24 * time.Hour).Unix()
	type row struct {
		id    string
		ratio float64
		avg   int64
	}
	var rows []row
	for _, id := range ids {
		ok, fail, sum := 0, 0, int64(0)
		for _, b := range c.stats[id] {
			if b.Hour >= since {
				ok, fail, sum = ok+b.OK, fail+b.Fail, sum+b.SumDelay
			}
		}
		if ok+fail < 3 {
			continue
		}
		avg := int64(1 << 62)
		if ok > 0 {
			avg = sum / int64(ok)
		}
		rows = append(rows, row{id, float64(ok) / float64(ok+fail), avg})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].ratio != rows[j].ratio {
			return rows[i].ratio > rows[j].ratio
		}
		return rows[i].avg < rows[j].avg
	})
	var out []string
	for i := 0; i < len(rows) && i < n; i++ {
		out = append(out, rows[i].id)
	}
	return out
}
