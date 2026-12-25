package catalog_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/dial"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/mock"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
	storemocks "github.com/spechtlabs/ai-gateway/pkg/store/mocks"
)

// noting notes in whose name a server is asked.
type noting struct {
	next catalog.Server

	mutex sync.Mutex
	users []string
}

func (server *noting) Send(ctx context.Context, call upstream.Call) (*http.Response, humane.Error) {
	server.mutex.Lock()
	if !slices.Contains(server.users, call.User) {
		server.users = append(server.users, call.User)
	}
	server.mutex.Unlock()

	return server.next.Send(ctx, call)
}

// asked returns who the server was asked for since the last time, and
// forgets it.
func (server *noting) asked() []string {
	server.mutex.Lock()
	defer server.mutex.Unlock()

	users := server.users
	server.users = nil

	return users
}

// A server that is told who calls is looked at in a person's name. One
// that gets a token of the gateway's is looked at again by itself, in
// the name of whoever looked last. One whose token is exchanged for the
// person's own is only looked at while that person asks.
func TestInWhoseNameAServerIsLookedAt(t *testing.T) {
	t.Parallel()

	running := httptest.NewServer(mock.NewModern())
	t.Cleanup(running.Close)

	client := upstream.New("mock", running.URL, dial.NewClient(dial.WithPrivate(true)))
	shared, named, attended := &noting{next: client}, &noting{next: client}, &noting{next: client}

	reviewer := catalog.NewReviewer(&storemocks.Tools{}, &statemocks.Jobs{}, map[string]catalog.Source{
		"shared": {Server: shared}, "named": {Server: named, Named: true}, "attended": {Server: attended, Attended: true},
	})

	steps := []struct {
		name string
		look string
		want [3][]string
	}{
		{name: "before anybody looked, only the server that needs no name is asked", want: [3][]string{{""}, nil, nil}},
		{name: "a person looks at the one with the gateway's token", look: "named", want: [3][]string{nil, {"corp:eva"}, nil}},
		{name: "and at the one with an exchanged token", look: "attended", want: [3][]string{nil, nil, {"corp:eva"}}},
		{name: "later the first is asked again in their name, and the second is not", want: [3][]string{{""}, {"corp:eva"}, nil}},
	}

	for _, step := range steps {
		if step.look != "" {
			if _, checkErr := reviewer.Check(t.Context(), step.look, "corp:eva"); checkErr != nil {
				t.Fatalf("%s: Check() = %v", step.name, checkErr)
			}
		} else if checkErr := reviewer.CheckAll(t.Context()); checkErr != nil {
			t.Fatalf("%s: CheckAll() = %v", step.name, checkErr)
		}

		if got := [3][]string{shared.asked(), named.asked(), attended.asked()}; !slices.EqualFunc(got[:], step.want[:], slices.Equal[[]string]) {
			t.Errorf("%s: asked for %v, want %v", step.name, got, step.want)
		}
	}
}
