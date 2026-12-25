package fallback_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/fallback"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

func parse(t *testing.T, body string) scan.Object {
	t.Helper()

	object, parseErr := scan.Parse([]byte(body))
	if parseErr != nil {
		t.Fatal(parseErr)
	}

	return object
}

func TestRead(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		body       string
		wantModels []string
	}{
		{name: "no list", body: `{"model":"a"}`},
		{name: "one model", body: `{"model":"a","stream":true,"fallbacks":[{"model":"b"}]}`, wantModels: []string{"b"}},
		{name: "three models", body: `{"model":"a","fallbacks":[{"model":"b"},{"model":"c"},{"model":"d"}]}`, wantModels: []string{"b", "c", "d"}},
		{name: "four models, which Anthropic refuses", body: `{"model":"a","fallbacks":[{"model":"b"},{"model":"c"},{"model":"d"},{"model":"e"}]}`},
		{name: "an empty list", body: `{"model":"a","fallbacks":[]}`},
		{name: "the provider's choice", body: `{"model":"a","fallbacks":"default"}`},
		{name: "an entry without a model", body: `{"model":"a","fallbacks":[{"max_tokens":5}]}`},
		{name: "an entry that is no object", body: `{"model":"a","fallbacks":["b"]}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			plan, found := fallback.Read(parse(t, tc.body))
			if found != (len(tc.wantModels) > 0) {
				t.Fatalf("found = %v, want %v", found, len(tc.wantModels) > 0)
			}

			for index, want := range tc.wantModels {
				if plan.Entries[index].Model != want {
					t.Errorf("entry %d is %q, want %q", index, plan.Entries[index].Model, want)
				}
			}

			if found && (plan.Model != "a" || plan.Stream != strings.Contains(tc.body, `"stream":true`)) {
				t.Errorf("the plan is for %q, stream %v", plan.Model, plan.Stream)
			}
		})
	}
}

// Each attempt starts from the original request, and never from the one
// before.
func TestBody(t *testing.T) {
	t.Parallel()

	original := `{"model":"a","max_tokens":100,"thinking":{"type":"adaptive"},"output_config":{"effort":"xhigh"},"speed":"fast",` +
		`"fallbacks":[{"model":"b","max_tokens":50,"speed":null},{"model":"c","output_config":{"effort":"high"},"unknown":1}],"messages":[{"role":"user","content":"hi"}]}`

	plan, found := fallback.Read(parse(t, original))
	if !found {
		t.Fatal("no plan")
	}

	cases := []struct {
		name  string
		index int
		want  map[string]string
		gone  []string
	}{
		{
			name: "a setting replaces, null removes, the rest stays", index: 0,
			want: map[string]string{"model": "b", "max_tokens": "50", "thinking.type": "adaptive", "output_config.effort": "xhigh", "messages.0.content": "hi"},
			gone: []string{"fallbacks", "speed"},
		},
		{
			name: "the second entry knows nothing of the first", index: 1,
			want: map[string]string{"model": "c", "max_tokens": "100", "output_config.effort": "high", "speed": "fast"},
			gone: []string{"fallbacks", "unknown"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			body := plan.Body([]byte(original), tc.index)
			if !gjson.ValidBytes(body) {
				t.Fatalf("not JSON: %s", body)
			}

			for path, want := range tc.want {
				if got := gjson.GetBytes(body, path).String(); got != want {
					t.Errorf("%s = %q, want %q", path, got, want)
				}
			}

			for _, path := range tc.gone {
				if gjson.GetBytes(body, path).Exists() {
					t.Errorf("%s is still there: %s", path, body)
				}
			}
		})
	}
}

const (
	started  = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"x\",\"content\":[],\"usage\":{\"input_tokens\":412,\"cache_read_input_tokens\":7,\"output_tokens\":1}}}\n\n"
	ping     = "event: ping\ndata: {\"type\":\"ping\"}\n\n"
	opened   = "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"
	said     = "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello\"}}\n\n"
	closed   = "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"
	done     = "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":264}}\n\n"
	refusing = "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"refusal\",\"stop_details\":{\"type\":\"refusal\",\"category\":\"cyber\",\"explanation\":\"No.\"}},\"usage\":{\"output_tokens\":0}}\n\n"
	stopped  = "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"

	wholeAnswer  = `{"id":"msg_1","type":"message","model":"x","content":[{"type":"text","text":"Hello"}],"stop_reason":"end_turn","usage":{"input_tokens":412,"output_tokens":264}}`
	wholeRefusal = `{"id":"msg_1","type":"message","model":"x","content":[],"stop_reason":"refusal","stop_details":{"type":"refusal","category":"bio","explanation":"No."},"usage":{"input_tokens":535,"output_tokens":0}}`
)

// send writes an answer the way the gateway does, piece by piece, and
// returns what the client had before the last piece.
func send(attempt *fallback.Attempt, client *httptest.ResponseRecorder, status int, pieces ...string) (early string) {
	attempt.Header().Set("Content-Type", "text/event-stream")
	attempt.WriteHeader(status)

	for index, piece := range pieces {
		if index == len(pieces)-1 {
			early = client.Body.String()
		}

		// Cut in the middle too: events don't arrive in one piece.
		_, _ = attempt.Write([]byte(piece[:len(piece)/2]))
		_, _ = attempt.Write([]byte(piece[len(piece)/2:]))
	}

	return early
}

func TestTheFirstModelsStreamIsNotTouched(t *testing.T) {
	t.Parallel()

	client := httptest.NewRecorder()
	attempt := fallback.NewAttempt(client, "a", true, nil)

	if early := send(attempt, client, http.StatusOK, started, ping, opened); early != "" {
		t.Errorf("the client got %q before the model said anything", early)
	}

	if client.Body.String() != started+ping+opened {
		t.Errorf("at the first block the client has %q", client.Body.String())
	}

	// A refusal after the first block goes to the client as it is.
	_, _ = attempt.Write([]byte(said + closed + refusing + stopped))

	if got := client.Body.String(); got != started+ping+opened+said+closed+refusing+stopped {
		t.Errorf("the stream changed on its way: %q", got)
	}

	if outcome := attempt.Finish(); outcome != fallback.Answered {
		t.Errorf("outcome %q", outcome)
	}

	if client.Header().Get("Content-Type") != "text/event-stream" {
		t.Errorf("the headers are %v", client.Header())
	}
}

func TestARefusalBeforeAnyOutputIsHeldBack(t *testing.T) {
	t.Parallel()

	client := httptest.NewRecorder()
	first := fallback.NewAttempt(client, "a", true, nil)
	send(first, client, http.StatusOK, started, ping, refusing, stopped)

	if outcome := first.Finish(); outcome != fallback.Declined {
		t.Fatalf("outcome %q", outcome)
	}

	if client.Body.Len() != 0 || client.Header().Get("Content-Type") != "" {
		t.Fatalf("the client got %q", client.Body.String())
	}

	refusal := first.Refusal()
	if refusal.Model != "a" || refusal.Category != "cyber" {
		t.Errorf("refusal %+v", refusal)
	}

	second := fallback.NewAttempt(client, "b", true, []fallback.Refusal{refusal})
	send(second, client, http.StatusOK, started, opened, said, closed, done, stopped)

	if outcome := second.Finish(); outcome != fallback.Answered {
		t.Fatalf("outcome %q", outcome)
	}

	events := strings.Split(strings.TrimSuffix(client.Body.String(), "\n\n"), "\n\n")
	if len(events) != 8 {
		t.Fatalf("%d events: %q", len(events), client.Body.String())
	}

	data := func(index int) string { return strings.SplitN(events[index], "data: ", 2)[1] }

	for index, want := range map[int]string{
		1: `{"type":"content_block_start","index":0,"content_block":{"type":"fallback","from":{"model":"a"},"to":{"model":"b"},"trigger":{"type":"refusal","category":"cyber"}}}`,
		2: `{"type":"content_block_stop","index":0}`,
	} {
		if data(index) != want {
			t.Errorf("event %d is %s", index, data(index))
		}
	}

	if events[0]+"\n\n" != started {
		t.Errorf("the start changed: %q", events[0])
	}

	for index := 3; index <= 5; index++ {
		if gjson.Get(data(index), "index").Int() != 1 {
			t.Errorf("event %d kept its place: %s", index, data(index))
		}
	}

	wantUsage := `[{"type":"message","model":"a","input_tokens":412,"output_tokens":0,"cache_read_input_tokens":7,"cache_creation_input_tokens":0},` +
		`{"type":"fallback_message","model":"b","input_tokens":412,"output_tokens":264,"cache_read_input_tokens":7,"cache_creation_input_tokens":0}]`
	if got := gjson.Get(data(6), "usage.iterations").Raw; got != wantUsage {
		t.Errorf("iterations %s", got)
	}

	if gjson.Get(data(6), "usage.output_tokens").Int() != 264 || gjson.Get(data(6), "delta.stop_reason").String() != "end_turn" {
		t.Errorf("the end changed: %s", data(6))
	}
}

func TestWhenEveryModelDeclinesTheClientGetsTheLastRefusal(t *testing.T) {
	t.Parallel()

	client := httptest.NewRecorder()
	first := fallback.NewAttempt(client, "a", true, nil)
	send(first, client, http.StatusOK, started, refusing, stopped)
	first.Finish()

	second := fallback.NewAttempt(client, "b", true, []fallback.Refusal{first.Refusal()})
	send(second, client, http.StatusOK, started, refusing, stopped)

	if outcome := second.Finish(); outcome != fallback.Declined || client.Body.Len() != 0 {
		t.Fatalf("outcome %q, client has %q", outcome, client.Body.String())
	}

	second.Release()

	got := client.Body.String()
	if !strings.Contains(got, `"type":"fallback","from":{"model":"a"},"to":{"model":"b"}`) || !strings.Contains(got, `"stop_reason":"refusal"`) ||
		!strings.Contains(got, `"type":"fallback_message","model":"b"`) || !strings.HasSuffix(got, stopped) {
		t.Errorf("the client got %q", got)
	}
}

func TestAnswersThatAreNoStream(t *testing.T) {
	t.Parallel()

	client := httptest.NewRecorder()
	first := fallback.NewAttempt(client, "a", false, nil)
	first.Header().Set("Content-Length", "999")
	_, _ = first.Write([]byte(wholeRefusal))

	if outcome := first.Finish(); outcome != fallback.Declined || client.Body.Len() != 0 {
		t.Fatalf("outcome %q, client has %q", outcome, client.Body.String())
	}

	second := fallback.NewAttempt(client, "b", false, []fallback.Refusal{first.Refusal()})
	second.Header().Set("Content-Length", "999")
	_, _ = second.Write([]byte(wholeAnswer))

	if outcome := second.Finish(); outcome != fallback.Answered {
		t.Fatalf("outcome %q", outcome)
	}

	got := client.Body.String()
	want := `{"id":"msg_1","type":"message","model":"x","content":[{"type":"fallback","from":{"model":"a"},"to":{"model":"b"},"trigger":{"type":"refusal","category":"bio"}},` +
		`{"type":"text","text":"Hello"}],"stop_reason":"end_turn","usage":{"input_tokens":412,"output_tokens":264,"iterations":[` +
		`{"type":"message","model":"a","input_tokens":535,"output_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0},` +
		`{"type":"fallback_message","model":"b","input_tokens":412,"output_tokens":264,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}]}}`

	if got != want {
		t.Errorf("the client got\n%s\nwant\n%s", got, want)
	}

	if client.Header().Get("Content-Length") != "" {
		t.Error("the length of the provider's answer went out with another body")
	}

	// The first model's answer goes out as the provider sent it.
	plain := httptest.NewRecorder()
	only := fallback.NewAttempt(plain, "a", false, nil)
	_, _ = only.Write([]byte(wholeAnswer))

	if outcome := only.Finish(); outcome != fallback.Answered || plain.Body.String() != wholeAnswer {
		t.Errorf("outcome %q, client has %q", outcome, plain.Body.String())
	}
}

// An error of a later model is no answer. The client then gets the refusal
// that came before, so both stay held back until somebody decides.
func TestAnAttemptThatFailed(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		stream bool
		status int
		pieces []string
	}{
		{name: "an error status", status: http.StatusTooManyRequests, pieces: []string{`{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`}},
		{name: "an error status for a stream", stream: true, status: 529, pieces: []string{`{"type":"error"}`}},
		{name: "a stream that broke off", stream: true, status: http.StatusOK, pieces: []string{started, ping}},
		{name: "an error inside a stream", stream: true, status: http.StatusOK, pieces: []string{started, "event: error\ndata: {\"type\":\"error\"}\n\n"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			client := httptest.NewRecorder()
			attempt := fallback.NewAttempt(client, "b", tc.stream, []fallback.Refusal{{Model: "a"}})
			send(attempt, client, tc.status, tc.pieces...)

			if outcome := attempt.Finish(); outcome != fallback.Failed || client.Body.Len() != 0 {
				t.Fatalf("outcome %q, client has %q", outcome, client.Body.String())
			}

			attempt.Release()

			// A stream that began gets its handover on the way out.
			if last := tc.pieces[len(tc.pieces)-1]; client.Code != tc.status || !strings.HasSuffix(client.Body.String(), last) {
				t.Errorf("released %d %q", client.Code, client.Body.String())
			}
		})
	}
}
