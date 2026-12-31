package links

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// Один объект Xray — один профиль. В кеше и буфере обмена тот же формат,
// что в Android. Не сохраняем входы, DNS, лог и адреса фоновых проверок.
type XrayPlan struct {
	Nodes     []XrayNode `json:"nodes"`
	Block     []string   `json:"block"`
	Rules     []any      `json:"rules"`
	Balancers []any      `json:"balancers"`
}

type XrayNode struct {
	Tag  string `json:"tag"`
	Link string `json:"link"`
}

// Через ссылку нельзя передать произвольный outbound или рекурсивно вложить профиль.
func (n XrayNode) Profile() (Profile, error) {
	if !strings.HasPrefix(n.Link, "vless://") && !strings.HasPrefix(n.Link, "trojan://") {
		return Profile{}, errors.New("недопустимый узел Xray")
	}
	return Parse(n.Link)
}

func restoreXray(link string) (Profile, error) {
	_, payload, _ := strings.Cut(link, "://")
	encoded, name, _ := strings.Cut(payload, "#")
	raw, ok := DecodeBase64(encoded)
	var plan XrayPlan
	if !ok || json.Unmarshal([]byte(raw), &plan) != nil || len(plan.Nodes) == 0 {
		return Profile{}, errors.New("некорректный профиль Xray")
	}
	var primary Profile
	for i, node := range plan.Nodes {
		p, err := node.Profile()
		if err != nil {
			return Profile{}, err
		}
		if i == 0 {
			primary = p
		}
	}
	primary.Name = or(urlDecode(name), primary.Name)
	primary.Link, primary.JSONProfile = link, raw
	primary.JSONNodes = len(plan.Nodes)
	return primary, nil
}

func parseXray(text string) []Profile {
	var root any
	if json.Unmarshal([]byte(text), &root) != nil {
		return nil
	}
	configs, ok := root.([]any)
	if !ok {
		configs = []any{root}
	}
	var result []Profile
	seen := map[string]bool{}
	names := map[string]int{}
	for _, item := range configs {
		config := object(item)
		routing := config.child("routing")
		plan := XrayPlan{Block: []string{}}
		plan.Rules, _ = routing["rules"].([]any)
		plan.Balancers, _ = routing["balancers"].([]any)
		var p Profile
		outbounds, _ := config["outbounds"].([]any)
		for _, raw := range outbounds {
			out := object(raw)
			tag := out.str("tag")
			if out.str("protocol") == "blackhole" && tag != "" {
				plan.Block = append(plan.Block, tag)
			}
			for _, node := range out.profiles() {
				if len(plan.Nodes) == 0 {
					p = node
				}
				plan.Nodes = append(plan.Nodes, XrayNode{tag, node.Link})
			}
		}
		if len(plan.Nodes) == 0 {
			continue
		}
		data, err := json.Marshal(plan)
		if err != nil || seen[string(data)] {
			continue
		}
		seen[string(data)] = true
		label := or(config.str("remarks"), p.Name)
		p.Name = label
		for names[p.Name] != 0 {
			names[label]++
			p.Name = label + " · " + strconv.Itoa(names[label])
		}
		names[p.Name] = 1
		p.JSONProfile = string(data)
		p.JSONNodes = len(plan.Nodes)
		p.Link = "xray-json://" + base64.RawURLEncoding.EncodeToString(data) + "#" + strings.ReplaceAll(url.QueryEscape(p.Name), "+", "%20")
		result = append(result, p)
	}
	return result
}

func (out xrayObject) profiles() []Profile {
	proto := Protocol(strings.ToLower(out.str("protocol")))
	if proto != VLESS && proto != Trojan {
		return nil
	}
	query := streamQuery(out)
	if query == nil {
		return nil
	}
	endpoints := "vnext"
	if proto == Trojan {
		endpoints = "servers"
	}
	var profiles []Profile
	for _, entry := range out.child("settings").arrayOrSelf(endpoints) {
		server := object(entry)
		address := server.addressAndPort()
		if address == "" {
			continue
		}
		users := []any{entry}
		if proto == VLESS {
			users = server.arrayOrSelf("users")
		}
		for _, account := range users {
			user := object(account)
			secret := user.str("password")
			if proto == VLESS {
				secret = user.str("id")
				query.Set("encryption", or(user.str("encryption"), "none"))
				query.Del("flow")
				if flow := user.str("flow"); flow != "" {
					query.Set("flow", flow)
				}
			}
			if secret == "" {
				continue
			}
			// Оба парсера оставляют '+' плюсом, поэтому пробелы кодируем как %20.
			link := string(proto) + "://" + url.QueryEscape(secret) + "@" + address + "?" + query.Encode()
			if p, err := Parse(strings.ReplaceAll(link, "+", "%20")); err == nil {
				profiles = append(profiles, p)
			}
		}
	}
	return profiles
}

func (server xrayObject) addressAndPort() string {
	host := server.str("address")
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	port := server.uint16String("port")
	if port == "" || host == "" || strings.ContainsAny(host, "/?#@[]\\+") ||
		strings.IndexFunc(host, unicode.IsSpace) >= 0 || strings.IndexFunc(host, unicode.IsControl) >= 0 {
		return ""
	}
	return net.JoinHostPort(host, port)
}

// Ошибка в одном элементе массива не должна лишить подписку остальных серверов.
type xrayObject map[string]any

func object(v any) xrayObject {
	m, _ := v.(map[string]any)
	return m
}

func (o xrayObject) child(key string) xrayObject { return object(o[key]) }

func (o xrayObject) str(key string) string {
	v, _ := o[key].(string)
	return strings.TrimSpace(v)
}

func (o xrayObject) uint16String(key string) string {
	n, _ := strconv.Atoi(o.str(key))
	if f, ok := o[key].(float64); ok && f == float64(int(f)) {
		n = int(f)
	}
	if n > 0 && n <= 65535 {
		return strconv.Itoa(n)
	}
	return ""
}

// Xray поддерживает и плоские settings, и старые vnext[].users[] / servers[].
func (o xrayObject) arrayOrSelf(key string) []any {
	if a, ok := o[key].([]any); ok {
		return a
	}
	return []any{map[string]any(o)}
}

func (o xrayObject) joined(key string) string {
	list, ok := o[key].([]any)
	if !ok {
		return o.str(key)
	}
	var parts []string
	for _, value := range list {
		if s, ok := value.(string); ok {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ",")
}

func streamQuery(out xrayObject) url.Values {
	stream := out.child("streamSettings")
	socket := stream.child("sockopt")
	if out["proxySettings"] != nil || socket.str("dialerProxy") != "" {
		return nil
	}
	network := strings.ToLower(stream.str("network"))
	switch network {
	case "", "tcp", "raw":
		network = "tcp"
	case "splithttp":
		network = "xhttp"
	case "ws", "grpc", "httpupgrade", "xhttp":
	default:
		return nil
	}
	security := or(strings.ToLower(stream.str("security")), "none")
	q := url.Values{}
	set := func(k, v string) {
		if v != "" {
			q.Set(k, v)
		}
	}
	set("type", network)
	set("security", security)
	set("tcpMaxSeg", socket.uint16String("tcpMaxSeg"))
	switch security {
	case "reality":
		r := stream.child("realitySettings")
		key := or(r.str("password"), r.str("publicKey"))
		if key == "" {
			return nil
		}
		set("sni", r.str("serverName"))
		set("fp", r.str("fingerprint"))
		set("pbk", key)
		set("sid", r.str("shortId"))
		set("spx", r.str("spiderX"))
	case "tls":
		tls := stream.child("tlsSettings")
		set("sni", tls.str("serverName"))
		set("fp", tls.str("fingerprint"))
		set("alpn", tls.joined("alpn"))
		set("pcs", tls.str("pinnedPeerCertSha256"))
		set("vcn", tls.str("verifyPeerCertByName"))
	case "none":
	default:
		return nil
	}
	switch network {
	case "tcp":
		tcp := stream.child("rawSettings")
		if tcp == nil {
			tcp = stream.child("tcpSettings")
		}
		header := tcp.child("header")
		if header.str("type") == "http" {
			req := header.child("request")
			set("headerType", "http")
			path := req.str("path")
			if paths, ok := req["path"].([]any); ok && len(paths) > 0 {
				path, _ = paths[0].(string)
			}
			set("path", path)
			set("host", req.child("headers").joined("Host"))
		}
	case "grpc":
		grpc := stream.child("grpcSettings")
		set("serviceName", grpc.str("serviceName"))
		if grpc["multiMode"] == true {
			set("mode", "multi")
		}
	default:
		transport := stream.child(network + "Settings")
		if network == "xhttp" && transport == nil {
			transport = stream.child("splithttpSettings")
		}
		headers := transport.child("headers")
		set("host", or(transport.str("host"), or(headers.str("Host"), headers.str("host"))))
		set("path", transport.str("path"))
		if network == "xhttp" {
			set("mode", transport.str("mode"))
			extra := transport.child("extra")
			if extra == nil {
				extra = transport
			}
			set("extra", xhttpExtra(extra))
		}
	}
	return q
}

// Не разрешаем вложенные подключения (downloadSettings) через параметр extra.
func xhttpExtra(source xrayObject) string {
	extra := xrayObject{}
	for _, key := range []string{
		"xPaddingBytes", "xPaddingObfsMode", "xPaddingKey", "xPaddingHeader", "xPaddingPlacement",
		"xPaddingMethod", "uplinkHTTPMethod", "uplinkDataPlacement", "uplinkDataKey", "uplinkChunkSize",
		"noGRPCHeader", "noSSEHeader", "scMaxEachPostBytes", "scMinPostsIntervalMs", "scMaxBufferedPosts",
		"scStreamUpServerSecs", "sessionIDPlacement", "sessionIDKey", "seqPlacement", "seqKey",
	} {
		switch source[key].(type) {
		case string, float64, bool:
			extra[key] = source[key]
		}
	}
	for _, key := range []string{"headers", "xmux"} {
		values := xrayObject{}
		for k, v := range source.child(key) {
			_, isString := v.(string)
			if key == "headers" && (strings.EqualFold(k, "host") || !isString) {
				continue
			}
			if _, isNumber := v.(float64); isString || isNumber {
				values[k] = v
			}
		}
		if len(values) > 0 {
			extra[key] = values
		}
	}
	if len(extra) == 0 {
		return ""
	}
	b, _ := json.Marshal(extra)
	return string(b)
}
