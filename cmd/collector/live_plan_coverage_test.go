// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	collector "github.com/eshu-hq/eshu-collector-azure-cloud"
	"github.com/eshu-hq/eshu-sdk/collector/marker"
)

func TestSingleLiveCredentialRefShapes(t *testing.T) {
	t.Parallel()

	if _, err := singleLiveCredentialRef(nil); err == nil {
		t.Error("targetless live run credentialed, want the targets gate")
	}
	blank := []collector.TargetConfig{{CredentialRef: ""}}
	if _, err := singleLiveCredentialRef(blank); err == nil {
		t.Error("blank credential reference accepted, want the name gate")
	}
	shared := []collector.TargetConfig{{CredentialRef: "spn"}, {CredentialRef: "spn"}}
	if got, err := singleLiveCredentialRef(shared); err != nil || got != "spn" {
		t.Errorf("shared credential = (%q, %v)", got, err)
	}
}

func TestCollectLivePlanFactoryError(t *testing.T) {
	// No t.Parallel: this test swaps the package-global live factory, so it
	// runs sequentially like the other factory-swapping tests.
	previous := newLiveProviderFactory
	newLiveProviderFactory = func(context.Context, string) (collector.PageProviderFactory, error) {
		return nil, errors.New("factory boom")
	}
	t.Cleanup(func() { newLiveProviderFactory = previous })
	plan := stdioPlan{
		collectorID: "azure-instance-1",
		targets:     liveTestTargets(),
		live:        true,
		limits:      collector.DefaultResourceUse(),
		claim:       liveTestClaim(),
	}
	if _, err := collectLivePlan(context.Background(), plan, marker.Key{}); err == nil {
		t.Error("factory error collected, want the build gate")
	}
}

func TestCollectLivePlanEnforcesLimits(t *testing.T) {
	// No t.Parallel: the stub factory swaps the package-global live factory.
	stub := stubLiveFactoryWithPages(t, "../../testdata/resources_page1.json", "../../testdata/resources_page2.json")
	stubLiveProviderFactory(t, stub, nil)
	keyFile := t.TempDir() + "/redaction.key"
	if err := os.WriteFile(keyFile, []byte("live-limits-test-redaction-key-material"), 0o600); err != nil {
		t.Fatal(err)
	}
	key, err := loadKeyFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	plan := stdioPlan{
		collectorID: "azure-instance-1",
		targets:     liveTestTargets(),
		live:        true,
		limits:      collector.ResourceUse{MaxRecordsPerClaim: 1, MaxPayloadBytes: 1 << 20, ClaimTimeoutSeconds: 300},
		claim:       liveTestClaim(),
	}
	if _, err := collectLivePlan(context.Background(), plan, key); err == nil {
		t.Error("over-limit live run collected, want the record gate")
	}
	smallPayload := plan
	smallPayload.limits = collector.ResourceUse{MaxPayloadBytes: 10, ClaimTimeoutSeconds: 300}
	if _, err := collectLivePlan(context.Background(), smallPayload, key); err == nil {
		t.Error("over-byte live run collected, want the payload gate")
	}
}

func TestDefaultLiveProviderFactoryBuildsOffline(t *testing.T) {
	// No t.Parallel: the ambient-credential constructor reads the process
	// environment, so this test owns the env for its duration.
	t.Setenv("AZURE_TENANT_ID", "tenant-abc")
	t.Setenv("AZURE_CLIENT_ID", "client-abc")
	t.Setenv("AZURE_CLIENT_SECRET", "secret-abc")
	factory, err := defaultLiveProviderFactory(context.Background(), "azure-read-only-spn")
	if err != nil {
		t.Fatalf("defaultLiveProviderFactory() error = %v, want an offline-built factory", err)
	}
	live, ok := factory.(collector.LiveProviderFactory)
	if !ok {
		t.Fatalf("factory = %T, want the read-only live provider factory", factory)
	}
	if live.ResourceGraphClient == nil {
		t.Error("ResourceGraphClient is nil, want the injected SDK client")
	}
}

func TestDefaultLiveProviderFactoryRequiresCredentialRef(t *testing.T) {
	t.Parallel()

	if _, err := defaultLiveProviderFactory(context.Background(), ""); err == nil {
		t.Error("blank credential reference built a live factory, want the name gate")
	} else if !strings.Contains(err.Error(), "credential_ref") {
		t.Errorf("error = %v, want the credential gate", err)
	}
}
