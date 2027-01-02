// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	sdk "github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/conformance"
	"github.com/eshu-hq/eshu-sdk/factschema"
	"github.com/eshu-hq/eshu-sdk/factschema/fixturepack"
)

// pinned*Version constants record the immutable SDK contract pins this
// satellite builds against. They mirror go.mod; the test below keeps them from
// drifting so a dependency bump is always deliberate.
const (
	pinnedCollectorVersion       = "v0.6.1"
	pinnedFactschemaVersion      = "v0.5.0"
	pinnedOtelVersion            = "v0.1.0"
	pinnedRuntimeContractVersion = "v0.6.1"
)

// TestPinnedContractVersions proves the module pins the exact immutable SDK
// versions and uses zero replace directives. A bump must update both go.mod
// and these constants together.
func TestPinnedContractVersions(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		"github.com/eshu-hq/eshu-sdk/collector " + pinnedCollectorVersion,
		"github.com/eshu-hq/eshu-sdk/factschema " + pinnedFactschemaVersion,
		"github.com/eshu-hq/eshu-sdk/otel " + pinnedOtelVersion,
		"github.com/eshu-hq/eshu-sdk/runtimecontract " + pinnedRuntimeContractVersion,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("go.mod lacks the pinned contract %q", want)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "replace") {
			t.Errorf("go.mod must not contain replace directives: %q", line)
		}
	}
}

// TestPinnedFixturePackPassesConformance proves the collector pins the
// fixture-pack version (the factschema module version) and validates payload
// shape against the exact schemas the target reducer release decodes: the
// pack's valid payload passes and its invalid payload fails closed.
func TestPinnedFixturePackPassesConformance(t *testing.T) {
	t.Parallel()

	schemas := azurePayloadSchemas(t)
	for _, kind := range []string{
		factschema.FactKindAzureCloudResource,
		factschema.FactKindCloudResource,
		factschema.FactKindCloudRelationship,
		factschema.FactKindCloudTagObservation,
		factschema.FactKindCloudDNSRecord,
		factschema.FactKindCloudWarning,
	} {
		if _, ok := schemas[kind]; !ok {
			t.Fatalf("pinned fixture pack ships no schema for %s", kind)
		}
	}

	for _, kind := range []string{factschema.FactKindAzureCloudResource, factschema.FactKindCloudResource} {
		validPayload, ok := fixturepack.ValidPayload(kind)
		if !ok {
			t.Fatalf("pinned fixture pack ships no valid payload for %s", kind)
		}
		if report := conformance.Run(pinnedRequestForKind(t, kind, validPayload, schemas)); !report.OK() {
			t.Fatalf("pinned valid payload (%s): findings = %#v, want passed", kind, report.Findings)
		}

		invalidPayload, ok := fixturepack.InvalidPayload(kind)
		if !ok {
			t.Fatalf("pinned fixture pack ships no invalid payload for %s", kind)
		}
		report := conformance.Run(pinnedRequestForKind(t, kind, invalidPayload, schemas))
		if report.OK() {
			t.Fatalf("pinned invalid payload (%s): report OK = true, want failed closed", kind)
		}
		if !hasFinding(report, conformance.FindingPayloadSchemaInvalid) {
			t.Fatalf("pinned invalid payload (%s): findings = %#v, want payload_schema_invalid", kind, report.Findings)
		}
	}
}

func pinnedRequestForKind(t *testing.T, kind string, payload map[string]any, schemas map[string]json.RawMessage) conformance.Request {
	t.Helper()

	observedAt := testObservedAt()
	manifest := loadManifest(t)
	result := sdk.Result{
		ProtocolVersion: sdk.ProtocolVersionV1Alpha1,
		State:           sdk.ResultComplete,
		Claim:           testClaim(),
		Generation:      sdk.Generation{ID: "generation-1", ObservedAt: observedAt},
		Facts: []sdk.Fact{{
			Kind:             kind,
			SchemaVersion:    "1.0.0",
			StableKey:        "azure:resource:1",
			SourceConfidence: sdk.SourceConfidenceReported,
			ObservedAt:       observedAt,
			SourceRef: sdk.SourceRef{
				SourceSystem: SourceSystem,
				ScopeID:      testClaim().Scope.ID,
				GenerationID: "generation-1",
				FactKey:      "azure:resource:1",
				URI:          "https://management.azure.com/",
				RecordID:     "record-1",
			},
			Payload: payload,
		}},
	}
	coreFacts, reserved := coreTestAuthorization(t)
	return conformance.Request{Manifest: manifest, Fixtures: []sdk.Result{result}, Mode: conformance.ModeFixture, PayloadSchemas: schemas, CoreFacts: coreFacts, ReservedFactKinds: reserved}
}

func hasFinding(report conformance.Report, code conformance.FindingCode) bool {
	for _, finding := range report.Findings {
		if finding.Code == code {
			return true
		}
	}
	return false
}
