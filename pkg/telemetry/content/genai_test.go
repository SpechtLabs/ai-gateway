package content_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/content"
	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

// conversed returns the attributes a recorder writes for a conversation and
// its answer, and whether it asked for them.
func conversed(tb testing.TB, recorder *content.Recorder, request *ir.Request, answer *ir.Answer) (written map[attribute.Key]attribute.Value, asked bool) {
	tb.Helper()

	spans := tracetest.NewSpanRecorder()
	_, span := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)).Tracer("test").Start(context.Background(), "request")

	person := content.Person{Names: []string{"Eva Li Muster", "eva.muster@example.com", ""}}

	recorder.Conversation(span, person, func() *ir.Request {
		asked = true

		return request
	})
	recorder.Answer(span, person, func() *ir.Answer {
		asked = true

		return answer
	})
	span.End()

	written = map[attribute.Key]attribute.Value{}
	for _, entry := range spans.Ended()[0].Attributes() {
		written[entry.Key] = entry.Value
	}

	return written, asked
}

func text(role ir.Role, words string) ir.Message {
	return ir.Message{Role: role, Blocks: []ir.Block{{Kind: ir.KindText, Text: words}}}
}

func TestConversation(t *testing.T) {
	t.Parallel()

	call := &ir.Call{ID: "call_1", Name: ir.ToolName{Name: "weather"}, Input: `{"city":"Paris"}`}
	patch := &ir.Call{ID: "call_2", Kind: ir.ToolCustom, Name: ir.ToolName{Namespace: "files", Name: "patch"}, Input: "*** Begin Patch"}

	request := &ir.Request{
		System: []string{"Be brief."},
		Messages: []ir.Message{
			{Role: ir.RoleUser, Blocks: []ir.Block{
				{Kind: ir.KindText, Text: "Weather for Eva?"},
				{Kind: ir.KindImage, Media: &ir.Media{Type: "image/png", Data: "QUJD"}},
				{Kind: ir.KindDocument, Media: &ir.Media{URL: "https://example.com/a.pdf"}},
			}},
			{Role: ir.RoleAssistant, Blocks: []ir.Block{
				{Kind: ir.KindReasoning, Reasoning: &ir.Reasoning{Claude: "SEALED", OpenAI: "SEALED"}},
				{Kind: ir.KindReasoning, Reasoning: &ir.Reasoning{Claude: "SEALED", Summary: []string{"Look it up."}}},
				{Kind: ir.KindCall, Call: call},
				{Kind: ir.KindCall, Call: patch},
			}},
			{Role: ir.RoleUser, Blocks: []ir.Block{
				{Kind: ir.KindResult, Result: &ir.Result{CallID: "call_1", Blocks: []ir.Block{{Kind: ir.KindText, Text: "rainy"}, {Kind: ir.KindImage, Media: &ir.Media{Data: "QUJD"}}}}},
				{Kind: ir.KindText, Text: "And tomorrow?"},
			}},
		},
	}
	answer := &ir.Answer{
		ID: "msg_1",
		Blocks: []ir.Block{
			{Kind: ir.KindSearch, Reasoning: &ir.Reasoning{Query: "weather Paris"}},
			{Kind: ir.KindText, Text: "Sunny, Eva."},
		},
		Ending: ir.Ending{Stop: ir.StopEnd},
	}

	cases := []struct {
		name     string
		recorder *content.Recorder
		want     map[attribute.Key]string
	}{
		{
			name: "full", recorder: content.New(config.ContentFull),
			want: map[attribute.Key]string{
				content.AttributeSystemInstructions: `[{"type":"text","content":"Be brief."}]`,
				content.AttributeInputMessages: `[{"role":"user","parts":[{"type":"text","content":"Weather for Eva?"},{"type":"blob","modality":"image","mime_type":"image/png"},{"type":"uri","modality":"document","uri":"https://example.com/a.pdf"}]},` +
					`{"role":"assistant","parts":[{"type":"reasoning","content":"Look it up."},{"type":"tool_call","id":"call_1","name":"weather","arguments":{"city":"Paris"}},{"type":"tool_call","id":"call_2","name":"files.patch","arguments":"*** Begin Patch"}]},` +
					`{"role":"tool","parts":[{"type":"tool_call_response","id":"call_1","response":"rainy\n[image]"}]},` +
					`{"role":"user","parts":[{"type":"text","content":"And tomorrow?"}]}]`,
				content.AttributeOutputMessages: `[{"role":"assistant","parts":[{"type":"server_tool_call","name":"web_search","server_tool_call":{"type":"web_search","query":"weather Paris"}},{"type":"text","content":"Sunny, Eva."}],"finish_reason":"stop"}]`,
				content.AttributeResponseID:     "msg_1",
			},
		},
		{
			name: "redacted", recorder: content.New(config.ContentRedacted, content.WithScanner(newScanner())),
			want: map[attribute.Key]string{
				content.AttributeSystemInstructions: `[{"type":"text","content":"Be brief."}]`,
				content.AttributeInputMessages: `[{"role":"user","parts":[{"type":"text","content":"Weather for [NAME]?"},{"type":"blob","modality":"image","mime_type":"image/png"},{"type":"uri","modality":"document","uri":"https://example.com/a.pdf"}]},` +
					`{"role":"assistant","parts":[{"type":"reasoning","content":"Look it up."},{"type":"tool_call","id":"call_1","name":"weather","arguments":{"city":"Paris"}},{"type":"tool_call","id":"call_2","name":"files.patch","arguments":"*** Begin Patch"}]},` +
					`{"role":"tool","parts":[{"type":"tool_call_response","id":"call_1","response":"rainy\n[image]"}]},` +
					`{"role":"user","parts":[{"type":"text","content":"And tomorrow?"}]}]`,
				content.AttributeOutputMessages: `[{"role":"assistant","parts":[{"type":"server_tool_call","name":"web_search","server_tool_call":{"type":"web_search","query":"weather Paris"}},{"type":"text","content":"Sunny, [NAME]."}],"finish_reason":"stop"}]`,
				content.AttributeResponseID:     "msg_1",
			},
		},
		{name: "none", recorder: content.New(config.ContentNone), want: map[attribute.Key]string{}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			written, asked := conversed(t, tc.recorder, request, answer)
			if asked != (tc.recorder != nil) {
				t.Errorf("asked for the content: %t", asked)
			}

			reasons, hasReasons := written[content.AttributeFinishReasons]
			if hasReasons != (tc.recorder != nil) || (hasReasons && strings.Join(reasons.AsStringSlice(), ",") != "stop") {
				t.Errorf("finish reasons = %v", reasons.AsStringSlice())
			}

			delete(written, content.AttributeFinishReasons)

			if len(written) != len(tc.want) {
				t.Errorf("%d attributes, want %d: %v", len(written), len(tc.want), written)
			}

			for key, want := range tc.want {
				if got := written[key].AsString(); got != want {
					t.Errorf("%s\n     %s\nwant %s", key, got, want)
				}

				if strings.Contains(written[key].AsString(), "SEALED") || strings.Contains(written[key].AsString(), "QUJD") {
					t.Errorf("%s holds sealed reasoning or the bytes of a file", key)
				}
			}
		})
	}
}

// Nothing to say leaves no attribute, and an answer that broke off has no
// reason to name.
func TestConversationWithoutContent(t *testing.T) {
	t.Parallel()

	recorder := content.New(config.ContentFull)

	cases := []struct {
		name    string
		request *ir.Request
		answer  *ir.Answer
		want    []attribute.Key
	}{
		{name: "nothing was read"},
		{name: "empty", request: &ir.Request{}, answer: &ir.Answer{}},
		{name: "broke off", answer: &ir.Answer{Blocks: []ir.Block{{Kind: ir.KindText, Text: "So"}}}, want: []attribute.Key{content.AttributeOutputMessages}},
		{name: "only sealed reasoning", answer: &ir.Answer{Blocks: []ir.Block{{Kind: ir.KindReasoning, Reasoning: &ir.Reasoning{OpenAI: "SEALED"}}}, Ending: ir.Ending{Stop: ir.StopTool}}, want: []attribute.Key{content.AttributeFinishReasons}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			written, _ := conversed(t, recorder, tc.request, tc.answer)
			if len(written) != len(tc.want) {
				t.Errorf("attributes = %v, want %v", written, tc.want)
			}

			for _, key := range tc.want {
				if _, found := written[key]; !found {
					t.Errorf("%s is missing: %v", key, written)
				}
			}
		})
	}
}

// Every attribute keeps its limit and stays JSON. A conversation loses its
// oldest messages first, an answer and the instructions their last texts.
func TestConversationLimit(t *testing.T) {
	t.Parallel()

	const limit = 400

	long := strings.Repeat("wörter \"and\" quotes\n", 40)

	cases := []struct {
		name     string
		mode     string
		messages []ir.Message
		system   []string
		want     []string
		gone     []string
	}{
		{
			name: "the oldest messages go", mode: config.ContentFull,
			messages: []ir.Message{text(ir.RoleUser, "FIRST "+long), text(ir.RoleAssistant, "SECOND "+long), text(ir.RoleUser, "THIRD"), text(ir.RoleAssistant, "FOURTH"), text(ir.RoleUser, "LAST")},
			want:     []string{`[{"role":"assistant","parts":[{"type":"text","content":"[CUT]"}]},{"role":"user","parts":[{"type":"text","content":"THIRD"}]}`, "FOURTH", "LAST"},
			gone:     []string{"FIRST", "SECOND"},
		},
		{
			name: "the newest message is cut when it is too long alone", mode: config.ContentFull,
			messages: []ir.Message{text(ir.RoleUser, "FIRST"), text(ir.RoleUser, "LAST "+long)},
			want:     []string{`[{"role":"user","parts":[{"type":"text","content":"[CUT]"}]},{"role":"user","parts":[{"type":"text","content":"LAST `, `[CUT]"}]}]`},
			gone:     []string{"FIRST"},
		},
		{
			name: "arguments that are cut become a text", mode: config.ContentFull,
			messages: []ir.Message{{Role: ir.RoleAssistant, Blocks: []ir.Block{{Kind: ir.KindCall, Call: &ir.Call{ID: "c", Name: ir.ToolName{Name: "write"}, Input: `{"text":"` + strings.Repeat("a", 900) + `"}`}}}}},
			want:     []string{`"arguments":"{\"text\":\"aaa`, `[CUT]"`},
		},
		{
			name: "redacted", mode: config.ContentRedacted,
			messages: []ir.Message{text(ir.RoleUser, "FIRST "+long), text(ir.RoleUser, "LAST for Eva")},
			want:     []string{"LAST for [NAME]"},
			gone:     []string{"FIRST", "Eva"},
		},
		{
			name: "the first instructions stay", mode: config.ContentFull,
			system: []string{"FIRST", long, "LAST"},
			want:   []string{`[{"type":"text","content":"FIRST"},{"type":"text","content":"wörter`, `{"type":"text","content":"[CUT]"}]`},
			gone:   []string{"LAST"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			recorder := content.New(tc.mode, content.WithScanner(newScanner()), content.WithLimit(limit))
			written, _ := conversed(t, recorder, &ir.Request{System: tc.system, Messages: tc.messages}, &ir.Answer{Blocks: []ir.Block{{Kind: ir.KindText, Text: long + long}}})

			key := content.AttributeInputMessages
			if tc.system != nil {
				key = content.AttributeSystemInstructions
			}

			for _, checked := range []attribute.Key{key, content.AttributeOutputMessages} {
				value := written[checked].AsString()
				if len(value) == 0 || len(value) > limit || !json.Valid([]byte(value)) {
					t.Errorf("%s has %d bytes of at most %d, valid JSON %t: %s", checked, len(value), limit, json.Valid([]byte(value)), value)
				}
			}

			got := written[key].AsString()

			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("recorded\n     %s\nwant %s", got, want)
				}
			}

			for _, gone := range tc.gone {
				if strings.Contains(got, gone) {
					t.Errorf("recorded %q:\n%s", gone, got)
				}
			}
		})
	}
}

// BenchmarkConversation measures what the attributes of the GenAI
// conventions cost for a long conversation. With `none` there is no
// recorder: the conversation is never read, and nothing is allocated.
func BenchmarkConversation(b *testing.B) {
	turn := strings.Repeat("some code and \"text\" ", 180)

	request := &ir.Request{System: []string{"Be brief."}}
	for range 100 {
		request.Messages = append(request.Messages, text(ir.RoleUser, turn), text(ir.RoleAssistant, turn))
	}

	answer := &ir.Answer{ID: "msg_1", Blocks: []ir.Block{{Kind: ir.KindText, Text: turn}}, Ending: ir.Ending{Stop: ir.StopEnd}}
	person := content.Person{Names: []string{"Eva Li Muster", "eva.muster@example.com"}}

	cases := []struct {
		name     string
		recorder *content.Recorder
	}{
		{name: "none", recorder: content.New(config.ContentNone)},
		{name: "full", recorder: content.New(config.ContentFull)},
		{name: "redacted", recorder: content.New(config.ContentRedacted, content.WithScanner(newScanner()))},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			tracer := sdktrace.NewTracerProvider().Tracer("bench")

			b.ReportAllocs()

			for b.Loop() {
				_, span := tracer.Start(context.Background(), "request")
				tc.recorder.Conversation(span, person, func() *ir.Request { return request })
				tc.recorder.Answer(span, person, func() *ir.Answer { return answer })
				span.End()
			}
		})
	}
}
