package mocks

import (
	"context"
	"slices"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/stop"
)

// Stops holds MCP switches in memory.
type Stops struct {
	// Problem fails every method, if set.
	Problem humane.Error

	mutex   sync.Mutex
	items   stop.Stops
	entries []v1alpha1.AuditEntry
}

var _ stop.Stored = (*Stops)(nil)

// Stops implements stop.Stored.
func (kept *Stops) Stops(_ context.Context, now time.Time) ([]stop.Stop, humane.Error) {
	kept.mutex.Lock()
	defer kept.mutex.Unlock()

	if kept.Problem != nil {
		return nil, kept.Problem
	}

	return kept.items.At(now).Sorted().Items, nil
}

// SetStop implements stop.Stored.
func (kept *Stops) SetStop(_ context.Context, item stop.Stop, entry v1alpha1.AuditEntry) humane.Error {
	kept.mutex.Lock()
	defer kept.mutex.Unlock()

	if kept.Problem != nil {
		return kept.Problem
	}

	kept.items, kept.entries = kept.items.With(item), append(kept.entries, entry)

	return nil
}

// LiftStop implements stop.Stored.
func (kept *Stops) LiftStop(_ context.Context, item stop.Stop, entry v1alpha1.AuditEntry) (bool, humane.Error) {
	kept.mutex.Lock()
	defer kept.mutex.Unlock()

	if kept.Problem != nil {
		return false, kept.Problem
	}

	if _, found := kept.items.Find(item.Kind, item.Subject, item.Scope); !found {
		return false, nil
	}

	kept.items, kept.entries = kept.items.Without(item), append(kept.entries, entry)

	return true, nil
}

// Recorded returns the audit entries, in the order they were written.
func (kept *Stops) Recorded() []v1alpha1.AuditEntry {
	kept.mutex.Lock()
	defer kept.mutex.Unlock()

	return slices.Clone(kept.entries)
}
