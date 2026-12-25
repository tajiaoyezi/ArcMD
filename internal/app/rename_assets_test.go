package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

func assetFiles(d *document) []string {
	files, _ := filepath.Glob(filepath.Join(d.space.Root, "*.assets", "*"))
	return files
}

// renamedWithAssets opens "Doc.md", which has a picture in "Doc.assets".
func renamedWithAssets(t *testing.T, source bool, text string) (*App, *ui.Tester, *document) {
	t.Helper()
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	sp.PerDocAssets = true
	_, data := pngFile(t, "a.png")
	if err := os.MkdirAll(filepath.Join(sp.Root, "Doc.assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sp.Root, "Doc.assets", "a.png"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	d := openSource(t, a, tt, "Doc.md", text)
	if !source {
		a.toggleSource()
		tt.Frame()
	}
	return a, tt, d
}

// Renaming a document whose pictures go along keeps what was written as
// source, saved or not.
func TestRenameWithAssetsKeepsSource(t *testing.T) {
	const old = "# Doc\n\n![](Doc.assets/a.png)\n"
	const newer = "# Doc\n\nnew\n\n![](Doc.assets/a.png)\n"
	want := strings.ReplaceAll(newer, "Doc.assets", "Plan.assets")
	for name, saved := range map[string]bool{"saved": true, "not saved": false} {
		t.Run(name, func(t *testing.T) {
			a, tt, d := renamedWithAssets(t, true, old)
			a.prefs.NoAutosave = !saved
			writeInSource(a, tt, newer)
			if d.dirty() == saved {
				t.Fatalf("setup: dirty=%v", d.dirty())
			}
			a.startRename("Doc.md")
			a.newName = "Plan"
			a.commitRename()
			tt.Frame()
			if d.rel != "Plan.md" || d.text() != want {
				t.Fatalf("%s has %q, want %q", d.rel, d.text(), want)
			}
			if err := d.save(); err != nil {
				t.Fatal(err)
			}
			wantFile(t, "saved", d, want)
		})
	}
}

// A new document gets its name from the title while it is written, and its
// pictures get theirs. What is typed next goes where the caret was.
func TestTitleInSourceKeepsCaret(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	sp.PerDocAssets = true
	a.newDoc("")
	tt.Frame()
	_, data := pngFile(t, "a.png")
	if err := vault.Write(sp.Root, untitled+".assets/a.png", string(data)); err != nil {
		t.Fatal(err)
	}
	a.toggleSource()
	tt.Frame()
	d := a.doc
	d.preview = "![](" + untitled + ".assets/a.png)\n\n# A longer title\n\ntext"
	d.noteSourceText()
	a.modelChanged()
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyRight)
	tt.Type("1")
	saveSettle(tt)
	tt.Type("2")
	saveSettle(tt)
	if d.rel != "A longer title.md" {
		t.Fatalf("the name is %s", d.rel)
	}
	wantFile(t, "typed on", d, "![](A%20longer%20title.assets/a.png)\n\n# A longer title\n\ntext12\n")
	if d.loadImage("A%20longer%20title.assets/a.png") == nil {
		t.Fatalf("no picture in %q", assetFiles(d))
	}
}

// The pictures stay with a document of whose name only the case changes.
func TestRenameWithAssetsToOtherCase(t *testing.T) {
	a, tt, d := renamedWithAssets(t, false, "# Doc\n\n![](Doc.assets/a.png)\n")
	a.startRename("Doc.md")
	a.newName = "doc"
	a.commitRename()
	tt.Frame()
	saveSettle(tt)
	if d.rel != "doc.md" || d.loadImage("doc.assets/a.png") == nil {
		t.Fatalf("%s has %q, picture %v", d.rel, d.text(), assetFiles(d))
	}
	wantFile(t, "renamed", d, "# Doc\n\n![](doc.assets/a.png)\n")
}

// Where the renamed document cannot be written, its pictures stay where its
// text has them.
func TestRenameWithAssetsOfUnwritable(t *testing.T) {
	const text = "# Doc\n\n![](Doc.assets/a.png)\n"
	for name, there := range map[string]bool{"new folder": false, "folder that is there": true} {
		for _, open := range []bool{true, false} {
			t.Run(name+map[bool]string{true: ", open", false: ", not open"}[open], func(t *testing.T) {
				a, tt, d := renamedWithAssets(t, false, text)
				if there {
					other := filepath.Join(d.space.Root, "Plan.assets", "a.png")
					if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(other, []byte("another"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if !open {
					a.open("Welcome.md")
					tt.Frame()
				}
				done := fsutil.Leave(filepath.Join(d.space.Root, "Plan.md"))
				a.startRename("Doc.md")
				a.newName = "Plan"
				a.commitRename()
				tt.Frame()
				done()
				a.open("Plan.md")
				tt.Frame()
				if a.doc.rel != "Plan.md" || a.doc.loadImage("Doc.assets/a.png") == nil {
					t.Fatalf("%s has %q, files %v", a.doc.rel, a.doc.text(), assetFiles(d))
				}
				wantFile(t, "renamed", a.doc, text)
			})
		}
	}
}
