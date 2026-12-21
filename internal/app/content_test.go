package app_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// With `store.content: full`, what a request carried goes from the replica
// through Redis and a worker into Postgres, and comes back to a reader of
// content and to nobody else. This is the wiring of all three roles.
func TestAllKeepsContentForItsReaders(t *testing.T) { //nolint:paralleltest // It starts a gateway on the shared test Valkey.
	running := startWith(t, func(content string) string {
		content = strings.Replace(content, "store:\n", "store:\n  content: full\n  keepContent: 1h\n", 1)

		content = strings.Replace(content, "auth:\n", "auth:\n  adminGroups: [admins]\n  contentReaders: [admins]\n", 1)

		// Content is sealed on its way, so the gateway needs a key.
		return content + "sealing: { active: test, keys: [{ id: test, secret: \"env://TEST_SEALING_KEY\" }] }\n"
	})

	status, admin := running.send(t, http.MethodGet, running.mock+"/token?user=root&name=root&groups=admins", "", "", "")
	if status != http.StatusOK {
		t.Fatalf("the mock issuer answered %d: %s", status, admin)
	}

	bearer := running.token(t, "eva")
	running.ask(t, bearer)

	var event struct {
		Items []struct {
			RequestID string `json:"requestId"`
			Content   string `json:"content"`
		} `json:"items"`
	}

	running.eventually(t, "the event says that its content is kept", func() bool {
		_, body := running.get(t, "/api/v1/usage/events", bearer)
		_ = json.Unmarshal([]byte(body), &event)

		return len(event.Items) == 1 && event.Items[0].Content == "restricted"
	})

	path := "/api/v1/usage/events/" + event.Items[0].RequestID + "/content"

	if refused, answer := running.get(t, path, bearer); refused != http.StatusForbidden || strings.Contains(answer, "hello") {
		t.Errorf("the owner got %d: %s, want 403 without the prompt", refused, answer)
	}

	var content struct {
		Sent      struct{ Format, Body string }
		Forwarded *struct{ Body string }
		Answer    *struct{ Body string }
	}

	status, body := running.get(t, path, admin)
	if status != http.StatusOK || json.Unmarshal([]byte(body), &content) != nil {
		t.Fatalf("the reader got %d: %s", status, body)
	}

	if content.Sent.Format != "messages" || !strings.Contains(content.Sent.Body, `"content":"hello"`) || content.Answer == nil || content.Answer.Body == "" {
		t.Errorf("content = %s, want the request and its answer", body)
	}

	if strings.Contains(body, bearer) {
		t.Error("the content holds the caller's token")
	}

	if listed, log := running.get(t, "/api/v1/audit", admin); listed != http.StatusOK || !strings.Contains(log, `"content.read"`) || !strings.Contains(log, event.Items[0].RequestID) {
		t.Errorf("the audit log = %d: %s, want the read of the request", listed, log)
	}

	if told, me := running.get(t, "/api/v1/me", bearer); told != http.StatusOK || !strings.Contains(me, `"contentStorage":{"retentionHours":1,`) {
		t.Errorf("/api/v1/me = %d: %s, want it to say that content is kept for an hour", told, me)
	}
}
