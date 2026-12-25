package editor

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func saveDeleteFocusSnapshot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if dir := os.Getenv("ARCMD_SNAPSHOT"); dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
}

func checkTableFocus(t *testing.T, e *Editor, cellID string) {
	t.Helper()
	if !e.tableCellSel.ok || !e.tableCellSel.focusOnly || e.tableCellSel.cellID != cellID || e.tableSel.ok || e.tableToolbarState() != (tableToolbarKey{}) {
		t.Fatalf("expected only a focus border on %s, got %+v", cellID, e.tableCellSel)
	}
}

func TestTableDeleteCellFocusNavigation(t *testing.T) {
	e, tt := newTester("| A | B | C |\n|---|---|---|\n| a1 | b1 | c1 |\n| a2 | b2 | c2 |")
	focus(e, tt)
	table := e.Doc.Blocks[0]
	origin := table.Children[1].Children[1].ID
	target := table.Children[2].Children[1].ID
	e.Engine.FocusBlock(origin)
	e.SelectTableLine(table.ID, true, 1)
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	checkTableFocus(t, e, target)
	for _, key := range []ui.Key{ui.KeyBackspace, ui.KeyDelete} {
		tt.Key(0, key)
		tt.Frame()
		checkTableFocus(t, e, target)
		if table.Children[1].Children[1].Text() != "b2" {
			t.Fatal("repeat deletion cleared the neighbor")
		}
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if e.tableCellSel.ok || e.Engine.LeafAt(e.Caret).Block.ID != origin {
		t.Fatal("undo retained stale focus")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	tt.Frame()
	checkTableFocus(t, e, target)
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	checkTableFocus(t, e, e.Doc.Blocks[0].Children[1].Children[2].ID)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if e.tableCellSel.ok || !e.focused {
		t.Fatal("Enter should edit the focused cell")
	}
	tt.Type("!")
	if got := e.Engine.LeafAt(e.Caret).Block.Text(); got != "c2!" {
		t.Fatalf("edited %q", got)
	}
	e.SelectTableLine(table.ID, false, 2)
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	checkTableFocus(t, e, target)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if e.tableCellSel.ok || len(e.blocks.ids) > 0 || e.focused {
		t.Fatal("Escape should dismiss focus without selecting the table")
	}
}

func checkTableHint(t *testing.T, e *Editor, id string, rows bool, index int) {
	t.Helper()
	want := tableSelection{id: id, rows: rows, index: index, ok: true}
	if e.tableHint != want || e.tableSel.ok || e.tableCellSel.ok || e.tableToolbarState() != (tableToolbarKey{}) || e.reveal {
		t.Fatalf("want only bar %+v, got hint=%+v line=%+v cell=%+v", want, e.tableHint, e.tableSel, e.tableCellSel)
	}
}

func TestTableDeletePassiveBar(t *testing.T) {
	e, tt := newTester("Intro\n\n| A | B | C | D |\n|---|---|---|---|\n" + strings.Repeat("| a | b | c | d |\n", 80))
	focus(e, tt)
	id := e.Doc.Blocks[1].ID
	d, _ := e.tableDecoration(id)
	e.Scroll.SetY(d.rows[40] - 300)
	tt.Frame()
	y := e.Scroll.Y()
	click := func(r ui.Rect) {
		t.Helper()
		b, _ := tt.Find("文档")
		point := ui.Point{X: b.X + r.X + r.W/2, Y: b.Y + r.Y + r.H/2}
		tt.MoveTo(point)
		tt.Frame()
		tt.ClickAt(point)
		tt.Frame()
	}
	click(rowBar(d, 40))
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	tt.MoveTo(ui.Point{X: 10, Y: 450})
	tt.Advance(3 * time.Second)
	checkTableHint(t, e, id, true, 40)
	saveDeleteFocusSnapshot(t, tt, "table-delete-row-hint.png")
	v := e.Version()
	tt.Type("x")
	tt.Key(0, ui.KeyDelete)
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if e.Version() != v || e.Scroll.Y() != y {
		t.Fatal("passive marker edited content or scrolled")
	}
	e.Scroll.SetY(y + 80)
	tt.Frame()
	checkTableHint(t, e, id, true, 40)
	d, _ = e.tableDecoration(id)
	e.SelectTableLine(id, false, 3)
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	checkTableHint(t, e, id, false, 2)
	d, _ = e.tableDecoration(id)
	click(ui.Rect{X: d.cols[1], Y: d.rows[41], W: d.cols[2] - d.cols[1], H: d.rows[42] - d.rows[41]})
	if e.tableHint.ok || e.tableCellSel.ok || e.LeafAt(e.Caret).Block != e.Doc.Blocks[1].Children[41].Children[1] {
		t.Fatal("click did not return to editing")
	}
}

func TestTableDeleteLastRowHintHistory(t *testing.T) {
	e, tt := newTester("Intro\n\n| A | B |\n|---|---|\n| a | b |\n| c | d |")
	focus(e, tt)
	id := e.Doc.Blocks[1].ID
	e.SelectTableLine(id, true, 2)
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	checkTableHint(t, e, id, true, 1)
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	// The marker follows the restored line, not the previous deletion gap.
	checkTableHint(t, e, id, true, 2)
	if len(e.Doc.Blocks[1].Children) != 3 {
		t.Fatal("undo did not restore the last row")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	tt.Frame()
	checkTableHint(t, e, id, true, 1)
}

func TestDeleteOtherLineKeepsCell(t *testing.T) {
	e, tt := newTester("| A | B | C | D |\n|---|---|---|---|\n| a1 | b1 | c1 | d1 |\n| a2 | b2 | c2 | d2 |\n| a3 | b3 | c3 | d3 |")
	focus(e, tt)
	table := e.Doc.Blocks[0]
	origin := table.Children[2].Children[1]
	e.Engine.FocusBlock(origin.ID)
	e.SetSelection(e.Caret+1, e.Caret+1)
	for _, line := range []struct {
		rows bool
		at   int
	}{{true, 3}, {true, 1}, {false, 3}, {false, 0}} {
		e.SelectTableLine(table.ID, line.rows, line.at)
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
		checkTableFocus(t, e, origin.ID)
	}
	tt.Type("X")
	if origin.Text() != "bX2" || table.Children[1].Children[1].Text() != "c2" {
		t.Fatal("typing changed the wrong cell")
	}
}

func TestTableHintKeyboard(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  ui.Key
		mods ui.Modifiers
		last bool
	}{
		{"escape", ui.KeyEscape, 0, false}, {"tab", ui.KeyTab, 0, false}, {"backtab", ui.KeyTab, ui.Shift, true},
		{"right", ui.KeyRight, 0, false}, {"down", ui.KeyDown, 0, false}, {"up", ui.KeyUp, 0, true}, {"left", ui.KeyLeft, 0, true},
		{"enter", ui.KeyEnter, 0, false}, {"edit", ui.KeyF2, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, tt := newTester("Intro\n\n| A | B | C |\n|---|---|---|\n" + strings.Repeat("| a | b | c |\n", 80))
			focus(e, tt)
			table := e.Doc.Blocks[1]
			d, _ := e.tableDecoration(table.ID)
			e.Scroll.SetY(d.rows[40] - 300)
			tt.Frame()
			y := e.Scroll.Y()
			e.SelectTableLine(table.ID, false, 1)
			tt.Key(0, ui.KeyDelete)
			tt.Frame()
			checkTableHint(t, e, table.ID, false, 1)
			tt.Key(tc.mods, tc.key)
			tt.Frame()
			if e.tableHint.ok {
				t.Fatal("marker still active")
			}
			if tc.key == ui.KeyEscape {
				if e.focused || e.tableCellSel.ok || e.Scroll.Y() != y {
					t.Fatal("escape did not dismiss marker cleanly")
				}
				return
			}
			d, _ = e.tableDecoration(table.ID)
			top := e.tableBodyTop(d)
			_, r, c, ok := e.Engine.CellAt(e.LeafAt(e.Caret).Block.ID)
			if !ok || c != 1 || d.rows[r] < top || d.rows[r+1] > y+e.viewport {
				t.Fatalf("unexpected destination (%d,%d)", r, c)
			}
			if tc.last && d.rows[r+2] <= y+e.viewport || !tc.last && d.rows[r-1] >= top {
				t.Fatalf("wrong edge row %d", r)
			}
			if tc.key == ui.KeyEnter || tc.key == ui.KeyF2 {
				tt.Type("X")
				if e.tableCellSel.ok || e.LeafAt(e.Caret).Block.Text() != "cX" {
					t.Fatal("edit did not enter marked column")
				}
			} else {
				checkTableFocus(t, e, table.Children[r].Children[1].ID)
				tt.Key(0, ui.KeyLeft)
				tt.Frame()
				checkTableFocus(t, e, table.Children[r].Children[0].ID)
			}
		})
	}
}

func TestTableRowHintKeyboard(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		e, tt := newTester("Intro\n\n| A | B | C |\n|---|---|---|\n| a1 | b1 | c1 |\n| a2 | b2 | c2 |")
		focus(e, tt)
		table := e.Doc.Blocks[1]
		e.SelectTableLine(table.ID, true, 1)
		tt.Key(0, ui.KeyDelete)
		tt.Frame()
		checkTableHint(t, e, table.ID, true, 1)
		col := 0
		if reverse {
			tt.Key(ui.Shift, ui.KeyTab)
			col = 2
		} else {
			tt.Key(0, ui.KeyTab)
		}
		tt.Frame()
		checkTableFocus(t, e, table.Children[1].Children[col].ID)
	}
}

func TestTableReturnToEditingPosition(t *testing.T) {
	e, tt := newTester("| A | B | C | D |\n|---|---|---|---|\n" + strings.Repeat("| a | B005 | c | d |\n", 90))
	focus(e, tt)
	table := e.Doc.Blocks[0]
	id := table.Children[5].Children[1].ID
	e.Engine.FocusBlock(id)
	e.SetSelection(e.Caret+2, e.Caret+2)
	tt.Frame()
	d, _ := e.tableDecoration(table.ID)
	e.Scroll.SetY(d.rows[60] - 300)
	tt.Frame()
	y := e.Scroll.Y()
	for _, rows := range []bool{true, false} {
		at := 0
		if rows {
			at = 60
		}
		e.SelectTableLine(table.ID, rows, at)
		tt.Key(0, ui.KeyDelete)
		tt.Frame()
		checkTableFocus(t, e, id)
		if !e.tableHint.matches(table.ID, rows, at) || e.Scroll.Y() != y || !e.passiveTableHint() {
			t.Fatal("deletion lost marker or moved viewport")
		}
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	tt.Frame()
	checkTableFocus(t, e, id)
	e.Scroll.SetY(0)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Type("X")
	if e.tableHint.ok || e.tableCellSel.ok || e.Doc.Blocks[0].Children[5].Children[0].Text() != "B0X05" {
		t.Fatal("did not resume at retained text position")
	}
}
func TestTableDeleteCaretAndScroll(t *testing.T) {
	e, tt := newTester("| A | B | C | D |\n|---|---|---|---|\n" + strings.Repeat("| a | b | c | d |\n", 80))
	focus(e, tt)
	table := e.Doc.Blocks[0]
	e.Engine.FocusBlock(table.Children[40].Children[2].ID)
	tt.Frame()
	for _, d := range e.decorations {
		if d.kind == "table" {
			e.Scroll.SetY(d.rows[40] - 300)
		}
	}
	tt.Frame()
	y := e.Scroll.Y()
	if y < 650 {
		t.Fatal("expected scrolled table", y)
	}
	for _, rows := range []bool{true, true, false} {
		want := table.Children[41].Children[2]
		if rows {
			bounds, _ := tt.Find("文档")
			for _, d := range e.decorations {
				if d.kind == "table" {
					r := rowBar(d, 40)
					point := ui.Point{X: bounds.X + r.X + r.W/2, Y: bounds.Y + r.Y + r.H/2}
					tt.MoveTo(point)
					tt.Frame()
					tt.ClickAt(point)
					break
				}
			}
			tt.Frame()
			if err := tt.Click("删除行"); err != nil {
				t.Fatal(err)
			}
		} else {
			want = table.Children[40].Children[3]
			e.SelectTableLine(table.ID, false, 2)
			e.invalidate()
			tt.Frame()
			if err := tt.Click("删除列"); err != nil {
				t.Fatal(err)
			}
		}
		tt.Frame()
		tt.Advance(time.Second)
		checkTableFocus(t, e, want.ID)
		if e.Engine.LeafAt(e.Caret).Block != want || e.Caret != e.Engine.LeafAt(e.Caret).End || e.Scroll.Y() != y || e.tableSel.ok {
			t.Fatalf("rows=%v caret=%s want=%s scroll=%v want=%v", rows, e.Engine.LeafAt(e.Caret).Block.ID, want.ID, e.Scroll.Y(), y)
		}
	}
}
