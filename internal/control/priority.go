package control

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/engine"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Режим «Приоритет» — перенос ServerSelector.priority и Blocks.kt из Android-версии.

// upChecks — сколько проверок подряд блок выше должен быть рабочим, чтобы на него вернуться.
const upChecks = 2

// cand — рабочий (не выключенный) сервер для блоков.
type cand struct {
	id, name, source string
}

// poolLocked — включённые серверы по порядку источников, без повторов.
func (c *Controller) poolLocked() []cand {
	var out []cand
	seen := map[string]bool{}
	for _, e := range c.entriesLocked() {
		if e.off != "" || seen[e.p.Key()] {
			continue
		}
		seen[e.p.Key()] = true
		out = append(out, cand{e.p.ID(), e.p.Name, e.source})
	}
	return out
}

// candidatesLocked — серверы блока (только включённые, без проверки пинга).
func (c *Controller) candidatesLocked(b api.Block, pool []cand) []cand {
	filter := func(ok func(cand) bool) []cand {
		var out []cand
		for _, p := range pool {
			if ok(p) {
				out = append(out, p)
			}
		}
		return out
	}
	switch b.Type {
	case api.BlockSubKeywords:
		return filter(func(p cand) bool { return p.source == b.Sub && matchWord(p.name, b.Keywords) != "" })
	case api.BlockSubscription:
		return filter(func(p cand) bool { return p.source == b.Sub })
	case api.BlockServer:
		return filter(func(p cand) bool { return p.id == b.Server })
	case api.BlockAllKeywords:
		return filter(func(p cand) bool { return matchWord(p.name, b.Keywords) != "" })
	case api.BlockManual:
		return filter(func(p cand) bool { return p.source == "" })
	case api.BlockMostStable:
		ids := make([]string, len(pool))
		for i, p := range pool {
			ids[i] = p.id
		}
		top := c.mostStableLocked(ids, max(b.TopN, 1), time.Now())
		var out []cand
		for _, id := range top {
			i := slices.IndexFunc(pool, func(p cand) bool { return p.id == id })
			out = append(out, pool[i])
		}
		return out
	}
	return nil
}

// passes — пингу сервера разрешено участвовать в блоке.
func passes(b api.Block, ms int) bool { return ms > 0 && (b.MaxPingMs == 0 || ms < b.MaxPingMs) }

func (c *Controller) blockTitleLocked(b api.Block) string {
	sub := "подписка не выбрана"
	if s := c.subLocked(b.Sub); s != nil {
		sub = s.Name
	}
	var words []string
	for _, w := range b.Keywords {
		if w = strings.TrimSpace(w); w != "" {
			words = append(words, w)
		}
	}
	ws := strings.Join(words, ", ")
	if ws == "" {
		ws = "слова не заданы"
	}
	switch b.Type {
	case api.BlockSubKeywords:
		return sub + " · " + ws
	case api.BlockSubscription:
		return sub
	case api.BlockServer:
		for _, e := range c.entriesLocked() {
			if e.p.ID() == b.Server {
				return e.p.Name
			}
		}
		return "сервер не найден"
	case api.BlockAllKeywords:
		return "Все подписки · " + ws
	case api.BlockMostStable:
		return fmt.Sprintf("Топ-%d по доступности за 24 ч", max(b.TopN, 1))
	case api.BlockManual:
		return "Добавленные по ссылке"
	}
	return b.Type
}

// pingByIDLocked — последние замеры по id сервера.
func (c *Controller) pingByIDLocked() map[string]int {
	out := map[string]int{}
	for _, e := range c.entriesLocked() {
		if v, ok := c.pings[e.p.Key()]; ok {
			out[e.p.ID()] = v
		}
	}
	return out
}

// blockStatesLocked — блоки для окна: подходящие и рабочие серверы, состояние.
func (c *Controller) blockStatesLocked(current string) []api.BlockState {
	return c.blockStatesOfLocked(c.s.Blocks, current)
}

// blockStatesOfLocked — то же для любых блоков (у маршрута свои).
func (c *Controller) blockStatesOfLocked(blocks []api.Block, current string) []api.BlockState {
	pool := c.poolLocked()
	pings := c.pingByIDLocked()
	active := -1
	if current != "" && c.e != nil {
		for i, b := range blocks {
			if slices.ContainsFunc(c.candidatesLocked(b, pool), func(p cand) bool { return p.id == current }) {
				active = i
				break
			}
		}
	}
	out := make([]api.BlockState, 0, len(blocks))
	for i, b := range blocks {
		cands := c.candidatesLocked(b, pool)
		st := api.BlockState{ID: b.ID, Title: c.blockTitleLocked(b), Servers: []string{}, Working: []string{}}
		tested := true
		for _, p := range cands {
			st.Servers = append(st.Servers, p.id)
			ms, ok := pings[p.id]
			if !ok || ms == 0 {
				tested = false
			}
			if passes(b, ms) {
				st.Working = append(st.Working, p.id)
			}
		}
		slices.SortStableFunc(st.Working, func(a, z string) int { return pings[a] - pings[z] })
		switch {
		case i == active:
			st.Status = "active"
		case len(cands) == 0:
			st.Status = "empty"
		case len(st.Working) > 0:
			st.Status = "ok"
		case tested:
			st.Status = "noWorking"
		default:
			st.Status = "notTested"
		}
		out = append(out, st)
	}
	return out
}

// priorityReplacementLocked оставляет подходящий сервер на время проверки.
// Если он исчез, берём сервер из первого подходящего блока или запасное
// действие. Доступность и итоговый выбор по метрике перепроверит reselect.
func (c *Controller) priorityReplacementLocked() string {
	var current, replacement string
	if c.e != nil {
		if p, ok := c.e.Profile(c.e.Current()); ok {
			current = p.ID()
		}
	}
	pool, pings := c.poolLocked(), c.pingByIDLocked()
	for _, b := range c.s.Blocks {
		var best, unknown string
		for _, p := range c.candidatesLocked(b, pool) {
			ms, measured := pings[p.id]
			if p.id == current && (!measured || passes(b, ms)) {
				return current
			}
			if !measured && unknown == "" {
				unknown = p.id
			}
			if passes(b, ms) && (best == "" || ms < pings[best]) {
				best = p.id
			}
		}
		if replacement == "" {
			replacement = cmp.Or(best, unknown)
		}
		if current == "" && replacement != "" {
			break
		}
	}
	return replacement
}

// priority — выбор режима «Приоритет». cur — тег текущего сервера (пусто при подключении
// first), immediate — без ожидания подтверждения (смена настроек).
func (c *Controller) priority(sel selection, cur string, first, immediate bool, sc scorer) *choice {
	c.mu.Lock()
	blocks := slices.Clone(c.s.Blocks)
	fallback := fallbackTarget(c.s.PriorityFallback)
	c.mu.Unlock()
	ch, none := c.pickBlocks(sel, blocks, cur, first, immediate, sc, "", map[string]int{})
	if none {
		return &choice{fallback, "нет рабочих серверов"}
	}
	return ch
}

// pickBlocks — выбор по блокам сверху вниз, общий для «Приоритета» и маршрутов: первый
// блок с рабочим сервером, внутри — лучший по метрике; на блок выше — после upChecks
// проверок подряд. key — чьё ожидание подтверждения ("" — «Приоритет», id маршрута).
// delays — уже сделанные в этом выборе замеры по id сервера (дополняется), чтобы маршруты
// с общими серверами не проверяли их по нескольку раз. none — ни одного рабочего сервера.
func (c *Controller) pickBlocks(sel selection, blocks []api.Block, cur string, first, immediate bool, sc scorer, key string, delays map[string]int) (_ *choice, none bool) {
	e := sel.e
	c.mu.Lock()
	if sel != c.selectionLocked() {
		c.mu.Unlock()
		return nil, false
	}
	pool := c.poolLocked()
	cands := make([][]cand, len(blocks))
	for i, b := range blocks {
		cands[i] = c.candidatesLocked(b, pool)
	}
	tagOf := map[string]string{}
	idOf := map[string]string{}
	for _, t := range e.Tags() {
		if p, ok := e.Profile(t); ok {
			tagOf[p.ID()], idOf[t] = t, p.ID()
		}
	}
	c.mu.Unlock()

	measured := func(list []cand) {
		var tags []string
		for _, p := range list {
			if _, done := delays[p.id]; !done && tagOf[p.id] != "" {
				tags = append(tags, tagOf[p.id])
			}
		}
		if len(tags) > 0 {
			for t, d := range c.measureAll(e, tags) {
				delays[idOf[t]] = d
			}
		}
	}
	// Внутри блока — лучший по метрике: самый быстрый или с лучшим качеством
	var byID scorer
	if sc != nil {
		byID = func(id string, ms int) int { return sc(tagOf[id], ms) }
	}
	bestOf := func(b api.Block, list []cand) string {
		best := ""
		for _, p := range list {
			if d := delays[p.id]; passes(b, d) && tagOf[p.id] != "" && (best == "" || better(p.id, best, delays, byID)) {
				best = p.id
			}
		}
		return best
	}

	// Первый блок, где есть рабочий сервер
	target, targetIdx := "", -1
	for i, b := range blocks {
		if len(cands[i]) == 0 {
			continue
		}
		measured(cands[i])
		if best := bestOf(b, cands[i]); best != "" {
			target, targetIdx = best, i
			break
		}
	}
	if targetIdx < 0 {
		c.resetPending(key)
		return nil, true
	}
	name := fmt.Sprintf("блок %d", targetIdx+1)
	if first {
		c.resetPending(key)
		return &choice{tagOf[target], name}, false
	}

	// В каком блоке сейчас текущий сервер (первый подходящий по порядку)
	curID := idOf[cur]
	if _, ok := delays[curID]; !ok && curID != "" {
		measured([]cand{{id: curID}})
	}
	curIdx := -1
	for i, b := range blocks {
		if slices.ContainsFunc(cands[i], func(p cand) bool { return p.id == curID }) && passes(b, delays[curID]) {
			curIdx = i
			break
		}
	}
	switch {
	case curIdx < 0:
		// Текущий никуда не подходит (упал, выключен, не проходит условия) — сразу уходим
		c.resetPending(key)
		if cur == xconf.DirectTag || cur == xconf.BlockTag {
			return &choice{tagOf[target], name + ": есть рабочий сервер"}, false // был запасной вариант
		}
		if delays[curID] <= 0 {
			return &choice{tagOf[target], "не отвечал"}, false
		}
		return &choice{tagOf[target], "не подходит под блоки"}, false
	case targetIdx < curIdx:
		// Ожил блок выше — возвращаемся после нескольких проверок подряд
		if immediate {
			c.resetPending(key)
			return &choice{tagOf[target], name + " выше по приоритету"}, false
		}
		c.mu.Lock()
		if sel != c.selectionLocked() {
			c.mu.Unlock()
			return nil, false
		}
		p := c.pends[key]
		if p.up == blocks[targetIdx].ID {
			p.n++
		} else {
			p = pend{blocks[targetIdx].ID, 1}
		}
		c.pends[key] = p
		c.mu.Unlock()
		if p.n >= upChecks {
			c.resetPending(key)
			return &choice{tagOf[target], name + " снова доступен"}, false
		}
		slog.Info("блок выше доступен, жду подтверждения", "block", name, "checks", fmt.Sprintf("%d/%d", p.n, upChecks))
		return nil, false
	default:
		// Тот же блок — правило «заметно быстрее»
		c.resetPending(key)
		return betterInGroup(cur, tagOf[target], tagDelays(delays, tagOf), sc), false
	}
}

func tagDelays(byID map[string]int, tagOf map[string]string) map[string]int {
	out := make(map[string]int, len(byID))
	for id, d := range byID {
		if t := tagOf[id]; t != "" {
			out[t] = d
		}
	}
	return out
}

// pend — блок выше, который ждёт подтверждения, и сколько раз подряд он был рабочим.
type pend struct {
	up string
	n  int
}

func (c *Controller) resetPending(key string) {
	c.mu.Lock()
	delete(c.pends, key)
	c.mu.Unlock()
}

// presetPriorityLocked исключает выбор сервера вне блоков на время проверки.
func (c *Controller) presetPriorityLocked() (*engine.Closure, error) {
	target := c.tagByIDLocked(c.priorityReplacementLocked())
	if target == "" {
		target = fallbackTarget(c.s.PriorityFallback)
	}
	return c.e.SwitchRoute(xconf.BalancerTag, target)
}

// SetPriorityFallback меняет запасное действие, в том числе при уже наступившем отказе.
func (c *Controller) SetPriorityFallback(fallback string) error {
	if fallback != api.FallbackBlock && fallback != api.FallbackDirect {
		return errors.New("неизвестное запасное действие")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	old := c.s.PriorityFallback
	if old == fallback {
		return nil
	}
	c.s.PriorityFallback = fallback
	if err := c.saveLocked(); err != nil {
		c.s.PriorityFallback = old
		return err
	}
	if c.e != nil && c.s.Mode == api.ModePriority {
		c.resetSelectionLocked()
		from, to := c.e.Current(), fallbackTarget(fallback)
		if (from == xconf.BlockTag || from == xconf.DirectTag) && from != to {
			report, err := c.e.SwitchRoute(xconf.BalancerTag, to)
			if err != nil {
				return err
			}
			c.recordServerSwitchLocked(c.targetNameLocked(from), c.targetNameLocked(to), api.SwitchSettings, "изменено запасное действие", report)
		}
		go c.reselect(c.selectionLocked(), "изменено запасное действие", false)
	}
	return nil
}

// SaveBlock добавляет блок (пустой ID) или меняет существующий.
func (c *Controller) SaveBlock(b api.Block) (string, error) {
	if err := checkBlock(&b); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if b.ID == "" || b.ID == api.AnyBlock {
		b.ID = api.NewID()
		c.s.Blocks = append(c.s.Blocks, b)
	} else if i := slices.IndexFunc(c.s.Blocks, func(x api.Block) bool { return x.ID == b.ID }); i >= 0 {
		c.s.Blocks[i] = b
	} else {
		return "", errors.New("блок не найден")
	}
	slog.Info("блок приоритета сохранён", "block", c.blockTitleLocked(b))
	return b.ID, c.blocksChangedLocked()
}

// checkBlock проверяет вид блока и подставляет значения по умолчанию.
func checkBlock(b *api.Block) error {
	switch b.Type {
	case api.BlockSubKeywords, api.BlockSubscription, api.BlockServer, api.BlockAllKeywords, api.BlockMostStable, api.BlockManual:
	default:
		return fmt.Errorf("неизвестный вид блока %q", b.Type)
	}
	if b.Keywords == nil {
		b.Keywords = []string{}
	}
	if b.Type == api.BlockMostStable && b.TopN <= 0 {
		b.TopN = 5
	}
	b.MaxPingMs = max(b.MaxPingMs, 0)
	return nil
}

// DeleteBlock удаляет блок.
func (c *Controller) DeleteBlock(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(c.s.Blocks)
	c.s.Blocks = slices.DeleteFunc(c.s.Blocks, func(x api.Block) bool { return x.ID == id })
	if len(c.s.Blocks) == n {
		return errors.New("блок не найден")
	}
	return c.blocksChangedLocked()
}

// MoveBlock сдвигает блок на dir позиций (-1 — выше, 1 — ниже).
func (c *Controller) MoveBlock(id string, dir int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.s.Blocks, func(x api.Block) bool { return x.ID == id })
	j := i + dir
	if i < 0 || j < 0 || j >= len(c.s.Blocks) {
		return errors.New("блок нельзя сдвинуть")
	}
	c.s.Blocks[i], c.s.Blocks[j] = c.s.Blocks[j], c.s.Blocks[i]
	return c.blocksChangedLocked()
}

func (c *Controller) blocksChangedLocked() error {
	if err := c.saveLocked(); err != nil {
		return err
	}
	if c.e != nil && c.s.Mode == api.ModePriority {
		c.resetSelectionLocked()
		from := c.e.Current()
		report, err := c.presetPriorityLocked()
		if err != nil {
			return err
		}
		if to := c.e.Current(); from != to {
			c.recordServerSwitchLocked(c.targetNameLocked(from), c.targetNameLocked(to), api.SwitchSettings, "изменены блоки · новый выбор", report)
		}
		go c.reselect(c.selectionLocked(), "изменены блоки", false)
	}
	return nil
}
