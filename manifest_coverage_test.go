// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"strings"
	"testing"

	sdk "github.com/eshu-hq/eshu-sdk/collector"
)

func TestManifestDocumentDecodesShippedContract(t *testing.T) {
	t.Parallel()

	manifest, err := ManifestDocument()
	if err != nil {
		t.Fatalf("ManifestDocument() error = %v, want the embedded manifest to decode", err)
	}
	if len(manifest.Spec.EmittedFacts) == 0 {
		t.Fatal("embedded manifest declares no emitted facts")
	}
	kinds := map[string]bool{}
	for _, family := range manifest.Spec.EmittedFacts {
		if family.Kind == "" {
			t.Error("embedded manifest declares a blank fact kind")
		}
		kinds[family.Kind] = true
	}
	for _, kind := range azureKinds {
		if !kinds[kind] {
			t.Errorf("embedded manifest omits emitted kind %q", kind)
		}
	}
	if manifest.Spec.Telemetry.MetricsPrefix != "eshu_dp_azure_" {
		t.Errorf("embedded manifest telemetry.metricsPrefix = %q, want %q", manifest.Spec.Telemetry.MetricsPrefix, "eshu_dp_azure_")
	}
}

func TestManifestContractMatchesManifestDocument(t *testing.T) {
	t.Parallel()

	manifest, err := ManifestDocument()
	if err != nil {
		t.Fatal(err)
	}
	contract, err := ManifestContract()
	if err != nil {
		t.Fatalf("ManifestContract() error = %v, want nil", err)
	}
	if contract.ProtocolVersion != sdk.ProtocolVersionV1Alpha1 {
		t.Errorf("ProtocolVersion = %q, want the host contract version", contract.ProtocolVersion)
	}
	if len(contract.Facts) != len(manifest.Spec.EmittedFacts) {
		t.Errorf("contract facts = %d, manifest facts = %d, want the binary to validate its own declared output",
			len(contract.Facts), len(manifest.Spec.EmittedFacts))
	}
	declared := map[string]bool{}
	for _, family := range contract.Facts {
		declared[family.Kind] = true
	}
	for _, kind := range azureKinds {
		if !declared[kind] {
			t.Errorf("manifest contract omits emitted kind %q", kind)
		}
	}
}

func TestManifestContractReturnsErrorOnInvalidYAML(t *testing.T) {
	t.Parallel()

	_, err := manifestContractFromYAML([]byte(":\t: [unterminated"))
	if err == nil {
		t.Fatal("manifestContractFromYAML(invalid) error = nil, want decode error")
	}
	if !strings.Contains(err.Error(), "embedded manifest.yaml is invalid") {
		t.Errorf("error = %v, want wrapped manifest decode error", err)
	}
}
