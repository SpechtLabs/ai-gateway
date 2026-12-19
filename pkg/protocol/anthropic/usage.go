package anthropic

import (
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/sse"
)

// Meter reads the token usage out of a response while it passes through.
type Meter struct {
	usage      cost.Usage
	reported   bool
	finished   bool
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

// Feed takes the next bytes of a stream of server-sent events.
func (meter *Meter) Feed(chunk []byte) {
	meter.tap.Feed(chunk)
}

// Whole takes a complete response that is not a stream.
func (meter *Meter) Whole(body []byte) {
	if usage := gjson.GetBytes(body, "usage"); usage.IsObject() {
		meter.take(usage)
		meter.finished = true
	}
}

// Usage returns the tokens so far, and whether the provider reported them
// to the end. Anthropic reports output only at the end of a stream, so the
// output of one that broke off is guessed from what was sent.
func (meter *Meter) Usage() (cost.Usage, bool) {
	usage := meter.usage
	if !meter.finished {
		usage.Output = max(usage.Output, cost.TokensOf(meter.deltaBytes))
	}

	return usage, meter.finished
}

// Reported reports whether the provider counted any tokens.
func (meter *Meter) Reported() bool {
	return meter.reported
}

func (meter *Meter) event(data []byte) {
	event := gjson.ParseBytes(data)

	switch event.Get("type").String() {
	case "message_start":
		meter.take(event.Get("message.usage"))
	case "content_block_delta":
		event.Get("delta").ForEach(func(key, value gjson.Result) bool {
			if key.String() != "type" && key.String() != "signature" {
				meter.deltaBytes += int64(len(value.String()))
			}

			return true
		})
	case "message_delta":
		meter.take(event.Get("usage"))
	case "message_stop":
		meter.finished = meter.reported
	}
}

// take overwrites the counts that are present. They are totals, not steps.
func (meter *Meter) take(usage gjson.Result) {
	if !usage.IsObject() {
		return
	}

	meter.reported = true

	set(&meter.usage.Input, usage.Get("input_tokens"))
	set(&meter.usage.Output, usage.Get("output_tokens"))
	set(&meter.usage.CacheRead, usage.Get("cache_read_input_tokens"))
	set(&meter.usage.WebSearches, usage.Get("server_tool_use.web_search_requests"))

	if split := usage.Get("cache_creation"); split.IsObject() {
		set(&meter.usage.CacheWrite, split.Get("ephemeral_5m_input_tokens"))
		set(&meter.usage.CacheWrite1h, split.Get("ephemeral_1h_input_tokens"))

		return
	}

	if total := usage.Get("cache_creation_input_tokens"); total.Type == gjson.Number {
		// Without a split, whatever the one hour cache doesn't account for
		// is in the five minute cache.
		meter.usage.CacheWrite = max(0, total.Int()-meter.usage.CacheWrite1h)
	}
}

func set(target *int64, value gjson.Result) {
	if value.Type == gjson.Number {
		*target = value.Int()
	}
}
