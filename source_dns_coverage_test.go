// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	sdk "github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/factschema"
)

func TestSourceNextGuards(t *testing.T) {
	t.Parallel()

	broken := &Source{Config: Config{}}
	if _, _, err := broken.Next(context.Background()); err == nil {
		t.Error("invalid config swept, want the validation gate")
	}
	nilFactory := &Source{Config: Config{CollectorInstanceID: "azure-instance-1", Targets: []TargetConfig{testTarget()}}}
	if _, _, err := nilFactory.Next(context.Background()); err == nil {
		t.Error("nil factory swept, want the factory gate")
	}
	boom := errors.New("factory boom")
	failing := &Source{
		Config:          Config{CollectorInstanceID: "azure-instance-1", Targets: []TargetConfig{testTarget()}},
		ProviderFactory: PageProviderFactoryFunc(func(context.Context, Boundary, TargetConfig) (PageProvider, error) { return nil, boom }),
	}
	if _, _, err := failing.Next(context.Background()); err == nil {
		t.Error("factory error swept, want the build gate")
	}
	nilProvider := &Source{
		Config:          Config{CollectorInstanceID: "azure-instance-1", Targets: []TargetConfig{testTarget()}},
		ProviderFactory: PageProviderFactoryFunc(func(context.Context, Boundary, TargetConfig) (PageProvider, error) { return nil, nil }),
	}
	if _, _, err := nilProvider.Next(context.Background()); err == nil {
		t.Error("nil provider swept, want the nil-provider gate")
	}
	scanFail := &Source{
		Config:          Config{CollectorInstanceID: "azure-instance-1", Targets: []TargetConfig{testTarget()}},
		ProviderFactory: StaticFixtureFactory(errorPageProvider{err: errors.New("page boom")}),
		Metrics:         NewCountingMetrics(),
	}
	if _, _, err := scanFail.Next(context.Background()); err == nil {
		t.Error("failing scan swept, want the collection error")
	}
}

func TestSourceCollectGuards(t *testing.T) {
	t.Parallel()

	provider := mustFixtureProvider(t, "testdata/resources_page2.json")
	config := Config{CollectorInstanceID: "azure-instance-1", Targets: []TargetConfig{testTarget()}}
	source := &Source{Config: config, ProviderFactory: StaticFixtureFactory(provider)}
	broken := testClaim()
	broken.CollectorKind = "nope"
	if _, err := source.Collect(context.Background(), broken); err == nil {
		t.Error("wrong collector_kind collected, want rejection")
	}
	broken = testClaim()
	broken.SourceSystem = "nope"
	if _, err := source.Collect(context.Background(), broken); err == nil {
		t.Error("wrong source_system collected, want rejection")
	}
	broken = testClaim()
	broken.InstanceID = "nope"
	if _, err := source.Collect(context.Background(), broken); err == nil {
		t.Error("wrong instance collected, want rejection")
	}
	broken = testClaim()
	broken.Scope.ID = ""
	if _, err := source.Collect(context.Background(), broken); err == nil {
		t.Error("blank scope collected, want rejection")
	}
	broken = testClaim()
	broken.GenerationID = ""
	if _, err := source.Collect(context.Background(), broken); err == nil {
		t.Error("blank generation collected, want rejection")
	}
	broken = testClaim()
	broken.FencingToken = ""
	if _, err := source.Collect(context.Background(), broken); err == nil {
		t.Error("blank fencing token collected, want rejection")
	}
	badConfig := &Source{Config: Config{}, ProviderFactory: StaticFixtureFactory(provider)}
	if _, err := badConfig.Collect(context.Background(), testClaim()); err == nil {
		t.Error("invalid config collected, want the validation gate")
	}
	nilFactory := &Source{Config: config}
	if _, err := nilFactory.Collect(context.Background(), testClaim()); err == nil {
		t.Error("nil factory collected, want the factory gate")
	}
	failingFactory := &Source{
		Config: config,
		ProviderFactory: PageProviderFactoryFunc(func(context.Context, Boundary, TargetConfig) (PageProvider, error) {
			return nil, errors.New("build boom")
		}),
	}
	if _, err := failingFactory.Collect(context.Background(), testClaim()); err == nil {
		t.Error("factory error collected, want the build gate")
	}
	scanFail := &Source{
		Config:          config,
		ProviderFactory: StaticFixtureFactory(errorPageProvider{err: errors.New("page boom")}),
	}
	if _, err := scanFail.Collect(context.Background(), testClaim()); err == nil {
		t.Error("failing scan collected, want the collection error")
	}
}

func TestSourceCollectWithoutMetrics(t *testing.T) {
	t.Parallel()

	provider := mustFixtureProvider(t, "testdata/resources_page2.json")
	config := Config{CollectorInstanceID: "azure-instance-1", Targets: []TargetConfig{testTarget()}}
	// A nil Metrics runs meter-free: claims still commit and warnings still
	// record as partial without touching any counter.
	source := &Source{Config: config, ProviderFactory: StaticFixtureFactory(provider), Clock: testObservedAt}
	result, err := source.Collect(context.Background(), testClaim())
	if err != nil {
		t.Fatal(err)
	}
	if result.State != sdk.ResultComplete {
		t.Errorf("State = %q, want complete without metrics", result.State)
	}
}

func TestSourceGenerationIDShapes(t *testing.T) {
	t.Parallel()

	source := &Source{}
	at := time.Date(2026, time.June, 9, 12, 0, 0, 0, time.UTC)
	first := source.generationID("scope-1", at)
	if !strings.HasPrefix(first, "azure:") {
		t.Errorf("generationID = %q, want the azure-prefixed fingerprint", first)
	}
	if again := source.generationID("scope-1", at); again != first {
		t.Error("generationID drifted at the same instant, want convergence")
	}
	pinned := &Source{GenerationIDFunc: func(string, time.Time) string { return "pinned-1" }}
	if got := pinned.generationID("scope-1", at); got != "pinned-1" {
		t.Errorf("generationID = %q, want the pinned id", got)
	}
	blank := &Source{GenerationIDFunc: func(string, time.Time) string { return "  " }}
	if got := blank.generationID("scope-1", at); got != first {
		t.Errorf("blank func generationID = %q, want the fingerprint fallback %q", got, first)
	}
}

func TestCollectedGenerationResultShapes(t *testing.T) {
	t.Parallel()

	claim := testClaim()
	full := CollectedGeneration{ScopeID: claim.Scope.ID, GenerationID: "generation-1"}
	result := full.Result(claim, time.Time{})
	if result.State != sdk.ResultComplete {
		t.Errorf("State = %q, want complete for warning-free evidence", result.State)
	}
	if result.Generation.ObservedAt.IsZero() {
		t.Error("ObservedAt is zero, want the now fallback")
	}
	partial := CollectedGeneration{ScopeID: claim.Scope.ID, GenerationID: "generation-1", Scan: ScanResult{Partial: true, WarningCount: 1}}
	if got := partial.Result(claim, testObservedAt()); got.State != sdk.ResultPartial {
		t.Errorf("State = %q, want partial for warning evidence", got.State)
	}
}

func TestDNSRecordEnvelopeErrorCases(t *testing.T) {
	t.Parallel()

	key := testRedactionKey(t)
	if _, err := NewDNSRecordEnvelope(DNSRecordObservation{}, key); err == nil {
		t.Error("empty observation built, want the boundary gate")
	}
	if _, err := NewDNSRecordEnvelope(DNSRecordObservation{Boundary: testBoundary(), ZoneARMResourceID: "z"}, testZeroKey()); err == nil {
		t.Error("keyless DNS record built, want the key gate")
	}
	noZone := DNSRecordObservation{Boundary: testBoundary(), RecordType: "A", RecordName: "www"}
	if _, err := NewDNSRecordEnvelope(noZone, key); err == nil {
		t.Error("zoneless DNS record built, want the zone gate")
	}
	noType := DNSRecordObservation{Boundary: testBoundary(), ZoneARMResourceID: "z", RecordName: "www"}
	if _, err := NewDNSRecordEnvelope(noType, key); err == nil {
		t.Error("typeless DNS record built, want the type gate")
	}
	noName := DNSRecordObservation{Boundary: testBoundary(), ZoneARMResourceID: "z", RecordType: "A"}
	if _, err := NewDNSRecordEnvelope(noName, key); err == nil {
		t.Error("nameless DNS record built, want the name gate")
	}
	badZone := DNSRecordObservation{Boundary: testBoundary(), ZoneARMResourceID: "not-an-arm-id", RecordType: "A", RecordName: "www"}
	if _, err := NewDNSRecordEnvelope(badZone, key); err == nil {
		t.Error("unparseable zone built, want the identity gate")
	}
	negativeTTL := DNSRecordObservation{
		Boundary:          testBoundary(),
		ZoneARMResourceID: "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-dns/providers/Microsoft.Network/dnsZones/example.invalid",
		RecordType:        "A",
		RecordName:        "www",
		Targets:           []string{"10.0.0.1"},
		TTLSeconds:        -1,
	}
	if _, err := NewDNSRecordEnvelope(negativeTTL, key); err == nil {
		t.Error("negative TTL built, want the payload bound")
	}
	// More targets than the per-fact bound truncate instead of failing.
	var many []string
	for i := 0; i < maxDNSRecordTargets+5; i++ {
		many = append(many, "10.2.0."+strings.Repeat("x", i+1))
	}
	truncated := DNSRecordObservation{
		Boundary:          testBoundary(),
		ZoneARMResourceID: "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-dns/providers/Microsoft.Network/dnsZones/example.invalid",
		RecordType:        "A",
		RecordName:        "www",
		Targets:           many,
		TTLSeconds:        300,
	}
	fact, err := NewDNSRecordEnvelope(truncated, key)
	if err != nil {
		t.Fatal(err)
	}
	if fact.Payload["target_truncated"] != true {
		t.Errorf("target_truncated = %v, want true past the bound", fact.Payload["target_truncated"])
	}
	if got, truncated := fingerprintDNSTargets(nil, "A", key); got != nil || truncated {
		t.Errorf("blank targets fingerprints = (%v, %v), want (nil, false)", got, truncated)
	}
}

func TestImageReferenceEnvelopeErrorCases(t *testing.T) {
	t.Parallel()

	key := testRedactionKey(t)
	if _, err := NewImageReferenceEnvelope(ImageReferenceObservation{}, key); err == nil {
		t.Error("empty observation built, want the boundary gate")
	}
	if _, err := NewImageReferenceEnvelope(ImageReferenceObservation{Boundary: testBoundary(), OwningARMResourceID: liveTestVMID}, testZeroKey()); err == nil {
		t.Error("keyless image reference built, want the key gate")
	}
	noOwner := ImageReferenceObservation{Boundary: testBoundary(), ImageReference: "img:1"}
	if _, err := NewImageReferenceEnvelope(noOwner, key); err == nil {
		t.Error("ownerless image reference built, want the owner gate")
	}
	badOwner := ImageReferenceObservation{Boundary: testBoundary(), OwningARMResourceID: "not-an-arm-id", ImageReference: "img:1"}
	if _, err := NewImageReferenceEnvelope(badOwner, key); err == nil {
		t.Error("unparseable owner built, want the identity gate")
	}
	digestOnly := ImageReferenceObservation{Boundary: testBoundary(), OwningARMResourceID: liveTestVMID, ImageDigest: "sha256:abc"}
	fact, err := NewImageReferenceEnvelope(digestOnly, key)
	if err != nil {
		t.Fatal(err)
	}
	if fact.Payload["tag_digest_confidence"] != ImageConfidenceDigest {
		t.Errorf("confidence = %v, want digest for a digest-only reference", fact.Payload["tag_digest_confidence"])
	}
}

func TestResourceChangeEnvelopeErrorCases(t *testing.T) {
	t.Parallel()

	key := testRedactionKey(t)
	if _, err := NewResourceChangeEnvelope(ResourceChangeObservation{}, key); err == nil {
		t.Error("empty observation built, want the boundary gate")
	}
	if _, err := NewResourceChangeEnvelope(ResourceChangeObservation{Boundary: testBoundary(), TargetARMResourceID: liveTestVMID}, testZeroKey()); err == nil {
		t.Error("keyless change built, want the key gate")
	}
	noTarget := ResourceChangeObservation{Boundary: testBoundary(), ChangeType: ChangeTypeCreated, ChangeTime: testObservedAt()}
	if _, err := NewResourceChangeEnvelope(noTarget, key); err == nil {
		t.Error("targetless change built, want the target gate")
	}
	noTime := ResourceChangeObservation{Boundary: testBoundary(), TargetARMResourceID: liveTestVMID, ChangeType: ChangeTypeCreated}
	if _, err := NewResourceChangeEnvelope(noTime, key); err == nil {
		t.Error("timeless change built, want the time gate")
	}
	badTarget := ResourceChangeObservation{Boundary: testBoundary(), TargetARMResourceID: "not-an-arm-id", ChangeType: ChangeTypeCreated, ChangeTime: testObservedAt()}
	if _, err := NewResourceChangeEnvelope(badTarget, key); err == nil {
		t.Error("unparseable target built, want the identity gate")
	}
	for _, changeType := range []string{"create", "CREATE", "update", "delete", "DELETED"} {
		if _, err := normalizeChangeType(changeType); err != nil {
			t.Errorf("normalizeChangeType(%q) error = %v", changeType, err)
		}
	}
	if got, truncated := boundedChangedPropertyPaths(nil); got != nil || truncated {
		t.Errorf("blank paths = (%v, %v), want (nil, false)", got, truncated)
	}
}

func TestPayloadNumberBounds(t *testing.T) {
	t.Parallel()

	if _, err := nonNegativeInt32PayloadValue("field", -1); err == nil {
		t.Error("negative value accepted, want the bound")
	}
	if _, err := nonNegativeInt32PayloadValue("field", 1<<31); err == nil {
		t.Error("overflowing value accepted, want the bound")
	}
	if _, err := nonNegativeInt32PayloadCount("field", -1); err == nil {
		t.Error("negative count accepted, want the bound")
	}
	if _, err := nonNegativeInt32PayloadCount("field", 1<<31); err == nil {
		t.Error("overflowing count accepted, want the bound")
	}
	if got, err := nonNegativeInt32PayloadValue("field", 7); err != nil || got != 7 {
		t.Errorf("value = (%d, %v), want (7, nil)", got, err)
	}
}

func TestNormalizeStableValueShapes(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, time.June, 9, 12, 0, 0, 0, time.UTC)
	if got, _ := normalizeStableValue(at).(string); got != "2026-06-09T12:00:00Z" {
		t.Errorf("time normalization = %v", got)
	}
	nested := map[string]any{"when": at, "list": []any{at, "x"}, "names": []string{"b", "a"}}
	first := stableID("t", nested)
	if second := stableID("t", nested); first != second {
		t.Error("stableID drifted on identical input")
	}
	if first == stableID("t", map[string]any{"other": true}) {
		t.Error("stableID collided across identities")
	}
}

func TestFixtureProviderResourceChangesGuards(t *testing.T) {
	t.Parallel()

	if _, err := StaticFixtureFactory(nil).PageProvider(context.Background(), testBoundary(), testTarget()); err == nil {
		t.Error("nil static provider served, want the factory gate")
	}
	provider := NewFixtureResourceChangesPageProvider(map[string]ResourceChangesPage{}, ScopeAccess{})
	if _, err := provider.NextResourceChangesPage(context.Background(), "missing"); err == nil {
		t.Error("missing changes page served, want an explicit gap error")
	}
	if calls := provider.Calls(); len(calls) != 1 {
		t.Errorf("calls = %v, want the attempted token recorded", calls)
	}
	plain := NewFixtureResourceChangesPageProvider(map[string]ResourceChangesPage{}, ScopeAccess{Partial: true})
	if access := plain.ScopeAccess(context.Background()); !access.Partial {
		t.Error("ScopeAccess lost the partial report")
	}
}

func TestResourceRowGuards(t *testing.T) {
	t.Parallel()

	none := ResourceRow{Identity: map[string]any{"type": "None"}}
	if none.HasIdentity() {
		t.Error("None identity reported, want false")
	}
	blank := ResourceRow{Identity: map[string]any{}}
	if blank.HasIdentity() {
		t.Error("typeless identity reported, want false")
	}
	typed := ResourceRow{Identity: map[string]any{"type": "SystemAssigned"}}
	if !typed.HasIdentity() {
		t.Error("SystemAssigned identity missed, want true")
	}
	nonString := ResourceRow{Identity: map[string]any{"type": 42}}
	if nonString.HasIdentity() {
		t.Error("non-string identity type reported, want false")
	}
	if got := (ResourceRow{SKU: map[string]any{"name": "Standard_D2s_v3"}}).SKUClass(); got != "Standard_D2s_v3" {
		t.Errorf("SKUClass = %q, want the name fallback", got)
	}
	if got := (ResourceRow{}).SKUClass(); got != "" {
		t.Errorf("SKUClass = %q, want empty", got)
	}
	if got := (ResourceRow{Timestamp: "not-a-time"}).ProviderTime(); got != nil {
		t.Errorf("ProviderTime = %v, want nil for invalid timestamps", got)
	}
	if got := (ResourceRow{}).ProviderTime(); got != nil {
		t.Errorf("ProviderTime = %v, want nil for blank timestamps", got)
	}
}

func TestChangeObservationActorless(t *testing.T) {
	t.Parallel()

	observation := ResourceChangeObservation{
		Boundary:            testBoundary(),
		TargetARMResourceID: liveTestVMID,
		ChangeType:          ChangeTypeUpdated,
		ChangeTime:          testObservedAt(),
	}
	fact, err := NewResourceChangeEnvelope(observation, testRedactionKey(t))
	if err != nil {
		t.Fatal(err)
	}
	if fact.Kind != factschema.FactKindAzureResourceChange {
		t.Errorf("Kind = %q", fact.Kind)
	}
	if _, ok := fact.Payload["actor_fingerprint"]; ok {
		t.Error("actorless change carries a fingerprint, want absence")
	}
}
