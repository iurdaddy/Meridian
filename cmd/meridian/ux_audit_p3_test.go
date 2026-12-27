package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNearestAccountExpiryBySite(t *testing.T) {
	app := newTestApp(t)
	site, err := app.db.CreateSiteRecord(Site{Name: "Expiry", TargetURL: "https://origin.example", ListenPort: freePort(t), IngressMode: ingressModePath, PathPrefix: "/expiry", StreamHosts: "[]", FailoverTargets: "[]"})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	for _, expiry := range []string{"2030-06-01", "2029-01-15", ""} {
		if _, err := app.db.db.Exec(`INSERT INTO site_accounts (site_id, account_name, username, expires_at) VALUES (?, 'a', 'a', ?)`, site.ID, expiry); err != nil {
			t.Fatalf("insert account: %v", err)
		}
	}
	got := app.db.nearestAccountExpiryBySite()
	if got[site.ID] != "2029-01-15" {
		t.Fatalf("nearest expiry = %q", got[site.ID])
	}
}

func TestLogStatsAndBackupHistoryHandlers(t *testing.T) {
	app := newTestApp(t)
	site, err := app.db.CreateSiteRecord(Site{Name: "Logs", TargetURL: "https://origin.example", ListenPort: freePort(t), IngressMode: ingressModePath, PathPrefix: "/logs", StreamHosts: "[]", FailoverTargets: "[]"})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	for _, ms := range []int64{1000, 2000} {
		if _, err := app.db.db.Exec(`INSERT INTO request_logs (site_id, site_name, resource_category, status_code, client_ip, user_agent, method, path, recorded_at_ms, timeline_at_ms) VALUES (?, 'Logs', 'api', 200, '203.0.113.1', 'ua', 'GET', '/x', ?, ?)`, site.ID, ms, ms); err != nil {
			t.Fatalf("insert log: %v", err)
		}
	}
	rr := httptest.NewRecorder()
	app.handleLogStats(rr, httptest.NewRequest(http.MethodGet, "/api/log-stats", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("log stats status %d body %s", rr.Code, rr.Body.String())
	}
	var stats logStats
	if err := json.Unmarshal(rr.Body.Bytes(), &stats); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	if stats.Count != 2 || stats.OldestMS != 1000 || stats.NewestMS != 2000 || stats.ApproxBytes <= 0 {
		t.Fatalf("stats = %+v", stats)
	}

	app.db.recordBackupHistory(12345, true)
	app.db.recordBackupHistory(999, false)
	rr = httptest.NewRecorder()
	app.handleBackupHistory(rr, httptest.NewRequest(http.MethodGet, "/api/backup/history", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("backup history status %d body %s", rr.Code, rr.Body.String())
	}
	var entries []backupHistoryEntry
	if err := json.Unmarshal(rr.Body.Bytes(), &entries); err != nil {
		t.Fatalf("decode history: %v", err)
	}
	if len(entries) != 2 || entries[0].SizeBytes != 999 || entries[0].IncludeTLS || !entries[1].IncludeTLS {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestDomainResolveHandler(t *testing.T) {
	app := newTestApp(t)
	original := domainResolveLookup
	domainResolveLookup = func(_ context.Context, host string) ([]string, string, error) {
		if host == "bad.example.com" {
			return nil, "", errors.New("no such host")
		}
		return []string{"203.0.113.10"}, "edge.example.net", nil
	}
	defer func() { domainResolveLookup = original }()

	rr := httptest.NewRecorder()
	app.handleDomainResolve(rr, httptest.NewRequest(http.MethodPost, "/api/domain-binding/resolve",
		strings.NewReader(`{"hosts":["emby.example.com","bad.example.com","not a host"]}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("resolve status %d body %s", rr.Code, rr.Body.String())
	}
	var results []domainResolveResult
	if err := json.Unmarshal(rr.Body.Bytes(), &results); err != nil {
		t.Fatalf("decode results: %v", err)
	}
	if len(results) != 3 || len(results[0].Addresses) != 1 || results[0].CNAME != "edge.example.net" ||
		results[1].Error == "" || results[2].Error == "" {
		t.Fatalf("results = %+v", results)
	}
}

func TestBlockEntrySourceRoundTrip(t *testing.T) {
	encoded, err := addIPBlockEntrySource("", "203.0.113.9", 3600, "note", "auto_ban", time.Unix(1_800_000_000, 0))
	if err != nil {
		t.Fatalf("add entry: %v", err)
	}
	entries, err := parseIPBlocklist(encoded)
	if err != nil || len(entries) != 1 || entries[0].Source != "auto_ban" || entries[0].CreatedAt != 1_800_000_000 {
		t.Fatalf("entries = %+v err=%v", entries, err)
	}
	normalized, err := normalizeIPBlocklist(encoded, time.Unix(1_800_000_100, 0))
	if err != nil || !strings.Contains(normalized, `"source":"auto_ban"`) {
		t.Fatalf("normalized = %s err=%v", normalized, err)
	}
}
