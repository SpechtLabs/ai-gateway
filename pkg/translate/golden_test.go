package translate_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/translate"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// created is the time in all answers of the tests.
const created = 1_800_000_000

func formats() []protocol.Format {
	return []protocol.Format{protocol.FormatMessages, protocol.FormatResponses, protocol.FormatChat}
}

// models are what the gateway would send upstream.
func modelOf(format protocol.Format) string {
	return map[protocol.Format]string{
		protocol.FormatMessages: "claude-opus-5-5", protocol.FormatResponses: "gpt-6.1-sol", protocol.FormatChat: "example-model",
	}[format]
}

func optionsFor(upstream protocol.Format) translate.Options {
	return translate.Options{Model: modelOf(upstream), DefaultMaxOutput: 64000, Cache: true}
}

// fixtures calls run for every fixture and every format it can be converted
// to.
func fixtures(t *testing.T, kind, extension string, run func(t *testing.T, from, to protocol.Format, content []byte, golden string)) {
	t.Helper()

	for _, from := range formats() {
		files, globErr := filepath.Glob(filepath.Join("testdata", kind, string(from), "*"+extension))
		if globErr != nil || len(files) == 0 {
			t.Fatalf("no fixtures for %s %s: %v", kind, from, globErr)
		}

		for _, file := range files {
			content, readErr := os.ReadFile(file)
			if readErr != nil {
				t.Fatal(readErr)
			}

			for _, to := range formats() {
				if to == from {
					continue
				}

				name := strings.TrimSuffix(file, extension)
				t.Run(strings.TrimPrefix(name, "testdata/")+"/"+string(to), func(t *testing.T) {
					t.Parallel()
					run(t, from, to, content, name+".to-"+string(to)+".golden")
				})
			}
		}
	}
}

func compare(t *testing.T, golden string, got []byte) {
	t.Helper()

	if *update {
		if writeErr := os.WriteFile(golden, got, 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}

		return
	}

	want, readErr := os.ReadFile(golden)
	if readErr != nil {
		t.Fatal(readErr)
	}

	if !bytes.Equal(got, want) {
		t.Errorf("%s differs, run the tests with -update and look at the diff\ngot:\n%s", golden, got)
	}
}

func indent(t *testing.T, body []byte) []byte {
	t.Helper()

	var out bytes.Buffer
	if indentErr := json.Indent(&out, body, "", "  "); indentErr != nil {
		t.Fatalf("not JSON: %v\n%s", indentErr, body)
	}

	out.WriteByte('\n')

	return out.Bytes()
}

func TestRequests(t *testing.T) {
	t.Parallel()

	fixtures(t, "requests", ".json", func(t *testing.T, from, to protocol.Format, content []byte, golden string) {
		t.Helper()

		converted, problem := translate.NewRequest(translate.Direction{Client: from, Upstream: to}, content, optionsFor(to))
		if problem != nil {
			compare(t, golden, []byte("error: "+problem.Error()+"\n"))

			return
		}

		compare(t, golden, append([]byte("dropped: "+strings.Join(converted.Dropped, ", ")+"\n"), indent(t, converted.Body)...))
	})
}

// responseOptions come from a request that offers the tools of the answers.
func responseOptions(t testing.TB, client, upstream protocol.Format) translate.ResponseOptions {
	t.Helper()

	body, readErr := os.ReadFile(filepath.Join("testdata", "requests", string(client), "tools.json"))
	if readErr != nil {
		t.Fatal(readErr)
	}

	converted, problem := translate.NewRequest(translate.Direction{Client: client, Upstream: upstream}, body, optionsFor(upstream))
	if problem != nil {
		t.Fatal(problem)
	}

	converted.Response.Created = created

	return converted.Response
}

func newResponse(t testing.TB, client, upstream protocol.Format) translate.Response {
	t.Helper()

	response, problem := translate.NewResponse(
		translate.Direction{Client: client, Upstream: upstream}, responseOptions(t, client, upstream))
	if problem != nil {
		t.Fatal(problem)
	}

	return response
}

func TestAnswers(t *testing.T) {
	t.Parallel()

	fixtures(t, "answers", ".json", func(t *testing.T, from, to protocol.Format, content []byte, golden string) {
		t.Helper()

		converted, wholeErr := newResponse(t, to, from).Whole(content)
		if wholeErr != nil {
			t.Fatal(wholeErr)
		}

		compare(t, golden, indent(t, converted))
	})
}

func stream(response translate.Response, content []byte, size int) []byte {
	var out []byte

	for len(content) > 0 {
		n := min(size, len(content))
		out = append(out, response.Feed(content[:n])...)
		content = content[n:]
	}

	return append(out, response.Close()...)
}

func TestStreams(t *testing.T) {
	t.Parallel()

	fixtures(t, "streams", ".sse", func(t *testing.T, from, to protocol.Format, content []byte, golden string) {
		t.Helper()

		whole := stream(newResponse(t, to, from), content, len(content))
		compare(t, golden, whole)

		for _, size := range []int{1, 7, 4096} {
			if got := stream(newResponse(t, to, from), content, size); !bytes.Equal(got, whole) {
				t.Errorf("chunks of %d bytes give another result", size)
			}
		}

		for cut := range content {
			response := newResponse(t, to, from)
			got := append(append(response.Feed(content[:cut]), response.Feed(content[cut:])...), response.Close()...)

			if !bytes.Equal(got, whole) {
				t.Fatalf("a cut after byte %d gives another result", cut)
			}
		}

		checkEvents(t, to, whole)
	})
}
