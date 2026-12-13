package telemetry

import (
	"context"
	"errors"
	"math"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	ewmaAlpha                    = 0.2
	circuitFailureThreshold      = 3
	circuitRecoverySuccessTarget = 3
	circuitCooldownDuration      = 60 * time.Second
	circuitMaxCooldownDuration   = 5 * time.Minute
	hysteresisRTTDelta           = 30 * time.Millisecond
	hysteresisRatioDelta         = 0.20
	defaultInitialRTT            = 150 * time.Millisecond
	maxTrackerDomains            = 2000

	recentWindowSize             = 50
	SeverePacketLossRTT          = 3000 * time.Millisecond
	severePacketLossRTT          = SeverePacketLossRTT
	highLossMinSamples           = 5
	highLossSuccessRate          = 0.60
	multiDomainCorrelationWindow = 5 * time.Second
	multiDomainVetoThreshold     = 2
	probeHistorySize             = 5

	defaultProbeInterval  = 5 * time.Minute
	defaultIdleThreshold  = 60 * time.Second
	healthyProbeMaxRTT    = 300 * time.Millisecond
	idleWashFailuresCount = 2
)

// CircuitState represents the three-state circuit breaker lifecycle for a node.
type CircuitState int

const (
	CircuitClosed CircuitState = iota
	CircuitOpen
	CircuitHalfOpen
)

func (s CircuitState) String() string {
	switch s {
	case CircuitOpen:
		return "open"
	case CircuitHalfOpen:
		return "half-open"
	default:
		return "closed"
	}
}

type slowDomainRecord struct {
	root string
	at   time.Time
}

// IPv6Capability tracks runtime IPv6 egress capability detected for a proxy node.
type IPv6Capability int

const (
	IPv6Unknown IPv6Capability = iota
	IPv6Supported
	IPv6Unsupported
)

func (c IPv6Capability) String() string {
	switch c {
	case IPv6Supported:
		return "supported"
	case IPv6Unsupported:
		return "unsupported"
	default:
		return "unknown"
	}
}

// UDPCapability tracks runtime UDP/QUIC forwarding capability detected for a proxy node.
type UDPCapability int

const (
	UDPUnknown UDPCapability = iota
	UDPSupported
	UDPUnsupported
)

func (c UDPCapability) String() string {
	switch c {
	case UDPSupported:
		return "supported"
	case UDPUnsupported:
		return "unsupported"
	default:
		return "unknown"
	}
}

type NodeStats struct {
	EWMA                   time.Duration
	PassiveEWMA            time.Duration
	ProbeRTT               time.Duration
	MaxProbeRTT            time.Duration
	ConsecutiveFailures    int
	ConsecutiveSuccesses   int
	TotalDials             int
	SuccessfulDials        int
	LastFailure            time.Time
	LastFailureReason      string
	LastPassiveDial        time.Time
	ipv6Cap                IPv6Capability
	ipv6ProbedAt           time.Time
	ipv6FailHosts          map[string]time.Time
	ipv6SoftTimeoutCount   int
	udpCap                 UDPCapability
	udpProbedAt            time.Time
	udpExplicitUnsupported bool
	udpBlackholeHosts      map[string]time.Time
	udpSoftTimeoutCount    int
	circuitTrippedAt       time.Time
	circuitCooldown        time.Duration
	circuitTripCount       int
	samplesSinceRecovery   int
	recentSlow             []slowDomainRecord
	probeHistory           [probeHistorySize]time.Duration
	probeCursor            int
	probeCount             int

	window    [recentWindowSize]bool
	winCursor int
	winCount  int
}

// recordProbeSample tracks probe latency in a 5-sample ring buffer and updates MaxProbeRTT jitter.
func (st *NodeStats) recordProbeSample(rtt time.Duration) {
	st.ProbeRTT = rtt
	st.probeHistory[st.probeCursor] = rtt
	st.probeCursor = (st.probeCursor + 1) % probeHistorySize
	if st.probeCount < probeHistorySize {
		st.probeCount++
	}
	var maxRTT time.Duration
	for i := 0; i < st.probeCount; i++ {
		if st.probeHistory[i] > maxRTT {
			maxRTT = st.probeHistory[i]
		}
	}
	st.MaxProbeRTT = maxRTT
}

// recordSlowDomain tracks stalled root domains in a 5s window and returns the count of unique stalled roots.
func (st *NodeStats) recordSlowDomain(root string, now time.Time) int {
	if root == "" {
		return 1
	}
	cutoff := now.Add(-multiDomainCorrelationWindow)
	n := 0
	for _, rec := range st.recentSlow {
		if rec.at.After(cutoff) {
			st.recentSlow[n] = rec
			n++
		}
	}
	st.recentSlow = append(st.recentSlow[:n], slowDomainRecord{root: root, at: now})

	unique := make(map[string]struct{}, len(st.recentSlow))
	for _, rec := range st.recentSlow {
		unique[rec.root] = struct{}{}
	}
	return len(unique)
}

// updateEffectiveEWMA synthesizes effective RTT from passive telemetry and active probe baseline.
// It implements pure Asymmetric Certainty without magic numbers:
// 1. Passive traffic naturally reflects the true distance to the current target cluster.
// 2. Active probe acts as a physical floor and executes an instant one-vote veto when degraded.
func (st *NodeStats) updateEffectiveEWMA() {
	if st.ProbeRTT == 0 {
		st.EWMA = st.PassiveEWMA
		return
	}
	if st.PassiveEWMA == 0 {
		st.EWMA = st.ProbeRTT
		return
	}
	st.EWMA = max(st.PassiveEWMA, st.ProbeRTT)
}

// decayStalePassiveLocked pulls stale PassiveEWMA towards current healthy probe RTT when the node has been idle.
// It applies exponential decay proportional to the elapsed idle time relative to the probe interval.
func (st *NodeStats) decayStalePassiveLocked(rtt time.Duration, probeInterval time.Duration, elapsed time.Duration) {
	if st.PassiveEWMA == 0 || st.PassiveEWMA <= rtt {
		return
	}
	if probeInterval <= 0 {
		probeInterval = defaultProbeInterval
	}
	decayRatio := 0.5
	if elapsed > probeInterval {
		intervals := float64(elapsed) / float64(probeInterval)
		decayRatio = 1.0 - math.Pow(0.5, intervals)
		if decayRatio < 0.5 {
			decayRatio = 0.5
		} else if decayRatio > 0.95 {
			decayRatio = 0.95
		}
	}
	delta := st.PassiveEWMA - rtt
	decayed := st.PassiveEWMA - time.Duration(float64(delta)*decayRatio)
	if decayed < rtt {
		decayed = rtt
	}
	st.PassiveEWMA = decayed
}

// washHistoricalFailures heals up to count oldest failures (false) in the sliding window to true,
// representing gradual recovery of past transient faults during healthy idle probes.
func (st *NodeStats) washHistoricalFailures(count int) int {
	if count <= 0 || st.SuccessfulDials >= st.TotalDials || st.winCount == 0 {
		return 0
	}
	fixed := 0
	start := 0
	if st.winCount == recentWindowSize {
		start = st.winCursor
	}
	for i := 0; i < st.winCount && fixed < count; i++ {
		idx := (start + i) % recentWindowSize
		if !st.window[idx] {
			st.window[idx] = true
			st.SuccessfulDials++
			fixed++
		}
	}
	return fixed
}

func (st *NodeStats) recordWindowSample(success bool) {
	st.samplesSinceRecovery++
	if st.winCount < recentWindowSize {
		st.window[st.winCursor] = success
		st.winCursor = (st.winCursor + 1) % recentWindowSize
		st.winCount++
		st.TotalDials = st.winCount
		if success {
			st.SuccessfulDials++
		}
		return
	}
	oldest := st.window[st.winCursor]
	if oldest {
		st.SuccessfulDials--
	}
	st.window[st.winCursor] = success
	st.winCursor = (st.winCursor + 1) % recentWindowSize
	if success {
		st.SuccessfulDials++
	}
	st.TotalDials = recentWindowSize
}

func backoffCircuitCooldown(tripCount int) time.Duration {
	if tripCount <= 1 {
		return circuitCooldownDuration
	}
	d := circuitCooldownDuration
	for i := 1; i < tripCount; i++ {
		d *= 2
		if d >= circuitMaxCooldownDuration {
			return circuitMaxCooldownDuration
		}
	}
	return d
}

func (st *NodeStats) effectiveCooldown() time.Duration {
	if st != nil && st.circuitCooldown > 0 {
		return st.circuitCooldown
	}
	return circuitCooldownDuration
}

func (st *NodeStats) effectiveCircuitState(now time.Time) (CircuitState, time.Duration) {
	if st == nil || st.circuitTrippedAt.IsZero() {
		return CircuitClosed, 0
	}
	cd := st.effectiveCooldown()
	elapsed := now.Sub(st.circuitTrippedAt)
	if elapsed < cd {
		return CircuitOpen, cd - elapsed
	}
	return CircuitHalfOpen, 0
}

func (st *NodeStats) checkAndTripCircuit(now time.Time, reason string) bool {
	st.LastFailure = now
	if reason != "" {
		st.LastFailureReason = reason
	}
	state, _ := st.effectiveCircuitState(now)
	inHalfOpen := state == CircuitHalfOpen
	highLossTripped := st.TotalDials >= highLossMinSamples &&
		st.samplesSinceRecovery >= highLossMinSamples &&
		float64(st.SuccessfulDials)/float64(st.TotalDials) < highLossSuccessRate

	if !inHalfOpen && st.ConsecutiveFailures < circuitFailureThreshold && !highLossTripped {
		return false
	}

	if state == CircuitClosed || inHalfOpen {
		st.circuitTripCount++
		st.circuitTrippedAt = now
		st.circuitCooldown = backoffCircuitCooldown(st.circuitTripCount)
	}
	return true
}

func (st *NodeStats) clearCircuit() bool {
	if st.circuitTrippedAt.IsZero() && st.circuitTripCount == 0 && st.LastFailureReason == "" {
		return false
	}
	wasBroken := !st.circuitTrippedAt.IsZero()
	st.circuitTrippedAt = time.Time{}
	st.circuitCooldown = 0
	st.circuitTripCount = 0
	st.samplesSinceRecovery = 0
	st.LastFailureReason = ""
	return wasBroken
}

type QualityScore struct {
	EWMA                     time.Duration
	PassiveEWMA              time.Duration
	ProbeRTT                 time.Duration
	MaxProbeRTT              time.Duration
	SuccessRate              float64
	Score                    float64
	IsBroken                 bool
	CircuitState             CircuitState
	CircuitCooldownRemaining time.Duration
	LastFailure              time.Time
	LastFailureReason        string
	TotalDials               int
	SuccessfulDials          int
	ConsecutiveFailures      int
	CircuitPenalty           float64
	LastPassiveDial          time.Time
	IPv6Capability           IPv6Capability
	IPv6ProbedAt             time.Time
	UDPCapability            UDPCapability
	UDPProbedAt              time.Time
	UDPExplicitUnsupported   bool
}

// SiteFault represents an error caused by the remote target website rather than the proxy node.
type SiteFault interface {
	IsSiteFault() bool
}

type siteFaultWrapper struct {
	error
}

func (w *siteFaultWrapper) Unwrap() error { return w.error }
func (w *siteFaultWrapper) IsSiteFault() bool { return true }

// MarkSiteFault wraps an error indicating it was caused by the destination site rather than proxy failure.
func MarkSiteFault(err error) error {
	if err == nil {
		return nil
	}
	return &siteFaultWrapper{error: err}
}

// IsClientCanceled reports whether an error was caused by client cancellation (e.g. browser refresh or closed tab).
func IsClientCanceled(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return true
	}
	errStr := strings.ToLower(err.Error())
	return strings.Contains(errStr, "context canceled") || strings.Contains(errStr, "operation was canceled")
}

// IsSiteFault reports whether an error is attributable to the destination server rather than the proxy.
func IsSiteFault(err error) bool {
	if err == nil {
		return false
	}
	var sf SiteFault
	if errors.As(err, &sf) && sf.IsSiteFault() {
		return true
	}
	errStr := strings.ToLower(err.Error())
	// Target site certificate issues (e.g. expired, self-signed, host mismatch) or nonexistent target domain
	if strings.Contains(errStr, "x509:") ||
		strings.Contains(errStr, "certificate is not trusted") ||
		strings.Contains(errStr, "bad certificate") ||
		strings.Contains(errStr, "tls: unknown authority") ||
		strings.Contains(errStr, "remote connection refused") ||
		strings.Contains(errStr, "site closed connection") ||
		strings.Contains(errStr, "no dns records") ||
		strings.Contains(errStr, "nxdomain") {
		return true
	}
	return false
}

type Tracker struct {
	mu                  sync.RWMutex
	nodes               map[string]*NodeStats
	directEWMA          map[string]time.Duration  // outbound tag (e.g. "direct", "tailnet-direct") -> smoothed RTT
	affinity            map[string]string         // rootDomain -> nodeID
	domainErrors        map[string]map[string]int // rootDomain -> nodeID -> count
	probeInterval       time.Duration             // configurable active probe interval, default 5m
	idleThreshold       time.Duration             // passive idle threshold, default 60s
	activeRecoveryProbe bool
	onHealthChange      func(nodeID string, recovered bool)
	onCapabilityChange  func(nodeID string)
	nowFn               func() time.Time
}

func NewTracker() *Tracker {
	return &Tracker{
		nodes:         make(map[string]*NodeStats),
		directEWMA:    make(map[string]time.Duration),
		affinity:      make(map[string]string),
		domainErrors:  make(map[string]map[string]int),
		probeInterval: defaultProbeInterval,
		idleThreshold: defaultIdleThreshold,
		nowFn:         time.Now,
	}
}

// RecordDirectRTT records a smoothed EWMA RTT for a non-proxy outbound tag (such as "direct" or "tailnet-direct")
// without touching proxy pool selection or circuit breaker metrics.
func (t *Tracker) RecordDirectRTT(tag string, rtt time.Duration) {
	if t == nil || tag == "" || rtt <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.directEWMA == nil {
		t.directEWMA = make(map[string]time.Duration)
	}
	prev := t.directEWMA[tag]
	if prev == 0 {
		t.directEWMA[tag] = rtt
	} else {
		t.directEWMA[tag] = time.Duration((1.0-ewmaAlpha)*float64(prev) + ewmaAlpha*float64(rtt))
	}
}

// GetDirectEWMA returns the smoothed EWMA RTT for a non-proxy outbound tag, or 0 if unmeasured.
func (t *Tracker) GetDirectEWMA(tag string) time.Duration {
	if t == nil || tag == "" {
		return 0
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.directEWMA[tag]
}

func (t *Tracker) nowLocked() time.Time {
	if t.nowFn != nil {
		return t.nowFn()
	}
	return time.Now()
}

// SetClock sets the clock source used by Tracker. Passing nil restores time.Now.
func (t *Tracker) SetClock(now func() time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if now == nil {
		t.nowFn = time.Now
		return
	}
	t.nowFn = now
}

// SetActiveRecoveryProbe configures whether Half-Open nodes await an active probe before
// returning to healthy pool rotation (true when periodic auto-probing is active).
func (t *Tracker) SetActiveRecoveryProbe(enabled bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.activeRecoveryProbe = enabled
}

// ActiveRecoveryProbe reports whether active half-open probing is enabled.
func (t *Tracker) ActiveRecoveryProbe() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.activeRecoveryProbe
}

// SetOnHealthChange registers a callback invoked (outside locks) when a node trips or recovers.
func (t *Tracker) SetOnHealthChange(fn func(nodeID string, recovered bool)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.onHealthChange = fn
}

// SetOnCapabilityChange registers a callback invoked (outside locks) when a node's runtime IPv6 capability updates.
func (t *Tracker) SetOnCapabilityChange(fn func(nodeID string)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.onCapabilityChange = fn
}

func (t *Tracker) notifyHealthChange(cb func(nodeID string, recovered bool), nodeID string, recovered bool) {
	if cb != nil {
		cb(nodeID, recovered)
	}
}

// SetProbeInterval updates the configured active probe interval (e.g. from app settings).
func (t *Tracker) SetProbeInterval(d time.Duration) {
	if d <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.probeInterval = d
}

// ProbeInterval returns the currently configured probe interval (or default 5m).
func (t *Tracker) ProbeInterval() time.Duration {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.probeInterval <= 0 {
		return defaultProbeInterval
	}
	return t.probeInterval
}

// SetIdleThreshold updates the idle duration threshold for passive traffic (default 60s).
func (t *Tracker) SetIdleThreshold(d time.Duration) {
	if d <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.idleThreshold = d
}

// IdleThreshold returns the currently configured idle threshold.
func (t *Tracker) IdleThreshold() time.Duration {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.idleThreshold <= 0 {
		return defaultIdleThreshold
	}
	return t.idleThreshold
}

// ExtractRootDomain extracts the effective root domain (eTLD+1 heuristic) from a host/domain.
func ExtractRootDomain(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(strings.TrimSpace(strings.ToLower(host)), "[]")
	if host == "" || net.ParseIP(host) != nil {
		return host
	}
	parts := strings.Split(host, ".")
	if len(parts) <= 2 {
		return host
	}
	// Heuristic for common two-part TLDs like .com.cn, .co.uk, .org.cn
	if len(parts) >= 3 {
		lastTwo := parts[len(parts)-2] + "." + parts[len(parts)-1]
		if lastTwo == "com.cn" || lastTwo == "co.uk" || lastTwo == "org.cn" || lastTwo == "gov.cn" || lastTwo == "net.cn" {
			return strings.Join(parts[len(parts)-3:], ".")
		}
	}
	return strings.Join(parts[len(parts)-2:], ".")
}

func (t *Tracker) RecordDial(nodeID string, targetHost string, rtt time.Duration, err error) {
	if IsClientCanceled(err) {
		// Client canceled connection (browser refresh, tab closed). Ignore completely to prevent F5 false-tripping.
		return
	}

	var cb func(string, bool)
	var notify bool
	var recovered bool

	t.mu.Lock()
	now := t.nowLocked()
	root := ExtractRootDomain(targetHost)
	st, exists := t.nodes[nodeID]
	if !exists {
		st = &NodeStats{}
		t.nodes[nodeID] = st
	}
	st.LastPassiveDial = now

	if err != nil {
		// Site-level errors do not penalize node's global success rate or trip circuit breaker
		if IsSiteFault(err) {
			t.recordDomainFailureLocked(root, nodeID)
			t.mu.Unlock()
			return
		}

		st.recordSlowDomain(root, now)
		st.recordWindowSample(false)
		st.ConsecutiveFailures++
		st.ConsecutiveSuccesses = 0
		if st.checkAndTripCircuit(now, err.Error()) {
			cb = t.onHealthChange
			notify = true
			recovered = false
		}
		t.recordDomainFailureLocked(root, nodeID)
		t.mu.Unlock()
		if notify {
			t.notifyHealthChange(cb, nodeID, recovered)
		}
		return
	}

	if rtt > 0 {
		st.recordPassiveRTT(rtt)
	}

	// Connections that took >= severePacketLossRTT (3000ms) suffered multi-RTO packet loss stalls.
	if rtt >= severePacketLossRTT {
		uniqueSlowRoots := st.recordSlowDomain(root, now)
		hasRecentProbeSpike := st.MaxProbeRTT >= 1000*time.Millisecond
		if uniqueSlowRoots >= multiDomainVetoThreshold || hasRecentProbeSpike {
			// Multi-domain correlation collapse OR recent probe jitter spike:
			// Strip single-domain immunity and hold the node accountable!
			st.recordWindowSample(false)
			st.ConsecutiveFailures++
			st.ConsecutiveSuccesses = 0
			if st.checkAndTripCircuit(now, "severe packet-loss stall") {
				cb = t.onHealthChange
				notify = true
				recovered = false
			}
			t.recordDomainFailureLocked(root, nodeID)
			t.mu.Unlock()
			if notify {
				t.notifyHealthChange(cb, nodeID, recovered)
			}
			return
		}

		// Single domain stall on a jitter-free line: isolate to domain level.
		// Evict affinity so the domain can test alternative nodes, but isolate from global node failure.
		t.recordDomainFailureLocked(root, nodeID)
		t.mu.Unlock()
		return
	}

	// Healthy success
	st.recordWindowSample(true)
	st.ConsecutiveFailures = 0
	st.ConsecutiveSuccesses++
	if !st.circuitTrippedAt.IsZero() && st.ConsecutiveSuccesses >= circuitRecoverySuccessTarget {
		if st.clearCircuit() {
			cb = t.onHealthChange
			notify = true
			recovered = true
		}
	} else if st.ConsecutiveSuccesses == circuitRecoverySuccessTarget {
		cb = t.onHealthChange
		notify = true
		recovered = true
	}

	if root != "" {
		if t.domainErrors[root] != nil {
			delete(t.domainErrors[root], nodeID)
		}
		if _, ok := t.affinity[root]; !ok {
			if len(t.affinity) >= maxTrackerDomains {
				for k := range t.affinity {
					delete(t.affinity, k)
					if len(t.affinity) < maxTrackerDomains/2 {
						break
					}
				}
			}
			t.affinity[root] = nodeID
		}
	}
	t.mu.Unlock()
	if notify {
		t.notifyHealthChange(cb, nodeID, recovered)
	}
}

func (st *NodeStats) recordPassiveRTT(rtt time.Duration) {
	if rtt <= 0 {
		return
	}
	if st.PassiveEWMA == 0 {
		st.PassiveEWMA = rtt
	} else {
		st.PassiveEWMA = time.Duration((1.0-ewmaAlpha)*float64(st.PassiveEWMA) + ewmaAlpha*float64(rtt))
	}
	st.updateEffectiveEWMA()
}

// RecordRecoveredStalledDial updates PassiveEWMA when a connection that already triggered
// a global stall penalty eventually receives a response byte, without double-counting failures.
func (t *Tracker) RecordRecoveredStalledDial(nodeID string, rtt time.Duration) {
	if rtt <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st, exists := t.nodes[nodeID]
	if !exists {
		return
	}
	st.LastPassiveDial = t.nowLocked()
	st.recordPassiveRTT(rtt)
}

func (t *Tracker) recordDomainFailureLocked(root string, nodeID string) {
	if root == "" {
		return
	}
	if len(t.domainErrors) >= maxTrackerDomains && t.domainErrors[root] == nil {
		for k := range t.domainErrors {
			delete(t.domainErrors, k)
			if len(t.domainErrors) < maxTrackerDomains/2 {
				break
			}
		}
	}
	if t.domainErrors[root] == nil {
		t.domainErrors[root] = make(map[string]int)
	}
	t.domainErrors[root][nodeID]++
	// Only evict affinity if we haven't exhausted alternative nodes for this domain.
	// If the domain has already stalled or failed across multiple distinct nodes (>= 2 nodes),
	// the origin server itself is inherently slow across the entire pool ("全池皆慢").
	// Stop evicting affinity to preserve session IP stickiness and prevent login dropouts!
	if t.affinity[root] == nodeID && len(t.domainErrors[root]) < 2 {
		delete(t.affinity, root)
	}
}

func (t *Tracker) clearNodeDomainErrorsLocked(nodeID string) {
	for root, m := range t.domainErrors {
		delete(m, nodeID)
		if len(m) == 0 {
			delete(t.domainErrors, root)
		}
	}
}

// RecordProbe records a manual/UI active probe RTT measurement for nodeID into EWMA
// and immediately clears a tripped circuit breaker on a healthy measurement.
// Probe measurements smaller than 1ms are ignored as local loopback artifacts.
func (t *Tracker) RecordProbe(nodeID string, rtt time.Duration) {
	t.recordProbe(nodeID, rtt, true)
}

// RecordAutoProbe records a background automatic probe RTT measurement for nodeID.
// Unlike manual UI probes, automatic probes must meet circuitRecoverySuccessTarget (3)
// consecutive healthy probes before clearing a tripped circuit breaker.
func (t *Tracker) RecordAutoProbe(nodeID string, rtt time.Duration) {
	t.recordProbe(nodeID, rtt, false)
}

func (t *Tracker) recordProbe(nodeID string, rtt time.Duration, manual bool) {
	if rtt < time.Millisecond {
		return
	}

	var cb func(string, bool)
	var notify bool
	var recovered bool

	t.mu.Lock()
	now := t.nowLocked()
	st, exists := t.nodes[nodeID]
	if !exists {
		st = &NodeStats{}
		t.nodes[nodeID] = st
	}
	st.recordProbeSample(rtt)

	idleThresh := t.idleThreshold
	if idleThresh <= 0 {
		idleThresh = defaultIdleThreshold
	}
	isIdle := st.LastPassiveDial.IsZero() || now.Sub(st.LastPassiveDial) >= idleThresh

	probeInterval := t.probeInterval
	if probeInterval <= 0 {
		probeInterval = defaultProbeInterval
	}

	if rtt >= severePacketLossRTT {
		st.updateEffectiveEWMA()
		st.recordWindowSample(false)
		st.ConsecutiveFailures++
		st.ConsecutiveSuccesses = 0
		if st.checkAndTripCircuit(now, "probe latency exceeded threshold") {
			cb = t.onHealthChange
			notify = true
			recovered = false
		}
		t.mu.Unlock()
		if notify {
			t.notifyHealthChange(cb, nodeID, recovered)
		}
		return
	}

	// Healthy active probe:
	// 1. If the node is idle and was burdened by a stale high-latency passive EWMA,
	// decay PassiveEWMA towards current probe ground-truth RTT.
	if isIdle {
		var elapsed time.Duration
		if !st.LastPassiveDial.IsZero() {
			elapsed = now.Sub(st.LastPassiveDial)
		} else {
			elapsed = probeInterval
		}
		st.decayStalePassiveLocked(rtt, probeInterval, elapsed)
	}
	st.updateEffectiveEWMA()

	// 2. Push successful probe sample into sliding window.
	st.recordWindowSample(true)

	// 3. If the node is idle and probe result is genuinely healthy (rtt <= 300ms),
	// fast-wash up to 2 oldest historical failure records to accelerate recovery.
	if isIdle && rtt <= healthyProbeMaxRTT {
		st.washHistoricalFailures(idleWashFailuresCount)
	}

	wasTripped := !st.circuitTrippedAt.IsZero()
	hadFailures := st.ConsecutiveFailures > 0
	st.ConsecutiveFailures = 0
	st.ConsecutiveSuccesses++

	if manual {
		if st.clearCircuit() || hadFailures || wasTripped {
			cb = t.onHealthChange
			notify = true
			recovered = true
		}
	} else if wasTripped {
		if st.ConsecutiveSuccesses >= circuitRecoverySuccessTarget && st.clearCircuit() {
			cb = t.onHealthChange
			notify = true
			recovered = true
		}
	} else if hadFailures {
		cb = t.onHealthChange
		notify = true
		recovered = true
	}

	t.mu.Unlock()
	if notify {
		t.notifyHealthChange(cb, nodeID, recovered)
	}
}

// SetIPv6Capability updates the runtime IPv6 egress capability for nodeID.
func (t *Tracker) SetIPv6Capability(nodeID string, cap IPv6Capability) {
	if t == nil || nodeID == "" {
		return
	}
	t.mu.Lock()
	now := t.nowLocked()
	st, exists := t.nodes[nodeID]
	if !exists {
		if cap == IPv6Unknown {
			t.mu.Unlock()
			return
		}
		st = &NodeStats{}
		t.nodes[nodeID] = st
	}
	st.ipv6Cap = cap
	st.ipv6FailHosts = nil
	st.ipv6SoftTimeoutCount = 0
	if cap == IPv6Unknown {
		st.ipv6ProbedAt = time.Time{}
	} else {
		st.ipv6ProbedAt = now
	}
	cb := t.onCapabilityChange
	t.mu.Unlock()
	if cb != nil {
		cb(nodeID)
	}
}

const (
	passiveIPv6FailWindow       = 5 * time.Minute
	passiveIPv6FailHostTarget   = 2
	activeIPv6SoftTimeoutTarget = 2
)

// RecordPassiveIPv6Failure updates runtime IPv6 capability from a real-traffic IPv6 dial error.
// It guards against single-target IPv6 routing glitches flipping a confirmed IPv6 node to IPv4-only:
//   - An IPv6Unknown node failing with a node-wide error (ENETUNREACH, EAFNOSUPPORT, etc.)
//     transitions immediately to IPv6Unsupported.
//   - Destination-specific errors (EHOSTUNREACH / "no route to host") or failures on an already
//     confirmed IPv6Supported node require failures across 2 distinct IPv6 destinations within 5m.
//
// It returns true when the node's IPv6Capability transitions to IPv6Unsupported.
func (t *Tracker) RecordPassiveIPv6Failure(nodeID string, targetHost string, err error) bool {
	if t == nil || nodeID == "" || !IsIPv6UnsupportedError(err) {
		return false
	}
	nodeWide := IsNodeWideIPv6UnsupportedError(err)
	hostKey := strings.ToLower(strings.TrimSpace(targetHost))

	t.mu.Lock()
	now := t.nowLocked()
	st, exists := t.nodes[nodeID]
	if !exists {
		st = &NodeStats{}
		t.nodes[nodeID] = st
	}
	if st.ipv6Cap == IPv6Unsupported {
		t.mu.Unlock()
		return false
	}
	if st.ipv6Cap == IPv6Unknown && nodeWide {
		st.ipv6Cap = IPv6Unsupported
		st.ipv6ProbedAt = now
		st.ipv6FailHosts = nil
		st.ipv6SoftTimeoutCount = 0
		cb := t.onCapabilityChange
		t.mu.Unlock()
		if cb != nil {
			cb(nodeID)
		}
		return true
	}

	if st.ipv6FailHosts == nil {
		st.ipv6FailHosts = make(map[string]time.Time)
	}
	for h, ts := range st.ipv6FailHosts {
		if now.Sub(ts) > passiveIPv6FailWindow {
			delete(st.ipv6FailHosts, h)
		}
	}
	if hostKey != "" {
		st.ipv6FailHosts[hostKey] = now
	}
	if len(st.ipv6FailHosts) < passiveIPv6FailHostTarget {
		t.mu.Unlock()
		return false
	}

	st.ipv6Cap = IPv6Unsupported
	st.ipv6ProbedAt = now
	st.ipv6FailHosts = nil
	st.ipv6SoftTimeoutCount = 0
	cb := t.onCapabilityChange
	t.mu.Unlock()
	if cb != nil {
		cb(nodeID)
	}
	return true
}

// RecordActiveIPv6Timeout records an active IPv6 probe that timed out across all probe endpoints
// (without returning an explicit IPv6-unsupported error).
//   - For IPv6Unknown nodes, transitions to IPv6Unsupported (caller should already have confirmed).
//   - For IPv6Supported nodes, requires 2 consecutive timeout probe sessions before demoting,
//     preventing single transient congestion spikes from flipping a healthy IPv6 node.
//
// It returns true when the node's IPv6Capability transitions to IPv6Unsupported.
func (t *Tracker) RecordActiveIPv6Timeout(nodeID string) bool {
	if t == nil || nodeID == "" {
		return false
	}
	t.mu.Lock()
	now := t.nowLocked()
	st, exists := t.nodes[nodeID]
	if !exists {
		st = &NodeStats{}
		t.nodes[nodeID] = st
	}
	switch st.ipv6Cap {
	case IPv6Unsupported:
		st.ipv6ProbedAt = now
		t.mu.Unlock()
		return false
	case IPv6Supported:
		st.ipv6SoftTimeoutCount++
		if st.ipv6SoftTimeoutCount < activeIPv6SoftTimeoutTarget {
			t.mu.Unlock()
			return false
		}
	}
	st.ipv6Cap = IPv6Unsupported
	st.ipv6ProbedAt = now
	st.ipv6FailHosts = nil
	st.ipv6SoftTimeoutCount = 0
	cb := t.onCapabilityChange
	t.mu.Unlock()
	if cb != nil {
		cb(nodeID)
	}
	return true
}

// GetIPv6Capability returns the last recorded IPv6 egress capability and its timestamp.
func (t *Tracker) GetIPv6Capability(nodeID string) (IPv6Capability, time.Time) {
	if t == nil || nodeID == "" {
		return IPv6Unknown, time.Time{}
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	st, ok := t.nodes[nodeID]
	if !ok {
		return IPv6Unknown, time.Time{}
	}
	return st.ipv6Cap, st.ipv6ProbedAt
}

// NeedsIPv6Probe reports whether nodeID lacks a fresh runtime IPv6 egress check.
func (t *Tracker) NeedsIPv6Probe(nodeID string, ttl time.Duration) bool {
	if t == nil || nodeID == "" {
		return false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	st, ok := t.nodes[nodeID]
	if !ok || st.ipv6Cap == IPv6Unknown || st.ipv6ProbedAt.IsZero() {
		return true
	}
	if ttl > 0 && t.nowLocked().Sub(st.ipv6ProbedAt) >= ttl {
		return true
	}
	return false
}

const (
	passiveUDPFailWindow              = 5 * time.Minute
	passiveUDPFailHostTarget          = 2
	passiveUDPConfirmedFailHostTarget = 3
	PassiveUDPBlackholeTTL            = 10 * time.Minute
)

// SetUDPCapability updates the runtime UDP forwarding capability for nodeID.
func (t *Tracker) SetUDPCapability(nodeID string, cap UDPCapability) {
	if t == nil || nodeID == "" {
		return
	}
	t.mu.Lock()
	now := t.nowLocked()
	st, exists := t.nodes[nodeID]
	if !exists {
		if cap == UDPUnknown {
			t.mu.Unlock()
			return
		}
		st = &NodeStats{}
		t.nodes[nodeID] = st
	}
	st.udpCap = cap
	st.udpBlackholeHosts = nil
	st.udpExplicitUnsupported = false
	st.udpSoftTimeoutCount = 0
	if cap == UDPUnknown {
		st.udpProbedAt = time.Time{}
	} else {
		st.udpProbedAt = now
	}
	cb := t.onCapabilityChange
	t.mu.Unlock()
	if cb != nil {
		cb(nodeID)
	}
}

// RecordPassiveUDPSuccess confirms UDP forwarding works for nodeID when real UDP reply
// packets arrive, clearing any pending silent-blackhole evidence.
func (t *Tracker) RecordPassiveUDPSuccess(nodeID string) {
	if t == nil || nodeID == "" {
		return
	}
	t.mu.Lock()
	now := t.nowLocked()
	st, exists := t.nodes[nodeID]
	if !exists {
		st = &NodeStats{}
		t.nodes[nodeID] = st
	}
	changed := st.udpCap != UDPSupported
	st.udpCap = UDPSupported
	st.udpProbedAt = now
	st.udpExplicitUnsupported = false
	st.udpBlackholeHosts = nil
	st.udpSoftTimeoutCount = 0
	var cb func(string)
	if changed {
		cb = t.onCapabilityChange
	}
	t.mu.Unlock()
	if cb != nil {
		cb(nodeID)
	}
}

// RecordPassiveUDPFailure marks nodeID as explicitly UDPUnsupported when ListenPacket
// returns an explicit protocol/UDP-unsupported error (without penalizing TCP health).
func (t *Tracker) RecordPassiveUDPFailure(nodeID string, err error) bool {
	if t == nil || nodeID == "" || !IsUDPUnsupportedError(err) {
		return false
	}
	t.mu.Lock()
	now := t.nowLocked()
	st, exists := t.nodes[nodeID]
	if !exists {
		st = &NodeStats{}
		t.nodes[nodeID] = st
	}
	if st.udpCap == UDPUnsupported && st.udpExplicitUnsupported {
		st.udpProbedAt = now
		t.mu.Unlock()
		return false
	}
	st.udpCap = UDPUnsupported
	st.udpProbedAt = now
	st.udpExplicitUnsupported = true
	st.udpBlackholeHosts = nil
	st.udpSoftTimeoutCount = 0
	cb := t.onCapabilityChange
	t.mu.Unlock()
	if cb != nil {
		cb(nodeID)
	}
	return true
}

// RecordPassiveUDPBlackhole records a UDP flow that sent packets and received zero replies.
// To prevent single non-QUIC destinations from demoting healthy nodes, it requires silent
// blackholes across 2 distinct destinations (or 3 if already confirmed UDPSupported) within 5m.
func (t *Tracker) RecordPassiveUDPBlackhole(nodeID string, targetHost string) bool {
	if t == nil || nodeID == "" {
		return false
	}
	hostKey := ExtractRootDomain(strings.TrimSpace(targetHost))
	if hostKey == "" {
		hostKey = strings.ToLower(strings.TrimSpace(targetHost))
	}
	if hostKey == "" {
		return false
	}

	t.mu.Lock()
	now := t.nowLocked()
	st, exists := t.nodes[nodeID]
	if !exists {
		st = &NodeStats{}
		t.nodes[nodeID] = st
	}
	if st.udpCap == UDPUnsupported {
		if st.udpExplicitUnsupported || now.Sub(st.udpProbedAt) < PassiveUDPBlackholeTTL {
			t.mu.Unlock()
			return false
		}
		// Previously expired blackhole failed again: refresh timer immediately.
		st.udpProbedAt = now
		st.udpBlackholeHosts = nil
		cb := t.onCapabilityChange
		t.mu.Unlock()
		if cb != nil {
			cb(nodeID)
		}
		return true
	}

	if st.udpBlackholeHosts == nil {
		st.udpBlackholeHosts = make(map[string]time.Time)
	}
	for h, ts := range st.udpBlackholeHosts {
		if now.Sub(ts) > passiveUDPFailWindow {
			delete(st.udpBlackholeHosts, h)
		}
	}
	st.udpBlackholeHosts[hostKey] = now

	threshold := passiveUDPFailHostTarget
	if st.udpCap == UDPSupported {
		threshold = passiveUDPConfirmedFailHostTarget
	}
	if len(st.udpBlackholeHosts) < threshold {
		t.mu.Unlock()
		return false
	}

	st.udpCap = UDPUnsupported
	st.udpProbedAt = now
	st.udpExplicitUnsupported = false
	st.udpBlackholeHosts = nil
	st.udpSoftTimeoutCount = 0
	cb := t.onCapabilityChange
	t.mu.Unlock()
	if cb != nil {
		cb(nodeID)
	}
	return true
}

const activeUDPSoftTimeoutTarget = 2

// RecordActiveUDPTimeout records an active UDP probe that timed out across all probe endpoints
// without returning an explicit UDP-unsupported error.
//   - For UDPUnknown nodes, transitions to UDPUnsupported (caller should already have confirmed).
//   - For UDPSupported nodes, requires 2 consecutive timeout probe sessions before demoting,
//     preventing transient jitter from flipping a healthy UDP node.
//
// It returns true when the node's UDPCapability transitions to UDPUnsupported.
func (t *Tracker) RecordActiveUDPTimeout(nodeID string) bool {
	if t == nil || nodeID == "" {
		return false
	}
	t.mu.Lock()
	now := t.nowLocked()
	st, exists := t.nodes[nodeID]
	if !exists {
		st = &NodeStats{}
		t.nodes[nodeID] = st
	}
	switch effectiveUDPCapLocked(st, now) {
	case UDPUnsupported:
		st.udpProbedAt = now
		t.mu.Unlock()
		return false
	case UDPSupported:
		st.udpSoftTimeoutCount++
		if st.udpSoftTimeoutCount < activeUDPSoftTimeoutTarget {
			t.mu.Unlock()
			return false
		}
	}
	st.udpCap = UDPUnsupported
	st.udpProbedAt = now
	st.udpExplicitUnsupported = false
	st.udpBlackholeHosts = nil
	st.udpSoftTimeoutCount = 0
	cb := t.onCapabilityChange
	t.mu.Unlock()
	if cb != nil {
		cb(nodeID)
	}
	return true
}

// NeedsUDPProbe reports whether nodeID lacks a fresh runtime UDP forwarding check.
func (t *Tracker) NeedsUDPProbe(nodeID string, ttl time.Duration) bool {
	if t == nil || nodeID == "" {
		return false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	now := t.nowLocked()
	st, ok := t.nodes[nodeID]
	if !ok || effectiveUDPCapLocked(st, now) == UDPUnknown || st.udpProbedAt.IsZero() {
		return true
	}
	if ttl > 0 && now.Sub(st.udpProbedAt) >= ttl {
		return true
	}
	return false
}

// GetUDPCapability returns the effective runtime UDP capability and probe timestamp.
// Non-explicit passive blackholes automatically expire after PassiveUDPBlackholeTTL so
// transient ISP/NAT UDP disruptions self-heal without manual intervention.
func (t *Tracker) GetUDPCapability(nodeID string) (UDPCapability, time.Time) {
	if t == nil || nodeID == "" {
		return UDPUnknown, time.Time{}
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	st, ok := t.nodes[nodeID]
	if !ok {
		return UDPUnknown, time.Time{}
	}
	if st.udpCap == UDPUnsupported && !st.udpExplicitUnsupported && !st.udpProbedAt.IsZero() &&
		t.nowLocked().Sub(st.udpProbedAt) >= PassiveUDPBlackholeTTL {
		return UDPUnknown, st.udpProbedAt
	}
	return st.udpCap, st.udpProbedAt
}

// ResetNode clears all telemetry stats, sticky domain affinities, and domain error records for nodeID.
func (t *Tracker) ResetNode(nodeID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.nodes, nodeID)
	t.clearNodeDomainErrorsLocked(nodeID)
	for root, affID := range t.affinity {
		if affID == nodeID {
			delete(t.affinity, root)
		}
	}
}

// RecordProbeFailure records an active probe failure (e.g. timeout or connection reset)
// into the node's success rate and consecutive failure circuit breaker metrics.
func (t *Tracker) RecordProbeFailure(nodeID string) {
	t.RecordProbeFailureReason(nodeID, "")
}

// RecordProbeFailureReason records an active probe failure along with its failure description.
func (t *Tracker) RecordProbeFailureReason(nodeID string, reason string) {
	var cb func(string, bool)
	var notify bool

	t.mu.Lock()
	now := t.nowLocked()
	st, exists := t.nodes[nodeID]
	if !exists {
		st = &NodeStats{}
		t.nodes[nodeID] = st
	}
	st.recordProbeSample(severePacketLossRTT)
	st.recordWindowSample(false)
	st.ConsecutiveFailures++
	st.ConsecutiveSuccesses = 0
	if reason == "" {
		reason = "active probe failed"
	}
	if st.checkAndTripCircuit(now, reason) {
		cb = t.onHealthChange
		notify = true
	}
	t.mu.Unlock()
	if notify {
		t.notifyHealthChange(cb, nodeID, false)
	}
}

// RecordStall records an in-flight stall when a connection takes longer than severePacketLossRTT
// to receive its first response byte. It immediately evicts sticky domain affinity and penalizes
// the node only when multi-domain correlation or recent probe jitter confirms node degradation.
// It returns true when global failure metrics were charged for this stall.
func (t *Tracker) RecordStall(nodeID string, targetHost string) bool {
	var cb func(string, bool)
	var notify bool

	t.mu.Lock()
	now := t.nowLocked()
	root := ExtractRootDomain(targetHost)
	t.recordDomainFailureLocked(root, nodeID)

	st, exists := t.nodes[nodeID]
	if !exists {
		st = &NodeStats{}
		t.nodes[nodeID] = st
	}
	uniqueSlowRoots := st.recordSlowDomain(root, now)
	hasRecentProbeSpike := st.MaxProbeRTT >= 1000*time.Millisecond
	if uniqueSlowRoots < multiDomainVetoThreshold && !hasRecentProbeSpike {
		t.mu.Unlock()
		return false
	}

	st.LastPassiveDial = now
	st.recordWindowSample(false)
	st.ConsecutiveFailures++
	st.ConsecutiveSuccesses = 0
	if st.checkAndTripCircuit(now, "multi-domain connection stall") {
		cb = t.onHealthChange
		notify = true
	}
	t.mu.Unlock()
	if notify {
		t.notifyHealthChange(cb, nodeID, false)
	}
	return true
}

func (t *Tracker) isNodeBrokenLocked(st *NodeStats, now time.Time) bool {
	state, _ := st.effectiveCircuitState(now)
	switch state {
	case CircuitOpen:
		return true
	case CircuitHalfOpen:
		return t.activeRecoveryProbe
	default:
		return false
	}
}

func (t *Tracker) IsBroken(nodeID string) bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	st, ok := t.nodes[nodeID]
	if !ok {
		return false
	}
	return t.isNodeBrokenLocked(st, t.nowLocked())
}

func (t *Tracker) GetScore(nodeID string) QualityScore {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.getScoreLocked(nodeID)
}

func (t *Tracker) getScoreLocked(nodeID string) QualityScore {
	st, ok := t.nodes[nodeID]
	if !ok || (st.TotalDials == 0 && st.EWMA == 0) {
		var ipv6Cap IPv6Capability
		var ipv6ProbedAt time.Time
		var udpCap UDPCapability
		var udpProbedAt time.Time
		var udpExplicit bool
		if ok {
			ipv6Cap = st.ipv6Cap
			ipv6ProbedAt = st.ipv6ProbedAt
			udpCap = st.udpCap
			udpProbedAt = st.udpProbedAt
			udpExplicit = st.udpExplicitUnsupported
			if udpCap == UDPUnsupported && !udpExplicit && !udpProbedAt.IsZero() &&
				t.nowLocked().Sub(udpProbedAt) >= PassiveUDPBlackholeTTL {
				udpCap = UDPUnknown
			}
		}
		return QualityScore{
			EWMA:                   0,
			SuccessRate:            1.0,
			Score:                  float64(defaultInitialRTT.Milliseconds()),
			IsBroken:               false,
			CircuitState:           CircuitClosed,
			TotalDials:             0,
			SuccessfulDials:        0,
			ConsecutiveFailures:    0,
			CircuitPenalty:         0,
			IPv6Capability:         ipv6Cap,
			IPv6ProbedAt:           ipv6ProbedAt,
			UDPCapability:          udpCap,
			UDPProbedAt:            udpProbedAt,
			UDPExplicitUnsupported: udpExplicit,
		}
	}

	now := t.nowLocked()
	sr := 1.0
	if st.TotalDials > 0 {
		sr = float64(st.SuccessfulDials) / float64(st.TotalDials)
		if sr < 0.1 {
			sr = 0.1
		}
	}

	circuitState, cooldownRem := st.effectiveCircuitState(now)
	isBroken := t.isNodeBrokenLocked(st, now)
	circuitPenalty := 0.0
	if isBroken || circuitState != CircuitClosed {
		circuitPenalty = 10000.0 // 10s artificial penalty
	}

	rttMs := float64(st.EWMA.Milliseconds())
	if rttMs <= 0 {
		rttMs = float64(defaultInitialRTT.Milliseconds())
	}
	score := (rttMs / (sr * sr)) + circuitPenalty

	return QualityScore{
		EWMA:                     st.EWMA,
		PassiveEWMA:              st.PassiveEWMA,
		ProbeRTT:                 st.ProbeRTT,
		MaxProbeRTT:              st.MaxProbeRTT,
		SuccessRate:              sr,
		Score:                    score,
		IsBroken:                 isBroken,
		CircuitState:             circuitState,
		CircuitCooldownRemaining: cooldownRem,
		LastFailure:              st.LastFailure,
		LastFailureReason:        st.LastFailureReason,
		TotalDials:               st.TotalDials,
		SuccessfulDials:          st.SuccessfulDials,
		ConsecutiveFailures:      st.ConsecutiveFailures,
		CircuitPenalty:           circuitPenalty,
		LastPassiveDial:          st.LastPassiveDial,
		IPv6Capability:           st.ipv6Cap,
		IPv6ProbedAt:             st.ipv6ProbedAt,
		UDPCapability:            effectiveUDPCapLocked(st, now),
		UDPProbedAt:              st.udpProbedAt,
		UDPExplicitUnsupported:   st.udpExplicitUnsupported,
	}
}

func effectiveUDPCapLocked(st *NodeStats, now time.Time) UDPCapability {
	if st == nil {
		return UDPUnknown
	}
	if st.udpCap == UDPUnsupported && !st.udpExplicitUnsupported && !st.udpProbedAt.IsZero() &&
		now.Sub(st.udpProbedAt) >= PassiveUDPBlackholeTTL {
		return UDPUnknown
	}
	return st.udpCap
}

// PeekBest predicts the best candidate node for targetHost without updating sticky affinity or taking a write lock.
func (t *Tracker) PeekBest(candidates []string, targetHost string) (string, QualityScore, bool) {
	if len(candidates) == 0 {
		return "", QualityScore{}, false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.peekBestLocked(candidates, targetHost)
}

func (t *Tracker) peekBestLocked(candidates []string, targetHost string) (string, QualityScore, bool) {
	root := ExtractRootDomain(targetHost)

	// Filter out completely broken candidates if there is at least one non-broken candidate
	healthy := make([]string, 0, len(candidates))
	for _, id := range candidates {
		sc := t.getScoreLocked(id)
		if !sc.IsBroken {
			healthy = append(healthy, id)
		}
	}
	pool := healthy
	if len(pool) == 0 {
		pool = candidates
	}

	// Filter by domain errors if possible
	if root != "" && len(pool) > 1 && t.domainErrors[root] != nil {
		var domainClean []string
		for _, id := range pool {
			if t.domainErrors[root][id] == 0 {
				domainClean = append(domainClean, id)
			}
		}
		if len(domainClean) > 0 {
			pool = domainClean
		}
	}

	// Check if current affinity node is available in pool
	currentAffinity := ""
	if root != "" {
		if aff, ok := t.affinity[root]; ok {
			for _, id := range pool {
				if id == aff {
					currentAffinity = aff
					break
				}
			}
		}
	}

	// Find the candidate with minimum score
	var bestID string
	var minScore float64 = -1
	var bestScore QualityScore
	for _, id := range pool {
		sc := t.getScoreLocked(id)
		if minScore < 0 || sc.Score < minScore {
			minScore = sc.Score
			bestID = id
			bestScore = sc
		}
	}

	if bestID == "" {
		return "", QualityScore{}, false
	}

	// If we have an existing healthy affinity node, check sticky hysteresis
	if currentAffinity != "" {
		currScore := t.getScoreLocked(currentAffinity)
		delta := currScore.Score - minScore
		deltaDur := time.Duration(delta) * time.Millisecond

		// In survival "比烂" mode (when all candidates in pool are broken / degraded):
		// 1. Strip the identical artificial circuit penalty (10000ms) so ratio reflects real network margin.
		// 2. Raise the switching threshold from 20% to 40% (ratio > 0.40) to suppress pointless thrashing.
		currBaseline := currScore.Score
		reqRatio := hysteresisRatioDelta
		if len(healthy) == 0 {
			reqRatio = 0.40
			currBaseline = currScore.Score - currScore.CircuitPenalty
			if currBaseline <= 0 {
				currBaseline = 1.0
			}
		}
		ratio := delta / currBaseline

		// Only switch if faster by > 30ms and > reqRatio
		if deltaDur > hysteresisRTTDelta && ratio > reqRatio {
			return bestID, bestScore, true
		}
		return currentAffinity, currScore, true
	}

	return bestID, bestScore, true
}

func (t *Tracker) SelectBest(candidates []string, targetHost string) (string, bool) {
	if len(candidates) == 0 {
		return "", false
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	chosenID, _, ok := t.peekBestLocked(candidates, targetHost)
	if !ok {
		return "", false
	}
	root := ExtractRootDomain(targetHost)
	if root != "" && chosenID != "" {
		t.affinity[root] = chosenID
	}
	return chosenID, true
}
