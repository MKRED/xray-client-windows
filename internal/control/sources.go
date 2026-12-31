package control

import (
	"cmp"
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
	"github.com/mkred/xray-client-windows/internal/sub"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Источники серверов: подписки и серверы по ссылке, как вкладка «Источники»
// в Android-версии. Любое изменение доходит до ядра через SyncServers:
// TUN сохраняется, потоки закрываются при смене цели маршрута.

// entry — сервер с источником; off — почему не используется.
type entry struct {
	p      links.Profile
	source string
	off    string
}

func (c *Controller) cachePath() string { return filepath.Join(c.dir, "servers.json") }

// loadCache читает серверы подписок, скачанные раньше: окно сразу видит список,
// а подключение не ждёт сети.
func (c *Controller) loadCache() {
	raw, err := os.ReadFile(c.cachePath())
	if err != nil {
		return
	}
	var m map[string][]string
	if err := json.Unmarshal(raw, &m); err != nil {
		slog.Warn("кэш серверов не прочитан", "err", err)
		return
	}
	for id, ls := range m {
		var ps []links.Profile
		for _, l := range ls {
			if p, err := links.Parse(l); err == nil {
				ps = append(ps, p)
			}
		}
		c.lists[id] = ps
	}
}

func (c *Controller) saveCacheLocked() {
	m := map[string][]string{}
	for id, ps := range c.lists {
		for _, p := range ps {
			m[id] = append(m[id], p.Link)
		}
	}
	raw, _ := json.Marshal(m)
	tmp := c.cachePath() + ".tmp"
	err := os.WriteFile(tmp, raw, 0o600)
	if err == nil {
		err = os.Rename(tmp, c.cachePath())
	}
	if err != nil {
		slog.Warn("кэш серверов не сохранён", "err", err)
	}
}

func (c *Controller) subLocked(id string) *api.Subscription {
	for i := range c.s.Subscriptions {
		if c.s.Subscriptions[i].ID == id {
			return &c.s.Subscriptions[i]
		}
	}
	return nil
}

// entriesLocked — все серверы по порядку: подписки сверху вниз, затем свои.
func (c *Controller) entriesLocked() []entry {
	var out []entry
	excluded := func(p links.Profile) bool { return slices.Contains(c.s.Excluded, p.ID()) }
	for _, s := range c.s.Subscriptions {
		for _, p := range c.lists[s.ID] {
			e := entry{p: p, source: s.ID}
			switch {
			case !s.Enabled:
				e.off = "sub"
			case excluded(p):
				e.off = "manual"
			default:
				if w := matchWord(p.Name, s.Exclude); w != "" {
					e.off = "word:" + w
				}
			}
			out = append(out, e)
		}
	}
	for _, m := range c.s.Manual {
		p, err := links.Parse(m.Link)
		if err != nil {
			continue
		}
		if m.Name != "" {
			p.Name = m.Name
		}
		e := entry{p: p}
		if excluded(p) {
			e.off = "manual"
		}
		out = append(out, e)
	}
	return out
}

func matchWord(name string, words []string) string {
	n := strings.ToLower(name)
	for _, w := range words {
		if w = strings.TrimSpace(w); w != "" && strings.Contains(n, strings.ToLower(w)) {
			return w
		}
	}
	return ""
}

// usableLocked — серверы, которые идут в ядро (без повторов).
func (c *Controller) usableLocked() []links.Profile {
	var out []links.Profile
	seen := map[string]bool{}
	for _, e := range c.entriesLocked() {
		if e.off == "" && !seen[e.p.Key()] {
			seen[e.p.Key()] = true
			out = append(out, e.p)
		}
	}
	return out
}

// До SyncServers запоминаем и тег, и имя: у удалённого сервера профиль исчезнет,
// а изменение только имени при прежнем теге не считается переключением.
type sourceTarget struct {
	balancer, route string // пусты для общего сервера
	tag, name       string
}

func (c *Controller) sourceTargetsLocked() []sourceTarget {
	if c.s.Mode != api.ModeRoutes {
		tag := c.e.Current()
		return []sourceTarget{{tag: tag, name: c.targetNameLocked(tag)}}
	}
	targets := make([]sourceTarget, 0, len(c.s.Routes))
	for _, r := range c.s.Routes {
		b := xconf.RouteTag(r.ID)
		tag := c.e.RouteTarget(b)
		targets = append(targets, sourceTarget{b, r.Name, tag, c.targetNameLocked(tag)})
	}
	return targets
}

// applyLocked приводит серверы в ядре к текущим источникам без перезапуска.
// На принадлежность к блоку могут повлиять и смена названия или источника
// без изменения параметров подключения.
func (c *Controller) applyLocked(blocksChanged bool) (engine.Diff, error) {
	if c.e == nil {
		return engine.Diff{}, nil
	}
	before := c.sourceTargetsLocked()
	usable := c.usableLocked()
	// Если текущий исчез, ядро сразу направит новые соединения на первый профиль.
	// Задаём его до синхронизации, чтобы даже временно не попасть на чужой сервер.
	if len(usable) > 1 && c.s.Mode == api.ModeManual {
		preferred := c.s.Selected
		for i, p := range usable {
			if p.ID() == preferred || p.Key() == preferred {
				usable[0], usable[i] = usable[i], usable[0]
				break
			}
		}
	}
	var preferred, fallback string
	var targets map[string]string
	if c.s.Mode == api.ModePriority {
		preferred, fallback = c.priorityReplacementLocked(), fallbackTarget(c.s.PriorityFallback)
	} else if c.s.Mode == api.ModeRoutes {
		// Теги новым профилям выдаст ядро. До синхронизации выбираем по ID.
		ids := make(map[string]string, len(usable))
		for _, p := range usable {
			ids[p.ID()] = p.ID()
		}
		targets = c.routeTargetsLocked(c.e, ids)
	}
	oldServers := map[string]retiredServer{}
	for _, tag := range c.e.Tags() {
		if p, ok := c.e.Profile(tag); ok {
			oldServers[tag] = retiredServer{id: p.ID(), name: p.Name}
		}
	}
	reports := engine.Changes{}
	d, err := c.e.SyncTargets(usable, preferred, fallback, targets, reports)
	if err != nil {
		return d, err
	}
	// Удалённый профиль больше не перечисляется в Tags, но его счётчики
	// остаются в Xray. Забираем их после завершения старых соединений.
	if d.Removed > 0 && c.smp != nil {
		if c.smp.retired == nil {
			c.smp.retired = map[string]retiredServer{}
		}
		for tag, server := range oldServers {
			if _, keep := c.e.Profile(tag); keep {
				continue
			}
			for _, old := range before {
				if old.tag == tag {
					server.reports = append(server.reports, reports[cmp.Or(old.balancer, xconf.BalancerTag)])
				}
			}
			c.smp.retired[tag] = server
		}
	}
	const reason = "изменился список серверов"
	for _, old := range before {
		if old.balancer != "" {
			if tag := c.e.RouteTarget(old.balancer); tag != old.tag {
				c.recordRouteSwitchLocked(old.route, old.name, c.targetNameLocked(tag), api.SwitchSettings, reason, reports[old.balancer])
			}
		} else if tag := c.e.Current(); tag != old.tag {
			to := c.targetNameLocked(tag)
			c.recordServerSwitchLocked(old.name, to, api.SwitchSettings, reason, reports[xconf.BalancerTag])
		}
	}
	if d.Added+d.Removed > 0 {
		var targets slog.Attr
		if c.s.Mode == api.ModeRoutes {
			targets = slog.String("routes", c.routeSummaryLocked())
		} else {
			targets = slog.String("current", c.targetNameLocked(c.e.Current()))
		}
		slog.Info("список серверов изменён без перезапуска", "added", d.Added, "removed", d.Removed, "kept", d.Kept, targets)
	}
	if d.Added+d.Removed > 0 || blocksChanged && (c.s.Mode == api.ModePriority || c.s.Mode == api.ModeRoutes) {
		c.resetSelectionLocked()
		if len(usable) > 0 && c.s.Mode != api.ModeManual {
			go c.reselect(c.selectionLocked(), reason, false)
		}
	}
	return d, nil
}

func (c *Controller) saveLocked() error { return saveSettings(c.settingsPath(), c.s) }

// refreshOne скачивает одну подписку. Сеть — без блокировки.
func (c *Controller) refreshOne(ctx context.Context, id string) (engine.Diff, error) {
	c.mu.Lock()
	s := c.subLocked(id)
	if s == nil {
		c.mu.Unlock()
		return engine.Diff{}, errors.New("подписка не найдена")
	}
	url, name := s.URL, s.Name
	c.refreshSeq++
	request := c.refreshSeq
	c.refreshing[id] = request
	c.mu.Unlock()

	ps, info, err := sub.Fetch(ctx, url)

	c.mu.Lock()
	defer c.mu.Unlock()
	s = c.subLocked(id)
	// Поздний ответ, в том числе ошибка, не должен менять даже время повтора.
	if s == nil || c.refreshing[id] != request {
		return engine.Diff{}, nil
	}
	delete(c.refreshing, id)
	c.tried[id] = time.Now()
	if err == nil {
		err = engine.ValidateServers(c.e, ps)
	}
	var d engine.Diff
	if err == nil {
		// Под блокировкой проверяем новый список на работающем ядре. До успеха
		// не меняем кэш, дату обновления и сведения о подписке.
		prev, existed := c.lists[id]
		settings := c.s
		c.lists[id] = ps
		c.rebindServersLocked(prev, ps)
		d, err = c.applyLocked(!slices.Equal(prev, ps))
		if err != nil {
			c.s = settings
			if existed {
				c.lists[id] = prev
			} else {
				delete(c.lists, id)
			}
		}
	}
	if err != nil {
		s.Error = err.Error()
		if offline(err) {
			// Повтор как только появится сеть, а не через SubUpdateHours (offline.go)
			step := backoff(c.retryStep[id])
			c.retryStep[id], c.retryAt[id] = step, time.Now().Add(step)
			slog.Log(context.Background(), offlineLevel(step), "подписка не обновилась: нет сети, повтор", "name", name, "через", step, "err", err)
		} else {
			delete(c.retryStep, id)
			delete(c.retryAt, id)
			slog.Warn("подписка не обновилась", "name", name, "err", err)
		}
		c.saveLocked()
		return engine.Diff{}, fmt.Errorf("«%s»: %w", name, err)
	}
	delete(c.retryStep, id)
	delete(c.retryAt, id)
	if info != nil && info.Title != "" && s.Name == api.HostName(s.URL) {
		s.Name = info.Title
	}
	s.UpdatedAt, s.Info, s.Error = time.Now(), info, ""
	c.saveCacheLocked()
	return d, c.saveLocked()
}

// Refresh обновляет одну подписку или все (id == "").
func (c *Controller) Refresh(ctx context.Context, id string) (engine.Diff, error) {
	if id != "" {
		return c.refreshOne(ctx, id)
	}
	c.mu.Lock()
	var ids []string
	for _, s := range c.s.Subscriptions {
		ids = append(ids, s.ID)
	}
	c.mu.Unlock()
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		sum  engine.Diff
		errs []error
	)
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := c.refreshOne(ctx, id)
			mu.Lock()
			defer mu.Unlock()
			sum.Added, sum.Removed, sum.Kept = sum.Added+d.Added, sum.Removed+d.Removed, d.Kept
			if err != nil {
				errs = append(errs, err)
			}
		}()
	}
	wg.Wait()
	return sum, errors.Join(errs...)
}

// refreshMissing скачивает подписки, для которых ещё нет списка (первый запуск, новая подписка).
func (c *Controller) refreshMissing(ctx context.Context) {
	c.mu.Lock()
	var ids []string
	for _, s := range c.s.Subscriptions {
		if _, ok := c.lists[s.ID]; !ok {
			ids = append(ids, s.ID)
		}
	}
	c.mu.Unlock()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() { defer wg.Done(); c.refreshOne(ctx, id) }()
	}
	wg.Wait()
}

// refreshDue — автообновление подписок раз в SubUpdateHours (и повтор после ошибки так же редко).
func (c *Controller) refreshDue() {
	c.mu.Lock()
	h := time.Duration(c.s.SubUpdateHours) * time.Hour
	var ids []string
	for _, s := range c.s.Subscriptions {
		last := s.UpdatedAt
		if t := c.tried[s.ID]; t.After(last) {
			last = t
		}
		retry, ok := c.retryAt[s.ID]
		if h > 0 && time.Since(last) >= h || ok && !time.Now().Before(retry) {
			ids = append(ids, s.ID)
		}
	}
	c.mu.Unlock()
	for _, id := range ids {
		if _, err := c.refreshOne(context.Background(), id); err != nil && !offline(err) {
			slog.Warn("автообновление подписки", "err", err)
		}
	}
}

// AddSubscription добавляет подписку и сразу скачивает её. Если скачать не вышло,
// подписка остаётся с ошибкой, как в Android-версии.
func (c *Controller) AddSubscription(ctx context.Context, url, name string) (string, error) {
	url = strings.TrimSpace(url)
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return "", errors.New("ссылка на подписку должна начинаться с https://")
	}
	if name = strings.TrimSpace(name); name == "" {
		name = api.HostName(url)
	}
	s := api.Subscription{ID: api.NewID(), Name: name, URL: url, Enabled: true, Exclude: []string{}}
	c.mu.Lock()
	c.s.Subscriptions = append(c.s.Subscriptions, s)
	err := c.saveLocked()
	c.mu.Unlock()
	if err != nil {
		return "", err
	}
	slog.Info("подписка добавлена", "name", name)
	_, err = c.refreshOne(ctx, s.ID)
	return s.ID, err
}

// SubPatch — изменение подписки; nil-поля не меняются.
type SubPatch struct {
	ID      string    `json:"id"`
	Name    *string   `json:"name"`
	URL     *string   `json:"url"`
	Enabled *bool     `json:"enabled"`
	Exclude *[]string `json:"exclude"`
	NoSpeed *bool     `json:"noSpeedTest"`
}

// UpdateSubscription меняет подписку. Если поменялась ссылка, вызывающий сразу
// скачивает её заново (urlChanged): id тот же, поэтому блоки приоритетов, маршруты
// и исключения по словам остаются при ней, а старые серверы живут до удачного обновления.
func (c *Controller) UpdateSubscription(p SubPatch) error {
	_, err := c.updateSubscription(p)
	return err
}

func (c *Controller) updateSubscription(p SubPatch) (urlChanged bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.subLocked(p.ID)
	if s == nil {
		return false, errors.New("подписка не найдена")
	}
	if p.URL != nil {
		u := strings.Join(strings.Fields(*p.URL), "")
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return false, errors.New("ссылка на подписку должна начинаться с https://")
		}
		if u != s.URL {
			s.URL, urlChanged = u, true
			delete(c.refreshing, s.ID)
			// повтор «нет сети» относился к старой ссылке
			delete(c.retryStep, s.ID)
			delete(c.retryAt, s.ID)
			slog.Info("подписка: новая ссылка", "name", s.Name)
		}
	}
	if p.Name != nil {
		if n := strings.TrimSpace(*p.Name); n != "" {
			s.Name = n
		}
	}
	if p.Enabled != nil {
		s.Enabled = *p.Enabled
		slog.Info("подписка", "name", s.Name, "enabled", s.Enabled)
	}
	if p.NoSpeed != nil {
		s.NoSpeedTest = *p.NoSpeed
		slog.Info("подписка", "name", s.Name, "noSpeedTest", s.NoSpeedTest)
	}
	if p.Exclude != nil {
		var ws []string
		for _, w := range *p.Exclude {
			if w = strings.TrimSpace(w); w != "" && !slices.ContainsFunc(ws, func(x string) bool { return strings.EqualFold(x, w) }) {
				ws = append(ws, w)
			}
		}
		s.Exclude = append([]string{}, ws...)
	}
	if err := c.saveLocked(); err != nil {
		return false, err
	}
	_, err = c.applyLocked(p.Enabled != nil || p.Exclude != nil)
	return urlChanged, err
}

func (c *Controller) RemoveSubscription(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.s.Subscriptions, func(s api.Subscription) bool { return s.ID == id })
	if i < 0 {
		return errors.New("подписка не найдена")
	}
	slog.Info("подписка удалена", "name", c.s.Subscriptions[i].Name)
	c.s.Subscriptions = slices.Delete(c.s.Subscriptions, i, i+1)
	delete(c.refreshing, id)
	delete(c.tried, id)
	delete(c.retryAt, id)
	delete(c.retryStep, id)
	delete(c.lists, id)
	c.saveCacheLocked()
	if err := c.saveLocked(); err != nil {
		return err
	}
	_, err := c.applyLocked(true)
	return err
}

// AddLinks добавляет серверы по ссылкам (по одной на строку). Возвращает, сколько добавлено.
func (c *Controller) AddLinks(text string) (int, error) {
	ps := links.ParseMany(text)
	if len(ps) == 0 {
		return 0, errors.New("не нашёл ссылок vless://, vmess://, trojan://, ss://, hy2:// или hysteria2://")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	have := map[string]bool{}
	for _, m := range c.s.Manual {
		if p, err := links.Parse(m.Link); err == nil {
			have[p.Key()] = true
		}
	}
	n := 0
	for _, p := range ps {
		if !have[p.Key()] {
			have[p.Key()] = true
			c.s.Manual = append(c.s.Manual, api.ManualServer{Link: p.Link})
			n++
		}
	}
	slog.Info("серверы добавлены по ссылке", "added", n, "parsed", len(ps))
	if err := c.saveLocked(); err != nil {
		return n, err
	}
	_, err := c.applyLocked(n > 0)
	return n, err
}

// ServerPatch — изменение сервера: включить/выключить (любой), переименовать (только свой).
type ServerPatch struct {
	ID      string  `json:"id"`
	Name    *string `json:"name"`
	Enabled *bool   `json:"enabled"`
}

func (c *Controller) UpdateServer(p ServerPatch) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p.Enabled != nil {
		c.s.Excluded = slices.DeleteFunc(c.s.Excluded, func(x string) bool { return x == p.ID })
		if !*p.Enabled {
			c.s.Excluded = append(c.s.Excluded, p.ID)
		}
	}
	if p.Name != nil {
		i := c.manualIndexLocked(p.ID)
		if i < 0 {
			return errors.New("сервер из подписки нельзя переименовать: имя вернётся при обновлении")
		}
		c.s.Manual[i].Name = strings.TrimSpace(*p.Name)
	}
	if err := c.saveLocked(); err != nil {
		return err
	}
	_, err := c.applyLocked(true)
	return err
}

func (c *Controller) RemoveServer(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := c.manualIndexLocked(id)
	if i < 0 {
		return errors.New("сервер из подписки нельзя удалить: он вернётся при обновлении. Его можно выключить")
	}
	c.s.Manual = slices.Delete(c.s.Manual, i, i+1)
	c.s.Excluded = slices.DeleteFunc(c.s.Excluded, func(x string) bool { return x == id })
	if err := c.saveLocked(); err != nil {
		return err
	}
	_, err := c.applyLocked(true)
	return err
}

func (c *Controller) manualIndexLocked(id string) int {
	return slices.IndexFunc(c.s.Manual, func(m api.ManualServer) bool {
		p, err := links.Parse(m.Link)
		return err == nil && p.ID() == id
	})
}

// ServerLink — исходная ссылка сервера для «Копировать ссылку».
func (c *Controller) ServerLink(id string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.entriesLocked() {
		if e.p.ID() == id {
			return e.p.Link, nil
		}
	}
	return "", errors.New("сервер не найден")
}

func maskSecret(s string) string {
	if len(s) <= 6 {
		return "••••"
	}
	return s[:4] + "…••••"
}
