// Package systemone knows the System One format for decisions: a `state` and
// some named questions, answered at once and without a stream.
package systemone

import (
	"net/http"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/openai"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

// Codec implements protocol.Codec.
type Codec struct{}

var _ protocol.Codec = Codec{}

// Parse implements protocol.Codec.
func (Codec) Parse(body []byte) (*protocol.Request, humane.Error) {
	object, parseErr := scan.Parse(body)
	if parseErr != nil {
		return nil, parseErr
	}

	model, modelErr := openai.Model(object)
	if modelErr != nil {
		return nil, modelErr
	}

	if object.Get("stream").Bool() {
		return nil, humane.New("Decisions don't stream.", "Remove `stream`.")
	}

	others, othersErr := scan.Models(object, "state", "questions", "metadata")
	if othersErr != nil {
		return nil, othersErr
	}

	return &protocol.Request{
		Format: protocol.FormatSystemOne, Model: model, OtherModels: others, Body: object,
		Stores: openai.Stores(object, []string{"model", "state", "questions", "metadata", "stream"}, nil),
	}, nil
}

// WriteError implements protocol.Codec.
func (Codec) WriteError(writer http.ResponseWriter, failure protocol.Failure) {
	openai.WriteError(writer, failure)
}

// StreamError implements protocol.Codec.
func (Codec) StreamError(protocol.Failure) []byte { return nil }

// Meter reads the token usage of an answer.
type Meter struct {
	usage    cost.Usage
	reported bool
}

var _ protocol.Meter = (*Meter)(nil)

// NewMeter implements protocol.Codec.
func (Codec) NewMeter() protocol.Meter { return &Meter{} }

// Feed implements protocol.Meter. There are no streams.
func (*Meter) Feed([]byte) {}

// Whole implements protocol.Meter. It accepts the field names of both OpenAI
// formats, because the documentation doesn't show a full answer.
func (meter *Meter) Whole(body []byte) {
	usage := gjson.GetBytes(body, "usage")
	meter.reported = usage.IsObject()

	openai.Set(&meter.usage.Input, usage.Get("prompt_tokens"))
	openai.Set(&meter.usage.Input, usage.Get("input_tokens"))
	openai.Set(&meter.usage.Output, usage.Get("completion_tokens"))
	openai.Set(&meter.usage.Output, usage.Get("output_tokens"))
}

// Usage implements protocol.Meter.
func (meter *Meter) Usage() (cost.Usage, bool) { return meter.usage, meter.reported }

// Reported implements protocol.Meter.
func (meter *Meter) Reported() bool { return meter.reported }

// Shares implements protocol.Meter. A decision has one model.
func (*Meter) Shares() []protocol.Share { return nil }

// Failed implements protocol.Meter. There are no streams.
func (*Meter) Failed() string { return "" }

// Model implements protocol.Meter.
func (*Meter) Model() string { return "" }
