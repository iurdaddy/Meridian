package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// An egress route line may answer PlaybackInfo with a 308 to its own relay
// instead of fetching the upstream. Meridian processes PlaybackInfo itself,
// so the transport must follow that redirect preserving method, body and
// auth headers; otherwise the structured-response rewriter fails as 502.
func TestEgressPlaybackInfoFollows308PreservingPost(t *testing.T) {
	var relayMethod, relayBody, relayAuth string
	transport := &redirectFollowTransport{
		egressRouteAuthority: "https://proxy.example.com",
		base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Host {
			case "proxy.example.com":
				return &http.Response{
					StatusCode: http.StatusPermanentRedirect,
					Header:     http.Header{"Location": []string{"https://relay.example.net/https://upstream.example.com/emby/Items/1/PlaybackInfo"}},
					Body:       http.NoBody,
					Request:    req,
				}, nil
			case "relay.example.net":
				relayMethod = req.Method
				relayAuth = req.Header.Get("X-Emby-Token")
				body, _ := io.ReadAll(req.Body)
				relayBody = string(body)
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"MediaSources":[]}`)),
					Request:    req,
				}, nil
			default:
				t.Fatalf("unexpected host %s", req.URL.Host)
				return nil, nil
			}
		}),
	}
	ctx := context.WithValue(context.Background(), dynamicExpectedStructuredSourceContextKey{}, dynamicDiscoverySourcePlaybackInfo)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://proxy.example.com/https://upstream.example.com/emby/Items/1/PlaybackInfo",
		io.NopCloser(strings.NewReader(`{"DeviceProfile":{}}`)))
	if err != nil {
		t.Fatal(err)
	}
	req.GetBody = nil // server requests arrive without a replay contract
	req.Header.Set("X-Emby-Token", "secret-token")
	req.Header.Set("Content-Type", "application/json")

	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 after following egress 308", resp.StatusCode)
	}
	if relayMethod != http.MethodPost {
		t.Fatalf("relay method = %s, want POST preserved across 308", relayMethod)
	}
	if relayBody != `{"DeviceProfile":{}}` {
		t.Fatalf("relay body = %q, want original PlaybackInfo body", relayBody)
	}
	if relayAuth != "secret-token" {
		t.Fatalf("relay auth header = %q, want client token carried to relay", relayAuth)
	}
}

// Ordinary requests through the egress line keep passing the redirect to
// the player, which follows it to the relay itself.
func TestEgressOrdinaryRequestPassesRedirectThrough(t *testing.T) {
	transport := &redirectFollowTransport{
		egressRouteAuthority: "https://proxy.example.com",
		base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusPermanentRedirect,
				Header:     http.Header{"Location": []string{"https://relay.example.net/stream"}},
				Body:       http.NoBody,
				Request:    req,
			}, nil
		}),
	}
	req, err := http.NewRequest(http.MethodGet, "https://proxy.example.com/https://upstream.example.com/emby/Videos/1/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPermanentRedirect {
		t.Fatalf("status = %d, want 308 passed through to player", resp.StatusCode)
	}
}

// With 媒体跳转经本机中转 on, a media GET answered with a 308 by the
// egress line is followed internally, preserving Range, so the content
// streams through this host and is counted in traffic.
func TestEgressMediaRedirectRelayFollows308WithRange(t *testing.T) {
	var relayRange string
	transport := &redirectFollowTransport{
		egressRouteAuthority:     "https://proxy.example.com",
		egressMediaRedirectRelay: true,
		base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Host {
			case "proxy.example.com":
				return &http.Response{
					StatusCode: http.StatusPermanentRedirect,
					Header:     http.Header{"Location": []string{"https://relay.example.net/media/movie.mkv"}},
					Body:       http.NoBody,
					Request:    req,
				}, nil
			case "relay.example.net":
				relayRange = req.Header.Get("Range")
				return &http.Response{
					StatusCode: http.StatusPartialContent,
					Header:     http.Header{"Content-Range": []string{"bytes 100-199/1000"}},
					Body:       io.NopCloser(strings.NewReader(strings.Repeat("x", 100))),
					Request:    req,
				}, nil
			default:
				t.Fatalf("unexpected host %s", req.URL.Host)
				return nil, nil
			}
		}),
	}
	req, err := http.NewRequest(http.MethodGet, "https://proxy.example.com/https://upstream.example.com/emby/videos/1/original.mkv", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=100-199")
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206 after following egress 308", resp.StatusCode)
	}
	if relayRange != "bytes=100-199" {
		t.Fatalf("relay Range = %q, want preserved", relayRange)
	}
	body, _ := io.ReadAll(resp.Body)
	if len(body) != 100 {
		t.Fatalf("body len = %d, want 100", len(body))
	}
}

// 媒体302经VPS中转 is per-site (.117): two sites on the same route
// resolve independently, and the toggle persists on the site record.
func TestMediaRedirectRelayPerSiteSameRoute(t *testing.T) {
	app := newTestApp(t)
	res, err := app.db.db.Exec("INSERT INTO egress_routes (name, url_template, enabled) VALUES (?,?,1)",
		"shared line", "https://proxy.example.com/{upstream}")
	if err != nil {
		t.Fatal(err)
	}
	routeID, _ := res.LastInsertId()
	mk := func(name, prefix string, relay bool) Site {
		site, err := app.db.CreateSiteRecord(Site{
			Name: name, ListenPort: freePort(t), PathPrefix: prefix, IngressMode: "path",
			TargetURL: "https://upstream.example.com", UAMode: "passthrough",
			EgressType: egressTypeRoute, EgressID: routeID, MediaRedirectRelay: relay,
		})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		stored, err := app.db.GetSite(site.ID)
		if err != nil {
			t.Fatal(err)
		}
		if stored.MediaRedirectRelay != relay {
			t.Fatalf("%s stored relay = %v, want %v", name, stored.MediaRedirectRelay, relay)
		}
		return *stored
	}
	on := mk("relay-on", "/on", true)
	off := mk("relay-off", "/off", false)
	egOn, err := app.pm.resolveSiteEgress(on)
	if err != nil {
		t.Fatal(err)
	}
	egOff, err := app.pm.resolveSiteEgress(off)
	if err != nil {
		t.Fatal(err)
	}
	if !egOn.mediaRedirectRelay || egOff.mediaRedirectRelay {
		t.Fatalf("resolved relay on=%v off=%v, want true/false", egOn.mediaRedirectRelay, egOff.mediaRedirectRelay)
	}
	// Route table no longer carries the toggle.
	var routeCols int
	if err := app.db.db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('egress_routes') WHERE name='media_redirect_relay'").Scan(&routeCols); err != nil {
		t.Fatal(err)
	}
	if routeCols != 0 {
		t.Fatal("egress_routes still has media_redirect_relay column")
	}
}
