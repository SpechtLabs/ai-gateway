package mocks

import (
	"context"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity/directory"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Shelf keeps published documents in memory.
type Shelf struct {
	// PublishFunc replaces Publish, if set.
	PublishFunc func(ctx context.Context, document state.Document) humane.Error

	mutex     sync.Mutex
	documents map[string]state.Document
	published []state.Document
}

var _ directory.Shelf = (*Shelf)(nil)

// Publications returns what was published, in order.
func (shelf *Shelf) Publications() []state.Document {
	shelf.mutex.Lock()
	defer shelf.mutex.Unlock()

	return append([]state.Document(nil), shelf.published...)
}

// Lose forgets every document, as a Redis that lost its data does.
func (shelf *Shelf) Lose() {
	shelf.mutex.Lock()
	defer shelf.mutex.Unlock()

	shelf.documents = nil
}

// Published implements directory.Shelf.
func (shelf *Shelf) Published(_ context.Context, name string) (state.Document, humane.Error) {
	shelf.mutex.Lock()
	defer shelf.mutex.Unlock()

	document, known := shelf.documents[name]
	if !known {
		document.Name = name
	}

	return document, nil
}

// Publish implements directory.Shelf.
func (shelf *Shelf) Publish(ctx context.Context, document state.Document) humane.Error {
	if shelf.PublishFunc != nil {
		if publishErr := shelf.PublishFunc(ctx, document); publishErr != nil {
			return publishErr
		}
	}

	shelf.mutex.Lock()
	defer shelf.mutex.Unlock()

	if shelf.documents == nil {
		shelf.documents = map[string]state.Document{}
	}

	shelf.documents[document.Name] = document
	shelf.published = append(shelf.published, document)

	return nil
}
