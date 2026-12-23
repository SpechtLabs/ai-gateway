package lifecycle

import (
	"context"
	"errors"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"
)

// repeatEvery is how often a failure that repeats is logged again. A job
// that fails for a missing permission fails the same way every time, and a
// line a minute hides everything else in the log.
const repeatEvery = 30

// Loop runs a job at once and then at every interval, until ctx ends. A
// failure is logged and the job tried again next time. The same failure in
// a row is logged the first time and then every thirtieth, and the job's
// recovery once.
func Loop(ctx context.Context, name string, interval time.Duration, logger *otelzap.Logger, job func(ctx context.Context) humane.Error) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	last, repeats := "", 0

	for {
		jobErr := job(ctx)

		switch {
		case ctx.Err() != nil:
			return
		case jobErr == nil && last != "":
			logger.Ctx(ctx).Info("job works again", zap.String("job", name), zap.Int("failures", repeats))

			last, repeats = "", 0
		case jobErr != nil:
			said := failureText(jobErr)
			if said != last {
				last, repeats = said, 0
			}

			if repeats%repeatEvery == 0 {
				logger.Ctx(ctx).Warn("job failed", zap.String("job", name), zap.Int("times_in_a_row", repeats+1), zap.Error(jobErr), zap.NamedError("cause", errors.Unwrap(jobErr)))
			}

			repeats++
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// failureText tells one failure from another: its own words and those of
// its first cause.
func failureText(jobErr humane.Error) string {
	said := jobErr.Error()
	if cause := errors.Unwrap(jobErr); cause != nil {
		said += "\n" + cause.Error()
	}

	return said
}
