package dbview_test

import (
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/egoist/mygo/ui"
)

func openColorRulesPopover(t *testing.T, tt *ui.Tester) {
	t.Helper()
	btn, ok := tt.AccessByRole(ui.RoleButton, "条件着色")
	if !ok {
		t.Fatalf("missing button '条件着色', access=%v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
	tt.Frame()
	if !tt.HasText("条件着色规则") {
		t.Fatalf("expected color rules popover open, texts=%v", tt.Texts())
	}
}

func clickColorRuleValueField(t *testing.T, tt *ui.Tester, ruleID string) {
	t.Helper()
	label := "条件匹配值: " + ruleID
	field, ok := tt.AccessByRole(ui.RoleTextField, label)
	if !ok {
		t.Fatalf("missing color rule value TextField %q, access=%v", label, tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: field.Bounds.X + field.Bounds.W/2, Y: field.Bounds.Y + field.Bounds.H/2})
	tt.Frame()
}

func TestColorRuleValueInputTextColumnKeepsFocusAndLiveColors(t *testing.T) {
	st := buildFilterInputTestStore(t)
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	vc := st.Database().Views[0].Clone()
	vc.Colors = []database.ColorRule{{
		ID:    "cr_note",
		Color: "green",
		Filter: database.FilterGroup{
			Conjunction: "and",
			Rules: []database.FilterRule{{
				ID:         "r_note",
				PropertyID: "prop_note",
				Op:         database.OpContains,
			}},
		},
	}}
	if err := st.UpdateView(vc); err != nil {
		t.Fatal(err)
	}

	state, tt, _, _, _ := makeTester(t, st)
	openColorRulesPopover(t, tt)
	clickColorRuleValueField(t, tt, "cr_note")

	client := tt.TextInputState().Client
	if client == nil {
		t.Fatal("expected active TextInputClient after clicking color rule value input")
	}

	tt.Type("1")
	tt.Frame()
	tt.Frame()
	if got := tt.TextInputState().Client; got == nil || got != client {
		t.Fatalf("color rule value input lost focus/client after typing %q (got=%v want=%v)", "1", got, client)
	}
	resAfter1 := st.Query("", database.QueryOptions{Now: now})
	if resAfter1.RowColors["筛选测试/a.md"] != "green" || resAfter1.RowColors["筛选测试/b.md"] != "green" {
		t.Fatalf("expected both a.md and b.md green after typing '1', got RowColors=%v", resAfter1.RowColors)
	}

	for _, ch := range []string{"0", "0"} {
		tt.Type(ch)
		tt.Frame()
		tt.Frame()
		if got := tt.TextInputState().Client; got == nil || got != client {
			t.Fatalf("color rule value input lost focus/client after typing %q (got=%v want=%v)", ch, got, client)
		}
	}

	v := state.ActiveView()
	if v == nil || len(v.Colors) != 1 || len(v.Colors[0].Filter.Rules) != 1 {
		t.Fatalf("unexpected view colors: %#v", v)
	}
	if got := v.Colors[0].Filter.Rules[0].Value.Text; got != "100" {
		t.Fatalf("saved color rule value = %q, want %q", got, "100")
	}
	field, ok := tt.AccessByRole(ui.RoleTextField, "条件匹配值: cr_note")
	if !ok || field.Value != "100" {
		t.Fatalf("color rule input value = %q (ok=%v), want %q", field.Value, ok, "100")
	}

	// Verify live table row coloring now highlights only b.md ("界面设计", note="编号100"),
	// and verify the painted row background pixels actually differ from untinted row a.md.
	resAfter100 := st.Query("", database.QueryOptions{Now: now})
	if resAfter100.RowColors["筛选测试/b.md"] != "green" || resAfter100.RowColors["筛选测试/a.md"] != "" || resAfter100.RowColors["筛选测试/c.md"] != "" {
		t.Fatalf("expected only b.md green after typing '100', got RowColors=%v", resAfter100.RowColors)
	}
	rowA, okA := tt.Find("计划开发")
	rowB, okB := tt.Find("界面设计")
	if !okA || !okB {
		t.Fatalf("expected rows 计划开发 and 界面设计 visible, okA=%v okB=%v", okA, okB)
	}
	shot := tt.Image()
	pxA := shot.RGBAAt(int(rowA.X+rowA.W+60), int(rowA.Y+rowA.H/2))
	pxB := shot.RGBAAt(int(rowB.X+rowB.W+60), int(rowB.Y+rowB.H/2))
	if pxA == pxB {
		t.Fatalf("expected painted row B background tinted differently from untinted row A, both=%+v", pxA)
	}
}

func TestColorRuleValueInputFormulaColumnAndUndoRedo(t *testing.T) {
	st := buildFilterInputTestStore(t)
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	vc := st.Database().Views[0].Clone()
	vc.Colors = []database.ColorRule{{
		ID:    "cr_sub",
		Color: "red",
		Filter: database.FilterGroup{
			Conjunction: "and",
			Rules: []database.FilterRule{{
				ID:         "r_sub",
				PropertyID: "prop_subtotal",
				Op:         database.OpGT,
			}},
		},
	}}
	if err := st.UpdateView(vc); err != nil {
		t.Fatal(err)
	}

	state, tt, _, _, _ := makeTester(t, st)
	openColorRulesPopover(t, tt)
	clickColorRuleValueField(t, tt, "cr_sub")

	client := tt.TextInputState().Client
	if client == nil {
		t.Fatal("expected active TextInputClient for formula color rule input")
	}

	for _, ch := range []string{"1", "0", "0"} {
		tt.Type(ch)
		tt.Frame()
		tt.Frame()
		if got := tt.TextInputState().Client; got == nil || got != client {
			t.Fatalf("formula color rule input lost focus/client after typing %q (got=%v want=%v)", ch, got, client)
		}
	}

	v := state.ActiveView()
	val := v.Colors[0].Filter.Rules[0].Value
	if val.Kind != database.ValNumber || val.Number != 100 {
		t.Fatalf("saved formula color rule value = %+v, want NumberValue(100)", val)
	}
	field, ok := tt.AccessByRole(ui.RoleTextField, "条件匹配值: cr_sub")
	if !ok || field.Value != "100" {
		t.Fatalf("formula color rule input value = %q (ok=%v), want %q", field.Value, ok, "100")
	}
	res := st.Query("", database.QueryOptions{Now: now})
	// a: 50, b: 100, c: 300 -> only c.md has subtotal > 100.
	if res.RowColors["筛选测试/c.md"] != "red" || res.RowColors["筛选测试/b.md"] != "" || res.RowColors["筛选测试/a.md"] != "" {
		t.Fatalf("expected only c.md red for subtotal > 100, got RowColors=%v", res.RowColors)
	}

	// Undo twice while the popover is open: input and rule should step back "100" -> "10" -> "1".
	if _, ok := st.Undo(); !ok {
		t.Fatal("expected first Undo to succeed")
	}
	tt.Frame()
	tt.Frame()
	field, ok = tt.AccessByRole(ui.RoleTextField, "条件匹配值: cr_sub")
	if !ok || field.Value != "10" {
		t.Fatalf("after 1st Undo, input value = %q (ok=%v), want %q", field.Value, ok, "10")
	}
	if got := state.ActiveView().Colors[0].Filter.Rules[0].Value; got.Kind != database.ValNumber || got.Number != 10 {
		t.Fatalf("after 1st Undo, saved value = %+v, want NumberValue(10)", got)
	}

	if _, ok := st.Undo(); !ok {
		t.Fatal("expected second Undo to succeed")
	}
	tt.Frame()
	tt.Frame()
	field, ok = tt.AccessByRole(ui.RoleTextField, "条件匹配值: cr_sub")
	if !ok || field.Value != "1" {
		t.Fatalf("after 2nd Undo, input value = %q (ok=%v), want %q", field.Value, ok, "1")
	}

	// Redo twice: input and rule should return to "100".
	if _, ok := st.Redo(); !ok {
		t.Fatal("expected first Redo to succeed")
	}
	tt.Frame()
	tt.Frame()
	if _, ok := st.Redo(); !ok {
		t.Fatal("expected second Redo to succeed")
	}
	tt.Frame()
	tt.Frame()
	field, ok = tt.AccessByRole(ui.RoleTextField, "条件匹配值: cr_sub")
	if !ok || field.Value != "100" {
		t.Fatalf("after Redo x2, input value = %q (ok=%v), want %q", field.Value, ok, "100")
	}
	if got := state.ActiveView().Colors[0].Filter.Rules[0].Value; got.Kind != database.ValNumber || got.Number != 100 {
		t.Fatalf("after Redo x2, saved value = %+v, want NumberValue(100)", got)
	}
}

func TestColorRuleValueInputIMEComposition(t *testing.T) {
	st := buildFilterInputTestStore(t)
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	vc := st.Database().Views[0].Clone()
	vc.Colors = []database.ColorRule{{
		ID:    "cr_ime",
		Color: "blue",
		Filter: database.FilterGroup{
			Conjunction: "and",
			Rules: []database.FilterRule{{
				ID:         "r_ime",
				PropertyID: "prop_title",
				Op:         database.OpContains,
			}},
		},
	}}
	if err := st.UpdateView(vc); err != nil {
		t.Fatal(err)
	}

	state, tt, _, _, _ := makeTester(t, st)
	openColorRulesPopover(t, tt)
	clickColorRuleValueField(t, tt, "cr_ime")

	client := tt.TextInputState().Client
	if client == nil {
		t.Fatal("expected active TextInputClient for IME test")
	}

	tt.Compose("ji", 2)
	tt.Frame()
	if tt.TextInputState().Client != client {
		t.Fatal("TextInputClient changed during first IME composition")
	}
	tt.Compose("jihua", 5)
	tt.Frame()
	if tt.TextInputState().Client != client {
		t.Fatal("TextInputClient changed while extending first IME composition")
	}
	tt.Type("计划")
	tt.Frame()
	tt.Frame()
	if tt.TextInputState().Client != client {
		t.Fatal("TextInputClient changed after committing first IME phrase")
	}

	tt.Compose("kaifa", 5)
	tt.Frame()
	if tt.TextInputState().Client != client {
		t.Fatal("TextInputClient changed during second IME composition")
	}
	tt.Type("开发")
	tt.Frame()
	tt.Frame()
	if tt.TextInputState().Client != client {
		t.Fatal("TextInputClient changed after committing second IME phrase")
	}

	if got := state.ActiveView().Colors[0].Filter.Rules[0].Value.Text; got != "计划开发" {
		t.Fatalf("saved IME value = %q, want %q", got, "计划开发")
	}
	field, ok := tt.AccessByRole(ui.RoleTextField, "条件匹配值: cr_ime")
	if !ok || field.Value != "计划开发" {
		t.Fatalf("IME input value = %q (ok=%v), want %q", field.Value, ok, "计划开发")
	}
	res := st.Query("", database.QueryOptions{Now: now})
	if res.RowColors["筛选测试/a.md"] != "blue" || res.RowColors["筛选测试/b.md"] != "" || res.RowColors["筛选测试/c.md"] != "" {
		t.Fatalf("expected only a.md blue after IME input, got RowColors=%v", res.RowColors)
	}
}

func TestColorRuleMultipleRulesEditSecondAndStructuralMutations(t *testing.T) {
	st := buildFilterInputTestStore(t)
	vc := st.Database().Views[0].Clone()
	vc.Colors = []database.ColorRule{
		{
			ID:    "cr_1",
			Color: "green",
			Filter: database.FilterGroup{
				Conjunction: "and",
				Rules: []database.FilterRule{{
					ID:         "r_1",
					PropertyID: "prop_note",
					Op:         database.OpContains,
					Value:      database.TextValue("编号100"),
				}},
			},
		},
		{
			ID:    "cr_2",
			Color: "orange",
			Filter: database.FilterGroup{
				Conjunction: "and",
				Rules: []database.FilterRule{{
					ID:         "r_2",
					PropertyID: "prop_subtotal",
					Op:         database.OpGT,
				}},
			},
		},
	}
	if err := st.UpdateView(vc); err != nil {
		t.Fatal(err)
	}

	state, tt, _, _, _ := makeTester(t, st)
	openColorRulesPopover(t, tt)

	// Edit the second rule value to "100".
	clickColorRuleValueField(t, tt, "cr_2")
	client := tt.TextInputState().Client
	if client == nil {
		t.Fatal("expected active TextInputClient on second color rule")
	}
	for _, ch := range []string{"1", "0", "0"} {
		tt.Type(ch)
		tt.Frame()
		tt.Frame()
		if got := tt.TextInputState().Client; got == nil || got != client {
			t.Fatalf("second color rule input lost focus/client after typing %q", ch)
		}
	}

	v := state.ActiveView()
	if got := v.Colors[0].Filter.Rules[0].Value.Text; got != "编号100" {
		t.Fatalf("rule 1 value changed unexpectedly: %q", got)
	}
	if got := v.Colors[1].Filter.Rules[0].Value; got.Kind != database.ValNumber || got.Number != 100 {
		t.Fatalf("rule 2 value = %+v, want NumberValue(100)", got)
	}

	// Add a 3rd rule via UI: popover stays open and rule 2 keeps its newly typed "100" (no stale view overwrite).
	if err := tt.Click("+ 添加着色规则"); err != nil {
		t.Fatalf("click + 添加着色规则 failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !state.ColorRulesOpen.Peek() {
		t.Fatal("color rules popover unexpectedly closed after adding rule")
	}
	v = state.ActiveView()
	if len(v.Colors) != 3 {
		t.Fatalf("expected 3 color rules, got %d", len(v.Colors))
	}
	if got := v.Colors[0].Filter.Rules[0].Value.Text; got != "编号100" {
		t.Fatalf("rule 1 value lost after add: %q", got)
	}
	if got := v.Colors[1].Filter.Rules[0].Value; got.Kind != database.ValNumber || got.Number != 100 {
		t.Fatalf("rule 2 value overwritten by stale view after add: %+v", got)
	}

	// Change rule 2's color from orange to purple via dropdown menu: popover stays open and value stays 100.
	colBtn, ok := tt.AccessByRole(ui.RoleMenuButton, "高亮颜色: 橙色")
	if !ok {
		t.Fatalf("missing color dropdown for rule 2, access=%v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: colBtn.Bounds.X + colBtn.Bounds.W/2, Y: colBtn.Bounds.Y + colBtn.Bounds.H/2})
	tt.Frame()
	if err := tt.Click("紫色"); err != nil {
		t.Fatalf("select color 紫色 failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !state.ColorRulesOpen.Peek() {
		t.Fatal("color rules popover unexpectedly closed after changing rule 2 color")
	}
	v = state.ActiveView()
	if v.Colors[1].Color != "purple" {
		t.Fatalf("rule 2 color = %q, want purple", v.Colors[1].Color)
	}
	if got := v.Colors[1].Filter.Rules[0].Value; got.Kind != database.ValNumber || got.Number != 100 {
		t.Fatalf("rule 2 value lost after color change: %+v", got)
	}

	// Change rule 2's operator from 大于 to 小于 via dropdown menu: popover stays open and value stays 100.
	if err := tt.Click("大于"); err != nil {
		t.Fatalf("open rule 2 operator dropdown failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("小于"); err != nil {
		t.Fatalf("select operator 小于 failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !state.ColorRulesOpen.Peek() {
		t.Fatal("color rules popover unexpectedly closed after changing rule 2 operator")
	}
	v = state.ActiveView()
	if v.Colors[1].Filter.Rules[0].Op != database.OpLT {
		t.Fatalf("rule 2 op = %q, want %q", v.Colors[1].Filter.Rules[0].Op, database.OpLT)
	}
	if got := v.Colors[1].Filter.Rules[0].Value; got.Kind != database.ValNumber || got.Number != 100 {
		t.Fatalf("rule 2 value lost after operator change: %+v", got)
	}

	// Change rule 2's property from 小计 to 数量 via dropdown menu: popover stays open, rule 2 switches property and resets value, rule 1 stays intact.
	if err := tt.Click("小计"); err != nil {
		t.Fatalf("open rule 2 property dropdown failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("数量"); err != nil {
		t.Fatalf("select property 数量 failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !state.ColorRulesOpen.Peek() {
		t.Fatal("color rules popover unexpectedly closed after changing rule 2 property")
	}
	v = state.ActiveView()
	if v.Colors[1].Filter.Rules[0].PropertyID != "prop_qty" {
		t.Fatalf("rule 2 property = %q, want prop_qty", v.Colors[1].Filter.Rules[0].PropertyID)
	}
	if got := v.Colors[0].Filter.Rules[0].Value.Text; got != "编号100" {
		t.Fatalf("rule 1 value changed after modifying rule 2 property: %q", got)
	}

	// Typing into the switched Number column rule ("数量") also preserves focus and parses numerically.
	clickColorRuleValueField(t, tt, "cr_2")
	numClient := tt.TextInputState().Client
	if numClient == nil {
		t.Fatal("expected active TextInputClient on switched Number color rule")
	}
	for _, ch := range []string{"1", "0", "0"} {
		tt.Type(ch)
		tt.Frame()
		tt.Frame()
		if got := tt.TextInputState().Client; got == nil || got != numClient {
			t.Fatalf("number color rule input lost focus/client after typing %q", ch)
		}
	}
	v = state.ActiveView()
	if got := v.Colors[1].Filter.Rules[0].Value; got.Kind != database.ValNumber || got.Number != 100 {
		t.Fatalf("number rule 2 value = %+v, want NumberValue(100)", got)
	}

	// Delete the newly added 3rd rule: popover stays open and rules 1 & 2 remain.
	var removeBtns []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == "移除" {
			removeBtns = append(removeBtns, info)
		}
	}
	if len(removeBtns) != 3 {
		t.Fatalf("expected 3 remove buttons, got %d", len(removeBtns))
	}
	lastRm := removeBtns[len(removeBtns)-1]
	tt.ClickAt(ui.Point{X: lastRm.Bounds.X + lastRm.Bounds.W/2, Y: lastRm.Bounds.Y + lastRm.Bounds.H/2})
	tt.Frame()
	tt.Frame()
	if !state.ColorRulesOpen.Peek() {
		t.Fatal("color rules popover unexpectedly closed after deleting 3rd rule")
	}
	v = state.ActiveView()
	if len(v.Colors) != 2 || v.Colors[0].ID != "cr_1" || v.Colors[1].ID != "cr_2" {
		t.Fatalf("unexpected remaining rules after deleting 3rd rule: %+v", v.Colors)
	}
}
