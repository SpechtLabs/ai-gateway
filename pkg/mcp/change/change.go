// Package change tells the replicas that the tools somebody gets of an
// MCP server are no longer what they were, so that a client with an open
// stream hears of it and asks for the list again.
//
// The news travels through Redis and is a hint. A client that misses it
// asks again when the lifetime of its list ends, as it does without a
// stream.
package change

import (
	"context"
	"encoding/json"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Every is how often a replica looks for news.
const Every = time.Second

// Change says whose tools of which server changed.
type Change struct {
	// Server is the server's key.
	Server string `json:"server"`

	// User is the person it changed for. Empty means everyone.
	User string `json:"user,omitempty"`
}

// Announcer tells the replicas of a change.
type Announcer struct {
	feed state.Feed
}

// NewAnnouncer returns an announcer that writes to the feed.
func NewAnnouncer(feed state.Feed) *Announcer {
	return &Announcer{feed: feed}
}

// Tools announces that the person's tools of the server changed, such as
// after they signed in there.
func (announcer *Announcer) Tools(ctx context.Context, user, server string) humane.Error {
	// A struct of two strings always encodes.
	encoded, _ := json.Marshal(Change{Server: server, User: user})

	return announcer.feed.Announce(ctx, encoded)
}

// Watcher reads the news on a replica.
type Watcher struct {
	feed   state.Feed
	tell   func(Change)
	cursor string
}

// NewWatcher returns a watcher that hands every change to tell. Only
// what is announced after its first Poll counts.
func NewWatcher(feed state.Feed, tell func(Change)) *Watcher {
	return &Watcher{feed: feed, tell: tell}
}

// Poll reads the news since the last call. Call it every Every, from one
// goroutine.
func (watcher *Watcher) Poll(ctx context.Context) humane.Error {
	news, cursor, readErr := watcher.feed.News(ctx, watcher.cursor)
	if readErr != nil {
		return readErr
	}

	watcher.cursor = cursor

	for _, piece := range news {
		var changed Change

		// News of another kind, or of a newer version, is not for here.
		if json.Unmarshal(piece, &changed) == nil && changed.Server != "" {
			watcher.tell(changed)
		}
	}

	return nil
}
