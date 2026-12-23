package adminapi

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/session"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// open and changing are written out here, so that a new route with the wrong
// role fails the test.
func expected(pattern string) (forUser, forViewer bool) {
	open := []string{
		"GET /api/v1/me", "GET /api/v1/budgets/me", "GET /api/v1/models", "GET /api/v1/connect", "GET /api/v1/usage/events",
		"GET /api/v1/usage/summary", "GET /api/v1/sessions", "GET /api/v1/sessions/{id}", "GET /api/v1/filter/properties",
		"GET /api/v1/usage/events/{id}/decision", "GET /api/v1/refusals", "GET /api/v1/mcp/calls",
		// A person's own sign-ins at MCP servers are theirs to change.
		"GET /api/v1/mcp/servers", "POST /api/v1/mcp/servers/{server}/connection", "DELETE /api/v1/mcp/servers/{server}/connection",
		// A program asks a person, and the person answers and sees what
		// they allowed. Removing somebody else's is for admins, which
		// TestTheProgramsAPersonAllowed checks.
		"GET /api/v1/mcp/authorizations/{id}", "POST /api/v1/mcp/authorizations/{id}", "GET /api/v1/mcp/clients", "DELETE /api/v1/mcp/clients/{id}",
		// Its handler refuses everybody who is no reader of content, which
		// TestStoredContent checks.
		"GET /api/v1/usage/events/{id}/content",
	}

	forUser = slices.Contains(open, pattern)

	return forUser, forUser || strings.HasPrefix(pattern, "GET ")
}

func target(route route) (method, path string) {
	method, path, _ = strings.Cut(route.pattern, " ")

	return method, strings.Replace(path, "{id}", "entra:user-1", 1)
}

func TestPermissions(t *testing.T) {
	t.Parallel()

	for _, route := range newWorld().handler.routes() {
		forUser, forViewer := expected(route.pattern)
		method, path := target(route)

		for caller, allowed := range map[string]bool{"user-1": forUser, "viewer-1": forViewer, "admin-1": true, "admin-blocked": forUser, "viewer-blocked": forUser} {
			t.Run(caller+" "+route.pattern, func(t *testing.T) {
				t.Parallel()

				test := newWorld()
				test.state.blocked = map[string]string{"entra:admin-blocked": "left", "entra:viewer-blocked": "left"}

				status, body := send(t, test.handler, caller, method, path, "{}", nil)
				if (status != http.StatusForbidden) != allowed || status == http.StatusUnauthorized {
					t.Errorf("status = %d, allowed = %t: %s", status, allowed, body)
				}

				if !allowed && (test.state.changes != 0 || len(test.stored.Recorded()) != 0) {
					t.Error("something changed")
				}
			})
		}

		if status, _ := send(t, newWorld().handler, "", method, path, "{}", nil); status != http.StatusUnauthorized {
			t.Errorf("%s without a login = %d", route.pattern, status)
		}
	}
}

func TestCSRF(t *testing.T) {
	t.Parallel()

	for _, route := range newWorld().handler.routes() {
		if !route.changes {
			continue
		}

		method, path := target(route)
		cases := []struct {
			name           string
			cookie, header string
			refused        bool
		}{
			{name: "cookie alone", cookie: "1", refused: true},
			{name: "cookie with another value", cookie: "1", header: "true", refused: true},
			{name: "cookie with the header", cookie: "1", header: "1"},
			{name: "token alone"},
		}

		for _, tc := range cases {
			t.Run(route.pattern+" "+tc.name, func(t *testing.T) {
				t.Parallel()

				status, body := send(t, newWorld().handler, "admin-1", method, path, "{}", func(header http.Header) {
					header.Set("X-Test-Cookie", tc.cookie)
					header.Set("X-Aigw-Csrf", tc.header)
				})
				if (status == http.StatusForbidden) != tc.refused {
					t.Errorf("status = %d: %s", status, body)
				}
			})
		}
	}
}

// brokenCallers can't check anybody.
type brokenCallers struct{ problem humane.Error }

func (callers brokenCallers) Authenticate(*http.Request) (session.Caller, humane.Error) {
	return session.Caller{}, callers.problem
}

func TestIssuerAway(t *testing.T) {
	t.Parallel()

	test := newWorld()
	test.handler.callers = brokenCallers{problem: humane.Wrap(identity.ErrIssuerUnreachable, "The sign-in service can't be reached.", "Try again.")}

	if status, body := send(t, test.handler, "", http.MethodGet, "/api/v1/me", "", nil); status != http.StatusServiceUnavailable {
		t.Errorf("status = %d: %s", status, body)
	}
}

// People must not find others with any parameter. This runs on the real
// store, because the limit has to survive its SQL.
func TestOwnUsageOnly(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t)
	test := newWorld()
	test.handler.store = database

	event := func(stream, user, conversation string) state.Charged {
		return state.Charged{ID: stream, Event: state.Event{
			RequestID: "req-" + user, StartedAt: noon, User: "entra:" + user, UserName: user, Session: conversation, Model: "opus",
			Status: 200, Cost: cost.Micros(len(user)), Kind: state.KindFinal,
		}}
	}
	if ingestErr := database.Ingest(t.Context(), []state.Charged{event("1-0", "user-1", "shared"), event("2-0", "user-2", "shared"), event("3-0", "user-2", "other")}); ingestErr != nil {
		t.Fatal(ingestErr.Display())
	}

	paths := []string{
		"/api/v1/usage/events", "/api/v1/usage/events?q=user+%3D%3D+%22user-2%22", "/api/v1/usage/events?order=desc&cursor=99", "/api/v1/usage/events?scope=all",
		"/api/v1/usage/summary?groupBy=user", "/api/v1/usage/summary?groupBy=user&q=user+%3D%3D+%22user-2%22", "/api/v1/usage/summary?groupBy=day,user,session",
		"/api/v1/sessions", "/api/v1/sessions?q=session+%3D%3D+%22other%22", "/api/v1/sessions?sort=cost", "/api/v1/sessions/shared", "/api/v1/sessions/other", "/api/v1/sessions/shared?user=entra:user-2",
	}

	for _, path := range paths {
		status, body := send(t, test.handler, "user-1", http.MethodGet, path, "", nil)
		if strings.Contains(body, "user-2") && !strings.Contains(body, "message") {
			t.Errorf("%s shows somebody else: %s", path, body)
		}

		if status != http.StatusOK && status != http.StatusNotFound {
			t.Errorf("%s = %d: %s", path, status, body)
		}
	}

	if status, _ := send(t, test.handler, "user-1", http.MethodGet, "/api/v1/usage/events?user=entra:user-2", "", nil); status != http.StatusForbidden {
		t.Errorf("asking for somebody else = %d", status)
	}

	var list v1alpha1.UsageEventList

	_, body := send(t, test.handler, "viewer-1", http.MethodGet, "/api/v1/usage/events", "", nil)
	decodeInto(t, body, &list)

	if len(list.Items) != 2 {
		t.Errorf("a viewer sees %s", body)
	}

	_, body = send(t, test.handler, "viewer-1", http.MethodGet, "/api/v1/usage/events?scope=me", "", nil)
	decodeInto(t, body, &list)

	if len(list.Items) != 0 {
		t.Errorf("a viewer's own usage = %s", body)
	}
}

func TestHeaders(t *testing.T) {
	t.Parallel()

	ui := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte("page " + request.URL.Path))
	})
	test := newWorld(WithWebUI(ui), WithSignIn(http.NotFoundHandler()))

	for path, want := range map[string]int{"/api/v1/me": 200, "/api/v1/nothing": 404, "/api/v2/me": 404} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("X-Test-User", "user-1")
		test.handler.ServeHTTP(recorder, request)

		header := recorder.Header()
		if recorder.Code != want || header.Get("Cache-Control") != "no-store" || header.Get("X-Content-Type-Options") != "nosniff" ||
			header.Get("Content-Type") != "application/json" || header.Get("Content-Security-Policy") == "" {
			t.Errorf("%s = %d with %v", path, recorder.Code, header)
		}
	}

	// The UI lives under its prefix and sees paths without it.
	if status, body := send(t, test.handler, "", http.MethodGet, "/ui/sessions", "", nil); status != 200 || body != "page /sessions" {
		t.Errorf("the web UI answers %d %s", status, body)
	}

	recorder := httptest.NewRecorder()
	test.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))

	if recorder.Code != http.StatusFound || recorder.Header().Get("Location") != UIPath {
		t.Errorf("the root answers %d to %q", recorder.Code, recorder.Header().Get("Location"))
	}

	// Behind a proxy that takes a path away, the browser has to get it back.
	below := newWorld(WithWebUI(ui), WithPrefix("/aigw"))

	for _, path := range []string{"/", "/ui"} {
		answer := httptest.NewRecorder()
		below.handler.ServeHTTP(answer, httptest.NewRequest(http.MethodGet, path, nil))

		if answer.Code != http.StatusFound || answer.Header().Get("Location") != "/aigw/ui/" {
			t.Errorf("%s below a path answers %d to %q", path, answer.Code, answer.Header().Get("Location"))
		}
	}

	// Nothing else falls through to the UI, so that a proxy can send the rest
	// of the address to the inference API.
	if status, _ := send(t, test.handler, "", http.MethodGet, "/v1/models", "", nil); status != http.StatusNotFound {
		t.Errorf("/v1/models answers %d on the admin role", status)
	}
}
