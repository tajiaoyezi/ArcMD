package app

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
)

// How a page names the database that it shows.
const (
	embedBeside = iota // a path from the folder of the page
	embedPath          // a path from the root of the space
	embedName          // an ID, a title, or a path without the extension
)

// findEmbedded finds the database that target names in the page at page: the
// file there, or else the first of the databases that goes by that name.
func findEmbedded(page, target string, there func(rel string) bool, databases func() []database.SpaceDBInfo) (rel string, how int, ok bool) {
	clean := path.Clean(strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(target)), "/"))
	if clean == "." {
		return "", 0, false
	}
	if vault.IsDatabase(clean) {
		if dir := parentDir(filepath.ToSlash(page)); dir != "" {
			if beside := path.Join(dir, clean); filepath.IsLocal(filepath.FromSlash(beside)) && there(beside) {
				return beside, embedBeside, true
			}
		}
		if filepath.IsLocal(filepath.FromSlash(clean)) && there(clean) {
			return clean, embedPath, true
		}
	}
	for _, db := range databases() {
		if db.ID == target || db.Title == target || db.RelPath == clean || strings.TrimSuffix(db.RelPath, vault.ExtDatabase) == clean {
			return db.RelPath, embedName, true
		}
	}
	return "", 0, false
}

// databaseInMove is a database of the space after a move.
type databaseInMove struct {
	was, rel string // its path before and after the move
	moved    bool
	title    string // before
	db       *database.Database
	live     *document
	page     *embedDBEntry // when only pages show it
	locked   bool          // nothing is written to it
	changed  bool
	dir      string                       // of its records
	titles   map[string]map[string]string // its RelatedTitles
}

// databaseMove is a move as the databases of the space dst follow it. All
// paths are below root, the folder of dst or that of an external database.
type databaseMove struct {
	src, dst  *space.Space
	root      string
	names     database.Moved
	came      vault.Moves     // names.Moves back
	docs      []string        // the documents there are
	there     map[string]bool // the same
	live      map[string]*document
	databases []*databaseInMove
	// The path of a database whose rows got other titles where no file moved,
	// and what that is to links, as in names.Records.
	rowsOf string
	rows   map[string]string
}

// pathBelow is where the file of d is below root.
func (d *document) pathBelow(root string) (string, bool) {
	if !d.space.IsExternal() {
		return d.rel, d.space.Root == root
	}
	in, err := filepath.Rel(root, d.space.ExternalFiles[d.rel])
	return filepath.ToSlash(in), err == nil && filepath.IsLocal(in)
}

// readAgain loads the open document d again when another program wrote it,
// there are no changes here, and the text, old or new, is one that follows a
// move, which would look like a change here. It returns the document in its
// place.
func (a *App) readAgain(d *document, follows func(text string) bool) *document {
	d.waitAsyncSave()
	text, err := readDocSource(d.space, d.rel)
	if err == nil && text != d.diskText && !d.hasUnsavedChanges() && (follows(text) || follows(d.diskText)) {
		a.withDocument(d, func() {
			a.replaceDoc(text)
			d = a.doc
		})
	}
	return d
}

// followDatabases brings the names of files that databases, their records and
// the pages that show them hold up to date after moves from src to dst: in the
// whole space, or when they came from another one, in what came.
func (a *App) followDatabases(src, dst *space.Space, root string, moves vault.Moves) {
	a.invalidatePageDBCache(dst.ID)
	if dst != a.state.ActiveSpace() {
		delete(a.pageTrees, dst.ID)
	}
	if src == dst && !allWent(root, moves) || !databasesKnow(root, moves) {
		return
	}
	m := &databaseMove{src: src, dst: dst, root: root, names: database.Moved{Moves: moves}, came: moves.Back()}
	a.listForMove(m)
	if len(m.databases) == 0 {
		return
	}
	if d := a.dbPeek.dbDoc; a.dbPeek.open && d != nil && slices.ContainsFunc(m.databases, func(f *databaseInMove) bool { return f.live == d }) {
		a.dbPeek.recordID, _ = moves.Path(a.dbPeek.recordID)
	}
	m.followSchemas()
	if !dst.IsExternal() {
		for _, d := range a.residentDocuments() {
			if d.space != dst {
				continue
			}
			for _, view := range d.databaseViews() {
				view.FollowRecords(func(id string) string {
					id, _ = moves.Path(id)
					return id
				})
			}
		}
	}
	wrote := a.followRecordLinks(m)
	wrote = a.writeDatabasesInMove(m) || wrote
	a.invalidatePageDBCache(dst.ID)
	if !dst.IsExternal() {
		wrote = a.followEmbeds(m) || wrote
	}
	if wrote {
		a.refreshSearch()
	}
}

// FollowRows has the relations of other databases follow rows that got other
// titles, as followDatabases does for files.
func (h *appRelationHost) FollowRows(dbRel string, refs map[string]string) {
	a, sp := h.app, h.sp
	m := &databaseMove{src: sp, dst: sp, root: sp.Root, rowsOf: dbRel, rows: refs}
	a.listForMove(m)
	m.followSchemas()
	if !slices.ContainsFunc(m.databases, (*databaseInMove).followsRows) {
		return
	}
	wrote := a.followRecordLinks(m)
	wrote = a.writeDatabasesInMove(m) || wrote
	a.invalidatePageDBCache(sp.ID)
	a.refreshOpenDatabasesExcept(sp.ID, h.src)
	if wrote {
		a.refreshSearch()
	}
}

// followsRows reports whether f has relations to rows that got other titles.
func (f *databaseInMove) followsRows() bool {
	for _, titles := range f.titles {
		if len(titles) > 0 {
			return true
		}
	}
	return false
}

// databasesKnow reports whether databases or pages with them can know by name
// what moved: a page, a database or a folder.
func databasesKnow(root string, moves vault.Moves) bool {
	return slices.ContainsFunc(moves, func(p vault.Moved) bool {
		if isNoteSectionDocument(p.To) || vault.IsDatabase(p.To) {
			return true
		}
		info := statBelow(root, p.To)
		return info != nil && info.IsDir()
	})
}

// allWent reports whether moves are how things are. An event of the file watch
// may come so late that there was another move since.
func allWent(root string, moves vault.Moves) bool {
	for _, p := range moves {
		is, was := statBelow(root, p.To), statBelow(root, p.From)
		if is == nil || was != nil && !os.SameFile(is, was) {
			return false
		}
	}
	return true
}

func statBelow(root, rel string) os.FileInfo {
	full, err := vault.Resolve(root, rel)
	if err != nil {
		return nil
	}
	info, err := os.Stat(full)
	if err != nil {
		return nil
	}
	return info
}

// listForMove finds the documents and databases that can follow m.
func (a *App) listForMove(m *databaseMove) {
	m.there, m.live = map[string]bool{}, map[string]*document{}
	open := a.residentDocuments()
	if a.dbPeek.open && a.dbPeek.dbDoc != nil {
		open = append(open, a.dbPeek.dbDoc)
	}
	for _, d := range open {
		if d.space != m.dst {
			continue
		}
		if rel, ok := d.pathBelow(m.root); ok && m.live[rel] == nil {
			m.live[rel] = d
		}
	}
	if m.dst.IsExternal() {
		// The list has no more than single files. The records that moved are
		// in their folder.
		for _, full := range m.dst.ExternalFiles {
			if vault.IsDatabase(full) && filepath.Dir(full) == m.root {
				m.docs = append(m.docs, filepath.Base(full))
			}
		}
		slices.Sort(m.docs)
		for _, p := range m.names.Moves {
			if vault.IsDocument(p.To) {
				continue
			}
			if full, err := vault.Resolve(m.root, p.To); err == nil {
				records, _ := vault.List(full)
				for _, r := range records {
					m.docs = append(m.docs, path.Join(p.To, r.Path))
				}
			}
		}
	} else if nodes, err := a.treeOf(m.dst); err == nil {
		visitDocNodes(nodes, func(n *vault.Node) bool {
			m.docs = append(m.docs, n.Path)
			return true
		})
	}
	for _, rel := range m.docs {
		m.there[rel] = true
		if !vault.IsDatabase(rel) {
			continue
		}
		was, moved := m.came.Path(rel)
		if !moved && m.src != m.dst {
			continue
		}
		f := &databaseInMove{was: was, rel: rel, moved: moved, live: m.live[rel], locked: !moved && m.dst.IsReadOnly(rel)}
		if f.live != nil && rel != m.rowsOf {
			f.live = a.readAgain(f.live, func(string) bool { return true })
			m.live[rel] = f.live
		}
		if f.live != nil && f.live.isDatabase() && f.live.loadErr == nil {
			f.db = f.live.dbView.Store.Database()
		} else if text, err := vault.Read(m.root, rel); err == nil {
			f.live = nil
			if page := a.embedDBs[m.dst.ID+"\x00"+rel]; page != nil && !moved && m.rowsOf == "" && page.text == text {
				f.page, f.db = page, page.store.Database()
			} else {
				f.db, _ = database.DecodeDatabaseMarkdown(text)
			}
		}
		if f.db != nil {
			f.title = f.db.Title
			m.databases = append(m.databases, f)
		}
	}
}

// followSchemas renames what moved in the databases.
func (m *databaseMove) followSchemas() {
	// As in database.ListSpaceDatabases, the first goes by a title that several have.
	m.names.Titles = map[string]string{}
	named := map[string]bool{}
	for _, info := range m.infos(true) {
		if named[info.Title] {
			continue
		}
		named[info.Title] = true
		if now, moved := m.names.Moves.Path(info.RelPath); moved && info.Title == vault.Title(info.RelPath) && info.Title != vault.Title(now) {
			m.names.Titles[info.Title] = now
		}
	}
	m.names.Records = map[string]map[string]string{}
	retitled := map[string]map[string]string{}
	for _, f := range m.databases {
		if f.was == m.rowsOf {
			retitled[f.was] = m.rows
		} else {
			retitled[f.was] = database.NewStore(m.root, f.was, f.db).Retitled(m.names.Moves, m.docs)
		}
		m.names.Records[f.was] = retitled[f.was]
	}
	for _, info := range m.infos(true) {
		for _, name := range []string{info.ID, info.Title, strings.TrimSuffix(info.RelPath, vault.ExtDatabase)} {
			if _, taken := m.names.Records[name]; !taken {
				m.names.Records[name] = retitled[info.RelPath]
			}
		}
	}
	for _, f := range m.databases {
		if f.rel != m.rowsOf { // whose store has followed its rows itself
			f.titles = f.db.RelatedTitles(f.was, m.names)
		}
		switch {
		case f.locked, m.rows != nil && !f.followsRows():
		case f.live != nil:
			store := f.live.dbView.Store
			if f.changed = store.Follow(m.root, m.names); f.changed || f.moved {
				f.live.dbDirtySnapshot = true
			}
			f.db = store.Database()
		case f.page != nil:
			f.changed = f.page.store.Follow(m.root, m.names)
			f.db = f.page.store.Database()
		default:
			f.changed = f.db.Follow(f.was, m.names)
		}
		f.dir = database.NewStore(m.root, f.rel, f.db).ResolveSourceDir()
	}
}

// infos are the databases as they are, or as they were before the move, in the
// order of database.ListSpaceDatabases.
func (m *databaseMove) infos(before bool) []database.SpaceDBInfo {
	out := make([]database.SpaceDBInfo, 0, len(m.databases))
	for _, f := range m.databases {
		info := database.SpaceDBInfo{RelPath: f.rel, ID: f.db.ID, Title: f.db.Title}
		if before {
			info.RelPath, info.Title = f.was, f.title
		}
		out = append(out, info)
	}
	database.SortSpaceDatabases(out)
	return out
}

// spelled is the path of the database that a disk which ignores case finds at
// rel, now or before the move, and else rel.
func (m *databaseMove) spelled(rel string, before bool) string {
	for _, exact := range []bool{true, false} {
		for _, f := range m.databases {
			is := f.rel
			if before {
				is = f.was
			}
			if is == rel || !exact && strings.EqualFold(is, rel) && m.ignoresCase(f.rel) {
				return is
			}
		}
	}
	return rel
}

// ignoresCase reports whether the disk finds the file rel by other letters too.
func (m *databaseMove) ignoresCase(rel string) bool {
	is, other := statBelow(m.root, rel), statBelow(m.root, strings.ToUpper(rel))
	return is != nil && other != nil && os.SameFile(is, other)
}

// mine reports whether the document rel, which is not open, is to be written.
func (m *databaseMove) mine(rel string) bool {
	_, moved := m.came.Path(rel)
	return moved || m.src == m.dst && !m.dst.IsReadOnly(rel)
}

// followRecordLinks renames the records that moved in the relations of others.
// It reports whether it wrote files.
func (a *App) followRecordLinks(m *databaseMove) (wrote bool) {
	touched := func(f *databaseInMove) bool {
		return m.rowsOf != "" && f.rel == m.rowsOf || slices.ContainsFunc(m.names.Moves, func(p vault.Moved) bool {
			return f.dir == "" || within(p.From, f.dir) || within(p.To, f.dir) || within(f.dir, p.To)
		})
	}
	var related []*databaseInMove // whose records may relate to those that moved
	for _, f := range m.databases {
		if f.db.Source.Type == database.SourceInline {
			continue
		}
		for _, p := range f.db.Properties {
			if p.Type != database.PropRelation || p.Relation == nil {
				continue
			}
			i := slices.IndexFunc(m.databases, func(o *databaseInMove) bool {
				target := p.Relation.TargetDB
				return target == "" && o == f || target != "" && (target == o.rel || target == o.db.ID || target == o.db.Title || target+vault.ExtDatabase == o.rel)
			})
			if i < 0 || touched(m.databases[i]) {
				related = append(related, f)
				break
			}
		}
	}
	// Documents that are records of the same databases follow in the same way.
	type sameRecords struct {
		keys   map[string]map[string]string // of the relations
		closed []string
	}
	groups := map[string]*sameRecords{}
	for _, rel := range m.docs {
		if !vault.IsMarkdown(rel) || vault.IsDatabase(rel) {
			continue
		}
		of, keys := "", map[string]map[string]string{}
		for _, f := range related {
			if f.dir != "" && !within(rel, f.dir) {
				continue
			}
			of += f.rel + "\x00"
			for _, p := range f.db.Properties {
				if titles := f.titles[p.ID]; p.Type == database.PropRelation && (titles != nil || keys[p.Key] == nil) {
					keys[p.Key] = titles
				}
			}
		}
		if of == "" {
			continue
		}
		g := groups[of]
		if g == nil {
			g = &sameRecords{keys: keys}
			groups[of] = g
		}
		if d := m.live[rel]; d != nil {
			follow := func(source string) string { return database.FollowLinks(source, m.names, g.keys) }
			names := func(source string) bool { return follow(source) != source }
			inner := func(frontmatter string) string {
				const open, end = "---\n", "\n---\n"
				if frontmatter == "" {
					return ""
				}
				return strings.TrimSuffix(strings.TrimPrefix(follow(open+frontmatter+end), open), end)
			}
			a.relocateRaw(m, d, rel, names, func(raw string) string { return raw }, inner)
		} else if m.mine(rel) {
			g.closed = append(g.closed, rel)
		}
	}
	for _, g := range groups {
		changed, failed := vault.RewriteAll(m.root, g.closed, func(source string) string { return database.FollowLinks(source, m.names, g.keys) })
		for _, rel := range g.closed {
			if err := failed[rel]; err != nil {
				a.notify("更新 %s 的双链失败。%v", rel, err)
			}
		}
		wrote = wrote || changed > 0
	}
	return wrote
}

// relocateRaw has the page d at rel follow, unless it is locked and stayed
// where it was. Names reports whether a source names something that raw or frontmatter
// would change.
func (a *App) relocateRaw(m *databaseMove, d *document, rel string, names func(source string) bool, raw, frontmatter func(string) string) bool {
	if _, moved := m.came.Path(rel); d.loadErr != nil || !isNoteSectionDocument(d.rel) || !moved && (m.src != m.dst || d.ed.ReadOnly) {
		return false
	}
	d = a.readAgain(d, names)
	source := d.source
	if d.sourceHasPendingEdits() {
		if names(d.sourceEffectiveText()) {
			d.syncSourceToModel()
		} else {
			source = false // what is written there stays as it is
		}
	}
	if !d.ed.RelocateRaw(raw, frontmatter) {
		return false
	}
	if source {
		d.refreshSourceFromModel()
	}
	return true
}

// writeDatabasesInMove brings the tables of the databases up to date, and the
// files of those that are not open. It reports whether it wrote files.
func (a *App) writeDatabasesInMove(m *databaseMove) (wrote bool) {
	var records []database.LiveDoc
	if !m.dst.IsExternal() {
		records = a.liveDocsForSpace(m.dst)
	}
	for _, f := range m.databases {
		if f.live != nil {
			_, _ = f.live.dbView.Store.Refresh(records)
			continue
		}
		if f.page != nil {
			_, _ = f.page.store.Refresh(records)
			if f.changed {
				a.flushCachedDatabaseMarkdown(m.dst, f.page.store)
				wrote = true
			}
			continue
		}
		if f.locked || !f.changed && !f.moved {
			continue
		}
		changed, err := vault.Rewrite(m.root, f.rel, func(text string) (string, error) {
			db, err := database.DecodeDatabaseMarkdown(text)
			if err != nil {
				return "", err
			}
			db.Follow(f.was, m.names)
			store := database.NewStoreOf(text, m.root, f.rel, db)
			if _, err := store.Refresh(records); err != nil {
				return "", err
			}
			return store.EncodeMarkdown(time.Now())
		})
		if err != nil {
			a.notify("保存 %s 失败。%v", path.Base(f.rel), err)
		}
		wrote = wrote || changed
	}
	return wrote
}

// followEmbeds has the pages that show a database still show it, and the links
// in the tables that stand for it in the file lead to its records. It reports
// whether it wrote files.
func (a *App) followEmbeds(m *databaseMove) (wrote bool) {
	databaseMoved := slices.ContainsFunc(m.databases, func(f *databaseInMove) bool { return f.moved })
	names := func(source string) bool { return strings.Contains(source, editor.DatabaseEmbedMark) }
	keep := func(frontmatter string) string { return frontmatter }
	var closed []string
	for _, rel := range m.docs {
		was, moved := m.came.Path(rel)
		if !isNoteSectionDocument(rel) || !databaseMoved && (!moved || parentDir(was) == parentDir(rel)) {
			continue
		}
		if d := m.live[rel]; d != nil {
			a.relocateRaw(m, d, rel, names, a.embedInMove(m, d, was), keep)
		} else if m.mine(rel) {
			closed = append(closed, rel)
		}
	}
	for _, rel := range vault.WithText(m.root, closed, names) {
		text, err := vault.Read(m.root, rel)
		if err != nil {
			continue
		}
		was, _ := m.came.Path(rel)
		d := a.openDoc(m.dst, rel, text, false)
		if !a.relocateRaw(m, d, rel, names, a.embedInMove(m, d, was), keep) {
			continue
		}
		if err := d.save(); err != nil {
			a.notify("保存 %s 失败。%v", path.Base(rel), err)
			continue
		}
		wrote = true
	}
	return wrote
}

// embedInMove returns what a raw block of the page d says after the move. The
// page was at was.
func (a *App) embedInMove(m *databaseMove, d *document, was string) func(raw string) string {
	is := func(rel string) bool { return m.there[rel] || m.spelled(rel, false) != rel }
	// What is there now was there before, unless it came with the move.
	wasThere := func(rel string) bool {
		rel = m.spelled(rel, true)
		if now, moved := m.names.Moves.Path(rel); moved {
			return m.there[now]
		}
		_, came := m.came.Path(rel)
		return m.src == m.dst && m.there[rel] && !came
	}
	before, now := m.infos(true), m.infos(false)
	finds := func(target, rel string) bool {
		found, _, ok := findEmbedded(d.rel, target, is, func() []database.SpaceDBInfo { return now })
		return ok && m.spelled(found, false) == rel
	}
	tables := map[editor.DatabaseEmbedSpec]string{}
	return func(raw string) string {
		spec, table, ok := editor.ParseDatabaseEmbed(raw)
		if !ok || spec.Target == "" {
			return raw
		}
		old, how, ok := findEmbedded(was, spec.Target, wasThere, func() []database.SpaceDBInfo { return before })
		if !ok {
			return raw
		}
		old = m.spelled(old, true)
		rel, moved := m.names.Moves.Path(old)
		if !moved && parentDir(was) == parentDir(d.rel) {
			return raw
		}
		if !finds(spec.Target, rel) {
			beside, _ := slashRel(parentDir(d.rel), rel)
			names := []string{rel, beside}
			switch how {
			case embedBeside:
				names = []string{beside, rel}
			case embedPath:
				if strings.HasPrefix(spec.Target, "/") {
					names[0] = "/" + rel
				}
			case embedName:
				if strings.TrimSuffix(old, vault.ExtDatabase) == spec.Target {
					names = append([]string{strings.TrimSuffix(rel, vault.ExtDatabase)}, names...)
				}
			}
			for _, name := range names {
				if finds(name, rel) {
					spec.Target = name
					break
				}
			}
		}
		if _, ok := tables[spec]; !ok {
			tables[spec] = strings.TrimSpace(a.databaseSnapshotFor(d, spec.Target, spec.ViewID))
		}
		if tables[spec] != "" {
			table = tables[spec]
		}
		return editor.FormatDatabaseEmbed(spec, table)
	}
}

// movedRecords is how the folder with the records of a database moved that
// went as db says, all below root, and whether it did. When another program
// moved only the database, the folder follows it now. linked reports whether
// the links in the records are as their new place needs them already.
func (a *App) movedRecords(sp *space.Space, root string, db vault.Moved) (records vault.Moved, went, linked bool) {
	records = vault.Moved{From: vault.RecordsDir(db.From), To: vault.RecordsDir(db.To)}
	if records.From == "" || records.To == "" || records.From == records.To {
		return records, false, false
	}
	was, is := statBelow(root, records.From), statBelow(root, records.To)
	switch {
	case was == nil || !was.IsDir():
		return records, is != nil && is.IsDir(), false
	case is != nil:
		// Only the case of the name is another, and the folder may still have
		// the old one.
		return records, os.SameFile(was, is) && vault.Spelling(root, records.To) == records.To, false
	case sp.IsExternal() || !allWent(root, vault.Moves{db}):
		return records, false, false
	}
	take := func(root, rel string) (string, bool, error) {
		return records.To, false, vault.MoveAll(root, vault.Moves{records})
	}
	// Elsewhere the pictures of the records need other paths, which takes that
	// all is saved.
	if a.autosaveEnabled() && parentDir(records.From) != parentDir(records.To) {
		if _, err := a.relocate(sp, records.From, sp, take); err == nil {
			return records, true, true
		}
	}
	a.releasePDFHandles(sp, records.From)
	if _, _, err := take(root, records.From); err != nil {
		a.reopenResidentPDFs(sp, records.From)
		a.notify("移动 %s 失败。%v", path.Base(records.From), err)
		return records, false, false
	}
	return records, true, false
}

// movedAcross has all that is kept by path follow what relocate took from src
// to dst, except for the names in databases. It reports whether the document
// shown went along. An error means that originals on another disk could not be
// moved to the trash.
func (a *App) movedAcross(src *space.Space, rel string, dst *space.Space, went relocated) (shown bool, err error) {
	if went.copied {
		root, _, _ := fileLocation(src, rel)
		for _, m := range went.disk {
			full, trashErr := vault.Resolve(root, m.From)
			if trashErr == nil {
				trashErr = a.trashDocOrItem(src, m.From, full)
			}
			if trashErr != nil {
				err = trashErr
			}
		}
	}
	for _, m := range went.named {
		shown = shown || a.split == nil && a.doc != nil && a.doc.space == src && within(a.doc.rel, m.From)
		a.state.MovedAcross(src.ID, m.From, dst.ID, m.To)
		if a.dragGrab.active && a.dragGrab.space == src.ID && a.dragGrab.rel == m.From {
			a.dragGrab.space, a.dragGrab.rel = dst.ID, m.To
		}
		if src.IsExternal() {
			delete(src.ExternalFiles, m.From)
			delete(src.TemporaryExternal, m.From)
		}
		a.followOpen(src.ID, m.From, dst.ID, m.To)
		a.followCopied(src.ID, m.From, dst.ID, m.To)
		a.followSplitPaths(src.ID, m.From, dst.ID, m.To)
	}
	return shown, err
}

// withoutRecords leaves out what goes along with a database in group.
func withoutRecords(group []string) []string {
	return slices.DeleteFunc(slices.Clone(group), func(rel string) bool {
		return slices.ContainsFunc(group, func(other string) bool {
			return vault.IsDatabase(other) && within(rel, vault.RecordsDir(other))
		})
	})
}
