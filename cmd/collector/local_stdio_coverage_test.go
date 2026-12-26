// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	collector "github.com/eshu-hq/eshu-collector-azure-cloud"
	sdk "github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/stdio"
)

func TestApplyLimitsShapes(t *testing.T) {
	t.Parallel()

	limits := collector.DefaultResourceUse()
	if err := applyLimits(&limits, nil); err != nil {
		t.Errorf("applyLimits(nil) error = %v", err)
	}
	if err := applyLimits(&limits, "not-a-map"); err != nil {
		t.Errorf("applyLimits(string) error = %v, want nil for non-map limits", err)
	}
	valid := map[string]any{
		"max_records_per_claim": float64(10),
		"max_payload_bytes":     float64(64),
		"claim_timeout_seconds": float64(5),
	}
	if err := applyLimits(&limits, valid); err != nil {
		t.Fatal(err)
	}
	if limits.MaxRecordsPerClaim != 10 || limits.MaxPayloadBytes != 64 || limits.ClaimTimeoutSeconds != 5 {
		t.Errorf("limits = %+v, want the applied values", limits)
	}
	negative := map[string]any{"max_records_per_claim": float64(-1)}
	if err := applyLimits(&limits, negative); err == nil {
		t.Error("negative limit applied, want the non-negative gate")
	}
	nonInteger := map[string]any{"max_payload_bytes": "many"}
	if err := applyLimits(&limits, nonInteger); err == nil {
		t.Error("string limit applied, want the integer gate")
	}
}

func TestInt64FieldShapes(t *testing.T) {
	t.Parallel()

	fields := map[string]any{
		"float":   float64(7),
		"bignum":  int64(9),
		"integer": 11,
		"number":  json.Number("13"),
		"badnum":  json.Number("nope"),
		"string":  "many",
	}
	if got, err := int64Field(fields, "float"); err != nil || got != 7 {
		t.Errorf("float = (%d, %v)", got, err)
	}
	if got, err := int64Field(fields, "bignum"); err != nil || got != 9 {
		t.Errorf("int64 = (%d, %v)", got, err)
	}
	if got, err := int64Field(fields, "integer"); err != nil || got != 11 {
		t.Errorf("int = (%d, %v)", got, err)
	}
	if got, err := int64Field(fields, "number"); err != nil || got != 13 {
		t.Errorf("json.Number = (%d, %v)", got, err)
	}
	if _, err := int64Field(fields, "badnum"); err == nil {
		t.Error("invalid json.Number parsed, want the integer gate")
	}
	if _, err := int64Field(fields, "string"); err == nil {
		t.Error("string field parsed, want the integer gate")
	}
	if got, err := int64Field(fields, "missing"); err != nil || got != 0 {
		t.Errorf("missing = (%d, %v), want (0, nil)", got, err)
	}
	var nilFields map[string]any
	if got, err := int64Field(nilFields, "missing"); err != nil || got != 0 {
		t.Errorf("nil map = (%d, %v), want (0, nil)", got, err)
	}
}

func TestEnforceLimitsShapes(t *testing.T) {
	t.Parallel()

	empty := sdk.Result{}
	if err := enforceLimits(empty, collector.ResourceUse{}); err != nil {
		t.Errorf("enforceLimits(empty, zero) error = %v", err)
	}
	// One fact past a one-record bound fails the claim instead of emitting
	// unbounded evidence.
	result := sdk.Result{Facts: []sdk.Fact{{Kind: "a", Payload: map[string]any{}}, {Kind: "b", Payload: map[string]any{}}}}
	if err := enforceLimits(result, collector.ResourceUse{MaxRecordsPerClaim: 1}); err == nil {
		t.Error("over-limit claim enforced, want the record gate")
	} else if !strings.Contains(err.Error(), "past the 1 record bound") {
		t.Errorf("error = %v, want the record bound", err)
	}
	big := sdk.Result{Facts: []sdk.Fact{{Kind: "a", Payload: map[string]any{"blob": strings.Repeat("x", 100)}}}}
	if err := enforceLimits(big, collector.ResourceUse{MaxPayloadBytes: 10}); err == nil {
		t.Error("over-byte claim enforced, want the payload gate")
	}
	unserializable := sdk.Result{Facts: []sdk.Fact{{Kind: "a", Payload: map[string]any{"blob": func() {}}}}}
	if err := enforceLimits(unserializable, collector.ResourceUse{MaxPayloadBytes: 100}); err == nil {
		t.Error("unserializable payload enforced, want the serialization gate")
	}
}

func TestLoadKeyFileShapes(t *testing.T) {
	t.Parallel()

	if key, err := loadKeyFile(""); err != nil || !key.IsZero() {
		t.Errorf("blank path = (%v, %v), want a zero key", key, err)
	}
	if _, err := loadKeyFile(t.TempDir()); err == nil {
		t.Error("unreadable key file loaded, want the read gate")
	}
	blankFile := t.TempDir() + "/blank.key"
	if err := os.WriteFile(blankFile, []byte("   "), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadKeyFile(blankFile); err == nil {
		t.Error("blank key material loaded, want the key gate")
	}
	validFile := t.TempDir() + "/valid.key"
	if err := os.WriteFile(validFile, []byte("local-stdio-coverage-redaction-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if key, err := loadKeyFile(validFile); err != nil || key.IsZero() {
		t.Errorf("valid key file = (%v, %v)", key, err)
	}
}

func TestSingleFixtureLaneShapes(t *testing.T) {
	t.Parallel()

	if lane, err := singleFixtureLane(nil); err != nil || lane != collector.SourceLaneResourceGraph {
		t.Errorf("blank targets lane = (%q, %v), want the default", lane, err)
	}
	resourceGraph := collector.TargetConfig{SourceLane: collector.SourceLaneResourceGraph}
	changes := collector.TargetConfig{SourceLane: collector.SourceLaneResourceChanges}
	if _, err := singleFixtureLane([]collector.TargetConfig{resourceGraph, changes}); err == nil {
		t.Error("mixed lanes shared a page list, want the single-lane gate")
	}
	arm := collector.TargetConfig{SourceLane: collector.SourceLaneARMFallback}
	if _, err := singleFixtureLane([]collector.TargetConfig{arm}); err == nil {
		t.Error("arm_fallback lane served fixtures, want the lane gate")
	}
	if lane, err := singleFixtureLane([]collector.TargetConfig{changes}); err != nil || lane != collector.SourceLaneResourceChanges {
		t.Errorf("changes lane = (%q, %v)", lane, err)
	}
}

func TestParseSDKStdioErrorBranches(t *testing.T) {
	t.Parallel()

	if _, err := parseSDKStdio(strings.NewReader("{not json")); err == nil {
		t.Error("malformed request parsed, want the decode gate")
	}
	valid, err := validStdioRequest(t)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseSDKStdio(strings.NewReader(valid + " {}")); err == nil {
		t.Error("trailing value parsed, want the single-value gate")
	}
	if _, err := parseSDKStdio(strings.NewReader(valid + " garbage")); err == nil {
		t.Error("trailing garbage parsed, want the trailer gate")
	}
	noFixtures := `{"protocol_version":"collector-sdk/v1alpha1","claim":{},"contract":{},
		"config":{"source":{"collector_instance_id":"x","targets":[{"tenant_id":"t","scope_kind":"subscription","provider_scope_id":"s"}]}}}`
	if _, err := parseSDKStdio(strings.NewReader(noFixtures)); err == nil {
		t.Error("fixture request without pages parsed, want the pages gate")
	}
	badTargets := `{"protocol_version":"collector-sdk/v1alpha1","claim":{},"contract":{},
		"config":{"source":{"collector_instance_id":"x","targets":"nope"}}}`
	if _, err := parseSDKStdio(strings.NewReader(badTargets)); err == nil {
		t.Error("non-array targets parsed, want the targets gate")
	}
	nonObjectTarget := `{"protocol_version":"collector-sdk/v1alpha1","claim":{},"contract":{},
		"config":{"source":{"collector_instance_id":"x","targets":["nope"],"fixture_pages":["p"]}}}`
	if _, err := parseSDKStdio(strings.NewReader(nonObjectTarget)); err == nil {
		t.Error("non-object target parsed, want the target gate")
	}
	badFencing := `{"protocol_version":"collector-sdk/v1alpha1","claim":{},"contract":{},
		"config":{"source":{"collector_instance_id":"x","targets":[{"tenant_id":"t","fencing_token":"many"}],"fixture_pages":["p"]}}}`
	if _, err := parseSDKStdio(strings.NewReader(badFencing)); err == nil {
		t.Error("non-integer fencing token parsed, want the integer gate")
	}
	badLimits := `{"protocol_version":"collector-sdk/v1alpha1","claim":{},"contract":{},
		"config":{"source":{"collector_instance_id":"x","targets":[{"tenant_id":"t"}],"fixture_pages":["p"]},"limits":{"max_records_per_claim":-1}}}`
	if _, err := parseSDKStdio(strings.NewReader(badLimits)); err == nil {
		t.Error("negative limits parsed, want the non-negative gate")
	}
}

func validStdioRequest(t *testing.T) (string, error) {
	t.Helper()

	claim := liveTestClaim()
	request := map[string]any{
		"protocol_version": sdk.ProtocolVersionV1Alpha1,
		"claim":            claim,
		"contract":         map[string]any{"protocol_version": sdk.ProtocolVersionV1Alpha1},
		"config": map[string]any{
			"source": map[string]any{
				"collector_instance_id": "azure-instance-1",
				"targets": []any{map[string]any{
					"tenant_id": "tenant-abc", "scope_kind": "subscription",
					"provider_scope_id": "11111111-1111-1111-1111-111111111111",
				}},
				"fixture_pages": []any{"../../testdata/resources_page2.json"},
			},
		},
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func TestCollectLocalGuards(t *testing.T) {
	t.Parallel()

	if _, err := collectLocal(localOptions{live: true}, collector.DefaultResourceUse()); err == nil {
		t.Error("live local run collected, want the gated seam")
	} else if !errors.Is(err, collector.ErrLiveProviderGated) {
		t.Errorf("error = %v, want ErrLiveProviderGated", err)
	}
	multi := `[{"tenant_id":"t","scope_kind":"subscription","provider_scope_id":"s"},{"tenant_id":"t","scope_kind":"tenant","provider_scope_id":"s"}]`
	if _, err := collectLocal(localOptions{targetsJSON: multi}, collector.DefaultResourceUse()); err == nil {
		t.Error("multi-target local run collected, want exactly-one-target")
	}
	if _, err := collectLocal(localOptions{}, collector.DefaultResourceUse()); err == nil {
		t.Error("targetless local run collected, want the target gate")
	}
	single := `[{"tenant_id":"t","scope_kind":"subscription","provider_scope_id":"s"}]`
	if _, err := collectLocal(localOptions{targetsJSON: single}, collector.DefaultResourceUse()); err == nil {
		t.Error("pageless local run collected, want the pages gate")
	}
	if _, err := collectLocal(localOptions{targetsJSON: single, pages: []string{"../../testdata/resources_page2.json"}, redactionKeyFile: t.TempDir()}, collector.DefaultResourceUse()); err == nil {
		t.Error("unreadable key file collected, want the key gate")
	}
	if _, err := collectLocal(localOptions{targetsJSON: "{bad json"}, collector.DefaultResourceUse()); err == nil {
		t.Error("malformed targets collected, want the decode gate")
	}
	// The configured target must validate: a target with no tenant cannot run.
	noTenant := `[{"scope_kind":"subscription","provider_scope_id":"s"}]`
	opts := localOptions{targetsJSON: noTenant, pages: []string{"../../testdata/resources_page2.json"}, collectorID: "azure-instance-1"}
	if _, err := collectLocal(opts, collector.DefaultResourceUse()); err == nil {
		t.Error("tenantless local run collected, want the config gate")
	}
}

func TestCollectLocalValidRun(t *testing.T) {
	t.Parallel()

	keyFile := t.TempDir() + "/redaction.key"
	if err := os.WriteFile(keyFile, []byte("local-coverage-redaction-key-material"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := localOptions{
		pages:            []string{"../../testdata/resources_page2.json"},
		collectorID:      "azure-instance-1",
		redactionKeyFile: keyFile,
	}
	meta, err := collectLocal(opts, collector.DefaultResourceUse())
	if err != nil {
		t.Fatalf("collectLocal() error = %v", err)
	}
	if len(meta.result.Facts) == 0 {
		t.Error("valid local run emitted no facts")
	}
	if meta.digest == "" {
		t.Error("valid local run has no digest")
	}
}

func TestRunWithTimeoutShapes(t *testing.T) {
	t.Parallel()

	fast, err := runWithTimeout(func() (resultWithMeta, error) {
		return resultWithMeta{digest: "d"}, nil
	}, collector.DefaultResourceUse())
	if err != nil || fast.digest != "d" {
		t.Errorf("fast work = (%v, %v), want the result", fast, err)
	}
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	_, err = runWithTimeout(func() (resultWithMeta, error) {
		<-block
		return resultWithMeta{}, nil
	}, collector.ResourceUse{})
	if err == nil {
		t.Error("unbounded work returned, want the wall-time bound")
	} else if !strings.Contains(err.Error(), "wall-time bound") {
		t.Errorf("error = %v, want the wall-time bound", err)
	}
	workErr := errors.New("work boom")
	if _, err := runWithTimeout(func() (resultWithMeta, error) { return resultWithMeta{}, workErr }, collector.DefaultResourceUse()); !errors.Is(err, workErr) {
		t.Errorf("error = %v, want the work error", err)
	}
}

func TestFirstLineAndSplitPagesShapes(t *testing.T) {
	t.Parallel()

	if got := stdio.FirstLine("one\ntwo\nthree"); got != "one" {
		t.Errorf("FirstLine = %q", got)
	}
	if got := stdio.FirstLine("single"); got != "single" {
		t.Errorf("FirstLine(single) = %q", got)
	}
	if got := splitPages("a.json, ,b.json,"); len(got) != 2 {
		t.Errorf("splitPages = %v, want blanks dropped", got)
	}
}

func TestFixtureClaimInvalidTargetLeavesBlankScope(t *testing.T) {
	t.Parallel()

	bad := []collector.TargetConfig{{TenantID: "t", ScopeKind: "galaxy", ProviderScopeID: "s"}}
	claim := fixtureClaim("azure-instance-1", bad, "generation-x")
	if claim.Scope.ID != "" {
		t.Errorf("fixture claim scope = %q, want blank for an invalid target", claim.Scope.ID)
	}
	if claim.Scope.Kind != "galaxy" {
		t.Errorf("fixture claim scope kind = %q, want the raw kind", claim.Scope.Kind)
	}
	if claim.GenerationID != "generation-x" {
		t.Errorf("GenerationID = %q, want the pinned id", claim.GenerationID)
	}
	derived := fixtureClaim("azure-instance-1", liveTestTargets(), "")
	if !strings.HasPrefix(derived.GenerationID, "fixture-") {
		t.Errorf("GenerationID = %q, want the derived fixture id", derived.GenerationID)
	}
}

func TestLocalTargetsShapes(t *testing.T) {
	t.Parallel()

	targets, err := localTargets("")
	if err != nil || len(targets) != 1 {
		t.Errorf("default targets = (%v, %v), want the parity fixture target", targets, err)
	}
	if _, err := localTargets("{bad"); err == nil {
		t.Error("malformed targets decoded, want the decode gate")
	}
	decoded, err := localTargets(`[{"tenant_id":"t","scope_kind":"subscription","provider_scope_id":"s"}]`)
	if err != nil || len(decoded) != 1 || decoded[0].TenantID != "t" {
		t.Errorf("decoded targets = (%v, %v)", decoded, err)
	}
}

func TestRunRejectsNegativeLimits(t *testing.T) {
	t.Parallel()

	var stdout, stderr strings.Builder
	if err := run([]string{"--max-records", "-1"}, nil, &stdout, &stderr); err == nil {
		t.Error("negative limits ran, want the non-negative gate")
	}
}

func TestRunLocalModeEndToEnd(t *testing.T) {
	t.Parallel()

	var stdout, stderr strings.Builder
	args := []string{"--pages", "../../testdata/resources_page2.json", "--collector-instance-id", "azure-instance-1"}
	if err := run(args, nil, &stdout, &stderr); err != nil {
		t.Fatalf("run local error = %v; stderr = %s", err, stderr.String())
	}
	var result sdk.Result
	if err := json.Unmarshal([]byte(stdout.String()), &result); err != nil {
		t.Fatalf("stdout is not an SDK result: %v", err)
	}
	if len(result.Facts) == 0 {
		t.Error("local run emitted no facts")
	}
	if !strings.Contains(stderr.String(), `"fixture_only":true`) {
		t.Errorf("stderr lacks the fixture health line: %s", stderr.String())
	}
}

func TestRunLocalModeFailureLogsHealth(t *testing.T) {
	t.Parallel()

	var stdout, stderr strings.Builder
	if err := run([]string{"--pages", "../../testdata/does-not-exist.json"}, nil, &stdout, &stderr); err == nil {
		t.Error("missing fixture pages ran, want the read gate")
	} else if !strings.Contains(stderr.String(), `"last_error"`) {
		t.Errorf("stderr lacks the failure health line: %s", stderr.String())
	}
}

func TestRunSDKStdioFailureLogsHealth(t *testing.T) {
	t.Parallel()

	var stdout, stderr strings.Builder
	if err := run([]string{"--sdk-stdio"}, strings.NewReader("{bad"), &stdout, &stderr); err == nil {
		t.Error("malformed stdio request ran, want the decode gate")
	} else if !strings.Contains(stderr.String(), `"last_error"`) {
		t.Errorf("stderr lacks the failure health line: %s", stderr.String())
	}
	logHealth(&stderr, collector.Health{FixtureOnly: true}, collector.DefaultResourceUse())
	if !strings.Contains(stderr.String(), `"fixture_only":true`) {
		t.Error("logHealth line missing the fixture label")
	}
}

// TestConfigExampleParsesViaSDKStdio pins config.example.json to the real
// parseSDKStdio config contract and verifies every listed fixture page exists.
func TestConfigExampleParsesViaSDKStdio(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("../../config.example.json")
	if err != nil {
		t.Fatalf("read config.example.json: %v", err)
	}
	var source map[string]any
	if err := json.Unmarshal(raw, &source); err != nil {
		t.Fatalf("unmarshal config.example.json: %v", err)
	}
	request, err := json.Marshal(map[string]any{
		"protocol_version": sdk.ProtocolVersionV1Alpha1,
		"claim":            liveTestClaim(),
		"contract":         map[string]any{"protocol_version": sdk.ProtocolVersionV1Alpha1},
		"config":           map[string]any{"source": source},
	})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := parseSDKStdio(strings.NewReader(string(request)))
	if err != nil {
		t.Fatalf("parseSDKStdio(config.example.json) error = %v, want valid config", err)
	}
	if plan.live {
		t.Error("config.example.json live = true, want false (safe fixture default)")
	}
	if err := (collector.Config{
		CollectorInstanceID: plan.collectorID,
		Targets:             plan.targets,
	}).Validate(); err != nil {
		t.Fatalf("Config.Validate() error = %v", err)
	}
	for _, page := range plan.fixturePages {
		if _, err := os.Stat(filepath.Join("../..", page)); err != nil {
			t.Errorf("config.example.json fixture page %q missing: %v", page, err)
		}
	}
}

// TestParseSDKStdioUsesSharedDecodeContract pins the SDK stdio decode and
// protocol gate parseSDKStdio now delegates to: its error prefixes, the
// untrimmed protocol value in the message, unknown-field rejection, and the
// single-value rule.
func TestParseSDKStdioUsesSharedDecodeContract(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		input   string
		wantMsg string
	}{
		{"unknown field", `{"protocol_version":"collector-sdk/v1alpha1","surprise":1}`, "decode SDK request:"},
		{"trailing value", `{"protocol_version":"collector-sdk/v1alpha1"} {}`, "decode SDK request: trailing JSON value"},
		{"trailing garbage", `{"protocol_version":"collector-sdk/v1alpha1"} [`, "decode SDK request trailer:"},
		{"unsupported protocol", `{"protocol_version":" nope "}`, `protocol_version " nope " is unsupported`},
	}
	for _, tc := range cases {
		_, err := parseSDKStdio(strings.NewReader(tc.input))
		if err == nil || !strings.Contains(err.Error(), tc.wantMsg) {
			t.Errorf("%s: error = %v, want it to contain %q", tc.name, err, tc.wantMsg)
		}
	}
	// A padded but supported protocol passes the gate and fails later, on the
	// missing source config, not on the protocol.
	_, err := parseSDKStdio(strings.NewReader(`{"protocol_version":" collector-sdk/v1alpha1 "}`))
	if err == nil || strings.Contains(err.Error(), "protocol_version") {
		t.Errorf("padded supported protocol error = %v, want a source-config error", err)
	}
}
