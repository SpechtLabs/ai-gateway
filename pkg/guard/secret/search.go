package secret

import (
	"bytes"
	"slices"
	"strings"
	"time"
)

// detectorVersion has to change with every change in detectors.go or
// search.go that can give another result for the same text.
const detectorVersion = "1"

// candidatesPerCheck is how many places a limited detector looks at before
// it checks the time again.
const candidatesPerCheck = 256

// timeLimit bounds the work of the detectors without a distinctive prefix.
type timeLimit struct {
	clock      func() time.Time
	limit      time.Duration
	started    time.Time
	candidates int
	exceeded   bool
}

// allows counts one more candidate.
func (limit *timeLimit) allows() bool {
	if limit.exceeded {
		return false
	}

	if limit.candidates%candidatesPerCheck == 0 {
		now := limit.clock()
		if limit.candidates == 0 {
			limit.started = now
		}

		limit.exceeded = now.Sub(limit.started) > limit.limit
	}

	limit.candidates++

	return !limit.exceeded
}

// search goes through a text once for all detectors. At every position it
// looks up two bytes in a table. Only where an anchor has these two bytes
// does it compare the whole anchor, and only where that fits does the
// detector run.
type search struct {
	version string

	// pairs has one bit for every possible pair of bytes. It takes 8 KB, so
	// it stays in the processor's fastest cache.
	pairs [1 << 10]uint64

	// anchors are grouped by their pair.
	anchors map[uint16][]anchored
}

// anchored is an anchor with its detector.
type anchored struct {
	text     string
	offset   int
	detector detector
}

func newSearch(disabled []string) *search {
	result := &search{anchors: map[uint16][]anchored{}}

	var names []string

	for _, detector := range detectors() {
		if slices.Contains(disabled, detector.name) {
			continue
		}

		names = append(names, detector.name)

		for _, anchor := range detector.anchors {
			pair := uint16(anchor.text[anchor.offset])<<8 | uint16(anchor.text[anchor.offset+1])
			result.pairs[pair>>6] |= 1 << (pair & 63)
			result.anchors[pair] = append(result.anchors[pair], anchored{text: anchor.text, offset: anchor.offset, detector: detector})
		}
	}

	slices.Sort(names)
	result.version = detectorVersion + ":" + strings.Join(slices.Compact(names), ",")

	return result
}

// run returns the secrets of a text in order, without overlaps.
func (search *search) run(text []byte, limit *timeLimit) []Match {
	if len(text) < minimumLength {
		return nil
	}

	var matches []Match

	pair := uint16(text[0])

	for index := 1; index < len(text); index++ {
		pair = pair<<8 | uint16(text[index])

		if search.pairs[pair>>6]&(1<<(pair&63)) != 0 {
			matches = search.closer(text, index-1, pair, limit, matches)
		}
	}

	return withoutOverlaps(matches)
}

// closer compares the anchors that have a pair.
func (search *search) closer(text []byte, position int, pair uint16, limit *timeLimit, matches []Match) []Match {
	for _, anchor := range search.anchors[pair] {
		start := position - anchor.offset
		if start < 0 || !bytes.HasPrefix(text[start:], []byte(anchor.text)) {
			continue
		}

		if anchor.detector.limited && !limit.allows() {
			continue
		}

		if from, end := anchor.detector.match(text, start, start+len(anchor.text)); end > from {
			matches = append(matches, Match{Detector: anchor.detector.name, Start: from, End: end})
		}
	}

	return matches
}

// withoutOverlaps keeps the first of two matches for the same text, or the
// longer one if they start together.
func withoutOverlaps(matches []Match) []Match {
	if len(matches) < 2 {
		return matches
	}

	slices.SortStableFunc(matches, func(left, right Match) int {
		if left.Start != right.Start {
			return left.Start - right.Start
		}

		return right.End - left.End
	})

	kept := matches[:1]

	for _, match := range matches[1:] {
		if match.Start >= kept[len(kept)-1].End {
			kept = append(kept, match)
		}
	}

	return kept
}
