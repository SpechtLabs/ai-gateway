package upstream

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
)

// era returns which revision the server speaks. It asks the way the
// specification tells clients to: the request without a session first, and
// `initialize` if the server doesn't know that.
// https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http
func (client *Client) era(ctx context.Context, user string) (Facts, humane.Error) {
	client.mutex.Lock()
	facts, fresh := client.facts, client.clock().Sub(client.known) < factsLifetime && !client.known.IsZero()
	client.mutex.Unlock()

	if fresh {
		return facts, nil
	}

	facts, askErr := client.discover(ctx, user)
	if askErr != nil {
		return Facts{}, askErr
	}

	client.mutex.Lock()
	client.facts, client.known = facts, client.clock()
	client.mutex.Unlock()

	return facts, nil
}

// discover asks the server what it supports. Anything but a list with the
// modern revision in it means an older server.
func (client *Client) discover(ctx context.Context, user string) (Facts, humane.Error) {
	header := http.Header{}
	header.Set(rpc.HeaderVersion, rpc.Stateless)
	header.Set(rpc.HeaderMethod, rpc.MethodDiscover)

	answer, sendErr := client.post(ctx, setupTimeout, discoverRequest(client.agent), header, user)
	if sendErr != nil {
		return Facts{}, sendErr
	}

	message, _ := read(answer)

	var result struct {
		Versions     []string                   `json:"supportedVersions"`
		Capabilities json.RawMessage            `json:"capabilities"`
		Instructions string                     `json:"instructions"`
		Meta         map[string]json.RawMessage `json:"_meta"`
	}

	_ = json.Unmarshal(message.Result, &result)

	if !slices.Contains(result.Versions, rpc.Stateless) {
		return Facts{}, nil
	}

	return Facts{
		Modern: true, Version: rpc.Stateless, Capabilities: result.Capabilities,
		ServerInfo: result.Meta[rpc.MetaServerInfo], Instructions: result.Instructions,
	}, nil
}

// open returns the owner's session with an older server, and starts one if
// there is none. The input is what the owner's client can show a person,
// which the server learns when the session starts.
func (client *Client) open(ctx context.Context, owner, user string, input rpc.Input) (*session, humane.Error) {
	now := client.clock()

	client.mutex.Lock()
	opened := client.sessions[owner]

	if opened != nil && now.Sub(opened.used) < sessionLifetime {
		opened.used = now
		stale := client.shared != nil && now.Sub(opened.extended) >= sessionLifetime/4

		if stale {
			opened.extended = now
		}

		client.mutex.Unlock()

		if stale {
			// A session in use stays where the other replicas find it.
			_ = client.shared.Extend(ctx, client.sharedKey(owner), sessionLifetime)
		}

		return opened, nil
	}

	client.mutex.Unlock()

	// Another replica may have opened one for this client already.
	opened = client.load(ctx, owner)

	if opened == nil {
		started, startErr := client.initialize(ctx, user, input)
		if startErr != nil {
			return nil, startErr
		}

		opened = client.share(ctx, owner, user, started)
	}

	opened.used, opened.extended = now, now

	client.mutex.Lock()
	client.evict(now)
	client.sessions[owner] = opened
	client.mutex.Unlock()

	return opened, nil
}

// forget drops a session the server no longer knows, unless another
// request has replaced it already.
func (client *Client) forget(owner string, gone *session) {
	client.mutex.Lock()
	defer client.mutex.Unlock()

	if client.sessions[owner] == gone {
		delete(client.sessions, owner)
	}
}

// evict makes room: sessions nobody used for a while go first, and all of
// them if that isn't enough. A dropped session only costs a handshake.
// The caller holds the mutex.
func (client *Client) evict(now time.Time) {
	if len(client.sessions) < maxSessions {
		return
	}

	for owner, opened := range client.sessions {
		if now.Sub(opened.used) >= sessionLifetime {
			delete(client.sessions, owner)
		}
	}

	if len(client.sessions) >= maxSessions {
		clear(client.sessions)
	}
}

// initialize runs the handshake of the older revisions.
func (client *Client) initialize(ctx context.Context, user string, input rpc.Input) (*session, humane.Error) {
	answer, sendErr := client.post(ctx, setupTimeout, initializeRequest(client.agent, input), http.Header{}, user)
	if sendErr != nil {
		return nil, sendErr
	}

	message, status := read(answer)

	var result struct {
		Version      string          `json:"protocolVersion"`
		Capabilities json.RawMessage `json:"capabilities"`
		ServerInfo   json.RawMessage `json:"serverInfo"`
		Instructions string          `json:"instructions"`
	}

	if decodeErr := json.Unmarshal(message.Result, &result); decodeErr != nil || !rpc.IsLegacy(result.Version) {
		return nil, client.unusable(status)
	}

	opened := &session{id: answer.Header.Get(rpc.HeaderSession), facts: Facts{
		Version: result.Version, Capabilities: result.Capabilities, ServerInfo: result.ServerInfo, Instructions: result.Instructions,
	}}

	// The server may only be used after this notification.
	ready, readyErr := client.post(ctx, setupTimeout, []byte(`{"jsonrpc":"2.0","method":"`+rpc.MethodInitialized+`"}`), legacyHeader(opened), user)
	if readyErr != nil {
		return nil, readyErr
	}

	_ = ready.Body.Close()

	return opened, nil
}

// unusable describes a server that answered neither way of starting.
func (client *Client) unusable(status int) humane.Error {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return humane.New("The MCP server "+client.name+" refused the gateway's sign-in.",
			"Ask an administrator to check `mcp.servers."+client.name+".auth` and its credential.")
	}

	return humane.New("The MCP server "+client.name+" didn't answer as an MCP server does.",
		"Ask an administrator to check `mcp.servers."+client.name+".url`: it has to be the server's MCP address, which often ends in `/mcp`.")
}

// read returns the response in a short answer, which the protocol allows
// to be JSON or a stream of events, and closes it.
func read(answer *http.Response) (rpc.Message, int) {
	defer func() { _ = answer.Body.Close() }()

	content, _ := io.ReadAll(io.LimitReader(answer.Body, maxSetupBody))

	return rpc.Last(content), answer.StatusCode
}
