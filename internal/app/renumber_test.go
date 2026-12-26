package app

import (
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/vault"
)

// numbered has a synced space with a database that numbers its records. One is
// T-1, and the next one gets T-2.
func (d *mirrorDemo) numbered() (root string) {
	d.t.Helper()
	root = d.a.state.ActiveSpace().Root
	store := database.NewStore(root, "Tasks.db.md", database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder}))
	d.must(store.AddProperty(database.Property{ID: "no", Key: "no", Name: "No", Type: database.PropUniqueID, UniqueID: &database.UniqueIDConfig{Prefix: "T", Next: 1}}))
	_, err := store.CreateRecord("One", nil, "")
	d.must(err)
	text, err := store.EncodeMarkdown(time.Now())
	d.must(err)
	writeTestFile(d.t, filepath.Join(root, "Tasks.db.md"), text)
	d.sync()
	d.must(d.failed)
	return root
}

// record adds a record as ArcMD does, with the next number.
func (d *mirrorDemo) record(root, title string) {
	d.t.Helper()
	store, err := database.Open(root, "Tasks.db.md", nil)
	d.must(err)
	_, err = store.CreateRecord(title, nil, "Text of "+title)
	d.must(err)
}

// numbers are the records under root with their numbers.
func (d *mirrorDemo) numbers(root string) string {
	d.t.Helper()
	files := map[string]string{}
	for _, rel := range filesUnder(d.t, root) {
		if strings.HasPrefix(rel, "Tasks/") {
			text, err := vault.Read(root, rel)
			d.must(err)
			files[rel] = text
		}
	}
	return numbersIn(files)
}

func numbersIn(files map[string]string) string {
	var out []string
	for rel, text := range files {
		if fm, _, ok, _ := database.SplitFrontmatter(text); ok && strings.HasPrefix(rel, "Tasks/") {
			no, _ := fm.Get("no")
			out = append(out, strings.TrimSuffix(path.Base(rel), ".md")+" "+no.Scalar)
		}
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func task(title, number string) string {
	return "---\nno: " + number + "\n---\n\n# " + title + "\n"
}

func TestSyncNumbersNewRecordsApart(t *testing.T) {
	for _, open := range []bool{false, true} {
		d := newMirrorDemo(t)
		root := d.numbered()
		d.record(root, "Mine")
		d.cloud["Tasks/Theirs.md"] = task("Theirs", "T-2") // from another device
		if open {
			d.a.refreshTree()
			d.a.openIn(d.a.state.ActiveSpace(), "Tasks/Mine.md")
			d.tt.Frame()
		}
		d.sync()
		d.must(d.failed)
		if now, want := d.numbers(root), "Mine T-3, One T-1, Theirs T-2"; now != want {
			t.Errorf("open %v: the records are %s, want %s", open, now, want)
		}
		if text, _ := vault.Read(root, "Tasks/Mine.md"); !strings.Contains(text, "Text of Mine") {
			t.Errorf("open %v: the record is\n%s", open, text)
		}
		if open && !strings.Contains(d.a.doc.ed.Doc.Frontmatter, "T-3") {
			t.Errorf("the open page has %q", d.a.doc.ed.Doc.Frontmatter)
		}
		if !slices.Contains(d.a.notices, "有 1 条记录的编号重复，已换成新编号") && !d.tt.HasText("有 1 条记录的编号重复，已换成新编号") {
			t.Errorf("open %v: the user is told %q", open, d.a.notices)
		}

		// The cloud gets it with the next sync, which changes nothing here.
		d.sync()
		d.must(d.failed)
		if now, want := numbersIn(d.cloud), "Mine T-3, One T-1, Theirs T-2"; now != want {
			t.Errorf("open %v: the cloud has %s, want %s", open, now, want)
		}
		// The database that came with them does not know of T-3.
		d.record(root, "Next")
		if now, want := d.numbers(root), "Mine T-3, Next T-4, One T-1, Theirs T-2"; now != want {
			t.Errorf("open %v: the records are %s, want %s", open, now, want)
		}
	}
}

// The other device changes the number of its record, or has not got to it yet.
// Both must not do it.
func TestSyncKeepsNumbersThatTheCloudHas(t *testing.T) {
	d := newMirrorDemo(t)
	root := d.numbered()
	d.record(root, "Mine")
	d.sync()
	d.cloud["Tasks/Theirs.md"] = task("Theirs", "T-2")
	d.cloud["Tasks/Copy.md"] = task("Copy", "T-2")
	before := maps.Clone(d.cloud)
	for range 2 {
		d.sync()
		d.must(d.failed)
		if now, want := d.numbers(root), "Copy T-2, Mine T-2, One T-1, Theirs T-2"; now != want {
			t.Errorf("the records are %s, want %s", now, want)
		}
	}
	if !maps.Equal(before, d.cloud) {
		t.Errorf("the cloud has %s", numbersIn(d.cloud))
	}
}

func TestSyncKeepsTheNumberOfALockedRecord(t *testing.T) {
	d := newMirrorDemo(t)
	root := d.numbered()
	d.record(root, "Mine")
	d.record(root, "Other")
	d.a.state.ActiveSpace().SetReadOnly("Tasks/Mine.md", true)
	d.cloud["Tasks/Theirs.md"] = task("Theirs", "T-2")
	d.cloud["Tasks/Third.md"] = task("Third", "T-3")
	d.sync()
	d.must(d.failed)
	if now, want := d.numbers(root), "Mine T-2, One T-1, Other T-5, Theirs T-2, Third T-3"; now != want {
		t.Errorf("the records are %s, want %s", now, want)
	}
}
