package translate

import (
	"bytes"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/translate/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/translate/chat"
	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/responses"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// ReadRequest returns the conversation a request carries, for code that
// reads a request without converting it. The format is the one the request
// is written in.
func ReadRequest(format protocol.Format, body []byte) (*ir.Request, humane.Error) {
	return decodeRequest(format, body)
}

// ReadAnswer returns the answer a body carries, in the format it is written
// in. The body is one JSON document or a whole stream of server-sent events.
// A stream that broke off gives the blocks that were complete, and no
// ending.
func ReadAnswer(format protocol.Format, body []byte) (*ir.Answer, humane.Error) {
	if !isStream(body) {
		return readWhole(format, body)
	}

	answer := &ir.Answer{}

	// A block that never closed is a text the stream broke off in.
	var (
		open    *ir.Block
		partial strings.Builder
	)

	collect := func(event ir.Event) {
		switch event.Kind {
		case ir.EventStart:
			answer.ID, answer.Model = event.ID, event.Model
		case ir.EventOpen:
			open = &event.Block

			partial.Reset()
		case ir.EventDelta:
			partial.WriteString(event.Text)
		case ir.EventClose:
			answer.Blocks = append(answer.Blocks, event.Block)
			open = nil
		case ir.EventFinish:
			answer.Ending = event.Ending
		case ir.EventPing, ir.EventFail:
		}
	}

	var decoder streamDecoder

	switch format {
	case protocol.FormatMessages:
		decoder = anthropic.NewStreamDecoder(nil, collect)
	case protocol.FormatResponses:
		decoder = responses.NewStreamDecoder(nil, collect)
	case protocol.FormatChat:
		decoder = chat.NewStreamDecoder(nil, collect)
	case protocol.FormatSystemOne:
		return nil, unknownFormat(format)
	}

	if decoder == nil {
		return nil, unknownFormat(format)
	}

	events := wire.NewEvents(decoder.Data)
	if !events.Feed(body) {
		return nil, humane.New("The stream has an event that is too large to read.", "Record the answer without reading it.")
	}

	events.Flush()
	decoder.End()

	if open != nil && open.Kind == ir.KindText && partial.Len() > 0 {
		answer.Blocks = append(answer.Blocks, ir.Block{Kind: ir.KindText, Text: partial.String()})
	}

	return answer, nil
}

func readWhole(format protocol.Format, body []byte) (*ir.Answer, humane.Error) {
	switch format {
	case protocol.FormatMessages:
		return anthropic.DecodeAnswer(body, nil)
	case protocol.FormatResponses:
		return responses.DecodeAnswer(body, nil)
	case protocol.FormatChat:
		return chat.DecodeAnswer(body, nil)
	case protocol.FormatSystemOne:
	}

	return nil, unknownFormat(format)
}

// isStream reports whether a body consists of server-sent events.
func isStream(body []byte) bool {
	start := bytes.TrimLeft(body, "\r\n ")

	return bytes.HasPrefix(start, []byte("data:")) || bytes.HasPrefix(start, []byte("event:")) || bytes.HasPrefix(start, []byte(":"))
}
