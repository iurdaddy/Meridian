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
	app.seedWhitelistOnce("203.0.113.50")
	settings := app.db.currentSystemSettings()
	if !settings.WhitelistSeeded {
		t.Fatal("seed must set the persisted flag")
	}
	entries := splitIPList(settings.IPAllowlist)
	for _, want := range []string{"127.0.0.1", "203.0.113.50"} {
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
	app.seedWhitelistOnce("198.51.100.9")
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
	app.seedWhitelistOnce("192.0.2.1")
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
	// Echo failure falls back to private interface address.
	got = pickServerIPs(parse("10.0.0.213"), func() string { return "" })
	if len(got) != 1 || got[0] != "10.0.0.213" {
		t.Fatalf("private fallback: %v", got)
	}
	// Bogus echo result is ignored.
	got = pickServerIPs(parse("192.168.1.5"), func() string { return "not-an-ip" })
	if len(got) != 1 || got[0] != "192.168.1.5" {
		t.Fatalf("bogus echo: %v", got)
	}
}
