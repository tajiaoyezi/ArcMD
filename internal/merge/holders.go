package merge

import (
	"maps"
	"slices"
	"strings"
)

// place is where a line stands: the region in which the item of a list begins
// that it belongs to, or -1, which of the items there it is, and the line it
// begins with. The line itself is code by its indentation, or not.
type place struct {
	item, nth int
	of        string
	indented  bool
}

// same reports whether two sides mean the same place. An item may be worded in
// another way on one of them, but not be about something else altogether.
func (p place) same(o place) bool {
	if p.item != o.item || p.nth != o.nth || p.indented != o.indented {
		return false
	}
	if p.of == o.of {
		return true
	}
	words := func(line string) map[string]int {
		w := wordsOf([]string{line})
		maps.DeleteFunc(w, func(word string, _ int) bool { return saysNothing(word) })
		return w
	}
	return likeness(words(p.of), words(o.of)) >= 0.25
}

// placesOf goes on with the lines of region i, and returns the places of them.
func (r *reader) placesOf(i int, lines []string) []place {
	out := make([]place, len(lines))
	begun := 0 // of the items there
	for n := range lines {
		r.item = place{item: i, nth: begun, of: lines[n]}
		before := len(r.in)
		was := slices.Clone(r.in)
		r.read(lines[n : n+1])
		p := place{item: -1, indented: r.indented}
		text := strings.TrimSpace(lines[n]) != ""
		for k, width := range r.in {
			// An item that begins with this line does not hold it.
			if width > 0 && text && !(k >= before || r.at[k] == r.item && !slices.Equal(was[:k+1], r.in[:k+1])) {
				p.item, p.nth, p.of = r.at[k].item, r.at[k].nth, r.at[k].of
			}
		}
		if slices.Contains(r.at, r.item) {
			begun++
		}
		out[n] = p
	}
	return out
}

// keepWhole sees to it that what begins on one side does not end on the other,
// and that what one side wrote into the item of a list still belongs to it: the
// other side may have deleted that item, or made something else of it. Then the
// item and the text are one conflict.
func keepWhole(chunks []Chunk) []Chunk {
	for {
		tie(chunks)
		upTo := strayed(chunks)
		if len(upTo) == 0 {
			return chunks
		}
		var out []Chunk
		for i := 0; i < len(chunks); i++ {
			ch, end := chunks[i], upTo[i]
			if end > 0 {
				ch = Chunk{Kind: ChunkConflict, BaseLines: slices.Clone(ch.BaseLines), LeftLines: slices.Clone(ch.LeftLines), RightLines: slices.Clone(ch.RightLines)}
				for i < end {
					i++
					ch.BaseLines = append(ch.BaseLines, chunks[i].BaseLines...)
					ch.LeftLines = append(ch.LeftLines, chunks[i].LeftLines...)
					ch.RightLines = append(ch.RightLines, chunks[i].RightLines...)
					end = max(end, upTo[i])
				}
				ch.ResultLines = slices.Clone(ch.BaseLines)
			}
			ch.tie = 0
			out = append(out, ch)
		}
		chunks = out
	}
}

// strayed finds the regions with a line that does not belong, in what the sides
// make together, to what it belongs to on its own side. It returns the last of
// them for each region that made it so.
func strayed(chunks []Chunk) map[int]int {
	upTo := map[int]int{}
	var own [2][][]place
	for side := range 2 {
		var r reader
		for i, ch := range chunks {
			own[side] = append(own[side], r.placesOf(i, [2][]string{ch.LeftLines, ch.RightLines}[side]))
		}
	}
	for side := range 2 { // that the conflicts are decided for
		var r reader
		for i, ch := range chunks {
			of := side
			switch ch.Kind {
			case ChunkLeftOnly:
				of = 0
			case ChunkRightOnly:
				of = 1
			}
			got := r.placesOf(i, [2][]string{ch.LeftLines, ch.RightLines}[of])
			for n, p := range got {
				is := own[of][i][n]
				if p.same(is) || (ch.Kind == ChunkUnchanged || ch.Kind == ChunkBothSame) && p.same(own[1-of][i][n]) {
					continue
				}
				from := i
				for _, item := range [2]int{p.item, is.item} {
					if item >= 0 {
						from = min(from, item)
					}
				}
				// What the other side did above it is the cause.
				for from > 0 && !slices.ContainsFunc(chunks[from:i], func(ch Chunk) bool { return !slices.Equal(ch.LeftLines, ch.RightLines) }) {
					from--
				}
				if from < i {
					upTo[from] = max(upTo[from], i)
				}
			}
		}
	}
	return upTo
}

// askTwice makes conflicts of the two places to which the sides moved the same
// line: it would stand in both.
func askTwice(chunks []Chunk) {
	type count struct{ base, left, right, gone int }
	lines := map[string]*count{}
	tell := func(ch *Chunk) map[string]*count {
		here := map[string]*count{}
		at := func(line string) *count {
			if here[line] == nil {
				here[line] = &count{}
			}
			return here[line]
		}
		for _, l := range ch.BaseLines {
			at(l).base++
		}
		for _, l := range ch.LeftLines {
			at(l).left++
		}
		for _, l := range ch.RightLines {
			at(l).right++
		}
		return here
	}
	moved := make([]map[string]*count, len(chunks))
	for i := range chunks {
		if chunks[i].Kind == ChunkUnchanged {
			continue
		}
		moved[i] = tell(&chunks[i])
		for line, n := range moved[i] {
			if saysNothing(line) {
				continue
			}
			all := lines[line]
			if all == nil {
				all = &count{}
				lines[line] = all
			}
			all.base, all.left, all.right = all.base+n.base, all.left+n.left, all.right+n.right
			if n.base > max(n.left, n.right) {
				all.gone++
			}
		}
	}
	for i := range chunks {
		ch := &chunks[i]
		if ch.Kind != ChunkLeftOnly && ch.Kind != ChunkRightOnly {
			continue
		}
		for line, n := range moved[i] {
			all := lines[line]
			if all != nil && all.gone > 0 && all.left == all.base && all.right == all.base && max(n.left, n.right) > n.base {
				ch.Kind = ChunkConflict
				break
			}
		}
	}
}
