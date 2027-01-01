package telemetry_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/telemetry"
)

func TestReadDestination(t *testing.T) {
	t.Parallel()

	grpc := func(host string, plain bool) telemetry.Destination {
		return telemetry.Destination{Host: host, Plain: plain}
	}
	http := func(host, path string, plain bool) telemetry.Destination {
		return telemetry.Destination{Host: host, Path: path, Plain: plain, HTTP: true}
	}

	cases := []struct {
		name     string
		endpoint string
		insecure string
		protocol string
		want     telemetry.Destination
		fails    bool
	}{
		{name: "host and port mean TLS", endpoint: "collector.example.com:4317", want: grpc("collector.example.com:4317", false)},
		{name: "host and port with the flag mean plain text", endpoint: "traces:4317", insecure: "true", want: grpc("traces:4317", true)},
		{name: "another value of the flag doesn't count", endpoint: "traces:4317", insecure: "1", want: grpc("traces:4317", false)},
		{name: "http in front means plain text", endpoint: "http://collector.monitoring.svc:4317", want: grpc("collector.monitoring.svc:4317", true)},
		{name: "https in front means TLS", endpoint: "https://collector.example.com:4317", want: grpc("collector.example.com:4317", false)},
		{name: "https wins over the flag", endpoint: "https://collector.example.com:4317", insecure: "true", want: grpc("collector.example.com:4317", false)},
		{name: "a slash at the end", endpoint: "http://collector:4317/", want: grpc("collector:4317", true)},
		{name: "spaces around it", endpoint: " traces:4317 ", insecure: "true", want: grpc("traces:4317", true)},
		{name: "port 4318 means HTTP", endpoint: "collector:4318", insecure: "true", want: http("collector:4318", "", true)},
		{name: "port 4318 with a scheme", endpoint: "http://collector:4318", want: http("collector:4318", "", true)},
		{name: "HTTP with a path in front", endpoint: "https://otlp.example.com:4318/otlp/", want: http("otlp.example.com:4318", "/otlp", false)},
		{name: "the protocol makes any port HTTP", endpoint: "https://otlp.example.com/otlp", protocol: "http/protobuf", want: http("otlp.example.com:443", "/otlp", false)},
		{name: "a scheme without a port gets its own", endpoint: "http://collector", want: grpc("collector:80", true)},
		{name: "the protocol makes port 4318 gRPC", endpoint: "collector:4318", protocol: "grpc", want: grpc("collector:4318", false)},
		{name: "another port is gRPC", endpoint: "collector:443", want: grpc("collector:443", false)},
		{name: "IPv6", endpoint: "http://[::1]:4318", want: http("[::1]:4318", "", true)},
		{name: "another scheme", endpoint: "unix:///run/collector.sock", fails: true},
		{name: "no host", endpoint: "http://", fails: true},
		{name: "a path without a scheme", endpoint: "collector:4317/otlp", fails: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, readErr := telemetry.ReadDestination(tc.endpoint, func(name string) string {
				return map[string]string{"OTEL_EXPORTER_OTLP_INSECURE": tc.insecure, "OTEL_EXPORTER_OTLP_PROTOCOL": tc.protocol}[name]
			})
			if (readErr != nil) != tc.fails {
				t.Fatalf("error = %v, want one: %t", readErr, tc.fails)
			}

			if got != tc.want {
				t.Errorf("destination = %+v, want %+v", got, tc.want)
			}
		})
	}
}
