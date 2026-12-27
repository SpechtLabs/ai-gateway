package execute

import (
	"bytes"
	"errors"
	"net/http"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/spechtlabs/ai-gateway/pkg/envelope/convert"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/seal"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/identity/client"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/chat"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/translate"
	"github.com/spechtlabs/ai-gateway/pkg/websearch/intercept"
)

// prepared is a request as one upstream gets it.
type prepared struct {
	body       []byte
	direction  translate.Direction
	translated bool
	response   translate.ResponseOptions

	// plainTools are tools whose messages stay readable.
	plainTools []string

	// hideUsage is set when the gateway asked for the usage of a stream and
	// the client didn't.
	hideUsage bool

	// search holds the settings of the web search tool, if the gateway
	// serves it.
	search    intercept.Settings
	searching bool

	// source is the body in the client's format, before it was translated.
	// A search goes on from there.
	source []byte
}

func (prepared prepared) error(status int, body []byte) []byte {
	return translate.ErrorBody(prepared.direction, status, body)
}

// prepare makes the body for an upstream, always from the client's original:
// it replaces encrypted content the upstream can't read, translates if the
// formats differ, and sets the few fields the gateway decides.
func (executor *Executor) prepare(run *run, candidate decide.Candidate) (prepared, *outcome) {
	request := run.job.Request
	result := prepared{body: run.body, direction: translate.Direction{Client: request.Format, Upstream: candidate.Format}}

	if executor.converter != nil && request.Format != protocol.FormatSystemOne {
		body, report, convertErr := executor.converter.Request(convert.Request{
			Format: request.Format, Body: run.body, UserID: run.job.Principal.ID, Target: candidate.Target.Origin,
			Everything: run.everything, PlainArguments: !executor.keepEncrypted && !candidate.Target.GPT,
		})
		if convertErr != nil {
			return prepared{}, unsuitable(convertErr)
		}

		result.body, result.plainTools = body, report.PlainTools
		run.event.Converted = report.Converted()
	}

	run.recall(executor.paramLessons.of(candidate, executor.clock()))

	run.unsure = run.unproven(candidate, result.body)
	if run.unsure != "" && executor.lessons.knows(lesson(candidate, run.unsure), executor.clock()) {
		run.plain = true
	}

	run.rewritten, run.event.Dropped = false, nil

	if failed := executor.replaceSearch(run, candidate, &result); failed != nil {
		return prepared{}, failed
	}

	result.source = result.body

	if failed := executor.finish(run, candidate, &result); failed != nil {
		return prepared{}, failed
	}

	if result.translated {
		var limit int64
		if candidate.Format == protocol.FormatMessages && request.MaxOutput == 0 {
			limit = executor.defaultOutput(run, candidate)
		}

		run.tracing.translated(request.Format, candidate.Format, limit)
	}

	return result, nil
}

// finish turns a body in the client's format into what the upstream gets.
func (executor *Executor) finish(run *run, candidate decide.Candidate, result *prepared) *outcome {
	request := run.job.Request
	refused := func(problem humane.Error) *outcome {
		return &outcome{failure: &protocol.Failure{Status: http.StatusBadRequest, Final: true, Code: protocol.CodeUnsupportedRequest, Problem: problem}}
	}

	if candidate.Format != request.Format {
		translated, translateErr := translate.NewRequest(result.direction, result.body, translate.Options{
			Model: candidate.Target.ModelID, DefaultMaxOutput: executor.defaultOutput(run, candidate), Cache: true,
		})
		if translateErr != nil {
			return refused(translateErr)
		}

		result.body, result.translated, result.response = translated.Body, true, translated.Response
		result.response.Created = run.job.ReceivedAt.Unix()
		// OpenAI's SDKs take the final response from the last event. Codex
		// doesn't read it, and has the longest answers.
		result.response.RepeatOutput = run.job.Client.Name != client.Codex

		for _, name := range translated.Dropped {
			run.drop(name)
		}
	}

	if fitErr := run.fit(candidate, result); fitErr != nil {
		return refused(fitErr)
	}

	edited, editErr := edit(run, candidate, result)
	if editErr != nil {
		return refused(editErr)
	}

	result.body = edited

	return nil
}

// defaultOutput is the limit for translated requests without one, which
// some formats need.
func (executor *Executor) defaultOutput(run *run, candidate decide.Candidate) int64 {
	limit := executor.maxOutputs[run.job.Decision.Model]
	if limit == 0 {
		limit = assumedMaxOutput
	}

	if most := candidate.Target.MaxOutput; most > 0 {
		limit = min(limit, most)
	}

	return limit
}

// unsuitable explains encrypted content that can't go to this upstream.
// Another one may be able to read it, but nobody may read another person's.
func unsuitable(convertErr humane.Error) *outcome {
	failed := &outcome{failure: &protocol.Failure{Status: http.StatusBadRequest, Final: true, Code: protocol.CodeUnsupportedRequest, Problem: convertErr}}
	_, failed.final = errors.AsType[*seal.UserError](convertErr)

	return failed
}

// edit sets the model, removes what the upstream rejects and forbids it to
// store the answer.
func edit(run *run, candidate decide.Candidate, result *prepared) ([]byte, humane.Error) {
	object, parseErr := parsed(run, result.body)
	if parseErr != nil {
		return nil, parseErr
	}

	changes := []scan.Change{scan.Text("model", candidate.Target.ModelID)}

	changes = append(changes, drop(run, candidate, object)...)
	changes = run.withoutRefused(object, changes)

	run.dropsBound = false

	if (run.redacted || run.rewritten) && candidate.Format == protocol.FormatMessages && bytes.Contains(result.body, []byte(`"signature"`)) {
		if change, possible := dropBound(object); possible {
			changes = append(changes, change)
			run.dropsBound = true
		}
	}

	changes = append(changes, betas(run, candidate, object, result.translated)...)

	generate := run.job.Operation == protocol.OperationGenerate || run.job.Operation == ""

	automatic := candidate.Target.NoAutoCache && candidate.Format == protocol.FormatMessages && object.Get(cacheField).IsObject()

	switch {
	case automatic:
		changes = append(changes, run.cached(explicitPoints(object))...)
		run.drop(cacheField)
	case generate && candidate.Target.CachePoints && !result.translated && candidate.Format == protocol.FormatMessages:
		changes = append(changes, run.cached(cachePoints(object))...)
	}

	if generate && (candidate.Format == protocol.FormatResponses || (candidate.Format == protocol.FormatChat && object.Get("store").Bool())) {
		changes = append(changes, scan.Change{Name: "store", Raw: "false"})
	}

	if candidate.Format == protocol.FormatChat {
		changes = append(changes, chatFields(run, candidate, object, result)...)
	}

	return object.Edit(changes...), nil
}

// chatFields are the changes that only Chat Completions needs.
func chatFields(run *run, candidate decide.Candidate, object scan.Object, result *prepared) []scan.Change {
	var changes []scan.Change

	// The newer models refuse the old name: "Unsupported parameter:
	// 'max_tokens' is not supported with this model."
	if limit := object.Get("max_tokens"); limit.Exists() && candidate.Target.GPT {
		changes = append(changes, scan.Change{Name: "max_tokens"})

		if !object.Get("max_completion_tokens").Exists() {
			changes = append(changes, scan.Change{Name: "max_completion_tokens", Raw: limit.Raw})
		}
	}

	if run.job.Request.Stream && !object.Get("stream_options").Get("include_usage").Bool() {
		changes = append(changes, scan.Change{Name: "stream_options", Raw: chat.IncludeUsage})
		result.hideUsage = !result.translated
	}

	return changes
}

// encryptedReasoning is what a request in the Responses format lists in
// `include` to get the reasoning back.
const encryptedReasoning = "reasoning.encrypted_content"

// drop removes what the upstream rejects: the parameters a `drop` rule of
// the policy about translation names, metadata it has no place for, and
// the reasoning effort for a model that doesn't reason. The event says
// what went, since the client isn't told.
func drop(run *run, candidate decide.Candidate, object scan.Object) []scan.Change {
	var changes []scan.Change

	remove := func(name string) {
		change, found := object.Removal(name)
		// Two paths into the same field would undo each other.
		if !found || slices.ContainsFunc(changes, func(other scan.Change) bool { return other.Name == change.Name }) {
			return
		}

		changes = append(changes, change)
		run.drop(name)
	}

	for _, name := range candidate.Target.Drops(candidate.Format) {
		remove(name)
	}

	for _, dropped := range candidate.Translation.Dropped {
		for _, name := range dropped.Params {
			remove(name)
		}
	}

	if candidate.Target.LimitsMetadata && candidate.Format == protocol.FormatMessages && unfit(object.Get("metadata")) &&
		!slices.ContainsFunc(changes, func(change scan.Change) bool { return change.Name == "metadata" }) {
		changes = append(changes, scan.Change{Name: "metadata"})
		run.drop("metadata")
	}

	if candidate.Target.NoReasoning && candidate.Format == protocol.FormatResponses {
		if change, found := withoutReasoning(object.Get("include")); found {
			changes = append(changes, change)
			run.drop("include." + encryptedReasoning)
		}
	}

	return changes
}

// withoutReasoning takes the request for encrypted reasoning out of
// `include`. A model that doesn't reason refuses a request that has it.
func withoutReasoning(include gjson.Result) (scan.Change, bool) {
	if !include.IsArray() {
		return scan.Change{}, false
	}

	kept, found := make([]string, 0, len(include.Array())), false

	for _, entry := range include.Array() {
		if entry.String() == encryptedReasoning {
			found = true

			continue
		}

		kept = append(kept, entry.Raw)
	}

	return scan.Change{Name: "include", Raw: "[" + strings.Join(kept, ",") + "]"}, found
}

// parsed returns the fields of the body for the upstream. Most requests go
// out as the client sent them, and those were read once already: reading
// 400 kB again takes longer than everything else the gateway does.
func parsed(run *run, body []byte) (scan.Object, humane.Error) {
	if known := run.job.Request.Body; same(known.Source(), body) {
		return known, nil
	}

	return scan.Parse(body)
}

// same reports whether two slices are the same memory.
func same(first, second []byte) bool {
	return len(first) > 0 && len(first) == len(second) && &first[0] == &second[0]
}

// bindingBeta lets a request say what happens to reasoning that belongs to
// another version of the conversation.
// https://platform.claude.com/docs/en/api/errors
const bindingBeta = "thinking-binding-controls-2026-08-01"

// dropBound asks Claude to leave out reasoning that doesn't fit the prompt
// anymore, because the gateway replaced something in it. The default is to
// refuse the request.
func dropBound(object scan.Object) (scan.Change, bool) {
	thinking := object.Get("thinking")
	if thinking.Exists() && thinking.Get("type").String() != "adaptive" {
		return scan.Change{}, false
	}

	raw := thinking.Raw
	if raw == "" {
		raw = `{"type":"adaptive"}`
	}

	changed, setErr := sjson.Set(raw, "block_binding.prefix_mismatch_behavior", "drop_block")

	return scan.Change{Name: "thinking", Raw: changed}, setErr == nil
}
