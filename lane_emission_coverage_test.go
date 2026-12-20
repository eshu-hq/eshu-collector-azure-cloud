// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"strings"
	"testing"
)

func dnsTestRow(recordType string, name string, properties map[string]any) ResourceRow {
	return ResourceRow{
		ID:         "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-dns/providers/Microsoft.Network/dnsZones/example.invalid/" + recordType + "/" + name,
		Name:       name,
		Type:       "microsoft.network/dnszones/" + strings.ToLower(recordType),
		Properties: properties,
	}
}

func TestDNSRecordTypeFromRowRejectsNonDNS(t *testing.T) {
	t.Parallel()

	for _, row := range []ResourceRow{
		{Type: "microsoft.compute/virtualmachines"},
		{Type: "microsoft.network/dnszones"},
		{Type: "other/dnszones/a"},
		{Type: "microsoft.network/otherzones/a"},
		{Type: "microsoft.network/dnszones/soa"},
		{Type: "microsoft.network/dnszones/a/extra"},
		{Type: ""},
	} {
		if _, ok := dnsRecordTypeFromRow(row); ok {
			t.Errorf("dnsRecordTypeFromRow(%q) = ok, want rejection", row.Type)
		}
	}
	if recordType, ok := dnsRecordTypeFromRow(ResourceRow{Type: "Microsoft.Network/PrivateDnsZones/MX"}); !ok || recordType != "MX" {
		t.Errorf("dnsRecordTypeFromRow(private MX) = (%q, %v), want (MX, true)", recordType, ok)
	}
}

func TestDNSRecordTargetsEveryFamily(t *testing.T) {
	t.Parallel()

	cases := []struct {
		recordType string
		properties map[string]any
		want       []string
	}{
		{"A", map[string]any{"ARecords": []any{map[string]any{"ipv4Address": "10.0.0.1"}, map[string]any{"ipv4Address": ""}, map[string]any{"other": 1}}}, []string{"10.0.0.1"}},
		{"AAAA", map[string]any{"AaaaRecords": []any{map[string]any{"ipv6Address": "::1"}}}, []string{"::1"}},
		{"CNAME", map[string]any{"CnameRecord": map[string]any{"cname": "app.example.invalid"}}, []string{"app.example.invalid"}},
		{"CNAME", map[string]any{"CnameRecord": "not-a-map"}, nil},
		{"MX", map[string]any{"MxRecords": []any{map[string]any{"exchange": "mail.example.invalid"}}}, []string{"mail.example.invalid"}},
		{"NS", map[string]any{"NsRecords": []any{map[string]any{"nsdname": "ns1.example.invalid"}}}, []string{"ns1.example.invalid"}},
		{"PTR", map[string]any{"PtrRecords": []any{map[string]any{"ptrdname": "host.example.invalid"}}}, []string{"host.example.invalid"}},
		{"TXT", map[string]any{"TxtRecords": []any{map[string]any{"value": []any{"v=spf1 ", " include:x", "", 42}}}}, []string{"v=spf1include:x"}},
		{"TXT", map[string]any{"TxtRecords": []any{map[string]any{"value": "not-a-slice"}, map[string]any{"other": 1}}}, nil},
		{"TXT", map[string]any{"TxtRecords": []any{map[string]any{"value": []any{"", "  "}}}}, nil},
		{"SRV", map[string]any{"SrvRecords": []any{map[string]any{"target": "sip.example.invalid"}}}, []string{"sip.example.invalid"}},
		{"CAA", map[string]any{"CaaRecords": []any{map[string]any{"value": "letsencrypt.org"}}}, []string{"letsencrypt.org"}},
		{"CAA", map[string]any{}, nil},
		{"BOGUS", map[string]any{}, nil},
	}
	for _, tc := range cases {
		if got := dnsRecordTargets(tc.properties, tc.recordType); !equalStrings(got, tc.want) {
			t.Errorf("dnsRecordTargets(%s) = %v, want %v", tc.recordType, got, tc.want)
		}
	}
}

func TestRecordArrayTargetsRejectsNonSlices(t *testing.T) {
	t.Parallel()

	if got := recordArrayTargets("not-a-slice", "ipv4Address"); got != nil {
		t.Errorf("recordArrayTargets(string) = %v, want nil", got)
	}
	if got := recordArrayTargets(nil, "ipv4Address"); got != nil {
		t.Errorf("recordArrayTargets(nil) = %v, want nil", got)
	}
	if got := recordArrayTargets([]any{"not-a-map", 42}, "ipv4Address"); len(got) != 0 {
		t.Errorf("recordArrayTargets(non-maps) = %v, want empty", got)
	}
}

func TestTxtRecordTargetsRejectsNonSlices(t *testing.T) {
	t.Parallel()

	if got := txtRecordTargets("not-a-slice"); got != nil {
		t.Errorf("txtRecordTargets(string) = %v, want nil", got)
	}
	if got := txtRecordTargets(nil); got != nil {
		t.Errorf("txtRecordTargets(nil) = %v, want nil", got)
	}
}

func TestDNSRecordNameFallsBackToARMID(t *testing.T) {
	t.Parallel()

	row := ResourceRow{
		ID:   "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-dns/providers/Microsoft.Network/dnsZones/example.invalid/A/www",
		Name: "",
	}
	if got := dnsRecordName(row); got != "www" {
		t.Errorf("dnsRecordName(blank name) = %q, want the ARM leaf", got)
	}
	slashed := ResourceRow{ID: row.ID, Name: "zone/sub/www"}
	if got := dnsRecordName(slashed); got != "www" {
		t.Errorf("dnsRecordName(slashed) = %q, want the last segment", got)
	}
	broken := ResourceRow{ID: "not-an-arm-id", Name: ""}
	if got := dnsRecordName(broken); got != "" {
		t.Errorf("dnsRecordName(unparseable id) = %q, want empty", got)
	}
}

func TestDNSRecordObservationFromRowGuards(t *testing.T) {
	t.Parallel()

	boundary := testBoundary()
	if _, ok := dnsRecordObservationFromRow(boundary, ResourceRow{Type: "microsoft.compute/virtualmachines"}); ok {
		t.Error("unsupported row observed, want rejection")
	}
	// A supported family with no usable targets stays quiet.
	empty := dnsTestRow("A", "www", map[string]any{"ARecords": []any{}})
	if _, ok := dnsRecordObservationFromRow(boundary, empty); ok {
		t.Error("targetless A row observed, want rejection")
	}
	// A record whose zone cannot be derived (too-short ARM id) stays quiet.
	short := ResourceRow{ID: "short", Name: "www", Type: "microsoft.network/dnszones/a", Properties: map[string]any{
		"ARecords": []any{map[string]any{"ipv4Address": "10.0.0.1"}},
	}}
	if _, ok := dnsRecordObservationFromRow(boundary, short); ok {
		t.Error("zoneless row observed, want rejection")
	}
	// A valid row observes with TTL and provider time carried through.
	valid := dnsTestRow("A", "www", map[string]any{
		"ARecords": []any{map[string]any{"ipv4Address": "10.0.0.1"}},
		"ttl":      int64(300),
	})
	valid.Timestamp = "2026-06-09T11:30:00Z"
	observation, ok := dnsRecordObservationFromRow(boundary, valid)
	if !ok {
		t.Fatal("valid A row rejected, want an observation")
	}
	if observation.RecordType != "A" || observation.RecordName != "www" {
		t.Errorf("observation = %+v, want the A record identity", observation)
	}
	if observation.TTLSeconds != 300 {
		t.Errorf("TTLSeconds = %d, want 300", observation.TTLSeconds)
	}
	if observation.ProviderTime == nil {
		t.Error("ProviderTime = nil, want the row timestamp")
	}
	if !strings.HasSuffix(observation.ZoneARMResourceID, "dnsZones/example.invalid") {
		t.Errorf("ZoneARMResourceID = %q, want the parent zone", observation.ZoneARMResourceID)
	}
}

func TestInt64ValueVariants(t *testing.T) {
	t.Parallel()

	if got := int64Value(int64(7)); got != 7 {
		t.Errorf("int64Value(int64) = %d, want 7", got)
	}
	if got := int64Value(9); got != 9 {
		t.Errorf("int64Value(int) = %d, want 9", got)
	}
	if got := int64Value(float64(2.9)); got != 2 {
		t.Errorf("int64Value(float64) = %d, want 2", got)
	}
	if got := int64Value("300"); got != 0 {
		t.Errorf("int64Value(string) = %d, want 0", got)
	}
	if got := int64Value(nil); got != 0 {
		t.Errorf("int64Value(nil) = %d, want 0", got)
	}
}

func TestCaseHelpersOnNilMaps(t *testing.T) {
	t.Parallel()

	if got := caseValue(nil, "ttl"); got != nil {
		t.Errorf("caseValue(nil) = %v, want nil", got)
	}
	if got := stringValue(nil, "cname"); got != "" {
		t.Errorf("stringValue(nil) = %q, want empty", got)
	}
	if got := caseMapValue(nil, "template"); len(got) != 0 {
		t.Errorf("caseMapValue(nil) = %v, want empty", got)
	}
	if got := anyMap("nope"); len(got) != 0 {
		t.Errorf("anyMap(string) = %v, want empty", got)
	}
	if got := compactStrings("  ", "", "a"); len(got) != 1 {
		t.Errorf("compactStrings = %v, want [a]", got)
	}
}

func TestParentARMIDGuards(t *testing.T) {
	t.Parallel()

	if _, ok := parentARMID("not-an-arm-id", 1); ok {
		t.Error("parentARMID(garbage) = ok, want rejection")
	}
	if _, ok := parentARMID("", 1); ok {
		t.Error("parentARMID(empty) = ok, want rejection")
	}
	zone, ok := parentARMID("/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-dns/providers/Microsoft.Network/dnsZones/example.invalid/A/www", 1)
	if !ok || !strings.HasSuffix(zone, "dnsZones/example.invalid") {
		t.Errorf("parentARMID = (%q, %v), want the zone", zone, ok)
	}
}

func TestImageDigestShapes(t *testing.T) {
	t.Parallel()

	if got := imageDigest("registry.example.invalid/team/api@sha256:abc"); got != "sha256:abc" {
		t.Errorf("imageDigest(digest) = %q", got)
	}
	if got := imageDigest("registry.example.invalid/team/api:1.0"); got != "" {
		t.Errorf("imageDigest(tag) = %q, want empty", got)
	}
	if got := imageDigest("registry.example.invalid/team/api@ "); got != "" {
		t.Errorf("imageDigest(blank digest) = %q, want empty", got)
	}
}

func TestImageReferenceObservationsGuards(t *testing.T) {
	t.Parallel()

	boundary := testBoundary()
	if got := imageReferenceObservationsFromRow(boundary, ResourceRow{Type: "microsoft.compute/virtualmachines"}); len(got) != 0 {
		t.Errorf("non-containerapp rows observed %d images, want none", len(got))
	}
	if got := imageReferenceObservationsFromRow(boundary, ResourceRow{Type: "microsoft.app/containerapps"}); len(got) != 0 {
		t.Errorf("container-less row observed %d images, want none", len(got))
	}
}

func TestResourceExtensionFromRowSkipsDNSRows(t *testing.T) {
	t.Parallel()

	dns := dnsTestRow("A", "www", map[string]any{"ARecords": []any{map[string]any{"ipv4Address": "10.0.0.1"}}})
	if got := resourceExtensionFromRow(dns); got != nil {
		t.Errorf("DNS row extension = %v, want nil (dedicated fact only)", got)
	}
	plain := ResourceRow{Type: "microsoft.compute/virtualmachines", Properties: map[string]any{"a": "b"}}
	if got := resourceExtensionFromRow(plain); len(got) != 1 {
		t.Errorf("plain row extension = %v, want the properties", got)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
