package directory

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Source reads the directory from where it is kept.
type Source interface {
	// PublishedDirectory returns everything, in the form replicas load.
	// issuer is the name of the issuer whose users the directory holds.
	PublishedDirectory(ctx context.Context, issuer string) (Document, humane.Error)
}

// Shelf is where replicas find published documents.
type Shelf interface {
	// Published returns a document. An unknown one has no version.
	Published(ctx context.Context, name string) (state.Document, humane.Error)

	// Publish replaces a document.
	Publish(ctx context.Context, document state.Document) humane.Error
}
