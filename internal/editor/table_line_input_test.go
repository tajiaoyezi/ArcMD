package editor

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func clickInputLine(t *testing.T, e *Editor, tt *ui.Tester, id string, rows bool, i int, mods ui.Modifiers) {
	t.Helper()
	wasSelected := e.tableSel.matches(id, rows, i)
	b, _ := tt.Find("文档")
	d, _ := e.tableDecoration(id)
	var r ui.Rect
	if rows {
		r = rowBar(d, i)
	} else {
		r = columnBar(d, i)
	}
	p := ui.Point{X: b.X + r.X + r.W/2, Y: b.Y + r.Y + r.H/2}
	tt.HoldModifiers(mods)
	tt.MoveTo(p)
	tt.Frame()
	tt.ClickAt(p)
	tt.HoldModifiers(0)
	tt.Frame()
	want := !wasSelected || mods != ui.Cmd
	if e.tableSel.matches(id, rows, i) != want {
		t.Fatalf("handle %d missed", i)
	}
}

func TestTableLineInput(t *testing.T) {
	for _, mode := range []string{"single", "rows", "singleColumn", "columns", "cell", "caret"} {
		for _, action := range []string{"cut", "copy", "paste", "pasteAndMatchStyle", "copyPlain", "directPaste", "menuPaste", "type", "keyThenType", "compose"} {
			t.Run(mode+"/"+action, func(t *testing.T) {
				e, tt := newTester("unrelated text\n\n| A | B | C |\n|---|---|---|\n" + strings.Repeat("| a | keep | c |\n", 10) + "\ntrailing text")
				focus(e, tt)
				tab := e.Doc.Blocks[1]
				switch mode {
				case "singleColumn", "columns":
					l, _ := e.Engine.LeafByID(e.Doc.Blocks[2].ID)
					e.SetSelection(l.Start, l.Start+8)
				case "cell":
					l, _ := e.Engine.LeafByID(tab.Children[1].Children[1].ID)
					e.SetSelection(l.Start, l.Start+2)
				case "caret":
					e.SetSelection(3, 3)
				default:
					e.SetSelection(0, 9)
				}
				tt.Frame()
				rows := mode != "columns" && mode != "singleColumn"
				first := 3
				if !rows {
					first = 0
				}
				clickInputLine(t, e, tt, tab.ID, rows, first, 0)
				want := []int{first}
				if mode != "single" && mode != "singleColumn" {
					clickInputLine(t, e, tt, tab.ID, rows, first+2, ui.Shift)
					want = []int{first, first + 1, first + 2}
					label := "已选 3 行"
					if !rows {
						label = "已选 3 列"
					}
					if !tt.HasText(label) {
						t.Fatalf("missing %s", label)
					}
				}
				selected := func() bool {
					return e.tableSel.ok && e.tableSel.id == tab.ID && e.tableSel.rows == rows && slices.Equal(e.tableSel.indices(), want)
				}
				if !selected() {
					t.Fatalf("unexpected selection: %+v", e.tableSel)
				}
				before := e.Text()
				tt.SetClipboard("X")
				switch action {
				case "cut":
					tt.Key(ui.Cmd, ui.KeyX)
				case "copy":
					tt.Key(ui.Cmd, ui.KeyC)
				case "paste":
					tt.Key(ui.Cmd, ui.KeyV)
				case "pasteAndMatchStyle":
					tt.Key(ui.Cmd|ui.Shift, ui.KeyV)
				case "type":
					tt.Type("X")
				case "keyThenType":
					tt.Key(0, ui.KeyX)
					tt.Type("X")
				case "compose":
					tt.Compose("文", 1)
					tt.Type("文")
				case "directPaste":
					e.command("paste", tt.Clipboard, tt.SetClipboard)
				case "menuPaste":
					b, _ := tt.Find("文档")
					d, _ := e.tableDecoration(tab.ID)
					tt.RightClickAt(ui.Point{X: b.X + d.cols[1] + 25, Y: b.Y + (d.rows[4]+d.rows[5])/2})
					tt.Frame()
					if err := tt.Click("粘贴"); err != nil {
						t.Fatal(err)
					}
				default:
					e.command(action, tt.Clipboard, tt.SetClipboard)
				}
				tt.Frame()
				if e.Text() != before || tt.Clipboard() != "X" || !selected() || e.Anchor != e.Caret || e.Composing() {
					t.Fatalf("old selection used: clip=%q range=%d:%d line=%v changed=%v paragraph=%q", tt.Clipboard(), e.Anchor, e.Caret, e.tableSel.ok, e.Text() != before, e.Doc.Blocks[0].Text())
				}
				if action == "menuPaste" {
					// A disabled menu item leaves its menu open.
					tt.Key(0, ui.KeyEscape)
					tt.Advance(200 * time.Millisecond)
					if e.ctxMenuOpen || !e.focused {
						t.Fatal("dismissing the menu did not restore keyboard focus")
					}
				}
				tt.Key(0, ui.KeyEscape)
				tt.Frame()
				if e.tableSel.ok || e.Anchor != e.Caret {
					t.Fatal("Escape retained a selection")
				}
			})
		}
	}
}

func TestTableBatchDeleteOffscreenCaret(t *testing.T) {
	e, tt := newTester("| A | B | C |\n|---|---|---|\n" + strings.Repeat("| a | keep | c |\n", 120))
	focus(e, tt)
	tab := e.Doc.Blocks[0]
	id := tab.Children[2].Children[1].ID
	l, _ := e.Engine.LeafByID(id)
	e.SetSelection(l.Start+1, l.Start+1)
	tt.Type("X")
	tt.Advance(time.Second)
	d, _ := e.tableDecoration(tab.ID)
	e.Scroll.SetY(d.rows[59] - 300)
	tt.Frame()
	clickInputLine(t, e, tt, tab.ID, true, 59, 0)
	clickInputLine(t, e, tt, tab.ID, true, 61, ui.Shift)
	if !tt.HasText("已选 3 行") || !slices.Equal(e.tableSel.indices(), []int{59, 60, 61}) {
		t.Fatalf("wrong rows selected: %+v", e.tableSel)
	}
	rowIDs := func() []string {
		var ids []string
		for _, row := range e.Doc.Blocks[0].Children {
			ids = append(ids, row.ID)
		}
		return ids
	}
	before := rowIDs()
	want := slices.Delete(slices.Clone(before), 59, 62)
	y := e.Scroll.Y()
	if y <= d.rows[3] {
		t.Fatal("editing cell still visible")
	}
	tt.Key(0, ui.KeyBackspace)
	tt.Advance(2 * time.Second)
	l = e.Engine.LeafAt(e.Caret)
	if !slices.Equal(rowIDs(), want) {
		t.Fatal("expected only rows 60–62 to be removed")
	}
	t.Logf("scroll %v -> %v, same cell=%v, text=%q, offset=%d", y, e.Scroll.Y(), l.Block.ID == id, l.Block.Text(), e.Caret-l.Start)
	if l.Block.ID != id || l.Block.Text() != "kXeep" || e.Anchor != e.Caret || e.Caret-l.Start != 2 || e.Scroll.Y() != y {
		t.Fatalf("scroll %v -> %v, caret %q +%d", y, e.Scroll.Y(), l.Block.Text(), e.Caret-l.Start)
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Advance(time.Second)
	if !slices.Equal(rowIDs(), before) {
		t.Fatal("batch undo failed")
	}
}

func TestTableLineToggleOff(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rows  bool
		first int
	}{
		{"rows", true, 59}, {"columns", false, 0},
	} {
		for _, action := range []string{"backspace", "paste", "type"} {
			t.Run(tc.name+"/"+action, func(t *testing.T) {
				e, tt := newTester("unrelated text\n\n| A | B | C |\n|---|---|---|\n" + strings.Repeat("| a | keep | c |\n", 120))
				focus(e, tt)
				tab := e.Doc.Blocks[1]
				if tc.rows {
					e.SetSelection(0, 9)
				} else {
					e.SetSelection(9, 9)
				}
				tt.Advance(time.Second)
				d, _ := e.tableDecoration(tab.ID)
				if tc.rows {
					e.Scroll.SetY(d.rows[59] - 300)
					tt.Frame()
				}
				y := e.Scroll.Y()
				clickInputLine(t, e, tt, tab.ID, tc.rows, tc.first, 0)
				for _, i := range []int{tc.first + 2, tc.first + 2, tc.first} {
					clickInputLine(t, e, tt, tab.ID, tc.rows, i, ui.Cmd)
				}
				leaf := e.Engine.LeafAt(e.Caret)
				_, row, col, ok := e.Engine.CellAt(leaf.Block.ID)
				if !ok || (tc.rows && row != tc.first) || (!tc.rows && col != tc.first) {
					t.Errorf("unexpected caret at row %d, column %d", row, col)
				}
				switch action {
				case "backspace":
					tt.Key(0, ui.KeyBackspace)
				case "paste":
					tt.SetClipboard("X")
					tt.Key(ui.Cmd, ui.KeyV)
				case "type":
					tt.Type("X")
				}
				tt.Advance(2 * time.Second)
				if e.tableSel.ok || leaf.Owner != tab.ID || e.Doc.Blocks[0].Text() != "unrelated text" || e.Scroll.Y() != y {
					t.Fatalf("line=%v focus=%q paragraph=%q scroll=%v -> %v", e.tableSel.ok, leaf.Block.Kind, e.Doc.Blocks[0].Text(), y, e.Scroll.Y())
				}
				if action != "backspace" && !strings.HasPrefix(e.Engine.BlockByID(leaf.Block.ID).Text(), "X") {
					t.Fatal("input did not reach the active cell")
				}
			})
		}
	}
}

func TestTableLineSelectAll(t *testing.T) {
	for _, tc := range []struct {
		name        string
		rows, multi bool
	}{
		{"row", true, false}, {"rows", true, true}, {"column", false, false}, {"columns", false, true},
	} {
		for _, via := range []string{"context", "native", "shortcut"} {
			t.Run(tc.name+"/"+via, func(t *testing.T) {
				e, tt := newTester("before text\n\n| A | B | C |\n|---|---|---|\n" + strings.Repeat("| a | keep | c |\n", 10) + "\nafter text")
				focus(e, tt)
				id := e.Doc.Blocks[1].ID
				e.SetSelection(6, 6)
				clickInputLine(t, e, tt, id, tc.rows, 1, 0)
				if tc.multi {
					clickInputLine(t, e, tt, id, tc.rows, 2, ui.Shift)
				}
				tt.SetClipboard("sentinel")
				switch via {
				case "context":
					b, _ := tt.Find("文档")
					d, _ := e.tableDecoration(id)
					tt.RightClickAt(ui.Point{X: b.X + d.cols[1] + 25, Y: b.Y + (d.rows[4]+d.rows[5])/2})
					tt.Frame()
					if err := tt.Click("全选"); err != nil {
						t.Fatal(err)
					}
					tt.Advance(250 * time.Millisecond)
				case "native":
					if !tt.Command("selectAll") {
						t.Fatal("selectAll not handled")
					}
				case "shortcut":
					tt.Key(ui.Cmd, ui.KeyA)
				}
				tt.Key(ui.Cmd, ui.KeyC)
				clip := tt.Clipboard()
				if e.tableSel.ok || e.Anchor != 0 || e.Caret != e.Len() || !strings.Contains(clip, "before text") || !strings.Contains(clip, "after text") || !strings.Contains(clip, "keep") {
					t.Fatalf("line=%v selection=%d:%d clipboard=%q", e.tableSel.ok, e.Anchor, e.Caret, clip)
				}
			})
		}
	}
}

func TestTableLineEmptyHistory(t *testing.T) {
	for _, cmd := range []string{"undo", "redo"} {
		t.Run(cmd, func(t *testing.T) {
			e, tt := newTester("before text\n\n| A | B | C |\n|---|---|---|\n| a | b | c |")
			focus(e, tt)
			e.SetSelection(6, 6)
			id := e.Doc.Blocks[1].ID
			clickInputLine(t, e, tt, id, false, 0, 0)
			clickInputLine(t, e, tt, id, false, 2, ui.Cmd)
			mods := ui.Cmd
			if cmd == "redo" {
				mods |= ui.Shift
			}
			tt.Key(mods, ui.KeyZ)
			tt.Type("X")
			if e.tableSel.multi == nil || e.Doc.Blocks[0].Text() != "before text" {
				t.Fatal("empty history dropped the selection or edited unrelated text")
			}
		})
	}
}

func TestTableLinePointerExit(t *testing.T) {
	for _, action := range []string{"resize", "dragRow", "dragColumn"} {
		t.Run(action, func(t *testing.T) {
			e, tt := newTester("before text\n\n| A | B | C |\n|---|---|---|\n" + strings.Repeat("| a | keep | c |\n", 10))
			focus(e, tt)
			id := e.Doc.Blocks[1].ID
			e.SetSelection(6, 6)
			clickInputLine(t, e, tt, id, true, 5, 0)
			clickInputLine(t, e, tt, id, true, 7, ui.Cmd)
			b, _ := tt.Find("文档")
			d, _ := e.tableDecoration(id)
			var from, to ui.Point
			switch action {
			case "resize":
				from = ui.Point{X: d.cols[1], Y: d.rows[0] + 12}
				to = ui.Point{X: from.X + 20, Y: from.Y}
			case "dragRow":
				from = rowBar(d, 3).Center()
				to = ui.Point{X: from.X, Y: from.Y + 7}
			case "dragColumn":
				from = columnBar(d, 1).Center()
				to = ui.Point{X: from.X + 7, Y: from.Y}
			}
			tt.Drag(ui.Point{X: b.X + from.X, Y: b.Y + from.Y}, ui.Point{X: b.X + to.X, Y: b.Y + to.Y})
			tt.Frame()
			if action == "resize" {
				if len(e.Doc.Blocks[1].Widths) == 0 {
					t.Fatal("resize missed")
				}
				if e.tableSel.ok || e.Engine.LeafAt(e.Caret).Owner != id {
					t.Fatal("resize did not leave the caret in the table")
				}
				e.SetSelection(6, 6)
				clickInputLine(t, e, tt, id, true, 5, 0)
				if err := tt.Click("恢复自动列宽"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if len(e.Doc.Blocks[1].Widths) != 0 {
					t.Fatal("reset missed")
				}
			}
			tt.Type("X")
			if e.tableSel.ok || e.Doc.Blocks[0].Text() != "before text" || e.Engine.LeafAt(e.Caret).Owner != id {
				t.Fatalf("line=%v paragraph=%q", e.tableSel.ok, e.Doc.Blocks[0].Text())
			}
		})
	}
}
