package editor

import (
	"html"
	"regexp"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/document"
)

// The export writes a block anew when it is not as in ImportSource, and leaves
// out what the document has no place for: the title of a link, the caption of a
// table. That a file has another name is no reason for it. So ImportSource
// changes along with the document here, address by address.

// RelocateSource gives links and pictures in source, which is Markdown, the
// addresses that links and images have for theirs. Everything else stays.
func RelocateSource(source string, links, images map[string]string) string {
	to := func(urls map[string]string) func(string) string {
		return func(url string) string {
			if next, ok := urls[url]; ok {
				return next
			}
			return url
		}
	}
	return changeSource(source, func(doc *document.Document) {
		doc.MapLinks(to(links))
		doc.MapImages(to(images))
	}, func(text string) string { return replaceAddresses(text, links, images) })
}

// changeSource changes source with inText as inDoc does the document it is. A
// block for which both do not come to the same keeps its text, so the export
// writes that one anew.
func changeSource(source string, inDoc func(*document.Document), inText func(text string) string) string {
	if source == "" || inText(source) == source {
		return source
	}
	was, _ := parseMarkdownForExport(source)
	want := was.doc.Clone()
	inDoc(want)
	body := source[was.bodyOffset:]
	texts, changed := make([]string, len(was.chunks)), make([]bool, len(was.chunks))
	at := 0
	for i, c := range was.chunks {
		if c.isEmptyPara {
			continue
		}
		if c.start < at || !strings.HasPrefix(body[min(c.start, len(body)):], c.raw) {
			return source
		}
		at = c.start + len(c.raw)
		texts[i] = inText(c.raw)
		changed[i] = texts[i] != c.raw
	}
	join := func() string {
		var out strings.Builder
		out.WriteString(source[:was.bodyOffset])
		at := 0
		for i, c := range was.chunks {
			if c.isEmptyPara {
				continue
			}
			out.WriteString(inText(body[at:c.start])) // definitions of links
			out.WriteString(texts[i])
			at = c.start + len(c.raw)
		}
		out.WriteString(inText(body[at:]))
		return out.String()
	}
	next := join()
	now, _ := parseMarkdownForExport(next)
	if len(now.chunks) != len(was.chunks) {
		return source
	}
	again := false
	for i, c := range was.chunks {
		if n := now.chunks[i]; changed[i] && !sameBlockSliceSemantics(now.doc.Blocks[n.from:n.to], want.Blocks[c.from:c.to]) {
			texts[i], again = c.raw, true
		}
	}
	if again {
		return join()
	}
	return next
}

var addressAttribute = regexp.MustCompile(`(?i)[\s"'](href|src)\s*=\s*("[^"]*"|'[^']*'|[^\s"'>]+)`)

// replaceAddresses gives links and pictures in text other addresses. It leaves
// code and comments alone.
func replaceAddresses(text string, links, images map[string]string) string {
	var out strings.Builder
	done := 0
	put := func(from, to int, next string) {
		out.WriteString(text[done:from])
		out.WriteString(next)
		done = to
	}
	var open []bool // brackets, and whether they are of a picture
	for i := 0; i < len(text); {
		switch c := text[i]; c {
		case '\\':
			i += 2
		case '`':
			i = codeEnd(text, i)
		case '<':
			if end := commentEnd(text, i); end > i {
				i = end
				continue
			}
			end := tagEnd(text, i)
			for _, m := range addressAttribute.FindAllStringSubmatchIndex(text[i:end], -1) {
				from, to, quote := i+m[4], i+m[5], `"`
				raw := text[from:to]
				if q := raw[:1]; q == `"` || q == "'" {
					quote, raw = q, raw[1:len(raw)-1]
				}
				urls := links
				if strings.EqualFold(text[i+m[2]:i+m[3]], "src") {
					urls = images
				}
				if next, ok := urls[html.UnescapeString(raw)]; ok {
					put(from, to, quote+html.EscapeString(next)+quote)
				}
			}
			i = max(end, i+1)
		case '[':
			open = append(open, i > 0 && text[i-1] == '!')
			i++
		case ']':
			i++
			if len(open) == 0 {
				continue
			}
			picture := open[len(open)-1]
			open = open[:len(open)-1]
			if i == len(text) || text[i] != '(' && text[i] != ':' {
				continue
			}
			from := i + 1
			for from < len(text) && strings.IndexByte(" \t\r\n", text[from]) >= 0 {
				from++
			}
			raw, to := destination(text, from)
			next, ok := links[raw]
			if picture || text[i] == ':' && !ok {
				next, ok = images[raw]
			}
			if to == from || !ok {
				continue
			}
			if text[from] == '<' && !strings.ContainsAny(next, "<>\r\n") {
				next = "<" + next + ">"
			} else {
				next = formatMarkdownDest(next)
			}
			put(from, to, next)
			i = to
		default:
			i++
		}
	}
	if done == 0 {
		return text
	}
	out.WriteString(text[done:])
	return out.String()
}

// changeProse changes text with change, but not the code and comments in it.
func changeProse(text string, change func(string) string) string {
	var out strings.Builder
	done := 0
	for i := 0; i < len(text); {
		end := i + 1
		switch text[i] {
		case '\\':
			i += 2
			continue
		case '`':
			end = codeEnd(text, i)
		case '<':
			end = max(end, commentEnd(text, i))
		}
		if text[i] == '`' || end > i+1 {
			out.WriteString(change(text[done:i]))
			out.WriteString(text[i:end])
			done = end
		}
		i = end
	}
	out.WriteString(change(text[done:]))
	return out.String()
}

// codeEnd returns where the code ends that the backticks at from begin, or
// where they end when they begin none.
func codeEnd(text string, from int) int {
	run := func(i int) int {
		for i < len(text) && text[i] == '`' {
			i++
		}
		return i
	}
	first := run(from)
	for i := first; i < len(text); {
		if text[i] != '`' {
			i++
			continue
		}
		end := run(i)
		if end-i == first-from {
			return end
		}
		i = end
	}
	return first
}

// commentEnd returns where the comment at from ends. It is from when there is
// none.
func commentEnd(text string, from int) int {
	if !strings.HasPrefix(text[from:], "<!--") {
		return from
	}
	if n := strings.Index(text[from:], "-->"); n >= 0 {
		return from + n + len("-->")
	}
	return len(text)
}

// tagEnd returns where the tag at from ends. It is from when there is none.
func tagEnd(text string, from int) int {
	if from+1 >= len(text) || !isASCIIAlpha(text[from+1]) {
		return from
	}
	quote := byte(0)
	for i := from + 1; i < len(text); i++ {
		switch c := text[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return i + 1
		}
	}
	return from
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
