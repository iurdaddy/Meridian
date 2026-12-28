package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// Primary: ip-api.com returns native Chinese names with
	// lang=zh-CN (free tier is HTTP-only, 45 req/min). Fallback:
	// api.ip.sb (English) when the primary fails or rate-limits.
	defaultClientIPRegionEndpoint    = "http://ip-api.com/json/{ip}?lang=zh-CN"
	batchClientIPRegionEndpoint      = "http://ip-api.com/batch?lang=zh-CN"
	clientIPRegionBatchSize          = 100
	fallbackClientIPRegionEndpoint   = "https://api.ip.sb/geoip/{ip}"
	clientIPRegionRateLimitCooldown  = time.Minute
	clientIPRegionUnknown            = "未知"
	clientIPRegionLocal              = "内网/保留地址"
	clientIPRegionPending            = "查询中"
	clientIPRegionCacheTTL           = 24 * time.Hour
	clientIPRegionFailureTTL         = 10 * time.Minute
	clientIPRegionCacheLimit         = 4096
	clientIPRegionResponseLimit      = 64 << 10
	clientIPRegionBatchResponseLimit = 1 << 20
)

type clientIPRegionCacheEntry struct {
	value     string
	expiresAt time.Time
}

type clientIPRegionResolver struct {
	endpoints     []string
	batchEndpoint string
	client        *http.Client

	mu                   sync.Mutex
	cache                map[string]clientIPRegionCacheEntry
	inflight             map[string]struct{}
	queue                []string
	wake                 chan struct{}
	dispatching          bool
	primaryCooldownUntil time.Time
}

func newClientIPRegionResolver(endpoint string, client *http.Client) (*clientIPRegionResolver, error) {
	endpoint = strings.TrimSpace(endpoint)
	if strings.EqualFold(endpoint, "off") || strings.EqualFold(endpoint, "disabled") {
		return nil, nil
	}
	// A custom endpoint replaces both defaults (single source).
	endpoints := []string{defaultClientIPRegionEndpoint, fallbackClientIPRegionEndpoint}
	batchEndpoint := batchClientIPRegionEndpoint
	if endpoint != "" {
		if !strings.Contains(endpoint, "{ip}") {
			return nil, fmt.Errorf("CLIENT_IP_REGION_ENDPOINT must contain {ip}")
		}
		probe, err := url.Parse(strings.Replace(endpoint, "{ip}", "8.8.8.8", 1))
		if err != nil || probe.Hostname() == "" || probe.User != nil {
			return nil, fmt.Errorf("CLIENT_IP_REGION_ENDPOINT is invalid")
		}
		if probe.Scheme != "https" && !(probe.Scheme == "http" && (probe.Hostname() == "localhost" || dynamicIPIsLoopbackHost(probe.Hostname()))) {
			return nil, fmt.Errorf("CLIENT_IP_REGION_ENDPOINT must use HTTPS")
		}
		endpoints = []string{endpoint}
		batchEndpoint = ""
	}
	if client == nil {
		client = &http.Client{Timeout: 4 * time.Second}
	}
	return &clientIPRegionResolver{
		endpoints:     endpoints,
		batchEndpoint: batchEndpoint,
		client:        client,
		cache:         make(map[string]clientIPRegionCacheEntry),
		inflight:      make(map[string]struct{}),
		wake:          make(chan struct{}, 1),
	}, nil
}

func dynamicIPIsLoopbackHost(host string) bool {
	parsed, err := netip.ParseAddr(strings.TrimSpace(host))
	return err == nil && parsed.IsLoopback()
}

func clientIPRegionStatic(ip string) (string, string) {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return "", clientIPRegionUnknown
	}
	addr = addr.Unmap()
	if !dynamicIPIsPublic(addr) {
		return addr.String(), clientIPRegionLocal
	}
	return addr.String(), ""
}

func (r *clientIPRegionResolver) lookup(ip string) string {
	normalized, static := clientIPRegionStatic(ip)
	if static != "" {
		return static
	}
	if r == nil {
		return clientIPRegionUnknown
	}
	now := time.Now()
	r.mu.Lock()
	if r.cache == nil {
		r.cache = make(map[string]clientIPRegionCacheEntry)
	}
	if r.inflight == nil {
		r.inflight = make(map[string]struct{})
	}
	if r.wake == nil {
		r.wake = make(chan struct{}, 1)
	}
	if entry, ok := r.cache[normalized]; ok {
		if entry.expiresAt.After(now) {
			r.mu.Unlock()
			return entry.value
		}
		delete(r.cache, normalized)
	}
	if _, ok := r.inflight[normalized]; !ok {
		// Queue, never drop: logs can carry hundreds of unique
		// Cloudflare IPv6 addresses; the dispatcher resolves them
		// in batches of 100 within the provider rate limit.
		r.inflight[normalized] = struct{}{}
		r.queue = append(r.queue, normalized)
		if !r.dispatching {
			r.dispatching = true
			go r.dispatch()
		}
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
	r.mu.Unlock()
	return clientIPRegionPending
}

// dispatch is the single queue consumer. It drains the queue in
// batches; when empty it parks until lookup wakes it.
func (r *clientIPRegionResolver) dispatch() {
	for {
		r.mu.Lock()
		if len(r.queue) == 0 {
			r.mu.Unlock()
			<-r.wake
			continue
		}
		size := len(r.queue)
		if size > clientIPRegionBatchSize {
			size = clientIPRegionBatchSize
		}
		batch := append([]string(nil), r.queue[:size]...)
		r.queue = append([]string(nil), r.queue[size:]...)
		r.mu.Unlock()
		if len(batch) < clientIPRegionBatchSize {
			// Brief collect window: one log page enqueues many IPs
			// in a burst; topping up avoids wasting batch requests
			// (and rate-limit budget) on partial batches.
			time.Sleep(250 * time.Millisecond)
			r.mu.Lock()
			room := clientIPRegionBatchSize - len(batch)
			if len(r.queue) < room {
				room = len(r.queue)
			}
			batch = append(batch, r.queue[:room]...)
			r.queue = append([]string(nil), r.queue[room:]...)
			r.mu.Unlock()
		}
		r.resolveBatch(batch)
	}
}

func (r *clientIPRegionResolver) resolveBatch(batch []string) {
	if r.batchEndpoint == "" {
		// Custom single endpoint: resolve sequentially, no drops.
		for _, ip := range batch {
			value, err := r.fetch(ip)
			if err != nil || value == "" {
				r.finish(ip, clientIPRegionUnknown, clientIPRegionFailureTTL)
			} else {
				r.finish(ip, value, clientIPRegionCacheTTL)
			}
		}
		return
	}
	// Respect an active rate-limit cooldown before the next batch.
	r.mu.Lock()
	cooldown := time.Until(r.primaryCooldownUntil)
	r.mu.Unlock()
	if cooldown > 0 {
		time.Sleep(cooldown)
	}
	results, err := r.fetchBatch(batch)
	if err != nil {
		// Batch failed: fall back per-IP to api.ip.sb.
		for _, ip := range batch {
			r.finishWithFallback(ip)
		}
		return
	}
	for _, ip := range batch {
		if value, ok := results[ip]; ok && value != "" {
			r.finish(ip, value, clientIPRegionCacheTTL)
		} else {
			r.finishWithFallback(ip)
		}
	}
}

func (r *clientIPRegionResolver) finishWithFallback(ip string) {
	if len(r.endpoints) > 1 {
		if value, _, _, err := r.fetchFrom(r.endpoints[1], ip); err == nil && value != "" {
			r.finish(ip, value, clientIPRegionCacheTTL)
			return
		}
	}
	r.finish(ip, clientIPRegionUnknown, clientIPRegionFailureTTL)
}

// fetchBatch POSTs up to 100 IPs to ip-api.com/batch and returns
// ip -> "Country · Region · City". Rate-limit headers (X-Rl
// remaining, X-Ttl seconds to reset) set the cooldown so the next
// batch waits instead of hammering into a 429.
func (r *clientIPRegionResolver) fetchBatch(batch []string) (map[string]string, error) {
	payload, err := json.Marshal(batch)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.batchEndpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Meridian-IP-Region/1")
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	r.noteRateLimit(resp.Header)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("IP region batch returned status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, clientIPRegionBatchResponseLimit+1))
	if err != nil || len(body) > clientIPRegionBatchResponseLimit {
		return nil, fmt.Errorf("invalid IP region batch response")
	}
	var entries []struct {
		Status     string `json:"status"`
		Country    string `json:"country"`
		Region     string `json:"region"`
		RegionName string `json:"regionName"`
		City       string `json:"city"`
		Query      string `json:"query"`
	}
	if err := json.Unmarshal(body, &entries); err != nil {
		return nil, err
	}
	results := make(map[string]string, len(entries))
	for _, entry := range entries {
		if entry.Query == "" || (entry.Status != "" && !strings.EqualFold(entry.Status, "success")) {
			continue
		}
		region := entry.RegionName
		if strings.TrimSpace(region) == "" {
			region = entry.Region
		}
		parts := make([]string, 0, 3)
		for _, value := range []string{entry.Country, region, entry.City} {
			value = strings.TrimSpace(value)
			if value == "" || len(parts) > 0 && strings.EqualFold(parts[len(parts)-1], value) {
				continue
			}
			parts = append(parts, value)
		}
		if len(parts) > 0 {
			results[entry.Query] = strings.Join(parts, " · ")
		}
	}
	return results, nil
}

func (r *clientIPRegionResolver) noteRateLimit(header http.Header) {
	remaining := strings.TrimSpace(header.Get("X-Rl"))
	ttl := strings.TrimSpace(header.Get("X-Ttl"))
	if remaining != "0" || ttl == "" {
		return
	}
	if parsed, err := time.ParseDuration(ttl + "s"); err == nil && parsed > 0 {
		r.mu.Lock()
		r.primaryCooldownUntil = time.Now().Add(parsed)
		r.mu.Unlock()
	}
}

func (r *clientIPRegionResolver) fetch(ip string) (string, error) {
	var lastErr error
	for index, endpoint := range r.endpoints {
		if index == 0 && len(r.endpoints) > 1 {
			r.mu.Lock()
			cooling := time.Now().Before(r.primaryCooldownUntil)
			r.mu.Unlock()
			if cooling {
				continue
			}
		}
		value, status, retryAfter, err := r.fetchFrom(endpoint, ip)
		if err == nil && value != "" {
			return value, nil
		}
		lastErr = err
		if status == http.StatusTooManyRequests && index == 0 && len(r.endpoints) > 1 {
			// Respect the primary's rate limit: stop hitting it
			// until the cooldown passes, use the fallback meanwhile.
			if retryAfter <= 0 {
				retryAfter = clientIPRegionRateLimitCooldown
			}
			r.mu.Lock()
			r.primaryCooldownUntil = time.Now().Add(retryAfter)
			r.mu.Unlock()
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("IP region lookup failed")
	}
	return "", lastErr
}

func (r *clientIPRegionResolver) fetchFrom(endpoint, ip string) (string, int, time.Duration, error) {
	target := strings.Replace(endpoint, "{ip}", url.PathEscape(ip), 1)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", 0, 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Meridian-IP-Region/1")
	resp, err := r.client.Do(req)
	if err != nil {
		return "", 0, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var retryAfter time.Duration
		if seconds := strings.TrimSpace(resp.Header.Get("X-Ttl")); seconds != "" {
			if parsed, parseErr := time.ParseDuration(seconds + "s"); parseErr == nil {
				retryAfter = parsed
			}
		}
		return "", resp.StatusCode, retryAfter, fmt.Errorf("IP region service returned status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, clientIPRegionResponseLimit+1))
	if err != nil || len(body) > clientIPRegionResponseLimit {
		return "", resp.StatusCode, 0, fmt.Errorf("invalid IP region response")
	}
	// ip-api.com: {"status":"success","country","regionName","city"}
	// api.ip.sb:  {"country","region","city","country_code"}
	var payload struct {
		Success    *bool  `json:"success"`
		Status     string `json:"status"`
		Country    string `json:"country"`
		Region     string `json:"region"`
		RegionName string `json:"regionName"`
		City       string `json:"city"`
	}
	if err := json.Unmarshal(body, &payload); err != nil ||
		(payload.Success != nil && !*payload.Success) ||
		(payload.Status != "" && !strings.EqualFold(payload.Status, "success")) {
		return "", resp.StatusCode, 0, fmt.Errorf("invalid IP region response")
	}
	region := payload.RegionName
	if strings.TrimSpace(region) == "" {
		region = payload.Region
	}
	parts := make([]string, 0, 3)
	for _, value := range []string{payload.Country, region, payload.City} {
		value = strings.TrimSpace(value)
		if value == "" || len(parts) > 0 && strings.EqualFold(parts[len(parts)-1], value) {
			continue
		}
		parts = append(parts, value)
	}
	if len(parts) == 0 {
		return "", resp.StatusCode, 0, fmt.Errorf("IP region response is empty")
	}
	return strings.Join(parts, " · "), resp.StatusCode, 0, nil
}

func (r *clientIPRegionResolver) finish(ip, value string, ttl time.Duration) {
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.inflight, ip)
	for key, entry := range r.cache {
		if !entry.expiresAt.After(now) {
			delete(r.cache, key)
		}
	}
	if len(r.cache) >= clientIPRegionCacheLimit {
		for key := range r.cache {
			delete(r.cache, key)
			break
		}
	}
	r.cache[ip] = clientIPRegionCacheEntry{value: value, expiresAt: now.Add(ttl)}
}

func (r *clientIPRegionResolver) enrich(logs []RequestLog) {
	for index := range logs {
		logs[index].ClientRegion = r.lookup(logs[index].ClientIP)
	}
}
