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

func TestSeedWhitelistOnce(t *testing.T) {
	app := newTestApp(t)
	if app.db.currentSystemSettings().WhitelistSeeded {
		t.Fatal("fresh settings must not be marked seeded")
	}
	app.seedWhitelistOnce(seedRequest("203.0.113.50"))
	settings := app.db.currentSystemSettings()
	if !settings.WhitelistSeeded {
		t.Fatal("seed must set the persisted flag")
	}
	entries := splitIPList(settings.IPAllowlist)
	for _, want := range []string{"203.0.113.50"} {
		found := false
		for _, entry := range entries {
			if entry == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("allowlist %q missing %s", settings.IPAllowlist, want)
		}
	}
	for _, entry := range entries {
		if entry == "127.0.0.1" || entry == "::1" {
			t.Fatalf("loopback must not be seeded, got %q", settings.IPAllowlist)
		}
	}
	// No duplicates, every entry canonical.
	seen := map[string]bool{}
	for _, entry := range entries {
		if seen[entry] {
			t.Fatalf("duplicate allowlist entry %s", entry)
		}
		seen[entry] = true
		if canonical, _, err := parseIPOrCIDR(entry); err != nil || canonical != entry {
			t.Fatalf("entry %q not canonical: %q %v", entry, canonical, err)
		}
	}
	// Operator removes everything; later logins must not re-add.
	settings.IPAllowlist = ""
	if err := app.db.saveSystemSettings(settings); err != nil {
		t.Fatal(err)
	}
	app.seedWhitelistOnce(seedRequest("198.51.100.9"))
	after := app.db.currentSystemSettings()
	if after.IPAllowlist != "" || !after.WhitelistSeeded {
		t.Fatalf("seed must run once only, got allowlist=%q seeded=%v", after.IPAllowlist, after.WhitelistSeeded)
	}
	// Flag and allowlist survive a reload from the database.
	loaded, err := app.db.loadSystemSettings()
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.WhitelistSeeded {
		t.Fatal("whitelist_seeded must persist in the database")
	}
}

func TestSeedWhitelistKeepsExistingEntries(t *testing.T) {
	app := newTestApp(t)
	settings := app.db.currentSystemSettings()
	settings.IPAllowlist = "192.0.2.1\n127.0.0.1"
	if err := app.db.saveSystemSettings(settings); err != nil {
		t.Fatal(err)
	}
	app.seedWhitelistOnce(seedRequest("192.0.2.1"))
	entries := splitIPList(app.db.currentSystemSettings().IPAllowlist)
	count := map[string]int{}
	for _, entry := range entries {
		count[entry]++
	}
	if count["192.0.2.1"] != 1 || count["127.0.0.1"] != 1 {
		t.Fatalf("existing entries must be kept once, got %v", entries)
	}
}

func TestPickServerIPs(t *testing.T) {
	parse := func(values ...string) []net.IP {
		var out []net.IP
		for _, value := range values {
			out = append(out, net.ParseIP(value))
		}
		return out
	}
	// Public interface address wins, echo not consulted.
	got := pickServerIPs(parse("203.0.113.10", "172.17.0.1"), func() string { return "198.51.100.1" })
	if len(got) != 1 || got[0] != "203.0.113.10" {
		t.Fatalf("public interface: %v", got)
	}
	// NAT: private interface only, echo provides the public IP.
	got = pickServerIPs(parse("10.0.0.213"), func() string { return "203.0.113.20" })
	if len(got) != 1 || got[0] != "203.0.113.20" {
		t.Fatalf("nat echo: %v", got)
	}
	// Echo failure seeds no server address (public IPv4 only).
	got = pickServerIPs(parse("10.0.0.213"), func() string { return "" })
	if len(got) != 0 {
		t.Fatalf("private fallback must be empty: %v", got)
	}
	// Bogus echo result is ignored.
	got = pickServerIPs(parse("192.168.1.5"), func() string { return "not-an-ip" })
	if len(got) != 0 {
		t.Fatalf("bogus echo: %v", got)
	}
	// IPv6 interface/echo addresses are not seeded.
	got = pickServerIPs(parse("2001:db8::1"), func() string { return "2001:db8::2" })
	if len(got) != 0 {
		t.Fatalf("ipv6 server address must not seed: %v", got)
	}
}

func seedRequest(clientIP string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "https://example.com/api/auth/login", nil)
	req.RemoteAddr = clientIP + ":1234"
	if strings.Contains(clientIP, ":") {
		req.RemoteAddr = "[" + clientIP + "]:1234"
	}
	return req
}

func TestFirstLoginIPPrefersIPv4(t *testing.T) {
	trusted, err := parseTrustedProxyCIDRs("")
	if err != nil {
		t.Fatal(err)
	}
	// IPv6 primary with a real IPv4 in the forwarding chain: IPv4 wins.
	req := seedRequest("127.0.0.1")
	req.Header.Set("X-Real-IP", "2001:db8::10")
	req.Header.Set("X-Forwarded-For", "203.0.113.50, 2001:db8::10")
	if got := firstLoginIP(req, trusted); got != "203.0.113.50" {
		t.Fatalf("ipv4 preference: %q", got)
	}
	// Cloudflare edge IPv4 in the chain is skipped, IPv6 /64 kept.
	req.Header.Set("X-Forwarded-For", "172.64.10.20, 2001:db8::10")
	if got := firstLoginIP(req, trusted); got != "2001:db8::/64" {
		t.Fatalf("edge address must be skipped: %q", got)
	}
	// No IPv4 anywhere: IPv6 seeded as its /64 network.
	req.Header.Del("X-Forwarded-For")
	if got := firstLoginIP(req, trusted); got != "2001:db8::/64" {
		t.Fatalf("ipv6 /64 fallback: %q", got)
	}
	// IPv4 primary is used directly.
	req.Header.Set("X-Real-IP", "198.51.100.7")
	if got := firstLoginIP(req, trusted); got != "198.51.100.7" {
		t.Fatalf("ipv4 primary: %q", got)
	}
	// Untrusted peer: forwarding headers are ignored.
	req = seedRequest("2001:db8::99")
	req.Header.Set("X-Forwarded-For", "203.0.113.50")
	if got := firstLoginIP(req, trusted); got != "2001:db8::/64" {
		t.Fatalf("untrusted headers must be ignored: %q", got)
	}
}

func TestIPv6Slash64(t *testing.T) {
	for input, want := range map[string]string{
		"2001:db8:1:2:3:4:5:6":   "2001:db8:1:2::/64",
		"2001:db8:1:2::":          "2001:db8:1:2::/64",
		"2001:db8:1:2::1%eth0":    "2001:db8:1:2::/64",
		"fe80::1%en0":             "fe80::/64",
		"203.0.113.50":            "",
	} {
		raw := input
		ip := net.ParseIP(raw)
		if ip == nil {
			// Zone forms do not parse directly; strip like the caller does.
			if zone := strings.Index(raw, "%"); zone >= 0 {
				ip = net.ParseIP(raw[:zone])
			}
		}
		if got := ipv6Slash64(ip); got != want {
			t.Errorf("ipv6Slash64(%q) = %q, want %q", input, got, want)
		}
	}
	if got := ipv6Slash64(nil); got != "" {
		t.Errorf("nil must yield empty, got %q", got)
	}
	// Zone identifier on the primary identity is stripped before parsing.
	trusted, err := parseTrustedProxyCIDRs("")
	if err != nil {
		t.Fatal(err)
	}
	req := seedRequest("127.0.0.1")
	req.Header.Set("X-Real-IP", "2001:db8:1:2::5")
	if got := firstLoginIP(req, trusted); got != "2001:db8:1:2::/64" {
		t.Fatalf("ipv6 /64 derivation: %q", got)
	}
}
