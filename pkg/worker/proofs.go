package worker

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
)

// Prove asks an upstream what it keeps and shares the answer.
func (worker *Worker) Prove(ctx context.Context, upstream string, prover retention.Prover) humane.Error {
	asked := worker.clock()

	level, source, proveErr := prover.Prove(ctx)
	if proveErr != nil {
		// The last proof stays until it is too old.
		return humane.Wrap(proveErr, "The upstream could not be asked what it keeps.", "See the cause.")
	}

	return worker.jobs.PublishProof(ctx, retention.Proof{Upstream: upstream, Level: level, Source: source, CheckedAt: asked})
}
