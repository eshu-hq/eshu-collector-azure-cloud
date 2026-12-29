// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package main

import (
	"context"
	"time"

	collector "github.com/eshu-hq/eshu-collector-azure-cloud"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// instrumentProviderFactory wraps a PageProviderFactory so every page fetch is
// bracketed by an azure_cloud.fetch span and timed into
// eshu_dp_azure_fetch_duration_seconds.
func instrumentProviderFactory(
	inner collector.PageProviderFactory,
	tracer trace.Tracer,
	metrics *otelMetrics,
) collector.PageProviderFactory {
	if inner == nil || (tracer == nil && metrics == nil) {
		return inner
	}
	return instrumentedProviderFactory{
		inner:   inner,
		tracer:  tracer,
		metrics: metrics,
	}
}

type instrumentedProviderFactory struct {
	inner   collector.PageProviderFactory
	tracer  trace.Tracer
	metrics *otelMetrics
}

func (f instrumentedProviderFactory) PageProvider(
	ctx context.Context,
	boundary collector.Boundary,
	target collector.TargetConfig,
) (collector.PageProvider, error) {
	provider, err := f.inner.PageProvider(ctx, boundary, target)
	if err != nil || provider == nil {
		return provider, err
	}
	base := &instrumentedPageProvider{
		inner:      provider,
		tracer:     f.tracer,
		metrics:    f.metrics,
		scopeKind:  allowScopeKind(boundary.ScopeKind),
		sourceLane: allowSourceLane(boundary.SourceLane),
	}
	if changes, ok := provider.(collector.ResourceChangesProvider); ok {
		return &instrumentedResourceChangesProvider{
			instrumentedPageProvider: base,
			changes:                  changes,
		}, nil
	}
	return base, nil
}

type instrumentedPageProvider struct {
	inner      collector.PageProvider
	tracer     trace.Tracer
	metrics    *otelMetrics
	scopeKind  string
	sourceLane string
}

func (p *instrumentedPageProvider) NextPage(ctx context.Context, skipToken string) (collector.ResourceGraphPage, error) {
	fetchCtx := ctx
	var span trace.Span
	if p.tracer != nil {
		fetchCtx, span = p.tracer.Start(ctx, spanFetch, trace.WithAttributes(
			attribute.String("azure.scope_kind", p.scopeKind),
			attribute.String("azure.source_lane", p.sourceLane),
			attribute.String("azure.operation", "resources_list"),
			attribute.Bool("azure.resumed", skipToken != ""),
		))
		defer span.End()
	}
	start := time.Now()
	page, err := p.inner.NextPage(fetchCtx, skipToken)
	elapsed := time.Since(start)
	if err != nil {
		if span != nil {
			span.SetStatus(codes.Error, "fetch_failed")
		}
		p.metrics.RecordFetchDuration(fetchCtx, p.sourceLane, "resources_list", collector.StatusClassError, elapsed)
		return collector.ResourceGraphPage{}, err
	}
	if span != nil {
		span.SetAttributes(
			attribute.Int("azure.row_count", len(page.Rows)),
			attribute.Bool("azure.truncated", page.ResultTruncated),
		)
	}
	p.metrics.RecordFetchDuration(fetchCtx, p.sourceLane, "resources_list", collector.StatusClassSuccess, elapsed)
	return page, nil
}

func (p *instrumentedPageProvider) ScopeAccess(ctx context.Context) collector.ScopeAccess {
	return p.inner.ScopeAccess(ctx)
}

type instrumentedResourceChangesProvider struct {
	*instrumentedPageProvider
	changes collector.ResourceChangesProvider
}

func (p *instrumentedResourceChangesProvider) NextResourceChangesPage(
	ctx context.Context,
	skipToken string,
) (collector.ResourceChangesPage, error) {
	fetchCtx := ctx
	var span trace.Span
	if p.tracer != nil {
		fetchCtx, span = p.tracer.Start(ctx, spanFetch, trace.WithAttributes(
			attribute.String("azure.scope_kind", p.scopeKind),
			attribute.String("azure.source_lane", p.sourceLane),
			attribute.String("azure.operation", "resource_changes_list"),
			attribute.Bool("azure.resumed", skipToken != ""),
		))
		defer span.End()
	}
	start := time.Now()
	page, err := p.changes.NextResourceChangesPage(fetchCtx, skipToken)
	elapsed := time.Since(start)
	if err != nil {
		if span != nil {
			span.SetStatus(codes.Error, "fetch_failed")
		}
		p.metrics.RecordFetchDuration(fetchCtx, p.sourceLane, "resource_changes_list", collector.StatusClassError, elapsed)
		return collector.ResourceChangesPage{}, err
	}
	if span != nil {
		span.SetAttributes(
			attribute.Int("azure.row_count", len(page.Changes)),
			attribute.Bool("azure.truncated", page.ResultTruncated),
		)
	}
	p.metrics.RecordFetchDuration(fetchCtx, p.sourceLane, "resource_changes_list", collector.StatusClassSuccess, elapsed)
	return page, nil
}
