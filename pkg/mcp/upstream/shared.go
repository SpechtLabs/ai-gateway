package upstream

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
)

// The sessions with an older server are the one place where the gateway
// keeps state for MCP. With several replicas a client's requests reach
// all of them, and a server that remembers something within a session
// has to see one session for that client, not one per replica. So the
// session a replica opens is put where the others find it, and the first
// one to put it there wins.
//
// The shared copy is the server's session ID and what it said about
// itself. The ID alone opens nothing: every request still carries the
// credential or the person's token.

// kept is the shared copy of a session.
type kept struct {
	ID           string          `json:"id"`
	Version      string          `json:"version"`
	Capabilities json.RawMessage `json:"capabilities,omitempty"`
	ServerInfo   json.RawMessage `json:"serverInfo,omitempty"`
	Instructions string          `json:"instructions,omitempty"`
}

func keptOf(opened *session) []byte {
	// Strings and JSON that was decoded before always encode.
	encoded, _ := json.Marshal(kept{
		ID: opened.id, Version: opened.facts.Version, Capabilities: opened.facts.Capabilities,
		ServerInfo: opened.facts.ServerInfo, Instructions: opened.facts.Instructions,
	})

	return encoded
}

func sessionOf(encoded []byte) *session {
	var shared kept

	if decodeErr := json.Unmarshal(encoded, &shared); decodeErr != nil || shared.ID == "" {
		return nil
	}

	return &session{id: shared.ID, facts: Facts{
		Version: shared.Version, Capabilities: shared.Capabilities, ServerInfo: shared.ServerInfo, Instructions: shared.Instructions,
	}}
}

// sharedKey is where the owner's session with this server is kept. The
// owner names a person, so the key has a digest of it.
func (client *Client) sharedKey(owner string) string {
	digest := sha256.Sum256([]byte(owner))

	return "mcp:upstream:" + client.name + ":" + hex.EncodeToString(digest[:16])
}

// load returns the session another replica opened for the owner, or nil.
// Without the shared store, and when it can't be read, there is none: the
// replica then opens its own, which is what it did before.
func (client *Client) load(ctx context.Context, owner string) *session {
	if client.shared == nil {
		return nil
	}

	encoded, takeErr := client.shared.Take(ctx, client.sharedKey(owner), false)
	if takeErr != nil || encoded == nil {
		return nil
	}

	return sessionOf(encoded)
}

// share puts a new session where the other replicas find it, and returns
// the session to use: this one, or the one another replica put there in
// the meantime. Then this one is closed again.
func (client *Client) share(ctx context.Context, owner, user string, opened *session) *session {
	// A server without session IDs has nothing to agree on.
	if client.shared == nil || opened.id == "" {
		return opened
	}

	first, putErr := client.shared.PutNew(ctx, client.sharedKey(owner), keptOf(opened), sharedLifetime)
	if putErr != nil {
		return opened
	}

	winner := sessionOf(first)
	if winner == nil || winner.id == opened.id {
		return opened
	}

	if answer, sendErr := client.do(ctx, setupTimeout, http.MethodDelete, nil, legacyHeader(opened), user); sendErr == nil {
		_ = answer.Body.Close()
	}

	return winner
}

// unshare takes a session away that the server no longer knows, unless
// another replica has put a new one there already.
func (client *Client) unshare(ctx context.Context, owner string, gone *session) {
	if client.shared == nil || gone.id == "" {
		return
	}

	key := client.sharedKey(owner)

	encoded, takeErr := client.shared.Take(ctx, key, false)
	if takeErr != nil || encoded == nil {
		return
	}

	// Only what was just read goes: another replica may put a new
	// session there at this moment.
	if current := sessionOf(encoded); current == nil || current.id == gone.id {
		_ = client.shared.Unset(ctx, key, encoded)
	}
}
