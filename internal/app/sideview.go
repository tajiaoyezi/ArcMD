package app

import (
	"fmt"
	"math"
	"path"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/merge"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// This file has what version control and the changes panel are made of: the
// title row, the cards and the rows in them, the last line and the button in
// the toolbar. gitview.go and cloudview.go put them together.

// sideView is a panel while it shows. Its cards stay for as long as it does;
// what is in them follows the state.
type sideView struct {
	a    *App
	l    *sideLayout
	f    *sideFrame
	c    *ui.Context
	fx   *gitFX
	pal  gitPalette
	dark bool

	minute   *ui.Signal[int] // brings the times up to date
	sweep    *ui.Signal[time.Time]
	fileMove *ui.Transition // how the row of one file comes and leaves
}

// newSideView begins a panel. step runs before every frame while something
// moves, and minute once a minute.
func (a *App) newSideView(l *sideLayout, pal gitPalette, step func(now time.Time), minute func()) *sideView {
	v := &sideView{a: a, l: l, f: l.f, c: ui.Current(), pal: pal, dark: a.paperDark}
	v.fx = newGitFX(a, step)
	v.minute = ui.NewSignal(0)
	v.sweep = ui.NewSignal(time.Time{})
	v.fileMove = &ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: sideEase}, ExitDuration: 170 * time.Millisecond}
	var stop func()
	var tick func()
	tick = func() {
		stop = v.c.After(time.Minute, func() {
			v.minute.Set(v.minute.Peek() + 1)
			minute()
			tick()
		})
	}
	tick()
	ui.OnCleanup(func() { stop() })
	return v
}

// readsAgain has a band cross the cards.
func (v *sideView) readsAgain() {
	if !v.fx.still() {
		v.sweep.Set(v.fx.now())
		v.fx.until(v.fx.now(), 660)
	}
}

// below reports whether the panel is below the document.
func (v *sideView) below() bool { v.a.watchModel(); return v.a.sideBelow() }

// slim reports whether the panel below the document is too narrow for the
// files and the message side by side.
func (v *sideView) slim() bool {
	return v.f.area()-v.f.left()-v.f.base() <= sideWide
}

// either is a measure of the panel beside the document, and of it below.
func (v *sideView) either(beside, below float32) func() float32 {
	return func() float32 {
		if v.below() {
			return below
		}
		return beside
	}
}

// card makes a part of the panel: a box that stays, for the layout to place,
// and in it a card that comes in as the order-th when the panel opens.
func (v *sideView) card(part, order int, key string, there func() bool, content func()) ui.Element {
	a, pal := v.a, v.pal
	box := ui.Themed(func() *ui.Theme { a.watchModel(); return a.sideTheme() }).Key("side-" + key)
	box.Style(s.Direction(s.Vertical), s.Background(s.Transparent), s.Radius(12), s.Shadow(func() s.BoxShadow {
		if q := v.f.travel(); q < 1 {
			return s.BoxShadow{Y: 12, Blur: 30, Spread: -10, Color: pal.flyingShadow.Alpha(1 - seg(q, .8, 1))}
		}
		return s.BoxShadow{}
	}))
	// What does not show takes no keys either.
	box.Hidden(func() bool { a.watchModel(); return !there() })
	v.l.parts[part] = box
	box.Children(func() {
		card := ui.Column().Key(key).Style(
			s.Grow(1), s.MinHeight(0), s.Radius(12), s.Overflow(s.Clip), s.Background(pal.card), s.TextColor(pal.ink), s.FontSize(13),
			s.Shadow(s.BoxShadow{Spread: 1, Color: pal.rim}, s.BoxShadow{Y: 1, Blur: 3, Color: pal.shadow}),
			v.f.rises(order),
		)
		v.sweeps(card)
		card.Children(content)
	})
	return box
}

// sweeps has a band cross a card when the user asked to read again.
func (v *sideView) sweeps(card ui.Element) {
	on := false
	ui.Effect(func() {
		q := v.fx.part(v.sweep.Get(), 0, 650)
		if q >= 1 || v.fx.still() {
			if on {
				on = false
				card.Mask()
			}
			return
		}
		on = true
		card.Mask(gitBand(lerp(-.2, 1.2, q), .2, .3))
	})
}

// ---- cards that come and leave

// sideStay has a card come and leave while the others make room for it.
type sideStay struct {
	v     *sideView
	there func() bool
	last  bool // it comes once the others are gone
	on    *ui.Signal[bool]
	clock *ui.Animated // the time since then
	was   [2]float32   // the room it took before, and how much of it showed
}

const stayTime = 350 // milliseconds

// stay begins the stay of a card that comes in as the order-th when the panel
// opens. there tells whether it has something to show.
func (v *sideView) stay(order int, there func() bool) *sideStay {
	st := &sideStay{v: v, there: there, on: ui.NewSignal(ui.Untrack(there))}
	st.clock = ui.NewAnimated(1, ui.Animation{Duration: stayTime * time.Millisecond, Ease: ui.Linear})
	ui.Watch(there, func(on, _ bool) {
		st.was = ui.Untrack(func() [2]float32 { return [2]float32{st.room(), st.seen()} })
		st.on.Set(on)
		st.clock.Jump(0)
		if on && v.f.rise.Peek()*float32(sideRiseTime/time.Millisecond) < float32(40+45*order) {
			st.clock.Jump(1) // it comes in with the panel
		} else {
			st.clock.Set(1)
		}
		v.l.layer.Relayout()
	})
	ui.Watch(st.clock.Get, func(float32, float32) { v.l.layer.Relayout() })
	return st
}

// shows reports whether the card is there, or on its way out.
func (st *sideStay) shows() bool { return st.there() || st.clock.Get() < 1 }

// room is how much of its place the card takes.
func (st *sideStay) room() float32 {
	ms, on, below := st.clock.Get()*stayTime, st.on.Get(), st.v.below()
	q := sideCurve(ms, 0, 150)
	switch {
	case below && on:
		q = sideCurve(ms, 0, 240)
	case below:
		q = sideCurve(ms, 110, 350)
	case on:
		q = gitGrowEase(seg(ms, 0, 170))
	}
	return lerp(st.was[0], b2f(on), q)
}

// seen is how much of it one sees. It is gone before its place is.
func (st *sideStay) seen() float32 {
	ms, on, below := st.clock.Get()*stayTime, st.on.Get(), st.v.below()
	q := min(1, sideCurve(ms, 0, 150)/.7)
	switch {
	case on && (below || st.last):
		q = sideCurve(ms, 110, 260)
	case below:
		q = sideCurve(ms, 0, 110)
	case on:
		q = sideCurve(ms, 20, 170)
	}
	return lerp(st.was[1], b2f(on), q)
}

// moves gives the card its look while it comes and leaves.
func (st *sideStay) moves(box ui.Element) {
	box.Style(ui.LiveOpacity(st.seen), s.Blur(func() float32 { return 3 * (1 - st.seen()) }))
}

// sideTheme is the theme of the panel's cards: the paper's, in the font of
// the interface.
func (a *App) sideTheme() *ui.Theme {
	t := documentTheme(a.paperDark)
	return a.withUIFont(t, t.Font)
}

// inSpaceColor makes what has the color of the space, and makes it anew as
// that changes: in another space, or while the theme is edited.
func (a *App) inSpaceColor(build func()) {
	modelView(a, func() shade { return a.paperShade }, build)
}

// swaps shows a text that comes in anew whenever it changes.
func (v *sideView) swaps(text func() string, delay, ms, y float32, attrs ...s.Attr) {
	first := true
	ui.DynamicOn(text, func(t string) {
		el := ui.Text(t).Style(attrs...).TooltipTruncated()
		if !first {
			el.Style(v.fx.comes(delay, ms, y, 4))
		}
		first = false
	})
}

// unfolds has box show as much of inside, its only child, as part says.
func unfolds(box, inside ui.Element, part func() float32) {
	inside.Style(s.NoShrink(true))
	box.Style(s.Overflow(s.Clip), s.Height(func() s.Length {
		q := part()
		if q >= 1 {
			return s.Auto
		}
		return s.Px(inside.LayoutBounds().H * q)
	}))
}

// fadesEdge fades the edge of a list where more of it follows, over no more
// than what is hidden there: its top when the gradient goes down, at 180, and
// its bottom when it goes up, at 0.
func fadesEdge(list ui.Element, angle float32, hidden func() float32) {
	size, set := list.Size(), [2]float32{}
	ui.Effect(func() {
		h, over := size.Get().Height, min(20, hidden())
		if h < 40 || over < 1 {
			h, over = 0, 0
		}
		if set == [2]float32{h, over} {
			return
		}
		set = [2]float32{h, over}
		if over == 0 {
			list.Mask()
			return
		}
		black := s.RGB(0, 0, 0)
		list.Mask(ui.Mask{Image: ui.LinearGradient{Angle: angle, Stops: []ui.GradientStop{
			{Color: black.Alpha(0)}, {Color: black, At: over / h}, {Color: black, At: 1},
		}}})
	})
}

// gitGrowEase is how a new row takes its room.
var gitGrowEase = ui.CubicBezier(.2, .7, .3, 1)

// opens is how far something the user opened and closed is open.
func opens(open func() bool, in, out float32) *ui.Animated {
	at := ui.NewAnimated(b2f(ui.Untrack(open)), ui.Animation{Duration: millis(in), Ease: gitGrowEase})
	ui.Watch(open, func(on, _ bool) {
		if on {
			at.Animate(1, ui.Animation{Duration: millis(in), Ease: gitGrowEase})
		} else {
			at.Animate(0, ui.Animation{Duration: millis(out), Ease: sideEase})
		}
	})
	return at
}

func fades(ms float32) s.Attr {
	return ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: millis(ms)}})
}

// ---- the title row

// title makes the title row: the name of the panel, what parts puts beside it
// in the room there is, and the buttons that move the panel and close it.
func (v *sideView) title(key string, icon *ui.SVG, closeTip string, close func(), parts func(room func() float32)) {
	a := v.a
	box := ui.Row().Key("side-title").Style(s.Align(s.Stretch), v.f.titleMoves()).PassThrough(true)
	v.l.parts[sideTitle] = box
	// caption is the room of the window's own buttons, right of the panel.
	caption := func() float32 {
		if v.f.titleBelow() {
			return 0
		}
		a.watchModel()
		return v.c.TitleBar().Get().Right + a.captionWidth()
	}
	room := func() float32 {
		a.watchModel()
		if v.f.titleBelow() {
			return 1000
		}
		return a.sideWidth(v.c.Size().Get()) - caption()
	}
	box.Children(func() {
		row := ui.Row().Key(key).Style(
			s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.PaddingStart(6), s.PaddingEnd(func() float32 { return max(1, caption()) }),
			s.Gap(func() float32 {
				if room() < 240 {
					return 3
				}
				return 7
			}), s.FontSize(14), v.f.rises(0),
		)
		row.Children(func() {
			// Beside the document the row is level with the toolbar and
			// drags the window as it does.
			ui.Box().Style(s.Position(s.Absolute), s.Insets(0)).Hidden(v.f.titleBelow).DragWindow()
			// What parts puts there needs the room more than this does.
			ui.Show(func() bool { return room() >= 240 }, func() {
				ui.Icon(icon).Style(s.FontSize(15), s.TextColor(s.Palette.Text.Alpha(.8)), s.NoShrink(true)).IgnoreInput(true)
			})
			parts(room)
			ui.DynamicOn(v.below, func(below bool) {
				icon, label := iconPanelBottom, i18n.T("移到下边")
				if below {
					icon, label = iconPanelRight, i18n.T("移到右边")
				}
				iconButton("side-place", icon, label, a.withKey(label, "panel-place"), false).Style(s.NoShrink(true), s.Margin(0, 1)).OnClick(a.switchSidePlace)
			})
			iconButton("side-close", iconX, i18n.T("收起面板"), closeTip, false).Style(s.NoShrink(true), s.Margin(0, 1)).OnClick(close)
		})
	})
}

// ---- rows

// marked draws the fill of a row under the pointer or with the focus.
func (v *sideView) marked(row ui.Element, y float32, on func() bool) {
	ui.Box().Style(
		s.Position(s.Absolute), s.Left(7), s.Right(7), s.Top(y), s.Bottom(y), s.Radius(8), s.Background(v.pal.hover),
		s.Opacity(0), s.GroupHover(s.Opacity(1)), s.When(on, s.Opacity(1)), fades(100),
		s.When(row.FocusVisible, s.Opacity(1), s.BorderWidth(1.5), s.BorderColor(v.pal.current)),
	).IgnoreInput(true)
}

// gitCheck is a check mark that draws itself.
func gitCheck(size float32, c s.Color) ui.Element {
	at := ui.NewAnimated(1, ui.Animation{Duration: 300 * time.Millisecond, Ease: ui.EaseOut})
	at.Jump(0)
	at.Animate(1, ui.Animation{Duration: 300 * time.Millisecond, Delay: 60 * time.Millisecond, Ease: ui.EaseOut})
	box := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true)).IgnoreInput(true)
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		q := at.Peek()
		if q <= 0 {
			return
		}
		k := r.W / 24
		var path ui.Path
		pts := []ui.Point{{X: 20, Y: 6}, {X: 9, Y: 17}, {X: 4, Y: 12}}
		for i, pt := range pts {
			if x, y := r.X+pt.X*k, r.Y+pt.Y*k; i == 0 {
				path.MoveTo(x, y)
			} else {
				path.LineTo(x, y)
			}
		}
		path.Cap(ui.RoundCap).Join(ui.RoundJoin)
		if q < 1 {
			path.Trim(0, q)
		}
		p.StrokePath(&path, 2*k, c)
	})
	ui.Effect(func() { at.Get(); box.Repaint() })
	return box
}

// fileIcon is the icon of a file, or the emoji its name begins with.
func (v *sideView) fileIcon(rel string, size float32) {
	if leadingEmoji(path.Base(rel)) != "" {
		fileIconWithInk(rel, path.Base(rel), size, v.pal.dim)
		return
	}
	ui.Icon(fileIconGlyph(rel)).Style(s.FontSize(size), s.TextColor(v.pal.dim), s.NoShrink(true))
}

func (v *sideView) numbers(added, removed int) {
	if added > 0 {
		ui.Text(fmt.Sprintf("+%d", added)).Style(s.TextColor(v.pal.added), s.NoWrap(true), s.NoShrink(true))
	}
	if removed > 0 {
		ui.Text(fmt.Sprintf("−%d", removed)).Style(s.TextColor(v.pal.removed), s.NoWrap(true), s.NoShrink(true))
	}
}

func (v *sideView) subhead(text string, count func() string, right func(), attrs ...s.Attr) {
	ui.Row().Style(s.Height(func() float32 {
		if v.below() && v.slim() {
			return 31
		}
		return 34
	}), s.PaddingTop(4), s.PaddingEnd(17), s.PaddingStart(16), s.Gap(6), s.Align(s.Center), s.NoShrink(true), s.FontSize(12.5), s.TextColor(v.pal.dim)).Style(attrs...).Children(func() {
		ui.Text(text).Style(s.FontWeight(600), s.TextColor(v.pal.ink), s.NoWrap(true))
		ui.Text(count).Style(s.NoWrap(true), s.FontFeatures("tnum"))
		ui.Box().Style(s.Grow(1))
		if right != nil {
			ui.Row().Style(s.Gap(7)).Children(right)
		}
	})
}

// sideChange is how a file changed. Without numbers it only did.
type sideChange struct {
	known          bool
	status         merge.FileStatus
	added, removed int
}

// word tells what happened to the file where that is not a number of lines.
func (ch sideChange) word() string {
	switch {
	case !ch.known:
	case ch.status == merge.StatusAdded:
		return i18n.T("新建")
	case ch.status == merge.StatusDeleted:
		return i18n.T("已删除")
	case ch.added == 0 && ch.removed == 0:
		return i18n.T("已修改")
	}
	return ""
}

func (ch sideChange) String() string {
	if word := ch.word(); word != "" {
		return word
	}
	var says []string
	for _, w := range gitNumbers(ch.added, ch.removed) {
		says = append(says, w.text)
	}
	return strings.Join(says, i18n.T("，"))
}

// sideFile is the row of a changed file.
type sideFile struct {
	key, rel string
	change   func() sideChange
	note     func() string // its folder and when it was written
	shown    func() bool   // the page shows what changed in it
	open     func()
	menu     func(m *editor.PopupMenu, row ui.Element, gone bool) // nil has none
	low      func() bool                                          // it is a point lower
	enter    s.Attr
}

func (v *sideView) fileRow(f sideFile) ui.Element {
	a, pal := v.a, v.pal
	gone := func() bool { return f.change().status == merge.StatusDeleted }
	row := ui.ButtonBase().Key(f.key).Group().FocusRing(false).Label(gitFileName(f.rel)).Tooltip(f.rel).Description(func() string { return f.change().String() })
	row.Style(
		s.Height(func() float32 {
			if f.low != nil && f.low() {
				return 33
			}
			return 34
		}), s.Padding(0, 17, 0, 16), s.Gap(8), s.Align(s.Center), s.Justify(s.Start), s.NoShrink(true), s.Cursor(s.CursorPointer),
		ui.Animate(v.fileMove), s.Exit(s.Opacity(0), s.Collapse(true)), f.enter,
	)
	row.OnClick(f.open)
	menu := ui.NewSignal(false).OwnedWrite() // its menu is open
	if f.menu != nil {
		a.contextMenu(row, func(m *editor.PopupMenu) {
			menu.Set(true)
			ui.OnCleanup(func() { menu.Set(false) })
			f.menu(m, row, ui.Untrack(gone))
		})
	}
	row.Children(func() {
		v.marked(row, 1, func() bool { return menu.Get() || f.shown() })
		v.fileIcon(f.rel, 15)
		ui.Text(gitFileName(f.rel)).Style(s.SingleLine(true), s.Shrink(1), s.MinWidth(0), s.When(f.shown, s.FontWeight(600)), s.When(gone, s.TextColor(pal.dim), s.Strikethrough(true)))
		ui.Text(func() string {
			v.minute.Get()
			if a.side.tight && !a.sideBelow() {
				return ""
			}
			return f.note()
		}).Style(s.SingleLine(true), s.Shrink(100), s.MinWidth(0), s.FontSize(12), s.TextColor(pal.dim))
		ui.Box().Style(s.Grow(1))
		ui.DynamicOn(f.change, func(ch sideChange) {
			ui.Row().Style(s.Gap(7), s.FontSize(12.5), s.NoShrink(true), s.Align(s.Center)).Children(func() {
				word := ch.word()
				if word == "" {
					v.numbers(ch.added, ch.removed)
					return
				}
				ink := pal.dim
				switch ch.status {
				case merge.StatusAdded:
					ink = pal.added
				case merge.StatusDeleted:
					ink = pal.removed
				}
				ui.Text(word).Style(s.TextColor(ink), s.NoWrap(true))
			})
		})
	})
	return row
}

// moreFiles is the row that shows the files a card holds back, and hides them
// again. part is the card it is in.
func (v *sideView) moreFiles(key string, part int, all func() bool, more func() int, toggle func()) {
	a := v.a
	row := ui.ButtonBase().Key(key).Group().FocusRing(false).Expanded(all)
	row.Style(s.Height(34), s.Padding(0, 17, 0, 16), s.Gap(8), s.Align(s.Center), s.Justify(s.Start), s.TextColor(v.pal.dim), s.Cursor(s.CursorPointer), s.NoShrink(true))
	row.OnClick(func() {
		toggle()
		// The card opens and closes over the others: they take and leave
		// their room at once.
		v.l.ease(part, 170*time.Millisecond)
		v.fileMove.ExitDuration = -1
		v.c.After(0, func() { v.fileMove.ExitDuration = 170 * time.Millisecond })
		a.modelChanged()
	})
	row.Children(func() {
		v.marked(row, 1, func() bool { return false })
		turn := ui.AnimateTo(func() float32 { return 180 * b2f(all()) }, ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseOut})
		ui.Icon(iconChevronDown).Style(s.FontSize(14), ui.LivePose(func() s.Transform { return s.Transform{Rotate: turn.Get()} }))
		ui.Text(func() string {
			if all() {
				return i18n.T("收起")
			}
			return gitPlural("还有 %d 个文件", more())
		}).Style(s.NoWrap(true))
	})
}

// copyPath is the entry of a file's menu that copies where it is.
func (v *sideView) copyPath(m *editor.PopupMenu, rel string) {
	menuItem(m, iconCopy, i18n.T("复制路径")).OnClick(func() {
		v.c.WriteClipboard(rel)
		v.a.gitToast(i18n.T("已复制路径"), "", "", nil)
	})
}

// ---- files two sides changed

// sideConflict is what the card of a file two sides changed tells.
type sideConflict struct {
	says  string
	done  bool
	merge *docMerge // while its places show on a page
	reads int
	left  int
}

// conflictSays are the words for a file with places to decide: how many there
// are, none that is left, how many are left, and before they are counted.
type conflictSays [4]string

var bothChanged = conflictSays{"两边都改过 · %d 处冲突", "两边都改过 · 都决定好了", "两边都改过 · 还剩 %d 处", "两边都改过"}

// bothReplaced says that two sides changed the file rel, of which one is taken
// whole.
func bothReplaced(rel string) string {
	if isDisplayImageExt(rel) {
		return "两边都换过这张图"
	}
	return "两边都换过这个文件"
}

// placesLeft is the card of the file of of with n places to decide, -1 before
// they are counted.
func (a *App) placesLeft(of conflict, n int, says conflictSays) sideConflict {
	c := sideConflict{left: n}
	begun := false
	if m := a.mergeAt(of); m != nil && m.mergeText != nil {
		n, c.left, c.reads = len(m.places), len(m.left()), m.reads
		begun = c.left < n
		if m.open && !m.ended {
			c.merge = m
		}
	} else if i := a.keptAt(of); i >= 0 && n > 0 {
		c.left = max(0, n-a.keptMerges[i].decided())
		begun = c.left < n
	}
	switch {
	case c.merge == nil && !begun && n < 0:
		c.says = i18n.T(says[3])
	case n == 0:
		c.says = i18n.T("改的地方不重叠，已经合到一起")
	case c.merge == nil && !begun:
		c.says = gitPlural(says[0], n)
	case c.left == 0:
		c.says = i18n.T(says[1])
	default:
		c.says = fmt.Sprintf(i18n.T(says[2]), c.left)
	}
	return c
}

// conflictCard is a file two sides changed. While it is merged on a page, the
// card shows its places. note is what tells it from others of its name.
func (v *sideView) conflictCard(key, rel string, note func() string, get func() sideConflict, resolve func()) ui.Element {
	a, pal := v.a, v.pal
	settled := func() bool { c := get(); return c.done || c.merge != nil && c.left == 0 }
	open := func() bool { return get().merge != nil }
	card := ui.Column().Key(key).Style(
		s.Radius(10), s.BorderWidth(1), s.BorderColor(pal.warnLine), s.When(settled, s.BorderColor(pal.okLine)), s.MinWidth(0),
		ui.Animate(&ui.Transition{Colors: true, Animation: ui.Animation{Duration: 200 * time.Millisecond}}),
	)
	card.Children(func() {
		ui.Row().Style(s.Gap(9), s.Align(s.Center), s.Padding(8, 10, 8, 11), s.MinWidth(0)).Children(func() {
			v.fileIcon(rel, 15)
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Row().Style(s.Gap(7), s.MinWidth(0)).Children(func() {
					ui.Text(gitFileName(rel)).Style(s.FontWeight(600), s.FixedLineHeight(18), s.SingleLine(true), s.MinWidth(0), s.Shrink(1)).TooltipTruncated()
					if note != nil {
						ui.Text(note).Style(s.FontSize(12), s.FixedLineHeight(18), s.SingleLine(true), s.TextColor(pal.dim), s.MinWidth(0), s.Shrink(100))
					}
				})
				v.swaps(func() string { return get().says }, 0, 130, 4, s.FontSize(12), s.FixedLineHeight(17), s.SingleLine(true), s.TextColor(func() s.Color {
					if settled() {
						return pal.ok
					}
					return pal.warn
				}))
			})
			ui.DynamicOn(func() [2]bool { c := get(); return [2]bool{c.done, c.merge != nil} }, func(is [2]bool) {
				switch {
				case is[0]:
					gitCheck(16, pal.ok)
				case !is[1]:
					a.inSpaceColor(func() {
						a.button(key+"-resolve", i18n.T("解决"), sbtnPrimary, false).Label(fmt.Sprintf(i18n.T("解决「%s」的冲突"), gitFileName(rel))).OnClick(resolve)
					})
				}
			})
		})
		at := opens(open, 170, 170)
		var last sideConflict // the rows stay while they fold away
		ui.Show(func() bool { return open() || at.Get() > 0 }, func() {
			box := ui.Column()
			box.Children(func() {
				inside := ui.Column()
				inside.Children(func() {
					type of struct {
						merge *docMerge
						reads int
					}
					ui.DynamicOn(func() of {
						if c := get(); c.merge != nil {
							last = c
						}
						return of{last.merge, last.reads}
					}, func(of of) {
						for i, p := range of.merge.places {
							v.placeRow(of.merge, p).Style(v.fx.comes(22*float32(i+1), 130, 5, 4))
						}
						v.autoCount(of.merge)
					})
				})
				unfolds(box, inside, at.Get)
			})
		})
	})
	return card
}

// placeRow says what was decided in a place, and goes there.
func (v *sideView) placeRow(m *docMerge, p *mergePlace) ui.Element {
	a, pal := v.a, v.pal
	done := func() bool { a.watchModel(); return p.choice != chooseNone }
	name := func() string {
		a.watchModel()
		switch {
		case m.placeName(p) != "":
			return m.placeName(p)
		case m.name != "":
			return fmt.Sprintf(i18n.T("第 %d 行"), p.sides[0].first)
		}
		return gitFileName(m.rel)
	}
	row := ui.ButtonBase().Style(s.Height(30), s.Margin(0, 5), s.Padding(0, 9, 0, 10), s.Gap(9), s.Align(s.Center), s.Radius(7), s.Cursor(s.CursorPointer),
		s.MinWidth(0), s.Hover(s.Background(pal.hover)), fades(100))
	row.Label(func() string { return name() + " · " + m.choiceName(p) })
	v.fx.sweeps(row, func() time.Time { a.watchModel(); return m.took[p] }, 0, .25)
	row.Children(func() {
		ui.DynamicOn(done, func(on bool) {
			if on {
				gitCheck(14, pal.ok)
				return
			}
			ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Margin(0, 3), s.NoShrink(true), s.Shadow(s.BoxShadow{Spread: 2, Color: pal.warnDot}))
		})
		ui.Text(name).Style(s.SingleLine(true), s.Shrink(1), s.MinWidth(0), s.MarginRight(s.AutoMargin))
		ui.Text(func() string { a.watchModel(); return m.choiceName(p) }).Style(s.FontSize(12), s.NoWrap(true), s.NoShrink(true), s.TextColor(func() s.Color {
			if done() {
				return pal.dim
			}
			return pal.warn
		}))
	})
	row.OnClick(func() { m.visit(p) })
	return row
}

// autoCount says how much of the file was merged without asking.
func (v *sideView) autoCount(m *docMerge) {
	a, pal := v.a, v.pal
	ui.DynamicOn(func() [2]int { a.watchModel(); return m.taken() }, func(n [2]int) {
		if n == [2]int{} {
			ui.Box().Style(s.Height(6))
			return
		}
		ui.Row().Style(s.Margin(5, 13, 0), s.Padding(7, 0, 9), s.Gap(5), s.Align(s.Center), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.line),
			s.FontSize(12), s.FixedLineHeight(18), s.TextColor(pal.dim)).Children(func() {
			ui.Text(gitPlural("已自动合并 %d 处", n[0]+n[1])).Style(s.NoWrap(true), s.MarginRight(s.AutoMargin))
			words := m.words()
			for _, k := range [2]int{1, 0} {
				if n[k] > 0 {
					ui.Icon(words[k].icon).Style(s.FontSize(14), s.NoShrink(true))
					ui.Text(fmt.Sprint(n[k]))
				}
			}
		})
	})
}

// primary gives a menu's button the look of a primary button.
func (v *sideView) primary(b ui.Element, label string) ui.Element {
	t := ui.Untrack(v.c.Theme)
	look := v.a.paperLook // as button's
	look.Dark = t.Dark
	pal := settingsColors(t, look)
	const r = float32(8.5)
	b.Style(s.Height(30), s.Padding(0, 14), s.Radius(r), s.Align(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer),
		s.Shadow(s.BoxShadow{Y: 2, Blur: 6, Spread: -1, Color: pal.primaryShadow}))
	b.Draw(func(p *ui.Painter, rect ui.Rect) {
		top, bot := pal.primaryTop, pal.primaryBot
		if p.Hovered() {
			top, bot = pal.primaryHoverTop, pal.primaryHoverBot
		}
		p.FillGradient(rect, ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{{Color: top}, {Color: bot, At: 1}}}, r)
		p.Border(rect, pal.primaryRim, 1, r)
	})
	b.Children(func() {
		ui.Text(label).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(pal.primaryText), s.NoWrap(true))
	})
	return b
}

// ---- the last line

const (
	gitFootPlain = iota
	gitFootBusy
	gitFootOK
	gitFootFailed
)

// gitFoot is what the last line of the panel tells, and its button.
type gitFoot struct {
	icon       *ui.SVG
	tone       int
	title, sub string
	button     string
	do         int
	off        bool // the button cannot be used now
	reason     string
	link       string // after the reason
	linkDo     int
}

// foot is the last line of the panel: how it stands with the others that have
// the files, and what can be done about it.
func (v *sideView) foot(key string, order int, there func() bool, get func() gitFoot, do func(int)) {
	a, fx, pal := v.a, v.fx, v.pal
	state := ui.NewMemo(func() gitFoot { a.watchModel(); return get() })
	busy := func() bool { return state.Get().tone == gitFootBusy }
	v.card(sideFoot, order, key, there, func() {
		bar := ui.AnimateTo(func() float32 { return b2f(busy()) }, ui.Animation{Duration: 200 * time.Millisecond})
		line := ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Height(2)).IgnoreInput(true)
		line.Draw(func(p *ui.Painter, r ui.Rect) {
			o := bar.Peek()
			if o == 0 || p.ReduceMotion() {
				return
			}
			p.AnimationFrame()
			q := gitRunEase(float32(p.Now().UnixMilli()%1050) / 1050)
			w := .4 * r.W
			run := ui.Rect{X: r.X + w*lerp(-1, 2.6, q), Y: r.Y, W: w, H: r.H}
			p.FillGradient(run, ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{{Color: pal.current.Alpha(0)}, {Color: pal.current.Alpha(o), At: 1}}}, 0)
		})
		ui.Effect(func() { bar.Get(); line.Repaint() })

		content := ui.Column().Style(v.f.settles(), s.NoShrink(true))
		content.Children(func() {
			row := ui.Row().Style(s.Align(s.Center),
				s.MinHeight(v.either(56, 44)), s.Gap(v.either(10, 9)),
				s.PaddingTop(v.either(9, 6)), s.PaddingRight(v.either(10, 7)), s.PaddingBottom(v.either(9, 6)), s.PaddingLeft(15))
			row.Children(func() {
				type what struct {
					icon       *ui.SVG
					tone       int
					title, sub string
				}
				first := true
				ui.DynamicOn(func() what { f := state.Get(); return what{f.icon, f.tone, f.title, f.sub} }, func(f what) {
					comes := s.Of()
					if !first {
						v.l.ease(sideFoot, 180*time.Millisecond)
						comes = fx.comes(0, 140, 4, 4)
					}
					first = false
					ink, icon := pal.ink, pal.dim
					switch f.tone {
					case gitFootFailed:
						ink, icon = pal.err, pal.err
					case gitFootOK:
						icon = pal.ok
					}
					switch {
					case f.icon == iconLoader:
						gitSpinner(16, icon).Style(comes)
					case f.icon == iconCheck:
						gitCheck(16, icon).Style(comes)
					default:
						ui.Icon(f.icon).Style(s.FontSize(16), s.TextColor(icon), s.NoShrink(true), comes)
					}
					ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), comes, s.Direction(func() s.Axis {
						if v.below() {
							return s.Horizontal
						}
						return s.Vertical
					}), s.Gap(v.either(0, 9))).Children(func() {
						ui.Text(f.title).Key("side-foot-title").Style(s.FontSize(12.5), s.FixedLineHeight(18), s.TextColor(ink), s.SingleLine(true), s.NoShrink(v.below)).TooltipTruncated()
						ui.Text(f.sub).Style(s.FontSize(12), s.FixedLineHeight(v.either(17, 18)), s.TextColor(pal.dim), s.SingleLine(true), s.MinWidth(0), s.Shrink(1)).TooltipTruncated()
					})
				})
				named := true
				type act struct {
					label string
					do    int
					off   bool
				}
				var last act
				held := false // the button that went had the focus
				ui.DynamicOn(func() act { f := state.Get(); return act{f.button, f.do, f.off} }, func(b act) {
					if v.l.footBtn.Valid() {
						held = v.l.footBtn.Focused() || held && last.off
					}
					v.l.footBtn = ui.Element{}
					was := last
					last = b
					if b.label == "" {
						return
					}
					// Who writes goes on while a sync or a push is under way.
					el := a.button("side-foot-button", b.label, sbtnSecondary, b.off).KeepFocus().OnClick(func() { do(b.do) })
					if !named && (b.label != was.label || b.do != was.do) {
						el.Style(fx.comes(0, 140, 4, 4))
					}
					named = false
					if held && !b.off && !v.c.FocusTakesText() {
						el.Focus(ui.FocusOptions{PreventScroll: true})
					}
					v.l.footBtn = el
				})
			})
			type why struct {
				reason, link string
				do           int
			}
			ui.DynamicOn(func() why { f := state.Get(); return why{f.reason, f.link, f.linkDo} }, func(k why) {
				if k.reason == "" {
					return
				}
				ui.RichText(func() {
					ui.Text(k.reason)
					if k.link != "" {
						ui.Text(" ")
						ui.Link(k.link, "").Key("side-foot-link").Style(s.TextColor(pal.link)).OnClick(func() { do(k.do) })
					}
				}).Style(s.FontSize(12), s.FixedLineHeight(19), s.TextColor(pal.dim), s.PaddingLeft(15), s.PaddingRight(15), s.PaddingBottom(v.either(11, 9)),
					s.MarginTop(v.either(0, -4)), s.Pretty(true), fx.comes(60, 160, 6, 4))
			})
		})
	})
}

// gitRunEase is how the light runs along the last line while it works.
var gitRunEase = ui.CubicBezier(.4, .1, .5, 1)

func gitSpinner(size float32, c s.Color) ui.Element {
	return ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true)).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
		turn := float32(0)
		if !p.ReduceMotion() {
			p.AnimationFrame()
			turn = float32(p.Now().UnixMilli()%900) / 900 * 2 * math.Pi
		}
		var path ui.Path
		radius := r.W * 9 / 24
		const from, sweep = float32(0), float32(1.56 * math.Pi)
		for i := range 33 {
			at := float64(turn + from + sweep*float32(i)/32)
			x, y := r.X+r.W/2+radius*float32(math.Cos(at)), r.Y+r.H/2+radius*float32(math.Sin(at))
			if i == 0 {
				path.MoveTo(x, y)
			} else {
				path.LineTo(x, y)
			}
		}
		p.StrokePath(path.Cap(ui.RoundCap), r.W/12, c)
	})
}

// ---- the button in the toolbar

// gitBadge is what the button in the toolbar tells about what its panel shows.
type gitBadge struct {
	kind  uint8
	count int
}

const (
	gitBadgeNone uint8 = iota
	gitBadgeChanges
	gitBadgeConflicts
	gitBadgeBusy
	gitBadgeFailed
)

func (a *App) paintSideBadge(dark bool, get func() gitBadge) {
	pal := gitColors(dark)
	pops := func(t float32) float32 {
		// A little more than its size, and back.
		if t < .6 {
			return ui.EaseOut(t/.6) * 1.18
		}
		return lerp(1.18, 1, ui.EaseOut((t-.6)/.4))
	}
	ui.DynamicOn(func() gitBadge { a.watchModel(); return get() }, func(b gitBadge) {
		enter := s.Of(ui.Animate(&ui.Transition{Pose: true, Opacity: true, Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: pops}}), s.Enter(s.Scale(.3), s.Opacity(.3)))
		dot := func(c s.Color) ui.Element {
			return ui.Box().Key("side-toolbar-dot").Style(s.Position(s.Absolute), s.Top(1), s.Right(1), s.Width(7), s.Height(7), s.Radius(3.5), s.Background(c), enter).PassThrough(true)
		}
		switch b.kind {
		case gitBadgeBusy:
			c := pal.current
			ui.Box().Key("side-toolbar-busy").Style(s.Position(s.Absolute), s.Top(1), s.Right(1), s.Width(7), s.Height(7)).PassThrough(true).Draw(func(p *ui.Painter, r ui.Rect) {
				size, alpha := float32(1), float32(1)
				if !p.ReduceMotion() {
					p.AnimationFrame()
					wave := (1 - float32(math.Cos(2*math.Pi*float64(p.Now().UnixMilli()%1000)/1000))) / 2
					size, alpha = lerp(1, .55, wave), lerp(1, .5, wave)
				}
				d := r.W * size
				p.Fill(ui.Rect{X: r.X + (r.W-d)/2, Y: r.Y + (r.H-d)/2, W: d, H: d}, c.Alpha(alpha), d/2)
			})
		case gitBadgeFailed:
			dot(pal.failed)
		case gitBadgeChanges, gitBadgeConflicts:
			ink := white
			bg := a.accentNow
			if b.kind == gitBadgeConflicts {
				ink, bg = pal.badgeInk, func() s.Color { return pal.badge }
			}
			label := fmt.Sprint(b.count)
			if b.count > 99 {
				label = "99+"
			}
			ui.Row().Key("side-toolbar-count").Style(
				s.Position(s.Absolute), s.Right(-3), s.Top(-1), s.MinWidth(14), s.Height(13), s.Padding(0, 4), s.Radius(7), s.Background(bg),
				s.Align(s.Center), s.Justify(s.Center), enter,
			).PassThrough(true).Children(func() {
				ui.Text(label).Style(s.FontSize(8.5), s.FontWeight(700), s.TextColor(ink), s.SingleLine(true))
			})
		}
	})
}

// sideButton puts a button that opens a panel into the toolbar.
func (a *App) sideButton(key string, shows sideKind, open func() s.Color, dark bool, badge func() gitBadge, tip func() string, toggle func(), button func() ui.Element) {
	ui.Box().Key(key).Style(s.Width(30), s.Height(30), s.NoShrink(true)).Children(func() {
		b := button()
		b.Style(s.Dynamic(func() s.Attr {
			a.watchModel()
			if a.sideAsked() != shows {
				return s.Of()
			}
			return s.Background(open())
		}))
		b.Tooltip(func() string { a.watchModel(); return tip() }).OnClick(toggle)
		a.paintSideBadge(dark, badge)
	})
}
