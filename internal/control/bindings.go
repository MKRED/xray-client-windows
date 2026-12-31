package control

import (
	"slices"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/links"
)

// unmatchedWebSockets индексирует исчезнувшие или появившиеся серверы по всем
// параметрам подключения, кроме Host. Точные совпадения и переименования пропускаем.
func unmatchedWebSockets(list, other []links.Profile) map[string]string {
	present := map[string]bool{}
	for _, p := range other {
		if p.Network == "ws" {
			present[p.ID()] = true
		}
	}
	out := map[string]string{}
	for _, p := range list {
		if p.Network != "ws" {
			continue
		}
		id := p.ID()
		if present[id] {
			continue
		}
		p.Host = ""
		key := p.Key()
		if prev, ok := out[key]; ok && prev != id {
			id = "" // несколько разных Host: однозначной привязки нет
		}
		out[key] = id
	}
	return out
}

// Новый Host требует нового исходящего в Xray. Переносим только ссылки в настройках,
// оставляя разные ID и независимые замеры у двух конфигураций.
func webSocketChanges(prev, next []links.Profile) map[string]string {
	removed := unmatchedWebSockets(prev, next)
	if len(removed) == 0 {
		return map[string]string{}
	}
	added := unmatchedWebSockets(next, prev)
	replace := map[string]string{}
	for key, from := range removed {
		if to := added[key]; from != "" && to != "" {
			replace[from] = to
		}
	}
	return replace
}

// В старом кэше имя профиля носил его первый узел. Переносим выбор и
// исключения, только когда этому узлу соответствует ровно один профиль.
func (c *Controller) rebindServersLocked(prev, next []links.Profile) {
	replace := webSocketChanges(prev, next)
	byPrimary := map[string]string{}
	for _, p := range next {
		if p.JSONProfile == "" {
			continue
		}
		id := p.ID()
		p.JSONProfile = ""
		key := p.ID()
		if _, found := byPrimary[key]; found {
			id = ""
		}
		byPrimary[key] = id
	}
	for _, p := range prev {
		if id := byPrimary[p.ID()]; id != "" {
			replace[p.ID()] = id
		}
	}
	if len(replace) == 0 {
		return
	}
	// ID общий для всех источников. Пока прежний профиль ещё есть хотя бы
	// в одном из них, привязка к нему остаётся действительной.
	for _, e := range c.entriesLocked() {
		delete(replace, e.p.ID())
	}
	if len(replace) == 0 {
		return
	}
	for _, p := range prev {
		if to := replace[p.ID()]; to != "" && (c.s.Selected == p.ID() || c.s.Selected == p.Key()) {
			c.s.Selected = to
			break
		}
	}
	c.s.Excluded = slices.Clone(c.s.Excluded)
	for i, id := range c.s.Excluded {
		if to := replace[id]; to != "" {
			c.s.Excluded[i] = to
		}
	}
	// Копии сохраняют прежние настройки для отката, если ядро отклонит список.
	rebind := func(blocks []api.Block) []api.Block {
		out := slices.Clone(blocks)
		for i, b := range out {
			if to := replace[b.Server]; b.Type == api.BlockServer && to != "" {
				out[i].Server = to
			}
		}
		return out
	}
	c.s.Blocks = rebind(c.s.Blocks)
	c.s.Routes = slices.Clone(c.s.Routes)
	for i, r := range c.s.Routes {
		c.s.Routes[i].Blocks = rebind(r.Blocks)
	}
}
