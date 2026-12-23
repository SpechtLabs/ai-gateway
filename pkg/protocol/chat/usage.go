package chat

import (
	"bytes"
	"cmp"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/openai"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/sse"
)

// IncludeUsage is the value of `stream_options` that makes a provider report
// the usage of a stream.
const IncludeUsage = `{"include_usage":true}`

// Meter reads the token usage out of a response while it passes through.
type Meter struct {
	usage      cost.Usage
	reported   bool
	failed     string
	ended      bool
	deltaBytes int64
	tap        *sse.Tap
}

var _ protocol.Meter = (*Meter)(nil)

// NewMeter implements protocol.Codec.
func (Codec) NewMeter() protocol.Meter {
	meter := &Meter{}
	meter.tap = sse.NewTap(meter.event)

	return meter
}

// Feed implements protocol.Meter.
func (meter *Meter) Feed(chunk []byte) { meter.tap.Feed(chunk) }

// Whole implements protocol.Meter.
func (meter *Meter) Whole(body []byte) { meter.take(gjson.GetBytes(body, "usage")) }

// Usage implements protocol.Meter.
func (meter *Meter) Usage() (cost.Usage, bool) {
	usage := meter.usage
	if !meter.reported {
		usage.Output = cost.TokensOf(meter.deltaBytes)
	}

	return usage, meter.reported
}

// Reported implements protocol.Meter.
func (meter *Meter) Reported() bool { return meter.reported }

// Shares implements protocol.Meter. The format has one model for an answer.
func (*Meter) Shares() []protocol.Share { return nil }

// Failed implements protocol.Meter.
func (meter *Meter) Failed() string { return meter.failed }

// Ended reports whether the stream said that it is complete. Some providers
// behind Chat Completions end a stream properly and report no usage, even
// when asked for it: the answer is whole then, and only its tokens have to
// be estimated.
func (meter *Meter) Ended() bool { return meter.ended }

// Model implements protocol.Meter. OpenAI answers with the model that was
// asked.
func (*Meter) Model() string { return "" }

func (meter *Meter) event(data []byte) {
	if !scan.Valid(data) {
		meter.ended = meter.ended || bytes.Equal(bytes.TrimSpace(data), []byte("[DONE]"))

		return
	}

	event := gjson.ParseBytes(data)
	meter.take(event.Get("usage"))

	if problem := event.Get("error"); problem.Exists() && problem.Type != gjson.Null {
		meter.failed = cmp.Or(problem.Get("type").String(), problem.Get("code").String(), "error")
	}

	for _, choice := range event.Get("choices").Array() {
		delta := choice.Get("delta")
		for _, name := range []string{"content", "reasoning", "reasoning_content", "refusal"} {
			meter.deltaBytes += int64(len(delta.Get(name).String()))
		}

		for _, call := range delta.Get("tool_calls").Array() {
			meter.deltaBytes += int64(len(call.Get("function.arguments").String()))
		}
	}
}

// take reads the usage. Cached input is part of `prompt_tokens` here, and
// separate in cost.Usage.
func (meter *Meter) take(usage gjson.Result) {
	if !usage.IsObject() {
		return
	}

	meter.reported = true
	meter.usage = cost.Usage{}

	prompt := usage.Get("prompt_tokens").Int()

	openai.Set(&meter.usage.CacheRead, usage.Get("prompt_tokens_details.cached_tokens"))
	openai.Set(&meter.usage.CacheWrite, usage.Get("prompt_tokens_details.cache_write_tokens"))

	meter.usage.Input = max(0, prompt-meter.usage.CacheRead-meter.usage.CacheWrite)

	// Some providers leave reasoning out of the completion. It is in the
	// total.
	meter.usage.Output = max(usage.Get("completion_tokens").Int(), usage.Get("total_tokens").Int()-prompt)
}

// UsageFilter removes the usage from a stream when the client didn't ask for
// it. It comes in a chunk without choices, which some clients don't expect.
type UsageFilter struct {
	pending []byte
}

// Whole returns a complete answer unchanged.
func (*UsageFilter) Whole(body []byte) ([]byte, error) { return body, nil }

// Feed returns the next bytes without the usage.
func (filter *UsageFilter) Feed(chunk []byte) []byte {
	filter.pending = append(filter.pending, chunk...)

	var passed []byte

	for {
		end, length := eventEnd(filter.pending)
		if end < 0 {
			return passed
		}

		event := filter.pending[:end+length]
		if !onlyUsage(event) {
			passed = append(passed, event...)
		}

		filter.pending = filter.pending[end+length:]
	}
}

// Close returns what is left.
func (filter *UsageFilter) Close() []byte { return filter.pending }

func eventEnd(stream []byte) (int, int) {
	unix, windows := bytes.Index(stream, []byte("\n\n")), bytes.Index(stream, []byte("\r\n\r\n"))
	if windows >= 0 && (unix < 0 || windows < unix) {
		return windows, len("\r\n\r\n")
	}

	return unix, len("\n\n")
}

func onlyUsage(event []byte) bool {
	data, isData := bytes.CutPrefix(bytes.TrimSpace(event), []byte("data:"))
	if !isData || !scan.Valid(data) {
		return false
	}

	chunk := gjson.ParseBytes(data)

	return chunk.Get("usage").IsObject() && chunk.Get("choices.#").Int() == 0
}
