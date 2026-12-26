package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAccessControlIPMatching(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	settings := SystemSettings{
		IPAllowlist: "203.0.113.10\n2001:db8::/32",
		IPBlocklist: `[
			{"ip_or_cidr":"203.0.113.0/24","expires_at_unix":0},
			{"ip_or_cidr":"198.51.100.7","expires_at_unix":1799999999},
			{"ip_or_cidr":"2001:db8:1::5","expires_at_unix":0}
		]`,
		GeoRestrictionMode: geoRestrictionOff,
	}
	cases := []struct {
		ip      string
		allowed bool
		why     string
	}{
		{"203.0.113.10", true, "allowlist beats blocklist CIDR"},
		{"203.0.113.99", false, "inside blocked CIDR"},
		{"198.51.100.7", true, "expired block entry ignored"},
		{"198.51.100.8", true, "unlisted"},
		{"2001:db8:1::5", true, "allowlist v6 CIDR beats blocklist"},
		{"2001:db9::1", true, "unlisted v6"},
	}
	for _, tc := range cases {
		if got := accessAllowed(settings, net.ParseIP(tc.ip), "", true, now); got != tc.allowed {
			t.Errorf("%s (%s): allowed=%v want %v", tc.ip, tc.why, got, tc.allowed)
		}
	}
	// IPv4-mapped IPv6 form matches the IPv4 entry.
	if accessAllowed(settings, net.ParseIP("::ffff:203.0.113.99"), "", true, now) {
		t.Error("ipv4-mapped address should match blocked IPv4 CIDR")
	}
}

func TestAccessControlGeoModes(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	ip := net.ParseIP("198.51.100.20")
	allow := SystemSettings{GeoRestrictionMode: geoRestrictionAllow, GeoCountries: "CN,TW"}
	if !accessAllowed(allow, ip, "CN", true, now) || accessAllowed(allow, ip, "JP", true, now) {
		t.Error("allow mode: CN passes, JP blocked")
	}
	if !accessAllowed(allow, ip, "", true, now) || !accessAllowed(allow, ip, "XX", true, now) {
		t.Error("allow mode: unknown country passes")
	}
	if !accessAllowed(allow, ip, "JP", false, now) {
		t.Error("panel route must skip country restriction")
	}
	block := SystemSettings{GeoRestrictionMode: geoRestrictionBlock, GeoCountries: "JP,US"}
	if accessAllowed(block, ip, "us", true, now) || !accessAllowed(block, ip, "TW", true, now) {
		t.Error("block mode: US blocked (case-insensitive), TW passes")
	}
	// Allowlist bypasses region too.
	allow.IPAllowlist = "198.51.100.20"
	if !accessAllowed(allow, ip, "JP", true, now) {
		t.Error("allowlist should bypass region restriction")
	}
}

func TestAccessControlNormalization(t *testing.T) {
	if _, err := normalizeIPAllowlist("203.0.113.1\nnot-an-ip"); err == nil {
		t.Error("invalid allowlist entry must be rejected")
	}
	got, err := normalizeIPAllowlist("203.0.113.99/24, 203.0.113.0/24\n198.51.100.1")
	if err != nil || got != "203.0.113.0/24\n198.51.100.1" {
		t.Errorf("allowlist canonicalize/dedupe: %q err=%v", got, err)
	}
	now := time.Unix(1_800_000_000, 0)
	pruned, err := normalizeIPBlocklist(`[{"ip_or_cidr":"198.51.100.7","expires_at_unix":1799999999}]`, now)
	if err != nil || pruned != "" {
		t.Errorf("expired entries pruned on save: %q err=%v", pruned, err)
	}
	if _, err := normalizeIPBlocklist(`[{"ip_or_cidr":"bogus"}]`, now); err == nil {
		t.Error("invalid blocklist entry must be rejected")
	}
	mode, countries, err := normalizeGeoRestriction("allow", "tw, CN, tw")
	if err != nil || mode != "allow" || countries != "CN,TW" {
		t.Errorf("geo normalize: %q %q err=%v", mode, countries, err)
	}
	if _, _, err := normalizeGeoRestriction("allow", ""); err == nil {
		t.Error("allow mode without countries must be rejected")
	}
	if _, _, err := normalizeGeoRestriction("off", "C1"); err == nil {
		t.Error("invalid country code must be rejected")
	}
}

func TestAccessControlSettingsRoundTrip(t *testing.T) {
	app := newTestApp(t)
	db := app.db
	settings := db.currentSystemSettings()
	settings.IPAllowlist = "203.0.113.10"
	settings.IPBlocklist = `[{"ip_or_cidr":"198.51.100.0/24","expires_at_unix":0,"note":"test","created_at":1}]`
	settings.GeoRestrictionMode = geoRestrictionAllow
	settings.GeoCountries = "CN,TW"
	if err := db.saveSystemSettings(settings); err != nil {
		t.Fatalf("save: %v", err)
	}
	loaded, err := db.loadSystemSettings()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.IPAllowlist != settings.IPAllowlist || loaded.GeoRestrictionMode != "allow" || loaded.GeoCountries != "CN,TW" {
		t.Errorf("round trip mismatch: %+v", loaded)
	}
	if !strings.Contains(loaded.IPBlocklist, "198.51.100.0/24") {
		t.Errorf("blocklist round trip: %q", loaded.IPBlocklist)
	}
}

func TestRequestCountryCodeTrust(t *testing.T) {
	trusted, err := parseTrustedProxyCIDRs("")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "https://example.com/", nil)
	req.Header.Set("CF-IPCountry", "jp")
	req.RemoteAddr = "127.0.0.1:1234"
	if got := requestCountryCode(req, trusted); got != "JP" {
		t.Errorf("trusted peer country: %q", got)
	}
	req.RemoteAddr = "198.51.100.9:1234"
	if got := requestCountryCode(req, trusted); got != "" {
		t.Errorf("untrusted peer must not supply country, got %q", got)
	}
}
