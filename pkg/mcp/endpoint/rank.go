package endpoint

import (
	"bytes"
	"cmp"
	"encoding/json"
	"math"
	"slices"
	"unicode"
	"unicode/utf8"
)

// The ranking behind `search_tools`: a keyword search, scored with BM25
// over the words of a tool's name, title, description and parameters.
//
// It needs no model and keeps nothing: the same tools and the same query
// give the same order on every replica. Words are counted as whole
// numbers, each product is rounded on its own, and a score is compared in
// millionths, so that neither the order of a map nor the processor of a
// replica changes which tool comes first.

const (
	// maxQuery is how many bytes of a query are read.
	maxQuery = 256

	// maxTerms is how many different words of a query count.
	maxTerms = 16

	// maxField is how many bytes of one text of a tool are read.
	maxField = 4096

	// minPrefix is the shortest word of a query that also counts as the
	// start of a longer word, so that `repo` finds `repository`.
	minPrefix = 3

	// saturation and lengthShare are the two constants of BM25, k1 and b,
	// at the values that are usual for short texts.
	saturation  = 1.2
	lengthShare = 0.75

	// scoreUnit is what scores are rounded to before they are compared.
	scoreUnit = 1e6
)

// How much a word counts by where it stands, in eighths of an occurrence
// in the description. A word in the name says the most about a tool.
const (
	weightUnit        = 8
	weightName        = 4 * weightUnit
	weightTitle       = 2 * weightUnit
	weightDescription = weightUnit
	weightParameter   = weightUnit
	weightExplanation = weightUnit / 2
)

// candidate is one tool a search looks at.
type candidate struct {
	// name is the tool's name at the combined address.
	name        string
	title       string
	description string

	// schema is the tool's `inputSchema`, as its server wrote it.
	schema json.RawMessage
}

// parameter is what a search reads of one property of an input schema.
type parameter struct {
	Description string `json:"description"`
}

// candidateOf reads the definition of a tool of the server with the key.
// It reports false for a definition without a name.
func candidateOf(key string, definition json.RawMessage) (candidate, bool) {
	var fields struct {
		Name        string          `json:"name"`
		Title       string          `json:"title"`
		Description string          `json:"description"`
		Schema      json.RawMessage `json:"inputSchema"`
		Annotations struct {
			Title string `json:"title"`
		} `json:"annotations"`
	}

	// A field of another type is read as empty.
	_ = json.Unmarshal(definition, &fields)

	if fields.Name == "" {
		return candidate{}, false
	}

	title := fields.Title
	if title == "" {
		// Where the older revisions keep it.
		title = fields.Annotations.Title
	}

	return candidate{name: key + nameSeparator + fields.Name, title: title, description: fields.Description, schema: fields.Schema}, true
}

// rank returns the candidates that have words of the query, the best
// first and at most limit of them. Candidates with the same score are in
// the order of their names.
func rank(candidates []candidate, query string, limit int) []candidate {
	counting := &tally{terms: termsOf(query)}
	width := len(counting.terms)

	if width == 0 || len(candidates) == 0 || limit <= 0 {
		return nil
	}

	// One row per candidate: how often it has each word of the query.
	counts, lengths := make([]int32, len(candidates)*width), make([]int32, len(candidates))

	var total int64

	for index, entry := range candidates {
		lengths[index] = counting.read(entry, counts[index*width:(index+1)*width])
		total += int64(lengths[index])
	}

	weights := rarity(counts, width, len(candidates))
	average := max(1, float64(total)/float64(len(candidates)))
	hits := make([]hit, 0, len(candidates))

	for index := range candidates {
		if points := score(counts[index*width:(index+1)*width], weights, float64(lengths[index])/average); points > 0 {
			hits = append(hits, hit{index: index, points: points})
		}
	}

	slices.SortFunc(hits, func(left, right hit) int {
		return cmp.Or(cmp.Compare(right.points, left.points), cmp.Compare(candidates[left.index].name, candidates[right.index].name))
	})

	best := make([]candidate, 0, min(limit, len(hits)))
	for _, found := range hits[:min(limit, len(hits))] {
		best = append(best, candidates[found.index])
	}

	return best
}

// hit is a candidate with its score, in millionths.
type hit struct {
	index  int
	points int64
}

// rarity returns how much each word of the query tells candidates apart:
// the less of them have it, the more. It is the IDF of BM25, which is
// never negative.
func rarity(counts []int32, width, candidates int) []float64 {
	weights := make([]float64, width)

	for term := range width {
		having := 0

		for at := term; at < len(counts); at += width {
			if counts[at] > 0 {
				having++
			}
		}

		weights[term] = math.Log(1 + (float64(candidates-having)+0.5)/(float64(having)+0.5))
	}

	return weights
}

// score is the BM25 score of one candidate, in millionths. relative is
// its length compared to the average one: a word counts for less in a
// long text.
func score(counts []int32, weights []float64, relative float64) int64 {
	damping := saturation * (1 - lengthShare + float64(lengthShare*relative))

	var sum float64

	for term, units := range counts {
		if units == 0 {
			continue
		}

		// The conversions keep a processor from merging a product with
		// the sum after it, which would round differently.
		frequency := float64(units) / weightUnit
		sum += float64(weights[term] * float64(frequency*(saturation+1)/(frequency+damping)))
	}

	return int64(math.Round(sum * scoreUnit))
}

// tally counts the words of a query in the texts of tools.
type tally struct {
	terms   [][]byte
	walking words

	// schema is where the properties of one input schema are read into.
	// It is emptied and used again for the next one.
	schema struct {
		Properties map[string]parameter `json:"properties"`
	}
}

// read counts the words of the query in everything a search knows about
// a candidate, into one row, and returns how many words the candidate
// has.
func (counting *tally) read(entry candidate, row []int32) int32 {
	length := counting.count(entry.name, weightName, row)
	length += counting.count(entry.title, weightTitle, row)
	length += counting.count(entry.description, weightDescription, row)

	if len(entry.schema) == 0 {
		return length
	}

	clear(counting.schema.Properties)

	// A property that is no object has no description.
	_ = json.Unmarshal(entry.schema, &counting.schema)

	// Whole numbers add up to the same in any order.
	for name, described := range counting.schema.Properties {
		length += counting.count(name, weightParameter, row)
		length += counting.count(described.Description, weightExplanation, row)
	}

	return length
}

// count adds what a text has of the words of the query to the row, and
// returns how many words the text has.
func (counting *tally) count(text string, weight int32, row []int32) int32 {
	if len(text) > maxField {
		text = text[:maxField]
	}

	counting.walking.text, counting.walking.at = text, 0

	var length int32

	for counting.walking.next() {
		length++

		for term, wanted := range counting.terms {
			switch word := counting.walking.word; {
			case bytes.Equal(word, wanted):
				row[term] += weight
			case len(wanted) >= minPrefix && bytes.HasPrefix(word, wanted):
				row[term] += weight / 2
			}
		}
	}

	return length
}

// termsOf returns the different words of a query.
func termsOf(query string) [][]byte {
	if len(query) > maxQuery {
		query = query[:maxQuery]
	}

	var terms [][]byte

	walking := words{text: query}

	for len(terms) < maxTerms && walking.next() {
		if !slices.ContainsFunc(terms, func(known []byte) bool { return bytes.Equal(known, walking.word) }) {
			terms = append(terms, bytes.Clone(walking.word))
		}
	}

	return terms
}

// words walks the words of a text: lower case, split at everything that
// is no letter and no digit and where camelCase starts a new word, with a
// plural's ending taken off. Words of one letter and the commonest words
// of English are left out.
type words struct {
	text string
	at   int

	// word is the current word. It is valid until the next call.
	word []byte
}

// next moves to the next word and reports whether there is one.
func (walking *words) next() bool {
	for walking.raw() {
		walking.word = singular(walking.word)

		if len(walking.word) > 1 && !common(walking.word) {
			return true
		}
	}

	return false
}

// raw moves to the next run of letters and digits.
func (walking *words) raw() bool {
	walking.word = walking.word[:0]

	var before rune

	for walking.at < len(walking.text) {
		// Most of what tools say about themselves is ASCII.
		char, size := rune(walking.text[walking.at]), 1
		if char >= utf8.RuneSelf {
			char, size = utf8.DecodeRuneInString(walking.text[walking.at:])
		}

		inWord := len(walking.word) > 0

		switch {
		case !inWords(char):
			walking.at += size

			if inWord {
				return true
			}

			continue
		case inWord && walking.starts(before, char, walking.at+size):
			// The capital stays for the next word.
			return true
		}

		walking.word = utf8.AppendRune(walking.word, small(char))
		before = char
		walking.at += size
	}

	return len(walking.word) > 0
}

// starts reports whether a capital starts a new word: after anything
// that is no capital, as in `listIssues`, and before a small letter at
// the end of an abbreviation, as the S in `HTTPServer`.
func (walking *words) starts(before, char rune, after int) bool {
	if !capital(char) {
		return false
	}

	if !capital(before) {
		return true
	}

	following, _ := utf8.DecodeRuneInString(walking.text[after:])

	return unicode.IsLower(following)
}

// inWords reports whether a character is part of a word: a letter or a
// digit.
func inWords(char rune) bool {
	if char < utf8.RuneSelf {
		return 'a' <= char|0x20 && char|0x20 <= 'z' || '0' <= char && char <= '9'
	}

	return unicode.IsLetter(char) || unicode.IsDigit(char)
}

// capital reports whether a character is a capital letter.
func capital(char rune) bool {
	if char < utf8.RuneSelf {
		return 'A' <= char && char <= 'Z'
	}

	return unicode.IsUpper(char)
}

// small returns a letter in lower case.
func small(char rune) rune {
	if char < utf8.RuneSelf {
		if capital(char) {
			return char | 0x20
		}

		return char
	}

	return unicode.ToLower(char)
}

// singular takes the ending of a plural off a word, in place: `queries`
// is `query` and `issues` is `issue`, while `status` and `access` stay.
// A word on `ie` ends on `y` as its plural does, so that `cookie` finds
// `cookies`.
// It is the first step of the Porter stemmer and no more, because a
// stemmer that does more also merges words that mean different things.
func singular(word []byte) []byte {
	last := len(word) - 1

	switch {
	case last >= 3 && word[last] == 'e' && word[last-1] == 'i':
		word[last-1] = 'y'

		return word[:last]
	case last < 3 || word[last] != 's':
		return word
	case word[last-1] == 's' || word[last-1] == 'u':
		return word
	case word[last-1] == 'e' && word[last-2] == 'i':
		word[last-2] = 'y'

		return word[:last-1]
	default:
		return word[:last]
	}
}

// common reports whether a word says nothing about what a tool does.
func common(word []byte) bool {
	switch string(word) {
	case "an", "and", "are", "as", "at", "be", "by", "for", "from", "in", "is", "it", "of", "on", "or", "that", "the", "thi", "to", "with":
		return true
	default:
		return false
	}
}
