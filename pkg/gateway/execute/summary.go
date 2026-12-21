package execute

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/codecs"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

const (
	// summaryTimeout bounds the extra call. Without a summary, the
	// compaction still works, but only at its own provider.
	summaryTimeout = 2 * time.Minute

	// summaryInstruction ends the conversation in the extra call.
	summaryInstruction = `[{"type":"input_text","text":"Summarize this conversation for another assistant that continues the work and can't see it. ` +
		`Include the user's goals and instructions, decisions and their reasons, the state of the work, file names, commands, open problems and the next step. ` +
		`Keep exact names, values and paths. Write plain text only."}]`
)

// newSummary returns a function that writes a portable summary of the
// conversation, or nil when the request can't lead to a compaction. The
// provider's own compaction is the only copy of the earlier conversation and
// nobody else can read it, so without a summary the session is stranded when
// this provider goes away.
func (executor *Executor) newSummary(ctx context.Context, run *run, candidate decide.Candidate, prepared prepared) func() string {
	if executor.converter == nil || candidate.Format != protocol.FormatResponses || !run.compacts() {
		return nil
	}

	return func() string {
		summaryCtx, cancel := context.WithTimeout(ctx, summaryTimeout)
		defer cancel()

		text, status := executor.summarize(summaryCtx, run, candidate, prepared.body)
		if text == "" {
			executor.logger.Ctx(ctx).Warn("compaction has no portable summary, so the session can't move to another provider",
				zap.String("request_id", run.job.RequestID), zap.String("upstream", candidate.Target.Upstream), zap.Int("status", status))
		}

		return text
	}
}

// compacts reports whether the answer can contain a compaction.
func (run *run) compacts() bool {
	return run.job.Operation == protocol.OperationCompact ||
		bytes.Contains(run.body, []byte(`"context_management"`)) || bytes.Contains(run.body, []byte(`"compaction_trigger"`))
}

func (executor *Executor) summarize(ctx context.Context, run *run, candidate decide.Candidate, body []byte) (string, int) {
	question, parseErr := summaryRequest(body)
	if parseErr != nil {
		return "", 0
	}

	call := executor.newCall(run, candidate, question)
	call.Operation, call.Stream = protocol.OperationGenerate, false

	if run.recording != nil {
		run.recording.Sent(question)
	}

	response, callErr := executor.providers[candidate.Target.Upstream].Call(ctx, call)
	if callErr != nil {
		return "", 0
	}

	defer func() { _ = response.Body.Close() }()

	answer, readErr := io.ReadAll(io.LimitReader(response.Body, maxWhole))
	if readErr != nil || response.Status != http.StatusOK {
		return "", response.Status
	}

	meter := codecs.For(protocol.FormatResponses).NewMeter()
	meter.Whole(answer)
	run.charge(candidate, meter, len(question), false)

	var text strings.Builder

	for _, item := range gjson.GetBytes(answer, "output").Array() {
		for _, part := range item.Get("content").Array() {
			if part.Get("type").String() == "output_text" {
				text.WriteString(part.Get("text").String())
			}
		}
	}

	return text.String(), response.Status
}

// summaryRequest turns a request into one that asks for a summary.
func summaryRequest(body []byte) ([]byte, error) {
	object, parseErr := scan.Parse(body)
	if parseErr != nil {
		return nil, parseErr
	}

	items := make([]string, 0, 64)

	if input := object.Get("input"); input.IsArray() {
		for _, item := range input.Array() {
			if item.Get("type").String() != "compaction_trigger" {
				items = append(items, item.Raw)
			}
		}
	} else if input.Exists() {
		items = append(items, `{"type":"message","role":"user","content":`+input.Raw+`}`)
	}

	items = append(items, `{"type":"message","role":"user","content":`+summaryInstruction+`}`)
	changes := []scan.Change{
		{Name: "input", Raw: "[" + strings.Join(items, ",") + "]"}, {Name: "max_output_tokens", Raw: "8000"}, {Name: "store", Raw: "false"},
	}

	for _, name := range []string{"stream", "stream_options", toolsField, "tool_choice", "parallel_tool_calls", "max_tool_calls", "context_management", "text", "include"} {
		changes = append(changes, scan.Change{Name: name})
	}

	return object.Edit(changes...), nil
}

// meteredBody counts the tokens of a response that somebody else reads.
type meteredBody struct {
	io.ReadCloser

	meter   protocol.Meter
	stream  bool
	content []byte
}

// Read implements io.Reader.
func (body *meteredBody) Read(buffer []byte) (int, error) {
	count, readErr := body.ReadCloser.Read(buffer)

	if body.stream {
		body.meter.Feed(buffer[:count])
	} else {
		body.content = append(body.content, buffer[:count]...)
		if readErr != nil {
			body.meter.Whole(body.content)
		}
	}

	return count, readErr //nolint:wrapcheck // io.Reader has to return io.EOF as it is.
}

// searchCost is what the gateway's own searches cost.
func (search *Search) searchCost(count int) cost.Micros {
	return search.Price * cost.Micros(count)
}
