package dbview

import (
	"fmt"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uimenu"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func propertyConfigPopover(
	anchor ui.Element,
	st *State,
	db *database.Database,
	prop database.Property,
	opts Options,
	pal Palette,
) {
	styledPopover("pop-prop-cfg:"+prop.ID, anchor, st.EditPropOpen, pal, func() {
		saveProp := func(updated database.Property) {
			affected, err := st.Store.UpdateProperty(updated)
			if err != nil {
				if opts.OnNotify != nil {
					opts.OnNotify(err.Error())
				}
				return
			}
			if opts.OnChanged != nil {
				opts.OnChanged(affected)
			}
		}

		w := float32(316)
		if prop.Type == database.PropFormula {
			w = 372
		}

		ui.Column().Key("prop-cfg-box:"+prop.ID).Style(style.Width(w), style.Gap(10), style.Padding(8)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Icon(PropertyIcon(prop.Type)).Style(style.FontSize(14), style.TextColor(pal.Accent))
				ui.Text(prop.Name+" · "+propertyTypeLabel(prop.Type)).Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(pal.Text), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				cls := ui.Box().Key("cfg-close").Style(style.Width(22), style.Height(22)).Style(style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
					Role(ui.RoleButton).Label(i18n.T("关闭"))
				cls.Style(style.Hover(style.Background(pal.RowHover)))
				cls.Children(func() {
					ui.Icon(iconX).Style(style.FontSize(12), style.TextColor(pal.TextMuted))
				})
				cls.OnClick(func() {
					st.EditPropOpen.Set(false)
				})
			})
			ui.Box().Style(style.Height(1), style.Background(pal.Border))

			switch prop.Type {
			case database.PropRelation:
				renderRelationConfigSection(st, prop, saveProp, opts, pal)
			case database.PropRollup:
				renderRollupConfigSection(st, db, prop, saveProp, pal)
			case database.PropFormula:
				renderFormulaConfigSection(st, db, prop, saveProp, opts, pal)
				ui.Box().Style(style.Height(1), style.Background(pal.Border))
				renderNumberFormatSection(prop, saveProp, pal)
			case database.PropNumber:
				renderNumberFormatSection(prop, saveProp, pal)
			default:
				ui.Text(i18n.T("此属性类型暂无额外配置项")).Style(style.FontSize(12), style.TextColor(pal.TextMuted))
			}

			if prop.Type == database.PropRollup {
				ui.Box().Style(style.Height(1), style.Background(pal.Border))
				renderNumberFormatSection(prop, saveProp, pal)
			}
		})
	})
}

func renderRelationConfigSection(
	st *State,
	prop database.Property,
	saveProp func(database.Property),
	opts Options,
	pal Palette,
) {
	cfg := database.RelationConfig{}
	if prop.Relation != nil {
		cfg = *prop.Relation
	}
	var dbs []database.SpaceDBInfo
	if opts.ListSpaceDBs != nil {
		dbs = opts.ListSpaceDBs()
	}

	targetLbl := i18n.T("当前数据库（自关联）")
	if cfg.TargetDB != "" {
		targetLbl = cfg.TargetDB
		for _, info := range dbs {
			if info.RelPath == cfg.TargetDB || info.ID == cfg.TargetDB {
				targetLbl = info.Title
				break
			}
		}
	}

	ui.Row().Style(style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
		ui.Text(i18n.T("目标数据库")).Style(style.FontSize(12.5), style.TextColor(pal.Text))
		tb := ui.Button(targetLbl).Key("cfg-rel-target").Style(style.Height(28), style.Padding(0, 10))
		tb.PopoverMenuButton(func(m *ui.Menu) {
			m.Item(i18n.T("当前数据库（自关联）")).Checked(cfg.TargetDB == "").OnClick(func() {
				next := prop.Clone()
				if next.Relation == nil {
					next.Relation = &database.RelationConfig{}
				}
				next.Relation.TargetDB = ""
				next.Relation.SyncedPropID = ""
				saveProp(next)
			})
			if len(dbs) > 0 {
				m.Separator()
			}
			for _, info := range dbs {
				cand := info
				checked := cfg.TargetDB == cand.RelPath || cfg.TargetDB == cand.ID
				m.Item(cand.Title).Checked(checked).OnClick(func() {
					next := prop.Clone()
					if next.Relation == nil {
						next.Relation = &database.RelationConfig{}
					}
					next.Relation.TargetDB = cand.RelPath
					next.Relation.SyncedPropID = ""
					saveProp(next)
				})
			}
		}, dbGlassMenuBtnOptions())
	})

	limitOne := cfg.LimitOne
	renderLayoutSwitch("cfg-rel-one", i18n.T("限制为单条关联"), &limitOne, pal, func(v bool) {
		next := prop.Clone()
		if next.Relation == nil {
			next.Relation = &database.RelationConfig{}
		}
		next.Relation.LimitOne = v
		saveProp(next)
	})

	ui.Column().Style(style.Gap(6), style.Padding(6), style.Radius(7), style.Background(pal.Surface)).Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
			ui.Text(i18n.T("双向关联")).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.Text))
			if st.Store.GoesBothWays(prop, dbs) {
				bg, fg := TagColors(pal.Dark, "green")
				ui.Box().Style(style.Padding(2, 7), style.Radius(5), style.Background(bg)).Children(func() {
					ui.Text(i18n.T("已同步")).Style(style.FontSize(11), style.FontWeight(500), style.TextColor(fg))
				})
			}
		})
		uimenu.TextInput(&st.EditRelationBackName).
			Placeholder(i18n.T("对端属性名称…")).Label(i18n.T("对端属性名称")).
			Style(style.Height(30), style.Padding(4, 8), style.Radius(6), style.Background(pal.Paper), style.BorderWidth(1), style.BorderColor(pal.Border), style.TextColor(pal.Text))
		ui.PrimaryButton(i18n.T("启用双向关联")).Key("cfg-rel-sync").Style(style.Height(28), style.Padding(0, 12)).OnClick(func() {
			_, err := st.Store.SetupTwoWayRelation(prop.ID, cfg.TargetDB, st.EditRelationBackName)
			if err == nil {
				var linked []string
				linked, err = st.Store.FillSyncedRelation(prop.ID)
				if opts.OnChanged != nil {
					opts.OnChanged(linked)
				}
			}
			if err != nil && opts.OnNotify != nil {
				opts.OnNotify(err.Error())
			}
		})
	})
}

func renderRollupConfigSection(
	st *State,
	db *database.Database,
	prop database.Property,
	saveProp func(database.Property),
	pal Palette,
) {
	rcfg := database.RollupConfig{Calculate: database.AggShowOriginal}
	if prop.Rollup != nil {
		rcfg = *prop.Rollup
		if rcfg.Calculate == "" {
			rcfg.Calculate = database.AggShowOriginal
		}
	}

	var relProps []database.Property
	for _, p := range db.Properties {
		if p.Type == database.PropRelation {
			relProps = append(relProps, p)
		}
	}
	var curRel *database.Property
	relName := i18n.T("选择关联属性")
	for i := range relProps {
		if relProps[i].ID == rcfg.RelationPropID {
			curRel = &relProps[i]
			relName = relProps[i].Name
			break
		}
	}
	if curRel == nil && len(relProps) > 0 {
		curRel = &relProps[0]
		rcfg.RelationPropID = curRel.ID
		relName = curRel.Name
	}

	ui.Row().Style(style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
		ui.Text(i18n.T("关联属性")).Style(style.FontSize(12.5), style.TextColor(pal.Text))
		rb := ui.Button(relName).Key("cfg-ro-rel").Style(style.Height(28), style.Padding(0, 10))
		rb.PopoverMenuButton(func(m *ui.Menu) {
			if len(relProps) == 0 {
				m.Item(i18n.T("暂无关联属性")).Disabled(true)
				return
			}
			for _, rp := range relProps {
				cand := rp
				m.Item(cand.Name).Checked(cand.ID == rcfg.RelationPropID).OnClick(func() {
					next := prop.Clone()
					next.Rollup = &database.RollupConfig{
						RelationPropID: cand.ID,
						TargetPropID:   "",
						Calculate:      rcfg.Calculate,
					}
					saveProp(next)
				})
			}
		}, dbGlassMenuBtnOptions())
	})

	var targetProps []database.Property
	if curRel != nil {
		targetDBName := ""
		if curRel.Relation != nil {
			targetDBName = curRel.Relation.TargetDB
		}
		if tDB, _, err := st.Store.ResolveTargetDatabase(targetDBName); err == nil && tDB != nil {
			targetProps = tDB.Properties
		}
	}

	targetName := i18n.T("选择目标属性")
	for _, tp := range targetProps {
		if tp.ID == rcfg.TargetPropID {
			targetName = tp.Name
			break
		}
	}

	ui.Row().Style(style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
		ui.Text(i18n.T("目标属性")).Style(style.FontSize(12.5), style.TextColor(pal.Text))
		tb := ui.Button(targetName).Key("cfg-ro-tgt").Style(style.Height(28), style.Padding(0, 10))
		tb.PopoverMenuButton(func(m *ui.Menu) {
			if len(targetProps) == 0 {
				m.Item(i18n.T("请先配置关联属性")).Disabled(true)
				return
			}
			for _, tp := range targetProps {
				cand := tp
				m.Item(cand.Name).Checked(cand.ID == rcfg.TargetPropID).OnClick(func() {
					next := prop.Clone()
					next.Rollup = &database.RollupConfig{
						RelationPropID: rcfg.RelationPropID,
						TargetPropID:   cand.ID,
						Calculate:      rcfg.Calculate,
					}
					saveProp(next)
				})
			}
		}, dbGlassMenuBtnOptions())
	})

	rollupAggs := []database.AggregationType{
		database.AggShowOriginal,
		database.AggShowUnique,
		database.AggCountAll,
		database.AggCountValues,
		database.AggCountUnique,
		database.AggCountNotEmpty,
		database.AggSum,
		database.AggAverage,
		database.AggMedian,
		database.AggMin,
		database.AggMax,
		database.AggChecked,
		database.AggPercentChecked,
		database.AggEarliestDate,
		database.AggLatestDate,
		database.AggDateRange,
	}
	ui.Row().Style(style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
		ui.Text(i18n.T("计算方式")).Style(style.FontSize(12.5), style.TextColor(pal.Text))
		ab := ui.Button(aggregationLabel(rcfg.Calculate)).Key("cfg-ro-agg").Style(style.Height(28), style.Padding(0, 10))
		ab.PopoverMenuButton(func(m *ui.Menu) {
			for _, agg := range rollupAggs {
				cand := agg
				m.Item(aggregationLabel(cand)).Checked(cand == rcfg.Calculate).OnClick(func() {
					next := prop.Clone()
					next.Rollup = &database.RollupConfig{
						RelationPropID: rcfg.RelationPropID,
						TargetPropID:   rcfg.TargetPropID,
						Calculate:      cand,
					}
					saveProp(next)
				})
			}
		}, dbGlassMenuBtnOptions())
	})
}

func renderFormulaConfigSection(
	st *State,
	db *database.Database,
	prop database.Property,
	saveProp func(database.Property),
	opts Options,
	pal Palette,
) {
	ui.Column().Style(style.Gap(6)).Children(func() {

		ui.Text(i18n.T("公式表达式")).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.Text))

		uimenu.BoundTextArea(st.EditFormulaExpr).
			Placeholder(i18n.T(`if(prop("权重") >= 80, "高优", "常规")`)).
			Style(style.MinHeight(82), style.Padding(8, 10), style.Radius(7), style.Background(pal.Surface), style.BorderWidth(1), style.BorderColor(pal.Border), style.TextColor(pal.Text)).Label(i18n.T("公式表达式"))

		// Property quick-insert chips.
		ui.Row().Key("cfg-fm-chips").Style(style.Wrap(true), style.Gap(4)).Children(func() {

			for _, p := range db.Properties {
				if p.ID == prop.ID {
					continue
				}
				cand := p
				chip := ui.Button(cand.Name).Key("fmc:"+cand.ID).Style(style.Height(22), style.Padding(0, 7))

				chip.OnClick(func() {
					st.EditFormulaExpr.Set(st.EditFormulaExpr.Peek() + fmt.Sprintf(`prop(%q)`, cand.Name))
				})
			}
			for _, snip := range []struct{ label, insert string }{
				{"if()", i18n.T(`if(条件, "是", "否")`)},
				{"dateBetween()", i18n.T(`dateBetween(prop("日期"), today(), "days")`)},
				{"round()", i18n.T(`round(值, 2)`)},
			} {
				sc := snip
				ui.Button(sc.label).Key("fms:"+sc.label).Style(style.Height(22), style.Padding(0, 7)).OnClick(func() {
					st.EditFormulaExpr.Set(st.EditFormulaExpr.Peek() + sc.insert)
				})
			}
		})

		// Live syntax check and record[0] evaluation preview.
		ui.DynamicOn(st.EditFormulaExpr.Get, func(expression string) {
			syntaxErr := database.ValidateFormula(expression)

			if syntaxErr != nil {

				ui.Text(i18n.T("语法错误")+": "+syntaxErr.Error()).Style(style.FontSize(11.5), style.TextColor(pal.Danger))
			} else if expr := strings.TrimSpace(expression); expr != "" {
				var sampleRec *database.Record
				if recs := st.Store.Records(); len(recs) > 0 {
					sampleRec = recs[0]
				}
				val := database.EvaluateFormula(st.Store, sampleRec, expr, opts.Now)
				if val.Kind == database.ValError {

					ui.Text(i18n.T("预览")+": "+val.Error).Style(style.FontSize(11.5), style.TextColor(pal.Danger), style.SingleLine(true))
				} else {
					preview := database.FormatValue(prop, val)
					if preview == "" {
						preview = i18n.T("（空）")
					}

					ui.Text(i18n.T("预览")+": "+preview).Style(style.FontSize(12), style.TextColor(pal.Accent), style.SingleLine(true))
				}
			}

			ui.Row().Style(style.Justify(style.End), style.Padding(2, 0, 0, 0)).Children(func() {

				ui.PrimaryButton(i18n.T("保存公式")).Key("cfg-fm-save").Style(style.Height(28), style.Padding(0, 14)).
					Disabled(syntaxErr != nil).OnClick(func() {
					next := prop.Clone()
					next.Formula = &database.FormulaConfig{Expression: expression}
					saveProp(next)
					st.EditPropOpen.Set(false)
				})
			})
		})
	})
}

func renderNumberFormatSection(
	prop database.Property,
	saveProp func(database.Property),
	pal Palette,
) {
	nc := database.NumberConfig{Format: "number", ShowAs: "number", DivideBy: 100, BarColor: "blue"}
	if prop.Number != nil {
		nc = *prop.Number
		if nc.Format == "" {
			nc.Format = "number"
		}
		if nc.ShowAs == "" {
			nc.ShowAs = "number"
		}
	}

	formats := []struct{ id, label string }{
		{"number", i18n.T("标准数字")},
		{"number_with_commas", i18n.T("千分位")},
		{"percent", i18n.T("百分比")},
		{"yuan", i18n.T("人民币 ¥")},
		{"dollar", i18n.T("美元 $")},
	}
	fmtLabel := formats[0].label
	for _, f := range formats {
		if f.id == nc.Format {
			fmtLabel = f.label
			break
		}
	}
	ui.Row().Style(style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
		ui.Text(i18n.T("数字格式")).Style(style.FontSize(12.5), style.TextColor(pal.Text))
		fb := ui.Button(fmtLabel).Key("cfg-num-fmt").Style(style.Height(26), style.Padding(0, 8))
		fb.PopoverMenuButton(func(m *ui.Menu) {
			for _, f := range formats {
				cand := f
				m.Item(cand.label).Checked(nc.Format == cand.id).OnClick(func() {
					next := prop.Clone()
					cfg := nc
					cfg.Format = cand.id
					next.Number = &cfg
					saveProp(next)
				})
			}
		}, dbGlassMenuBtnOptions())
	})

	styles := []struct{ id, label string }{
		{"number", i18n.T("数字")},
		{"bar", i18n.T("进度条")},
		{"ring", i18n.T("圆环")},
	}
	ui.Row().Style(style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
		ui.Text(i18n.T("展示样式")).Style(style.FontSize(12.5), style.TextColor(pal.Text))
		ui.Row().Key("cfg-num-show").Style(style.Gap(3)).Children(func() {
			for _, s := range styles {
				cand := s
				btn := ui.Button(cand.label).Key(cand.id).Style(style.Height(24), style.Padding(0, 8))
				if nc.ShowAs == cand.id {
					btn.Style(style.Background(pal.AccentSoft)).Style(style.TextColor(pal.Accent))
				}
				btn.OnClick(func() {
					if nc.ShowAs != cand.id {
						next := prop.Clone()
						cfg := nc
						cfg.ShowAs = cand.id
						if cfg.DivideBy <= 0 {
							cfg.DivideBy = 100
						}
						if cfg.BarColor == "" {
							cfg.BarColor = "blue"
						}
						cfg.ShowNumber = true
						next.Number = &cfg
						saveProp(next)
					}
				})
			}
		})
	})
}
