package app

import (
	"html"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
)

// Ordinary Markdown links, [Plan](plan.md), name a file by its path from the
// folder of their document. They follow that file as [[links]] do.

// localLink returns the path in its space that the address raw of a link in
// the document at rel names, whether or not a file is there.
func localLink(rel, raw string) (string, bool) {
	file, _, _ := strings.Cut(raw, "#")
	if file == "" || strings.Contains(raw, "://") {
		return "", false
	}
	file = unescapeImagePath(file)
	to, ok := normalizeRelativeRef(strings.TrimPrefix(file, "/"))
	if !ok {
		return "", false
	}
	if !strings.HasPrefix(file, "/") {
		to = path.Join(parentDir(rel), to)
	}
	if to = path.Clean(to); to == "." || to == ".." || strings.HasPrefix(to, "../") {
		return "", false
	}
	return to, true
}

// linkTo is the address raw of a link in the document at rel once the file it
// is of is at target. It stays as it was written when it still leads there.
func linkTo(rel, raw, target string) string {
	if now, ok := localLink(rel, raw); ok && now == target {
		return raw
	}
	file, fragment, hasFragment := strings.Cut(raw, "#")
	next := docRelativeURL(parentDir(rel), target)
	if strings.HasPrefix(unescapeImagePath(file), "/") {
		next = "/" + escapeImagePath(target)
	}
	if hasFragment {
		next += "#" + fragment
	}
	return next
}

// linkedDocument returns the document of sp that a link in the one at rel
// opens. A PDF, a book or a board among the attachments of rel is not one: it
// goes where its document goes.
func linkedDocument(sp *space.Space, rel, raw string) (string, bool) {
	if sp.IsExternal() {
		return "", false
	}
	target, ok := localLink(rel, raw)
	if !ok || !vault.IsDocument(target) || attachedDocument(sp, raw) {
		return "", false
	}
	_, ok = existingFile(sp.Root, target)
	return target, ok
}

// attachedDocument reports whether the address raw is of a document that lies
// among attachments, as relocate copies them.
func attachedDocument(sp *space.Space, raw string) bool {
	file, _, _ := strings.Cut(raw, "#")
	if !vault.IsWhiteboard(file) && !vault.IsPDF(file) && !vault.IsBook(file) || strings.Contains(raw, "://") {
		return false
	}
	clean := strings.TrimPrefix(path.Clean(unescapeImagePath(file)), "/")
	return underAssetsOrAttachmentFolder(clean, attachmentFolder(sp), attachmentAssetsName(sp))
}

// collectLink adds what the link raw of the document at d.rel of sp is of.
func (d *movingDocument) collectLink(a *App, sp *space.Space, raw string) {
	if a.isAttachmentLink(sp, d.rel, raw) || !sp.IsExternal() && attachedDocument(sp, raw) {
		d.urls[raw] = raw
	} else if target, ok := linkedDocument(sp, d.rel, raw); ok {
		if d.links == nil {
			d.links = map[string]string{}
		}
		d.links[raw] = target
	}
}

// followLinks has the links of d to other documents name them from its new
// place. moved returns where a file went that came along. What stayed in
// another space has no address there.
func (d *movingDocument) followLinks(to string, sameSpace bool, moved func(rel string) (string, bool)) {
	for raw, target := range d.links {
		now, went := moved(target)
		if !went && !sameSpace {
			continue
		}
		if !went {
			now = target
		}
		if next, ok := d.urls[raw]; !ok || next == raw {
			d.urls[raw] = linkTo(to, raw, now)
		}
	}
}

// relinkedFiles returns what the addresses of links become in the document
// that is now at rel and was at source, both in sp, after from went to to.
func relinkedFiles(sp *space.Space, source, rel, from, to string, links []string) map[string]string {
	urls := map[string]string{}
	for _, raw := range links {
		target, ok := localLink(source, raw)
		if !ok {
			continue
		}
		rest, went := strings.CutPrefix(target, from)
		if went = went && (rest == "" || rest[0] == '/'); !went && len(target) >= len(from) && strings.EqualFold(target[:len(from)], from) {
			// Where case does not matter, the link led there all the same.
			rest = target[len(from):]
			_, other := existingFile(sp.Root, target)
			went = !other && (rest == "" || rest[0] == '/')
		}
		if went {
			target = to + rest
		} else if source == rel {
			continue
		}
		next := linkTo(rel, raw, target)
		if next == raw {
			continue
		}
		if _, ok := existingFile(sp.Root, target); ok {
			urls[raw] = next
		}
	}
	return urls
}

// linkURLs are the addresses that d links to, with those that were typed in
// its source and are not in the document yet.
func (d *document) linkURLs() []string {
	links := d.ed.LinkURLs()
	if d.sourceHasPendingEdits() {
		editor.ImportMarkdown(d.preview).MapLinks(func(raw string) string {
			if !slices.Contains(links, raw) {
				links = append(links, raw)
			}
			return raw
		})
	}
	return links
}

var linkStart = regexp.MustCompile(`(?i)\]\(|\]:|\bhref\s*=`)

// linksInMarkdown returns the local addresses that links in text may have: all
// that the document has, and maybe some in code or comments. It does not read
// the text as a document, which takes much longer.
func linksInMarkdown(text string) (links []string) {
	for _, at := range linkStart.FindAllStringIndex(text, -1) {
		raw := html.UnescapeString(linkAddress(strings.TrimLeft(text[at[1]:min(len(text), at[1]+4096)], " \t\r\n")))
		if _, ok := localLink("", strings.TrimLeft(raw, `./\`)); ok && !slices.Contains(links, raw) {
			links = append(links, raw)
		}
	}
	return links
}

// linkAddress returns the address that s begins with, as Markdown or an HTML
// attribute has it.
func linkAddress(s string) string {
	if s == "" {
		return ""
	}
	if end := strings.IndexByte(`<"'`, s[0]); end >= 0 {
		address, _, _ := strings.Cut(s[1:], `>"'`[end:end+1])
		return address
	}
	var b strings.Builder
	depth := 0
	for i := 0; i < len(s) && s[i] > ' '; i++ {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s) && strings.IndexByte("()\\", s[i+1]) >= 0:
			i++
		case c == '(':
			depth++
		case c == ')':
			depth--
		}
		if depth < 0 || s[i] == '>' {
			break
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
