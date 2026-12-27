package dbview

import (
	"strings"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uimenu"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func visibleNonTitleProps(db *database.Database, view *database.ViewConfig, excludeIDs ...string) []database.Property {
	if db == nil {
		return nil
	}
	excluded := make(map[string]bool, len(excludeIDs))
	for _, id := range excludeIDs {
		if id != "" {
			excluded[id] = true
		}
	}
	items := orderedViewProperties(db, view)
	var out []database.Property
	for _, it := range items {
		if !it.vp.Visible || it.prop.Type == database.PropTitle || excluded[it.prop.ID] {
			continue
		}
		out = append(out, it.prop)
	}
	return out
}

func resolveCardOpenMode(view database.ViewConfig) string {
	if view.OpenMode == "" {
		return OpenSidePeek
	}
	return view.OpenMode
}

func recordCopyTitle(st *State, rec *database.Record) string {
	if rec == nil {
		return ""
	}
	if st != nil && st.Store != nil {
		if latest := st.Store.Record(rec.ID); latest != nil {
			rec = latest
		}
	}
	return strings.TrimSpace(rec.Title)
}

func copyRecordTitle(st *State, rec *database.Record, opts Options) bool {
	title := recordCopyTitle(st, rec)
	if title == "" {
		return false
	}
	ui.Current().WriteClipboard(title)
	if opts.OnNotify != nil {
		opts.OnNotify(i18n.T("已复制标题"))
	}
	return true
}

func attachRecordContextMenu(el ui.Element, st *State, rec *database.Record, opts Options) {
	if rec == nil {
		return
	}
	el.OnShortcut(ui.Cmd, ui.KeyC, func() {
		if st != nil && (st.Editing.Peek() || st.EditPopoverOpen.Peek()) {
			return
		}
		copyRecordTitle(st, rec, opts)
	})
	uimenu.Context(el, func(m *ui.Menu) {
		if opts.OnOpenRecord != nil {
			dbMenuItem(m, iconPanelRight, i18n.T("在侧边栏预览")).OnClick(func() {
				opts.OnOpenRecord(rec, OpenSidePeek)
			})
			dbMenuItem(m, iconLayout, i18n.T("居中弹窗打开")).OnClick(func() {
				opts.OnOpenRecord(rec, OpenCenterPeek)
			})
			if rec.Path != "" {
				dbMenuItem(m, iconFileDoc, i18n.T("整页打开")).OnClick(func() {
					opts.OnOpenRecord(rec, OpenFullPage)
				})
			}
			m.Separator()
		}
		title := recordCopyTitle(st, rec)
		dbMenuItem(m, iconCopy, i18n.T("复制标题")).Shortcut(ui.Cmd, ui.KeyC).Disabled(title == "").OnClick(func() {
			copyRecordTitle(st, rec, opts)
		})
		if !opts.ReadOnly && st != nil && st.Store != nil {
			if db := st.Store.SchemaSnapshot(); db != nil {
				if tp := db.TitleProperty(); tp != nil {
					dbMenuItem(m, iconViewForm, i18n.T("重命名")).OnClick(func() {
						st.StartEditCell(rec.ID, tp.ID, rec.Title)
					})
				}
			}
		}
		if !opts.ReadOnly {
			m.Separator()
			dbDangerMenuItem(m, iconTrash, i18n.T("移到废纸篓")).OnClick(func() {
				trashSingleRecord(st, rec, opts)
			})
		}
	})
}

func resolveCoverImageURL(db *database.Database, rec *database.Record, coverSource string) string {
	if rec == nil {
		return ""
	}
	switch {
	case coverSource == "cover":
		return strings.TrimSpace(rec.Cover)
	case strings.HasPrefix(coverSource, "prop:") && db != nil:
		pid := strings.TrimPrefix(coverSource, "prop:")
		if prop, idx := db.PropertyByID(pid); idx >= 0 {
			v := rec.ValueFor(*prop)
			for _, item := range v.List {
				if s := strings.TrimSpace(item); s != "" {
					return s
				}
			}
			if s := strings.TrimSpace(v.Text); s != "" {
				return s
			}
		}
	}
	return ""
}

func excerptPreviewText(rec *database.Record) string {
	if rec == nil {
		return ""
	}
	s := strings.TrimSpace(rec.Excerpt)
	if s == "" {
		s = strings.TrimSpace(rec.Body)
	}
	if s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) > 160 {
		s = string(runes[:160]) + "…"
	}
	return s
}

func renderCardPreview(
	db *database.Database,
	rec *database.Record,
	coverSource string,
	fitImage bool,
	height float32,
	showEmptyFallback bool,
	opts Options,
	pal Palette,
) {
	if rec == nil || coverSource == "" || coverSource == "none" || height <= 0 {
		return
	}

	if coverSource == "content" {
		txt := excerptPreviewText(rec)
		box := ui.Column().Key("prev-content:"+rec.ID).Style(style.Height(height), style.Background(pal.Surface), style.BorderColor(pal.Border.Alpha(0.75)), style.Padding(14, 14), style.Overflow(style.Clip), style.BorderWidth(0, 0, 1, 0))
		box.Children(func() {
			if txt != "" {
				ui.Text(txt).Style(style.FontSize(12), style.LineHeight(1.6), style.TextColor(pal.TextMuted))
			} else {
				ui.Box().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Text(i18n.T("暂无正文内容")).Style(style.FontSize(12), style.TextColor(pal.TextMuted.Alpha(0.55)))
				})
			}
		})
		return
	}

	imgURL := resolveCoverImageURL(db, rec, coverSource)
	if imgURL != "" && opts.LoadImage != nil {
		if bmp := opts.LoadImage(rec.Path, imgURL); bmp != nil {
			fit := ui.Cover
			if fitImage {
				fit = ui.Contain
			}
			ui.Box().Key("prev-img:"+rec.ID).Style(style.Height(height), style.Background(pal.Surface), style.BorderColor(pal.Border.Alpha(0.75)), style.Overflow(style.Clip), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Image(bmp).Fit(fit).Key("img:"+rec.ID).Style(style.Width(style.Percent(100)), style.Height(height))
			})
			return
		}
	}

	if !showEmptyFallback {
		return
	}

	if txt := excerptPreviewText(rec); txt != "" {
		ui.Column().Key("prev-excerpt:"+rec.ID).Style(style.Height(height), style.Background(pal.Surface), style.BorderColor(pal.Border.Alpha(0.75)), style.Padding(14, 14), style.Gap(6), style.Overflow(style.Clip), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
				ui.Icon(iconFileDoc).Style(style.FontSize(11), style.TextColor(pal.TextMuted.Alpha(0.45)))
				ui.Box().Style(style.Height(1), style.Grow(1), style.Background(pal.Border.Alpha(0.5)))
			})
			ui.Text(txt).Style(style.FontSize(12), style.LineHeight(1.6), style.TextColor(pal.TextMuted))
		})
		return
	}

	ui.Box().Key("prev-empty:"+rec.ID).Style(style.Height(height), style.Background(pal.Surface), style.BorderColor(pal.Border.Alpha(0.75)), style.Align(style.Center), style.Justify(style.Center), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Icon(iconImage).Style(style.FontSize(22), style.TextColor(pal.TextMuted.Alpha(0.32)))
	})
}

func renderCardTitleRow(
	st *State,
	db *database.Database,
	rec *database.Record,
	showIcon bool,
	wrapTitle bool,
	opts Options,
	pal Palette,
	consumed ...*bool,
) bool {
	if rec == nil || db == nil {
		return false
	}
	tp := db.TitleProperty()
	isEditing := func() bool {
		return tp != nil && st.Editing.Get() && st.EditRecordID.Get() == rec.ID && st.EditPropID.Get() == tp.ID && !opts.ReadOnly
	}
	ui.DynamicOn(isEditing, func(editing bool) {
		if editing {
			in := uimenu.InlineInput(&st.EditText, func() { st.CommitTextEdit(opts) }, st.CancelEdit, nil)
			in.Style(style.Grow(1)).Style(style.MinWidth(0)).Style(style.Height(26)).Style(style.Padding(2, 6)).Style(style.Radius(5)).
				Style(style.Background(pal.Paper)).Style(style.BorderWidth(1), style.BorderColor(pal.Accent)).Style(style.TextColor(pal.Text)).
				AutoFocus().Label(tp.Name)
			in.OnClick(func() {
				if len(consumed) > 0 && consumed[0] != nil {
					*consumed[0] = true
				}
			})
			st.selectEditText(in)
			st.EditFocusPending = false
			return
		}

		title := strings.TrimSpace(rec.Title)
		if title == "" {
			title = i18n.T("未命名")
		}
		ui.Row().Key("card-title:"+rec.ID).Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			if showIcon {
				if rec.Icon != "" {
					ui.Text(rec.Icon).Style(style.FontSize(14), style.NoWrap(true))
				} else {
					ui.Icon(iconFileDoc).Style(style.FontSize(13), style.TextColor(pal.TextMuted.Alpha(0.75)))
				}
			}
			lbl := ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(pal.Text), style.Grow(1), style.MinWidth(0))
			if wrapTitle {
				lbl.Style(style.Wrap(true))
			} else {
				lbl.Style(style.SingleLine(true))
			}
			if !opts.ReadOnly && tp != nil {
				editBtn := ui.Box().Key("card-edit:"+rec.ID).
					Style(style.Width(20), style.Height(20), style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer), style.Opacity(0.45), style.Hover(style.Opacity(1), style.Background(pal.RowHover))).
					Tooltip(i18n.T("重命名"))
				editBtn.Children(func() {
					ui.Icon(iconViewForm).Style(style.FontSize(11.5), style.TextColor(pal.TextMuted))
				})
				editBtn.OnClick(func() {
					if len(consumed) > 0 && consumed[0] != nil {
						*consumed[0] = true
					}
					st.StartEditCell(rec.ID, tp.ID, rec.Title)
				})
			}
		})
	})
	return tp != nil && st.Editing.Peek() && st.EditRecordID.Peek() == rec.ID && st.EditPropID.Peek() == tp.ID && !opts.ReadOnly
}

func renderCardProperties(
	st *State,
	rec *database.Record,
	props []database.Property,
	compactInline bool,
	opts Options,
	pal Palette,
	consumed ...*bool,
) {
	if rec == nil || len(props) == 0 {
		return
	}
	var flag *bool
	if len(consumed) > 0 {
		flag = consumed[0]
	}

	if compactInline {
		ui.Row().Key("cprops:"+rec.ID).Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			for _, prop := range props {
				p := prop
				val := rec.ValueFor(p)
				if p.Type != database.PropCheckbox && val.IsEmpty() {
					continue
				}
				renderCompactCardProp(st, rec, p, val, true, opts, pal, flag)
			}
		})
		return
	}

	hasAny := false
	for _, p := range props {
		if p.Type == database.PropCheckbox || !rec.ValueFor(p).IsEmpty() {
			hasAny = true
			break
		}
	}
	if !hasAny {
		return
	}

	ui.Column().Key("cprops:"+rec.ID).Style(style.Gap(5), style.MinWidth(0)).Children(func() {
		for _, prop := range props {
			p := prop
			val := rec.ValueFor(p)
			if p.Type != database.PropCheckbox && val.IsEmpty() {
				continue
			}
			renderCompactCardProp(st, rec, p, val, false, opts, pal, flag)
		}
	})
}

func renderCompactCardProp(
	st *State,
	rec *database.Record,
	prop database.Property,
	val database.Value,
	inlineRow bool,
	opts Options,
	pal Palette,
	consumed *bool,
) {
	markConsumed := func() {
		if consumed != nil {
			*consumed = true
		}
	}
	readOnly := opts.ReadOnly ||
		prop.Type == database.PropCreatedTime ||
		prop.Type == database.PropEditedTime ||
		prop.Type == database.PropUniqueID ||
		prop.Type == database.PropRollup ||
		prop.Type == database.PropFormula

	popoverOpen := func() bool {
		return !readOnly && st.EditPopoverOpen.Get() && st.ActivePopoverRecordID.Get() == rec.ID && st.ActivePopoverPropID.Get() == prop.ID
	}

	switch prop.Type {
	case database.PropCheckbox:
		checked := val.Kind == database.ValBool && val.Bool
		row := ui.Row().Key("cp:"+prop.ID).Style(style.Gap(5), style.Align(style.Center))
		if !readOnly {
			row.Style(style.Cursor(style.CursorPointer))
		}
		row.Children(func() {
			be := beTablePalette(pal)
			cb := renderBeuiCheckbox("cchk", &checked, false, 15, 4.5, readOnly, prop.Name+": "+rec.Title, be)
			if !inlineRow {
				ui.Text(prop.Name).Style(style.FontSize(11.5), style.TextColor(pal.TextMuted), style.SingleLine(true))
			}
			cb.OnChange(func() {
				if !readOnly {
					markConsumed()
					st.setCellAndNotify(rec.ID, prop.ID, database.BoolValue(checked), opts)
				}
			})
		})

	case database.PropSelect, database.PropStatus:
		withDot := prop.Type == database.PropStatus
		opt := findOption(prop, val.Text)
		pillBtn := ui.Row().Key("cp:" + prop.ID).Style(style.Align(style.Center))
		if !readOnly {
			pillBtn.Style(style.Cursor(style.CursorPointer))
		}
		pillBtn.Children(func() {
			renderTagPill(val.Text, opt.Color, withDot, pal)
		})
		pillBtn.OnClick(func() {
			if !readOnly {
				markConsumed()
				st.OpenCellPopover(rec, prop, opts.Now)
			}
		})
		ui.Show(popoverOpen, func() {
			cellPopover(pillBtn, st, rec, prop, opts, pal)
		})

	case database.PropMultiSelect, database.PropPerson, database.PropFiles, database.PropRelation:
		pillBtn := ui.Row().Key("cp:"+prop.ID).Style(style.Align(style.Center), style.MinWidth(0))
		if !readOnly {
			pillBtn.Style(style.Cursor(style.CursorPointer))
		}
		pillBtn.Children(func() {
			renderTagListCell(prop, relationDisplayLabels(st, prop, val.List), !inlineRow, pal)
		})
		pillBtn.OnClick(func() {
			if !readOnly {
				markConsumed()
				st.OpenCellPopover(rec, prop, opts.Now)
			}
		})
		ui.Show(popoverOpen, func() {
			cellPopover(pillBtn, st, rec, prop, opts, pal)
		})

	case database.PropDate:
		txt := database.FormatValue(prop, val)
		dateBtn := ui.Row().Key("cp:"+prop.ID).Style(style.Padding(1, 4), style.Radius(4), style.Align(style.Center))
		if !readOnly {
			dateBtn.Style(style.Cursor(style.CursorPointer))
			dateBtn.Style(style.Hover(style.Background(pal.Surface)))
		}
		dateBtn.Children(func() {
			ui.Text(txt).Style(style.FontSize(12), style.TextColor(pal.TextMuted), style.SingleLine(true))
		})
		dateBtn.OnClick(func() {
			if !readOnly {
				markConsumed()
				st.OpenCellPopover(rec, prop, opts.Now)
			}
		})
		ui.Show(popoverOpen, func() {
			cellPopover(dateBtn, st, rec, prop, opts, pal)
		})

	case database.PropNumber:
		row := ui.Row().Key("cp:"+prop.ID).Style(style.Gap(5), style.Align(style.Center))
		if !inlineRow {
			row.Style(style.AlignSelf(style.Start)).Style(style.Padding(2, 7)).Style(style.Radius(6)).Style(style.Background(pal.Surface))
		}
		row.Children(func() {
			if !inlineRow {
				ui.Text(prop.Name).Style(style.FontSize(11), style.TextColor(pal.TextMuted), style.SingleLine(true))
			}
			renderNumberCell(prop, val, true, pal)
		})

	case database.PropRollup, database.PropFormula:
		if val.Kind == database.ValError {
			ui.Text(val.Error).Style(style.FontSize(11.5), style.TextColor(pal.Danger), style.SingleLine(true))
			return
		}
		if val.Kind == database.ValStringList && len(val.List) > 0 {
			ui.Row().Key("cp:"+prop.ID).Style(style.Align(style.Center), style.MinWidth(0)).Children(func() {
				renderTagListCell(prop, val.List, !inlineRow, pal)
			})
			return
		}
		if val.Kind == database.ValNumber {
			row := ui.Row().Key("cp:"+prop.ID).Style(style.Gap(4), style.Align(style.Center))
			row.Children(func() {
				if !inlineRow {
					ui.Text(prop.Name+":").Style(style.FontSize(11.5), style.TextColor(pal.TextMuted), style.SingleLine(true))
				}
				renderNumberCell(prop, val, true, pal)
			})
			return
		}
		txt := database.FormatValue(prop, val)
		if txt == "" {
			return
		}
		ui.Box().Key("cp:" + prop.ID).Style(style.MinWidth(0)).Children(func() {
			ui.Text(txt).Style(style.FontSize(12), style.TextColor(pal.TextMuted), style.SingleLine(true))
		})

	case database.PropUniqueID:
		ui.Box().Key("cp:"+prop.ID).Style(style.Padding(1, 5), style.Radius(4), style.Background(pal.Surface)).Children(func() {
			ui.Text(val.Text).Style(style.FontSize(11), style.FontWeight(500), style.TextColor(pal.TextMuted), style.SingleLine(true))
		})

	default:
		txt := dateText(prop, val, opts)
		if txt == "" {
			return
		}
		ui.Box().Key("cp:" + prop.ID).Style(style.MinWidth(0)).Children(func() {
			ui.Text(txt).Style(style.FontSize(12), style.TextColor(pal.TextMuted), style.SingleLine(true))
		})
	}
}

// onRecordClick distinguishes opening record details from opening the document.
// A keyboard activation follows the same path as a single click.
func onRecordClick(el ui.Element, single, double func()) {
	wasDouble := false
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 {
			wasDouble = ev.Clicks == 2
			if wasDouble {
				double()
			}
		} else if ev.Kind == ui.PointerCancel {
			wasDouble = false
		}
	})
	el.OnClick(func() {
		if !wasDouble {
			single()
		}
		wasDouble = false
	})
}
