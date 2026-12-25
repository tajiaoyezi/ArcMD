package editor

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const liveEscapeControls = "*_~=#-+.>$"

// The document stores the visible punctuation. Keep its provenance only in
// the active leaf so that typing the other delimiter later (or a space after
// an escaped heading marker) cannot turn it back into syntax.
type liveEscapes struct {
	blockID string
	rev     uint64
	offsets []int // UTF-8 byte offsets in the leaf, like the inline scanner.
	pending int   // Document UTF-16 caret after a just-typed backslash.
	version uint64
}

func (e *Editor) trackLiveEscapes() {
	s := &e.escapes
	if s.blockID == "" || s.rev == e.Revision() {
		return
	}
	c, ok := e.TextChangeSince(s.rev)
	if !ok || c.ID != s.blockID {
		*s = liveEscapes{}
		return
	}
	s.rev = e.Revision()
	if s.version != e.Version() {
		s.pending = 0
	}
	if len(s.offsets) == 0 {
		return
	}
	// Only ASCII punctuation is tracked. A byte diff also handles IME
	// previews and edits ahead of the escaped text, including emoji.
	start := 0
	for start < min(len(c.Before), len(c.After)) && c.Before[start] == c.After[start] {
		start++
	}
	oldEnd, newEnd := len(c.Before), len(c.After)
	for oldEnd > start && newEnd > start && c.Before[oldEnd-1] == c.After[newEnd-1] {
		oldEnd--
		newEnd--
	}
	kept := s.offsets[:0]
	for _, at := range s.offsets {
		switch {
		case at < start:
			kept = append(kept, at)
		case at >= oldEnd:
			kept = append(kept, at+newEnd-oldEnd)
		}
	}
	s.offsets = kept
}

func (s *liveEscapes) contains(id string, a, z int) bool {
	if s.blockID == id {
		for _, at := range s.offsets {
			if a <= at && at < z {
				return true
			}
		}
	}
	return false
}

// A live escape replaces the pending backslash with one ASCII control at
// the same caret. Restore that pending state only when undoing a tracked
// escape, never for pasted text or an arbitrary selection replacement.
func (e *Editor) Undo() {
	rev, s := e.Revision(), e.escapes
	// OnChange compacts the live offsets in place.
	s.offsets = slices.Clone(s.offsets)
	// Canceling IME preedit changes the revision without consuming an undo entry.
	var line *document.TableLineFocus
	if !e.Composing() {
		line = e.Engine.HistoryTableLine(false)
	}
	e.Buffer.Undo()
	if e.tableHint.ok && rev != e.Revision() {
		e.tableHint = tableSelection{}
	}
	if e.tableCellSel.focusOnly && rev != e.Revision() {
		e.clearTableCellSel()
	}
	if line != nil && rev != e.Revision() {
		e.restoreTableLine(line)
	}
	c, ok := e.TextChangeSince(rev)
	if !ok || c.ID != s.blockID || len(c.Before) != len(c.After) || e.Caret <= c.Start {
		return
	}
	at := document.ByteOffset(c.After, e.Caret-c.Start-1)
	if at < len(c.After) && c.After[at] == '\\' && s.contains(c.ID, at, at+1) {
		e.startEscape(e.LeafAt(e.Caret))
	}
}

func (e *Editor) Redo() {
	rev, pending := e.Revision(), e.escapes.pending
	before := e.Doc
	owner := e.Engine.LeafAt(e.Caret).Owner
	original, visible := e.tableDeleteOrigin(owner)
	line := e.Engine.HistoryTableLine(true)
	var oldTable *document.Block
	if line != nil {
		oldTable = e.Engine.BlockByID(line.TableID)
	}
	e.Buffer.Redo()
	if before != e.Doc {
		e.restoreTableDeleteFocus(before, oldTable, original, visible && owner == e.Engine.LeafAt(e.Caret).Owner)
		if line != nil && !e.tableHint.ok {
			e.restoreTableLine(line)
		}
	}
	c, ok := e.TextChangeSince(rev)
	if !ok || pending <= c.Start || pending != e.Caret || len(c.Before) != len(c.After) || c.ID != e.escapes.blockID {
		return
	}
	at := document.ByteOffset(c.After, pending-c.Start-1)
	if at < len(c.After) && c.Before[at] == '\\' && strings.IndexByte(liveEscapeControls, c.After[at]) >= 0 {
		e.escapes.offsets = append(e.escapes.offsets, at)
		e.escapes.pending = 0
	}
}

// TeX may not have its closing delimiter yet, especially with auto-pairing
// disabled. Keep control symbols intact until the formula is complete.
func inPendingTeX(line string) bool {
	var close string
	for i := 0; i < len(line); i++ {
		if close != "" && strings.HasPrefix(line[i:], close) {
			// A price before a formula (e.g. "$5 and $x\_1$") must
			// not consume the real opener as a closing delimiter.
			if close != "$" || canCloseInlineDollar(line, i) && !strings.HasPrefix(line[i:], "$$") {
				i += len(close) - 1
				close = ""
				continue
			}
			close = ""
		}
		switch line[i] {
		case '\\':
			i++
			if close == "" && i < len(line) {
				switch line[i] {
				case '(':
					close = `\)`
				case '[':
					close = `\]`
				}
			}
		case '$':
			next, _ := utf8.DecodeRuneInString(line[i+1:])
			if close == "" && !unicode.IsSpace(next) {
				close = "$"
				if strings.HasPrefix(line[i:], "$$") {
					close = "$$"
					i++
				}
			}
		}
	}
	return close != ""
}

func (e *Editor) startEscape(l document.Leaf) {
	if literalBlock(l.Block.Kind) || e.inInlineMathAt(e.Caret) || e.inImageDestination(e.Caret, e.Caret) ||
		inUnclosedInlineCode(l, e.Caret) || e.inOpenHTMLTag(e.Caret, l.Start) {
		return
	}
	before := e.slice(l.Start, e.Caret)
	line := before[strings.LastIndexByte(before, '\n')+1:]
	if i := strings.LastIndex(line, "\u2028"); i >= 0 {
		line = line[i+len("\u2028"):]
	}
	word := line[strings.LastIndexAny(line, " \t\"'")+1:]
	if strings.HasSuffix(line, `\\`) || strings.HasPrefix(word, `\\`) || isWindowsDrivePath(word) || inURLToken(line) {
		return
	}

	// Only the prose since the last protected run can open a formula.
	// In particular a literal dollar must not disable subsequent escapes.
	offset := 0
	for _, run := range l.Block.Runs {
		offset += len(run.Text)
		if offset >= len(before) {
			break
		}
		if runDisallowsInlineToken(run.Style) && offset > len(before)-len(line) {
			line = before[offset:]
		}
	}
	if inPendingTeX(line) {
		return
	}
	s := &e.escapes
	if s.blockID != l.Block.ID {
		*s = liveEscapes{blockID: l.Block.ID}
	}
	s.rev, s.version, s.pending = e.Revision(), e.Version(), e.Caret
}

// Consume only directly typed Markdown controls. Brackets, backticks, pipes,
// embed openers and backslash pairs have their own literal input rules.
func (e *Editor) tryEscape(l document.Leaf, target ui.TextInputRange, text string) bool {
	s := &e.escapes
	if s.blockID != l.Block.ID {
		return false
	}
	// Only a short prefix can trigger block autoformatting on space.
	if text == " " && target.Start-l.Start <= 10 && len(s.offsets) > 0 && e.mark == nil &&
		s.contains(l.Block.ID, 0, document.ByteOffset(l.Block.Text(), target.Start-l.Start)) {
		e.shiftPairs(target, 1)
		e.Engine.ReplaceLiteral(target.Start, target.End, text)
		e.sync()
		e.pairRevision = e.Revision()
		e.smartBack = smartRollback{}
		return true
	}
	if s.pending == 0 || target.Start != s.pending || s.version != e.Version() ||
		len(text) != 1 || !strings.ContainsAny(text, liveEscapeControls) ||
		e.slice(target.Start-1, target.Start) != `\` {
		return false
	}
	if e.mark != nil {
		e.shiftPairs(*e.mark, 0)
		e.cancelComposition()
		l = e.LeafAt(e.Caret)
	}
	at := e.Caret - 1
	off := at - l.Start
	pos := document.ByteOffset(l.Block.Text(), off)
	st := e.CurrentStyle()
	if text == "$" {
		// Use the same literal-dollar run as Markdown import, so a later
		// dollar cannot pair with this one during rendering or export.
		literal := st
		literal.NoMath = true
		next := append(document.SliceRuns(l.Block.Runs, 0, off), document.Run{Text: text, Style: literal})
		next = append(next, document.SliceRuns(l.Block.Runs, off+1, l.End-l.Start)...)
		e.Engine.ReplaceBlockRuns(l.Block.ID, next, at+1, at+1, st, true)
	} else {
		e.Engine.ReplaceLiteral(at, at+1, text)
	}
	e.sync()
	s.pending = 0
	s.offsets = append(s.offsets, pos)
	e.pairRevision = e.Revision()
	e.smartBack = smartRollback{rev: e.Revision(), blockID: l.Block.ID, start: at, end: at + 1,
		caret: at + 1, restoreCaret: at + 2, literal: `\` + text, literalStyle: st}
	return true
}

// Tint the pending character only in the view. No formatting or synthetic
// characters enter clipboard text, undo history, search or the saved file.
func (e *Editor) showingEscape() bool {
	return e.escapes.pending != 0 && e.escapes.version == e.Version() && e.focused && !e.printing &&
		!e.ReadOnly && !e.Composing() && e.Anchor == e.Caret && e.Caret == e.escapes.pending
}

func (e *Editor) escapeHint(b *document.Block) int {
	s := &e.escapes
	if b.ID != s.blockID || !e.showingEscape() {
		return 0
	}
	return s.pending - e.LeafAt(e.Caret).Start
}

func (e *Editor) tintEscape(spans []ui.Span, end int) []ui.Span {
	left := sliceSpans(spans, 0, end-1)
	marker := sliceSpans(spans, end-1, end)
	if len(marker) != 1 || marker[0].Text != `\` {
		return spans
	}
	marker[0].Style = style.Of(marker[0].Style, style.TextColor(e.page.Caption))
	out := append(left, marker[0])
	return append(out, sliceSpans(spans, end, e.Len())...)
}

// When revisiting the start of an escape, show its backslash above the
// punctuation without shifting the caret or adding an extra cursor stop.
func (e *Editor) paintEscapeHint(p *ui.Painter, r row, x, y float32) {
	if len(e.escapes.offsets) == 0 || e.escapes.blockID != r.leaf.Block.ID || !e.focused || e.ReadOnly || e.Composing() || e.Anchor != e.Caret || e.Caret < r.leaf.Start || e.Caret >= r.leaf.End {
		return
	}
	off := e.Caret - r.leaf.Start
	at := document.ByteOffset(r.leaf.Block.Text(), off)
	if !e.escapes.contains(r.leaf.Block.ID, at, at+1) {
		return
	}
	cr := r.layout.Caret(off)
	z := e.zoomFactor()
	p.Line(x+cr.X+2*z, y+cr.Y-2*z, x+cr.X+5*z, y+cr.Y+4*z, 1.4*z, e.page.Caption)
}
