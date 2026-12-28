package blocker

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// Tests that QueryLogger retains exactly at most 2000 entries in its ring buffer,
// correctly aggregates hourly metrics across the 24-hour window, and tracks Top domains.
func TestQueryLogger_RingBufferAndMetrics(t *testing.T) {
	ql := NewQueryLogger(2000)
	ql.SetDedupWindow(0)

	now := time.Now().Truncate(time.Hour)

	// Record 2500 entries across 3 hours
	for i := 0; i < 2500; i++ {
		verdict := VerdictAllowed
		rule := ""
		if i%5 == 0 {
			verdict = VerdictBlocked
			rule = "test-block"
		}
		domain := fmt.Sprintf("domain-%d.com", i%20)
		tOffset := now.Add(-time.Duration(i%3) * time.Hour)
		ql.RecordAt(domain, SourceDNS, verdict, rule, tOffset)
	}

	// 1. Ring buffer capacity: exactly 2000 entries
	entries := ql.GetEntries(0) // 0 means all
	if len(entries) != 2000 {
		t.Fatalf("expected ring buffer to have 2000 entries, got %d", len(entries))
	}
	// Entries should be returned newest first
	if entries[0].ID <= entries[len(entries)-1].ID {
		t.Fatalf("expected entries to be sorted newest first")
	}

	// 2. 24 Hourly Buckets
	buckets := ql.Get24HourlyBuckets(now)
	if len(buckets) != 24 {
		t.Fatalf("expected 24 hourly buckets, got %d", len(buckets))
	}
	var totalQueries, totalBlocked int64
	for _, b := range buckets {
		totalQueries += b.Total
		totalBlocked += b.Blocked
	}
	if totalQueries != 2500 {
		t.Fatalf("expected total queries 2500, got %d", totalQueries)
	}
	if totalBlocked != 500 {
		t.Fatalf("expected total blocked 500 (2500/5), got %d", totalBlocked)
	}

	// 3. Top blocked and allowed domains
	topBlocked := ql.GetTopBlocked(5)
	if len(topBlocked) == 0 {
		t.Fatalf("expected non-empty top blocked")
	}
	for i := 1; i < len(topBlocked); i++ {
		if topBlocked[i-1].Count < topBlocked[i].Count {
			t.Fatalf("top blocked not sorted descending")
		}
	}

	topAllowed := ql.GetTopAllowed(5)
	if len(topAllowed) == 0 {
		t.Fatalf("expected non-empty top allowed")
	}
	for i := 1; i < len(topAllowed); i++ {
		if topAllowed[i-1].Count < topAllowed[i].Count {
			t.Fatalf("top allowed not sorted descending")
		}
	}
}

// Tests that QueryLogger is thread-safe under concurrent logging.
func TestQueryLogger_Concurrency(t *testing.T) {
	ql := NewQueryLogger(2000)
	ql.SetDedupWindow(0)
	var wg sync.WaitGroup

	for g := 0; g < 10; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 300; i++ {
				d := fmt.Sprintf("worker-%d-dom.com", gid)
				ql.Record(d, SourceGateway, VerdictAllowed, "")
			}
		}(g)
	}
	wg.Wait()

	entries := ql.GetEntries(100)
	if len(entries) != 100 {
		t.Fatalf("expected 100 entries, got %d", len(entries))
	}
}

// Tests GetFilteredEntries and Top items caching for smooth UI rendering.
func TestQueryLogger_GetFilteredEntriesAndTopCaching(t *testing.T) {
	ql := NewQueryLogger(500)
	ql.Record("ad.special.com", SourceDNS, VerdictBlocked, "rule-ads")
	ql.Record("api.normal.com", SourceGateway, VerdictAllowed, "")
	ql.Record("tracker.special.net", SourceDNS, VerdictBlocked, "rule-tracker")
	ql.Record("cdn.assets.org", SourceGateway, VerdictAllowed, "")

	// 1. Filtered by blocked
	blockedEntries, total := ql.GetFilteredEntries("blocked", "", 10)
	if total != 4 {
		t.Fatalf("expected total 4, got %d", total)
	}
	if len(blockedEntries) != 2 {
		t.Fatalf("expected 2 blocked entries, got %d", len(blockedEntries))
	}
	for _, e := range blockedEntries {
		if e.Verdict != VerdictBlocked {
			t.Fatalf("expected VerdictBlocked, got %v", e.Verdict)
		}
	}

	// 2. Filtered by search query "special"
	searchEntries, _ := ql.GetFilteredEntries("", "special", 10)
	if len(searchEntries) != 2 {
		t.Fatalf("expected 2 entries matching 'special', got %d", len(searchEntries))
	}

	// 3. Cached top items check
	top1 := ql.GetTopBlocked(2)
	top2 := ql.GetTopBlocked(2)
	if len(top1) != 2 || len(top2) != 2 {
		t.Fatalf("expected 2 top blocked items")
	}
	if top1[0].Domain != top2[0].Domain {
		t.Fatalf("expected consistent top items from cache")
	}
}

// Tests that QueryLogger suppresses duplicate queries within the deduplication window (e.g. A and AAAA dual queries).
func TestQueryLogger_Deduplication(t *testing.T) {
	ql := NewQueryLogger(100)
	ql.SetDedupWindow(500 * time.Millisecond)

	now := time.Now()

	// 1. Same domain, same source, same verdict within 100ms -> suppressed
	ql.RecordAt("dual-query.com", SourceDNS, VerdictAllowed, "", now)
	ql.RecordAt("dual-query.com", SourceDNS, VerdictAllowed, "", now.Add(50*time.Millisecond))
	ql.RecordAt("dual-query.com", SourceDNS, VerdictAllowed, "", now.Add(100*time.Millisecond))

	entries := ql.GetEntries(10)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry after 3 rapid duplicate queries, got %d", len(entries))
	}

	// 2. Different domain -> recorded
	ql.RecordAt("other-domain.com", SourceDNS, VerdictAllowed, "", now.Add(150*time.Millisecond))
	entries = ql.GetEntries(10)
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries after distinct domain query, got %d", len(entries))
	}

	// 3. Different source (SourceGateway) -> recorded
	ql.RecordAt("dual-query.com", SourceGateway, VerdictAllowed, "", now.Add(200*time.Millisecond))
	entries = ql.GetEntries(10)
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries after Gateway query, got %d", len(entries))
	}

	// 4. Same query after deduplication window (600ms > 500ms) -> recorded
	ql.RecordAt("dual-query.com", SourceDNS, VerdictAllowed, "", now.Add(600*time.Millisecond))
	entries = ql.GetEntries(10)
	if len(entries) != 4 {
		t.Fatalf("expected 4 entries after window expiration, got %d", len(entries))
	}
}

// Tests that multiple concurrent Gateway connections to the exact same domain are both recorded
// (not suppressed by dedup), and AnnotateBySource maps precisely by SourcePort without cross-mislabeling.
func TestQueryLogger_AnnotateBySourcePort_ConcurrentExact(t *testing.T) {
	ql := NewQueryLogger(50)
	ql.SetDedupWindow(800 * time.Millisecond) // dedup active

	now := time.Now()
	// Two concurrent connections to the exact same domain within 10ms, with parentheses in chain
	id1 := ql.RecordAtWithChain("same-domain.com", SourceGateway, VerdictAllowed, "", "domain_suffix(same-domain.com) -> PROXY_POOL -> node-1", now)
	id2 := ql.RecordAtWithChain("same-domain.com", SourceGateway, VerdictAllowed, "", "domain_suffix(same-domain.com) -> PROXY_POOL -> node-2", now.Add(10*time.Millisecond))

	if id1 == 0 || id2 == 0 {
		t.Fatalf("expected both Gateway connections to be recorded (not dropped by dedup), got id1=%d, id2=%d", id1, id2)
	}

	ql.BindSourceConn("127.0.0.1:50001", id1)
	ql.BindSourceConn("127.0.0.1:50002", id2)

	// Connection 2 fails
	ok := ql.AnnotateBySource("127.0.0.1:50002", "远端断开: EOF")
	if !ok {
		t.Fatalf("expected AnnotateBySource for 127.0.0.1:50002 to succeed")
	}

	entries := ql.GetEntries(10)
	// entries[0] is id2 (newest)
	if entries[0].ID != id2 || entries[0].Error != "远端断开: EOF" {
		t.Errorf("expected id2 to be annotated with failure error, got %+v", entries[0])
	}

	// entries[1] is id1 (older), must remain completely un-annotated!
	if entries[1].ID != id1 || entries[1].Error != "" {
		t.Errorf("expected id1 to remain untouched, got %+v", entries[1])
	}

	// Calling AnnotateBySource again for id2 must return false (already consumed/unbound)
	if ql.AnnotateBySource("127.0.0.1:50002", "some-other-err") {
		t.Errorf("expected second annotate for same source to return false")
	}
}

// Tests that AnnotateDurationBySource sets the duration and unbinds the source port mapping.
func TestQueryLogger_AnnotateDurationBySource(t *testing.T) {
	ql := NewQueryLogger(50)
	ql.SetDedupWindow(0)

	id := ql.RecordWithChain("fast-page.com", SourceGateway, VerdictAllowed, "", "final -> direct")
	ql.BindSourceConn("127.0.0.1:40001", id)

	ok := ql.AnnotateDurationBySource("127.0.0.1:40001", 125*time.Millisecond)
	if !ok {
		t.Fatalf("expected AnnotateDurationBySource to succeed")
	}

	entries := ql.GetEntries(1)
	if len(entries) == 0 || entries[0].Duration != 125*time.Millisecond {
		t.Errorf("expected duration to be 125ms, got %v", entries[0].Duration)
	}

	// Second annotate must return false because mapping was consumed
	if ql.AnnotateDurationBySource("127.0.0.1:40001", 200*time.Millisecond) {
		t.Errorf("expected subsequent annotate to fail")
	}
}




// Regression: Gateway entries must keep their transport, and a duration annotated
// by source after a retry must still land on the entry (the binding is consumed once).
func TestQueryLogger_NetworkAndDurationBySource(t *testing.T) {
	l := NewQueryLogger(16)
	id := l.RecordWithChain("1.2.3.4", SourceGateway, VerdictAllowed, "", "final")
	l.SetNetworkByLogID(id, "udp")
	l.BindSourceConn("127.0.0.1:5555", id)
	if !l.AnnotateDurationBySource("127.0.0.1:5555", 40*time.Millisecond) {
		t.Fatal("expected duration to be annotated")
	}
	entries, _ := l.GetFilteredEntries("", "", 10)
	if len(entries) != 1 || entries[0].Network != "udp" || entries[0].Duration != 40*time.Millisecond {
		t.Fatalf("unexpected entry: %+v", entries)
	}
}

// TestQueryLogger_Get24hStatsSummaryExcludesStaleHours verifies 24h summary excludes queries older than the 24-hour sliding window.
func TestQueryLogger_Get24hStatsSummaryExcludesStaleHours(t *testing.T) {
	l := NewQueryLogger(32)
	l.SetDedupWindow(0)
	now := time.Date(2026, 11, 29, 15, 30, 0, 0, time.Local)

	// 26 hours ago: outside 24h window.
	l.RecordAt("stale-ad.example", SourceDNS, VerdictBlocked, "ads", now.Add(-26*time.Hour))
	// Within 24h window: 2 allowed, 1 blocked.
	l.RecordAt("recent-ok.example", SourceDNS, VerdictAllowed, "", now.Add(-2*time.Hour))
	l.RecordAt("recent-ok2.example", SourceDNS, VerdictAllowed, "", now.Add(-1*time.Hour))
	l.RecordAt("recent-ad.example", SourceDNS, VerdictBlocked, "ads", now.Add(-10*time.Minute))

	tot24, blk24 := l.Get24hStatsSummary(now)
	if tot24 != 3 || blk24 != 1 {
		t.Fatalf("expected 24h summary total=3 blocked=1, got total=%d blocked=%d", tot24, blk24)
	}
	// Process-lifetime summary still includes the stale query.
	totAll, blkAll := l.GetStatsSummary()
	if totAll != 4 || blkAll != 2 {
		t.Fatalf("expected lifetime summary total=4 blocked=2, got total=%d blocked=%d", totAll, blkAll)
	}
}

// Tests that deduplicated A/AAAA DNS siblings share the same log entry ID and reconcile
// success, duration, cancellation, and transient sibling failures without false errors,
// while distinct DNS chains stay isolated and blocked A/AAAA entries still collapse.
func TestQueryLogger_CompleteDNSByLogID_DualStackReconcile(t *testing.T) {
	l := NewQueryLogger(16)
	l.SetDedupWindow(500 * time.Millisecond)

	// Case 1: AAAA creates entry, A deduplicates into it, A succeeds (74ms), AAAA is canceled (200ms).
	id1, created1 := l.RecordWithChainDedupID("ts-derper.example.com", SourceDNS, VerdictAllowed, "", "bootstrap-dns -> direct")
	id2, created2 := l.RecordWithChainDedupID("ts-derper.example.com", SourceDNS, VerdictAllowed, "", "bootstrap-dns -> direct")
	if !created1 || created2 || id1 != id2 {
		t.Fatalf("expected second query to dedup into id=%d, got id1=%d(%v) id2=%d(%v)", id1, id1, created1, id2, created2)
	}
	if recFail, cleared := l.CompleteDNSByLogID(id2, 74*time.Millisecond, "", false); recFail || cleared {
		t.Fatalf("expected initial success to return (false, false), got (%v, %v)", recFail, cleared)
	}
	if recFail, cleared := l.CompleteDNSByLogID(id1, 200*time.Millisecond, "", true); recFail || cleared {
		t.Fatalf("expected canceled sibling to return (false, false), got (%v, %v)", recFail, cleared)
	}
	entries := l.GetEntries(10)
	if len(entries) != 1 || entries[0].Duration != 74*time.Millisecond || entries[0].Error != "" {
		t.Fatalf("expected preserved 74ms success without error, got %+v", entries)
	}

	// Case 2: First sibling fails (50ms), second sibling succeeds (80ms) -> clears transient error and signals clearedFailure.
	id3, _ := l.RecordWithChainDedupID("flaky-aaaa.example.com", SourceDNS, VerdictAllowed, "", "bootstrap-dns -> direct")
	id4, _ := l.RecordWithChainDedupID("flaky-aaaa.example.com", SourceDNS, VerdictAllowed, "", "bootstrap-dns -> direct")
	if recFail, cleared := l.CompleteDNSByLogID(id3, 50*time.Millisecond, "DNS查询失败", false); !recFail || cleared {
		t.Fatalf("expected initial failure to return (true, false), got (%v, %v)", recFail, cleared)
	}
	if recFail, cleared := l.CompleteDNSByLogID(id4, 80*time.Millisecond, "", false); recFail || !cleared {
		t.Fatalf("expected sibling success to return (false, true), got (%v, %v)", recFail, cleared)
	}
	entries = l.GetEntries(10)
	if entries[0].Domain != "flaky-aaaa.example.com" || entries[0].Error != "" || entries[0].Duration != 80*time.Millisecond {
		t.Fatalf("expected sibling success to clear error and record 80ms, got %+v", entries[0])
	}

	// Case 3: Distinct DNS chains for the same domain within dedupWindow must not merge or swallow failures.
	idBoot, createdBoot := l.RecordWithChainDedupID("shared.example.com", SourceDNS, VerdictAllowed, "", "bootstrap-dns -> direct")
	l.CompleteDNSByLogID(idBoot, 20*time.Millisecond, "", false)
	idRemote, createdRemote := l.RecordWithChainDedupID("shared.example.com", SourceDNS, VerdictAllowed, "", "remote-doh -> proxy")
	if !createdBoot || !createdRemote || idBoot == idRemote {
		t.Fatalf("expected distinct chains to create separate entries, got boot=%d(%v) remote=%d(%v)", idBoot, createdBoot, idRemote, createdRemote)
	}
	if recFail, _ := l.CompleteDNSByLogID(idRemote, 300*time.Millisecond, "DNS查询失败", false); !recFail {
		t.Fatal("expected failure on separate remote-doh chain to be recorded")
	}

	// Case 4: Blocked A (-> 0.0.0.0) and AAAA (-> ::) queries must still deduplicate into one entry.
	idBlk4, createdBlk4 := l.RecordWithChainDedupID("ads.example.com", SourceDNS, VerdictBlocked, "ads", "ads -> 0.0.0.0")
	idBlk6, createdBlk6 := l.RecordWithChainDedupID("ads.example.com", SourceDNS, VerdictBlocked, "ads", "ads -> ::")
	if !createdBlk4 || createdBlk6 || idBlk4 != idBlk6 {
		t.Fatalf("expected blocked A/AAAA to deduplicate despite synthetic IP difference, got %d(%v) vs %d(%v)", idBlk4, createdBlk4, idBlk6, createdBlk6)
	}
}


