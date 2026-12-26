package main

import (
	"encoding/json"
	"fmt"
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
	entries, err := parseIPBlocklist(settings.IPBlocklist)
	if err != nil {
		a.jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	kept := entries[:0]
	for _, entry := range entries {
		if entry.IPOrCIDR == canonical {
			continue
		}
		if entry.ExpiresAt > 0 && entry.ExpiresAt <= now.Unix() {
			continue
		}
		kept = append(kept, entry)
	}
	entry := ipBlockEntry{IPOrCIDR: canonical, Note: strings.TrimSpace(req.Note), CreatedAt: now.Unix()}
	if req.DurationSeconds > 0 {
		entry.ExpiresAt = now.Unix() + req.DurationSeconds
	}
	kept = append(kept, entry)
	encoded, err := json.Marshal(kept)
	if err != nil {
		a.jsonErr(w, http.StatusInternalServerError, "encode blocklist")
		return
	}
	settings.IPBlocklist = string(encoded)
	if err := a.db.saveSystemSettings(settings); err != nil {
		a.jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	a.jsonOK(w, a.db.currentSystemSettings())
}
