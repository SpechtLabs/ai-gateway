package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	// gatewayTitle is the name of the gateway in the lists of the programs.
	gatewayTitle = "AI gateway"

	// TokenVariable is the variable `aigw run` puts a fresh token into. A
	// program that can't run a command for its token reads it from there.
	TokenVariable = "AIGW_API_KEY" //nolint:gosec // The name of a variable, not a credential.

	// recorded is the name under which a Record says that the gateway's
	// entry is in a file.
	recorded = "provider"

	// openAIPath is where the gateway speaks the OpenAI API.
	openAIPath = "/v1"

	// SetupHeader is the header in which a program says what wrote its
	// settings, as `aigw/1.2.3`. The gateway reads it as the setup tool and
	// its version, and an operator's policy can refuse a version that is
	// too old.
	SetupHeader = "X-Aigw-Setup"

	// setupTool is the name of this program in SetupHeader.
	setupTool = "aigw"
)

// header is the value of SetupHeader for the plan, and empty for a plan
// without a version. The gateway takes versions as three numbers with more
// after a `-` or `+`. A build that is no release has only a word for its
// version, such as `dev`, and sends `0.0.0-dev`.
func (plan Plan) header() string {
	version := strings.TrimPrefix(strings.TrimSpace(plan.Version), "v")

	switch {
	case version == "":
		return ""
	case version[0] < '0' || version[0] > '9':
		version = "0.0.0-" + version
	}

	return setupTool + "/" + version
}

// sendHeader writes SetupHeader into the object a program keeps its extra
// headers in. Whatever else a person put there stays.
func sendHeader(file *JSONFile, plan Plan, headers ...string) {
	if value := plan.header(); value != "" {
		file.Set(value, append(slices.Clone(headers), SetupHeader)...)
	}
}

// Starter is a Client whose program can't run a command for its token. It
// reads the token from variables of its environment, once, so the person
// starts it with `aigw run`, which sets them.
type Starter interface {
	Client

	// Variables are the variables the program reads, TokenVariable first.
	Variables() []string

	// Binary is the command that starts the program, as in
	// `aigw run -- zed`.
	Binary() string
}

// Variables lists the variables `aigw run` sets: those of every Starter.
func Variables() []string {
	var names []string

	for _, client := range Clients() {
		starter, starts := client.(Starter)
		if !starts {
			continue
		}

		for _, name := range starter.Variables() {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}

	return names
}

// field is one value of a model's entry in a program's list.
type field struct {
	name  []string
	value any

	// guess marks a value this package had to make up. It is written only
	// where the entry has none, so a person's correction stays.
	guess bool

	// unset takes the value out if it is one of these strings: what this
	// package writes for a model with another API. An object that is
	// empty afterwards leaves too.
	unset []string

	// instead writes the value only over this one, as it is written.
	instead string
}

// native returns the field that tells a program which API a model has: the
// program's word for the Messages API or for the Responses API. A model
// with chat completions needs no word, and loses one an earlier run wrote.
// A model the gateway says nothing about stays as it is.
func native(model Model, messages, responses string, name ...string) []field {
	switch model.API {
	case APIMessages:
		return []field{{name: name, value: messages}}
	case APIResponses:
		return []field{{name: name, value: responses}}
	case APIChat:
		return []field{{name: name, unset: []string{messages, responses}}}
	}

	return nil
}

// modelMembers keeps a model list that is an object with a member for each
// model. A member an earlier run wrote for a model that is gone leaves.
// Whatever else a person added, to the list or to a member, stays.
func modelMembers(file *JSONFile, list []string, models []Model, written []string, fields func(Model) []field) []string {
	names := make([]string, 0, len(models))

	for _, gone := range written {
		if !slices.ContainsFunc(models, func(model Model) bool { return model.Name == gone }) {
			file.Remove(append(slices.Clone(list), gone)...)
		}
	}

	for _, model := range models {
		names = append(names, model.Name)

		for _, value := range fields(model) {
			write(file, value, slices.Concat(list, []string{model.Name}, value.name))
		}
	}

	return names
}

// modelRows keeps a model list that is an array with a row for each model,
// which names the model under key. It follows the rules of modelMembers.
func modelRows(file *JSONFile, list []string, key string, models []Model, written []string, fields func(Model) []field) []string {
	names := make([]string, 0, len(models))
	rows := map[string]int{}

	for position := file.Len(list...) - 1; position >= 0; position-- {
		row := append(slices.Clone(list), strconv.Itoa(position))
		name, _ := file.String(append(row, key)...)

		if slices.Contains(written, name) && !slices.ContainsFunc(models, func(model Model) bool { return model.Name == name }) {
			file.Remove(row...)
		}
	}

	for position := range file.Len(list...) {
		if name, isSet := file.String(append(slices.Clone(list), strconv.Itoa(position), key)...); isSet {
			rows[name] = position
		}
	}

	for _, model := range models {
		names = append(names, model.Name)

		position, listed := rows[model.Name]
		if !listed {
			file.Append(map[string]string{key: model.Name}, list...)

			position = file.Len(list...) - 1
		}

		for _, value := range fields(model) {
			write(file, value, slices.Concat(list, []string{strconv.Itoa(position)}, value.name))
		}
	}

	return names
}

// can is an ability of a model, and what a program assumes where the
// gateway doesn't say.
func can(ability *bool, assumed bool) bool {
	if ability == nil {
		return assumed
	}

	return *ability
}

// inputs lists what a model reads, in a program's words for text, images
// and PDF files. A program that has no word for one passes none.
func inputs(model Model, image bool, words ...string) []string {
	kinds := []string{words[0]}
	if can(model.Vision, image) {
		kinds = append(kinds, words[1])
	}

	if len(words) > 2 && can(model.PDF, false) {
		kinds = append(kinds, words[2])
	}

	return kinds
}

// listed reports whether a list of rows has one that names the model.
func listed(file *JSONFile, list []string, key, name string) bool {
	for position := range file.Len(list...) {
		if current, isSet := file.String(append(slices.Clone(list), strconv.Itoa(position), key)...); isSet && current == name {
			return true
		}
	}

	return false
}

func write(file *JSONFile, value field, path []string) {
	raw, exists := file.Raw(path...)

	switch {
	case value.unset != nil:
		clear(file, value, path)
	case exists && value.guess, value.instead != "" && raw != value.instead:
	default:
		file.Set(value.value, path...)
	}
}

// clear takes out a value that is one of the field's unset strings, and
// the object around it if the field is nested and nothing else is in it.
func clear(file *JSONFile, value field, path []string) {
	if current, isSet := file.String(path...); !isSet || !slices.Contains(value.unset, current) {
		return
	}

	file.Remove(path...)

	if holder := path[:len(path)-1]; len(value.name) > 1 && file.Len(holder...) == 0 {
		file.Remove(holder...)
	}
}

// setStrings writes a list of strings, and leaves one alone that already
// says the same, however it is laid out.
func setStrings(file *JSONFile, want []string, path ...string) {
	var current []string

	if raw, exists := file.Raw(path...); exists && json.Unmarshal(plain([]byte(raw)), &current) == nil && slices.Equal(current, want) {
		return
	}

	file.Set(want, path...)
}

// takeOut removes the gateway's entry and then every object on the way to
// it that holds nothing else, down to keep levels of the path.
func takeOut(file *JSONFile, keep int, entry ...string) {
	if _, exists := file.Raw(entry...); !exists {
		return
	}

	file.Remove(entry...)

	for depth := len(entry) - 1; depth > keep && file.Len(entry[:depth]...) == 0; depth-- {
		file.Remove(entry[:depth]...)
	}
}

// label is what people see for a model.
func label(model Model) string {
	if model.Label != "" {
		return model.Label
	}

	return model.Name
}

// present returns the first of the files that is in the directory, and the
// first name for a directory that has none of them.
func present(directory string, names ...string) string {
	for _, name := range names {
		if info, statErr := os.Stat(filepath.Join(directory, name)); statErr == nil && !info.IsDir() {
			return filepath.Join(directory, name)
		}
	}

	return filepath.Join(directory, names[0])
}

// settingsDirectory is where programs that follow the XDG rules keep their
// settings: below XDG_CONFIG_HOME, or below `.config` in the home.
func settingsDirectory(home string, lookup Lookup, program string) string {
	if moved, set := lookup("XDG_CONFIG_HOME"); set && filepath.IsAbs(moved) {
		return filepath.Join(moved, program)
	}

	return filepath.Join(home, ".config", program)
}
