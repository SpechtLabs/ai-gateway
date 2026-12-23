package registry_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
	identitymocks "github.com/spechtlabs/ai-gateway/pkg/identity/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/registry"
)

const gateway = "https://aigw.example.com"

type entry struct {
	Server struct {
		Schema      string `json:"$schema"`
		Name        string `json:"name"`
		Title       string `json:"title"`
		Description string `json:"description"`
		Version     string `json:"version"`
		Remotes     []struct {
			Type    string `json:"type"`
			URL     string `json:"url"`
			Headers []struct {
				Name     string `json:"name"`
				Required bool   `json:"isRequired"`
				Secret   bool   `json:"isSecret"`
			} `json:"headers"`
		} `json:"remotes"`
	} `json:"server"`
	Meta map[string]struct {
		Status   string `json:"status"`
		IsLatest bool   `json:"isLatest"`
	} `json:"_meta"`
}

type page struct {
	Servers  []entry `json:"servers"`
	Metadata struct {
		NextCursor string `json:"nextCursor"`
		Count      int    `json:"count"`
	} `json:"metadata"`
	Error string `json:"error"`
}

func served(servers []registry.Server, address string, options ...registry.Option) *http.ServeMux {
	verifier := &identitymocks.Verifier{Principals: map[string]identity.Principal{
		"eva": {ID: "mock:eva", Groups: []string{"staff"}},
		"ben": {ID: "mock:ben"},
	}}

	// Only staff may use the wiki.
	allows := func(principal identity.Principal, key string) bool {
		return key != "wiki" || principal.InAny([]string{"staff"})
	}

	mux := http.NewServeMux()
	registry.New(address, servers, verifier, allows, options...).Register(mux)

	return mux
}

func threeServers() []registry.Server {
	return []registry.Server{
		{Key: "wiki", Title: "Wiki", Description: "The company's pages."},
		{Key: "docs", Title: "Docs", Description: "Product documentation.", Public: true},
		{Key: "github"},
	}
}

func get(t *testing.T, mux *http.ServeMux, target, token string) (*httptest.ResponseRecorder, page) {
	t.Helper()

	request := httptest.NewRequest(http.MethodGet, target, http.NoBody)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)

	var got page
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &got); decodeErr != nil {
		t.Fatalf("%s answered %d %s, which is no JSON", target, recorder.Code, recorder.Body)
	}

	return recorder, got
}

func names(got page) []string {
	listed := make([]string, 0, len(got.Servers))
	for _, item := range got.Servers {
		listed = append(listed, item.Server.Name)
	}

	return listed
}

func TestWhoSeesWhichServers(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		token      string
		anonymous  bool
		blocked    bool
		wantStatus int
		want       string
	}{
		{name: "somebody who may use all of them", token: "eva", wantStatus: http.StatusOK, want: "com.example.aigw/docs com.example.aigw/github com.example.aigw/wiki"},
		{name: "somebody who may not use the wiki", token: "ben", wantStatus: http.StatusOK, want: "com.example.aigw/docs com.example.aigw/github"},
		{name: "nobody without a sign-in", wantStatus: http.StatusUnauthorized},
		{name: "a token nobody issued", token: "made-up", wantStatus: http.StatusUnauthorized},
		{name: "somebody who is blocked", token: "eva", blocked: true, wantStatus: http.StatusForbidden},
		{name: "the public ones where the registry is open", anonymous: true, wantStatus: http.StatusOK, want: "com.example.aigw/docs"},
		{name: "their own where it is open and they signed in", token: "ben", anonymous: true, wantStatus: http.StatusOK, want: "com.example.aigw/docs com.example.aigw/github"},
		{name: "a bad token doesn't fall back to the public ones", token: "made-up", anonymous: true, wantStatus: http.StatusUnauthorized},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			blocked := map[string]string{}
			if tc.blocked {
				blocked["mock:eva"] = "left"
			}

			mux := served(threeServers(), gateway, registry.WithAnonymous(tc.anonymous), registry.WithBlocked(func() map[string]string { return blocked }))

			answer, got := get(t, mux, "/v0.1/servers", tc.token)
			if answer.Code != tc.wantStatus || strings.Join(names(got), " ") != tc.want {
				t.Fatalf("got %d with %v, want %d with %q", answer.Code, names(got), tc.wantStatus, tc.want)
			}

			if tc.wantStatus != http.StatusOK && (got.Error == "" || strings.Contains(answer.Body.String(), "wiki")) {
				t.Errorf("a refusal says %s, want a reason and no server", answer.Body)
			}

			if answer.Header().Get("Access-Control-Allow-Origin") != "*" || !strings.Contains(answer.Header().Get("Cache-Control"), "no-store") {
				t.Errorf("got the headers %v, want any origin and no caching", answer.Header())
			}
		})
	}
}

func TestAnEntry(t *testing.T) {
	t.Parallel()

	long := registry.Server{Key: "long", Title: strings.Repeat("ä", 150), Description: "Two\nlines and  spaces. " + strings.Repeat("x", 200)}

	_, got := get(t, served(append(threeServers(), long), gateway, registry.WithHeader(true)), "/v0.1/servers?search=AIGW/", "eva")
	if got.Metadata.Count != 4 {
		t.Fatalf("got %d servers, want 4", got.Metadata.Count)
	}

	docs, github, cut := got.Servers[0].Server, got.Servers[1].Server, got.Servers[2].Server

	if docs.Name != "com.example.aigw/docs" || docs.Title != "Docs" || docs.Description != "Product documentation." || docs.Version != registry.Version || !strings.Contains(docs.Schema, "2025-12-11") {
		t.Errorf("got %+v", docs)
	}

	if len(docs.Remotes) != 1 || docs.Remotes[0].Type != "streamable-http" || docs.Remotes[0].URL != gateway+"/mcp/docs" {
		t.Errorf("got the remotes %+v, want the server's address at the gateway", docs.Remotes)
	}

	if headers := docs.Remotes[0].Headers; len(headers) != 1 || headers[0].Name != "Authorization" || !headers[0].Required || !headers[0].Secret {
		t.Errorf("got the headers %+v, want a secret Authorization header", headers)
	}

	if meta := got.Servers[0].Meta["io.modelcontextprotocol.registry/official"]; meta.Status != "active" || !meta.IsLatest {
		t.Errorf("got the registry's facts %+v, want an active latest version", got.Servers[0].Meta)
	}

	// The schema wants a description, and at most 100 characters of each.
	if github.Description == "" || github.Title != "" {
		t.Errorf("a server without texts got %+v", github)
	}

	if len([]rune(cut.Title)) != 100 || len([]rune(cut.Description)) != 100 || strings.ContainsAny(cut.Description, "\n") || strings.Contains(cut.Description, "  ") {
		t.Errorf("long texts became %q and %q", cut.Title, cut.Description)
	}

	// Where programs sign in by themselves, the server's own answer says how.
	_, plain := get(t, served(threeServers(), gateway), "/v0.1/servers", "eva")
	if len(plain.Servers[0].Server.Remotes[0].Headers) != 0 {
		t.Errorf("got the headers %+v, want none", plain.Servers[0].Server.Remotes[0].Headers)
	}
}

func TestPagesAndFilters(t *testing.T) {
	t.Parallel()

	many := make([]registry.Server, 0, 7)
	for index := range 7 {
		many = append(many, registry.Server{Key: fmt.Sprintf("s%d", index), Title: fmt.Sprintf("Server %d", index)})
	}

	mux := served(many, gateway)

	var seen []string

	for target := "/v0.1/servers?limit=3"; target != ""; {
		_, got := get(t, mux, target, "eva")
		seen = append(seen, names(got)...)

		if len(got.Servers) > 3 || got.Metadata.Count != len(got.Servers) {
			t.Fatalf("a page has %d servers and says %d", len(got.Servers), got.Metadata.Count)
		}

		target = ""
		if got.Metadata.NextCursor != "" {
			target = "/v0.1/servers?limit=3&cursor=" + got.Metadata.NextCursor
		}
	}

	if len(seen) != 7 || seen[0] != "com.example.aigw/s0" || seen[6] != "com.example.aigw/s6" {
		t.Errorf("the pages hold %v, want all seven once and in order", seen)
	}

	for target, want := range map[string]int{
		"/v0.1/servers?search=server+4": 1, "/v0.1/servers?search=nothing": 0, "/v0.1/servers?version=latest": 7,
		"/v0.1/servers?version=1.0.0": 7, "/v0.1/servers?version=9.9.9": 0, "/v0.1/servers?limit=1000": 7, "/v0.1/servers?limit=x&cursor=%%%": 7,
	} {
		if _, got := get(t, mux, target, "eva"); len(got.Servers) != want || got.Servers == nil {
			t.Errorf("%s gives %d servers, want %d and a list", target, len(got.Servers), want)
		}
	}
}

func TestOneServer(t *testing.T) {
	t.Parallel()

	mux := served(threeServers(), gateway)

	cases := []struct {
		target     string
		token      string
		wantStatus int
	}{
		{target: "/v0.1/servers/com.example.aigw%2Fdocs/versions/latest", token: "ben", wantStatus: http.StatusOK},
		{target: "/v0.1/servers/com.example.aigw%2Fdocs/versions/1.0.0", token: "ben", wantStatus: http.StatusOK},
		{target: "/v0.1/servers/com.example.aigw/docs/versions/latest", token: "ben", wantStatus: http.StatusOK},
		{target: "/v0.1/servers/com.example.aigw%2Fdocs/versions/2.0.0", token: "ben", wantStatus: http.StatusNotFound},
		{target: "/v0.1/servers/com.example.aigw%2Fnothing/versions/latest", token: "ben", wantStatus: http.StatusNotFound},
		// A server somebody may not use looks like one that doesn't exist.
		{target: "/v0.1/servers/com.example.aigw%2Fwiki/versions/latest", token: "ben", wantStatus: http.StatusNotFound},
		{target: "/v0.1/servers/com.example.aigw%2Fwiki/versions/latest", token: "eva", wantStatus: http.StatusOK},
		{target: "/v0.1/servers/com.example.aigw%2Fdocs/versions/latest", wantStatus: http.StatusUnauthorized},
	}

	for _, tc := range cases {
		request := httptest.NewRequest(http.MethodGet, tc.target, http.NoBody)
		if tc.token != "" {
			request.Header.Set("Authorization", "Bearer "+tc.token)
		}

		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, request)

		var got entry

		_ = json.Unmarshal(recorder.Body.Bytes(), &got)

		if recorder.Code != tc.wantStatus || (tc.wantStatus == http.StatusOK) != (got.Server.Name != "") {
			t.Errorf("%s as %q: %d %s, want %d", tc.target, tc.token, recorder.Code, recorder.Body, tc.wantStatus)
		}
	}

	_, versions := get(t, mux, "/v0.1/servers/com.example.aigw%2Fdocs/versions", "ben")
	if len(versions.Servers) != 1 || versions.Servers[0].Server.Version != registry.Version {
		t.Errorf("got the versions %+v, want the one", versions.Servers)
	}

	preflight := httptest.NewRecorder()
	mux.ServeHTTP(preflight, httptest.NewRequest(http.MethodOptions, "/v0.1/servers/com.example.aigw%2Fdocs/versions/latest", http.NoBody))

	if preflight.Code != http.StatusNoContent || preflight.Header().Get("Access-Control-Allow-Headers") != "Authorization, Content-Type" || preflight.Header().Get("Access-Control-Allow-Methods") != "GET, OPTIONS" {
		t.Errorf("a preflight got %d %v", preflight.Code, preflight.Header())
	}
}

func TestTheNameOfAGateway(t *testing.T) {
	t.Parallel()

	for address, want := range map[string]string{
		"https://aigw.example.com":       "com.example.aigw",
		"https://AIGW.Example.com:8443/": "com.example.aigw",
		"http://localhost:8080":          "localhost",
		"http://127.0.0.1:8080":          "127.0.0.1",
		"http://[::1]:8080":              "--1",
	} {
		if got := registry.Namespace(address); got != want {
			t.Errorf("Namespace(%q) = %q, want %q", address, got, want)
		}
	}

	// Without an address in the configuration, the one the request came to counts.
	_, got := get(t, served(threeServers(), ""), "/v0.1/servers", "eva")
	if got.Servers[0].Server.Name != "com.example/docs" || got.Servers[0].Server.Remotes[0].URL != "http://example.com/mcp/docs" {
		t.Errorf("got %+v, want the name and address of the host of the request", got.Servers[0].Server)
	}
}
