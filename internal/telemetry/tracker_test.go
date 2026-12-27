package telemetry

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Tests that EWMA RTT updates smoothly with alpha = 0.2 and penalizes consecutive failures.
func TestTracker_EWMAAndCircuitBreaker(t *testing.T) {
	tr := NewTracker()

	nodeA := "node-a"

	// Initial dial: 100ms
	tr.RecordDial(nodeA, "example.com", 100*time.Millisecond, nil)
	score1 := tr.GetScore(nodeA)
	if score1.EWMA != 100*time.Millisecond {
		t.Fatalf("expected initial EWMA = 100ms, got %v", score1.EWMA)
	}

	// Second dial: 50ms -> EWMA = 0.8 * 100ms + 0.2 * 50ms = 80ms + 10ms = 90ms
	tr.RecordDial(nodeA, "example.com", 50*time.Millisecond, nil)
	score2 := tr.GetScore(nodeA)
	if score2.EWMA != 90*time.Millisecond {
		t.Fatalf("expected EWMA = 90ms, got %v", score2.EWMA)
	}

	// 3 consecutive failures triggers circuit breaker
	testErr := errors.New("connection refused")
	tr.RecordDial(nodeA, "example.com", 0, testErr)
	tr.RecordDial(nodeA, "example.com", 0, testErr)
	if tr.IsBroken(nodeA) {
		t.Fatalf("expected nodeA not broken after 2 failures")
	}

	tr.RecordDial(nodeA, "example.com", 0, testErr)
	if !tr.IsBroken(nodeA) {
		t.Fatalf("expected nodeA broken after 3 consecutive failures")
	}
}

// Tests that candidate selection respects sticky hysteresis (>30ms and >20%) and domain affinity.
func TestTracker_AffinityAndStickySelection(t *testing.T) {
	tr := NewTracker()

	nodeA := "node-a"
	nodeB := "node-b"

	// nodeA has 100ms RTT, nodeB has 90ms RTT (diff is 10ms, < 30ms threshold)
	tr.RecordDial(nodeA, "api.openai.com", 100*time.Millisecond, nil)
	tr.RecordDial(nodeB, "api.openai.com", 90*time.Millisecond, nil)

	// Since nodeA is already affinity for openai.com, nodeB (90ms) is not >30ms faster, so keep nodeA
	best, ok := tr.SelectBest([]string{nodeA, nodeB}, "api.openai.com")
	if !ok || best != nodeA {
		t.Fatalf("expected sticky nodeA retained, got %v (ok=%v)", best, ok)
	}

	// If nodeB becomes significantly faster over consecutive requests (EWMA drops well below 70ms: diff > 30ms, ratio > 20%)
	tr.RecordDial(nodeB, "api.openai.com", 20*time.Millisecond, nil)
	tr.RecordDial(nodeB, "api.openai.com", 20*time.Millisecond, nil)
	tr.RecordDial(nodeB, "api.openai.com", 20*time.Millisecond, nil)
	best2, ok2 := tr.SelectBest([]string{nodeA, nodeB}, "api.openai.com")
	if !ok2 || best2 != nodeB {
		t.Fatalf("expected switch to nodeB, got %v", best2)
	}

	// If nodeB fails for openai.com, automatic escape failover back to nodeA
	tr.RecordDial(nodeB, "auth.openai.com", 0, errors.New("tls alert: blocked"))
	best3, ok3 := tr.SelectBest([]string{nodeA, nodeB}, "api.openai.com")
	if !ok3 || best3 != nodeA {
		t.Fatalf("expected failover to nodeA after nodeB domain failure, got %v", best3)
	}
}

// Tests that PeekBest predicts the best candidate without altering affinity state.
func TestTracker_PeekBestDoesNotMutateAffinity(t *testing.T) {
	tr := NewTracker()
	nodeA := "node-a"
	nodeB := "node-b"

	tr.RecordDial(nodeA, "github.com", 100*time.Millisecond, nil)
	tr.RecordDial(nodeB, "github.com", 30*time.Millisecond, nil)

	// PeekBest should recommend nodeB without establishing sticky affinity for nodeB
	best, sc, ok := tr.PeekBest([]string{nodeA, nodeB}, "github.com")
	if !ok || best != nodeB {
		t.Fatalf("expected PeekBest to return nodeB, got %v (ok=%v)", best, ok)
	}
	if sc.EWMA != 30*time.Millisecond {
		t.Fatalf("expected EWMA = 30ms, got %v", sc.EWMA)
	}

	// Internal affinity map should still be nodeA (from RecordDial), NOT overwritten by PeekBest
	tr.mu.RLock()
	aff := tr.affinity["github.com"]
	tr.mu.RUnlock()
	if aff != nodeA {
		t.Fatalf("expected affinity to remain node-a after PeekBest, got %v", aff)
	}

	// In contrast, SelectBest should commit the new affinity to nodeB
	bestSel, okSel := tr.SelectBest([]string{nodeA, nodeB}, "github.com")
	if !okSel || bestSel != nodeB {
		t.Fatalf("expected SelectBest to return nodeB, got %v", bestSel)
	}
	tr.mu.RLock()
	affAfterSelect := tr.affinity["github.com"]
	tr.mu.RUnlock()
	if affAfterSelect != nodeB {
		t.Fatalf("expected SelectBest to update affinity to node-b, got %v", affAfterSelect)
	}
}

// Regression test: sidecar loopback traffic passes rtt=0 to avoid displaying a misleading 1ms latency,
// and unsampled nodes return EWMA=0 instead of a fake 150ms while active probes populate EWMA.
func TestTracker_SidecarZeroRTTAndProbeRecording(t *testing.T) {
	tr := NewTracker()
	node := "sidecar-naive"

	// 1. Fresh unsampled node should report EWMA = 0 (so UI can show "awaiting sample")
	initScore := tr.GetScore(node)
	if initScore.EWMA != 0 {
		t.Fatalf("expected unsampled node EWMA = 0, got %v", initScore.EWMA)
	}

	// 2. Active probe records real internet latency (e.g. 80ms)
	tr.RecordProbe(node, 80*time.Millisecond)
	probeScore := tr.GetScore(node)
	if probeScore.EWMA != 80*time.Millisecond {
		t.Fatalf("expected EWMA after probe = 80ms, got %v", probeScore.EWMA)
	}

	// 3. Sidecar loopback dial passes rtt = 0; should increment TotalDials & affinity without polluting EWMA
	tr.RecordDial(node, "chatgpt.com", 0, nil)
	afterDialScore := tr.GetScore(node)
	if afterDialScore.EWMA != 80*time.Millisecond {
		t.Fatalf("expected EWMA to remain 80ms after rtt=0 dial, got %v", afterDialScore.EWMA)
	}
	tr.mu.RLock()
	aff := tr.affinity["chatgpt.com"]
	tr.mu.RUnlock()
	if aff != node {
		t.Fatalf("expected domain affinity recorded for chatgpt.com, got %v", aff)
	}
}

// Tests that QualityScore exports detailed telemetry metrics: SuccessRate, Dials, ConsecutiveFailures, and Penalty.
func TestTracker_QualityScoreDetailedMetrics(t *testing.T) {
	tr := NewTracker()
	node := "test-node-telemetry"

	// 1. Unsampled node
	sc0 := tr.GetScore(node)
	if sc0.TotalDials != 0 || sc0.SuccessfulDials != 0 || sc0.ConsecutiveFailures != 0 || sc0.CircuitPenalty != 0 {
		t.Fatalf("expected zeroed initial telemetry stats, got %+v", sc0)
	}

	// 2. 1 success + 1 failure
	tr.RecordDial(node, "site1.com", 50*time.Millisecond, nil)
	tr.RecordDial(node, "site2.com", 0, errors.New("timeout"))
	sc1 := tr.GetScore(node)
	if sc1.TotalDials != 2 || sc1.SuccessfulDials != 1 {
		t.Fatalf("expected 2 total dials and 1 success, got %d and %d", sc1.TotalDials, sc1.SuccessfulDials)
	}
	if sc1.SuccessRate != 0.5 {
		t.Fatalf("expected 0.5 success rate, got %v", sc1.SuccessRate)
	}
	if sc1.ConsecutiveFailures != 1 {
		t.Fatalf("expected 1 consecutive failure, got %d", sc1.ConsecutiveFailures)
	}

	// 3. 2 more failures to trip circuit breaker (threshold = 3)
	tr.RecordDial(node, "site3.com", 0, errors.New("timeout"))
	tr.RecordDial(node, "site4.com", 0, errors.New("timeout"))
	sc2 := tr.GetScore(node)
	if !sc2.IsBroken {
		t.Fatalf("expected node to be broken after 3 consecutive failures")
	}
	if sc2.CircuitPenalty != 10000.0 {
		t.Fatalf("expected 10000.0 penalty, got %v", sc2.CircuitPenalty)
	}
	if sc2.Score < 10000.0 {
		t.Fatalf("expected score > 10000 with circuit penalty, got %v", sc2.Score)
	}
}

// Regression test: active probe failures must reduce SuccessRate, increase routing Score via EWMA/SR^2
// without corrupting EWMA with fake timeout values, and trip the circuit breaker after 3 consecutive failures.
func TestTracker_ProbeFailureUpdatesSuccessRateAndCircuitBreaker(t *testing.T) {
	tr := NewTracker()
	node := "sidecar-naive"

	// 1. Initial successful probe at 100ms -> 1/1 (100% success rate), EWMA = 100ms, Score = 100
	tr.RecordProbe(node, 100*time.Millisecond)
	sc1 := tr.GetScore(node)
	if sc1.EWMA != 100*time.Millisecond || sc1.SuccessRate != 1.0 || sc1.TotalDials != 1 || sc1.SuccessfulDials != 1 {
		t.Fatalf("unexpected score after initial probe: %+v", sc1)
	}

	// 2. Active probe fails (e.g. context deadline exceeded) -> 1/2 (50% success rate), EWMA stays 100ms, Score = 100 / 0.25 = 400
	tr.RecordProbeFailure(node)
	sc2 := tr.GetScore(node)
	if sc2.EWMA != 100*time.Millisecond {
		t.Fatalf("expected EWMA to remain 100ms after probe failure, got %v", sc2.EWMA)
	}
	if sc2.SuccessRate != 0.5 || sc2.TotalDials != 2 || sc2.SuccessfulDials != 1 || sc2.ConsecutiveFailures != 1 {
		t.Fatalf("expected 50%% success rate (1/2) and 1 consecutive failure, got %+v", sc2)
	}
	if sc2.Score != 400.0 {
		t.Fatalf("expected Score = 400.0 (100 / 0.5^2), got %v", sc2.Score)
	}

	// 3. Two more consecutive probe failures trip the circuit breaker
	tr.RecordProbeFailure(node)
	tr.RecordProbeFailure(node)
	sc3 := tr.GetScore(node)
	if !sc3.IsBroken || sc3.ConsecutiveFailures != 3 || sc3.CircuitPenalty != 10000.0 {
		t.Fatalf("expected circuit breaker tripped after 3 probe failures, got %+v", sc3)
	}

	// 4. Subsequent successful probe recovers from circuit breaker
	tr.RecordProbe(node, 100*time.Millisecond)
	sc4 := tr.GetScore(node)
	if sc4.IsBroken || sc4.ConsecutiveFailures != 0 {
		t.Fatalf("expected probe success to clear consecutive failures and circuit breaker, got %+v", sc4)
	}
}

// Tests that the 50-sample sliding window evicts old history so sudden packet loss is not diluted by past successes.
func TestTracker_SlidingWindowEvictsHistoricalSamples(t *testing.T) {
	tr := NewTracker()
	node := "node-window"

	// 1. 100 historical successful dials
	for i := 0; i < 100; i++ {
		tr.RecordDial(node, "example.com", 80*time.Millisecond, nil)
	}
	scBefore := tr.GetScore(node)
	if scBefore.TotalDials != recentWindowSize || scBefore.SuccessfulDials != recentWindowSize || scBefore.SuccessRate != 1.0 {
		t.Fatalf("expected full window 50/50 (100%%), got %+v", scBefore)
	}

	// 2. Sudden 50% packet loss over the next 50 requests (alternating success and failure)
	for i := 0; i < recentWindowSize; i++ {
		if i%2 == 0 {
			tr.RecordDial(node, "example.com", 80*time.Millisecond, nil)
		} else {
			tr.RecordDial(node, "example.com", 0, errors.New("i/o timeout"))
		}
	}
	scAfter := tr.GetScore(node)
	if scAfter.TotalDials != recentWindowSize || scAfter.SuccessfulDials != 25 || scAfter.SuccessRate != 0.5 {
		t.Fatalf("expected sliding window to reflect 50%% recent success rate (25/50), got %+v", scAfter)
	}
	if !scAfter.IsBroken {
		t.Fatalf("expected high packet loss (50%% < 60%% threshold) to trip circuit breaker, got %+v", scAfter)
	}
}

// Tests that severe RTO retransmission stalls (RTT >= 3000ms) count as packet-loss degradation, do not reset
// ConsecutiveFailures, and trip the circuit breaker under intermittent high packet loss even when lucky packets slip through.
func TestTracker_HighPacketLossAndSevereRTOStallCircuitBreaker(t *testing.T) {
	tr := NewTracker()
	node := "node-lossy"

	// 1. 1 timeout failure -> ConsecutiveFailures = 1
	tr.RecordDial(node, "site1.com", 0, errors.New("timeout"))
	// 2. 1 severe RTO stall (4200ms >= 3000ms) -> updates EWMA, counts as degraded (0/2), increments ConsecutiveFailures to 2
	tr.RecordDial(node, "site2.com", 4200*time.Millisecond, nil)
	sc1 := tr.GetScore(node)
	if sc1.EWMA != 4200*time.Millisecond {
		t.Fatalf("expected EWMA = 4200ms from stalled packet, got %v", sc1.EWMA)
	}
	if sc1.SuccessfulDials != 0 || sc1.TotalDials != 2 || sc1.ConsecutiveFailures != 2 {
		t.Fatalf("expected stalled packet not to increment SuccessfulDials and to increment ConsecutiveFailures=2, got %+v", sc1)
	}

	// 3. One lucky fast packet (120ms) slips through -> resets ConsecutiveFailures to 0, window is now 1/3
	tr.RecordDial(node, "site3.com", 120*time.Millisecond, nil)
	// 4. Another timeout and another RTO stall -> window has 5 samples: only 1 healthy out of 5 (20% < 60%)
	tr.RecordDial(node, "site4.com", 0, errors.New("timeout"))
	tr.RecordDial(node, "site5.com", 3500*time.Millisecond, nil)

	sc2 := tr.GetScore(node)
	if sc2.TotalDials != 5 || sc2.SuccessfulDials != 1 || sc2.SuccessRate != 0.2 {
		t.Fatalf("expected 1/5 (20%%) healthy rate, got %+v", sc2)
	}
	if !sc2.IsBroken || sc2.CircuitPenalty != 10000.0 {
		t.Fatalf("expected high packet-loss circuit breaker tripped at 20%% success rate even with ConsecutiveFailures=%d, got %+v", sc2.ConsecutiveFailures, sc2)
	}

	// 5. A single lucky passive packet while SR is still < 60% (2/6 = 33.3%) must NOT prematurely clear the high-loss breaker
	tr.RecordDial(node, "site6.com", 100*time.Millisecond, nil)
	if !tr.IsBroken(node) {
		t.Fatalf("expected single lucky packet not to clear high-loss circuit breaker while SR=33.3%%")
	}

	// 6. Three consecutive healthy packets (ConsecutiveSuccesses >= 3) prove the link has recovered and clear the breaker
	tr.RecordDial(node, "site7.com", 100*time.Millisecond, nil)
	tr.RecordDial(node, "site8.com", 100*time.Millisecond, nil)
	if tr.IsBroken(node) {
		t.Fatalf("expected 3 consecutive healthy responses to recover from high-loss circuit breaker")
	}

	// 7. After recovery, a single isolated failure must NOT immediately re-trip the high-loss breaker from old window debt
	tr.RecordDial(node, "site9.com", 0, errors.New("single transient blip"))
	if tr.IsBroken(node) {
		t.Fatalf("expected single isolated failure after recovery not to re-trip breaker on old window debt")
	}

	// 8. ResetNode clears all node stats, domain errors, and sticky affinity on service restart
	tr.ResetNode(node)
	scReset := tr.GetScore(node)
	if scReset.TotalDials != 0 || scReset.EWMA != 0 || scReset.IsBroken {
		t.Fatalf("expected clean state after ResetNode, got %+v", scReset)
	}
}

// Tests that active probe RTT sets the physical floor and executes an instant one-vote veto,
// while letting genuine trans-oceanic business latency dictate selection without artificial truncation.
func TestTracker_ActiveProbeBaselineAnchoring(t *testing.T) {
	tr := NewTracker()
	node := "node-anchor"

	// 1. Hong Kong node: local Anycast Google 204 probe is 35ms
	tr.RecordProbe(node, 35*time.Millisecond)
	sc1 := tr.GetScore(node)
	if sc1.EWMA != 35*time.Millisecond || sc1.ProbeRTT != 35*time.Millisecond {
		t.Fatalf("expected initial probe baseline 35ms, got EWMA=%v", sc1.EWMA)
	}

	// 2. Real user visits South America or US West origin: physical trans-oceanic latency is 180ms
	// max(180ms, 35ms) = 180ms. The genuine distance is respected without being crushed by magic numbers.
	tr.RecordDial(node, "south-america.org", 180*time.Millisecond, nil)
	sc2 := tr.GetScore(node)
	if sc2.PassiveEWMA != 180*time.Millisecond {
		t.Fatalf("expected PassiveEWMA = 180ms, got %v", sc2.PassiveEWMA)
	}
	if sc2.EWMA != 180*time.Millisecond {
		t.Fatalf("expected pure max EWMA = 180ms, got %v", sc2.EWMA)
	}

	// 3. Probe degradation (e.g. 1199ms in screenshot):
	// Instantly executes one-vote veto: max(180ms, 1199ms) = 1199ms!
	tr.RecordProbe(node, 1199*time.Millisecond)
	sc3 := tr.GetScore(node)
	if sc3.EWMA != 1199*time.Millisecond {
		t.Fatalf("expected one-vote veto to take probe 1199ms, got %v", sc3.EWMA)
	}
}

// Tests that client-side cancellation (e.g. user refreshed or closed tab)
// is completely ignored: no penalty, no dials counted, no domain error pollution.
func TestTracker_ClientCancellationIgnored(t *testing.T) {
	tr := NewTracker()
	node := "node-client-cancel"

	// Initial healthy dial: 100ms
	tr.RecordDial(node, "example.com", 100*time.Millisecond, nil)
	scInitial := tr.GetScore(node)
	if scInitial.TotalDials != 1 || scInitial.SuccessfulDials != 1 {
		t.Fatalf("expected 1/1 dials initially, got %+v", scInitial)
	}

	// User mashes F5 (refresh) or rapidly switches tabs, producing 10 context.Canceled errors
	for i := 0; i < 10; i++ {
		tr.RecordDial(node, "example.com", 0, context.Canceled)
	}

	scAfter := tr.GetScore(node)
	// Stats must be completely untouched:
	if scAfter.TotalDials != 1 || scAfter.SuccessfulDials != 1 {
		t.Fatalf("expected total dials untouched after client cancellations, got %d/%d", scAfter.SuccessfulDials, scAfter.TotalDials)
	}
	if scAfter.ConsecutiveFailures != 0 {
		t.Fatalf("expected 0 consecutive failures after client cancellations, got %d", scAfter.ConsecutiveFailures)
	}
	if scAfter.IsBroken {
		t.Fatalf("expected node not broken by client cancellations")
	}

	// Must NOT record in domain errors
	tr.mu.RLock()
	domainErrs := tr.domainErrors["example.com"][node]
	tr.mu.RUnlock()
	if domainErrs != 0 {
		t.Fatalf("expected 0 domain errors for client cancellations, got %d", domainErrs)
	}
}

// Tests that destination site faults (e.g. expired TLS certificate or site refusal)
// do not penalize node's global success rate or trigger circuit breaker.
func TestTracker_SiteFaultIsolationDoesNotTripCircuit(t *testing.T) {
	tr := NewTracker()
	node := "node-sitefault"

	// Initial healthy dial: 100ms
	tr.RecordDial(node, "good.com", 100*time.Millisecond, nil)
	scInitial := tr.GetScore(node)
	if scInitial.TotalDials != 1 || scInitial.SuccessfulDials != 1 {
		t.Fatalf("expected 1/1 dials initially, got %+v", scInitial)
	}

	// 3 consecutive failures caused by a broken target website's TLS certificate
	certErr := errors.New("remote error: tls: bad certificate (x509: certificate signed by unknown authority)")
	for i := 0; i < 3; i++ {
		tr.RecordDial(node, "broken-cert.com", 0, certErr)
	}

	scAfter := tr.GetScore(node)
	// Global stats must NOT be penalized:
	if scAfter.ConsecutiveFailures != 0 {
		t.Fatalf("expected 0 consecutive failures for site faults, got %d", scAfter.ConsecutiveFailures)
	}
	if scAfter.IsBroken {
		t.Fatalf("expected node NOT broken by remote site faults")
	}
	if scAfter.TotalDials != 1 || scAfter.SuccessfulDials != 1 {
		t.Fatalf("expected total dials unchanged by isolated site faults, got %d/%d", scAfter.SuccessfulDials, scAfter.TotalDials)
	}

	// But broken-cert.com must still be recorded in domain errors to evict affinity
	tr.mu.RLock()
	errCount := tr.domainErrors["broken-cert.com"][node]
	tr.mu.RUnlock()
	if errCount != 3 {
		t.Fatalf("expected 3 domain errors recorded for broken-cert.com, got %d", errCount)
	}
}

// Tests that single slow cold-site (e.g. 3500ms stall on same root domain)
// isolates penalty to domain level and does NOT penalize node's global consecutive failures or trip circuit breaker.
func TestTracker_SingleSlowDomainIsolationDoesNotTripNode(t *testing.T) {
	tr := NewTracker()
	node := "node-stable"

	// Initial healthy dial: 100ms
	tr.RecordDial(node, "healthy.com", 100*time.Millisecond, nil)

	// User opens a very slow cold forum: 5 concurrent requests all take 3500ms
	for i := 0; i < 5; i++ {
		tr.RecordDial(node, "slow-cold-site.org", 3500*time.Millisecond, nil)
	}

	sc := tr.GetScore(node)
	if sc.ConsecutiveFailures != 0 {
		t.Fatalf("expected 0 consecutive failures for isolated single slow root domain, got %d", sc.ConsecutiveFailures)
	}
	if sc.IsBroken {
		t.Fatalf("expected node NOT broken by single slow cold site")
	}
}

// Tests that when multiple distinct root domains stall within correlation window (5s),
// the system breaks through probe time-lag blindness and trips circuit breaker.
func TestTracker_MultiDomainCorrelationBreaksProbeLagBlindness(t *testing.T) {
	tr := NewTracker()
	node := "node-qos-stall"

	// Initial healthy probe: 100ms
	tr.RecordProbe(node, 100*time.Millisecond)

	// Suddenly node gets throttled/QoS blocked: 2 different domains stall in rapid succession
	tr.RecordDial(node, "site-a.com", 3500*time.Millisecond, nil)
	tr.RecordDial(node, "site-b.com", 3500*time.Millisecond, nil)

	sc := tr.GetScore(node)
	if sc.ConsecutiveFailures < 1 {
		t.Fatalf("expected multi-domain stall to increment consecutive failures, got %d", sc.ConsecutiveFailures)
	}
}

// Tests that when all candidate nodes stall on the same slow forum ("全池皆慢"),
// affinity eviction stops to preserve session IP stickiness and prevent login dropouts.
func TestTracker_AllNodesSlowStopsAffinityEviction(t *testing.T) {
	tr := NewTracker()
	nodeA := "node-a"
	nodeB := "node-b"
	root := "slow-forum.com"

	// 1. Initially assign affinity to nodeA
	_, _ = tr.SelectBest([]string{nodeA, nodeB}, root)
	tr.mu.RLock()
	aff1 := tr.affinity[root]
	tr.mu.RUnlock()
	if aff1 != nodeA {
		t.Fatalf("expected initial affinity to node-a, got %v", aff1)
	}

	// 2. First failure on nodeA: evicts affinity so domain can try nodeB
	tr.RecordDial(nodeA, root, 3500*time.Millisecond, nil)
	tr.mu.RLock()
	_, ok := tr.affinity[root]
	tr.mu.RUnlock()
	if ok {
		t.Fatalf("expected affinity evicted on first failure to test alternative node")
	}

	// 3. User switches to nodeB and establishes affinity to nodeB
	_, _ = tr.SelectBest([]string{nodeB}, root)

	// 4. Second failure on nodeB ("全池皆慢"): domain now has failed on both nodeA and nodeB
	// Must NOT evict affinity anymore to preserve session IP stickiness!
	tr.RecordDial(nodeB, root, 3500*time.Millisecond, nil)
	tr.mu.RLock()
	aff2, ok2 := tr.affinity[root]
	tr.mu.RUnlock()
	if !ok2 || aff2 != nodeB {
		t.Fatalf("expected affinity to stay sticky on node-b after all nodes slow, got %v (ok=%v)", aff2, ok2)
	}
}

// Tests that probe jitter spikes (e.g. 1600ms packet loss spike among 180ms samples)
// strip the single-domain isolation immunity and penalize the node.
func TestTracker_ProbeJitterSpikeStripsSingleDomainImmunity(t *testing.T) {
	tr := NewTracker()
	node := "node-jitter"

	// 5 probes: 180ms, 190ms, 1600ms (spike), 185ms, 190ms
	tr.RecordProbe(node, 180*time.Millisecond)
	tr.RecordProbe(node, 190*time.Millisecond)
	tr.RecordProbe(node, 1600*time.Millisecond)
	tr.RecordProbe(node, 185*time.Millisecond)
	tr.RecordProbe(node, 190*time.Millisecond)

	sc := tr.GetScore(node)
	if sc.ProbeRTT != 190*time.Millisecond {
		t.Fatalf("expected latest probe to report 190ms, got %v", sc.ProbeRTT)
	}
	if sc.MaxProbeRTT != 1600*time.Millisecond {
		t.Fatalf("expected MaxProbeRTT = 1600ms, got %v", sc.MaxProbeRTT)
	}

	// Now a single domain stalls at 3500ms
	// Because of the recent 1600ms jitter spike, single-domain immunity is stripped!
	tr.RecordDial(node, "single-site.com", 3500*time.Millisecond, nil)

	scAfter := tr.GetScore(node)
	if scAfter.ConsecutiveFailures != 1 {
		t.Fatalf("expected jitter spike to strip immunity and increment consecutive failures=1, got %d", scAfter.ConsecutiveFailures)
	}
}

// Tests that in survival mode (all candidates broken/degraded),
// switching hysteresis threshold is raised to 40% to suppress pointless thrashing.
func TestTracker_AllNodesDegradedSurvivalHysteresis(t *testing.T) {
	tr := NewTracker()
	nodeA := "node-a"
	nodeB := "node-b"
	root := "work-app.com"

	// Trip both nodes into circuit breaker (both broken)
	for i := 0; i < 3; i++ {
		tr.RecordDial(nodeA, "dummy.com", 0, errors.New("timeout"))
		tr.RecordDial(nodeB, "dummy.com", 0, errors.New("timeout"))
	}
	if !tr.IsBroken(nodeA) || !tr.IsBroken(nodeB) {
		t.Fatalf("expected both nodes broken")
	}

	// Establish affinity to nodeA
	tr.mu.Lock()
	tr.affinity[root] = nodeA
	// Set nodeA EWMA = 400ms, nodeB EWMA = 310ms (nodeB is ~22.5% faster, < 40% survival threshold)
	tr.nodes[nodeA].EWMA = 400 * time.Millisecond
	tr.nodes[nodeB].EWMA = 310 * time.Millisecond
	tr.mu.Unlock()

	// In survival mode, 22.5% advantage should NOT switch
	best1, _ := tr.SelectBest([]string{nodeA, nodeB}, root)
	if best1 != nodeA {
		t.Fatalf("expected survival mode to suppress switch for 22.5%% margin, retained %v", best1)
	}

	// If nodeB becomes 50% faster (e.g. 200ms vs 400ms > 40%), it should switch
	tr.mu.Lock()
	tr.nodes[nodeB].EWMA = 200 * time.Millisecond
	tr.mu.Unlock()

	best2, _ := tr.SelectBest([]string{nodeA, nodeB}, root)
	if best2 != nodeB {
		t.Fatalf("expected survival mode to switch when margin exceeds 40%%, got %v", best2)
	}
}

// Tests that idle nodes with stale high-latency passive EWMA decay towards healthy probe RTT.
func TestTracker_IdleNodePassiveEWMADecay(t *testing.T) {
	tr := NewTracker()
	node := "node-decay"

	// 1. Node previously served trans-oceanic requests, building up a 600ms passive EWMA
	tr.RecordDial(node, "south-america.org", 600*time.Millisecond, nil)
	sc1 := tr.GetScore(node)
	if sc1.PassiveEWMA != 600*time.Millisecond || sc1.EWMA != 600*time.Millisecond {
		t.Fatalf("expected initial passive EWMA = 600ms, got %v", sc1.EWMA)
	}

	// 2. Active business traffic (< 60s ago): probe must NOT decay passive EWMA
	tr.RecordProbe(node, 30*time.Millisecond)
	scActive := tr.GetScore(node)
	if scActive.PassiveEWMA != 600*time.Millisecond {
		t.Fatalf("expected active business traffic to preserve 600ms passive EWMA, got %v", scActive.PassiveEWMA)
	}

	// 3. Node enters idle standby (e.g. 5 minutes without passive traffic)
	tr.mu.Lock()
	tr.nodes[node].LastPassiveDial = time.Now().Add(-5 * time.Minute)
	tr.mu.Unlock()

	// 4. Healthy probe arrives (30ms): passive EWMA decays towards probe baseline
	tr.RecordProbe(node, 30*time.Millisecond)
	scDecayed1 := tr.GetScore(node)
	if scDecayed1.PassiveEWMA >= 600*time.Millisecond {
		t.Fatalf("expected idle probe to decay passive EWMA, still %v", scDecayed1.PassiveEWMA)
	}
	if scDecayed1.PassiveEWMA > 350*time.Millisecond {
		t.Fatalf("expected passive EWMA to decay by ~50%%, got %v", scDecayed1.PassiveEWMA)
	}
	if scDecayed1.EWMA != scDecayed1.PassiveEWMA {
		t.Fatalf("expected effective EWMA to reflect decayed passive EWMA, got %v", scDecayed1.EWMA)
	}

	// 5. Subsequent probe after further idle time (15 mins total) converges close to probe RTT
	tr.mu.Lock()
	tr.nodes[node].LastPassiveDial = time.Now().Add(-15 * time.Minute)
	tr.mu.Unlock()

	tr.RecordProbe(node, 30*time.Millisecond)
	scDecayed2 := tr.GetScore(node)
	if scDecayed2.PassiveEWMA > 100*time.Millisecond {
		t.Fatalf("expected passive EWMA after extended idle to converge towards 30ms, got %v", scDecayed2.PassiveEWMA)
	}
}

// Tests that healthy active probes on idle nodes fast-wash historical failures in the sliding window.
func TestTracker_IdleNodeFastWashHistoricalFailures(t *testing.T) {
	tr := NewTracker()
	node := "node-wash"

	// 1. Produce 5 consecutive failures
	for i := 0; i < 5; i++ {
		tr.RecordDial(node, "flaky.com", 0, errors.New("timeout"))
	}
	scInitial := tr.GetScore(node)
	if scInitial.TotalDials != 5 || scInitial.SuccessfulDials != 0 {
		t.Fatalf("expected 0/5 successful dials initially, got %+v", scInitial)
	}

	// 2. Active business traffic (< 60s ago): healthy probe only pushes 1 sample, no fast-wash
	tr.RecordProbe(node, 50*time.Millisecond)
	scActive := tr.GetScore(node)
	// 5 failures + 1 probe success = 6 dials, 1 success
	if scActive.TotalDials != 6 || scActive.SuccessfulDials != 1 {
		t.Fatalf("expected active probe to only record 1 success without fast-wash, got %d/%d",
			scActive.SuccessfulDials, scActive.TotalDials)
	}

	// 3. Mark node as idle (5 minutes ago)
	tr.mu.Lock()
	tr.nodes[node].LastPassiveDial = time.Now().Add(-5 * time.Minute)
	tr.mu.Unlock()

	// 4. An UNHEALTHY probe (e.g. 500ms > 300ms) should NOT trigger fast-wash
	tr.RecordProbe(node, 500*time.Millisecond)
	scUnhealthy := tr.GetScore(node)
	// Pushes 1 probe success (now 7 dials, 2 successes), 0 washed
	if scUnhealthy.SuccessfulDials != 2 {
		t.Fatalf("expected unhealthy probe to not fast-wash, got %d successes", scUnhealthy.SuccessfulDials)
	}

	// 5. A genuinely HEALTHY probe (50ms <= 300ms) on idle node triggers fast-wash of up to 2 historical failures
	tr.RecordProbe(node, 50*time.Millisecond)
	scHealthy := tr.GetScore(node)
	// 1 success from probe sample + 2 failures washed to success = 3 additional successes (total 2 + 3 = 5 successes out of 8)
	if scHealthy.SuccessfulDials != 5 {
		t.Fatalf("expected healthy idle probe to wash 2 failures + 1 sample, got %d successes out of %d",
			scHealthy.SuccessfulDials, scHealthy.TotalDials)
	}

	// 6. Another healthy idle probe washes 2 more failures (total 4 washed, 1 remaining)
	tr.RecordProbe(node, 50*time.Millisecond)
	scWash2 := tr.GetScore(node)
	if scWash2.SuccessfulDials != 8 || scWash2.TotalDials != 9 {
		t.Fatalf("expected second healthy idle probe to reach 8/9, got %d/%d",
			scWash2.SuccessfulDials, scWash2.TotalDials)
	}

	// 7. Third healthy idle probe washes the last failure -> 100% full recovery
	tr.RecordProbe(node, 50*time.Millisecond)
	scRecovered := tr.GetScore(node)
	if scRecovered.SuccessfulDials != scRecovered.TotalDials || scRecovered.TotalDials != 10 {
		t.Fatalf("expected full recovery after third healthy idle probe, got %d/%d",
			scRecovered.SuccessfulDials, scRecovered.TotalDials)
	}
}

// Tests that the configurable active probe interval proportionally scales the idle passive decay rate.
func TestTracker_ConfigurableProbeIntervalAffectsDecay(t *testing.T) {
	tr1 := NewTracker()
	tr1.SetProbeInterval(1 * time.Minute)
	if tr1.ProbeInterval() != 1*time.Minute {
		t.Fatalf("expected ProbeInterval = 1m, got %v", tr1.ProbeInterval())
	}

	tr5 := NewTracker()
	tr5.SetProbeInterval(10 * time.Minute)

	node := "node-interval-test"
	tr1.RecordDial(node, "target.com", 500*time.Millisecond, nil)
	tr5.RecordDial(node, "target.com", 500*time.Millisecond, nil)

	// Simulate both nodes being idle for 2 minutes
	idleTime := time.Now().Add(-2 * time.Minute)
	tr1.mu.Lock()
	tr1.nodes[node].LastPassiveDial = idleTime
	tr1.mu.Unlock()

	tr5.mu.Lock()
	tr5.nodes[node].LastPassiveDial = idleTime
	tr5.mu.Unlock()

	// Probe both with 50ms
	tr1.RecordProbe(node, 50*time.Millisecond)
	tr5.RecordProbe(node, 50*time.Millisecond)

	sc1 := tr1.GetScore(node)
	sc5 := tr5.GetScore(node)

	// For tr1 (1m interval), 2 minutes is 2 probe intervals -> decayRatio = 75%
	// For tr5 (10m interval), 2 minutes is 0.2 probe intervals -> decayRatio = 50%
	if sc1.PassiveEWMA >= sc5.PassiveEWMA {
		t.Fatalf("expected 1m probe interval to decay faster than 10m interval, got tr1=%v, tr5=%v",
			sc1.PassiveEWMA, sc5.PassiveEWMA)
	}
}

// Regression: three-state circuit lifecycle (Closed -> Open -> HalfOpen -> Closed),
// exponential backoff on Half-Open failure, strict 3-success passive recovery (without
// TotalDials < 5 or SR >= 0.60 bypass), and survival-mode failures not stalling cooldown.
func TestTracker_ThreeStateCircuitLifecycleAndBackoff(t *testing.T) {
	now := time.Unix(1700000000, 0)
	tr := NewTracker()
	tr.nowFn = func() time.Time { return now }
	tr.SetActiveRecoveryProbe(true)

	var events []bool
	tr.SetOnHealthChange(func(nodeID string, recovered bool) {
		events = append(events, recovered)
	})

	node := "node-3state"
	// 1. Low-sample trip (0/3, TotalDials = 3 < 5) -> enters CircuitOpen for 60s
	for i := 0; i < 3; i++ {
		tr.RecordDial(node, "a.com", 0, errors.New("dial timeout"))
	}
	scOpen := tr.GetScore(node)
	if scOpen.CircuitState != CircuitOpen || !scOpen.IsBroken || scOpen.CircuitCooldownRemaining != 60*time.Second {
		t.Fatalf("expected CircuitOpen with 60s cooldown, got %+v", scOpen)
	}
	if scOpen.LastFailureReason != "dial timeout" {
		t.Fatalf("expected LastFailureReason='dial timeout', got %q", scOpen.LastFailureReason)
	}

	// 2. Survival-mode failures while already CircuitOpen must NOT push cooldown expiration forward
	now = now.Add(30 * time.Second)
	tr.RecordDial(node, "b.com", 0, errors.New("still down"))
	scMid := tr.GetScore(node)
	if scMid.CircuitState != CircuitOpen || scMid.CircuitCooldownRemaining != 30*time.Second {
		t.Fatalf("expected cooldown remaining 30s without timer reset, got %+v", scMid)
	}

	// 3. Single passive success while Open must NOT prematurely clear circuit (even when TotalDials < 5)
	tr.RecordDial(node, "c.com", 50*time.Millisecond, nil)
	if scAfter1 := tr.GetScore(node); scAfter1.CircuitState != CircuitOpen || !scAfter1.IsBroken {
		t.Fatalf("expected 1 lucky success not to clear circuit when TotalDials < 5, got %+v", scAfter1)
	}

	// 4. Advance past 60s cooldown -> enters CircuitHalfOpen (IsBroken=true when activeRecoveryProbe=true)
	now = now.Add(31 * time.Second)
	scHalfActive := tr.GetScore(node)
	if scHalfActive.CircuitState != CircuitHalfOpen || !scHalfActive.IsBroken {
		t.Fatalf("expected CircuitHalfOpen with IsBroken=true under activeRecoveryProbe, got %+v", scHalfActive)
	}

	// When activeRecoveryProbe=false (passive half-open mode), IsBroken=false admits trial while CircuitState stays HalfOpen
	tr.SetActiveRecoveryProbe(false)
	scHalfPassive := tr.GetScore(node)
	if scHalfPassive.CircuitState != CircuitHalfOpen || scHalfPassive.IsBroken {
		t.Fatalf("expected CircuitHalfOpen with IsBroken=false under passive mode, got %+v", scHalfPassive)
	}
	tr.SetActiveRecoveryProbe(true)

	// 5. A single failure in HalfOpen immediately re-trips to CircuitOpen with 120s backoff
	tr.RecordDial(node, "d.com", 0, errors.New("half-open fail"))
	scBackoff := tr.GetScore(node)
	if scBackoff.CircuitState != CircuitOpen || !scBackoff.IsBroken || scBackoff.CircuitCooldownRemaining != 120*time.Second {
		t.Fatalf("expected HalfOpen failure to immediately re-trip with 120s backoff, got %+v", scBackoff)
	}

	// 6. Advance 120s to HalfOpen, then require 3 consecutive passive successes to close circuit
	now = now.Add(120 * time.Second)
	tr.RecordDial(node, "ok1.com", 40*time.Millisecond, nil)
	tr.RecordDial(node, "ok2.com", 40*time.Millisecond, nil)
	if sc2 := tr.GetScore(node); sc2.CircuitState != CircuitHalfOpen {
		t.Fatalf("expected 2 consecutive successes to remain HalfOpen until target=3, got %+v", sc2)
	}
	tr.RecordDial(node, "ok3.com", 40*time.Millisecond, nil)
	scClosed := tr.GetScore(node)
	if scClosed.CircuitState != CircuitClosed || scClosed.IsBroken || scClosed.LastFailureReason != "" {
		t.Fatalf("expected 3 consecutive successes to close circuit cleanly, got %+v", scClosed)
	}

	// 7. Also verify high-SR previously healthy node (47/50, 3 failures -> 94% SR) cannot recover on 1 dial
	healthyNode := "node-high-sr"
	for i := 0; i < 47; i++ {
		tr.RecordDial(healthyNode, "good.com", 40*time.Millisecond, nil)
	}
	for i := 0; i < 3; i++ {
		tr.RecordDial(healthyNode, "bad.com", 0, errors.New("sudden outage"))
	}
	if !tr.IsBroken(healthyNode) {
		t.Fatalf("expected high-SR node to trip after 3 consecutive failures")
	}
	tr.RecordDial(healthyNode, "lucky.com", 40*time.Millisecond, nil)
	if !tr.IsBroken(healthyNode) {
		t.Fatalf("expected 1 lucky dial NOT to clear circuit even though sliding window SR >= 60%%")
	}
	if len(events) < 2 || events[len(events)-1] != false {
		t.Fatalf("expected health change notifications, got %v", events)
	}
}

// Regression: healthy active probes (e.g. cp.cloudflare.com) must NOT wipe domain-level
// failure isolation for blocked domains like openai.com.
func TestTracker_RecordProbePreservesDomainErrors(t *testing.T) {
	tr := NewTracker()
	nodeA := "node-a"
	nodeB := "node-b"

	tr.RecordDial(nodeA, "openai.com", 0, errors.New("tls reset"))
	tr.RecordDial(nodeB, "openai.com", 80*time.Millisecond, nil)

	// Periodic active probe succeeds on nodeA
	tr.RecordProbe(nodeA, 30*time.Millisecond)

	tr.mu.RLock()
	errCount := tr.domainErrors["openai.com"][nodeA]
	tr.mu.RUnlock()
	if errCount == 0 {
		t.Fatalf("expected RecordProbe to preserve domain-level failure record for openai.com on nodeA")
	}
}

// Regression: RecordStall must not write fake 3000ms samples into probeHistory (MaxProbeRTT),
// and single-domain stalls must not charge global failures.
func TestTracker_RecordStallDoesNotPolluteProbeHistory(t *testing.T) {
	tr := NewTracker()
	node := "node-stall"

	if penalized := tr.RecordStall(node, "cold-site.org"); penalized {
		t.Fatalf("expected single-domain stall not to charge global failure metrics")
	}
	sc := tr.GetScore(node)
	if sc.MaxProbeRTT != 0 || sc.ConsecutiveFailures != 0 {
		t.Fatalf("expected MaxProbeRTT=0 and ConsecutiveFailures=0 after single-domain RecordStall, got %+v", sc)
	}

	if penalized := tr.RecordStall(node, "second-site.org"); !penalized {
		t.Fatalf("expected multi-domain stall within 5s window to charge global failure metrics")
	}
	sc2 := tr.GetScore(node)
	if sc2.ConsecutiveFailures != 1 || sc2.MaxProbeRTT != 0 {
		t.Fatalf("expected ConsecutiveFailures=1 and MaxProbeRTT=0, got %+v", sc2)
	}
}

// Regression: NXDOMAIN / no DNS records must be treated as site faults rather than node failures.
func TestTracker_IsSiteFaultIsolatesNoDNSRecords(t *testing.T) {
	tr := NewTracker()
	node := "node-dns"
	for i := 0; i < 4; i++ {
		tr.RecordDial(node, "nonexistent.invalid", 0, errors.New("warp dns lookup failed: no dns records"))
	}
	if tr.IsBroken(node) || tr.GetScore(node).ConsecutiveFailures != 0 {
		t.Fatalf("expected no dns records errors not to penalize node or trip circuit breaker")
	}
}

// Regression: automatic background probes require 3 consecutive healthy probes to exit
// Open/HalfOpen, while a single manual UI probe clears the circuit immediately.
func TestTracker_AutoProbeRequiresThreeSuccessesWhileManualTakesOne(t *testing.T) {
	now := time.Unix(1700000000, 0)
	tr := NewTracker()
	tr.SetClock(func() time.Time { return now })
	tr.SetActiveRecoveryProbe(true)

	node := "node-auto-vs-manual"
	for i := 0; i < 3; i++ {
		tr.RecordProbeFailureReason(node, "timeout")
	}
	now = now.Add(61 * time.Second)
	if sc := tr.GetScore(node); sc.CircuitState != CircuitHalfOpen || !sc.IsBroken {
		t.Fatalf("expected CircuitHalfOpen after 60s cooldown, got %+v", sc)
	}

	// 1st and 2nd automatic probes must NOT prematurely clear HalfOpen
	tr.RecordAutoProbe(node, 40*time.Millisecond)
	if sc1 := tr.GetScore(node); sc1.CircuitState != CircuitHalfOpen || !sc1.IsBroken {
		t.Fatalf("expected 1st auto probe not to close circuit, got %+v", sc1)
	}
	tr.RecordAutoProbe(node, 40*time.Millisecond)
	if sc2 := tr.GetScore(node); sc2.CircuitState != CircuitHalfOpen || !sc2.IsBroken {
		t.Fatalf("expected 2nd auto probe not to close circuit, got %+v", sc2)
	}

	// 3rd consecutive automatic probe closes circuit cleanly
	tr.RecordAutoProbe(node, 40*time.Millisecond)
	if sc3 := tr.GetScore(node); sc3.CircuitState != CircuitClosed || sc3.IsBroken {
		t.Fatalf("expected 3rd consecutive auto probe to close circuit, got %+v", sc3)
	}

	// Re-trip, advance to HalfOpen, succeed 1 auto probe then fail 1 -> immediately backs off to Open (120s)
	for i := 0; i < 3; i++ {
		tr.RecordProbeFailureReason(node, "timeout again")
	}
	now = now.Add(61 * time.Second)
	tr.RecordAutoProbe(node, 40*time.Millisecond)
	tr.RecordProbeFailureReason(node, "flaky drop")
	scBackoff := tr.GetScore(node)
	if scBackoff.CircuitState != CircuitOpen || scBackoff.CircuitCooldownRemaining != 120*time.Second {
		t.Fatalf("expected failure during HalfOpen verification to re-trip with 120s backoff, got %+v", scBackoff)
	}

	// Advance 120s to HalfOpen, then 1 manual UI probe clears immediately
	now = now.Add(120 * time.Second)
	tr.RecordProbe(node, 35*time.Millisecond)
	if scManual := tr.GetScore(node); scManual.CircuitState != CircuitClosed || scManual.IsBroken {
		t.Fatalf("expected 1 manual UI probe to close circuit immediately, got %+v", scManual)
	}
}

// Tests per-node IPv6 capability state transitions, zero-dial GetScore propagation, TTL expiry, ResetNode clearing, and IPv6 error matching.
func TestTracker_IPv6CapabilityAndErrorClassifier(t *testing.T) {
	now := time.Unix(1700000000, 0)
	tr := NewTracker()
	tr.SetClock(func() time.Time { return now })

	node := "node-v6-cap"
	if cap, ts := tr.GetIPv6Capability(node); cap != IPv6Unknown || !ts.IsZero() {
		t.Fatalf("expected initial unknown IPv6 capability, got %v at %v", cap, ts)
	}
	if !tr.NeedsIPv6Probe(node, 30*time.Minute) {
		t.Fatalf("expected new node to need IPv6 probe")
	}

	// Setting capability on a zero-dial node must propagate via GetScore's early return branch.
	tr.SetIPv6Capability(node, IPv6Supported)
	if cap, _ := tr.GetIPv6Capability(node); cap != IPv6Supported || cap.String() != "supported" {
		t.Fatalf("expected IPv6Supported, got %v", cap)
	}
	if sc := tr.GetScore(node); sc.IPv6Capability != IPv6Supported || sc.IPv6ProbedAt.IsZero() {
		t.Fatalf("expected zero-dial GetScore to include IPv6Supported, got %+v", sc)
	}
	if tr.NeedsIPv6Probe(node, 30*time.Minute) {
		t.Fatalf("expected fresh IPv6 capability not to need immediate re-probe")
	}

	// Advancing past TTL triggers re-probe need; active dials retain IPv6Capability in GetScore.
	now = now.Add(31 * time.Minute)
	if !tr.NeedsIPv6Probe(node, 30*time.Minute) {
		t.Fatalf("expected expired IPv6 capability to need re-probe after TTL")
	}
	tr.RecordDial(node, "example.com", 40*time.Millisecond, nil)
	tr.SetIPv6Capability(node, IPv6Unsupported)
	if sc := tr.GetScore(node); sc.IPv6Capability != IPv6Unsupported || sc.TotalDials != 1 {
		t.Fatalf("expected active GetScore to preserve IPv6Unsupported, got %+v", sc)
	}

	// ResetNode clears IPv6 capability state back to unknown.
	tr.ResetNode(node)
	if cap, ts := tr.GetIPv6Capability(node); cap != IPv6Unknown || !ts.IsZero() {
		t.Fatalf("expected ResetNode to clear IPv6 capability, got %v at %v", cap, ts)
	}

	if !IsIPv6UnsupportedError(errors.New("connect: network is unreachable")) ||
		!IsIPv6UnsupportedError(errors.New("socks5: Address type not supported")) {
		t.Fatalf("expected IPv6 unreachable/unsupported errors to match classifier")
	}
	if IsIPv6UnsupportedError(errors.New("i/o timeout")) {
		t.Fatalf("generic timeout must not be classified as IPv6Unsupported")
	}
	if !IsNodeWideIPv6UnsupportedError(errors.New("connect: network is unreachable")) {
		t.Fatalf("expected network is unreachable to be node-wide")
	}
	if IsNodeWideIPv6UnsupportedError(errors.New("connect: no route to host")) {
		t.Fatalf("destination-specific no route to host must not be classified as node-wide IPv6 unsupported")
	}
}

// Regression: single-target IPv6 host errors and single active-probe timeouts previously flipped
// confirmed IPv6 nodes straight to IPv4-only; verify hysteresis across passive and active paths.
func TestTracker_IPv6PassiveAndActiveHysteresis(t *testing.T) {
	now := time.Unix(1700000000, 0)
	tr := NewTracker()
	tr.SetClock(func() time.Time { return now })

	// 1. Unknown node with node-wide ENETUNREACH transitions immediately.
	if !tr.RecordPassiveIPv6Failure("node-unk-net", "2606:4700::1", errors.New("connect: network is unreachable")) {
		t.Fatalf("expected unknown node with node-wide error to transition immediately")
	}
	if cap, _ := tr.GetIPv6Capability("node-unk-net"); cap != IPv6Unsupported {
		t.Fatalf("expected IPv6Unsupported, got %v", cap)
	}

	// 2. Unknown node with single destination-specific EHOSTUNREACH does not transition until 2 distinct hosts fail.
	if tr.RecordPassiveIPv6Failure("node-unk-host", "2001:db8::1", errors.New("connect: no route to host")) {
		t.Fatalf("single destination-specific error must not mark unknown node IPv4-only")
	}
	if tr.RecordPassiveIPv6Failure("node-unk-host", "2001:db8::1", errors.New("connect: no route to host")) {
		t.Fatalf("repeated error on the same IPv6 host must not mark node IPv4-only")
	}
	if cap, _ := tr.GetIPv6Capability("node-unk-host"); cap != IPv6Unknown {
		t.Fatalf("expected node-unk-host to remain unknown, got %v", cap)
	}
	if !tr.RecordPassiveIPv6Failure("node-unk-host", "2001:db8::2", errors.New("connect: no route to host")) {
		t.Fatalf("expected failures across 2 distinct IPv6 hosts to transition node-unk-host")
	}
	if cap, _ := tr.GetIPv6Capability("node-unk-host"); cap != IPv6Unsupported {
		t.Fatalf("expected IPv6Unsupported after 2 distinct hosts, got %v", cap)
	}

	// 3. Confirmed IPv6Supported node resists a single error (even ENETUNREACH) and demotes only on 2 distinct hosts within 5m.
	tr.SetIPv6Capability("node-v6", IPv6Supported)
	if tr.RecordPassiveIPv6Failure("node-v6", "2001:db8::1", errors.New("connect: network is unreachable")) {
		t.Fatalf("single passive error must not demote confirmed IPv6Supported node")
	}
	if cap, _ := tr.GetIPv6Capability("node-v6"); cap != IPv6Supported {
		t.Fatalf("expected node-v6 to stay IPv6Supported, got %v", cap)
	}
	// After 6 minutes the old failure expires, so a single new host failure still doesn't demote.
	now = now.Add(6 * time.Minute)
	if tr.RecordPassiveIPv6Failure("node-v6", "2001:db8::2", errors.New("connect: network is unreachable")) {
		t.Fatalf("expired prior failure must not combine to demote node-v6")
	}
	// A second distinct host within the 5m window demotes.
	now = now.Add(30 * time.Second)
	if !tr.RecordPassiveIPv6Failure("node-v6", "2001:db8::3", errors.New("connect: network is unreachable")) {
		t.Fatalf("expected 2 distinct failing hosts within 5m to demote node-v6")
	}
	if cap, _ := tr.GetIPv6Capability("node-v6"); cap != IPv6Unsupported {
		t.Fatalf("expected node-v6 demoted to IPv6Unsupported, got %v", cap)
	}

	// 4. Active probe timeout requires 2 consecutive timeout sessions to demote an IPv6Supported node.
	tr.SetIPv6Capability("node-timeout", IPv6Supported)
	if tr.RecordActiveIPv6Timeout("node-timeout") {
		t.Fatalf("first active timeout must not demote confirmed IPv6Supported node")
	}
	if cap, _ := tr.GetIPv6Capability("node-timeout"); cap != IPv6Supported {
		t.Fatalf("expected node-timeout to remain IPv6Supported after 1 timeout, got %v", cap)
	}
	// A successful probe resets the consecutive timeout streak.
	tr.SetIPv6Capability("node-timeout", IPv6Supported)
	if tr.RecordActiveIPv6Timeout("node-timeout") {
		t.Fatalf("first timeout after reset must not demote node-timeout")
	}
	if !tr.RecordActiveIPv6Timeout("node-timeout") {
		t.Fatalf("second consecutive active timeout must demote node-timeout")
	}
	if cap, _ := tr.GetIPv6Capability("node-timeout"); cap != IPv6Unsupported {
		t.Fatalf("expected IPv6Unsupported after 2 consecutive active timeouts, got %v", cap)
	}
}

// Tests UDP capability tracking, explicit error classification, multi-destination silent blackhole demotion, and TTL self-healing.
func TestTracker_UDPCapabilityAndBlackholeLifecycle(t *testing.T) {
	tr := NewTracker()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	tr.SetClock(func() time.Time { return now })

	var capChanges []string
	tr.SetOnCapabilityChange(func(nodeID string) {
		capChanges = append(capChanges, nodeID)
	})

	// Regression: sing-box's SOCKS5 client formats RFC 1928 ReplyCode 0x07 (Command not supported)
	// as "socks5: request rejected, code=7", which must classify as explicit UDP unsupported.
	if !IsUDPUnsupportedError(errors.New("socks5: command not supported")) ||
		!IsUDPUnsupportedError(errors.New("socks5: request rejected, code=7")) ||
		!IsUDPUnsupportedError(errors.New("udp is disabled")) {
		t.Fatalf("expected explicit UDP unsupported errors to match classifier")
	}
	if IsUDPUnsupportedError(errors.New("socks5: request rejected, code=1")) ||
		IsUDPUnsupportedError(errors.New("udp relay unreachable")) ||
		IsUDPUnsupportedError(errors.New("i/o timeout")) {
		t.Fatalf("generic network errors must not be classified as explicit UDP unsupported")
	}

	// 1. Explicit UDP-unsupported error transitions immediately and does NOT expire on blackhole TTL.
	if !tr.RecordPassiveUDPFailure("node-naive", errors.New("socks5: command not supported")) {
		t.Fatalf("expected explicit UDP error to transition node-naive to UDPUnsupported")
	}
	if sc := tr.GetScore("node-naive"); sc.UDPCapability != UDPUnsupported || !sc.UDPExplicitUnsupported {
		t.Fatalf("expected explicit UDPUnsupported in GetScore, got %+v", sc)
	}
	now = now.Add(PassiveUDPBlackholeTTL + time.Minute)
	if cap, _ := tr.GetUDPCapability("node-naive"); cap != UDPUnsupported {
		t.Fatalf("explicit UDPUnsupported must not expire on passive blackhole TTL, got %v", cap)
	}

	// 2. Unknown node resists a single destination blackhole (e.g. non-QUIC site), demotes on 2nd distinct host, and self-heals after TTL.
	if tr.RecordPassiveUDPBlackhole("node-unk", "factory.ai") {
		t.Fatalf("single blackhole destination must not demote UDPUnknown node")
	}
	if cap, _ := tr.GetUDPCapability("node-unk"); cap != UDPUnknown {
		t.Fatalf("expected node-unk to stay UDPUnknown after 1 destination, got %v", cap)
	}
	if !tr.RecordPassiveUDPBlackhole("node-unk", "www.google.com") {
		t.Fatalf("expected 2 distinct blackhole destinations to demote node-unk")
	}
	if sc := tr.GetScore("node-unk"); sc.UDPCapability != UDPUnsupported || sc.UDPExplicitUnsupported {
		t.Fatalf("expected non-explicit UDPUnsupported for node-unk, got %+v", sc)
	}
	now = now.Add(PassiveUDPBlackholeTTL + time.Second)
	if cap, _ := tr.GetUDPCapability("node-unk"); cap != UDPUnknown {
		t.Fatalf("expected passive UDP blackhole to expire to UDPUnknown after TTL, got %v", cap)
	}

	// 3. Confirmed UDPSupported node requires 3 distinct root domains within 5m to demote, and a reply clears pending blackholes.
	tr.RecordPassiveUDPSuccess("node-hy2")
	if cap, _ := tr.GetUDPCapability("node-hy2"); cap != UDPSupported {
		t.Fatalf("expected UDPSupported after RecordPassiveUDPSuccess, got %v", cap)
	}
	// Multiple subdomains of the same root domain count as one destination.
	if tr.RecordPassiveUDPBlackhole("node-hy2", "a.example.com") || tr.RecordPassiveUDPBlackhole("node-hy2", "b.example.com") {
		t.Fatalf("subdomains of a single root domain must not demote confirmed UDPSupported node")
	}
	// A real UDP reply resets pending blackhole count.
	tr.RecordPassiveUDPSuccess("node-hy2")
	if tr.RecordPassiveUDPBlackhole("node-hy2", "alpha.com") || tr.RecordPassiveUDPBlackhole("node-hy2", "beta.org") {
		t.Fatalf("expected RecordPassiveUDPSuccess to clear prior blackhole evidence")
	}
	if !tr.RecordPassiveUDPBlackhole("node-hy2", "gamma.net") {
		t.Fatalf("expected 3rd distinct blackhole destination to demote confirmed node-hy2")
	}
	if cap, _ := tr.GetUDPCapability("node-hy2"); cap != UDPUnsupported {
		t.Fatalf("expected node-hy2 demoted to UDPUnsupported, got %v", cap)
	}
	// Expired passive blackhole must trigger NeedsUDPProbe even if probe TTL is longer than PassiveUDPBlackholeTTL.
	now = now.Add(PassiveUDPBlackholeTTL + time.Second)
	if !tr.NeedsUDPProbe("node-hy2", 30*time.Minute) {
		t.Fatalf("expected expired passive blackhole to require a fresh UDP probe")
	}
	// Active port-53 soft timeout must preserve UDPUnknown/UDPSupported while pacing NeedsUDPProbe.
	if tr.RecordActiveUDPTimeout("node-soft") {
		t.Fatalf("soft active UDP timeout must not transition UDPUnknown to UDPUnsupported")
	}
	if cap, _ := tr.GetUDPCapability("node-soft"); cap != UDPUnknown {
		t.Fatalf("expected node-soft to stay UDPUnknown, got %v", cap)
	}
	if tr.NeedsUDPProbe("node-soft", 30*time.Minute) {
		t.Fatalf("expected NeedsUDPProbe false within TTL after soft timeout")
	}
	now = now.Add(31 * time.Minute)
	if !tr.NeedsUDPProbe("node-soft", 30*time.Minute) {
		t.Fatalf("expected NeedsUDPProbe true after TTL expires")
	}
	if len(capChanges) == 0 {
		t.Fatalf("expected onCapabilityChange callbacks to fire on UDP transitions")
	}
}

// TestTracker_DirectEWMAIsolatedFromProxyPool verifies direct/tailnet EWMA updates independently without polluting proxy node stats.
func TestTracker_DirectEWMAIsolatedFromProxyPool(t *testing.T) {
	tr := NewTracker()
	if got := tr.GetDirectEWMA("direct"); got != 0 {
		t.Fatalf("expected initial direct EWMA 0, got %v", got)
	}
	tr.RecordDirectRTT("direct", 50*time.Millisecond)
	if got := tr.GetDirectEWMA("direct"); got != 50*time.Millisecond {
		t.Fatalf("expected first direct EWMA 50ms, got %v", got)
	}
	// Second sample: 0.8*50 + 0.2*100 = 60ms.
	tr.RecordDirectRTT("direct", 100*time.Millisecond)
	if got := tr.GetDirectEWMA("direct"); got != 60*time.Millisecond {
		t.Fatalf("expected smoothed direct EWMA 60ms, got %v", got)
	}
	// Must not pollute proxy node stats.
	if sc := tr.GetScore("direct"); sc.TotalDials != 0 || sc.EWMA != 0 {
		t.Fatalf("expected direct EWMA isolated from proxy node stats, got %+v", sc)
	}
}


