package app

import (
	"errors"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/comments"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
)

// Going back to an older version takes documents away that are there again on
// the way back. What the user put on them, their pins, locks, comments and
// bookmarks, stays for that. It is let go of when a document is really gone.

// gitWrites reports whether an operation of the panel runs that may change
// files of sp. A push does not.
func (a *App) gitWrites(sp *space.Space) bool {
	p := &a.gitPanel
	busy := p.busy
	if p.spaceID != sp.ID {
		busy = p.away[sp.ID].busy
	}
	return p.running[sp.ID] > 0 && busy != gitPushing
}

// spaceAway is why the folder of sp can not be read, as when it is on a drive
// that is not connected.
func spaceAway(sp *space.Space) error {
	_, err := os.Stat(sp.Root)
	return err
}

// awayFiles returns which of these missing files and folders of sp are only in
// another version of it. During an operation of the panel that is not known
// yet, nor is it while the whole folder is away, and all of them count.
func (a *App) awayFiles(sp *space.Space, rels ...string) map[string]bool {
	if sp == nil || sp.IsExternal() || len(rels) == 0 {
		return nil
	}
	if !a.gitWrites(sp) && spaceAway(sp) == nil {
		return spacegit.Elsewhere(sp.Root, rels)
	}
	all := make(map[string]bool, len(rels))
	for _, rel := range rels {
		all[rel] = true
	}
	return all
}

// notRenamed has the files that Git took away count as gone. The watch knows a
// file by its number, and some disks give that of one that goes to the next that
// comes. So with another version open, a file of it may seem to be one of the
// other version under a new name, and would get what was put on that.
func (a *App) notRenamed(sp *space.Space, events []mygo.FileEvent) []mygo.FileEvent {
	var from []string
	for _, e := range events {
		if e.Op == mygo.FileRename && e.OldPath != "" && !strings.HasPrefix(path.Base(e.OldPath), ".") {
			from = append(from, e.OldPath)
		}
	}
	away := a.awayFiles(sp, from...)
	if len(away) == 0 {
		return events
	}
	out := make([]mygo.FileEvent, 0, len(events)+len(away))
	for _, e := range events {
		if e.Op == mygo.FileRename && away[e.OldPath] {
			out = append(out, mygo.FileEvent{Op: mygo.FileRemove, Path: e.OldPath})
			e = mygo.FileEvent{Op: mygo.FileCreate, Path: e.Path}
		}
		out = append(out, e)
	}
	return out
}

// forgetMissing lets go of the locks and the comments of documents of sp that
// are gone, so that a later file of the same name starts without them. An open
// document does so itself (closeMissing).
func (a *App) forgetMissing(sp *space.Space, rels []string) {
	p := &a.gitPanel
	if p.running[sp.ID] > 0 {
		p.missed[sp.ID] = append(p.missed[sp.ID], rels...)
		return
	}
	rels = slices.DeleteFunc(slices.Clone(rels), func(rel string) bool {
		full, err := vault.Resolve(sp.Root, rel)
		if err != nil || a.residentDocument(sp.ID, rel) != nil {
			return true
		}
		if _, err := os.Lstat(full); !errors.Is(err, os.ErrNotExist) {
			return true // an atomic save replaced it
		}
		_, err = os.Lstat(comments.SidecarPath(sp.Root, rel))
		return err != nil && !sp.IsReadOnly(rel)
	})
	away := a.awayFiles(sp, rels...)
	unlocked := false
	for _, rel := range rels {
		if away[rel] {
			continue
		}
		if sp.IsReadOnly(rel) {
			sp.SetReadOnly(rel, false)
			unlocked = true
		}
		if err := comments.ArchiveMissing(sp.Root, rel, ""); err != nil {
			a.notify("清理「%s」的评论存储失败：%v", path.Base(rel), err)
		}
	}
	if unlocked {
		a.saveState()
	}
}

// forgetGone does so for all documents of sp, once a version is gone that some
// of them may have been in alone. The pins of another space go when it is
// opened.
func (a *App) forgetGone(sp *space.Space) {
	rels := slices.Collect(maps.Keys(sp.ReadOnlyDocs))
	for n := 0; ; {
		threads, all, err := comments.ListSpace(sp.Root, comments.ListOptions{Offset: n, Limit: 200})
		for _, th := range threads {
			rels = append(rels, th.RelPath)
		}
		if n += len(threads); err != nil || len(threads) == 0 || n >= all {
			break
		}
	}
	slices.Sort(rels)
	a.forgetMissing(sp, slices.Compact(rels))
	if a.treeFor == sp.ID && a.treeErr == nil {
		a.dropMissingPins(sp, a.tree)
	}
}

// dropMissingPins takes the pins of what is gone from the folder of the
// current space off it.
func (a *App) dropMissingPins(sp *space.Space, tree []*vault.Node) {
	p := &a.gitPanel
	missing := slices.DeleteFunc(slices.Clone(sp.Pins), func(rel string) bool { return vault.Find(tree, rel) != nil })
	if len(missing) == 0 {
		delete(p.awayPins, sp.ID)
		return
	}
	// The tree is read often, and looking into the repository takes time.
	asked := strings.Join(missing, "\n")
	if p.awayPins[sp.ID] == asked {
		return
	}
	away := a.awayFiles(sp, missing...)
	if len(away) == len(missing) {
		if p.running[sp.ID] == 0 && p.awayPins != nil {
			p.awayPins[sp.ID] = asked
		}
		return
	}
	sp.Pins = slices.DeleteFunc(sp.Pins, func(rel string) bool { return slices.Contains(missing, rel) && !away[rel] })
	a.saveState()
}
