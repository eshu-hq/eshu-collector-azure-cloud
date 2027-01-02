// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package collector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/cloud"
	sdk "github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/conformance"
)

const (
	producerFixturePath    = "testdata/conformance/producer-fixture.json"
	producerFixturePinPath = "testdata/conformance/producer-fixture.pin.json"
	producerPlaceholderURL = "https://azure.example.test"
)

// TestProducerFixtureConformance drives the collector's real Source.Collect()
// path offline against a local HTTPS Azure Resource Graph stub server (zero
// external network, zero real credentials) and the fixture resource_changes
// lane, verifying every manifest-declared fact kind against fixturepack
// schemas, the SDK contract, two-run determinism, redaction/share-safety,
// placeholder hosts, and the committed producer fixture and digest pin.
func TestProducerFixtureConformance(t *testing.T) {
	t.Parallel()

	server := newConformanceResourceGraphServer(t)
	defer server.Close()

	rgClient, err := NewAzureSDKResourceGraphClientFromCredential(stubTokenCredential{}, &arm.ClientOptions{
		ClientOptions: azcore.ClientOptions{
			Cloud: cloud.Configuration{
				Services: map[cloud.ServiceName]cloud.ServiceConfiguration{
					cloud.ResourceManager: {
						Endpoint: server.URL,
						Audience: ResourceGraphEndpoint,
					},
				},
			},
			Transport: server.Client(),
		},
	})
	if err != nil {
		t.Fatalf("build offline azure resource graph client: %v", err)
	}

	target := TargetConfig{
		TenantID:           "tenant-example-001",
		ScopeKind:          ScopeKindSubscription,
		ProviderScopeID:    "11111111-1111-1111-1111-111111111111",
		ResourceTypeFamily: "microsoft.compute",
		LocationBucket:     "eastus",
		CredentialRef:      "azure-read-only-spn",
		SourceURI:          server.URL + "/",
		FencingToken:       1,
	}
	scopeID, err := ScopeIDForTarget(target)
	if err != nil {
		t.Fatalf("ScopeIDForTarget() error = %v", err)
	}
	claim := conformanceClaim(scopeID)
	factory := LiveProviderFactory{ResourceGraphClient: rgClient}
	redactionKey := testRedactionKey(t)

	collectOnce := func() (sdk.Result, error) {
		source := &Source{
			Config: Config{
				CollectorInstanceID: "azure-instance-1",
				Targets:             []TargetConfig{target},
			},
			ProviderFactory: factory,
			Metrics:         NewCountingMetrics(),
			RedactionKey:    redactionKey,
			Clock:           testObservedAt,
		}
		return source.Collect(context.Background(), claim)
	}

	manifest := loadManifest(t)
	contract := manifest.Contract()
	coreFacts, reserved := coreTestAuthorization(t)
	schemas := azurePayloadSchemas(t)

	baseOpts := conformance.ProducerFixtureOptions{
		PayloadSchemas:    schemas,
		Contract:          &contract,
		Manifest:          &manifest,
		CoreFacts:         coreFacts,
		ReservedFactKinds: reserved,
		HostRewrites: map[string]string{
			server.URL:            producerPlaceholderURL,
			ResourceGraphEndpoint: producerPlaceholderURL + "/",
		},
		EnforcePlaceholderHosts: true,
	}

	if os.Getenv("UPDATE_PRODUCER_FIXTURE") == "1" {
		artifact, err := conformance.VerifyProducerFixture(conformance.VerifyProducerFixtureOptions{
			ProducerFixtureOptions: baseOpts,
			Collect:                collectOnce,
		})
		if err != nil {
			t.Fatalf("record producer fixture: %v", err)
		}
		writeCommittedProducerFixture(t, artifact)
	}

	committedJSON, err := os.ReadFile(producerFixturePath)
	if err != nil {
		t.Fatalf("read committed producer fixture %s: %v", producerFixturePath, err)
	}
	committedPin := readCommittedProducerPin(t, producerFixturePinPath)

	artifact, err := conformance.VerifyProducerFixture(conformance.VerifyProducerFixtureOptions{
		ProducerFixtureOptions: baseOpts,
		Collect:                collectOnce,
		CommittedJSON:          committedJSON,
		CommittedSHA256:        committedPin.SHA256,
	})
	if err != nil {
		t.Fatalf("VerifyProducerFixture() error = %v", err)
	}

	assertCommittedPinMatches(t, committedPin, artifact.Pin(producerFixturePath))
	assertProducerFixtureRedactionAndHosts(t, artifact.CanonicalJSON)
	assertProducerFixtureDecodesCanonical(t, artifact.CanonicalJSON)

	var changesKinds []string
	t.Run("resource_changes_lane", func(t *testing.T) {
		changesTarget := target
		changesTarget.SourceLane = SourceLaneResourceChanges
		changesTarget.SourceURI = producerPlaceholderURL + "/"
		changesScopeID, err := ScopeIDForTarget(changesTarget)
		if err != nil {
			t.Fatalf("ScopeIDForTarget(resource_changes) error = %v", err)
		}
		changesClaim := conformanceClaim(changesScopeID)
		provider, err := NewFixtureResourceChangesPageProviderFromFiles(ScopeAccess{}, "testdata/resourcechanges_page1.json")
		if err != nil {
			t.Fatalf("NewFixtureResourceChangesPageProviderFromFiles() error = %v", err)
		}
		collectChanges := func() (sdk.Result, error) {
			source := &Source{
				Config: Config{
					CollectorInstanceID: "azure-instance-1",
					Targets:             []TargetConfig{changesTarget},
				},
				ProviderFactory: StaticFixtureFactory(provider),
				Metrics:         NewCountingMetrics(),
				RedactionKey:    redactionKey,
				Clock:           testObservedAt,
			}
			return source.Collect(context.Background(), changesClaim)
		}
		changesArtifact, err := conformance.VerifyProducerFixture(conformance.VerifyProducerFixtureOptions{
			ProducerFixtureOptions: conformance.ProducerFixtureOptions{
				PayloadSchemas:          schemas,
				Contract:                &contract,
				Manifest:                &manifest,
				CoreFacts:               coreFacts,
				ReservedFactKinds:       reserved,
				HostRewrites:            map[string]string{ResourceGraphEndpoint: producerPlaceholderURL + "/"},
				EnforcePlaceholderHosts: true,
			},
			Collect: collectChanges,
		})
		if err != nil {
			t.Fatalf("VerifyProducerFixture(resource_changes) error = %v", err)
		}
		text := string(changesArtifact.CanonicalJSON)
		for _, forbidden := range []string{"actor-raw-guid-0001", "actor-raw-guid-0002", "raw-body-must-not-persist"} {
			if strings.Contains(text, forbidden) {
				t.Errorf("resource_changes fixture leaked forbidden value %q", forbidden)
			}
		}
		changesKinds = changesArtifact.FactKinds
	})

	assertAllManifestKindsCovered(t, manifest, artifact.FactKinds, changesKinds)
}

func conformanceClaim(scopeID string) sdk.Claim {
	return sdk.Claim{
		ComponentID:   ComponentID,
		InstanceID:    "azure-instance-1",
		CollectorKind: CollectorKind,
		SourceSystem:  SourceSystem,
		Scope:         sdk.Scope{ID: scopeID, Kind: ScopeKindSubscription},
		SourceRunID:   "source-run-conformance-1",
		GenerationID:  "generation-conformance-1",
		WorkItemID:    "work-item-conformance-1",
		FencingToken:  "fence-1",
		Attempt:       1,
		Deadline:      testObservedAt().Add(time.Hour),
		ConfigHandle:  "config-handle-conformance-1",
	}
}

func newConformanceResourceGraphServer(t *testing.T) *httptest.Server {
	t.Helper()

	type queryRequest struct {
		Options struct {
			SkipToken string `json:"$skipToken"`
		} `json:"options"`
	}

	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/providers/Microsoft.ResourceGraph/resources" {
			http.Error(w, "unexpected resource graph request", http.StatusNotFound)
			return
		}
		var req queryRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid query request body", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Options.SkipToken {
		case "":
			_, _ = w.Write([]byte(conformanceResourceGraphPage1))
		case "conformance-skip-page-2":
			_, _ = w.Write([]byte(conformanceResourceGraphPage2))
		default:
			http.Error(w, "unexpected skip token", http.StatusBadRequest)
		}
	}))
}

func readCommittedProducerPin(t *testing.T, path string) conformance.ProducerFixturePin {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read committed producer fixture pin %s: %v", path, err)
	}
	var pin conformance.ProducerFixturePin
	if err := json.Unmarshal(raw, &pin); err != nil {
		t.Fatalf("decode committed producer fixture pin %s: %v", path, err)
	}
	if pin.SchemaVersion != conformance.ProducerFixturePinSchemaVersion {
		t.Fatalf("pin schema_version = %q, want %q", pin.SchemaVersion, conformance.ProducerFixturePinSchemaVersion)
	}
	if pin.FixturePath != producerFixturePath {
		t.Fatalf("pin fixture_path = %q, want %q", pin.FixturePath, producerFixturePath)
	}
	if strings.TrimSpace(pin.SHA256) == "" {
		t.Fatalf("pin sha256 is empty in %s", path)
	}
	return pin
}

func writeCommittedProducerFixture(t *testing.T, artifact conformance.ProducerFixtureArtifact) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(producerFixturePath), 0o750); err != nil {
		t.Fatalf("mkdir conformance testdata dir: %v", err)
	}
	if err := os.WriteFile(producerFixturePath, artifact.CanonicalJSON, 0o600); err != nil {
		t.Fatalf("write %s: %v", producerFixturePath, err)
	}
	pinBytes, err := json.MarshalIndent(artifact.Pin(producerFixturePath), "", "  ")
	if err != nil {
		t.Fatalf("marshal producer fixture pin: %v", err)
	}
	pinBytes = append(pinBytes, '\n')
	if err := os.WriteFile(producerFixturePinPath, pinBytes, 0o600); err != nil {
		t.Fatalf("write %s: %v", producerFixturePinPath, err)
	}
}

func assertCommittedPinMatches(t *testing.T, want, got conformance.ProducerFixturePin) {
	t.Helper()
	if got.SchemaVersion != want.SchemaVersion {
		t.Errorf("pin schema_version = %q, want %q", got.SchemaVersion, want.SchemaVersion)
	}
	if got.FixturePath != want.FixturePath {
		t.Errorf("pin fixture_path = %q, want %q", got.FixturePath, want.FixturePath)
	}
	if got.SHA256 != want.SHA256 {
		t.Errorf("pin sha256 = %q, want %q", got.SHA256, want.SHA256)
	}
	if got.FactCount != want.FactCount {
		t.Errorf("pin fact_count = %d, want %d", got.FactCount, want.FactCount)
	}
	if !slices.Equal(got.FactKinds, want.FactKinds) {
		t.Errorf("pin fact_kinds = %v, want %v", got.FactKinds, want.FactKinds)
	}
}

func assertProducerFixtureRedactionAndHosts(t *testing.T, canonicalJSON []byte) {
	t.Helper()
	text := string(canonicalJSON)
	for _, forbidden := range []string{
		"fixture-secret-password",
		"fixture-cloud-init-secret",
		"DefaultEndpointsProtocol=https;AccountKey=FIXTURE==",
		"aaaaaaaa-1111-2222-3333-444444444444",
		"bbbbbbbb-1111-2222-3333-444444444444",
		"dddddddd-1111-2222-3333-444444444444",
		"app.example.test",
		"127.0.0.1",
		"management.azure.com",
	} {
		if strings.Contains(text, forbidden) {
			t.Errorf("canonical producer fixture leaked forbidden value %q", forbidden)
		}
	}
	for _, required := range []string{
		producerPlaceholderURL + "/",
		"redacted:hmac-sha256:",
	} {
		if !strings.Contains(text, required) {
			t.Errorf("canonical producer fixture missing required marker %q", required)
		}
	}
}

func assertProducerFixtureDecodesCanonical(t *testing.T, canonicalJSON []byte) {
	t.Helper()
	var res sdk.Result
	if err := json.Unmarshal(canonicalJSON, &res); err != nil {
		t.Fatalf("unmarshal canonical producer fixture: %v", err)
	}
	assertReducerDecodes(t, res.Facts)
}

func assertAllManifestKindsCovered(t *testing.T, manifest conformance.Manifest, kindSets ...[]string) {
	t.Helper()
	seen := make(map[string]bool)
	for _, kinds := range kindSets {
		for _, kind := range kinds {
			seen[kind] = true
		}
	}
	declared := make(map[string]bool, len(manifest.Spec.EmittedFacts))
	for _, family := range manifest.Spec.EmittedFacts {
		declared[family.Kind] = true
		if !seen[family.Kind] {
			t.Errorf("manifest-declared fact kind %q was not emitted during producer conformance", family.Kind)
		}
	}
	for kind := range seen {
		if !declared[kind] {
			t.Errorf("producer conformance emitted undeclared fact kind %q", kind)
		}
	}
}

const conformanceResourceGraphPage1 = `{
  "totalRecords": 5,
  "count": 3,
  "resultTruncated": "false",
  "$skipToken": "conformance-skip-page-2",
  "data": [
    {
      "id": "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-app/providers/Microsoft.Compute/virtualMachines/vm-web-01",
      "name": "vm-web-01",
      "type": "microsoft.compute/virtualmachines",
      "tenantId": "tenant-example-001",
      "subscriptionId": "11111111-1111-1111-1111-111111111111",
      "resourceGroup": "rg-app",
      "location": "eastus",
      "kind": "",
      "managedBy": "",
      "apiVersion": "2023-09-01",
      "sku": {"name": "Standard_D2s_v3", "tier": "Standard"},
      "identity": {
        "type": "SystemAssigned, UserAssigned",
        "principalId": "aaaaaaaa-1111-2222-3333-444444444444",
        "tenantId": "99999999-9999-9999-9999-999999999999",
        "userAssignedIdentities": {
          "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-app/providers/Microsoft.ManagedIdentity/userAssignedIdentities/uami-a": {
            "principalId": "bbbbbbbb-1111-2222-3333-444444444444",
            "clientId": "dddddddd-1111-2222-3333-444444444444"
          }
        }
      },
      "tags": {"env": "prod", "team": "platform"},
      "properties": {
        "provisioningState": "Succeeded",
        "hardwareProfile": {"vmSize": "Standard_D2s_v3"},
        "osProfile": {"adminPassword": "fixture-secret-password", "computerName": "vm-web-01"},
        "customData": "fixture-cloud-init-secret",
        "connectionString": "DefaultEndpointsProtocol=https;AccountKey=FIXTURE=="
      },
      "timestamp": "2026-06-09T11:30:00Z"
    },
    {
      "id": "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-net/providers/Microsoft.Network/virtualNetworks/vnet-core/subnets/web",
      "name": "web",
      "type": "microsoft.network/virtualnetworks/subnets",
      "tenantId": "tenant-example-001",
      "subscriptionId": "11111111-1111-1111-1111-111111111111",
      "resourceGroup": "rg-net",
      "location": "eastus",
      "kind": "",
      "managedBy": "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-net/providers/Microsoft.Network/virtualNetworks/vnet-core",
      "apiVersion": "2023-05-01",
      "sku": null,
      "identity": null,
      "tags": {},
      "properties": {"provisioningState": "Succeeded", "addressPrefix": "10.0.1.0/24"},
      "timestamp": "2026-06-09T11:31:00Z"
    },
    {
      "id": "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-dns/providers/Microsoft.Network/dnsZones/example.test/CNAME/api",
      "name": "api",
      "type": "microsoft.network/dnszones/cname",
      "tenantId": "tenant-example-001",
      "subscriptionId": "11111111-1111-1111-1111-111111111111",
      "resourceGroup": "rg-dns",
      "location": "global",
      "apiVersion": "2018-05-01",
      "properties": {
        "TTL": 300,
        "CNAMERecord": {"cname": "app.example.test"}
      },
      "timestamp": "2026-06-09T11:32:00Z"
    }
  ]
}`

const conformanceResourceGraphPage2 = `{
  "totalRecords": 5,
  "count": 2,
  "resultTruncated": "false",
  "$skipToken": "",
  "data": [
    {
      "id": "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-app/providers/Microsoft.App/containerApps/orders-api",
      "name": "orders-api",
      "type": "microsoft.app/containerapps",
      "tenantId": "tenant-example-001",
      "subscriptionId": "11111111-1111-1111-1111-111111111111",
      "resourceGroup": "rg-app",
      "location": "eastus",
      "apiVersion": "2024-03-01",
      "properties": {
        "template": {
          "containers": [
            {
              "name": "api",
              "image": "registry.example.test/team/api@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
            },
            {
              "name": "worker",
              "image": "registry.example.test/team/worker:2.1.0"
            }
          ]
        }
      },
      "timestamp": "2026-06-09T11:33:00Z"
    },
    {
      "id": "not-an-arm-id",
      "name": "malformed",
      "type": "microsoft.compute/virtualmachines",
      "tenantId": "tenant-example-001",
      "subscriptionId": "11111111-1111-1111-1111-111111111111",
      "resourceGroup": "rg-app",
      "location": "eastus",
      "timestamp": "2026-06-09T11:34:00Z"
    }
  ]
}`
