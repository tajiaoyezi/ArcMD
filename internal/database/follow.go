package database

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/vault"
)

// Moved is where files and folders of a space went. Titles holds the former
// titles of databases among them that others may be related to by title, with
// the paths of those databases now. Records holds what Store.Retitled says of
// each database, by all that relations call it before the move, or what leads
// to its rows now by what did before.
type Moved struct {
	Moves   vault.Moves
	Titles  map[string]string
	Records map[string]map[string]string
	related map[string]map[string]string // the Records of the relations of the store that follows, by their IDs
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
// folder is a title and stays.
func (m Moved) record(ref string) string { return m.link(ref, nil) }

// link is record where titles are those of the Records of the database that ref
// is a record of.
func (m Moved) link(ref string, titles map[string]string) string {
	name, rest, link := m.linked(ref, titles)
	if link {
		return "[[" + name + rest + "]]"
	}
	return name
}

// linked has the parts of link: the name of the record, what a link has after
// that, and whether ref is a link.
func (m Moved) linked(ref string, titles map[string]string) (name, rest string, link bool) {
	name = ref
	if strings.LastIndex(ref, "[[") == 0 && strings.HasSuffix(ref, "]]") {
		name, link = ref[2:len(ref)-2], true
	}
	titled := func(title string) (string, bool) {
		title = strings.TrimSpace(title)
		to, ok := titles[title]
		if !ok {
			to, ok = titles[strings.ToLower(title)]
		}
		return to, ok
	}
	if to, ok := titled(name); ok { // it may have any of the characters below
		return to, "", link
	}
	if link {
		if i := strings.IndexAny(name, "#|"); i >= 0 {
			name, rest = name[:i], name[i:]
		}
	}
	clean := filepath.ToSlash(strings.TrimSpace(name))
	to, ok := "", false
	switch {
	case !strings.Contains(clean, "/"):
		to, ok = titled(clean)
	case vault.IsMarkdown(clean):
		to, ok = m.Moves.Path(clean)
	default:
		to, ok = m.Moves.Path(clean + ".md")
		to = strings.TrimSuffix(to, ".md")
	}
	if ok {
		name = to
	}
	return name, rest, link
}

// names give what a database knows by name other names: databases, files and
// folders, and records in the values of the relation with the ID prop.
type names struct {
	database, file func(string) string
	record         func(prop, ref string) string
}

func (m Moved) names() names { return names{m.Target, m.path, m.recordOf} }

func (m Moved) recordOf(prop, ref string) string { return m.link(ref, m.related[prop]) }

// rename gives s the name and notes whether that is another one.
func rename(s *string, name func(string) string, changed *bool) {
	if to := name(*s); to != *s {
		*s, *changed = to, true
	}
}

func (n names) value(prop string, v Value, changed *bool) Value {
	rename(&v.Text, func(ref string) string { return n.record(prop, ref) }, changed)
	for i, ref := range v.List {
		if to := n.record(prop, ref); to != ref {
			v.List = slices.Clone(v.List) // others may hold the same list
			v.List[i], *changed = to, true
		}
	}
	return v
}

func (n names) props(related map[string]bool, props map[string]Value, changed *bool) {
	for id := range related {
		if v, ok := props[id]; ok {
			props[id] = n.value(id, v, changed)
		}
	}
}

func (n names) filter(related map[string]bool, g *FilterGroup, changed *bool) {
	if g == nil {
		return
	}
	for i := range g.Rules {
		if id := g.Rules[i].PropertyID; related[id] {
			g.Rules[i].Value = n.value(id, g.Rules[i].Value, changed)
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
			rename(&keys[i], func(ref string) string { return n.record(g.PropertyID, ref) }, changed)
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
					*f.Default = n.value(f.PropertyID, *f.Default, &changed)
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
	m.related = d.RelatedTitles(rel, m)
	changed := d.rename(m.names())
	rename(&d.Title, func(title string) string { return m.title(rel, title) }, &changed)
	return changed
}

// RelatedTitles are the m.Records that the relations of d, the database that
// was at rel before the move, may name, by the IDs of the relations.
func (d *Database) RelatedTitles(rel string, m Moved) map[string]map[string]string {
	related := map[string]map[string]string{}
	for _, p := range d.Properties {
		if p.Type != PropRelation || p.Relation == nil {
			continue
		}
		target := filepath.ToSlash(strings.TrimSpace(p.Relation.TargetDB))
		if target == "" {
			target = rel
		}
		related[p.ID] = m.Records[target]
	}
	return related
}

// Retitled are the former titles, in lower case, of the records of s that have
// another one after moves, with the new ones. Documents are all there are now.
// A title that a record has which stayed is that of this one.
func (s *Store) Retitled(moves vault.Moves, documents []string) map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	back := moves.Back()
	stayed := slices.DeleteFunc(slices.Clone(documents), func(rel string) bool {
		_, came := back.Path(rel)
		return came
	})
	return s.retitledLocked(moves, stayed)
}

func (s *Store) retitledLocked(moves vault.Moves, paths []string) map[string]string {
	if s.db == nil || s.isInlineLocked() {
		return nil
	}
	dir, recursive := s.resolveSourceDirLocked(), s.db.Source.Type == SourceSpace || s.db.Source.Recursive
	titles := map[string]string{}
	for _, p := range moves {
		was, now := vault.Title(p.From), vault.Title(p.To)
		if !vault.IsMarkdown(p.From) || was == now || !pathInsideSource(p.From, dir, recursive) {
			continue
		}
		if !slices.ContainsFunc(paths, func(rel string) bool {
			return rel != p.From && strings.EqualFold(vault.Title(rel), was) && pathInsideSource(rel, dir, recursive)
		}) {
			titles[strings.ToLower(was)] = now
		}
	}
	return titles
}

// Follow is Database.Follow for an open database, whose records, undo steps
// and own place follow as well. It is in the space at root after the move.
func (s *Store) Follow(root string, m Moved) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return false
	}
	m.related = s.db.RelatedTitles(s.dbRel, m)
	var paths []string
	for _, rec := range s.records {
		if rec != nil {
			paths = append(paths, rec.Path)
		}
	}
	own := s.retitledLocked(m.Moves, paths)
	for _, p := range s.db.Properties {
		if p.Type == PropRelation && (p.Relation == nil || s.isSelfTargetLocked(p.Relation.TargetDB)) {
			m.related[p.ID] = own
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
// Links without a folder name a title. They stay, except for those under the
// keys of relations to the titles there.
func FollowLinks(source string, m Moved, relations map[string]map[string]string) string {
	return ApplyFrontmatter(source, func(fm *FrontmatterDoc) {
		for i := range fm.entries {
			e := &fm.entries[i]
			if e.key == "" || e.opaque {
				continue
			}
			val, lines := cloneFMValue(e.val), slices.Clone(e.rawLines)
			changed := false
			link := func(s *string) {
				titles, related := relations[e.key]
				if !related && (!strings.HasPrefix(*s, "[[") || !strings.HasSuffix(*s, "]]")) {
					return
				}
				if to := m.link(*s, titles); to != *s {
					if name, _, _ := m.linked(*s, titles); related && !fitsLink(name) {
						to = name
					}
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

// rowTitle is the title of a row at some time.
type rowTitle struct{ id, title string }

// rowTitlesLocked are the titles of the rows for followRowsLocked, or nil where
// the records are files, which links know by their paths.
func (s *Store) rowTitlesLocked() []rowTitle {
	if !s.isInlineLocked() {
		return nil
	}
	return titlesOf(s.records)
}

func titlesOf(records []*Record) []rowTitle {
	titles := make([]rowTitle, 0, len(records))
	for _, r := range records {
		if r != nil && r.Path == "" {
			titles = append(titles, rowTitle{r.ID, r.Title})
		}
	}
	return titles
}

// linkRefs are the LinkRefs of all records, by their IDs.
func linkRefs(records []*Record) map[string]string {
	refs := make(map[string]string, len(records))
	for _, r := range records {
		if r != nil && r.Path != "" {
			refs[r.ID] = RecordLinkRef(r)
		}
	}
	for id, ref := range rowRefs(titlesOf(records)) {
		refs[id] = ref
	}
	return refs
}

func rowRefs(rows []rowTitle) map[string]string {
	refs, taken := make(map[string]string, len(rows)), make(map[string]bool, len(rows))
	for _, r := range rows {
		key := strings.ToLower(r.title)
		if refs[r.id] = r.title; key == "" || taken[key] {
			refs[r.id] = r.id
		}
		taken[key] = true
	}
	return refs
}

// followRowsLocked has the links to the rows of s lead to the same ones after
// rows got other titles, went or came back. Was are the titles before that. The
// relations of s with itself follow now, and those of other databases when the
// operation ends.
func (s *Store) followRowsLocked(was []rowTitle) {
	if was == nil {
		return
	}
	refs := movedRefs(was, titlesOf(s.records))
	if refs == nil {
		return
	}
	stays := func(name string) string { return name }
	s.renameLocked(names{stays, stays, func(prop, ref string) string {
		if r := s.propMap[prop].Relation; r != nil && !s.isSelfTargetLocked(r.TargetDB) {
			return ref
		}
		return Moved{}.link(ref, refs)
	}})
	for i := range s.relinked {
		s.relinked[i].ref = Moved{}.link(s.relinked[i].ref, refs)
	}
	s.renamed = append(s.renamed, refs)
}

// movedRefs is what leads to rows now by what did before, or nil where all
// links stay. It has titles as they are and in lower case.
func movedRefs(was, now []rowTitle) map[string]string {
	type rows struct{ was, now []rowTitle }
	named := map[string]*rows{} // by their titles in lower case
	group := func(title string) *rows {
		key := strings.ToLower(title)
		if named[key] == nil {
			named[key] = &rows{}
		}
		return named[key]
	}
	for _, r := range was {
		g := group(r.title)
		g.was = append(g.was, r)
	}
	for _, r := range now {
		g := group(r.title)
		g.now = append(g.now, r)
	}
	before, after, refs, moved := rowRefs(was), rowRefs(now), map[string]string{}, false
	note := func(ref, to string) {
		refs[ref] = to
		moved = moved || ref != to
	}
	for key, g := range named {
		if key == "" || slices.Equal(g.was, g.now) {
			continue
		}
		for i, r := range g.was {
			if at := slices.IndexFunc(g.was, func(o rowTitle) bool { return o.title == r.title }); at < i {
				continue // which has the title
			}
			to, there := after[r.id]
			switch {
			case there:
			case len(g.now) > 0:
				to = r.id // the title would lead to another row
			default:
				to = r.title // for the row to come back, or one with the title
			}
			note(r.title, to)
			if i == 0 && !slices.ContainsFunc(g.was, func(o rowTitle) bool { return o.title == key }) {
				refs[key] = to
			}
		}
	}
	for _, r := range now {
		ref, there := before[r.id]
		if to := after[r.id]; to != r.id && (there && ref == r.id || !there && len(group(r.title).was) > 0) {
			note(r.id, to)
		}
	}
	if !moved {
		return nil
	}
	return refs
}

// joinRefs is what leads to rows after several changes of their titles, each of
// which is what movedRefs says.
func joinRefs(changes []map[string]string) map[string]string {
	if len(changes) == 0 {
		return nil
	}
	refs := changes[0]
	for _, next := range changes[1:] {
		joined := make(map[string]string, len(refs)+len(next))
		for _, known := range []map[string]string{refs, next} {
			for ref := range known {
				joined[ref] = Moved{}.link(Moved{}.link(ref, refs), next)
			}
		}
		refs = joined
	}
	return refs
}

// LinkTitle is the title of the record that ref, a value of the relation prop,
// leads to by its path or by an ID of NewID, or "" if it does neither.
func (s *Store) LinkTitle(prop Property, ref string) string {
	if prop.Type != PropRelation {
		return ""
	}
	target := ""
	if prop.Relation != nil {
		target = prop.Relation.TargetDB
	}
	s.cacheMu.RLock()
	titles, known := s.rowTitles[target]
	title := titles[ref]
	s.cacheMu.RUnlock()
	if known {
		return title
	}
	titles = map[string]string{}
	if _, records, err := s.ResolveTargetDatabase(target); err == nil {
		for _, r := range records {
			switch {
			case r == nil:
			case r.Path != "":
				titles[RecordLinkRef(r)] = r.Title
			case len(r.ID) == 24 && strings.Trim(r.ID, "0123456789abcdef") == "":
				titles[r.ID] = r.Title
			}
		}
	}
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if s.rowTitles == nil {
		s.rowTitles = map[string]map[string]string{}
	}
	s.rowTitles[target] = titles
	return titles[ref]
}
