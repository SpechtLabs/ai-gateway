package telemetry

import (
	"context"
	"strings"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.uber.org/zap"
)

// The paths of the signals below an HTTP endpoint.
const (
	pathTraces = "/v1/traces"
	pathLogs   = "/v1/logs"
)

// The batches of log records, as go-otel-utils sets them.
const (
	logQueue    = 10_000
	logInterval = 10 * time.Second
)

// maxKinds bounds how many kinds of failure are remembered.
const maxKinds = 32

// traceExporter returns what sends spans to a destination.
func traceExporter(ctx context.Context, destination Destination) (sdktrace.SpanExporter, error) {
	if destination.HTTP {
		options := []otlptracehttp.Option{otlptracehttp.WithEndpoint(destination.Host), otlptracehttp.WithURLPath(destination.Path + pathTraces)}
		if destination.Plain {
			options = append(options, otlptracehttp.WithInsecure())
		}

		return otlptrace.New(ctx, otlptracehttp.NewClient(options...)) //nolint:wrapcheck // New wraps it with advice.
	}

	options := []otlptracegrpc.Option{otlptracegrpc.WithEndpoint(destination.Host)}
	if destination.Plain {
		options = append(options, otlptracegrpc.WithInsecure())
	}

	return otlptrace.New(ctx, otlptracegrpc.NewClient(options...)) //nolint:wrapcheck // New wraps it with advice.
}

// logProcessor returns what sends log records to a destination, in batches.
func logProcessor(ctx context.Context, destination Destination) (sdklog.Processor, humane.Error) {
	batch := []sdklog.BatchProcessorOption{
		sdklog.WithMaxQueueSize(logQueue), sdklog.WithExportMaxBatchSize(logQueue), sdklog.WithExportInterval(logInterval), sdklog.WithExportTimeout(logInterval),
	}

	if destination.HTTP {
		options := []otlploghttp.Option{otlploghttp.WithEndpoint(destination.Host), otlploghttp.WithURLPath(destination.Path + pathLogs)}
		if destination.Plain {
			options = append(options, otlploghttp.WithInsecure())
		}

		exporter, exporterErr := otlploghttp.New(ctx, options...)
		if exporterErr != nil {
			return nil, humane.Wrap(exporterErr, "The logs can't be sent.", "Check "+envEndpoint+".")
		}

		return sdklog.NewBatchProcessor(exporter, batch...), nil
	}

	options := []otlploggrpc.Option{otlploggrpc.WithEndpoint(destination.Host)}
	if destination.Plain {
		options = append(options, otlploggrpc.WithInsecure())
	}

	exporter, exporterErr := otlploggrpc.New(ctx, options...)
	if exporterErr != nil {
		return nil, humane.Wrap(exporterErr, "The logs can't be sent.", "Check "+envEndpoint+".")
	}

	return sdklog.NewBatchProcessor(exporter, batch...), nil
}

// failures logs what OpenTelemetry can't send. A collector that is away
// fails every batch, so each kind of failure is logged once, and the line
// says so.
type failures struct {
	logger *otelzap.Logger

	mutex sync.Mutex
	seen  map[string]bool
}

func newFailures(logger *otelzap.Logger) *failures {
	return &failures{logger: logger, seen: map[string]bool{}}
}

// Handle implements otel.ErrorHandler.
func (failures *failures) Handle(problem error) {
	if problem == nil {
		return
	}

	kind := kindOf(problem.Error())

	failures.mutex.Lock()
	known := failures.seen[kind] || len(failures.seen) >= maxKinds
	failures.seen[kind] = true
	failures.mutex.Unlock()

	if known {
		return
	}

	failures.logger.Warn("telemetry could not be sent, and a failure of this kind is logged only this once",
		zap.String("kind", kind), zap.Error(problem),
		zap.String("advice", "Check OTEL_EXPORTER_OTLP_ENDPOINT: `http://` in front for a collector without TLS, `https://` for one with TLS, or `host:port` with OTEL_EXPORTER_OTLP_INSECURE=true."))
}

// kindOf returns what a failure is about: the words in front of the first
// colon, which name the signal and the step, such as `traces export`.
func kindOf(message string) string {
	kind, _, _ := strings.Cut(message, ":")

	return strings.TrimSpace(kind)
}
