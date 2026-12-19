package translate

import (
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/translate/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/translate/chat"
	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/responses"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// brokenOff is what the client reads when a stream ends too early.
const brokenOff = "The connection to the model provider broke off before the answer was complete."

// tooLarge is what the client reads when an event doesn't fit in memory.
const tooLarge = "The model provider sent an event that is too large."

// streamDecoder reads the provider's events.
type streamDecoder interface {
	// Data takes the data of one server-sent event.
	Data(data []byte)

	// End is called when the connection closes.
	End()
}

// streamEncoder writes the client's events.
type streamEncoder interface {
	// Write takes the next step of the answer.
	Write(event ir.Event)

	// Take returns the bytes since the last call.
	Take() []byte
}

// converter converts one answer. It is not safe for concurrent use.
type converter struct {
	direction Direction
	options   ResponseOptions
	events    *wire.Events
	decoder   streamDecoder
	encoder   streamEncoder
	started   bool
	ended     bool
}

var _ Response = (*converter)(nil)

// NewResponse returns the conversion for one answer. The options come from
// the converted request, see Request.Response.
func NewResponse(direction Direction, options ResponseOptions) (Response, humane.Error) {
	if directionErr := direction.check(); directionErr != nil {
		return nil, directionErr
	}

	response := &converter{direction: direction, options: options}

	switch direction.Upstream {
	case protocol.FormatMessages:
		response.decoder = anthropic.NewStreamDecoder(options.Tools, response.event)
	case protocol.FormatResponses:
		response.decoder = responses.NewStreamDecoder(options.Tools, response.event)
	case protocol.FormatChat, protocol.FormatSystemOne:
		response.decoder = chat.NewStreamDecoder(options.Tools, response.event)
	}

	switch direction.Client {
	case protocol.FormatMessages:
		response.encoder = anthropic.NewStreamEncoder()
	case protocol.FormatResponses:
		response.encoder = responses.NewStreamEncoder(options.Created, options.RepeatOutput)
	case protocol.FormatChat, protocol.FormatSystemOne:
		response.encoder = chat.NewStreamEncoder(options.Created, options.StreamUsage)
	}

	response.events = wire.NewEvents(response.data)

	return response, nil
}

// Whole converts a complete answer.
func (response *converter) Whole(body []byte) ([]byte, error) { //nolint:golint-sl,nolintlint // The contract in translate.go has the plain type, and golint-sl hides its use of this directive.
	answer, decodeErr := response.decode(body)
	if decodeErr != nil {
		return nil, humane.Wrap(decodeErr, "The provider's answer can't be converted.", decodeErr.Advice()...)
	}

	answer.Model = response.model(answer.Model)

	switch response.direction.Client {
	case protocol.FormatMessages:
		return anthropic.EncodeAnswer(answer), nil
	case protocol.FormatResponses:
		return responses.EncodeAnswer(answer, response.options.Created), nil
	case protocol.FormatChat, protocol.FormatSystemOne:
	}

	return chat.EncodeAnswer(answer, response.options.Created), nil
}

func (response *converter) decode(body []byte) (*ir.Answer, humane.Error) {
	switch response.direction.Upstream {
	case protocol.FormatMessages:
		return anthropic.DecodeAnswer(body, response.options.Tools)
	case protocol.FormatResponses:
		return responses.DecodeAnswer(body, response.options.Tools)
	case protocol.FormatChat, protocol.FormatSystemOne:
	}

	return chat.DecodeAnswer(body, response.options.Tools)
}

// Feed converts the next bytes of a stream.
func (response *converter) Feed(chunk []byte) []byte {
	if !response.ended && !response.events.Feed(chunk) {
		response.fail(tooLarge)
	}

	return response.encoder.Take()
}

// Close returns what is left at the end of a stream.
func (response *converter) Close() []byte {
	if !response.ended {
		response.events.Flush()
		response.decoder.End()
	}

	response.fail(brokenOff)

	return response.encoder.Take()
}

func (response *converter) data(data []byte) {
	if !response.ended {
		response.decoder.Data(data)
	}
}

func (response *converter) fail(message string) {
	response.event(ir.Event{Kind: ir.EventFail, Failure: ir.Failure{Kind: ir.FailureServer, Message: message}})
}

// event passes a step on to the client. Nothing follows the end, and a start
// comes before everything else.
func (response *converter) event(event ir.Event) {
	if response.ended {
		return
	}

	switch event.Kind {
	case ir.EventStart:
		if response.started {
			return
		}

		response.started = true
		event.Model = response.model(event.Model)
	case ir.EventFinish, ir.EventFail:
		response.ended = true
	case ir.EventOpen, ir.EventDelta, ir.EventClose, ir.EventPing:
	}

	if !response.started && event.Kind != ir.EventFail && event.Kind != ir.EventPing {
		response.started = true
		response.encoder.Write(ir.Event{Kind: ir.EventStart, Model: response.options.Model})
	}

	response.encoder.Write(event)
}

// model returns the name the client asked for. The provider's name can be
// that of a deployment.
func (response *converter) model(reported string) string {
	if response.options.Model != "" {
		return response.options.Model
	}

	return reported
}
