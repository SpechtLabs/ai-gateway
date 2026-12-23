package bedrock

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/aws/smithy-go/eventstream"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// eventStreamType is the content type of AWS's binary framing.
// https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_InvokeModelWithResponseStream.html
const eventStreamType = "application/vnd.amazon.eventstream"

// errorEvent is the name of an error in all three formats.
const errorEvent = "error"

// typeField names an event and an error in all three formats.
const typeField = "type"

// eventReader turns the binary stream into server-sent events while it is
// read. The decoder checks the checksums of every message.
type eventReader struct {
	source  io.ReadCloser
	decoder *eventstream.Decoder
	format  protocol.Format
	payload []byte
	pending bytes.Buffer
	ended   bool
}

func newEventReader(source io.ReadCloser, format protocol.Format) *eventReader {
	return &eventReader{source: source, decoder: eventstream.NewDecoder(), format: format}
}

// Read implements io.Reader.
func (reader *eventReader) Read(buffer []byte) (int, error) {
	for reader.pending.Len() == 0 {
		if reader.ended {
			return 0, io.EOF
		}

		message, decodeErr := reader.decoder.Decode(reader.source, reader.payload[:0])
		if decodeErr != nil {
			return 0, decodeErr //nolint:wrapcheck // io.Reader has to return io.EOF as it is.
		}

		reader.payload = message.Payload
		reader.convert(message)
	}

	return reader.pending.Read(buffer) //nolint:wrapcheck // The buffer isn't empty, so there is no error.
}

// Close implements io.Closer.
func (reader *eventReader) Close() error {
	return reader.source.Close() //nolint:wrapcheck // The signature belongs to io.Closer.
}

func (reader *eventReader) convert(message eventstream.Message) {
	kind := header(message, eventstream.MessageTypeHeader)

	if kind == eventstream.ExceptionMessageType || kind == eventstream.ErrorMessageType {
		reader.fail(message)

		return
	}

	// The vendor's own event is base64 inside `bytes`.
	var chunk struct {
		Bytes []byte `json:"bytes"`
	}
	if jsonErr := json.Unmarshal(message.Payload, &chunk); jsonErr != nil || len(chunk.Bytes) == 0 {
		return
	}

	if reader.format == protocol.FormatMessages || reader.format == protocol.FormatResponses {
		if name := gjson.GetBytes(chunk.Bytes, typeField).String(); name != "" {
			fmt.Fprintf(&reader.pending, "event: %s\n", name)
		}
	}

	fmt.Fprintf(&reader.pending, "data: %s\n\n", chunk.Bytes)
}

// fail ends the stream with an error in the shape of the format that the
// stream is in, so that the meters and the client's SDK both read it. The
// exception's own text is left out: it can repeat parts of the prompt.
func (reader *eventReader) fail(message eventstream.Message) {
	reader.ended = true

	reason := header(message, eventstream.ExceptionTypeHeader)
	if reason == "" {
		reason = header(message, eventstream.ErrorCodeHeader)
	}

	said := "Bedrock ended the stream: " + reason

	var (
		event   string
		content any
	)

	switch reader.format {
	case protocol.FormatResponses:
		event, content = "event: error\n", map[string]any{typeField: errorEvent, "code": openAICode(reason), "message": said, "param": nil}
	case protocol.FormatChat:
		content = map[string]any{errorEvent: map[string]any{typeField: openAICode(reason), "code": openAICode(reason), "message": said, "param": nil}}
	default:
		event, content = "event: error\n", map[string]any{typeField: errorEvent, errorEvent: map[string]string{typeField: errorType(reason), "message": said}}
	}

	encoded, jsonErr := json.Marshal(content)
	if jsonErr != nil {
		return
	}

	fmt.Fprintf(&reader.pending, "%sdata: %s\n\n", event, encoded)
}

// errorType translates the exceptions clients should tell apart, in
// Anthropic's words.
func errorType(reason string) string {
	switch reason {
	case "throttlingException":
		return "rate_limit_error"
	case "validationException":
		return "invalid_request_error"
	case "serviceUnavailableException", "modelNotReadyException":
		return "overloaded_error"
	case "modelTimeoutException":
		return "timeout_error"
	default:
		return "api_error"
	}
}

// openAICode does the same in OpenAI's words.
func openAICode(reason string) string {
	switch reason {
	case "throttlingException":
		return "rate_limit_exceeded"
	case "validationException":
		return "invalid_request_error"
	case "serviceUnavailableException", "modelNotReadyException":
		return "server_is_overloaded"
	case "modelTimeoutException":
		return "timeout"
	default:
		return "server_error"
	}
}

func header(message eventstream.Message, name string) string {
	if value := message.Headers.Get(name); value != nil {
		return value.String()
	}

	return ""
}
