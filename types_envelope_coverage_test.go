// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"strings"
	"testing"
	"time"
)

func validTarget() TargetConfig {
	return TargetConfig{
		TenantID:           "tenant-abc",
		ScopeKind:          ScopeKindSubscription,
		ProviderScopeID:    "11111111-1111-1111-1111-111111111111",
		ResourceTypeFamily: "Microsoft.Compute",
		LocationBucket:     "EastUS",
		CredentialRef:      "azure-read-only-spn",
		SourceURI:          "https://management.azure.com/",
	}
}

func TestConfigValidateGuards(t *testing.T) {
	t.Parallel()

	if err := (Config{}).Validate(); err == nil {
		t.Error("empty config validated, want the instance-id gate")
	}
	if err := (Config{CollectorInstanceID: "azure-instance-1"}).Validate(); err == nil {
		t.Error("targetless config validated, want the targets gate")
	}
	brokenTenant := validTarget()
	brokenTenant.TenantID = ""
	if err := (Config{CollectorInstanceID: "azure-instance-1", Targets: []TargetConfig{brokenTenant}}).Validate(); err == nil {
		t.Error("blank tenant validated, want the tenant gate")
	}
	brokenScope := validTarget()
	brokenScope.ScopeKind = "galaxy"
	if err := (Config{CollectorInstanceID: "azure-instance-1", Targets: []TargetConfig{brokenScope}}).Validate(); err == nil {
		t.Error("invalid scope_kind validated, want the scope gate")
	}
	blankScope := validTarget()
	blankScope.ScopeKind = ""
	if err := (Config{CollectorInstanceID: "azure-instance-1", Targets: []TargetConfig{blankScope}}).Validate(); err == nil {
		t.Error("blank scope_kind validated, want the scope gate")
	}
	brokenScopeID := validTarget()
	brokenScopeID.ProviderScopeID = ""
	if err := (Config{CollectorInstanceID: "azure-instance-1", Targets: []TargetConfig{brokenScopeID}}).Validate(); err == nil {
		t.Error("blank provider_scope_id validated, want the scope-id gate")
	}
	brokenLane := validTarget()
	brokenLane.SourceLane = "warp"
	if err := (Config{CollectorInstanceID: "azure-instance-1", Targets: []TargetConfig{brokenLane}}).Validate(); err == nil {
		t.Error("invalid source_lane validated, want the lane gate")
	}
	negative := validTarget()
	negative.FencingToken = -1
	if err := (Config{CollectorInstanceID: "azure-instance-1", Targets: []TargetConfig{negative}}).Validate(); err == nil {
		t.Error("negative fencing_token validated, want the token gate")
	}
	dupe := validTarget()
	if err := (Config{CollectorInstanceID: "azure-instance-1", Targets: []TargetConfig{dupe, dupe}}).Validate(); err == nil {
		t.Error("duplicate targets validated, want the dedupe gate")
	}
}

func TestConfigValidateDefaultsAndNormalizes(t *testing.T) {
	t.Parallel()

	target := validTarget()
	target.SourceLane = ""
	target.FencingToken = 0
	config := Config{CollectorInstanceID: "azure-instance-1", Targets: []TargetConfig{target}}
	if err := config.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want defaults applied", err)
	}
	validated, err := config.validated()
	if err != nil {
		t.Fatal(err)
	}
	got := validated.Targets[0]
	if got.SourceLane != SourceLaneResourceGraph {
		t.Errorf("SourceLane = %q, want the resource_graph default", got.SourceLane)
	}
	if got.FencingToken != 1 {
		t.Errorf("FencingToken = %d, want the default positive token", got.FencingToken)
	}
	if got.ResourceTypeFamily != "microsoft.compute" || got.LocationBucket != "eastus" {
		t.Errorf("normalized buckets = %q/%q, want lowercase", got.ResourceTypeFamily, got.LocationBucket)
	}
}

func TestScopeIDForTargetGuards(t *testing.T) {
	t.Parallel()

	broken := validTarget()
	broken.ScopeKind = "galaxy"
	if _, err := ScopeIDForTarget(broken); err == nil {
		t.Error("invalid target scoped an ID, want error")
	}
	empty := validTarget()
	empty.ResourceTypeFamily = ""
	empty.LocationBucket = ""
	scopeID, err := ScopeIDForTarget(empty)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(scopeID, ":all:all:") {
		t.Errorf("ScopeIDForTarget = %q, want empty buckets to collapse to all", scopeID)
	}
	if got := orAll("  "); got != "all" {
		t.Errorf("orAll(blank) = %q, want all", got)
	}
	if got := orAll("eastus"); got != "eastus" {
		t.Errorf("orAll(eastus) = %q", got)
	}
}

func TestValidScopeKindAndLane(t *testing.T) {
	t.Parallel()

	for _, kind := range []string{ScopeKindSubscription, ScopeKindManagementGroup, ScopeKindTenant} {
		if !validScopeKind(kind) {
			t.Errorf("validScopeKind(%q) = false", kind)
		}
	}
	if validScopeKind("galaxy") {
		t.Error("validScopeKind(galaxy) = true")
	}
	for _, lane := range []string{SourceLaneResourceGraph, SourceLaneResourceChanges, SourceLaneARMFallback} {
		if !validSourceLane(lane) {
			t.Errorf("validSourceLane(%q) = false", lane)
		}
	}
	if validSourceLane("warp") {
		t.Error("validSourceLane(warp) = true")
	}
}

func TestValidateBoundaryEveryRejection(t *testing.T) {
	t.Parallel()

	valid := testBoundary()
	cases := []struct {
		name   string
		mutate func(*Boundary)
		want   string
	}{
		{"collector", func(b *Boundary) { b.CollectorInstanceID = "" }, "collector_instance_id"},
		{"tenant", func(b *Boundary) { b.TenantID = "  " }, "tenant_id"},
		{"scope kind", func(b *Boundary) { b.ScopeKind = "galaxy" }, "scope_kind"},
		{"source lane", func(b *Boundary) { b.SourceLane = "warp" }, "source_lane"},
		{"scope id", func(b *Boundary) { b.ScopeID = "" }, "scope_id"},
		{"generation", func(b *Boundary) { b.GenerationID = "" }, "generation_id"},
		{"fencing zero", func(b *Boundary) { b.FencingToken = 0 }, "fencing_token"},
		{"fencing negative", func(b *Boundary) { b.FencingToken = -3 }, "fencing_token"},
	}
	for _, tc := range cases {
		boundary := valid
		tc.mutate(&boundary)
		if err := validateBoundary(boundary); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want %q", tc.name, err, tc.want)
		}
	}
	if err := validateBoundary(valid); err != nil {
		t.Errorf("validateBoundary(valid) error = %v", err)
	}
}

func TestSanitizeWarningMessageShapes(t *testing.T) {
	t.Parallel()

	if got := sanitizeWarningMessage("  multi   space\tmessage\n"); got != "multi space message" {
		t.Errorf("sanitizeWarningMessage = %q, want collapsed whitespace", got)
	}
	if got := sanitizeWarningMessage(""); got != "" {
		t.Errorf("sanitizeWarningMessage(empty) = %q", got)
	}
	long := strings.Repeat("a", 300)
	got := sanitizeWarningMessage(long)
	if len(got) != 240 || !strings.HasSuffix(got, "...") {
		t.Errorf("sanitizeWarningMessage(long) len = %d, want the 240-char truncation", len(got))
	}
}

func TestResourceEnvelopeErrorCases(t *testing.T) {
	t.Parallel()

	if _, err := NewResourceEnvelope(ResourceObservation{}); err == nil {
		t.Error("empty observation built, want the boundary gate")
	}
	broken := testObservation()
	broken.ARMResourceID = "not-an-arm-id"
	broken.Identity = ARMIdentity{}
	if _, err := NewResourceEnvelope(broken); err == nil {
		t.Error("unparseable arm id built, want the identity gate")
	}
	// A blank identity is re-derived from the ARM id so the envelope stays
	// usable on rows that carry no pre-parsed identity.
	blank := testObservation()
	blank.Identity = ARMIdentity{}
	if _, err := NewResourceEnvelope(blank); err != nil {
		t.Errorf("blank-identity envelope error = %v, want re-derivation", err)
	}
	// A zero observed-at falls back to now and a blank source URI falls back
	// to the default endpoint so the fact keeps a contract-valid reference.
	minimal := testObservation()
	minimal.Boundary.ObservedAt = time.Time{}
	minimal.SourceURI = ""
	fact, err := NewResourceEnvelope(minimal)
	if err != nil {
		t.Fatal(err)
	}
	if fact.ObservedAt.IsZero() {
		t.Error("ObservedAt is zero, want the now fallback")
	}
	if fact.SourceRef.URI != ResourceGraphEndpoint {
		t.Errorf("URI = %q, want the default endpoint", fact.SourceRef.URI)
	}
	if got := sourceRecordID("  candidate  ", "fallback"); got != "candidate" {
		t.Errorf("sourceRecordID = %q", got)
	}
	if got := sourceRecordID("", " fallback "); got != "fallback" {
		t.Errorf("sourceRecordID fallback = %q", got)
	}
	if got := cloneStringMap(nil); got != nil {
		t.Errorf("cloneStringMap(nil) = %v, want nil", got)
	}
}

func TestTagObservationEnvelopeErrorCases(t *testing.T) {
	t.Parallel()

	key := testRedactionKey(t)
	if _, err := NewTagObservationEnvelope(ResourceObservation{}, key); err == nil {
		t.Error("empty observation built, want the boundary gate")
	}
	broken := testObservation()
	broken.ARMResourceID = ""
	if _, err := NewTagObservationEnvelope(broken, key); err == nil {
		t.Error("missing arm id built, want error")
	}
	unparsed := testObservation()
	unparsed.ARMResourceID = "not-an-arm-id"
	unparsed.Identity = ARMIdentity{}
	if _, err := NewTagObservationEnvelope(unparsed, key); err == nil {
		t.Error("unparseable arm id built, want the identity gate")
	}
	blank := testObservation()
	blank.Identity = ARMIdentity{}
	if _, err := NewTagObservationEnvelope(blank, key); err != nil {
		t.Errorf("blank-identity tag envelope error = %v, want re-derivation", err)
	}
}

func TestWarningEnvelopeErrorCases(t *testing.T) {
	t.Parallel()

	if _, err := NewWarningEnvelope(WarningObservation{}); err == nil {
		t.Error("empty observation built, want the boundary gate")
	}
	negative := WarningObservation{
		Boundary:            testBoundary(),
		WarningKind:         WarningPermissionHidden,
		Outcome:             OutcomePartial,
		HiddenResourceCount: -1,
	}
	if _, err := NewWarningEnvelope(negative); err == nil {
		t.Error("negative hidden_resource_count built, want the payload bound")
	}
	huge := WarningObservation{
		Boundary:            testBoundary(),
		WarningKind:         WarningPermissionHidden,
		Outcome:             OutcomePartial,
		HiddenResourceCount: 1<<31 + 1,
	}
	if _, err := NewWarningEnvelope(huge); err == nil {
		t.Error("overflowing hidden_resource_count built, want the payload bound")
	}
	warning, err := NewWarningEnvelope(WarningObservation{
		Boundary:    testBoundary(),
		WarningKind: WarningStale,
		Outcome:     OutcomeStale,
		Retryable:   true,
		Message:     "  spaced   out  ",
	})
	if err != nil {
		t.Fatal(err)
	}
	if warning.Payload["message"] != "spaced out" {
		t.Errorf("message = %v, want sanitized", warning.Payload["message"])
	}
}

func TestTimeHelpers(t *testing.T) {
	t.Parallel()

	if got := timeStringPtr(nil); got != nil {
		t.Errorf("timeStringPtr(nil) = %v", got)
	}
	zero := time.Time{}
	if got := timeStringPtr(&zero); got != nil {
		t.Errorf("timeStringPtr(zero) = %v", got)
	}
	if got := timeOrNil(nil); got != nil {
		t.Errorf("timeOrNil(nil) = %v", got)
	}
	if got := timeOrNil(&zero); got != nil {
		t.Errorf("timeOrNil(zero) = %v", got)
	}
	at := time.Date(2026, time.June, 9, 12, 0, 0, 0, time.UTC)
	if got := timeStringPtr(&at); got == nil || *got == "" {
		t.Error("timeStringPtr(valid) is empty")
	}
	if got := timeOrNil(&at); got == nil {
		t.Error("timeOrNil(valid) is nil")
	}
}
