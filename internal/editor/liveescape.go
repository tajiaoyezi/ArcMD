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

// Only consume controls with a literal editing path. In particular, TeX
// delimiters, link brackets and image openers have their own input rules.
const liveEscapeControls = "*_~=#-+.>$\\`|^"

// Completed escapes move with their punctuation. Only the in-progress
// keystroke and the caret's side of a revealed slash belong to the view.
type liveEscapes struct {
	blockID string
	rev     uint64
	inner   int // One-based caret position immediately after a revealed slash.
	retry   int
	pending int
	version uint64
}

func (e *Editor) trackLiveEscapes() {
	s := &e.escapes
	s.inner = 0
	s.retry = 0
	if s.version != e.Version() {
		s.pending = 0
	}
	s.rev = e.Revision()
}

func hasEscape(b *document.Block, a, z int) bool {
	i, _ := slices.BinarySearch(b.MarkdownEscapes, a)
	return i < len(b.MarkdownEscapes) && b.MarkdownEscapes[i] < z
}

func addEscape(b *document.Block, at int) {
	if i, ok := slices.BinarySearch(b.MarkdownEscapes, at); !ok {
		b.MarkdownEscapes = slices.Insert(b.MarkdownEscapes, i, at)
	}
}

func removeEscape(b *document.Block, at int) {
	if i, ok := slices.BinarySearch(b.MarkdownEscapes, at); ok {
		b.MarkdownEscapes = slices.Delete(b.MarkdownEscapes, i, i+1)
	}
}

// A live escape replaces the pending backslash with one ASCII control at
// the same caret. Restore that pending state only when undoing a tracked
// escape, never for pasted text or an arbitrary selection replacement.
func (e *Editor) Undo() {
	if e.Composing() {
		e.cancelPreedit()
		return
	}
	rev := e.Revision()
	old := e.LeafAt(e.Caret)
	offsets := old.Block.MarkdownEscapes
	line := e.Engine.HistoryTableLine(false)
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
	if !ok || c.ID != old.Block.ID || len(c.Before) != len(c.After) || e.Caret <= c.Start {
		return
	}
	at := document.ByteOffset(c.After, e.Caret-c.Start-1)
	if at < len(c.After) && c.After[at] == '\\' && slices.Contains(offsets, at) {
		e.startEscape(e.LeafAt(e.Caret))
	}
}

func (e *Editor) Redo() {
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
	if e.justEscapedBackslash(e.Caret) {
		return
	}
	if literalBlock(l.Block.Kind) || e.inInlineMathAt(e.Caret) || e.inImageDestination(e.Caret, e.Caret) ||
		e.inUnclosedInlineCode(l, e.Caret) || e.inOpenHTMLTag(e.Caret, l.Start) {
		return
	}
	before := e.slice(l.Start, e.Caret)
	line := before[strings.LastIndexByte(before, '\n')+1:]
	if i := strings.LastIndex(line, "\u2028"); i >= 0 {
		line = line[i+len("\u2028"):]
	}
	word := line[strings.LastIndexAny(line, " \t\"'")+1:]
	// A preceding literal slash must not suppress the next escape.
	afterLiteral := hasEscape(l.Block, len(before)-2, len(before)-1)
	unc := !afterLiteral && (strings.HasSuffix(line, `\\`) || strings.HasPrefix(word, `\\`))
	if isWindowsDrivePath(word) || inURLToken(line) || unc {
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

func (e *Editor) justEscapedBackslash(at int) bool {
	sb := &e.smartBack
	return sb.escape && sb.literal == `\\` && sb.rev == e.Revision() && sb.caret == at
}

// A doubled slash at the start of a word can also introduce a UNC path.
// Restore its second slash when a server name or device prefix follows.
func (e *Editor) continueUNC(l document.Leaf, target ui.TextInputRange, text string) bool {
	if !e.justEscapedBackslash(target.Start) || e.mark != nil || target.Start <= l.Start {
		return false
	}
	first, _ := utf8.DecodeRuneInString(text)
	if !unicode.IsLetter(first) && !unicode.IsDigit(first) && first != '?' && first != '.' {
		return false
	}
	prefix := e.slice(l.Start, target.Start-1)
	prev, _ := utf8.DecodeLastRuneInString(prefix)
	if prefix != "" && !unicode.IsSpace(prev) && prev != '"' && prev != '\'' {
		return false
	}
	e.smartBack = smartRollback{}
	e.shiftPairs(target, 1+document.Len(text))
	e.Buffer.ReplaceText(nil, `\`+text)
	removeEscape(l.Block, len(prefix))
	e.pairRevision = e.Revision()
	return true
}

// Consume only directly typed Markdown controls.
func (e *Editor) tryEscape(l document.Leaf, target ui.TextInputRange, text string) bool {
	s := &e.escapes

	if text == " " && e.canRetryEscape() {
		e.retryEscape(l, false)
		return true
	}
	if e.continueUNC(l, target, text) {
		return true
	}
	// Only a short prefix can trigger block autoformatting on space.
	if text == " " && target.Start-l.Start <= 10 && len(l.Block.MarkdownEscapes) > 0 && e.mark == nil &&
		hasEscape(l.Block, 0, document.ByteOffset(l.Block.Text(), target.Start-l.Start)) {
		e.shiftPairs(target, 1)
		e.Engine.ReplaceLiteral(target.Start, target.End, text)
		e.sync()
		e.pairRevision = e.Revision()
		e.smartBack = smartRollback{}
		return true
	}
	if s.blockID != l.Block.ID || s.pending == 0 || target.Start != s.pending || s.version != e.Version() ||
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
	addEscape(l.Block, pos)
	e.pairRevision = e.Revision()
	e.smartBack = smartRollback{rev: e.Revision(), blockID: l.Block.ID, start: at, end: at + 1,
		escape: true, caret: at + 1, restoreCaret: at + 2, literal: `\` + text, literalStyle: st}
	return true
}

// Backspace inserts the original slash before the punctuation, retaining
// its style (including NoMath). Only this exact edit can be retried.
func (e *Editor) restoreEscape(at int) {
	e.Engine.ReplaceLiteral(at, at, `\`)
	l := e.LeafAt(at)
	removeEscape(l.Block, document.ByteOffset(l.Block.Text(), at-l.Start)+1)
	e.SetSelection(at+2, at+2)
	e.sync()
	e.escapes.retry = e.Caret
}

func (e *Editor) canRetryEscape() bool {
	s := &e.escapes
	return s.retry != 0 && s.retry == e.Caret && e.Anchor == e.Caret && e.mark == nil && s.rev == e.Revision()
}

// Commit the punctuation and the user's separator in one undo step.
func (e *Editor) retryEscape(l document.Leaf, enter bool) {
	at := e.Caret - 2
	off := at - l.Start
	pos := document.ByteOffset(l.Block.Text(), off)
	s := &e.escapes
	s.retry = 0
	if enter && l.Block.Kind != "cell" {
		e.Engine.Edit(func() {
			e.Engine.ReplaceLiteral(at, at+1, "")
			e.SetSelection(at+1, at+1)
			addEscape(l.Block, pos)
			e.Engine.Enter(false)
		})
	} else {
		next := document.SliceRuns(l.Block.Runs, 0, off)
		next = append(next, document.SliceRuns(l.Block.Runs, off+1, off+2)...)
		st := e.CurrentStyle()
		st.NoMath = false
		end := at + 1
		if !enter {
			next = append(next, document.Run{Text: " ", Style: st})
			end++
		}
		next = append(next, document.SliceRuns(l.Block.Runs, off+2, l.End-l.Start)...)
		e.Engine.ReplaceBlockRuns(l.Block.ID, next, end, end, st, true)
		addEscape(l.Block, pos)
	}
	e.sync()
	e.smartBack = smartRollback{}
	e.pairRevision = e.Revision()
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
	marker[0].Style = style.Of(marker[0].Style, style.TextColor(e.page.Placeholder))
	out := append(left, marker[0])
	return append(out, sliceSpans(spans, end, e.Len())...)
}

// A soft wrap is still the same Markdown line. Explicit hard breaks and
// paragraph boundaries switch the visible source markers.
type escapeLine struct {
	id          string
	first, last int // Half-open range in the sorted block offsets.
}

func (e *Editor) activeEscapeLine() escapeLine {
	if !e.focused || e.ReadOnly || e.printing || e.Anchor != e.Caret {
		return escapeLine{}
	}
	l := e.LeafAt(e.Caret)
	b := l.Block
	if len(b.MarkdownEscapes) == 0 || literalBlock(b.Kind) {
		return escapeLine{}
	}
	text := b.Text()
	caret := document.ByteOffset(text, e.Caret-l.Start)
	start := 0
	if sep := strings.LastIndexAny(text[:caret], "\n\u2028"); sep >= 0 {
		_, size := utf8.DecodeRuneInString(text[sep:])
		start = sep + size
	}
	end := len(text)
	if n := strings.IndexAny(text[caret:], "\n\u2028"); n >= 0 {
		end = caret + n
	}
	first, _ := slices.BinarySearch(b.MarkdownEscapes, start)
	last, _ := slices.BinarySearch(b.MarkdownEscapes, end)
	if first == last {
		return escapeLine{}
	}
	return escapeLine{b.ID, first, last}
}

func (e *Editor) blockEscapeLine(b *document.Block) escapeLine {
	if !e.printing && b.ID == e.laidEscapeLine.id {
		return e.laidEscapeLine
	}
	return escapeLine{}
}

// Zero-length model ranges give the slash real width in the shaped line,
// without adding it to text input ranges, search results or the clipboard.
type escapeStop struct{ offset, index int }

func (e *Editor) escapeMarkers(b *document.Block, text string) []int {
	line := e.blockEscapeLine(b)
	if line.first == line.last || line.last > len(b.MarkdownEscapes) {
		return nil
	}
	markers := make([]int, 0, line.last-line.first)
	prev, off := 0, 0
	for _, at := range b.MarkdownEscapes[line.first:line.last] {
		if at >= len(text) || strings.IndexByte(liveEscapeControls, text[at]) < 0 {
			continue
		}
		off += document.Len(text[prev:at])
		prev = at
		markers = append(markers, off)
	}
	return markers
}

// The two visual stops around a slash share one document position.
func (e *Editor) escapeAt(at int) bool {
	if !e.focused || e.ReadOnly || e.Composing() || e.Anchor != e.Caret {
		return false
	}
	l := e.LeafAt(at)
	if at >= l.End || len(l.Block.MarkdownEscapes) == 0 || literalBlock(l.Block.Kind) {
		return false
	}
	text := l.Block.Text()
	pos := document.ByteOffset(text, at-l.Start)
	return pos < len(text) && strings.IndexByte(liveEscapeControls, text[pos]) >= 0 && hasEscape(l.Block, pos, pos+1)
}

func (e *Editor) insideEscape() bool {
	return e.escapes.inner == e.Caret+1 && e.escapeAt(e.Caret)
}

func (e *Editor) stepEscape(direction int) bool {
	at := e.Caret
	if e.insideEscape() {
		e.escapes.inner = 0
		if direction > 0 {
			return false
		}
	} else {
		if direction < 0 {
			at--
		}
		if at < 0 || !e.escapeAt(at) {
			return false
		}
		e.SetSelection(at, at)
		e.escapes.inner = at + 1
	}
	e.smartBack = smartRollback{}
	e.reveal, e.vertical = true, false
	return true
}

func (e *Editor) clickEscape(at int, x, y float32) {
	e.escapes.inner = 0
	if !e.escapeAt(at) {
		return
	}
	r := e.rowAt(at)
	if r == nil || r.layout == nil {
		return
	}
	local := at - r.leaf.Start
	p := ui.Point{X: x - r.x, Y: e.headerPoint(x, y) - r.y}
	if r.layout.TextLayout.IndexAt(p) == r.layout.visual(local, false)+1 {
		e.escapes.inner = at + 1
	}
}

// Replacing the slash independently releases the following punctuation.
// Typing another delimiter inside the pair transfers the escape to it.
func (e *Editor) editEscape(text string, keepSlash bool) {
	l := e.LeafAt(e.Caret)
	off := e.Caret - l.Start
	pos := document.ByteOffset(l.Block.Text(), off)
	deleteControl := keepSlash && text == ""
	escaped := keepSlash && len(text) > 0 && strings.IndexByte(liveEscapeControls, text[0]) >= 0
	if keepSlash && !escaped {
		text = `\` + text
	}
	st := e.CurrentStyle()
	st.NoMath = false
	runs := document.SliceRuns(l.Block.Runs, 0, off)
	if text != "" {
		insert := document.Run{Text: text, Style: st}
		insert.Style.NoMath = escaped && text == "$"
		runs = append(runs, insert)
	}
	tailStart := off
	if deleteControl {
		tailStart++
	}
	tail := document.SliceRuns(l.Block.Runs, tailStart, l.End-l.Start)
	if !deleteControl && len(tail) > 0 && tail[0].Style.NoMath && strings.HasPrefix(tail[0].Text, "$") {
		first := tail[0]
		first.Text = "$"
		first.Style.NoMath = false
		runs = append(runs, first)
		tail = document.SliceRuns(l.Block.Runs, off+1, l.End-l.Start)
	}
	runs = append(runs, tail...)
	var offsets []int
	for _, p := range l.Block.MarkdownEscapes {
		if p == pos && !escaped {
			continue
		}
		if p > pos && !deleteControl {
			p += len(text)
		}
		offsets = append(offsets, p)
	}
	end := e.Caret + document.Len(text)
	e.shiftPairs(ui.TextInputRange{Start: e.Caret, End: e.Caret + tailStart - off}, document.Len(text))
	e.Engine.ReplaceEscapedRuns(l.Block.ID, runs, offsets, end, st)
	e.pairRevision = e.Revision()
	e.sync()
	e.smartBack = smartRollback{}
}

// Recover only escapes whose source and parsed literal text agree. In
// particular, a slash retained by the parser is never a second marker.
func importEscapeOffsets(raw, text string) []int {
	if raw == text {
		return nil
	}
	if strings.Contains(raw, "\n") {
		raw = strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\n", "\u2028")
	}
	var out []int
	i := 0
	for j := 0; j < len(text); j++ {
		if i+1 < len(raw) && raw[i] == '\\' && raw[i+1] == text[j] && strings.IndexByte(liveEscapeControls, text[j]) >= 0 {
			out = append(out, j)
			i++
		}
		if i == len(raw) || raw[i] != text[j] {
			return nil
		}
		i++
	}
	if i != len(raw) {
		return nil
	}
	return out
}
