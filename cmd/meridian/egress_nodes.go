package main

// Egress node link parsing and subscription import. Supported share links:
// socks5://, http://, https://, ss://, vmess://, vless://, trojan://,
// hysteria2:// (hy2://). Subscriptions may be a base64 link list, a plain
// link list, or Clash YAML with a proxies: section.
//
// Parsed credentials are stored in egress_nodes.config_json and the raw link
// in egress_nodes.link; neither is ever returned by the API or logged.

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type egressNodeConfig struct {
	Protocol         string `json:"protocol"`
	Name             string `json:"name"`
	Server           string `json:"server"`
	Port             int    `json:"port"`
	Username         string `json:"username,omitempty"`
	Password         string `json:"password,omitempty"`
	Method           string `json:"method,omitempty"`
	UUID             string `json:"uuid,omitempty"`
	AlterID          int    `json:"alter_id,omitempty"`
	Security         string `json:"security,omitempty"`
	Flow             string `json:"flow,omitempty"`
	Network          string `json:"network,omitempty"`
	Host             string `json:"host,omitempty"`
	Path             string `json:"path,omitempty"`
	ServiceName      string `json:"service_name,omitempty"`
	SNI              string `json:"sni,omitempty"`
	Fingerprint      string `json:"fingerprint,omitempty"`
	PublicKey        string `json:"public_key,omitempty"`
	ShortID          string `json:"short_id,omitempty"`
	ALPN             string `json:"alpn,omitempty"`
	AllowInsecure    bool   `json:"allow_insecure,omitempty"`
	Obfs             string `json:"obfs,omitempty"`
	ObfsPassword     string `json:"obfs_password,omitempty"`
	Plugin           string `json:"plugin,omitempty"`
	PinnedCertSHA256 string `json:"pinned_cert_sha256,omitempty"`
	VerifyCertName   string `json:"verify_cert_name,omitempty"`
}

func decodeBase64Loose(value string) ([]byte, error) {
	value = strings.TrimSpace(value)
	value = strings.NewReplacer("-", "+", "_", "/").Replace(value)
	if pad := len(value) % 4; pad != 0 {
		value += strings.Repeat("=", 4-pad)
	}
	return base64.StdEncoding.DecodeString(value)
}

func splitHostPortDefault(hostport string, defaultPort int) (string, int, error) {
	hostport = strings.TrimSpace(hostport)
	if hostport == "" {
		return "", 0, fmt.Errorf("missing server")
	}
	if host, portText, err := net.SplitHostPort(hostport); err == nil {
		port, err := strconv.Atoi(portText)
		if err != nil || port < 1 || port > 65535 {
			return "", 0, fmt.Errorf("invalid port")
		}
		return host, port, nil
	}
	// No port (or a bare IPv6 literal).
	host := strings.Trim(hostport, "[]")
	if host == "" || strings.Contains(host, "/") {
		return "", 0, fmt.Errorf("invalid server")
	}
	return host, defaultPort, nil
}

func nodeNameFromFragment(parsed *url.URL, fallback string) string {
	if parsed.Fragment != "" {
		if name, err := url.PathUnescape(parsed.Fragment); err == nil && strings.TrimSpace(name) != "" {
			return strings.TrimSpace(name)
		}
		return strings.TrimSpace(parsed.Fragment)
	}
	return fallback
}

func truthyParam(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes":
		return true
	}
	return false
}

// parseEgressNodeLink parses one share link into a normalized config. Error
// messages never echo the link (it contains credentials).
func parseEgressNodeLink(link string) (*egressNodeConfig, error) {
	link = strings.TrimSpace(link)
	schemeEnd := strings.Index(link, "://")
	if schemeEnd < 0 {
		// Surge / Loon / Quantumult X key=value style lines.
		if config, ok, err := parseSurgeNodeLine(link); ok {
			return config, err
		}
		return nil, fmt.Errorf("不是有效的节点链接")
	}
	scheme := strings.ToLower(link[:schemeEnd])
	switch scheme {
	case "socks", "socks5", "socks5h":
		return parseSimpleProxyLink(link, "socks5", 1080)
	case "http", "https":
		return parseSimpleProxyLink(link, scheme, map[string]int{"http": 8080, "https": 443}[scheme])
	case "ss":
		return parseShadowsocksLink(link)
	case "vmess":
		return parseVMessLink(link)
	case "vless":
		return parseVLESSLink(link)
	case "trojan":
		return parseTrojanLink(link)
	case "hysteria2", "hy2":
		return parseHysteria2Link(link)
	default:
		return nil, fmt.Errorf("不支持的节点协议 %q", scheme)
	}
}

// parseBase64ProxyAuthority decodes the ss-style whole-link form some
// clients emit for socks5/http: socks5://base64(user:pass@host:port).
// Returns ok=false when the payload is not that shape.
func parseBase64ProxyAuthority(payload string) (username, password, hostport string, ok bool) {
	decoded, err := decodeBase64Loose(payload)
	if err != nil {
		return "", "", "", false
	}
	text := string(decoded)
	at := strings.LastIndex(text, "@")
	if at < 0 {
		return "", "", "", false
	}
	userinfo, hostport := text[:at], text[at+1:]
	colon := strings.Index(userinfo, ":")
	if colon < 0 {
		return "", "", "", false
	}
	if _, port, err := splitHostPortDefault(hostport, 0); err != nil || port == 0 {
		return "", "", "", false
	}
	return userinfo[:colon], userinfo[colon+1:], hostport, true
}

func parseSimpleProxyLink(link, protocol string, defaultPort int) (*egressNodeConfig, error) {
	parsed, err := url.Parse(link)
	if err != nil || parsed.Host == "" {
		return nil, fmt.Errorf("节点链接格式有误")
	}
	if parsed.User == nil {
		// Whole-link base64 form: the blob lands in Host with no
		// userinfo and no port. A real hostname never decodes to
		// user:pass@host:port, so this cannot misfire.
		if username, password, hostport, ok := parseBase64ProxyAuthority(parsed.Host); ok {
			server, port, err := splitHostPortDefault(hostport, defaultPort)
			if err != nil {
				return nil, err
			}
			config := &egressNodeConfig{Protocol: protocol, Server: server, Port: port,
				Username: username, Password: password}
			config.Name = nodeNameFromFragment(parsed, fmt.Sprintf("%s %s:%d", protocol, server, port))
			return config, nil
		}
	}
	server, port, err := splitHostPortDefault(parsed.Host, defaultPort)
	if err != nil {
		return nil, err
	}
	config := &egressNodeConfig{Protocol: protocol, Server: server, Port: port}
	if parsed.User != nil {
		config.Username = parsed.User.Username()
		config.Password, _ = parsed.User.Password()
	}
	config.Name = nodeNameFromFragment(parsed, fmt.Sprintf("%s %s:%d", protocol, server, port))
	return config, nil
}

func parseShadowsocksLink(link string) (*egressNodeConfig, error) {
	rest := strings.TrimPrefix(link, "ss://")
	name := ""
	if idx := strings.Index(rest, "#"); idx >= 0 {
		name, _ = url.PathUnescape(rest[idx+1:])
		rest = rest[:idx]
	}
	plugin := ""
	if idx := strings.Index(rest, "?"); idx >= 0 {
		query, _ := url.ParseQuery(rest[idx+1:])
		plugin = query.Get("plugin")
		rest = rest[:idx]
	}
	// Some generators emit ss://...@host:port/ with a trailing slash.
	rest = strings.TrimSuffix(rest, "/")
	var method, password, hostport string
	if at := strings.LastIndex(rest, "@"); at >= 0 {
		userinfo := rest[:at]
		hostport = rest[at+1:]
		if decoded, err := decodeBase64Loose(userinfo); err == nil && strings.Contains(string(decoded), ":") {
			parts := strings.SplitN(string(decoded), ":", 2)
			method, password = parts[0], parts[1]
		} else if unescaped, err := url.PathUnescape(userinfo); err == nil && strings.Contains(unescaped, ":") {
			parts := strings.SplitN(unescaped, ":", 2)
			method, password = parts[0], parts[1]
		} else {
			return nil, fmt.Errorf("ss 节点链接格式有误")
		}
	} else {
		// Legacy form: ss://base64(method:password@host:port)
		decoded, err := decodeBase64Loose(rest)
		if err != nil {
			return nil, fmt.Errorf("ss 节点链接格式有误")
		}
		at := strings.LastIndex(string(decoded), "@")
		if at < 0 {
			return nil, fmt.Errorf("ss 节点链接格式有误")
		}
		parts := strings.SplitN(string(decoded)[:at], ":", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("ss 节点链接格式有误")
		}
		method, password = parts[0], parts[1]
		hostport = string(decoded)[at+1:]
	}
	server, port, err := splitHostPortDefault(hostport, 8388)
	if err != nil {
		return nil, err
	}
	if method == "" || password == "" {
		return nil, fmt.Errorf("ss 节点缺少加密方式或密码")
	}
	config := &egressNodeConfig{
		Protocol: "ss", Server: server, Port: port,
		Method: strings.ToLower(method), Password: password, Plugin: plugin,
	}
	config.Name = strings.TrimSpace(name)
	if config.Name == "" {
		config.Name = fmt.Sprintf("ss %s:%d", server, port)
	}
	return config, nil
}

func parseVMessLink(link string) (*egressNodeConfig, error) {
	payload := strings.TrimSpace(strings.TrimPrefix(link, "vmess://"))
	decoded, err := decodeBase64Loose(payload)
	if err != nil {
		return nil, fmt.Errorf("vmess 节点链接格式有误")
	}
	var raw struct {
		PS   string      `json:"ps"`
		Add  string      `json:"add"`
		Port interface{} `json:"port"`
		ID   string      `json:"id"`
		AID  interface{} `json:"aid"`
		Scy  string      `json:"scy"`
		Net  string      `json:"net"`
		Type string      `json:"type"`
		Host string      `json:"host"`
		Path string      `json:"path"`
		TLS  string      `json:"tls"`
		SNI  string      `json:"sni"`
		ALPN string      `json:"alpn"`
		FP   string      `json:"fp"`
	}
	if err := json.Unmarshal(decoded, &raw); err != nil || raw.Add == "" || raw.ID == "" {
		return nil, fmt.Errorf("vmess 节点链接格式有误")
	}
	port := interfaceToInt(raw.Port, 443)
	config := &egressNodeConfig{
		Protocol: "vmess", Name: strings.TrimSpace(raw.PS), Server: raw.Add, Port: port,
		UUID: raw.ID, AlterID: interfaceToInt(raw.AID, 0), Network: normalizeEgressNetwork(raw.Net),
		Host: raw.Host, Path: raw.Path, SNI: raw.SNI, ALPN: raw.ALPN, Fingerprint: raw.FP,
	}
	if strings.EqualFold(raw.TLS, "tls") {
		config.Security = "tls"
	} else {
		config.Security = "none"
	}
	// scy is the vmess cipher (auto/aes-128-gcm/chacha20-poly1305/none).
	config.Method = strings.ToLower(strings.TrimSpace(raw.Scy))
	if config.Name == "" {
		config.Name = fmt.Sprintf("vmess %s:%d", raw.Add, port)
	}
	return config, nil
}

func interfaceToInt(value interface{}, fallback int) int {
	switch v := value.(type) {
	case float64:
		return int(v)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return int(n)
		}
	}
	return fallback
}

func normalizeEgressNetwork(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "tcp", "raw":
		return "tcp"
	case "ws", "websocket":
		return "ws"
	case "grpc":
		return "grpc"
	case "httpupgrade":
		return "httpupgrade"
	case "xhttp", "splithttp":
		return "xhttp"
	case "h2", "http":
		return "xhttp"
	default:
		return strings.ToLower(strings.TrimSpace(value))
	}
}

func applyTransportParams(config *egressNodeConfig, query url.Values) {
	config.Network = normalizeEgressNetwork(query.Get("type"))
	config.Host = query.Get("host")
	config.Path = query.Get("path")
	config.ServiceName = query.Get("serviceName")
	if config.ServiceName == "" {
		config.ServiceName = query.Get("servicename")
	}
	config.SNI = query.Get("sni")
	config.Fingerprint = query.Get("fp")
	config.ALPN = query.Get("alpn")
	config.AllowInsecure = truthyParam(query.Get("allowInsecure")) || truthyParam(query.Get("insecure"))
	config.PinnedCertSHA256 = query.Get("pcs")
	if config.PinnedCertSHA256 == "" {
		config.PinnedCertSHA256 = query.Get("pinnedPeerCertSha256")
	}
	config.VerifyCertName = query.Get("vcn")
	if config.VerifyCertName == "" {
		config.VerifyCertName = query.Get("verifyPeerCertByName")
	}
}

func parseVLESSLink(link string) (*egressNodeConfig, error) {
	parsed, err := url.Parse(link)
	if err != nil || parsed.Host == "" || parsed.User == nil || parsed.User.Username() == "" {
		return nil, fmt.Errorf("vless 节点链接格式有误")
	}
	server, port, err := splitHostPortDefault(parsed.Host, 443)
	if err != nil {
		return nil, err
	}
	query := parsed.Query()
	config := &egressNodeConfig{
		Protocol: "vless", Server: server, Port: port,
		UUID: parsed.User.Username(), Flow: query.Get("flow"),
		Security: strings.ToLower(query.Get("security")),
	}
	if config.Security == "" {
		config.Security = "none"
	}
	applyTransportParams(config, query)
	config.PublicKey = query.Get("pbk")
	config.ShortID = query.Get("sid")
	config.Name = nodeNameFromFragment(parsed, fmt.Sprintf("vless %s:%d", server, port))
	return config, nil
}

func parseTrojanLink(link string) (*egressNodeConfig, error) {
	parsed, err := url.Parse(link)
	if err != nil || parsed.Host == "" || parsed.User == nil || parsed.User.Username() == "" {
		return nil, fmt.Errorf("trojan 节点链接格式有误")
	}
	server, port, err := splitHostPortDefault(parsed.Host, 443)
	if err != nil {
		return nil, err
	}
	password := parsed.User.Username()
	if extra, ok := parsed.User.Password(); ok {
		password += ":" + extra
	}
	if unescaped, err := url.PathUnescape(password); err == nil {
		password = unescaped
	}
	query := parsed.Query()
	config := &egressNodeConfig{
		Protocol: "trojan", Server: server, Port: port,
		Password: password, Security: "tls",
	}
	applyTransportParams(config, query)
	if security := strings.ToLower(query.Get("security")); security != "" {
		config.Security = security
	}
	config.Name = nodeNameFromFragment(parsed, fmt.Sprintf("trojan %s:%d", server, port))
	return config, nil
}

func parseHysteria2Link(link string) (*egressNodeConfig, error) {
	parsed, err := url.Parse(link)
	if err != nil || parsed.Host == "" || parsed.User == nil || parsed.User.Username() == "" {
		return nil, fmt.Errorf("hysteria2 节点链接格式有误")
	}
	// Port hopping forms (host:20000-40000) dial the first port.
	hostport := parsed.Host
	if idx := strings.Index(hostport, "-"); idx > 0 && !strings.Contains(hostport, "]") {
		hostport = hostport[:idx]
	}
	server, port, err := splitHostPortDefault(hostport, 443)
	if err != nil {
		return nil, err
	}
	password := parsed.User.Username()
	if extra, ok := parsed.User.Password(); ok {
		password += ":" + extra
	}
	if unescaped, err := url.PathUnescape(password); err == nil {
		password = unescaped
	}
	query := parsed.Query()
	config := &egressNodeConfig{
		Protocol: "hysteria2", Server: server, Port: port,
		Password: password, Security: "tls", Network: "hysteria",
		SNI: query.Get("sni"), AllowInsecure: truthyParam(query.Get("insecure")),
		Obfs: strings.ToLower(query.Get("obfs")), ObfsPassword: query.Get("obfs-password"),
		PinnedCertSHA256: query.Get("pinSHA256"),
	}
	if config.PinnedCertSHA256 == "" {
		config.PinnedCertSHA256 = query.Get("pcs")
	}
	config.Name = nodeNameFromFragment(parsed, fmt.Sprintf("hysteria2 %s:%d", server, port))
	return config, nil
}

// parseEgressNodeList parses pasted text: one link per line, or a whole
// base64 blob (subscription style).
func parseEgressNodeList(text string) ([]*egressNodeConfig, []string, error) {
	configs, failures, _, err := parseEgressNodeListDetailed(text)
	return configs, failures, err
}

// parseEgressNodeListDetailed additionally reports how many non-node
// entries (DIRECT/REJECT/groups/...) were skipped during Clash import.
func parseEgressNodeListDetailed(text string) ([]*egressNodeConfig, []string, int, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil, 0, fmt.Errorf("没有可导入的内容")
	}
	if strings.Contains(text, "proxies:") || strings.Contains(text, "proxy-providers:") {
		return parseClashProxies(text)
	}
	lines := splitNodeLines(text)
	if len(lines) == 1 && !strings.Contains(lines[0], "://") {
		if decoded, err := decodeBase64Loose(lines[0]); err == nil {
			lines = splitNodeLines(string(decoded))
		}
	}
	var configs []*egressNodeConfig
	var failures []string
	for _, line := range lines {
		config, err := parseEgressNodeLink(line)
		if err != nil {
			failures = append(failures, err.Error())
			continue
		}
		configs = append(configs, config)
	}
	if len(configs) == 0 {
		if len(failures) > 0 {
			return nil, failures, 0, fmt.Errorf("没有解析成功的节点：%s", failures[0])
		}
		return nil, failures, 0, fmt.Errorf("没有解析成功的节点")
	}
	return configs, failures, 0, nil
}

func splitNodeLines(text string) []string {
	var lines []string
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return lines
}

// parseClashProxies parses a Clash/mihomo YAML subscription with a real
// YAML parser, so block and flow style, quoted values, anchors/merge keys
// and nested ws-opts/grpc-opts/reality-opts all work, and a proxy-groups
// section (which also contains a proxies: key listing node names) before
// the top-level proxies: section no longer shadows the real nodes.
// Non-node entries (DIRECT/REJECT/groups/...) are skipped and counted
// instead of failing the whole import. If the document is not valid YAML,
// a tolerant line parser is tried as a fallback.
func parseClashProxies(text string) ([]*egressNodeConfig, []string, int, error) {
	var doc map[string]interface{}
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil || doc == nil {
		return parseClashProxiesTolerant(text)
	}
	var entries []interface{}
	if list, ok := doc["proxies"].([]interface{}); ok {
		entries = append(entries, list...)
	}
	// proxy-providers with an inline payload carry their own proxies list.
	if providers, ok := doc["proxy-providers"].(map[string]interface{}); ok {
		for _, raw := range providers {
			provider, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			payload, ok := provider["payload"].(map[string]interface{})
			if !ok {
				continue
			}
			if list, ok := payload["proxies"].([]interface{}); ok {
				entries = append(entries, list...)
			}
		}
	}
	if len(entries) == 0 {
		return parseClashProxiesTolerant(text)
	}
	var configs []*egressNodeConfig
	var failures []string
	ignored := 0
	for _, entry := range entries {
		node, ok := entry.(map[string]interface{})
		if !ok {
			ignored++
			continue
		}
		block := map[string]string{}
		flattenClashValue(block, "", node)
		if isClashNonNode(block["type"]) {
			ignored++
			continue
		}
		config, err := clashBlockToConfig(block)
		if err != nil {
			failures = append(failures, err.Error())
			continue
		}
		configs = append(configs, config)
	}
	if len(configs) == 0 {
		if len(failures) > 0 {
			return nil, failures, ignored, fmt.Errorf("订阅里没有可用的节点：%s", failures[0])
		}
		return nil, failures, ignored, fmt.Errorf("订阅里没有可用的节点")
	}
	return configs, failures, ignored, nil
}

func isClashNonNode(typ string) bool {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "", "direct", "reject", "reject-drop", "pass", "compatible", "dns", "select", "url-test", "fallback", "load-balance", "relay":
		return true
	}
	return false
}

// flattenClashValue flattens nested YAML maps into dot keys
// (ws-opts.headers.Host) and joins scalar lists with commas (alpn).
func flattenClashValue(out map[string]string, prefix string, value interface{}) {
	switch v := value.(type) {
	case map[string]interface{}:
		for key, child := range v {
			name := key
			if prefix != "" {
				name = prefix + "." + key
			}
			flattenClashValue(out, name, child)
		}
	case []interface{}:
		parts := make([]string, 0, len(v))
		for _, child := range v {
			switch child.(type) {
			case map[string]interface{}, []interface{}:
				// Nested structures inside lists carry no node fields.
			default:
				parts = append(parts, clashScalar(child))
			}
		}
		if prefix != "" && len(parts) > 0 {
			out[prefix] = strings.Join(parts, ",")
		}
	default:
		if prefix != "" {
			out[prefix] = clashScalar(value)
		}
	}
}

func clashScalar(value interface{}) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case bool:
		if v {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprintf("%v", v)
	}
}

// parseClashProxiesTolerant is a tolerant line parser for the proxies: section of a
// Clash/mihomo YAML subscription. It handles the common scalar fields and
// one level of ws-opts/grpc-opts/reality-opts nesting; anything it cannot
// map is reported as a failed entry rather than silently mangled.
func parseClashProxiesTolerant(text string) ([]*egressNodeConfig, []string, int, error) {
	var blocks []map[string]string
	var current map[string]string
	type clashSection struct {
		indent int
		key    string
	}
	var sections []clashSection
	inProxies := false
	proxiesIndent := -1
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimRight(rawLine, " \t\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if !inProxies {
			if indent == 0 && strings.HasPrefix(trimmed, "proxies:") {
				inProxies = true
				proxiesIndent = indent
			}
			continue
		}
		if indent <= proxiesIndent && !strings.HasPrefix(trimmed, "-") {
			break
		}
		if strings.HasPrefix(trimmed, "- ") || trimmed == "-" {
			current = map[string]string{}
			blocks = append(blocks, current)
			sections = nil
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))
			if trimmed == "" {
				continue
			}
			// Inline flow style: - {name: x, type: ss, ...}
			if strings.HasPrefix(trimmed, "{") {
				for key, value := range parseClashFlowMap(trimmed) {
					current[key] = value
				}
				continue
			}
			indent += 2
		}
		if current == nil {
			continue
		}
		key, value, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		for len(sections) > 0 && sections[len(sections)-1].indent >= indent {
			sections = sections[:len(sections)-1]
		}
		if value == "" {
			sections = append(sections, clashSection{indent: indent, key: key})
			continue
		}
		prefix := ""
		for _, section := range sections {
			prefix += section.key + "."
		}
		current[prefix+key] = value
	}
	if len(blocks) == 0 {
		return nil, nil, 0, fmt.Errorf("订阅里没有找到 proxies 节点")
	}
	var configs []*egressNodeConfig
	var failures []string
	for _, block := range blocks {
		config, err := clashBlockToConfig(block)
		if err != nil {
			failures = append(failures, err.Error())
			continue
		}
		configs = append(configs, config)
	}
	if len(configs) == 0 {
		return nil, failures, 0, fmt.Errorf("订阅里没有可用的节点：%s", failures[0])
	}
	return configs, failures, 0, nil
}

func parseClashFlowMap(value string) map[string]string {
	out := map[string]string{}
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "{")
	value = strings.TrimSuffix(value, "}")
	for _, part := range splitClashFlowParts(value) {
		key, val, ok := strings.Cut(part, ":")
		if !ok {
			continue
		}
		key = strings.Trim(strings.TrimSpace(key), `"'`)
		val = strings.TrimSpace(val)
		if strings.HasPrefix(val, "{") {
			for subKey, subVal := range parseClashFlowMap(val) {
				out[key+"."+subKey] = subVal
			}
			continue
		}
		out[key] = strings.Trim(val, `"'`)
	}
	return out
}

// splitClashFlowParts splits a YAML flow mapping body on top-level commas,
// respecting nested braces/brackets and quotes.
func splitClashFlowParts(value string) []string {
	var parts []string
	depth := 0
	var quote rune
	start := 0
	for i, r := range value {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case r == '{' || r == '[':
			depth++
		case r == '}' || r == ']':
			depth--
		case r == ',' && depth == 0:
			parts = append(parts, value[start:i])
			start = i + 1
		}
	}
	parts = append(parts, value[start:])
	return parts
}

func firstClashValue(block map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(block[key]); value != "" {
			return value
		}
	}
	return ""
}

func clashBlockToConfig(block map[string]string) (*egressNodeConfig, error) {
	typ := strings.ToLower(strings.TrimSpace(block["type"]))
	server := strings.TrimSpace(block["server"])
	portText := strings.TrimSpace(block["port"])
	if portText == "" {
		// hysteria2 port hopping: ports: 20000-40000 dials the first port.
		portText = strings.Split(strings.TrimSpace(block["ports"]), "-")[0]
	}
	port, _ := strconv.Atoi(portText)
	if server == "" || port < 1 || port > 65535 {
		return nil, fmt.Errorf("Clash 节点缺少 server/port")
	}
	config := &egressNodeConfig{
		Name: block["name"], Server: server, Port: port,
		Username: block["username"], Password: block["password"],
		UUID: block["uuid"], Network: normalizeEgressNetwork(block["network"]),
		SNI: block["sni"], AllowInsecure: truthyParam(block["skip-cert-verify"]),
		Fingerprint: block["client-fingerprint"], Flow: block["flow"],
		Host:        firstClashValue(block, "ws-opts.headers.Host", "ws-opts.headers.host", "httpupgrade-opts.headers.Host", "httpupgrade-opts.headers.host", "xhttp-opts.headers.Host", "xhttp-opts.headers.host", "h2-opts.host"),
		Path:        firstClashValue(block, "ws-opts.path", "httpupgrade-opts.path", "xhttp-opts.path", "h2-opts.path"),
		ALPN:        block["alpn"],
		ServiceName: block["grpc-opts.grpc-service-name"],
		PublicKey:   block["reality-opts.public-key"], ShortID: block["reality-opts.short-id"],
		Obfs: strings.ToLower(block["obfs"]), ObfsPassword: block["obfs-password"],
	}
	if config.SNI == "" {
		config.SNI = block["servername"]
	}
	if config.Path == "" {
		config.Path = block["ws-path"]
	}
	if config.Host == "" {
		config.Host = block["ws-headers.Host"]
	}
	if config.Fingerprint == "" {
		config.Fingerprint = block["fingerprint"]
	}
	if config.Network == "tcp" && block["httpupgrade-opts.path"] != "" {
		config.Network = "httpupgrade"
	}
	if config.Network == "tcp" && block["xhttp-opts.path"] != "" {
		config.Network = "xhttp"
	}
	switch typ {
	case "socks5", "socks":
		config.Protocol = "socks5"
	case "http":
		config.Protocol = "http"
		if truthyParam(block["tls"]) {
			config.Protocol = "https"
		}
	case "ss", "shadowsocks":
		config.Protocol = "ss"
		config.Method = strings.ToLower(block["cipher"])
		config.Plugin = block["plugin"]
		if mode := block["plugin-opts.mode"]; mode != "" && config.Plugin != "" {
			config.Plugin += ";mode=" + mode
			if host := block["plugin-opts.host"]; host != "" {
				config.Plugin += ";host=" + host
			}
			if path := block["plugin-opts.path"]; path != "" {
				config.Plugin += ";path=" + path
			}
		}
	case "vmess":
		config.Protocol = "vmess"
		config.AlterID, _ = strconv.Atoi(firstClashValue(block, "alterId", "alter-id"))
		config.Method = strings.ToLower(block["cipher"])
		if truthyParam(block["tls"]) {
			config.Security = "tls"
		} else {
			config.Security = "none"
		}
	case "vless":
		config.Protocol = "vless"
		if config.PublicKey != "" {
			config.Security = "reality"
		} else if truthyParam(block["tls"]) {
			config.Security = "tls"
		} else {
			config.Security = "none"
		}
	case "trojan":
		config.Protocol = "trojan"
		config.Security = "tls"
	case "hysteria2", "hy2":
		config.Protocol = "hysteria2"
		config.Security = "tls"
		config.Network = "hysteria"
		if config.Password == "" {
			config.Password = block["auth"]
		}
	default:
		return nil, fmt.Errorf("不支持的 Clash 节点类型 %q", typ)
	}
	if config.Name == "" {
		config.Name = fmt.Sprintf("%s %s:%d", config.Protocol, server, port)
	}
	return config, nil
}

// importEgressNodeConfigs inserts parsed configs, skipping exact duplicates
// (same protocol/server/port/name already stored).
func (a *App) importEgressNodeConfigs(configs []*egressNodeConfig, source string) (imported, skipped int, err error) {
	existing, err := a.db.listEgressNodes()
	if err != nil {
		return 0, 0, err
	}
	seen := map[string]bool{}
	for _, node := range existing {
		seen[fmt.Sprintf("%s|%s|%d|%s", node.Protocol, node.Server, node.Port, node.Name)] = true
	}
	for _, config := range configs {
		key := fmt.Sprintf("%s|%s|%d|%s", config.Protocol, config.Server, config.Port, config.Name)
		if seen[key] {
			skipped++
			continue
		}
		seen[key] = true
		encoded, err := json.Marshal(config)
		if err != nil {
			return imported, skipped, err
		}
		if _, err := a.db.db.Exec(
			"INSERT INTO egress_nodes (name, protocol, server, port, link, config_json, enabled, source) VALUES (?,?,?,?,?,?,1,?)",
			config.Name, config.Protocol, config.Server, config.Port, "", string(encoded), source,
		); err != nil {
			return imported, skipped, err
		}
		imported++
	}
	return imported, skipped, nil
}

func (a *App) handleEgressNodeImport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if err := decodeJSONBodyLimit(w, r, &req, 4<<20); err != nil {
		a.jsonErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	configs, failures, ignored, err := parseEgressNodeListDetailed(req.Text)
	if err != nil {
		a.jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	imported, skipped, err := a.importEgressNodeConfigs(configs, "manual")
	if err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	overview, err := a.egressOverview()
	if err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	overview["imported"] = imported
	overview["skipped"] = skipped
	overview["failed"] = len(failures)
	overview["ignored"] = ignored
	a.jsonOK(w, overview)
}

// Legacy endpoint: import into the first subscription (creating it when
// none exists), updating its stored link.
func (a *App) handleEgressNodeSubscription(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		a.jsonErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	subscriptionURL := strings.TrimSpace(req.URL)
	parsed, err := url.Parse(subscriptionURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		a.jsonErr(w, http.StatusBadRequest, "订阅地址必须是 http/https 完整地址")
		return
	}
	subs, err := a.db.listEgressSubscriptions()
	if err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var id int64
	if len(subs) == 0 {
		res, err := a.db.db.Exec("INSERT INTO egress_subscriptions (name, url) VALUES ('机场订阅',?)", subscriptionURL)
		if err != nil {
			a.jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		id, _ = res.LastInsertId()
	} else {
		id = subs[0].ID
		if _, err := a.db.db.Exec("UPDATE egress_subscriptions SET url=?, updated_at=CURRENT_TIMESTAMP WHERE id=?", subscriptionURL, id); err != nil {
			a.jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	imported, updated, removed, err := a.refreshEgressSubscriptionByID(r.Context(), id)
	if err != nil {
		a.jsonErr(w, http.StatusBadGateway, err.Error())
		return
	}
	a.egressSubscriptionOverview(w, map[string]interface{}{
		"imported": imported, "skipped": updated, "removed": removed,
	})
}

// repairBase64ProxyNodes fixes socks5/http nodes imported before the
// whole-link base64 form was understood: their server field holds the
// base64 blob itself. Idempotent; runs inside the migration.
func repairBase64ProxyNodes(ctx context.Context, conn *sql.Conn) error {
	rows, err := conn.QueryContext(ctx,
		"SELECT id, name, protocol, server, config_json FROM egress_nodes WHERE protocol IN ('socks5','http','https')")
	if err != nil {
		return err
	}
	type broken struct {
		id     int64
		config egressNodeConfig
	}
	var fixes []broken
	for rows.Next() {
		var id int64
		var name, protocol, server, configJSON string
		if err := rows.Scan(&id, &name, &protocol, &server, &configJSON); err != nil {
			rows.Close()
			return err
		}
		username, password, hostport, ok := parseBase64ProxyAuthority(server)
		if !ok {
			continue
		}
		host, port, err := splitHostPortDefault(hostport, 0)
		if err != nil || port == 0 {
			continue
		}
		var config egressNodeConfig
		_ = json.Unmarshal([]byte(configJSON), &config)
		config.Protocol = protocol
		config.Server = host
		config.Port = port
		config.Username = username
		config.Password = password
		if strings.Contains(name, server) {
			config.Name = fmt.Sprintf("%s %s:%d", protocol, host, port)
		} else {
			config.Name = name
		}
		fixes = append(fixes, broken{id: id, config: config})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, fix := range fixes {
		encoded, err := json.Marshal(fix.config)
		if err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx,
			"UPDATE egress_nodes SET name=?, server=?, port=?, config_json=?, updated_at=CURRENT_TIMESTAMP WHERE id=?",
			fix.config.Name, fix.config.Server, fix.config.Port, string(encoded), fix.id); err != nil {
			return err
		}
	}
	return nil
}
