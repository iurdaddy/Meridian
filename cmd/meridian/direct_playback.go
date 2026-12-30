package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Direct playback keeps media URLs outside Meridian, including relative Emby
// URLs that would otherwise lose a shared ingress prefix in some clients.
// Metadata, artwork, authentication and playback-state APIs still use the proxy.
// rewriteSiteStructuredResponse handles PlaybackInfo URL shaping per mode:
// proxy = dynamic discovery relay, direct = absolute upstream URL to the
// client, redirect （跳转直连） = relative URL via Meridian so Meridian asks
// the upstream through the site egress and returns its 302 to the client.
func rewriteSiteStructuredResponse(resp *http.Response, mode string, issuer *dynamicCapabilityIssuer, rewriteRelative bool, source string, pathPrefix string, upstreamBasePath string, askAuthorities map[string]bool) error {
	if mode == mainVideoStreamModeProxy {
		return rewriteDynamicStructuredResponseExpected(resp, issuer, rewriteRelative, source, 0, false)
	}
	if source != dynamicDiscoverySourcePlaybackInfo || resp.StatusCode < 200 || resp.StatusCode >= 300 || resp.Body == nil || resp.Request == nil || resp.Request.URL == nil {
		return nil
	}
	const limit = 16 << 20
	var reader io.Reader = resp.Body
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		decoded, err := gzip.NewReader(resp.Body)
		if err != nil {
			return err
		}
		defer decoded.Close()
		reader = decoded
	} else if encoding := resp.Header.Get("Content-Encoding"); encoding != "" && encoding != "identity" {
		return errors.New("unsupported PlaybackInfo encoding")
	}
	body, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return err
	}
	if len(body) > limit {
		return errors.New("PlaybackInfo response too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var payload any
	if err := decoder.Decode(&payload); err != nil {
		return errors.New("invalid PlaybackInfo response")
	}
	base := *resp.Request.URL
	base.RawQuery = ""
	base.Fragment = ""
	base.User = nil
	if mode == mainVideoStreamModeRedirect {
		rewriteRedirectDirectPlaybackURLs(payload, &base, pathPrefix, upstreamBasePath, askAuthorities, 0)
	} else {
		rewriteDirectPlaybackURLs(payload, &base, 0)
	}
	rewritten, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(rewritten))
	resp.ContentLength = int64(len(rewritten))
	resp.Uncompressed = true
	for _, header := range []string{"Content-Encoding", "ETag", "Content-MD5", "Content-Range"} {
		resp.Header.Del(header)
	}
	resp.Header.Set("Content-Length", strconv.Itoa(len(rewritten)))
	return nil
}

func rewriteDirectPlaybackURLs(value any, base *url.URL, depth int) {
	if depth > 64 {
		return
	}
	switch item := value.(type) {
	case map[string]any:
		for key, child := range item {
			if strings.EqualFold(key, "RequiredHttpHeaders") {
				continue
			}
			if strings.EqualFold(key, "DirectStreamUrl") || strings.EqualFold(key, "TranscodingUrl") {
				if raw, ok := child.(string); ok && raw != "" && !strings.ContainsAny(raw, "\\\r\n") {
					parsed, err := url.Parse(raw)
					if err == nil && parsed.User == nil {
						resolved := base.ResolveReference(parsed)
						if resolved.Scheme == "http" || resolved.Scheme == "https" {
							item[key] = resolved.String()
						}
					}
				}
			} else {
				rewriteDirectPlaybackURLs(child, base, depth+1)
			}
		}
	case []any:
		for _, child := range item {
			rewriteDirectPlaybackURLs(child, base, depth+1)
		}
	}
}

// rewriteRedirectDirectPlaybackURLs keeps playback URLs on Meridian: an
// absolute URL on the upstream (or egress route) authority becomes a
// relative path (with the ingress prefix), so the client asks Meridian,
// Meridian asks the upstream via the site egress, and the upstream 302
// Location is passed back for the client to pull directly. External
// absolute URLs are already direct and stay untouched.
func rewriteRedirectDirectPlaybackURLs(value any, base *url.URL, pathPrefix string, upstreamBasePath string, askAuthorities map[string]bool, depth int) {
	if depth > 64 {
		return
	}
	switch item := value.(type) {
	case map[string]any:
		for key, child := range item {
			if strings.EqualFold(key, "RequiredHttpHeaders") {
				continue
			}
			if strings.EqualFold(key, "DirectStreamUrl") || strings.EqualFold(key, "TranscodingUrl") {
				raw, ok := child.(string)
				if !ok || raw == "" || strings.ContainsAny(raw, "\\\r\n") {
					continue
				}
				parsed, err := url.Parse(raw)
				if err != nil || parsed.User != nil {
					continue
				}
				if parsed.IsAbs() || parsed.Host != "" {
					if !askAuthorities[redirectHostKey(parsed)] {
						continue
					}
					parsed.Scheme = ""
					parsed.Host = ""
				}
				if parsed.Path == "" || !strings.HasPrefix(parsed.Path, "/") {
					continue
				}
				parsed.Path = addIngressPathPrefix(stripUpstreamBasePath(parsed.Path, upstreamBasePath), pathPrefix)
				parsed.RawPath = ""
				item[key] = parsed.String()
			} else {
				rewriteRedirectDirectPlaybackURLs(child, base, pathPrefix, upstreamBasePath, askAuthorities, depth+1)
			}
		}
	case []any:
		for _, child := range item {
			rewriteRedirectDirectPlaybackURLs(child, base, pathPrefix, upstreamBasePath, askAuthorities, depth+1)
		}
	}
}
