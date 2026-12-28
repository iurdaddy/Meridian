package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestEgressSubscriptionSyncPreservesNodeID(t *testing.T) {
	app := newTestApp(t)
	configs := []*egressNodeConfig{
		{Protocol: "vless", Name: "HK-1", Server: "hk.example.com", Port: 443, UUID: "11111111-2222-3333-4444-555555555555"},
		{Protocol: "trojan", Name: "JP-1", Server: "jp.example.com", Port: 443, Password: "secret"},
	}
	imported, _, removed, _, err := app.syncEgressSubscriptionNodes(1, configs)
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
	imported, updated, removed, changed, err := app.syncEgressSubscriptionNodes(1, configs)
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

func TestEgressSubscriptionNodesBulkDelete(t *testing.T) {
	app := newTestApp(t)
	insert := func(name, source string) int64 {
		res, err := app.db.db.Exec("INSERT INTO egress_nodes (name, protocol, server, port, source) VALUES (?,'vmess','node.example.com',443,?)", name, source)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	insert("sub-free", "subscription")
	inUseID := insert("sub-inuse", "subscription")
	insert("manual-keep", "manual")
	if _, err := app.db.db.Exec("INSERT INTO sites (name, listen_port, target_url, egress_type, egress_id) VALUES ('s',19099,'https://origin.example.com','node',?)", inUseID); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodDelete, "/api/egress/nodes/subscription", nil)
	rec := httptest.NewRecorder()
	app.handleEgress(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Deleted      int      `json:"deleted"`
		SkippedInUse []string `json:"skipped_in_use"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode %v body=%s", err, rec.Body.String())
	}
	if payload.Deleted != 1 || len(payload.SkippedInUse) != 1 || payload.SkippedInUse[0] != "sub-inuse" {
		t.Fatalf("payload=%+v body=%s", payload, rec.Body.String())
	}
	nodes, err := app.db.listEgressNodes()
	if err != nil || len(nodes) != 2 {
		t.Fatalf("remaining nodes=%v err=%v", nodes, err)
	}
	for _, node := range nodes {
		if node.Name == "sub-free" {
			t.Fatalf("subscription node not deleted: %+v", nodes)
		}
	}
}

func TestEgressNodeSiteCount(t *testing.T) {
	app := newTestApp(t)
	res, err := app.db.db.Exec("INSERT INTO egress_nodes (name, protocol, server, port, source) VALUES ('used','vmess','node.example.com',443,'subscription')")
	if err != nil {
		t.Fatal(err)
	}
	nodeID, _ := res.LastInsertId()
	if _, err := app.db.db.Exec("INSERT INTO egress_nodes (name, protocol, server, port, source) VALUES ('free','vmess','node2.example.com',443,'subscription')"); err != nil {
		t.Fatal(err)
	}
	for i, port := range []int{19101, 19102} {
		if _, err := app.db.db.Exec("INSERT INTO sites (name, listen_port, target_url, egress_type, egress_id) VALUES (?,?,'https://origin.example.com','node',?)", string(rune('a'+i)), port, nodeID); err != nil {
			t.Fatal(err)
		}
	}
	nodes, err := app.db.listEgressNodes()
	if err != nil || len(nodes) != 2 {
		t.Fatalf("nodes=%v err=%v", nodes, err)
	}
	if nodes[0].SiteCount != 2 || nodes[1].SiteCount != 0 {
		t.Fatalf("site_count used=%d free=%d, want 2/0", nodes[0].SiteCount, nodes[1].SiteCount)
	}
	raw, err := json.Marshal(nodes[0])
	if err != nil || !strings.Contains(string(raw), `"site_count":2`) {
		t.Fatalf("json=%s err=%v", raw, err)
	}
}

func TestEgressMultiSubscriptionGroups(t *testing.T) {
	app := newTestApp(t)
	mkSub := func(name, url string) int64 {
		res, err := app.db.db.Exec("INSERT INTO egress_subscriptions (name, url, interval_hours) VALUES (?,?,24)", name, url)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	subA := mkSub("机场A", "https://sub.example.com/path?token=secret-a")
	subB := mkSub("机场B", "https://sub2.example.com/path?token=secret-b")
	cfg := func(server string) []*egressNodeConfig {
		return []*egressNodeConfig{{Protocol: "vmess", Name: "HK-1", Server: server, Port: 443, UUID: "11111111-2222-3333-4444-555555555555"}}
	}
	if _, _, _, _, err := app.syncEgressSubscriptionNodes(subA, cfg("a.example.com")); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := app.syncEgressSubscriptionNodes(subB, cfg("b.example.com")); err != nil {
		t.Fatal(err)
	}
	nodes, err := app.db.listEgressNodes()
	if err != nil || len(nodes) != 2 {
		t.Fatalf("same-name nodes across subs must coexist: %v err=%v", nodes, err)
	}
	// Refreshing A must not touch B's node.
	if _, _, removed, _, err := app.syncEgressSubscriptionNodes(subA, cfg("a2.example.com")); err != nil || removed != 0 {
		t.Fatalf("refresh A removed=%d err=%v", removed, err)
	}
	subs, err := app.db.listEgressSubscriptions()
	if err != nil || len(subs) != 2 || subs[0].NodeCount != 1 || subs[1].NodeCount != 1 {
		t.Fatalf("subs=%+v err=%v", subs, err)
	}
	if strings.Contains(subs[0].URLMasked, "secret") || subs[0].URLMasked != "https://sub.example.com/••••••" {
		t.Fatalf("url not masked: %q", subs[0].URLMasked)
	}
	// Assign B's node to a site, delete B: node kept in manual group.
	var bNodeID int64
	for _, node := range nodes {
		if node.SubscriptionID == subB {
			bNodeID = node.ID
		}
	}
	if _, err := app.db.db.Exec("INSERT INTO sites (name, listen_port, target_url, egress_type, egress_id) VALUES ('s',19199,'https://origin.example.com','node',?)", bNodeID); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodDelete, "/api/egress/subscriptions/"+strconv.FormatInt(subB, 10), nil)
	rec := httptest.NewRecorder()
	app.handleEgress(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete sub status=%d body=%s", rec.Code, rec.Body.String())
	}
	node, err := app.db.getEgressNode(bNodeID, false)
	if err != nil || node.SubscriptionID != 0 || node.Source != "manual" {
		t.Fatalf("in-use node after sub delete = %+v err=%v", node, err)
	}
	subs, _ = app.db.listEgressSubscriptions()
	if len(subs) != 1 || subs[0].ID != subA {
		t.Fatalf("subs after delete=%+v", subs)
	}
}
