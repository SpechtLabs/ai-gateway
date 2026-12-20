package worker

import (
	"context"
	"fmt"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/metric"
)

const (
	// maxWaiting is the age of an event that nobody stored, at which
	// somebody should look.
	maxWaiting = 5 * time.Minute

	// Warnings come this long before a date in the configuration.
	proofNotice  = 90 * 24 * time.Hour
	retireNotice = 60 * 24 * time.Hour

	// repeat is how often the same warning is logged.
	repeat = 6 * time.Hour
)

// numbers are what the metrics of a worker show.
type numbers struct {
	mutex   sync.Mutex
	pending float64
	oldest  float64
	spend   map[string]float64
	alerts  map[[2]string]float64
	broken  map[string]float64
	proofs  map[string]float64
	quotas  map[[2]string]float64
	evicts  map[string]float64
	warned  map[string]time.Time
}

func newNumbers() *numbers {
	return &numbers{spend: map[string]float64{}, alerts: map[[2]string]float64{}, broken: map[string]float64{}, proofs: map[string]float64{}, quotas: map[[2]string]float64{}, evicts: map[string]float64{}, warned: map[string]time.Time{}}
}

func (numbers *numbers) invalid(document string, invalid bool) {
	numbers.mutex.Lock()
	defer numbers.mutex.Unlock()

	numbers.broken[document] = truth(invalid)
}

func truth(value bool) float64 {
	if value {
		return 1
	}

	return 0
}

// Export adds the worker's metrics.
func (worker *Worker) Export(meters *metric.Meters) humane.Error {
	numbers := worker.numbers

	labeled := func(label string, values *map[string]float64) func() []metric.Value {
		return func() []metric.Value {
			numbers.mutex.Lock()
			defer numbers.mutex.Unlock()

			found := make([]metric.Value, 0, len(*values))
			for name, number := range *values {
				found = append(found, metric.Value{Number: number, Labels: map[string]string{label: name}})
			}

			return found
		}
	}
	single := func(value *float64) func() []metric.Value {
		return func() []metric.Value {
			numbers.mutex.Lock()
			defer numbers.mutex.Unlock()

			return []metric.Value{{Number: *value}}
		}
	}
	paired := func(first, second string, values *map[[2]string]float64) func() []metric.Value {
		return func() []metric.Value {
			numbers.mutex.Lock()
			defer numbers.mutex.Unlock()

			found := make([]metric.Value, 0, len(*values))
			for key, number := range *values {
				found = append(found, metric.Value{Number: number, Labels: map[string]string{first: key[0], second: key[1]}})
			}

			return found
		}
	}

	for _, watched := range []struct {
		name, description string
		read              func() []metric.Value
	}{
		{"aigw_events_pending", "Usage events that wait in Redis.", single(&numbers.pending)},
		{"aigw_events_oldest_seconds", "Age of the oldest event that waits.", single(&numbers.oldest)},
		{"aigw_spend_micros", "Spend of everyone together in millionths of a US dollar.", labeled("window", &numbers.spend)},
		{"aigw_spend_alert", "1 while a spend alert is on.", paired("window", "level", &numbers.alerts)},
		{"aigw_document_invalid", "1 while a file can't be used and an older version is active.", labeled("document", &numbers.broken)},
		{"aigw_proof_valid", "1 while an upstream is proven to keep nothing.", labeled("upstream", &numbers.proofs)},
		{"aigw_redis_evicts", "1 while Redis drops keys when its memory is full, with the rule it follows. 0 with `noeviction`.", labeled("policy", &numbers.evicts)},
		{"aigw_quota_used_ratio", "Share of a quota used in the last minute, of the limit the gateway trusts right now.", paired("upstream", "model", &numbers.quotas)},
	} {
		if watchErr := meters.Watch(watched.name, watched.description, watched.read); watchErr != nil {
			return watchErr
		}
	}

	return nil
}

// Watch collects the numbers and warns in the log.
func (worker *Worker) Watch(ctx context.Context) humane.Error {
	pending, oldest, backlogErr := worker.jobs.Backlog(ctx)
	if backlogErr != nil {
		return backlogErr
	}

	snapshot, snapshotErr := worker.jobs.Snapshot(ctx)
	if snapshotErr != nil {
		return snapshotErr
	}

	now := worker.clock()

	quotas, quotasErr := worker.usedQuotas(ctx, now)
	if quotasErr != nil {
		return quotasErr
	}

	policy, policyErr := worker.jobs.Eviction(ctx)

	worker.numbers.mutex.Lock()
	defer worker.numbers.mutex.Unlock()

	worker.watchEviction(ctx, policy, policyErr)

	worker.numbers.pending, worker.numbers.oldest = float64(pending), oldest.Seconds()
	worker.numbers.quotas = quotas

	if oldest > maxWaiting {
		worker.warn(ctx, "backlog", fmt.Sprintf("%d usage events wait to be stored, the oldest for %s", pending, oldest.Round(time.Second)))
	}

	worker.watchDates(ctx, snapshot.Proofs, now)

	// The spend is shown with or without an alert.
	for _, window := range []string{"day", "week", "month"} {
		worker.numbers.spend[window] = float64(spentIn(window, snapshot.Totals, now))
	}

	for _, alert := range worker.settings.SpendAlerts {
		worker.watchSpend(ctx, alert, snapshot.Totals, now)
	}

	return worker.jobs.TrimTotals(ctx)
}

// usedQuotas returns how full each quota is, by upstream and model.
func (worker *Worker) usedQuotas(ctx context.Context, now time.Time) (map[[2]string]float64, humane.Error) {
	used := make(map[[2]string]float64, len(worker.quotas))
	if len(worker.quotas) == 0 {
		return used, nil
	}

	candidates := make([]state.Candidate, 0, len(worker.quotas))
	for _, quota := range worker.quotas {
		candidates = append(candidates, quota.Candidate)
	}

	health, healthErr := worker.health.Health(ctx, candidates, now)
	if healthErr != nil {
		return nil, healthErr
	}

	for index, found := range health {
		if found.Limit > 0 {
			used[[2]string{worker.quotas[index].Candidate.Upstream, worker.quotas[index].Model}] = float64(found.Used) / float64(found.Limit)
		}
	}

	return used, nil
}

// watchEviction warns about a Redis that makes room by dropping keys. The
// gateway's keys have an end date, and what holds a person's open requests,
// the spend of a window or an event nobody stored yet must not go before it.
// The gateway keeps running: nothing is lost before Redis is full. The
// caller holds the mutex.
func (worker *Worker) watchEviction(ctx context.Context, policy string, policyErr humane.Error) {
	if policyErr != nil {
		worker.warn(ctx, "eviction unknown", "Redis doesn't say what it does when its memory is full. Check that its `maxmemory-policy` is `noeviction`: "+policyErr.Error())

		return
	}

	clear(worker.numbers.evicts)
	worker.numbers.evicts[policy] = truth(policy != state.EvictionNone)

	if policy != state.EvictionNone {
		worker.warn(ctx, "eviction", fmt.Sprintf("Redis runs with `maxmemory-policy %s` and drops keys when its memory is full: open requests, spend and usage events that wait. Set `maxmemory-policy` to `%s` on the Redis instance", policy, state.EvictionNone))
	}
}

func (worker *Worker) watchDates(ctx context.Context, proofs []retention.Proof, now time.Time) {
	clear(worker.numbers.proofs)

	for upstream := range worker.provers {
		worker.numbers.proofs[upstream] = 0
	}

	for _, proof := range proofs {
		valid := proof.Level == retention.LevelNone && now.Sub(proof.CheckedAt) < retention.MaxProofAge
		worker.numbers.proofs[proof.Upstream] = truth(valid)
	}

	for name, upstream := range worker.settings.Upstreams {
		expires, parseErr := time.Parse(time.DateOnly, upstream.ProofExpires)
		if parseErr == nil && expires.Sub(now) < proofNotice {
			worker.warn(ctx, "proof "+name, fmt.Sprintf("the approval for zero data retention of %q ends on %s", name, upstream.ProofExpires))
		}

		for _, entry := range upstream.Models {
			retires, parseErr := time.Parse(time.DateOnly, entry.Retires)
			if parseErr == nil && retires.Sub(now) < retireNotice {
				worker.warn(ctx, "retires "+name+" "+entry.Model, fmt.Sprintf("%q retires at %q on %s", entry.Model, name, entry.Retires))
			}
		}
	}
}

func (worker *Worker) watchSpend(ctx context.Context, alert config.SpendAlert, totals map[string]cost.Micros, now time.Time) {
	spent := spentIn(alert.Every, totals, now)

	for level, limit := range map[string]float64{"warn": alert.WarnAt, "alert": alert.AlertAt} {
		reached := limit > 0 && spent.Dollars() >= limit
		worker.numbers.alerts[[2]string{alert.Every, level}] = truth(reached)

		if reached {
			worker.warn(ctx, "spend "+alert.Every+level, fmt.Sprintf("everyone together spent $%.0f this %s, the limit for a %s is $%.0f", spent.Dollars(), alert.Every, level, limit))
		}
	}
}

// spentIn adds up what everyone spent in the running day, week or month.
func spentIn(window string, totals map[string]cost.Micros, now time.Time) cost.Micros {
	var spent cost.Micros

	for _, day := range daysOf(window, now.UTC()) {
		spent += totals[day]
	}

	return spent
}

// daysOf lists the days of the running day, week or month until today, in
// UTC like the totals.
func daysOf(window string, now time.Time) []string {
	first := now

	switch window {
	case "week":
		first = now.AddDate(0, 0, -(int(now.Weekday())+6)%7)
	case "month":
		first = now.AddDate(0, 0, 1-now.Day())
	}

	var days []string
	for day := first; !day.After(now); day = day.AddDate(0, 0, 1) {
		days = append(days, day.Format(time.DateOnly))
	}

	return days
}

// warn logs a warning, but not all the time. The caller holds the mutex.
func (worker *Worker) warn(ctx context.Context, key, message string) {
	now := worker.clock()
	if now.Sub(worker.numbers.warned[key]) < repeat {
		return
	}

	worker.numbers.warned[key] = now
	worker.logger.Ctx(ctx).Warn(message, zap.String("alert", key))
}
