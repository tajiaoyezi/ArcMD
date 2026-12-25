package merge

import (
	"regexp"
	"slices"
	"strings"
)

// mark is a line that begins or ends what holds other lines: code or a formula
// between its fences, an HTML element, or a comment.
type mark struct {
	line int
	kind string // the fence, or the name of the element
	role string // what an element that begins there is for, when its name does not tell
	open bool
}

// comment is the fence of a comment that goes on in the next line.
const comment = "<!--"

// HTML begins with the tag of a block, or below an empty line with any tag that
// has its line for itself. In a paragraph, which may begin with styled text or
// an address in angle brackets, a tag holds no lines.
var (
	blockTag = regexp.MustCompile(`(?i)^</?(address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|details|dialog|dir|div|dl|dt|` +
		`fieldset|figcaption|figure|footer|form|frame|frameset|h[1-6]|head|header|hr|html|iframe|legend|li|link|main|menu|menuitem|nav|noframes|` +
		`ol|optgroup|option|p|param|pre|search|section|summary|table|tbody|td|tfoot|th|thead|title|tr|track|ul)([\s/>]|$)`)
	loneTag = regexp.MustCompile(`^</?[A-Za-z][A-Za-z0-9-]*(\s[^<>]*)?/?>$`)
)

// marksOf are the marks of a document without the YAML at its top, in order.
func marksOf(lines []string) []mark {
	var out []mark
	fence, html, last := "", false, ""
	for i, line := range lines {
		text := strings.TrimSpace(strings.TrimLeft(line, " \t>"))
		tags := false
		if fence != "" {
			if !endsFence(text, fence) {
				continue
			}
			out = append(out, mark{line: i, kind: fence})
			if tags, fence = fence == comment, ""; !tags {
				continue
			}
			_, text, _ = strings.Cut(text, "-->")
		} else {
			text = itemText(text)
			if fence = beginsFence(text); fence != "" {
				out, last = append(out, mark{line: i, kind: fence, open: true}), ""
				continue
			}
			html = text != "" && (html || blockTag.MatchString(text) || last == "" && loneTag.MatchString(text))
			tags, last = html || strings.HasPrefix(text, comment), text
		}
		if tags {
			text, goesOn := uncommented(text)
			if out = appendTags(out, text, i); goesOn {
				fence = comment
				out = append(out, mark{line: i, kind: fence, open: true})
			}
		}
	}
	return out
}

// uncommented is text without its comments, and whether the last of them goes
// on below it.
func uncommented(text string) (rest string, goesOn bool) {
	for {
		before, after, found := strings.Cut(text, comment)
		if rest += before; !found {
			return rest, false
		}
		if _, text, found = strings.Cut("--"+after, "-->"); !found { // "<!-->" is a whole one
			return rest, true
		}
	}
}

// itemText is text without the bullets and numbers of the lists it is in.
func itemText(text string) string {
	for {
		rest := strings.TrimLeft(text, "0123456789")
		bullet := len(rest) == len(text) && strings.IndexAny(rest, "-*+") == 0
		number := len(rest) < len(text) && strings.IndexAny(rest, ".)") == 0
		if !bullet && !number || len(rest) < 2 || rest[1] != ' ' && rest[1] != '\t' {
			return text
		}
		text = strings.TrimLeft(rest[1:], " \t")
	}
}

func beginsFence(text string) string {
	if text == "$$" {
		return text
	}
	for _, c := range []string{"`", "~"} {
		n := len(text) - len(strings.TrimLeft(text, c))
		if n >= 3 && (c == "~" || !strings.Contains(text[n:], c)) {
			return text[:n]
		}
	}
	return ""
}

func endsFence(text, fence string) bool {
	switch fence {
	case "$$":
		return strings.HasSuffix(text, fence)
	case comment:
		return strings.Contains(text, "-->")
	}
	return len(text) >= len(fence) && strings.Trim(text, fence[:1]) == ""
}

// appendTags appends the marks of the elements that hold blocks of a document.
func appendTags(out []mark, text string, line int) []mark {
	for _, tag := range strings.Split(strings.ToLower(text), "<")[1:] {
		name, end := strings.CutPrefix(tag, "/")
		for _, kind := range [...]string{"details", "div"} {
			if rest, ok := strings.CutPrefix(name, kind); ok && (rest == "" || strings.ContainsAny(rest[:1], " \t/>")) {
				m := mark{line: line, kind: kind, open: !end}
				for _, role := range [...]string{"arcmd-columns", "arcmd-column"} { // those of a page in columns
					if m.role == "" && strings.Contains(rest, role) {
						m.role = role
					}
				}
				out = append(out, m)
			}
		}
	}
	return out
}

// nest is what holds the lines after m, for what holds those before it.
func nest(holds []mark, m mark) []mark {
	if m.open {
		return append(holds, m)
	}
	for i := len(holds) - 1; i >= 0; i-- {
		if holds[i].kind == m.kind {
			return holds[:i]
		}
	}
	return holds
}

// elements are the first and the last line of each HTML element of a document
// that holds blocks.
func elements(lines []string) [][2]int {
	head := FrontMatter(lines)
	var out [][2]int
	var holds []mark
	for _, m := range marksOf(lines[head:]) {
		was := holds
		holds = nest(holds, m)
		if n := len(holds); n < len(was) && !strings.ContainsAny(m.kind[:1], "`~$") {
			out = append(out, [2]int{head + was[n].line, head + m.line})
		}
	}
	return out
}

func sameMark(a, b mark) bool {
	a.line, b.line = 0, 0
	return a == b
}

// wouldMark reports whether any of lines is a mark, or is none only because it
// is in a block of code. An arrow, as charts have many, ends a comment.
func wouldMark(lines []string, commented bool) bool {
	return slices.ContainsFunc(lines, func(line string) bool {
		return strings.HasSuffix(strings.TrimSpace(line), "$$") || commented && strings.Contains(line, "-->") || len(marksOf([]string{line})) > 0
	})
}

// tie sees to it that what begins with the lines of one side does not end with
// those of the other: half a block of code would take in all text below it. The
// regions between which it is open on one side only are decided together. Where
// they are of both sides, that is a conflict.
func tie(chunks []Chunk, marks [2][]mark) {
	var holds [2][]mark
	var at [2]int
	var group []int
	ties := 0
	settle := func() {
		from := ChunkUnchanged
		for _, i := range group {
			switch kind := chunks[i].Kind; {
			case kind == ChunkUnchanged || kind == ChunkBothSame || kind == from:
			case from == ChunkUnchanged:
				from = kind
			default:
				from = ChunkConflict
			}
		}
		if ties++; from == ChunkUnchanged || len(group) < 2 {
			return
		}
		for _, i := range group {
			switch ch := &chunks[i]; {
			case ch.Kind != ChunkLeftOnly && ch.Kind != ChunkRightOnly:
			case from == ChunkConflict:
				ch.Kind = ChunkConflict
			default:
				ch.tie = ties
			}
		}
	}
	for i, ch := range chunks {
		var here [2][]mark
		for side, lines := range [2][]string{ch.LeftLines, ch.RightLines} {
			at[side] += len(lines)
			n := 0
			for n < len(marks[side]) && marks[side][n].line < at[side] {
				holds[side] = nest(holds[side], marks[side][n])
				n++
			}
			here[side], marks[side] = marks[side][:n], marks[side][n:]
		}
		changed := ch.Kind == ChunkLeftOnly || ch.Kind == ChunkRightOnly
		commented := slices.ContainsFunc(slices.Concat(holds[0], holds[1]), func(m mark) bool { return m.kind == comment })
		if !slices.EqualFunc(here[0], here[1], sameMark) ||
			len(group) > 0 && changed && (wouldMark(ch.LeftLines, commented) || wouldMark(ch.RightLines, commented)) {
			group = append(group, i)
		}
		if len(group) > 0 && slices.EqualFunc(holds[0], holds[1], sameMark) {
			settle()
			group = group[:0]
		}
	}
	settle()
}
