package editor

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
)

func TestIndexedBufferPositions(t *testing.T) {
	d := document.New()
	d.Blocks = []*document.Block{document.NewBlock("paragraph", "前😀"), document.Table(2, 2), document.NewBlock("code", "e\u0301\r\nnext👨‍👩‍👧‍👦"), document.NewBlock("paragraph", "")}
	b := newBuffer(d)
	check := func() {
		t.Helper()
		text := b.Doc.PlainText()
		for at := -2; at <= ui.UTF16Len(text)+2; at++ {
			want := ui.UTF16ByteOffset(text, at)
			if got := b.byteOffset(at); got != want {
				t.Fatalf("UTF-16 offset %d: byte %d, want %d", at, got, want)
			}
			if got := b.clamp(at); got != ui.UTF16Len(text[:want]) {
				t.Fatalf("clamp %d: %d", at, got)
			}
		}
		for at := 0; at <= len(text); at++ {
			if got := b.textOffset(at); got != ui.UTF16Len(text[:at]) {
				t.Fatalf("byte offset %d: UTF-16 %d, want %d", at, got, ui.UTF16Len(text[:at]))
			}
		}
		if got := b.slice(0, document.Len(text)); got != text {
			t.Fatal("slice used stale text")
		}
	}
	check()
	// Mutate through the engine so the buffer must synchronize on access.
	b.Engine.Replace(1, 1, "世界")
	check()
	b.Engine.Insert(document.NewBlock("paragraph", "new😀"))
	check()
	b.Undo()
	check()
	b.Redo()
	check()
}

func TestLongTailGraphemesAndComposition(t *testing.T) {
	for _, glyph := range []string{"😀", "e\u0301", "👨‍👩‍👧‍👦", "🇨🇳"} {
		t.Run(glyph, func(t *testing.T) {
			e, tt := newTester(strings.Repeat("前文😀\n\n", 128) + "尾" + glyph)
			focus(e, tt)
			original := e.Text()
			e.SetSelection(e.Len(), e.Len())
			tt.Frame()
			tt.Key(0, ui.KeyBackspace)
			if e.Text() != strings.TrimSuffix(original, glyph) {
				t.Fatal("tail deletion split a grapheme or changed the prefix")
			}
			tt.Key(ui.Cmd, ui.KeyZ)
			if e.Text() != original {
				t.Fatal("tail undo did not restore text")
			}
			tt.Compose("候选😀", 4)
			if e.Text() != original {
				t.Fatal("composition committed early")
			}
			tt.Type("中文😀")
			if e.Text() != original+"中文😀" {
				t.Fatal("composition committed at the wrong offset")
			}
			tt.Key(ui.Cmd, ui.KeyZ)
			if e.Text() != original {
				t.Fatal("composition did not undo as one transaction")
			}
		})
	}
}

func TestReverseDiagonalCrossRowTableSelectionIMEAndEdits(t *testing.T) {
	newEditor := func() (*Editor, *ui.Tester) {
		e, tt := newTester("| 编号 | B 列 | C 列 | D 列 |\n| --- | --- | --- | --- |\n| 061 | B061 | C061 | D061 |\n| 062 | B062 | C062 | D062 |\n")
		focus(e, tt)
		return e, tt
	}
	selectC061ToB062 := func(e *Editor, tt *ui.Tester) {
		tbl := e.Doc.Blocks[0]
		from, _ := e.LeafByID(tbl.Children[1].Children[2].ID)
		to, _ := e.LeafByID(tbl.Children[2].Children[1].ID)
		e.SetSelection(from.Start, to.End)
		tt.Frame()
	}
	cellTexts := func(e *Editor) [][]string {
		tbl := e.Doc.Blocks[0]
		out := make([][]string, len(tbl.Children))
		for r, row := range tbl.Children {
			out[r] = make([]string, len(row.Children))
			for c, cell := range row.Children {
				out[r][c] = cell.Text()
			}
		}
		return out
	}

	t.Run("IME composition", func(t *testing.T) {
		e, tt := newEditor()
		before := cellTexts(e)
		selectC061ToB062(e, tt)

		e.SetMarkedText(nil, "ni", ui.TextInputRange{Start: 2, End: 2})
		e.SetMarkedText(nil, "nihao", ui.TextInputRange{Start: 5, End: 5})
		e.ReplaceText(nil, "你好")

		want := [][]string{
			{"编号", "B 列", "C 列", "D 列"},
			{"061", "你好", "", "D061"},
			{"062", "", "", "D062"},
		}
		if got := cellTexts(e); !reflect.DeepEqual(got, want) {
			t.Fatalf("IME commit got %q, want %q", got, want)
		}
		if err := e.Doc.Validate(); err != nil {
			t.Fatal(err)
		}

		tt.Key(ui.Cmd, ui.KeyZ)
		if restored := cellTexts(e); !reflect.DeepEqual(restored, before) {
			t.Fatalf("IME undo got %q, want %q", restored, before)
		}
	})

	t.Run("Backspace", func(t *testing.T) {
		e, tt := newEditor()
		selectC061ToB062(e, tt)
		tt.Key(0, ui.KeyBackspace)

		want := [][]string{
			{"编号", "B 列", "C 列", "D 列"},
			{"061", "", "", "D061"},
			{"062", "", "", "D062"},
		}
		if got := cellTexts(e); !reflect.DeepEqual(got, want) {
			t.Fatalf("Backspace got %q, want %q", got, want)
		}
	})

	t.Run("Cut", func(t *testing.T) {
		e, tt := newEditor()
		selectC061ToB062(e, tt)
		tt.Key(ui.Cmd, ui.KeyX)

		want := [][]string{
			{"编号", "B 列", "C 列", "D 列"},
			{"061", "", "", "D061"},
			{"062", "", "", "D062"},
		}
		if got := cellTexts(e); !reflect.DeepEqual(got, want) {
			t.Fatalf("Cut got %q, want %q", got, want)
		}
	})

	t.Run("Paste", func(t *testing.T) {
		e, tt := newEditor()
		tt.SetClipboard("Hi")
		selectC061ToB062(e, tt)
		tt.Key(ui.Cmd, ui.KeyV)

		want := [][]string{
			{"编号", "B 列", "C 列", "D 列"},
			{"061", "Hi", "", "D061"},
			{"062", "", "", "D062"},
		}
		if got := cellTexts(e); !reflect.DeepEqual(got, want) {
			t.Fatalf("Paste got %q, want %q", got, want)
		}
	})
}
