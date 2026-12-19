package scan

import (
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"
)

// Models finds every further model a request names. The fields to skip hold
// the conversation, which can contain the word without naming a model. Tools
// are searched, but not their input schemas.
func Models(object Object, skip ...string) ([]string, humane.Error) {
	keys := object.Keys()
	slices.Sort(keys)

	var found []string

	for _, key := range keys {
		if key == "model" || key == "tools" || slices.Contains(skip, key) {
			continue
		}

		nested, nestedErr := modelsIn(object.Get(key))
		if nestedErr != nil {
			return nil, nestedErr
		}

		found = append(found, nested...)
	}

	tools, toolsErr := toolModels(object.Get("tools"))
	if toolsErr != nil {
		return nil, toolsErr
	}

	found = append(found, tools...)
	slices.Sort(found)

	return slices.Compact(found), nil
}

// toolModels reads the model of every tool, such as the advisor. A tool's
// input schema can have a property called `model`, which is none.
func toolModels(tools gjson.Result) ([]string, humane.Error) {
	var found []string

	for _, tool := range tools.Array() {
		if !tool.IsObject() {
			continue
		}

		fields, fieldsErr := Fields(tool)
		if fieldsErr != nil {
			return nil, fieldsErr
		}

		if model := fields["model"]; model.Type == gjson.String {
			found = append(found, model.String())
		}
	}

	return found, nil
}

// modelsIn collects the `model` fields at any depth.
func modelsIn(value gjson.Result) ([]string, humane.Error) {
	var found []string

	if value.IsArray() {
		for _, item := range value.Array() {
			nested, nestedErr := modelsIn(item)
			if nestedErr != nil {
				return nil, nestedErr
			}

			found = append(found, nested...)
		}

		return found, nil
	}

	if !value.IsObject() {
		return nil, nil
	}

	fields, fieldsErr := Fields(value)
	if fieldsErr != nil {
		return nil, fieldsErr
	}

	for key, field := range fields {
		if key == "model" && field.Type == gjson.String {
			found = append(found, field.String())

			continue
		}

		nested, nestedErr := modelsIn(field)
		if nestedErr != nil {
			return nil, nestedErr
		}

		found = append(found, nested...)
	}

	return found, nil
}
