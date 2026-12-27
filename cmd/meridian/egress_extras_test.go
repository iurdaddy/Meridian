package main

import (
	"context"
	"net"
	"testing"
)

func TestEgressSubscriptionSyncPreservesNodeID(t *testing.T) {
	app := newTestApp(t)
	configs := []*egressNodeConfig{
		{Protocol: "vless", Name: "HK-1", Server: "hk.example.com", Port: 443, UUID: "11111111-2222-3333-4444-555555555555"},
		{Protocol: "trojan", Name: "JP-1", Server: "jp.example.com", Port: 443, Password: "secret"},
	}
	imported, _, removed, _, err := app.syncEgressSubscriptionNodes(configs)
	if err != nil || imported != 2 || removed != 0 {
		t.Fatalf("first sync imported=%d removed=%d err=%v", imported, removed, err)
	}
	nodes, err := app.db.listEgressNodes()
	if err != nil || len(nodes) != 2 {
		t.Fatalf("nodes=%v err=%v", nodes, err)
	}
	hkID := nodes[0].ID
	// Refresh: HK-1 moves to a new server (same name), JP-1 disappears.
	configs = []*egressNodeConfig{
		{Protocol: "vless", Name: "HK-1", Server: "hk2.example.com", Port: 8443, UUID: "11111111-2222-3333-4444-555555555555"},
	}
	imported, updated, removed, changed, err := app.syncEgressSubscriptionNodes(configs)
	if err != nil || imported != 0 || updated != 1 || removed != 1 {
		t.Fatalf("second sync imported=%d updated=%d removed=%d err=%v", imported, updated, removed, err)
	}
	if len(changed) != 1 || changed[0] != hkID {
		t.Fatalf("changed=%v want [%d]", changed, hkID)
	}
	node, err := app.db.getEgressNode(hkID, false)
	if err != nil || node.Server != "hk2.example.com" || node.Port != 8443 {
		t.Fatalf("node after sync = %+v err=%v", node, err)
	}
}

func TestEgressNodeTrafficCounting(t *testing.T) {
	app := newTestApp(t)
	if _, err := app.db.db.Exec("INSERT INTO egress_nodes (name, protocol, server, port, source) VALUES ('n','socks5','socks.example.com',1080,'manual')"); err != nil {
		t.Fatal(err)
	}
	nodes, err := app.db.listEgressNodes()
	if err != nil || len(nodes) != 1 {
		t.Fatalf("nodes=%v err=%v", nodes, err)
	}
	nodeID := nodes[0].ID
	client, server := net.Pipe()
	defer server.Close()
	dial := wrapEgressNodeDial(nodeID, func(ctx context.Context, network, address string) (net.Conn, error) {
		return client, nil
	})
	conn, err := dial(context.Background(), "tcp", "example.com:443")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		buf := make([]byte, 5)
		_, _ = server.Read(buf)
		_, _ = server.Write([]byte("hello world"))
	}()
	if _, err := conn.Write([]byte("ping!")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 11)
	if _, err := conn.Read(buf); err != nil {
		t.Fatal(err)
	}
	flushEgressNodeTraffic(app.db)
	node, err := app.db.getEgressNode(nodeID, false)
	if err != nil {
		t.Fatal(err)
	}
	if node.TrafficOut != 5 || node.TrafficIn != 11 {
		t.Fatalf("traffic in=%d out=%d, want 11/5", node.TrafficIn, node.TrafficOut)
	}
}
