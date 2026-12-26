package editor

import (
	"cmp"
	"slices"
)

// A place can be taller than the view: a long table with one cell that
// changed, or a code block. It is then shown in stops, which together bring
// every mark in it into view.

// placeStop is one of them.
type placeStop struct {
	scroll float32 // where the page is scrolled to
	code   string  // a code block that scrolls by itself
	inner  float32 // and where that is scrolled to
}

// placeMark is where a mark stands on the page. In a code block that scrolls
// by itself that is where the block stands, and inner is where the lines are.
type placeMark struct {
	top, bottom           float32
	code                  string
	innerTop, innerBottom float32
	codeView, codeMax     float32
}

// PlaceStops is how many stops p takes to be seen, at least one.
func (e *Editor) PlaceStops(p Place) int { return max(1, len(e.placeStops(p))) }

// PlaceHidden reports whether the first change in p is in a part of a code
// block that has to be scrolled to.
func (e *Editor) PlaceHidden(p Place) bool {
	stops := e.placeStops(p)
	return len(stops) > 0 && stops[0].code != "" && e.codeScrollY[stops[0].code] != stops[0].inner
}

func (e *Editor) placeStops(p Place) []placeStop {
	y0, y1, ok := e.placeBand(p)
	if !ok {
		return nil
	}
	view := e.viewport
	at := func(y, above float32) float32 { return min(max(0, y-above), e.outlineState.scrollMax) }
	stops := []placeStop{{scroll: at(y0, max(12, min(.24*view, view-(y1-y0)-16)))}}
	if y1-y0+28 <= view && !e.scrollsInside(p) {
		return stops
	}
	seen := func(top, bottom, from, view float32) bool {
		return top >= from && top+min(bottom-top, view-20) <= from+view-4
	}
	for i, m := range e.placeMarks(p) {
		last := stops[len(stops)-1]
		next := last
		if !seen(m.top, m.bottom, last.scroll, view) {
			next.scroll = at(m.top, .24*view)
		}
		if m.code != "" {
			inner := float32(0)
			if m.code == last.code {
				inner = last.inner
			}
			if !seen(m.innerTop, m.innerBottom, inner, m.codeView) {
				inner = min(max(0, m.innerTop-.24*m.codeView), m.codeMax)
			}
			next.code, next.inner = m.code, inner
		}
		switch {
		case i == 0, last.code == "" && next.scroll == last.scroll:
			stops[len(stops)-1] = next
		case next != last:
			stops = append(stops, next)
		}
	}
	return stops
}

// scrollsInside reports whether p has a code block that scrolls by itself.
func (e *Editor) scrollsInside(p Place) bool {
	return slices.ContainsFunc(p.Blocks, func(id string) bool {
		i, ok := e.rowIDs[id]
		return ok && e.indexedRow(i).codeCompact
	})
}

// placeMarks are the marks in p from top to bottom.
func (e *Editor) placeMarks(p Place) []placeMark {
	var marks []placeMark
	idx := &e.changeIdx
	var rows []int
	for i := range e.rows {
		if b := e.rows[i].leaf.Block; b != nil && slices.Contains(p.Blocks, e.rows[i].leaf.Owner) {
			if len(idx.spansByBlock[b.ID]) > 0 || len(idx.codeKinds[b.ID]) > 0 {
				e.ensureRow(i)
			}
			rows = append(rows, i)
		}
	}
	for _, i := range rows {
		r := *e.indexedRow(i)
		id := r.leaf.Block.ID
		_, _, codeView, codeAll, _, compact := e.codeVScrollFor(r)
		add := func(top, bottom float32) {
			if !compact {
				marks = append(marks, placeMark{top: r.y + top, bottom: r.y + bottom})
				return
			}
			box := e.changeBlockVisualRect(r)
			marks = append(marks, placeMark{box.Y, box.Y + box.H, id, top, bottom, codeView, codeAll - codeView})
		}
		if r.layout != nil && e.rowShowsChangeSpans(r) {
			for _, sp := range idx.spansByBlock[id] {
				if rects := changeSpanRects(r, sp); len(rects) > 0 {
					last := rects[len(rects)-1]
					add(rects[0].Y, last.Y+last.H)
				}
			}
			if starts := e.codeBlockLineStarts(r.leaf.Block); r.leaf.Block.Kind == "code" && len(starts) > 0 {
				for _, lines := range idx.codeKinds[id] {
					if lines.start < len(starts) {
						lineH := 22 * e.zoomFactor()
						top, _, _ := codeLogicalLineSpan(&r, starts, lines.start, lineH)
						_, bottom, _ := codeLogicalLineSpan(&r, starts, min(lines.end, len(starts))-1, lineH)
						add(top, bottom)
					}
				}
			}
		}
		whole, marked := idx.wholeBlocks[id]
		if note, ok := e.rowNotes[id]; ok && idx.wholeBlocks[id].BlockID == "" {
			marks = append(marks, placeMark{top: r.y, bottom: r.y + note.rect.Y + note.rect.H})
		} else if marked && !whole.BarOnly {
			box := e.changeBlockVisualRect(r)
			marks = append(marks, placeMark{top: box.Y, bottom: box.Y + box.H})
		}
	}
	row := func(table string, row int) {
		if d, ok := e.tableDecoration(table); ok && row+1 < len(d.rows) {
			marks = append(marks, placeMark{top: d.rows[row], bottom: d.rows[row+1]})
		}
	}
	for key := range idx.tableRows {
		if slices.Contains(p.Blocks, key.tableID) {
			row(key.tableID, key.row)
		}
	}
	for key := range idx.tableCells {
		if slices.Contains(p.Blocks, key.tableID) {
			row(key.tableID, key.row)
		}
	}
	for _, key := range p.Slots {
		if y0, y1, ok := e.placeBand(Place{Slots: []string{key}}); ok {
			marks = append(marks, placeMark{top: y0, bottom: y1})
		}
	}
	slices.SortStableFunc(marks, func(a, b placeMark) int {
		return cmp.Or(cmp.Compare(a.top, b.top), cmp.Compare(a.innerTop, b.innerTop))
	})
	// Marks right below each other are one, such as the paragraphs of a new
	// section: that is read on from where it begins.
	near := 40 * e.zoomFactor()
	out := marks[:0]
	for _, m := range marks {
		if n := len(out); n > 0 && out[n-1].code == m.code {
			last := &out[n-1]
			if m.code == "" && m.top <= last.bottom+near {
				last.bottom = max(last.bottom, m.bottom)
				continue
			} else if m.code != "" && m.innerTop <= last.innerBottom+near {
				last.innerBottom = max(last.innerBottom, m.innerBottom)
				continue
			}
		}
		out = append(out, m)
	}
	return out
}
