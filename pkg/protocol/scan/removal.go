package scan

import "strings"

// Removal returns the change that removes the field at a path such as
// `reasoning.effort`, and false if the body doesn't have it. The fields
// around it stay.
func (object Object) Removal(path string) (Change, bool) {
	name, rest, nested := strings.Cut(path, ".")

	field := object.Get(name)
	if !field.Exists() {
		return Change{}, false
	}

	if !nested {
		return Change{Name: name}, true
	}

	if !field.IsObject() {
		return Change{}, false
	}

	inner, parseErr := Parse([]byte(field.Raw))
	if parseErr != nil {
		return Change{}, false
	}

	change, found := inner.Removal(rest)
	if !found {
		return Change{}, false
	}

	return Change{Name: name, Raw: string(inner.Edit(change))}, true
}
