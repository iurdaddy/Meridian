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
