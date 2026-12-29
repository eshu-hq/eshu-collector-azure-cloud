// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"sync"

	collector "github.com/eshu-hq/eshu-collector-azure-cloud"
	sdk "github.com/eshu-hq/eshu-sdk/collector"
	sdkotel "github.com/eshu-hq/eshu-sdk/otel"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/telemetrycontract"
	"github.com/go-logr/logr"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const (
	serviceName    = "eshu-collector-azure-cloud"
	logComponent   = "azure-cloud-collector"
	logRuntimeRole = "collector"

	spanCollect = "azure_cloud.collect"
	spanFetch   = "azure_cloud.fetch"
)

// Sentinel errors classify failures into bounded, secret-free failure classes
// for canonical stderr logging and health snapshots without altering the
// detailed Go error returned to callers.
var (
	errInvalidFlags        = errors.New("invalid flags")
	errInvalidSDKRequest   = errors.New("invalid sdk request")
	errUnsupportedProtocol = errors.New("unsupported protocol")
	errInvalidTraceContext = errors.New("invalid trace context")
	errInvalidSourceConfig = errors.New("invalid source config")
	errInvalidLimits       = errors.New("invalid limits")
	errRedactionKey        = errors.New("redaction key error")
	errLimitExceeded       = errors.New("limit exceeded")
	errResultValidation    = errors.New("result validation failed")
)

type runOptions struct {
	getenv        func(string) string
	spanProcessor sdktrace.SpanProcessor
	onTelemetry   func(*sdk.Telemetry)
}

type collectorTelemetry struct {
	runtime       *sdkotel.CollectorRuntime
	metrics       *otelMetrics
	shutdownOnce  sync.Once
	extraShutdown func(context.Context) error
}

func (t *collectorTelemetry) Logger() *slog.Logger {
	if t == nil || t.runtime == nil {
		return nil
	}
	return t.runtime.Logger
}

func (t *collectorTelemetry) Tracer() trace.Tracer {
	if t == nil || t.runtime == nil {
		return nil
	}
	return t.runtime.Tracer("")
}

func (t *collectorTelemetry) Collect(ctx context.Context) *sdk.Telemetry {
	if t == nil || t.runtime == nil {
		return nil
	}
	noCancel := context.WithoutCancel(ctx)
	tel, err := t.runtime.CollectTelemetry(noCancel)
	if err != nil {
		if t.runtime.Logger != nil {
			t.runtime.Logger.WarnContext(noCancel, "failed to snapshot collector telemetry",
				slog.String("failure_class", "telemetry_collect_failed"))
		}
		return nil
	}
	return tel
}

func (t *collectorTelemetry) Shutdown(ctx context.Context) {
	if t == nil || t.runtime == nil {
		return
	}
	t.shutdownOnce.Do(func() {
		noCancel := context.WithoutCancel(ctx)
		if err := t.runtime.Shutdown(noCancel); err != nil && t.runtime.Logger != nil {
			t.runtime.Logger.WarnContext(noCancel, "collector telemetry shutdown failed",
				slog.String("failure_class", "telemetry_shutdown_failed"))
		}
		if t.extraShutdown != nil {
			flushCtx, cancel := context.WithTimeout(noCancel, sdkotel.DefaultCollectorShutdownTimeout)
			defer cancel()
			if err := t.extraShutdown(flushCtx); err != nil && t.runtime.Logger != nil {
				t.runtime.Logger.WarnContext(noCancel, "collector fallback telemetry shutdown failed",
					slog.String("failure_class", "telemetry_shutdown_failed"))
			}
		}
	})
}

var otelGlobalsOnce sync.Once

// silenceOTelGlobals binds a discarding OpenTelemetry internal logger and
// global error handler once per process before any OTLP exporter is
// constructed. By default go.opentelemetry.io/otel writes plain-text
// diagnostics (including raw OTLP endpoint URLs and TLS certificate paths)
// directly to os.Stderr, which violates the canonical-JSON stderr and
// zero-secret-echo contracts.
func silenceOTelGlobals() {
	otelGlobalsOnce.Do(func() {
		otel.SetLogger(logr.Discard())
		otel.SetErrorHandler(otel.ErrorHandlerFunc(func(error) {}))
	})
}

func bootstrapCollectorTelemetry(
	ctx context.Context,
	req sdk.Request,
	stderr io.Writer,
	opts runOptions,
) (context.Context, *collectorTelemetry) {
	if ctx == nil {
		ctx = context.Background()
	}
	getenv := opts.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	writer := stderr
	if writer == nil {
		writer = io.Discard
	}
	silenceOTelGlobals()

	var (
		tracedCtx     context.Context
		rt            *sdkotel.CollectorRuntime
		extraShutdown func(context.Context) error
	)
	if !otlpEnvSafe(getenv) {
		tracedCtx, rt, extraShutdown = buildFallbackRuntime(ctx, req, writer)
		rt.Logger.WarnContext(tracedCtx, "invalid OTLP configuration; continuing with in-process telemetry only",
			slog.String("failure_class", "otlp_config_invalid"))
	} else {
		var err error
		tracedCtx, rt, err = sdkotel.BootstrapCollector(ctx, sdkotel.CollectorConfig{
			ServiceName:            serviceName,
			ServiceVersion:         collector.ComponentVersion,
			Component:              logComponent,
			RuntimeRole:            logRuntimeRole,
			LogWriter:              writer,
			DisableGlobalProviders: true,
		}, req)
		if err != nil {
			tracedCtx, rt, extraShutdown = buildFallbackRuntime(ctx, req, writer)
			rt.Logger.WarnContext(tracedCtx, "OTLP bootstrap failed; continuing with in-process telemetry only",
				slog.String("failure_class", "otlp_bootstrap_failed"))
		}
	}

	if opts.spanProcessor != nil && rt.TracerProvider != nil {
		rt.TracerProvider.RegisterSpanProcessor(opts.spanProcessor)
	}
	metrics, err := newOTelMetrics(rt.Meter(""))
	if err != nil && rt.Logger != nil {
		rt.Logger.WarnContext(tracedCtx, "failed to initialize collector metrics instruments",
			slog.String("failure_class", "metrics_init_failed"))
	}
	return tracedCtx, &collectorTelemetry{
		runtime:       rt,
		metrics:       metrics,
		extraShutdown: extraShutdown,
	}
}

func buildFallbackRuntime(
	ctx context.Context,
	req sdk.Request,
	writer io.Writer,
) (context.Context, *sdkotel.CollectorRuntime, func(context.Context) error) {
	b, _ := telemetrycontract.NewBootstrap(serviceName)
	logger := telemetrycontract.NewLoggerWithWriter(b, logComponent, logRuntimeRole, writer)
	tracedCtx := sdkotel.ExtractTraceContext(ctx, req.TraceContext)
	res := resource.NewWithAttributes("",
		attribute.String("service.name", b.ServiceName),
		attribute.String("service.namespace", b.ServiceNamespace),
		attribute.String("service.version", collector.ComponentVersion),
	)
	tp := sdktrace.NewTracerProvider(sdktrace.WithResource(res))
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(reader))
	rt := &sdkotel.CollectorRuntime{
		Bootstrap:      b,
		Logger:         logger,
		TracerProvider: tp,
		MeterProvider:  mp,
		ManualReader:   reader,
		Propagator:     sdkotel.NewPropagator(),
	}
	shutdown := func(sctx context.Context) error {
		return errors.Join(tp.Shutdown(sctx), mp.Shutdown(sctx))
	}
	return tracedCtx, rt, shutdown
}

// otlpEnvSafe validates OTEL_EXPORTER_OTLP_ENDPOINT and
// OTEL_EXPORTER_OTLP_PROTOCOL before passing them to BootstrapCollector so a
// malformed URL, embedded credential, query string, or unknown protocol can
// never be echoed into stderr logs.
func otlpEnvSafe(getenv func(string) string) bool {
	ep := strings.TrimSpace(getenv("OTEL_EXPORTER_OTLP_ENDPOINT"))
	if ep == "" {
		return true
	}
	if !isSafeOTLPEndpoint(ep) {
		return false
	}
	proto := strings.ToLower(strings.TrimSpace(getenv("OTEL_EXPORTER_OTLP_PROTOCOL")))
	switch proto {
	case "", string(sdkotel.OTLPProtocolGRPC), string(sdkotel.OTLPProtocolHTTP), "http":
		return true
	default:
		return false
	}
}

func isSafeOTLPEndpoint(ep string) bool {
	for i := 0; i < len(ep); i++ {
		c := ep[i]
		if c <= 0x20 || c == 0x7f || c == '@' || c == '?' || c == '#' {
			return false
		}
	}
	if strings.Contains(ep, "://") {
		u, err := url.Parse(ep)
		if err != nil {
			return false
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "http" && scheme != "https" {
			return false
		}
		if u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.TrimSpace(u.Host) == "" {
			return false
		}
	}
	return true
}

func encodeResultJSON(result sdk.Result) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// encodeBoundedResult encodes result for stdout and enforces maxResultBytes
// AFTER Result.Telemetry has been attached. When telemetry alone pushes the
// encoded payload over maxResultBytes, telemetry is dropped with a bounded
// canonical stderr WARN so facts survive within budget.
func encodeBoundedResult(
	ctx context.Context,
	result *sdk.Result,
	maxResultBytes int,
	logger *slog.Logger,
) ([]byte, error) {
	encoded, err := encodeResultJSON(*result)
	if err != nil {
		return nil, err
	}
	if maxResultBytes <= 0 || len(encoded) <= maxResultBytes {
		return encoded, nil
	}
	if result.Telemetry != nil {
		withTelemetryBytes := len(encoded)
		result.Telemetry = nil
		withoutTelemetry, err := encodeResultJSON(*result)
		if err != nil {
			return nil, err
		}
		if len(withoutTelemetry) <= maxResultBytes {
			if logger != nil {
				logger.WarnContext(context.WithoutCancel(ctx),
					"dropped collector telemetry to keep result within max_result_bytes",
					slog.Int("encoded_bytes", withTelemetryBytes),
					slog.Int("result_bytes", len(withoutTelemetry)),
					slog.Int("max_result_bytes", maxResultBytes))
			}
			return withoutTelemetry, nil
		}
		return nil, fmt.Errorf("%w: encoded result of %d bytes past the %d byte bound",
			errLimitExceeded, len(withoutTelemetry), maxResultBytes)
	}
	return nil, fmt.Errorf("%w: encoded result of %d bytes past the %d byte bound",
		errLimitExceeded, len(encoded), maxResultBytes)
}

func newFallbackLogger(stderr io.Writer) *slog.Logger {
	if stderr == nil {
		stderr = io.Discard
	}
	b, _ := telemetrycontract.NewBootstrap(serviceName)
	return telemetrycontract.NewLoggerWithWriter(b, logComponent, logRuntimeRole, stderr)
}

func logHealthWithLogger(ctx context.Context, logger *slog.Logger, health collector.Health, resource collector.ResourceUse) {
	if logger == nil {
		return
	}
	logger.InfoContext(context.WithoutCancel(ctx), "collector health",
		slog.Any("health", health),
		slog.Any("resource", resource))
}

// logHealth writes the operator health snapshot to stderr as a canonical
// structured JSON log record. Error and digest strings never carry credentials,
// raw URLs, or untrusted input.
func logHealth(stderr io.Writer, health collector.Health, resource collector.ResourceUse) {
	logHealthWithLogger(context.Background(), newFallbackLogger(stderr), health, resource)
}

// safeFailureClass maps any collector error to a closed-set, secret-free token
// safe for canonical stderr logs, health snapshots, and span error statuses.
func safeFailureClass(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, collector.ErrLiveProviderGated):
		return "live_provider_gated"
	case errors.Is(err, context.Canceled):
		return "claim_canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "claim_timeout"
	case errors.Is(err, errInvalidFlags):
		return "invalid_flags"
	case errors.Is(err, errUnsupportedProtocol):
		return "unsupported_protocol"
	case errors.Is(err, errInvalidTraceContext):
		return "invalid_trace_context"
	case errors.Is(err, errInvalidSDKRequest):
		return "invalid_sdk_request"
	case errors.Is(err, errInvalidSourceConfig):
		return "invalid_source_config"
	case errors.Is(err, errInvalidLimits):
		return "invalid_limits"
	case errors.Is(err, errRedactionKey):
		return "redaction_key_invalid"
	case errors.Is(err, errLimitExceeded):
		return "limit_exceeded"
	case errors.Is(err, errResultValidation):
		return "result_validation_failed"
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "wall-time bound"):
		return "claim_timeout"
	case strings.Contains(msg, "claimed "):
		return "claim_unauthorized"
	case strings.Contains(msg, "credential"):
		return "credential_unavailable"
	default:
		return "collection_failed"
	}
}
