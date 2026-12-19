package execute

import (
	"context"
	"time"

	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// settleAttempts and settleDelay cover a short hiccup. Around them,
	// pkg/state/grace keeps settlements for minutes.
	settleAttempts = 5
	settleDelay    = 500 * time.Millisecond

	// settleTimeout bounds all attempts together.
	settleTimeout = 15 * time.Second
)

// settle charges the request, also when the client is gone.
func (executor *Executor) settle(ctx context.Context, run *run) {
	settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer cancel()

	settlement := state.Settlement{
		Replica: executor.replica, Budgets: run.start.Budgets, QuotaTokens: run.quotaTokens, Healthy: run.healthy, Session: run.start.Session, Event: run.event,
	}

	for attempt := 1; ; attempt++ {
		settleErr := executor.store.Settle(settleCtx, settlement)
		if settleErr == nil {
			return
		}

		if attempt == settleAttempts || settleCtx.Err() != nil {
			// The log keeps the cost, for `aigw usage import`.
			executor.logger.Ctx(settleCtx).Error("request could not be settled", zap.Error(settleErr),
				zap.NamedError("cause", rootCause(settleErr)), zap.Any("settlement", settlement))

			return
		}

		select {
		case <-settleCtx.Done():
		case <-time.After(settleDelay):
		}
	}
}
