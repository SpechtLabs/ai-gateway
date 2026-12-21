package postgres_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// TestContent stores what requests carried, reads it with its entry in the
// audit log, and deletes it when its time has ended.
func TestContent(t *testing.T) {
	database := postgrestest.New(t)

	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	short, long, missing := uuid.Must(uuid.NewV7()).String(), uuid.Must(uuid.NewV7()).String(), uuid.Must(uuid.NewV7()).String()

	content := func(id, prompt string) state.Content {
		return state.Content{
			RequestID: id, StartedAt: now.Add(-time.Minute), User: "entra:eva",
			Sent:      state.Body{Format: "messages", Text: prompt, Headers: map[string][]string{"User-Agent": {"a-program/1.0"}}},
			Forwarded: &state.Body{Format: "responses", Text: `{"input":[]}`, Truncated: true, Bytes: 9000},
			Answer:    &state.Body{Format: "messages", Text: `{"content":[]}`},
		}
	}

	// A zero byte and half a character are what a prompt can hold and
	// Postgres can't.
	odd := "{\"text\":\"a\\u0000b \xc3\"}"

	if saveErr := database.SaveContent(t.Context(), []state.Content{content(short, `{"first":true}`), content(long, odd)}, now, now.Add(time.Hour)); saveErr != nil {
		t.Fatalf("SaveContent() = %v", saveErr)
	}

	// Stored again, as two workers do, with a later end.
	if saveErr := database.SaveContent(t.Context(), []state.Content{content(long, odd)}, now, now.Add(72*time.Hour)); saveErr != nil {
		t.Fatalf("SaveContent() again = %v", saveErr)
	}

	entry := func(id string) v1alpha1.AuditEntry {
		return v1alpha1.AuditEntry{At: now, Actor: "entra:admin", Action: "content.read", Target: id}
	}

	read, readErr := database.ReadContent(t.Context(), short, now, entry(short))
	if want := content(short, `{"first":true}`); readErr != nil || !reflect.DeepEqual(read, want) {
		t.Errorf("ReadContent() = %+v, %v, want %+v", read, readErr, want)
	}

	if read, readErr = database.ReadContent(t.Context(), long, now, entry(long)); readErr != nil || read.Sent.Text == "" {
		t.Errorf("ReadContent() of the odd prompt = %+v, %v, want it stored", read, readErr)
	}

	var notFound *store.NotFoundError

	for name, id := range map[string]string{"a request without content": missing, "an ID that is none": "nothing"} {
		if _, missErr := database.ReadContent(t.Context(), id, now, entry(id)); !errors.As(missErr, &notFound) {
			t.Errorf("ReadContent() of %s = %v, want NotFoundError", name, missErr)
		}
	}

	stored, storedErr := database.StoredContent(t.Context(), []string{short, long, missing, "nothing"}, now)
	if want := map[string]bool{short: true, long: true}; storedErr != nil || !reflect.DeepEqual(stored, want) {
		t.Errorf("StoredContent() = %v, %v, want %v", stored, storedErr, want)
	}

	// After two hours the first has ended: nobody reads it, even before a
	// worker has deleted it.
	later := now.Add(2 * time.Hour)
	if _, endedErr := database.ReadContent(t.Context(), short, later, entry(short)); !errors.As(endedErr, &notFound) {
		t.Errorf("ReadContent() after the end = %v, want NotFoundError", endedErr)
	}

	if expireErr := database.ExpireContent(t.Context(), later); expireErr != nil {
		t.Fatalf("ExpireContent() = %v", expireErr)
	}

	// The time of a reader can't bring back what a worker deleted.
	if _, deletedErr := database.ReadContent(t.Context(), short, now, entry(short)); !errors.As(deletedErr, &notFound) {
		t.Errorf("ReadContent() after the deletion = %v, want NotFoundError", deletedErr)
	}

	if stored, storedErr = database.StoredContent(t.Context(), []string{short, long}, later); storedErr != nil || len(stored) != 1 || !stored[long] {
		t.Errorf("StoredContent() after the deletion = %v, %v, want only the long one", stored, storedErr)
	}

	// Two reads found content. Only they are in the log: a read of nothing
	// has nothing to record.
	log, logErr := database.Audit(t.Context(), "")
	if logErr != nil || len(log.Items) != 2 {
		t.Fatalf("Audit() = %+v, %v, want the two reads", log, logErr)
	}

	for _, item := range log.Items {
		if item.Action != "content.read" || item.Actor != "entra:admin" || (item.Target != short && item.Target != long) {
			t.Errorf("the log holds %+v, want a read by the admin of one of the requests", item)
		}
	}
}
