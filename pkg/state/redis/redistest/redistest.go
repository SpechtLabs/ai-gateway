// Package redistest lets tests share one real Valkey.
package redistest

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

const (
	key = "aigw:test:turn"

	// life ends the turn of a test process that was killed.
	life = 2 * time.Minute

	pause = 100 * time.Millisecond
)

// Alone waits until no other test uses the Valkey, also not one of a second
// `go test` on the same machine: tests empty the shared state when they
// start, and the jobs of one would store the usage events of the other. The
// turn ends with the test. A test that has it can ask again.
//
// The mark is in another database of the Valkey than the state, so that
// emptying the state leaves it.
func Alone(t testing.TB, address string) {
	t.Helper()

	marks := goredis.NewClient(&goredis.Options{Addr: address, DB: 1})
	mine := strconv.Itoa(os.Getpid()) + "/" + t.Name()

	ctx, cancel := context.WithTimeout(t.Context(), 2*life)
	defer cancel()

	for ; ; time.Sleep(pause) { //nolint:golint-sl,nolintlint // Another process has the turn, and nothing says when it ends.
		taken, takeErr := marks.SetNX(t.Context(), key, mine, life).Result()
		if takeErr != nil {
			t.Fatal(takeErr)
		}

		if taken {
			break
		}

		if holder, _ := marks.Get(t.Context(), key).Result(); holder == mine {
			_ = marks.Expire(t.Context(), key, life).Err()
			_ = marks.Close()

			return
		}

		if ctx.Err() != nil {
			t.Fatal("another test kept the Valkey for too long")
		}
	}

	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())

		if holder, _ := marks.Get(ctx, key).Result(); holder == mine {
			_ = marks.Del(ctx, key).Err()
		}

		_ = marks.Close()
	})
}
