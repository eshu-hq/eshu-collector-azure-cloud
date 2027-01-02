// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	collector "github.com/eshu-hq/eshu-collector-azure-cloud"
	sdk "github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/factschema"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func parsePureStdoutResult(t *testing.T, stdout []byte) sdk.Result {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(stdout))
	dec.DisallowUnknownFields()
	var result sdk.Result
	if err := dec.Decode(&result); err != nil {
		t.Fatalf("stdout is not pure sdk.Result JSON: %v\nstdout=%s", err, stdout)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		t.Fatalf("stdout has trailing content after sdk.Result JSON: %v", err)
	}
	return result
}

func parseCanonicalStderrLogs(t *testing.T, raw string) []map[string]any {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) == 0 || (len(lines) == 1 && lines[0] == "") {
		t.Fatal("stderr produced no canonical JSON log lines")
	}
	out := make([]map[string]any, 0, len(lines))
	for i, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("stderr line %d is not valid canonical JSON: %v\nline=%q", i, err, line)
		}
		for _, field := range []string{"timestamp", "severity_text", "message", "service_name", "service_namespace", "component", "runtime_role"} {
			if _, ok := rec[field]; !ok {
				t.Errorf("stderr line %d missing canonical field %q: %s", i, field, line)
			}
		}
		out = append(out, rec)
	}
	return out
}

func findCounter(tel *sdk.Telemetry, name string, match map[string]string) (sdk.CounterDelta, bool) {
	if tel == nil {
		return sdk.CounterDelta{}, false
	}
	for _, c := range tel.Counters {
		if c.Name != name {
			continue
		}
		ok := true
		for k, v := range match {
			if c.Labels[k] != v {
				ok = false
				break
			}
		}
		if ok {
			return c, true
		}
	}
	return sdk.CounterDelta{}, false
}

func findHistogram(tel *sdk.Telemetry, name string, match map[string]string) (sdk.HistogramDelta, bool) {
	if tel == nil {
		return sdk.HistogramDelta{}, false
	}
	for _, h := range tel.Histograms {
		if h.Name != name {
			continue
		}
		ok := true
		for k, v := range match {
			if h.Labels[k] != v {
				ok = false
				break
			}
		}
		if ok {
			return h, true
		}
	}
	return sdk.HistogramDelta{}, false
}

func liveStdioRequestJSON(t *testing.T, tc *sdk.TraceContext, limits map[string]any) []byte {
	t.Helper()
	keyFile := t.TempDir() + "/redaction.key"
	if err := os.WriteFile(keyFile, []byte("telemetry-live-redaction-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{
		"source": map[string]any{
			"collector_instance_id": "azure-instance-1",
			"live":                  true,
			"redaction_key_file":    keyFile,
			"targets": []any{map[string]any{
				"tenant_id": "tenant-abc", "scope_kind": "subscription",
				"provider_scope_id":    "11111111-1111-1111-1111-111111111111",
				"resource_type_family": "microsoft.compute", "location_bucket": "eastus",
				"credential_ref": "azure-read-only-spn", "fencing_token": float64(7),
			}},
		},
	}
	if limits != nil {
		cfg["limits"] = limits
	}
	req := map[string]any{
		"protocol_version": sdk.ProtocolVersionV1Alpha1,
		"claim":            liveTestClaim(),
		"contract":         map[string]any{"protocol_version": sdk.ProtocolVersionV1Alpha1},
		"config":           cfg,
	}
	if tc != nil {
		req["trace_context"] = tc
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestLiveStdioEmitsTelemetrySpansAndW3CTraceContext(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("TRACEPARENT", "")
	t.Setenv("TRACESTATE", "")

	stub := stubLiveFactoryWithPages(t, "../../testdata/resources_page1.json", "../../testdata/resources_page2.json")
	stubLiveProviderFactory(t, stub, nil)

	const wantTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	const parentSpanID = "00f067aa0ba902b7"
	raw := liveStdioRequestJSON(t, &sdk.TraceContext{
		Traceparent: "00-" + wantTraceID + "-" + parentSpanID + "-01",
		Tracestate:  "eshu=azure",
	}, nil)

	recorder := tracetest.NewSpanRecorder()
	var stdout, stderr bytes.Buffer
	err := runWithOptions(context.Background(), []string{"--sdk-stdio"}, bytes.NewReader(raw), &stdout, &stderr, runOptions{
		getenv:        os.Getenv,
		spanProcessor: recorder,
	})
	if err != nil {
		t.Fatalf("runWithOptions() error = %v; stderr=%s", err, stderr.String())
	}

	result := parsePureStdoutResult(t, stdout.Bytes())
	if result.Telemetry == nil {
		t.Fatal("live Result.Telemetry = nil, want populated eshu_dp_azure_* deltas")
	}
	if err := result.Telemetry.Validate(); err != nil {
		t.Fatalf("Result.Telemetry.Validate() error = %v", err)
	}

	if c, ok := findCounter(result.Telemetry, metricClaimsTotal, map[string]string{"status": "succeeded"}); !ok || c.Value != 1 {
		t.Errorf("claims counter = (%+v, %v), want value 1", c, ok)
	}
	if c, ok := findCounter(result.Telemetry, metricAPICallsTotal, map[string]string{
		"scope_kind": "subscription", "source_lane": "resource_graph",
		"operation": "resources_list", "status_class": "success",
	}); !ok || c.Value != 2 {
		t.Errorf("api_calls counter = (%+v, %v), want value 2", c, ok)
	}
	if c, ok := findCounter(result.Telemetry, metricSkipTokenResumesTotal, map[string]string{
		"scope_kind": "subscription", "source_lane": "resource_graph",
	}); !ok || c.Value != 1 {
		t.Errorf("skip_token_resumes counter = (%+v, %v), want value 1", c, ok)
	}
	if c, ok := findCounter(result.Telemetry, metricFactsEmittedTotal, map[string]string{
		"fact_kind": factschema.FactKindAzureCloudResource,
	}); !ok || c.Value != 3 {
		t.Errorf("facts_emitted counter (azure_cloud_resource) = (%+v, %v), want value 3", c, ok)
	}
	if c, ok := findCounter(result.Telemetry, metricFactsEmittedTotal, map[string]string{
		"fact_kind": factschema.FactKindCloudResource,
	}); !ok || c.Value != 3 {
		t.Errorf("facts_emitted counter (cloud.resource) = (%+v, %v), want value 3", c, ok)
	}

	collectHist, ok := findHistogram(result.Telemetry, metricCollectDurationSeconds, map[string]string{
		"mode": "live", "outcome": "succeeded",
	})
	if !ok || collectHist.Count != 1 {
		t.Fatalf("collect_duration_seconds = (%+v, %v), want count 1", collectHist, ok)
	}
	if !slices.Equal(collectHist.Bounds, durationSecondsBuckets) {
		t.Errorf("collect_duration_seconds bounds = %v, want explicit %v", collectHist.Bounds, durationSecondsBuckets)
	}
	fetchHist, ok := findHistogram(result.Telemetry, metricFetchDurationSeconds, map[string]string{
		"source_lane": "resource_graph", "operation": "resources_list", "status_class": "success",
	})
	if !ok || fetchHist.Count != 2 {
		t.Fatalf("fetch_duration_seconds = (%+v, %v), want count 2", fetchHist, ok)
	}
	if !slices.Equal(fetchHist.Bounds, durationSecondsBuckets) {
		t.Errorf("fetch_duration_seconds bounds = %v, want explicit %v", fetchHist.Bounds, durationSecondsBuckets)
	}

	// Verify spans post-shutdown via tracetest.SpanRecorder.
	spans := recorder.Ended()
	var collectSpan sdktrace.ReadOnlySpan
	var fetchSpans []sdktrace.ReadOnlySpan
	for _, sp := range spans {
		switch sp.Name() {
		case spanCollect:
			collectSpan = sp
		case spanFetch:
			fetchSpans = append(fetchSpans, sp)
		}
	}
	if collectSpan == nil {
		t.Fatalf("missing %s span in %d ended spans", spanCollect, len(spans))
	}
	if collectSpan.SpanContext().TraceID().String() != wantTraceID {
		t.Errorf("collect span trace_id = %s, want %s", collectSpan.SpanContext().TraceID(), wantTraceID)
	}
	if collectSpan.Parent().SpanID().String() != parentSpanID {
		t.Errorf("collect span parent_id = %s, want %s", collectSpan.Parent().SpanID(), parentSpanID)
	}
	if collectSpan.EndTime().Before(collectSpan.StartTime()) {
		t.Errorf("collect span timing invalid: end=%v < start=%v", collectSpan.EndTime(), collectSpan.StartTime())
	}
	if collectSpan.Status().Code == codes.Error {
		t.Errorf("collect span status = Error on successful run")
	}
	if len(fetchSpans) != 2 {
		t.Fatalf("fetch spans = %d, want 2 (2 pages)", len(fetchSpans))
	}
	for i, sp := range fetchSpans {
		if sp.SpanContext().TraceID().String() != wantTraceID {
			t.Errorf("fetch span %d trace_id = %s, want %s", i, sp.SpanContext().TraceID(), wantTraceID)
		}
		if sp.Parent().SpanID() != collectSpan.SpanContext().SpanID() {
			t.Errorf("fetch span %d parent = %s, want collect span %s", i, sp.Parent().SpanID(), collectSpan.SpanContext().SpanID())
		}
	}

	// Verify canonical stderr JSON logs carry trace correlation.
	logs := parseCanonicalStderrLogs(t, stderr.String())
	matchedTrace := false
	for _, rec := range logs {
		if rec["trace_id"] == wantTraceID && rec["span_id"] == collectSpan.SpanContext().SpanID().String() {
			matchedTrace = true
		}
	}
	if !matchedTrace {
		t.Errorf("stderr canonical JSON logs lack trace_id=%s span_id=%s: %s",
			wantTraceID, collectSpan.SpanContext().SpanID(), stderr.String())
	}
}

func TestEnvTraceparentFallbackPropagatesIntoSpans(t *testing.T) {
	const envTraceID = "11111111111111111111111111111111"
	const envSpanID = "2222222222222222"
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("TRACEPARENT", "00-"+envTraceID+"-"+envSpanID+"-01")
	t.Setenv("TRACESTATE", "vendor=env")

	recorder := tracetest.NewSpanRecorder()
	var stdout, stderr bytes.Buffer
	err := runWithOptions(
		context.Background(),
		[]string{"--pages", "../../testdata/resources_truncated.json", "--collector-instance-id", "azure-instance-1"},
		nil,
		&stdout,
		&stderr,
		runOptions{getenv: os.Getenv, spanProcessor: recorder},
	)
	if err != nil {
		t.Fatalf("runWithOptions() error = %v; stderr=%s", err, stderr.String())
	}

	result := parsePureStdoutResult(t, stdout.Bytes())
	if result.Telemetry == nil {
		t.Fatal("fixture Result.Telemetry = nil")
	}
	if c, ok := findCounter(result.Telemetry, metricWarningsTotal, map[string]string{
		"scope_kind": "subscription", "source_lane": "resource_graph", "reason": collector.WarningResultTruncated,
	}); !ok || c.Value != 1 {
		t.Errorf("warnings counter = (%+v, %v), want 1 result_truncated warning", c, ok)
	}
	if c, ok := findCounter(result.Telemetry, metricClaimsTotal, map[string]string{"status": "partial"}); !ok || c.Value != 1 {
		t.Errorf("claims counter = (%+v, %v), want 1 partial claim", c, ok)
	}

	var sawCollect bool
	for _, sp := range recorder.Ended() {
		if sp.Name() == spanCollect {
			sawCollect = true
			if sp.SpanContext().TraceID().String() != envTraceID {
				t.Errorf("env fallback trace_id = %s, want %s", sp.SpanContext().TraceID(), envTraceID)
			}
			if sp.Parent().SpanID().String() != envSpanID {
				t.Errorf("env fallback parent_id = %s, want %s", sp.Parent().SpanID(), envSpanID)
			}
		}
	}
	if !sawCollect {
		t.Fatal("missing azure_cloud.collect span")
	}
	parseCanonicalStderrLogs(t, stderr.String())
}

type cancelingLiveClient struct {
	cancel context.CancelFunc
	page1  collector.ResourceGraphPage
	calls  int
}

func (c *cancelingLiveClient) QueryResources(
	ctx context.Context,
	_ collector.LiveResourceGraphRequest,
) (collector.LiveResourceGraphResponse, error) {
	c.calls++
	if c.calls == 1 {
		c.cancel()
		return collector.LiveResourceGraphResponse{Page: c.page1}, nil
	}
	return collector.LiveResourceGraphResponse{}, ctx.Err()
}

func TestCanceledContextStillExportsTelemetryAndErrorSpans(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")

	rawPage1, err := os.ReadFile("../../testdata/resources_page1.json")
	if err != nil {
		t.Fatal(err)
	}
	page1, err := collector.ParseResourceGraphPage(rawPage1)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := &cancelingLiveClient{cancel: cancel, page1: page1}
	previous := newLiveProviderFactory
	newLiveProviderFactory = func(context.Context, string) (collector.PageProviderFactory, error) {
		return collector.LiveProviderFactory{ResourceGraphClient: client}, nil
	}
	t.Cleanup(func() { newLiveProviderFactory = previous })

	raw := liveStdioRequestJSON(t, nil, nil)
	recorder := tracetest.NewSpanRecorder()
	var captured *sdk.Telemetry
	var stdout, stderr bytes.Buffer
	err = runWithOptions(ctx, []string{"--sdk-stdio"}, bytes.NewReader(raw), &stdout, &stderr, runOptions{
		getenv:        os.Getenv,
		spanProcessor: recorder,
		onTelemetry:   func(tel *sdk.Telemetry) { captured = tel },
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("runWithOptions(canceled) error = %v, want context.Canceled", err)
	}
	if stdout.Len() != 0 {
		t.Errorf("canceled run wrote to stdout: %s", stdout.String())
	}
	if captured == nil {
		t.Fatal("canceled run failed to export telemetry snapshot via context.WithoutCancel")
	}
	if c, ok := findCounter(captured, metricClaimsTotal, map[string]string{"status": "failed"}); !ok || c.Value != 1 {
		t.Errorf("canceled claims counter = (%+v, %v), want 1 failed claim", c, ok)
	}
	if h, ok := findHistogram(captured, metricCollectDurationSeconds, map[string]string{"mode": "live", "outcome": "failed"}); !ok || h.Count != 1 {
		t.Errorf("canceled collect duration = (%+v, %v), want 1 observation", h, ok)
	}
	if h, ok := findHistogram(captured, metricFetchDurationSeconds, map[string]string{"operation": "resources_list", "status_class": "success"}); !ok || h.Count != 1 {
		t.Errorf("canceled fetch duration = (%+v, %v), want 1 page1 observation", h, ok)
	}

	var collectErr bool
	for _, sp := range recorder.Ended() {
		if sp.Name() == spanCollect && sp.Status().Code == codes.Error {
			collectErr = true
		}
	}
	if !collectErr {
		t.Fatalf("expected %s span with codes.Error after cancellation; ended=%d", spanCollect, len(recorder.Ended()))
	}
	parseCanonicalStderrLogs(t, stderr.String())
}

func TestAllowFactKindAndRemainingCloudWarnings(t *testing.T) {
	t.Parallel()

	for _, kind := range []string{
		factschema.FactKindCloudResource,
		factschema.FactKindCloudRelationship,
		factschema.FactKindCloudTagObservation,
		factschema.FactKindCloudDNSRecord,
		factschema.FactKindCloudWarning,
	} {
		if got := allowFactKind(kind); got != kind {
			t.Errorf("allowFactKind(%q) = %q, want %q", kind, got, kind)
		}
	}

	ctx, tel := bootstrapCollectorTelemetry(context.Background(), sdk.Request{}, nil, runOptions{
		getenv: func(string) string { return "" },
	})
	defer tel.Shutdown(ctx)

	tel.metrics.RecordRemainingWarnings(ctx, collector.ScopeKindSubscription, collector.SourceLaneResourceGraph, sdk.Result{
		Facts: []sdk.Fact{{
			Kind:    factschema.FactKindCloudWarning,
			Payload: map[string]any{"warning_kind": collector.WarningResultTruncated},
		}},
	})
	delta := tel.Collect(ctx)
	if c, ok := findCounter(delta, metricWarningsTotal, map[string]string{
		"scope_kind":  collector.ScopeKindSubscription,
		"source_lane": collector.SourceLaneResourceGraph,
		"reason":      collector.WarningResultTruncated,
	}); !ok || c.Value != 1 {
		t.Errorf("cloud.warning-only warnings counter = (%+v, %v), want value 1", c, ok)
	}
}
