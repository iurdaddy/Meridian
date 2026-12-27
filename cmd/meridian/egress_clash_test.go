package main

import "testing"

// Regression: airport Clash subscriptions commonly put proxy-groups (whose
// entries contain their own proxies: name list) before the top-level
// proxies: section, mix flow-style entries, quoted values, anchors and
// DIRECT/REJECT entries. All parseable nodes must import.
func TestParseClashSubscriptionRobust(t *testing.T) {
	clash := `
proxy-groups:
  - name: Auto
    type: url-test
    proxies:
      - DIRECT
      - HK Example
x-common: &common
  udp: true
  skip-cert-verify: true
proxies:
  - {name: "HK Example", type: vless, server: hk.example.com, port: "443", uuid: 11111111-2222-3333-4444-555555555555, network: tcp, tls: true, flow: xtls-rprx-vision, servername: www.example.com, client-fingerprint: chrome, reality-opts: {public-key: EXAMPLEPUBLICKEY, short-id: "abcd"}}
  - name: 'WS Example'
    type: vmess
    server: ws.example.com
    port: 8443
    uuid: 11111111-2222-3333-4444-555555555555
    alterId: 0
    cipher: auto
    network: ws
    tls: true
    servername: ws.example.com
    ws-opts:
      path: /ws?ed=2048
      headers:
        host: cdn.example.com
    <<: *common
  - name: Trojan Example
    type: trojan
    server: trojan.example.com
    port: 443
    password: "p@ss:word"
    sni: trojan.example.com
    alpn: [h2, http/1.1]
  - name: HY2 Example
    type: hysteria2
    server: hy2.example.com
    ports: 20000-40000
    password: secret
    obfs: salamander
    obfs-password: obfssecret
  - name: SS Example
    type: ss
    server: ss.example.com
    port: 8388
    cipher: aes-256-gcm
    password: secret
  - name: DIRECT
    type: direct
  - name: REJECT
    type: reject
  - name: Broken Example
    type: vless
proxy-providers:
  extra:
    type: inline
    payload:
      proxies:
        - name: Provider Example
          type: socks5
          server: socks.example.com
          port: 1080
          username: user
          password: secret
`
	configs, failures, ignored, err := parseEgressNodeListDetailed(clash)
	if err != nil {
		t.Fatalf("clash import err=%v failures=%v", err, failures)
	}
	if len(configs) != 6 {
		t.Fatalf("configs=%d failures=%v ignored=%d", len(configs), failures, ignored)
	}
	if ignored != 2 {
		t.Fatalf("ignored=%d, want 2 (DIRECT/REJECT)", ignored)
	}
	if len(failures) != 1 {
		t.Fatalf("failures=%v, want 1 broken entry", failures)
	}
	byName := map[string]*egressNodeConfig{}
	for _, c := range configs {
		byName[c.Name] = c
	}
	hk := byName["HK Example"]
	if hk == nil || hk.Protocol != "vless" || hk.Port != 443 || hk.Security != "reality" ||
		hk.PublicKey != "EXAMPLEPUBLICKEY" || hk.ShortID != "abcd" || hk.SNI != "www.example.com" {
		t.Fatalf("flow vless = %+v", hk)
	}
	ws := byName["WS Example"]
	if ws == nil || ws.Network != "ws" || ws.Host != "cdn.example.com" || ws.Path != "/ws?ed=2048" || !ws.AllowInsecure {
		t.Fatalf("anchored vmess = %+v", ws)
	}
	if tr := byName["Trojan Example"]; tr == nil || tr.Password != "p@ss:word" || tr.ALPN != "h2,http/1.1" {
		t.Fatalf("trojan = %+v", tr)
	}
	if hy := byName["HY2 Example"]; hy == nil || hy.Port != 20000 || hy.Obfs != "salamander" {
		t.Fatalf("hysteria2 = %+v", hy)
	}
	if pv := byName["Provider Example"]; pv == nil || pv.Protocol != "socks5" || pv.Username != "user" {
		t.Fatalf("provider socks5 = %+v", pv)
	}
}
