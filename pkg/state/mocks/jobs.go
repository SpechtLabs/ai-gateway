package mocks

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Jobs keeps what workers publish in memory. It also is a state.Replica.
type Jobs struct {
	// Empty means that the state is incomplete until Restore.
	Empty bool

	// Dead are the requests Orphans returns until they are settled.
	Dead []state.Settlement

	// Waiting are the events Events returns until they are acknowledged.
	Waiting []state.Charged

	// Broken are the breaks Breaks returns until they are forgotten.
	Broken []state.Break

	// Counted are the refusals Refusals returns until they are forgotten.
	Counted []state.Refusal

	// Busy makes Lock fail, as if another worker had the job.
	Busy bool

	// Policy is what Eviction returns. Empty means state.EvictionNone.
	Policy string

	// Totals is what everyone spent, by day.
	Totals map[string]cost.Micros

	// Blocked are the users Snapshot returns, with the reason. An empty
	// state has none.
	Blocked map[string]string

	mutex     sync.Mutex
	documents map[string]state.Document
	proofs    map[string]retention.Proof
	settled   []state.Settlement
	restored  *state.Restored
}

var (
	_ state.Jobs    = (*Jobs)(nil)
	_ state.Replica = (*Jobs)(nil)
	_ state.Counts  = (*Jobs)(nil)
)

// Refused implements state.Counts.
func (jobs *Jobs) Refused(_ context.Context, source string, counts []state.Refusal) humane.Error {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	for _, count := range counts {
		count.Source = source

		known := slices.IndexFunc(jobs.Counted, func(other state.Refusal) bool {
			return other.Source == source && other.Minute == count.Minute && other.Side == count.Side && other.Code == count.Code
		})
		if known >= 0 {
			jobs.Counted[known] = count
		} else {
			jobs.Counted = append(jobs.Counted, count)
		}
	}

	return nil
}

// Refusals implements state.Jobs.
func (jobs *Jobs) Refusals(context.Context) ([]state.Refusal, humane.Error) {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	return slices.Clone(jobs.Counted), nil
}

// ForgetRefusals implements state.Jobs.
func (jobs *Jobs) ForgetRefusals(_ context.Context, before time.Time) humane.Error {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	jobs.Counted = slices.DeleteFunc(jobs.Counted, func(count state.Refusal) bool { return count.Minute < before.Unix() })

	return nil
}

// Breaks implements state.Jobs.
func (jobs *Jobs) Breaks(_ context.Context, count int64) ([]state.Break, humane.Error) {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	return append([]state.Break{}, jobs.Broken[:min(int(count), len(jobs.Broken))]...), nil
}

// ForgetBreaks implements state.Jobs.
func (jobs *Jobs) ForgetBreaks(_ context.Context, identifiers []string) humane.Error {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	jobs.Broken = slices.DeleteFunc(jobs.Broken, func(taken state.Break) bool { return slices.Contains(identifiers, taken.ID) })

	return nil
}

// Settled returns the settlements.
func (jobs *Jobs) Settled() []state.Settlement {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	return append([]state.Settlement{}, jobs.settled...)
}

// Filled returns what Restore got, or nil.
func (jobs *Jobs) Filled() *state.Restored {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	return jobs.restored
}

// Ready implements state.Jobs.
func (jobs *Jobs) Ready(context.Context) (bool, humane.Error) {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	return !jobs.Empty, nil
}

// Remaining implements state.Jobs.
func (jobs *Jobs) Remaining(context.Context) ([]state.Charged, humane.Error) {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	return append([]state.Charged(nil), jobs.Waiting...), nil
}

// Restore implements state.Jobs.
func (jobs *Jobs) Restore(_ context.Context, restored state.Restored) humane.Error {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	jobs.Empty, jobs.restored = false, &restored

	return nil
}

// Orphans implements state.Jobs.
func (jobs *Jobs) Orphans(context.Context) ([]state.Settlement, humane.Error) {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	return jobs.Dead, nil
}

// Settle implements state.Jobs.
func (jobs *Jobs) Settle(_ context.Context, settlement state.Settlement) humane.Error {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	jobs.settled = append(jobs.settled, settlement)

	return nil
}

// PublishProof implements state.Jobs.
func (jobs *Jobs) PublishProof(_ context.Context, proof retention.Proof) humane.Error {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	if jobs.proofs == nil {
		jobs.proofs = map[string]retention.Proof{}
	}

	jobs.proofs[proof.Upstream] = proof

	return nil
}

// Publish implements state.Jobs.
func (jobs *Jobs) Publish(_ context.Context, document state.Document) humane.Error {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	if jobs.documents == nil {
		jobs.documents = map[string]state.Document{}
	}

	jobs.documents[document.Name] = document

	return nil
}

// Published implements state.Jobs.
func (jobs *Jobs) Published(_ context.Context, name string) (state.Document, humane.Error) {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	return jobs.documents[name], nil
}

// Snapshot implements state.Jobs.
func (jobs *Jobs) Snapshot(context.Context) (state.Snapshot, humane.Error) {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	current := state.Snapshot{Versions: map[string]string{}, Incomplete: jobs.Empty && jobs.restored == nil}
	if !current.Incomplete {
		current.Totals, current.Blocked = maps.Clone(jobs.Totals), maps.Clone(jobs.Blocked)
	}

	for name, document := range jobs.documents {
		current.Versions[name] = document.Version
	}

	for proof := range maps.Values(jobs.proofs) {
		current.Proofs = append(current.Proofs, proof)
	}

	return current, nil
}

// TrimTotals implements state.Jobs.
func (*Jobs) TrimTotals(context.Context) humane.Error { return nil }

// Events implements state.Jobs.
func (jobs *Jobs) Events(_ context.Context, _ string, count int64, _ time.Duration) ([]state.Charged, humane.Error) {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	return jobs.Waiting[:min(int(count), len(jobs.Waiting))], nil
}

// Acknowledge implements state.Jobs. It expects the oldest events.
func (jobs *Jobs) Acknowledge(_ context.Context, identifiers []string) humane.Error {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	jobs.Waiting = jobs.Waiting[len(identifiers):]

	return nil
}

// Eviction implements state.Jobs.
func (jobs *Jobs) Eviction(context.Context) (string, humane.Error) {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	return cmp.Or(jobs.Policy, state.EvictionNone), nil
}

// Backlog implements state.Jobs.
func (jobs *Jobs) Backlog(context.Context) (int64, time.Duration, humane.Error) {
	jobs.mutex.Lock()
	defer jobs.mutex.Unlock()

	return int64(len(jobs.Waiting)), 0, nil
}

// Lock implements state.Jobs.
func (jobs *Jobs) Lock(context.Context, string, string, time.Duration) (bool, humane.Error) {
	return !jobs.Busy, nil
}

// Renew implements state.Replica.
func (*Jobs) Renew(context.Context, string, time.Duration) humane.Error { return nil }
