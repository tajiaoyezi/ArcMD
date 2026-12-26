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

// comment is the fence of a comment that goes on in the next line, and plain
// that of an element whose text is no Markdown.
const (
	comment = "<!--"
	plain   = "<pre>"
)

// HTML begins with the tag of a block, or below an empty line with any tag that
// has its line for itself. In a paragraph, which may begin with styled text or
// an address in angle brackets, a tag holds no lines.
var (
	blockTag = regexp.MustCompile(`(?i)^</?(address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|details|dialog|dir|div|dl|dt|` +
		`fieldset|figcaption|figure|footer|form|frame|frameset|h[1-6]|head|header|hr|html|iframe|legend|li|link|main|menu|menuitem|nav|noframes|` +
		`ol|optgroup|option|p|param|search|section|summary|table|tbody|td|tfoot|th|thead|title|tr|track|ul)([\s/>]|$)`)
	loneTag  = regexp.MustCompile(`^</?[A-Za-z][A-Za-z0-9-]*(\s[^<>]*)?/?>$`)
	plainTag = regexp.MustCompile(`(?i)^<(pre|script|style|textarea)([\s>]|$)`)
	plainEnd = regexp.MustCompile(`(?i)</(pre|script|style|textarea)>`)
)

// What a line begins with that is no HTML: the item of a list, a footnote, and
// what has the line for itself, a heading, a rule or a whole formula. A line of
// dashes makes a heading of the paragraph above it.
var (
	itemMark  = regexp.MustCompile(`^ {0,3}([-*+]|(\d{1,9})[.)])( |$)`)
	noteMark  = regexp.MustCompile(`^ {0,3}\[\^[^\] ]+\]: *`)
	alone     = regexp.MustCompile(`^(#{1,6}( |$)|(- *){3,}$|(\* *){3,}$|(_ *){3,}$|\$\$([^$]|\$[^$])*\$\$$)`)
	underline = regexp.MustCompile(`^(-+|=+)$`)
)

// marksOf are the marks of a document without the YAML at its top, in order.
func marksOf(lines []string) []mark {
	var r reader
	return r.read(lines)
}

// reader reads a document as the editor does, from its beginning to some line.
type reader struct {
	in        []int   // the quotes, as 0, and the items of lists that hold the line, by the columns before their text
	at        []place // where these began
	item      place   // that begins with the line that is read
	indented  bool    // the line is code by its indentation
	fence     string  // of what takes the lines as they are
	html      bool    // which goes on to an empty line
	paragraph bool    // which does so too, unless something else begins
}

func (r reader) equal(o reader) bool {
	return r.fence == o.fence && r.html == o.html && r.paragraph == o.paragraph && slices.Equal(r.in, o.in)
}

// read goes on with lines, and returns the marks among them. What begins in a
// quote or in an item of a list ends with that at the latest: at the first line
// that is not in it any more.
func (r *reader) read(lines []string) []mark {
	var out []mark
	for i, line := range lines {
		r.indented = false
		text, n := spaced(line), 0
		for ; n < len(r.in); n++ {
			rest, ok := within(text, r.in[n])
			if !ok {
				break
			}
			text = rest
		}
		held := n == len(r.in)
		if !held && r.fence != "" {
			out = append(out, mark{line: i, kind: r.fence})
			r.fence = ""
		}
		switch {
		case r.fence != "":
			if !endsFence(text, r.fence) {
				continue
			}
			out = append(out, mark{line: i, kind: r.fence})
			html := r.fence == comment
			if r.fence = ""; !html {
				continue
			}
			_, text, _ = strings.Cut(text, "-->")
		case r.html && held && strings.TrimSpace(text) != "":
		default:
			if text = r.begin(text, n); text == "" {
				continue
			}
			if r.fence = beginsFence(text); r.fence != "" {
				out = append(out, mark{line: i, kind: r.fence, open: true})
				continue
			}
		}
		tags := tagsOf(text)
		for _, m := range tags {
			m.line = i
			out = append(out, m)
		}
		if n := len(tags); n > 0 && tags[n-1].kind == comment {
			r.fence = comment
		}
	}
	return out
}

// begin looks at a line whose first n quotes and items are those of the lines
// above, and returns its text where that holds the lines below, or none.
func (r *reader) begin(text string, n int) string {
	was, wasAt, more := r.in, r.at, r.paragraph
	inside := more && n == len(was)
	for r.in, r.at = was[:n:n], wasAt[:n:n]; ; more, inside = false, false {
		rest, width, ok := holder(text, inside)
		if !ok {
			break
		}
		r.in, r.at, text = append(r.in, width), append(r.at, r.item), rest
	}
	indent := len(text) - len(strings.TrimLeft(text, " "))
	text = strings.TrimSpace(text)
	r.html, r.paragraph = false, false
	switch {
	case text == "" || indent > 3 && !more:
		r.indented = text != ""
		return ""
	case indent > 3:
	case beginsFence(text) != "" || strings.HasPrefix(text, comment):
		return text
	case blockTag.MatchString(text) || !more && loneTag.MatchString(text):
		r.html = true
		return text
	case alone.MatchString(text) || inside && underline.MatchString(text):
		return ""
	}
	if r.paragraph = true; more {
		r.in, r.at = was, wasAt // even where it goes on further left
	}
	return ""
}

// spaced is line with spaces for its tabs, which go to every fourth column.
func spaced(line string) string {
	for {
		before, after, found := strings.Cut(line, "\t")
		if !found {
			return line
		}
		line = before + "    "[len(before)%4:] + after
	}
}

// within is what a line has in an item of a list whose text stands in by width
// columns, or in a quote, for which that is 0.
func within(text string, width int) (rest string, ok bool) {
	rest = strings.TrimLeft(text, " ")
	switch indent := len(text) - len(rest); {
	case width > 0 && indent >= width:
		return text[width:], true
	case width > 0:
		return "", rest == ""
	case indent > 3 || !strings.HasPrefix(rest, ">"):
		return "", false
	}
	return strings.TrimPrefix(rest[1:], " "), true
}

// holder is what a line has in the quote, the footnote or the item of a list
// that begins with it, and the width of that, as within takes it. In a paragraph
// no item is empty, and no list begins with another number than 1.
func holder(text string, paragraph bool) (rest string, width int, ok bool) {
	if rest, ok = within(text, 0); ok {
		return rest, 0, true
	}
	if note := noteMark.FindString(text); note != "" {
		return text[len(note):], 4, true
	}
	m := itemMark.FindStringSubmatch(text)
	if m == nil || alone.MatchString(strings.TrimLeft(text, " ")) {
		return "", 0, false
	}
	rest, width = text[len(m[0]):], len(strings.TrimRight(m[0], " "))+1
	after := strings.TrimLeft(rest, " ")
	if paragraph && (after == "" || m[2] != "" && strings.TrimLeft(m[2], "0") != "1") {
		return "", 0, false
	}
	if n := len(rest) - len(after); n < 4 && after != "" {
		rest, width = after, width+n
	}
	return rest, width, true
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

func beginsFence(text string) string {
	switch {
	case strings.HasPrefix(text, "$$") && !strings.Contains(text[2:], "$$"):
		return "$$"
	case plainTag.MatchString(text) && !plainEnd.MatchString(text):
		return plain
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
	rest := strings.TrimSpace(text)
	switch fence {
	case "$$":
		return strings.HasSuffix(rest, fence)
	case comment:
		return strings.Contains(rest, "-->")
	case plain:
		return plainEnd.MatchString(rest)
	}
	return !strings.HasPrefix(text, "    ") && len(rest) >= len(fence) && strings.Trim(rest, fence[:1]) == ""
}

// tagsOf are the marks of the elements in a line of HTML that hold blocks of a
// document, and of a comment that goes on below it.
func tagsOf(text string) []mark {
	var out []mark
	text, goesOn := uncommented(text)
	for _, tag := range strings.Split(strings.ToLower(text), "<")[1:] {
		name, end := strings.CutPrefix(tag, "/")
		for _, kind := range [...]string{"details", "div"} {
			if rest, ok := strings.CutPrefix(name, kind); ok && (rest == "" || strings.ContainsAny(rest[:1], " \t/>")) {
				m := mark{kind: kind, open: !end}
				for _, role := range [...]string{"arcmd-columns", "arcmd-column"} { // those of a page in columns
					if m.role == "" && strings.Contains(rest, role) {
						m.role = role
					}
				}
				out = append(out, m)
			}
		}
	}
	if goesOn {
		out = append(out, mark{kind: comment, open: true})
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

func sameMarks(a, b []mark) bool {
	return slices.EqualFunc(a, b, func(a, b mark) bool {
		a.line, b.line = 0, 0
		return a == b
	})
}

// sameTags reports whether two texts have the same tags, wherever they are.
func sameTags(a, b []string) bool {
	var tags [2][]mark
	for i, lines := range [2][]string{a, b} {
		for _, line := range lines {
			tags[i] = append(tags[i], tagsOf(line)...)
		}
	}
	return sameMarks(tags[0], tags[1])
}

// tie sees to it that what begins with the lines of one side does not end with
// those of the other: half a block of code would take in all text below it. The
// regions between which it is open on one side only are decided together. Where
// they are of both sides, that is a conflict. A tag that one side writes into a
// paragraph there counts too, for other programs heed it.
func tie(chunks []Chunk) {
	var read [2]reader
	var holds [2][]mark
	var group []int
	marks := make([][2][]mark, len(chunks))
	since := make([]int, len(chunks)) // the region from which on the sides are not read alike
	ties, first := 0, 0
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
		for side, lines := range [2][]string{ch.LeftLines, ch.RightLines} {
			marks[i][side] = read[side].read(lines)
			for _, m := range marks[i][side] {
				holds[side] = nest(holds[side], m)
			}
		}
		if !sameMarks(marks[i][0], marks[i][1]) || len(group) > 0 && read[0].fence == read[1].fence && !sameTags(ch.LeftLines, ch.RightLines) {
			group = append(group, i)
		}
		if since[i] = first; sameMarks(holds[0], holds[1]) {
			settle()
			if group = group[:0]; read[0].equal(read[1]) {
				first = i + 1
			}
		}
	}
	settle()
	keepMarks(chunks, marks, since)
}

// keepMarks sees to it that every line of what the sides make together is what
// it is on its own side, whichever of them the conflicts are decided for. Where
// one is not, as it is code there, or ends it, that is a conflict with what led
// to it: with the changes since the sides are not read alike, or, if there are
// none, with those above.
func keepMarks(chunks []Chunk, marks [][2][]mark, since []int) {
	ask := func(from int) (some bool) {
		for i := from; i < len(chunks) && since[i] == from; i++ {
			if ch := &chunks[i]; ch.Kind == ChunkLeftOnly || ch.Kind == ChunkRightOnly {
				ch.Kind, ch.tie, some = ChunkConflict, 0, true
			}
		}
		return some
	}
	for again := true; again; {
		again = false
		for side := range 2 {
			var r reader
			for i, ch := range chunks {
				own := side
				switch ch.Kind {
				case ChunkLeftOnly:
					own = 0
				case ChunkRightOnly:
					own = 1
				}
				got := r.read([2][]string{ch.LeftLines, ch.RightLines}[own])
				if slices.Equal(got, marks[i][own]) || slices.Equal(ch.LeftLines, ch.RightLines) && slices.Equal(got, marks[i][1-own]) {
					continue
				}
				for j := i; j >= 0; j = since[j] - 1 {
					if ask(since[j]) {
						again = true
						break
					}
				}
			}
		}
	}
}
