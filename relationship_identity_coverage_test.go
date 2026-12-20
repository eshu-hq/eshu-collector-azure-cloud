// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"testing"
)

func TestRelationshipEnvelopeErrorCases(t *testing.T) {
	t.Parallel()

	base := RelationshipObservation{
		Boundary:            testBoundary(),
		SourceARMResourceID: liveTestVMID,
		RelationshipType:    "managed_by",
		TargetARMResourceID: "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-app/providers/Microsoft.Compute/availabilitySets/as-1",
	}
	if _, err := NewRelationshipEnvelope(RelationshipObservation{Boundary: testBoundary()}); err == nil {
		t.Error("empty relationship built, want the source gate")
	}
	noTarget := base
	noTarget.TargetARMResourceID = ""
	if _, err := NewRelationshipEnvelope(noTarget); err == nil {
		t.Error("targetless relationship built, want the target gate")
	}
	noType := base
	noType.RelationshipType = ""
	if _, err := NewRelationshipEnvelope(noType); err == nil {
		t.Error("typeless relationship built, want the type gate")
	}
	badSource := base
	badSource.SourceARMResourceID = "not-an-arm-id"
	if _, err := NewRelationshipEnvelope(badSource); err == nil {
		t.Error("unparseable source built, want the identity gate")
	}
	// A non-ARM target is preserved verbatim instead of failing: the reducer
	// owns endpoint resolution.
	opaque := base
	opaque.TargetARMResourceID = "opaque-external-reference"
	fact, err := NewRelationshipEnvelope(opaque)
	if err != nil {
		t.Fatalf("opaque target error = %v, want best-effort preservation", err)
	}
	if fact.Payload["target_arm_resource_id"] != "opaque-external-reference" {
		t.Errorf("target = %v, want the raw reference", fact.Payload["target_arm_resource_id"])
	}
	for _, state := range []string{"", RelationshipSupportSupported, RelationshipSupportPartial, RelationshipSupportUnsupported} {
		candidate := base
		candidate.SupportState = state
		if _, err := NewRelationshipEnvelope(candidate); err != nil {
			t.Errorf("support_state %q error = %v", state, err)
		}
	}
}

func TestIdentityEnvelopeErrorCases(t *testing.T) {
	t.Parallel()

	key := testRedactionKey(t)
	if _, err := NewIdentityObservationEnvelope(IdentityObservation{}, key); err == nil {
		t.Error("empty observation built, want the boundary gate")
	}
	if _, err := NewIdentityObservationEnvelope(IdentityObservation{Boundary: testBoundary(), ARMResourceID: liveTestVMID}, testZeroKey()); err == nil {
		t.Error("keyless identity built, want the key gate")
	}
	noResource := IdentityObservation{Boundary: testBoundary(), IdentityType: IdentityTypeSystemAssigned, PrincipalID: "p"}
	if _, err := NewIdentityObservationEnvelope(noResource, key); err == nil {
		t.Error("resourceless identity built, want the resource gate")
	}
	noPrincipal := IdentityObservation{Boundary: testBoundary(), ARMResourceID: liveTestVMID, IdentityType: IdentityTypeSystemAssigned}
	if _, err := NewIdentityObservationEnvelope(noPrincipal, key); err == nil {
		t.Error("principal-less identity built, want the principal gate")
	}
	badARM := IdentityObservation{Boundary: testBoundary(), ARMResourceID: "not-an-arm-id", IdentityType: IdentityTypeSystemAssigned, PrincipalID: "p"}
	if _, err := NewIdentityObservationEnvelope(badARM, key); err == nil {
		t.Error("unparseable arm id built, want the identity gate")
	}
	for _, identityType := range []string{IdentityTypeSystemAssigned, IdentityTypeUserAssigned, IdentityTypeServicePrincipal, IdentityTypeRoleAssignment} {
		if _, err := normalizeIdentityType(identityType); err != nil {
			t.Errorf("normalizeIdentityType(%q) error = %v", identityType, err)
		}
	}
	if got := principalFingerprintPtr("r", "f", "", key); got != nil {
		t.Errorf("blank principal fingerprint = %v, want nil", got)
	}
}

func TestIdentityEmissionGuards(t *testing.T) {
	t.Parallel()

	boundary := testBoundary()
	if got := identityObservationsFromRow(boundary, ResourceRow{}); len(got) != 0 {
		t.Errorf("identity-less row observed %d identities, want none", len(got))
	}
	systemNoPrincipal := ResourceRow{Identity: map[string]any{"type": "SystemAssigned", "tenantId": "tenant-abc"}}
	if got := identityObservationsFromRow(boundary, systemNoPrincipal); len(got) != 0 {
		t.Errorf("principal-less system identity observed %d, want none", len(got))
	}
	nonStringTenant := ResourceRow{Identity: map[string]any{"type": "SystemAssigned", "principalId": "p", "tenantId": 42}}
	observations := identityObservationsFromRow(boundary, nonStringTenant)
	if len(observations) != 1 || observations[0].TenantID != "" {
		t.Errorf("non-string tenant observations = %+v, want one with a blank tenant", observations)
	}
	userBadEntries := ResourceRow{Identity: map[string]any{"userAssignedIdentities": map[string]any{
		"/x": "not-a-map",
		"/y": map[string]any{},
	}}}
	if got := userAssignedIdentityObservations(boundary, userBadEntries, ""); len(got) != 0 {
		t.Errorf("empty user-assigned entries observed %d, want none", len(got))
	}
	if got := userAssignedIdentityObservations(boundary, ResourceRow{}, ""); len(got) != 0 {
		t.Errorf("identity-less user-assigned observations = %v, want nil", got)
	}
	if got := userAssignedIdentityObservations(boundary, ResourceRow{Identity: map[string]any{"userAssignedIdentities": "nope"}}, ""); len(got) != 0 {
		t.Errorf("non-map user-assigned observations = %v, want nil", got)
	}
	if got := identityString(map[string]any{"type": 42}, "type"); got != "" {
		t.Errorf("identityString(non-string) = %q, want empty", got)
	}
	if _, ok := relationshipFromManagedBy(boundary, ResourceRow{}); ok {
		t.Error("ownerless row related, want no relationship")
	}
}
