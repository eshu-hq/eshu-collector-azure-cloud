// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-sdk/factschema"
)

type errorPageProvider struct {
	err    error
	access ScopeAccess
}

func (m errorPageProvider) NextPage(context.Context, string) (ResourceGraphPage, error) {
	return ResourceGraphPage{}, m.err
}

func (m errorPageProvider) ScopeAccess(context.Context) ScopeAccess { return m.access }

type errorChangesProvider struct {
	*FixturePageProvider
	err error
}

func (m *errorChangesProvider) NextResourceChangesPage(context.Context, string) (ResourceChangesPage, error) {
	return ResourceChangesPage{}, m.err
}

func changesBoundary() Boundary {
	boundary := testBoundary()
	boundary.SourceLane = SourceLaneResourceChanges
	target := testTarget()
	target.SourceLane = SourceLaneResourceChanges
	scopeID, err := ScopeIDForTarget(target)
	if err != nil {
		panic(err)
	}
	boundary.ScopeID = scopeID
	return boundary
}

func TestCollectRejectsInvalidBoundary(t *testing.T) {
	t.Parallel()

	provider := mustFixtureProvider(t, "testdata/resources_page2.json")
	if _, err := NewCollector(provider, NewCountingMetrics()).Collect(context.Background(), Boundary{}); err == nil {
		t.Error("empty boundary collected, want the boundary gate")
	}
}

func TestCollectRejectsNilProvider(t *testing.T) {
	t.Parallel()

	if _, err := NewCollector(nil, NewCountingMetrics()).Collect(context.Background(), testBoundary()); err == nil {
		t.Error("nil provider collected, want the provider gate")
	}
}

func TestCollectAbortsOnPageError(t *testing.T) {
	t.Parallel()

	boom := errors.New("provider boom")
	collector := NewCollector(errorPageProvider{err: boom}, NewCountingMetrics())
	if _, err := collector.Collect(context.Background(), testBoundary()); err == nil {
		t.Error("page error collected, want an aborted scan")
	} else if !strings.Contains(err.Error(), "read resource graph page") {
		t.Errorf("error = %v, want the page-read wrap", err)
	}
}

func TestCollectAbortsOnCanceledContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	provider := mustFixtureProvider(t, "testdata/resources_page1.json")
	if _, err := NewCollector(provider, NewCountingMetrics()).Collect(ctx, testBoundary()); err == nil {
		t.Error("canceled context collected, want the context gate")
	}
}

func TestCollectResourceChangesRequiresRedactionKey(t *testing.T) {
	t.Parallel()

	provider, err := NewFixtureResourceChangesPageProviderFromFiles(ScopeAccess{}, "testdata/resourcechanges_page1.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewCollector(provider, NewCountingMetrics()).Collect(context.Background(), changesBoundary()); err == nil {
		t.Error("keyless resourcechanges collected, want the redaction-key gate")
	}
}

func TestCollectResourceChangesRequiresChangesProvider(t *testing.T) {
	t.Parallel()

	provider := mustFixtureProvider(t, "testdata/resources_page2.json")
	collector := NewCollector(provider, NewCountingMetrics(), WithRedactionKey(testRedactionKey(t)))
	if _, err := collector.Collect(context.Background(), changesBoundary()); err == nil {
		t.Error("resource provider served the changes lane, want the lane gate")
	}
}

func TestCollectResourceChangesAbortsOnPageError(t *testing.T) {
	t.Parallel()

	boom := errors.New("changes boom")
	base, err := NewFixtureResourceChangesPageProviderFromFiles(ScopeAccess{}, "testdata/resourcechanges_page1.json")
	if err != nil {
		t.Fatal(err)
	}
	collector := NewCollector(&errorChangesProvider{FixturePageProvider: base, err: boom}, NewCountingMetrics(), WithRedactionKey(testRedactionKey(t)))
	if _, err := collector.Collect(context.Background(), changesBoundary()); err == nil {
		t.Error("changes page error collected, want an aborted scan")
	} else if !strings.Contains(err.Error(), "read resource changes page") {
		t.Errorf("error = %v, want the changes page-read wrap", err)
	}
}

func TestCollectResourceChangesAbortsOnCanceledContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	provider, err := NewFixtureResourceChangesPageProviderFromFiles(ScopeAccess{}, "testdata/resourcechanges_page1.json")
	if err != nil {
		t.Fatal(err)
	}
	collector := NewCollector(provider, NewCountingMetrics(), WithRedactionKey(testRedactionKey(t)))
	if _, err := collector.Collect(ctx, changesBoundary()); err == nil {
		t.Error("canceled context collected, want the context gate")
	}
}

func TestCollectResourceChangesSkipTokenResumeAndTruncation(t *testing.T) {
	t.Parallel()

	first, err := ParseResourceChangesPage([]byte(`{"totalRecords":2,"count":1,"resultTruncated":"true","$skipToken":"next","data":[{
		"id":"change-1","properties":{"changeType":"Create",
		"targetResourceId":"/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-app/providers/Microsoft.Compute/virtualMachines/vm-web-01",
		"changeAttributes":{"timestamp":"2026-06-09T11:40:00Z"}}} ]}`))
	if err != nil {
		t.Fatal(err)
	}
	second, err := ParseResourceChangesPage([]byte(`{"totalRecords":2,"count":1,"resultTruncated":"false","$skipToken":"","data":[{
		"id":"change-2","properties":{"changeType":"Update",
		"targetResourceId":"/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-app/providers/Microsoft.Compute/virtualMachines/vm-web-01",
		"changeAttributes":{"timestamp":"2026-06-09T11:41:00Z"}}} ]}`))
	if err != nil {
		t.Fatal(err)
	}
	provider := NewFixtureResourceChangesPageProvider(map[string]ResourceChangesPage{"": first, "next": second}, ScopeAccess{})
	metrics := NewCountingMetrics()
	collector := NewCollector(provider, metrics, WithRedactionKey(testRedactionKey(t)))
	result, err := collector.Collect(context.Background(), changesBoundary())
	if err != nil {
		t.Fatal(err)
	}
	if result.PageCount != 2 || result.SkipTokenResumes != 1 {
		t.Errorf("pages = %d resumes = %d, want 2/1", result.PageCount, result.SkipTokenResumes)
	}
	if !result.Truncated {
		t.Error("Truncated = false, want true")
	}
	if result.ResourceChangeCount != 2 || result.WarningCount != 1 {
		t.Errorf("changes = %d warnings = %d, want 2/1 (truncation)", result.ResourceChangeCount, result.WarningCount)
	}
	if calls := provider.Calls(); len(calls) != 2 || calls[1] != "next" {
		t.Errorf("provider calls = %v, want resume on next", calls)
	}
	if got := metrics.Snapshot()["api_calls|subscription|resource_changes|resource_changes_list|success"]; got != 2 {
		t.Errorf("changes api_calls = %d, want 2", got)
	}
	// The resourcechanges lane emits partial-scope access the same way the
	// resources lane does.
	partial := NewFixtureResourceChangesPageProvider(
		map[string]ResourceChangesPage{"": second},
		ScopeAccess{Partial: true, Reason: "", Message: "some hidden"},
	)
	collector = NewCollector(partial, NewCountingMetrics(), WithRedactionKey(testRedactionKey(t)))
	result, err = collector.Collect(context.Background(), changesBoundary())
	if err != nil {
		t.Fatal(err)
	}
	if !result.Partial || result.WarningCount != 1 {
		t.Errorf("partial = %v warnings = %d, want merged partial evidence with the default reason", result.Partial, result.WarningCount)
	}
}

func TestEmitPageResourceChangesMarksUnparseableRows(t *testing.T) {
	t.Parallel()

	page, err := ParseResourceChangesPage([]byte(`{"totalRecords":1,"count":2,"resultTruncated":"false","$skipToken":"","data":[
		{"id":"good","properties":{"changeType":"Create",
		"targetResourceId":"/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-app/providers/Microsoft.Compute/virtualMachines/vm-web-01",
		"changeAttributes":{"timestamp":"2026-06-09T11:40:00Z"}}},
		{"id":"bad-time","properties":{"changeType":"Update",
		"targetResourceId":"/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-app/providers/Microsoft.Compute/virtualMachines/vm-web-01",
		"changeAttributes":{"timestamp":"not-a-time"}}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	provider := NewFixtureResourceChangesPageProvider(map[string]ResourceChangesPage{"": page}, ScopeAccess{})
	collector := NewCollector(provider, NewCountingMetrics(), WithRedactionKey(testRedactionKey(t)))
	result, err := collector.Collect(context.Background(), changesBoundary())
	if err != nil {
		t.Fatal(err)
	}
	if result.ResourceChangeCount != 1 || result.WarningCount != 1 {
		t.Errorf("changes = %d warnings = %d, want 1/1 (unparseable row is warning evidence)", result.ResourceChangeCount, result.WarningCount)
	}
	if len(result.Facts) < 2 {
		t.Fatalf("facts = %d, want at least 2 warning facts", len(result.Facts))
	}
	azureWarn := result.Facts[len(result.Facts)-2]
	cloudWarn := result.Facts[len(result.Facts)-1]
	if azureWarn.Kind != factschema.FactKindAzureCollectionWarning || azureWarn.Payload["warning_kind"] != WarningUnsupported {
		t.Errorf("penultimate fact = %q/%v, want the azure unsupported change warning", azureWarn.Kind, azureWarn.Payload["warning_kind"])
	}
	if cloudWarn.Kind != factschema.FactKindCloudWarning || cloudWarn.Payload["warning_kind"] != WarningUnsupported {
		t.Errorf("last fact = %q/%v, want the canonical cloud.warning unsupported change warning", cloudWarn.Kind, cloudWarn.Payload["warning_kind"])
	}
}

func TestEmitPageResourceChangesFailsOnMissingTarget(t *testing.T) {
	t.Parallel()

	page, err := ParseResourceChangesPage([]byte(`{"totalRecords":1,"count":1,"resultTruncated":"false","$skipToken":"","data":[
		{"id":"no-target","properties":{"changeType":"Create",
		"targetResourceId":"",
		"changeAttributes":{"timestamp":"2026-06-09T11:40:00Z"}}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	provider := NewFixtureResourceChangesPageProvider(map[string]ResourceChangesPage{"": page}, ScopeAccess{})
	collector := NewCollector(provider, NewCountingMetrics(), WithRedactionKey(testRedactionKey(t)))
	if _, err := collector.Collect(context.Background(), changesBoundary()); err == nil {
		t.Error("targetless change row collected, want the target gate")
	}
}

func TestParseResourceChangesPageRejectsMalformedJSON(t *testing.T) {
	t.Parallel()

	if _, err := ParseResourceChangesPage([]byte("{not json")); err == nil {
		t.Error("malformed JSON parsed, want error")
	}
	if _, err := NewFixtureResourceChangesPageProviderFromFiles(ScopeAccess{}); err == nil {
		t.Error("empty changes page list accepted, want error")
	}
	if _, err := NewFixtureResourceChangesPageProviderFromFiles(ScopeAccess{}, "testdata/does-not-exist.json"); err == nil {
		t.Error("missing changes page file accepted, want error")
	}
	provider, err := NewFixtureResourceChangesPageProviderFromFiles(ScopeAccess{}, "testdata/resourcechanges_empty.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.NextResourceChangesPage(context.Background(), "unknown-token"); err == nil {
		t.Error("unknown changes skip token served, want an explicit gap error")
	}
}

func TestResourceChangeRowGuards(t *testing.T) {
	t.Parallel()

	row := ResourceChangeRow{}
	if got := row.ChangeType(); got != "" {
		t.Errorf("ChangeType() = %q, want empty for unknown type", got)
	}
	if got := row.ChangeTime(); got != nil {
		t.Errorf("ChangeTime() = %v, want nil for blank timestamp", got)
	}
	row.Properties.ChangeAttributes.Timestamp = "not-a-time"
	if got := row.ChangeTime(); got != nil {
		t.Errorf("ChangeTime() = %v, want nil for invalid timestamp", got)
	}
	if got := row.TargetARMResourceID(); got != "" {
		t.Errorf("TargetARMResourceID() = %q, want empty", got)
	}
	pathsRow := ResourceChangeRow{}
	pathsRow.Properties.Changes = map[string]ResourcePropertyChange{
		"b": {PropertyName: "properties.b"},
		"a": {PropertyName: "properties.a"},
		"":  {PropertyName: ""},
		"c": {PropertyName: ""},
	}
	if got := pathsRow.ChangedPropertyPaths(); !equalStrings(got, []string{"c", "properties.a", "properties.b"}) {
		t.Errorf("ChangedPropertyPaths() = %v, want sorted dedupe of keys and names", got)
	}
	emptyPaths := ResourceChangeRow{}
	if got := emptyPaths.ChangedPropertyPaths(); got != nil {
		t.Errorf("ChangedPropertyPaths() = %v, want nil when empty", got)
	}
	badType := ResourceChangeRow{}
	badType.Properties.ChangeType = "fabricated"
	if _, err := badType.toObservation(testBoundary()); err == nil {
		t.Error("fabricated change type observed, want error")
	}
	noTime := ResourceChangeRow{}
	noTime.Properties.ChangeType = "create"
	if _, err := noTime.toObservation(testBoundary()); err == nil {
		t.Error("timestamp-less row observed, want the timestamp gate")
	}
}
