// Package web serves the gateway's web UI from the binary.
//
//	embed.go    the files that `mise run web:build` exports into out/
//	handler.go  serves them with caching and security headers
//	asset.go    prepares one file: content type, hash, compression, policy
//
// The rest of the directory is the Next.js project. See README.md.
package web

import "embed"

// exported is empty apart from a marker file when the UI wasn't built. The
// marker is in Git, so the package compiles in a fresh clone.
//
//go:embed all:out
var exported embed.FS
