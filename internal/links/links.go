// Package links разбирает ссылки vless://, vmess://, trojan://, ss://, hy2://, hysteria2:// и текст подписок.
// Перенос LinkParser.kt из Android-клиента: поведение должно совпадать.
package links

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

type Protocol string

const (
	VLESS       Protocol = "vless"
	VMess       Protocol = "vmess"
	Trojan      Protocol = "trojan"
	Hysteria2   Protocol = "hysteria"
	Shadowsocks Protocol = "shadowsocks"
)

// Profile — один сервер. Поля как в Models.kt Android-версии.
type Profile struct {
	Name     string   `json:"name"`
	Protocol Protocol `json:"protocol"`
	Address  string   `json:"address"`
	Port     int      `json:"port"`
	// UUID для VLESS/VMess, пароль для Trojan/Shadowsocks.
	Secret string `json:"secret"`
	// encryption для VLESS, security для VMess, method для SS.
	Method      string `json:"method,omitempty"`
	Flow        string `json:"flow,omitempty"`
	Network     string `json:"network"`
	Security    string `json:"security"`
	SNI         string `json:"sni,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	ALPN        string `json:"alpn,omitempty"`
	PublicKey   string `json:"publicKey,omitempty"`
	ShortID     string `json:"shortId,omitempty"`
	SpiderX     string `json:"spiderX,omitempty"`
	Path        string `json:"path,omitempty"`
	Host        string `json:"host,omitempty"`
	ServiceName string `json:"serviceName,omitempty"`
	Mode        string `json:"mode,omitempty"`
	HeaderType  string `json:"headerType,omitempty"`
	TCPMaxSeg   int    `json:"tcpMaxSeg,omitempty"`
	XHTTPExtra  string `json:"xhttpExtra,omitempty"`
	// allowInsecure=1 в ссылке. В ядро не передаётся: Xray не запускается с этим параметром.
	AllowInsecure      bool   `json:"allowInsecure,omitempty"`
	SalamanderPassword string `json:"salamanderPassword,omitempty"`
	PinnedCertSHA256   string `json:"pinnedCertSha256,omitempty"`
	VerifyCertByName   string `json:"verifyCertByName,omitempty"`
	Link               string `json:"link"`
	JSONNodes          int    `json:"-"`
	JSONProfile        string `json:"jsonProfile,omitempty"` // узлы и правила одного объекта Xray без названия
}

// Key — отпечаток сервера для сравнения списков при обновлении подписки:
// одинаковый Key значит «тот же сервер с теми же параметрами».
func (p Profile) Key() string {
	if p.JSONProfile != "" {
		return p.JSONProfile
	}
	b, _ := json.Marshal(struct {
		Profile
		Name string `json:"name,omitempty"`
		Link string `json:"link,omitempty"`
	}{Profile: p})
	return string(b)
}

// ParseMany разбирает построчные ссылки и конфигурации Xray, в том числе в Base64.
func ParseMany(text string) []Profile {
	trim := func(s string) string { return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "\uFEFF")) }
	plain := trim(text)
	if !strings.HasPrefix(plain, "{") && !strings.HasPrefix(plain, "[") && !strings.Contains(plain, "://") {
		if d, ok := DecodeBase64(plain); ok {
			plain = trim(d)
		}
	}
	if strings.HasPrefix(plain, "{") || strings.HasPrefix(plain, "[") {
		return parseXray(plain)
	}
	var out []Profile
	for _, line := range strings.Split(plain, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if p, err := Parse(line); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// Parse разбирает одну ссылку.
func Parse(link string) (p Profile, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("bad link: %v", r)
		}
	}()
	scheme, _, ok := strings.Cut(link, "://")
	if !ok {
		return p, fmt.Errorf("no scheme")
	}
	switch strings.ToLower(scheme) {
	case "xray-json":
		return restoreXray(link)
	case "vless":
		return parseStandard(link, VLESS)
	case "hy2", "hysteria2":
		return parseHysteria(link)
	case "trojan":
		return parseStandard(link, Trojan)
	case "vmess":
		return parseVmess(link)
	case "ss":
		return parseShadowsocks(link)
	}
	return p, fmt.Errorf("unsupported scheme %q", scheme)
}

// ---- vless:// и trojan:// : scheme://secret@host:port?query#name ----

func parseStandard(link string, proto Protocol) (Profile, error) {
	u, err := parseSimpleURI(link)
	if err != nil {
		return Profile{}, err
	}
	q := u.query
	security := q["security"]
	if security == "" {
		security = "none"
		if proto == Trojan {
			security = "tls"
		}
	}
	p := Profile{
		Name:             u.fragment,
		Protocol:         proto,
		Address:          u.host,
		Port:             u.port,
		Secret:           u.userInfo,
		Flow:             q["flow"],
		Network:          or(q["type"], "tcp"),
		Security:         security,
		SNI:              or(q["sni"], q["peer"]),
		Fingerprint:      q["fp"],
		ALPN:             q["alpn"],
		PublicKey:        q["pbk"],
		ShortID:          q["sid"],
		SpiderX:          q["spx"],
		Path:             q["path"],
		Host:             q["host"],
		ServiceName:      q["serviceName"],
		Mode:             q["mode"],
		HeaderType:       q["headerType"],
		AllowInsecure:    q["allowInsecure"] == "1" || q["insecure"] == "1",
		PinnedCertSHA256: q["pcs"],
		VerifyCertByName: q["vcn"],
		Link:             link,
	}
	if p.Name == "" {
		p.Name = fmt.Sprintf("%s:%d", u.host, u.port)
	}
	if proto == VLESS {
		p.Method = or(q["encryption"], "none")
	}
	if n, err := strconv.Atoi(q["tcpMaxSeg"]); err == nil && n > 0 && n <= 65535 {
		p.TCPMaxSeg = n
	}
	if p.Network == "xhttp" && q["extra"] != "" {
		var extra map[string]any
		if json.Unmarshal([]byte(q["extra"]), &extra) == nil {
			p.XHTTPExtra = xhttpExtra(extra)
		}
	}
	return p, nil
}

// ---- vmess:// + base64(JSON) ----

func parseVmess(link string) (Profile, error) {
	_, rest, _ := strings.Cut(link, "://")
	js, ok := DecodeBase64(rest)
	if !ok {
		return Profile{}, fmt.Errorf("vmess: bad base64")
	}
	var o map[string]any
	if err := json.Unmarshal([]byte(js), &o); err != nil {
		return Profile{}, fmt.Errorf("vmess: %w", err)
	}
	s := func(k string) string {
		switch v := o[k].(type) {
		case string:
			return v
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		}
		return ""
	}
	if s("add") == "" || s("id") == "" {
		return Profile{}, fmt.Errorf("vmess: no add/id")
	}
	port, err := strconv.Atoi(s("port"))
	if err != nil {
		return Profile{}, fmt.Errorf("vmess: bad port")
	}
	p := Profile{
		Name:             or(s("ps"), s("add")),
		Protocol:         VMess,
		Address:          s("add"),
		Port:             port,
		Secret:           s("id"),
		Method:           or(s("scy"), "auto"),
		Network:          or(s("net"), "tcp"),
		Security:         or(s("tls"), "none"),
		SNI:              s("sni"),
		Fingerprint:      s("fp"),
		ALPN:             s("alpn"),
		Path:             s("path"),
		Host:             s("host"),
		HeaderType:       s("type"),
		PinnedCertSHA256: s("pcs"),
		VerifyCertByName: s("vcn"),
		Link:             link,
	}
	if s("net") == "grpc" {
		p.ServiceName = s("path")
	}
	return p, nil
}

// ---- ss:// : SIP002 (ss://base64(method:pass)@host:port#name) или старый формат ----

func parseShadowsocks(link string) (Profile, error) {
	_, rest, _ := strings.Cut(link, "://")
	main, fragment, _ := strings.Cut(rest, "#")
	fragment = urlDecode(fragment)
	main, _, _ = strings.Cut(main, "?")
	full := main
	if !strings.Contains(main, "@") {
		d, ok := DecodeBase64(main)
		if !ok {
			return Profile{}, fmt.Errorf("ss: bad base64")
		}
		full = d
	}
	at := strings.LastIndex(full, "@")
	if at < 0 {
		return Profile{}, fmt.Errorf("ss: no @")
	}
	userPart, hostPart := full[:at], full[at+1:]
	creds := ""
	if strings.Contains(userPart, ":") {
		creds = urlDecode(userPart)
	} else {
		d, ok := DecodeBase64(userPart)
		if !ok {
			return Profile{}, fmt.Errorf("ss: bad credentials")
		}
		creds = d
	}
	host, port, err := splitHostPort(hostPart)
	if err != nil {
		return Profile{}, err
	}
	method, pass, _ := strings.Cut(creds, ":")
	return Profile{
		Name:     or(fragment, fmt.Sprintf("%s:%d", host, port)),
		Protocol: Shadowsocks,
		Address:  host,
		Port:     port,
		Secret:   pass,
		Method:   method,
		Network:  "tcp",
		Security: "none",
		Link:     link,
	}, nil
}

// ---- helpers ----

// DecodeBase64 принимает обычный и URL-safe base64, с переводами строк и без выравнивания.
func DecodeBase64(s string) (string, bool) {
	clean := strings.NewReplacer("\n", "", "\r", "", "-", "+", "_", "/").Replace(strings.TrimSpace(s))
	clean = strings.TrimRight(clean, "=")
	b, err := base64.RawStdEncoding.DecodeString(clean)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// urlDecode как URLDecoder в Java, но «+» остаётся плюсом.
func urlDecode(s string) string {
	d, err := url.QueryUnescape(strings.ReplaceAll(s, "+", "%2B"))
	if err != nil {
		return s
	}
	return d
}

func splitHostPort(s string) (string, int, error) {
	var host, port string
	if strings.HasPrefix(s, "[") {
		end := strings.Index(s, "]")
		if end < 0 {
			return "", 0, fmt.Errorf("bad ipv6 host")
		}
		host = s[1:end]
		port = strings.TrimPrefix(s[end+1:], ":")
	} else {
		i := strings.LastIndex(s, ":")
		if i < 0 {
			return "", 0, fmt.Errorf("no port")
		}
		host, port = s[:i], s[i+1:]
	}
	p, err := strconv.Atoi(strings.TrimRight(port, "/"))
	if err != nil {
		return "", 0, fmt.Errorf("bad port %q", port)
	}
	return host, p, nil
}

type simpleURI struct {
	userInfo, host string
	port           int
	query          map[string]string
	fragment       string
}

// parseSimpleURI — свой разбор вместо net/url: в названиях серверов из подписок
// встречаются пробелы и кириллица без кодирования.
func parseSimpleURI(link string) (simpleURI, error) {
	_, after, _ := strings.Cut(link, "://")
	noFrag, frag, _ := strings.Cut(after, "#")
	authority, queryStr, _ := strings.Cut(noFrag, "?")
	authority = strings.TrimRight(authority, "/")
	at := strings.LastIndex(authority, "@")
	userInfo, hostPart := "", authority
	if at >= 0 {
		userInfo, hostPart = authority[:at], authority[at+1:]
	}
	host, port, err := splitHostPort(hostPart)
	if err != nil {
		return simpleURI{}, err
	}
	q := map[string]string{}
	for _, kv := range strings.Split(queryStr, "&") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if v = urlDecode(v); v != "" {
			q[k] = v
		}
	}
	return simpleURI{urlDecode(userInfo), host, port, q, urlDecode(frag)}, nil
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// ID — короткий стабильный идентификатор сервера (как в Android-версии):
// не зависит от названия и порядка в подписке, поэтому выбор и исключения
// переживают обновление подписки.
func (p Profile) ID() string {
	h := sha1.Sum([]byte(p.Key()))
	return hex.EncodeToString(h[:8])
}

func parseHysteria(link string) (Profile, error) {
	u, err := url.Parse(link)
	if err != nil || u.Hostname() == "" || (u.Path != "" && u.Path != "/") {
		return Profile{}, fmt.Errorf("invalid Hysteria 2 endpoint")
	}
	port, err := strconv.Atoi(or(u.Port(), "443"))
	if err != nil || port < 1 || port > 65535 {
		return Profile{}, fmt.Errorf("invalid Hysteria 2 port")
	}
	auth := u.User.Username()
	if password, ok := u.User.Password(); ok {
		auth += ":" + password
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return Profile{}, fmt.Errorf("invalid Hysteria 2 parameters")
	}
	p := Profile{Protocol: Hysteria2, Name: or(u.Fragment, u.Hostname()), Address: u.Hostname(), Port: port, Secret: auth, Network: "hysteria", Security: "tls", SNI: q.Get("sni"), ALPN: "h3", Link: link}
	p.AllowInsecure, _ = strconv.ParseBool(or(q.Get("insecure"), q.Get("allowInsecure")))
	p.PinnedCertSHA256 = or(q.Get("pinSHA256"), q.Get("pcs"))
	if p.PinnedCertSHA256 != "" {
		hash, err := hex.DecodeString(strings.ReplaceAll(p.PinnedCertSHA256, ":", ""))
		if err != nil || len(hash) != 32 {
			return Profile{}, fmt.Errorf("invalid Hysteria 2 certificate pin")
		}
		p.PinnedCertSHA256 = hex.EncodeToString(hash)
	}
	switch strings.ToLower(q.Get("obfs")) {
	case "":
	case "salamander":
		p.SalamanderPassword = q.Get("obfs-password")
		if p.SalamanderPassword == "" {
			return Profile{}, fmt.Errorf("missing Salamander password")
		}
	default:
		return Profile{}, fmt.Errorf("unsupported Hysteria 2 obfuscation")
	}
	return p, nil
}
