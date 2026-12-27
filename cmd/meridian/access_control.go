package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Access control: IP allowlist/blocklist plus optional country restriction
// for Emby site routes. The allowlist always wins; the blocklist applies to
// site routes and the panel; country restriction applies to site routes only
// so the operator cannot lock themselves out of the panel by region.

type ipBlockEntry struct {
	IPOrCIDR  string `json:"ip_or_cidr"`
	ExpiresAt int64  `json:"expires_at_unix"` // 0 = permanent
	Note      string `json:"note,omitempty"`
	CreatedAt int64  `json:"created_at,omitempty"`
	Source    string `json:"source,omitempty"` // manual | log | auto_ban
}

const (
	geoRestrictionOff   = "off"
	geoRestrictionAllow = "allow"
	geoRestrictionBlock = "block"
)

// parseIPOrCIDR validates a single IP or CIDR and returns its canonical form
// plus a matcher. Host bits in a CIDR are masked off.
func parseIPOrCIDR(raw string) (string, func(net.IP) bool, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil, fmt.Errorf("IP 或网段不能为空")
	}
	if strings.Contains(value, "/") {
		_, network, err := net.ParseCIDR(value)
		if err != nil {
			return "", nil, fmt.Errorf("无效的网段 %q", raw)
		}
		return network.String(), func(ip net.IP) bool {
			return ip != nil && network.Contains(normalizeIP(ip))
		}, nil
	}
	ip := net.ParseIP(value)
	if ip == nil {
		return "", nil, fmt.Errorf("无效的 IP %q", raw)
	}
	ip = normalizeIP(ip)
	return ip.String(), func(candidate net.IP) bool {
		return candidate != nil && normalizeIP(candidate).Equal(ip)
	}, nil
}

func normalizeIP(ip net.IP) net.IP {
	if v4 := ip.To4(); v4 != nil {
		return v4
	}
	return ip
}

func splitIPList(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == ';' || r == ' ' || r == '\t'
	})
	out := fields[:0]
	for _, field := range fields {
		if trimmed := strings.TrimSpace(field); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// normalizeIPAllowlist validates and canonicalizes the allowlist text
// (one IP/CIDR per line). Duplicates are dropped, order preserved.
func normalizeIPAllowlist(raw string) (string, error) {
	seen := map[string]bool{}
	var lines []string
	for _, entry := range splitIPList(raw) {
		canonical, _, err := parseIPOrCIDR(entry)
		if err != nil {
			return "", fmt.Errorf("白名单有误：%w", err)
		}
		if seen[canonical] {
			continue
		}
		seen[canonical] = true
		lines = append(lines, canonical)
	}
	if len(lines) > 256 {
		return "", fmt.Errorf("白名单最多 256 条")
	}
	return strings.Join(lines, "\n"), nil
}

// normalizeIPBlocklist validates the blocklist JSON, drops expired entries,
// and returns canonical JSON (empty string when no entries remain).
func normalizeIPBlocklist(raw string, now time.Time) (string, error) {
	entries, err := parseIPBlocklist(raw)
	if err != nil {
		return "", err
	}
	kept := entries[:0]
	for _, entry := range entries {
		if entry.ExpiresAt > 0 && entry.ExpiresAt <= now.Unix() {
			continue
		}
		kept = append(kept, entry)
	}
	if len(kept) == 0 {
		return "", nil
	}
	if len(kept) > 1024 {
		return "", fmt.Errorf("黑名单最多 1024 条")
	}
	encoded, err := json.Marshal(kept)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func parseIPBlocklist(raw string) ([]ipBlockEntry, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var entries []ipBlockEntry
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return nil, fmt.Errorf("黑名单数据格式有误")
	}
	for i := range entries {
		canonical, _, err := parseIPOrCIDR(entries[i].IPOrCIDR)
		if err != nil {
			return nil, fmt.Errorf("黑名单有误：%w", err)
		}
		entries[i].IPOrCIDR = canonical
		entries[i].Note = strings.TrimSpace(entries[i].Note)
		if len([]rune(entries[i].Note)) > 100 {
			return nil, fmt.Errorf("黑名单备注最多 100 个字")
		}
		if entries[i].ExpiresAt < 0 {
			return nil, fmt.Errorf("黑名单到期时间有误")
		}
	}
	return entries, nil
}

func normalizeGeoRestriction(mode, countries string) (string, string, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = geoRestrictionOff
	}
	if mode != geoRestrictionOff && mode != geoRestrictionAllow && mode != geoRestrictionBlock {
		return "", "", fmt.Errorf("geo_restriction_mode must be off, allow or block")
	}
	seen := map[string]bool{}
	var codes []string
	for _, field := range splitIPList(countries) {
		code := strings.ToUpper(field)
		if len(code) != 2 || code[0] < 'A' || code[0] > 'Z' || code[1] < 'A' || code[1] > 'Z' {
			return "", "", fmt.Errorf("无效的地区代码 %q（应为两位字母，如 CN、TW）", field)
		}
		if seen[code] {
			continue
		}
		seen[code] = true
		codes = append(codes, code)
	}
	sort.Strings(codes)
	if mode != geoRestrictionOff && len(codes) == 0 {
		return "", "", fmt.Errorf("开启地区限制时至少选择一个地区")
	}
	return mode, strings.Join(codes, ","), nil
}

func ipMatchesList(ip net.IP, entries []string) bool {
	if ip == nil {
		return false
	}
	for _, entry := range entries {
		if _, match, err := parseIPOrCIDR(entry); err == nil && match(ip) {
			return true
		}
	}
	return false
}

// accessAllowed decides whether a request may proceed. siteRoute enables the
// country check; panel routes skip it. country is the Cloudflare country
// code ("" or "XX" when unknown, which always passes the country check).
func accessAllowed(settings SystemSettings, clientIP net.IP, country string, siteRoute bool, now time.Time) bool {
	if clientIP != nil && ipMatchesList(clientIP, splitIPList(settings.IPAllowlist)) {
		return true
	}
	if clientIP != nil {
		if entries, err := parseIPBlocklist(settings.IPBlocklist); err == nil {
			for _, entry := range entries {
				if entry.ExpiresAt > 0 && entry.ExpiresAt <= now.Unix() {
					continue
				}
				if _, match, err := parseIPOrCIDR(entry.IPOrCIDR); err == nil && match(clientIP) {
					return false
				}
			}
		}
	}
	if !siteRoute || settings.GeoRestrictionMode == geoRestrictionOff || settings.GeoRestrictionMode == "" {
		return true
	}
	country = strings.ToUpper(strings.TrimSpace(country))
	if len(country) != 2 || country == "XX" || country == "T1" {
		return true
	}
	listed := false
	for _, code := range splitIPList(settings.GeoCountries) {
		if strings.EqualFold(code, country) {
			listed = true
			break
		}
	}
	if settings.GeoRestrictionMode == geoRestrictionAllow {
		return listed
	}
	return !listed
}

// requestCountryCode returns the Cloudflare country code, but only when the
// direct peer is a trusted proxy; otherwise a client could forge the header
// to bypass the region restriction on directly exposed ports.
func requestCountryCode(r *http.Request, trustedProxies []*net.IPNet) string {
	if r == nil || !isTrustedProxy(remoteAddressIP(r.RemoteAddr), trustedProxies) {
		return ""
	}
	code := strings.ToUpper(strings.TrimSpace(r.Header.Get("CF-IPCountry")))
	if len(code) != 2 {
		return ""
	}
	return code
}

func writeAccessDenied(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte("403 Forbidden\n"))
}

// accessDenied reports whether the request is blocked, writing the generic
// 403 response when it is. Client IP resolution matches the request logs.
func accessDenied(w http.ResponseWriter, r *http.Request, settings SystemSettings, trustedProxies []*net.IPNet, siteRoute bool) bool {
	clientIP := net.ParseIP(requestClientKey(r, trustedProxies))
	country := ""
	if siteRoute {
		country = requestCountryCode(r, trustedProxies)
	}
	if accessAllowed(settings, clientIP, country, siteRoute, time.Now()) {
		return false
	}
	writeAccessDenied(w)
	return true
}

type accessBlockRequest struct {
	IP              string `json:"ip"`
	DurationSeconds int64  `json:"duration_seconds"` // 0 = permanent
	Note            string `json:"note"`
	Source          string `json:"source,omitempty"` // "log" from request-log one-click ban
}

// handleAccessBlock adds one IP/CIDR to the blocklist (log one-click ban and
// the access-control page add form). Re-blocking the same entry replaces it.
func (a *App) handleAccessBlock(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		a.jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req accessBlockRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		a.jsonErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	canonical, _, err := parseIPOrCIDR(req.IP)
	if err != nil {
		a.jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.DurationSeconds < 0 || req.DurationSeconds > 365*24*3600 {
		a.jsonErr(w, http.StatusBadRequest, "拉黑时长有误")
		return
	}
	now := time.Now()
	settings := a.db.currentSystemSettings()
	if ipMatchesList(net.ParseIP(strings.Split(canonical, "/")[0]), splitIPList(settings.IPAllowlist)) && !strings.Contains(canonical, "/") {
		a.jsonErr(w, http.StatusBadRequest, "该 IP 在白名单里，白名单永远放行；请先从白名单移除再拉黑")
		return
	}
	source := req.Source
	if source != "log" {
		source = "manual"
	}
	encoded, err := addIPBlockEntrySource(settings.IPBlocklist, canonical, req.DurationSeconds, strings.TrimSpace(req.Note), source, now)
	if err != nil {
		a.jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	settings.IPBlocklist = string(encoded)
	if err := a.db.saveSystemSettings(settings); err != nil {
		a.jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	a.jsonOK(w, a.db.currentSystemSettings())
}

// serverOwnIPs returns this host's public IPv4 address(es). A public IPv4
// interface address wins (on many VPSes the interface address is the public
// IP). Behind NAT (interface address private) it asks a public IP echo
// service once; if that fails, no server address is seeded.
func serverOwnIPs() []string {
	return pickServerIPs(interfaceIPs(), publicEchoIP)
}

func interfaceIPs() []net.IP {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []net.IP
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		// Container bridges are not the server's own address.
		if strings.HasPrefix(iface.Name, "docker") || strings.HasPrefix(iface.Name, "veth") || strings.HasPrefix(iface.Name, "br-") {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch value := addr.(type) {
			case *net.IPNet:
				ip = value.IP
			case *net.IPAddr:
				ip = value.IP
			}
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
				continue
			}
			if ip.To4() == nil && !ip.IsGlobalUnicast() {
				continue
			}
			out = append(out, normalizeIP(ip))
		}
	}
	return out
}

// pickServerIPs returns only the server's public IPv4 address(es): public
// IPv4 interface addresses win; behind NAT the echo result is used when it
// is a public IPv4. No loopback, private or IPv6 address is seeded.
func pickServerIPs(ifaceIPs []net.IP, echo func() string) []string {
	var public []string
	for _, ip := range ifaceIPs {
		if ip.To4() != nil && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified() {
			public = append(public, normalizeIP(ip).String())
		}
	}
	if len(public) > 0 {
		return public
	}
	if echo != nil {
		if ip := net.ParseIP(strings.TrimSpace(echo())); ip != nil && ip.To4() != nil && !ip.IsPrivate() && !ip.IsLoopback() {
			return []string{normalizeIP(ip).String()}
		}
	}
	return nil
}

// publicEchoIP asks a public IP echo service for this host's egress IP.
// Used once, at first login, only when no public interface address exists.
func publicEchoIP() string {
	client := &http.Client{Timeout: 3 * time.Second}
	for _, url := range []string{"https://api.ipify.org", "https://ifconfig.me/ip"} {
		resp, err := client.Get(url)
		if err != nil {
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 64))
		resp.Body.Close()
		if err == nil && resp.StatusCode == http.StatusOK {
			if ip := net.ParseIP(strings.TrimSpace(string(body))); ip != nil {
				return ip.String()
			}
		}
	}
	return ""
}

// cloudflareRanges are Cloudflare's published edge ranges. A forwarding
// chain entry inside one of these is the edge, not the visitor, and must
// never be seeded into the allowlist.
var cloudflareRanges = func() []*net.IPNet {
	var out []*net.IPNet
	for _, cidr := range []string{
		"103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "104.16.0.0/13",
		"104.24.0.0/14", "108.162.192.0/18", "131.0.72.0/22", "141.101.64.0/18",
		"162.158.0.0/15", "172.64.0.0/13", "173.245.48.0/20", "188.114.96.0/20",
		"190.93.240.0/20", "197.234.240.0/22", "198.41.128.0/17",
	} {
		if _, network, err := net.ParseCIDR(cidr); err == nil {
			out = append(out, network)
		}
	}
	return out
}()

func isCloudflareEdgeIP(ip net.IP) bool {
	for _, network := range cloudflareRanges {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// firstLoginIP resolves the visitor address to seed, preferring IPv4. The
// primary identity is the same client key access control enforces on
// (X-Real-IP from a trusted peer, else the direct peer). When that is IPv6
// and the peer is a trusted proxy, the forwarding headers are scanned for a
// real IPv4 visitor address; Cloudflare edge addresses and private or
// loopback values are skipped. CF-Connecting-IPv4 is deliberately not used:
// it is a pseudo address derived from the IPv6 address, not the visitor's
// real IPv4. With no IPv4 anywhere, the IPv6 address is seeded as its /64
// network: residential IPv6 suffixes rotate within the delegated /64, so an
// exact address would stop matching, while the /64 stays the household.
func firstLoginIP(r *http.Request, trustedProxies []*net.IPNet) string {
	if r == nil {
		return ""
	}
	primaryKey := requestClientKey(r, trustedProxies)
	if zone := strings.Index(primaryKey, "%"); zone >= 0 {
		primaryKey = primaryKey[:zone]
	}
	primary := net.ParseIP(primaryKey)
	if primary == nil {
		return ""
	}
	if primary.To4() != nil {
		return normalizeIP(primary).String()
	}
	if isTrustedProxy(remoteAddressIP(r.RemoteAddr), trustedProxies) {
		for _, name := range []string{"CF-Connecting-IP", "X-Real-IP", "X-Forwarded-For"} {
			for _, part := range strings.Split(r.Header.Get(name), ",") {
				candidate := net.ParseIP(strings.TrimSpace(part))
				if candidate == nil || candidate.To4() == nil || candidate.IsPrivate() ||
					candidate.IsLoopback() || candidate.IsLinkLocalUnicast() || candidate.IsUnspecified() ||
					isCloudflareEdgeIP(candidate) {
					continue
				}
				return normalizeIP(candidate).String()
			}
		}
	}
	return ipv6Slash64(primary)
}

// ipv6Slash64 returns the /64 network containing an IPv6 address, in
// canonical CIDR form (e.g. 2001:db8:1:2::/64). Zone identifiers are
// stripped; an already-masked address maps to itself.
func ipv6Slash64(ip net.IP) string {
	if ip == nil {
		return ""
	}
	if zone := strings.Index(ip.String(), "%"); zone >= 0 {
		ip = net.ParseIP(ip.String()[:zone])
		if ip == nil {
			return ""
		}
	}
	v6 := ip.To16()
	if v6 == nil || ip.To4() != nil {
		return ""
	}
	network := &net.IPNet{IP: v6.Mask(net.CIDRMask(64, 128)), Mask: net.CIDRMask(64, 128)}
	return network.String()
}

// seedWhitelistOnce runs on the first successful panel login (including the
// initial setup login on a fresh install): it adds the server's public IPv4
// and the first login IP (IPv4 preferred, IPv6 as its /64 network) to the allowlist, exactly once.
// The persisted flag means entries the operator later removes are never
// re-added on restart or later logins. Existing installs seed on their
// first successful login after upgrading to a version with this feature.
func (a *App) seedWhitelistOnce(r *http.Request) {
	settings := a.db.currentSystemSettings()
	if settings.WhitelistSeeded {
		return
	}
	candidates := serverOwnIPs()
	if client := firstLoginIP(r, a.trustedProxies); client != "" {
		candidates = append(candidates, client)
	}
	seen := map[string]bool{}
	var lines []string
	for _, entry := range append(splitIPList(settings.IPAllowlist), candidates...) {
		canonical, _, err := parseIPOrCIDR(entry)
		if err != nil || seen[canonical] {
			continue
		}
		seen[canonical] = true
		lines = append(lines, canonical)
	}
	settings.IPAllowlist = strings.Join(lines, "\n")
	settings.WhitelistSeeded = true
	if err := a.db.saveSystemSettings(settings); err != nil {
		log.Printf("whitelist seed: save settings: %v", err)
	}
}
