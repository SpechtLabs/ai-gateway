package file

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.yaml.in/yaml/v4"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

// listed is how many keys of a place fit into one advice.
const listed = 12

// inRules is the advice for a key that named groups of models or of MCP
// servers. The rules name models and servers themselves now.
const inRules = "The gateway has no groups of %s anymore. Name them in the rules of the policy about access: `%s(reason: ..., names: [...], except: [...])`."

// moved are keys an earlier version had, by their place and name, with
// what to do instead.
var moved = map[string]string{
	"modelGroups":           fmt.Sprintf(inRules, "models", "models"),
	"restrictedModelGroups": fmt.Sprintf(inRules, "models", "models"),
	"mcp.groups":            fmt.Sprintf(inRules, "MCP servers", "servers"),
	"mcp.restrictedGroups":  fmt.Sprintf(inRules, "MCP servers", "servers"),
}

// stray is a key in the file that the gateway has no setting for.
type stray struct {
	// key is the key as it is written, and place where it is, such as
	// `server.tls`. The top of the file has no place.
	key, place string

	line int

	// siblings are the keys the place does have.
	siblings []string
}

// unknownKeys finds the keys of a file that no setting takes, by walking
// the file next to the types of the configuration. The decoder only names
// them in lower case and without their place.
func unknownKeys(content string) []stray {
	var document yaml.Node
	if yaml.Unmarshal([]byte(content), &document) != nil || len(document.Content) == 0 {
		return nil
	}

	var found []stray

	walk(document.Content[0], reflect.TypeFor[config.Config](), "", &found)

	return found
}

// walk compares a part of the file with the type that takes it. A part
// that is written in another form than the type, such as a model that is
// only a name, is the decoder's to judge.
func walk(node *yaml.Node, kind reflect.Type, place string, found *[]stray) {
	for kind.Kind() == reflect.Pointer {
		kind = kind.Elem()
	}

	switch {
	case node.Kind == yaml.AliasNode && node.Alias != nil:
		walk(node.Alias, kind, place, found)
	case kind.Kind() == reflect.Struct && node.Kind == yaml.MappingNode:
		walkStruct(node, kind, place, found)
	case kind.Kind() == reflect.Map && node.Kind == yaml.MappingNode:
		for position := 0; position+1 < len(node.Content); position += 2 {
			walk(node.Content[position+1], kind.Elem(), join(place, node.Content[position].Value), found)
		}
	case kind.Kind() == reflect.Slice && node.Kind == yaml.SequenceNode:
		for position, item := range node.Content {
			walk(item, kind.Elem(), fmt.Sprintf("%s[%d]", place, position), found)
		}
	}
}

func walkStruct(node *yaml.Node, kind reflect.Type, place string, found *[]stray) {
	fields := map[string]reflect.Type{}
	collect(kind, fields)

	if len(fields) == 0 {
		return
	}

	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}

	slices.Sort(names)

	for position := 0; position+1 < len(node.Content); position += 2 {
		key := node.Content[position]

		// The decoder takes a key in any case.
		at := slices.IndexFunc(names, func(name string) bool { return strings.EqualFold(name, key.Value) })
		if at < 0 {
			*found = append(*found, stray{key: key.Value, place: place, line: key.Line, siblings: names})

			continue
		}

		walk(node.Content[position+1], fields[names[at]], join(place, names[at]), found)
	}
}

// collect lists the keys a struct takes, with those of the structs it
// embeds.
func collect(kind reflect.Type, fields map[string]reflect.Type) {
	for field := range kind.Fields() {
		name, options, _ := strings.Cut(field.Tag.Get("mapstructure"), ",")

		switch {
		case options == "squash":
			collect(field.Type, fields)
		case name != "" && name != "-":
			fields[name] = field.Type
		}
	}
}

func join(place, key string) string {
	if place == "" {
		return key
	}

	return place + "." + key
}

// unknownKey says which keys the gateway doesn't know, where they are, and
// what the person probably meant.
func unknownKey(path string, strays []stray) humane.Error {
	advice := make([]string, 0, len(strays)+1)

	for _, found := range strays {
		advice = append(advice, found.advice(len(strays) > 1))
	}

	advice = append(advice, "Every key has to have an effect, so an unknown one is an error. `aigw config schema` prints all of them.")

	if len(strays) == 1 {
		return humane.New(fmt.Sprintf("The configuration %q has a key the gateway doesn't know: `%s` %s.", path, strays[0].key, strays[0].where()), advice...)
	}

	return humane.New(fmt.Sprintf("The configuration %q has %d keys the gateway doesn't know.", path, len(strays)), advice...)
}

// where names the line and, below the top of the file, the place.
func (found stray) where() string {
	if found.place == "" {
		return fmt.Sprintf("in line %d", found.line)
	}

	return fmt.Sprintf("in line %d, under `%s`", found.line, found.place)
}

func (found stray) advice(named bool) string {
	text := ""
	if named {
		text = fmt.Sprintf("`%s` %s. ", found.key, found.where())
	}

	if instead, known := moved[join(found.place, found.key)]; known {
		return text + instead
	}

	if nearest := found.nearest(); nearest != "" {
		return text + "Did you mean `" + nearest + "`?"
	}

	if len(found.siblings) <= listed {
		return text + "The keys there are: " + strings.Join(found.siblings, ", ") + "."
	}

	return text + "No key there has a name close to it."
}

// nearest returns the key of the place that is closest to what is written,
// or nothing if none is close.
func (found stray) nearest() string {
	nearest, least := "", max(2, len(found.key)/3)+1 //nolint:mnd // Two letters, or a third of a long key.

	for _, sibling := range found.siblings {
		if distance := editDistance(strings.ToLower(found.key), strings.ToLower(sibling)); distance < least {
			nearest, least = sibling, distance
		}
	}

	return nearest
}

// editDistance counts the letters to add, drop or change to get from one
// word to the other.
func editDistance(from, to string) int {
	row := make([]int, len(to)+1)
	for column := range row {
		row[column] = column
	}

	for line := 1; line <= len(from); line++ {
		diagonal := row[0]
		row[0] = line

		for column := 1; column <= len(to); column++ {
			above := row[column]

			cost := 1
			if from[line-1] == to[column-1] {
				cost = 0
			}

			row[column] = min(above+1, row[column-1]+1, diagonal+cost)
			diagonal = above
		}
	}

	return row[len(to)]
}
