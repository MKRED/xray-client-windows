package engine

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mkred/xray-client-windows/internal/links"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Режим «Маршруты» на ходу: у маршрута свой сервер, смена сервера маршрута, новый маршрут
// и запасной «без интернета» не рвут уже открытые соединения. Программа определяется
// по процессу: здесь это сам тест, который ходит через локальный прокси.
func TestRoutesKeepOpenConnections(t *testing.T) {
	echo := startEcho(t)
	portA, portB, proxyPort := freePort(t), freePort(t), freePort(t)
	srv := startSSServers(t, portA, portB)
	defer srv.Close()
	ss := func(port int, name string) links.Profile {
		p, err := links.Parse(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#%s", port, name))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	self, _ := os.Executable()
	me := filepath.Base(self)

	// Сначала маршрутов нет, остальные клиенты прокси — маршрут «r-web»
	routes := &xconf.Routes{List: []xconf.Route{{Tag: "r-web", Apps: []string{"chrome.exe"}}}, Proxy: "r-web"}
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

	// 1. Сервер маршрута сменился: старое соединение остаётся на A, новое идёт через B
	if err := e.UseRoute("r-web", "srv-2"); err != nil {
		t.Fatal(err)
	}
	through("srv-1", func() { roundTrip(t, c1, r1, "old after route switch") })
	c2 := socksDial(t, proxyPort, echo)
	defer c2.Close()
	r2 := bufio.NewReader(c2)
	through("srv-2", func() { roundTrip(t, c2, r2, "new after route switch") })

	// 2. Новый маршрут с этой программой — свой балансировщик добавляется на ходу
	routes2 := &xconf.Routes{List: []xconf.Route{routes.List[0], {Tag: "r-me", Apps: []string{me}}}, Proxy: "r-web"}
	if err := e.SetRoutes(routes2); err != nil {
		t.Fatal(err)
	}
	if err := e.UseRoute("r-me", "srv-1"); err != nil {
		t.Fatal(err)
	}
	through("srv-2", func() { roundTrip(t, c2, r2, "old after new route") })
	c3 := socksDial(t, proxyPort, echo)
	defer c3.Close()
	r3 := bufio.NewReader(c3)
	through("srv-1", func() { roundTrip(t, c3, r3, "own route") })

	// 3. Рабочих серверов нет — «без интернета»: новые соединения не проходят, открытые живы
	if err := e.UseRoute("r-me", xconf.BlockTag); err != nil {
		t.Fatal(err)
	}
	if err := tryRoundTrip(proxyPort, echo); err == nil {
		t.Fatal("маршрут без интернета пропустил новое соединение")
	}
	roundTrip(t, c3, r3, "old after block")
	if err := e.UseRoute("r-me", xconf.DirectTag); err != nil {
		t.Fatal(err)
	}
	if err := tryRoundTrip(proxyPort, echo); err != nil {
		t.Fatal("напрямую:", err)
	}

	// 4. Тот же маршрут удалили и вернули — балансировщик не создаётся второй раз
	if err := e.SetRoutes(routes); err != nil {
		t.Fatal(err)
	}
	if err := e.SetRoutes(routes2); err != nil {
		t.Fatal(err)
	}

	// 5. Обратно в обычный режим: всё через «proxy», открытые соединения живы
	if err := e.SetRoutes(nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		c net.Conn
		r *bufio.Reader
	}{{c1, r1}, {c2, r2}, {c3, r3}} {
		roundTrip(t, c.c, c.r, "after routes off")
	}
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
