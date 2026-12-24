package app

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/uitest"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const mapSample = "# 阅读笔记\n\n普通正文，包含 ==重点==、**粗体** 和 `行内代码`。\n\n## 算法\n\n```go\nfunc sum(a, b int) int {\n    return a + b\n}\n```\n\n## 公式\n\n$$\nE = mc^2\n$$\n\n## 实验\n\n| 组别 | 得分 |\n| --- | ---: |\n| A | 12 |\n| B | 24 |"

func toggleMindMapFromMoreMenu(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("更多"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("思维导图"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
}

func TestDocumentMapToggleAndJump(t *testing.T) {
	a, tt := newTestApp(t)
	openSample(t, a, "Map.arcmd", mapSample)
	tt.Frame()
	rev := a.doc.ed.Revision()
	toggleMindMapFromMoreMenu(t, tt)
	tt.Frame()
	if a.doc.mindMap == nil {
		t.Fatal("missing map")
	}
	// Selecting a paragraph in the document brings that node into view.
	b := a.doc.ed.Doc.Blocks[1]
	a.doc.ed.Engine.FocusBlock(b.ID)
	tt.Frame()
	selected, exists := tt.AccessByRole(ui.RoleButton, editor.BlockExcerpt(b))
	if !exists || !selected.Selected {
		t.Fatal("left caret did not select the corresponding right node")
	}
	r, ok := tt.Find(editor.BlockExcerpt(b))
	if !ok || r.W < 5 {
		t.Fatal("missing paragraph node", r)
	}
	// Move the caret away without another frame, then click the card.
	a.doc.ed.Engine.FocusBlock(a.doc.ed.Doc.Blocks[0].ID)
	tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Frame()
	if got := a.doc.ed.Engine.LeafAt(a.doc.ed.Caret).Owner; got != b.ID {
		t.Fatalf("map click selected %q; want %q", got, b.ID)
	}
	if got := a.doc.ed.Revision(); got != rev {
		t.Fatal("navigation edited document", rev, got)
	}
}
func TestDocumentMapSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render the mind map")
	a, _ := newTestApp(t)
	openSample(t, a, "Map.arcmd", mapSample)
	a.doc.ed.Doc.Blocks[2].Runs[0].Style.Annotation = "box"
	if !a.folded() {
		a.toggleSidebar()
	}
	toggleDocumentMap(a.doc)
	tt := ui.NewTester(a.View, 1480, 880)
	tt.Frame()
	tt.Frame()
	for _, name := range []string{"document-map-one.png", "document-map-both.png", "document-map-dark.png", "document-map-long.png"} {
		switch name {
		case "document-map-both.png":
			if err := tt.Click("双侧布局"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		case "document-map-dark.png":
			tt.SetDark(true)
			settle(tt)
		case "document-map-long.png":
			tt.SetDark(false)
			var long strings.Builder
			long.WriteString("# 长内容文档\n\n## 超长代码块\n\n```go\n")
			for i := 1; i <= 120; i++ {
				long.WriteString("step := processBatchItem(item)\n")
			}
			long.WriteString("```\n\n## 超长段落\n\n")
			long.WriteString(strings.Repeat("这是一段较长的技术说明文字，包含公式 $E=mc^2$ 与示例说明。", 8))
			long.WriteString("\n\n## 大表格\n\n| 列 A | 列 B | 列 C |\n| --- | --- | --- |\n")
			for r := 1; r <= 30; r++ {
				long.WriteString("| Row | Data | Value |\n")
			}
			openSample(t, a, "LongMap.arcmd", long.String())
			if !a.folded() {
				a.toggleSidebar()
			}
			toggleDocumentMap(a.doc)
			settle(tt)
			if err := tt.Click("单侧布局"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(f, tt.Image())
		closeErr := f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if closeErr != nil {
			t.Fatal(closeErr)
		}
	}
}

func TestDocumentMapLayoutPreference(t *testing.T) {
	a, tt := newTestApp(t)
	openSample(t, a, "Layout.arcmd", "# Root\n\n## First\n\nOne\n\n## Second\n\nTwo")
	tt.Frame()
	toggleMindMapFromMoreMenu(t, tt)
	tt.Frame()
	if a.prefs.MindMapBothSides {
		t.Fatal("new installations must open on one side")
	}
	if err := tt.Click("双侧布局"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if choice, ok := tt.AccessByRole(ui.RoleRadio, "双侧布局"); !ok || !choice.Checked {
		t.Fatal("two-sided segment not selected")
	}
	saved, err := a.prefStore.Load()
	if err != nil || !saved.MindMapBothSides {
		t.Fatalf("layout not saved: %v", err)
	}
	toggleMindMapFromMoreMenu(t, tt)
	toggleMindMapFromMoreMenu(t, tt)
	if err := tt.Click("单侧布局"); err != nil {
		t.Fatal(err)
	}
	if a.prefs.MindMapBothSides {
		t.Fatal("single-side toggle did not clear preference")
	}
}

func TestDocumentMapFollowsCaretIntoTable(t *testing.T) {
	a, tt := newTestApp(t)
	openSample(t, a, "Navigation.arcmd", "# Navigation\n\n"+strings.Repeat("A paragraph.\n\n", 45)+"## End\n\n| A | B |\n| --- | --- |\n| 1 | 2 |")
	tt.Frame()
	toggleMindMapFromMoreMenu(t, tt)
	d := a.doc.ed
	d.SetSelection(d.Len(), d.Len())
	tt.Frame()
	table := d.Doc.Blocks[len(d.Doc.Blocks)-1]
	item, ok := tt.AccessByRole(ui.RoleButton, editor.BlockExcerpt(table))
	if !ok || !item.Selected || item.Bounds.H <= 0 || item.Bounds.W <= 0 {
		t.Fatalf("last cell did not reveal its table in the dock: %+v", item)
	}
}

func TestMapDividerAdjustsRichWidth(t *testing.T) {
	a, tt := newTestApp(t)
	openSample(t, a, "Divider.arcmd", mapSample)
	tt.Frame()
	toggleMindMapFromMoreMenu(t, tt)
	h, ok := tt.Find("调整思维导图宽度")
	if !ok {
		t.Fatal("missing divider")
	}
	start := a.doc.mapFraction
	x, y := h.X+h.W/2, h.Y+h.H/2
	tt.Press(ui.Point{X: x, Y: y}, 0)
	tt.MoveTo(ui.Point{X: x - 60, Y: y})
	tt.Release(ui.Point{X: x - 60, Y: y})
	tt.Frame()
	if a.doc.mapFraction <= start {
		t.Fatalf("dock fraction %v → %v", start, a.doc.mapFraction)
	}
}

func TestDocumentMapRefreshesSavedWhiteboard(t *testing.T) {
	a, tt := newTestApp(t)
	const asset = "assets/diagram.excalidraw.svg"
	scene := whiteboard.NewScene()
	shape := whiteboard.NewElement(whiteboard.KindRectangle, 0, 0, 90, 60)
	shape.FillStyle = whiteboard.FillSolid
	scene.Elements = append(scene.Elements, shape)
	save := func(color string) {
		t.Helper()
		scene.Elements[0].FillColor = color
		svg, err := encodeWhiteboardFile(asset, scene)
		if err != nil {
			t.Fatal(err)
		}
		if err = vault.Write(root(a), asset, svg); err != nil {
			t.Fatal(err)
		}
	}
	save("red")
	openSample(t, a, "Board.arcmd", "# Board\n\n![Diagram]("+asset+")")
	toggleDocumentMap(a.doc)
	a.modelChanged()
	tt.Resize(1480, 880)
	count := func() (red, blue int) {
		t.Helper()
		tt.Frame()
		box, ok := tt.Find("思维导图画布")
		if !ok {
			t.Fatal("missing map viewport")
		}
		im := tt.Image()
		for y := int(box.Y); y < int(box.Y+box.H); y++ {
			for x := int(box.X); x < int(box.X+box.W); x++ {
				c := im.RGBAAt(x, y)
				if int(c.R)-int(c.B) > 50 {
					red++
				}
				if int(c.B)-int(c.R) > 50 {
					blue++
				}
			}
		}
		return
	}
	r1, b1 := count()
	v, _ := tt.Find("思维导图画布")
	tt.Pinch(ui.Point{X: v.X + v.W/2, Y: v.Y + v.H/2}, 1.03)
	red, _ := count()
	if red < 100 {
		t.Fatalf("whiteboard disappeared during pinch: %d red pixels, initially %d", red, r1)
	}
	rev := a.doc.ed.Revision()
	save("blue")
	a.filesChanged(a.doc.space.ID, []mygo.FileEvent{{Path: asset, Op: mygo.FileWrite}})
	r2, b2 := count()
	if r1-r2 < 100 || b2-b1 < 100 || a.doc.ed.Revision() != rev {
		t.Fatalf("same-path SVG update without document edits: red/blue %d/%d -> %d/%d", r1, b1, r2, b2)
	}
}

func TestDocumentMapShortcutPaletteCloseAndResponsive(t *testing.T) {
	a, tt := newTestApp(t)
	openSample(t, a, "MapShortcuts.arcmd", mapSample)
	focusDocument(a, tt)
	rev := a.doc.ed.Revision()

	// ⌃⌘M (Ctrl+Alt+M off macOS) toggles the mind map even while the writing surface has focus.
	tt.Key(ctrlCmd(), ui.KeyM)
	tt.Frame()
	if a.doc.mindMap == nil {
		t.Fatal("⌃⌘M did not open the mind map while editing")
	}
	if a.doc.ed.Revision() != rev {
		t.Fatal("⌃⌘M typed into the document")
	}

	// Close button inside the mind map header closes it and updates prefs.
	if err := tt.Click("关闭思维导图"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.doc.mindMap != nil || a.prefs.MindMapOpen {
		t.Fatal("header close button did not close mind map")
	}

	// Command Palette reaches mind map toggle and layout commands.
	a.openPalette()
	a.palette.query = "展开思维导图"
	a.modelChanged()
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.doc.mindMap == nil {
		t.Fatal("command palette did not open mind map")
	}
	a.openPalette()
	a.palette.query = "思维导图：切换为双侧布局"
	a.modelChanged()
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !a.prefs.MindMapBothSides {
		t.Fatal("command palette did not toggle mind map layout")
	}

	// Narrow width (< 580 card width) stacks editor and mind map vertically.
	tt.Resize(520, 760)
	settle(tt)
	if _, ok := tt.Find("调整思维导图高度"); !ok {
		t.Fatal("narrow width did not switch mind map splitter to vertical stack")
	}

	// Multi-pane splits do not auto-open mind map across newly opened split panes.
	a.prefs.MindMapOpen = true
	a.openSplit(a.state.ActiveSpace(), "Journal/Ideas.md", false, false)
	tt.Frame()
	if a.split != nil && len(a.split.panes) > 1 {
		if second := a.split.panes[1].doc; second != nil && second.mindMap != nil {
			t.Fatal("secondary split pane auto-opened mind map")
		}
	}

	if ui.Cmd == ui.Super {
		if a.rebind("mindmap", &editor.Combo{Mods: ui.Cmd | ui.Alt, Key: ui.KeyM}) {
			t.Fatal("rebind allowed macOS Minimize All shortcut ⌥⌘M")
		}
		if a.rebind("mindmap", &editor.Combo{Mods: ui.Cmd, Key: ui.KeyM}) {
			t.Fatal("rebind allowed macOS Minimize shortcut ⌘M")
		}
	}
}

func TestDocumentMapNodeAndCanvasContextMenus(t *testing.T) {
	a, tt := newTestApp(t)
	sample := strings.Join([]string{
		"# 项目总览",
		"",
		"## 架构设计",
		"",
		"### 网关层",
		"",
		"负责流量转发。",
		"",
		"## 开发计划",
		"",
		"- 搭建脚手架",
		"- 编写测试",
	}, "\n")
	openSample(t, a, "Plan.arcmd", sample)
	if !a.folded() {
		a.toggleSidebar()
	}
	tt.Frame()
	toggleMindMapFromMoreMenu(t, tt)
	settle(tt)

	// 1. Focus branch (drill down) & breadcrumb exit.
	if err := tt.RightClick("架构设计"); err != nil {
		t.Fatal(err)
	}
	if err := uitest.ChooseMenuItem(tt, "聚焦此分支"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.doc.mindMap.FocusRoot() == "" {
		t.Fatal("focus branch did not set focusRoot")
	}
	if _, ok := tt.Find("退出聚焦"); !ok {
		t.Fatal("missing focus breadcrumb exit button")
	}
	if _, ok := tt.Find("开发计划"); ok {
		t.Fatal("sibling branch should be hidden while focused")
	}
	if err := tt.Click("退出聚焦"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.doc.mindMap.FocusRoot() != "" {
		t.Fatal("exit focus did not clear focusRoot")
	}

	// 2. Move branch down & undo.
	if err := tt.RightClick("架构设计"); err != nil {
		t.Fatal(err)
	}
	if err := uitest.ChooseMenuItem(tt, "下移分支"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := a.doc.ed.Doc.Blocks[1].Text(); got != "开发计划" {
		t.Fatalf("after move down, first section is %q; want 开发计划", got)
	}
	a.doc.ed.Undo()
	tt.Frame()
	if got := a.doc.ed.Doc.Blocks[1].Text(); got != "架构设计" {
		t.Fatalf("after undo move down, first section is %q; want 架构设计", got)
	}

	// 3. Add child node & undo.
	beforeBlocks := len(a.doc.ed.Doc.Blocks)
	if err := tt.RightClick("架构设计"); err != nil {
		t.Fatal(err)
	}
	if err := uitest.ChooseMenuItem(tt, "添加", "添加子节点"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.doc.ed.Doc.Blocks) != beforeBlocks+1 {
		t.Fatalf("add child node produced %d blocks; want %d", len(a.doc.ed.Doc.Blocks), beforeBlocks+1)
	}
	a.doc.ed.Undo()
	tt.Frame()

	// 4. Delete node only (promotes child heading H3 -> H2) & undo.
	if err := tt.RightClick("架构设计"); err != nil {
		t.Fatal(err)
	}
	if err := uitest.ChooseMenuItem(tt, "仅删除当前节点"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := a.doc.ed.Doc.Blocks[1]; got.Text() != "网关层" || got.Kind != "heading" || got.Level != 2 {
		t.Fatalf("delete only node left %+v; want H2 网关层", got)
	}
	a.doc.ed.Undo()
	tt.Frame()

	// 5. Delete whole branch & undo.
	if err := tt.RightClick("开发计划"); err != nil {
		t.Fatal(err)
	}
	if err := uitest.ChooseMenuItem(tt, "删除整个分支"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if strings.Contains(editor.ExportMarkdown(a.doc.ed.Doc), "搭建脚手架") {
		t.Fatal("delete branch did not remove child list items")
	}
	a.doc.ed.Undo()
	tt.Frame()

	// 6. Extract branch to new document (creates .md + replaces with [[wikilink]]).
	if err := tt.RightClick("架构设计"); err != nil {
		t.Fatal(err)
	}
	if err := uitest.ChooseMenuItem(tt, "提取为新文档"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !strings.Contains(editor.ExportMarkdown(a.doc.ed.Doc), "[[架构设计]]") {
		t.Fatalf("extract branch did not insert wikilink: %s", editor.ExportMarkdown(a.doc.ed.Doc))
	}
	root, _, err := fileLocation(a.doc.space, a.doc.rel)
	if err != nil {
		t.Fatal(err)
	}
	extracted, err := os.ReadFile(filepath.Join(root, "架构设计.md"))
	if err != nil {
		t.Fatalf("extracted document missing: %v", err)
	}
	if !strings.HasPrefix(string(extracted), "# 架构设计") || !strings.Contains(string(extracted), "## 网关层") {
		t.Fatalf("extracted document did not normalize headings:\n%s", string(extracted))
	}
	a.doc.ed.Undo()
	tt.Frame()

	// 7. Export branch as PNG & SVG.
	if err := tt.RightClick("开发计划"); err != nil {
		t.Fatal(err)
	}
	if err := uitest.ChooseMenuItem(tt, "导出分支为", "PNG 图片…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	pngFile, err := os.Open(filepath.Join(root, "开发计划.png"))
	if err != nil {
		t.Fatalf("exported PNG missing: %v", err)
	}
	img, err := png.Decode(pngFile)
	pngFile.Close()
	if err != nil || img.Bounds().Dx() < 20 || img.Bounds().Dy() < 20 {
		t.Fatalf("invalid exported PNG: %v", err)
	}

	if err := tt.RightClick("开发计划"); err != nil {
		t.Fatal(err)
	}
	if err := uitest.ChooseMenuItem(tt, "导出分支为", "SVG 矢量图…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	svgBytes, err := os.ReadFile(filepath.Join(root, "开发计划.svg"))
	if err != nil || !strings.Contains(string(svgBytes), "<svg ") || !strings.Contains(string(svgBytes), "开发计划") {
		t.Fatalf("invalid exported SVG: %v", err)
	}

	// 8. Canvas context menu: headings only & show depth.
	vp, ok := tt.Find("思维导图画布")
	if !ok {
		t.Fatal("missing mind map canvas")
	}
	tt.RightClickAt(ui.Point{X: vp.X + 8, Y: vp.Y + 8})
	if err := uitest.ChooseMenuItem(tt, "仅看标题大纲"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.doc.mindMap.HeadingsOnly() {
		t.Fatal("headings only toggle did not activate")
	}
	if _, ok := tt.Find("搭建脚手架"); ok {
		t.Fatal("list item should be hidden in headings-only mode")
	}
	tt.RightClickAt(ui.Point{X: vp.X + 8, Y: vp.Y + 8})
	if err := uitest.ChooseMenuItem(tt, "仅看标题大纲"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.doc.mindMap.HeadingsOnly() {
		t.Fatal("headings only toggle did not deactivate")
	}
	tt.RightClickAt(ui.Point{X: vp.X + 8, Y: vp.Y + 8})
	if err := uitest.ChooseMenuItem(tt, "显示层级", "仅显示第 1 层"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.doc.mindMap.HasFolded() {
		t.Fatal("show depth level 1 did not fold branches")
	}
}

func TestDocumentMapXMindShortcutsAndNodeSearch(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1400, 860)
	openSample(t, a, "XMind.arcmd", "# 项目计划\n\n## 设计阶段\n- 架构拆分\n  - 网关模块\n\n## 开发阶段\n- 网关压测\n- 灰度发布")
	if !a.folded() {
		a.toggleSidebar()
	}
	toggleDocumentMap(a.doc)
	tt.Frame()
	tt.Frame()

	// 1. Focus a mind-map node via click + keyboard navigation, then reorder with Alt+Down / Alt+Up.
	if err := tt.Click("设计阶段"); err != nil {
		t.Fatalf("click 设计阶段: %v", err)
	}
	tt.Frame()
	tt.Key(ui.Alt, ui.KeyDown)
	tt.Frame()
	md := editor.ExportMarkdown(a.doc.ed.Doc)
	if strings.Index(md, "## 开发阶段") >= strings.Index(md, "## 设计阶段") {
		t.Fatalf("Alt+Down did not move 设计阶段 below 开发阶段:\n%s", md)
	}
	tt.Key(ui.Alt, ui.KeyUp)
	tt.Frame()
	md = editor.ExportMarkdown(a.doc.ed.Doc)
	if strings.Index(md, "## 设计阶段") >= strings.Index(md, "## 开发阶段") {
		t.Fatalf("Alt+Up did not move 设计阶段 back above 开发阶段:\n%s", md)
	}

	// 2. Tab adds a child node; Delete removes a non-root branch.
	beforeBlocks := len(a.doc.ed.Doc.Blocks)
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if len(a.doc.ed.Doc.Blocks) != beforeBlocks+1 {
		t.Fatalf("Tab block count = %d; want %d", len(a.doc.ed.Doc.Blocks), beforeBlocks+1)
	}
	// Undo as typed: a clicked node keeps the focus in the map. Let the
	// restored nodes finish moving back before the next click.
	tt.Key(ui.Cmd, ui.KeyZ)
	settle(tt)

	// 3. Enter adds a sibling node on a non-root node.
	if err := tt.Click("灰度发布"); err != nil {
		t.Fatalf("click 灰度发布: %v", err)
	}
	tt.Frame()
	beforeBlocks = len(a.doc.ed.Doc.Blocks)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(a.doc.ed.Doc.Blocks) != beforeBlocks+1 {
		t.Fatalf("Enter block count = %d; want %d", len(a.doc.ed.Doc.Blocks), beforeBlocks+1)
	}
	// Undo as typed: a clicked node keeps the focus in the map. Let the
	// restored nodes finish moving back before the next click.
	tt.Key(ui.Cmd, ui.KeyZ)
	settle(tt)

	// 4. Delete removes the selected branch.
	if err := tt.Click("灰度发布"); err != nil {
		t.Fatalf("click 灰度发布: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	if strings.Contains(editor.ExportMarkdown(a.doc.ed.Doc), "灰度发布") {
		t.Fatal("Delete did not remove selected branch")
	}
	// Undo as typed: a clicked node keeps the focus in the map. Let the
	// restored nodes finish moving back before the next click.
	tt.Key(ui.Cmd, ui.KeyZ)
	settle(tt)
	if !strings.Contains(editor.ExportMarkdown(a.doc.ed.Doc), "灰度发布") {
		t.Fatal("Cmd+Z with the map node focused did not undo the delete")
	}

	// 5. Collapse branches, then open node search and verify auto-unfold + match stepping.
	a.doc.mindMap.CollapseBranches()
	tt.Frame()
	if _, ok := tt.Find("网关模块"); ok {
		t.Fatal("expected 网关模块 to be hidden while collapsed")
	}
	if err := tt.Click("查找节点"); err != nil {
		t.Fatalf("click 查找节点: %v", err)
	}
	tt.Frame()
	tt.Type("网关")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("1/2") {
		t.Fatal("expected node search match counter 1/2")
	}
	if _, ok := tt.Find("网关模块"); !ok {
		t.Fatal("node search did not auto-unfold folded ancestor of 网关模块")
	}
	if err := tt.Click("下一个匹配 (Enter)"); err != nil {
		t.Fatalf("click next match: %v", err)
	}
	tt.Frame()
	if !tt.HasText("2/2") {
		t.Fatal("expected node search match counter 2/2 after stepping next")
	}
	if err := tt.Click("关闭 (Esc)"); err != nil {
		t.Fatalf("click close search: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("下一个匹配 (Enter)"); ok {
		t.Fatal("search bar remained visible after closing")
	}
}

func TestDocumentMapTabOnParagraphPromotesChild(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1400, 860)
	openSample(t, a, "ParaChild.arcmd", "# 根\n\n普通段落")
	if !a.folded() {
		a.toggleSidebar()
	}
	toggleDocumentMap(a.doc)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("普通段落"); err != nil {
		t.Fatalf("click 普通段落: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if len(a.doc.ed.Doc.Blocks) != 3 || a.doc.ed.Doc.Blocks[1].Kind != "bullet" || a.doc.ed.Doc.Blocks[2].Kind != "bullet" || a.doc.ed.Doc.Blocks[2].Indent != 1 {
		t.Fatalf("Tab on paragraph produced unexpected blocks: %+v", a.doc.ed.Doc.Blocks)
	}
	a.doc.ed.Undo()
	tt.Frame()
	if len(a.doc.ed.Doc.Blocks) != 2 || a.doc.ed.Doc.Blocks[1].Kind != "paragraph" {
		t.Fatalf("Undo did not restore paragraph: %+v", a.doc.ed.Doc.Blocks)
	}
}

func TestDocumentMapSearchSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render mind map search snapshots")
	a, tt := newTestApp(t)
	tt.Resize(1440, 860)
	openSample(t, a, "SearchSnap.arcmd", "# 项目计划\n\n## 设计阶段\n- 架构拆分\n  - 网关模块\n\n## 开发阶段\n- 网关压测\n- 灰度发布\n\n## 验收\n- 回归测试")
	if !a.folded() {
		a.toggleSidebar()
	}
	toggleDocumentMap(a.doc)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("查找节点"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Type("网关")
	settle(tt)

	save := func(name string) {
		t.Helper()
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(f, tt.Image())
		cerr := f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if cerr != nil {
			t.Fatal(cerr)
		}
	}
	save("map-search-light.png")
	tt.SetDark(true)
	settle(tt)
	save("map-search-dark.png")
}
