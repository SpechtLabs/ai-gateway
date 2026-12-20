package setup

import (
	"slices"
	"strings"
)

// diffContext is how many unchanged lines a Diff shows around a change.
const diffContext = 2

// Diff shows what changes between two texts, line by line: `+` for a line
// that comes, `-` for one that goes, and a few lines around them. Texts
// that are equal have no Diff.
func Diff(before, after string) string {
	if before == after {
		return ""
	}

	old, current := lines(before), lines(after)
	common := longestCommon(old, current)

	var marked []string

	for from, to := 0, 0; from < len(old) || to < len(current); {
		switch {
		case from < len(old) && to < len(current) && old[from] == current[to]:
			marked = append(marked, "  "+old[from])
			from++
			to++
		case from < len(old) && (to == len(current) || common[from+1][to] >= common[from][to+1]):
			marked = append(marked, "- "+old[from])
			from++
		default:
			marked = append(marked, "+ "+current[to])
			to++
		}
	}

	return strings.Join(near(marked), "\n")
}

// lines splits a text and drops the line ends, both kinds.
func lines(text string) []string {
	if text == "" {
		return nil
	}

	split := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for position, line := range split {
		split[position] = strings.TrimSuffix(line, "\r")
	}

	return split
}

// longestCommon returns, for every pair of positions, how many lines the
// rests of the two texts have in common. The files are small.
func longestCommon(old, current []string) [][]int {
	common := make([][]int, len(old)+1)
	for row := range common {
		common[row] = make([]int, len(current)+1)
	}

	for from, gone := range slices.Backward(old) {
		for to, come := range slices.Backward(current) {
			if gone == come {
				common[from][to] = common[from+1][to+1] + 1

				continue
			}

			common[from][to] = max(common[from+1][to], common[from][to+1])
		}
	}

	return common
}

// near keeps the changed lines and the few around them, and marks what it
// left out.
func near(marked []string) []string {
	keep := make([]bool, len(marked))

	for position, line := range marked {
		if strings.HasPrefix(line, "  ") {
			continue
		}

		for around := max(position-diffContext, 0); around <= min(position+diffContext, len(marked)-1); around++ {
			keep[around] = true
		}
	}

	// A gap of one line is shown as that line: the mark would be as long.
	for position := range marked {
		before := position == 0 || keep[position-1]
		after := position == len(marked)-1 || keep[position+1]

		if !keep[position] && before && after {
			keep[position] = true
		}
	}

	var shown []string

	for position, line := range marked {
		switch {
		case keep[position]:
			shown = append(shown, line)
		case position == 0 || keep[position-1]:
			shown = append(shown, "  ...")
		}
	}

	return shown
}
