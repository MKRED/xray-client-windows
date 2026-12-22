package engine

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/mkred/xray-client-windows/internal/links"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Два маршрута по очереди получают соединения одного процесса. Даже при
// общем сервере смена цели одного маршрута не должна затрагивать другой.
func TestRoutesCloseOnlyChangedRoute(t *testing.T) {
	echo := startEcho(t)
	portA, portB := freePort(t), freePort(t)
	for portB == portA {
		portB = freePort(t)
	}
	srv := startSSServers(t, portA, portB)
	defer srv.Close()
	proxyPort := freePort(t)
	ss := func(port int, name string) links.Profile {
		p, err := links.Parse(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#%s", port, name))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// Выбираем маршрут по входу прокси, чтобы проверка изоляции не зависела
	// от поиска процесса в ОС при повторном использовании исходного порта.
	routes := &xconf.Routes{List: []xconf.Route{{Tag: "r-web"}}, Proxy: "r-web"}
	e, err := Start(xconf.Options{ProxyPort: proxyPort, Routes: routes}, []links.Profile{ss(portA, "A"), ss(portB, "B")})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if got := e.RouteTarget("r-web"); got != xconf.BlockTag {
		t.Fatalf("маршрут до выбора службы должен быть заблокирован, а идёт через %q", got)
	}
	if err := e.UseRoute("r-web", "srv-1"); err != nil {
		t.Fatal(err)
	}
	through := func(tag string, f func()) {
		t.Helper()
		u0, d0 := e.Traffic(tag)
		f()
		if u, d := e.Traffic(tag); u+d <= u0+d0 {
			t.Fatalf("трафик не прошёл через %s", tag)
		}
	}

	c1 := socksDial(t, proxyPort, echo)
	defer c1.Close()
	r1 := bufio.NewReader(c1)
	through("srv-1", func() { roundTrip(t, c1, r1, "proxy rest") })

	// 1. Сервер маршрута сменился: старое соединение закрыто, новое идёт через B
	if err := e.UseRoute("r-web", "srv-2"); err != nil {
		t.Fatal(err)
	}
	requireClosed(t, c1)
	c2 := socksDial(t, proxyPort, echo)
	defer c2.Close()
	r2 := bufio.NewReader(c2)
	through("srv-2", func() { roundTrip(t, c2, r2, "new after route switch") })

	// 2. Новые подключения прокси идут в созданный на ходу маршрут.
	routes2 := &xconf.Routes{List: []xconf.Route{routes.List[0], {Tag: "r-me"}}, Proxy: "r-me"}
	if err := e.SetRoutesWithTargets(routes2, map[string]string{"r-me": "srv-2"}); err != nil {
		t.Fatal(err)
	}
	through("srv-2", func() { roundTrip(t, c2, r2, "old after new route") })
	c3 := socksDial(t, proxyPort, echo)
	defer c3.Close()
	r3 := bufio.NewReader(c3)
	through("srv-2", func() { roundTrip(t, c3, r3, "own route") })

	// 3. Рабочих серверов нет — «без интернета»: новые соединения не проходят, потоки другого маршрута живы
	if err := e.UseRoute("r-me", xconf.BlockTag); err != nil {
		t.Fatal(err)
	}
	if err := tryRoundTrip(proxyPort, echo); err == nil {
		t.Fatal("маршрут без интернета пропустил новое соединение")
	}
	requireClosed(t, c3)
	through("srv-2", func() { roundTrip(t, c2, r2, "other route still alive") })
	if err := e.UseRoute("r-me", xconf.DirectTag); err != nil {
		t.Fatal(err)
	}
	if err := tryRoundTrip(proxyPort, echo); err != nil {
		t.Fatal("напрямую:", err)
	}

	direct := socksDial(t, proxyPort, echo)
	defer direct.Close()
	roundTrip(t, direct, bufio.NewReader(direct), "direct")
	if err := e.UseRoute("r-me", "srv-1"); err != nil {
		t.Fatal(err)
	}
	requireClosed(t, direct)
	restored := socksDial(t, proxyPort, echo)
	defer restored.Close()
	through("srv-1", func() { roundTrip(t, restored, bufio.NewReader(restored), "restored") })
	if err := e.UseRoute("r-web", "srv-2"); err != nil {
		t.Fatal(err)
	}
	through("srv-2", func() { roundTrip(t, c2, r2, "same target") })

	// 4. Тот же маршрут удалили и вернули — балансировщик не создаётся второй раз
	if err := e.SetRoutes(routes); err != nil {
		t.Fatal(err)
	}
	requireClosed(t, restored)
	roundTrip(t, c2, r2, "unaffected by removal")
	if err := e.SetRoutes(routes2); err != nil {
		t.Fatal(err)
	}

	// 5. Обратно в обычный режим.
	if err := e.SetRoutes(nil); err != nil {
		t.Fatal(err)
	}
	requireClosed(t, c2)
	c4 := socksDial(t, proxyPort, echo)
	defer c4.Close()
	through(e.Current(), func() { roundTrip(t, c4, bufio.NewReader(c4), "plain mode") })

	// 6. Сервер маршрута исчез из подписки — до выбора службы запрещаем выход через чужой сервер
	e.SetRoutes(routes2)
	e.UseRoute("r-web", "srv-2")
	if _, err := e.SyncServers([]links.Profile{ss(portA, "A")}); err != nil {
		t.Fatal(err)
	}
	if got := e.RouteTarget("r-web"); got != xconf.BlockTag {
		t.Fatalf("ожидалась блокировка до назначения новой цели: %q", got)
	}
	if err := e.UseRoute("r-nope", "srv-1"); err == nil {
		t.Fatal("несуществующий маршрут")
	}
}

// tryRoundTrip — новое соединение через прокси и один обмен; ошибка, если не прошло.
func tryRoundTrip(proxyPort int, target string) error {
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
	msg := append([]byte{5, 1, 0, 1}, net.ParseIP(host).To4()...)
	c.Write(append(msg, byte(p>>8), byte(p)))
	head := make([]byte, 10)
	if _, err := io.ReadFull(c, head); err != nil {
		return err
	}
	if head[1] != 0 {
		return fmt.Errorf("socks %d", head[1])
	}
	io.WriteString(c, "ping\n")
	got, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		return err
	}
	if got != "ping\n" {
		return fmt.Errorf("got %q", got)
	}
	return nil
}
