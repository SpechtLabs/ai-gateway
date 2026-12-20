package scim

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// object is a JSON object of a resource.
type object = map[string]any //nolint:golint-sl,nolintlint // The attributes of a SCIM resource are open, and whatever a client stores comes back.

// operation is one step of a PATCH request.
type operation struct {
	// Op is `add`, `replace` or `remove`, in any case.
	Op string `json:"op"`

	// Path names the target. Without one, the value is an object whose
	// keys are paths.
	Path string `json:"path"`

	// Value is what to add or to put in place.
	Value json.RawMessage `json:"value"`
}

// patch is the body of a PATCH request.
type patch struct {
	// Operations are applied in order, all or none.
	Operations []operation `json:"Operations"`
}

const (
	opAdd     = "add"
	opReplace = "replace"
	opRemove  = "remove"
)

// kind returns the operation in lower case. Microsoft Entra writes `Add`.
func (step operation) kind() (string, *failure) {
	switch kind := strings.ToLower(step.Op); kind {
	case opAdd, opReplace, opRemove:
		return kind, nil
	default:
		return "", refuse(http.StatusBadRequest, "invalidSyntax", fmt.Sprintf("The operation %q is none of add, replace and remove.", step.Op))
	}
}

// value decodes what the operation carries. Nothing and null are nil.
func (step operation) value() (any, *failure) { //nolint:golint-sl,nolintlint // A SCIM value has any JSON type.
	if len(step.Value) == 0 {
		return nil, nil
	}

	var decoded any

	if decodeErr := json.Unmarshal(step.Value, &decoded); decodeErr != nil {
		return nil, refuse(http.StatusBadRequest, "invalidSyntax", "A value of the request is not JSON.")
	}

	return decoded, nil
}

// find returns the key an object has for a name, whatever its case, and the
// name itself if it has none.
func find(holder object, name string) string {
	if _, exact := holder[name]; exact {
		return name
	}

	for key := range holder {
		if strings.EqualFold(key, name) {
			return key
		}
	}

	return name
}

// text returns an attribute that is a string.
func text(holder object, name string) string {
	value, _ := holder[find(holder, name)].(string)

	return value
}

// applyTo carries out one operation on a resource whose core schema is
// given. Attributes of other schemas live in an object under their URN.
func applyTo(resource object, core, kind string, target path, value any) *failure { //nolint:golint-sl,nolintlint // A SCIM value has any JSON type.
	holder := resource

	if target.schema != "" && !strings.EqualFold(target.schema, core) {
		key := find(resource, target.schema)

		inner, isObject := resource[key].(object)
		if !isObject {
			if kind == opRemove {
				return nil
			}

			inner = object{}
			resource[key] = inner
		}

		if holder = inner; target.attribute == "" {
			return merge(holder, kind, value)
		}
	}

	if target.attribute == "" {
		return refuse(http.StatusBadRequest, "invalidPath", "A path of the request names no attribute.")
	}

	key := find(holder, target.attribute)

	switch {
	case len(target.filter) > 0:
		return applyToValues(holder, key, kind, target, value)
	case target.sub != "":
		return applyToPart(holder, key, kind, target.sub, value)
	case kind == opRemove || value == nil:
		delete(holder, key)
	case kind == opAdd:
		holder[key] = added(holder[key], value)
	default:
		holder[key] = value
	}

	return nil
}

// merge puts the keys of an object into an extension.
func merge(holder object, kind string, value any) *failure { //nolint:golint-sl,nolintlint // A SCIM value has any JSON type.
	given, isObject := value.(object)
	if !isObject || kind == opRemove {
		return refuse(http.StatusBadRequest, "invalidValue", "An extension schema takes an object of attributes.")
	}

	for name, part := range given {
		if part == nil {
			delete(holder, find(holder, name))

			continue
		}

		holder[find(holder, name)] = part
	}

	return nil
}

// added returns an attribute after an `add`: a list grows, anything else is
// replaced.
func added(before, value any) any { //nolint:golint-sl,nolintlint // A SCIM value has any JSON type.
	list, isList := before.([]any)
	if !isList {
		return value
	}

	if more, severalMore := value.([]any); severalMore {
		return append(list, more...)
	}

	return append(list, value)
}

// applyToPart works on `name.givenName`.
func applyToPart(holder object, key, kind, sub string, value any) *failure { //nolint:golint-sl,nolintlint // A SCIM value has any JSON type.
	inner, isObject := holder[key].(object)

	switch {
	case kind == opRemove || value == nil:
		if isObject {
			delete(inner, find(inner, sub))
		}

		return nil
	case !isObject && holder[key] != nil:
		return refuse(http.StatusBadRequest, "invalidPath", fmt.Sprintf("The attribute %q has no parts.", key))
	case !isObject:
		inner = object{}
		holder[key] = inner
	}

	inner[find(inner, sub)] = value

	return nil
}

// applyToValues works on `emails[type eq "work"].value`: on those values of
// an attribute that the filter chooses.
func applyToValues(holder object, key, kind string, target path, value any) *failure { //nolint:golint-sl,nolintlint // A SCIM value has any JSON type.
	list, isList := holder[key].([]any)
	if !isList && holder[key] != nil {
		return refuse(http.StatusBadRequest, "invalidPath", fmt.Sprintf("The attribute %q has no list of values.", key))
	}

	if kind == opRemove || value == nil {
		if kept := without(list, target); len(kept) > 0 {
			holder[key] = kept
		} else {
			delete(holder, key)
		}

		return nil
	}

	chosen := false

	for _, item := range list {
		if entry, isObject := item.(object); isObject && target.matches(entry) {
			chosen = true

			put(entry, target.sub, value)
		}
	}

	if chosen {
		return nil
	}

	// Nothing has the type yet. RFC 7644 calls that an error for a
	// replace. Microsoft Entra replaces the work email of a user who has
	// none, and means: give them one.
	created := object{}
	for _, wanted := range target.filter {
		created[wanted.attribute] = wanted.value
	}

	put(created, target.sub, value)
	holder[key] = append(list, created)

	return nil
}

// put sets a part of a value, or the whole value from an object.
func put(entry object, sub string, value any) { //nolint:golint-sl,nolintlint // A SCIM value has any JSON type.
	if sub != "" {
		entry[find(entry, sub)] = value

		return
	}

	if given, isObject := value.(object); isObject {
		for name, part := range given {
			entry[find(entry, name)] = part
		}
	}
}

// without returns a list without what the filter chooses, or with only a
// part of those values removed.
func without(list []any, target path) []any {
	kept := make([]any, 0, len(list))

	for _, item := range list {
		entry, isObject := item.(object)
		if !isObject || !target.matches(entry) {
			kept = append(kept, item)

			continue
		}

		if target.sub != "" {
			delete(entry, find(entry, target.sub))

			kept = append(kept, entry)
		}
	}

	return kept
}

// matches reports whether a value has what the filter asks for.
func (target path) matches(entry object) bool {
	for _, wanted := range target.filter {
		same := strings.EqualFold(fmt.Sprint(entry[find(entry, wanted.attribute)]), wanted.value)
		if same && target.either {
			return true
		}

		if !same && !target.either {
			return false
		}
	}

	return !target.either
}

// owner is asked about every target of an operation first, and takes those
// that are its own.
type owner func(kind string, target path, value any) (bool, *failure) //nolint:golint-sl,nolintlint // A SCIM value has any JSON type.

// applyAll carries out the operations of a request on a resource.
func applyAll(resource object, core string, steps []operation, own owner) *failure {
	if len(steps) == 0 {
		return refuse(http.StatusBadRequest, "invalidSyntax", "The request has no operations.")
	}

	for _, step := range steps {
		if stepFailure := applyStep(resource, core, step, own); stepFailure != nil {
			return stepFailure
		}
	}

	return nil
}

// applyStep carries out one operation.
func applyStep(resource object, core string, step operation, own owner) *failure {
	kind, kindFailure := step.kind()
	if kindFailure != nil {
		return kindFailure
	}

	value, valueFailure := step.value()
	if valueFailure != nil {
		return valueFailure
	}

	targets, targetsFailure := targetsOf(step, kind, value)
	if targetsFailure != nil {
		return targetsFailure
	}

	for _, each := range targets {
		taken, ownFailure := own(kind, each.path, each.value)
		if ownFailure != nil {
			return ownFailure
		}

		if taken {
			continue
		}

		if applyFailure := applyTo(resource, core, kind, each.path, each.value); applyFailure != nil {
			return applyFailure
		}
	}

	return nil
}

// target is one path of an operation with its value.
type target struct {
	path  path
	value any //nolint:golint-sl,nolintlint // A SCIM value has any JSON type.
}

// targetsOf returns what an operation works on. One without a path has an
// object as its value, and each key of it is a path: Microsoft Entra sends
// `{"name.givenName": "Ada"}` there, and RFC 7644 allows nested objects.
func targetsOf(step operation, kind string, value any) ([]target, *failure) { //nolint:golint-sl,nolintlint // A SCIM value has any JSON type.
	if step.Path != "" {
		parsed, valid := parsePath(step.Path)
		if !valid {
			return nil, refuse(http.StatusBadRequest, "invalidPath", fmt.Sprintf("The path %q can't be read.", step.Path))
		}

		return []target{{path: parsed, value: value}}, nil
	}

	if kind == opRemove {
		return nil, refuse(http.StatusBadRequest, "noTarget", "A remove needs a path.")
	}

	given, isObject := value.(object)
	if !isObject {
		return nil, refuse(http.StatusBadRequest, "invalidValue", "An operation without a path needs an object as its value.")
	}

	targets := make([]target, 0, len(given))

	for _, name := range sortedKeys(given) {
		parsed, valid := parsePath(name)
		if !valid {
			return nil, refuse(http.StatusBadRequest, "invalidPath", fmt.Sprintf("The attribute %q can't be read.", name))
		}

		targets = append(targets, target{path: parsed, value: given[name]})
	}

	return targets, nil
}

// decodePatch reads the body of a PATCH request.
func decodePatch(body []byte) ([]operation, *failure) {
	var request patch

	if decodeErr := json.Unmarshal(body, &request); decodeErr != nil {
		return nil, refuse(http.StatusBadRequest, "invalidSyntax", "The body of the request is not a PATCH request in JSON.")
	}

	return request.Operations, nil
}
