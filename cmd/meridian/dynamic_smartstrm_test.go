package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Vendor smartstrm playback endpoints must be relayed by dynamic discovery
// on domain and suffix sites alike, whether PlaybackInfo issued a relative
// or absolute DirectStreamUrl. Regression: suffix sites dropped the dynamic
// route Location, and smartstrm was not a known playback redirect endpoint.
func TestSmartstrmDynamicDiscoveryRelay(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ingress   string
		prefix    string
		directURL string
	}{
		{"domain-relative", ingressModeHost, "", "/emby/smartstrm?media_id=1"},
		{"path-relative", ingressModePath, "/lewa", "/emby/smartstrm?media_id=1"},
		{"domain-absolute", ingressModeHost, "", "ABSOLUTE"},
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
				Name: "smartstrm-" + tc.name, ListenPort: port, IngressMode: tc.ingress,
				PathPrefix: tc.prefix,
				TargetURL:  upstream.URL, PlaybackMode: "direct", StreamHosts: "[]",
				UAMode: "passthrough", DynamicDiscoveryEnabled: true,
				DynamicProfile: dynamicProfileCompatible, DynamicDiscoverySources: allDynamicDiscoverySources(),
			})
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			key := bytes.Repeat([]byte{0x5a}, 32)
			if err := app.pm.ConfigureDynamicDiscovery(key, "panel.example.com", 9090, func() ([]net.Addr, error) { return nil, nil }); err != nil {
				t.Fatal(err)
			}
			app.dynamicRouteKey = append([]byte(nil), key...)
			app.pm.dynamicRuntime.resolver = dynamicIPResolverFunc(func(_ context.Context, host string) ([]net.IPAddr, error) {
				return []net.IPAddr{{IP: net.ParseIP("1.1.1.1")}}, nil
			})
			captures := make(chan redirectRuntimeDialCapture, 1)
			app.pm.dynamicTransportFactory = redirectRuntimeFactory(captures, func(*http.Request) string {
				return "HTTP/1.1 206 Partial Content\r\nContent-Type: video/mp4\r\nContent-Length: 8\r\n\r\nmovie-ok"
			})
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
			rec2 := httptest.NewRecorder()
			router.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, base+"/emby/smartstrm?media_id=1", nil))
			if rec2.Code != http.StatusPartialContent || rec2.Body.String() != "movie-ok" {
				t.Fatalf("smartstrm status=%d location=%q body=%s, want relayed 206", rec2.Code, rec2.Header().Get("Location"), rec2.Body.String())
			}
			select {
			case c := <-captures:
				if c.request.URL.RequestURI() != "/movie.mkv?sig=x" {
					t.Fatalf("dynamic dial uri=%s", c.request.URL.RequestURI())
				}
			case <-time.After(2 * time.Second):
				t.Fatal("dynamic discovery did not dial the redirect target")
			}
		})
	}
}
