package endpoint_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/provider"
)

func (gateway *gateway) get(t *testing.T, who, path string) *httptest.ResponseRecorder {
	t.Helper()

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody)
	if who != "" {
		request.Header.Set("Authorization", "Bearer "+who+"-"+tokenMarker)
	}

	recorder := httptest.NewRecorder()
	gateway.handler.ServeHTTP(recorder, request)

	return recorder
}

// Tools written for LiteLLM read these lists to set clients up.
func TestListsOfLiteLLM(t *testing.T) {
	t.Parallel()

	gateway := newGateway(t, nil)

	for _, path := range []string{"/model/info", "/v1/model/info"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			body := gateway.get(t, "other", path).Body.String()

			opus := gjson.Get(body, `data.#(model_name=="opus").model_info`)
			for name, want := range map[string]string{
				"id": "opus", "display_name": "Opus", "setup.priority": "5", "max_input_tokens": "1000000", "max_output_tokens": "128000",
				"input_cost_per_token": "0.000001", "mode": "chat", "access_groups.0": "all",
			} {
				if got := opus.Get(name).String(); got != want {
					t.Errorf("%s = %q, want %q in %s", name, got, want, opus.Raw)
				}
			}

			// Nobody learns of a model they can't use, or where models run.
			if strings.Contains(body, "fable") || strings.Contains(body, "vendor/") || strings.Contains(body, `"main"`) {
				t.Errorf("the list shows too much: %s", body)
			}
		})
	}

	t.Run("groups", func(t *testing.T) {
		t.Parallel()

		body := gateway.get(t, "engineer", "/model_group/info").Body.String()

		if got := gjson.Get(body, `data.#.model_group`).Raw; got != `["fable","opus","haiku"]` {
			t.Errorf("groups = %s", got)
		}

		if got := gjson.Get(body, `data.#(model_group=="opus").max_output_tokens`).Int(); got != 128_000 {
			t.Errorf("max_output_tokens = %d in %s", got, body)
		}
	})

	t.Run("needs a sign-in", func(t *testing.T) {
		t.Parallel()

		if recorder := gateway.get(t, "", "/model/info"); recorder.Code != http.StatusUnauthorized || strings.Contains(recorder.Body.String(), "opus") {
			t.Errorf("status = %d, body = %s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("the model list has the details too", func(t *testing.T) {
		t.Parallel()

		body := gateway.get(t, "other", "/models").Body.String()

		if got := gjson.Get(body, `data.#(id=="opus").metadata.setup.priority`).Int(); got != 5 {
			t.Errorf("metadata is missing in %s", body)
		}
	})
}

// LiteLLM serves every API with and without `/v1`.
func TestPathsWithoutVersion(t *testing.T) {
	t.Parallel()

	gateway := newGateway(t, respond(http.StatusOK, "application/json", answered))
	gateway.prove("none")

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/messages", strings.NewReader(prompt("opus", `,"max_tokens":10`)))
	request.Header.Set("Authorization", "Bearer other-"+tokenMarker)

	recorder := httptest.NewRecorder()
	gateway.handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), answerMarker) {
		t.Errorf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

// An upstream that rejects a field never sees it, also when the field sits
// inside another one.
func TestDroppedFields(t *testing.T) {
	t.Parallel()

	var sent string

	gateway := newGateway(t, func(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
		sent = string(call.Body)

		return respond(http.StatusOK, "application/json", answered)(ctx, call)
	})
	gateway.prove("none")

	more := `,"max_tokens":10,"temperature":0.2,"output_config":{"effort":"high","format":{"type":"json_schema"}}`
	if recorder := gateway.post(t, "other", prompt("haiku", more)); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}

	if gjson.Get(sent, "temperature").Exists() || gjson.Get(sent, "output_config.effort").Exists() {
		t.Errorf("the upstream got a dropped field: %s", sent)
	}

	if got := gjson.Get(sent, "output_config.format.type").String(); got != "json_schema" || !strings.Contains(sent, promptMarker) {
		t.Errorf("the upstream lost more than the dropped fields: %s", sent)
	}
}
