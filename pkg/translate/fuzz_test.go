package translate_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate"
)

func seed(f *testing.F, kind string) {
	f.Helper()

	files, globErr := filepath.Glob(filepath.Join("testdata", kind, "*", "*[ens]"))
	if globErr != nil || len(files) == 0 {
		f.Fatalf("no seeds for %s: %v", kind, globErr)
	}

	for _, file := range files {
		if filepath.Ext(file) == ".golden" {
			continue
		}

		content, readErr := os.ReadFile(file)
		if readErr != nil {
			f.Fatal(readErr)
		}

		f.Add(content)
	}
}

// each calls run for all six directions.
func each(run func(direction translate.Direction)) {
	for _, client := range formats() {
		for _, upstream := range formats() {
			if client != upstream {
				run(translate.Direction{Client: client, Upstream: upstream})
			}
		}
	}
}

func FuzzRequest(f *testing.F) {
	seed(f, "requests")
	f.Fuzz(func(t *testing.T, body []byte) {
		each(func(direction translate.Direction) {
			converted, problem := translate.NewRequest(direction, body, optionsFor(direction.Upstream))
			if problem == nil && !gjson.ValidBytes(converted.Body) {
				t.Errorf("%v gives invalid JSON: %s", direction, converted.Body)
			}
		})
	})
}

func FuzzAnswer(f *testing.F) {
	seed(f, "answers")
	f.Fuzz(func(t *testing.T, body []byte) {
		each(func(direction translate.Direction) {
			response, problem := translate.NewResponse(direction, translate.ResponseOptions{})
			if problem != nil {
				t.Fatal(problem)
			}

			converted, wholeErr := response.Whole(body)
			if wholeErr == nil && !gjson.ValidBytes(converted) {
				t.Errorf("%v gives invalid JSON: %s", direction, converted)
			}

			if failure := translate.ErrorBody(direction, 0, body); !gjson.ValidBytes(failure) {
				t.Errorf("%v gives an invalid error: %s", direction, failure)
			}
		})
	})
}

func FuzzStream(f *testing.F) {
	seed(f, "streams")
	f.Fuzz(func(t *testing.T, content []byte) {
		each(func(direction translate.Direction) {
			response, problem := translate.NewResponse(direction, translate.ResponseOptions{})
			if problem != nil {
				t.Fatal(problem)
			}

			checkEvents(t, direction.Client, stream(response, content, len(content)))
		})
	})
}
