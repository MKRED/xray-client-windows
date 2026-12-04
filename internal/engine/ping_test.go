package engine

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/mkred/xray-client-windows/internal/links"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Второй (замеряемый) запрос пинга идёт по уже открытому соединению, как на Android:
// иначе в пинг входят рукопожатия, и он в разы больше телефонного.
func TestPingReusesConnection(t *testing.T) {
	portA := freePort(t)
	srv := startSSServers(t, portA, freePort(t))
	defer srv.Close()
	var conns atomic.Int32
	hs := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	hs.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	hs.Start()
	defer hs.Close()
	old := PingURL
	PingURL = hs.URL
	defer func() { PingURL = old }()

	p, err := links.Parse(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#A", portA))
	if err != nil {
		t.Fatal(err)
	}
	e, err := Start(xconf.Options{ProxyPort: freePort(t), Split: xconf.SplitAll}, []links.Profile{p})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if _, err := e.Ping(context.Background(), "srv-1"); err != nil {
		t.Fatal(err)
	}
	if n := conns.Load(); n != 1 {
		t.Fatalf("ping opened %d connections, want 1", n)
	}
}
