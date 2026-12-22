package control

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
)

func TestMostStable(t *testing.T) {
	c := &Controller{stats: map[string][]pingBucket{}}
	now := time.Now()
	rec := func(id string, ms ...int) {
		for _, m := range ms {
			c.recordPingLocked(id, m, now)
		}
	}
	rec("a", 50, 50, -1, 50)                                                     // 75%
	rec("b", 90, 90, 90)                                                         // 100%, 90 мс
	rec("c", 40, 40, 40)                                                         // 100%, 40 мс
	rec("d", 10, 10)                                                             // меньше 3 проверок — не считается
	c.stats["e"] = []pingBucket{{Hour: now.Add(-30 * time.Hour).Unix(), OK: 10}} // старше суток
	got := c.mostStableLocked([]string{"a", "b", "c", "d", "e"}, 2, now)
	if strings.Join(got, ",") != "c,b" {
		t.Fatal(got)
	}
}

// Режим «Приоритет»: два блока с серверами «A» и «B». Упал A — уходим сразу;
// A ожил — возвращаемся при первой успешной проверке.
func TestPriorityBlocks(t *testing.T) {

	echo := echoServer(t)
	portA, portB := freePort(t), freePort(t)
	srv := ssServers(t, portA, portB)
	defer srv.Close()
	slowA, slowB := new(atomic.Int64), new(atomic.Int64)
	slowA.Store(150) // A медленнее B, но он в блоке выше
	proxyA, proxyB := delayProxy(t, portA, slowA), delayProxy(t, portB, slowB)

	dir := t.TempDir()
	s := Defaults()
	s.Tun, s.ProxyPort = false, freePort(t)
	saveSettings(dir+"/settings.json", s)
	c := New(dir, "test", false)
	defer c.Close()
	c.AddLinks(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#B-de\nss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#A-nl", proxyB, proxyA))
	ids := map[string]string{}
	for _, sv := range c.Status().Servers {
		ids[sv.Name] = sv.ID
	}
	bid, err := c.SaveBlock(api.Block{Type: api.BlockAllKeywords, Keywords: []string{"a-"}})
	if err != nil {
		t.Fatal(err)
	}
	b2, err := c.SaveBlock(api.Block{Type: api.BlockAllKeywords, Keywords: []string{"b-"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetMode(api.ModePriority); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "подключение на A из блока 1", func() bool { st := c.Status(); return !st.Checking && st.Current == ids["A-nl"] })
	st := c.Status()
	if len(st.Blocks) != 2 || st.Blocks[0].Status != "active" || st.Blocks[1].ID != b2 || st.Blocks[0].Title != "Все подписки · a-" {
		t.Fatalf("%+v", st.Blocks)
	}

	putty := socks(t, s.ProxyPort, echo)
	defer putty.Close()
	rd := bufio.NewReader(putty)
	echoLine(t, putty, rd, "start")

	// A упал — сразу на второй блок
	slowA.Store(-1)
	waitFor(t, "уход на B", func() bool { return c.Status().Current == ids["B-de"] })
	if r := c.Status().Switch.Reason; r != "не отвечал" {
		t.Fatal(r)
	}
	requireClosed(t, putty)
	onB := openEcho(t, s.ProxyPort, echo)
	// Проверяем один обычный проход без гонки с фоновым монитором.
	c.selMu.Lock()
	slowA.Store(150)
	c.mu.Lock()
	sel := c.selectionLocked()
	cur, want := c.e.Current(), c.tagByIDLocked(ids["A-nl"])
	c.mu.Unlock()
	ch := c.priority(sel, cur, false, c.scorer(sel.e))
	c.selMu.Unlock()
	if ch == nil || ch.tag != want {
		t.Fatalf("первая проверка должна вернуть A, хотя B быстрее: %+v", ch)
	}
	waitFor(t, "возврат на A", func() bool { return c.Status().Current == ids["A-nl"] })
	if sw := c.Stats().Switch[0]; sw.Reason != "блок 1 выше по приоритету" || sw.Kind != api.SwitchPriority {
		t.Fatal(sw)
	}
	requireClosed(t, onB)
	onA := openEcho(t, s.ProxyPort, echo)

	// Условие блока: пинг ниже 100 мс — A (150) не проходит, смена блоков применяется сразу
	if _, err := c.SaveBlock(api.Block{ID: bid, Type: api.BlockAllKeywords, Keywords: []string{"a-"}, MaxPingMs: 100}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "A не проходит порог", func() bool { return c.Status().Current == ids["B-de"] })
	if r := c.Status().Switch.Reason; !strings.HasPrefix(r, "изменены блоки · ") {
		t.Fatal(r)
	}
	requireClosed(t, onA)
	openEcho(t, s.ProxyPort, echo)

	// Статистика: трафик PuTTY посчитан, переключения записаны с видом
	waitFor(t, "трафик не попал в статистику", func() bool {
		st := c.Stats()
		return st.On && st.Session[0] > 0 && st.Session[1] > 0 && len(st.Periods["24"].Top) > 0 && len(st.Speed) > 0
	})
	ss := c.Stats()
	if n := len(ss.Switch); n < 2 || ss.Switch[n-1].Kind != api.SwitchConnect || ss.Switch[0].Kind != api.SwitchSettings {
		t.Fatalf("%+v", ss.Switch)
	}
	if ss.Ping == nil || ss.Ping.ID != c.Status().Current || len(ss.Ping.Points) == 0 || len(ss.Periods["168"].Servers) == 0 {
		t.Fatalf("%+v", ss)
	}

	// Блоки переживают перезапуск, перемещение и удаление
	if err := c.MoveBlock(b2, -1); err != nil || c.Status().Settings.Blocks[0].ID != b2 {
		t.Fatal(err)
	}
	if c.MoveBlock(b2, -1) == nil {
		t.Fatal("выше первого сдвинуть нельзя")
	}
	if err := c.DeleteBlock(bid); err != nil || len(c.Status().Settings.Blocks) != 1 {
		t.Fatal(err)
	}
	if _, err := c.SaveBlock(api.Block{Type: "x"}); err == nil {
		t.Fatal("неизвестный вид блока принят")
	}
	c.Disconnect()
	c2 := New(dir, "test", false)
	if bs := c2.Status().Settings.Blocks; len(bs) != 1 || bs[0].Type != api.BlockAllKeywords || c2.Status().Settings.Mode != api.ModePriority {
		t.Fatalf("%+v", bs)
	}
	if len(c2.stats[ids["A-nl"]]) == 0 {
		t.Fatal("статистика проверок не сохранилась")
	}
	if st := c2.Stats(); len(st.Switch) == 0 || len(st.Periods["24"].Top) == 0 || len(st.Daily) == 0 {
		t.Fatalf("статистика не сохранилась: %+v", st)
	}
	c2.ClearStats()
	if st := New(dir, "test", false).Stats(); len(st.Switch) != 0 || len(st.Daily) != 0 || len(st.Periods["24"].Top) != 0 {
		t.Fatalf("статистика не очищена: %+v", st)
	}
}

// stats.json до 0.4.6 — просто проверки по часам; они не теряются.
func TestStatsOldFormat(t *testing.T) {
	dir := t.TempDir()
	h := time.Now().Truncate(time.Hour).Unix()
	os.WriteFile(filepath.Join(dir, "stats.json"), []byte(fmt.Sprintf(`{"x":[{"hour":%d,"ok":3,"fail":1,"sumDelay":120}]}`, h)), 0o600)
	c := New(dir, "test", false)
	if b := c.stats["x"]; len(b) != 1 || b[0].OK != 3 {
		t.Fatalf("%+v", c.stats)
	}
	c.saveStats()
	if b := New(dir, "test", false).stats["x"]; len(b) != 1 || b[0].SumDelay != 120 {
		t.Fatal("после пересохранения потерялись проверки")
	}
	for reason, kind := range map[string]string{"не отвечал": api.SwitchFail, "быстрее на 80 мс": api.SwitchFaster,
		"самый быстрый": api.SwitchFaster, "Нидерланды выше по приоритету": api.SwitchPriority} {
		if k := switchKind(reason, ""); k != kind {
			t.Fatal(reason, k)
		}
	}
}

// Даже если вне списка есть рабочий сервер, берём только сервер из блока.
// Проверяем через SOCKS обмен с локальным эхо-сервером, что и маршруты.
func TestPriorityFallback(t *testing.T) {
	echo := echoServer(t)
	pa, pb := freePort(t), freePort(t)
	srv := ssServers(t, pa, pb)
	defer srv.Close()
	delay := new(atomic.Int64)
	proxy := delayProxy(t, pa, delay)
	dir := looseTempDir(t)
	c := New(dir, "test", false)
	defer c.Close()
	port := freePort(t)
	c.s.Tun, c.s.ProxyPort, c.s.Mode = false, port, api.ModePriority
	if _, err := c.AddLinks(fmt.Sprintf("%s%d#outside\n%s%d#allowed", selectionSS, pb, selectionSS, proxy)); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkFallback := func(want string) {
		t.Helper()
		st := c.Status()
		if st.Current != "" || st.PriorityFallback != want || st.Settings.PriorityFallback != want {
			t.Fatalf("current=%q fallback=%q settings=%q", st.Current, st.PriorityFallback, st.Settings.PriorityFallback)
		}
		if err := tryEcho(port, echo); (err == nil) != (want == api.FallbackDirect) {
			t.Fatalf("fallback=%s, echo=%v", want, err)
		}
	}
	if len(c.Status().Blocks) != 0 {
		t.Fatal("появился неявный блок")
	}
	checkFallback(api.FallbackBlock)
	// При смене режима не оставляем трафик на вручную выбранном сервере.
	if err := c.Use(c.Status().Servers[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := c.SetMode(api.ModePriority); err != nil {
		t.Fatal(err)
	}
	checkFallback(api.FallbackBlock)
	if c.SetPriorityFallback("unknown") == nil {
		t.Fatal("принято неизвестное действие")
	}
	if _, err := c.Handle(t.Context(), "setPriorityFallback", []byte(`{"fallback":"direct"}`)); err != nil {
		t.Fatal(err)
	}
	checkFallback(api.FallbackDirect)
	direct := openEcho(t, port, echo)
	allowed := c.Status().Servers[1].ID
	id, err := c.SaveBlock(api.Block{Type: api.BlockServer, Server: allowed})
	if err != nil {
		t.Fatal(err)
	}
	working := func() bool {
		st := c.Status()
		return st.Current == allowed && st.PriorityFallback == "" && len(st.Blocks[0].Working) == 1
	}
	waitFor(t, "сервер из блока", working)
	requireClosed(t, direct)
	// Синхронизация источников не должна даже временно назначать outside.
	if err := c.UpdateServer(ServerPatch{ID: allowed, Enabled: new(false)}); err != nil {
		t.Fatal(err)
	}
	checkFallback(api.FallbackDirect)
	if err := c.UpdateServer(ServerPatch{ID: allowed, Enabled: new(true)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "возврат сервера после включения", working)
	delay.Store(-1)
	waitFor(t, "прямой доступ после отказа", func() bool { return c.Status().PriorityFallback == api.FallbackDirect })
	checkFallback(api.FallbackDirect)
	direct = openEcho(t, port, echo)
	if err := c.SetPriorityFallback(api.FallbackBlock); err != nil {
		t.Fatal(err)
	}
	checkFallback(api.FallbackBlock)
	requireClosed(t, direct)
	delay.Store(0)
	waitFor(t, "возврат на сервер из блока", working)
	if err := c.DeleteBlock(id); err != nil {
		t.Fatal(err)
	}
	checkFallback(api.FallbackBlock)
	if err := c.SetPriorityFallback(api.FallbackDirect); err != nil {
		t.Fatal(err)
	}
	c.Disconnect()
	reloaded := New(dir, "test", false)
	defer reloaded.Close()
	if got := reloaded.Status().Settings.PriorityFallback; got != api.FallbackDirect {
		t.Fatalf("после перезапуска %q", got)
	}
}

func TestPriorityWithoutSources(t *testing.T) {
	c := New(looseTempDir(t), "test", false)
	defer c.Close()
	c.s.Tun, c.s.ProxyPort, c.s.Mode = false, freePort(t), api.ModePriority
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := c.Status().PriorityFallback; got != api.FallbackBlock {
		t.Fatalf("без серверов %q", got)
	}
}

func TestActiveBlockRequiresCurrentServerToPass(t *testing.T) {
	c := &Controller{s: Defaults(), pings: map[string]int{}}
	c.s.Manual = []api.ManualServer{{Link: subSS(1, "A")}, {Link: subSS(2, "B")}}
	entries := c.entriesLocked()
	a, b := entries[0].p, entries[1].p
	c.s.Blocks = []api.Block{
		{ID: "top", Type: api.BlockManual, MaxPingMs: 100},
		{ID: "lower", Type: api.BlockServer, Server: a.ID()},
	}
	c.pings[b.Key()] = 20 // рабочий B сам по себе не делает первый блок активным
	for _, tc := range []struct {
		ping                int
		current, top, lower string
	}{
		{150, a.ID(), "ok", "active"},
		{100, a.ID(), "ok", "active"},
		{99, a.ID(), "active", "ok"},
		{-1, a.ID(), "ok", "noWorking"},
		{0, a.ID(), "ok", "notTested"},
		{50, "", "ok", "ok"},
	} {
		c.pings[a.Key()] = tc.ping
		got := c.blockStatesLocked(tc.current)
		if got[0].Status != tc.top || got[1].Status != tc.lower {
			t.Errorf("ping=%d current=%q: got %+v, want %s/%s", tc.ping, tc.current, got, tc.top, tc.lower)
		}
	}
}
