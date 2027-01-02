// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"fmt"
	"strings"

	sdk "github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/marker"
	"github.com/eshu-hq/eshu-sdk/factschema"
	cloudv1 "github.com/eshu-hq/eshu-sdk/factschema/cloud/v1"
	sdkidentity "github.com/eshu-hq/eshu-sdk/factschema/identity"
)

// NewCloudResourceEnvelope builds the canonical provider-neutral cloud.resource
// fact alongside azure_cloud_resource for one normalized Azure resource. It
// sets Provider to "azure", preserves the redacted provider extension under
// polymorphic top-level attributes, and derives a deterministic canonical
// stable key independent of volatile extension or tag churn.
func NewCloudResourceEnvelope(observation ResourceObservation) (sdk.Fact, error) {
	if err := validateBoundary(observation.Boundary); err != nil {
		return sdk.Fact{}, err
	}
	armResourceID := strings.TrimSpace(observation.ARMResourceID)
	if armResourceID == "" {
		return sdk.Fact{}, fmt.Errorf("cloud resource observation requires arm_resource_id")
	}
	identity := observation.Identity
	if strings.TrimSpace(identity.Normalized) == "" {
		parsed, err := ParseARMIdentity(armResourceID)
		if err != nil {
			return sdk.Fact{}, fmt.Errorf("normalize arm identity: %w", err)
		}
		identity = parsed
	}

	accountID := strings.TrimSpace(identity.SubscriptionID)
	if accountID == "" {
		accountID = strings.TrimSpace(observation.Boundary.ProviderScopeID)
	}

	stableKey := sdkidentity.StableID(factschema.FactKindCloudResource, map[string]any{
		"provider":      CollectorKind,
		"normalized_id": identity.Normalized,
		"resource_type": identity.ResourceType,
		"source_lane":   observation.Boundary.SourceLane,
		"tenant_id":     observation.Boundary.TenantID,
	})

	redaction := RedactExtension(observation.RawExtension)
	extension := map[string]any{
		"schema_version": AzureExtensionSchemaVersion,
		"data":           redaction.Extension,
		"redacted":       redaction.Redacted,
		"redacted_keys":  redaction.RedactedKeys,
		"managed_by":     strings.TrimSpace(observation.ManagedBy),
		"api_version":    strings.TrimSpace(observation.APIVersion),
		"has_identity":   observation.HasIdentity,
	}

	var state *string
	if ps, ok := redaction.Extension["provisioningState"].(string); ok {
		state = optionalStringPtr(ps)
	}

	attributes := map[string]any{
		"collector_kind":           CollectorKind,
		"tenant_id":                observation.Boundary.TenantID,
		"scope_kind":               observation.Boundary.ScopeKind,
		"provider_scope_id":        observation.Boundary.ProviderScopeID,
		"source_lane":              observation.Boundary.SourceLane,
		"arm_resource_id":          armResourceID,
		"subscription_id":          identity.SubscriptionID,
		"resource_group":           identity.ResourceGroup,
		"provider_namespace":       identity.ProviderNamespace,
		"location":                 strings.TrimSpace(observation.Boundary.LocationBucket),
		"kind":                     strings.TrimSpace(observation.Kind),
		"sku_class":                strings.TrimSpace(observation.SKUClass),
		"redaction_policy_version": RedactionPolicyVersion,
		"extension":                extension,
	}

	payload, err := factschema.EncodeCloudResource(cloudv1.Resource{
		Provider:             CollectorKind,
		AccountID:            accountID,
		ResourceID:           armResourceID,
		ResourceType:         identity.ResourceType,
		Region:               optionalStringPtr(observation.Boundary.LocationBucket),
		NormalizedResourceID: optionalStringPtr(identity.Normalized),
		Name:                 optionalStringPtr(identity.ResourceName),
		State:                state,
		ServiceKind:          optionalStringPtr(identity.ProviderNamespace),
		Tags:                 cloneStringMap(observation.Tags),
		CollectorInstanceID:  optionalStringPtr(observation.Boundary.CollectorInstanceID),
		ProviderTime:         timeStringPtr(observation.ProviderTime),
		Attributes:           attributes,
	})
	if err != nil {
		return sdk.Fact{}, fmt.Errorf("encode cloud.resource payload: %w", err)
	}

	return newFact(
		observation.Boundary,
		factschema.FactKindCloudResource,
		CloudResourceSchemaVersion,
		stableKey,
		sourceRecordID(observation.SourceRecordID, identity.Normalized),
		observation.SourceURI,
		payload,
	), nil
}

// NewCloudTagObservationEnvelope builds the canonical provider-neutral
// cloud.tag_observation fact alongside azure_tag_observation. Tag values are
// fingerprinted with the provided redaction key and never carried raw. It fails
// closed on a zero redaction key or missing usable tags.
func NewCloudTagObservationEnvelope(observation ResourceObservation, key marker.Key) (sdk.Fact, error) {
	if err := validateBoundary(observation.Boundary); err != nil {
		return sdk.Fact{}, err
	}
	if key.IsZero() {
		return sdk.Fact{}, fmt.Errorf("cloud tag observation requires a redaction key")
	}
	armResourceID := strings.TrimSpace(observation.ARMResourceID)
	if armResourceID == "" {
		return sdk.Fact{}, fmt.Errorf("cloud tag observation requires arm_resource_id")
	}
	identity := observation.Identity
	if strings.TrimSpace(identity.Normalized) == "" {
		parsed, err := ParseARMIdentity(armResourceID)
		if err != nil {
			return sdk.Fact{}, fmt.Errorf("normalize arm identity: %w", err)
		}
		identity = parsed
	}

	fingerprints, tagKeys, truncated := FingerprintTagValues(observation.Tags, key)
	if len(fingerprints) == 0 {
		return sdk.Fact{}, fmt.Errorf("cloud tag observation requires at least one tag")
	}

	stableKey := sdkidentity.StableID(factschema.FactKindCloudTagObservation, map[string]any{
		"provider":      CollectorKind,
		"normalized_id": identity.Normalized,
		"resource_type": identity.ResourceType,
		"source_lane":   observation.Boundary.SourceLane,
		"tenant_id":     observation.Boundary.TenantID,
	})

	sourceKind := "direct"
	payload, err := factschema.EncodeCloudTagObservation(cloudv1.TagObservation{
		Provider:               CollectorKind,
		ResourceID:             armResourceID,
		ResourceType:           identity.ResourceType,
		TagValueFingerprints:   fingerprints,
		AccountID:              optionalStringPtr(identity.SubscriptionID),
		Region:                 optionalStringPtr(observation.Boundary.LocationBucket),
		NormalizedResourceID:   optionalStringPtr(identity.Normalized),
		ResourceGroup:          optionalStringPtr(identity.ResourceGroup),
		ServiceKind:            optionalStringPtr(identity.ProviderNamespace),
		ResourceName:           optionalStringPtr(identity.ResourceName),
		TagKeys:                tagKeys,
		TagCount:               int64Ptr(int64(len(fingerprints))),
		TagTruncated:           &truncated,
		SourceKind:             &sourceKind,
		ProviderTime:           timeStringPtr(observation.ProviderTime),
		RedactionPolicyVersion: stringPtr(RedactionPolicyVersion),
	})
	if err != nil {
		return sdk.Fact{}, fmt.Errorf("encode cloud.tag_observation payload: %w", err)
	}

	return newFact(
		observation.Boundary,
		factschema.FactKindCloudTagObservation,
		CloudTagObservationSchemaVersion,
		stableKey,
		sourceRecordID(observation.SourceRecordID, identity.Normalized),
		observation.SourceURI,
		payload,
	), nil
}

// NewCloudWarningEnvelope builds the canonical provider-neutral cloud.warning
// fact alongside azure_collection_warning for one explicit partial,
// permission-hidden, truncation, throttle, fallback, stale, unsupported, or
// redaction coverage outcome.
func NewCloudWarningEnvelope(observation WarningObservation) (sdk.Fact, error) {
	if err := validateBoundary(observation.Boundary); err != nil {
		return sdk.Fact{}, err
	}
	warningKind := strings.TrimSpace(observation.WarningKind)
	if warningKind == "" {
		return sdk.Fact{}, fmt.Errorf("cloud warning observation requires warning_kind")
	}
	outcome := strings.TrimSpace(observation.Outcome)
	if outcome == "" {
		outcome = OutcomePartial
	}

	hiddenCount, err := nonNegativeInt32PayloadCount("cloud.warning hidden_count", observation.HiddenResourceCount)
	if err != nil {
		return sdk.Fact{}, err
	}

	stableKey := sdkidentity.StableID(factschema.FactKindCloudWarning, map[string]any{
		"provider":        CollectorKind,
		"generation_id":   observation.Boundary.GenerationID,
		"resource_family": observation.Boundary.ResourceTypeFamily,
		"scope_id":        observation.Boundary.ScopeID,
		"source_lane":     observation.Boundary.SourceLane,
		"warning_kind":    warningKind,
	})

	payload, err := factschema.EncodeCloudWarning(cloudv1.Warning{
		Provider:            CollectorKind,
		WarningKind:         warningKind,
		Outcome:             outcome,
		AccountID:           optionalStringPtr(observation.Boundary.ProviderScopeID),
		Region:              optionalStringPtr(observation.Boundary.LocationBucket),
		ServiceKind:         optionalStringPtr(observation.Boundary.ResourceTypeFamily),
		Message:             optionalStringPtr(sanitizeWarningMessage(observation.Message)),
		Retryable:           boolPtr(observation.Retryable),
		HiddenCount:         int64Ptr(int64(hiddenCount)),
		CollectorInstanceID: optionalStringPtr(observation.Boundary.CollectorInstanceID),
		Attributes: map[string]any{
			"tenant_id":   observation.Boundary.TenantID,
			"scope_kind":  observation.Boundary.ScopeKind,
			"source_lane": observation.Boundary.SourceLane,
		},
	})
	if err != nil {
		return sdk.Fact{}, fmt.Errorf("encode cloud.warning payload: %w", err)
	}

	return newFact(
		observation.Boundary,
		factschema.FactKindCloudWarning,
		CloudWarningSchemaVersion,
		stableKey,
		sourceRecordID(observation.SourceRecordID, warningKind),
		observation.SourceURI,
		payload,
	), nil
}
