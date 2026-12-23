package execute

import (
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

// OpenAI's models differ in the parameters they take. One refuses a
// temperature, the next an effort that its successor has, and each names
// the parameter in its error:
//
//	{"error":{"code":"unsupported_parameter","param":"max_tokens", …}}
//	{"error":{"code":"unsupported_value","param":"reasoning.effort", …}}
//
// Coding agents send the same settings to every model, and a translated
// request carries settings of a model from another vendor. So such a
// refusal is answered with one more call without the parameter, and the
// event says what went. The same parameter is then left out for an hour
// without asking again.
// https://learn.microsoft.com/en-us/azure/foundry/openai/how-to/reasoning

const (
	// maxRefusedParams bounds the calls one request spends on finding out.
	maxRefusedParams = 3

	// tokenLimit is the old name of the limit for the output, and newLimit
	// the one that the models take that refuse the old.
	tokenLimit = "max_tokens"
	newLimit   = "max_completion_tokens"
)

// paramCodes are the codes of a refusal that names a parameter.
func paramCodes() []string {
	return []string{"unsupported_parameter", "unsupported_value", "unknown_parameter"}
}

// neededParams can't be left out: without them the request is another one.
func neededParams() []string {
	return []string{"model", "input", "messages", "tools", "stream", "store", "instructions", "prompt"}
}

// paramName is a parameter of the request itself, or one level below. A
// path into the conversation, such as `input[3].content`, isn't one.
var paramName = regexp.MustCompile(`^[a-z_]{1,40}(\.[a-z_]{1,40})?$`)

// refusedParam returns the parameter that an upstream in one of OpenAI's
// formats refused and that a second call can leave out.
func refusedParam(candidate decide.Candidate, status int, body []byte) string {
	if candidate.Format != protocol.FormatResponses && candidate.Format != protocol.FormatChat {
		return ""
	}

	if status != 400 && status != 422 {
		return ""
	}

	problem := gjson.GetBytes(body[:min(len(body), maxHint)], "error")
	name := problem.Get("param").String()

	if !slices.Contains(paramCodes(), problem.Get("code").String()) || !paramName.MatchString(name) || slices.Contains(neededParams(), name) {
		return ""
	}

	return name
}

// withoutRefused removes the parameters an upstream refused. The limit for
// the output isn't lost: it moves to its new name.
func (run *run) withoutRefused(object scan.Object, changes []scan.Change) []scan.Change {
	for _, name := range run.refused {
		change, found := object.Removal(name)
		if !found || slices.ContainsFunc(changes, func(other scan.Change) bool { return other.Name == change.Name }) {
			continue
		}

		changes = append(changes, change)
		run.drop(name)

		if name == tokenLimit && !object.Get(newLimit).Exists() && !slices.ContainsFunc(changes, func(other scan.Change) bool { return other.Name == newLimit }) {
			changes = append(changes, scan.Change{Name: newLimit, Raw: object.Get(tokenLimit).Raw})
		}
	}

	return changes
}

// paramLessons remembers which parameters a model at an upstream refused, so
// that only one request of an hour pays for finding out.
type paramLessons struct {
	mutex sync.Mutex
	known map[string]map[string]time.Time
}

func modelAt(candidate decide.Candidate) string {
	return candidate.Target.Upstream + "\n" + candidate.Target.ModelID + "\n" + string(candidate.Format)
}

// of returns the parameters that are still remembered, in a fixed order.
func (lessons *paramLessons) of(candidate decide.Candidate, now time.Time) []string {
	lessons.mutex.Lock()
	defer lessons.mutex.Unlock()

	var names []string

	for name, until := range lessons.known[modelAt(candidate)] {
		if now.Before(until) {
			names = append(names, name)
		}
	}

	slices.Sort(names)

	return names
}

func (lessons *paramLessons) learn(candidate decide.Candidate, name string, now time.Time) {
	lessons.mutex.Lock()
	defer lessons.mutex.Unlock()

	if lessons.known == nil || len(lessons.known) >= maxLessons {
		lessons.known = map[string]map[string]time.Time{}
	}

	key := modelAt(candidate)
	if lessons.known[key] == nil || len(lessons.known[key]) >= maxLessons {
		lessons.known[key] = map[string]time.Time{}
	}

	lessons.known[key][name] = now.Add(lessonTime)
}

// recall adds what this model is known to refuse to what the request
// leaves out.
func (run *run) recall(names []string) {
	for _, name := range names {
		if !slices.Contains(run.refused, name) {
			run.refused = append(run.refused, name)
		}
	}
}
