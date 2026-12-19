package anthropic_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/source/anthropic"
)

type key string

func (key key) Token(context.Context) (string, humane.Error) { return string(key), nil }

func TestLookup(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("X-Api-Key") != "key" || request.URL.Path != "/v1/models" {
			writer.WriteHeader(http.StatusUnauthorized)

			return
		}

		answer := `{"data":[{"id":"claude-opus-5-5","max_input_tokens":1000000,"max_tokens":128000,"retires_at":"2027-09-22T00:00:00Z",
			"capabilities":{"server_tools":{"web_search":{"supported":true}}}}],"has_more":true,"last_id":"claude-opus-5-5"}`
		if request.URL.Query().Get("after_id") == "claude-opus-5-5" {
			answer = `{"data":[{"id":"claude-haiku-4-5-20251001","max_input_tokens":200000,"max_tokens":64000,"retires_at":null}],"has_more":false}`
		}

		_, _ = io.WriteString(writer, answer)
	}))
	t.Cleanup(server.Close)

	source := anthropic.New(func(upstream string) credential.Login {
		if upstream == "unknown" {
			return nil
		}

		return credential.NewHeader(key("key"), "X-Api-Key")
	})

	ask := func(name, model string) catalog.Facts {
		facts, lookupErr := source.Lookup(t.Context(), catalog.Question{Name: name, Model: model, Upstream: config.Upstream{BaseURL: server.URL}})
		if lookupErr != nil {
			t.Fatal(lookupErr.Display())
		}

		return facts
	}

	if opus := ask("a", "claude-opus-5-5"); opus.ID != "claude-opus-5-5" || opus.Limits.ContextWindow != 1_000_000 || opus.Retires != "2027-09-22" || !*opus.Capabilities.WebSearch {
		t.Errorf("opus = %+v", opus)
	}

	if haiku := ask("a", "claude-haiku-4-5"); haiku.ID != "claude-haiku-4-5-20251001" || haiku.Retires != "" || haiku.Capabilities.WebSearch != nil {
		t.Errorf("haiku = %+v", haiku)
	}

	for name, model := range map[string]string{"a": "claude-opus-9", "unknown": "claude-opus-5-5"} {
		if facts := ask(name, model); facts.ID != "" || len(facts.Notes) != 1 {
			t.Errorf("%s at %s = %+v", model, name, facts)
		}
	}
}
