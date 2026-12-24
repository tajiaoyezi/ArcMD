package document

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestEncodeFileVersionTracksNestedTextBackgrounds(t *testing.T) {
	table := Table(2, 2)
	cell := table.Children[1].Children[1]
	cell.Runs = []Run{{Text: "test", Style: Style{Highlight: "light-blue"}}}
	cell.Background = "light-yellow"
	doc := &Document{Format: "arcmd", Version: CurrentVersion, Blocks: []*Block{table}}
	for _, tc := range []struct {
		bg      string
		version int
	}{{"", 15}, {"light-red", 16}, {"", 15}} {
		cell.Runs[0].Style.Background = tc.bg
		data, err := doc.EncodeFile()
		if err != nil || !strings.Contains(data, fmt.Sprintf(`"version": %d`, tc.version)) {
			t.Fatalf("background %q encoded as %s, %v", tc.bg, data, err)
		}
		again, err := Decode(data)
		if err != nil || doc.Version != CurrentVersion || !SameDocument(doc, again) {
			t.Fatalf("text background %q failed to round-trip: %v", tc.bg, err)
		}
	}
}

func TestCellVAlignAndVersionValidation(t *testing.T) {
	tbl := Table(2, 2)
	tbl.Children[0].Children[0].Runs = []Run{{Text: "A"}}
	doc := &Document{Format: "arcmd", Version: CurrentVersion, Blocks: []*Block{tbl}}
	e := NewEngine(doc)
	tbl = e.Doc.Blocks[0]

	e.SetCellVAlign(tbl.ID, CellRange{Row0: 0, Col0: 0, Row1: 0, Col1: 1}, "middle")
	if got := tbl.Children[0].Children[0].VAlign; got != "middle" {
		t.Fatalf("cell(0,0) VAlign = %q, want middle", got)
	}
	if got := tbl.Children[0].Children[1].VAlign; got != "middle" {
		t.Fatalf("cell(0,1) VAlign = %q, want middle", got)
	}

	e.SetCellVAlign(tbl.ID, CellRange{Row0: 0, Col0: 0, Row1: 0, Col1: 0}, "top")
	if got := tbl.Children[0].Children[0].VAlign; got != "" {
		t.Fatalf("cell(0,0) VAlign after top = %q, want empty", got)
	}

	encoded, err := e.Doc.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	decoded, err := Decode(encoded)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got := decoded.Blocks[0].Children[0].Children[1].VAlign; got != "middle" {
		t.Fatalf("round-trip VAlign = %q, want middle", got)
	}

	v14 := strings.Replace(encoded, fmt.Sprintf(`"version": %d`, CurrentVersion), `"version": 14`, 1)
	if _, err := Decode(v14); err == nil {
		t.Fatalf("v14 document with cell valign should fail to decode")
	}
}

func TestToggleCellsRectangularRangeDoesNotAffectMiddleColumn(t *testing.T) {
	tbl := Table(3, 3)
	for r := 0; r < 3; r++ {
		for c := 0; c < 3; c++ {
			tbl.Children[r].Children[c].Runs = []Run{{Text: fmt.Sprintf("R%dC%d", r, c)}}
		}
	}
	e := NewEngine(&Document{Format: "arcmd", Version: CurrentVersion, Blocks: []*Block{tbl}})
	tbl = e.Doc.Blocks[0]

	// Only select column 2, rows 0..2.
	col2 := CellRange{Row0: 0, Col0: 2, Row1: 2, Col1: 2}
	e.ToggleCells(tbl.ID, col2, "bold")
	for r := 0; r < 3; r++ {
		if !tbl.Children[r].Children[2].Runs[0].Style.Bold {
			t.Fatalf("row %d col 2 should be bold", r)
		}
		if tbl.Children[r].Children[0].Runs[0].Style.Bold || tbl.Children[r].Children[1].Runs[0].Style.Bold {
			t.Fatalf("row %d cols 0..1 should remain unbolded", r)
		}
	}

	// Toggling again turns bold off across the range.
	e.ToggleCells(tbl.ID, col2, "bold")
	for r := 0; r < 3; r++ {
		if tbl.Children[r].Children[2].Runs[0].Style.Bold {
			t.Fatalf("row %d col 2 should be unbolded after second toggle", r)
		}
	}

	// ClearCellsFormatting strips formatting only inside the range.
	e.ToggleCells(tbl.ID, CellRange{Row0: 0, Col0: 0, Row1: 0, Col1: 2}, "italic")
	e.ClearCellsFormatting(tbl.ID, CellRange{Row0: 0, Col0: 1, Row1: 0, Col1: 2})
	if !tbl.Children[0].Children[0].Runs[0].Style.Italic {
		t.Fatalf("cell(0,0) outside cleared range should stay italic")
	}
	if tbl.Children[0].Children[1].Runs[0].Style.Italic || tbl.Children[0].Children[2].Runs[0].Style.Italic {
		t.Fatalf("cells(0,1..2) should have formatting cleared")
	}
}

func TestCopyAndPasteMultipleTableCellsPreservesStructureAndFormatting(t *testing.T) {
	src := Table(3, 3)
	src.Children[0].Children[0].Runs = []Run{{Text: "H1", Style: Style{Bold: true}}}
	src.Children[0].Children[1].Runs = []Run{{Text: "H2"}}
	src.Children[0].Children[2].Runs = []Run{{Text: "H3"}}
	src.Children[1].Children[0].Runs = []Run{{Text: "A1", Style: Style{Italic: true}}}
	src.Children[1].Children[0].Align = "center"
	src.Children[1].Children[0].VAlign = "middle"
	src.Children[1].Children[0].Background = "light-blue"
	src.Children[1].Children[1].Runs = []Run{{Text: "B1"}}
	src.Children[1].Children[2].Runs = []Run{{Text: "C1"}}
	src.Children[2].Children[0].Runs = []Run{{Text: "A2"}}
	src.Children[2].Children[1].Runs = []Run{{Text: "B2", Style: Style{Bold: true}}}
	src.Children[2].Children[2].Runs = []Run{{Text: "C2"}}

	dst := Table(2, 2)
	dst.Children[0].Children[0].Runs = []Run{{Text: "D00"}}
	dst.Children[0].Children[1].Runs = []Run{{Text: "D01"}}
	dst.Children[1].Children[0].Runs = []Run{{Text: "D10"}}
	dst.Children[1].Children[1].Runs = []Run{{Text: "D11"}}

	e := NewEngine(&Document{Format: "arcmd", Version: CurrentVersion, Blocks: []*Block{src, dst}})
	src, dst = e.Doc.Blocks[0], e.Doc.Blocks[1]

	// Select a 2x2 sub-rectangle in src: rows 1..2, cols 0..1.
	lStart, ok := e.LeafByID(src.Children[1].Children[0].ID)
	if !ok {
		t.Fatalf("missing start leaf")
	}
	lEnd, ok := e.LeafByID(src.Children[2].Children[1].ID)
	if !ok {
		t.Fatalf("missing end leaf")
	}
	e.Anchor, e.Caret = lStart.Start, lEnd.End

	frag := e.Fragment()
	if len(frag.Blocks) != 1 || frag.Blocks[0].Kind != "table" {
		t.Fatalf("Fragment blocks = %d (%v), want 1 table", len(frag.Blocks), frag.Blocks)
	}
	if len(frag.Blocks[0].Children) != 2 || len(frag.Blocks[0].Children[0].Children) != 2 {
		t.Fatalf("Fragment table shape = %dx%d, want 2x2", len(frag.Blocks[0].Children), len(frag.Blocks[0].Children[0].Children))
	}

	// Paste into dst cell(1,1) — should auto-expand dst to 3x3 and preserve formatting.
	dstLeaf, ok := e.LeafByID(dst.Children[1].Children[1].ID)
	if !ok {
		t.Fatalf("missing dst leaf")
	}
	e.Anchor, e.Caret = dstLeaf.Start, dstLeaf.Start
	e.Paste(frag)

	if len(dst.Children) != 3 || len(dst.Children[0].Children) != 3 {
		t.Fatalf("dst table shape after paste = %dx%d, want 3x3", len(dst.Children), len(dst.Children[0].Children))
	}
	c11 := dst.Children[1].Children[1]
	if c11.Text() != "A1" || !c11.Runs[0].Style.Italic || c11.Align != "center" || c11.VAlign != "middle" || c11.Background != "light-blue" {
		t.Fatalf("dst(1,1) = %+v, want A1 italic center middle light-blue", c11)
	}
	if dst.Children[1].Children[2].Text() != "B1" {
		t.Fatalf("dst(1,2) = %q, want B1", dst.Children[1].Children[2].Text())
	}
	if dst.Children[2].Children[1].Text() != "A2" {
		t.Fatalf("dst(2,1) = %q, want A2", dst.Children[2].Children[1].Text())
	}
	c22 := dst.Children[2].Children[2]
	if c22.Text() != "B2" || !c22.Runs[0].Style.Bold {
		t.Fatalf("dst(2,2) = %+v, want bold B2", c22)
	}
}

func TestPasteOverCellRectangleAnchorsAtItsTopLeft(t *testing.T) {
	// Both diagonals of the B:C rectangle, each dragged in both directions.
	for _, drag := range [][4]int{{0, 1, 1, 2}, {1, 2, 0, 1}, {0, 2, 1, 1}, {1, 1, 0, 2}} {
		tbl := Table(2, 4)
		for r, row := range tbl.Children {
			for c, cell := range row.Children {
				cell.Runs = []Run{{Text: fmt.Sprintf("%c%d", 'A'+c, r+1)}}
			}
		}
		e := NewEngine(&Document{Format: "arcmd", Version: CurrentVersion, Blocks: []*Block{tbl}})
		tbl = e.Doc.Blocks[0]
		before := e.Doc.PlainText()
		from, _ := e.LeafByID(tbl.Children[drag[0]].Children[drag[1]].ID)
		to, _ := e.LeafByID(tbl.Children[drag[2]].Children[drag[3]].ID)
		if from.Start < to.Start {
			e.Anchor, e.Caret = from.Start, to.End
		} else {
			e.Anchor, e.Caret = from.End, to.Start
		}

		e.Paste(e.Fragment())

		if got := e.Doc.PlainText(); got != before {
			t.Errorf("drag %v: pasting a selection over itself gave %q, want %q", drag, got, before)
		}
	}
}

func TestPasteOverCellRectangleExpandsAcrossMergedCells(t *testing.T) {
	// Dragging along the anti-diagonal between C1 (0,2) and B2 (1,1) touches the
	// merged A1:B1 span at (0,0), so Expand must shift the anchor left to (0,0).
	for _, drag := range [][4]int{{0, 2, 1, 1}, {1, 1, 0, 2}} {
		tbl := Table(2, 4)
		for r, row := range tbl.Children {
			for c, cell := range row.Children {
				cell.Runs = []Run{{Text: fmt.Sprintf("%c%d", 'A'+c, r+1)}}
			}
		}
		e := NewEngine(&Document{Format: "arcmd", Version: CurrentVersion, Blocks: []*Block{tbl}})
		e.MergeCells(tbl.ID, CellRange{Row0: 0, Col0: 0, Row1: 0, Col1: 1})
		tbl = e.Doc.Blocks[0]
		before := e.Doc.PlainText()
		from, _ := e.LeafByID(tbl.Children[drag[0]].Children[drag[1]].ID)
		to, _ := e.LeafByID(tbl.Children[drag[2]].Children[drag[3]].ID)
		if from.Start < to.Start {
			e.Anchor, e.Caret = from.Start, to.End
		} else {
			e.Anchor, e.Caret = from.End, to.Start
		}

		e.Paste(e.Fragment())

		if got := e.Doc.PlainText(); got != before {
			t.Errorf("drag %v: pasting over merged rectangle gave %q, want %q", drag, got, before)
		}
		if got := tbl.Children[0].Children[0].ColSpan; got != 2 {
			t.Errorf("drag %v: merged ColSpan = %d, want 2", drag, got)
		}
		if got := tbl.Children[0].Children[3].Text(); got != "D1" {
			t.Errorf("drag %v: untouched cell (0,3) = %q, want D1", drag, got)
		}
	}
}

func TestFragmentFromCellWithVAlignClearsVAlign(t *testing.T) {
	tbl := Table(2, 2)
	tbl.Children[0].Children[0].Runs = []Run{{Text: "MiddleCell"}}
	tbl.Children[0].Children[0].VAlign = "middle"
	tbl.Children[1].Children[1].Runs = []Run{{Text: "BottomCell"}}
	tbl.Children[1].Children[1].VAlign = "bottom"
	tail := NewBlock("paragraph", "Outside")

	e := NewEngine(&Document{Format: "arcmd", Version: CurrentVersion, Blocks: []*Block{tbl, tail}})
	tbl, tail = e.Doc.Blocks[0], e.Doc.Blocks[1]

	// Single cell selection -> converted to paragraph fragment, must validate & encode.
	c00, _ := e.LeafByID(tbl.Children[0].Children[0].ID)
	e.Anchor, e.Caret = c00.Start, c00.End
	fragSingle := e.Fragment()
	if _, err := fragSingle.Encode(); err != nil {
		t.Fatalf("single-cell Fragment().Encode() failed: %v", err)
	}

	// Selection spanning from VAlign cell into outside paragraph -> paste must keep Doc valid.
	c11, _ := e.LeafByID(tbl.Children[1].Children[1].ID)
	tailLeaf, _ := e.LeafByID(tail.ID)
	e.Anchor, e.Caret = c11.Start, tailLeaf.End
	fragCross := e.Fragment()
	if _, err := fragCross.Encode(); err != nil {
		t.Fatalf("cross-block Fragment().Encode() failed: %v", err)
	}
	e.Anchor, e.Caret = tailLeaf.End, tailLeaf.End
	e.Paste(fragCross)
	if _, err := e.Doc.Encode(); err != nil {
		t.Fatalf("Doc.Encode() after pasting cross-block fragment failed: %v", err)
	}
}

func TestResizeTableAndTableInsertInheritRowAlignment(t *testing.T) {
	tbl := Table(3, 3)
	// Row 0: default / center / right.
	tbl.Children[0].Children[1].Align = "center"
	tbl.Children[0].Children[2].Align = "right"
	// Row 1: left (""), center+middle+bg, right+bottom.
	tbl.Children[1].Children[1].Align = "center"
	tbl.Children[1].Children[1].VAlign = "middle"
	tbl.Children[1].Children[1].Background = "light-blue"
	tbl.Children[1].Children[2].Align = "right"
	tbl.Children[1].Children[2].VAlign = "bottom"
	// Row 2: merged horizontally across col 0..1 with center/middle/bg, and right/top in col 2.
	tbl.Children[2].Children[0].Runs = []Run{{Text: "Merged"}}
	tbl.Children[2].Children[0].Align = "center"
	tbl.Children[2].Children[0].VAlign = "middle"
	tbl.Children[2].Children[0].Background = "light-green"
	tbl.Children[2].Children[0].ColSpan = 2
	tbl.Children[2].Children[2].Runs = []Run{{Text: "End"}}
	tbl.Children[2].Children[2].Align = "right"

	e := NewEngine(&Document{Format: "arcmd", Version: CurrentVersion, Blocks: []*Block{tbl}})
	tbl = e.Doc.Blocks[0]

	// 1. ResizeTable appends a row inheriting from the last row (including merged anchor cell), without copying Background.
	leaf, _ := e.LeafByID(tbl.Children[2].Children[2].ID)
	e.Anchor, e.Caret = leaf.End, leaf.End
	e.ResizeTable(true, 1)
	if len(tbl.Children) != 4 {
		t.Fatalf("rows after ResizeTable = %d, want 4", len(tbl.Children))
	}
	added := tbl.Children[3]
	for ci, want := range []struct{ align, valign string }{
		{"center", "middle"},
		{"center", "middle"},
		{"right", ""},
	} {
		got := added.Children[ci]
		if got.Align != want.align || got.VAlign != want.valign || got.Background != "" {
			t.Fatalf("ResizeTable col %d = (align=%q valign=%q bg=%q), want (%q %q \"\")",
				ci, got.Align, got.VAlign, got.Background, want.align, want.valign)
		}
	}

	// 2. TableInsert in the middle (at=2) inherits from row 1, without copying Background.
	e.TableInsert(tbl.ID, true, 2)
	if len(tbl.Children) != 5 {
		t.Fatalf("rows after mid TableInsert = %d, want 5", len(tbl.Children))
	}
	mid := tbl.Children[2]
	for ci, want := range []struct{ align, valign string }{
		{"", ""},
		{"center", "middle"},
		{"right", "bottom"},
	} {
		got := mid.Children[ci]
		if got.Align != want.align || got.VAlign != want.valign || got.Background != "" {
			t.Fatalf("mid TableInsert col %d = (align=%q valign=%q bg=%q), want (%q %q \"\")",
				ci, got.Align, got.VAlign, got.Background, want.align, want.valign)
		}
	}

	// 3. TableInsert at top (at=0) inherits from row 0.
	e.TableInsert(tbl.ID, true, 0)
	if len(tbl.Children) != 6 {
		t.Fatalf("rows after top TableInsert = %d, want 6", len(tbl.Children))
	}
	top := tbl.Children[0]
	for ci, want := range []string{"", "center", "right"} {
		if top.Children[ci].Align != want {
			t.Fatalf("top TableInsert col %d align = %q, want %q", ci, top.Children[ci].Align, want)
		}
	}

	// 4. TableInsert at bottom (at=len) inherits from the last row.
	e.TableInsert(tbl.ID, true, len(tbl.Children))
	if len(tbl.Children) != 7 {
		t.Fatalf("rows after bottom TableInsert = %d, want 7", len(tbl.Children))
	}
	bot := tbl.Children[6]
	for ci, want := range []struct{ align, valign string }{
		{"center", "middle"},
		{"center", "middle"},
		{"right", ""},
	} {
		got := bot.Children[ci]
		if got.Align != want.align || got.VAlign != want.valign {
			t.Fatalf("bottom TableInsert col %d = (align=%q valign=%q), want (%q %q)",
				ci, got.Align, got.VAlign, want.align, want.valign)
		}
	}
}

func TestTableV17HeaderWidthAndRowHeight(t *testing.T) {
	tbl := Table(2, 2)
	tbl.Children[0].Children[0].Runs = []Run{{Text: "B"}}
	tbl.Children[0].Children[1].Runs = []Run{{Text: "2"}}
	tbl.Children[1].Children[0].Runs = []Run{{Text: "A"}}
	tbl.Children[1].Children[1].Runs = []Run{{Text: "1"}}
	e := NewEngine(&Document{Format: "arcmd", Version: CurrentVersion, Blocks: []*Block{tbl}})
	tbl = e.Doc.Blocks[0]

	// 1. Default table keeps v15 file compatibility.
	if encoded, err := e.Doc.EncodeFile(); err != nil || !strings.Contains(encoded, `"version": 15`) {
		t.Fatalf("plain table EncodeFile got err=%v data=%s", err, encoded)
	}

	// 2. Toggle header off -> v17, sortable with 2 rows, row 0 movable, undoable.
	e.SetTableHeader(tbl.ID, false)
	if !tbl.NoHeader || TableHasHeader(tbl) {
		t.Fatalf("SetTableHeader(false) failed: NoHeader=%v", tbl.NoHeader)
	}
	if !e.Doc.CanSortTable(tbl.ID) {
		t.Fatal("2-row headerless table should be sortable")
	}
	e.SortTable(tbl.ID, 0, false)
	if tbl.Children[0].Children[0].Text() != "A" || tbl.Children[1].Children[0].Text() != "B" {
		t.Fatalf("headerless sort failed: r0=%q r1=%q", tbl.Children[0].Children[0].Text(), tbl.Children[1].Children[0].Text())
	}
	if moved := e.ShiftTableRow(tbl.ID, 0, 1); moved != 1 || tbl.Children[0].Children[0].Text() != "B" {
		t.Fatalf("headerless ShiftTableRow(0,+1) got moved=%d r0=%q", moved, tbl.Children[0].Children[0].Text())
	}

	// 3. Explicit pixel widths, column insert/delete adjustments, row height, and reset.
	e.SetTableWidths(tbl.ID, []float32{200, 300}, 500)
	e.SetTableRowHeight(tbl.ID, 1, 84)
	if !TableHasCustomSize(tbl) || tbl.TableWidth != 500 || tbl.Children[1].RowHeight != 84 {
		t.Fatalf("SetTableWidths/SetTableRowHeight mismatch: widths=%v tw=%v rh=%v", tbl.Widths, tbl.TableWidth, tbl.Children[1].RowHeight)
	}
	e.TableInsert(tbl.ID, false, 1)
	if len(tbl.Widths) != 3 || tbl.TableWidth != 750 {
		t.Fatalf("TableInsert col should extend TableWidth by avg: widths=%v tw=%v", tbl.Widths, tbl.TableWidth)
	}
	e.TableDelete(tbl.ID, false, 1)
	if len(tbl.Widths) != 2 || tbl.TableWidth != 500 {
		t.Fatalf("TableDelete col should shrink TableWidth: widths=%v tw=%v", tbl.Widths, tbl.TableWidth)
	}

	// 4. EncodeFile uses v17 and round-trips identically; v16 JSON is rejected.
	fileData, err := e.Doc.EncodeFile()
	if err != nil || !strings.Contains(fileData, `"version": 17`) {
		t.Fatalf("v17 table EncodeFile got err=%v data=%s", err, fileData)
	}
	decoded, err := Decode(fileData)
	if err != nil || !SameDocument(e.Doc, decoded) {
		t.Fatalf("v17 Decode round-trip failed: err=%v", err)
	}
	v16 := strings.Replace(fileData, `"version": 17`, `"version": 16`, 1)
	if _, err := Decode(v16); err == nil {
		t.Fatal("v16 JSON with v17 table fields must fail to decode")
	}

	// 5. Validation rejects v17 table fields on wrong block kinds.
	bad := New()
	bad.Blocks[0].NoHeader = true
	if err := bad.Validate(); err == nil {
		t.Fatal("NoHeader on paragraph should fail Validate")
	}
	bad2 := New()
	bad2.Blocks[0].TableWidth = 400
	if err := bad2.Validate(); err == nil {
		t.Fatal("TableWidth on paragraph should fail Validate")
	}
	bad3 := New()
	bad3.Blocks[0].RowHeight = 60
	if err := bad3.Validate(); err == nil {
		t.Fatal("RowHeight on paragraph should fail Validate")
	}

	// 6. ResetTableSize clears widths, TableWidth, and RowHeight; SetTableHeader(true) returns to v15.
	e.ResetTableSize(tbl.ID)
	e.SetTableHeader(tbl.ID, true)
	if TableHasCustomSize(tbl) || tbl.NoHeader {
		t.Fatalf("reset failed: custom=%v noHeader=%v", TableHasCustomSize(tbl), tbl.NoHeader)
	}
	if backV15, err := e.Doc.EncodeFile(); err != nil || !strings.Contains(backV15, `"version": 15`) {
		t.Fatalf("reset table should encode back as v15: err=%v data=%s", err, backV15)
	}
}

func TestTableV18HeaderColAndStyle(t *testing.T) {
	tbl := Table(3, 3)
	for r := 0; r < 3; r++ {
		for c := 0; c < 3; c++ {
			tbl.Children[r].Children[c].Runs = []Run{{Text: fmt.Sprintf("R%dC%d", r, c)}}
		}
	}
	e := NewEngine(&Document{Format: "arcmd", Version: CurrentVersion, Blocks: []*Block{tbl}})
	tbl = e.Doc.Blocks[0]

	// 1. Plain table keeps v15 file compatibility.
	if encoded, err := e.Doc.EncodeFile(); err != nil || !strings.Contains(encoded, `"version": 15`) {
		t.Fatalf("plain table EncodeFile got err=%v data=%s", err, encoded)
	}

	// 2. Toggle HeaderCol on -> v18, TableIsHeaderCell marks row 0 and col 0, undoable.
	e.SetTableHeaderCol(tbl.ID, true)
	if !TableHasHeaderCol(tbl) || !TableIsHeaderCell(tbl, 0, 0) || !TableIsHeaderCell(tbl, 1, 0) || TableIsHeaderCell(tbl, 1, 1) {
		t.Fatalf("TableHasHeaderCol/TableIsHeaderCell mismatch: headerCol=%v", tbl.HeaderCol)
	}
	fileData, err := e.Doc.EncodeFile()
	if err != nil || !strings.Contains(fileData, `"version": 18`) {
		t.Fatalf("v18 HeaderCol EncodeFile got err=%v data=%s", err, fileData)
	}
	decoded, err := Decode(fileData)
	if err != nil || !SameDocument(e.Doc, decoded) {
		t.Fatalf("v18 Decode round-trip failed: err=%v", err)
	}
	v17 := strings.Replace(fileData, `"version": 18`, `"version": 17`, 1)
	if _, err := Decode(v17); err == nil {
		t.Fatal("v17 JSON with v18 table fields must fail to decode")
	}

	// 3. TableStyle transitions, aliases, invalid input ignored, and undo/redo.
	e.SetTableStyle(tbl.ID, "three-line")
	if tbl.TableStyle != TableStyleThreeLine {
		t.Fatalf("TableStyle = %q, want %q", tbl.TableStyle, TableStyleThreeLine)
	}
	e.SetTableStyle(tbl.ID, "unknown-style")
	if tbl.TableStyle != TableStyleThreeLine {
		t.Fatalf("invalid TableStyle should be ignored, got %q", tbl.TableStyle)
	}
	e.SetTableStyle(tbl.ID, "zebra")
	if tbl.TableStyle != TableStyleStriped {
		t.Fatalf("zebra alias should normalize to striped, got %q", tbl.TableStyle)
	}
	e.Undo()
	tbl = e.Doc.Blocks[0]
	if tbl.TableStyle != TableStyleThreeLine {
		t.Fatalf("Undo TableStyle got %q, want %q", tbl.TableStyle, TableStyleThreeLine)
	}
	e.Redo()
	tbl = e.Doc.Blocks[0]
	if tbl.TableStyle != TableStyleStriped {
		t.Fatalf("Redo TableStyle got %q, want %q", tbl.TableStyle, TableStyleStriped)
	}

	// 4. sliceTableRange preserves TableStyle always and HeaderCol only when col 0 is included.
	fullSlice := sliceTableRange(tbl, CellRange{Row0: 0, Col0: 0, Row1: 2, Col1: 2})
	if fullSlice == nil || !fullSlice.HeaderCol || fullSlice.TableStyle != TableStyleStriped {
		t.Fatalf("full range extract lost HeaderCol/TableStyle: %+v", fullSlice)
	}
	subSlice := sliceTableRange(tbl, CellRange{Row0: 0, Col0: 1, Row1: 2, Col1: 2})
	if subSlice == nil || subSlice.HeaderCol || subSlice.TableStyle != TableStyleStriped {
		t.Fatalf("col 1..2 extract should drop HeaderCol and keep TableStyle: %+v", subSlice)
	}

	// 5. Validation rejects v18 fields on wrong block kind or invalid style name.
	badCol := New()
	badCol.Blocks[0].HeaderCol = true
	if err := badCol.Validate(); err == nil {
		t.Fatal("HeaderCol on paragraph must fail Validate")
	}
	badStyleKind := New()
	badStyleKind.Blocks[0].TableStyle = TableStyleThreeLine
	if err := badStyleKind.Validate(); err == nil {
		t.Fatal("TableStyle on paragraph must fail Validate")
	}
	badStyleVal := &Document{Format: "arcmd", Version: CurrentVersion, Blocks: []*Block{Table(2, 2)}}
	badStyleVal.Blocks[0].TableStyle = "neon-rainbow"
	if err := badStyleVal.Validate(); err == nil {
		t.Fatal("unknown TableStyle must fail Validate")
	}

	// 6. Clearing HeaderCol and TableStyle drops EncodeFile back to v15.
	e.SetTableHeaderCol(tbl.ID, false)
	e.SetTableStyle(tbl.ID, "default")
	if tbl.HeaderCol || tbl.TableStyle != "" {
		t.Fatalf("clearing v18 fields failed: headerCol=%v style=%q", tbl.HeaderCol, tbl.TableStyle)
	}
	if backV15, err := e.Doc.EncodeFile(); err != nil || !strings.Contains(backV15, `"version": 15`) {
		t.Fatalf("cleared table should encode back as v15: err=%v data=%s", err, backV15)
	}
}

func TestReplaceCrossRowTableCellRangeKeepsUnselectedCells(t *testing.T) {
	newSample := func() (*Engine, *Block) {
		tbl := Table(3, 4)
		vals := [][]string{
			{"编号", "B 列", "C 列", "D 列"},
			{"061", "B061", "C061", "D061"},
			{"062", "B062", "C062", "D062"},
		}
		for r, row := range vals {
			for c, text := range row {
				tbl.Children[r].Children[c].Runs = []Run{{Text: text}}
			}
		}
		e := NewEngine(&Document{Format: "arcmd", Version: CurrentVersion, Blocks: []*Block{tbl}})
		return e, e.Doc.Blocks[0]
	}

	cellTexts := func(tbl *Block) [][]string {
		out := make([][]string, len(tbl.Children))
		for r, row := range tbl.Children {
			out[r] = make([]string, len(row.Children))
			for c, cell := range row.Children {
				out[r][c] = cell.Text()
			}
		}
		return out
	}

	// 1. Delete / Cut across first column (061 -> 062) leaves B/C/D untouched and undo restores.
	for _, tc := range []struct {
		name string
		r0   int
		c0   int
		r1   int
		c1   int
		text string
		want [][]string
	}{
		{
			name: "forward single column delete",
			r0:   1, c0: 0, r1: 2, c1: 0, text: "",
			want: [][]string{
				{"编号", "B 列", "C 列", "D 列"},
				{"", "B061", "C061", "D061"},
				{"", "B062", "C062", "D062"},
			},
		},
		{
			name: "reverse single column type",
			r0:   2, c0: 0, r1: 1, c1: 0, text: "X",
			want: [][]string{
				{"编号", "B 列", "C 列", "D 列"},
				{"X", "B061", "C061", "D061"},
				{"", "B062", "C062", "D062"},
			},
		},
		{
			name: "reverse diagonal 2x2 rect delete",
			r0:   1, c0: 2, r1: 2, c1: 1, text: "",
			want: [][]string{
				{"编号", "B 列", "C 列", "D 列"},
				{"061", "", "", "D061"},
				{"062", "", "", "D062"},
			},
		},
		{
			name: "reverse diagonal 2x2 rect type anchors top-left",
			r0:   2, c0: 1, r1: 1, c1: 2, text: "NEW",
			want: [][]string{
				{"编号", "B 列", "C 列", "D 列"},
				{"061", "NEW", "", "D061"},
				{"062", "", "", "D062"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, tbl := newSample()
			before := cellTexts(tbl)
			from, _ := e.LeafByID(tbl.Children[tc.r0].Children[tc.c0].ID)
			to, _ := e.LeafByID(tbl.Children[tc.r1].Children[tc.c1].ID)
			start, end := from.Start, to.End
			if from.Start > to.Start {
				start, end = from.End, to.Start
			}
			e.SetSelection(start, end)
			e.Replace(e.Anchor, e.Caret, tc.text)

			got := cellTexts(e.Doc.Blocks[0])
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if err := e.Doc.Validate(); err != nil {
				t.Fatal(err)
			}
			topLeftLeaf, _ := e.LeafByID(e.Doc.Blocks[0].Children[min(tc.r0, tc.r1)].Children[min(tc.c0, tc.c1)].ID)
			if e.Caret != topLeftLeaf.Start+Len(tc.text) {
				t.Fatalf("caret = %d, want %d", e.Caret, topLeftLeaf.Start+Len(tc.text))
			}

			e.Undo()
			if restored := cellTexts(e.Doc.Blocks[0]); !reflect.DeepEqual(restored, before) {
				t.Fatalf("undo got %q, want %q", restored, before)
			}
		})
	}

	// 2. Merged cell crossing the rectangle edge expands the cleared area without clearing outside cells.
	e, tbl := newSample()
	e.MergeCells(tbl.ID, CellRange{Row0: 1, Col0: 1, Row1: 2, Col1: 2})
	tbl = e.Doc.Blocks[0]
	from, _ := e.LeafByID(tbl.Children[1].Children[0].ID)
	to, _ := e.LeafByID(tbl.Children[2].Children[1].ID) // covered by (1,1), falls back below
	if to.Block == nil || to.Block.ID != tbl.Children[2].Children[1].ID {
		// Select from (1,0) to (1,1) anchor spanning rows 1..2 cols 1..2.
		to, _ = e.LeafByID(tbl.Children[1].Children[1].ID)
	}
	e.SetSelection(from.Start, to.End)
	e.Replace(e.Anchor, e.Caret, "")
	wantMerged := [][]string{
		{"编号", "B 列", "C 列", "D 列"},
		{"", "", "", "D061"},
		{"", "", "", "D062"},
	}
	if got := cellTexts(e.Doc.Blocks[0]); !reflect.DeepEqual(got, wantMerged) {
		t.Fatalf("merged range delete got %q, want %q", got, wantMerged)
	}

	// 3. Pasting a styled single paragraph onto a reverse-diagonal rectangle puts styling in top-left.
	e, tbl = newSample()
	from, _ = e.LeafByID(tbl.Children[1].Children[2].ID)
	to, _ = e.LeafByID(tbl.Children[2].Children[1].ID)
	e.SetSelection(from.Start, to.End)
	frag := New()
	frag.Blocks[0].Runs = []Run{{Text: "Hi", Style: Style{Bold: true}}}
	e.Paste(frag)
	tbl = e.Doc.Blocks[0]
	wantPaste := [][]string{
		{"编号", "B 列", "C 列", "D 列"},
		{"061", "Hi", "", "D061"},
		{"062", "", "", "D062"},
	}
	if got := cellTexts(tbl); !reflect.DeepEqual(got, wantPaste) {
		t.Fatalf("paste got %q, want %q", got, wantPaste)
	}
	topLeft := tbl.Children[1].Children[1]
	if len(topLeft.Runs) != 1 || !topLeft.Runs[0].Style.Bold {
		t.Fatalf("expected bold pasted run in top-left cell, got %+v", topLeft.Runs)
	}
}
