package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/egoist/mygo/ui"
)

func rowRect(a *App, rel string) ui.Rect {
	for _, r := range a.rows {
		if r.rel == rel {
			return r.r
		}
	}
	return ui.Rect{}
}

// Resting on a closed folder for 0.45 s previews its documents, newest
// first; typing filters, ↩ opens the one picked, and leaving closes it.
func TestFolderPreview(t *testing.T) {
	a, tt := newTestApp(t)
	a.state.Favorites = nil
	sp := a.state.ActiveSpace()
	os.WriteFile(filepath.Join(sp.Root, "Journal", "Plans.md"), []byte("# Plans\n"), 0o644)
	a.refreshTree()
	sp.SetExpanded("Journal", false)
	settle(tt)
	r := rowRect(a, "Journal")
	tt.MoveTo(ui.Point{X: r.X + 40, Y: r.Y + r.H/2})
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if a.preview.shown != nil {
		t.Fatal("opened before 0.45 s")
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if s := a.preview.shown; s == nil || s.kind != previewFolder || s.rel != "Journal" {
		t.Fatalf("no folder preview: %+v", s)
	}
	if len(a.preview.items) != 2 || a.preview.items[0].rel != "Journal/Plans.md" {
		t.Fatalf("items %+v", a.preview.items)
	}
	if !tt.HasText("Plans") || !tt.Focused("搜索文件夹") {
		t.Fatalf("card: %q", tt.Texts())
	}
	tt.Type("idea")
	tt.Frame()
	if !a.preview.extended || tt.HasText("Plans") {
		t.Fatalf("filter: extended %v, %q", a.preview.extended, tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.doc == nil || a.doc.rel != "Journal/Ideas.md" || !a.preview.closing {
		t.Fatalf("pick: doc %+v closing %v", a.doc, a.preview.closing)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if a.preview.shown != nil {
		t.Fatal("the card did not go")
	}
}

// Leaving the folder and the card closes it after a moment.
func TestPreviewCloses(t *testing.T) {
	a, tt := newTestApp(t)
	a.state.Favorites = nil
	a.state.ActiveSpace().SetExpanded("Journal", false)
	a.sidebarChanged()
	settle(tt)
	r := rowRect(a, "Journal")
	tt.MoveTo(ui.Point{X: r.X + 40, Y: r.Y + r.H/2})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if a.preview.shown == nil {
		t.Fatal("no preview")
	}
	tt.MoveTo(ui.Point{X: r.X + 40, Y: r.Y + 300})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if a.preview.shown != nil {
		t.Fatal("still open after leaving")
	}
}

// A mode shortcut leaves even a folder search kept open by typing.
func TestModeSwitchDismissesFolderPreview(t *testing.T) {
	for _, dest := range []string{"focus", "library", "folded"} {
		t.Run(dest, func(t *testing.T) {
			a, tt := newTestApp(t)
			a.state.Favorites = nil
			a.state.ActiveSpace().SetExpanded("Journal", false)
			a.sidebarChanged()
			settle(tt)
			caretAtEnd(a, tt)
			hoverRow(t, a, tt, "Journal")
			settle(tt)
			tt.Type("idea")
			tt.Frame()
			if !a.preview.extended || !tt.Focused("搜索文件夹") {
				t.Fatal("folder search did not take focus")
			}

			switch dest {
			case "folded":
				tt.Key(ui.Cmd, ui.KeyBackslash)
			case "focus":
				tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
			default:
				tt.Key(ctrlCmd(), ui.KeyS)
			}
			settle(tt)
			if a.preview.shown != nil {
				t.Fatal("the previous sidebar's folder preview is still visible")
			}
			if dest == "focus" {
				if !a.focus || !a.doc.ed.Focused() {
					t.Fatal("the document did not receive focus")
				}
			} else if dest == "library" && (!a.library.open || !tt.Focused("空间")) {
				t.Fatal("the library tab did not receive focus")
			}
		})
	}
}

// Resting on a document shows its thumbnail.
func TestDocPreview(t *testing.T) {
	a, tt := newTestApp(t)
	a.state.Favorites = nil
	a.sidebarChanged()
	settle(tt)
	r := rowRect(a, "Journal/Ideas.md")
	tt.MoveTo(ui.Point{X: r.X + 40, Y: r.Y + r.H/2})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if s := a.preview.shown; s == nil || s.kind != previewDoc || s.rel != "Journal/Ideas.md" {
		t.Fatalf("no document preview: %+v", s)
	}
	// The editor paints its text itself: the thumbnail is a second
	// document surface beside the open one.
	surfaces := 0
	for _, s := range tt.Texts() {
		if s == "文档" {
			surfaces++
		}
	}
	if surfaces < 2 {
		t.Fatalf("no thumbnail: %q", tt.Texts())
	}
}

// Resting on an HTML document with a long excerpt must clip inside the paper
// box and never paint over the footer metadata row below it.
func TestHTMLPreviewDoesNotOverflowFooter(t *testing.T) {
	shortHTML := `<!doctype html><html><head><title>短标题</title></head><body><p>一句话。</p></body></html>`
	longHTML := `<!doctype html><html><head><title>黎曼猜想——素数分布的核心未解问题</title></head><body>` +
		`<p>素数分布的核心未解问题——定义、等价形式与研究现状</p>` +
		`<p>摘要 黎曼猜想由波恩哈德·黎曼于 1859 年提出，断言黎曼 ζ 函数 ζ(s) 的全部非平凡零点都位于复平面上 Re(s) = 1/2 的直线上。这一命题表述极为简洁，却深刻控制着素数计数的误差项。本文梳理 ζ 函数的定义、解析延拓与函数方程，说明零点的对称结构，给出猜想的严格表述及其与素数定理、显式公式的等价联系，并综述主要理论进展与数值验证，最后交代截至定稿时的最新动态与认定状态。</p>` +
		`<p>补充一段足够长的内容确保在 150 DIP 高的缩略纸面里必然产生纵向溢出，测试底部淡出和裁剪效果。</p>` +
		`</body></html>`
	fixedTime := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	render := func(dark bool, html string) (*App, *ui.Tester, ui.Rect) {
		a, tt := newTestApp(t)
		tt.Resize(1000, 620)
		tt.SetDark(dark)
		a.state.Favorites = nil
		sp := a.state.ActiveSpace()
		full := filepath.Join(sp.Root, "Riemann.html")
		if err := os.WriteFile(full, []byte(html), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(full, fixedTime, fixedTime); err != nil {
			t.Fatal(err)
		}
		a.refreshTree()
		settle(tt)
		r := rowRect(a, "Riemann.html")
		tt.MoveTo(ui.Point{X: r.X + 40, Y: r.Y + r.H/2})
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		if s := a.preview.shown; s == nil || s.kind != previewDoc || s.rel != "Riemann.html" {
			t.Fatalf("html preview not shown: %+v", s)
		}
		// Derive the card rect using the same layout formula as previewRect.
		cardH := a.previewHeight()
		cardX := r.X + r.W + rowInset + previewGap
		cardY := max(min(r.Y+r.H/2-cardH/2, 620-previewWindowGap-cardH), previewWindowGap)
		return a, tt, ui.Rect{X: cardX, Y: cardY, W: previewW, H: cardH}
	}

	for _, dark := range []bool{false, true} {
		_, ttShort, rect := render(dark, shortHTML)
		_, ttLong, _ := render(dark, longHTML)
		imgShort := ttShort.Image()
		imgLong := ttLong.Image()
		// Footer starts right under the 8px top margin + 150px paper height.
		footerY0 := int(rect.Y + 8 + previewThumbH)
		footerY1 := int(rect.Y + rect.H)
		x0 := int(rect.X)
		x1 := int(rect.X + rect.W)
		diffs := 0
		for y := footerY0; y < footerY1; y++ {
			for x := x0; x < x1; x++ {
				if imgShort.At(x, y) != imgLong.At(x, y) {
					diffs++
				}
			}
		}
		if diffs > 0 {
			t.Fatalf("dark=%v: long HTML preview bled %d differing pixels into footer area (%d..%d, %d..%d)", dark, diffs, x0, x1, footerY0, footerY1)
		}
	}
}

// TestPreviewSnapshot renders both cards in a light, a dark and a pink
// space, for review.
func TestPreviewSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render the previews")
	for _, look := range []string{"light", "dark", "pink"} {
		for _, kind := range []string{"folder", "doc", "html"} {
			t.Run(look+"-"+kind, func(t *testing.T) {
				a, tt := newTestApp(t)
				tt.Resize(1000, 620)
				tt.SetDark(look == "dark")
				a.state.Favorites = nil
				sp := a.state.ActiveSpace()
				if look == "pink" {
					sp.SetTheme(space.NewTheme(1))
				}
				for _, n := range []string{"Journal/周报.md", "Journal/Roadmap.md", "Journal/读书笔记.md"} {
					os.WriteFile(filepath.Join(sp.Root, n), []byte("# "+filepath.Base(n)+"\n\n今天写一点东西，记录想法。\n\n- 一\n- 二\n"), 0o644)
				}
				os.WriteFile(filepath.Join(sp.Root, "黎曼猜想_workbuddy.html"), []byte(`<!doctype html><html><head><title>黎曼猜想——素数分布的核心未解问题</title></head><body><p>素数分布的核心未解问题——定义、等价形式与研究现状</p><p>摘要 黎曼猜想由波恩哈德·黎曼于 1859 年提出，断言黎曼 ζ 函数 ζ(s) 的全部非平凡零点都位于复平面上 Re(s) = 1/2 的直线上。这一命题表述极为简洁，却深刻控制着素数计数的误差项。本文梳理 ζ 函数的定义、解析延拓与函数方程，说明零点的对称结构，给出猜想的严格表述及其与素数定理、显式公式的等价联系，并综述主要理论进展与数值验证，最后交代截至定稿时的最新动态与认定状态。</p></body></html>`), 0o644)
				a.refreshTree()
				rel := "Welcome.md"
				switch kind {
				case "folder":
					sp.SetExpanded("Journal", false)
					rel = "Journal"
				case "html":
					rel = "黎曼猜想_workbuddy.html"
				}
				settle(tt)
				r := rowRect(a, rel)
				tt.MoveTo(ui.Point{X: r.X + 40, Y: r.Y + r.H/2})
				tt.Frame()
				tt.Advance(time.Second)
				tt.Frame()
				tt.Advance(time.Second)
				tt.Frame()
				writePNG(t, filepath.Join(dir, "preview-"+look+"-"+kind+".png"), tt.Image())
			})
		}
	}
}

// Switching to another space (including External Space's sibling folder view)
// or starting a sideways swipe must immediately dismiss any open preview and
// clear stale hover state.
func TestSpaceSwitchImmediatelyDismissesPreview(t *testing.T) {
	openDocPreview := func(t *testing.T, a *App, tt *ui.Tester, rel string) ui.Rect {
		t.Helper()
		r := rowRect(a, rel)
		if r.W == 0 {
			t.Fatalf("row %q not found", rel)
		}
		tt.MoveTo(ui.Point{X: r.X + 40, Y: r.Y + r.H/2})
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		if a.preview.shown == nil || a.preview.shown.kind != previewDoc || a.preview.shown.rel != rel {
			t.Fatalf("expected doc preview for %q, got %+v", rel, a.preview.shown)
		}
		return r
	}

	t.Run("regular-to-external-folder", func(t *testing.T) {
		a, tt := newTestApp(t)
		a.state.Favorites = nil
		a.sidebarChanged()
		settle(tt)

		extDir := t.TempDir()
		extFile := filepath.Join(extDir, "External.md")
		if err := os.WriteFile(extFile, []byte("# External\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(extDir, "Sibling.md"), []byte("# Sibling\n"), 0o600)

		a.prefs.ExternalSiblingFolder = true
		if !a.openSystemFile(extFile) {
			t.Fatal("openSystemFile failed")
		}
		settle(tt)
		regular := a.state.Spaces[0]
		a.switchSpace(regular.ID)
		settle(tt)

		r := openDocPreview(t, a, tt, "Journal/Ideas.md")
		// Switch to External Space without moving the pointer off the old row.
		a.switchSpace(space.ExternalID)
		tt.Frame()
		if a.preview.shown != nil || a.preview.hover != nil || a.preview.resting != nil {
			t.Fatalf("preview lingered after switching to external space: shown=%+v hover=%+v resting=%+v", a.preview.shown, a.preview.hover, a.preview.resting)
		}
		tt.Advance(600 * time.Millisecond)
		tt.MoveTo(ui.Point{X: r.X + 40, Y: r.Y + r.H/2})
		tt.Advance(600 * time.Millisecond)
		tt.Frame()
		if a.preview.shown != nil {
			t.Fatalf("old space preview reappeared in external space: %+v", a.preview.shown)
		}
	})

	t.Run("regular-to-regular", func(t *testing.T) {
		a, tt := newTestApp(t)
		a.state.Favorites = nil
		dirB := t.TempDir()
		if err := os.WriteFile(filepath.Join(dirB, "Beta.md"), []byte("# Beta\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		spB := a.state.Add("Beta", dirB)
		a.sidebarChanged()
		settle(tt)

		openDocPreview(t, a, tt, "Journal/Ideas.md")
		a.switchSpace(spB.ID)
		tt.Frame()
		if a.preview.shown != nil || a.preview.hover != nil {
			t.Fatalf("preview lingered after switching to regular space: shown=%+v hover=%+v", a.preview.shown, a.preview.hover)
		}
		if a.preview.resting != nil && a.preview.resting.space != spB {
			t.Fatalf("stale resting target from previous space: %+v", a.preview.resting)
		}
	})

	t.Run("extended-folder-preview-to-other-space", func(t *testing.T) {
		a, tt := newTestApp(t)
		a.state.Favorites = nil
		spB := a.state.Add("Beta", t.TempDir())
		a.state.ActiveSpace().SetExpanded("Journal", false)
		a.sidebarChanged()
		settle(tt)

		hoverRow(t, a, tt, "Journal")
		settle(tt)
		tt.Type("idea")
		tt.Frame()
		if !a.preview.extended || a.preview.shown == nil {
			t.Fatal("extended folder preview did not open")
		}

		a.switchSpace(spB.ID)
		tt.Frame()
		if a.preview.shown != nil || a.preview.extended {
			t.Fatalf("extended folder preview lingered after space switch: shown=%+v extended=%v", a.preview.shown, a.preview.extended)
		}
	})

	t.Run("swipe-gesture-dismisses-preview", func(t *testing.T) {
		a, tt := newTestApp(t)
		a.state.Favorites = nil
		a.state.Add("Beta", t.TempDir())
		a.sidebarChanged()
		settle(tt)

		openDocPreview(t, a, tt, "Journal/Ideas.md")
		if !a.pagerScroll(ui.ScrollEvent{DX: 12, DY: 0, Precise: true}, a.now) {
			t.Fatal("expected pagerScroll to enter horizontal swipe")
		}
		if !a.pager.moving() {
			t.Fatal("expected pager to be moving")
		}
		tt.Frame()
		if a.preview.shown != nil || a.preview.hover != nil {
			t.Fatalf("preview remained visible during swipe: shown=%+v hover=%+v", a.preview.shown, a.preview.hover)
		}
	})
}

// A menu without room below its row opens above the pointer, which then still
// rests on the row.
func TestNoPreviewOverTheMenuOfARow(t *testing.T) {
	a, tt := newTestApp(t)
	a.state.Favorites = nil
	sp := a.state.ActiveSpace()
	for i := range 14 {
		if err := os.WriteFile(filepath.Join(sp.Root, "Journal", fmt.Sprintf("Plan %02d.md", i)), []byte("# Plan\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a.refreshTree()
	settle(tt)
	over := func(rel string) ui.Point {
		r := rowRect(a, rel)
		return ui.Point{X: r.X + 40, Y: r.Y + r.H/2}
	}
	for _, rests := range []time.Duration{0, 200 * time.Millisecond, time.Second} {
		// The preview of the row before is still there.
		tt.MoveTo(over("Journal/Plan 02.md"))
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		if a.preview.shown == nil {
			t.Fatal("no preview")
		}
		tt.MoveTo(over("Journal/Plan 09.md"))
		tt.Advance(rests)
		tt.RightClickAt(over("Journal/Plan 09.md"))
		for range 60 {
			tt.Advance(33 * time.Millisecond)
			tt.Frame()
		}
		if last, ok := tt.Find("移到废纸篓"); !ok || last.Y > over("Journal/Plan 09.md").Y {
			t.Fatalf("the menu is not above the row: %+v", last)
		}
		if a.preview.shown != nil {
			t.Errorf("after %v there is a preview beside the menu", rests)
		}
		tt.Key(0, ui.KeyEscape)
		tt.MoveTo(ui.Point{X: 700, Y: 700})
		tt.Advance(time.Second)
		tt.Frame()
	}
}

// What takes the keys while a preview is shown keeps them when the preview
// goes.
func TestPreviewLeavesTheKeysWhereTheyAre(t *testing.T) {
	for _, tc := range []struct{ name, rel string }{{"document", "Journal/Ideas.md"}, {"folder", "Journal"}} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := newTestApp(t)
			a.state.Favorites = nil
			a.state.ActiveSpace().SetExpanded("Journal", tc.name == "document")
			a.sidebarChanged()
			settle(tt)
			caretAtEnd(a, tt)
			hoverRow(t, a, tt, tc.rel)
			tt.Advance(time.Second)
			tt.Frame()
			if a.preview.shown == nil {
				t.Fatal("no preview")
			}
			tt.Key(ui.Cmd, ui.KeyK)
			for range 20 {
				tt.Advance(33 * time.Millisecond)
				tt.Frame()
			}
			before := a.doc.ed.Text()
			tt.Type("x")
			settle(tt)
			if a.palette.query != "x" || a.doc.ed.Text() != before {
				t.Errorf("the command bar has %q, the document %q", a.palette.query, a.doc.ed.Text())
			}
			tt.Key(0, ui.KeyEscape)
			settle(tt)
			if a.palette.open {
				t.Fatal("the command bar is still open")
			}
			if tc.name == "document" && !a.doc.ed.Focused() {
				t.Error("the document does not get the keys back")
			}
		})
	}
}
