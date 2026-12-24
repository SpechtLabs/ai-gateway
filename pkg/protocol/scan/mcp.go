package scan

import (
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

// MCPServer is an MCP server a request shows.
type MCPServer struct {
	// Name is what the client calls the server.
	Name string

	// URL is set when the request asks the provider to connect to the
	// server itself, and is where.
	URL string

	// Remote is true for a server the provider connects to, also when
	// the request names no address for it: the provider then reaches
	// one of its own connectors.
	Remote bool
}

const (
	// maxMCPServers bounds how many servers of one request are noted.
	maxMCPServers = 64

	mcpPrefix = "mcp_"
)

// MCPServers returns the MCP servers behind the tools of a request, each
// name once and in sorted order.
//
// Clients put the server's name into the names of its tools: Claude Code
// and Codex as `mcp__<server>__<tool>`, Cursor, VS Code and Gemini CLI as
// `mcp_<server>_<tool>`. With one underscore the name ends at the next
// one, so a server `my_notes` shows as `my`. A client that adds no `mcp`
// in front, as OpenCode does, shows nothing.
//
// Tools of the type `mcp` are servers the provider connects to, as the
// Responses API has them. Others are passed in as remote: the Messages API
// lists them beside the tools.
func MCPServers(tools []gjson.Result, remote ...gjson.Result) []MCPServer {
	var found []MCPServer

	for _, tool := range tools {
		if len(found) >= maxMCPServers {
			break
		}

		found = add(found, serverOf(tool))
	}

	for _, server := range remote {
		if len(found) < maxMCPServers {
			found = add(found, MCPServer{Name: server.Get("name").String(), URL: server.Get("url").String(), Remote: true})
		}
	}

	slices.SortFunc(found, func(left, right MCPServer) int {
		return strings.Compare(left.Name+"\x00"+left.URL, right.Name+"\x00"+right.URL)
	})

	return found
}

// serverOf returns the server behind one tool, or an empty one. It reads
// the tool's fields in their order and stops at its name, which clients
// write first: the description and the schema behind it are most of a
// request, and are not looked at.
func serverOf(tool gjson.Result) MCPServer {
	var (
		server MCPServer
		remote bool
	)

	tool.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "name":
			server.Name = serverIn(value.Str)

			return false
		case "function":
			server.Name = serverIn(value.Get("name").Str)

			return false
		case "type":
			remote = value.Str == "mcp"

			return remote || value.Str == "function" || value.Str == "custom"
		case "server_label":
			server.Name = value.Str
		case "server_url":
			server.URL = value.Str
		}

		return true
	})

	if !remote && server.URL != "" {
		return MCPServer{}
	}

	server.Remote = remote

	return server
}

// add notes a server once.
func add(found []MCPServer, server MCPServer) []MCPServer {
	if (server.Name == "" && server.URL == "" && !server.Remote) || slices.Contains(found, server) {
		return found
	}

	return append(found, server)
}

// serverIn returns the server in the name of a tool, or nothing.
func serverIn(tool string) string {
	rest, isMCP := strings.CutPrefix(tool, mcpPrefix)
	if !isMCP {
		return ""
	}

	if long, isLong := strings.CutPrefix(rest, "_"); isLong {
		server, _, _ := strings.Cut(long, "__")

		return server
	}

	server, _, _ := strings.Cut(rest, "_")

	return server
}
