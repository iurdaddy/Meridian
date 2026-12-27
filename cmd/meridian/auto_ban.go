package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"sync"
	"time"
)

// Panel-login auto-ban: repeated failed 后台面板 logins from one IP add it to
// the access-control blocklist for a while. Counters are in-memory only, so a
// restart clears them (the blocklist entries themselves persist). Allowlisted
// IPs are exempt and a successful login clears the counter.

type panelLoginFailureTracker struct {
	mu       sync.Mutex
	failures map[string][]time.Time
}

func newPanelLoginFailureTracker() *panelLoginFailureTracker {
	return &panelLoginFailureTracker{failures: make(map[string][]time.Time)}
}

// record adds one failure inside the sliding window and reports the count in
// the window and whether the threshold was reached.
func (t *panelLoginFailureTracker) record(client string, now time.Time, threshold int, window time.Duration) (int, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	cutoff := now.Add(-window)
	kept := t.failures[client][:0]
	for _, at := range t.failures[client] {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	kept = append(kept, now)
	if len(kept) >= threshold {
		delete(t.failures, client)
		return len(kept), true
	}
	t.failures[client] = kept
	// Opportunistic cleanup so the map cannot grow without bound.
	if len(t.failures) > 10000 {
		for key, times := range t.failures {
			if len(times) == 0 || !times[len(times)-1].After(cutoff) {
				delete(t.failures, key)
			}
		}
	}
	return len(kept), false
}

func (t *panelLoginFailureTracker) reset(client string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.failures, client)
}

func (a *App) autoBanTracker() *panelLoginFailureTracker {
	a.autoBanOnce.Do(func() {
		if a.panelLoginFailures == nil {
			a.panelLoginFailures = newPanelLoginFailureTracker()
		}
	})
	return a.panelLoginFailures
}

// addIPBlockEntry inserts or replaces one blocklist entry and returns the
// encoded blocklist. Shared by the manual block endpoint and auto-ban.
func addIPBlockEntry(rawBlocklist, canonical string, durationSeconds int64, note string, now time.Time) (string, error) {
	return addIPBlockEntrySource(rawBlocklist, canonical, durationSeconds, note, "", now)
}

func addIPBlockEntrySource(rawBlocklist, canonical string, durationSeconds int64, note, source string, now time.Time) (string, error) {
	entries, err := parseIPBlocklist(rawBlocklist)
	if err != nil {
		return "", err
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
	entry := ipBlockEntry{IPOrCIDR: canonical, Note: note, CreatedAt: now.Unix(), Source: source}
	if durationSeconds > 0 {
		entry.ExpiresAt = now.Unix() + durationSeconds
	}
	kept = append(kept, entry)
	encoded, err := json.Marshal(kept)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// notePanelLoginFailure counts one failed panel login and auto-bans the IP
// when the configured threshold is reached. Returns true when a ban was added.
func (a *App) notePanelLoginFailure(client string, now time.Time) bool {
	settings := a.db.currentSystemSettings()
	if !settings.AutoBanPanelEnabled {
		return false
	}
	ip := net.ParseIP(client)
	if ip == nil {
		return false
	}
	if ipMatchesList(ip, splitIPList(settings.IPAllowlist)) {
		return false
	}
	count, triggered := a.autoBanTracker().record(client, now,
		settings.AutoBanPanelThreshold, time.Duration(settings.AutoBanPanelWindowMin)*time.Minute)
	if !triggered {
		return false
	}
	canonical, _, err := parseIPOrCIDR(client)
	if err != nil {
		return false
	}
	encoded, err := addIPBlockEntrySource(settings.IPBlocklist, canonical,
		int64(settings.AutoBanPanelMinutes)*60, "自动拉黑：后台登录失败", "auto_ban", now)
	if err != nil {
		log.Printf("panel auto-ban: encode blocklist: %v", err)
		return false
	}
	settings.IPBlocklist = encoded
	if err := a.db.saveSystemSettings(settings); err != nil {
		log.Printf("panel auto-ban: save settings: %v", err)
		return false
	}
	go a.notifyPanelAutoBan(canonical, count, settings.AutoBanPanelMinutes, now)
	return true
}

func (a *App) notifyPanelAutoBan(ip string, failures, banMinutes int, now time.Time) {
	stored, err := a.db.telegramReportSettings()
	if err != nil || !stored.Configured {
		return
	}
	token, err := decryptTelegramBotToken(stored.BotTokenCiphertext)
	if err != nil || token == "" {
		return
	}
	duration := fmt.Sprintf("%d 分钟", banMinutes)
	if banMinutes%60 == 0 {
		duration = fmt.Sprintf("%d 小时", banMinutes/60)
	}
	message := fmt.Sprintf("Meridian 后台登录自动拉黑\nIP：%s\n失败次数：%d 次\n拉黑时长：%s\n时间：%s",
		ip, failures, duration, now.Format("2006-01-02 15:04:05"))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := sendTelegramReport(ctx, token, stored.ChatID, message); err != nil {
		log.Printf("panel auto-ban: telegram notify: %v", err)
	}
}
