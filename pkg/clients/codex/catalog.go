// Package codex builds the model list that Codex reads from
// `GET /v1/models?client_version=...`.
//
// Codex replaces the models it ships with by the list of a gateway, and it
// refuses an entry without instructions. So every entry here is complete:
// one from OpenAI's own `models.json` if the operator supplied that file and
// it knows the model, and a general one otherwise.
//
// instructions.txt is `codex-rs/models-manager/prompt.md` of
// https://github.com/openai/codex, which is under the Apache License 2.0. It
// is the text Codex itself uses for a model it doesn't know.
package codex

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

//go:embed instructions.txt
var instructions string

// Model is a model the caller may use.
type Model struct {
	// Name is what clients send.
	Name string

	// DisplayName is what people see.
	DisplayName string

	// Description is one sentence about the model.
	Description string

	// ContextWindow is in tokens. 0 means unknown.
	ContextWindow int64

	// Preference sorts the list, the highest first.
	Preference float64

	// Default puts the model first, which makes it the one Codex starts
	// with.
	Default bool

	// Settings come from `metadata.codex` of the model. `base_model` names
	// the entry of OpenAI's file to start from, and every other key
	// replaces a field of the entry.
	Settings Settings
}

// Settings are free-form, because they name fields of Codex's own format,
// which grows with every release.
type Settings map[string]any

// Entry is one model as Codex reads it. It is a map and not a struct for the
// same reason: fields this package doesn't know must pass through.
type Entry map[string]any

// Catalog turns models into entries for Codex.
type Catalog struct {
	known map[string]Entry
}

// New reads OpenAI's `models.json`. Empty content gives every model the
// general entry.
func New(content []byte) (*Catalog, humane.Error) {
	catalog := &Catalog{known: map[string]Entry{}}
	if len(content) == 0 {
		return catalog, nil
	}

	var file struct {
		Models []Entry `json:"models"`
	}

	if decodeErr := json.Unmarshal(content, &file); decodeErr != nil {
		return nil, humane.Wrap(decodeErr, "The Codex catalog isn't valid JSON.",
			"Point `clients.codex.catalog` at `codex-rs/models-manager/models.json` of the Codex release people run.")
	}

	for _, entry := range file.Models {
		if slug, named := entry["slug"].(string); named {
			catalog.known[slug] = entry
		}
	}

	if len(catalog.known) == 0 {
		return nil, humane.New("The Codex catalog lists no models.",
			"Point `clients.codex.catalog` at `codex-rs/models-manager/models.json` of the Codex release people run.")
	}

	return catalog, nil
}

// Entries returns the list for Codex, the model to start with first.
func (catalog *Catalog) Entries(models []Model) []Entry {
	sorted := slices.Clone(models)
	slices.SortStableFunc(sorted, func(left, right Model) int {
		switch {
		case left.Default != right.Default && left.Default:
			return -1
		case left.Default != right.Default:
			return 1
		case left.Preference > right.Preference:
			return -1
		case left.Preference < right.Preference:
			return 1
		}

		return 0
	})

	entries := make([]Entry, 0, len(sorted))
	for index, model := range sorted {
		entries = append(entries, catalog.entry(model, index))
	}

	return entries
}

func (catalog *Catalog) entry(model Model, rank int) Entry {
	start := model.Name
	if named, isText := model.Settings["base_model"].(string); isText && named != "" {
		start = named
	}

	entry, tuned := catalog.known[start]
	if tuned {
		entry = maps.Clone(entry)

		// These point at OpenAI's own models and offers.
		for _, key := range []string{"upgrade", "availability_nux", "available_access_programs", "service_tiers", "default_service_tier", "additional_speed_tiers"} {
			delete(entry, key)
		}
	} else {
		entry = general()
	}

	entry["slug"] = model.Name
	entry["display_name"] = model.DisplayName

	if model.DisplayName == "" {
		entry["display_name"] = model.Name
	}

	if model.Description != "" || !tuned {
		entry["description"] = model.Description
	}

	// Codex starts with the entry of the lowest priority.
	entry["priority"], entry["visibility"], entry["supported_in_api"] = rank, "list", true

	window(entry, model.ContextWindow)

	for key, value := range model.Settings {
		switch key {
		case "base_model":
		case "responses_lite":
			entry["use_responses_lite"] = value
		default:
			entry[key] = value
		}
	}

	// Older releases read the instructions from here.
	if messages, has := entry["model_messages"].(map[string]any); has {
		if text, isText := messages["instructions_template"].(string); isText {
			entry["base_instructions"] = text
		}
	}

	return entry
}

// window lowers the sizes of an entry to what the model has here. OpenAI's
// own sizes stay if they are smaller, because Codex is tuned for them.
func window(entry Entry, size int64) {
	if size <= 0 {
		return
	}

	for _, key := range []string{"context_window", "max_context_window"} {
		if current, isNumber := entry[key].(float64); !isNumber || int64(current) > size {
			entry[key] = size
		}
	}
}

// general is the entry of a model OpenAI's file doesn't know. It matches
// what Codex assumes for an unknown model, except that the model is listed.
func general() Entry {
	return Entry{
		"supported_reasoning_levels": []map[string]string{
			{"effort": "low", "description": "Fast answers with light reasoning"},
			{"effort": "medium", "description": "Balances speed and depth for everyday work"},
			{"effort": "high", "description": "More reasoning for hard problems"},
		},
		"default_reasoning_level":              "medium",
		"shell_type":                           "shell_command",
		"support_verbosity":                    false,
		"default_verbosity":                    nil,
		"apply_patch_tool_type":                "freeform",
		"truncation_policy":                    map[string]any{"mode": "bytes", "limit": 10000},
		"supports_reasoning_summary_parameter": true,
		"experimental_supported_tools":         []string{},
		"input_modalities":                     []string{"text", "image"},
		"model_messages":                       map[string]any{"instructions_template": instructions},
	}
}

// ETag identifies a list, so that Codex only reads it again after a change.
func ETag(body []byte) string {
	sum := sha256.Sum256(body)

	return `"` + hex.EncodeToString(sum[:8]) + `"`
}

// Asks reports whether a request for the model list comes from Codex, which
// always says its version.
func Asks(query string) bool {
	return strings.Contains("&"+query, "&client_version=")
}
