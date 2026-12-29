// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-sdk/collector/health"
)

func TestDefaultResourceUseBounds(t *testing.T) {
	t.Parallel()

	budgets := DefaultResourceUse()
	if budgets.MaxRecordsPerClaim != 10000 {
		t.Errorf("MaxRecordsPerClaim = %d, want 10000", budgets.MaxRecordsPerClaim)
	}
	if budgets.MaxPayloadBytes != 1048576 {
		t.Errorf("MaxPayloadBytes = %d, want 1048576", budgets.MaxPayloadBytes)
	}
	if budgets.MaxResultBytes != DefaultMaxResultBytes {
		t.Errorf("MaxResultBytes = %d, want %d", budgets.MaxResultBytes, DefaultMaxResultBytes)
	}
	if budgets.ClaimTimeoutSeconds != 300 {
		t.Errorf("ClaimTimeoutSeconds = %d, want 300", budgets.ClaimTimeoutSeconds)
	}
}

func TestMonitorLifecycle(t *testing.T) {
	t.Parallel()

	monitor := NewMonitor()
	initial, _ := monitor.Snapshot()
	if !initial.Alive {
		t.Fatal("Alive = false, want true")
	}
	rawInitial, err := json.Marshal(initial)
	if err != nil {
		t.Fatalf("marshal initial health: %v", err)
	}
	if strings.Contains(string(rawInitial), "last_success_at") {
		t.Fatalf("initial health JSON unexpectedly included last_success_at: %s", rawInitial)
	}

	at := time.Date(2026, time.June, 9, 12, 0, 0, 0, time.UTC)
	monitor.SetResource(ResourceUse{MaxRecordsPerClaim: 10, MaxPayloadBytes: 64, ClaimTimeoutSeconds: 5})
	monitor.ObserveSuccess("digest-1", at)
	monitor.ObserveCounts(3, 1)
	monitor.MarkFixtureOnly()

	snap, budgets := monitor.Snapshot()
	if !snap.Alive {
		t.Error("Alive = false, want true")
	}
	if !snap.FixtureOnly {
		t.Error("FixtureOnly = false, want true")
	}
	if !snap.LastSuccessAt.Equal(at) {
		t.Errorf("LastSuccessAt = %v, want %v", snap.LastSuccessAt, at)
	}
	if snap.LastDigest != "digest-1" {
		t.Errorf("LastDigest = %q, want digest-1", snap.LastDigest)
	}
	if snap.Facts != 3 || snap.Warnings != 1 {
		t.Errorf("counts = (%d, %d), want (3, 1)", snap.Facts, snap.Warnings)
	}
	if budgets.MaxRecordsPerClaim != 10 {
		t.Errorf("MaxRecordsPerClaim = %d, want the recorded limits", budgets.MaxRecordsPerClaim)
	}

	monitor.ObserveFailure("throttled")
	snap, _ = monitor.Snapshot()
	if snap.LastError != "throttled" || snap.ConsecutiveFailures != 1 {
		t.Errorf("after failure = %+v, want LastError=throttled ConsecutiveFailures=1", snap)
	}
	// A later success clears the failure streak and last error so the health
	// line never sticks on a recovered run.
	monitor.ObserveSuccess("digest-2", at)
	snap, _ = monitor.Snapshot()
	if snap.LastError != "" || snap.ConsecutiveFailures != 0 {
		t.Errorf("after recovery = %+v, want cleared failure state", snap)
	}

	// Shared SDK bounded retry behavior is inherited directly.
	bounded := NewMonitor()
	for i := range health.DefaultMaxRetryQueueDepth {
		if err := bounded.ObserveRetryAttempt(); err != nil {
			t.Fatalf("ObserveRetryAttempt %d failed: %v", i+1, err)
		}
	}
	if err := bounded.ObserveRetryAttempt(); err == nil {
		t.Fatal("ObserveRetryAttempt past default bound succeeded, want error")
	}
	monitor.SetMaxRetryQueueDepth(2)
	monitor.ObserveRetry("retry-1")
	monitor.ObserveRetry("retry-2")
	monitor.ObserveRetry("retry-3")
	snap, _ = monitor.Snapshot()
	if snap.RetryQueueDepth != 2 {
		t.Errorf("RetryQueueDepth = %d, want capped at 2", snap.RetryQueueDepth)
	}
}

func TestMonitorConcurrentAccess(t *testing.T) {
	t.Parallel()

	monitor := NewMonitor()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			monitor.SetResource(ResourceUse{MaxRecordsPerClaim: i})
			monitor.ObserveSuccess("digest", time.Now().UTC())
			monitor.ObserveFailure("throttled")
			monitor.ObserveCounts(i, i)
			monitor.MarkFixtureOnly()
			_, _ = monitor.Snapshot()
		}(i)
	}
	wg.Wait()
	snap, _ := monitor.Snapshot()
	if !snap.FixtureOnly {
		t.Error("FixtureOnly = false, want true after concurrent marks")
	}
}

func TestNopMetricsAcceptsEveryCall(t *testing.T) {
	t.Parallel()

	var metrics Metrics = NopMetrics{}
	ctx := context.Background()
	boundary := testBoundary()
	metrics.RecordAPICall(ctx, boundary, "resources_list", StatusClassSuccess)
	metrics.RecordSkipTokenResume(ctx, boundary)
	metrics.RecordPartialScope(ctx, boundary, WarningPartialScope)
	metrics.RecordFactsEmitted(ctx, boundary, "azure_cloud_resource", 3)
	metrics.RecordFreshnessLag(ctx, boundary, 1.5)
	metrics.RecordClaim(ctx, ClaimStatusSucceeded)
}

func TestCountingMetricsRecordsBoundedCounters(t *testing.T) {
	t.Parallel()

	metrics := NewCountingMetrics()
	ctx := context.Background()
	boundary := testBoundary()
	metrics.RecordAPICall(ctx, boundary, "resources_list", StatusClassSuccess)
	metrics.RecordSkipTokenResume(ctx, boundary)
	metrics.RecordPartialScope(ctx, boundary, WarningPermissionHidden)
	metrics.RecordFactsEmitted(ctx, boundary, "azure_cloud_resource", 2)
	// Zero and negative counts are ignored so a no-op emission never creates a
	// phantom series entry.
	metrics.RecordFactsEmitted(ctx, boundary, "azure_cloud_resource", 0)
	metrics.RecordFactsEmitted(ctx, boundary, "azure_cloud_resource", -1)
	metrics.RecordFreshnessLag(ctx, boundary, 4.25)
	metrics.RecordClaim(ctx, ClaimStatusPartial)

	snapshot := metrics.Snapshot()
	if snapshot["api_calls|subscription|resource_graph|resources_list|success"] != 1 {
		t.Errorf("api_calls series = %v, want 1", snapshot)
	}
	if snapshot["skip_token_resumes|subscription|resource_graph"] != 1 {
		t.Errorf("skip_token_resumes series = %v, want 1", snapshot)
	}
	if snapshot["partial_scope|subscription|resource_graph|permission_hidden"] != 1 {
		t.Errorf("partial_scope series = %v, want 1", snapshot)
	}
	if snapshot["facts_emitted|subscription|resource_graph|azure_cloud_resource"] != 2 {
		t.Errorf("facts_emitted series = %v, want 2 with no zero-count entry", snapshot)
	}
	if snapshot["freshness_lag_observations|subscription|resource_graph"] != 1 {
		t.Errorf("freshness_lag series = %v, want 1", snapshot)
	}
	if snapshot["claims|azure|partial"] != 1 {
		t.Errorf("claims series = %v, want 1 partial claim", snapshot)
	}

	series := metrics.Series()
	for i := 1; i < len(series); i++ {
		if series[i-1] >= series[i] {
			t.Fatalf("Series = %v, want sorted names for stable proof output", series)
		}
	}
	if len(series) != len(snapshot) {
		t.Fatalf("Series = %d names for %d counters, want one name per counter", len(series), len(snapshot))
	}
	// The snapshot is a copy: mutating it must not move the counters.
	snapshot["claims|azure|partial"] = 99
	if again := metrics.Snapshot(); again["claims|azure|partial"] != 1 {
		t.Errorf("counters moved through the snapshot copy: %v", again)
	}
}

func TestCountingMetricsConcurrentRecords(t *testing.T) {
	t.Parallel()

	metrics := NewCountingMetrics()
	ctx := context.Background()
	boundary := testBoundary()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			metrics.RecordAPICall(ctx, boundary, "resources_list", StatusClassSuccess)
			metrics.RecordFreshnessLag(ctx, boundary, 1)
			metrics.RecordClaim(ctx, ClaimStatusSucceeded)
			_ = metrics.Snapshot()
			_ = metrics.Series()
		}()
	}
	wg.Wait()
	if got := metrics.Snapshot()["api_calls|subscription|resource_graph|resources_list|success"]; got != 8 {
		t.Errorf("api_calls = %d, want 8 concurrent records", got)
	}
}
