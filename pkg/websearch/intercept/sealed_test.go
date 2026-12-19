package intercept_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/envelope"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/convert"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/seal"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/websearch/intercept"
)

// TestSealed takes the way of the gateway: the answer is sealed for the
// client, and the next request is opened before Request sees it.
func TestSealed(t *testing.T) {
	t.Parallel()

	converter := convert.New(seal.New(keyring.New("k", []keyring.Key{{ID: "k", Secret: bytes.Repeat([]byte("k"), keyring.KeySize)}})))
	origin := envelope.Origin{Upstream: "bedrock", Region: "us-east-1", Model: "claude"}

	request := continued(t, request)
	first := play(t, request, &upstream{answers: recorded(t, "rounds")}, true, 0)

	sealer := converter.Answer(convert.AnswerOptions{Origin: origin, UserID: "eva"})
	stream := slices.Concat(sealer.Feed(first.content), sealer.Close())

	if sealer.Err() != nil || sealer.Sealed() != 4 || bytes.Contains(stream, []byte("aigw.search.v1")) {
		t.Fatalf("%d values were sealed, want 4 different ones, because every search found the same second page", sealer.Sealed())
	}

	second := continued(t, request, map[string]any{"role": "assistant", "content": client(t, stream)["content"]}, map[string]any{"role": "user", "content": "Ok"})

	opened, _, openErr := converter.Request(convert.Request{Format: protocol.FormatMessages, Body: []byte(second), UserID: "eva", Target: origin})
	if openErr != nil {
		t.Fatal(openErr.Display())
	}

	converted, _, requestErr := intercept.Request(opened)
	if requestErr != nil {
		t.Fatal(requestErr.Display())
	}

	want := raws(first.bodies[len(first.bodies)-1])
	if got := raws(converted); strings.Join(got[:len(want)], "\n") != strings.Join(want, "\n") {
		t.Errorf("the conversation changed to %s", converted)
	}

	// At another upstream the results are lost, although it could read them:
	// the envelope belongs to the first one.
	moved, _, moveErr := converter.Request(convert.Request{Format: protocol.FormatMessages, Body: []byte(second), UserID: "eva", Target: envelope.Origin{Upstream: "other", Model: "claude"}})
	if moveErr != nil {
		t.Fatal(moveErr.Display())
	}

	if converted, _, requestErr = intercept.Request(moved); requestErr != nil {
		t.Fatal(requestErr.Display())
	}

	if !gjson.GetBytes(converted, "messages.2.content.0.is_error").Bool() {
		t.Errorf("the conversation became %s", converted)
	}
}
