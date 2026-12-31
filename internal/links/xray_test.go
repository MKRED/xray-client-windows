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
		if err != nil || restored != p || !strings.HasPrefix(p.Link, "vless://") || strings.Contains(p.Link, "ignored") {
			t.Errorf("ссылка не восстановлена: %v", err)
		}
	}
	tcp, x := ps[0], ps[1]
	if tcp.Name != "🇳🇱 Тест + #1" || tcp.Address != "2001:db8::1" || tcp.Port != 443 || tcp.Flow != "xtls-rprx-vision" ||
		tcp.Network != "tcp" || tcp.TCPMaxSeg != 1200 || tcp.SNI != "www.example.org" || tcp.PublicKey == "" || tcp.ShortID != "ab12" || tcp.SpiderX != "/a?x=1&y=#+" {
		t.Fatal("параметры Reality")
	}
	if x.Name != "Proxy #2" || x.ALPN != "h2,http/1.1" || x.Network != "xhttp" || x.Host != "front.example" || x.Path != "/api/test ?a=1+2&b=%2F#3" || x.Mode != "packet-up" {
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
	if len(ps) != 4 || ps[0].ServiceName != "a+b" || ps[0].Mode != "multi" || ps[3].Protocol != Trojan || ps[3].Host != "cdn.test" {
		t.Fatal("ошибка разбора узлов и пользователей")
	}
	for i, secret := range []string{"one", "two", "three", "a:@+# &"} {
		if p, err := Parse(ps[i].Link); err != nil || p != ps[i] || p.Secret != secret {
			t.Errorf("узел %d не восстановлен", i)
		}
	}
	if ps[0].Name != "a.test:443" || ps[1].Name != "a.test:443 · 2" {
		t.Error("не различаются имена разных серверов")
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
