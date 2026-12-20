// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestLiveProviderErrorShapes(t *testing.T) {
	t.Parallel()

	bare := liveProviderError{kind: liveProviderErrorThrottled}
	if got := bare.Error(); got != "throttled" {
		t.Errorf("Error() = %q, want the kind alone", got)
	}
	if bare.Unwrap() != nil {
		t.Error("Unwrap() non-nil, want nil without a cause")
	}
	cause := errors.New("upstream boom")
	wrapped := liveProviderError{kind: liveProviderErrorUnsupported, err: cause}
	if got := wrapped.Error(); !strings.Contains(got, "unsupported") || !strings.Contains(got, "upstream boom") {
		t.Errorf("Error() = %q, want kind plus cause", got)
	}
	if wrapped.Unwrap() != cause {
		t.Error("Unwrap() missed the cause")
	}
	classified, ok := classifyLiveProviderError(wrapped)
	if !ok || classified.kind != liveProviderErrorUnsupported {
		t.Errorf("classifyLiveProviderError(passthrough) = (%v, %v), want the wrapped error", classified, ok)
	}
}

func TestLiveQueryDefaultsAndOverrides(t *testing.T) {
	t.Parallel()

	if got := liveQuery(""); !strings.Contains(got, "Resources") {
		t.Errorf("liveQuery(blank) = %q, want the owned default", got)
	}
	if got := liveQuery("  custom  "); got != "custom" {
		t.Errorf("liveQuery(custom) = %q", got)
	}
}

func TestNormalizedLiveBounds(t *testing.T) {
	t.Parallel()

	if got := normalizedLivePageSize(0); got != defaultLiveResourceGraphPageSize {
		t.Errorf("pageSize(0) = %d", got)
	}
	if got := normalizedLivePageSize(-3); got != defaultLiveResourceGraphPageSize {
		t.Errorf("pageSize(-3) = %d", got)
	}
	if got := normalizedLivePageSize(5000); got != maxLiveResourceGraphPageSize {
		t.Errorf("pageSize(5000) = %d, want the 1000 cap", got)
	}
	if got := normalizedLivePageSize(50); got != 50 {
		t.Errorf("pageSize(50) = %d", got)
	}
	if got := normalizedLiveTimeout(0); got != defaultLiveRequestTimeout {
		t.Errorf("timeout(0) = %v", got)
	}
	if got := normalizedLiveTimeout(time.Second); got != time.Second {
		t.Errorf("timeout(1s) = %v", got)
	}
	if got := normalizedLiveRetries(0); got != defaultLiveMaxRetries {
		t.Errorf("retries(0) = %d", got)
	}
	if got := normalizedLiveRetries(5); got != 5 {
		t.Errorf("retries(5) = %d", got)
	}
	if got := normalizedLiveBackoffCap(0); got != defaultLiveBackoffCap {
		t.Errorf("backoffCap(0) = %v", got)
	}
	if got := normalizedLiveBackoffCap(time.Second); got != time.Second {
		t.Errorf("backoffCap(1s) = %v", got)
	}
	custom := func(context.Context, time.Duration) error { return nil }
	if got := normalizedLiveSleep(custom); got == nil {
		t.Fatal("normalizedLiveSleep(custom) = nil")
	}
	// The default sleep honors cancellation instead of waiting out the delay.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := normalizedLiveSleep(nil)(ctx, time.Hour); err == nil {
		t.Error("default sleep on a canceled context succeeded, want the context error")
	}
}

func TestAccessWarningPriorityShapes(t *testing.T) {
	t.Parallel()

	if got := accessWarningPriority(WarningFallbackSkipped); got != 0 {
		t.Errorf("priority(fallback_skipped) = %d, want 0", got)
	}
	if got := accessWarningPriority(WarningThrottled); got != 1 {
		t.Errorf("priority(throttled) = %d, want 1", got)
	}
}

func TestLiveProviderRequestTenantScope(t *testing.T) {
	t.Parallel()

	target := testTarget()
	target.ScopeKind = ScopeKindTenant
	client := &fakeLiveResourceGraphClient{responses: []LiveResourceGraphResponse{{Page: ResourceGraphPage{}}}}
	factory := LiveProviderFactory{ResourceGraphClient: client}
	provider, err := factory.PageProvider(context.Background(), testBoundary(), target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.NextPage(context.Background(), "  "); err != nil {
		t.Fatal(err)
	}
	call := client.calls[0]
	if len(call.Subscriptions) != 0 || len(call.ManagementGroups) != 0 {
		t.Errorf("tenant call scopes = (%v, %v), want neither lane list", call.Subscriptions, call.ManagementGroups)
	}
	if call.SkipToken != "" {
		t.Errorf("SkipToken = %q, want trimmed blank", call.SkipToken)
	}
}

func TestLiveProviderMergeAccessIgnoresClean(t *testing.T) {
	t.Parallel()

	client := &fakeLiveResourceGraphClient{responses: []LiveResourceGraphResponse{{Page: ResourceGraphPage{}}}}
	factory := LiveProviderFactory{ResourceGraphClient: client}
	provider, err := factory.PageProvider(context.Background(), testBoundary(), testTarget())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.NextPage(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	access := provider.ScopeAccess(context.Background())
	if access.Partial {
		t.Errorf("access = %+v, want clean on a full page", access)
	}
}

func TestLiveProviderApplyFallbacksHonorsCancellation(t *testing.T) {
	t.Parallel()

	client := &fakeLiveResourceGraphClient{responses: []LiveResourceGraphResponse{{Page: ResourceGraphPage{
		Rows: []ResourceRow{liveTestResourceRow(liveTestVMID, "microsoft.compute/virtualmachines", "eastus")},
	}}}}
	factory := LiveProviderFactory{
		ResourceGraphClient: client,
		ARMFallbackClient:   &fakeLiveARMFallbackClient{},
		ARMFallbackRules:    []LiveARMFallbackRule{liveARMRule()},
	}
	provider, err := factory.PageProvider(context.Background(), testBoundary(), testTarget())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := provider.NextPage(ctx, ""); err == nil {
		t.Error("canceled page collected, want the context gate inside the fallback path")
	}
}

func TestLiveProviderBoundedBackoffShapes(t *testing.T) {
	t.Parallel()

	client := &fakeLiveResourceGraphClient{responses: []LiveResourceGraphResponse{{Page: ResourceGraphPage{}}}}
	factory := LiveProviderFactory{ResourceGraphClient: client, BackoffCap: 2 * time.Second}
	provider, err := factory.PageProvider(context.Background(), testBoundary(), testTarget())
	if err != nil {
		t.Fatal(err)
	}
	live, ok := provider.(*liveResourceGraphProvider)
	if !ok {
		t.Fatal("provider is not the live implementation")
	}
	if got := live.boundedBackoff(0); got != 2*time.Second {
		t.Errorf("boundedBackoff(0) = %v, want the cap", got)
	}
	if got := live.boundedBackoff(10 * time.Second); got != 2*time.Second {
		t.Errorf("boundedBackoff(10s) = %v, want the 2s cap", got)
	}
	if got := live.boundedBackoff(time.Second); got != time.Second {
		t.Errorf("boundedBackoff(1s) = %v", got)
	}
	if got := live.metricsBoundary.ScopeKind; got != testTarget().ScopeKind {
		t.Errorf("metricsBoundary scope = %q, want the bounded enum only", got)
	}
}
