package adminapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

func TestRefusals(t *testing.T) {
	t.Parallel()

	refused := map[string]state.Denial{
		"own": {
			RequestID: "own", At: noon.Add(-time.Hour), User: "entra:user-1", Endpoint: "/v1/messages", RequestedModel: "best", Model: "fable", Status: 429, Error: "budget_exhausted", More: 40,
			Trace: state.Trace{Refused: state.Reason{Code: state.ReasonRefusedBudget, Name: "weekly", Used: 40_000_000, Limit: 40_000_000}},
		},
		"other": {
			RequestID: "other", At: noon.Add(-2 * time.Hour), User: "entra:someone-else", RequestedModel: "fable", Model: "fable", Status: 403, Error: "model_not_allowed", More: 2,
			Trace: state.Trace{Refused: state.Reason{Code: state.ReasonRefusedAccess, Name: "fable"}},
		},
	}

	cases := []struct {
		name, caller, query string
		wantStatus          int
		wantIDs             []string
		wantNotListed       int64
		// wantUser is the person the store is asked for.
		wantUser string
	}{
		{name: "a person gets their own", caller: "user-1", wantStatus: http.StatusOK, wantIDs: []string{"own"}, wantNotListed: 40, wantUser: "entra:user-1"},
		{name: "a person may name themselves", caller: "user-1", query: "?user=entra:user-1", wantStatus: http.StatusOK, wantIDs: []string{"own"}, wantNotListed: 40, wantUser: "entra:user-1"},
		{name: "a person may not name somebody else", caller: "user-1", query: "?user=entra:someone-else", wantStatus: http.StatusForbidden},
		{name: "a viewer gets everybody's", caller: "viewer-1", wantStatus: http.StatusOK, wantIDs: []string{"other", "own"}, wantNotListed: 42},
		{name: "an admin gets one person's", caller: "admin-1", query: "?user=entra:someone-else", wantStatus: http.StatusOK, wantIDs: []string{"other"}, wantNotListed: 2, wantUser: "entra:someone-else"},
		{name: "a time that is none", caller: "user-1", query: "?from=yesterday", wantStatus: http.StatusBadRequest},
		{name: "an end before the start", caller: "user-1", query: "?from=2026-05-04T10:00:00Z&to=2026-05-04T09:00:00Z", wantStatus: http.StatusBadRequest},
		{name: "nobody signed in", wantStatus: http.StatusUnauthorized},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			test := newWorld()
			test.stored.Refused = refused

			status, body := send(t, test.handler, tc.caller, http.MethodGet, "/api/v1/refusals"+tc.query, "", nil)
			if status != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", status, tc.wantStatus, body)
			}

			if status != http.StatusOK {
				return
			}

			var list v1alpha1.RefusedRequestList

			decodeInto(t, body, &list)

			listed := make([]string, 0, len(list.Items))
			for _, item := range list.Items {
				listed = append(listed, item.RequestID)
			}

			if len(listed) != len(tc.wantIDs) || list.NotListed != tc.wantNotListed || test.stored.AskedDenials.User != tc.wantUser {
				t.Fatalf("listed %v with %d more for %q, want %v with %d for %q", listed, list.NotListed, test.stored.AskedDenials.User, tc.wantIDs, tc.wantNotListed, tc.wantUser)
			}

			if own := list.Items[len(list.Items)-1]; tc.wantIDs[len(tc.wantIDs)-1] == "own" &&
				(own.Reason.Code != "refused_budget" || own.Reason.Sentence != `The budget "weekly" is used up: $40.00 of $40.00.` || own.Status != 429 || own.Error != "budget_exhausted" || own.More != 40 || own.RequestedModel != "best" || !own.At.Equal(noon.Add(-time.Hour))) {
				t.Errorf("the entry = %+v", own)
			}
		})
	}
}

// TestRefusalsPassTheRange checks that the time and the page reach the
// store as they were asked for.
func TestRefusalsPassTheRange(t *testing.T) {
	t.Parallel()

	test := newWorld()

	status, body := send(t, test.handler, "admin-1", http.MethodGet, "/api/v1/refusals?from=2026-05-04T09:00:00Z&to=2026-05-04T10:00:00Z&page=next", "", nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d: %s", status, body)
	}

	asked := test.stored.AskedDenials
	if !asked.From.Equal(time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)) || !asked.To.Equal(time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)) || asked.Page != "next" || asked.User != "" {
		t.Errorf("the store was asked for %+v", asked)
	}
}
