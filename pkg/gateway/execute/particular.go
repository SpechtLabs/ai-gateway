package execute

import (
	"bytes"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// Providers that resell a model have rules its vendor doesn't have: they
// refuse a field, a beta or a tool that is right in the vendor's own API.
// Not all of these are documented. Such a refusal says nothing about what
// another provider does, so it doesn't end the request like other errors
// about the request do:
//
//  1. If the request has parts nobody has seen this provider accept, the
//     same upstream is called again without them.
//  2. If that doesn't help either, the request moves to another upstream.

// complaints are the ways to word such a refusal, and how the decision names
// it. The provider's own words can repeat parts of the prompt and are never
// kept. All words of an entry have to be in the error.
func complaints() []struct {
	name  string
	words []string
} {
	return []struct {
		name  string
		words []string
	}{
		{"the request's metadata", []string{"request metadata"}},
		{"a tool whose name is reserved", []string{"reserved for use by this model"}},
		{"a tool type", []string{"tool type", "not supported"}},
		{"a tool type", []string{"input tag", "expected tags"}},
		{"a beta", []string{"invalid beta"}},
		{"a beta", []string{"beta", "not supported"}},
		{"a beta", []string{"unexpected value", "beta"}},
		{"a field it doesn't know", []string{"extra inputs are not permitted"}},
	}
}

// complaint returns what a provider that resells the model refused, or
// nothing if the error is one that others would give as well.
func complaint(candidate decide.Candidate, status int, body []byte) string {
	if !candidate.Target.Resold {
		return ""
	}

	// The providers allow requests of different sizes: Bedrock about 20 MB,
	// Anthropic's own API 128 MB.
	// https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_InvokeModel.html
	// https://platform.claude.com/docs/en/api/errors
	if status == http.StatusRequestEntityTooLarge {
		return "a request of this size"
	}

	if status != http.StatusBadRequest && status != http.StatusUnprocessableEntity {
		return ""
	}

	plain := bytes.ToLower(body)

	for _, known := range complaints() {
		if !slices.ContainsFunc(known.words, func(word string) bool { return !bytes.Contains(plain, []byte(word)) }) {
			return known.name
		}
	}

	return ""
}

// provenBetas are the betas that others have seen Bedrock's runtime endpoint
// accept in the Messages API. AWS documents none. A second attempt keeps
// only these.
//
// Read on 2026-12-21:
// https://github.com/Agenta-AI/agenta/pull/8777
// https://github.com/can1357/oh-my-pi/pull/13311
func provenBetas() []string {
	return []string{
		"claude-code-20250219", "interleaved-thinking-2025-05-14", "context-management-2025-06-27", "inline-tools-2026-09-15",
		"effort-2025-11-24", "fine-grained-tool-streaming-2025-05-14", "context-1m-2025-08-07",
		"mid-conversation-output-config-2026-07-01", "compact-2026-09-04", bindingBeta,
	}
}

// unproven names the parts of a request in Anthropic's format that the
// upstream may refuse, as one text. It is empty if there are none, and then
// a second attempt would be the same as the first.
func (run *run) unproven(candidate decide.Candidate, body []byte) string {
	if !candidate.Target.Resold || candidate.Format != protocol.FormatMessages {
		return ""
	}

	var names []string

	if request := run.job.Request; request.Format == protocol.FormatMessages {
		asked := slices.Concat(listed(run.job.Header.Values(betaHeader)), texts(request.Body.Get(clientBetaField)), texts(request.Body.Get(betaField)))
		for _, name := range unique(asked) {
			if !slices.Contains(provenBetas(), name) && !missing(candidate, name) {
				names = append(names, name)
			}
		}
	}

	slices.Sort(names)

	// Anthropic lists strict tools for Bedrock, and its Messages API was
	// seen to refuse the field: "tools.0.custom.strict: Extra inputs are
	// not permitted".
	// https://platform.claude.com/docs/en/agents-and-tools/tool-use/strict-tool-use
	// https://github.com/can1357/oh-my-pi/issues/13604
	if bytes.Contains(body, []byte(`"strict"`)) {
		names = append(names, "strict")
	}

	return strings.Join(names, ",")
}

const (
	// lessonTime is how long a refusal is remembered. A provider that
	// learns a new beta is asked for it again after that.
	lessonTime = time.Hour

	// maxLessons bounds the memory, since clients choose what they send.
	maxLessons = 256
)

// lessons remembers which unproven parts an upstream refused, so that only
// one request of an hour pays for finding out. A conversation goes out with
// the same bytes either way, because its first attempts are all refused.
type lessons struct {
	mutex sync.Mutex
	until map[string]time.Time
}

func lesson(candidate decide.Candidate, unproven string) string {
	return candidate.Target.Upstream + "\n" + candidate.Target.ModelID + "\n" + unproven
}

func (lessons *lessons) knows(key string, now time.Time) bool {
	lessons.mutex.Lock()
	defer lessons.mutex.Unlock()

	return now.Before(lessons.until[key])
}

func (lessons *lessons) learn(key string, now time.Time) {
	lessons.mutex.Lock()
	defer lessons.mutex.Unlock()

	if lessons.until == nil || len(lessons.until) >= maxLessons {
		lessons.until = map[string]time.Time{}
	}

	// A request that knew the lesson already doesn't make it last longer.
	if !now.Before(lessons.until[key]) {
		lessons.until[key] = now.Add(lessonTime)
	}
}
