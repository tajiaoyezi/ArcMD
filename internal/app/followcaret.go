package app

import (
	"strings"
	"unicode/utf8"

	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/egoist/mygo/ui"
)

// followCaret puts the caret of to, which shows from as it is by now, into the
// words it stood in. The user may be writing while another program, or a sync,
// changes another place of the file.
func followCaret(from, to *document) {
	switch {
	case from.source && to.source && from.sourceInit:
		was, now := from.preview, to.sourceEffectiveText()
		at := followPlaces(was, now, runeByte(was, from.sourceSelStart), runeByte(was, from.sourceSelEnd), runeByte(was, from.sourceCaret))
		for i, b := range at {
			at[i] = utf8.RuneCountInString(now[:b])
		}
		to.sourceSelStart, to.sourceSelEnd, to.sourceCaret, to.previewCaret = at[0], at[1], at[2], at[2]
	case !from.source && !to.source && from.ed != nil && to.ed != nil:
		was, now := from.ed.Text(), to.ed.Text()
		anchor, caret := from.ed.TextSelection()
		at := followPlaces(was, now, model.ByteOffset(was, anchor), model.ByteOffset(was, caret))
		to.ed.SetSelection(ui.UTF16Len(now[:at[0]]), ui.UTF16Len(now[:at[1]]))
	}
}

// runeByte is where the rune at of text begins.
func runeByte(text string, at int) int {
	for i := range text {
		if at <= 0 {
			return i
		}
		at--
	}
	return len(text)
}

// followPlaces finds the places at of the text was, in bytes, in the text now:
// in the same line, or in what became of it.
func followPlaces(was, now string, at ...int) []int {
	out := make([]int, len(at))
	if was == now {
		copy(out, at)
		return out
	}
	old, new := strings.Split(was, "\n"), strings.Split(now, "\n")
	starts := make([]int, len(new)+1)
	for i, line := range new {
		starts[i+1] = starts[i] + len(line) + 1
	}
	lines := followLines(old, new)
	for i, b := range at {
		n := strings.Count(was[:b], "\n")
		col := b - (strings.LastIndexByte(was[:b], '\n') + 1)
		if to := lines[n]; to >= 0 {
			out[i] = starts[to] + followColumn(old[n], new[to], col)
		} else {
			out[i] = min(starts[^to], len(now)) // the line is gone, and this one follows
		}
	}
	return out
}

// followLines tells for every line of old which one of new it is. For one that
// is gone, that is ^n with the line n that stands there instead.
func followLines(old, new []string) []int {
	lines := make([]int, 0, len(old))
	var gone, came int // how many lines of a change were passed, up to the next that stayed
	settle := func(next int) {
		first := len(lines)
		for i := range gone {
			best, like := ^(next - came), 0
			for j := next - came; j < next; j++ {
				if n := alike(old[first+i], new[j]); n > like {
					best, like = j, n
				}
			}
			lines = append(lines, best)
		}
		gone, came = 0, 0
	}
	n := 0
	for _, l := range history.Diff(old, new) {
		switch l.Op {
		case history.Removed:
			gone++
		case history.Added:
			came++
			n++
		default:
			settle(n)
			lines = append(lines, n)
			n++
		}
	}
	settle(n)
	return lines
}

// alike counts the bytes at both ends that the lines a and b share.
func alike(a, b string) int {
	head, tail := sharedEnds(a, b)
	return head + tail
}

// sharedEnds counts the bytes a and b begin and end with alike, in whole runes.
func sharedEnds(a, b string) (head, tail int) {
	for head < len(a) && head < len(b) {
		r, n := utf8.DecodeRuneInString(a[head:])
		if q, _ := utf8.DecodeRuneInString(b[head:]); q != r {
			break
		}
		head += n
	}
	for tail < len(a)-head && tail < len(b)-head {
		r, n := utf8.DecodeLastRuneInString(a[head : len(a)-tail])
		if q, _ := utf8.DecodeLastRuneInString(b[head : len(b)-tail]); q != r {
			break
		}
		tail += n
	}
	return head, tail
}

// followColumn finds the place col of the line was in now, which it became.
func followColumn(was, now string, col int) int {
	head, tail := sharedEnds(was, now)
	switch {
	case col <= head:
		return col
	case col >= len(was)-tail:
		return len(now) - (len(was) - col)
	}
	return len(now) - tail // it stood in the words that are others now
}
