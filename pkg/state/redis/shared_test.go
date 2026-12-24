package redis_test

import (
	"testing"
	"time"
)

// The first value of a key stays, and whoever comes second learns it.
func TestSharedValues(t *testing.T) {
	store, _, client := newStore(t)

	first, putErr := store.PutNew(t.Context(), "mcp:session:a", []byte("one"), time.Minute)
	if putErr != nil || string(first) != "one" {
		t.Fatalf("PutNew() = %q, %v", first, putErr)
	}

	second, putErr := store.PutNew(t.Context(), "mcp:session:a", []byte("two"), time.Minute)
	if putErr != nil || string(second) != "one" {
		t.Fatalf("the second PutNew() = %q, %v, want the first value", second, putErr)
	}

	if kept, takeErr := store.Take(t.Context(), "mcp:session:a", false); takeErr != nil || string(kept) != "one" {
		t.Fatalf("Take() = %q, %v", kept, takeErr)
	}

	if left := client.TTL(t.Context(), "aigw:value:mcp:session:a").Val(); left <= 0 || left > time.Minute {
		t.Errorf("the value is kept for %s, want up to a minute", left)
	}

	if extendErr := store.Extend(t.Context(), "mcp:session:a", time.Hour); extendErr != nil {
		t.Fatal(extendErr.Display())
	}

	if left := client.TTL(t.Context(), "aigw:value:mcp:session:a").Val(); left <= time.Minute {
		t.Errorf("after Extend the value is kept for %s, want about an hour", left)
	}

	// Extending nothing creates nothing.
	if extendErr := store.Extend(t.Context(), "mcp:session:none", time.Hour); extendErr != nil {
		t.Fatal(extendErr.Display())
	}

	if kept, _ := store.Take(t.Context(), "mcp:session:none", false); kept != nil {
		t.Errorf("Extend made the value %q", kept)
	}

	// Once it is taken away, the next one is first again.
	if _, takeErr := store.Take(t.Context(), "mcp:session:a", true); takeErr != nil {
		t.Fatal(takeErr.Display())
	}

	if third, _ := store.PutNew(t.Context(), "mcp:session:a", []byte("three"), time.Minute); string(third) != "three" {
		t.Errorf("after the removal PutNew() = %q", third)
	}
}
