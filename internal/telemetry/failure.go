package telemetry

import (
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// FailureCategory classifies the failure layer according to ADR-0005.
type FailureCategory string

const (
	FailureDirect FailureCategory = "FailureDirect"
	FailureProxy  FailureCategory = "FailureProxy"
	FailureDNS    FailureCategory = "FailureDNS"
)

// FailureEvent is an observation of a failed network operation.
type FailureEvent struct {
	Category       FailureCategory
	Target         string
	Port           uint16
	OriginalAction string
	OriginalRule   string
	Error          error
}

// AggregatedFailure represents aggregated statistics for a failing target and action.
type AggregatedFailure struct {
	Target            string          `json:"target"`
	RootDomain        string          `json:"root_domain"`
	Port              uint16          `json:"port"`
	OriginalAction    string          `json:"original_action"`
	Category          FailureCategory `json:"category"`
	FirstSeen         time.Time       `json:"first_seen"`
	LastSeen          time.Time       `json:"last_seen"`
	FailCount         int             `json:"fail_count"`
	LastError         string          `json:"last_error"`
	OriginalRule      string          `json:"original_rule"`
	RecommendedAction string          `json:"recommended_action"`
	Resolved          bool            `json:"resolved"`
}

// FailureMonitor manages a bounded memory ring buffer of aggregated failures with one-click conversion support.
type FailureMonitor struct {
	mu         sync.RWMutex
	capacity   int
	order      []string // keys in insertion order (FIFO ring buffer)
	items      map[string]*AggregatedFailure
	unresolved int
	onChange   atomic.Pointer[func()]
}

// SetOnChange registers a callback invoked whenever failure records are added, resolved, or cleared.
// It may run on any goroutine.
func (fm *FailureMonitor) SetOnChange(fn func()) {
	if fm == nil {
		return
	}
	if fn == nil {
		fm.onChange.Store(nil)
		return
	}
	fm.onChange.Store(&fn)
}

func (fm *FailureMonitor) notifyChange() {
	if fm == nil {
		return
	}
	if fn := fm.onChange.Load(); fn != nil && *fn != nil {
		(*fn)()
	}
}

// NewFailureMonitor creates a monitor with the specified maximum capacity.
func NewFailureMonitor(capacity int) *FailureMonitor {
	if capacity <= 0 {
		capacity = 500
	}
	return &FailureMonitor{
		capacity: capacity,
		order:    make([]string, 0, capacity),
		items:    make(map[string]*AggregatedFailure, capacity),
	}
}

func cleanTarget(target string) string {
	t := strings.TrimSpace(target)
	if h, _, err := net.SplitHostPort(t); err == nil {
		t = h
	}
	t = strings.Trim(t, "[]")
	return strings.ToLower(t)
}

// Record ingests a failure event, aggregating by cleaned target + original action.
func (fm *FailureMonitor) Record(event FailureEvent) {
	if fm == nil {
		return
	}
	if !fm.recordLocked(event) {
		return
	}
	fm.notifyChange()
}

func (fm *FailureMonitor) recordLocked(event FailureEvent) bool {
	fm.mu.Lock()
	defer fm.mu.Unlock()

	target := cleanTarget(event.Target)
	if target == "" {
		return false
	}

	action := strings.TrimSpace(event.OriginalAction)
	key := target + "|" + action
	errMsg := ""
	if event.Error != nil {
		errMsg = event.Error.Error()
	}

	now := time.Now()
	existing, found := fm.items[key]
	if found {
		existing.LastSeen = now
		existing.FailCount++
		existing.LastError = errMsg
		if event.Port > 0 {
			existing.Port = event.Port
		}
		if existing.Resolved {
			existing.Resolved = false
			fm.unresolved++
		}
		return true
	}

	// Evict oldest item if capacity is reached
	for len(fm.items) >= fm.capacity && len(fm.order) > 0 {
		oldestKey := fm.order[0]
		fm.order = fm.order[1:]
		if oldItem, ok := fm.items[oldestKey]; ok {
			if !oldItem.Resolved {
				fm.unresolved--
			}
			delete(fm.items, oldestKey)
		}
	}

	rootDomain := ExtractRootDomain(target)
	recAction := "PROXY_POOL"
	if event.Category == FailureProxy || strings.HasPrefix(action, "PROXY") {
		recAction = "DIRECT"
	}

	item := &AggregatedFailure{
		Target:            target,
		RootDomain:        rootDomain,
		Port:              event.Port,
		OriginalAction:    action,
		Category:          event.Category,
		FirstSeen:         now,
		LastSeen:          now,
		FailCount:         1,
		LastError:         errMsg,
		OriginalRule:      event.OriginalRule,
		RecommendedAction: recAction,
		Resolved:          false,
	}

	fm.items[key] = item
	fm.order = append(fm.order, key)
	fm.unresolved++
	return true
}

// List returns a snapshot of all failures, sorted from newest to oldest.
func (fm *FailureMonitor) List() []AggregatedFailure {
	if fm == nil {
		return nil
	}
	fm.mu.RLock()
	defer fm.mu.RUnlock()

	result := make([]AggregatedFailure, 0, len(fm.order))
	for i := len(fm.order) - 1; i >= 0; i-- {
		k := fm.order[i]
		if it, ok := fm.items[k]; ok {
			result = append(result, *it)
		}
	}
	return result
}

// ListUnresolved returns a snapshot of all unresolved failures, sorted from newest to oldest.
func (fm *FailureMonitor) ListUnresolved() []AggregatedFailure {
	if fm == nil {
		return nil
	}
	fm.mu.RLock()
	defer fm.mu.RUnlock()

	result := make([]AggregatedFailure, 0, fm.unresolved)
	for i := len(fm.order) - 1; i >= 0; i-- {
		k := fm.order[i]
		if it, ok := fm.items[k]; ok && !it.Resolved {
			result = append(result, *it)
		}
	}
	return result
}

// Resolve marks failure entries matching target (or its root domain if target is a root domain) as resolved.
func (fm *FailureMonitor) Resolve(target string) {
	if fm == nil {
		return
	}
	if !fm.resolveLocked(target) {
		return
	}
	fm.notifyChange()
}

func (fm *FailureMonitor) resolveLocked(target string) bool {
	fm.mu.Lock()
	defer fm.mu.Unlock()

	clean := cleanTarget(target)
	if clean == "" {
		return false
	}

	changed := false
	for _, item := range fm.items {
		if !item.Resolved {
			if item.Target == clean || clean == item.RootDomain {
				item.Resolved = true
				fm.unresolved--
				changed = true
			}
		}
	}
	if fm.unresolved < 0 {
		fm.unresolved = 0
	}
	return changed
}

// ResolveItem marks the exact aggregated failure entry (cleaned target + original action) as resolved.
func (fm *FailureMonitor) ResolveItem(target, originalAction string) {
	if fm == nil {
		return
	}
	if !fm.resolveItemLocked(target, originalAction) {
		return
	}
	fm.notifyChange()
}

func (fm *FailureMonitor) resolveItemLocked(target, originalAction string) bool {
	fm.mu.Lock()
	defer fm.mu.Unlock()

	clean := cleanTarget(target)
	if clean == "" {
		return false
	}

	key := clean + "|" + strings.TrimSpace(originalAction)
	item, ok := fm.items[key]
	if !ok || item.Resolved {
		return false
	}
	item.Resolved = true
	fm.unresolved--
	if fm.unresolved < 0 {
		fm.unresolved = 0
	}
	return true
}

// ResolveAll marks all failure entries as resolved.
func (fm *FailureMonitor) ResolveAll() {
	if fm == nil {
		return
	}
	fm.mu.Lock()
	for _, item := range fm.items {
		item.Resolved = true
	}
	fm.unresolved = 0
	fm.mu.Unlock()
	fm.notifyChange()
}

// UnresolvedCount returns the count of unresolved unique failures.
func (fm *FailureMonitor) UnresolvedCount() int {
	if fm == nil {
		return 0
	}
	fm.mu.RLock()
	defer fm.mu.RUnlock()
	if fm.unresolved < 0 {
		return 0
	}
	return fm.unresolved
}

// Clear resets the failure monitor.
func (fm *FailureMonitor) Clear() {
	if fm == nil {
		return
	}
	fm.mu.Lock()
	fm.order = fm.order[:0]
	fm.items = make(map[string]*AggregatedFailure, fm.capacity)
	fm.unresolved = 0
	fm.mu.Unlock()
	fm.notifyChange()
}

// IsNodeWideIPv6UnsupportedError reports whether err unambiguously indicates that
// the upstream proxy node lacks IPv6 egress or address-family support as a whole,
// rather than a destination-specific host routing failure (such as EHOSTUNREACH).
func IsNodeWideIPv6UnsupportedError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"network is unreachable",
		"enetunreach",
		"network unreachable",
		"address family not supported",
		"eafnosupport",
		"cannot assign requested address",
		"eaddrnotavail",
		"address type not supported",
		"ipv6 not supported",
		"ipv6 is not supported",
		"ipv6 disabled",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// IsIPv6UnsupportedError reports whether err indicates an IPv6 routing/family failure
// from an upstream proxy node without IPv6 egress, rather than node downtime.
func IsIPv6UnsupportedError(err error) bool {
	if err == nil {
		return false
	}
	if IsNodeWideIPv6UnsupportedError(err) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"no route to host",
		"ehostunreach",
		"host unreachable",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// IsUDPUnsupportedError reports whether err explicitly indicates that an upstream proxy
// does not support UDP forwarding (e.g. NaiveProxy SOCKS5 UDP ASSOCIATE 0x07, HTTP proxy,
// or server-disabled UDP), rather than general node downtime.
func IsUDPUnsupportedError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"command not supported",
		"socks5: request rejected, code=7",
		"socks5: unsupported command",
		"udp unsupported",
		"udp is not supported",
		"udp not supported",
		"udp disabled",
		"udp is disabled",
		"network udp is not supported",
		"network not supported",
		"protocol not supported",
		"socks4: udp unsupported",
		"unsupported network: udp",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}
