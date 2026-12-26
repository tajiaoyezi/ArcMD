package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// embeddedTable is a page with a table that shows the record Alpha, whose
// number is 95.
type embeddedTable struct {
	t          *testing.T
	a          *App
	tt         *ui.Tester
	w          *fakeWatches
	dir, dbRel string
}

const tableRecord = "Tasks/alpha.md"

func embedTable(t *testing.T) *embeddedTable {
	t.Helper()
	a, tt, w := watchApp(t)
	tt.Resize(1240, 820)
	b := &embeddedTable{t: t, a: a, tt: tt, w: w, dir: root(a)}
	db, rel := seedAppDatabase(t, a, "Tasks")
	b.dbRel = rel
	for i := range db.Views { // the number is the second column, which shows
		ps := db.Views[i].Properties
		db.Views[i].Properties = slices.Insert(ps[:len(ps)-1:len(ps)-1], 1, ps[len(ps)-1])
	}
	raw, err := database.EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	b.write(rel, raw)
	b.write(tableRecord, "---\nstatus: 进行中\nscore: 95\n---\n\n# Alpha\n")
	b.write("Other.md", "# Other\n")
	embed := editor.FormatDatabaseEmbed(editor.DatabaseEmbedSpec{Target: rel, ViewID: "view_table", Height: 360}, "| 名称 |\n| --- |\n| Alpha |\n")
	b.write("Page.md", "# Page\n\nText.\n\n"+embed+"\n")
	a.refreshTree()
	a.open("Page.md")
	settle(tt)
	return b
}

func (b *embeddedTable) write(rel, text string) {
	b.t.Helper()
	full := filepath.Join(b.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o600); err != nil {
		b.t.Fatal(err)
	}
}

func (b *embeddedTable) read(rel string) string {
	b.t.Helper()
	data, err := os.ReadFile(filepath.Join(b.dir, filepath.FromSlash(rel)))
	if err != nil {
		b.t.Fatal(err)
	}
	return string(data)
}

// edit opens the cell with the text and replaces what is in it.
func (b *embeddedTable) edit(cell, text string) {
	b.t.Helper()
	at, ok := b.tt.Find(cell)
	if !ok {
		b.t.Fatalf("no cell %q: %q", cell, b.tt.Texts())
	}
	b.tt.ClickAt(ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2})
	b.tt.Frame()
	b.tt.Key(ui.Cmd, ui.KeyA)
	b.tt.Type(text)
	b.tt.Frame()
}

func (b *embeddedTable) enter() {
	b.tt.Key(0, ui.KeyEnter)
	settle(b.tt)
}

func (b *embeddedTable) wantScore(score int) {
	b.t.Helper()
	if text := b.read(tableRecord); !strings.Contains(text, fmt.Sprintf("score: %d\n", score)) {
		b.t.Errorf("the record does not have %d: %q", score, text)
	}
}

// fileChanges are ways in which a file of the space changes while the user is
// busy with a table on the page.
var fileChanges = []struct {
	name   string
	change func(b *embeddedTable) mygo.FileEvent
}{
	{"another document", func(b *embeddedTable) mygo.FileEvent {
		b.write("Other.md", "# Other\n\nMore.\n")
		return written("Other.md")
	}},
	{"a new document", func(b *embeddedTable) mygo.FileEvent {
		b.write("New.md", "# New\n")
		return mygo.FileEvent{Op: mygo.FileCreate, Path: "New.md"}
	}},
	{"another record", func(b *embeddedTable) mygo.FileEvent {
		b.write("Tasks/beta.md", "---\nscore: 7\n---\n\n# Beta\n")
		return mygo.FileEvent{Op: mygo.FileCreate, Path: "Tasks/beta.md"}
	}},
	{"the database", func(b *embeddedTable) mygo.FileEvent {
		b.write(b.dbRel, b.read(b.dbRel)+"\nA note.\n")
		return written(b.dbRel)
	}},
}

// A file of the space changes while the user types into a cell of a table on a
// page, has one of its menus open, or is about to undo. All of that goes on.
func TestEmbeddedTableGoesOnWhenAFileChanges(t *testing.T) {
	for _, c := range fileChanges {
		t.Run(c.name, func(t *testing.T) {
			b := embedTable(t)
			change := func() {
				t.Helper()
				b.w.fire(t, b.a, b.tt, c.change(b))
				settle(b.tt)
			}
			b.edit("95", "12")
			change()
			b.tt.Type("3")
			b.enter()
			b.wantScore(123)

			for _, menu := range []string{"筛选", "排序", "分组", "属性"} {
				closed := b.tt.Texts()
				if err := b.tt.Click(menu); err != nil {
					t.Fatal(err)
				}
				settle(b.tt)
				open := slices.DeleteFunc(b.tt.Texts(), func(text string) bool { return slices.Contains(closed, text) })
				if len(open) == 0 {
					t.Fatalf("%s opens nothing", menu)
				}
				change()
				for _, text := range open {
					if !slices.Contains(b.tt.Texts(), text) {
						t.Errorf("%s closed: %q is gone", menu, text)
					}
				}
				b.tt.Key(0, ui.KeyEscape)
				settle(b.tt)
			}
		})
	}
	t.Run("the record itself", func(t *testing.T) {
		b := embedTable(t)
		b.edit("95", "123")
		b.enter()
		b.wantScore(123)
		b.w.fire(t, b.a, b.tt, written(tableRecord))
		settle(b.tt)
		b.tt.Key(ui.Cmd, ui.KeyZ)
		settle(b.tt)
		b.wantScore(95)
	})
}

// The table on the page follows a move of the folder of its space.
func TestEmbeddedTableReadsTheFolderItsSpaceHasNow(t *testing.T) {
	b := embedTable(t)
	old := b.dir
	b.dir = t.TempDir()
	if err := os.CopyFS(b.dir, os.DirFS(old)); err != nil {
		t.Fatal(err)
	}
	sp := b.a.state.ActiveSpace()
	sp.Root = b.dir
	b.a.invalidatePageDBCache(sp.ID)
	store, _, _, err := b.a.loadDatabaseFor(b.a.doc, b.dbRel)
	if err != nil {
		t.Fatal(err)
	}
	b.write(tableRecord, "---\nscore: 7\n---\n\n# Alpha\n")
	if _, err := store.Refresh(nil); err != nil {
		t.Fatal(err)
	}
	if v := store.Record(tableRecord).Props["prop_score"]; v.Number != 7 {
		t.Errorf("the table has %v from the folder the space had", v)
	}
}

// The database of a page that is not on the screen is not read each time that a
// file changes or a key is pressed. It is up to date once the page shows again,
// where undo goes on.
func TestEmbeddedTableOfAHiddenPage(t *testing.T) {
	b := embedTable(t)
	b.edit("95", "123")
	b.enter()
	b.wantScore(123)
	b.a.open("Other.md")
	settle(b.tt)
	b.write("Tasks/beta.md", "---\nscore: 7\n---\n\n# Beta\n")
	b.w.fire(t, b.a, b.tt, mygo.FileEvent{Op: mygo.FileCreate, Path: "Tasks/beta.md"})
	settle(b.tt)
	b.a.refreshOpenDatabases(b.a.state.ActiveSpace().ID)
	entry := b.a.embedDBs[b.a.state.ActiveSpace().ID+"\x00"+b.dbRel]
	if entry == nil {
		t.Fatal("the database is gone, with the steps to undo")
	}
	if n := len(entry.store.Records()); n != 1 {
		t.Errorf("a database that is not shown was read, and has %d records", n)
	}
	b.a.open("Page.md")
	settle(b.tt)
	if !b.tt.HasText("Beta") {
		t.Errorf("the table does not show the new record: %q", b.tt.Texts())
	}
	if err := b.tt.Click("撤销"); err != nil {
		t.Fatal(err)
	}
	settle(b.tt)
	b.wantScore(95)
}
