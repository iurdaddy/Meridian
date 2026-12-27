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

// --- stored subscription + periodic refresh ---

type egressSubscriptionSettings struct {
	URL           string `json:"url"`
	IntervalHours int    `json:"interval_hours"`
	LastUpdatedAt string `json:"last_updated_at"`
	LastError     string `json:"last_error"`
}

func (d *DB) getEgressSubscription() (egressSubscriptionSettings, error) {
	var settings egressSubscriptionSettings
	var lastUpdated *string
	err := d.db.QueryRow("SELECT url, interval_hours, last_updated_at, last_error FROM egress_subscription WHERE id=1").
		Scan(&settings.URL, &settings.IntervalHours, &lastUpdated, &settings.LastError)
	if err != nil {
		return settings, err
	}
	if lastUpdated != nil {
		settings.LastUpdatedAt = *lastUpdated
	}
	return settings, nil
}

func (d *DB) saveEgressSubscription(url string, intervalHours int) error {
	_, err := d.db.Exec("UPDATE egress_subscription SET url=?, interval_hours=?, updated_at=CURRENT_TIMESTAMP WHERE id=1", url, intervalHours)
	return err
}

func (a *App) handleEgressSubscriptionSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL           *string `json:"url"`
		IntervalHours *int    `json:"interval_hours"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		a.jsonErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	current, err := a.db.getEgressSubscription()
	if err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.URL != nil {
		current.URL = strings.TrimSpace(*req.URL)
	}
	if req.IntervalHours != nil {
		current.IntervalHours = *req.IntervalHours
	}
	if current.IntervalHours < 0 || current.IntervalHours > 24*30 {
		a.jsonErr(w, http.StatusBadRequest, "更新间隔不合法")
		return
	}
	if current.IntervalHours > 0 {
		parsed, err := url.Parse(current.URL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			a.jsonErr(w, http.StatusBadRequest, "开启定期更新前先填写订阅地址")
			return
		}
	}
	if err := a.db.saveEgressSubscription(current.URL, current.IntervalHours); err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	overview, err := a.egressOverview()
	if err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.jsonOK(w, overview)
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

// syncEgressSubscriptionNodes upserts subscription nodes in place: a node
// matched by name (or protocol/server/port) keeps its id, so site
// assignments survive refreshes. Stale subscription nodes are deleted only
// when no site uses them. Returns ids whose config changed (restart sites).
func (a *App) syncEgressSubscriptionNodes(configs []*egressNodeConfig) (imported, updated, removed int, changedIDs []int64, err error) {
	existing, err := a.db.listEgressNodes()
	if err != nil {
		return 0, 0, 0, nil, err
	}
	byName := map[string]egressNode{}
	byEndpoint := map[string]egressNode{}
	for _, node := range existing {
		if node.Source != "subscription" {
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
			if _, err := a.db.db.Exec("UPDATE egress_nodes SET name=?, protocol=?, server=?, port=?, config_json=?, source='subscription', updated_at=CURRENT_TIMESTAMP WHERE id=?",
				config.Name, config.Protocol, config.Server, config.Port, string(encoded), match.ID); err != nil {
				return imported, updated, removed, changedIDs, err
			}
			updated++
			if currentConfig != string(encoded) {
				changedIDs = append(changedIDs, match.ID)
			}
			continue
		}
		if _, err := a.db.db.Exec(
			"INSERT INTO egress_nodes (name, protocol, server, port, link, config_json, enabled, source) VALUES (?,?,?,?,?,?,1,'subscription')",
			config.Name, config.Protocol, config.Server, config.Port, "", string(encoded),
		); err != nil {
			return imported, updated, removed, changedIDs, err
		}
		imported++
	}
	for _, node := range existing {
		if node.Source != "subscription" || seenIDs[node.ID] || node.SiteCount > 0 {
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

// refreshEgressSubscription fetches the stored subscription and syncs nodes.
func (a *App) refreshEgressSubscription(ctx context.Context) error {
	settings, err := a.db.getEgressSubscription()
	if err != nil {
		return err
	}
	if settings.URL == "" {
		return fmt.Errorf("未设置订阅地址")
	}
	configs, _, _, err := fetchEgressSubscription(ctx, settings.URL)
	if err != nil {
		_, _ = a.db.db.Exec("UPDATE egress_subscription SET last_error=? WHERE id=1", err.Error())
		return err
	}
	a.siteLifecycleMu.Lock()
	imported, updated, removed, changedIDs, syncErr := a.syncEgressSubscriptionNodes(configs)
	if syncErr == nil {
		for _, nodeID := range changedIDs {
			_ = a.restartEgressSites(egressTypeNode, nodeID)
		}
	}
	a.siteLifecycleMu.Unlock()
	if syncErr != nil {
		_, _ = a.db.db.Exec("UPDATE egress_subscription SET last_error=? WHERE id=1", syncErr.Error())
		return syncErr
	}
	_, _ = a.db.db.Exec("UPDATE egress_subscription SET last_updated_at=CURRENT_TIMESTAMP, last_error='' WHERE id=1")
	log.Printf("egress subscription refreshed: imported=%d updated=%d removed=%d", imported, updated, removed)
	return nil
}

// runEgressSubscriptionScheduler periodically refreshes the subscription and
// flushes node traffic counters.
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
			settings, err := a.db.getEgressSubscription()
			if err != nil || settings.IntervalHours <= 0 || settings.URL == "" {
				continue
			}
			due := settings.LastUpdatedAt == ""
			if !due {
				if last, parseErr := time.Parse("2006-01-02 15:04:05", settings.LastUpdatedAt); parseErr == nil {
					due = time.Since(last) >= time.Duration(settings.IntervalHours)*time.Hour
				} else {
					due = true
				}
			}
			if due {
				if err := a.refreshEgressSubscription(ctx); err != nil {
					log.Printf("egress subscription auto-refresh failed: %v", err)
				}
			}
		}
	}
}
