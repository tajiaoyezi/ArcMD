package dbview_test

import (
	"slices"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/egoist/mygo/ui"
)

// What is chosen in a form shows in it at once, and the keyboard stays on what
// was pressed.
func TestFormShowsWhatIsChosen(t *testing.T) {
	st := buildTestStore(t)
	if err := st.AddView(database.ViewConfig{ID: "view_form", Name: "表单", Type: database.ViewForm, Form: &database.FormViewConfig{}}, true); err != nil {
		t.Fatal(err)
	}
	state, tt, _, _, _ := makeTesterWithOptions(t, st, nil)
	chosen := func(want ...string) {
		t.Helper()
		var got []string
		for _, e := range tt.AccessAll() {
			if e.Role == ui.RoleListItem && e.Selected {
				got = append(got, e.Name)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("the form shows %q as chosen, want %q", got, want)
		}
	}
	chosen()
	clickRole(t, tt, ui.RoleListItem, "进行中")
	chosen("进行中")
	clickRole(t, tt, ui.RoleListItem, "已完成")
	chosen("已完成")
	if err := tt.Focus("未开始"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	chosen("未开始")
	if e, ok := tt.AccessByRole(ui.RoleListItem, "未开始"); !ok || !e.Focused {
		t.Fatalf("the keyboard left the option: %+v", e)
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	chosen()
	if v, ok := state.FormDraft["prop_status"]; ok {
		t.Fatalf("the form still has %+v", v)
	}

	clickRole(t, tt, ui.RoleListItem, "重要")
	clickRole(t, tt, ui.RoleListItem, "灵感")
	if got := state.FormDraft["prop_tags"].List; !slices.Equal(got, []string{"重要", "灵感"}) {
		t.Fatalf("the form has the tags %q", got)
	}
	clickRole(t, tt, ui.RoleListItem, "重要")
	chosen("灵感")

	clickRole(t, tt, ui.RoleCheckBox, "完成")
	if e, ok := tt.AccessByRole(ui.RoleCheckBox, "完成"); !ok || !e.Checked || !state.FormDraft["prop_done"].Bool {
		t.Fatalf("the box is %+v, the form has %+v", e, state.FormDraft["prop_done"])
	}

	clickRole(t, tt, ui.RoleButton, "今天")
	date := func() string {
		t.Helper()
		e, ok := tt.AccessByRole(ui.RoleTextField, "日期")
		if !ok {
			t.Fatal("no field for the date")
		}
		return e.Value
	}
	if got := date(); got != "2026-11-23" {
		t.Fatalf("the date shows %q", got)
	}
	clickRole(t, tt, ui.RoleButton, "清空")
	chosen()
	if got := date(); got != "" {
		t.Fatalf("the date still shows %q", got)
	}
}
