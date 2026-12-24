package editor

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
)

func TestTableLineNavigation(t *testing.T) {
	for _, mode := range []string{"row", "rows", "column", "columns"} {
		for _, tc := range []struct {
			name     string
			key      ui.Key
			mods     ui.Modifiers
			backward bool
		}{
			{"tab", ui.KeyTab, 0, false}, {"backtab", ui.KeyTab, ui.Shift, true}, {"right", ui.KeyRight, 0, false}, {"left", ui.KeyLeft, 0, true}, {"down", ui.KeyDown, 0, false}, {"up", ui.KeyUp, 0, true}, {"extendCut", ui.KeyLeft, ui.Shift, true}, {"escape", ui.KeyEscape, 0, false}, {"home", ui.KeyHome, 0, true}, {"end", ui.KeyEnd, 0, false}, {"pageDown", ui.KeyPageDown, 0, false}, {"pageUp", ui.KeyPageUp, 0, true},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				e, tt := newTester("unrelated text\n\n| A | B | C |\n|---|---|---|\n" + strings.Repeat("| a | keep | c |\n", 10) + "\ntrailing text")
				focus(e, tt)
				tab := e.Doc.Blocks[1]
				rows := strings.HasPrefix(mode, "row")
				first := 3
				e.SetSelection(0, 9)
				if !rows {
					first = 0
					l, _ := e.Engine.LeafByID(e.Doc.Blocks[2].ID)
					e.SetSelection(l.Start, l.Start+8)
				}
				tt.Frame()
				clickInputLine(t, e, tt, tab.ID, rows, first, 0)
				last := first
				if strings.HasSuffix(mode, "s") {
					last += 2
					clickInputLine(t, e, tt, tab.ID, rows, last, ui.Shift)
				}
				r, c := 1, 0
				if tc.backward {
					r, c = len(tab.Children)-1, len(tab.Children[0].Children)-1
				}
				if rows {
					r = last
				} else {
					c = last
				}
				id := tab.Children[r].Children[c].ID
				before := e.Text()
				tt.SetClipboard("sentinel")
				tt.Key(tc.mods, tc.key)
				if tc.name == "extendCut" {
					tt.Key(ui.Cmd, ui.KeyX)
				}
				tt.Frame()
				if e.tableSel.ok || e.Anchor != e.Caret || e.Engine.LeafAt(e.Caret).Block.ID != id || e.Text() != before || tt.Clipboard() != "sentinel" || e.Doc.Blocks[0].Indent != 0 || e.Doc.Blocks[2].Indent != 0 {
					t.Fatalf("caret=%d text=%q/%q clipboard=%q", e.Caret, e.Doc.Blocks[0].Text(), e.Doc.Blocks[2].Text(), tt.Clipboard())
				}
				tt.Type("Y")
				if !strings.Contains(e.Engine.BlockByID(id).Text(), "Y") {
					t.Fatal("typing did not reach selected line")
				}
			})
		}
	}
}

func TestTableLineCommandsAndComposition(t *testing.T) {
	e, tt := newTester("outside\n\n| A | B | C |\n|---|---|---|\n" + strings.Repeat("| a | keep | c |\n", 9))
	changeOptions(e, func(o *Options) { o.Bindings = map[string]Combo{"bold": {ui.Cmd | ui.Alt, ui.KeyB}} })
	focus(e, tt)
	e.SetSelection(2, 2)
	e.SetMarkedText(nil, "中", ui.TextInputRange{Start: 1, End: 1})
	tt.Frame()
	if !e.Composing() {
		t.Fatal("no active composition")
	}
	id := e.Doc.Blocks[1].ID
	clickInputLine(t, e, tt, id, true, 3, 0)
	clickInputLine(t, e, tt, id, true, 5, ui.Cmd)
	if e.Composing() || e.Doc.Blocks[0].Text() != "ou中tside" || !slices.Equal(e.tableSel.indices(), []int{3, 5}) {
		t.Fatal("composition or non-contiguous selection lost")
	}
	before := e.Text()
	tt.SetClipboard("X")
	for _, cmd := range []string{"cut", "copy", "copyPlain", "delete", "paste", "pasteAndMatchStyle"} {
		if e.Command(cmd, false) || e.Command(cmd, true) {
			t.Errorf("native menu enabled %s", cmd)
		}
		if e.Text() != before || tt.Clipboard() != "X" || !e.tableSel.ok {
			t.Fatalf("menu %s changed content", cmd)
		}
	}
	tt.Key(ui.Cmd|ui.Alt, ui.KeyB)
	for i, row := range e.Doc.Blocks[1].Children {
		if row.Children[1].Runs[0].Style.Bold != (i == 3 || i == 5) {
			t.Fatalf("custom bold row %d", i)
		}
	}
	if !e.Command("italic", true) {
		t.Fatal("menu italic unavailable")
	}
	for i, row := range e.Doc.Blocks[1].Children {
		if row.Children[1].Runs[0].Style.Italic != (i == 3 || i == 5) {
			t.Fatalf("menu italic row %d", i)
		}
	}
}

func TestTableLineMergedHistory(t *testing.T) {
	e, tt := newTester("| A | B | C |\n|---|---|---|\n" + strings.Repeat("| a | keep | c |\n", 9))
	focus(e, tt)
	id := e.Doc.Blocks[0].ID
	e.Engine.MergeCells(id, document.CellRange{Row0: 2, Row1: 3, Col0: 0, Col1: 1})
	e.sync()
	tt.Frame()
	anchor := e.Doc.Blocks[0].Children[2].Children[0].ID
	clickInputLine(t, e, tt, id, true, 3, 0)
	tt.Key(0, ui.KeyTab)
	if e.Engine.LeafAt(e.Caret).Block.ID != anchor {
		t.Error("covered cell did not resolve to merge anchor")
	}
	clickInputLine(t, e, tt, id, true, 3, 0)
	clickInputLine(t, e, tt, id, true, 6, ui.Cmd)
	ids := func() []string {
		var out []string
		for _, r := range e.Doc.Blocks[0].Children {
			out = append(out, r.ID)
		}
		return out
	}
	before := ids()
	want := slices.Delete(slices.Delete(slices.Clone(before), 6, 7), 3, 4)
	tt.Key(0, ui.KeyBackspace)
	tt.Advance(time.Second)
	if !slices.Equal(ids(), want) {
		t.Fatal("wrong rows removed")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if !slices.Equal(ids(), before) || tableCellAnchorBlock(e.Doc.Blocks[0], 3, 1).ID != anchor {
		t.Fatal("undo did not restore merged span")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	tt.Frame()
	if !slices.Equal(ids(), want) {
		t.Fatal("redo changed row identities")
	}
}
