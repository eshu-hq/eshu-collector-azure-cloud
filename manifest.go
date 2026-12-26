// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	_ "embed"
	"fmt"

	sdk "github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/conformance"
	"gopkg.in/yaml.v3"
)

// ManifestYAML is the embedded collector manifest (manifest.yaml) that the
// seed installer stamps with the deployed image reference at install time.
//
//go:embed manifest.yaml
var ManifestYAML []byte

// ManifestDocument decodes the shipped component manifest. It is the single
// source of truth the binary and the suite both derive the host contract
// from, so the validated output can never drift from the declared manifest.
func ManifestDocument() (conformance.Manifest, error) {
	return decodeManifestDocument(ManifestYAML)
}

func decodeManifestDocument(raw []byte) (conformance.Manifest, error) {
	var manifest conformance.Manifest
	if err := yaml.Unmarshal(raw, &manifest); err != nil {
		return conformance.Manifest{}, fmt.Errorf("embedded manifest.yaml is invalid: %w", err)
	}
	return manifest, nil
}

// ManifestContract derives the SDK host contract from the shipped component
// manifest. The binary validates its own output against this contract before
// writing it to stdout.
func ManifestContract() (sdk.Contract, error) {
	return manifestContractFromYAML(ManifestYAML)
}

func manifestContractFromYAML(raw []byte) (sdk.Contract, error) {
	manifest, err := decodeManifestDocument(raw)
	if err != nil {
		return sdk.Contract{}, err
	}
	return manifest.Contract(), nil
}
