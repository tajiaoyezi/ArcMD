package app

import (
	"time"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	topTabHeight    float32 = 30
	topTabRadius    float32 = 8
	topTabMaxWidth  float32 = 176
	topTabGap       float32 = 3
	topTabScrollH   float32 = 36
	topTabSpaceMaxW float32 = 116
)

func topTabActiveFill(t *ui.Theme) s.Color {
	return pick(t, white.Alpha(0.92), white.Alpha(0.16))
}

func topTabActiveRim(t *ui.Theme) s.Color {
	return pick(t, black.Alpha(0.08), white.Alpha(0.14))
}

func (a *App) sharedNavToggle() bool {
	return a.topTabsOnFoldEnabled() && !a.focus && !a.library.open && !a.splitViewActive()
}

// Palette colors follow the surrounding Themed automatically. Bind the
// derived colors too, without replacing the controls as the pager moves.
func (a *App) navColor(token func(*ui.Theme) s.Color) func() s.Color {
	c := ui.Current()
	return func() s.Color {
		a.watchModel()
		if a.chromeTheme != nil {
			return token(a.chromeTheme)
		}
		return token(c.Theme())
	}
}

func (a *App) navHover() s.Attr {
	fill := a.navColor(hoverFill)
	return s.Dynamic(func() s.Attr { return s.Hover(s.Background(fill())) })
}

func (a *App) navIconButton(key string, icon *ui.SVG, label, tip string, disabled bool) ui.Element {
	return styleIconButtonInk(ui.Box().Role(ui.RoleButton), s.Palette.Text, a.navHover(), key, icon, label, tip, disabled)
}

// Keep the same hit target beside the native window buttons as the dock
// passes underneath it, including when a second click reverses the motion.
func (a *App) navSidebarToggle() {
	c := ui.Current()
	ui.Show(func() bool { a.watchModel(); return a.sharedNavToggle() }, func() {
		label := func() string {
			a.watchModel()
			if a.folded() {
				return i18n.T("展开侧边栏")
			}
			return i18n.T("收起侧边栏")
		}
		a.navIconButton("toggle-sidebar", iconSidebar, ui.Untrack(label), "", false).Style(
			s.Position(s.Absolute), s.Left(func() float32 { return c.TitleBar().Get().Left + 16 }),
			s.Top(func() float32 { return (max(c.TitleBar().Get().Height, 46) - 30) / 2 }),
		).Label(label).Tooltip(func() string { return a.withKey(label(), "sidebar") }).OnClick(a.toggleSidebar)
		a.topFavoriteBar(c)
	})
}

func (a *App) topTabBar(caption float32, cardWidth func() float32, bar ui.TitleBar) {
	ui.Column().Key("nav-tools").Style(s.Height(max(bar.Height, 46)), s.NoShrink(true)).Children(func() {
		a.topTabStrip(caption, cardWidth, bar)
		// Keep the strip laid out while the document tools fade, so even
		// the first reverse flight has a measured destination.
		ui.Show(func() bool { a.watchModel(); return a.navMorph.toolbarMix() > .5 }, func() {
			ui.Column().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0),
				ui.LiveOpacity(func() float32 { return smooth(seg(a.navMorph.toolbarMix(), .5, 1)) }),
			).Children(func() {
				a.toolbar(false, caption, ui.Untrack(cardWidth), bar)
			})
		})
	})
}

func (a *App) topTabStart(dock float32, bar ui.TitleBar, at time.Duration) float32 {
	start := bar.Left + 46
	if width := a.topFavoriteWidth(bar); width > 0 {
		// Leave the stationary favorites room until their icons have
		// left the strip, then let the space switcher close the gap.
		start += (width + favoriteGap) * (1 - smooth(seg(float32(at)/float32(time.Millisecond), 360, 690)))
	}
	return max(start, max(8, dock)+4)
}

func topTabWidth(viewport, count float32) float32 {
	// At 85 DIPs a folder keeps two full-width characters between its
	// glyph and chevron. Once tighter, let the strip scroll.
	return min(topTabMaxWidth, max(85, (viewport-topTabHeight-4)/max(1, count)-topTabGap))
}

// A plain wheel pans the strip under the pointer. Leave horizontal gestures
// and Shift+wheel to the scroll view so they move only once.
func (a *App) trackTopStrip(view ui.Element, state *ui.ScrollState) {
	var target float32
	view.TrackScroll(state).Scrollbars(false).OnScroll(func(ev ui.ScrollEvent) bool {
		if a.navMorph.active() {
			return true // The visible slots are the flight endpoints.
		}
		if ev.Mods != 0 || abs32(ev.DY) <= abs32(ev.DX) || state.MaxX() <= 0 {
			return false
		}
		// Accumulate successive notches, but turn from the visible position.
		x := state.X()
		if !ev.Precise && state.Scrolling() && (target-x)*ev.DY > 0 {
			x = target
		}
		target = min(state.MaxX(), max(0, x+ev.DY))
		if ev.Precise {
			view.ScrollTo(target, 0)
		} else {
			// Match MyGo's wheel glide. ScrollTo honors reduced motion.
			view.ScrollTo(target, 0, ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut})
		}
		return true
	})
}

// The strip shares the title row with the fixed sidebar toggle.
func (a *App) topTabStrip(caption float32, cardWidth func() float32, bar ui.TitleBar) {
	c := ui.Current()
	sp := a.state.ActiveSpace()

	right := bar.Right
	if a.rightPanelShown > 0.5 {
		right = 0
	}
	right += caption

	row := ui.Row().Key("top-tab-bar").Style(
		s.Height(max(bar.Height, 46)),
		s.Padding(0, right, 0, 0),
		s.Gap(4),
		s.Align(s.Center),
		ui.LiveOpacity(func() float32 {
			a.watchModel()
			return 1 - smooth(seg(a.navMorph.toolbarMix(), 0, .5))
		}),
	).DragWindow().IgnoreInput(func() bool { a.watchModel(); return a.navMorph.toolbarMix() > 0 })

	if a.rightPanelShown > 0.5 {
		row.Style(s.Overflow(s.Clip))
	}

	row.Children(func() {
		start := func() float32 {
			a.watchModel()
			var at time.Duration
			if m := &a.navMorph; m.active() {
				at = m.head.Get()
			}
			return a.topTabStart(a.dockWidth.Get(), bar, at)
		}
		leading := ui.Box().Style(s.Width(func() float32 {
			return start() - max(8, a.dockWidth.Get())
		}), s.NoShrink(true))

		if sp != nil {
			a.topSpaceSwitcher(sp)
			ui.Box().Key("topbar-sep").Style(
				s.Width(1),
				s.Height(14),
				s.Margin(0, 2),
				s.Background(a.navColor(separator)),
				s.NoShrink(true),
			)
		}

		// Center horizontally scrollable tab strip (keeps empty trailing area
		// draggable as part of the toolbar's DragWindow region).
		scroll := ui.ScrollView().Key("topbar-tabs").Style(
			s.Direction(s.Horizontal),
			s.Overflow(s.ScrollX),
			s.Grow(1),
			s.Basis(0),
			s.MinWidth(0),
			s.Height(topTabScrollH),
		)
		a.trackTopStrip(scroll, a.topTabScroll.Track())
		a.topTabs.viewport = scroll

		// Right minimal controls.
		if !a.updates.whatsNewOpen && a.doc != nil && a.doc.space.IsTemporaryExternal(a.doc.rel) {
			a.temporaryExternalControls(a.columnTheme(c, sp), a.doc.space, a.doc.rel)
		}
		a.navIconButton("topbar-search", iconSearch, i18n.T("命令栏"), a.withKey(i18n.T("命令栏"), "palette"), false).OnClick(func() {
			a.openPalette()
		})
		if a.cloudInToolbar() {
			a.topCloudToolbarButton()
		}
		if a.gitPanel.snap.IsRepo || a.gitPanel.open {
			a.topGitToolbarButton()
		}
		ask := a.navIconButton("ask", iconAsk, i18n.T("问答"), a.withKey(i18n.T("向当前空间提问"), "ask"), sp == nil)
		if a.qa.open {
			ask.Style(s.Background(a.navColor(glass)))
		}
		ask.OnClick(func() {
			a.toggleQA()
		})
		a.moreMenu()

		// Before the tabs are attached, measure just the tools, gaps and
		// margins. The scroll view reports its size only after first paint.
		// The title row includes the two 1-DIP borders around the paper.
		toolsWidth, _ := row.MeasureWithin(1e30, max(bar.Height, 46))
		initial := ui.Untrack(cardWidth) + 2 - toolsWidth
		scroll.Children(func() {
			strip := ui.Row().Key("topbar-tabs-row").Style(
				s.Height(topTabScrollH),
				s.Gap(topTabGap),
				s.Align(s.Center),
				s.PaddingEnd(func() float32 {
					a.watchModel()
					if a.navMorph.keepSlots {
						// As the favorites leave, the viewport may widen. Give
						// that space to the trailing inset so the scroll view
						// doesn't clamp its offset and move the launch points.
						return 4 + max(0, a.topTabStart(0, bar, 0)-start())
					}
					return 4
				}),
			)
			strip.Children(func() {
				if sp != nil {
					nodes := a.topTabNodes(sp)
					size := scroll.Size()
					limit := ui.NewMemo(func() float32 {
						// Equal slots keep the trailing controls in place as the
						// dock advances. Reassign each vacated slot gradually.
						w := size.Get().Width
						if w <= 0 {
							return topTabWidth(initial, float32(len(nodes)))
						}
						a.watchModel()
						count := float32(len(nodes))
						m := &a.navMorph
						if m.active() {
							count -= m.releasedSlots(m.head.Get())
							// Size comes from the last layout. Include the dock's
							// current displacement so the + never clips for a frame.
							if r := leading.LayoutBounds(); r.W > 0 {
								w += r.X + r.W - start()
							}
						}
						return topTabWidth(w, count)
					})
					for i, n := range nodes {
						if n.Dir {
							a.topFolderTab(sp, n, limit.Get)
						} else {
							a.topDocTab(sp, n, limit.Get)
						}
						if i+1 < len(nodes) && sp.IsPinned(n.Path) && !sp.IsPinned(nodes[i+1].Path) {
							// Center the divider in the existing gap so it
							// doesn't shift the measured launch positions.
							ui.Box().Key("topbar-pins-divider").Style(
								s.Width(1), s.Height(14), s.Margin(0, -(topTabGap+1)/2),
								s.NoShrink(true), s.Background(a.navColor(separator)), a.topTabPosition(),
								ui.LiveOpacity(func() float32 {
									a.watchModel()
									return b2f(!a.navMorph.tabHidden(sp.ID, n.Path))
								}),
							).IgnoreInput(true)
						}
					}
					a.topNewButton(sp)
				}
			})
		})
	})
}

func (a *App) topSpaceSwitcher(sp *space.Space) {
	trig := a.menuButton(func(m *editor.PopupMenu) {
		for _, item := range a.state.Spaces {
			sItem := item
			menuCheckItem(m, nil, sItem.Name, sItem.ID == sp.ID).OnClick(func() {
				a.switchSpace(sItem.ID)
			})
		}
		if len(a.state.Favorites) > 0 {
			m.Separator()
			submenuItem(m, iconStar, i18n.T("收藏"), func(sub *editor.PopupMenu) {
				for _, fav := range a.state.Favorites {
					f := fav
					fsp := a.state.Get(f.Space)
					if fsp == nil {
						continue
					}
					name := docName(a.iconTitle(f.Space, f.Path))
					if f.Space != sp.ID {
						name = name + " · " + fsp.Name
					}
					checked := a.doc != nil && a.doc.space == fsp && a.doc.rel == f.Path
					menuCheckItem(sub, fileIconGlyph(f.Path), name, checked).OnClick(func() {
						a.openFavorite(f)
					})
				}
			})
		}
		m.Separator()
		if !sp.IsExternal() {
			menuItem(m, iconHome, i18n.T("空间书桌")).OnClick(func() {
				a.openSpaceHome()
			})
		}
		menuItem(m, iconLayers, i18n.T("资料库")).OnClick(func() {
			a.toggleLibrary()
		})
		menuItem(m, iconPlus, i18n.T("新建空间")).OnClick(func() {
			a.newSpaceForm()
		})
	}, ui.PopoverMenuButtonOptions{
		Placement: ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 6},
	})
	trig.Key("topbar-space").Style(
		s.Height(topTabHeight),
		s.Padding(0, 8, 0, 8),
		s.Gap(6),
		s.Radius(topTabRadius),
		s.Align(s.Center),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		a.navHover(),
	).Focusable().Role(ui.RoleButton).Label(i18n.T("切换空间")).Tooltip(sp.Name)
	trig.Children(func() {
		spaceGlyph(sp.Icon, sp.Symbol, sp.Name, 14, s.Palette.Accent)
		ui.Text(sp.Name).Style(
			s.FontSize(13),
			s.FontWeight(600),
			s.TextColor(s.Palette.Text),
			s.SingleLine(true),
			s.MaxWidth(topTabSpaceMaxW),
			s.MinWidth(0),
		)
		ui.Icon(iconChevronDown).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
	})
}

func (a *App) topTabPosition() s.Attr {
	// Folder expansion normally animates new positions. During a morph
	// the playhead already moves the slots. A new space should also
	// start at its own positions, even when paths match the old space.
	tr := ui.Animate(&ui.Transition{Animation: topFolderExpandAnim, Position: true})
	return s.Dynamic(func() s.Attr {
		a.watchModel()
		if a.navMorph.active() || a.pager.moving() {
			return ui.Animate(nil)
		}
		return tr
	})
}

func (a *App) bindTopTab(tab ui.Element, sp *space.Space, rel string, dim bool, width func() float32) {
	a.topTabs.register(place{sp.ID, rel}, tab)
	hidden := func() bool {
		a.watchModel()
		return a.navMorph.tabHidden(sp.ID, rel)
	}
	tab.Style(ui.LiveOpacity(func() float32 {
		if hidden() {
			return 0
		}
		if dim {
			return .62
		}
		return 1
	}), a.topTabPosition()).IgnoreInput(hidden).AccessHidden(hidden)
	// Use this frame's width for both layout and gap closure. Reading
	// the previous layout here would push the last tab out of view.
	tab.Style(s.MarginEnd(func() float32 {
		a.watchModel()
		m := &a.navMorph
		if i, ok := m.itemIndex[rel]; ok && !m.keepSlots {
			return -(width() + topTabGap) * navSlotRelease(m.head.Get()-m.items[i].at)
		}
		return 0
	}))
}

func (a *App) topDocTab(sp *space.Space, n *vault.Node, limit func() float32) {
	chosen := a.pageShows(sp.ID, n.Path)
	pinned := inPins(sp, n.Path)
	dim := pinned && !a.isOpen(sp, n.Path) || (sp.IsExternal() && n.Missing)
	dirty := a.doc != nil && a.doc.space == sp && a.doc.rel == n.Path && a.doc.hasUnsavedChanges()

	title := docName(n.Title())
	tab := ui.Row().Key("top-tab:"+n.Path).Style(
		s.Height(topTabHeight),
		s.Padding(0, 10),
		s.Gap(6),
		s.Radius(topTabRadius),
		s.Align(s.Center),
		s.Width(limit),
		s.MinWidth(0),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
	).Focusable().FocusRing(false).Role(ui.RoleTab).AccessSelected(chosen).Label(n.Title()).Tooltip(n.Path)

	if chosen {
		tab.Style(
			s.Background(a.navColor(topTabActiveFill)),
			s.BorderWidth(1),
			s.BorderColor(a.navColor(topTabActiveRim)),
		)
		if !a.paperLook.Dark {
			tab.Style(s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: black.Alpha(0.06)}))
		}
	} else {
		tab.Style(a.navHover())
	}

	a.bindTopTab(tab, sp, n.Path, dim, limit)
	tab.OnClick(func() {
		a.openIn(sp, n.Path)
	})
	a.contextMenu(tab, func(m *editor.PopupMenu) {
		a.nodeMenu(m, sp, n)
	})

	ink := s.Palette.Text.Alpha(0.78)
	if chosen {
		ink = s.Palette.Text
	}
	tab.Children(func() {
		fileIconWithInk(n.Path, a.iconTitle(sp.ID, n.Path), 14, a.navColor(docIconInk))
		txt := ui.Text(title).Style(
			s.FontSize(13),
			s.TextColor(ink),
			s.SingleLine(true),
			s.Shrink(1),
			s.MinWidth(0),
		)
		if chosen {
			txt.Style(s.FontWeight(500))
		}
		if dirty {
			ui.Box().Key("top-tab-dirty").Style(
				s.Width(6), s.Height(6), s.Radius(3),
				s.Background(s.Palette.Accent),
				s.NoShrink(true),
			)
		}
	})
}

func (a *App) topNewButton(sp *space.Space) {
	btn := ui.Box().Key("topbar-new").Style(
		s.Width(topTabHeight),
		s.Height(topTabHeight),
		s.Radius(topTabRadius),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		a.navHover(),
	).Focusable().Role(ui.RoleButton).Label(i18n.T("新建文档")).Tooltip(a.withKey(i18n.T("新建文档"), "new-doc"))
	btn.Style(a.topTabPosition())
	btn.Children(func() {
		ui.Icon(iconPlus).Style(s.FontSize(15), s.TextColor(s.Palette.Text.Alpha(0.68)))
	})
	btn.OnClick(func() {
		a.newDoc("")
	})
	a.contextMenu(btn, func(m *editor.PopupMenu) {
		menuItem(m, iconFilePlus, i18n.T("新建文档")).OnClick(func() { a.newDoc("") })
		if !sp.IsExternal() {
			menuItem(m, iconFolderPlus, i18n.T("新建文件夹")).OnClick(func() { a.newFolder("") })
			menuItem(m, iconWhiteboard, i18n.T("新建白板")).OnClick(func() { a.newWhiteboard("") })
			menuItem(m, iconDatabase, i18n.T("新建数据库")).OnClick(func() { a.newDatabase("") })
		}
	})
}
