// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	collector "github.com/eshu-hq/eshu-collector-azure-cloud"
	sdk "github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/seed"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader, stdout io.Writer, stderr io.Writer) error {
	return runWithOptions(context.Background(), args, stdin, stdout, stderr, runOptions{getenv: os.Getenv})
}

func runWithEnv(args []string, stdin io.Reader, stdout io.Writer, stderr io.Writer, getenv func(string) string) error {
	return runWithOptions(context.Background(), args, stdin, stdout, stderr, runOptions{getenv: getenv})
}

func runWithOptions(
	ctx context.Context,
	args []string,
	stdin io.Reader,
	stdout io.Writer,
	stderr io.Writer,
	opts runOptions,
) error {
	if len(args) > 0 && args[0] == "seed" {
		executable, err := os.Executable()
		if err != nil {
			newFallbackLogger(stderr).ErrorContext(ctx, "seed failed",
				slog.String("failure_class", "seed_failed"))
			return fmt.Errorf("seed: resolve own executable: %w", err)
		}
		if err := seed.Run(args[1:], stdout, opts.getenv, executable, collector.ManifestYAML); err != nil {
			newFallbackLogger(stderr).ErrorContext(ctx, "seed failed",
				slog.String("failure_class", "seed_failed"))
			return err
		}
		return nil
	}

	flags := flag.NewFlagSet("collector", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	pages := flags.String("pages", "testdata/resources_page1.json,testdata/resources_page2.json", "comma-separated fixture page paths")
	inputPath := flags.String("input", "", "fixture page path (alias for --pages)")
	targets := flags.String("targets", "", "JSON array of bounded Azure scope shards (default: the parity fixture target)")
	instanceID := flags.String("collector-instance-id", "azure-instance-1", "collector instance that owns target policy")
	generationID := flags.String("generation-id", "", "durable generation id (default: derived per sweep)")
	redactionKeyFile := flags.String("redaction-key-file", "", "path to the read-only redaction key material file (enables tag/identity/DNS/image emission)")
	live := flags.Bool("live", false, "opt in to the live provider seam (fails closed while no live adapter is injected)")
	maxRecords := flags.Int("max-records", 0, "max records per claim (0 selects the default bound)")
	maxPayloadBytes := flags.Int("max-payload-bytes", 0, "max payload bytes per fact (0 selects the default bound)")
	maxResultBytes := flags.Int("max-result-bytes", 0, "max encoded result bytes (0 selects the default bound)")
	claimTimeoutSeconds := flags.Int("claim-timeout-seconds", 0, "claim timeout in seconds (0 selects the default bound)")
	sdkStdio := flags.Bool("sdk-stdio", false, "read one collector SDK host request from stdin")
	if err := flags.Parse(args); err != nil {
		wrapped := fmt.Errorf("%w: %w", errInvalidFlags, err)
		newFallbackLogger(stderr).ErrorContext(ctx, "collector run failed",
			slog.String("failure_class", safeFailureClass(wrapped)))
		return wrapped
	}

	var pagesSet, inputSet bool
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "pages":
			pagesSet = true
		case "input":
			inputSet = true
		}
	})
	resolvedPages, err := resolveLocalPages(*pages, *inputPath, pagesSet, inputSet)
	if err != nil {
		wrapped := fmt.Errorf("%w: %w", errInvalidFlags, err)
		newFallbackLogger(stderr).ErrorContext(ctx, "collector run failed",
			slog.String("failure_class", safeFailureClass(wrapped)))
		return wrapped
	}
	if *maxRecords < 0 || *maxPayloadBytes < 0 || *maxResultBytes < 0 || *claimTimeoutSeconds < 0 {
		wrapped := fmt.Errorf("%w: limits must be non-negative (0 selects defaults)", errInvalidLimits)
		newFallbackLogger(stderr).ErrorContext(ctx, "collector run failed",
			slog.String("failure_class", safeFailureClass(wrapped)))
		return wrapped
	}

	limits := collector.DefaultResourceUse()
	if *maxRecords > 0 {
		limits.MaxRecordsPerClaim = *maxRecords
	}
	if *maxPayloadBytes > 0 {
		limits.MaxPayloadBytes = *maxPayloadBytes
	}
	if *maxResultBytes > 0 {
		limits.MaxResultBytes = *maxResultBytes
	}
	if *claimTimeoutSeconds > 0 {
		limits.ClaimTimeoutSeconds = *claimTimeoutSeconds
	}

	monitor := collector.NewMonitor()
	monitor.SetResource(limits)

	var (
		plan        stdioPlan
		localOpts   localOptions
		sdkReq      sdk.Request
		isLive      bool
		scopeKind   string
		sourceLane  string
		decodeError error
	)
	if *sdkStdio {
		plan, decodeError = parseSDKStdio(stdin)
		if decodeError == nil {
			limits = plan.limits
			monitor.SetResource(limits)
			isLive = plan.live
			if !plan.live {
				monitor.MarkFixtureOnly()
			}
			sdkReq = sdk.Request{
				ProtocolVersion: sdk.ProtocolVersionV1Alpha1,
				Claim:           plan.claim,
				Contract:        plan.contract,
				TraceContext:    plan.traceContext,
			}
			scopeKind, sourceLane = claimTargetTelemetryDims(plan.collectorID, plan.targets, plan.claim)
		}
	} else {
		localOpts = localOptions{
			pages:            resolvedPages,
			targetsJSON:      strings.TrimSpace(*targets),
			collectorID:      strings.TrimSpace(*instanceID),
			generationID:     strings.TrimSpace(*generationID),
			redactionKeyFile: strings.TrimSpace(*redactionKeyFile),
			live:             *live,
		}
		isLive = localOpts.live
		if !localOpts.live {
			monitor.MarkFixtureOnly()
		}
		if parsedTargets, parseErr := localTargets(localOpts.targetsJSON); parseErr == nil && len(parsedTargets) == 1 {
			scopeKind, sourceLane = targetTelemetryDims(parsedTargets[0])
		}
	}

	tracedCtx, tel := bootstrapCollectorTelemetry(ctx, sdkReq, stderr, opts)
	defer tel.Shutdown(tracedCtx)

	if decodeError != nil {
		failureClass := safeFailureClass(decodeError)
		monitor.ObserveFailure(failureClass)
		health, resource := monitor.Snapshot()
		logHealthWithLogger(tracedCtx, tel.Logger(), health, resource)
		tel.Logger().ErrorContext(context.WithoutCancel(tracedCtx), "collector request rejected",
			slog.String("failure_class", failureClass))
		return decodeError
	}

	collectCtx, collectSpan := tel.Tracer().Start(tracedCtx, spanCollect, trace.WithAttributes(
		attribute.String("collector.mode", allowMode(isLive)),
		attribute.String("azure.scope_kind", allowScopeKind(scopeKind)),
		attribute.String("azure.source_lane", allowSourceLane(sourceLane)),
	))
	start := time.Now()

	var result resultWithMeta
	if *sdkStdio {
		result, err = runWithTimeoutContext(collectCtx, func(workCtx context.Context) (resultWithMeta, error) {
			return collectStdioPlanWithTelemetry(workCtx, plan, tel.Tracer(), tel.metrics)
		}, limits)
	} else {
		result, err = runWithTimeoutContext(collectCtx, func(workCtx context.Context) (resultWithMeta, error) {
			return collectLocalWithTelemetry(workCtx, localOpts, limits, tel.Tracer(), tel.metrics)
		}, limits)
	}
	elapsed := time.Since(start)

	claimStatus := collector.ClaimStatusSucceeded
	if err != nil {
		claimStatus = collector.ClaimStatusFailed
	} else if result.result.State == sdk.ResultPartial || result.warningCount > 0 {
		claimStatus = collector.ClaimStatusPartial
	}
	tel.metrics.RecordRemainingWarnings(collectCtx, scopeKind, sourceLane, result.result)
	tel.metrics.EnsureClaimRecorded(collectCtx, claimStatus)
	tel.metrics.RecordCollectDuration(collectCtx, isLive, claimStatus, elapsed)

	collectSpan.SetAttributes(
		attribute.Int("azure.fact_count", result.factCount),
		attribute.Int("azure.warning_count", result.warningCount),
		attribute.String("azure.claim_status", allowClaimStatus(claimStatus)),
	)
	if err != nil {
		collectSpan.SetStatus(codes.Error, safeFailureClass(err))
	}
	collectSpan.End()

	telemetryDelta := tel.Collect(collectCtx)
	if opts.onTelemetry != nil {
		opts.onTelemetry(telemetryDelta)
	}

	var encoded []byte
	if err == nil {
		result.result.Telemetry = telemetryDelta
		encoded, err = encodeBoundedResult(collectCtx, &result.result, limits.MaxResultBytes, tel.Logger())
		if err == nil {
			err = validateResult(result.result)
		}
	}

	monitor.ObserveCounts(result.factCount, result.warningCount)
	if err != nil {
		failureClass := safeFailureClass(err)
		monitor.ObserveFailure(failureClass)
		health, resource := monitor.Snapshot()
		logHealthWithLogger(collectCtx, tel.Logger(), health, resource)
		tel.Logger().ErrorContext(context.WithoutCancel(collectCtx), "collector run failed",
			slog.String("failure_class", failureClass))
		return err
	}
	// Only a completed collection moves the success digest; terminal outcomes
	// observe as failures and unchanged outcomes leave the last good digest
	// alone.
	if result.digest != "" {
		monitor.ObserveSuccess(result.digest, time.Now().UTC())
	}
	health, resource := monitor.Snapshot()
	logHealthWithLogger(collectCtx, tel.Logger(), health, resource)
	tel.Shutdown(collectCtx)
	_, err = stdout.Write(encoded)
	return err
}

func claimTargetTelemetryDims(collectorID string, targets []collector.TargetConfig, claim sdk.Claim) (string, string) {
	source := &collector.Source{
		Config: collector.Config{
			CollectorInstanceID: collectorID,
			Targets:             targets,
		},
	}
	target, err := source.AuthorizeClaim(claim)
	if err != nil {
		return "", ""
	}
	return targetTelemetryDims(target)
}

func targetTelemetryDims(target collector.TargetConfig) (string, string) {
	lane := strings.TrimSpace(target.SourceLane)
	if lane == "" {
		lane = collector.SourceLaneResourceGraph
	}
	return target.ScopeKind, lane
}

func resolveLocalPages(pagesVal, inputVal string, pagesSet, inputSet bool) ([]string, error) {
	if pagesSet && inputSet {
		return nil, fmt.Errorf("--input and --pages are mutually exclusive")
	}
	if inputSet {
		return splitPages(inputVal), nil
	}
	return splitPages(pagesVal), nil
}

func splitPages(raw string) []string {
	var out []string
	for _, page := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(page); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
