package dbview_test

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestCalendarMonthWeekNavigationAndDragReschedule(t *testing.T) {
	st := buildTestStore(t)
	db := st.Database()
	calView := database.ViewConfig{
		ID:         "view_cal",
		Name:       "日历",
		Type:       database.ViewCalendar,
		OpenMode:   dbview.OpenSidePeek,
		Properties: slices.Clone(db.Views[0].Properties),
		Calendar: &database.CalendarViewConfig{
			DatePropID:   "prop_date",
			Mode:         "month",
			ShowWeekends: true,
			WeekStart:    1,
		},
	}
	if err := st.AddView(calView, true); err != nil {
		t.Fatal(err)
	}

	state, tt, changed, _, _ := makeTesterWithOptions(t, st, nil)

	if !tt.HasText("2026 年 11 月") {
		t.Fatalf("expected header 2026 年 11 月, texts=%v", tt.Texts())
	}
	for _, want := range []string{"周一", "周日", "计划开发", "界面设计", "质量验收"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in Calendar view, texts=%v", want, tt.Texts())
		}
	}

	// Drag 计划开发 (2026-11-23) to day "25" (2026-11-25).
	planBox, ok := tt.Find("计划开发")
	if !ok {
		t.Fatal("missing 计划开发 chip in Calendar")
	}
	day25Box, ok := tt.Find("25")
	if !ok {
		t.Fatal("missing day 25 label in Calendar")
	}
	dragBetween(tt, planBox.X+planBox.W/2, planBox.Y+planBox.H/2, day25Box.X+10, day25Box.Y+36)

	rec := st.RecordByPath("产品路线图/plan.md")
	if rec == nil || rec.Props["prop_date"].Date.Start != "2026-11-25" {
		t.Fatalf("expected plan.md rescheduled to 2026-11-25, got %+v", rec.Props["prop_date"])
	}
	if !slices.Contains(*changed, "产品路线图/plan.md") {
		t.Fatalf("expected OnChanged for plan.md, got %v", *changed)
	}

	// Undo with Cmd+Z restores 2026-11-23.
	state.Focus()
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	rec = st.RecordByPath("产品路线图/plan.md")
	if rec.Props["prop_date"].Date.Start != "2026-11-23" {
		t.Fatalf("expected Undo to restore 2026-11-23, got %+v", rec.Props["prop_date"])
	}

	// Switch to Week mode and test navigation Prev -> Today.
	if err := tt.Click("周"); err != nil {
		t.Fatalf("switch to Week mode failed: %v", err)
	}
	tt.Frame()
	if got := state.ActiveView().Calendar.Mode; got != "week" {
		t.Fatalf("Calendar.Mode = %q, want week", got)
	}
	if !tt.HasText("2026-11-23 – 11-29") {
		t.Fatalf("expected week header 2026-11-23 – 11-29, texts=%v", tt.Texts())
	}

	if err := tt.Click("下一周期"); err != nil {
		t.Fatalf("next week failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("2026-11-30 – 12-06") {
		t.Fatalf("expected next week header 2026-11-30 – 12-06, texts=%v", tt.Texts())
	}

	if err := tt.Click("今天"); err != nil {
		t.Fatalf("jump to today failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("2026-11-23 – 11-29") {
		t.Fatalf("expected jump back to today week 2026-11-23 – 11-29, texts=%v", tt.Texts())
	}
}

func TestCalendarUnscheduledDrawerAndDayCreate(t *testing.T) {
	st := buildTestStore(t)
	db := st.Database()
	qaRec := st.RecordByPath("产品路线图/qa.md")
	if _, err := st.SetCell(qaRec.ID, "prop_date", database.EmptyValue()); err != nil {
		t.Fatal(err)
	}
	calView := database.ViewConfig{
		ID:         "view_cal",
		Name:       "日历",
		Type:       database.ViewCalendar,
		OpenMode:   dbview.OpenSidePeek,
		Properties: slices.Clone(db.Views[0].Properties),
		Calendar: &database.CalendarViewConfig{
			DatePropID:   "prop_date",
			Mode:         "month",
			ShowWeekends: true,
			WeekStart:    1,
		},
	}
	if err := st.AddView(calView, true); err != nil {
		t.Fatal(err)
	}

	state, tt, _, created, _ := makeTesterWithOptions(t, st, nil)

	if err := tt.Click("未排期 (1)"); err != nil {
		t.Fatalf("open unscheduled drawer failed: %v", err)
	}
	tt.Frame()
	if !state.CalendarUnscheduledOpen.Peek() || !tt.HasText("质量验收") {
		t.Fatalf("expected unscheduled drawer showing 质量验收, open=%v texts=%v", state.CalendarUnscheduledOpen.Peek(), tt.Texts())
	}

	// Drag 质量验收 from Unscheduled drawer onto 2026-11-26 day cell.
	unBox, ok := tt.Find("质量验收")
	if !ok {
		t.Fatal("missing 质量验收 in unscheduled drawer")
	}
	day26Add, ok := tt.AccessNamed("在此日新建: 2026-11-26")
	if !ok {
		t.Fatal("missing 2026-11-26 cell")
	}
	dragBetween(tt, unBox.X+unBox.W/2, unBox.Y+unBox.H/2, day26Add.Bounds.X+30, day26Add.Bounds.Y+42)

	if got := st.Record(qaRec.ID).Props["prop_date"].Date.Start; got != "2026-11-26" {
		t.Fatalf("expected qa.md scheduled on 2026-11-26 after drawer drop, got %q", got)
	}
	if !tt.HasText("所有记录均已排期") {
		t.Fatalf("expected empty unscheduled drawer message, texts=%v", tt.Texts())
	}

	// Click "+" on day 2026-11-24 and verify date pre-fill + inline title entry.
	add24, ok := tt.AccessNamed("在此日新建: 2026-11-24")
	if !ok {
		t.Fatalf("missing add button for 2026-11-24, access=%v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: add24.Bounds.X + add24.Bounds.W/2, Y: add24.Bounds.Y + add24.Bounds.H/2})
	tt.Frame()
	if len(*created) != 1 || (*created)[0].Props["prop_date"].Date.Start != "2026-11-24" {
		t.Fatalf("expected created record with date 2026-11-24, got %#v", *created)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("评审会议")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if st.Record((*created)[0].ID).Title != "评审会议" {
		t.Fatalf("expected inline calendar title '评审会议', got %q", st.Record((*created)[0].ID).Title)
	}

	// Toggle "显示周末" off in Layout popover.
	if err := tt.Click("布局"); err != nil {
		t.Fatalf("open layout popover failed: %v", err)
	}
	tt.Frame()
	sw, ok := tt.AccessByRole(ui.RoleSwitch, "显示周末")
	if !ok {
		t.Fatalf("missing 显示周末 switch, access=%v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	tt.Frame()
	if state.ActiveView().Calendar.ShowWeekends {
		t.Fatal("expected ShowWeekends toggled to false")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.HasText("周六") || tt.HasText("周日") {
		t.Fatalf("did not expect 周六/周日 columns when ShowWeekends=false, texts=%v", tt.Texts())
	}
}

func TestTimelineRenderZoomTableToggleAndBarDragResize(t *testing.T) {
	st := buildTestStore(t)
	db := st.Database()
	planRec := st.RecordByPath("产品路线图/plan.md")
	if _, err := st.SetCell(planRec.ID, "prop_date", database.DateRangeValue("2026-11-20", "2026-11-24", false)); err != nil {
		t.Fatal(err)
	}

	tlView := database.ViewConfig{
		ID:         "view_tl",
		Name:       "时间轴",
		Type:       database.ViewTimeline,
		OpenMode:   dbview.OpenSidePeek,
		Properties: slices.Clone(db.Views[0].Properties),
		Timeline: &database.TimelineViewConfig{
			StartPropID: "prop_date",
			Zoom:        "week", // 32px per day
			ShowTable:   true,
		},
	}
	if err := st.AddView(tlView, true); err != nil {
		t.Fatal(err)
	}

	state, tt, _, _, _ := makeTesterWithOptions(t, st, nil)
	tt.Advance(20 * time.Millisecond)
	tt.Frame()

	for _, want := range []string{"名称", "计划开发", "界面设计", "质量验收"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in Timeline view, texts=%v", want, tt.Texts())
		}
	}

	// Switch Zoom to Month and back to Week.
	zoomBtn, ok := tt.AccessNamed("缩放粒度: 周")
	if !ok {
		t.Fatalf("missing zoom selector button, access=%v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: zoomBtn.Bounds.X + zoomBtn.Bounds.W/2, Y: zoomBtn.Bounds.Y + zoomBtn.Bounds.H/2})
	tt.Frame()
	if err := tt.Click("月"); err != nil {
		t.Fatalf("choose 月 zoom failed: %v", err)
	}
	tt.Frame()
	if got := state.ActiveView().Timeline.Zoom; got != "month" {
		t.Fatalf("Timeline.Zoom = %q, want month", got)
	}
	zoomBtn2, ok := tt.AccessNamed("缩放粒度: 月")
	if !ok {
		t.Fatal("missing zoom selector button for 月")
	}
	tt.ClickAt(ui.Point{X: zoomBtn2.Bounds.X + zoomBtn2.Bounds.W/2, Y: zoomBtn2.Bounds.Y + zoomBtn2.Bounds.H/2})
	tt.Frame()
	if err := tt.Click("周"); err != nil {
		t.Fatalf("choose 周 zoom failed: %v", err)
	}
	tt.Frame()

	// Locate 计划开发's Gantt bar (to the right of left table X > 260, using tlbody / bar label).
	var barInfo ui.AccessInfo
	foundBar := false
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleListItem && info.Name == "计划开发" && info.Bounds.X > 250 {
			barInfo = info
			foundBar = true
			break
		}
	}
	if !foundBar {
		t.Fatalf("could not find 计划开发 Gantt bar, access=%v", tt.AccessAll())
	}

	// Drag bar center right by +64px (+2 days at week zoom 32px/day).
	bx := barInfo.Bounds.X + barInfo.Bounds.W/2
	by := barInfo.Bounds.Y + barInfo.Bounds.H/2
	dragBetween(tt, bx, by, bx+64, by)

	d := st.Record(planRec.ID).Props["prop_date"].Date
	if d.Start != "2026-11-22" || d.End != "2026-11-26" {
		t.Fatalf("expected bar move +2d to 2026-11-22..2026-11-26, got %+v", d)
	}

	// Undo with Cmd+Z restores both start & end atomically.
	state.Focus()
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	d = st.Record(planRec.ID).Props["prop_date"].Date
	if d.Start != "2026-11-20" || d.End != "2026-11-24" {
		t.Fatalf("expected Undo to restore 2026-11-20..2026-11-24, got %+v", d)
	}

	// Resize right grip by +96px (+3 days) -> 2026-11-20..2026-11-27.
	gripR, ok := tt.AccessNamed("调整结束日期: 计划开发")
	if !ok {
		t.Fatalf("missing right resize grip, access=%v", tt.AccessAll())
	}
	gx := gripR.Bounds.X + gripR.Bounds.W/2
	gy := gripR.Bounds.Y + gripR.Bounds.H/2
	dragBetween(tt, gx, gy, gx+96, gy)

	d = st.Record(planRec.ID).Props["prop_date"].Date
	if d.Start != "2026-11-20" || d.End != "2026-11-27" {
		t.Fatalf("expected right-edge resize +3d to 2026-11-20..2026-11-27, got %+v", d)
	}

	// Toggle "显示表格" off and verify left header hides cleanly.
	if err := tt.Click("显示表格"); err != nil {
		t.Fatalf("toggle 显示表格 failed: %v", err)
	}
	tt.Frame()
	if state.ActiveView().Timeline.ShowTable || tt.HasText("名称") {
		t.Fatalf("expected ShowTable=false hiding left 名称 column, show=%v texts=%v",
			state.ActiveView().Timeline.ShowTable, tt.Texts())
	}
}

func TestDayflowCalendarModesSidebarAndDetailPopup(t *testing.T) {
	st := buildTestStore(t)
	db := st.Database()
	planRec := st.RecordByPath("产品路线图/plan.md")
	designRec := st.RecordByPath("产品路线图/design.md")
	if _, err := st.SetCell(planRec.ID, "prop_date", database.DateRangeValue("2026-11-23T09:00", "2026-11-23T11:30", true)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetCell(designRec.ID, "prop_date", database.DateRangeValue("2026-11-24", "2026-11-27", false)); err != nil {
		t.Fatal(err)
	}

	calView := dbview.NewViewConfig(database.ViewCalendar, "日历", db)
	if err := st.AddView(calView, true); err != nil {
		t.Fatal(err)
	}

	state, tt, _, _, opened := makeTesterWithOptions(t, st, nil)
	tt.Frame()

	// 1. Default newly created Calendar enables DayFlow sidebar with categories and MiniCalendar.
	if !tt.HasText("状态") || !tt.HasText("计划开发") || !tt.HasText("界面设计") {
		t.Fatalf("expected DayFlow sidebar and events in Month view, texts=%v", tt.Texts())
	}

	// Uncheck "进行中" category checkbox to filter out 计划开发, then restore it.
	catChk, ok := tt.AccessByRole(ui.RoleCheckBox, "进行中")
	if !ok {
		t.Fatalf("missing category checkbox 进行中, access=%v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: catChk.Bounds.X + catChk.Bounds.W/2, Y: catChk.Bounds.Y + catChk.Bounds.H/2})
	tt.Frame()
	if tt.HasText("计划开发") {
		t.Fatalf("expected 计划开发 hidden after unchecking category, texts=%v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: catChk.Bounds.X + catChk.Bounds.W/2, Y: catChk.Bounds.Y + catChk.Bounds.H/2})
	tt.Frame()
	if !tt.HasText("计划开发") {
		t.Fatalf("expected 计划开发 restored after re-checking category, texts=%v", tt.Texts())
	}

	// 2. Click MiniCalendar date "2026-11-28" and verify CalendarCursor jumps cleanly.
	mini28, ok := tt.AccessNamed("mini-day:2026-11-28")
	if !ok {
		t.Fatalf("missing MiniCalendar day 2026-11-28, access=%v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: mini28.Bounds.X + mini28.Bounds.W/2, Y: mini28.Bounds.Y + mini28.Bounds.H/2})
	tt.Frame()
	if got := state.CalendarCursor.Peek().Format("2006-01-02"); got != "2026-11-28" {
		t.Fatalf("CalendarCursor = %s, want 2026-11-28", got)
	}
	if err := tt.Click("今天"); err != nil {
		t.Fatalf("click 今天 failed: %v", err)
	}
	tt.Frame()

	// 3. Switch across all 5 DayFlow modes: 日 -> 周 -> 年 (fixed-week & year-canvas) -> 日程 -> 月.
	for _, tab := range []string{"日", "周", "年"} {
		if err := tt.Click(tab); err != nil {
			t.Fatalf("switch to %s failed: %v", tab, err)
		}
		tt.Frame()
	}
	if state.ActiveView().Calendar.Mode != "year" || !tt.HasText("按月对齐") || !tt.HasText("连续画布") {
		t.Fatalf("expected year mode controls, mode=%q texts=%v", state.ActiveView().Calendar.Mode, tt.Texts())
	}
	if err := tt.Click("连续画布"); err != nil {
		t.Fatalf("switch to year-canvas failed: %v", err)
	}
	tt.Frame()
	if state.ActiveView().Calendar.YearMode != "year-canvas" {
		t.Fatalf("YearMode = %q, want year-canvas", state.ActiveView().Calendar.YearMode)
	}
	if err := tt.Click("日程"); err != nil {
		t.Fatalf("switch to agenda failed: %v", err)
	}
	tt.Frame()
	if state.ActiveView().Calendar.Mode != "agenda" || !tt.HasText("计划开发") {
		t.Fatalf("expected agenda mode with 计划开发, mode=%q texts=%v", state.ActiveView().Calendar.Mode, tt.Texts())
	}
	if err := tt.Click("月"); err != nil {
		t.Fatalf("switch back to month failed: %v", err)
	}
	tt.Frame()

	// 4. Single-click event opens DayFlow Detail Popover; edit date & open full record detail.
	evChip, ok := tt.AccessNamed("计划开发")
	if !ok {
		t.Fatalf("missing 计划开发 event chip in Month view, access=%v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: evChip.Bounds.X + evChip.Bounds.W/2, Y: evChip.Bounds.Y + evChip.Bounds.H/2})
	tt.Frame()
	if !state.CalendarDetailOpen.Peek() || !tt.HasText("事件标题") || !tt.HasText("时间范围") || !tt.HasText("打开详情页") {
		t.Fatalf("expected DayFlow detail popup open, open=%v texts=%v", state.CalendarDetailOpen.Peek(), tt.Texts())
	}

	if err := tt.Click("开始时间"); err != nil {
		t.Fatalf("open inline DateTime picker failed: %v", err)
	}
	tt.Frame()
	if !state.CalendarDetailPickerOpen.Peek() {
		t.Fatal("expected CalendarDetailPickerOpen true")
	}
	pick25, ok := tt.AccessNamed("cdp-day:2026-11-25")
	if !ok {
		t.Fatalf("missing picker day cdp-day:2026-11-25, access=%v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: pick25.Bounds.X + pick25.Bounds.W/2, Y: pick25.Bounds.Y + pick25.Bounds.H/2})
	tt.Frame()
	if err := tt.Click("确定"); err != nil {
		t.Fatalf("confirm inline picker failed: %v", err)
	}
	tt.Frame()
	if got := st.Record(planRec.ID).Props["prop_date"].Date.Start; got != "2026-11-25T09:00" {
		t.Fatalf("expected Start updated to 2026-11-25T09:00, got %q", got)
	}

	if err := tt.Click("打开详情页"); err != nil {
		t.Fatalf("click 打开详情页 failed: %v", err)
	}
	tt.Frame()
	if state.CalendarDetailOpen.Peek() || len(*opened) != 1 || (*opened)[0] != "side:计划开发" {
		t.Fatalf("expected detail popup closed and OnOpenRecord side:计划开发, open=%v opened=%v",
			state.CalendarDetailOpen.Peek(), *opened)
	}
}

func TestCalendarDayCurrentTimeIndicatorTicks(t *testing.T) {
	st := buildTestStore(t)
	db := st.Database()
	calView := database.ViewConfig{
		ID:         "view_cal_tick",
		Name:       "日历",
		Type:       database.ViewCalendar,
		OpenMode:   dbview.OpenSidePeek,
		Properties: slices.Clone(db.Views[0].Properties),
		Calendar: &database.CalendarViewConfig{
			DatePropID:   "prop_date",
			Mode:         "day",
			ShowWeekends: true,
			WeekStart:    1,
		},
	}
	if err := st.AddView(calView, true); err != nil {
		t.Fatal(err)
	}

	clock := time.Date(2026, 12, 24, 16, 55, 20, 0, time.UTC)
	state := dbview.NewState(st)
	opts := dbview.Options{
		Now:   clock,
		NowFn: func() time.Time { return clock },
	}
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(ui.LightTheme())
		ui.Column().Key("host").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			dbview.View(state, opts)
		})
	}, 900, 760)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	// Scroll to the 16:55 area so the live current-time badge is visible in the viewport.
	state.CalendarTimeScroll.ScrollTo(0, 15*54)
	tt.Frame()
	tt.Frame()

	badgeStart, ok := tt.Find("16:55")
	if !ok {
		t.Fatalf("expected initial live time badge 16:55, texts=%v", tt.Texts())
	}

	advance := func(d time.Duration) {
		clock = clock.Add(d)
		tt.Advance(d)
		tt.Frame()
	}

	// Cross the next minute boundary (16:55:20 -> 16:56:00).
	advance(40 * time.Second)
	if !tt.HasText("16:56") || tt.HasText("16:55") {
		t.Fatalf("expected time badge to advance to 16:56, texts=%v", tt.Texts())
	}

	// Advance 4 more minutes (16:56:00 -> 17:00:00).
	for i := 0; i < 4; i++ {
		advance(time.Minute)
	}
	badgeEnd, ok := tt.Find("17:00")
	if !ok {
		t.Fatalf("expected time badge to advance to 17:00, texts=%v", tt.Texts())
	}
	dy := badgeEnd.Y - badgeStart.Y
	if dy < 3.5 || dy > 5.5 {
		t.Fatalf("expected current-time badge to move down by ~4.5px over 5 minutes, got dy=%.2f (startY=%.2f endY=%.2f)",
			dy, badgeStart.Y, badgeEnd.Y)
	}
}

func TestCalendarHeaderWrapsCleanlyAtNarrowWidth(t *testing.T) {
	rectsOverlap := func(a, b ui.Rect) bool {
		return a.X < b.X+b.W-0.5 && b.X < a.X+a.W-0.5 && a.Y < b.Y+b.H-0.5 && b.Y < a.Y+a.H-0.5
	}

	var fullTitleW float32
	for _, tc := range []struct {
		name        string
		width       float32
		showSidebar bool
		singleRow   bool
	}{
		{name: "wide_single_row", width: 1000, showSidebar: false, singleRow: true},
		{name: "narrow_sidebar_closed_560", width: 560, showSidebar: false, singleRow: false},
		{name: "narrow_with_sidebar", width: 580, showSidebar: true, singleRow: false},
		{name: "narrow_no_sidebar", width: 420, showSidebar: false, singleRow: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := buildTestStore(t)
			db := st.Database()
			showSB := tc.showSidebar
			calView := database.ViewConfig{
				ID:         "view_cal_hdr",
				Name:       "日历",
				Type:       database.ViewCalendar,
				OpenMode:   dbview.OpenSidePeek,
				Properties: slices.Clone(db.Views[0].Properties),
				Calendar: &database.CalendarViewConfig{
					DatePropID:   "prop_date",
					Mode:         "day",
					ShowWeekends: true,
					WeekStart:    1,
					ShowSidebar:  &showSB,
				},
			}
			if err := st.AddView(calView, true); err != nil {
				t.Fatal(err)
			}

			now := time.Date(2026, 12, 24, 16, 55, 0, 0, time.UTC)
			state := dbview.NewState(st)
			opts := dbview.Options{Now: now}
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(ui.LightTheme())
				ui.Column().Key("host").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					dbview.View(state, opts)
				})
			}, tc.width, 640)
			tt.SetLocale("zh-Hans")
			tt.Frame()
			tt.Frame()

			if dir := os.Getenv("ARCMD_SNAPSHOT"); dir != "" {
				if f, err := os.Create(filepath.Join(dir, "cal-hdr-"+tc.name+".png")); err == nil {
					_ = png.Encode(f, tt.Image())
					_ = f.Close()
				}
			}

			titleBox, ok := tt.Find("2026 年 12 月 24 日")
			if !ok || titleBox.W < 40 {
				t.Fatalf("expected readable calendar title, ok=%v box=%+v texts=%v", ok, titleBox, tt.Texts())
			}
			if tc.singleRow {
				fullTitleW = titleBox.W
			} else if fullTitleW > 0 && titleBox.W < fullTitleW-0.5 {
				t.Fatalf("calendar title truncated at width=%.0f: got W=%.1f, want full W=%.1f",
					tc.width, titleBox.W, fullTitleW)
			}

			labels := []string{"日", "周", "月", "年", "日程", "今天", "未排期 (0)"}
			boxes := make([]ui.Rect, 0, len(labels)+1)
			names := make([]string, 0, len(labels)+1)
			boxes = append(boxes, titleBox)
			names = append(names, "title")
			for _, lbl := range labels {
				acc, ok := tt.AccessNamed(lbl)
				if !ok {
					t.Fatalf("missing calendar header control %q, access=%v", lbl, tt.AccessAll())
				}
				if acc.Bounds.W <= 0 || acc.Bounds.H <= 0 {
					t.Fatalf("control %q has empty bounds %+v", lbl, acc.Bounds)
				}
				boxes = append(boxes, acc.Bounds)
				names = append(names, lbl)
			}

			for i := 0; i < len(boxes); i++ {
				for j := i + 1; j < len(boxes); j++ {
					if rectsOverlap(boxes[i], boxes[j]) {
						t.Fatalf("calendar header controls %q (%+v) and %q (%+v) overlap at width=%.0f",
							names[i], boxes[i], names[j], boxes[j], tc.width)
					}
				}
			}

			if tc.singleRow {
				baseCenterY := boxes[0].Y + boxes[0].H/2
				for i := 1; i < len(boxes); i++ {
					cy := boxes[i].Y + boxes[i].H/2
					if diff := cy - baseCenterY; diff < -4 || diff > 4 {
						t.Fatalf("expected wide header on a single row, %q centerY=%.1f vs title centerY=%.1f",
							names[i], cy, baseCenterY)
					}
				}
			}
		})
	}

	// Sweep all critical narrow-to-medium widths across all modes with multi-part titles
	// to verify no intermediate width ever truncates the title or overlaps header controls.
	for _, mc := range []struct {
		mode  string
		title string
	}{
		{mode: "day", title: "2026 年 12 月 24 日"},
		{mode: "week", title: "2026-12-21 – 12-27"},
		{mode: "agenda", title: "2026 年 12 月 · 日程"},
		{mode: "month", title: "2026 年 12 月"},
		{mode: "year", title: "2026 年"},
	} {
		t.Run("sweep_"+mc.mode, func(t *testing.T) {
			st := buildTestStore(t)
			db := st.Database()
			showSB := false
			calView := database.ViewConfig{
				ID:         "view_cal_sweep_" + mc.mode,
				Name:       "日历",
				Type:       database.ViewCalendar,
				OpenMode:   dbview.OpenSidePeek,
				Properties: slices.Clone(db.Views[0].Properties),
				Calendar: &database.CalendarViewConfig{
					DatePropID:   "prop_date",
					Mode:         mc.mode,
					ShowWeekends: true,
					WeekStart:    1,
					ShowSidebar:  &showSB,
				},
			}
			if err := st.AddView(calView, true); err != nil {
				t.Fatal(err)
			}

			now := time.Date(2026, 12, 24, 16, 55, 0, 0, time.UTC)
			state := dbview.NewState(st)
			opts := dbview.Options{Now: now}
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(ui.LightTheme())
				ui.Column().Key("host").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					dbview.View(state, opts)
				})
			}, 1000, 640)
			tt.SetLocale("zh-Hans")
			tt.Frame()
			tt.Frame()

			wideTitle, ok := tt.Find(mc.title)
			if !ok || wideTitle.W < 30 {
				t.Fatalf("missing wide title %q, ok=%v box=%+v", mc.title, ok, wideTitle)
			}

			labels := []string{"日", "周", "月", "年", "日程", "今天", "未排期 (0)"}
			if mc.mode == "year" {
				labels = append(labels, "按月对齐", "连续画布")
			}

			for w := float32(340); w <= 760; w += 20 {
				tt.Resize(w, 640)
				tt.Frame()
				tt.Frame()

				tb, ok := tt.Find(mc.title)
				if !ok {
					t.Fatalf("mode=%s w=%.0f: missing title %q", mc.mode, w, mc.title)
				}
				if tb.W < wideTitle.W-0.5 {
					t.Fatalf("mode=%s w=%.0f: title %q truncated (got W=%.1f, want %.1f)",
						mc.mode, w, mc.title, tb.W, wideTitle.W)
				}

				boxes := []ui.Rect{tb}
				names := []string{"title"}
				for _, lbl := range labels {
					acc, ok := tt.AccessNamed(lbl)
					if !ok {
						t.Fatalf("mode=%s w=%.0f: missing %q", mc.mode, w, lbl)
					}
					boxes = append(boxes, acc.Bounds)
					names = append(names, lbl)
				}
				for i := 0; i < len(boxes); i++ {
					for j := i + 1; j < len(boxes); j++ {
						if rectsOverlap(boxes[i], boxes[j]) {
							t.Fatalf("mode=%s w=%.0f: %q (%+v) overlaps %q (%+v)",
								mc.mode, w, names[i], boxes[i], names[j], boxes[j])
						}
					}
				}
			}
		})
	}
}
