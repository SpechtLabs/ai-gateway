package mocks

import (
	"context"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// Documents keeps documents in memory.
type Documents struct {
	// Problem fails every method, if set.
	Problem humane.Error

	mutex     sync.Mutex
	documents map[string]state.Document
}

var _ store.Documents = (*Documents)(nil)

// SaveDocument implements store.Documents.
func (documents *Documents) SaveDocument(_ context.Context, document state.Document, _ time.Time) humane.Error {
	if documents.Problem != nil {
		return documents.Problem
	}

	documents.mutex.Lock()
	defer documents.mutex.Unlock()

	if documents.documents == nil {
		documents.documents = map[string]state.Document{}
	}

	documents.documents[document.Name] = document

	return nil
}

// Document implements store.Documents.
func (documents *Documents) Document(_ context.Context, name string) (state.Document, humane.Error) {
	documents.mutex.Lock()
	defer documents.mutex.Unlock()

	document, known := documents.documents[name]
	if !known {
		document.Name = name
	}

	return document, documents.Problem
}
