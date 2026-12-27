package dbview

import (
	"fmt"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uimenu"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// View renders the complete database workspace (header, view tabs, toolbar,
// bulk bar, and active view body) inside c.
func View(st *State, opts Options) {
	c := ui.Current()
	if st == nil || st.Store == nil {
		return
	}
	var revision *ui.Signal[uint64]
	var deferRevision bool
	var pendingRevision uint64
	var hasPendingRevision bool
	var cancelDeferTimer func()
	flushPendingRevision := func() {
		deferRevision = false
		if cancelDeferTimer != nil {
			cancelDeferTimer()
			cancelDeferTimer = nil
		}
		if hasPendingRevision {
			next := pendingRevision
			hasPendingRevision = false
			revision.Set(next)
		}
	}
	initial, cancel := st.Store.ObserveRevision(func(next uint64) {
		c.Post(func() {
			if deferRevision {
				pendingRevision = next
				hasPendingRevision = true
				return
			}
			revision.Set(next)
		})
	})
	revision = ui.NewSignal(initial)
	ui.OnCleanup(func() {
		if cancelDeferTimer != nil {
			cancelDeferTimer()
			cancelDeferTimer = nil
		}
		cancel()
	})
	root := ui.Column().Key("db-root").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Background(s.Palette.Background)).Focusable().Role(ui.RoleMain).Ref(&st.RootHandle)
	// When clicking a button or another cell while an inline cell editor is open,
	// pointer-down blurs and commits the edit immediately. Defer the full subtree
	// revision remount until pointer-up finishes so the clicked control is never
	// unmounted mid-click and drops its OnClick handler.
	root.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button == 0 && (st.Editing.Peek() || st.tableIME.hasSession()) {
				deferRevision = true
				if cancelDeferTimer != nil {
					cancelDeferTimer()
				}
				cancelDeferTimer = c.After(300*time.Millisecond, flushPendingRevision)
			}
		case ui.InputPointerUp:
			if deferRevision && (ev.Button == 0 || ev.Canceled) {
				deferRevision = false
				if cancelDeferTimer != nil {
					cancelDeferTimer()
					cancelDeferTimer = nil
				}
				if hasPendingRevision {
					c.Post(flushPendingRevision)
				}
			}
		case ui.InputKeyDown:
			if deferRevision {
				flushPendingRevision()
			}
		}
	})
	if st.focusPending {
		st.focusPending = false
		root.Focus()
	}
	ui.Effect(func() { st.Motion.beginFrame() })

	// Global database undo / redo / escape handling.
	root.OnKey(func(k ui.KeyEvent) bool {
		if c.FocusTakesText() && (!st.TableHandle.Valid() || !st.TableHandle.Focused() || st.isTableIMEComposing()) {
			return false
		}
		switch {
		case k.Mods == ui.Cmd && k.Key == ui.KeyZ:
			performUndo(st, opts)
		case k.Mods == ui.Cmd|ui.Shift && k.Key == ui.KeyZ:
			if !opts.ReadOnly {
				if paths, ok := st.Store.Redo(); ok && opts.OnChanged != nil {
					opts.OnChanged(paths)
				}
			}
		case k.Mods == 0 && k.Key == ui.KeyEscape:
			switch {
			case st.TimelineDragActive:
				st.TimelineDragActive = false
			case st.Editing.Peek() || st.EditPopoverOpen.Peek():
				st.CancelEdit()
				if v := st.ActiveView(); v != nil && v.Type == database.ViewTable {
					st.ReturnFocusToTable()
				}
			case st.FilterOpen.Peek() || st.SortOpen.Peek() || st.GroupOpen.Peek() || st.PropsOpen.Peek() || st.LayoutOpen.Peek() || st.NewViewOpen.Peek() || st.AddPropOpen.Peek() || st.ColorRulesOpen.Peek() || st.TemplatesOpen.Peek() || st.EditPropOpen.Peek() || st.AddingGroup.Peek() || st.CalendarOverflowOpen.Peek():
				st.CloseToolbarPopovers()
			case len(st.SelectedIDs) > 0:
				st.ClearSelection()
			}
		default:
			return false
		}
		return true
	})

	type revKey struct {
		revision uint64
		local    string
	}
	revCurrent := func() revKey {
		return revKey{revision.Get(), st.LocalViewID.Get()}
	}
	var lastHeaderViewID string
	var lastViewID string
	root.Children(func() {
		ui.DynamicOn(func() bool { return c.Theme().Dark }, func(bool) {
			pal := paletteOf(ui.Untrack(func() *ui.Theme { return c.Theme() }))
			if !opts.Embedded {
				ui.DynamicOn(revCurrent, func(rk revKey) {
					st.renderedRevision = rk.revision
					db := st.Store.SchemaSnapshot()
					if db == nil {
						return
					}
					view := st.activeViewFrom(db)
					if view == nil {
						return
					}
					sameView := lastHeaderViewID == view.ID
					lastHeaderViewID = view.ID
					st.rebuildingSameView = sameView
					defer func() { st.rebuildingSameView = false }()
					res := st.Store.Query(view.ID, database.QueryOptions{Now: opts.Now})
					renderDatabaseHeader(st, db, *view, res, opts, pal)
				})
			}
			renderViewToolbar(st, func() { revCurrent() }, opts, pal)
			// Keep Form view mounted across store revisions when staying on the same
			// form view so editing form metadata inputs never resets cursor or IME.
			type stageRevKey struct {
				revision uint64
				local    string
				formView string
			}
			stageCurrent := func() stageRevKey {
				rk := revCurrent()
				if db := st.Store.SchemaSnapshot(); db != nil {
					if view := st.activeViewFrom(db); view != nil && view.Type == database.ViewForm {
						return stageRevKey{local: rk.local, formView: view.ID}
					}
				}
				return stageRevKey{revision: rk.revision, local: rk.local}
			}
			ui.DynamicOn(stageCurrent, func(rk stageRevKey) {
				if rk.formView == "" {
					st.renderedRevision = rk.revision
				}
				db := st.Store.SchemaSnapshot()
				if db == nil {
					return
				}
				view := st.activeViewFrom(db)
				if view == nil {
					return
				}
				sameView := lastViewID == view.ID
				animateStage := lastViewID != "" && !sameView
				lastViewID = view.ID
				st.rebuildingSameView = sameView
				defer func() { st.rebuildingSameView = false }()
				root.Label(db.Title)
				if view.Type != database.ViewBoard && (st.BoardDrag.grab.active || st.BoardDrag.settle.active) {
					st.BoardDrag.reset()
					st.Motion.drag = dbDragPreview{}
					st.Motion.settle = dbDragSettle{}
				}
				query := func(search string) *database.QueryResult {
					return st.Store.Query(view.ID, database.QueryOptions{Search: search, Now: opts.Now})
				}
				type bulkKey struct {
					sel uint64
					q   string
					rev uint64
				}
				ui.DynamicOn(func() bulkKey {
					sel := st.selectionRevision.Get()
					q := st.SearchQuery.Get()
					var rev uint64
					if rk.formView != "" && len(st.SelectedIDs) > 0 {
						rev = revCurrent().revision
					}
					return bulkKey{sel: sel, q: q, rev: rev}
				}, func(k bulkKey) {
					if len(st.SelectedIDs) > 0 && !opts.ReadOnly {
						if curDB := st.Store.SchemaSnapshot(); curDB != nil {
							renderBulkActionBar(st, curDB, query(k.q), opts, pal)
						}
					}
				})
				ui.Box().Style(s.Height(1), s.Background(pal.Border.Alpha(.75)))
				stage := ui.Column().Key("view-stage:"+view.ID).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0))
				if animateStage {
					stage.Style(s.Of(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: dbEaseOut}, Position: true, Size: true, Colors: true, Shadow: true, Opacity: true, Pose: true}), s.Enter(s.Y(5), s.Opacity(0.78))))
				}
				stage.Children(func() {
					if rk.formView != "" {
						ui.Effect(func() {
							r := revCurrent()
							st.renderedRevision = r.revision
							if curDB := st.Store.SchemaSnapshot(); curDB != nil {
								root.Label(curDB.Title)
							}
						})
						formViewLive(st, func() { revCurrent() }, opts, pal)
						return
					}
					ui.DynamicOn(st.SearchQuery.Get, func(search string) {
						res := query(search)
						if spec, ok := ViewSpecFor(view.Type); ok && spec.Render != nil {
							spec.Render(st, *view, db, res, opts, pal)
						} else {
							renderPlannedViewPlaceholder(st, *view, db, pal)
						}
					})
				})
			})
		})
	})

	// Paint lifted floating drag previews and smooth spring drop settles on top.
	frame := ui.NewSignal(0)
	loop := ui.OnFrame(func(ui.Frame) bool {
		st.Motion.now = c.Now()
		frame.Set(frame.Peek() + 1)
		return st.Motion.drag.active || st.Motion.settle.active || st.BoardDrag.grab.active || st.BoardDrag.settle.active
	})
	loop.Stop()
	st.Motion.loop = loop
	ui.OnCleanup(func() {
		if st.Motion.loop == loop {
			st.Motion.loop = nil
		}
	})
	ui.Dynamic(func() {
		frame.Get()
		st.BoardDrag.finishBoardFrame(st)
		st.Motion.finishFrame(paletteOf(c.Theme()))
	})
}

func renderDatabaseHeader(st *State, db *database.Database, view database.ViewConfig, res *database.QueryResult, opts Options, pal Palette) {
	pad, gap, titleFS := styleAttrPadding(14, 22, 6, 22), float32(10), float32(19)
	if opts.Compact {
		pad, gap, titleFS = s.Padding(10, 14, 4, 14), 8, 16.5
	}
	ui.Row().Key("db-header").Style(pad, s.Gap(gap), s.Align(s.Center)).Children(func() {
		if db.Icon != "" {
			ui.Text(db.Icon).Style(s.FontSize(22), s.NoWrap(true))
		} else {
			ui.Box().Style(s.Width(30), s.Height(30)).Style(s.Radius(8), s.Background(pal.AccentSoft), s.BorderWidth(1), s.BorderColor(pal.Accent.Alpha(0.18)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				ui.Icon(iconDatabase).Style(s.FontSize(15), s.TextColor(pal.Accent))
			})
		}

		ui.Show(func() bool { return st.EditingTitle.Get() && !opts.ReadOnly }, func() {
			cancel := func() {
				st.EditingTitle.Set(false)
			}
			commit := func() {
				st.EditingTitle.Set(false)
				next := strings.TrimSpace(st.TitleDraft)
				if next == "" || next == db.Title {
					return
				}
				if opts.OnRenameTitle != nil {
					_ = opts.OnRenameTitle(next)
					return
				}
				if err := st.Store.SetTitle(next); err == nil && opts.OnChanged != nil {
					opts.OnChanged(nil)
				}
			}
			in := uimenu.InlineInput(&st.TitleDraft, commit, cancel, nil)
			in.
				Style(s.FontSize(titleFS), s.FontWeight(700), s.TextColor(pal.Text), s.Grow(1), s.MinWidth(120), s.Height(34), s.Padding(2, 8), s.Radius(7), s.Background(pal.Surface), s.BorderWidth(1), s.BorderColor(pal.Accent)).Label(i18n.T("数据库名称"))
			if st.TitleFocusPending {
				in.Focus()
				st.TitleFocusPending = false
			}
		}, func() {
			titleEl := ui.Row().Key("db-title").Style(s.Padding(2, 6), s.Radius(7), s.Cursor(s.CursorPointer), s.Align(s.Center), s.Gap(8), s.Shrink(1), s.MinWidth(0), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}))
			if !opts.ReadOnly {
				titleEl.Style(s.Hover(s.Background(pal.RowHover)))
			}
			titleEl.Children(func() {
				ui.Text(db.Title).Style(s.FontSize(titleFS), s.FontWeight(700), s.TextColor(pal.Text), s.SingleLine(true))
			})
			titleEl.OnClick(func() {
				if !opts.ReadOnly {
					st.EditingTitle.Set(true)
					st.TitleDraft = db.Title
					st.TitleFocusPending = true
				}
			})
		})

		if opts.HideViewTabs && !opts.Compact {
			viewName := strings.TrimSpace(view.Name)
			if viewName == "" {
				viewName = viewTypeLabel(view.Type)
			}
			ui.Text("/").Style(s.FontSize(13), s.TextColor(pal.TextMuted.Alpha(0.55)), s.NoWrap(true), s.NoShrink(true))
			ui.Row().Key("db-active-view").Style(s.Height(24), s.Padding(0, 8), s.Radius(6), s.Gap(5), s.Background(pal.Surface), s.BorderWidth(1), s.BorderColor(pal.Border.Alpha(0.7)), s.Align(s.Center), s.Shrink(1), s.MinWidth(0)).Children(func() {
				ui.Icon(ViewIcon(view.Type)).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.NoShrink(true))
				ui.Text(viewName).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(pal.TextMuted), s.SingleLine(true))
			})
		}

		if !opts.Compact {
			ui.Box().Style(s.Height(22), s.Padding(0, 8), s.Radius(999), s.Background(pal.Surface), s.BorderWidth(1), s.BorderColor(pal.Border.Alpha(0.75)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				ui.Textf(i18n.T("共 %d 条"), res.TotalCount).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(pal.TextMuted), s.NoWrap(true))
			})
		}
		ui.Spacer()

		renderHeaderRightActions(st, db, view, opts, pal)
	})
}

func styleAttrPadding(top, right, bottom, left float32) s.Attr {
	return s.Padding(top, right, bottom, left)
}

func renderHeaderRightActions(st *State, db *database.Database, view database.ViewConfig, opts Options, pal Palette) {
	ui.Row().Key("db-right-acts").Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {

		ui.Show(st.SearchOpen, func() {
			wrap := ui.Box().Key("db-search-wrap")
			searchTrans := ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: dbEaseOut}, ExitDuration: 120 * time.Millisecond, Position: true, Size: true, Colors: true, Shadow: true, Opacity: true, Pose: true})
			if st.rebuildingSameView {
				wrap.Style(s.Of(searchTrans, s.Exit(s.X(8), s.Collapse(true), s.Opacity(0))))
			} else {
				wrap.Style(s.Of(searchTrans, s.Enter(s.X(10), s.Collapse(true), s.Opacity(0)), s.Exit(s.X(8), s.Collapse(true), s.Opacity(0))))
			}
			wrap.Children(func() {
				sw, sh := float32(172), float32(28)
				if opts.Compact {
					sw, sh = 136, 34
				}
				sf := ui.SearchField(st.SearchQuery)
				sf.
					Placeholder(i18n.T("搜索记录…")).Key("db-search").
					Label(i18n.T("搜索记录")).Style(s.Width(sw), s.Height(sh))
				if st.searchFocusPending {
					sf.Focus()
					if st.Store == nil || st.Store.Revision() == st.renderedRevision {
						st.searchFocusPending = false
					}
				}
				sf.OnShortcut(0, ui.KeyEscape, func() {
					st.SearchQuery.Set("")
					st.SearchOpen.Set(false)
				})
			})
		})
		srBtn := toolbarIconBtnLive("tb-search", iconSearch, i18n.T("搜索"), false, func() bool { return st.SearchOpen.Get() || st.SearchQuery.Get() != "" }, pal)
		if opts.Compact {
			srBtn.Style(s.Width(34), s.Height(34), s.Radius(9))
		}
		srBtn.OnClick(func() {
			st.SearchOpen.Set(!st.SearchOpen.Peek())
			if st.SearchOpen.Peek() {
				st.searchFocusPending = true
			} else {
				st.SearchQuery.Set("")
			}
		})

		if !opts.ReadOnly {
			renderUnifiedNewButton(st, db, view, opts, pal)
		}
	})
}

func renderUnifiedNewButton(st *State, db *database.Database, view database.ViewConfig, opts Options, pal Palette) {
	btnH, rad := float32(29), float32(8)
	if opts.Compact {
		btnH, rad = 34, 9
	}
	split := ui.Row().Key("db-new-split").Style(s.Height(btnH), s.Radius(rad), s.Align(s.Center), s.NoShrink(true), s.Background(pal.Accent), s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: pal.Accent.Alpha(0.28)}), s.Overflow(s.Clip))
	split.Children(func() {
		newBtn := ui.Row().Key("db-new-rec").Style(s.Height(btnH), s.Padding(0, 11), s.Gap(4), s.Align(s.Center), s.Cursor(s.CursorPointer), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true})).Focusable().Role(ui.RoleButton).Label("+ " + i18n.T("新建"))

		newBtn.Style(s.Hover(s.Background(pal.AccentText.Alpha(0.12))))
		applyPressSpring(newBtn, false)
		newBtn.Children(func() {
			ui.Text("+ "+i18n.T("新建")).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(pal.AccentText), s.NoWrap(true))
		})
		newBtn.OnClick(func() {
			prop, day := calendarNewDate(st, db, view, opts)
			createRecordWithDefaults(st, db, prop, day, opts)
		})

		ui.Box().Style(s.Width(1), s.Height(15), s.Background(pal.AccentText.Alpha(0.24)), s.NoShrink(true))

		tplBtn := ui.Box().Key("db-tpl-menu").Style(s.Width(25), s.Height(btnH)).Style(s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true})).Focusable().
			Role(ui.RoleButton).Label(i18n.T("模板菜单")).Tooltip(i18n.T("记录模板"))

		tplBtn.Style(s.Dynamic(func() s.Attr {
			if st.TemplatesOpen.Get() {
				return s.Background(pal.AccentText.Alpha(0.16))
			}
			return s.Hover(s.Background(pal.AccentText.Alpha(0.16)))
		}))
		applyPressSpring(tplBtn, false)
		tplBtn.Children(func() {
			ui.Icon(iconChevronDown).Style(s.FontSize(12), s.TextColor(pal.AccentText))
		})
		tplBtn.OnClick(func() {
			open := !st.TemplatesOpen.Peek()
			st.CloseToolbarPopovers()
			st.TemplatesOpen.Set(open)
			st.EditingTemplateID.Set("")
		})
		templatesPopover(tplBtn, st, db, view, opts, pal)
	})
}

func renderViewToolbar(st *State, trackRev func(), opts Options, pal Palette) {
	padTop := float32(2)
	if opts.Embedded {
		padTop = 6
	}
	type toolbarRevKey struct {
		revision uint64
		local    string
	}
	tbRev := func() toolbarRevKey {
		trackRev()
		return toolbarRevKey{st.Store.Revision(), st.LocalViewID.Get()}
	}
	var toolbar ui.Element
	if opts.Compact {
		toolbar = ui.ScrollView().Key("db-toolbar").Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Padding(padTop, 14, 8, 14), s.Gap(6), s.Align(s.Center), s.NoShrink(true))
	} else {
		toolbar = ui.Row().Key("db-toolbar").Style(s.Wrap(true), s.Padding(padTop, 22, 8, 22), s.Gap(8), s.Align(s.Center))
	}
	var lastEmbedViewID string
	toolbar.Children(func() {
		// Left: View Tabs (hidden in full-page workspace where views live in the left sidebar tree).
		if !opts.HideViewTabs {
			ui.DynamicOn(tbRev, func(toolbarRevKey) {
				db := st.Store.SchemaSnapshot()
				if db == nil {
					return
				}
				view := st.activeViewFrom(db)
				if view == nil {
					return
				}
				tabsScroll := ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(160), s.Padding(2, 2), s.Align(s.Center)).Key("view-tabs").TrackScroll(st.TabScroll).Scrollbars(false)
				tabsScroll.Children(func() {
					ui.Row().Style(s.Gap(3), s.Align(s.Center)).Children(func() {
						for _, v := range db.Views {
							vc := v
							active := vc.ID == view.ID
							ui.DynamicOn(func() bool { return st.RenameViewID.Get() == vc.ID }, func(renaming bool) {
								if renaming {

									in := uimenu.InlineInput(&st.RenameViewText, func() {
										next := strings.TrimSpace(st.RenameViewText)
										st.RenameViewID.Set("")
										if next != "" && next != vc.Name {
											updated := vc.Clone()
											updated.Name = next
											saveViewAndNotify(st, updated, opts)
										}
									}, func() { st.RenameViewID.Set("") }, nil)
									in.Style(s.Width(120)).Style(s.Height(28)).Style(s.Padding(2, 8)).Style(s.Radius(6)).
										Style(s.Background(pal.Surface)).Style(s.BorderWidth(1), s.BorderColor(pal.Accent)).Style(s.TextColor(pal.Text)).AutoFocus().Label(i18n.T("视图名称"))
									st.RenameViewPending = false
									return
								}

								tab := ui.Row().Key("vtab:"+vc.ID).Style(s.Height(29), s.Padding(0, 10), s.Radius(8), s.Gap(6), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Background(s.Transparent), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true})).Focusable().
									Role(ui.RoleTab).AccessSelected(active).Label(vc.Name)

								if !active {
									tab.Style(s.Hover(s.Background(pal.RowHover)))
								}
								applyPressSpring(tab, false)
								tab.Children(func() {
									if active {
										ui.Box().Key("vtab-pill").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.Radius(8), s.Background(pal.AccentSoft), s.BorderWidth(1), s.BorderColor(pal.Accent.Alpha(0.18)), s.ZIndex(0), ui.Animate(&ui.Transition{Animation: dbSpringSnappy, Position: true, Size: true, Colors: true, Shadow: true, Match: viewTabPillMatch{}})).IgnoreInput(true)

									}
									ink := pal.TextMuted
									if active {
										ink = pal.Accent
									}
									ui.Icon(ViewIcon(vc.Type)).Style(s.FontSize(13), s.TextColor(ink), s.ZIndex(1))
									lbl := ui.Text(vc.Name).Style(s.FontSize(12.5), s.SingleLine(true), s.ZIndex(1))
									if active {
										lbl.Style(s.FontWeight(s.Weight(600))).Style(s.TextColor(pal.Accent))
									} else {
										lbl.Style(s.TextColor(pal.TextMuted))
									}
								})
								tab.OnClick(func() {
									st.SetActiveView(vc.ID)
									if !st.LocalView && opts.OnChanged != nil {
										opts.OnChanged(nil)
									}
								})
								isPrimary := db.IsPrimaryView(vc.ID)
								uimenu.Context(tab, func(m *ui.Menu) {
									if !opts.ReadOnly {
										dbMenuItem(m, iconViewForm, i18n.T("重命名视图…")).OnClick(func() {
											st.RenameViewID.Set(vc.ID)
											st.RenameViewText = vc.Name
											st.RenameViewPending = true
										})
										dbMenuItem(m, iconLayers, i18n.T("复制视图")).OnClick(func() {
											if _, err := st.Store.DuplicateView(vc.ID); err == nil && opts.OnChanged != nil {
												opts.OnChanged(nil)
											}
										})
										dbSubmenuItem(m, iconPanelRight, i18n.T("默认打开方式"), func(sub *ui.Menu) {
											curMode := vc.OpenMode
											if curMode == "" {
												curMode = OpenSidePeek
											}
											for _, om := range []struct {
												id, label string
												icon      *ui.SVG
											}{
												{OpenSidePeek, i18n.T("侧边预览"), iconPanelRight},
												{OpenCenterPeek, i18n.T("居中弹窗"), iconLayout},
												{OpenFullPage, i18n.T("整页打开"), iconFileDoc},
											} {
												mode := om
												dbMenuItem(sub, mode.icon, mode.label).Checked(curMode == mode.id).OnClick(func() {
													updated := vc.Clone()
													updated.OpenMode = mode.id
													saveViewAndNotify(st, updated, opts)
												})
											}
										})
										if len(db.Views) > 1 && !isPrimary {
											m.Separator()
											dbDangerMenuItem(m, iconTrash, i18n.T("删除视图")).OnClick(func() {
												if err := st.Store.DeleteView(vc.ID); err == nil && opts.OnChanged != nil {
													opts.OnChanged(nil)
												}
											})
										}
									}
								})
							})
						}

						if !opts.ReadOnly {
							addViewBtn := ui.Box().Key("add-view-btn").Style(s.Width(28), s.Height(28)).Style(s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label(i18n.T("新建视图")).Tooltip(i18n.T("新建视图"))
							addViewBtn.Style(s.Dynamic(func() s.Attr {
								if st.NewViewOpen.Get() {
									return s.Background(pal.RowHover)
								}
								return s.Hover(s.Background(pal.RowHover))
							}))
							addViewBtn.Children(func() {
								ui.Icon(iconPlus).Style(s.FontSize(14), s.TextColor(pal.TextMuted))
							})
							addViewBtn.OnClick(func() {
								open := !st.NewViewOpen.Peek()
								st.CloseToolbarPopovers()
								st.NewViewOpen.Set(open)
								st.NewViewName = ""
								st.NewViewType = database.ViewTimeline
							})
							newViewPopover(addViewBtn, st, db, opts, pal)
						}
					})
				})
			})
		}

		// Toolbar Actions: Undo/Redo, Filter, Sort, Group, Properties, Layout, Search, New Record.
		actionsRow := ui.Row().Key("tb-actions").Style(s.Gap(4), s.Align(s.Center))
		if opts.Compact {
			actionsRow.Style(s.NoShrink(true), s.Gap(6))
		} else if opts.HideViewTabs {
			actionsRow.Style(s.Wrap(true)).Style(s.Grow(1)).Style(s.MinWidth(0))
		} else {
			actionsRow.Style(s.NoShrink(true))
		}
		compactPill := func(el ui.Element) ui.Element {
			if opts.Compact {
				el.Style(s.Height(34), s.Padding(0, 11), s.Radius(9))
			}
			return el
		}
		compactIcon := func(el ui.Element) ui.Element {
			if opts.Compact {
				el.Style(s.Width(34), s.Height(34), s.Radius(9))
			}
			return el
		}
		actionsRow.Children(func() {
			if !opts.ReadOnly {
				ui.DynamicOn(tbRev, func(toolbarRevKey) {
					undoBtn := compactIcon(toolbarIconBtn("undo", iconUndo, i18n.T("撤销"), !st.Store.History().CanUndo(), false, pal))
					undoBtn.OnClick(func() {
						performUndo(st, opts)
					})
					redoBtn := compactIcon(toolbarIconBtn("redo", iconRedo, i18n.T("重做"), !st.Store.History().CanRedo(), false, pal))
					redoBtn.OnClick(func() {
						if paths, ok := st.Store.Redo(); ok && opts.OnChanged != nil {
							opts.OnChanged(paths)
						}
					})
					ui.Box().Style(s.Width(1), s.Height(14), s.Margin(0, 4), s.Background(pal.Border), s.NoShrink(true))
				})
			}

			// Keep the filter anchor and popover mounted across store revisions so
			// typing or IME composition inside filter value inputs never drops focus.
			filterCount := func() int {
				trackRev()
				v := st.ActiveView()
				if v == nil || v.Filter == nil {
					return 0
				}
				return len(v.Filter.Rules) + len(v.Filter.Groups)
			}
			fLabel := func() string {
				if n := filterCount(); n > 0 {
					return fmt.Sprintf("%s (%d)", i18n.T("筛选"), n)
				}
				return i18n.T("筛选")
			}
			fBtn := compactPill(toolbarPillBtnLive("tb-filter", iconFilter, fLabel, func() bool { return filterCount() > 0 || st.FilterOpen.Get() }, pal))
			fBtn.OnClick(func() {
				open := !st.FilterOpen.Peek()
				st.CloseToolbarPopovers()
				st.FilterOpen.Set(open)
			})
			filterPopover(fBtn, st, trackRev, opts, pal)

			ui.DynamicOn(tbRev, func(rk toolbarRevKey) {
				db := st.Store.SchemaSnapshot()
				if db == nil {
					return
				}
				viewPtr := st.activeViewFrom(db)
				if viewPtr == nil {
					return
				}
				view := *viewPtr

				sLabel := i18n.T("排序")
				if len(view.Sorts) > 0 {
					sLabel = fmt.Sprintf("%s (%d)", sLabel, len(view.Sorts))
				}
				sBtn := compactPill(toolbarPillBtnLive("tb-sort", iconSort, sLabel, func() bool { return len(view.Sorts) > 0 || st.SortOpen.Get() }, pal))
				sBtn.OnClick(func() {
					open := !st.SortOpen.Peek()
					st.CloseToolbarPopovers()
					st.SortOpen.Set(open)
				})
				sortPopover(sBtn, st, view, db, opts, pal)

				hasGroup := view.Group != nil && view.Group.PropertyID != ""
				if hasGroup {
					gLabel := i18n.T("分组")
					if gp, idx := db.PropertyByID(view.Group.PropertyID); idx >= 0 {
						gLabel = i18n.T("分组") + " · " + gp.Name
					}
					pillH, pillRad, clearW := float32(27), float32(7), float32(24)
					if opts.Compact {
						pillH, pillRad, clearW = 34, 9, 28
					}
					gWrap := ui.Row().Key("tb-group-wrap").Style(
						s.Height(pillH), s.Radius(pillRad), s.NoShrink(true), s.Align(s.Center),
						s.Background(pal.AccentSoft), s.BorderWidth(1), s.BorderColor(pal.Accent.Alpha(0.20)), s.Overflow(s.Clip),
					)
					gWrap.Children(func() {
						gMain := ui.Row().Key("tb-group").Style(
							s.Height(s.Fill), s.Padding(0, 8, 0, 9), s.Gap(5), s.Align(s.Center),
							s.Cursor(s.CursorPointer), s.TextColor(pal.Accent),
							ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}),
						).Focusable().Role(ui.RoleButton).Label(gLabel)
						gMain.Style(s.Hover(s.Background(pal.Accent.Alpha(0.10))))
						applyPressSpring(gMain, false)
						gMain.Children(func() {
							ui.Icon(iconGroup).Style(s.FontSize(13))
							ui.Text(gLabel).Style(s.FontSize(12.5), s.NoWrap(true))
						})
						gMain.OnClick(func() {
							open := !st.GroupOpen.Peek()
							st.CloseToolbarPopovers()
							st.GroupOpen.Set(open)
						})

						ui.Box().Style(s.Width(1), s.Height(13), s.Background(pal.Accent.Alpha(0.22)), s.NoShrink(true))

						gClear := ui.Box().Key("tb-group-clear").Style(
							s.Width(clearW), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center),
							s.Cursor(s.CursorPointer), s.TextColor(pal.Accent),
							ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}),
						).Focusable().Role(ui.RoleButton).Label(i18n.T("取消分组")).Tooltip(i18n.T("取消分组"))
						gClear.Style(s.Hover(s.Background(pal.Accent.Alpha(0.14))))
						applyPressSpring(gClear, false)
						gClear.Children(func() {
							ui.Icon(iconX).Style(s.FontSize(11.5))
						})
						gClear.OnClick(func() {
							vc := view.Clone()
							vc.Group = nil
							st.GroupOpen.Set(false)
							saveViewAndNotify(st, vc, opts)
							if vc.Type == database.ViewTable && st.FocusRow >= 0 {
								st.ReturnFocusToTable()
							}
						})
					})
					groupPopover(gWrap, st, view, db, opts, pal)
				} else {
					gBtn := compactPill(toolbarPillBtnLive("tb-group", iconGroup, i18n.T("分组"), func() bool { return st.GroupOpen.Get() }, pal))
					gBtn.OnClick(func() {
						open := !st.GroupOpen.Peek()
						st.CloseToolbarPopovers()
						st.GroupOpen.Set(open)
					})
					groupPopover(gBtn, st, view, db, opts, pal)
				}

				pBtn := compactPill(toolbarPillBtnLive("tb-props", iconSliders, i18n.T("属性"), func() bool { return st.PropsOpen.Get() || st.EditPropOpen.Get() }, pal))
				pBtn.OnClick(func() {
					open := !st.PropsOpen.Peek()
					st.CloseToolbarPopovers()
					st.PropsOpen.Set(open)
				})
				propertiesPopover(pBtn, st, view, db, opts, pal)
				ui.DynamicOn(st.ConfigPropID.Get, func(id string) {
					if id != "" {
						if ep, pIdx := db.PropertyByID(id); pIdx >= 0 {
							propertyConfigPopover(pBtn, st, db, *ep, opts, pal)
						} else {
							st.EditPropOpen.Set(false)
						}
					}
				})
			})

			// Keep the color rules anchor and popover mounted across store revisions so
			// typing or IME composition inside condition value inputs never drops focus.
			hasColorRules := func() bool {
				trackRev()
				v := st.ActiveView()
				return v != nil && len(v.Colors) > 0
			}
			cBtn := compactIcon(toolbarIconBtnLive("tb-colors", iconPalette, i18n.T("条件着色"), false, func() bool { return st.ColorRulesOpen.Get() || hasColorRules() }, pal))
			cBtn.OnClick(func() {
				open := !st.ColorRulesOpen.Peek()
				st.CloseToolbarPopovers()
				st.ColorRulesOpen.Set(open)
			})
			colorRulesPopover(cBtn, st, trackRev, opts, pal)

			ui.DynamicOn(tbRev, func(rk toolbarRevKey) {
				db := st.Store.SchemaSnapshot()
				if db == nil {
					return
				}
				viewPtr := st.activeViewFrom(db)
				if viewPtr == nil {
					return
				}
				view := *viewPtr

				lBtn := compactPill(toolbarPillBtnLive("tb-layout", iconLayout, i18n.T("布局"), st.LayoutOpen.Get, pal))
				lBtn.OnClick(func() {
					open := !st.LayoutOpen.Peek()
					st.CloseToolbarPopovers()
					st.LayoutOpen.Set(open)
				})
				layoutPopover(lBtn, st, view, db, opts, pal)

				if opts.Embedded {
					if opts.HideViewTabs {
						ui.Spacer()
					}
					st.renderedRevision = rk.revision
					sameView := lastEmbedViewID == view.ID
					lastEmbedViewID = view.ID
					st.rebuildingSameView = sameView
					defer func() { st.rebuildingSameView = false }()
					renderHeaderRightActions(st, db, view, opts, pal)
				}
			})
		})
	})
}

func renderBulkActionBar(st *State, db *database.Database, res *database.QueryResult, opts Options, pal Palette) {
	selected := st.SelectedRecords(res.Rows)
	if len(selected) == 0 {
		return
	}
	bar := ui.Row().Key("bulk-bar").Style(s.Margin(0, 22, 8, 22), s.Padding(6, 12), s.Radius(10), s.Background(pal.AccentSoft), s.BorderWidth(1), s.BorderColor(pal.Accent.Alpha(0.24)), s.Gap(10), s.Align(s.Center))
	bulkTrans := ui.Animate(&ui.Transition{Animation: dbSpringSnappy, Colors: true, ExitDuration: 120 * time.Millisecond, Opacity: true, Pose: true})
	if st.rebuildingSameView {
		bar.Style(s.Of(bulkTrans, s.Exit(s.Y(-4), s.Scale(0.98), s.Opacity(0))))
	} else {
		bar.Style(s.Of(bulkTrans, s.Enter(s.Y(-6), s.Scale(0.98), s.Opacity(0.75)), s.Exit(s.Y(-4), s.Scale(0.98), s.Opacity(0))))
	}
	bar.Children(func() {
		ui.Textf(i18n.T("已选择 %d 项"), len(selected)).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(pal.Accent))

		// Offer quick batch status/select edit if available.
		for _, p := range db.Properties {
			if (p.Type == database.PropStatus || p.Type == database.PropSelect) && len(p.Options) > 0 {
				prop := p
				btn := ui.Button(i18n.T("设置")+prop.Name).Key("bulk-set-"+prop.ID).Style(s.Height(24), s.Padding(0, 8))
				btn.PopoverMenuButton(func(m *ui.Menu) {
					for _, opt := range prop.Options {
						optName := opt.Name
						m.Item(optName).OnClick(func() {
							edits := make([]database.CellEdit, 0, len(selected))
							for _, r := range selected {
								edits = append(edits, database.CellEdit{
									RecordID: r.ID,
									PropID:   prop.ID,
									Value:    database.TextValue(optName),
								})
							}
							if affected, err := st.Store.SetCellsBatch(edits); err == nil && opts.OnChanged != nil {
								opts.OnChanged(affected)
							}
						})
					}
				}, dbGlassMenuBtnOptions())
				break
			}
		}

		ui.Spacer()

		ui.Button(i18n.T("移到废纸篓")).Key("bulk-trash").Style(s.Height(24), s.Padding(0, 10), s.TextColor(pal.Danger)).OnClick(func() {
			ids := make([]string, 0, len(selected))
			for _, r := range selected {
				ids = append(ids, r.ID)
			}
			trashPaths := st.Store.DeleteRecords(ids)
			st.ClearSelection()
			if len(trashPaths) > 0 && opts.OnTrashRecords != nil {
				opts.OnTrashRecords(trashPaths)
			}
			if opts.OnChanged != nil {
				opts.OnChanged(nil)
			}
		})
		ui.Button(i18n.T("取消选择")).Key("bulk-clear").Style(s.Height(24), s.Padding(0, 8)).OnClick(func() {
			st.ClearSelection()
		})
	})
}

func renderPlannedViewPlaceholder(st *State, view database.ViewConfig, db *database.Database, pal Palette) {
	ui.Column().Key("view-placeholder").Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(12), s.Padding(32)).Children(func() {
		ui.Box().Style(s.Width(44), s.Height(44)).Style(s.Radius(11), s.Background(pal.Surface), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Icon(ViewIcon(view.Type)).Style(s.FontSize(22), s.TextColor(pal.Accent))
		})
		ui.Text(viewTypeLabel(view.Type)).Style(s.FontSize(17), s.FontWeight(600), s.TextColor(pal.Text))
		ui.Textf(i18n.T("「%s」视图将在后续阶段实现，可先切换到表格视图浏览与编辑全部数据。"), viewTypeLabel(view.Type)).
			Style(s.FontSize(13), s.TextColor(pal.TextMuted), s.MaxWidth(420), s.TextAlign(s.Center))
		for _, v := range db.Views {
			if v.Type == database.ViewTable {
				tableID := v.ID
				ui.PrimaryButton(i18n.T("切回表格视图")).Key("back-to-table").Style(s.Height(30), s.Padding(0, 14)).OnClick(func() {
					st.SetActiveView(tableID)
				})
				break
			}
		}
	})
}

func toolbarPillBtn(key string, icon *ui.SVG, label string, active bool, pal Palette) ui.Element {
	return toolbarPillBtnLive(key, icon, label, func() bool { return active }, pal)
}

func toolbarPillBtnLive[V ui.StringValue](key string, icon *ui.SVG, label V, activeFn func() bool, pal Palette) ui.Element {
	btn := ui.Row().Key(key).Style(s.Height(27), s.Padding(0, 9), s.Radius(7), s.Gap(5), s.NoShrink(true), s.Align(s.Center), s.Cursor(s.CursorPointer), s.BorderWidth(1), s.BorderColor(s.Transparent), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true})).Focusable().
		Role(ui.RoleButton).Label(label)
	hov := hoverState(btn)
	btn.Style(s.Dynamic(func() s.Attr {
		if activeFn() {
			return s.Of(s.Background(pal.AccentSoft), s.BorderWidth(1), s.BorderColor(pal.Accent.Alpha(0.20)))
		}
		if hov.Get() {
			return s.Background(pal.RowHover)
		}
		return s.Of(s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(s.Transparent))
	}))
	applyPressSpring(btn, false)
	ink := func() s.Color {
		if activeFn() {
			return pal.Accent
		}
		if hov.Get() {
			return pal.Text
		}
		return pal.TextMuted
	}
	btn.Style(s.TextColor(ink)).Children(func() {
		ui.Icon(icon).Style(s.FontSize(13))
		ui.Text(label).Style(s.FontSize(12.5), s.NoWrap(true))
	})
	return btn
}

func toolbarIconBtn(key string, icon *ui.SVG, label string, disabled, active bool, pal Palette) ui.Element {
	return toolbarIconBtnLive(key, icon, label, disabled, func() bool { return active }, pal)
}

func toolbarIconBtnLive(key string, icon *ui.SVG, label string, disabled bool, activeFn func() bool, pal Palette) ui.Element {
	btn := ui.Box().Key(key).Style(s.Width(27), s.Height(27)).Style(s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(1), s.BorderColor(s.Transparent), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true})).Focusable().Role(ui.RoleButton).Label(label).Tooltip(label).Disabled(disabled)
	hov := hoverState(btn)
	if !disabled {
		btn.Style(s.Cursor(s.CursorPointer))
	}
	btn.Style(s.Dynamic(func() s.Attr {
		if disabled {
			return s.Of()
		}
		if activeFn() {
			return s.Of(s.Background(pal.AccentSoft), s.BorderWidth(1), s.BorderColor(pal.Accent.Alpha(0.20)))
		}
		if hov.Get() {
			return s.Background(pal.RowHover)
		}
		return s.Of(s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(s.Transparent))
	}))
	ink := func() s.Color {
		if disabled {
			return pal.TextMuted.Alpha(0.32)
		}
		if activeFn() {
			return pal.Accent
		}
		if hov.Get() {
			return pal.Text
		}
		return pal.TextMuted
	}
	applyPressSpring(btn, disabled)
	btn.Style(s.TextColor(ink)).Children(func() {
		ui.Icon(icon).Style(s.FontSize(13.5))
	})
	return btn
}

func createRecordWithDefaults(st *State, db *database.Database, groupProp string, groupVal database.Value, opts Options) {
	var initial map[string]database.Value
	if groupProp != "" && !groupVal.IsEmpty() {
		initial = map[string]database.Value{groupProp: groupVal}
	}
	createRecordWithInitial(st, db, initial, opts)
}

func createRecordWithInitial(st *State, db *database.Database, initial map[string]database.Value, opts Options) {
	if st == nil || st.Store == nil || opts.ReadOnly {
		return
	}
	rec, err := st.Store.CreateRecord(i18n.T("未命名记录"), initial, "")
	if err != nil {
		if opts.OnNotify != nil {
			opts.OnNotify(err.Error())
		}
		return
	}
	st.Motion.TrackCreated(rec.ID)
	st.PendingFocusRecordID = rec.ID
	if opts.OnAfterCreate != nil {
		opts.OnAfterCreate(rec)
	}
	if opts.OnChanged != nil {
		var affected []string
		if rec.Path != "" {
			affected = []string{rec.Path}
		}
		opts.OnChanged(affected)
	}
	if tp := db.TitleProperty(); tp != nil {
		st.StartEditCell(rec.ID, tp.ID, rec.Title)
		st.EditSelectAll = true
	}
}

func performUndo(st *State, opts Options) {
	if st == nil || st.Store == nil || opts.ReadOnly {
		return
	}
	if paths, ok := st.Store.Undo(); ok {
		if opts.OnChanged != nil {
			opts.OnChanged(paths)
		}
		return
	}
	if msg := st.Store.UndoBlockedMessage(); msg != "" && opts.OnNotify != nil {
		opts.OnNotify(msg)
	}
}

func trashSingleRecord(st *State, rec *database.Record, opts Options) {
	if st == nil || rec == nil || opts.ReadOnly {
		return
	}
	bp, err := st.Store.DeleteRecord(rec.ID)
	if err != nil {
		if opts.OnNotify != nil {
			opts.OnNotify(err.Error())
		}
		return
	}
	st.selectRecord(rec.ID, false)
	if bp != "" && opts.OnTrashRecords != nil {
		opts.OnTrashRecords([]string{bp})
	}
	if opts.OnChanged != nil {
		opts.OnChanged(nil)
	}
}
