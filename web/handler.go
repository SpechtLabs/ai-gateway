package web

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// missingPage is shown when the binary was built without the UI.
const missingPage = `<!doctype html>
<html lang="en">
<meta charset="utf-8">
<title>AI gateway</title>
<h1>The web UI isn't part of this build</h1>
<p>The gateway and its API work without it.</p>
<p>To add it, run <code>mise run web:build</code> and then <code>mise run build</code>.</p>
</html>
`

// Handler serves the web UI. It answers GET and HEAD for every path that no
// other handler takes, so mount it at `/`.
type Handler struct {
	assets map[string]*asset
}

// Option configures a Handler.
type Option func(*options)

type options struct {
	files  fs.FS
	prefix string
}

// WithFiles serves another export than the embedded one.
func WithFiles(files fs.FS) Option {
	return func(settings *options) { settings.files = files }
}

// WithPrefix names the path in front of `/ui/` that people see and a proxy
// takes away, such as `/aigw`. The default is none.
func WithPrefix(prefix string) Option {
	return func(settings *options) { settings.prefix = strings.TrimSuffix(prefix, "/") }
}

// NewHandler reads and compresses the export once. Create one handler at
// startup and keep it.
func NewHandler(opts ...Option) *Handler {
	settings := &options{}
	for _, option := range opts {
		option(settings)
	}

	if settings.files == nil {
		// The embed directive guarantees the directory, so this can't fail.
		settings.files, _ = fs.Sub(exported, "out")
	}

	return &Handler{assets: loadAssets(settings.files, settings.prefix)}
}

// Built reports whether the UI is part of the binary. Log it at startup.
func (handler *Handler) Built() bool {
	return handler.assets["index.html"] != nil
}

// ServeHTTP implements http.Handler.
func (handler *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	header := writer.Header()
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "same-origin")
	header.Set("Cross-Origin-Opener-Policy", "same-origin")
	header.Set("X-Frame-Options", "DENY")

	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		header.Set("Allow", "GET, HEAD")
		http.Error(writer, "This address only answers GET and HEAD.", http.StatusMethodNotAllowed)
		return
	}

	if !handler.Built() {
		page := newAsset("missing.html", []byte(missingPage))
		page.cacheControl = "no-store"
		page.send(writer, request, http.StatusServiceUnavailable)
		return
	}

	// Cleaning removes a trailing slash and any dots.
	name := strings.TrimPrefix(path.Clean("/"+request.URL.Path), "/")
	if file := handler.find(name); file != nil {
		file.send(writer, request, http.StatusOK)
		return
	}

	// A missing script must not get a page, and nobody may remember that it
	// was missing: during a rollout another replica still has it.
	if strings.HasPrefix(name, "_next/") || handler.assets["404.html"] == nil {
		header.Set("Cache-Control", "no-store")
		http.Error(writer, "There is no such file. Reload the page.", http.StatusNotFound)
		return
	}

	handler.assets["404.html"].send(writer, request, http.StatusNotFound)
}

// find maps `/sessions/view` to the file `sessions/view.html`.
func (handler *Handler) find(name string) *asset {
	if name == "" {
		return handler.assets["index.html"]
	}
	if file := handler.assets[name]; file != nil {
		return file
	}

	return handler.assets[name+".html"]
}

func (file *asset) send(writer http.ResponseWriter, request *http.Request, status int) {
	header := writer.Header()
	header.Set("Content-Type", file.contentType)
	header.Set("Cache-Control", file.cacheControl)
	header.Set("Content-Security-Policy", file.policy)

	content, etag := file.content, file.etag
	if file.compressed != nil {
		header.Set("Vary", "Accept-Encoding")
		if acceptsGzip(request) {
			content, etag = file.compressed, file.etag+"-gzip"
			header.Set("Content-Encoding", "gzip")
		}
	}

	if status != http.StatusOK {
		writer.WriteHeader(status)
		if request.Method != http.MethodHead {
			_, _ = writer.Write(content)
		}
		return
	}

	header.Set("ETag", `"`+etag+`"`)
	// This answers If-None-Match and ranges.
	http.ServeContent(writer, request, "", time.Time{}, bytes.NewReader(content))
}

// acceptsGzip reports whether the client lists gzip without refusing it.
func acceptsGzip(request *http.Request) bool {
	for part := range strings.SplitSeq(strings.Join(request.Header.Values("Accept-Encoding"), ","), ",") {
		coding, weight, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			weight = strings.ReplaceAll(weight, " ", "")
			return weight != "q=0" && weight != "q=0.0" && weight != "q=0.00" && weight != "q=0.000"
		}
	}

	return false
}
