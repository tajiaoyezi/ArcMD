package dbview

import (
	"fmt"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uimenu"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func templatesPopover(
	anchor ui.Element,
	st *State,
	db *database.Database,
	view database.ViewConfig,
	opts Options,
	pal Palette,
) {
	styledPopover("pop-templates", anchor, st.TemplatesOpen, pal, func() {
		openEditor := func(tpl database.Template) {
			st.EditingTemplateID.Set(tpl.ID)
			st.TplNameDraft = tpl.Name
			st.TplIconDraft = tpl.Icon
			st.TplBodyDraft = tpl.Body
			st.TplStatusDraft = ""
			for _, p := range db.Properties {
				if p.Type == database.PropStatus {
					if v, ok := tpl.Props[p.ID]; ok {
						st.TplStatusDraft = v.Text
					}
					break
				}
			}
		}

		ui.DynamicOn(st.EditingTemplateID.Get, func(editID string) {
			curDB := db
			if st.Store != nil {
				if latest := st.Store.Database(); latest != nil {
					curDB = latest
				}
			}
			ui.Column().Key("tpl-box").Style(s.Width(320), s.Gap(8), s.Padding(8)).Children(func() {
				if editID != "" {
					var curTpl *database.Template
					for i := range curDB.Templates {
						if curDB.Templates[i].ID == editID {
							curTpl = &curDB.Templates[i]
							break
						}
					}
					if curTpl == nil {
						ui.Current().After(0, func() { st.EditingTemplateID.Set("") })
						return
					}

					ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
						ui.Button(i18n.T("返回")).Key("tpl-back").Style(s.Height(24), s.Padding(0, 8)).OnClick(func() {
							st.EditingTemplateID.Set("")
							return
						})
						ui.Text(i18n.T("编辑记录模板")).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					})

					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						uimenu.TextInput(&st.TplIconDraft).
							Placeholder("🚀").Label(i18n.T("图标")).
							Style(s.Width(52), s.Height(30), s.Padding(4, 8), s.Radius(6), s.Background(pal.Surface), s.BorderWidth(1), s.BorderColor(pal.Border), s.TextColor(pal.Text))
						uimenu.TextInput(&st.TplNameDraft).
							Placeholder(i18n.T("模板名称（支持 {{date}}）")).Label(i18n.T("模板名称")).
							Style(s.Grow(1), s.MinWidth(0), s.Height(30), s.Padding(4, 8), s.Radius(6), s.Background(pal.Surface), s.BorderWidth(1), s.BorderColor(pal.Border), s.TextColor(pal.Text))
					})

					for _, p := range curDB.Properties {
						if p.Type == database.PropStatus && len(p.Options) > 0 {
							statusProp := p
							curStatus := st.TplStatusDraft
							lbl := i18n.T("不设置")
							if curStatus != "" {
								lbl = curStatus
							}
							ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
								ui.Text(i18n.T("默认")+statusProp.Name).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
								sb := ui.Button(lbl).Key("tpl-st").Style(s.Height(26), s.Padding(0, 8))
								dbMenuButton(sb, func(m *dbMenu) {
									m.Item(i18n.T("不设置")).Checked(st.TplStatusDraft == "").OnClick(func() {
										st.TplStatusDraft = ""
									})
									m.Separator()
									for _, opt := range statusProp.Options {
										cand := opt
										m.Item(cand.Name).Checked(st.TplStatusDraft == cand.Name).OnClick(func() {
											st.TplStatusDraft = cand.Name
										})
									}
								})
							})
							break
						}
					}

					ui.Column().Style(s.Gap(4)).Children(func() {
						ui.Text(i18n.T("模板正文")).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(pal.TextMuted))
						uimenu.TextArea(&st.TplBodyDraft).
							Placeholder("## "+i18n.T("目标")+"\n{{title}} - {{date}}").
							Style(s.MinHeight(92), s.Padding(8, 10), s.Radius(6), s.Background(pal.Surface), s.BorderWidth(1), s.BorderColor(pal.Border), s.TextColor(pal.Text)).Label(i18n.T("模板正文"))
						ui.Text("{{date}} · {{time}} · {{weekday}} · {{title}}").Style(s.FontSize(11), s.TextColor(pal.TextMuted))
					})

					ui.Row().Style(s.Justify(s.End), s.Gap(6)).Children(func() {
						ui.PrimaryButton(i18n.T("保存模板")).Key("tpl-save").Style(s.Height(28), s.Padding(0, 14)).OnClick(func() {
							next := curTpl.Clone()
							next.Name = strings.TrimSpace(st.TplNameDraft)
							next.Icon = strings.TrimSpace(st.TplIconDraft)
							next.Body = st.TplBodyDraft
							if next.Props == nil {
								next.Props = make(map[string]database.Value)
							}
							for _, p := range curDB.Properties {
								if p.Type == database.PropStatus {
									if st.TplStatusDraft == "" {
										delete(next.Props, p.ID)
									} else {
										next.Props[p.ID] = database.TextValue(st.TplStatusDraft)
									}
									break
								}
							}
							if err := st.Store.UpdateTemplate(next); err != nil {
								if opts.OnNotify != nil {
									opts.OnNotify(err.Error())
								}
							} else if opts.OnChanged != nil {
								opts.OnChanged(nil)
							}
							st.EditingTemplateID.Set("")
						})
					})
					return
				}

				ui.Text(i18n.T("记录模板")).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(pal.Text))
				if len(curDB.Templates) == 0 {
					ui.Text(i18n.T("暂无模板，可新建带有默认属性与正文的模板。")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
				} else {
					ui.ScrollView().Key("tpl-scroll").Style(s.MaxHeight(240)).Children(func() {
						ui.Column().Style(s.Gap(3)).Children(func() {
							for i, tpl := range curDB.Templates {
								cur := tpl
								row := ui.Row().Key(fmt.Sprintf("tpl:%d:%s", i, cur.ID)).Style(s.Height(32), s.Padding(0, 8), s.Radius(6), s.Gap(6), s.Align(s.Center), s.Cursor(s.CursorPointer))
								row.Style(s.Hover(s.Background(pal.RowHover)))
								actClicked := new(bool)
								row.Children(func() {
									if cur.Icon != "" {
										ui.Text(cur.Icon).Style(s.FontSize(13), s.NoWrap(true))
									} else {
										ui.Icon(iconTemplate).Style(s.FontSize(13), s.TextColor(pal.TextMuted))
									}
									ui.Text(cur.Name).Style(s.FontSize(12.5), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))

									if !opts.ReadOnly {
										ed := ui.Box().Key("edit").Style(s.Width(22), s.Height(22)).Style(s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
											Role(ui.RoleButton).Label(i18n.T("编辑模板") + ": " + cur.Name)
										ed.Style(s.Hover(s.Background(pal.Surface)))
										ed.Children(func() {
											ui.Icon(iconSettings).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
										})
										ed.OnClick(func() {
											*actClicked = true
											openEditor(cur)
										})

										del := ui.Box().Key("del").Style(s.Width(22), s.Height(22)).Style(s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
											Role(ui.RoleButton).Label(i18n.T("删除模板") + ": " + cur.Name)
										del.Style(s.Hover(s.Background(pal.Surface)))
										del.Children(func() {
											ui.Icon(iconX).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
										})
										del.OnClick(func() {
											*actClicked = true
											if err := st.Store.DeleteTemplate(cur.ID); err == nil && opts.OnChanged != nil {
												opts.OnChanged(nil)
											}
										})
									}
								})
								row.OnClick(func() {
									if *actClicked {
										*actClicked = false
										return
									}
									if !opts.ReadOnly {
										rec, err := st.Store.CreateRecordFromTemplate(cur.ID, "", nil, opts.Now)
										if err != nil {
											if opts.OnNotify != nil {
												opts.OnNotify(err.Error())
											}
										} else {
											st.Motion.TrackCreated(rec.ID)
											st.TemplatesOpen.Set(false)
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
											if opts.OnOpenRecord != nil {
												opts.OnOpenRecord(rec, resolveCardOpenMode(view))
											}
										}
									}
								})
							}
						})
					})
				}

				if !opts.ReadOnly {
					ui.PrimaryButton("+ "+i18n.T("新建模板")).Key("tpl-new").Style(s.Height(28), s.Padding(0, 12)).OnClick(func() {
						nt := database.Template{
							ID:   "tpl_" + database.NewID()[:6],
							Name: i18n.T("新记录模板") + " {{date}}",
							Body: "## " + i18n.T("记录内容") + "\n",
						}
						if err := st.Store.AddTemplate(nt); err == nil {
							if opts.OnChanged != nil {
								opts.OnChanged(nil)
							}
							openEditor(nt)
						}
					})
				}
			})
		})
	})
}
