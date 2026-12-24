package session_test

import (
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/session"
)

func TestCheck(t *testing.T) {
	t.Parallel()

	issued := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	made := session.New("mock:eva", "github", session.Session{Version: "2025-06-18", Input: rpc.InputForm | rpc.InputURL}, issued)

	cases := []struct {
		name   string
		id     string
		user   string
		server string
		at     time.Time
		valid  bool
	}{
		{name: "its owner", id: made.ID, user: "mock:eva", server: "github", at: issued.Add(time.Hour), valid: true},
		{name: "another person", id: made.ID, user: "mock:ben", server: "github", at: issued},
		{name: "another server", id: made.ID, user: "mock:eva", server: "jira", at: issued},
		{name: "names that add up to the same text", id: made.ID, user: "mock:evagit", server: "hub", at: issued},
		{name: "too old", id: made.ID, user: "mock:eva", server: "github", at: issued.Add(session.Lifetime + time.Second)},
		{name: "from the future", id: made.ID, user: "mock:eva", server: "github", at: issued.Add(-time.Hour)},
		{name: "changed", id: made.ID[:len(made.ID)-2] + "AA", user: "mock:eva", server: "github", at: issued},
		{name: "something else", id: "abc", user: "mock:eva", server: "github", at: issued},
		{name: "empty", user: "mock:eva", server: "github", at: issued},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			read, valid := session.Check(tc.id, tc.user, tc.server, tc.at)
			if valid != tc.valid {
				t.Fatalf("valid = %v, want %v", valid, tc.valid)
			}

			if valid && (read.Version != "2025-06-18" || read.Input != rpc.InputForm|rpc.InputURL || !read.IssuedAt.Equal(issued)) {
				t.Errorf("read %+v", read)
			}
		})
	}
}

func TestIDsDiffer(t *testing.T) {
	t.Parallel()

	now := time.Now()
	first, second := session.New("u", "s", session.Session{Version: "2025-11-25"}, now), session.New("u", "s", session.Session{Version: "2025-11-25"}, now)
	if first.ID == second.ID {
		t.Error("two sessions got the same ID")
	}
}
