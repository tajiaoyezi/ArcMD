package database

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/vault"
)

// Moved is where files and folders of a space went. Titles holds the former
// titles of databases among them that others may be related to by title, with
// the paths of those databases now.
type Moved struct {
	Moves   vault.Moves
	Titles  map[string]string
	records map[string]string // former titles of records in lower case, and their titles now
}

// Target is what a reference to a database is after the move: a path, a path
// without the extension, or a title.
func (m Moved) Target(ref string) string {
	clean := filepath.ToSlash(strings.TrimSpace(ref))
	if clean == "" {
		return ref
	}
	if vault.IsDatabase(clean) {
		if to, ok := m.Moves.Path(clean); ok {
			return to
		}
		return ref
	}
	if to, ok := m.Moves.Path(clean + vault.ExtDatabase); ok {
		return strings.TrimSuffix(to, vault.ExtDatabase)
	}
	if to, ok := m.Titles[clean]; ok {
		return to
	}
	return ref
}

// path is what the path of a file or folder is after the move.
func (m Moved) path(rel string) string {
	to, _ := m.Moves.Path(rel)
	return to
}

// title is what the title of the database at rel is after the move: that of
// its file if it was so before.
func (m Moved) title(rel, title string) string {
	if to, ok := m.Moves.Path(rel); ok && title == vault.Title(rel) {
		return vault.Title(to)
	}
	return title
}

// record is what a reference to a record is after the move. One without a
// folder is a title.
func (m Moved) record(ref string) string {
	inner, link := ref, false
	if strings.LastIndex(ref, "[[") == 0 && strings.HasSuffix(ref, "]]") {
		inner, link = ref[2:len(ref)-2], true
	}
	rest := ""
	if link {
		if i := strings.IndexAny(inner, "#|"); i >= 0 {
			inner, rest = inner[:i], inner[i:]
		}
	}
	clean := filepath.ToSlash(strings.TrimSpace(inner))
	to, ok := "", false
	switch {
	case !strings.Contains(clean, "/"):
		to, ok = m.records[strings.ToLower(clean)]
	case vault.IsMarkdown(clean):
		to, ok = m.Moves.Path(clean)
	default:
		to, ok = m.Moves.Path(clean + ".md")
		to = strings.TrimSuffix(to, ".md")
	}
	if !ok {
		return ref
	}
	if link {
		return "[[" + to + rest + "]]"
	}
	return to
}

// names give what a database knows by name other names: databases, files and
// folders, and records in values.
type names struct{ database, file, record func(string) string }

func (m Moved) names() names { return names{m.Target, m.path, m.record} }

// rename gives s the name and notes whether that is another one.
func rename(s *string, name func(string) string, changed *bool) {
	if to := name(*s); to != *s {
		*s, *changed = to, true
	}
}

func (n names) value(v Value, changed *bool) Value {
	rename(&v.Text, n.record, changed)
	for i, ref := range v.List {
		if to := n.record(ref); to != ref {
			v.List = slices.Clone(v.List) // others may hold the same list
			v.List[i], *changed = to, true
		}
	}
	return v
}

func (n names) props(related map[string]bool, props map[string]Value, changed *bool) {
	for id := range related {
		if v, ok := props[id]; ok {
			props[id] = n.value(v, changed)
		}
	}
}

func (n names) filter(related map[string]bool, g *FilterGroup, changed *bool) {
	if g == nil {
		return
	}
	for i := range g.Rules {
		if related[g.Rules[i].PropertyID] {
			g.Rules[i].Value = n.value(g.Rules[i].Value, changed)
		}
	}
	for i := range g.Groups {
		n.filter(related, &g.Groups[i], changed)
	}
}

func (n names) group(related map[string]bool, g *GroupConfig, changed *bool) {
	if g == nil || !related[g.PropertyID] {
		return
	}
	for _, keys := range [][]string{g.Order, g.Collapsed} {
		for i := range keys {
			rename(&keys[i], n.record, changed)
		}
	}
}

// relations are the IDs of the properties whose values are records.
func (d *Database) relations() map[string]bool {
	related := map[string]bool{}
	for _, p := range d.Properties {
		if p.Type == PropRelation {
			related[p.ID] = true
		}
	}
	return related
}

// rename gives what d knows by name other names, and reports whether that
// changed it: the databases it is related to, the folder it reads, the order
// of its rows, and the records in its values and views.
func (d *Database) rename(n names) (changed bool) {
	for i := range d.Properties {
		if r := d.Properties[i].Relation; r != nil {
			rename(&r.TargetDB, n.database, &changed)
		}
	}
	if dir := strings.Trim(filepath.ToSlash(d.Source.Dir), "/"); dir != "" {
		if to := n.file(dir); to != dir {
			d.Source.Dir, changed = to, true
		}
	}
	related := d.relations()
	for i := range d.Views {
		v := &d.Views[i]
		for j := range v.ManualOrder {
			rename(&v.ManualOrder[j], n.file, &changed)
		}
		n.filter(related, v.Filter, &changed)
		for j := range v.Colors {
			n.filter(related, &v.Colors[j].Filter, &changed)
		}
		n.group(related, v.Group, &changed)
		if v.Board != nil {
			n.group(related, v.Board.SubGroup, &changed)
		}
		if v.Form != nil {
			for _, f := range v.Form.Fields {
				if f.Default != nil && related[f.PropertyID] {
					*f.Default = n.value(*f.Default, &changed)
				}
			}
		}
	}
	for _, t := range d.Templates {
		n.props(related, t.Props, &changed)
	}
	for _, r := range d.InlineRows {
		if r != nil {
			n.props(related, r.Props, &changed)
		}
	}
	return changed
}

// Follow brings the names that d, the database that was at rel before the
// move, has for itself and others up to date. It reports whether that changed
// d.
func (d *Database) Follow(rel string, m Moved) bool {
	if d == nil {
		return false
	}
	changed := d.rename(m.names())
	rename(&d.Title, func(title string) string { return m.title(rel, title) }, &changed)
	return changed
}

// Follow is Database.Follow for an open database, whose records, undo steps
// and own place follow as well. It is in the space at root after the move.
func (s *Store) Follow(root string, m Moved) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return false
	}
	m.records = map[string]string{}
	for _, p := range m.Moves {
		if was, now := vault.Title(p.From), vault.Title(p.To); vault.IsMarkdown(p.From) && was != now {
			m.records[strings.ToLower(was)] = now
		}
	}
	s.history.follow(m, s.dbRel)
	changed := s.renameLocked(m.names())
	rename(&s.db.Title, func(title string) string { return m.title(s.dbRel, title) }, &changed)
	rename(&s.dbRel, m.path, &changed)
	type movedRecord struct {
		rec    *Record
		to     string
		cached fileStatCacheEntry
		known  bool
	}
	var moved []movedRecord
	for _, rec := range s.records {
		if rec == nil || rec.Path == "" {
			continue
		}
		to, ok := m.Moves.Path(rec.Path)
		if !ok {
			continue
		}
		cached, known := s.fileCache[rec.Path]
		moved = append(moved, movedRecord{rec, to, cached, known})
		delete(s.fileCache, rec.Path)
		delete(s.byPath, rec.Path)
		if rec.ID == rec.Path {
			delete(s.byID, rec.ID)
		}
	}
	for _, r := range moved {
		if r.rec.ID == r.rec.Path {
			r.rec.ID = r.to
			s.byID[r.to] = r.rec
		}
		r.rec.Path = r.to
		s.byPath[r.to] = r.rec
		if r.known {
			r.cached.record = r.rec // it may be another one, with the old path
			s.fileCache[r.to] = r.cached
		}
		changed = true
	}
	if root != s.spaceRoot {
		// What it knows of other databases is from the space that it left.
		s.spaceRoot, s.relationResolver, s.relationSyncer, s.guard = root, nil, nil, nil
		clear(s.fileCache)
		changed = true
	}
	if changed {
		clear(s.extCache)
		s.computedRev = 0
		s.bumpRevisionLocked()
	}
	return changed
}

func (s *Store) renameLocked(n names) bool {
	changed := s.db.rename(n)
	if s.db.Source.Type != SourceInline { // else the records are the rows of the database
		related := s.db.relations()
		for _, r := range s.records {
			if r != nil {
				n.props(related, r.Props, &changed)
			}
		}
	}
	if changed {
		s.rebuildPropMap()
	}
	return changed
}

// FollowLinks is the document source after a move: the links in its front
// matter, as the values of relations are, name the same documents. So do the
// paths under the keys of relations, which others write without brackets.
// Links without a folder name a title and stay.
func FollowLinks(source string, m Moved, relations map[string]bool) string {
	return ApplyFrontmatter(source, func(fm *FrontmatterDoc) {
		for i := range fm.entries {
			e := &fm.entries[i]
			if e.key == "" || e.opaque {
				continue
			}
			val, lines := cloneFMValue(e.val), slices.Clone(e.rawLines)
			changed := false
			link := func(s *string) {
				if !relations[e.key] && (!strings.HasPrefix(*s, "[[") || !strings.HasSuffix(*s, "]]")) {
					return
				}
				if to := m.record(*s); to != *s {
					for j := range lines {
						lines[j] = strings.ReplaceAll(lines[j], *s, to)
					}
					*s, changed = to, true
				}
			}
			link(&val.Scalar)
			for j := range val.List {
				link(&val.List[j])
			}
			if !changed {
				continue
			}
			// The entry keeps its form and comments where the new links can
			// stand in it as they are.
			if now := parseFrontmatterLines(lines); len(now) == 1 && now[0].key == e.key && !now[0].opaque && now[0].val.Scalar == val.Scalar && slices.Equal(now[0].val.List, val.List) {
				e.rawLines, e.val = lines, val
				fm.dirty = true
			} else {
				fm.Set(e.key, val)
			}
		}
	})
}
