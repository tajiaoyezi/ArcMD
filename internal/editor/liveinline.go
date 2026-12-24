package editor

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func inlineDelimiterMark(delim string) string {
	switch delim {
	case "*", "_":
		return "italic"
	case "**", "__":
		return "bold"
	case "***", "___":
		return "bold+italic"
	case "~", "~~":
		return "strike"
	case "==":
		return "highlight"
	case "`":
		return "code"
	}
	return ""
}

// Underscores within identifiers such as user_account_id stay literal.
func underscoreBoundary(before, after string) bool {
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) }
	left, _ := utf8.DecodeLastRuneInString(before)
	right, _ := utf8.DecodeRuneInString(after)
	return !word(left) && !word(right)
}

func validInlineContent(mark, text string) bool {
	if text == "" || strings.ContainsAny(text, "\r\n\u2028") {
		return false
	}
	if mark == "code" {
		return !strings.Contains(text, "`")
	}
	first, _ := utf8.DecodeRuneInString(text)
	last, _ := utf8.DecodeLastRuneInString(text)
	return !unicode.IsSpace(first) && !unicode.IsSpace(last)
}

// Offsets are local UTF-16 positions in the leaf before the edit. Filling
// an empty pair supplies new text. Completing a delimiter keeps the runs
// already between the markers, including any formatting inside the span.
type liveInlineEdit struct {
	start, innerStart, innerEnd, end int
	mark, link                       string
	fill                             string
	forward                          bool
	literal                          string
	restore                          int
}

func (e *Editor) applyLiveInline(l document.Leaf, edit liveInlineEdit) bool {
	base := e.CurrentStyle()
	next := base
	runs := l.Block.Runs
	middle := document.SliceRuns(runs, edit.innerStart, edit.innerEnd)
	if edit.fill != "" {
		middle = []document.Run{{Text: edit.fill, Style: base}}
	}
	for i := range middle {
		s := &middle[i].Style
		switch edit.mark {
		case "bold":
			s.Bold, next.Bold = true, false
		case "italic":
			s.Italic, next.Italic = true, false
		case "bold+italic":
			s.Bold, s.Italic = true, true
			next.Bold, next.Italic = false, false
		case "strike":
			s.Strike, next.Strike = true, false
		case "highlight":
			if s.Highlight == "" {
				s.Highlight = "light-yellow"
			}
			next.Highlight = ""
		case "code":
			s.Code, next.Code = true, false
		case "link":
			s.Link, next.Link = edit.link, ""
			s.Web, next.Web = document.WebLink{}, document.WebLink{}
		}
	}
	if edit.fill != "" {
		next = middle[0].Style
	}

	total := l.End - l.Start
	length := runsU16Len(middle)
	start, end := l.Start+edit.start, l.Start+edit.end
	caret := start + length
	if edit.forward {
		caret = start
	}
	e.shiftPairs(ui.TextInputRange{Start: start, End: end}, length)
	prefix := document.SliceRuns(runs, 0, edit.start)
	suffix := document.SliceRuns(runs, edit.end, total)
	nextRuns := append(append(prefix, middle...), suffix...)
	rollback := smartRollback{
		blockID: l.Block.ID, start: start, end: start + length,
		caret: caret, restoreCaret: l.Start + edit.restore,
		literal: edit.literal, clearMark: edit.mark,
	}
	if edit.fill != "" {
		rollback.literalStyle = base
	}
	if len(l.Block.Comments) > 0 {
		// Preserve comment anchors in the contents by removing the two
		// delimiters separately, from right to left.
		inserted := document.Len(edit.literal) - (edit.end - edit.start)
		at := edit.restore - inserted
		rollback.prevComments = document.ShiftComments(l.Block.Comments, at, at, inserted, total+inserted)
		var comments []document.InlineComment
		if edit.fill != "" {
			// Keep comments on the two outside edges on their original sides.
			comments = document.ShiftComments(l.Block.Comments, edit.start, edit.end, length, total-(edit.end-edit.start)+length)
		} else {
			n := total - (edit.end - edit.innerEnd)
			comments = document.ShiftComments(l.Block.Comments, edit.innerEnd, edit.end, 0, n)
			n -= edit.innerStart - edit.start
			comments = document.ShiftComments(comments, edit.start, edit.innerStart, 0, n)
		}
		e.Engine.ReplaceBlockRunsAndComments(l.Block.ID, nextRuns, comments, caret, caret, next, true)
	} else {
		e.Engine.ReplaceBlockRuns(l.Block.ID, nextRuns, caret, caret, next, true)
	}
	e.sync()
	e.pairRevision = e.Revision()
	rollback.rev = e.Revision()
	e.smartBack = rollback
	if edit.fill != "" {
		e.filledInline = &inlineFill{version: e.Version(), start: start, end: caret, base: base, style: next}
	}
	return true
}

// emptyInlinePair only examines the delimiters immediately touching the
// caret. Re-parsing the paragraph would reapply syntax the writer undid.
func emptyInlinePair(before, after string) (open, close, mark, link string) {
	if before == "" || after == "" {
		return "", "", "", ""
	}
	ch := before[len(before)-1]
	if ch == '[' && strings.HasPrefix(after, "](") {
		if end, ok := scanMarkdownLinkDest(after, 0); ok {
			close = after[:end]
			if dest := liveLinkDestination(close); dest != "" {
				return "[", close, "link", dest
			}
		}
		return "", "", "", ""
	}
	if ch != after[0] || !strings.ContainsRune("*_~=`", rune(ch)) {
		return "", "", "", ""
	}
	n := 1
	for n < len(before) && before[len(before)-n-1] == ch {
		n++
		if n > 3 {
			return "", "", "", ""
		}
	}
	delim := before[len(before)-n:]
	if !strings.HasPrefix(after, delim) || len(after) > n && after[n] == ch {
		return "", "", "", ""
	}
	if ch == '_' && !underscoreBoundary(before[:len(before)-n], after[n:]) {
		return "", "", "", ""
	}
	return delim, delim, inlineDelimiterMark(delim), ""
}

// A conversion can consume only unprotected prose in the current leaf.
func (e *Editor) canConvertInline(l document.Leaf, raw string, start, end int, link bool) bool {
	before := raw[:start]
	if strings.HasSuffix(before, "\\") || link && (strings.HasSuffix(before, "!") || strings.HasSuffix(before, "[")) {
		return false
	}
	line := before[strings.LastIndexByte(before, '\n')+1:]
	a, z := document.Len(before), document.Len(raw[:end])
	if inURLToken(line) || e.inOpenHTMLTag(l.Start+a, l.Start) || inUnclosedInlineCode(l, l.Start+a) ||
		e.inImageDestination(l.Start+a, l.Start+z) {
		return false
	}
	runs := document.SliceRuns(l.Block.Runs, a, z)
	if hasForbiddenSpan(runs) || hasInlineImageRun(runs) {
		return false
	}
	for _, tok := range inlineTokensInBlock(l.Block, raw) {
		if start < tok.end && end > tok.start {
			return false
		}
	}
	for _, c := range l.Block.Comments {
		if c.Offset > a && c.Offset < z {
			return false
		}
	}
	return true
}

func (e *Editor) tryFillInline(l document.Leaf, target ui.TextInputRange, text string) bool {
	if text == "" || target.Start <= l.Start || target.End >= l.End || e.inInlineMathAt(target.Start) {
		return false
	}
	raw := l.Block.Text()
	a := document.ByteOffset(raw, target.Start-l.Start)
	z := a
	if target.Start != target.End {
		z = document.ByteOffset(raw, target.End-l.Start)
	}
	open, close, mark, link := emptyInlinePair(raw[:a], raw[z:])
	if mark == "" || text[0] == open[0] || text[len(text)-1] == close[0] {
		return false
	}
	if e.escapes.contains(l.Block.ID, a-len(open), a) || e.escapes.contains(l.Block.ID, z, z+len(close)) {
		return false
	}
	// Inserting a space between the stars at the start of a paragraph
	// would otherwise trigger the "* " bullet prefix and eat a star.
	space := open == "*" && text == " "
	if !space && !validInlineContent(mark, text) {
		return false
	}
	if !e.canConvertInline(l, raw, a-len(open), z+len(close), mark == "link") {
		return false
	}
	// Discard only the provisional insertion. One undo must restore the
	// empty pair at its original caret, never the IME candidate.
	if e.mark != nil {
		e.shiftPairs(*e.mark, 0)
		e.cancelComposition()
		l = e.LeafAt(e.Caret)
	}
	if space {
		e.smartBack = smartRollback{}
		e.shiftPairs(e.Selection().Range, 1)
		e.Engine.ReplaceLiteral(e.Caret, e.Caret, text)
		e.sync()
		e.pairRevision = e.Revision()
		return true
	}
	at := target.Start - l.Start
	return e.applyLiveInline(l, liveInlineEdit{
		start: at - len(open), innerStart: at, innerEnd: at, end: at + document.Len(close),
		mark: mark, link: link, fill: text, literal: open + text + close, restore: at + document.Len(text),
	})
}

// Use the importer's destination parsing and scheme checks. Supplying a
// plain label keeps the user's formatted label runs out of the parser.
func liveLinkDestination(close string) string {
	if strings.ContainsAny(close, "\r\n\u2028") {
		return ""
	}
	in, _, ok := reparseBlockInlineSource("[x"+close, nil)
	if !ok || len(in) == 0 || in[0].Kind != parser.Link || in[0].Next != len(in) ||
		in[0].Pending || in[0].Title != "" || !safeLinkURL(in[0].Dest) {
		return ""
	}
	return strings.TrimSpace(in[0].Dest)
}

func (e *Editor) compileTypedLink() {
	if e.ReadOnly || e.Composing() || e.Anchor != e.Caret {
		return
	}
	l := e.LeafAt(e.Caret)
	if literalBlock(l.Block.Kind) {
		return
	}
	raw := l.Block.Text()
	end := document.ByteOffset(raw, e.Caret-l.Start)
	before := raw[:end]
	if !strings.HasSuffix(before, ")") {
		return
	}
	close := strings.LastIndex(before, "](")
	if close < 1 {
		return
	}
	start := strings.LastIndexByte(before[:close], '[')
	if start < 0 || !validInlineContent("link", before[start+1:close]) || strings.Contains(before[start+1:close], "]") ||
		!e.canConvertInline(l, raw, start, end, true) {
		return
	}
	link := liveLinkDestination(before[close:])
	if link == "" {
		return
	}
	a := document.Len(raw[:start])
	e.applyLiveInline(l, liveInlineEdit{
		start: a, innerStart: a + 1, innerEnd: document.Len(before[:close]), end: e.Caret - l.Start,
		mark: "link", link: link, literal: before[start:], restore: e.Caret - l.Start,
	})
}

// A fill leaves the caret inside the new span. Track the boundary while
// the writer types or corrects the text there. Moving away ends the session.
type inlineFill struct {
	version     uint64
	start, end  int
	base, style document.Style
}

func (e *Editor) inFilledInline() bool {
	f := e.filledInline
	return f != nil && f.version == e.Version() && e.mark == nil && e.Anchor == e.Caret &&
		e.Caret == f.end && e.Explicit && e.Typing == f.style
}

func (e *Editor) exitFilledInline() bool {
	if e.ReadOnly || !e.inFilledInline() {
		return false
	}
	e.Typing, e.Explicit = e.filledInline.base, true
	e.filledInline = nil
	e.smartBack = smartRollback{}
	e.reveal = true
	return true
}

// Only a direct insertion or the commit of its own IME preview may
// replace delimiters. Reconversions and arbitrary replacements stay literal.
func (e *Editor) caretCommit(r *ui.TextInputRange) bool {
	if e.mark != nil {
		return e.markAtCaret && (r == nil || *r == *e.mark)
	}
	return e.Anchor == e.Caret && (r == nil || *r == e.Selection().Range)
}

func (e *Editor) continueInlineFill(r *ui.TextInputRange, deleting bool) {
	f := e.filledInline
	if f == nil {
		return
	}
	if deleting && r != nil && r.Start > f.start && r.End == f.end && e.inFilledInline() {
		return
	}
	composing := e.mark != nil && f.version == e.Version() && e.mark.Start == f.end
	if !e.caretCommit(r) || !composing && !e.inFilledInline() {
		e.filledInline = nil
	}
}

func (e *Editor) advanceInlineFill() {
	if f := e.filledInline; f != nil {
		// Deletion clears explicit typing in the engine. Inside a fill the
		// next keystroke should still belong to the same span, even for links.
		if e.Caret < f.end && e.Caret > f.start && !e.Explicit {
			e.Typing, e.Explicit = f.style, true
		}
		if e.Explicit && e.Typing == f.style && e.Caret > f.start {
			f.version, f.end = e.Version(), e.Caret
		} else {
			e.filledInline = nil
		}
	}
}
