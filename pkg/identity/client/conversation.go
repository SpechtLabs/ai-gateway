package client

import (
	"encoding/json"
	"net/http"
)

// conversation is where a request belongs: the session, and the subagent in
// it.
type conversation struct {
	session, agent, name, parent string
}

// conversationOf reads the session and the subagent from the headers. No
// program documents these headers. testdata holds what each one sent on the
// wire, and the tests read those files, so a new version of a program is
// checked by capturing it again.
//
// Programs tell a subagent apart in three ways:
//
//   - Claude Code keeps the session and adds `X-Claude-Code-Agent-Id`.
//   - Codex keeps `Session-Id` and gives each agent a thread: `Thread-Id` is
//     the agent, `X-Codex-Parent-Thread-Id` the thread that started it, and
//     `X-Openai-Subagent` its kind.
//   - OpenCode and Kilo give the subagent a session of its own and name the
//     session that started it in `X-Parent-Session-Id`. The gateway keeps
//     such a request in the session of the parent, as its subagent.
func conversationOf(header http.Header) conversation {
	if agent := header.Get("X-Claude-Code-Agent-Id"); agent != "" {
		return conversation{session: sessionOf(header), agent: agent}
	}

	if header.Get("X-Codex-Parent-Thread-Id") != "" || header.Get("X-Openai-Subagent") != "" {
		return codexAgent(header)
	}

	if parent := first(header, "X-Opencode-Parent-Session-Id", "X-Parent-Session-Id"); parent != "" {
		return childSession(header, parent)
	}

	return conversation{session: sessionOf(header)}
}

// sessionOf reads the session of a request that comes from no subagent.
//
// Codex doesn't document its headers. These names come from its source and
// from what it sent, and older versions spelled them with an underscore.
// OpenCode and Kilo send `X-Session-Id`. Pi sends nothing but
// `X-Session-Affinity` with a Messages request, so that header is the last
// one asked.
func sessionOf(header http.Header) string {
	return first(header, "X-Claude-Code-Session-Id", "Session-Id", "Session_id", "Thread-Id", "Conversation_id",
		"X-Opencode-Session-Id", "X-Session-Id", "X-Litellm-Session-Id", "X-Session-Affinity")
}

// collabSpawn is how Codex marks an agent that another agent started with
// `spawn_agent`. Such an agent has a name of its own.
const collabSpawn = "collab_spawn"

// codexAgent reads a request of a Codex subagent: one that an agent
// started, or a review.
func codexAgent(header http.Header) conversation {
	session := first(header, "Session-Id", "Session_id")
	thread, parent := header.Get("Thread-Id"), header.Get("X-Codex-Parent-Thread-Id")

	if session == "" {
		// Without a session the thread that started this one stands for it.
		session = parent
	}

	found := conversation{session: session, name: header.Get("X-Openai-Subagent")}

	if thread != session {
		found.agent = thread
	}

	// The thread of the main agent is the session.
	if parent != session {
		found.parent = parent
	}

	if found.name == collabSpawn || found.name == "" {
		if name := codexAgentName(header); name != "" {
			found.name = name
		}
	}

	return found
}

// codexAgentName reads the name Codex gave an agent, such as `/root/tests`,
// from the JSON in `X-Codex-Turn-Metadata`.
func codexAgentName(header http.Header) string {
	var metadata struct {
		AgentName string `json:"agent_name"`
	}

	if decodeErr := json.Unmarshal([]byte(header.Get("X-Codex-Turn-Metadata")), &metadata); decodeErr != nil {
		return ""
	}

	return metadata.AgentName
}

// childSession reads a request of an OpenCode or Kilo subagent, which has a
// session of its own. OpenCode names the session of the main agent in
// `X-Opencode-Session`, and repeats it in `X-Session-Id`. Kilo names only
// the session that started this one, so a subagent of a subagent lands in
// the session of the subagent above it.
func childSession(header http.Header, parent string) conversation {
	own := first(header, "X-Opencode-Session-Id", "X-Session-Id")
	root := header.Get("X-Opencode-Session")

	if root == "" || root == own {
		return conversation{session: parent, agent: own}
	}

	found := conversation{session: root, agent: own}
	if parent != root {
		found.parent = parent
	}

	return found
}
