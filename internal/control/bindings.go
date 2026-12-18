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
func (c *Controller) rebindWebSocketsLocked(prev, next []links.Profile) {
	removed := unmatchedWebSockets(prev, next)
	if len(removed) == 0 {
		return
	}
	added := unmatchedWebSockets(next, prev)
	replace := map[string]string{}
	for key, from := range removed {
		if to := added[key]; from != "" && to != "" {
			replace[from] = to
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
