package dbview

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uimenu"
	"github.com/Ciao1019/ArcMD/internal/uiscroll"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func saveViewAndNotify(st *State, view database.ViewConfig, opts Options) {
	if err := st.Store.UpdateView(view); err != nil {
		if opts.OnNotify != nil {
			opts.OnNotify(err.Error())
		}
		return
	}
	if opts.OnChanged != nil {
		opts.OnChanged(nil)
	}
}

func filterRuleUsesTextInput(rule database.FilterRule, prop database.Property) bool {
	switch rule.Op {
	case database.OpIsEmpty, database.OpIsNotEmpty, database.OpChecked, database.OpUnchecked,
		database.OpDateWithin, database.OpStatusGroupIs, database.OpStatusGroupNot:
		return false
	}
	if (prop.Type == database.PropSelect || prop.Type == database.PropStatus || prop.Type == database.PropMultiSelect) && len(prop.Options) > 0 {
		return false
	}
	return true
}

func filterPopoverStructureKey(st *State) string {
	db := st.Store.SchemaSnapshot()
	if db == nil {
		return ""
	}
	view := st.activeViewFrom(db)
	if view == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(view.ID)
	b.WriteByte('\x00')
	for _, p := range db.Properties {
		b.WriteString(p.ID)
		b.WriteByte('\x1f')
		b.WriteString(p.Name)
		b.WriteByte('\x1f')
		b.WriteString(string(p.Type))
		for _, opt := range p.Options {
			b.WriteByte('\x1e')
			b.WriteString(opt.Name)
		}
		b.WriteByte('\x00')
	}
	fg := view.Filter
	if fg == nil {
		b.WriteString("nil")
		return b.String()
	}
	if fg.Conjunction == "or" {
		b.WriteString("or")
	} else {
		b.WriteString("and")
	}
	fmt.Fprintf(&b, "|g=%d|", len(fg.Groups))
	for _, r := range fg.Rules {
		prop, propIdx := db.PropertyByID(r.PropertyID)
		if (propIdx < 0 || prop == nil) && len(db.Properties) > 0 {
			prop = &db.Properties[0]
		}
		if prop == nil {
			continue
		}
		b.WriteString(r.ID)
		b.WriteByte('\x1f')
		b.WriteString(prop.ID)
		b.WriteByte('\x1f')
		b.WriteString(string(prop.Type))
		b.WriteByte('\x1f')
		b.WriteString(string(r.Op))
		if !filterRuleUsesTextInput(r, *prop) {
			b.WriteByte('\x1f')
			b.WriteString(r.Value.PlainString())
			for _, item := range r.Value.List {
				b.WriteByte('\x1e')
				b.WriteString(item)
			}
		}
		b.WriteByte('\x00')
	}
	return b.String()
}

func parseFilterRuleDraft(propType database.PropertyType, draft string) (database.Value, bool) {
	trimmed := strings.TrimSpace(draft)
	switch propType {
	case database.PropNumber:
		if trimmed == "" {
			return database.EmptyValue(), true
		}
		if n, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return database.NumberValue(n), true
		}
		return database.EmptyValue(), false
	case database.PropDate, database.PropCreatedTime, database.PropEditedTime:
		if trimmed == "" {
			return database.EmptyValue(), true
		}
		if _, _, ok := database.ParseDateString(trimmed, time.UTC); ok {
			return database.DateRangeValue(trimmed, "", false), true
		}
		return database.EmptyValue(), false
	default:
		return database.TextValue(draft), true
	}
}

func filterPopover(
	anchor ui.Element,
	st *State,
	trackRev func(),
	opts Options,
	pal Palette,
) {
	styledPopover("pop-filter", anchor, st.FilterOpen, pal, func() {
		ui.OnCleanup(func() {
			clear(st.FilterDrafts)
		})
		mutateFilter := func(fn func(view *database.ViewConfig, fg *database.FilterGroup) bool) {
			cur := st.ActiveView()
			if cur == nil {
				return
			}
			fg := cur.Filter.Clone()
			if fg == nil {
				fg = &database.FilterGroup{Conjunction: "and"}
			}
			if !fn(cur, fg) {
				return
			}
			if len(fg.Rules) == 0 && len(fg.Groups) == 0 {
				cur.Filter = nil
			} else {
				cur.Filter = fg
			}
			saveViewAndNotify(st, *cur, opts)
		}

		ui.DynamicOn(func() string {
			trackRev()
			return filterPopoverStructureKey(st)
		}, func(string) {
			db := st.Store.SchemaSnapshot()
			if db == nil {
				return
			}
			view := st.activeViewFrom(db)
			if view == nil {
				return
			}
			fg := view.Filter.Clone()
			if fg == nil {
				fg = &database.FilterGroup{Conjunction: "and"}
			}

			ui.Column().Key("filter-box").Style(s.Width(470), s.Gap(8), s.Padding(6)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("筛选条件")).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.Text))
					ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
						andBtn := ui.Button(i18n.T("满足全部 (AND)")).Key("fg-and").Style(s.Height(24), s.Padding(0, 8))
						orBtn := ui.Button(i18n.T("满足任一 (OR)")).Key("fg-or").Style(s.Height(24), s.Padding(0, 8))
						if fg.Conjunction != "or" {
							andBtn.Style(s.Background(pal.AccentSoft)).Style(s.TextColor(pal.Accent))
						} else {
							orBtn.Style(s.Background(pal.AccentSoft)).Style(s.TextColor(pal.Accent))
						}
						andBtn.OnClick(func() {
							mutateFilter(func(_ *database.ViewConfig, cur *database.FilterGroup) bool {
								if cur.Conjunction == "and" {
									return false
								}
								cur.Conjunction = "and"
								return true
							})
						})
						orBtn.OnClick(func() {
							mutateFilter(func(_ *database.ViewConfig, cur *database.FilterGroup) bool {
								if cur.Conjunction == "or" {
									return false
								}
								cur.Conjunction = "or"
								return true
							})
						})
					})
				})

				if len(fg.Rules) == 0 {
					ui.Text(i18n.T("暂无筛选条件，点击下方按钮添加。")).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.Padding(4, 2))
				}

				for i := range fg.Rules {
					rule := fg.Rules[i]
					ruleID := rule.ID
					prop, propIdx := db.PropertyByID(rule.PropertyID)
					if (propIdx < 0 || prop == nil) && len(db.Properties) > 0 {
						prop = &db.Properties[0]
						rule.PropertyID = prop.ID
					}
					if prop == nil {
						continue
					}

					ui.Row().Key("frule:"+ruleID).Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						// Property selector.
						propBtn := ui.ButtonBase().Key("fprop").Style(s.Height(28), s.Padding(0, 8), s.Radius(6), s.Background(pal.Surface), s.Cursor(s.CursorPointer), s.Width(118), s.Align(s.Center)).
							Role(ui.RoleMenuButton).Label(i18n.T("选择属性"))
						propBtn.Children(func() {
							ui.Icon(PropertyIcon(prop.Type)).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
							ui.Box().Style(s.Width(4))
							ui.Text(prop.Name).Style(s.FontSize(12), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						})
						propBtn.PopoverMenuButton(func(m *ui.Menu) {
							for _, candidate := range db.Properties {
								cand := candidate
								m.Item(cand.Name).Checked(cand.ID == prop.ID).OnClick(func() {
									delete(st.FilterDrafts, ruleID)
									mutateFilter(func(_ *database.ViewConfig, cur *database.FilterGroup) bool {
										for j := range cur.Rules {
											if cur.Rules[j].ID == ruleID {
												cur.Rules[j].PropertyID = cand.ID
												cur.Rules[j].Op = defaultFilterOpFor(cand.Type)
												cur.Rules[j].Value = database.EmptyValue()
												return true
											}
										}
										return false
									})
								})
							}
						}, dbGlassMenuBtnOptions())

						// Operator selector.
						ops := filterOpsForType(prop.Type)
						opBtn := ui.ButtonBase().Key("fop").Style(s.Height(28), s.Padding(0, 8), s.Radius(6), s.Background(pal.Surface), s.Cursor(s.CursorPointer), s.Width(118), s.Align(s.Center)).
							Role(ui.RoleMenuButton).Label(i18n.T("选择条件"))
						opBtn.Children(func() {
							ui.Text(filterOpLabel(rule.Op)).Style(s.FontSize(12), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							ui.Icon(iconChevronDown).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
						})
						opBtn.PopoverMenuButton(func(m *ui.Menu) {
							for _, op := range ops {
								opChoice := op
								m.Item(filterOpLabel(opChoice)).Checked(rule.Op == opChoice).OnClick(func() {
									mutateFilter(func(_ *database.ViewConfig, cur *database.FilterGroup) bool {
										for j := range cur.Rules {
											if cur.Rules[j].ID == ruleID {
												cur.Rules[j].Op = opChoice
												if opChoice == database.OpDateWithin && cur.Rules[j].Value.Text == "" {
													cur.Rules[j].Value = database.TextValue("today")
												}
												if (opChoice == database.OpStatusGroupIs || opChoice == database.OpStatusGroupNot) && cur.Rules[j].Value.Text == "" {
													cur.Rules[j].Value = database.TextValue(string(database.StatusTodo))
												}
												return true
											}
										}
										return false
									})
								})
							}
						}, dbGlassMenuBtnOptions())

						// Value input / picker.
						filterRuleValueEditor(st, trackRev, rule, *prop, func(nextVal database.Value) {
							mutateFilter(func(_ *database.ViewConfig, cur *database.FilterGroup) bool {
								for j := range cur.Rules {
									if cur.Rules[j].ID == ruleID {
										if cur.Rules[j].Value.Equal(nextVal) {
											return false
										}
										cur.Rules[j].Value = nextVal.Clone()
										return true
									}
								}
								return false
							})
						}, pal)

						del := ui.Box().Key("fdel").Style(s.Width(24), s.Height(24)).Style(s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
							Role(ui.RoleButton).Label(i18n.T("删除条件"))
						del.Style(s.Hover(s.Background(pal.RowHover)))
						del.Children(func() {
							ui.Icon(iconX).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
						})
						del.OnClick(func() {
							delete(st.FilterDrafts, ruleID)
							mutateFilter(func(_ *database.ViewConfig, cur *database.FilterGroup) bool {
								for j := range cur.Rules {
									if cur.Rules[j].ID == ruleID {
										cur.Rules = slices.Delete(cur.Rules, j, j+1)
										return true
									}
								}
								return false
							})
						})
					})
				}

				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Button("+ "+i18n.T("添加筛选条件")).Key("f-add").Style(s.Height(28), s.Padding(0, 10)).OnClick(func() {
						curDB := st.Store.SchemaSnapshot()
						if curDB == nil || len(curDB.Properties) == 0 {
							return
						}
						p0 := curDB.Properties[0]
						mutateFilter(func(_ *database.ViewConfig, cur *database.FilterGroup) bool {
							cur.Rules = append(cur.Rules, database.FilterRule{
								ID:         "fr_" + database.NewID()[:6],
								PropertyID: p0.ID,
								Op:         defaultFilterOpFor(p0.Type),
							})
							return true
						})
					})
					ui.Spacer()
					if len(fg.Rules) > 0 || len(fg.Groups) > 0 {
						ui.Button(i18n.T("清空筛选")).Key("f-clear").Style(s.Height(28), s.Padding(0, 10)).OnClick(func() {
							clear(st.FilterDrafts)
							mutateFilter(func(_ *database.ViewConfig, cur *database.FilterGroup) bool {
								cur.Rules = nil
								cur.Groups = nil
								return true
							})
						})
					}
				})
			})
		})
	})
}

func filterRuleValueEditor(
	st *State,
	trackRev func(),
	rule database.FilterRule,
	prop database.Property,
	commit func(database.Value),
	pal Palette,
) {
	switch rule.Op {
	case database.OpIsEmpty, database.OpIsNotEmpty, database.OpChecked, database.OpUnchecked:
		ui.Box().Style(s.Grow(1), s.MinWidth(0))
		return
	case database.OpDateWithin:
		choices := []struct{ tok, label string }{
			{"today", i18n.T("今天")},
			{"yesterday", i18n.T("昨天")},
			{"tomorrow", i18n.T("明天")},
			{"past_7_days", i18n.T("过去 7 天")},
			{"next_7_days", i18n.T("未来 7 天")},
			{"this_week", i18n.T("本周")},
			{"this_month", i18n.T("本月")},
			{"last_month", i18n.T("上月")},
			{"past_30_days", i18n.T("过去 30 天")},
			{"next_30_days", i18n.T("未来 30 天")},
			{"this_year", i18n.T("今年")},
		}
		curLabel := rule.Value.Text
		for _, ch := range choices {
			if ch.tok == rule.Value.Text {
				curLabel = ch.label
				break
			}
		}
		if curLabel == "" {
			curLabel = i18n.T("选择范围")
		}
		btn := ui.ButtonBase().Key("fwithin").Style(s.Grow(1), s.MinWidth(0), s.Height(28), s.Padding(0, 8), s.Radius(6), s.Background(pal.Surface), s.Cursor(s.CursorPointer), s.Align(s.Center)).
			Role(ui.RoleMenuButton).Label(i18n.T("相对日期"))
		btn.Children(func() {
			ui.Text(curLabel).Style(s.FontSize(12), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			ui.Icon(iconChevronDown).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
		})
		btn.PopoverMenuButton(func(m *ui.Menu) {
			for _, ch := range choices {
				choice := ch
				m.Item(choice.label).Checked(rule.Value.Text == choice.tok).OnClick(func() {
					commit(database.TextValue(choice.tok))
				})
			}
		}, dbGlassMenuBtnOptions())
		return
	case database.OpStatusGroupIs, database.OpStatusGroupNot:
		groups := []struct {
			tok   database.StatusGroup
			label string
		}{
			{database.StatusTodo, i18n.T("未开始")},
			{database.StatusInProgress, i18n.T("进行中")},
			{database.StatusComplete, i18n.T("已完成")},
		}
		curLabel := i18n.T("选择状态组")
		for _, g := range groups {
			if string(g.tok) == rule.Value.Text {
				curLabel = g.label
				break
			}
		}
		btn := ui.ButtonBase().Key("fsgrp").Style(s.Grow(1), s.MinWidth(0), s.Height(28), s.Padding(0, 8), s.Radius(6), s.Background(pal.Surface), s.Cursor(s.CursorPointer), s.Align(s.Center)).
			Role(ui.RoleMenuButton).Label(i18n.T("状态组"))
		btn.Children(func() {
			ui.Text(curLabel).Style(s.FontSize(12), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			ui.Icon(iconChevronDown).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
		})
		btn.PopoverMenuButton(func(m *ui.Menu) {
			for _, g := range groups {
				grp := g
				m.Item(grp.label).Checked(rule.Value.Text == string(grp.tok)).OnClick(func() {
					commit(database.TextValue(string(grp.tok)))
				})
			}
		}, dbGlassMenuBtnOptions())
		return
	}

	if (prop.Type == database.PropSelect || prop.Type == database.PropStatus || prop.Type == database.PropMultiSelect) && len(prop.Options) > 0 {
		cur := rule.Value.PlainString()
		if cur == "" {
			cur = i18n.T("选择选项…")
		}
		btn := ui.ButtonBase().Key("fopt").Style(s.Grow(1), s.MinWidth(0), s.Height(28), s.Padding(0, 8), s.Radius(6), s.Background(pal.Surface), s.Cursor(s.CursorPointer), s.Align(s.Center)).
			Role(ui.RoleMenuButton).Label(i18n.T("筛选值"))
		btn.Children(func() {
			ui.Text(cur).Style(s.FontSize(12), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			ui.Icon(iconChevronDown).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
		})
		btn.PopoverMenuButton(func(m *ui.Menu) {
			for _, opt := range prop.Options {
				name := opt.Name
				selected := strings.EqualFold(rule.Value.Text, name) || slices.Contains(rule.Value.List, name)
				m.Item(name).Checked(selected).OnClick(func() {
					if prop.Type == database.PropMultiSelect {
						next := toggleStringInSlice(slices.Clone(rule.Value.List), name)
						commit(database.ListValue(next...))
					} else {
						commit(database.TextValue(name))
					}
				})
			}
		}, dbGlassMenuBtnOptions())
		return
	}

	ruleID := rule.ID
	propType := prop.Type
	initial, ok := st.FilterDrafts[ruleID]
	if !ok {
		initial = rule.Value.PlainString()
		st.FilterDrafts[ruleID] = initial
	}
	draftSig := ui.NewSignal(initial)
	lastApplied := rule.Value.PlainString()
	in := uimenu.BoundTextInput(draftSig)
	in.Key("fval:"+ruleID).
		Placeholder(i18n.T("输入值…")).Label(i18n.T("筛选值")).
		Style(s.Grow(1), s.MinWidth(0), s.Height(28), s.Padding(2, 8), s.Radius(6), s.Background(pal.Surface), s.TextColor(pal.Text))

	// Reflect external updates (such as Undo/Redo) into the bound input while
	// leaving in-progress user drafts intact.
	ui.Effect(func() {
		trackRev()
		curView := st.ActiveView()
		if curView == nil || curView.Filter == nil {
			return
		}
		for i := range curView.Filter.Rules {
			if curView.Filter.Rules[i].ID == ruleID {
				storeVal := curView.Filter.Rules[i].Value.PlainString()
				if storeVal != lastApplied {
					lastApplied = storeVal
					st.FilterDrafts[ruleID] = storeVal
					if draftSig.Peek() != storeVal {
						draftSig.Set(storeVal)
					}
				}
				return
			}
		}
	})

	saveDraft := func() {
		draft := draftSig.Peek()
		st.FilterDrafts[ruleID] = draft
		if nextVal, shouldCommit := parseFilterRuleDraft(propType, draft); shouldCommit {
			lastApplied = nextVal.PlainString()
			commit(nextVal)
		}
	}
	in.OnChange(saveDraft)
	in.OnSubmit(saveDraft)
}

func sortPopover(
	anchor ui.Element,
	st *State,
	view database.ViewConfig,
	db *database.Database,
	opts Options,
	pal Palette,
) {
	styledPopover("pop-sort", anchor, st.SortOpen, pal, func() {
		sorts := slices.Clone(view.Sorts)
		ui.Column().Key("sort-box").Style(s.Width(320), s.Gap(8), s.Padding(6)).Children(func() {
			ui.Text(i18n.T("排序规则")).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.Text))
			if len(sorts) == 0 {
				ui.Text(i18n.T("暂无排序规则，按默认顺序排列。")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
			}
			for i := range sorts {
				idx := i
				sr := &sorts[idx]
				prop, _ := db.PropertyByID(sr.PropertyID)
				propLabel := sr.PropertyID
				propType := database.PropText
				if prop != nil {
					propLabel = prop.Name
					propType = prop.Type
				}
				ui.Row().Key(fmt.Sprintf("srule:%d", idx)).Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					pBtn := ui.ButtonBase().Key("sprop").Style(s.Grow(1), s.MinWidth(0), s.Height(28), s.Padding(0, 8), s.Radius(6), s.Background(pal.Surface), s.Cursor(s.CursorPointer), s.Gap(6), s.Align(s.Center)).
						Role(ui.RoleMenuButton).Label(i18n.T("排序属性"))
					pBtn.Children(func() {
						ui.Icon(PropertyIcon(propType)).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
						ui.Text(propLabel).Style(s.FontSize(12), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					})
					pBtn.PopoverMenuButton(func(m *ui.Menu) {
						for _, p := range db.Properties {
							cand := p
							m.Item(cand.Name).Checked(cand.ID == sr.PropertyID).OnClick(func() {
								sorts[idx].PropertyID = cand.ID
								view.Sorts = sorts
								saveViewAndNotify(st, view, opts)
							})
						}
					}, dbGlassMenuBtnOptions())

					dirLabel := i18n.T("升序")
					if sr.Desc {
						dirLabel = i18n.T("降序")
					}
					ui.Button(dirLabel).Key("sdir").Style(s.Height(28), s.Padding(0, 8)).OnClick(func() {
						sorts[idx].Desc = !sorts[idx].Desc
						view.Sorts = sorts
						saveViewAndNotify(st, view, opts)
					})

					del := ui.Box().Key("sdel").Style(s.Width(24), s.Height(24)).Style(s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
						Role(ui.RoleButton).Label(i18n.T("删除排序"))
					del.Style(s.Hover(s.Background(pal.RowHover)))
					del.Children(func() {
						ui.Icon(iconX).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
					})
					del.OnClick(func() {
						view.Sorts = slices.Delete(sorts, idx, idx+1)
						saveViewAndNotify(st, view, opts)
					})
				})
			}

			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Button("+ "+i18n.T("添加排序")).Key("s-add").Style(s.Height(28), s.Padding(0, 10)).OnClick(func() {
					if len(db.Properties) > 0 {
						picked := db.Properties[0].ID
						for _, p := range db.Properties {
							used := false
							for _, sr := range sorts {
								if sr.PropertyID == p.ID {
									used = true
									break
								}
							}
							if !used {
								picked = p.ID
								break
							}
						}
						view.Sorts = append(sorts, database.SortRule{PropertyID: picked})
						saveViewAndNotify(st, view, opts)
					}
				})
				ui.Spacer()
				if len(sorts) > 0 {
					ui.Button(i18n.T("清空排序")).Key("s-clear").Style(s.Height(28), s.Padding(0, 10)).OnClick(func() {
						view.Sorts = nil
						saveViewAndNotify(st, view, opts)
					})
				}

			})
		})
	})
}

func groupPopover(
	anchor ui.Element,
	st *State,
	view database.ViewConfig,
	db *database.Database,
	opts Options,
	pal Palette,
) {
	styledPopover("pop-group", anchor, st.GroupOpen, pal, func() {
		grp := view.Group.Clone()
		curName := i18n.T("不分组")
		var curProp *database.Property
		if grp != nil && grp.PropertyID != "" {
			if p, idx := db.PropertyByID(grp.PropertyID); idx >= 0 {
				curProp = p
				curName = p.Name
			}
		}

		ui.Column().Key("group-box").Style(s.Width(260), s.Gap(8), s.Padding(6)).Children(func() {
			ui.Text(i18n.T("分组依据")).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.Text))
			btn := ui.ButtonBase().Key("g-prop").Style(s.Height(30), s.Padding(0, 10), s.Radius(6), s.Background(pal.Surface), s.Cursor(s.CursorPointer), s.Align(s.Center)).
				Role(ui.RoleMenuButton).Label(i18n.T("分组属性"))
			btn.Children(func() {
				if curProp != nil {
					ui.Icon(PropertyIcon(curProp.Type)).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
					ui.Box().Style(s.Width(6))
				}
				ui.Text(curName).Style(s.FontSize(12.5), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				ui.Icon(iconChevronDown).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
			})
			btn.PopoverMenuButton(func(m *ui.Menu) {
				m.Item(i18n.T("不分组")).Checked(curProp == nil).OnClick(func() {
					view.Group = nil
					saveViewAndNotify(st, view, opts)
				})
				m.Separator()
				for _, p := range db.Properties {
					cand := p
					m.Item(cand.Name).Checked(curProp != nil && curProp.ID == cand.ID).OnClick(func() {
						next := &database.GroupConfig{PropertyID: cand.ID}
						if cand.Type == database.PropStatus {
							next.StatusBy = "option"
						} else if cand.Type == database.PropDate || cand.Type == database.PropCreatedTime || cand.Type == database.PropEditedTime {
							next.DateBy = "month"
						}
						view.Group = next
						saveViewAndNotify(st, view, opts)
					})
				}
			}, dbGlassMenuBtnOptions())

			if grp != nil && curProp != nil {
				if curProp.Type == database.PropStatus {
					ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text(i18n.T("状态分组方式")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
						modeLabel := i18n.T("按选项")
						if grp.StatusBy == "group" {
							modeLabel = i18n.T("按状态组")
						}
						mb := ui.Button(modeLabel).Key("g-status-by").Style(s.Height(26), s.Padding(0, 8))
						mb.PopoverMenuButton(func(m *ui.Menu) {
							m.Item(i18n.T("按选项")).Checked(grp.StatusBy != "group").OnClick(func() {
								grp.StatusBy = "option"
								view.Group = grp
								saveViewAndNotify(st, view, opts)
							})
							m.Item(i18n.T("按状态组")).Checked(grp.StatusBy == "group").OnClick(func() {
								grp.StatusBy = "group"
								view.Group = grp
								saveViewAndNotify(st, view, opts)
							})
						}, dbGlassMenuBtnOptions())
					})
				}

				if curProp.Type == database.PropDate || curProp.Type == database.PropCreatedTime || curProp.Type == database.PropEditedTime {
					ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text(i18n.T("日期粒度")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
						dateModes := []struct{ id, label string }{
							{"day", i18n.T("按天")},
							{"week", i18n.T("按周")},
							{"month", i18n.T("按月")},
							{"year", i18n.T("按年")},
							{"relative", i18n.T("按相对时间")},
						}
						dl := i18n.T("按天")
						for _, dm := range dateModes {
							if dm.id == grp.DateBy {
								dl = dm.label
								break
							}
						}
						dbBtn := ui.Button(dl).Key("g-date-by").Style(s.Height(26), s.Padding(0, 8))
						dbBtn.PopoverMenuButton(func(m *ui.Menu) {
							for _, dm := range dateModes {
								mode := dm
								m.Item(mode.label).Checked(grp.DateBy == mode.id).OnClick(func() {
									grp.DateBy = mode.id
									view.Group = grp
									saveViewAndNotify(st, view, opts)
								})
							}
						}, dbGlassMenuBtnOptions())
					})
				}

				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("分组排序")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
					sl := i18n.T("默认")
					switch grp.Sort {
					case "asc":
						sl = i18n.T("升序")
					case "desc":
						sl = i18n.T("降序")
					}
					sb := ui.Button(sl).Key("g-sort").Style(s.Height(26), s.Padding(0, 8))
					sb.PopoverMenuButton(func(m *ui.Menu) {
						for _, opt := range []struct{ id, label string }{
							{"manual", i18n.T("默认")},
							{"asc", i18n.T("升序")},
							{"desc", i18n.T("降序")},
						} {
							o := opt
							m.Item(o.label).Checked(grp.Sort == o.id || (o.id == "manual" && grp.Sort == "")).OnClick(func() {
								grp.Sort = o.id
								view.Group = grp
								saveViewAndNotify(st, view, opts)
							})
						}
					}, dbGlassMenuBtnOptions())
				})

				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("隐藏空分组")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					hideEmpty := grp.HideEmpty
					toggleValue := ui.NewSignal(hideEmpty)
					sw := ui.Switch(toggleValue, "").Key("g-hide-empty").Label(i18n.T("隐藏空分组")).OnChange(func() { hideEmpty = toggleValue.Peek() })
					sw.OnChange(func() {
						grp.HideEmpty = hideEmpty
						view.Group = grp
						saveViewAndNotify(st, view, opts)
					})
				})
			}

			if grp != nil && grp.PropertyID != "" {
				ui.Box().Style(s.Height(1), s.Background(pal.Border))
				clearBtn := ui.Row().Key("g-clear").Style(
					s.Height(28), s.Padding(0, 10), s.Radius(6), s.Gap(6), s.Align(s.Center), s.Justify(s.Center),
					s.Background(pal.Surface), s.Cursor(s.CursorPointer),
					ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}),
				).Focusable().Role(ui.RoleButton).Label(i18n.T("取消分组"))
				clearBtn.Style(s.Hover(s.Background(pal.RowHover)))
				applyPressSpring(clearBtn, false)
				clearBtn.Children(func() {
					ui.Icon(iconX).Style(s.FontSize(12), s.TextColor(pal.Accent))
					ui.Text(i18n.T("取消分组")).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(pal.Text), s.SingleLine(true))
				})
				clearBtn.OnClick(func() {
					view.Group = nil
					st.GroupOpen.Set(false)
					saveViewAndNotify(st, view, opts)
					if view.Type == database.ViewTable && st.FocusRow >= 0 {
						st.ReturnFocusToTable()
					}
				})
			}
		})
	})
}

func propertiesPopover(
	anchor ui.Element,
	st *State,
	view database.ViewConfig,
	db *database.Database,
	opts Options,
	pal Palette,
) {
	styledPopover("pop-props", anchor, st.PropsOpen, pal, func() {
		ordered := orderedViewProperties(db, &view)
		ui.Column().Key("props-box").Style(s.Width(260), s.Gap(6), s.Padding(6)).Children(func() {
			ui.Text(i18n.T("显示属性")).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.Text))
			var propsScroll ui.Element
			ui.Column().Key("props-scroll-wrap").Style(s.MaxHeight(260)).Children(func() {
				propsScroll = ui.ScrollView().Key("props-scroll").Style(s.Grow(1), s.MinHeight(0), s.Padding(2, uiscroll.Gutter, 2, 2))
				uiscroll.Attach(propsScroll, uiscroll.Options{Vertical: true})
			})
			propsScroll.Children(func() {
				ui.Column().Style(s.Gap(2)).Children(func() {
					for i, item := range ordered {
						idx := i
						vp := item.vp
						prop := item.prop
						ui.Row().Key("vp:"+prop.ID).Style(s.Height(30), s.Padding(0, 6), s.Radius(6), s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Icon(PropertyIcon(prop.Type)).Style(s.FontSize(13), s.TextColor(pal.TextMuted))
							ui.Text(prop.Name).Style(s.FontSize(12.5), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))

							if !opts.ReadOnly && (prop.Type == database.PropRelation || prop.Type == database.PropRollup || prop.Type == database.PropFormula || prop.Type == database.PropNumber) {
								cfgBtn := ui.Box().Key("cfg").Style(s.Width(22), s.Height(22)).Style(s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
									Role(ui.RoleButton).Label(i18n.T("配置属性") + ": " + prop.Name).Tooltip(i18n.T("编辑属性配置"))
								cfgBtn.Style(s.Hover(s.Background(pal.RowHover)))
								cfgBtn.Children(func() {
									ui.Icon(iconSettings).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
								})
								cfgBtn.OnClick(func() {
									st.OpenPropertyConfig(prop)
									return
								})
							}

							if idx > 0 {
								up := ui.Box().Key("up").Style(s.Width(22), s.Height(22)).Style(s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
									Role(ui.RoleButton).Label(i18n.T("上移"))
								up.Style(s.Hover(s.Background(pal.RowHover)))
								up.Children(func() {
									ui.Icon(iconArrowUp).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
								})
								up.OnClick(func() {
									nextVPs := extractViewProps(ordered)
									nextVPs[idx-1], nextVPs[idx] = nextVPs[idx], nextVPs[idx-1]
									view.Properties = nextVPs
									saveViewAndNotify(st, view, opts)
								})
							}
							if idx+1 < len(ordered) {
								dn := ui.Box().Key("dn").Style(s.Width(22), s.Height(22)).Style(s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
									Role(ui.RoleButton).Label(i18n.T("下移"))
								dn.Style(s.Hover(s.Background(pal.RowHover)))
								dn.Children(func() {
									ui.Icon(iconArrowDown).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
								})
								dn.OnClick(func() {
									nextVPs := extractViewProps(ordered)
									nextVPs[idx], nextVPs[idx+1] = nextVPs[idx+1], nextVPs[idx]
									view.Properties = nextVPs
									saveViewAndNotify(st, view, opts)
								})
							}

							visIcon := iconEye
							if !vp.Visible {
								visIcon = iconEyeOff
							}
							eye := ui.Box().Key("vis").Style(s.Width(24), s.Height(24)).Style(s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
								Disabled(prop.Type == database.PropTitle).
								Role(ui.RoleButton).Label(i18n.T("切换显示"))
							if prop.Type != database.PropTitle {
								eye.Style(s.Hover(s.Background(pal.RowHover)))
							}
							eye.Children(func() {
								ui.Icon(visIcon).Style(s.FontSize(13), s.TextColor(pal.TextMuted))
							})
							eye.OnClick(func() {
								if prop.Type != database.PropTitle {
									nextVPs := extractViewProps(ordered)
									nextVPs[idx].Visible = !nextVPs[idx].Visible
									view.Properties = nextVPs
									saveViewAndNotify(st, view, opts)
								}
							})
						})
					}
				})
			})
			if !opts.ReadOnly {
				ui.Button("+ "+i18n.T("新建属性")).Key("vp-add-prop").Style(s.Height(28), s.Padding(0, 10)).OnClick(func() {
					st.PropsOpen.Set(false)
					st.AddPropOpen.Set(true)
					st.NewPropName = ""
				})
			}
		})
	})
}

func addPropertyPopover(
	anchor ui.Element,
	st *State,
	db *database.Database,
	opts Options,
	pal Palette,
) {
	styledPopover("pop-add-prop", anchor, st.AddPropOpen, pal, func() {
		create := func() {
			name := strings.TrimSpace(st.NewPropName)
			if name == "" {
				name = propertyTypeLabel(st.NewPropType)
			}
			pt := st.NewPropType
			if !database.ValidPropertyType(pt) || pt == database.PropTitle {
				pt = database.PropText
			}
			key := database.UniquePropertyKey(db, name)
			p := database.Property{
				ID:   "prop_" + database.NewID()[:8],
				Key:  key,
				Name: name,
				Type: pt,
			}
			if pt == database.PropDate {
				p.Date = &database.DateConfig{EndKey: key + "_end"}
			}
			if pt == database.PropUniqueID {
				p.UniqueID = &database.UniqueIDConfig{Prefix: "ID", Next: 1}
			}
			if pt == database.PropRelation {
				p.Relation = &database.RelationConfig{}
			}
			if pt == database.PropRollup {
				p.Rollup = &database.RollupConfig{Calculate: database.AggCountAll}
			}
			if pt == database.PropFormula {
				p.Formula = &database.FormulaConfig{Expression: ""}
			}
			if pt == database.PropStatus {
				p.Options = []database.SelectOption{
					{ID: "st_" + database.NewID()[:4], Name: "未开始", Color: "gray", Group: database.StatusTodo},
					{ID: "st_" + database.NewID()[:4], Name: "进行中", Color: "blue", Group: database.StatusInProgress},
					{ID: "st_" + database.NewID()[:4], Name: "已完成", Color: "green", Group: database.StatusComplete},
				}
			}
			if err := st.Store.AddProperty(p); err != nil {
				if opts.OnNotify != nil {
					opts.OnNotify(err.Error())
				}
				return
			}
			st.AddPropOpen.Set(false)
			st.NewPropName = ""
			if pt == database.PropRelation || pt == database.PropRollup || pt == database.PropFormula {
				st.OpenPropertyConfig(p)
			}
			if opts.OnChanged != nil {
				opts.OnChanged(nil)
			}
		}

		ui.Column().Key("add-prop-box").Style(s.Width(240), s.Gap(8), s.Padding(6)).Children(func() {
			ui.Text(i18n.T("新建属性")).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.Text))
			in := uimenu.TextInput(&st.NewPropName)
			in.
				Placeholder(i18n.T("属性名称…")).Label(i18n.T("属性名称")).
				Style(s.Height(30), s.Padding(4, 8), s.Radius(6), s.Background(pal.Surface), s.TextColor(pal.Text)).AutoFocus()
			in.OnSubmit(func() {
				create()
				return
			})

			typeBtn := ui.ButtonBase().Key("new-prop-type").Style(s.Height(30), s.Padding(0, 10), s.Radius(6), s.Background(pal.Surface), s.Cursor(s.CursorPointer), s.Gap(6), s.Align(s.Center)).
				Role(ui.RoleMenuButton).Label(i18n.T("属性类型"))
			typeBtn.Children(func() {
				ui.Icon(PropertyIcon(st.NewPropType)).Style(s.FontSize(13), s.TextColor(pal.TextMuted))
				ui.Text(propertyTypeLabel(st.NewPropType)).Style(s.FontSize(12.5), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				ui.Icon(iconChevronDown).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
			})
			columnMenuPopup(typeBtn.MenuBase(ui.NewSignal(false)), pal, func(m *columnMenu) {
				m.panel.Style(s.Overflow(s.Scroll)) // there may not be room for all of them below
				for _, pt := range creatablePropertyTypes() {
					cand := pt
					m.item(PropertyIcon(cand), propertyTypeLabel(cand), st.NewPropType == cand).Style(s.NoShrink(true)).OnClick(func() {
						st.NewPropType = cand
					})
				}
			})

			ui.Row().Style(s.Justify(s.End), s.Gap(6)).Children(func() {
				ui.Button(i18n.T("取消")).Key("np-cancel").Style(s.Height(28), s.Padding(0, 10)).OnClick(func() {
					st.AddPropOpen.Set(false)
				})
				ui.PrimaryButton(i18n.T("创建")).Key("np-ok").Style(s.Height(28), s.Padding(0, 12)).OnClick(func() {
					create()
				})
			})
		})
	})
}

func newViewPopover(
	anchor ui.Element,
	st *State,
	db *database.Database,
	opts Options,
	pal Palette,
) {
	styledPopover("pop-new-view", anchor, st.NewViewOpen, pal, func() {
		specs := EnabledViewSpecs()
		if len(specs) == 0 {
			return
		}
		validChoice := false
		for _, sp := range specs {
			if sp.Type == st.NewViewType {
				validChoice = true
				break
			}
		}
		if !validChoice {
			st.NewViewType = specs[0].Type
		}

		create := func() {
			vc := NewViewConfig(st.NewViewType, st.NewViewName, db)
			if err := st.Store.AddView(vc, true); err != nil {
				if opts.OnNotify != nil {
					opts.OnNotify(err.Error())
				}
				return
			}
			st.NewViewOpen.Set(false)
			st.NewViewName = ""
			if opts.OnChanged != nil {
				opts.OnChanged(nil)
			}
		}

		ui.Column().Key("new-view-box").Style(s.Width(336), s.Gap(8), s.Padding(6)).Children(func() {
			ui.Text(i18n.T("新建视图")).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.Text))
			in := uimenu.TextInput(&st.NewViewName)
			in.
				Placeholder(i18n.T("视图名称…")).Label(i18n.T("视图名称")).
				Style(s.Height(30), s.Padding(4, 8), s.Radius(6), s.Background(pal.Surface), s.TextColor(pal.Text)).AutoFocus()
			in.OnSubmit(func() {
				create()
				return
			})

			ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
				for _, sp := range specs {
					cand := sp
					picked := st.NewViewType == cand.Type
					chip := ui.Row().Key("vt:"+string(cand.Type)).Style(s.Width(104), s.Height(32), s.Padding(0, 8), s.Radius(6), s.Gap(6), s.Align(s.Center), s.Cursor(s.CursorPointer))
					if picked {
						chip.Style(s.Background(pal.AccentSoft)).Style(s.BorderWidth(1), s.BorderColor(pal.Accent))
					} else {
						chip.Style(s.Background(pal.Surface))
					}
					chip.Children(func() {
						ink := pal.TextMuted
						if picked {
							ink = pal.Accent
						}
						ui.Icon(cand.Icon).Style(s.FontSize(13.5), s.TextColor(ink))
						ui.Text(cand.Label()).Style(s.FontSize(12.5), s.TextColor(pal.Text), s.SingleLine(true))
					})
					chip.OnClick(func() {
						st.NewViewType = cand.Type
					})
				}
			})

			ui.Row().Style(s.Justify(s.End), s.Gap(6)).Children(func() {
				ui.Button(i18n.T("取消")).Key("nv-cancel").Style(s.Height(28), s.Padding(0, 10)).OnClick(func() {
					st.NewViewOpen.Set(false)
				})
				ui.PrimaryButton(i18n.T("创建视图")).Key("nv-ok").Style(s.Height(28), s.Padding(0, 12)).OnClick(func() {
					create()
				})
			})
		})
	})
}

func defaultBoardGroupProp(db *database.Database) *database.Property {
	if db == nil {
		return nil
	}
	order := []database.PropertyType{
		database.PropStatus,
		database.PropSelect,
		database.PropCheckbox,
		database.PropMultiSelect,
		database.PropPerson,
		database.PropDate,
	}
	for _, pt := range order {
		for i := range db.Properties {
			if db.Properties[i].Type == pt {
				return &db.Properties[i]
			}
		}
	}
	return nil
}

func ensureBoardConfig(v *database.ViewConfig) *database.BoardViewConfig {
	if v.Board == nil {
		v.Board = &database.BoardViewConfig{
			CardSize:    "medium",
			CoverSource: "none",
			ColorColumn: true,
			ShowCount:   true,
		}
	}
	return v.Board
}

func ensureGalleryConfig(v *database.ViewConfig) *database.GalleryViewConfig {
	if v.Gallery == nil {
		v.Gallery = &database.GalleryViewConfig{
			CardSize:    "medium",
			CoverSource: "cover",
			ShowIcon:    true,
		}
	}
	return v.Gallery
}

func defaultDateProp(db *database.Database) *database.Property {
	if db == nil {
		return nil
	}
	for i := range db.Properties {
		if db.Properties[i].Type == database.PropDate {
			return &db.Properties[i]
		}
	}
	for i := range db.Properties {
		if db.Properties[i].Type == database.PropCreatedTime || db.Properties[i].Type == database.PropEditedTime {
			return &db.Properties[i]
		}
	}
	return nil
}

func datePropertiesOf(db *database.Database) []database.Property {
	if db == nil {
		return nil
	}
	var out []database.Property
	for _, p := range db.Properties {
		if p.Type == database.PropDate || p.Type == database.PropCreatedTime || p.Type == database.PropEditedTime {
			out = append(out, p)
		}
	}
	return out
}

func ensureCalendarConfig(v *database.ViewConfig, db *database.Database) *database.CalendarViewConfig {
	if v.Calendar == nil {
		defID := ""
		if dp := defaultDateProp(db); dp != nil {
			defID = dp.ID
		}
		showSidebar := true
		v.Calendar = &database.CalendarViewConfig{
			DatePropID:   defID,
			ColorPropID:  defaultColorPropID(db),
			Mode:         "month",
			YearMode:     "fixed-week",
			ShowSidebar:  &showSidebar,
			ShowWeekends: true,
			WeekStart:    1,
		}
	} else {
		if v.Calendar.DatePropID == "" {
			if dp := defaultDateProp(db); dp != nil {
				v.Calendar.DatePropID = dp.ID
			}
		}
		if v.Calendar.Mode == "" {
			v.Calendar.Mode = "month"
		}
		if v.Calendar.YearMode == "" {
			v.Calendar.YearMode = "fixed-week"
		}
	}
	return v.Calendar
}

func ensureTimelineConfig(v *database.ViewConfig, db *database.Database) *database.TimelineViewConfig {
	if v.Timeline == nil {
		defID := ""
		if dp := defaultDateProp(db); dp != nil {
			defID = dp.ID
		}
		v.Timeline = &database.TimelineViewConfig{
			StartPropID: defID,
			ColorPropID: defaultColorPropID(db),
			Zoom:        "month",
			ShowTable:   true,
		}
	} else {
		if v.Timeline.StartPropID == "" {
			if dp := defaultDateProp(db); dp != nil {
				v.Timeline.StartPropID = dp.ID
			}
		}
		if v.Timeline.Zoom == "" {
			v.Timeline.Zoom = "month"
		}
	}
	return v.Timeline
}

func ensureChartConfig(v *database.ViewConfig, db *database.Database) *database.ChartViewConfig {
	if v.Chart == nil {
		defX := ""
		if gp := defaultBoardGroupProp(db); gp != nil {
			defX = gp.ID
		} else if db != nil && len(db.Properties) > 0 {
			defX = db.Properties[0].ID
		}
		v.Chart = &database.ChartViewConfig{
			Kind:       "bar",
			XPropID:    defX,
			YMode:      "count",
			YAgg:       database.AggSum,
			ShowValues: true,
			ShowLegend: true,
			Smooth:     true,
			Donut:      true,
		}
	} else {
		if v.Chart.Kind == "" {
			v.Chart.Kind = "bar"
		}
		if v.Chart.YMode == "" {
			v.Chart.YMode = "count"
		}
		if v.Chart.XPropID == "" {
			if gp := defaultBoardGroupProp(db); gp != nil {
				v.Chart.XPropID = gp.ID
			}
		}
	}
	return v.Chart
}

func ensureFeedConfig(v *database.ViewConfig) *database.FeedViewConfig {
	if v.Feed == nil {
		v.Feed = &database.FeedViewConfig{
			ShowExcerpt: true,
			ShowImage:   true,
		}
	}
	return v.Feed
}

func isFormEditableProp(pt database.PropertyType) bool {
	switch pt {
	case database.PropCreatedTime, database.PropEditedTime, database.PropUniqueID, database.PropRollup, database.PropFormula:
		return false
	default:
		return true
	}
}

func ensureFormConfig(v *database.ViewConfig, db *database.Database) *database.FormViewConfig {
	if v.Form == nil {
		title := ""
		if db != nil {
			title = db.Title
		}
		v.Form = &database.FormViewConfig{
			Title:            title,
			SubmitText:       i18n.T("提交"),
			ContinueOnSubmit: true,
		}
	}
	if len(v.Form.Fields) == 0 && db != nil {
		fields := make([]database.FormFieldConfig, 0, len(db.Properties))
		for _, p := range db.Properties {
			if !isFormEditableProp(p.Type) {
				continue
			}
			fields = append(fields, database.FormFieldConfig{
				PropertyID: p.ID,
				Required:   p.Type == database.PropTitle,
			})
		}
		v.Form.Fields = fields
	}
	return v.Form
}

func layoutPopover(
	anchor ui.Element,
	st *State,
	view database.ViewConfig,
	db *database.Database,
	opts Options,
	pal Palette,
) {
	styledPopover("pop-layout", anchor, st.LayoutOpen, pal, func() {
		ui.Column().Key("layout-box").Style(s.Width(292), s.Gap(10), s.Padding(6)).Children(func() {
			ui.Text(i18n.T("视图布局")).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.Text))

			// Default record peek open mode.
			curOpen := view.OpenMode
			if curOpen == "" {
				curOpen = OpenSidePeek
			}
			openModes := []struct{ id, label string }{
				{OpenSidePeek, i18n.T("侧边预览")},
				{OpenCenterPeek, i18n.T("居中弹窗")},
				{OpenFullPage, i18n.T("整页打开")},
			}
			openLbl := i18n.T("侧边预览")
			for _, om := range openModes {
				if om.id == curOpen {
					openLbl = om.label
					break
				}
			}
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(i18n.T("默认打开方式")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
				mb := ui.Button(openLbl).Key("lay-open").Style(s.Height(26), s.Padding(0, 8))
				mb.PopoverMenuButton(func(m *ui.Menu) {
					for _, om := range openModes {
						mode := om
						m.Item(mode.label).Checked(curOpen == mode.id).OnClick(func() {
							vc := view.Clone()
							vc.OpenMode = mode.id
							saveViewAndNotify(st, vc, opts)
						})
					}
				}, dbGlassMenuBtnOptions())
			})

			switch view.Type {
			case database.ViewTable:
				freeze := view.Table == nil || view.Table.FreezeFirst
				wrapAll := view.Table != nil && view.Table.WrapAll
				showIcon := view.Table == nil || view.Table.ShowIcon

				renderLayoutSwitch("lay-freeze", i18n.T("冻结首列"), &freeze, pal, func(v bool) {
					vc := view.Clone()
					if vc.Table == nil {
						vc.Table = &database.TableViewConfig{FreezeFirst: true, ShowIcon: true}
					}
					vc.Table.FreezeFirst = v
					saveViewAndNotify(st, vc, opts)
				})
				renderLayoutSwitch("lay-wrap", i18n.T("全部列换行"), &wrapAll, pal, func(v bool) {
					vc := view.Clone()
					if vc.Table == nil {
						vc.Table = &database.TableViewConfig{FreezeFirst: true, ShowIcon: true}
					}
					vc.Table.WrapAll = v
					saveViewAndNotify(st, vc, opts)
				})
				renderLayoutSwitch("lay-icon", i18n.T("显示页面图标"), &showIcon, pal, func(v bool) {
					vc := view.Clone()
					if vc.Table == nil {
						vc.Table = &database.TableViewConfig{FreezeFirst: true, ShowIcon: true}
					}
					vc.Table.ShowIcon = v
					saveViewAndNotify(st, vc, opts)
				})

			case database.ViewBoard:
				bcfg := ensureBoardConfig(&view)
				cardSize := bcfg.CardSize
				if cardSize == "" {
					cardSize = "medium"
				}
				coverSrc := bcfg.CoverSource
				if coverSrc == "" {
					coverSrc = "none"
				}
				fitImg := bcfg.FitImage
				colorCol := bcfg.ColorColumn
				showCnt := bcfg.ShowCount
				hideEmpty := bcfg.HideEmptyCols || (view.Group != nil && view.Group.HideEmpty)

				renderCardSizeSelector("lay-bsize", cardSize, pal, func(sz string) {
					vc := view.Clone()
					ensureBoardConfig(&vc).CardSize = sz
					saveViewAndNotify(st, vc, opts)
				})
				renderCoverSourceSelector("lay-bcover", db, coverSrc, pal, func(src string) {
					vc := view.Clone()
					ensureBoardConfig(&vc).CoverSource = src
					saveViewAndNotify(st, vc, opts)
				})
				if coverSrc == "cover" || strings.HasPrefix(coverSrc, "prop:") {
					renderLayoutSwitch("lay-bfit", i18n.T("适应图片"), &fitImg, pal, func(v bool) {
						vc := view.Clone()
						ensureBoardConfig(&vc).FitImage = v
						saveViewAndNotify(st, vc, opts)
					})
				}

				// Sub-group swimlanes selector.
				primaryID := ""
				if view.Group != nil {
					primaryID = view.Group.PropertyID
				}
				subName := i18n.T("不分子分组")
				if bcfg.SubGroup != nil && bcfg.SubGroup.PropertyID != "" {
					if sp, idx := db.PropertyByID(bcfg.SubGroup.PropertyID); idx >= 0 {
						subName = sp.Name
					}
				}
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("泳道子分组")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					sb := ui.Button(subName).Key("lay-sub").Style(s.Height(26), s.Padding(0, 8))
					sb.PopoverMenuButton(func(m *ui.Menu) {
						m.Item(i18n.T("不分子分组")).Checked(bcfg.SubGroup == nil || bcfg.SubGroup.PropertyID == "").OnClick(func() {
							vc := view.Clone()
							ensureBoardConfig(&vc).SubGroup = nil
							saveViewAndNotify(st, vc, opts)
						})
						m.Separator()
						for _, p := range db.Properties {
							cand := p
							if cand.ID == primaryID || cand.Type == database.PropTitle {
								continue
							}
							m.Item(cand.Name).Checked(bcfg.SubGroup != nil && bcfg.SubGroup.PropertyID == cand.ID).OnClick(func() {
								vc := view.Clone()
								sg := &database.GroupConfig{PropertyID: cand.ID}
								if cand.Type == database.PropStatus {
									sg.StatusBy = "option"
								} else if cand.Type == database.PropDate || cand.Type == database.PropCreatedTime || cand.Type == database.PropEditedTime {
									sg.DateBy = "month"
								}
								ensureBoardConfig(&vc).SubGroup = sg
								saveViewAndNotify(st, vc, opts)
							})
						}
					}, dbGlassMenuBtnOptions())
				})
				if bcfg.SubGroup != nil && bcfg.SubGroup.PropertyID != "" {
					hideSub := bcfg.SubGroup.HideEmpty
					renderLayoutSwitch("lay-hidesub", i18n.T("隐藏空泳道"), &hideSub, pal, func(v bool) {
						vc := view.Clone()
						if vc.Board != nil && vc.Board.SubGroup != nil {
							vc.Board.SubGroup.HideEmpty = v
						}
						saveViewAndNotify(st, vc, opts)
					})
				}

				renderLayoutSwitch("lay-colcolor", i18n.T("列背景着色"), &colorCol, pal, func(v bool) {
					vc := view.Clone()
					ensureBoardConfig(&vc).ColorColumn = v
					saveViewAndNotify(st, vc, opts)
				})
				renderLayoutSwitch("lay-colcnt", i18n.T("显示列计数"), &showCnt, pal, func(v bool) {
					vc := view.Clone()
					ensureBoardConfig(&vc).ShowCount = v
					saveViewAndNotify(st, vc, opts)
				})
				renderLayoutSwitch("lay-hideempty", i18n.T("隐藏空列"), &hideEmpty, pal, func(v bool) {
					vc := view.Clone()
					ensureBoardConfig(&vc).HideEmptyCols = v
					if vc.Group != nil {
						vc.Group.HideEmpty = v
					}
					saveViewAndNotify(st, vc, opts)
				})

				// Explicit Field Bindings for Board slots.
				cardPropsAll := visibleNonTitleProps(db, &view)
				curAssignee := resolveBoardAssigneeProp(db, *bcfg)
				assigneeName := i18n.T("关闭")
				if curAssignee != nil {
					assigneeName = curAssignee.Name
				}
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("成员筛选字段")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					ab := ui.Button(assigneeName).Key("lay-bassignee").Style(s.Height(26), s.Padding(0, 8))
					ab.PopoverMenuButton(func(m *ui.Menu) {
						isNone := bcfg.AssigneePropID == database.PropBindNone || (curAssignee == nil && bcfg.AssigneePropID == "")
						m.Item(i18n.T("关闭")).Checked(isNone).OnClick(func() {
							vc := view.Clone()
							ensureBoardConfig(&vc).AssigneePropID = database.PropBindNone
							st.BoardAssigneeFilter.Set("")
							saveViewAndNotify(st, vc, opts)
						})
						if cands := assigneePropertiesOf(db); len(cands) > 0 {
							m.Separator()
							for _, p := range cands {
								cand := p
								m.Item(cand.Name).Checked(curAssignee != nil && curAssignee.ID == cand.ID && bcfg.AssigneePropID != database.PropBindNone).OnClick(func() {
									vc := view.Clone()
									ensureBoardConfig(&vc).AssigneePropID = cand.ID
									st.BoardAssigneeFilter.Set("")
									saveViewAndNotify(st, vc, opts)
								})
							}
						}
					}, dbGlassMenuBtnOptions())
				})

				curPri := resolveBoardPriorityProp(db, *bcfg, cardPropsAll)
				priName := i18n.T("关闭")
				if curPri != nil {
					priName = curPri.Name
				}
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("优先级徽标")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					pb := ui.Button(priName).Key("lay-bpri").Style(s.Height(26), s.Padding(0, 8))
					pb.PopoverMenuButton(func(m *ui.Menu) {
						appendColorPropMenuItems(m, db, curPri, bcfg.PriorityPropID, i18n.T("关闭"), opts.ReadOnly, func(propID string) {
							vc := view.Clone()
							ensureBoardConfig(&vc).PriorityPropID = propID
							saveViewAndNotify(st, vc, opts)
						}, nil)
					}, dbGlassMenuBtnOptions())
				})

				curBDate := resolveBoardDateProp(db, *bcfg, cardPropsAll)
				bDateName := i18n.T("关闭")
				if curBDate != nil {
					bDateName = curBDate.Name
				}
				curBDateID := bcfg.DatePropID
				if curBDateID == "" && curBDate != nil {
					curBDateID = curBDate.ID
				} else if curBDate == nil && curBDateID == "" {
					curBDateID = database.PropBindNone
				}
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("卡片日期字段")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					dbtn := ui.Button(bDateName).Key("lay-bdate").Style(s.Height(26), s.Padding(0, 8))
					dbtn.PopoverMenuButton(func(m *ui.Menu) {
						appendDatePropMenuItems(m, db, curBDateID, true, opts.ReadOnly, func(propID string) {
							vc := view.Clone()
							ensureBoardConfig(&vc).DatePropID = propID
							saveViewAndNotify(st, vc, opts)
						}, func() {
							addDefaultDateProperty(st, db, view, opts)
						})
					}, dbGlassMenuBtnOptions())
				})

			case database.ViewGallery:
				gcfg := ensureGalleryConfig(&view)
				cardSize := gcfg.CardSize
				if cardSize == "" {
					cardSize = "medium"
				}
				coverSrc := gcfg.CoverSource
				if coverSrc == "" {
					coverSrc = "cover"
				}
				fitImg := gcfg.FitImage
				showIcon := view.Gallery == nil || view.Gallery.ShowIcon

				renderCardSizeSelector("lay-gsize", cardSize, pal, func(sz string) {
					vc := view.Clone()
					ensureGalleryConfig(&vc).CardSize = sz
					saveViewAndNotify(st, vc, opts)
				})
				renderCoverSourceSelector("lay-gcover", db, coverSrc, pal, func(src string) {
					vc := view.Clone()
					ensureGalleryConfig(&vc).CoverSource = src
					saveViewAndNotify(st, vc, opts)
				})
				if coverSrc == "cover" || strings.HasPrefix(coverSrc, "prop:") {
					renderLayoutSwitch("lay-gfit", i18n.T("适应图片"), &fitImg, pal, func(v bool) {
						vc := view.Clone()
						ensureGalleryConfig(&vc).FitImage = v
						saveViewAndNotify(st, vc, opts)
					})
				}
				renderLayoutSwitch("lay-gicon", i18n.T("显示页面图标"), &showIcon, pal, func(v bool) {
					vc := view.Clone()
					ensureGalleryConfig(&vc).ShowIcon = v
					saveViewAndNotify(st, vc, opts)
				})

			case database.ViewList:
				ui.Row().Style(s.Gap(6)).Children(func() {
					ui.Button(i18n.T("设置分组…")).Key("lay-list-grp").Style(s.Height(26), s.Padding(0, 8)).OnClick(func() {
						st.LayoutOpen.Set(false)
						st.GroupOpen.Set(true)
					})
					ui.Button(i18n.T("管理属性…")).Key("lay-list-props").Style(s.Height(26), s.Padding(0, 8)).OnClick(func() {
						st.LayoutOpen.Set(false)
						st.PropsOpen.Set(true)
					})
				})

			case database.ViewCalendar:
				ccfg := ensureCalendarConfig(&view, db)
				resolvedDate, _, _ := resolveDateBinding(db, ccfg.DatePropID)
				curDateID := ccfg.DatePropID
				if curDateID == "" {
					curDateID = resolvedDate.ID
				}
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("日历日期属性")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					btn := ui.Button(resolvedDate.Name).Key("lay-cal-prop").Style(s.Height(26), s.Padding(0, 8))
					btn.PopoverMenuButton(func(m *ui.Menu) {
						appendDatePropMenuItems(m, db, curDateID, false, opts.ReadOnly, func(propID string) {
							vc := view.Clone()
							ensureCalendarConfig(&vc, db).DatePropID = propID
							saveViewAndNotify(st, vc, opts)
						}, func() {
							addDefaultDateProperty(st, db, view, opts)
						})
					}, dbGlassMenuBtnOptions())
				})

				resolvedColor := resolveColorProp(db, ccfg.ColorPropID)
				colorName := i18n.T("不按分类着色")
				if resolvedColor != nil {
					colorName = resolvedColor.Name
				}
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("分类着色")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					cbtn := ui.Button(colorName).Key("lay-cal-color").Style(s.Height(26), s.Padding(0, 8))
					cbtn.PopoverMenuButton(func(m *ui.Menu) {
						appendColorPropMenuItems(m, db, resolvedColor, ccfg.ColorPropID, i18n.T("不按分类着色"), opts.ReadOnly, func(propID string) {
							vc := view.Clone()
							ensureCalendarConfig(&vc, db).ColorPropID = propID
							saveViewAndNotify(st, vc, opts)
						}, func() {
							addDefaultStatusProperty(st, db, view, opts)
						})
					}, dbGlassMenuBtnOptions())
				})

				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("日历模式")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					ui.Row().Key("lay-cal-mode").Style(s.Wrap(true), s.Gap(3)).Children(func() {
						for _, m := range []struct{ id, label string }{
							{"day", i18n.T("日")},
							{"week", i18n.T("周")},
							{"month", i18n.T("月")},
							{"year", i18n.T("年")},
							{"agenda", i18n.T("日程")},
						} {
							cand := m
							btn := ui.Button(cand.label).Key(cand.id).Style(s.Height(24), s.Padding(0, 8))
							if ccfg.Mode == cand.id {
								btn.Style(s.Background(pal.AccentSoft)).Style(s.TextColor(pal.Accent))
							}
							btn.OnClick(func() {
								if ccfg.Mode != cand.id {
									vc := view.Clone()
									ensureCalendarConfig(&vc, db).Mode = cand.id
									saveViewAndNotify(st, vc, opts)
								}
							})
						}
					})
				})

				if ccfg.Mode == "year" {
					yMode := ccfg.YearMode
					if yMode == "" {
						yMode = "fixed-week"
					}
					ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text(i18n.T("年视图布局")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
						ui.Row().Key("lay-cal-ymode").Style(s.Gap(3)).Children(func() {
							for _, ym := range []struct{ id, label string }{
								{"fixed-week", i18n.T("按月对齐")},
								{"year-canvas", i18n.T("连续画布")},
							} {
								cand := ym
								btn := ui.Button(cand.label).Key(cand.id).Style(s.Height(24), s.Padding(0, 8))
								if yMode == cand.id {
									btn.Style(s.Background(pal.AccentSoft)).Style(s.TextColor(pal.Accent))
								}
								btn.OnClick(func() {
									if yMode != cand.id {
										vc := view.Clone()
										ensureCalendarConfig(&vc, db).YearMode = cand.id
										saveViewAndNotify(st, vc, opts)
									}
								})
							}
						})
					})
				}

				showSidebar := ccfg.ShowSidebar != nil && *ccfg.ShowSidebar
				renderLayoutSwitch("lay-cal-sidebar", i18n.T("显示侧边栏"), &showSidebar, pal, func(v bool) {
					vc := view.Clone()
					val := v
					ensureCalendarConfig(&vc, db).ShowSidebar = &val
					saveViewAndNotify(st, vc, opts)
				})

				showWknd := ccfg.ShowWeekends
				renderLayoutSwitch("lay-cal-wknd", i18n.T("显示周末"), &showWknd, pal, func(v bool) {
					vc := view.Clone()
					ensureCalendarConfig(&vc, db).ShowWeekends = v
					saveViewAndNotify(st, vc, opts)
				})

				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("每周起始日")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					ui.Row().Key("lay-cal-start").Style(s.Gap(3)).Children(func() {
						for _, ws := range []struct {
							day   int
							label string
						}{
							{1, i18n.T("周一")},
							{0, i18n.T("周日")},
						} {
							cand := ws
							btn := ui.Button(cand.label).Key(fmt.Sprintf("ws%d", cand.day)).Style(s.Height(24), s.Padding(0, 8))
							if ccfg.WeekStart == cand.day {
								btn.Style(s.Background(pal.AccentSoft)).Style(s.TextColor(pal.Accent))
							}
							btn.OnClick(func() {
								if ccfg.WeekStart != cand.day {
									vc := view.Clone()
									ensureCalendarConfig(&vc, db).WeekStart = cand.day
									saveViewAndNotify(st, vc, opts)
								}
							})
						}
					})
				})

			case database.ViewTimeline:
				tcfg := ensureTimelineConfig(&view, db)
				dateProps := datePropertiesOf(db)
				resolvedStart, _, _ := resolveDateBinding(db, tcfg.StartPropID)
				curStartID := tcfg.StartPropID
				if curStartID == "" {
					curStartID = resolvedStart.ID
				}
				epName := i18n.T("使用同一日期范围")
				for _, p := range dateProps {
					if p.ID == tcfg.EndPropID && tcfg.EndPropID != "" {
						epName = p.Name
					}
				}
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("开始日期属性")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					btn := ui.Button(resolvedStart.Name).Key("lay-tl-start").Style(s.Height(26), s.Padding(0, 8))
					btn.PopoverMenuButton(func(m *ui.Menu) {
						appendDatePropMenuItems(m, db, curStartID, false, opts.ReadOnly, func(propID string) {
							vc := view.Clone()
							ensureTimelineConfig(&vc, db).StartPropID = propID
							saveViewAndNotify(st, vc, opts)
						}, func() {
							addDefaultDateProperty(st, db, view, opts)
						})
					}, dbGlassMenuBtnOptions())
				})

				resolvedTLColor := resolveColorProp(db, tcfg.ColorPropID)
				tlColorName := i18n.T("不按属性着色")
				if resolvedTLColor != nil {
					tlColorName = resolvedTLColor.Name
				}
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("条形配色")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					cbtn := ui.Button(tlColorName).Key("lay-tl-color").Style(s.Height(26), s.Padding(0, 8))
					cbtn.PopoverMenuButton(func(m *ui.Menu) {
						appendColorPropMenuItems(m, db, resolvedTLColor, tcfg.ColorPropID, i18n.T("不按属性着色"), opts.ReadOnly, func(propID string) {
							vc := view.Clone()
							ensureTimelineConfig(&vc, db).ColorPropID = propID
							saveViewAndNotify(st, vc, opts)
						}, func() {
							addDefaultStatusProperty(st, db, view, opts)
						})
					}, dbGlassMenuBtnOptions())
				})
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("结束日期属性")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					btn := ui.Button(epName).Key("lay-tl-end").Style(s.Height(26), s.Padding(0, 8))
					btn.PopoverMenuButton(func(m *ui.Menu) {
						m.Item(i18n.T("使用同一日期范围")).Checked(tcfg.EndPropID == "").OnClick(func() {
							vc := view.Clone()
							ensureTimelineConfig(&vc, db).EndPropID = ""
							saveViewAndNotify(st, vc, opts)
						})
						m.Separator()
						for _, p := range dateProps {
							cand := p
							if cand.ID == tcfg.StartPropID {
								continue
							}
							m.Item(cand.Name).Checked(cand.ID == tcfg.EndPropID).OnClick(func() {
								vc := view.Clone()
								ensureTimelineConfig(&vc, db).EndPropID = cand.ID
								saveViewAndNotify(st, vc, opts)
							})
						}
					}, dbGlassMenuBtnOptions())
				})

				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("时间缩放")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					zLbl := timelineZoomLabel(tcfg.Zoom)
					zb := ui.Button(zLbl).Key("lay-tl-zoom").Style(s.Height(26), s.Padding(0, 8))
					zb.PopoverMenuButton(func(m *ui.Menu) {
						for _, z := range timelineZoomLevels() {
							cand := z
							m.Item(cand.label).Checked(tcfg.Zoom == cand.id).OnClick(func() {
								vc := view.Clone()
								ensureTimelineConfig(&vc, db).Zoom = cand.id
								saveViewAndNotify(st, vc, opts)
							})
						}
					}, dbGlassMenuBtnOptions())
				})

				showTbl := tcfg.ShowTable
				renderLayoutSwitch("lay-tl-tbl", i18n.T("显示左侧表格"), &showTbl, pal, func(v bool) {
					vc := view.Clone()
					ensureTimelineConfig(&vc, db).ShowTable = v
					saveViewAndNotify(st, vc, opts)
				})

			case database.ViewChart:
				chCfg := ensureChartConfig(&view, db)
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("图表类型")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					kLbl := chartKindLabel(chCfg.Kind)
					kb := ui.Button(kLbl).Key("lay-ch-kind").Style(s.Height(26), s.Padding(0, 8))
					kb.PopoverMenuButton(func(m *ui.Menu) {
						for _, ck := range chartKindsList() {
							cand := ck
							m.Item(cand.label).Checked(chCfg.Kind == cand.id).OnClick(func() {
								vc := view.Clone()
								ensureChartConfig(&vc, db).Kind = cand.id
								saveViewAndNotify(st, vc, opts)
							})
						}
					}, dbGlassMenuBtnOptions())
				})

				// X-axis property selector.
				xName := i18n.T("选择属性")
				var xProp *database.Property
				if xp, idx := db.PropertyByID(chCfg.XPropID); idx >= 0 {
					xProp = xp
					xName = xp.Name
				}
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("X 轴属性")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					xb := ui.Button(xName).Key("lay-ch-x").Style(s.Height(26), s.Padding(0, 8))
					xb.PopoverMenuButton(func(m *ui.Menu) {
						for _, p := range db.Properties {
							cand := p
							m.Item(cand.Name).Checked(cand.ID == chCfg.XPropID).OnClick(func() {
								vc := view.Clone()
								ensureChartConfig(&vc, db).XPropID = cand.ID
								saveViewAndNotify(st, vc, opts)
							})
						}
					}, dbGlassMenuBtnOptions())
				})

				if xProp != nil && (xProp.Type == database.PropDate || xProp.Type == database.PropCreatedTime || xProp.Type == database.PropEditedTime) {
					dateModes := []struct{ id, label string }{
						{"day", i18n.T("按天")},
						{"week", i18n.T("按周")},
						{"month", i18n.T("按月")},
						{"year", i18n.T("按年")},
					}
					dLbl := i18n.T("按月")
					for _, dm := range dateModes {
						if dm.id == chCfg.XDateBy {
							dLbl = dm.label
							break
						}
					}
					ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text(i18n.T("日期粒度")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
						dbtn := ui.Button(dLbl).Key("lay-ch-dateby").Style(s.Height(26), s.Padding(0, 8))
						dbtn.PopoverMenuButton(func(m *ui.Menu) {
							for _, dm := range dateModes {
								cand := dm
								m.Item(cand.label).Checked(chCfg.XDateBy == cand.id || (cand.id == "month" && chCfg.XDateBy == "")).OnClick(func() {
									vc := view.Clone()
									ensureChartConfig(&vc, db).XDateBy = cand.id
									saveViewAndNotify(st, vc, opts)
								})
							}
						}, dbGlassMenuBtnOptions())
					})
				}

				sortChoices := []struct{ id, label string }{
					{"manual", i18n.T("默认")},
					{"val_desc", i18n.T("数值降序")},
					{"val_asc", i18n.T("数值升序")},
					{"asc", i18n.T("名称升序")},
					{"desc", i18n.T("名称降序")},
				}
				sortLbl := i18n.T("默认")
				for _, sc := range sortChoices {
					if sc.id == chCfg.XSort {
						sortLbl = sc.label
						break
					}
				}
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("X 轴排序")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					sb := ui.Button(sortLbl).Key("lay-ch-xsort").Style(s.Height(26), s.Padding(0, 8))
					sb.PopoverMenuButton(func(m *ui.Menu) {
						for _, sc := range sortChoices {
							cand := sc
							m.Item(cand.label).Checked(chCfg.XSort == cand.id || (cand.id == "manual" && chCfg.XSort == "")).OnClick(func() {
								vc := view.Clone()
								ensureChartConfig(&vc, db).XSort = cand.id
								saveViewAndNotify(st, vc, opts)
							})
						}
					}, dbGlassMenuBtnOptions())
				})

				// Y-axis mode + numeric property selector.
				yModeLbl := i18n.T("记录数")
				if chCfg.YMode == "prop" {
					yModeLbl = i18n.T("属性聚合")
				}
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("Y 轴计算")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					yb := ui.Button(yModeLbl).Key("lay-ch-ymode").Style(s.Height(26), s.Padding(0, 8))
					yb.PopoverMenuButton(func(m *ui.Menu) {
						m.Item(i18n.T("记录数")).Checked(chCfg.YMode != "prop").OnClick(func() {
							vc := view.Clone()
							ensureChartConfig(&vc, db).YMode = "count"
							saveViewAndNotify(st, vc, opts)
						})
						m.Item(i18n.T("属性聚合")).Checked(chCfg.YMode == "prop").OnClick(func() {
							vc := view.Clone()
							cc := ensureChartConfig(&vc, db)
							cc.YMode = "prop"
							if cc.YPropID == "" {
								for _, p := range db.Properties {
									if p.Type == database.PropNumber {
										cc.YPropID = p.ID
										cc.YAgg = database.AggSum
										break
									}
								}
							}
							saveViewAndNotify(st, vc, opts)
						})
					}, dbGlassMenuBtnOptions())
				})

				if chCfg.YMode == "prop" {
					ypName := i18n.T("选择属性")
					if yp, idx := db.PropertyByID(chCfg.YPropID); idx >= 0 {
						ypName = yp.Name
					}
					ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text(i18n.T("Y 轴属性")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
						ypb := ui.Button(ypName).Key("lay-ch-yprop").Style(s.Height(26), s.Padding(0, 8))
						ypb.PopoverMenuButton(func(m *ui.Menu) {
							for _, p := range db.Properties {
								cand := p
								m.Item(cand.Name).Checked(cand.ID == chCfg.YPropID).OnClick(func() {
									vc := view.Clone()
									cc := ensureChartConfig(&vc, db)
									cc.YPropID = cand.ID
									if cand.Type == database.PropNumber && (cc.YAgg == "" || cc.YAgg == database.AggNone) {
										cc.YAgg = database.AggSum
									}
									saveViewAndNotify(st, vc, opts)
								})
							}
						}, dbGlassMenuBtnOptions())
					})

					aggLbl := aggregationLabel(chCfg.YAgg)
					if chCfg.YAgg == "" {
						aggLbl = i18n.T("求和")
					}
					ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text(i18n.T("聚合方式")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
						ab := ui.Button(aggLbl).Key("lay-ch-yagg").Style(s.Height(26), s.Padding(0, 8))
						ab.PopoverMenuButton(func(m *ui.Menu) {
							for _, a := range []database.AggregationType{
								database.AggSum, database.AggAverage, database.AggMedian,
								database.AggMin, database.AggMax, database.AggCountNotEmpty,
							} {
								cand := a
								m.Item(aggregationLabel(cand)).Checked(chCfg.YAgg == cand).OnClick(func() {
									vc := view.Clone()
									ensureChartConfig(&vc, db).YAgg = cand
									saveViewAndNotify(st, vc, opts)
								})
							}
						}, dbGlassMenuBtnOptions())
					})
				}

				if chCfg.Kind != "donut" {
					stkName := i18n.T("不堆叠")
					if sp, idx := db.PropertyByID(chCfg.StackPropID); idx >= 0 && chCfg.StackPropID != "" {
						stkName = sp.Name
					}
					ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text(i18n.T("堆叠分组")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
						sb := ui.Button(stkName).Key("lay-ch-stack").Style(s.Height(26), s.Padding(0, 8))
						sb.PopoverMenuButton(func(m *ui.Menu) {
							m.Item(i18n.T("不堆叠")).Checked(chCfg.StackPropID == "").OnClick(func() {
								vc := view.Clone()
								ensureChartConfig(&vc, db).StackPropID = ""
								saveViewAndNotify(st, vc, opts)
							})
							m.Separator()
							for _, p := range db.Properties {
								cand := p
								if cand.ID == chCfg.XPropID || cand.Type == database.PropTitle {
									continue
								}
								m.Item(cand.Name).Checked(cand.ID == chCfg.StackPropID).OnClick(func() {
									vc := view.Clone()
									ensureChartConfig(&vc, db).StackPropID = cand.ID
									saveViewAndNotify(st, vc, opts)
								})
							}
						}, dbGlassMenuBtnOptions())
					})
				}

				showVals := chCfg.ShowValues
				renderLayoutSwitch("lay-ch-vals", i18n.T("显示数值"), &showVals, pal, func(v bool) {
					vc := view.Clone()
					ensureChartConfig(&vc, db).ShowValues = v
					saveViewAndNotify(st, vc, opts)
				})
				showLeg := chCfg.ShowLegend
				renderLayoutSwitch("lay-ch-leg", i18n.T("显示图例"), &showLeg, pal, func(v bool) {
					vc := view.Clone()
					ensureChartConfig(&vc, db).ShowLegend = v
					saveViewAndNotify(st, vc, opts)
				})
				if chCfg.Kind == "line" {
					smooth := chCfg.Smooth
					renderLayoutSwitch("lay-ch-smooth", i18n.T("平滑曲线"), &smooth, pal, func(v bool) {
						vc := view.Clone()
						ensureChartConfig(&vc, db).Smooth = v
						saveViewAndNotify(st, vc, opts)
					})
				}
				if chCfg.Kind == "donut" {
					donut := chCfg.Donut
					renderLayoutSwitch("lay-ch-donut", i18n.T("环形样式"), &donut, pal, func(v bool) {
						vc := view.Clone()
						ensureChartConfig(&vc, db).Donut = v
						saveViewAndNotify(st, vc, opts)
					})
				}

			case database.ViewFeed:
				fcfg := ensureFeedConfig(&view)
				feedStatus := resolveFeedStatusProp(db, *fcfg)
				fsName := i18n.T("关闭")
				if feedStatus != nil {
					fsName = feedStatus.Name
				}
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("状态徽标")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					sb := ui.Button(fsName).Key("lay-fd-status").Style(s.Height(26), s.Padding(0, 8))
					sb.PopoverMenuButton(func(m *ui.Menu) {
						appendColorPropMenuItems(m, db, feedStatus, fcfg.StatusPropID, i18n.T("关闭"), opts.ReadOnly, func(propID string) {
							vc := view.Clone()
							ensureFeedConfig(&vc).StatusPropID = propID
							saveViewAndNotify(st, vc, opts)
						}, func() {
							addDefaultStatusProperty(st, db, view, opts)
						})
					}, dbGlassMenuBtnOptions())
				})

				feedDate := resolveFeedDateProp(db, *fcfg)
				fdName := i18n.T("关闭")
				fdID := fcfg.DatePropID
				if feedDate != nil {
					fdName = feedDate.Name
					if fdID == "" {
						fdID = feedDate.ID
					}
				} else if fdID == "" {
					fdID = database.PropBindNone
				}
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("时间徽标")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
					dbtn := ui.Button(fdName).Key("lay-fd-date").Style(s.Height(26), s.Padding(0, 8))
					dbtn.PopoverMenuButton(func(m *ui.Menu) {
						appendDatePropMenuItems(m, db, fdID, true, opts.ReadOnly, func(propID string) {
							vc := view.Clone()
							ensureFeedConfig(&vc).DatePropID = propID
							saveViewAndNotify(st, vc, opts)
						}, func() {
							addDefaultDateProperty(st, db, view, opts)
						})
					}, dbGlassMenuBtnOptions())
				})

				showEx := fcfg.ShowExcerpt
				showIm := fcfg.ShowImage
				compact := fcfg.Compact
				renderLayoutSwitch("lay-fd-ex", i18n.T("显示正文摘要"), &showEx, pal, func(v bool) {
					vc := view.Clone()
					ensureFeedConfig(&vc).ShowExcerpt = v
					saveViewAndNotify(st, vc, opts)
				})
				renderLayoutSwitch("lay-fd-img", i18n.T("显示封面图片"), &showIm, pal, func(v bool) {
					vc := view.Clone()
					ensureFeedConfig(&vc).ShowImage = v
					saveViewAndNotify(st, vc, opts)
				})
				renderLayoutSwitch("lay-fd-compact", i18n.T("紧凑模式"), &compact, pal, func(v bool) {
					vc := view.Clone()
					ensureFeedConfig(&vc).Compact = v
					saveViewAndNotify(st, vc, opts)
				})

			case database.ViewForm:
				fmcfg := ensureFormConfig(&view, db)
				cont := fmcfg.ContinueOnSubmit
				renderLayoutSwitch("lay-fm-cont", i18n.T("提交后继续填写"), &cont, pal, func(v bool) {
					vc := view.Clone()
					ensureFormConfig(&vc, db).ContinueOnSubmit = v
					saveViewAndNotify(st, vc, opts)
				})
				if !opts.ReadOnly {
					lbl := func() string {
						if st.FormEditMode.Get() {
							return i18n.T("返回填写表单")
						}
						return i18n.T("编辑表单配置")
					}
					ui.Button(lbl).Key("lay-fm-mode").Style(s.Height(26), s.Padding(0, 10)).OnClick(func() {
						st.FormEditMode.Set(!st.FormEditMode.Peek())
						st.LayoutOpen.Set(false)
					})
				}
			}

			ui.Box().Style(s.Height(1), s.Background(pal.Border))
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(i18n.T("条件着色")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
				lbl := i18n.T("设置规则")
				if len(view.Colors) > 0 {
					lbl = fmt.Sprintf("%s (%d)", i18n.T("已启用"), len(view.Colors))
				}
				ui.Button(lbl).Key("lay-colors").Style(s.Height(26), s.Padding(0, 10)).OnClick(func() {
					st.LayoutOpen.Set(false)
					st.ColorRulesOpen.Set(true)
				})
			})
		})
	})
}

func renderLayoutSwitch(key, label string, val *bool, pal Palette, onChange func(bool)) {
	ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		ui.Text(label).Style(s.FontSize(12.5), s.TextColor(pal.Text))
		toggleValue := ui.NewSignal(*val)
		sw := ui.Switch(toggleValue, "").Key(key).Label(label).OnChange(func() { *val = toggleValue.Peek() })
		sw.OnChange(func() {
			onChange(*val)
		})
	})
}

func renderCardSizeSelector(key, cur string, pal Palette, onPick func(string)) {
	ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		ui.Text(i18n.T("卡片尺寸")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
		ui.Row().Key(key).Style(s.Gap(3)).Children(func() {
			for _, sz := range []struct{ id, label string }{
				{"small", i18n.T("小")},
				{"medium", i18n.T("中")},
				{"large", i18n.T("大")},
			} {
				cand := sz
				btn := ui.Button(cand.label).Key(cand.id).Style(s.Height(24), s.Padding(0, 8))
				if cur == cand.id {
					btn.Style(s.Background(pal.AccentSoft)).Style(s.TextColor(pal.Accent))
				}
				btn.OnClick(func() {
					if cur != cand.id {
						onPick(cand.id)
					}
				})
			}
		})
	})
}

func renderCoverSourceSelector(key string, db *database.Database, cur string, pal Palette, onPick func(string)) {
	choices := []struct{ id, label string }{
		{"none", i18n.T("无预览")},
		{"cover", i18n.T("页面封面")},
		{"content", i18n.T("页面内容")},
	}
	if db != nil {
		for _, p := range db.Properties {
			if p.Type == database.PropFiles {
				choices = append(choices, struct{ id, label string }{
					id:    "prop:" + p.ID,
					label: p.Name,
				})
			}
		}
	}
	curLbl := i18n.T("页面封面")
	for _, ch := range choices {
		if ch.id == cur {
			curLbl = ch.label
			break
		}
	}
	ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		ui.Text(i18n.T("卡片预览")).Style(s.FontSize(12.5), s.TextColor(pal.Text))
		btn := ui.Button(curLbl).Key(key).Style(s.Height(26), s.Padding(0, 8))
		btn.PopoverMenuButton(func(m *ui.Menu) {
			for _, ch := range choices {
				cand := ch
				m.Item(cand.label).Checked(cur == cand.id).OnClick(func() {
					onPick(cand.id)
				})
			}
		}, dbGlassMenuBtnOptions())
	})
}

func creatablePropertyTypes() []database.PropertyType {
	return []database.PropertyType{
		database.PropText,
		database.PropNumber,
		database.PropSelect,
		database.PropMultiSelect,
		database.PropStatus,
		database.PropDate,
		database.PropCheckbox,
		database.PropURL,
		database.PropEmail,
		database.PropPhone,
		database.PropPerson,
		database.PropFiles,
		database.PropUniqueID,
		database.PropRelation,
		database.PropRollup,
		database.PropFormula,
	}
}

func defaultFilterOpFor(pt database.PropertyType) database.FilterOp {
	switch pt {
	case database.PropNumber:
		return database.OpEquals
	case database.PropCheckbox:
		return database.OpChecked
	case database.PropSelect, database.PropStatus:
		return database.OpEquals
	case database.PropMultiSelect, database.PropFiles, database.PropPerson, database.PropRelation:
		return database.OpContainsAny
	case database.PropDate, database.PropCreatedTime, database.PropEditedTime:
		return database.OpDateIs
	default:
		return database.OpContains
	}
}

func filterOpsForType(pt database.PropertyType) []database.FilterOp {
	switch pt {
	case database.PropNumber:
		return []database.FilterOp{
			database.OpEquals, database.OpNotEquals,
			database.OpGT, database.OpGTE, database.OpLT, database.OpLTE,
			database.OpIsEmpty, database.OpIsNotEmpty,
		}
	case database.PropCheckbox:
		return []database.FilterOp{database.OpChecked, database.OpUnchecked}
	case database.PropStatus:
		return []database.FilterOp{
			database.OpEquals, database.OpNotEquals,
			database.OpStatusGroupIs, database.OpStatusGroupNot,
			database.OpIsEmpty, database.OpIsNotEmpty,
		}
	case database.PropSelect:
		return []database.FilterOp{
			database.OpEquals, database.OpNotEquals,
			database.OpIsEmpty, database.OpIsNotEmpty,
		}
	case database.PropMultiSelect, database.PropFiles, database.PropPerson, database.PropRelation:
		return []database.FilterOp{
			database.OpContainsAny, database.OpContainsAll, database.OpNotContainsAny,
			database.OpIsEmpty, database.OpIsNotEmpty,
		}
	case database.PropDate, database.PropCreatedTime, database.PropEditedTime:
		return []database.FilterOp{
			database.OpDateIs, database.OpDateBefore, database.OpDateAfter,
			database.OpDateOnOrBefore, database.OpDateOnOrAfter, database.OpDateWithin,
			database.OpIsEmpty, database.OpIsNotEmpty,
		}
	case database.PropFormula, database.PropRollup:
		return []database.FilterOp{
			database.OpEquals, database.OpNotEquals,
			database.OpContains, database.OpNotContains,
			database.OpGT, database.OpGTE, database.OpLT, database.OpLTE,
			database.OpIsEmpty, database.OpIsNotEmpty,
		}
	default:
		return []database.FilterOp{
			database.OpContains, database.OpNotContains,
			database.OpEquals, database.OpNotEquals,
			database.OpStartsWith, database.OpEndsWith,
			database.OpIsEmpty, database.OpIsNotEmpty,
		}
	}
}

func filterOpLabel(op database.FilterOp) string {
	switch op {
	case database.OpIsEmpty:
		return i18n.T("为空")
	case database.OpIsNotEmpty:
		return i18n.T("不为空")
	case database.OpEquals:
		return i18n.T("等于")
	case database.OpNotEquals:
		return i18n.T("不等于")
	case database.OpContains:
		return i18n.T("包含")
	case database.OpNotContains:
		return i18n.T("不包含")
	case database.OpStartsWith:
		return i18n.T("开头为")
	case database.OpEndsWith:
		return i18n.T("结尾为")
	case database.OpGT:
		return i18n.T("大于")
	case database.OpGTE:
		return i18n.T("大于等于")
	case database.OpLT:
		return i18n.T("小于")
	case database.OpLTE:
		return i18n.T("小于等于")
	case database.OpChecked:
		return i18n.T("已勾选")
	case database.OpUnchecked:
		return i18n.T("未勾选")
	case database.OpContainsAny:
		return i18n.T("包含任一")
	case database.OpContainsAll:
		return i18n.T("包含全部")
	case database.OpNotContainsAny:
		return i18n.T("不包含")
	case database.OpStatusGroupIs:
		return i18n.T("状态组为")
	case database.OpStatusGroupNot:
		return i18n.T("状态组不为")
	case database.OpDateIs:
		return i18n.T("日期为")
	case database.OpDateBefore:
		return i18n.T("早于")
	case database.OpDateAfter:
		return i18n.T("晚于")
	case database.OpDateOnOrBefore:
		return i18n.T("不晚于")
	case database.OpDateOnOrAfter:
		return i18n.T("不早于")
	case database.OpDateWithin:
		return i18n.T("在范围内")
	default:
		return string(op)
	}
}

type orderedPropItem struct {
	vp   database.ViewProperty
	prop database.Property
}

func orderedViewProperties(db *database.Database, view *database.ViewConfig) []orderedPropItem {
	var out []orderedPropItem
	seen := make(map[string]bool, len(db.Properties))
	if view != nil {
		for _, vp := range view.Properties {
			if p, idx := db.PropertyByID(vp.PropertyID); idx >= 0 && !seen[p.ID] {
				seen[p.ID] = true
				out = append(out, orderedPropItem{vp: vp, prop: *p})
			}
		}
	}
	for _, p := range db.Properties {
		if !seen[p.ID] {
			seen[p.ID] = true
			out = append(out, orderedPropItem{
				vp:   database.ViewProperty{PropertyID: p.ID, Visible: true, Width: p.Width, Wrap: p.Wrap},
				prop: p,
			})
		}
	}
	return out
}

func extractViewProps(items []orderedPropItem) []database.ViewProperty {
	out := make([]database.ViewProperty, len(items))
	for i, it := range items {
		out[i] = it.vp
	}
	return out
}
