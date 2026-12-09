package engine

import (
	"bufio"
	"fmt"
	"net"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/mkred/xray-client-windows/internal/links"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Блокировка QUIC и порт прокси меняются на ходу: ядро не перезапускается, открытое
// соединение (PuTTY через прокси) живёт.
func TestQuicAndProxyPortOnTheFly(t *testing.T) {
	echo := startEcho(t)
	portA, portB, port1, port2 := freePort(t), freePort(t), freePort(t), freePort(t)
	srv := startSSServers(t, portA, portB)
	defer srv.Close()
	p, err := links.Parse(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#A", portA))
	if err != nil {
		t.Fatal(err)
	}
	e, err := Start(xconf.Options{ProxyPort: port1, Split: xconf.SplitAll}, []links.Profile{p})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	conn := socksDial(t, port1, echo)
	defer conn.Close()
	rd := bufio.NewReader(conn)
	roundTrip(t, conn, rd, "before")

	// QUIC: правило встаёт раньше правил «в VPN»
	if err := e.SetBlockQuic(true); err != nil {
		t.Fatal(err)
	}
	rules := e.Rules()
	q := slices.Index(rules, xconf.QuicTag)
	if q < 0 || q > slices.IndexFunc(rules, func(r string) bool { return len(r) > 5 && r[:5] == "route" }) {
		t.Fatalf("quic not before route rules: %v", rules)
	}
	// Другие изменения правил блокировку не теряют
	if err := e.SetSplit(xconf.SplitExcept, []string{"putty.exe"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(e.Rules(), xconf.QuicTag) {
		t.Fatalf("quic lost: %v", e.Rules())
	}
	roundTrip(t, conn, rd, "after quic on")
	if err := e.SetBlockQuic(false); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(e.Rules(), xconf.QuicTag) {
		t.Fatalf("quic left: %v", e.Rules())
	}
	if err := e.SetBlockQuic(true); err != nil { // тот же тег можно добавить снова
		t.Fatal(err)
	}
	roundTrip(t, conn, rd, "after quic off/on")

	// Порт прокси: старое соединение живёт, новый порт принимает, старый закрыт
	if err := e.SetLocal(port2, "", ""); err != nil {
		t.Fatal(err)
	}
	roundTrip(t, conn, rd, "after port change")
	c2 := socksDial(t, port2, echo)
	roundTrip(t, c2, bufio.NewReader(c2), "new port")
	c2.Close()
	if c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port1), time.Second); err == nil {
		c.Close()
		t.Fatal("old port still listens")
	}

	// Занятый порт: ошибка, прокси остаётся на прежнем
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	if err := e.SetLocal(busy.Addr().(*net.TCPAddr).Port, "", ""); err == nil {
		t.Fatal("busy port accepted")
	}
	c3 := socksDial(t, port2, echo)
	roundTrip(t, c3, bufio.NewReader(c3), "back on old port")
	c3.Close()
	roundTrip(t, conn, rd, "end")

	// Выключение прокси
	if err := e.SetLocal(0, "", ""); err != nil {
		t.Fatal(err)
	}
	if c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port2), time.Second); err == nil {
		c.Close()
		t.Fatal("proxy still listens")
	}
}
