package directory_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/directory"
	"github.com/spechtlabs/ai-gateway/pkg/identity/directory/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// A display name that looks like an object ID is ignored. The log says so
// once for each version, also when the worker was faster to publish it.
func TestNamesThatLookLikeIDs(t *testing.T) {
	t.Parallel()

	source, shelf := &mocks.Source{}, &mocks.Shelf{}
	core, logged := observer.New(zap.WarnLevel)
	publisher := directory.NewPublisher(source, shelf, "entra", otelzap.New(zap.New(core)))

	plain := directory.Document{Groups: []directory.Group{{ID: "group-1", Name: "Engineering"}}}
	disguised := directory.Document{Groups: []directory.Group{{ID: "group-1", Name: "Engineering"}, {ID: "group-2", Name: objectID}}}
	another := directory.Document{Groups: disguised.Groups, Users: []directory.User{{UserName: signIn}}}

	steps := []struct {
		name     string
		document directory.Document
		want     int
	}{
		{name: "ordinary names", document: plain},
		{name: "a name that looks like an ID", document: disguised, want: 1},
		{name: "the same version again", document: disguised, want: 1},
		{name: "the next version", document: another, want: 2},
	}

	for _, step := range steps {
		source.Set(step.document)

		for range 2 {
			if publishErr := publisher.Publish(t.Context()); publishErr != nil {
				t.Fatal(publishErr.Display())
			}
		}

		if entries := logged.FilterMessageSnippet("look like object IDs").All(); len(entries) != step.want {
			t.Errorf("%s: %d lines in the log, want %d", step.name, len(entries), step.want)
		}
	}
}

func TestPublish(t *testing.T) {
	t.Parallel()

	source, shelf := &mocks.Source{}, &mocks.Shelf{}
	publisher := directory.NewPublisher(source, shelf, "entra", otelzap.New(zap.NewNop()))

	one := directory.Document{Users: []directory.User{{UserName: signIn}}}
	two := directory.Document{Users: []directory.User{{UserName: signIn, Inactive: true}}}

	steps := []struct {
		name   string
		before func()
		want   int
	}{
		{name: "the first one", before: func() { source.Set(one) }, want: 1},
		{name: "nothing changed", before: func() {}, want: 1},
		{name: "a change", before: func() { source.Set(two) }, want: 2},
		{name: "Redis lost its data", before: shelf.Lose, want: 3},
		{name: "back to what it was", before: func() { source.Set(one) }, want: 4},
	}

	for _, step := range steps {
		step.before()

		if publishErr := publisher.Publish(t.Context()); publishErr != nil {
			t.Fatalf("%s: %s", step.name, publishErr.Display())
		}

		if got := len(shelf.Publications()); got != step.want {
			t.Errorf("%s: %d publications, want %d", step.name, got, step.want)
		}
	}

	last := shelf.Publications()[3]
	if last.Name != state.DocumentDirectory || last.Version != shelf.Publications()[0].Version || last.Version == shelf.Publications()[1].Version {
		t.Errorf("versions don't follow the content: %+v", shelf.Publications())
	}

	loaded := directory.NewBook()
	if loadErr := loaded.Load(last.Content); loadErr != nil {
		t.Fatal(loadErr.Display())
	}

	if _, known := loaded.Find(identity.Principal{ID: "entra:x", Name: signIn, Issuer: "entra"}); !known || source.Issuers()[0] != "entra" {
		t.Errorf("the published document doesn't hold the user, or was read for %v", source.Issuers())
	}
}

// A publication that fails is tried again soon, also without another
// change: the one that failed may have disabled someone.
func TestFollow(t *testing.T) {
	t.Parallel()

	source, shelf := &mocks.Source{}, &mocks.Shelf{}
	source.Set(directory.Document{Users: []directory.User{{UserName: signIn}}})

	failures := 1
	shelf.PublishFunc = func(context.Context, state.Document) humane.Error {
		if failures > 0 {
			failures--

			return humane.New("Redis is away.", "Start it.")
		}

		return nil
	}

	publisher := directory.NewPublisher(source, shelf, "entra", otelzap.New(zap.NewNop()))

	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)

		publisher.Follow(ctx)
	}()

	deadline := time.Now().Add(10 * time.Second)
	for len(shelf.Publications()) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}

	if got := len(shelf.Publications()); got != 1 {
		t.Errorf("%d publications, want 1", got)
	}

	stop()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the publisher didn't stop")
	}
}

// Two admin processes publish on their own. The one that read the directory
// first may write last, and then has to notice that its content is old.
func TestFollowCorrectsAnOlderPublication(t *testing.T) {
	t.Parallel()

	source, shelf := &mocks.Source{}, &mocks.Shelf{}
	old := directory.Document{Users: []directory.User{{UserName: signIn}}}
	current := directory.Document{Users: []directory.User{{UserName: signIn, Inactive: true}}}

	// This process reads the old content once, and the other one changes
	// the directory before the publication lands.
	reads := 0
	source.PublishedDirectoryFunc = func(context.Context, string) (directory.Document, humane.Error) {
		if reads++; reads == 1 {
			return old, nil
		}

		return current, nil
	}

	publisher := directory.NewPublisher(source, shelf, "entra", otelzap.New(zap.NewNop()))

	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	go publisher.Follow(ctx)

	deadline := time.Now().Add(10 * time.Second)
	for len(shelf.Publications()) < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}

	published := shelf.Publications()
	if len(published) != 2 {
		t.Fatalf("%d publications, want the old one and its correction", len(published))
	}

	loaded := directory.NewBook()
	if loadErr := loaded.Load(published[1].Content); loadErr != nil {
		t.Fatal(loadErr.Display())
	}

	if entry, _ := loaded.Find(identity.Principal{ID: "entra:x", Name: signIn, Issuer: "entra"}); !entry.Inactive {
		t.Error("the last publication is the old content")
	}
}

// Every request asks the directory, so it has to stay cheap at the size of
// a large organization.
func BenchmarkApply(b *testing.B) {
	document := directory.Document{}
	for group := range 300 {
		document.Groups = append(document.Groups, directory.Group{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", group), Name: fmt.Sprintf("team-%d", group)})
	}

	for user := range 5000 {
		document.Users = append(document.Users, directory.User{
			ExternalID: fmt.Sprintf("11111111-0000-4000-8000-%012d", user), UserName: fmt.Sprintf("person.%d@example.com", user),
			Groups: []int{user % 300, (user + 7) % 300, (user + 31) % 300},
		})
	}

	content, encodeErr := document.Encode()
	if encodeErr != nil {
		b.Fatal(encodeErr.Display())
	}

	loaded := directory.NewBook()
	if loadErr := loaded.Load(content); loadErr != nil {
		b.Fatal(loadErr.Display())
	}

	verifier := directory.NewVerifier(nil, loaded, directory.Settings{Issuer: "entra", Create: directory.CreateProvisioned})
	byID := identity.Principal{ID: "entra:11111111-0000-4000-8000-000000004242", Name: "Person.4242@example.com", Issuer: "entra", Groups: []string{"internal_user"}}
	byName := identity.Principal{ID: "entra:unknown", Name: "Person.4242@example.com", Issuer: "entra", Groups: []string{"internal_user"}}

	b.ReportMetric(float64(len(content)), "document-bytes")
	b.ReportAllocs()

	for b.Loop() {
		if _, applyErr := verifier.Apply(byID); applyErr != nil {
			b.Fatal(applyErr.Display())
		}

		if _, applyErr := verifier.Apply(byName); applyErr != nil {
			b.Fatal(applyErr.Display())
		}
	}
}

func BenchmarkLoad(b *testing.B) {
	document := directory.Document{}
	for user := range 5000 {
		document.Users = append(document.Users, directory.User{ExternalID: fmt.Sprintf("11111111-0000-4000-8000-%012d", user), UserName: fmt.Sprintf("person.%d@example.com", user), Groups: []int{}})
	}

	content, encodeErr := document.Encode()
	if encodeErr != nil {
		b.Fatal(encodeErr.Display())
	}

	loaded := directory.NewBook()

	b.ReportAllocs()

	for b.Loop() {
		if loadErr := loaded.Load(content); loadErr != nil {
			b.Fatal(loadErr.Display())
		}
	}
}
