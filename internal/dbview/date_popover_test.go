package dbview_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/egoist/mygo/ui"
)

func openDatePopoverForNavigation(t *testing.T, tt *ui.Tester) {
	t.Helper()
	header, ok := tt.AccessNamed("日期")
	row, found := tt.AccessNamed("行选项: 计划开发")
	if !ok || !found {
		t.Fatalf("header=%v row=%v", ok, found)
	}
	tt.ClickAt(ui.Point{X: header.Bounds.X + header.Bounds.W/2, Y: row.Bounds.Y + row.Bounds.H/2})
	tt.Frame()
}

func TestTableDateBrowseMonthsWithoutWriting(t *testing.T) {
	st := buildTestStore(t)
	id := st.RecordByPath("产品路线图/plan.md").ID
	if _, err := st.SetCell(id, "prop_date", database.EmptyValue()); err != nil {
		t.Fatal(err)
	}
	state, tt, changed, _, _ := makeTester(t, st)
	openDatePopoverForNavigation(t, tt)
	rev := st.Revision()
	for _, step := range []struct{ button, day string }{
		{"Next month", "2026年12月23日"}, {"Previous month", "2026年11月23日"},
	} {
		if err := tt.Click(step.button); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if _, ok := tt.AccessNamed(step.day); !ok {
			t.Fatalf("expected calendar to show %s", step.day)
		}
		if st.Revision() != rev || len(*changed) != 0 || state.EditDateStart != "" {
			t.Fatalf("%s wrote %q", step.button, state.EditDateStart)
		}
	}
	if err := tt.Click("2026年11月23日"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !state.EditPopoverOpen.Peek() || len(*changed) != 1 || st.Record(id).Props["prop_date"].Date.Start != "2026-11-23" {
		t.Fatal("mouse selection should write today once and keep the calendar open")
	}
}

func TestTableDateKeyboardBrowse(t *testing.T) {
	for _, tc := range []struct {
		name   string
		key    ui.Key
		want   string
		writes int
	}{
		{"confirm", ui.KeyEnter, "2026-12-01", 1},
		{"space", ui.KeySpace, "2026-12-01", 1},
		{"cancel", ui.KeyEscape, "2026-11-23", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := buildTestStore(t)
			id := st.RecordByPath("产品路线图/plan.md").ID
			state, tt, changed, _, _ := makeTester(t, st)
			openDatePopoverForNavigation(t, tt)
			row, col := state.FocusRow, state.FocusCol
			if err := tt.Click("开始日期"); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyTab)
			rev := st.Revision()
			for _, key := range []ui.Key{ui.KeyRight, ui.KeyDown, ui.KeyPageDown, ui.KeyPageUp} {
				tt.Key(0, key)
				tt.Frame()
				if st.Revision() != rev || len(*changed) != 0 {
					t.Fatal("browsing committed a date")
				}
			}
			if dir := os.Getenv("ARCMD_SNAPSHOT"); dir != "" && tc.key == ui.KeyEnter {
				tt.Advance(250 * time.Millisecond)
				saveDBViewSnapshot(t, filepath.Join(dir, "date-browse.png"), tt)
			}
			tt.Key(0, tc.key)
			tt.Frame()
			tt.Frame()
			if got := st.Record(id).Props["prop_date"].Date.Start; got != tc.want || len(*changed) != tc.writes {
				t.Fatalf("date %s, changes %v", got, *changed)
			}
			if state.EditPopoverOpen.Peek() || !state.TableHandle.Focused() || state.FocusRow != row || state.FocusCol != col {
				t.Fatal("expected keyboard focus back on the original cell")
			}
			tt.Key(0, ui.KeyRight)
			if state.FocusCol != col+1 {
				t.Fatal("arrow did not navigate the table after closing")
			}
		})
	}
}

func TestTableDateBrowseRangeEnd(t *testing.T) {
	st := buildTestStore(t)
	id := st.RecordByPath("产品路线图/plan.md").ID
	initial := database.DateRangeValue("2026-11-23", "2026-11-26", false)
	if _, err := st.SetCell(id, "prop_date", initial); err != nil {
		t.Fatal(err)
	}
	state, tt, changed, _, _ := makeTester(t, st)
	openDatePopoverForNavigation(t, tt)
	if err := tt.Click("开始日期"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyTab) // End field.
	tt.Key(0, ui.KeyTab) // Calendar.
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	got := st.Record(id).Props["prop_date"].Date
	if got.Start != initial.Date.Start || got.End != "2026-11-27" || len(*changed) != 1 || !state.TableHandle.Focused() {
		t.Fatalf("expected only the range end to advance by one day, got %+v, changes %v", got, *changed)
	}
}

func TestTableEmptyDateClickToday(t *testing.T) {
	st := buildTestStore(t)
	id := st.RecordByPath("产品路线图/plan.md").ID
	if _, err := st.SetCell(id, "prop_date", database.EmptyValue()); err != nil {
		t.Fatal(err)
	}
	state, tt, changed, _, _ := makeTester(t, st)
	openDatePopoverForNavigation(t, tt)
	if !state.EditPopoverOpen.Peek() || state.EditDateStart != "" {
		t.Fatal("expected empty date popover")
	}
	// makeTester fixes today at November 23. Select it directly, then
	// exercise the previous workaround of going back a day and returning.
	for i, day := range []string{"23", "22", "23"} {
		if err := tt.Click("2026年11月" + day + "日"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if got := st.Record(id).Props["prop_date"].Date.Start; got != "2026-11-"+day {
			t.Fatalf("clicking day %s saved %q", day, got)
		}
		if len(*changed) != i+1 {
			t.Fatalf("expected one change per click, got %v", *changed)
		}
	}
	if dir := os.Getenv("ARCMD_SNAPSHOT"); dir != "" {
		tt.Advance(250 * time.Millisecond)
		saveDBViewSnapshot(t, filepath.Join(dir, "table-date-today.png"), tt)
	}
}

func TestTableReselectDatePreservesTimeRange(t *testing.T) {
	st := buildTestStore(t)
	id := st.RecordByPath("产品路线图/plan.md").ID
	want := database.DateRangeValue("2026-11-23T09:00", "2026-11-23T11:30", true)
	if _, err := st.SetCell(id, "prop_date", want); err != nil {
		t.Fatal(err)
	}
	_, tt, changed, _, _ := makeTester(t, st)
	openDatePopoverForNavigation(t, tt)
	if err := tt.Click("2026年11月23日"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := st.Record(id).Props["prop_date"].Date; got != want.Date || len(*changed) != 0 {
		t.Fatalf("reselecting the same day changed the range to %+v, notifications %v", got, *changed)
	}
}

func TestTableDateChooseFormerEndAfterDisablingRange(t *testing.T) {
	st := buildTestStore(t)
	id := st.RecordByPath("产品路线图/plan.md").ID
	initial := database.DateRangeValue("2026-11-23", "2026-11-26", false)
	if _, err := st.SetCell(id, "prop_date", initial); err != nil {
		t.Fatal(err)
	}
	state, tt, changed, _, _ := makeTester(t, st)
	openDatePopoverForNavigation(t, tt)
	if err := tt.Click("开始日期"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if !state.EditDateEditingEnd {
		t.Fatal("expected Tab to focus the end date")
	}
	clickRole(t, tt, ui.RoleSwitch, "结束日期")
	if state.EditDateEditingEnd || state.EditDateCursor.Format(time.DateOnly) != initial.Date.Start {
		t.Error("disabling the range should return the calendar to the start date")
	}
	if got := st.Record(id).Props["prop_date"].Date; got.Start != initial.Date.Start || got.End != "" || len(*changed) != 1 {
		t.Fatalf("disabling range saved %+v, changes %v", got, *changed)
	}
	if err := tt.Click("2026年11月26日"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := st.Record(id).Props["prop_date"].Date; got.Start != initial.Date.End || got.End != "" || len(*changed) != 2 {
		t.Fatalf("choosing former end saved %+v, changes %v", got, *changed)
	}
}

func TestTableDateConfirmTypedDraft(t *testing.T) {
	for _, tc := range []struct {
		name   string
		key    ui.Key
		want   string
		writes int
	}{
		{"clickAfterRefocus", 0, "2026-11-26", 1},
		{"enter", ui.KeyEnter, "2026-11-26", 1},
		{"space", ui.KeySpace, "2026-11-26", 1},
		{"cancel", ui.KeyEscape, "2026-11-23", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := buildTestStore(t)
			id := st.RecordByPath("产品路线图/plan.md").ID
			state, tt, changed, _, _ := makeTester(t, st)
			openDatePopoverForNavigation(t, tt)
			if err := tt.Click("开始日期"); err != nil {
				t.Fatal(err)
			}
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("2026-11-26")
			tt.Frame()
			tt.Key(0, ui.KeyTab)
			tt.Frame()
			if tc.key == 0 {
				tt.Key(ui.Shift, ui.KeyTab)
				tt.Frame()
			}
			if len(*changed) != 0 || st.Record(id).Props["prop_date"].Date.Start != "2026-11-23" {
				t.Fatal("typing or changing focus committed the draft")
			}
			if tc.key == 0 {
				// The first click saves the draft. Repeating it must be a no-op.
				for i := 0; i < 2; i++ {
					if err := tt.Click("2026年11月26日"); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
					if len(*changed) != 1 {
						t.Fatalf("click %d: changes %v", i+1, *changed)
					}
				}
			} else {
				tt.Key(0, tc.key)
				tt.Frame()
				tt.Frame()
			}
			if got := st.Record(id).Props["prop_date"].Date.Start; got != tc.want || len(*changed) != tc.writes {
				t.Fatalf("saved %q, changes %v", got, *changed)
			}
			if state.EditPopoverOpen.Peek() != (tc.key == 0) {
				t.Fatal("only a mouse choice should keep the popover open")
			}
		})
	}
}

func TestTableDateConfirmTypedRangeEnd(t *testing.T) {
	st := buildTestStore(t)
	id := st.RecordByPath("产品路线图/plan.md").ID
	initial := database.DateRangeValue("2026-11-23T09:00", "2026-11-26T11:30", true)
	if _, err := st.SetCell(id, "prop_date", initial); err != nil {
		t.Fatal(err)
	}
	_, tt, changed, _, _ := makeTester(t, st)
	openDatePopoverForNavigation(t, tt)
	if err := tt.Click("开始日期"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyTab)
	tt.Key(ui.Cmd, ui.KeyA)
	want := initial.Date
	want.End = "2026-12-02T14:30"
	tt.Type(want.End)
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if len(*changed) != 0 || st.Record(id).Props["prop_date"].Date != initial.Date {
		t.Fatal("previewing the typed end date changed the stored range")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := st.Record(id).Props["prop_date"].Date; got != want || len(*changed) != 1 {
		t.Fatalf("saved %+v, want %+v, changes %v", got, want, *changed)
	}
}
