package dbview

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uimenu"
	"github.com/Ciao1019/ArcMD/internal/uiscroll"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func formView(
	st *State,
	view database.ViewConfig,
	db *database.Database,
	res *database.QueryResult,
	opts Options,
	pal Palette,
) {
	_ = view
	_ = db
	_ = res
	formViewLive(st, func() {}, opts, pal)
}

func formViewLive(
	st *State,
	trackRev func(),
	opts Options,
	pal Palette,
) {
	db := st.Store.SchemaSnapshot()
	if db == nil {
		return
	}
	view := st.activeViewFrom(db)
	if view == nil {
		return
	}
	ensureFormDraftState(st, *view, db)

	ui.DynamicOn(func() bool { return st.FormEditMode.Get() && !opts.ReadOnly }, func(editMode bool) {
		var formScroll ui.Element
		ui.Column().Key("form-scroll-wrap").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
			formScroll = ui.ScrollView().Key("form-scroll").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.PaddingEnd(uiscroll.Gutter))
			uiscroll.Attach(formScroll, uiscroll.Options{Vertical: true, Track: st.FormScroll})
		})
		formScroll.Children(func() {
			ui.Column().Key("form-center").Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(20, 22, 32, 22)).Children(func() {
				ui.Column().Key("form-shell").Style(style.Width(640), style.MaxWidth(style.Percent(100)), style.Gap(12)).Children(func() {
					if !opts.ReadOnly {
						ui.Row().Key("form-mode-bar").Style(style.Justify(style.End)).Children(func() {
							ui.Row().Style(style.Gap(2), style.Padding(2), style.Radius(7), style.Background(pal.Surface)).Children(func() {
								for _, m := range []struct {
									edit  bool
									label string
								}{
									{false, i18n.T("填写表单")},
									{true, i18n.T("编辑表单")},
								} {
									cand := m
									active := editMode == cand.edit
									btn := ui.ButtonBase().Key("fm:"+cand.label).Style(style.Height(26), style.Padding(0, 10), style.Radius(5), style.Align(style.Center), style.Cursor(style.CursorPointer)).Focusable().
										Role(ui.RoleTab).AccessSelected(active).Label(cand.label)
									if active {
										btn.Style(style.Background(pal.Paper)).Style(style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: pal.ShadowEdge}))
									} else {
										btn.Style(style.Hover(style.Background(pal.RowHover)))
									}
									btn.Children(func() {
										ink := pal.TextMuted
										if active {
											ink = pal.Text
										}
										ui.Text(cand.label).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(ink), style.SingleLine(true))
									})
									btn.OnClick(func() {
										if st.FormEditMode.Peek() != cand.edit {
											st.FormEditMode.Set(cand.edit)
										}
									})
								}
							})
						})
					}

					if editMode {
						renderFormBuilderCard(st, trackRev, opts, pal)
						return
					}

					type fillRevKey struct {
						rev   uint64
						reset uint64
					}
					ui.DynamicOn(func() fillRevKey {
						trackRev()
						return fillRevKey{rev: st.Store.Revision(), reset: st.formReset.Get()}
					}, func(fillRevKey) {
						curDB := st.Store.SchemaSnapshot()
						if curDB == nil {
							return
						}
						curView := st.activeViewFrom(curDB)
						if curView == nil {
							return
						}
						vc := curView.Clone()
						fcfg := ensureFormConfig(&vc, curDB)
						fields := resolvedFormFields(curDB, fcfg)
						renderFormFillCard(st, vc, curDB, *fcfg, fields, opts, pal)
					})
				})
			})
		})
	})
}

func formDraftPtr(m map[string]*string, key string) *string {
	if p := m[key]; p != nil {
		return p
	}
	p := new(string)
	m[key] = p
	return p
}

func formDraftVal(m map[string]*string, key string) string {
	if p := m[key]; p != nil {
		return *p
	}
	return ""
}

func setFormDraftVal(m map[string]*string, key, val string) {
	*formDraftPtr(m, key) = val
}

func ensureFormDraftState(st *State, view database.ViewConfig, db *database.Database) {
	if st.FormDraft == nil {
		st.FormDraft = make(map[string]database.Value)
	}
	if st.FormTextDrafts == nil {
		st.FormTextDrafts = make(map[string]*string)
	}
	if st.FormDateEndDrafts == nil {
		st.FormDateEndDrafts = make(map[string]*string)
	}
	if st.FormErrors == nil {
		st.FormErrors = make(map[string]string)
	}
	if st.FormViewID == view.ID {
		return
	}
	st.FormViewID = view.ID
	st.FormSubmittedTitle.Set("")
	st.FormLastRecordID = ""
	resetFormInputs(st, view.Form, db)
	if view.Form != nil {
		st.FormTitleDraft = view.Form.Title
		st.FormDescDraft = view.Form.Description
		st.FormSubmitTextDraft = view.Form.SubmitText
	} else if db != nil {
		st.FormTitleDraft = db.Title
		st.FormDescDraft = ""
		st.FormSubmitTextDraft = i18n.T("提交")
	}
}

func resetFormInputs(st *State, fcfg *database.FormViewConfig, db *database.Database) {
	clear(st.FormDraft)
	for _, p := range st.FormTextDrafts {
		if p != nil {
			*p = ""
		}
	}
	for _, p := range st.FormDateEndDrafts {
		if p != nil {
			*p = ""
		}
	}
	clear(st.FormErrors)
	if fcfg == nil || db == nil {
		return
	}
	for _, f := range fcfg.Fields {
		if f.Default == nil || f.Default.IsEmpty() {
			continue
		}
		prop, idx := db.PropertyByID(f.PropertyID)
		if idx < 0 {
			continue
		}
		switch prop.Type {
		case database.PropCheckbox, database.PropSelect, database.PropStatus, database.PropMultiSelect:
			st.FormDraft[prop.ID] = f.Default.Clone()
		case database.PropDate:
			setFormDraftVal(st.FormTextDrafts, prop.ID, f.Default.Date.Start)
			setFormDraftVal(st.FormDateEndDrafts, prop.ID, f.Default.Date.End)
		default:
			setFormDraftVal(st.FormTextDrafts, prop.ID, f.Default.PlainString())
		}
	}
}

func resolvedFormFields(db *database.Database, fcfg *database.FormViewConfig) []database.FormFieldConfig {
	if db == nil {
		return nil
	}
	var out []database.FormFieldConfig
	seen := make(map[string]bool, len(db.Properties))
	if fcfg != nil {
		for _, f := range fcfg.Fields {
			if p, idx := db.PropertyByID(f.PropertyID); idx >= 0 && isFormEditableProp(p.Type) && !seen[p.ID] {
				seen[p.ID] = true
				cf := f
				if p.Type == database.PropTitle {
					cf.Required = true
					cf.Hidden = false
				}
				out = append(out, cf)
			}
		}
	}
	for _, p := range db.Properties {
		if !isFormEditableProp(p.Type) || seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		out = append(out, database.FormFieldConfig{
			PropertyID: p.ID,
			Required:   p.Type == database.PropTitle,
		})
	}
	return out
}

func renderFormFillCard(
	st *State,
	view database.ViewConfig,
	db *database.Database,
	fcfg database.FormViewConfig,
	fields []database.FormFieldConfig,
	opts Options,
	pal Palette,
) {
	title := strings.TrimSpace(fcfg.Title)
	if title == "" {
		title = db.Title
	}
	submitText := strings.TrimSpace(fcfg.SubmitText)
	if submitText == "" {
		submitText = i18n.T("提交")
	}

	ui.Column().Key("form-card").Style(style.Padding(24, 28), style.Radius(14), style.Background(pal.Paper), style.BorderWidth(1), style.BorderColor(pal.Border), style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 10, Spread: -2, Color: pal.ShadowEdge}), style.Gap(16)).Children(func() {
		// Form Title + Description.
		ui.Column().Key("form-hdr").Style(style.Gap(6)).Children(func() {
			ui.Text(title).Style(style.FontSize(20), style.FontWeight(700), style.TextColor(pal.Text))
			if desc := strings.TrimSpace(fcfg.Description); desc != "" {
				ui.Text(desc).Style(style.FontSize(13), style.LineHeight(1.5), style.TextColor(pal.TextMuted))
			}
		})

		// Submission Confirmation Banner.
		ui.DynamicOn(st.FormSubmittedTitle.Get, func(title string) {
			if title == "" {
				return
			}
			okBg, okFg := TagColors(pal.Dark, "green")
			ui.Row().Key("form-done-banner").Style(style.Padding(10, 12), style.Radius(9), style.Background(okBg), style.Gap(8), style.Align(style.Center)).
				Style(style.Of(ui.Animate(&ui.Transition{Animation: dbSpringSnappy, Colors: true, ExitDuration: 120 * time.Millisecond, Opacity: true, Pose: true}), style.Enter(style.Y(-6), style.Scale(0.98), style.Opacity(0)), style.Exit(style.Y(-4), style.Scale(0.98), style.Opacity(0)))).Children(func() {
				ui.Icon(iconCheck).Style(style.FontSize(14), style.TextColor(okFg))
				ui.Textf(i18n.T("已提交「%s」"), title).
					Style(style.FontSize(13), style.FontWeight(500), style.TextColor(okFg), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				if opts.OnOpenRecord != nil && st.FormLastRecordID != "" {
					if rec := st.Store.Record(st.FormLastRecordID); rec != nil {
						ui.Button(i18n.T("查看记录")).Key("form-view-rec").Style(style.Height(24), style.Padding(0, 8)).OnClick(func() {
							opts.OnOpenRecord(rec, resolveCardOpenMode(view))
						})
					}
				}
				ui.Button(i18n.T("关闭")).Key("form-done-close").Style(style.Height(24), style.Padding(0, 8)).OnClick(func() {
					st.FormSubmittedTitle.Set("")
				})
			})
		})

		ui.Box().Style(style.Height(1), style.Background(pal.Border))

		// Visible Form Fields.
		for _, fld := range fields {
			if fld.Hidden {
				continue
			}
			prop, idx := db.PropertyByID(fld.PropertyID)
			if idx < 0 {
				continue
			}
			renderFormFieldInput(st, *prop, fld, opts, pal)
		}

		// Optional Body Note.
		ui.Column().Key("ff-body-box").Style(style.Gap(6)).Children(func() {
			ui.Text(i18n.T("正文内容")).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(pal.Text))
			uimenu.TextArea(formDraftPtr(st.FormTextDrafts, "_body")).
				Placeholder(i18n.T("可选补充正文（Markdown）…")).Key("ff-body").Style(style.MinHeight(88), style.Padding(8, 10), style.Radius(7), style.Background(pal.Surface), style.BorderWidth(1), style.BorderColor(pal.Border), style.TextColor(pal.Text)).
				Label(i18n.T("正文内容")).Disabled(opts.ReadOnly)
		})

		if !opts.ReadOnly {
			ui.Row().Key("form-actions").Style(style.Gap(8), style.Justify(style.End), style.Padding(6, 0, 0, 0)).Children(func() {
				ui.Button(i18n.T("清空")).Key("form-reset").Style(style.Height(32), style.Padding(0, 14)).OnClick(func() {
					resetFormInputs(st, &fcfg, db)
					st.formReset.Set(st.formReset.Peek() + 1)
					st.FormSubmittedTitle.Set("")
				})
				ui.PrimaryButton(submitText).Key("form-submit").Style(style.Height(32), style.Padding(0, 18)).OnClick(func() {
					submitDatabaseForm(st, db, fcfg, fields, opts)
				})
			})
		}
	})
}

func renderFormFieldInput(
	st *State,
	prop database.Property,
	fld database.FormFieldConfig,
	opts Options,
	pal Palette,
) {
	lbl := strings.TrimSpace(fld.Label)
	if lbl == "" {
		lbl = prop.Name
	}
	errMsg := func() string { st.formValidation.Get(); return st.FormErrors[prop.ID] }
	borderCol := func() style.Color {
		if errMsg() != "" {
			return pal.Danger
		}
		return pal.Border
	}
	clearError := func() {
		if _, ok := st.FormErrors[prop.ID]; ok {
			delete(st.FormErrors, prop.ID)
			st.formValidation.Set(st.formValidation.Peek() + 1)
		}
	}

	ui.Column().Key("ff-box:" + prop.ID).Style(style.Gap(6)).Children(func() {
		ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
			ui.Icon(PropertyIcon(prop.Type)).Style(style.FontSize(12.5), style.TextColor(pal.TextMuted))
			ui.Text(lbl).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(pal.Text), style.SingleLine(true))
			if fld.Required {
				ui.Text("*").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(pal.Danger), style.NoWrap(true))
			}
		})
		if help := strings.TrimSpace(fld.Help); help != "" {
			ui.Text(help).Style(style.FontSize(11.5), style.TextColor(pal.TextMuted))
		}

		switch prop.Type {
		case database.PropCheckbox:
			val := st.FormDraft[prop.ID]
			checked := val.Kind == database.ValBool && val.Bool
			row := ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				checkboxValue := ui.NewSignal(checked)
				cb := ui.CheckboxBase(checkboxValue).OnChange(func() { checked = checkboxValue.Peek() }).Key("ff-chk:"+prop.ID).Style(style.Width(18), style.Height(18)).Style(style.Radius(4), style.Align(style.Center), style.Justify(style.Center)).
					Disabled(opts.ReadOnly).Label(lbl)
				if !opts.ReadOnly {
					cb.Style(style.Cursor(style.CursorPointer))
				}
				cb.Draw(func(p *ui.Painter, r ui.Rect) {
					if checked {
						p.Fill(r, pal.Accent, 4)
						p.Icon(iconCheck, rectInset(r, 3), pal.AccentText)
					} else {
						p.Border(rectInset(r, 0.5), pal.BorderStrong, 1.3, 4)
					}
				})
				cb.OnChange(func() {
					if !opts.ReadOnly {
						st.FormDraft[prop.ID] = database.BoolValue(checked)
						clearError()
					}
				})
				ui.Text(i18n.T("是 / 勾选")).Style(style.FontSize(12.5), style.TextColor(pal.TextMuted), style.SingleLine(true))
			})
			_ = row

		case database.PropSelect, database.PropStatus:
			cur := st.FormDraft[prop.ID].Text
			ui.Row().Key("ff-opts:"+prop.ID).Style(style.Wrap(true), style.Gap(6)).Children(func() {
				for _, opt := range prop.Options {
					cand := opt
					selected := strings.EqualFold(cur, cand.Name)
					bg, fg := TagColors(pal.Dark, cand.Color)
					chip := ui.Row().Key("fopt:"+cand.ID).Style(style.Height(28), style.Padding(0, 10), style.Radius(6), style.Gap(5), style.Align(style.Center), style.Background(bg), style.Cursor(style.CursorPointer)).
						Focusable().Role(ui.RoleOption).AccessSelected(selected).Label(cand.Name)
					if selected {
						chip.Style(style.BorderWidth(1.5), style.BorderColor(pal.Accent))
					} else {
						chip.Style(style.BorderWidth(1), style.BorderColor(pal.Border))
					}
					chip.Children(func() {
						if prop.Type == database.PropStatus {
							dot := StatusDotColor(pal.Dark, cand.Color)
							ui.Box().Style(style.Width(6), style.Height(6)).Style(style.Radius(3), style.Background(dot), style.NoShrink(true))
						}
						ui.Text(cand.Name).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(fg), style.SingleLine(true))
						if selected {
							ui.Icon(iconCheck).Style(style.FontSize(12), style.TextColor(pal.Accent))
						}
					})
					chip.OnClick(func() {
						if !opts.ReadOnly {
							if selected {
								delete(st.FormDraft, prop.ID)
							} else {
								st.FormDraft[prop.ID] = database.TextValue(cand.Name)
							}
							clearError()
						}
					})
				}
			})

		case database.PropMultiSelect:
			curList := slices.Clone(st.FormDraft[prop.ID].List)
			ui.Row().Key("ff-mopts:"+prop.ID).Style(style.Wrap(true), style.Gap(6)).Children(func() {
				for _, opt := range prop.Options {
					cand := opt
					selected := slices.ContainsFunc(curList, func(s string) bool { return strings.EqualFold(s, cand.Name) })
					bg, fg := TagColors(pal.Dark, cand.Color)
					chip := ui.Row().Key("fmopt:"+cand.ID).Style(style.Height(28), style.Padding(0, 10), style.Radius(6), style.Gap(5), style.Align(style.Center), style.Background(bg), style.Cursor(style.CursorPointer)).
						Focusable().Role(ui.RoleOption).AccessSelected(selected).Label(cand.Name)
					if selected {
						chip.Style(style.BorderWidth(1.5), style.BorderColor(pal.Accent))
					} else {
						chip.Style(style.BorderWidth(1), style.BorderColor(pal.Border))
					}
					chip.Children(func() {
						ui.Text(cand.Name).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(fg), style.SingleLine(true))
						if selected {
							ui.Icon(iconCheck).Style(style.FontSize(12), style.TextColor(pal.Accent))
						}
					})
					chip.OnClick(func() {
						if !opts.ReadOnly {
							if idx := slices.IndexFunc(curList, func(s string) bool { return strings.EqualFold(s, cand.Name) }); idx >= 0 {
								curList = slices.Delete(curList, idx, idx+1)
							} else {
								curList = append(curList, cand.Name)
							}
							if len(curList) == 0 {
								delete(st.FormDraft, prop.ID)
							} else {
								st.FormDraft[prop.ID] = database.ListValue(curList...)
							}
							clearError()
						}
					})
				}
			})

		case database.PropDate:
			startPtr := formDraftPtr(st.FormTextDrafts, prop.ID)
			endPtr := formDraftPtr(st.FormDateEndDrafts, prop.ID)
			ui.Row().Key("ff-date:"+prop.ID).Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				sin := uimenu.TextInput(startPtr)
				sin.
					Placeholder("YYYY-MM-DD").Key("ff-ds:"+prop.ID).
					Label(lbl).
					Style(style.Grow(1), style.MinWidth(0), style.Height(32), style.Padding(4, 10), style.Radius(7), style.Background(pal.Surface), style.BorderWidth(1), style.BorderColor(borderCol), style.TextColor(pal.Text)).Disabled(opts.ReadOnly)
				sin.OnChange(func() {
					clearError()
				})
				ui.Text("–").Style(style.FontSize(13), style.TextColor(pal.TextMuted))
				ein := uimenu.TextInput(endPtr)
				ein.
					Placeholder(i18n.T("结束日期（可选）")).Key("ff-de:"+prop.ID).
					Label(lbl+" "+i18n.T("结束日期")).
					Style(style.Grow(1), style.MinWidth(0), style.Height(32), style.Padding(4, 10), style.Radius(7), style.Background(pal.Surface), style.BorderWidth(1), style.BorderColor(pal.Border), style.TextColor(pal.Text)).Disabled(opts.ReadOnly)
				ein.OnChange(func() {
					clearError()
				})
				if !opts.ReadOnly {
					ui.Button(i18n.T("今天")).Key("ff-dtoday:"+prop.ID).Style(style.Height(32), style.Padding(0, 10)).OnClick(func() {
						now := opts.Now
						if now.IsZero() {
							now = time.Now()
						}
						setFormDraftVal(st.FormTextDrafts, prop.ID, now.Format("2006-01-02"))
						clearError()
					})
				}
			})

		default:
			ph := i18n.T("请输入…")
			if prop.Type == database.PropNumber {
				ph = "0"
			} else if prop.Type == database.PropPerson || prop.Type == database.PropFiles || prop.Type == database.PropRelation {
				ph = i18n.T("多个条目可用逗号分隔…")
			}
			in := uimenu.TextInput(formDraftPtr(st.FormTextDrafts, prop.ID)).
				Placeholder(ph).Key("ff-in:"+prop.ID).
				Label(lbl).
				Style(style.Height(34), style.Padding(4, 10), style.Radius(7), style.Background(pal.Surface), style.BorderWidth(1), style.BorderColor(borderCol), style.TextColor(pal.Text)).Disabled(opts.ReadOnly)
			in.OnChange(func() {
				clearError()
			})
		}

		ui.Show(func() bool { return errMsg() != "" }, func() {
			ui.Text(errMsg).Style(style.FontSize(11.5), style.TextColor(pal.Danger))
		})
	})
}

func submitDatabaseForm(
	st *State,
	db *database.Database,
	fcfg database.FormViewConfig,
	fields []database.FormFieldConfig,
	opts Options,
) {
	if st == nil || st.Store == nil || db == nil || opts.ReadOnly {
		return
	}
	defer func() { st.formValidation.Set(st.formValidation.Peek() + 1) }()
	clear(st.FormErrors)

	title := ""
	props := make(map[string]database.Value)

	for _, fld := range fields {
		if fld.Hidden {
			continue
		}
		prop, idx := db.PropertyByID(fld.PropertyID)
		if idx < 0 {
			continue
		}
		switch prop.Type {
		case database.PropTitle:
			raw := strings.TrimSpace(formDraftVal(st.FormTextDrafts, prop.ID))
			if fld.Required && raw == "" {
				st.FormErrors[prop.ID] = i18n.T("此项为必填")
				continue
			}
			title = raw

		case database.PropCheckbox:
			if v, ok := st.FormDraft[prop.ID]; ok {
				props[prop.ID] = v.Clone()
			}

		case database.PropSelect, database.PropStatus:
			v := st.FormDraft[prop.ID]
			if fld.Required && v.IsEmpty() {
				st.FormErrors[prop.ID] = i18n.T("请选择一项")
				continue
			}
			if !v.IsEmpty() {
				props[prop.ID] = v.Clone()
			}

		case database.PropMultiSelect:
			v := st.FormDraft[prop.ID]
			if fld.Required && v.IsEmpty() {
				st.FormErrors[prop.ID] = i18n.T("请至少选择一项")
				continue
			}
			if !v.IsEmpty() {
				props[prop.ID] = v.Clone()
			}

		case database.PropNumber:
			raw := strings.TrimSpace(formDraftVal(st.FormTextDrafts, prop.ID))
			if raw == "" {
				if fld.Required {
					st.FormErrors[prop.ID] = i18n.T("此项为必填")
				}
				continue
			}
			n, err := strconv.ParseFloat(raw, 64)
			if err != nil {
				st.FormErrors[prop.ID] = i18n.T("请输入有效数字")
				continue
			}
			props[prop.ID] = database.NumberValue(n)

		case database.PropDate:
			startStr := strings.TrimSpace(formDraftVal(st.FormTextDrafts, prop.ID))
			endStr := strings.TrimSpace(formDraftVal(st.FormDateEndDrafts, prop.ID))
			if startStr == "" {
				if fld.Required {
					st.FormErrors[prop.ID] = i18n.T("请填写日期")
				}
				continue
			}
			_, incTime, ok := database.ParseDateString(startStr, time.UTC)
			if !ok {
				st.FormErrors[prop.ID] = i18n.T("日期格式应为 YYYY-MM-DD")
				continue
			}
			if endStr != "" {
				if _, _, okEnd := database.ParseDateString(endStr, time.UTC); !okEnd {
					st.FormErrors[prop.ID] = i18n.T("结束日期格式应为 YYYY-MM-DD")
					continue
				}
			}
			props[prop.ID] = database.DateRangeValue(startStr, endStr, incTime)

		case database.PropPerson, database.PropFiles, database.PropRelation:
			raw := strings.TrimSpace(formDraftVal(st.FormTextDrafts, prop.ID))
			if raw == "" {
				if fld.Required {
					st.FormErrors[prop.ID] = i18n.T("此项为必填")
				}
				continue
			}
			var xs []string
			for _, part := range strings.Split(raw, ",") {
				if s := strings.TrimSpace(part); s != "" {
					xs = append(xs, s)
				}
			}
			if len(xs) > 0 {
				props[prop.ID] = database.ListValue(xs...)
			}

		default:
			raw := strings.TrimSpace(formDraftVal(st.FormTextDrafts, prop.ID))
			if raw == "" {
				if fld.Required {
					st.FormErrors[prop.ID] = i18n.T("此项为必填")
				}
				continue
			}
			props[prop.ID] = database.TextValue(raw)
		}
	}

	if len(st.FormErrors) > 0 {
		return
	}

	body := formDraftVal(st.FormTextDrafts, "_body")
	rec, err := st.Store.CreateRecord(title, props, body)
	if err != nil {
		if opts.OnNotify != nil {
			opts.OnNotify(err.Error())
		}
		return
	}
	st.Motion.TrackCreated(rec.ID)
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

	st.FormSubmittedTitle.Set(rec.Title)
	st.FormLastRecordID = rec.ID
	if fcfg.ContinueOnSubmit {
		resetFormInputs(st, &fcfg, db)
	}
}

func formFieldsStructureKey(st *State) string {
	db := st.Store.SchemaSnapshot()
	if db == nil {
		return ""
	}
	view := st.activeViewFrom(db)
	if view == nil {
		return ""
	}
	vc := view.Clone()
	fcfg := ensureFormConfig(&vc, db)
	fields := resolvedFormFields(db, fcfg)
	var b strings.Builder
	b.WriteString(view.ID)
	b.WriteByte('\x00')
	for _, f := range fields {
		prop, idx := db.PropertyByID(f.PropertyID)
		if idx < 0 {
			continue
		}
		b.WriteString(f.PropertyID)
		b.WriteByte('\x1f')
		b.WriteString(prop.Name)
		b.WriteByte('\x1f')
		b.WriteString(string(prop.Type))
		b.WriteByte('\x1f')
		if f.Required {
			b.WriteByte('R')
		}
		if f.Hidden {
			b.WriteByte('H')
		}
		b.WriteByte('\x00')
	}
	return b.String()
}

func renderFormBuilderCard(
	st *State,
	trackRev func(),
	opts Options,
	pal Palette,
) {
	liveFormConfig := func() (*database.Database, *database.ViewConfig, database.FormViewConfig, bool) {
		curDB := st.Store.SchemaSnapshot()
		if curDB == nil {
			return nil, nil, database.FormViewConfig{}, false
		}
		curView := st.activeViewFrom(curDB)
		if curView == nil {
			return nil, nil, database.FormViewConfig{}, false
		}
		vc := curView.Clone()
		fc := ensureFormConfig(&vc, curDB)
		return curDB, &vc, *fc, true
	}

	_, _, initCfg, ok := liveFormConfig()
	if !ok {
		return
	}
	st.FormTitleDraft = initCfg.Title
	st.FormDescDraft = initCfg.Description
	st.FormSubmitTextDraft = initCfg.SubmitText

	titleSig := ui.NewSignal(initCfg.Title)
	descSig := ui.NewSignal(initCfg.Description)
	submitSig := ui.NewSignal(initCfg.SubmitText)
	contSig := ui.NewSignal(initCfg.ContinueOnSubmit)

	lastTitle := initCfg.Title
	lastDesc := initCfg.Description
	lastSubmit := initCfg.SubmitText
	lastCont := initCfg.ContinueOnSubmit

	// Reflect external changes (Undo/Redo, Layout popover) without disturbing
	// active text inputs' caret, selection, or IME composition during typing.
	ui.Effect(func() {
		trackRev()
		_, _, curCfg, ok := liveFormConfig()
		if !ok {
			return
		}
		if curCfg.Title != lastTitle {
			lastTitle = curCfg.Title
			st.FormTitleDraft = curCfg.Title
			if titleSig.Peek() != curCfg.Title {
				titleSig.Set(curCfg.Title)
			}
		}
		if curCfg.Description != lastDesc {
			lastDesc = curCfg.Description
			st.FormDescDraft = curCfg.Description
			if descSig.Peek() != curCfg.Description {
				descSig.Set(curCfg.Description)
			}
		}
		if curCfg.SubmitText != lastSubmit {
			lastSubmit = curCfg.SubmitText
			st.FormSubmitTextDraft = curCfg.SubmitText
			if submitSig.Peek() != curCfg.SubmitText {
				submitSig.Set(curCfg.SubmitText)
			}
		}
		if curCfg.ContinueOnSubmit != lastCont {
			lastCont = curCfg.ContinueOnSubmit
			if contSig.Peek() != curCfg.ContinueOnSubmit {
				contSig.Set(curCfg.ContinueOnSubmit)
			}
		}
	})

	saveMeta := func(mutate func(*database.Database, *database.FormViewConfig) bool) {
		curDB := st.Store.SchemaSnapshot()
		if curDB == nil {
			return
		}
		curView := st.activeViewFrom(curDB)
		if curView == nil {
			return
		}
		vc := curView.Clone()
		fc := ensureFormConfig(&vc, curDB)
		if !mutate(curDB, fc) {
			return
		}
		saveViewAndNotify(st, vc, opts)
	}

	ui.Column().Key("form-builder").Style(style.Padding(22, 26), style.Radius(12), style.Background(pal.Paper), style.BorderWidth(1), style.BorderColor(pal.Border), style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: 0, Color: pal.ShadowEdge}), style.Gap(14)).Children(func() {
		ui.Text(i18n.T("编辑表单配置")).Style(style.FontSize(17), style.FontWeight(700), style.TextColor(pal.Text))

		ui.Column().Style(style.Gap(6)).Children(func() {
			ui.Text(i18n.T("表单标题")).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.Text))
			in := uimenu.BoundTextInput(titleSig)
			in.Key("fb-title").Label(i18n.T("表单标题")).
				Style(style.Height(32), style.Padding(4, 10), style.Radius(6), style.Background(pal.Surface), style.TextColor(pal.Text))
			saveDraft := func() {
				next := titleSig.Peek()
				st.FormTitleDraft = next
				lastTitle = next
				saveMeta(func(_ *database.Database, fc *database.FormViewConfig) bool {
					if fc.Title == next {
						return false
					}
					fc.Title = next
					return true
				})
			}
			in.OnChange(saveDraft)
			in.OnSubmit(saveDraft)
		})

		ui.Column().Style(style.Gap(6)).Children(func() {
			ui.Text(i18n.T("表单说明")).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.Text))
			in := uimenu.BoundTextInput(descSig)
			in.Key("fb-desc").Label(i18n.T("表单说明")).
				Placeholder(i18n.T("向填写者展示的说明文字…")).
				Style(style.Height(32), style.Padding(4, 10), style.Radius(6), style.Background(pal.Surface), style.TextColor(pal.Text))
			saveDraft := func() {
				next := descSig.Peek()
				st.FormDescDraft = next
				lastDesc = next
				saveMeta(func(_ *database.Database, fc *database.FormViewConfig) bool {
					if fc.Description == next {
						return false
					}
					fc.Description = next
					return true
				})
			}
			in.OnChange(saveDraft)
			in.OnSubmit(saveDraft)
		})

		ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				ui.Text(i18n.T("提交按钮文案")).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.Text))
				in := uimenu.BoundTextInput(submitSig)
				in.Key("fb-submit").Label(i18n.T("提交按钮文案")).
					Style(style.Height(30), style.Padding(4, 8), style.Radius(6), style.Background(pal.Surface), style.TextColor(pal.Text))
				saveDraft := func() {
					next := submitSig.Peek()
					st.FormSubmitTextDraft = next
					lastSubmit = next
					saveMeta(func(_ *database.Database, fc *database.FormViewConfig) bool {
						if fc.SubmitText == next {
							return false
						}
						fc.SubmitText = next
						return true
					})
				}
				in.OnChange(saveDraft)
				in.OnSubmit(saveDraft)
			})
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(18, 0, 0, 0)).Children(func() {
				ui.Text(i18n.T("提交后继续填写")).Style(style.FontSize(12.5), style.TextColor(pal.Text))
				sw := ui.Switch(contSig, "").Key("fb-cont").Label(i18n.T("提交后继续填写"))
				sw.OnChange(func() {
					next := contSig.Peek()
					lastCont = next
					saveMeta(func(_ *database.Database, fc *database.FormViewConfig) bool {
						if fc.ContinueOnSubmit == next {
							return false
						}
						fc.ContinueOnSubmit = next
						return true
					})
				})
			})
		})

		ui.Box().Style(style.Height(1), style.Background(pal.Border))
		ui.Text(i18n.T("表单字段（顺序、必填与显隐）")).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(pal.Text))

		ui.DynamicOn(func() string {
			trackRev()
			return formFieldsStructureKey(st)
		}, func(string) {
			curDB, _, curCfg, ok := liveFormConfig()
			if !ok {
				return
			}
			fields := resolvedFormFields(curDB, &curCfg)
			for i, f := range fields {
				idx := i
				fld := f
				prop, pIdx := curDB.PropertyByID(fld.PropertyID)
				if pIdx < 0 {
					continue
				}
				propID := prop.ID
				isTitle := prop.Type == database.PropTitle
				ui.Row().Key("fbf:"+propID).Style(style.Height(36), style.Padding(0, 10), style.Radius(7), style.Background(pal.Surface), style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Icon(PropertyIcon(prop.Type)).Style(style.FontSize(13), style.TextColor(pal.TextMuted))
					ui.Text(prop.Name).Style(style.FontSize(13), style.FontWeight(500), style.TextColor(pal.Text), style.SingleLine(true), style.Grow(1), style.MinWidth(0))

					// Required checkbox.
					req := fld.Required
					ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
						checkboxValue := ui.NewSignal(req)
						cb := ui.CheckboxBase(checkboxValue).OnChange(func() { req = checkboxValue.Peek() }).Key("fbreq").Style(style.Width(15), style.Height(15)).Style(style.Radius(4), style.Align(style.Center), style.Justify(style.Center)).
							Disabled(isTitle).Label(i18n.T("必填") + ": " + prop.Name)
						if !isTitle {
							cb.Style(style.Cursor(style.CursorPointer))
						}
						cb.Draw(func(p *ui.Painter, r ui.Rect) {
							if req {
								p.Fill(r, pal.Accent, 3.5)
								p.Icon(iconCheck, rectInset(r, 2.5), pal.AccentText)
							} else {
								p.Border(rectInset(r, 0.5), pal.BorderStrong, 1.2, 3.5)
							}
						})
						ui.Text(i18n.T("必填")).Style(style.FontSize(11.5), style.TextColor(pal.TextMuted))
						cb.OnChange(func() {
							if !isTitle {
								want := req
								saveMeta(func(liveDB *database.Database, fc *database.FormViewConfig) bool {
									next := resolvedFormFields(liveDB, fc)
									for j := range next {
										if next[j].PropertyID == propID {
											if next[j].Required == want {
												return false
											}
											next[j].Required = want
											fc.Fields = next
											return true
										}
									}
									return false
								})
							}
						})
					})

					// Up / Down arrows.
					if idx > 0 {
						up := ui.Box().Key("fbup").Style(style.Width(24), style.Height(24)).Style(style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
							Role(ui.RoleButton).Label(i18n.T("上移") + ": " + prop.Name)
						up.Style(style.Hover(style.Background(pal.RowHover)))
						up.Children(func() {
							ui.Icon(iconArrowUp).Style(style.FontSize(12), style.TextColor(pal.TextMuted))
						})
						up.OnClick(func() {
							saveMeta(func(liveDB *database.Database, fc *database.FormViewConfig) bool {
								next := resolvedFormFields(liveDB, fc)
								for j := range next {
									if next[j].PropertyID == propID && j > 0 {
										next[j-1], next[j] = next[j], next[j-1]
										fc.Fields = next
										return true
									}
								}
								return false
							})
						})
					}
					if idx+1 < len(fields) {
						dn := ui.Box().Key("fbdn").Style(style.Width(24), style.Height(24)).Style(style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
							Role(ui.RoleButton).Label(i18n.T("下移") + ": " + prop.Name)
						dn.Style(style.Hover(style.Background(pal.RowHover)))
						dn.Children(func() {
							ui.Icon(iconArrowDown).Style(style.FontSize(12), style.TextColor(pal.TextMuted))
						})
						dn.OnClick(func() {
							saveMeta(func(liveDB *database.Database, fc *database.FormViewConfig) bool {
								next := resolvedFormFields(liveDB, fc)
								for j := range next {
									if next[j].PropertyID == propID && j+1 < len(next) {
										next[j], next[j+1] = next[j+1], next[j]
										fc.Fields = next
										return true
									}
								}
								return false
							})
						})
					}

					// Hidden eye toggle.
					visIcon := iconEye
					if fld.Hidden {
						visIcon = iconEyeOff
					}
					eye := ui.Box().Key("fbeye").Style(style.Width(24), style.Height(24)).Style(style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
						Disabled(isTitle).Role(ui.RoleButton).Label(i18n.T("切换显示") + ": " + prop.Name)
					if !isTitle {
						eye.Style(style.Hover(style.Background(pal.RowHover)))
					}
					eye.Children(func() {
						ui.Icon(visIcon).Style(style.FontSize(13), style.TextColor(pal.TextMuted))
					})
					eye.OnClick(func() {
						if !isTitle {
							saveMeta(func(liveDB *database.Database, fc *database.FormViewConfig) bool {
								next := resolvedFormFields(liveDB, fc)
								for j := range next {
									if next[j].PropertyID == propID {
										next[j].Hidden = !next[j].Hidden
										fc.Fields = next
										return true
									}
								}
								return false
							})
						}
					})
				})
			}
		})
	})
}
