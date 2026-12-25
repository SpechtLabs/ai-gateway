package mocks

import (
	"context"
	"maps"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

var _ state.Keyring = (*Keyring)(nil)

// Keyring keeps published keys in memory. Replicas in a test share one.
// It is safe for concurrent use, and keys stay until Drop.
type Keyring struct {
	// Failure is returned by every call, if set.
	Failure humane.Error

	mutex sync.Mutex
	keys  map[string][]byte
	kept  map[string]time.Duration
}

// PublishKey implements state.Keyring.
func (keyring *Keyring) PublishKey(_ context.Context, id string, key []byte, keep time.Duration) humane.Error {
	keyring.mutex.Lock()
	defer keyring.mutex.Unlock()

	if keyring.Failure != nil {
		return keyring.Failure
	}

	if keyring.keys == nil {
		keyring.keys, keyring.kept = map[string][]byte{}, map[string]time.Duration{}
	}

	keyring.keys[id], keyring.kept[id] = key, keep

	return nil
}

// PublishedKeys implements state.Keyring.
func (keyring *Keyring) PublishedKeys(context.Context) (map[string][]byte, humane.Error) {
	keyring.mutex.Lock()
	defer keyring.mutex.Unlock()

	if keyring.Failure != nil {
		return nil, keyring.Failure
	}

	return maps.Clone(keyring.keys), nil
}

// Kept returns for how long a key was published last.
func (keyring *Keyring) Kept(id string) time.Duration {
	keyring.mutex.Lock()
	defer keyring.mutex.Unlock()

	return keyring.kept[id]
}

// Drop takes a key away, as its expiry does.
func (keyring *Keyring) Drop(id string) {
	keyring.mutex.Lock()
	defer keyring.mutex.Unlock()

	delete(keyring.keys, id)
}
