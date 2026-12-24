package upstream

import (
	"strconv"
	"testing"
	"time"
)

// A full table loses the streams that ended and the one used longest
// ago. Every other stream, and the calls on it, go on. One person has no
// more than their share: their oldest goes for a new one.
func TestMakeRoom(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	canceled := map[string]bool{}

	client := &Client{streams: map[string]*stream{}}

	for number := range maxSessions {
		owner := "owner-" + strconv.Itoa(number)

		client.streams[owner] = &stream{done: make(chan struct{}), user: owner, used: start.Add(time.Duration(number) * time.Second), cancel: func() { canceled[owner] = true }}
	}

	// One ended by itself, and "owner-0" was used longest ago.
	close(client.streams["owner-7"].done)

	client.makeRoom("somebody")

	if len(client.streams) != maxSessions-1 || client.streams["owner-7"] != nil || len(canceled) != 0 {
		t.Fatalf("with an ended stream: %d left, %d canceled", len(client.streams), len(canceled))
	}

	client.streams["owner-new"] = &stream{done: make(chan struct{}), used: start.Add(time.Hour), cancel: func() {}}

	client.makeRoom("somebody")

	if len(client.streams) != maxSessions-1 || client.streams["owner-0"] != nil || len(canceled) != 1 || !canceled["owner-0"] {
		t.Errorf("with a full table: %d left, canceled %v", len(client.streams), canceled)
	}

	// Below the limit nothing goes.
	client.makeRoom("somebody")

	if len(client.streams) != maxSessions-1 || len(canceled) != 1 {
		t.Errorf("below the limit: %d left, canceled %v", len(client.streams), canceled)
	}
}

func TestMakeRoomForOnePerson(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	canceled := map[string]bool{}

	client := &Client{streams: map[string]*stream{
		"other": {done: make(chan struct{}), user: "adam", used: start.Add(-time.Hour), cancel: func() { canceled["other"] = true }},
	}}

	for number := range maxStreamsEach {
		owner := "session-" + strconv.Itoa(number)

		client.streams[owner] = &stream{done: make(chan struct{}), user: "eva", used: start.Add(time.Duration(number) * time.Second), cancel: func() { canceled[owner] = true }}
	}

	client.makeRoom("eva")

	if len(canceled) != 1 || !canceled["session-0"] || client.streams["session-0"] != nil || client.streams["other"] == nil {
		t.Errorf("canceled %v, %d left", canceled, len(client.streams))
	}

	// Somebody else opens one without anybody losing theirs.
	client.makeRoom("adam")

	if len(canceled) != 1 {
		t.Errorf("canceled %v for another person", canceled)
	}
}
