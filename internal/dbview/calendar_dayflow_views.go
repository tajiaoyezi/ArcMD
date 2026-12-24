package dbview

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uiscroll"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const dfHourHeight float32 = 54
const dfTimeGutterW float32 = 56

type spanSegment struct {
	ev        calEvent
	colStart  int
	colEnd    int
	contLeft  bool
	contRight bool
}

func calSpanPreviewRange(st *State, ev calEvent, dayW float32) (sDay, eDay time.Time, resizing bool) {
	sDay, eDay = ev.startDay, ev.endDay
	if st == nil || !st.CalendarDragActive || st.CalendarDragRecordID != ev.rec.ID {
		return sDay, eDay, false
	}
	if st.CalendarDragMode != calDragSpanLeft && st.CalendarDragMode != calDragSpanRight {
		return sDay, eDay, false
	}
	delta := 0
	if dayW > 0 {
		delta = int(math.Round(float64(st.CalendarDragDX / dayW)))
	}
	ns, ne := applySpanDragDays(sDay, eDay, st.CalendarDragMode, delta)
	return ns, ne, true
}

func applySpanDragDays(sDay, eDay time.Time, mode uint8, deltaDays int) (time.Time, time.Time) {
	switch mode {
	case calDragSpanLeft:
		ns := sDay.AddDate(0, 0, deltaDays)
		if ns.After(eDay) {
			ns = eDay
		}
		return ns, eDay
	case calDragSpanRight:
		ne := eDay.AddDate(0, 0, deltaDays)
		if ne.Before(sDay) {
			ne = sDay
		}
		return sDay, ne
	default:
		return sDay, eDay
	}
}

func packSpanSegments(st *State, events []calEvent, days []time.Time, dayW float32) [][]spanSegment {
	if len(days) == 0 || len(events) == 0 {
		return nil
	}
	firstDay := dateOnly(days[0])
	lastDay := dateOnly(days[len(days)-1])

	var segs []spanSegment
	for _, ev := range events {
		sDay, eDay, _ := calSpanPreviewRange(st, ev, dayW)
		if eDay.Before(firstDay) || sDay.After(lastDay) {
			continue
		}
		cStart := -1
		cEnd := -1
		for idx, d := range days {
			dd := dateOnly(d)
			if !dd.Before(sDay) && !dd.After(eDay) {
				if cStart < 0 {
					cStart = idx
				}
				cEnd = idx
			}
		}
		if cStart < 0 || cEnd < cStart {
			continue
		}
		segs = append(segs, spanSegment{
			ev:        ev,
			colStart:  cStart,
			colEnd:    cEnd,
			contLeft:  sDay.Before(dateOnly(days[cStart])),
			contRight: eDay.After(dateOnly(days[cEnd])),
		})
	}

	sort.SliceStable(segs, func(i, j int) bool {
		if segs[i].colStart != segs[j].colStart {
			return segs[i].colStart < segs[j].colStart
		}
		li := segs[i].colEnd - segs[i].colStart
		lj := segs[j].colEnd - segs[j].colStart
		if li != lj {
			return li > lj
		}
		return segs[i].ev.rec.Title < segs[j].ev.rec.Title
	})

	var lanes [][]spanSegment
	var laneEnds []int
	for _, seg := range segs {
		placed := false
		for li := range lanes {
			if seg.colStart > laneEnds[li] {
				lanes[li] = append(lanes[li], seg)
				laneEnds[li] = seg.colEnd
				placed = true
				break
			}
		}
		if !placed {
			lanes = append(lanes, []spanSegment{seg})
			laneEnds = append(laneEnds, seg.colEnd)
		}
	}
	return lanes
}

func trackCalendarSpanResize(
	st *State,
	el ui.Element,
	ev calEvent,
	mode uint8,
	dayW float32,
	dateProp database.Property,
	loc *time.Location,
	opts Options,
	moved *bool) {
	onPointerDrag(el, func(kind ui.PointerEventKind, dx, _ float32) {
		if kind == ui.PointerPress && moved != nil {
			*moved = false
		}
		if kind == ui.PointerMove || kind == ui.PointerPress {
			if !st.CalendarDragActive || st.CalendarDragRecordID != ev.rec.ID || st.CalendarDragMode != mode {
				st.CalendarDragActive = true
				st.CalendarDragRecordID = ev.rec.ID
				st.CalendarDragMode = mode
				st.CalendarDragDX = 0
				st.CalendarDragDY = 0
				st.CalendarDragMoved = false
				st.CalendarDragOrigStart = ev.startDay
				st.CalendarDragOrigEnd = ev.endDay
				st.CalendarDragOrigVal = ev.origVal
			}
			if dx != 0 {
				st.CalendarDragDX += dx
				if math.Abs(float64(st.CalendarDragDX)) > 2 {
					st.CalendarDragMoved = true
				}
			}
			st.dragRev.Set(st.dragRev.Peek() + 1)
			return
		}

		if kind == ui.PointerCancel {
			if st.CalendarDragActive && st.CalendarDragRecordID == ev.rec.ID && st.CalendarDragMode == mode {
				st.CalendarDragActive = false
				st.CalendarDragRecordID = ""
				st.CalendarDragMode = calDragNone
				st.CalendarDragDX = 0
				st.CalendarDragMoved = false
				st.dragRev.Set(st.dragRev.Peek() + 1)
			}
			return
		}

		if st.CalendarDragActive && st.CalendarDragRecordID == ev.rec.ID && st.CalendarDragMode == mode {
			wasMoved := st.CalendarDragMoved
			deltaDays := 0
			if dayW > 0 {
				deltaDays = int(math.Round(float64(st.CalendarDragDX / dayW)))
			}
			origStart := st.CalendarDragOrigStart
			origEnd := st.CalendarDragOrigEnd
			origVal := st.CalendarDragOrigVal

			st.CalendarDragActive = false
			st.CalendarDragRecordID = ""
			st.CalendarDragMode = calDragNone
			st.CalendarDragDX = 0
			st.CalendarDragMoved = false
			st.dragRev.Set(st.dragRev.Peek() + 1)

			if deltaDays != 0 {
				nsDay, neDay := applySpanDragDays(origStart, origEnd, mode, deltaDays)
				dStart := daysBetween(origStart, nsDay)
				dEnd := daysBetween(origEnd, neDay)
				if dStart != 0 || dEnd != 0 {
					nextStart := origVal.Start
					if dStart != 0 {
						nextStart = shiftDateString(origVal.Start, dStart, loc)
					}
					nextEnd := origVal.End
					if dEnd != 0 {
						if origVal.End != "" {
							nextEnd = shiftDateString(origVal.End, dEnd, loc)
						} else {
							nextEnd = neDay.Format("2006-01-02")
						}
					}
					st.setCellAndNotify(ev.rec.ID, dateProp.ID, database.DateRangeValue(nextStart, nextEnd, origVal.IncludeTime), opts)
				}
			}
			if moved != nil {
				*moved = wasMoved
			}
		}
	})
}

func applyCalendarDayDrop(
	st *State,
	dateProp database.Property,
	d calEventDrag,
	targetDay time.Time,
	loc *time.Location,
	opts Options,
) {
	dayKey := targetDay.Format("2006-01-02")
	var nextVal database.Value
	if d.origStart == "" {
		nextVal = database.DateRangeValue(dayKey, "", false)
	} else if origStartTime, _, okS := database.ParseDateString(d.origStart, loc); okS {
		delta := daysBetween(dateOnly(origStartTime), targetDay)
		newStart := shiftDateString(d.origStart, delta, loc)
		newEnd := ""
		if d.origEnd != "" {
			newEnd = shiftDateString(d.origEnd, delta, loc)
		} else if d.spanDays > 0 {
			newEnd = targetDay.AddDate(0, 0, d.spanDays).Format("2006-01-02")
		}
		nextVal = database.DateRangeValue(newStart, newEnd, d.includeTime)
	} else {
		nextVal = database.DateRangeValue(dayKey, "", false)
	}
	st.setCellAndNotify(d.recordID, dateProp.ID, nextVal, opts)
}

type timedSlotLayout struct {
	ev       calEvent
	startMin int
	endMin   int
	colIdx   int
	colCount int
}

func layoutOverlappingTimedEvents(evs []calEvent) []timedSlotLayout {
	if len(evs) == 0 {
		return nil
	}
	items := make([]timedSlotLayout, 0, len(evs))
	for _, ev := range evs {
		sm := ev.startTime.Hour()*60 + ev.startTime.Minute()
		em := ev.endTime.Hour()*60 + ev.endTime.Minute()
		if !ev.endDay.Equal(ev.startDay) {
			em = 24 * 60
		}
		if em <= sm {
			em = min(24*60, sm+30)
		}
		items = append(items, timedSlotLayout{ev: ev, startMin: sm, endMin: em})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].startMin != items[j].startMin {
			return items[i].startMin < items[j].startMin
		}
		if items[i].endMin != items[j].endMin {
			return items[i].endMin > items[j].endMin
		}
		return items[i].ev.rec.Title < items[j].ev.rec.Title
	})

	// Cluster overlapping events and assign non-overlapping columns per cluster.
	for i := 0; i < len(items); {
		clusterEnd := items[i].endMin
		j := i + 1
		for j < len(items) && items[j].startMin < clusterEnd {
			if items[j].endMin > clusterEnd {
				clusterEnd = items[j].endMin
			}
			j++
		}
		var colEnds []int
		for k := i; k < j; k++ {
			placedCol := -1
			for cIdx, ce := range colEnds {
				if ce <= items[k].startMin {
					placedCol = cIdx
					colEnds[cIdx] = items[k].endMin
					break
				}
			}
			if placedCol < 0 {
				placedCol = len(colEnds)
				colEnds = append(colEnds, items[k].endMin)
			}
			items[k].colIdx = placedCol
		}
		totalCols := max(1, len(colEnds))
		for k := i; k < j; k++ {
			items[k].colCount = totalCols
		}
		i = j
	}
	return items
}

func trackTimedEventDrag(
	st *State,
	el ui.Element,
	ev calEvent,
	mode uint8,
	colW float32,
	numDays int,
	dateProp database.Property,
	loc *time.Location,
	opts Options,
	moved *bool) {
	onPointerDrag(el, func(kind ui.PointerEventKind, dx, dy float32) {
		if kind == ui.PointerPress && moved != nil {
			*moved = false
		}
		if kind == ui.PointerMove || kind == ui.PointerPress {
			if !st.CalendarDragActive || st.CalendarDragRecordID != ev.rec.ID || st.CalendarDragMode != mode {
				st.CalendarDragActive = true
				st.CalendarDragRecordID = ev.rec.ID
				st.CalendarDragMode = mode
				st.CalendarDragDX = 0
				st.CalendarDragDY = 0
				st.CalendarDragMoved = false
				st.CalendarDragOrigStart = ev.startTime
				st.CalendarDragOrigEnd = ev.endTime
				st.CalendarDragOrigVal = ev.origVal
			}
			if dx != 0 || dy != 0 {
				st.CalendarDragDX += dx
				st.CalendarDragDY += dy
				if math.Abs(float64(st.CalendarDragDX)) > 2 || math.Abs(float64(st.CalendarDragDY)) > 2 {
					st.CalendarDragMoved = true
				}
			}
			st.dragRev.Set(st.dragRev.Peek() + 1)
			return
		}

		if kind == ui.PointerCancel {
			if st.CalendarDragActive && st.CalendarDragRecordID == ev.rec.ID && st.CalendarDragMode == mode {
				st.CalendarDragActive = false
				st.CalendarDragRecordID = ""
				st.CalendarDragMode = calDragNone
				st.CalendarDragDX = 0
				st.CalendarDragDY = 0
				st.CalendarDragMoved = false
				st.dragRev.Set(st.dragRev.Peek() + 1)
			}
			return
		}

		if st.CalendarDragActive && st.CalendarDragRecordID == ev.rec.ID && st.CalendarDragMode == mode {
			wasMoved := st.CalendarDragMoved
			origStart := st.CalendarDragOrigStart
			origEnd := st.CalendarDragOrigEnd
			dMins := snapMinutes15(int(math.Round(float64(st.CalendarDragDY / dfHourHeight * 60))))
			dDays := 0
			if mode == calDragTimedMove && numDays > 1 && colW > 0 {
				dDays = int(math.Round(float64(st.CalendarDragDX / colW)))
			}

			st.CalendarDragActive = false
			st.CalendarDragRecordID = ""
			st.CalendarDragMode = calDragNone
			st.CalendarDragDX = 0
			st.CalendarDragDY = 0
			st.CalendarDragMoved = false
			st.dragRev.Set(st.dragRev.Peek() + 1)

			ns, ne := previewTimedRange(origStart, origEnd, mode, dDays, dMins)
			if !ns.Equal(origStart) || !ne.Equal(origEnd) {
				_ = loc
				st.setCellAndNotify(ev.rec.ID, dateProp.ID, database.DateRangeValue(formatDateTimeToken(ns, true), formatDateTimeToken(ne, true), true), opts)
			}
			if moved != nil {
				*moved = wasMoved
			}
		}
	})
}

func previewTimedRange(origStart, origEnd time.Time, mode uint8, dDays, dMins int) (time.Time, time.Time) {
	dur := origEnd.Sub(origStart)
	if dur < 15*time.Minute {
		dur = 15 * time.Minute
	}
	switch mode {
	case calDragTimedMove:
		ns := origStart.AddDate(0, 0, dDays).Add(time.Duration(dMins) * time.Minute)
		// Clamp inside the same target day if midnight crossed due to vertical drag.
		dayAnchor := dateOnly(origStart).AddDate(0, 0, dDays)
		minStart := dayAnchor
		maxStart := dayAnchor.Add(24*time.Hour - dur)
		if ns.Before(minStart) {
			ns = minStart
		}
		if ns.After(maxStart) {
			ns = maxStart
		}
		return ns, ns.Add(dur)
	case calDragTimedTop:
		ns := origStart.Add(time.Duration(dMins) * time.Minute)
		minStart := dateOnly(origStart)
		maxStart := origEnd.Add(-15 * time.Minute)
		if ns.Before(minStart) {
			ns = minStart
		}
		if ns.After(maxStart) {
			ns = maxStart
		}
		return ns, origEnd
	case calDragTimedBottom:
		ne := origEnd.Add(time.Duration(dMins) * time.Minute)
		minEnd := origStart.Add(15 * time.Minute)
		maxEnd := dateOnly(origStart).Add(24 * time.Hour)
		if ne.Before(minEnd) {
			ne = minEnd
		}
		if ne.After(maxEnd) {
			ne = maxEnd
		}
		return origStart, ne
	default:
		return origStart, origEnd
	}
}

func renderWeekTimeGridView(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	res *database.QueryResult,
	dateProp database.Property,
	visibleEvents []calEvent,
	now, cursor, today time.Time,
	ccfg database.CalendarViewConfig,
	readOnlyDate bool,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	_ = res
	weekRows, _, _ := buildCalendarGrid(cursor, database.CalendarViewConfig{
		Mode:         "week",
		ShowWeekends: ccfg.ShowWeekends,
		WeekStart:    ccfg.WeekStart,
	}, loc)
	if len(weekRows) == 0 || len(weekRows[0]) == 0 {
		return
	}
	days := weekRows[0]
	renderDayOrWeekTimeGrid(st, view, db, dateProp, visibleEvents, days, false, now, today, readOnlyDate, openMode, opts, pal, df, loc)
}

func renderDayTimeGridView(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	res *database.QueryResult,
	dateProp database.Property,
	visibleEvents []calEvent,
	eventsByDay map[string][]calEvent,
	now, cursor, today time.Time,
	ccfg database.CalendarViewConfig,
	readOnlyDate bool,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	_ = res
	days := []time.Time{cursor}
	splitRow := ui.Row().Key("cal-day-split").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Align(s.Stretch))
	splitRow.Children(func() {
		dayLeft := ui.Column().Key("cal-day-main").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0))
		dayLeft.Children(func() {
			renderDayOrWeekTimeGrid(st, view, db, dateProp, visibleEvents, days, true, now, today, readOnlyDate, openMode, opts, pal, df, loc)
		})

		// DayView right-hand companion panel (Mini Calendar + Day Event List) per DayFlow DayView.png.
		if !opts.Embedded {
			ui.Show(func() bool {
				w := st.rememberWidth("cal-day-split:"+view.ID, splitRow.Size().Get().Width)
				return w == 0 || w >= 718
			}, func() {
				renderDayRightPanel(st, db, dateProp, visibleEvents, eventsByDay, cursor, today, ccfg, openMode, opts, pal, df, loc)
			})
		}
	})
}

func renderDayRightPanel(
	st *State,
	db *database.Database,
	dateProp database.Property,
	visibleEvents []calEvent,
	eventsByDay map[string][]calEvent,
	cursor, today time.Time,
	ccfg database.CalendarViewConfig,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	_ = visibleEvents
	weekdayFull := []string{
		i18n.T("星期日"), i18n.T("星期一"), i18n.T("星期二"), i18n.T("星期三"),
		i18n.T("星期四"), i18n.T("星期五"), i18n.T("星期六"),
	}
	dayKey := cursor.Format("2006-01-02")
	dayEvents := slices.Clone(eventsByDay[dayKey])
	sort.SliceStable(dayEvents, func(i, j int) bool {
		if dayEvents[i].isAllDay != dayEvents[j].isAllDay {
			return dayEvents[i].isAllDay
		}
		return dayEvents[i].startTime.Before(dayEvents[j].startTime)
	})

	ui.Column().Key("cal-day-right").Style(s.Width(258), s.NoShrink(true), s.Background(df.sidebarBg), s.BorderColor(pal.Border), s.BorderWidth(0, 0, 0, 1)).Children(func() {
		ui.Box().Style(s.Padding(12, 12, 12, 12), s.BorderColor(pal.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			miniMonth := st.CalendarMiniMonth.Get()
			if miniMonth.IsZero() {
				miniMonth = time.Date(cursor.Year(), cursor.Month(), 1, 0, 0, 0, 0, loc)
			}
			renderMiniCalendar(
				"dayright", miniMonth, cursor, today, ccfg.WeekStart,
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

		ui.Column().Key("cal-day-agenda").Style(s.Grow(1), s.MinHeight(0), s.Padding(12, 12), s.Gap(8)).Children(func() {
			dayHdr := fmt.Sprintf(i18n.T("%d 月 %d 日 %s"), int(cursor.Month()), cursor.Day(), weekdayFull[int(cursor.Weekday())])
			ui.Text(dayHdr).Style(s.FontSize(14), s.FontWeight(600), s.TextColor(pal.Text), s.SingleLine(true))

			if len(dayEvents) == 0 {
				ui.Box().Style(s.Padding(16, 4)).Children(func() {
					ui.Text(i18n.T("当日暂无日程")).Style(s.FontSize(12.5), s.TextColor(pal.TextMuted))
				})
				return
			}

			ui.ScrollView().Key("cal-day-rscroll").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Gap(6)).Children(func() {
					for _, ev := range dayEvents {
						item := ev
						evCol := dayflowEventColors(pal.Dark, item.color)
						isSelected := func() bool { return st.CalendarDetailOpen.Get() && st.CalendarDetailRecordID == item.rec.ID }
						bg := func() s.Color {
							if isSelected() {
								return evCol.selectedBg
							}
							return pal.Paper
						}
						fg := func() s.Color {
							if isSelected() {
								return evCol.selectedText
							}
							return pal.Text
						}
						subFg := func() s.Color {
							if isSelected() {
								return evCol.selectedText.Alpha(0.85)
							}
							return pal.TextMuted
						}
						ak := "dayright:" + dayKey + ":" + item.rec.ID
						card := ui.Column().Key("cdr:"+ak).Style(s.Padding(7, 10), s.Radius(7), s.Gap(2), s.Background(bg), s.BorderWidth(1), s.BorderWidth(1, 1, 1, 3.5), s.BorderColor(pal.Border), s.Cursor(s.CursorPointer)).Role(ui.RoleListItem).Label(item.rec.Title)
						card.Draw(func(p *ui.Painter, r ui.Rect) {
							p.Fill(ui.Rect{X: r.X, Y: r.Y + 2, W: 3, H: max(4, r.H-4)}, evCol.line, 1.5)
						})
						cardHover := hoverState(card)
						card.Style(s.When(func() bool { return cardHover.Get() && !isSelected() }, s.Background(pal.RowHover)))
						card.Children(func() {
							title := strings.TrimSpace(item.rec.Title)
							if title == "" {
								title = i18n.T("未命名")
							}
							ui.Text(title).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(fg), s.SingleLine(true))
							ui.Text(formatEventTimeRange(item)).Style(s.FontSize(11), s.TextColor(subFg), s.SingleLine(true))
						})
						onRecordClick(card, func() {
							openCalendarDetailPopover(st, item, ak, loc)
						}, func() {
							st.CalendarDetailOpen.Set(false)
							if opts.OnOpenRecord != nil {
								opts.OnOpenRecord(item.rec, openMode)
							}
						})
						maybeRenderCalendarDetailPopover(card, st, db, dateProp, item, ak, openMode, opts, pal, df, loc)
					}
				})
			})
		})
	})
}

func renderDayOrWeekTimeGrid(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	dateProp database.Property,
	visibleEvents []calEvent,
	days []time.Time,
	isDayMode bool,
	now, today time.Time,
	readOnlyDate bool,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	numCols := len(days)
	if numCols == 0 {
		return
	}
	wkNames := []string{
		i18n.T("周日"), i18n.T("周一"), i18n.T("周二"), i18n.T("周三"),
		i18n.T("周四"), i18n.T("周五"), i18n.T("周六"),
	}
	weekdayFull := []string{
		i18n.T("星期日"), i18n.T("星期一"), i18n.T("星期二"), i18n.T("星期三"),
		i18n.T("星期四"), i18n.T("星期五"), i18n.T("星期六"),
	}

	firstDay := dateOnly(days[0])
	lastDay := dateOnly(days[numCols-1])
	var allDayEvents []calEvent
	timedByDay := make([][]calEvent, numCols)
	for _, ev := range visibleEvents {
		if ev.endDay.Before(firstDay) || ev.startDay.After(lastDay) {
			continue
		}
		if ev.isAllDay {
			allDayEvents = append(allDayEvents, ev)
			continue
		}
		for ci, d := range days {
			if dateOnly(d).Equal(ev.startDay) {
				timedByDay[ci] = append(timedByDay[ci], ev)
				break
			}
		}
	}

	root := ui.Column().Key("cal-tg-root").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0))

	root.Children(func() {
		size := root.Size()
		ui.DynamicOn(func() float32 { return st.rememberWidth("cal-tg:"+view.ID, size.Get().Width) }, func(totalW float32) {
			scrollKey := view.ID + ":" + map[bool]string{true: "day", false: "week"}[isDayMode]

			if totalW <= 0 {
				totalW = 860
			}
			colsAreaW := max(float32(220), totalW-dfTimeGutterW)
			dayW := (colsAreaW - float32(numCols-1)) / float32(numCols)

			// Scroll to 07:30 on first visit to Week or Day mode.
			if st.CalendarTimeScrolledKey != scrollKey {
				st.CalendarTimeScrolledKey = scrollKey
				st.CalendarTimeScroll.ScrollTo(0, 7.5*dfHourHeight)
			}

			allDayLanes := packSpanSegments(st, allDayEvents, days, dayW)
			allDayRowH := max(float32(28), float32(len(allDayLanes))*23+8)

			// 1. Fixed Weekday / Day Subtitle Header Row.
			ui.Row().Key("cal-tg-hdr").Style(s.Height(32), s.Align(s.Center), s.BorderColor(df.gridLine), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Box().Style(s.Width(dfTimeGutterW), s.NoShrink(true))
				if isDayMode {
					d := days[0]
					ui.Box().Style(s.Grow(1), s.Padding(0, 10)).Children(func() {
						ui.Text(weekdayFull[int(d.Weekday())]).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(pal.TextMuted), s.SingleLine(true))
					})
				} else {
					for i, d := range days {
						isToday := d.Year() == today.Year() && d.Month() == today.Month() && d.Day() == today.Day()
						ui.Row().Style(s.Width(0), s.Grow(1), s.Gap(5), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
							ui.Text(wkNames[int(d.Weekday())]).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(pal.TextMuted), s.NoWrap(true))
							if isToday {
								ui.Box().Style(s.Width(22), s.Height(22)).Style(s.Radius(11), s.Background(df.todayBg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
									ui.Textf("%d", d.Day()).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(df.todayFg), s.NoWrap(true))
								})
							} else {
								ui.Textf("%d", d.Day()).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(pal.Text), s.NoWrap(true))
							}
						})
						_ = i
					}
				}
			})

			// 2. Fixed All-Day Row with packed multi-day/all-day spanning bars.
			ui.Row().Key("cal-tg-allday").Style(s.Height(allDayRowH), s.Align(s.Stretch), s.BorderColor(df.gridLine), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Box().Style(s.Width(dfTimeGutterW), s.Padding(0, 6), s.Align(s.End), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
					ui.Text(i18n.T("全天")).Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.NoWrap(true))
				})

				allDayArea := ui.Box().Key("cal-tg-adarea").Style(s.Grow(1), s.MinWidth(0), s.Height(allDayRowH))
				allDayArea.Children(func() {
					// Day drop cells in All-Day strip.
					ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
						for i, d := range days {
							if i > 0 {
								ui.Box().Style(s.Width(1), s.Background(df.gridLine))
							}
							day := d
							dKey := day.Format("2006-01-02")
							bg := pal.Paper
							if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
								bg = df.weekendBg
							}
							cell := ui.Box().Key("cad:"+dKey).Style(s.Width(0), s.Grow(1), s.Height(allDayRowH), s.Background(bg))
							if !readOnlyDate {
								cell.OnDrop(func(dropVal calEventDrag, _ ui.Point) {
									applyCalendarDayDrop(st, dateProp, dropVal, day, loc, opts)
								})
								dropOver := ui.NewSignal(false)
								cell.OnDragOver(func(_ calEventDrag, over bool) { dropOver.Set(over) })
								cell.Style(s.When(dropOver, s.Background(pal.AccentSoft)))
								cell.OnPointer(func(ev ui.PointerEvent) {
									if ev.Button == 0 && ev.Kind == ui.PointerPress && ev.Clicks == 2 {
										createRecordWithInitial(st, db, map[string]database.Value{
											dateProp.ID: database.DateRangeValue(dKey, "", false),
										}, opts)
									}
								})
							}
						}
					})

					// Overlaid continuous All-day event bars.
					for laneIdx, lane := range allDayLanes {
						y := 4 + float32(laneIdx)*23
						for _, seg := range lane {
							x := float32(seg.colStart)*(dayW+1) + 3
							w := float32(seg.colEnd-seg.colStart+1)*(dayW+1) - 7
							if w < 18 {
								w = 18
							}
							ak := "allday:" + seg.ev.rec.ID
							renderSpanningEventBar(st, db, dateProp, seg.ev, ak, x, y, w, 20, dayW, seg.contLeft, seg.contRight, readOnlyDate, openMode, opts, pal, df, loc)
						}
					}
				})
			})

			// 3. Scrollable 24-Hour Time Grid.
			totalGridH := 24 * dfHourHeight
			todayCol := -1
			for ci, d := range days {
				if d.Year() == today.Year() && d.Month() == today.Month() && d.Day() == today.Day() {
					todayCol = ci
					break
				}
			}
			curNow := now
			if opts.NowFn != nil || opts.Now.IsZero() {
				curNow = opts.currentNow().In(loc)
			}
			nowSig := ui.NewSignal(curNow)
			if todayCol >= 0 && (opts.NowFn != nil || opts.Now.IsZero()) {
				c := ui.Current()
				stopped := false
				var cancelTick func()
				var scheduleTick func(at time.Time)
				scheduleTick = func(at time.Time) {
					nextMin := at.Truncate(time.Minute).Add(time.Minute)
					wait := nextMin.Sub(at)
					if wait <= 0 {
						wait = time.Minute
					} else if wait < 50*time.Millisecond {
						wait = 50 * time.Millisecond
					}
					cancelTick = c.After(wait, func() {
						if stopped {
							return
						}
						latest := opts.currentNow().In(loc)
						prev := nowSig.Peek()
						if latest.Hour() != prev.Hour() || latest.Minute() != prev.Minute() ||
							latest.Year() != prev.Year() || latest.Month() != prev.Month() || latest.Day() != prev.Day() {
							nowSig.Set(latest)
						}
						scheduleTick(latest)
					})
				}
				scheduleTick(curNow)
				ui.OnCleanup(func() {
					stopped = true
					if cancelTick != nil {
						cancelTick()
					}
				})
			}
			nowYFn := func() float32 {
				t := nowSig.Get()
				return float32(t.Hour()*60+t.Minute()) / 60 * dfHourHeight
			}
			badgeYFn := func() float32 {
				return max(0, min(totalGridH-18, nowYFn()-9))
			}
			nowTextFn := func() string {
				return nowSig.Get().Format("15:04")
			}

			var tgScroll ui.Element
			ui.Column().Key("cal-tg-scroll-wrap").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				tgScroll = ui.ScrollView().Key("cal-tg-scroll").Style(s.Grow(1), s.MinHeight(0))
				uiscroll.Attach(tgScroll, uiscroll.Options{Vertical: true, Track: st.CalendarTimeScroll})
			})
			tgScroll.Children(func() {
				gridRow := ui.Row().Key("cal-tg-canvas").Style(s.Height(totalGridH), s.Align(s.Stretch))
				gridRow.Children(func() {
					// Left Hour Gutter (00:00 .. 23:00 + current time badge).
					gutter := ui.Box().Key("cal-tg-gutter").Style(s.Width(dfTimeGutterW), s.Height(totalGridH), s.NoShrink(true))
					gutter.Draw(func(p *ui.Painter, r ui.Rect) {
						for h := 1; h < 24; h++ {
							y := r.Y + float32(h)*dfHourHeight
							p.Text(p.ShapeText(fmt.Sprintf("%02d:00", h), s.FontSize(11), 0), r.X+10, y-7, pal.TextMuted)
						}
					})
					if todayCol >= 0 {
						gutter.Children(func() {
							ui.Box().Key("cal-now-badge").Style(s.Position(s.Absolute), s.Right(6), s.Top(badgeYFn), s.Height(18), s.Padding(0, 6), s.Radius(4), s.Background(df.nowBadgeBg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
								ui.Text(nowTextFn).Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(df.nowBadgeFg), s.NoWrap(true))
							})
						})
					}

					// Day Columns Area.
					dayArea := ui.Box().Key("cal-tg-cols").Style(s.Grow(1), s.MinWidth(0), s.Height(totalGridH))
					dayArea.Children(func() {
						// Background hour lines & double-click hourly creation cells.
						ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
							for ci, d := range days {
								if ci > 0 {
									ui.Box().Style(s.Width(1), s.Background(df.gridLine))
								}
								day := d
								dKey := day.Format("2006-01-02")
								bg := pal.Paper
								if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
									bg = df.weekendBg
								}
								col := ui.Column().Key("tg-col:"+dKey).Style(s.Width(0), s.Grow(1), s.Height(totalGridH), s.Background(bg))
								col.Draw(func(p *ui.Painter, r ui.Rect) {
									for h := 0; h < 24; h++ {
										y := r.Y + float32(h)*dfHourHeight
										if h > 0 {
											p.Line(r.X, y, r.X+r.W, y, 1, df.gridLine)
										}
										halfY := y + dfHourHeight*0.5
										p.Line(r.X, halfY, r.X+r.W, halfY, 1, df.subGridLine)
									}
								})
								if !readOnlyDate {
									col.OnDrop(func(dropVal calEventDrag, _ ui.Point) {
										applyCalendarDayDrop(st, dateProp, dropVal, day, loc, opts)
									})
									col.Children(func() {
										for h := 0; h < 24; h++ {
											hr := h
											slot := ui.Box().Key(fmt.Sprintf("tg-slot:%s:%02d", dKey, hr)).Style(s.Height(dfHourHeight))
											slot.OnPointer(func(ev ui.PointerEvent) {
												if ev.Button == 0 && ev.Kind == ui.PointerPress && ev.Clicks == 2 {
													sStr := fmt.Sprintf("%sT%02d:00", dKey, hr)
													endHr := hr + 1
													eStr := fmt.Sprintf("%sT%02d:00", dKey, endHr)
													if endHr >= 24 {
														eStr = dKey + "T23:59"
													}
													createRecordWithInitial(st, db, map[string]database.Value{
														dateProp.ID: database.DateRangeValue(sStr, eStr, true),
													}, opts)
												}
											})
										}
									})
								}
							}
						})

						// Positioned overlapping timed events per day column.
						for ci, d := range days {
							dKey := d.Format("2006-01-02")
							laidOut := layoutOverlappingTimedEvents(timedByDay[ci])
							colLeft := float32(ci) * (dayW + 1)
							for _, slot := range laidOut {
								renderTimedEventBlock(st, db, dateProp, slot, colLeft, dayW, numCols, dKey, readOnlyDate, openMode, opts, pal, df, loc)
							}
						}

						// Live Current Time Indicator Line across columns + dot on Today column.
						if todayCol >= 0 {
							dotX := float32(todayCol)*(dayW+1) - 3
							if dotX < 0 {
								dotX = 0
							}
							line := ui.Box().Key("cal-now-line").Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(nowYFn), s.Height(1.5), s.Background(df.nowLine)).PassThrough(true)
							_ = line
							ui.Box().Key("cal-now-dot").Style(s.Position(s.Absolute), s.Left(dotX), s.Top(func() float32 { return nowYFn() - 3 }), s.Radius(3.5), s.Background(df.nowLine)).Style(s.Width(7), s.Height(7)).PassThrough(true)
						}
					})
				})
			})
		})
	})
}

func renderTimedEventBlock(
	st *State,
	db *database.Database,
	dateProp database.Property,
	slot timedSlotLayout,
	colLeft, dayW float32,
	numDays int,
	dayKey string,
	readOnlyDate bool,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	ev := slot.ev
	draggingTimed := func() bool {
		if !st.CalendarDragActive || st.CalendarDragRecordID != ev.rec.ID {
			return false
		}
		m := st.CalendarDragMode
		return m == calDragTimedMove || m == calDragTimedTop || m == calDragTimedBottom
	}
	timedGeom := func() (time.Time, time.Time, float32, float32, float32, float32) {
		dispStart, dispEnd := ev.startTime, ev.endTime
		previewLeft := colLeft
		if draggingTimed() {
			_ = st.dragRev.Get()
			dMins := snapMinutes15(int(math.Round(float64(st.CalendarDragDY / dfHourHeight * 60))))
			dDays := 0
			if st.CalendarDragMode == calDragTimedMove && numDays > 1 && dayW > 0 {
				dDays = int(math.Round(float64(st.CalendarDragDX / colWFloat(dayW))))
				maxLeft := float32(numDays-1) * (dayW + 1)
				previewLeft = min(max(0, colLeft+float32(dDays)*(dayW+1)), maxLeft)
			}
			dispStart, dispEnd = previewTimedRange(st.CalendarDragOrigStart, st.CalendarDragOrigEnd, st.CalendarDragMode, dDays, dMins)
		}
		sMin := dispStart.Hour()*60 + dispStart.Minute()
		eMin := dispEnd.Hour()*60 + dispEnd.Minute()
		if !dateOnly(dispEnd).Equal(dateOnly(dispStart)) {
			eMin = 24 * 60
		}
		if eMin <= sMin {
			eMin = min(24*60, sMin+30)
		}
		topPx := float32(sMin) / 60 * dfHourHeight
		hPx := max(float32(22), float32(eMin-sMin)/60*dfHourHeight-2)
		subW := (dayW - 6) / float32(slot.colCount)
		x := previewLeft + 3 + float32(slot.colIdx)*subW
		w := max(float32(28), subW-2)
		return dispStart, dispEnd, x, topPx, w, hPx
	}

	evCol := dayflowEventColors(pal.Dark, ev.color)
	isSelected := func() bool { return st.CalendarDetailOpen.Get() && st.CalendarDetailRecordID == ev.rec.ID }
	bg := func() s.Color {
		if isSelected() {
			return evCol.selectedBg
		}
		return evCol.bg
	}
	fg := func() s.Color {
		if isSelected() {
			return evCol.selectedText
		}
		return evCol.text
	}

	anchorKey := "timed:" + dayKey + ":" + ev.rec.ID
	blk := ui.Column().Key("ctimed:"+anchorKey).Style(
		s.Position(s.Absolute),
		s.Left(func() float32 { _, _, x, _, _, _ := timedGeom(); return x }),
		s.Top(func() float32 { _, _, _, topPx, _, _ := timedGeom(); return topPx }),
		s.Width(func() float32 { _, _, _, _, w, _ := timedGeom(); return w }),
		s.Height(func() float32 { _, _, _, _, _, hPx := timedGeom(); return hPx }),
		s.Radius(6),
		s.Background(bg),
		s.BorderColor(evCol.line),
		s.Overflow(s.Clip),
		s.Cursor(s.CursorPointer),
		s.BorderWidth(0, 0, 0, 3),
	).Role(ui.RoleListItem).Label(ev.rec.Title)
	blkHover := hoverState(blk)
	blk.Style(
		s.When(func() bool {
			_ = st.dragRev.Get()
			return draggingTimed()
		}, s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: 12, Spread: 0, Color: pal.ShadowEdge}), s.BorderWidth(1), s.BorderColor(evCol.line)),
		s.When(func() bool { return blkHover.Get() && !isSelected() && !draggingTimed() }, s.Background(evCol.bg.Mix(pal.Text, 0.05))),
	)
	attachRecordContextMenu(blk, st, ev.rec, opts)

	tp := db.TitleProperty()
	isEditingTitle := func() bool {
		return tp != nil && st.Editing.Get() && st.EditRecordID.Get() == ev.rec.ID && st.EditPropID.Get() == tp.ID && !opts.ReadOnly
	}

	var moved bool
	blk.Children(func() {
		ui.DynamicOn(isEditingTitle, func(editingTitle bool) {
			if editingTitle {
				ui.Box().Style(s.Padding(2, 4), s.Grow(1), s.MinWidth(0)).Children(func() {
					renderCalendarEventTitleInput("cal-tm-tin:"+anchorKey, st, tp, pal, opts, 20)
				})
				return
			}

			// Top resize handle.
			if !readOnlyDate {
				tGrip := ui.Box().Key("ctmT:"+anchorKey).Style(s.Height(5), s.Cursor(s.CursorResizeNS)).
					Role(ui.RoleButton).Label(i18n.T("调整开始时间") + ": " + ev.rec.Title)
				trackTimedEventDrag(st, tGrip, ev, calDragTimedTop, dayW, numDays, dateProp, loc, opts, &moved)
			}

			// Center draggable body.
			body := ui.Column().Key("ctmB:"+anchorKey).Style(s.Grow(1), s.MinHeight(0), s.Padding(2, 6), s.Gap(1))
			if !readOnlyDate {
				body.Style(s.Cursor(s.CursorGrab))
				trackTimedEventDrag(st, body, ev, calDragTimedMove, dayW, numDays, dateProp, loc, opts, &moved)
			}
			body.Children(func() {
				title := strings.TrimSpace(ev.rec.Title)
				if title == "" {
					title = i18n.T("未命名")
				}
				sMinInit := ev.startTime.Hour()*60 + ev.startTime.Minute()
				eMinInit := ev.endTime.Hour()*60 + ev.endTime.Minute()
				if !dateOnly(ev.endTime).Equal(dateOnly(ev.startTime)) {
					eMinInit = 24 * 60
				}
				if eMinInit <= sMinInit {
					eMinInit = min(24*60, sMinInit+30)
				}
				hInit := max(float32(22), float32(eMinInit-sMinInit)/60*dfHourHeight-2)
				titleEl := ui.Text(title).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(fg))
				if hInit >= 42 {
					titleEl.Style(s.Wrap(true))
				} else {
					titleEl.Style(s.SingleLine(true))
				}
				ui.Show(func() bool { _, _, _, _, _, hPx := timedGeom(); return hPx >= 36 }, func() {
					ui.Text(func() string {
						ds, de, _, _, _, _ := timedGeom()
						return fmt.Sprintf("%s – %s", ds.Format("15:04"), de.Format("15:04"))
					}).Style(s.FontSize(10.5), s.TextColor(func() s.Color { return fg().Alpha(0.82) }), s.SingleLine(true))
				})
			})

			// Bottom resize handle.
			if !readOnlyDate {
				bGrip := ui.Box().Key("ctmBot:"+anchorKey).Style(s.Height(5), s.Cursor(s.CursorResizeNS)).
					Role(ui.RoleButton).Label(i18n.T("调整结束时间") + ": " + ev.rec.Title)
				trackTimedEventDrag(st, bGrip, ev, calDragTimedBottom, dayW, numDays, dateProp, loc, opts, &moved)
			}
		})
	})

	onRecordClick(blk, func() {
		if isEditingTitle() {
			return
		}
		if moved {
			moved = false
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
	maybeRenderCalendarDetailPopover(blk, st, db, dateProp, ev, anchorKey, openMode, opts, pal, df, loc)
}

func colWFloat(w float32) float32 {
	if w <= 0 {
		return 100
	}
	return w
}

// Year View (Fixed-Week & Year-Canvas modes modeled after DayFlow YearView.tsx).
func renderYearView(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	dateProp database.Property,
	visibleEvents []calEvent,
	cursor, today time.Time,
	ccfg database.CalendarViewConfig,
	readOnlyDate bool,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	yMode := ccfg.YearMode
	if yMode == "" {
		yMode = "fixed-week"
	}
	if yMode == "year-canvas" {
		renderYearCanvasView(st, view, db, dateProp, visibleEvents, cursor, today, readOnlyDate, openMode, opts, pal, df, loc)
		return
	}
	renderYearFixedWeekView(st, view, db, dateProp, visibleEvents, cursor, today, ccfg, readOnlyDate, openMode, opts, pal, df, loc)
}

func renderYearFixedWeekView(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	dateProp database.Property,
	visibleEvents []calEvent,
	cursor, today time.Time,
	ccfg database.CalendarViewConfig,
	readOnlyDate bool,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	_ = readOnlyDate
	year := cursor.Year()
	ws := 1
	if ccfg.WeekStart == 0 {
		ws = 0
	}
	const numCols = 37
	const monthLabelW float32 = 42

	yrRoot := ui.Column().Key("cal-yr-fixed").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0))

	yrRoot.Children(func() {
		size := yrRoot.Size()
		ui.DynamicOn(func() float32 { return st.rememberWidth("cal-yr-fixed:"+view.ID, size.Get().Width) }, func(areaW float32) {

			if areaW <= 0 {
				areaW = 920
			}
			gridW := max(float32(370), areaW-monthLabelW)
			colW := gridW / float32(numCols)
			narrowNames := narrowWeekdayNames()

			// 1. Fixed 37-column Weekday Header Strip at the top.
			ui.Row().Key("cal-yr-wkhdr").Style(s.Height(24), s.Align(s.Center), s.BorderColor(df.gridLine), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Box().Style(s.Width(monthLabelW), s.NoShrink(true))
				for col := 0; col < numCols; col++ {
					wd := (ws + col) % 7
					isWknd := wd == 0 || wd == 6
					lbl := narrowNames[wd]
					cell := ui.Box().Style(s.Width(0), s.Grow(1), s.Height(24))
					if isWknd {
						cell.Style(s.Background(df.weekendBg))
					}
					cell.Draw(func(p *ui.Painter, r ui.Rect) {
						x := r.X + r.W*0.5 - float32(len([]rune(lbl)))*3.8
						p.Text(p.ShapeText(lbl, s.FontSize(10.5), 0), x, r.Y+6, pal.TextMuted)
					})
				}
			})

			// 2. Scrollable 12-Month rows below header.
			var yrFScroll ui.Element
			ui.Column().Key("cal-yr-fscroll-wrap").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				yrFScroll = ui.ScrollView().Key("cal-yr-fscroll").Style(s.Grow(1), s.MinHeight(0))
				uiscroll.Attach(yrFScroll, uiscroll.Options{Vertical: true, Track: st.CalendarYearScroll})
			})
			yrFScroll.Children(func() {
				ui.Column().Key("cal-yr-rows").Children(func() {
					for m := time.January; m <= time.December; m++ {
						first := time.Date(year, m, 1, 0, 0, 0, 0, loc)
						nextM := first.AddDate(0, 1, 0)
						daysInM := int(nextM.Sub(first) / (24 * time.Hour))
						offset := (int(first.Weekday()) - ws + 7) % 7

						// Pack all events intersecting this month across the 37-column span.
						type yrSeg struct {
							ev     calEvent
							c0, c1 int
							cLeft  bool
							cRight bool
						}
						var segs []yrSeg
						lastM := first.AddDate(0, 0, daysInM-1)
						for _, ev := range visibleEvents {
							if ev.endDay.Before(first) || ev.startDay.After(lastM) {
								continue
							}
							sDay := ev.startDay
							eDay := ev.endDay
							if sDay.Before(first) {
								sDay = first
							}
							if eDay.After(lastM) {
								eDay = lastM
							}
							c0 := offset + sDay.Day() - 1
							c1 := offset + eDay.Day() - 1
							segs = append(segs, yrSeg{
								ev:     ev,
								c0:     c0,
								c1:     c1,
								cLeft:  ev.startDay.Before(first),
								cRight: ev.endDay.After(lastM),
							})
						}
						var lanes [][]yrSeg
						var laneEnds []int
						for _, seg := range segs {
							placed := false
							for li := range lanes {
								if seg.c0 > laneEnds[li] {
									lanes[li] = append(lanes[li], seg)
									laneEnds[li] = seg.c1
									placed = true
									break
								}
							}
							if !placed {
								lanes = append(lanes, []yrSeg{seg})
								laneEnds = append(laneEnds, seg.c1)
							}
						}

						rowH := max(float32(54), 22+float32(len(lanes))*18+4)
						row := ui.Row().Key(fmt.Sprintf("yrm:%d:%d", year, int(m))).Style(s.Height(rowH), s.Align(s.Stretch), s.BorderColor(df.gridLine), s.BorderWidth(0, 0, 1, 0))
						row.Children(func() {
							ui.Box().Style(s.Width(monthLabelW), s.Padding(6, 4), s.Align(s.Center), s.NoShrink(true), s.BorderColor(df.gridLine), s.BorderWidth(0, 1, 0, 0)).Children(func() {
								ui.Text(shortMonthLabel(m)).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.TextMuted), s.NoWrap(true))
							})

							mGrid := ui.Box().Key(fmt.Sprintf("yrmg:%d:%d", year, int(m))).Style(s.Grow(1), s.MinWidth(0), s.Height(rowH))
							mGrid.Children(func() {
								ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
									for col := 0; col < numCols; col++ {
										wd := (ws + col) % 7
										isWknd := wd == 0 || wd == 6
										dayNum := col - offset + 1
										valid := dayNum >= 1 && dayNum <= daysInM
										cell := ui.Box().Style(s.Width(0), s.Grow(1), s.Height(rowH), s.Padding(3, 2, 0, 0), s.BorderColor(df.subGridLine), s.BorderWidth(0, 1, 0, 0))
										if isWknd {
											cell.Style(s.Background(df.weekendBg))
										}
										if valid {
											d := time.Date(year, m, dayNum, 0, 0, 0, 0, loc)
											isToday := d.Year() == today.Year() && d.Month() == today.Month() && d.Day() == today.Day()
											cell.Style(s.Cursor(s.CursorPointer))
											cell.Children(func() {
												ui.Row().Style(s.Justify(s.End), s.Padding(0, 2)).Children(func() {
													if isToday {
														ui.Box().Style(s.Width(17), s.Height(17)).Style(s.Radius(8.5), s.Background(df.todayBg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
															ui.Textf("%d", dayNum).Style(s.FontSize(10), s.FontWeight(600), s.TextColor(df.todayFg), s.NoWrap(true))
														})
													} else {
														ui.Textf("%d", dayNum).Style(s.FontSize(10.5), s.TextColor(pal.TextMuted), s.NoWrap(true))
													}
												})
											})
											cell.OnClick(func() {
												st.CalendarCursor.Set(d)
												st.CalendarMiniMonth.Set(first)
											})
										}
									}
								})

								// Event bars overlaid inside month row.
								for laneIdx, lane := range lanes {
									y := 21 + float32(laneIdx)*18
									for _, seg := range lane {
										x := float32(seg.c0)*colW + 1
										w := max(colW-2, float32(seg.c1-seg.c0+1)*colW-2)
										ak := fmt.Sprintf("yfw:%d:%d:%s", year, int(m), seg.ev.rec.ID)
										renderYearEventPill(st, view, db, dateProp, seg.ev, ak, x, y, w, 16, seg.cLeft, seg.cRight, openMode, opts, pal, df, loc)
									}
								}
							})
						})
					}
				})
			})
		})
	})
}

func renderYearCanvasView(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	dateProp database.Property,
	visibleEvents []calEvent,
	cursor, today time.Time,
	readOnlyDate bool,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	_ = readOnlyDate
	year := cursor.Year()
	jan1 := time.Date(year, time.January, 1, 0, 0, 0, 0, loc)
	dec31 := time.Date(year, time.December, 31, 0, 0, 0, 0, loc)
	const colsPerRow = 18

	var allDays []time.Time
	for d := jan1; !d.After(dec31); d = d.AddDate(0, 0, 1) {
		allDays = append(allDays, d)
	}

	var scroll ui.Element
	ui.Column().Key("cal-yr-cscroll-wrap").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		scroll = ui.ScrollView().Key("cal-yr-cscroll").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0))
		uiscroll.Attach(scroll, uiscroll.Options{Vertical: true, Track: st.CalendarYearScroll})
	})

	scroll.Children(func() {
		size := scroll.Size()
		ui.DynamicOn(func() float32 { return st.rememberWidth("cal-yr-scroll:"+view.ID, size.Get().Width) }, func(areaW float32) {

			if areaW <= 0 {
				areaW = 920
			}
			colW := areaW / float32(colsPerRow)

			ui.Column().Key("cal-yr-canvas").Children(func() {
				for rowStart := 0; rowStart < len(allDays); rowStart += colsPerRow {
					rowEnd := min(len(allDays), rowStart+colsPerRow)
					rowDays := allDays[rowStart:rowEnd]
					lanes := packSpanSegments(st, visibleEvents, rowDays, colW)
					// Also include single-day events inside packSpanSegments? packSpanSegments works for both single and multi-day!
					rowH := max(float32(58), 24+float32(len(lanes))*18+6)

					rowBox := ui.Box().Key(fmt.Sprintf("yrcr:%d:%d", year, rowStart)).Style(s.Height(rowH), s.BorderColor(df.gridLine), s.BorderWidth(0, 0, 1, 0))
					rowBox.Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
							for ci := 0; ci < colsPerRow; ci++ {
								if ci >= len(rowDays) {
									ui.Box().Style(s.Width(0), s.Grow(1), s.Height(rowH), s.Background(df.cellOutBg))
									continue
								}
								d := rowDays[ci]
								isToday := d.Year() == today.Year() && d.Month() == today.Month() && d.Day() == today.Day()
								isMonthStart := d.Day() == 1
								cell := ui.Box().Key("yrcd:"+d.Format("2006-01-02")).Style(s.Width(0), s.Grow(1), s.Height(rowH), s.Padding(4, 4, 0, 4), s.BorderColor(df.subGridLine), s.Cursor(s.CursorPointer), s.BorderWidth(0, 1, 0, 0))
								if isMonthStart {
									cell.Draw(func(p *ui.Painter, r ui.Rect) {
										p.Line(r.X, r.Y, r.X, r.Y+r.H, 1.5, df.todayBg)
									})
								}
								cell.Children(func() {
									ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
										if isMonthStart {
											ui.Box().Style(s.Padding(1, 5), s.Radius(4), s.Background(df.todayBg)).Children(func() {
												ui.Text(shortMonthLabel(d.Month())).Style(s.FontSize(10), s.FontWeight(700), s.TextColor(df.todayFg), s.NoWrap(true))
											})
										} else {
											ui.Box()
										}
										if isToday {
											ui.Box().Style(s.Width(18), s.Height(18)).Style(s.Radius(9), s.Background(df.todayBg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
												ui.Textf("%d", d.Day()).Style(s.FontSize(10), s.FontWeight(600), s.TextColor(df.todayFg), s.NoWrap(true))
											})
										} else {
											ui.Textf("%d", d.Day()).Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.NoWrap(true))
										}
									})
								})
								cell.OnClick(func() {
									st.CalendarCursor.Set(d)
									st.CalendarMiniMonth.Set(time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, loc))
								})
							}
						})

						for laneIdx, lane := range lanes {
							y := 24 + float32(laneIdx)*18
							for _, seg := range lane {
								x := float32(seg.colStart)*colW + 2
								w := max(float32(14), float32(seg.colEnd-seg.colStart+1)*colW-4)
								ak := fmt.Sprintf("ycnv:%d:%s", rowStart, seg.ev.rec.ID)
								renderYearEventPill(st, view, db, dateProp, seg.ev, ak, x, y, w, 16, seg.contLeft, seg.contRight, openMode, opts, pal, df, loc)
							}
						}
					})
				}
			})
		})
	})
}

func renderYearEventPill(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	dateProp database.Property,
	ev calEvent,
	anchorKey string,
	x, y, w, h float32,
	contLeft, contRight bool,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	_ = view
	evCol := dayflowEventColors(pal.Dark, ev.color)
	isSelected := func() bool { return st.CalendarDetailOpen.Get() && st.CalendarDetailRecordID == ev.rec.ID }
	bg := func() s.Color {
		if isSelected() {
			return evCol.selectedBg
		}
		return evCol.bg
	}
	fg := func() s.Color {
		if isSelected() {
			return evCol.selectedText
		}
		return evCol.text
	}
	lr, rr := float32(4), float32(4)
	if contLeft {
		lr = 0
	}
	if contRight {
		rr = 0
	}
	pill := ui.Row().Key("ypill:"+anchorKey).Style(s.Position(s.Absolute), s.Left(x), s.Top(y), s.Width(w), s.Height(h), s.Padding(0, 3), s.Background(bg), s.Align(s.Center), s.Gap(2), s.Overflow(s.Clip), s.Cursor(s.CursorPointer), s.Radius(lr, rr, rr, lr)).Role(ui.RoleListItem).Label(ev.rec.Title)
	if !contLeft {
		pill.Style(s.BorderWidth(0, 0, 0, 2)).Style(s.BorderColor(evCol.line))
	}
	pill.Children(func() {
		title := strings.TrimSpace(ev.rec.Title)
		if title == "" {
			title = i18n.T("未命名")
		}
		ui.Text(title).Style(s.FontSize(10), s.FontWeight(500), s.TextColor(fg), s.SingleLine(true))
	})
	onRecordClick(pill, func() {
		openCalendarDetailPopover(st, ev, anchorKey, loc)
	}, func() {
		st.CalendarDetailOpen.Set(false)
		if opts.OnOpenRecord != nil {
			opts.OnOpenRecord(ev.rec, openMode)
		}
	})
	maybeRenderCalendarDetailPopover(pill, st, db, dateProp, ev, anchorKey, openMode, opts, pal, df, loc)
}

// Agenda View modeled after DayFlow AgendaView.tsx.
func renderAgendaView(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	dateProp database.Property,
	visibleEvents []calEvent,
	cursor, today time.Time,
	ccfg database.CalendarViewConfig,
	readOnlyDate bool,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	_ = view
	_ = ccfg
	_ = readOnlyDate
	weekdayFull := []string{
		i18n.T("星期日"), i18n.T("星期一"), i18n.T("星期二"), i18n.T("星期三"),
		i18n.T("星期四"), i18n.T("星期五"), i18n.T("星期六"),
	}

	firstOfMonth := time.Date(cursor.Year(), cursor.Month(), 1, 0, 0, 0, 0, loc)
	lastOfMonth := firstOfMonth.AddDate(0, 1, -1)

	type agendaDay struct {
		day    time.Time
		allDay []calEvent
		timed  []calEvent
	}
	var daysList []agendaDay
	for d := firstOfMonth; !d.After(lastOfMonth); d = d.AddDate(0, 0, 1) {
		var ad, tm []calEvent
		for _, ev := range visibleEvents {
			if d.Before(ev.startDay) || d.After(ev.endDay) {
				continue
			}
			if ev.isAllDay {
				ad = append(ad, ev)
			} else {
				tm = append(tm, ev)
			}
		}
		if len(ad) > 0 || len(tm) > 0 {
			sort.SliceStable(tm, func(i, j int) bool {
				return tm[i].startTime.Before(tm[j].startTime)
			})
			daysList = append(daysList, agendaDay{day: d, allDay: ad, timed: tm})
		}
	}

	var agendaScroll ui.Element
	ui.Column().Key("cal-agenda-scroll-wrap").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		agendaScroll = ui.ScrollView().Key("cal-agenda-scroll").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Padding(14, 22))
		uiscroll.Attach(agendaScroll, uiscroll.Options{Vertical: true, Track: st.CalendarAgendaScroll})
	})
	agendaScroll.Children(func() {
		if len(daysList) == 0 {
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(48), s.Gap(8)).Children(func() {
				ui.Icon(iconViewCalendar).Style(s.FontSize(28), s.TextColor(pal.TextMuted.Alpha(0.45)))
				ui.Text(i18n.T("本月暂无日程")).Style(s.FontSize(14), s.FontWeight(500), s.TextColor(pal.TextMuted))
			})
			return
		}

		ui.Column().Key("cal-agenda-list").Style(s.MaxWidth(820), s.Gap(14)).Children(func() {
			for _, ag := range daysList {
				d := ag.day
				dKey := d.Format("2006-01-02")
				isToday := d.Year() == today.Year() && d.Month() == today.Month() && d.Day() == today.Day()

				ui.Column().Key("agday:" + dKey).Style(s.Gap(6)).Children(func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(0, 2, 4, 2), s.BorderColor(df.gridLine), s.BorderWidth(0, 0, 1, 0)).Children(func() {
						label := fmt.Sprintf(i18n.T("%d 月 %d 日 · %s"), int(d.Month()), d.Day(), weekdayFull[int(d.Weekday())])
						ui.Text(label).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(pal.Text))
						if isToday {
							ui.Box().Style(s.Padding(1, 7), s.Radius(9), s.Background(df.todayBg)).Children(func() {
								ui.Text(i18n.T("今天")).Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(df.todayFg), s.NoWrap(true))
							})
						}
					})

					if len(ag.allDay) > 0 {
						ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
							for _, ev := range ag.allDay {
								item := ev
								evCol := dayflowEventColors(pal.Dark, item.color)
								ak := "agad:" + dKey + ":" + item.rec.ID
								chip := ui.Row().Key("agchip:"+ak).Style(s.Padding(4, 9), s.Radius(6), s.Gap(6), s.Align(s.Center), s.Background(evCol.bg), s.BorderColor(evCol.line), s.Cursor(s.CursorPointer), s.BorderWidth(0, 0, 0, 3)).Role(ui.RoleListItem).Label(item.rec.Title)
								chip.Children(func() {
									title := strings.TrimSpace(item.rec.Title)
									if title == "" {
										title = i18n.T("未命名")
									}
									ui.Text(title).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(evCol.text), s.SingleLine(true))
									if item.endDay.After(item.startDay) {
										ui.Textf("%s → %s", item.startDay.Format("01/02"), item.endDay.Format("01/02")).
											Style(s.FontSize(11), s.TextColor(evCol.text.Alpha(0.75)), s.NoWrap(true))
									}
								})
								onRecordClick(chip, func() {
									openCalendarDetailPopover(st, item, ak, loc)
								}, func() {
									st.CalendarDetailOpen.Set(false)
									if opts.OnOpenRecord != nil {
										opts.OnOpenRecord(item.rec, openMode)
									}
								})
								maybeRenderCalendarDetailPopover(chip, st, db, dateProp, item, ak, openMode, opts, pal, df, loc)
							}
						})
					}

					for _, ev := range ag.timed {
						item := ev
						evCol := dayflowEventColors(pal.Dark, item.color)
						ak := "agtm:" + dKey + ":" + item.rec.ID
						row := ui.Row().Key("agrow:"+ak).Style(s.Padding(7, 10), s.Radius(7), s.Gap(10), s.Align(s.Center), s.Background(pal.Paper), s.BorderWidth(1), s.BorderColor(pal.Border), s.Cursor(s.CursorPointer)).
							Role(ui.RoleListItem).Label(item.rec.Title)
						row.Style(s.Hover(s.Background(pal.RowHover)))
						attachRecordContextMenu(row, st, item.rec, opts)
						row.Children(func() {
							ui.Box().Style(s.Width(3), s.Height(18), s.Radius(1.5), s.Background(evCol.line), s.NoShrink(true))
							ui.Text(formatEventTimeRange(item)).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(pal.TextMuted), s.Width(94), s.NoWrap(true))
							title := strings.TrimSpace(item.rec.Title)
							if title == "" {
								title = i18n.T("未命名")
							}
							ui.Text(title).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							if item.category != uncategorizedCatKey && item.category != "" {
								ui.Box().Style(s.Padding(2, 7), s.Radius(5), s.Background(evCol.bg), s.NoShrink(true)).Children(func() {
									ui.Text(item.category).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(evCol.text), s.NoWrap(true))
								})
							}
						})
						onRecordClick(row, func() {
							openCalendarDetailPopover(st, item, ak, loc)
						}, func() {
							st.CalendarDetailOpen.Set(false)
							if opts.OnOpenRecord != nil {
								opts.OnOpenRecord(item.rec, openMode)
							}
						})
						maybeRenderCalendarDetailPopover(row, st, db, dateProp, item, ak, openMode, opts, pal, df, loc)
					}
				})
			}
		})
	})
}
