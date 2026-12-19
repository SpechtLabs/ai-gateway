package shadow

import (
	"fmt"
	"maps"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// differences compares what the candidate did with the live event. After a
// difference that changes everything behind it, the rest isn't compared.
func differences(copied *Copy, store *fixedStore, caller *fixedProvider, status int, body []byte) []Difference {
	live := copied.Event

	switch {
	case store.start == nil:
		// The candidate refused what the live gateway let through.
		return []Difference{{Type: "policy", Summary: fmt.Sprintf("allow -> %d %s", status, gjson.GetBytes(body, "error.type").String())}}
	case store.missing:
		return []Difference{{Type: "route", Summary: fmt.Sprintf("%s is no candidate for %s anymore", live.Upstream, live.Model)}}
	}

	var found []Difference

	add := func(kind, format string, values ...any) {
		found = append(found, Difference{Type: kind, Summary: fmt.Sprintf(format, values...)})
	}

	if !maps.Equal(copied.Budgets, budgetsOf(store.start)) {
		add("budget", "other budgets or limits for %s", live.Model)
	}

	candidate := store.settled
	if candidate == nil {
		add("status", "%d -> %d before the provider was called", live.Status, status)

		return found
	}

	if live.Model != candidate.Model || live.ModelID != candidate.ModelID {
		add("route", "%s %s -> %s %s", live.Model, live.ModelID, candidate.Model, candidate.ModelID)

		return found
	}

	if secrets(live) != secrets(*candidate) {
		add("secret", "%s -> %s", secrets(live), secrets(*candidate))
	}

	if caller.called && caller.differs {
		add("request", "another request for %s at %s", live.Model, live.Upstream)

		return found
	}

	if live.Status != candidate.Status {
		add("status", "%d -> %d", live.Status, candidate.Status)

		return found
	}

	if live.Usage != candidate.Usage {
		add("usage", "other token counts for %s", live.Model)
	} else if live.Cost != candidate.Cost {
		add("cost", "%s, %+.1f%%", live.Model, (candidate.Cost.Dollars()/max(live.Cost.Dollars(), 1e-9)-1)*100)
	}

	return found
}

func budgetsOf(start *state.Start) map[string]int64 {
	limits := map[string]int64{}
	for _, budget := range start.Budgets {
		limits[budget.Name] = int64(budget.Limit)
	}

	return limits
}

// secrets summarizes the findings about secrets.
func secrets(event state.Event) string {
	found := make([]string, 0, len(event.Findings))

	for _, finding := range event.Findings {
		if finding.Detector != "" {
			found = append(found, finding.Decision+" "+finding.Detector)
		}
	}

	if len(found) == 0 {
		return "nothing"
	}

	return strings.Join(found, " ")
}

var _ http.Handler = (*Replay)(nil)
