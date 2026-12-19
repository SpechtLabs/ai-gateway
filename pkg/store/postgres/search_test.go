package postgres_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/filter"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

func parse(t *testing.T, text string) filter.Filter {
	t.Helper()

	parsed, parseErr := filter.Parse(text)
	if parseErr != nil {
		t.Fatal(parseErr.Display())
	}

	return parsed
}

// refused reports whether the store called the question invalid.
func refused(storeErr error) bool {
	if storeErr == nil {
		return false
	}

	_, isInvalid := errors.AsType[*store.InvalidError](storeErr)

	return isInvalid
}

func number(t *testing.T, database *postgres.Database) {
	t.Helper()

	if _, numberErr := database.Number(t.Context()); numberErr != nil {
		t.Fatal(numberErr.Display())
	}
}

// The filters run against a real Postgres, because only that shows whether
// the conditions mean what the filter says.
func TestSearchCases(t *testing.T) {
	t.Parallel()

	content, readErr := os.ReadFile("testdata/search-cases.json")
	if readErr != nil {
		t.Fatal(readErr)
	}

	var shared struct {
		Events []v1alpha1.UsageEvent `json:"events"`
		Match  []struct {
			Filter string `json:"filter"`

			// Events is null for a filter that only the list of sessions
			// can answer.
			Events   *[]string `json:"events"`
			Sessions []string  `json:"sessions"`
		} `json:"match"`
	}
	if decodeErr := json.Unmarshal(content, &shared); decodeErr != nil {
		t.Fatal(decodeErr)
	}

	database := postgrestest.New(t)

	for index, event := range shared.Events {
		ingest(t, database, charged(index+1, event.RequestID, state.KindFinal, cost.Micros(event.CostMicros), 0, func(stored *state.Event) {
			stored.StartedAt, stored.User, stored.UserName, stored.Groups = event.StartedAt, event.User, event.UserName, event.Groups
			stored.Client, stored.Session, stored.RequestedModel, stored.Model = event.Client, event.Session, event.RequestedModel, event.Model
			stored.Upstream, stored.Status, stored.DurationMillis = event.Upstream, event.Status, event.DurationMillis
		}))
	}

	number(t, database)

	for _, tc := range shared.Match {
		t.Run(tc.Filter, func(t *testing.T) {
			scope := store.Scope{Filter: parse(t, tc.Filter)}

			events, eventErr := database.Events(t.Context(), store.EventFilter{Scope: scope, Limit: 10})

			found := make([]string, 0, len(events))
			for _, event := range events {
				found = append(found, event.RequestID)
			}

			switch {
			case tc.Events == nil && !refused(eventErr):
				t.Errorf("Events() = %v, want it to refuse a filter about sessions", eventErr)
			case tc.Events != nil && eventErr != nil:
				t.Fatal(eventErr.Display())
			case tc.Events != nil && !slices.Equal(found, *tc.Events):
				t.Errorf("events = %v, want %v", found, *tc.Events)
			}

			sessions, sessionErr := database.Sessions(t.Context(), store.SessionFilter{Scope: scope})
			if sessionErr != nil {
				t.Fatal(sessionErr.Display())
			}

			found = make([]string, 0, len(sessions.Items))
			for _, session := range sessions.Items {
				found = append(found, session.ID)
			}

			slices.Sort(found)

			if want := slices.Sorted(slices.Values(tc.Sessions)); !slices.Equal(found, want) {
				t.Errorf("sessions = %v, want %v", found, want)
			}
		})
	}
}

// The hourly totals and the events have to give the same answer.
func TestSummary(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t)

	for index := range 40 {
		ingest(t, database, charged(index+1, fmt.Sprintf("r%d", index), state.KindFinal, cost.Micros(index), 0, func(event *state.Event) {
			event.StartedAt = noon.Add(time.Duration(index) * 50 * time.Minute)
			event.User = fmt.Sprintf("entra:%d", index%3)
			event.UserName = fmt.Sprintf("Name %d", index%3)
			event.Groups = [][]string{nil, {"sales"}, {"sales", "security"}}[index%3]
			event.Model = []string{"opus", "haiku"}[index%2]
			event.Status = 200 + index%2*300
		}))
	}

	scopes := []store.Scope{
		{},
		{User: "entra:1"},
		{From: noon.Add(3 * time.Hour), To: noon.Add(20 * time.Hour)},
		{Filter: parse(t, `"SALES" in groups && client contains "claude"`)},
	}
	groupings := [][]store.Dimension{
		nil, {"day"}, {"day", "model"}, {"user"}, {"group"}, {"group", "user", "upstream", "client"},
	}

	for scopeIndex, scope := range scopes {
		for _, groupBy := range groupings {
			t.Run(fmt.Sprintf("scope %d by %v", scopeIndex, groupBy), func(t *testing.T) {
				fromHours, hourErr := database.Summary(t.Context(), store.SummaryFilter{Scope: scope, GroupBy: groupBy})
				if hourErr != nil {
					t.Fatal(hourErr.Display())
				}

				// This filter matches everything, but needs the events.
				scope.Filter = parse(t, strings.TrimPrefix("("+scope.Filter.String()+") && duration >= 0s", "() && "))

				fromEvents, eventErr := database.Summary(t.Context(), store.SummaryFilter{Scope: scope, GroupBy: groupBy})
				if eventErr != nil {
					t.Fatal(eventErr.Display())
				}

				left, _ := json.Marshal(fromHours)
				right, _ := json.Marshal(fromEvents)

				if string(left) != string(right) || len(fromHours) == 0 {
					t.Errorf("from hours:  %s\nfrom events: %s", left, right)
				}
			})
		}
	}

	byGroup, groupErr := database.Summary(t.Context(), store.SummaryFilter{GroupBy: []store.Dimension{"group", "user"}})
	if groupErr != nil {
		t.Fatal(groupErr.Display())
	}

	// Two groups of user 2, one of user 1, none of user 0.
	if len(byGroup) != 4 || byGroup[0].Key["userName"] == "" {
		t.Errorf("rows = %+v", byGroup)
	}

	if _, unknownErr := database.Summary(t.Context(), store.SummaryFilter{GroupBy: []store.Dimension{"1; DROP TABLE users"}}); unknownErr == nil {
		t.Error("an unknown dimension was accepted")
	}
}

func TestPages(t *testing.T) {
	t.Parallel()

	const count = 120

	database := postgrestest.New(t)

	events := make([]state.Charged, 0, count)
	for index := range count {
		events = append(events, charged(index+1, fmt.Sprintf("r%d", index), state.KindFinal, cost.Micros(index/4), 0, func(event *state.Event) {
			event.User, event.UserName = fmt.Sprintf("entra:%d", index), fmt.Sprintf("Änne %d", index/3)
			event.Session = fmt.Sprintf("s%d", index)
			event.StartedAt = noon.Add(time.Duration(index/5) * time.Minute)
		}))
	}

	ingest(t, database, events...)

	lists := map[string]func(page string) (keys []string, next string){
		"newest sessions": func(page string) ([]string, string) { return sessionPage(t, database, store.SessionFilter{Page: page}) },
		"costly sessions": func(page string) ([]string, string) {
			return sessionPage(t, database, store.SessionFilter{Page: page, ByCost: true})
		},
		"users": func(page string) ([]string, string) {
			list, listErr := database.Users(t.Context(), store.UserFilter{Page: page, Now: noon, Text: "ÄNNE"})
			if listErr != nil {
				t.Fatal(listErr.Display())
			}

			keys := make([]string, 0, len(list.Items))
			for _, user := range list.Items {
				keys = append(keys, user.ID)
			}

			return keys, list.NextPage
		},
	}

	for name, list := range lists {
		t.Run(name, func(t *testing.T) {
			seen := map[string]bool{}
			pages := 0

			for page := ""; pages == 0 || page != ""; pages++ {
				keys, next := list(page)
				for _, key := range keys {
					if seen[key] {
						t.Errorf("%s appears twice", key)
					}

					seen[key] = true
				}

				page = next
			}

			if len(seen) != count || pages != 3 {
				t.Errorf("%d rows on %d pages, want %d on 3", len(seen), pages, count)
			}
		})
	}

	if _, pageErr := database.Sessions(t.Context(), store.SessionFilter{Page: "nonsense"}); pageErr == nil {
		t.Error("a wrong page token was accepted")
	}
}

func sessionPage(t *testing.T, database *postgres.Database, asked store.SessionFilter) ([]string, string) {
	t.Helper()

	list, listErr := database.Sessions(t.Context(), asked)
	if listErr != nil {
		t.Fatal(listErr.Display())
	}

	keys := make([]string, 0, len(list.Items))
	for _, session := range list.Items {
		keys = append(keys, session.ID)
	}

	return keys, list.NextPage
}
