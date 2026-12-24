package app

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/plugin"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
)

// A save and the sync may come to the same file at the same moment. Both look
// first whether it still holds what they know, and only one of them can find
// that it does. The other one leaves the file alone and tells of a conflict.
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
			for i := range 8 {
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
				spaces := plugin.NewFolderSpaces([]plugin.SpaceSnapshot{{ID: sp.ID, Name: sp.Name, Root: sp.Root}}, nil, nil)
				synced := make(chan error, 1)
				go func() {
					_, err := spaces.WriteFile(sp.ID, rel, []byte("cloud\n"), hex.EncodeToString(known[:]), time.Now().UnixNano())
					synced <- err
				}()
				d.startAsyncAutosave(func(func()) {})
				if !d.saving {
					t.Fatalf("%s has nothing to save", rel)
				}
				err := <-synced
				d.waitAsyncSave()
				disk, readErr := os.ReadFile(full)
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
