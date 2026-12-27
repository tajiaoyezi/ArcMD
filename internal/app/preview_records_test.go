package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

// recordsDemo is a space with two databases that nobody has opened.
type recordsDemo struct {
	t    *testing.T
	a    *App
	tt   *ui.Tester
	root string
}

const otherTasks = "采购.db.md"

func newRecordsDemo(t *testing.T) *recordsDemo {
	t.Helper()
	a, tt := newTestApp(t)
	a.state.Favorites = nil
	d := &recordsDemo{t, a, tt, a.state.ActiveSpace().Root}
	writeTasks(t, d.root)
	d.database(otherTasks, database.SourceFolder, "显示器")
	a.refreshTree()
	settle(tt)
	return d
}

func (d *recordsDemo) database(rel string, source database.SourceType, records ...string) {
	d.t.Helper()
	store := database.NewStore(d.root, rel, database.NewDefault(vault.Title(rel), database.SourceConfig{Type: source}))
	for _, name := range records {
		if _, err := store.CreateRecord(name, nil, ""); err != nil {
			d.t.Fatal(err)
		}
	}
	text, err := store.EncodeMarkdown(time.Now())
	if err != nil {
		d.t.Fatal(err)
	}
	writeGitTestDoc(d.t, d.root, rel, text)
}

// rest has the pointer rest on the row of rel until its preview is there.
func (d *recordsDemo) rest(rel string) {
	d.t.Helper()
	r := rowRect(d.a, rel)
	if r.W == 0 {
		d.t.Fatalf("%s has no row", rel)
	}
	d.tt.MoveTo(ui.Point{X: r.X + 40, Y: r.Y + r.H/2})
	d.tt.Frame()
	d.tt.Advance(time.Second)
	d.tt.Frame()
	if s := d.a.preview.shown; s == nil || s.rel != rel {
		d.t.Fatalf("no preview of %s: %+v", rel, s)
	}
}

func (d *recordsDemo) leave() {
	d.t.Helper()
	d.tt.MoveTo(ui.Point{X: 900, Y: 500})
	for range 4 {
		d.tt.Advance(200 * time.Millisecond)
		d.tt.Frame()
	}
	if d.a.preview.shown != nil {
		d.t.Fatal("the preview stayed")
	}
}

// says is how many records the preview tells of, "" when it does not.
func (d *recordsDemo) says() string {
	for _, text := range d.tt.Texts() {
		if strings.HasSuffix(text, "条记录") {
			return text
		}
	}
	return ""
}

func (d *recordsDemo) want(count string, records ...string) {
	d.t.Helper()
	if got := d.says(); got != count {
		d.t.Fatalf("it says %q, want %q", got, count)
	}
	for _, name := range records {
		if !slices.Contains(d.tt.Texts(), name) {
			d.t.Fatalf("%s is missing in %q", name, d.tt.Texts())
		}
	}
}

// The preview of a database that was not opened yet tells how many records it
// has, wherever they are. It says 0 only when there are none.
func TestPreviewCountsTheRecordsOfAClosedDatabase(t *testing.T) {
	d := newRecordsDemo(t)
	d.database("清单.db.md", database.SourceInline, "护照", "雨伞")
	d.database("空的.db.md", database.SourceFolder)
	d.a.refreshTree()
	settle(d.tt)
	d.rest(docDemoTasks)
	d.want("3 条记录", "回归测试", "灰度名单", "官网文案")
	d.leave()
	d.rest("清单.db.md")
	d.want("2 条记录", "护照", "雨伞")
	d.leave()
	d.rest("空的.db.md")
	d.want("0 条记录")
}

// Nothing is said about the records while they are read in the background.
func TestPreviewSaysNoCountWhileItReads(t *testing.T) {
	d := newRecordsDemo(t)
	var held heldWork
	d.a.gitPanel.background = held.add
	d.rest(docDemoTasks)
	if len(held.jobs) != 1 {
		t.Fatalf("%d reads in the background", len(held.jobs))
	}
	d.want("", "任务", "1 个视图")
	if slices.Contains(d.tt.Texts(), "回归测试") {
		t.Fatal("a record shows before the records are read")
	}
	held.jobs[0]()()
	d.tt.Frame()
	d.want("3 条记录", "回归测试", "灰度名单", "官网文案")
}

// Records are files of their own: the one of the database does not change with
// them, and the next preview knows of them all the same.
func TestPreviewCountsRecordsAgain(t *testing.T) {
	d := newRecordsDemo(t)
	d.rest(docDemoTasks)
	d.want("3 条记录")
	d.leave()

	store, err := database.Open(d.root, docDemoTasks, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRecord("发布说明", nil, ""); err != nil {
		t.Fatal(err)
	}
	d.rest(docDemoTasks)
	d.want("4 条记录", "发布说明")
	d.leave()

	record := func(name string) string { return filepath.Join(d.root, "任务", name+".md") }
	if err := os.Remove(record("灰度名单")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(record("发布说明"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(record("发布说明")); err != nil {
		t.Fatal(err)
	}
	writeGitTestDoc(t, d.root, "任务/更新日志.md", strings.ReplaceAll(string(b), "发布说明", "更新日志"))
	d.rest(docDemoTasks)
	d.want("3 条记录", "更新日志")
	if texts := d.tt.Texts(); slices.Contains(texts, "发布说明") || slices.Contains(texts, "灰度名单") {
		t.Fatalf("what was deleted or renamed still shows: %q", texts)
	}
}

// What was read for a preview that is closed, or that shows another file by
// now, changes nothing.
func TestPreviewDropsRecordsThatComeTooLate(t *testing.T) {
	d := newRecordsDemo(t)
	var held heldWork
	d.a.gitPanel.background = held.add
	late := func(what string, job func() func()) {
		t.Helper()
		before, texts := d.a.modelRevision.Get(), d.tt.Texts()
		job()()
		if d.a.modelRevision.Get() != before {
			t.Fatalf("%s: the window is drawn again", what)
		}
		d.tt.Frame()
		if got := d.tt.Texts(); !slices.Equal(got, texts) {
			t.Fatalf("%s: got %q, had %q", what, got, texts)
		}
	}
	d.rest(docDemoTasks)
	d.leave()
	late("closed", held.jobs[0])

	d.rest(docDemoTasks)
	d.leave()
	d.rest(otherTasks)
	late("another file", held.jobs[1])
	d.want("")
	held.jobs[2]()()
	d.tt.Frame()
	d.want("1 条记录", "显示器")
	d.leave()

	// Of two previews of a file the last one counts.
	d.rest(docDemoTasks)
	d.leave()
	d.rest(docDemoTasks)
	late("an earlier preview", held.jobs[3])
	d.want("")
	held.jobs[4]()()
	d.tt.Frame()
	d.want("3 条记录")
}
