package metric

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.opentelemetry.io/otel/attribute"
	otelmetric "go.opentelemetry.io/otel/metric"
)

// Value is one number with its labels.
type Value struct {
	// Number is the current value.
	Number float64

	// Labels are the label names and values.
	Labels map[string]string
}

// Watch adds a metric whose values are read when somebody asks for them.
func (meters *Meters) Watch(name, description string, read func() []Value) humane.Error {
	_, createErr := meters.meter.Float64ObservableGauge(name, otelmetric.WithDescription(description),
		otelmetric.WithFloat64Callback(func(_ context.Context, observer otelmetric.Float64Observer) error {
			for _, value := range read() {
				labels := make([]attribute.KeyValue, 0, len(value.Labels))
				for label, text := range value.Labels {
					labels = append(labels, attribute.String(label, text))
				}

				observer.Observe(value.Number, otelmetric.WithAttributes(labels...))
			}

			return nil
		}))

	return wrap(createErr)
}
