package editor

import (
	"testing"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
)

// Each revealed slash takes one visual UTF-16 position, but no document space.
func checkEscapeLine(t *testing.T, e *Editor, tt *ui.Tester, counts ...int) {
	t.Helper()
	tt.Frame()
	for i, want := range counts {
		row := e.rows[i]
		n := document.Len(row.leaf.Block.Text())
		if got := row.layout.visual(n, false) - n; got != want {
			t.Fatalf("row %d %q at caret %d: got %d extra characters, want %d", i, row.leaf.Block.Text(), e.Caret, got, want)
		}
	}
}

func TestEscapeLineRevisit(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	typeKeys(tt, `\# demo`)
	checkEscapeLine(t, e, tt, 1)
	tt.Key(0, ui.KeyEnter)
	typeKeys(tt, `\*`)
	checkEscapeLine(t, e, tt, 0, 1)
	tt.Key(0, ui.KeyEnter)
	checkEscapeLine(t, e, tt, 0, 0, 0)
	rev := e.Revision()
	tt.Key(0, ui.KeyUp)
	checkEscapeLine(t, e, tt, 0, 1, 0)
	if e.Revision() != rev || e.Text() != "# demo\n*\n" {
		t.Fatal("navigation changed the document")
	}
	tt.Key(0, ui.KeyEnd)
	typeKeys(tt, " 123")
	checkEscapeLine(t, e, tt, 0, 1, 0)
	if b := e.Doc.Blocks[1]; b.Kind != "paragraph" || b.Text() != "* 123" {
		t.Fatalf("revisited marker became %s %q", b.Kind, b.Text())
	}
	tt.Key(0, ui.KeyUp)
	checkEscapeLine(t, e, tt, 1, 0, 0)

}

func TestEscapeLineCaret(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	typeKeys(tt, `😀\*`)
	checkEscapeLine(t, e, tt, 1)
	x := func() float32 {
		tt.Frame()
		r, _, ok := e.BoundsForRange(e.Selection().Range)
		if !ok {
			t.Fatal("missing caret")
		}
		return r.X
	}
	after := x()
	tt.Key(0, ui.KeyLeft)
	inner := x()
	tt.Key(0, ui.KeyLeft)
	before := x()
	if !(before < inner && inner < after) || e.Caret != 2 {
		t.Fatalf("positions %f %f %f caret %d", before, inner, after, e.Caret)
	}
	tt.Key(0, ui.KeyRight)
	if x() != inner {
		t.Fatal("could not go back inside escape")
	}
	tt.Key(0, ui.KeyBackspace)
	checkEscapeLine(t, e, tt, 0)
	if e.Text() != "😀*" {
		t.Fatal("backspace ate visible text")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	checkEscapeLine(t, e, tt, 1)
	tt.Key(0, ui.KeyRight)
	tt.Type("字")
	if e.Text() != `😀\字*` {
		t.Fatalf("insert inside pair: %q", e.Text())
	}
	checkEscapeLine(t, e, tt, 0)
	tt.Key(ui.Cmd, ui.KeyZ)
	checkEscapeLine(t, e, tt, 1)
	tt.Type("前")
	checkEscapeLine(t, e, tt, 1)
	if e.Text() != "😀前*" {
		t.Fatal(e.Text())
	}
}

func TestEscapeLineSplitAndJoin(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	typeKeys(tt, "\\# 😀\\*")
	checkEscapeLine(t, e, tt, 2)
	e.SetSelection(4, 4)
	tt.Key(0, ui.KeyEnter)
	checkEscapeLine(t, e, tt, 0, 1)
	tt.Key(0, ui.KeyBackspace)
	checkEscapeLine(t, e, tt, 2)
	tt.Key(ui.Shift, ui.KeyEnter)
	checkEscapeLine(t, e, tt, 1)
	if got := e.rows[0].layout.slashes[0].offset; got != 5 {
		t.Fatalf("wrong line %d", got)
	}
	e.SetSelection(0, 0)
	checkEscapeLine(t, e, tt, 1)
	if got := e.rows[0].layout.slashes[0].offset; got != 0 {
		t.Fatal(got)
	}
	e.SetSelection(0, e.Len())
	checkEscapeLine(t, e, tt, 0)
}

func TestEscapeLineImport(t *testing.T) {
	e, tt := newTester("\\# demo\n\n😀\\* 123\n\nplain #")
	focus(e, tt)
	e.SetSelection(0, 0)
	checkEscapeLine(t, e, tt, 1, 0, 0)
	e.SetSelection(8, 8)
	checkEscapeLine(t, e, tt, 0, 1, 0)
	e.SetSelection(e.Len(), e.Len())
	checkEscapeLine(t, e, tt, 0, 0, 0)
}

func TestEscapeLineClickAndIME(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	typeKeys(tt, `\*`)
	checkEscapeLine(t, e, tt, 1)
	row := e.rows[0]
	c := row.layout.TextLayout.Caret(1)
	tt.ClickAt(ui.Point{X: row.x + c.X, Y: row.y + c.Y + c.H/2})
	if !e.insideEscape() {
		t.Fatalf("click missed slash at %d", e.Caret)
	}
	tt.Compose("zi", 2)
	if e.Text() != "*" || e.displayText() != `\zi*` {
		t.Fatalf("preedit: %q committed %q", e.displayText(), e.Text())
	}
	tt.Type("字")
	if e.Text() != `\字*` {
		t.Fatalf("commit: %q", e.Text())
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	checkEscapeLine(t, e, tt, 1)
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyEnter)
	checkEscapeLine(t, e, tt, 0, 0)
	if e.Text() != "\\\n*" {
		t.Fatal(e.Text())
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	checkEscapeLine(t, e, tt, 1)
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyDelete)
	if e.Text() != `\` {
		t.Fatal(e.Text())
	}
	tt.Type("#")
	checkEscapeLine(t, e, tt, 1)
	if e.Text() != "#" {
		t.Fatal(e.Text())
	}
}

func TestEscapeLineRoundTrip(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	typeKeys(tt, "\\# 中文😀 \\`dw12pom")
	checkEscapeLine(t, e, tt, 2)
	md := ExportMarkdown(e.Committed())
	rev := e.Revision()
	e.SetSelection(0, e.Len())
	checkEscapeLine(t, e, tt, 0)
	if e.SelectedText() != "# 中文😀 `dw12pom" || md != ExportMarkdown(e.Committed()) || rev != e.Revision() {
		t.Fatal("markers affected selection or export")
	}
	e, tt = newTester(md)
	focus(e, tt)
	checkEscapeLine(t, e, tt, 2)
	e.SetReadOnly(true)
	checkEscapeLine(t, e, tt, 0)
	e.SetReadOnly(false)
	checkEscapeLine(t, e, tt, 2)
	e.blur()
	e.invalidate()
	checkEscapeLine(t, e, tt, 0)
}
