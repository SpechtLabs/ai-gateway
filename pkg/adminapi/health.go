package adminapi

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

const (
	// defaultHealthSpan is what a report covers when the caller doesn't say.
	defaultHealthSpan = day

	// maxHealthSpan is the longest span. The report is read from one row
	// per minute and provider.
	maxHealthSpan = 31 * day

	// maxHealthSteps is the most buckets one provider gets, which is more
	// than a chart has pixels for.
	maxHealthSteps = 1500

	// wantedHealthSteps is about how many the gateway picks by itself.
	wantedHealthSteps = 240
)

// healthSteps are the steps the gateway picks from, in seconds.
func healthSteps() []int64 {
	return []int64{60, 120, 300, 600, 900, 1800, 3600, 7200, 10800, 21600, 43200, 86400}
}

// health says how the providers did. It is about everyone's requests and
// names no person, so viewers and admins get it.
func (handler *Handler) health(ctx context.Context, request call) (reply, humane.Error) {
	asked, scopeErr := scope(request)
	if scopeErr != nil {
		return nil, scopeErr
	}

	if request.URL.Query().Get("q") != "" || request.URL.Query().Get("user") != "" || request.URL.Query().Get("scope") != "" {
		return nil, badRequest("The health of the providers can't be filtered.", "Leave out `q`, `user` and `scope`. The usage events take them, with `side`, `error_code` and `tried`.")
	}

	now := handler.clock().UTC()
	from, to := asked.From.UTC(), asked.To.UTC()

	if to.IsZero() {
		to = now
	}

	if from.IsZero() {
		from = to.Add(-defaultHealthSpan)
	}

	if !from.Before(to) {
		return nil, badRequest("The time ends before it starts.", "Choose `from` before now, or give `to` as well.")
	}

	if to.Sub(from) > maxHealthSpan {
		return nil, badRequest("The span is too long.", "Ask for at most 31 days at once.")
	}

	step, stepErr := healthStep(request.URL.Query().Get("stepSeconds"), to.Sub(from))
	if stepErr != nil {
		return nil, stepErr
	}

	// Buckets start at multiples of the step since the Unix epoch.
	from = time.Unix(from.Unix()-from.Unix()%step, 0).UTC()

	return handler.store.Health(ctx, store.HealthFilter{From: from, To: to, Step: time.Duration(step) * time.Second, Now: now})
}

// healthStep reads the length of a bucket in seconds, or picks one.
func healthStep(text string, span time.Duration) (int64, humane.Error) {
	seconds := int64(span / time.Second)

	if text == "" {
		for _, step := range healthSteps() {
			if seconds/step <= wantedHealthSteps {
				return step, nil
			}
		}

		return int64(day / time.Second), nil
	}

	step, parseErr := number(text, 0)

	switch {
	case parseErr != nil || step < 60 || step%60 != 0:
		return 0, badRequest("The step isn't valid.", "Give `stepSeconds` in whole minutes, such as 60, 300 or 3600.")
	case step > int64(day/time.Second):
		return 0, badRequest("The step is too long.", "Use at most 86400, which is a day.")
	case seconds/step > maxHealthSteps:
		return 0, badRequest(fmt.Sprintf("A step of %d seconds makes more than %d buckets in this span.", step, maxHealthSteps),
			fmt.Sprintf("Use a step of at least %d seconds, or a shorter span.", (seconds/maxHealthSteps/60+1)*60))
	}

	return step, nil
}

// maxTop is the most values `top` keeps.
const maxTop = 1000

// keepTop keeps the rows of the largest values of the first dimension, by
// cost and then by requests, and adds the rest up into rows whose key for
// that dimension is empty. It returns how many values the rest stands for.
func keepTop(rows []v1alpha1.UsageSummaryRow, dimensions []string, top int) ([]v1alpha1.UsageSummaryRow, int) {
	first := dimensions[0]

	sizes := map[string]*v1alpha1.UsageSummaryRow{}
	for _, row := range rows {
		if sizes[row.Key[first]] == nil {
			sizes[row.Key[first]] = &v1alpha1.UsageSummaryRow{}
		}

		addRow(sizes[row.Key[first]], row)
	}

	if len(sizes) <= top {
		return rows, 0
	}

	ranked := slices.SortedFunc(maps.Keys(sizes), func(left, right string) int {
		return cmp.Or(cmp.Compare(sizes[right].CostMicros, sizes[left].CostMicros), cmp.Compare(sizes[right].Requests, sizes[left].Requests), cmp.Compare(left, right))
	})
	kept := ranked[:top]

	var (
		result []v1alpha1.UsageSummaryRow
		rest   = map[string]int{}
	)

	for _, row := range rows {
		if slices.Contains(kept, row.Key[first]) {
			result = append(result, row)

			continue
		}

		// The other dimensions keep the rows of the rest apart.
		further := make([]string, 0, len(dimensions))
		for _, dimension := range dimensions[1:] {
			further = append(further, row.Key[dimension])
		}

		others := strings.Join(further, "\x00")

		index, exists := rest[others]
		if !exists {
			key := maps.Clone(row.Key)
			key[first] = ""

			index, rest[others] = len(result), len(result)
			result = append(result, v1alpha1.UsageSummaryRow{Key: key})
		}

		addRow(&result[index], row)
	}

	return result, len(ranked) - top
}

func addRow(sum *v1alpha1.UsageSummaryRow, row v1alpha1.UsageSummaryRow) {
	sum.Requests += row.Requests
	sum.Errors += row.Errors
	sum.UpstreamErrors += row.UpstreamErrors
	sum.Failovers += row.Failovers
	sum.CostMicros += row.CostMicros
	sum.DurationMillis += row.DurationMillis
	sum.FirstByteMillis += row.FirstByteMillis
	sum.Usage.Input += row.Usage.Input
	sum.Usage.Output += row.Usage.Output
	sum.Usage.CacheRead += row.Usage.CacheRead
	sum.Usage.CacheWrite += row.Usage.CacheWrite
	sum.Usage.CacheWrite1h += row.Usage.CacheWrite1h
}
