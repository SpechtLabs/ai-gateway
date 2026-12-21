// Package client recognizes the program behind a request from its headers.
// The headers are claims of the client, so nothing may depend on them for
// access.
package client

import (
	"net/http"
	"regexp"
	"slices"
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

	// Agent is the subagent within the session. It is empty for the main
	// agent.
	Agent string

	// AgentName is what the program calls the subagent or its kind, such as
	// Codex's `review` and `/root/tests`. Most programs send none.
	AgentName string

	// AgentParent is the subagent that started this one. It is empty for a
	// subagent of the main agent, and where the program doesn't say.
	AgentParent string
}

// Codex is the name of all variants of Codex.
const Codex = "codex"

// Names returns the programs the gateway knows by name. Every other name
// is whatever a user agent says, so only these may become the value of a
// metric's label.
func Names() []string {
	return []string{"claude-code", Codex, "kilo", "opencode", "pi", "zed"}
}

// renamed maps how a program spells itself in its user agent, in lower
// case, to its name here.
func renamed(name string) string {
	switch name {
	case "claude-cli":
		return "claude-code"
	case "kilo-code":
		return "kilo"
	default:
		return name
	}
}

// Detect reads the client from the headers.
func Detect(header http.Header) Info {
	name, version := program(header.Get("User-Agent"))

	tool, toolVersion := setup(header)
	talk := conversationOf(header)

	return Info{
		Entrypoint: limit(entrypoint(header)), SetupTool: limit(tool), SetupVersion: limit(toolVersion),
		Name:    limit(name),
		Version: limit(version),
		Session: limit(talk.session), Agent: label(talk.agent), AgentName: label(talk.name), AgentParent: label(talk.parent),
	}
}

// program reads the name and the version from a user agent. Names are in
// lower case, so that a rule about a client matches however the client
// spells itself, and everything that starts with `codex` is Codex: the CLI
// calls itself `codex_cli_rs`, the desktop app `Codex Desktop`.
func program(agent string) (string, string) {
	if strings.HasPrefix(strings.ToLower(agent), Codex) {
		_, rest, _ := strings.Cut(agent, "/")
		version, _, _ := strings.Cut(rest, " ")

		return Codex, version
	}

	product, _, _ := strings.Cut(agent, " ")
	name, version, _ := strings.Cut(product, "/")

	// OpenCode writes `opencode/latest/2.6.4/cli`: its channel, then the
	// version, then how it was started.
	if parts := strings.Split(version, "/"); len(parts) > 1 {
		version = parts[1]
	}

	return renamed(strings.ToLower(name)), version
}

// released matches a tag such as `acme-2026.11.0`. A build that is no
// release has more after the numbers, as in `acme-2026.11.0-dev` and
// `acme-2026.11.0+a1b2c3`, which stays part of the version.
var released = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_]*)-([0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.+-]{1,64})?)$`)

// The limits of tags: how many a request may carry, and how long one is.
const (
	maxTags      = 8
	maxTagLength = 64
)

// tagged matches a tag that is safe to store and to show.
var tagged = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/=@-]*$`)

// Tags reads the tags a client put on its request, from `X-Aigw-Tags` and
// from LiteLLM's `X-Litellm-Tags`, each a list with commas. A tag that is
// too long or has other characters than letters, digits and `._:/=@-` is
// left out, and so is everything after the eighth. Tags are claims of the
// client, like everything else in this package.
func Tags(header http.Header) []string {
	var tags []string

	sent := append(header.Values("X-Aigw-Tags"), header.Values("X-Litellm-Tags")...)

	for tag := range strings.SplitSeq(strings.Join(sent, ","), ",") {
		tag = strings.TrimSpace(tag)
		if len(tag) > maxTagLength || !tagged.MatchString(tag) || slices.Contains(tags, tag) {
			continue
		}

		if tags = append(tags, tag); len(tags) == maxTags {
			return tags
		}
	}

	return tags
}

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

// label bounds what names an agent. It ends up in a lane of the web UI, so
// it is cut like every value, and left out when it has anything but
// printable ASCII characters: the IDs and names programs send have nothing
// else, and a header may hold more.
func label(value string) string {
	for _, char := range []byte(value) {
		if char < ' ' || char > '~' {
			return ""
		}
	}

	return limit(value)
}

func limit(value string) string {
	return value[:min(len(value), maxLength)]
}
