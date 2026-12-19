package ir

import (
	"fmt"
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"
)

// Report collects the paths of everything that was left out. A path has no
// index, so a long conversation doesn't repeat it.
type Report struct {
	paths []string
}

// Drop adds a path.
func (report *Report) Drop(path string) {
	if !slices.Contains(report.paths, path) {
		report.paths = append(report.paths, path)
	}
}

// DropField adds a path if the field has a value.
func (report *Report) DropField(path string, value gjson.Result) {
	if Present(value) {
		report.Drop(path)
	}
}

// DropUnknown adds every field of an object that has a value and is not one of
// the known ones.
func (report *Report) DropUnknown(path string, object gjson.Result, known ...string) {
	object.ForEach(func(key, value gjson.Result) bool {
		if !slices.Contains(known, key.String()) {
			report.DropField(path+"."+key.String(), value)
		}

		return true
	})
}

// Paths returns the paths in the order they were found.
func (report *Report) Paths() []string {
	return slices.Clone(report.paths)
}

// Present reports whether a field has a value. Clients send null and empty
// containers for fields they don't use.
func Present(value gjson.Result) bool {
	switch {
	case !value.Exists(), value.Type == gjson.Null:
		return false
	case value.IsArray(), value.IsObject():
		return hasEntry(value)
	default:
		return true
	}
}

func hasEntry(value gjson.Result) bool {
	found := false

	value.ForEach(func(_, _ gjson.Result) bool {
		found = true

		return false
	})

	return found
}

// Unsupported is the error for something that has a meaning which the other
// format can't express.
func Unsupported(feature string) humane.Error {
	return humane.New(fmt.Sprintf("This model is reached through another API format, which has no equivalent for %s.", feature),
		"Leave it out, or choose a model that supports your client's API format directly.")
}

// Invalid is the error for a field with the wrong shape.
func Invalid(path, want string) humane.Error {
	return humane.New(fmt.Sprintf("The field `%s` is not valid.", path), "Send "+want+".")
}

// Walk calls visit for each field that has a value, until one fails.
func Walk(object gjson.Result, visit func(name string, value gjson.Result) humane.Error) humane.Error {
	var problem humane.Error

	object.ForEach(func(key, value gjson.Result) bool {
		if value.Type != gjson.Null {
			problem = visit(key.String(), value)
		}

		return problem == nil
	})

	return problem
}

// Each calls visit for each entry of a list, until one fails.
func Each(list gjson.Result, visit func(entry gjson.Result) humane.Error) humane.Error {
	var problem humane.Error

	list.ForEach(func(_, entry gjson.Result) bool {
		problem = visit(entry)

		return problem == nil
	})

	return problem
}

// Sampling returns a temperature or top_p as JSON, and nothing for 1, which is
// the default everywhere.
func Sampling(value gjson.Result) string {
	if value.Type != gjson.Number || value.Float() == 1 {
		return ""
	}

	return value.Raw
}
