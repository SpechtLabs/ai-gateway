// Package metric counts what the gateway does. The numbers go to Prometheus
// at `/metrics`, and to an OTLP endpoint if one is set. No label holds a user,
// a session or a request ID.
//
//	metric.go    the setup
//	request.go   the metrics of the request path
//	watch.go     values that are read when somebody asks
package metric

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	prometheusexporter "go.opentelemetry.io/otel/exporters/prometheus"
	otelmetric "go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"

	"github.com/spechtlabs/ai-gateway/pkg/telemetry"
)

const scope = "github.com/spechtlabs/ai-gateway"

// Meters owns the metrics of a process.
type Meters struct {
	meter    otelmetric.Meter
	provider *sdkmetric.MeterProvider
	registry *prometheus.Registry
}

// New sets up metrics. described names the process in what leaves through
// OTLP. Nil uses the description of the environment.
func New(ctx context.Context, described *resource.Resource) (*Meters, humane.Error) {
	registry := prometheus.NewRegistry()

	exporter, exporterErr := prometheusexporter.New(prometheusexporter.WithRegisterer(registry), prometheusexporter.WithoutScopeInfo(),
		prometheusexporter.WithoutTargetInfo())
	if exporterErr != nil {
		return nil, humane.Wrap(exporterErr, "The metrics could not be set up.", "Report this as a bug.")
	}

	options := []sdkmetric.Option{sdkmetric.WithReader(exporter)}
	if described != nil {
		options = append(options, sdkmetric.WithResource(described))
	}

	if endpoint := cmp.Or(os.Getenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT"), os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")); endpoint != "" {
		destination, readErr := telemetry.ReadDestination(endpoint, os.Getenv)
		if readErr != nil {
			return nil, readErr
		}

		sender, senderErr := otlpExporter(ctx, destination)
		if senderErr != nil {
			return nil, humane.Wrap(senderErr, "The metrics can't be sent.", "Check OTEL_EXPORTER_OTLP_ENDPOINT.")
		}

		options = append(options, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(sender, pace()...)))
	}

	provider := sdkmetric.NewMeterProvider(options...)

	return &Meters{meter: provider.Meter(scope), provider: provider, registry: registry}, nil
}

// sendEvery is how often the metrics leave through OTLP. The 60 seconds of
// OpenTelemetry are too rare for dashboards, which expect a value every 15
// seconds and show nothing for a rate over a shorter time.
const sendEvery = 15 * time.Second

// pace returns how often to send. OTEL_METRIC_EXPORT_INTERVAL still wins.
func pace() []sdkmetric.PeriodicReaderOption {
	if os.Getenv("OTEL_METRIC_EXPORT_INTERVAL") != "" {
		return nil
	}

	return []sdkmetric.PeriodicReaderOption{sdkmetric.WithInterval(sendEvery)}
}

// otlpExporter returns what sends the metrics to a destination, which the
// traces and the logs read the same way.
func otlpExporter(ctx context.Context, destination telemetry.Destination) (sdkmetric.Exporter, error) {
	if destination.HTTP {
		options := []otlpmetrichttp.Option{otlpmetrichttp.WithEndpoint(destination.Host), otlpmetrichttp.WithURLPath(destination.Path + "/v1/metrics")}
		if destination.Plain {
			options = append(options, otlpmetrichttp.WithInsecure())
		}

		return otlpmetrichttp.New(ctx, options...) //nolint:wrapcheck // New wraps it with advice.
	}

	options := []otlpmetricgrpc.Option{otlpmetricgrpc.WithEndpoint(destination.Host)}
	if destination.Plain {
		options = append(options, otlpmetricgrpc.WithInsecure())
	}

	return otlpmetricgrpc.New(ctx, options...) //nolint:wrapcheck // New wraps it with advice.
}

// Handler serves `/metrics`.
func (meters *Meters) Handler() http.Handler {
	return promhttp.HandlerFor(meters.registry, promhttp.HandlerOpts{})
}

// Together serves `/metrics` for a process that runs several roles, each
// with meters of its own.
func Together(all ...*Meters) http.Handler {
	gatherers := make(prometheus.Gatherers, 0, len(all))
	for _, meters := range all {
		gatherers = append(gatherers, meters.registry)
	}

	return promhttp.HandlerFor(gatherers, promhttp.HandlerOpts{})
}

// Close sends what is still waiting.
func (meters *Meters) Close(ctx context.Context) humane.Error {
	if closeErr := meters.provider.Shutdown(ctx); closeErr != nil {
		return humane.Wrap(closeErr, "The last metrics could not be sent.", "Check OTEL_EXPORTER_OTLP_ENDPOINT.")
	}

	return nil
}

func wrap(problems ...error) humane.Error {
	if joined := errors.Join(problems...); joined != nil {
		return humane.Wrap(joined, "A metric could not be created.", "Report this as a bug.")
	}

	return nil
}
