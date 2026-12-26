package editor

import (
	"slices"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui/markdown/parser"
)

type mdLineSpan struct {
	start int
	end   int
}

// parseMarkdownWithBracketMathGuard parses Markdown while keeping CommonMark
// backslash-escaped leading brackets ("\[...") that have no matching closing
// display-math delimiter ("\]") from being consumed as parser.MathBlock.
// It returns the AST, the exact text fed to the parser, and the sorted original
// byte offsets of any "\[" sequences rewritten to "&#91;".
func parseMarkdownWithBracketMathGuard(text string) (*parser.Document, string, []int) {
	parseText, edits := guardLiteralBracketEscapes(text)
	parsed := parser.New(arcmdMarkdownExtensions)
	parsed.Set(parseText)
	return parsed, parseText, edits
}

// mapBracketGuardOrigOffset translates a byte offset in parseText back to the
// original text before guardLiteralBracketEscapes rewrote each 2-byte "\["
// into a 5-byte "&#91;".
func mapBracketGuardOrigOffset(pos int, edits []int) int {
	if len(edits) == 0 || pos <= 0 {
		return pos
	}
	const delta = len("&#91;") - len(`\[`)
	shift := 0
	for _, orig := range edits {
		rewrittenStart := orig + shift
		if pos <= rewrittenStart {
			return pos - shift
		}
		if pos < rewrittenStart+len("&#91;") {
			return orig
		}
		shift += delta
	}
	return pos - shift
}

// guardLiteralBracketEscapes rewrites non-math leading "\[" sequences to "&#91;"
// so MyGo's ExtMath parser does not swallow literal CommonMark bracket escapes
// (such as "\[重要] 会议纪要" or "- [ ] \[] 同类任务") into MathBlock while
// preserving valid single-line and multi-line LaTeX "\[ ... \]" display math.
func guardLiteralBracketEscapes(text string) (string, []int) {
	if !strings.Contains(text, `\[`) {
		return text, nil
	}
	lines := splitMarkdownLineSpans(text)
	var edits []int

	inFence := false
	var fenceChar byte
	fenceLen := 0
	fenceQuoteDepth := 0

	inDollarMath := false
	dollarQuoteDepth := 0

	// Track active list nesting indentation so indented nested list items
	// (e.g. 4-space nested "- \[...]") are distinguished from indented code blocks.
	activeListCol := 0
	activeListQuoteDepth := 0

	for i := 0; i < len(lines); i++ {
		ln := lines[i]
		line := text[ln.start:ln.end]

		if inFence {
			qd, qOff := stripQuoteMarkers(line, fenceQuoteDepth)
			if qd < fenceQuoteDepth {
				inFence = false
			} else {
				if isBracketGuardClosingFence(line[qOff:], fenceChar, fenceLen) {
					inFence = false
					continue
				}
				continue
			}
		}

		if inDollarMath {
			qd, qOff := stripQuoteMarkers(line, dollarQuoteDepth)
			if qd < dollarQuoteDepth {
				inDollarMath = false
			} else {
				if hasClosingDollarMathLine(line[qOff:]) {
					inDollarMath = false
				}
				continue
			}
		}

		if strings.Trim(line, " \t") == "" {
			continue
		}

		// Check if line stays within the current list context or resets it.
		lineQD, lineQOff := stripQuoteMarkers(line, 0)
		if lineQD != activeListQuoteDepth {
			activeListCol = 0
			activeListQuoteDepth = lineQD
		} else if activeListCol > 0 && leadingVisualCols(line[lineQOff:]) < activeListCol {
			activeListCol = 0
		}

		contentStart, qd, listCol, inList, indentedCode := scanLineContainerPrefix(line, activeListQuoteDepth, activeListCol)
		if inList {
			activeListCol = listCol
			activeListQuoteDepth = qd
		} else if !indentedCode && contentStart < len(line) && qd == activeListQuoteDepth && leadingVisualCols(line[lineQOff:]) < activeListCol {
			activeListCol = 0
		}
		if indentedCode || contentStart >= len(line) {
			continue
		}

		rest := line[contentStart:]
		if ch, n := scanBracketGuardOpenFence(rest); n >= 3 {
			inFence = true
			fenceChar = ch
			fenceLen = n
			fenceQuoteDepth = qd
			continue
		}
		if strings.HasPrefix(rest, "$$") {
			if !strings.Contains(rest[2:], "$$") {
				inDollarMath = true
				dollarQuoteDepth = qd
			}
			continue
		}
		if !strings.HasPrefix(rest, `\[`) {
			continue
		}

		// Valid single-line LaTeX "\[ ... \]" (or inline math followed by prose,
		// which MyGo's mathStart already leaves as paragraph text).
		if indexUnescapedCloseBracket(rest[2:]) >= 0 {
			continue
		}

		// Look ahead for a matching closing "\]" within the same contiguous block.
		minContCol := 0
		if inList {
			minContCol = listCol
		} else if activeListCol > 0 && qd == activeListQuoteDepth {
			minContCol = activeListCol
		}
		if closeIdx := findBracketMathCloseLine(text, lines, i+1, qd, minContCol); closeIdx >= 0 {
			i = closeIdx
			continue
		}

		edits = append(edits, ln.start+contentStart)
	}

	if len(edits) == 0 {
		return text, nil
	}
	var out strings.Builder
	out.Grow(len(text) + len(edits)*(len("&#91;")-len(`\[`)))
	prev := 0
	for _, pos := range edits {
		out.WriteString(text[prev:pos])
		out.WriteString("&#91;")
		prev = pos + 2
	}
	out.WriteString(text[prev:])
	return out.String(), edits
}

func splitMarkdownLineSpans(text string) []mdLineSpan {
	var out []mdLineSpan
	for start := 0; start < len(text); {
		nl := strings.IndexByte(text[start:], '\n')
		var end, next int
		if nl < 0 {
			end = len(text)
			next = len(text)
		} else {
			end = start + nl
			next = end + 1
		}
		if end > start && text[end-1] == '\r' {
			end--
		}
		out = append(out, mdLineSpan{start: start, end: end})
		start = next
	}
	return out
}

func leadingVisualCols(s string) int {
	col := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ':
			col++
		case '\t':
			col += 4 - col%4
		default:
			return col
		}
	}
	return col
}

func stripQuoteMarkers(line string, maxDepth int) (depth, offset int) {
	pos, col := 0, 0
	for maxDepth == 0 || depth < maxDepth {
		i, c := pos, col
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			if line[i] == ' ' {
				c++
			} else {
				c += 4 - c%4
			}
			i++
		}
		if c-col >= 4 || i >= len(line) || line[i] != '>' {
			break
		}
		i++
		c++
		if i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			if line[i] == ' ' {
				i++
				c++
			} else {
				i++
				c += 4 - c%4
			}
		}
		depth++
		pos, col = i, c
	}
	return depth, pos
}

func scanLineContainerPrefix(line string, baseQuoteDepth, baseListCol int) (contentStart, quoteDepth, listCol int, inList, indentedCode bool) {
	pos, col := 0, 0
	baseCol := 0
	if baseQuoteDepth == 0 {
		baseCol = baseListCol
	}
	for {
		i, c := pos, col
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			if line[i] == ' ' {
				c++
			} else {
				c += 4 - c%4
			}
			i++
		}
		if i >= len(line) {
			return len(line), quoteDepth, listCol, inList, false
		}
		relIndent := c - col
		if col == 0 && baseCol > 0 && c <= baseCol+3 {
			relIndent = 0
		}
		if relIndent >= 4 {
			return i, quoteDepth, listCol, inList, true
		}
		if line[i] == '>' {
			quoteDepth++
			i++
			if i < len(line) && (line[i] == ' ' || line[i] == '\t') {
				i++
			}
			// Reset column accounting inside each blockquote level so list
			// indentation tracks columns relative to the enclosing quote.
			pos, col = i, 0
			inList, listCol = false, 0
			if quoteDepth == baseQuoteDepth {
				baseCol = baseListCol
			} else {
				baseCol = 0
			}
			continue
		}
		if nextPos, nextCol, ok := consumeListItemMarker(line, i, c); ok {
			inList = true
			listCol = nextCol
			baseCol = nextCol
			pos, col = nextPos, nextCol
			// Also consume an optional GFM task list marker ([ ] / [x] / [X]).
			if pos+3 < len(line) && line[pos] == '[' && line[pos+2] == ']' &&
				(line[pos+1] == ' ' || line[pos+1] == 'x' || line[pos+1] == 'X') &&
				(line[pos+3] == ' ' || line[pos+3] == '\t') {
				after := pos + 4
				for after < len(line) && (line[after] == ' ' || line[after] == '\t') {
					after++
				}
				if after < len(line) {
					pos += 4
					col += 4
				}
			}
			continue
		}
		return i, quoteDepth, listCol, inList, false
	}
}

func consumeListItemMarker(line string, start, startCol int) (nextPos, nextCol int, ok bool) {
	pos := start
	switch line[pos] {
	case '-', '*', '+':
		pos++
	default:
		if line[pos] < '0' || line[pos] > '9' {
			return 0, 0, false
		}
		digits := 0
		for pos < len(line) && line[pos] >= '0' && line[pos] <= '9' && digits < 9 {
			pos++
			digits++
		}
		if digits == 0 || pos >= len(line) || (line[pos] != '.' && line[pos] != ')') {
			return 0, 0, false
		}
		pos++
	}
	if pos < len(line) && line[pos] != ' ' && line[pos] != '\t' {
		return 0, 0, false
	}
	markerEnd := pos
	markerCol := startCol + (markerEnd - start)
	spPos, spCol := markerEnd, markerCol
	for spPos < len(line) && (line[spPos] == ' ' || line[spPos] == '\t') {
		if line[spPos] == ' ' {
			spCol++
		} else {
			spCol += 4 - spCol%4
		}
		spPos++
	}
	spaceCols := spCol - markerCol
	if spaceCols == 0 || spaceCols >= 5 || spPos >= len(line) {
		if markerEnd < len(line) && (line[markerEnd] == ' ' || line[markerEnd] == '\t') {
			if line[markerEnd] == ' ' {
				return markerEnd + 1, markerCol + 1, true
			}
			return markerEnd + 1, markerCol + (4 - markerCol%4), true
		}
		return markerEnd, markerCol + 1, true
	}
	return spPos, spCol, true
}

func scanBracketGuardOpenFence(s string) (byte, int) {
	if len(s) < 3 || (s[0] != '`' && s[0] != '~') {
		return 0, 0
	}
	ch := s[0]
	n := 0
	for n < len(s) && s[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0
	}
	if ch == '`' && strings.IndexByte(s[n:], '`') >= 0 {
		return 0, 0
	}
	return ch, n
}

func isBracketGuardClosingFence(s string, ch byte, minLen int) bool {
	i := 0
	for i < len(s) && i < 3 && s[i] == ' ' {
		i++
	}
	n := 0
	for i+n < len(s) && s[i+n] == ch {
		n++
	}
	return n >= minLen && strings.Trim(s[i+n:], " \t") == ""
}

func hasClosingDollarMathLine(s string) bool {
	j := strings.LastIndex(s, "$$")
	return j >= 0 && strings.Trim(s[j+2:], " \t") == ""
}

func indexUnescapedCloseBracket(s string) int {
	for i := 0; i+1 < len(s); i++ {
		if s[i] == '\\' && s[i+1] == ']' {
			bs := 1
			for k := i - 1; k >= 0 && s[k] == '\\'; k-- {
				bs++
			}
			if bs%2 == 1 {
				return i
			}
		}
	}
	return -1
}

func endsWithUnescapedCloseBracket(s string) bool {
	trimmed := strings.TrimRight(s, " \t")
	if len(trimmed) < 2 || trimmed[len(trimmed)-1] != ']' || trimmed[len(trimmed)-2] != '\\' {
		return false
	}
	bs := 0
	for k := len(trimmed) - 2; k >= 0 && trimmed[k] == '\\'; k-- {
		bs++
	}
	return bs%2 == 1
}

// findBracketMathCloseLine returns the index of the line that closes a "\["
// display-math opener, or -1 when there is none. The search deliberately
// stops at the first blank line even though MyGo's parser.MathBlock accepts
// blank lines inside a math block: an unclosed literal "\[" in one paragraph
// must never pair with a "\]" several paragraphs later and swallow the prose
// in between. Bracket math that needs blank lines inside is rare, and when it
// is not recognized here it still round-trips as literal text.
func findBracketMathCloseLine(text string, lines []mdLineSpan, startIdx, quoteDepth, minContCol int) int {
	for j := startIdx; j < len(lines); j++ {
		line := text[lines[j].start:lines[j].end]
		qd, qOff := stripQuoteMarkers(line, quoteDepth)
		if qd < quoteDepth {
			return -1
		}
		rem := line[qOff:]
		if strings.Trim(rem, " \t") == "" {
			return -1
		}
		if minContCol > 0 && leadingVisualCols(rem) < minContCol {
			return -1
		}
		trimmed := strings.TrimLeft(rem, " \t")
		if _, n := scanBracketGuardOpenFence(trimmed); n >= 3 {
			return -1
		}
		if strings.HasPrefix(trimmed, `\[`) || strings.HasPrefix(trimmed, "$$") {
			return -1
		}
		if endsWithUnescapedCloseBracket(rem) {
			return j
		}
	}
	return -1
}

// quoteStartsWithRawAlert reports whether quote block index begins with an
// unescaped "[!" marker in parseText (not a literal escaped "\[!..." / "&#91;!...").
func quoteStartsWithRawAlert(parseText string, parsed *parser.Document, quoteIndex int) bool {
	for childIdx := range parsed.Children(quoteIndex) {
		child := parsed.Block(childIdx)
		if child.Kind != parser.Paragraph {
			return false
		}
		return child.Start >= 0 && child.Start+2 <= len(parseText) && parseText[child.Start:child.Start+2] == "[!"
	}
	return false
}

// escapeLeadingBlockSyntax escapes leading Markdown block markers on each line
// of a prose block's exported inline Markdown so reloading the file preserves
// literal text instead of turning it into nested lists, quotes, headings,
// thematic/setext rules, indented code blocks, or display math. When
// firstLineIsContinuation is true (as for callout bodies following "> [!NOTE]"),
// line 0 is also guarded against setext heading underlines ("===" / "--").
//
// literalTildes gives, for each output line, how many leading "~" come from
// literal text rather than strikethrough delimiters (see
// leadingLiteralTildes); nil means unknown, and every leading tilde is then
// treated as literal.
func escapeLeadingBlockSyntax(inline string, firstLineIsContinuation bool, literalTildes []int) string {
	if inline == "" {
		return ""
	}
	// Callouts (firstLineIsContinuation == true) also preserve 1-3 leading
	// spaces/tabs on their body lines so intentional leading indentation survives
	// alert parsing alongside 4+-column whitespace.
	preserveAnyLeadingWS := firstLineIsContinuation
	if !strings.ContainsRune(inline, '\n') {
		return escapeLeadingBlockLine(inline, firstLineIsContinuation, preserveAnyLeadingWS, literalTildesAt(literalTildes, 0))
	}
	lines := strings.Split(inline, "\n")
	if literalTildes != nil && len(literalTildes) != len(lines) {
		// Something other than prose line breaks (an inline comment, say)
		// split the output, so the per-line counts no longer line up.
		literalTildes = nil
	}
	changed := false
	for i, line := range lines {
		escaped := escapeLeadingBlockLine(line, firstLineIsContinuation || i > 0, preserveAnyLeadingWS, literalTildesAt(literalTildes, i))
		if escaped != line {
			lines[i] = escaped
			changed = true
		}
	}
	if !changed {
		return inline
	}
	return strings.Join(lines, "\n")
}

func literalTildesAt(counts []int, i int) int {
	if counts == nil || i >= len(counts) {
		return -1
	}
	return counts[i]
}

// leadingLiteralTildes counts, for each prose line of runs (split on U+2028
// and "\n", as the Markdown exporter splits them), the "~" characters that
// open the line after its leading spaces and tabs. Those characters are
// literal text; any further tildes the exporter puts at the start of the line
// are the "~~" that opens a strikethrough, because canUseMarkdownDelim never
// lets strikethrough content itself begin with "~".
func leadingLiteralTildes(runs []document.Run) []int {
	counts := []int{0}
	atStart, inIndent := true, true
	for _, r := range runs {
		if r.IsImage() {
			atStart = false
			continue
		}
		for _, ch := range r.Text {
			switch {
			case ch == '\u2028' || ch == '\n':
				counts = append(counts, 0)
				atStart, inIndent = true, true
			case !atStart:
			case inIndent && (ch == ' ' || ch == '\t'):
			case ch == '~' && !r.Style.Code:
				inIndent = false
				counts[len(counts)-1]++
			default:
				atStart = false
			}
		}
	}
	return counts
}

// escapeLeadingTildeFence keeps a line that starts with three or more "~" from
// opening a fenced code block. Only the literal tildes are escaped, each on
// its own, so a later "~~" stays a strikethrough delimiter and a literal "~~~"
// cannot turn into "~" followed by "~~...~~" strikethrough. literal < 0 means
// the split between text and delimiters is unknown.
func escapeLeadingTildeFence(rest string, literal int) string {
	n := 0
	for n < len(rest) && rest[n] == '~' {
		n++
	}
	if n < 3 {
		return rest
	}
	if literal < 0 || literal > n {
		literal = n
	}
	if literal == 0 {
		// The run is entirely a "~~" strikethrough opener followed by "~"
		// content, which the exporter never produces; leave it untouched
		// rather than break the delimiter.
		return rest
	}
	return strings.Repeat(`\~`, literal) + rest[literal:]
}

func escapeLeadingBlockLine(line string, continuation, preserveAnyLeadingWS bool, literalTildes int) string {
	if line == "" {
		return ""
	}
	ws, col := 0, 0
	for ws < len(line) && (line[ws] == ' ' || line[ws] == '\t') {
		if line[ws] == ' ' {
			col++
		} else {
			col += 4 - col%4
		}
		ws++
	}
	if ws == len(line) {
		return line
	}
	rest := line[ws:]
	// Entity-escape the first leading space or tab when preserving any leading
	// whitespace (callouts) or when 4+ columns would trigger an indented code
	// block. Starting with '&' also neutralizes leading block prefixes, while
	// inline ~~~ / $$ still need their own guards.
	if ws > 0 && (preserveAnyLeadingWS || col >= 4) {
		prefix := "&#32;" + line[1:ws]
		if line[0] == '\t' {
			prefix = "&#9;" + line[1:ws]
		}
		switch {
		case strings.HasPrefix(rest, "~~~"):
			return prefix + escapeLeadingTildeFence(rest, literalTildes)
		case strings.HasPrefix(rest, "$$"):
			return prefix + `\$\$` + rest[2:]
		default:
			return prefix + rest
		}
	}
	if continuation && strings.ContainsAny(rest, "|:") && strings.Contains(rest, "-") && strings.Trim(rest, "|:- \t") == "" {
		return line[:ws] + `\` + rest // or it makes a table of the line above and of those below
	}
	switch rest[0] {
	case '>':
		return line[:ws] + `\` + rest
	case '#':
		n := 0
		for n < len(rest) && n < 7 && rest[n] == '#' {
			n++
		}
		if n >= 1 && n <= 6 && (n == len(rest) || rest[n] == ' ' || rest[n] == '\t') {
			return line[:ws] + `\` + rest
		}
	case '+':
		if len(rest) == 1 || rest[1] == ' ' || rest[1] == '\t' {
			return line[:ws] + `\` + rest
		}
	case '-':
		if len(rest) == 1 || rest[1] == ' ' || rest[1] == '\t' ||
			isDashThematicBreakLine(rest) ||
			(continuation && isSetextUnderlineLine(rest, '-')) {
			return line[:ws] + `\` + rest
		}
	case '=':
		if continuation && isSetextUnderlineLine(rest, '=') {
			return line[:ws] + `\` + rest
		}
	case '~':
		if strings.HasPrefix(rest, "~~~") {
			return line[:ws] + escapeLeadingTildeFence(rest, literalTildes)
		}
	case '$':
		// Escape both dollars: "\$$" would leave the second "$" free to pair
		// with a later "$" on the line as inline math ("$$100 and $200$").
		if strings.HasPrefix(rest, "$$") {
			return line[:ws] + `\$\$` + rest[2:]
		}
	case '[':
		if isFootnoteDefPrefix(rest) {
			return line[:ws] + "&#91;" + rest[1:]
		}
	default:
		if rest[0] >= '0' && rest[0] <= '9' {
			d := 0
			for d < len(rest) && d < 9 && rest[d] >= '0' && rest[d] <= '9' {
				d++
			}
			if d >= 1 && d < len(rest) && (rest[d] == '.' || rest[d] == ')') &&
				(d+1 == len(rest) || rest[d+1] == ' ' || rest[d+1] == '\t') {
				return line[:ws+d] + `\` + line[ws+d:]
			}
		}
	}
	return line
}

// escapeLeadingHeadingWhitespace entity-escapes the first leading space or tab
// of an ATX heading's inline content so CommonMark's ATX heading parser does
// not strip intentional leading whitespace after "# ".
func escapeLeadingHeadingWhitespace(inline string) string {
	if inline == "" {
		return ""
	}
	ws := 0
	for ws < len(inline) && (inline[ws] == ' ' || inline[ws] == '\t') {
		ws++
	}
	if ws == 0 || ws == len(inline) {
		return inline
	}
	if inline[0] == '\t' {
		return "&#9;" + inline[1:]
	}
	return "&#32;" + inline[1:]
}

// needsFalseBracketMathRescue reports whether MyGo produced any inline
// backslash-delimited parser.Math node ("\[...\]" or "\(...\)") in this block.
func needsFalseBracketMathRescue(in []parser.Inline, inSrc string) bool {
	if inSrc == "" {
		return false
	}
	for _, node := range in {
		if node.Kind != parser.Math {
			continue
		}
		if node.Start < 0 || node.End > len(inSrc) || node.End-node.Start < 4 {
			continue
		}
		if inSrc[node.Start] == '\\' && (inSrc[node.Start+1] == '[' || inSrc[node.Start+1] == '(') {
			return true
		}
	}
	return false
}

// findInlineBracketMathClose returns the byte offset k (> 0) of a genuine
// unescaped closing delimiter ("\]" for '[' or "\)" for '(') in body, or -1 if
// none exists. It skips escaped backslash pairs ("\\]"), nested openers
// ("\[" / "\("), code spans, HTML comments/tags, link destinations, and dollar
// math spans so MyGo's naive strings.Index scan cannot swallow literal text.
func findInlineBracketMathClose(body string, open byte) int {
	closeCh := byte(']')
	if open == '(' {
		closeCh = ')'
	}
	for j := 0; j < len(body); {
		switch body[j] {
		case '\\':
			if j+1 >= len(body) {
				return -1
			}
			next := body[j+1]
			if next == '\\' {
				j += 2
				continue
			}
			if next == closeCh {
				if j > 0 {
					return j
				}
				return -1
			}
			if next == open {
				// Inline \[...\] / \(...\) math does not nest; a second unescaped
				// opener means the first was a literal escaped bracket/paren.
				return -1
			}
			j += 2
		case '`':
			if end, closed := scanMarkdownBackticks(body, j); closed {
				j = end
				continue
			}
			j++
		case '<':
			if end, ok := scanBracketMathHTMLSpan(body, j); ok {
				j = end
				continue
			}
			j++
		case ']':
			if end, ok := scanMarkdownLinkDest(body, j); ok {
				j = end
				continue
			}
			j++
		case '$':
			if strings.HasPrefix(body[j:], "$$") {
				if k := strings.Index(body[j+2:], "$$"); k >= 0 && strings.Trim(body[j+2:j+2+k], " \t\n") != "" {
					j = j + 2 + k + 2
					continue
				}
			} else if z, ok := scanMarkdownInlineDollar(body, j); ok {
				j = z + 1
				continue
			}
			j++
		default:
			j++
		}
	}
	return -1
}

// scanBracketMathHTMLSpan skips HTML comments ("<!--...-->"), autolinks, and
// well-formed HTML tags without mistaking TeX inequalities like "\[a<b\] and x>y"
// for an HTML tag.
func scanBracketMathHTMLSpan(s string, start int) (int, bool) {
	if start+2 >= len(s) || s[start] != '<' {
		return 0, false
	}
	if strings.HasPrefix(s[start:], "<!--") {
		if end := strings.Index(s[start+4:], "-->"); end >= 0 {
			return start + 4 + end + 3, true
		}
		return 0, false
	}
	j := start + 1
	closing := false
	if s[j] == '/' {
		closing = true
		j++
	}
	if j >= len(s) || !((s[j] >= 'a' && s[j] <= 'z') || (s[j] >= 'A' && s[j] <= 'Z')) {
		return 0, false
	}
	nameStart := j
	for j < len(s) && ((s[j] >= 'a' && s[j] <= 'z') || (s[j] >= 'A' && s[j] <= 'Z') || (s[j] >= '0' && s[j] <= '9') || s[j] == '-') {
		j++
	}
	if !closing && j < len(s) && (s[j] == ':' || s[j] == '@' || s[j] == '.') {
		hasColonOrAt := s[j] == ':' || s[j] == '@'
		for k := j + 1; k < len(s); k++ {
			ch := s[k]
			if ch == '>' {
				if hasColonOrAt && k > nameStart+1 {
					return k + 1, true
				}
				return 0, false
			}
			if ch == ' ' || ch == '\t' || ch == '\n' || ch == '<' {
				return 0, false
			}
			if ch == ':' || ch == '@' {
				hasColonOrAt = true
			}
		}
		return 0, false
	}
	if j >= len(s) || (s[j] != '>' && s[j] != '/' && s[j] != ' ' && s[j] != '\t') {
		return 0, false
	}
	var quote byte
	for ; j < len(s); j++ {
		ch := s[j]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
		case '>':
			return j + 1, true
		case '<', '\\', '\n':
			return 0, false
		}
	}
	return 0, false
}

// rewriteFalseBracketMath rewrites inline "\[" / "\(" openers in raw to
// "&#91;" / "&#40;" when they have no valid unescaped closing "\]" / "\)"
// delimiter, preventing MyGo's ExtMath parser from turning literal escapes
// such as "\\\[a\\]" into inline math.
func rewriteFalseBracketMath(raw string) (string, bool) {
	if !strings.Contains(raw, `\[`) && !strings.Contains(raw, `\(`) {
		return raw, false
	}
	var out strings.Builder
	changed := false
	last := 0
	for i := 0; i < len(raw); {
		switch raw[i] {
		case '\\':
			if i+1 >= len(raw) {
				i++
				continue
			}
			next := raw[i+1]
			if next == '[' || next == '(' {
				if k := findInlineBracketMathClose(raw[i+2:], next); k > 0 {
					i = i + 2 + k + 2
					continue
				}
				if !changed {
					out.Grow(len(raw) + 16)
					changed = true
				}
				out.WriteString(raw[last:i])
				if next == '[' {
					out.WriteString("&#91;")
				} else {
					out.WriteString("&#40;")
				}
				i += 2
				last = i
				continue
			}
			if isMarkdownASCIIPunct(next) {
				i += 2
				continue
			}
			i++
		case '`':
			end, _ := scanMarkdownBackticks(raw, i)
			i = end
		case '<':
			if end, ok := scanMarkdownAngleSpan(raw, i); ok {
				i = end
				continue
			}
			i++
		case ']':
			if end, ok := scanMarkdownLinkDest(raw, i); ok {
				i = end
				continue
			}
			i++
		case 'h', 'w':
			if end, ok := scanMarkdownBareURL(raw, i); ok {
				i = end
				continue
			}
			i++
		case '$':
			if strings.HasPrefix(raw[i:], "$$") {
				if k := strings.Index(raw[i+2:], "$$"); k >= 0 && strings.Trim(raw[i+2:i+2+k], " \t\n") != "" {
					i = i + 2 + k + 2
					continue
				}
			} else if z, ok := scanMarkdownInlineDollar(raw, i); ok {
				i = z + 1
				continue
			}
			i++
		default:
			i++
		}
	}
	if !changed {
		return raw, false
	}
	out.WriteString(raw[last:])
	return out.String(), true
}

// spliceRescuedBracketMath reparses individual false parser.Math nodes when
// whole-block reparsing cannot be used (for example, when the block also
// contains a document-level reference link whose definition is outside raw).
func spliceRescuedBracketMath(in []parser.Inline, inSrc string) ([]parser.Inline, bool) {
	if len(in) == 0 || inSrc == "" {
		return nil, false
	}
	type origRef struct {
		newIdx   int
		origNext int
	}
	oldToNew := make([]int, len(in)+1)
	out := make([]parser.Inline, 0, len(in))
	refs := make([]origRef, 0, len(in))
	splicedAny := false

	for i, node := range in {
		oldToNew[i] = len(out)
		if node.Kind == parser.Math && node.Next == i+1 &&
			node.Start >= 0 && node.End <= len(inSrc) && node.End-node.Start >= 4 &&
			inSrc[node.Start] == '\\' && (inSrc[node.Start+1] == '[' || inSrc[node.Start+1] == '(') {
			frag := inSrc[node.Start:node.End]
			if fixedFrag, changed := rewriteFalseBracketMath(frag); changed {
				if subIn, _, ok := reparseBlockInlineSource(fixedFrag, nil); ok && len(subIn) > 0 {
					base := len(out)
					for _, sn := range subIn {
						sn.Next += base
						sn.Start = -1
						sn.End = -1
						out = append(out, sn)
					}
					splicedAny = true
					continue
				}
			}
		}
		refs = append(refs, origRef{newIdx: len(out), origNext: node.Next})
		out = append(out, node)
	}
	if !splicedAny {
		return nil, false
	}
	oldToNew[len(in)] = len(out)
	for _, ref := range refs {
		if ref.origNext >= 0 && ref.origNext < len(oldToNew) {
			out[ref.newIdx].Next = oldToNew[ref.origNext]
		}
	}
	return slices.Clip(out), true
}

func isDashThematicBreakLine(s string) bool {
	count := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '-':
			count++
		case ' ', '\t':
		default:
			return false
		}
	}
	return count >= 3
}

func isSetextUnderlineLine(s string, ch byte) bool {
	i := 0
	for i < len(s) && s[i] == ch {
		i++
	}
	return i > 0 && strings.Trim(s[i:], " \t") == ""
}

func isFootnoteDefPrefix(s string) bool {
	if !strings.HasPrefix(s, "[^") {
		return false
	}
	closeIdx := strings.IndexByte(s[2:], ']')
	if closeIdx <= 0 || 2+closeIdx+1 >= len(s) || s[2+closeIdx+1] != ':' {
		return false
	}
	label := s[2 : 2+closeIdx]
	return !strings.ContainsAny(label, " \t\r\n[")
}
