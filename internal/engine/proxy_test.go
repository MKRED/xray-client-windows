package engine

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/mkred/xray-client-windows/internal/links"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

func startProxy(t *testing.T) int {
	t.Helper()
	portA, port := freePort(t), freePort(t)
	srv := startSSServers(t, portA)
	t.Cleanup(func() { srv.Close() })
	p, err := links.Parse(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#A", portA))
	if err != nil {
		t.Fatal(err)
	}
	e, err := Start(xconf.Options{ProxyPort: port, Split: xconf.SplitAll}, []links.Profile{p})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	return port
}

// Соединение через локальный прокси с протоколом не TLS/HTTP (Telegram, SSH) не ждёт
// распознавания протокола: раньше каждое такое соединение стояло 200 мс.
func TestLocalProxyNoSniffDelay(t *testing.T) {
	echo := startEcho(t)
	port := startProxy(t)
	for i := range 3 {
		t0 := time.Now()
		c := socksDial(t, port, echo)
		roundTrip(t, c, bufio.NewReader(c), "x")
		c.Close()
		if d := time.Since(t0); d > 100*time.Millisecond {
			t.Fatalf("попытка %d: %v", i, d)
		}
	}
}

// HTTP keep-alive: ядро обещает клиенту «Keep-Alive: timeout=60», значит соединение,
// молчавшее несколько секунд, должно принять следующий запрос (раньше закрывалось через 4 с).
func TestLocalProxyHTTPKeepAlive(t *testing.T) {
	hs := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go hs.Serve(l)
	defer hs.Close()
	port := startProxy(t)
	c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rd := bufio.NewReader(c)
	get := func(step string) {
		t.Helper()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		fmt.Fprintf(c, "GET http://%s/ HTTP/1.1\r\nHost: %s\r\nProxy-Connection: keep-alive\r\n\r\n", l.Addr(), l.Addr())
		resp, err := http.ReadResponse(rd, nil)
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		body, _ := io.ReadAll(resp.Body)
		if string(body) != "ok" {
			t.Fatalf("%s: %q", step, body)
		}
	}
	get("первый запрос")
	time.Sleep(5 * time.Second)
	get("после 5 с тишины")
}
