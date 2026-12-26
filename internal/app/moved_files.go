package app

import (
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/wiki"
)

// Pictures, PDFs, books and boards that a document shows follow their files as
// those of its links do. But resolveSpaceImage finds them in more ways than by
// the path from the folder of the document, so what an address was of has to be
// found out in the same ways, with every file still where it was.

// movedFiles tells what addresses become after files went along moves. Within
// one space, src and dst are both that one.
type movedFiles struct {
	src, dst space.Space // as they were before the moves, and as they are
	from, to string      // the folders that paths are below
	moves    vault.Moves
	names    map[string]bool    // of the files that moved, in lower case
	was, is  []string           // all files, once a name is looked for everywhere
	seen     map[[2]string]bool // whether there is a file, by root and path, where none come or go meanwhile
}

func newMovedFiles(src *space.Space, from string, dst *space.Space, to string, moves vault.Moves) *movedFiles {
	m := &movedFiles{src: *src, dst: *dst, from: from, to: to, moves: moves}
	if from == to {
		m.src.AttachmentsDir, _ = moves.Back().Path(src.AttachmentsDir)
		m.dst.AttachmentsDir, _ = moves.Path(dst.AttachmentsDir)
	}
	return m
}

// went returns the path now of the file that was at rel, and whether it moved.
func (m *movedFiles) went(rel string) (string, bool) {
	if now, ok := m.moves.Path(rel); ok {
		return now, true
	}
	for _, p := range m.moves {
		// Where case does not matter, an address led there all the same.
		if len(rel) >= len(p.From) && strings.EqualFold(rel[:len(p.From)], p.From) && (len(rel) == len(p.From) || rel[len(p.From)] == '/') {
			if _, other := existingFile(m.from, rel); !other {
				return p.To + rel[len(p.From):], true
			}
		}
	}
	return rel, false
}

func (m *movedFiles) exists(rel string) bool { return m.isFile(m.to, rel) }

func (m *movedFiles) isFile(root, rel string) bool {
	key := [2]string{root, rel}
	ok, known := m.seen[key]
	if !known {
		_, ok = existingFile(root, rel)
		if m.seen != nil {
			m.seen[key] = ok
		}
	}
	return ok
}

// existed reports whether there was a file at rel before the moves.
func (m *movedFiles) existed(rel string) bool {
	if now, ok := m.went(rel); ok {
		return m.exists(now)
	}
	if _, came := m.moves.Back().Path(rel); came && m.from == m.to {
		return false
	}
	return m.isFile(m.from, rel)
}

// The ways to find a file, the first of which counts.
const (
	fromDocument = iota
	fromRoot
	byName
)

// find returns the file that the address raw leads to in the document at rel,
// as resolveSpaceImage finds it: before the moves, or now.
func (m *movedFiles) find(rel, raw string, before bool) (file string, way int, ok bool) {
	sp, exists := &m.dst, m.exists
	if before {
		sp, exists = &m.src, m.existed
	}
	name := addressedFile(raw)
	clean, ok := normalizeRelativeRef(strings.TrimPrefix(name, "/"))
	if !ok {
		return "", 0, false
	}
	first := func(files ...string) bool {
		for _, f := range files {
			if f = path.Clean(f); f != "." && f != ".." && !strings.HasPrefix(f, "../") && exists(f) {
				file = f
				return true
			}
		}
		return false
	}
	if !strings.HasPrefix(name, "/") && first(path.Join(parentDir(rel), clean)) {
		return file, fromDocument, true
	}
	if sp.IsExternal() {
		return "", 0, false
	}
	if !hasParentSegment(clean) && first(clean) {
		return file, fromRoot, true
	}
	if folder := attachmentFolder(sp); folder != "" {
		if first(attachmentCandidates(sp, rel, clean)...) || first(m.named(folder, path.Base(clean), before)...) {
			return file, byName, true
		}
	}
	if !strings.Contains(clean, "/") && (first(bareNameCandidates(sp, rel, clean)...) || first(m.named(".", clean, before)...)) {
		return file, byName, true
	}
	return "", 0, false
}

// addressedFile is the path in the address raw of a picture.
func addressedFile(raw string) string {
	file, _, _ := strings.Cut(raw, "#")
	return strings.ReplaceAll(unescapeImagePath(file), `\`, "/")
}

// named returns the files called name anywhere below folder, in the order of
// findInAttachmentFolder.
func (m *movedFiles) named(folder, name string, before bool) (found []string) {
	if m.is == nil {
		m.is = filesBelow(m.to)
		m.was = m.is
		if m.from != m.to {
			m.was = filesBelow(m.from)
		}
		back := m.moves.Back()
		m.was = slices.Clone(m.was)
		if m.from == m.to {
			m.was = slices.DeleteFunc(m.was, func(f string) bool { _, came := back.Path(f); return came })
		}
		for _, f := range m.is {
			if old, came := back.Path(f); came {
				m.was = append(m.was, old)
			}
		}
	}
	files := m.is
	if before {
		files = m.was
	}
	for _, f := range files {
		if strings.EqualFold(path.Base(f), name) && (folder == "." || strings.HasPrefix(f, folder+"/")) {
			found = append(found, f)
		}
	}
	slices.SortFunc(found, func(a, b string) int {
		if exact := path.Base(a) == name; exact != (path.Base(b) == name) {
			if exact {
				return -1
			}
			return 1
		}
		if diff := strings.Count(a, "/") - strings.Count(b, "/"); diff != 0 {
			return diff
		}
		return strings.Compare(a, b)
	})
	return found
}

// filesBelow lists the files that findSpaceAttachment looks through.
func filesBelow(root string) (files []string) {
	_ = filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		hidden := p != root && (strings.HasPrefix(filepath.Base(p), ".") || filepath.Base(p) == "node_modules")
		switch {
		case err != nil:
		case e.IsDir() && hidden:
			return filepath.SkipDir
		case !e.IsDir() && !hidden:
			if rel, err := filepath.Rel(root, p); err == nil {
				files = append(files, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	return files
}

// mayBeOf reports whether raw has the name of a file that moved, or that it has
// now, so that raw could lead there by mistake. It does not look at the disk for
// every address: a space can have thousands of pictures.
func (m *movedFiles) mayBeOf(raw string) bool {
	if m.names == nil {
		m.names = map[string]bool{}
		for _, p := range m.moves {
			m.names[strings.ToLower(path.Base(p.From))] = true
			m.names[strings.ToLower(path.Base(p.To))] = true
			if full, err := vault.Resolve(m.to, p.To); err == nil && isDir(full) {
				for _, f := range filesBelow(full) {
					m.names[strings.ToLower(path.Base(f))] = true
				}
			}
		}
	}
	return m.names[strings.ToLower(path.Base(addressedFile(raw)))]
}

// image returns the address of what the address raw of a picture, a PDF, a book
// or a board was of, for the document that is at rel now and was at source. It
// is not ok when that was no file, or one that stayed in another space.
func (m *movedFiles) image(source, rel, raw string) (next string, ok bool) {
	if _, _, section := wiki.ParseSectionRef(raw); section || strings.Contains(raw, "://") {
		return raw, false
	}
	was, way, ok := m.find(source, raw, true)
	if !ok {
		return raw, false
	}
	target, went := m.went(was)
	if !went && m.from != m.to {
		return raw, false
	}
	leads := func(raw string) bool {
		file, now, ok := m.find(rel, raw, false)
		return ok && file == target && now <= way
	}
	if leads(raw) {
		return raw, true
	}
	file, fragment, hasFragment := strings.Cut(raw, "#")
	switch name := addressedFile(raw); {
	case way == fromRoot && name[0] != '/':
		next = escapeImagePath(target)
	case way == byName && !strings.Contains(name, "/"):
		next = escapeImagePath(path.Base(target))
	}
	if next == "" || !leads(next) {
		next, _, _ = strings.Cut(linkTo(rel, raw, target), "#")
	}
	// Others that read ![[my plan.pdf]] do not know of escapes in it.
	if plain := unescapeImagePath(next); strings.Contains(file, " ") && !strings.ContainsAny(plain, "%#?|[]()<>\"'\\`") {
		next = plain
	}
	if hasFragment {
		next += "#" + fragment
	}
	return next, true
}

// images returns which of the addresses raws become others, as image does. Many
// documents can show the same files, and each look at the disk takes a while.
func (m *movedFiles) images(source, rel string, raws []string) map[string]string {
	urls := map[string]string{}
	if m.seen == nil {
		m.seen = map[[2]string]bool{}
	}
	for _, raw := range raws {
		if source == rel && !m.mayBeOf(raw) {
			continue
		}
		if next, ok := m.image(source, rel, raw); ok && next != raw {
			urls[raw] = next
		}
	}
	return urls
}

// links is images for the addresses of ordinary links.
func (m *movedFiles) links(source, rel string, raws []string) map[string]string {
	urls := map[string]string{}
	for _, raw := range raws {
		target, ok := localLink(source, raw)
		if !ok {
			continue
		}
		target, went := m.went(target)
		if !went && source == rel {
			continue
		}
		if next := linkTo(rel, raw, target); next != raw && m.exists(target) {
			urls[raw] = next
		}
	}
	return urls
}

// validCover gives the cover of the document at rel, which cannot have ../ in
// its address, one from the root of the space where urls has such a one for it.
func validCover(rel, cover string, urls map[string]string) {
	if next, ok := urls[cover]; ok && !model.ValidCover(next) {
		if file, ok := localLink(rel, next); ok {
			urls[cover] = escapeImagePath(file)
		}
	}
}
