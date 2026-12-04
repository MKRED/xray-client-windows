package control

import (
	"bufio"
	"context"
	"fmt"
	"testing"

	"github.com/mkred/xray-client-windows/internal/update"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Порт прокси, блокировка QUIC и подробный лог сохраняются без перезапуска ядра:
// «PuTTY» через прокси не рвётся.
func TestSettingsWithoutRestart(t *testing.T) {
	echo := echoServer(t)
	portA := freePort(t)
	srv := ssServers(t, portA)
	defer srv.Close()

	dir := t.TempDir()
	s := Defaults()
	s.Tun, s.ProxyPort = false, freePort(t)
	if err := saveSettings(dir+"/settings.json", s); err != nil {
		t.Fatal(err)
	}
	c := New(dir, "test", false)
	defer c.Close()
	if _, err := c.AddLinks(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#A", portA)); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	putty := socks(t, s.ProxyPort, echo)
	defer putty.Close()
	rd := bufio.NewReader(putty)
	echoLine(t, putty, rd, "before")
	c.mu.Lock()
	e := c.e
	c.mu.Unlock()

	n := c.Status().Settings
	n.ProxyPort, n.BlockQuic, n.Verbose = freePort(t), !n.BlockQuic, !n.Verbose
	restarted, err := c.SaveSettings(context.Background(), n)
	if err != nil || restarted {
		t.Fatalf("restarted=%v err=%v", restarted, err)
	}
	c.mu.Lock()
	same := c.e == e
	c.mu.Unlock()
	if !same {
		t.Fatal("ядро пересоздано")
	}
	echoLine(t, putty, rd, "after save")
	p2 := socks(t, n.ProxyPort, echo)
	echoLine(t, p2, bufio.NewReader(p2), "new port")
	p2.Close()
	for _, r := range e.Rules() {
		if r == xconf.QuicTag && !n.BlockQuic {
			t.Fatal("quic rule left")
		}
	}
}

// Обновления при включённом VPN: по умолчанию исходящим direct (мимо VPN), с
// переключателем — через текущий сервер. Ядро при смене не перезапускается.
func TestUpdateDialRoute(t *testing.T) {
	echo := echoServer(t)
	portA := freePort(t)
	srv := ssServers(t, portA)
	defer srv.Close()

	dir := t.TempDir()
	s := Defaults()
	s.Tun, s.ProxyPort = false, freePort(t)
	if err := saveSettings(dir+"/settings.json", s); err != nil {
		t.Fatal(err)
	}
	c := New(dir, "test", false)
	defer c.Close()
	if _, err := c.AddLinks(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#A", portA)); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	try := func(want string) {
		t.Helper()
		c.mu.Lock()
		tag := c.updateTagLocked(c.e)
		c.mu.Unlock()
		if (want == xconf.DirectTag) != (tag == xconf.DirectTag) {
			t.Fatalf("tag %q, want %q", tag, want)
		}
		cn, err := update.Dial(context.Background(), "tcp", echo)
		if err != nil {
			t.Fatal(err)
		}
		defer cn.Close()
		echoLine(t, cn, bufio.NewReader(cn), "upd "+want)
	}
	try(xconf.DirectTag)
	n := c.Status().Settings
	n.UpdateViaVPN = true
	if restarted, err := c.SaveSettings(context.Background(), n); err != nil || restarted {
		t.Fatalf("restarted=%v err=%v", restarted, err)
	}
	try("server")
}
