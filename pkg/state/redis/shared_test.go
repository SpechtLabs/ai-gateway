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

	// Only the value that is named goes.
	if forgetErr := store.Unset(t.Context(), "mcp:session:a", []byte("another")); forgetErr != nil {
		t.Fatal(forgetErr.Display())
	}

	if kept, _ := store.Take(t.Context(), "mcp:session:a", false); string(kept) != "one" {
		t.Errorf("Unset of another value left %q", kept)
	}

	if forgetErr := store.Unset(t.Context(), "mcp:session:a", []byte("one")); forgetErr != nil {
		t.Fatal(forgetErr.Display())
	}

	if kept, _ := store.Take(t.Context(), "mcp:session:a", false); kept != nil {
		t.Errorf("Unset left %q", kept)
	}

	if _, putErr = store.PutNew(t.Context(), "mcp:session:a", []byte("one"), time.Minute); putErr != nil {
		t.Fatal(putErr.Display())
	}

	// Once it is taken away, the next one is first again.
	if _, takeErr := store.Take(t.Context(), "mcp:session:a", true); takeErr != nil {
		t.Fatal(takeErr.Display())
	}

	if third, _ := store.PutNew(t.Context(), "mcp:session:a", []byte("three"), time.Minute); string(third) != "three" {
		t.Errorf("after the removal PutNew() = %q", third)
	}
}

// Every hit counts once, whichever replica sends it, and a key that is
// left alone goes away.
func TestTally(t *testing.T) {
	store, _, client := newStore(t)

	for want := int64(1); want <= 3; want++ {
		if count, hitErr := store.Hit(t.Context(), "mcp:wiki:abc:1", time.Minute); hitErr != nil || count != want {
			t.Fatalf("Hit() = %d, %v, want %d", count, hitErr, want)
		}
	}

	if count, _ := store.Hit(t.Context(), "mcp:wiki:abc:2", time.Minute); count != 1 {
		t.Errorf("another key starts at %d", count)
	}

	if left := client.TTL(t.Context(), "aigw:tally:mcp:wiki:abc:1").Val(); left <= 0 || left > time.Minute {
		t.Errorf("the count is kept for %s, want up to a minute", left)
	}
}

// Messages come out in the order they went in, once, and go away if
// nobody picks them up.
func TestMailbox(t *testing.T) {
	store, _, client := newStore(t)

	if mail, pickErr := store.Pick(t.Context(), "mcp:ask:abc"); pickErr != nil || mail != nil {
		t.Fatalf("Pick() of nothing = %q, %v", mail, pickErr)
	}

	for _, message := range []string{"first", "second"} {
		if postErr := store.Post(t.Context(), "mcp:ask:abc", []byte(message), time.Minute); postErr != nil {
			t.Fatalf("Post() = %v", postErr)
		}
	}

	if left := client.TTL(t.Context(), "aigw:mail:mcp:ask:abc").Val(); left <= 0 || left > time.Minute {
		t.Errorf("the messages are kept for %s, want up to a minute", left)
	}

	for _, want := range []string{"first", "second", ""} {
		if mail, pickErr := store.Pick(t.Context(), "mcp:ask:abc"); pickErr != nil || string(mail) != want {
			t.Errorf("Pick() = %q, %v, want %q", mail, pickErr, want)
		}
	}

	if mail, _ := store.Pick(t.Context(), "mcp:ask:other"); mail != nil {
		t.Errorf("another key has %q", mail)
	}
}

// A published key is found by every replica until it expires, and an ID
// whose key has gone leaves the index.
func TestKeyring(t *testing.T) {
	store, _, client := newStore(t)

	if keys, listErr := store.PublishedKeys(t.Context()); listErr != nil || len(keys) != 0 {
		t.Fatalf("Published() of nothing = %v, %v", keys, listErr)
	}

	for id, key := range map[string]string{"a": "key a", "b": "key b"} {
		if publishErr := store.PublishKey(t.Context(), id, []byte(key), time.Minute); publishErr != nil {
			t.Fatal(publishErr.Display())
		}
	}

	keys, listErr := store.PublishedKeys(t.Context())
	if listErr != nil || len(keys) != 2 || string(keys["a"]) != "key a" || string(keys["b"]) != "key b" {
		t.Fatalf("Published() = %q, %v", keys, listErr)
	}

	if left := client.TTL(t.Context(), "aigw:key:a").Val(); left <= 0 || left > time.Minute {
		t.Errorf("the key is kept for %s, want up to a minute", left)
	}

	// One expires.
	client.Del(t.Context(), "aigw:key:a")

	if keys, _ = store.PublishedKeys(t.Context()); len(keys) != 1 || keys["a"] != nil {
		t.Errorf("after the expiry Published() = %q", keys)
	}

	if left := client.SMembers(t.Context(), "aigw:keys").Val(); len(left) != 1 || left[0] != "b" {
		t.Errorf("the index holds %v, want only b", left)
	}
}

// News comes out in the order it went in, once per reader, and a reader
// that starts later sees only what comes after.
func TestFeed(t *testing.T) {
	store, _, _ := newStore(t)

	news, cursor, readErr := store.News(t.Context(), "")
	if readErr != nil || len(news) != 0 || cursor == "" {
		t.Fatalf("News() of an empty feed = %q, %q, %v", news, cursor, readErr)
	}

	for _, piece := range []string{"one", "two"} {
		if announceErr := store.Announce(t.Context(), []byte(piece)); announceErr != nil {
			t.Fatal(announceErr.Display())
		}
	}

	_, late, _ := store.News(t.Context(), "")

	news, cursor, readErr = store.News(t.Context(), cursor)
	if readErr != nil || len(news) != 2 || string(news[0]) != "one" || string(news[1]) != "two" {
		t.Fatalf("News() = %q, %v", news, readErr)
	}

	if again, same, _ := store.News(t.Context(), cursor); len(again) != 0 || same != cursor {
		t.Errorf("the same news came twice: %q", again)
	}

	if announceErr := store.Announce(t.Context(), []byte("three")); announceErr != nil {
		t.Fatal(announceErr.Display())
	}

	for name, from := range map[string]string{"the first reader": cursor, "the one that started later": late} {
		if news, _, _ = store.News(t.Context(), from); len(news) != 1 || string(news[0]) != "three" {
			t.Errorf("%s got %q, want only the third piece", name, news)
		}
	}
}
