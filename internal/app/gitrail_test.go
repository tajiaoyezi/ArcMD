package app

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

// gitLaneRows reads a history like "A B(A) M*(B,A)": each row with its
// parents, the star at the current version.
func gitLaneRows(text string) []gitRow {
	var rows []gitRow
	for _, w := range strings.Fields(text) {
		key, parents, _ := strings.Cut(strings.TrimSuffix(w, ")"), "(")
		r := gitRow{key: strings.TrimSuffix(key, "*")}
		if r.key != key {
			r.dot = gitDotCurrent
		}
		if parents != "" {
			r.parents = strings.Split(parents, ",")
		}
		rows = append(rows, r)
	}
	return rows
}

// gitLaneClash tells which lines run through the dot of a row between their
// ends. The line to what a merge brings in runs in the lane of the row it
// comes from, any other in the lane of the row it goes to.
func gitLaneClash(rows []gitRow, lanes []int) []string {
	var out []string
	for i, r := range rows {
		for n, p := range r.parents {
			from := slices.IndexFunc(rows, func(r gitRow) bool { return r.key == p })
			lane := lanes[i]
			if n > 0 && from >= 0 {
				lane = lanes[from]
			}
			for k := from + 1; from >= 0 && k < i; k++ {
				if lanes[k] == lane {
					out = append(out, fmt.Sprintf("%s to %s through %s", p, r.key, rows[k].key))
				}
			}
		}
	}
	return out
}

func TestGitLanes(t *testing.T) {
	for _, c := range []struct {
		text  string
		lanes []int
	}{
		{"A B(A) C*(B)", []int{0, 0, 0}},
		{"A S(A) B*(A)", []int{0, 1, 0}},           // the current version is straight
		{"A R(A) B(A) M*(B,R)", []int{0, 1, 0, 0}}, // so is the way to a merge
		{"A R(A) S(A) B(A) M*(B,R)", []int{0, 1, 2, 0, 0}},
		{"A B*(A) C(A) D(A,C)", []int{0, 0, 1, 2}},
		{"A R B*(A)", []int{0, 1, 0}}, // a second beginning, as of a remote filled elsewhere
	} {
		rows := gitLaneRows(c.text)
		lanes := gitLanes(rows, map[string]int{})
		if !slices.Equal(lanes, c.lanes) {
			t.Errorf("%s: lanes %v, want %v", c.text, lanes, c.lanes)
		}
		if clash := gitLaneClash(rows, lanes); clash != nil {
			t.Errorf("%s: lanes %v: %q", c.text, lanes, clash)
		}
	}
}

// Whatever the history, no line runs through the dot of another version, also
// when rows are added or leave and the others keep their lanes.
func TestGitLanesNeverRunThroughADot(t *testing.T) {
	for seed := range int64(6000) {
		rng := rand.New(rand.NewSource(seed))
		var rows []gitRow
		for i := range 4 + rng.Intn(9) {
			r := gitRow{key: string(rune('A' + i))}
			if i > 0 && rng.Intn(12) > 0 {
				r.parents = []string{rows[max(0, i-1-rng.Intn(4))].key}
				if q := rows[rng.Intn(i)].key; rng.Intn(3) == 0 && q != r.parents[0] {
					r.parents = append(r.parents, q)
				}
			}
			rows = append(rows, r)
		}
		was := map[string]int{}
		for step := range 4 {
			// Some of the rows show, as when branches are folded.
			shown := slices.Clone(rows[:len(rows)-min(step, 2)])
			if step == 3 {
				shown = slices.DeleteFunc(slices.Clone(rows), func(gitRow) bool { return rng.Intn(4) == 0 })
			}
			if len(shown) == 0 {
				continue
			}
			shown[len(shown)-1-rng.Intn(min(3, len(shown)))].dot = gitDotCurrent
			lanes := gitLanes(shown, was)
			if clash := gitLaneClash(shown, lanes); clash != nil {
				t.Fatalf("seed %d, step %d: lanes %v before %v: %q", seed, step, lanes, was, clash)
			}
			was = map[string]int{}
			for i, r := range shown {
				was[r.key] = lanes[i]
			}
		}
	}
}

// Rows keep their lanes when more come, so that the picture does not jump.
func TestGitLanesStay(t *testing.T) {
	rows := gitLaneRows("A S(A) B*(A)")
	was := map[string]int{}
	for i, lane := range gitLanes(rows, was) {
		was[rows[i].key] = lane
	}
	lanes := gitLanes(gitLaneRows("A S(A) B(A) R(A) M*(B,R)"), was)
	if want := []int{0, 1, 0, 2, 0}; !slices.Equal(lanes, want) {
		t.Fatalf("lanes %v, want %v", lanes, want)
	}
}
