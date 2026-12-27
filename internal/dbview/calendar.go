package dbview

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uimenu"
	"github.com/Ciao1019/ArcMD/internal/uiscroll"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func dateOnly(t time.Time) time.Time {
	loc := t.Location()
	if loc == nil {
		loc = time.UTC
	}
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

func daysBetween(a, b time.Time) int {
	// Use UTC calendar dates to avoid DST 23h/25h rounding errors.
	ua := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	ub := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	return int(ub.Sub(ua) / (24 * time.Hour))
}

func parseRecordDateRange(
	rec *database.Record,
	startProp database.Property,
	endProp *database.Property,
	loc *time.Location,
) (startDay, endDay time.Time, startVal, endVal database.DateValue, ok bool) {
	if rec == nil {
		return time.Time{}, time.Time{}, database.DateValue{}, database.DateValue{}, false
	}
	if loc == nil {
		loc = time.UTC
	}
	sv := rec.ValueFor(startProp)
	if sv.IsEmpty() || sv.Kind != database.ValDate {
		return time.Time{}, time.Time{}, database.DateValue{}, database.DateValue{}, false
	}
	stTime, _, sok := database.ParseDateString(sv.Date.Start, loc)
	if !sok {
		return time.Time{}, time.Time{}, database.DateValue{}, database.DateValue{}, false
	}
	sDay := dateOnly(stTime)
	eDay := sDay

	if endProp != nil && endProp.ID != startProp.ID {
		ev := rec.ValueFor(*endProp)
		if !ev.IsEmpty() && ev.Kind == database.ValDate {
			endVal = ev.Date
			if etTime, _, eok := database.ParseDateString(ev.Date.Start, loc); eok {
				ed := dateOnly(etTime)
				if !ed.Before(sDay) {
					eDay = ed
				}
			}
		}
	} else if sv.Date.End != "" {
		if etTime, _, eok := database.ParseDateString(sv.Date.End, loc); eok {
			ed := dateOnly(etTime)
			if !ed.Before(sDay) {
				eDay = ed
			}
		}
	}
	return sDay, eDay, sv.Date, endVal, true
}

func shiftDateString(orig string, deltaDays int, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	t, hasTime, ok := database.ParseDateString(orig, loc)
	if !ok {
		return orig
	}
	shifted := t.AddDate(0, 0, deltaDays)
	if hasTime {
		return shifted.Format("2006-01-02T15:04")
	}
	return shifted.Format("2006-01-02")
}

func recordAccentColorForProp(prop *database.Property, rec *database.Record) string {
	if prop == nil || rec == nil || !isColorablePropType(prop.Type) {
		return ""
	}
	v := rec.ValueFor(*prop)
	if !v.IsEmpty() {
		opt := findOption(*prop, v.Text)
		if opt.Color != "" && opt.Color != "default" {
			return opt.Color
		}
	}
	return ""
}

func calendarView(
	st *State,
	view database.ViewConfig,
	db *database.Database,
	res *database.QueryResult,
	opts Options,
	pal Palette,
) {
	now := opts.currentNow()
	loc := now.Location()
	if loc == nil {
		loc = time.UTC
	}
	today := dateOnly(now.In(loc))
	initCursor := st.CalendarCursor.Peek()
	if initCursor.IsZero() {
		initCursor = today
		ui.Current().After(0, func() {
			if st.CalendarCursor.Peek().IsZero() {
				st.CalendarCursor.Set(today)
			}
		})
	}
	initCursorDay := dateOnly(initCursor.In(loc))
	if st.CalendarMiniMonth.Peek().IsZero() {
		initMini := time.Date(initCursorDay.Year(), initCursorDay.Month(), 1, 0, 0, 0, 0, loc)
		ui.Current().After(0, func() {
			if st.CalendarMiniMonth.Peek().IsZero() {
				st.CalendarMiniMonth.Set(initMini)
			}
		})
	}

	type calendarRange struct {
		cursor, month time.Time
		drawer        bool
		categories    uint64
	}
	ui.DynamicOn(func() calendarRange {
		return calendarRange{st.CalendarCursor.Get(), st.CalendarMiniMonth.Get(), st.CalendarUnscheduledOpen.Get(), st.categoryRevision.Get()}
	}, func(cr calendarRange) {
		rawCur := cr.cursor
		if rawCur.IsZero() {
			rawCur = today
		}
		cursor := dateOnly(rawCur.In(loc))
		ccfg := database.CalendarViewConfig{
			Mode:         "month",
			YearMode:     "fixed-week",
			ShowWeekends: true,
			WeekStart:    1,
		}
		if view.Calendar != nil {
			ccfg = *view.Calendar
			if ccfg.Mode == "" {
				ccfg.Mode = "month"
			}
			if ccfg.YearMode == "" {
				ccfg.YearMode = "fixed-week"
			}
		}

		dateProp, usingBuiltinDate, explicitBuiltin := resolveDateBinding(db, ccfg.DatePropID)
		catProp := resolveColorProp(db, ccfg.ColorPropID)

		var allRecords []*database.Record
		if res != nil {
			allRecords = res.Rows
		}
		categories := collectCalendarCategories(catProp, allRecords)

		var visibleEvents []calEvent
		var unscheduled []*database.Record
		eventsByDay := make(map[string][]calEvent)

		for _, r := range allRecords {
			if r == nil {
				continue
			}
			ev, ok := parseRecordCalendarEvent(res, r, dateProp, catProp, loc)
			if !ok {
				unscheduled = append(unscheduled, r)
				continue
			}
			if st.CalendarHiddenCats != nil && st.CalendarHiddenCats[ev.category] {
				continue
			}
			visibleEvents = append(visibleEvents, ev)
			// Index by day for MiniCalendar dots and fast single-day lookups.
			for cur := ev.startDay; !cur.After(ev.endDay); cur = cur.AddDate(0, 0, 1) {
				k := cur.Format("2006-01-02")
				eventsByDay[k] = append(eventsByDay[k], ev)
			}
		}

		df := dfCalendarPalette(pal)
		df.catProp = catProp
		readOnlyDate := opts.ReadOnly || dateProp.Type != database.PropDate
		openMode := resolveCardOpenMode(view)
		showSidebar := ccfg.ShowSidebar != nil && *ccfg.ShowSidebar && !opts.Embedded

		// If the calendar has a writable date property and every record is unscheduled,
		// open the Unscheduled drawer automatically once per view so data stays visible.
		if !readOnlyDate && len(visibleEvents) == 0 && len(unscheduled) > 0 && st.CalendarAutoUnschedViewID != view.ID {
			st.CalendarAutoUnschedViewID = view.ID
			st.CalendarUnscheduledOpen.Set(true)
		}

		ui.Row().Key("cal-shell").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
			if showSidebar {
				renderCalendarSidebar(st, view, db, cursor, today, ccfg, catProp, categories, eventsByDay, opts, pal, df, loc)
			}

			ui.Column().Key("cal-root").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
				renderCalendarHeader(st, view, db, dateProp, cursor, today, ccfg, len(unscheduled), readOnlyDate, opts, pal, df, loc)
				renderCalendarBindingBar(st, view, db, ccfg, dateProp, catProp, usingBuiltinDate, explicitBuiltin, opts, pal)

				ui.Row().Key("cal-body").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
					switch ccfg.Mode {
					case "day":
						renderDayTimeGridView(st, &view, db, res, dateProp, visibleEvents, eventsByDay, now.In(loc), cursor, today, ccfg, readOnlyDate, openMode, opts, pal, df, loc)
					case "week":
						renderWeekTimeGridView(st, &view, db, res, dateProp, visibleEvents, now.In(loc), cursor, today, ccfg, readOnlyDate, openMode, opts, pal, df, loc)
					case "year":
						renderYearView(st, &view, db, dateProp, visibleEvents, cursor, today, ccfg, readOnlyDate, openMode, opts, pal, df, loc)
					case "agenda":
						renderAgendaView(st, &view, db, dateProp, visibleEvents, cursor, today, ccfg, readOnlyDate, openMode, opts, pal, df, loc)
					default:
						renderMonthView(st, &view, db, dateProp, visibleEvents, eventsByDay, cursor, today, ccfg, readOnlyDate, openMode, opts, pal, df, loc)
					}

					if cr.drawer {
						renderCalendarUnscheduledDrawer(st, db, dateProp, catProp, unscheduled, today, readOnlyDate, openMode, opts, pal, loc)
					}
				})
			})
		})
	})
}

func renderCalendarBindingBar(
	st *State,
	view database.ViewConfig,
	db *database.Database,
	ccfg database.CalendarViewConfig,
	dateProp database.Property,
	catProp *database.Property,
	usingBuiltinDate bool,
	explicitBuiltin bool,
	opts Options,
	pal Palette,
) {
	curDateID := ccfg.DatePropID
	if curDateID == "" {
		curDateID = dateProp.ID
	}
	colorName := i18n.T("无")
	if catProp != nil {
		colorName = catProp.Name
	}

	barBg := pal.HeaderBg.Alpha(0.55)
	if usingBuiltinDate && !explicitBuiltin {
		barBg = pal.AccentSoft.Alpha(0.45)
	}

	ui.Row().Key("cal-bind-bar").Style(style.Height(34), style.Padding(0, 16), style.Gap(8), style.Align(style.Center), style.Background(barBg), style.BorderColor(pal.Border.Alpha(0.55)), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		dateBtn := renderFieldBindingPill("cal-bind-date", i18n.T("日期字段"), dateProp.Name, usingBuiltinDate && !explicitBuiltin, pal)
		dateBtn.PopoverMenuButton(func(m *ui.Menu) {
			appendDatePropMenuItems(m, db, curDateID, false, opts.ReadOnly, func(propID string) {
				vc := view.Clone()
				ensureCalendarConfig(&vc, db).DatePropID = propID
				saveViewAndNotify(st, vc, opts)
			}, func() {
				addDefaultDateProperty(st, db, view, opts)
			})
		}, dbGlassMenuBtnOptions())

		colorBtn := renderFieldBindingPill("cal-bind-color", i18n.T("分类着色"), colorName, catProp == nil, pal)
		colorBtn.PopoverMenuButton(func(m *ui.Menu) {
			appendColorPropMenuItems(m, db, catProp, ccfg.ColorPropID, i18n.T("不按分类着色"), opts.ReadOnly, func(propID string) {
				vc := view.Clone()
				ensureCalendarConfig(&vc, db).ColorPropID = propID
				saveViewAndNotify(st, vc, opts)
			}, func() {
				addDefaultStatusProperty(st, db, view, opts)
			})
		}, dbGlassMenuBtnOptions())

		ui.Spacer()

		if usingBuiltinDate && !explicitBuiltin && !opts.ReadOnly {
			ui.Text(i18n.T("当前按「修改时间」展示")).Style(style.FontSize(11.5), style.TextColor(pal.TextMuted), style.SingleLine(true))
			addBtn := ui.Row().Key("cal-add-date-prop").Style(style.Height(22), style.Padding(0, 8), style.Radius(5), style.Background(pal.Paper), style.BorderWidth(1), style.BorderColor(pal.Accent.Alpha(0.35)), style.Align(style.Center), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label("+ " + i18n.T("添加「排期」字段"))
			addBtn.Style(style.Hover(style.Background(pal.AccentSoft)))
			addBtn.Children(func() {
				ui.Text("+ "+i18n.T("添加「排期」字段")).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(pal.Accent), style.NoWrap(true))
			})
			addBtn.OnClick(func() {
				addDefaultDateProperty(st, db, view, opts)
			})
		}
	})
}

// calendarNewDate is the date of a record made in the calendar without
// choosing a day, and its property: today, or the first day of what shows when
// today is not in it. It is empty in other views, and where the date is not
// the user's to set.
func calendarNewDate(st *State, db *database.Database, view database.ViewConfig, opts Options) (prop string, day database.Value) {
	if view.Type != database.ViewCalendar {
		return "", database.EmptyValue()
	}
	var cfg database.CalendarViewConfig
	if view.Calendar != nil {
		cfg = *view.Calendar
	}
	date, _, _ := resolveDateBinding(db, cfg.DatePropID)
	if date.Type != database.PropDate {
		return "", database.EmptyValue()
	}
	now := opts.currentNow()
	today := dateOnly(now)
	cursor := today
	if at := st.CalendarCursor.Peek(); !at.IsZero() {
		cursor = dateOnly(at.In(now.Location()))
	}
	from, to := cursor, cursor
	switch cfg.Mode {
	case "day":
	case "week":
		from = startOfWeekFor(cursor, cfg.WeekStart)
		to = from.AddDate(0, 0, 6)
	default:
		from = cursor.AddDate(0, 0, 1-cursor.Day())
		to = from.AddDate(0, 1, -1)
	}
	if !today.Before(from) && !today.After(to) {
		from = today
	}
	return date.ID, database.DateRangeValue(from.Format("2006-01-02"), "", false)
}

func buildCalendarGrid(cursor time.Time, cfg database.CalendarViewConfig, loc *time.Location) (rows [][]time.Time, gridStart, gridEnd time.Time) {
	ws := cfg.WeekStart
	if ws != 0 {
		ws = 1
	}

	if cfg.Mode == "week" {
		offset := (int(cursor.Weekday()) - ws + 7) % 7
		start := cursor.AddDate(0, 0, -offset)
		var week []time.Time
		for i := 0; i < 7; i++ {
			d := start.AddDate(0, 0, i)
			if !cfg.ShowWeekends && (d.Weekday() == time.Saturday || d.Weekday() == time.Sunday) {
				continue
			}
			week = append(week, d)
		}
		return [][]time.Time{week}, start, start.AddDate(0, 0, 6)
	}

	firstOfMonth := time.Date(cursor.Year(), cursor.Month(), 1, 0, 0, 0, 0, loc)
	lastOfMonth := firstOfMonth.AddDate(0, 1, -1)
	offset := (int(firstOfMonth.Weekday()) - ws + 7) % 7
	start := firstOfMonth.AddDate(0, 0, -offset)

	cur := start
	for len(rows) < 6 {
		var week []time.Time
		for i := 0; i < 7; i++ {
			d := cur.AddDate(0, 0, i)
			if !cfg.ShowWeekends && (d.Weekday() == time.Saturday || d.Weekday() == time.Sunday) {
				continue
			}
			week = append(week, d)
		}
		rows = append(rows, week)
		cur = cur.AddDate(0, 0, 7)
		if cur.After(lastOfMonth) && len(rows) >= 5 {
			break
		}
	}
	return rows, start, cur.AddDate(0, 0, -1)
}

func renderCalendarSidebar(
	st *State,
	view database.ViewConfig,
	db *database.Database,
	cursor, today time.Time,
	cfg database.CalendarViewConfig,
	catProp *database.Property,
	categories []calCategoryItem,
	eventsByDay map[string][]calEvent,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	_ = view
	_ = db
	_ = opts

	ui.Column().Key("cal-sidebar").Style(style.Width(212), style.NoShrink(true), style.Background(df.sidebarBg), style.BorderColor(pal.Border), style.BorderWidth(0, 1, 0, 0)).Children(func() {
		// Top section: DayFlow color-coded calendar categories.
		ui.Row().Key("cal-sb-head").Style(style.Height(38), style.Padding(0, 12), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
			title := i18n.T("日历分类")
			if catProp != nil && catProp.Name != "" {
				title = catProp.Name
			}
			ui.Text(title).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.TextMuted), style.SingleLine(true))
			if len(st.CalendarHiddenCats) > 0 {
				showAllBtn := ui.ButtonBase().Key("cal-sb-all").Style(style.Padding(2, 6), style.Radius(4), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label(i18n.T("全部显示"))
				showAllBtn.Style(style.Hover(style.Background(pal.RowHover)))
				showAllBtn.Children(func() {
					ui.Text(i18n.T("全部显示")).Style(style.FontSize(11), style.TextColor(pal.Accent), style.NoWrap(true))
				})
				showAllBtn.OnClick(func() {
					clear(st.CalendarHiddenCats)
				})
			}
		})

		ui.ScrollView().Key("cal-sb-cats").Style(style.Grow(1), style.MinHeight(0), style.Padding(0, 8, 8, 8)).Children(func() {
			ui.Column().Style(style.Gap(2)).Children(func() {
				for _, cat := range categories {
					item := cat
					checked := !st.CalendarHiddenCats[item.key]
					evCol := dayflowEventColors(pal.Dark, item.color)

					row := ui.Row().Key("calcat:"+item.key).Style(style.Height(30), style.Padding(0, 8), style.Radius(6), style.Gap(9), style.Align(style.Center), style.Cursor(style.CursorPointer)).
						Role(ui.RoleCheckBox).Checked(checked).Label(item.label)
					row.Style(style.Hover(style.Background(pal.RowHover)))
					row.Children(func() {
						box := ui.Box().Style(style.Width(15), style.Height(15)).Style(style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
						if checked {
							box.Style(style.Background(evCol.line))
							box.Children(func() {
								ui.Icon(iconCheck).Style(style.FontSize(10), style.TextColor(evCol.selectedText))
							})
						} else {
							box.Style(style.Background(style.Transparent)).Style(style.BorderWidth(1.5), style.BorderColor(evCol.line))
						}

						ink := pal.Text
						if !checked {
							ink = pal.TextMuted
						}
						ui.Text(item.label).Style(style.FontSize(13), style.TextColor(ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
						if item.count > 0 {
							ui.Textf("%d", item.count).Style(style.FontSize(11), style.TextColor(pal.TextMuted), style.NoWrap(true))
						}
					})
					row.OnClick(func() {
						defer func() { st.categoryRevision.Set(st.categoryRevision.Peek() + 1) }()
						if st.CalendarHiddenCats == nil {
							st.CalendarHiddenCats = make(map[string]bool)
						}
						if checked {
							st.CalendarHiddenCats[item.key] = true
						} else {
							delete(st.CalendarHiddenCats, item.key)
						}
					})
				}
			})
		})

		// Bottom section: DayFlow MiniCalendar with event dots.
		miniMonth := st.CalendarMiniMonth.Get()
		if miniMonth.IsZero() {
			miniMonth = time.Date(cursor.Year(), cursor.Month(), 1, 0, 0, 0, 0, loc)
		}
		ui.Box().Key("cal-sb-mini").Style(style.Padding(10, 12, 14, 12), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			renderMiniCalendar(
				"sidebar", miniMonth, cursor, today, cfg.WeekStart,
				eventsByDay, pal, df, loc,
				func(deltaMonths int) {
					st.CalendarMiniMonth.Set(miniMonth.AddDate(0, deltaMonths, 0))
				},
				func(picked time.Time) {
					st.CalendarCursor.Set(picked)
					st.CalendarMiniMonth.Set(time.Date(picked.Year(), picked.Month(), 1, 0, 0, 0, 0, loc))
				},
			)
		})
	})
}

func renderMiniCalendar(
	scopeKey string,
	monthCursor, selectedDay, today time.Time,
	weekStart int,
	eventsByDay map[string][]calEvent,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
	onMonthChange func(deltaMonths int),
	onSelectDate func(time.Time),
) {
	if loc == nil {
		loc = time.UTC
	}
	if monthCursor.IsZero() {
		monthCursor = time.Date(selectedDay.Year(), selectedDay.Month(), 1, 0, 0, 0, 0, loc)
	}
	ws := 1
	if weekStart == 0 {
		ws = 0
	}

	ui.Column().Key("mini-cal:" + scopeKey).Style(style.Gap(6)).Children(func() {
		// Header: <  2026年11月  >
		ui.Row().Key("mini-hdr:"+scopeKey).Style(style.Height(24), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
			prev := ui.Box().Key("mini-prev:"+scopeKey).Style(style.Width(22), style.Height(22)).Style(style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label("mini-prev:" + scopeKey)
			prev.Style(style.Hover(style.Background(pal.RowHover)))
			prev.Children(func() {
				ui.Icon(iconChevronLeft).Style(style.FontSize(13), style.TextColor(pal.TextMuted))
			})
			prev.OnClick(func() {
				if onMonthChange != nil {
					onMonthChange(-1)
				}
			})

			ui.Textf(i18n.T("%d 年 %d 月"), monthCursor.Year(), int(monthCursor.Month())).
				Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.Text), style.SingleLine(true))

			next := ui.Box().Key("mini-next:"+scopeKey).Style(style.Width(22), style.Height(22)).Style(style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label("mini-next:" + scopeKey)
			next.Style(style.Hover(style.Background(pal.RowHover)))
			next.Children(func() {
				ui.Icon(iconChevronRight).Style(style.FontSize(13), style.TextColor(pal.TextMuted))
			})
			next.OnClick(func() {
				if onMonthChange != nil {
					onMonthChange(1)
				}
			})
		})

		// Narrow weekday header drawn cleanly without competing with main view tabs in text/click lookup.
		narrowNames := narrowWeekdayNames()
		ui.Box().Key("mini-wk:" + scopeKey).Style(style.Height(18)).Draw(func(p *ui.Painter, r ui.Rect) {
			cw := r.W / 7
			for i := 0; i < 7; i++ {
				wd := (ws + i) % 7
				lbl := narrowNames[wd]
				x := r.X + float32(i)*cw + cw*0.5 - float32(len([]rune(lbl)))*4.2
				p.Text(p.ShapeText(lbl, style.FontSize(10.5), 0), x, r.Y+3, pal.TextMuted)
			}
		})

		first := time.Date(monthCursor.Year(), monthCursor.Month(), 1, 0, 0, 0, 0, loc)
		offset := (int(first.Weekday()) - ws + 7) % 7
		start := first.AddDate(0, 0, -offset)

		for rowIdx := 0; rowIdx < 6; rowIdx++ {
			ui.Row().Key(fmt.Sprintf("mini-r:%s:%d", scopeKey, rowIdx)).Style(style.Height(26), style.Align(style.Center)).Children(func() {
				for colIdx := 0; colIdx < 7; colIdx++ {
					day := start.AddDate(0, 0, rowIdx*7+colIdx)
					dKey := day.Format("2006-01-02")
					inMonth := day.Month() == monthCursor.Month() && day.Year() == monthCursor.Year()
					isToday := day.Year() == today.Year() && day.Month() == today.Month() && day.Day() == today.Day()
					isSelected := !selectedDay.IsZero() && day.Year() == selectedDay.Year() && day.Month() == selectedDay.Month() && day.Day() == selectedDay.Day()

					cell := ui.Column().Key("mini-d:"+scopeKey+":"+dKey).Style(style.Width(0), style.Grow(1), style.Height(26), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label("mini-day:" + dKey)

					cell.Children(func() {
						numBox := ui.Box().Style(style.Width(20), style.Height(20)).Style(style.Radius(10), style.Align(style.Center), style.Justify(style.Center))
						numColor := pal.Text
						if !inMonth {
							numColor = pal.TextMuted.Alpha(0.42)
						}
						switch {
						case isToday:
							numBox.Style(style.Background(df.todayBg))
							numColor = df.todayFg
						case isSelected:
							numBox.Style(style.Background(df.cellSelectedBg)).Style(style.BorderWidth(1), style.BorderColor(pal.BorderStrong))
						default:
							numBox.Style(style.When(hoverState(cell), style.Background(pal.RowHover)))
						}
						numBox.Children(func() {
							ui.Textf("%d", day.Day()).Style(style.FontSize(11), style.FontWeight(500), style.TextColor(numColor), style.NoWrap(true))
						})

						if eventsByDay != nil {
							if evs := eventsByDay[dKey]; len(evs) > 0 {
								ui.Row().Style(style.Gap(2), style.Height(4), style.Align(style.Center)).Children(func() {
									shown := 0
									seenCols := map[string]bool{}
									for _, ev := range evs {
										if seenCols[ev.color] {
											continue
										}
										seenCols[ev.color] = true
										ui.Box().Style(style.Width(3), style.Height(3)).Style(style.Radius(1.5), style.Background(dayflowEventColors(pal.Dark, ev.color).line))
										shown++
										if shown >= 3 {
											break
										}
									}
								})
							}
						}
					})
					cell.OnClick(func() {
						if onSelectDate != nil {
							onSelectDate(day)
						}
					})
				}
			})
		}
	})
}

func renderCalendarHeader(
	st *State,
	view database.ViewConfig,
	db *database.Database,
	dateProp database.Property,
	cursor, today time.Time,
	cfg database.CalendarViewConfig,
	unscheduledCount int,
	readOnlyDate bool,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	titleText := fmt.Sprintf(i18n.T("%d 年 %d 月"), cursor.Year(), int(cursor.Month()))
	switch cfg.Mode {
	case "day":
		titleText = fmt.Sprintf(i18n.T("%d 年 %d 月 %d 日"), cursor.Year(), int(cursor.Month()), cursor.Day())
	case "week":
		ws := cfg.WeekStart
		if ws != 0 {
			ws = 1
		}
		offset := (int(cursor.Weekday()) - ws + 7) % 7
		wStart := cursor.AddDate(0, 0, -offset)
		wEnd := wStart.AddDate(0, 0, 6)
		titleText = fmt.Sprintf("%s – %s", wStart.Format("2006-01-02"), wEnd.Format("01-02"))
	case "year":
		titleText = fmt.Sprintf(i18n.T("%d 年"), cursor.Year())
	case "agenda":
		titleText = fmt.Sprintf(i18n.T("%d 年 %d 月 · 日程"), cursor.Year(), int(cursor.Month()))
	}

	stepPeriod := func(dir int) {
		var next time.Time
		switch cfg.Mode {
		case "day":
			next = cursor.AddDate(0, 0, dir)
		case "week":
			next = cursor.AddDate(0, 0, 7*dir)
		case "year":
			next = cursor.AddDate(dir, 0, 0)
		default:
			next = cursor.AddDate(0, dir, 0)
		}
		st.CalendarCursor.Set(next)
		st.CalendarMiniMonth.Set(time.Date(next.Year(), next.Month(), 1, 0, 0, 0, 0, loc))
	}

	showSidebar := cfg.ShowSidebar != nil && *cfg.ShowSidebar

	ui.Row().Key("cal-hdr").Style(style.MinHeight(46), style.Padding(8, 16), style.Gap(8), style.Align(style.Center), style.Wrap(true), style.BorderColor(pal.Border.Alpha(0.65)), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Row().Key("cal-hdr-lead").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true), style.MaxWidth(style.Percent(100))).Children(func() {
			// Sidebar toggle & quick create button matching DayFlow header.
			if !opts.Embedded {
				sbBtn := ui.Box().Key("cal-sb-toggle").Style(style.Width(28), style.Height(28), style.NoShrink(true)).Style(style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Focusable().Role(ui.RoleButton).
					Label(i18n.T("切换日历侧边栏")).Tooltip(i18n.T("切换日历侧边栏"))
				if showSidebar {
					sbBtn.Style(style.Background(pal.Surface))
				} else {
					sbBtn.Style(style.Hover(style.Background(pal.RowHover)))
				}
				sbBtn.Children(func() {
					ink := pal.TextMuted
					if showSidebar {
						ink = pal.Text
					}
					ui.Icon(iconPanelLeft).Style(style.FontSize(14), style.TextColor(ink))
				})
				sbBtn.OnClick(func() {
					vc := view.Clone()
					next := !showSidebar
					ensureCalendarConfig(&vc, db).ShowSidebar = &next
					saveViewAndNotify(st, vc, opts)
				})
			}

			if !readOnlyDate {
				addHdrBtn := ui.Box().Key("cal-quick-add").Style(style.Width(28), style.Height(28), style.NoShrink(true)).Style(style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Focusable().Role(ui.RoleButton).
					Label(i18n.T("快速新建日程")).Tooltip(i18n.T("新建日程"))
				addHdrBtn.Style(style.Hover(style.Background(pal.RowHover)))
				addHdrBtn.Children(func() {
					ui.Icon(iconPlus).Style(style.FontSize(15), style.TextColor(pal.TextMuted))
				})
				addHdrBtn.OnClick(func() {
					initVal := database.DateRangeValue(cursor.Format("2006-01-02"), "", false)
					if cfg.Mode == "day" || cfg.Mode == "week" {
						initVal = database.DateRangeValue(cursor.Format("2006-01-02")+"T09:00", cursor.Format("2006-01-02")+"T10:00", true)
					}
					createRecordWithInitial(st, db, map[string]database.Value{
						dateProp.ID: initVal,
					}, opts)
				})
			}

			ui.Text(titleText).Style(style.FontSize(17.5), style.FontWeight(700), style.TextColor(pal.Text), style.SingleLine(true))
		})

		ui.Spacer()

		// DayFlow Segmented View Switcher: Day | Week | Month | Year | Agenda
		ui.Row().Key("cal-mode-seg").Style(style.Gap(2), style.Padding(2), style.Radius(9), style.Background(df.segTrackBg), style.NoShrink(true)).Children(func() {
			for _, m := range []struct{ id, label string }{
				{"day", i18n.T("日")},
				{"week", i18n.T("周")},
				{"month", i18n.T("月")},
				{"year", i18n.T("年")},
				{"agenda", i18n.T("日程")},
			} {
				cand := m
				active := cfg.Mode == cand.id
				btn := ui.ButtonBase().Key("cm:"+cand.id).Style(style.Height(24), style.Padding(0, 10), style.Radius(7), style.Align(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer), style.Background(style.Transparent), style.TextColor(pal.Text), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true})).Focusable().Role(ui.RoleTab).AccessSelected(active).Label(cand.label)

				if !active {
					btn.Style(style.Hover(style.Background(pal.RowHover)))
				}
				applyPressSpring(btn, false)
				btn.Children(func() {
					if active {
						ui.Box().Key("cm-pill").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Radius(7), style.Background(df.segActiveBg), style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: pal.ShadowEdge}), style.ZIndex(0), ui.Animate(&ui.Transition{Animation: dbSpringSnappy, Position: true, Size: true, Colors: true, Shadow: true, Match: calModePillMatch{}})).IgnoreInput(true)

					}
					ink := pal.TextMuted
					if active {
						ink = pal.Text
					}
					ui.Text(cand.label).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(ink), style.SingleLine(true), style.ZIndex(1))
				})
				btn.OnClick(func() {
					if !active {
						vc := view.Clone()
						ensureCalendarConfig(&vc, db).Mode = cand.id
						saveViewAndNotify(st, vc, opts)
					}
				})
			}
		})

		if cfg.Mode == "year" {
			yMode := cfg.YearMode
			if yMode == "" {
				yMode = "fixed-week"
			}
			ui.Row().Key("cal-ymode-seg").Style(style.Gap(2), style.Padding(2), style.Radius(8), style.Background(df.segTrackBg), style.NoShrink(true)).Children(func() {
				for _, ym := range []struct{ id, label string }{
					{"fixed-week", i18n.T("按月对齐")},
					{"year-canvas", i18n.T("连续画布")},
				} {
					cand := ym
					active := yMode == cand.id
					btn := ui.ButtonBase().Key("cym:"+cand.id).Style(style.Height(24), style.Padding(0, 8), style.Radius(6), style.Align(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer)).Focusable().Role(ui.RoleTab).AccessSelected(active).Label(cand.label)
					if active {
						btn.Style(style.Background(df.segActiveBg)).Style(style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: pal.ShadowEdge}))
					} else {
						btn.Style(style.Hover(style.Background(pal.RowHover)))
					}
					btn.Children(func() {
						ink := pal.TextMuted
						if active {
							ink = pal.Text
						}
						ui.Text(cand.label).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(ink), style.SingleLine(true))
					})
					btn.OnClick(func() {
						if !active {
							vc := view.Clone()
							ensureCalendarConfig(&vc, db).YearMode = cand.id
							saveViewAndNotify(st, vc, opts)
						}
					})
				}
			})
		}

		// DayFlow unified TodayBox: < | Today | >
		ui.Row().Key("cal-nav-group").Style(style.Height(28), style.Radius(7), style.Background(df.headerBtnBg), style.BorderWidth(1), style.BorderColor(df.headerBtnBorder), style.Align(style.Center), style.Overflow(style.Clip), style.NoShrink(true)).Children(func() {
			prevBtn := ui.Box().Key("cal-prev").Style(style.Width(26), style.Height(26), style.NoShrink(true)).Style(style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Focusable().Role(ui.RoleButton).Label(i18n.T("上一周期")).Tooltip(i18n.T("上一周期"))
			prevBtn.Style(style.Hover(style.Background(pal.RowHover)))
			prevBtn.Children(func() {
				ui.Icon(iconChevronLeft).Style(style.FontSize(13), style.TextColor(pal.TextMuted))
			})
			prevBtn.OnClick(func() {
				stepPeriod(-1)
			})

			ui.Box().Style(style.Width(1), style.Height(16), style.Background(df.headerBtnBorder))

			todayBtn := ui.ButtonBase().Key("cal-today").Style(style.Height(26), style.Padding(0, 10), style.Align(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer)).Focusable().Role(ui.RoleButton).Label(i18n.T("今天"))
			todayBtn.Style(style.Hover(style.Background(pal.RowHover)))
			todayBtn.Children(func() {
				ui.Text(i18n.T("今天")).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(pal.Text), style.SingleLine(true))
			})
			todayBtn.OnClick(func() {
				st.CalendarCursor.Set(today)
				st.CalendarMiniMonth.Set(time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, loc))
			})

			ui.Box().Style(style.Width(1), style.Height(16), style.Background(df.headerBtnBorder))

			nextBtn := ui.Box().Key("cal-next").Style(style.Width(26), style.Height(26), style.NoShrink(true)).Style(style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Focusable().Role(ui.RoleButton).Label(i18n.T("下一周期")).Tooltip(i18n.T("下一周期"))
			nextBtn.Style(style.Hover(style.Background(pal.RowHover)))
			nextBtn.Children(func() {
				ui.Icon(iconChevronRight).Style(style.FontSize(13), style.TextColor(pal.TextMuted))
			})
			nextBtn.OnClick(func() {
				stepPeriod(1)
			})
		})

		unschedLbl := fmt.Sprintf("%s (%d)", i18n.T("未排期"), unscheduledCount)
		unschedBtn := toolbarPillBtnLive("cal-unsched-btn", iconViewList, unschedLbl, st.CalendarUnscheduledOpen.Get, pal)
		unschedBtn.OnClick(func() {
			st.CalendarUnscheduledOpen.Set(!st.CalendarUnscheduledOpen.Peek())
		})
	})
}

func renderCalendarWeekdayBar(cfg database.CalendarViewConfig, pal Palette) {
	ws := cfg.WeekStart
	if ws != 0 {
		ws = 1
	}
	names := []string{
		i18n.T("周日"), i18n.T("周一"), i18n.T("周二"), i18n.T("周三"),
		i18n.T("周四"), i18n.T("周五"), i18n.T("周六"),
	}
	ui.Row().Key("cal-wkdays").Style(style.Height(28), style.Align(style.Center), style.BorderColor(pal.Border.Alpha(0.7)), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		for i := 0; i < 7; i++ {
			wd := (ws + i) % 7
			if !cfg.ShowWeekends && (wd == 0 || wd == 6) {
				continue
			}
			ui.Box().Style(style.Width(0), style.Grow(1), style.MinWidth(0), style.Padding(0, 8), style.Align(style.End)).Children(func() {
				ui.Text(names[wd]).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(pal.TextMuted), style.SingleLine(true))
			})
		}
	})
}

func renderMonthView(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	dateProp database.Property,
	visibleEvents []calEvent,
	eventsByDay map[string][]calEvent,
	cursor, today time.Time,
	ccfg database.CalendarViewConfig,
	readOnlyDate bool,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	weekRows, gridStart, gridEnd := buildCalendarGrid(cursor, ccfg, loc)
	_ = gridStart
	_ = gridEnd

	ui.Column().Key("cal-main").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		renderCalendarWeekdayBar(ccfg, pal)

		var scroll ui.Element
		ui.Column().Key("cal-scroll-wrap").Style(style.Grow(1), style.MinHeight(0)).Children(func() {
			scroll = ui.ScrollView().Key("cal-scroll").Style(style.Grow(1), style.MinHeight(0))
			uiscroll.Attach(scroll, uiscroll.Options{Vertical: true, Track: st.CalendarScroll})
		})

		scroll.Children(func() {
			size := scroll.Size()
			ui.DynamicOn(func() float32 { return st.rememberWidth("cal-month:"+view.ID, size.Get().Width) }, func(gridW float32) {

				if gridW <= 0 {
					gridW = 880
				}

				ui.Column().Key("cal-weeks").Children(func() {
					for wi, wDays := range weekRows {
						renderMonthWeekRow(st, view, db, dateProp, wDays, visibleEvents, eventsByDay, today, cursor, gridW, readOnlyDate, openMode, opts, pal, df, loc)
						if wi+1 < len(weekRows) {
							ui.Box().Style(style.Height(1), style.Background(df.gridLine))
						}
					}
				})
			})
		})
	})
}

func renderMonthWeekRow(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	dateProp database.Property,
	days []time.Time,
	visibleEvents []calEvent,
	eventsByDay map[string][]calEvent,
	today, cursor time.Time,
	gridW float32,
	readOnlyDate bool,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	if len(days) == 0 {
		return
	}
	numCols := len(days)
	dayW := (gridW - float32(numCols-1)) / float32(numCols)
	if dayW < 40 {
		dayW = 110
	}

	// Partition multi-day spanning events (or active drag-resizing events) into top horizontal tracks.
	var multiEvents []calEvent
	multiSet := map[string]bool{}
	for _, ev := range visibleEvents {
		sDay, eDay, resizing := calSpanPreviewRange(st, ev, dayW)
		if eDay.After(sDay) || resizing {
			multiEvents = append(multiEvents, ev)
			multiSet[ev.rec.ID] = true
		}
	}
	lanes := packSpanSegments(st, multiEvents, days, dayW)
	const spanRowH float32 = 21
	const spanGap float32 = 2
	const headerH float32 = 26
	spanAreaH := float32(len(lanes)) * (spanRowH + spanGap)
	maxSingleInWeek := 0
	for _, day := range days {
		cnt := 0
		for _, ev := range eventsByDay[day.Format("2006-01-02")] {
			if !multiSet[ev.rec.ID] {
				cnt++
			}
		}
		if cnt > maxSingleInWeek {
			maxSingleInWeek = cnt
		}
	}
	shownSlots := min(3, maxSingleInWeek)
	rowMinH := max(float32(108), headerH+spanAreaH+float32(shownSlots)*23+12)

	weekKey := days[0].Format("2006-01-02")
	weekBox := ui.Box().Key("cweek:" + weekKey).Style(style.MinHeight(rowMinH))
	weekBox.Children(func() {
		// Layer 1: Background grid of day cells.
		ui.Row().Key("cweek-cells:"+weekKey).Style(style.MinHeight(rowMinH), style.Align(style.Stretch)).Children(func() {
			for i, day := range days {
				if i > 0 {
					ui.Box().Style(style.Width(1), style.Background(df.gridLine))
				}
				dKey := day.Format("2006-01-02")
				dayEvs := eventsByDay[dKey]
				var singleDayEvs []calEvent
				for _, ev := range dayEvs {
					if !multiSet[ev.rec.ID] {
						singleDayEvs = append(singleDayEvs, ev)
					}
				}
				renderMonthDayCell(st, view, db, dateProp, day, singleDayEvs, dayEvs, today, cursor, spanAreaH, len(lanes), readOnlyDate, openMode, opts, pal, df, loc)
			}
		})

		// Layer 2: Multi-day continuous spanning bars (exact pixel coordinates over day columns).
		for laneIdx, lane := range lanes {
			y := headerH + 2 + float32(laneIdx)*(spanRowH+spanGap)
			for _, seg := range lane {
				x := float32(seg.colStart)*(dayW+1) + 3
				w := float32(seg.colEnd-seg.colStart+1)*(dayW+1) - 7
				if w < 18 {
					w = 18
				}
				anchorKey := fmt.Sprintf("mspan:%s:%s", weekKey, seg.ev.rec.ID)
				renderSpanningEventBar(st, db, dateProp, seg.ev, anchorKey, x, y, w, spanRowH, dayW, seg.contLeft, seg.contRight, readOnlyDate, openMode, opts, pal, df, loc)
			}
		}
	})
}

func renderMonthDayCell(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	dateProp database.Property,
	day time.Time,
	singleEvents []calEvent,
	allDayEvents []calEvent,
	today, cursor time.Time,
	spanAreaH float32,
	spanLanes int,
	readOnlyDate bool,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	dayKey := day.Format("2006-01-02")
	isToday := day.Year() == today.Year() && day.Month() == today.Month() && day.Day() == today.Day()
	inMonth := day.Year() == cursor.Year() && day.Month() == cursor.Month()

	bg := pal.Paper
	if !inMonth {
		bg = df.cellOutBg
	} else if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		bg = df.weekendBg
	}

	cell := ui.Column().Key("cday:"+dayKey).Style(style.Width(0), style.Grow(1), style.MinWidth(0), style.Padding(4, 5, 5, 5), style.Gap(2), style.Background(bg))

	hovered := hoverState(cell)

	if !readOnlyDate {
		cell.OnDrop(func(d calEventDrag, _ ui.Point) {
			applyCalendarDayDrop(st, dateProp, d, day, loc, opts)
		})
		dropOver := ui.NewSignal(false)
		cell.OnDragOver(func(_ calEventDrag, over bool) { dropOver.Set(over) })
		cell.Style(style.When(dropOver, style.Background(pal.AccentSoft)))
	}

	cell.Children(func() {
		// Day header row: hover "+" quick create (left) + Day number / Today circle (right).
		ui.Row().Key("cdh:"+dayKey).Style(style.Height(22), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
			if !readOnlyDate {
				addBtn := ui.Box().Key("cd-add:"+dayKey).Style(style.Width(18), style.Height(18)).Style(style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label(i18n.T("在此日新建") + ": " + dayKey).
					Tooltip(i18n.T("新建"))
				addBtn.Style(style.Hover(style.Background(pal.RowHover)))
				addBtn.Style(style.Opacity(0), style.When(hovered, style.Opacity(1)), style.FocusVisible(style.Opacity(1)))
				addBtn.Children(func() {
					ui.Icon(iconPlus).Style(style.FontSize(11), style.TextColor(pal.TextMuted))
				})

				addBtn.OnClick(func() {
					createRecordWithInitial(st, db, map[string]database.Value{
						dateProp.ID: database.DateRangeValue(dayKey, "", false),
					}, opts)
				})
			} else {
				ui.Box().Style(style.Width(18), style.Height(18))
			}

			numStr := fmt.Sprintf("%d", day.Day())
			if day.Day() == 1 && !isToday {
				numStr = fmt.Sprintf("%d/%d", int(day.Month()), day.Day())
			}
			if isToday {
				ui.Box().Style(style.MinWidth(22), style.Height(22), style.Padding(0, 5), style.Radius(11), style.Background(df.todayBg), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Text(numStr).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(df.todayFg), style.SingleLine(true))
				})
			} else {
				ink := pal.Text
				if !inMonth {
					ink = pal.TextMuted.Alpha(0.55)
				}
				ui.Text(numStr).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(ink), style.SingleLine(true))
			}
		})

		// Leave clean vertical room for multi-day continuous spanning bars overlaid in this week row.
		if spanAreaH > 0 {
			ui.Box().Style(style.Height(spanAreaH))
		}

		// Sort single-day events chronologically so timed morning events appear first.
		sortedSingle := append([]calEvent(nil), singleEvents...)
		sort.SliceStable(sortedSingle, func(i, j int) bool {
			if sortedSingle[i].hasTime != sortedSingle[j].hasTime {
				return sortedSingle[i].hasTime
			}
			if !sortedSingle[i].startTime.Equal(sortedSingle[j].startTime) {
				return sortedSingle[i].startTime.Before(sortedSingle[j].startTime)
			}
			return sortedSingle[i].rec.Title < sortedSingle[j].rec.Title
		})

		const maxSingle = 3
		limit := len(sortedSingle)
		overflow := 0
		if len(sortedSingle) > maxSingle {
			limit = 2
			overflow = len(sortedSingle) - limit
		}

		for _, ev := range sortedSingle[:limit] {
			anchorKey := "month:" + dayKey + ":" + ev.rec.ID
			renderCalendarEventChip(st, view, db, dateProp, ev, day, anchorKey, true, readOnlyDate, openMode, opts, pal, df, loc)
		}

		if overflow > 0 {
			moreBtn := ui.Row().Key("cd-more:"+dayKey).Style(style.Height(19), style.Padding(0, 5), style.Radius(4), style.Align(style.Center), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).
				Label(fmt.Sprintf(i18n.T("还有 %d 项"), overflow))
			moreBtn.Style(style.Hover(style.Background(pal.RowHover)))
			moreBtn.Children(func() {
				ui.Textf(i18n.T("还有 %d 项"), overflow).Style(style.FontSize(11), style.FontWeight(500), style.TextColor(pal.TextMuted), style.SingleLine(true))
			})
			moreBtn.OnClick(func() {
				st.CalendarOverflowDay = dayKey
				st.CalendarOverflowOpen.Set(true)
			})
			ui.Show(func() bool { return st.CalendarOverflowOpen.Get() && st.CalendarOverflowDay == dayKey }, func() {
				styledPopover("cal-ov-pop:"+dayKey, moreBtn, st.CalendarOverflowOpen, pal, func() {
					ui.Column().Key("cal-ov-box").Style(style.Width(252), style.Gap(5), style.Padding(8)).Children(func() {
						ui.Text(dayKey).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.Text))
						ui.ScrollView().Style(style.MaxHeight(240)).Children(func() {
							ui.Column().Style(style.Gap(4)).Children(func() {
								for _, ev := range allDayEvents {
									ak := "ov:" + dayKey + ":" + ev.rec.ID
									renderCalendarEventChip(st, view, db, dateProp, ev, day, ak, false, readOnlyDate, openMode, opts, pal, df, loc)
								}
							})
						})
					})
				})
			})
		}
	})

	cell.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button == 0 && ev.Kind == ui.PointerPress && ev.Clicks == 2 && !readOnlyDate {
			createRecordWithInitial(st, db, map[string]database.Value{
				dateProp.ID: database.DateRangeValue(dayKey, "", false),
			}, opts)
		}
	})
}

func renderSpanningEventBar(
	st *State,
	db *database.Database,
	dateProp database.Property,
	ev calEvent,
	anchorKey string,
	x, y, w, h, dayW float32,
	contLeft, contRight bool,
	readOnlyDate bool,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	evCol := dayflowEventColors(pal.Dark, ev.color)
	isSelected := func() bool { return st.CalendarDetailOpen.Get() && st.CalendarDetailRecordID == ev.rec.ID }
	bg := func() style.Color {
		if isSelected() {
			return evCol.selectedBg
		}
		return evCol.bg
	}
	fg := func() style.Color {
		if isSelected() {
			return evCol.selectedText
		}
		return evCol.text
	}

	leftR := float32(4)
	rightR := float32(4)
	if contLeft {
		leftR = 0
	}
	if contRight {
		rightR = 0
	}

	spanGeom := func() (float32, float32) {
		if st.CalendarDragActive && st.CalendarDragRecordID == ev.rec.ID && (st.CalendarDragMode == calDragSpanLeft || st.CalendarDragMode == calDragSpanRight) && dayW > 0 {
			_ = st.dragRev.Get()
			deltaDays := int(math.Round(float64(st.CalendarDragDX / dayW)))
			dx := float32(deltaDays) * (dayW + 1)
			nx, nw := x, w
			if st.CalendarDragMode == calDragSpanLeft && !contLeft {
				if dx > nw-18 {
					dx = nw - 18
				}
				nx += dx
				nw -= dx
			} else if st.CalendarDragMode == calDragSpanRight && !contRight {
				nw = max(float32(18), nw+dx)
			}
			return nx, nw
		}
		return x, w
	}

	bar := ui.Row().Key("cspan:"+anchorKey).Style(
		style.Position(style.Absolute),
		style.Left(func() float32 { nx, _ := spanGeom(); return nx }),
		style.Top(y),
		style.Width(func() float32 { _, nw := spanGeom(); return nw }),
		style.Height(h),
		style.Background(bg),
		style.Align(style.Center),
		style.Overflow(style.Clip),
		style.Cursor(style.CursorPointer),
		style.Radius(leftR, rightR, rightR, leftR),
	).Role(ui.RoleListItem).Label(ev.rec.Title)
	if !contLeft {
		bar.Style(style.BorderWidth(0, 0, 0, 3)).Style(style.BorderColor(evCol.line))
	}
	barHover := hoverState(bar)
	bar.Style(style.When(func() bool { return barHover.Get() && !isSelected() }, style.Background(evCol.bg.Mix(pal.Text, 0.06))))
	attachRecordContextMenu(bar, st, ev.rec, opts)

	tp := db.TitleProperty()
	isEditingTitle := func() bool {
		return tp != nil && st.Editing.Get() && st.EditRecordID.Get() == ev.rec.ID && st.EditPropID.Get() == tp.ID && !opts.ReadOnly
	}

	var dragMoved bool
	bar.Children(func() {
		ui.DynamicOn(isEditingTitle, func(editingTitle bool) {
			if editingTitle {
				ui.Box().Style(style.Padding(0, 4), style.Grow(1), style.MinWidth(0)).Children(func() {
					renderCalendarEventTitleInput("cal-sp-tin:"+anchorKey, st, tp, pal, opts, h-2)
				})
				return
			}

			// Left resize grip (only when start day sits in this week segment).
			if !readOnlyDate && !contLeft {
				lGrip := ui.Box().Key("cspanL:"+anchorKey).Style(style.Width(6), style.Height(h), style.NoShrink(true), style.Cursor(style.CursorResizeEW)).Role(ui.RoleButton).Label(i18n.T("调整开始日期") + ": " + ev.rec.Title)
				trackCalendarSpanResize(st, lGrip, ev, calDragSpanLeft, dayW, dateProp, loc, opts, &dragMoved)
			}

			body := ui.Row().Key("cspanB:"+anchorKey).Style(style.Grow(1), style.MinWidth(0), style.Height(h), style.Padding(0, 5), style.Gap(4), style.Align(style.Center))
			if !readOnlyDate {
				body.Drag(calEventDrag{
					recordID:    ev.rec.ID,
					origStart:   ev.origVal.Start,
					origEnd:     ev.origVal.End,
					includeTime: ev.origVal.IncludeTime,
					spanDays:    daysBetween(ev.startDay, ev.endDay),
				})
				if st.Motion.trackDrag(body, dragKindEvent, ev.rec.ID, ev.rec.Title, "", evCol.line, true) {
					bar.Style(ui.LiveOpacity(0.32))
				}
			}
			body.Children(func() {
				if contLeft {
					ui.Text("…").Style(style.FontSize(10.5), style.TextColor(func() style.Color { return fg().Alpha(0.75) }), style.NoWrap(true))
				}
				if ev.rec.Icon != "" {
					ui.Text(ev.rec.Icon).Style(style.FontSize(11), style.NoWrap(true))
				}
				title := strings.TrimSpace(ev.rec.Title)
				if title == "" {
					title = i18n.T("未命名")
				}
				ui.Text(title).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(fg), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				if contRight {
					ui.Text("→").Style(style.FontSize(10), style.TextColor(func() style.Color { return fg().Alpha(0.75) }), style.NoWrap(true))
				}
			})

			// Right resize grip (only when end day sits in this week segment).
			if !readOnlyDate && !contRight {
				rGrip := ui.Box().Key("cspanR:"+anchorKey).Style(style.Width(6), style.Height(h), style.NoShrink(true), style.Cursor(style.CursorResizeEW)).Role(ui.RoleButton).Label(i18n.T("调整结束日期") + ": " + ev.rec.Title)
				trackCalendarSpanResize(st, rGrip, ev, calDragSpanRight, dayW, dateProp, loc, opts, &dragMoved)
			}
		})
	})

	onRecordClick(bar, func() {
		if isEditingTitle() {
			return
		}
		if dragMoved {
			dragMoved = false
			return
		}
		openCalendarDetailPopover(st, ev, anchorKey, loc)
	}, func() {
		if isEditingTitle() {
			return
		}
		st.CalendarDetailOpen.Set(false)
		if opts.OnOpenRecord != nil {
			opts.OnOpenRecord(ev.rec, openMode)
		}
	})
	maybeRenderCalendarDetailPopover(bar, st, db, dateProp, ev, anchorKey, openMode, opts, pal, df, loc)
}

func renderCalendarEventTitleInput(
	key string,
	st *State,
	tp *database.Property,
	pal Palette,
	opts Options,
	height float32,
) {

	in := uimenu.InlineInput(&st.EditText, func() { st.CommitTextEdit(opts) }, st.CancelEdit, nil)
	in.Key(key).Style(style.Grow(1), style.MinWidth(0), style.Height(height), style.Padding(0, 4), style.Radius(3), style.Background(pal.Paper), style.BorderWidth(1), style.BorderColor(pal.Accent), style.TextColor(pal.Text)).AutoFocus().Label(tp.Name)
	st.selectEditText(in)
	st.EditFocusPending = false
}

func renderCalendarEventChip(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	dateProp database.Property,
	ev calEvent,
	day time.Time,
	anchorKey string,
	compact bool,
	readOnlyDate bool,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	rec := ev.rec
	evCol := dayflowEventColors(pal.Dark, ev.color)
	isSelected := func() bool { return st.CalendarDetailOpen.Get() && st.CalendarDetailRecordID == rec.ID }
	bg := func() style.Color {
		if isSelected() {
			return evCol.selectedBg
		}
		return evCol.bg
	}
	fg := func() style.Color {
		if isSelected() {
			return evCol.selectedText
		}
		return evCol.text
	}

	chip := ui.Row().Key("cev:"+anchorKey).
		Style(style.Padding(2, 5), style.Radius(4), style.Gap(4), style.Align(style.Center), style.Background(bg), style.BorderColor(evCol.line), style.Cursor(style.CursorPointer), style.BorderWidth(0, 0, 0, 3)).Focusable().Role(ui.RoleListItem).Label(rec.Title)
	if !compact {
		chip.Style(style.Padding(4, 7)).Style(style.Radius(6))
	}
	chipHover := hoverState(chip)
	chip.Style(style.When(func() bool { return chipHover.Get() && !isSelected() }, style.Background(evCol.bg.Mix(pal.Text, 0.06))))

	if !readOnlyDate {
		chip.Drag(calEventDrag{
			recordID:    rec.ID,
			origStart:   ev.origVal.Start,
			origEnd:     ev.origVal.End,
			includeTime: ev.origVal.IncludeTime,
			spanDays:    daysBetween(ev.startDay, ev.endDay),
		})
		if st.Motion.trackDrag(chip, dragKindEvent, rec.ID, rec.Title, "", evCol.line, true) {
			chip.Style(ui.LiveOpacity(0.32))
		}
	}
	chip.Style(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}))
	attachRecordContextMenu(chip, st, rec, opts)

	tp := db.TitleProperty()
	isEditingTitle := func() bool {
		return tp != nil && st.Editing.Get() && st.EditRecordID.Get() == rec.ID && st.EditPropID.Get() == tp.ID && !opts.ReadOnly
	}

	chip.Children(func() {
		ui.DynamicOn(isEditingTitle, func(editingTitle bool) {
			if editingTitle {
				renderCalendarEventTitleInput("cal-tin:"+anchorKey, st, tp, pal, opts, 20)
				return
			}
			if compact {
				if ev.startDay.Before(day) {
					ui.Text("←").Style(style.FontSize(10), style.TextColor(func() style.Color { return fg().Alpha(0.75) }), style.NoWrap(true))
				}
				if rec.Icon != "" {
					ui.Text(rec.Icon).Style(style.FontSize(11), style.NoWrap(true))
				}
				title := strings.TrimSpace(rec.Title)
				if title == "" {
					title = i18n.T("未命名")
				}
				ui.Text(title).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(fg), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				if shortTime := formatEventShortTime(ev); shortTime != "" {
					ui.Text(shortTime).Style(style.FontSize(10.5), style.TextColor(func() style.Color { return fg().Alpha(0.75) }), style.NoWrap(true))
				} else if ev.endDay.After(day) {
					ui.Text("→").Style(style.FontSize(10), style.TextColor(func() style.Color { return fg().Alpha(0.75) }), style.NoWrap(true))
				}
				return
			}

			// Overflow popover / compact card: title + time / status row.
			ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
				ui.Row().Style(style.Gap(4), style.Align(style.Center), style.MinWidth(0)).Children(func() {
					if rec.Icon != "" {
						ui.Text(rec.Icon).Style(style.FontSize(11.5), style.NoWrap(true))
					}
					title := strings.TrimSpace(rec.Title)
					if title == "" {
						title = i18n.T("未命名")
					}
					ui.Text(title).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(fg), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
					ui.Text(formatEventTimeRange(ev)).Style(style.FontSize(10.5), style.TextColor(func() style.Color { return fg().Alpha(0.75) }), style.NoWrap(true))
				})
			})
		})
	})

	onRecordClick(chip, func() {
		if isEditingTitle() {
			return
		}
		openCalendarDetailPopover(st, ev, anchorKey, loc)
	}, func() {
		if isEditingTitle() {
			return
		}
		st.CalendarDetailOpen.Set(false)
		if opts.OnOpenRecord != nil {
			opts.OnOpenRecord(rec, openMode)
		}
	})
	maybeRenderCalendarDetailPopover(chip, st, db, dateProp, ev, anchorKey, openMode, opts, pal, df, loc)
	_ = view
}

func renderCalendarUnscheduledDrawer(
	st *State,
	db *database.Database,
	dateProp database.Property,
	catProp *database.Property,
	unscheduled []*database.Record,
	today time.Time,
	readOnlyDate bool,
	openMode string,
	opts Options,
	pal Palette,
	loc *time.Location,
) {
	drawer := ui.Column().Key("cal-unsched-drawer").Style(style.Width(242), style.NoShrink(true), style.Background(pal.HeaderBg), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 0, 1))

	if !readOnlyDate {
		drawer.OnDrop(func(d calEventDrag, _ ui.Point) {
			if d.origStart != "" {
				st.setCellAndNotify(d.recordID, dateProp.ID, database.EmptyValue(), opts)
			}
		})
		dropOver := ui.NewSignal(false)
		drawer.OnDragOver(func(d calEventDrag, over bool) { dropOver.Set(over && d.origStart != "") })
		drawer.Style(style.When(dropOver, style.Background(pal.AccentSoft)))
	}

	_ = loc
	drawer.Children(func() {
		ui.Row().Style(style.Height(38), style.Padding(0, 12), style.Align(style.Center), style.Justify(style.SpaceBetween), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Textf("%s (%d)", i18n.T("未排期"), len(unscheduled)).
				Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.Text), style.SingleLine(true))
			closeBtn := ui.Box().Key("cal-unsched-close").Style(style.Width(22), style.Height(22)).Style(style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label(i18n.T("关闭未排期列表"))
			closeBtn.Style(style.Hover(style.Background(pal.RowHover)))
			closeBtn.Children(func() {
				ui.Icon(iconX).Style(style.FontSize(12), style.TextColor(pal.TextMuted))
			})
			closeBtn.OnClick(func() {
				st.CalendarUnscheduledOpen.Set(false)
			})
		})

		if len(unscheduled) == 0 {
			ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Padding(20)).Children(func() {
				ui.Text(i18n.T("所有记录均已排期")).Style(style.FontSize(12.5), style.TextColor(pal.TextMuted), style.TextAlign(style.Center))
			})
			return
		}

		todayKey := today.Format("2006-01-02")
		var unschedScroll ui.Element
		ui.Column().Key("cal-unsched-scroll-wrap").Style(style.Grow(1), style.MinHeight(0)).Children(func() {
			unschedScroll = ui.ScrollView().Key("cal-unsched-scroll").Style(style.Grow(1), style.MinHeight(0))
			uiscroll.Attach(unschedScroll, uiscroll.Options{Vertical: true, Track: st.CalendarUnschedScroll})
		})
		unschedScroll.Children(func() {
			ui.Column().Style(style.Padding(8, 10), style.Gap(6)).Children(func() {
				for _, r := range unscheduled {
					rec := r
					card := ui.Row().Key("cun:"+rec.ID).Style(style.Padding(7, 9), style.Radius(7), style.Gap(6), style.Align(style.Center), style.Background(pal.Paper), style.BorderWidth(1), style.BorderColor(pal.Border), style.Cursor(style.CursorPointer)).Role(ui.RoleListItem).Label(rec.Title)
					hovered := hoverState(card)
					card.Style(style.When(hovered, style.BorderWidth(1), style.BorderColor(pal.BorderStrong)))
					if !readOnlyDate {
						card.Drag(calEventDrag{recordID: rec.ID})
					}
					attachRecordContextMenu(card, st, rec, opts)

					schedClicked := new(bool)
					card.Children(func() {
						accent := recordAccentColorForProp(catProp, rec)
						if accent != "" {
							ui.Box().Style(style.Width(6), style.Height(6)).Style(style.Radius(3), style.Background(StatusDotColor(pal.Dark, accent)), style.NoShrink(true))
						}
						title := strings.TrimSpace(rec.Title)
						if title == "" {
							title = i18n.T("未命名")
						}
						ui.Text(title).Style(style.FontSize(12.5), style.TextColor(pal.Text), style.SingleLine(true), style.Grow(1), style.MinWidth(0))

						if !readOnlyDate {
							schedBtn := ui.ButtonBase().Key("cun-today:"+rec.ID).Style(style.Height(20), style.Padding(0, 6), style.Radius(4), style.Align(style.Center), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).
								Label(i18n.T("排至今天") + ": " + rec.Title).Tooltip(i18n.T("排至今天"))
							schedBtn.Style(style.Opacity(0), style.When(hovered, style.Opacity(1)), style.FocusVisible(style.Opacity(1)))
							schedBtn.Style(style.Background(pal.Surface))
							schedBtn.Children(func() {
								ui.Text(i18n.T("今天")).Style(style.FontSize(11), style.TextColor(pal.Accent), style.SingleLine(true))
							})

							schedBtn.OnClick(func() {
								*schedClicked = true
								st.setCellAndNotify(rec.ID, dateProp.ID, database.DateRangeValue(todayKey, "", false), opts)
							})
						}
					})
					card.OnClick(func() {
						if *schedClicked {
							*schedClicked = false
							return
						}
						if opts.OnOpenRecord != nil {
							opts.OnOpenRecord(rec, openMode)
						}
					})
				}
			})
		})
	})
}
