package xconf

import (
	"bytes"
	"encoding/json"
	"net/netip"
	"slices"
	"testing"

	"github.com/xtls/xray-core/core"
	_ "github.com/xtls/xray-core/main/distro/all"

	"github.com/mkred/xray-client-windows/internal/links"
)

// Конфиг со всеми видами ссылок должен приниматься ядром.
func TestFullConfigBuilds(t *testing.T) {
	src := []string{
		"vless://11111111-2222-3333-4444-555555555555@nl.example.com:443?type=tcp&security=reality&pbk=Z6Hkc0SUw5xKe8ZuT-Ndv1vLMHOGNxV8jmKSqiZBAgk&sid=ab12&sni=www.microsoft.com&fp=chrome&flow=xtls-rprx-vision#reality",
		"vless://11111111-2222-3333-4444-555555555555@de.example.com:443?type=xhttp&security=tls&sni=de.example.com&path=%2Fx&mode=auto#xhttp",
		"hy2://abc@example.org?obfs=salamander&obfs-password=password#HY2",
		"trojan://pass@us.example.com:443?type=grpc&serviceName=svc#grpc",
		"trojan://pass@us.example.com:443?type=ws&path=%2Fws&host=cdn.example.com#ws",
		"ss://YWVzLTEyOC1nY206cGFzcw@1.2.3.4:8388#ss",
	}
	servers := map[string]links.Profile{}
	for i, s := range src {
		p, err := links.Parse(s)
		if err != nil {
			t.Fatal(s, err)
		}
		servers[ServerTag(i+1)] = p
	}
	for _, mode := range []SplitMode{SplitAll, SplitOnly, SplitExcept} {
		o := Options{Tun: true, ProxyPort: 10808, Split: mode, Apps: []string{"putty.exe", "chrome.exe"}, BlockQuic: true}
		raw, _ := json.Marshal(Full(o, servers))
		if _, err := core.LoadConfig("json", bytes.NewReader(raw)); err != nil {
			t.Fatalf("%s: %v\n%s", mode, err, raw)
		}
	}
}

func TestRouteRules(t *testing.T) {
	vpnRules := func(o Options) (vpn, direct int) {
		for _, r := range RouteRules(o) {
			if r["balancerTag"] == BalancerTag {
				vpn++
			} else if r["outboundTag"] == DirectTag {
				direct++
			}
		}
		return
	}
	// Только выбранные, но список пуст: через VPN идёт только локальный прокси
	if v, d := vpnRules(Options{Split: SplitOnly}); v != 1 || d != 0 {
		t.Fatal(v, d)
	}
	if v, d := vpnRules(Options{Split: SplitExcept, Apps: []string{" "}}); v != 2 || d != 0 {
		t.Fatal(v, d)
	}
	r := RouteRules(Options{Split: SplitExcept, Apps: []string{"putty.exe"}})
	if len(r) != 3 || r[1]["outboundTag"] != DirectTag || r[1]["process"] == nil {
		t.Fatal(r)
	}
	// Обход: перед каждым правилом «в VPN» три правила с тем же условием
	r = RouteRules(Options{Split: SplitOnly, Apps: []string{"chrome.exe"}, BypassRu: true})
	if len(r) != 8 {
		t.Fatal(len(r), r)
	}
	for _, i := range []int{4, 5, 6, 7} {
		if p, _ := r[i]["process"].([]string); len(p) != 1 || p[0] != "chrome.exe" {
			t.Fatalf("rule %d lost process condition: %v", i, r[i])
		}
	}
	if r[4]["balancerTag"] != BalancerTag || r[5]["outboundTag"] != DirectTag || r[6]["ip"] == nil || r[7]["domain"] != nil {
		t.Fatal(r[4:])
	}
	_, tags := TaggedRouteRules(Options{}, 3)
	if len(tags) != 2 || tags[0] != "route3-0" {
		t.Fatal(tags)
	}
}

// Молчащее соединение ядро закрывает через 5 минут, как в Android, и на TUN, и на
// локальном прокси: соединение через умерший сервер не висит часами.
func TestIdleTimeout(t *testing.T) {
	levels := Full(Options{ProxyPort: 10808}, nil)["policy"].(M)["levels"].(M)
	for _, l := range []string{"8", "9"} {
		if got := levels[l].(M)["connIdle"].(int); got != 300 {
			t.Fatalf("уровень %s: connIdle = %d с, нужно 300", l, got)
		}
	}
}

// TunRoutes и LanNets вместе покрывают весь IPv4 без пересечений.
func TestTunRoutesCoverIPv4(t *testing.T) {
	var total uint64
	all := append(TunRoutes(), LanNets...)
	for i, a := range all {
		pa := netip.MustParsePrefix(a)
		total += 1 << (32 - pa.Bits())
		for _, b := range all[i+1:] {
			if pa.Overlaps(netip.MustParsePrefix(b)) {
				t.Fatalf("%s пересекается с %s", a, b)
			}
		}
	}
	if total != 1<<32 {
		t.Fatalf("покрыто %d адресов из %d", total, uint64(1)<<32)
	}
	for _, ip := range []string{"8.8.8.8", "172.32.0.1", "192.169.0.1", "1.1.1.1"} {
		in := false
		for _, r := range TunRoutes() {
			in = in || netip.MustParsePrefix(r).Contains(netip.MustParseAddr(ip))
		}
		if !in {
			t.Errorf("%s не идёт в TUN", ip)
		}
	}
}

// Режим «Маршруты»: правило на каждый маршрут с программами, остальные — по выбору.
func TestRoutesRules(t *testing.T) {
	rs := &Routes{List: []Route{{Tag: RouteTag("a"), Apps: []string{"Telegram.exe", `c:\Games\`}}, {Tag: RouteTag("b")}}, Proxy: RouteTag("a")}
	r := RouteRules(Options{Split: SplitOnly, Apps: []string{"putty.exe"}, Routes: rs})
	if len(r) != 2 || r[0]["balancerTag"] != "r-a" || r[1]["balancerTag"] != "r-a" || r[1]["process"] != nil {
		t.Fatal(r)
	}
	want := []string{"Telegram.exe", "C:/Games/"}
	if p := r[0]["process"].([]string); !slices.Equal(p, want) {
		t.Fatal(p)
	}
	if in := r[0]["inboundTag"].([]string); len(in) != 2 {
		t.Fatal("программа маршрута и через прокси идёт своим маршрутом", in)
	}
	// Остальные программы TUN — маршрутом b, с обходом российских сайтов
	rs.Rest = RouteTag("b")
	r = RouteRules(Options{Routes: rs, BypassRu: true})
	if len(r) != 12 || r[11]["balancerTag"] != "r-b" || r[11]["network"] != "tcp,udp" || r[9]["outboundTag"] != DirectTag {
		t.Fatal(len(r), r)
	}
	got := ProcessNames([]string{"discord", "Discord.EXE", "ChatGPT.exe", "chatgpt", "UPDATE.EXE", "C:/Games/", "c:/games/"})
	if !slices.Equal(got, []string{"discord.exe", "ChatGPT.exe", "UPDATE.EXE", "C:/Games/"}) {
		t.Fatal(got)
	}
	// Ядро принимает конфиг с маршрутами
	raw, _ := json.Marshal(Full(Options{Tun: true, ProxyPort: 10808, Routes: rs, BypassRu: false}, nil))
	if _, err := core.LoadConfig("json", bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
}
