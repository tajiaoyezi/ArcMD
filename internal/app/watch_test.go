package app

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// fakeWatches stands in for mygo.WatchFiles: it keeps each folder's
// callback, which tests call as the system would.
type fakeWatches struct {
	changed map[string]func([]mygo.FileEvent)
	stopped []string
}

func watchApp(t *testing.T) (*App, *ui.Tester, *fakeWatches) {
	t.Helper()
	a, tt := newTestApp(t)
	w := &fakeWatches{changed: map[string]func([]mygo.FileEvent){}}
	a.watchFiles = func(root string, changed func([]mygo.FileEvent)) func() {
		w.changed[root] = changed
		return func() {
			delete(w.changed, root)
			w.stopped = append(w.stopped, root)
		}
	}
	a.modelChanged()
	tt.Frame()
	return a, tt, w
}

// fire reports events in the active space's folder, then draws a frame.
func (w *fakeWatches) fire(t *testing.T, a *App, tt *ui.Tester, events ...mygo.FileEvent) {
	t.Helper()
	changed := w.changed[root(a)]
	if changed == nil {
		t.Fatalf("%s not watched: %v", root(a), w.changed)
	}
	changed(events)
	tt.Frame()
}

// writeElsewhere writes markdown to rel as another app would.
func writeElsewhere(t *testing.T, a *App, rel, markdown string) {
	t.Helper()
	if err := writeNative(root(a), rel, markdown); err != nil {
		t.Fatal(err)
	}
}

func written(rel string) mygo.FileEvent { return mygo.FileEvent{Op: mygo.FileWrite, Path: rel} }

// conflictText is the strip's, not the toast's, which HasText would match too.
const conflictText = "这里还有没保存的修改"

func TestReloadPreservesReadingLock(t *testing.T) {
	a, tt, w := watchApp(t)
	before := a.doc
	before.ed.SetReadOnly(true)
	writeElsewhere(t, a, "Welcome.md", "# From disk")
	w.fire(t, a, tt, written("Welcome.md"))
	if a.doc == before || !strings.Contains(a.doc.text(), "From disk") || !a.doc.ed.ReadOnly {
		t.Fatal("the file watch must refresh the text without unlocking the editor")
	}
	before = a.doc
	a.reload()
	tt.Frame()
	if a.doc == before || !a.doc.ed.ReadOnly {
		t.Fatal("manual reload cleared the reading lock")
	}
	a.doc.ed.SetReadOnly(false)
	a.reload()
	if a.doc.ed.ReadOnly {
		t.Fatal("an unlocked document should remain editable")
	}
}

// A document without edits follows its file.
func TestWatchReloadsCleanDocument(t *testing.T) {
	a, tt, w := watchApp(t)
	writeElsewhere(t, a, "Welcome.md", "# Welcome\n\nChanged in another editor.")
	w.fire(t, a, tt, written("Welcome.md"))
	if !strings.Contains(a.doc.text(), "Changed in another editor.") || a.doc.dirty() || a.doc.conflict {
		t.Fatalf("not reloaded: %q", tt.Texts())
	}
	// ArcMD's own save is reported too, and changes nothing.
	a.doc.ed.SetSelection(0, 0)
	a.doc.ed.ReplaceText(nil, "Hi ")
	tt.Frame()
	tt.Advance(autosaveDelay + 50*time.Millisecond)
	tt.Frame()
	w.fire(t, a, tt, written("Welcome.md"))
	if a.doc.conflict || a.doc.dirty() || tt.HasText(conflictText) {
		t.Error("own save seen as a change elsewhere")
	}
}

// Unsaved edits are never overwritten by, nor overwrite, a change elsewhere
// until the user chooses.
func TestWatchGuardsUnsavedEdits(t *testing.T) {
	for _, keep := range []bool{true, false} {
		a, tt, w := watchApp(t)
		a.doc.ed.SetSelection(0, 0)
		a.doc.ed.ReplaceText(nil, "Mine ")
		writeElsewhere(t, a, "Welcome.md", "# Theirs")
		theirs, _ := vault.Read(root(a), "Welcome.md")
		w.fire(t, a, tt, written("Welcome.md"))
		if !a.doc.conflict || !tt.HasText(conflictText) {
			t.Fatalf("no conflict strip: %q", tt.Texts())
		}
		tt.Advance(3 * autosaveDelay)
		tt.Frame()
		if got, _ := vault.Read(root(a), "Welcome.md"); got != theirs {
			t.Fatal("autosave overwrote the change elsewhere")
		}
		// Leaving the document waits too.
		if a.flush() {
			t.Fatal("flush let the conflict go")
		}
		if keep {
			if err := tt.Click("保留我的修改"); err != nil {
				t.Fatal(err)
			}
			got, _ := vault.Read(root(a), "Welcome.md")
			if !strings.Contains(got, "Mine Welcome") || a.doc.dirty() {
				t.Errorf("mine not kept: dirty %v", a.doc.dirty())
			}
		} else {
			if err := tt.Click("用磁盘上的版本"); err != nil {
				t.Fatal(err)
			}
			if text := a.doc.text(); !strings.Contains(text, "Theirs") || strings.Contains(text, "Mine") || a.doc.dirty() {
				t.Errorf("theirs not shown: %q", tt.Texts())
			}
		}
		tt.Frame()
		if a.doc.conflict || tt.HasText(conflictText) {
			t.Error("strip left after choosing")
		}
	}
}

// Without a watch, saving still notices the file changed.
func TestSaveNoticesChangeWithoutWatch(t *testing.T) {
	a, tt := newTestApp(t)
	a.doc.ed.SetSelection(0, 0)
	a.doc.ed.ReplaceText(nil, "Mine ")
	writeElsewhere(t, a, "Welcome.md", "# Theirs")
	theirs, _ := vault.Read(root(a), "Welcome.md")
	tt.Frame()
	tt.Advance(autosaveDelay + 50*time.Millisecond)
	tt.Frame()
	if got, _ := vault.Read(root(a), "Welcome.md"); got != theirs {
		t.Fatal("save overwrote the change elsewhere")
	}
	if !a.doc.conflict || !tt.HasText(conflictText) {
		t.Errorf("no conflict strip: %q", tt.Texts())
	}
	tt.Key(ui.Cmd, ui.KeyR) // reloading takes the file
	if a.doc.conflict || !strings.Contains(a.doc.text(), "Theirs") {
		t.Errorf("⌘R did not take the file: %q", tt.Texts())
	}
}

// Files appearing and going redraw the sidebar; the open document's file
// going closes it, or keeps its edits.
func TestWatchFollowsFiles(t *testing.T) {
	a, tt, w := watchApp(t)
	writeElsewhere(t, a, "Fresh.md", "# Fresh")
	w.fire(t, a, tt, mygo.FileEvent{Op: mygo.FileCreate, Path: "Fresh.md"})
	if !tt.HasText("Fresh") {
		t.Fatalf("new file not listed: %q", tt.Texts())
	}

	if err := tt.Click("Fresh"); err != nil {
		t.Fatal(err)
	}
	a.doc.ed.SetSelection(0, 0)
	a.doc.ed.ReplaceText(nil, "Mine ")
	os.Remove(filepath.Join(root(a), "Fresh.md"))
	w.fire(t, a, tt, mygo.FileEvent{Op: mygo.FileRemove, Path: "Fresh.md"})
	if a.doc == nil || !a.doc.missing || !tt.HasText("已被移动或删除") {
		t.Fatalf("edits of a removed file not kept: %q", tt.Texts())
	}
	tt.Advance(300 * time.Millisecond) // the strip slides in
	if err := tt.Click("重新保存到原位置"); err != nil {
		t.Fatal(err)
	}
	if got, err := vault.Read(root(a), "Fresh.md"); err != nil || !strings.Contains(got, "Mine Fresh") {
		t.Fatalf("not saved again: %v", err)
	}

	os.Remove(filepath.Join(root(a), "Fresh.md"))
	w.fire(t, a, tt, mygo.FileEvent{Op: mygo.FileRemove, Path: "Fresh.md"})
	if a.doc != nil {
		t.Error("removed document still open")
	}
	for _, d := range a.docs {
		if d.Path == "Fresh.md" {
			t.Error("removed document still listed")
		}
	}
}

func TestWatchForgetsReadingLockOnlyAfterRemoval(t *testing.T) {
	a, tt, w := watchApp(t)
	const rel = "Journal/Ideas.md"
	a.open(rel)
	a.setDocumentReadOnly(a.doc, true)
	a.open("Welcome.md")
	sp := a.state.ActiveSpace()
	remove := mygo.FileEvent{Op: mygo.FileRemove, Path: rel}
	writeElsewhere(t, a, rel, "# Updated")
	w.fire(t, a, tt, remove, mygo.FileEvent{Op: mygo.FileCreate, Path: rel})
	if !sp.IsReadOnly(rel) {
		t.Fatal("a replacement save should preserve the lock")
	}
	if err := os.Remove(filepath.Join(sp.Root, rel)); err != nil {
		t.Fatal(err)
	}
	w.fire(t, a, tt, remove)
	st, err := a.store.Load()
	if err != nil || st.Get(sp.ID).IsReadOnly(rel) {
		t.Fatalf("removed file kept its lock on disk: %v", err)
	}
}

// A document moved by another app stays open where it went, its favorite
// along.
func TestWatchFollowsRename(t *testing.T) {
	a, tt, w := watchApp(t)
	sp := a.state.ActiveSpace()
	if err := os.Rename(filepath.Join(root(a), "Welcome.md"), filepath.Join(root(a), "Hello.md")); err != nil {
		t.Fatal(err)
	}
	w.fire(t, a, tt, mygo.FileEvent{Op: mygo.FileRename, Path: "Hello.md", OldPath: "Welcome.md"})
	if a.doc == nil || a.doc.rel != "Hello.md" || !a.state.IsFavorite(sp.ID, "Hello.md") {
		t.Fatalf("rename not followed: %+v", a.doc)
	}
	if !tt.HasText("Hello.md") {
		t.Errorf("address not updated: %q", tt.Texts())
	}
}

// The open document's folder stays watched when the window enters another
// space; a folder neither shown nor open is not.
func TestWatchFollowsSpaces(t *testing.T) {
	a, tt, w := watchApp(t)
	first := root(a)
	other := t.TempDir()
	sp := a.state.Add("Work", other)
	a.switchSpace(sp.ID)
	a.openIn(a.state.Spaces[0], "Welcome.md") // the favorite, from its tile
	tt.Frame()
	if w.changed[other] == nil || w.changed[first] == nil {
		t.Fatalf("want both folders watched (the favorite is open): %v", w.changed)
	}
	a.doc = nil
	tt.Frame()
	if w.changed[first] != nil || len(w.stopped) != 1 {
		t.Errorf("first folder still watched: %v, stopped %v", w.changed, w.stopped)
	}
}

// TestConflictSnapshot renders the bar over a document in conflict, for
// review.
func TestConflictSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render the conflict bar")
	for _, name := range []string{"conflict", "missing"} {
		t.Run(name, func(t *testing.T) {
			a, tt := newTestApp(t)
			a.doc.ed.SetSelection(0, 0)
			a.doc.ed.ReplaceText(nil, "Mine ")
			a.doc.conflict = name == "conflict"
			a.doc.missing = name == "missing"
			for range 3 {
				tt.Frame()
			}
			file, err := os.Create(filepath.Join(dir, "watch-"+name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if err := png.Encode(file, tt.Image()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The file is gone, and then another program writes one at its place, of which
// no event came. Saving there again shows that one first.
func TestSavingWhereAnotherProgramWroteAgain(t *testing.T) {
	a, tt, w := watchApp(t)
	caretAtEnd(a, tt)
	tt.Type(" mine")
	full := filepath.Join(root(a), "Welcome.md")
	if err := os.Remove(full); err != nil {
		t.Fatal(err)
	}
	w.fire(t, a, tt, mygo.FileEvent{Op: mygo.FileRemove, Path: "Welcome.md"})
	const theirs = "# Welcome\n\nTheirs.\n"
	if err := os.WriteFile(full, []byte(theirs), 0o644); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if err := tt.Click("重新保存到原位置"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if text, _ := os.ReadFile(full); string(text) != theirs || !a.doc.conflict || !tt.HasText(conflictText) {
		t.Fatalf("the file has %q, conflict %v", text, a.doc.conflict)
	}
	if err := tt.Click("保留我的修改"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if text, _ := os.ReadFile(full); !strings.Contains(string(text), "mine") || a.doc.conflict {
		t.Fatalf("the file has %q", text)
	}
}

// ⌘R has nothing to load when the file is gone: what was written stays.
func TestReloadingWithoutAFile(t *testing.T) {
	a, tt, w := watchApp(t)
	d := a.doc
	caretAtEnd(a, tt)
	tt.Type(" mine")
	full := filepath.Join(root(a), "Welcome.md")
	if err := os.Remove(full); err != nil {
		t.Fatal(err)
	}
	w.fire(t, a, tt, mygo.FileEvent{Op: mygo.FileRemove, Path: "Welcome.md"})
	settle(tt)
	tt.Key(ui.Cmd, ui.KeyR)
	settle(tt)
	if a.doc != d || !d.missing || !strings.Contains(d.text(), "mine") {
		t.Fatalf("the text is gone: %q", tt.Texts())
	}

	if err := os.WriteFile(full, []byte("# Welcome\n\nBack.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyR) // now there is one, and the file wins
	settle(tt)
	if a.doc == nil || a.doc == d || !strings.Contains(a.doc.text(), "Back.") {
		t.Fatalf("it does not show the file: %q", tt.Texts())
	}
}

// The folder of a space is on a drive that goes away for a moment. What the
// user put on the documents there stays.
func TestSpaceFolderAwayForAMoment(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	a.togglePin(sp, "Welcome.md")
	a.toggleBookmark(a.doc, a.doc.ed.Doc.Blocks[1].ID)
	settle(tt)
	kept := func(when string, a *App) {
		t.Helper()
		if sp := a.state.ActiveSpace(); !slices.Contains(sp.Pins, "Welcome.md") || len(a.state.Bookmarks) != 1 || sp.LastOpen != "Welcome.md" {
			t.Fatalf("%s: the pins are %q, %d bookmarks, %q was open last", when, sp.Pins, len(a.state.Bookmarks), sp.LastOpen)
		}
	}
	kept("before", a)
	a.saveState()
	if err := os.Rename(sp.Root, sp.Root+" away"); err != nil {
		t.Fatal(err)
	}
	a.onWindowFocus()
	settle(tt)
	kept("away", a)
	if a.doc != nil {
		t.Fatalf("%s still shows", a.doc.rel)
	}
	again, err := New(a.cfg) // ArcMD starts without the drive
	if err != nil {
		t.Fatal(err)
	}
	kept("started without it", again)
	if err := os.Rename(sp.Root+" away", sp.Root); err != nil {
		t.Fatal(err)
	}
	a.lastFocusSync = time.Time{}
	a.onWindowFocus()
	settle(tt)
	kept("back", a)
	a.open("Welcome.md")
	settle(tt)
	if a.doc == nil || a.doc.rel != "Welcome.md" {
		t.Fatal("it does not open")
	}
}

// A file outside the spaces changed while the user wrote in it. The side that
// went is among its versions, also when it is opened again.
func TestKeptSideOfAnExternalDocument(t *testing.T) {
	a, tt, w := watchApp(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(dir, "Notes.md")
	if err := os.WriteFile(full, []byte("# Notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !a.openSystemFile(full) {
		t.Fatal("not opened")
	}
	settle(tt)
	caretAtEnd(a, tt)
	tt.Type(" mine")
	if err := os.WriteFile(full, []byte("# Notes\n\nTheirs.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.changed[full]([]mygo.FileEvent{written("Notes.md")})
	settle(tt)
	if err := tt.Click("用磁盘上的版本"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	a.openAnywhere(a.state.Spaces[0].ID, "Welcome.md")
	settle(tt)
	a.openSystemFile(full)
	settle(tt)
	versions, err := history.List(a.historyRoot(a.doc.space), a.doc.rel)
	if err != nil || a.doc.fullPath() != full {
		t.Fatalf("%s shows, %v", a.doc.fullPath(), err)
	}
	for _, v := range versions {
		if text, _ := history.Read(a.historyRoot(a.doc.space), a.doc.rel, v); strings.Contains(text, "mine") {
			return
		}
	}
	t.Fatalf("what was written is in none of the %d versions", len(versions))
}

// A space with thousands of pictures is watched like any other.
func TestWatchOfManyFiles(t *testing.T) {
	dir := t.TempDir()
	for i := range 8200 {
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("%04d.png", i)))
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w, err := mygo.WatchFiles(ctx, dir, folderWatchOptions)
	if err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
}
