package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func setTestGlobalQuota(t *testing.T, app *App, quota int64) {
	t.Helper()
	settings := app.db.currentSystemSettings()
	settings.GlobalTrafficQuota = quota
	if err := app.db.saveSystemSettings(settings); err != nil {
		t.Fatal(err)
	}
}

func TestGlobalTrafficQuotaSharedAcrossSites(t *testing.T) {
	app := newTestApp(t)
	setTestGlobalQuota(t, app, 100)
	first := &trafficQuotaState{pm: app.pm, inst: &ProxyInstance{Site: Site{ID: 900, TrafficQuota: 60}}}
	second := &trafficQuotaState{pm: app.pm, inst: &ProxyInstance{Site: Site{ID: 901}}}
	var total atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			q := first
			if i%2 == 0 {
				q = second
			}
			allowed, reservation, _ := q.reserve(true, 20, time.Now())
			total.Add(allowed)
			reservation.settle(allowed)
		}(i)
	}
	wg.Wait()
	if got := total.Load(); got != 100 {
		t.Fatalf("shared quota reserved %d, want 100", got)
	}
	used, reached, err := app.pm.globalQuota.status(app.pm, time.Now())
	if err != nil || used != 100 || !reached {
		t.Fatalf("global status = %d, %v, %v", used, reached, err)
	}
	if n, _, err := second.reserve(true, 1, time.Now()); n != 0 || !errors.Is(err, errGlobalTrafficQuotaExceeded) {
		t.Fatalf("exhausted quota reserve = %d, %v", n, err)
	}
}

func TestGlobalTrafficQuotaRefundAndEnableLive(t *testing.T) {
	app := newTestApp(t)
	q := &trafficQuotaState{pm: app.pm, inst: &ProxyInstance{Site: Site{ID: 900}}}
	_, initial, err := q.reserve(true, 80, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	initial.settle(55)
	setTestGlobalQuota(t, app, 100)
	n, reservation, err := q.reserve(true, 90, time.Now())
	if n != 45 || !errors.Is(err, errGlobalTrafficQuotaExceeded) {
		t.Fatalf("reserve after enabling = %d, %v", n, err)
	}
	reservation.settle(10)
	n, reservation, err = q.reserve(true, 35, time.Now())
	if n != 35 || err != nil {
		t.Fatalf("unused bytes not refunded: %d, %v", n, err)
	}
	reservation.settle(35)
	settings, err := app.db.loadSystemSettings()
	if err != nil || settings.GlobalTrafficQuota != 100 {
		t.Fatalf("quota did not persist: %d, %v", settings.GlobalTrafficQuota, err)
	}
}

func TestGlobalTrafficQuotaCountsDeletedSiteAfterRestart(t *testing.T) {
	app := newTestApp(t)
	site, err := app.db.CreateSite("global-quota", freePort(t), "http://127.0.0.1:8096", "", "direct", "[]", "infuse", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.db.addTraffic(site.ID, 10, 30); err != nil {
		t.Fatal(err)
	}
	if err := app.db.DeleteSite(site.ID); err != nil {
		t.Fatal(err)
	}
	setTestGlobalQuota(t, app, 100)
	var fresh globalTrafficQuotaState
	used, reached, err := fresh.status(app.pm, time.Now())
	if used != 40 || reached || err != nil {
		t.Fatalf("archived usage = %d, %v, %v", used, reached, err)
	}
	settings := app.db.currentSystemSettings()
	settings.TrafficBillingMode = trafficBillingModeOutbound
	if err := app.db.saveSystemSettings(settings); err != nil {
		t.Fatal(err)
	}
	used, _, err = fresh.status(app.pm, time.Now())
	if used != 30 || err != nil {
		t.Fatalf("outbound usage = %d, %v", used, err)
	}
}

func TestGlobalTrafficQuotaResetAndOutstandingReservation(t *testing.T) {
	app := newTestApp(t)
	setTestGlobalQuota(t, app, 100)
	q := &trafficQuotaState{pm: app.pm, inst: &ProxyInstance{Site: Site{ID: 900}}}
	old := time.Date(2027, 1, 31, 23, 59, 59, 0, time.Local)
	next := old.Add(2 * time.Second)
	_, first, err := q.reserve(true, 80, old)
	if err != nil {
		t.Fatal(err)
	}
	n, second, err := q.reserve(true, 80, next)
	if n != 20 || !errors.Is(err, errGlobalTrafficQuotaExceeded) {
		t.Fatalf("outstanding reservation crossed cycle: %d, %v", n, err)
	}
	first.settle(60)
	second.settle(10)
	n, third, err := q.reserve(true, 30, next)
	if n != 30 || err != nil {
		t.Fatalf("new cycle refund: %d, %v", n, err)
	}
	third.settle(30)
}

func TestGlobalTrafficQuotaRejectsNegative(t *testing.T) {
	settings := defaultSystemSettings()
	settings.GlobalTrafficQuota = -1
	if _, err := normalizeSystemSettings(settings); err == nil {
		t.Fatal("negative global quota accepted")
	}
}

func TestGlobalTrafficQuotaEnforcesActualProxyRequests(t *testing.T) {
	app := newTestApp(t)
	var upstreamCalls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		_, _ = w.Write(bytes.Repeat([]byte("x"), 80))
	}))
	defer upstream.Close()
	setTestGlobalQuota(t, app, 100)
	start := func(name string, localQuota int64) http.Handler {
		t.Helper()
		port := freePort(t)
		site, err := app.db.CreateSite(name, port, upstream.URL, "", "direct", "[]", "infuse", localQuota, 0)
		if err != nil {
			t.Fatal(err)
		}
		releasePort(port)
		if err := app.pm.StartSite(*site); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = app.pm.StopSite(site.ID) })
		app.pm.mu.RLock()
		defer app.pm.mu.RUnlock()
		return app.pm.proxies[site.ID].handler
	}
	first := start("global-a", 60)
	second := start("global-b", 0)
	request := func(h http.Handler) *httptest.ResponseRecorder {
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/stream", nil))
		return r
	}
	if got := request(first).Body.Len(); got != 60 {
		t.Fatalf("site quota: got %d bytes", got)
	}
	if got := request(second).Body.Len(); got != 40 {
		t.Fatalf("shared quota: got %d bytes", got)
	}
	if got := request(second); got.Code != http.StatusForbidden || !bytes.Contains(got.Body.Bytes(), []byte("global traffic quota exceeded")) {
		t.Fatalf("quota reached: status=%d body=%q", got.Code, got.Body.String())
	}
	if upstreamCalls.Load() != 2 {
		t.Fatalf("upstream called after quota reached: %d", upstreamCalls.Load())
	}
	app.pm.FlushTraffic()
	var fresh globalTrafficQuotaState
	used, reached, err := fresh.status(app.pm, time.Now())
	if err != nil || used != 100 || !reached {
		t.Fatalf("persisted quota = %d %v %v", used, reached, err)
	}
}
