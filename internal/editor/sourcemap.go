package editor

import (
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/document"
)

// MarkdownSourceMap maps between a parsed rich Document and exact byte/rune
// offsets in a Markdown source string, including non-canonical, malformed,
// CRLF, and YAML-frontmatter sources.
type MarkdownSourceMap struct {
	source     string
	doc        *document.Document
	bodyOffset int
	blockSpans map[*document.Block][2]int
}

// BuildMarkdownSourceMap parses md and captures exact source byte spans for
// top-level blocks, table rows and cells, nested column/toggle/list/quote
// blocks, and explicit blank lines.
func BuildMarkdownSourceMap(md string) *MarkdownSourceMap {
	pm := parseMarkdownWithSpans(md)
	return &MarkdownSourceMap{
		source:     md,
		doc:        pm.doc,
		bodyOffset: pm.bodyOffset,
		blockSpans: pm.blockSpans,
	}
}

// Document is the document md was parsed into to build the map. Changing its
// blocks spoils the map.
func (m *MarkdownSourceMap) Document() *document.Document { return m.doc }

// MarkdownSourceOffset returns the rune offset in md matching anchor in doc.
func MarkdownSourceOffset(doc *document.Document, md string, anchor SourceAnchor) int {
	if doc == nil || md == "" || anchor.BlockID == "" {
		return 0
	}
	return BuildMarkdownSourceMap(md).SourceOffset(doc, anchor)
}

// MarkdownBlockAtRuneOffset returns the top-level block ID in doc containing
// targetRune in md, plus whether targetRune lies before the first body block
// (for example, inside YAML frontmatter).
func MarkdownBlockAtRuneOffset(doc *document.Document, md string, targetRune int) (blockID string, atOrBeforeFirst bool) {
	if doc == nil || len(doc.Blocks) == 0 {
		return "", true
	}
	return BuildMarkdownSourceMap(md).BlockAtRuneOffset(doc, targetRune)
}

// SourceOffset resolves anchor in doc to a rune offset in m.source.
func (m *MarkdownSourceMap) SourceOffset(doc *document.Document, anchor SourceAnchor) int {
	if m == nil || doc == nil || m.source == "" || anchor.BlockID == "" || len(doc.Blocks) == 0 {
		return 0
	}
	targetIdx := -1
	for i, b := range doc.Blocks {
		if b != nil && b.ID == anchor.BlockID {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		return 0
	}
	match := m.alignBlocks(doc)
	srcIdx := match[targetIdx]
	if srcIdx < 0 {
		byteOff := m.fallbackByteOffset(doc, match, targetIdx)
		return utf8.RuneCountInString(m.source[:byteOff])
	}
	srcBlk := m.doc.Blocks[srcIdx]
	sp, ok := m.spanOf(srcBlk)
	if !ok {
		byteOff := m.fallbackByteOffset(doc, match, targetIdx)
		return utf8.RuneCountInString(m.source[:byteOff])
	}
	byteOff := sp[0]
	if anchor.FromCaret {
		byteOff = m.refineCaretOffset(doc.Blocks[targetIdx], srcBlk, sp, anchor.LeafID, anchor.UTF16Off)
	}
	byteOff = min(max(byteOff, 0), len(m.source))
	return utf8.RuneCountInString(m.source[:byteOff])
}

// BlockAtRuneOffset maps a rune offset in m.source back to the owning
// top-level block ID in doc.
func (m *MarkdownSourceMap) BlockAtRuneOffset(doc *document.Document, targetRune int) (blockID string, atOrBeforeFirst bool) {
	id, before, _ := m.BlockAndFractionAtRuneOffset(doc, targetRune)
	return id, before
}

// BlockAndFractionAtRuneOffset maps targetRune in m.source to the owning
// top-level block ID in doc, whether targetRune precedes the first body block,
// and the [0, 1] relative offset within that block's source span.
func (m *MarkdownSourceMap) BlockAndFractionAtRuneOffset(doc *document.Document, targetRune int) (blockID string, atOrBeforeFirst bool, relFrac float32) {
	anchor, before, frac := m.AnchorAtRuneOffset(doc, targetRune)
	return anchor.BlockID, before, frac
}

// AnchorAtRuneOffset maps targetRune in m.source to the matching SourceAnchor
// in doc (resolving to exact table row/cell, code line, and nested column or
// toggle leaf when available), whether targetRune precedes the first body
// block, and the [0, 1] relative offset within the owning block's source span.
func (m *MarkdownSourceMap) AnchorAtRuneOffset(doc *document.Document, targetRune int) (anchor SourceAnchor, atOrBeforeFirst bool, relFrac float32) {
	if doc == nil || len(doc.Blocks) == 0 {
		return SourceAnchor{}, true, 0
	}
	if m == nil || m.doc == nil || len(m.doc.Blocks) == 0 {
		return SourceAnchor{BlockID: doc.Blocks[0].ID}, true, 0
	}
	targetByte := runeToByteOffset(m.source, targetRune)
	match := m.alignBlocks(doc)

	firstStart := -1
	chosenDoc := doc.Blocks[0]
	var chosenSrc *document.Block
	var chosenSpan [2]int
	hasChosenSpan := false
	for i, b := range doc.Blocks {
		if b == nil {
			continue
		}
		si := match[i]
		if si < 0 {
			continue
		}
		sp, ok := m.spanOf(m.doc.Blocks[si])
		if !ok {
			continue
		}
		if firstStart < 0 {
			firstStart = sp[0]
			chosenDoc = b
			chosenSrc = m.doc.Blocks[si]
			chosenSpan, hasChosenSpan = sp, true
			if targetByte < firstStart {
				return SourceAnchor{BlockID: chosenDoc.ID}, true, 0
			}
		}
		if sp[0] <= targetByte {
			chosenDoc = b
			chosenSrc = m.doc.Blocks[si]
			chosenSpan, hasChosenSpan = sp, true
		} else {
			break
		}
	}
	if firstStart < 0 {
		return SourceAnchor{BlockID: doc.Blocks[0].ID}, targetByte < m.bodyOffset, 0
	}
	if hasChosenSpan && chosenSpan[1] > chosenSpan[0] {
		f := float32(targetByte-chosenSpan[0]) / float32(chosenSpan[1]-chosenSpan[0])
		relFrac = min(max(f, 0), 1)
	}
	anchor = SourceAnchor{BlockID: chosenDoc.ID}
	if hasChosenSpan && chosenSrc != nil {
		m.refineAnchorAtByte(chosenDoc, chosenSrc, chosenSpan, targetByte, &anchor)
	}
	return anchor, targetByte < firstStart, relFrac
}

// Structured alerts map through their children, like ordinary blockquotes.
// A single-paragraph alert maps directly into the text after its marker.
func sourceBlockKind(b *document.Block) string {
	if b.IsQuoteContainer() {
		return "blockquote"
	}
	return b.Kind
}

func (m *MarkdownSourceMap) refineAnchorAtByte(docBlk, srcBlk *document.Block, sp [2]int, targetByte int, anchor *SourceAnchor) {
	if docBlk == nil || srcBlk == nil || anchor == nil {
		return
	}
	switch sourceBlockKind(docBlk) {
	case "table":
		rowIdx := -1
		for ri, srcRow := range srcBlk.Children {
			if rsp, ok := m.spanOf(srcRow); ok {
				if rsp[0] <= targetByte {
					rowIdx = ri
				} else {
					break
				}
			}
		}
		if rowIdx < 0 && len(srcBlk.Children) > 0 {
			rowIdx = 0
		}
		if rowIdx >= 0 && rowIdx < len(docBlk.Children) && rowIdx < len(srcBlk.Children) {
			docRow := docBlk.Children[rowIdx]
			srcRow := srcBlk.Children[rowIdx]
			colIdx := 0
			for ci, srcCell := range srcRow.Children {
				if csp, ok := m.spanOf(srcCell); ok {
					if csp[0] <= targetByte {
						colIdx = ci
					} else {
						break
					}
				}
			}
			if colIdx >= 0 && colIdx < len(docRow.Children) && docRow.Children[colIdx] != nil {
				anchor.LeafID = docRow.Children[colIdx].ID
				anchor.UTF16Off = 0
				anchor.FromCaret = true
			}
		}
	case "columns":
		bestCol, bestChild := -1, -1
		var bestSpan [2]int
		for ci, srcCol := range srcBlk.Children {
			if ci >= len(docBlk.Children) {
				break
			}
			for bi, srcChild := range srcCol.Children {
				if bi >= len(docBlk.Children[ci].Children) {
					break
				}
				if csp, ok := m.spanOf(srcChild); ok {
					if csp[0] <= targetByte {
						bestCol, bestChild, bestSpan = ci, bi, csp
					}
				}
			}
		}
		if bestCol >= 0 && bestChild >= 0 {
			m.refineAnchorAtByte(docBlk.Children[bestCol].Children[bestChild], srcBlk.Children[bestCol].Children[bestChild], bestSpan, targetByte, anchor)
		}
	case "toggle", "blockquote":
		childIdx := -1
		var childSpan [2]int
		for ci, srcChild := range srcBlk.Children {
			if ci >= len(docBlk.Children) {
				break
			}
			if csp, ok := m.spanOf(srcChild); ok {
				start := csp[0]
				if docBlk.IsQuoteContainer() {
					start = expandQuoteLineStart(m.source, sp[0], start)
				}
				if start <= targetByte {
					childIdx, childSpan = ci, csp
				} else {
					break
				}
			}
		}
		if childIdx >= 0 {
			m.refineAnchorAtByte(docBlk.Children[childIdx], srcBlk.Children[childIdx], childSpan, targetByte, anchor)
			return
		}
		if docBlk.IsQuoteContainer() {
			return
		}
		anchor.LeafID = docBlk.ID
		anchor.UTF16Off = 0
		anchor.FromCaret = true
	case "math":
		anchor.LeafID = docBlk.ID
		anchor.UTF16Off = 0
		anchor.FromCaret = true
	case "code":
		lines := splitSourceLines(m.source, sp[0], sp[1])
		if len(lines) == 0 {
			return
		}
		li := lineIndexAtByte(lines, targetByte)
		firstLine := m.source[lines[0].start:lines[0].end]
		if fenceChar, _, fenced := isFenceLine(firstLine); fenced {
			if li == 0 {
				return
			}
			contentEnd := len(lines)
			if contentEnd > 1 && isClosingFenceLine(m.source[lines[contentEnd-1].start:lines[contentEnd-1].end], fenceChar) {
				contentEnd--
			}
			codeLine := 0
			if contentEnd > 1 {
				codeLine = min(li-1, contentEnd-2)
			}
			anchor.LeafID = docBlk.ID
			anchor.UTF16Off = utf16StartOfLine(docBlk.Text(), codeLine)
			anchor.FromCaret = true
			return
		}
		anchor.LeafID = docBlk.ID
		anchor.UTF16Off = utf16StartOfLine(docBlk.Text(), li)
		anchor.FromCaret = true
	case "raw":
		lines := splitSourceLines(m.source, sp[0], sp[1])
		if len(lines) == 0 {
			return
		}
		li := lineIndexAtByte(lines, targetByte)
		anchor.LeafID = docBlk.ID
		anchor.UTF16Off = utf16StartOfLine(docBlk.Text(), li)
		anchor.FromCaret = true
	case "heading", "paragraph", "bullet", "numbered", "task", "quote", "footnote", "callout":
		plain := docBlk.Text()
		start := sp[0]
		if docBlk.Kind == "callout" {
			start = skipCalloutMarkerLine(m.source, start, sp[1], plain)
			if targetByte < start {
				return
			}
		}
		anchor.LeafID = docBlk.ID
		anchor.FromCaret = true
		anchor.UTF16Off = inlineUTF16AtSource(m.source[start:sp[1]], docBlk.Kind, plain, targetByte-start)
	}
}

func lineIndexAtByte(lines []sourceLineRange, targetByte int) int {
	if len(lines) == 0 {
		return 0
	}
	idx := 0
	for i, lr := range lines {
		if lr.start <= targetByte {
			idx = i
		} else {
			break
		}
	}
	return idx
}

func utf16StartOfLine(s string, lineIdx int) int {
	if lineIdx <= 0 || s == "" {
		return 0
	}
	line := 0
	units := 0
	lastLineStart := 0
	for _, r := range s {
		if r >= 0x10000 {
			units += 2
		} else {
			units++
		}
		if r == '\n' || r == '\u2028' {
			line++
			lastLineStart = units
			if line == lineIdx {
				return units
			}
		}
	}
	return lastLineStart
}

// SourceLineSpan resolves anchor in doc to an inclusive 0-based [startLine, endLine]
// range in m.source (trimming trailing blank separator lines). An empty BlockID
// resolves the YAML frontmatter span when present.
func (m *MarkdownSourceMap) SourceLineSpan(doc *document.Document, anchor SourceAnchor) (startLine, endLine int, ok bool) {
	if m == nil || m.source == "" {
		return 0, 0, false
	}
	if anchor.BlockID == "" {
		if m.bodyOffset > 0 {
			return byteSpanToLineRange(m.source, 0, m.bodyOffset)
		}
		return 0, 0, false
	}
	if doc == nil || len(doc.Blocks) == 0 {
		return 0, 0, false
	}
	targetIdx := -1
	for i, b := range doc.Blocks {
		if b != nil && b.ID == anchor.BlockID {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		return 0, 0, false
	}
	match := m.alignBlocks(doc)
	srcIdx := match[targetIdx]
	if srcIdx < 0 {
		byteOff := min(max(m.fallbackByteOffset(doc, match, targetIdx), 0), len(m.source))
		ln := strings.Count(m.source[:byteOff], "\n")
		return ln, ln, true
	}
	docBlk := doc.Blocks[targetIdx]
	srcBlk := m.doc.Blocks[srcIdx]
	sp, hasSpan := m.narrowAnchorSpan(docBlk, srcBlk, anchor.LeafID)
	if !hasSpan {
		byteOff := min(max(m.fallbackByteOffset(doc, match, targetIdx), 0), len(m.source))
		ln := strings.Count(m.source[:byteOff], "\n")
		return ln, ln, true
	}
	return byteSpanToLineRange(m.source, sp[0], sp[1])
}

func (m *MarkdownSourceMap) narrowAnchorSpan(docBlk, srcBlk *document.Block, leafID string) ([2]int, bool) {
	if docBlk == nil || srcBlk == nil {
		return [2]int{}, false
	}
	if leafID != "" {
		switch sourceBlockKind(docBlk) {
		case "table":
			if rowIdx, _, ok := findTableCellPath(docBlk, leafID); ok && rowIdx < len(srcBlk.Children) {
				if rowSpan, ok := m.spanOf(srcBlk.Children[rowIdx]); ok {
					return rowSpan, true
				}
			}
		case "columns":
			if colIdx, childIdx, ok := findColumnChildPath(docBlk, leafID); ok &&
				colIdx < len(srcBlk.Children) && childIdx < len(srcBlk.Children[colIdx].Children) {
				docChild := docBlk.Children[colIdx].Children[childIdx]
				srcChild := srcBlk.Children[colIdx].Children[childIdx]
				if childSpan, ok := m.narrowAnchorSpan(docChild, srcChild, leafID); ok {
					return childSpan, true
				}
			}
		case "toggle", "blockquote":
			if leafID != docBlk.ID {
				for i, child := range docBlk.Children {
					if child != nil && (child.ID == leafID || blockContainsID(child, leafID)) && i < len(srcBlk.Children) {
						if childSpan, ok := m.narrowAnchorSpan(child, srcBlk.Children[i], leafID); ok {
							return childSpan, true
						}
						break
					}
				}
			}
		}
	}
	return m.spanOf(srcBlk)
}

// SourceLeafLine associates a nested leaf block ID (such as a table row's
// first cell) with its 0-based line index in the Markdown source.
type SourceLeafLine struct {
	LeafID string
	Line   int
}

// SourceBlockLineSpan associates a top-level block ID in a rich Document with
// its inclusive 0-based [StartLine, EndLine] range in the Markdown source.
// For tables with multiple rows, Rows lists each subsequent row's first cell
// and source line for finer scroll anchoring.
type SourceBlockLineSpan struct {
	BlockID   string
	StartLine int
	EndLine   int
	Rows      []SourceLeafLine
}

// BlockLineSpans returns the aligned source line ranges for every top-level
// block in doc that maps into m.source, preserving document block order in
// O(len(m.source)) time.
func (m *MarkdownSourceMap) BlockLineSpans(doc *document.Document) []SourceBlockLineSpan {
	if m == nil || doc == nil || m.source == "" || len(doc.Blocks) == 0 {
		return nil
	}
	match := m.alignBlocks(doc)
	src := m.source
	lastByte, lastLine := 0, 0
	lineAt := func(byteOff int) int {
		byteOff = min(max(byteOff, 0), len(src))
		if byteOff >= lastByte {
			lastLine += strings.Count(src[lastByte:byteOff], "\n")
			lastByte = byteOff
			return lastLine
		}
		return strings.Count(src[:byteOff], "\n")
	}
	out := make([]SourceBlockLineSpan, 0, len(doc.Blocks))
	for i, b := range doc.Blocks {
		if b == nil || b.ID == "" {
			continue
		}
		si := match[i]
		if si < 0 {
			continue
		}
		srcBlk := m.doc.Blocks[si]
		sp, ok := m.spanOf(srcBlk)
		if !ok {
			continue
		}
		trimEnd := trimSpanTrailingBlankLines(src, sp[0], sp[1])
		sLine := lineAt(sp[0])
		var rows []SourceLeafLine
		if b.Kind == "table" && len(b.Children) > 1 && len(srcBlk.Children) > 1 {
			nRows := min(len(b.Children), len(srcBlk.Children))
			rows = make([]SourceLeafLine, 0, nRows-1)
			for ri := 1; ri < nRows; ri++ {
				if len(b.Children[ri].Children) == 0 || b.Children[ri].Children[0] == nil {
					continue
				}
				if rsp, hasRow := m.spanOf(srcBlk.Children[ri]); hasRow {
					rows = append(rows, SourceLeafLine{
						LeafID: b.Children[ri].Children[0].ID,
						Line:   lineAt(rsp[0]),
					})
				}
			}
		}
		eLine := max(sLine, lineAt(trimEnd))
		out = append(out, SourceBlockLineSpan{
			BlockID:   b.ID,
			StartLine: sLine,
			EndLine:   eLine,
			Rows:      rows,
		})
	}
	return out
}

// FrontmatterEndLine returns the 0-based line index where YAML frontmatter
// ends, or -1 when m has no frontmatter.
func (m *MarkdownSourceMap) FrontmatterEndLine() int {
	if m == nil || m.bodyOffset <= 0 || m.source == "" {
		return -1
	}
	_, endLine, ok := byteSpanToLineRange(m.source, 0, m.bodyOffset)
	if !ok {
		return -1
	}
	return endLine
}

func trimSpanTrailingBlankLines(src string, start, end int) int {
	start = min(max(start, 0), len(src))
	end = min(max(end, start), len(src))
	trimEnd := end
	for trimEnd > start {
		// Strip trailing newline and any blank whitespace-only trailing lines.
		i := trimEnd
		for i > start && (src[i-1] == ' ' || src[i-1] == '\t') {
			i--
		}
		if i > start && src[i-1] == '\n' {
			i--
			if i > start && src[i-1] == '\r' {
				i--
			}
			trimEnd = i
			continue
		}
		break
	}
	return trimEnd
}

func byteSpanToLineRange(src string, start, end int) (int, int, bool) {
	if src == "" {
		return 0, 0, false
	}
	start = min(max(start, 0), len(src))
	trimEnd := trimSpanTrailingBlankLines(src, start, end)
	startLine := strings.Count(src[:start], "\n")
	endLine := max(startLine, strings.Count(src[:trimEnd], "\n"))
	return startLine, endLine, true
}

func (m *MarkdownSourceMap) spanOf(b *document.Block) ([2]int, bool) {
	if b == nil || m.blockSpans == nil {
		return [2]int{}, false
	}
	sp, ok := m.blockSpans[b]
	if !ok {
		return [2]int{}, false
	}
	sp[0] = min(max(sp[0], 0), len(m.source))
	sp[1] = min(max(sp[1], sp[0]), len(m.source))
	return sp, true
}

func (m *MarkdownSourceMap) alignBlocks(doc *document.Document) []int {
	n := len(doc.Blocks)
	match := make([]int, n)
	for i := range match {
		match[i] = -1
	}
	if m == nil || m.doc == nil || len(m.doc.Blocks) == 0 {
		return match
	}
	src := m.doc.Blocks
	sn := len(src)

	// Fast exact path: doc was imported from m.source or exported directly to m.source.
	if n == sn && sameBlockSliceSemantics(doc.Blocks, src) {
		for i := range match {
			match[i] = i
		}
		return match
	}
	// Common case when ExportMarkdown trimmed trailing empty paragraphs.
	if n > sn && sameBlockSliceSemantics(doc.Blocks[:sn], src) {
		for i := 0; i < sn; i++ {
			match[i] = i
		}
		return match
	}

	buckets := make(map[uint64][]int, sn)
	for si, sb := range src {
		h := blockSemanticHash(sb)
		buckets[h] = append(buckets[h], si)
	}
	lastSrc := -1
	for i, db := range doc.Blocks {
		if db == nil {
			continue
		}
		// Prefer positional alignment when the same index matches semantically.
		if i > lastSrc && i < sn && sameBlockSemantics(db, src[i]) {
			match[i] = i
			lastSrc = i
			continue
		}
		cands := buckets[blockSemanticHash(db)]
		chosen := -1
		for _, si := range cands {
			if si <= lastSrc {
				continue
			}
			if !sameBlockSemantics(db, src[si]) {
				continue
			}
			chosen = si
			break
		}
		if chosen >= 0 {
			match[i] = chosen
			lastSrc = chosen
		}
	}
	return match
}

func (m *MarkdownSourceMap) fallbackByteOffset(doc *document.Document, match []int, targetIdx int) int {
	for i := targetIdx - 1; i >= 0; i-- {
		if si := match[i]; si >= 0 {
			if sp, ok := m.spanOf(m.doc.Blocks[si]); ok {
				// If targetIdx is a trailing empty paragraph after the last matched block,
				// place the caret at EOF rather than jumping back to line 1.
				allTailUnmatched := true
				for k := targetIdx; k < len(match); k++ {
					if match[k] >= 0 {
						allTailUnmatched = false
						break
					}
				}
				if allTailUnmatched && isPlainEmptyParagraph(doc.Blocks[targetIdx]) {
					return len(m.source)
				}
				return sp[1]
			}
		}
	}
	for i := targetIdx + 1; i < len(match); i++ {
		if si := match[i]; si >= 0 {
			if sp, ok := m.spanOf(m.doc.Blocks[si]); ok {
				return sp[0]
			}
		}
	}
	return min(max(m.bodyOffset, 0), len(m.source))
}

func (m *MarkdownSourceMap) refineCaretOffset(docBlk, srcBlk *document.Block, sp [2]int, leafID string, utf16Off int) int {
	if docBlk == nil || srcBlk == nil {
		return sp[0]
	}
	switch sourceBlockKind(docBlk) {
	case "table":
		if rowIdx, colIdx, ok := findTableCellPath(docBlk, leafID); ok && rowIdx < len(srcBlk.Children) {
			srcRow := srcBlk.Children[rowIdx]
			if colIdx < len(srcRow.Children) {
				srcCell := srcRow.Children[colIdx]
				docCell := docBlk.Children[rowIdx].Children[colIdx]
				if cellSpan, ok := m.spanOf(srcCell); ok {
					if utf16Off <= 0 {
						return cellSpan[0]
					}
					plain := docCell.Text()
					plainOff := utf16ToByteOffset(plain, utf16Off)
					return mapInlineCaretToSource(m.source, cellSpan[0], cellSpan[1], "cell", plain, plainOff)
				}
			}
			if rowSpan, ok := m.spanOf(srcRow); ok {
				return rowSpan[0]
			}
		}
		return sp[0]
	case "columns":
		if colIdx, childIdx, ok := findColumnChildPath(docBlk, leafID); ok &&
			colIdx < len(srcBlk.Children) && childIdx < len(srcBlk.Children[colIdx].Children) {
			srcChild := srcBlk.Children[colIdx].Children[childIdx]
			docChild := docBlk.Children[colIdx].Children[childIdx]
			if childSpan, ok := m.spanOf(srcChild); ok {
				return m.refineCaretOffset(docChild, srcChild, childSpan, leafID, utf16Off)
			}
		}
		return sp[0]
	case "blockquote":
		for i, child := range docBlk.Children {
			if i < len(srcBlk.Children) && blockContainsID(child, leafID) {
				if childSpan, ok := m.spanOf(srcBlk.Children[i]); ok {
					return m.refineCaretOffset(child, srcBlk.Children[i], childSpan, leafID, utf16Off)
				}
				break
			}
		}
		return sp[0]
	case "code":
		return mapCodeCaretToSource(m.source, sp[0], sp[1], docBlk.Text(), utf16Off)
	case "math":
		return mapMathCaretToSource(m.source, sp[0], sp[1], docBlk.Text(), utf16Off)
	case "raw":
		return mapRawCaretToSource(m.source, sp[0], sp[1], docBlk.Text(), utf16Off)
	case "rule", "image", "file":
		return sp[0]
	default:
		plain := docBlk.Text()
		if utf16Off <= 0 {
			if docBlk.Kind == "callout" {
				return skipCalloutMarkerLine(m.source, sp[0], sp[1], plain)
			}
			return sp[0]
		}
		plainOff := utf16ToByteOffset(plain, utf16Off)
		return mapInlineCaretToSource(m.source, sp[0], sp[1], docBlk.Kind, plain, plainOff)
	}
}

func findTableCellPath(tbl *document.Block, leafID string) (rowIdx, colIdx int, ok bool) {
	if tbl == nil || leafID == "" {
		return 0, 0, false
	}
	for ri, row := range tbl.Children {
		for ci, cell := range row.Children {
			if cell != nil && cell.ID == leafID {
				return ri, ci, true
			}
		}
	}
	return 0, 0, false
}

func findColumnChildPath(cols *document.Block, leafID string) (colIdx, childIdx int, ok bool) {
	if cols == nil || leafID == "" {
		return 0, 0, false
	}
	for ci, col := range cols.Children {
		for bi, child := range col.Children {
			if child != nil && (child.ID == leafID || blockContainsID(child, leafID)) {
				return ci, bi, true
			}
		}
	}
	return 0, 0, false
}

type sourceLineRange struct {
	start int
	end   int // excludes trailing \r and \n
}

func splitSourceLines(src string, start, end int) []sourceLineRange {
	if start >= end {
		return []sourceLineRange{{start: start, end: start}}
	}
	var lines []sourceLineRange
	pos := start
	for pos < end {
		nl := strings.IndexByte(src[pos:end], '\n')
		var lineEnd, nextPos int
		if nl < 0 {
			lineEnd = end
			nextPos = end
		} else {
			lineEnd = pos + nl
			nextPos = lineEnd + 1
		}
		if lineEnd > pos && src[lineEnd-1] == '\r' {
			lineEnd--
		}
		lines = append(lines, sourceLineRange{start: pos, end: lineEnd})
		pos = nextPos
	}
	if len(lines) == 0 {
		return []sourceLineRange{{start: start, end: start}}
	}
	return lines
}

func lineAndColRunes(plain string, utf16Off int) (lineIdx, colRunes int) {
	byteOff := utf16ToByteOffset(plain, utf16Off)
	for _, r := range plain[:byteOff] {
		if r == '\n' {
			lineIdx++
			colRunes = 0
		} else {
			colRunes++
		}
	}
	return lineIdx, colRunes
}

func advanceRunesClamped(src string, start, end, count int) int {
	pos := start
	for count > 0 && pos < end {
		_, sz := utf8.DecodeRuneInString(src[pos:end])
		if sz <= 0 {
			break
		}
		pos += sz
		count--
	}
	return pos
}

func stripQuoteAndSpaces(line string) int {
	i := 0
	for i < len(line) {
		switch line[i] {
		case ' ', '\t', '>':
			i++
		default:
			return i
		}
	}
	return i
}

func isFenceLine(line string) (fenceChar byte, indentPrefixLen int, ok bool) {
	i := stripQuoteAndSpaces(line)
	if i+3 > len(line) {
		return 0, 0, false
	}
	ch := line[i]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	if line[i+1] == ch && line[i+2] == ch {
		return ch, i, true
	}
	return 0, 0, false
}

func isClosingFenceLine(line string, fenceChar byte) bool {
	i := stripQuoteAndSpaces(line)
	count := 0
	for i < len(line) && line[i] == fenceChar {
		i++
		count++
	}
	if count < 3 {
		return false
	}
	return strings.Trim(line[i:], " \t") == ""
}

func mapCodeCaretToSource(src string, start, end int, plain string, utf16Off int) int {
	lines := splitSourceLines(src, start, end)
	lineIdx, colRunes := lineAndColRunes(plain, utf16Off)
	if len(lines) == 0 {
		return start
	}
	firstLine := src[lines[0].start:lines[0].end]
	if fenceChar, prefixLen, fenced := isFenceLine(firstLine); fenced {
		if len(lines) == 1 {
			return lines[0].start
		}
		contentEnd := len(lines)
		if contentEnd > 1 && isClosingFenceLine(src[lines[contentEnd-1].start:lines[contentEnd-1].end], fenceChar) {
			contentEnd--
		}
		if contentEnd <= 1 {
			// Empty fenced block: place caret on the closing fence line if present.
			return lines[min(1, len(lines)-1)].start
		}
		target := min(1+lineIdx, contentEnd-1)
		lr := lines[target]
		lineStart := lr.start
		// Strip matching quote/indent prefix inherited from the opening fence line.
		if prefixLen > 0 {
			line := src[lr.start:lr.end]
			skip := 0
			for skip < len(line) && skip < prefixLen && (line[skip] == ' ' || line[skip] == '\t' || line[skip] == '>') {
				skip++
			}
			lineStart += skip
		}
		return advanceRunesClamped(src, lineStart, lr.end, colRunes)
	}
	// Indented code block: strip up to 4 spaces (or 1 tab) after optional quote prefix.
	target := min(lineIdx, len(lines)-1)
	lr := lines[target]
	line := src[lr.start:lr.end]
	skip := 0
	for skip < len(line) && (line[skip] == '>' || line[skip] == ' ' && skip > 0 && line[skip-1] == '>') {
		skip++
	}
	cols := 0
	for skip < len(line) && cols < 4 {
		if line[skip] == ' ' {
			skip++
			cols++
		} else if line[skip] == '\t' {
			skip++
			cols = 4
		} else {
			break
		}
	}
	return advanceRunesClamped(src, lr.start+skip, lr.end, colRunes)
}

func mapMathCaretToSource(src string, start, end int, plain string, utf16Off int) int {
	lines := splitSourceLines(src, start, end)
	lineIdx, colRunes := lineAndColRunes(plain, utf16Off)
	if len(lines) == 1 {
		lr := lines[0]
		line := src[lr.start:lr.end]
		if idx := strings.Index(line, "$$"); idx >= 0 {
			bodyStart := lr.start + idx + 2
			for bodyStart < lr.end && (src[bodyStart] == ' ' || src[bodyStart] == '\t') {
				bodyStart++
			}
			bodyEnd := lr.end
			if closeIdx := strings.LastIndex(src[bodyStart:lr.end], "$$"); closeIdx >= 0 {
				bodyEnd = bodyStart + closeIdx
			}
			return advanceRunesClamped(src, bodyStart, bodyEnd, colRunes)
		}
		return advanceRunesClamped(src, lr.start, lr.end, colRunes)
	}
	contentStart := 0
	if strings.Trim(src[lines[0].start:lines[0].end], " \t>") == "$$" {
		contentStart = 1
	}
	contentEnd := len(lines)
	if contentEnd > contentStart && strings.Trim(src[lines[contentEnd-1].start:lines[contentEnd-1].end], " \t>") == "$$" {
		contentEnd--
	}
	if contentEnd <= contentStart {
		return lines[min(contentStart, len(lines)-1)].start
	}
	target := min(contentStart+lineIdx, contentEnd-1)
	lr := lines[target]
	lineStart := lr.start + stripQuoteAndSpaces(src[lr.start:lr.end])
	return advanceRunesClamped(src, lineStart, lr.end, colRunes)
}

func mapRawCaretToSource(src string, start, end int, plain string, utf16Off int) int {
	lines := splitSourceLines(src, start, end)
	lineIdx, colRunes := lineAndColRunes(plain, utf16Off)
	lr := lines[min(lineIdx, len(lines)-1)]
	// In a quote or a list, its markers and indentation come first.
	if text := strings.Split(plain, "\n"); lineIdx < len(text) && strings.HasSuffix(src[lr.start:lr.end], text[lineIdx]) {
		lr.start = lr.end - len(text[lineIdx])
	}
	return advanceRunesClamped(src, lr.start, lr.end, colRunes)
}

func skipCalloutMarkerLine(src string, start, end int, plain string) int {
	if strings.HasPrefix(plain, "[!") {
		return start
	}
	raw := src[start:end]
	nl := strings.IndexByte(raw, '\n')
	if nl < 0 {
		return start
	}
	firstLine := strings.TrimSpace(strings.TrimLeft(raw[:nl], " \t>"))
	if strings.HasPrefix(firstLine, "[!") && strings.Contains(firstLine, "]") {
		return start + nl + 1
	}
	return start
}

func skipBlockPrefix(raw, kind string) int {
	i := 0
	for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
		i++
	}
	switch kind {
	case "heading":
		for i < len(raw) && raw[i] == '#' {
			i++
		}
		for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
			i++
		}
	case "quote", "callout":
		for i < len(raw) && (raw[i] == '>' || raw[i] == ' ' || raw[i] == '\t') {
			i++
		}
		if kind == "callout" && strings.HasPrefix(raw[i:], "[!") {
			if closeIdx := strings.IndexByte(raw[i:], ']'); closeIdx > 0 && !strings.ContainsRune(raw[i:i+closeIdx], '\n') {
				i += closeIdx + 1
				for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
					i++
				}
			}
		}
	case "bullet":
		if i < len(raw) && (raw[i] == '-' || raw[i] == '*' || raw[i] == '+') {
			i++
			for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
				i++
			}
		}
	case "numbered":
		j := i
		for j < len(raw) && raw[j] >= '0' && raw[j] <= '9' {
			j++
		}
		if j > i && j < len(raw) && (raw[j] == '.' || raw[j] == ')') {
			i = j + 1
			for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
				i++
			}
		}
	case "task":
		if i < len(raw) && (raw[i] == '-' || raw[i] == '*' || raw[i] == '+') {
			i++
			for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
				i++
			}
		}
		if i+3 <= len(raw) && raw[i] == '[' && raw[i+2] == ']' {
			i += 3
			for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
				i++
			}
		}
	case "footnote":
		if strings.HasPrefix(raw[i:], "[^") {
			if closeIdx := strings.Index(raw[i:], "]:"); closeIdx > 0 {
				i += closeIdx + 2
				for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
					i++
				}
			}
		}
	case "toggle":
		lower := strings.ToLower(raw[i:])
		if idx := strings.Index(lower, "<summary>"); idx >= 0 {
			i += idx + len("<summary>")
		}
	}
	return i
}

// mapInlineCaretToSource walks the rich plain text before the caret against
// raw Markdown inside [bStart, bEnd), skipping inline Markdown syntax wrappers
// so the resulting offset stays on the exact physical line and near the caret.
func mapInlineCaretToSource(src string, bStart, bEnd int, kind, plain string, plainOff int) int {
	if bStart >= bEnd || plainOff <= 0 {
		return bStart
	}
	if kind == "callout" {
		bStart = skipCalloutMarkerLine(src, bStart, bEnd, plain)
	}
	raw := src[bStart:bEnd]
	pos := skipBlockPrefix(raw, kind)
	for _, r := range plain[:min(plainOff, len(plain))] {
		if pos >= len(raw) {
			break
		}
		pos = afterInlineRune(raw, pos, kind, r)
	}
	return bStart + pos
}

// inlineUTF16AtSource uses the same Markdown walk in the opposite direction.
// A source offset inside markup stays beside the text that is actually rendered.
func inlineUTF16AtSource(raw, kind, plain string, sourceByte int) int {
	pos := skipBlockPrefix(raw, kind)
	units := 0
	for _, r := range plain {
		if pos >= sourceByte || pos >= len(raw) {
			break
		}
		pos = afterInlineRune(raw, pos, kind, r)
		if pos > sourceByte {
			break
		}
		units += utf16.RuneLen(r)
	}
	return units
}

func afterInlineRune(raw string, pos int, kind string, r rune) int {
	switch r {
	case '\u2028', '\n':
		// Both a physical newline and <br> can produce a rich line break.
		nl := strings.IndexByte(raw[pos:], '\n')
		if end := findInlineBR(raw, pos, nl); end >= 0 {
			return end
		}
		if nl >= 0 {
			pos += nl + 1
			for pos < len(raw) && (raw[pos] == ' ' || raw[pos] == '\t' || raw[pos] == '>' && (kind == "quote" || kind == "callout")) {
				pos++
			}
		}
		return pos
	case '\uFFFC':
		return skipInlineImageToken(raw, pos)
	}
	pos = skipTransparentInlineSyntax(raw, pos, r)
	if pos < len(raw) {
		if got, size := utf8.DecodeRuneInString(raw[pos:]); got == r {
			return pos + size
		}
		if next, ok := findNextMatchingRune(raw, pos, r); ok {
			return next
		}
	}
	return pos
}

func findInlineBR(raw string, pos, nl int) int {
	limit := len(raw)
	if nl >= 0 {
		limit = pos + nl
	}
	sub := raw[pos:limit]
	lower := strings.ToLower(sub)
	idx := strings.Index(lower, "<br")
	if idx < 0 {
		return -1
	}
	closeIdx := strings.IndexByte(sub[idx:], '>')
	if closeIdx < 0 {
		return -1
	}
	end := pos + idx + closeIdx + 1
	// Consume an immediately following line break when <br>\n acts as one break.
	if end < len(raw) && raw[end] == '\r' {
		end++
	}
	if end < len(raw) && raw[end] == '\n' {
		end++
	}
	return end
}

func skipInlineImageToken(raw string, pos int) int {
	sub := raw[pos:]
	if idx := strings.Index(sub, "!["); idx >= 0 && idx < 16 {
		if end := skipMarkdownLinkFrom(raw, pos+idx+1); end > pos {
			return end
		}
	}
	lower := strings.ToLower(sub)
	if idx := strings.Index(lower, "<img"); idx >= 0 && idx < 16 {
		if closeIdx := strings.IndexByte(sub[idx:], '>'); closeIdx >= 0 {
			return pos + idx + closeIdx + 1
		}
	}
	return pos
}

func skipMarkdownLinkFrom(raw string, openBracket int) int {
	if openBracket >= len(raw) || raw[openBracket] != '[' {
		return openBracket
	}
	closeBracket := strings.IndexByte(raw[openBracket+1:], ']')
	if closeBracket < 0 {
		return openBracket
	}
	after := openBracket + 1 + closeBracket + 1
	if after < len(raw) && raw[after] == '(' {
		return skipBalancedParen(raw, after)
	}
	return after
}

func skipBalancedParen(raw string, openParen int) int {
	depth := 0
	for i := openParen; i < len(raw); i++ {
		switch raw[i] {
		case '\\':
			i++
		case '\n':
			return openParen
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return openParen
}

func skipTransparentInlineSyntax(raw string, pos int, want rune) int {
	for pos < len(raw) {
		// Link destination: ](url)
		if strings.HasPrefix(raw[pos:], "](") {
			end := skipBalancedParen(raw, pos+1)
			if end > pos+1 {
				pos = end
				continue
			}
		}
		// Reference link tail: ][ref]
		if strings.HasPrefix(raw[pos:], "][") {
			if closeIdx := strings.IndexByte(raw[pos+2:], ']'); closeIdx >= 0 && !strings.ContainsRune(raw[pos+2:pos+2+closeIdx], '\n') {
				pos += 2 + closeIdx + 1
				continue
			}
		}
		// Inline HTML tag: <tag ...>
		if want != '<' && raw[pos] == '<' {
			if closeIdx := strings.IndexByte(raw[pos+1:], '>'); closeIdx >= 0 && closeIdx < 160 && !strings.ContainsRune(raw[pos+1:pos+1+closeIdx], '\n') {
				pos += 1 + closeIdx + 1
				continue
			}
		}
		// Backslash escape before punctuation.
		if raw[pos] == '\\' && pos+1 < len(raw) {
			if r, _ := utf8.DecodeRuneInString(raw[pos+1:]); r == want {
				pos++
				break
			}
		}
		break
	}
	return pos
}

func findNextMatchingRune(raw string, pos int, want rune) (int, bool) {
	const maxWindow = 64
	limit := min(len(raw), pos+maxWindow)
	for i := pos; i < limit; {
		if raw[i] == '\n' {
			// Allow a space in plain text to match a soft-wrapped newline boundary.
			if want == ' ' {
				return i + 1, true
			}
			return pos, false
		}
		skipped := skipTransparentInlineSyntax(raw, i, want)
		if skipped > i {
			i = skipped
			limit = min(len(raw), max(limit, i+maxWindow))
			continue
		}
		r, sz := utf8.DecodeRuneInString(raw[i:limit])
		if sz <= 0 {
			break
		}
		if r == want {
			return i + sz, true
		}
		// Stop scanning if we run into unrelated alphanumeric/CJK text rather than markup.
		if !isInlineMarkupRune(r) && !unicode.IsSpace(r) {
			// Allow skipping short HTML entity names (&amp;, &nbsp;, &#123;) after '&'.
			if i > pos && raw[pos] == '&' && r == ';' {
				i += sz
				continue
			}
			if i-pos > 12 {
				return pos, false
			}
		}
		i += sz
	}
	return pos, false
}

func isInlineMarkupRune(r rune) bool {
	switch r {
	case '*', '_', '~', '`', '=', '[', ']', '\\', '$', '^', '<', '>', '&', ';', '#':
		return true
	}
	return false
}

func utf16ToByteOffset(s string, u16 int) int {
	if u16 <= 0 {
		return 0
	}
	units := 0
	for i, r := range s {
		if units >= u16 {
			return i
		}
		if r >= 0x10000 {
			units += 2
		} else {
			units++
		}
	}
	return len(s)
}

func runeToByteOffset(s string, targetRune int) int {
	if targetRune <= 0 {
		return 0
	}
	seen := 0
	for i := range s {
		if seen == targetRune {
			return i
		}
		seen++
	}
	return len(s)
}

// blankLineByteOffsets returns the start byte offset in text of up to count
// explicit blank lines within text[from:to], after skipping skipNewlines
// preceding line breaks (for example, 2 for standard paragraph separators).
func blankLineByteOffsets(text string, from, to, skipNewlines, count int) []int {
	if count <= 0 {
		return nil
	}
	from = min(max(from, 0), len(text))
	to = min(max(to, from), len(text))
	offs := make([]int, 0, count)
	lineStart := from
	seen := 0
	for i := from; i < to; i++ {
		if text[i] == '\n' {
			seen++
			if seen > skipNewlines && len(offs) < count {
				offs = append(offs, lineStart)
			}
			lineStart = i + 1
		}
	}
	for len(offs) < count {
		offs = append(offs, min(lineStart, to))
	}
	return offs
}

// expandQuoteLineStart walks backward from childStart to the start of its line
// (bounded by quoteStart) when only spaces, tabs, and '>' quote markers sit
// before childStart on that line.
func expandQuoteLineStart(text string, quoteStart, childStart int) int {
	if childStart <= quoteStart || childStart > len(text) {
		return childStart
	}
	lineStart := childStart
	for lineStart > quoteStart && text[lineStart-1] != '\n' {
		lineStart--
	}
	for i := lineStart; i < childStart; i++ {
		if text[i] != ' ' && text[i] != '\t' && text[i] != '>' {
			return childStart
		}
	}
	return lineStart
}

// recordHTMLBlockSpans records source spans for blocks imported by
// tryImportHTMLBlocks, narrowing multi-block HTML and HTML tables to their
// inner lines and rows/cells when possible.
func recordHTMLBlockSpans(blockSpans map[*document.Block][2]int, hbs []*document.Block, text string, start, end int) {
	if len(hbs) == 0 {
		return
	}
	start = min(max(start, 0), len(text))
	end = min(max(end, start), len(text))
	if len(hbs) == 1 {
		blockSpans[hbs[0]] = [2]int{start, end}
		if hbs[0].Kind == "table" {
			recordHTMLTableSpans(blockSpans, hbs[0], text, start, end)
		}
		return
	}
	cursor := start
	for i, hb := range hbs {
		blkStart := cursor
		needle := firstLineNeedle(hb.Text())
		if needle != "" && cursor < end {
			if pos := strings.Index(text[cursor:end], needle); pos >= 0 {
				found := cursor + pos
				lineStart := found
				for lineStart > cursor && text[lineStart-1] != '\n' {
					lineStart--
				}
				blkStart = lineStart
				cursor = found + len(needle)
			}
		}
		if i > 0 {
			if prev, ok := blockSpans[hbs[i-1]]; ok && blkStart > prev[0] {
				blockSpans[hbs[i-1]] = [2]int{prev[0], blkStart}
			}
		}
		blockSpans[hb] = [2]int{blkStart, end}
		if hb.Kind == "table" {
			recordHTMLTableSpans(blockSpans, hb, text, blkStart, end)
		}
	}
}

func recordHTMLTableSpans(blockSpans map[*document.Block][2]int, tbl *document.Block, text string, start, end int) {
	if tbl == nil || start >= end {
		return
	}
	lower := strings.ToLower(text[start:end])
	rowPos := 0
	for _, tr := range tbl.Children {
		idx := strings.Index(lower[rowPos:], "<tr")
		if idx < 0 {
			break
		}
		rStart := rowPos + idx
		rClose := strings.Index(lower[rStart:], "</tr>")
		rEnd := len(lower)
		if rClose >= 0 {
			rEnd = rStart + rClose + len("</tr>")
		}
		blockSpans[tr] = [2]int{start + rStart, start + rEnd}
		cellPos := rStart
		for _, td := range tr.Children {
			tdIdx := strings.Index(lower[cellPos:rEnd], "<td")
			thIdx := strings.Index(lower[cellPos:rEnd], "<th")
			cIdx := -1
			switch {
			case tdIdx >= 0 && thIdx >= 0:
				cIdx = min(tdIdx, thIdx)
			case tdIdx >= 0:
				cIdx = tdIdx
			case thIdx >= 0:
				cIdx = thIdx
			}
			if cIdx < 0 {
				break
			}
			tagStart := cellPos + cIdx
			tagClose := strings.IndexByte(lower[tagStart:rEnd], '>')
			if tagClose < 0 {
				break
			}
			cStart := tagStart + tagClose + 1
			cEnd := rEnd
			if closeTD := strings.Index(lower[cStart:rEnd], "</t"); closeTD >= 0 {
				cEnd = cStart + closeTD
			}
			blockSpans[td] = [2]int{start + cStart, start + cEnd}
			cellPos = cEnd
		}
		rowPos = rEnd
	}
}

func firstLineNeedle(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if i := strings.IndexAny(s, "\r\n\u2028"); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	if len(s) > 48 {
		// Trim cleanly on a UTF-8 rune boundary.
		cut := 48
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut]
	}
	return s
}
