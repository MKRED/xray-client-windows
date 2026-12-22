package control

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/links"
)

const selectionSS = "ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:"

func TestRefreshSwitchHistory(t *testing.T) {
	const list = selectionSS + "1#A\n" + selectionSS + "2#B"
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, selectionSS+"2#B-new")
	}))
	defer sub.Close()
	for _, mode := range []string{api.ModeManual, api.ModeFastest, api.ModePriority} {
		t.Run(mode, func(t *testing.T) {
			c := New(t.TempDir(), "test", false)
			logs := captureServiceLog(t, c)
			c.selMu.Lock() // только обновление подписки, без фонового выбора
			defer c.selMu.Unlock()
			defer c.Close()
			c.s.Tun, c.s.ProxyPort, c.s.Mode = false, freePort(t), mode
			c.s.Subscriptions = []api.Subscription{{ID: "sub", URL: sub.URL, Enabled: true}}
			c.lists["sub"] = links.ParseMany(list)
			if mode == api.ModePriority {
				c.s.Blocks = []api.Block{{ID: "sub", Type: api.BlockSubscription, Sub: "sub"}}
			}
			if err := c.Connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			for range 2 { // повторное обновление ничего не меняет
				if _, err := c.Refresh(t.Context(), "sub"); err != nil {
					t.Fatal(err)
				}
			}
			if ev := c.Stats().Switch; len(ev) != 2 || ev[0].From != "A" || ev[0].To != "B-new" ||
				ev[0].Kind != api.SwitchSettings || !strings.Contains(ev[0].Reason, "список серверов") {
				t.Errorf("история после удаления A: %+v", ev)
			}
			st := c.Status()
			if st.Switch == nil || st.Switch.From != "A" || st.Switch.To != "B-new" || st.Current != st.Servers[0].ID {
				t.Errorf("последнее переключение: %+v, текущий: %s", st.Switch, st.Current)
			}
			if got := logs(); !strings.Contains(got, "current=B-new") || strings.Count(got, "from=A to=B-new") != 1 {
				t.Errorf("журнал после удаления A:\n%s", got)
			}
		})
	}
}

func TestManualModeRestoresServer(t *testing.T) {
	pa, pb := freePort(t), freePort(t)
	srv := ssServers(t, pa, pb)
	defer srv.Close()
	c := New(looseTempDir(t), "test", false)
	logs := captureServiceLog(t, c)
	defer c.Close()
	c.s.Tun, c.s.ProxyPort, c.s.Mode = false, freePort(t), api.ModePriority
	if _, err := c.AddLinks(fmt.Sprintf("%s%d#A\n%s%d#B", selectionSS, pa, selectionSS, pb)); err != nil {
		t.Fatal(err)
	}
	servers := c.Status().Servers
	c.s.Selected = servers[0].ID
	c.s.Blocks = []api.Block{{ID: "top", Type: api.BlockServer, Server: servers[1].ID}}
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "приоритет B", func() bool { st := c.Status(); return !st.Checking && st.Current == servers[1].ID })
	if err := c.SetMode(api.ModeManual); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "возврат на A", func() bool { return c.Status().Current == servers[0].ID })
	if ev := c.Stats().Switch; len(ev) != 2 || ev[1].To != "B" || ev[0].Kind != api.SwitchManual || ev[0].From != "B" || ev[0].To != "A" {
		t.Errorf("история ручного выбора: %+v", ev)
	}
	got := logs()
	if !strings.Contains(got, "from=B to=A reason=восстановлен ручной выбор") {
		t.Errorf("нет записи о ручном выборе:\n%s", got)
	}
	for line := range strings.SplitSeq(got, "\n") {
		if strings.Contains(line, "автовыбор") && strings.Contains(line, "mode=manual") {
			t.Errorf("ручной выбор записан как автоматический: %s", line)
		}
	}
}

// Режим и текущий сервер снова те же, но решение по скорости относится
// к предыдущему запуску автовыбора. Проверяем его под той же блокировкой, что в search.
func TestOldSpeedCheckAfterModeRoundTrip(t *testing.T) {
	c := New(t.TempDir(), "test", false)
	c.selMu.Lock()
	defer c.selMu.Unlock()
	defer c.Close()
	c.s.Tun, c.s.ProxyPort, c.s.Mode = false, freePort(t), api.ModeFastest
	c.s.Metric, c.s.AutoCheck = api.MetricQuality, true
	if _, err := c.AddLinks(selectionSS + "1#A\n" + selectionSS + "2#B"); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	check := autoCheck{c.selectionLocked(), c.e.Current()}
	tag := c.e.Tags()[1]
	c.mu.Unlock()
	if !c.setAuto(check, "searching", "ищем сервер") {
		t.Fatal("проверка должна быть активна")
	}
	for _, mode := range []string{api.ModeManual, api.ModeFastest} {
		if err := c.SetMode(mode); err != nil {
			t.Fatal(err)
		}
	}
	c.autoSwitchSelLocked(check, tag, api.SwitchSlow, "медленно", 100)
	c.setAuto(check, "ok", "проверка завершена")
	if st := c.Status(); st.Auto != nil || st.Switch != nil || st.Current != st.Servers[0].ID || len(c.Stats().Switch) != 1 {
		t.Fatalf("устаревшая автопроверка изменила состояние: статус %+v, история %+v", st.Auto, c.Stats().Switch)
	}
}

// A держит соединение открытым, пока B уже ответил. Выбираем A до того,
// как проверка признает его недоступным. Даже краткий уход на B попадёт в историю.
func TestManualDuringSelection(t *testing.T) {
	for _, by := range []string{"SetMode", "Use"} {
		t.Run(by, func(t *testing.T) {
			a, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			pb := freePort(t)
			srv := ssServers(t, pb)
			defer srv.Close()
			c := New(looseTempDir(t), "test", false)
			defer c.Close()
			c.s.Tun, c.s.ProxyPort, c.s.Mode = false, freePort(t), api.ModeFastest
			if _, err := c.AddLinks(fmt.Sprintf("%s%d#A\n%s%d#B", selectionSS, a.Addr().(*net.TCPAddr).Port, selectionSS, pb)); err != nil {
				t.Fatal(err)
			}
			id := c.Status().Servers[0].ID
			c.s.Selected = id
			if err := c.Connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			a.SetDeadline(time.Now().Add(5 * time.Second))
			conn, err := a.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			waitFor(t, "замер B", func() bool { return c.Status().Servers[1].PingMs > 0 })
			if by == "Use" {
				err = c.Use(id)
			} else {
				err = c.SetMode(api.ModeManual)
			}
			if err != nil {
				t.Fatal(err)
			}
			conn.Close()
			waitFor(t, "завершение проверки", func() bool { return !c.Status().Checking })
			if ev := c.Stats().Switch; len(ev) != 1 || ev[0].To != "A" || c.Status().Current != id {
				t.Fatalf("проверка сменила вручную выбранный A: %+v", ev)
			}
		})
	}
}

func TestSwitchCountsAndPersistence(t *testing.T) {
	a, b := freePort(t), freePort(t)
	ss := ssServers(t, a, b)
	defer ss.Close()
	list := subSS(a, "A") + "\n" + subSS(b, "B")
	c := subscriptionController(t, list, subscriptionBody(list))
	logs := captureServiceLog(t, c)
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	echo := echoServer(t)
	one, two := openEcho(t, c.s.ProxyPort, echo), openEcho(t, c.s.ProxyPort, echo)
	use := func(i int) {
		t.Helper()
		if err := c.Use(c.lists["s"][i].ID()); err != nil {
			t.Fatal(err)
		}
	}
	use(1)
	requireClosed(t, one)
	requireClosed(t, two)
	use(1) // та же цель
	use(0) // на B не было соединений
	c.Disconnect()
	verify := func(history []api.SwitchEvent) {
		t.Helper()
		if len(history) != 3 || history[2].Kind != api.SwitchConnect || history[2].Connections != nil ||
			history[1].From != "A" || history[1].To != "B" || history[1].Connections == nil ||
			*history[1].Connections != (api.ConnectionCount{Total: 2, Closed: 2}) ||
			history[0].From != "B" || history[0].To != "A" || history[0].Connections == nil ||
			*history[0].Connections != (api.ConnectionCount{}) {
			t.Fatalf("неверная история: %+v", history)
		}
	}
	verify(c.Stats().Switch)
	saved := &Controller{dir: c.dir}
	saved.loadStats()
	verify(saved.hist.Switches)
	if got := logs(); strings.Count(got, "from=A to=B") != 1 || !strings.Contains(got, "total=2 closed=2") || !strings.Contains(got, "total=0 closed=0") {
		t.Fatal(got)
	}
	c.ClearStats()
	if len(c.Stats().Switch) != 0 {
		t.Fatal("очищенная история восстановилась")
	}
}
