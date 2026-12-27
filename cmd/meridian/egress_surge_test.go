package main

import "testing"

func TestParseSurgeNodeLines(t *testing.T) {
	// Quantumult X style (synthetic values only).
	config, err := parseEgressNodeLink("vless=example.com:33655, method=none, password=11111111-2222-3333-4444-555555555555, obfs=over-tls, obfs-host=cdn.example.com, tls-verification=false, udp-relay=true, tag=TestNode")
	if err != nil {
		t.Fatalf("quantumult vless: %v", err)
	}
	if config.Protocol != "vless" || config.Server != "example.com" || config.Port != 33655 ||
		config.UUID != "11111111-2222-3333-4444-555555555555" || config.Security != "tls" ||
		config.SNI != "cdn.example.com" || !config.AllowInsecure || config.Name != "TestNode" {
		t.Fatalf("quantumult vless mismatch: %+v", config)
	}

	// Surge style.
	config, err = parseEgressNodeLink("My Node = trojan, example.com, 443, password=secret, sni=example.com, skip-cert-verify=true")
	if err != nil {
		t.Fatalf("surge trojan: %v", err)
	}
	if config.Protocol != "trojan" || config.Name != "My Node" || config.Password != "secret" || !config.AllowInsecure {
		t.Fatalf("surge trojan mismatch: %+v", config)
	}

	// Loon style with quoted credential and ws transport.
	config, err = parseEgressNodeLink(`Node2=vless,example.com,443,"11111111-2222-3333-4444-555555555555",transport=ws,path=/ws,host=cdn.example.com,over-tls=true,sni=example.com`)
	if err != nil {
		t.Fatalf("loon vless: %v", err)
	}
	if config.Network != "ws" || config.Security != "tls" || config.Path != "/ws" || config.Host != "cdn.example.com" {
		t.Fatalf("loon vless mismatch: %+v", config)
	}

	// ss + socks5 + hy2.
	config, err = parseEgressNodeLink("ss=example.com:8388, method=aes-256-gcm, password=secret, tag=SSNode")
	if err != nil || config.Method != "aes-256-gcm" || config.Password != "secret" {
		t.Fatalf("quantumult ss: %+v %v", config, err)
	}
	config, err = parseEgressNodeLink("Proxy = socks5, example.com, 1080, username=user, password=pass")
	if err != nil || config.Username != "user" || config.Password != "pass" {
		t.Fatalf("surge socks5: %+v %v", config, err)
	}
	config, err = parseEgressNodeLink("hysteria2=example.com:443, password=secret, sni=example.com, tls-verification=false")
	if err != nil || config.Protocol != "hysteria2" || config.Network != "hysteria" || !config.AllowInsecure {
		t.Fatalf("quantumult hy2: %+v %v", config, err)
	}

	// List import mixes formats; junk still fails cleanly.
	configs, failures, err := parseEgressNodeList("vless=example.com:443, password=11111111-2222-3333-4444-555555555555, obfs=over-tls\nnot a node")
	if err != nil || len(configs) != 1 || len(failures) != 1 {
		t.Fatalf("mixed list: %d configs %d failures %v", len(configs), len(failures), err)
	}
	if _, err := parseEgressNodeLink("hello world"); err == nil {
		t.Fatal("junk line should fail")
	}
}
