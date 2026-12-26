package editor

import (
	"strings"

	"github.com/Ciao1019/ArcMD/internal/document"
)

// typeInlineDelimiter handles an inline Markdown delimiter committed at the
// caret (including IME commits that bundle trailing prose with the closing
// delimiter), independently of bracket auto-pairing.
func (e *Editor) typeInlineDelimiter(l document.Leaf, text string) {
	if e.mark != nil {
		e.shiftPairs(*e.mark, 0)
		e.cancelComposition()
		e.pairRevision = e.Revision()
		l = e.LeafAt(e.Caret)
	}

	raw := l.Block.Text()
	at := document.ByteOffset(raw, e.Caret-l.Start)
	lineStart := strings.LastIndexByte(raw[:at], '\n') + 1
	if e.tryLiveInlineMarkdown(l, raw, lineStart, at, text) {
		return
	}
	e.smartBack = smartRollback{}
	e.shiftPairs(e.Selection().Range, document.Len(text))
	e.Buffer.ReplaceText(nil, text)
	e.pairRevision = e.Revision()
}

// inUnclosedInlineCode keeps smart punctuation and brackets literal while
// the writer is entering the contents of a code span.
func (e *Editor) inUnclosedInlineCode(l document.Leaf, pos int) bool {
	raw := l.Block.Text()
	before := raw[:document.ByteOffset(raw, pos-l.Start)]
	if !strings.Contains(before, "`") {
		return false
	}
	// A delimiter in an existing code span or across a line break cannot open
	// another span here. Offsets in this scan are UTF-8 bytes.
	start := max(0, strings.LastIndexAny(before, "\n\u2028"))
	at := 0
	for _, run := range l.Block.Runs {
		if at >= len(before) {
			break
		}
		at += len(run.Text)
		if run.Style.Code || run.Style.Kbd || run.Style.Link != "" || run.IsImage() {
			start = max(start, min(at, len(before)))
		}
	}
	for i := start; i < len(before); {
		switch before[i] {
		case '\\':
			i++
			if i < len(before) && isMarkdownASCIIPunct(before[i]) {
				i++
			}
		case '`':
			if hasEscape(l.Block, i, i+1) {
				i++
				continue
			}
			end, closed := scanMarkdownBackticks(before, i)
			if !closed && end == i+1 {
				return !inOpenHTMLComment(before[:i]) && !inURLToken(before[start:i])
			}
			i = end
		default:
			i++
		}
	}
	return false
}
