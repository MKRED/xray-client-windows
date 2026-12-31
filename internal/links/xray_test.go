package links

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestXraySubscription(t *testing.T) {
	body, err := os.ReadFile("testdata/xray.json")
	if err != nil {
		t.Fatal(err)
	}
	ps := ParseMany("\uFEFF" + string(body))
	if len(ps) != 2 || !slices.Equal(ps, ParseMany(base64.RawURLEncoding.EncodeToString(body))) {
		t.Fatalf("ожидались два уникальных сервера, получено %d", len(ps))
	}
	for _, p := range ps {
		restored, err := Parse(p.Link)
		if err != nil || restored != p || !strings.HasPrefix(p.Link, "xray-json://") || strings.Contains(p.JSONProfile, "ignored") {
			t.Errorf("ссылка не восстановлена: %v", err)
		}
	}
	if ps[1].Name != "Повтор" || ps[0].ID() == ps[1].ID() || ps[0].ID() != ParseMany(strings.ReplaceAll(string(body), "Тест", "Обновлено"))[0].ID() {
		t.Fatal("имена и идентификаторы профилей")
	}
	var plan XrayPlan
	if json.Unmarshal([]byte(ps[0].JSONProfile), &plan) != nil || len(plan.Nodes) != 2 || len(plan.Balancers) != 1 {
		t.Fatal("потеряны узлы или балансировщик")
	}
	tcp := ps[0]
	x, err := plan.Nodes[1].Profile()
	if err != nil {
		t.Fatal(err)
	}
	if tcp.Name != "🇳🇱 Тест + #1" || tcp.Address != "2001:db8::1" || tcp.Port != 443 || tcp.Flow != "xtls-rprx-vision" ||
		tcp.Network != "tcp" || tcp.TCPMaxSeg != 1200 || tcp.SNI != "www.example.org" || tcp.PublicKey == "" || tcp.ShortID != "ab12" || tcp.SpiderX != "/a?x=1&y=#+" {
		t.Fatal("параметры Reality")
	}
	if plan.Nodes[1].Tag != "Proxy #2" || x.ALPN != "h2,http/1.1" || x.Network != "xhttp" || x.Host != "front.example" || x.Path != "/api/test ?a=1+2&b=%2F#3" || x.Mode != "packet-up" {
		t.Fatal("параметры XHTTP")
	}
	var extra xrayObject
	if json.Unmarshal([]byte(x.XHTTPExtra), &extra) != nil || extra["noSSEHeader"] != true || extra.child("headers").str("X-Test") != "a + b" || extra.child("xmux").str("maxConcurrency") != "2-4" || extra["downloadSettings"] != nil {
		t.Fatal("параметры XHTTP extra")
	}
}

func TestXraySingleObject(t *testing.T) {
	ps := ParseMany(`{"outbounds":[
   {"protocol":"vless","settings":{"vnext":[
     {"address":"a.test","port":443,"users":[{"id":"one"},{"id":"two"}]},
     {"address":"b.test","port":443,"users":[{"id":"three"}]}
   ]},"streamSettings":{"network":"grpc","grpcSettings":{"serviceName":"a+b","multiMode":true}}},
   {"protocol":"trojan","settings":{"servers":[{"address":"c.test","port":443,"password":"a:@+# &"}]},
    "streamSettings":{"network":"ws","security":"tls","wsSettings":{"headers":{"Host":"cdn.test"},"path":"/ws"}}}
 ]}`)
	var plan XrayPlan
	if len(ps) != 1 || ps[0].Name != "a.test:443" || json.Unmarshal([]byte(ps[0].JSONProfile), &plan) != nil || len(plan.Nodes) != 4 {
		t.Fatal("ожидался один профиль с четырьмя узлами")
	}
	for i, secret := range []string{"one", "two", "three", "a:@+# &"} {
		p, err := plan.Nodes[i].Profile()
		if err != nil || p.Secret != secret || (i == 0 && (p.ServiceName != "a+b" || p.Mode != "multi")) || (i == 3 && (p.Protocol != Trojan || p.Host != "cdn.test")) {
			t.Errorf("узел %d не восстановлен", i)
		}
	}
}

func TestXrayInvalid(t *testing.T) {
	invalid := `{"outbounds":[
   {"protocol":"blackhole"},null,{"protocol":"vless","settings":{"address":"a","port":443}},
   {"protocol":"vless","settings":{"address":"a","port":0,"id":"test"}},
   {"protocol":"vless","settings":{"address":"a","port":443,"id":"test"},"streamSettings":{"security":"reality"}},
   {"protocol":"vless","settings":{"address":"a","port":443,"id":"test"},"streamSettings":{"sockopt":{"dialerProxy":"chain"}}}
 ]}`
	for _, body := range []string{invalid, "[]", "[{", "{}", "[null]", `{"error":"https://example.org"}`} {
		if len(ParseMany(body)) != 0 {
			t.Error("неверная подписка принята")
		}
	}
}

func TestRejectNestedProfile(t *testing.T) {
	for _, uri := range []string{"xray-json://nested", "freedom://direct"} {
		doc := `{"nodes":[{"tag":"proxy","link":"` + uri + `"}]}`
		if _, err := Parse("xray-json://" + base64.RawURLEncoding.EncodeToString([]byte(doc))); err == nil {
			t.Fatal("принят недопустимый узел")
		}
	}
}
