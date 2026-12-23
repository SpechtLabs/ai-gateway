package worker

import (
	"context"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// restoreLease is longer than reading the open windows takes.
const restoreLease = time.Minute

// Reap makes the shared state complete if Redis lost it, and charges the
// requests of replicas that died.
func (worker *Worker) Reap(ctx context.Context) humane.Error {
	ready, readyErr := worker.jobs.Ready(ctx)
	if readyErr != nil {
		return readyErr
	}

	if !ready {
		// Until then every budget check fails, so nobody gets a fresh budget.
		return worker.alone(ctx, "restore", restoreLease, worker.restore)
	}

	orphans, orphansErr := worker.jobs.Orphans(ctx)
	if orphansErr != nil {
		return orphansErr
	}

	for _, orphan := range orphans {
		if settleErr := worker.jobs.Settle(ctx, orphan); settleErr != nil {
			return settleErr
		}

		worker.logger.Ctx(ctx).Warn("settled the request of a dead replica", zap.String("replica", orphan.Replica), zap.Any("event", orphan.Event))
	}

	return nil
}

func (worker *Worker) restore(ctx context.Context) humane.Error {
	restored := state.Restored{}

	if worker.database != nil {
		// What was charged and not stored yet is in Redis only. If Redis
		// lost no more than the mark that it is complete, these events are
		// still there, and the spend has to count them.
		waiting, waitingErr := worker.jobs.Remaining(ctx)
		if waitingErr != nil {
			return waitingErr
		}

		found, restoreErr := worker.database.Restore(ctx, worker.clock(), waiting)
		if restoreErr != nil {
			return humane.Wrap(restoreErr, "Redis is empty and can't be filled.", "Check the connection to Postgres.")
		}

		restored = found
	}

	// The sign-ins at MCP servers come back before the mark that Redis is
	// complete, so that nobody is told to connect again in between.
	if vaultErr := worker.restoreVault(ctx); vaultErr != nil {
		return vaultErr
	}

	if restoreErr := worker.jobs.Restore(ctx, restored); restoreErr != nil {
		return restoreErr
	}

	worker.logger.Ctx(ctx).Warn("filled an empty redis", zap.Int("windows", len(restored.Spends)), zap.Int("blocked", len(restored.Blocked)),
		zap.Bool("database", worker.database != nil))

	// The documents and proofs are gone too.
	if publishErr := worker.PublishDocuments(ctx); publishErr != nil {
		return publishErr
	}

	for upstream, prover := range worker.provers {
		if proveErr := worker.Prove(ctx, upstream, prover); proveErr != nil {
			worker.logger.Ctx(ctx).Warn("an upstream could not be asked what it keeps", zap.String("upstream", upstream), zap.Error(proveErr))
		}
	}

	return nil
}
