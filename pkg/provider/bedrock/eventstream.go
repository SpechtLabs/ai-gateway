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
		if name := gjson.GetBytes(chunk.Bytes, "type").String(); name != "" {
			fmt.Fprintf(&reader.pending, "event: %s\n", name)
		}
	}

	fmt.Fprintf(&reader.pending, "data: %s\n\n", chunk.Bytes)
}

// fail ends the stream with an error event in Anthropic's shape.
func (reader *eventReader) fail(message eventstream.Message) {
	reader.ended = true

	reason := header(message, eventstream.ExceptionTypeHeader)
	if reason == "" {
		reason = header(message, eventstream.ErrorCodeHeader)
	}

	content, jsonErr := json.Marshal(map[string]any{
		"type": "error", "error": map[string]string{"type": errorType(reason), "message": "Bedrock ended the stream: " + reason},
	})
	if jsonErr != nil {
		return
	}

	fmt.Fprintf(&reader.pending, "event: error\ndata: %s\n\n", content)
}

// errorType translates the exceptions clients should tell apart.
func errorType(reason string) string {
	switch reason {
	case "throttlingException":
		return "rate_limit_error"
	case "validationException":
		return "invalid_request_error"
	case "serviceUnavailableException":
		return "overloaded_error"
	default:
		return "api_error"
	}
}

func header(message eventstream.Message, name string) string {
	if value := message.Headers.Get(name); value != nil {
		return value.String()
	}

	return ""
}
