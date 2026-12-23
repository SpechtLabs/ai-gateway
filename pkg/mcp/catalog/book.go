package catalog

import (
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Document is the approved definitions of every server, as the admin role
// publishes them and the replicas load them.
type Document struct {
	// Servers has the approved tools by the key of their server. A server
	// that is missing has none.
	Servers map[string][]Tool `json:"servers"`
}

// Encode returns the document's bytes. The same definitions give the same
// bytes, so the version of the document only changes when they do.
func (document Document) Encode() []byte {
	ordered := Document{Servers: make(map[string][]Tool, len(document.Servers))}

	for key, tools := range document.Servers {
		sorted := slices.Clone(tools)
		slices.SortFunc(sorted, func(left, right Tool) int { return strings.Compare(left.Name, right.Name) })
		ordered.Servers[key] = sorted
	}

	// Maps encode with their keys in order.
	encoded, _ := json.Marshal(ordered)

	return encoded
}

// Parse reads a document.
func Parse(content []byte) (Document, humane.Error) {
	var document Document
	if parseErr := json.Unmarshal(content, &document); parseErr != nil {
		return Document{}, humane.Wrap(parseErr, "The published tool definitions can't be read.", "The admin role publishes them again within a minute. Check that every role runs the same release.")
	}

	return document, nil
}

// index is one loaded document.
type index struct {
	tools  map[string][]Tool
	byName map[string]map[string]Tool
}

// Book holds the approved definitions on a replica. It is safe for
// concurrent use, and a load replaces everything at once.
type Book struct {
	current atomic.Pointer[index]
}

// NewBook returns an empty book.
func NewBook() *Book {
	return &Book{}
}

// Load replaces what the book holds. It has the shape of a snapshot.Load.
func (book *Book) Load(content []byte) humane.Error {
	document, parseErr := Parse(content)
	if parseErr != nil {
		return parseErr
	}

	loaded := &index{tools: make(map[string][]Tool, len(document.Servers)), byName: make(map[string]map[string]Tool, len(document.Servers))}

	for key, tools := range document.Servers {
		sorted := slices.Clone(tools)
		slices.SortFunc(sorted, func(left, right Tool) int { return strings.Compare(left.Name, right.Name) })

		names := make(map[string]Tool, len(sorted))
		for _, tool := range sorted {
			names[tool.Name] = tool
		}

		loaded.tools[key], loaded.byName[key] = sorted, names
	}

	book.current.Store(loaded)

	return nil
}

// Loaded reports whether the book has had a document.
func (book *Book) Loaded() bool {
	return book.current.Load() != nil
}

// Tools returns the approved tools of a server, by name. The caller must
// not change them.
func (book *Book) Tools(server string) []Tool {
	loaded := book.current.Load()
	if loaded == nil {
		return nil
	}

	return loaded.tools[server]
}

// Tool returns one approved tool.
func (book *Book) Tool(server, name string) (Tool, bool) {
	loaded := book.current.Load()
	if loaded == nil {
		return Tool{}, false
	}

	tool, approved := loaded.byName[server][name]

	return tool, approved
}
