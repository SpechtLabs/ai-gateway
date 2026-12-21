package web_test

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/spechtlabs/ai-gateway/web"
)

const inlineScript = `self.__next_f.push([1,"a > b"])`

func export() fstest.MapFS {
	page := func(text string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte(`<html><script src="/_next/static/chunks/a.js" async=""></script>` + text + `</html>`)}
	}

	return fstest.MapFS{
		"index.html":               page(`overview<script id="_R_">` + inlineScript + `</script>`),
		"404.html":                 page("not found"),
		"sessions.html":            page("sessions"),
		"sessions/view.html":       page("session"),
		"sessions.txt":             {Data: []byte("payload")},
		".gitkeep":                 {},
		"_next/static/chunks/a.js": {Data: []byte(strings.Repeat("let a;", 1000))},
	}
}

func TestHandlerRoutes(t *testing.T) {
	cases := []struct {
		name, method, path string
		wantStatus         int
		wantType           string
		wantCache          string
		wantBody           string
	}{
		{name: "root", path: "/", wantStatus: 200, wantType: "text/html", wantCache: "no-cache", wantBody: "overview"},
		{name: "page", path: "/sessions", wantStatus: 200, wantType: "text/html", wantCache: "no-cache", wantBody: "sessions"},
		{name: "page with slash", path: "/sessions/", wantStatus: 200, wantType: "text/html", wantCache: "no-cache", wantBody: "sessions"},
		{name: "nested page with a query", path: "/sessions/view?id=a%2Fb", wantStatus: 200, wantType: "text/html", wantCache: "no-cache", wantBody: "session<"},
		{name: "payload", path: "/sessions.txt?_rsc=1", wantStatus: 200, wantType: "text/plain", wantCache: "no-cache", wantBody: "payload"},
		{name: "hashed file", path: "/_next/static/chunks/a.js", wantStatus: 200, wantType: "text/javascript", wantCache: "immutable", wantBody: "let a;"},
		{name: "missing hashed file", path: "/_next/static/chunks/old.js", wantStatus: 404, wantType: "text/plain", wantCache: "no-store", wantBody: "no such file"},
		{name: "unknown page", path: "/nope", wantStatus: 404, wantType: "text/html", wantCache: "no-cache", wantBody: "not found"},
		{name: "marker file", path: "/.gitkeep", wantStatus: 404, wantType: "text/html", wantCache: "no-cache", wantBody: "not found"},
		{name: "climbing out", path: "/../../sessions", wantStatus: 200, wantType: "text/html", wantCache: "no-cache", wantBody: "sessions"},
		{name: "post", method: http.MethodPost, path: "/", wantStatus: 405, wantType: "text/plain", wantBody: "GET and HEAD"},
		{name: "head", method: http.MethodHead, path: "/", wantStatus: 200, wantType: "text/html", wantCache: "no-cache"},
	}

	handler := web.NewHandler(web.WithFiles(export()))
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.path, nil))

			if recorder.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tc.wantStatus)
			}
			if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, tc.wantType) {
				t.Errorf("Content-Type = %q, want %q", got, tc.wantType)
			}
			if got := recorder.Header().Get("Cache-Control"); !strings.Contains(got, tc.wantCache) {
				t.Errorf("Cache-Control = %q, want %q", got, tc.wantCache)
			}
			if got := recorder.Body.String(); !strings.Contains(got, tc.wantBody) {
				t.Errorf("body = %q, want it to contain %q", got, tc.wantBody)
			}
			if recorder.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Error("X-Content-Type-Options is missing")
			}
		})
	}
}

func TestHandlerPolicy(t *testing.T) {
	sum := sha256.Sum256([]byte(inlineScript))
	hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"

	cases := []struct {
		name, path string
		wantHash   bool
	}{
		{name: "page with an inline script", path: "/", wantHash: true},
		{name: "page without one", path: "/sessions", wantHash: false},
	}

	handler := web.NewHandler(web.WithFiles(export()))
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, tc.path, nil))

			policy := recorder.Header().Get("Content-Security-Policy")
			if strings.Contains(policy, hash) != tc.wantHash {
				t.Errorf("policy = %q, want hash %s: %t", policy, hash, tc.wantHash)
			}
			for _, forbidden := range []string{"unsafe-inline", "unsafe-eval", "http:", "https:", "*"} {
				if strings.Contains(policy, forbidden) {
					t.Errorf("policy = %q contains %q", policy, forbidden)
				}
			}
			if !strings.Contains(policy, "default-src 'none'") || !strings.Contains(policy, "frame-ancestors 'none'") {
				t.Errorf("policy = %q is not strict", policy)
			}
		})
	}
}

func TestHandlerCompression(t *testing.T) {
	cases := []struct {
		name, accept string
		wantGzip     bool
	}{
		{name: "browser", accept: "br, gzip;q=0.8", wantGzip: true},
		{name: "refused", accept: "gzip; q=0", wantGzip: false},
		{name: "none", accept: "", wantGzip: false},
	}

	handler := web.NewHandler(web.WithFiles(export()))
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/_next/static/chunks/a.js", nil)
			request.Header.Set("Accept-Encoding", tc.accept)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)

			if got := recorder.Header().Get("Content-Encoding") == "gzip"; got != tc.wantGzip {
				t.Fatalf("gzip = %t, want %t", got, tc.wantGzip)
			}

			var body io.Reader = recorder.Body
			if tc.wantGzip {
				reader, gzipErr := gzip.NewReader(recorder.Body)
				if gzipErr != nil {
					t.Fatal(gzipErr)
				}
				body = reader
			}
			content, readErr := io.ReadAll(body)
			if readErr != nil || len(content) != 6000 {
				t.Errorf("got %d bytes, %v, want 6000", len(content), readErr)
			}

			// The same copy must not be sent twice.
			request.Header.Set("If-None-Match", recorder.Header().Get("ETag"))
			again := httptest.NewRecorder()
			handler.ServeHTTP(again, request)
			if again.Code != http.StatusNotModified {
				t.Errorf("second status = %d, want 304", again.Code)
			}
		})
	}
}

func TestHandlerWithoutUI(t *testing.T) {
	handler := web.NewHandler(web.WithFiles(fstest.MapFS{".gitkeep": {}}))
	if handler.Built() {
		t.Error("Built() = true for an empty export")
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/sessions", nil))
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), "mise run web:build") {
		t.Errorf("got %d %q, want 503 and how to build the UI", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

// The embedded export is either missing or complete.
func TestEmbeddedExport(t *testing.T) {
	handler := web.NewHandler()
	if !handler.Built() {
		t.Skip("the web UI isn't built")
	}

	for _, page := range []string{"/", "/sessions", "/sessions/view", "/search", "/admin/usage", "/admin/users/view"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, page, nil))
		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Header().Get("Content-Security-Policy"), "'sha256-") {
			t.Errorf("%s: status %d, policy %q", page, recorder.Code, recorder.Header().Get("Content-Security-Policy"))
		}
	}
}

// The export holds a marker where the path in front of the UI goes. The
// policy has to know the scripts as they are sent.
func TestHandlerPrefix(t *testing.T) {
	const marker = "/aigw-path-in-front-of-the-web-ui-goes-here"

	files := fstest.MapFS{
		"index.html":               {Data: []byte(`<html><script src="` + marker + `/ui/_next/static/chunks/a.js"></script><script>go("` + marker + `/ui")</script></html>`)},
		"_next/static/chunks/a.js": {Data: []byte(`path.slice("` + marker + `/ui".length)`)},
	}

	for prefix, want := range map[string]string{"": "/ui", "/aigw": "/aigw/ui", "/a/b/": "/a/b/ui"} {
		handler := web.NewHandler(web.WithFiles(files), web.WithPrefix(prefix))

		page, script := httptest.NewRecorder(), httptest.NewRecorder()
		handler.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/", nil))
		handler.ServeHTTP(script, httptest.NewRequest(http.MethodGet, "/_next/static/chunks/a.js", nil))

		if body := page.Body.String(); !strings.Contains(body, `src="`+want+`/_next/static/chunks/a.js"`) || strings.Contains(body, marker) {
			t.Errorf("%q: page = %s", prefix, body)
		}
		if body := script.Body.String(); body != `path.slice("`+want+`".length)` {
			t.Errorf("%q: script = %s", prefix, body)
		}

		sum := sha256.Sum256([]byte(`go("` + want + `")`))
		if policy := page.Header().Get("Content-Security-Policy"); !strings.Contains(policy, base64.StdEncoding.EncodeToString(sum[:])) {
			t.Errorf("%q: the policy %q refuses the page's own script", prefix, policy)
		}
	}
}
