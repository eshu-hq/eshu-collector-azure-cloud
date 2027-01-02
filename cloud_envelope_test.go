// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	sdk "github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/factschema"
)

func TestCanonicalCloudResourceEnvelopeRoundTripAndRedaction(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, time.June, 9, 11, 30, 0, 0, time.UTC)
	obs := testObservation()
	obs.ProviderTime = &at
	obs.RawExtension = map[string]any{
		"provisioningState": "Succeeded",
		"adminPassword":     "super-secret-pw",
	}

	first, err := NewCloudResourceEnvelope(obs)
	if err != nil {
		t.Fatalf("NewCloudResourceEnvelope() error = %v", err)
	}
	second, err := NewCloudResourceEnvelope(obs)
	if err != nil {
		t.Fatalf("second NewCloudResourceEnvelope() error = %v", err)
	}
	if first.Kind != factschema.FactKindCloudResource || first.SchemaVersion != CloudResourceSchemaVersion {
		t.Fatalf("kind/version = %q/%q", first.Kind, first.SchemaVersion)
	}
	if first.SourceConfidence != sdk.SourceConfidenceReported {
		t.Errorf("SourceConfidence = %q", first.SourceConfidence)
	}
	if first.StableKey == "" || first.StableKey != second.StableKey {
		t.Errorf("StableKey not deterministic: %q vs %q", first.StableKey, second.StableKey)
	}

	decoded, err := factschema.DecodeCloudResource(factschema.Envelope{
		FactKind:      first.Kind,
		SchemaVersion: first.SchemaVersion,
		Payload:       first.Payload,
	})
	if err != nil {
		t.Fatalf("DecodeCloudResource() error = %v", err)
	}
	if decoded.Provider != CollectorKind {
		t.Errorf("Provider = %q, want %q", decoded.Provider, CollectorKind)
	}
	if decoded.AccountID != obs.Identity.SubscriptionID {
		t.Errorf("AccountID = %q, want %q", decoded.AccountID, obs.Identity.SubscriptionID)
	}
	if decoded.ResourceID != obs.ARMResourceID || decoded.ResourceType != obs.Identity.ResourceType {
		t.Errorf("ResourceID/Type = %q/%q", decoded.ResourceID, decoded.ResourceType)
	}
	if decoded.State == nil || *decoded.State != "Succeeded" {
		t.Errorf("State = %v, want Succeeded", decoded.State)
	}
	raw, err := json.Marshal(first.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "super-secret-pw") {
		t.Errorf("cloud.resource leaked redacted secret: %s", raw)
	}

	// Re-derives identity when omitted and falls back to ProviderScopeID if subscription is blank.
	blank := obs
	blank.Identity = ARMIdentity{}
	if _, err := NewCloudResourceEnvelope(blank); err != nil {
		t.Errorf("blank identity error = %v", err)
	}
	fallbackAcct := obs
	fallbackAcct.Identity.SubscriptionID = ""
	fallbackFact, err := NewCloudResourceEnvelope(fallbackAcct)
	if err != nil {
		t.Fatalf("fallback account error = %v", err)
	}
	if fallbackFact.Payload["account_id"] != obs.Boundary.ProviderScopeID {
		t.Errorf("fallback account_id = %v, want %q", fallbackFact.Payload["account_id"], obs.Boundary.ProviderScopeID)
	}
}

func TestCanonicalCloudRelationshipEnvelopeRoundTrip(t *testing.T) {
	t.Parallel()

	obs := RelationshipObservation{
		Boundary:            testBoundary(),
		SourceARMResourceID: "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-net/providers/Microsoft.Network/virtualNetworks/vnet-core/subnets/web",
		TargetARMResourceID: "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-net/providers/Microsoft.Network/virtualNetworks/vnet-core",
		RelationshipType:    "managed_by",
	}
	first, err := NewCloudRelationshipEnvelope(obs)
	if err != nil {
		t.Fatalf("NewCloudRelationshipEnvelope() error = %v", err)
	}
	second, err := NewCloudRelationshipEnvelope(obs)
	if err != nil {
		t.Fatalf("second NewCloudRelationshipEnvelope() error = %v", err)
	}
	if first.Kind != factschema.FactKindCloudRelationship || first.StableKey != second.StableKey {
		t.Fatalf("kind=%q stable keys=%q/%q", first.Kind, first.StableKey, second.StableKey)
	}
	decoded, err := factschema.DecodeCloudRelationship(factschema.Envelope{
		FactKind:      first.Kind,
		SchemaVersion: first.SchemaVersion,
		Payload:       first.Payload,
	})
	if err != nil {
		t.Fatalf("DecodeCloudRelationship() error = %v", err)
	}
	if decoded.Provider != CollectorKind || decoded.RelationshipType != "managed_by" {
		t.Errorf("decoded = %+v", decoded)
	}
	if decoded.SourceResourceID != obs.SourceARMResourceID || decoded.TargetResourceID != obs.TargetARMResourceID {
		t.Errorf("endpoints mismatch: %+v", decoded)
	}
	if decoded.SupportState == nil || *decoded.SupportState != RelationshipSupportSupported {
		t.Errorf("SupportState = %v, want supported", decoded.SupportState)
	}
}

func TestCanonicalCloudTagObservationEnvelopeRoundTripAndRedaction(t *testing.T) {
	t.Parallel()

	key := testRedactionKey(t)
	obs := testObservation()
	obs.Tags = map[string]string{"env": "prod", "secretTag": "top-secret-tag-val"}

	first, err := NewCloudTagObservationEnvelope(obs, key)
	if err != nil {
		t.Fatalf("NewCloudTagObservationEnvelope() error = %v", err)
	}
	second, err := NewCloudTagObservationEnvelope(obs, key)
	if err != nil {
		t.Fatalf("second NewCloudTagObservationEnvelope() error = %v", err)
	}
	if first.Kind != factschema.FactKindCloudTagObservation || first.StableKey != second.StableKey {
		t.Fatalf("kind=%q stable keys=%q/%q", first.Kind, first.StableKey, second.StableKey)
	}
	decoded, err := factschema.DecodeCloudTagObservation(factschema.Envelope{
		FactKind:      first.Kind,
		SchemaVersion: first.SchemaVersion,
		Payload:       first.Payload,
	})
	if err != nil {
		t.Fatalf("DecodeCloudTagObservation() error = %v", err)
	}
	if decoded.Provider != CollectorKind || len(decoded.TagValueFingerprints) != 2 {
		t.Errorf("decoded = %+v", decoded)
	}
	for k, fp := range decoded.TagValueFingerprints {
		if !strings.HasPrefix(fp, "redacted:hmac-sha256:") {
			t.Errorf("fingerprint[%s] = %q, want keyed marker", k, fp)
		}
	}
	raw, err := json.Marshal(first.Payload)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"top-secret-tag-val", "prod"} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("cloud.tag_observation leaked raw tag value %q: %s", forbidden, raw)
		}
	}
	blank := obs
	blank.Identity = ARMIdentity{}
	if _, err := NewCloudTagObservationEnvelope(blank, key); err != nil {
		t.Errorf("blank identity tag envelope error = %v", err)
	}
}

func TestCanonicalCloudDNSRecordEnvelopeRoundTripAndRedaction(t *testing.T) {
	t.Parallel()

	key := testRedactionKey(t)
	obs := DNSRecordObservation{
		Boundary:          testBoundary(),
		ZoneARMResourceID: "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-dns/providers/Microsoft.Network/dnsZones/example.test",
		RecordType:        "cname",
		RecordName:        "secret-api.example.test",
		Targets:           []string{"backend-secret.internal.test"},
		TTLSeconds:        300,
		SourceRecordID:    "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-dns/providers/Microsoft.Network/dnsZones/example.test/CNAME/secret-api.example.test",
	}
	first, err := NewCloudDNSRecordEnvelope(obs, key)
	if err != nil {
		t.Fatalf("NewCloudDNSRecordEnvelope() error = %v", err)
	}
	second, err := NewCloudDNSRecordEnvelope(obs, key)
	if err != nil {
		t.Fatalf("second NewCloudDNSRecordEnvelope() error = %v", err)
	}
	if first.Kind != factschema.FactKindCloudDNSRecord || first.StableKey != second.StableKey {
		t.Fatalf("kind=%q stable keys=%q/%q", first.Kind, first.StableKey, second.StableKey)
	}
	decoded, err := factschema.DecodeCloudDNSRecord(factschema.Envelope{
		FactKind:      first.Kind,
		SchemaVersion: first.SchemaVersion,
		Payload:       first.Payload,
	})
	if err != nil {
		t.Fatalf("DecodeCloudDNSRecord() error = %v", err)
	}
	if decoded.Provider != CollectorKind || decoded.RecordType != "CNAME" || decoded.ZoneID != obs.ZoneARMResourceID {
		t.Errorf("decoded = %+v", decoded)
	}
	if decoded.RecordName != nil || len(decoded.Targets) > 0 {
		t.Errorf("plaintext name/targets leaked in decoded struct: %+v", decoded)
	}
	if decoded.RecordNameFingerprint == nil || !strings.HasPrefix(*decoded.RecordNameFingerprint, "redacted:hmac-sha256:") {
		t.Errorf("RecordNameFingerprint = %v, want keyed marker", decoded.RecordNameFingerprint)
	}
	if decoded.TargetRedacted == nil || !*decoded.TargetRedacted {
		t.Errorf("TargetRedacted = %v, want true", decoded.TargetRedacted)
	}
	raw, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"secret-api.example.test", "backend-secret.internal.test"} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("cloud.dns_record leaked plaintext %q: %s", forbidden, raw)
		}
	}
}

func TestCanonicalCloudWarningEnvelopeRoundTrip(t *testing.T) {
	t.Parallel()

	obs := WarningObservation{
		Boundary:            testBoundary(),
		WarningKind:         WarningPermissionHidden,
		Retryable:           true,
		HiddenResourceCount: 3,
		Message:             "  some   hidden  ",
	}
	first, err := NewCloudWarningEnvelope(obs)
	if err != nil {
		t.Fatalf("NewCloudWarningEnvelope() error = %v", err)
	}
	second, err := NewCloudWarningEnvelope(obs)
	if err != nil {
		t.Fatalf("second NewCloudWarningEnvelope() error = %v", err)
	}
	if first.Kind != factschema.FactKindCloudWarning || first.StableKey != second.StableKey {
		t.Fatalf("kind=%q stable keys=%q/%q", first.Kind, first.StableKey, second.StableKey)
	}
	decoded, err := factschema.DecodeCloudWarning(factschema.Envelope{
		FactKind:      first.Kind,
		SchemaVersion: first.SchemaVersion,
		Payload:       first.Payload,
	})
	if err != nil {
		t.Fatalf("DecodeCloudWarning() error = %v", err)
	}
	if decoded.Provider != CollectorKind || decoded.WarningKind != WarningPermissionHidden || decoded.Outcome != OutcomePartial {
		t.Errorf("decoded = %+v", decoded)
	}
	if decoded.HiddenCount == nil || *decoded.HiddenCount != 3 {
		t.Errorf("HiddenCount = %v, want 3", decoded.HiddenCount)
	}
	if decoded.Message == nil || *decoded.Message != "some hidden" {
		t.Errorf("Message = %v, want sanitized", decoded.Message)
	}
}

func TestCanonicalCloudEnvelopeBuildersFailClosed(t *testing.T) {
	t.Parallel()

	key := testRedactionKey(t)
	obs := testObservation()

	// cloud.resource guards
	if _, err := NewCloudResourceEnvelope(ResourceObservation{}); err == nil {
		t.Error("empty resource observation succeeded")
	}
	noArm := obs
	noArm.ARMResourceID = ""
	if _, err := NewCloudResourceEnvelope(noArm); err == nil {
		t.Error("missing arm_resource_id succeeded")
	}
	badArm := obs
	badArm.ARMResourceID = "not-an-arm-id"
	badArm.Identity = ARMIdentity{}
	if _, err := NewCloudResourceEnvelope(badArm); err == nil {
		t.Error("bad arm_resource_id succeeded")
	}

	// cloud.tag_observation guards
	if _, err := NewCloudTagObservationEnvelope(ResourceObservation{}, key); err == nil {
		t.Error("empty tag observation succeeded")
	}
	if _, err := NewCloudTagObservationEnvelope(obs, testZeroKey()); err == nil {
		t.Error("keyless cloud tag observation succeeded")
	}
	if _, err := NewCloudTagObservationEnvelope(noArm, key); err == nil {
		t.Error("missing arm_resource_id tag observation succeeded")
	}
	if _, err := NewCloudTagObservationEnvelope(badArm, key); err == nil {
		t.Error("bad arm_resource_id tag observation succeeded")
	}
	untagged := obs
	untagged.Tags = nil
	if _, err := NewCloudTagObservationEnvelope(untagged, key); err == nil {
		t.Error("untagged cloud tag observation succeeded")
	}

	// cloud.relationship guards
	if _, err := NewCloudRelationshipEnvelope(RelationshipObservation{}); err == nil {
		t.Error("empty relationship succeeded")
	}
	if _, err := NewCloudRelationshipEnvelope(RelationshipObservation{Boundary: testBoundary()}); err == nil {
		t.Error("missing source relationship succeeded")
	}
	if _, err := NewCloudRelationshipEnvelope(RelationshipObservation{Boundary: testBoundary(), SourceARMResourceID: obs.ARMResourceID}); err == nil {
		t.Error("missing target relationship succeeded")
	}
	if _, err := NewCloudRelationshipEnvelope(RelationshipObservation{Boundary: testBoundary(), SourceARMResourceID: obs.ARMResourceID, TargetARMResourceID: obs.ARMResourceID}); err == nil {
		t.Error("missing type relationship succeeded")
	}
	if _, err := NewCloudRelationshipEnvelope(RelationshipObservation{Boundary: testBoundary(), SourceARMResourceID: obs.ARMResourceID, TargetARMResourceID: obs.ARMResourceID, RelationshipType: "managed_by", SupportState: "bogus"}); err == nil {
		t.Error("invalid support state relationship succeeded")
	}
	if _, err := NewCloudRelationshipEnvelope(RelationshipObservation{Boundary: testBoundary(), SourceARMResourceID: "bad-arm", TargetARMResourceID: obs.ARMResourceID, RelationshipType: "managed_by"}); err == nil {
		t.Error("bad source arm relationship succeeded")
	}

	// cloud.dns_record guards
	zoneID := "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-dns/providers/Microsoft.Network/dnsZones/example.test"
	if _, err := NewCloudDNSRecordEnvelope(DNSRecordObservation{}, key); err == nil {
		t.Error("empty dns observation succeeded")
	}
	if _, err := NewCloudDNSRecordEnvelope(DNSRecordObservation{Boundary: testBoundary()}, testZeroKey()); err == nil {
		t.Error("keyless dns observation succeeded")
	}
	if _, err := NewCloudDNSRecordEnvelope(DNSRecordObservation{Boundary: testBoundary()}, key); err == nil {
		t.Error("missing zone dns observation succeeded")
	}
	if _, err := NewCloudDNSRecordEnvelope(DNSRecordObservation{Boundary: testBoundary(), ZoneARMResourceID: zoneID}, key); err == nil {
		t.Error("missing type dns observation succeeded")
	}
	if _, err := NewCloudDNSRecordEnvelope(DNSRecordObservation{Boundary: testBoundary(), ZoneARMResourceID: zoneID, RecordType: "A"}, key); err == nil {
		t.Error("missing name dns observation succeeded")
	}
	if _, err := NewCloudDNSRecordEnvelope(DNSRecordObservation{Boundary: testBoundary(), ZoneARMResourceID: "bad-zone", RecordType: "A", RecordName: "a"}, key); err == nil {
		t.Error("bad zone dns observation succeeded")
	}
	if _, err := NewCloudDNSRecordEnvelope(DNSRecordObservation{Boundary: testBoundary(), ZoneARMResourceID: zoneID, RecordType: "A", RecordName: "a", TTLSeconds: -1}, key); err == nil {
		t.Error("negative ttl dns observation succeeded")
	}

	// cloud.warning guards
	if _, err := NewCloudWarningEnvelope(WarningObservation{}); err == nil {
		t.Error("empty warning observation succeeded")
	}
	if _, err := NewCloudWarningEnvelope(WarningObservation{Boundary: testBoundary()}); err == nil {
		t.Error("missing warning kind succeeded")
	}
	if _, err := NewCloudWarningEnvelope(WarningObservation{Boundary: testBoundary(), WarningKind: WarningStale, HiddenResourceCount: -1}); err == nil {
		t.Error("negative hidden count warning succeeded")
	}
}
