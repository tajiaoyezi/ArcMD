package editor

import (
	"html"
	"strings"
	"unicode"

	"github.com/Ciao1019/ArcMD/internal/document"
)

// ExtractMarkdownWithLinks reports link destinations and label byte offsets in
// the returned text to visit, when supplied. It extracts searchable plain text, the frontmatter
// page icon, and non-prose code/math byte intervals in a single linear pass
// without constructing a Markdown AST or rich document tree.
func ExtractMarkdownWithLinks(source string, visit func(start, end int, href string)) (text, icon string, codeSpans [][2]int) {
	body := source
	if strings.HasPrefix(body, "\xef\xbb\xbf") {
		body = body[3:]
	}
	if strings.HasPrefix(body, "---\n") || strings.HasPrefix(body, "---\r\n") {
		body, icon = stripFrontmatterForSearch(body)
	}
	if body == "" {
		return "", icon, nil
	}

	var out strings.Builder
	out.Grow(min(len(body), 64<<10))
	var lineBuf strings.Builder
	var lineSpans [][2]int
	var links []inlineLink

	inFence := false
	var fenceChar byte
	fenceLen := 0
	fenceQuoteDepth := 0
	fenceSpanStart := -1

	inMath := false
	mathQuoteDepth := 0
	mathSpanStart := -1

	inPre := false
	preSpanStart := -1

	inComment := false
	skipTag := "" // "script" or "style"

	writeLine := func(s string) (start, end int, wrote bool) {
		if s == "" {
			return 0, 0, false
		}
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		start = out.Len()
		out.WriteString(s)
		return start, out.Len(), true
	}

	flushOpenSpan := func(spanStart *int) {
		if *spanStart >= 0 {
			codeSpans = appendCodeSpan(codeSpans, *spanStart, out.Len())
			*spanStart = -1
		}
	}

	emitProse := func(trimmed string) {
		if trimmed == "" || isMarkdownRuleLine(trimmed) || isTableSeparatorLine(trimmed) {
			return
		}
		// Strip ATX heading prefix ("# Heading" — never touches "#tag").
		trimmed = stripHeadingPrefix(trimmed)
		// Strip list and task markers ("- ", "* ", "+ ", "1. ", "- [x] ").
		trimmed = stripListPrefix(trimmed)
		if trimmed == "" {
			return
		}
		lineBuf.Reset()
		lineSpans = lineSpans[:0]
		links = links[:0]
		var collect *[]inlineLink
		if visit != nil {
			collect = &links
		}
		cleanInlineMarkdown(&lineBuf, trimmed, &lineSpans, collect)
		raw := lineBuf.String()
		cleaned := strings.TrimSpace(raw)
		if cleaned == "" {
			return
		}
		base, _, wrote := writeLine(cleaned)
		if !wrote || len(lineSpans)+len(links) == 0 {
			return
		}
		leadTrim := len(raw) - len(strings.TrimLeftFunc(raw, unicode.IsSpace))
		for _, l := range links {
			a, z := max(0, l.start-leadTrim), min(len(cleaned), l.end-leadTrim)
			if a < z {
				visit(base+a, base+z, l.href)
			}
		}
		for _, sp := range lineSpans {
			a := max(0, sp[0]-leadTrim)
			z := min(len(cleaned), sp[1]-leadTrim)
			if a < z {
				codeSpans = appendCodeSpan(codeSpans, base+a, base+z)
			}
		}
	}

	rest := body
	for len(rest) > 0 {
		var rawLine string
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rawLine = rest[:nl]
			rest = rest[nl+1:]
		} else {
			rawLine = rest
			rest = ""
		}
		rawLine = strings.TrimSuffix(rawLine, "\r")

		if inFence {
			contentLine := rawLine
			if fenceQuoteDepth > 0 {
				var gotDepth int
				gotDepth, contentLine = stripUpToQuotes(rawLine, fenceQuoteDepth)
				if gotDepth < fenceQuoteDepth {
					flushOpenSpan(&fenceSpanStart)
					inFence = false
					goto normalLine
				}
			}
			if isExtractClosingFence(contentLine, fenceChar, fenceLen) {
				flushOpenSpan(&fenceSpanStart)
				inFence = false
				continue
			}
			if start, _, wrote := writeLine(contentLine); wrote && fenceSpanStart < 0 {
				fenceSpanStart = start
			}
			continue
		}

		if inMath {
			contentLine := rawLine
			if mathQuoteDepth > 0 {
				var gotDepth int
				gotDepth, contentLine = stripUpToQuotes(rawLine, mathQuoteDepth)
				if gotDepth < mathQuoteDepth {
					flushOpenSpan(&mathSpanStart)
					inMath = false
					goto normalLine
				}
			}
			if strings.TrimSpace(contentLine) == "$$" {
				flushOpenSpan(&mathSpanStart)
				inMath = false
				continue
			}
			if start, _, wrote := writeLine(contentLine); wrote && mathSpanStart < 0 {
				mathSpanStart = start
			}
			continue
		}

		if inPre {
			if closeIdx, closeEnd, ok := findClosingExtractTag(rawLine, "pre"); ok {
				beforeClose := strings.TrimSpace(rawLine[:closeIdx])
				if beforeClose != "" {
					if start, _, wrote := writeLine(beforeClose); wrote && preSpanStart < 0 {
						preSpanStart = start
					}
				}
				flushOpenSpan(&preSpanStart)
				inPre = false
				afterClose := strings.TrimSpace(rawLine[closeEnd:])
				if afterClose != "" {
					emitProse(afterClose)
				}
				continue
			}
			if start, _, wrote := writeLine(rawLine); wrote && preSpanStart < 0 {
				preSpanStart = start
			}
			continue
		}

	normalLine:
		// Strip multi-line or inline HTML comments before interpreting syntax.
		line := rawLine
		if inComment || strings.Contains(line, "<!--") {
			if !inComment && skipTag == "" && !strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "\t") {
				if title, _, ok := document.LegacyChapterHeading(line); ok {
					writeLine(title)
					continue
				}
			}
			line, inComment = stripHTMLCommentsLine(line, inComment)
		}
		if skipTag != "" {
			if idx := indexCaseInsensitive(line, "</"+skipTag+">"); idx >= 0 {
				line = line[idx+len(skipTag)+3:]
				skipTag = ""
			} else {
				continue
			}
		}

		qDepth, afterQuotes := stripBlockquotePrefix(line)
		if ch, n, ok := isExtractOpeningFence(afterQuotes); ok {
			inFence = true
			fenceChar = ch
			fenceLen = n
			fenceQuoteDepth = qDepth
			fenceSpanStart = -1
			continue
		}

		trimmed := strings.TrimSpace(afterQuotes)
		if trimmed == "" {
			continue
		}
		if trimmed == "$$" {
			inMath = true
			mathQuoteDepth = qDepth
			mathSpanStart = -1
			continue
		}
		if len(trimmed) >= 4 && strings.HasPrefix(trimmed, "$$") && strings.HasSuffix(trimmed, "$$") {
			inner := strings.TrimSpace(trimmed[2 : len(trimmed)-2])
			if start, end, wrote := writeLine(inner); wrote {
				codeSpans = appendCodeSpan(codeSpans, start, end)
			}
			continue
		}

		// Check <style> / <script> blocks.
		if tag, after, opened := opensSkipTag(trimmed); opened {
			if endIdx := indexCaseInsensitive(after, "</"+tag+">"); endIdx >= 0 {
				trimmed = strings.TrimSpace(after[endIdx+len(tag)+3:])
				if trimmed == "" {
					continue
				}
			} else {
				skipTag = tag
				continue
			}
		}

		// Check multi-line <pre> block without closing </pre> on the same line.
		if preIdx, preAfter, opened := opensExtractPreTag(trimmed); opened {
			if _, _, closed := findClosingExtractTag(trimmed[preAfter:], "pre"); !closed {
				prefix := strings.TrimSpace(trimmed[:preIdx])
				if prefix != "" {
					emitProse(prefix)
				}
				inPre = true
				preSpanStart = -1
				afterOpen := strings.TrimSpace(trimmed[preAfter:])
				if afterOpen != "" {
					if start, _, wrote := writeLine(afterOpen); wrote {
						preSpanStart = start
					}
				}
				continue
			}
		}

		// Strip GitHub alert markers (> [!NOTE]).
		if qDepth > 0 && strings.HasPrefix(trimmed, "[!") {
			if end := strings.IndexByte(trimmed, ']'); end > 2 && !strings.ContainsAny(trimmed[:end], " \t") {
				trimmed = strings.TrimSpace(trimmed[end+1:])
			}
		}
		emitProse(trimmed)
	}

	if inFence {
		flushOpenSpan(&fenceSpanStart)
	}
	if inMath {
		flushOpenSpan(&mathSpanStart)
	}
	if inPre {
		flushOpenSpan(&preSpanStart)
	}
	return out.String(), icon, codeSpans
}

func appendCodeSpan(spans [][2]int, start, end int) [][2]int {
	if end <= start {
		return spans
	}
	if n := len(spans); n > 0 && start <= spans[n-1][1] {
		if end > spans[n-1][1] {
			spans[n-1][1] = end
		}
		return spans
	}
	return append(spans, [2]int{start, end})
}

func stripBlockquotePrefix(line string) (int, string) {
	depth := 0
	s := line
	for {
		i := 0
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i < len(s) && s[i] == '>' {
			depth++
			s = s[i+1:]
			continue
		}
		return depth, s
	}
}

func stripUpToQuotes(line string, maxDepth int) (int, string) {
	depth := 0
	s := line
	for depth < maxDepth {
		i := 0
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i < len(s) && s[i] == '>' {
			depth++
			s = s[i+1:]
			continue
		}
		break
	}
	return depth, s
}

func stripFrontmatterForSearch(source string) (body, icon string) {
	nl := strings.IndexByte(source, '\n')
	if nl < 0 {
		return source, ""
	}
	pos := nl + 1
	for pos < len(source) {
		nextNL := strings.IndexByte(source[pos:], '\n')
		var line string
		var nextPos int
		if nextNL >= 0 {
			line = source[pos : pos+nextNL]
			nextPos = pos + nextNL + 1
		} else {
			line = source[pos:]
			nextPos = len(source)
		}
		line = strings.TrimSuffix(line, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" || trimmed == "..." {
			body = source[nextPos:]
			if strings.HasPrefix(body, "\r\n") {
				body = body[2:]
			} else if strings.HasPrefix(body, "\n") {
				body = body[1:]
			}
			return body, icon
		}
		if icon == "" && len(line) > 0 && line[0] != ' ' && line[0] != '\t' {
			if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "icon" {
				val := unquoteYAMLScalar(strings.TrimSpace(v))
				if val != "" && len(val) <= 32 && !strings.ContainsAny(val, "\n\r") {
					icon = val
				}
			}
		}
		pos = nextPos
	}
	return source, ""
}

func isExtractOpeningFence(line string) (byte, int, bool) {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) || (line[i] != '`' && line[i] != '~') {
		return 0, 0, false
	}
	ch := line[i]
	j := i
	for j < len(line) && line[j] == ch {
		j++
	}
	n := j - i
	if n < 3 {
		return 0, 0, false
	}
	if ch == '`' && strings.IndexByte(line[j:], '`') >= 0 {
		return 0, 0, false
	}
	return ch, n, true
}

func isExtractClosingFence(line string, ch byte, minLen int) bool {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	j := i
	for j < len(line) && line[j] == ch {
		j++
	}
	if j-i < minLen {
		return false
	}
	return strings.TrimSpace(line[j:]) == ""
}

func opensExtractPreTag(trimmed string) (idx, afterGT int, ok bool) {
	for i := 0; i <= len(trimmed)-4; i++ {
		if trimmed[i] != '<' {
			continue
		}
		if len(trimmed) >= i+4 && strings.EqualFold(trimmed[i+1:i+4], "pre") {
			if i+4 < len(trimmed) {
				next := trimmed[i+4]
				if next != '>' && next != ' ' && next != '\t' {
					continue
				}
			}
			if gt := strings.IndexByte(trimmed[i+4:], '>'); gt >= 0 {
				end := i + 4 + gt + 1
				if trimmed[end-2] == '/' {
					continue
				}
				return i, end, true
			}
		}
	}
	return 0, 0, false
}

func findClosingExtractTag(s, tag string) (start, end int, ok bool) {
	prefix := "</" + tag
	for i := 0; i <= len(s)-len(prefix)-1; i++ {
		if s[i] != '<' || s[i+1] != '/' {
			continue
		}
		if strings.EqualFold(s[i:i+len(prefix)], prefix) {
			j := i + len(prefix)
			for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
				j++
			}
			if j < len(s) && s[j] == '>' {
				return i, j + 1, true
			}
		}
	}
	return 0, 0, false
}

func stripHTMLCommentsLine(line string, inComment bool) (string, bool) {
	var b strings.Builder
	s := line
	for len(s) > 0 {
		if inComment {
			end := strings.Index(s, "-->")
			if end < 0 {
				return b.String(), true
			}
			s = s[end+3:]
			inComment = false
			continue
		}
		start := strings.Index(s, "<!--")
		if start < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:start])
		s = s[start+4:]
		inComment = true
	}
	return b.String(), inComment
}

func indexCaseInsensitive(s, needle string) int {
	if len(needle) == 0 || len(s) < len(needle) {
		return -1
	}
	first := needle[0]
	firstAlt := first
	if first >= 'a' && first <= 'z' {
		firstAlt = first - ('a' - 'A')
	}
	for i := 0; i <= len(s)-len(needle); i++ {
		if s[i] != first && s[i] != firstAlt {
			continue
		}
		if strings.EqualFold(s[i:i+len(needle)], needle) {
			return i
		}
	}
	return -1
}

func opensSkipTag(trimmed string) (tag, after string, ok bool) {
	if len(trimmed) < 7 || trimmed[0] != '<' {
		return "", "", false
	}
	for _, candidate := range []string{"style", "script"} {
		if len(trimmed) > len(candidate)+1 && strings.EqualFold(trimmed[1:1+len(candidate)], candidate) {
			next := trimmed[1+len(candidate)]
			if next == '>' || next == ' ' || next == '\t' {
				if gt := strings.IndexByte(trimmed, '>'); gt >= 0 {
					return candidate, trimmed[gt+1:], true
				}
			}
		}
	}
	return "", "", false
}

func isMarkdownRuleLine(trimmed string) bool {
	if len(trimmed) < 3 {
		return false
	}
	ch := trimmed[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	count := 0
	for i := 0; i < len(trimmed); i++ {
		switch trimmed[i] {
		case ch:
			count++
		case ' ', '\t':
		default:
			return false
		}
	}
	return count >= 3
}

func isTableSeparatorLine(trimmed string) bool {
	if !strings.ContainsRune(trimmed, '-') || !strings.ContainsRune(trimmed, '|') {
		return false
	}
	dashes := 0
	for i := 0; i < len(trimmed); i++ {
		switch trimmed[i] {
		case '-', ':', '|', ' ', '\t':
			if trimmed[i] == '-' {
				dashes++
			}
		default:
			return false
		}
	}
	return dashes >= 2
}

func stripHeadingPrefix(s string) string {
	i := 0
	for i < len(s) && i < 6 && s[i] == '#' {
		i++
	}
	if i == 0 || i >= len(s) || (s[i] != ' ' && s[i] != '\t') {
		return s
	}
	s = strings.TrimSpace(s[i+1:])
	// Strip optional closing ATX hashes ("Heading ###").
	if n := len(s); n > 0 && s[n-1] == '#' {
		j := n - 1
		for j >= 0 && s[j] == '#' {
			j--
		}
		if j < 0 || s[j] == ' ' || s[j] == '\t' {
			s = strings.TrimSpace(s[:j+1])
		}
	}
	return s
}

func stripListPrefix(s string) string {
	if len(s) >= 2 && (s[0] == '-' || s[0] == '*' || s[0] == '+') && (s[1] == ' ' || s[1] == '\t') {
		rest := strings.TrimSpace(s[2:])
		if len(rest) >= 4 && rest[0] == '[' && rest[2] == ']' && (rest[1] == ' ' || rest[1] == 'x' || rest[1] == 'X') && (rest[3] == ' ' || rest[3] == '\t') {
			return strings.TrimSpace(rest[4:])
		}
		return rest
	}
	// Ordered list: "1. item" or "1) item".
	i := 0
	for i < len(s) && i < 9 && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(s) && (s[i] == '.' || s[i] == ')') && (s[i+1] == ' ' || s[i+1] == '\t') {
		return strings.TrimSpace(s[i+2:])
	}
	return s
}

type inlineLink struct {
	start, end, rawStart, rawEnd int
	href                         string
}

// VisitMarkdownLineLinks reports byte offsets in a raw prose line for the
// streaming index, which keeps the original Markdown instead of plain text.
func VisitMarkdownLineLinks(line string, visit func(start, end int, href string)) {
	if !strings.Contains(line, "](") {
		return
	}
	var b strings.Builder
	var spans [][2]int
	var links []inlineLink
	cleanInlineMarkdown(&b, line, &spans, &links)
	for _, l := range links {
		visit(l.rawStart, l.rawEnd, l.href)
	}
}

func cleanInlineMarkdown(b *strings.Builder, s string, lineSpans *[][2]int, links *[]inlineLink) {
	emitSpace := func() {
		if b.Len() == 0 {
			return
		}
		// Avoid emitting duplicate consecutive spaces.
		if bs := b.String(); len(bs) > 0 && bs[len(bs)-1] != ' ' {
			b.WriteByte(' ')
		}
	}

	hasEntity := strings.IndexByte(s, '&') >= 0
	n := len(s)
	codeTagDepth := 0
	codeTagStart := 0
	for i := 0; i < n; {
		ch := s[i]
		// Backslash escape of ASCII punctuation.
		if ch == '\\' && i+1 < n && isASCIIPunct(s[i+1]) {
			b.WriteByte(s[i+1])
			i += 2
			continue
		}
		// Keep [[wikilinks]] and ![[embeds]] intact so backlinks/embeds work identically.
		if ch == '!' && i+2 < n && s[i+1] == '[' && s[i+2] == '[' {
			if end := strings.Index(s[i+3:], "]]"); end >= 0 {
				b.WriteString(s[i : i+3+end+2])
				i += 3 + end + 2
				continue
			}
		}
		if ch == '[' && i+1 < n && s[i+1] == '[' {
			if end := strings.Index(s[i+2:], "]]"); end >= 0 {
				b.WriteString(s[i : i+2+end+2])
				i += 2 + end + 2
				continue
			}
		}
		// Markdown image ![alt](url) or link [label](url): keep alt/label, drop URL.
		if (ch == '!' && i+1 < n && s[i+1] == '[') || ch == '[' {
			labelStart := i + 1
			if ch == '!' {
				labelStart = i + 2
			}
			if closeBr := labelEnd(s[labelStart:]); closeBr >= 0 {
				afterBr := labelStart + closeBr + 1
				if afterBr < n && s[afterBr] == '(' {
					if closePar := findMatchingParen(s, afterBr); closePar > afterBr {
						label := s[labelStart : labelStart+closeBr]
						if label != "" {
							start := b.Len()
							cleanInlineMarkdown(b, label, lineSpans, nil)
							if links != nil && ch == '[' && codeTagDepth == 0 {
								dest, _ := splitTrailingMarkdownImageTitle(strings.TrimSpace(s[afterBr+1 : closePar]))
								if strings.HasPrefix(dest, "<") && strings.HasSuffix(dest, ">") {
									dest = dest[1 : len(dest)-1]
								}
								*links = append(*links, inlineLink{start, b.Len(), labelStart, labelStart + closeBr, html.UnescapeString(dest)})
							}
						}
						i = closePar + 1
						continue
					}
				}
			}
		}
		// Strip inline HTML tags (<kbd>, <span ...>, <div ...>, <br>, <img>, etc.).
		if ch == '<' && i+1 < n && isHTMLTagStart(s[i+1]) {
			if gt := strings.IndexByte(s[i+1:], '>'); gt >= 0 {
				tagBody := s[i+1 : i+1+gt]
				if kind, isClose, isSelf := parseCodeSpanHTMLTag(tagBody); kind != "" && !isSelf {
					if isClose {
						if codeTagDepth > 0 {
							codeTagDepth--
							if codeTagDepth == 0 && lineSpans != nil {
								*lineSpans = appendCodeSpan(*lineSpans, codeTagStart, b.Len())
							}
						}
					} else {
						if codeTagDepth == 0 {
							codeTagStart = b.Len()
						}
						codeTagDepth++
					}
				} else if isSpaceSeparatingTag(tagBody) {
					emitSpace()
				}
				i += gt + 2
				continue
			}
		}
		// Strip inline data: URIs.
		if ch == 'd' && strings.HasPrefix(s[i:], "data:") {
			end := strings.IndexAny(s[i:], ") \t\"'>")
			if end < 0 {
				break
			}
			i += end
			continue
		}
		// Inline code spans: require exact matching backtick count and preserve contents verbatim.
		if ch == '`' {
			ticks := 1
			for i+ticks < n && s[i+ticks] == '`' {
				ticks++
			}
			if closeRel := findExactBackticks(s[i+ticks:], ticks); closeRel >= 0 {
				spanStart := b.Len()
				b.WriteString(s[i+ticks : i+ticks+closeRel])
				if lineSpans != nil {
					*lineSpans = appendCodeSpan(*lineSpans, spanStart, b.Len())
				}
				i += ticks + closeRel + ticks
				continue
			}
			i += ticks
			continue
		}
		// Inline math $$...$$.
		if ch == '$' && i+1 < n && s[i+1] == '$' {
			if closeRel := strings.Index(s[i+2:], "$$"); closeRel >= 0 {
				spanStart := b.Len()
				b.WriteString(s[i+2 : i+2+closeRel])
				if lineSpans != nil {
					*lineSpans = appendCodeSpan(*lineSpans, spanStart, b.Len())
				}
				i += 2 + closeRel + 2
				continue
			}
		}
		if (ch == '*' || ch == '~') && i+1 < n && s[i+1] == ch {
			i += 2
			continue
		}
		if ch == '*' {
			// Skip markdown emphasis stars when not surrounded by spaces (like "2 * 3").
			prevSpace := i == 0 || s[i-1] == ' ' || s[i-1] == '\t'
			nextSpace := i+1 >= n || s[i+1] == ' ' || s[i+1] == '\t'
			if !(prevSpace && nextSpace) {
				i++
				continue
			}
		}
		// Table pipe separators.
		if ch == '|' {
			emitSpace()
			i++
			continue
		}
		// Decode basic HTML entities when present.
		if hasEntity && ch == '&' {
			if semi := strings.IndexByte(s[i:min(n, i+12)], ';'); semi > 1 {
				decoded := html.UnescapeString(s[i : i+semi+1])
				if decoded == "\u00a0" {
					emitSpace()
				} else {
					b.WriteString(decoded)
				}
				i += semi + 1
				continue
			}
		}
		b.WriteByte(ch)
		i++
	}
	if codeTagDepth > 0 && lineSpans != nil {
		*lineSpans = appendCodeSpan(*lineSpans, codeTagStart, b.Len())
	}
}

func findExactBackticks(s string, count int) int {
	for i := 0; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] == '`' {
			j++
		}
		if j-i == count {
			return i
		}
		i = j
	}
	return -1
}

func parseCodeSpanHTMLTag(body string) (kind string, isClose, isSelf bool) {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return "", false, false
	}
	if strings.HasSuffix(trimmed, "/") {
		isSelf = true
		trimmed = strings.TrimSpace(strings.TrimSuffix(trimmed, "/"))
	}
	if strings.HasPrefix(trimmed, "/") {
		isClose = true
		trimmed = strings.TrimSpace(trimmed[1:])
	}
	if idx := strings.IndexAny(trimmed, " \t"); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	switch strings.ToLower(trimmed) {
	case "kbd", "code", "pre":
		return strings.ToLower(trimmed), isClose, isSelf
	}
	return "", false, false
}

func isASCIIPunct(c byte) bool {
	return (c >= '!' && c <= '/') || (c >= ':' && c <= '@') || (c >= '[' && c <= '`') || (c >= '{' && c <= '~')
}

func isHTMLTagStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '/' || c == '!'
}

func isSpaceSeparatingTag(body string) bool {
	s := strings.TrimPrefix(strings.TrimSpace(body), "/")
	if idx := strings.IndexAny(s, " \t/"); idx >= 0 {
		s = s[:idx]
	}
	switch strings.ToLower(s) {
	case "br", "p", "div", "td", "th", "tr", "li", "h1", "h2", "h3", "h4", "h5", "h6", "summary", "details", "blockquote", "hr":
		return true
	}
	return false
}

// labelEnd is where the "]" is that closes the label s starts with. Brackets
// in the label pair up or are escaped; when they do not, the first one is it.
func labelEnd(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '[':
			depth++
		case ']':
			if depth == 0 {
				return i
			}
			depth--
		}
	}
	return strings.IndexByte(s, ']')
}

func findMatchingParen(s string, openIdx int) int {
	depth := 0
	start := openIdx
	if strings.HasPrefix(s[openIdx:], "(<") {
		// Parentheses in an address between angle brackets need no partner.
		if end := strings.IndexByte(s[openIdx:], '>'); end >= 0 {
			depth, start = 1, openIdx+end+1
		}
	}
	for i := start; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}
