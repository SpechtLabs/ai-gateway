package mock_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/websearch"
	"github.com/spechtlabs/ai-gateway/pkg/websearch/mock"
)

func TestSearch(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		if request.Method != http.MethodPost || request.URL.Path != "/search" || string(body) != `{"query":"go","maxResults":3}` {
			writer.WriteHeader(http.StatusBadRequest)

			return
		}

		_, _ = io.WriteString(writer, `{"results":[{"url":"https://example.com","title":"T","text":"x","published":"2026-01-02"}]}`)
	}))
	t.Cleanup(server.Close)

	client := mock.New(server.URL + "/")

	got, searchErr := client.Search(t.Context(), websearch.Query{Text: "go", MaxResults: 3})
	if searchErr != nil {
		t.Fatal(searchErr.Display())
	}

	if want := []websearch.Result{{URL: "https://example.com", Title: "T", Text: "x", Published: "2026-01-02"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("results = %+v", got)
	}

	if _, failure := client.Search(t.Context(), websearch.Query{Text: "marker-query"}); failure == nil || strings.Contains(failure.Display(), "marker-query") {
		t.Errorf("failure = %v, want one without the query", failure)
	}
}
