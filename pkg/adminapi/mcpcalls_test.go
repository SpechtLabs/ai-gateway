package adminapi

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// TestToolCalls checks who sees which calls, that the filters reach the
// store, and that an entry says what the gateway decided.
func TestToolCalls(t *testing.T) {
	t.Parallel()

	calls := []state.ToolCall{
		{ID: "refused", At: noon.Add(-time.Minute), User: "entra:user-1", Client: "claude-code", Server: "github", Tool: "delete_repo", Decision: state.CallDenied, Reason: "not_approved", Status: 200, ArgumentBytes: 40},
		{ID: "cleaned", At: noon.Add(-time.Hour), User: "entra:someone-else", Server: "github", Tool: "create_issue", Decision: state.CallRedacted, Reason: "secret_found", Secrets: []string{"github-token"}, Status: 200, DurationMillis: 310},
		{ID: "plain", At: noon.Add(-2 * time.Hour), User: "entra:user-1", Session: "s-9", Server: "docs", Tool: "search", Decision: state.CallAllowed, Status: 200, DurationMillis: 80},
	}

	cases := []struct {
		name, caller, query string
		wantStatus          int
		wantIDs             []string
		wantText            string
	}{
		{name: "a person gets their own", caller: "user-1", wantStatus: http.StatusOK, wantIDs: []string{"refused", "plain"}},
		{name: "a person may not name somebody else", caller: "user-1", query: "?user=entra:someone-else", wantStatus: http.StatusForbidden, wantText: "your own tool calls"},
		{name: "a viewer gets everybody's", caller: "viewer-1", wantStatus: http.StatusOK, wantIDs: []string{"refused", "cleaned", "plain"}},
		{name: "an admin gets one person's", caller: "admin-1", query: "?user=entra:someone-else", wantStatus: http.StatusOK, wantIDs: []string{"cleaned"}},
		{name: "one server", caller: "viewer-1", query: "?server=github", wantStatus: http.StatusOK, wantIDs: []string{"refused", "cleaned"}},
		{name: "one tool", caller: "viewer-1", query: "?server=docs&tool=search", wantStatus: http.StatusOK, wantIDs: []string{"plain"}},
		{name: "one decision", caller: "viewer-1", query: "?decision=denied", wantStatus: http.StatusOK, wantIDs: []string{"refused"}},
		{name: "one session", caller: "viewer-1", query: "?session=s-9", wantStatus: http.StatusOK, wantIDs: []string{"plain"}},
		{name: "a session of somebody else", caller: "user-2", query: "?session=s-9", wantStatus: http.StatusOK, wantIDs: []string{}},
		{name: "a decision that is none", caller: "viewer-1", query: "?decision=maybe", wantStatus: http.StatusBadRequest, wantText: "`allowed`, `flagged`, `redacted` or `denied`"},
		{name: "a time that is none", caller: "user-1", query: "?from=yesterday", wantStatus: http.StatusBadRequest},
		{name: "nobody signed in", wantStatus: http.StatusUnauthorized},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			test := newWorld()
			test.stored.ToolCalls = calls

			status, body := send(t, test.handler, tc.caller, http.MethodGet, "/api/v1/mcp/calls"+tc.query, "", nil)
			if status != tc.wantStatus || !strings.Contains(body, tc.wantText) {
				t.Fatalf("status = %d, want %d with %q: %s", status, tc.wantStatus, tc.wantText, body)
			}

			if status != http.StatusOK {
				return
			}

			var list v1alpha1.ToolCallList

			decodeInto(t, body, &list)

			listed := make([]string, 0, len(list.Items))
			for _, item := range list.Items {
				listed = append(listed, item.ID)
			}

			if !reflect.DeepEqual(listed, tc.wantIDs) {
				t.Fatalf("listed %v, want %v", listed, tc.wantIDs)
			}
		})
	}
}

// TestToolCallEntry checks that nothing of a record is lost on its way out.
func TestToolCallEntry(t *testing.T) {
	t.Parallel()

	test := newWorld()
	test.stored.ToolCalls = []state.ToolCall{{
		ID: "cleaned", At: noon, User: "entra:user-1", Client: "claude-code", ClientVersion: "2.1.0", Session: "s-1", Revision: "2025-11-25",
		Server: "github", Tool: "create_issue", Decision: state.CallRedacted, Reason: "secret_found", Rule: "tool/main.sigil:6",
		Secrets: []string{"github-token"}, Status: 200, DurationMillis: 310, ArgumentBytes: 512,
	}}

	status, body := send(t, test.handler, "user-1", http.MethodGet, "/api/v1/mcp/calls?from=2026-05-04T09:00:00Z&page=next", "", nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d: %s", status, body)
	}

	var list v1alpha1.ToolCallList

	decodeInto(t, body, &list)

	want := v1alpha1.ToolCall{
		ID: "cleaned", At: noon, User: "entra:user-1", Client: "claude-code", ClientVersion: "2.1.0", Session: "s-1", Revision: "2025-11-25",
		Server: "github", Tool: "create_issue", Decision: "redacted", Reason: "secret_found", Rule: "tool/main.sigil:6",
		Why:     "The arguments held something that looks like a secret (github-token). The gateway took it out, and the call went on without it.",
		Secrets: []string{"github-token"}, Status: 200, DurationMillis: 310, ArgumentBytes: 512,
	}
	if len(list.Items) != 1 || !reflect.DeepEqual(list.Items[0], want) {
		t.Errorf("the entry = %+v, want %+v", list.Items, want)
	}

	asked := test.stored.AskedCalls
	if asked.User != "entra:user-1" || asked.Page != "next" || !asked.From.Equal(time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("the store was asked for %+v", asked)
	}
}

func TestWhyOf(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		call state.ToolCall
		want string
	}{
		{name: "nothing objected", call: state.ToolCall{Decision: state.CallAllowed}},
		{name: "not approved", call: state.ToolCall{Decision: state.CallDenied, Reason: "not_approved"}, want: "No administrator approved this tool."},
		{name: "the rules failed", call: state.ToolCall{Decision: state.CallDenied, Reason: "evaluation_failed"}, want: "The gateway could not evaluate its rules, so it refused."},
		{
			name: "a secret that blocked", call: state.ToolCall{Decision: state.CallDenied, Reason: "high_risk", Rule: "secrets", Secrets: []string{"aws-key"}},
			want: "The arguments held something that looks like a secret (aws-key), so the call was not made.",
		},
		{
			name: "a secret that went on", call: state.ToolCall{Decision: state.CallFlagged, Reason: "secret_found", Secrets: []string{"aws-key", "github-token"}},
			want: "The arguments held something that looks like a secret (aws-key, github-token). The call went on with it.",
		},
		{
			name: "a rule that denied", call: state.ToolCall{Decision: state.CallDenied, Reason: "main_is_protected", Rule: "tool/main.sigil:12"},
			want: `The rule at tool/main.sigil:12 denied it, with the reason "main_is_protected".`,
		},
		{
			name: "a rule that noted", call: state.ToolCall{Decision: state.CallFlagged, Reason: "write_access", Rule: "tool/main.sigil:6"},
			want: `The rule at tool/main.sigil:6 noted it, with the reason "write_access".`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := whyOf(tc.call); got != tc.want {
				t.Errorf("whyOf() = %q, want %q", got, tc.want)
			}
		})
	}
}
