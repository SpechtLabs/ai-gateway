package lifecycle

import (
	"context"
	"errors"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"
)

// Loop runs a job at once and then at every interval, until ctx ends. A
// failure is logged and the job tried again next time.
func Loop(ctx context.Context, name string, interval time.Duration, logger *otelzap.Logger, job func(ctx context.Context) humane.Error) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		if jobErr := job(ctx); jobErr != nil && ctx.Err() == nil {
			logger.Ctx(ctx).Warn("job failed", zap.String("job", name), zap.Error(jobErr), zap.NamedError("cause", errors.Unwrap(jobErr)))
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
