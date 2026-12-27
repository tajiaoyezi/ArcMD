package dbview_test

import (
	"slices"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/egoist/mygo/ui"
)

// What the button at the top right makes in a calendar has a date, so that it
// is there to see: today, or the first day shown when today is not.
func TestNewRecordShowsInTheCalendar(t *testing.T) {
	day := func(text string) time.Time {
		d, err := time.Parse("2006-01-02", text)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for name, c := range map[string]struct{ mode, prop, at, want string }{
		"the month of today":    {"month", "prop_date", "2026-11-05", "2026-11-23"},
		"another month":         {"month", "prop_date", "2026-12-10", "2026-12-01"},
		"no mode chosen":        {"", "prop_date", "2027-01-31", "2027-01-01"},
		"the week of today":     {"week", "prop_date", "2026-11-27", "2026-11-23"},
		"another week of it":    {"week", "prop_date", "2026-11-12", "2026-11-09"},
		"another day":           {"day", "prop_date", "2026-11-12", "2026-11-12"},
		"a date nobody can set": {"month", database.PropBindCreatedTime, "2026-12-10", ""},
	} {
		t.Run(name, func(t *testing.T) {
			st := buildTestStore(t)
			if err := st.AddView(database.ViewConfig{
				ID: "view_cal", Name: "日历", Type: database.ViewCalendar,
				Properties: slices.Clone(st.Database().Views[0].Properties),
				Calendar:   &database.CalendarViewConfig{DatePropID: c.prop, Mode: c.mode, ShowWeekends: true, WeekStart: 1},
			}, true); err != nil {
				t.Fatal(err)
			}
			state, tt, _, created, _ := makeTesterWithOptions(t, st, nil)
			state.CalendarCursor.Set(day(c.at))
			tt.Frame()
			if err := tt.Click("+ 新建"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if len(*created) != 1 {
				t.Fatalf("made %d records", len(*created))
			}
			if got := (*created)[0].Props["prop_date"].Date.Start; got != c.want {
				t.Fatalf("the new record is on %q, want %q", got, c.want)
			}
			if c.want == "" {
				return
			}
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("评审会议")
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if !tt.HasText("评审会议") {
				t.Fatalf("it does not show in %q", tt.Texts())
			}
		})
	}

	// The other views leave the date to the user.
	_, tt, _, created, _ := makeTesterWithOptions(t, buildTestStore(t), nil)
	if err := tt.Click("+ 新建"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(*created) != 1 || !(*created)[0].Props["prop_date"].IsEmpty() {
		t.Fatalf("a table made %+v", *created)
	}
}
