package editor

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestTableMultiSelect(t *testing.T) {
	for _, tc := range []struct {
		name                string
		rows                bool
		first, last, toggle int
	}{
		{"rows", true, 60, 63, 61}, {"columns", false, 4, 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, tt := newTester("| A | B | C | D | E | F |\n|---|---|---|---|---|---|\n" + strings.Repeat("| a | b | c | d | e | f |\n", 120))
			focus(e, tt)
			table := e.Doc.Blocks[0]
			row := 2
			if tc.rows {
				row = 58
			}
			origin := table.Children[row].Children[2].ID
			survivor := table.Children[61].ID
			e.Engine.FocusBlock(origin)
			tt.Frame()
			d, _ := e.tableDecoration(table.ID)
			if tc.rows {
				e.Scroll.SetY(d.rows[60] - 300)
			}
			tt.Frame()
			y := e.Scroll.Y()
			click := func(rows bool, i int, mods ui.Modifiers) {
				t.Helper()
				b, _ := tt.Find("文档")
				d, _ := e.tableDecoration(table.ID)
				var r ui.Rect
				if rows {
					r = rowBar(d, i)
				} else {
					r = columnBar(d, i)
				}
				point := ui.Point{X: b.X + r.X + r.W/2, Y: b.Y + r.Y + r.H/2}
				tt.HoldModifiers(mods)
				tt.MoveTo(point)
				tt.ClickAt(point)
				tt.HoldModifiers(0)
				tt.Frame()
			}
			click(tc.rows, tc.first, 0)
			click(tc.rows, tc.last, ui.Shift)
			if !e.tableSel.ok || len(e.tableSel.indices()) != 4 {
				t.Fatalf("shift: %v", e.tableSel.indices())
			}
			click(tc.rows, tc.toggle, ui.Cmd)
			want := []int{60, 62, 63}
			if !tc.rows {
				want = []int{1, 3, 4}
			}
			if !slices.Equal(e.tableSel.indices(), want) {
				t.Fatalf("toggle: %v", e.tableSel.indices())
			}
			click(tc.rows, tc.toggle, ui.Cmd)
			click(tc.rows, tc.toggle, ui.Cmd)
			if !slices.Equal(e.tableSel.indices(), want) {
				t.Fatal("toggle did not round trip")
			}
			saveMultiSnapshot(t, tt, "multi-"+tc.name+".png")
			if tc.rows {
				tt.Key(0, ui.KeyBackspace)
			} else if err := tt.Click("删除 3 列"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			verify := func() {
				t.Helper()
				table := e.Doc.Blocks[0]
				if tc.rows {
					if len(table.Children) != 118 || table.Children[60].ID != survivor {
						t.Fatalf("rows %d", len(table.Children))
					}
				} else if len(table.Children[0].Children) != 3 || table.Children[0].Children[1].Text() != "C" {
					t.Fatalf("columns %d", len(table.Children[0].Children))
				}
				if e.Engine.LeafAt(e.Caret).Block.ID != origin {
					t.Fatal("lost surviving cell")
				}
			}
			verify()
			if e.Scroll.Y() != y {
				t.Fatal("batch scrolled")
			}
			tt.Key(ui.Cmd, ui.KeyZ)
			tt.Frame()
			if len(e.Doc.Blocks[0].Children) != 121 || len(e.Doc.Blocks[0].Children[0].Children) != 6 {
				t.Fatal("one undo did not restore all lines")
			}
			tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
			tt.Frame()
			verify()
		})
	}
}

func TestTableMultiSelectRangeAndWholeTable(t *testing.T) {
	e, tt := newTester("| A | B | C | D |\n|---|---|---|---|\n" + strings.Repeat("| a | b | c | d |\n", 80))
	focus(e, tt)
	id := e.Doc.Blocks[0].ID
	d, _ := e.tableDecoration(id)

	tt.Frame()
	click := func(i int, mods ui.Modifiers) {
		b, _ := tt.Find("文档")
		point := columnBar(d, i)
		tt.HoldModifiers(mods)
		tt.MoveTo(ui.Point{X: b.X + point.X + point.W/2, Y: b.Y + point.Y + point.H/2})
		tt.ClickAt(ui.Point{X: b.X + point.X + point.W/2, Y: b.Y + point.Y + point.H/2})
		tt.HoldModifiers(0)
		tt.Frame()
	}
	e.SelectTableLine(id, true, 40)
	click(0, ui.Cmd)
	if e.tableSel.rows || e.tableSel.multi != nil || !e.tableSel.matches(id, false, 0) {
		t.Fatal("mixed rows and columns")
	}
	click(3, ui.Shift)
	click(1, ui.Shift)
	if !slices.Equal(e.tableSel.indices(), []int{0, 1}) {
		t.Fatal("shift lost original anchor")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if e.tableSel.ok {
		t.Fatal("escape did not clear selection")
	}
	click(0, 0)
	click(0, ui.Cmd)
	if e.tableSel.ok {
		t.Fatal("could not deselect last column")
	}
	click(0, 0)
	click(3, ui.Shift)
	if err := tt.Click("删除表格"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if e.Doc.Blocks[0].Kind == "table" {
		t.Fatal("whole table retained")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if e.Doc.Blocks[0].ID != id || len(e.Doc.Blocks[0].Children[0].Children) != 4 {
		t.Fatal("whole table did not return")
	}
}

func TestTableMultiFormat(t *testing.T) {
	for _, rows := range []bool{true, false} {
		name := "columns"
		if rows {
			name = "rows"
		}
		t.Run(name, func(t *testing.T) {
			e, tt := newTester("| A | B | C | D | E | F |\n|---|---|---|---|---|---|\n" + strings.Repeat("| a | b | c | d | e | f |\n", 100))
			focus(e, tt)
			table := e.Doc.Blocks[0]
			e.Engine.FocusBlock(table.Children[5].Children[1].ID)
			tt.Frame()
			d, _ := e.tableDecoration(table.ID)
			e.Scroll.SetY(d.rows[60] - 300)
			tt.Frame()
			y := e.Scroll.Y()
			first, last := 1, 3
			label := "已选 2 列"
			if rows {
				first, last = 60, 62
				label = "已选 2 行"
			}
			e.SelectTableLine(table.ID, rows, first)
			e.pressTableLine(table.ID, rows, last, ui.Cmd)
			e.invalidate()
			tt.Frame()
			if !tt.HasText(label) || tt.HasText("在左侧插入列") || tt.HasText("在上方插入行") {
				t.Fatal("unexpected multi toolbar", tt.Texts())
			}
			if rows {
				b, _ := tt.Find("文档")
				r, _ := tt.Find(label)
				if r.Y+r.H > b.Y+d.rows[first] && r.Y < b.Y+d.rows[last+1] {
					t.Fatal("toolbar obscured selection")
				}
			}
			click := func(labels ...string) {
				t.Helper()
				for _, label := range labels {
					if err := tt.Click(label); err != nil {
						t.Fatal(label, err)
					}
					tt.Frame()
				}
				if e.Scroll.Y() != y || e.tableSel.multi == nil {
					t.Fatalf("%s changed scroll or selection: %v vs %v", labels, e.Scroll.Y(), y)
				}
			}
			click("加粗")
			click("单元格背景颜色", "单元格背景：浅蓝")
			click("文字颜色", "字色：红色")
			click("水平对齐", "居中对齐")
			click("垂直对齐", "底部对齐")
			saveMultiSnapshot(t, tt, "format-"+name+".png")
			verify := func(bold, align bool) {
				t.Helper()
				for ri, row := range e.Doc.Blocks[0].Children {
					for ci, cell := range row.Children {
						idx := ci
						if rows {
							idx = ri
						}
						selected := idx == first || idx == last
						st := cell.Runs[0].Style
						if st.Bold != (bold && selected) || (st.Color == "red") != selected || (cell.Background == "light-blue") != selected || (cell.Align == "center") != selected || (cell.VAlign == "bottom") != (align && selected) {
							t.Fatalf("cell (%d,%d) selected=%v bold=%v color=%s fill=%s align=%s vertical=%s", ri, ci, selected, st.Bold, st.Color, cell.Background, cell.Align, cell.VAlign)
						}
					}
				}
			}
			verify(true, true)
			tt.Key(ui.Cmd, ui.KeyB)
			tt.Frame()
			verify(false, true)
			if e.Scroll.Y() != y {
				t.Fatal("keyboard formatting scrolled")
			}
			tt.Key(ui.Cmd, ui.KeyZ)
			tt.Frame()
			verify(true, true)
			tt.Key(ui.Cmd, ui.KeyZ)
			tt.Frame()
			verify(true, false)
		})
	}
}

func TestTableMultiToolbarClearsAdjacentRows(t *testing.T) {
	e, tt := newTester("| A | B | C | D |\n|---|---|---|---|\n| A001 | B001 | C001 | D001 |\n| A002 | B002 | C002 | D002 |\n| A003 | B003 | C003 | D003 |\n| A004 | B004 | C004 | D004 |\n| A005 | B005 | C005 | D005 |")
	focus(e, tt)
	id := e.Doc.Blocks[0].ID
	d, _ := e.tableDecoration(id)
	b, _ := tt.Find("文档")
	for _, idx := range []int{3, 4} {
		if idx == 4 {
			tt.HoldModifiers(ui.Shift)
		}
		r := rowBar(d, idx)
		pt := ui.Point{X: b.X + r.X + r.W/2, Y: b.Y + r.Y + r.H/2}
		tt.MoveTo(pt)
		tt.ClickAt(pt)
		tt.HoldModifiers(0)
		tt.Frame()
	}
	r, ok := tt.Find("删除 2 行")
	if !ok || (r.Y-8+40 > b.Y+d.rows[3] && r.Y-8 < b.Y+d.rows[5]) {
		t.Fatalf("toolbar covers selected row: %+v", r)
	}
	saveMultiSnapshot(t, tt, "format-adjacent.png")
}
func saveMultiSnapshot(t *testing.T, tt *ui.Tester, name string) {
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
