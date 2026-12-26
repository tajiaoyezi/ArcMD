package app

import (
	"slices"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/plugin"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
)

// renumberedNotice tells of records that got another number, as one from
// another device has theirs.
func renumberedNotice(n int) string {
	return gitPlural("有 %d 条记录的编号重复，已换成新编号", n)
}

// numberApart gives records that the cloud did not have before a sync, or had
// with another number, new ones where it brought others with the same. So only
// the device that gave a record its number changes it, and the record that was
// in the cloud with it first keeps it.
func (a *App) numberApart(files *plugin.FolderSpaces) {
	brought := map[string][]string{} // by the space
	for _, f := range files.Touched() {
		if vault.IsMarkdown(f.Path) && !vault.IsDatabase(f.Path) {
			brought[f.SpaceID] = append(brought[f.SpaceID], f.Path)
		}
	}
	for id, rels := range brought {
		sp := a.state.Get(id)
		if sp == nil || sp.IsExternal() {
			continue
		}
		root := sp.Root
		a.inBackground(func() func() {
			records := sharedNumbers(root, rels, func(n database.Numbering, rel, text string) bool {
				was, changed := files.SyncedText(id, rel)
				return !files.WasSynced(id, rel) || changed && n.Changed(was, text)
			})
			return func() {
				if sp := a.state.Get(id); sp != nil && sp.Root == root && len(records) > 0 {
					a.renumber(sp, records)
				}
			}
		})
	}
}

// sharedNumbers finds new numbers for records under root that are not among
// those a sync brought and have the number of one it brought. isNew reports
// whether the cloud did not know the number of a record.
func sharedNumbers(root string, brought []string, isNew func(n database.Numbering, rel, text string) bool) (records []database.Renumbered) {
	texts := map[string]string{}
	text := func(rel string) string {
		known, ok := texts[rel]
		if !ok {
			known, _ = vault.Read(root, rel) // it may be gone since
			texts[rel] = known
		}
		return known
	}
	dbs, _ := database.ListSpaceDatabases(root)
	for _, db := range dbs {
		file := text(db.RelPath)
		numbering, ok := database.NumberingOf(db.RelPath, file)
		if !ok {
			continue
		}
		came := slices.DeleteFunc(slices.Clone(brought), func(rel string) bool { return !numbering.Has(rel) || text(rel) == "" })
		if len(came) == 0 {
			continue
		}
		store, err := database.OpenText(root, db.RelPath, file, nil)
		if err != nil {
			continue
		}
		var all, own []string
		for _, r := range store.Records() {
			all = append(all, r.Path)
			if !slices.Contains(came, r.Path) && isNew(numbering, r.Path, text(r.Path)) {
				own = append(own, r.Path)
			}
		}
		one := func(rels []string) func(string) string {
			return func(rel string) string {
				if slices.Contains(rels, rel) {
					return text(rel)
				}
				return ""
			}
		}
		records = append(records, numbering.Apart(slices.Concat(came, own), all, text, one(came), one(own))...)
	}
	return records
}

// renumber writes the new numbers of records into their files. A record that is
// locked keeps the one it has, and so does one that was changed since.
func (a *App) renumber(sp *space.Space, records []database.Renumbered) {
	changed := 0
	for _, r := range records {
		written := false
		apply := func(fm *database.FrontmatterDoc) { written = r.Apply(fm) }
		d := a.residentDocument(sp.ID, r.Path)
		switch {
		case (&appRelationHost{app: a, sp: sp}).RecordReadOnly(r.Path):
			continue
		case d != nil && d.loadErr == nil && d.ed != nil:
			wasDirty := d.hasUnsavedChanges()
			d.changeProperties(apply, "")
			if written && (a.autosaveEnabled() || !wasDirty) && !d.ed.Composing() {
				_ = d.write(false)
			}
		default:
			if _, err := vault.Rewrite(sp.Root, r.Path, func(text string) (string, error) {
				return database.ApplyFrontmatter(text, apply), nil
			}); err != nil {
				continue
			}
		}
		if written {
			changed++
		}
	}
	if changed == 0 {
		return
	}
	a.refreshOpenDatabases(sp.ID)
	a.refreshSearch()
	a.onDocumentSaved(sp.ID)
	a.notify("%s", renumberedNotice(changed))
	a.modelChanged()
}
