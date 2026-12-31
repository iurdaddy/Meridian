package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 跳转直连： Meridian asks the upstream through the site egress and returns
// the upstream redirect to the client, which pulls the media directly.
// It outranks dynamic discovery and the 302中转 toggle.
func TestRedirectDirectPassthrough(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ingress   string
		prefix    string
		directURL string
	}{
		{"domain-relative", ingressModeHost, "", "/emby/smartstrm?media_id=1"},
		{"path-relative", ingressModePath, "/lewa", "/emby/smartstrm?media_id=1"},
		{"path-absolute", ingressModePath, "/lewa", "ABSOLUTE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newTestApp(t)
			var upstream *httptest.Server
			upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/emby/Items/1/PlaybackInfo":
					direct := tc.directURL
					if direct == "ABSOLUTE" {
						direct = upstream.URL + "/emby/smartstrm?media_id=1"
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, fmt.Sprintf(`{"MediaSources":[{"DirectStreamUrl":%q}]}`, direct))
				case "/emby/smartstrm":
					w.Header().Set("Location", "https://media.vendor.com/movie.mkv?sig=x")
					w.WriteHeader(http.StatusFound)
				default:
					http.NotFound(w, r)
				}
			}))
			defer upstream.Close()
			port := freePort(t)
			publicHost := ""
			if tc.ingress == ingressModeHost {
				publicHost = "site.example.com"
			}
			site, err := app.db.CreateSiteRecord(Site{PublicHost: publicHost,
				Name: "redirect-" + tc.name, ListenPort: port, IngressMode: tc.ingress,
				PathPrefix: tc.prefix, TargetURL: upstream.URL, PlaybackMode: "direct",
				MainVideoStreamMode: mainVideoStreamModeDirect, PlaybackAddressViaMeridian: true, StreamHosts: "[]",
				UAMode: "passthrough", DynamicDiscoveryEnabled: true,
				DynamicProfile: dynamicProfileCompatible, DynamicDiscoverySources: allDynamicDiscoverySources(),
			})
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			releasePort(port)
			if err := app.pm.StartSite(*site); err != nil {
				t.Fatalf("start: %v", err)
			}
			t.Cleanup(func() { _ = app.pm.StopSite(site.ID) })
			app.panelHost = "panel.example.com"
			router := app.publicHostRouter(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("panel")) }))
			host := "site.example.com"
			if tc.ingress == ingressModePath {
				host = "panel.example.com"
			}
			base := "https://" + host + tc.prefix
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, base+"/emby/Items/1/PlaybackInfo", strings.NewReader(`{}`)))
			if rec.Code != http.StatusOK {
				t.Fatalf("playbackinfo status=%d body=%s", rec.Code, rec.Body.String())
			}
			wantURL := tc.prefix + "/emby/smartstrm?media_id=1"
			if !strings.Contains(rec.Body.String(), `"`+wantURL+`"`) {
				t.Fatalf("playbackinfo body=%s, want relative %s via Meridian", rec.Body.String(), wantURL)
			}
			rec2 := httptest.NewRecorder()
			router.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, base+"/emby/smartstrm?media_id=1", nil))
			if rec2.Code != http.StatusFound || rec2.Header().Get("Location") != "https://media.vendor.com/movie.mkv?sig=x" {
				t.Fatalf("smartstrm status=%d location=%q, want 302 passthrough to client", rec2.Code, rec2.Header().Get("Location"))
			}
		})
	}
}

// Route egress with 302中转 on: 跳转直连 still wins, the line's redirect is
// handed to the client instead of being relayed through this host.
func TestRedirectDirectOverridesMediaRelayOnRoute(t *testing.T) {
	app := newTestApp(t)
	route := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/emby/Items/1/PlaybackInfo") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"MediaSources":[{"DirectStreamUrl":"https://upstream.example.com/emby/smartstrm?media_id=1"}]}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/emby/smartstrm") {
			w.Header().Set("Location", "https://relay.example.net/movie.mkv")
			w.WriteHeader(http.StatusPermanentRedirect)
			return
		}
		http.NotFound(w, r)
	}))
	defer route.Close()
	res, err := app.db.db.Exec("INSERT INTO egress_routes (name, url_template, enabled) VALUES (?,?,1)",
		"line", route.URL+"/{upstream}")
	if err != nil {
		t.Fatal(err)
	}
	routeID, _ := res.LastInsertId()
	port := freePort(t)
	site, err := app.db.CreateSiteRecord(Site{
		Name: "redirect-route", ListenPort: port, IngressMode: ingressModePath, PathPrefix: "/lewa",
		TargetURL: "https://upstream.example.com", PlaybackMode: "direct",
		MainVideoStreamMode: mainVideoStreamModeDirect, PlaybackAddressViaMeridian: true, StreamHosts: "[]", UAMode: "passthrough",
		DynamicDiscoveryEnabled: true, DynamicProfile: dynamicProfileCompatible,
		DynamicDiscoverySources: allDynamicDiscoverySources(),
		EgressType:              egressTypeRoute, EgressID: routeID, MediaRedirectRelay: true,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	releasePort(port)
	if err := app.pm.StartSite(*site); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = app.pm.StopSite(site.ID) })
	app.panelHost = "panel.example.com"
	router := app.publicHostRouter(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("panel")) }))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "https://panel.example.com/lewa/emby/Items/1/PlaybackInfo", strings.NewReader(`{}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"/lewa/emby/smartstrm?media_id=1"`) {
		t.Fatalf("playbackinfo status=%d body=%s, want relative URL via Meridian", rec.Code, rec.Body.String())
	}
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "https://panel.example.com/lewa/emby/smartstrm?media_id=1", nil))
	if rec2.Code != http.StatusPermanentRedirect || rec2.Header().Get("Location") != "https://relay.example.net/movie.mkv" {
		t.Fatalf("smartstrm status=%d location=%q, want 308 passthrough despite 302中转 on", rec2.Code, rec2.Header().Get("Location"))
	}
}

// Legacy 跳转直连 sites migrate to 直连播放 + switch on, behavior unchanged.
func TestRedirectModeMigratesToDirectSwitch(t *testing.T) {
	app := newTestApp(t)
	site, err := app.db.CreateSiteRecord(Site{Name: "legacy-redirect", ListenPort: freePort(t),
		IngressMode: ingressModePort, TargetURL: "https://upstream.example.com", PlaybackMode: "direct",
		MainVideoStreamMode: mainVideoStreamModeRedirect, StreamHosts: "[]", UAMode: "passthrough"})
	if err != nil { t.Fatalf("create: %v", err) }
	if site.MainVideoStreamMode != mainVideoStreamModeDirect || !site.PlaybackAddressViaMeridian || !site.redirectDirectPlayback() {
		t.Fatalf("not migrated: mode=%s switch=%v", site.MainVideoStreamMode, site.PlaybackAddressViaMeridian)
	}
	// Simulate a pre-.130 row and reopen migration path via raw update + hydrate.
	if _, err := app.db.db.Exec("UPDATE sites SET main_video_stream_mode='redirect', playback_address_via_meridian=0 WHERE id=?", site.ID); err != nil { t.Fatal(err) }
	got, err := app.db.GetSite(site.ID)
	if err != nil { t.Fatal(err) }
	if got.MainVideoStreamMode != mainVideoStreamModeDirect || !got.PlaybackAddressViaMeridian {
		t.Fatalf("legacy row not presented migrated: mode=%s switch=%v", got.MainVideoStreamMode, got.PlaybackAddressViaMeridian)
	}
}

// Switch on, upstream direct-streams without redirect: Meridian must not
// relay; it answers 302 to the upstream playback URL for client-direct pull.
// Upstream redirect on a main-video path passes through unchanged.
func TestRedirectDirectDirectStreamUpstream(t *testing.T) {
	for _, tc := range []struct{ name string; redirect bool }{
		{"direct-stream", false}, {"redirect", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newTestApp(t)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/emby/Items/1/PlaybackInfo":
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"MediaSources":[{"DirectStreamUrl":"/emby/videos/1/original.mkv?api_key=x"}]}`)
				case "/emby/videos/1/original.mkv":
					if tc.redirect {
						w.Header().Set("Location", "https://media.vendor.com/movie.mkv?sig=x")
						w.WriteHeader(http.StatusFound)
						return
					}
					w.Header().Set("Content-Type", "video/x-matroska")
					w.WriteHeader(http.StatusPartialContent)
					_, _ = w.Write([]byte("0123456789"))
				default:
					http.NotFound(w, r)
				}
			}))
			defer upstream.Close()
			port := freePort(t)
			site, err := app.db.CreateSiteRecord(Site{
				Name: "redirect-" + tc.name, ListenPort: port, IngressMode: ingressModePath, PathPrefix: "/sntp",
				TargetURL: upstream.URL, PlaybackMode: "direct",
				MainVideoStreamMode: mainVideoStreamModeDirect, PlaybackAddressViaMeridian: true, StreamHosts: "[]",
				UAMode: "passthrough", DynamicDiscoveryEnabled: true,
				DynamicProfile: dynamicProfileCompatible, DynamicDiscoverySources: allDynamicDiscoverySources(),
			})
			if err != nil { t.Fatalf("create: %v", err) }
			releasePort(port)
			if err := app.pm.StartSite(*site); err != nil { t.Fatalf("start: %v", err) }
			t.Cleanup(func() { _ = app.pm.StopSite(site.ID) })
			app.panelHost = "panel.example.com"
			router := app.publicHostRouter(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("panel")) }))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://panel.example.com/sntp/emby/videos/1/original.mkv?api_key=x", nil))
			want := upstream.URL + "/emby/videos/1/original.mkv?api_key=x"
			if tc.redirect { want = "https://media.vendor.com/movie.mkv?sig=x" }
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != want {
				t.Fatalf("status=%d location=%q, want 302 to %s (no relay)", rec.Code, rec.Header().Get("Location"), want)
			}
			if rec.Body.Len() != 0 { t.Fatalf("body relayed %d bytes, want none", rec.Body.Len()) }
		})
	}
}
