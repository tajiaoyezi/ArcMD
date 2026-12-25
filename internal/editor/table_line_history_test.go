package editor

import (
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
)

// Start with a text anchor above the viewport, then act on handles in the middle
// of a long table. The original paragraph must never become an input target.
func historyTable(t *testing.T, rows bool, mods ui.Modifiers) (*Editor, *ui.Tester, string) {
	t.Helper()
	e, tt := newTester("unrelated text\n\n| A | B | C | D |\n|---|---|---|---|\n" + strings.Repeat("| a | keep | c | d |\n", 120))
	focus(e, tt)
	id := e.Doc.Blocks[1].ID
	e.SetSelection(0, 9)
	tt.Advance(time.Second)
	d, _ := e.tableDecoration(id)
	e.Scroll.SetY(d.rows[59] - 300)
	tt.Frame()
	first := 59
	if !rows {
		first = 0
	}
	click := func(i int, m ui.Modifiers) {
		t.Helper()
		if rows {
			clickInputLine(t, e, tt, id, true, i, m)
			return
		}
		b, _ := tt.Find("文档")
		d, _ := e.tableDecoration(id)
		top, _ := e.stickyTableTop(d)
		r := columnBar(d, i)
		pt := ui.Point{X: b.X + r.X + r.W/2, Y: b.Y + r.Y + r.H/2 + top - d.rect.Y}
		tt.HoldModifiers(m)
		tt.MoveTo(pt)
		tt.Frame()
		tt.ClickAt(pt)
		tt.HoldModifiers(0)
		tt.Frame()
		if !e.tableSel.matches(id, false, i) {
			t.Fatalf("missed sticky column %d", i)
		}
	}
	click(first, 0)
	if mods != 0 {
		click(first+2, mods)
	}
	return e, tt, id
}

func TestTableLineShiftClickText(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows bool
		mods ui.Modifiers
	}{
		{"single", true, 0}, {"range", true, ui.Shift}, {"disjoint", true, ui.Cmd}, {"columns", false, ui.Cmd},
	} {
		for _, action := range []string{"type", "paste", "backspace"} {
			t.Run(tc.name+"/"+action, func(t *testing.T) {
				e, tt, id := historyTable(t, tc.rows, tc.mods)
				y := e.Scroll.Y()
				b, _ := tt.Find("文档")
				d, _ := e.tableDecoration(id)
				pt := ui.Point{X: b.X + d.cols[1] + 16, Y: b.Y + (d.rows[64]+d.rows[65])/2}
				tt.HoldModifiers(ui.Shift)
				tt.ClickAt(pt)
				tt.HoldModifiers(0)
				tt.Frame()
				if e.Anchor != e.Caret || e.Engine.LeafAt(e.Caret).Block.ID != e.Doc.Blocks[1].Children[64].Children[1].ID {
					t.Fatalf("Shift-click reused an old anchor: %d:%d", e.Anchor, e.Caret)
				}
				switch action {
				case "type":
					tt.Type("X")
				case "paste":
					tt.SetClipboard("X")
					tt.Key(ui.Cmd, ui.KeyV)
				case "backspace":
					tt.Key(0, ui.KeyBackspace)
				}
				tt.Advance(2 * time.Second)
				if e.Doc.Blocks[0].Text() != "unrelated text" || e.Scroll.Y() != y || len(e.Doc.Blocks[1].Children) != 121 {
					t.Fatal("edit escaped the target cell or scrolled")
				}
			})
		}
	}
}

func TestTableLineHistoryInput(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows bool
		mods ui.Modifiers
	}{
		{"row", true, 0}, {"rows", true, ui.Shift}, {"disjointRows", true, ui.Cmd}, {"column", false, 0}, {"columns", false, ui.Shift}, {"disjointColumns", false, ui.Cmd},
	} {
		for _, action := range []string{"bold", "delete", "format"} {
			t.Run(tc.name+"/"+action, func(t *testing.T) {
				e, tt, id := historyTable(t, tc.rows, tc.mods)
				y := e.Scroll.Y()
				states := []*document.Document{e.Doc.Clone()}
				record := func() {
					tt.Frame()
					if document.SameDocument(states[len(states)-1], e.Doc) {
						t.Fatal("edit had no effect")
					}
					states = append(states, e.Doc.Clone())
				}
				switch action {
				case "bold":
					tt.Key(ui.Cmd, ui.KeyB)
					record()
				case "delete":
					tt.Key(0, ui.KeyBackspace)
					record()
				case "format":
					for _, labels := range [][]string{{"单元格背景颜色", "单元格背景：浅蓝"}, {"文字颜色", "字色：红色"}, {"水平对齐", "居中对齐"}, {"垂直对齐", "底部对齐"}} {
						for _, label := range labels {
							if err := tt.Click(label); err != nil {
								t.Fatal(err)
							}
							tt.Frame()
						}
						record()
					}
				}
				check := func(i int) {
					t.Helper()
					tt.Advance(2 * time.Second)
					if !e.tableHint.ok || e.tableHint.id != id || !e.passiveTableHint() || e.tableSel.ok {
						t.Fatalf("step %d: unsafe focus: %+v", i, e.tableHint)
					}
					tt.SetClipboard("X")
					tt.Key(ui.Cmd, ui.KeyV)
					tt.Key(0, ui.KeyBackspace)
					tt.Type("X")
					tt.Compose("文", 1)
					tt.Type("文")
					tt.Advance(2 * time.Second)
					if e.Scroll.Y() != y || !document.SameDocument(states[i], e.Doc) || e.Composing() {
						t.Fatalf("step %d changed content or scroll: %v -> %v, %q", i, y, e.Scroll.Y(), e.Doc.Blocks[0].Text())
					}
				}
				for i := len(states) - 2; i >= 0; i-- {
					tt.Key(ui.Cmd, ui.KeyZ)
					check(i)
				}
				for i := 1; i < len(states); i++ {
					tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
					check(i)
				}
			})
		}
	}
}

func TestTableLineHistoryMergedAndText(t *testing.T) {
	e, tt := newTester("outside\n\n| A | B | C |\n|---|---|---|\n" + strings.Repeat("| a | keep | c |\n", 9))
	focus(e, tt)
	id := e.Doc.Blocks[1].ID
	e.Engine.MergeCells(id, document.CellRange{Row0: 2, Row1: 3, Col0: 0, Col1: 1})
	e.sync()
	tt.Frame()
	e.SetSelection(3, 3)
	tt.Type("X")
	tt.Frame()
	original := e.Doc.Clone()
	clickInputLine(t, e, tt, id, true, 3, 0)
	clickInputLine(t, e, tt, id, true, 5, ui.Cmd)
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	formatted := e.Doc.Clone()
	if !formatted.Blocks[1].Children[2].Children[0].Runs[0].Style.Bold {
		t.Fatal("merged anchor not formatted")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if !e.passiveTableHint() || !document.SameDocument(original, e.Doc) {
		t.Fatal("undo failed to protect the merged table")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if e.tableHint.ok || e.Doc.Blocks[0].Text() != "outside" || e.Caret != 3 {
		t.Fatal("ordinary text undo inherited a table marker")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	tt.Frame()
	if e.tableHint.ok || !document.SameDocument(original, e.Doc) {
		t.Fatal("text redo did not restore the text independently")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	tt.Frame()
	if !e.passiveTableHint() || !document.SameDocument(formatted, e.Doc) {
		t.Fatal("redo failed to restore the merged format")
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(ui.Cmd, ui.KeyC)
	if e.tableHint.ok || !strings.Contains(tt.Clipboard(), "outXside") || !strings.Contains(tt.Clipboard(), "keep") {
		t.Fatal("select all after redo used the old paragraph")
	}
}

func TestTableLineHistoryThenTextClick(t *testing.T) {
	e, tt, id := historyTable(t, true, ui.Cmd)
	tt.Key(0, ui.KeyBackspace)
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Advance(time.Second)
	d, _ := e.tableDecoration(id)
	b, _ := tt.Find("文档")
	pt := ui.Point{X: b.X + d.cols[1] + 16, Y: b.Y + (d.rows[64]+d.rows[65])/2}
	tt.HoldModifiers(ui.Shift)
	tt.ClickAt(pt)
	tt.Frame()
	if e.Anchor != e.Caret || e.tableHint.ok || e.Engine.LeafAt(e.Caret).Owner != id {
		t.Fatal("Shift-click extended the pre-table selection")
	}
	start := e.Caret
	pt.Y += d.rows[65] - d.rows[64]
	tt.ClickAt(pt)
	tt.HoldModifiers(0)
	tt.Frame()
	if e.Anchor != start || e.Caret <= start {
		t.Fatal("ordinary Shift-click no longer extends text selection")
	}
}

func TestTableLineRedoAfterClickAway(t *testing.T) {
	e, tt := newTester("outside text\n\n| A | B | C |\n|---|---|---|\n" + strings.Repeat("| a | keep | c |\n", 6))
	focus(e, tt)
	id := e.Doc.Blocks[1].ID
	e.SetSelection(4, 4)
	clickInputLine(t, e, tt, id, true, 3, 0)
	clickInputLine(t, e, tt, id, true, 6, ui.Cmd)
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	// Move the caret before undo. The redo snapshot now points outside the table.
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if e.Anchor != 0 || e.Caret != 0 {
		t.Fatal("caret did not leave table")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if !e.tableHint.matches(id, true, 6) {
		t.Fatal("undo did not mark the restored row")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	tt.Frame()
	if !e.tableHint.matches(id, true, 3) || !e.tableHint.matches(id, true, 4) || e.tableHint.matches(id, true, 6) {
		t.Fatalf("stale gap markers: %v", e.tableHint.indices())
	}
	tt.Key(0, ui.KeyTab)
	tt.Type("X")
	tt.Frame()
	if e.Doc.Blocks[0].Text() != "outside text" || e.Engine.LeafAt(e.Caret).Owner != id {
		t.Fatal("redo left focus outside the table")
	}
}

func TestTableLineHistoryComposition(t *testing.T) {
	for _, name := range []string{"row", "column", "boldRows", "boldColumns", "undoTwice", "commit", "redo"} {
		t.Run(name, func(t *testing.T) {
			e, tt := newTester("outside\n\n| A | B | C |\n|---|---|---|\n| a | b | c |\n| d | e | f |\n| g | h | i |")
			focus(e, tt)
			id := e.Doc.Blocks[1].ID
			before := e.Doc.Clone()
			rows := name != "column" && name != "boldColumns"
			clickInputLine(t, e, tt, id, rows, 1, 0)
			if name == "boldRows" || name == "boldColumns" {
				clickInputLine(t, e, tt, id, rows, 2, ui.Cmd)
				tt.Key(ui.Cmd, ui.KeyB)
			} else {
				tt.Key(0, ui.KeyBackspace)
			}
			tt.Frame()
			edited := e.Doc.Clone()
			if document.SameDocument(before, edited) || e.Engine.HistoryTableLine(false) == nil {
				t.Fatal("missing table edit")
			}
			if name == "redo" {
				e.Command("undo", true)
				tt.Frame()
				if !document.SameDocument(before, e.Doc) || e.Engine.HistoryTableLine(true) == nil {
					t.Fatal("missing table redo")
				}
			}
			b, _ := tt.Find("文档")
			r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: 3, End: 3})
			if !ok {
				t.Fatal("missing paragraph caret")
			}
			tt.ClickAt(ui.Point{X: b.X + r.X + 1, Y: b.Y + r.Y + r.H/2})
			tt.Frame()
			tt.Compose("pin", 3)
			if !e.Composing() || e.Doc.Blocks[0].Text() != "outpinside" || e.tableHint.ok {
				t.Fatal("composition did not start in paragraph")
			}
			want := "outXside"
			switch name {
			case "redo":
				// Redo commits marked text, invalidating the pending table redo.
				e.Command("redo", true)
				want = "outpinXside"
				if len(e.Doc.Blocks[1].Children) != 4 {
					t.Fatal("redo reapplied deletion")
				}
			default:
				if name == "commit" {
					tt.Type("拼")
					if e.Composing() || e.Doc.Blocks[0].Text() != "out拼side" {
						t.Fatal("candidate not committed")
					}
				}
				e.Command("undo", true)
				if !document.SameDocument(edited, e.Doc) || e.Engine.HistoryTableLine(false) == nil {
					t.Fatal("undo consumed table edit")
				}
			}
			tt.Frame()
			if e.Composing() || e.tableHint.ok || e.tableSel.ok || e.tableCellSel.ok {
				t.Fatalf("unexpected table focus after composition: %+v", e.tableHint)
			}
			if name == "undoTwice" {
				e.Command("undo", true)
				tt.Frame()
				if !document.SameDocument(before, e.Doc) || !e.tableHint.matches(id, true, 1) {
					t.Fatal("second undo did not restore row and marker")
				}
				return
			}
			tt.Type("X")
			if got := e.Doc.Blocks[0].Text(); got != want {
				t.Fatalf("paragraph = %q, want %q", got, want)
			}
		})
	}
}

func TestTableLineUndoVisibleCaret(t *testing.T) {
	e, tt := newTester("| A | B |\n|---|---|\n| a | keep059 |\n| b | c |\n| d | e |")
	focus(e, tt)
	table := e.Doc.Blocks[0]
	e.Engine.FocusBlock(table.Children[1].Children[1].ID)
	e.SetSelection(e.Caret+3, e.Caret+3)
	tt.Frame()
	clickInputLine(t, e, tt, table.ID, true, 2, 0)
	clickInputLine(t, e, tt, table.ID, true, 3, ui.Shift)
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(e.Doc.Blocks[0].Children) != 2 {
		t.Fatal("expected both rows deleted")
	}
	e.Command("undo", true)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	if rows := e.Doc.Blocks[0].Children; len(rows) != 4 || rows[1].Children[1].Text() != "kep059" {
		t.Fatal("undo did not restore the visible editing position")
	}
}
