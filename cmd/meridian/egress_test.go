package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEgressRouteTemplateResolve(t *testing.T) {
	template, err := validateEgressRouteTemplate("https://proxy.example.com/{suffix}/")
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	base, err := resolveEgressRouteBase(template, "/fy", "")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	got := egressRouteRequestURL(base, "/emby/System/Info/Public").String()
	if got != "https://proxy.example.com/fy/emby/System/Info/Public" {
		t.Fatalf("route URL = %s", got)
	}
	// Host/port sites have no suffix: a {suffix} template must be rejected
	// instead of collapsing to the route root (which 404s on the worker).
	if _, err = resolveEgressRouteBase(template, "", ""); err == nil {
		t.Fatal("empty suffix with {suffix} template accepted")
	}
	// Fixed-path template works for host sites.
	base, err = resolveEgressRouteBase("https://proxy.example.com/sntp", "", "")
	if err != nil {
		t.Fatalf("resolve fixed path: %v", err)
	}
	if got := egressRouteRequestURL(base, "/emby/System/Info/Public").String(); got != "https://proxy.example.com/sntp/emby/System/Info/Public" {
		t.Fatalf("fixed route URL = %s", got)
	}
	// Prefix line: {upstream} expands to the site target origin, keeping
	// the embedded "//" intact, request path appended after it.
	prefix, err := validateEgressRouteTemplate("https://proxy.example.com/{upstream}")
	if err != nil {
		t.Fatalf("validate prefix: %v", err)
	}
	base, err = resolveEgressRouteBase(prefix, "", "https://upstream.example.com:8443/emby")
	if err != nil {
		t.Fatalf("resolve prefix: %v", err)
	}
	if got := egressRouteRequestURL(base, "/emby/System/Info/Public").String(); got != "https://proxy.example.com/https://upstream.example.com:8443/emby/System/Info/Public" {
		t.Fatalf("prefix route URL = %s", got)
	}
	if _, err = resolveEgressRouteBase(prefix, "", ""); err == nil {
		t.Fatal("prefix template without target accepted")
	}
	for _, bad := range []string{"", "proxy.example.com", "ftp://proxy.example.com", "https://user:pass@proxy.example.com", "https://proxy.example.com/?x=1", "https://{suffix}.example.com", "https://proxy.example.com/{suffix}/{suffix}", "https://proxy.example.com/{host}", "https://proxy.example.com/{upstream}/{upstream}", "https://proxy.example.com/{suffix}/{upstream}", "https://{upstream}.example.com"} {
		if _, err := validateEgressRouteTemplate(bad); err == nil {
			t.Fatalf("template %q accepted", bad)
		}
	}
}

func TestParseEgressNodeLinks(t *testing.T) {
	vmessJSON := `{"v":"2","ps":"VM 节点","add":"vm.example.com","port":"443","id":"11111111-2222-3333-4444-555555555555","aid":"0","scy":"auto","net":"ws","host":"cdn.example.com","path":"/ws","tls":"tls","sni":"vm.example.com"}`
	cases := []struct {
		link     string
		protocol string
		server   string
		port     int
		name     string
	}{
		{"socks5://user:pass@socks.example.com:1080#Socks 节点", "socks5", "socks.example.com", 1080, "Socks 节点"},
		{"http://proxy.example.com:8080#HTTP", "http", "proxy.example.com", 8080, "HTTP"},
		{"https://user:pass@proxy.example.com:8443#HTTPS", "https", "proxy.example.com", 8443, "HTTPS"},
		{"ss://" + base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:secret")) + "@ss.example.com:8388#SS 节点", "ss", "ss.example.com", 8388, "SS 节点"},
		{"ss://" + base64.StdEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:secret@ss2.example.com:443")) + "#SS2", "ss", "ss2.example.com", 443, "SS2"},
		{"vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessJSON)), "vmess", "vm.example.com", 443, "VM 节点"},
		{"vless://11111111-2222-3333-4444-555555555555@vless.example.com:443?encryption=none&security=reality&sni=www.example.com&fp=chrome&pbk=PUBLICKEY&sid=abcd&type=tcp&flow=xtls-rprx-vision#VLESS", "vless", "vless.example.com", 443, "VLESS"},
		{"trojan://secret@trojan.example.com:443?sni=trojan.example.com&type=ws&host=cdn.example.com&path=/ws#Trojan", "trojan", "trojan.example.com", 443, "Trojan"},
		{"hysteria2://secret@hy2.example.com:443?sni=hy2.example.com&obfs=salamander&obfs-password=obfspw#HY2", "hysteria2", "hy2.example.com", 443, "HY2"},
		{"hy2://secret@hy2.example.com#HY2B", "hysteria2", "hy2.example.com", 443, "HY2B"},
	}
	for _, tc := range cases {
		config, err := parseEgressNodeLink(tc.link)
		if err != nil {
			t.Fatalf("parse %s: %v", tc.protocol, err)
		}
		if config.Protocol != tc.protocol || config.Server != tc.server || config.Port != tc.port || config.Name != tc.name {
			t.Fatalf("parse %s = %+v", tc.protocol, config)
		}
	}
	vless, err := parseEgressNodeLink(cases[6].link)
	if err != nil || vless.Security != "reality" || vless.PublicKey != "PUBLICKEY" || vless.Flow != "xtls-rprx-vision" {
		t.Fatalf("vless reality fields = %+v err=%v", vless, err)
	}
	if _, err := parseEgressNodeLink("tuic://secret@example.com:443#x"); err == nil {
		t.Fatal("unsupported protocol accepted")
	}
}

func TestParseEgressSubscriptionAndClash(t *testing.T) {
	links := "socks5://127.0.0.1:1080#A\nss://" + base64.StdEncoding.EncodeToString([]byte("aes-128-gcm:pw")) + "@ss.example.com:8388#B\n"
	configs, failures, err := parseEgressNodeList(base64.StdEncoding.EncodeToString([]byte(links)))
	if err != nil || len(configs) != 2 || len(failures) != 0 {
		t.Fatalf("base64 subscription: configs=%d failures=%v err=%v", len(configs), failures, err)
	}
	clash := "proxies:\n  - name: Clash SS\n    type: ss\n    server: ss.example.com\n    port: 8388\n    cipher: aes-256-gcm\n    password: secret\n  - name: Clash VLESS\n    type: vless\n    server: vless.example.com\n    port: 443\n    uuid: 11111111-2222-3333-4444-555555555555\n    network: ws\n    tls: true\n    servername: vless.example.com\n    ws-opts:\n      path: /ws\n      headers:\n        Host: cdn.example.com\nproxy-groups:\n  - name: Auto\n"
	configs, failures, err = parseEgressNodeList(clash)
	if err != nil || len(configs) != 2 {
		t.Fatalf("clash: configs=%d failures=%v err=%v", len(configs), failures, err)
	}
	if configs[1].Network != "ws" || configs[1].Host != "cdn.example.com" || configs[1].Path != "/ws" || configs[1].Security != "tls" {
		t.Fatalf("clash vless = %+v", configs[1])
	}
}

// startTestSocks5 runs a minimal SOCKS5 server that forwards to the real
// target, optionally requiring username/password auth.
func startTestSocks5(t *testing.T, username, password string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("socks listen: %v", err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveTestSocks5(conn, username, password)
		}
	}()
	return listener.Addr().String()
}

func serveTestSocks5(conn net.Conn, username, password string) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	header := make([]byte, 2)
	if _, err := io.ReadFull(conn, header); err != nil {
		return
	}
	methods := make([]byte, int(header[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	if username != "" {
		conn.Write([]byte{0x05, 0x02})
		authHeader := make([]byte, 2)
		if _, err := io.ReadFull(conn, authHeader); err != nil {
			return
		}
		user := make([]byte, int(authHeader[1]))
		if _, err := io.ReadFull(conn, user); err != nil {
			return
		}
		passLen := make([]byte, 1)
		if _, err := io.ReadFull(conn, passLen); err != nil {
			return
		}
		pass := make([]byte, int(passLen[0]))
		if _, err := io.ReadFull(conn, pass); err != nil {
			return
		}
		if string(user) != username || string(pass) != password {
			conn.Write([]byte{0x01, 0x01})
			return
		}
		conn.Write([]byte{0x01, 0x00})
	} else {
		conn.Write([]byte{0x05, 0x00})
	}
	request := make([]byte, 4)
	if _, err := io.ReadFull(conn, request); err != nil {
		return
	}
	var host string
	switch request[3] {
	case 0x01:
		addr := make([]byte, 4)
		io.ReadFull(conn, addr)
		host = net.IP(addr).String()
	case 0x03:
		length := make([]byte, 1)
		io.ReadFull(conn, length)
		addr := make([]byte, int(length[0]))
		io.ReadFull(conn, addr)
		host = string(addr)
	case 0x04:
		addr := make([]byte, 16)
		io.ReadFull(conn, addr)
		host = net.IP(addr).String()
	default:
		return
	}
	portBytes := make([]byte, 2)
	if _, err := io.ReadFull(conn, portBytes); err != nil {
		return
	}
	port := int(portBytes[0])<<8 | int(portBytes[1])
	upstream, err := net.DialTimeout("tcp", net.JoinHostPort(host, fmt.Sprint(port)), 5*time.Second)
	if err != nil {
		conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer upstream.Close()
	conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
	_ = conn.SetDeadline(time.Time{})
	done := make(chan struct{}, 2)
	go func() { io.Copy(upstream, conn); done <- struct{}{} }()
	go func() { io.Copy(conn, upstream); done <- struct{}{} }()
	<-done
}

func TestSocks5AndHTTPConnectDialers(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("upstream-ok"))
	}))
	defer upstream.Close()
	upstreamAddr := strings.TrimPrefix(upstream.URL, "http://")

	socksAddr := startTestSocks5(t, "user", "pass")
	conn, err := socks5Dial(context.Background(), socksAddr, "user", "pass", upstreamAddr)
	if err != nil {
		t.Fatalf("socks5 dial: %v", err)
	}
	fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", upstreamAddr)
	body, _ := io.ReadAll(conn)
	conn.Close()
	if !strings.Contains(string(body), "upstream-ok") {
		t.Fatalf("socks5 response = %s", body)
	}
	if _, err := socks5Dial(context.Background(), socksAddr, "user", "wrong", upstreamAddr); err == nil {
		t.Fatal("socks5 wrong password accepted")
	}

	// HTTP CONNECT proxy.
	proxyListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyListener.Close()
	go func() {
		for {
			conn, err := proxyListener.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				reader := make([]byte, 4096)
				n, _ := conn.Read(reader)
				request := string(reader[:n])
				if !strings.HasPrefix(request, "CONNECT "+upstreamAddr) {
					conn.Write([]byte("HTTP/1.1 403 Forbidden\r\n\r\n"))
					return
				}
				upstreamConn, err := net.Dial("tcp", upstreamAddr)
				if err != nil {
					return
				}
				defer upstreamConn.Close()
				conn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
				done := make(chan struct{}, 2)
				go func() { io.Copy(upstreamConn, conn); done <- struct{}{} }()
				go func() { io.Copy(conn, upstreamConn); done <- struct{}{} }()
				<-done
			}(conn)
		}
	}()
	proxyHost, proxyPortText, _ := net.SplitHostPort(proxyListener.Addr().String())
	proxyPort := 0
	fmt.Sscan(proxyPortText, &proxyPort)
	conn, err = httpConnectDial(context.Background(), egressNodeConfig{
		Protocol: "http", Server: proxyHost, Port: proxyPort,
	}, upstreamAddr)
	if err != nil {
		t.Fatalf("http connect dial: %v", err)
	}
	fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", upstreamAddr)
	body, _ = io.ReadAll(conn)
	conn.Close()
	if !strings.Contains(string(body), "upstream-ok") {
		t.Fatalf("http connect response = %s", body)
	}
}

func TestEgressRouteSiteRuntime(t *testing.T) {
	app := newTestApp(t)
	var sawPath, sawRange string
	routeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawPath = r.URL.Path
		sawRange = r.Header.Get("Range")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ServerName":"via-route"}`))
	}))
	defer routeServer.Close()
	res, err := app.db.db.Exec("INSERT INTO egress_routes (name, url_template, enabled) VALUES (?,?,1)",
		"test route", routeServer.URL+"/{suffix}")
	if err != nil {
		t.Fatal(err)
	}
	routeID, _ := res.LastInsertId()
	site, err := app.db.CreateSiteRecord(Site{
		Name: "fy-test", ListenPort: freePort(t), PathPrefix: "/fy", IngressMode: "path",
		TargetURL: "https://upstream.invalid", UAMode: "passthrough",
		EgressType: egressTypeRoute, EgressID: routeID,
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	if err := app.pm.StartSite(*site); err != nil {
		t.Fatalf("start site: %v", err)
	}
	defer app.pm.StopSite(site.ID)
	inst := app.pm.proxies[site.ID]
	req := httptest.NewRequest(http.MethodGet, "/emby/System/Info/Public", nil)
	req.Header.Set("Range", "bytes=0-99")
	recorder := httptest.NewRecorder()
	inst.handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "via-route") {
		t.Fatalf("route response = %d %s", recorder.Code, recorder.Body.String())
	}
	if sawPath != "/fy/emby/System/Info/Public" {
		t.Fatalf("route saw path %s", sawPath)
	}
	if sawRange != "bytes=0-99" {
		t.Fatalf("route saw Range %q", sawRange)
	}
}

func TestEgressNodeSiteRuntimeAndFailClosed(t *testing.T) {
	app := newTestApp(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("via-node"))
	}))
	defer upstream.Close()
	socksAddr := startTestSocks5(t, "", "")
	socksHost, socksPortText, _ := net.SplitHostPort(socksAddr)
	socksPort := 0
	fmt.Sscan(socksPortText, &socksPort)
	configJSON, _ := json.Marshal(egressNodeConfig{
		Protocol: "socks5", Name: "test socks", Server: socksHost, Port: socksPort,
	})
	res, err := app.db.db.Exec("INSERT INTO egress_nodes (name, protocol, server, port, config_json, enabled, source) VALUES (?,?,?,?,?,1,'manual')",
		"test socks", "socks5", socksHost, socksPort, string(configJSON))
	if err != nil {
		t.Fatal(err)
	}
	nodeID, _ := res.LastInsertId()
	site, err := app.db.CreateSiteRecord(Site{
		Name: "node-test", ListenPort: freePort(t), PathPrefix: "/nd", IngressMode: "path",
		TargetURL: upstream.URL, UAMode: "passthrough",
		EgressType: egressTypeNode, EgressID: nodeID,
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	if err := app.pm.StartSite(*site); err != nil {
		t.Fatalf("start site: %v", err)
	}
	inst := app.pm.proxies[site.ID]
	recorder := httptest.NewRecorder()
	inst.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/emby/System/Info/Public", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "via-node") {
		t.Fatalf("node response = %d %s", recorder.Code, recorder.Body.String())
	}
	app.pm.StopSite(site.ID)

	// Disabled node: site must refuse to start rather than dial direct.
	if _, err := app.db.db.Exec("UPDATE egress_nodes SET enabled=0 WHERE id=?", nodeID); err != nil {
		t.Fatal(err)
	}
	disabled, err := app.db.GetSite(site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.pm.StartSite(*disabled); err == nil || !strings.Contains(err.Error(), "fail closed") {
		t.Fatalf("disabled node start err = %v", err)
	}
	// Missing route: same.
	missing := *disabled
	missing.EgressType = egressTypeRoute
	missing.EgressID = 9999
	if err := app.pm.StartSite(missing); err == nil || !strings.Contains(err.Error(), "fail closed") {
		t.Fatalf("missing route start err = %v", err)
	}
}

func TestEgressOverviewDoesNotLeakNodeSecrets(t *testing.T) {
	app := newTestApp(t)
	configs, _, err := parseEgressNodeList("trojan://topsecretpassword@trojan.example.com:443?sni=trojan.example.com#SecretNode")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := app.importEgressNodeConfigs(configs, "manual"); err != nil {
		t.Fatal(err)
	}
	overview, err := app.egressOverview()
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(overview)
	if strings.Contains(string(encoded), "topsecretpassword") {
		t.Fatalf("overview leaks node password: %s", encoded)
	}
	if !strings.Contains(string(encoded), "SecretNode") {
		t.Fatalf("overview missing node: %s", encoded)
	}
}

func TestXrayOutboundGeneration(t *testing.T) {
	cases := []egressNodeConfig{
		{Protocol: "ss", Server: "ss.example.com", Port: 8388, Method: "aes-256-gcm", Password: "pw"},
		{Protocol: "vmess", Server: "vm.example.com", Port: 443, UUID: "11111111-2222-3333-4444-555555555555", Network: "ws", Host: "cdn.example.com", Path: "/ws", Security: "tls", SNI: "vm.example.com"},
		{Protocol: "vless", Server: "vl.example.com", Port: 443, UUID: "11111111-2222-3333-4444-555555555555", Network: "tcp", Security: "reality", SNI: "www.example.com", PublicKey: "PK", ShortID: "ab", Flow: "xtls-rprx-vision"},
		{Protocol: "trojan", Server: "tr.example.com", Port: 443, Password: "pw", Network: "tcp", Security: "tls", SNI: "tr.example.com"},
		{Protocol: "hysteria2", Server: "hy.example.com", Port: 443, Password: "pw", SNI: "hy.example.com", Obfs: "salamander", ObfsPassword: "obfs"},
	}
	for _, config := range cases {
		document, err := xrayNodeConfigJSON(config, 10808, false)
		if err != nil {
			t.Fatalf("%s config: %v", config.Protocol, err)
		}
		var decoded map[string]interface{}
		if err := json.Unmarshal(document, &decoded); err != nil {
			t.Fatalf("%s config JSON: %v", config.Protocol, err)
		}
		outbounds := decoded["outbounds"].([]interface{})
		outbound := outbounds[0].(map[string]interface{})
		wantProtocol := config.Protocol
		if wantProtocol == "ss" {
			wantProtocol = "shadowsocks"
		}
		if wantProtocol == "hysteria2" {
			wantProtocol = "hysteria"
		}
		if outbound["protocol"] != wantProtocol {
			t.Fatalf("%s outbound protocol = %v", config.Protocol, outbound["protocol"])
		}
	}
	hy2, _ := xrayNodeConfigJSON(cases[4], 10808, false)
	if !strings.Contains(string(hy2), `"hysteriaSettings"`) || !strings.Contains(string(hy2), `"salamander"`) {
		t.Fatalf("hy2 config missing hysteria settings: %s", hy2)
	}
}

func TestNormalizeEgressRouteInput(t *testing.T) {
	cases := []struct {
		routeType, raw string
		allowLegacy    bool
		want           string
	}{
		{"fixed", "https://proxy.example.com/sntp", false, "https://proxy.example.com/sntp"},
		{"prefix", "https://auto.example.com", false, "https://auto.example.com/{upstream}"},
		{"prefix", "https://auto.example.com/", false, "https://auto.example.com/{upstream}"},
		// Pasted full prefix address auto-detects and cuts the upstream.
		{"prefix", "https://auto.example.com/https://upstream.example.com", false, "https://auto.example.com/{upstream}"},
		{"", "https://auto.example.com/https://upstream.example.com", false, "https://auto.example.com/{upstream}"},
		{"", "https://proxy.example.com/sntp", false, "https://proxy.example.com/sntp"},
		{"suffix", "https://proxy.example.com/{suffix}", true, "https://proxy.example.com/{suffix}"},
	}
	for _, tc := range cases {
		got, err := normalizeEgressRouteInput(tc.routeType, tc.raw, tc.allowLegacy)
		if err != nil || got != tc.want {
			t.Fatalf("normalize(%q,%q) = %q, %v; want %q", tc.routeType, tc.raw, got, err, tc.want)
		}
	}
	for _, bad := range []struct{ routeType, raw string }{
		{"suffix", "https://proxy.example.com/{suffix}"}, // no new legacy routes
		{"fixed", "https://proxy.example.com/{suffix}"},
		{"prefix", "https://proxy.example.com/{suffix}"},
		{"bogus", "https://proxy.example.com/sntp"},
	} {
		if _, err := normalizeEgressRouteInput(bad.routeType, bad.raw, false); err == nil {
			t.Fatalf("normalize(%q,%q) accepted", bad.routeType, bad.raw)
		}
	}
	if egressRouteKind("https://proxy.example.com/sntp") != egressRouteKindFixed ||
		egressRouteKind("https://auto.example.com/{upstream}") != egressRouteKindPrefix ||
		egressRouteKind("https://proxy.example.com/{suffix}") != egressRouteKindSuffix {
		t.Fatal("route kind derivation wrong")
	}
	origin, err := egressRouteHostOrigin("https://auto.example.com/{upstream}")
	if err != nil || origin != "https://auto.example.com/" {
		t.Fatalf("host origin = %q, %v", origin, err)
	}
}

func TestShadowsocksTrailingSlash(t *testing.T) {
	link := "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-256-cfb:secretpw")) + "@ddns.example.com:7788/#DDNSv6"
	cfg, err := parseEgressNodeLink(link)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server != "ddns.example.com" || cfg.Port != 7788 || cfg.Method != "aes-256-cfb" {
		t.Fatalf("unexpected cfg %+v", cfg)
	}
}
