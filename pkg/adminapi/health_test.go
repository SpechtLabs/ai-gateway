package adminapi

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

func TestHealthBounds(t *testing.T) {
	t.Parallel()

	noon := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name       string
		query      string
		wantStatus int
		wantFrom   time.Time
		wantTo     time.Time
		wantStep   time.Duration
		wantWords  string
	}{
		{name: "the last day by default", wantStatus: 200, wantFrom: noon.Add(-24 * time.Hour), wantTo: noon, wantStep: 10 * time.Minute},
		{name: "an hour in minutes", query: "from=2026-12-16T11:00:00Z", wantStatus: 200, wantFrom: noon.Add(-time.Hour), wantTo: noon, wantStep: time.Minute},
		{
			name: "the start is rounded down to a step", query: "from=2026-12-16T10:07:30Z&to=2026-12-16T11:02:00Z&stepSeconds=900",
			wantStatus: 200, wantFrom: noon.Add(-2 * time.Hour), wantTo: noon.Add(-58 * time.Minute), wantStep: 15 * time.Minute,
		},
		{name: "a week picks an hour", query: "from=2026-12-09T12:00:00Z", wantStatus: 200, wantFrom: noon.Add(-7 * 24 * time.Hour), wantTo: noon, wantStep: time.Hour},
		{name: "seconds", query: "stepSeconds=90", wantStatus: 400, wantWords: "whole minutes"},
		{name: "no number", query: "stepSeconds=fast", wantStatus: 400, wantWords: "whole minutes"},
		{name: "longer than a day", query: "stepSeconds=172800", wantStatus: 400, wantWords: "at most 86400"},
		{name: "too many buckets", query: "from=2026-12-09T12:00:00Z&stepSeconds=60", wantStatus: 400, wantWords: "at least 420 seconds"},
		{name: "too long", query: "from=2026-10-01T00:00:00Z", wantStatus: 400, wantWords: "at most 31 days"},
		{name: "backwards", query: "from=2026-12-17T00:00:00Z", wantStatus: 400, wantWords: "before now"},
		{name: "a filter", query: "q=side+%3D%3D+%22provider%22", wantStatus: 400, wantWords: "usage events take them"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			test := newWorld()

			var asked store.HealthFilter

			test.stored.HealthFunc = func(filter store.HealthFilter) (v1alpha1.HealthReport, humane.Error) {
				asked = filter

				return v1alpha1.HealthReport{From: filter.From, To: filter.To, StepSeconds: int64(filter.Step / time.Second)}, nil
			}

			status, body := send(t, test.handler, "viewer-1", http.MethodGet, "/api/v1/health?"+tc.query, "", nil)
			if status != tc.wantStatus || !strings.Contains(body, tc.wantWords) {
				t.Fatalf("%d %s, want %d with %q", status, body, tc.wantStatus, tc.wantWords)
			}

			if want := (store.HealthFilter{From: tc.wantFrom, To: tc.wantTo, Step: tc.wantStep, Now: noon}); status == http.StatusOK && asked != want {
				t.Errorf("asked for %+v, want %+v", asked, want)
			}
		})
	}
}

func TestSummaryTop(t *testing.T) {
	t.Parallel()

	row := func(user, model string, micros, requests int64) v1alpha1.UsageSummaryRow {
		return v1alpha1.UsageSummaryRow{Key: map[string]string{"user": user, "model": model}, CostMicros: micros, Requests: requests, Usage: v1alpha1.Usage{Input: requests}}
	}

	rows := []v1alpha1.UsageSummaryRow{
		row("eva", "opus", 50, 5), row("max", "opus", 40, 4), row("eva", "haiku", 1, 1), row("ida", "opus", 30, 3),
		row("tom", "haiku", 20, 2), row("ida", "haiku", 5, 5), row("tom", "opus", 2, 1),
	}

	cases := []struct {
		name       string
		query      string
		want       []v1alpha1.UsageSummaryRow
		wantOthers int
		wantStatus int
	}{
		{name: "without it, everything", query: "groupBy=user,model", want: rows, wantStatus: 200},
		{name: "more than there are", query: "groupBy=user,model&top=4", want: rows, wantStatus: 200},
		{
			name: "the two largest and the rest by model", query: "groupBy=user,model&top=2", wantOthers: 2, wantStatus: 200,
			want: []v1alpha1.UsageSummaryRow{row("eva", "opus", 50, 5), row("max", "opus", 40, 4), row("eva", "haiku", 1, 1), row("", "opus", 32, 4), row("", "haiku", 25, 7)},
		},
		{name: "zero", query: "groupBy=user,model&top=0", wantStatus: 400},
		{name: "too many", query: "groupBy=user,model&top=1001", wantStatus: 400},
		{name: "no number", query: "groupBy=user,model&top=all", wantStatus: 400},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			test := newWorld()
			test.stored.SummaryFunc = func(store.SummaryFilter) ([]v1alpha1.UsageSummaryRow, humane.Error) { return rows, nil }

			status, body := send(t, test.handler, "admin-1", http.MethodGet, "/api/v1/usage/summary?"+tc.query, "", nil)
			if status != tc.wantStatus {
				t.Fatalf("%d %s, want %d", status, body, tc.wantStatus)
			}

			if status != http.StatusOK {
				return
			}

			var got v1alpha1.UsageSummary
			if decodeErr := json.Unmarshal([]byte(body), &got); decodeErr != nil {
				t.Fatal(decodeErr)
			}

			if !reflect.DeepEqual(got.Items, tc.want) || got.Others != tc.wantOthers {
				t.Errorf("others = %d, items:\n got %+v\nwant %+v", got.Others, got.Items, tc.want)
			}
		})
	}
}
