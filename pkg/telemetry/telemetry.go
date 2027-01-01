// Package telemetry sets up logs and traces. Neither ever holds prompts,
// responses or tool arguments: nothing in the gateway passes them on.
package telemetry

import (
	"context"
	"errors"
	"os"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
)

// scope names the gateway in spans.
const scope = "github.com/spechtlabs/ai-gateway"

// envEndpoint names where traces and logs go.
const envEndpoint = "OTEL_EXPORTER_OTLP_ENDPOINT"

// Telemetry holds the logger and the tracer of a process.
type Telemetry struct {
	// Logger writes JSON to stderr, and to OTLP if that is turned on.
	Logger *otelzap.Logger

	// Tracer records spans.
	Tracer trace.Tracer

	// Resource describes the process, for the metrics.
	Resource *resource.Resource

	provider *sdktrace.TracerProvider
	logs     *sdklog.LoggerProvider
}

// New sets up telemetry. Traces go to OTEL_EXPORTER_OTLP_ENDPOINT, and
// nowhere when it is not set. Logs go there too with
// OTEL_LOGS_EXPORTER=otlp. That is a choice of its own, because the logs
// name the person behind a request and traces and metrics don't.
// ReadDestination says how the endpoint is read.
func New(role, version string) (*Telemetry, humane.Error) {
	settings := zap.NewProductionConfig()
	settings.Sampling = nil
	settings.DisableStacktrace = true

	logger, buildErr := settings.Build(zap.Fields(zap.String("role", role), zap.String("version", version)))
	if buildErr != nil {
		return nil, humane.Wrap(buildErr, "The logger could not be set up.", "Report this as a bug.")
	}

	described := describe(role, version)
	tracing := []sdktrace.TracerProviderOption{sdktrace.WithResource(described)}
	bridge := []otelzap.Option{otelzap.WithMinLevel(zap.InfoLevel)}

	var logs *sdklog.LoggerProvider

	if endpoint := os.Getenv(envEndpoint); endpoint != "" {
		destination, readErr := ReadDestination(endpoint, os.Getenv)
		if readErr != nil {
			return nil, readErr
		}

		// Nothing is connected here: an exporter dials with its first batch.
		spans, spansErr := traceExporter(context.Background(), destination)
		if spansErr != nil {
			return nil, humane.Wrap(spansErr, "The traces can't be sent.", "Check "+envEndpoint+".")
		}

		tracing = append(tracing, sdktrace.WithBatcher(spans))

		if os.Getenv("OTEL_LOGS_EXPORTER") == "otlp" {
			records, recordsErr := logProcessor(context.Background(), destination)
			if recordsErr != nil {
				return nil, recordsErr
			}

			logs = sdklog.NewLoggerProvider(sdklog.WithResource(described), sdklog.WithProcessor(records))
			bridge = append(bridge, otelzap.WithLoggerProvider(logs))
		}
	}

	provider := sdktrace.NewTracerProvider(tracing...)
	telemetry := &Telemetry{Tracer: provider.Tracer(scope, trace.WithInstrumentationVersion(version)), Resource: described, provider: provider, logs: logs}
	telemetry.Logger = otelzap.New(logger, bridge...)

	// Whatever can't be sent is said once, in the log of the process. The
	// default would write a line without a level for every failed batch.
	otel.SetErrorHandler(newFailures(otelzap.New(logger)))

	return telemetry, nil
}

// describe names the process in every signal: the service, its version, the
// role, and the replica. Without the replica, the counters of several
// replicas would overwrite each other in a metrics store.
func describe(role, version string) *resource.Resource {
	replica, _ := os.Hostname()

	described, mergeErr := resource.Merge(resource.Default(), resource.NewSchemaless(
		attribute.String("service.version", version),
		attribute.String("service.instance.id", replica),
		attribute.String("aigw.role", role),
	))
	if mergeErr != nil {
		// Merging only fails for two different schemas, and one side has none.
		return resource.Default()
	}

	return described
}

// Close sends what is still waiting.
func (telemetry *Telemetry) Close(ctx context.Context) humane.Error {
	problems := []error{telemetry.provider.Shutdown(ctx)}
	if telemetry.logs != nil {
		problems = append(problems, telemetry.logs.Shutdown(ctx))
	}

	if shutdownErr := errors.Join(problems...); shutdownErr != nil {
		return humane.Wrap(shutdownErr, "The last traces or logs could not be sent.", "Check OTEL_EXPORTER_OTLP_ENDPOINT.")
	}

	return nil
}
