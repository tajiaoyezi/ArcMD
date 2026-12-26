package dbview

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uimenu"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func colorRuleUsesTextInput(op database.FilterOp) bool {
	return op != database.OpIsEmpty && op != database.OpIsNotEmpty &&
		op != database.OpChecked && op != database.OpUnchecked
}

func colorRulesPopoverStructureKey(st *State) string {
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
		b.WriteByte('\x00')
	}
	fmt.Fprintf(&b, "|n=%d|", len(view.Colors))
	for _, cr := range view.Colors {
		b.WriteString(cr.ID)
		b.WriteByte('\x1f')
		b.WriteString(cr.Color)
		if len(cr.Filter.Rules) > 0 {
			r := cr.Filter.Rules[0]
			propID := r.PropertyID
			var propType database.PropertyType
			if p, idx := db.PropertyByID(propID); idx >= 0 {
				propType = p.Type
			} else if len(db.Properties) > 0 {
				propID = db.Properties[0].ID
				propType = db.Properties[0].Type
			}
			b.WriteByte('\x1f')
			b.WriteString(r.ID)
			b.WriteByte('\x1f')
			b.WriteString(propID)
			b.WriteByte('\x1f')
			b.WriteString(string(propType))
			b.WriteByte('\x1f')
			b.WriteString(string(r.Op))
		}
		b.WriteByte('\x00')
	}
	return b.String()
}

func parseColorRuleDraft(propType database.PropertyType, draft string) database.Value {
	raw := strings.TrimSpace(draft)
	if raw == "" {
		return database.EmptyValue()
	}
	if propType == database.PropNumber || propType == database.PropFormula || propType == database.PropRollup {
		if n, err := strconv.ParseFloat(raw, 64); err == nil {
			return database.NumberValue(n)
		}
	}
	return database.TextValue(raw)
}

func colorRulesPopover(
	anchor ui.Element,
	st *State,
	trackRev func(),
	opts Options,
	pal Palette,
) {
	styledPopover("pop-colors", anchor, st.ColorRulesOpen, pal, func() {
		ui.OnCleanup(func() {
			clear(st.ColorRuleDrafts)
		})
		mutateColors := func(fn func(colors []database.ColorRule) ([]database.ColorRule, bool)) {
			cur := st.ActiveView()
			if cur == nil {
				return
			}
			next := make([]database.ColorRule, len(cur.Colors))
			for i, cr := range cur.Colors {
				next[i] = cr.Clone()
			}
			updated, changed := fn(next)
			if !changed {
				return
			}
			cur.Colors = updated
			saveViewAndNotify(st, *cur, opts)
		}

		ui.DynamicOn(func() string {
			trackRev()
			return colorRulesPopoverStructureKey(st)
		}, func(string) {
			db := st.Store.SchemaSnapshot()
			if db == nil {
				return
			}
			view := st.activeViewFrom(db)
			if view == nil {
				return
			}

			ui.Column().Key("colors-box").Style(s.Width(392), s.Gap(8), s.Padding(8)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(i18n.T("条件着色规则")).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(pal.Text))
					if len(view.Colors) > 0 {
						ui.Button(i18n.T("清空")).Key("clr-clear").Style(s.Height(24), s.Padding(0, 8)).OnClick(func() {
							clear(st.ColorRuleDrafts)
							mutateColors(func(colors []database.ColorRule) ([]database.ColorRule, bool) {
								if len(colors) == 0 {
									return colors, false
								}
								return nil, true
							})
						})
					}
				})

				if len(view.Colors) == 0 {
					ui.Text(i18n.T("按条件自动高亮行或卡片背景颜色。")).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.Padding(4, 2))
				} else {
					ui.ScrollView().Key("colors-scroll").Style(s.MaxHeight(280)).Children(func() {
						ui.Column().Style(s.Gap(6)).Children(func() {
							for i, rule := range view.Colors {
								idx := i
								cur := rule
								ruleID := cur.ID
								var r database.FilterRule
								if len(cur.Filter.Rules) > 0 {
									r = cur.Filter.Rules[0]
								} else if len(db.Properties) > 0 {
									r = database.FilterRule{
										ID:         "r_" + database.NewID()[:4],
										PropertyID: db.Properties[0].ID,
										Op:         defaultFilterOpFor(db.Properties[0].Type),
									}
								}
								if len(db.Properties) == 0 {
									continue
								}
								prop := db.Properties[0]
								if p, pIdx := db.PropertyByID(r.PropertyID); pIdx >= 0 {
									prop = *p
								}
								filterRuleID := r.ID
								propID := prop.ID
								propType := prop.Type
								curOp := r.Op

								ui.Column().Key("cr:"+ruleID).Style(s.Padding(6, 8), s.Radius(7), s.Background(pal.Surface), s.BorderWidth(1), s.BorderColor(pal.Border), s.Gap(6)).Children(func() {
									ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
										// Color swatch dropdown.
										cBtn := ui.ButtonBase().Key("col").Style(s.Height(26), s.Padding(0, 8), s.Radius(5), s.Background(pal.Paper), s.BorderWidth(1), s.BorderColor(pal.Border), s.Gap(5), s.Align(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleMenuButton).Label(i18n.T("高亮颜色") + ": " + colorLabel(cur.Color))
										cBtn.Children(func() {
											ui.Box().Style(s.Width(9), s.Height(9)).Style(s.Radius(4.5), s.Background(StatusDotColor(pal.Dark, cur.Color)), s.NoShrink(true))
											ui.Text(colorLabel(cur.Color)).Style(s.FontSize(11.5), s.TextColor(pal.Text), s.SingleLine(true))
										})
										cBtn.PopoverMenuButton(func(m *ui.Menu) {
											for _, cn := range database.OptionColors {
												if cn == "default" {
													continue
												}
												cand := cn
												m.Item(colorLabel(cand)).Checked(cur.Color == cand).OnClick(func() {
													mutateColors(func(colors []database.ColorRule) ([]database.ColorRule, bool) {
														for j := range colors {
															if colors[j].ID == ruleID {
																if colors[j].Color == cand {
																	return colors, false
																}
																colors[j].Color = cand
																return colors, true
															}
														}
														return colors, false
													})
												})
											}
										}, dbGlassMenuBtnOptions())

										// Property picker.
										pBtn := ui.Button(prop.Name).Key("prop").Style(s.Height(26), s.Padding(0, 8))
										pBtn.PopoverMenuButton(func(m *ui.Menu) {
											for _, p := range db.Properties {
												cand := p
												m.Item(cand.Name).Checked(cand.ID == propID).OnClick(func() {
													delete(st.ColorRuleDrafts, ruleID)
													mutateColors(func(colors []database.ColorRule) ([]database.ColorRule, bool) {
														for j := range colors {
															if colors[j].ID == ruleID {
																colors[j].Filter.Conjunction = "and"
																colors[j].Filter.Rules = []database.FilterRule{{
																	ID:         filterRuleID,
																	PropertyID: cand.ID,
																	Op:         defaultFilterOpFor(cand.Type),
																}}
																return colors, true
															}
														}
														return colors, false
													})
												})
											}
										}, dbGlassMenuBtnOptions())

										// Operator picker.
										ops := filterOpsForType(propType)
										if propType == database.PropFormula || propType == database.PropRollup {
											ops = []database.FilterOp{
												database.OpEquals, database.OpNotEquals,
												database.OpContains, database.OpNotContains,
												database.OpGT, database.OpGTE, database.OpLT, database.OpLTE,
												database.OpIsEmpty, database.OpIsNotEmpty,
											}
										}
										opBtn := ui.Button(filterOpLabel(curOp)).Key("op").Style(s.Height(26), s.Padding(0, 8))
										opBtn.PopoverMenuButton(func(m *ui.Menu) {
											for _, cand := range ops {
												co := cand
												m.Item(filterOpLabel(co)).Checked(curOp == co).OnClick(func() {
													mutateColors(func(colors []database.ColorRule) ([]database.ColorRule, bool) {
														for j := range colors {
															if colors[j].ID == ruleID {
																var liveVal database.Value
																if len(colors[j].Filter.Rules) > 0 {
																	liveVal = colors[j].Filter.Rules[0].Value.Clone()
																}
																colors[j].Filter.Conjunction = "and"
																colors[j].Filter.Rules = []database.FilterRule{{
																	ID:         filterRuleID,
																	PropertyID: propID,
																	Op:         co,
																	Value:      liveVal,
																}}
																return colors, true
															}
														}
														return colors, false
													})
												})
											}
										}, dbGlassMenuBtnOptions())

										ui.Spacer()

										if idx > 0 {
											up := ui.Box().Key("up").Style(s.Width(22), s.Height(22)).Style(s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
												Role(ui.RoleButton).Label(i18n.T("上移"))
											up.Style(s.Hover(s.Background(pal.RowHover)))
											up.Children(func() {
												ui.Icon(iconArrowUp).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
											})
											up.OnClick(func() {
												mutateColors(func(colors []database.ColorRule) ([]database.ColorRule, bool) {
													for j := range colors {
														if colors[j].ID == ruleID && j > 0 {
															colors[j-1], colors[j] = colors[j], colors[j-1]
															return colors, true
														}
													}
													return colors, false
												})
											})
										}

										del := ui.Box().Key("del").Style(s.Width(22), s.Height(22)).Style(s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
											Role(ui.RoleButton).Label(i18n.T("移除"))
										del.Style(s.Hover(s.Background(pal.RowHover)))
										del.Children(func() {
											ui.Icon(iconX).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
										})
										del.OnClick(func() {
											delete(st.ColorRuleDrafts, ruleID)
											mutateColors(func(colors []database.ColorRule) ([]database.ColorRule, bool) {
												for j := range colors {
													if colors[j].ID == ruleID {
														return slices.Delete(colors, j, j+1), true
													}
												}
												return colors, false
											})
										})
									})

									// Condition value input when op takes an argument.
									if colorRuleUsesTextInput(curOp) {
										slot := formDraftPtr(st.ColorRuleDrafts, ruleID)
										if *slot == "" && !r.Value.IsEmpty() {
											*slot = r.Value.PlainString()
										}
										draftSig := ui.NewSignal(*slot)
										lastApplied := r.Value.PlainString()
										in := uimenu.BoundTextInput(draftSig)
										in.Key("crval:"+ruleID).
											Placeholder(i18n.T("条件匹配值…")).Label(fmt.Sprintf("%s: %s", i18n.T("条件匹配值"), ruleID)).
											Style(s.Height(28), s.Padding(2, 8), s.Radius(6), s.Background(pal.Paper), s.BorderWidth(1), s.BorderColor(pal.Border), s.TextColor(pal.Text))

										// Reflect external updates (such as Undo/Redo) into the bound input while
										// leaving in-progress user drafts intact.
										ui.Effect(func() {
											trackRev()
											curView := st.ActiveView()
											if curView == nil {
												return
											}
											for _, cr := range curView.Colors {
												if cr.ID == ruleID {
													var storeVal string
													if len(cr.Filter.Rules) > 0 {
														storeVal = cr.Filter.Rules[0].Value.PlainString()
													}
													if storeVal != lastApplied {
														lastApplied = storeVal
														*slot = storeVal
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
											*slot = draft
											val := parseColorRuleDraft(propType, draft)
											lastApplied = val.PlainString()
											mutateColors(func(colors []database.ColorRule) ([]database.ColorRule, bool) {
												for j := range colors {
													if colors[j].ID != ruleID {
														continue
													}
													if len(colors[j].Filter.Rules) > 0 &&
														colors[j].Filter.Rules[0].PropertyID == propID &&
														colors[j].Filter.Rules[0].Op == curOp &&
														colors[j].Filter.Rules[0].Value.Equal(val) {
														return colors, false
													}
													colors[j].Filter.Conjunction = "and"
													colors[j].Filter.Rules = []database.FilterRule{{
														ID:         filterRuleID,
														PropertyID: propID,
														Op:         curOp,
														Value:      val,
													}}
													return colors, true
												}
												return colors, false
											})
										}
										in.OnChange(saveDraft)
										in.OnSubmit(saveDraft)
									}
								})
							}
						})
					})
				}

				if !opts.ReadOnly && len(db.Properties) > 0 {
					ui.Button("+ "+i18n.T("添加着色规则")).Key("cr-add").Style(s.Height(28), s.Padding(0, 10)).OnClick(func() {
						curDB := st.Store.SchemaSnapshot()
						if curDB == nil || len(curDB.Properties) == 0 {
							return
						}
						p := curDB.Properties[0]
						defVal := database.EmptyValue()
						for _, cand := range curDB.Properties {
							if cand.Type == database.PropStatus || cand.Type == database.PropSelect {
								p = cand
								if len(cand.Options) > 0 {
									defVal = database.TextValue(cand.Options[0].Name)
								}
								break
							}
						}
						mutateColors(func(colors []database.ColorRule) ([]database.ColorRule, bool) {
							nextCol := database.OptionColors[1+(len(colors)%(len(database.OptionColors)-1))]
							colors = append(colors, database.ColorRule{
								ID:    "cr_" + database.NewID()[:6],
								Color: nextCol,
								Filter: database.FilterGroup{
									Conjunction: "and",
									Rules: []database.FilterRule{{
										ID:         "r_" + database.NewID()[:6],
										PropertyID: p.ID,
										Op:         defaultFilterOpFor(p.Type),
										Value:      defVal,
									}},
								},
							})
							return colors, true
						})
					})
				}
			})
		})
	})
}
