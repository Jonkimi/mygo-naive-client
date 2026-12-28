package blocker

import (
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const maxTrackedDomains = 5000

// DefaultDedupWindow is the default time window for suppressing duplicate query logs.
const DefaultDedupWindow = 800 * time.Millisecond

type recentKey struct {
	domain  string
	source  QuerySource
	verdict Verdict
	chain   string
}

type recentQuery struct {
	ts time.Time
	id int64
}

func pruneCounts(m map[string]int64, max int) {
	if len(m) <= max {
		return
	}
	items := sortTopItems(m, max/2)
	for k := range m {
		delete(m, k)
	}
	for _, it := range items {
		m[it.Domain] = it.Count
	}
}

// TopDomainItem represents domain frequency ranking entry.
type TopDomainItem struct {
	Domain string `json:"domain"`
	Count  int64  `json:"count"`
}

// QueryLogger maintains zero-disk-wear in-memory query ring buffer,
// 24-hour sliding hourly metrics, and top blocked/allowed counters.
type QueryLogger struct {
	mu            sync.RWMutex
	capacity      int
	entries       []QueryLogEntry
	start         int
	count         int
	nextID        int64
	hourlyMap     map[int64]*HourlyBucket // hour unix -> bucket
	blockedCounts map[string]int64
	allowedCounts map[string]int64
	totalQueries  int64
	totalBlocked  int64

	dedupWindow   time.Duration
	recentQueries map[recentKey]recentQuery

	dirtyTop        bool
	topBlockedCache []TopDomainItem
	topAllowedCache []TopDomainItem

	onUpdate   atomic.Pointer[func()]
	lastNotify atomic.Int64 // unix nano of the last onUpdate call

	sourceMap sync.Map // source string (e.g. "127.0.0.1:port") -> int64 (log entry ID)
}

// NewQueryLogger creates an in-memory query logger with the given ring buffer capacity.
func NewQueryLogger(capacity int) *QueryLogger {
	if capacity <= 0 {
		capacity = 2000
	}
	return &QueryLogger{
		capacity:      capacity,
		entries:       make([]QueryLogEntry, capacity),
		hourlyMap:     make(map[int64]*HourlyBucket),
		blockedCounts: make(map[string]int64),
		allowedCounts: make(map[string]int64),
		dedupWindow:   DefaultDedupWindow,
		recentQueries: make(map[recentKey]recentQuery),
	}
}

// SetDedupWindow updates the deduplication time window.
// Setting it to 0 disables query deduplication.
func (l *QueryLogger) SetDedupWindow(d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.dedupWindow = d
	if d <= 0 {
		l.recentQueries = make(map[recentKey]recentQuery)
	}
}

// Record records a query event at current timestamp.
func (l *QueryLogger) Record(domain string, source QuerySource, verdict Verdict, rule string) {
	l.RecordAtWithChain(domain, source, verdict, rule, "", time.Now())
}

// RecordWithChain records a query event with routing chain information at current timestamp.
// It returns the assigned entry ID, or 0 if suppressed by deduplication.
func (l *QueryLogger) RecordWithChain(domain string, source QuerySource, verdict Verdict, rule string, chain string) int64 {
	return l.RecordAtWithChainAndDuration(domain, source, verdict, rule, chain, 0, time.Now())
}

// RecordWithChainDedupID records a query event with routing chain information at current timestamp.
// When deduplicated into a recent DNS entry, it returns that entry's ID with created=false so sibling
// A/AAAA completions can reconcile duration and success/failure against the same log row.
func (l *QueryLogger) RecordWithChainDedupID(domain string, source QuerySource, verdict Verdict, rule string, chain string) (int64, bool) {
	id, created := l.recordAtWithChainAndDurationLocked(domain, source, verdict, rule, chain, 0, time.Now())
	if created {
		l.notifyUpdated()
	}
	return id, created
}

// RecordWithChainAndDuration records a query event with routing chain and duration at current timestamp.
func (l *QueryLogger) RecordWithChainAndDuration(domain string, source QuerySource, verdict Verdict, rule string, chain string, d time.Duration) int64 {
	return l.RecordAtWithChainAndDuration(domain, source, verdict, rule, chain, d, time.Now())
}

// RecordAt records a query event at a specific timestamp.
func (l *QueryLogger) RecordAt(domain string, source QuerySource, verdict Verdict, rule string, ts time.Time) {
	l.RecordAtWithChainAndDuration(domain, source, verdict, rule, "", 0, ts)
}

// RecordAtWithChain records a query event with routing chain information at a specific timestamp.
// It returns the assigned entry ID, or 0 if suppressed by deduplication.
func (l *QueryLogger) RecordAtWithChain(domain string, source QuerySource, verdict Verdict, rule string, chain string, ts time.Time) int64 {
	return l.RecordAtWithChainAndDuration(domain, source, verdict, rule, chain, 0, ts)
}

// RecordAtWithChainAndDuration records a query event with routing chain and duration at a specific timestamp.
// It returns the assigned entry ID, or 0 if suppressed by deduplication.
func (l *QueryLogger) RecordAtWithChainAndDuration(domain string, source QuerySource, verdict Verdict, rule string, chain string, d time.Duration, ts time.Time) int64 {
	id, created := l.recordAtWithChainAndDurationLocked(domain, source, verdict, rule, chain, d, ts)
	if created {
		l.notifyUpdated()
		return id
	}
	return 0
}

func (l *QueryLogger) recordAtWithChainAndDurationLocked(domain string, source QuerySource, verdict Verdict, rule string, chain string, d time.Duration, ts time.Time) (int64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if chain == "" && rule != "" {
		chain = rule
	}

	var dedupKey recentKey
	useDedup := l.dedupWindow > 0 && source == SourceDNS
	// Only deduplicate DNS queries (A and AAAA dual queries).
	// Gateway TCP connections represent real OS sockets and are recorded faithfully.
	// Scope non-blocked DNS dedup by chain so lookups on different transports (e.g.
	// bootstrap-dns vs remote-doh) never merge and swallow each other's failures;
	// blocked A/AAAA entries use different synthetic targets (0.0.0.0 vs ::), so
	// omit chain when verdict is blocked to preserve dual-query collapsing.
	if useDedup {
		dedupChain := chain
		if verdict == VerdictBlocked {
			dedupChain = ""
		}
		dedupKey = recentKey{domain: domain, source: source, verdict: verdict, chain: dedupChain}
		if last, exists := l.recentQueries[dedupKey]; exists {
			diff := ts.Sub(last.ts)
			if diff >= 0 && diff < l.dedupWindow {
				return last.id, false
			}
		}
		if len(l.recentQueries) > 256 {
			cutoff := ts.Add(-2 * l.dedupWindow)
			for rk, rq := range l.recentQueries {
				if rq.ts.Before(cutoff) {
					delete(l.recentQueries, rk)
				}
			}
		}
	}

	l.nextID++
	if useDedup {
		l.recentQueries[dedupKey] = recentQuery{ts: ts, id: l.nextID}
	}
	entry := QueryLogEntry{
		ID:        l.nextID,
		Timestamp: ts,
		Domain:    domain,
		Source:    source,
		Verdict:   verdict,
		Rule:      rule,
		Chain:     chain,
		Duration:  d,
	}

	// Ring buffer insert
	idx := (l.start + l.count) % l.capacity
	l.entries[idx] = entry
	if l.count < l.capacity {
		l.count++
	} else {
		l.start = (l.start + 1) % l.capacity
	}

	// 24-hour sliding hourly aggregation
	hourKey := ts.Truncate(time.Hour).Unix()
	bucket, ok := l.hourlyMap[hourKey]
	if !ok {
		bucket = &HourlyBucket{
			Hour: ts.Truncate(time.Hour),
		}
		l.hourlyMap[hourKey] = bucket
	}
	l.totalQueries++
	bucket.Total++
	l.dirtyTop = true
	if verdict == VerdictBlocked {
		l.totalBlocked++
		bucket.Blocked++
		l.blockedCounts[domain]++
		if len(l.blockedCounts) > maxTrackedDomains {
			pruneCounts(l.blockedCounts, maxTrackedDomains)
		}
	} else {
		l.allowedCounts[domain]++
		if len(l.allowedCounts) > maxTrackedDomains {
			pruneCounts(l.allowedCounts, maxTrackedDomains)
		}
	}

	// Clean up hourly buckets older than 48 hours
	if len(l.hourlyMap) > 48 {
		cutoff := ts.Add(-48 * time.Hour).Unix()
		for k := range l.hourlyMap {
			if k < cutoff {
				delete(l.hourlyMap, k)
			}
		}
	}
	return l.nextID, true
}

// GetEntries returns recent query log entries, sorted newest first.
// If limit <= 0 or limit > count, returns all recorded entries.
func (l *QueryLogger) GetEntries(limit int) []QueryLogEntry {
	l.mu.RLock()
	defer l.mu.RUnlock()

	n := l.count
	if limit > 0 && limit < n {
		n = limit
	}

	res := make([]QueryLogEntry, n)
	for i := 0; i < n; i++ {
		// Newest entry is at (start + count - 1 - i) % capacity
		idx := (l.start + l.count - 1 - i) % l.capacity
		res[i] = l.entries[idx]
	}
	return res
}

// Get24HourlyBuckets returns an array of 24 hourly buckets ending at now.
func (l *QueryLogger) Get24HourlyBuckets(now time.Time) [24]HourlyBucket {
	l.mu.RLock()
	defer l.mu.RUnlock()

	var result [24]HourlyBucket
	currentHour := now.Truncate(time.Hour)

	// Result from currentHour-23h to currentHour
	for i := 0; i < 24; i++ {
		h := currentHour.Add(time.Duration(i-23) * time.Hour)
		key := h.Unix()
		if b, ok := l.hourlyMap[key]; ok {
			result[i] = *b
		} else {
			result[i] = HourlyBucket{
				Hour:    h,
				Total:   0,
				Blocked: 0,
			}
		}
	}
	return result
}

// GetTopBlocked returns top N blocked domains sorted descending.
func (l *QueryLogger) GetTopBlocked(limit int) []TopDomainItem {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.dirtyTop || l.topBlockedCache == nil {
		l.topBlockedCache = sortTopItems(l.blockedCounts, 0)
		l.topAllowedCache = sortTopItems(l.allowedCounts, 0)
		l.dirtyTop = false
	}
	return sliceTopItems(l.topBlockedCache, limit)
}

// GetTopAllowed returns top N allowed domains sorted descending.
func (l *QueryLogger) GetTopAllowed(limit int) []TopDomainItem {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.dirtyTop || l.topAllowedCache == nil {
		l.topBlockedCache = sortTopItems(l.blockedCounts, 0)
		l.topAllowedCache = sortTopItems(l.allowedCounts, 0)
		l.dirtyTop = false
	}
	return sliceTopItems(l.topAllowedCache, limit)
}

func sliceTopItems(src []TopDomainItem, limit int) []TopDomainItem {
	n := len(src)
	if limit > 0 && limit < n {
		n = limit
	}
	res := make([]TopDomainItem, n)
	copy(res, src[:n])
	return res
}

func matchesQueryFilter(e QueryLogEntry, q string) bool {
	if q == "" {
		return true
	}
	return strings.Contains(strings.ToLower(e.Domain), q) ||
		strings.Contains(strings.ToLower(e.Process), q) ||
		strings.Contains(strings.ToLower(e.ProcessPath), q)
}

// GetFilteredEntries scans newest-first and returns up to limit matching entries along with total recorded count.
func (l *QueryLogger) GetFilteredEntries(verdictFilter string, domainQuery string, limit int) (entries []QueryLogEntry, totalRecorded int) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	totalRecorded = l.count
	if limit <= 0 {
		limit = 50
	}

	q := strings.ToLower(strings.TrimSpace(domainQuery))
	res := make([]QueryLogEntry, 0, min(limit, l.count))

	for i := 0; i < l.count; i++ {
		idx := (l.start + l.count - 1 - i) % l.capacity
		e := l.entries[idx]

		if verdictFilter == "blocked" && e.Verdict != VerdictBlocked {
			continue
		}
		if verdictFilter == "allowed" && e.Verdict != VerdictAllowed && e.Verdict != VerdictWhitelisted {
			continue
		}
		if !matchesQueryFilter(e, q) {
			continue
		}

		res = append(res, e)
		if len(res) >= limit {
			break
		}
	}
	return res, totalRecorded
}

// FoldedEntry is a display row: the newest entry of a run of identical consecutive
// blocked entries, with the run length and the timestamp of the oldest one.
type FoldedEntry struct {
	QueryLogEntry
	Count int
	First time.Time
}

func sameBlockedRun(a, b QueryLogEntry) bool {
	return a.Verdict == VerdictBlocked && b.Verdict == VerdictBlocked &&
		a.Domain == b.Domain && a.Source == b.Source && a.Process == b.Process &&
		a.Rule == b.Rule && a.Chain == b.Chain && a.Error == b.Error
}

// FoldConsecutive collapses adjacent identical blocked entries (input is newest-first).
// Allowed/whitelisted entries are never folded.
func FoldConsecutive(entries []QueryLogEntry) []FoldedEntry {
	out := make([]FoldedEntry, 0, len(entries))
	for _, e := range entries {
		if n := len(out); n > 0 && sameBlockedRun(out[n-1].QueryLogEntry, e) {
			out[n-1].Count++
			out[n-1].First = e.Timestamp
			continue
		}
		out = append(out, FoldedEntry{QueryLogEntry: e, Count: 1, First: e.Timestamp})
	}
	return out
}

// GetFoldedEntries is like GetFilteredEntries but folds runs of identical blocked
// entries and returns up to limit folded rows (not raw entries).
func (l *QueryLogger) GetFoldedEntries(verdictFilter string, domainQuery string, limit int) (rows []FoldedEntry, totalRecorded int) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	totalRecorded = l.count
	if limit <= 0 {
		limit = 50
	}
	q := strings.ToLower(strings.TrimSpace(domainQuery))
	rows = make([]FoldedEntry, 0, min(limit, l.count))

	for i := 0; i < l.count; i++ {
		e := l.entries[(l.start+l.count-1-i)%l.capacity]
		if verdictFilter == "blocked" && e.Verdict != VerdictBlocked {
			continue
		}
		if verdictFilter == "allowed" && e.Verdict != VerdictAllowed && e.Verdict != VerdictWhitelisted {
			continue
		}
		if !matchesQueryFilter(e, q) {
			continue
		}
		if n := len(rows); n > 0 && sameBlockedRun(rows[n-1].QueryLogEntry, e) {
			rows[n-1].Count++
			rows[n-1].First = e.Timestamp
			continue
		}
		if len(rows) >= limit {
			break
		}
		rows = append(rows, FoldedEntry{QueryLogEntry: e, Count: 1, First: e.Timestamp})
	}
	return rows, totalRecorded
}

// GetStatsSummary returns total queries and total blocked queries in O(1) time.
func (l *QueryLogger) GetStatsSummary() (total int64, blocked int64) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.totalQueries, l.totalBlocked
}

// Get24hStatsSummary returns total and blocked query counts across the trailing 24-hour sliding window.
func (l *QueryLogger) Get24hStatsSummary(now time.Time) (total int64, blocked int64) {
	if l == nil {
		return 0, 0
	}
	buckets := l.Get24HourlyBuckets(now)
	for _, b := range buckets {
		total += b.Total
		blocked += b.Blocked
	}
	return total, blocked
}

type sourceBinding struct {
	logID int64
	ts    time.Time
}

func extractLogID(v any) int64 {
	switch val := v.(type) {
	case sourceBinding:
		return val.logID
	case int64:
		return val
	default:
		return 0
	}
}

// BindSourceConn associates an inbound client source address (IP:Port) with a log entry ID.
func (l *QueryLogger) BindSourceConn(source string, logID int64) {
	if l == nil || source == "" || logID <= 0 {
		return
	}
	l.sourceMap.Store(source, sourceBinding{logID: logID, ts: time.Now()})

	// Opportunistic passive TTL cleanup of abandoned bindings (e.g. connections dropped before dial)
	if logID%64 == 0 {
		cutoff := time.Now().Add(-30 * time.Second)
		l.sourceMap.Range(func(key, value any) bool {
			if b, ok := value.(sourceBinding); ok && b.ts.Before(cutoff) {
				l.sourceMap.Delete(key)
			}
			return true
		})
	}
}

// UnbindSourceConn removes the association for an inbound client source address.
func (l *QueryLogger) UnbindSourceConn(source string) {
	if l == nil || source == "" {
		return
	}
	l.sourceMap.Delete(source)
}

// AnnotateBySource looks up the logID bound to source and annotates the entry with errReason in O(1) time.
func (l *QueryLogger) AnnotateBySource(source string, errReason string) bool {
	return l.AnnotateFailureBySource(source, errReason, 0)
}

// AnnotateDurationBySource sets the measured duration for the connection mapped to source and unbinds it.
func (l *QueryLogger) AnnotateDurationBySource(source string, d time.Duration) bool {
	if l == nil || source == "" {
		return false
	}
	v, ok := l.sourceMap.LoadAndDelete(source)
	if !ok {
		return false
	}
	logID := extractLogID(v)
	if logID <= 0 {
		return false
	}
	return l.SetDurationByLogID(logID, d)
}

// AnnotateFailureBySource sets both error reason and duration for the connection mapped to source and unbinds it.
func (l *QueryLogger) AnnotateFailureBySource(source string, errReason string, d time.Duration) bool {
	if l == nil || source == "" || errReason == "" {
		return false
	}
	v, ok := l.sourceMap.LoadAndDelete(source)
	if !ok {
		return false
	}
	logID := extractLogID(v)
	if logID <= 0 {
		return false
	}
	if d > 0 {
		l.SetDurationByLogID(logID, d)
	}
	return l.AnnotateByLogID(logID, errReason)
}

// SetOnUpdate registers a callback fired (throttled) after an existing entry is
// annotated with a duration or error, so views can redraw. It may run on any goroutine.
func (l *QueryLogger) SetOnUpdate(fn func()) {
	if l == nil {
		return
	}
	if fn == nil {
		l.onUpdate.Store(nil)
		return
	}
	l.onUpdate.Store(&fn)
}

const updateNotifyInterval = 200 * time.Millisecond

func (l *QueryLogger) notifyUpdated() {
	fn := l.onUpdate.Load()
	if fn == nil {
		return
	}
	now := time.Now().UnixNano()
	last := l.lastNotify.Load()
	if now-last < int64(updateNotifyInterval) || !l.lastNotify.CompareAndSwap(last, now) {
		return
	}
	(*fn)()
}

func (l *QueryLogger) findEntryByIDLocked(id int64) *QueryLogEntry {
	offset := int(l.nextID - id)
	if offset >= 0 && offset < l.count {
		idx := (l.start + l.count - 1 - offset + l.capacity) % l.capacity
		entry := &l.entries[idx]
		if entry.ID == id {
			return entry
		}
	}
	for i := 0; i < l.count; i++ {
		idx := (l.start + i) % l.capacity
		if l.entries[idx].ID == id {
			return &l.entries[idx]
		}
	}
	return nil
}

// SetNetworkByLogID records the transport ("tcp"/"udp") of the entry with the given ID.
func (l *QueryLogger) SetNetworkByLogID(id int64, network string) bool {
	ok := l.setNetworkByLogIDLocked(id, network)
	if ok {
		l.notifyUpdated()
	}
	return ok
}

func (l *QueryLogger) setNetworkByLogIDLocked(id int64, network string) bool {
	if l == nil || id <= 0 || network == "" {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if entry := l.findEntryByIDLocked(id); entry != nil {
		entry.Network = network
		return true
	}
	return false
}

// SetProcessByLogID records the normalized process name and executable path of the entry with the given ID.
func (l *QueryLogger) SetProcessByLogID(id int64, process, processPath string) bool {
	ok := l.setProcessByLogIDLocked(id, process, processPath)
	if ok {
		l.notifyUpdated()
	}
	return ok
}

func (l *QueryLogger) setProcessByLogIDLocked(id int64, process, processPath string) bool {
	if l == nil || id <= 0 || (process == "" && processPath == "") {
		return false
	}
	if process == "" && processPath != "" {
		process = ExtractAppName(processPath)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if entry := l.findEntryByIDLocked(id); entry != nil {
		entry.Process = process
		entry.ProcessPath = processPath
		return true
	}
	return false
}

// SetDurationByLogID finds the entry by ID and records its duration.
func (l *QueryLogger) SetDurationByLogID(id int64, d time.Duration) bool {
	ok := l.setDurationByLogIDLocked(id, d)
	if ok {
		l.notifyUpdated()
	}
	return ok
}

func (l *QueryLogger) setDurationByLogIDLocked(id int64, d time.Duration) bool {
	if l == nil || id <= 0 || d <= 0 {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if entry := l.findEntryByIDLocked(id); entry != nil {
		entry.Duration = d
		return true
	}
	return false
}

// AnnotateByLogID finds the entry by ID and records the failure error reason.
func (l *QueryLogger) AnnotateByLogID(id int64, errReason string) bool {
	ok := l.annotateByLogIDLocked(id, errReason)
	if ok {
		l.notifyUpdated()
	}
	return ok
}

func (l *QueryLogger) annotateByLogIDLocked(id int64, errReason string) bool {
	if l == nil || id <= 0 || errReason == "" {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if entry := l.findEntryByIDLocked(id); entry != nil {
		if entry.Error == "" {
			entry.Error = errReason
		}
		return true
	}
	return false
}

// CompleteDNSByLogID reconciles the outcome of a DNS exchange (including deduplicated A/AAAA siblings)
// against its shared log entry. recordedFailure is true when a genuine failure was recorded on the entry;
// clearedFailure is true when a sibling success cleared an earlier transient error on the same entry.
func (l *QueryLogger) CompleteDNSByLogID(id int64, d time.Duration, errReason string, canceled bool) (recordedFailure bool, clearedFailure bool) {
	changed, recordedFailure, clearedFailure := l.completeDNSByLogIDLocked(id, d, errReason, canceled)
	if changed {
		l.notifyUpdated()
	}
	return recordedFailure, clearedFailure
}

func (l *QueryLogger) completeDNSByLogIDLocked(id int64, d time.Duration, errReason string, canceled bool) (changed bool, recordedFailure bool, clearedFailure bool) {
	if l == nil || id <= 0 {
		return false, errReason != "" && !canceled, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	entry := l.findEntryByIDLocked(id)
	if entry == nil {
		return false, errReason != "" && !canceled, false
	}
	if canceled {
		if !entry.dnsResolved && entry.Duration == 0 && d > 0 {
			entry.Duration = d
			return true, false, false
		}
		return false, false, false
	}
	if errReason == "" {
		if !entry.dnsResolved {
			cleared := entry.Error != ""
			entry.dnsResolved = true
			if d > 0 {
				entry.Duration = d
			}
			entry.Error = ""
			return true, false, cleared
		}
		if d > 0 && (entry.Duration == 0 || d < entry.Duration) {
			entry.Duration = d
			return true, false, false
		}
		return false, false, false
	}
	if entry.dnsResolved {
		return false, false, false
	}
	if d > 0 {
		entry.Duration = d
		changed = true
	}
	if entry.Error == "" {
		entry.Error = errReason
		changed = true
	}
	return changed, true, false
}

func sortTopItems(counts map[string]int64, limit int) []TopDomainItem {
	items := make([]TopDomainItem, 0, len(counts))
	for domain, count := range counts {
		items = append(items, TopDomainItem{Domain: domain, Count: count})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Count == items[j].Count {
			return items[i].Domain < items[j].Domain
		}
		return items[i].Count > items[j].Count
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items
}
