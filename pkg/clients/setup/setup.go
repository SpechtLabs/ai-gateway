// Package setup writes the gateway into the configuration files of coding
// agents, such as `~/.claude/settings.json` of Claude Code and
// `~/.codex/config.toml` of Codex.
//
// It only writes what a program can't discover: the gateway's address, how
// to get a token, and for a program that doesn't ask the gateway, the
// models. Everything else in a file stays as it is, byte for byte. No file
// gets a token: a program runs `aigw token`, or it is a Starter, which
// reads the token from the variable `aigw run` sets.
//
//	setup.go       the Client interface, the Plan, the Record, the list
//	files.go       Machine: reads, locks, backs up and replaces the files
//	jsonfile.go    JSONFile: edits JSON where it stands, comments included
//	tomlfile.go    TOMLFile: edits TOML line by line
//	diff.go        shows what a run changes
//	entries.go     Starter, and the model lists of the programs below
//	servers.go     Tooled, and the MCP servers of the programs below
//	claudecode.go  Claude Code
//	claudemcp.go   the file Claude Code keeps its MCP servers in
//	codex.go       Codex
//	opencode.go    OpenCode
//	kilocode.go    Kilo Code
//	pi.go          Pi
//	zed.go         Zed
//
// The format of each program comes from its public documentation, which
// the comment on its type names. Don't guess a format: a program that
// can't be read up on stays out.
//
// # Adding a program
//
// A program is one type that implements Client, in a file of its own, plus
// one line in the list of Clients. Nothing else knows the programs by name:
// `aigw setup`, `aigw status`, their help, their messages and their shell
// completion read the list.
//
//   - Path says which file to edit.
//
//   - Apply merges a Plan into the content of that file and returns a Record
//     of what it wrote and what it replaced. The next run gets the Record
//     back, which is how an entry for a model that is gone leaves the file
//     again.
//
//   - Remove takes out what the Record names, puts back what the Record
//     says was replaced, and touches nothing else. A setting that Apply
//     took out without writing one in its place, such as the key for
//     another gateway, is in Replaced under a name that Values lacks; the
//     person is told once, and Remove puts it back too.
//
//   - Apply also makes the program send SetupHeader with every request, with
//     the value `plan.header()`, in the place the program has for a header
//     of the person's choosing. TestEveryClient holds it to that.
//
//   - Check returns Findings about things Apply leaves alone: a Problem
//     keeps the program from using the gateway, such as a variable in the
//     person's shell that the program prefers, and a Note is worth knowing
//     while everything works.
//
//   - A program that can run a command for the headers of an MCP server, or
//     share the gateway's sign-in with one, implements Tooled as well: Apply
//     writes an entry for each of the Plan's Servers, records their names,
//     and takes out those of the last run that are gone. `plan.tools` says
//     which. A program that keeps its MCP servers in another file returns
//     a Client for that file from ToolFile.
//
// Apply and Remove get and return bytes and never touch the disk. Use
// JSONFile or TOMLFile for the edit: they keep comments, the order of the
// keys, the indentation and the line ends, which decoding and encoding the
// file again would lose.
//
// Reading, links, permissions, the lock against a second run, the copy of
// the file as it was, the atomic write and the Records are the job of
// Machine, for every program alike. A new program therefore needs no test
// of files. TestEveryClient holds every listed program to the contract
// above without being told about it; the cases that are the program's own
// are rows in the tables of client_test.go.
package setup

import (
	"slices"
	"strings"
	"time"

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

	// Servers are the MCP servers the person may use. A Tooled program
	// gets an entry for each, named `aigw-` and the server's key, which
	// runs `aigw mcp headers` for the sign-in.
	Servers []Server

	// ServersKnown says that the gateway was asked for Servers. Without
	// it, as in a preview for a person who hasn't signed in, the entries
	// of the last run stay as they are. With it and no Servers, they
	// leave.
	ServersKnown bool

	// Version is the version of `aigw` that writes the file. The programs
	// send it with every request, in the header SetupHeader, so that an
	// operator's policy can ask for a setup that is new enough. Without a
	// version no header is written.
	Version string
}

// Model is a model the person may use.
type Model struct {
	// Name is what to send as `model`.
	Name string

	// Label is what people see.
	Label string

	// Description is one sentence.
	Description string

	// Context is how many tokens a conversation may hold, and Output how
	// many one answer may have. Zero means the gateway doesn't say.
	Context, Output int64

	// API is the API that suits the model best. A program that speaks
	// several uses this one for the model, so that the gateway doesn't
	// have to translate. Empty means the gateway doesn't say, and the
	// model is used through chat completions.
	API API

	// Vision, PDF, Tools and Reasoning say whether the model reads images,
	// reads PDF files, calls tools and thinks before it answers. Nil means
	// the gateway doesn't say, and a program keeps its own assumption. What
	// a run writes for them goes into the Values of the Record, so that the
	// next run can tell its own line, which follows the gateway, from one
	// a person corrected, which stays.
	Vision, PDF, Tools, Reasoning *bool
}

// API is one of the APIs a program can use a model through.
type API string

// The APIs.
const (
	// APIMessages is Anthropic's Messages API, at `/v1/messages`.
	APIMessages API = "messages"

	// APIResponses is OpenAI's Responses API, at `/v1/responses`.
	APIResponses API = "responses"

	// APIChat is OpenAI's chat completions API, at `/v1/chat/completions`.
	// The gateway translates it for every model.
	APIChat API = "chat"
)

// Able reads one ability from what the gateway lists for a model.
func Able(abilities map[string]bool, name string) *bool {
	able, known := abilities[name]
	if !known {
		return nil
	}

	return &able
}

// Native picks the API for a model from the formats the gateway lists for
// it, the best first: the first one the programs can be told to speak.
// Formats they can't speak mean chat completions, and no formats at all
// mean that the gateway doesn't say.
func Native(formats []string) API {
	for _, format := range formats {
		switch API(format) {
		case APIMessages, APIResponses, APIChat:
			return API(format)
		}
	}

	if len(formats) > 0 {
		return APIChat
	}

	return ""
}

// Record is what one run wrote into a file, for the next run and for Remove.
type Record struct {
	// Models are the names of the model entries the run wrote.
	Models []string `json:"models,omitempty"`

	// Servers are the names of the MCP server entries the run wrote.
	Servers []string `json:"servers,omitempty"`

	// Values are the settings the run wrote, by a name the client chooses.
	// Remove takes a setting out only while it still has this value, so a
	// value the person changed afterwards stays.
	Values map[string]string `json:"values,omitempty"`

	// Replaced are the settings the gateway took the place of, by the same
	// names, as they were written. Remove puts them back.
	Replaced map[string]string `json:"replaced,omitempty"`

	// Created is set by Machine when the file didn't exist before the first
	// run, so that Remove can take an empty file away again.
	Created bool `json:"created,omitempty"`

	// Version is set by Machine to the Plan's version the run wrote. A file
	// that differs from a newer Plan in nothing but this is up to date.
	Version string `json:"version,omitempty"`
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

	// Remove takes out what the Record names and puts back what it says was
	// replaced. Everything else stays. Without a Record, because the state
	// file is lost, it takes out what is the gateway's beyond doubt.
	Remove(existing []byte, before Record) ([]byte, humane.Error)

	// Check returns a Finding for each thing that Apply left alone and that a
	// person should know, with what to do about it. written is the file
	// after Apply. Most programs have none.
	Check(written []byte, plan Plan, lookup Lookup) []Finding
}

// Severity says how much a Finding matters.
type Severity string

// The severities of a Finding.
const (
	// Problem keeps the program from using the gateway although its file is
	// right. `aigw status` fails on it.
	Problem Severity = "problem"

	// Note is worth knowing and breaks nothing: the program works with the
	// gateway, perhaps with a step more.
	Note Severity = "note"
)

// Finding is one thing a Client noticed outside of what it writes.
type Finding struct {
	// Severity is problem or note.
	Severity Severity `json:"severity"`

	// Text says what is the matter and what to do, in full sentences.
	Text string `json:"text"`
}

// Lookup reads a variable of the environment.
type Lookup func(name string) (string, bool)

// Clients lists the programs in the order they are set up.
func Clients() []Client {
	return []Client{ClaudeCode{}, Codex{}, OpenCode{}, KiloCode{}, Pi{}, Zed{}}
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

// Listed names the programs in one sentence part, such as "Claude Code,
// Codex and Zed".
func Listed() string {
	titles := Titles()
	if len(titles) < 2 {
		return strings.Join(titles, "")
	}

	return strings.Join(titles[:len(titles)-1], ", ") + " and " + titles[len(titles)-1]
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

// TokenLifetime is the same time for callers: how long Claude Code and
// Codex keep what `aigw token` printed. It has to stay below the time a
// token from `aigw token` is good for at least.
const TokenLifetime = tokenLifetime * time.Millisecond
