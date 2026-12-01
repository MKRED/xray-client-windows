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

// Режим «Приоритет»: блок 1 — серверы «A», в конце «Любой рабочий». Упал A — уходим сразу;
// A ожил — возвращаемся только после двух проверок подряд. Открытое соединение живо.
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
	if err := c.SetMode(api.ModePriority); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "подключение на A из блока 1", func() bool { return c.Status().Current == ids["A-nl"] })
	st := c.Status()
	if len(st.Blocks) != 2 || st.Blocks[0].Status != "active" || st.Blocks[1].ID != api.AnyBlock || st.Blocks[0].Title != "Все подписки · a-" {
		t.Fatalf("%+v", st.Blocks)
	}

	putty := socks(t, s.ProxyPort, echo)
	defer putty.Close()
	rd := bufio.NewReader(putty)
	echoLine(t, putty, rd, "start")

	// A упал — сразу на «Любой рабочий»
	slowA.Store(-1)
	waitFor(t, "уход на B", func() bool { return c.Status().Current == ids["B-de"] })
	if r := c.Status().Switch.Reason; r != "не отвечал" {
		t.Fatal(r)
	}
	// Ожил — назад только после двух полных проверок подряд
	slowA.Store(150)
	start := time.Now()
	waitFor(t, "возврат на A", func() bool { return c.Status().Current == ids["A-nl"] })
	if r := c.Status().Switch.Reason; r != "блок 1 снова доступен" {
		t.Fatal(r)
	}
	if time.Since(start) < fullCheck {
		t.Fatal("вернулись без подтверждения")
	}
	echoLine(t, putty, rd, "after return")

	// Условие блока: пинг ниже 100 мс — A (150) не проходит, смена блоков применяется сразу
	if _, err := c.SaveBlock(api.Block{ID: bid, Type: api.BlockAllKeywords, Keywords: []string{"a-"}, MaxPingMs: 100}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "A не проходит порог", func() bool { return c.Status().Current == ids["B-de"] })
	if r := c.Status().Switch.Reason; !strings.HasPrefix(r, "изменены блоки · ") {
		t.Fatal(r)
	}
	echoLine(t, putty, rd, "end")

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
	b2, _ := c.SaveBlock(api.Block{Type: api.BlockManual})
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
	if bs := c2.Status().Settings.Blocks; len(bs) != 1 || bs[0].Type != api.BlockManual || c2.Status().Settings.Mode != api.ModePriority {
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
