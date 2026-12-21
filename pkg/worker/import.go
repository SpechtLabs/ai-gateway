package worker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// logEntry is a line of the gateway's log. Cloud Logging wraps it in
// jsonPayload.
type logEntry struct {
	Settlement *state.Settlement `json:"settlement"`
	Payload    *logEntry         `json:"jsonPayload"`
}

func (entry *logEntry) settlement() *state.Settlement {
	if entry.Settlement == nil && entry.Payload != nil {
		return entry.Payload.settlement()
	}

	return entry.Settlement
}

// Imported is what became of the requests in a log.
type Imported struct {
	// Charged is how many the shared state took, the ones it knew already
	// included.
	Charged int `json:"imported"`

	// TooOld is how many ended too long ago to tell whether they are
	// charged already. They were left out.
	TooOld int `json:"tooOld"`
}

// Import charges the requests that replicas could only write to their log,
// because Redis was away and they ended before it came back. It reads log
// lines, or the list `gcloud logging read --format json` prints. Most of
// them were settled a moment later, when Redis was back, and charging one
// again changes nothing. The shared state remembers that for longer than
// state.ImportWithin, and what ended before that is left out.
func Import(ctx context.Context, shared state.Store, log io.Reader, now func() time.Time) (Imported, humane.Error) {
	decoder := json.NewDecoder(log)
	imported := Imported{}

	for {
		var value json.RawMessage

		decodeErr := decoder.Decode(&value)
		if errors.Is(decodeErr, io.EOF) {
			return imported, nil
		}

		if decodeErr != nil {
			return imported, humane.Wrap(decodeErr, "The log can't be read.", "Pass only the JSON lines of the gateway, or the output of `gcloud logging read --format json`.")
		}

		settlements, parseErr := settlementsIn(value)
		if parseErr != nil {
			return imported, parseErr
		}

		for _, settlement := range settlements {
			ended := settlement.Event.StartedAt.Add(time.Duration(settlement.Event.DurationMillis) * time.Millisecond)
			if now().Sub(ended) > state.ImportWithin {
				imported.TooOld++

				continue
			}

			settlement.Late = true

			if settleErr := shared.Settle(ctx, settlement); settleErr != nil {
				return imported, settleErr
			}

			imported.Charged++
		}
	}
}

// settlementsIn finds the requests in a log entry or in a list of them.
func settlementsIn(value json.RawMessage) ([]state.Settlement, humane.Error) {
	if value[0] != '[' {
		value = slices.Concat(json.RawMessage("["), value, json.RawMessage("]"))
	}

	var entries []logEntry
	if decodeErr := json.Unmarshal(value, &entries); decodeErr != nil {
		return nil, humane.Wrap(decodeErr, "A log entry has another form than expected.", "Use the binary version that wrote the log.")
	}

	var found []state.Settlement

	for index := range entries {
		if settlement := entries[index].settlement(); settlement != nil {
			found = append(found, *settlement)
		}
	}

	return found, nil
}
