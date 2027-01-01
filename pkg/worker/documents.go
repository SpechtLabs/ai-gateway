package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// Document is a file that replicas use.
type Document struct {
	// Name is one of the state.Document constants.
	Name string

	// Read returns the current content.
	Read func(ctx context.Context) ([]byte, humane.Error)

	// Check refuses content that replicas could not use.
	Check func(content []byte) humane.Error
}

// Prices finds the current prices by upstream and model, completely: with
// the configured ones and discounts.
type Prices interface {
	// Current asks the providers.
	Current(ctx context.Context) ([]store.Price, humane.Error)
}

// PublishDocuments shares every document that changed. A broken one is never
// shared: replicas keep the last valid version.
func (worker *Worker) PublishDocuments(ctx context.Context) humane.Error {
	for _, document := range worker.documents {
		content, problem := document.Read(ctx)
		if problem == nil {
			problem = document.Check(content)
		}

		worker.numbers.invalid(document.Name, problem != nil)

		if problem != nil {
			worker.logger.Ctx(ctx).Error("a file can't be used, the last valid version stays", zap.String("document", document.Name), zap.Error(problem))

			if fallbackErr := worker.publishStored(ctx, document); fallbackErr != nil {
				return fallbackErr
			}

			continue
		}

		if publishErr := worker.publish(ctx, document.Name, content); publishErr != nil {
			return publishErr
		}
	}

	return nil
}

// Version names a content. The same content has the same version in every
// process, so a process can tell whether a published document is the one
// its own files hold.
func Version(content []byte) string {
	sum := sha256.Sum256(content)

	return hex.EncodeToString(sum[:8])
}

func (worker *Worker) publish(ctx context.Context, name string, content []byte) humane.Error {
	document := state.Document{Name: name, Version: Version(content), Content: content}

	current, currentErr := worker.jobs.Published(ctx, name)
	if currentErr != nil {
		return currentErr
	}

	if current.Version == document.Version {
		return nil
	}

	if publishErr := worker.jobs.Publish(ctx, document); publishErr != nil {
		return publishErr
	}

	worker.logger.Ctx(ctx).Info("published a document", zap.String("document", name), zap.String("version", document.Version))

	if worker.database == nil {
		return nil
	}

	return worker.database.SaveDocument(ctx, document, worker.clock())
}

// publishStored brings back the last valid version when Redis has none.
func (worker *Worker) publishStored(ctx context.Context, document Document) humane.Error {
	current, currentErr := worker.jobs.Published(ctx, document.Name)
	if currentErr != nil || current.Version != "" || worker.database == nil {
		return currentErr
	}

	stored, storedErr := worker.database.Document(ctx, document.Name)
	if storedErr != nil || stored.Version == "" {
		return storedErr
	}

	return worker.jobs.Publish(ctx, stored)
}

// RefreshPrices shares the current prices and keeps their history.
func (worker *Worker) RefreshPrices(ctx context.Context) humane.Error {
	prices, pricesErr := worker.prices.Current(ctx)
	if pricesErr != nil {
		return pricesErr
	}

	found := map[string]map[string]config.Price{}
	for _, price := range prices {
		if found[price.Upstream] == nil {
			found[price.Upstream] = map[string]config.Price{}
		}

		found[price.Upstream][price.Model] = price.Price
	}

	content, encodeErr := json.Marshal(found)
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "The prices can't be written.", "Report this as a bug.")
	}

	if publishErr := worker.publish(ctx, state.DocumentPrices, content); publishErr != nil {
		return publishErr
	}

	if worker.database == nil {
		return nil
	}

	return worker.database.SavePrices(ctx, prices, worker.clock())
}

// ParsePrices reads the document RefreshPrices publishes.
func ParsePrices(content []byte) (map[string]map[string]config.Price, humane.Error) {
	var prices map[string]map[string]config.Price
	if parseErr := json.Unmarshal(content, &prices); parseErr != nil {
		return nil, humane.Wrap(parseErr, "The published prices can't be read.", "Update the workers and the replicas to the same version.")
	}

	return prices, nil
}
