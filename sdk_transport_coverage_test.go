// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	sdkidentity "github.com/eshu-hq/eshu-sdk/factschema/identity"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
)

// stubRoundTripper is a hermetic HTTP transport for the Azure SDK clients: it
// serves one canned response without any network access, so the adapter tests
// prove the read-only SDK path without touching live Azure.
type stubRoundTripper struct {
	status int
	body   string
	err    error
}

func (s stubRoundTripper) Do(request *http.Request) (*http.Response, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &http.Response{
		Status:        http.StatusText(s.status),
		StatusCode:    s.status,
		Body:          io.NopCloser(strings.NewReader(s.body)),
		Header:        make(http.Header),
		ContentLength: int64(len(s.body)),
		Request:       request,
	}, nil
}

func armFallbackClientOptions(t *testing.T, transport stubRoundTripper) *arm.ClientOptions {
	t.Helper()
	return &arm.ClientOptions{
		ClientOptions: azcore.ClientOptions{Transport: transport},
	}
}

func TestARMFallbackGetResourceHermetic(t *testing.T) {
	t.Parallel()

	transport := stubRoundTripper{
		status: http.StatusOK,
		body:   `{"id":"x","name":"vm","type":"microsoft.compute/virtualmachines","properties":{"powerState":"running"}}`,
	}
	client, err := NewAzureSDKARMFallbackClientFromCredential(
		"11111111-1111-1111-1111-111111111111", stubTokenCredential{}, armFallbackClientOptions(t, transport),
	)
	if err != nil {
		t.Fatalf("explicit credential error = %v, want an injected client", err)
	}
	response, err := client.GetResource(context.Background(), LiveARMFallbackRequest{
		ResourceID:   liveTestVMID,
		ResourceType: "microsoft.compute/virtualmachines",
		APIVersion:   "2024-03-01",
	})
	if err != nil {
		t.Fatalf("GetResource() error = %v, want the canned properties", err)
	}
	if response.Extension["powerState"] != "running" {
		t.Errorf("extension = %v, want the canned properties object", response.Extension)
	}
}

func TestARMFallbackGetResourceSurfacesTransportError(t *testing.T) {
	t.Parallel()

	transport := stubRoundTripper{
		status: http.StatusForbidden,
		body:   `{"error":{"code":"AuthorizationFailed","message":"deny"}}`,
	}
	client, err := NewAzureSDKARMFallbackClientFromCredential(
		"11111111-1111-1111-1111-111111111111", stubTokenCredential{}, armFallbackClientOptions(t, transport),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.GetResource(context.Background(), LiveARMFallbackRequest{ResourceID: liveTestVMID}); err == nil {
		t.Error("denied GET succeeded, want the transport error")
	}
}

func TestResourceGraphQueryResourcesHermetic(t *testing.T) {
	t.Parallel()

	transport := stubRoundTripper{
		status: http.StatusOK,
		body: `{"totalRecords":1,"count":1,"resultTruncated":"false","$skipToken":"",
			"data":[{"id":"/subscriptions/sub-1/resourceGroups/rg/providers/Microsoft.Compute/virtualMachines/vm",
			"name":"vm","type":"microsoft.compute/virtualmachines","tenantId":"tenant-abc",
			"subscriptionId":"sub-1","resourceGroup":"rg","location":"eastus"}]}`,
	}
	options := &arm.ClientOptions{ClientOptions: azcore.ClientOptions{Transport: transport}}
	client, err := NewAzureSDKResourceGraphClientFromCredential(stubTokenCredential{}, options)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.QueryResources(context.Background(), LiveResourceGraphRequest{
		Query: "Resources | project id", Subscriptions: []string{"sub-1"}, PageSize: 100,
	})
	if err != nil {
		t.Fatalf("QueryResources() error = %v, want the canned page", err)
	}
	if len(response.Page.Rows) != 1 || response.Page.TotalRecords != 1 {
		t.Errorf("page = %+v, want the single canned row", response.Page)
	}
	if response.Page.Rows[0].ID == "" {
		t.Error("canned row lost its ARM id")
	}
}

func TestResourceGraphQueryResourcesSurfacesThrottle(t *testing.T) {
	t.Parallel()

	transport := stubRoundTripper{
		status: http.StatusTooManyRequests,
		body:   `{"error":{"code":"RateLimiting","message":"throttled"}}`,
	}
	options := &arm.ClientOptions{ClientOptions: azcore.ClientOptions{Transport: transport}}
	client, err := NewAzureSDKResourceGraphClientFromCredential(stubTokenCredential{}, options)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.QueryResources(context.Background(), LiveResourceGraphRequest{}); err == nil {
		t.Error("throttled query succeeded, want the transport error")
	}
}

func TestRedactSliceNestedShapes(t *testing.T) {
	t.Parallel()

	raw := map[string]any{
		"nested": []any{
			[]any{map[string]any{"adminPassword": "hunter2", "safe": "keep"}},
			"plain",
			42,
		},
	}
	redacted := RedactExtension(raw)
	data, err := json.Marshal(redacted.Extension)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "hunter2") {
		t.Error("nested secret survived redaction")
	}
	if !strings.Contains(string(data), "keep") {
		t.Error("nested safe metadata lost in redaction")
	}
}

func TestStableIDPanicsOnUnmarshalableIdentity(t *testing.T) {
	t.Parallel()

	defer func() {
		if recover() == nil {
			t.Error("identity.StableID accepted an unmarshalable identity, want the fail-closed panic")
		}
	}()
	_ = sdkidentity.StableID("t", map[string]any{"fn": func() {}})
}
