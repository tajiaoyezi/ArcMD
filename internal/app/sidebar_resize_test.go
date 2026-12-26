package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

func nearWidth(got, want float32) bool {
	d := got - want
	if d < 0 {
		d = -d
	}
	return d <= 1
}

func sidebarEdge(t *testing.T, tt *ui.Tester) float32 {
	t.Helper()
	back, ok := tt.Find("后退")
	if !ok {
		t.Fatal("back button not found")
	}
	return back.X
}

func TestSidebarDragResizeClampResetPeekAndLibrary(t *testing.T) {
	if prefs.DefaultSidebarWidth != float32(sidebarWidth) {
		t.Fatalf("prefs default %v and sidebarWidth %v disagree", prefs.DefaultSidebarWidth, sidebarWidth)
	}
	a, tt := newTestApp(t)
	a.setTopTabsOnFold(false)
	tt.Resize(1200, 760)
	if err := vault.Write(root(a), "report-engine-unified-extra.md", "# 长文件名\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	tt.Frame()

	if got := sidebarEdge(t, tt); !nearWidth(got, sidebarWidth) {
		t.Fatalf("default edge = %v, want %v", got, sidebarWidth)
	}
	row, ok := tt.Find("report-engine-unified-extra")
	if !ok {
		t.Fatal("long file name not listed")
	}
	rowBefore := row.X + row.W

	h, ok := tt.Find("调整侧边栏宽度")
	if !ok {
		t.Fatalf("resize handle missing: %q", tt.Texts())
	}
	if !nearWidth(h.X+h.W/2, sidebarWidth) {
		t.Fatalf("handle center = %v, want the sidebar edge %v (%+v)", h.X+h.W/2, sidebarWidth, h)
	}
	hx, hy := h.X+h.W/2, h.Y+h.H/2
	tt.Press(ui.Point{X: hx, Y: hy}, 0)
	tt.MoveTo(ui.Point{X: hx + 80, Y: hy})
	tt.Frame()
	if !a.sidebarResize.dragging {
		t.Fatal("expected an active sidebar drag")
	}
	if got := sidebarEdge(t, tt); !nearWidth(got, 310) {
		t.Fatalf("width during drag = %v, want 310 (1:1)", got)
	}
	wider, ok := tt.Find("report-engine-unified-extra")
	if !ok || wider.X+wider.W <= rowBefore+40 {
		t.Fatalf("file row did not grow with the sidebar: before %v after %+v", rowBefore, wider)
	}
	tt.Release(ui.Point{X: hx + 80, Y: hy})
	tt.Frame()
	if a.sidebarResize.dragging {
		t.Fatal("drag still active after release")
	}
	if a.prefs.SidebarWidth != 310 || !nearWidth(sidebarEdge(t, tt), 310) {
		t.Fatalf("after release prefs=%v edge=%v, want 310", a.prefs.SidebarWidth, sidebarEdge(t, tt))
	}
	saved, err := prefs.Store{Path: a.prefStore.Path}.Load()
	if err != nil || saved.SidebarWidth != 310 {
		t.Fatalf("saved sidebar width = %v err=%v", saved.SidebarWidth, err)
	}
	reloaded, err := New(a.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.sidebarPreferredWidth(); got != 310 {
		t.Fatalf("reloaded width = %v, want 310", got)
	}

	// Drag past the minimum, including a small reverse so the clamp sticks.
	h, _ = tt.Find("调整侧边栏宽度")
	hx, hy = h.X+h.W/2, h.Y+h.H/2
	tt.Press(ui.Point{X: hx, Y: hy}, 0)
	tt.MoveTo(ui.Point{X: hx - 400, Y: hy})
	tt.MoveTo(ui.Point{X: hx - 390, Y: hy})
	tt.Frame()
	if got := sidebarEdge(t, tt); !nearWidth(got, prefs.MinSidebarWidth) {
		t.Fatalf("min clamp = %v, want %v", got, prefs.MinSidebarWidth)
	}
	tt.Release(ui.Point{X: hx - 390, Y: hy})
	tt.Frame()
	if a.prefs.SidebarWidth != prefs.MinSidebarWidth {
		t.Fatalf("saved min = %v", a.prefs.SidebarWidth)
	}

	// Drag past the maximum. At 1200 the document reserve still allows 480.
	h, _ = tt.Find("调整侧边栏宽度")
	hx, hy = h.X+h.W/2, h.Y+h.H/2
	tt.Press(ui.Point{X: hx, Y: hy}, 0)
	tt.MoveTo(ui.Point{X: hx + 900, Y: hy})
	tt.Frame()
	if got := sidebarEdge(t, tt); !nearWidth(got, prefs.MaxSidebarWidth) {
		t.Fatalf("max clamp = %v, want %v", got, prefs.MaxSidebarWidth)
	}
	tt.Release(ui.Point{X: hx + 900, Y: hy})
	tt.Frame()
	if a.prefs.SidebarWidth != prefs.MaxSidebarWidth {
		t.Fatalf("saved max = %v", a.prefs.SidebarWidth)
	}

	// A shorter window stops the sidebar before the document is squeezed away.
	tt.Resize(900, 720)
	tt.Frame()
	tt.Advance(slide + 50*time.Millisecond)
	tt.Frame()
	if a.folded() {
		t.Fatal("sidebar folded at 900")
	}
	want := float32(900) - sidebarMinDocWidth
	if got := sidebarEdge(t, tt); !nearWidth(got, want) {
		t.Fatalf("window clamp = %v, want %v", got, want)
	}
	doc, ok := tt.Find("文档")
	if !ok || doc.W < sidebarMinDocWidth-80 {
		t.Fatalf("document squeezed: %+v", doc)
	}
	tt.Resize(1200, 760)
	tt.Frame()
	tt.Advance(slide + 50*time.Millisecond)
	tt.Frame()
	if !nearWidth(sidebarEdge(t, tt), prefs.MaxSidebarWidth) {
		t.Fatalf("width did not return to the saved max: %v", sidebarEdge(t, tt))
	}

	// An open assistant is reserved as well, so the two panels cannot meet.
	a.toggleQA()
	tt.Frame()
	tt.Advance(slide)
	tt.Frame()
	h, ok = tt.Find("调整侧边栏宽度")
	if !ok {
		t.Fatal("handle missing while the assistant is open")
	}
	hx, hy = h.X+h.W/2, h.Y+h.H/2
	tt.Press(ui.Point{X: hx, Y: hy}, 0)
	tt.MoveTo(ui.Point{X: hx + 800, Y: hy})
	tt.Frame()
	want = 1200 - sidebarMinDocWidth - qaWidth
	if got := sidebarEdge(t, tt); !nearWidth(got, want) {
		t.Fatalf("assistant reserve = %v, want %v", got, want)
	}
	tt.Release(ui.Point{X: hx + 800, Y: hy})
	tt.Frame()
	a.toggleQA()
	tt.Frame()
	tt.Advance(slide)
	tt.Frame()

	// Double-click restores 230 and forgets the saved width.
	h, _ = tt.Find("调整侧边栏宽度")
	hx, hy = h.X+h.W/2, h.Y+h.H/2
	tt.ClickAt(ui.Point{X: hx, Y: hy})
	tt.Advance(50 * time.Millisecond)
	tt.ClickCount(ui.Point{X: hx, Y: hy}, 2)
	tt.Frame()
	if !nearWidth(sidebarEdge(t, tt), sidebarWidth) || a.prefs.SidebarWidth != 0 || a.prefs.EffectiveSidebarWidth() != prefs.DefaultSidebarWidth {
		t.Fatalf("double-click reset: edge=%v prefs=%v", sidebarEdge(t, tt), a.prefs.SidebarWidth)
	}

	// Keyboard nudge, then the command bar restores the default.
	h, _ = tt.Find("调整侧边栏宽度")
	tt.ClickAt(ui.Point{X: h.X + h.W/2, Y: h.Y + h.H/2})
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !nearWidth(sidebarEdge(t, tt), sidebarWidth+sidebarNudge) {
		t.Fatalf("right arrow = %v, want %v", sidebarEdge(t, tt), sidebarWidth+sidebarNudge)
	}
	a.openPalette()
	tt.Frame()
	tt.Type("侧边栏")
	tt.Frame()
	if err := tt.Click("侧边栏：恢复默认宽度"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.prefs.SidebarWidth != 0 || !nearWidth(sidebarEdge(t, tt), sidebarWidth) {
		t.Fatalf("palette reset: edge=%v prefs=%v", sidebarEdge(t, tt), a.prefs.SidebarWidth)
	}

	// The floating peek uses the saved width and does not push the document.
	a.setSidebarWidth(360)
	tt.Frame()
	tt.Click("收起侧边栏")
	tt.Advance(slide)
	tt.Frame()
	if !a.folded() {
		t.Fatal("collapse did not fold the sidebar")
	}
	if _, ok := tt.Find("调整侧边栏宽度"); ok {
		t.Fatal("resize handle visible while the sidebar is folded")
	}
	foldedDoc, ok := tt.Find("文档路径")
	if !ok {
		t.Fatal("document path missing while folded")
	}
	tt.MoveTo(ui.Point{X: 3, Y: 400})
	tt.Advance(time.Second)
	if !a.peek {
		t.Fatal("edge hover did not open the peek")
	}
	pin, ok := tt.Find("固定侧边栏")
	if !ok || pin.X < 280 || pin.X > 360 {
		t.Fatalf("peek did not use the saved width: %+v", pin)
	}
	if path, ok := tt.Find("文档路径"); !ok || path != foldedDoc {
		t.Fatalf("peek moved the document: %+v -> %+v", foldedDoc, path)
	}
	tt.MoveTo(ui.Point{X: 900, Y: 400})
	tt.Advance(time.Second)
	if a.peek {
		t.Fatal("peek stayed open after the pointer left")
	}
	tt.Key(ui.Cmd, ui.KeyBackslash)
	tt.Advance(slide)
	tt.Frame()
	if a.folded() || !nearWidth(sidebarEdge(t, tt), 360) {
		t.Fatalf("unfold did not restore 360: folded=%v edge=%v", a.folded(), sidebarEdge(t, tt))
	}

	// Library mode keeps its own width and has no file-sidebar handle.
	a.openLibrary(libSpaces)
	tt.Frame()
	tt.Advance(slide)
	tt.Frame()
	if _, ok := tt.Find("调整侧边栏宽度"); ok {
		t.Fatal("resize handle visible in the library")
	}
	if got := sidebarEdge(t, tt); got < libraryRail+libraryList-1 {
		t.Fatalf("library width = %v, want at least %v", got, libraryRail+libraryList)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(slide)
	tt.Frame()
	if a.library.open || !nearWidth(sidebarEdge(t, tt), 360) {
		t.Fatalf("leaving the library: open=%v edge=%v", a.library.open, sidebarEdge(t, tt))
	}

	a.openSettings(tabAppearance)
	tt.Frame()
	scrollSettingsTo(t, tt, "恢复默认外观")
	if err := tt.Click("恢复默认外观"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.prefs.SidebarWidth != 0 || a.prefs.EffectiveSidebarWidth() != prefs.DefaultSidebarWidth {
		t.Fatalf("appearance reset kept sidebar width %v", a.prefs.SidebarWidth)
	}
}

func TestWideSidebarDelaysAutoUnfold(t *testing.T) {
	a, tt := newTestApp(t)
	a.setTopTabsOnFold(false)
	tt.Frame()
	a.setSidebarWidth(400)
	tt.Frame()
	if a.folded() || !nearWidth(sidebarEdge(t, tt), 400) {
		t.Fatalf("setup: folded=%v edge=%v", a.folded(), sidebarEdge(t, tt))
	}
	tt.Resize(840, 720)
	tt.Frame()
	tt.Advance(slide + 50*time.Millisecond)
	tt.Frame()
	if !a.folded() {
		t.Fatal("expected the sidebar to fold below 900")
	}
	// 1200 is wide enough for the default 230 sidebar, but not for 400.
	tt.Resize(1200, 720)
	tt.Frame()
	tt.Advance(slide + 50*time.Millisecond)
	tt.Frame()
	if !a.folded() {
		t.Fatal("wide sidebar unfolded at 1200 and would squeeze the document")
	}
	tt.Resize(1400, 720)
	tt.Frame()
	tt.Advance(slide + 50*time.Millisecond)
	tt.Frame()
	if a.folded() || !nearWidth(sidebarEdge(t, tt), 400) {
		t.Fatalf("unfold at 1400: folded=%v edge=%v", a.folded(), sidebarEdge(t, tt))
	}
}

func TestSidebarResizeReflowsFavoriteTiles(t *testing.T) {
	a, tt := newTestApp(t)
	a.setTopTabsOnFold(false)
	sp := a.state.ActiveSpace()
	a.state.Favorites = nil
	for _, name := range []string{"First", "Second", "Third", "Fourth"} {
		rel := name + ".md"
		if err := vault.Write(sp.Root, rel, "# "+name+"\n"); err != nil {
			t.Fatal(err)
		}
		a.state.ToggleFavorite(sp.ID, rel)
	}
	a.refreshTree()
	tt.Frame()
	tile := func(name string) ui.Rect {
		t.Helper()
		info, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("favorite %q is missing", name)
		}
		return info.Bounds
	}
	if tile("Fourth").Y <= tile("First").Y {
		t.Fatal("four favorites should start on two rows")
	}

	h, ok := tt.Find("调整侧边栏宽度")
	if !ok {
		t.Fatal("resize handle is missing")
	}
	start := ui.Point{X: h.X + h.W/2, Y: h.Y + h.H/2}
	end := ui.Point{X: start.X + 130, Y: start.Y}
	tt.Press(start, 0)
	tt.MoveTo(end)
	tt.Advance(slide)
	tt.Frame()
	first, fourth := tile("First"), tile("Fourth")
	if !nearWidth(first.Y, fourth.Y) || !nearWidth(fourth.X+fourth.W, end.X-10) {
		t.Fatalf("four favorites should fill one row during the drag: first=%+v fourth=%+v", first, fourth)
	}
	tt.Release(end)
	tt.ClickAt(ui.Point{X: fourth.X + fourth.W - 6, Y: fourth.Y + fourth.H/2})
	tt.Frame()
	if a.doc == nil || a.doc.rel != "Fourth.md" {
		t.Fatal("clicking the last tile at its new position did not open Fourth.md")
	}
}

func TestSidebarClampedClickPreservesPreferredWidth(t *testing.T) {
	a, tt := newTestApp(t)
	a.setTopTabsOnFold(false)
	a.setSidebarWidth(prefs.MaxSidebarWidth)
	tt.Resize(900, 760)
	tt.Advance(slide)
	tt.Frame()
	h, ok := tt.Find("调整侧边栏宽度")
	if !ok || !nearWidth(h.X+h.W/2, 900-sidebarMinDocWidth) {
		t.Fatalf("expected the resize handle at the window limit, got %+v", h)
	}
	tt.ClickAt(ui.Point{X: h.X + h.W/2, Y: h.Y + h.H/2})
	tt.Key(0, ui.KeyRight)
	tt.Resize(1200, 760)
	tt.Advance(slide)
	tt.Frame()
	if got := sidebarEdge(t, tt); !nearWidth(got, prefs.MaxSidebarWidth) {
		t.Fatalf("a click or a nudge against the limit replaced the saved width: got %v, want %v", got, prefs.MaxSidebarWidth)
	}
}

func TestSidebarResizeSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render the sidebar resize")
	a, tt := newTestApp(t)
	a.setTopTabsOnFold(false)
	if err := vault.Write(root(a), "report-engine-unified-extra.md", "# 长文件名\n\n正文。\n"); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root(a), "capability_skill_skill.md", "# 技能\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.setSidebarWidth(360)
	tt.Resize(1280, 800)
	tt.Frame()
	if h, ok := tt.Find("调整侧边栏宽度"); ok {
		tt.MoveTo(ui.Point{X: h.X + h.W/2, Y: 420})
		tt.Frame()
	}
	f, err := os.Create(filepath.Join(dir, "sidebar-resized.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

// The edge is as high as the window, so there is no room for its tip above or
// below it.
func TestSidebarEdgeTipIsReadable(t *testing.T) {
	a, tt := newTestApp(t)
	settle(tt)
	edge := a.sidebarPaneWidth()
	for _, y := range []float32{300, 60, 700} {
		tt.MoveTo(ui.Point{X: 600, Y: 400})
		tt.Advance(2 * time.Second)
		tt.MoveTo(ui.Point{X: edge, Y: y})
		tt.Advance(2 * time.Second)
		tip, shown := tt.AccessByRole(ui.RoleTooltip, "")
		if !shown {
			t.Fatalf("no tip at %v", y)
		}
		if r := tip.Bounds; r.H < 20 || r.X < edge || r.Y < 0 || r.Y+r.H > 800 || r.Y > y+r.H || r.Y+r.H < y-r.H {
			t.Errorf("with the pointer at %v the tip is at %+v", y, r)
		}
	}
}
