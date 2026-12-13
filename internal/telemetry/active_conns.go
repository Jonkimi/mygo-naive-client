package telemetry

import (
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// ActiveConnMeta describes immutable connection metadata captured when a live connection opens.
type ActiveConnMeta struct {
	Network        string // "tcp" or "udp"
	AppName        string
	Target         string // sniffed domain, destination FQDN, or IP string
	DestIP         string // destination IP address when known (e.g. TUN mode or direct IP)
	Port           uint16
	LaneID         string
	OutboundNodeID string // resolved service ID, "direct", "warp", "tailscale", etc.
	OutboundLabel  string // resolved node name, "direct", "WARP+", etc.
	ChainedWarp    bool   // true when proxied traffic chains into WARP egress
	CloseFn        func() // optional callback to forcefully terminate the live connection/flow
}

// ActiveConnSnapshot is a read-only point-in-time snapshot of a live connection for UI display.
type ActiveConnSnapshot struct {
	ID             uint64
	Network        string
	AppName        string
	Target         string
	DestIP         string
	Port           uint16
	LaneID         string
	OutboundNodeID string
	OutboundLabel  string
	ChainedWarp    bool
	StartedAt      time.Time
	Download       uint64
	Upload         uint64
	DownloadBps    float64
	UploadBps      float64
	CanClose       bool
}

// OutboundTrafficStats aggregates live throughput and active connection counts per outbound node ID.
type OutboundTrafficStats struct {
	OutboundNodeID string
	OutboundLabel  string
	DownloadBps    float64
	UploadBps      float64
	ActiveConns    int64
	ChainedWarp    bool
	LaneIDs        []string
}

type activeConnState struct {
	id             uint64
	network        string
	appName        string
	target         string
	destIP         string
	port           uint16
	laneID         string
	outboundNodeID string
	outboundLabel  string
	chainedWarp    bool
	startedAt      time.Time
	closeFn        func()

	dl atomic.Uint64
	ul atomic.Uint64

	lastDL uint64
	lastUL uint64
	dlBps  float64
	ulBps  float64
}

func normalizeNetwork(netName string) string {
	n := strings.ToLower(strings.TrimSpace(netName))
	switch n {
	case "tcp", "udp":
		return n
	default:
		return "tcp"
	}
}

// OpenTrackedConn registers a live connection, increments active counters, and returns its unique ID.
func (t *TrafficStats) OpenTrackedConn(meta ActiveConnMeta) uint64 {
	if t == nil {
		return 0
	}
	app := normalizeAppName(meta.AppName)
	lane := normalizeLaneID(meta.LaneID)
	target := normalizeTargetHost(meta.Target)
	destIP := strings.TrimSpace(meta.DestIP)
	netName := normalizeNetwork(meta.Network)
	outboundNodeID := strings.TrimSpace(meta.OutboundNodeID)
	outbound := strings.TrimSpace(meta.OutboundLabel)
	id := t.nextConnID.Add(1)

	t.mu.Lock()
	if t.activeConns == nil {
		t.activeConns = make(map[uint64]*activeConnState)
	}
	now := t.nowLocked()
	t.activeTotal++
	t.activeByApp[app]++
	t.getOrCreateLaneLocked(lane).active++
	t.activeConns[id] = &activeConnState{
		id:             id,
		network:        netName,
		appName:        app,
		target:         target,
		destIP:         destIP,
		port:           meta.Port,
		laneID:         lane,
		outboundNodeID: outboundNodeID,
		outboundLabel:  outbound,
		chainedWarp:    meta.ChainedWarp,
		startedAt:      now,
		closeFn:        meta.CloseFn,
	}
	t.mu.Unlock()
	return id
}

// CloseTrackedConn removes a tracked connection by ID and decrements active counters idempotently.
func (t *TrafficStats) CloseTrackedConn(id uint64) {
	if t == nil || id == 0 {
		return
	}
	t.mu.Lock()
	ac, ok := t.activeConns[id]
	if !ok {
		t.mu.Unlock()
		return
	}
	delete(t.activeConns, id)

	if ls, hasLane := t.lanes[ac.laneID]; hasLane && ls.active > 0 {
		ls.active--
	}
	if appCnt := t.activeByApp[ac.appName]; appCnt > 1 {
		t.activeByApp[ac.appName] = appCnt - 1
	} else if appCnt == 1 {
		delete(t.activeByApp, ac.appName)
	}
	if t.activeTotal > 0 {
		t.activeTotal--
	}
	t.mu.Unlock()
}

// AddConnBytes records traffic bytes for a tracked connection (updating global, lane, app, domain, and live conn stats).
func (t *TrafficStats) AddConnBytes(connID uint64, appName, laneID, target string, download, upload uint64) {
	if t == nil || (download == 0 && upload == 0) {
		return
	}
	if connID != 0 {
		t.mu.RLock()
		ac := t.activeConns[connID]
		t.mu.RUnlock()
		if ac != nil {
			if download > 0 {
				ac.dl.Add(download)
			}
			if upload > 0 {
				ac.ul.Add(upload)
			}
		}
	}
	t.AddBytesWithTarget(appName, laneID, target, download, upload)
}

// ActiveConnsSnapshot returns a sorted snapshot of all currently open tracked connections.
func (t *TrafficStats) ActiveConnsSnapshot() []ActiveConnSnapshot {
	if t == nil {
		return nil
	}
	t.mu.RLock()
	out := make([]ActiveConnSnapshot, 0, len(t.activeConns))
	for _, ac := range t.activeConns {
		out = append(out, ActiveConnSnapshot{
			ID:             ac.id,
			Network:        ac.network,
			AppName:        ac.appName,
			Target:         ac.target,
			DestIP:         ac.destIP,
			Port:           ac.port,
			LaneID:         ac.laneID,
			OutboundNodeID: ac.outboundNodeID,
			OutboundLabel:  ac.outboundLabel,
			ChainedWarp:    ac.chainedWarp,
			StartedAt:      ac.startedAt,
			Download:       ac.dl.Load(),
			Upload:         ac.ul.Load(),
			DownloadBps:    ac.dlBps,
			UploadBps:      ac.ulBps,
			CanClose:       ac.closeFn != nil,
		})
	}
	t.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		rateI := out[i].DownloadBps + out[i].UploadBps
		rateJ := out[j].DownloadBps + out[j].UploadBps
		if rateI != rateJ {
			return rateI > rateJ
		}
		totI := out[i].Download + out[i].Upload
		totJ := out[j].Download + out[j].Upload
		if totI != totJ {
			return totI > totJ
		}
		if !out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].StartedAt.After(out[j].StartedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out
}

// OutboundTrafficSnapshot aggregates live throughput and active connections per outbound node ID.
func (t *TrafficStats) OutboundTrafficSnapshot() map[string]OutboundTrafficStats {
	if t == nil {
		return nil
	}
	t.mu.RLock()
	out := make(map[string]OutboundTrafficStats)
	laneSets := make(map[string]map[string]struct{})
	for _, ac := range t.activeConns {
		if ac == nil {
			continue
		}
		key := ac.outboundNodeID
		if key == "" {
			key = ac.outboundLabel
		}
		if key == "" {
			continue
		}
		cur := out[key]
		cur.OutboundNodeID = key
		if cur.OutboundLabel == "" {
			cur.OutboundLabel = ac.outboundLabel
		}
		cur.DownloadBps += ac.dlBps
		cur.UploadBps += ac.ulBps
		cur.ActiveConns++
		if ac.chainedWarp {
			cur.ChainedWarp = true
		}
		out[key] = cur
		if ac.laneID != "" {
			if laneSets[key] == nil {
				laneSets[key] = make(map[string]struct{})
			}
			laneSets[key][ac.laneID] = struct{}{}
		}
	}
	t.mu.RUnlock()

	for key, set := range laneSets {
		lanes := make([]string, 0, len(set))
		for lid := range set {
			lanes = append(lanes, lid)
		}
		sort.Strings(lanes)
		cur := out[key]
		cur.LaneIDs = lanes
		out[key] = cur
	}
	return out
}

// CloseActiveConn invokes the close callback for a single active connection by ID.
// Returns true if a closable connection was found and its callback was invoked.
func (t *TrafficStats) CloseActiveConn(id uint64) bool {
	if t == nil || id == 0 {
		return false
	}
	t.mu.RLock()
	ac := t.activeConns[id]
	var fn func()
	if ac != nil {
		fn = ac.closeFn
	}
	t.mu.RUnlock()
	if fn == nil {
		return false
	}
	fn()
	return true
}

// CloseAllActiveConns invokes close callbacks for all currently active closable connections.
// Returns the number of connections signaled to close.
func (t *TrafficStats) CloseAllActiveConns() int {
	if t == nil {
		return 0
	}
	t.mu.RLock()
	fns := make([]func(), 0, len(t.activeConns))
	for _, ac := range t.activeConns {
		if ac != nil && ac.closeFn != nil {
			fns = append(fns, ac.closeFn)
		}
	}
	t.mu.RUnlock()
	for _, fn := range fns {
		fn()
	}
	return len(fns)
}

func (t *TrafficStats) sampleActiveConnsLocked(elapsed float64, baseline bool) {
	for _, ac := range t.activeConns {
		curDL := ac.dl.Load()
		curUL := ac.ul.Load()
		if baseline {
			ac.lastDL = curDL
			ac.lastUL = curUL
			ac.dlBps = 0
			ac.ulBps = 0
			continue
		}
		var ddl, dul uint64
		if curDL >= ac.lastDL {
			ddl = curDL - ac.lastDL
		}
		if curUL >= ac.lastUL {
			dul = curUL - ac.lastUL
		}
		ac.lastDL = curDL
		ac.lastUL = curUL
		ac.dlBps = float64(ddl) / elapsed
		ac.ulBps = float64(dul) / elapsed
	}
}
