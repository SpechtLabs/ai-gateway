package telemetry

import (
	"errors"
	"testing"

	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// A collector that is away fails every batch. The log says so once for each
// kind of failure, with what to check, and not once per batch.
func TestFailuresAreLoggedOncePerKind(t *testing.T) {
	t.Parallel()

	core, written := observer.New(zap.InfoLevel)
	handler := newFailures(otelzap.New(zap.New(core)))

	steps := []struct {
		name    string
		problem error
		lines   int
		kind    string
	}{
		{name: "nothing failed", lines: 0},
		{name: "the first failed batch of traces", problem: errors.New("traces export: context deadline exceeded: rpc error: code = Unavailable"), lines: 1, kind: "traces export"},
		{name: "the next one of the same kind", problem: errors.New("traces export: rpc error: code = Unavailable desc = name resolver error"), lines: 1, kind: "traces export"},
		{name: "another kind", problem: errors.New("failed to upload metrics: context deadline exceeded"), lines: 2, kind: "failed to upload metrics"},
		{name: "without a colon", problem: errors.New("dropped"), lines: 3, kind: "dropped"},
	}

	for _, step := range steps { // In order: each one builds on the one before.
		handler.Handle(step.problem)

		entries := written.All()
		if len(entries) != step.lines {
			t.Fatalf("%s: %d lines, want %d", step.name, len(entries), step.lines)
		}

		if step.lines == 0 {
			continue
		}

		last := entries[len(entries)-1].ContextMap()
		if last["kind"] != step.kind || last["advice"] == "" {
			t.Errorf("%s: line = %v", step.name, last)
		}
	}

	for range 2 * maxKinds {
		handler.Handle(errors.New(t.Name() + string(rune('a'+written.Len()%26)) + ": x"))
	}

	if written.Len() > maxKinds {
		t.Errorf("%d lines for more than %d kinds", written.Len(), maxKinds)
	}
}
