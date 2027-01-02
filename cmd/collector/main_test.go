// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	collector "github.com/eshu-hq/eshu-collector-azure-cloud"
	sdk "github.com/eshu-hq/eshu-sdk/collector"
)

// TestLocalScopeMatchesLibraryLayout pins the scope layout the local runner
// derives to the library's own ScopeIDForTarget: the proof claim and the
// collector must authorize the same scope string.
func TestLocalScopeMatchesLibraryLayout(t *testing.T) {
	t.Parallel()

	target := collector.TargetConfig{
		TenantID:           "tenant-abc",
		ScopeKind:          collector.ScopeKindSubscription,
		ProviderScopeID:    "11111111-1111-1111-1111-111111111111",
		ResourceTypeFamily: "Microsoft.Compute",
		LocationBucket:     "EastUS",
	}
	scopeID, err := collector.ScopeIDForTarget(target)
	if err != nil {
		t.Fatal(err)
	}
	want := "azure:tenant-abc:subscription:11111111-1111-1111-1111-111111111111:microsoft.compute:eastus:resource_graph"
	if scopeID != want {
		t.Errorf("ScopeIDForTarget = %q, want %q", scopeID, want)
	}
	claim := fixtureClaim("azure-instance-1", []collector.TargetConfig{target}, "generation-1")
	if claim.Scope.ID != want {
		t.Errorf("fixture claim scope = %q, want %q", claim.Scope.ID, want)
	}
}

func TestSDKStdioRoundTrip(t *testing.T) {
	t.Parallel()

	claim := sdk.Claim{
		ComponentID:   collector.ComponentID,
		InstanceID:    "azure-instance-1",
		CollectorKind: collector.CollectorKind,
		SourceSystem:  collector.SourceSystem,
		Scope:         sdk.Scope{ID: "azure:tenant-abc:subscription:11111111-1111-1111-1111-111111111111:microsoft.compute:eastus:resource_graph", Kind: "subscription"},
		SourceRunID:   "source-run-1",
		GenerationID:  "generation-stdio-1",
		WorkItemID:    "work-item-1",
		FencingToken:  "7",
		Attempt:       1,
		Deadline:      time.Now().UTC().Add(time.Hour),
		ConfigHandle:  "config-1",
	}
	keyFile := t.TempDir() + "/redaction.key"
	if err := os.WriteFile(keyFile, []byte("stdio-test-redaction-key-material"), 0o600); err != nil {
		t.Fatal(err)
	}
	request := map[string]any{
		"protocol_version": sdk.ProtocolVersionV1Alpha1,
		"claim":            claim,
		"contract":         map[string]any{"protocol_version": sdk.ProtocolVersionV1Alpha1},
		"config": map[string]any{
			"source": map[string]any{
				"collector_instance_id": "azure-instance-1",
				"redaction_key_file":    keyFile,
				"targets": []any{map[string]any{
					"tenant_id": "tenant-abc", "scope_kind": "subscription",
					"provider_scope_id":    "11111111-1111-1111-1111-111111111111",
					"resource_type_family": "microsoft.compute", "location_bucket": "eastus",
					"credential_ref": "azure-read-only-spn", "fencing_token": float64(7),
				}},
				"fixture_pages": []any{"../../testdata/resources_page1.json", "../../testdata/resources_page2.json"},
			},
		},
	}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := run([]string{"--sdk-stdio"}, bytes.NewReader(raw), &stdout, &stderr); err != nil {
		t.Fatalf("run --sdk-stdio error = %v; stderr = %s", err, stderr.String())
	}
	var result sdk.Result
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not an SDK result: %v", err)
	}
	if result.State != sdk.ResultComplete {
		t.Errorf("State = %q, want complete", result.State)
	}
	if len(result.Facts) != 12 {
		t.Errorf("facts = %d, want 12 (3 azure+cloud resources + 2 azure+cloud tags + 1 azure+cloud relationship)", len(result.Facts))
	}
	if result.Generation.ID != "generation-stdio-1" {
		t.Errorf("Generation.ID = %q, want the claim generation", result.Generation.ID)
	}
	if !strings.Contains(stderr.String(), `"fixture_only":true`) {
		t.Errorf("stderr health line lacks the fixture_only label: %s", stderr.String())
	}
}

func TestSDKStdioRejectsBadProtocolAndLive(t *testing.T) {
	t.Parallel()

	if _, err := parseSDKStdio(strings.NewReader(`{"protocol_version":"nope"}`)); err == nil {
		t.Error("unsupported protocol accepted, want error")
	}
	if _, err := parseSDKStdio(strings.NewReader(`{"protocol_version":"collector-sdk/v1alpha1"}`)); err == nil {
		t.Error("missing source config accepted, want error")
	}
	live := `{"protocol_version":"collector-sdk/v1alpha1","claim":{},"contract":{},
		"config":{"source":{"collector_instance_id":"x","targets":[{"tenant_id":"t","scope_kind":"subscription","provider_scope_id":"s"}],"live":true}}}`
	plan, err := parseSDKStdio(strings.NewReader(live))
	if err != nil {
		t.Fatalf("live opt-in must parse, gating happens at collect: %v", err)
	}
	if !plan.live {
		t.Error("live opt-in lost, want the gated seam")
	}
	// The plan carries no usable claim, so collection must fail closed on the
	// claim gate before any credential resolves or any provider is built. The
	// stubbed factory fails the test if the gate lets the claim through.
	previous := newLiveProviderFactory
	newLiveProviderFactory = func(context.Context, string) (collector.PageProviderFactory, error) {
		t.Error("provider factory reached with an unauthorized claim, want fail-closed")
		return collector.LiveProviderFactory{}, nil
	}
	defer func() { newLiveProviderFactory = previous }()
	if _, err := collectStdioPlan(plan); err == nil {
		t.Error("live collection served an unauthorized claim, want fail-closed")
	} else if !strings.Contains(err.Error(), "collector_kind") {
		t.Errorf("live error = %v, want the claim gate", err)
	}
}

func TestLocalModeRejectsMultiTarget(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	targets := `[{"tenant_id":"t","scope_kind":"subscription","provider_scope_id":"s"},{"tenant_id":"t","scope_kind":"tenant","provider_scope_id":"s"}]`
	err := run([]string{"--pages", "../../testdata/resources_page2.json", "--targets", targets}, nil, &stdout, &stderr)
	if err == nil {
		t.Error("multi-target local run accepted, want exactly-one-target")
	}
}

func TestLocalModeLiveFlagFailsClosed(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	err := run([]string{"--live"}, nil, &stdout, &stderr)
	if err == nil {
		t.Error("--live served, want ErrLiveProviderGated")
	} else if !strings.Contains(err.Error(), "gated") {
		t.Errorf("--live error = %v, want the gated seam", err)
	}
}

func TestLocalModeInputFlagParity(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	args := []string{"--input", "../../testdata/resources_page2.json", "--collector-instance-id", "azure-instance-1"}
	if err := run(args, nil, &stdout, &stderr); err != nil {
		t.Fatalf("run --input error = %v; stderr = %s", err, stderr.String())
	}
	var result sdk.Result
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not an SDK result: %v", err)
	}
	if result.State != sdk.ResultComplete {
		t.Errorf("State = %q, want complete", result.State)
	}
	if len(result.Facts) == 0 {
		t.Error("--input run emitted no facts")
	}
	if !strings.Contains(stderr.String(), `"fixture_only":true`) {
		t.Errorf("stderr health line lacks the fixture_only label: %s", stderr.String())
	}
}

func TestLocalModeInputFlagGuards(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	if err := run([]string{"--input", ""}, nil, &stdout, &stderr); err == nil {
		t.Error("blank --input accepted, want error")
	}
	if err := run([]string{"--input", "../../testdata/resources_page2.json", "--pages", "../../testdata/resources_page1.json"}, nil, &stdout, &stderr); err == nil {
		t.Error("conflicting --input and --pages accepted, want error")
	} else if !strings.Contains(err.Error(), "mutually exclusive") {
		t.Errorf("conflict error = %v, want mutually exclusive", err)
	}
}
