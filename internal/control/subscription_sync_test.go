package control

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/links"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

func subSS(port int, name string) string {
	return fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#%s", port, name)
}

func subscriptionController(t *testing.T, start string, body http.HandlerFunc) *Controller {
	t.Helper()
	sub := httptest.NewServer(body)
	t.Cleanup(sub.Close)
	c := New(looseTempDir(t), "test", false)
	t.Cleanup(c.Close)
	c.s.Mode, c.s.ProxyPort, c.s.Tun = api.ModeManual, freePort(t), false
	c.s.Subscriptions = []api.Subscription{{ID: "s", Name: "Test", URL: sub.URL, Enabled: true}}
	c.lists["s"] = links.ParseMany(start)
	c.s.Selected = c.lists["s"][0].ID()
	c.saveCacheLocked()
	if err := c.saveLocked(); err != nil {
		t.Fatal(err)
	}
	return c
}

func subscriptionBody(s string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, s) }
}

func activeServerName(c *Controller) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.e == nil {
		return "-"
	}
	return c.nameLocked(c.e.Current())
}

func cachedServerNames(t *testing.T, c *Controller) string {
	t.Helper()
	saved := &Controller{dir: c.dir, lists: map[string][]links.Profile{}}
	saved.loadCache()
	var names []string
	for _, p := range saved.lists["s"] {
		names = append(names, p.Name)
	}
	return strings.Join(names, ",")
}

func TestRefreshXrayJSON(t *testing.T) {
	data, err := os.ReadFile("../links/testdata/xray.json")
	if err != nil {
		t.Fatal(err)
	}
	var body atomic.Value
	body.Store(string(data))
	c := subscriptionController(t, subSS(1234, "Old"), func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("subscription-userinfo", "total=987")
		w.Header().Set("Profile-Title", "base64:VGVzdFZQTg==")
		w.Header().Set("Announce", "base64:SGVsbG8=")
		fmt.Fprint(w, body.Load())
	})
	if _, err := c.Refresh(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if len(st.Servers) != 2 || st.Servers[0].Nodes != 2 || st.Servers[1].Nodes != 1 ||
		st.Settings.Subscriptions[0].Name != "Test" || st.Settings.Subscriptions[0].Info.Announce != "Hello" {
		t.Fatal("потеряны параметры профиля или изменено заданное вручную имя")
	}
	want := "🇳🇱 Тест + #1,Повтор"
	if got := cachedServerNames(t, c); got != want || c.s.Subscriptions[0].Info.Total != 987 {
		t.Fatalf("серверы в кэше: %s", got)
	}
	body.Store(`{"outbounds":[{"protocol":"freedom"}]}`)
	if _, err := c.Refresh(t.Context(), "s"); err == nil || cachedServerNames(t, c) != want {
		t.Fatal("пустая подписка не должна менять кэш")
	}
}

func TestRefreshMigratesNamedNode(t *testing.T) {
	const legacy = "trojan://pass@127.0.0.1:443?type=tcp&security=none#Country"
	const body = `{"remarks":"Country","outbounds":[
        {"tag":"main","protocol":"trojan","settings":{"address":"127.0.0.1","port":443,"password":"pass"}},
        {"tag":"lb","protocol":"trojan","settings":{"address":"127.0.0.1","port":1234,"password":"pass"}}
    ]}`
	c := subscriptionController(t, legacy, subscriptionBody(body))
	old := c.s.Selected
	c.s.Blocks = []api.Block{{Type: api.BlockServer, Server: old}}
	c.s.Excluded = []string{old}
	if _, err := c.Refresh(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	got := c.lists["s"][0].ID()
	if old == got || c.s.Selected != got || c.s.Blocks[0].Server != got || c.s.Excluded[0] != got {
		t.Fatal("привязки старого узла не перенесены")
	}
}

func TestSubscriptionMetadata(t *testing.T) {
	c := subscriptionController(t, subSS(1234, "Old"), func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Profile-Title", "base64:VGVzdFZQTg==")
		w.Header().Set("Announce", "base64:SGVsbG8=")
		w.Header().Set("Subscription-Userinfo", "upload=100; download=200; total=0; expire=1800000000")
		fmt.Fprint(w, subSS(1235, "New"))
	})
	s := &c.s.Subscriptions[0]
	s.Name = api.HostName(s.URL)
	if _, err := c.Refresh(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	if s.Name != "TestVPN" || s.Info == nil || s.Info.Announce != "Hello" || s.Info.Total != 0 || s.Info.Upload+s.Info.Download != 300 || s.Info.Expire != 1800000000 {
		t.Fatal("не загружены имя, сообщение или сведения о безлимитной подписке")
	}
}

func TestRefreshFiltersAll(t *testing.T) {
	old, replacement := freePort(t), freePort(t)
	ss := ssServers(t, old, replacement)
	defer ss.Close()
	var body atomic.Value
	body.Store(subSS(replacement, "Hidden"))
	c := subscriptionController(t, subSS(old, "Old"), func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, body.Load())
	})
	c.s.Subscriptions[0].Exclude = []string{"Hidden"}
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	echo := echoServer(t)
	open := socks(t, c.s.ProxyPort, echo)
	defer open.Close()
	reader := bufio.NewReader(open)
	echoLine(t, open, reader, strings.Repeat("x", 4096))
	oldID := c.s.Selected
	sent, received := c.e.Traffic(c.e.Current())
	e := c.e
	if _, err := c.Refresh(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if got := c.Status(); got.Current != "" || got.State != "on" || len(e.Tags()) != 0 || e.Current() != xconf.BlockTag {
		t.Errorf("после фильтрации: current=%q, ядро=%v, цель=%q", got.Current, e.Tags(), e.Current())
	}
	if err := tryEcho(c.s.ProxyPort, echo); err == nil {
		t.Error("прошло новое соединение без разрешённых серверов")
	}
	requireClosed(t, open)
	waitFor(t, "закрытие после удаления", func() bool {
		ev := c.Stats().Switch[0]
		return ev.Connections != nil && ev.Connections.Total == 1 && ev.Connections.Closed == 1
	})
	c.mu.Lock()
	c.collectTrafficLocked(time.Now(), false)
	usage := c.hist.Usage[oldID]
	c.mu.Unlock()
	if len(usage) == 0 || received < 4096 || usage[0].Down < received || usage[0].Up < sent {
		t.Fatalf("потерян трафик удалённого сервера: %+v", usage)
	}

	body.Store(subSS(replacement, "New"))
	if _, err := c.Refresh(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	if e != c.e || activeServerName(c) != "New" || tryEcho(c.s.ProxyPort, echo) != nil || traffic(c, "New") == 0 {
		t.Fatal("новые соединения не восстановились на New")
	}
	openEcho(t, c.s.ProxyPort, echo)
	if ev := c.Stats().Switch; len(ev) != 3 || ev[1].To != "без интернета" || ev[0].From != "без интернета" || ev[0].To != "New" {
		t.Fatalf("история блокировки: %+v", ev)
	}
}

func TestRefreshPriorityReplacement(t *testing.T) {
	a, b, d := freePort(t), freePort(t), freePort(t)
	ss := ssServers(t, a, b, d)
	defer ss.Close()
	c := subscriptionController(t, subSS(a, "WorkOld")+"\n"+subSS(b, "Other"), subscriptionBody(subSS(b, "Other")+"\n"+subSS(d, "WorkNew")))
	c.s.Mode = api.ModePriority
	c.s.Blocks = []api.Block{{ID: "top", Type: api.BlockAllKeywords, Keywords: []string{"Work"}}}
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "первый выбор", func() bool { return !c.Status().Checking })
	if activeServerName(c) != "WorkOld" {
		t.Fatal("неверное исходное состояние")
	}
	c.refreshDue()
	if got := activeServerName(c); got != "WorkNew" {
		t.Fatalf("сразу после обновления выбран %s вместо WorkNew", got)
	}
	if err := tryEcho(c.s.ProxyPort, echoServer(t)); err != nil {
		t.Fatal(err)
	}
	if ev := c.Stats().Switch; len(ev) != 2 || ev[0].From != "WorkOld" || ev[0].To != "WorkNew" {
		t.Fatalf("замена с промежуточным сервером: %+v", ev)
	}
}

// Изменился лишь текст для фильтра блока. Даже если все теги остались на
// месте, повторный выбор должен произойти не дожидаясь плановой проверки.
func TestRefreshPriorityByName(t *testing.T) {
	a, b := freePort(t), freePort(t)
	ss := ssServers(t, a, b)
	defer ss.Close()
	c := subscriptionController(t, subSS(a, "Work-A")+"\n"+subSS(b, "B"), subscriptionBody(subSS(a, "A")+"\n"+subSS(b, "Work-B")))
	c.s.Mode = api.ModePriority
	c.s.Blocks = []api.Block{{ID: "top", Type: api.BlockAllKeywords, Keywords: []string{"Work"}}}
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "первый выбор", func() bool { return !c.Status().Checking })
	if _, err := c.Refresh(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "сервер из обновлённого блока", func() bool { return activeServerName(c) == "Work-B" })
	if ev := c.Stats().Switch; len(ev) != 2 || !strings.HasPrefix(ev[0].Reason, "изменился список серверов") {
		t.Fatalf("выбор после переименования: %+v", ev)
	}
}

func TestRefreshLateResponse(t *testing.T) {
	for _, scenario := range []string{"sameURL", "newURL", "lateError"} {
		t.Run(scenario, func(t *testing.T) {
			old, late, newest := freePort(t), freePort(t), freePort(t)
			gate := make(chan struct{})
			ready := make(chan struct{})
			var seq atomic.Int32
			c := subscriptionController(t, subSS(old, "Initial"), func(w http.ResponseWriter, r *http.Request) {
				if seq.Add(1) == 1 {
					close(ready)
					<-gate
					if scenario == "lateError" {
						http.Error(w, "delayed", 503)
						return
					}
					fmt.Fprint(w, subSS(late, "Stale"))
					return
				}
				fmt.Fprint(w, subSS(newest, "Fresh"))
			})
			if err := c.Connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() { defer close(done); c.refreshDue() }()
			defer func() {
				if gate != nil {
					close(gate)
					<-done
				}
			}()
			select {
			case <-ready:
			case <-time.After(time.Second * 4):
				t.Fatal("нет первого запроса")
			}
			if scenario == "newURL" {
				u := c.Status().Settings.Subscriptions[0].URL + "/changed"
				if err := c.UpdateSubscription(SubPatch{ID: "s", URL: &u}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := c.Refresh(t.Context(), "s"); err != nil {
				t.Fatal(err)
			}
			if activeServerName(c) != "Fresh" {
				t.Fatal("свежий ответ не применился")
			}
			updated := c.Status().Settings.Subscriptions[0].UpdatedAt
			c.mu.Lock()
			tried := c.tried["s"]
			c.mu.Unlock()
			close(gate)
			<-done
			gate = nil
			st := c.Status()
			sub := st.Settings.Subscriptions[0]
			if activeServerName(c) != "Fresh" || st.Servers[0].Name != "Fresh" || cachedServerNames(t, c) != "Fresh" || sub.Error != "" ||
				!sub.UpdatedAt.Equal(updated) || !c.tried["s"].Equal(tried) || !c.retryAt["s"].IsZero() {
				t.Fatalf("запоздавший ответ изменил состояние: список %s, кэш %s, ядро %s, ошибка %q", st.Servers[0].Name, cachedServerNames(t, c), activeServerName(c), sub.Error)
			}
		})
	}
}

func TestRefreshInvalidConfig(t *testing.T) {
	const bad = "vless://11111111-2222-3333-4444-555555555555@127.0.0.1:443?security=reality&type=tcp&fp=chrome&sni=www.example.org&pbk=bad#Broken"
	for _, env := range []string{"connected", "mixed", "disconnected", "badKeyOffline"} {
		t.Run(env, func(t *testing.T) {
			list := bad
			if env == "mixed" {
				list = subSS(freePort(t), "GoodNew") + "\n" + bad
			}
			if env == "badKeyOffline" {
				list = "ss://2022-blake3-aes-128-gcm:secret_invalid_key@127.0.0.1:443#Broken"
			}
			online := env == "connected" || env == "mixed"
			c := subscriptionController(t, subSS(freePort(t), "Initial"), subscriptionBody(list))
			if online {
				if err := c.Connect(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			_, updateErr := c.Refresh(t.Context(), "s")
			st := c.Status()
			if online && (activeServerName(c) != "Initial" || len(c.e.Tags()) != 1) {
				t.Error("ядро частично обновилось")
			}
			recorded := st.Settings.Subscriptions[0].Error
			cache := cachedServerNames(t, c)
			c.Disconnect()
			reboot := New(c.dir, "test", false)
			defer reboot.Close()
			connectErr := reboot.Connect(t.Context())
			if updateErr == nil || recorded == "" || strings.Contains(recorded, "secret_invalid_key") || !st.Settings.Subscriptions[0].UpdatedAt.IsZero() || len(st.Servers) != 1 || st.Servers[0].Name != "Initial" || cache != "Initial" ||
				connectErr != nil || activeServerName(reboot) != "Initial" || reboot.Status().Settings.Subscriptions[0].Error == "" {
				t.Fatalf("не сохранён рабочий список: обновление %v, ошибка %q, кэш %q, повторное подключение %v", updateErr, recorded, cache, connectErr)
			}
		})
	}
}

func TestRefreshWebSocketHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	host := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case host <- r.Host:
			cancel()
		default:
		}
		http.Error(w, "только проверка Host", http.StatusBadRequest)
	}))
	defer server.Close()
	base := "vless://11111111-2222-3333-4444-555555555555@" + server.Listener.Addr().String() + "?type=ws&security=none&host="
	c := subscriptionController(t, base+"old.example.org#Server", subscriptionBody(base+"new.example.org#Server"))
	c.s.Mode = api.ModeRoutes
	c.s.Routes = []api.Route{{ID: "web", Name: "Web", Blocks: []api.Block{{Type: api.BlockServer, Server: c.s.Selected}}, Fallback: api.FallbackBlock}}
	c.s.Blocks = []api.Block{{ID: "top", Type: api.BlockServer, Server: c.s.Selected}}
	c.selMu.Lock()
	defer c.selMu.Unlock()
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer c.Disconnect()
	before := c.Status()
	if _, err := c.Refresh(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	after := c.Status()
	id := after.Servers[0].ID
	if before.Routes[0].Fallback || after.Routes[0].Current != id || after.Routes[0].Fallback {
		t.Errorf("привязка маршрута: %+v", after.Routes[0])
	}
	if p, ok := c.e.Profile(c.e.RouteTarget(xconf.RouteTag("web"))); !ok || p.Host != "new.example.org" {
		t.Errorf("новый Host не применён в ядре: %q", p.Host)
	}
	// Проверяем и сам запрос Xray. Сервер принимает только заголовки рукопожатия.
	_, _ = c.e.Ping(ctx, c.e.RouteTarget(xconf.RouteTag("web")))
	select {
	case got := <-host:
		if got != "new.example.org" {
			t.Errorf("Host в запросе %q", got)
		}
	default:
		t.Error("нет запроса с новым Host")
	}
	saved, err := loadSettings(c.settingsPath())
	if err != nil || saved.Selected != id || len(saved.Routes) != 1 || len(saved.Routes[0].Blocks) != 1 || len(saved.Blocks) != 1 ||
		saved.Routes[0].Blocks[0].Server != id || saved.Blocks[0].Server != id {
		t.Fatalf("не сохранились привязки для %s: %v", id, err)
	}
}

func TestRefreshErrorAndRename(t *testing.T) {
	for _, body := range []string{"empty", "error", "rename"} {
		t.Run(body, func(t *testing.T) {
			p := freePort(t)
			c := subscriptionController(t, subSS(p, "Original"), func(w http.ResponseWriter, r *http.Request) {
				switch body {
				case "error":
					http.Error(w, "error", 503)
				case "rename":
					fmt.Fprint(w, subSS(p, "Renamed"))
				}
			})
			if err := c.Connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			_, err := c.Refresh(t.Context(), "s")
			want := "Original"
			if body == "rename" {
				want = "Renamed"
			}
			if (err == nil) != (body == "rename") || activeServerName(c) != want || cachedServerNames(t, c) != want || len(c.Stats().Switch) != 1 {
				t.Error("неожиданное изменение")
			}
		})
	}
}

func TestRefreshWebSocketIdentity(t *testing.T) {
	const base = "vless://11111111-2222-3333-4444-555555555555@127.0.0.1:443?type=ws&security=none&host="
	const a, b, d = base + "a#First", base + "b#Second", base + "d#Renamed"
	for _, tc := range []struct {
		name, before, after string
		migrate             bool
	}{
		{"rename", a, d, true},
		{"sameSibling", a + "\n" + b, b + "\n" + d, true},
		{"duplicate", a + "\n" + a, d, true},
		{"ambiguous", a, b + "\n" + d, false},
		{"previousStillPresent", a, a + "\n" + d, false},
		{"differentPath", a, base + "d&path=/other#First", false},
		{"differentSubscription", a, d, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := subscriptionController(t, tc.before, subscriptionBody(tc.after))
			old := c.s.Selected
			c.s.Excluded = []string{old}
			if tc.name == "differentSubscription" {
				c.s.Subscriptions = append(c.s.Subscriptions, api.Subscription{ID: "second", Enabled: true})
				c.lists["second"] = links.ParseMany(a)
			}
			if _, err := c.Refresh(t.Context(), "s"); err != nil {
				t.Fatal(err)
			}
			want := old
			if tc.migrate {
				want = links.ParseMany(d)[0].ID()
			}
			st := c.Status()
			if st.Settings.Selected != want || len(st.Settings.Excluded) != 1 || st.Settings.Excluded[0] != want {
				t.Fatalf("ожидали %s, выбран %s, исключены %v", want, st.Settings.Selected, st.Settings.Excluded)
			}
		})
	}
}

func TestRefreshEmptyRouteFallbacks(t *testing.T) {
	port := freePort(t)
	ss := ssServers(t, port)
	defer ss.Close()
	c := subscriptionController(t, subSS(port, "Old"), subscriptionBody(subSS(port, "Excluded")))
	c.s.Subscriptions[0].Exclude = []string{"Excluded"}
	c.s.Mode = api.ModeRoutes
	blocks := []api.Block{{Type: api.BlockSubscription, Sub: "s"}}
	c.s.Routes = []api.Route{
		{ID: "closed", Name: "Closed", Blocks: blocks, Fallback: api.FallbackBlock},
		{ID: "open", Name: "Open", Blocks: blocks, Fallback: api.FallbackDirect},
	}
	c.s.ProxyRoute = "closed"
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Refresh(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	echo := echoServer(t)
	if c.e.RouteTarget(xconf.RouteTag("closed")) != xconf.BlockTag || tryEcho(c.s.ProxyPort, echo) == nil {
		t.Fatal("маршрут без выхода пропускает трафик")
	}
	if err := c.SetRestRoutes("", "open"); err != nil {
		t.Fatal(err)
	}
	if c.e.RouteTarget(xconf.RouteTag("open")) != xconf.DirectTag || tryEcho(c.s.ProxyPort, echo) != nil {
		t.Fatal("явное запасное действие напрямую не работает")
	}
	if err := c.SetMode(api.ModeManual); err != nil {
		t.Fatal(err)
	}
	if tryEcho(c.s.ProxyPort, echo) == nil {
		t.Fatal("при выходе из маршрутов включился прямой выход")
	}
	if err := c.UpdateSubscription(SubPatch{ID: "s", Exclude: &[]string{}}); err != nil {
		t.Fatal(err)
	}
	if err := tryEcho(c.s.ProxyPort, echo); err != nil {
		t.Fatal(err)
	}
}
