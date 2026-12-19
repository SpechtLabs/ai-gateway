package content_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/secret"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/content"
)

func newScanner() *secret.Scanner {
	return secret.New([]byte("key"), secret.WithTimeLimit(time.Hour))
}

// recorded returns what a recorder writes for a request, and whether it
// asked for the content.
func recorded(tb testing.TB, recorder *content.Recorder, text string) (value string, asked bool) {
	tb.Helper()

	spans := tracetest.NewSpanRecorder()
	_, span := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)).Tracer("test").Start(context.Background(), "request")

	person := content.Person{Names: []string{"Eva Li Muster", "eva.muster@example.com", ""}}

	recorder.Input(span, person, func() []byte {
		asked = true

		return []byte(text)
	})
	span.End()

	for _, entry := range spans.Ended()[0].Attributes() {
		if entry.Key != content.AttributeInput {
			tb.Errorf("unexpected attribute %s", entry.Key)
		}

		value = entry.Value.AsString()
	}

	return value, asked
}

func TestModes(t *testing.T) {
	t.Parallel()

	scanner := content.WithScanner(newScanner())

	cases := []struct {
		name     string
		recorder *content.Recorder
		want     string
		asks     bool
	}{
		{name: "none", recorder: content.New(config.ContentNone, scanner)},
		{name: "not set", recorder: content.New("", scanner)},
		{name: "a typo", recorder: content.New("Full", scanner)},
		{name: "redacted without a scanner", recorder: content.New(config.ContentRedacted)},
		{name: "redacted", recorder: content.New(config.ContentRedacted, scanner), want: "MARKER [EMAIL]", asks: true},
		{name: "full", recorder: content.New(config.ContentFull), want: "MARKER a@example.com", asks: true},
		{name: "cut", recorder: content.New(config.ContentFull, content.WithLimit(8)), want: "MAR[CUT]", asks: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got, asked := recorded(t, tc.recorder, "MARKER a@example.com"); got != tc.want || asked != tc.asks {
				t.Errorf("recorded %q, asked for content: %t", got, asked)
			}
		})
	}
}

func TestNotSampled(t *testing.T) {
	t.Parallel()

	content.New(config.ContentFull).Output(noop.Span{}, content.Person{}, func() []byte {
		t.Error("asked for content that nobody will see")

		return nil
	})
}

func TestRedacted(t *testing.T) {
	t.Parallel()

	awsKey := "AKIA" + "QWERTYUIOP234567"
	awsSecret := strings.Repeat("q7Rz2KmW9x", 4)

	cases := []struct {
		name string
		text string
		want string
	}{
		{name: "harmless", text: "Version 2.1.347 of 2026-12-17 took 1797540061357 ns, see #1234567.", want: "Version 2.1.347 of 2026-12-17 took 1797540061357 ns, see #1234567."},
		{name: "name", text: "EVA MUSTER, Eva, eva.muster and Li", want: "[NAME] [NAME], [NAME], [NAME] and [NAME]"},
		{name: "parts of words", text: "evaluate Musterstadt list", want: "evaluate Musterstadt list"},
		{name: "e-mail", text: "to max.o+x@mail.example.com.", want: "to [EMAIL]."},
		{name: "phones", text: "+49 171 2345678, (555) 123-4567, 0171/2345678, 01712345678", want: "[PHONE], [PHONE], [PHONE], [PHONE]"},
		{name: "JSON", text: `{"n":1.50,"messages":[{"content":"Eva <a@example.com>"}],"eva":null}`, want: `{"[NAME]":null,"messages":[{"content":"[NAME] <[EMAIL]>"}],"n":1.50}`},
		{name: "escaped", text: `{"a":"\u0045va"}`, want: `{"a":"[NAME]"}`},
		{name: "nested", text: `{"arguments":"{\"to\":\"\\u0045va\"}"}`, want: `{"arguments":"{\"to\":\"[NAME]\"}"}`},
		{name: "phone as a number", text: `{"phone":"01712345678"}`, want: `{"phone":"[PHONE]"}`},
		{name: "encrypted and files", text: `{"encrypted_content":"gA","signature":"x","image_url":"data:image/png;base64,AA","data":"` + strings.Repeat("A", 300) + `"}`, want: `{"data":"[OMITTED]","encrypted_content":"[OMITTED]","image_url":"[OMITTED]","signature":"[OMITTED]"}`},
		{
			name: "Messages stream",
			text: "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi E\"}}\n\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"partial_json\":\"{\\\"a\\\":1}\"}}\n\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"text\":\"va!\"}}\n\n",
			want: `["Hi [NAME]!","{\"a\":1}"]`,
		},
		{
			name: "Responses stream",
			text: "data: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"delta\":\"a@exam\"}\n\ndata: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"delta\":\"ple.com\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"x\":\"a@example.com\"}}\n\n",
			want: `["[EMAIL]"]`,
		},
		{
			name: "Chat stream",
			text: "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"E\"}}]}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"va\"}}]}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"{}\"}}]}}]}\n\ndata: [DONE]\n\n",
			want: `["[NAME]","{}"]`,
		},
	}

	recorder := content.New(config.ContentRedacted, content.WithScanner(newScanner()))

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got, _ := recorded(t, recorder, tc.text); got != tc.want {
				t.Errorf("recorded\n     %s\nwant %s", got, tc.want)
			}
		})
	}

	for name, text := range map[string]string{
		"in a text":               "key " + awsKey + " and aws_secret_access_key=" + awsSecret,
		"in fields":               `{"id":"` + awsKey + `","SecretAccessKey":"` + awsSecret + `"}`,
		"in the arguments":        `{"arguments":"{\"id\":\"` + awsKey + `\",\"SecretAccessKey\":\"` + awsSecret + `\"}"}`,
		"in a connection address": "postgres://app:" + awsSecret + "@db.example.com " + awsKey,
	} {
		got, _ := recorded(t, recorder, text)
		if strings.Contains(got, awsKey) || strings.Contains(got, awsSecret) || !strings.Contains(got, "[REDACTED:aws-key:") {
			t.Errorf("%s: recorded %s", name, got)
		}
	}
}

// A cut must not go through a name or a secret and leave the first half.
func TestRedactedIsCut(t *testing.T) {
	t.Parallel()

	const limit = 100

	recorder := content.New(config.ContentRedacted, content.WithScanner(newScanner()), content.WithLimit(limit))
	key := "AKIA" + "QWERTYUIOP234567"

	for length := range 2 * limit {
		long := strings.Repeat("-", length) + " evamuster@example.com " + key + strings.Repeat(" x", 2000)

		for _, text := range []string{long, `{"a":"` + long + `","b":"Eva"}`, strings.Repeat(" ", 500) + long} {
			got, _ := recorded(t, recorder, text)
			if len(got) > limit || !strings.Contains(got, "[CUT") || strings.Contains(got, "eva") || strings.Contains(got, "AKIA") {
				t.Fatalf("%d: recorded %d bytes: %s", length, len(got), got)
			}
		}
	}
}

// Deep nesting must not overflow the stack, which would end the process.
func TestDeepNesting(t *testing.T) {
	t.Parallel()

	recorder := content.New(config.ContentRedacted, content.WithScanner(newScanner()))

	for _, start := range []string{"", "data: "} {
		recorded(t, recorder, start+strings.Repeat("[", 32<<20))
	}
}

func FuzzRedacted(f *testing.F) {
	f.Add(`{"a":["Eva",{"b":"x"}]}`)
	f.Add("data: {\"choices\":[{\"delta\":{}}]}\n\ndata: {\"delta\":3}")
	f.Add("\xff+49 171 2345678")

	recorder := content.New(config.ContentRedacted, content.WithScanner(newScanner()))

	f.Fuzz(func(t *testing.T, text string) {
		got, _ := recorded(t, recorder, text)
		if json.Valid([]byte(text)) && !json.Valid([]byte(got)) && !strings.HasSuffix(got, "[CUT]") {
			t.Errorf("%q became %q", text, got)
		}
	})
}

func BenchmarkRedacted(b *testing.B) {
	message := `{"role":"user","content":"The function reads 12 files of the project, see internal/server/main.go:1234 for Eva."},`
	body := `{"messages":[` + strings.Repeat(message, 4000) + `{}]}`
	recorder := content.New(config.ContentRedacted, content.WithScanner(newScanner()))

	b.SetBytes(int64(len(body)))
	b.ReportAllocs()

	for b.Loop() {
		recorded(b, recorder, body)
	}
}
