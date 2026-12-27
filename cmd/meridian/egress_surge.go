package main

// Surge / Loon / Quantumult X style node lines, e.g.
//
//	vless=example.com:443, method=none, password=<uuid>, obfs=over-tls,
//	  obfs-host=cdn.example.com, tls-verification=false, udp-relay=true
//	My Node = vless, example.com, 443, username=<uuid>, tls=true, sni=example.com
//	My Node=trojan,example.com,443,"password",over-tls=true,sni=example.com
//
// Credentials are never echoed in errors or logs.

import (
	"fmt"
	"strconv"
	"strings"
)

var surgeProtocols = map[string]string{
	"vless": "vless", "vmess": "vmess", "trojan": "trojan",
	"ss": "ss", "shadowsocks": "ss",
	"hysteria2": "hysteria2", "hy2": "hysteria2",
	"socks5": "socks5", "socks": "socks5",
	"http": "http", "https": "https",
}

// splitSurgeFields splits on commas that are not inside quotes.
func splitSurgeFields(line string) []string {
	var fields []string
	var current strings.Builder
	inQuote := false
	for _, r := range line {
		switch {
		case r == '"':
			inQuote = !inQuote
			current.WriteRune(r)
		case r == ',' && !inQuote:
			fields = append(fields, strings.TrimSpace(current.String()))
			current.Reset()
		default:
			current.WriteRune(r)
		}
	}
	if tail := strings.TrimSpace(current.String()); tail != "" {
		fields = append(fields, tail)
	}
	return fields
}

func unquoteSurge(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		if unquoted, err := strconv.Unquote(value); err == nil {
			return unquoted
		}
		return value[1 : len(value)-1]
	}
	return value
}

func surgeBool(params map[string]string, keys ...string) (bool, bool) {
	for _, key := range keys {
		if value, ok := params[key]; ok {
			return truthyParam(value), true
		}
	}
	return false, false
}

// parseSurgeNodeLine parses one Surge/Loon/Quantumult X node line. It
// returns ok=false when the line is not in that family at all.
func parseSurgeNodeLine(line string) (*egressNodeConfig, bool, error) {
	fields := splitSurgeFields(strings.TrimSpace(line))
	if len(fields) < 2 {
		return nil, false, nil
	}
	name := ""
	protocol := ""
	var positional []string
	params := map[string]string{}

	first := fields[0]
	if key, value, hasEq := strings.Cut(first, "="); hasEq {
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		if proto, isProto := surgeProtocols[key]; isProto {
			// Quantumult X: vless=host:port, method=none, password=...
			protocol = proto
			positional = append(positional, value)
		} else if proto, isProto := surgeProtocols[strings.ToLower(value)]; isProto && len(fields) > 1 {
			// Loon: Name=vless,host,port,...
			name = strings.TrimSpace(first[:strings.Index(first, "=")])
			protocol = proto
		} else {
			return nil, false, nil
		}
	} else {
		return nil, false, nil
	}
	// Surge: Name = vless, host, port, username=... arrives as
	// fields[0]="Name = vless" handled above via value=protocol.

	for _, field := range fields[1:] {
		if key, value, hasEq := strings.Cut(field, "="); hasEq {
			k := strings.ToLower(strings.TrimSpace(key))
			// A positional host/port never contains '='; ws-headers may
			// contain ':' but still key=value shaped.
			params[k] = unquoteSurge(value)
			continue
		}
		positional = append(positional, unquoteSurge(field))
	}

	config := &egressNodeConfig{Protocol: protocol, Name: name}
	// Positional host/port (Surge/Loon) or host:port (Quantumult X).
	if len(positional) == 0 {
		return nil, true, fmt.Errorf("%s 节点缺少服务器地址", protocol)
	}
	if len(positional) >= 2 {
		if port, err := strconv.Atoi(positional[1]); err == nil && port >= 1 && port <= 65535 {
			config.Server, config.Port = strings.Trim(positional[0], "[]"), port
			positional = positional[2:]
		}
	}
	if config.Server == "" {
		server, port, err := splitHostPortDefault(positional[0], 443)
		if err != nil {
			return nil, true, err
		}
		config.Server, config.Port = server, port
		positional = positional[1:]
	}
	// Remaining positional values are credentials in Loon order:
	// ss method,password / trojan password / vless-vmess uuid /
	// socks5 username,password.
	switch protocol {
	case "ss":
		if len(positional) >= 2 {
			config.Method, config.Password = strings.ToLower(positional[0]), positional[1]
		} else if len(positional) == 1 {
			config.Password = positional[0]
		}
	case "vless", "vmess":
		if len(positional) >= 1 {
			config.UUID = positional[0]
		}
	case "trojan", "hysteria2":
		if len(positional) >= 1 {
			config.Password = positional[0]
		}
	case "socks5", "http", "https":
		if len(positional) >= 1 {
			config.Username = positional[0]
		}
		if len(positional) >= 2 {
			config.Password = positional[1]
		}
	}

	// Named params (all three dialects).
	if v := params["password"]; v != "" {
		if protocol == "vless" || protocol == "vmess" {
			config.UUID = v
		} else {
			config.Password = v
		}
	}
	if v := params["username"]; v != "" {
		if protocol == "vless" || protocol == "vmess" {
			config.UUID = v
		} else {
			config.Username = v
		}
	}
	if v := params["uuid"]; v != "" {
		config.UUID = v
	}
	if v := params["auth"]; v != "" && config.Password == "" {
		config.Password = v
	}
	if v := strings.ToLower(params["method"]); v != "" {
		config.Method = v
	}
	if v := strings.ToLower(params["cipher"]); v != "" {
		config.Method = v
	}
	if v := params["tag"]; v != "" && config.Name == "" {
		config.Name = v
	}
	if v := params["remark"]; v != "" && config.Name == "" {
		config.Name = v
	}
	config.SNI = firstNonEmpty(params["sni"], params["servername"], params["peer"], params["tls-host"])
	config.Host = firstNonEmpty(params["host"], params["obfs-host"], params["ws-host"])
	config.Path = firstNonEmpty(params["path"], params["ws-path"], params["obfs-uri"])
	if headers := params["ws-headers"]; headers != "" && config.Host == "" {
		for _, part := range strings.Split(headers, "|") {
			if k, v, ok := strings.Cut(part, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Host") {
				config.Host = strings.TrimSpace(v)
			}
		}
	}
	config.Flow = params["flow"]
	config.Fingerprint = firstNonEmpty(params["fingerprint"], params["client-fingerprint"])
	config.PublicKey = firstNonEmpty(params["public-key"], params["pbk"], params["reality-public-key"])
	config.ShortID = firstNonEmpty(params["short-id"], params["sid"], params["reality-short-id"])
	if v := params["alterid"]; v != "" {
		config.AlterID, _ = strconv.Atoi(v)
	}
	if v := params["aid"]; v != "" {
		config.AlterID, _ = strconv.Atoi(v)
	}
	if verify, present := surgeBool(params, "tls-verification", "tls-verify"); present && !verify {
		config.AllowInsecure = true
	}
	if skip, present := surgeBool(params, "skip-cert-verify", "allow-insecure", "insecure"); present && skip {
		config.AllowInsecure = true
	}

	// Transport / security from obfs + tls flags.
	obfs := strings.ToLower(firstNonEmpty(params["obfs"], params["transport"], params["network"], params["type"]))
	tlsOn, tlsPresent := surgeBool(params, "tls", "over-tls", "tls-enable")
	switch obfs {
	case "over-tls", "tls":
		config.Security = "tls"
		config.Network = "tcp"
	case "ws", "websocket":
		config.Network = "ws"
		if tlsOn {
			config.Security = "tls"
		}
	case "wss":
		config.Network = "ws"
		config.Security = "tls"
	case "grpc":
		config.Network = "grpc"
		config.ServiceName = firstNonEmpty(params["service-name"], params["grpc-service-name"], config.Path)
		config.Path = ""
		if tlsOn {
			config.Security = "tls"
		}
	case "http", "https":
		// ss simple-obfs style.
		if protocol == "ss" {
			config.Plugin = "obfs-local;obfs=" + obfs
			if config.Host != "" {
				config.Plugin += ";obfs-host=" + config.Host
			}
		} else {
			config.Network = "tcp"
			if obfs == "https" {
				config.Security = "tls"
			}
		}
	case "salamander":
		config.Obfs = "salamander"
		config.ObfsPassword = firstNonEmpty(params["obfs-password"], params["salamander-password"])
	case "", "tcp", "none", "raw":
		config.Network = "tcp"
	default:
		config.Network = normalizeEgressNetwork(obfs)
	}
	if tlsPresent && tlsOn && config.Security == "" {
		config.Security = "tls"
	}
	if config.PublicKey != "" {
		config.Security = "reality"
	}
	switch protocol {
	case "trojan", "hysteria2":
		config.Security = "tls"
		if protocol == "hysteria2" {
			config.Network = "hysteria"
			if v := params["obfs-password"]; v != "" && config.Obfs == "" {
				config.Obfs, config.ObfsPassword = "salamander", v
			}
		}
	case "vless", "vmess":
		if config.Security == "" {
			config.Security = "none"
		}
		if config.SNI == "" && config.Security == "tls" {
			config.SNI = config.Host
		}
	}
	if config.Network == "" {
		config.Network = "tcp"
	}

	// Validate credentials per protocol.
	switch protocol {
	case "vless", "vmess":
		if config.UUID == "" {
			return nil, true, fmt.Errorf("%s 节点缺少 UUID", protocol)
		}
	case "ss":
		if config.Method == "" || config.Password == "" {
			return nil, true, fmt.Errorf("ss 节点缺少加密方式或密码")
		}
	case "trojan", "hysteria2":
		if config.Password == "" {
			return nil, true, fmt.Errorf("%s 节点缺少密码", protocol)
		}
	}
	if config.Name == "" {
		config.Name = fmt.Sprintf("%s %s:%d", protocol, config.Server, config.Port)
	}
	return config, true, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
