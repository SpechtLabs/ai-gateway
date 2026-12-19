package mocks

import (
	"context"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// Writer records what it is asked to change.
type Writer struct {
	// Problem fails every method, if set.
	Problem humane.Error

	// Revocable is the grant RevokeGrant finds.
	Revocable *store.Grant

	mutex   sync.Mutex
	entries []v1alpha1.AuditEntry
	grants  []store.Grant
	reports []v1alpha1.ShadowReport
}

var _ store.Writer = (*Writer)(nil)

func (writer *Writer) record(entry v1alpha1.AuditEntry) humane.Error {
	if writer.Problem != nil {
		return writer.Problem
	}

	writer.mutex.Lock()
	defer writer.mutex.Unlock()

	writer.entries = append(writer.entries, entry)

	return nil
}

// Block implements store.Writer.
func (writer *Writer) Block(_ context.Context, _, _ string, entry v1alpha1.AuditEntry) humane.Error {
	return writer.record(entry)
}

// Unblock implements store.Writer.
func (writer *Writer) Unblock(_ context.Context, _ string, entry v1alpha1.AuditEntry) humane.Error {
	return writer.record(entry)
}

// AddGrant implements store.Writer.
func (writer *Writer) AddGrant(_ context.Context, grant store.Grant, entry v1alpha1.AuditEntry) humane.Error {
	if recordErr := writer.record(entry); recordErr != nil {
		return recordErr
	}

	writer.mutex.Lock()
	defer writer.mutex.Unlock()

	writer.grants = append(writer.grants, grant)

	return nil
}

// RevokeGrant implements store.Writer.
func (writer *Writer) RevokeGrant(_ context.Context, identifier string, entry v1alpha1.AuditEntry, apply func(store.Grant) humane.Error) humane.Error {
	if writer.Revocable == nil || writer.Revocable.ID != identifier {
		return store.NotFound("There is no such grant.", "Use one the test knows.")
	}

	if applyErr := apply(*writer.Revocable); applyErr != nil {
		return applyErr
	}

	return writer.record(entry)
}

// SaveShadowReport implements store.Writer.
func (writer *Writer) SaveShadowReport(_ context.Context, report v1alpha1.ShadowReport, entry *v1alpha1.AuditEntry) humane.Error {
	if entry != nil {
		if recordErr := writer.record(*entry); recordErr != nil {
			return recordErr
		}
	}

	writer.mutex.Lock()
	defer writer.mutex.Unlock()

	writer.reports = append(writer.reports, report)

	return writer.Problem
}

// Recorded returns the audit log.
func (writer *Writer) Recorded() []v1alpha1.AuditEntry {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()

	return append([]v1alpha1.AuditEntry{}, writer.entries...)
}

// Added returns the stored grants.
func (writer *Writer) Added() []store.Grant {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()

	return append([]store.Grant{}, writer.grants...)
}

// Saved returns the stored shadow reports.
func (writer *Writer) Saved() []v1alpha1.ShadowReport {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()

	return append([]v1alpha1.ShadowReport{}, writer.reports...)
}
