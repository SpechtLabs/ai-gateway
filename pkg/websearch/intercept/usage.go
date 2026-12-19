package intercept

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

// counts holds the numbers of a `usage` object. The name of a number inside
// another object has both names with a dot between them, such as
// `cache_creation.ephemeral_5m_input_tokens`.
type counts map[string]int64

// take overwrites the numbers that are present. Within one call they are
// totals, not steps.
func (counts counts) take(usage gjson.Result) {
	usage.ForEach(func(key, value gjson.Result) bool {
		if value.Type == gjson.Number {
			counts[key.String()] = value.Int()
		}

		if value.IsObject() {
			value.ForEach(func(inner, number gjson.Result) bool {
				if number.Type == gjson.Number {
					counts[key.String()+"."+inner.String()] = number.Int()
				}

				return true
			})
		}

		return true
	})
}

func (counts counts) add(other counts) {
	for name, count := range other {
		counts[name] += count
	}
}

// usageOf returns the last call's usage object with the numbers of all
// calls. Whatever isn't a number stays as the last call has it.
func usageOf(last gjson.Result, total counts, searches int) string {
	numbers := maps.Clone(total)
	if searches > 0 {
		numbers["server_tool_use.web_search_requests"] = int64(searches)
	}

	var (
		changes []scan.Change
		names   []string
		inner   = map[string][]scan.Change{}
	)

	for _, name := range slices.Sorted(maps.Keys(numbers)) {
		number := strconv.FormatInt(numbers[name], 10)

		outer, rest, isInner := strings.Cut(name, ".")
		if !isInner {
			changes = append(changes, scan.Change{Name: name, Raw: number})

			continue
		}

		if inner[outer] == nil {
			names = append(names, outer)
		}

		inner[outer] = append(inner[outer], scan.Change{Name: rest, Raw: number})
	}

	for _, name := range names {
		changes = append(changes, scan.Change{Name: name, Raw: edit(last.Get(name), inner[name]...)})
	}

	return edit(last, changes...)
}

// edit changes fields of an object. Anything else counts as an empty one.
func edit(value gjson.Result, changes ...scan.Change) string {
	source := "{}"
	if value.IsObject() {
		source = value.Raw
	}

	object, parseErr := scan.Parse([]byte(source))
	if parseErr != nil {
		// A field is there twice. Only the numbers are left then.
		object, _ = scan.Parse([]byte("{}"))
	}

	return string(object.Edit(changes...))
}
