package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientIPRegionResolverClassifiesLocalAddresses(t *testing.T) {
	resolver, err := newClientIPRegionResolver("off", nil)
	if err != nil || resolver != nil {
		t.Fatalf("disabled resolver=%#v err=%v", resolver, err)
	}
	if _, got := clientIPRegionStatic("127.0.0.1"); got != clientIPRegionLocal {
		t.Fatalf("loopback region=%q", got)
	}
	if _, got := clientIPRegionStatic("203.0.113.10"); got != clientIPRegionLocal {
		t.Fatalf("documentation region=%q", got)
	}
	if _, got := clientIPRegionStatic("not-an-ip"); got != clientIPRegionUnknown {
		t.Fatalf("invalid region=%q", got)
	}
}

func TestClientIPRegionResolverFetchesAndCaches(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/8.8.8.8" {
			t.Errorf("path=%q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"success":true,"country":"美国","region":"加利福尼亚州","city":"圣何塞"}`)
	}))
	defer server.Close()
	resolver, err := newClientIPRegionResolver(server.URL+"/{ip}", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if got := resolver.lookup("8.8.8.8"); got != clientIPRegionPending {
		t.Fatalf("first lookup=%q", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := resolver.lookup("8.8.8.8"); got == "美国 · 加利福尼亚州 · 圣何塞" {
			if requests.Load() != 1 {
				t.Fatalf("requests=%d, want 1", requests.Load())
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("region lookup did not complete; requests=%d", requests.Load())
}

func TestClientIPRegionResolverDefaultsToIPAPIWithIPSBFallback(t *testing.T) {
	resolver, err := newClientIPRegionResolver("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resolver == nil {
		t.Fatal("default resolver is nil")
	}
	if len(resolver.endpoints) != 2 ||
		resolver.endpoints[0] != defaultClientIPRegionEndpoint ||
		resolver.endpoints[1] != fallbackClientIPRegionEndpoint {
		t.Fatalf("endpoints=%q", resolver.endpoints)
	}
}

func waitRegion(t *testing.T, resolver *clientIPRegionResolver, ip, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := resolver.lookup(ip); got == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("region lookup for %s did not reach %q", ip, want)
}

func TestClientIPRegionResolverAcceptsIPAPIResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"status":"success","country":"台湾","regionName":"新北市","city":"新北"}`)
	}))
	defer server.Close()
	resolver, err := newClientIPRegionResolver(server.URL+"/{ip}", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	resolver.lookup("8.8.8.8")
	waitRegion(t, resolver, "8.8.8.8", "台湾 · 新北市 · 新北")
}

func TestClientIPRegionResolverFallsBackOn429AndCoolsDown(t *testing.T) {
	var primaryRequests atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryRequests.Add(1)
		w.Header().Set("X-Ttl", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"country":"Taiwan","region":"New Taipei City","city":"Xindian District"}`)
	}))
	defer fallback.Close()
	resolver := &clientIPRegionResolver{
		endpoints: []string{primary.URL + "/{ip}", fallback.URL + "/{ip}"},
		client:    primary.Client(),
		cache:     make(map[string]clientIPRegionCacheEntry),
		inflight:  make(map[string]struct{}),
	}
	resolver.lookup("8.8.8.8")
	waitRegion(t, resolver, "8.8.8.8", "Taiwan · New Taipei City · Xindian District")
	// Second IP during cooldown must skip the primary entirely.
	resolver.lookup("8.8.4.4")
	waitRegion(t, resolver, "8.8.4.4", "Taiwan · New Taipei City · Xindian District")
	if primaryRequests.Load() != 1 {
		t.Fatalf("primary requests=%d, want 1 (cooldown)", primaryRequests.Load())
	}
}

func TestClientIPRegionResolverAcceptsIPSBResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/8.8.8.8" {
			t.Errorf("path=%q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"country":"United States","region":"California","city":"Mountain View","country_code":"US"}`)
	}))
	defer server.Close()
	resolver, err := newClientIPRegionResolver(server.URL+"/{ip}", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if got := resolver.lookup("8.8.8.8"); got != clientIPRegionPending {
		t.Fatalf("first lookup=%q", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := resolver.lookup("8.8.8.8"); got == "United States · California · Mountain View" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("IP.SB-style region lookup did not complete")
}

func TestClientIPRegionResolverBatchesQueueWithoutDrops(t *testing.T) {
	var batchRequests atomic.Int32
	var maxBatch atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ips []string
		if err := json.NewDecoder(r.Body).Decode(&ips); err != nil {
			t.Errorf("decode batch: %v", err)
		}
		batchRequests.Add(1)
		for {
			old := maxBatch.Load()
			if int32(len(ips)) <= old || maxBatch.CompareAndSwap(old, int32(len(ips))) {
				break
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Rl", "14")
		w.Header().Set("X-Ttl", "60")
		entries := make([]map[string]string, 0, len(ips))
		for _, ip := range ips {
			entries = append(entries, map[string]string{
				"status": "success", "country": "美国", "regionName": "伊利诺伊州",
				"city": "芝加哥", "query": ip,
			})
		}
		_ = json.NewEncoder(w).Encode(entries)
	}))
	defer server.Close()
	resolver := &clientIPRegionResolver{
		endpoints:     []string{server.URL + "/{ip}", server.URL + "/{ip}"},
		batchEndpoint: server.URL + "/batch",
		client:        server.Client(),
		cache:         make(map[string]clientIPRegionCacheEntry),
		inflight:      make(map[string]struct{}),
	}
	// 150 unique public IPs, each looked up twice (dedupe).
	for i := 0; i < 150; i++ {
		ip := fmt.Sprintf("45.0.%d.%d", i/250, i%250+1)
		resolver.lookup(ip)
		resolver.lookup(ip)
	}
	for i := 0; i < 150; i++ {
		ip := fmt.Sprintf("45.0.%d.%d", i/250, i%250+1)
		waitRegion(t, resolver, ip, "美国 · 伊利诺伊州 · 芝加哥")
	}
	if batchRequests.Load() != 2 {
		t.Fatalf("batch requests=%d, want 2 (100+50)", batchRequests.Load())
	}
	if maxBatch.Load() > 100 {
		t.Fatalf("max batch=%d, want <=100", maxBatch.Load())
	}
}

func TestClientIPRegionResolverBatchFailureFallsBack(t *testing.T) {
	batch := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Rl", "0")
		w.Header().Set("X-Ttl", "1")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer batch.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"country":"Taiwan","region":"New Taipei City","city":"Xindian District"}`)
	}))
	defer fallback.Close()
	resolver := &clientIPRegionResolver{
		endpoints:     []string{batch.URL + "/{ip}", fallback.URL + "/{ip}"},
		batchEndpoint: batch.URL + "/batch",
		client:        batch.Client(),
		cache:         make(map[string]clientIPRegionCacheEntry),
		inflight:      make(map[string]struct{}),
	}
	resolver.lookup("8.8.8.8")
	waitRegion(t, resolver, "8.8.8.8", "Taiwan · New Taipei City · Xindian District")
}
