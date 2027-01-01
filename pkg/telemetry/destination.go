package telemetry

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// The variables that say how an endpoint is spoken to.
const (
	envInsecure = "OTEL_EXPORTER_OTLP_INSECURE"
	envProtocol = "OTEL_EXPORTER_OTLP_PROTOCOL"
)

// The values of OTEL_EXPORTER_OTLP_PROTOCOL, and the port that means HTTP
// where the variable is not set.
const (
	protocolGRPC = "grpc"
	protocolHTTP = "http/protobuf"
	portHTTP     = "4318"
)

// Destination is where a signal goes over OTLP.
type Destination struct {
	// Host is the host and the port.
	Host string

	// Path comes before the path of the signal, such as `/otlp`. Only HTTP
	// has one.
	Path string

	// Plain is set for a collector without TLS.
	Plain bool

	// HTTP is set for OTLP over HTTP. Otherwise it is gRPC.
	HTTP bool
}

// ReadDestination reads an endpoint the way OTEL_EXPORTER_OTLP_ENDPOINT may
// hold it, for all three signals alike. `http://` in front means plain
// text and `https://` means TLS. Without either it is `host:port` with TLS,
// unless OTEL_EXPORTER_OTLP_INSECURE is `true`. The signal goes over gRPC,
// and over HTTP if OTEL_EXPORTER_OTLP_PROTOCOL is `http/protobuf`, or if
// that is not set and the port is 4318. getenv reads the two variables.
func ReadDestination(endpoint string, getenv func(string) string) (Destination, humane.Error) {
	found := Destination{Host: strings.TrimSpace(endpoint), Plain: getenv(envInsecure) == "true"}

	if strings.Contains(found.Host, "://") {
		address, parseErr := url.Parse(found.Host)
		if parseErr != nil || (address.Scheme != "http" && address.Scheme != "https") {
			return Destination{}, humane.New(fmt.Sprintf("The OTLP endpoint %q is no address the gateway can send to.", endpoint),
				"Write it as `host:port`, or with `http://` or `https://` in front.")
		}

		found.Host, found.Path, found.Plain = address.Host, strings.TrimSuffix(address.Path, "/"), address.Scheme == "http"

		// gRPC dials a host and a port, so an address without one gets the
		// port of its scheme.
		if address.Port() == "" && address.Host != "" {
			found.Host = net.JoinHostPort(address.Hostname(), map[bool]string{true: "80", false: "443"}[found.Plain])
		}
	}

	if found.Host == "" || strings.ContainsAny(found.Host, "/ ") {
		return Destination{}, humane.New(fmt.Sprintf("The OTLP endpoint %q has no host.", endpoint),
			"Write it as `host:port`, or with `http://` or `https://` in front.")
	}

	_, port, _ := net.SplitHostPort(found.Host)

	switch getenv(envProtocol) {
	case protocolHTTP:
		found.HTTP = true
	case protocolGRPC:
	default:
		found.HTTP = port == portHTTP
	}

	return found, nil
}
