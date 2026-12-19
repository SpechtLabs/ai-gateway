// Package telemetry sets up logs and traces. Neither ever holds prompts,
// responses or tool arguments: nothing in the gateway passes them on.
package telemetry

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelprovider"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
)

// scope names the gateway in spans.
const scope = "github.com/spechtlabs/ai-gateway"

// Telemetry holds the logger and the tracer of a process.
type Telemetry struct {
	// Logger writes JSON to stderr.
	Logger *otelzap.Logger

	// Tracer records spans.
	Tracer trace.Tracer

	provider *sdktrace.TracerProvider
}

// New sets up telemetry. Traces go to OTEL_EXPORTER_OTLP_ENDPOINT, and
// nowhere when it is not set.
func New(role, version string) (*Telemetry, humane.Error) {
	settings := zap.NewProductionConfig()
	settings.Sampling = nil
	settings.DisableStacktrace = true

	logger, buildErr := settings.Build(zap.Fields(zap.String("role", role), zap.String("version", version)))
	if buildErr != nil {
		return nil, humane.Wrap(buildErr, "The logger could not be set up.", "Report this as a bug.")
	}

	provider := otelprovider.NewTracer(otelprovider.WithTraceAutomaticEnv(), otelprovider.WithoutRegisterTraceProvider())

	return &Telemetry{
		Logger:   otelzap.New(logger, otelzap.WithMinLevel(zap.InfoLevel)),
		Tracer:   provider.Tracer(scope, trace.WithInstrumentationVersion(version)),
		provider: provider,
	}, nil
}

// Close sends what is still waiting.
func (telemetry *Telemetry) Close(ctx context.Context) humane.Error {
	if shutdownErr := telemetry.provider.Shutdown(ctx); shutdownErr != nil {
		return humane.Wrap(shutdownErr, "The last traces could not be sent.", "Check OTEL_EXPORTER_OTLP_ENDPOINT.")
	}

	return nil
}
