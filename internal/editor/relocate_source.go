package editor

import (
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/document"
)

// The export writes a block anew when it is not as in ImportSource, and leaves
// out what the document has no place for: the title of a link, the caption of a
// table. That a file has another name is no reason for it. So ImportSource
// changes along with the document here, address by address.

// sourceEdit gives source[from:to], which names a file, another text.
type sourceEdit struct {
	from, to int
	at       int // where the name of the file begins, between the two
	next     string
	link     string // the [[name]] as the document has it
}

// RelocateSource gives links and pictures in source, which is Markdown, the
// addresses that links and images have for theirs. Everything else stays.
func RelocateSource(source string, links, images map[string]string) string {
	return changeSource(source, addressEdits(source, links, images), func(doc *document.Document, marks *sourceMarks) {
		to := func(urls map[string]string) func(string) string {
			return func(raw string) string {
				url, found := marks.without(raw)
				next, ok := urls[url]
				if !ok {
					return url
				}
				marks.are(found)
				return next
			}
		}
		doc.MapLinks(to(links))
		doc.MapImages(to(images))
	})
}

// renameInSource changes the [[names]] in the prose of source with rename.
func renameInSource(source string, rename func(string) string) string {
	edits := nameEdits(source, rename)
	return changeSource(source, edits, func(doc *document.Document, marks *sourceMarks) {
		doc.MapProse(func(raw string) string {
			text, found := marks.without(raw)
			// Two cells may have a part each of what looks like a link.
			marks.are(slices.DeleteFunc(found, func(i int) bool { return !strings.Contains(text, edits[i].link) }))
			return rename(text)
		})
	})
}

// linkInSource puts ordinary links in place of the [[names]] in the prose of
// source that find has them for.
func linkInSource(source string, find func(string) []document.ProseLink) string {
	var edits []sourceEdit
	for _, m := range bracketed.FindAllStringIndex(source, -1) {
		was := source[m[0]:m[1]]
		// In a cell the line ahead of the label has a backslash.
		if strings.Contains(was, `\|`) {
			was = strings.ReplaceAll(was, `\|`, "|")
		}
		if links := find(was); len(links) == 1 {
			label := formatMarkdownLeafRun(document.Run{Text: links[0].Text}, true, true, false, false)
			next := "[" + label + "](" + formatMarkdownDest(links[0].URL) + ")"
			edits = append(edits, sourceEdit{from: m[0], to: m[1], at: m[0] + 2, next: next, link: was})
		}
	}
	return changeSource(source, edits, func(doc *document.Document, marks *sourceMarks) {
		doc.MapProse(func(raw string) string {
			text, found := marks.without(raw)
			marks.are(slices.DeleteFunc(found, func(i int) bool { return !strings.Contains(text, edits[i].link) }))
			return text
		})
		doc.LinkProse(find)
	})
}

// sourceMarks are the marks that changeSource puts into a text.
type sourceMarks struct {
	name   string // that all of them begin with
	met    []bool // in the document
	wanted []bool
}

func (m *sourceMarks) of(i int) string { return m.name + strconv.Itoa(i) + "/" }

// without returns text without the marks in it, and which these were.
func (m *sourceMarks) without(text string) (string, []int) {
	var found []int
	for {
		at := strings.Index(text, m.name)
		if at < 0 {
			return text, found
		}
		number, rest, _ := strings.Cut(text[at+len(m.name):], "/")
		i, err := strconv.Atoi(number)
		if err != nil || i >= len(m.met) {
			return text, found
		}
		text = text[:at] + rest
		m.met[i] = true
		found = append(found, i)
	}
}

func (m *sourceMarks) are(found []int) {
	for _, i := range found {
		m.wanted[i] = true
	}
}

// changeSource makes those of edits, which are in order, that are of the
// document in source. Code, comments and other text can look just the same, and
// only the parser knows. So it reads the source with a mark ahead of each name,
// and change says which of the marks are where the document changes as well. A
// block for which both do not come to the same keeps its text, so the export
// writes that one anew.
func changeSource(source string, edits []sourceEdit, change func(doc *document.Document, marks *sourceMarks)) string {
	if len(edits) == 0 {
		return source
	}
	marks := &sourceMarks{name: "arcmd-name", met: make([]bool, len(edits)), wanted: make([]bool, len(edits))}
	for strings.Contains(source, marks.name) {
		marks.name += "x"
	}
	var marked strings.Builder
	done, ats := 0, make([]int, len(edits))
	for i, e := range edits {
		marked.WriteString(source[done:e.at])
		ats[i] = marked.Len()
		marked.WriteString(marks.of(i))
		done = e.at
	}
	marked.WriteString(source[done:])
	want := parseMarkdownSource(marked.String())
	change(want.doc, marks)
	used := slices.Clone(marks.met)
	for _, def := range want.definitions {
		// Nothing needs to refer to a definition.
		_, found := marks.without(def.text)
		for _, i := range found {
			marks.wanted[i] = marks.wanted[i] || !used[i]
		}
	}

	next := func() string {
		var out strings.Builder
		done := 0
		for i, e := range edits {
			if marks.wanted[i] {
				out.WriteString(source[done:e.from])
				out.WriteString(e.next)
				done = e.to
			}
		}
		out.WriteString(source[done:])
		return out.String()
	}
	changed := next()
	if changed == source {
		return source
	}
	if slices.Contains(marks.met, false) {
		// Some text looks like a name, and has a mark in it now.
		want, _ = parseMarkdownForExport(source)
		want.doc = want.doc.Clone()
		change(want.doc, marks)
		for i, e := range edits {
			ats[i] = e.at
		}
	}
	now, _ := parseMarkdownForExport(changed)
	if len(now.chunks) != len(want.chunks) {
		return source
	}
	again := false
	for i, c := range want.chunks {
		start := want.bodyOffset + c.start
		first, _ := slices.BinarySearch(ats, start)
		last, _ := slices.BinarySearch(ats, start+len(c.raw))
		if c.isEmptyPara || !slices.Contains(marks.wanted[first:last], true) {
			continue
		}
		if n := now.chunks[i]; !sameBlockSliceSemantics(now.doc.Blocks[n.from:n.to], want.doc.Blocks[c.from:c.to]) {
			clear(marks.wanted[first:last])
			again = true
		}
	}
	if again {
		return next()
	}
	return changed
}

// addressStart is what can stand ahead of an address: that of a link or a
// picture, of a definition, of an embed, and of an HTML element.
var addressStart = regexp.MustCompile(`(?i)\]\([ \t\r\n]*|\]:[ \t\r\n]*|!\[\[|[\s"'](?:href|src)\s*=\s*["']?`)

// addressEdits are the edits for all in source that looks like one of the
// addresses in links or images.
func addressEdits(source string, links, images map[string]string) (edits []sourceEdit) {
	if len(links) == 0 && len(images) == 0 {
		return nil
	}
	other := func(url string) (string, bool) {
		if next, ok := links[url]; ok {
			return next, true
		}
		next, ok := images[url]
		return next, ok
	}
	done := 0
	for _, start := range addressStart.FindAllStringIndex(source, -1) {
		from := start[1]
		if start[0] < done || from == len(source) {
			continue
		}
		e := sourceEdit{from: from, at: from}
		switch lead := source[start[0]:from]; {
		case lead == "![[":
			n := strings.IndexAny(source[from:], "|]\r\n")
			end := strings.Index(source[from:], "]]")
			if n < 0 || end < n {
				continue
			}
			url, _, _, ok := parseObsidianImageEmbed("![[" + source[from:from+n] + "]]")
			next, has := other(url)
			if !ok || !has || strings.ContainsAny(next, "[]|\r\n") {
				continue
			}
			for source[e.at] == ' ' || source[e.at] == '\t' || source[e.at] == '/' {
				e.at++
			}
			if strings.HasPrefix(url, "/") {
				e.at--
			}
			e.from, e.to, e.next = e.at, from+n, next
		case lead[0] == ']':
			url, end := destination(source, from)
			next, ok := other(url)
			if !ok && lead[1] == '(' {
				// A picture may have spaces in its address without more ado.
				if paren, closed := scanMarkdownImageParen(source, start[0]+1); closed && paren > from {
					url, _ = splitTrailingMarkdownImageTitle(strings.TrimRight(source[from:paren], " \t"))
					end = from + len(url)
					next, ok = images[url]
				}
			}
			if !ok || end == from {
				continue
			}
			if e.to = end; source[from] == '<' {
				e.at++
			}
			if source[from] == '<' && !strings.ContainsAny(next, "<>\r\n") {
				e.next = "<" + next + ">"
			} else {
				e.next = formatMarkdownDest(next)
			}
		default:
			ends, quote := " \t\r\n\"'>", `"`
			if q := lead[len(lead)-1:]; q == `"` || q == "'" {
				ends, quote = q, ""
			}
			n := strings.IndexAny(source[from:], ends)
			if n <= 0 {
				continue
			}
			next, ok := other(html.UnescapeString(source[from : from+n]))
			if !ok {
				continue
			}
			e.to, e.next = from+n, quote+html.EscapeString(next)+quote
		}
		edits, done = append(edits, e), e.to
	}
	return edits
}

var bracketed = regexp.MustCompile(`!?\[\[[^\[\]\r\n]+\]\]`)

// nameEdits are the edits for all in source that looks like a [[name]] that
// rename changes.
func nameEdits(source string, rename func(string) string) (edits []sourceEdit) {
	for _, m := range bracketed.FindAllStringIndex(source, -1) {
		was := source[m[0]:m[1]]
		// In a cell the line ahead of the label has a backslash.
		cell := strings.Contains(was, `\|`)
		if cell {
			was = strings.ReplaceAll(was, `\|`, "|")
		}
		next := rename(was)
		if next == was {
			continue
		}
		if cell {
			next = strings.ReplaceAll(next, "|", `\|`)
		}
		edits = append(edits, sourceEdit{from: m[0], to: m[1], at: m[0] + strings.Index(was, "[[") + 2, next: next, link: was})
	}
	return edits
}

// destination returns the address of a link that is written at from, and where
// it ends.
func destination(text string, from int) (address string, end int) {
	if from >= len(text) {
		return "", from
	}
	raw := ""
	if text[from] == '<' {
		n := strings.IndexAny(text[from+1:], ">\r\n")
		if n < 0 || text[from+1+n] != '>' {
			return "", from
		}
		raw, end = text[from+1:from+1+n], from+n+2
	} else {
		depth := 0
		for end = from; end < len(text) && text[end] > ' '; end++ {
			switch text[end] {
			case '\\':
				if end+1 < len(text) && text[end+1] > ' ' {
					end++
				}
				continue
			case '(':
				depth++
			case ')':
				depth--
			}
			if depth < 0 {
				break
			}
		}
		raw = text[from:end]
	}
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) && strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", raw[i+1]) >= 0 {
			i++
		}
		b.WriteByte(raw[i])
	}
	return html.UnescapeString(b.String()), end
}
