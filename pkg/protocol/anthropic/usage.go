package anthropic

import (
	"cmp"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/sse"
)

// Meter reads the token usage out of a response while it passes through.
type Meter struct {
	usage cost.Usage

	// model is the model that wrote the answer, and attempts are the calls
	// behind it when the provider lists them.
	model    string
	served   string
	attempts []protocol.Share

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

// Feed takes the next bytes of a stream of server-sent events.
func (meter *Meter) Feed(chunk []byte) {
	meter.tap.Feed(chunk)
}

// Whole takes a complete response that is not a stream.
func (meter *Meter) Whole(body []byte) {
	meter.name(gjson.GetBytes(body, "model"))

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

// Shares implements protocol.Meter. Anthropic lists the calls behind an
// answer in `usage.iterations` when there was more than the one that wrote
// it: a model that declined before a fallback took over, an advisor, a
// compaction. The usage at the top level then covers the last call only.
// https://platform.claude.com/docs/en/build-with-claude/refusals-and-fallback
func (meter *Meter) Shares() []protocol.Share {
	if len(meter.attempts) == 0 {
		if meter.model == "" {
			return nil
		}

		return []protocol.Share{{Model: meter.model, Usage: meter.usage}}
	}

	shares := make([]protocol.Share, len(meter.attempts))
	copy(shares, meter.attempts)

	// Searches are counted for the answer as a whole.
	shares[len(shares)-1].Usage.WebSearches = meter.usage.WebSearches

	return shares
}

// Model implements protocol.Meter. After a fallback, the entry
// `fallback_message` in `usage.iterations` names the model that took over.
// The model at the top of a stream is the one that began it, and a turn
// that stays with the fallback of the turn before has no other sign.
func (meter *Meter) Model() string { return cmp.Or(meter.served, meter.model) }

// Failed implements protocol.Meter.
func (meter *Meter) Failed() string { return meter.failed }

func (meter *Meter) event(data []byte) {
	event := gjson.ParseBytes(data)

	switch event.Get("type").String() {
	case "message_start":
		meter.name(event.Get("message.model"))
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
	case "error":
		meter.failed = cmp.Or(event.Get("error.type").String(), "error")
	}
}

// name notes the model that writes the answer.
func (meter *Meter) name(model gjson.Result) {
	if model.Type == gjson.String {
		meter.model = model.String()
	}
}

// take overwrites the counts that are present. They are totals, not steps.
func (meter *Meter) take(usage gjson.Result) {
	if !usage.IsObject() {
		return
	}

	meter.reported = true

	count(&meter.usage, usage)
	set(&meter.usage.WebSearches, usage.Get("server_tool_use.web_search_requests"))

	if listed := usage.Get("iterations"); listed.IsArray() {
		meter.attempts, meter.served = meter.attempts[:0], ""

		for _, entry := range listed.Array() {
			attempt := protocol.Share{Model: entry.Get("model").String()}
			count(&attempt.Usage, entry)

			meter.attempts = append(meter.attempts, attempt)

			if entry.Get("type").String() == "fallback_message" {
				meter.served = attempt.Model
			}
		}
	}
}

// count reads the token counts that are present.
func count(into *cost.Usage, usage gjson.Result) {
	set(&into.Input, usage.Get("input_tokens"))
	set(&into.Output, usage.Get("output_tokens"))
	set(&into.CacheRead, usage.Get("cache_read_input_tokens"))

	if split := usage.Get("cache_creation"); split.IsObject() {
		set(&into.CacheWrite, split.Get("ephemeral_5m_input_tokens"))
		set(&into.CacheWrite1h, split.Get("ephemeral_1h_input_tokens"))

		return
	}

	if total := usage.Get("cache_creation_input_tokens"); total.Type == gjson.Number {
		// Without a split, whatever the one hour cache doesn't account for
		// is in the five minute cache.
		into.CacheWrite = max(0, total.Int()-into.CacheWrite1h)
	}
}

func set(target *int64, value gjson.Result) {
	if value.Type == gjson.Number {
		*target = value.Int()
	}
}
