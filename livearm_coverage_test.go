// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestARMFallbackClientConstructors(t *testing.T) {
	t.Parallel()

	wrapped := NewAzureSDKARMFallbackClient(nil)
	if wrapped.client != nil {
		t.Error("wrapped ARM client is set, want the explicit nil injection")
	}
	if _, err := NewAzureSDKARMFallbackClientFromCredential("", stubTokenCredential{}, nil); err == nil {
		t.Error("blank subscription built a fallback client, want the subscription gate")
	}
	if _, err := NewAzureSDKARMFallbackClientFromCredential("11111111-1111-1111-1111-111111111111", nil, nil); err == nil {
		t.Error("nil credential built a fallback client, want the credential gate")
	}
	if _, err := NewAzureSDKARMFallbackClientFromCredential("11111111-1111-1111-1111-111111111111", stubTokenCredential{}, nil); err != nil {
		t.Errorf("explicit credential error = %v, want an injected client", err)
	}
	empty := AzureSDKARMFallbackClient{}
	if _, err := empty.GetResource(context.Background(), LiveARMFallbackRequest{}); err == nil {
		t.Error("nil ARM client read, want the client gate")
	}
}

func TestLiveARMFallbackPropertiesMapShapes(t *testing.T) {
	t.Parallel()

	extension, err := liveARMFallbackPropertiesMap(nil)
	if err != nil || extension != nil {
		t.Errorf("nil properties = (%v, %v), want (nil, nil)", extension, err)
	}
	input := map[string]any{"powerState": "running"}
	if extension, err := liveARMFallbackPropertiesMap(input); err != nil || extension["powerState"] != "running" {
		t.Errorf("map properties = (%v, %v)", extension, err)
	}
	type shaped struct {
		PowerState string `json:"powerState"`
	}
	if extension, err := liveARMFallbackPropertiesMap(shaped{PowerState: "running"}); err != nil || extension["powerState"] != "running" {
		t.Errorf("struct properties = (%v, %v)", extension, err)
	}
	if _, err := liveARMFallbackPropertiesMap("just-a-string"); err == nil {
		t.Error("scalar properties decoded, want the object gate")
	}
	if _, err := liveARMFallbackPropertiesMap(func() {}); err == nil {
		t.Error("unmarshalable properties marshaled, want the marshal gate")
	}
	// A value whose JSON is valid but not an object decodes to nothing usable.
	raw, err := json.Marshal("just-a-string")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err == nil {
		t.Error("scalar JSON decoded into an object, want the object gate")
	}
}

func TestNormalizeLiveARMFallbackRulesGuards(t *testing.T) {
	t.Parallel()

	if rules, err := normalizeLiveARMFallbackRules(nil); err != nil || rules != nil {
		t.Errorf("empty rules = (%v, %v), want (nil, nil)", rules, err)
	}
	noType := []LiveARMFallbackRule{{APIVersion: "2024-03-01", ExtensionFields: []string{"powerState"}}}
	if _, err := normalizeLiveARMFallbackRules(noType); err == nil {
		t.Error("typeless rule normalized, want the resource_type gate")
	}
	noVersion := []LiveARMFallbackRule{{ResourceType: "microsoft.compute/virtualmachines", ExtensionFields: []string{"powerState"}}}
	if _, err := normalizeLiveARMFallbackRules(noVersion); err == nil {
		t.Error("versionless rule normalized, want the api_version gate")
	}
	noFields := []LiveARMFallbackRule{{ResourceType: "microsoft.compute/virtualmachines", APIVersion: "2024-03-01"}}
	if _, err := normalizeLiveARMFallbackRules(noFields); err == nil {
		t.Error("fieldless rule normalized, want the fields gate")
	}
	blankFields := []LiveARMFallbackRule{{ResourceType: "microsoft.compute/virtualmachines", APIVersion: "2024-03-01", ExtensionFields: []string{"  ", ""}}}
	if _, err := normalizeLiveARMFallbackRules(blankFields); err == nil {
		t.Error("blank-field rule normalized, want the fields gate")
	}
	dupe := []LiveARMFallbackRule{liveARMRule(), liveARMRule()}
	if _, err := normalizeLiveARMFallbackRules(dupe); err == nil {
		t.Error("duplicate rules normalized, want the dupe gate")
	}
	if got := normalizedARMFallbackResourceType(" /Microsoft.Compute/VirtualMachines/ "); got != "microsoft.compute/virtualmachines" {
		t.Errorf("normalized type = %q", got)
	}
	fields := normalizedARMFallbackFields([]string{" powerState ", "", "powerState", "privateIPAddress"})
	if len(fields) != 2 || fields[0] != "powerState" {
		t.Errorf("normalized fields = %v, want trimmed dedupe", fields)
	}
	if got := normalizedLiveARMFallbackMaxExtensionBytes(0); got != maxLiveARMFallbackExtensionJSONBytes {
		t.Errorf("default max bytes = %d", got)
	}
	if got := normalizedLiveARMFallbackMaxExtensionBytes(128); got != 128 {
		t.Errorf("custom max bytes = %d", got)
	}
}

func TestApplyARMFallbacksGuards(t *testing.T) {
	t.Parallel()

	provider := &liveResourceGraphProvider{}
	if err := provider.applyARMFallbacks(context.Background(), &ResourceGraphPage{}); err != nil {
		t.Errorf("nil-client fallbacks error = %v, want nil", err)
	}
	provider = &liveResourceGraphProvider{armClient: &fakeLiveARMFallbackClient{}}
	if err := provider.applyARMFallbacks(context.Background(), &ResourceGraphPage{}); err != nil {
		t.Errorf("ruleless fallbacks error = %v, want nil", err)
	}
	rules, err := normalizeLiveARMFallbackRules([]LiveARMFallbackRule{liveARMRule()})
	if err != nil {
		t.Fatal(err)
	}
	provider = &liveResourceGraphProvider{armClient: &fakeLiveARMFallbackClient{}, armRules: rules}
	if err := provider.applyARMFallbacks(context.Background(), nil); err != nil {
		t.Errorf("nil-page fallbacks error = %v, want nil", err)
	}
}

func TestApplyARMFallbacksSkipsNonAllowlistedAndBadIDs(t *testing.T) {
	t.Parallel()

	rules, err := normalizeLiveARMFallbackRules([]LiveARMFallbackRule{liveARMRule()})
	if err != nil {
		t.Fatal(err)
	}
	arm := &fakeLiveARMFallbackClient{}
	provider := &liveResourceGraphProvider{armClient: arm, armRules: rules, armMaxExtensionBytes: maxLiveARMFallbackExtensionJSONBytes}
	page := &ResourceGraphPage{Rows: []ResourceRow{
		{ID: liveTestVMID, Type: "microsoft.storage/storageaccounts"},
		{ID: "not-an-arm-id", Type: "microsoft.compute/virtualmachines"},
	}}
	if err := provider.applyARMFallbacks(context.Background(), page); err != nil {
		t.Fatal(err)
	}
	if len(arm.calls) != 0 {
		t.Errorf("fallback calls = %d, want none for skipped rows", len(arm.calls))
	}
	access := provider.ScopeAccess(context.Background())
	if !access.Partial || access.Reason != WarningFallbackSkipped {
		t.Errorf("access = %+v, want the fallback_skipped partial report", access)
	}
}

func TestApplyARMFallbacksRejectsOversizedExtension(t *testing.T) {
	t.Parallel()

	rules, err := normalizeLiveARMFallbackRules([]LiveARMFallbackRule{liveARMRule()})
	if err != nil {
		t.Fatal(err)
	}
	arm := &fakeLiveARMFallbackClient{responses: []LiveARMFallbackResponse{{Extension: map[string]any{"powerState": "running"}}}}
	provider := &liveResourceGraphProvider{armClient: arm, armRules: rules, armMaxExtensionBytes: 1}
	page := &ResourceGraphPage{Rows: []ResourceRow{liveTestResourceRow(liveTestVMID, "microsoft.compute/virtualmachines", "eastus")}}
	if err := provider.applyARMFallbacks(context.Background(), page); err != nil {
		t.Fatal(err)
	}
	if _, ok := page.Rows[0].Properties["armFallback"]; ok {
		t.Error("oversized fallback merged, want the redaction partial instead")
	}
	if access := provider.ScopeAccess(context.Background()); !access.Partial || access.Reason != WarningRedaction {
		t.Errorf("access = %+v, want the redaction partial report", access)
	}
}

func TestApplyARMFallbacksCapsCallsPerPage(t *testing.T) {
	t.Parallel()

	rules, err := normalizeLiveARMFallbackRules([]LiveARMFallbackRule{liveARMRule()})
	if err != nil {
		t.Fatal(err)
	}
	responses := make([]LiveARMFallbackResponse, 0, maxLiveARMFallbackCallsPerPage)
	for i := 0; i < maxLiveARMFallbackCallsPerPage; i++ {
		responses = append(responses, LiveARMFallbackResponse{Extension: map[string]any{"powerState": "running"}})
	}
	arm := &fakeLiveARMFallbackClient{responses: responses}
	provider := &liveResourceGraphProvider{armClient: arm, armRules: rules, armMaxExtensionBytes: maxLiveARMFallbackExtensionJSONBytes}
	rows := make([]ResourceRow, 0, maxLiveARMFallbackCallsPerPage+1)
	for i := 0; i < maxLiveARMFallbackCallsPerPage+1; i++ {
		rows = append(rows, liveTestResourceRow(liveTestVMID, "microsoft.compute/virtualmachines", "eastus"))
	}
	page := &ResourceGraphPage{Rows: rows}
	if err := provider.applyARMFallbacks(context.Background(), page); err != nil {
		t.Fatal(err)
	}
	if len(arm.calls) != maxLiveARMFallbackCallsPerPage {
		t.Errorf("fallback calls = %d, want exactly the %d-call cap", len(arm.calls), maxLiveARMFallbackCallsPerPage)
	}
	if access := provider.ScopeAccess(context.Background()); !access.Partial || access.Reason != WarningFallbackCapped {
		t.Errorf("access = %+v, want the fallback_capped partial report", access)
	}
}

func TestQueryARMFallbackWithRetryShapes(t *testing.T) {
	t.Parallel()

	rules, err := normalizeLiveARMFallbackRules([]LiveARMFallbackRule{liveARMRule()})
	if err != nil {
		t.Fatal(err)
	}
	newProvider := func(arm LiveARMFallbackClient) *liveResourceGraphProvider {
		return &liveResourceGraphProvider{
			armClient:            arm,
			armRules:             rules,
			armMaxExtensionBytes: maxLiveARMFallbackExtensionJSONBytes,
			maxRetries:           2,
			backoffCap:           time.Millisecond,
			sleep:                func(context.Context, time.Duration) error { return nil },
			metrics:              NewCountingMetrics(),
			metricsBoundary:      Boundary{ScopeKind: ScopeKindSubscription, SourceLane: SourceLaneARMFallback},
		}
	}
	request := LiveARMFallbackRequest{ResourceID: liveTestVMID, ResourceType: "microsoft.compute/virtualmachines", APIVersion: "2024-03-01"}

	unsupported := &fakeLiveARMFallbackClient{errs: []error{liveProviderError{kind: liveProviderErrorUnsupported}}}
	var calls int
	if _, err := newProvider(unsupported).queryARMFallbackWithRetry(context.Background(), request, &calls); err == nil {
		t.Error("unsupported fallback retried to success, want the terminal error")
	}
	if calls != 1 {
		t.Errorf("calls = %d, want exactly 1 for a terminal class", calls)
	}

	throttledThenOK := &fakeLiveARMFallbackClient{
		errs:      []error{liveProviderError{kind: liveProviderErrorThrottled}, nil},
		responses: []LiveARMFallbackResponse{{Extension: map[string]any{}}},
	}
	calls = 0
	if _, err := newProvider(throttledThenOK).queryARMFallbackWithRetry(context.Background(), request, &calls); err != nil {
		t.Errorf("throttled-then-ok error = %v, want recovery", err)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2 with one retry", calls)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	calls = 0
	alwaysFail := &fakeLiveARMFallbackClient{errs: []error{errors.New("boom")}}
	if _, err := newProvider(alwaysFail).queryARMFallbackWithRetry(canceled, request, &calls); err == nil {
		t.Error("canceled retry succeeded, want the context error")
	}

	calls = maxLiveARMFallbackCallsPerPage
	if _, err := newProvider(alwaysFail).queryARMFallbackWithRetry(context.Background(), request, &calls); !errors.Is(err, errLiveARMFallbackCapHit) {
		t.Errorf("capped retry error = %v, want the cap sentinel", err)
	}
}

func TestQueryARMFallbackWithRetryHitsCapDuringBackoff(t *testing.T) {
	t.Parallel()

	rules, err := normalizeLiveARMFallbackRules([]LiveARMFallbackRule{liveARMRule()})
	if err != nil {
		t.Fatal(err)
	}
	errs := make([]error, 0, maxLiveARMFallbackCallsPerPage+1)
	for i := 0; i < maxLiveARMFallbackCallsPerPage+1; i++ {
		errs = append(errs, liveProviderError{kind: liveProviderErrorThrottled})
	}
	arm := &fakeLiveARMFallbackClient{errs: errs}
	provider := &liveResourceGraphProvider{
		armClient:            arm,
		armRules:             rules,
		armMaxExtensionBytes: maxLiveARMFallbackExtensionJSONBytes,
		maxRetries:           maxLiveARMFallbackCallsPerPage + 1,
		backoffCap:           time.Millisecond,
		sleep:                func(context.Context, time.Duration) error { return nil },
		metrics:              NewCountingMetrics(),
		metricsBoundary:      Boundary{ScopeKind: ScopeKindSubscription, SourceLane: SourceLaneARMFallback},
	}
	page := &ResourceGraphPage{Rows: []ResourceRow{liveTestResourceRow(liveTestVMID, "microsoft.compute/virtualmachines", "eastus")}}
	if err := provider.applyARMFallbacks(context.Background(), page); err != nil {
		t.Fatal(err)
	}
	// The per-page call cap stops the retry loop: exactly the cap number of
	// GETs issue and the page keeps partial evidence instead of failing.
	if len(arm.calls) != maxLiveARMFallbackCallsPerPage {
		t.Errorf("fallback calls = %d, want exactly the %d-call cap", len(arm.calls), maxLiveARMFallbackCallsPerPage)
	}
	if access := provider.ScopeAccess(context.Background()); !access.Partial {
		t.Errorf("access = %+v, want partial evidence after the cap", access)
	}
}

func TestLiveARMFallbackRetryDelayShapes(t *testing.T) {
	t.Parallel()

	if delay, ok := liveARMFallbackRetryDelay(liveProviderError{kind: liveProviderErrorThrottled, retryAfter: time.Second}); !ok || delay != time.Second {
		t.Errorf("throttled retry = (%v, %v), want (1s, true)", delay, ok)
	}
	if _, ok := liveARMFallbackRetryDelay(liveProviderError{kind: liveProviderErrorPermissionHidden}); ok {
		t.Error("permission-hidden fallback retries, want terminal")
	}
	if _, ok := liveARMFallbackRetryDelay(liveProviderError{kind: liveProviderErrorSkipTokenExpired}); ok {
		t.Error("skip-token fallback retries, want terminal")
	}
	if delay, ok := liveARMFallbackRetryDelay(context.DeadlineExceeded); !ok || delay != 0 {
		t.Errorf("deadline retry = (%v, %v), want (0, true)", delay, ok)
	}
	if _, ok := liveARMFallbackRetryDelay(errors.New("boom")); ok {
		t.Error("unknown fallback error retries, want terminal")
	}
}

func TestRecordARMFallbackAttemptShapes(t *testing.T) {
	t.Parallel()

	// A nil meter disables fallback call accounting without failing the run.
	(&liveResourceGraphProvider{}).recordARMFallbackAttempt(context.Background(), nil)
	metrics := NewCountingMetrics()
	provider := &liveResourceGraphProvider{metrics: metrics, metricsBoundary: Boundary{ScopeKind: ScopeKindSubscription, SourceLane: SourceLaneARMFallback}}
	provider.recordARMFallbackAttempt(context.Background(), nil)
	provider.recordARMFallbackAttempt(context.Background(), liveProviderError{kind: liveProviderErrorThrottled})
	provider.recordARMFallbackAttempt(context.Background(), liveProviderError{kind: liveProviderErrorPermissionHidden})
	provider.recordARMFallbackAttempt(context.Background(), errors.New("boom"))
	snapshot := metrics.Snapshot()
	if snapshot["api_calls|subscription|arm_fallback|arm_fallback_get|success"] != 1 {
		t.Errorf("success calls = %v", snapshot)
	}
	if snapshot["api_calls|subscription|arm_fallback|arm_fallback_get|throttled"] != 1 {
		t.Errorf("throttled calls = %v", snapshot)
	}
	if snapshot["api_calls|subscription|arm_fallback|arm_fallback_get|error"] != 2 {
		t.Errorf("error calls = %v", snapshot)
	}
}

func TestLiveARMFallbackExtensionShapes(t *testing.T) {
	t.Parallel()

	rules, err := normalizeLiveARMFallbackRules([]LiveARMFallbackRule{liveARMRule()})
	if err != nil {
		t.Fatal(err)
	}
	rule := rules["microsoft.compute/virtualmachines"]
	if _, ok := liveARMFallbackExtension(map[string]any{"powerState": func() {}}, rule, maxLiveARMFallbackExtensionJSONBytes); ok {
		t.Error("unmarshalable extension selected, want rejection")
	}
	if _, ok := liveARMFallbackExtension(map[string]any{"powerState": "running"}, rule, 1); ok {
		t.Error("oversized extension selected, want the byte bound")
	}
	extension, ok := liveARMFallbackExtension(map[string]any{
		"powerState":              "running",
		"unrequestedSafeMetadata": "drop-me",
	}, rule, maxLiveARMFallbackExtensionJSONBytes)
	if !ok {
		t.Fatal("bounded extension rejected, want selection")
	}
	if _, ok := extension["data"].(map[string]any)["unrequestedSafeMetadata"]; ok {
		t.Error("unrequested field survived the allowlist")
	}
}

func TestLiveARMFallbackAccessShapes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		err  error
		want string
	}{
		{errors.New("boom"), WarningUnsupported},
		{context.DeadlineExceeded, WarningStale},
		{liveProviderError{kind: liveProviderErrorThrottled}, WarningThrottled},
		{liveProviderError{kind: liveProviderErrorPermissionHidden}, WarningPermissionHidden},
		{liveProviderError{kind: liveProviderErrorSkipTokenExpired}, WarningStale},
		{liveProviderError{kind: liveProviderErrorTokenExpired}, WarningStale},
		{liveProviderError{kind: liveProviderErrorUnsupported}, WarningUnsupported},
		{liveProviderError{kind: "weird"}, WarningUnsupported},
	}
	for _, tc := range cases {
		if got := liveARMFallbackAccess(tc.err); !got.Partial || got.Reason != tc.want {
			t.Errorf("liveARMFallbackAccess(%v) = %+v, want partial %q", tc.err, got, tc.want)
		}
	}
}

func TestLiveProviderFactoryARMFallbackGates(t *testing.T) {
	t.Parallel()

	client := &fakeLiveResourceGraphClient{}
	rulesWithoutClient := LiveProviderFactory{ResourceGraphClient: client, ARMFallbackRules: []LiveARMFallbackRule{liveARMRule()}}
	if _, err := rulesWithoutClient.PageProvider(context.Background(), testBoundary(), testTarget()); err == nil {
		t.Error("fallback rules without a client served, want fail-closed")
	}
	clientWithoutRules := LiveProviderFactory{ResourceGraphClient: client, ARMFallbackClient: &fakeLiveARMFallbackClient{}}
	if _, err := clientWithoutRules.PageProvider(context.Background(), testBoundary(), testTarget()); err == nil {
		t.Error("fallback client without rules served, want fail-closed")
	}
	badRules := LiveProviderFactory{
		ResourceGraphClient: client,
		ARMFallbackClient:   &fakeLiveARMFallbackClient{},
		ARMFallbackRules:    []LiveARMFallbackRule{{ResourceType: "x"}},
	}
	if _, err := badRules.PageProvider(context.Background(), testBoundary(), testTarget()); err == nil {
		t.Error("invalid fallback rules served, want the rule gate")
	}
	if !strings.Contains(WarningFallbackCapped, "capped") {
		t.Error("fallback cap constant drifted")
	}
}
