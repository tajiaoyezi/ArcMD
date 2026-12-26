package dbview_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestToolbarUndoNotifiesAtRecordCreateAndDeleteBarrier(t *testing.T) {
	st := buildTestStore(t)
	state := dbview.NewState(st)
	var notes []string
	opts := dbview.Options{
		Now:      time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC),
		OnNotify: func(msg string) { notes = append(notes, msg) },
	}

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(ui.LightTheme())
		ui.Column().Key("host").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			dbview.View(state, opts)
		})
	}, 1100, 720)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// Edit a record date before creating a new record.
	if _, err := st.SetCell("产品路线图/plan.md", "prop_date", database.DateRangeValue("2026-11-23", "2026-11-30", false)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// Create a new record via the "+ 新建" button, then dismiss inline title edit.
	if err := tt.Click("+ 新建"); err != nil {
		t.Fatalf("click + 新建 failed: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()

	// Click toolbar Undo: earlier date edit must stay intact and user is notified.
	if err := tt.Click("撤销"); err != nil {
		t.Fatalf("click 撤销 failed: %v", err)
	}
	tt.Frame()
	if got := st.Record("产品路线图/plan.md").Props["prop_date"].Date.End; got != "2026-11-30" {
		t.Fatalf("earlier date edit was silently reverted: end=%q, want 2026-11-30", got)
	}
	if len(notes) == 0 || !strings.Contains(notes[len(notes)-1], "新建记录") {
		t.Fatalf("expected create-record undo notice, got %v", notes)
	}

	// Edit another cell, delete a record, then click Undo: earlier edit stays intact and user is notified.
	notes = nil
	if _, err := st.SetCell("产品路线图/plan.md", "prop_owner", database.TextValue("Alice Updated")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteRecord("产品路线图/design.md"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()

	if err := tt.Click("撤销"); err != nil {
		t.Fatalf("click 撤销 after delete failed: %v", err)
	}
	tt.Frame()
	if got := st.Record("产品路线图/plan.md").Props["prop_owner"].Text; got != "Alice Updated" {
		t.Fatalf("earlier owner edit was silently reverted after delete: got %q, want Alice Updated", got)
	}
	if len(notes) == 0 || !strings.Contains(notes[len(notes)-1], "最近删除") {
		t.Fatalf("expected delete-record undo notice, got %v", notes)
	}
}
