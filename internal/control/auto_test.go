package control

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xtls/xray-core/common/geodata"
	"github.com/xtls/xray-core/core"
	"google.golang.org/protobuf/proto"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/engine"
	"github.com/mkred/xray-client-windows/internal/geo"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Интервалы проверок и адрес пинга — общие для всех тестов пакета: фоновые проверки
// одного теста могут доработать во время следующего.
func TestMain(m *testing.M) {
	fullCheck, checkEvery = 300*time.Millisecond, func(int) time.Duration { return 100 * time.Millisecond }
	probeEvery, autoTick = 300*time.Millisecond, 100*time.Millisecond
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	engine.PingURL = hs.URL
	code := m.Run()
	hs.Close()
	os.Exit(code)
}

func TestBetterInGroup(t *testing.T) {
	d := map[string]int{"a": 200, "b": 120, "c": 100, "x": -1}
	cases := []struct {
		cur, best, want string
	}{
		{"a", "c", "быстрее на 100 мс"}, // 100 < 140 и разница 100 > 50
		{"a", "b", "быстрее на 80 мс"},  // 120 < 140 и разница 80 > 50
		{"b", "c", ""}, // 100 не меньше 84
		{"x", "c", "не отвечал"},
		{"c", "c", ""},
		{"a", "", ""},
	}
	for _, k := range cases {
		got := betterInGroup(k.cur, k.best, d, nil)
		r := ""
		if got != nil {
			r = got.reason
		}
		if r != k.want {
			t.Errorf("%s→%s: %q, want %q", k.cur, k.best, r, k.want)
		}
	}
	// Разница меньше 50 мс — не дёргаемся, даже если в разы быстрее
	if betterInGroup("a", "b", map[string]int{"a": 60, "b": 15}, nil) != nil {
		t.Error("gain < 50 ms")
	}
	if c := fastest("a", []string{"a", "b", "c"}, map[string]int{"a": 90, "b": 80, "c": -1}, true, nil); c == nil || c.tag != "b" {
		t.Errorf("first connect picks fastest: %+v", c)
	}
	if c := fastest("a", []string{"a", "b"}, map[string]int{"a": -1, "b": -1}, false, nil); c != nil {
		t.Errorf("all down: stay, got %+v", c)
	}
}

// Ждём именно завершения потока. Тайм-аут означал бы зависшее соединение.
func requireClosed(t *testing.T, c net.Conn) {
	t.Helper()
	if err := c.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	n, err := c.Read(make([]byte, 1))
	if timeout, ok := err.(net.Error); err == nil || n != 0 || ok && timeout.Timeout() {
		t.Fatalf("ожидалось закрытие соединения, n=%d, err=%v", n, err)
	}
}

func openEcho(t *testing.T, port int, echo string) net.Conn {
	t.Helper()
	conn := socks(t, port, echo)
	t.Cleanup(func() { conn.Close() })
	echoLine(t, conn, bufio.NewReader(conn), "connected")
	return conn
}

// Задержку задаёт прокладка перед каждым сервером Shadowsocks.
func TestAutoSwitchClosesOldConnection(t *testing.T) {
	echo := echoServer(t)
	portA, portB := freePort(t), freePort(t)
	srv := ssServers(t, portA, portB)
	defer srv.Close()
	slowA, slowB := new(atomic.Int64), new(atomic.Int64)
	slowB.Store(300)
	proxyA, proxyB := delayProxy(t, portA, slowA), delayProxy(t, portB, slowB)

	dir := t.TempDir()
	s := Defaults()
	s.Tun, s.ProxyPort = false, freePort(t)
	if err := saveSettings(dir+"/settings.json", s); err != nil {
		t.Fatal(err)
	}
	c := New(dir, "test", false)
	defer c.Close()
	if _, err := c.AddLinks(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#A\nss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#B", proxyA, proxyB)); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, sv := range c.Status().Servers {
		ids[sv.Name] = sv.ID
	}
	if c.Status().Settings.Mode != api.ModeFastest {
		t.Fatal("по умолчанию — «Быстрый»")
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "подключение на A", func() bool { st := c.Status(); return st.Current == ids["A"] && !st.Checking })

	// «PuTTY»: долгое соединение через A
	putty := socks(t, s.ProxyPort, echo)
	defer putty.Close()
	rd := bufio.NewReader(putty)
	echoLine(t, putty, rd, "before")

	// A стал медленным, B — быстрым: при полной проверке служба уходит на B
	slowA.Store(400)
	slowB.Store(0)
	waitFor(t, "переключение на B", func() bool { return c.Status().Current == ids["B"] })
	st := c.Status()
	if st.Switch == nil || st.Switch.From != "A" || st.Switch.To != "B" || !strings.HasPrefix(st.Switch.Reason, "быстрее на") {
		t.Fatalf("switch: %+v", st.Switch)
	}
	requireClosed(t, putty)
	onB := openEcho(t, s.ProxyPort, echo)

	// B упал: проверка текущего замечает и сразу проверяет все — обратно на A
	slowB.Store(-1) // прокладка B закрывает соединения
	waitFor(t, "уход с упавшего B", func() bool { return c.Status().Current == ids["A"] })
	if r := c.Status().Switch.Reason; r != "не отвечал" {
		t.Fatalf("reason %q", r)
	}
	requireClosed(t, onB)
	onA := openEcho(t, s.ProxyPort, echo)

	// Ручной выбор переводит в «Вручную», и служба больше не переключает сама
	slowB.Store(0)
	if err := c.Use(ids["B"]); err != nil {
		t.Fatal(err)
	}
	if c.Status().Settings.Mode != api.ModeManual {
		t.Fatal("ручной выбор → режим «Вручную»")
	}
	requireClosed(t, onA)
	slowB.Store(400)
	time.Sleep(time.Second)
	if c.Status().Current != ids["B"] {
		t.Fatal("в ручном режиме служба не должна переключать")
	}
	// Обратно в «Быстрый» — сразу выбор: A заметно быстрее
	slowA.Store(0)
	if err := c.SetMode(api.ModeFastest); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "«Быстрый» снова на A", func() bool { return c.Status().Current == ids["A"] })
	openEcho(t, s.ProxyPort, echo)

	// Через ipc
	raw, _ := json.Marshal(map[string]string{"mode": "manual"})
	if _, err := c.Handle(context.Background(), "setMode", raw); err != nil || c.Status().Settings.Mode != "manual" {
		t.Fatal(err)
	}
	if _, err := c.Handle(context.Background(), "setMode", []byte(`{"mode":"x"}`)); err == nil {
		t.Fatal("unknown mode accepted")
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("не дождались: %s", what)
}

// delayProxy — TCP-прокладка к 127.0.0.1:port: задерживает каждое новое соединение на
// *ms миллисекунд, при -1 сразу закрывает. Уже открытые соединения не трогает.
func delayProxy(t *testing.T, port int, ms *atomic.Int64) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				d := ms.Load()
				if d < 0 {
					in.Close()
					return
				}
				time.Sleep(time.Duration(d) * time.Millisecond)
				out, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
				if err != nil {
					in.Close()
					return
				}
				// Задержка и на каждую порцию запроса, как у настоящей сети: пинг меряет
				// запрос по уже открытому соединению
				go func() {
					buf := make([]byte, 32<<10)
					for {
						n, err := in.Read(buf)
						if n > 0 {
							if d := ms.Load(); d > 0 {
								time.Sleep(time.Duration(d) * time.Millisecond)
							}
							if _, werr := out.Write(buf[:n]); werr != nil {
								break
							}
						}
						if err != nil {
							break
						}
					}
					out.Close()
				}()
				io.Copy(in, out)
				in.Close()
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

func echoServer(t *testing.T) string {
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

func ssServers(t *testing.T, ports ...int) *core.Instance {
	var in []any
	for _, p := range ports {
		in = append(in, xconf.M{"listen": "127.0.0.1", "port": p, "protocol": "shadowsocks",
			"settings": xconf.M{"method": "aes-128-gcm", "password": "pass", "network": "tcp,udp"}})
	}
	raw, _ := json.Marshal(xconf.M{"log": xconf.M{"loglevel": "none"}, "inbounds": in,
		"outbounds": []any{xconf.M{"protocol": "freedom",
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

func socks(t *testing.T, proxyPort int, target string) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(proxyPort), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	host, portStr, _ := net.SplitHostPort(target)
	port, _ := strconv.Atoi(portStr)
	c.Write([]byte{5, 1, 0})
	resp := make([]byte, 2)
	if _, err := io.ReadFull(c, resp); err != nil || resp[1] != 0 {
		t.Fatalf("socks hello: %v %v", resp, err)
	}
	msg := append([]byte{5, 1, 0, 1}, net.ParseIP(host).To4()...)
	msg = binary.BigEndian.AppendUint16(msg, uint16(port))
	c.Write(msg)
	head := make([]byte, 10)
	if _, err := io.ReadFull(c, head); err != nil || head[1] != 0 {
		t.Fatalf("socks connect: %v %v", head, err)
	}
	c.SetDeadline(time.Time{})
	return c
}

func echoLine(t *testing.T, c net.Conn, rd *bufio.Reader, msg string) {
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

func TestBypassRuDownloadsGeo(t *testing.T) {
	files := map[string][]byte{}
	ip, _ := proto.Marshal(&geodata.GeoIPList{Entry: []*geodata.GeoIP{{Code: "RU",
		Cidr: []*geodata.CIDR{{Ip: net.IPv4(10, 99, 0, 0).To4(), Prefix: 16}}}}})
	var sites []*geodata.GeoSite
	for _, c := range []string{"RU-BLOCKED", "CATEGORY-RU", "TLD-RU", "RU-AVAILABLE-ONLY-INSIDE"} {
		sites = append(sites, &geodata.GeoSite{Code: c, Domain: []*geodata.Domain{{Type: geodata.Domain_Domain,
			Value: strings.ToLower(c) + ".example." + strings.Repeat("x", 300)}}})
	}
	site, _ := proto.Marshal(&geodata.GeoSiteList{Entry: sites})
	files[xconf.GeoIPFile] = ip
	files[xconf.GeoSiteFile] = site
	var broken atomic.Bool
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok || broken.Load() {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	defer hs.Close()
	old := geo.BaseURL
	geo.BaseURL = hs.URL + "/"
	defer func() { geo.BaseURL = old }()

	dir := t.TempDir()
	s := Defaults()
	s.Tun, s.ProxyPort = false, freePort(t)
	saveSettings(dir+"/settings.json", s)
	c := New(dir, "test", false)
	defer c.Close()
	c.AddLinks("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:1#A")

	// Сервер баз недоступен — обход не включается, ошибка понятная
	broken.Store(true)
	if err := c.SetBypassRu(context.Background(), true); err == nil || c.Status().Settings.BypassRu {
		t.Fatal("без баз обход не должен включиться", err)
	}
	if c.Status().Geo.Error == "" {
		t.Fatal("ошибка баз не видна окну")
	}
	broken.Store(false)
	// Файл меньше 1000 байт считается битым, поэтому для теста — побольше адресов
	ip, _ = proto.Marshal(&geodata.GeoIPList{Entry: []*geodata.GeoIP{{Code: "RU", Cidr: bigCIDRs(200)}}})
	files[xconf.GeoIPFile] = ip
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.SetBypassRu(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if !st.Settings.BypassRu || st.Settings.GeoUpdatedAt.IsZero() || st.Geo.Error != "" || !geo.Have(dir) {
		t.Fatalf("%+v %+v", st.Settings, st.Geo)
	}
	// saveSettings из окна не сбрасывает обход и режим
	n := st.Settings
	n.BypassRu, n.Mode = false, ""
	if _, err := c.SaveSettings(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	if s := c.Status().Settings; !s.BypassRu || s.Mode != api.ModeFastest {
		t.Fatalf("%+v", s)
	}
	if err := c.SetBypassRu(context.Background(), false); err != nil || c.Status().Settings.BypassRu {
		t.Fatal(err)
	}
	// Перезапуск службы: обход включён, базы на месте — ядро стартует сразу с ним
	c.SetBypassRu(context.Background(), true)
	c.Disconnect()
	c2 := New(dir, "test", false)
	defer c2.Close()
	if err := c2.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func bigCIDRs(n int) []*geodata.CIDR {
	var out []*geodata.CIDR
	for i := range n {
		out = append(out, &geodata.CIDR{Ip: net.IPv4(10, byte(i), 0, 0).To4(), Prefix: 16})
	}
	return out
}
