package document

import "slices"

// resizedLeaf is how long the text of a leaf was and is.
type resizedLeaf struct {
	id      string
	raw     bool
	was, is int
}

// resizedPlace is where the position pos is after the leaves got their new
// lengths.
func resizedPlace(leaves []resizedLeaf, pos int) int {
	was, is := 0, 0
	for _, l := range leaves {
		if pos <= was+l.was {
			return is + min(pos-was, l.is)
		}
		was, is = was+l.was+1, is+l.is+1
	}
	return is + pos - was
}

// relocateRuns changes what the runs of a raw block say.
func relocateRuns(runs []Run, change func(string) string) (next []Run, was, is int) {
	text := blockText(runs)
	if now := change(text); now != text {
		return []Run{{Text: now}}, Len(text), Len(now)
	}
	return runs, Len(text), Len(text)
}

func (s *Snapshot) relocateRaw(raw, frontmatter func(string) string) (leaves []resizedLeaf, changed bool) {
	for _, l := range s.Doc.Leaves() {
		size := resizedLeaf{id: l.Block.ID, raw: l.Block.Kind == "raw", was: l.End - l.Start, is: l.End - l.Start}
		if size.raw {
			runs, was, is := relocateRuns(l.Block.Runs, raw)
			changed = changed || !slices.Equal(l.Block.Runs, runs)
			l.Block.Runs, size.was, size.is = runs, was, is
		}
		leaves = append(leaves, size)
	}
	if fm := frontmatter(s.Doc.Frontmatter); fm != s.Doc.Frontmatter {
		s.Doc.Frontmatter, changed = fm, true
	}
	s.Anchor, s.Caret = resizedPlace(leaves, s.Anchor), resizedPlace(leaves, s.Caret)
	return leaves, changed
}

// RelocateRaw is Engine.RelocateRaw for one state.
func (s *Snapshot) RelocateRaw(raw, frontmatter func(string) string) bool {
	_, changed := s.relocateRaw(raw, frontmatter)
	return changed
}

// RelocateRaw changes what the raw blocks and the front matter of the page say
// in all retained states, as a file-system operation, not an editing step: an
// embedded database names its file, and a property the documents it links to.
// Undo must never restore the old names. The selection keeps its place.
func (e *Engine) RelocateRaw(raw, frontmatter func(string) string) bool {
	e.notifyBeforeChange()
	live := Snapshot{Doc: e.Doc, Anchor: e.Anchor, Caret: e.Caret}
	now, changed := live.relocateRaw(raw, frontmatter)
	e.Anchor, e.Caret = live.Anchor, live.Caret
	for _, entries := range [][]historyEntry{e.undo, e.redo} {
		leaves := slices.Clone(now)
		for i := len(entries) - 1; i >= 0; i-- { // from the live state on
			h := &entries[i]
			if h.state.Doc != nil {
				next, c := h.state.relocateRaw(raw, frontmatter)
				leaves, changed = next, changed || c
				continue
			}
			// The state differs from the one after it only in this leaf.
			if at := slices.IndexFunc(leaves, func(l resizedLeaf) bool { return l.id == h.blockID }); at >= 0 {
				l := &leaves[at]
				if l.raw {
					runs, was, is := relocateRuns(h.runs, raw)
					changed = changed || !slices.Equal(h.runs, runs)
					h.runs, l.was, l.is = runs, was, is
				} else {
					l.was = Len(blockText(h.runs))
					l.is = l.was
				}
			}
			h.state.Anchor, h.state.Caret = resizedPlace(leaves, h.state.Anchor), resizedPlace(leaves, h.state.Caret)
		}
	}
	if changed {
		e.InvalidateIndex()
		e.changed()
	}
	return changed
}
