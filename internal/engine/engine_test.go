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
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"context"

	"github.com/xtls/xray-core/common/geodata"
	"github.com/xtls/xray-core/core"
	"google.golang.org/protobuf/proto"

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
	// На Windows время меряется грубо, локальный запрос может уложиться в «0 с»;
	// служба всё равно считает ответивший сервер как 1 мс (measure)
	if d, err := e.Ping(context.Background(), "srv-2"); err != nil || d < 0 {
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

// Обход российских сайтов включается и выключается на ходу: открытое соединение живёт,
// новые к «российскому» адресу идут напрямую, мимо сервера.
func TestBypassRuOnTheFly(t *testing.T) {
	dir := t.TempDir()
	writeGeo(t, dir, "127.0.0.0/8")
	t.Setenv("XRAY_LOCATION_ASSET", dir)

	echo := startEcho(t)
	portA, proxyPort := freePort(t), freePort(t)
	srv := startSSServers(t, portA)
	defer srv.Close()
	a, _ := links.Parse(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#A", portA))
	e, err := Start(xconf.Options{ProxyPort: proxyPort, Split: xconf.SplitAll}, []links.Profile{a})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()

	viaServer := func(msg string) bool {
		up, down := e.Traffic("srv-1")
		c := socksDial(t, proxyPort, echo)
		defer c.Close()
		roundTrip(t, c, bufio.NewReader(c), msg)
		u2, d2 := e.Traffic("srv-1")
		return u2+d2 > up+down
	}
	if !viaServer("before") {
		t.Fatal("без обхода соединение должно идти через сервер")
	}
	old := socksDial(t, proxyPort, echo)
	defer old.Close()
	oldRd := bufio.NewReader(old)
	roundTrip(t, old, oldRd, "old")

	if err := e.SetBypassRu(true); err != nil {
		t.Fatal(err)
	}
	roundTrip(t, old, oldRd, "old after bypass on")
	if viaServer("bypass") {
		t.Fatal("с обходом соединение к российскому IP должно идти напрямую")
	}
	if n := len(e.Rules()); n != 1+4+4 { // lan + локальный прокси (4) + TUN (4)
		t.Fatalf("rules: %v", e.Rules())
	}
	// Базы обновились: адрес больше не российский
	writeGeo(t, dir, "10.99.0.0/16")
	if err := e.ReloadGeo(); err != nil {
		t.Fatal(err)
	}
	if !viaServer("after reload") {
		t.Fatal("после перечитывания баз адрес уже не российский")
	}
	writeGeo(t, dir, "127.0.0.0/8")
	e.ReloadGeo()
	if err := e.SetBypassRu(false); err != nil {
		t.Fatal(err)
	}
	if !viaServer("bypass off") {
		t.Fatal("без обхода снова через сервер")
	}
	roundTrip(t, old, oldRd, "old at end")
	for _, tag := range e.Rules() {
		if strings.HasPrefix(tag, "route0-") || strings.HasPrefix(tag, "route1-") {
			t.Fatalf("старые правила не сняты: %v", e.Rules())
		}
	}
}

// Настоящие базы из релиза rules собираются с нашими категориями.
// XRAY_TEST_GEO — папка со скачанными ru-geoip.dat и ru-geosite.dat.
func TestRealGeoFiles(t *testing.T) {
	dir := os.Getenv("XRAY_TEST_GEO")
	if dir == "" {
		t.Skip("XRAY_TEST_GEO не задан")
	}
	t.Setenv("XRAY_LOCATION_ASSET", dir)
	e, err := Start(xconf.Options{ProxyPort: freePort(t), Split: xconf.SplitAll, BypassRu: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
}

func writeGeo(t *testing.T, dir, cidr string) {
	t.Helper()
	_, n, _ := net.ParseCIDR(cidr)
	ones, _ := n.Mask.Size()
	ip, _ := proto.Marshal(&geodata.GeoIPList{Entry: []*geodata.GeoIP{{Code: "RU",
		Cidr: []*geodata.CIDR{{Ip: n.IP.To4(), Prefix: uint32(ones)}}}}})
	var sites []*geodata.GeoSite
	for _, c := range []string{"RU-BLOCKED", "CATEGORY-RU", "TLD-RU", "RU-AVAILABLE-ONLY-INSIDE"} {
		sites = append(sites, &geodata.GeoSite{Code: c, Domain: []*geodata.Domain{{Type: geodata.Domain_Domain, Value: strings.ToLower(c) + ".example"}}})
	}
	site, _ := proto.Marshal(&geodata.GeoSiteList{Entry: sites})
	if err := os.WriteFile(filepath.Join(dir, xconf.GeoIPFile), ip, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, xconf.GeoSiteFile), site, 0o644); err != nil {
		t.Fatal(err)
	}
}

// Фоновая проверка может попасть на отключение: пинг остановленного ядра — ошибка, не падение.
func TestPingAfterClose(t *testing.T) {
	a, _ := links.Parse("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:1#A")
	e, err := Start(xconf.Options{ProxyPort: freePort(t), Split: xconf.SplitAll}, []links.Profile{a})
	if err != nil {
		t.Fatal(err)
	}
	e.Close()
	if _, err := e.Ping(context.Background(), "srv-1"); err == nil {
		t.Fatal("ping after close succeeded")
	}
}

// Обработчик последнего профиля отклоняется после успешной сборки конфигурации.
// Не должно остаться частично добавленных серверов и переименований.
func TestSyncServersRollback(t *testing.T) {
	const ss = "ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:"
	old := links.ParseMany(ss + "1#Old")
	next := links.ParseMany(ss + "1#Renamed\n" + ss + "2#New\nss://2022-blake3-aes-128-gcm:invalid@127.0.0.1:443#Broken")
	e, err := Start(xconf.Options{ProxyPort: freePort(t)}, old)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	tag := e.Current()
	if d, err := e.SyncServers(next); err == nil || d != (Diff{}) {
		t.Fatalf("некорректный список принят: %+v %v", d, err)
	}
	if p, ok := e.Profile(tag); !ok || p.Name != "Old" || e.Current() != tag || len(e.Tags()) != 1 || e.ohm.GetHandler("srv-2") != nil {
		t.Fatal("после ошибки изменились серверы или цель")
	}
	if d, err := e.SyncServers(next[:2]); err != nil || d.Kept != 1 || d.Added != 1 {
		t.Fatalf("повтор с рабочим списком: %+v %v", d, err)
	}
}
