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

// TestTrafficStats_DomainHistoryRangesAndNormalization verifies multi-day domain aggregation, normalization, primary lane selection, and backward-compatible JSON loading.
func TestTrafficStats_DomainHistoryRangesAndNormalization(t *testing.T) {
	ts := NewTrafficStats()
	day0 := time.Date(2026, 11, 29, 14, 0, 0, 0, time.Local)
	cur := day0
	ts.SetNowFuncForTest(func() time.Time { return cur })

	// Day -15 (in 30d, outside 7d)
	cur = day0.AddDate(0, 0, -15)
	ts.AddBytesWithTarget("Google Chrome", "preset-gfw", "Archive.Example.COM.", 5000, 500)

	// Day -3 (in 7d, outside today)
	cur = day0.AddDate(0, 0, -3)
	ts.AddBytesWithTarget("Google Chrome", "preset-gfw", "github.com", 2000, 200)

	// Today: mixed case / trailing dot normalization + multi-lane split + IP fallback target.
	cur = day0
	ts.AddBytesWithTarget("Cursor", "preset-ai-services", "API.OpenAI.com.", 3000, 300)
	ts.AddBytesWithTarget("Cursor", "preset-ai-services", " api.openai.com ", 1000, 100)
	ts.AddBytesWithTarget("Google Chrome", "preset-ai-services", "github.com", 100, 50)
	ts.AddBytesWithTarget("Google Chrome", "preset-gfw", "github.com", 600, 100)
	ts.AddBytesWithTarget("System", "preset-cn-direct", "1.1.1.1", 400, 100)
	// Empty target records app traffic without creating an empty domain row.
	ts.AddBytesWithTarget("System", "preset-cn-direct", "  ", 200, 50)

	today := ts.DomainHistory(1)
	if today.TotalDownload != 5300 || today.TotalUpload != 700 {
		t.Fatalf("unexpected today totals: dl=%d ul=%d", today.TotalDownload, today.TotalUpload)
	}
	if len(today.Domains) != 3 {
		t.Fatalf("expected 3 domains today, got %+v", today.Domains)
	}
	if today.Domains[0].Domain != "api.openai.com" || today.Domains[0].Download != 4000 || today.Domains[0].Upload != 400 || today.Domains[0].PrimaryLaneID != "preset-ai-services" {
		t.Fatalf("unexpected #1 domain today: %+v", today.Domains[0])
	}
	if today.Domains[1].Domain != "github.com" || today.Domains[1].PrimaryLaneID != "preset-gfw" || today.Domains[1].ByLane["preset-ai-services"] != 150 {
		t.Fatalf("unexpected #2 domain today: %+v", today.Domains[1])
	}
	if today.Domains[2].Domain != "1.1.1.1" {
		t.Fatalf("unexpected #3 domain today: %+v", today.Domains[2])
	}

	week := ts.DomainHistory(7)
	if len(week.Domains) != 3 || week.Domains[0].Domain != "api.openai.com" || week.Domains[1].Domain != "github.com" {
		t.Fatalf("unexpected 7d domain ranking: %+v", week.Domains)
	}
	// github.com in 7d: 2200 + 850 = 3050
	if week.Domains[1].Download+week.Domains[1].Upload != 3050 {
		t.Fatalf("expected github.com 7d total=3050, got %+v", week.Domains[1])
	}

	month := ts.DomainHistory(30)
	if len(month.Domains) != 4 || month.Domains[0].Domain != "archive.example.com" {
		t.Fatalf("expected archive.example.com #1 over 30d, got %+v", month.Domains)
	}

	// Verify backward compatibility when loading legacy JSON without a "domains" field.
	legacyPath := filepath.Join(t.TempDir(), "legacy_traffic_stats.json")
	legacyJSON := `{"version":1,"days":{"2026-11-29":{"dl":1024,"ul":256,"apps":{"Cursor":{"dl":1024,"ul":256,"byLane":{"preset-ai-services":1280}}}}}}`
	if err := os.WriteFile(legacyPath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatalf("write legacy json: %v", err)
	}
	legacyTS := NewTrafficStats()
	legacyTS.SetNowFuncForTest(func() time.Time { return day0 })
	if err := legacyTS.Load(legacyPath); err != nil {
		t.Fatalf("Load legacy json failed: %v", err)
	}
	if got := legacyTS.AppHistory(1); len(got.Apps) != 1 || got.Apps[0].AppName != "Cursor" {
		t.Fatalf("expected legacy apps restored cleanly, got %+v", got.Apps)
	}
	if got := legacyTS.DomainHistory(1); len(got.Domains) != 0 || got.TotalDownload != 1024 {
		t.Fatalf("expected legacy domains empty with preserved totals, got %+v", got)
	}
}

// TestTrafficStats_DomainTop200PruningAndPersistence verifies per-day domain cardinality is bounded to Top 200 by total bytes across persist/load.
func TestTrafficStats_DomainTop200PruningAndPersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "traffic_stats.json")
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.Local)

	ts1 := NewTrafficStats()
	ts1.SetNowFuncForTest(func() time.Time { return now })

	// Record 260 distinct domains with strictly increasing bytes so top 200 are 61..260.
	for i := 1; i <= 260; i++ {
		dom := "cdn-" + string(rune('a'+(i%26))) + "-" + time.Duration(i).String() + ".example.net"
		ts1.AddBytesWithTarget("Chrome", "preset-gfw", dom, uint64(i*100), uint64(i*10))
	}
	// Also record a very heavy domain that must definitely survive pruning.
	ts1.AddBytesWithTarget("Cursor", "preset-ai-services", "api.anthropic.com", 9999999, 1000)

	if saved, err := ts1.SaveIfDirty(path); err != nil || !saved {
		t.Fatalf("SaveIfDirty failed: saved=%v err=%v", saved, err)
	}

	hist1 := ts1.DomainHistory(1)
	if len(hist1.Domains) != TrafficMaxDomainsPerDay {
		t.Fatalf("expected domain map pruned to %d after SaveIfDirty, got %d", TrafficMaxDomainsPerDay, len(hist1.Domains))
	}
	if hist1.Domains[0].Domain != "api.anthropic.com" {
		t.Fatalf("expected heaviest domain api.anthropic.com at #1, got %+v", hist1.Domains[0])
	}

	// Reload into a fresh TrafficStats and verify persistence round-trip preserves exact Top 200.
	ts2 := NewTrafficStats()
	ts2.SetNowFuncForTest(func() time.Time { return now })
	if err := ts2.Load(path); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	hist2 := ts2.DomainHistory(1)
	if len(hist2.Domains) != TrafficMaxDomainsPerDay {
		t.Fatalf("expected %d persisted domains after Load, got %d", TrafficMaxDomainsPerDay, len(hist2.Domains))
	}
	if hist2.Domains[0].Domain != "api.anthropic.com" || hist2.Domains[0].Download != 9999999 {
		t.Fatalf("expected api.anthropic.com restored cleanly, got %+v", hist2.Domains[0])
	}
	// Total daily bytes must still include pruned tail domains.
	if hist2.TotalDownload != hist1.TotalDownload || hist2.TotalUpload != hist1.TotalUpload {
		t.Fatalf("expected persisted totals (%d,%d) to match (%d,%d)", hist2.TotalDownload, hist2.TotalUpload, hist1.TotalDownload, hist1.TotalUpload)
	}
}

// TestTrafficStats_ActiveConnsTrackingRatesAndClose verifies per-connection live byte/rate sampling, snapshot ordering, and deadlock-free single/all close callbacks.
func TestTrafficStats_ActiveConnsTrackingRatesAndClose(t *testing.T) {
	ts := NewTrafficStats()
	base := time.Date(2026, 11, 29, 10, 0, 0, 0, time.Local)
	cur := base
	ts.SetNowFuncForTest(func() time.Time { return cur })

	ts.Sample(cur)

	var id1, id2 uint64
	closed1, closed2 := 0, 0
	id1 = ts.OpenTrackedConn(ActiveConnMeta{
		Network:       "tcp",
		AppName:       "Cursor",
		Target:        "api.openai.com",
		Port:          443,
		LaneID:        "preset-ai-services",
		OutboundLabel: "JP-Tokyo-01",
		CloseFn: func() {
			closed1++
			ts.CloseTrackedConn(id1)
		},
	})
	id2 = ts.OpenTrackedConn(ActiveConnMeta{
		Network:       "udp",
		AppName:       "Google Chrome",
		Target:        "youtube.com",
		Port:          443,
		LaneID:        "preset-gfw",
		OutboundLabel: "SG-Edge-02 → WARP",
		CloseFn: func() {
			closed2++
			ts.CloseTrackedConn(id2)
		},
	})

	cur = base.Add(1 * time.Second)
	ts.AddConnBytes(id1, "Cursor", "preset-ai-services", "api.openai.com", 1024*1024, 128*1024)
	ts.AddConnBytes(id2, "Google Chrome", "preset-gfw", "youtube.com", 4*1024*1024, 64*1024)
	ts.Sample(cur)

	snaps := ts.ActiveConnsSnapshot()
	if len(snaps) != 2 {
		t.Fatalf("expected 2 active conns, got %d", len(snaps))
	}
	// Highest live rate (id2) must rank #1.
	if snaps[0].ID != id2 || snaps[0].DownloadBps != float64(4*1024*1024) || snaps[0].OutboundLabel != "SG-Edge-02 → WARP" {
		t.Fatalf("unexpected #1 active conn: %+v", snaps[0])
	}
	if snaps[1].ID != id1 || snaps[1].Download != 1024*1024 || snaps[1].Upload != 128*1024 {
		t.Fatalf("unexpected #2 active conn: %+v", snaps[1])
	}

	// Closing a single connection invokes its CloseFn without deadlocking and decrements counters once.
	if !ts.CloseActiveConn(id1) {
		t.Fatalf("expected CloseActiveConn(id1) to succeed")
	}
	if closed1 != 1 || ts.SpeedSnapshot().ActiveConns != 1 {
		t.Fatalf("expected id1 closed once with 1 active remaining, closed1=%d active=%d", closed1, ts.SpeedSnapshot().ActiveConns)
	}
	// Duplicate CloseTrackedConn is idempotent.
	ts.CloseTrackedConn(id1)
	if ts.SpeedSnapshot().ActiveConns != 1 {
		t.Fatalf("expected idempotent duplicate close to keep active=1, got %d", ts.SpeedSnapshot().ActiveConns)
	}

	// CloseAllActiveConns closes remaining connections.
	if n := ts.CloseAllActiveConns(); n != 1 {
		t.Fatalf("expected CloseAllActiveConns to close 1 remaining conn, got %d", n)
	}
	if closed2 != 1 || len(ts.ActiveConnsSnapshot()) != 0 || ts.SpeedSnapshot().ActiveConns != 0 {
		t.Fatalf("expected all active conns closed cleanly, closed2=%d active=%d", closed2, ts.SpeedSnapshot().ActiveConns)
	}
}

