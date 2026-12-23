package registry

const (
	// schema is the `server.json` schema the entries follow.
	schema = "https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json"

	// official is the key the registry API keeps its own facts about an
	// entry under. Clients read the status and `isLatest` from it.
	official = "io.modelcontextprotocol.registry/official"
)

// detail is a `server.json`.
type detail struct {
	Schema      string   `json:"$schema"`
	Name        string   `json:"name"`
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description"`
	Version     string   `json:"version"`
	Remotes     []remote `json:"remotes"`
}

// remote is where a client reaches the server.
type remote struct {
	Type    string  `json:"type"`
	URL     string  `json:"url"`
	Headers []input `json:"headers,omitempty"`
}

// input is a value the client has to get from the person.
type input struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"isRequired,omitempty"`
	Secret      bool   `json:"isSecret,omitempty"`
}

// entry is a server with what the registry says about it.
type entry struct {
	Server detail          `json:"server"`
	Meta   map[string]fact `json:"_meta"`
}

// fact is the registry's own knowledge of an entry.
type fact struct {
	Status   string `json:"status"`
	IsLatest bool   `json:"isLatest"`
}

// page is one page of the list.
type page struct {
	Servers  []entry `json:"servers"`
	Metadata struct {
		NextCursor string `json:"nextCursor,omitempty"`
		Count      int    `json:"count"`
	} `json:"metadata"`
}

type problem struct {
	Error string `json:"error"`
}

func entryOf(server listed) entry {
	return entry{Server: server.detail, Meta: map[string]fact{official: {Status: "active", IsLatest: true}}}
}
