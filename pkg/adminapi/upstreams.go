package adminapi

import (
	"context"
	"slices"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	routing "github.com/spechtlabs/ai-gateway/pkg/routing/route"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// models serves the model hub. `all=true` adds the models the caller could
// ask for. Health is a bonus: without the shared state the list still comes.
func (handler *Handler) models(ctx context.Context, request call) (reply, humane.Error) {
	entries := handler.catalog.Models(ctx, request.principal, request.URL.Query().Get("all") == "true")
	now := handler.clock()

	var (
		candidates []state.Candidate
		proofs     []retention.Proof
		health     []state.CandidateHealth
	)

	for _, entry := range entries {
		for _, target := range entry.Targets {
			candidates = append(candidates, state.Candidate{Upstream: target.Upstream, ModelID: target.ModelID, Pool: poolOf(target)})
		}
	}

	if snapshot, snapshotErr := handler.state.Snapshot(ctx); snapshotErr == nil {
		proofs = snapshot.Proofs
	}

	if answered, healthErr := handler.state.Health(ctx, candidates, now); healthErr == nil {
		health = answered
	}

	list := v1alpha1.ModelList{Items: make([]v1alpha1.Model, 0, len(entries))}
	position := 0

	for _, entry := range entries {
		model := entry.Model
		model.Route = slices.Clone(model.Route)

		for index := range model.Route {
			step := &model.Route[index]
			step.Retention = proven(step.Upstream, proofs, now)

			if position < len(health) {
				live(step, candidates[position], health[position], request.seesAll())
			}

			position++

			if !request.seesAll() {
				step.ModelID = ""
			}
		}

		list.Items = append(list.Items, model)
	}

	return list, nil
}

// live adds what the shared state knows about a step right now.
func live(step *v1alpha1.ModelRoute, candidate state.Candidate, health state.CandidateHealth, quota bool) {
	if health.SkippedUntil > 0 {
		until := time.Unix(health.SkippedUntil, 0).UTC()
		step.SkippedUntil = &until
	}

	if quota && candidate.Pool != nil {
		step.Pool = &v1alpha1.Pool{Model: candidate.ModelID, Used: health.Used, Limit: health.Limit, ConfiguredLimit: candidate.Pool.Limit}
	}
}

// poolOf is the quota of a target as the shared state knows it.
func poolOf(target routing.Target) *state.Pool {
	if target.Quota == nil {
		return nil
	}

	return &state.Pool{Limit: target.Quota.TokensPerMinute}
}

// proven is what an upstream was proven to keep. An old answer doesn't
// count, just as it doesn't for requests.
func proven(upstream string, proofs []retention.Proof, now time.Time) string {
	item := v1alpha1.Upstream{Name: upstream}
	prove(&item, proofs, now)

	return item.Retention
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
		item := v1alpha1.Upstream{Name: upstream.Name, Type: upstream.Type, Mock: upstream.Type == string(config.UpstreamMock), Residency: upstream.Residency}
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

// connect tells the web UI what a program needs to use the gateway, so that
// it can show people the commands for their own setup.
func (handler *Handler) connect(context.Context, call) (reply, humane.Error) { //nolint:golint-sl,nolintlint // The document is fixed.
	return handler.discovery, nil
}
