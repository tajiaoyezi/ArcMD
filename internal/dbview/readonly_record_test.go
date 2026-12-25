package dbview_test

import (
	"slices"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/egoist/mygo/ui"
)

// locks is a guard for the records at its paths.
type locks struct {
	paths map[string]bool
	told  []string
}

func (l *locks) RecordReadOnly(path string) bool { return l.paths[path] }

func (l *locks) TellReadOnly(records []*database.Record) {
	for _, rec := range records {
		l.told = append(l.told, rec.Title)
	}
}

// lockedView shows view of the test database, whose record 质量验收 is locked.
func lockedView(t *testing.T, view database.ViewConfig) (*database.Store, *ui.Tester, *locks) {
	t.Helper()
	st := buildTestStore(t)
	if _, err := st.SetCell("产品路线图/plan.md", "prop_status", database.TextValue("未开始")); err != nil {
		t.Fatal(err)
	}
	view.Properties = slices.Clone(st.Database().Views[0].Properties)
	if err := st.AddView(view, true); err != nil {
		t.Fatal(err)
	}
	l := &locks{paths: map[string]bool{"产品路线图/qa.md": true}}
	st.SetRecordGuard(l)
	_, tt, _, _, _ := makeTesterWithOptions(t, st, nil)
	for range 60 {
		tt.Advance(20 * time.Millisecond)
	}
	return st, tt, l
}

// drag drops what shows as from at a distance.
func drag(t *testing.T, tt *ui.Tester, from string, dx, dy float32) {
	t.Helper()
	at, ok := tt.Find(from)
	if !ok {
		t.Fatalf("no %s in %v", from, tt.Texts())
	}
	c := at.Center()
	dragBetween(tt, c.X, c.Y, c.X+dx, c.Y+dy)
	for range 60 {
		tt.Advance(20 * time.Millisecond)
	}
}

func distance(t *testing.T, tt *ui.Tester, from, to string) (dx, dy float32) {
	t.Helper()
	a, ok := tt.Find(from)
	b, there := tt.Find(to)
	if !ok || !there {
		t.Fatalf("no %s or %s in %v", from, to, tt.Texts())
	}
	return b.Center().X - a.Center().X, b.Center().Y - a.Center().Y
}

func TestLockedCardStaysInItsColumn(t *testing.T) {
	st, tt, l := lockedView(t, dbview.NewViewConfig(database.ViewBoard, "看板", buildTestStore(t).Database()))
	locked := func() string { return st.RecordByPath("产品路线图/qa.md").Props["prop_status"].Text }
	was, _ := tt.Find("质量验收")

	dx, dy := distance(t, tt, "质量验收", "界面设计")
	drag(t, tt, "质量验收", dx, dy)
	if locked() != "未开始" || !slices.Equal(l.told, []string{"质量验收"}) {
		t.Fatalf("the card is %s, told %q", locked(), l.told)
	}
	if now, ok := tt.Find("质量验收"); !ok || now.X != was.X || now.Y != was.Y {
		t.Errorf("the card is at %v, was at %v", now, was)
	}
	l.told = nil
	if err := tt.Focus("质量验收"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Alt, ui.KeyRight)
	tt.Frame()
	if locked() != "未开始" || !slices.Equal(l.told, []string{"质量验收"}) {
		t.Fatalf("the card is %s, told %q", locked(), l.told)
	}
	l.told = nil

	// Its place among the cards of its column is not in its document.
	_, dy = distance(t, tt, "质量验收", "计划开发")
	drag(t, tt, "质量验收", 0, dy*1.4)
	if _, now := distance(t, tt, "质量验收", "计划开发"); now*dy >= 0 {
		t.Errorf("the card did not change places: %v, was %v", now, dy)
	}
	if locked() != "未开始" || len(l.told) > 0 {
		t.Fatalf("the card is %s, told %q", locked(), l.told)
	}

	menu, ok := tt.AccessNamed("列菜单: 未开始")
	if !ok {
		t.Fatal("no menu of the column")
	}
	tt.ClickAt(menu.Bounds.Center())
	tt.Frame()
	if err := tt.Click("重命名列"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("待办")
	tt.Key(0, ui.KeyEnter)
	for range 60 {
		tt.Advance(20 * time.Millisecond)
	}
	if got := st.RecordByPath("产品路线图/plan.md").Props["prop_status"].Text; got != "待办" {
		t.Errorf("the other card is %s", got)
	}
	if locked() != "未开始" || !slices.Equal(l.told, []string{"质量验收"}) {
		t.Errorf("the card is %s, told %q", locked(), l.told)
	}
	if !tt.HasText("质量验收") {
		t.Errorf("the card is not shown in %v", tt.Texts())
	}
}

func TestLockedEventKeepsItsDate(t *testing.T) {
	calendar := database.ViewConfig{ID: "cal", Name: "日历", Type: database.ViewCalendar, Calendar: &database.CalendarViewConfig{DatePropID: "prop_date", Mode: "month", ShowWeekends: true, WeekStart: 1}}
	timeline := database.ViewConfig{ID: "tl", Name: "时间轴", Type: database.ViewTimeline, Timeline: &database.TimelineViewConfig{StartPropID: "prop_date", Zoom: "week"}}
	for _, view := range []database.ViewConfig{calendar, timeline} {
		t.Run(view.Name, func(t *testing.T) {
			st, tt, l := lockedView(t, view)
			bar := func(name string) ui.Rect {
				t.Helper()
				for _, el := range tt.AccessAll() {
					if el.Name == name && !el.Offscreen {
						return el.Bounds
					}
				}
				t.Fatalf("no %s in %v", name, tt.Texts())
				return ui.Rect{}
			}
			want := func(path, date string, told ...string) {
				t.Helper()
				if got := st.RecordByPath(path).Props["prop_date"].Date; got.Start != date || got.End != "" {
					t.Errorf("%s is on %+v, want %s", path, got, date)
				}
				if !slices.Equal(l.told, told) {
					t.Errorf("told %q, want %q", l.told, told)
				}
				l.told = nil
			}
			dx := float32(64) // two days of the timeline
			if view.Type == database.ViewCalendar {
				dx, _ = distance(t, tt, "周一", "周三")
			}
			was := bar("质量验收")
			drag(t, tt, "质量验收", -dx, 0)
			want("产品路线图/qa.md", "2026-11-28", "质量验收")
			if now := bar("质量验收"); now != was {
				t.Errorf("the event is at %v, was at %v", now, was)
			}
			drag(t, tt, "界面设计", -dx, 0)
			want("产品路线图/design.md", "2026-11-18")
			if view.Type != database.ViewTimeline {
				return
			}
			grip := bar("调整结束日期: 质量验收").Center()
			dragBetween(tt, grip.X, grip.Y, grip.X+dx, grip.Y)
			want("产品路线图/qa.md", "2026-11-28", "质量验收")
		})
	}
}
