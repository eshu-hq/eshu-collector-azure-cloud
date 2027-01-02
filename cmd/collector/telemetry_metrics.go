// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package main

import (
	"context"
	"strings"
	"sync"
	"time"

	collector "github.com/eshu-hq/eshu-collector-azure-cloud"
	sdk "github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/factschema"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const (
	metricClaimsTotal            = "eshu_dp_azure_claims_total"
	metricAPICallsTotal          = "eshu_dp_azure_api_calls_total"
	metricSkipTokenResumesTotal  = "eshu_dp_azure_skip_token_resumes_total" // #nosec G101 -- OpenTelemetry metric name constant for Azure Resource Graph pagination resumes, not a credential value
	metricFactsEmittedTotal      = "eshu_dp_azure_facts_emitted_total"
	metricWarningsTotal          = "eshu_dp_azure_warnings_total"
	metricCollectDurationSeconds = "eshu_dp_azure_collect_duration_seconds"
	metricFetchDurationSeconds   = "eshu_dp_azure_fetch_duration_seconds"
	metricFreshnessLagSeconds    = "eshu_dp_azure_freshness_lag_seconds"

	labelUnknown = "unknown"
)

// durationSecondsBuckets are explicit histogram bucket boundaries in seconds
// covering sub-second fixture/cached reads up to the 300-second claim bound.
var durationSecondsBuckets = []float64{
	0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300,
}

// otelMetrics implements collector.Metrics backed by an OpenTelemetry Meter
// from BootstrapCollector. Every metric label passes through an explicit
// closed-set allowlist so tenant IDs, subscription IDs, ARM IDs, regions,
// URLs, and credentials can never enter telemetry.
type otelMetrics struct {
	claimsTotal            metric.Int64Counter
	apiCallsTotal          metric.Int64Counter
	skipTokenResumesTotal  metric.Int64Counter
	factsEmittedTotal      metric.Int64Counter
	warningsTotal          metric.Int64Counter
	collectDurationSeconds metric.Float64Histogram
	fetchDurationSeconds   metric.Float64Histogram
	freshnessLagSeconds    metric.Float64Histogram

	mu               sync.Mutex
	claimRecorded    bool
	recordedWarnings map[string]int
}

var _ collector.Metrics = (*otelMetrics)(nil)

func newOTelMetrics(meter metric.Meter) (*otelMetrics, error) {
	if meter == nil {
		return nil, nil
	}
	claims, err := meter.Int64Counter(metricClaimsTotal, metric.WithUnit("{claim}"))
	if err != nil {
		return nil, err
	}
	apiCalls, err := meter.Int64Counter(metricAPICallsTotal, metric.WithUnit("{call}"))
	if err != nil {
		return nil, err
	}
	resumes, err := meter.Int64Counter(metricSkipTokenResumesTotal, metric.WithUnit("{resume}"))
	if err != nil {
		return nil, err
	}
	facts, err := meter.Int64Counter(metricFactsEmittedTotal, metric.WithUnit("{fact}"))
	if err != nil {
		return nil, err
	}
	warnings, err := meter.Int64Counter(metricWarningsTotal, metric.WithUnit("{warning}"))
	if err != nil {
		return nil, err
	}
	collectDuration, err := meter.Float64Histogram(
		metricCollectDurationSeconds,
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(durationSecondsBuckets...),
	)
	if err != nil {
		return nil, err
	}
	fetchDuration, err := meter.Float64Histogram(
		metricFetchDurationSeconds,
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(durationSecondsBuckets...),
	)
	if err != nil {
		return nil, err
	}
	freshnessLag, err := meter.Float64Histogram(
		metricFreshnessLagSeconds,
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(durationSecondsBuckets...),
	)
	if err != nil {
		return nil, err
	}
	return &otelMetrics{
		claimsTotal:            claims,
		apiCallsTotal:          apiCalls,
		skipTokenResumesTotal:  resumes,
		factsEmittedTotal:      facts,
		warningsTotal:          warnings,
		collectDurationSeconds: collectDuration,
		fetchDurationSeconds:   fetchDuration,
		freshnessLagSeconds:    freshnessLag,
		recordedWarnings:       map[string]int{},
	}, nil
}

func (m *otelMetrics) RecordAPICall(ctx context.Context, boundary collector.Boundary, operation, statusClass string) {
	if m == nil {
		return
	}
	m.apiCallsTotal.Add(context.WithoutCancel(ctx), 1, metric.WithAttributes(
		attribute.String("scope_kind", allowScopeKind(boundary.ScopeKind)),
		attribute.String("source_lane", allowSourceLane(boundary.SourceLane)),
		attribute.String("operation", allowOperation(operation)),
		attribute.String("status_class", allowStatusClass(statusClass)),
	))
}

func (m *otelMetrics) RecordSkipTokenResume(ctx context.Context, boundary collector.Boundary) {
	if m == nil {
		return
	}
	m.skipTokenResumesTotal.Add(context.WithoutCancel(ctx), 1, metric.WithAttributes(
		attribute.String("scope_kind", allowScopeKind(boundary.ScopeKind)),
		attribute.String("source_lane", allowSourceLane(boundary.SourceLane)),
	))
}

func (m *otelMetrics) RecordPartialScope(ctx context.Context, boundary collector.Boundary, reason string) {
	if m == nil {
		return
	}
	allowedReason := allowWarningReason(reason)
	m.mu.Lock()
	m.recordedWarnings[allowedReason]++
	m.mu.Unlock()
	m.warningsTotal.Add(context.WithoutCancel(ctx), 1, metric.WithAttributes(
		attribute.String("scope_kind", allowScopeKind(boundary.ScopeKind)),
		attribute.String("source_lane", allowSourceLane(boundary.SourceLane)),
		attribute.String("reason", allowedReason),
	))
}

func (m *otelMetrics) RecordFactsEmitted(ctx context.Context, boundary collector.Boundary, factKind string, count int) {
	if m == nil || count <= 0 {
		return
	}
	m.factsEmittedTotal.Add(context.WithoutCancel(ctx), int64(count), metric.WithAttributes(
		attribute.String("scope_kind", allowScopeKind(boundary.ScopeKind)),
		attribute.String("source_lane", allowSourceLane(boundary.SourceLane)),
		attribute.String("fact_kind", allowFactKind(factKind)),
	))
}

func (m *otelMetrics) RecordFreshnessLag(ctx context.Context, boundary collector.Boundary, lagSeconds float64) {
	if m == nil || lagSeconds < 0 {
		return
	}
	m.freshnessLagSeconds.Record(context.WithoutCancel(ctx), lagSeconds, metric.WithAttributes(
		attribute.String("scope_kind", allowScopeKind(boundary.ScopeKind)),
		attribute.String("source_lane", allowSourceLane(boundary.SourceLane)),
	))
}

func (m *otelMetrics) RecordClaim(ctx context.Context, status string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.claimRecorded = true
	m.mu.Unlock()
	m.claimsTotal.Add(context.WithoutCancel(ctx), 1, metric.WithAttributes(
		attribute.String("status", allowClaimStatus(status)),
	))
}

func (m *otelMetrics) EnsureClaimRecorded(ctx context.Context, status string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	already := m.claimRecorded
	m.mu.Unlock()
	if !already {
		m.RecordClaim(ctx, status)
	}
}

func (m *otelMetrics) RecordCollectDuration(ctx context.Context, live bool, outcome string, d time.Duration) {
	if m == nil {
		return
	}
	secs := max(d.Seconds(), 0)
	m.collectDurationSeconds.Record(context.WithoutCancel(ctx), secs, metric.WithAttributes(
		attribute.String("mode", allowMode(live)),
		attribute.String("outcome", allowClaimStatus(outcome)),
	))
}

func (m *otelMetrics) RecordFetchDuration(ctx context.Context, sourceLane, operation, statusClass string, d time.Duration) {
	if m == nil {
		return
	}
	secs := max(d.Seconds(), 0)
	m.fetchDurationSeconds.Record(context.WithoutCancel(ctx), secs, metric.WithAttributes(
		attribute.String("source_lane", allowSourceLane(sourceLane)),
		attribute.String("operation", allowOperation(operation)),
		attribute.String("status_class", allowStatusClass(statusClass)),
	))
}

// RecordRemainingWarnings records warning facts emitted during collection
// (such as result_truncated or malformed-row unsupported warnings) that did
// not already flow through RecordPartialScope.
func (m *otelMetrics) RecordRemainingWarnings(ctx context.Context, scopeKind, sourceLane string, result sdk.Result) {
	if m == nil {
		return
	}
	noCancel := context.WithoutCancel(ctx)
	m.mu.Lock()
	remaining := make(map[string]int, len(m.recordedWarnings))
	for k, v := range m.recordedWarnings {
		remaining[k] = v
	}
	m.mu.Unlock()

	allowedScope := allowScopeKind(scopeKind)
	allowedLane := allowSourceLane(sourceLane)
	azureByReason := map[string]int{}
	cloudByReason := map[string]int{}
	for _, fact := range result.Facts {
		switch fact.Kind {
		case factschema.FactKindAzureCollectionWarning:
			rawReason, _ := fact.Payload["warning_kind"].(string)
			azureByReason[allowWarningReason(rawReason)]++
		case factschema.FactKindCloudWarning:
			rawReason, _ := fact.Payload["warning_kind"].(string)
			cloudByReason[allowWarningReason(rawReason)]++
		}
	}
	// Dual emission pairs one azure_collection_warning and one cloud.warning
	// per warning condition, so take the per-reason max instead of double
	// counting while still recording cloud.warning-only results.
	reasons := map[string]int{}
	for reason, count := range azureByReason {
		reasons[reason] = count
	}
	for reason, count := range cloudByReason {
		if count > reasons[reason] {
			reasons[reason] = count
		}
	}
	for reason, total := range reasons {
		unrecorded := total - remaining[reason]
		if unrecorded <= 0 {
			continue
		}
		m.warningsTotal.Add(noCancel, int64(unrecorded), metric.WithAttributes(
			attribute.String("scope_kind", allowedScope),
			attribute.String("source_lane", allowedLane),
			attribute.String("reason", reason),
		))
	}
}

func allowScopeKind(v string) string {
	switch trimmed := strings.TrimSpace(v); trimmed {
	case collector.ScopeKindSubscription, collector.ScopeKindManagementGroup, collector.ScopeKindTenant:
		return trimmed
	default:
		return labelUnknown
	}
}

func allowSourceLane(v string) string {
	switch trimmed := strings.TrimSpace(v); trimmed {
	case collector.SourceLaneResourceGraph, collector.SourceLaneResourceChanges, collector.SourceLaneARMFallback:
		return trimmed
	default:
		return labelUnknown
	}
}

func allowOperation(v string) string {
	switch trimmed := strings.TrimSpace(v); trimmed {
	case "resources_list", "resource_changes_list", "arm_fallback_get":
		return trimmed
	default:
		return labelUnknown
	}
}

func allowStatusClass(v string) string {
	switch trimmed := strings.TrimSpace(v); trimmed {
	case collector.StatusClassSuccess, collector.StatusClassThrottled, collector.StatusClassError:
		return trimmed
	default:
		return labelUnknown
	}
}

func allowClaimStatus(v string) string {
	switch trimmed := strings.TrimSpace(v); trimmed {
	case collector.ClaimStatusSucceeded, collector.ClaimStatusPartial, collector.ClaimStatusFailed:
		return trimmed
	default:
		return labelUnknown
	}
}

func allowMode(live bool) string {
	if live {
		return "live"
	}
	return "fixture"
}

func allowFactKind(v string) string {
	switch trimmed := strings.TrimSpace(v); trimmed {
	case factschema.FactKindAzureCloudResource,
		factschema.FactKindAzureCloudRelationship,
		factschema.FactKindAzureTagObservation,
		factschema.FactKindAzureIdentityObservation,
		factschema.FactKindAzureDNSRecord,
		factschema.FactKindAzureImageReference,
		factschema.FactKindAzureResourceChange,
		factschema.FactKindAzureCollectionWarning,
		factschema.FactKindCloudResource,
		factschema.FactKindCloudRelationship,
		factschema.FactKindCloudTagObservation,
		factschema.FactKindCloudDNSRecord,
		factschema.FactKindCloudWarning:
		return trimmed
	default:
		return labelUnknown
	}
}

func allowWarningReason(v string) string {
	switch trimmed := strings.TrimSpace(v); trimmed {
	case collector.WarningPartialScope,
		collector.WarningPermissionHidden,
		collector.WarningResultTruncated,
		collector.WarningThrottled,
		collector.WarningFallbackSkipped,
		collector.WarningFallbackCapped,
		collector.WarningStale,
		collector.WarningUnsupported,
		collector.WarningRedaction:
		return trimmed
	default:
		return labelUnknown
	}
}
