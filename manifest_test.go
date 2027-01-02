// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-sdk/collector/conformance"
	"github.com/eshu-hq/eshu-sdk/factschema"
	"github.com/eshu-hq/eshu-sdk/factschema/fixturepack"
	"gopkg.in/yaml.v3"
)

var (
	semverPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	digestPattern = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)
)

// azureManifestKinds is the emission contract: every azure_* and canonical
// cloud.* kind this satellite emits, each with a payloadSchemaRef that names
// the same kind.
var azureManifestKinds = []string{
	factschema.FactKindAzureCloudResource,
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
	factschema.FactKindCloudWarning,
}

func loadShippedManifest(t *testing.T) conformance.Manifest {
	t.Helper()
	raw, err := os.ReadFile("manifest.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var manifest conformance.Manifest
	if err := yaml.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("manifest.yaml: %v", err)
	}
	return manifest
}

// TestManifestReleaseContract pins the shipped ComponentPackage: identity,
// semver, core range, digest-pinned artifacts, payload schemas, reducer
// phases, and the telemetry prefix the host and grant path consume.
func TestManifestReleaseContract(t *testing.T) {
	t.Parallel()

	manifest := loadShippedManifest(t)
	if manifest.APIVersion != "eshu.dev/v1alpha1" {
		t.Fatalf("apiVersion = %q, want eshu.dev/v1alpha1", manifest.APIVersion)
	}
	if manifest.Kind != "ComponentPackage" {
		t.Fatalf("kind = %q, want ComponentPackage", manifest.Kind)
	}
	if manifest.Metadata.ID != "dev.eshu.collector.azure-cloud" {
		t.Fatalf("metadata.id = %q, want dev.eshu.collector.azure-cloud", manifest.Metadata.ID)
	}
	if !semverPattern.MatchString(manifest.Metadata.Version) {
		t.Fatalf("metadata.version = %q, want MAJOR.MINOR.PATCH", manifest.Metadata.Version)
	}
	if manifest.Metadata.Version != ComponentVersion {
		t.Fatalf("metadata.version = %q, want ComponentVersion %q", manifest.Metadata.Version, ComponentVersion)
	}
	if manifest.Spec.CompatibleCore != ">=0.1.1 <0.2.0" {
		t.Fatalf("compatibleCore = %q, want %q", manifest.Spec.CompatibleCore, ">=0.1.1 <0.2.0")
	}
	if len(manifest.Spec.Artifacts) == 0 {
		t.Fatal("spec.artifacts is empty")
	}
	for _, artifact := range manifest.Spec.Artifacts {
		if !digestPattern.MatchString(artifact.Image) {
			t.Fatalf("artifact image %q is not digest-pinned with @sha256:[0-9a-f]{64}", artifact.Image)
		}
		if strings.HasSuffix(artifact.Image, "@sha256:"+strings.Repeat("0", 64)) {
			t.Fatalf("artifact image %q still carries the all-zero placeholder digest", artifact.Image)
		}
	}
	if len(manifest.Spec.EmittedFacts) != len(azureManifestKinds) {
		t.Fatalf("emittedFacts = %d, want %d", len(manifest.Spec.EmittedFacts), len(azureManifestKinds))
	}
	got := make(map[string]string, len(manifest.Spec.EmittedFacts))
	for _, family := range manifest.Spec.EmittedFacts {
		got[family.Kind] = family.PayloadSchemaRef
	}
	for _, kind := range azureManifestKinds {
		ref, ok := got[kind]
		if !ok {
			t.Errorf("emittedFacts omits %q", kind)
			continue
		}
		if ref != kind {
			t.Errorf("%s payloadSchemaRef = %q, want %q", kind, ref, kind)
		}
		if _, ok := fixturepack.SchemaFor(kind); !ok {
			t.Errorf("pinned fixture pack ships no schema for %q", kind)
		}
	}
	phases := manifest.Spec.ConsumerContracts.Reducer.Phases
	if len(phases) == 0 {
		t.Fatal("spec.consumerContracts.reducer.phases is empty")
	}
	wantPhases := []string{"azure_resource_materialization", "dns_record_materialization"}
	if len(phases) != len(wantPhases) {
		t.Fatalf("reducer phases = %v, want %v", phases, wantPhases)
	}
	for i, want := range wantPhases {
		if phases[i] != want {
			t.Errorf("reducer phases[%d] = %q, want %q", i, phases[i], want)
		}
	}
	if manifest.Spec.Telemetry.MetricsPrefix == "" {
		t.Fatal("spec.telemetry.metricsPrefix is empty")
	}
	if manifest.Spec.Telemetry.MetricsPrefix != "eshu_dp_azure_" {
		t.Fatalf("metricsPrefix = %q, want eshu_dp_azure_", manifest.Spec.Telemetry.MetricsPrefix)
	}
}
