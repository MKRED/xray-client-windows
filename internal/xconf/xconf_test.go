package xconf

import (
	"bytes"
	"encoding/json"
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

func TestAppRules(t *testing.T) {
	if r := AppRules(SplitOnly, nil); r != nil {
		t.Fatal("only без программ не должен пускать ничего через VPN")
	}
	if r := AppRules(SplitExcept, []string{" "}); len(r) != 1 {
		t.Fatal(r)
	}
	r := AppRules(SplitExcept, []string{"putty.exe"})
	if len(r) != 2 || r[0].(M)["outboundTag"] != DirectTag {
		t.Fatal(r)
	}
}
