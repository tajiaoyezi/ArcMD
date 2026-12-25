package app

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

// openSource opens a new document as Markdown source.
func openSource(t *testing.T, a *App, tt *ui.Tester, rel, text string) *document {
	t.Helper()
	sp := a.state.ActiveSpace()
	if err := vault.Write(sp.Root, rel, text); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open(rel)
	tt.Frame()
	a.toggleSource()
	tt.Frame()
	if a.doc.rel != rel || !a.doc.source {
		t.Fatalf("%s is open, source=%v", a.doc.rel, a.doc.source)
	}
	return a.doc
}

// writeInSource replaces the source shown and lets the autosave run.
func writeInSource(a *App, tt *ui.Tester, text string) {
	a.doc.preview = text
	a.doc.noteSourceText()
	a.modelChanged()
	saveSettle(tt)
}

func wantFile(t *testing.T, when string, d *document, want string) {
	t.Helper()
	if disk, err := readFile(d.space, d.rel); err != nil || disk != want {
		t.Fatalf("%s: the file has %q, %v, want %q", when, disk, err, want)
	}
	if got := d.text(); got != want || d.dirty() {
		t.Fatalf("%s: the editor has %q, dirty=%v, want %q", when, got, d.dirty(), want)
	}
}

// What is saved as source does not reach the rich model. A version that has
// what the model still has is a change all the same.
func TestRestoreVersionAfterSavingSource(t *testing.T) {
	const old, newer = "# Doc\n\nold\n", "# Doc\n\nnew\n"
	a, tt := newTestApp(t)
	d := openSource(t, a, tt, "Doc.md", old)
	writeInSource(a, tt, newer)
	wantFile(t, "written", d, newer)

	a.openVersions()
	tt.Frame()
	a.selectVersion(len(a.versions.versions) - 1)
	a.restoreVersion()
	tt.Frame()
	saveSettle(tt)
	wantFile(t, "restored", d, old)

	tt.Key(ui.Cmd, ui.KeyZ)
	saveSettle(tt)
	wantFile(t, "undone", d, newer)
}

// The same when a replacement is taken back, where the source had been saved
// and then written back to what the model has.
func TestUndoReplaceAfterSavingSource(t *testing.T) {
	const old, newer, replaced = "# Doc\n\nold\n", "# Doc\n\nnew\n", "# Doc\n\nother\n"
	a, tt := newTestApp(t)
	d := openSource(t, a, tt, "Doc.md", old)
	writeInSource(a, tt, newer)
	wantFile(t, "written", d, newer)
	writeInSource(a, tt, old)
	wantFile(t, "written back", d, old)

	a.refreshSearch()
	a.openReplaceAll()
	a.replace.find, a.replace.with = "old", "other"
	tt.Frame()
	if err := tt.Click("全部替换"); err != nil {
		t.Fatal(err)
	}
	saveSettle(tt)
	wantFile(t, "replaced", d, replaced)
	if err := tt.Click("撤销"); err != nil {
		t.Fatal(err)
	}
	saveSettle(tt)
	wantFile(t, "undone", d, old)
}

// Where the source has another text all at once, the caret stays with what is
// around it.
func TestFollowRune(t *testing.T) {
	for _, c := range []struct{ was, now string }{
		{"a|b\nc", "a|b\nxyz"},
		{"ab\nc|", "ab ab ab\nc|"},
		{"![](Doc.assets/a.png)\n写|字", "![](Longer%20name.assets/a.png)\n写|字"},
		{"![](Doc.assets/a.png) 写|字", "![](D.assets/a.png) 写|字"},
		{"字|![](Doc.assets/a.png)", "字|![](D.assets/a.png)"},
		{"![](Doc.assets/a.png)\ntext|", "![](D.assets/a.png)\ntext|\n"},
		{"![](Doc.assets/a.png)\n\n|", "![](D.assets/a.png)\n\n|"},
		{"one\n\n\n|", "one\n|"},
		{"one\ntwo\nthr|ee", "one|"},
	} {
		off := utf8.RuneCountInString(c.was[:strings.Index(c.was, "|")])
		text, next := strings.Replace(c.was, "|", "", 1), strings.Replace(c.now, "|", "", 1)
		got := followRune(text, next, off)
		if marked := string([]rune(next)[:got]) + "|" + string([]rune(next)[got:]); marked != c.now {
			t.Errorf("%q: %q, want %q", c.was, marked, c.now)
		}
	}
}
