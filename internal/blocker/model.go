package blocker

import "time"

// Blocker defines the interface for matching domains against blocking rules.
type Blocker interface {
	Match(domain string) (blocked bool, rule string)
}

// Verdict indicates the blocking decision for a query.
type Verdict string

const (
	VerdictAllowed     Verdict = "ALLOWED"
	VerdictBlocked     Verdict = "BLOCKED"
	VerdictWhitelisted Verdict = "WHITELISTED"
)

// QuerySource indicates where the query was initiated.
type QuerySource string

const (
	SourceDNS     QuerySource = "DNS"
	SourceGateway QuerySource = "Gateway"
)

// QueryLogEntry represents an in-memory recorded domain query event.
type QueryLogEntry struct {
	ID        int64       `json:"id"`
	Timestamp time.Time   `json:"timestamp"`
	Domain    string      `json:"domain"`
	Source    QuerySource `json:"source"`
	Verdict   Verdict     `json:"verdict"`
	Rule      string        `json:"rule"`
	Chain     string        `json:"chain,omitempty"`
	Error     string        `json:"error,omitempty"`
	Duration  time.Duration `json:"duration,omitempty"`
	// Network is the transport of a Gateway connection: "tcp" or "udp". Empty for DNS entries.
	Network string `json:"network,omitempty"`
	// Process is the normalized application or executable name (e.g. "Google Chrome", "curl").
	Process string `json:"process,omitempty"`
	// ProcessPath is the full executable path resolved from the OS socket table.
	ProcessPath string `json:"process_path,omitempty"`

	// dnsResolved tracks whether any query merged into this DNS log entry succeeded,
	// so a sibling A/AAAA timeout or cancellation does not overwrite a resolved lookup.
	dnsResolved bool
}

// HourlyBucket records aggregate queries in a one-hour window.
type HourlyBucket struct {
	Hour    time.Time `json:"hour"`
	Total   int64     `json:"total"`
	Blocked int64     `json:"blocked"`
}
