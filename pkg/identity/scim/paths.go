package scim

import (
	"strings"
)

// Schema URNs of RFC 7643 and RFC 7644.
const (
	schemaUser       = "urn:ietf:params:scim:schemas:core:2.0:User"
	schemaGroup      = "urn:ietf:params:scim:schemas:core:2.0:Group"
	schemaEnterprise = "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"
	schemaList       = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	schemaPatch      = "urn:ietf:params:scim:api:messages:2.0:PatchOp"
	schemaError      = "urn:ietf:params:scim:api:messages:2.0:Error"
	schemaConfig     = "urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"
	schemaType       = "urn:ietf:params:scim:schemas:core:2.0:ResourceType"
	schemaSchema     = "urn:ietf:params:scim:schemas:core:2.0:Schema"
)

// Names that several documents share.
const (
	keySchemas      = "schemas"
	keyMeta         = "meta"
	keyLocation     = "location"
	keyName         = "name"
	keySupported    = "supported"
	keyDescription  = "description"
	keyRequired     = "required"
	keyMutability   = "mutability"
	keyResourceType = "resourceType"

	// typeUser is the resource type of a user.
	typeUser = "User"
)

// condition is one comparison of a filter: an attribute that equals a value.
type condition struct {
	attribute string
	value     string
}

// path names what a PATCH operation or a filter works on, as in
// `emails[type eq "work"].value` or
// `urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:manager`.
type path struct {
	// schema is the URN in front, if there is one.
	schema string

	// attribute is the attribute, and sub the one inside it.
	attribute, sub string

	// filter chooses among the values of an attribute that has several.
	filter []condition

	// either is set when one condition of the filter is enough.
	either bool
}

// parsePath reads a path. The second result is false for one that isn't a
// path at all.
func parsePath(text string) (path, bool) {
	var parsed path

	parsed.schema, text = cutSchema(strings.TrimSpace(text))

	open := strings.IndexByte(text, '[')
	if open < 0 {
		parsed.attribute, parsed.sub, _ = strings.Cut(text, ".")

		return parsed, plain(parsed.attribute) && (parsed.sub == "" || plain(parsed.sub)) && (parsed.attribute != "" || parsed.schema != "")
	}

	closing := strings.LastIndexByte(text, ']')
	if closing < open {
		return path{}, false
	}

	parsed.attribute = text[:open]

	conditions, either, valid := parseConditions(text[open+1 : closing])
	if !valid || !plain(parsed.attribute) || parsed.attribute == "" {
		return path{}, false
	}

	parsed.filter, parsed.either = conditions, either

	rest := text[closing+1:]
	if rest == "" {
		return parsed, true
	}

	parsed.sub = strings.TrimPrefix(rest, ".")

	return parsed, strings.HasPrefix(rest, ".") && plain(parsed.sub) && parsed.sub != ""
}

// cutSchema splits a schema URN off a path. Every schema here ends in the
// name of its resource, which is how the end of the URN is found: the
// attribute behind it may contain colons of its own in a filter value.
func cutSchema(text string) (string, string) {
	if len(text) < 4 || !strings.EqualFold(text[:4], "urn:") {
		return "", text
	}

	lower := strings.ToLower(text)

	for _, resource := range []string{":user", ":group"} {
		if strings.HasSuffix(lower, resource) {
			return text, ""
		}

		if at := strings.LastIndex(lower, resource+":"); at >= 0 {
			return text[:at+len(resource)], text[at+len(resource)+1:]
		}
	}

	// Some other URN: its last part is the attribute.
	at := strings.LastIndexByte(text, ':')

	return text[:at], text[at+1:]
}

// plain reports whether a name consists of what attribute names consist of.
func plain(name string) bool {
	for _, char := range name {
		letter := char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z'
		if !letter && (char < '0' || char > '9') && char != '_' && char != '-' && char != '$' {
			return false
		}
	}

	return true
}

// parseConditions reads `a eq "x"`, several of them joined by `and` or by
// `or`, but not by both. Those are all the filters an identity provider
// sends. The value may come without quotes.
func parseConditions(text string) ([]condition, bool, bool) {
	words, valid := split(text)
	if !valid || len(words)%4 != 3 {
		return nil, false, false
	}

	var (
		conditions []condition
		joiner     string
	)

	for at := 0; at < len(words); at += 4 {
		if words[at].quoted || words[at+1].quoted || !strings.EqualFold(words[at+1].text, "eq") {
			return nil, false, false
		}

		conditions = append(conditions, condition{attribute: words[at].text, value: words[at+2].text})

		if at+3 >= len(words) {
			break
		}

		next := strings.ToLower(words[at+3].text)
		if words[at+3].quoted || (next != "and" && next != "or") || (joiner != "" && joiner != next) {
			return nil, false, false
		}

		joiner = next
	}

	return conditions, joiner == "or", true
}

// word is a piece of a filter.
type word struct {
	text   string
	quoted bool
}

// splitter cuts a filter into words.
type splitter struct {
	words   []word
	current strings.Builder
	quoted  bool
	started bool
	depth   int
}

// flush ends the current word, if one was started.
func (splitter *splitter) flush(wasQuoted bool) {
	if splitter.started {
		splitter.words = append(splitter.words, word{text: splitter.current.String(), quoted: wasQuoted})
	}

	splitter.current.Reset()

	splitter.started = false
}

// quote opens or closes a quoted word. An empty one is a word too.
func (splitter *splitter) quote() {
	splitter.flush(splitter.quoted)

	splitter.started = !splitter.quoted
	splitter.quoted = !splitter.quoted
}

// keep adds a character to the current word.
func (splitter *splitter) keep(char byte) {
	splitter.started = true

	splitter.current.WriteByte(char)
}

// bracket keeps a bracket and counts how deep the word is inside them.
func (splitter *splitter) bracket(char byte) {
	if char == '[' {
		splitter.depth++
	} else {
		splitter.depth--
	}

	splitter.keep(char)
}

// split cuts a filter into words. Spaces inside quotes and inside brackets
// belong to the word.
func split(text string) ([]word, bool) {
	cutting := &splitter{}

	for at := 0; at < len(text); at++ {
		char := text[at]

		switch {
		case cutting.quoted && char == '\\' && at+1 < len(text):
			at++
			cutting.keep(text[at])
		case char == '"' && cutting.depth == 0:
			cutting.quote()
		case cutting.quoted:
			cutting.keep(char)
		case char == '[' || char == ']':
			cutting.bracket(char)
		case char == ' ' && cutting.depth == 0:
			cutting.flush(false)
		default:
			cutting.keep(char)
		}
	}

	cutting.flush(false)

	return cutting.words, !cutting.quoted && cutting.depth == 0
}
