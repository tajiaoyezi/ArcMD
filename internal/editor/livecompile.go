package editor

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// smartRollback remembers the most recent automatic typography or inline
// Markdown compilation so an immediate Backspace restores the literal text.
type smartRollback struct {
	escape       bool
	rev          uint64
	blockID      string
	start        int
	end          int
	caret        int
	restoreCaret int
	literal      string
	clearMark    string
	prevComments []document.InlineComment
	literalStyle document.Style
}

// mathFenceRollback remembers an automatic promotion from a paragraph to a
// display math block so an immediate Backspace or Escape restores the literal
// "$$" or "$$ ... $$" source.
type mathFenceRollback struct {
	rev       uint64
	blockID   string
	literal   string
	dismissed bool
}

// trySmartInput applies smart typography (-- → —, --- → divider, ... → …) and
// live inline Markdown/HTML compilation when typing closing characters in
// prose, independently of bracket and quote auto-pairing.
func (e *Editor) trySmartInput(r *ui.TextInputRange, text string) bool {
	if e.mark != nil || e.ReadOnly {
		return false
	}
	if e.Anchor != e.Caret || (r != nil && *r != e.Selection().Range) || len(text) != 1 || !strings.ContainsAny(text, "-.*_~=>") {
		return false
	}
	l := e.LeafAt(e.Caret)
	if literalBlock(l.Block.Kind) || e.CurrentStyle().Code || e.CurrentStyle().Kbd || e.inlineMath.blockID != "" {
		return false
	}
	raw := l.Block.Text()
	local := e.Caret - l.Start
	bytePos := document.ByteOffset(raw, local)
	lineStartByte := strings.LastIndexByte(raw[:bytePos], '\n') + 1
	lineBefore := raw[lineStartByte:bytePos]

	// Skip em-dash conversion inside pipe-table separator lines, and skip all
	// smart conversions inside URLs.
	trimmedLine := strings.TrimLeft(lineBefore, " \t")
	if text == "-" && strings.HasPrefix(trimmedLine, "|") {
		return false
	}
	if inURLToken(lineBefore) {
		return false
	}

	if inOpenHTMLComment(raw[:bytePos]) {
		if text == ">" {
			return e.tryLiveHTMLCommentClose(l, raw, lineStartByte, bytePos)
		}
		return false
	}

	switch text {
	case "-":
		if hasEscape(l.Block, bytePos-1, bytePos) {
			return false
		}
		return e.trySmartDash(l, lineBefore)
	case ".":
		if hasEscape(l.Block, bytePos-2, bytePos) {
			return false
		}
		return e.trySmartEllipsis(l, lineBefore)
	case "*", "_", "~", "=":
		return e.tryLiveInlineMarkdown(l, raw, lineStartByte, bytePos, text)
	case ">":
		return e.tryLiveHTMLTag(l, raw, lineStartByte, bytePos)
	}
	return false
}

func inURLToken(before string) bool {
	start := strings.LastIndexAny(before, " \t([“‘\"'") + 1
	return strings.Contains(before[start:], "://")
}

func inOpenHTMLComment(s string) bool {
	idx := strings.LastIndex(s, "<!--")
	return idx >= 0 && !strings.Contains(s[idx+4:], "-->")
}

func (e *Editor) tryLiveHTMLCommentClose(l document.Leaf, raw string, lineStartByte, caretByte int) bool {
	if idx := strings.LastIndex(raw[:caretByte], "\u2028"); idx >= 0 && idx+len("\u2028") > lineStartByte {
		lineStartByte = idx + len("\u2028")
	}
	line := raw[lineStartByte:caretByte]
	if strings.HasSuffix(line, `\`) || !strings.HasSuffix(line, "--") {
		return false
	}
	openIdx := strings.LastIndex(raw[:caretByte], "<!--")
	if openIdx < 0 || caretByte-openIdx < 6 || strings.Contains(raw[openIdx+4:caretByte], "-->") {
		return false
	}
	if openIdx > 0 && raw[openIdx-1] == '\\' {
		return false
	}
	if l.Block.Kind == "paragraph" && l.Block.ID == l.Owner && e.Caret == l.End && strings.TrimSpace(raw[:openIdx]) == "" && len(l.Block.Comments) == 0 {
		return e.promoteParagraphBlock(l, document.NewBlock("raw", strings.TrimLeft(raw, " \t")+">"))
	}
	if !document.AllowsInlineComments(l.Block.Kind) {
		return false
	}
	commentText := raw[openIdx:caretByte] + ">"
	if !document.ValidInlineComment(commentText) {
		return false
	}
	blockOpenU16 := document.Len(raw[:openIdx])
	blockCaretU16 := document.Len(raw[:caretByte])
	if hasForbiddenSpan(document.SliceRuns(l.Block.Runs, blockOpenU16, blockCaretU16)) {
		return false
	}
	for _, itok := range inlineTokensInBlock(l.Block, raw) {
		ta, tz := document.Len(raw[:itok.start]), document.Len(raw[:itok.end])
		if blockOpenU16 < tz && blockCaretU16 > ta {
			return false
		}
	}
	prevComments := append([]document.InlineComment(nil), l.Block.Comments...)
	docOpen := l.Start + blockOpenU16
	docCaret := l.Start + blockCaretU16
	baseTyping := e.CurrentStyle()
	e.shiftPairs(ui.TextInputRange{Start: docOpen, End: docCaret}, 0)
	totalU16 := l.End - l.Start
	runs := l.Block.Runs
	nextRuns := append(document.SliceRuns(runs, 0, blockOpenU16), document.SliceRuns(runs, blockCaretU16, totalU16)...)
	shifted := document.ShiftComments(prevComments, blockOpenU16, blockCaretU16, 0, runsU16Len(nextRuns))
	nextComments := insertLiveInlineComment(shifted, blockOpenU16, commentText)
	e.Engine.ReplaceBlockRunsAndComments(l.Block.ID, nextRuns, nextComments, docOpen, docOpen, baseTyping, true)
	e.sync()
	e.pairRevision = e.Revision()
	e.smartBack = smartRollback{
		rev:          e.Revision(),
		blockID:      l.Block.ID,
		start:        docOpen,
		end:          docOpen,
		caret:        docOpen,
		restoreCaret: docOpen + document.Len(commentText),
		literal:      commentText,
		clearMark:    "comment",
		prevComments: prevComments,
	}
	return true
}

func insertLiveInlineComment(comments []document.InlineComment, offset int, text string) []document.InlineComment {
	out := make([]document.InlineComment, 0, len(comments)+1)
	inserted := false
	for _, c := range comments {
		if !inserted && c.Offset > offset {
			out = append(out, document.InlineComment{Offset: offset, Text: text})
			inserted = true
		}
		out = append(out, c)
	}
	if !inserted {
		out = append(out, document.InlineComment{Offset: offset, Text: text})
	}
	return out
}

func (e *Editor) promoteParagraphBlock(l document.Leaf, first *document.Block) bool {
	e.smartBack = smartRollback{}
	e.Engine.Edit(func() {
		parent, index := l.Parent, l.Index
		if parent == nil {
			return
		}
		next := document.NewBlock("paragraph", "")
		*parent = append(append(append([]*document.Block(nil), (*parent)[:index]...), first, next), (*parent)[index+1:]...)
		e.Engine.FocusBlock(next.ID)
	})
	e.sync()
	e.pairs = nil
	return true
}

func (e *Editor) trySmartDash(l document.Leaf, lineBefore string) bool {
	// Third hyphen right after an em-dash on an otherwise empty paragraph
	// compiles "---" into a horizontal divider rule.
	if l.Block.Kind == "paragraph" && l.Block.ID == l.Owner && l.Block.Text() == "—" && e.Caret == l.End {
		return e.promoteParagraphBlock(l, document.NewBlock("rule", ""))
	}
	// "--" → "—" when preceded by a single hyphen (not "---" or "<!-").
	if !strings.HasSuffix(lineBefore, "-") || strings.HasSuffix(lineBefore, "--") || strings.HasSuffix(lineBefore, "<!-") {
		return false
	}
	if len(lineBefore) >= 2 && lineBefore[len(lineBefore)-2] == '\\' {
		return false
	}
	rep := ui.TextInputRange{Start: e.Caret - 1, End: e.Caret}
	e.shiftPairs(rep, document.Len("—"))
	e.Buffer.ReplaceText(&rep, "—")
	e.pairRevision = e.Revision()
	e.smartBack = smartRollback{
		rev:          e.Revision(),
		blockID:      l.Block.ID,
		start:        rep.Start,
		end:          rep.Start + document.Len("—"),
		caret:        rep.Start + document.Len("—"),
		restoreCaret: rep.Start + document.Len("--"),
		literal:      "--",
	}
	return true
}

func (e *Editor) trySmartEllipsis(l document.Leaf, lineBefore string) bool {
	if !strings.HasSuffix(lineBefore, "..") || strings.HasSuffix(lineBefore, "...") {
		return false
	}
	if len(lineBefore) >= 3 && lineBefore[len(lineBefore)-3] == '\\' {
		return false
	}
	rep := ui.TextInputRange{Start: e.Caret - 2, End: e.Caret}
	e.shiftPairs(rep, document.Len("…"))
	e.Buffer.ReplaceText(&rep, "…")
	e.pairRevision = e.Revision()
	e.smartBack = smartRollback{
		rev:          e.Revision(),
		blockID:      l.Block.ID,
		start:        rep.Start,
		end:          rep.Start + document.Len("…"),
		caret:        rep.Start + document.Len("…"),
		restoreCaret: rep.Start + document.Len("..."),
		literal:      "...",
	}
	return true
}

// typed ends in the ASCII delimiter. An IME can commit the final word and
// backtick together. Match against those runs before publishing a single edit.
func (e *Editor) tryLiveInlineMarkdown(l document.Leaf, raw string, lineStartByte, caretByte int, typed string) bool {
	ch := typed[len(typed)-1:]
	committed := typed[:len(typed)-1]
	if committed != "" {
		b := *l.Block
		at := e.Caret - l.Start
		b.Runs = append(document.SliceRuns(b.Runs, 0, at), document.Run{Text: committed, Style: e.CurrentStyle()})
		b.Runs = append(b.Runs, document.SliceRuns(l.Block.Runs, at, l.End-l.Start)...)
		l.Block, l.End = &b, l.End+document.Len(committed)
		b.Comments = document.ShiftComments(b.Comments, at, at, document.Len(committed), l.End-l.Start)
		raw = raw[:caretByte] + committed + raw[caretByte:]
		caretByte += len(committed)
	}
	if idx := strings.LastIndex(raw[:caretByte], "\u2028"); idx >= 0 && idx+len("\u2028") > lineStartByte {
		lineStartByte = idx + len("\u2028")
	}
	lineEndByte := len(raw)
	if idx := strings.IndexByte(raw[caretByte:], '\n'); idx >= 0 {
		lineEndByte = caretByte + idx
	}
	if idx := strings.Index(raw[caretByte:lineEndByte], "\u2028"); idx >= 0 {
		lineEndByte = caretByte + idx
	}
	line := raw[lineStartByte:caretByte]
	if strings.HasSuffix(line, `\`) {
		return false
	}
	// The character being typed completes either delimiter. An exact run
	// prevents a single star from consuming one half of a pair of stars.
	n := 1
	for n <= len(line) && line[len(line)-n] == ch[0] {
		n++
		if n > 3 {
			return false
		}
	}
	delim := strings.Repeat(ch, n)
	mark := inlineDelimiterMark(delim)
	if mark == "" {
		return false
	}
	prefix := line[:len(line)-n+1]
	// Skip escaped candidates while scanning, so *a\*b* still finds the
	// outer pair. The just-typed delimiter may itself extend an escape.
	if hasEscape(l.Block, caretByte-n+1, caretByte) {
		return false
	}
	openIdx := findInlineOpener(prefix, delim, func(i, end int) bool {
		return hasEscape(l.Block, lineStartByte+i, lineStartByte+end)
	})
	forward := openIdx < 0
	var openStartByte, innerStartByte, innerEndByte, closeEndByte int
	if !forward {
		openStartByte = lineStartByte + openIdx
		innerStartByte = openStartByte + n
		innerEndByte = caretByte - n + 1
		closeEndByte = caretByte
	} else {
		after := raw[caretByte:lineEndByte]
		if strings.HasSuffix(prefix, "\\") || strings.HasPrefix(after, ch) {
			return false
		}
		closeOff := findInlineCloser(after, delim, func(i int) bool {
			at := caretByte - len(committed) + i
			return hasEscape(l.Block, at, at+n)
		})
		if closeOff <= 0 {
			return false
		}
		openStartByte = caretByte - n + 1
		innerStartByte = caretByte
		innerEndByte = caretByte + closeOff
		closeEndByte = innerEndByte + n
	}

	if innerEndByte <= innerStartByte {
		return false
	}
	if ch == "_" && !underscoreBoundary(raw[:openStartByte], raw[closeEndByte:]) {
		return false
	}
	if inOpenHTMLComment(raw[:openStartByte]) || inURLToken(raw[lineStartByte:openStartByte]) {
		return false
	}
	inner := raw[innerStartByte:innerEndByte]
	if !validInlineContent(mark, inner) {
		return false
	}

	blockOpenU16 := document.Len(raw[:openStartByte])
	blockInnerStartU16 := document.Len(raw[:innerStartByte])
	blockInnerEndU16 := document.Len(raw[:innerEndByte])
	blockCloseEndU16 := document.Len(raw[:closeEndByte])

	// Ensure no part of the delimiter or content sits inside an existing code, kbd, or link span.
	for _, run := range document.SliceRuns(l.Block.Runs, blockOpenU16, blockCloseEndU16) {
		if run.Style.Code || run.Style.Kbd || run.Style.Link != "" {
			return false
		}
	}
	for _, tok := range inlineTokensInBlock(l.Block, raw) {
		ta, tz := document.Len(raw[:tok.start]), document.Len(raw[:tok.end])
		if mark == "code" && blockInnerStartU16 <= ta && tz <= blockInnerEndU16 {
			continue // Math and footnote syntax inside backticks is literal.
		}
		if blockOpenU16 < tz && blockCloseEndU16 > ta {
			return false
		}
	}

	literal := delim + inner + delim
	restore := blockOpenU16 + document.Len(literal)
	if forward {
		restore = blockOpenU16 + len(delim)
	}
	if committed != "" {
		e.shiftPairs(e.Selection().Range, document.Len(committed))
	}
	return e.applyLiveInline(l, liveInlineEdit{
		start: blockOpenU16, end: blockCloseEndU16,
		innerStart: blockInnerStartU16, innerEnd: blockInnerEndU16,
		mark: mark, forward: forward, literal: literal, restore: restore,
	})
}

// findInlineCloser locates the leftmost exact delimiter run of delim in s
// that is neither escaped nor part of a longer run of the same character.
func findInlineCloser(s, delim string, escaped func(int) bool) int {
	ch := delim[0]
	n := len(delim)
	for i := 1; i+n <= len(s); i++ {
		if s[i:i+n] != delim {
			continue
		}
		if s[i-1] == ch || s[i-1] == '\\' || escaped(i) {
			continue
		}
		if i+n < len(s) && s[i+n] == ch {
			continue
		}
		if ch != '`' {
			prev, _ := utf8.DecodeLastRuneInString(s[:i])
			if unicode.IsSpace(prev) {
				continue
			}
		}
		return i
	}
	return -1
}

// findInlineOpener locates the rightmost exact delimiter run of delim in s
// that is neither escaped nor part of a longer run of the same character.
func findInlineOpener(s, delim string, escaped func(int, int) bool) int {
	ch := delim[0]
	n := len(delim)
	for i := len(s) - n; i >= 0; i-- {
		if s[i:i+n] != delim {
			continue
		}
		// A literal star can sit directly beside a bold opener (\***x**).
		// Do not reinterpret half of a suppressed pair as single emphasis.
		if i > 0 && s[i-1] == ch && (n == 1 || !escaped(i-1, i)) {
			continue
		}
		if i+n < len(s) && s[i+n] == ch {
			continue
		}
		if i > 0 && s[i-1] == '\\' || escaped(i, i+n) {
			continue
		}
		if ch != '`' && i+n < len(s) {
			next, _ := utf8.DecodeRuneInString(s[i+n:])
			if unicode.IsSpace(next) {
				continue
			}
		}
		return i
	}
	return -1
}

func (e *Editor) promoteParagraphToMath(l document.Leaf, formula, literal string) {
	e.pairs = nil
	e.smartBack = smartRollback{}
	e.Engine.Edit(func() {
		l.Block.Kind = "math"
		l.Block.Comments = nil
		if formula == "" {
			l.Block.Runs = nil
		} else {
			l.Block.Runs = []document.Run{{Text: formula}}
		}
		caret := l.Start + document.Len(formula)
		e.Engine.Anchor, e.Engine.Caret = caret, caret
		e.Engine.Typing, e.Engine.Explicit = document.Style{}, false
	})
	e.sync()
	e.pairRevision = e.Revision()
	e.mathFence = mathFenceRollback{
		rev:     e.Revision(),
		blockID: l.Block.ID,
		literal: literal,
	}
}

func (e *Editor) tryCompileDisplayMathParagraph() bool {
	if e.Anchor != e.Caret {
		return false
	}
	l := e.LeafAt(e.Caret)
	if l.Block.Kind != "paragraph" || l.Parent == nil || e.Caret != l.End {
		return false
	}
	raw := l.Block.Text()
	if !strings.HasSuffix(raw, "$$") {
		return false
	}
	formula, ok := document.SingleLineDisplayMath(l.Block)
	if !ok {
		return false
	}
	e.promoteParagraphToMath(l, formula, raw)
	return true
}

func (e *Editor) rollbackMathFence() bool {
	mf := e.mathFence
	if mf.dismissed || mf.rev == 0 || mf.rev != e.Revision() || e.Anchor != e.Caret {
		e.mathFence = mathFenceRollback{}
		return false
	}
	l := e.LeafAt(e.Caret)
	if l.Block.ID != mf.blockID || l.Block.Kind != "math" || e.Caret != l.End {
		e.mathFence = mathFenceRollback{}
		return false
	}
	e.mathFence = mathFenceRollback{}
	e.pairs = nil
	e.Engine.Edit(func() {
		l.Block.Kind = "paragraph"
		l.Block.Runs = []document.Run{{Text: mf.literal}}
		pos := l.Start + document.Len(mf.literal)
		e.Engine.Anchor, e.Engine.Caret = pos, pos
		e.Engine.Typing, e.Engine.Explicit = document.Style{}, true
	})
	e.sync()
	e.pairRevision = e.Revision()
	e.mathFence = mathFenceRollback{
		rev:       e.Revision(),
		blockID:   l.Block.ID,
		dismissed: true,
	}
	return true
}

func (e *Editor) consumeMathFenceEnter() bool {
	mf := e.mathFence
	e.mathFence = mathFenceRollback{}
	if mf.dismissed || mf.rev == 0 || mf.rev != e.Revision() || e.Anchor != e.Caret {
		return false
	}
	l := e.LeafAt(e.Caret)
	if l.Block.ID != mf.blockID || l.Block.Kind != "math" {
		return false
	}
	if l.Block.Text() == "" && e.Caret == l.Start {
		return true
	}
	if l.Block.Text() != "" && e.Caret == l.End {
		return e.exitDisplayMath()
	}
	return false
}

func (e *Editor) rollbackSmartInput() bool {
	if e.rollbackMathFence() {
		return true
	}
	sb := e.smartBack
	if sb.rev == 0 || sb.rev != e.Revision() || e.Anchor != e.Caret || e.Caret != sb.caret {
		e.smartBack = smartRollback{}
		return false
	}
	l := e.LeafAt(e.Caret)
	if l.Block.ID != sb.blockID || sb.start < l.Start || sb.end > l.End {
		e.smartBack = smartRollback{}
		return false
	}
	e.smartBack = smartRollback{}
	rep := ui.TextInputRange{Start: sb.start, End: sb.end}
	e.shiftPairs(rep, document.Len(sb.literal))
	if sb.escape {
		e.restoreEscape(sb.start)
	} else if sb.clearMark != "" {
		runs := l.Block.Runs
		a, z := sb.start-l.Start, sb.end-l.Start
		total := l.End - l.Start
		plain := document.Run{Text: sb.literal, Style: sb.literalStyle}
		nextRuns := append(append(document.SliceRuns(runs, 0, a), plain), document.SliceRuns(runs, z, total)...)
		pos := sb.restoreCaret
		if sb.clearMark == "comment" || sb.prevComments != nil {
			e.Engine.ReplaceBlockRunsAndComments(l.Block.ID, nextRuns, sb.prevComments, pos, pos, sb.literalStyle, true)
		} else {
			e.Engine.ReplaceBlockRuns(l.Block.ID, nextRuns, pos, pos, sb.literalStyle, true)
		}
		e.sync()
	} else {
		e.Buffer.ReplaceText(&rep, sb.literal)
		e.SetSelection(sb.restoreCaret, sb.restoreCaret)
	}
	e.pairRevision = e.Revision()
	return true
}

// paintTabOutBadge draws a compact "⇥" hint badge anchored to the top-right
// corner of an active pair capsule or inline math frame.
func (e *Editor) paintTabOutBadge(p *ui.Painter, frame ui.Rect, t *ui.Theme) {
	if e.printing || e.ReadOnly {
		return
	}
	span := ui.Span{Text: "⇥", Style: style.Of(style.Font("system-ui"), style.FontSize(9.5), style.FontWeight(600), style.TextColor(t.Accent))}
	tw, th := measureSpan(p, span)
	bw, bh := max(15, tw+7), max(13, th+2)
	pill := ui.Rect{
		X: frame.X + frame.W - bw*0.45,
		Y: frame.Y - bh*0.58,
		W: bw,
		H: bh,
	}
	p.Fill(pill, e.page.Popover, bh/2)
	p.Border(pill, t.Accent.Alpha(0.4), 1, bh/2)
	p.RichText(pill.X+(pill.W-tw)/2, pill.Y+(pill.H-th)/2, 0, span)
}

func (e *Editor) tryLiveHTMLTag(l document.Leaf, raw string, lineStartByte, caretByte int) bool {
	if idx := strings.LastIndex(raw[:caretByte], "\u2028"); idx >= 0 && idx+len("\u2028") > lineStartByte {
		lineStartByte = idx + len("\u2028")
	}
	line := raw[lineStartByte:caretByte]
	if strings.HasSuffix(line, `\`) {
		return false
	}
	lastLT := strings.LastIndexByte(line, '<')
	if lastLT < 0 || strings.IndexByte(line[lastLT:], '>') >= 0 {
		return false
	}
	tagStartByte := lineStartByte + lastLT
	if tagStartByte > 0 && raw[tagStartByte-1] == '\\' {
		return false
	}
	tagSrc := line[lastLT:] + ">"
	z := xhtml.NewTokenizer(strings.NewReader(tagSrc))
	tt := z.Next()
	tok := z.Token()
	if tt == xhtml.ErrorToken || z.Next() != xhtml.ErrorToken {
		return false
	}

	switch tt {
	case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
		switch tok.DataAtom {
		case atom.Br:
			if len(tok.Attr) != 0 {
				return false
			}
			blockTagStartU16 := document.Len(raw[:tagStartByte])
			blockTagEndU16 := document.Len(raw[:caretByte])
			for _, run := range document.SliceRuns(l.Block.Runs, blockTagStartU16, blockTagEndU16) {
				if run.Style.Code || run.Style.Kbd || run.Style.Link != "" {
					return false
				}
			}
			for _, itok := range inlineTokensInBlock(l.Block, raw) {
				ta, tz := document.Len(raw[:itok.start]), document.Len(raw[:itok.end])
				if blockTagStartU16 < tz && blockTagEndU16 > ta {
					return false
				}
			}
			brText := "\u2028"
			if l.Block.Kind == "cell" {
				brText = "\n"
			}
			docStart := l.Start + blockTagStartU16
			docEnd := l.Start + blockTagEndU16
			brLen := document.Len(brText)
			baseTyping := e.CurrentStyle()
			e.shiftPairs(ui.TextInputRange{Start: docStart, End: docEnd}, brLen)
			totalU16 := l.End - l.Start
			runs := l.Block.Runs
			nextRuns := append(append(document.SliceRuns(runs, 0, blockTagStartU16), document.Run{Text: brText, Style: baseTyping}), document.SliceRuns(runs, blockTagEndU16, totalU16)...)
			newCaret := docStart + brLen
			e.Engine.ReplaceBlockRuns(l.Block.ID, nextRuns, newCaret, newCaret, baseTyping, true)
			e.sync()
			e.pairRevision = e.Revision()
			e.smartBack = smartRollback{
				rev:          e.Revision(),
				blockID:      l.Block.ID,
				start:        docStart,
				end:          newCaret,
				caret:        newCaret,
				restoreCaret: docStart + document.Len(tagSrc),
				literal:      tagSrc,
			}
			return true

		case atom.Hr:
			if len(tok.Attr) != 0 || l.Block.Kind != "paragraph" || l.Block.ID != l.Owner || e.Caret != l.End || strings.TrimSpace(raw[:tagStartByte]) != "" {
				return false
			}
			return e.promoteParagraphBlock(l, document.NewBlock("rule", ""))

		default:
			if tt != xhtml.StartTagToken || !isLivePairedHTMLAtom(tok.DataAtom) {
				return false
			}
			lineEndByte := len(raw)
			if idx := strings.IndexByte(raw[caretByte:], '\n'); idx >= 0 {
				lineEndByte = caretByte + idx
			}
			if idx := strings.Index(raw[caretByte:lineEndByte], "\u2028"); idx >= 0 {
				lineEndByte = caretByte + idx
			}
			relCloseStart, relCloseEnd, ok := findMatchingHTMLCloser(raw[caretByte:lineEndByte], strings.ToLower(tok.Data), tok.DataAtom)
			if !ok {
				return false
			}
			return e.compileLiveHTMLPair(l, raw, tagStartByte, caretByte, caretByte+relCloseStart, caretByte+relCloseEnd, tok, true)
		}

	case xhtml.EndTagToken:
		if !isLivePairedHTMLAtom(tok.DataAtom) {
			return false
		}
		openRelStart, openRelEnd, openTok, ok := findMatchingHTMLOpener(line[:lastLT], strings.ToLower(tok.Data), tok.DataAtom)
		if !ok {
			return false
		}
		return e.compileLiveHTMLPair(l, raw, lineStartByte+openRelStart, lineStartByte+openRelEnd, tagStartByte, caretByte, openTok, false)
	}
	return false
}

func (e *Editor) compileLiveHTMLPair(l document.Leaf, raw string, openStartByte, openEndByte, closeStartByte, closeEndByte int, openTok xhtml.Token, forward bool) bool {
	if openEndByte >= closeStartByte {
		return false
	}
	inner := raw[openEndByte:closeStartByte]
	if inner == "" {
		return false
	}
	openNode := &xhtml.Node{
		Type:     xhtml.ElementNode,
		DataAtom: openTok.DataAtom,
		Data:     strings.ToLower(openTok.Data),
		Attr:     openTok.Attr,
	}
	if openTok.DataAtom == atom.Span && (attr(openNode, "data-emoji") != "" || attr(openNode, "data-align") != "") {
		return false
	}
	added := applyElementTagStyle(openNode, applyNodeRichStyle(openNode, styled(openNode, document.Style{}), true))
	if openTok.DataAtom != atom.Q && openTok.DataAtom != atom.Small && openTok.DataAtom != atom.Abbr && added == (document.Style{}) {
		return false
	}

	blockOpenStartU16 := document.Len(raw[:openStartByte])
	blockOpenEndU16 := document.Len(raw[:openEndByte])
	blockCloseStartU16 := document.Len(raw[:closeStartByte])
	blockCloseEndU16 := document.Len(raw[:closeEndByte])

	if hasForbiddenSpan(document.SliceRuns(l.Block.Runs, blockOpenStartU16, blockOpenEndU16)) ||
		hasForbiddenSpan(document.SliceRuns(l.Block.Runs, blockCloseStartU16, blockCloseEndU16)) {
		return false
	}
	if (added.Code || added.Kbd) && hasForbiddenSpan(document.SliceRuns(l.Block.Runs, blockOpenEndU16, blockCloseStartU16)) {
		return false
	}
	for _, itok := range inlineTokensInBlock(l.Block, raw) {
		ta, tz := document.Len(raw[:itok.start]), document.Len(raw[:itok.end])
		if blockOpenStartU16 < tz && blockCloseEndU16 > ta {
			return false
		}
	}

	docOpenStart := l.Start + blockOpenStartU16
	docCloseEnd := l.Start + blockCloseEndU16
	innerLen := blockCloseStartU16 - blockOpenEndU16
	replacementLen := innerLen
	if openTok.DataAtom == atom.Q {
		replacementLen += document.Len("“") + document.Len("”")
	}
	baseTyping := e.CurrentStyle()
	e.shiftPairs(ui.TextInputRange{Start: docOpenStart, End: docCloseEnd}, replacementLen)
	totalU16 := l.End - l.Start
	runs := l.Block.Runs
	prefix := document.SliceRuns(runs, 0, blockOpenStartU16)
	middle := document.SliceRuns(runs, blockOpenEndU16, blockCloseStartU16)
	suffix := document.SliceRuns(runs, blockCloseEndU16, totalU16)
	for i := range middle {
		middle[i].Style = applyElementTagStyle(openNode, applyNodeRichStyle(openNode, styled(openNode, middle[i].Style), true))
	}
	if openTok.DataAtom == atom.Q {
		quoteStyle := baseTyping
		if len(middle) > 0 {
			quoteStyle = middle[0].Style
		}
		qOpen := document.Run{Text: "“", Style: quoteStyle}
		qClose := document.Run{Text: "”", Style: quoteStyle}
		middle = append(append([]document.Run{qOpen}, middle...), qClose)
	}
	nextStyle := clearHTMLAddedStyle(baseTyping, added)
	nextRuns := append(append(prefix, middle...), suffix...)
	var literal string
	var newCaret, restoreCaret int
	if forward {
		literal = raw[openStartByte:openEndByte] + ">" + raw[openEndByte:closeEndByte]
		newCaret = docOpenStart
		if openTok.DataAtom == atom.Q {
			newCaret += document.Len("“")
		}
		restoreCaret = docOpenStart + document.Len(raw[openStartByte:openEndByte]) + 1
	} else {
		literal = raw[openStartByte:closeEndByte] + ">"
		newCaret = docOpenStart + replacementLen
		restoreCaret = docOpenStart + document.Len(literal)
	}
	e.Engine.ReplaceBlockRuns(l.Block.ID, nextRuns, newCaret, newCaret, nextStyle, true)
	e.sync()
	e.pairRevision = e.Revision()
	e.smartBack = smartRollback{
		rev:          e.Revision(),
		blockID:      l.Block.ID,
		start:        docOpenStart,
		end:          docOpenStart + replacementLen,
		caret:        newCaret,
		restoreCaret: restoreCaret,
		literal:      literal,
		clearMark:    "html",
	}
	return true
}

func findMatchingHTMLCloser(s, name string, target atom.Atom) (start, end int, ok bool) {
	depth := 0
	for i := 0; i < len(s); i++ {
		if s[i] != '<' {
			continue
		}
		if i > 0 && s[i-1] == '\\' {
			continue
		}
		gt := findTagClose(s, i+1)
		if gt < 0 {
			continue
		}
		cand := s[i : gt+1]
		z := xhtml.NewTokenizer(strings.NewReader(cand))
		tt := z.Next()
		t := z.Token()
		if tt == xhtml.ErrorToken || z.Next() != xhtml.ErrorToken || t.DataAtom != target || !strings.EqualFold(t.Data, name) {
			i = gt
			continue
		}
		switch tt {
		case xhtml.StartTagToken:
			depth++
			i = gt
		case xhtml.EndTagToken:
			if depth > 0 {
				depth--
				i = gt
				continue
			}
			return i, gt + 1, true
		}
	}
	return 0, 0, false
}

func isLivePairedHTMLAtom(a atom.Atom) bool {
	switch a {
	case atom.Kbd, atom.U, atom.Ins, atom.Sup, atom.Sub, atom.Mark,
		atom.B, atom.Strong, atom.I, atom.Em, atom.Var, atom.Dfn, atom.Cite,
		atom.S, atom.Del, atom.Strike, atom.Code, atom.Samp, atom.Tt, atom.Q,
		atom.Small, atom.Abbr, atom.Span, atom.Font:
		return true
	}
	return false
}

func hasForbiddenSpan(runs []document.Run) bool {
	for _, r := range runs {
		if r.Style.Code || r.Style.Kbd || r.Style.Link != "" {
			return true
		}
	}
	return false
}

func clearHTMLAddedStyle(base, added document.Style) document.Style {
	if added.Bold {
		base.Bold = false
	}
	if added.Italic {
		base.Italic = false
	}
	if added.Underline {
		base.Underline = false
	}
	if added.Strike {
		base.Strike = false
	}
	if added.Code {
		base.Code = false
	}
	if added.Kbd {
		base.Kbd = false
	}
	if added.Script != "" {
		base.Script = ""
	}
	if added.Background != "" {
		base.Background = ""
	}
	if added.Highlight != "" {
		base.Highlight = ""
	}
	if added.Color != "" {
		base.Color = ""
	}
	if added.Annotation != "" {
		base.Annotation = ""
		base.AnnotationColor = ""
	}
	if added.Link != "" {
		base.Link = ""
		base.Web = document.WebLink{}
	}
	return base
}

func findMatchingHTMLOpener(s, name string, target atom.Atom) (start, end int, tok xhtml.Token, ok bool) {
	depth := 0
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] != '<' {
			continue
		}
		if i > 0 && s[i-1] == '\\' {
			continue
		}
		gt := findTagClose(s, i+1)
		if gt < 0 {
			continue
		}
		cand := s[i : gt+1]
		z := xhtml.NewTokenizer(strings.NewReader(cand))
		tt := z.Next()
		t := z.Token()
		if tt == xhtml.ErrorToken || z.Next() != xhtml.ErrorToken || t.DataAtom != target || !strings.EqualFold(t.Data, name) {
			continue
		}
		switch tt {
		case xhtml.EndTagToken:
			depth++
		case xhtml.StartTagToken:
			if depth > 0 {
				depth--
				continue
			}
			return i, gt + 1, t, true
		}
	}
	return 0, 0, xhtml.Token{}, false
}

func findTagClose(s string, from int) int {
	var quote byte
	for i := from; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
		case '<':
			return -1
		case '>':
			return i
		}
	}
	return -1
}
