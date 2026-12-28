package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// .104: subscription/manual group switches + persisted speed-test
// results. A disabled group hides its nodes from new assignments but
// never breaks sites already using them.
func TestEgressGroupToggleAndTestResults(t *testing.T) {
	app := newTestApp(t)
	res, err := app.db.db.Exec("INSERT INTO egress_subscriptions (name, url, interval_hours) VALUES ('airport','https://example.com/sub',24)")
	if err != nil {
		t.Fatal(err)
	}
	subID, _ := res.LastInsertId()
	res, err = app.db.db.Exec("INSERT INTO egress_nodes (name, protocol, server, port, source, subscription_id) VALUES ('HK-1','socks5','hk.example.com',1080,'subscription',?)", subID)
	if err != nil {
		t.Fatal(err)
	}
	nodeID, _ := res.LastInsertId()
	res, err = app.db.db.Exec("INSERT INTO egress_nodes (name, protocol, server, port, source) VALUES ('manual-1','socks5','m.example.com',1080,'manual')")
	if err != nil {
		t.Fatal(err)
	}
	manualID, _ := res.LastInsertId()

	overview, err := app.egressOverview()
	if err != nil {
		t.Fatal(err)
	}
	if overview["manual_group_enabled"] != true {
		t.Fatalf("manual group should default enabled: %v", overview["manual_group_enabled"])
	}
	subs := overview["subscriptions"].([]egressSubscription)
	if len(subs) != 1 || !subs[0].Enabled {
		t.Fatalf("subscription should default enabled: %+v", subs)
	}

	// Turn the subscription group off through the API.
	req := httptest.NewRequest(http.MethodPut, "/api/egress/subscriptions/"+strconv.FormatInt(subID, 10)+"/enabled",
		strings.NewReader(`{"enabled":false}`))
	rec := httptest.NewRecorder()
	app.handleEgress(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable subscription: %d %s", rec.Code, rec.Body.String())
	}
	node, err := app.db.getEgressNode(nodeID, false)
	if err != nil {
		t.Fatal(err)
	}
	if app.db.egressNodeGroupEnabled(*node) {
		t.Fatal("node in disabled subscription still reports group enabled")
	}

	// Manual group off too.
	req = httptest.NewRequest(http.MethodPut, "/api/egress/manual-group", strings.NewReader(`{"enabled":false}`))
	rec = httptest.NewRecorder()
	app.handleEgress(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable manual group: %d %s", rec.Code, rec.Body.String())
	}
	manual, err := app.db.getEgressNode(manualID, false)
	if err != nil {
		t.Fatal(err)
	}
	if app.db.egressNodeGroupEnabled(*manual) {
		t.Fatal("manual node still reports group enabled")
	}

	// New assignment to a disabled-group node is refused; a site
	// already on it can re-save the same assignment.
	res, err = app.db.db.Exec("INSERT INTO sites (name, listen_port, target_url, enabled) VALUES ('demo',19123,'https://upstream.example.com',0)")
	if err != nil {
		t.Fatal(err)
	}
	siteID, _ := res.LastInsertId()
	assign := func() int {
		body, _ := json.Marshal(map[string]interface{}{"egress_type": "node", "egress_id": nodeID})
		req := httptest.NewRequest(http.MethodPut, "/api/egress/assignments/"+strconv.FormatInt(siteID, 10),
			strings.NewReader(string(body)))
		rec := httptest.NewRecorder()
		app.handleEgress(rec, req)
		return rec.Code
	}
	if code := assign(); code != http.StatusBadRequest {
		t.Fatalf("assign disabled-group node: got %d want 400", code)
	}
	if _, err := app.db.db.Exec("UPDATE sites SET egress_type='node', egress_id=? WHERE id=?", nodeID, siteID); err != nil {
		t.Fatal(err)
	}
	if code := assign(); code != http.StatusOK {
		t.Fatalf("re-save existing assignment: got %d want 200", code)
	}

	// Persisted probe results round-trip through the overview.
	result := map[string]interface{}{"ok": true, "latency_ms": int64(123)}
	app.saveEgressTestResult(egressTypeNode, nodeID, 0, "host", result)
	if result["tested_at"] == "" || result["tested_at"] == nil {
		t.Fatal("tested_at not stamped into probe response")
	}
	result = map[string]interface{}{"ok": false, "latency_ms": int64(9000), "error": "timeout"}
	app.saveEgressTestResult(egressTypeNode, nodeID, siteID, "chain", result)
	overview, err = app.egressOverview()
	if err != nil {
		t.Fatal(err)
	}
	records := overview["test_results"].([]egressTestResult)
	if len(records) != 2 {
		t.Fatalf("test_results=%+v want 2", records)
	}
	byMode := map[string]egressTestResult{}
	for _, record := range records {
		byMode[record.Mode] = record
	}
	if !byMode["host"].OK || byMode["host"].LatencyMS != 123 || byMode["host"].TestedAt == "" {
		t.Fatalf("host result wrong: %+v", byMode["host"])
	}
	if byMode["chain"].OK || byMode["chain"].SiteID != siteID || byMode["chain"].Error != "timeout" {
		t.Fatalf("chain result wrong: %+v", byMode["chain"])
	}
	// Re-probing replaces, never duplicates.
	app.saveEgressTestResult(egressTypeNode, nodeID, 0, "host",
		map[string]interface{}{"ok": true, "latency_ms": int64(88)})
	records, err = app.db.listEgressTestResults()
	if err != nil || len(records) != 2 {
		t.Fatalf("after re-probe records=%+v err=%v", records, err)
	}
}

// .105: base64 whole-link socks5 form, ws ALPN forced to http/1.1,
// and repair of nodes imported with the blob as server.
func TestEgressBase64Socks5AndWSALPN(t *testing.T) {
	// socks5://base64(user:pass@host:port)
	config, err := parseEgressNodeLink("socks5://dXNlcjpwYXNzQGV4YW1wbGUuY29tOjIwOTU=#my-node")
	if err != nil {
		t.Fatal(err)
	}
	if config.Server != "example.com" || config.Port != 2095 || config.Username != "user" || config.Password != "pass" || config.Name != "my-node" {
		t.Fatalf("base64 socks5 parsed wrong: %+v", config)
	}
	// Plain hostname must not be mistaken for the base64 form.
	config, err = parseEgressNodeLink("socks5://proxy.example.com:1080")
	if err != nil || config.Server != "proxy.example.com" || config.Port != 1080 {
		t.Fatalf("plain socks5 parsed wrong: %+v err=%v", config, err)
	}

	stream := xrayStreamSettings(egressNodeConfig{
		Protocol: "vless", Server: "example.com", Port: 2087,
		Security: "tls", Network: "ws", Host: "example.com", Path: "/vm",
		ALPN: "h2,http/1.1",
	}, false)
	tlsSettings := stream["tlsSettings"].(map[string]interface{})
	alpn := tlsSettings["alpn"].([]string)
	if len(alpn) != 1 || alpn[0] != "http/1.1" {
		t.Fatalf("ws alpn = %v, want [http/1.1]", alpn)
	}

	// Repair: a node stored with the blob as server gets fixed by
	// reopening the database (migration).
	app := newTestApp(t)
	if _, err := app.db.db.Exec(`INSERT INTO egress_nodes (name, protocol, server, port, source, config_json)
		VALUES ('socks5 dXNlcjpwYXNzQGV4YW1wbGUuY29tOjIwOTU=:1080','socks5','dXNlcjpwYXNzQGV4YW1wbGUuY29tOjIwOTU=',1080,'manual','{"protocol":"socks5","server":"dXNlcjpwYXNzQGV4YW1wbGUuY29tOjIwOTU=","port":1080}')`); err != nil {
		t.Fatal(err)
	}
	if err := app.db.migrate(); err != nil {
		t.Fatal(err)
	}
	nodes, err := app.db.listEgressNodes()
	if err != nil || len(nodes) != 1 {
		t.Fatalf("nodes=%v err=%v", nodes, err)
	}
	if nodes[0].Server != "example.com" || nodes[0].Port != 2095 {
		t.Fatalf("repaired node wrong: %+v", nodes[0])
	}
	full, err := app.db.getEgressNode(nodes[0].ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(full.configJSON, `"username":"user"`) {
		t.Fatalf("repaired config missing username: %s", full.configJSON)
	}
}

// .106: duplicate route address/name is refused with a prompt, and a
// plain rename persists.
func TestEgressRouteDuplicateGuardAndRename(t *testing.T) {
	app := newTestApp(t)
	create := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/egress/routes", strings.NewReader(body))
		rec := httptest.NewRecorder()
		app.handleEgress(rec, req)
		return rec
	}
	rec := create(`{"name":"line-a","url_template":"https://auto.example.com","route_type":"prefix","enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var created egressRoute
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	// Same address again -> conflict prompt naming the existing route.
	rec = create(`{"name":"line-b","url_template":"https://auto.example.com","route_type":"prefix","enabled":true}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "已有相同地址的线路") {
		t.Fatalf("duplicate address: %d %s", rec.Code, rec.Body.String())
	}
	// Same name, different address -> conflict prompt.
	rec = create(`{"name":"line-a","url_template":"https://other.example.com","route_type":"prefix","enabled":true}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "已有同名线路") {
		t.Fatalf("duplicate name: %d %s", rec.Code, rec.Body.String())
	}
	// Rename persists.
	req := httptest.NewRequest(http.MethodPut, "/api/egress/routes/"+strconv.FormatInt(created.ID, 10),
		strings.NewReader(`{"name":"renamed","url_template":"https://auto.example.com","route_type":"prefix","enabled":true}`))
	rec = httptest.NewRecorder()
	app.handleEgress(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body.String())
	}
	route, err := app.db.getEgressRoute(created.ID)
	if err != nil || route.Name != "renamed" {
		t.Fatalf("renamed route = %+v err=%v", route, err)
	}
}
