package postgres

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	v1alpha1 "github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// SaveRefusals implements store.Worker. A count is what one replica counted
// in a minute so far, so the larger one is the newer one, and storing a
// count twice changes nothing.
func (database *Database) SaveRefusals(ctx context.Context, refusals []state.Refusal) humane.Error {
	if len(refusals) == 0 {
		return nil
	}

	batch := &pgx.Batch{}
	for _, refusal := range refusals {
		batch.Queue(`
			INSERT INTO refusal_minutes (minute, count, side, code, source) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (minute, side, code, source) DO UPDATE SET count = EXCLUDED.count WHERE EXCLUDED.count > refusal_minutes.count`,
			time.Unix(refusal.Minute, 0).UTC(), refusal.Count, cleanText(string(refusal.Side)), cleanText(refusal.Code), cleanText(refusal.Source))
	}

	if saveErr := database.pool.SendBatch(ctx, batch).Close(); saveErr != nil {
		return humane.Wrap(saveErr, "The counts of refused requests could not be stored.", advice)
	}

	return nil
}

// refusedMinute is what all replicas refused in one minute for one reason.
type refusedMinute struct {
	unix  int64
	side  string
	code  string
	count int64
}

// refusedMinutes are the refusals of a span of time.
type refusedMinutes []refusedMinute

func (database *Database) refusals(ctx context.Context, filter store.HealthFilter) (refusedMinutes, error) {
	rows, queryErr := database.pool.Query(ctx, `
		SELECT minute, side, code, sum(count)::bigint FROM refusal_minutes
		WHERE minute >= $1 AND minute < $2 GROUP BY minute, side, code`, filter.From, filter.To)
	if queryErr != nil {
		return nil, queryErr
	}

	return pgx.CollectRows(rows, func(found pgx.CollectableRow) (refusedMinute, error) {
		var (
			one refusedMinute
			at  time.Time
		)

		scanErr := found.Scan(&at, &one.side, &one.code, &one.count)
		one.unix = at.Unix()

		return one, scanErr
	})
}

// into puts the refusals into the buckets without an upstream, and adds the
// buckets that are missing. The buckets are in order, and stay so.
func (minutes refusedMinutes) into(buckets []v1alpha1.HealthBucket, seconds int64) []v1alpha1.HealthBucket {
	sums := map[int64]*v1alpha1.SideCounts{}

	for _, one := range minutes {
		start := one.unix - one.unix%seconds
		if sums[start] == nil {
			sums[start] = &v1alpha1.SideCounts{}
		}

		addSide(sums[start], one.side, one.count)
	}

	for index := range buckets {
		start := buckets[index].Start.Unix()
		if sum := sums[start]; sum != nil && buckets[index].Upstream == "" {
			buckets[index].Refused = *sum
			delete(sums, start)
		}
	}

	for start, sum := range sums {
		buckets = append(buckets, v1alpha1.HealthBucket{Start: time.Unix(start, 0).UTC(), Refused: *sum})
	}

	slices.SortStableFunc(buckets, func(left, right v1alpha1.HealthBucket) int {
		return cmp.Or(left.Start.Compare(right.Start), cmp.Compare(left.Upstream, right.Upstream))
	})

	return buckets
}

// byCode adds the span up, most frequent first.
func (minutes refusedMinutes) byCode() []v1alpha1.Refusal {
	type reason struct{ side, code string }

	sums := map[reason]int64{}
	for _, one := range minutes {
		sums[reason{side: one.side, code: one.code}] += one.count
	}

	refusals := make([]v1alpha1.Refusal, 0, len(sums))
	for key, count := range sums {
		refusals = append(refusals, v1alpha1.Refusal{Code: key.code, Side: key.side, Count: count})
	}

	slices.SortFunc(refusals, func(left, right v1alpha1.Refusal) int {
		return cmp.Or(cmp.Compare(right.Count, left.Count), cmp.Compare(left.Code, right.Code), cmp.Compare(left.Side, right.Side))
	})

	return refusals
}

func addSide(sum *v1alpha1.SideCounts, side string, count int64) {
	switch state.Side(side) {
	case state.SideProvider:
		sum.Provider += count
	case state.SideGateway:
		sum.Gateway += count
	case state.SideRule:
		sum.Rule += count
	case state.SideRequest:
		sum.Request += count
	}
}
