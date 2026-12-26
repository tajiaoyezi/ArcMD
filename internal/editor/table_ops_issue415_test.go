package editor

import (
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/canvasinput"
	"github.com/Ciao1019/ArcMD/internal/document"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestMergedCellToolbarHorizontalAlign verifies issue #415 item 2: placing the
// caret inside a merged cell shows a horizontal alignment control that updates
// cell alignment, shifts layout, and round-trips through HTML Markdown.
func TestMergedCellToolbarHorizontalAlign(t *testing.T) {
	e, tt := newTester("| A | B |\n| --- | --- |\n| 1 | 2 |")
	focus(e, tt)
	tbl := e.Doc.Blocks[0]
	e.Engine.MergeCells(tbl.ID, document.CellRange{Row0: 0, Col0: 0, Row1: 1, Col1: 0})
	e.sync()
	e.invalidate()
	tt.Frame()

	if st := e.tableToolbarState(); st.mode != tableToolbarMergedCaret {
		t.Fatalf("expected tableToolbarMergedCaret, got %v", st.mode)
	}
	if err := tt.Click("水平对齐"); err != nil {
		t.Fatalf("merged cell toolbar missing horizontal align button: %v", err)
	}
	tt.Frame()
	if err := tt.Click("居中对齐"); err != nil {
		t.Fatalf("click center align in merged cell toolbar: %v", err)
	}
	tt.Frame()

	cell := tbl.Children[0].Children[0]
	if cell.Align != "center" {
		t.Fatalf("merged cell Align = %q, want center", cell.Align)
	}
	md := ExportMarkdown(e.Doc)
	if !strings.Contains(md, `align="center"`) {
		t.Fatalf("expected align=\"center\" in Markdown export:\n%s", md)
	}
	reimported := ImportMarkdown(md)
	if got := reimported.Blocks[0].Children[0].Children[0].Align; got != "center" {
		t.Fatalf("round-trip merged cell Align = %q, want center", got)
	}
}

// TestSingleCellSelectionAllEntriesAndFormatting verifies issue #415 item 1:
// single cells (including empty cells) can be selected via Escape, left-edge
// click, or drag-out-and-back, and formatted independently with the cell
// toolbar and keyboard shortcuts.
func TestSingleCellSelectionAllEntriesAndFormatting(t *testing.T) {
	e, tt := newTester("| A | B |\n| --- | --- |\n| one |  |")
	focus(e, tt)
	tbl := e.Doc.Blocks[0]

	// 1. Escape inside cell (1,0) selects only that single cell.
	c10 := tbl.Children[1].Children[0]
	l10, _ := e.Engine.LeafByID(c10.ID)
	e.SetSelection(l10.End, l10.End)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !e.tableCellSel.ok || e.tableCellSel.cellID != c10.ID {
		t.Fatalf("Escape did not select single cell (1,0): %+v", e.tableCellSel)
	}
	st := e.tableToolbarState()
	if st.mode != tableToolbarCells || !st.single || st.merged {
		t.Fatalf("unexpected toolbar state for single ordinary cell: %+v", st)
	}
	if _, ok := tt.Find("合并单元格"); ok {
		t.Fatal("single cell toolbar should not show merge button")
	}

	// Format single cell via shortcut (Cmd+B) preceded by standalone modifier key
	// presses (as macOS/Windows native events deliver Cmd/Shift down before B).
	tt.Key(ui.Cmd, ui.KeyUnknown)
	tt.Frame()
	if !e.tableCellSel.ok || e.tableCellSel.cellID != c10.ID {
		t.Fatalf("standalone Cmd press dropped single-cell selection: %+v", e.tableCellSel)
	}
	tt.Key(ui.Shift, ui.KeyUnknown)
	tt.Frame()
	if !e.tableCellSel.ok || e.tableCellSel.cellID != c10.ID {
		t.Fatalf("standalone Shift press dropped single-cell selection: %+v", e.tableCellSel)
	}
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	if !c10.Runs[0].Style.Bold || tbl.Children[0].Children[0].Runs[0].Style.Bold {
		t.Fatalf("Cmd+B should bold only selected cell (1,0)")
	}
	if err := tt.Click("水平对齐"); err != nil {
		t.Fatalf("open single-cell align menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click("右对齐"); err != nil {
		t.Fatalf("click right align: %v", err)
	}
	tt.Frame()
	if c10.Align != "right" || tbl.Children[0].Children[0].Align != "" {
		t.Fatalf("align should affect only cell (1,0): c10=%q c00=%q", c10.Align, tbl.Children[0].Children[0].Align)
	}
	if err := tt.Click("单元格背景颜色"); err != nil {
		t.Fatalf("open cell fill panel: %v", err)
	}
	tt.Frame()
	if err := tt.Click("单元格背景：浅蓝"); err != nil {
		t.Fatalf("pick cell fill color: %v", err)
	}
	tt.Frame()
	if c10.Background != "light-blue" || !e.tableCellSel.ok {
		t.Fatalf("cell fill failed or dropped selection: bg=%q sel=%+v", c10.Background, e.tableCellSel)
	}

	// Arrow Right moves single-cell selection to empty cell (1,1) and formats it.
	c11 := tbl.Children[1].Children[1]
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !e.tableCellSel.ok || e.tableCellSel.cellID != c11.ID {
		t.Fatalf("Right arrow did not move single-cell selection to (1,1): %+v", e.tableCellSel)
	}
	if err := tt.Click("单元格背景颜色"); err != nil {
		t.Fatalf("open cell fill panel on empty cell: %v", err)
	}
	tt.Frame()
	if err := tt.Click("单元格背景：浅绿"); err != nil {
		t.Fatalf("pick cell fill color on empty cell: %v", err)
	}
	tt.Frame()
	if c11.Background != "light-green" {
		t.Fatalf("empty cell fill = %q, want light-green", c11.Background)
	}

	// Second Escape steps out to select the whole table block.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if e.tableCellSel.ok || !e.blockSelected(tbl.ID) {
		t.Fatalf("second Escape should select whole table block: cellSel=%+v blocks=%v", e.tableCellSel, e.blocks.ids)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 2. Left inner-edge click on cell (0,1) shows pointer cursor and selects it.
	bounds, _ := tt.Find("文档")
	d, ok := e.tableDecoration(tbl.ID)
	if !ok {
		t.Fatal("missing table decoration")
	}
	edgePt := ui.Point{X: bounds.X + d.cols[1] + 8, Y: bounds.Y + d.rows[0] + (d.rows[1]-d.rows[0])/2}
	tt.MoveTo(edgePt)
	tt.Frame()
	if tt.Cursor() != s.CursorPointer {
		t.Fatalf("expected CursorPointer on cell left selection edge, got %v", tt.Cursor())
	}
	tt.ClickAt(edgePt)
	tt.Frame()
	c01 := tbl.Children[0].Children[1]
	if !e.tableCellSel.ok || e.tableCellSel.cellID != c01.ID {
		t.Fatalf("left-edge click did not select cell (0,1): %+v", e.tableCellSel)
	}

	// Backspace clears only cell text and keeps cell selected; Enter edits text.
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if c01.Text() != "" || !e.tableCellSel.ok || e.tableCellSel.cellID != c01.ID {
		t.Fatalf("Backspace should clear text and keep cell selected: text=%q sel=%+v", c01.Text(), e.tableCellSel)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if e.tableCellSel.ok {
		t.Fatal("Enter should exit single-cell selection into text editing")
	}

	// 3. Dragging out of cell (1,0) into (1,1) and back into (1,0) selects (1,0).
	p10 := ui.Point{X: bounds.X + d.cols[0] + 24, Y: bounds.Y + d.rows[1] + (d.rows[2]-d.rows[1])/2}
	p11 := ui.Point{X: bounds.X + d.cols[1] + 24, Y: bounds.Y + d.rows[1] + (d.rows[2]-d.rows[1])/2}
	tt.Press(p10, 0)
	tt.MoveTo(p11)
	tt.Frame()
	tt.MoveTo(p10)
	tt.Release(p10)
	tt.Frame()
	if !e.tableCellSel.ok || e.tableCellSel.cellID != c10.ID {
		t.Fatalf("drag out-and-back did not select cell (1,0): %+v", e.tableCellSel)
	}
}

// TestTablePixelColumnLastColumnAndRowHeightResize verifies issue #415 item 3:
// pixel resizing of interior columns (Excel/Feishu mode), the last column's
// right outer border (changing total table width), per-row pixel height
// (including the last row), double-click row reset, Markdown round-trip, and
// full size reset.
func TestTablePixelColumnLastColumnAndRowHeightResize(t *testing.T) {
	md := "| Col A | Col B | Col C |\n| --- | --- | --- |\n| one | two | three |\n| four | five | six |"
	e := New(md)
	tt := ui.NewTester(func() {
		c := ui.Current()
		w := c.Size().Get().Width
		View(e, Options{Width: w, Theme: c.Theme()})
	}, 1400, 760)
	tt.Frame()
	focus(e, tt)

	tbl := e.Doc.Blocks[0]
	bounds, _ := tt.Find("文档")

	findColResizer := func(col int) columnHandle {
		t.Helper()
		for i := range e.resizers {
			r := *e.indexedResizer(i)
			if r.id == tbl.ID && r.isTable && !r.isRowHeight && r.col == col {
				return r
			}
		}
		t.Fatalf("missing column resizer for col %d", col)
		return columnHandle{}
	}
	findRowResizer := func(row int) columnHandle {
		t.Helper()
		for i := range e.resizers {
			r := *e.indexedResizer(i)
			if r.id == tbl.ID && r.isTable && r.isRowHeight && r.row == row {
				return r
			}
		}
		t.Fatalf("missing row height resizer for row %d", row)
		return columnHandle{}
	}

	// 1. Drag interior border col 0 by +40px: col 0 grows +40px, cols 1&2 stay
	// unchanged, total table width becomes 820 + 40 = 860px.
	r0 := findColResizer(0)
	origW0, origW1, origW2 := r0.widths[0], r0.widths[1], r0.widths[2]
	tt.Press(ui.Point{X: bounds.X + r0.x, Y: bounds.Y + r0.y + 12}, 0)
	tt.MoveTo(ui.Point{X: bounds.X + r0.x + 40, Y: bounds.Y + r0.y + 12})
	tt.Frame()
	tt.Release(ui.Point{X: bounds.X + r0.x + 40, Y: bounds.Y + r0.y + 12})
	tt.Frame()

	if len(tbl.Widths) != 3 || abs32(tbl.Widths[0]-(origW0+40)) > 2 || abs32(tbl.Widths[1]-origW1) > 2 || abs32(tbl.Widths[2]-origW2) > 2 {
		t.Fatalf("interior pixel drag mismatch: got=%v orig=[%v %v %v]", tbl.Widths, origW0, origW1, origW2)
	}
	if abs32(tbl.TableWidth-860) > 2 {
		t.Fatalf("expected TableWidth ~860 after +40px drag, got %v", tbl.TableWidth)
	}

	// 2. Drag last column's outer right border (col 2) left by -120px: total width
	// shrinks below body width (740px) and table left-aligns to body margin.
	rLast := findColResizer(2)
	prevLastW := rLast.widths[2]
	prevTotal := rLast.width
	tt.Press(ui.Point{X: bounds.X + rLast.x, Y: bounds.Y + rLast.y + 12}, 0)
	tt.MoveTo(ui.Point{X: bounds.X + rLast.x - 120, Y: bounds.Y + rLast.y + 12})
	tt.Frame()
	tt.Release(ui.Point{X: bounds.X + rLast.x - 120, Y: bounds.Y + rLast.y + 12})
	tt.Frame()

	if abs32(tbl.Widths[2]-(prevLastW-120)) > 2 || abs32(tbl.TableWidth-(prevTotal-120)) > 2 {
		t.Fatalf("last-column shrink failed: widths=%v tableWidth=%v (prev last=%v total=%v)", tbl.Widths, tbl.TableWidth, prevLastW, prevTotal)
	}
	dNarrow, ok := e.tableDecoration(tbl.ID)
	if !ok {
		t.Fatal("missing table decoration")
	}
	if abs32(dNarrow.rect.X-e.padding) > 0.5 || abs32(dNarrow.rect.W-tbl.TableWidth) > 1 {
		t.Fatalf("narrow pixel table should left-align to body margin: rect=%+v padding=%v tableWidth=%v", dNarrow.rect, e.padding, tbl.TableWidth)
	}

	// 3. Hover bottom border of last row (row 2) -> CursorResizeNS, drag down +48px.
	rh2 := findRowResizer(2)
	origRowH := rh2.h
	hoverRowPt := ui.Point{X: bounds.X + rh2.x + 40, Y: bounds.Y + rh2.y}
	tt.MoveTo(hoverRowPt)
	tt.Frame()
	if tt.Cursor() != s.CursorResizeNS {
		t.Fatalf("expected CursorResizeNS on row bottom border, got %v", tt.Cursor())
	}
	tt.Press(hoverRowPt, 0)
	tt.MoveTo(ui.Point{X: hoverRowPt.X, Y: hoverRowPt.Y + 48})
	tt.Frame()
	tt.Release(ui.Point{X: hoverRowPt.X, Y: hoverRowPt.Y + 48})
	tt.Frame()

	wantRowH := origRowH + 48
	if abs32(tbl.Children[2].RowHeight-wantRowH) > 2 {
		t.Fatalf("row 2 RowHeight = %v, want ~%v", tbl.Children[2].RowHeight, wantRowH)
	}
	dTall, _ := e.tableDecoration(tbl.ID)
	if gotH := dTall.rows[3] - dTall.rows[2]; abs32(gotH-wantRowH) > 2 {
		t.Fatalf("rendered row 2 height = %v, want ~%v", gotH, wantRowH)
	}

	// 4. Markdown HTML round-trip preserves TableWidth, Widths, and RowHeight.
	exported := ExportMarkdown(e.Doc)
	if !strings.Contains(exported, `style="width:`) || !strings.Contains(exported, `style="height:`) {
		t.Fatalf("expected pixel width and row height in Markdown export:\n%s", exported)
	}
	reimported := ImportMarkdown(exported)
	rtbl := reimported.Blocks[0]
	if abs32(rtbl.TableWidth-tbl.TableWidth) > 1 || len(rtbl.Widths) != 3 || abs32(rtbl.Children[2].RowHeight-tbl.Children[2].RowHeight) > 1 {
		t.Fatalf("round-trip size mismatch: tableWidth=%v widths=%v row2H=%v", rtbl.TableWidth, rtbl.Widths, rtbl.Children[2].RowHeight)
	}

	// 4b. Double-clicking row 2 bottom border resets that row's custom height.
	rh2After := findRowResizer(2)
	if !e.structuralPointer(canvasinput.Event{Kind: canvasinput.PointerDown, X: rh2After.x + 40, Y: rh2After.y, Button: 0, Clicks: 2}) {
		t.Fatal("double-clicking row border was not handled")
	}
	e.sync()
	tt.Frame()
	if tbl.Children[2].RowHeight != 0 {
		t.Fatalf("double-clicking row border did not reset row height: got %v", tbl.Children[2].RowHeight)
	}

	// Re-apply row height so we also test reset button with row height present.
	e.Engine.SetTableRowHeight(tbl.ID, 2, 92)
	e.sync()
	tt.Frame()

	// 5. Reset button label reflects row height and resets widths + heights to pipe table.
	e.SelectTableLine(tbl.ID, false, 0)
	e.invalidate()
	tt.Frame()
	if err := tt.Click("恢复自动宽高"); err != nil {
		t.Fatalf("click reset auto size button: %v", err)
	}
	tt.Frame()
	if document.TableHasCustomSize(tbl) {
		t.Fatalf("expected all custom sizes cleared, got widths=%v tableWidth=%v row2H=%v", tbl.Widths, tbl.TableWidth, tbl.Children[2].RowHeight)
	}
	if clean := ExportMarkdown(e.Doc); strings.Contains(clean, "<table") {
		t.Fatalf("expected clean pipe table after reset, got:\n%s", clean)
	}
}

// TestTableHeaderRowToggleRenderSortAndRoundTrip verifies issue #415 item 4:
// toggling the header row removes row-0 header styling, includes row 0 in
// column sorting, exports HTML without <thead>/<th>, round-trips cleanly, and
// restores a clean pipe table when re-enabled.
func TestTableHeaderRowToggleRenderSortAndRoundTrip(t *testing.T) {
	e, tt := newTester("| Beta | 2 |\n| --- | --- |\n| Alpha | 1 |")
	focus(e, tt)
	tbl := e.Doc.Blocks[0]

	row0HeaderDec := func() bool {
		for _, d := range e.decorations {
			if d.kind == "cell" && d.ownerID == tbl.ID && d.rowIdx == 0 {
				return d.header
			}
		}
		t.Fatal("missing row 0 cell decoration")
		return false
	}

	if !row0HeaderDec() {
		t.Fatal("row 0 should initially render as header")
	}
	if e.Doc.CanSortTable(tbl.ID) {
		t.Fatal("2-row table with header has only 1 body row and should not be sortable")
	}

	// Select row 0 and toggle off header row via toolbar button.
	e.SelectTableLine(tbl.ID, true, 0)
	e.invalidate()
	tt.Frame()
	if err := tt.Click("取消标题行"); err != nil {
		t.Fatalf("click remove header row button: %v", err)
	}
	tt.Frame()

	if !tbl.NoHeader || row0HeaderDec() {
		t.Fatalf("expected NoHeader=true and row 0 header decoration false (NoHeader=%v)", tbl.NoHeader)
	}

	// Without header row, 2-row table is sortable and includes row 0.
	if !e.Doc.CanSortTable(tbl.ID) {
		t.Fatal("2-row headerless table should be sortable")
	}
	e.Engine.SortTable(tbl.ID, 0, false)
	e.sync()
	tt.Frame()
	if tbl.Children[0].Children[0].Text() != "Alpha" || tbl.Children[1].Children[0].Text() != "Beta" {
		t.Fatalf("headerless sort order mismatch: r0=%q r1=%q", tbl.Children[0].Children[0].Text(), tbl.Children[1].Children[0].Text())
	}

	// Markdown export omits <thead> and <th>, includes data-header="false", and round-trips.
	md := ExportMarkdown(e.Doc)
	if strings.Contains(md, "<thead>") || strings.Contains(md, "<th") || !strings.Contains(md, `data-header="false"`) {
		t.Fatalf("unexpected headerless Markdown export:\n%s", md)
	}
	reimported := ImportMarkdown(md)
	if !reimported.Blocks[0].NoHeader {
		t.Fatalf("reimported table lost NoHeader flag")
	}

	// HTML export also uses <td> for row 0 when NoHeader is set.
	htmlOut := ExportHTML(e.Doc)
	if strings.Contains(htmlOut, "<th") {
		t.Fatalf("HTML export of headerless table should not emit <th>:\n%s", htmlOut)
	}

	// Re-enable header row -> back to clean Markdown pipe table.
	e.SelectTableLine(tbl.ID, true, 0)
	e.invalidate()
	tt.Frame()
	if err := tt.Click("设为标题行"); err != nil {
		t.Fatalf("click set header row button: %v", err)
	}
	tt.Frame()
	if tbl.NoHeader || !row0HeaderDec() {
		t.Fatalf("re-enabling header row failed: NoHeader=%v", tbl.NoHeader)
	}
	if clean := ExportMarkdown(e.Doc); strings.Contains(clean, "<table") {
		t.Fatalf("re-enabled plain table should export as pipe table:\n%s", clean)
	}
}

// TestTableSqueezeAtMaxWidthAndContextMenuActions verifies that interior column
// resizing squeezes the right neighbor once the table reaches maxTableW, and
// that cell context menu exposes single-cell selection and header-row toggle.
func TestTableSqueezeAtMaxWidthAndContextMenuActions(t *testing.T) {
	// Narrow window (860px) so bodyW == maxTableW: interior resize squeezes neighbor.
	e := New("| A | B | C |\n| --- | --- | --- |\n| 1 | 2 | 3 |")
	tt := ui.NewTester(func() {
		c := ui.Current()
		w := c.Size().Get().Width
		View(e, Options{Width: w, Theme: c.Theme()})
	}, 860, 600)
	tt.Frame()
	focus(e, tt)

	tbl := e.Doc.Blocks[0]
	bounds, _ := tt.Find("文档")
	var r0 columnHandle
	for i := range e.resizers {
		r := *e.indexedResizer(i)
		if r.id == tbl.ID && r.isTable && !r.isRowHeight && r.col == 0 {
			r0 = r
			break
		}
	}
	origTotal := r0.width
	origW0, origW1 := r0.widths[0], r0.widths[1]
	tt.Press(ui.Point{X: bounds.X + r0.x, Y: bounds.Y + r0.y + 12}, 0)
	tt.MoveTo(ui.Point{X: bounds.X + r0.x + 40, Y: bounds.Y + r0.y + 12})
	tt.Frame()
	tt.Release(ui.Point{X: bounds.X + r0.x + 40, Y: bounds.Y + r0.y + 12})
	tt.Frame()

	if abs32(tbl.Widths[0]-(origW0+40)) > 2 || abs32(tbl.Widths[1]-(origW1-40)) > 2 || abs32(tbl.TableWidth-origTotal) > 2 {
		t.Fatalf("at max width interior drag should squeeze neighbor: widths=%v tw=%v orig=[%v %v] total=%v",
			tbl.Widths, tbl.TableWidth, origW0, origW1, origTotal)
	}

	// A body cell can be selected but cannot toggle either table header.
	d, _ := e.tableDecoration(tbl.ID)
	cellPt := ui.Point{X: bounds.X + d.cols[1] + 24, Y: bounds.Y + d.rows[1] + (d.rows[2]-d.rows[1])/2}
	tt.RightClickAt(cellPt)
	tt.Frame()
	if tt.HasText("标题行") || tt.HasText("标题列") {
		t.Fatal("body cell offered table header toggles")
	}
	if err := tt.Click("选中单元格"); err != nil {
		t.Fatalf("context menu missing Select Cell: %v", err)
	}
	tt.Frame()
	c11 := tbl.Children[1].Children[1]
	if !e.tableCellSel.ok || e.tableCellSel.cellID != c11.ID {
		t.Fatalf("context menu Select Cell did not select (1,1): %+v", e.tableCellSel)
	}
	// Dismiss the floating cell toolbar covering the first row.
	tt.ClickAt(cellPt)
	tt.Frame()
	cellPt.Y = bounds.Y + (d.rows[0]+d.rows[1])/2
	tt.RightClickAt(cellPt)
	tt.Frame()
	if err := tt.Click("标题行"); err != nil {
		t.Fatalf("context menu missing Header Row toggle: %v", err)
	}
	tt.Frame()
	if !tbl.NoHeader {
		t.Fatal("context menu Header Row toggle did not disable header row")
	}
}

// TestIssue415E2ERegressions covers the three real-machine defects caught in
// Round 1 macOS E2E:
//  1. Changing only RowHeight, NoHeader, or TableWidth with ImportSource intact
//     must invalidate sameBlockSemantics/blockSemanticHash so ExportMarkdown
//     persists the change instead of reusing stale source.
//  2. Standalone modifier key presses (KeyUnknown) must not clear row/column
//     selections before Cmd+B arrives.
//  3. Clicking/dragging the lower half (y = bottom + 1.5 DIP) of a trailing
//     table's bottom border must start row-height resizing rather than
//     inserting a trailing paragraph.
func TestIssue415E2ERegressions(t *testing.T) {
	// 1a. ImportSource present + RowHeight-only edit must export <tr style="height:...">.
	srcPipe := "| Beta | 2 |\n| --- | --- |\n| Alpha | 1 |\n"
	docRowH := ImportMarkdown(srcPipe)
	if docRowH.ImportSource == "" {
		t.Fatal("expected ImportSource retained on ImportMarkdown")
	}
	engRowH := document.NewEngine(docRowH)
	origSnap := engRowH.Doc.Blocks[0].Clone()
	engRowH.SetTableRowHeight(engRowH.Doc.Blocks[0].ID, 1, 96)
	if sameBlockSemantics(origSnap, engRowH.Doc.Blocks[0]) {
		t.Fatal("sameBlockSemantics ignored RowHeight change")
	}
	if blockSemanticHash(origSnap) == blockSemanticHash(engRowH.Doc.Blocks[0]) {
		t.Fatal("blockSemanticHash collided after RowHeight change")
	}
	if md := ExportMarkdown(engRowH.Doc); !strings.Contains(md, `style="height:96px"`) {
		t.Fatalf("RowHeight-only edit with ImportSource was silently dropped:\n%s", md)
	}

	// 1b. ImportSource present + NoHeader-only toggle off and reload + toggle back on.
	docHdr := ImportMarkdown(srcPipe)
	engHdr := document.NewEngine(docHdr)
	engHdr.SetTableHeader(engHdr.Doc.Blocks[0].ID, false)
	mdOff := ExportMarkdown(engHdr.Doc)
	if !strings.Contains(mdOff, `data-header="false"`) || strings.Contains(mdOff, "<th") {
		t.Fatalf("NoHeader-only disable with ImportSource was silently dropped:\n%s", mdOff)
	}
	reloadedOff := ImportMarkdown(mdOff)
	if !reloadedOff.Blocks[0].NoHeader || reloadedOff.ImportSource == "" {
		t.Fatalf("reloaded headerless doc invalid: NoHeader=%v hasImportSource=%v", reloadedOff.Blocks[0].NoHeader, reloadedOff.ImportSource != "")
	}
	engReOn := document.NewEngine(reloadedOff)
	engReOn.SetTableHeader(engReOn.Doc.Blocks[0].ID, true)
	mdOn := ExportMarkdown(engReOn.Doc)
	if strings.Contains(mdOn, `data-header="false"`) || strings.Contains(mdOn, "<table") {
		t.Fatalf("re-enabling header row after reload with ImportSource was silently dropped:\n%s", mdOn)
	}

	// 1c. ImportSource present + TableWidth-only edit (same col widths, new explicit TableWidth).
	srcCols := "<table>\n<colgroup><col width=\"300\"><col width=\"300\"></colgroup>\n<thead>\n<tr><th>A</th><th>B</th></tr>\n</thead>\n<tbody>\n<tr><td>1</td><td>2</td></tr>\n</tbody>\n</table>\n"
	docTW := ImportMarkdown(srcCols)
	engTW := document.NewEngine(docTW)
	engTW.SetTableWidths(engTW.Doc.Blocks[0].ID, []float32{300, 300}, 600)
	if md := ExportMarkdown(engTW.Doc); !strings.Contains(md, `style="width:600px"`) {
		t.Fatalf("TableWidth-only edit with ImportSource was silently dropped:\n%s", md)
	}

	// 2. Column line selection survives standalone Cmd press before Cmd+B.
	e, tt := newTester("| Beta | 2 |\n| --- | --- |\n| Alpha | 1 |")
	focus(e, tt)
	tbl := e.Doc.Blocks[0]
	e.SelectTableLine(tbl.ID, false, 0)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyUnknown)
	tt.Frame()
	if !e.tableSel.ok {
		t.Fatal("standalone Cmd press dropped table column selection")
	}
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	if !tbl.Children[0].Children[0].Runs[0].Style.Bold || !tbl.Children[1].Children[0].Runs[0].Style.Bold {
		t.Fatal("Cmd+B after standalone Cmd press did not bold selected column")
	}

	// 3. Trailing table bottom border lower half (+1.5 DIP below bottom line)
	// starts row-height resize instead of inserting a trailing paragraph.
	e.tableSel = tableSelection{}
	tt.Frame()
	bounds, _ := tt.Find("文档")
	var lastRowHandle columnHandle
	found := false
	for i := range e.resizers {
		r := *e.indexedResizer(i)
		if r.id == tbl.ID && r.isTable && r.isRowHeight && r.row == len(tbl.Children)-1 {
			lastRowHandle = r
			found = true
			break
		}
	}
	if !found {
		t.Fatal("missing trailing table last-row height resizer")
	}
	origH := lastRowHandle.h
	belowBorder := ui.Point{X: bounds.X + lastRowHandle.x + 60, Y: bounds.Y + lastRowHandle.y + 1.5}
	tt.MoveTo(belowBorder)
	tt.Frame()
	if tt.Cursor() != s.CursorResizeNS {
		t.Fatalf("expected CursorResizeNS at bottom+1.5, got %v", tt.Cursor())
	}
	if _, showEnd := e.hoveredEndParagraph(); showEnd {
		t.Fatal("hoveredEndParagraph must stay false while pointer is on trailing table row-height border")
	}
	tt.Press(belowBorder, 0)
	tt.MoveTo(ui.Point{X: belowBorder.X, Y: belowBorder.Y + 44})
	tt.Frame()
	tt.Release(ui.Point{X: belowBorder.X, Y: belowBorder.Y + 44})
	tt.Frame()

	if len(e.Doc.Blocks) != 1 {
		t.Fatalf("dragging bottom+1.5 of trailing table inserted a paragraph: blocks=%d", len(e.Doc.Blocks))
	}
	if abs32(tbl.Children[1].RowHeight-(origH+44)) > 3 {
		t.Fatalf("dragging bottom+1.5 did not resize row height: got=%v want~%v", tbl.Children[1].RowHeight, origH+44)
	}

	// Clicking well below the border still inserts a trailing paragraph as before.
	farBelow := ui.Point{X: belowBorder.X, Y: belowBorder.Y + 44 + 18}
	tt.ClickAt(farBelow)
	tt.Frame()
	if len(e.Doc.Blocks) != 2 || e.Doc.Blocks[1].Kind != "paragraph" {
		t.Fatalf("clicking well below trailing table should still append paragraph: blocks=%d", len(e.Doc.Blocks))
	}
}
