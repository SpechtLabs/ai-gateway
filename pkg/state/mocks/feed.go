package mocks

import (
	"context"
	"strconv"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

var _ state.Feed = (*Feed)(nil)

// Feed keeps news in memory. Processes in a test share one. It is safe
// for concurrent use.
type Feed struct {
	// Failure is returned by every call, if set.
	Failure humane.Error

	mutex sync.Mutex
	news  [][]byte
}

// Announce implements state.Feed.
func (feed *Feed) Announce(_ context.Context, news []byte) humane.Error {
	feed.mutex.Lock()
	defer feed.mutex.Unlock()

	if feed.Failure != nil {
		return feed.Failure
	}

	feed.news = append(feed.news, news)

	return nil
}

// News implements state.Feed. The cursor is how many pieces were read.
func (feed *Feed) News(_ context.Context, cursor string) ([][]byte, string, humane.Error) {
	feed.mutex.Lock()
	defer feed.mutex.Unlock()

	if feed.Failure != nil {
		return nil, cursor, feed.Failure
	}

	if cursor == "" {
		return nil, strconv.Itoa(len(feed.news)), nil
	}

	read, _ := strconv.Atoi(cursor)
	read = min(read, len(feed.news))

	return append([][]byte(nil), feed.news[read:]...), strconv.Itoa(len(feed.news)), nil
}
