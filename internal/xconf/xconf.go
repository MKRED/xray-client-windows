// Package xconf собирает JSON-конфиг Xray. Перенос XrayConfig.kt с изменениями для Windows:
// все серверы сразу в ядре, выбор через балансировщик "proxy", правила по процессам.
package xconf

import (
	"fmt"
	"strings"

	"github.com/mkred/xray-client-windows/internal/links"
)

type M = map[string]any

const (
	BalancerTag  = "proxy"
	ServerPrefix = "srv-"
	TunTag       = "tun"
	LocalTag     = "local"
	DirectTag    = "direct"
	BlockTag     = "block"
	MTU          = 1500
	userLevel    = 8
)

// TunName — имя сетевого адаптера Wintun. Идентификатор адаптера выводится из имени,
// поэтому новое имя не пересекается с адаптером xray0 прототипа 0.0.
const TunName = "XrayVPN"

// SplitMode — какие программы идут через VPN.
type SplitMode string

const (
	SplitAll    SplitMode = "all"    // все программы
	SplitOnly   SplitMode = "only"   // только выбранные
	SplitExcept SplitMode = "except" // все, кроме выбранных
)

type Options struct {
	Tun       bool
	ProxyPort int // 0 — без локального прокси
	Verbose   bool
	Split     SplitMode
	Apps      []string
	BlockQuic bool
}

// ServerTag — тег исходящего для сервера с номером id.
func ServerTag(id int) string { return fmt.Sprintf("%s%d", ServerPrefix, id) }

// Full — конфиг запуска. servers: тег → профиль.
func Full(o Options, servers map[string]links.Profile) M {
	logLevel := "warning"
	if o.Verbose {
		logLevel = "debug"
	}
	log := M{"loglevel": logLevel, "dnsLog": o.Verbose}
	if !o.Verbose {
		log["access"] = "none"
	}

	var inbounds []any
	if o.Tun {
		inbounds = append(inbounds, M{
			"tag":      TunTag,
			"protocol": "tun",
			"settings": M{
				"name":      TunName,
				"mtu":       MTU,
				"userLevel": userLevel,
				"gateway":   []string{"172.19.0.1/30"},
				// Весь IPv4 в TUN. Собственные соединения Xray привязываются к основному
				// интерфейсу (autoOutboundsInterface), поэтому петли нет.
				"autoSystemRoutingTable": []string{"0.0.0.0/0"},
				"autoOutboundsInterface": "auto",
			},
			"sniffing": sniffing(),
		})
	}
	if o.ProxyPort > 0 {
		inbounds = append(inbounds, M{
			"tag":      LocalTag,
			"listen":   "127.0.0.1",
			"port":     o.ProxyPort,
			"protocol": "mixed",
			"settings": M{"auth": "noauth", "udp": true, "userLevel": userLevel},
			"sniffing": sniffing(),
		})
	}

	// Первый исходящий — исходящий по умолчанию: всё, что не попало под правила, идёт напрямую.
	outbounds := []any{
		M{"tag": DirectTag, "protocol": "freedom"},
		M{"tag": BlockTag, "protocol": "blackhole"},
	}
	for _, tag := range sortedTags(servers) {
		outbounds = append(outbounds, Outbound(tag, servers[tag]))
	}

	rules := StaticRules(o)
	for _, r := range AppRules(o.Split, o.Apps) {
		rules = append(rules, r)
	}

	return M{
		"log":       log,
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"routing": M{
			"domainStrategy": "AsIs",
			"balancers":      []any{M{"tag": BalancerTag, "selector": []string{ServerPrefix}}},
			"rules":          rules,
		},
		"stats": M{},
		"policy": M{
			"levels": M{"8": M{"handshake": 4, "connIdle": 300, "uplinkOnly": 1, "downlinkOnly": 1}},
			"system": M{"statsOutboundUplink": true, "statsOutboundDownlink": true},
		},
	}
}

// StaticRules — правила, которые не меняются на ходу.
func StaticRules(o Options) []any {
	rules := []any{
		// Локальный прокси — всегда через VPN
		M{"ruleTag": "local", "inboundTag": []string{LocalTag}, "balancerTag": BalancerTag},
		// Локальная сеть и широковещательные адреса — напрямую
		M{"ruleTag": "lan", "ip": []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16",
			"224.0.0.0/4", "255.255.255.255/32", "fc00::/7", "fe80::/10", "ff00::/8"}, "outboundTag": DirectTag},
	}
	if o.BlockQuic {
		// QUIC внутри VLESS поверх TCP работает плохо — блокируем, браузеры переходят на TCP
		rules = append([]any{M{"ruleTag": "quic", "network": "udp", "port": "443", "outboundTag": BlockTag}}, rules...)
	}
	return rules
}

// AppRuleTags — теги правил раздельного туннелирования; их снимают и ставят заново на ходу.
var AppRuleTags = []string{"apps-skip", "apps"}

// AppRules — правила для трафика из TUN по режиму раздельного туннелирования.
func AppRules(mode SplitMode, apps []string) []any {
	apps = cleanApps(apps)
	tun := []string{TunTag}
	switch mode {
	case SplitOnly:
		if len(apps) == 0 {
			return nil
		}
		return []any{M{"ruleTag": "apps", "inboundTag": tun, "process": apps, "balancerTag": BalancerTag}}
	case SplitExcept:
		var r []any
		if len(apps) > 0 {
			r = append(r, M{"ruleTag": "apps-skip", "inboundTag": tun, "process": apps, "outboundTag": DirectTag})
		}
		return append(r, M{"ruleTag": "apps", "inboundTag": tun, "network": "tcp,udp", "balancerTag": BalancerTag})
	default:
		return []any{M{"ruleTag": "apps", "inboundTag": tun, "network": "tcp,udp", "balancerTag": BalancerTag}}
	}
}

func cleanApps(apps []string) []string {
	var out []string
	for _, a := range apps {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}

func sniffing() M {
	return M{"enabled": true, "destOverride": []string{"http", "tls", "quic"}}
}

// Outbound — исходящий для одного сервера.
func Outbound(tag string, p links.Profile) M {
	settings := M{"address": p.Address, "port": p.Port, "level": userLevel}
	switch p.Protocol {
	case links.VLESS:
		settings["id"] = p.Secret
		settings["encryption"] = or(p.Method, "none")
		if p.Flow != "" {
			settings["flow"] = p.Flow
		}
	case links.VMess:
		settings["id"] = p.Secret
		settings["security"] = or(p.Method, "auto")
	case links.Trojan:
		settings["password"] = p.Secret
	case links.Shadowsocks:
		settings["password"] = p.Secret
		settings["method"] = p.Method
	}
	out := M{"tag": tag, "protocol": string(p.Protocol), "settings": settings}
	if p.Protocol != links.Shadowsocks {
		out["streamSettings"] = stream(p)
	}
	return out
}

func stream(p links.Profile) M {
	network := p.Network
	if network == "h2" || network == "http" {
		network = "xhttp"
	}
	s := M{"network": network, "security": p.Security}

	switch p.Security {
	case "tls":
		tls := M{"serverName": or(p.SNI, or(p.Host, p.Address))}
		if p.Fingerprint != "" {
			tls["fingerprint"] = p.Fingerprint
		}
		if p.ALPN != "" {
			tls["alpn"] = strings.Split(p.ALPN, ",")
		}
		// allowInsecure не передаём: текущее ядро с ним не запускается.
		if p.PinnedCertSHA256 != "" {
			tls["pinnedPeerCertSha256"] = p.PinnedCertSHA256
		}
		if p.VerifyCertByName != "" {
			tls["verifyPeerCertByName"] = p.VerifyCertByName
		}
		s["tlsSettings"] = tls
	case "reality":
		r := M{"serverName": p.SNI, "fingerprint": or(p.Fingerprint, "chrome"), "publicKey": p.PublicKey}
		if p.ShortID != "" {
			r["shortId"] = p.ShortID
		}
		if p.SpiderX != "" {
			r["spiderX"] = p.SpiderX
		}
		s["realitySettings"] = r
	}

	withHost := func(m M) M {
		if p.Host != "" {
			m["host"] = p.Host
		}
		return m
	}
	switch network {
	case "ws":
		s["wsSettings"] = withHost(M{"path": or(p.Path, "/")})
	case "grpc":
		s["grpcSettings"] = M{"serviceName": or(p.ServiceName, p.Path), "multiMode": p.Mode == "multi"}
	case "httpupgrade":
		s["httpupgradeSettings"] = withHost(M{"path": or(p.Path, "/")})
	case "xhttp":
		s["xhttpSettings"] = withHost(M{"path": or(p.Path, "/"), "mode": or(p.Mode, "auto")})
	case "tcp", "raw":
		if p.HeaderType == "http" {
			req := M{"path": []string{or(p.Path, "/")}}
			if p.Host != "" {
				req["headers"] = M{"Host": strings.Split(p.Host, ",")}
			}
			s["rawSettings"] = M{"header": M{"type": "http", "request": req}}
		}
	}
	return s
}

func sortedTags(m map[string]links.Profile) []string {
	tags := make([]string, 0, len(m))
	for t := range m {
		tags = append(tags, t)
	}
	// srv-2 раньше srv-10
	for i := 1; i < len(tags); i++ {
		for j := i; j > 0 && less(tags[j], tags[j-1]); j-- {
			tags[j], tags[j-1] = tags[j-1], tags[j]
		}
	}
	return tags
}

func less(a, b string) bool {
	if len(a) != len(b) {
		return len(a) < len(b)
	}
	return a < b
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
