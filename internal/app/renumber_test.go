package app

import (
	"errors"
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

// A record that got another number is in the cloud with it only after the next
// sync. Until then another device can give that number to one of its own.
func TestSyncNumbersRecordsApartThatDevicesAddInTurns(t *testing.T) {
	a, b := newMirrorDemo(t), newMirrorDemo(t)
	b.cloud = a.cloud
	rootA, rootB := a.numbered(), b.a.state.ActiveSpace().Root
	b.sync()
	for _, n := range []string{"1", "2", "3"} {
		a.record(rootA, "A"+n)
		b.record(rootB, "B"+n)
		a.sync()
		b.sync()
	}
	for range 3 {
		a.sync()
		b.sync()
	}
	want := "A1 T-2, A2 T-3, A3 T-7, B1 T-5, B2 T-4, B3 T-6, One T-1"
	for name, now := range map[string]string{"a": a.numbers(rootA), "b": b.numbers(rootB), "the cloud": numbersIn(a.cloud)} {
		if now != want {
			t.Errorf("%s has %s, want %s", name, now, want)
		}
	}
	if len(a.asked)+len(b.asked) > 0 {
		t.Errorf("asked about %q and %q", a.asked, b.asked)
	}
}

// The next sync has nothing to bring, so it would not look at the numbers.
func TestSyncThatBreaksOffNumbersRecordsApart(t *testing.T) {
	d := newMirrorDemo(t)
	root := d.numbered()
	d.record(root, "Mine")
	d.cloud["Tasks/Theirs.md"] = task("Theirs", "T-2")
	d.cut = errors.New("out of time")
	d.sync()
	d.cut = nil
	d.sync()
	d.must(d.failed)
	if now, want := d.numbers(root), "Mine T-3, One T-1, Theirs T-2"; now != want {
		t.Errorf("the records are %s, want %s", now, want)
	}
}

// The other one gets a new number, though it was made first.
func TestGitPullKeepsTheNumberOfALockedRecord(t *testing.T) {
	d := newGitDemo(t)
	const file = "Tasks.db.md"
	store := database.NewStore(d.root, file, database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder}))
	d.must(store.AddProperty(database.Property{ID: "no", Key: "no", Name: "No", Type: database.PropUniqueID, UniqueID: &database.UniqueIDConfig{Prefix: "T", Next: 1}}))
	text, err := store.EncodeMarkdown(d.now)
	d.must(err)
	d.write(file, text)
	d.commit("Tasks", "", "林夏", d.now)
	d.push()

	other := t.TempDir()
	d.must(cloneInto(d.bare, other))
	add := func(root, title, who string, at time.Time) {
		st, err := database.Open(root, file, nil)
		d.must(err)
		_, err = st.CreateRecord(title, nil, "")
		d.must(err)
		text, err := st.EncodeMarkdown(at)
		d.must(err)
		writeGitTestDoc(t, root, file, text)
		gitCommitAt(t, root, title, "", who, at)
	}
	add(other, "Theirs", "周远", d.now.Add(time.Minute))
	d.must(pushFrom(other))
	add(d.root, "Mine", "林夏", d.now.Add(2*time.Minute))
	d.a.state.ActiveSpace().SetReadOnly("Tasks/Mine.md", true)

	d.a.refreshTree()
	d.a.open("Tasks/Mine.md")
	d.a.openGitPanel()
	d.settle()
	d.a.gitPull()
	settleGit(d.tt)
	if mine, theirs := d.read("Tasks/Mine.md"), d.read("Tasks/Theirs.md"); !strings.Contains(mine, "no: T-1") || !strings.Contains(theirs, "no: T-2") {
		t.Errorf("the records are\n%s\n%s", mine, theirs)
	}
}
