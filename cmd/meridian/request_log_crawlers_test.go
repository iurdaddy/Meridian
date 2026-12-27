package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func crawlerTestSite(t *testing.T, app *App, name string) int64 {
	t.Helper()
	site, err := app.db.CreateSite(name, freePort(t), "http://127.0.0.1:8096", "", "direct", "[]", "infuse", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return site.ID
}

func crawlerTestRow(t *testing.T, app *App, siteID, ms int64, status int, ip, ua, path string) {
	t.Helper()
	_, err := app.db.db.Exec(`INSERT INTO request_logs
		(site_id,site_name,resource_category,status_code,client_ip,user_agent,upstream_user_agent,method,path,recorded_at_ms,timeline_at_ms)
		VALUES (?, 'node', ?, ?, ?, ?, 'RewrittenBot/1', 'GET', ?, ?, ?)`,
		siteID, classifyRequestLogResource(httptest.NewRequest("GET", path, nil)), status, ip, ua, path, ms, ms)
	if err != nil {
		t.Fatal(err)
	}
}

func TestRequestLogCrawlerModes(t *testing.T) {
	app := newTestApp(t)
	site := crawlerTestSite(t, app, "filter")
	other := crawlerTestSite(t, app, "second")
	at := time.Now().UnixMilli() / 120000 * 120000
	const ip = "192.0.2.1"
	const browser = "Mozilla/5.0 Chrome/100.0"
	// Two distinct browser identities hitting the same failed URL. A success,
	// a streaming error and a different site sharing the IP must remain visible.
	crawlerTestRow(t, app, site, at, 404, ip, browser, "/")
	crawlerTestRow(t, app, site, at, 429, ip, "Mozilla/5.0 Edge/92", "/")
	crawlerTestRow(t, app, site, at, 200, ip, browser, "/")
	crawlerTestRow(t, app, site, at, 404, ip, browser, "/Videos/3/stream.mp4")
	crawlerTestRow(t, app, other, at, 404, ip, browser, "/")
	crawlerTestRow(t, app, site, at, 429, ip, "SenPlayer/6.2.3", "/Items")
	crawlerTestRow(t, app, site, at, 200, ip, "Mozilla/5.0 (compatible; ClaudeBot/1.0)", "/")
	crawlerTestRow(t, app, site, at, 200, ip, "ApcosysBot/1.0 (+https://example.org)", "/")
	crawlerTestRow(t, app, site, at, 404, ip, "", "/.env")
	crawlerTestRow(t, app, site, at-120000, 404, ip, browser, "/")
	crawlerTestRow(t, app, site, at, 404, "", browser, "/")
	crawlerTestRow(t, app, site, at, 429, "", "Mozilla/5.0 Other", "/")
	for _, tc := range []struct {
		mode, status, query, exclude string
		want                         int
	}{
		{"hide_browser", "all", "", "", 1}, {"only_browser", "all", "", "", 11},
		{"hide", "all", "", "", 7}, {"only", "all", "", "", 5}, {"all", "all", "", "", 12}, {"", "", "", "", 12},
		{"hide", "4xx", "", "", 6}, {"only", "2xx", "", "", 2}, {"hide", "", "SenPlayer", "", 1},
		{"hide", "", "", "senPLAYER，192.0.2.1", 2}, {"all", "", "", "192.0.2.10", 12},
		{"all", "", "", "%_'", 12}, {"only", "", "", "claudeBOT,apcosysbot", 3},
	} {
		logs, err := app.db.ListRequestLogs(RequestLogFilter{Crawlers: tc.mode, StatusGroup: tc.status, Query: tc.query, Exclude: tc.exclude})
		if err != nil || len(logs) != tc.want {
			t.Fatalf("%+v: got %d rows, err=%v", tc, len(logs), err)
		}
	}
	for _, query := range []string{"crawlers=unknown", "exclude=a,b,c,d,e,f,g,h,i"} {
		rec := httptest.NewRecorder()
		app.handleRequestLogs(rec, httptest.NewRequest("GET", "/api/request-logs?"+query, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("bad filter %q: %d", query, rec.Code)
		}
	}
}

func TestRequestLogCrawlerFilterBeforeLimit(t *testing.T) {
	app := newTestApp(t)
	id := crawlerTestSite(t, app, "before-limit")
	now := time.Now().UnixMilli()
	crawlerTestRow(t, app, id, now, 200, "192.0.2.1", "SenPlayer/1", "/a")
	crawlerTestRow(t, app, id, now, 404, "192.0.2.2", "Infuse/1", "/b")
	_, err := app.db.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<501)
	INSERT INTO request_logs (site_id,site_name,resource_category,status_code,client_ip,user_agent,method,path,recorded_at_ms,timeline_at_ms)
	SELECT ?, 'node','api',429,'192.0.2.3','ApcosysBot/1.0','GET','/',?,? FROM n`, id, now, now)
	if err != nil {
		t.Fatal(err)
	}
	request := func(query string) []RequestLog {
		t.Helper()
		rec := httptest.NewRecorder()
		app.handleRequestLogs(rec, httptest.NewRequest("GET", "/api/request-logs?limit=500&"+query, nil))
		var payload RequestLogsResponse
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &payload) != nil {
			t.Fatalf("GET: %d %s", rec.Code, rec.Body.String())
		}
		return payload.Logs
	}
	if logs := request("crawlers=hide"); len(logs) != 2 || logs[0].StatusCode != 404 || logs[1].StatusCode != 200 {
		t.Fatalf("filtered: %+v", logs)
	}
	if logs := request("crawlers=hide&exclude=infuse"); len(logs) != 1 || logs[0].StatusCode != 200 {
		t.Fatalf("excluded: %+v", logs)
	}
	if logs := request("crawlers=all"); len(logs) != 500 || logs[0].StatusCode != 429 {
		t.Fatal("unfiltered history changed")
	}
}

func TestTelegramReportCrawlerRanking(t *testing.T) {
	app := newTestApp(t)
	id := crawlerTestSite(t, app, "report")
	now := time.Now()
	for i := 0; i < 6; i++ {
		for j := 0; j < 2; j++ {
			crawlerTestRow(t, app, id, now.UnixMilli(), 200, "192.0.2.4", fmt.Sprintf("crawler%d/1", i), "/")
		}
	}
	crawlerTestRow(t, app, id, now.UnixMilli(), 404, "192.0.2.5", "Infuse/1", "/Items")
	crawlerTestRow(t, app, id, now.UnixMilli(), 200, "192.0.2.4", "Mozilla/5.0 Chrome/120", "/")
	if err := app.db.addTraffic(id, 10, 50); err != nil {
		t.Fatal(err)
	}
	stats, err := app.db.buildTelegramReportStats(now)
	if err != nil || stats.Requests != 14 || stats.UniqueClients != 2 || stats.HistoryTraffic != 60 || len(stats.TopUserAgents) != 1 || stats.TopUserAgents[0].Name != "Infuse/1" || !strings.Contains(buildTelegramReportMessage(stats), "已隐藏浏览器与疑似爬虫") {
		t.Fatalf("filtered: %+v %v", stats, err)
	}
	settings := app.db.currentSystemSettings()
	settings.ReportHideCrawlers = false
	if err := app.db.saveSystemSettings(settings); err != nil {
		t.Fatal(err)
	}
	if stored, err := app.db.loadSystemSettings(); err != nil || stored.ReportHideCrawlers {
		t.Fatalf("report preference not persisted: %v", err)
	}
	all, err := app.db.buildTelegramReportStats(now)
	if err != nil || all.Requests != stats.Requests || all.HistoryTraffic != stats.HistoryTraffic || len(all.TopUserAgents) != 5 || all.TopUserAgents[0].Count != 2 || strings.Contains(buildTelegramReportMessage(all), "已隐藏浏览器与疑似爬虫") {
		t.Fatalf("unfiltered: %+v %v", all, err)
	}
}

func TestRequestLogBrowserFilterKeepsNamedPlayers(t *testing.T) {
	app := newTestApp(t)
	id := crawlerTestSite(t, app, "players")
	for i, ua := range []string{"Mozilla/5.0 Chrome/91", "mozilla/5.0 (iPhone) Safari/15", "SenPlayer/6.2.3", "Infuse/8", "Mozilla/5.0 SenPlayer/6.1", "Mozilla/5.0 Emby Theater/3", ""} {
		crawlerTestRow(t, app, id, 5000, []int{200, 429, 200, 404, 429, 206, 404}[i], "192.0.2.2", ua, "/Items")
	}
	rows, err := app.db.ListRequestLogs(RequestLogFilter{Crawlers: "hide_browser"})
	if err != nil || len(rows) != 5 || rows[0].UserAgent != "" || rows[4].UserAgent != "SenPlayer/6.2.3" {
		t.Fatalf("player rows: %+v %v", rows, err)
	}
}

func TestRequestLogHiddenCount(t *testing.T) {
	app := newTestApp(t)
	site := crawlerTestSite(t, app, "hidden-count")
	at := time.Now().UnixMilli()
	crawlerTestRow(t, app, site, at, 200, "192.0.2.1", "SenPlayer/6.2.3", "/Items")
	crawlerTestRow(t, app, site, at, 200, "192.0.2.2", "Mozilla/5.0 Chrome/100.0", "/")
	crawlerTestRow(t, app, site, at, 200, "192.0.2.3", "ApcosysBot/1.0", "/")
	crawlerTestRow(t, app, site, at, 404, "192.0.2.4", "Mozilla/5.0 Chrome/100.0", "/missing")

	logs, hidden, err := app.db.ListRequestLogsWithHidden(RequestLogFilter{Crawlers: "hide_browser"})
	if err != nil || len(logs) != 1 || hidden != 3 {
		t.Fatalf("hide_browser: logs=%d hidden=%d err=%v", len(logs), hidden, err)
	}
	// Base filters narrow both sides of the subtraction.
	logs, hidden, err = app.db.ListRequestLogsWithHidden(RequestLogFilter{Crawlers: "hide_browser", StatusGroup: "4xx"})
	if err != nil || len(logs) != 0 || hidden != 1 {
		t.Fatalf("hide_browser 4xx: logs=%d hidden=%d err=%v", len(logs), hidden, err)
	}
	// No hide filter: nothing hidden, no extra counting.
	logs, hidden, err = app.db.ListRequestLogsWithHidden(RequestLogFilter{Crawlers: "all"})
	if err != nil || len(logs) != 4 || hidden != 0 {
		t.Fatalf("all: logs=%d hidden=%d err=%v", len(logs), hidden, err)
	}
	// Exclude counts as a hide filter too.
	logs, hidden, err = app.db.ListRequestLogsWithHidden(RequestLogFilter{Crawlers: "all", Exclude: "192.0.2.1"})
	if err != nil || len(logs) != 3 || hidden != 1 {
		t.Fatalf("exclude: logs=%d hidden=%d err=%v", len(logs), hidden, err)
	}
}
