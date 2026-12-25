package app

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// This file draws the changes panel: what the user has to decide about, what
// changed on this device since the last sync, in this space and the others,
// and how the sync stands.

// cloudFewFiles is how many files of a space show until the user asks for all.
const cloudFewFiles = 50

// cloudParts are the cards of the panel over its last line, in their order.
// With nothing to list there is one in the place of them all, sideBlank.
var cloudParts = [...]int{sideConflicts, sideChanges, sideSpaces}

// cloudView is the changes panel while it shows.
type cloudView struct {
	*sideView
	p     *cloudPanelState
	space *space.Space
	stays [sideParts]*sideStay
}

// cloudView makes the parts of the panel.
func (a *App) cloudView(l *sideLayout, pal gitPalette) {
	v := &cloudView{p: &a.cloud, space: a.state.ActiveSpace()}
	v.sideView = a.newSideView(l, pal, func(time.Time) {}, func() {})
	asks := v.p.asks
	ui.Watch(func() int { a.watchModel(); return v.p.asks }, func(now, _ int) {
		if now != asks { // not for a panel that is made, as in other colors
			asks = now
			v.readsAgain()
		}
	})
	l.lay = v.lay
	v.titleRow()

	some := func(n func() int) func() bool { return func() bool { a.watchModel(); return n() > 0 } }
	order := 1
	card := func(part int, there func() bool, content func(i int, stay *sideStay)) {
		stay := v.stay(order, there)
		v.stays[part] = stay
		content(order, stay)
		if stay.on.Peek() {
			order++
		}
	}
	card(sideConflicts, some(func() int { return len(a.cloudCardIDs()) }), v.conflicts)
	card(sideChanges, some(func() int { return len(a.cloudRows(v.space.ID)) }), v.changes)
	card(sideSpaces, some(func() int { return len(a.cloudOthers()) }), v.others)
	card(sideBlank, func() bool { return v.blank() != cloudShows }, v.blankCard)
	v.stays[sideBlank].last = true
	v.foot("cloud-foot", max(2, order), func() bool { return true }, a.cloudFoot, v.footDo)
}

// lay places the cards: beside the document one above the other, each as high
// as what is in it while all fit, and side by side below it. The last line
// stays at the bottom.
func (v *cloudView) lay(w, h float32) (at [sideParts]ui.Rect) {
	l := v.l
	r := l.room(w, h)
	foot := l.need(sideFoot, r.W, r.H)
	at[sideFoot] = ui.Rect{X: r.X, Y: r.Y + r.H - foot, W: r.W, H: foot}
	r.H = max(0, r.H-foot-sideMargin)
	if ui.Untrack(v.stays[sideBlank].shows) {
		at[sideBlank] = r
		if !l.g.below {
			at[sideBlank].H = l.need(sideBlank, r.W, r.H)
		}
	}
	part, sum := [sideParts]float32{}, float32(0)
	for _, i := range cloudParts {
		part[i] = ui.Untrack(v.stays[i].room)
		sum += part[i]
	}
	if l.g.below {
		each := (r.W - sideMargin*max(0, sum-1)) / max(1, sum)
		x := r.X
		for _, i := range cloudParts {
			if part[i] > 0 {
				at[i] = ui.Rect{X: x, Y: r.Y, W: each * part[i], H: r.H}
				x += (each + sideMargin) * part[i]
			}
		}
		return at
	}
	// What is higher than its share gets what the others leave of theirs.
	var heights [sideParts]float32
	left, room := []int{}, r.H-sideMargin*max(0, sum-1)
	for _, i := range cloudParts {
		if part[i] > 0 {
			heights[i] = l.need(i, r.W, 1e6)
			left = append(left, i)
		}
	}
	for len(left) > 0 {
		n, parts := len(left), float32(0)
		for _, i := range left {
			parts += part[i]
		}
		share := max(0, room) / parts
		left = slices.DeleteFunc(left, func(i int) bool {
			fits := heights[i] <= share
			if fits {
				room -= heights[i] * part[i]
			}
			return fits
		})
		if len(left) == n {
			for _, i := range left {
				heights[i] = share
			}
			break
		}
	}
	y := r.Y
	for _, i := range cloudParts {
		if part[i] > 0 {
			at[i] = ui.Rect{X: r.X, Y: y, W: r.W, H: heights[i] * part[i]}
			y += (heights[i] + sideMargin) * part[i]
		}
	}
	return at
}

func (v *cloudView) titleRow() {
	a := v.a
	v.title("cloud-title", iconCloud, i18n.T("收起面板"), a.closeCloudPanel, func(func() float32) {
		ui.Text(i18n.T("变更")).Style(s.FontWeight(600), s.NoWrap(true), s.NoShrink(true)).IgnoreInput(true)
		ui.Text(a.nameOf(v.space)).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MinWidth(0), s.Shrink(1)).IgnoreInput(true)
		ui.Spacer()
		iconButton("cloud-reload", iconRefresh, i18n.T("重新读取"), i18n.T("重新读取"), false).Style(s.NoShrink(true), s.Margin(0, 1)).OnClick(a.cloudReadAgain)
	})
}

// list makes the content of a card: all of it scrolls when it is too long.
func (v *cloudView) list(key, label string, count func() int, rows func()) {
	list := ui.ScrollView().Key(key).Label(label).Style(s.MinHeight(0), s.Grow(1), v.f.settles())
	at := v.a.keepsPlace(key, list)
	fadesEdge(list, 0, func() float32 { return at.MaxY() - at.Y() })
	list.Children(func() {
		ui.Column().Children(func() {
			v.subhead(label, func() string { v.a.watchModel(); return fmt.Sprint(count()) }, nil)
			rows()
		})
	})
}

// ---- what the user has to decide about

func (v *cloudView) conflicts(order int, stay *sideStay) {
	a := v.a
	box := v.card(sideConflicts, order, "cloud-conflicts-card", stay.shows, func() {
		cards := func() []conflictID { a.watchModel(); return a.cloudCardIDs() }
		says := ui.NewMemoFunc(func() map[conflictID]sideConflict { a.watchModel(); return a.cloudConflictCards() }, maps.Equal)
		v.list("cloud-conflicts", i18n.T("需要你决定"), func() int { return len(cards()) }, func() {
			// Beside the document a card folds away and takes its room with it.
			// Below, where they are in columns, it fades, and then the others
			// move. Nothing else moves them, such as the way to the other place.
			folds := &ui.Transition{Colors: true, Opacity: true, Pose: true, Animation: ui.Animation{Duration: 200 * time.Millisecond}, ExitDuration: 150 * time.Millisecond}
			fades := &ui.Transition{Colors: true, Opacity: true, Pose: true, Animation: folds.Animation, ExitDuration: 110 * time.Millisecond}
			moves := &ui.Transition{Position: true, Width: true, Animation: ui.Animation{Duration: 240 * time.Millisecond, Ease: sideEase, Delay: 110 * time.Millisecond}}
			fewer, stop := ui.NewSignal(false), func() {}
			ui.Watch(func() int { return len(cards()) }, func(n, was int) {
				if n < was {
					stop()
					fewer.Set(true)
					stop = v.c.After(400*time.Millisecond, func() { fewer.Set(false) })
				}
			})
			ui.OnCleanup(func() { stop() })
			leaves := s.Dynamic(func() s.Attr {
				switch {
				case !v.below():
					return s.Of(ui.Animate(folds), s.Exit(s.Opacity(0), s.Collapse(true)))
				case fewer.Get():
					return s.Of(ui.Animate(moves), s.Exit(s.Opacity(0)))
				}
				return s.Of(ui.Animate(fades), s.Exit(s.Opacity(0)))
			})
			grid := ui.Box()
			size := grid.Size()
			grid.Style(s.Gap(8), s.Padding(0, 10, 8, 10), s.Dynamic(func() s.Attr {
				if v.below() {
					least := float32(240)
					if room := size.Get().Width - 20; room > 0 {
						least = min(least, room)
					}
					return s.Of(s.Columns(s.RepeatAutoFit(s.Fr(1).Min(least))), s.Align(s.Start))
				}
				return s.Direction(s.Vertical)
			})).Children(func() {
				ui.For(cards, func(id conflictID) conflictID { return id }, func(id conflictID) {
					var note func() string
					if sp := a.state.Get(id.space); sp != nil && sp != v.space {
						note = a.nameOf(sp)
					}
					var last sideConflict // while it leaves
					v.conflictCard(fmt.Sprintf("cloud-conflict-%d-%s-%s", id.source, id.space, id.rel), id.rel, note, func() sideConflict {
						if c, ok := says.Get()[id]; ok {
							last = c
						}
						return last
					}, func() { a.cloudResolve(id) }).Style(s.NoShrink(true), leaves)
				})
			})
		})
	})
	stay.moves(box)
}

// ---- what changed

func (v *cloudView) changes(order int, stay *sideStay) {
	box := v.card(sideChanges, order, "cloud-changes-card", stay.shows, func() {
		files := v.filesOf(v.space.ID)
		v.list("cloud-changes", i18n.T("本机改动"), func() int { return len(files.Get().all) }, func() {
			v.files(files, v.space.ID, sideChanges, false)
			ui.Box().Style(s.Height(7), s.NoShrink(true))
		})
	})
	stay.moves(box)
}

// cloudFiles are the changed files of a space.
type cloudFiles struct {
	all []cloudFile
	at  map[string]cloudFile
}

func (v *cloudView) filesOf(id string) *ui.Memo[*cloudFiles] {
	return ui.NewMemo(func() *cloudFiles {
		v.a.watchModel()
		files := &cloudFiles{all: v.a.cloudRows(id), at: map[string]cloudFile{}}
		for _, f := range files.all {
			files.at[f.path] = f
		}
		return files
	})
}

// files are the rows of the changed files of the space id, in the card part.
// When comes is set they come one after another.
func (v *cloudView) files(files *ui.Memo[*cloudFiles], id string, part int, comes bool) {
	a, p := v.a, v.p
	all := func() bool { a.watchModel(); return p.all[id] }
	made := false
	ui.For(func() []string {
		few := files.Get().all
		if len(few) > cloudFewFiles && !all() {
			few = few[:cloudFewFiles]
		}
		paths := make([]string, len(few))
		for i, f := range few {
			paths[i] = f.path
		}
		return paths
	}, func(rel string) string { return rel }, func(rel string) {
		enter := s.Enter(s.Opacity(0), s.Y(6), s.Collapse(true))
		if i := ui.Untrack(func() int {
			return slices.IndexFunc(files.Get().all, func(f cloudFile) bool { return f.path == rel })
		}); comes && !made {
			enter = v.fx.comes(40*float32(min(i, 8)), 130, 6, 4)
		} else if made && i >= cloudFewFiles {
			enter = v.fx.comes(28*float32(min(i-cloudFewFiles, 6)), 130, 6, 4)
		}
		v.file(files, id, rel, enter)
	})
	ui.Show(func() bool { return len(files.Get().all) > cloudFewFiles }, func() {
		v.moreFiles("cloud-more-"+id, part, all, func() int { return len(files.Get().all) - cloudFewFiles }, func() {
			if p.all == nil {
				p.all = map[string]bool{}
			}
			p.all[id] = !p.all[id]
		})
	})
	made = true
}

func (v *cloudView) file(files *ui.Memo[*cloudFiles], id, rel string, enter s.Attr) {
	a := v.a
	// A file that changed back shows as it was while its row leaves.
	var last cloudFile
	file := func() cloudFile {
		if f, ok := files.Get().at[rel]; ok {
			last = f
		}
		return last
	}
	row := v.fileRow(sideFile{
		key: "cloud-file-" + id + "-" + rel, rel: rel,
		change: func() sideChange {
			f := file()
			return sideChange{known: f.path != "", status: f.status, added: f.added, removed: f.removed}
		},
		note:  func() string { return gitFolder(rel, gitEdited(file().edited, a.gitNow())) },
		shown: func() bool { a.watchModel(); return a.cloudReviewing(id, rel) },
		open:  func() { a.cloudReview(id, rel) },
		menu: func(m *editor.PopupMenu, _ ui.Element, gone bool) {
			menuItem(m, iconFile, i18n.T("打开")).Disabled(gone).OnClick(func() { a.openSpaceFile(id, rel) })
			v.copyPath(m, rel)
		},
		enter: enter,
	})
	if id == v.space.ID {
		v.fx.sweeps(row, func() time.Time {
			a.watchModel()
			for _, f := range v.p.sent {
				if f.path == rel {
					return f.at
				}
			}
			return time.Time{}
		}, 0, .2)
	}
}

// ---- the other spaces

func (v *cloudView) others(order int, stay *sideStay) {
	a := v.a
	box := v.card(sideSpaces, order, "cloud-spaces-card", stay.shows, func() {
		v.list("cloud-spaces", i18n.T("其他空间"), func() int { return len(a.cloudOthers()) }, func() {
			ui.For(func() []string { a.watchModel(); return a.cloudOthers() }, func(id string) string { return id }, v.other)
			ui.Box().Style(s.Height(7), s.NoShrink(true))
		})
	})
	stay.moves(box)
}

// nameOf is the name of the space sp, which may get another one while it shows.
func (a *App) nameOf(sp *space.Space) func() string {
	return func() string { a.watchModel(); return sp.Name }
}

// other is a space that is not the current one, and its files once it is
// open.
func (v *cloudView) other(id string) {
	a, p, pal := v.a, v.p, v.pal
	sp := a.state.Get(id)
	if sp == nil {
		return
	}
	files := v.filesOf(id)
	var last *cloudFiles // while the row leaves
	known := func() *cloudFiles {
		if now := files.Get(); last == nil || len(now.all) > 0 {
			last = now
		}
		return last
	}
	open := func() bool { a.watchModel(); return p.unfolded[id] }
	name, count := a.nameOf(sp), func() string { return cloudCount(known().all, "%d 篇改动", "%d 个文件有改动") }
	row := ui.ButtonBase().Key("cloud-space-" + id).Group().FocusRing(false).Expanded(open).Label(func() string { return name() + i18n.T("，") + count() })
	row.Style(s.Height(34), s.Padding(0, 17, 0, 16), s.Gap(8), s.Align(s.Center), s.Justify(s.Start), s.NoShrink(true), s.Cursor(s.CursorPointer),
		ui.Animate(v.fileMove), s.Enter(s.Opacity(0), s.Y(6), s.Collapse(true)), s.Exit(s.Opacity(0), s.Collapse(true)))
	row.OnClick(func() {
		if p.unfolded == nil {
			p.unfolded = map[string]bool{}
		}
		p.unfolded[id] = !p.unfolded[id]
		a.modelChanged()
	})
	at := opens(open, 170, 130)
	row.Children(func() {
		v.marked(row, 1, func() bool { return false })
		ui.Row().Style(s.Width(15), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
			ui.DynamicOn(func() [3]string { return [3]string{sp.Icon, sp.Symbol, name()} }, func(is [3]string) {
				size := float32(12.5)
				if lucideIcons[is[1]] != nil {
					size = 16
				}
				spaceGlyph(is[0], is[1], is[2], size, pal.dim)
			})
		})
		ui.Text(name).Style(s.SingleLine(true), s.MinWidth(0), s.Shrink(1))
		ui.Box().Style(s.Grow(1))
		ui.Text(count).Style(s.FontSize(12), s.TextColor(pal.dim), s.NoWrap(true), s.NoShrink(true))
		turn := ui.AnimateTo(func() float32 { return 90 * b2f(open()) }, ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseOut})
		ui.Icon(iconChevronRight).Style(s.FontSize(14), s.TextColor(pal.dim), s.NoShrink(true), ui.LivePose(func() s.Transform { return s.Transform{Rotate: turn.Get()} }))
	})
	ui.Show(func() bool { return open() || at.Get() > 0 }, func() {
		box := ui.Column()
		box.Children(func() {
			inside := ui.Column()
			inside.Children(func() { v.files(files, id, sideSpaces, true) })
			unfolds(box, inside, at.Get)
		})
	})
}

// cloudCount says how many files there are: documents when all are.
func cloudCount(files []cloudFile, documents, others string) string {
	if slices.ContainsFunc(files, func(f cloudFile) bool { return !vault.IsDocument(f.path) }) {
		return gitPlural(others, len(files))
	}
	return gitPlural(documents, len(files))
}

// ---- nothing to show

const (
	cloudShows   = iota // there is something
	cloudReads          // it is not known yet
	cloudEven           // everything is in the cloud
	cloudNoneNew        // nothing changed lately
)

// blank is what the panel says while it has nothing to list.
func (v *cloudView) blank() int {
	a, p := v.a, v.p
	a.watchModel()
	id := v.space.ID
	switch here := p.spaces[id]; {
	case len(a.cloudCardIDs()) > 0 || len(a.cloudRows(id)) > 0 || len(a.cloudOthers()) > 0 || here.failed != "":
		return cloudShows
	case !p.complete || !here.read:
		return cloudReads
	case a.cloudSyncs(id) && !here.synced.IsZero() && p.failed == "":
		return cloudEven
	}
	return cloudNoneNew
}

func (v *cloudView) blankCard(order int, stay *sideStay) {
	pal := v.pal
	box := v.card(sideBlank, order, "cloud-blank", stay.shows, func() {
		last := cloudReads // while it leaves
		ui.DynamicOn(func() int {
			if now := v.blank(); now != cloudShows {
				last = now
			}
			return last
		}, func(kind int) {
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), v.f.settles(),
				s.PaddingTop(v.either(34, 0)), s.PaddingRight(v.either(40, 20)), s.PaddingBottom(v.either(32, 0)), s.PaddingLeft(v.either(40, 20)),
				s.Gap(v.either(6, 4)), s.FontSize(12.5), s.FixedLineHeight(19), s.TextColor(pal.dim)).Children(func() {
				if kind == cloudReads {
					// It mostly takes no longer than a blink.
					late := ui.NewSignal(false)
					stop := v.c.After(400*time.Millisecond, func() { late.Set(true) })
					ui.OnCleanup(func() { stop() })
					ui.Show(late.Get, func() {
						gitSpinner(18, pal.dim).Style(v.fx.comes(0, 140, 0, 0))
						ui.Text(i18n.T("正在读取改动…")).Style(v.fx.comes(0, 140, 4, 4))
					})
					return
				}
				gitCheck(26, pal.ok)
				title := i18n.T("最近没有改动")
				if kind == cloudEven {
					title = i18n.T("和云端一致")
				}
				ui.Text(title).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(pal.ink), s.MarginTop(8), s.TextAlign(s.Center))
				ui.Text(i18n.T("改过的文档会出现在这里")).Style(s.TextAlign(s.Center), s.Pretty(true))
			})
		})
	})
	stay.moves(box)
}

// ---- the last line

const (
	cloudDoNone = iota
	cloudDoSync
	cloudDoSettings
	cloudDoRead
)

func (a *App) cloudFoot() gitFoot {
	p, sp := &a.cloud, a.state.ActiveSpace()
	if sp == nil {
		return gitFoot{}
	}
	here, rows := p.spaces[sp.ID], a.cloudRows(sp.ID)
	waiting := func() string { return cloudCount(rows, "%d 篇文档等待上传", "%d 个文件等待上传") }
	switch {
	case a.cloudPlugin() == nil:
		return gitFoot{icon: iconHistory, title: i18n.T("没有开启云端同步"), sub: i18n.T("和版本历史里的旧版本对照")}
	case a.cloudSyncing():
		f := gitFoot{icon: iconLoader, tone: gitFootBusy, title: i18n.T("正在同步…"), sub: i18n.T("正在检查云端"), button: i18n.T("立即同步"), do: cloudDoSync, off: true}
		if len(rows) > 0 && a.cloudSyncs(sp.ID) {
			f.sub = waiting()
		}
		return f
	case p.failed != "":
		return gitFoot{icon: iconAlert, tone: gitFootFailed, title: i18n.T("同步失败"), sub: i18n.T("改动还在本机，没有丢"),
			button: i18n.T("重试"), do: cloudDoSync, reason: p.failed}
	case here.failed != "":
		return gitFoot{icon: iconAlert, tone: gitFootFailed, title: i18n.T("读取改动失败"), sub: i18n.T("上面可能不是最新的"),
			button: i18n.T("重新读取"), do: cloudDoRead, reason: here.failed}
	case sp.IsExternal():
		return gitFoot{icon: iconHistory, title: i18n.T("外部空间不能加入云端同步"), sub: i18n.T("和版本历史里的旧版本对照")}
	case !a.cloudSyncs(sp.ID):
		return gitFoot{icon: iconHistory, title: i18n.T("这个空间没有加入云端同步"), sub: i18n.T("和版本历史里的旧版本对照"), button: i18n.T("设置…"), do: cloudDoSettings}
	case here.synced.IsZero():
		return gitFoot{icon: iconCloud, title: i18n.T("还没有同步过"), sub: i18n.T("先和版本历史对照"), button: i18n.T("立即同步"), do: cloudDoSync}
	}
	f := gitFoot{icon: iconCloud, title: gitFill(i18n.T("上次同步 %s"), a.cloudWhen(here.synced)), button: i18n.T("立即同步"), do: cloudDoSync}
	switch {
	case a.cloudUploadsAfter(len(rows)):
		f.sub = i18n.T("合并完成后自动上传")
	case len(rows) > 0:
		f.sub = waiting()
	case here.read:
		f.sub = i18n.T("没有等待上传的文档")
	}
	return f
}

// cloudWhen is when the last sync was, and today only the time of it.
func (a *App) cloudWhen(t time.Time) string {
	if now := a.gitNow(); gitDaysAgo(t, now) > 0 {
		return gitWhen(t, now)
	}
	return gitClock(t, a.gitNow())
}

func (v *cloudView) footDo(do int) {
	a := v.a
	switch do {
	case cloudDoSync:
		a.cloudSync()
	case cloudDoSettings:
		a.openPluginSettings(cloudSyncPluginID)
	case cloudDoRead:
		a.cloudReadAgain()
	}
}

// ---- the toolbar's button

func (a *App) cloudBadge() gitBadge {
	switch n := len(a.cloudConflicts()); {
	case a.cloudSyncing():
		return gitBadge{kind: gitBadgeBusy}
	case a.cloud.failed != "" && a.cloudPlugin() != nil:
		return gitBadge{kind: gitBadgeFailed}
	case n > 0:
		return gitBadge{gitBadgeConflicts, n}
	}
	return gitBadge{}
}

func (a *App) cloudToolbarTooltip() string {
	tip := i18n.T("变更")
	switch b := a.cloudBadge(); b.kind {
	case gitBadgeBusy:
		tip += " · " + i18n.T("正在同步")
	case gitBadgeFailed:
		tip += " · " + i18n.T("同步失败")
	case gitBadgeConflicts:
		says := "%d 篇文档有冲突"
		if !a.cloudDocuments() {
			says = "%d 个文件有冲突"
		}
		tip += " · " + gitPlural(says, b.count)
	}
	return tip
}

// cloudInToolbar reports whether the toolbar has the panel's button: when
// there is a cloud, or something to decide about.
func (a *App) cloudInToolbar() bool {
	return a.cloudPlugin() != nil || a.cloud.open || len(a.cloudConflicts()) > 0
}

func (a *App) cloudToolbarButton(t *ui.Theme) {
	ui.Show(func() bool { a.watchModel(); return a.cloudInToolbar() }, func() {
		a.sideButton("cloud-toolbar", sideCloud, func() s.Color { return glass(t) }, t.Dark, a.cloudBadge, a.cloudToolbarTooltip, a.toggleCloudPanel, func() ui.Element {
			return iconButtonWithTheme(t, "cloud", iconCloud, i18n.T("变更"), "", false)
		})
	})
}

func (a *App) topCloudToolbarButton() {
	a.sideButton("top-cloud-toolbar", sideCloud, a.navColor(glass), a.paperLook.Dark, a.cloudBadge, a.cloudToolbarTooltip, a.toggleCloudPanel, func() ui.Element {
		return a.navIconButton("top-cloud", iconCloud, i18n.T("变更"), "", false)
	})
}
