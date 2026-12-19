// Package scan reads and edits single fields of a JSON body without decoding
// all of it. Conversations are hundreds of kilobytes, and the gateway only
// needs a few fields at the top.
//
// It refuses objects that repeat a key. Parsers disagree about which of two
// `model` fields counts, so a repeated one could get a request past the
// access rules.
package scan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"
)

// Object is a JSON object whose values are not decoded yet.
type Object struct {
	source []byte
	fields map[string]gjson.Result

	// starts holds where the name of every field begins.
	starts map[string]int
}

// Parse reads the top level of a JSON object. The object refers to source,
// which must not change afterwards.
func Parse(source []byte) (Object, humane.Error) {
	if !Valid(source) {
		return Object{}, humane.New("The request body is not valid JSON.", "Send a JSON object.")
	}

	root := gjson.ParseBytes(source)
	if !root.IsObject() {
		return Object{}, humane.New("The request body is not a JSON object.", "Send a JSON object.")
	}

	fields, fieldsErr := Fields(root)
	if fieldsErr != nil {
		return Object{}, fieldsErr
	}

	starts := make(map[string]int, len(fields))

	root.ForEach(func(key, _ gjson.Result) bool {
		starts[key.String()] = key.Index

		return true
	})

	return Object{source: source, fields: fields, starts: starts}, nil
}

// Fields returns the fields of an object and fails when a key repeats.
func Fields(object gjson.Result) (map[string]gjson.Result, humane.Error) {
	fields := map[string]gjson.Result{}
	repeated := ""

	object.ForEach(func(key, value gjson.Result) bool {
		if _, exists := fields[key.String()]; exists {
			repeated = key.String()

			return false
		}

		fields[key.String()] = value

		return true
	})

	if repeated != "" {
		return nil, humane.New(fmt.Sprintf("The request body contains the field %q twice.", repeated), "Send every field once.")
	}

	return fields, nil
}

// Source returns the body as it was parsed.
func (object Object) Source() []byte {
	return object.source
}

// Get returns a field. A missing one doesn't exist, see gjson.Result.Exists.
func (object Object) Get(name string) gjson.Result {
	return object.fields[name]
}

// Keys returns the field names in no particular order.
func (object Object) Keys() []string {
	keys := make([]string, 0, len(object.fields))
	for key := range object.fields {
		keys = append(keys, key)
	}

	return keys
}

// Change sets or removes one top-level field.
type Change struct {
	// Name is the field.
	Name string

	// Raw is the new value as JSON. Empty removes the field.
	Raw string
}

// Text returns a change that sets a field to a string.
func Text(name, value string) Change {
	quoted, _ := json.Marshal(value) //nolint:errchkjson // Strings always encode.

	return Change{Name: name, Raw: string(quoted)}
}

// Edit returns the body with some fields changed. Every other byte stays the
// same, which keeps the provider's prompt cache. The source is not modified.
func (object Object) Edit(changes ...Change) []byte {
	slices.SortStableFunc(changes, func(one, other Change) int {
		return object.fields[one.Name].Index - object.fields[other.Name].Index
	})

	var added []Change

	edited := make([]byte, 0, len(object.source)+256)
	position := 0

	for _, change := range changes {
		field, exists := object.fields[change.Name]

		switch {
		case !exists && change.Raw != "":
			added = append(added, change)
		case !exists || field.Raw == change.Raw:
		case change.Raw != "":
			edited = append(edited, object.source[position:field.Index]...)
			edited = append(edited, change.Raw...)
			position = field.Index + len(field.Raw)
		default:
			start, end := object.span(change.Name, field)
			edited = append(edited, object.source[position:max(position, start)]...)
			position = end
		}
	}

	edited = append(edited, object.source[position:]...)

	// Removing several fields at the end leaves the comma before them.
	end := bytes.LastIndexByte(edited, '}')
	if before := bytes.TrimRight(edited[:end], " \t\r\n"); before[len(before)-1] == ',' {
		edited = append(edited[:len(before)-1], '}')
	}

	if len(added) == 0 {
		return edited
	}

	return insert(edited, added)
}

// span returns where a field starts and ends, with its name and the comma
// that becomes superfluous.
func (object Object) span(name string, field gjson.Result) (int, int) {
	start := object.starts[name]
	end := field.Index + len(field.Raw)

	if next := skipSpace(object.source, end); object.source[next] == ',' {
		return start, skipSpace(object.source, next+1)
	}

	for start > 0 && object.source[start] != ',' && object.source[start] != '{' {
		start--
	}

	if object.source[start] == '{' {
		start++
	}

	return start, end
}

func skipSpace(source []byte, position int) int {
	for position < len(source)-1 && bytes.IndexByte([]byte(" \t\r\n"), source[position]) >= 0 {
		position++
	}

	return position
}

// insert adds fields at the end of an object.
func insert(body []byte, added []Change) []byte {
	end := bytes.LastIndexByte(body, '}')
	before := bytes.TrimRight(body[:end], " \t\r\n")
	result := make([]byte, 0, len(body)+64*len(added))
	result = append(result, before...)

	for _, change := range added {
		if last := result[len(result)-1]; last != '{' {
			result = append(result, ',')
		}

		name, _ := json.Marshal(change.Name) //nolint:errchkjson // Strings always encode.
		result = append(result, name...)
		result = append(result, ':')
		result = append(result, change.Raw...)
	}

	return append(result, '}')
}
