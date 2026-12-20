// Package mocks holds hand-written stand-ins for what the directory is read
// from and published to.
package mocks

import (
	"context"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity/directory"
)

// Source returns the document it was given.
type Source struct {
	// PublishedDirectoryFunc replaces the answer, if set.
	PublishedDirectoryFunc func(ctx context.Context, issuer string) (directory.Document, humane.Error)

	mutex    sync.Mutex
	document directory.Document
	issuers  []string
}

var _ directory.Source = (*Source)(nil)

// Set replaces the document.
func (source *Source) Set(document directory.Document) {
	source.mutex.Lock()
	defer source.mutex.Unlock()

	source.document = document
}

// Issuers returns the issuers the directory was asked for, in order.
func (source *Source) Issuers() []string {
	source.mutex.Lock()
	defer source.mutex.Unlock()

	return append([]string(nil), source.issuers...)
}

// PublishedDirectory implements directory.Source.
func (source *Source) PublishedDirectory(ctx context.Context, issuer string) (directory.Document, humane.Error) {
	source.mutex.Lock()
	source.issuers = append(source.issuers, issuer)
	document := source.document
	source.mutex.Unlock()

	if source.PublishedDirectoryFunc != nil {
		return source.PublishedDirectoryFunc(ctx, issuer)
	}

	return document, nil
}
