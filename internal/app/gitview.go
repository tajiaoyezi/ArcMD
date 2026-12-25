package app

import (
	"fmt"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/Ciao1019/ArcMD/internal/vault"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// gitView is the version control panel while it shows: its title row and the
// cards that a sideLayout places. Boxes stay for as long as the panel does;
// what is in them follows the state.
type gitView struct {
	a    *App
	p    *gitPanelState
	l    *sideLayout
	f    *sideFrame
	c    *ui.Context
	fx   *gitFX
	pal  gitPalette
	dark bool

	free     *ui.Memo[bool]   // an operation can begin
	expanded *ui.Memo[string] // the version that shows its files
	minute   *ui.Signal[int]  // brings the times up to date
	sweep    *ui.Signal[time.Time]
	boxes    map[string]ui.Element // the rows with what they show below them
	fileMove *ui.Transition        // how the row of one file comes and leaves
}

// gitView makes the parts of the panel.
func (a *App) gitView(l *sideLayout, pal gitPalette) {
	p := &a.gitPanel
	p.ensure()
	v := &gitView{a: a, p: p, l: l, f: l.f, c: ui.Current(), pal: pal, dark: a.paperDark, boxes: map[string]ui.Element{}}
	v.fx = newGitFX(a, func(now time.Time) {
		p.commits.step(now)
		p.events.step(now)
	})
	p.fx = v.fx
	p.commits.settle()
	p.events.settle()
	v.free = ui.NewMemo(func() bool { a.watchModel(); return p.busy == gitIdle && p.pending == nil })
	v.expanded = ui.NewMemo(func() string { a.watchModel(); return p.expanded })
	v.minute = ui.NewSignal(0)
	v.sweep = ui.NewSignal(time.Time{})
	v.fileMove = &ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: sideEase}, ExitDuration: 170 * time.Millisecond}
	var stop func()
	var tick func()
	tick = func() {
		stop = v.c.After(time.Minute, func() {
			v.minute.Set(v.minute.Peek() + 1)
			if p.commits.filled {
				a.gitRows(gitCue{})
			}
			tick()
		})
	}
	tick()
	ui.OnCleanup(func() {
		stop()
		if p.fx == v.fx {
			p.fx = nil
		}
	})
	ui.Watch(func() bool { a.watchModel(); return p.busy == gitReading }, func(on, _ bool) {
		if on && !v.fx.still() {
			v.sweep.Set(v.fx.now())
			v.fx.until(v.fx.now(), 660)
		}
	})
	v.title()
	v.branchCard()
	v.timeline()
	v.changeCard()
	v.foot()
	v.blankCard()
}

// repo reports whether the space has a repository.
func (v *gitView) repo() bool { v.a.watchModel(); return v.p.snap.IsRepo }

// below reports whether the panel is below the document.
func (v *gitView) below() bool { v.a.watchModel(); return v.a.sideBelow() }

// slim reports whether the panel below the document is too narrow for the
// files and the message side by side.
func (v *gitView) slim() bool {
	return v.f.area()-v.f.left()-v.f.base() <= sideWide
}

// card makes a part of the panel: a box that stays, for the layout to place,
// and in it a card that comes in as the order-th when the panel opens.
func (v *gitView) card(part, order int, key string, content func()) {
	a, pal := v.a, v.pal
	box := ui.Themed(func() *ui.Theme { a.watchModel(); return a.sideTheme() }).Key("side-" + key)
	box.Style(s.Direction(s.Vertical), s.Background(s.Transparent), s.Radius(12), s.Shadow(func() s.BoxShadow {
		if q := v.f.travel(); q < 1 {
			return s.BoxShadow{Y: 12, Blur: 30, Spread: -10, Color: pal.flyingShadow.Alpha(1 - seg(q, .8, 1))}
		}
		return s.BoxShadow{}
	}))
	// What does not show takes no keys either.
	box.Hidden(func() bool {
		a.watchModel()
		return a.gitPanel.snap.IsRepo == (part == sideBlank) || part == sideTimeline && v.f.narrow()
	})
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
}

// sweeps has a band cross a card when the user asked to read again.
func (v *gitView) sweeps(card ui.Element) {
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

// sideTheme is the theme of the panel's cards: the paper's, in the font of
// the interface.
func (a *App) sideTheme() *ui.Theme {
	t := documentTheme(a.paperDark)
	return a.withUIFont(t, t.Font)
}

// swaps shows a text that comes in anew whenever it changes.
func (v *gitView) swaps(text func() string, delay, ms, y float32, attrs ...s.Attr) {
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

func (v *gitView) title() {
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
		row := ui.Row().Key("git-title").Style(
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
			// The branch needs the room more than these do.
			ui.Show(func() bool { return room() >= 240 }, func() {
				ui.Icon(iconGitBranch).Style(s.FontSize(15), s.TextColor(s.Palette.Text.Alpha(.8)), s.NoShrink(true)).IgnoreInput(true)
			})
			named := float32(270)
			if i18n.Language() == "en" {
				named = 320
			}
			ui.Show(func() bool { return room() >= named }, func() {
				ui.Text(i18n.T("版本控制")).Style(s.FontWeight(600), s.NoWrap(true), s.NoShrink(true)).IgnoreInput(true)
			})
			ui.Show(v.repo, v.branchButton)
			ui.Show(func() bool { return v.f.titleBelow() && v.repo() && !v.f.narrow() }, func() { v.heading(true) }, func() { ui.Spacer() })
			ui.Show(v.repo, func() {
				a.iconMenuButton("git-more", iconEllipsis, i18n.T("版本控制的更多操作"), i18n.T("更多"), false, v.moreMenu,
					ui.PopoverMenuButtonOptions{Placement: ui.Placement{Align: s.End, Offset: 6}}).Style(s.NoShrink(true), s.Margin(0, 1))
			})
			ui.DynamicOn(v.below, func(below bool) {
				icon, label := iconPanelBottom, i18n.T("移到下边")
				if below {
					icon, label = iconPanelRight, i18n.T("移到右边")
				}
				iconButton("git-place", icon, label, a.withKey(label, "panel-place"), false).Style(s.NoShrink(true), s.Margin(0, 1)).OnClick(a.switchSidePlace)
			})
			iconButton("git-close", iconX, i18n.T("收起面板"), a.withKey(i18n.T("收起面板"), "git"), false).Style(s.NoShrink(true), s.Margin(0, 1)).OnClick(a.closeGitPanel)
		})
	})
}

func (v *gitView) branchButton() {
	a, p := v.a, v.p
	open := ui.NewSignal(false)
	t := ui.Untrack(v.c.Theme)
	b := a.menuButton(v.branchMenu, ui.PopoverMenuButtonOptions{Open: open, Placement: ui.Placement{Align: s.Start, Offset: 6}})
	b.Key("git-branch").Style(
		s.Height(24), s.Padding(0, 7, 0, 9), s.MarginStart(3), s.Radius(7), s.Gap(4), s.Align(s.Center), s.FontSize(12.5), s.MinWidth(0), s.Shrink(1),
		s.Background(hoverFill(t)), s.Hover(s.Background(glass(t))), s.When(open.Get, s.Background(glass(t))), s.Cursor(s.CursorPointer),
	).Label(func() string {
		a.watchModel()
		if p.snap.Detached {
			return i18n.T("现在不在任何分支上")
		}
		return fmt.Sprintf(i18n.T("当前分支：%s"), p.snap.Branch)
	})
	b.Children(func() {
		v.swaps(func() string {
			a.watchModel()
			if p.snap.Detached {
				return i18n.T("不在分支上")
			}
			return p.snap.Branch
		}, 0, 140, 4, s.SingleLine(true), s.MinWidth(0), s.Shrink(1), s.MaxWidth(180))
		ui.Icon(iconChevronDown).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
	})
	p.branchBtn = b
}

func (v *gitView) branchMenu(m *editor.PopupMenu) {
	a, p := v.a, v.p
	busy := p.busy != gitIdle && p.busy != gitReading || p.snap.PendingMerge != nil
	isMain := func(name string) bool { return name == "main" || name == "master" }
	branches := slices.Clone(p.snap.Branches)
	slices.SortStableFunc(branches, func(x, y spacegit.BranchInfo) int { return int(b2f(isMain(y.Name)) - b2f(isMain(x.Name))) })
	var others []string
	for _, b := range branches {
		menuCheckItem(m, iconGitBranch, b.Name, b.IsCurrent).Disabled(busy).OnClick(func() { a.gitSwitchBranch(b.Name) })
		if !b.IsCurrent && !isMain(b.Name) {
			others = append(others, b.Name)
		}
	}
	if len(p.snap.Branches) > 0 {
		m.Separator()
	}
	menuItem(m, iconPlus, i18n.T("新建分支…")).Disabled(busy || !p.snap.HasHead).OnClick(a.openBranchCard)
	if len(others) > 0 {
		submenuItem(m, iconTrash, i18n.T("删除分支"), func(m *editor.PopupMenu) {
			for _, name := range others {
				menuItem(m, iconGitBranch, name).Disabled(busy).OnClick(func() { a.gitAskDelete(name) })
			}
		})
	}
}

func (v *gitView) moreMenu(m *editor.PopupMenu) {
	a, p := v.a, v.p
	busy := p.busy != gitIdle && p.busy != gitReading
	merging := p.snap.PendingMerge != nil
	commits := func(n int) string {
		if n == 0 {
			return ""
		}
		return gitPlural("%d 个提交", n)
	}
	menuItem(m, iconDownload, i18n.T("拉取")).Trailing(commits(p.timeline.Behind)).
		Disabled(busy || merging || p.snap.Detached).OnClick(a.gitPull)
	menuItem(m, iconUpload, i18n.T("推送")).Trailing(commits(p.timeline.Ahead)).
		Disabled(busy || merging || p.snap.Detached || !p.snap.HasHead).OnClick(a.gitPush)
	if merging {
		menuItem(m, iconUndo, i18n.T("放弃合并")).Disabled(busy).OnClick(a.gitAbortMerge)
	}
	m.Separator()
	menuItem(m, iconPlus, i18n.T("新建分支…")).Disabled(busy || merging || !p.snap.HasHead).OnClick(a.openBranchCard)
	menuItem(m, iconSettings, i18n.T("远端设置…")).OnClick(a.openGitRemoteModal)
	m.Separator()
	menuItem(m, iconRefresh, i18n.T("重新读取")).Disabled(busy).OnClick(a.gitReload)
}

// heading names the two timelines and counts what they hold. It is on the
// timeline's card beside the document, and in the title row below it, which
// leaves room for one more version.
func (v *gitView) heading(inTitle bool) {
	ink, dim := v.pal.ink, v.pal.dim
	row := ui.Row().Key("git-heading").Style(s.Align(s.Center), s.FontSize(13))
	if inTitle {
		ink, dim = s.Palette.Text, s.Palette.TextMuted
		row.Style(s.Grow(1), s.MinWidth(0), s.Height(sideTitleLow), s.Padding(0, 9, 0, 11))
	} else {
		row.Style(s.Height(45), s.NoShrink(true), s.Padding(0, 17, 0, 16))
	}
	row.Children(func() {
		if !inTitle {
			ui.Box().Style(s.Width(16), s.Height(16), s.MarginEnd(4), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
				paintGitGlyph(p, r, dim)
			}).IgnoreInput(true)
		}
		ui.Row().Role(ui.RoleTabList).Label(i18n.T("版本控制")).Style(s.NoShrink(true)).Children(func() {
			first := v.tab(false, inTitle, i18n.T("检查点"), ink, dim)
			second := v.tab(true, inTitle, i18n.T("动态"), ink, dim)
			first.OnShortcut(0, ui.KeyRight, func() { v.a.gitTab(true); second.Focus(gitByKey) })
			second.OnShortcut(0, ui.KeyLeft, func() { v.a.gitTab(false); first.Focus(gitByKey) })
		})
		ui.Box().Style(s.Grow(1)).IgnoreInput(true)
		v.count(dim)
	})
}

func (v *gitView) tab(activity, inTitle bool, label string, ink, dim s.Color) ui.Element {
	on := func() bool { v.a.watchModel(); return v.p.activity == activity }
	tab := ui.ButtonBase().Role(ui.RoleTab).AccessSelected(on).Label(label).OnClick(func() { v.a.gitTab(activity) })
	tab.Key(fmt.Sprintf("git-tab-%t", activity)).Style(
		s.Padding(2, 6), s.Radius(6), s.TextColor(dim), s.Hover(s.TextColor(ink)), s.When(on, s.TextColor(ink), s.FontWeight(600)),
		s.Cursor(s.CursorPointer), ui.Animate(&ui.Transition{Colors: true, Animation: ui.Animation{Duration: 120 * time.Millisecond}}),
	)
	if inTitle {
		tab.Style(s.Padding(3, 8), s.Radius(7), s.When(on, s.Background(hoverFill(ui.Untrack(v.c.Theme)))))
	}
	tab.Children(func() { ui.Text(label).Style(s.NoWrap(true)) })
	return tab
}

// paintGitGlyph draws a line with a branch beside the names of the timelines.
func paintGitGlyph(p *ui.Painter, r ui.Rect, c s.Color) {
	at := func(x, y float32) (float32, float32) { return r.X + x, r.Y + y }
	var line ui.Path
	x, y := at(4.2, 5)
	line.MoveTo(x, y)
	x, y = at(4.2, 10.2)
	line.LineTo(x, y)
	x1, y1 := at(4.2, 11.75)
	x2, y2 := at(5.45, 13)
	x, y = at(7, 13)
	line.CubeTo(x1, y1, x2, y2, x, y)
	x, y = at(10, 13)
	line.LineTo(x, y)
	p.StrokePath(&line, 1.7, c.Alpha(.45))
	x, y = at(3.35, 11.5)
	p.Fill(ui.Rect{X: x, Y: y, W: 1.7, H: 3}, c.Alpha(.45), 0)
	x, y = at(2.1, 1.2)
	p.Fill(ui.Rect{X: x, Y: y, W: 4.2, H: 4.2}, c, 2.1)
	x, y = at(9.9, 10.9)
	p.Fill(ui.Rect{X: x, Y: y, W: 4.2, H: 4.2}, c.Alpha(.75), 2.1)
}

type gitCountText struct {
	text string
	busy bool
}

// gitCountText is what the heading tells at its right, the branches only
// where there is room for them.
func (a *App) gitCountText(short bool) gitCountText {
	p := &a.gitPanel
	switch p.busy {
	case gitPushing:
		if p.canceled {
			return gitCountText{i18n.T("正在取消…"), true}
		}
		return gitCountText{i18n.T("正在推送…"), true}
	case gitPulling:
		if p.canceled {
			return gitCountText{i18n.T("正在取消…"), true}
		}
		return gitCountText{i18n.T("正在拉取…"), true}
	case gitReading:
		return gitCountText{i18n.T("正在读取…"), true}
	}
	if a.gitPanelConflictCount() > 0 {
		return gitCountText{i18n.T("等你决定"), false}
	}
	if !p.commits.filled {
		return gitCountText{}
	}
	if p.activity {
		return gitCountText{gitPlural("%d 条动态", p.events.done()), false}
	}
	n := p.timeline.Total
	for _, c := range p.timeline.Nodes {
		if c.Incoming {
			n++
		}
	}
	if short {
		return gitCountText{gitPlural("%d 个版本", n), false}
	}
	return gitCountText{gitPlural("%d 个版本 · %d 个分支", n, max(1, p.timeline.BranchCount)), false}
}

func (v *gitView) count(dim s.Color) {
	short := func() bool {
		return i18n.Language() == "en" && !v.f.titleBelow() && v.a.sideWidth(v.c.Size().Get()) < 380
	}
	first := true
	ui.DynamicOn(func() gitCountText { v.a.watchModel(); return v.a.gitCountText(short()) }, func(t gitCountText) {
		el := ui.Text(t.text).Key("git-count").Style(s.SingleLine(true), s.Shrink(1), s.MinWidth(0), s.TextColor(dim), s.FontFeatures("tnum")).IgnoreInput(true)
		if t.busy {
			v.fx.shimmers(el)
		} else if !first {
			el.Style(v.fx.comes(0, 100, 0, 4))
		}
		first = false
	})
}

// ---- a new branch

func (v *gitView) branchCard() {
	a, p := v.a, v.p
	open := func() bool { v.a.watchModel(); return p.branchOpen && p.snap.IsRepo }
	shown := opens(open, 150, 140)
	box := ui.Themed(func() *ui.Theme { a.watchModel(); return a.sideTheme() }).Key("side-branch").
		Style(s.Direction(s.Vertical), s.Background(s.Transparent), s.Radius(12))
	v.l.parts[sideBranch] = box
	box.Children(func() {
		ui.Show(func() bool { return open() || shown.Get() > 0 }, func() {
			card := ui.Column().Key("git-new-branch").Style(
				s.Radius(12), s.Background(v.pal.card), s.TextColor(v.pal.ink), s.FontSize(13),
				s.Shadow(s.BoxShadow{Spread: 1, Color: v.pal.rim}, s.BoxShadow{Y: 1, Blur: 3, Color: v.pal.shadow}),
				ui.LiveOpacity(func() float32 {
					if open() {
						return 1
					}
					return max(0, 1-(1-shown.Get())/.7)
				}),
			).OnShortcut(0, ui.KeyEscape, a.closeBranchCard)
			card.Children(func() {
				inside := ui.Column().Style(s.Padding(10))
				unfolds(card, inside, shown.Get)
				inside.Children(func() {
					inner := ui.Column().Style(s.Radius(10), s.BorderWidth(1), s.BorderColor(v.pal.current),
						s.Shadow(s.BoxShadow{Spread: .5, Color: v.pal.current}), v.fx.comes(30, 160, 6, 4))
					inner.Children(func() {
						ui.Text(i18n.T("从当前版本新开一个分支")).Style(s.FontSize(12.5), s.FixedLineHeight(18), s.TextColor(v.pal.dim), s.Padding(9, 12, 0, 12))
						in := a.textInput(&p.branchName).Placeholder(i18n.T("分支名")).OnSubmit(a.gitCreateBranch)
						v.bare(in.Element).Key("git-branch-name").Label(i18n.T("分支名")).Style(s.Padding(11, 12, 8, 12))
						v.resumes("branch", in, func(start, end int) { in.SetTextSelection(start, end) })
						ui.Effect(func() {
							a.watchModel()
							if p.branchFocus {
								p.branchFocus = false
								in.Focus(ui.FocusOptions{PreventScroll: true})
							}
						})
						ui.Row().Style(s.Justify(s.End), s.Gap(6), s.Padding(0, 7, 7, 7)).Children(func() {
							a.button("git-branch-cancel", i18n.T("取消"), sbtnGhost, false).OnClick(a.closeBranchCard)
							a.button("git-branch-ok", i18n.T("创建并切换"), sbtnPrimary, false).OnClick(a.gitCreateBranch)
						})
					})
				})
			})
		})
	})
}

// gitField is a field of the panel that takes text.
type gitField interface {
	Focused() bool
	TextSelection() (start, end int)
}

// resumes has a field that is made anew under the user's hands, as when the
// desktop turns dark, go on with the caret where it was. sel puts it there.
func (v *gitView) resumes(key string, in gitField, sel func(start, end int)) {
	if was := v.p.fields[key]; was != nil && ui.Untrack(was.Focused) {
		sel(was.TextSelection())
	}
	v.p.fields[key] = in
}

// bare takes the look of an input away: what is around it draws one.
func (v *gitView) bare(in ui.Element) ui.Element {
	return in.Style(s.Background(s.Transparent), s.BorderWidth(0), s.Radius(0), s.Shadow(s.BoxShadow{}), s.TextColor(v.pal.ink), s.PlaceholderColor(v.pal.dim.Alpha(.85)), s.FixedLineHeight(20)).FocusRing(false)
}

// ---- the two timelines

func (v *gitView) timeline() {
	v.card(sideTimeline, 1, "git-timeline", func() {
		ui.Show(func() bool { return !v.f.titleBelow() }, func() { v.heading(false) })
		// A repository made anew has new lists.
		ui.DynamicOn(func() *gitList {
			v.a.watchModel()
			if v.p.activity {
				return v.p.events
			}
			return v.p.commits
		}, v.list)
	})
}

func (v *gitView) list(list *gitList) {
	label := i18n.T("检查点")
	if list.events {
		label = i18n.T("动态")
	}
	lanes := ui.NewMemo(list.lanes)
	indent := ui.AnimateTo(func() float32 { return list.indent(lanes.Get()) }, ui.Animation{Duration: 130 * time.Millisecond, Ease: gitEase})
	// It starts at its end. Made anew, as for another lightness, it stays
	// where the user scrolled it.
	y := ui.Untrack(list.scroll.Y)
	if !list.placed || y > ui.Untrack(list.scroll.MaxY)-1 {
		y = math.MaxFloat32
	}
	list.placed = true
	list.scroll.ScrollTo(0, y)
	scroll := ui.ScrollView().Key("git-list").Style(s.MinHeight(0), s.Shrink(1)).TrackScroll(list.scroll).FollowEnd()
	if list.events { // its rows take no keys, it scrolls by them
		scroll.Focusable().FocusRingOffset(-3).Label(i18n.T("动态")).Style(s.Radius(6, 6, 12, 12))
	}
	list.view = scroll
	fadesEdge(scroll, 180, list.scroll.Y)
	scroll.Children(func() {
		column := ui.Column().Key("git-rows").Role(ui.RoleList).Label(label).Style(
			s.PaddingTop(func() float32 {
				if v.f.titleBelow() {
					return 7
				}
				return 0
			}),
			s.PaddingBottom(func() float32 {
				if v.f.titleBelow() {
					return 9
				}
				return 11
			}),
		)
		list.column = column
		ui.Watch(v.f.clock.Settled, func(there, _ bool) {
			if there && !list.events {
				v.keep(list)
			}
		})
		ui.Watch(list.scroll.MaxY, func(now, was float32) {
			if list.older {
				list.older = false
				list.scroll.ScrollTo(0, ui.Untrack(list.scroll.Y)+now-was)
			}
		})
		column.Children(func() {
			ui.For(func() []string { list.rev.Get(); return list.shown }, func(k string) string { return k }, func(k string) {
				v.row(list, k, indent.Get)
			})
			ui.Show(func() bool { list.rev.Get(); return list.filled && len(list.shown) == 0 }, func() {
				ui.Text(i18n.T("提交以后，版本会出现在这里。")).Style(s.FontSize(12.5), s.TextColor(v.pal.dim), s.Padding(6, 17, 10, 16))
			})
		})
		column.DrawOver(func(p *ui.Painter, r ui.Rect) { list.paint(p, r, v.fx, v.pal, ui.Untrack(lanes.Get)) })
		ui.Effect(func() {
			list.rev.Get()
			v.fx.tick.Get()
			indent.Get()
			column.Repaint()
		})
	})
}

func (v *gitView) row(list *gitList, key string, indent func() float32) {
	fx := v.fx
	r := func() *gitRow { return list.row(key) }
	box := ui.Column().Key(key).Style(s.NoShrink(true), ui.LiveOpacity(func() float32 {
		if m := &r().m; !m.gone.IsZero() {
			return 1 - fx.part(m.gone, 0, gitLeave*.7)
		}
		return 1
	}))
	v.boxes[key] = box
	box.Children(func() {
		inside := ui.Column()
		unfolds(box, inside, func() float32 {
			m := &r().m
			if !m.gone.IsZero() {
				return 1 - sideEase(fx.part(m.gone, 0, gitLeave))
			}
			if m.grow == 0 {
				return 1
			}
			return gitGrowEase(fx.part(m.born, 0, m.grow))
		})
		inside.Children(func() {
			switch kind := ui.Untrack(func() gitKind { return r().kind }); {
			case kind.quiet():
				v.quietRow(list, key, r, indent)
			case kind == gitEventRow:
				v.eventRow(list, key, r, indent)
			default:
				v.commitRow(list, key, r, indent)
			}
		})
	})
}

// marked draws the fill of a row under the pointer or with the focus.
func (v *gitView) marked(row ui.Element, y float32, on func() bool) {
	ui.Box().Style(
		s.Position(s.Absolute), s.Left(7), s.Right(7), s.Top(y), s.Bottom(y), s.Radius(8), s.Background(v.pal.hover),
		s.Opacity(0), s.GroupHover(s.Opacity(1)), s.When(on, s.Opacity(1)), fades(100),
		s.When(row.FocusVisible, s.Opacity(1), s.BorderWidth(1.5), s.BorderColor(v.pal.current)),
	).IgnoreInput(true)
}

// gitByKey shows the focus an arrow key moved, also after a click.
var gitByKey = ui.FocusOptions{FocusVisible: true}

// steps has the arrow keys go through the rows.
func (v *gitView) steps(list *gitList, row ui.Element, key string) {
	step := func(by int) func() {
		return func() {
			for i := slices.Index(list.shown, key) + by; i >= 0 && i < len(list.shown); i += by {
				if el, ok := list.at[list.shown[i]]; ok {
					el.Focus(gitByKey)
					return
				}
			}
		}
	}
	row.OnShortcut(0, ui.KeyUp, step(-1))
	row.OnShortcut(0, ui.KeyDown, step(1))
}

// quietRow is a line that stands for others: the commits of a branch left
// behind, or what is not read yet.
func (v *gitView) quietRow(list *gitList, key string, r func() *gitRow, indent func() float32) {
	pal := v.pal
	fold := ui.Untrack(func() bool { return r().kind == gitFoldRow })
	row := ui.Row().Key("row").Group().Focusable().FocusRing(false).Role(ui.RoleListItem)
	list.at[key] = row
	left := float32(40)
	if list.events {
		left = 62
	}
	row.Style(s.Height(30), s.Align(s.Center), s.PaddingStart(func() float32 { return left + indent() }), s.PaddingEnd(17),
		s.FontSize(12.5), s.TextColor(pal.dim), s.Cursor(s.CursorPointer), v.fx.rises(func() gitRise { return r().m.rise }))
	v.steps(list, row, key)
	row.Children(func() {
		v.marked(row, 2, func() bool { return false })
		if !fold {
			ui.Text(func() string { return r().title }).Style(s.NoWrap(true))
			return
		}
		ui.Icon(iconGitBranch).Style(s.FontSize(14), s.NoShrink(true))
		ui.Text(func() string { return r().title }).Style(s.SingleLine(true), s.Shrink(1), s.MinWidth(0), s.TextColor(pal.ink), s.Margin(0, 7, 0, 5)).TooltipTruncated()
		ui.Text(func() string { return gitPlural("%d 个提交", r().count) }).Style(s.NoWrap(true), s.NoShrink(true))
		ui.Box().Style(s.Grow(1))
		turn := ui.AnimateTo(func() float32 {
			if r().open {
				return 90
			}
			return 0
		}, ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseOut})
		ui.Icon(iconChevronRight).Style(s.FontSize(14), s.NoShrink(true), ui.LivePose(func() s.Transform { return s.Transform{Rotate: turn.Get()} }))
	})
	if fold {
		row.Label(func() string { return r().title + i18n.T("，") + gitPlural("%d 个提交", r().count) })
		row.Expanded(func() bool { return r().open }).OnClick(func() { v.a.gitFold(r().title) })
	} else {
		row.OnClick(v.a.gitMore)
	}
}

// tile frames the mark of a row.
func (v *gitView) tile(content func()) ui.Element {
	return ui.Box().Style(
		s.Width(22), s.Height(22), s.Radius(6), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.MarginEnd(8), s.Background(v.pal.card),
		s.Shadow(s.BoxShadow{Spread: 1, Color: v.pal.rim}, s.BoxShadow{Y: 1, Blur: 2, Color: v.pal.shadow}),
	).Children(content)
}

// gitDimmed is how a row of a branch left behind shows.
func gitDimmed(r *gitRow) float32 {
	switch {
	case r.dot != gitDotOff:
		return 1
	case r.stop:
		return .34
	}
	return .5
}

func (v *gitView) commitRow(list *gitList, key string, r func() *gitRow, indent func() float32) {
	a, fx, pal := v.a, v.fx, v.pal
	open := func() bool { return v.expanded.Get() == key }
	row := ui.Row().Key("row").Group().Focusable().FocusRing(false).Role(ui.RoleListItem).Expanded(open)
	list.at[key] = row
	hovered := hoverState(row)
	// asking says that its button asked something, and takes the focus back.
	asking := func() bool { a.watchModel(); return v.p.question != nil && v.p.asker == key }
	acts := ui.NewMemo(func() bool {
		x := r()
		return x.can && x.m.gone.IsZero() && v.free.Get() &&
			(hovered.Get() || row.FocusVisible() || row.FocusWithin() && !row.Focused() || asking())
	})
	dimmed := func() float32 { return gitDimmed(r()) }
	row.Label(func() string {
		x := r()
		parts := []string{x.title}
		if x.tag != "" {
			parts = append(parts, x.tag)
		}
		if x.up {
			parts = append(parts, i18n.T("还没推送"))
		}
		if x.kind == gitMergeRow {
			parts = append(parts, i18n.T("还没完成"))
		}
		return strings.Join(append(parts, gitWhen(x.when, a.gitNow())), i18n.T("，"))
	})
	row.Style(s.Height(35), s.Align(s.Center), s.PaddingStart(func() float32 { return 40 + indent() }), s.PaddingEnd(17),
		s.FontSize(13.5), s.Cursor(func() s.CursorShape {
			if r().node.Hash == "" {
				return s.CursorDefault // it has no files to show
			}
			return s.CursorPointer
		}))
	row.OnClick(func() { v.open(list, key) })
	v.steps(list, row, key)
	row.Children(func() {
		v.marked(row, 3, open)
		content := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), fx.rises(func() gitRise { return r().m.rise })).IgnoreInput(true)
		cut := content.Truncated()
		row.Tooltip(func() string {
			x := r()
			switch {
			case !cut.Get():
				return ""
			case x.tag == "":
				return x.title
			}
			return x.title + " · " + x.tag
		})
		content.Children(func() {
			type mark struct {
				icon   *ui.SVG
				author string
			}
			first := true
			v.tile(func() {
				ui.DynamicOn(func() mark { x := r(); return mark{x.icon, x.author} }, func(k mark) {
					box := ui.Box().Style(s.Opacity(dimmed), fades(120))
					if !first {
						box.Style(fx.comes(0, 120, 6, 4))
					}
					first = false
					box.Children(func() {
						if k.icon != nil {
							ui.Icon(k.icon).Style(s.FontSize(13), s.TextColor(pal.tint))
						} else {
							a.gitAvatar(k.author, pal, nil)
						}
					})
				})
			})
			named := true
			ui.DynamicOn(func() string { return r().title }, func(title string) {
				name := ui.Text(title).Style(s.SingleLine(true), s.Shrink(1), s.MinWidth(0), s.Opacity(dimmed), fades(120))
				if !named {
					name.Style(fx.comes(0, 120, 6, 4))
				}
				named = false
				fx.sweeps(name, func() time.Time { return r().m.sweep }, 0, false)
			})
			ui.Show(func() bool { return r().tag != "" }, func() {
				pill := ui.Row().Style(
					s.Height(20), s.Padding(0, 7), s.Radius(6), s.Align(s.Center), s.MarginStart(8), s.NoShrink(true), s.Background(pal.pill),
					s.FontSize(12), s.FontWeight(500), s.TextColor(pal.dim), s.Opacity(func() float32 {
						if r().dot == gitDotOff {
							return .5
						}
						return 1
					}),
					ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 120 * time.Millisecond}, ExitDuration: 80 * time.Millisecond}),
					s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
				)
				pill.Children(func() {
					v.swaps(func() string {
						if x := r(); x.more > 0 {
							return fmt.Sprintf("%s +%d", x.tag, x.more)
						} else if x.tag != "" {
							return x.tag
						}
						return " "
					}, 0, 110, 0, s.SingleLine(true), s.MaxWidth(102))
				})
			})
			ui.Show(func() bool { return r().kind == gitMergeRow }, func() {
				ui.Text(i18n.T("还没完成")).Style(s.FontSize(12.5), s.TextColor(pal.warn), s.MarginStart(8), s.NoWrap(true), s.NoShrink(true),
					ui.Animate(&ui.Transition{Opacity: true, ExitDuration: 90 * time.Millisecond}), s.Exit(s.Opacity(0)))
			})
			ui.Box().Style(s.Grow(1), s.MinWidth(10))
			v.meta(r, acts, dimmed)
		})
		ui.Show(acts, func() {
			going := ui.Untrack(func() string { return r().to })
			b := ui.ButtonBase().Key("go").Style(
				s.Position(s.Absolute), s.Right(11), s.Top(5), s.Height(25), s.Padding(0, 9), s.Radius(7), s.Gap(5), s.Align(s.Center),
				s.FontSize(12.5), s.FontWeight(500), s.Background(pal.button), s.TextColor(pal.ink), s.Cursor(s.CursorPointer),
				s.Shadow(s.BoxShadow{Spread: 1, Color: pal.buttonLine}, s.BoxShadow{Y: 1, Blur: 3, Color: black.Alpha(.09)}),
				ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 110 * time.Millisecond}, ExitDuration: 110 * time.Millisecond}),
				s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
			)
			over := hoverState(b)
			label := i18n.T("回到这个版本")
			if going != "" {
				label = fmt.Sprintf(i18n.T("切回 %s"), going)
			}
			b.Label(label)
			b.Children(func() {
				if going == "" {
					turn := ui.AnimateTo(func() float32 { return -50 * b2f(over.Get()) }, ui.Animation{Duration: 300 * time.Millisecond, Ease: ui.EaseOut})
					ui.Icon(iconRotateCcw).Style(s.FontSize(12), s.TextColor(pal.dim), ui.LivePose(func() s.Transform { return s.Transform{Rotate: turn.Get()} }))
				}
				ui.Text(label).Style(s.NoWrap(true))
			})
			b.OnClick(func() {
				if x := r(); x.to != "" {
					a.gitSwitchBranch(x.to)
				} else {
					a.gitRewind(x.node.Hash, b)
				}
				if v.p.question != nil {
					v.p.asker = key
				}
			})
		})
	})
	shown := opens(open, 150, 140)
	ui.Show(func() bool { return open() || shown.Get() > 0 }, func() {
		box := ui.Column().Key("details")
		box.Children(func() {
			inside := ui.Column()
			unfolds(box, inside, shown.Get)
			inside.Style(s.PaddingTop(2), s.PaddingEnd(17), s.PaddingBottom(10), s.PaddingStart(func() float32 { return 70 + indent() }), s.Gap(8), s.Align(s.Start))
			inside.Children(func() { v.details(ui.Untrack(func() spacegit.CommitNode { return r().node })) })
		})
	})
}

// meta is what a version tells at its right: whether the remote has it, how
// many files it has, and when it was made.
func (v *gitView) meta(r func() *gitRow, hides *ui.Memo[bool], dimmed func() float32) {
	fx, pal := v.fx, v.pal
	wide := float32(64) // "昨天 15:12", so that what is before the times stays in line
	if i18n.Language() == "en" {
		wide = 88 // "Yesterday 15:12"
	}
	ui.Row().Style(s.Align(s.Center), s.FontSize(12.5), s.TextColor(pal.dim), s.NoShrink(true), fades(110), s.Opacity(func() float32 {
		if hides.Get() {
			return 0
		}
		return dimmed()
	})).Children(func() {
		ui.Show(func() bool { x := r(); return x.up || fx.part(x.m.pushed, 0, 250) < 1 }, func() {
			ui.Icon(iconArrowUp).Style(s.FontSize(12), s.TextColor(pal.current), s.MarginEnd(9),
				ui.LiveOpacity(func() float32 {
					x := r()
					if !x.up {
						return 1 - gitEase(fx.part(x.m.pushed, 0, 200))
					}
					return sideEase(fx.part(x.m.raised, 0, 140))
				}),
				ui.LivePose(func() s.Transform {
					x := r()
					if !x.up {
						return s.Transform{Y: -7 * gitEase(fx.part(x.m.pushed, 0, 250))}
					}
					return s.Transform{Y: 6 * (1 - sideEase(fx.part(x.m.raised, 0, 140)))}
				}))
		})
		// The arrows stay in line where nothing is counted. Where a branch
		// goes on there is no arrow, and its name needs the room.
		starts := func() bool { return r().kind == gitStartRow }
		ui.Show(starts, func() {}, func() {
			ui.Row().Style(s.Width(34), s.Gap(5), s.Align(s.Center)).Children(func() {
				ui.Show(func() bool { return r().count > 0 }, func() {
					ui.Box().Style(s.Width(13), s.Height(12), s.NoShrink(true)).Draw(func(p *ui.Painter, b ui.Rect) { paintGitFolder(p, b, pal.dim.Alpha(.8)) })
					ui.Text(func() string { return fmt.Sprint(r().count) }).Style(s.NoWrap(true), s.FontFeatures("tnum"))
				})
			})
		})
		ui.Text(func() string { v.minute.Get(); return gitWhen(r().when, v.a.gitNow()) }).
			Style(s.MinWidth(func() float32 {
				if starts() {
					return 1
				}
				return wide
			}), s.TextAlign(s.End), s.NoWrap(true), s.FontFeatures("tnum"))
	})
}

// paintGitFolder draws the folder beside a number of files.
func paintGitFolder(p *ui.Painter, r ui.Rect, c s.Color) {
	var back, front ui.Path
	pt := func(x, y float32) (float32, float32) { return r.X + x, r.Y + y }
	move := func(path *ui.Path, x, y float32) { x, y = pt(x, y); path.MoveTo(x, y) }
	line := func(path *ui.Path, x, y float32) { x, y = pt(x, y); path.LineTo(x, y) }
	curve := func(path *ui.Path, a, b, c, d, x, y float32) {
		a, b = pt(a, b)
		c, d = pt(c, d)
		x, y = pt(x, y)
		path.CubeTo(a, b, c, d, x, y)
	}
	move(&back, 0, 2.4)
	curve(&back, 0, 1.6, .6, 1, 1.4, 1)
	line(&back, 4.3, 1)
	curve(&back, 4.7, 1, 5, 1.1, 5.3, 1.4)
	line(&back, 6.3, 2.4)
	line(&back, 11.2, 2.4)
	curve(&back, 12, 2.4, 12.6, 3, 12.6, 3.8)
	line(&back, 12.6, 4.8)
	line(&back, 0, 4.8)
	back.Close()
	p.FillPath(&back, c.Alpha(.95))
	move(&front, 0, 5.6)
	line(&front, 12.6, 5.6)
	line(&front, 12.6, 9.6)
	curve(&front, 12.6, 10.4, 12, 11, 11.2, 11)
	line(&front, 1.4, 11)
	curve(&front, .6, 11, 0, 10.4, 0, 9.6)
	front.Close()
	p.FillPath(&front, c.Alpha(.5))
}

// open shows the files of a version below it, or hides them. Only one version
// at a time shows them. A double click on the button that goes back to a
// version, which leaves at once, is not meant for its row.
func (v *gitView) open(list *gitList, key string) {
	p := v.p
	r := list.rows[key]
	if r == nil || r.node.Hash == "" || v.a.gitSoonAfter() {
		return
	}
	if p.expanded == key {
		p.expanded = ""
	} else {
		p.expanded = key
		list.hold(v.fx, 170)
		v.c.After(170*time.Millisecond, func() {
			if p.expanded == key {
				v.keep(list)
			}
		})
	}
	v.a.modelChanged()
}

// keep has the version that shows its files stay in view.
func (v *gitView) keep(list *gitList) {
	if el, ok := v.boxes[v.p.expanded]; ok && el.Valid() {
		list.reveal(el, ui.Animation{Duration: 200 * time.Millisecond, Ease: gitEase})
	}
}

func (v *gitView) details(n spacegit.CommitNode) {
	a, fx, pal := v.a, v.fx, v.pal
	order := float32(0)
	comes := func() s.Attr {
		order++
		return fx.comes(30*order, 130, 6, 4)
	}
	if n.Body != "" {
		v.note(n.Body).Style(comes())
	}
	const few = 12
	all := ui.NewSignal(false)
	ui.Row().Style(s.Wrap(true), s.Gap(6), comes()).Children(func() {
		chip := func(f spacegit.FileChange) {
			b := ui.ButtonBase().Key(f.Path).Style(s.Height(22), s.Radius(6), s.Padding(0, 7), s.Gap(5), s.Align(s.Center), s.Background(pal.chip),
				s.Hover(s.Background(pal.chip.Mix(pal.ink, .12))), s.FontSize(12.5), s.Cursor(s.CursorPointer), s.MaxWidth(280)).
				Label(gitFileName(f.Path)).Tooltip(f.Path).OnClick(func() { a.gitReview(f.Path, n.Hash) })
			b.Style(s.When(func() bool { a.watchModel(); return a.reviewing(f.Path, n.Hash) }, s.Shadow(s.BoxShadow{Spread: 1.5, Color: pal.current})))
			b.Children(func() {
				v.fileIcon(f.Path, 13)
				name := ui.Text(gitFileName(f.Path)).Style(s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
				if f.Status == spacegit.StatusDeleted {
					name.Style(s.Strikethrough(true), s.TextColor(pal.dim))
				}
				v.numbers(f.Added, f.Removed)
			})
		}
		for _, f := range n.Files[:min(few, len(n.Files))] {
			chip(f)
		}
		if len(n.Files) <= few {
			return
		}
		ui.Show(all, func() {
			for _, f := range n.Files[few:] {
				chip(f)
			}
		}, func() {
			more := gitPlural("还有 %d 个文件", len(n.Files)-few)
			ui.ButtonBase().Style(s.Height(22), s.Radius(6), s.Padding(0, 7), s.Align(s.Center), s.FontSize(12.5), s.TextColor(pal.dim),
				s.Hover(s.Background(pal.chip)), s.Cursor(s.CursorPointer)).OnClick(func() { all.Set(true) }).
				Children(func() { ui.Text(more).Style(s.NoWrap(true)) })
		})
	})
	ui.Row().Style(s.Align(s.Center), s.Gap(7), s.FontSize(12), s.TextColor(pal.dim), comes()).Children(func() {
		ui.Text(n.Author+" · "+i18n.T("提交编号")).Style(s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
		ui.Text(n.ShortHash).Style(s.Font("monospace"), s.NoWrap(true)).Selectable()
		copied := ui.NewSignal(false)
		b := ui.ButtonBase().Key("copy").Style(s.Width(22), s.Height(22), s.Radius(6), s.Align(s.Center), s.Justify(s.Center),
			s.Hover(s.Background(pal.chip)), s.Cursor(s.CursorPointer)).Label(i18n.T("复制提交编号")).Tooltip(i18n.T("复制提交编号"))
		b.OnClick(func() {
			v.c.WriteClipboard(n.Hash)
			copied.Set(true)
			v.c.After(1500*time.Millisecond, func() { copied.Set(false) })
		})
		b.Children(func() {
			ui.Show(copied, func() { gitCheck(13, pal.dim) }, func() { ui.Icon(iconCopy).Style(s.FontSize(13)) })
		})
	})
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
func (v *gitView) fileIcon(rel string, size float32) {
	if leadingEmoji(path.Base(rel)) != "" {
		fileIconWithInk(rel, path.Base(rel), size, v.pal.dim)
		return
	}
	ui.Icon(fileIconGlyph(rel)).Style(s.FontSize(size), s.TextColor(v.pal.dim), s.NoShrink(true))
}

func (v *gitView) numbers(added, removed int) {
	if added > 0 {
		ui.Text(fmt.Sprintf("+%d", added)).Style(s.TextColor(v.pal.added), s.NoWrap(true), s.NoShrink(true))
	}
	if removed > 0 {
		ui.Text(fmt.Sprintf("−%d", removed)).Style(s.TextColor(v.pal.removed), s.NoWrap(true), s.NoShrink(true))
	}
}

func (v *gitView) eventRow(list *gitList, key string, r func() *gitRow, indent func() float32) {
	a, fx, pal := v.a, v.fx, v.pal
	later := func() gitRise {
		m := &r().m
		return gitRise{m.born, 30, 130, 3, 4}
	}
	ui.Show(func() bool { return r().day != "" }, func() {
		top := func() bool { list.rev.Get(); return len(list.shown) > 0 && list.shown[0] == key }
		ui.Text(func() string { return r().day }).Style(
			s.Height(func() float32 {
				if top() {
					return 26
				}
				return 34
			}), s.PaddingTop(func() float32 {
				if top() {
					return 4
				}
				return 15
			}), s.PaddingStart(func() float32 { return 62 + indent() }), s.FontSize(12.5), s.FixedLineHeight(19), s.TextColor(pal.dim), s.NoWrap(true), fx.rises(later))
	})
	row := ui.Row().Key("row").Style(s.MinHeight(36), s.PaddingTop(7), s.PaddingEnd(15), s.PaddingBottom(7), s.PaddingStart(func() float32 { return 62 + indent() }))
	list.at[key] = row
	row.Children(func() {
		content := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), fx.rises(func() gitRise { return r().m.rise }))
		fx.sweeps(content, func() time.Time { return r().m.sweep }, 0, true)
		content.Children(func() {
			author := ui.Untrack(func() string { return r().author })
			a.gitAvatar(author, pal, func() bool { fx.tick.Get(); return list.working(r(), fx.now()) }).Style(s.MarginTop(5), s.MarginEnd(8))
			ui.DynamicOn(func() string {
				x := r()
				parts := []string{x.author}
				for _, w := range x.says {
					parts = append(parts, w.text)
				}
				return strings.Join(parts, "\x00")
			}, func(string) {
				x := ui.Untrack(r)
				ui.RichText(func() {
					ui.Text(x.author).Style(s.FontWeight(600), s.TextColor(pal.ink))
					ui.Text(" ")
					for _, w := range x.says {
						v.word(w)
					}
					first := true
					ui.DynamicOn(func() gitCountText { x := r(); return gitCountText{text: x.badge} }, func(b gitCountText) {
						if b.text == "" {
							first = false
							return
						}
						ui.Text(" ")
						el := v.badge(b.text, ui.Untrack(func() gitTone { return r().tone }))
						if !first || !ui.Untrack(func() time.Time { return r().m.badged }).IsZero() {
							el.Style(fx.rises(func() gitRise { return gitRise{r().m.badged, 0, 90, 0, 4} }))
						}
						first = false
					})
				}).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.FixedLineHeight(22), s.FontSize(13), s.TextColor(pal.dim))
			})
			ui.Text(func() string { v.minute.Get(); return gitClock(r().when, a.gitNow()) }).
				Style(s.FontSize(12.5), s.FixedLineHeight(22), s.TextColor(pal.dim), s.MarginStart(10), s.NoWrap(true), s.NoShrink(true), s.FontFeatures("tnum"))
		})
	})
	ui.Show(func() bool { return r().note != "" }, func() {
		ui.Column().Style(s.PaddingTop(1), s.PaddingEnd(15), s.PaddingBottom(9), s.PaddingStart(func() float32 { return 83 + indent() }), fx.rises(later)).Children(func() {
			v.note(ui.Untrack(func() string { return r().note }))
		})
	})
}

// gitInline is the margin above and below a box in a line of text. Without
// it, a box as high as the line would make the line higher.
const gitInline = -3

// note is what someone wrote about a commit, with the people it names.
func (v *gitView) note(text string) ui.Element {
	return ui.RichText(func() {
		for _, w := range gitMentions(text, v.p.timeline.Nodes) {
			el := ui.Text(w.text)
			if w.kind == gitWordPerson {
				el.Style(s.TextColor(v.pal.link))
			}
		}
	}).Selectable().Style(s.Radius(8), s.Background(v.pal.note), s.Padding(8, 11), s.FontSize(12.5), s.FixedLineHeight(19), s.TextColor(v.pal.ink), s.Pretty(true))
}

// word puts a piece of what happened into a sentence.
func (v *gitView) word(w gitWord) {
	pal := v.pal
	switch w.kind {
	case gitWordChip:
		ui.Row().Style(s.Height(22), s.Radius(6), s.Padding(0, 7), s.Gap(5), s.Margin(gitInline, 1), s.Align(s.Center), s.Background(pal.chip), s.TextColor(pal.ink), s.FontSize(12.5), s.MaxWidth(220)).
			Children(func() {
				text := ui.Text(w.text).Style(s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).TooltipTruncated()
				if w.icon != nil {
					// Out of the flow: the chip stands on the line by its text.
					text.Style(s.MarginStart(18))
					ui.Icon(w.icon).Style(s.Position(s.Absolute), s.Left(7), s.Top(4.5), s.FontSize(13), s.TextColor(pal.dim))
				}
			})
	case gitWordTitle:
		ui.Row().Style(s.MaxWidth(142), s.Margin(gitInline, 0)).Children(func() {
			ui.Text(w.text).Style(s.SingleLine(true), s.Shrink(1), s.MinWidth(0), s.TextColor(pal.ink)).TooltipTruncated()
		})
	case gitWordNumber:
		ui.Text("\u00a0" + w.text)
	default:
		ui.Text(w.text)
	}
}

func (v *gitView) badge(text string, tone gitTone) ui.Element {
	bg, ink := v.pal.chip, v.pal.dim
	switch tone {
	case gitToneOK:
		bg, ink = v.pal.okBg, v.pal.ok
	case gitToneWarn:
		bg, ink = v.pal.warnBg, v.pal.warn
	case gitToneFailed:
		bg, ink = v.pal.failedBg, v.pal.failedInk
	}
	return ui.Row().Style(s.Height(22), s.Radius(6), s.Padding(0, 7), s.Margin(gitInline, 2, gitInline, 0), s.Align(s.Center), s.Background(bg), s.TextColor(ink), s.FontSize(12.5)).
		Children(func() { ui.Text(text).Style(s.NoWrap(true)) })
}

// ---- what is not committed

const (
	gitCleanCard = iota
	gitUnreadCard
	gitFilesCard
	gitConflictCard
)

func (v *gitView) changeCard() {
	a, p := v.a, v.p
	first := true
	v.card(sideChanges, 2, "git-changes", func() {
		ui.DynamicOn(func() int {
			a.watchModel()
			switch {
			case p.snap.PendingMerge != nil:
				return gitConflictCard
			case len(p.snap.Changes) > 0:
				return gitFilesCard
			case p.loadErr != "":
				return gitUnreadCard
			}
			return gitCleanCard
		}, func(kind int) {
			fresh := !first
			first = false
			if fresh {
				v.l.ease(sideChanges, 170*time.Millisecond)
			}
			comes := func(i int) s.Attr {
				if !fresh {
					return s.Of()
				}
				return v.fx.comes(20+24*float32(i), 130, 5, 4)
			}
			switch kind {
			case gitConflictCard:
				v.conflicts(comes)
			case gitFilesCard:
				v.files(comes)
			default:
				ui.Row().Key("git-clean").Style(s.Grow(1), s.Height(46), s.MinHeight(46), s.Padding(0, 16), s.Gap(9), s.Align(s.Center),
					s.Justify(func() s.Alignment {
						if v.below() {
							return s.Center
						}
						return s.Start
					}), v.f.settles()).Children(func() {
					if kind == gitUnreadCard {
						ui.Icon(iconAlert).Style(s.FontSize(16), s.TextColor(v.pal.err), s.NoShrink(true), comes(0))
						ui.Text(i18n.T("没有读出改动")).Style(s.NoWrap(true), comes(1))
						return
					}
					gitCheck(16, v.pal.ok).Style(comes(0))
					ui.Text(i18n.T("没有要提交的改动")).Style(s.NoWrap(true), comes(1))
				})
			}
		})
	})
}

func (v *gitView) subhead(text string, count func() string, right func(), attrs ...s.Attr) {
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

func (v *gitView) files(comes func(int) s.Attr) {
	a, p := v.a, v.p
	made := false
	ui.Column().Key("git-files-card").Style(
		s.Grow(1), s.MinHeight(0), v.f.settles(),
		s.Direction(func() s.Axis {
			if v.below() && !v.slim() {
				return s.Horizontal
			}
			return s.Vertical
		}),
	).Children(func() {
		ui.Column().Style(s.MinHeight(0), s.MinWidth(0), s.Shrink(1), s.Grow(func() float32 { return b2f(v.below()) }), s.Basis(func() s.Length {
			if v.below() && !v.slim() {
				return s.Px(0)
			}
			return s.Auto
		})).Children(func() {
			v.subhead(i18n.T("改动"), func() string { a.watchModel(); return fmt.Sprint(len(p.snap.Changes)) }, func() {
				ui.DynamicOn(func() [2]int { a.watchModel(); return [2]int{p.snap.TotalAdded, p.snap.TotalRemoved} }, func(n [2]int) { v.numbers(n[0], n[1]) })
			}, comes(0))
			at := ui.NewScrollState()
			list := ui.ScrollView().Key("git-files").Label(i18n.T("改动")).TrackScroll(at).Style(s.MinHeight(0), s.Shrink(1), s.MaxHeight(func() s.Length {
				if v.below() {
					return s.Auto
				}
				return 204
			}), comes(1))
			// Beside the document it is six whole rows high at most.
			fadesEdge(list, 0, func() float32 {
				if !v.below() {
					return 0
				}
				return at.MaxY() - at.Y()
			})
			list.Children(func() {
				ui.Column().Children(func() {
					ui.For(func() []string { a.watchModel(); return a.gitFewChanges() }, func(rel string) string { return rel }, func(rel string) {
						v.fileRow(rel, false, made)
					})
					ui.Show(func() bool { a.watchModel(); return len(p.snap.Changes) > gitFewFiles }, v.moreFiles)
				})
			})
		})
		v.composer(comes)
	})
	made = true
}

// gitFewChanges are the changed files that show.
func (a *App) gitFewChanges() []string {
	p := &a.gitPanel
	n := len(p.snap.Changes)
	if !p.allFiles && n > gitFewFiles {
		n = gitFewFiles
	}
	rels := make([]string, 0, n)
	for _, ch := range p.snap.Changes[:n] {
		rels = append(rels, ch.Path)
	}
	return rels
}

func (v *gitView) moreFiles() {
	a, p, pal := v.a, v.p, v.pal
	all := func() bool { a.watchModel(); return p.allFiles }
	row := ui.ButtonBase().Key("git-more-files").Group().FocusRing(false).Expanded(all)
	row.Style(s.Height(34), s.Padding(0, 17, 0, 16), s.Gap(8), s.Align(s.Center), s.Justify(s.Start), s.TextColor(pal.dim), s.Cursor(s.CursorPointer), s.NoShrink(true))
	row.OnClick(func() {
		p.allFiles = !p.allFiles
		// The card opens and closes over the others: they take and leave
		// their room at once.
		v.l.ease(sideChanges, 170*time.Millisecond)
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
			return gitPlural("还有 %d 个文件", len(p.snap.Changes)-gitFewFiles)
		}).Style(s.NoWrap(true))
	})
}

// gitFileWord tells what happened to a file where that is not a number of
// lines.
func gitFileWord(ch spacegit.FileChange) string {
	switch {
	case ch.Status == spacegit.StatusAdded || ch.Status == spacegit.StatusUntracked:
		return i18n.T("新建")
	case ch.Status == spacegit.StatusDeleted:
		return i18n.T("已删除")
	case ch.Added == 0 && ch.Removed == 0 && ch.Path != "":
		return i18n.T("已修改")
	}
	return ""
}

// gitOpenFile opens a changed file: a document here, and anything else in the
// app that the system has for it.
func (a *App) gitOpenFile(rel string) {
	sp := a.gitSpace()
	if sp == nil {
		return
	}
	if vault.IsDocument(rel) {
		a.open(rel)
	} else if full, err := vault.Resolve(sp.Root, rel); err == nil {
		a.openWithDefaultApp(full)
	}
}

// fileRow is a changed file. One that a merge brought in tells who changed it
// and has no menu. later says the list was there before the row.
func (v *gitView) fileRow(rel string, merged, later bool) {
	a, p, pal := v.a, v.p, v.pal
	// A file that changed back shows as it was while its row leaves.
	var last spacegit.FileChange
	var edited time.Time
	change := func() spacegit.FileChange {
		a.watchModel()
		if ch, ok := a.gitChange(rel); ok {
			last, edited = ch, p.edited[rel]
		}
		return last
	}
	gone := func() bool { return change().Status == spacegit.StatusDeleted }
	born := ui.Untrack(func() int { return slices.Index(a.gitFewChanges(), rel) })
	row := ui.ButtonBase().Key("git-file-" + rel).Group().FocusRing(false).Label(gitFileName(rel)).Tooltip(rel).Description(func() string {
		ch := change()
		says := []string{gitFileWord(ch)}
		if says[0] == "" {
			says = says[:0]
			for _, w := range gitNumbers(ch.Added, ch.Removed) {
				says = append(says, w.text)
			}
		}
		return strings.Join(says, i18n.T("，"))
	})
	row.Style(
		s.Height(func() float32 {
			if v.below() && v.slim() && !merged {
				return 33
			}
			return 34
		}), s.Padding(0, 17, 0, 16), s.Gap(8), s.Align(s.Center), s.Justify(s.Start), s.NoShrink(true), s.Cursor(s.CursorPointer),
		ui.Animate(v.fileMove), s.Exit(s.Opacity(0), s.Collapse(true)),
	)
	if more := born - gitFewFiles; later && more >= 0 {
		row.Style(v.fx.comes(28*float32(min(more, 6)), 130, 6, 4))
	} else {
		row.Style(s.Enter(s.Opacity(0), s.Y(6), s.Collapse(true)))
	}
	row.OnClick(func() { a.gitReview(rel, "") })
	menu := ui.NewSignal(false).OwnedWrite() // its menu is open
	if !merged {
		a.contextMenu(row, func(m *editor.PopupMenu) {
			menu.Set(true)
			ui.OnCleanup(func() { menu.Set(false) })
			menuItem(m, iconFile, i18n.T("打开")).Disabled(ui.Untrack(gone)).OnClick(func() { a.gitOpenFile(rel) })
			menuItem(m, iconCopy, i18n.T("复制路径")).OnClick(func() {
				v.c.WriteClipboard(rel)
				a.gitToast(i18n.T("已复制路径"), "", "", nil)
			})
			m.Separator()
			menuDangerItem(m, iconUndo, i18n.T("放弃改动…")).Disabled(p.busy != gitIdle && p.busy != gitReading).OnClick(func() { a.gitAskDiscard(rel, row) })
		})
	}
	row.Children(func() {
		shown := func() bool { a.watchModel(); return a.reviewing(rel, "") }
		v.marked(row, 1, func() bool { return menu.Get() || shown() })
		v.fileIcon(rel, 15)
		ui.Text(gitFileName(rel)).Style(s.SingleLine(true), s.Shrink(1), s.MinWidth(0), s.When(shown, s.FontWeight(600)), s.When(gone, s.TextColor(pal.dim), s.Strikethrough(true)))
		ui.Text(func() string {
			v.minute.Get()
			if a.side.tight && !a.sideBelow() {
				return ""
			}
			if merged {
				a.watchModel()
				return gitFolder(rel, a.gitChangedBy(rel, true).String(a.gitNow()))
			}
			change()
			return gitFolder(rel, gitEdited(edited, a.gitNow()))
		}).Style(s.SingleLine(true), s.Shrink(100), s.MinWidth(0), s.FontSize(12), s.TextColor(pal.dim))
		ui.Box().Style(s.Grow(1))
		ui.DynamicOn(change, func(ch spacegit.FileChange) {
			ui.Row().Style(s.Gap(7), s.FontSize(12.5), s.NoShrink(true), s.Align(s.Center)).Children(func() {
				word := gitFileWord(ch)
				if word == "" {
					v.numbers(ch.Added, ch.Removed)
					return
				}
				ink := pal.dim
				switch ch.Status {
				case spacegit.StatusAdded, spacegit.StatusUntracked:
					ink = pal.added
				case spacegit.StatusDeleted:
					ink = pal.removed
				}
				ui.Text(word).Style(s.TextColor(ink), s.NoWrap(true))
			})
		})
	})
}

// composer is the message, a note and the button that commits. It is a column
// except in a slim panel below the document, where the button stands beside
// the message.
func (v *gitView) composer(comes func(int) s.Attr) {
	line := func() bool { return v.below() && v.slim() }
	tall := func() bool { return v.below() && !v.slim() }
	half := ui.Column().Style(
		s.NoShrink(func() bool { return !tall() }), s.Grow(func() float32 { return b2f(tall()) }), s.MinWidth(0), s.Basis(func() s.Length {
			if tall() {
				return s.Px(0)
			}
			return s.Auto
		}), comes(2),
	)
	half.Children(func() { v.message(line, tall) })
}

func (v *gitView) message(line, tall func() bool) {
	a, p, pal := v.a, v.p, v.pal
	pick := func(right, wide, slim float32) func() float32 {
		return func() float32 {
			switch {
			case line():
				return slim
			case tall():
				return wide
			}
			return right
		}
	}
	box := ui.Column().Key("git-composer").Style(
		s.Radius(10), s.BorderWidth(1), s.BorderColor(pal.fieldLine), s.Background(pal.card),
		s.FocusWithin(s.BorderColor(pal.current), s.Shadow(s.BoxShadow{Spread: .5, Color: pal.current})),
		ui.Animate(&ui.Transition{Colors: true, Shadow: true, Animation: ui.Animation{Duration: 120 * time.Millisecond}}),
		s.MarginTop(pick(7, 10, 2)), s.MarginRight(pick(10, 10, 7)), s.MarginBottom(pick(10, 10, 7)), s.MarginLeft(pick(10, 2, 7)),
		s.Grow(func() float32 { return b2f(tall()) }), s.MinWidth(0),
		s.Direction(func() s.Axis {
			if line() {
				return s.Horizontal
			}
			return s.Vertical
		}), s.Wrap(line), s.Align(func() s.Alignment {
			if line() {
				return s.Center
			}
			return s.Stretch
		}),
	)
	box.Children(func() {
		in := a.textInput(&p.commitMsg).Placeholder(i18n.T("这次改了什么？可以不填")).OnSubmit(a.gitSubmitCommit)
		v.bare(in.Element).Key("git-message").Label(i18n.T("提交说明")).Style(
			s.PaddingTop(pick(10, 10, 8)), s.PaddingRight(pick(12, 12, 6)), s.PaddingBottom(pick(8, 8, 8)), s.PaddingLeft(pick(12, 12, 11)),
			s.Grow(func() float32 { return b2f(line()) }), s.MinWidth(0), s.Basis(func() s.Length {
				if line() {
					return s.Px(0)
				}
				return s.Auto
			}))
		v.resumes("message", in, func(start, end int) { in.SetTextSelection(start, end) })
		p.message = in.Element
		noted := func() bool { a.watchModel(); return p.noteOpen }
		shown := opens(noted, 140, 130)
		ui.Show(func() bool { return noted() || shown.Get() > 0 }, func() {
			wrap := ui.Column().Style(s.Order(func() int { return int(b2f(line())) * 2 }), s.Basis(func() s.Length {
				if line() {
					return s.Percent(100)
				}
				return s.Auto
			}), s.Grow(func() float32 { return b2f(tall()) }), s.MinHeight(func() float32 {
				if tall() {
					return 40 * shown.Get()
				}
				return 0
			}))
			wrap.Children(func() {
				area := a.textArea(&p.commitBody).Placeholder(i18n.T("备注"))
				note := v.bare(area.Element).Key("git-note").Label(i18n.T("备注")).Style(
					s.FontSize(12.5), s.Padding(8, 12), s.FixedLineHeight(19), s.MinHeight(0), s.Height(pick(52, 52, 44)), s.Grow(func() float32 { return b2f(tall()) }),
				)
				ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Height(1), s.Background(pal.line))
				unfolds(wrap, note, func() float32 {
					if tall() && noted() {
						return 1
					}
					return shown.Get()
				})
				v.resumes("note", area, func(start, end int) { area.SetTextSelection(start, end) })
				if !ui.Untrack(func() bool { return shown.Get() == 1 }) {
					note.Focus(ui.FocusOptions{PreventScroll: true})
				}
			})
		})
		ui.Box().Style(s.Grow(func() float32 { return b2f(tall()) })) // the buttons stay at the bottom
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Order(func() int { return int(b2f(line())) }), s.NoShrink(true),
			s.PaddingRight(pick(7, 7, 4)), s.PaddingBottom(pick(7, 7, 0))).Children(func() {
			ui.DynamicOn(noted, func(on bool) {
				label := i18n.T("添加备注")
				if on {
					label = i18n.T("去掉备注")
				}
				a.button("git-note-toggle", label, sbtnGhost, false).OnClick(func() {
					p.noteOpen = !p.noteOpen
					if !p.noteOpen {
						p.commitBody = ""
						p.message.Focus(ui.FocusOptions{PreventScroll: true})
					}
					a.modelChanged()
				})
			})
			a.inSpaceColor(v.commitButton)
		})
	})
}

// gitCommitWord is on the button that commits. The forms of a database use
// the same Chinese word, for which English has another.
func gitCommitWord() string {
	if i18n.Language() == "en" {
		return "Commit"
	}
	return i18n.T("提交")
}

// inSpaceColor makes what has the color of the space, and makes it anew as
// that changes: on the way to another space, or while the theme is edited.
func (a *App) inSpaceColor(build func()) {
	ui.DynamicOn(func() s.Color { a.watchModel(); return accentFill(a.look) }, func(s.Color) { build() })
}

// commitButton commits, and its arrow chooses whether that also pushes.
func (v *gitView) commitButton() {
	a, p := v.a, v.p
	t := ui.Untrack(v.c.Theme)
	look := a.look
	look.Dark = t.Dark
	pal := settingsColors(t, look)
	const r = float32(8.5)
	row := ui.Row().Key("git-commit-split").Style(s.Height(30), s.Radius(r), s.NoShrink(true), s.Shadow(s.BoxShadow{Y: 2, Blur: 5, Color: pal.primaryShadow}))
	row.Draw(func(p *ui.Painter, b ui.Rect) {
		p.FillGradient(b, ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{{Color: pal.primaryTop}, {Color: pal.primaryBot, At: 1}}}, r)
		p.Border(b, pal.primaryRim, 1, r)
	})
	off := func() bool { a.watchModel(); return p.busy != gitIdle && p.busy != gitReading }
	row.Children(func() {
		commit := ui.ButtonBase().Key("git-commit").Style(s.Height(30), s.Padding(0, 13), s.Radius(r), s.Align(s.Center), s.TextColor(pal.primaryText),
			s.FontSize(12.5), s.FontWeight(500), s.Hover(s.Background(white.Alpha(.12))), s.Cursor(s.CursorPointer)).Disabled(off).OnClick(a.gitSubmitCommit)
		label := func() string {
			a.watchModel()
			if p.pushAfter {
				return i18n.T("提交并推送")
			}
			return gitCommitWord()
		}
		commit.Label(label)
		commit.Children(func() { ui.Text(label).Style(s.NoWrap(true)) })
		ui.Box().Style(s.Width(1), s.Height(30), s.Background(white.Alpha(.28)))
		how := a.menuButton(func(m *editor.PopupMenu) {
			choose := func(push bool) func() {
				return func() {
					p.pushAfter = push
					a.gitSubmitCommit()
				}
			}
			menuItem(m, iconCheck, gitCommitWord()).OnClick(choose(false))
			menuItem(m, iconUpload, i18n.T("提交并推送")).OnClick(choose(true))
		}, ui.PopoverMenuButtonOptions{Placement: ui.Placement{Align: s.End, Offset: 6}})
		how.Key("git-commit-how").Style(s.Height(30), s.Padding(0, 7), s.Radius(r), s.Align(s.Center), s.TextColor(pal.primaryText),
			s.Hover(s.Background(white.Alpha(.12))), s.Cursor(s.CursorPointer)).Label(i18n.T("其他提交方式")).Tooltip(i18n.T("其他提交方式")).Disabled(off)
		how.Children(func() { ui.Icon(iconChevronDown).Style(s.FontSize(12)) })
	})
}

// ---- a merge that needs decisions

// gitConflict is a file of a merge that both sides changed.
type gitConflict struct {
	path   string
	done   bool
	whole  bool // one of its sides is taken whole
	says   string
	places int
}

func (a *App) gitConflicts() []gitConflict {
	p := &a.gitPanel
	pm := p.snap.PendingMerge
	if pm == nil {
		return nil
	}
	var all []gitConflict
	for _, cf := range pm.Conflicts {
		c := gitConflict{path: cf.Path, whole: a.gitTakenWhole(cf), places: max(1, len(cf.Snippets))}
		if p.pending != nil && p.pending.Places[cf.Path] > 0 {
			c.places = p.pending.Places[cf.Path]
		}
		switch {
		case !c.whole:
		case !cf.LocalExists, p.pending != nil && p.pending.Gone[cf.Path]:
			c.says = "本机已经删除，远端改过"
		case !cf.RemoteExists:
			c.says = "远端已经删除，本机改过"
		case isDisplayImageExt(cf.Path):
			c.says = "两边都换过这张图"
		default:
			c.says = "两边都换过这个文件"
		}
		all = append(all, c)
	}
	for _, rel := range pm.Resolved {
		if !slices.ContainsFunc(all, func(c gitConflict) bool { return c.path == rel }) {
			all = append(all, gitConflict{path: rel, done: true})
		}
	}
	slices.SortFunc(all, func(a, b gitConflict) int { return strings.Compare(a.path, b.path) })
	return all
}

func (v *gitView) conflicts(comes func(int) s.Attr) {
	a, p := v.a, v.p
	at := ui.NewScrollState()
	list := ui.ScrollView().Key("git-conflicts").Label(i18n.T("需要你决定")).TrackScroll(at).Style(s.MinHeight(0), s.Grow(1), v.f.settles())
	fadesEdge(list, 0, func() float32 { return at.MaxY() - at.Y() })
	list.Children(func() {
		ui.Column().Children(func() {
			ui.Show(func() bool { a.watchModel(); return len(a.gitConflicts()) > 0 }, func() {
				v.subhead(i18n.T("需要你决定"), func() string { a.watchModel(); return fmt.Sprint(a.gitPanelConflictCount()) }, nil, comes(0))
			})
			ui.Box().Style(comes(1), s.Gap(8), s.Padding(0, 10, 8, 10), s.Columns(func() s.TrackList {
				if v.below() {
					return s.RepeatAutoFit(s.Fr(1).Min(240))
				}
				return s.Tracks(s.Fr(1))
			})).Children(func() {
				ui.For(func() []string {
					a.watchModel()
					var rels []string
					for _, c := range a.gitConflicts() {
						rels = append(rels, c.path)
					}
					return rels
				}, func(rel string) string { return rel }, v.conflictCard)
			})
			merged := func() []string {
				a.watchModel()
				pm := p.snap.PendingMerge
				if pm == nil {
					return nil
				}
				return slices.DeleteFunc(slices.Clone(pm.WrittenPaths), func(rel string) bool {
					return slices.ContainsFunc(pm.Conflicts, func(c spacegit.MergeConflict) bool { return c.Path == rel }) || slices.Contains(pm.Resolved, rel)
				})
			}
			const few = 12
			all := ui.NewSignal(false)
			ui.Show(func() bool { return len(merged()) > 0 }, func() {
				v.subhead(i18n.T("已自动合并"), func() string { return fmt.Sprint(len(merged())) }, nil, comes(2))
				ui.For(func() []string {
					rels := merged()
					if !all.Get() {
						rels = rels[:min(few, len(rels))]
					}
					return rels
				}, func(rel string) string { return rel }, func(rel string) { v.fileRow(rel, true, false) })
				ui.Show(func() bool { return !all.Get() && len(merged()) > few }, func() {
					more := ui.ButtonBase().Key("git-more-merged").Group().FocusRing(false).OnClick(func() { all.Set(true) })
					more.Style(s.Height(34), s.Padding(0, 17, 0, 16), s.Gap(8), s.Align(s.Center), s.Justify(s.Start), s.TextColor(v.pal.dim), s.Cursor(s.CursorPointer), s.NoShrink(true))
					more.Children(func() {
						v.marked(more, 1, func() bool { return false })
						ui.Icon(iconChevronDown).Style(s.FontSize(14))
						ui.Text(func() string { return gitPlural("还有 %d 个文件", len(merged())-few) }).Style(s.NoWrap(true))
					})
				})
				ui.Box().Style(s.Height(7))
			})
		})
	})
}

// gitChangedBy tells who changed a file of the merge last, and when: here, or
// at the remote.
func (a *App) gitChangedBy(rel string, remote bool) mergeBy {
	p := &a.gitPanel
	pm := p.snap.PendingMerge
	if pm == nil {
		return mergeBy{}
	}
	if i, ok := p.brought[rel]; remote && ok && i < len(p.timeline.Nodes) {
		n := &p.timeline.Nodes[i]
		return mergeBy{who: n.Author, when: n.When}
	}
	if remote {
		return mergeBy{who: pm.RemoteAuthor}
	}
	for _, n := range slices.Backward(p.timeline.Nodes) {
		if n.Reachable && slices.ContainsFunc(n.Files, func(ch spacegit.FileChange) bool { return ch.Path == rel }) {
			return mergeBy{who: n.Author, when: n.When}
		}
	}
	return mergeBy{}
}

func (v *gitView) conflictCard(rel string) {
	a, pal := v.a, v.pal
	type state struct {
		gitConflict
		merge *docMerge // while its places show on a page
		reads int
		begun bool // the user decided some
		left  int
	}
	get := func() state {
		a.watchModel()
		st := state{gitConflict: gitConflict{path: rel, done: true}}
		for _, c := range a.gitConflicts() {
			if c.path == rel {
				st.gitConflict = c
			}
		}
		if m := a.mergeAt(conflict{source: mergeGit, space: a.gitSpace(), rel: rel}); m != nil && m.mergeText != nil && !st.done {
			st.places, st.left, st.reads = len(m.places), len(m.left()), m.reads
			st.begun = st.left < st.places
			if m.open && !m.ended {
				st.merge = m
			}
		}
		return st
	}
	settled := func() bool { st := get(); return st.done || st.merge != nil && st.left == 0 }
	open := func() bool { return get().merge != nil }
	card := ui.Column().Key("git-conflict-"+rel).Style(
		s.Radius(10), s.BorderWidth(1), s.BorderColor(pal.warnLine), s.When(settled, s.BorderColor(pal.okLine)), s.MinWidth(0),
		ui.Animate(&ui.Transition{Colors: true, Animation: ui.Animation{Duration: 200 * time.Millisecond}}),
	)
	card.Children(func() {
		ui.Row().Style(s.Gap(9), s.Align(s.Center), s.Padding(8, 10, 8, 11), s.MinWidth(0)).Children(func() {
			v.fileIcon(rel, 15)
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(gitFileName(rel)).Style(s.FontWeight(600), s.FixedLineHeight(18), s.SingleLine(true)).TooltipTruncated()
				v.swaps(func() string {
					switch st := get(); {
					case st.done:
						return i18n.T("已合并")
					case st.whole:
						return i18n.T(st.says)
					case st.merge == nil && !st.begun:
						return gitPlural("两边都改过 · %d 处冲突", st.places)
					case st.left == 0:
						return i18n.T("两边都改过 · 都决定好了")
					default:
						return fmt.Sprintf(i18n.T("两边都改过 · 还剩 %d 处"), st.left)
					}
				}, 0, 130, 4, s.FontSize(12), s.FixedLineHeight(17), s.SingleLine(true), s.TextColor(func() s.Color {
					if settled() {
						return pal.ok
					}
					return pal.warn
				}))
			})
			ui.DynamicOn(func() [2]bool { st := get(); return [2]bool{st.done, st.merge != nil} }, func(st [2]bool) {
				switch {
				case st[0]:
					gitCheck(16, pal.ok)
				case !st[1]:
					a.inSpaceColor(func() {
						a.button("git-resolve-"+rel, i18n.T("解决"), sbtnPrimary, false).Label(fmt.Sprintf(i18n.T("解决「%s」的冲突"), gitFileName(rel))).OnClick(func() { a.gitResolve(rel) })
					})
				}
			})
		})
		at := opens(open, 170, 170)
		var last state // the rows stay while they fold away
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
						if st := get(); st.merge != nil {
							last = st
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
}

// placeRow says what was decided in a place, and goes there.
func (v *gitView) placeRow(m *docMerge, p *mergePlace) ui.Element {
	a, pal := v.a, v.pal
	done := func() bool { a.watchModel(); return p.choice != chooseNone }
	name := func() string {
		a.watchModel()
		switch {
		case p.name != "":
			return p.name
		case m.name != "":
			return fmt.Sprintf(i18n.T("第 %d 行"), p.sides[0].first)
		}
		return gitFileName(m.rel)
	}
	row := ui.ButtonBase().Style(s.Height(30), s.Margin(0, 5), s.Padding(0, 9, 0, 10), s.Gap(9), s.Align(s.Center), s.Radius(7), s.Cursor(s.CursorPointer),
		s.MinWidth(0), s.Hover(s.Background(pal.hover)), fades(100))
	row.Label(func() string { return name() + " · " + m.choiceName(p) })
	v.fx.sweeps(row, func() time.Time { a.watchModel(); return m.took[p] }, 0, true)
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
func (v *gitView) autoCount(m *docMerge) {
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
func (v *gitView) primary(b ui.Element, label string) ui.Element {
	t := ui.Untrack(v.c.Theme)
	look := v.a.look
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

const (
	gitDoNone = iota
	gitDoAbort
	gitDoFinish
	gitDoCancel
	gitDoPush
	gitDoPull
	gitDoRemote
	gitDoReload
	gitDoBranch
)

// gitFoot is what the last line of the panel tells, and its button.
type gitFoot struct {
	icon         *ui.SVG
	tone         int
	title, sub   string
	button       string
	do           int
	off          bool // something else is under way
	reason       string
	remoteButton bool
}

func (a *App) gitFoot() gitFoot {
	p := &a.gitPanel
	f := a.gitFootState()
	f.off = p.busy != gitIdle && p.busy != gitReading && f.do != gitDoCancel && a.gitClockNow().Sub(p.begun) >= gitSoon
	return f
}

func (a *App) gitFootState() gitFoot {
	p := &a.gitPanel
	n, behind := p.timeline.Ahead, p.timeline.Behind
	origin := gitOrigin(p.snap.RemoteName, p.snap.RemoteURL)
	pushing := n
	if p.op != nil {
		pushing = p.op.act.Count
	}
	switch {
	case p.snap.PendingMerge != nil && len(p.snap.PendingMerge.Conflicts) > 0:
		return gitFoot{icon: iconGitMerge, title: i18n.T("正在合并远端的提交"), sub: i18n.T("都决定好以后自动提交"), button: i18n.T("放弃合并"), do: gitDoAbort}
	case p.snap.PendingMerge != nil && p.failed != nil && p.failed.kind == gitCommitting:
		f := gitFoot{icon: iconAlert, tone: gitFootFailed, title: i18n.T("合并还没有提交"), sub: i18n.T("决定都还在，没有丢"),
			button: i18n.T("重试"), do: gitDoFinish, reason: p.failed.why}
		if p.failed.final {
			f.sub, f.button, f.do = i18n.T("现在的内容会先存进「最近删除」"), i18n.T("放弃合并"), gitDoAbort
		}
		return f
	case p.snap.PendingMerge != nil && p.busy == gitCommitting:
		return gitFoot{icon: iconLoader, tone: gitFootBusy, title: i18n.T("正在提交合并…"), sub: i18n.T("都决定好了")}
	case p.snap.PendingMerge != nil:
		return gitFoot{icon: iconGitMerge, title: i18n.T("冲突都解决了"), sub: i18n.T("提交以后合并就完成了"), button: gitCommitWord(), do: gitDoFinish}
	case p.busy == gitPushing || p.busy == gitPulling:
		f := gitFoot{icon: iconLoader, tone: gitFootBusy, title: i18n.T("正在拉取远端的提交…"), sub: origin}
		switch {
		case p.canceled:
			f.title = i18n.T("正在取消…")
		case p.busy == gitPushing && pushing > 0:
			f.title = gitPlural("正在推送 %d 个提交…", pushing)
		case p.busy == gitPushing:
			f.title = i18n.T("正在推送这个分支…")
		}
		if p.cancelOp != nil { // what is left is not only on this machine
			f.button, f.do = i18n.T("取消"), gitDoCancel
		}
		return f
	case p.failed != nil && p.failed.kind == gitPushing:
		f := gitFoot{icon: iconAlert, tone: gitFootFailed, title: i18n.T("推送失败"), sub: i18n.T("提交还在本机，没有丢"),
			button: i18n.T("重试"), do: gitDoPush, reason: p.failed.why, remoteButton: p.failed.remote}
		if p.failed.behind { // to push again would fail again
			f.button, f.do = i18n.T("拉取"), gitDoPull
		}
		return f
	case p.failed != nil && p.failed.kind == gitPulling:
		return gitFoot{icon: iconAlert, tone: gitFootFailed, title: i18n.T("拉取失败"), sub: i18n.T("本机的内容没有变"),
			button: i18n.T("重试"), do: gitDoPull, reason: p.failed.why, remoteButton: p.failed.remote}
	case p.loadErr != "":
		return gitFoot{icon: iconAlert, tone: gitFootFailed, title: i18n.T("读取失败"), sub: i18n.T("上面可能不是最新的"),
			button: i18n.T("重新读取"), do: gitDoReload, reason: p.loadErr}
	case p.snap.Detached:
		f := gitFoot{icon: iconGitBranch, title: i18n.T("现在不在任何分支上"), sub: i18n.T("新建一个分支，再接着提交"), button: i18n.T("新建分支…"), do: gitDoBranch}
		if p.snap.RemoteURL != "" {
			f.sub = i18n.T("新建一个分支，就可以推送和拉取了")
		}
		return f
	case p.snap.RemoteURL == "":
		return gitFoot{icon: iconCloud, title: i18n.T("还没有设置远端"), sub: i18n.T("提交只保存在本机"), button: i18n.T("设置…"), do: gitDoRemote}
	case behind > 0:
		f := gitFoot{icon: iconDownload, title: gitPlural("远端有 %d 个新提交", behind), sub: origin, button: i18n.T("拉取"), do: gitDoPull}
		if n > 0 {
			f.sub = gitPlural("先拉取，再推送本机的 %d 个", n)
		}
		return f
	case !p.snap.HasHead:
		return gitFoot{icon: iconCloud, title: i18n.T("还没有提交"), sub: origin, button: i18n.T("拉取"), do: gitDoPull}
	case !p.timeline.Published:
		return gitFoot{icon: iconUpload, title: i18n.T("这个分支还没推送过"), sub: origin, button: i18n.T("推送"), do: gitDoPush}
	case n > 0:
		return gitFoot{icon: iconUpload, title: gitPlural("%d 个提交还没推送", n), sub: origin, button: i18n.T("推送"), do: gitDoPush}
	}
	return gitFoot{icon: iconCheck, tone: gitFootOK, title: i18n.T("和远端一致"), sub: origin, button: i18n.T("拉取"), do: gitDoPull}
}

// gitOrigin names a remote: its name and its address without what is only for
// machines, or for nobody's eyes.
func gitOrigin(name, url string) string {
	url = strings.TrimSuffix(strings.TrimSuffix(url, "/"), ".git")
	if _, rest, ok := strings.Cut(url, "://"); ok {
		url = rest
		if at := strings.Index(url, "@"); at >= 0 && !strings.Contains(url[:at], "/") {
			url = url[at+1:]
		}
	} else if user, rest, ok := strings.Cut(url, "@"); ok && !strings.ContainsAny(user, `/\`) {
		url = strings.Replace(rest, ":", "/", 1)
	}
	if name == "" {
		return url
	}
	return name + " · " + url
}

func (v *gitView) footDo(do int) {
	a := v.a
	switch do {
	case gitDoAbort:
		a.gitAbortMerge()
	case gitDoFinish:
		a.gitFinishMerge()
	case gitDoCancel:
		a.gitStop()
	case gitDoPush:
		a.gitPush()
	case gitDoPull:
		a.gitPull()
	case gitDoRemote:
		a.openGitRemoteModal()
	case gitDoReload:
		a.gitReload()
	case gitDoBranch:
		a.openBranchCard()
	}
}

func (v *gitView) foot() {
	a, fx, pal := v.a, v.fx, v.pal
	state := ui.NewMemo(func() gitFoot { a.watchModel(); return a.gitFoot() })
	busy := func() bool { return state.Get().tone == gitFootBusy }
	v.card(sideFoot, 3, "git-foot", func() {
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
						ui.Text(f.title).Key("git-foot-title").Style(s.FontSize(12.5), s.FixedLineHeight(18), s.TextColor(ink), s.SingleLine(true), s.NoShrink(v.below)).TooltipTruncated()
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
					if v.p.footBtn.Valid() {
						held = v.p.footBtn.Focused() || held && last.off
					}
					v.p.footBtn = ui.Element{}
					was := last
					last = b
					if b.label == "" {
						return
					}
					el := a.button("git-foot-button", b.label, sbtnSecondary, b.off).OnClick(func() { v.footDo(b.do) })
					if !named && (b.label != was.label || b.do != was.do) {
						el.Style(fx.comes(0, 140, 4, 4))
					}
					named = false
					if held && !b.off && !v.c.FocusTakesText() {
						el.Focus(ui.FocusOptions{PreventScroll: true})
					}
					v.p.footBtn = el
				})
			})
			ui.DynamicOn(func() [2]string {
				f := state.Get()
				return [2]string{f.reason, map[bool]string{true: i18n.T("打开远端设置")}[f.remoteButton]}
			}, func(k [2]string) {
				if k[0] == "" {
					return
				}
				ui.RichText(func() {
					ui.Text(k[0])
					if k[1] != "" {
						ui.Text(" ")
						ui.Link(k[1], "").Key("git-foot-remote").Style(s.TextColor(pal.link)).OnClick(a.openGitRemoteModal)
					}
				}).Style(s.FontSize(12), s.FixedLineHeight(19), s.TextColor(pal.dim), s.PaddingLeft(15), s.PaddingRight(15), s.PaddingBottom(v.either(11, 9)),
					s.MarginTop(v.either(0, -4)), s.Pretty(true), fx.comes(60, 160, 6, 4))
			})
		})
	})
}

// either is a measure of the panel beside the document, and of it below.
func (v *gitView) either(beside, below float32) func() float32 {
	return func() float32 {
		if v.below() {
			return below
		}
		return beside
	}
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

// ---- a space without a repository

const (
	gitBlankNot     = iota // there is one
	gitBlankStart          // it can have one
	gitBlankUnread         // it has one that cannot be read
	gitBlankOutside        // its files are in several folders
)

func (v *gitView) blankCard() {
	a, p, pal := v.a, v.p, v.pal
	v.card(sideBlank, 1, "git-blank", func() {
		ui.DynamicOn(func() int {
			switch {
			case v.repo():
				return gitBlankNot
			case a.gitSpace() == nil:
				return gitBlankOutside
			case p.loadErr != "":
				return gitBlankUnread
			}
			return gitBlankStart
		}, func(kind int) {
			if kind == gitBlankNot {
				return
			}
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), v.f.settles(),
				s.PaddingTop(v.either(64, 0)), s.PaddingRight(v.either(40, 20)), s.PaddingBottom(v.either(26, 0)), s.PaddingLeft(v.either(40, 20)),
				s.Gap(v.either(6, 4)), s.FontSize(12.5), s.FixedLineHeight(19), s.TextColor(pal.dim)).Children(func() {
				says := func(icon *ui.SVG, title, text string) {
					ui.Icon(icon).Style(s.FontSize(26))
					ui.Text(title).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(pal.ink), s.MarginTop(8), s.TextAlign(s.Center))
					ui.Text(text).Style(s.TextAlign(s.Center), s.Pretty(true))
				}
				switch kind {
				case gitBlankOutside:
					says(iconGitBranch, i18n.T("这个空间不能开启 Git"), i18n.T("外部空间里的文件来自不同的文件夹，\nGit 只能管理同一个文件夹里的文件。"))
					return
				case gitBlankUnread:
					says(iconAlert, i18n.T("ArcMD 用不了这个空间的 Git 仓库"), i18n.T("文档不受影响，仍然可以打开和编辑。"))
					ui.Text(func() string { a.watchModel(); return p.loadErr }).Selectable().Style(s.FontSize(12), s.TextAlign(s.Center), s.Pretty(true))
					ui.DynamicOn(func() bool { a.watchModel(); return p.busy != gitIdle }, func(reading bool) {
						a.button("git-blank-reload", i18n.T("重新读取"), sbtnSecondary, reading).OnClick(a.gitReload).Style(s.MarginTop(10))
					})
					return
				}
				says(iconGitBranch, i18n.T("这个空间还没有开启 Git"), i18n.T("开启后，每次提交都会留下一个版本，\n随时可以回去，也可以推送到远端。"))
				ui.DynamicOn(func() bool { a.watchModel(); return p.busy == gitStarting }, func(starting bool) {
					label := i18n.T("开启 Git")
					if starting {
						label = i18n.T("正在开启…")
					}
					a.inSpaceColor(func() {
						b := a.button("git-init", label, sbtnPrimary, starting).OnClick(a.gitInitRepo).Style(s.MarginTop(10))
						if starting {
							v.fx.shimmers(b)
						}
					})
				})
				a.button("git-init-remote", i18n.T("先设置远端…"), sbtnGhost, false).OnClick(a.openGitRemoteModal)
				ui.Text(i18n.T(".arcmd 和系统临时文件会自动忽略")).Style(s.FontSize(12), s.MarginTop(v.either(34, 10)), s.TextAlign(s.Center))
			})
		})
	})
}

// ---- questions

// gitQuestionPopup shows the question of the panel at what it is about.
func (a *App) gitQuestionPopup(l *sideLayout) {
	p := &a.gitPanel
	c := ui.Current()
	open := ui.NewSignal(false)
	var asked *gitQuestion
	place := ui.NewSignal(s.End)
	var show func(q *gitQuestion)
	show = func(q *gitQuestion) {
		if p.question != q {
			return
		}
		at := l.parts[sideFoot].Bounds()
		if p.from.Valid() {
			if b := p.from.Bounds(); b.W > 0 {
				at = b
			}
		} else if p.footBtn.Valid() {
			at = p.footBtn.Bounds()
		}
		if at.W == 0 || !l.f.open.Settled() {
			c.After(gitFrame, func() { show(q) }) // the panel opens for it
			return
		}
		align := s.End
		// Below the document a question must not cross the sidebar.
		if q.left || a.sideBelow() && at.X+at.W-gitAskWidth < l.layer.Bounds().X {
			align = s.Start
		}
		asked = q
		open.Set(false)
		place.Set(align)
		l.pointAt(at)
		open.Set(true)
	}
	ui.Watch(func() *gitQuestion { a.watchModel(); return p.question }, func(q, _ *gitQuestion) {
		if q == nil {
			open.Set(false)
			return
		}
		show(q)
	})
	ui.Watch(open.Get, func(on, _ bool) {
		if !on && p.question == asked {
			p.question = nil
			a.modelChanged()
		}
	})
	ui.DynamicOn(place.Get, func(align s.Alignment) {
		ui.PopoverBase(l.ask, open, func(panel ui.Element) {
			q := asked
			if q == nil {
				return
			}
			t := a.sideTheme()
			editor.StyleGlassMenuPanel(panel, t, a.pageStyle(a.paperDark))
			panel.Style(s.Width(gitAskWidth), s.Padding(14, 13, 13, 16), s.Gap(0), s.Direction(s.Vertical)).Role(ui.RoleDialog).Label(q.title)
			pal := gitColors(a.paperDark)
			panel.Children(func() {
				ui.Themed(t).Style(s.Background(s.Transparent), s.Direction(s.Vertical), s.FontSize(13), s.TextColor(pal.ink)).Children(func() {
					ui.Text(q.title).Style(s.FontWeight(600), s.FixedLineHeight(19))
					ui.Text(q.text).Style(s.FontSize(12.5), s.FixedLineHeight(19), s.TextColor(pal.ink.Alpha(.72)), s.Margin(5, 3, 12, 0))
					ui.Row().Style(s.Justify(s.End), s.Gap(8)).Children(func() {
						no := a.button("git-ask-no", i18n.T("取消"), sbtnSecondary, false).OnClick(func() { open.Set(false) })
						variant := sbtnPrimary
						if q.danger {
							variant = sbtnDanger
						}
						yes := a.button("git-ask-yes", q.action, variant, false).OnClick(func() {
							open.Set(false)
							q.run()
							if p.question == q {
								p.question = nil
							}
							a.modelChanged()
						})
						if q.danger {
							no.Focus()
						} else {
							yes.Focus()
						}
					})
				})
			})
		}, ui.Placement{Side: ui.SideBottom, Align: align, Offset: 8, EdgeMargin: 10})
	})
}

const gitAskWidth = float32(324)

// ---- the toolbar's button

// gitBadge is what the button in the toolbar tells about the space.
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

func (a *App) gitBadge() gitBadge {
	p := &a.gitPanel
	switch {
	case a.gitPanelConflictCount() > 0:
		return gitBadge{gitBadgeConflicts, a.gitPanelConflictCount()}
	case p.busy == gitPushing || p.busy == gitPulling:
		return gitBadge{kind: gitBadgeBusy}
	case p.failed != nil:
		return gitBadge{kind: gitBadgeFailed}
	case p.snap.IsRepo && len(p.snap.Changes) > 0:
		return gitBadge{gitBadgeChanges, len(p.snap.Changes)}
	}
	return gitBadge{}
}

func (a *App) gitToolbarTooltip() string {
	tip := i18n.T("版本控制")
	switch b := a.gitBadge(); b.kind {
	case gitBadgeConflicts:
		tip += " · " + gitPlural("%d 个文件有冲突", b.count)
	case gitBadgeBusy:
		tip += " · " + i18n.T("正在推送或拉取")
	case gitBadgeFailed:
		switch a.gitPanel.failed.kind {
		case gitPulling:
			tip += " · " + i18n.T("拉取失败")
		case gitPushing:
			tip += " · " + i18n.T("推送失败")
		default:
			tip += " · " + i18n.T("合并还没有提交")
		}
	case gitBadgeChanges:
		tip += " · " + gitPlural("%d 个文件有改动", b.count)
	}
	return a.withKey(tip, "git")
}

func (a *App) paintGitToolbarBadge(dark bool) {
	pal := gitColors(dark)
	pops := func(t float32) float32 {
		// A little more than its size, and back.
		if t < .6 {
			return ui.EaseOut(t/.6) * 1.18
		}
		return lerp(1.18, 1, ui.EaseOut((t-.6)/.4))
	}
	ui.DynamicOn(func() gitBadge { a.watchModel(); return a.gitBadge() }, func(b gitBadge) {
		enter := s.Of(ui.Animate(&ui.Transition{Pose: true, Opacity: true, Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: pops}}), s.Enter(s.Scale(.3), s.Opacity(.3)))
		dot := func(c s.Color) ui.Element {
			return ui.Box().Key("git-toolbar-dot").Style(s.Position(s.Absolute), s.Top(1), s.Right(1), s.Width(7), s.Height(7), s.Radius(3.5), s.Background(c), enter).PassThrough(true)
		}
		switch b.kind {
		case gitBadgeBusy:
			c := pal.current
			ui.Box().Key("git-toolbar-busy").Style(s.Position(s.Absolute), s.Top(1), s.Right(1), s.Width(7), s.Height(7)).PassThrough(true).Draw(func(p *ui.Painter, r ui.Rect) {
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
			bg := func() s.Color { a.watchModel(); return accentFill(a.look) }
			if b.kind == gitBadgeConflicts {
				ink, bg = pal.badgeInk, func() s.Color { return pal.badge }
			}
			label := fmt.Sprint(b.count)
			if b.count > 99 {
				label = "99+"
			}
			ui.Row().Key("git-toolbar-count").Style(
				s.Position(s.Absolute), s.Right(-3), s.Top(-1), s.MinWidth(14), s.Height(13), s.Padding(0, 4), s.Radius(7), s.Background(bg),
				s.Align(s.Center), s.Justify(s.Center), enter,
			).PassThrough(true).Children(func() {
				ui.Text(label).Style(s.FontSize(8.5), s.FontWeight(700), s.TextColor(ink), s.SingleLine(true))
			})
		}
	})
}

func (a *App) gitPanelToolbarButton(t *ui.Theme) {
	a.gitToolbarButtonIn("git-panel-toolbar", func() s.Color { return glass(t) }, t.Dark, func(off bool) ui.Element {
		return iconButtonWithTheme(t, "git-panel", iconGitBranch, i18n.T("版本控制"), "", off)
	})
}

func (a *App) topGitToolbarButton() {
	a.gitToolbarButtonIn("top-git-panel-toolbar", a.navColor(glass), a.paperLook.Dark, func(off bool) ui.Element {
		return a.navIconButton("top-git-panel", iconGitBranch, i18n.T("版本控制"), "", off)
	})
}

func (a *App) gitToolbarButtonIn(key string, open func() s.Color, dark bool, button func(off bool) ui.Element) {
	sp := a.state.ActiveSpace()
	ui.Box().Key(key).Style(s.Width(30), s.Height(30), s.NoShrink(true)).Children(func() {
		b := button(sp == nil || sp.IsExternal())
		b.Style(s.Dynamic(func() s.Attr {
			a.watchModel()
			if !a.gitPanel.open {
				return s.Of()
			}
			return s.Background(open())
		}))
		b.Tooltip(func() string { a.watchModel(); return a.gitToolbarTooltip() }).OnClick(a.toggleGitPanel)
		a.paintGitToolbarBadge(dark)
	})
}
