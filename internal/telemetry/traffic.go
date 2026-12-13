package telemetry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// TrafficSpeedWindowSeconds is the number of 1-second samples retained in the live speed ring buffer.
	TrafficSpeedWindowSeconds = 60

	// TrafficRetentionDays is the maximum number of calendar days retained in historical traffic stats.
	TrafficRetentionDays = 30

	// TrafficMaxDomainsPerDay bounds per-day persisted domain cardinality to prevent random CDN subdomains from bloating storage.
	TrafficMaxDomainsPerDay = 200

	trafficSoftMaxDomainsPerDay = TrafficMaxDomainsPerDay * 2

	// AppNameSystem is the fallback bucket for local sockets whose owning process could not be resolved.
	AppNameSystem = "System"

	// AppNameLAN is the fallback bucket for remote LAN / Tailnet clients connecting through the gateway.
	AppNameLAN = "LAN"

	// LaneIDFinal identifies connections routed through the fallback final outbound.
	LaneIDFinal = "final"

	// LaneIDTailnet identifies connections routed through built-in Tailnet rules.
	LaneIDTailnet = "builtin-tailnet"

	// LaneIDLANDirect identifies connections routed through built-in loopback/RFC1918 LAN direct rules.
	LaneIDLANDirect = "preset-lan-direct"

	// LaneIDBlockAds identifies blocked connections/domains.
	LaneIDBlockAds = "preset-block-ads"
)

// SpeedSample represents one time-series sample of global download and upload throughput in bytes/sec.
type SpeedSample struct {
	Timestamp   time.Time `json:"timestamp"`
	DownloadBps float64   `json:"downloadBps"`
	UploadBps   float64   `json:"uploadBps"`
}

// SpeedSnapshot summarizes current live throughput, active connections, and the 60s sliding waveform.
type SpeedSnapshot struct {
	CurrentDownloadBps float64
	CurrentUploadBps   float64
	PeakDownloadBps    float64
	PeakUploadBps      float64
	ActiveConns        int64
	Samples            []SpeedSample
}

// LaneTrafficStats holds live throughput, today's volume, and active connections for a single routing lane.
type LaneTrafficStats struct {
	LaneID        string
	DownloadBps   float64
	UploadBps     float64
	TodayDownload uint64
	TodayUpload   uint64
	ActiveConns   int64
}

// AppTrafficItem holds aggregated historical traffic for a single application over a requested time window.
type AppTrafficItem struct {
	AppName       string
	Download      uint64
	Upload        uint64
	PrimaryLaneID string
	ByLane        map[string]uint64
	ActiveConns   int64
}

// AppTrafficSummary holds totals and ranked per-application traffic for a requested time window.
type AppTrafficSummary struct {
	RangeDays     int
	TotalDownload uint64
	TotalUpload   uint64
	Apps          []AppTrafficItem
}

// DomainTrafficItem holds aggregated historical traffic for a single target host/domain over a requested time window.
type DomainTrafficItem struct {
	Domain        string
	Download      uint64
	Upload        uint64
	PrimaryLaneID string
	ByLane        map[string]uint64
}

// DomainTrafficSummary holds totals and ranked per-domain traffic for a requested time window.
type DomainTrafficSummary struct {
	RangeDays     int
	TotalDownload uint64
	TotalUpload   uint64
	Domains       []DomainTrafficItem
}

type byteTotals struct {
	Download uint64 `json:"dl"`
	Upload   uint64 `json:"ul"`
}

type appDayRecord struct {
	Download uint64            `json:"dl"`
	Upload   uint64            `json:"ul"`
	ByLane   map[string]uint64 `json:"byLane,omitempty"`
}

type dayBucket struct {
	Download uint64                   `json:"dl"`
	Upload   uint64                   `json:"ul"`
	Lanes    map[string]*byteTotals   `json:"lanes,omitempty"`
	Apps     map[string]*appDayRecord `json:"apps,omitempty"`
	Domains  map[string]*appDayRecord `json:"domains,omitempty"`
}

type persistedTrafficFile struct {
	Version   int                   `json:"version"`
	Days      map[string]*dayBucket `json:"days"`
	LaneNames map[string]string     `json:"laneNames,omitempty"`
}

type laneRateState struct {
	cumDL   uint64
	cumUL   uint64
	lastDL  uint64
	lastUL  uint64
	dlBps   float64
	ulBps   float64
	active  int64
}

// TrafficStats tracks live throughput (60s ring buffer), active connections,
// per-routing-lane traffic, and 30-day persisted per-app historical traffic.
type TrafficStats struct {
	// Hot-path cumulative byte counters updated atomically.
	cumDL      atomic.Uint64
	cumUL      atomic.Uint64
	nextConnID atomic.Uint64

	mu             sync.RWMutex
	activeTotal    int64
	activeByApp    map[string]int64
	activeConns    map[uint64]*activeConnState
	lanes          map[string]*laneRateState
	laneNames      map[string]string
	days           map[string]*dayBucket
	dirty          bool

	// 60-second sliding ring buffer.
	ring          [TrafficSpeedWindowSeconds]SpeedSample
	ringCursor    int
	ringCount     int
	lastSampleAt  time.Time
	lastSampleDL  uint64
	lastSampleUL  uint64
	curDLBps      float64
	curULBps      float64

	nowFn func() time.Time
}

// NewTrafficStats creates a ready-to-use in-memory traffic telemetry collector.
func NewTrafficStats() *TrafficStats {
	return &TrafficStats{
		activeByApp: make(map[string]int64),
		activeConns: make(map[uint64]*activeConnState),
		lanes:       make(map[string]*laneRateState),
		laneNames:   make(map[string]string),
		days:        make(map[string]*dayBucket),
		nowFn:       time.Now,
	}
}

// SetLaneName caches the human-readable rule name for laneID so historical records remain readable
// even if the routing rule is later deleted. Idempotent calls do not mark the store dirty.
func (t *TrafficStats) SetLaneName(laneID, name string) {
	if t == nil {
		return
	}
	id := strings.TrimSpace(laneID)
	n := strings.TrimSpace(name)
	if id == "" || n == "" {
		return
	}
	t.mu.RLock()
	if t.laneNames[id] == n {
		t.mu.RUnlock()
		return
	}
	t.mu.RUnlock()

	t.mu.Lock()
	if t.laneNames == nil {
		t.laneNames = make(map[string]string)
	}
	if t.laneNames[id] != n {
		t.laneNames[id] = n
		t.dirty = true
	}
	t.mu.Unlock()
}

// LaneName returns the last recorded human-readable display name for laneID, or "" if unknown.
func (t *TrafficStats) LaneName(laneID string) string {
	if t == nil {
		return ""
	}
	id := strings.TrimSpace(laneID)
	if id == "" {
		return ""
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.laneNames[id]
}

// SetClock sets the clock source used by TrafficStats. Passing nil restores time.Now.
func (t *TrafficStats) SetClock(now func() time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if now == nil {
		t.nowFn = time.Now
		return
	}
	t.nowFn = now
}

func (t *TrafficStats) nowLocked() time.Time {
	if t.nowFn != nil {
		return t.nowFn()
	}
	return time.Now()
}

func normalizeAppName(name string) string {
	n := strings.TrimSpace(name)
	if n == "" {
		return AppNameSystem
	}
	return n
}

func normalizeLaneID(laneID string) string {
	id := strings.TrimSpace(laneID)
	if id == "" {
		return LaneIDFinal
	}
	return id
}

func normalizeTargetHost(target string) string {
	return strings.Trim(strings.ToLower(strings.TrimSpace(target)), ".")
}

func dayKey(ts time.Time) string {
	return ts.In(time.Local).Format("2006-01-02")
}

func (t *TrafficStats) getOrCreateLaneLocked(laneID string) *laneRateState {
	ls, ok := t.lanes[laneID]
	if !ok {
		ls = &laneRateState{}
		t.lanes[laneID] = ls
	}
	return ls
}

func (t *TrafficStats) getOrCreateDayLocked(key string) *dayBucket {
	b, ok := t.days[key]
	if !ok {
		b = &dayBucket{
			Lanes:   make(map[string]*byteTotals),
			Apps:    make(map[string]*appDayRecord),
			Domains: make(map[string]*appDayRecord),
		}
		t.days[key] = b
	}
	if b.Lanes == nil {
		b.Lanes = make(map[string]*byteTotals)
	}
	if b.Apps == nil {
		b.Apps = make(map[string]*appDayRecord)
	}
	if b.Domains == nil {
		b.Domains = make(map[string]*appDayRecord)
	}
	return b
}

// OpenConn increments active connection counters for appName and laneID.
func (t *TrafficStats) OpenConn(appName, laneID string) {
	if t == nil {
		return
	}
	app := normalizeAppName(appName)
	lane := normalizeLaneID(laneID)

	t.mu.Lock()
	t.activeTotal++
	t.activeByApp[app]++
	t.getOrCreateLaneLocked(lane).active++
	t.mu.Unlock()
}

// CloseConn decrements active connection counters for appName and laneID, clamping at zero.
func (t *TrafficStats) CloseConn(appName, laneID string) {
	if t == nil {
		return
	}
	app := normalizeAppName(appName)
	lane := normalizeLaneID(laneID)

	t.mu.Lock()
	ls, hasLane := t.lanes[lane]
	appCnt := t.activeByApp[app]
	if (!hasLane || ls.active <= 0) && appCnt <= 0 {
		t.mu.Unlock()
		return
	}
	if hasLane && ls.active > 0 {
		ls.active--
	}
	if appCnt > 1 {
		t.activeByApp[app] = appCnt - 1
	} else if appCnt == 1 {
		delete(t.activeByApp, app)
	}
	if t.activeTotal > 0 {
		t.activeTotal--
	}
	t.mu.Unlock()
}

// AddBytes records download and upload bytes attributed to appName and laneID.
func (t *TrafficStats) AddBytes(appName, laneID string, download, upload uint64) {
	t.AddBytesWithTarget(appName, laneID, "", download, upload)
}

// AddBytesWithTarget records download and upload bytes attributed to appName, laneID, and an optional target domain/IP.
func (t *TrafficStats) AddBytesWithTarget(appName, laneID, target string, download, upload uint64) {
	if t == nil || (download == 0 && upload == 0) {
		return
	}
	if download > 0 {
		t.cumDL.Add(download)
	}
	if upload > 0 {
		t.cumUL.Add(upload)
	}

	app := normalizeAppName(appName)
	lane := normalizeLaneID(laneID)
	dom := normalizeTargetHost(target)

	t.mu.Lock()
	ls := t.getOrCreateLaneLocked(lane)
	ls.cumDL += download
	ls.cumUL += upload

	now := t.nowLocked()
	b := t.getOrCreateDayLocked(dayKey(now))
	b.Download += download
	b.Upload += upload

	lt, ok := b.Lanes[lane]
	if !ok {
		lt = &byteTotals{}
		b.Lanes[lane] = lt
	}
	lt.Download += download
	lt.Upload += upload

	ar, ok := b.Apps[app]
	if !ok {
		ar = &appDayRecord{ByLane: make(map[string]uint64)}
		b.Apps[app] = ar
	}
	if ar.ByLane == nil {
		ar.ByLane = make(map[string]uint64)
	}
	ar.Download += download
	ar.Upload += upload
	ar.ByLane[lane] += download + upload

	if dom != "" {
		dr, ok := b.Domains[dom]
		if !ok {
			dr = &appDayRecord{ByLane: make(map[string]uint64)}
			b.Domains[dom] = dr
		}
		if dr.ByLane == nil {
			dr.ByLane = make(map[string]uint64)
		}
		dr.Download += download
		dr.Upload += upload
		dr.ByLane[lane] += download + upload
		if len(b.Domains) > trafficSoftMaxDomainsPerDay {
			pruneDayDomainsLocked(b)
		}
	}

	t.dirty = true
	t.mu.Unlock()
}

// Sample computes live download/upload rates over the interval since the previous Sample call,
// appends to the 60s ring buffer, updates per-lane rates, and prunes buckets older than 30 days.
func (t *TrafficStats) Sample(now time.Time) {
	if t == nil {
		return
	}
	curDL := t.cumDL.Load()
	curUL := t.cumUL.Load()

	t.mu.Lock()
	defer t.mu.Unlock()

	if now.IsZero() {
		now = t.nowLocked()
	}

	if t.lastSampleAt.IsZero() {
		t.lastSampleAt = now
		t.lastSampleDL = curDL
		t.lastSampleUL = curUL
		for _, ls := range t.lanes {
			ls.lastDL = ls.cumDL
			ls.lastUL = ls.cumUL
			ls.dlBps = 0
			ls.ulBps = 0
		}
		t.curDLBps = 0
		t.curULBps = 0
		t.sampleActiveConnsLocked(1.0, true)
		t.pushRingLocked(SpeedSample{Timestamp: now})
		t.pruneOldDaysLocked(now)
		return
	}

	elapsed := now.Sub(t.lastSampleAt).Seconds()
	if elapsed <= 0 {
		elapsed = 1.0
	}

	var deltaDL, deltaUL uint64
	if curDL >= t.lastSampleDL {
		deltaDL = curDL - t.lastSampleDL
	}
	if curUL >= t.lastSampleUL {
		deltaUL = curUL - t.lastSampleUL
	}

	dlBps := float64(deltaDL) / elapsed
	ulBps := float64(deltaUL) / elapsed

	t.lastSampleAt = now
	t.lastSampleDL = curDL
	t.lastSampleUL = curUL
	t.curDLBps = dlBps
	t.curULBps = ulBps
	t.pushRingLocked(SpeedSample{
		Timestamp:   now,
		DownloadBps: dlBps,
		UploadBps:   ulBps,
	})

	for _, ls := range t.lanes {
		var ldl, lul uint64
		if ls.cumDL >= ls.lastDL {
			ldl = ls.cumDL - ls.lastDL
		}
		if ls.cumUL >= ls.lastUL {
			lul = ls.cumUL - ls.lastUL
		}
		ls.lastDL = ls.cumDL
		ls.lastUL = ls.cumUL
		ls.dlBps = float64(ldl) / elapsed
		ls.ulBps = float64(lul) / elapsed
	}
	t.sampleActiveConnsLocked(elapsed, false)

	t.pruneOldDaysLocked(now)
}

func (t *TrafficStats) pushRingLocked(sample SpeedSample) {
	t.ring[t.ringCursor] = sample
	t.ringCursor = (t.ringCursor + 1) % TrafficSpeedWindowSeconds
	if t.ringCount < TrafficSpeedWindowSeconds {
		t.ringCount++
	}
}

func pruneDayDomainsLocked(b *dayBucket) bool {
	if b == nil || len(b.Domains) <= TrafficMaxDomainsPerDay {
		return false
	}
	type rankedDomain struct {
		domain string
		total  uint64
	}
	ranked := make([]rankedDomain, 0, len(b.Domains))
	for dom, rec := range b.Domains {
		var tot uint64
		if rec != nil {
			tot = rec.Download + rec.Upload
		}
		ranked = append(ranked, rankedDomain{domain: dom, total: tot})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].total != ranked[j].total {
			return ranked[i].total > ranked[j].total
		}
		return ranked[i].domain < ranked[j].domain
	})
	for i := TrafficMaxDomainsPerDay; i < len(ranked); i++ {
		delete(b.Domains, ranked[i].domain)
	}
	return true
}

func (t *TrafficStats) pruneOldDaysLocked(now time.Time) {
	cutoff := now.In(time.Local).AddDate(0, 0, -(TrafficRetentionDays - 1)).Format("2006-01-02")
	var evicted bool
	for k := range t.days {
		if k < cutoff {
			delete(t.days, k)
			t.dirty = true
			evicted = true
		}
	}
	for _, b := range t.days {
		if pruneDayDomainsLocked(b) {
			t.dirty = true
		}
	}
	if evicted && len(t.laneNames) > 0 {
		referenced := make(map[string]bool, len(t.lanes)+8)
		for id := range t.lanes {
			referenced[id] = true
		}
		for _, b := range t.days {
			if b == nil {
				continue
			}
			for id := range b.Lanes {
				referenced[id] = true
			}
			for _, ar := range b.Apps {
				if ar == nil {
					continue
				}
				for id := range ar.ByLane {
					referenced[id] = true
				}
			}
			for _, dr := range b.Domains {
				if dr == nil {
					continue
				}
				for id := range dr.ByLane {
					referenced[id] = true
				}
			}
		}
		for id := range t.laneNames {
			if !referenced[id] {
				delete(t.laneNames, id)
			}
		}
	}
}

// SpeedSnapshot returns a copy of current throughput, active connections, and the 60s sample series.
func (t *TrafficStats) SpeedSnapshot() SpeedSnapshot {
	if t == nil {
		return SpeedSnapshot{Samples: make([]SpeedSample, TrafficSpeedWindowSeconds)}
	}
	t.mu.RLock()
	defer t.mu.RUnlock()

	samples := make([]SpeedSample, TrafficSpeedWindowSeconds)
	pad := TrafficSpeedWindowSeconds - t.ringCount
	var start int
	if t.ringCount == TrafficSpeedWindowSeconds {
		start = t.ringCursor
	}
	var peakDL, peakUL float64
	for i := 0; i < t.ringCount; i++ {
		s := t.ring[(start+i)%TrafficSpeedWindowSeconds]
		samples[pad+i] = s
		if s.DownloadBps > peakDL {
			peakDL = s.DownloadBps
		}
		if s.UploadBps > peakUL {
			peakUL = s.UploadBps
		}
	}

	return SpeedSnapshot{
		CurrentDownloadBps: t.curDLBps,
		CurrentUploadBps:   t.curULBps,
		PeakDownloadBps:    peakDL,
		PeakUploadBps:      peakUL,
		ActiveConns:        t.activeTotal,
		Samples:            samples,
	}
}

// TodayTotal returns cumulative download and upload bytes recorded for today (local calendar day).
func (t *TrafficStats) TodayTotal() (download, upload uint64) {
	if t == nil {
		return 0, 0
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	b, ok := t.days[dayKey(t.nowLocked())]
	if !ok || b == nil {
		return 0, 0
	}
	return b.Download, b.Upload
}

// LaneSnapshot returns live rates, today's volume, and active connections keyed by lane ID.
func (t *TrafficStats) LaneSnapshot() map[string]LaneTrafficStats {
	if t == nil {
		return nil
	}
	t.mu.RLock()
	defer t.mu.RUnlock()

	today := t.days[dayKey(t.nowLocked())]
	out := make(map[string]LaneTrafficStats, len(t.lanes)+4)

	for id, ls := range t.lanes {
		out[id] = LaneTrafficStats{
			LaneID:      id,
			DownloadBps: ls.dlBps,
			UploadBps:   ls.ulBps,
			ActiveConns: ls.active,
		}
	}
	if today != nil {
		for id, lt := range today.Lanes {
			st := out[id]
			st.LaneID = id
			st.TodayDownload = lt.Download
			st.TodayUpload = lt.Upload
			out[id] = st
		}
	}
	return out
}

// AppHistory aggregates per-app traffic over the last rangeDays calendar days (inclusive of today).
// Common values are 1 (today), 7 (last 7 days), and 30 (last 30 days).
func (t *TrafficStats) AppHistory(rangeDays int) AppTrafficSummary {
	if rangeDays <= 0 {
		rangeDays = 1
	}
	if rangeDays > TrafficRetentionDays {
		rangeDays = TrafficRetentionDays
	}
	if t == nil {
		return AppTrafficSummary{RangeDays: rangeDays}
	}

	t.mu.RLock()
	defer t.mu.RUnlock()

	now := t.nowLocked().In(time.Local)
	cutoff := now.AddDate(0, 0, -(rangeDays - 1)).Format("2006-01-02")
	todayStr := now.Format("2006-01-02")

	type appAccum struct {
		dl     uint64
		ul     uint64
		byLane map[string]uint64
	}
	agg := make(map[string]*appAccum)
	var totalDL, totalUL uint64

	for key, b := range t.days {
		if b == nil || key < cutoff || key > todayStr {
			continue
		}
		totalDL += b.Download
		totalUL += b.Upload
		for appName, rec := range b.Apps {
			if rec == nil || (rec.Download == 0 && rec.Upload == 0) {
				continue
			}
			ac, ok := agg[appName]
			if !ok {
				ac = &appAccum{byLane: make(map[string]uint64)}
				agg[appName] = ac
			}
			ac.dl += rec.Download
			ac.ul += rec.Upload
			for laneID, bytes := range rec.ByLane {
				ac.byLane[laneID] += bytes
			}
		}
	}

	apps := make([]AppTrafficItem, 0, len(agg))
	for appName, ac := range agg {
		var primaryLane string
		var primaryBytes uint64
		for laneID, bytes := range ac.byLane {
			if bytes > primaryBytes || (bytes == primaryBytes && laneID < primaryLane) {
				primaryBytes = bytes
				primaryLane = laneID
			}
		}
		apps = append(apps, AppTrafficItem{
			AppName:       appName,
			Download:      ac.dl,
			Upload:        ac.ul,
			PrimaryLaneID: primaryLane,
			ByLane:        ac.byLane,
			ActiveConns:   t.activeByApp[appName],
		})
	}

	sort.Slice(apps, func(i, j int) bool {
		totI := apps[i].Download + apps[i].Upload
		totJ := apps[j].Download + apps[j].Upload
		if totI != totJ {
			return totI > totJ
		}
		return apps[i].AppName < apps[j].AppName
	})

	return AppTrafficSummary{
		RangeDays:     rangeDays,
		TotalDownload: totalDL,
		TotalUpload:   totalUL,
		Apps:          apps,
	}
}

// DomainHistory aggregates per-domain traffic over the last rangeDays calendar days (inclusive of today).
// Common values are 1 (today), 7 (last 7 days), and 30 (last 30 days).
func (t *TrafficStats) DomainHistory(rangeDays int) DomainTrafficSummary {
	if rangeDays <= 0 {
		rangeDays = 1
	}
	if rangeDays > TrafficRetentionDays {
		rangeDays = TrafficRetentionDays
	}
	if t == nil {
		return DomainTrafficSummary{RangeDays: rangeDays}
	}

	t.mu.RLock()
	defer t.mu.RUnlock()

	now := t.nowLocked().In(time.Local)
	cutoff := now.AddDate(0, 0, -(rangeDays - 1)).Format("2006-01-02")
	todayStr := now.Format("2006-01-02")

	type domAccum struct {
		dl     uint64
		ul     uint64
		byLane map[string]uint64
	}
	agg := make(map[string]*domAccum)
	var totalDL, totalUL uint64

	for key, b := range t.days {
		if b == nil || key < cutoff || key > todayStr {
			continue
		}
		totalDL += b.Download
		totalUL += b.Upload
		for dom, rec := range b.Domains {
			if rec == nil || (rec.Download == 0 && rec.Upload == 0) {
				continue
			}
			ac, ok := agg[dom]
			if !ok {
				ac = &domAccum{byLane: make(map[string]uint64)}
				agg[dom] = ac
			}
			ac.dl += rec.Download
			ac.ul += rec.Upload
			for laneID, bytes := range rec.ByLane {
				ac.byLane[laneID] += bytes
			}
		}
	}

	domains := make([]DomainTrafficItem, 0, len(agg))
	for dom, ac := range agg {
		var primaryLane string
		var primaryBytes uint64
		for laneID, bytes := range ac.byLane {
			if bytes > primaryBytes || (bytes == primaryBytes && laneID < primaryLane) {
				primaryBytes = bytes
				primaryLane = laneID
			}
		}
		domains = append(domains, DomainTrafficItem{
			Domain:        dom,
			Download:      ac.dl,
			Upload:        ac.ul,
			PrimaryLaneID: primaryLane,
			ByLane:        ac.byLane,
		})
	}

	sort.Slice(domains, func(i, j int) bool {
		totI := domains[i].Download + domains[i].Upload
		totJ := domains[j].Download + domains[j].Upload
		if totI != totJ {
			return totI > totJ
		}
		return domains[i].Domain < domains[j].Domain
	})

	return DomainTrafficSummary{
		RangeDays:     rangeDays,
		TotalDownload: totalDL,
		TotalUpload:   totalUL,
		Domains:       domains,
	}
}

// SaveIfDirty atomically writes the 30-day traffic history to path only if modified since last save.
// It reports whether a write occurred.
func (t *TrafficStats) SaveIfDirty(path string) (bool, error) {
	if t == nil || strings.TrimSpace(path) == "" {
		return false, nil
	}

	t.mu.Lock()
	if !t.dirty {
		t.mu.Unlock()
		return false, nil
	}
	t.pruneOldDaysLocked(t.nowLocked())
	laneNamesCopy := make(map[string]string, len(t.laneNames))
	for k, v := range t.laneNames {
		laneNamesCopy[k] = v
	}
	payload := persistedTrafficFile{
		Version:   1,
		Days:      cloneDayBucketsLocked(t.days),
		LaneNames: laneNamesCopy,
	}
	t.dirty = false
	t.mu.Unlock()

	data, err := json.Marshal(payload)
	if err != nil {
		t.markDirty()
		return false, err
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.markDirty()
		return false, err
	}
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		t.markDirty()
		return false, err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		t.markDirty()
		return false, err
	}
	return true, nil
}

func (t *TrafficStats) markDirty() {
	t.mu.Lock()
	t.dirty = true
	t.mu.Unlock()
}

// Load restores persisted daily traffic buckets from path and prunes any entries older than 30 days.
// Missing files are ignored cleanly without returning an error.
func (t *TrafficStats) Load(path string) error {
	if t == nil || strings.TrimSpace(path) == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var payload persistedTrafficFile
	if err := json.Unmarshal(raw, &payload); err != nil {
		return err
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if payload.Days != nil {
		t.days = cloneDayBucketsLocked(payload.Days)
	}
	if len(payload.LaneNames) > 0 {
		if t.laneNames == nil {
			t.laneNames = make(map[string]string, len(payload.LaneNames))
		}
		for k, v := range payload.LaneNames {
			if k != "" && v != "" && t.laneNames[k] == "" {
				t.laneNames[k] = v
			}
		}
	}
	t.pruneOldDaysLocked(t.nowLocked())
	t.dirty = false
	return nil
}

func cloneDayBucketsLocked(src map[string]*dayBucket) map[string]*dayBucket {
	out := make(map[string]*dayBucket, len(src))
	for day, b := range src {
		if b == nil {
			continue
		}
		nb := &dayBucket{
			Download: b.Download,
			Upload:   b.Upload,
			Lanes:    make(map[string]*byteTotals, len(b.Lanes)),
			Apps:     make(map[string]*appDayRecord, len(b.Apps)),
			Domains:  make(map[string]*appDayRecord, len(b.Domains)),
		}
		for k, lt := range b.Lanes {
			if lt != nil {
				cp := *lt
				nb.Lanes[k] = &cp
			}
		}
		for appName, rec := range b.Apps {
			if rec != nil {
				byLane := make(map[string]uint64, len(rec.ByLane))
				for lk, lv := range rec.ByLane {
					byLane[lk] = lv
				}
				nb.Apps[appName] = &appDayRecord{
					Download: rec.Download,
					Upload:   rec.Upload,
					ByLane:   byLane,
				}
			}
		}
		for dom, rec := range b.Domains {
			if rec != nil {
				byLane := make(map[string]uint64, len(rec.ByLane))
				for lk, lv := range rec.ByLane {
					byLane[lk] = lv
				}
				nb.Domains[dom] = &appDayRecord{
					Download: rec.Download,
					Upload:   rec.Upload,
					ByLane:   byLane,
				}
			}
		}
		out[day] = nb
	}
	return out
}
