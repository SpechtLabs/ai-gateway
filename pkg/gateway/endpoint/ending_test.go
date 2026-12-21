package endpoint_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	searchmocks "github.com/spechtlabs/ai-gateway/pkg/websearch/mocks"
)

// A client has its whole answer before the request is settled, so a slow
// Redis is not a slow gateway.
func TestAnswerDoesNotWaitForSettlement(t *testing.T) {
	t.Parallel()

	fleet := newFleet(respond(200, "application/json", answered), nil, nil)
	settling, read := make(chan struct{}), make(chan struct{})
	fleet.store.SettleFunc = func(state.Settlement) humane.Error {
		close(settling)

		select {
		case <-read:
		case <-time.After(10 * time.Second):
			t.Error("the client waited for the settlement")
		}

		return nil
	}

	server := httptest.NewServer(fleet.handler)
	defer server.Close()

	request, requestErr := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/v1/messages", strings.NewReader(prompt("opus", "")))
	if requestErr != nil {
		t.Fatal(requestErr)
	}

	request.Header.Set("Authorization", "Bearer eva")

	response, callErr := server.Client().Do(request)
	if callErr != nil {
		t.Fatal(callErr)
	}

	defer func() { _ = response.Body.Close() }()

	<-settling

	body, readErr := io.ReadAll(response.Body)

	close(read)

	if readErr != nil || string(body) != answered {
		t.Errorf("answer = %q, %v, want the provider's", body, readErr)
	}
}

// slowEnd is a provider's answer that arrives a moment after the call was
// canceled, and then breaks off.
type slowEnd struct {
	ctx  context.Context //nolint:containedctx // It stands for the call's connection.
	rest *strings.Reader
}

// Read implements io.Reader.
func (body *slowEnd) Read(buffer []byte) (int, error) {
	<-body.ctx.Done()
	time.Sleep(50 * time.Millisecond)

	if body.rest.Len() == 0 {
		return 0, io.ErrUnexpectedEOF
	}

	return body.rest.Read(buffer)
}

// Close implements io.Closer.
func (*slowEnd) Close() error { return nil }

// A turn with web searches runs beside the request. When the client leaves
// and the call is canceled, the request is charged only after that work has
// ended, because the work counts tokens until then.
func TestSearchEndsBeforeTheCharge(t *testing.T) {
	t.Parallel()

	client, leave := context.WithCancel(t.Context())
	defer leave()

	answer := func(ctx context.Context, _ provider.Call) (*provider.Response, humane.Error) {
		time.AfterFunc(20*time.Millisecond, leave)

		return &provider.Response{Status: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: &slowEnd{ctx: ctx, rest: strings.NewReader(answered)}}, nil
	}

	cannotSearch := func(settings *config.Config) {
		for index := range settings.Upstreams["a"].Models {
			settings.Upstreams["a"].Models[index].Capabilities.WebSearch = new(bool)
		}
	}

	fleet := newFleet(answer, nil, cannotSearch, execute.WithLinger(time.Millisecond), execute.WithSearch(execute.Search{Searcher: &searchmocks.Searcher{}, MaxUses: 3}))
	fleet.post(client, "/v1/messages", prompt("opus", `,"tools":[{"type":"web_search_20250305","name":"web_search"}]`))

	settlements := fleet.store.Settlements()
	if len(settlements) != 1 {
		t.Fatalf("%d settlements, want 1", len(settlements))
	}

	// Ten tokens in and five out, at one each. An estimate costs far more.
	if spent := settlements[0].Event.Cost; spent != 15 {
		t.Errorf("charged %d, want 15 for the tokens the provider reported", spent)
	}
}
