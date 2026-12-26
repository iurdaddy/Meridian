package main

import (
	"strings"
	"testing"
	"time"
)

func TestPanelLoginFailureTrackerThresholdAndWindow(t *testing.T) {
	tracker := newPanelLoginFailureTracker()
	now := time.Unix(1700000000, 0)
	for i := 1; i < 5; i++ {
		count, triggered := tracker.record("203.0.113.7", now.Add(time.Duration(i)*time.Minute), 5, 10*time.Minute)
		if triggered || count != i {
			t.Fatalf("failure %d: count=%d triggered=%v", i, count, triggered)
		}
	}
	count, triggered := tracker.record("203.0.113.7", now.Add(5*time.Minute), 5, 10*time.Minute)
	if !triggered || count != 5 {
		t.Fatalf("5th failure must trigger: count=%d triggered=%v", count, triggered)
	}
	// Counter cleared after triggering.
	count, triggered = tracker.record("203.0.113.7", now.Add(6*time.Minute), 5, 10*time.Minute)
	if triggered || count != 1 {
		t.Fatalf("after trigger counter restarts: count=%d triggered=%v", count, triggered)
	}
	// Failures outside the window expire.
	tracker.reset("203.0.113.7")
	tracker.record("203.0.113.7", now, 5, 10*time.Minute)
	count, triggered = tracker.record("203.0.113.7", now.Add(11*time.Minute), 5, 10*time.Minute)
	if triggered || count != 1 {
		t.Fatalf("expired failure must not count: count=%d triggered=%v", count, triggered)
	}
	// Success reset.
	tracker.reset("203.0.113.7")
	count, _ = tracker.record("203.0.113.7", now.Add(12*time.Minute), 5, 10*time.Minute)
	if count != 1 {
		t.Fatalf("reset must clear counter, count=%d", count)
	}
}

func TestPanelAutoBanCreatesBlocklistEntry(t *testing.T) {
	app := newTestApp(t)
	settings := app.db.currentSystemSettings()
	if !settings.AutoBanPanelEnabled || settings.AutoBanPanelThreshold != 5 ||
		settings.AutoBanPanelWindowMin != 10 || settings.AutoBanPanelMinutes != 60 {
		t.Fatalf("defaults: %+v", settings)
	}
	now := time.Now()
	for i := 0; i < 4; i++ {
		if app.notePanelLoginFailure("203.0.113.8", now.Add(time.Duration(i)*time.Minute)) {
			t.Fatal("must not ban before threshold")
		}
	}
	if !app.notePanelLoginFailure("203.0.113.8", now.Add(4*time.Minute)) {
		t.Fatal("5th failure must auto-ban")
	}
	entries, err := parseIPBlocklist(app.db.currentSystemSettings().IPBlocklist)
	if err != nil || len(entries) != 1 {
		t.Fatalf("blocklist entries=%v err=%v", entries, err)
	}
	entry := entries[0]
	if entry.IPOrCIDR != "203.0.113.8" || entry.ExpiresAt != now.Add(4*time.Minute).Unix()+3600 ||
		!strings.Contains(entry.Note, "自动拉黑") {
		t.Fatalf("entry: %+v", entry)
	}
}

func TestPanelAutoBanWhitelistExemptAndDisabled(t *testing.T) {
	app := newTestApp(t)
	settings := app.db.currentSystemSettings()
	settings.IPAllowlist = "203.0.113.9"
	if err := app.db.saveSystemSettings(settings); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1700000000, 0)
	for i := 0; i < 8; i++ {
		if app.notePanelLoginFailure("203.0.113.9", now.Add(time.Duration(i)*time.Minute)) {
			t.Fatal("allowlisted IP must never be auto-banned")
		}
	}
	settings = app.db.currentSystemSettings()
	settings.AutoBanPanelEnabled = false
	if err := app.db.saveSystemSettings(settings); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		if app.notePanelLoginFailure("203.0.113.10", now.Add(time.Duration(i)*time.Minute)) {
			t.Fatal("disabled auto-ban must not ban")
		}
	}
	if got := app.db.currentSystemSettings().IPBlocklist; got != "" {
		t.Fatalf("blocklist must stay empty, got %q", got)
	}
	// Settings round-trip for the new fields.
	settings = app.db.currentSystemSettings()
	settings.AutoBanPanelEnabled = true
	settings.AutoBanPanelThreshold = 10
	settings.AutoBanPanelWindowMin = 30
	settings.AutoBanPanelMinutes = 360
	if err := app.db.saveSystemSettings(settings); err != nil {
		t.Fatal(err)
	}
	loaded, err := app.db.loadSystemSettings()
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.AutoBanPanelEnabled || loaded.AutoBanPanelThreshold != 10 ||
		loaded.AutoBanPanelWindowMin != 30 || loaded.AutoBanPanelMinutes != 360 {
		t.Fatalf("round trip: %+v", loaded)
	}
}
