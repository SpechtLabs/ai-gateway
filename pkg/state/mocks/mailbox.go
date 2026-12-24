package mocks

import (
	"context"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

var _ state.Mailbox = (*Mailbox)(nil)

// Mailbox keeps messages in memory. Replicas in a test share one. It is
// safe for concurrent use.
type Mailbox struct {
	// Failure is returned by every call, if set.
	Failure humane.Error

	mutex sync.Mutex
	mail  map[string][][]byte
	keys  []string
}

// Post implements state.Mailbox.
func (mailbox *Mailbox) Post(_ context.Context, key string, message []byte, _ time.Duration) humane.Error {
	mailbox.mutex.Lock()
	defer mailbox.mutex.Unlock()

	if mailbox.Failure != nil {
		return mailbox.Failure
	}

	if mailbox.mail == nil {
		mailbox.mail = map[string][][]byte{}
	}

	mailbox.mail[key] = append(mailbox.mail[key], append([]byte(nil), message...))
	mailbox.keys = append(mailbox.keys, key)

	return nil
}

// Pick implements state.Mailbox.
func (mailbox *Mailbox) Pick(_ context.Context, key string) ([]byte, humane.Error) {
	mailbox.mutex.Lock()
	defer mailbox.mutex.Unlock()

	if mailbox.Failure != nil {
		return nil, mailbox.Failure
	}

	waiting := mailbox.mail[key]
	if len(waiting) == 0 {
		return nil, nil
	}

	mailbox.mail[key] = waiting[1:]

	return waiting[0], nil
}

// Keys returns the keys messages were left at, in order.
func (mailbox *Mailbox) Keys() []string {
	mailbox.mutex.Lock()
	defer mailbox.mutex.Unlock()

	return append([]string(nil), mailbox.keys...)
}
