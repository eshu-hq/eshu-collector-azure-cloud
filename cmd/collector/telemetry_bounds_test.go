// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	collector "github.com/eshu-hq/eshu-collector-azure-cloud"
	sdk "github.com/eshu-hq/eshu-sdk/collector"
	sdkotel "github.com/eshu-hq/eshu-sdk/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestMaxResultBytesAndMaxPageBytesDropTelemetryBeforeFacts(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")

	// Baseline run with generous budget to measure exact sizes with and
	// without Result.Telemetry.
	stubBaseline := stubLiveFactoryWithPages(t, "../../testdata/resources_page2.json")
	stubLiveProviderFactory(t, stubBaseline, nil)
	var baseStdout, baseStderr bytes.Buffer
	if err := runWithOptions(context.Background(), []string{"--sdk-stdio"},
		bytes.NewReader(liveStdioRequestJSON(t, nil, nil)), &baseStdout, &baseStderr, runOptions{getenv: os.Getenv}); err != nil {
		t.Fatalf("baseline error = %v", err)
	}
	baseResult := parsePureStdoutResult(t, baseStdout.Bytes())
	if baseResult.Telemetry == nil {
		t.Fatal("baseline Result.Telemetry = nil")
	}
	withTelSize := baseStdout.Len()
	withoutTelResult := baseResult
	withoutTelResult.Telemetry = nil
	withoutTelBytes, err := encodeResultJSON(withoutTelResult)
	if err != nil {
		t.Fatal(err)
	}
	withoutTelSize := len(withoutTelBytes)
	if withTelSize <= withoutTelSize {
		t.Fatalf("expected telemetry to add encoded bytes: with=%d without=%d", withTelSize, withoutTelSize)
	}
	midCap := withoutTelSize + (withTelSize-withoutTelSize)/2

	for _, limitKey := range []string{"max_result_bytes", "max_page_bytes"} {
		t.Run(limitKey+"_drops_telemetry_facts_survive", func(t *testing.T) {
			stub := stubLiveFactoryWithPages(t, "../../testdata/resources_page2.json")
			stubLiveProviderFactory(t, stub, nil)

			var stdout, stderr bytes.Buffer
			raw := liveStdioRequestJSON(t, nil, map[string]any{limitKey: float64(midCap)})
			err := runWithOptions(context.Background(), []string{"--sdk-stdio"},
				bytes.NewReader(raw), &stdout, &stderr, runOptions{getenv: os.Getenv})
			if err != nil {
				t.Fatalf("run(%s=%d) error = %v; stderr=%s", limitKey, midCap, err, stderr.String())
			}
			if stdout.Len() > midCap {
				t.Fatalf("stdout len %d exceeded cap %d", stdout.Len(), midCap)
			}
			got := parsePureStdoutResult(t, stdout.Bytes())
			if got.Telemetry != nil {
				t.Fatalf("expected Result.Telemetry to be dropped when cap=%d", midCap)
			}
			if len(got.Facts) != len(baseResult.Facts) {
				t.Errorf("facts = %d, want %d preserved", len(got.Facts), len(baseResult.Facts))
			}
			logs := parseCanonicalStderrLogs(t, stderr.String())
			sawWarn := false
			for _, rec := range logs {
				msg, _ := rec["message"].(string)
				if rec["severity_text"] == "WARN" && strings.Contains(msg, "dropped collector telemetry") {
					sawWarn = true
				}
			}
			if !sawWarn {
				t.Errorf("expected canonical stderr WARN when dropping telemetry: %s", stderr.String())
			}
		})
	}

	// Below facts-only size must fail with limit_exceeded and empty stdout.
	t.Run("below_facts_size_fails_closed", func(t *testing.T) {
		stub := stubLiveFactoryWithPages(t, "../../testdata/resources_page2.json")
		stubLiveProviderFactory(t, stub, nil)

		var stdout, stderr bytes.Buffer
		raw := liveStdioRequestJSON(t, nil, map[string]any{"max_result_bytes": float64(withoutTelSize - 10)})
		err := runWithOptions(context.Background(), []string{"--sdk-stdio"},
			bytes.NewReader(raw), &stdout, &stderr, runOptions{getenv: os.Getenv})
		if !errors.Is(err, errLimitExceeded) {
			t.Fatalf("error = %v, want errLimitExceeded", err)
		}
		if stdout.Len() != 0 {
			t.Errorf("over-cap run wrote to stdout: %s", stdout.String())
		}
		logs := parseCanonicalStderrLogs(t, stderr.String())
		sawLimitClass := false
		for _, rec := range logs {
			if rec["failure_class"] == "limit_exceeded" {
				sawLimitClass = true
			}
		}
		if !sawLimitClass {
			t.Errorf("stderr missing limit_exceeded failure_class: %s", stderr.String())
		}
	})
}

func TestCanonicalStderrNeverEchoesSecretsOnMalformedOTLPOrStdin(t *testing.T) {
	t.Run("malformed_stdin_never_echoes_secrets", func(t *testing.T) {
		cases := []struct {
			name    string
			payload string
			secrets []string
		}{
			{
				name:    "protocol_url_secret",
				payload: `{"protocol_version":"https://user:supersecretpass999@evil.example/?token=tok_leak_123"}`,
				secrets: []string{"supersecretpass999", "evil.example", "tok_leak_123"},
			},
			{
				name:    "unknown_secret_field",
				payload: `{"protocol_version":"collector-sdk/v1alpha1","secret_api_key_xyz_888":"Bearer eyJabc.def.ghi"}`,
				secrets: []string{"secret_api_key_xyz_888", "eyJabc"},
			},
			{
				name:    "malformed_trace_context",
				payload: `{"protocol_version":"collector-sdk/v1alpha1","trace_context":{"traceparent":"bad-secret-trace-777"}}`,
				secrets: []string{"bad-secret-trace-777"},
			},
		}
		for _, tc := range cases {
			var stdout, stderr bytes.Buffer
			err := runWithOptions(context.Background(), []string{"--sdk-stdio"},
				strings.NewReader(tc.payload), &stdout, &stderr, runOptions{
					getenv: func(string) string { return "" },
				})
			if err == nil {
				t.Fatalf("%s: expected error, got nil", tc.name)
			}
			if stdout.Len() != 0 {
				t.Errorf("%s: wrote to stdout on error: %s", tc.name, stdout.String())
			}
			parseCanonicalStderrLogs(t, stderr.String())
			for _, secret := range tc.secrets {
				if strings.Contains(stderr.String(), secret) {
					t.Errorf("%s: stderr leaked secret %q: %s", tc.name, secret, stderr.String())
				}
			}
		}
	})

	t.Run("malformed_otlp_env_degrades_without_echo", func(t *testing.T) {
		cases := []struct {
			name    string
			env     map[string]string
			secrets []string
		}{
			{
				name: "userinfo_and_query",
				env: map[string]string{
					"OTEL_EXPORTER_OTLP_ENDPOINT": "https://user:otlp-secret-999@bad host:4318/v1/traces?api_key=leakme",
				},
				secrets: []string{"otlp-secret-999", "bad host", "leakme"},
			},
			{
				name: "bare_userinfo",
				env: map[string]string{
					"OTEL_EXPORTER_OTLP_ENDPOINT": "user:bare-secret-888@127.0.0.1:4317",
				},
				secrets: []string{"bare-secret-888"},
			},
			{
				name: "unsupported_scheme",
				env: map[string]string{
					"OTEL_EXPORTER_OTLP_ENDPOINT": "ftp://secret-host-666:4317",
				},
				secrets: []string{"secret-host-666"},
			},
			{
				name: "unsupported_protocol",
				env: map[string]string{
					"OTEL_EXPORTER_OTLP_ENDPOINT": "http://127.0.0.1:4318",
					"OTEL_EXPORTER_OTLP_PROTOCOL": "secret-proto-777",
				},
				secrets: []string{"secret-proto-777"},
			},
		}
		for _, tc := range cases {
			var stdout, stderr bytes.Buffer
			err := runWithOptions(
				context.Background(),
				[]string{"--pages", "../../testdata/resources_page2.json", "--collector-instance-id", "azure-instance-1"},
				nil,
				&stdout,
				&stderr,
				runOptions{getenv: func(k string) string { return tc.env[k] }},
			)
			if err != nil {
				t.Fatalf("%s: malformed OTLP should degrade gracefully, got error = %v", tc.name, err)
			}
			result := parsePureStdoutResult(t, stdout.Bytes())
			if result.Telemetry == nil {
				t.Errorf("%s: degraded run still expected in-process Result.Telemetry", tc.name)
			}
			logs := parseCanonicalStderrLogs(t, stderr.String())
			sawWarn := false
			for _, rec := range logs {
				if rec["severity_text"] == "WARN" && rec["failure_class"] == "otlp_config_invalid" {
					sawWarn = true
				}
			}
			if !sawWarn {
				t.Errorf("%s: missing canonical WARN otlp_config_invalid: %s", tc.name, stderr.String())
			}
			for _, secret := range tc.secrets {
				if strings.Contains(stderr.String(), secret) {
					t.Errorf("%s: stderr leaked secret %q: %s", tc.name, secret, stderr.String())
				}
			}
		}
	})
}

func TestClosedSetLabelAllowlistsRejectHighCardinalityValues(t *testing.T) {
	t.Parallel()

	ctx, rt, err := sdkotel.BootstrapCollector(context.Background(), sdkotel.CollectorConfig{
		ServiceName:            serviceName,
		LogWriter:              &bytes.Buffer{},
		DisableGlobalProviders: true,
	}, sdk.Request{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Shutdown(context.Background()) }()

	metrics, err := newOTelMetrics(rt.Meter(""))
	if err != nil {
		t.Fatal(err)
	}
	untrusted := collector.Boundary{
		TenantID:        "tenant-secret-guid",
		ScopeKind:       "subscription-11111111-1111-1111-1111-111111111111",
		ProviderScopeID: "sub-secret-guid",
		LocationBucket:  "eastus2-canary",
		SourceLane:      "custom-lane-secret",
	}
	metrics.RecordAPICall(ctx, untrusted, "https://management.azure.com/secret", "500-raw-secret")
	metrics.RecordSkipTokenResume(ctx, untrusted)
	metrics.RecordPartialScope(ctx, untrusted, "raw-reason-with-arm-id")
	metrics.RecordFactsEmitted(ctx, untrusted, "custom_unlisted_fact_kind", 3)
	metrics.RecordFreshnessLag(ctx, untrusted, 2.5)
	metrics.RecordClaim(ctx, "raw-claim-status")
	metrics.RecordCollectDuration(ctx, false, "raw-outcome", 250*time.Millisecond)
	metrics.RecordFetchDuration(ctx, "custom-lane", "raw-op", "raw-class", 50*time.Millisecond)

	tel, err := rt.CollectTelemetry(ctx)
	if err != nil {
		t.Fatalf("CollectTelemetry() error = %v", err)
	}
	raw, err := json.Marshal(tel)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{
		"tenant-secret-guid", "11111111", "sub-secret-guid", "eastus2-canary",
		"custom-lane", "management.azure.com", "500-raw-secret",
		"raw-reason-with-arm-id", "custom_unlisted_fact_kind", "raw-claim-status",
	} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("telemetry leaked high-cardinality/untrusted value %q: %s", forbidden, raw)
		}
	}
	if h, ok := findHistogram(tel, metricFreshnessLagSeconds, map[string]string{
		"scope_kind": labelUnknown, "source_lane": labelUnknown,
	}); !ok || h.Count != 1 {
		t.Errorf("freshness_lag_seconds = (%+v, %v), want unknown labels and count 1", h, ok)
	}
}

type failingLiveClient struct {
	err error
}

func (f failingLiveClient) QueryResources(context.Context, collector.LiveResourceGraphRequest) (collector.LiveResourceGraphResponse, error) {
	return collector.LiveResourceGraphResponse{}, f.err
}

func TestFetchSpanErrorAndResourceChangesLaneInstrumentation(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")

	t.Run("live_fetch_error_marks_spans_error", func(t *testing.T) {
		previous := newLiveProviderFactory
		newLiveProviderFactory = func(context.Context, string) (collector.PageProviderFactory, error) {
			return collector.LiveProviderFactory{ResourceGraphClient: failingLiveClient{err: errors.New("https://secret-user:pw@azure.local/fail")}}, nil
		}
		t.Cleanup(func() { newLiveProviderFactory = previous })

		recorder := tracetest.NewSpanRecorder()
		var stdout, stderr bytes.Buffer
		err := runWithOptions(context.Background(), []string{"--sdk-stdio"},
			bytes.NewReader(liveStdioRequestJSON(t, nil, nil)), &stdout, &stderr,
			runOptions{getenv: os.Getenv, spanProcessor: recorder})
		if err == nil {
			t.Fatal("expected fetch error, got nil")
		}
		var fetchErr, collectErr bool
		for _, sp := range recorder.Ended() {
			if sp.Name() == spanFetch && sp.Status().Code == codes.Error {
				fetchErr = true
			}
			if sp.Name() == spanCollect && sp.Status().Code == codes.Error {
				collectErr = true
			}
			if strings.Contains(sp.Status().Description, "secret-user") {
				t.Errorf("span status leaked secret: %q", sp.Status().Description)
			}
		}
		if !fetchErr || !collectErr {
			t.Errorf("expected both fetch and collect Error spans: fetch=%v collect=%v", fetchErr, collectErr)
		}
		if strings.Contains(stderr.String(), "secret-user") {
			t.Errorf("stderr leaked provider error URL/secret: %s", stderr.String())
		}
		parseCanonicalStderrLogs(t, stderr.String())
	})

	t.Run("resource_changes_lane_emits_fetch_span_and_telemetry", func(t *testing.T) {
		keyFile := t.TempDir() + "/redaction.key"
		if err := os.WriteFile(keyFile, []byte("changes-lane-redaction-key"), 0o600); err != nil {
			t.Fatal(err)
		}
		claim := liveTestClaim()
		claim.Scope.ID = "azure:tenant-abc:subscription:11111111-1111-1111-1111-111111111111:microsoft.compute:eastus:resource_changes"
		req := map[string]any{
			"protocol_version": sdk.ProtocolVersionV1Alpha1,
			"claim":            claim,
			"contract":         map[string]any{"protocol_version": sdk.ProtocolVersionV1Alpha1},
			"config": map[string]any{
				"source": map[string]any{
					"collector_instance_id": "azure-instance-1",
					"redaction_key_file":    keyFile,
					"targets": []any{map[string]any{
						"tenant_id": "tenant-abc", "scope_kind": "subscription",
						"provider_scope_id":    "11111111-1111-1111-1111-111111111111",
						"resource_type_family": "microsoft.compute", "location_bucket": "eastus",
						"source_lane": "resource_changes", "fencing_token": float64(7),
					}},
					"fixture_pages": []any{"../../testdata/resourcechanges_page1.json"},
				},
			},
		}
		raw, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		recorder := tracetest.NewSpanRecorder()
		var stdout, stderr bytes.Buffer
		if err := runWithOptions(context.Background(), []string{"--sdk-stdio"},
			bytes.NewReader(raw), &stdout, &stderr, runOptions{getenv: os.Getenv, spanProcessor: recorder}); err != nil {
			t.Fatalf("resource_changes run error = %v; stderr=%s", err, stderr.String())
		}
		result := parsePureStdoutResult(t, stdout.Bytes())
		if h, ok := findHistogram(result.Telemetry, metricFetchDurationSeconds, map[string]string{
			"source_lane": "resource_changes", "operation": "resource_changes_list", "status_class": "success",
		}); !ok || h.Count != 1 {
			t.Errorf("resource_changes fetch histogram = (%+v, %v), want count 1", h, ok)
		}
		sawFetch := false
		for _, sp := range recorder.Ended() {
			if sp.Name() == spanFetch {
				sawFetch = true
			}
		}
		if !sawFetch {
			t.Fatal("missing azure_cloud.fetch span for resource_changes lane")
		}
	})
}

func TestSafeFailureClassAndBoundedOTLPShutdown(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{nil, ""},
		{collector.ErrLiveProviderGated, "live_provider_gated"},
		{context.Canceled, "claim_canceled"},
		{context.DeadlineExceeded, "claim_timeout"},
		{errInvalidFlags, "invalid_flags"},
		{errUnsupportedProtocol, "unsupported_protocol"},
		{errInvalidTraceContext, "invalid_trace_context"},
		{errInvalidSDKRequest, "invalid_sdk_request"},
		{errInvalidSourceConfig, "invalid_source_config"},
		{errInvalidLimits, "invalid_limits"},
		{errRedactionKey, "redaction_key_invalid"},
		{errLimitExceeded, "limit_exceeded"},
		{errResultValidation, "result_validation_failed"},
		{errors.New("claim wall-time bound exceeded"), "claim_timeout"},
		{errors.New("claimed instance_id mismatch"), "claim_unauthorized"},
		{errors.New("azure default credential unavailable"), "credential_unavailable"},
		{errors.New("opaque provider failure"), "collection_failed"},
	}
	for _, tc := range cases {
		if got := safeFailureClass(tc.err); got != tc.want {
			t.Errorf("safeFailureClass(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}

	// Verify bare host:port OTLP endpoint with OTEL_EXPORTER_OTLP_INSECURE=true
	// completes bounded non-fatal shutdown without failing collection.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", ln.Addr().String())
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "grpc")
	t.Setenv("OTEL_EXPORTER_OTLP_INSECURE", "true")

	var stdout, stderr bytes.Buffer
	start := time.Now()
	if err := run([]string{"--pages", "../../testdata/resources_page2.json", "--max-result-bytes", "1048576"}, nil, &stdout, &stderr); err != nil {
		t.Fatalf("run with insecure OTLP endpoint error = %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("OTLP shutdown exceeded bounded budget: %v", time.Since(start))
	}
	parsePureStdoutResult(t, stdout.Bytes())
	parseCanonicalStderrLogs(t, stderr.String())
}
