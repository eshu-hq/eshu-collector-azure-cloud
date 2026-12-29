// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"

	collector "github.com/eshu-hq/eshu-collector-azure-cloud"
	sdk "github.com/eshu-hq/eshu-sdk/collector"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestMultiTargetClaimDerivesCollectSpanAndWarningDimsFromAuthorizedTarget(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")

	target0 := collector.TargetConfig{
		TenantID:           "tenant-abc",
		ScopeKind:          collector.ScopeKindSubscription,
		ProviderScopeID:    "11111111-1111-1111-1111-111111111111",
		ResourceTypeFamily: "microsoft.compute",
		LocationBucket:     "eastus",
		SourceLane:         collector.SourceLaneResourceGraph,
		FencingToken:       7,
	}
	target1 := collector.TargetConfig{
		TenantID:           "tenant-abc",
		ScopeKind:          collector.ScopeKindManagementGroup,
		ProviderScopeID:    "mg-platform",
		ResourceTypeFamily: "microsoft.compute",
		LocationBucket:     "eastus",
		SourceLane:         collector.SourceLaneResourceGraph,
		FencingToken:       7,
	}
	scopeID1, err := collector.ScopeIDForTarget(target1)
	if err != nil {
		t.Fatalf("ScopeIDForTarget(target1) error = %v", err)
	}
	claim := liveTestClaim()
	claim.Scope = sdk.Scope{ID: scopeID1, Kind: target1.ScopeKind}

	req := map[string]any{
		"protocol_version": sdk.ProtocolVersionV1Alpha1,
		"claim":            claim,
		"contract":         map[string]any{"protocol_version": sdk.ProtocolVersionV1Alpha1},
		"config": map[string]any{
			"source": map[string]any{
				"collector_instance_id": "azure-instance-1",
				"targets": []any{
					map[string]any{
						"tenant_id": target0.TenantID, "scope_kind": target0.ScopeKind,
						"provider_scope_id": target0.ProviderScopeID, "resource_type_family": target0.ResourceTypeFamily,
						"location_bucket": target0.LocationBucket, "source_lane": target0.SourceLane,
						"fencing_token": float64(target0.FencingToken),
					},
					map[string]any{
						"tenant_id": target1.TenantID, "scope_kind": target1.ScopeKind,
						"provider_scope_id": target1.ProviderScopeID, "resource_type_family": target1.ResourceTypeFamily,
						"location_bucket": target1.LocationBucket, "source_lane": target1.SourceLane,
						"fencing_token": float64(target1.FencingToken),
					},
				},
				"fixture_pages": []any{"../../testdata/resources_truncated.json"},
			},
		},
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}

	recorder := tracetest.NewSpanRecorder()
	var stdout, stderr bytes.Buffer
	if err := runWithOptions(context.Background(), []string{"--sdk-stdio"},
		bytes.NewReader(raw), &stdout, &stderr, runOptions{getenv: os.Getenv, spanProcessor: recorder}); err != nil {
		t.Fatalf("runWithOptions() error = %v; stderr=%s", err, stderr.String())
	}

	result := parsePureStdoutResult(t, stdout.Bytes())
	if c, ok := findCounter(result.Telemetry, metricWarningsTotal, map[string]string{
		"scope_kind":  collector.ScopeKindManagementGroup,
		"source_lane": collector.SourceLaneResourceGraph,
		"reason":      collector.WarningResultTruncated,
	}); !ok || c.Value != 1 {
		t.Errorf("warnings counter for authorized target1 = (%+v, %v), want scope_kind=management_group value=1", c, ok)
	}

	var gotScopeKind, gotSourceLane string
	for _, sp := range recorder.Ended() {
		if sp.Name() != spanCollect {
			continue
		}
		for _, kv := range sp.Attributes() {
			switch string(kv.Key) {
			case "azure.scope_kind":
				gotScopeKind = kv.Value.AsString()
			case "azure.source_lane":
				gotSourceLane = kv.Value.AsString()
			}
		}
	}
	if gotScopeKind != collector.ScopeKindManagementGroup {
		t.Errorf("collect span azure.scope_kind = %q, want %q", gotScopeKind, collector.ScopeKindManagementGroup)
	}
	if gotSourceLane != collector.SourceLaneResourceGraph {
		t.Errorf("collect span azure.source_lane = %q, want %q", gotSourceLane, collector.SourceLaneResourceGraph)
	}
}

func TestClaimTargetTelemetryDimsMixedLanesAndUnauthorizedClaim(t *testing.T) {
	t.Parallel()

	targets := []collector.TargetConfig{
		{
			TenantID:           "tenant-abc",
			ScopeKind:          collector.ScopeKindSubscription,
			ProviderScopeID:    "11111111-1111-1111-1111-111111111111",
			ResourceTypeFamily: "microsoft.compute",
			LocationBucket:     "eastus",
			SourceLane:         collector.SourceLaneResourceGraph,
			FencingToken:       7,
		},
		{
			TenantID:           "tenant-abc",
			ScopeKind:          collector.ScopeKindTenant,
			ProviderScopeID:    "tenant-abc",
			ResourceTypeFamily: "microsoft.compute",
			LocationBucket:     "eastus",
			SourceLane:         collector.SourceLaneResourceChanges,
			FencingToken:       7,
		},
	}
	scopeID1, err := collector.ScopeIDForTarget(targets[1])
	if err != nil {
		t.Fatalf("ScopeIDForTarget(targets[1]) error = %v", err)
	}
	claim := liveTestClaim()
	claim.Scope = sdk.Scope{ID: scopeID1, Kind: targets[1].ScopeKind}

	scopeKind, sourceLane := claimTargetTelemetryDims("azure-instance-1", targets, claim)
	if scopeKind != collector.ScopeKindTenant || sourceLane != collector.SourceLaneResourceChanges {
		t.Errorf("claimTargetTelemetryDims(target1) = (%q, %q), want (%q, %q)",
			scopeKind, sourceLane, collector.ScopeKindTenant, collector.SourceLaneResourceChanges)
	}

	unauthorized := liveTestClaim()
	unauthorized.Scope.ID = "azure:tenant-abc:subscription:99999999-9999-9999-9999-999999999999:all:all:resource_graph"
	scopeKind, sourceLane = claimTargetTelemetryDims("azure-instance-1", targets, unauthorized)
	if scopeKind != "" || sourceLane != "" {
		t.Errorf("claimTargetTelemetryDims(unauthorized) = (%q, %q), want empty dims", scopeKind, sourceLane)
	}
}
