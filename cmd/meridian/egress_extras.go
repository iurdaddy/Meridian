package main

// Egress extras: per-node traffic accounting, stored subscription with
// periodic refresh. Node traffic is counted on the dialed connection
// (Read = bytes from upstream, Write = bytes to upstream), accumulated in
// memory and flushed to egress_nodes.traffic_in/out periodically and on
// overview reads.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type egressNodeTraffic struct {
	in  atomic.Int64
	out atomic.Int64
}

var egressTrafficRegistry sync.Map // nodeID int64 -> *egressNodeTraffic

func egressTrafficFor(nodeID int64) *egressNodeTraffic {
	value, _ := egressTrafficRegistry.LoadOrStore(nodeID, &egressNodeTraffic{})
	return value.(*egressNodeTraffic)
}

type egressCountingConn struct {
	net.Conn
	traffic *egressNodeTraffic
}

func (c *egressCountingConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.traffic.in.Add(int64(n))
	}
	return n, err
}

func (c *egressCountingConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	if n > 0 {
		c.traffic.out.Add(int64(n))
	}
	return n, err
}

// wrapEgressNodeDial counts traffic through a node dialer.
func wrapEgressNodeDial(nodeID int64, dial func(ctx context.Context, network, address string) (net.Conn, error)) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &egressCountingConn{Conn: conn, traffic: egressTrafficFor(nodeID)}, nil
	}
}

// flushEgressNodeTraffic persists pending in-memory counters.
func flushEgressNodeTraffic(db *DB) {
	if db == nil {
		return
	}
	egressTrafficRegistry.Range(func(key, value interface{}) bool {
		nodeID := key.(int64)
		traffic := value.(*egressNodeTraffic)
		in := traffic.in.Swap(0)
		out := traffic.out.Swap(0)
		if in == 0 && out == 0 {
			return true
		}
		if _, err := db.db.Exec("UPDATE egress_nodes SET traffic_in=traffic_in+?, traffic_out=traffic_out+? WHERE id=?", in, out, nodeID); err != nil {
			traffic.in.Add(in)
			traffic.out.Add(out)
			log.Printf("egress node traffic flush failed: %v", err)
		}
		return true
	})
}

// pendingEgressNodeTraffic returns unflushed counters for display.
func pendingEgressNodeTraffic(nodeID int64) (int64, int64) {
	if value, ok := egressTrafficRegistry.Load(nodeID); ok {
		traffic := value.(*egressNodeTraffic)
		return traffic.in.Load(), traffic.out.Load()
	}
	return 0, 0
}

// --- subscriptions (multiple, grouped nodes) + periodic refresh ---

type egressSubscription struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	URLMasked     string `json:"url_masked"`
	Enabled       bool   `json:"enabled"`
	IntervalHours int    `json:"interval_hours"`
	LastUpdatedAt string `json:"last_updated_at"`
	LastError     string `json:"last_error"`
	NodeCount     int    `json:"node_count"`

	url string // stored only; never serialized (carries a token)
}

// maskEgressSubscriptionURL shows scheme+host only; path/query carry tokens.
func maskEgressSubscriptionURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		if strings.TrimSpace(raw) == "" {
			return ""
		}
		return "••••••"
	}
	return parsed.Scheme + "://" + parsed.Host + "/••••••"
}

func scanEgressSubscription(rows interface {
	Scan(dest ...interface{}) error
}) (egressSubscription, error) {
	var sub egressSubscription
	var lastUpdated *string
	var enabled int
	err := rows.Scan(&sub.ID, &sub.Name, &sub.url, &enabled, &sub.IntervalHours, &lastUpdated, &sub.LastError, &sub.NodeCount)
	sub.Enabled = enabled == 1
	if lastUpdated != nil {
		sub.LastUpdatedAt = *lastUpdated
	}
	sub.URLMasked = maskEgressSubscriptionURL(sub.url)
	return sub, err
}

const egressSubscriptionColumns = `s.id, s.name, s.url, s.enabled, s.interval_hours, s.last_updated_at, s.last_error,
	(SELECT COUNT(*) FROM egress_nodes n WHERE n.subscription_id=s.id)`

func (d *DB) listEgressSubscriptions() ([]egressSubscription, error) {
	rows, err := d.db.Query("SELECT " + egressSubscriptionColumns + " FROM egress_subscriptions s ORDER BY s.id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	subs := []egressSubscription{}
	for rows.Next() {
		sub, err := scanEgressSubscription(rows)
		if err != nil {
			return nil, err
		}
		subs = append(subs, sub)
	}
	return subs, rows.Err()
}

func (d *DB) getEgressSubscriptionByID(id int64) (*egressSubscription, error) {
	sub, err := scanEgressSubscription(d.db.QueryRow(
		"SELECT "+egressSubscriptionColumns+" FROM egress_subscriptions s WHERE s.id=?", id))
	if err != nil {
		return nil, err
	}
	return &sub, nil
}

func validateEgressSubscriptionInput(name, rawURL string, intervalHours int, urlRequired bool) (string, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 64 {
		return "", "", fmt.Errorf("订阅名称不能为空（最多 64 个字）")
	}
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" && urlRequired {
		return "", "", fmt.Errorf("请填写订阅地址")
	}
	if rawURL != "" {
		parsed, err := url.Parse(rawURL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return "", "", fmt.Errorf("订阅地址必须是 http/https 完整地址")
		}
	}
	if intervalHours < 0 || intervalHours > 24*30 {
		return "", "", fmt.Errorf("更新间隔不合法")
	}
	return name, rawURL, nil
}

type egressSubscriptionRequest struct {
	Name          string `json:"name"`
	URL           string `json:"url"`
	IntervalHours int    `json:"interval_hours"`
}

func (a *App) egressSubscriptionOverview(w http.ResponseWriter, extra map[string]interface{}) {
	overview, err := a.egressOverview()
	if err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for key, value := range extra {
		overview[key] = value
	}
	a.jsonOK(w, overview)
}

func (a *App) handleEgressSubscriptionCreate(w http.ResponseWriter, r *http.Request) {
	var req egressSubscriptionRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		a.jsonErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	name, rawURL, err := validateEgressSubscriptionInput(req.Name, req.URL, req.IntervalHours, true)
	if err != nil {
		a.jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := a.db.db.Exec("INSERT INTO egress_subscriptions (name, url, interval_hours) VALUES (?,?,?)",
		name, rawURL, req.IntervalHours)
	if err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	id, _ := res.LastInsertId()
	extra := map[string]interface{}{"subscription_id": id}
	if imported, updated, removed, refreshErr := a.refreshEgressSubscriptionByID(r.Context(), id); refreshErr != nil {
		extra["refresh_error"] = refreshErr.Error()
	} else {
		extra["imported"], extra["skipped"], extra["removed"] = imported, updated, removed
	}
	a.egressSubscriptionOverview(w, extra)
}

func (a *App) handleEgressSubscriptionUpdate(w http.ResponseWriter, r *http.Request, id int64) {
	var req egressSubscriptionRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		a.jsonErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	current, err := a.db.getEgressSubscriptionByID(id)
	if err != nil {
		a.jsonErr(w, http.StatusNotFound, "订阅不存在")
		return
	}
	// Empty url in the edit form means "keep the stored link".
	name, rawURL, err := validateEgressSubscriptionInput(req.Name, req.URL, req.IntervalHours, false)
	if err != nil {
		a.jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	urlChanged := rawURL != "" && rawURL != current.url
	if rawURL == "" {
		rawURL = current.url
	}
	if _, err := a.db.db.Exec("UPDATE egress_subscriptions SET name=?, url=?, interval_hours=?, updated_at=CURRENT_TIMESTAMP WHERE id=?",
		name, rawURL, req.IntervalHours, id); err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	extra := map[string]interface{}{"subscription_id": id}
	if urlChanged {
		// New link: re-sync now; node ids/assignments survive by matching.
		if imported, updated, removed, refreshErr := a.refreshEgressSubscriptionByID(r.Context(), id); refreshErr != nil {
			extra["refresh_error"] = refreshErr.Error()
		} else {
			extra["imported"], extra["skipped"], extra["removed"] = imported, updated, removed
		}
	}
	a.egressSubscriptionOverview(w, extra)
}

func (a *App) handleEgressSubscriptionDelete(w http.ResponseWriter, r *http.Request, id int64) {
	if _, err := a.db.getEgressSubscriptionByID(id); err != nil {
		a.jsonErr(w, http.StatusNotFound, "订阅不存在")
		return
	}
	a.siteLifecycleMu.Lock()
	nodes, err := a.db.listEgressNodes()
	if err != nil {
		a.siteLifecycleMu.Unlock()
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	deleted := 0
	kept := []string{}
	for _, node := range nodes {
		if node.SubscriptionID != id {
			continue
		}
		if node.SiteCount > 0 {
			// In use: keep the node, move it to the manual group.
			_, _ = a.db.db.Exec("UPDATE egress_nodes SET subscription_id=0, source='manual', updated_at=CURRENT_TIMESTAMP WHERE id=?", node.ID)
			kept = append(kept, node.Name)
			continue
		}
		if _, err := a.db.db.Exec("DELETE FROM egress_nodes WHERE id=?", node.ID); err == nil {
			stopEgressKernelNode(node.ID)
			removeEgressKernelNodeConfig(a.db, node.ID)
			deleted++
		}
	}
	_, err = a.db.db.Exec("DELETE FROM egress_subscriptions WHERE id=?", id)
	a.siteLifecycleMu.Unlock()
	if err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.egressSubscriptionOverview(w, map[string]interface{}{"deleted": deleted, "kept_in_use": kept})
}

func (a *App) handleEgressSubscriptionRefresh(w http.ResponseWriter, r *http.Request, id int64) {
	imported, updated, removed, err := a.refreshEgressSubscriptionByID(r.Context(), id)
	if err != nil {
		a.jsonErr(w, http.StatusBadGateway, err.Error())
		return
	}
	a.egressSubscriptionOverview(w, map[string]interface{}{
		"imported": imported, "skipped": updated, "removed": removed,
	})
}

// Legacy single-subscription settings endpoint: applies to the first
// subscription (creating one when none exists).
func (a *App) handleEgressSubscriptionSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL           *string `json:"url"`
		IntervalHours *int    `json:"interval_hours"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		a.jsonErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	subs, err := a.db.listEgressSubscriptions()
	if err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(subs) == 0 {
		rawURL, interval := "", 0
		if req.URL != nil {
			rawURL = strings.TrimSpace(*req.URL)
		}
		if req.IntervalHours != nil {
			interval = *req.IntervalHours
		}
		if _, _, err := validateEgressSubscriptionInput("机场订阅", rawURL, interval, false); err != nil {
			a.jsonErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := a.db.db.Exec("INSERT INTO egress_subscriptions (name, url, interval_hours) VALUES ('机场订阅',?,?)", rawURL, interval); err != nil {
			a.jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else {
		sub := subs[0]
		rawURL, interval := sub.url, sub.IntervalHours
		if req.URL != nil {
			rawURL = strings.TrimSpace(*req.URL)
		}
		if req.IntervalHours != nil {
			interval = *req.IntervalHours
		}
		if _, _, err := validateEgressSubscriptionInput(sub.Name, rawURL, interval, false); err != nil {
			a.jsonErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := a.db.db.Exec("UPDATE egress_subscriptions SET url=?, interval_hours=?, updated_at=CURRENT_TIMESTAMP WHERE id=?", rawURL, interval, sub.ID); err != nil {
			a.jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	a.egressSubscriptionOverview(w, nil)
}

// fetchEgressSubscription downloads and parses a subscription. Errors never
// echo the URL (it usually carries a token).
func fetchEgressSubscription(ctx context.Context, subscriptionURL string) ([]*egressNodeConfig, int, int, error) {
	client := &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("订阅地址跳转次数过多")
			}
			return nil
		},
	}
	fetchReq, err := http.NewRequestWithContext(ctx, http.MethodGet, subscriptionURL, nil)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("订阅地址有误")
	}
	fetchReq.Header.Set("User-Agent", "v2rayN/6.0")
	resp, err := client.Do(fetchReq)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("拉取订阅失败：无法连接订阅地址")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, 0, fmt.Errorf("拉取订阅失败：HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	if err != nil || len(body) > 4<<20 {
		return nil, 0, 0, fmt.Errorf("订阅内容过大或读取失败")
	}
	configs, failures, ignored, err := parseEgressNodeListDetailed(string(body))
	if err != nil {
		return nil, 0, 0, err
	}
	return configs, len(failures), ignored, nil
}

// syncEgressSubscriptionNodes upserts one subscription's nodes in place: a
// node matched by name (or protocol/server/port) within the same
// subscription keeps its id, so site assignments survive refreshes and link
// changes. Stale nodes of this subscription are deleted only when unused.
func (a *App) syncEgressSubscriptionNodes(subscriptionID int64, configs []*egressNodeConfig) (imported, updated, removed int, changedIDs []int64, err error) {
	existing, err := a.db.listEgressNodes()
	if err != nil {
		return 0, 0, 0, nil, err
	}
	byName := map[string]egressNode{}
	byEndpoint := map[string]egressNode{}
	for _, node := range existing {
		if node.SubscriptionID != subscriptionID {
			continue
		}
		byName[node.Name] = node
		byEndpoint[fmt.Sprintf("%s|%s|%d", node.Protocol, node.Server, node.Port)] = node
	}
	seenIDs := map[int64]bool{}
	for _, config := range configs {
		encoded, marshalErr := json.Marshal(config)
		if marshalErr != nil {
			return imported, updated, removed, changedIDs, marshalErr
		}
		match, ok := byName[config.Name]
		if !ok {
			match, ok = byEndpoint[fmt.Sprintf("%s|%s|%d", config.Protocol, config.Server, config.Port)]
		}
		if ok && !seenIDs[match.ID] {
			seenIDs[match.ID] = true
			var currentConfig string
			_ = a.db.db.QueryRow("SELECT config_json FROM egress_nodes WHERE id=?", match.ID).Scan(&currentConfig)
			if _, err := a.db.db.Exec("UPDATE egress_nodes SET name=?, protocol=?, server=?, port=?, config_json=?, source='subscription', subscription_id=?, updated_at=CURRENT_TIMESTAMP WHERE id=?",
				config.Name, config.Protocol, config.Server, config.Port, string(encoded), subscriptionID, match.ID); err != nil {
				return imported, updated, removed, changedIDs, err
			}
			updated++
			if currentConfig != string(encoded) {
				changedIDs = append(changedIDs, match.ID)
			}
			continue
		}
		if _, err := a.db.db.Exec(
			"INSERT INTO egress_nodes (name, protocol, server, port, link, config_json, enabled, source, subscription_id) VALUES (?,?,?,?,?,?,1,'subscription',?)",
			config.Name, config.Protocol, config.Server, config.Port, "", string(encoded), subscriptionID,
		); err != nil {
			return imported, updated, removed, changedIDs, err
		}
		imported++
	}
	for _, node := range existing {
		if node.SubscriptionID != subscriptionID || seenIDs[node.ID] || node.SiteCount > 0 {
			continue
		}
		if _, err := a.db.db.Exec("DELETE FROM egress_nodes WHERE id=?", node.ID); err == nil {
			stopEgressKernelNode(node.ID)
			removeEgressKernelNodeConfig(a.db, node.ID)
			removed++
		}
	}
	return imported, updated, removed, changedIDs, nil
}

// refreshEgressSubscriptionByID fetches one subscription and syncs its nodes.
func (a *App) refreshEgressSubscriptionByID(ctx context.Context, id int64) (imported, updated, removed int, err error) {
	sub, err := a.db.getEgressSubscriptionByID(id)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("订阅不存在")
	}
	if sub.url == "" {
		return 0, 0, 0, fmt.Errorf("未设置订阅地址")
	}
	configs, _, _, fetchErr := fetchEgressSubscription(ctx, sub.url)
	if fetchErr != nil {
		_, _ = a.db.db.Exec("UPDATE egress_subscriptions SET last_error=? WHERE id=?", fetchErr.Error(), id)
		return 0, 0, 0, fetchErr
	}
	a.siteLifecycleMu.Lock()
	imported, updated, removed, changedIDs, syncErr := a.syncEgressSubscriptionNodes(id, configs)
	if syncErr == nil {
		for _, nodeID := range changedIDs {
			_ = a.restartEgressSites(egressTypeNode, nodeID)
		}
	}
	a.siteLifecycleMu.Unlock()
	if syncErr != nil {
		_, _ = a.db.db.Exec("UPDATE egress_subscriptions SET last_error=? WHERE id=?", syncErr.Error(), id)
		return imported, updated, removed, syncErr
	}
	_, _ = a.db.db.Exec("UPDATE egress_subscriptions SET last_updated_at=CURRENT_TIMESTAMP, last_error='' WHERE id=?", id)
	log.Printf("egress subscription %d refreshed: imported=%d updated=%d removed=%d", id, imported, updated, removed)
	return imported, updated, removed, nil
}

// runEgressSubscriptionScheduler periodically refreshes due subscriptions
// (each with its own interval) and flushes node traffic counters.
func (a *App) runEgressSubscriptionScheduler(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			flushEgressNodeTraffic(a.db)
			return
		case <-ticker.C:
			flushEgressNodeTraffic(a.db)
			subs, err := a.db.listEgressSubscriptions()
			if err != nil {
				continue
			}
			for _, sub := range subs {
				if sub.IntervalHours <= 0 || sub.url == "" {
					continue
				}
				due := sub.LastUpdatedAt == ""
				if !due {
					if last, parseErr := time.Parse("2006-01-02 15:04:05", sub.LastUpdatedAt); parseErr == nil {
						due = time.Since(last) >= time.Duration(sub.IntervalHours)*time.Hour
					} else {
						due = true
					}
				}
				if due {
					if _, _, _, err := a.refreshEgressSubscriptionByID(ctx, sub.ID); err != nil {
						log.Printf("egress subscription %d auto-refresh failed: %v", sub.ID, err)
					}
				}
			}
		}
	}
}

// --- group visibility toggles (.104): a disabled subscription/manual
// group hides its nodes from the exit picker and speed tests. Sites
// already using a node in a disabled group keep working; only new
// assignments to those nodes are refused. ---

func (d *DB) egressManualGroupEnabled() bool {
	var enabled int
	if err := d.db.QueryRow("SELECT egress_manual_group_enabled FROM system_settings WHERE id=1").Scan(&enabled); err != nil {
		return true
	}
	return enabled == 1
}

// egressNodeGroupEnabled reports whether the node's group (its
// subscription, or the manual group) is switched on.
func (d *DB) egressNodeGroupEnabled(node egressNode) bool {
	if node.SubscriptionID == 0 {
		return d.egressManualGroupEnabled()
	}
	var enabled int
	if err := d.db.QueryRow("SELECT enabled FROM egress_subscriptions WHERE id=?", node.SubscriptionID).Scan(&enabled); err != nil {
		return true
	}
	return enabled == 1
}

func (a *App) handleEgressSubscriptionEnabled(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil || req.Enabled == nil {
		a.jsonErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	if _, err := a.db.getEgressSubscriptionByID(id); err != nil {
		a.jsonErr(w, http.StatusNotFound, "订阅不存在")
		return
	}
	if _, err := a.db.db.Exec("UPDATE egress_subscriptions SET enabled=?, updated_at=CURRENT_TIMESTAMP WHERE id=?",
		sqliteBool(*req.Enabled), id); err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.egressSubscriptionOverview(w, map[string]interface{}{"subscription_id": id, "enabled": *req.Enabled})
}

func (a *App) handleEgressManualGroupEnabled(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil || req.Enabled == nil {
		a.jsonErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	if _, err := a.db.db.Exec("UPDATE system_settings SET egress_manual_group_enabled=?, updated_at=CURRENT_TIMESTAMP WHERE id=1",
		sqliteBool(*req.Enabled)); err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.egressSubscriptionOverview(w, map[string]interface{}{"manual_group_enabled": *req.Enabled})
}
