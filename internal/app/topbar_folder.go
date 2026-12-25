package app

import (
	"fmt"
	"slices"
	"time"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/uimenu"
	"github.com/Ciao1019/ArcMD/internal/uiscroll"
	"github.com/Ciao1019/ArcMD/internal/vault"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	topFolderMaxInline   = 10
	topFolderChildHeight = float32(24)
	topFolderChildRadius = float32(6)
	topFolderChildMaxW   = float32(148)
	topFolderTreeMaxH    = float32(360)
	topFolderTreeWidth   = float32(256)
)

var topFolderExpandAnim = ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut}

func (a *App) topExpandedFolderPath(sp *space.Space) string {
	if sp == nil || a.topExpandedFolder == nil {
		return ""
	}
	return a.topExpandedFolder[sp.ID]
}

func (a *App) setTopExpandedFolder(spaceID, rel string) {
	if a.topExpandedFolder == nil {
		a.topExpandedFolder = make(map[string]string)
	}
	if a.topExpandedFolder[spaceID] == rel {
		delete(a.topExpandedFolder, spaceID)
	} else if rel == "" {
		delete(a.topExpandedFolder, spaceID)
	} else {
		a.topExpandedFolder[spaceID] = rel
	}
	a.modelChanged()
}

func (a *App) visibleChildren(sp *space.Space, dir *vault.Node) []*vault.Node {
	if dir == nil {
		return nil
	}
	out := make([]*vault.Node, 0, len(dir.Children))
	for _, ch := range dir.Children {
		if a.hidden(sp, ch) {
			continue
		}
		out = append(out, ch)
	}
	return out
}

// topFolderTab renders a top-level folder tab in the top tab bar. Clicking it
// expands its direct children inline inside a smooth horizontal pill group;
// nested subfolders (depth >= 2) and overflow items open in a glass tree popover.
func (a *App) topFolderTab(sp *space.Space, n *vault.Node, limit func() float32) {
	wrap := ui.Row().Key("top-tab:"+n.Path).Style(
		s.Align(s.Center),
		s.NoShrink(true),
	)
	a.bindTopTab(wrap, sp, n.Path, false, limit)
	wrap.Children(func() {
		ui.DynamicOn(func() bool {
			a.watchModel()
			return a.topExpandedFolderPath(sp) == n.Path
		}, func(expanded bool) {
			holdsDoc := a.doc != nil && a.doc.space == sp && under(a.doc.rel, n.Path)
			tip := n.Path
			if holdsDoc {
				tip = a.doc.rel
			}
			if !expanded {
				tab := ui.Row().Key("top-folder-closed:"+n.Path).Style(
					s.Height(topTabHeight),
					s.Padding(0, 10),
					s.Gap(6),
					s.Radius(topTabRadius),
					s.Align(s.Center),
					s.Width(limit),
					s.MinWidth(0),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
				).Focusable().FocusRing(false).Role(ui.RoleTab).Expanded(false).Label(n.Title()).Tooltip(tip)
				if holdsDoc {
					tab.Style(
						s.Background(a.navColor(glass)),
						s.BorderWidth(1),
						s.BorderColor(a.navColor(topTabActiveRim)),
					)
				} else {
					tab.Style(a.navHover())
				}
				tab.OnClick(func() {
					a.setTopExpandedFolder(sp.ID, n.Path)
				})
				a.contextMenu(tab, func(m *editor.PopupMenu) {
					a.nodeMenu(m, sp, n)
				})
				tab.Children(func() {
					folderGlyph(func() spaceLook { return a.paperLook }, false, holdsDoc)
					ui.Text(n.Title()).Style(
						s.FontSize(13),
						s.FontWeight(500),
						s.TextColor(s.Palette.Text),
						s.SingleLine(true),
						s.Shrink(1),
						s.MinWidth(0),
					)
					ui.Icon(iconChevronRight).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
				})
				return
			}

			// Expanded inline capsule: [folder head | child chips ... (+N overflow) (+)]
			children := a.visibleChildren(sp, n)
			shown, overflowCount := selectTopFolderChildren(children, a.doc, sp, topFolderMaxInline)

			group := ui.Row().Key("top-folder-open:"+n.Path).Style(
				s.Height(topTabHeight),
				s.Padding(0, 5),
				s.Gap(2),
				s.Radius(topTabRadius+1),
				s.Align(s.Center),
				s.NoShrink(true),
				s.Background(a.navColor(glass)),
				s.BorderWidth(1),
				s.BorderColor(a.navColor(separator)),
			)
			group.Children(func() {
				head := ui.Row().Key("top-folder-head:"+n.Path).Style(
					s.Height(topFolderChildHeight),
					s.Padding(0, 6),
					s.Gap(6),
					s.Radius(topFolderChildRadius),
					s.Align(s.Center),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					a.navHover(),
				).Focusable().FocusRing(false).Role(ui.RoleTab).Expanded(true).Label(n.Title()).Tooltip(n.Path)
				head.OnClick(func() {
					a.setTopExpandedFolder(sp.ID, n.Path)
				})
				a.contextMenu(head, func(m *editor.PopupMenu) {
					a.nodeMenu(m, sp, n)
				})
				head.Children(func() {
					folderGlyph(func() spaceLook { return a.paperLook }, true, false)
					ui.Text(n.Title()).Style(
						s.FontSize(13),
						s.FontWeight(600),
						s.TextColor(s.Palette.Text),
						s.SingleLine(true),
						s.MaxWidth(140),
					)
					ui.Icon(iconChevronDown).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
				})

				ui.Box().Style(
					s.Width(1),
					s.Height(14),
					s.Margin(0, 2),
					s.Background(a.navColor(separator)),
					s.NoShrink(true),
				)

				strip := ui.Row().Key("top-folder-children:"+n.Path).Style(
					s.Gap(2),
					s.Align(s.Center),
					s.NoShrink(true),
					s.Overflow(s.Clip),
					ui.Animate(&ui.Transition{Animation: topFolderExpandAnim, Opacity: true, Pose: true}),
					styleEnterLeft(),
				)
				strip.Children(func() {
					if len(shown) == 0 {
						ui.Text(i18n.T("空文件夹")).Style(
							s.FontSize(12),
							s.TextColor(s.Palette.TextMuted),
							s.Padding(0, 6),
							s.NoWrap(true),
							s.NoShrink(true),
						)
					} else {
						for _, ch := range shown {
							if ch.Dir {
								a.topSubfolderTreeButton(sp, ch, ch.Title(), false)
							} else {
								a.topInlineChildDoc(sp, ch)
							}
						}
					}
					if overflowCount > 0 {
						a.topSubfolderTreeButton(sp, n, fmt.Sprintf("+%d", overflowCount), true)
					}
					if !sp.IsExternal() {
						addBtn := ui.Box().Key("top-folder-new:"+n.Path).Style(
							s.Width(22),
							s.Height(22),
							s.Radius(topFolderChildRadius),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.NoShrink(true),
							s.Cursor(s.CursorPointer),
							a.navHover(),
						).Focusable().Role(ui.RoleButton).Label(i18n.T("新建文档")).Tooltip(i18n.T("新建文档"))
						addBtn.Children(func() {
							ui.Icon(iconPlus).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted))
						})
						addBtn.OnClick(func() {
							a.newDoc(n.Path)
						})
					}
				})
			})
		})
	})
}

func styleEnterLeft() s.Attr {
	return s.Enter(s.Opacity(0), s.X(-8))
}

func selectTopFolderChildren(children []*vault.Node, activeDoc *document, sp *space.Space, maxInline int) (shown []*vault.Node, overflow int) {
	if len(children) <= maxInline {
		return children, 0
	}
	shown = slices.Clone(children[:maxInline])
	if activeDoc != nil && activeDoc.space == sp {
		inShown := false
		for _, ch := range shown {
			if activeDoc.rel == ch.Path || (ch.Dir && under(activeDoc.rel, ch.Path)) {
				inShown = true
				break
			}
		}
		if !inShown {
			for _, ch := range children[maxInline:] {
				if activeDoc.rel == ch.Path || (ch.Dir && under(activeDoc.rel, ch.Path)) {
					shown[len(shown)-1] = ch
					break
				}
			}
		}
	}
	return shown, len(children) - len(shown)
}

func (a *App) topInlineChildDoc(sp *space.Space, ch *vault.Node) {
	chosen := !a.updates.whatsNewOpen && a.doc != nil && a.doc.space == sp && a.doc.rel == ch.Path
	chip := ui.Row().Key("top-child:"+ch.Path).Style(
		s.Height(topFolderChildHeight),
		s.Padding(0, 7),
		s.Gap(5),
		s.Radius(topFolderChildRadius),
		s.Align(s.Center),
		s.MaxWidth(topFolderChildMaxW),
		s.MinWidth(0),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
	).Focusable().FocusRing(false).Role(ui.RoleTab).AccessSelected(chosen).Label(ch.Title()).Tooltip(ch.Path)
	if chosen {
		chip.Style(
			s.Background(a.navColor(topTabActiveFill)),
			s.BorderWidth(1),
			s.BorderColor(a.navColor(topTabActiveRim)),
		)
	} else {
		chip.Style(a.navHover())
	}
	chip.OnClick(func() {
		a.openIn(sp, ch.Path)
	})
	a.contextMenu(chip, func(m *editor.PopupMenu) {
		a.nodeMenu(m, sp, ch)
	})
	ink := s.Palette.Text.Alpha(0.82)
	if chosen {
		ink = s.Palette.Text
	}
	chip.Children(func() {
		fileIconWithInk(ch.Path, a.iconTitle(sp.ID, ch.Path), 13, a.navColor(docIconInk))
		txt := ui.Text(docName(ch.Title())).Style(
			s.FontSize(12.5),
			s.TextColor(ink),
			s.SingleLine(true),
			s.Shrink(1),
			s.MinWidth(0),
		)
		if chosen {
			txt.Style(s.FontWeight(500))
		}
	})
}

func (a *App) topSubfolderTreeButton(sp *space.Space, dir *vault.Node, label string, isOverflow bool) {
	open := ui.NewSignal(false)
	m := ui.MenuBase(open)
	trig := m.Trigger
	holdsDoc := a.doc != nil && a.doc.space == sp && under(a.doc.rel, dir.Path)

	key := "top-sub:" + dir.Path
	a11y := dir.Title()
	if isOverflow {
		key = "top-overflow:" + dir.Path
		a11y = fmt.Sprintf(i18n.T("展开其余 %s 项"), label[1:])
	}
	trig.Key(key).Style(
		s.Height(topFolderChildHeight),
		s.Padding(0, 7),
		s.Gap(6),
		s.Radius(topFolderChildRadius),
		s.Align(s.Center),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
	).Focusable().FocusRing(false).Role(ui.RoleButton).Label(a11y).Tooltip(dir.Path)
	if holdsDoc && !isOverflow {
		trig.Style(
			s.Background(a.navColor(topTabActiveFill)),
			s.BorderWidth(1),
			s.BorderColor(a.navColor(topTabActiveRim)),
		)
	} else {
		trig.Style(a.navHover())
	}
	trig.Children(func() {
		if !isOverflow {
			folderGlyph(func() spaceLook { return a.paperLook }, open.Get(), holdsDoc, open.Get)
		}
		ui.Text(label).Style(
			s.FontSize(12.5),
			s.FontWeight(500),
			s.TextColor(s.Palette.Text),
			s.SingleLine(true),
			s.MaxWidth(120),
		)
		ui.Icon(iconChevronDown).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
	})

	m.Popup(func(panel ui.Element) {
		pt := ui.Current().Theme()
		pg := a.pageStyle(pt.Dark)
		hi := uimenu.Highlight(pt.Dark)
		editor.StyleGlassMenuPanel(panel, pt, pg, nil)
		panel.Style(s.Width(topFolderTreeWidth))

		expanded := ui.NewSignal(0)
		expandedSet := map[string]bool{}
		if a.doc != nil && a.doc.space == sp && under(a.doc.rel, dir.Path) {
			for cur := dir; cur != nil; {
				found := false
				for _, ch := range cur.Children {
					if ch.Dir && under(a.doc.rel, ch.Path) {
						expandedSet[ch.Path] = true
						cur = ch
						found = true
						break
					}
				}
				if !found {
					break
				}
			}
		}

		toggleDir := func(rel string) {
			if expandedSet[rel] {
				delete(expandedSet, rel)
			} else {
				expandedSet[rel] = true
			}
			expanded.Set(expanded.Peek() + 1)
		}

		scroll := ui.ScrollView().Key("top-subtree-scroll").Style(
			s.MaxHeight(topFolderTreeMaxH),
			s.Width(s.Fill),
		)
		uiscroll.Attach(scroll, uiscroll.Options{Vertical: true})
		scroll.Children(func() {
			ui.DynamicOn(func() int {
				return expanded.Get()*1000 + len(dir.Children)
			}, func(int) {
				children := a.visibleChildren(sp, dir)
				if len(children) == 0 {
					ui.Text(i18n.T("空文件夹")).Style(
						s.FontSize(12.5),
						s.TextColor(pt.TextMuted),
						s.Padding(6, 10),
					)
					return
				}
				a.renderTopSubtreeNodes(sp, children, 0, expandedSet, toggleDir, func() { open.Set(false) }, pt, hi)
			})
		})

		if !sp.IsExternal() {
			ui.Box().Style(s.Height(1), s.Margin(4, 6), s.Background(separator(pt)), s.NoShrink(true))
			newRow := ui.Row().Key("top-subtree-new").Style(
				s.Height(editor.GlassMenuRowHeight),
				s.Padding(0, 10),
				s.Gap(8),
				s.Radius(editor.GlassMenuRowRadius),
				s.Align(s.Center),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(hi.Fill)),
			).Focusable().Role(ui.RoleMenuItem).Label(i18n.T("新建文档"))
			newRow.Children(func() {
				ui.Icon(iconFilePlus).Style(s.FontSize(14), s.TextColor(pt.TextMuted))
				ui.Text(i18n.T("新建文档")).Style(s.FontSize(13), s.TextColor(pt.Text), s.SingleLine(true))
			})
			newRow.OnClick(func() {
				open.Set(false)
				a.newDoc(dir.Path)
			})
		}
	}, ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 6})
}

func (a *App) renderTopSubtreeNodes(
	sp *space.Space,
	nodes []*vault.Node,
	depth int,
	expandedSet map[string]bool,
	toggleDir func(string),
	closeMenu func(),
	t *ui.Theme,
	hi uimenu.HighlightPalette,
) {
	padLeft := float32(10 + depth*14)
	for _, node := range nodes {
		n := node
		if n.Dir {
			isOpen := expandedSet[n.Path]
			holdsDoc := a.doc != nil && a.doc.space == sp && under(a.doc.rel, n.Path)
			row := ui.Row().Key("top-tree-dir:"+n.Path).Style(
				s.Height(editor.GlassMenuRowHeight),
				s.PaddingStart(padLeft),
				s.PaddingEnd(8),
				s.Gap(6),
				s.Radius(editor.GlassMenuRowRadius),
				s.Align(s.Center),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(hi.Fill)),
			).Focusable().Role(ui.RoleMenuItem).Expanded(isOpen).Label(n.Title())
			row.Children(func() {
				chev := iconChevronRight
				if isOpen {
					chev = iconChevronDown
				}
				ui.Icon(chev).Style(s.FontSize(11), s.TextColor(t.TextMuted), s.NoShrink(true))
				folderGlyph(func() spaceLook { return a.look }, isOpen, holdsDoc)
				ui.Text(n.Title()).Style(
					s.FontSize(13),
					s.FontWeight(500),
					s.TextColor(t.Text),
					s.SingleLine(true),
					s.Grow(1),
					s.MinWidth(0),
				)
			})
			row.OnClick(func() {
				toggleDir(n.Path)
			})
			if isOpen {
				children := a.visibleChildren(sp, n)
				if len(children) == 0 {
					ui.Text(i18n.T("空文件夹")).Style(
						s.FontSize(12),
						s.TextColor(t.TextMuted),
						s.PaddingStart(padLeft+20),
						s.PaddingTop(3),
						s.PaddingBottom(3),
					)
				} else {
					a.renderTopSubtreeNodes(sp, children, depth+1, expandedSet, toggleDir, closeMenu, t, hi)
				}
			}
		} else {
			chosen := a.doc != nil && a.doc.space == sp && a.doc.rel == n.Path
			row := ui.Row().Key("top-tree-doc:"+n.Path).Style(
				s.Height(editor.GlassMenuRowHeight),
				s.PaddingStart(padLeft+15),
				s.PaddingEnd(8),
				s.Gap(7),
				s.Radius(editor.GlassMenuRowRadius),
				s.Align(s.Center),
				s.Cursor(s.CursorPointer),
			).Focusable().Role(ui.RoleMenuItem).Label(n.Title())
			if chosen {
				row.Style(s.Background(hi.Fill))
			} else {
				row.Style(s.Hover(s.Background(hi.Fill)))
			}
			row.Children(func() {
				fileIconWithInk(n.Path, a.iconTitle(sp.ID, n.Path), 14, docIconInk(t))
				txt := ui.Text(docName(n.Title())).Style(
					s.FontSize(13),
					s.TextColor(t.Text),
					s.SingleLine(true),
					s.Grow(1),
					s.MinWidth(0),
				)
				if chosen {
					txt.Style(s.FontWeight(500))
					ui.Icon(iconCheck).Style(s.FontSize(13), s.TextColor(t.Text), s.NoShrink(true))
				}
			})
			row.OnClick(func() {
				closeMenu()
				a.openIn(sp, n.Path)
			})
		}
	}
}
