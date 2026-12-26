package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/plugin"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
)

// A save and the sync may come to the same file at the same moment. Both look
// first whether it still holds what they know, and only one of them can find
// that it does. The other one leaves the file alone and tells of a conflict.
// It is the same when the sync deletes the file: what goes to the trash is what
// the sync knows, and a page that could not be saved keeps what was typed.
func TestSaveAndSyncTakeTurns(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	mdz, _ := buildRichEditableTestMDZ(t)
	db, err := database.EncodeDatabaseMarkdown(database.NewDefault("Turns", database.SourceConfig{Type: database.SourceFolder}), nil)
	if err != nil {
		t.Fatal(err)
	}
	board, err := encodeWhiteboardFile("Turns.excalidraw.svg", &whiteboard.Scene{})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []struct {
		name, ext, text string
		edit            func(d *document)
	}{
		{"document", ".md", "# Turns\n", func(d *document) {
			d.ed.SetSelection(0, 0)
			d.ed.ReplaceText(nil, "Mine ")
		}},
		{"source", ".md", "# Turns\n", func(d *document) {
			a.toggleSource()
			tt.Frame()
			d.preview = "# Mine\n"
		}},
		{"whiteboard", ".excalidraw.svg", board, func(d *document) {
			d.board.Scene.Elements = append(d.board.Scene.Elements, whiteboard.NewElement(whiteboard.KindRectangle, 0, 0, 80, 60))
		}},
		{"database", ".db.md", db, func(d *document) {
			if _, err := d.dbView.Store.CreateRecord("Mine", nil, ""); err != nil {
				t.Fatal(err)
			}
		}},
		{"mdz", ".mdz", string(mdz), func(d *document) {
			a.setDocumentReadOnly(d, false)
			ed := d.mdz.activeEditor()
			ed.Engine.Edit(func() { ed.Doc.Blocks[1].Runs = []model.Run{{Text: "Mine"}} })
		}},
	} {
		t.Run(kind.name, func(t *testing.T) {
			for i := range 16 {
				rel := fmt.Sprintf("Turns %s %d%s", kind.name, i, kind.ext)
				full := filepath.Join(sp.Root, rel)
				if err := os.WriteFile(full, []byte(kind.text), 0o644); err != nil {
					t.Fatal(err)
				}
				a.refreshTree()
				a.open(rel)
				tt.Frame()
				d := a.doc
				if d.rel != rel || d.loadErr != nil {
					t.Fatalf("%s did not open: %v", rel, d.loadErr)
				}
				kind.edit(d)
				known := sha256.Sum256([]byte(kind.text))
				deletes, trashed := i%2 == 1, ""
				saved, synced := make(chan struct{}), make(chan error, 1)
				spaces := plugin.NewFolderSpaces([]plugin.SpaceSnapshot{{ID: sp.ID, Name: sp.Name, Root: sp.Root}}, nil, func(_, _, _, _ string) error {
					<-saved // the longest that the way to the trash can take
					text, err := os.ReadFile(full)
					trashed = string(text)
					return errors.Join(err, os.Remove(full))
				})
				go func() {
					if deletes {
						synced <- spaces.DeleteFile(sp.ID, rel, hex.EncodeToString(known[:]))
						return
					}
					_, err := spaces.WriteFile(sp.ID, rel, []byte("cloud\n"), hex.EncodeToString(known[:]), time.Now().UnixNano())
					synced <- err
				}()
				d.startAsyncAutosave(func(func()) { close(saved) })
				if !d.saving {
					t.Fatalf("%s has nothing to save", rel)
				}
				err := <-synced
				d.waitAsyncSave()
				disk, readErr := os.ReadFile(full)
				if deletes {
					d.dirtyKnown = false // the whiteboard was changed behind its back
					unsaved := d.missing && d.saveErr == nil && d.dirty()
					if gone := err == nil; gone != unsaved || gone != errors.Is(readErr, fs.ErrNotExist) || gone && trashed != kind.text {
						t.Fatalf("round %d: deleting %s gave %v, the save %v, missing=%v, and the trash has %.40q", i, rel, err, d.saveErr, d.missing, trashed)
					}
					a.replaceReferences(d, nil)
					continue
				}
				if readErr != nil || d.saveErr != nil {
					t.Fatal(readErr, d.saveErr)
				}
				switch cloud := string(disk) == "cloud\n"; {
				case err == nil && !d.conflict:
					t.Fatalf("round %d: both wrote %s, and one text is gone", i, rel)
				case err != nil && d.conflict:
					t.Fatalf("round %d: neither wrote %s: %v", i, rel, err)
				case cloud != d.conflict:
					t.Fatalf("round %d: conflict=%v, and the file holds %.40q", i, d.conflict, disk)
				}
				a.replaceReferences(d, nil)
			}
		})
	}
}

// The user keeps their own side of a conflict with the file while the sync
// writes there. What it wrote is not lost either.
func TestKeepingMineTakesOneTurn(t *testing.T) {
	d := newDiskDemo(t)
	const cloud = "# 周会纪要\n\n云端刚写的。\n"
	rel, full, root := d.a.doc.rel, d.a.doc.fullPath(), d.a.historyRoot(d.a.state.ActiveSpace())
	before, err := history.List(root, rel)
	d.must(err)
	began, synced := make(chan struct{}), make(chan error, 1)
	go func() {
		defer fsutil.Exclusive()()
		close(began)
		for range 200 { // until a copy of the file is kept, unless that waits for its turn
			if now, _ := history.List(root, rel); len(now) > len(before) {
				break
			}
		}
		synced <- os.WriteFile(full, []byte(cloud), 0o644)
	}()
	<-began
	d.a.keepMine()
	d.must(<-synced)
	if got := d.read(rel); got == cloud || d.kept(rel, cloud) != 1 {
		t.Fatalf("%d versions have what the sync wrote, and the file holds %q", d.kept(rel, cloud), got)
	}
	fsutil.Exclusive()() // the turn is over
}

// A file goes to the trash while its document is saved at once. That says what
// a save says later, when the file is gone.
func TestSaveOfAFileOnItsWayToTheTrash(t *testing.T) {
	a, tt := newTestApp(t)
	for name, source := range map[string]bool{"rich": false, "source": true} {
		d := a.doc
		if d.source != source {
			a.toggleSource()
		}
		d.ed.SetSelection(0, 0)
		d.ed.ReplaceText(nil, "Mine ")
		if source {
			d.preview = "# Mine\n"
		}
		stay := fsutil.Leave(d.fullPath())
		if err := d.write(false); !errors.Is(err, errMissing) || !d.missing || d.saveErr != nil || !d.dirty() {
			t.Fatalf("%s: %v, missing=%v, saveErr=%v, dirty=%v", name, err, d.missing, d.saveErr, d.dirty())
		}
		a.keepMine() // which is still too early
		if !d.missing || !d.dirty() {
			t.Fatalf("%s: missing=%v, dirty=%v", name, d.missing, d.dirty())
		}
		stay()
		a.checkDisk()
		if d.missing || !a.flush() || d.dirty() || d.saveErr != nil {
			t.Fatalf("%s: missing=%v, dirty=%v, saveErr=%v", name, d.missing, d.dirty(), d.saveErr)
		}
		tt.Frame()
	}
}

// The user types while the sync moves the file to the trash, and then that
// fails.
func TestSaveOfAFileThatStayed(t *testing.T) {
	a, tt, dav := setupSyncedWebDAVApp(t)
	p := a.findInstalledPlugin(cloudSyncPluginID)
	a.runPluginCommand(p, "sync-now", nil, false)
	tt.Frame()
	dav.mu.Lock()
	delete(dav.files, "/dav/ArcMD/Personal/Welcome.md")
	dav.mu.Unlock()
	d := a.doc
	var saved error
	a.trashFile = func(string) error {
		d.ed.SetSelection(0, 0)
		d.ed.ReplaceText(nil, "Mine ")
		saved = d.write(false)
		return errors.New("the trash is full")
	}
	a.runPluginCommand(p, "sync-now", nil, false)
	tt.Frame()
	if !errors.Is(saved, errMissing) {
		t.Fatalf("saving gave %v", saved)
	}
	if d.missing || !a.flush() || !strings.Contains(d.diskText, "Mine ") {
		t.Fatalf("missing=%v, saveErr=%v, the file holds %q", d.missing, d.saveErr, d.diskText)
	}
}

// The user goes on typing while a save waits for its turn, and turns to the
// source. That still has all of it when the save is through.
func TestTurningToTheSourceDuringASave(t *testing.T) {
	a, tt := newTestApp(t)
	d := a.doc
	caretAtEnd(a, tt)
	tt.Type(" first")
	turn, saved := fsutil.Exclusive(), make(chan struct{})
	d.startAsyncAutosave(func(func()) { close(saved) })
	tt.Type(" second")
	tt.Frame()
	a.toggleSource()
	tt.Frame()
	if !d.saving || !strings.Contains(d.preview, " first second") {
		t.Fatalf("setup: saving %v, the source is %q", d.saving, d.preview)
	}
	turn()
	<-saved
	d.waitAsyncSave()
	tt.Frame()
	if text, _ := os.ReadFile(d.fullPath()); strings.Contains(string(text), "second") || !strings.Contains(string(text), "first") {
		t.Fatalf("setup: the file has %q", text)
	}
	if !strings.Contains(d.preview, " first second") || !d.hasUnsavedChanges() {
		t.Fatalf("unsaved %v, the source is %q", d.hasUnsavedChanges(), d.preview)
	}
	tt.Type("!")
	tt.Frame()
	if err := d.save(); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(d.fullPath()); !strings.Contains(string(text), " first second!") {
		t.Fatalf("the file has %q", text)
	}
}
