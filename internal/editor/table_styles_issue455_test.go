package editor

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/pdf"
	"github.com/Ciao1019/ArcMD/internal/pdfdoc"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestTableHeaderColAndStylesMarkdownRoundTripAndImportSource(t *testing.T) {
	pipe := "| 模型 | 参数量 | 延迟 |\n| --- | --- | --- |\n| Small | 7B | 120ms |\n| Medium | 32B | 210ms |\n"
	doc := ImportMarkdown(pipe)
	if doc.ImportSource == "" {
		t.Fatal("expected ImportSource on imported Markdown doc")
	}
	eng := document.NewEngine(doc)
	tbl := eng.Doc.Blocks[0]

	// 1. Single-property HeaderCol mutation with ImportSource must not be silently dropped.
	eng.SetTableHeaderCol(tbl.ID, true)
	mdCol := ExportMarkdown(eng.Doc)
	if !strings.Contains(mdCol, `data-header-col="true"`) || !strings.Contains(mdCol, `<th scope="row">Small</th>`) {
		t.Fatalf("HeaderCol-only mutation with ImportSource lost attributes or scope=row:\n%s", mdCol)
	}
	reCol := ImportMarkdown(mdCol)
	if !reCol.Blocks[0].HeaderCol || reCol.Blocks[0].NoHeader {
		t.Fatalf("reimported HeaderCol table mismatch: headerCol=%v noHeader=%v", reCol.Blocks[0].HeaderCol, reCol.Blocks[0].NoHeader)
	}

	// 2. Disabling HeaderCol after reload restores clean pipe table (even with ImportSource).
	engOff := document.NewEngine(reCol)
	engOff.SetTableHeaderCol(engOff.Doc.Blocks[0].ID, false)
	mdBack := ExportMarkdown(engOff.Doc)
	if strings.Contains(mdBack, "<table") || strings.Contains(mdBack, "data-header-col") {
		t.Fatalf("disabling HeaderCol with ImportSource should return to pipe table:\n%s", mdBack)
	}

	// 3. HeaderCol ON + HeaderRow OFF -> single <tbody>, col 0 uses <th scope="row">, col >0 uses <td>.
	engKV := document.NewEngine(ImportMarkdown(pipe))
	engKV.SetTableHeader(engKV.Doc.Blocks[0].ID, false)
	engKV.SetTableHeaderCol(engKV.Doc.Blocks[0].ID, true)
	mdKV := ExportMarkdown(engKV.Doc)
	if strings.Contains(mdKV, "<thead>") || !strings.Contains(mdKV, `data-header="false"`) || !strings.Contains(mdKV, `data-header-col="true"`) {
		t.Fatalf("header-col-only Markdown export mismatch:\n%s", mdKV)
	}
	if !strings.Contains(mdKV, `<tr><th scope="row">模型</th><td>参数量</td><td>延迟</td></tr>`) {
		t.Fatalf("expected row 0 col 0 to use <th scope=\"row\"> and col 1..2 <td>:\n%s", mdKV)
	}
	reKV := ImportMarkdown(mdKV)
	if !reKV.Blocks[0].NoHeader || !reKV.Blocks[0].HeaderCol {
		t.Fatalf("reimported KV table mismatch: noHeader=%v headerCol=%v", reKV.Blocks[0].NoHeader, reKV.Blocks[0].HeaderCol)
	}

	// 4. All TableStyle transitions with ImportSource round-trip losslessly, and default returns to pipe table.
	cur := ImportMarkdown(pipe)
	for _, st := range []string{document.TableStyleHorizontal, document.TableStyleThreeLine, document.TableStyleStriped} {
		engSt := document.NewEngine(cur)
		engSt.SetTableStyle(engSt.Doc.Blocks[0].ID, st)
		md := ExportMarkdown(engSt.Doc)
		wantAttr := `data-style="` + st + `"`
		if !strings.Contains(md, wantAttr) {
			t.Fatalf("TableStyle=%q mutation with ImportSource missing %s:\n%s", st, wantAttr, md)
		}
		cur = ImportMarkdown(md)
		if cur.Blocks[0].TableStyle != st {
			t.Fatalf("reimported TableStyle = %q, want %q", cur.Blocks[0].TableStyle, st)
		}
	}
	engReset := document.NewEngine(cur)
	engReset.SetTableStyle(engReset.Doc.Blocks[0].ID, document.TableStyleDefault)
	if md := ExportMarkdown(engReset.Doc); strings.Contains(md, "<table") || strings.Contains(md, "data-style") {
		t.Fatalf("resetting TableStyle to default with ImportSource should return to pipe table:\n%s", md)
	}

	// 5. External semantic HTML table with <th scope="row"> in col 0 infers HeaderCol without data-header-col.
	extHTML := "<table><thead><tr><th>Key</th><th>Value</th></tr></thead><tbody><tr><th scope=\"row\">A</th><td>1</td></tr><tr><th scope=\"row\">B</th><td>2</td></tr></tbody></table>\n"
	extDoc := ImportMarkdown(extHTML)
	if !extDoc.Blocks[0].HeaderCol || extDoc.Blocks[0].NoHeader {
		t.Fatalf("external <th scope=row> table should infer HeaderCol=true, NoHeader=false: %+v", extDoc.Blocks[0])
	}
}

func TestTableHeaderColAndStylesAllUIEntries(t *testing.T) {
	md := "| 模型 | 参数量 | 延迟 |\n| --- | --- | --- |\n| Small | 7B | 120ms |\n| Medium | 32B | 210ms |\n"
	e, tt := newTester(md)
	focus(e, tt)
	tbl := e.Doc.Blocks[0]

	cellHeaderState := func(r, c int) (decHeader, decHeaderCol, rowBold bool) {
		for _, d := range e.decorations {
			if d.kind == "cell" && d.ownerID == tbl.ID && d.rowIdx == r && d.colIdx == c {
				decHeader = d.header
				decHeaderCol = d.headerCol
			}
		}
		cellID := tbl.Children[r].Children[c].ID
		if idx, ok := e.rowIDs[cellID]; ok {
			rowBold = e.indexedRow(idx).tableHeader
		}
		return decHeader, decHeaderCol, rowBold
	}

	// Entry 1: Column-0 floating bar -> 设为标题列 + 表格样式下拉 + Undo.
	e.SelectTableLine(tbl.ID, false, 0)
	e.invalidate()
	tt.Frame()
	if err := tt.Click("设为标题列"); err != nil {
		t.Fatalf("col-0 toolbar missing 设为标题列: %v", err)
	}
	tt.Frame()
	if !tbl.HeaderCol {
		t.Fatal("expected tbl.HeaderCol=true after clicking 设为标题列")
	}
	if decH, decHC, rowB := cellHeaderState(1, 0); !decH || !decHC || !rowB {
		t.Fatalf("cell(1,0) should render as header col: decH=%v decHC=%v rowB=%v", decH, decHC, rowB)
	}
	if decH, decHC, rowB := cellHeaderState(1, 1); decH || decHC || rowB {
		t.Fatalf("cell(1,1) should stay body cell: decH=%v decHC=%v rowB=%v", decH, decHC, rowB)
	}

	// Switch table style via line toolbar popover button.
	if err := tt.Click("表格样式"); err != nil {
		t.Fatalf("line toolbar missing 表格样式 button: %v", err)
	}
	tt.Frame()
	if err := tt.Click("三线表"); err != nil {
		t.Fatalf("click 三线表 in line toolbar style menu: %v", err)
	}
	tt.Frame()
	if tbl.TableStyle != document.TableStyleThreeLine {
		t.Fatalf("TableStyle = %q, want three-line", tbl.TableStyle)
	}

	// Undo restores previous style; Redo reapplies three-line.
	e.Engine.Undo()
	e.sync()
	tt.Frame()
	tbl = e.Doc.Blocks[0]
	if tbl.TableStyle != document.TableStyleDefault {
		t.Fatalf("Undo should restore default style, got %q", tbl.TableStyle)
	}
	e.Engine.Redo()
	e.sync()
	tt.Frame()
	tbl = e.Doc.Blocks[0]
	if tbl.TableStyle != document.TableStyleThreeLine {
		t.Fatalf("Redo should restore three-line, got %q", tbl.TableStyle)
	}

	// Toggle HeaderCol off from col-0 floating bar (label flips to 取消标题列).
	e.SelectTableLine(tbl.ID, false, 0)
	e.invalidate()
	tt.Frame()
	if err := tt.Click("取消标题列"); err != nil {
		t.Fatalf("col-0 toolbar missing 取消标题列: %v", err)
	}
	tt.Frame()
	if tbl.HeaderCol {
		t.Fatal("expected tbl.HeaderCol=false after clicking 取消标题列")
	}

	// Entry 2: Block handle menu -> 标题列 & 表格样式 side submenu.
	e.tableSel = tableSelection{}
	e.menuOpen, e.menuID, e.menuSub = true, tbl.ID, ""
	e.invalidate()
	tt.Frame()
	if err := tt.Click("标题列"); err != nil {
		t.Fatalf("block menu missing 标题列: %v", err)
	}
	tt.Frame()
	if !tbl.HeaderCol {
		t.Fatal("expected HeaderCol=true after clicking 标题列 in block menu")
	}
	e.menuOpen, e.menuID, e.menuSub = true, tbl.ID, "tablestyle"
	e.invalidate()
	tt.Frame()
	if err := tt.Click("横线表"); err != nil {
		t.Fatalf("block menu side panel missing 横线表: %v", err)
	}
	tt.Frame()
	if tbl.TableStyle != document.TableStyleHorizontal {
		t.Fatalf("TableStyle = %q, want horizontal after block menu click", tbl.TableStyle)
	}

	// Entry 3: Right-click the first column with the caret in a body cell.
	leaf, ok := e.Engine.LeafByID(tbl.Children[1].Children[1].ID)
	if !ok {
		t.Fatal("missing cell(1,1) leaf")
	}
	e.SetSelection(leaf.Start, leaf.Start)
	e.invalidate()
	tt.Frame()
	d, ok := e.tableDecoration(tbl.ID)
	if !ok {
		t.Fatal("missing table decoration")
	}
	cellX := d.cols[0] + 20
	cellY := d.rows[1] + 15
	tt.RightClickAt(ui.Point{X: cellX, Y: cellY})
	tt.Frame()
	if !tt.HasText("标题列") || !tt.HasText("表格样式") {
		t.Fatalf("right-click context menu inside table missing 标题列 or 表格样式")
	}
	if err := tt.Click("标题列"); err != nil {
		t.Fatalf("click 标题列 in right-click menu: %v", err)
	}
	tt.Frame()
	if tbl.HeaderCol {
		t.Fatal("expected HeaderCol=false after toggling in right-click menu")
	}

	// Re-open context menu and choose 间隔条纹 via 表格样式 submenu.
	tt.RightClickAt(ui.Point{X: cellX, Y: cellY})
	tt.Frame()
	if err := tt.Click("表格样式"); err != nil {
		t.Fatalf("open 表格样式 submenu in context menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click("间隔条纹"); err != nil {
		t.Fatalf("click 间隔条纹 in context menu submenu: %v", err)
	}
	tt.Frame()
	if tbl.TableStyle != document.TableStyleStriped {
		t.Fatalf("TableStyle = %q, want striped after context menu selection", tbl.TableStyle)
	}

	// Entry 4: Document toolbar format menu (T -> 表格 -> 标题列 & 表格样式).
	e2 := New(ExportMarkdown(e.Doc))
	tt2 := ui.NewTester(func() {
		ui.Column().Style(s.Grow(1)).Children(func() {
			e2.Corner(nil)
			View(e2, Options{Theme: ui.LightTheme()})
		})
	}, 900, 700)
	tt2.Frame()
	tbl2 := e2.Doc.Blocks[0]
	leaf2, ok := e2.Engine.LeafByID(tbl2.Children[1].Children[1].ID)
	if !ok {
		t.Fatal("missing cell(1,1) leaf in corner tester")
	}
	e2.SetSelection(leaf2.Start, leaf2.Start)
	e2.invalidate()
	tt2.Frame()

	if err := tt2.Click("更多格式"); err != nil {
		t.Fatalf("corner format menu button missing: %v", err)
	}
	tt2.Frame()
	if err := tt2.Click("表格"); err != nil {
		t.Fatalf("format menu missing 表格 submenu: %v", err)
	}
	tt2.Frame()
	if err := tt2.Click("标题列"); err != nil {
		t.Fatalf("format menu 表格 submenu missing 标题列: %v", err)
	}
	tt2.Frame()
	if !tbl2.HeaderCol {
		t.Fatal("expected HeaderCol=true after clicking 标题列 in format menu")
	}

	if err := tt2.Click("更多格式"); err != nil {
		t.Fatalf("re-open format menu: %v", err)
	}
	tt2.Frame()
	if err := tt2.Click("表格"); err != nil {
		t.Fatalf("re-open format menu 表格 submenu: %v", err)
	}
	tt2.Frame()
	if err := tt2.Click("表格样式"); err != nil {
		t.Fatalf("format menu 表格 submenu missing 表格样式: %v", err)
	}
	tt2.Frame()
	if err := tt2.Click("默认网格"); err != nil {
		t.Fatalf("format menu 表格样式 submenu missing 默认网格: %v", err)
	}
	tt2.Frame()
	if tbl2.TableStyle != document.TableStyleDefault {
		t.Fatalf("TableStyle = %q, want default after format menu switch", tbl2.TableStyle)
	}
}

func TestTableHeaderColAndStylesPixelRenderLightAndDark(t *testing.T) {
	buildDoc := func() string {
		var b strings.Builder
		b.WriteString("# 表格样式测试\n\n")
		styles := []struct {
			title     string
			styleAttr string
			headerCol bool
		}{
			{"默认网格（标题行 + 标题列）", "", true},
			{"横线表（无竖线）", `data-style="horizontal"`, false},
			{"三线表（学术风格）", `data-style="three-line"`, false},
			{"间隔条纹（标题行 + 标题列）", `data-style="striped"`, true},
		}
		for _, tc := range styles {
			b.WriteString("## " + tc.title + "\n\n")
			var attrs []string
			if tc.headerCol {
				attrs = append(attrs, `data-header-col="true"`)
			}
			if tc.styleAttr != "" {
				attrs = append(attrs, tc.styleAttr)
			}
			if len(attrs) > 0 {
				b.WriteString("<table " + strings.Join(attrs, " ") + ">\n")
			} else {
				b.WriteString("<table>\n")
			}
			b.WriteString("<thead>\n<tr><th>模型</th><th>参数量</th><th>延迟</th></tr>\n</thead>\n<tbody>\n")
			if tc.headerCol {
				b.WriteString("<tr><th scope=\"row\">Small</th><td>7B</td><td>120ms</td></tr>\n")
				b.WriteString("<tr><th scope=\"row\">Medium</th><td>32B</td><td>210ms</td></tr>\n")
				b.WriteString("<tr><th scope=\"row\">Large</th><td>70B</td><td>340ms</td></tr>\n")
			} else {
				b.WriteString("<tr><td>Small</td><td>7B</td><td>120ms</td></tr>\n")
				b.WriteString("<tr><td>Medium</td><td>32B</td><td>210ms</td></tr>\n")
				b.WriteString("<tr><td>Large</td><td>70B</td><td>340ms</td></tr>\n")
			}
			b.WriteString("</tbody>\n</table>\n\n")
		}
		return b.String()
	}

	lightPage := Page{
		TableLine:   s.Hex("#DEE0E3"),
		TableHeader: s.Hex("#F2F3F5"),
	}
	darkTheme := *ui.DarkTheme()
	darkTheme.Dark = true
	darkTheme.Background = s.Hex("#1F2023")
	darkTheme.Text = s.Hex("#E3E4E7")
	darkPage := Page{
		TableLine:   s.Hex("#393B40"),
		TableHeader: s.Hex("#28292D"),
	}

	nearColor := func(a, b [3]uint8, tol int) bool {
		diff := func(x, y uint8) int {
			d := int(x) - int(y)
			if d < 0 {
				return -d
			}
			return d
		}
		return diff(a[0], b[0]) <= tol && diff(a[1], b[1]) <= tol && diff(a[2], b[2]) <= tol
	}

	shotDir := os.Getenv("ARCMD_TABLE_SHOTS")
	for _, appearance := range []struct {
		name  string
		theme *ui.Theme
		page  Page
		paper [3]uint8
	}{
		{"light", ui.LightTheme(), lightPage, [3]uint8{0xFF, 0xFF, 0xFF}},
		{"dark", &darkTheme, darkPage, [3]uint8{0x1F, 0x20, 0x23}},
	} {
		t.Run(appearance.name, func(t *testing.T) {
			e := New(buildDoc())
			tt := ui.NewTester(func() {
				ui.Box().Style(s.Grow(1), s.Background(appearance.theme.Background)).Children(func() {
					View(e, Options{Theme: appearance.theme, Page: appearance.page})
				})
			}, 860, 1200)
			tt.Frame()
			img := tt.Image()
			if shotDir != "" {
				if err := os.MkdirAll(shotDir, 0o755); err != nil {
					t.Fatalf("mkdir %s: %v", shotDir, err)
				}
				var buf bytes.Buffer
				if err := png.Encode(&buf, img); err != nil {
					t.Fatalf("encode png: %v", err)
				}
				if err := os.WriteFile(filepath.Join(shotDir, "tables-"+appearance.name+".png"), buf.Bytes(), 0o644); err != nil {
					t.Fatalf("write shot: %v", err)
				}
			}

			pixel := func(x, y float32) [3]uint8 {
				c := img.RGBAAt(int(x), int(y))
				return [3]uint8{c.R, c.G, c.B}
			}

			var tables []decoration
			for _, d := range e.decorations {
				if d.kind == "table" {
					tables = append(tables, d)
				}
			}
			if len(tables) != 4 {
				t.Fatalf("expected 4 table decorations, got %d", len(tables))
			}

			// 0: default grid -> vertical inner line at cols[1] visible, col 0 body row has TableHeader fill.
			dGrid := tables[0]
			if nearColor(pixel(dGrid.cols[1], dGrid.rows[1]+20), appearance.paper, 4) {
				t.Fatalf("default grid vertical inner border missing at (%.1f, %.1f)", dGrid.cols[1], dGrid.rows[1]+20)
			}
			if nearColor(pixel(dGrid.cols[0]+dGrid.cols[1]-dGrid.cols[0]-6, dGrid.rows[1]+6), appearance.paper, 4) {
				t.Fatalf("default grid header column fill missing on row 1 col 0")
			}

			// 1: horizontal -> NO vertical inner line, header row background stays pure paper, header bottom rule visible.
			dHoriz := tables[1]
			if !nearColor(pixel(dHoriz.cols[1], dHoriz.rows[1]+20), appearance.paper, 4) {
				t.Fatalf("horizontal style must not draw vertical inner line, got %v", pixel(dHoriz.cols[1], dHoriz.rows[1]+20))
			}
			if !nearColor(pixel(dHoriz.cols[2]-6, dHoriz.rows[0]+6), appearance.paper, 4) {
				t.Fatalf("horizontal style header row should stay clean paper, got %v", pixel(dHoriz.cols[2]-6, dHoriz.rows[0]+6))
			}
			if nearColor(pixel(dHoriz.cols[1]+10, dHoriz.rows[1]), appearance.paper, 4) {
				t.Fatalf("horizontal style missing header bottom rule at y=%.1f", dHoriz.rows[1])
			}

			// 2: three-line -> top thick rule & mid rule & bottom thick rule visible; NO body row line between row 1 & row 2, NO vertical line.
			dThree := tables[2]
			if nearColor(pixel(dThree.cols[1]+10, dThree.rect.Y+1), appearance.paper, 8) {
				t.Fatalf("three-line missing top rule at y=%.1f", dThree.rect.Y+1)
			}
			if nearColor(pixel(dThree.cols[1]+10, dThree.rows[1]), appearance.paper, 6) {
				t.Fatalf("three-line missing mid rule below header at y=%.1f", dThree.rows[1])
			}
			if nearColor(pixel(dThree.cols[1]+10, dThree.rect.Y+dThree.rect.H-1), appearance.paper, 8) {
				t.Fatalf("three-line missing bottom rule at y=%.1f", dThree.rect.Y+dThree.rect.H-1)
			}
			if !nearColor(pixel(dThree.cols[1]+10, dThree.rows[2]), appearance.paper, 4) {
				t.Fatalf("three-line must omit inner body row border at y=%.1f, got %v", dThree.rows[2], pixel(dThree.cols[1]+10, dThree.rows[2]))
			}
			if !nearColor(pixel(dThree.cols[1], dThree.rows[1]+20), appearance.paper, 4) {
				t.Fatalf("three-line must omit vertical lines, got %v", pixel(dThree.cols[1], dThree.rows[1]+20))
			}

			// 3: striped + headerCol -> col 0|1 divider visible, col 1|2 vertical line absent, row 2 data cell tinted vs row 1 paper.
			dStripe := tables[3]
			if nearColor(pixel(dStripe.cols[1], dStripe.rows[1]+20), appearance.paper, 4) {
				t.Fatalf("striped+headerCol missing header-column divider at cols[1]")
			}
			if !nearColor(pixel(dStripe.cols[2], dStripe.rows[1]+20), appearance.paper, 4) {
				t.Fatalf("striped style must omit data vertical border at cols[2], got %v", pixel(dStripe.cols[2], dStripe.rows[1]+20))
			}
			row1Bg := pixel(dStripe.cols[2]-8, dStripe.rows[1]+8)
			row2Bg := pixel(dStripe.cols[2]-8, dStripe.rows[2]+8)
			if !nearColor(row1Bg, appearance.paper, 3) {
				t.Fatalf("striped row 1 data cell should stay paper, got %v", row1Bg)
			}
			if nearColor(row2Bg, appearance.paper, 2) {
				t.Fatalf("striped row 2 data cell should be tinted differently from paper %v, got %v", appearance.paper, row2Bg)
			}
		})
	}
}

func TestTableHeaderColAndStylesHTMLAndVectorPDFExport(t *testing.T) {
	md := "<table data-header-col=\"true\" data-style=\"three-line\">\n" +
		"<thead>\n<tr><th>模型</th><th>准确率</th></tr>\n</thead>\n" +
		"<tbody>\n<tr><th scope=\"row\">Arc-Small</th><td>84.2%</td></tr>\n" +
		"<tr><th scope=\"row\">Arc-Large</th><td>95.1%</td></tr>\n</tbody>\n</table>\n"
	doc := ImportMarkdown(md)

	// 1. HTML export includes data-style, data-header-col, and <th scope="row">.
	htmlOut := ExportHTMLPage(doc, HTMLTheme{})
	for _, want := range []string{
		`data-header-col="true"`,
		`data-style="three-line"`,
		`<th scope="row" colspan="1" rowspan="1">Arc-Small</th>`,
		`<th scope="row" colspan="1" rowspan="1">Arc-Large</th>`,
	} {
		if !strings.Contains(htmlOut, want) {
			t.Fatalf("ExportHTMLPage missing %q:\n%s", want, htmlOut)
		}
	}

	// 2. Vector PDF renders cleanly, preserves all cell texts, and emits different vector ops from default grid.
	renderPDF := func(d *document.Document) []byte {
		ed := New(ExportMarkdown(d))
		opts := Options{Width: 794, Theme: ui.LightTheme()}
		ed.layout(opts)
		var buf bytes.Buffer
		pw := pdf.NewWriter(&buf, "tables455")
		vp := pw.NewVectorPage(595, 842)
		ed.ExportVectorPage(vp, opts, 0, 1000, 0, 1, []float32{0}, 794, 1123, 48)
		if err := pw.FinishVectorPage(vp); err != nil {
			t.Fatalf("FinishVectorPage: %v", err)
		}
		if err := pw.Close(); err != nil {
			t.Fatalf("pdf Close: %v", err)
		}
		return buf.Bytes()
	}

	threePDF := renderPDF(doc)
	if !bytes.HasPrefix(threePDF, []byte("%PDF-")) {
		t.Fatal("invalid PDF header for three-line table")
	}
	pdfPath := filepath.Join(t.TempDir(), "three-line.pdf")
	if err := os.WriteFile(pdfPath, threePDF, 0o644); err != nil {
		t.Fatalf("write pdf: %v", err)
	}
	parsed, err := pdfdoc.Open(pdfPath)
	if err != nil {
		t.Fatalf("pdfdoc.Open failed: %v", err)
	}
	txt := parsed.PageText(0)
	for _, want := range []string{"Arc-Small", "84.2%", "Arc-Large", "95.1%"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("vector PDF missing cell text %q; got:\n%s", want, txt)
		}
	}

	gridDoc := doc.Clone()
	gridDoc.Blocks[0].TableStyle = document.TableStyleDefault
	gridPDF := renderPDF(gridDoc)
	if bytes.Equal(threePDF, gridPDF) {
		t.Fatal("three-line vector PDF must differ from default grid vector PDF")
	}

	// 3. Verify vector PDF text styling maps table header row & header column cells
	// (default weight 500) to pdf.TextStyle{Bold: true} deterministically on all OSes,
	// while keeping body cells and explicit TableHeaderWeight=400 non-bold.
	hcEd := New("<table data-header=\"false\" data-header-col=\"true\" data-style=\"three-line\">\n<tbody>\n<tr><th scope=\"row\">Arc</th><td>Arc</td></tr>\n</tbody>\n</table>\n")
	opts := Options{Width: 794, Theme: ui.LightTheme()}
	hcEd.layout(opts)
	tbl := hcEd.Doc.Blocks[0]
	col0Row := hcEd.indexedRow(hcEd.rowIDs[tbl.Children[0].Children[0].ID])
	col1Row := hcEd.indexedRow(hcEd.rowIDs[tbl.Children[0].Children[1].ID])
	m0 := hcEd.blockMetrics(col0Row.leaf.Block, col0Row.rect.W, col0Row.tableHeader)
	sp0 := hcEd.blockSpans(col0Row.leaf.Block, m0.font, col0Row.tableHeader, opts.Theme)
	if !col0Row.tableHeader || !hcEd.pdfRowTextStyle(m0.font, sp0[0], col0Row.tableHeader).Bold {
		t.Fatalf("header-col cell should map to Bold in vector PDF (tableHeader=%v)", col0Row.tableHeader)
	}
	m1 := hcEd.blockMetrics(col1Row.leaf.Block, col1Row.rect.W, col1Row.tableHeader)
	sp1 := hcEd.blockSpans(col1Row.leaf.Block, m1.font, col1Row.tableHeader, opts.Theme)
	if col1Row.tableHeader || hcEd.pdfRowTextStyle(m1.font, sp1[0], col1Row.tableHeader).Bold {
		t.Fatalf("body cell should remain non-bold in vector PDF (tableHeader=%v)", col1Row.tableHeader)
	}

	optsReg := Options{Width: 794, Theme: ui.LightTheme(), Page: Page{TableHeaderWeight: 400}}
	hcEd.layout(optsReg)
	sp0Reg := hcEd.blockSpans(col0Row.leaf.Block, m0.font, true, optsReg.Theme)
	if hcEd.pdfRowTextStyle(m0.font, sp0Reg[0], true).Bold {
		t.Fatal("explicit TableHeaderWeight=400 must remain non-bold in vector PDF")
	}
}
