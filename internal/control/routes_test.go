package control

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/links"
	"github.com/mkred/xray-client-windows/internal/logx"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

func captureServiceLog(t *testing.T, c *Controller) func() string {
	t.Helper()
	old := slog.Default()
	rot, err := logx.Setup(c.logPath, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		slog.SetDefault(old)
		logx.CaptureXray()
		rot.Close()
	})
	return func() string {
		t.Helper()
		lines, err := c.Logs(100)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(lines, "\n")
	}
}

// Общий сервер FI не входит ни в один маршрут. При обновлении подписки
// один сервер переименован, другой заменён, два маршрута делят один сервер.
func TestRouteLogsOnRefresh(t *testing.T) {
	const ss = "ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:"
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, ss+"1#FI\n"+ss+"2#DE-new\n"+ss+"4#Web-CH")
	}))
	defer sub.Close()
	c := New(t.TempDir(), "test", false)
	logs := captureServiceLog(t, c)
	// Не даём фоновому выбору заменить цели до проверки журнала.
	c.selMu.Lock()
	defer c.selMu.Unlock()
	defer c.Close()
	c.s.Tun, c.s.ProxyPort, c.s.Mode = false, freePort(t), api.ModeRoutes
	c.s.Subscriptions = []api.Subscription{{ID: "sub", URL: sub.URL, Enabled: true}}
	ps := links.ParseMany(ss + "1#FI\n" + ss + "2#DE\n" + ss + "3#Web-NL")
	c.lists["sub"] = ps
	de := []api.Block{{Type: api.BlockServer, Server: ps[1].ID()}}
	c.s.Routes = []api.Route{
		{ID: "work", Name: "Работа", Blocks: de},
		{ID: "web", Name: "Браузеры", Blocks: []api.Block{{Type: api.BlockAllKeywords, Keywords: []string{"Web-"}}}},
		{ID: "chat", Name: "Чат", Blocks: de},
		{ID: "direct", Name: "Игры", Fallback: api.FallbackDirect},
		{ID: "block", Name: "Почта", Fallback: api.FallbackBlock},
	}
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	const before = "[Работа=DE, Браузеры=Web-NL, Чат=DE, Игры=напрямую, Почта=без интернета]"
	const after = "[Работа=DE-new, Браузеры=Web-CH, Чат=DE-new, Игры=напрямую, Почта=без интернета]"
	if ev := c.Stats().Switch; len(ev) != 1 || ev[0].To != before {
		t.Fatalf("подключение: %+v", ev)
	}
	if _, err := c.Refresh(t.Context(), "sub"); err != nil {
		t.Fatal(err)
	}
	if ev := c.Stats().Switch; len(ev) != 2 || ev[0].From != "Web-NL" || ev[0].To != "Web-CH" ||
		ev[0].Kind != api.SwitchSettings || !strings.Contains(ev[0].Reason, "Браузеры") {
		t.Errorf("ждём одно переключение маршрута без промежуточных целей и переименований: %+v", ev)
	}
	const changed = "список серверов изменён без перезапуска"
	got := logs()
	if !strings.Contains(got, "routes="+before) || !strings.Contains(got, changed+" added=1 removed=1 kept=2 routes="+after) ||
		strings.Contains(got, "current=") || strings.Contains(got, "текущий сервер") || strings.Contains(got, "server=FI") {
		t.Fatalf("журнал маршрутов:\n%s", got)
	}
	// Выбор FI вручную выводит из «Маршрутов», хотя общий сервер и так FI.
	if err := c.Use(ps[0].ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddLinks(ss + "5#ES"); err != nil {
		t.Fatal(err)
	}
	got = logs()
	if !strings.Contains(got, "from="+after+" to=FI") || !strings.Contains(got, changed+" added=1 removed=0 kept=3 current=FI") {
		t.Fatalf("журнал ручного режима:\n%s", got)
	}
}

// Режим «Маршруты» в службе: у маршрута свой сервер по его блокам, запасной вариант,
// правка маршрута и смена режима на ходу.
// Программа определяется по процессу — здесь это сам тест через локальный прокси.
func TestRoutes(t *testing.T) {
	echo := echoServer(t)
	portA, portB := freePort(t), freePort(t)
	srv := ssServers(t, portA, portB)
	defer srv.Close()
	slowA, slowB := new(atomic.Int64), new(atomic.Int64)
	proxyA, proxyB := delayProxy(t, portA, slowA), delayProxy(t, portB, slowB)

	dir := looseTempDir(t)
	s := Defaults()
	s.Tun, s.ProxyPort = false, freePort(t)
	saveSettings(dir+"/settings.json", s)
	c := New(dir, "test", false)
	defer c.Close()
	c.AddLinks(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#A-nl\nss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#B-de", proxyA, proxyB))
	ids := map[string]string{}
	for _, sv := range c.Status().Servers {
		ids[sv.Name] = sv.ID
	}
	self, _ := os.Executable()
	me := filepath.Base(self)
	if runtime.GOOS == "windows" {
		me = strings.ToUpper(me) // в том числе .EXE, проверяем реальный локальный прокси
	}

	// Маршрут «Работа»: эта программа, только серверы «b-», нет рабочих — без интернета
	work, err := c.SaveRoute(api.Route{Name: "Работа", Apps: []string{me, " ", me}, Fallback: "x",
		Blocks: []api.Block{{Type: api.BlockAllKeywords, Keywords: []string{"b-"}}}})
	if err != nil {
		t.Fatal(err)
	}
	web, _ := c.SaveRoute(api.Route{Name: "Браузеры", Apps: []string{"chrome.exe"}, Fallback: api.FallbackDirect,
		Blocks: []api.Block{{Type: api.BlockAllKeywords, Keywords: []string{"a-"}}}})
	st := c.Status().Settings
	if len(st.Routes) != 2 || len(st.Routes[0].Apps) != 1 || st.Routes[0].Fallback != api.FallbackBlock || st.ProxyRouteID() != work || st.RestRoute != api.RouteDirect {
		t.Fatalf("%+v", st)
	}
	if err := c.SetMode(api.ModeRoutes); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	route := func(id string) api.RouteState {
		for _, r := range c.Status().Routes {
			if r.ID == id {
				return r
			}
		}
		t.Fatalf("нет маршрута %s", id)
		return api.RouteState{}
	}
	waitFor(t, "маршруты на своих серверах", func() bool {
		return route(work).Current == ids["B-de"] && route(web).Current == ids["A-nl"] && !c.Status().Checking
	})
	if b := route(work).Blocks; len(b) != 1 || b[0].Status != "active" {
		t.Fatalf("%+v", b)
	}

	settings := c.Status().Settings
	settings.UpdateViaVPN = true
	if _, err := c.SaveSettings(context.Background(), settings); err != nil {
		t.Fatal(err)
	}
	if cn, err := c.updateDial(context.Background(), "tcp", echo); err == nil {
		cn.Close()
		t.Fatal("без выбора использован другой маршрут")
	}
	settings.UpdateRoute = web
	if restarted, err := c.SaveSettings(context.Background(), settings); err != nil || restarted {
		t.Fatalf("update route: restart=%v err=%v", restarted, err)
	}
	c.mu.Lock()
	target := c.nameLocked(c.updateTagLocked(c.e))
	c.mu.Unlock()
	if target != "A-nl" {
		t.Fatalf("update route: %s", target)
	}
	putty := socks(t, s.ProxyPort, echo)
	defer putty.Close()
	rd := bufio.NewReader(putty)
	upB := traffic(c, "B-de")
	echoLine(t, putty, rd, "via work route")
	if traffic(c, "B-de") <= upB {
		t.Fatal("программа маршрута «Работа» прошла не через B")
	}

	// Маршрут перенастроили на «a-»: прежние соединения закрываются
	if _, err := c.SaveRoute(api.Route{ID: work, Name: "Работа", Apps: []string{me},
		Blocks: []api.Block{{Type: api.BlockAllKeywords, Keywords: []string{"a-"}}}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "маршрут на A", func() bool { return route(work).Current == ids["A-nl"] })
	requireClosed(t, putty)
	waitFor(t, "закрытие соединения при редактировании маршрута", func() bool {
		found := 0
		for _, ev := range c.Stats().Switch {
			if ev.From == "B-de" && ev.To == "A-nl" && strings.Contains(ev.Reason, "Работа") {
				if ev.Kind != api.SwitchSettings || ev.Connections == nil || ev.Connections.Total != 1 || ev.Connections.Closed != 1 {
					return false
				}
				found++
			}
		}
		return found == 1
	})
	upA := traffic(c, "A-nl")
	onA := openEcho(t, s.ProxyPort, echo)
	if traffic(c, "A-nl") <= upA {
		t.Fatal("новое соединение не через A")
	}

	// A упал: «Работа» — без интернета, «Браузеры» — напрямую
	slowA.Store(-1)
	waitFor(t, "запасные варианты", func() bool { return route(work).Fallback && route(web).Fallback })
	c.mu.Lock()
	direct := c.updateTagLocked(c.e)
	c.mu.Unlock()
	if direct != xconf.DirectTag {
		t.Fatalf("ожидался прямой выход маршрута, получен %q", direct)
	}
	settings = c.Status().Settings
	settings.UpdateRoute = work
	if _, err := c.SaveSettings(context.Background(), settings); err != nil {
		t.Fatal(err)
	}
	if cn, err := c.updateDial(context.Background(), "tcp", echo); err == nil {
		cn.Close()
		t.Fatal("обновление пошло напрямую вместо выбранного VPN-маршрута")
	}
	if tryEcho(s.ProxyPort, echo) == nil {
		t.Fatal("маршрут без интернета пропустил соединение")
	}
	requireClosed(t, onA)
	sw := c.Stats().Switch
	if len(sw) == 0 || sw[0].Kind != api.SwitchFail || !strings.Contains(sw[0].Reason, "нет рабочих серверов") {
		t.Fatalf("%+v", sw)
	}
	// Ожил — маршрут сразу возвращается на сервер
	slowA.Store(0)
	waitFor(t, "возврат с запасного", func() bool { return route(work).Current == ids["A-nl"] })
	if err := tryEcho(s.ProxyPort, echo); err != nil {
		t.Fatal(err)
	}

	// Программа переехала в другой маршрут — из старого она убирается
	if _, err := c.SaveRoute(api.Route{ID: web, Name: "Браузеры", Apps: []string{"chrome.exe", strings.ToLower(me)}, Fallback: api.FallbackDirect,
		Blocks: []api.Block{{Type: api.BlockAllKeywords, Keywords: []string{"b-"}}}}); err != nil {
		t.Fatal(err)
	}
	if a := c.Status().Settings.Routes[0].Apps; len(a) != 0 {
		t.Fatalf("программа осталась в двух маршрутах: %v", a)
	}

	// Смена режима туда и обратно — правила на ходу
	if err := c.SetMode(api.ModeFastest); err != nil {
		t.Fatal(err)
	}
	openEcho(t, s.ProxyPort, echo)
	if r := route(work); r.Current != "" || r.Fallback {
		t.Fatalf("вне режима маршрутов у маршрута нет сервера: %+v", r)
	}
	if err := c.SetMode(api.ModeRoutes); err != nil {
		t.Fatal(err)
	}
	openEcho(t, s.ProxyPort, echo)
	if err := c.SetRestRoutes(web, api.RouteDirect); err != nil {
		t.Fatal(err)
	}
	if c.SetRestRoutes("nope", "") == nil {
		t.Fatal("несуществующий маршрут принят")
	}
	if err := c.MoveRoute(web, -1); err != nil || c.Status().Settings.Routes[0].ID != web {
		t.Fatal(err)
	}

	// Удалённый маршрут: остальные программы снова напрямую
	if err := c.DeleteRoute(web); err != nil {
		t.Fatal(err)
	}
	if st := c.Status().Settings; st.RestRoute != api.RouteDirect || len(st.Routes) != 1 {
		t.Fatalf("%+v", st)
	}
	openEcho(t, s.ProxyPort, echo)

	// Ручной выбор сервера выключает маршруты, как в Android-версии
	if err := c.Use(ids["A-nl"]); err != nil {
		t.Fatal(err)
	}
	openEcho(t, s.ProxyPort, echo)
	c.Disconnect()
	if st := New(dir, "test", false).Status().Settings; st.Mode != api.ModeManual || len(st.Routes) != 1 || st.Routes[0].ID != work {
		t.Fatalf("%+v", st)
	}
}

// traffic — байты через сервер с таким названием с запуска ядра.
func traffic(c *Controller, name string) int64 {
	for _, s := range c.Status().Servers {
		if s.Name == name {
			return s.Up + s.Down
		}
	}
	return 0
}

// tryEcho — новое соединение через прокси и один обмен строкой.
func tryEcho(proxyPort int, target string) error {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", proxyPort), 3*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	host, port, _ := net.SplitHostPort(target)
	var p int
	fmt.Sscan(port, &p)
	c.Write([]byte{5, 1, 0})
	b := make([]byte, 2)
	if _, err := io.ReadFull(c, b); err != nil {
		return err
	}
	c.Write(append(append([]byte{5, 1, 0, 1}, net.ParseIP(host).To4()...), byte(p>>8), byte(p)))
	head := make([]byte, 10)
	if _, err := io.ReadFull(c, head); err != nil {
		return err
	}
	io.WriteString(c, "ping\n")
	got, err := bufio.NewReader(c).ReadString('\n')
	if err == nil && got != "ping\n" {
		err = fmt.Errorf("got %q", got)
	}
	return err
}

// Сразу после подключения, ещё до проверки серверов, маршрут уже стоит на сервере своих
// блоков, а не на общем текущем.
func TestRoutesPresetBeforeCheck(t *testing.T) {
	portA, portB := freePort(t), freePort(t)
	srv := ssServers(t, portA, portB)
	defer srv.Close()
	slowA, slowB := new(atomic.Int64), new(atomic.Int64)
	slowB.Store(2000) // проверка B идёт долго: смотрим, куда маршрут встал до её конца
	proxyA, proxyB := delayProxy(t, portA, slowA), delayProxy(t, portB, slowB)

	dir := looseTempDir(t)
	s := Defaults()
	s.Tun, s.ProxyPort = false, freePort(t)
	saveSettings(dir+"/settings.json", s)
	c := New(dir, "test", false)
	defer c.Close()
	c.AddLinks(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#A-nl\nss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#B-de", proxyA, proxyB))
	id, err := c.SaveRoute(api.Route{Name: "Нейросети", Apps: []string{"claude.exe"},
		Blocks: []api.Block{{Type: api.BlockAllKeywords, Keywords: []string{"b-"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetMode(api.ModeRoutes); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	got := c.nameLocked(c.e.RouteTarget(xconf.RouteTag(id)))
	c.mu.Unlock()
	if got != "B-de" {
		t.Fatalf("до проверки маршрут на %q, ждали B-de", got)
	}
}

// looseTempDir — как t.TempDir, но без ошибки, если удалить папку сразу не вышло:
// в Windows фоновые проверки контроллера иногда ещё держат файл в момент очистки.
func looseTempDir(t *testing.T) string {
	dir, err := os.MkdirTemp("", "crossway-test-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for i := 0; i < 20 && os.RemoveAll(dir) != nil; i++ {
			time.Sleep(100 * time.Millisecond)
		}
	})
	return dir
}

// Статистика в «Маршрутах»: пинг — по строке на маршрут с его сервером, время в топе —
// только секундам с трафиком, а не каждому серверу маршрута подряд.
func TestRoutesStats(t *testing.T) {
	echo := echoServer(t)
	portA, portB := freePort(t), freePort(t)
	srv := ssServers(t, portA, portB)
	defer srv.Close()

	dir := looseTempDir(t)
	s := Defaults()
	s.Tun, s.ProxyPort = false, freePort(t)
	saveSettings(dir+"/settings.json", s)
	c := New(dir, "test", false)
	defer c.Close()
	c.AddLinks(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#A-nl\nss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#B-de", portA, portB))
	ids := map[string]string{}
	for _, sv := range c.Status().Servers {
		ids[sv.Name] = sv.ID
	}
	self, _ := os.Executable()
	work, _ := c.SaveRoute(api.Route{Name: "Работа", Color: "#F5B971", Apps: []string{filepath.Base(self)},
		Blocks: []api.Block{{Type: api.BlockAllKeywords, Keywords: []string{"b-"}}}})
	web, _ := c.SaveRoute(api.Route{Name: "Браузеры", Apps: []string{"chrome.exe"},
		Blocks: []api.Block{{Type: api.BlockAllKeywords, Keywords: []string{"a-"}}}})
	nobody, _ := c.SaveRoute(api.Route{Name: "Пусто", Apps: []string{"none.exe"}, Fallback: api.FallbackDirect,
		Blocks: []api.Block{{Type: api.BlockAllKeywords, Keywords: []string{"нет таких"}}}})
	if err := c.SetMode(api.ModeRoutes); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "пинг по маршрутам", func() bool {
		p := c.Stats().Pings
		return len(p) == 3 && p[0].ID == ids["B-de"] && p[1].ID == ids["A-nl"] && len(p[0].Points) > 0 && len(p[1].Points) > 0
	})
	st := c.Stats()
	if st.Ping != nil {
		t.Fatalf("пинг «текущего сервера» в маршрутах: %+v", st.Ping)
	}
	if p := st.Pings; p[0].Route != "Работа" || p[0].RouteID != work || p[0].Color != "#F5B971" || p[1].RouteID != web ||
		p[2].RouteID != nobody || p[2].ID != "" || p[2].Fallback != api.FallbackDirect {
		t.Fatalf("%+v", p)
	}

	secs := func(id string) int64 {
		for _, u := range c.Stats().Periods["24"].Top {
			if u.ID == id {
				return u.Seconds
			}
		}
		return 0
	}
	time.Sleep(2500 * time.Millisecond) // без трафика время не идёт ни одному серверу
	if a, b := secs(ids["A-nl"]), secs(ids["B-de"]); a != 0 || b != 0 {
		t.Fatalf("время без трафика: A=%d B=%d", a, b)
	}
	putty := socks(t, s.ProxyPort, echo)
	defer putty.Close()
	rd := bufio.NewReader(putty)
	waitFor(t, "время серверу «Работы»", func() bool {
		echoLine(t, putty, rd, strings.Repeat("x", 8000)) // программа качает, а не шлёт по байту
		return secs(ids["B-de"]) > 0
	})
	if a := secs(ids["A-nl"]); a != 0 {
		t.Fatalf("время простаивающему маршруту: %d", a)
	}
}

// Кнопка «Пинг»: у сервера значок проверки, пока его пинг не пришёл, потом значок снимается.
func TestPingShowsChecking(t *testing.T) {
	portA, portB := freePort(t), freePort(t)
	srv := ssServers(t, portA, portB)
	defer srv.Close()
	slow := new(atomic.Int64)
	proxyB := delayProxy(t, portB, slow)

	dir := looseTempDir(t)
	s := Defaults()
	s.Tun, s.ProxyPort = false, freePort(t)
	saveSettings(dir+"/settings.json", s)
	c := New(dir, "test", false)
	defer c.Close()
	c.AddLinks(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#A\nss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#B", portA, proxyB))
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	checking := func(name string) bool {
		for _, sv := range c.Status().Servers {
			if sv.Name == name {
				return sv.Checking
			}
		}
		t.Fatalf("нет сервера %s", name)
		return false
	}
	slow.Store(1500)
	done := make(chan struct{})
	go func() { c.Ping(context.Background()); close(done) }()
	waitFor(t, "A проверен, B ещё ждёт", func() bool { return !checking("A") && checking("B") })
	<-done
	if checking("A") || checking("B") {
		t.Fatal("значок проверки остался")
	}
	// Из окна «Пинг» отвечает сразу: проверка в фоне, иначе канал окна занят и статус
	// с пингами по одному не доходит до конца проверки
	start0 := time.Now()
	if _, err := c.Handle(context.Background(), "ping", nil); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start0); d > 500*time.Millisecond || !checking("B") {
		t.Fatalf("ping из окна ждал проверку: %v, B checking=%v", d, checking("B"))
	}
	waitFor(t, "фоновая проверка закончилась", func() bool { return !checking("A") && !checking("B") })
	// Страница сервера: только он, медленный B не ждём
	idA := ""
	for _, sv := range c.Status().Servers {
		if sv.Name == "A" {
			idA = sv.ID
		}
	}
	start := time.Now()
	if err := c.PingSome(context.Background(), "", idA); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("проверка одного сервера ждала остальные: %v", d)
	}
	// Подписка, которой нет у этих серверов (они добавлены ссылками), — ничего не проверяется
	if err := c.PingSome(context.Background(), "нет-такой", ""); err != nil || time.Since(start) > 2*time.Second {
		t.Fatalf("err=%v", err)
	}
}

// Первый сервер сохранён вручную и имеет лучший пинг, но в блоке прокси только второй.
func TestProxyFirstConnectionRespectsServerBlock(t *testing.T) {
	echo := echoServer(t)
	a, b := freePort(t), freePort(t)
	srv := ssServers(t, a, b)
	defer srv.Close()
	dir := looseTempDir(t)
	s := Defaults()
	s.Tun, s.ProxyPort = false, freePort(t)
	if err := saveSettings(dir+"/settings.json", s); err != nil {
		t.Fatal(err)
	}
	c := New(dir, "test", false)
	defer c.Close()
	if _, err := c.AddLinks(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#NL\nss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#Auto3", a, b)); err != nil {
		t.Fatal(err)
	}
	ps := c.usableLocked()
	c.s.Selected = ps[0].ID()
	c.pings[ps[0].Key()] = 1
	_, err := c.SaveRoute(api.Route{Name: "Прокси", Blocks: []api.Block{{Type: api.BlockServer, Server: ps[1].ID()}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = c.SetMode(api.ModeRoutes); err != nil {
		t.Fatal(err)
	}
	// Задерживаем фоновый выбор до конца обмена через SOCKS.
	c.selMu.Lock()
	defer c.selMu.Unlock()
	if err = c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := c.Status().Routes[0].Current; got != ps[1].ID() {
		t.Fatalf("неверный стартовый сервер %s", got)
	}
	conn := socks(t, s.ProxyPort, echo)
	defer conn.Close()
	echoLine(t, conn, bufio.NewReader(conn), "first proxy connection")
	if traffic(c, "Auto3") == 0 || traffic(c, "NL") != 0 {
		t.Fatal("трафик должен идти только через Auto3")
	}
	if err := c.RemoveServer(ps[1].ID()); err != nil {
		t.Fatal(err)
	}
	if got := c.Status().Routes[0]; !got.Fallback || got.Current != "" {
		t.Fatalf("после удаления выбран чужой сервер: %+v", got)
	}
	if ev := c.Stats().Switch; len(ev) != 2 || ev[0].From != "Auto3" || ev[0].To != "без интернета" ||
		!strings.Contains(ev[0].Reason, "Прокси") {
		t.Fatalf("переход маршрута на запасной вариант: %+v", ev)
	}
}
