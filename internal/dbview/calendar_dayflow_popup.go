package dbview

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uimenu"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type calendarAnchor struct {
	key     string
	element ui.Element
}

func openCalendarDetailPopover(st *State, ev calEvent, anchorKey string, loc *time.Location) {
	if st == nil || ev.rec == nil {
		return
	}
	if loc == nil {
		loc = time.UTC
	}
	st.CloseToolbarPopovers()
	st.EditPopoverOpen.Set(false)
	st.CalendarDetailOpen.Set(true)
	st.CalendarDetailRecordID = ev.rec.ID
	st.CalendarDetailAnchorKey.Set(anchorKey)
	st.CalendarDetailTitleDraft = ev.rec.Title
	st.CalendarDetailPickerOpen.Set(false)
	st.CalendarDetailEditingEnd.Set(false)
	st.EditDateStart = ev.origVal.Start
	if st.EditDateStart == "" {
		st.EditDateStart = formatDateTimeToken(ev.startTime, ev.hasTime)
	}
	st.EditDateEnd = ev.origVal.End
	st.EditDateIncludeTime = ev.origVal.IncludeTime || (ev.hasTime && !ev.isAllDay)
	st.EditDateHasEnd = st.EditDateEnd != ""
	st.CalendarDetailPickerMonth.Set(time.Date(ev.startDay.Year(), ev.startDay.Month(), 1, 0, 0, 0, 0, loc))
}

func maybeRenderCalendarDetailPopover(
	anchor ui.Element,
	st *State,
	db *database.Database,
	dateProp database.Property,
	ev calEvent,
	anchorKey string,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	if ev.rec == nil {
		return
	}
	id := ev.rec.ID
	entry := calendarAnchor{key: anchorKey, element: anchor}
	st.calAnchors[id] = append(st.calAnchors[id], entry)
	notify := func() { st.calAnchorRevision.Set(st.calAnchorRevision.Peek() + 1) }
	notify()
	ui.OnCleanup(func() {
		keys := slices.DeleteFunc(st.calAnchors[id], func(k calendarAnchor) bool { return k == entry })
		if len(keys) == 0 {
			delete(st.calAnchors, id)
		} else {
			st.calAnchors[id] = keys
		}
		notify()
	})
	ui.Show(func() bool {
		if !st.CalendarDetailOpen.Get() || st.CalendarDetailRecordID != id {
			return false
		}
		st.calAnchorRevision.Get()
		keys := st.calAnchors[id]
		chosen := st.CalendarDetailAnchorKey.Get()
		if len(keys) > 0 && !slices.ContainsFunc(keys, func(k calendarAnchor) bool { return k.key == chosen }) {
			chosen = keys[0].key
		}
		return anchorKey == chosen
	}, func() {
		renderCalendarEventDetailPopover(anchor, st, db, dateProp, ev, openMode, opts, pal, df, loc)
	})
}

func renderCalendarEventDetailPopover(
	anchor ui.Element,
	st *State,
	db *database.Database,
	dateProp database.Property,
	ev calEvent,
	openMode string,
	opts Options,
	pal Palette,
	df dfCalChrome,
	loc *time.Location,
) {
	if loc == nil {
		loc = time.UTC
	}
	tp := db.TitleProperty()
	catProp := df.catProp
	locked := st.Store.RecordReadOnly(ev.rec.ID)
	readOnly := opts.ReadOnly || locked
	tellLocked := func() { st.refuseEdit(ev.rec.ID) }
	readOnlyDate := readOnly || dateProp.Type != database.PropDate
	evCol := dayflowEventColors(pal.Dark, ev.color)

	styledPopover("cal-det-pop:"+ev.rec.ID, anchor, st.CalendarDetailOpen, pal, func() {
		commitTitle := func() {
			if readOnly || tp == nil {
				return
			}
			next := strings.TrimSpace(st.CalendarDetailTitleDraft)
			if next == "" || next == ev.rec.Title {
				return
			}
			st.setCellAndNotify(ev.rec.ID, tp.ID, database.TextValue(next), opts)
		}

		ui.Column().Key("cdp-box").Style(s.Width(364), s.Padding(10), s.Gap(10)).Children(func() {
			// 1. Header: Event Title + Color/Category Swatch Picker.
			ui.Column().Style(s.Gap(5)).Children(func() {

				ui.Text(i18n.T("事件标题")).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(pal.TextMuted))
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {

					if !readOnly && tp != nil {

						tin := uimenu.TextInput(&st.CalendarDetailTitleDraft)
						tin.
							Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.Padding(0, 10), s.Radius(8), s.Background(pal.Paper), s.BorderWidth(1), s.BorderColor(pal.BorderStrong), s.TextColor(pal.Text)).
							Label(i18n.T("事件标题"))
						tin.OnSubmit(func() {
							commitTitle()
						})
					} else {
						title := strings.TrimSpace(ev.rec.Title)
						if title == "" {
							title = i18n.T("未命名")
						}

						label := ui.Text(title).Style(s.FontSize(14), s.FontWeight(600), s.TextColor(pal.Text), s.Grow(1), s.MinWidth(0))
						if locked {
							label.OnClick(tellLocked)
						}
					}

					if catProp != nil && !readOnly {

						swBtn := ui.Row().Key("cdp-cat").Style(s.Height(32), s.Padding(0, 8), s.Radius(8), s.Gap(5), s.Background(pal.Paper), s.BorderWidth(1), s.BorderColor(pal.BorderStrong), s.Align(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleMenuButton).Label(i18n.T("选择分类"))
						swBtn.Children(func() {

							ui.Box().Style(s.Width(14), s.Height(14)).Style(s.Radius(4), s.Background(evCol.line))

							ui.Icon(iconChevronDown).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
						})
						swBtn.PopoverMenuButton(func(m *ui.Menu) {
							for _, opt := range catProp.Options {
								cand := opt
								m.Item(cand.Name).Checked(ev.category == cand.Name).OnClick(func() {
									st.setCellAndNotify(ev.rec.ID, catProp.ID, database.TextValue(cand.Name), opts)
								})
							}
							if ev.category != uncategorizedCatKey && ev.category != "" {
								m.Separator()
								m.Item(i18n.T("清除")).OnClick(func() {
									st.setCellAndNotify(ev.rec.ID, catProp.ID, database.EmptyValue(), opts)
								})
							}
						}, dbGlassMenuBtnOptions())
					} else {

						ui.Box().Style(s.Width(24), s.Height(24)).Style(s.Radius(6), s.Background(evCol.bg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {

							ui.Box().Style(s.Width(10), s.Height(10)).Style(s.Radius(3), s.Background(evCol.line))
						})
					}
				})
			})

			// 2. Time Range Section + All-Day Switch.
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {

					ui.Text(i18n.T("时间范围")).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(pal.TextMuted))
					if !readOnlyDate {
						allDay := !st.EditDateIncludeTime
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {

							ui.Text(i18n.T("全天")).Style(s.FontSize(11.5), s.TextColor(pal.TextMuted))
							toggleValue := ui.NewSignal(allDay)
							sw := ui.Switch(toggleValue, "").Key("cdp-allday").Label(i18n.T("全天")).OnChange(func() { allDay = toggleValue.Peek() })
							sw.OnChange(func() {
								nextInclude := !allDay
								st.EditDateIncludeTime = nextInclude
								sT, _, okS := database.ParseDateString(st.EditDateStart, loc)
								if !okS {
									sT = ev.startTime
								}
								eT, _, okE := database.ParseDateString(st.EditDateEnd, loc)
								if !okE {
									eT = ev.endTime
								}
								if nextInclude {
									if sT.Hour() == 0 && sT.Minute() == 0 {
										sT = time.Date(sT.Year(), sT.Month(), sT.Day(), 9, 0, 0, 0, loc)
									}
									if !eT.After(sT) {
										eT = sT.Add(time.Hour)
									}
									st.EditDateStart = formatDateTimeToken(sT, true)
									st.EditDateEnd = formatDateTimeToken(eT, true)
									st.EditDateHasEnd = true
								} else {
									st.EditDateStart = dateOnly(sT).Format("2006-01-02")
									if dateOnly(eT).After(dateOnly(sT)) {
										st.EditDateEnd = dateOnly(eT).Format("2006-01-02")
										st.EditDateHasEnd = true
									} else {
										st.EditDateEnd = ""
										st.EditDateHasEnd = false
									}
								}
								commitTitle()
								st.setCellAndNotify(ev.rec.ID, dateProp.ID, database.DateRangeValue(st.EditDateStart, st.EditDateEnd, nextInclude), opts)
							})
						})
					}
				})

				ui.Dynamic(func() {
					st.CalendarDetailPickerOpen.Get()
					st.CalendarDetailEditingEnd.Get()
					st.CalendarDetailPickerMonth.Get()
					startLabel := strings.ReplaceAll(st.EditDateStart, "T", " ")
					if startLabel == "" {
						startLabel = ev.startDay.Format("2006-01-02")
					}
					endLabel := strings.ReplaceAll(st.EditDateEnd, "T", " ")
					if endLabel == "" {
						endLabel = startLabel
					}

					rangeBox := ui.Row().Key("cdp-range").Style(s.Gap(6), s.Align(s.Center))
					rangeBox.Children(func() {

						sBtn := ui.Row().Key("cdp-sbtn").Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.Padding(0, 7), s.Radius(8), s.Background(pal.Paper), s.BorderWidth(1), s.BorderColor(pal.BorderStrong), s.Align(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label(i18n.T("开始时间"))
						if st.CalendarDetailPickerOpen.Peek() && !st.CalendarDetailEditingEnd.Peek() {

							sBtn.Style(s.BorderWidth(1.5), s.BorderColor(pal.Text))
						}
						sBtn.Children(func() {

							ui.Text(startLabel).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(pal.Text), s.SingleLine(true))
						})
						sBtn.OnClick(func() {
							if !readOnlyDate {
								if st.CalendarDetailPickerOpen.Peek() && !st.CalendarDetailEditingEnd.Peek() {
									st.CalendarDetailPickerOpen.Set(false)
								} else {
									st.CalendarDetailPickerOpen.Set(true)
									st.CalendarDetailEditingEnd.Set(false)
									if t, _, ok := database.ParseDateString(st.EditDateStart, loc); ok {
										st.CalendarDetailPickerMonth.Set(time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc))
										st.CalendarDetailHourScroll.ScrollTo(0, max(0, float32(t.Hour())*24-56))
										st.CalendarDetailMinScroll.ScrollTo(0, max(0, float32(t.Minute()/5)*24-56))
									}
								}
							} else {
								tellLocked()
							}
						})

						ui.Text("→").Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.NoWrap(true))

						eBtn := ui.Row().Key("cdp-ebtn").Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.Padding(0, 7), s.Radius(8), s.Background(pal.Paper), s.BorderWidth(1), s.BorderColor(pal.BorderStrong), s.Align(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label(i18n.T("结束时间"))
						if st.CalendarDetailPickerOpen.Peek() && st.CalendarDetailEditingEnd.Peek() {

							eBtn.Style(s.BorderWidth(1.5), s.BorderColor(pal.Text))
						}
						eBtn.Children(func() {

							ui.Text(endLabel).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(pal.Text), s.SingleLine(true))
						})
						eBtn.OnClick(func() {
							if !readOnlyDate {
								if st.CalendarDetailPickerOpen.Peek() && st.CalendarDetailEditingEnd.Peek() {
									st.CalendarDetailPickerOpen.Set(false)
								} else {
									st.CalendarDetailPickerOpen.Set(true)
									st.CalendarDetailEditingEnd.Set(true)
									if st.EditDateEnd == "" {
										st.EditDateEnd = st.EditDateStart
									}
									if t, _, ok := database.ParseDateString(st.EditDateEnd, loc); ok {
										st.CalendarDetailPickerMonth.Set(time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc))
										st.CalendarDetailHourScroll.ScrollTo(0, max(0, float32(t.Hour())*24-56))
										st.CalendarDetailMinScroll.ScrollTo(0, max(0, float32(t.Minute()/5)*24-56))
									}
								}
							} else {
								tellLocked()
							}
						})
					})

					// Expandable DayFlow Split Calendar + Time Selector Panel.
					if st.CalendarDetailPickerOpen.Peek() && !readOnlyDate {
						renderDayflowInlineDateTimePicker(st, dateProp, ev, df, pal, loc, opts, commitTitle)
					}
				})

			})

			// 3. Footer Bar: Open Detail Page + Delete.

			ui.Row().Key("cdp-foot").Style(s.Padding(8, 0, 0, 0), s.BorderColor(pal.Border), s.Align(s.Center), s.Justify(s.SpaceBetween), s.BorderWidth(1, 0, 0, 0)).Children(func() {

				openBtn := ui.Row().Key("cdp-open").Style(s.Height(28), s.Padding(0, 10), s.Radius(7), s.Gap(5), s.Align(s.Center), s.Background(pal.Surface), s.Cursor(s.CursorPointer)).
					Role(ui.RoleButton).Label(i18n.T("打开详情页"))
				openBtn.Style(s.Hover(s.Background(pal.RowHover)))
				openBtn.Children(func() {

					ui.Icon(iconExternal).Style(s.FontSize(12), s.TextColor(pal.Text))

					ui.Text(i18n.T("打开详情页")).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(pal.Text), s.NoWrap(true))
				})

				openBtn.OnClick(func() {
					commitTitle()
					st.CalendarDetailOpen.Set(false)
					st.CalendarDetailPickerOpen.Set(false)
					if opts.OnOpenRecord != nil {
						opts.OnOpenRecord(ev.rec, openMode)
					}
				})

				if !opts.ReadOnly {
					delBtn := ui.Row().Key("cdp-del").Style(s.Height(28), s.Padding(0, 10), s.Radius(7), s.Gap(5), s.Align(s.Center), s.Cursor(s.CursorPointer)).
						Role(ui.RoleButton).Label(i18n.T("删除"))
					delBtn.Style(s.Hover(s.Background(pal.Danger.Alpha(0.12))))
					delBtn.Children(func() {

						ui.Icon(iconTrash).Style(s.FontSize(12), s.TextColor(pal.Danger))

						ui.Text(i18n.T("删除")).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(pal.Danger), s.NoWrap(true))
					})
					delBtn.OnClick(func() {
						st.CalendarDetailOpen.Set(false)
						st.CalendarDetailPickerOpen.Set(false)
						trashSingleRecord(st, ev.rec, opts)
					})
				}
			})
		})
	})
}

func renderDayflowInlineDateTimePicker(
	st *State,
	dateProp database.Property,
	ev calEvent,
	df dfCalChrome,
	pal Palette,
	loc *time.Location,
	opts Options,
	commitTitle func(),
) {
	targetStr := &st.EditDateStart
	if st.CalendarDetailEditingEnd.Peek() {
		targetStr = &st.EditDateEnd
	}
	curT, _, okT := database.ParseDateString(*targetStr, loc)
	if !okT {
		curT = ev.startTime
	}
	monthCur := st.CalendarDetailPickerMonth.Get()
	if monthCur.IsZero() {
		monthCur = time.Date(curT.Year(), curT.Month(), 1, 0, 0, 0, 0, loc)
		ui.Current().After(0, func() {
			if st.CalendarDetailPickerMonth.Peek().IsZero() {
				st.CalendarDetailPickerMonth.Set(monthCur)
			}
		})
	}

	ui.Column().Key("cdp-picker").Style(s.Padding(10), s.Radius(10), s.Gap(8), s.Background(pal.Paper), s.BorderWidth(1), s.BorderColor(pal.BorderStrong), s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: 0, Color: pal.ShadowEdge})).Children(func() {
		ui.Row().Style(s.Gap(10), s.Align(s.Stretch)).Children(func() {
			// Left: Mini Month Calendar with << < YYYY年M月 > >>
			ui.Column().Key("cdp-cal").Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
				ui.Row().Style(s.Height(22), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Row().Style(s.Gap(2)).Children(func() {
						prevY := ui.Box().Key("cdp-py").Style(s.Width(20), s.Height(20)).Style(s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label("cdp-py")
						prevY.Style(s.Hover(s.Background(pal.RowHover)))
						prevY.Children(func() {

							ui.Icon(iconChevronsLeft).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
						})

						prevY.OnClick(func() {
							st.CalendarDetailPickerMonth.Set(monthCur.AddDate(-1, 0, 0))
						})

						prevM := ui.Box().Key("cdp-pm").Style(s.Width(20), s.Height(20)).Style(s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label("cdp-pm")
						prevM.Style(s.Hover(s.Background(pal.RowHover)))
						prevM.Children(func() {

							ui.Icon(iconChevronLeft).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
						})
						prevM.OnClick(func() {
							st.CalendarDetailPickerMonth.Set(monthCur.AddDate(0, -1, 0))
						})
					})

					ui.Textf(i18n.T("%d 年 %d 月"), monthCur.Year(), int(monthCur.Month())).
						Style(s.FontSize(12), s.FontWeight(600), s.TextColor(pal.Text), s.NoWrap(true))

					ui.Row().Style(s.Gap(2)).Children(func() {
						nextM := ui.Box().Key("cdp-nm").Style(s.Width(20), s.Height(20)).Style(s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label("cdp-nm")
						nextM.Style(s.Hover(s.Background(pal.RowHover)))
						nextM.Children(func() {

							ui.Icon(iconChevronRight).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
						})
						nextM.OnClick(func() {
							st.CalendarDetailPickerMonth.Set(monthCur.AddDate(0, 1, 0))
						})

						nextY := ui.Box().Key("cdp-ny").Style(s.Width(20), s.Height(20)).Style(s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label("cdp-ny")
						nextY.Style(s.Hover(s.Background(pal.RowHover)))
						nextY.Children(func() {

							ui.Icon(iconChevronsRight).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
						})
						nextY.OnClick(func() {
							st.CalendarDetailPickerMonth.Set(monthCur.AddDate(1, 0, 0))
						})
					})
				})

				narrowNames := narrowWeekdayNames()
				ui.Box().Style(s.Height(18)).Draw(func(p *ui.Painter, r ui.Rect) {
					cw := r.W / 7
					for i := 0; i < 7; i++ {
						wd := (1 + i) % 7
						lbl := narrowNames[wd]
						x := r.X + float32(i)*cw + cw*0.5 - float32(len([]rune(lbl)))*4.0
						p.Text(p.ShapeText(lbl, s.FontSize(10), 0), x, r.Y+3, pal.TextMuted)
					}
				})

				first := time.Date(monthCur.Year(), monthCur.Month(), 1, 0, 0, 0, 0, loc)
				off := (int(first.Weekday()) - 1 + 7) % 7
				start := first.AddDate(0, 0, -off)
				for rIdx := 0; rIdx < 6; rIdx++ {
					ui.Row().Key(fmt.Sprintf("cdp-r:%d", rIdx)).Style(s.Height(24), s.Align(s.Center)).Children(func() {
						for cIdx := 0; cIdx < 7; cIdx++ {
							d := start.AddDate(0, 0, rIdx*7+cIdx)
							dKey := d.Format("2006-01-02")
							inM := d.Month() == monthCur.Month()
							sel := d.Year() == curT.Year() && d.Month() == curT.Month() && d.Day() == curT.Day()
							btn := ui.Box().Key("cdp-d:"+dKey).Style(s.Width(0), s.Grow(1), s.Height(24), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label("cdp-day:" + dKey)
							cellBox := ui.Box().Style(s.Width(22), s.Height(22)).Style(s.Radius(6), s.Align(s.Center), s.Justify(s.Center))
							ink := pal.Text
							if !inM {
								ink = pal.TextMuted.Alpha(0.42)
							}
							if sel {

								cellBox.Style(s.Background(df.todayBg))
								ink = df.todayFg
							} else {
								cellBox.Style(s.When(hoverState(btn), s.Background(pal.RowHover)))
							}
							btn.Children(func() {
								cellBox.Children(func() {

									ui.Textf("%d", d.Day()).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(ink), s.NoWrap(true))
								})
							})

							btn.OnClick(func() {
								nextT := time.Date(d.Year(), d.Month(), d.Day(), curT.Hour(), curT.Minute(), 0, 0, loc)
								*targetStr = formatDateTimeToken(nextT, st.EditDateIncludeTime)
							})
						}
					})
				}
			})

			// Right: Dual Hour / Minute Picker Columns (when IncludeTime == true).

			if st.EditDateIncludeTime {

				ui.Column().Key("cdp-time").Style(s.Width(98), s.NoShrink(true), s.Padding(0, 0, 0, 8), s.Gap(6), s.BorderColor(pal.Border), s.BorderWidth(0, 0, 0, 1)).Children(func() {
					ui.Box().Style(s.Height(22), s.Align(s.Center), s.Justify(s.Center)).Children(func() {

						ui.Text(curT.Format("15:04")).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(pal.Text), s.NoWrap(true))
					})

					minChoices := []int{0, 5, 10, 15, 20, 25, 30, 35, 40, 45, 50, 55}
					if !slices.Contains(minChoices, curT.Minute()) {
						minChoices = append(minChoices, curT.Minute())
						slices.Sort(minChoices)
					}

					ui.Row().Style(s.Height(156), s.Gap(4), s.Align(s.Start)).Children(func() {
						// Hours 00..23
						ui.ScrollView().Key("cdp-hrs").TrackScroll(st.CalendarDetailHourScroll).
							Style(s.Width(0), s.Grow(1), s.Height(156), s.MaxHeight(156), s.Overflow(s.Clip)).Children(func() {
							ui.Column().Style(s.Gap(2)).Children(func() {
								for h := 0; h < 24; h++ {
									hr := h
									active := curT.Hour() == hr
									item := ui.Box().Key(fmt.Sprintf("cdph:%02d", hr)).Style(s.Height(22), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label(fmt.Sprintf("%02d", hr))
									ink := pal.Text
									if active {

										item.Style(s.Background(df.todayBg))
										ink = df.todayFg
									} else {
										item.Style(s.Hover(s.Background(pal.RowHover)))
									}
									item.Children(func() {

										ui.Textf("%02d", hr).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(ink), s.NoWrap(true))
									})
									item.OnClick(func() {
										nextT := time.Date(curT.Year(), curT.Month(), curT.Day(), hr, curT.Minute(), 0, 0, loc)
										*targetStr = formatDateTimeToken(nextT, true)
									})
								}
							})
						})

						// Minutes
						ui.ScrollView().Key("cdp-mins").TrackScroll(st.CalendarDetailMinScroll).
							Style(s.Width(0), s.Grow(1), s.Height(156), s.MaxHeight(156), s.Overflow(s.Clip)).Children(func() {
							ui.Column().Style(s.Gap(2)).Children(func() {
								for _, m := range minChoices {
									mn := m
									active := curT.Minute() == mn
									item := ui.Box().Key(fmt.Sprintf("cdpm:%02d", mn)).Style(s.Height(22), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label(fmt.Sprintf("%02d", mn))
									ink := pal.Text
									if active {

										item.Style(s.Background(df.todayBg))
										ink = df.todayFg
									} else {
										item.Style(s.Hover(s.Background(pal.RowHover)))
									}
									item.Children(func() {

										ui.Textf("%02d", mn).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(ink), s.NoWrap(true))
									})
									item.OnClick(func() {
										nextT := time.Date(curT.Year(), curT.Month(), curT.Day(), curT.Hour(), mn, 0, 0, loc)
										*targetStr = formatDateTimeToken(nextT, true)
									})
								}
							})
						})
					})
				})
			}
		})

		// Bottom-right Confirm pill button matching popup.png.
		ui.Row().Style(s.Justify(s.End)).Children(func() {

			okBtn := ui.Row().Key("cdp-ok").Style(s.Height(26), s.Padding(0, 14), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.Background(df.todayBg), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label(i18n.T("确定"))
			okBtn.Children(func() {

				ui.Text(i18n.T("确定")).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(df.todayFg), s.NoWrap(true))
			})

			okBtn.OnClick(func() {
				sVal := st.EditDateStart
				eVal := st.EditDateEnd
				if sT, _, okS := database.ParseDateString(sVal, loc); okS {
					if eT, _, okE := database.ParseDateString(eVal, loc); okE && eT.Before(sT) {
						eVal = sVal
						st.EditDateEnd = eVal
					}
				}
				if eVal == sVal && !st.EditDateIncludeTime {
					eVal = ""
				}
				commitTitle()
				st.setCellAndNotify(ev.rec.ID, dateProp.ID, database.DateRangeValue(sVal, eVal, st.EditDateIncludeTime), opts)
				st.CalendarDetailPickerOpen.Set(false)
			})
		})
	})
}
