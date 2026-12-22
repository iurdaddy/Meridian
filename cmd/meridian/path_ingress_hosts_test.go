package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizePathIngressHosts(t *testing.T) {
	got, err := normalizePathIngressHosts(" Emby.Example.COM, media.example.net;emby.example.com ")
	if err != nil {
		t.Fatal(err)
	}
	if got != "emby.example.com,media.example.net" {
		t.Fatalf("normalized hosts = %q", got)
	}
	if _, err := normalizePathIngressHosts("https://emby.example.com"); err == nil {
		t.Fatal("expected scheme host to be rejected")
	}
	if !pathIngressHostMatches(got, "media.example.net") || pathIngressHostMatches(got, "panel.example.com") {
		t.Fatal("host matching is wrong")
	}
}

func TestPathIngressHostRoutesSuffixAndHidesPanel(t *testing.T) {
	app := newTestApp(t)
	app.panelHost = "panel.example.com"
	app.panelListenPort = 9090

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("upstream:" + r.URL.Path))
	}))
	defer upstream.Close()

	settings := app.db.currentSystemSettings()
	settings.PathIngressHosts = "emby.example.com"
	if err := app.db.saveSystemSettings(settings); err != nil {
		t.Fatal(err)
	}

	payload, err := json.Marshal(map[string]any{
		"name":          "msky",
		"ingress_mode":  ingressModePath,
		"path_prefix":   "/msky",
		"target_url":    upstream.URL,
		"ua_mode":       passthroughUAMode,
		"playback_mode": "direct",
	})
	if err != nil {
		t.Fatal(err)
	}
	created := httptest.NewRecorder()
	app.handleSites(created, httptest.NewRequest(http.MethodPost, "/api/sites", bytes.NewReader(payload)))
	if created.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	var site Site
	if err := json.Unmarshal(created.Body.Bytes(), &site); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.pm.StopSite(site.ID) })

	panel := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("panel")) })
	router := app.publicHostRouter(panel)
	serve := func(url string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, url, nil))
		return recorder
	}

	// Known suffix on the ingress domain reaches the upstream, prefix stripped.
	if rec := serve("https://emby.example.com/msky/emby/System/Info/Public"); rec.Code != http.StatusOK || rec.Body.String() != "upstream:/emby/System/Info/Public" {
		t.Fatalf("suffix route status=%d body=%q", rec.Code, rec.Body.String())
	}
	// Suffix root redirects to the slashed form, same as on the panel domain.
	if rec := serve("https://emby.example.com/msky"); rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != "/msky/" {
		t.Fatalf("suffix root status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	// Unknown suffix, root, and panel paths get the plain notice, never the panel.
	for _, url := range []string{
		"https://emby.example.com/",
		"https://emby.example.com/nope/",
		"https://emby.example.com/api/sites",
		"https://emby.example.com/js/app.js",
	} {
		rec := serve(url)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "该后缀未添加路径站点") || strings.Contains(rec.Body.String(), "panel") {
			t.Fatalf("%s status=%d body=%q", url, rec.Code, rec.Body.String())
		}
	}
	// The panel domain still serves the panel and the same suffix.
	if rec := serve("https://panel.example.com/"); rec.Body.String() != "panel" {
		t.Fatalf("panel domain body=%q", rec.Body.String())
	}
	if rec := serve("https://panel.example.com/msky/emby/System/Info/Public"); rec.Code != http.StatusOK {
		t.Fatalf("panel-domain suffix status=%d body=%q", rec.Code, rec.Body.String())
	}
	// With the panel toggle on, root and unknown suffixes fall through to
	// the panel while known suffixes still reach their site.
	settings = app.db.currentSystemSettings()
	settings.PathIngressPanel = true
	if err := app.db.saveSystemSettings(settings); err != nil {
		t.Fatal(err)
	}
	if rec := serve("https://emby.example.com/"); rec.Body.String() != "panel" {
		t.Fatalf("ingress root with panel on body=%q", rec.Body.String())
	}
	if rec := serve("https://emby.example.com/nope/"); rec.Body.String() != "panel" {
		t.Fatalf("unknown suffix with panel on body=%q", rec.Body.String())
	}
	if rec := serve("https://emby.example.com/msky/emby/System/Info/Public"); rec.Code != http.StatusOK || rec.Body.String() != "upstream:/emby/System/Info/Public" {
		t.Fatalf("suffix route with panel on status=%d body=%q", rec.Code, rec.Body.String())
	}
	// Unrelated hosts stay rejected.
	if rec := serve("https://other.example.com/msky/"); rec.Code != http.StatusMisdirectedRequest {
		t.Fatalf("unknown host status=%d", rec.Code)
	}
}

func TestPathIngressHostConflictsRejected(t *testing.T) {
	app := newTestApp(t)
	app.panelHost = "panel.example.com"
	app.panelListenPort = 9090

	save := func(hosts string) *httptest.ResponseRecorder {
		settings := app.db.currentSystemSettings()
		settings.PathIngressHosts = hosts
		body, err := json.Marshal(settings)
		if err != nil {
			t.Fatal(err)
		}
		recorder := httptest.NewRecorder()
		app.handleSystemSettings(recorder, httptest.NewRequest(http.MethodPost, "/api/system-settings", bytes.NewReader(body)))
		return recorder
	}
	if rec := save("panel.example.com"); rec.Code != http.StatusBadRequest {
		t.Fatalf("panel-domain conflict status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := save("emby.example.com"); rec.Code != http.StatusOK {
		t.Fatalf("valid hosts status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := app.db.currentSystemSettings().PathIngressHosts; got != "emby.example.com" {
		t.Fatalf("saved hosts=%q", got)
	}

	// A host-mode site cannot claim a path ingress domain.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer upstream.Close()
	payload, err := json.Marshal(map[string]any{
		"name":          "clash",
		"ingress_mode":  ingressModeHost,
		"public_host":   "emby.example.com",
		"target_url":    upstream.URL,
		"ua_mode":       passthroughUAMode,
		"playback_mode": "direct",
	})
	if err != nil {
		t.Fatal(err)
	}
	created := httptest.NewRecorder()
	app.handleSites(created, httptest.NewRequest(http.MethodPost, "/api/sites", bytes.NewReader(payload)))
	if created.Code != http.StatusBadRequest || !strings.Contains(created.Body.String(), "path ingress") {
		t.Fatalf("site conflict status=%d body=%s", created.Code, created.Body.String())
	}
}

func TestPanelCertificateDomainsIncludeBoundIngressHosts(t *testing.T) {
	settings := PanelSettings{PanelDomain: "panel.example.com", RouteDomain: "example.com"}
	domains := panelACMECertificateDomains(settings, "emby.other.net", "emby.other.net", "*.example.com", "")
	want := []string{"*.example.com", "emby.other.net"}
	if len(domains) != len(want) {
		t.Fatalf("domains = %v, want %v", domains, want)
	}
	for i := range want {
		if domains[i] != want[i] {
			t.Fatalf("domains = %v, want %v", domains, want)
		}
	}
}
