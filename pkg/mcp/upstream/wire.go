package upstream

import (
	"encoding/json"
	"maps"
	"net/http"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
)

// noCapabilities is what the gateway declares for a client of the other
// era. A server may then ask for nothing in the middle of a call, which the
// gateway couldn't carry across yet.
const noCapabilities = `{}`

type implementation struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// discoverRequest is the gateway's own question about the revision.
func discoverRequest(version string) []byte {
	params := rpc.SetMeta(nil, map[string]json.RawMessage{
		rpc.MetaVersion:      quoted(rpc.Stateless),
		rpc.MetaClientInfo:   clientInfo(version),
		rpc.MetaCapabilities: json.RawMessage(noCapabilities),
	})

	return request(json.RawMessage(`"aigw-discover"`), rpc.MethodDiscover, params)
}

// initializeRequest opens a session with an older server, for a client
// that can show the given input.
func initializeRequest(version string, input rpc.Input) []byte {
	// The three values always encode.
	params, _ := json.Marshal(map[string]json.RawMessage{
		"protocolVersion": quoted(rpc.Latest),
		"capabilities":    input.Capabilities(),
		"clientInfo":      clientInfo(version),
	})

	return request(json.RawMessage(`"aigw-initialize"`), rpc.MethodInitialize, params)
}

func clientInfo(version string) json.RawMessage {
	encoded, _ := json.Marshal(implementation{Name: "aigw", Version: version})

	return encoded
}

func quoted(text string) json.RawMessage {
	encoded, _ := json.Marshal(text)

	return encoded
}

func request(id json.RawMessage, method string, params json.RawMessage) []byte {
	encoded, _ := json.Marshal(rpc.Message{Version: "2.0", ID: id, Method: method, Params: params})

	return encoded
}

// modernBody is what a server of the revision without sessions gets. A
// modern client's bytes pass as they are. An older client's message gets
// the revision and the capabilities that its handshake would have carried.
func modernBody(call Call) []byte {
	if call.Modern {
		return call.Body
	}

	message := call.Message
	message.Params = rpc.SetMeta(message.Params, map[string]json.RawMessage{
		rpc.MetaVersion:      quoted(rpc.Stateless),
		rpc.MetaCapabilities: call.Input.Capabilities(),
	})

	encoded, _ := json.Marshal(message)

	return encoded
}

// modernHeader repeats in headers what the body says, as the revision
// requires.
func modernHeader(call Call) http.Header {
	header := http.Header{}
	header.Set(rpc.HeaderVersion, rpc.Stateless)

	if call.Message.Method != "" {
		header.Set(rpc.HeaderMethod, call.Message.Method)
	}

	if name := rpc.Name(call.Message); name != "" {
		header.Set(rpc.HeaderName, name)
	}

	maps.Copy(header, call.Params)

	return header
}

// legacyHeader names the session and the revision agreed on in it.
func legacyHeader(opened *session) http.Header {
	header := http.Header{}
	header.Set(rpc.HeaderVersion, opened.facts.Version)

	if opened.id != "" {
		header.Set(rpc.HeaderSession, opened.id)
	}

	return header
}
