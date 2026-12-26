package wiki

import (
	"path"
	"strings"
)

// Page identifies a document in the space tree. Title is the file name
// without the document extension (which may have several components).
type Page struct {
	Space, Path, Title string
}

func (p Page) Stem() string {
	return strings.TrimSuffix(p.Path, path.Base(p.Path)) + p.Title
}

// Resolve selects one destination for both navigation and backlinks.
// Pages are grouped in saved space order. A bare name keeps the historical
// source-space preference and lexical tie-break, even next to a namesake.
// Paths are looked up beside the source first, then from the space root.
// A leading slash anchors the lookup. Only known pages can ever be returned.
func Resolve(pages []Page, sourceSpace, sourcePath, target string) (Page, bool) {
	target = strings.TrimSpace(target)
	if target == "" || strings.Contains(target, `\`) {
		return Page{}, false
	}
	qualified := strings.Contains(target, "/")
	scope := sourceSpace
	if strings.HasPrefix(target, "//") {
		var ok bool
		scope, target, ok = strings.Cut(target[2:], "/")
		if !ok || scope == "" {
			return Page{}, false
		}
		target = "/" + target
	}
	root := strings.TrimPrefix(target, "/")
	if root == "" || strings.HasPrefix(root, "/") || strings.HasSuffix(root, "/") {
		return Page{}, false
	}
	local := root
	if !strings.HasPrefix(target, "/") && (qualified || strings.Contains(target, ".")) {
		local = path.Join(path.Dir(sourcePath), root)
	}
	var best Page
	bestRank := -1
	for _, p := range pages {
		var rank int
		switch {
		case !qualified && Same(p.Title, target):
			rank = 0
			if p.Space != sourceSpace {
				rank = 1
			}
		case p.Space != scope:
			continue
		case Same(p.Path, local):
			rank = 2
		case qualified && Same(p.Stem(), local):
			rank = 3
		case Same(p.Path, root):
			rank = 4
		case qualified && Same(p.Stem(), root):
			rank = 5
		default:
			continue
		}
		if bestRank < 0 || rank < bestRank || rank == bestRank && p.Space == best.Space && p.Path < best.Path {
			best, bestRank = p, rank
		}
	}
	return best, bestRank >= 0
}

// Reference returns an unambiguous path for completion. Prefer portable
// space-local paths. Keep the extension if two formats share a stem.
func (p Page) Reference(pages []Page, sourceSpace, sourcePath string) string {
	prefix := "/"
	if p.Space != sourceSpace {
		prefix = "//" + p.Space + "/"
	}
	stem := p.Stem()
	if p.Space == sourceSpace && strings.Contains(stem, "/") {
		if rel, ok := strings.CutPrefix(stem, path.Dir(sourcePath)+"/"); ok && strings.Contains(rel, "/") {
			if got, ok := Resolve(pages, sourceSpace, sourcePath, rel); ok && got == p {
				return rel
			}
		}
		if got, ok := Resolve(pages, sourceSpace, sourcePath, stem); ok && got == p {
			return stem
		}
	}
	if got, ok := Resolve(pages, sourceSpace, sourcePath, prefix+stem); ok && got == p {
		return prefix + stem
	}
	return prefix + p.Path
}

// Catalog narrows repeated lookups (for example when renaming a folder)
// to the pages sharing a title or exact filename, in space order.
type Catalog map[string][]Page

func (c Catalog) Add(p Page) {
	for _, name := range []string{p.Title, path.Base(p.Path)} {
		key := strings.ToLower(name)
		c[key] = append(c[key], p)
	}
}

func (c Catalog) Candidates(target string) []Page {
	return c[strings.ToLower(path.Base(strings.TrimSpace(target)))]
}

func (c Catalog) Resolve(space, source, target string) (Page, bool) {
	return Resolve(c.Candidates(target), space, source, target)
}
