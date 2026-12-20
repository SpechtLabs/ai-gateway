package responses

import (
	"cmp"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/openai"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/sse"
)

// Meter reads the token usage out of a response while it passes through.
type Meter struct {
	usage      cost.Usage
	reported   bool
	finished   bool
	failed     string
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
func (meter *Meter) Whole(body []byte) { meter.take(gjson.ParseBytes(body)) }

// Usage implements protocol.Meter. Without a final event, only the length of
// the output is known. The caller estimates the input.
func (meter *Meter) Usage() (cost.Usage, bool) {
	usage := meter.usage
	if !meter.finished {
		usage.Output = max(usage.Output, cost.TokensOf(meter.deltaBytes))
	}

	return usage, meter.finished
}

// Reported implements protocol.Meter.
func (meter *Meter) Reported() bool { return meter.reported }

// Shares implements protocol.Meter. The format has one model for an answer.
func (*Meter) Shares() []protocol.Share { return nil }

// Failed implements protocol.Meter.
func (meter *Meter) Failed() string { return meter.failed }

// Model implements protocol.Meter. OpenAI answers with the model that was
// asked.
func (*Meter) Model() string { return "" }

func (meter *Meter) event(data []byte) {
	event := gjson.ParseBytes(data)
	kind := event.Get("type").String()

	switch {
	case strings.HasSuffix(kind, ".delta"):
		meter.deltaBytes += int64(len(event.Get("delta").String()))
	case kind == "response.failed":
		meter.failed = cmp.Or(event.Get("response.error.code").String(), "failed")
		meter.take(event.Get("response"))
	case kind == "error":
		meter.failed = cmp.Or(event.Get("code").String(), event.Get("error.code").String(), "error")
	case kind == "response.completed", kind == "response.incomplete":
		meter.take(event.Get("response"))
	}
}

// take reads a complete response. Cached input is part of `input_tokens`
// here, and separate in cost.Usage.
func (meter *Meter) take(response gjson.Result) {
	usage := response.Get("usage")
	if !usage.IsObject() {
		return
	}

	meter.reported, meter.finished = true, true

	openai.Set(&meter.usage.Input, usage.Get("input_tokens"))
	openai.Set(&meter.usage.Output, usage.Get("output_tokens"))
	openai.Set(&meter.usage.CacheRead, usage.Get("input_tokens_details.cached_tokens"))
	openai.Set(&meter.usage.CacheWrite, usage.Get("input_tokens_details.cache_write_tokens"))

	meter.usage.Input = max(0, meter.usage.Input-meter.usage.CacheRead-meter.usage.CacheWrite)

	for _, item := range response.Get("output").Array() {
		// Opening a page within a search is free.
		if action := item.Get("action.type").String(); item.Get("type").String() == "web_search_call" && (action == "" || action == "search") {
			meter.usage.WebSearches++
		}
	}
}
