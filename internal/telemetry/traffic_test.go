package telemetry

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestTrafficStats_ActiveConnections verifies global, per-app, and per-lane active connection counting and underflow clamping.
func TestTrafficStats_ActiveConnections(t *testing.T) {
	ts := NewTrafficStats()
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.Local)
	ts.SetNowFuncForTest(func() time.Time { return now })

	ts.OpenConn("Cursor", "preset-ai-services")
	ts.OpenConn("Cursor", "preset-ai-services")
	ts.OpenConn("Google Chrome", "preset-gfw")

	snap := ts.SpeedSnapshot()
	if snap.ActiveConns != 3 {
		t.Fatalf("expected 3 active conns, got %d", snap.ActiveConns)
	}

	lanes := ts.LaneSnapshot()
	if lanes["preset-ai-services"].ActiveConns != 2 {
		t.Fatalf("expected 2 active conns on AI lane, got %d", lanes["preset-ai-services"].ActiveConns)
	}
	if lanes["preset-gfw"].ActiveConns != 1 {
		t.Fatalf("expected 1 active conn on GFW lane, got %d", lanes["preset-gfw"].ActiveConns)
	}

	ts.CloseConn("Cursor", "preset-ai-services")
	ts.CloseConn("Cursor", "preset-ai-services")
	// Extra close must clamp to 0 rather than going negative.
	ts.CloseConn("Cursor", "preset-ai-services")

	snap = ts.SpeedSnapshot()
	if snap.ActiveConns != 1 {
		t.Fatalf("expected 1 active conn after closes, got %d", snap.ActiveConns)
	}
	lanes = ts.LaneSnapshot()
	if lanes["preset-ai-services"].ActiveConns != 0 {
		t.Fatalf("expected AI lane active conns clamped to 0, got %d", lanes["preset-ai-services"].ActiveConns)
	}
}

// TestTrafficStats_SpeedRingBufferAndPerLaneRates verifies 60s rolling speed sampling, peak tracking, and per-lane live throughput.
func TestTrafficStats_SpeedRingBufferAndPerLaneRates(t *testing.T) {
	ts := NewTrafficStats()
	base := time.Date(2026, 11, 29, 10, 0, 0, 0, time.Local)
	cur := base
	ts.SetNowFuncForTest(func() time.Time { return cur })

	// Establish baseline sample at t=0.
	ts.Sample(cur)

	// t=1s: 2 MB download on AI, 1 MB download + 512 KB upload on GFW.
	cur = base.Add(1 * time.Second)
	ts.AddBytes("Cursor", "preset-ai-services", 2*1024*1024, 256*1024)
	ts.AddBytes("Google Chrome", "preset-gfw", 1*1024*1024, 512*1024)
	ts.Sample(cur)

	snap := ts.SpeedSnapshot()
	if len(snap.Samples) != TrafficSpeedWindowSeconds {
		t.Fatalf("expected %d samples, got %d", TrafficSpeedWindowSeconds, len(snap.Samples))
	}
	wantDL := float64(3 * 1024 * 1024)
	wantUL := float64(768 * 1024)
	if snap.CurrentDownloadBps != wantDL {
		t.Fatalf("expected current download %.0f B/s, got %.0f", wantDL, snap.CurrentDownloadBps)
	}
	if snap.CurrentUploadBps != wantUL {
		t.Fatalf("expected current upload %.0f B/s, got %.0f", wantUL, snap.CurrentUploadBps)
	}
	if snap.PeakDownloadBps != wantDL {
		t.Fatalf("expected peak download %.0f B/s, got %.0f", wantDL, snap.PeakDownloadBps)
	}

	lanes := ts.LaneSnapshot()
	if lanes["preset-ai-services"].DownloadBps != float64(2*1024*1024) {
		t.Fatalf("expected AI lane download 2MB/s, got %.0f", lanes["preset-ai-services"].DownloadBps)
	}
	if lanes["preset-ai-services"].TodayDownload != 2*1024*1024 {
		t.Fatalf("expected AI lane today download 2MB, got %d", lanes["preset-ai-services"].TodayDownload)
	}

	// Advance 60 more idle seconds so the initial spike rolls out of the 60s window.
	for i := 0; i < TrafficSpeedWindowSeconds; i++ {
		cur = cur.Add(1 * time.Second)
		ts.Sample(cur)
	}

	snap = ts.SpeedSnapshot()
	if snap.CurrentDownloadBps != 0 || snap.PeakDownloadBps != 0 {
		t.Fatalf("expected spike to roll out after 60 idle samples, got cur=%.0f peak=%.0f", snap.CurrentDownloadBps, snap.PeakDownloadBps)
	}
	lanes = ts.LaneSnapshot()
	if lanes["preset-ai-services"].DownloadBps != 0 {
		t.Fatalf("expected idle AI lane download rate 0, got %.0f", lanes["preset-ai-services"].DownloadBps)
	}
	if lanes["preset-ai-services"].TodayDownload != 2*1024*1024 {
		t.Fatalf("expected AI lane today volume preserved, got %d", lanes["preset-ai-services"].TodayDownload)
	}
}

// TestTrafficStats_AppHistoryRangesAndPrimaryLane verifies 1d/7d/30d aggregation, sorting, primary lane selection, and 30-day retention.
func TestTrafficStats_AppHistoryRangesAndPrimaryLane(t *testing.T) {
	ts := NewTrafficStats()
	day0 := time.Date(2026, 11, 29, 14, 0, 0, 0, time.Local)
	cur := day0
	ts.SetNowFuncForTest(func() time.Time { return cur })

	// Day -35 (beyond 30-day retention): should be pruned.
	cur = day0.AddDate(0, 0, -35)
	ts.AddBytes("OldApp", "preset-gfw", 9999, 1)

	// Day -15 (in 30d, outside 7d): Chrome heavy traffic.
	cur = day0.AddDate(0, 0, -15)
	ts.AddBytes("Google Chrome", "preset-gfw", 5000, 500)

	// Day -3 (in 7d, outside today): Chrome + Spotify.
	cur = day0.AddDate(0, 0, -3)
	ts.AddBytes("Google Chrome", "preset-gfw", 2000, 200)
	ts.AddBytes("Spotify", "preset-streaming", 1500, 100)

	// Today: Cursor dominates today, Chrome has split traffic across AI and GFW.
	cur = day0
	ts.AddBytes("Cursor", "preset-ai-services", 3000, 300)
	ts.AddBytes("Google Chrome", "preset-ai-services", 100, 50)
	ts.AddBytes("Google Chrome", "preset-gfw", 800, 100)
	ts.OpenConn("Cursor", "preset-ai-services")

	// Prune old buckets via Sample.
	ts.Sample(cur)

	today := ts.AppHistory(1)
	if today.TotalDownload != 3900 || today.TotalUpload != 450 {
		t.Fatalf("unexpected today totals: dl=%d ul=%d", today.TotalDownload, today.TotalUpload)
	}
	if len(today.Apps) != 2 || today.Apps[0].AppName != "Cursor" || today.Apps[1].AppName != "Google Chrome" {
		t.Fatalf("unexpected today app ranking: %+v", today.Apps)
	}
	if today.Apps[0].PrimaryLaneID != "preset-ai-services" || today.Apps[0].ActiveConns != 1 {
		t.Fatalf("unexpected Cursor today stats: %+v", today.Apps[0])
	}
	if today.Apps[1].PrimaryLaneID != "preset-gfw" || today.Apps[1].ByLane["preset-ai-services"] != 150 {
		t.Fatalf("unexpected Chrome lane breakdown: %+v", today.Apps[1])
	}

	week := ts.AppHistory(7)
	if len(week.Apps) != 3 {
		t.Fatalf("expected 3 apps in 7d window, got %d", len(week.Apps))
	}
	// Cursor=3300, Chrome=3250 (2200+1050), Spotify=1600
	if week.Apps[0].AppName != "Cursor" || week.Apps[1].AppName != "Google Chrome" || week.Apps[2].AppName != "Spotify" {
		t.Fatalf("unexpected 7d ranking: %+v", week.Apps)
	}

	month := ts.AppHistory(30)
	if len(month.Apps) != 3 {
		t.Fatalf("expected 3 apps in 30d window (OldApp pruned), got %+v", month.Apps)
	}
	// Chrome=8750 > Cursor=3300 > Spotify=1600
	if month.Apps[0].AppName != "Google Chrome" {
		t.Fatalf("expected Chrome #1 over 30d, got %+v", month.Apps[0])
	}
}

// TestTrafficStats_PersistenceRoundTrip verifies atomic SaveIfDirty and Load restore daily app/lane stats and prune expired days.
func TestTrafficStats_PersistenceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "traffic_stats.json")

	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.Local)
	ts1 := NewTrafficStats()
	ts1.SetNowFuncForTest(func() time.Time { return now })

	// Clean stats should not create a file.
	if saved, err := ts1.SaveIfDirty(path); err != nil || saved {
		t.Fatalf("expected clean SaveIfDirty to no-op, saved=%v err=%v", saved, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected no file written when clean, stat err=%v", err)
	}

	ts1.AddBytes("Cursor", "preset-ai-services", 4096, 1024)
	if saved, err := ts1.SaveIfDirty(path); err != nil || !saved {
		t.Fatalf("expected dirty SaveIfDirty to write, saved=%v err=%v", saved, err)
	}
	// Subsequent save without new traffic should be a no-op.
	if saved, err := ts1.SaveIfDirty(path); err != nil || saved {
		t.Fatalf("expected second SaveIfDirty to no-op, saved=%v err=%v", saved, err)
	}

	ts2 := NewTrafficStats()
	ts2.SetNowFuncForTest(func() time.Time { return now })
	if err := ts2.Load(path); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	dl, ul := ts2.TodayTotal()
	if dl != 4096 || ul != 1024 {
		t.Fatalf("expected restored today totals (4096, 1024), got (%d, %d)", dl, ul)
	}
	hist := ts2.AppHistory(1)
	if len(hist.Apps) != 1 || hist.Apps[0].AppName != "Cursor" || hist.Apps[0].PrimaryLaneID != "preset-ai-services" {
		t.Fatalf("unexpected restored app history: %+v", hist.Apps)
	}
	lanes := ts2.LaneSnapshot()
	if lanes["preset-ai-services"].TodayDownload != 4096 || lanes["preset-ai-services"].TodayUpload != 1024 {
		t.Fatalf("unexpected restored lane totals: %+v", lanes["preset-ai-services"])
	}
}

// TestTrafficStats_LaneNamesPersistence verifies rule display names survive persistence so deleted rules stay readable in history.
func TestTrafficStats_LaneNamesPersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "traffic_stats.json")
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.Local)

	ts1 := NewTrafficStats()
	ts1.SetNowFuncForTest(func() time.Time { return now })
	ts1.SetLaneName("custom-git", "内网 Git")
	ts1.AddBytes("git", "custom-git", 2048, 512)

	if saved, err := ts1.SaveIfDirty(path); err != nil || !saved {
		t.Fatalf("expected SaveIfDirty to save, saved=%v err=%v", saved, err)
	}
	// Repeating the exact same name must be idempotent and not dirty the store.
	ts1.SetLaneName("custom-git", "内网 Git")
	if saved, err := ts1.SaveIfDirty(path); err != nil || saved {
		t.Fatalf("expected idempotent SetLaneName not to dirty store, saved=%v err=%v", saved, err)
	}

	ts2 := NewTrafficStats()
	ts2.SetNowFuncForTest(func() time.Time { return now })
	if err := ts2.Load(path); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if got := ts2.LaneName("custom-git"); got != "内网 Git" {
		t.Fatalf("expected restored lane name %q, got %q", "内网 Git", got)
	}
}

