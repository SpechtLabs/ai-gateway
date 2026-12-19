// Package secret finds credentials in request bodies and replaces them by
// placeholders.
//
//	secret.go     the Scanner: finding and redacting
//	detectors.go  which secrets are known, and how each one looks
//	search.go     goes through a text once for all detectors
//	blocks.go     finds the texts in a JSON body
//	cache.go      remembers what earlier turns contained
//
// Agents send the whole conversation again in every turn, hundreds of
// kilobytes, so speed decides how this works. Every detector has a short
// fixed text to search for, and looks closer only around that. Blocks that
// were scanned before are only looked up.
//
// Signed thinking, encrypted content and base64 files are never searched:
// changing the first two makes the provider refuse the request.
package secret

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"
)

const (
	// defaultTimeLimit bounds detectors without a distinctive prefix, for
	// one body.
	defaultTimeLimit = 5 * time.Millisecond

	// cachedSize is the length from which looking a block up is worth it.
	// Shorter ones are scanned faster than they are found.
	cachedSize = 512

	// fingerprintLength is in hexadecimal digits.
	fingerprintLength = 16

	// placeholderLength is how many of them a placeholder shows.
	placeholderLength = 4
)

// Finding is one secret in a body. It never holds the secret.
type Finding struct {
	// Detector is the kind of secret, such as `aws-key`.
	Detector string

	// Fingerprint is the same whenever the same secret turns up. It is made
	// with a key, so nobody can check guesses against it.
	Fingerprint string

	// Location says where the secret is.
	Location Location

	// block is the string in the body, with its quotes, or the whole text.
	block span

	// plain is set when the block is a text without quotes.
	plain bool

	// match is inside the block, or inside its decoded text.
	match span

	// decoded is set when the match refers to the decoded text.
	decoded bool
}

// Placeholder is the text that replaces the secret.
func (finding Finding) Placeholder() string {
	return "[REDACTED:" + finding.Detector + ":" + finding.Fingerprint[:placeholderLength] + "]"
}

// Location is a place in a body.
type Location struct {
	// Field is the field at the top of the body, such as `messages`.
	Field string

	// Index is the position in that field, if it is a list.
	Index int

	// Offset is where in the body the text with the secret starts.
	Offset int
}

// Result is what a scan found.
type Result struct {
	// Findings are in the order of the body.
	Findings []Finding

	// Incomplete is set when the time limit stopped the detectors that have
	// one. All others always finish.
	Incomplete bool
}

// Scanner finds secrets. It is safe for concurrent use.
type Scanner struct {
	key       []byte
	disabled  []string
	cache     Cache
	clock     func() time.Time
	timeLimit time.Duration
	search    *search
}

// Option configures a Scanner.
type Option func(*Scanner)

// WithoutDetectors switches detectors off.
func WithoutDetectors(names []string) Option {
	return func(scanner *Scanner) { scanner.disabled = names }
}

// WithCache remembers scanned blocks. Without it, every block is scanned
// every time.
func WithCache(cache Cache) Option {
	return func(scanner *Scanner) { scanner.cache = cache }
}

// WithTimeLimit bounds the detectors without a distinctive prefix, for one
// body.
func WithTimeLimit(limit time.Duration) Option {
	return func(scanner *Scanner) { scanner.timeLimit = limit }
}

// WithClock replaces the clock for the time limit.
func WithClock(clock func() time.Time) Option {
	return func(scanner *Scanner) { scanner.clock = clock }
}

// New returns a scanner. The key makes the fingerprints. All replicas need
// the same one, and changing it changes every placeholder, which breaks the
// prompt caches of conversations that contain some.
func New(key []byte, options ...Option) *Scanner {
	scanner := &Scanner{key: slices.Clone(key), clock: time.Now, timeLimit: defaultTimeLimit}

	for _, option := range options {
		option(scanner)
	}

	scanner.search = newSearch(scanner.disabled)

	return scanner
}

// Detectors returns the names of all detectors, sorted.
func Detectors() []string {
	all := detectors()
	names := make([]string, 0, len(all))

	for _, detector := range all {
		names = append(names, detector.name)
	}

	slices.Sort(names)

	return slices.Compact(names)
}

// Version changes whenever the same block could give another result.
func (scanner *Scanner) Version() string {
	return scanner.search.version
}

// Scan searches the texts of a request body in any JSON format.
func (scanner *Scanner) Scan(body []byte) Result {
	var result Result

	limit := scanner.limit()

	for _, text := range blocks(body) {
		scanner.block(body, text, limit, &result)
	}

	result.Incomplete = limit.exceeded

	return result
}

// ScanText searches a plain text.
func (scanner *Scanner) ScanText(text []byte) Result {
	limit := scanner.limit()
	result := Result{}

	for _, found := range scanner.search.run(text, limit) {
		result.Findings = append(result.Findings, scanner.finding(text, found, Finding{block: span{end: len(text)}, plain: true}))
	}

	result.Incomplete = limit.exceeded

	return result
}

func (scanner *Scanner) limit() *timeLimit {
	return &timeLimit{clock: scanner.clock, limit: scanner.timeLimit}
}

// block searches one string of a body.
func (scanner *Scanner) block(body []byte, text block, limit *timeLimit, result *Result) {
	raw := body[text.start+1 : text.end-1]

	matches, known := scanner.lookup(raw)
	content, decoded := raw, false

	if !known || len(matches) > 0 {
		content, decoded = readable(raw)
	}

	if !known {
		matches = scanner.search.run(content, limit)

		// An unfinished search says nothing about the next time.
		if !limit.exceeded {
			scanner.remember(raw, matches)
		}
	}

	for _, found := range matches {
		result.Findings = append(result.Findings, scanner.finding(content, found, Finding{
			Location: Location{Field: text.field(body), Index: text.index, Offset: text.start},
			block:    text.span, decoded: decoded,
		}))
	}
}

func (scanner *Scanner) lookup(raw []byte) ([]Match, bool) {
	if scanner.cache == nil || len(raw) < cachedSize {
		return nil, false
	}

	return scanner.cache.Get(scanner.search.version, raw)
}

func (scanner *Scanner) remember(raw []byte, matches []Match) {
	if scanner.cache != nil && len(raw) >= cachedSize {
		scanner.cache.Put(scanner.search.version, raw, matches)
	}
}

// finding completes a finding with the fingerprint of the secret.
func (scanner *Scanner) finding(content []byte, found Match, finding Finding) Finding {
	code := hmac.New(sha256.New, scanner.key)
	// A hash never returns an error.
	_, _ = code.Write([]byte(found.Detector + "\x00" + normalize(string(content[found.Start:found.End]))))

	finding.Detector = found.Detector
	finding.Fingerprint = hex.EncodeToString(code.Sum(nil))[:fingerprintLength]
	finding.match = span{start: found.Start, end: found.End}

	return finding
}

// normalize removes line breaks, so that a private key has the same
// fingerprint as a file, in a message and in the arguments of a tool.
func normalize(value string) string {
	if !strings.ContainsAny(value, "\\\n") {
		return value
	}

	return strings.NewReplacer(`\n`, "", `\r`, "", `\`, "", "\n", "", "\r", "", " ", "").Replace(value)
}

// Redact replaces findings of this very body by their placeholders. All
// other bytes stay the same, and the result is the same every time.
func (scanner *Scanner) Redact(body []byte, findings []Finding) []byte {
	if len(findings) == 0 {
		return body
	}

	ordered := slices.Clone(findings)
	slices.SortStableFunc(ordered, func(left, right Finding) int {
		return cmp.Or(left.block.start-right.block.start, left.match.start-right.match.start)
	})

	result, position := make([]byte, 0, len(body)), 0

	for index := 0; index < len(ordered); {
		first, count := ordered[index], 1
		for index+count < len(ordered) && ordered[index+count].block == first.block {
			count++
		}

		result = append(result, body[position:first.block.start]...)
		result = append(result, redactBlock(body[first.block.start:first.block.end], ordered[index:index+count])...)
		position = first.block.end
		index += count
	}

	return append(result, body[position:]...)
}

// redactBlock replaces the findings of one string.
func redactBlock(raw []byte, findings []Finding) []byte {
	switch {
	case findings[0].decoded:
		content, _ := readable(raw[1 : len(raw)-1])

		return quote(splice(content, findings, 0))
	case findings[0].plain:
		return splice(raw, findings, 0)
	default:
		// The matches count from behind the opening quote.
		return splice(raw, findings, 1)
	}
}

// splice puts the placeholders into a text.
func splice(text []byte, findings []Finding, shift int) []byte {
	result, position := make([]byte, 0, len(text)), 0

	for _, finding := range findings {
		if finding.match.start+shift < position {
			continue
		}

		result = append(result, text[position:finding.match.start+shift]...)
		result = append(result, finding.Placeholder()...)
		position = finding.match.end + shift
	}

	return append(result, text[position:]...)
}
