package main

import (
	"errors"
	"sync"
	"time"
)

var errGlobalTrafficQuotaExceeded = errors.New("global traffic quota exceeded")

// One shared, directional ledger for all sites, including sites without a
// local quota. Reserving before I/O makes concurrent writers share the same
// remaining allowance. Raw directions allow billing-mode changes without
// discarding usage. Reservations remain charged while an I/O is outstanding.
type globalTrafficQuotaState struct {
	mu          sync.Mutex
	cycleStart  time.Time
	initialized bool
	usedIn      int64
	usedOut     int64
	pendingIn   int64
	pendingOut  int64
}

type globalTrafficReservation struct {
	state    *globalTrafficQuotaState
	outbound bool
	reserved int64
}

// Global quota includes removed sites' archived usage; removing a site must
// not restore the VPS budget that it already consumed.
func (d *DB) sumGlobalTrafficDirectionsSince(start time.Time) (int64, int64, error) {
	var in, out int64
	since := start.In(time.Local).Format("2006-01-02 15:04:05")
	err := d.db.QueryRow(`SELECT COALESCE(SUM(bytes_in), 0), COALESCE(SUM(bytes_out), 0)
		FROM (SELECT bytes_in, bytes_out FROM traffic_logs WHERE recorded_at >= ?
		UNION ALL SELECT bytes_in, bytes_out FROM global_deleted_site_traffic WHERE recorded_at >= ?)`,
		since, since).Scan(&in, &out)
	return in, out, err
}

// Called with the quota mutex held. Pin the proxy map and hold every traffic
// mutex over the DB read so a periodic flush cannot move pending bytes into
// persisted totals during this snapshot. Settlement holds the same quota
// mutex while updating the traffic meter, preventing an I/O completion from
// disappearing between the ledger and metered counters.
func (q *globalTrafficQuotaState) refreshLocked(pm *ProxyManager, start time.Time) error {
	if q.initialized && q.cycleStart.Equal(start) {
		return nil
	}
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	for _, inst := range pm.proxies {
		inst.trafficMu.Lock()
		defer inst.trafficMu.Unlock()
	}
	in, out, err := pm.database.sumGlobalTrafficDirectionsSince(start)
	if err != nil {
		return err
	}
	for _, inst := range pm.proxies {
		in = trafficBillableBytes(trafficBillingModeBidirectional, in, inst.bytesIn.Load())
		out = trafficBillableBytes(trafficBillingModeBidirectional, out, inst.bytesOut.Load())
	}
	q.cycleStart, q.initialized = start, true
	q.usedIn, q.usedOut = in, out
	return nil
}

func (q *globalTrafficQuotaState) usedLocked(mode string) int64 {
	return trafficBillableBytes(mode, q.usedIn, q.usedOut)
}

func (q *globalTrafficQuotaState) committedLocked(mode string) int64 {
	return trafficBillableBytes(trafficBillingModeBidirectional, q.usedLocked(mode),
		trafficBillableBytes(mode, q.pendingIn, q.pendingOut))
}

func (q *globalTrafficQuotaState) status(pm *ProxyManager, now time.Time) (int64, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	settings := pm.database.currentSystemSettings()
	if err := q.refreshLocked(pm, trafficCycleStart(now, settings.TrafficResetDay)); err != nil {
		return 0, false, err
	}
	used := q.usedLocked(settings.TrafficBillingMode)
	return used, settings.GlobalTrafficQuota > 0 && q.committedLocked(settings.TrafficBillingMode) >= settings.GlobalTrafficQuota, nil
}

func (q *globalTrafficQuotaState) reserve(pm *ProxyManager, outbound bool, requested int64, now time.Time) (int64, globalTrafficReservation, error) {
	if requested <= 0 {
		return requested, globalTrafficReservation{}, nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	settings := pm.database.currentSystemSettings()
	if err := q.refreshLocked(pm, trafficCycleStart(now, settings.TrafficResetDay)); err != nil && settings.GlobalTrafficQuota > 0 {
		return 0, globalTrafficReservation{}, err
	}
	allowed := requested
	if settings.GlobalTrafficQuota > 0 && (outbound || settings.TrafficBillingMode != trafficBillingModeOutbound) {
		remaining := settings.GlobalTrafficQuota - q.committedLocked(settings.TrafficBillingMode)
		if remaining <= 0 {
			return 0, globalTrafficReservation{}, errGlobalTrafficQuotaExceeded
		}
		if allowed > remaining {
			allowed = remaining
		}
	}
	if outbound {
		q.pendingOut += allowed
	} else {
		q.pendingIn += allowed
	}
	reservation := globalTrafficReservation{state: q, outbound: outbound, reserved: allowed}
	if allowed < requested {
		return allowed, reservation, errGlobalTrafficQuotaExceeded
	}
	return allowed, reservation, nil
}

func (r globalTrafficReservation) settle(actual int64, meter func()) {
	if r.state == nil {
		if meter != nil {
			meter()
		}
		return
	}
	q := r.state
	q.mu.Lock()
	defer q.mu.Unlock()
	if actual < 0 {
		actual = 0
	}
	if actual > r.reserved {
		actual = r.reserved
	}
	if meter != nil {
		meter()
	}
	if r.outbound {
		q.pendingOut -= r.reserved
		q.usedOut = trafficBillableBytes(trafficBillingModeBidirectional, q.usedOut, actual)
	} else {
		q.pendingIn -= r.reserved
		q.usedIn = trafficBillableBytes(trafficBillingModeBidirectional, q.usedIn, actual)
	}
}
