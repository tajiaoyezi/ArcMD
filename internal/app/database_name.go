package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
)

// isUntitledRecord reports whether a file has the name of a new record that has
// no title yet, whatever language the interface showed when it was made.
func isUntitledRecord(name string) bool {
	return isUntitled(name) || slices.ContainsFunc([]string{"未命名记录", "未命名記錄", "Untitled"}, func(base string) bool { return isNumbered(name, base) })
}

// isNewRecord reports whether d is a record that was edited here and whose file
// has no name of its own yet. Looking at a record names no file.
func (a *App) isNewRecord(d *document) bool {
	if !isUntitledRecord(vault.Title(d.rel)) || d.ed.Version()+d.sourceVersion == 0 {
		return false
	}
	store, _, _ := a.owningDatabaseFor(d)
	return store != nil
}

// nameRecords has the files of the records at rels, which were edited in a view
// of store, get the names of their titles unless they have names already. Two
// devices would otherwise give the records that each of them makes one file.
func (a *App) nameRecords(sp *space.Space, store *database.Store, rels []string) {
	if sp == nil || sp.IsExternal() {
		return
	}
	for _, rel := range rels {
		rec := store.RecordByPath(rel)
		if rec == nil || !isUntitledRecord(vault.Title(rec.Path)) {
			continue
		}
		if a.recordNames == nil {
			a.recordNames = map[place]string{}
		}
		a.recordNames[place{sp.ID, rec.Path}] = rec.Title
	}
}

// giveRecordNames renames the files that nameRecords was told of, once nothing
// is written in the views on the screen, which show the records by their files.
func (a *App) giveRecordNames() {
	if len(a.recordNames) == 0 {
		return
	}
	if a.writesInDatabase() {
		a.wakeModelAfter(time.Second)
		return
	}
	for p, title := range a.recordNames {
		sp := a.state.Get(p.space)
		title = cleanDocTitle(title)
		if sp == nil || title == "" || isUntitledRecord(title) || sp.IsReadOnly(p.rel) || statBelow(sp.Root, p.rel) == nil {
			delete(a.recordNames, p)
			continue
		}
		if a.gitWrites(sp) || a.renaming == p.rel && a.renameSpace == p.space {
			continue
		}
		if a.residentDocument(p.space, p.rel) != nil {
			delete(a.recordNames, p) // followTitle does it once the page is saved
			continue
		}
		if _, waits := a.conflictOf(&document{space: sp, rel: p.rel}); waits {
			continue
		}
		delete(a.recordNames, p)
		sources := a.renameSources(sp, p.rel)
		if to, err := a.renameToTitle(sp, p.rel, title); err == nil && to != p.rel {
			a.movedKeepingTree(sp, p.rel, to, true)
			a.relinkDoc(sp, p.rel, to, sources, false)
		}
	}
}

// renameToTitle names the file rel of sp for title, numbered when another one
// has that name.
func (a *App) renameToTitle(sp *space.Space, rel, title string) (to string, err error) {
	for i := 1; i < 100; i++ {
		want := title
		if i > 1 {
			want = fmt.Sprintf("%s %d", title, i)
		}
		if to, err = a.renameWithResources(sp, rel, want); !errors.Is(err, vault.ErrExists) {
			break
		}
	}
	return to, err
}

// writesInDatabase reports whether the user is writing in or dragging something
// of a database on the screen.
func (a *App) writesInDatabase() bool {
	shown := a.visibleDocuments()
	for _, w := range a.windows {
		shown = append(shown, w.doc)
	}
	return slices.ContainsFunc(shown, func(d *document) bool {
		return slices.ContainsFunc(d.databaseViews(), (*dbview.State).Busy)
	})
}

// databaseViews are the views of databases in d.
func (d *document) databaseViews() []*dbview.State {
	switch {
	case d == nil:
		return nil
	case d.dbView != nil:
		return []*dbview.State{d.dbView}
	case d.ed != nil:
		return d.ed.DatabaseViews()
	}
	return nil
}

// isNumbered reports whether name is base, or base with the number that it
// gets when another file has that name.
func isNumbered(name, base string) bool {
	rest, ok := strings.CutPrefix(name, base)
	if !ok || rest == "" {
		return ok
	}
	n, ok := strings.CutPrefix(rest, " ")
	return ok && n != "" && strings.Trim(n, "0123456789") == ""
}
