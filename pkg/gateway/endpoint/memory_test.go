package endpoint_test

import (
	"runtime"
	"strings"
	"testing"
)

// Elsewhere, a gateway kept 28 to 72 KiB for every request it had served,
// and ran out of memory after days. Here nothing of a request stays once it
// has ended. The mocks of this test keep each call and each event, which
// is what the allowance below is for.
//
// The test doesn't run in parallel: it measures the heap of the process.
func TestNothingStaysAfterARequest(t *testing.T) { //nolint:paralleltest // See above.
	const (
		requests  = 4000
		allowance = 8 << 10
	)

	// A prompt of 16 KiB: keeping one of them per request would show.
	body := prompt("opus", `,"system":"`+strings.Repeat("s", 16<<10)+`"`)
	fleet := newFleet(respond(200, "application/json", answered), nil, nil)

	serve := func(count int) {
		for range count {
			if got := fleet.post(t.Context(), "/v1/messages", body); got.Code != 200 {
				t.Fatalf("answer = %d %s", got.Code, got.Body)
			}
		}
	}

	heap := func() uint64 {
		runtime.GC()
		runtime.GC()

		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)

		return stats.HeapAlloc
	}

	// Pools and tables fill with the first requests.
	serve(200)

	before := heap()

	serve(requests)

	after := heap()

	if grown := int64(after) - int64(before); grown > requests*allowance {
		t.Errorf("the heap grew by %d bytes over %d requests, which is %d for each; want less than %d", grown, requests, grown/requests, allowance)
	} else {
		t.Logf("the heap grew by %d bytes for each of %d requests", grown/requests, requests)
	}
}
