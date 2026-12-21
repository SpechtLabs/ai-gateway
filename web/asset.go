package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// hashedPrefix is where Next.js puts files whose names change with their
// content.
const hashedPrefix = "_next/static/"

// pathMarker stands in the export for the path in front of `/ui/`. Next.js
// writes paths into its files when it builds, and only a running gateway knows
// this one. web/scripts/base-path.ts has the same text.
const pathMarker = "/aigw-path-in-front-of-the-web-ui-goes-here"

// minCompressed is the size from which compression is worth the header.
const minCompressed = 1024

// asset is a file that is ready to be sent.
type asset struct {
	content      []byte
	compressed   []byte
	contentType  string
	cacheControl string
	policy       string
	etag         string
}

// contentType knows what the export contains. The table in the mime package
// depends on the machine, so it isn't used.
func contentType(name string) string {
	switch path.Ext(name) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json":
		return "application/json"
	case ".txt":
		return "text/plain; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".ico":
		return "image/x-icon"
	case ".woff2":
		return "font/woff2"
	default:
		return "application/octet-stream"
	}
}

// loadAssets reads every file once, by its path without a leading slash. A
// file that can't be read is left out, and then answers with 404. The prefix
// takes the place of the marker.
func loadAssets(files fs.FS, prefix string) map[string]*asset {
	assets := map[string]*asset{}
	_ = fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() || strings.HasPrefix(path.Base(name), ".") {
			return nil
		}

		if content, readErr := fs.ReadFile(files, name); readErr == nil {
			assets[name] = newAsset(name, bytes.ReplaceAll(content, []byte(pathMarker), []byte(prefix)))
		}

		return nil
	})

	return assets
}

func newAsset(name string, content []byte) *asset {
	sum := sha256.Sum256(content)
	file := &asset{
		content:      content,
		contentType:  contentType(name),
		cacheControl: "no-cache",
		policy:       contentSecurityPolicy(nil),
		etag:         hex.EncodeToString(sum[:16]),
	}

	if strings.HasPrefix(name, hashedPrefix) {
		file.cacheControl = "public, max-age=31536000, immutable"
	}
	if strings.HasSuffix(name, ".html") {
		file.policy = contentSecurityPolicy(inlineScriptHashes(content))
	}
	if len(content) >= minCompressed && !strings.HasPrefix(file.contentType, "font/") && !strings.HasPrefix(file.contentType, "image/png") {
		file.compressed = compress(content)
	}

	return file
}

// compress returns nothing when compression doesn't help.
func compress(content []byte) []byte {
	var buffer bytes.Buffer
	// Writing to memory can't fail, and the level is a valid constant.
	writer, _ := gzip.NewWriterLevel(&buffer, gzip.BestCompression)
	_, _ = writer.Write(content)
	_ = writer.Close()

	if buffer.Len() >= len(content) {
		return nil
	}

	return buffer.Bytes()
}

// contentSecurityPolicy allows only our own files, and the inline scripts
// with the given hashes. Nothing may load from or send to another host.
func contentSecurityPolicy(scriptHashes []string) string {
	scripts := append([]string{"script-src 'self'"}, scriptHashes...)

	return strings.Join([]string{
		"default-src 'none'",
		strings.Join(scripts, " "),
		"style-src 'self'",
		"font-src 'self'",
		"img-src 'self' data:",
		"connect-src 'self'",
		"form-action 'self'",
		"base-uri 'none'",
		"frame-ancestors 'none'",
	}, "; ")
}

// inlineScriptHashes returns a CSP source for every inline script. Next.js
// writes the data of a page into such scripts, so they differ per page. The
// export is our own build output, which is why this doesn't need a real HTML
// parser: a script always ends at the first closing tag.
func inlineScriptHashes(html []byte) []string {
	var hashes []string

	rest := html
	for {
		_, afterOpen, found := bytes.Cut(rest, []byte("<script"))
		if !found {
			break
		}
		attributes, afterTag, tagClosed := bytes.Cut(afterOpen, []byte(">"))
		script, after, scriptClosed := bytes.Cut(afterTag, []byte("</script>"))
		if !tagClosed || !scriptClosed {
			break
		}
		rest = after

		if bytes.Contains(attributes, []byte(" src=")) {
			continue
		}

		sum := sha256.Sum256(script)
		hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
		if !slices.Contains(hashes, hash) {
			hashes = append(hashes, hash)
		}
	}

	return hashes
}
