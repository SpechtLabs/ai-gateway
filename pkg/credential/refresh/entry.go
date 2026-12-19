package refresh

import (
	"context"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// entry is the token of one Key.
type entry struct {
	cache *Cache
	key   Key

	mutex    sync.Mutex
	token    Token
	renewAt  time.Time
	running  *flight
	failedAt time.Time
}

// flight is one refresh. The result is set before done is closed.
type flight struct {
	done  chan struct{}
	token Token
	err   humane.Error
}

func (entry *entry) get(ctx context.Context) (Token, humane.Error) {
	token, waitFor := entry.current(ctx)
	if waitFor == nil {
		return token, nil
	}

	select {
	case <-waitFor.done:
		return waitFor.token, waitFor.err
	case <-ctx.Done():
		return Token{}, humane.Wrap(ctx.Err(), "The request ended while its login was renewed.", "Try again.")
	}
}

// current returns the token, or the refresh to wait for if there is none that
// works. It starts a refresh where one is due.
func (entry *entry) current(ctx context.Context) (Token, *flight) {
	entry.mutex.Lock()
	defer entry.mutex.Unlock()

	now := entry.cache.clock()
	usable := entry.token.Value != "" && (entry.token.Expires.IsZero() || now.Before(entry.token.Expires))

	if usable && (entry.renewAt.IsZero() || now.Before(entry.renewAt)) {
		return entry.token, nil
	}

	if usable && now.Sub(entry.failedAt) < retryDelay {
		return entry.token, nil
	}

	if entry.running == nil {
		entry.running = &flight{done: make(chan struct{})}

		// The refresh serves everybody, so it must not end with the request
		// that started it.
		go entry.refresh(context.WithoutCancel(ctx), entry.running)
	}

	if usable {
		return entry.token, nil
	}

	return Token{}, entry.running
}

func (entry *entry) refresh(ctx context.Context, running *flight) {
	fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	token, fetchErr := entry.cache.fetch(fetchCtx, entry.key)

	entry.mutex.Lock()
	defer entry.mutex.Unlock()

	running.token, running.err = token, fetchErr
	entry.running = nil

	close(running.done)

	if fetchErr != nil {
		entry.failedAt = entry.cache.clock()

		return
	}

	entry.token, entry.failedAt, entry.renewAt = token, time.Time{}, time.Time{}

	if !token.Expires.IsZero() {
		before := entry.cache.before
		if life := token.Expires.Sub(entry.cache.clock()); before >= life {
			before = life / 2
		}

		entry.renewAt = token.Expires.Add(-before)
	}
}

// invalidate drops the current token if it is the rejected one.
func (entry *entry) invalidate(rejected func(Token) bool) {
	entry.mutex.Lock()
	defer entry.mutex.Unlock()

	if rejected(entry.token) {
		entry.token = Token{}
	}
}
