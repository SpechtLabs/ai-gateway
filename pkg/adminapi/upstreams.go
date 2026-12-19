package adminapi

import (
	"context"
	"slices"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

func (handler *Handler) models(_ context.Context, request call) (reply, humane.Error) { //nolint:golint-sl,nolintlint // The catalog is in memory.
	return v1alpha1.ModelList{Items: append([]v1alpha1.Model{}, handler.catalog.Models(request.principal)...)}, nil
}

func (handler *Handler) upstreams(ctx context.Context, _ call) (reply, humane.Error) {
	now := handler.clock()
	configured := slices.SortedFunc(slices.Values(handler.catalog.Upstreams()), func(left, right Upstream) int { return strings.Compare(left.Name, right.Name) })

	snapshot, snapshotErr := handler.state.Snapshot(ctx)
	if snapshotErr != nil {
		return nil, snapshotErr
	}

	var candidates []state.Candidate

	for _, upstream := range configured {
		for _, model := range upstream.Models {
			candidates = append(candidates, model.Candidate)
		}
	}

	health, healthErr := handler.state.Health(ctx, candidates, now)
	if healthErr != nil {
		return nil, healthErr
	}

	list := v1alpha1.UpstreamList{Items: make([]v1alpha1.Upstream, 0, len(configured))}

	for _, upstream := range configured {
		item := v1alpha1.Upstream{Name: upstream.Name, Type: upstream.Type, Residency: upstream.Residency}
		prove(&item, snapshot.Proofs, now)

		for index, model := range upstream.Models {
			if index < len(health) {
				describe(&item, model, health[index])
			}
		}

		health = health[min(len(upstream.Models), len(health)):]
		list.Items = append(list.Items, item)
	}

	return list, nil
}

// prove fills in what the provider said last. An old answer doesn't count,
// just as it doesn't for requests.
func prove(item *v1alpha1.Upstream, proofs []retention.Proof, now time.Time) {
	item.Retention = string(retention.LevelStandard)

	position := slices.IndexFunc(proofs, func(proof retention.Proof) bool { return proof.Upstream == item.Name })
	if position < 0 {
		return
	}

	proof := proofs[position]
	checked := proof.CheckedAt.UTC()
	item.ProvenAt, item.ProvenBy = &checked, proof.Source

	if now.Sub(checked) <= retention.MaxProofAge {
		item.Retention = string(proof.Level)
	}
}

func describe(item *v1alpha1.Upstream, model UpstreamModel, health state.CandidateHealth) {
	if health.SkippedUntil > 0 {
		item.Skipped = append(item.Skipped, v1alpha1.SkippedModel{Model: model.Model, Until: time.Unix(health.SkippedUntil, 0).UTC()})
	}

	if model.Candidate.Pool != nil {
		item.Pools = append(item.Pools, v1alpha1.Pool{Model: model.Model, Used: health.Used, Limit: health.Limit, ConfiguredLimit: model.Candidate.Pool.Limit})
	}
}
