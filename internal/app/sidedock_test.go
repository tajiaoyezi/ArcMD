package app

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/egoist/mygo/ui"
)

// sideParts returns where the parts of the panel are, in the window.
func (d *gitDemo) sideParts() (at [sideParts]ui.Rect) {
	d.t.Helper()
	l := d.a.side.layout
	if l == nil {
		d.t.Fatal("the panel does not show")
	}
	origin := l.layer.Bounds()
	for i, r := range l.at {
		at[i] = ui.Rect{X: origin.X + r.X, Y: origin.Y + r.Y, W: r.W, H: r.H}
	}
	return at
}

// paper returns where the document's card is.
func (d *gitDemo) paper() ui.Rect {
	d.t.Helper()
	n, ok := d.tt.AccessNamed("文档")
	if !ok {
		d.t.Fatal("the document does not show")
	}
	// The card has a rim of 1 around the page.
	return ui.Rect{X: n.Bounds.X - 1, Y: n.Bounds.Y - 1, W: n.Bounds.W + 2, H: n.Bounds.H + 2}
}

func isNear(a, b float32) bool { return math.Abs(float64(a-b)) < 1 }

// isAt fails unless the panel is at the place and the document next to it.
func (d *gitDemo) isAt(place string) {
	d.t.Helper()
	at, doc := d.sideParts(), d.paper()
	list := at[sideTimeline]
	if d.a.gitPanel.snap.IsRepo && (list.W < 200 || list.H < 60) {
		d.t.Fatalf("the versions have no room: %+v", list)
	}
	if place == prefs.PanelBottom {
		if list.Y < doc.Y+doc.H || at[sideTitle].Y < doc.Y+doc.H || at[sideChanges].X < list.X+list.W || !isNear(at[sideTitle].X, list.X) {
			d.t.Fatalf("expected the panel below the document %+v, got %+v", doc, at)
		}
	} else if list.X < doc.X+doc.W || at[sideChanges].Y < list.Y+list.H || at[sideTitle].X < doc.X+doc.W {
		d.t.Fatalf("expected the panel beside the document %+v, got %+v", doc, at)
	}
}

func newSideDemo(t *testing.T) *gitDemo {
	t.Helper()
	d := newGitDemo(t)
	d.tt.Resize(1360, 820)
	d.changes(4)
	return d
}

func TestSidePanelTakesEverythingAlong(t *testing.T) {
	d := newSideDemo(t)
	d.show()
	d.isAt(sideRight)
	d.click("更新灰度范围")
	d.has("确认过：先开放 10%，两天没有严重问题再放大。")
	d.fill("提交说明", "整理纪要")
	d.tt.Key(0, ui.KeyLeft)
	d.tt.Key(0, ui.KeyLeft)

	// The push that runs meanwhile goes on.
	var works []func() func()
	d.a.gitPanel.background = func(w func() func()) { works = append(works, w) }
	d.a.gitPush()
	d.tt.Frame()
	d.has("正在推送…")

	for _, place := range []string{prefs.PanelBottom, sideRight, prefs.PanelBottom} {
		saved := ""
		if place == prefs.PanelBottom {
			saved = place
		}
		d.a.gitPanel.message.Focus()
		d.tt.Frame()
		d.a.switchSidePlace()
		d.tt.Frame()
		// It takes text on the way too.
		d.tt.Type("周")
		d.settle()
		d.isAt(place)
		if d.a.prefs.PanelPlace != saved {
			t.Fatalf("expected %q saved, got %q", saved, d.a.prefs.PanelPlace)
		}
		d.has("确认过：先开放 10%，两天没有严重问题再放大。", "正在推送…")
	}
	if got := d.a.gitPanel.commitMsg; got != "整理周周周纪要" {
		t.Fatalf("expected the text to go on where the caret was, got %q", got)
	}

	d.a.gitPanel.background = nil
	for _, work := range works {
		work()()
	}
	settleGit(d.tt)
	d.lacks("正在推送…")
	if d.remoteHead("main") != d.a.gitPanel.snap.HeadHash {
		t.Fatal("expected the push to have gone on")
	}
}

func TestSidePanelButtonMovesIt(t *testing.T) {
	d := newSideDemo(t)
	d.show()
	d.click("更新灰度范围")
	d.press("移到下边")
	d.settle()
	d.isAt(prefs.PanelBottom)
	d.lacks("移到下边")

	// The tabs are in the title row, and the version that was open is in view.
	at := d.sideParts()
	tab := d.spot("动态")
	if title := at[sideTitle]; tab.Y < title.Y || tab.Y > title.Y+title.H {
		t.Fatalf("expected the tabs in the title row %+v, got %v", title, tab)
	}
	if row, list := d.spot("更新灰度范围"), at[sideTimeline]; row.Y < list.Y || row.Y > list.Y+list.H {
		t.Fatalf("the open version left the view: %v is not in %+v", row, list)
	}
	doc := d.paper()
	if !isNear(doc.X+doc.W, 1360-sideMargin) {
		t.Fatalf("expected the document at its full width, got %+v", doc)
	}

	d.press("移到右边")
	d.settle()
	d.isAt(sideRight)
	if tab, list := d.spot("动态"), d.sideParts()[sideTimeline]; tab.Y < list.Y || tab.Y > list.Y+list.H {
		t.Fatalf("expected the tabs in the card %+v, got %v", list, tab)
	}
}

func TestSidePanelShowsConflictsSideBySide(t *testing.T) {
	d := newGitDemo(t)
	d.tt.Resize(1360, 820)
	d.a.prefs.PanelPlace = prefs.PanelBottom
	d.conflict()
	d.show()
	first, second := d.spot("解决「周会纪要」的冲突"), d.spot("解决「首页截图.png」的冲突")
	if !isNear(first.Y, second.Y) || second.X-first.X < 200 {
		t.Fatalf("expected the two cards side by side, got %v and %v", first, second)
	}
	d.press("移到右边")
	d.settle()
	first, second = d.spot("解决「周会纪要」的冲突"), d.spot("解决「首页截图.png」的冲突")
	if !isNear(first.X, second.X) || second.Y-first.Y < 40 {
		t.Fatalf("expected one card below the other, got %v and %v", first, second)
	}
}

func TestSidePanelSizes(t *testing.T) {
	d := newSideDemo(t)
	d.show()
	grip := func() ui.Point {
		t.Helper()
		n, ok := d.tt.AccessNamed("调整面板大小")
		if !ok || n.Role != ui.RoleSplitter {
			t.Fatal("no edge to drag")
		}
		return n.Bounds.Center()
	}
	width := func() float32 { return d.sideParts()[sideTimeline].W }
	height := func() float32 { return 820 - d.sideParts()[sideTitle].Y + sideMargin }
	saved := func(w, h float32) {
		t.Helper()
		if p := d.a.prefs; p.GitPanelWidth != w || p.GitPanelHeight != h {
			t.Fatalf("expected %v and %v saved, got %v and %v", w, h, p.GitPanelWidth, p.GitPanelHeight)
		}
	}
	drag := func(dx, dy float32) {
		at := grip()
		d.tt.Drag(at, ui.Point{X: at.X + dx, Y: at.Y + dy})
		d.settle()
	}

	drag(-110, 0)
	if width() != 530 {
		t.Fatalf("expected 530 wide, got %v", width())
	}
	saved(530, 0)
	if doc := d.paper(); !isNear(doc.X+doc.W+sideDocGap, d.sideParts()[sideTimeline].X) {
		t.Fatalf("expected the document next to the panel, got %+v", doc)
	}
	drag(-400, 0)
	if doc := d.paper(); !isNear(doc.W, sideMinDoc) {
		t.Fatalf("expected the document to keep %v, got %v", sideMinDoc, doc.W)
	}
	drag(900, 0)
	if width() != prefs.MinGitPanelWidth {
		t.Fatalf("expected the least width, got %v", width())
	}

	d.press("移到下边")
	d.settle()
	if height() != prefs.DefaultGitPanelHeight {
		t.Fatalf("expected the height by itself, got %v", height())
	}
	drag(0, -90)
	if height() != 400 {
		t.Fatalf("expected 400 high, got %v", height())
	}
	saved(prefs.MinGitPanelWidth, 400)
	d.press("移到右边")
	d.settle()
	if width() != prefs.MinGitPanelWidth {
		t.Fatalf("expected the width kept, got %v", width())
	}

	// A double click goes back to the size it had at first, smoothly.
	at := grip()
	d.tt.ClickCount(at, 1)
	d.tt.ClickCount(at, 2)
	d.tt.Advance(80 * time.Millisecond)
	if w := width(); w <= prefs.MinGitPanelWidth || w >= prefs.DefaultGitPanelWidth {
		t.Fatalf("expected it on its way, got %v", w)
	}
	d.settle()
	if width() != prefs.DefaultGitPanelWidth {
		t.Fatalf("expected the first width, got %v", width())
	}
	saved(0, 400)

	d.must(d.tt.Focus("调整面板大小"))
	d.tt.Key(0, ui.KeyLeft)
	d.tt.Key(0, ui.KeyLeft)
	d.tt.Key(0, ui.KeyUp)
	d.settle()
	if width() != prefs.DefaultGitPanelWidth+32 {
		t.Fatalf("expected the keys to make it wider, got %v", width())
	}
	d.tt.Key(0, ui.KeyRight)
	d.settle()
	saved(prefs.DefaultGitPanelWidth+16, 400)
	d.press("移到下边")
	d.settle()
	d.must(d.tt.Focus("调整面板大小"))
	d.tt.Key(0, ui.KeyDown)
	d.settle()
	if height() != 384 {
		t.Fatalf("expected the keys to make it lower, got %v", height())
	}
}

func TestSidePanelAndAssistant(t *testing.T) {
	d := newSideDemo(t)
	d.show()

	// Beside the document there is room for one of them.
	d.a.toggleQA()
	d.settle()
	if d.a.gitPanel.open || !d.a.qa.open {
		t.Fatal("expected the assistant in place of the panel")
	}
	d.show()
	if !d.a.gitPanel.open || d.a.qa.open {
		t.Fatal("expected the panel in place of the assistant")
	}
	d.a.toggleCommentsPanel()
	d.settle()
	if d.a.gitPanel.open || !d.a.doc.commentsOpen {
		t.Fatal("expected the comments in place of the panel")
	}
	d.show()
	if !d.a.gitPanel.open || d.a.doc.commentsOpen {
		t.Fatal("expected the panel in place of the comments")
	}

	// Below it they show together.
	d.press("移到下边")
	d.settle()
	wide := d.sideParts()[sideTitle]
	d.a.toggleQA()
	d.settle()
	if !d.a.gitPanel.open || !d.a.qa.open {
		t.Fatal("expected both to show")
	}
	d.isAt(prefs.PanelBottom)
	if narrow := d.sideParts()[sideTitle]; narrow.W > wide.W-300 {
		t.Fatalf("expected the panel to make room, got %+v after %+v", narrow, wide)
	}
	d.fill("提交说明", "整理纪要")
	d.press("提交")
	settleGit(d.tt)
	d.has("整理纪要")

	// The assistant gives its place to the panel that comes there.
	d.press("移到右边")
	d.settle()
	d.isAt(sideRight)
	if d.a.qa.open {
		t.Fatal("expected the assistant to make room")
	}
}

// The beaver stands in the document's corner, not on a button of the panel, and
// goes there with the panel.
func TestSidePanelLeavesTheBeaverAtTheDocument(t *testing.T) {
	d := newSideDemo(t)
	d.a.prefs.PetHidden = false
	d.show()
	stands := func(place string) {
		t.Helper()
		n, ok := d.tt.AccessNamed("小海狸伙伴")
		if !ok {
			t.Fatal("the beaver does not show")
		}
		pet, doc := n.Bounds, d.paper()
		pet.X, pet.W = pet.X+petHitPadX, petDisplaySize
		// It walks a few steps from the corner.
		if pet.Y < doc.Y || pet.Y+pet.H > doc.Y+doc.H || pet.X < doc.X || pet.X+pet.W > doc.X+doc.W+16 {
			t.Fatalf("%s: the beaver is at %+v, the document at %+v", place, pet, doc)
		}
	}
	stands("right")
	d.a.switchSidePlace()
	d.tt.Advance(sideClockTime / 2)
	stands("on the way down")
	d.settle()
	stands("below")
	d.a.closeGitPanel()
	d.settle()
	stands("closed")
}

func TestSidePanelInANarrowWindow(t *testing.T) {
	d := newSideDemo(t)
	d.show()
	d.fill("提交说明", "整理")
	resize := func(w float32) {
		d.tt.Resize(w, 820)
		d.tt.Type("一")
		d.settle()
	}
	// The sidebar, the panel and the gaps next to it take 664.
	const taken = 230 + 420 + sideMargin + sideDocGap
	resize(taken + sideMinDoc)
	d.isAt(sideRight)
	resize(taken + sideMinDoc - 1)
	d.isAt(prefs.PanelBottom)
	resize(taken + sideEnoughDoc - 1)
	d.isAt(prefs.PanelBottom)
	resize(taken + sideEnoughDoc)
	d.isAt(sideRight)
	if d.a.prefs.PanelPlace != "" || d.a.gitPanel.commitMsg != "整理一一一一" {
		t.Fatalf("expected the place and the text to stay, got %q and %q", d.a.prefs.PanelPlace, d.a.gitPanel.commitMsg)
	}

	// Asked for all the same, it is as narrow as can be.
	resize(960)
	d.isAt(prefs.PanelBottom)
	d.press("移到右边")
	d.settle()
	d.isAt(sideRight)
	if w := d.sideParts()[sideTimeline].W; w != sideTightWidth {
		t.Fatalf("expected %v wide, got %v", sideTightWidth, w)
	}
	if n, ok := d.tt.AccessNamed("调整面板大小"); ok && n.Bounds.W > 0 {
		t.Fatal("expected no edge to drag")
	}
	d.press("移到下边")
	d.settle()
	d.isAt(prefs.PanelBottom)
	d.press("移到右边")
	d.settle()
	resize(1360)
	d.isAt(sideRight)
	if w := d.sideParts()[sideTimeline].W; w != prefs.DefaultGitPanelWidth || d.a.prefs.PanelPlace != "" {
		t.Fatalf("expected its own width again, got %v at %q", w, d.a.prefs.PanelPlace)
	}
	resize(960)
	d.isAt(prefs.PanelBottom)
}

// TestSidePanelLeavesTheNameInTheAddress checks that the folders give way
// before the name of the file, when the panel leaves the address little room.
func TestSidePanelLeavesTheNameInTheAddress(t *testing.T) {
	d := newSideDemo(t)
	d.tight()
	d.a.open(gitDemoMinutes)
	d.settle()
	folders, _ := d.tt.Find("Personal / Journal /")
	name, ok := d.tt.Find("周会纪要.md")
	if !ok || folders.W > 1 || name.W < 50 {
		t.Fatalf("the folders take %v, the name has %v", folders.W, name.W)
	}
}

func TestSidePanelFromTheCommandBar(t *testing.T) {
	d := newSideDemo(t)
	d.settle()
	run := func(name string) {
		t.Helper()
		d.tt.Key(ui.Cmd, ui.KeyK)
		d.tt.Type(name)
		d.settle()
		d.tt.Key(0, ui.KeyEnter)
		d.settle()
		d.settle()
	}
	run("面板：移到下边")
	if !d.a.gitPanel.open {
		t.Fatal("expected the panel to open")
	}
	d.isAt(prefs.PanelBottom)
	run("面板：移到右边")
	d.isAt(sideRight)

	// It takes a shortcut of the user's.
	d.a.rebind("panel-place", &editor.Combo{Mods: ui.Ctrl | ui.Alt, Key: ui.KeyJ})
	d.tt.Frame()
	d.tt.Key(ui.Ctrl|ui.Alt, ui.KeyJ)
	d.settle()
	d.isAt(prefs.PanelBottom)
}

func TestSidePanelKeepsClearOfWindowButtons(t *testing.T) {
	for name, bar := range map[string]ui.TitleBar{
		"left": {Height: 46, Left: 78}, "right": windowsTitleBar, "none": {},
	} {
		t.Run(name, func(t *testing.T) {
			d := newSideDemo(t)
			d.tt.SetTitleBar(bar)
			d.show()
			for _, folded := range []bool{false, true} {
				d.a.sidebarHidden = folded
				d.a.modelChanged()
				d.settle()
				for _, label := range []string{"版本控制的更多操作", "移到下边", "收起面板"} {
					n, ok := d.tt.AccessNamed(label)
					if !ok || n.Bounds.W < 20 {
						t.Fatalf("no button %q", label)
					}
					if n.Bounds.X+n.Bounds.W > 1360-bar.Right || n.Bounds.Y < 0 {
						t.Fatalf("%q at %+v is under the window's buttons", label, n.Bounds)
					}
				}
			}
		})
	}
}

func TestSidePanelWithoutMotion(t *testing.T) {
	d := newSideDemo(t)
	d.tt.SetReduceMotion(true)
	d.tt.Frame()
	d.a.openGitPanel()
	d.tt.Frame()
	d.tt.Frame()
	d.isAt(sideRight)
	d.press("移到下边")
	d.a.gitPanel.commits.scroll.ScrollTo(0, 0)
	d.tt.Frame()
	d.isAt(prefs.PanelBottom)
	d.a.closeGitPanel()
	d.tt.Frame()
	d.tt.Frame()
	if d.a.side.layout != nil {
		t.Fatal("expected the panel gone at once")
	}
}

func TestSidePanelHidesForFocusAndLibrary(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.show()
		for name, toggle := range map[string]func(){"focus": d.a.toggleFocus, "library": func() { d.a.toggleLibrary() }} {
			toggle()
			d.settle()
			if d.a.side.layout != nil {
				t.Fatalf("expected no panel with %s", name)
			}
			if name == "library" {
				d.a.closeLibrary()
			} else {
				toggle()
			}
			d.settle()
			if d.a.side.layout == nil {
				t.Fatalf("expected the panel back after %s", name)
			}
		}
	})
}

// On a scaled screen the window's size is no whole number. The panel stays
// beside the document however wide it is dragged.
func TestSidePanelInAWindowBetweenPixels(t *testing.T) {
	for _, w := range []float32{1180.8, 1206.6667, 1300.8} {
		d := newGitDemo(t)
		d.tt.Resize(w, 820)
		d.show()
		n, ok := d.tt.AccessNamed("调整面板大小")
		if !ok {
			t.Fatal("no edge to drag")
		}
		at := n.Bounds.Center()
		d.tt.Drag(at, ui.Point{X: at.X - 300, Y: at.Y})
		d.settle()
		if d.a.sideBelow() {
			t.Fatalf("%v wide: the panel went below the document", w)
		}
		if doc := d.paper().W; doc < sideMinDoc-1 || doc > sideMinDoc+2 {
			t.Fatalf("%v wide: the document has %v left", w, doc)
		}
	}
}

// Its edge is let go of when the panel closes or moves under the pointer.
func TestSidePanelLetsGoOfItsEdge(t *testing.T) {
	for name, leave := range map[string]func(d *gitDemo){
		"closed":        func(d *gitDemo) { d.a.closeGitPanel() },
		"moved":         func(d *gitDemo) { d.a.switchSidePlace() },
		"focus":         func(d *gitDemo) { d.a.toggleFocus() },
		"dark":          func(d *gitDemo) { d.tt.SetDark(true) },
		"another space": func(d *gitDemo) { d.a.switchSpace(d.another("工作").ID) },
	} {
		t.Run(name, func(t *testing.T) {
			d := newSideDemo(t)
			d.show()
			n, _ := d.tt.AccessNamed("调整面板大小")
			at := n.Bounds.Center()
			d.tt.Press(at, 0)
			d.tt.MoveTo(ui.Point{X: at.X - 40, Y: at.Y})
			d.tt.Frame()
			if !d.a.side.dragging {
				t.Fatal("the edge is not dragged")
			}
			leave(d)
			d.settle()
			d.tt.MoveTo(ui.Point{X: at.X - 90, Y: at.Y})
			d.settle()
			if d.a.side.dragging || d.a.side.resizing {
				t.Fatal("the edge still follows the pointer")
			}
			if w := d.a.prefs.GitPanelWidth; !isNear(w, prefs.DefaultGitPanelWidth+40) {
				t.Fatalf("expected the width it was dragged to, got %v", w)
			}
		})
	}
}

// Moved again before it has arrived, it turns round where it is.
func TestSidePanelTurnsRound(t *testing.T) {
	d := newSideDemo(t)
	d.show()
	d.a.switchSidePlace()
	last, fell := d.paper().H, float32(0)
	step := func() {
		d.tt.Frame()
		now := d.paper().H
		last, fell = now, last-now
	}
	for range 7 {
		step()
	}
	d.a.switchSidePlace()
	// The frame that was on its way already falls less than the one before it.
	most := fell
	for i := range 20 {
		if step(); fell > most {
			t.Fatalf("frame %d on the way back: the document jumps down by %v, to %v", i+1, fell, last)
		}
		most = 0
	}
	d.settle()
	d.isAt(sideRight)
}

// There is one place beside the document, and it goes to what was asked for
// last, also where the other did not show.
func TestSidePanelAndCommentsAskedForElsewhere(t *testing.T) {
	shows := func(t *testing.T, d *gitDemo, panel, comments bool) {
		t.Helper()
		d.settle()
		d.settle()
		if d.a.gitPanel.open != panel || d.a.doc.commentsOpen != comments {
			t.Fatalf("panel %v, comments %v", d.a.gitPanel.open, d.a.doc.commentsOpen)
		}
	}
	t.Run("focus mode", func(t *testing.T) {
		d := newSideDemo(t)
		d.show()
		d.a.toggleFocus()
		d.settle()
		d.a.toggleCommentsPanel()
		shows(t, d, false, true)
	})
	t.Run("another document", func(t *testing.T) {
		d := newSideDemo(t)
		sp := d.a.state.ActiveSpace()
		first := d.a.doc.rel
		// Pinned documents stay open.
		sp.Pins = append(sp.Pins, gitDemoIdeas, first)
		d.a.modelChanged()
		d.a.open(gitDemoIdeas)
		d.settle()
		d.a.toggleCommentsPanel()
		d.settle()
		d.a.open(first)
		d.settle()
		d.show()
		d.a.open(gitDemoIdeas)
		shows(t, d, true, false)
	})
}

// Between the sidebar and the assistant the panel has no room for both
// columns, and shows the files.
func TestSidePanelWithoutRoomForTheVersions(t *testing.T) {
	d := newSideDemo(t)
	d.tt.Resize(960, 820)
	d.show()
	d.a.toggleQA()
	d.settle()
	at := d.sideParts()
	if at[sideTimeline].W != 0 || at[sideChanges].W < 300 || at[sideFoot].W != at[sideChanges].W {
		t.Fatalf("expected the files to have all the room, got %+v", at)
	}
	if n, ok := d.tt.AccessNamed("检查点"); ok && n.Bounds.W > 0 {
		t.Fatal("offers a list that has no room")
	}
	d.a.toggleQA()
	d.settle()
	if at := d.sideParts(); at[sideTimeline].W < sideMinList {
		t.Fatalf("expected the versions back, got %+v", at)
	}
}

// The lowest panel shows what is written in it whole.
func TestSidePanelAtItsLowest(t *testing.T) {
	low := func() *gitDemo {
		d := newSideDemo(t)
		d.a.prefs.PanelPlace, d.a.prefs.GitPanelHeight = prefs.PanelBottom, prefs.MinGitPanelHeight
		d.show()
		return d
	}
	whole := func(d *gitDemo, heights map[string]float32) {
		t.Helper()
		for name, h := range heights {
			if n, ok := d.tt.AccessNamed(name); !ok || n.Bounds.H < h || n.Bounds.Y+n.Bounds.H > 820 {
				t.Errorf("%q does not show whole: %+v", name, n.Bounds)
			}
		}
		at := d.sideParts()
		for i, a := range at {
			for j, b := range at[:i] {
				if a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H {
					t.Errorf("part %d at %+v covers part %d at %+v", i, a, j, b)
				}
			}
		}
	}
	d := low()
	plain := map[string]float32{"提交说明": 38, "添加备注": 30, "提交": 30, "推送": 30}
	whole(d, plain)
	d.click("添加备注")
	whole(d, map[string]float32{"提交说明": 38, "备注": 57, "去掉备注": 30, "提交": 30})
	d.click("去掉备注")
	whole(d, plain)

	d = low()
	d.a.openBranchCard()
	d.settle()
	whole(d, map[string]float32{"分支名": 38, "取消": 30, "创建并切换": 30})

	// What went wrong shows, and the button for it, also while a note is open.
	for _, width := range []float32{1360, 768} {
		d := low()
		d.tt.Resize(width, 820)
		d.must(spacegit.SetRemote(d.root, "origin", filepath.Join(d.bare, "gone")))
		d.press("推送")
		d.tt.Advance(time.Second)
		d.settle()
		if d.a.gitPanel.failed == nil {
			t.Fatal("it was pushed")
		}
		failed := map[string]float32{"推送失败": 18, "重试": 30, "提交说明": 34, "添加备注": 30, "提交": 30}
		whole(d, failed)
		d.click("添加备注")
		delete(failed, "添加备注")
		failed["备注"], failed["去掉备注"] = 40, 30
		whole(d, failed)
	}
}

// The panel's last line, which a question points to, may have no room.
func TestSidePanelQuestionShowsWhole(t *testing.T) {
	for _, note := range []bool{false, true} {
		d := newSideDemo(t)
		d.tt.Resize(1100, 600)
		d.a.prefs.PanelPlace, d.a.prefs.GitPanelHeight = prefs.PanelBottom, prefs.MinGitPanelHeight
		d.show()
		if note {
			d.click("添加备注")
		}
		d.a.gitPull()
		d.settle()
		n, ok := d.tt.AccessNamed("先提交现在的 4 个改动？")
		if b := n.Bounds; !ok || b.X < 10 || b.Y < 10 || b.X+b.W > 1090 || b.Y+b.H > 590 {
			t.Errorf("with a note %v: the question is at %+v", note, b)
		}
	}
}

// Notices stand above the panel below the document. Without the panel, as in
// the focus mode, they stand at the bottom of the window.
func TestSidePanelLeavesNoticesAtTheBottom(t *testing.T) {
	d := newGitDemo(t)
	d.a.prefs.PanelPlace = prefs.PanelBottom
	d.show()
	at := func(notice string) float32 {
		d.a.undos = append(d.a.undos, ui.Toast{ID: notice, Title: notice, Timeout: time.Minute})
		d.a.modelChanged()
		d.settle()
		r, ok := d.tt.Find(notice)
		if !ok {
			t.Fatalf("%q does not show", notice)
		}
		return r.Y + r.H
	}
	above := at("Above the panel")
	d.a.toggleFocus()
	d.settle()
	focus := at("In the focus mode")
	d.a.toggleFocus()
	d.settle()
	if back := at("Above it again"); back != above {
		t.Errorf("it stands at %v, before the focus mode at %v", back, above)
	}
	d.a.closeGitPanel()
	d.settle()
	if without := at("Without the panel"); focus != without || without < above+prefs.MinGitPanelHeight {
		t.Errorf("above the panel %v, in the focus mode %v, without the panel %v", above, focus, without)
	}
}

// The panel stays below the document while the assistant has its place, and
// goes back once that is free.
func TestSidePanelGoesBackAfterTheAssistant(t *testing.T) {
	d := newGitDemo(t)
	d.tt.Resize(1000, 800)
	d.show()
	d.a.toggleQA()
	d.settle()
	d.tt.Resize(1700, 800)
	d.settle()
	if !d.a.sideOpen() || !d.a.qa.open || !d.a.sideBelow() {
		t.Fatalf("panel %v, assistant %v, below %v", d.a.sideOpen(), d.a.qa.open, d.a.sideBelow())
	}
	d.a.toggleQA()
	d.settle()
	if !d.a.sideOpen() || d.a.sideBelow() {
		t.Fatalf("panel %v, below %v", d.a.sideOpen(), d.a.sideBelow())
	}
}

// In the focus mode the page has the whole window, and the beaver its corner.
func TestSidePanelLeavesTheBeaverInTheFocusMode(t *testing.T) {
	stands := func(open bool, place string) ui.Rect {
		d := newSideDemo(t)
		d.a.prefs.PetHidden, d.a.prefs.PanelPlace = false, place
		d.show()
		if !open {
			d.a.closeGitPanel()
			d.settle()
		}
		d.a.toggleFocus()
		d.settle()
		d.settle()
		n, ok := d.tt.AccessNamed("小海狸伙伴")
		if !ok {
			t.Fatal("the beaver does not show")
		}
		return n.Bounds
	}
	for _, place := range []string{"", prefs.PanelBottom} {
		if with, without := stands(true, place), stands(false, place); with.Y != without.Y || !isNear(with.X, without.X) {
			t.Errorf("place %q: with the panel left open it stands at %+v, without at %+v", place, with, without)
		}
	}
}
