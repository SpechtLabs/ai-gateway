// Package setup writes the gateway into the configuration files of coding
// agents, such as `~/.claude/settings.json` of Claude Code and
// `~/.codex/config.toml` of Codex.
//
// It only writes what a program can't discover: the gateway's address and
// how to get a token. Everything else in a file stays as it is.
//
// # Adding a program
//
// A program is one type that implements Client, in a file of its own, plus
// one line in the list of Clients. Nothing else knows the programs by name:
// the command, its help and its messages read the list.
//
//   - Path says which file to edit.
//   - Apply merges a Plan into the content of that file and returns a Record
//     of what it wrote. The next run gets the Record back, which is how an
//     entry for a model that is gone leaves the file again.
//   - Remove takes out what the Record names and nothing else.
//
// Apply and Remove get and return bytes and never touch the disk. Reading,
// the copy of the file as it was, the atomic write and the Records are the
// job of Machine, for every program alike. A new program therefore needs
// no test of files, only rows in the table of client_test.go.
package setup

import (
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Plan is what to write.
type Plan struct {
	// Gateway is the address for requests to models, without `/v1`.
	Gateway string

	// Program is the absolute path of `aigw`, which prints tokens.
	Program string

	// Models are the models the person may use. A program that reads the
	// gateway's list by itself ignores them, or uses them for what its own
	// discovery leaves out.
	Models []Model
}

// Model is a model the person may use.
type Model struct {
	// Name is what to send as `model`.
	Name string

	// Label is what people see.
	Label string

	// Description is one sentence.
	Description string
}

// Record is what one run wrote into a file, for the next run and for Remove.
type Record struct {
	// Models are the names of the model entries the run wrote.
	Models []string `json:"models,omitempty"`

	// Values are the settings the run wrote, by a name the client chooses.
	// Remove takes a setting out only while it still has this value, so a
	// value the person changed afterwards stays.
	Values map[string]string `json:"values,omitempty"`
}

// Client is a coding agent that `aigw setup` connects to the gateway.
type Client interface {
	// Name is what people type, as in `aigw setup codex`.
	Name() string

	// Title is the program's name in sentences.
	Title() string

	// Path returns the file to edit. lookup reads the environment, because
	// most programs let a variable move their directory.
	Path(home string, lookup Lookup) string

	// Apply merges the plan into the content of the file, which is empty
	// for a file that doesn't exist. before is the Record of the last run.
	// Applying the same plan to its own result must change nothing.
	Apply(existing []byte, plan Plan, before Record) ([]byte, Record, humane.Error)

	// Remove takes out what the Record names. Everything else stays.
	Remove(existing []byte, before Record) ([]byte, humane.Error)
}

// Lookup reads a variable of the environment.
type Lookup func(name string) (string, bool)

// Clients lists the programs in the order they are set up.
func Clients() []Client {
	return []Client{ClaudeCode{}, Codex{}}
}

// Names lists what people can type.
func Names() []string {
	names := make([]string, 0, len(Clients()))
	for _, client := range Clients() {
		names = append(names, client.Name())
	}

	return names
}

// Titles lists the programs' names for sentences.
func Titles() []string {
	titles := make([]string, 0, len(Clients()))
	for _, client := range Clients() {
		titles = append(titles, client.Title())
	}

	return titles
}

// Find returns the program with the name.
func Find(name string) (Client, bool) {
	clients := Clients()

	position := slices.IndexFunc(clients, func(client Client) bool { return client.Name() == name })
	if position < 0 {
		return nil, false
	}

	return clients[position], true
}

// tokenLifetime is how long the programs keep a token before they ask for a
// new one, in milliseconds. `aigw token` renews one that has less than a
// minute left, so a kept token never expires in use.
const tokenLifetime = 50_000
