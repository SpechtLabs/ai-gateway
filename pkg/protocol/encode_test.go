package protocol_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/codecs"
)

// An error reads the same in a terminal as in a program, in every format.
func TestErrorsReadAsWritten(t *testing.T) {
	t.Parallel()

	failure := protocol.Failure{Status: http.StatusUnauthorized, Problem: humane.New("You are not signed in.", "Send `Authorization: Bearer <token>` & try again.")}

	for _, format := range []protocol.Format{protocol.FormatMessages, protocol.FormatResponses, protocol.FormatChat} {
		t.Run(string(format), func(t *testing.T) {
			t.Parallel()

			codec, recorder := codecs.For(format), httptest.NewRecorder()
			codec.WriteError(recorder, failure)

			if !json.Valid(recorder.Body.Bytes()) {
				t.Errorf("body isn't JSON: %s", recorder.Body)
			}

			for name, body := range map[string]string{"answer": recorder.Body.String(), "stream": string(codec.StreamError(failure))} {
				if !strings.Contains(body, "Bearer <token>` & try") {
					t.Errorf("%s = %s, want the sentence as it was written", name, body)
				}
			}
		})
	}
}
