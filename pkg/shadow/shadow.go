// Package shadow compares a candidate with the live gateway on real
// requests, before anybody uses it.
//
// The live gateway sends copies of some requests to the candidate: what the
// client sent, what the shared state said, and the provider's answer. The
// candidate handles each copy as if it were live, but with a store that
// can't write and providers that only repeat the recorded answer. Then it
// compares its own decisions, provider request, token counts and cost with
// the live ones, and counts the differences. Neither side stores content.
//
//	shadow.go   the run, and the numbers it leaves behind
//	mirror.go   the live side, which sends copies
//	copy.go     what a copy consists of
//	replay.go   the candidate's side, which handles them
//	compare.go  what counts as a difference
package shadow

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
)

// ModeReplay is the only mode: the candidate calls no provider.
const ModeReplay = "replay"

// TagPolicies is the tag of runs that compare a candidate for the policies
// inside the live gateway, without a second version of it.
const TagPolicies = "policies"

// KeepNumbers is how long the numbers of a run stay in the shared state. The
// admin role copies them to the database.
const KeepNumbers = 7 * 24 * time.Hour

// The fields of the counter of a run. Differences have fieldDifference,
// their type and their summary, separated by separator.
const (
	fieldCompared   = "compared"
	fieldIdentical  = "identical"
	fieldDropped    = "dropped"
	fieldFailed     = "failed"
	fieldDifference = "difference"
	separator       = "\x1f"
)

// Parse reads the document that is published while a run is on. Without a
// run, the document is empty.
func Parse(content []byte) (*v1alpha1.ShadowRun, humane.Error) {
	if len(content) == 0 || string(content) == "null" {
		return nil, nil
	}

	run := &v1alpha1.ShadowRun{}
	if parseErr := json.Unmarshal(content, run); parseErr != nil {
		return nil, humane.Wrap(parseErr, "The shadow run can't be read.", "Start it again.")
	}

	return run, nil
}

// Encode returns the document for a run. Nil ends the current one.
func Encode(run *v1alpha1.ShadowRun) ([]byte, humane.Error) {
	content, encodeErr := json.Marshal(run)
	if encodeErr != nil {
		return nil, humane.Wrap(encodeErr, "The shadow run can't be written.", "Report this as a bug.")
	}

	return content, nil
}

// Counter is the name of a run's numbers in the shared state.
func Counter(identifier string) string {
	return "shadow:" + identifier
}

// Difference is one thing the candidate did differently.
type Difference struct {
	// Type is `policy`, `route`, `budget`, `request`, `usage`, `cost`,
	// `status` or `secret`.
	Type string

	// Summary describes it, without anything about the user.
	Summary string
}

func (difference Difference) field() string {
	return strings.Join([]string{fieldDifference, difference.Type, difference.Summary}, separator)
}

// NewReport turns the numbers of a run into its report.
func NewReport(run v1alpha1.ShadowRun, fields map[string]int64, examples map[string][]string) v1alpha1.ShadowReport {
	report := v1alpha1.ShadowReport{
		Run: run, Compared: fields[fieldCompared], Identical: fields[fieldIdentical], Dropped: fields[fieldDropped], Failed: fields[fieldFailed],
		Differences: []v1alpha1.ShadowDifference{},
	}

	for field, count := range fields {
		parts := strings.SplitN(field, separator, 3)
		if len(parts) != 3 {
			continue
		}

		report.Differences = append(report.Differences, v1alpha1.ShadowDifference{Type: parts[1], Summary: parts[2], Count: count, Examples: examples[field]})
	}

	slices.SortFunc(report.Differences, func(left, right v1alpha1.ShadowDifference) int {
		return cmp.Or(cmp.Compare(right.Count, left.Count), cmp.Compare(left.Type+left.Summary, right.Type+right.Summary))
	})

	return report
}
