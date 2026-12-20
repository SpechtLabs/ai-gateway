package mockprovider

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

// keptBytes limits the bodies a provider keeps for searching.
const keptBytes = 256 << 20

// Received is what a provider remembers about a call.
type Received struct {
	// Time is when the call arrived.
	Time time.Time `json:"time"`

	// Path is the API path, with the provider's name.
	Path string `json:"path"`

	// Format is messages, count_tokens, responses, compact, chat or systemone.
	Format string `json:"format"`

	// Model is what the gateway sent.
	Model string `json:"model"`

	// Status is the status of the answer, or 0 if there was none yet.
	Status int `json:"status"`

	// BodyHash is the SHA-256 of the body.
	BodyHash string `json:"bodyHash"`

	// Fields lists the names of the top-level fields, sorted.
	Fields []string `json:"fields"`

	// APIKey is what the gateway logged in with.
	APIKey string `json:"apiKey"`

	// Headers lists the names of all headers, sorted.
	Headers []string `json:"headers"`

	// Contains answers `?contains=`.
	Contains *bool `json:"contains,omitempty"`

	body []byte
}

func newReceived(request *http.Request, format string, body []byte, now time.Time) *Received {
	hash := sha256.Sum256(body)
	received := &Received{
		Time: now, Path: request.URL.Path, Format: format, BodyHash: hex.EncodeToString(hash[:]), Fields: []string{},
		APIKey: request.Header.Get("X-Api-Key"), body: body,
	}

	for name := range request.Header {
		received.Headers = append(received.Headers, name)
	}

	slices.Sort(received.Headers)

	return received
}

// describe notes the model and the names of the fields. Both are copied:
// what gjson returns is a piece of the body it parsed, and the entry stays
// in the log long after its body is let go.
func (received *Received) describe(body gjson.Result) {
	received.Model = strings.Clone(body.Get("model").String())

	for name := range body.Map() {
		received.Fields = append(received.Fields, strings.Clone(name))
	}

	slices.Sort(received.Fields)
}

// log is the list of calls.
type log struct {
	received []*Received
	bytes    int

	// forgotten counts the calls whose bodies had to go.
	forgotten int
}

func (log *log) add(received *Received) {
	log.received = append(log.received, received)
	log.bytes += len(received.body)

	for log.bytes > keptBytes {
		oldest := log.received[log.forgotten]
		log.bytes -= len(oldest.body)
		oldest.body = nil
		log.forgotten++
	}
}

// list returns a copy. With a marker, every entry says whether its body
// contained it.
func (log *log) list(marker string) []Received {
	calls := make([]Received, 0, len(log.received))

	for _, received := range log.received {
		entry := *received
		if marker != "" {
			found := bytes.Contains(received.body, []byte(marker))
			entry.Contains = &found
		}

		calls = append(calls, entry)
	}

	return calls
}

// recorder notes the status of an answer.
type recorder struct {
	http.ResponseWriter

	provider *provider
	received *Received
}

// WriteHeader implements http.ResponseWriter.
func (recorder *recorder) WriteHeader(status int) {
	recorder.note(status)
	recorder.ResponseWriter.WriteHeader(status)
}

// Write implements http.ResponseWriter.
func (recorder *recorder) Write(content []byte) (int, error) {
	recorder.note(http.StatusOK)

	return recorder.ResponseWriter.Write(content)
}

// Unwrap lets http.ResponseController flush.
func (recorder *recorder) Unwrap() http.ResponseWriter { return recorder.ResponseWriter }

func (recorder *recorder) note(status int) {
	recorder.provider.mutex.Lock()
	defer recorder.provider.mutex.Unlock()

	if recorder.received.Status == 0 {
		recorder.received.Status = status
	}
}
