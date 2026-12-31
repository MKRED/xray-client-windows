// Package xconf собирает JSON-конфиг Xray. Перенос XrayConfig.kt с изменениями для Windows:
// все серверы сразу в ядре, выбор через балансировщик "proxy", правила по процессам.
package xconf

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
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
	localLevel   = 9 // уровень локального прокси: своё время ожидания запроса
	connIdleSec  = 300
	// localWaitSec — сколько локальный прокси ждёт следующий запрос по соединению
	// keep-alive. Ядро отвечает http-клиентам «Keep-Alive: timeout=60», а ждало только
	// handshake (4 с): клиент слал следующий запрос в уже закрытое соединение, и запрос
	// пропадал. Это же время — ожидание рукопожатия SOCKS, на 127.0.0.1 оно безвредно.
	localWaitSec = 65
)

// TunName — имя сетевого адаптера Wintun. Идентификатор адаптера выводится из имени,
// поэтому новое имя не пересекается с адаптерами прототипа 0.0 (xray0) и версий до 0.7 (XrayVPN).
const TunName = "CrossWay"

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
	// ProxyUser и ProxyPass — логин и пароль локального прокси (socks5 и http); пустой логин — без них.
	ProxyUser, ProxyPass string
	Verbose              bool
	Split                SplitMode
	Apps                 []string
	BlockQuic            bool
	BypassRu             bool // российские сайты напрямую; нужны файлы GeoIPFile и GeoSiteFile
	// Routes — режим «Маршруты»; nil — обычные режимы (Split/Apps).
	Routes *Routes
}

// RoutePrefix — начало тега балансировщика маршрута.
const RoutePrefix = "r-"

// RouteTag — тег балансировщика маршрута с id.
func RouteTag(id string) string { return RoutePrefix + id }

// Route — маршрут: программы, соединения которых идут через балансировщик Tag.
type Route struct {
	Tag  string
	Apps []string // имена (telegram.exe), полные пути или папки с \ или / на конце
}

// Routes — режим «Маршруты». Каждый маршрут — свой балансировщик: сервер маршрута
// меняется целью балансировщика, программы — заменой правил, TUN не трогается.
type Routes struct {
	List  []Route
	Rest  string // балансировщик остальных программ TUN; пусто — напрямую
	Proxy string // балансировщик остальных клиентов локального прокси; пусто — напрямую
}

// TunInbound — вход TUN. Служба может добавить и убрать его на ходу (engine.SetTun).
func TunInbound() M {
	return M{
		"tag":      TunTag,
		"protocol": "tun",
		"settings": M{
			"name":      TunName,
			"mtu":       MTU,
			"userLevel": userLevel,
			"gateway":   []string{"172.19.0.1/30"},
			// Весь IPv4, кроме локальных сетей, в TUN. Маршруты локальных сетей служба
			// добавляет и снимает на TUN сама (пакет lanroute), так настройка «Локальная
			// сеть мимо VPN» меняется без перезапуска TUN. Собственные соединения Xray
			// привязываются к основному интерфейсу (autoOutboundsInterface), поэтому петли нет.
			"autoSystemRoutingTable": TunRoutes(),
			"autoOutboundsInterface": "auto",
		},
		"sniffing": sniffing(),
	}
}

// LocalInbound — локальный прокси (SOCKS и HTTP) на 127.0.0.1:port.
//
// Без sniffing: программы сами называют прокси адрес (обычно домен), а ядро, пытаясь
// узнать протокол по первым байтам, держит каждое соединение не-TLS/HTTP (Telegram, SSH)
// до 200–300 мс, прежде чем соединиться с сервером.
func LocalInbound(port int, user, pass string) M {
	set := M{"auth": "noauth", "udp": true, "userLevel": localLevel}
	if user != "" {
		// Те же логин и пароль mixed спрашивает и у http-клиентов (Proxy-Authorization)
		set["auth"] = "password"
		set["accounts"] = []M{{"user": user, "pass": pass}}
	}
	return M{
		"tag":      LocalTag,
		"listen":   "127.0.0.1",
		"port":     port,
		"protocol": "mixed",
		"settings": set,
	}
}

// QuicRule — блокировка QUIC: внутри VLESS поверх TCP он работает плохо, браузеры
// без него переходят на TCP.
func QuicRule() M {
	return M{"ruleTag": QuicTag, "network": "udp", "port": "443", "outboundTag": BlockTag}
}

// QuicTag — тег правила блокировки QUIC.
const QuicTag = "quic"

// Balancers — теги балансировщиков маршрутов.
func (r *Routes) Balancers() []string {
	if r == nil {
		return nil
	}
	out := make([]string, len(r.List))
	for i, rt := range r.List {
		out[i] = rt.Tag
	}
	return out
}

// Базы для обхода российских сайтов — урезанные geoip/geosite из релиза rules Android-версии.
const (
	GeoIPFile   = "ru-geoip.dat"
	GeoSiteFile = "ru-geosite.dat"
)

// LanNets — частные IPv4-сети. Настройка «Локальная сеть мимо VPN» убирает их из TUN.
// IPv6 в TUN не направляется вовсе, поэтому его сети здесь не нужны.
var LanNets = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16"}

// TunRoutes — маршруты, которые ядро ставит на TUN при запуске: 0.0.0.0/0 без LanNets.
// Вместе с LanNets они покрывают весь IPv4.
func TunRoutes() []string {
	var out []string
	var split func(p netip.Prefix)
	split = func(p netip.Prefix) {
		inside, overlap := false, false
		for _, l := range LanNets {
			n := netip.MustParsePrefix(l)
			if n.Bits() <= p.Bits() && n.Contains(p.Addr()) {
				inside = true
			} else if p.Bits() < n.Bits() && p.Contains(n.Addr()) {
				overlap = true
			}
		}
		switch {
		case inside:
		case !overlap:
			out = append(out, p.String())
		default:
			lo := netip.PrefixFrom(p.Addr(), p.Bits()+1)
			hiAddr := p.Addr().As4()
			hiAddr[p.Bits()/8] |= 0x80 >> (p.Bits() % 8)
			split(lo)
			split(netip.PrefixFrom(netip.AddrFrom4(hiAddr), p.Bits()+1))
		}
	}
	split(netip.MustParsePrefix("0.0.0.0/0"))
	return out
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
		inbounds = append(inbounds, TunInbound())
	}
	if o.ProxyPort > 0 {
		inbounds = append(inbounds, LocalInbound(o.ProxyPort, o.ProxyUser, o.ProxyPass))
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
	route, _ := TaggedRouteRules(o, 0)
	rules = append(rules, route...)

	return M{
		"log":       log,
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"routing": M{
			"domainStrategy": "AsIs",
			"balancers":      Balancers(o.Routes.Balancers()),
			"rules":          rules,
		},
		"stats": M{},
		"policy": M{
			// connIdle — сколько ядро держит соединение без трафика: 5 минут, как в Android.
			// Два часа держали соединения через умерший сервер молча. PuTTY не обрывается:
			// у него keepalive каждые 30 с (решение Mikhail, 2026-12-10).
			"levels": M{
				"8": M{"handshake": 4, "connIdle": connIdleSec, "uplinkOnly": 1, "downlinkOnly": 1},
				"9": M{"handshake": localWaitSec, "connIdle": connIdleSec, "uplinkOnly": 1, "downlinkOnly": 1},
			},
			"system": M{"statsOutboundUplink": true, "statsOutboundDownlink": true},
		},
	}
}

// Balancers — «proxy» и балансировщики маршрутов. Все выбирают из серверов, а нужный
// сервер (или block/direct) служба задаёт целью.
func Balancers(tags []string) []any {
	out := []any{M{"tag": BalancerTag, "selector": []string{ServerPrefix}}}
	for _, t := range tags {
		out = append(out, M{"tag": t, "selector": []string{ServerPrefix}})
	}
	return out
}

// StaticRules — правила, которые не меняются на ходу. Идут первыми.
func StaticRules(o Options) []any {
	var rules []any
	if o.BlockQuic {
		rules = append(rules, QuicRule())
	}
	// Локальная сеть и широковещательные адреса — напрямую
	return append(rules, M{"ruleTag": "lan", "ip": []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16",
		"224.0.0.0/4", "255.255.255.255/32", "fc00::/7", "fe80::/10", "ff00::/8"}, "outboundTag": DirectTag})
}

// RouteRules — правила, которые меняются на ходу: что идёт через VPN (локальный прокси,
// раздельное туннелирование) и обход российских сайтов. Всё, что не попало под правила,
// идёт напрямую.
func RouteRules(o Options) []M {
	var r []M
	// vpn — трафик под условием cond идёт через VPN, а с обходом сначала отсеиваются
	// российские сайты. Порядок как в Android-версии: заблокированные в РФ — в туннель,
	// потом российские домены и IP — напрямую.
	via := func(cond M, bal string) {
		if o.BypassRu {
			site := func(c string) string { return "ext:" + GeoSiteFile + ":" + c }
			r = append(r,
				with(cond, M{"domain": []string{site("ru-blocked")}, "balancerTag": bal}),
				with(cond, M{"domain": []string{site("category-ru"), site("tld-ru"), site("ru-available-only-inside")}, "outboundTag": DirectTag}),
				with(cond, M{"ip": []string{"ext:" + GeoIPFile + ":ru"}, "outboundTag": DirectTag}))
		}
		r = append(r, with(cond, M{"balancerTag": bal}))
	}
	tun := []string{TunTag}
	if rs := o.Routes; rs != nil {
		// Программа из маршрута идёт своим маршрутом и через TUN, и через локальный прокси
		for _, rt := range rs.List {
			if apps := ProcessNames(rt.Apps); len(apps) > 0 {
				via(M{"inboundTag": []string{TunTag, LocalTag}, "process": apps}, rt.Tag)
			}
		}
		if rs.Proxy != "" {
			via(M{"inboundTag": []string{LocalTag}}, rs.Proxy)
		}
		if rs.Rest != "" {
			via(M{"inboundTag": tun, "network": "tcp,udp"}, rs.Rest)
		}
		return r
	}
	vpn := func(cond M) { via(cond, BalancerTag) }
	// Локальный прокси — всегда через VPN
	vpn(M{"inboundTag": []string{LocalTag}})

	apps := cleanApps(o.Apps)
	all := M{"inboundTag": tun, "network": "tcp,udp"}
	switch o.Split {
	case SplitOnly:
		if len(apps) > 0 {
			vpn(M{"inboundTag": tun, "process": apps})
		}
	case SplitExcept:
		if len(apps) > 0 {
			r = append(r, M{"inboundTag": tun, "process": apps, "outboundTag": DirectTag})
		}
		vpn(all)
	default:
		vpn(all)
	}
	return r
}

// TaggedRouteRules — RouteRules с тегами поколения gen. Новое поколение добавляется
// раньше, чем снимается старое, поэтому теги не должны совпадать.
func TaggedRouteRules(o Options, gen int) (rules []any, tags []string) {
	for i, m := range RouteRules(o) {
		t := fmt.Sprintf("route%d-%d", gen, i)
		m["ruleTag"] = t
		rules = append(rules, m)
		tags = append(tags, t)
	}
	return rules, tags
}

func with(a, b M) M {
	m := M{}
	for k, v := range a {
		m[k] = v
	}
	for k, v := range b {
		m[k] = v
	}
	return m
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

// ProcessNames готовит имена, пути и папки для правила process. Регистр при
// сравнении игнорирует само ядро Windows-клиента (patches/xray-core/0005).
func ProcessNames(apps []string) []string {
	var out []string
	for _, a := range apps {
		a = strings.TrimSpace(strings.ReplaceAll(a, `\`, "/"))
		if a == "" {
			continue
		}
		if strings.Contains(a, "/") {
			if len(a) > 1 && a[1] == ':' {
				a = strings.ToUpper(a[:1]) + a[1:] // буква диска у Windows заглавная
			}
		} else if !strings.HasSuffix(strings.ToLower(a), ".exe") {
			a += ".exe"
		}
		if !slices.ContainsFunc(out, func(s string) bool { return strings.EqualFold(s, a) }) {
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
	if p.JSONProfile != "" {
		var plan links.XrayPlan
		var nodes []M
		if json.Unmarshal([]byte(p.JSONProfile), &plan) == nil {
			for _, node := range plan.Nodes {
				if child, err := node.Profile(); err == nil {
					nodes = append(nodes, Outbound(node.Tag, child))
				}
			}
		}
		return M{"tag": tag, "protocol": "crossway-profile", "settings": M{
			"outbounds": nodes, "block": plan.Block, "rules": plan.Rules, "balancers": plan.Balancers,
		}}
	}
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
	case links.Hysteria2:
		settings["version"] = 2
		delete(settings, "level")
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
	if p.TCPMaxSeg > 0 {
		s["sockopt"] = M{"tcpMaxSeg": p.TCPMaxSeg}
	}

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
	case "hysteria":
		s["hysteriaSettings"] = M{"version": 2, "auth": p.Secret}
		if p.SalamanderPassword != "" {
			s["finalmask"] = M{"udp": []M{{"type": "salamander", "settings": M{"password": p.SalamanderPassword}}}}
		}
	case "ws":
		s["wsSettings"] = withHost(M{"path": or(p.Path, "/")})
	case "grpc":
		s["grpcSettings"] = M{"serviceName": or(p.ServiceName, p.Path), "multiMode": p.Mode == "multi"}
	case "httpupgrade":
		s["httpupgradeSettings"] = withHost(M{"path": or(p.Path, "/")})
	case "xhttp":
		x := withHost(M{"path": or(p.Path, "/"), "mode": or(p.Mode, "auto")})
		if p.XHTTPExtra != "" {
			x["extra"] = json.RawMessage(p.XHTTPExtra)
		}
		s["xhttpSettings"] = x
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
