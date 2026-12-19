package mockprovider

import (
	"crypto/sha256"
	"regexp"
	"strings"

	"github.com/tidwall/gjson"
)

// The usage that tests can rely on.
const (
	// InputTokens is new input, if the usage is fixed.
	InputTokens = 100

	// CacheReadTokens is input from the cache, if the usage is fixed.
	CacheReadTokens = 1000

	// TokensPerChunk is the output of each piece.
	TokensPerChunk = 2
)

const (
	// bytesPerToken turns a length into tokens.
	bytesPerToken = 4

	// maxConversations limits the memory for the cache.
	maxConversations = 1000
)

// tokens is the input of a call. The three parts add up to all of it.
type tokens struct {
	input, cacheRead, cacheWrite int
}

// fresh is the part that wasn't in the cache.
func (tokens tokens) fresh() int { return tokens.input + tokens.cacheWrite }

func (tokens tokens) total() int { return tokens.fresh() + tokens.cacheRead }

// cache keeps the last input of every conversation. Real providers cache only
// from about 1,000 tokens on. This one always does, so tests can be short.
type cache map[[sha256.Size]byte]string

// measure counts the input. What is the same as at the start of the previous
// call counts as cached. Call remember if the request is accepted.
func (cache cache) measure(format format, body gjson.Result, fixed bool) (usage tokens, remember func()) {
	if fixed {
		return tokens{input: InputTokens, cacheRead: CacheReadTokens}, func() {}
	}

	prompt, opening := format.prompt(body)
	_, anthropic := format.(messages)
	if anthropic {
		// The markers move on every turn and are not part of the input.
		unmarked := cacheMarker().ReplaceAllString(prompt, "")
		marked := len(unmarked) < len(prompt) || body.Get("cache_control").IsObject()
		prompt, opening = unmarked, cacheMarker().ReplaceAllString(opening, "")

		if !marked {
			return tokens{input: tokensOf(len(prompt))}, func() {}
		}
	}

	key := sha256.Sum256([]byte(format.name() + "\x00" + body.Get("model").String() + "\x00" + opening))
	cached := commonPrefix(cache[key], prompt) / bytesPerToken
	usage = tokens{input: tokensOf(len(prompt)) - cached, cacheRead: cached}

	if anthropic {
		usage.input, usage.cacheWrite = 0, usage.input
	}

	return usage, func() {
		if len(cache) >= maxConversations {
			clear(cache)
		}

		cache[key] = prompt
	}
}

func cacheMarker() *regexp.Regexp {
	return regexp.MustCompile(`,\s*"cache_control"\s*:\s*\{[^{}]*\}|"cache_control"\s*:\s*\{[^{}]*\}\s*,?`)
}

func tokensOf(length int) int { return (length + bytesPerToken - 1) / bytesPerToken }

func commonPrefix(one, other string) int {
	length := min(len(one), len(other))
	for index := range length {
		if one[index] != other[index] {
			return index
		}
	}

	return length
}

// raws joins fields of a request as they are.
func raws(body gjson.Result, names ...string) string {
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, body.Get(name).Raw)
	}

	return strings.Join(parts, "\n")
}
