package links

import (
	"encoding/base64"
	"testing"
)

func TestVlessReality(t *testing.T) {
	p, err := Parse("vless://11111111-2222-3333-4444-555555555555@nl.example.com:443?type=tcp&security=reality&pbk=PUBKEY&sid=ab12&sni=www.microsoft.com&fp=chrome&flow=xtls-rprx-vision#Нидерланды Amsterdam 2")
	if err != nil {
		t.Fatal(err)
	}
	want := Profile{Name: "Нидерланды Amsterdam 2", Protocol: VLESS, Address: "nl.example.com", Port: 443,
		Secret: "11111111-2222-3333-4444-555555555555", Method: "none", Flow: "xtls-rprx-vision", Network: "tcp",
		Security: "reality", SNI: "www.microsoft.com", Fingerprint: "chrome", PublicKey: "PUBKEY", ShortID: "ab12"}
	want.Link = p.Link
	if p != want {
		t.Fatalf("got  %+v\nwant %+v", p, want)
	}
}

func TestTrojanDefaultsToTLS(t *testing.T) {
	p, err := Parse("trojan://pa%40ss@[2001:db8::1]:8443?type=ws&path=%2Fws&host=cdn.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if p.Security != "tls" || p.Secret != "pa@ss" || p.Address != "2001:db8::1" || p.Port != 8443 || p.Path != "/ws" {
		t.Fatalf("%+v", p)
	}
	if p.Name != "2001:db8::1:8443" {
		t.Fatalf("name %q", p.Name)
	}
}

func TestVmess(t *testing.T) {
	js := `{"v":"2","ps":"США","add":"us.example.com","port":"443","id":"uuid-1","net":"grpc","path":"svc","tls":"tls","sni":"us.example.com"}`
	p, err := Parse("vmess://" + base64.StdEncoding.EncodeToString([]byte(js)))
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "США" || p.Port != 443 || p.Network != "grpc" || p.ServiceName != "svc" || p.Security != "tls" || p.Method != "auto" {
		t.Fatalf("%+v", p)
	}
}

func TestShadowsocksSIP002AndLegacy(t *testing.T) {
	cred := base64.RawURLEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:secret"))
	p, err := Parse("ss://" + cred + "@1.2.3.4:8388#SS%20one")
	if err != nil || p.Method != "chacha20-ietf-poly1305" || p.Secret != "secret" || p.Name != "SS one" {
		t.Fatalf("%v %+v", err, p)
	}
	legacy := base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:pw@5.6.7.8:443"))
	p, err = Parse("ss://" + legacy)
	if err != nil || p.Address != "5.6.7.8" || p.Port != 443 || p.Method != "aes-256-gcm" {
		t.Fatalf("%v %+v", err, p)
	}
}

func TestParseManyBase64(t *testing.T) {
	text := "vless://a@h1:443#one\n\ntrojan://b@h2:443#two\ngarbage\n"
	got := ParseMany(base64.StdEncoding.EncodeToString([]byte(text)))
	if len(got) != 2 || got[0].Name != "one" || got[1].Name != "two" {
		t.Fatalf("%+v", got)
	}
}

func TestKeyIgnoresName(t *testing.T) {
	a, _ := Parse("vless://a@h1:443#one")
	b, _ := Parse("vless://a@h1:443#renamed")
	c, _ := Parse("vless://a@h1:444#one")
	if a.Key() != b.Key() || a.Key() == c.Key() {
		t.Fatal("key")
	}
}

func TestHysteriaSubscription(t *testing.T) {
	body := "hy2://user:p%40ss%2B@[::1]:8443/?sni=host.test&obfs=salamander&obfs-password=a%26b#Test%202\nhysteria2://pass@example.org"
	ps := ParseMany(base64.StdEncoding.EncodeToString([]byte(body)))
	if len(ps) != 2 {
		t.Fatal(len(ps))
	}
	p := ps[0]
	if p.Protocol != Hysteria2 || p.Name != "Test 2" || p.Secret != "user:p@ss+" || p.Address != "::1" || p.Port != 8443 || p.SNI != "host.test" || p.SalamanderPassword != "a&b" || ps[1].Port != 443 {
		t.Fatal(ps)
	}
	for _, s := range []string{"hy2://", "hy2://host:65536", "hy2://host?obfs=salamander", "hy2://host?obfs=unknown", "hy2://host?pinSHA256=bad"} {
		if _, err := Parse(s); err == nil {
			t.Error(s)
		}
	}
}
