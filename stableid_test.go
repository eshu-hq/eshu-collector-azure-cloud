// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"testing"
	"time"

	sdkidentity "github.com/eshu-hq/eshu-sdk/factschema/identity"
)

// TestStableIDMatchesInTreeGoldens proves the shared SDK stable-id encoding
// (eshu-sdk/factschema/identity.StableID, which replaced this satellite's
// copy) is byte-identical to the shared Eshu derivation: the same (factType,
// identity) inputs as the in-tree oracle produce the same ids. Stable keys are
// the convergence contract for idempotent re-emission, so this parity is
// load-bearing, not cosmetic.
func TestStableIDMatchesInTreeGoldens(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		factType string
		identity map[string]any
		want     string
	}{
		{
			name:     "documentation section identity",
			factType: "documentation_section",
			identity: map[string]any{
				"document_id": "doc:confluence:12345",
				"revision_id": "17",
				"section_id":  "section:deployment",
			},
			want: "c02b58aad94108e01009dae9e17f789aa644aafa58d28780cbc803aa3d3da6fc",
		},
		{
			name:     "aws resource identity",
			factType: "aws_resource",
			identity: map[string]any{
				"account_id": "111122223333",
				"arn":        "arn:aws:s3:::example-bucket",
				"region":     "us-east-1",
			},
			want: "0d30a784e7a8eeefa058bc98a048eb56659409ad2cf2bc18284c2da969548301",
		},
		{
			name:     "empty identity still yields an id",
			factType: "empty_identity",
			identity: map[string]any{},
			want:     "0d9d6eec7c0474da6346f8c0827ac4813a7846b2d667af98676a1dd156f8db62",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := sdkidentity.StableID(test.factType, test.identity); got != test.want {
				t.Fatalf("identity.StableID(%q, ...) = %q, want in-tree golden %q", test.factType, got, test.want)
			}
		})
	}
}

// TestStableIDNormalizesShapes pins the normalization the satellite's stable
// keys depend on: times fold to UTC RFC3339Nano, and []string equals []any.
func TestStableIDNormalizesShapes(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, time.June, 9, 12, 0, 0, 0, time.FixedZone("x", 3600))
	got := sdkidentity.StableID("t", map[string]any{"when": at, "list": []any{at, "x"}, "names": []string{"b", "a"}})
	want := sdkidentity.StableID("t", map[string]any{"when": "2026-06-09T11:00:00Z", "list": []any{"2026-06-09T11:00:00Z", "x"}, "names": []any{"b", "a"}})
	if got != want {
		t.Fatalf("StableID did not normalize time and string-slice shapes: %q != %q", got, want)
	}
	if got == sdkidentity.StableID("t", map[string]any{"other": true}) {
		t.Fatal("StableID collided across identities")
	}
}
