package dbview

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uiscroll"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	tlDragNone uint8 = iota
	tlDragMove
	tlDragLeft
	tlDragRight
)

const (
	tlHeaderH = float32(48)
	tlRowH    = float32(40)
)

type timelineScaleSpec struct {
	id         string
	label      string
	dayW       float32
	spanBefore int
	spanAfter  int
}

func timelineZoomLevels() []timelineScaleSpec {
	return []timelineScaleSpec{
		{id: "hour", label: i18n.T("小时"), dayW: 144, spanBefore: 4, spanAfter: 10},
		{id: "day", label: i18n.T("天"), dayW: 56, spanBefore: 14, spanAfter: 42},
		{id: "week", label: i18n.T("周"), dayW: 32, spanBefore: 28, spanAfter: 84},
		{id: "biweek", label: i18n.T("双周"), dayW: 22, spanBefore: 42, spanAfter: 126},
		{id: "month", label: i18n.T("月"), dayW: 16, spanBefore: 45, spanAfter: 135},
		{id: "quarter", label: i18n.T("季度"), dayW: 7, spanBefore: 90, spanAfter: 270},
		{id: "year", label: i18n.T("年"), dayW: 3, spanBefore: 180, spanAfter: 540},
	}
}

func timelineScaleFor(zoom string) timelineScaleSpec {
	levels := timelineZoomLevels()
	for _, s := range levels {
		if s.id == zoom {
			return s
		}
	}
	return levels[4] // month
}

func timelineZoomLabel(zoom string) string {
	return timelineScaleFor(zoom).label
}

func timelineView(
	st *State,
	view database.ViewConfig,
	db *database.Database,
	res *database.QueryResult,
	opts Options,
	pal Palette,
) {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	loc := now.Location()
	if loc == nil {
		loc = time.UTC
	}
	today := dateOnly(now.In(loc))

	tcfg := database.TimelineViewConfig{Zoom: "month", ShowTable: true}
	if view.Timeline != nil {
		tcfg = *view.Timeline
		if tcfg.Zoom == "" {
			tcfg.Zoom = "month"
		}
	}
	startProp, isBuiltinDate, _ := resolveDateBinding(db, tcfg.StartPropID)

	var endProp *database.Property
	if !isBuiltinDate && tcfg.EndPropID != "" && tcfg.EndPropID != startProp.ID {
		if p, idx := db.PropertyByID(tcfg.EndPropID); idx >= 0 {
			endProp = p
		}
	}

	spec := timelineScaleFor(tcfg.Zoom)
	if st.TimelineTableWidth <= 0 {
		st.TimelineTableWidth = 250
	}
	leftW := float32(0)
	if tcfg.ShowTable {
		leftW = min(max(st.TimelineTableWidth, 180), 420)
	}

	// Determine canvas date bounds encompassing today + scheduled items.
	originDay := today.AddDate(0, 0, -spec.spanBefore)
	maxDay := today.AddDate(0, 0, spec.spanAfter)
	if res != nil {
		for _, r := range res.Rows {
			sDay, eDay, _, _, ok := parseRecordDateRange(r, startProp, endProp, loc)
			if !ok {
				continue
			}
			lo := sDay.AddDate(0, 0, -14)
			hi := eDay.AddDate(0, 0, 14)
			if lo.Before(originDay) && daysBetween(lo, today) <= 900 {
				originDay = lo
			}
			if hi.After(maxDay) && daysBetween(today, hi) <= 900 {
				maxDay = hi
			}
		}
	}
	totalDays := max(14, daysBetween(originDay, maxDay)+1)
	canvasW := float32(totalDays) * spec.dayW
	todayX := float32(daysBetween(originDay, today)) * spec.dayW

	colorProp := resolveColorProp(db, tcfg.ColorPropID)

	items := buildTableItems(view, res)
	readOnlyDate := opts.ReadOnly || startProp.Type != database.PropDate
	openMode := resolveCardOpenMode(view)

	tlRoot := ui.Column().Key("tl-root").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0))
	tlRoot.Children(func() {
		scrollerW := ui.NewSignal(st.rememberWidth("tl:"+view.ID, 0))

		leftWFn := func() float32 {
			if !tcfg.ShowTable {
				return 0
			}
			if st.colResizeProp.Get() == "__tl_table" && st.colResizeW.Get() > 0 {
				return st.colResizeW.Get()
			}
			return leftW
		}
		viewportWFn := func() float32 {
			if sw := scrollerW.Get(); sw > 0 {
				return sw
			}
			if rw := tlRoot.Size().Get().Width; rw > 0 {
				return rw
			}
			return 900
		}
		contentWFn := func() float32 {
			return max(viewportWFn(), leftWFn()+canvasW)
		}

		// 1. Sub-toolbar at the top (Show Table toggle, explicit bindings, Today jump, Left/Right scroll, Zoom selector).
		renderTimelineSubToolbar(st, &view, db, tcfg, startProp, colorProp, spec, today, originDay, todayX, leftWFn, canvasW, viewportWFn, opts, pal)
		if isBuiltinDate && len(datePropertiesOf(db)) == 0 {
			action := ""
			if !opts.ReadOnly {
				action = "+ " + i18n.T("添加「排期」字段")
			}
			renderFallbackBindingBanner("tl-fallback", i18n.T("当前按「修改时间」展示"), action, pal, func() {
				addDefaultDateProperty(st, db, view, opts)
			})
		}
		ui.Box().Style(style.Height(1), style.Background(pal.Border))

		// 2. Horizontally scrollable Timeline ruler + virtualized rows.
		var scrollerX ui.Element
		ui.Column().Key("tl-x-wrap").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
			scrollerX = ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Align(style.Stretch), style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Key("tl-x")
			uiscroll.Attach(scrollerX, uiscroll.Options{Horizontal: true, Track: st.TimelineScrollX})
		})

		// Center near Today on initial entry or zoom change (queued on ScrollState for first layout).
		centerKey := view.ID + ":" + spec.id
		if st.TimelineCenteredKey != centerKey {
			st.TimelineCenteredKey = centerKey
			lw := leftWFn()
			vw := viewportWFn()
			laneW := max(200, vw-lw)
			targetX := todayX - laneW*0.28
			maxScroll := max(float32(0), lw+canvasW-vw)
			st.TimelineScrollX.ScrollTo(min(maxScroll, max(0, targetX)), 0)
		}
		if initW := scrollerX.Size().Get().Width; initW > 0 {
			st.rememberWidth("tl:"+view.ID, initW)
			ui.Current().After(0, func() {
				scrollerW.Set(initW)
			})
		}
		ui.Watch(func() float32 { return scrollerX.Size().Get().Width }, func(sw, _ float32) {
			if sw > 0 {
				st.rememberWidth("tl:"+view.ID, sw)
				scrollerW.Set(sw)
			}
		})

		scrollerX.Children(func() {
			ui.Column().Key("tl-inner").Style(style.Width(contentWFn), style.Grow(1), style.MinHeight(0)).Children(func() {
				// Top sticky timeline ruler + optional frozen left table header.
				renderTimelineHeaderRow(st, leftWFn, canvasW, contentWFn, st.TimelineScrollX.X, viewportWFn, originDay, totalDays, today, todayX, spec, tcfg.ShowTable, pal)

				// Synchronized rows list.
				st.TimelineRowScroll = ui.List(items, func(it tableItem) string { return it.key }, func(it tableItem, row ui.ListRow) {
					switch it.kind {
					case itemGroupHeader:
						renderGroupHeaderRow(st, &view, it.group, contentWFn, st.TimelineScrollX.X, opts, pal)
					case itemAddRow:
						renderTimelineAddRow(st, db, startProp, it.groupProp, it.groupValue, today, contentWFn, st.TimelineScrollX.X, opts, pal)
					case itemRecord:
						renderTimelineRecordRow(st, &view, db, res, it.record, startProp, endProp, colorProp,
							originDay, totalDays, today, todayX, spec, leftWFn, canvasW, contentWFn, st.TimelineScrollX.X, viewportWFn,
							tcfg.ShowTable, readOnlyDate, openMode, opts, pal, loc)
					}
				}).Style(style.Grow(1), style.MinHeight(0)).MoveAnimation(dbSpringList)
				st.TimelineRowScroll.Key("tl-rows").TrackScroll(st.TimelineRowScrollPosition)
			})
		})
	})
}

func renderTimelineSubToolbar(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	tcfg database.TimelineViewConfig,
	startProp database.Property,
	colorProp *database.Property,
	spec timelineScaleSpec,
	today, originDay time.Time,
	todayX float32,
	leftW func() float32,
	canvasW float32,
	viewportW func() float32,
	opts Options,
	pal Palette,
) {
	anchorLabel := func() string {
		laneW := max(200, viewportW()-leftW())
		centerDays := int((st.TimelineScrollX.X() + laneW*0.35) / max(1, spec.dayW))
		anchorDate := originDay.AddDate(0, 0, centerDays)
		return fmt.Sprintf(i18n.T("%d 年 %d 月"), anchorDate.Year(), int(anchorDate.Month()))
	}

	ui.Row().Key("tl-bar").Style(style.Height(40), style.Padding(4, 18), style.Gap(8), style.Align(style.Center)).Children(func() {
		tblBtn := toolbarPillBtn("tl-toggle-tbl", iconPanelRight, i18n.T("显示表格"), tcfg.ShowTable, pal)
		tblBtn.OnClick(func() {
			vc := view.Clone()
			ensureTimelineConfig(&vc, db).ShowTable = !tcfg.ShowTable
			saveViewAndNotify(st, vc, opts)
		})

		ui.Text(anchorLabel).Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(pal.Text), style.SingleLine(true))

		dateBtn := renderFieldBindingPill("tl-bind-date", i18n.T("时间"), startProp.Name, startProp.Type != database.PropDate, pal)
		dateBtn.PopoverMenuButton(func(m *ui.Menu) {
			appendDatePropMenuItems(m, db, startProp.ID, false, opts.ReadOnly, func(propID string) {
				vc := view.Clone()
				ensureTimelineConfig(&vc, db).StartPropID = propID
				saveViewAndNotify(st, vc, opts)
			}, func() {
				addDefaultDateProperty(st, db, *view, opts)
			})
		}, dbGlassMenuBtnOptions())

		colorLabel := i18n.T("无")
		if colorProp != nil {
			colorLabel = colorProp.Name
		}
		colorBtn := renderFieldBindingPill("tl-bind-color", i18n.T("配色"), colorLabel, colorProp == nil, pal)
		colorBtn.PopoverMenuButton(func(m *ui.Menu) {
			appendColorPropMenuItems(m, db, colorProp, tcfg.ColorPropID, i18n.T("不按属性着色"), opts.ReadOnly, func(propID string) {
				vc := view.Clone()
				ensureTimelineConfig(&vc, db).ColorPropID = propID
				saveViewAndNotify(st, vc, opts)
			}, func() {
				addDefaultStatusProperty(st, db, *view, opts)
			})
		}, dbGlassMenuBtnOptions())

		ui.Spacer()

		prevBtn := ui.Box().Key("tl-prev").Style(style.Width(26), style.Height(26)).Style(style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Focusable().Role(ui.RoleButton).Label(i18n.T("向左滚动")).Tooltip(i18n.T("向左滚动"))
		prevBtn.Style(style.Hover(style.Background(pal.RowHover)))
		prevBtn.Children(func() {
			ui.Icon(iconChevronLeft).Style(style.FontSize(14), style.TextColor(pal.TextMuted))
		})
		prevBtn.OnClick(func() {
			laneW := max(200, viewportW()-leftW())
			st.TimelineScrollX.ScrollTo(max(0, st.TimelineScrollX.X()-laneW*0.45), 0)
		})

		todayBtn := ui.Button(i18n.T("今天")).Key("tl-today").Style(style.Height(26), style.Padding(0, 10))
		todayBtn.OnClick(func() {
			lw, vw := leftW(), viewportW()
			laneW := max(200, vw-lw)
			maxScroll := max(float32(0), lw+canvasW-vw)
			target := todayX - laneW*0.28
			st.TimelineScrollX.ScrollTo(min(maxScroll, max(0, target)), 0)
		})

		nextBtn := ui.Box().Key("tl-next").Style(style.Width(26), style.Height(26)).Style(style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Focusable().Role(ui.RoleButton).Label(i18n.T("向右滚动")).Tooltip(i18n.T("向右滚动"))
		nextBtn.Style(style.Hover(style.Background(pal.RowHover)))
		nextBtn.Children(func() {
			ui.Icon(iconChevronRight).Style(style.FontSize(14), style.TextColor(pal.TextMuted))
		})
		nextBtn.OnClick(func() {
			lw, vw := leftW(), viewportW()
			laneW := max(200, vw-lw)
			maxScroll := max(float32(0), lw+canvasW-vw)
			st.TimelineScrollX.ScrollTo(min(maxScroll, st.TimelineScrollX.X()+laneW*0.45), 0)
		})

		zBtn := ui.ButtonBase().Key("tl-zoom-btn").Style(style.Height(26), style.Padding(0, 10), style.Radius(6), style.Background(pal.Surface), style.BorderWidth(1), style.BorderColor(pal.Border), style.Gap(5), style.Align(style.Center), style.Cursor(style.CursorPointer)).Role(ui.RoleMenuButton).Label(i18n.T("缩放粒度") + ": " + spec.label)
		zBtn.Style(style.Hover(style.Background(pal.RowHover)))
		zBtn.Children(func() {
			ui.Text(spec.label).Style(style.FontSize(12.5), style.TextColor(pal.Text), style.SingleLine(true))
			ui.Icon(iconChevronDown).Style(style.FontSize(12), style.TextColor(pal.TextMuted))
		})
		zBtn.PopoverMenuButton(func(m *ui.Menu) {
			for _, z := range timelineZoomLevels() {
				cand := z
				m.Item(cand.label).Checked(cand.id == spec.id).OnClick(func() {
					vc := view.Clone()
					ensureTimelineConfig(&vc, db).Zoom = cand.id
					saveViewAndNotify(st, vc, opts)
				})
			}
		}, dbGlassMenuBtnOptions())
	})
}

func renderTimelineHeaderRow(
	st *State,
	leftW func() float32,
	canvasW float32,
	contentW, scrollX, viewportW func() float32,
	originDay time.Time,
	totalDays int,
	today time.Time,
	todayX float32,
	spec timelineScaleSpec,
	showTable bool,
	pal Palette,
) {
	head := ui.Box().Key("tl-head").Style(style.Width(contentW), style.Height(tlHeaderH), style.NoShrink(true), style.Background(pal.HeaderBg), style.BorderColor(pal.Border), style.Overflow(style.Clip), style.BorderWidth(0, 0, 1, 0))
	head.Children(func() {
		ruler := ui.Box().Key("tl-ruler").Style(style.PaddingStart(leftW), style.Width(func() float32 { return leftW() + canvasW }), style.Height(tlHeaderH))
		ruler.Draw(func(p *ui.Painter, r ui.Rect) {
			lw := leftW()
			sx := scrollX()
			vw := viewportW()
			canvasX := r.X + lw
			p.Clip(ui.Rect{X: canvasX, Y: r.Y, W: r.W - lw, H: r.H}, 0, func() {
				visStart := max(float32(0), sx-120)
				visEnd := min(canvasW, sx+vw+120)

				// Divider between top tier (Month/Year) and bottom tier (Days/Hours/Months).
				p.Line(canvasX+visStart, r.Y+24, canvasX+visEnd, r.Y+24, 1, pal.Border)

				dayStart := max(0, int(math.Floor(float64(visStart/spec.dayW)))-1)
				dayEnd := min(totalDays-1, int(math.Ceil(float64(visEnd/spec.dayW)))+1)

				// Sticky current-month label at left visible edge before first month boundary.
				firstVisDayIdx := min(totalDays-1, max(0, int(math.Floor(float64(sx/spec.dayW)))))
				firstVisDay := originDay.AddDate(0, 0, firstVisDayIdx)
				stickyMonthX := canvasX + sx + 8
				nextMonthX := canvasX + float32(totalDays)*spec.dayW

				for dIdx := dayStart; dIdx <= dayEnd; dIdx++ {
					day := originDay.AddDate(0, 0, dIdx)
					x := canvasX + float32(dIdx)*spec.dayW
					isTodayCol := day.Year() == today.Year() && day.Month() == today.Month() && day.Day() == today.Day()

					// Top tier: month/year markers on 1st of month.
					if day.Day() == 1 {
						if dIdx > 0 {
							p.Line(x, r.Y, x, r.Y+24, 1, pal.BorderStrong)
						}
						if x > stickyMonthX && x < nextMonthX {
							nextMonthX = x
						}
						lbl := fmt.Sprintf("%d/%02d", day.Year(), int(day.Month()))
						p.Text(p.ShapeText(lbl, style.FontSize(11.5), 0), x+6, r.Y+5, pal.TextMuted)
					}

					// Bottom tier ticks by zoom density.
					switch spec.id {
					case "hour":
						p.Line(x, r.Y+24, x, r.Y+tlHeaderH, 1, pal.BorderStrong)
						if !isTodayCol {
							p.Text(p.ShapeText(day.Format("01-02"), style.FontSize(11), 0), x+4, r.Y+29, pal.Text)
						}
						for h := 6; h < 24; h += 6 {
							hx := x + float32(h)/24*spec.dayW
							p.Line(hx, r.Y+36, hx, r.Y+tlHeaderH, 1, pal.Border)
							p.Text(p.ShapeText(fmt.Sprintf("%02d:00", h), style.FontSize(9.5), 0), hx+2, r.Y+30, pal.TextMuted)
						}
					case "day", "week":
						p.Line(x, r.Y+24, x, r.Y+tlHeaderH, 1, pal.Border)
						if !isTodayCol {
							p.Text(p.ShapeText(fmt.Sprintf("%d", day.Day()), style.FontSize(11), 0), x+4, r.Y+29, pal.TextMuted)
						}
					case "biweek":
						if day.Weekday() == time.Monday || day.Day() == 1 {
							p.Line(x, r.Y+24, x, r.Y+tlHeaderH, 1, pal.Border)
							if !isTodayCol {
								p.Text(p.ShapeText(fmt.Sprintf("%d", day.Day()), style.FontSize(10.5), 0), x+3, r.Y+29, pal.TextMuted)
							}
						}
					case "month":
						if day.Weekday() == time.Monday {
							p.Line(x, r.Y+24, x, r.Y+tlHeaderH, 1, pal.Border)
							if !isTodayCol {
								p.Text(p.ShapeText(fmt.Sprintf("%d", day.Day()), style.FontSize(10.5), 0), x+3, r.Y+29, pal.TextMuted)
							}
						}
					default: // quarter, year
						if day.Day() == 1 {
							p.Line(x, r.Y+24, x, r.Y+tlHeaderH, 1, pal.Border)
							p.Text(p.ShapeText(fmt.Sprintf(i18n.T("%d月"), int(day.Month())), style.FontSize(10.5), 0), x+4, r.Y+29, pal.TextMuted)
						}
					}
				}

				if nextMonthX-stickyMonthX >= 68 {
					p.Text(p.ShapeText(fmt.Sprintf("%d/%02d", firstVisDay.Year(), int(firstVisDay.Month())), style.FontSize(11.5), 0), stickyMonthX, r.Y+5, pal.TextMuted)
				}

				// Today badge centered in Today's column.
				txCenter := canvasX + todayX + spec.dayW*0.5
				if txCenter >= canvasX+visStart-20 && txCenter <= canvasX+visEnd+20 {
					bw := min(max(float32(26), spec.dayW-4), float32(32))
					badge := ui.Rect{X: txCenter - bw*0.5, Y: r.Y + 27, W: bw, H: 18}
					p.Fill(badge, pal.Danger, 9)
					p.Text(p.ShapeText(fmt.Sprintf("%02d", today.Day()), style.FontSize(10.5), 0), txCenter-7.5, badge.Y+2.5, pal.OnSolid)
				}
			})
		})

		if showTable {
			frozen := ui.Row().Key("tl-fz-head").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Width(leftW), style.Background(pal.HeaderBg), style.Align(style.Center), style.Padding(0, 0, 0, 12), style.BorderColor(pal.Border), style.BorderWidth(0, 1, 0, 0), style.X(scrollX))
			frozen.Style(style.When(func() bool { return scrollX() > 0.5 }, style.Shadow(style.BoxShadow{X: 2, Y: 0, Blur: 8, Spread: 0, Color: pal.ShadowEdge})))
			frozen.Children(func() {
				ui.Icon(iconPropTitle).Style(style.FontSize(12), style.TextColor(pal.TextMuted))
				ui.Box().Style(style.Width(6))
				ui.Text(i18n.T("名称")).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.TextMuted), style.SingleLine(true), style.Grow(1), style.MinWidth(0))

				// Left table resize grip.
				grip := ui.Box().Key("tl-tbl-resize").Style(style.Width(6), style.Height(tlHeaderH), style.NoShrink(true), style.Cursor(style.CursorResizeEW))
				width := leftW()
				onPointerDrag(grip, func(kind ui.PointerEventKind, dx, _ float32) {
					switch kind {
					case ui.PointerPress:
						width = leftW()
						st.colResizeProp.Set("__tl_table")
						st.colResizeW.Set(width)
					case ui.PointerMove:
						if dx != 0 {
							width = min(max(width+dx, 180), 420)
							st.TimelineTableWidth = width
							st.colResizeProp.Set("__tl_table")
							st.colResizeW.Set(width)
						}
					case ui.PointerRelease, ui.PointerCancel:
						st.colResizeProp.Set("")
						st.colResizeW.Set(0)
					}
				})
			})
		}
	})
}

func renderTimelineAddRow(
	st *State,
	db *database.Database,
	startProp database.Property,
	groupProp string,
	groupVal database.Value,
	today time.Time,
	contentW, scrollX func() float32,
	opts Options,
	pal Palette,
) {
	if opts.ReadOnly {
		return
	}
	row := ui.Box().Key("tl-add:"+groupProp+":"+groupVal.PlainString()).
		Style(style.Width(contentW), style.Height(34), style.Background(pal.Paper), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0))
	row.Style(style.Hover(style.Background(pal.RowHover)))
	row.Children(func() {
		inner := ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Width(200), style.Padding(0, 14), style.Gap(6), style.Align(style.Center), style.Cursor(style.CursorPointer), style.X(scrollX))

		inner.Children(func() {
			ui.Icon(iconPlus).Style(style.FontSize(13), style.TextColor(pal.TextMuted))
			ui.Text(i18n.T("新建")).Style(style.FontSize(13), style.TextColor(pal.TextMuted), style.SingleLine(true))
		})
		row.OnClick(func() {
			initial := make(map[string]database.Value, 2)
			if startProp.Type == database.PropDate {
				initial[startProp.ID] = database.DateRangeValue(today.Format("2006-01-02"), "", false)
			}
			if groupProp != "" && !groupVal.IsEmpty() {
				initial[groupProp] = groupVal
			}
			createRecordWithInitial(st, db, initial, opts)
		})
	})
}

func renderTimelineRecordRow(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	res *database.QueryResult,
	rec *database.Record,
	startProp database.Property,
	endProp *database.Property,
	statusProp *database.Property,
	originDay time.Time,
	totalDays int,
	today time.Time,
	todayX float32,
	spec timelineScaleSpec,
	leftW func() float32,
	canvasW float32,
	contentW, scrollX, viewportW func() float32,
	showTable, readOnlyDate bool,
	openMode string,
	opts Options,
	pal Palette,
	loc *time.Location,
) {
	if rec == nil {
		return
	}
	tintBg, tintAccent, tinted := tintedRowBackground(pal, res, rec.ID)
	rowBg := pal.Paper
	if tinted {
		rowBg = tintBg
	}
	row := ui.Box().Key("tlr:"+rec.ID).Style(style.Width(contentW), style.Height(tlRowH), style.Background(rowBg), style.BorderColor(pal.Border.Alpha(0.7)), style.BorderWidth(0, 0, 1, 0))
	hovered := hoverState(row)
	hoverBg := pal.RowHover
	if tinted {
		hoverBg = tintBg.Mix(pal.Text, .03)
	}
	background := func() style.Color {
		if hovered.Get() {
			return hoverBg
		}
		return rowBg
	}
	row.Style(style.Background(background))
	if tinted {
		row.DrawOver(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X + scrollX(), Y: r.Y, W: 3, H: r.H}, tintAccent, 0)
		})
	}

	sDay, eDay, sVal, eVal, hasRange := parseRecordDateRange(rec, startProp, endProp, loc)

	row.Children(func() {
		// Right timeline lane.
		lane := ui.Box().Key("lane:"+rec.ID).Style(style.PaddingStart(leftW), style.Width(func() float32 { return leftW() + canvasW }), style.Height(tlRowH))
		lane.Draw(func(p *ui.Painter, r ui.Rect) {
			lw := leftW()
			sx := scrollX()
			vw := viewportW()
			canvasX := r.X + lw
			p.Clip(ui.Rect{X: canvasX, Y: r.Y, W: r.W - lw, H: r.H}, 0, func() {
				visStart := max(float32(0), sx-120)
				visEnd := min(canvasW, sx+vw+120)
				d0 := max(0, int(math.Floor(float64(visStart/spec.dayW)))-1)
				d1 := min(totalDays-1, int(math.Ceil(float64(visEnd/spec.dayW)))+1)

				for dIdx := d0; dIdx <= d1; dIdx++ {
					day := originDay.AddDate(0, 0, dIdx)
					x := canvasX + float32(dIdx)*spec.dayW

					if spec.dayW >= 16 && (day.Weekday() == time.Saturday || day.Weekday() == time.Sunday) {
						p.Fill(ui.Rect{X: x, Y: r.Y, W: spec.dayW, H: r.H}, pal.Surface.Alpha(0.7), 0)
					}

					drawGrid := false
					switch spec.id {
					case "hour", "day", "week":
						drawGrid = true
					case "biweek":
						drawGrid = day.Weekday() == time.Monday
					case "month":
						drawGrid = day.Weekday() == time.Monday
					default:
						drawGrid = day.Day() == 1
					}
					if drawGrid {
						p.Line(x, r.Y, x, r.Y+r.H, 1, pal.Border.Alpha(0.55))
					}
				}

				// Vertical Today line centered on Today's column.
				tx := canvasX + todayX + spec.dayW*0.5
				if tx >= canvasX+visStart && tx <= canvasX+visEnd {
					p.Line(tx, r.Y, tx, r.Y+r.H, 1.5, pal.Danger)
				}
			})
		})

		lane.Children(func() {
			if hasRange {
				isDraggingBar := func() bool {
					_ = st.dragRev.Get()
					return st.TimelineDragActive && st.TimelineDragRecordID == rec.ID
				}
				barSpan := func() (time.Time, time.Time, float32, float32) {
					_ = st.dragRev.Get()
					dispStart, dispEnd := sDay, eDay
					if st.TimelineDragActive && st.TimelineDragRecordID == rec.ID {
						dispStart, dispEnd = previewTimelineDrag(sDay, eDay, st.TimelineDragMode, st.TimelineDragDX, spec.dayW)
					}
					rawBarX := float32(daysBetween(originDay, dispStart)) * spec.dayW
					rawBarW := max(26, float32(daysBetween(dispStart, dispEnd)+1)*spec.dayW)
					barX := min(max(rawBarX, 0), canvasW-26)
					barW := min(rawBarW, max(26, canvasW-barX))
					return dispStart, dispEnd, barX, barW
				}

				accent := pal.Accent
				barBg := pal.AccentSoft
				colName := ""
				if res != nil && res.RowColors != nil {
					colName = res.RowColors[rec.ID]
				}
				if colName == "" {
					colName = recordAccentColorForProp(statusProp, rec)
				}
				if colName != "" {
					accent = StatusDotColor(pal.Dark, colName)
					pillBg, _ := TagColors(pal.Dark, colName)
					barBg = pillBg
				}

				bar := ui.Row().Key("tlbar:"+rec.ID).Style(
					style.Position(style.Absolute),
					style.Left(func() float32 { _, _, bx, _ := barSpan(); return leftW() + bx }),
					style.Top(5),
					style.Width(func() float32 { _, _, _, bw := barSpan(); return bw }),
					style.Height(30),
					style.Radius(7),
					style.Background(barBg),
					style.BorderWidth(1, 1, 1, 3),
					style.BorderColor(accent.Alpha(0.45)),
					style.Align(style.Center),
					style.Overflow(style.Clip),
				).Role(ui.RoleListItem).Label(rec.Title)
				barHover := hoverState(bar)
				bar.Style(style.When(func() bool { return barHover.Get() || isDraggingBar() }, style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 12, Spread: -2, Color: pal.ShadowEdge}), style.BorderWidth(1), style.BorderColor(accent)))
				st.Motion.drawPulse(bar, rec.ID, 7, accent)
				applyCardHoverLift(bar, false)
				attachRecordContextMenu(bar, st, rec, opts)

				bar.Children(func() {
					// Left resize grip.
					if !readOnlyDate {
						lGrip := ui.Box().Key("tlgL").Style(style.Width(7), style.Height(30), style.NoShrink(true), style.Cursor(style.CursorResizeEW)).
							Role(ui.RoleButton).Label(i18n.T("调整开始日期") + ": " + rec.Title)
						trackTimelineDrag(st, lGrip, rec, tlDragLeft, sDay, eDay, sVal, eVal, startProp, endProp, spec.dayW, loc, opts, nil)
					}

					// Center draggable bar body.
					body := ui.Row().Key("tlbody").Style(style.Grow(1), style.MinWidth(0), style.Height(30), style.Padding(0, 6), style.Gap(5), style.Align(style.Center), style.Cursor(style.CursorPointer))
					if !readOnlyDate {
						body.Style(style.Cursor(style.CursorGrab))
					}
					wasMoved := false
					if !readOnlyDate {
						trackTimelineDrag(st, body, rec, tlDragMove, sDay, eDay, sVal, eVal, startProp, endProp, spec.dayW, loc, opts, &wasMoved)
					}
					body.Children(func() {
						if rec.Icon != "" {
							ui.Text(rec.Icon).Style(style.FontSize(12), style.NoWrap(true))
						}
						title := strings.TrimSpace(rec.Title)
						if title == "" {
							title = i18n.T("未命名")
						}
						ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(pal.Text), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
						ui.Show(func() bool { _, _, _, bw := barSpan(); return isDraggingBar() && bw >= 120 }, func() {
							ui.Text(func() string {
								ds, de, _, _ := barSpan()
								return fmt.Sprintf("%s → %s", ds.Format("01-02"), de.Format("01-02"))
							}).Style(style.FontSize(10.5), style.TextColor(pal.TextMuted), style.NoWrap(true))
						})
					})
					body.OnClick(func() {
						if !wasMoved && opts.OnOpenRecord != nil {
							opts.OnOpenRecord(rec, openMode)
						}
					})

					// Right resize grip.
					if !readOnlyDate {
						rGrip := ui.Box().Key("tlgR").Style(style.Width(7), style.Height(30), style.NoShrink(true), style.Cursor(style.CursorResizeEW)).
							Role(ui.RoleButton).Label(i18n.T("调整结束日期") + ": " + rec.Title)
						trackTimelineDrag(st, rGrip, rec, tlDragRight, sDay, eDay, sVal, eVal, startProp, endProp, spec.dayW, loc, opts, nil)
					}
				})
			} else if !readOnlyDate {
				// Undated record: always-discoverable quick schedule pill right after Today line.
				slotX := min(max(todayX+spec.dayW*0.5+8, 6), max(6, canvasW-116))
				schedBtn := ui.ButtonBase().Key("tl-sched:"+rec.ID).Style(style.Position(style.Absolute), style.Left(func() float32 { return leftW() + slotX }), style.Top(7), style.Height(26), style.Padding(0, 10), style.Radius(5), style.Background(pal.Paper), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Cursor(style.CursorPointer)).
					Role(ui.RoleButton).Label(i18n.T("安排排期") + ": " + rec.Title)
				schedBtn.Style(style.When(hovered, style.Background(pal.AccentSoft), style.BorderWidth(1), style.BorderColor(pal.Accent.Alpha(0.45))))
				txtCol := func() style.Color {
					if hovered.Get() {
						return pal.Accent
					}
					return pal.TextMuted
				}
				schedBtn.Children(func() {
					ui.Text("+ "+i18n.T("安排排期")).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(txtCol), style.SingleLine(true))
				})
				schedBtn.OnClick(func() {
					sKey := today.Format("2006-01-02")
					eKey := today.AddDate(0, 0, 2).Format("2006-01-02")
					st.setCellAndNotify(rec.ID, startProp.ID, database.DateRangeValue(sKey, eKey, false), opts)
				})
			}
		})

		// Frozen left table row.
		if showTable {
			fz := ui.Row().Key("tlfz:"+rec.ID).Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Width(leftW), style.Background(background), style.Align(style.Center), style.Padding(0, 8, 0, 12), style.Gap(6), style.BorderColor(pal.Border), style.Cursor(style.CursorPointer), style.BorderWidth(0, 1, 0, 0), style.X(scrollX))
			fz.Style(style.When(func() bool { return scrollX() > 0.5 }, style.Shadow(style.BoxShadow{X: 2, Y: 0, Blur: 8, Spread: 0, Color: pal.ShadowEdge})))
			attachRecordContextMenu(fz, st, rec, opts)

			titleClicked := new(bool)
			fz.Children(func() {
				ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center)).Children(func() {
					renderCardTitleRow(st, db, rec, true, false, opts, pal, titleClicked)
				})
				if statusProp != nil && leftW() >= 220 {
					sv := rec.ValueFor(*statusProp)
					if !sv.IsEmpty() {
						opt := findOption(*statusProp, sv.Text)
						dot := StatusDotColor(pal.Dark, opt.Color)
						ui.Box().Style(style.Width(7), style.Height(7)).Style(style.Radius(3.5), style.Background(dot), style.NoShrink(true)).Tooltip(sv.Text)
					}
				}
			})
			fz.OnClick(func() {
				if *titleClicked {
					*titleClicked = false
					return
				}
				if opts.OnOpenRecord != nil {
					opts.OnOpenRecord(rec, openMode)
				}
			})
		}
	})
	_ = view
}

func previewTimelineDrag(sDay, eDay time.Time, mode uint8, dx, dayW float32) (time.Time, time.Time) {
	delta := int(math.Round(float64(dx / max(1, dayW))))
	if delta == 0 {
		return sDay, eDay
	}
	switch mode {
	case tlDragMove:
		return sDay.AddDate(0, 0, delta), eDay.AddDate(0, 0, delta)
	case tlDragLeft:
		next := sDay.AddDate(0, 0, delta)
		if next.After(eDay) {
			next = eDay
		}
		return next, eDay
	case tlDragRight:
		next := eDay.AddDate(0, 0, delta)
		if next.Before(sDay) {
			next = sDay
		}
		return sDay, next
	default:
		return sDay, eDay
	}
}

func trackTimelineDrag(
	st *State,
	el ui.Element,
	rec *database.Record,
	mode uint8,
	sDay, eDay time.Time,
	sVal, eVal database.DateValue,
	startProp database.Property,
	endProp *database.Property,
	dayW float32,
	loc *time.Location,
	opts Options,
	moved *bool) {
	onPointerDrag(el, func(kind ui.PointerEventKind, dx, _ float32) {
		if kind == ui.PointerPress && moved != nil {
			*moved = false
		}
		if kind == ui.PointerMove || kind == ui.PointerPress {
			if !st.TimelineDragActive || st.TimelineDragRecordID != rec.ID || st.TimelineDragMode != mode {
				st.TimelineDragActive = true
				st.TimelineDragRecordID = rec.ID
				st.TimelineDragMode = mode
				st.TimelineDragDX = 0
				st.TimelineDragMoved = false
				st.TimelineDragOrigStart = sDay
				st.TimelineDragOrigEnd = eDay
				st.TimelineDragOrigVal = sVal
				st.TimelineDragOrigEndVal = eVal
			}
			if dx != 0 {
				st.TimelineDragDX += dx
				if math.Abs(float64(st.TimelineDragDX)) > 2 {
					st.TimelineDragMoved = true
				}
			}
			st.dragRev.Set(st.dragRev.Peek() + 1)
			return
		}

		if kind == ui.PointerCancel {
			if st.TimelineDragActive && st.TimelineDragRecordID == rec.ID && st.TimelineDragMode == mode {
				st.TimelineDragActive = false
				st.TimelineDragRecordID = ""
				st.TimelineDragMode = tlDragNone
				st.TimelineDragDX = 0
				st.TimelineDragMoved = false
				st.dragRev.Set(st.dragRev.Peek() + 1)
			}
			return
		}

		if st.TimelineDragActive && st.TimelineDragRecordID == rec.ID && st.TimelineDragMode == mode {
			wasMoved := st.TimelineDragMoved
			origStart := st.TimelineDragOrigStart
			origEnd := st.TimelineDragOrigEnd
			origStartVal := st.TimelineDragOrigVal
			origEndVal := st.TimelineDragOrigEndVal
			newStart, newEnd := previewTimelineDrag(origStart, origEnd, mode, st.TimelineDragDX, dayW)

			st.TimelineDragActive = false
			st.TimelineDragRecordID = ""
			st.TimelineDragMode = tlDragNone
			st.TimelineDragDX = 0
			st.TimelineDragMoved = false
			st.dragRev.Set(st.dragRev.Peek() + 1)

			dStart := daysBetween(origStart, newStart)
			dEnd := daysBetween(origEnd, newEnd)
			if dStart != 0 || dEnd != 0 {
				commitTimelineDateEdit(st, rec, startProp, endProp, origStartVal, origEndVal, newStart, newEnd, dStart, dEnd, loc, opts)
			}
			if moved != nil {
				*moved = wasMoved
			}
		}
	})
}

func commitTimelineDateEdit(
	st *State,
	rec *database.Record,
	startProp database.Property,
	endProp *database.Property,
	origStartVal, origEndVal database.DateValue,
	newStartDay, newEndDay time.Time,
	dStart, dEnd int,
	loc *time.Location,
	opts Options,
) {
	if endProp != nil && endProp.ID != startProp.ID {
		var edits []database.CellEdit
		if dStart != 0 {
			ns := shiftDateString(origStartVal.Start, dStart, loc)
			edits = append(edits, database.CellEdit{
				RecordID: rec.ID,
				PropID:   startProp.ID,
				Value:    database.DateRangeValue(ns, origStartVal.End, origStartVal.IncludeTime),
			})
		}
		if dEnd != 0 {
			var ne string
			if origEndVal.Start != "" {
				ne = shiftDateString(origEndVal.Start, dEnd, loc)
			} else {
				ne = newEndDay.Format("2006-01-02")
			}
			edits = append(edits, database.CellEdit{
				RecordID: rec.ID,
				PropID:   endProp.ID,
				Value:    database.DateRangeValue(ne, origEndVal.End, origEndVal.IncludeTime),
			})
		}
		if len(edits) > 0 {
			if affected, err := st.Store.SetCellsBatch(edits); err == nil && opts.OnChanged != nil {
				opts.OnChanged(affected)
			}
		}
		return
	}

	nextStart := origStartVal.Start
	if dStart != 0 {
		nextStart = shiftDateString(origStartVal.Start, dStart, loc)
	}
	nextEnd := origStartVal.End
	if dEnd != 0 {
		switch {
		case newEndDay.Equal(newStartDay) && origStartVal.End == "":
			nextEnd = ""
		case origStartVal.End != "":
			nextEnd = shiftDateString(origStartVal.End, dEnd, loc)
		default:
			nextEnd = newEndDay.Format("2006-01-02")
		}
	}
	st.setCellAndNotify(rec.ID, startProp.ID, database.DateRangeValue(nextStart, nextEnd, origStartVal.IncludeTime), opts)
}
