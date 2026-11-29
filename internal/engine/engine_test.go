package engine

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"context"

	"github.com/xtls/xray-core/core"

	"github.com/mkred/xray-client-windows/internal/links"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Проверка главного требования без Windows: соединение, открытое через локальный прокси,
// переживает смену сервера, замену правил и удаление своего сервера из подписки.
// Вместо TUN — локальный прокси, вместо настоящих серверов — второе ядро с двумя
// входами Shadowsocks.
func TestSwitchKeepsOpenConnections(t *testing.T) {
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
	a, b := ss(portA, "A"), ss(portB, "B")

	e, err := Start(xconf.Options{ProxyPort: proxyPort, Split: xconf.SplitAll}, []links.Profile{a, b})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if e.Current() != "srv-1" {
		t.Fatalf("current %q", e.Current())
	}

	conn := socksDial(t, proxyPort, echo)
	defer conn.Close()
	rd := bufio.NewReader(conn)
	roundTrip(t, conn, rd, "before")

	// Пинг через конкретный сервер внутри работающего ядра
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer hs.Close()
	PingURL = hs.URL
	if d, err := e.Ping(context.Background(), "srv-2"); err != nil || d <= 0 {
		t.Fatalf("ping: %v %v", d, err)
	}

	// 1. Смена сервера
	if err := e.Use("srv-2"); err != nil {
		t.Fatal(err)
	}
	upA, downA := e.Traffic("srv-1")
	roundTrip(t, conn, rd, "after switch")
	// Старое соединение продолжает идти через A
	if up, down := e.Traffic("srv-1"); up+down <= upA+downA {
		t.Fatalf("old conn left srv-1: %d -> %d", upA+downA, up+down)
	}

	// 2. Замена правил раздельного туннелирования
	if err := e.SetSplit(xconf.SplitExcept, []string{"putty.exe"}); err != nil {
		t.Fatal(err)
	}
	roundTrip(t, conn, rd, "after split change")

	// 3. Подписка обновилась: сервер A исчез, появился C (тот же адрес, другое имя и порт B)
	d, err := e.SyncServers([]links.Profile{b})
	if err != nil {
		t.Fatal(err)
	}
	if d.Removed != 1 || d.Kept != 1 || d.Added != 0 {
		t.Fatalf("diff %+v", d)
	}
	roundTrip(t, conn, rd, "after A removed")

	// Новое соединение идёт через оставшийся сервер
	upB, downB := e.Traffic("srv-2")
	c2 := socksDial(t, proxyPort, echo)
	defer c2.Close()
	roundTrip(t, c2, bufio.NewReader(c2), "new conn")
	if up, down := e.Traffic("srv-2"); up+down <= upB+downB {
		t.Fatalf("new conn did not use srv-2: %d -> %d", upB+downB, up+down)
	}
	if e.Current() != "srv-2" {
		t.Fatalf("current %q", e.Current())
	}

	// 4. Текущий сервер исчез из подписки — переключаемся на добавленный, соединение живо
	d, err = e.SyncServers([]links.Profile{a})
	if err != nil || d.Added != 1 || d.Removed != 1 {
		t.Fatalf("%v %+v", err, d)
	}
	if e.Current() == "srv-2" || e.Current() == "" {
		t.Fatalf("current %q", e.Current())
	}
	roundTrip(t, c2, bufio.NewReader(c2), "after current removed")
}

func roundTrip(t *testing.T, c net.Conn, rd *bufio.Reader, msg string) {
	t.Helper()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(c, msg+"\n"); err != nil {
		t.Fatalf("%s: write: %v", msg, err)
	}
	got, err := rd.ReadString('\n')
	if err != nil || got != msg+"\n" {
		t.Fatalf("%s: got %q err %v", msg, got, err)
	}
}

func startEcho(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	return l.Addr().String()
}

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func startSSServers(t *testing.T, ports ...int) *core.Instance {
	var in []any
	for _, p := range ports {
		in = append(in, xconf.M{"listen": "127.0.0.1", "port": p, "protocol": "shadowsocks",
			"settings": xconf.M{"method": "aes-128-gcm", "password": "pass", "network": "tcp,udp"}})
	}
	raw, _ := json.Marshal(xconf.M{"log": xconf.M{"loglevel": "none"}, "inbounds": in,
		"outbounds": []any{xconf.M{"protocol": "freedom",
			// Серверное ядро по умолчанию не пускает в локальные адреса, а эхо-сервер на 127.0.0.1
			"settings": xconf.M{"finalRules": []any{xconf.M{"action": "allow", "ip": []string{"127.0.0.0/8"}}}}}}})
	cfg, err := core.LoadConfig("json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := core.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := inst.Start(); err != nil {
		t.Fatal(err)
	}
	return inst
}

// socksDial — минимальный SOCKS5 CONNECT без авторизации.
func socksDial(t *testing.T, proxyPort int, target string) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(proxyPort), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	host, portStr, _ := net.SplitHostPort(target)
	port, _ := strconv.Atoi(portStr)
	ip := net.ParseIP(host).To4()
	req := []byte{5, 1, 0}
	c.Write(req)
	resp := make([]byte, 2)
	if _, err := io.ReadFull(c, resp); err != nil || resp[1] != 0 {
		t.Fatalf("socks hello: %v %v", resp, err)
	}
	msg := append([]byte{5, 1, 0, 1}, ip...)
	msg = binary.BigEndian.AppendUint16(msg, uint16(port))
	c.Write(msg)
	head := make([]byte, 10)
	if _, err := io.ReadFull(c, head); err != nil || head[1] != 0 {
		t.Fatalf("socks connect: %v %v", head, err)
	}
	c.SetDeadline(time.Time{})
	return c
}
