package app

import (
	"image"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/vault"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func hasRedCapsulePixel(img *image.RGBA, r ui.Rect) bool {
	if img == nil {
		return false
	}
	b := img.Bounds()
	x0 := max(b.Min.X, int(r.X)+4)
	x1 := min(b.Max.X, int(r.X+r.W)-4)
	y0 := max(b.Min.Y, int(r.Y)+4)
	y1 := min(b.Max.Y, int(r.Y+r.H)-4)
	redCount := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if c.R >= 180 && c.G <= 85 && c.B <= 85 {
				redCount++
				if redCount >= 24 {
					return true
				}
			}
		}
	}
	return false
}

func TestGlassMenuTitleBarHoverAndSubmenus(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1280, 780)
	// Windows-style right-side window buttons over the titlebar toolbar.
	tt.SetTitleBar(ui.TitleBar{Height: 32, Right: 138})
	settle(tt)

	// 1. "更多" quick-control popover in titlebar: hover opens "导出" submenu,
	// then moving hover to "导入数据" switches submenu without needing any click.
	if err := tt.Click("更多"); err != nil {
		t.Fatalf("click 更多: %v", err)
	}
	settle(tt)
	exportR, ok := tt.Find("导出")
	if !ok {
		t.Fatalf("missing 导出 in 更多 menu; texts=%q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: exportR.X + exportR.W/2, Y: exportR.Y + exportR.H/2})
	settle(tt)
	if !tt.HasText("导出 PDF") {
		t.Fatalf("hovering 导出 did not open submenu; texts=%q", tt.Texts())
	}

	// Verify left-flipped submenu gap is ~4 DIP (6px padding + 1px border = 7 DIP inset per panel,
	// as every glass menu).
	pdfR, ok := tt.Find("导出 PDF")
	if !ok {
		t.Fatal("missing 导出 PDF rect")
	}
	mainLeft := exportR.X - 7
	subRight := pdfR.X + pdfR.W + 7
	if gap := mainLeft - subRight; gap < 2.5 || gap > 5.5 {
		t.Fatalf("left-flipped toolbar submenu gap = %.2f DIP (subRight=%.1f mainLeft=%.1f); want ~4 DIP", gap, subRight, mainLeft)
	}

	// Hover another submenu item ("导入数据") directly: highlight & submenu must follow.
	importR, ok := tt.Find("导入数据")
	if !ok {
		t.Fatal("missing 导入数据 in 更多 menu")
	}
	tt.MoveTo(ui.Point{X: importR.X + importR.W/2, Y: importR.Y + importR.H/2})
	tt.Advance(350 * time.Millisecond) // past submenu aiming grace
	settle(tt)
	if !tt.HasText("导入文件夹…") {
		t.Fatalf("hovering 导入数据 did not switch submenu; texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEscape)
	settle(tt)

	// 2. Word-count badge at bottom-right corner: click opens "字数目标" submenu.
	var wordLabel string
	for _, txt := range tt.Texts() {
		if strings.HasSuffix(txt, " 字") {
			wordLabel = txt
			break
		}
	}
	if wordLabel == "" {
		t.Fatalf("missing word-count button; texts=%q", tt.Texts())
	}
	if wr, ok := tt.Find(wordLabel); !ok || wr.Y <= 46 {
		t.Fatalf("word-count badge should sit in the lower-right page corner rather than top toolbar, got %+v", wr)
	}
	if err := tt.Click(wordLabel); err != nil {
		t.Fatalf("click word-count %q: %v", wordLabel, err)
	}
	settle(tt)
	goalR, ok := tt.Find("字数目标")
	if !ok {
		t.Fatalf("missing 字数目标 in word-count menu; texts=%q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: goalR.X + goalR.W/2, Y: goalR.Y + goalR.H/2})
	settle(tt)
	if !tt.HasText("500 字") {
		t.Fatalf("hovering 字数目标 did not open submenu; texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEscape)
	settle(tt)

	// 3. "更多格式" button in titlebar: hover opens "插入" submenu.
	if err := tt.Click("更多格式"); err != nil {
		t.Fatalf("click 更多格式: %v", err)
	}
	settle(tt)
	insR, ok := tt.Find("插入")
	if !ok {
		t.Fatalf("missing 插入 in 更多格式 menu; texts=%q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: insR.X + insR.W/2, Y: insR.Y + insR.H/2})
	settle(tt)
	if !tt.HasText("行内公式") {
		t.Fatalf("hovering 插入 did not open submenu; texts=%q", tt.Texts())
	}
	_ = a
}

func TestGlassMenuNestedThirdLevelSubmenuKeepsDirection(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1280, 780)
	tt.SetTitleBar(ui.TitleBar{Height: 32}) // Anchor at the right edge to exercise both left-opening submenus.

	if err := vault.Write(root(a), "NestedMenu.md", "Regular paragraph\n\n| A | B |\n| --- | --- |\n| Cell 1 | Cell 2 |\n"); err != nil {
		t.Fatal(err)
	}
	a.open("NestedMenu.md")
	settle(tt)
	focusDocument(a, tt)

	// Place caret inside the first body table cell so "更多格式" exposes "表格 → 单元格背景颜色".
	ed := a.doc.ed
	var cellID string
	for i := 0; i < ed.Engine.LeafCount(); i++ {
		leaf := ed.Engine.LeafAtIndex(i)
		if leaf.Block != nil && leaf.Block.Kind == "cell" && leaf.Block.Text() == "Cell 1" {
			cellID = leaf.Block.ID
			ed.SetSelection(leaf.Start, leaf.Start)
			break
		}
	}
	if cellID == "" {
		t.Fatal("missing table cell leaf")
	}
	settle(tt)

	if err := tt.Click("更多格式"); err != nil {
		t.Fatalf("click 更多格式: %v", err)
	}
	settle(tt)

	tableR, ok := tt.Find("表格")
	if !ok {
		t.Fatalf("missing 表格 in 更多格式 menu; texts=%q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: tableR.X + tableR.W/2, Y: tableR.Y + tableR.H/2})
	settle(tt)

	cellBgR, ok := tt.Find("单元格背景颜色")
	if !ok {
		t.Fatalf("hovering 表格 did not open level-1 submenu; texts=%q", tt.Texts())
	}
	// Level 1 must open to the LEFT of Level 0 with ~4 DIP gap.
	lvl0Left := tableR.X - 7
	lvl1Right := cellBgR.X + cellBgR.W + 7
	if gap01 := lvl0Left - lvl1Right; gap01 < 2.5 || gap01 > 5.5 {
		t.Fatalf("level 0->1 submenu gap = %.2f DIP (lvl1Right=%.1f lvl0Left=%.1f); want ~4 DIP", gap01, lvl1Right, lvl0Left)
	}

	// Hover level-1 trigger "单元格背景颜色": level-2 submenu MUST continue opening LEFT
	// (keeping ~4 DIP gap from level 1) instead of flipping right onto level 0.
	tt.MoveTo(ui.Point{X: cellBgR.X + cellBgR.W/2, Y: cellBgR.Y + cellBgR.H/2})
	settle(tt)

	redR, ok := tt.Find("浅红")
	if !ok {
		t.Fatalf("hovering 单元格背景颜色 did not open level-2 submenu; texts=%q", tt.Texts())
	}
	lvl1Left := cellBgR.X - 7
	lvl2Right := redR.X + redR.W + 7
	if lvl2Right > lvl1Left {
		t.Fatalf("level-2 submenu overlapped level-1/level-0 (lvl2Right=%.1f lvl1Left=%.1f lvl0Left=%.1f)", lvl2Right, lvl1Left, lvl0Left)
	}
	if gap12 := lvl1Left - lvl2Right; gap12 < 2.5 || gap12 > 5.5 {
		t.Fatalf("level 1->2 submenu gap = %.2f DIP (lvl2Right=%.1f lvl1Left=%.1f); want ~4 DIP", gap12, lvl2Right, lvl1Left)
	}

	// Clicking 浅红 applies the cell background color cleanly.
	tt.ClickAt(ui.Point{X: redR.X + redR.W/2, Y: redR.Y + redR.H/2})
	settle(tt)
	leaf, ok := ed.Engine.LeafByID(cellID)
	if !ok || leaf.Block.Background != "light-red" {
		t.Fatalf("expected cell background light-red after choosing 浅红, got %+v", leaf.Block)
	}

	// Also verify "更多格式 → 段落 → 背景颜色" on a regular paragraph keeps left cascade.
	firstLeaf := ed.Engine.LeafAtIndex(0)
	ed.SetSelection(firstLeaf.Start, firstLeaf.Start)
	settle(tt)
	if err := tt.Click("更多格式"); err != nil {
		t.Fatalf("click 更多格式 (paragraph): %v", err)
	}
	settle(tt)
	paraR, ok := tt.Find("段落")
	if !ok {
		t.Fatal("missing 段落 in 更多格式 menu")
	}
	tt.MoveTo(ui.Point{X: paraR.X + paraR.W/2, Y: paraR.Y + paraR.H/2})
	settle(tt)
	bgR, ok := tt.Find("背景颜色")
	if !ok {
		t.Fatalf("missing 背景颜色 in 段落 submenu; texts=%q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: bgR.X + bgR.W/2, Y: bgR.Y + bgR.H/2})
	settle(tt)
	blueR, ok := tt.Find("浅蓝")
	if !ok {
		t.Fatalf("hovering 背景颜色 did not open level-2 submenu; texts=%q", tt.Texts())
	}
	pLvl1Left := bgR.X - 7
	pLvl2Right := blueR.X + blueR.W + 7
	if gap := pLvl1Left - pLvl2Right; gap < 2.5 || gap > 5.5 {
		t.Fatalf("paragraph level 1->2 submenu gap = %.2f DIP (pLvl2Right=%.1f pLvl1Left=%.1f); want ~4 DIP", gap, pLvl2Right, pLvl1Left)
	}
}

func TestGlassMenuDangerHoverAndSidebarSubmenuGap(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			a, tt := newTestApp(t)
			tt.Resize(1200, 760)
			if dark {
				tt.SetDark(true)
			}
			// Create a folder so "移到文件夹" submenu has an item.
			if _, err := vault.Mkdir(root(a), "", "Notes"); err != nil {
				t.Fatal(err)
			}
			a.reload()
			settle(tt)

			if err := tt.RightClick("Ideas"); err != nil {
				t.Fatalf("right-click Ideas: %v", err)
			}
			settle(tt)

			// Right-opening submenu gap: hover "移到文件夹" and verify ~4 DIP gap.
			moveR, ok := tt.Find("移到文件夹")
			if !ok {
				t.Fatalf("missing 移到文件夹; texts=%q", tt.Texts())
			}
			tt.MoveTo(ui.Point{X: moveR.X + moveR.W/2, Y: moveR.Y + moveR.H/2})
			settle(tt)
			topR, ok := tt.Find("根目录")
			if !ok {
				t.Fatalf("missing 根目录 submenu item under 移到文件夹; texts=%q", tt.Texts())
			}
			mainRight := moveR.X + moveR.W + 7
			subLeft := topR.X - 7
			if gap := subLeft - mainRight; gap < 2.5 || gap > 5.5 {
				t.Fatalf("right-opening sidebar submenu gap = %.2f DIP (mainRight=%.1f subLeft=%.1f); want ~4 DIP", gap, mainRight, subLeft)
			}

			// Hover non-danger row first -> should NOT be red.
			renR, ok := tt.Find("重命名…")
			if !ok {
				t.Fatal("missing 重命名…")
			}
			tt.MoveTo(ui.Point{X: renR.X + renR.W/2, Y: renR.Y + renR.H/2})
			tt.Advance(350 * time.Millisecond)
			settle(tt)
			if hasRedCapsulePixel(tt.Image(), renR) {
				t.Fatalf("non-danger hovered row 重命名… unexpectedly rendered red")
			}

			// Hover danger row "移到废纸篓" -> MUST render crisp red capsule.
			trashR, ok := tt.Find("移到废纸篓")
			if !ok {
				t.Fatal("missing 移到废纸篓")
			}
			tt.MoveTo(ui.Point{X: trashR.X + trashR.W/2, Y: trashR.Y + trashR.H/2})
			settle(tt)
			if !hasRedCapsulePixel(tt.Image(), trashR) {
				t.Fatalf("danger hovered row 移到废纸篓 did not render red capsule (dark=%v)", dark)
			}
		})
	}
}

func TestGlassTextInputContextMenu(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1200, 760)
	tt.SetDark(true)
	settle(tt)

	// Open command palette and type text into its ui.TextInput.
	a.openPalette()
	a.palette.query = "ArcMD glass menu"
	a.modelChanged()
	settle(tt)

	inR, ok := tt.Find("命令栏")
	if !ok {
		t.Fatalf("missing 命令栏 text input; texts=%q", tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: inR.X + 24, Y: inR.Y + inR.H/2})
	settle(tt)

	selectAllR, ok := tt.Find("全选")
	if !ok {
		selectAllR, ok = tt.Find("Select All")
	}
	if !ok {
		t.Fatalf("expected glass edit menu on palette TextInput; texts=%q", tt.Texts())
	}

	// Verify dark theme edit menu is NOT opaque bright white (old default Look).
	img := tt.Image()
	c := img.RGBAAt(int(selectAllR.X+selectAllR.W-6), int(selectAllR.Y+selectAllR.H/2))
	if c.R > 200 && c.G > 200 && c.B > 200 {
		t.Fatalf("dark mode TextInput menu appears opaque white (%+v); expected dark Liquid Glass", c)
	}

	// Clicking 全选 closes the menu cleanly.
	tt.ClickAt(ui.Point{X: selectAllR.X + selectAllR.W/2, Y: selectAllR.Y + selectAllR.H/2})
	settle(tt)
}

func TestGlassTextInputInlineRenameRightClickStaysOpen(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			a, tt := newTestApp(t)
			tt.Resize(1200, 760)
			if dark {
				tt.SetDark(true)
			}
			settle(tt)

			// Trigger inline rename on sidebar document "Ideas".
			if err := tt.RightClick("Ideas"); err != nil {
				t.Fatalf("right-click Ideas: %v", err)
			}
			settle(tt)
			renR, ok := tt.Find("重命名…")
			if !ok {
				t.Fatalf("missing 重命名…; texts=%q", tt.Texts())
			}
			tt.ClickAt(ui.Point{X: renR.X + renR.W/2, Y: renR.Y + renR.H/2})
			settle(tt)
			if a.renaming == "" {
				t.Fatal("expected inline rename to be active")
			}

			inR, ok := tt.Find("名称")
			if !ok {
				t.Fatalf("missing inline rename input; texts=%q", tt.Texts())
			}

			// Right-click inside the rename input: rename must stay open and show the glass edit menu.
			tt.RightClickAt(ui.Point{X: inR.X + 24, Y: inR.Y + inR.H/2})
			settle(tt)
			if a.renaming == "" {
				t.Fatalf("right-clicking inline rename input closed renaming prematurely")
			}
			selectAllR, ok := tt.Find("全选")
			if !ok {
				selectAllR, ok = tt.Find("Select All")
			}
			if !ok {
				t.Fatalf("expected glass edit menu on inline rename input; texts=%q", tt.Texts())
			}

			// Clicking "全选" closes the edit menu and returns focus to the rename input (still open!).
			tt.ClickAt(ui.Point{X: selectAllR.X + selectAllR.W/2, Y: selectAllR.Y + selectAllR.H/2})
			settle(tt)
			if a.renaming == "" {
				t.Fatal("clicking 全选 inside rename edit menu closed inline rename")
			}
			if !tt.Focused("名称") {
				t.Fatal("rename input did not regain focus after clicking 全选")
			}

			// Re-open edit menu and press Escape once: must close ONLY the menu, keeping rename open.
			inR, ok = tt.Find("名称")
			if !ok {
				t.Fatal("rename input disappeared after 全选")
			}
			tt.RightClickAt(ui.Point{X: inR.X + 24, Y: inR.Y + inR.H/2})
			settle(tt)
			if !tt.HasText("全选") && !tt.HasText("Select All") {
				t.Fatalf("edit menu did not re-open; texts=%q", tt.Texts())
			}
			tt.Key(0, ui.KeyEscape)
			settle(tt)
			if a.renaming == "" {
				t.Fatal("first Escape closed inline rename instead of only closing the edit menu")
			}
			if tt.HasText("全选") || tt.HasText("Select All") {
				t.Fatal("Escape did not close the edit menu")
			}

			// Clicking outside the rename box commits and ends renaming as usual.
			tt.ClickAt(ui.Point{X: 700, Y: 320})
			settle(tt)
			if a.renaming != "" {
				t.Fatalf("clicking outside did not end inline rename (renaming=%q)", a.renaming)
			}
		})
	}
}

func TestPlatformRevealLabelAndEnglishTitleCase(t *testing.T) {
	i18n.SetLanguage("zh-Hans")
	t.Cleanup(func() { i18n.SetLanguage("zh-Hans") })

	gotZH := i18n.RevealInFileManager()
	gotDocZH := i18n.RevealDocumentInFileManager()
	switch runtime.GOOS {
	case "darwin":
		if gotZH != "在访达中显示" || gotDocZH != "在访达中显示文档" {
			t.Fatalf("darwin ZH reveal labels = %q, %q", gotZH, gotDocZH)
		}
	case "windows":
		if gotZH != "在资源管理器中显示" || gotDocZH != "在资源管理器中显示文档" {
			t.Fatalf("windows ZH reveal labels = %q, %q", gotZH, gotDocZH)
		}
	default:
		if gotZH != "在文件管理器中显示" || gotDocZH != "在文件管理器中显示文档" {
			t.Fatalf("linux ZH reveal labels = %q, %q", gotZH, gotDocZH)
		}
	}

	i18n.SetLanguage("en")
	gotEN := i18n.RevealInFileManager()
	if runtime.GOOS == "windows" && gotEN != "Show in Explorer" {
		t.Fatalf("windows EN reveal label = %q; want Show in Explorer", gotEN)
	}
	for zh, wantEN := range map[string]string{
		"导入数据":        "Import Data",
		"思维导图":        "Mind Map",
		"页面宽度":        "Page Width",
		"升序排序":        "Sort Ascending",
		"删除属性":        "Delete Property",
		"更改颜色":        "Change Color",
		"折叠此列":        "Collapse Column",
		"重置缩放 (100%)": "Reset Zoom (100%)",
	} {
		if got := i18n.T(zh); got != wantEN {
			t.Errorf("i18n.T(%q) in EN = %q; want %q", zh, got, wantEN)
		}
	}
}

func TestApplyLanguageSyncsMyGoLocale(t *testing.T) {
	t.Cleanup(func() { i18n.SetLanguage("zh-Hans") })

	for _, tc := range []struct {
		name       string
		prefLang   string
		preferred  []string
		wantI18n   string
		wantLocale string
	}{
		{
			name:       "explicit zh overrides stale locale before window exists",
			prefLang:   "zh-Hans",
			preferred:  []string{"en-US"},
			wantI18n:   "zh-Hans",
			wantLocale: "zh-Hans",
		},
		{
			name:       "explicit en sets en locale",
			prefLang:   "en",
			preferred:  []string{"zh-Hans-CN"},
			wantI18n:   "en",
			wantLocale: "en",
		},
		{
			name:       "follow system on Chinese OS clears saved override",
			prefLang:   "",
			preferred:  []string{"zh-Hans-CN", "en-US"},
			wantI18n:   "zh-Hans",
			wantLocale: "",
		},
		{
			name:       "explicit zh-Hant sets zh-Hant locale",
			prefLang:   "zh-Hant",
			preferred:  []string{"en-US"},
			wantI18n:   "zh-Hant",
			wantLocale: "zh-Hant",
		},
		{
			name:       "follow system on Taiwan OS shows Traditional and leaves MyGo to match",
			prefLang:   "",
			preferred:  []string{"zh-TW", "en-US"},
			wantI18n:   "zh-Hant",
			wantLocale: "",
		},
		{
			name:       "follow system on English OS clears saved override",
			prefLang:   "",
			preferred:  []string{"en-US"},
			wantI18n:   "en",
			wantLocale: "",
		},
		{
			name:       "follow system on unsupported OS keeps MyGo aligned with English fallback",
			prefLang:   "",
			preferred:  []string{"ja-JP"},
			wantI18n:   "en",
			wantLocale: "en",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(t)
			var gotLocale string
			called := false
			a.setLocale = func(tag string) {
				called = true
				gotLocale = tag
			}
			a.prefs.Language = tc.prefLang
			a.systemLanguages = tc.preferred
			a.systemLanguage = i18n.Pick(tc.preferred)
			a.applyLanguage()

			if !called {
				t.Fatal("applyLanguage did not call setLocale when wired")
			}
			if got := i18n.Language(); got != tc.wantI18n {
				t.Fatalf("i18n.Language() = %q; want %q", got, tc.wantI18n)
			}
			if gotLocale != tc.wantLocale {
				t.Fatalf("setLocale called with %q; want %q", gotLocale, tc.wantLocale)
			}
		})
	}
}

func TestMarkdownSourceModeAndReadOnlyGlassEditMenu(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1200, 760)
	tt.SetDark(true)
	settle(tt)

	// Switch active document to Markdown Source Mode.
	a.toggleSource()
	settle(tt)
	if a.doc == nil || !a.doc.source {
		t.Fatal("expected Markdown source mode to be active")
	}

	edR, ok := tt.Find("Markdown 源码编辑器")
	if !ok {
		t.Fatalf("missing Markdown 源码编辑器; texts=%q", tt.Texts())
	}

	// Editable source editor opens Liquid Glass edit menu with Cut/Copy/Paste/Select All.
	tt.RightClickAt(ui.Point{X: edR.X + 40, Y: edR.Y + 30})
	settle(tt)
	if !tt.HasText("粘贴") && !tt.HasText("Paste") {
		t.Fatalf("expected editable source editor glass menu to contain Paste; texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	settle(tt)

	// Lock document ReadOnly: right-clicking source editor shows 2-item read-only
	// Liquid Glass menu (Copy + Select All) without Cut/Paste.
	a.doc.ed.SetReadOnly(true)
	a.modelChanged()
	settle(tt)
	tt.RightClickAt(ui.Point{X: edR.X + 40, Y: edR.Y + 30})
	settle(tt)
	if tt.HasText("粘贴") || tt.HasText("Paste") || tt.HasText("剪切") || tt.HasText("Cut") {
		t.Fatalf("read-only source editor menu should omit Cut/Paste; texts=%q", tt.Texts())
	}
	selectAllR, ok := tt.Find("全选")
	if !ok {
		selectAllR, ok = tt.Find("Select All")
	}
	if !ok {
		t.Fatalf("expected Select All in read-only source editor menu; texts=%q", tt.Texts())
	}
	// Verify dark Liquid Glass panel (not unstyled white box).
	c := tt.Image().RGBAAt(int(selectAllR.X+selectAllR.W-6), int(selectAllR.Y+selectAllR.H/2))
	if c.R > 200 && c.G > 200 && c.B > 200 {
		t.Fatalf("read-only source editor menu rendered opaque white (%+v); expected dark Liquid Glass", c)
	}
}

func countMatchingPixels(img *image.RGBA, r ui.Rect, target s.Color) int {
	if img == nil {
		return 0
	}
	b := img.Bounds()
	x0 := max(b.Min.X, int(r.X)+4)
	x1 := min(b.Max.X, int(r.X+r.W)-4)
	y0 := max(b.Min.Y, int(r.Y)+2)
	y1 := min(b.Max.Y, int(r.Y+r.H)-2)
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			dr := int(c.R) - int(target.R)
			dg := int(c.G) - int(target.G)
			db := int(c.B) - int(target.B)
			if dr < 0 {
				dr = -dr
			}
			if dg < 0 {
				dg = -dg
			}
			if db < 0 {
				db = -db
			}
			if dr <= 8 && dg <= 8 && db <= 8 {
				n++
			}
		}
	}
	return n
}

func TestGlassMoreMenuSlidingHighlightPill(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1200, 760)
	tt.SetDark(true)
	a.doc = nil // Reproduce Issue #105: empty space with disabled rows between enabled items.
	settle(tt)

	if err := tt.Click("更多"); err != nil {
		t.Fatalf("open 更多 menu: %v", err)
	}
	settle(tt)

	importR, ok1 := tt.Find("导入数据")
	printR, ok2 := tt.Find("打印…")
	setR, ok3 := tt.Find("设置…")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("missing 更多 menu items: import=%v print=%v set=%v", ok1, ok2, ok3)
	}
	// The sidebar footer also has a "资料库" icon button, so locate the menu's
	// adjacent "资料库" row directly above "设置…" (28 DIP row + 3 DIP gap).
	libR := ui.Rect{X: setR.X, Y: setR.Y - 31, W: setR.W, H: setR.H}

	// Capture baseline before hovering so ClearType subpixel glyph fringes are
	// accounted for exactly while guaranteeing zero residual capsule pixels.
	openImg := tt.Image()

	// Hover 资料库 and settle so we can sample the live neutral highlight capsule color.
	tt.MoveTo(ui.Point{X: libR.X + libR.W/2, Y: libR.Y + libR.H/2})
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	imgLib := tt.Image()
	pillSample := imgLib.RGBAAt(int(libR.X+libR.W/2), int(libR.Y+4))
	if pillSample.R < 50 && pillSample.G < 50 && pillSample.B < 50 {
		t.Fatalf("expected visible neutral highlight capsule on hovered 资料库, sampled %+v", pillSample)
	}
	pillCol := s.RGB(pillSample.R, pillSample.G, pillSample.B)
	baseLib := countMatchingPixels(openImg, libR, pillCol)
	baseSet := countMatchingPixels(openImg, setR, pillCol)
	baseImport := countMatchingPixels(openImg, importR, pillCol)

	// 1. Move to adjacent 设置…: mid-transition (20ms) the capsule glides across the gap,
	// then settles cleanly on 设置… with 资料库 cleared.
	tt.MoveTo(ui.Point{X: setR.X + setR.W/2, Y: setR.Y + setR.H/2})
	tt.Advance(20 * time.Millisecond)
	midImg := tt.Image()
	boundary := ui.Rect{X: libR.X, Y: libR.Y + libR.H - 6, W: libR.W, H: 14}
	if got := countMatchingPixels(midImg, boundary, pillCol); got < 24 {
		t.Fatalf("expected sliding highlight capsule across 资料库/设置… boundary at 20ms, got %d pixels", got)
	}
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	settledImg := tt.Image()
	if got := countMatchingPixels(settledImg, setR, pillCol); got < baseSet+200 {
		t.Fatalf("expected settled capsule on 设置…, got %d matching pixels (baseline %d)", got, baseSet)
	}
	if got := countMatchingPixels(settledImg, libR, pillCol); got > baseLib {
		t.Fatalf("expected 资料库 capsule cleared after settle, got %d matching pixels (baseline %d)", got, baseLib)
	}

	// 2. Leave-to-clear: moving off 设置… onto disabled 打印… clears 设置… immediately
	// so the highlight never sticks while traversing disabled rows.
	tt.MoveTo(ui.Point{X: printR.X + printR.W/2, Y: printR.Y + printR.H/2})
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if got := countMatchingPixels(tt.Image(), setR, pillCol); got > baseSet {
		t.Fatalf("expected 设置… capsule cleared when pointer moved onto disabled 打印…, got %d matching pixels (baseline %d)", got, baseSet)
	}

	// 3. Keyboard navigation works while pointer rests on disabled 打印….
	tt.Key(0, ui.KeyUp)
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if got := countMatchingPixels(tt.Image(), libR, pillCol); got < baseLib+200 {
		t.Fatalf("expected keyboard Up to highlight 资料库 while pointer rests on disabled row, got %d matching pixels (baseline %d)", got, baseLib)
	}

	// 4. Move onto 导入数据 -> opens submenu; hovering submenu item dims parent 导入数据;
	// pressing Left closes submenu and restores bright accent on 导入数据.
	tt.MoveTo(ui.Point{X: importR.X + importR.W/2, Y: importR.Y + importR.H/2})
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	onImport := tt.Image()
	if got := countMatchingPixels(onImport, importR, pillCol); got < baseImport+200 {
		t.Fatalf("expected bright accent capsule on 导入数据, got %d matching pixels (baseline %d)", got, baseImport)
	}
	// The label stays white while the row dims, and depending on the font its
	// edges blend to the capsule color. Look at the row between its label and
	// its chevron, where only the capsule is.
	bare := ui.Rect{X: importR.X + importR.W/2, Y: importR.Y, W: importR.W/2 - 32, H: importR.H}
	bright := countMatchingPixels(onImport, bare, pillCol)
	if bright < 1000 {
		t.Fatalf("expected the capsule to fill 导入数据 beside its label, got %d matching pixels", bright)
	}
	folderR, ok := tt.Find("导入文件夹…")
	if !ok {
		t.Fatalf("missing 导入文件夹… in 导入数据 submenu; texts=%q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: folderR.X + folderR.W/2, Y: folderR.Y + folderR.H/2})
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	subImg := tt.Image()
	if got := countMatchingPixels(subImg, folderR, pillCol); got < 200 {
		t.Fatalf("expected bright accent capsule on submenu item 导入文件夹…, got %d matching pixels", got)
	}
	if got := countMatchingPixels(subImg, bare, pillCol); got > 0 {
		t.Fatalf("expected parent 导入数据 to dim out of bright accent while submenu item is highlighted, got %d pixels (%d while bright)", got, bright)
	}
	tt.Key(0, ui.KeyLeft)
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if got := countMatchingPixels(tt.Image(), importR, pillCol); got < baseImport+200 {
		t.Fatalf("expected 导入数据 to restore bright accent after exiting submenu with Left, got %d matching pixels (baseline %d)", got, baseImport)
	}
}
