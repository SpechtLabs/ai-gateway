package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
)

const (
	// outputStatusLine is the output format for a coding agent's status
	// line.
	outputStatusLine = "statusline"

	// lineFresh is how long an answer of the gateway is shown before the
	// next one is asked for. A status line runs every second or so.
	lineFresh = 3 * time.Minute

	// lineRetry is how long a failed attempt is remembered, so that a
	// machine without a network doesn't wait for the gateway every second.
	lineRetry = 30 * time.Second

	// lineWait bounds the one call. A status line that hangs is worse than
	// one that is empty.
	lineWait = 2 * time.Second

	centsPerDollar = 100
)

// keptLine is the file that remembers the gateway's last answer.
type keptLine struct {
	// At is when the gateway was asked.
	At time.Time `json:"at"`

	// Budgets are what it answered. The line is made from them each time,
	// so that the time to the reset stays right.
	Budgets []v1alpha1.Budget `json:"budgets,omitempty"`

	// Failed is set when it didn't answer, or the person isn't signed in.
	Failed bool `json:"failed,omitempty"`
}

// runStatusLine prints the line. It never fails: whatever goes wrong, the
// status line of the coding agent stays empty and the agent keeps working.
func runStatusLine(cmd *cobra.Command, opts *options) error { //nolint:golint-sl,nolintlint // RunE returns error.
	now := time.Now()
	path := linePath(opts)

	kept, known := readLine(path)
	if !known || !kept.fresh(now) {
		kept = keptLine{At: now}

		budgets, asked := askBudgets(cmd, opts)
		kept.Budgets, kept.Failed = budgets, !asked

		writeLine(path, kept)
	}

	if line := statusLine(kept.Budgets, now); line != "" {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), line)
	}

	return nil
}

// fresh reports whether the answer is still good to show.
func (kept keptLine) fresh(now time.Time) bool {
	age := now.Sub(kept.At)
	if age < 0 {
		return false
	}

	if kept.Failed {
		return age < lineRetry
	}

	// A window that ended since has other numbers.
	for _, budget := range kept.Budgets {
		if budget.ResetsAt != nil && !budget.ResetsAt.After(now) {
			return false
		}
	}

	return age < lineFresh
}

func askBudgets(cmd *cobra.Command, opts *options) ([]v1alpha1.Budget, bool) {
	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return nil, false
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), lineWait)
	defer cancel()

	list, budgetsErr := client.Budgets(ctx)
	if budgetsErr != nil {
		return nil, false
	}

	return list.Items, true
}

// linePath is where the answer is kept: below XDG_CACHE_HOME, or where the
// operating system keeps what can be made again.
func linePath(opts *options) string {
	directory, chosen := opts.application.Lookup("XDG_CACHE_HOME")
	if !chosen || !filepath.IsAbs(directory) {
		found, cacheErr := os.UserCacheDir()
		if cacheErr != nil {
			return ""
		}

		directory = found
	}

	return filepath.Join(directory, "aigw", "statusline.json")
}

func readLine(path string) (keptLine, bool) {
	var kept keptLine

	content, readErr := os.ReadFile(path) //nolint:gosec // The path is this program's own file.
	if readErr != nil || json.Unmarshal(content, &kept) != nil {
		return keptLine{}, false
	}

	return kept, true
}

// writeLine keeps the answer for the next run. What a person spent is
// theirs alone, so nobody else may read the file. A file that can't be
// written costs a call to the gateway each time, and nothing else.
func writeLine(path string, kept keptLine) {
	content, encodeErr := json.Marshal(kept)
	if encodeErr != nil || path == "" {
		return
	}

	if mkdirErr := os.MkdirAll(filepath.Dir(path), 0o700); mkdirErr != nil { //nolint:mnd // Only the person enters the directory.
		return
	}

	// Two status lines may write at once, so the file appears whole.
	partial, createErr := os.CreateTemp(filepath.Dir(path), "statusline-*")
	if createErr != nil {
		return
	}

	_, writeErr := partial.Write(content)
	closeErr := partial.Close()

	if writeErr != nil || closeErr != nil || os.Rename(partial.Name(), path) != nil {
		_ = os.Remove(partial.Name())
	}
}

// statusLine says what was spent of the budget that is closest to its
// limit, and when it starts over. Without a budget with a limit it is
// empty.
func statusLine(budgets []v1alpha1.Budget, now time.Time) string {
	var tightest *v1alpha1.Budget

	for position := range budgets {
		budget := &budgets[position]
		if budget.Unlimited || budget.LimitMicros <= 0 {
			continue
		}

		// a/b > c/d without a float: a*d > c*b. Budgets are far below the
		// size at which the product leaves an int64.
		if tightest == nil || budget.SpentMicros*tightest.LimitMicros > tightest.SpentMicros*budget.LimitMicros {
			tightest = budget
		}
	}

	if tightest == nil {
		return ""
	}

	line := fmt.Sprintf("%s of %s %s", cents(tightest.SpentMicros), cents(tightest.LimitMicros), tightest.Name)
	if tightest.ResetsAt != nil && tightest.ResetsAt.After(now) {
		line += ", resets in " + remaining(tightest.ResetsAt.Sub(now))
	}

	return line
}

// cents writes millionths of a dollar with two decimals.
func cents(micros int64) string {
	const perCent = microsPerDollar / centsPerDollar

	rounded := (micros + perCent/2) / perCent

	return fmt.Sprintf("$%d.%02d", rounded/centsPerDollar, rounded%centsPerDollar)
}

// remaining writes a time span with its two largest units.
func remaining(left time.Duration) string {
	const day = 24 * time.Hour

	switch {
	case left >= day:
		return fmt.Sprintf("%dd %dh", left/day, left%day/time.Hour)
	case left >= time.Hour:
		return fmt.Sprintf("%dh %dm", left/time.Hour, left%time.Hour/time.Minute)
	case left >= time.Minute:
		return fmt.Sprintf("%dm", left/time.Minute)
	default:
		return "under a minute"
	}
}
