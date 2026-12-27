package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Ciao1019/ArcMD/internal/cards"
	"github.com/Ciao1019/ArcMD/internal/comments"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/trashbin"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
)

// errConflict and errMissing stop a save that would overwrite a change made
// elsewhere, or bring back a file someone moved or deleted, until the user
// chooses (offerStrip).
var (
	errConflict = errors.New("文件已在其他地方修改")
	errMissing  = errors.New("文件已被移动或删除")
)

// watchFunc follows the folder at root, calling changed on the main thread
// with what changed in it, and returns how to stop. Tests leave it nil.
type watchFunc func(root string, changed func([]mygo.FileEvent)) (stop func())

// folderWatch is a running watch of a space's folder.
type folderWatch struct {
	root  string
	alive *atomic.Bool
	stop  func()
}

// folderWatchOptions says what of a space's folder is watched. By default, a
// watch gives up at 8192 files on Windows and Linux, which a folder with
// pictures soon has.
var folderWatchOptions = mygo.FileWatchOptions{
	MaxEntries: 1 << 18,
	Recursive:  true,
	// The same folders vault.List leaves out, so that a busy .git
	// does not wake the window.
	Ignore: func(p string, isDir bool) bool {
		slash := filepath.ToSlash(p)
		name := path.Base(slash)
		if name == ".arcmd" || strings.HasSuffix(slash, "/.arcmd") {
			return false
		}
		if strings.Contains(slash, "/.arcmd/history") || strings.HasPrefix(slash, ".arcmd/history") ||
			strings.Contains(slash, "/.arcmd/templates") || strings.HasPrefix(slash, ".arcmd/templates") {
			return true
		}
		if strings.Contains(slash, "/.arcmd/comments") || strings.HasPrefix(slash, ".arcmd/comments") {
			if isDir {
				return name == "trash"
			}
			return filepath.Ext(name) != ".json"
		}
		return strings.HasPrefix(name, ".") || isDir && name == "node_modules"
	},
}

// watchFolder is the watchFunc of the running app. The watch starts on a
// goroutine, since WatchFiles returns only once the whole tree is enrolled.
// If the watch ends unexpectedly (e.g. disconnected network share or removed
// folder), it marks itself dead so the next syncWatches can re-enroll it.
func (a *App) watchFolder(root string, changed func([]mygo.FileEvent)) func() {
	ctx, cancel := context.WithCancel(context.Background())
	alive := &atomic.Bool{}
	alive.Store(true)
	a.pendingWatchAlive = alive
	go func() {
		markDead := func() {
			alive.Store(false)
			if ctx.Err() == nil && a.win != nil {
				a.win.Update(func() { a.pruneDeadWatches() })
			}
		}
		w, err := mygo.WatchFiles(ctx, root, folderWatchOptions)
		if err != nil {
			markDead()
			return
		}
		for {
			events, err := w.Next(ctx)
			if err != nil {
				markDead()
				return
			}
			a.win.Update(func() { changed(events) })
		}
	}()
	return cancel
}

func (a *App) pruneDeadWatches() {
	for id, w := range a.watches {
		if w.alive != nil && !w.alive.Load() {
			delete(a.watches, id)
		}
	}
}

// syncWatches keeps a watch on the active space's folder and on the folders
// of the documents that show, a favorite of another space perhaps or one in a
// window of its own, and stops the others.
func (a *App) syncWatches() {
	if a.watchFiles == nil {
		return
	}
	want := map[string]*space.Space{}
	if sp := a.state.ActiveSpace(); sp != nil {
		want[sp.ID] = sp
	}
	if a.doc != nil {
		want[a.doc.space.ID] = a.doc.space
	}
	for _, session := range a.sessions {
		if session.split != nil {
			for _, p := range session.split.panes {
				if p.doc != nil {
					want[p.doc.space.ID] = p.doc.space
				}
			}
		}
	}
	for _, w := range a.windows {
		if w.doc != nil {
			want[w.doc.space.ID] = w.doc.space
		}
	}
	type target struct {
		sp        *space.Space
		root, rel string
	}
	targets := map[string]target{}
	for id, sp := range want {
		if sp.IsExternal() {
			for rel := range sp.ExternalFiles {
				if full, err := vault.Files(sp.ExternalFiles).Resolve(rel); err == nil {
					targets[id+":"+rel] = target{sp, full, rel}
				}
			}
		} else {
			targets[id] = target{sp: sp, root: sp.Root}
		}
	}
	a.pruneDeadWatches()
	for id, w := range a.watches {
		if target, ok := targets[id]; !ok || target.root != w.root {
			w.stop()
			delete(a.watches, id)
		}
	}
	for id, target := range targets {
		if _, ok := a.watches[id]; ok {
			continue
		}
		if a.watches == nil {
			a.watches = map[string]folderWatch{}
		}
		a.pendingWatchAlive = nil
		stop := a.watchFiles(target.root, func(events []mygo.FileEvent) {
			defer a.modelChanged()
			if target.sp.IsExternal() {
				a.externalChanged(target.sp, target.rel, target.root, events)
			} else {
				a.filesChanged(target.sp.ID, events)
			}
		})
		alive := a.pendingWatchAlive
		a.pendingWatchAlive = nil
		a.watches[id] = folderWatch{target.root, alive, stop}
	}
}

// A single-file watch never enumerates the external file's parent tree.
func (a *App) externalChanged(sp *space.Space, rel, full string, events []mygo.FileEvent) {
	if sp.ExternalFiles[rel] != full {
		return // a stopped watch may still have a queued callback
	}
	a.invalidateConflictsCache()
	for _, e := range events {
		if e.Op == mygo.FileRename && e.OldPath == filepath.Base(full) && vault.IsDocument(e.Path) {
			if next, err := vault.Resolve(filepath.Dir(full), e.Path); err == nil {
				to := sp.AddExternal(next)
				a.moved(sp, rel, to)
				rel, full = to, next
			}
		}
	}
	for _, d := range a.residentDocuments() {
		if d.space == sp && d.rel == rel {
			a.withDocument(d, a.checkDisk)
		}
	}
	a.refreshExternalTree(sp)
	a.onCloudFilesChanged(sp.ID)
}

// filesChanged follows changes to the folder of the space with the ID:
// files appearing, going or moving redraw its tree, and a change to the
// open document's file reloads or guards it (checkDisk). Writes alone keep
// the tree, as autosave writes the open document often.
func (a *App) filesChanged(id string, events []mygo.FileEvent) {
	sp := a.state.Get(id)
	if sp == nil {
		return
	}
	events = a.notRenamed(sp, events)
	a.invalidateResolvedImages()
	defer a.modelChanged()
	shown := append(a.visibleDocuments(), nil) // nil is the space's home
	for _, w := range a.windows {
		if w.doc != nil {
			shown = append(shown, w.doc)
		}
	}
	for _, d := range shown {
		if d != nil && d.ed != nil {
			d.ed.RefreshResources()
		}
		if d != nil && d.sourcePreviewEd != nil {
			d.sourcePreviewEd.RefreshResources()
		}
		if c := a.coverFor(d); c != nil {
			for _, ed := range c.editors() {
				ed.RefreshResources()
			}
		}
	}
	a.invalidateConflictsCache()
	// Where files moved to, and whether attachments may have moved into the
	// space's folder — both read before a.moved follows the renames below,
	// which also updates the space's attachment folder.
	moves := renameMoves(sp, events)
	attachmentsMoved := a.attachmentsTouched(sp, events)
	docs := a.residentDocuments()
	touched := map[*document]bool{}
	structural := false
	var removed []string
	var treeNodes []*vault.Node
	treeLoaded := false
	cardsTouched, cardMarkdownTouched, cardFullReset := false, false, false
	var touchedCardAssets []string
	var touchedCommentSidecars map[string]bool
	for _, e := range events {
		if e.Path == "." || within(e.Path, cards.DirName) || within(e.OldPath, cards.DirName) {
			cardsTouched = true
			if e.Path == "." {
				cardFullReset = true
				cardMarkdownTouched = true
			} else if vault.IsMarkdown(e.Path) || vault.IsMarkdown(e.OldPath) {
				cardMarkdownTouched = true
			} else {
				if within(e.Path, cards.DirName) {
					touchedCardAssets = append(touchedCardAssets, e.Path)
				}
				if e.OldPath != "" && within(e.OldPath, cards.DirName) {
					touchedCardAssets = append(touchedCardAssets, e.OldPath)
				}
			}
		}
		ep := filepath.ToSlash(e.Path)
		op := filepath.ToSlash(e.OldPath)
		if (strings.HasPrefix(ep, ".arcmd/comments/") && filepath.Ext(ep) == ".json" && !strings.HasPrefix(ep, ".arcmd/comments/trash/")) ||
			(strings.HasPrefix(op, ".arcmd/comments/") && filepath.Ext(op) == ".json" && !strings.HasPrefix(op, ".arcmd/comments/trash/")) {
			if touchedCommentSidecars == nil {
				touchedCommentSidecars = make(map[string]bool)
			}
			if ep != "" {
				touchedCommentSidecars[filepath.Base(ep)] = true
			}
			if op != "" {
				touchedCommentSidecars[filepath.Base(op)] = true
			}
		}
		if e.Path == "." || vault.IsDocument(e.Path) || vault.IsDocument(e.OldPath) || e.Op != mygo.FileWrite {
			a.home.indexDirty = true
		}
		if e.Op != mygo.FileWrite {
			if !treeLoaded {
				treeNodes, _ = a.treeOf(sp)
				treeLoaded = true
			}
			if !knownWatcherOverwrite(treeNodes, e) {
				structural = true
			}
		}
		for _, d := range docs {
			if d.space != sp {
				continue
			}
			if e.Path == "." || within(d.rel, e.Path) || e.Op == mygo.FileRename && within(d.rel, e.OldPath) {
				touched[d] = true
			}
		}
		if e.Op == mygo.FileRename && e.OldPath != "" && !strings.HasPrefix(path.Base(e.OldPath), ".") {
			from, to := filepath.ToSlash(e.OldPath), filepath.ToSlash(e.Path)
			if !a.movedItself(sp, from, to) {
				a.moved(sp, from, to)
				a.movedItself(sp, from, to) // no other event is about this one
			}
		}
		if e.Op == mygo.FileRemove && !sp.IsExternal() && vault.IsDocument(e.Path) {
			removed = append(removed, e.Path)
		}
		if e.Op == mygo.FileRemove && attachmentFolder(sp) != "" && within(sp.AttachmentsDir, e.Path) {
			if folder, ok := folderPath(sp.Root, sp.AttachmentsDir); ok {
				if _, err := os.Stat(folder); errors.Is(err, os.ErrNotExist) {
					sp.SetAttachmentsDir("")
					delete(a.attachmentRelinks, sp.ID)
					a.saveState()
				}
			}
		}
	}
	if len(removed) > 0 {
		a.forgetMissing(sp, removed)
	}
	if cardsTouched && a.cardIndex != nil {
		cachedAssetChanged := false
		noteAssetChanged := false
		if cardFullReset {
			a.releaseNoteResource(a.cardImgDocs[id])
			delete(a.cardImgDocs, id)
			cachedAssetChanged = true
			noteAssetChanged = true
		} else if len(touchedCardAssets) > 0 {
			// Surgically clear ONLY the specific modified card asset(s) instead
			// of destroying the entire space's decoded card image cache. Writing
			// an unrelated sibling copy (e.g. annotated copy) leaves all card
			// covers untouched and avoids re-decode storms or blank frames.
			holder := a.cardImgDocs[id]
			for _, rel := range touchedCardAssets {
				full, err := vault.Resolve(sp.Root, rel)
				if err != nil {
					continue
				}
				// Embedded notes own separate resources. A fresh grid bitmap
				// cannot establish that an embedded cover has been refreshed.
				noteAssetChanged = true
				if holder != nil && a.wroteRecently(full) && holder.isCachedImageFresh(full, full) {
					continue
				}
				if holder != nil && holder.hasCachedImage(full) {
					holder.clearImageCache(full)
					cachedAssetChanged = true
				}
			}
		}
		if noteAssetChanged {
			for key, entry := range a.noteCache {
				if res := entry.resource; res != nil && res.space == sp && cards.IsCardPath(res.rel) {
					a.noteRevision++
					entry.revision = a.noteRevision
					a.noteCache[key] = entry
				}
			}
		}
		// An in-place cover save already updated the index. Verify the
		// actual bytes before treating a watch event as our own echo.
		if cardMarkdownTouched {
			if len(events) != 1 || !a.indexedCardWrite(sp, events[0]) {
				a.refreshCards()
			}
		} else if cachedAssetChanged {
			if a.isImageViewerActive() {
				a.cardImgDirty = true
			} else {
				a.cardGen++
			}
		}
	}
	if structural {
		delete(a.pageTrees, id)
		if a.state.ActiveSpace() == sp {
			a.refreshTree()
		}
	}
	for _, d := range docs {
		if touched[d] {
			a.withDocument(d, a.checkDisk)
		}
	}
	a.refreshMerges() // they are about other files, too
	if attachmentsMoved {
		a.relinkAttachments(sp, moves)
	}
	if len(events) > 0 {
		a.invalidatePageDBCache(id)
		a.refreshOpenDatabases(id)
		a.onGitSpaceChanged(id)
		a.onCloudFilesChanged(id)
	}
	if len(touchedCommentSidecars) > 0 {
		for _, d := range docs {
			if d.space == sp && d.supportsComments() {
				base := filepath.Base(comments.SidecarPath(sp.Root, d.rel))
				if touchedCommentSidecars[base] {
					a.reloadDocCommentsFromDisk(d)
				}
			}
		}
	}

}

func (a *App) indexedCardWrite(sp *space.Space, event mygo.FileEvent) bool {
	if !vault.IsMarkdown(event.Path) || event.Op != mygo.FileWrite && event.Op != mygo.FileCreate &&
		!(event.Op == mygo.FileRename && strings.HasPrefix(path.Base(event.OldPath), ".")) {
		return false
	}
	card, ok := a.cardIndex.FindByRel(sp.ID, event.Path)
	if !ok || card.RelPath != filepath.ToSlash(event.Path) {
		return false
	}
	raw, err := vault.Read(sp.Root, card.RelPath)
	return err == nil && card.MatchesContent(raw)
}

// knownWatcherOverwrite reports whether an atomic save overwrite emitted as
// FileCreate or temp-dotfile FileRename targets a document already in the tree.
func knownWatcherOverwrite(nodes []*vault.Node, e mygo.FileEvent) bool {
	switch e.Op {
	case mygo.FileWrite:
		return true
	case mygo.FileCreate:
		return nodes != nil && vault.Find(nodes, e.Path) != nil
	case mygo.FileRename:
		return nodes != nil && (e.OldPath == "" || strings.HasPrefix(path.Base(e.OldPath), ".")) && vault.Find(nodes, e.Path) != nil
	default:
		return false
	}
}

// within reports whether rel is p or inside the folder p.
func within(rel, p string) bool {
	return rel == p || strings.HasPrefix(rel, p+"/")
}

// checkDisk compares the open document's file with what ArcMD last read
// or wrote. A change replaces a document without unsaved edits; with
// edits, it waits for the user (offerStrip). A file gone closes a
// document without edits, and keeps one with edits open, unsaved.
func (a *App) checkDisk() {
	d := a.doc
	defer func() {
		a.refreshMerges()
		if d != nil {
			a.onCloudFilesChanged(d.space.ID)
		}
		a.modelChanged()
	}()
	if d == nil {
		return
	}
	if d.pollAsyncSave(); d.saving {
		return
	}
	text, err := readDocSource(d.space, d.rel)
	if d.pollAsyncSave(); d.saving {
		return
	}
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) && !(d.space.IsExternal() && vault.Files(d.space.ExternalFiles).Missing(d.rel)) {
			return
		}
		if d.loadErr != nil || !d.hasUnsavedChanges() {
			a.closeMissing()
			return
		}
		d.missing, d.conflict = true, false
		return
	}
	d.missing = false
	if text == d.diskText {
		d.conflict = false
		return
	}
	if d.loadErr != nil || !d.hasUnsavedChanges() {
		a.replaceDoc(text)
		return
	}
	d.conflict, d.diskNow = true, text
}

// replaceDoc shows text as the open document, where the old one was
// scrolled to.
func (a *App) replaceDoc(text string) {
	old := a.doc
	d := a.openDoc(old.space, old.rel, text, old.source)
	if old.isWhiteboard() && d.isWhiteboard() {
		d.board.PreserveViewport(old.board)
	} else if old.isPDF() && d.isPDF() {
		zoom, fit := old.pdf.ViewState()
		page, frac := old.pdf.Position()
		d.pdf.RestoreViewState(zoom, fit)
		d.pdf.RestorePosition(page, frac)
		d.pdf.SidebarOpen = old.pdf.SidebarOpen
	} else if old.isBook() && d.isBook() {
		ch, sy := old.book.Position()
		d.book.RestorePosition(ch, sy)
		d.book.SidebarOpen = old.book.SidebarOpen
		d.book.ShowSource = old.book.ShowSource
	} else if old.isMDZ() && d.isMDZ() {
		d.mdz.preserveFrom(old.mdz)
	} else if old.isDatabase() && d.isDatabase() {
		if v := old.dbView.Store.Database().ActiveView; v != "" {
			d.dbView.SetActiveView(v)
		}
	} else {
		d.ed.Scroll = old.ed.Scroll
		if old.source {
			d.previewScroll.SetY(old.previewScroll.Y())
		}
	}
	a.search.writeSeq++
	d.savedSeq = a.search.writeSeq
	a.carryComments(old, d)
	a.replaceReferences(old, d)
	a.refreshSearch()
}

// closeMissing closes the open document whose file is gone.
func (a *App) closeMissing() {
	d := a.doc
	if a.awayFiles(d.space, d.rel)[d.rel] {
		seen := slices.Contains(a.visibleDocuments(), d) || a.inWindow(d)
		a.replaceReferences(d, nil)
		if err := spaceAway(d.space); err != nil {
			a.notify("读取空间文件夹失败。%v", err)
		} else if seen {
			a.notify("「%s」不在现在这个版本里。", d.title())
		}
		return
	}
	if d.supportsComments() {
		if err := comments.ArchiveMissing(d.space.Root, d.rel, comments.DocumentDigest([]byte(d.diskText))); err != nil {
			d.missing = true
			a.notify("清理「%s」的评论存储失败：%v", d.title(), err)
			return
		}
	}
	a.replaceReferences(d, nil)
	a.forgetCopied(d.space.ID, d.rel)
	a.state.Forget(d.space.ID, d.rel)
	a.forgetReadingPositions(d.space.ID, d.rel)
	a.saveState()
	if !a.deletedByChoice(d) {
		a.notify("「%s」已被移动或删除。", d.title())
	}
}

// useDisk drops the edits of a document in conflict for its file, but keeps a
// copy of them.
func (a *App) useDisk() {
	d := a.doc
	if d == nil {
		return
	}
	if d.missing {
		a.closeMissing()
		return
	}
	if !d.conflict {
		return
	}
	tell, ok := a.keepSide(d, true)
	if !ok {
		return
	}
	a.replaceDoc(d.diskNow)
	a.dropMerges()
	tell()
}

// keepSide keeps a copy of the side of the conflict of d that is about to go:
// the user's with mine, else the file's. It goes into the versions, or into
// 最近删除 where no versions can be shown; tell says so once the side went. If
// no copy can be kept, the user is told and has to choose once more: then ok
// is true all the same.
func (a *App) keepSide(d *document, mine bool) (tell func(), ok bool) {
	sp, rel := d.space, d.rel
	title, versions, bin := i18n.T("「%s」保留了你的修改"), i18n.T("磁盘上的那一份已经存进版本历史"), i18n.T("磁盘上的那一份已经放进「最近删除」")
	var text string
	var err error
	if mine {
		title, versions, bin = i18n.T("「%s」已换成磁盘上的版本"), i18n.T("你写的内容已经存进版本历史"), i18n.T("你写的内容已经放进「最近删除」")
		text, err = d.fileText()
	} else if text, err = readFile(sp, rel); isMissingDocFile(sp, rel, err) {
		return func() {}, true
	}
	title = fmt.Sprintf(title, d.title())
	switch {
	case err != nil:
	case !d.isMDZ() && (!a.cfg.Phone || sp.IsExternal()):
		err = history.Retain(a.historyRoot(sp), rel, text, time.Now())
		if err == nil && sp.PromoteExternal(rel) { // else its versions go when it is closed
			a.saveState()
			a.refreshExternalTree(sp)
		}
		tell = func() { a.tellKept(sp, rel, title, versions, text) }
	case sp.IsExternal():
		err = errors.New(i18n.T("MDZ 文件没有版本历史"))
	default:
		_, err = a.bin.AddText(sp.ID, sp.Name, rel, text, time.Now())
		tell = func() { a.toastKept(sp, rel, title, bin, a.openTrash) }
	}
	if err == nil {
		return tell, true
	}
	told := d.notKept() != ""
	d.unkept, d.unkeptOf = saveProblem(err), d.diskNow
	if trashbin.TooLarge(err) {
		d.unkept = strings.TrimRight(gitKnown(&gitKeepError{rel, err}), "。.")
	}
	a.modelChanged()
	return func() {}, told
}

// notKept is what to tell when no copy of a side of the conflict of d can be
// kept.
func (d *document) notKept() string {
	if d.unkept == "" || d.unkeptOf != d.diskNow {
		return ""
	}
	return fmt.Sprintf(i18n.T("另一份留不下副本：%s。再选一次就不保留它"), d.unkept)
}

// keepMine writes the edits of a document in conflict over its file, of which
// a copy is kept, or where its file was.
func (a *App) keepMine() {
	d := a.doc
	if d == nil {
		return
	}
	var err error
	tell, ok, back := func() {}, true, false
	d.inOneTurn(func() {
		if d.missing {
			text, gone := readDocSource(d.space, d.rel)
			back = gone == nil && text != d.diskText
		} else if d.conflict {
			tell, ok = a.keepSide(d, false)
		}
		if ok && !back {
			err = d.write(true)
		}
	})
	if back { // another program wrote it: the user hasn't seen that yet
		a.checkDisk()
		return
	}
	if !ok {
		return
	}
	if err != nil {
		a.notify("保存 %s 失败。%v", d.title(), err)
		return
	}
	a.dropMerges()
	if d.isMDZ() {
		if full, err := resolveFile(d.space, d.rel); err == nil {
			a.markSelfWrite(full)
		}
		a.flushMDZNotice(d)
	}
	tell()
	a.syncSavedSearch(d)
	if d.space.IsExternal() {
		a.refreshExternalTree(d.space)
	} else {
		a.refreshTree()
	}
}
