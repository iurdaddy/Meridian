package main

// UX audit P3 backend support: nearest account expiry per site, request-log
// storage stats, backup export history, and DNS resolution checks for bound
// ingress domains. All read-only except the backup-history record written on
// a successful export.

import (
	"context"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// nearestAccountExpiryBySite returns the earliest non-empty account expiry
// date (YYYY-MM-DD prefix) per site, for site cards and the dashboard table.
func (d *DB) nearestAccountExpiryBySite() map[int64]string {
	out := map[int64]string{}
	if d == nil || d.db == nil {
		return out
	}
	rows, err := d.db.Query(`SELECT site_id, MIN(substr(expires_at,1,10)) FROM site_accounts WHERE TRIM(COALESCE(expires_at,''))<>'' GROUP BY site_id`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var siteID int64
		var expiry string
		if rows.Scan(&siteID, &expiry) == nil && expiry != "" {
			out[siteID] = expiry
		}
	}
	return out
}

type logStats struct {
	Count       int64  `json:"count"`
	OldestMS    int64  `json:"oldest_ms"`
	NewestMS    int64  `json:"newest_ms"`
	ApproxBytes int64  `json:"approx_bytes"`
	DBBytes     int64  `json:"db_bytes"`
	Dropped     uint64 `json:"dropped"`
}

func (a *App) handleLogStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		a.jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	stats := logStats{Dropped: a.db.DroppedRequestLogs()}
	_ = a.db.db.QueryRow(`SELECT COUNT(*), COALESCE(MIN(recorded_at_ms),0), COALESCE(MAX(recorded_at_ms),0) FROM request_logs`).
		Scan(&stats.Count, &stats.OldestMS, &stats.NewestMS)
	// dbstat gives real page usage when compiled in; otherwise estimate from
	// stored text lengths plus a per-row overhead.
	var dbstatBytes int64
	if err := a.db.db.QueryRow(`SELECT COALESCE(SUM(pgsize),0) FROM dbstat WHERE name IN ('request_logs','idx_request_logs_time','idx_request_logs_category_status')`).Scan(&dbstatBytes); err == nil && dbstatBytes > 0 {
		stats.ApproxBytes = dbstatBytes
	} else {
		var textBytes int64
		_ = a.db.db.QueryRow(`SELECT COALESCE(SUM(LENGTH(COALESCE(site_name,''))+LENGTH(COALESCE(method,''))+LENGTH(COALESCE(path,''))+LENGTH(COALESCE(client_ip,''))+LENGTH(COALESCE(user_agent,''))+LENGTH(COALESCE(upstream_user_agent,''))+LENGTH(COALESCE(backend_address,''))+LENGTH(COALESCE(resource_category,''))),0) FROM request_logs`).Scan(&textBytes)
		stats.ApproxBytes = textBytes + stats.Count*96
	}
	if a.dbPath != "" && a.dbPath != ":memory:" && !strings.HasPrefix(a.dbPath, "file:") {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if info, err := os.Stat(a.dbPath + suffix); err == nil {
				stats.DBBytes += info.Size()
			}
		}
	}
	a.jsonOK(w, stats)
}

// --- Backup export history ---

type backupHistoryEntry struct {
	ID         int64  `json:"id"`
	CreatedAt  string `json:"created_at"`
	SizeBytes  int64  `json:"size_bytes"`
	IncludeTLS bool   `json:"include_tls"`
	AppVersion string `json:"app_version"`
}

func (d *DB) ensureBackupHistoryTable() error {
	_, err := d.db.Exec(`CREATE TABLE IF NOT EXISTS backup_history (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
		size_bytes INTEGER NOT NULL DEFAULT 0,
		include_tls INTEGER NOT NULL DEFAULT 0,
		app_version TEXT NOT NULL DEFAULT ''
	)`)
	return err
}

func (d *DB) recordBackupHistory(sizeBytes int64, includeTLS bool) {
	if d == nil || d.db == nil {
		return
	}
	if err := d.ensureBackupHistoryTable(); err != nil {
		return
	}
	_, _ = d.db.Exec(`INSERT INTO backup_history (size_bytes, include_tls, app_version) VALUES (?,?,?)`,
		sizeBytes, sqliteBool(includeTLS), appVersion)
	// Keep only the newest 50 records.
	_, _ = d.db.Exec(`DELETE FROM backup_history WHERE id NOT IN (SELECT id FROM backup_history ORDER BY id DESC LIMIT 50)`)
}

func (a *App) handleBackupHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		a.jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	entries := []backupHistoryEntry{}
	if err := a.db.ensureBackupHistoryTable(); err == nil {
		rows, err := a.db.db.Query(`SELECT id, created_at, size_bytes, include_tls, app_version FROM backup_history ORDER BY id DESC LIMIT 50`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var entry backupHistoryEntry
				var includeTLS int
				if rows.Scan(&entry.ID, &entry.CreatedAt, &entry.SizeBytes, &includeTLS, &entry.AppVersion) == nil {
					entry.IncludeTLS = includeTLS == 1
					entries = append(entries, entry)
				}
			}
		}
	}
	a.jsonOK(w, entries)
}

// --- DNS resolution check for bound ingress domains ---

type domainResolveResult struct {
	Host      string   `json:"host"`
	Addresses []string `json:"addresses"`
	CNAME     string   `json:"cname,omitempty"`
	Error     string   `json:"error,omitempty"`
}

var domainResolveLookup = func(ctx context.Context, host string) ([]string, string, error) {
	resolver := net.DefaultResolver
	addrs, err := resolver.LookupHost(ctx, host)
	cname, _ := resolver.LookupCNAME(ctx, host)
	cname = strings.TrimSuffix(cname, ".")
	if strings.EqualFold(cname, host) {
		cname = ""
	}
	sort.Strings(addrs)
	return addrs, cname, err
}

func (a *App) handleDomainResolve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		a.jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Hosts []string `json:"hosts"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		a.jsonErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	if len(req.Hosts) > 16 {
		a.jsonErr(w, http.StatusBadRequest, "最多检测 16 个域名")
		return
	}
	results := make([]domainResolveResult, len(req.Hosts))
	var wg sync.WaitGroup
	for i, raw := range req.Hosts {
		host, err := normalizePublicHost(raw)
		if err != nil || host == "" {
			results[i] = domainResolveResult{Host: strings.TrimSpace(raw), Addresses: []string{}, Error: "域名格式无效"}
			continue
		}
		wg.Add(1)
		go func(i int, host string) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
			defer cancel()
			addrs, cname, err := domainResolveLookup(ctx, host)
			result := domainResolveResult{Host: host, Addresses: addrs, CNAME: cname}
			if result.Addresses == nil {
				result.Addresses = []string{}
			}
			if err != nil {
				result.Error = "解析失败：" + err.Error()
			} else if len(addrs) == 0 {
				result.Error = "没有解析到 IP 记录"
			}
			results[i] = result
		}(i, host)
	}
	wg.Wait()
	a.jsonOK(w, results)
}
