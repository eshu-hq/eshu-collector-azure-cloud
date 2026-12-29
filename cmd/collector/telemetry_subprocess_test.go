// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package main

import (
	"bytes"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func unusedLocalAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("ln.Close() error = %v", err)
	}
	return addr
}

func cleanOTelEnv(extra ...string) []string {
	base := os.Environ()
	out := make([]string, 0, len(base)+len(extra))
	for _, kv := range base {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(key, "OTEL_") || key == "TRACEPARENT" || key == "TRACESTATE" {
			continue
		}
		out = append(out, kv)
	}
	return append(out, extra...)
}

func TestSubprocessOTLPFailuresEmitOnlyCanonicalStderrWithoutSecrets(t *testing.T) {
	binPath := filepath.Join(t.TempDir(), "eshu-collector-azure-cloud")
	build := exec.Command("go", "build", "-o", binPath, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build collector binary failed: %v\n%s", err, out)
	}

	cases := []struct {
		name string
		env  func(addr string) []string
	}{
		{
			name: "refused_http_otlp_endpoint_secret_path",
			env: func(addr string) []string {
				return cleanOTelEnv(
					"OTEL_EXPORTER_OTLP_ENDPOINT=http://"+addr+"/secretprefix999/v1/traces",
					"OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf",
				)
			},
		},
		{
			name: "refused_grpc_otlp_endpoint",
			env: func(addr string) []string {
				return cleanOTelEnv(
					"OTEL_EXPORTER_OTLP_ENDPOINT="+addr,
					"OTEL_EXPORTER_OTLP_PROTOCOL=grpc",
					"OTEL_EXPORTER_OTLP_INSECURE=true",
				)
			},
		},
		{
			name: "nonexistent_otlp_certificate_http",
			env: func(addr string) []string {
				return cleanOTelEnv(
					"OTEL_EXPORTER_OTLP_ENDPOINT=https://"+addr+"/secretprefix999/v1/traces",
					"OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf",
					"OTEL_EXPORTER_OTLP_CERTIFICATE=/nonexistent/certsecret999.pem",
				)
			},
		},
		{
			name: "nonexistent_otlp_certificate_grpc",
			env: func(addr string) []string {
				return cleanOTelEnv(
					"OTEL_EXPORTER_OTLP_ENDPOINT=https://"+addr,
					"OTEL_EXPORTER_OTLP_PROTOCOL=grpc",
					"OTEL_EXPORTER_OTLP_CERTIFICATE=/nonexistent/certsecret999.pem",
				)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			addr := unusedLocalAddr(t)
			cmd := exec.Command(
				binPath,
				"--pages", "../../testdata/resources_page2.json",
				"--collector-instance-id", "azure-instance-1",
			)
			cmd.Env = tc.env(addr)
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("collector subprocess error = %v\nstderr=%s", err, stderr.String())
			}

			result := parsePureStdoutResult(t, stdout.Bytes())
			if result.Telemetry == nil {
				t.Fatal("subprocess Result.Telemetry = nil, want populated deltas")
			}

			rawStderr := stderr.String()
			parseCanonicalStderrLogs(t, rawStderr)
			for _, forbidden := range []string{"secretprefix999", "certsecret999", "internal_logging.go"} {
				if strings.Contains(rawStderr, forbidden) {
					t.Errorf("subprocess stderr leaked %q:\n%s", forbidden, rawStderr)
				}
			}
		})
	}
}
