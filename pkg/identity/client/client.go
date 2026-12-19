// Package client recognizes the program behind a request from its headers.
// The headers are claims of the client, so nothing may depend on them for
// access.
package client

import (
	"net/http"
	"regexp"
	"strings"
)

// maxLength bounds values that end up in logs and events.
const maxLength = 128

// Info describes the program behind a request.
type Info struct {
	// Name is the program, such as `claude-code`.
	Name string

	// Version is empty when unknown.
	Version string

	// Entrypoint is how the program was started, such as `cli`.
	Entrypoint string

	// SetupTool is what configured the program, and SetupVersion its
	// version. The tool sets the header `X-Aigw-Setup: name/version`.
	SetupTool, SetupVersion string

	// Session groups the requests of one conversation. It is empty when the
	// client doesn't send one.
	Session string

	// Agent is the subagent within the session.
	Agent string
}

// codex is the name of all variants of Codex.
const codex = "codex"

// Detect reads the client from the headers.
func Detect(header http.Header) Info {
	product, _, _ := strings.Cut(header.Get("User-Agent"), " ")
	name, version, _ := strings.Cut(product, "/")

	known := map[string]string{"claude-cli": "claude-code", "codex_cli_rs": codex, "codex_exec": codex, "codex_vscode": codex, "codex-tui": codex}
	if short, isKnown := known[name]; isKnown {
		name = short
	}

	tool, toolVersion := setup(header)

	return Info{
		Entrypoint: limit(entrypoint(header)), SetupTool: limit(tool), SetupVersion: limit(toolVersion),
		Name:    limit(name),
		Version: limit(version),
		// Codex doesn't document its headers. These names come from its
		// source and may change (S5).
		Session: limit(first(header, "X-Claude-Code-Session-Id", "Session-Id", "Session_id", "Thread-Id", "Conversation_id")),
		Agent:   limit(first(header, "X-Claude-Code-Agent-Id", "X-Codex-Agent-Id")),
	}
}

// released matches a tag such as `acme-2026.11.0`.
var released = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_]*)-([0-9]+\.[0-9]+\.[0-9]+)$`)

// setup reads the tool that configured the client and its version from
// `X-Aigw-Setup: name/version`. Tools written for LiteLLM send a tag such as
// `name-1.2.3` in `X-Litellm-Tags` instead, which counts as well, so that
// they work unchanged.
func setup(header http.Header) (string, string) {
	if tool, version, found := strings.Cut(header.Get("X-Aigw-Setup"), "/"); found || tool != "" {
		return tool, version
	}

	for _, values := range header.Values("X-Litellm-Tags") {
		for tag := range strings.SplitSeq(values, ",") {
			if parts := released.FindStringSubmatch(strings.TrimSpace(tag)); parts != nil {
				return parts[1], parts[2]
			}
		}
	}

	return "", ""
}

// entrypoint reads Claude Code's `claude-cli/2.1.0 (external, cli)`, or the
// name Codex gives itself.
func entrypoint(header http.Header) string {
	_, comment, hasComment := strings.Cut(header.Get("User-Agent"), "(external, ")
	if hasComment {
		comment, _, _ = strings.Cut(comment, ")")
		comment, _, _ = strings.Cut(comment, ",")

		return comment
	}

	return header.Get("Originator")
}

func first(header http.Header, names ...string) string {
	for _, name := range names {
		if value := header.Get(name); value != "" {
			return value
		}
	}

	return ""
}

func limit(value string) string {
	return value[:min(len(value), maxLength)]
}
