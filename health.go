// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"sync"

	"github.com/eshu-hq/eshu-sdk/collector/health"
)

// Health is the operator-visible liveness snapshot for one collector run. It
// embeds the shared SDK health snapshot alongside the Azure fixture and count
// markers. Every field is a bounded enum, count, digest, or timestamp: it never
// carries ARM IDs, subscription/tenant IDs, names, tags, KQL, URLs, or
// credential names.
type Health struct {
	health.Health
	// FixtureOnly marks a run that read fixtures only and issued no live Azure
	// call.
	FixtureOnly bool `json:"fixture_only"`
	// Facts is the fact count of the last run.
	Facts int `json:"facts"`
	// Warnings is the warning-fact count of the last run.
	Warnings int `json:"warnings"`
}

// DefaultMaxResultBytes is the default cap on the JSON-encoded collector
// Result written to stdout (16 MiB). Attaching Result.Telemetry is checked
// against this cap; if telemetry pushes the encoded Result past the cap,
// telemetry is dropped with a canonical stderr warning so facts survive.
const DefaultMaxResultBytes = 16 * 1024 * 1024

// ResourceUse bounds one collection run: record, payload-byte, encoded result,
// and wall-time budgets. A run that outgrows a budget fails instead of
// emitting late or unbounded evidence.
type ResourceUse struct {
	// MaxRecordsPerClaim bounds facts per claim (0 selects the default bound).
	MaxRecordsPerClaim int `json:"max_records_per_claim"`
	// MaxPayloadBytes bounds payload bytes per fact (0 selects the default).
	MaxPayloadBytes int `json:"max_payload_bytes"`
	// MaxResultBytes bounds the JSON-encoded SDK Result written to stdout
	// (0 selects the default).
	MaxResultBytes int `json:"max_result_bytes,omitempty"`
	// ClaimTimeoutSeconds bounds one claim's wall time (0 selects the default).
	ClaimTimeoutSeconds int `json:"claim_timeout_seconds"`
}

// DefaultResourceUse returns the default run budgets.
func DefaultResourceUse() ResourceUse {
	return ResourceUse{
		MaxRecordsPerClaim:  10000,
		MaxPayloadBytes:     1048576,
		MaxResultBytes:      DefaultMaxResultBytes,
		ClaimTimeoutSeconds: 300,
	}
}

// Monitor wraps the shared SDK health monitor with Azure's fixture-only and
// fact/warning count markers.
type Monitor struct {
	*health.Monitor[ResourceUse]
	mu          sync.Mutex
	fixtureOnly bool
	facts       int
	warnings    int
}

// NewMonitor builds a Monitor backed by the SDK health monitor with default
// run budgets.
func NewMonitor() *Monitor {
	return &Monitor{Monitor: health.NewMonitor(DefaultResourceUse())}
}

// ObserveCounts records the fact and warning counts of the last run.
func (m *Monitor) ObserveCounts(facts, warnings int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.facts = facts
	m.warnings = warnings
}

// MarkFixtureOnly labels the run as fixture-only proof.
func (m *Monitor) MarkFixtureOnly() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fixtureOnly = true
}

// Snapshot returns the current health and run budgets.
func (m *Monitor) Snapshot() (Health, ResourceUse) {
	base, resource := m.Monitor.Snapshot()
	m.mu.Lock()
	defer m.mu.Unlock()
	return Health{
		Health:      base,
		FixtureOnly: m.fixtureOnly,
		Facts:       m.facts,
		Warnings:    m.warnings,
	}, resource
}
