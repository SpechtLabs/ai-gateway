package setup

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Server is an MCP server the person may use through the gateway.
type Server struct {
	// Key names the server at the gateway, as in `/mcp/github`.
	Key string

	// URL is the address a program connects to: a whole one, or a path
	// below the gateway's address.
	URL string
}

// Tooled is a Client whose program can run a command for the sign-in at an
// MCP server, so the token renews by itself. It gets an entry for each of
// the Plan's Servers. A program that can only send a header it has in its
// file or its environment gets none, because no file gets a token.
type Tooled interface {
	Client

	// ToolFile returns the Client for the file the program keeps its MCP
	// servers in, where that is another file than the one of Path. Nil
	// means the same file: Apply writes the entries, and Remove takes
	// them out.
	ToolFile() Client
}

// Files lists the Clients for the files of one program: the program itself,
// and for a Tooled one whose MCP servers are in a file of their own, the
// Client for that file. Machine takes each of them.
func Files(client Client) []Client {
	files := []Client{client}

	if tooled, has := client.(Tooled); has && tooled.ToolFile() != nil {
		files = append(files, tooled.ToolFile())
	}

	return files
}

const (
	// serverPrefix starts the name of every MCP server entry this package
	// writes, as in `aigw-github`. It keeps them apart from the person's.
	serverPrefix = provider + "-"

	// headersArguments is what `aigw` is run with to print the headers of
	// the sign-in as a JSON object.
	headersArguments = " mcp headers"
)

// serverKey is a key this package makes a name of. The gateway allows
// less; the programs allow letters, digits, `-` and `_` in a name.
var serverKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`) //nolint:gochecknoglobals // A compiled pattern, never changed.

// entry is one MCP server as a program's file names it.
type entry struct {
	name    string
	address string
}

// tools says what a run does about the MCP servers: the entries to write,
// the names of those an earlier run wrote for servers that are gone, and
// the names for the Record. A plan that doesn't know the servers leaves
// everything as the last run recorded it.
func (plan Plan) tools(before Record) ([]entry, []string, []string) {
	if !plan.ServersKnown {
		return nil, nil, slices.Clone(before.Servers)
	}

	var (
		wanted []entry
		names  []string
	)

	for _, server := range plan.Servers {
		name := serverPrefix + server.Key
		if !serverKey.MatchString(server.Key) || server.URL == "" || slices.Contains(names, name) {
			continue
		}

		wanted = append(wanted, entry{name: name, address: plan.address(server)})
		names = append(names, name)
	}

	var gone []string

	for _, earlier := range before.Servers {
		if !slices.Contains(names, earlier) {
			gone = append(gone, earlier)
		}
	}

	return wanted, gone, names
}

// address is where a program reaches a server.
func (plan Plan) address(server Server) string {
	if strings.Contains(server.URL, "://") {
		return server.URL
	}

	return strings.TrimSuffix(plan.Gateway, "/") + "/" + strings.TrimPrefix(server.URL, "/")
}

// headersHelper is the command line a program runs for the headers.
func headersHelper(program string) string {
	return quote(program) + headersArguments
}

// ownHelper reports whether a command line runs `aigw mcp headers`.
func ownHelper(command string) bool {
	program, isHelper := strings.CutSuffix(command, headersArguments)

	return isHelper && filepath.Base(strings.Trim(program, `'"`)) == setupTool
}

// ownServers names the entries in a list of a JSON file that are the
// gateway's beyond doubt: those the Record names, and those with the
// prefix whose member has the value this package writes there.
func ownServers(file *JSONFile, before Record, list []string, member string, mine func(value string) bool) []string {
	names := slices.Clone(before.Servers)

	for _, name := range file.Keys(list...) {
		value, isSet := file.String(append(slices.Clone(list), name, member)...)
		if isSet && strings.HasPrefix(name, serverPrefix) && mine(value) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}

	return names
}
