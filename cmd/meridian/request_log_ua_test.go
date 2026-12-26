package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRequestLogUAFilter(t *testing.T) {
	app := newTestApp(t)
	site := crawlerTestSite(t, app, "ua-filter")
	now := time.Now().UnixMilli()
	rows := []string{
		"SenPlayer/6.4.3",
		"SenPlayer/6.2.3",
		"SenPlayer" + "_Download/6.4.3", // variant token, same product
		"Infuse/7.8.1",
		"VidHub/2.0",
		"Fileball/1.5",
		"Hills/3.0",
		"Yamby/1.0",
		"nPlayer/3.12",
		"VLC/3.0.20",
		"Emby Theater/3.0",
		"Jellyfin/10.9",
		"Rex/1.2",
		"EPlayerX/10.0.24",
		"Forward/1.3.18",
		"CapyPlayer/1.1.8",
		"Lenna/1.0.18",
		"RexPlayer/9.9",       // must not match rex
		"ForwardedFor/1.0",    // must not match forward
		"Mozilla/5.0 Rex/1.2", // embedded token, not browser
		"Mozilla/5.0 (Windows NT 10.0) Chrome/120.0",
		"Mozilla/5.0 (iPhone) Safari/604.1",
		"SomeRandomClient/1.0",
		"",
	}
	for _, ua := range rows {
		crawlerTestRow(t, app, site, now, 200, "192.0.2.9", ua, "/Items")
	}
	for _, tc := range []struct {
		ua   string
		want int
	}{
		{"all", len(rows)}, {"", len(rows)},
		{"senplayer", 3}, {"infuse", 1}, {"vidhub", 1}, {"fileball", 1},
		{"hills", 1}, {"yamby", 1},
		// nPlayer/VLC/Jellyfin presets removed: those rows fall into other.
		{"emby", 1}, {"browser", 2}, {"other", 7},
		{"rex", 2}, {"eplayerx", 1}, {"forward", 1}, {"capyplayer", 1}, {"lenna", 1},
	} {
		logs, err := app.db.ListRequestLogs(RequestLogFilter{UA: tc.ua})
		if err != nil || len(logs) != tc.want {
			t.Fatalf("ua=%q: got %d rows, want %d, err=%v", tc.ua, len(logs), tc.want, err)
		}
	}
	// Combined with crawler filter and via HTTP param validation.
	logs, err := app.db.ListRequestLogs(RequestLogFilter{UA: "browser", Crawlers: "hide_browser"})
	if err != nil || len(logs) != 0 {
		t.Fatalf("browser+hide_browser: got %d, err=%v", len(logs), err)
	}
	for _, removed := range []string{"unknown", "nplayer", "vlc", "jellyfin"} {
		rec := httptest.NewRecorder()
		app.handleRequestLogs(rec, httptest.NewRequest("GET", "/api/request-logs?ua="+removed, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid ua param %q: %d", removed, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	rec = httptest.NewRecorder()
	app.handleRequestLogs(rec, httptest.NewRequest("GET", "/api/request-logs?ua=SenPlayer", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("ua param case-insensitive: %d", rec.Code)
	}
}
