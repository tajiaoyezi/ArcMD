package dbview_test

import (
	"path/filepath"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

func buildFilterInputTestStore(t *testing.T) *database.Store {
	t.Helper()
	root := t.TempDir()
	db := database.NewDefault("筛选测试", database.SourceConfig{Type: database.SourceFolder})
	db.Properties = append(db.Properties,
		database.Property{ID: "prop_qty", Key: "qty", Name: "数量", Type: database.PropNumber, Width: 80},
		database.Property{ID: "prop_price", Key: "price", Name: "单价", Type: database.PropNumber, Width: 90},
		database.Property{ID: "prop_note", Key: "note", Name: "备注", Type: database.PropText, Width: 140},
		database.Property{
			ID:      "prop_subtotal",
			Key:     "subtotal",
			Name:    "小计",
			Type:    database.PropFormula,
			Width:   100,
			Formula: &database.FormulaConfig{Expression: `prop("数量") * prop("单价")`},
		},
	)
	for i := range db.Views {
		db.Views[i].Properties = append(db.Views[i].Properties,
			database.ViewProperty{PropertyID: "prop_qty", Visible: true, Width: 80},
			database.ViewProperty{PropertyID: "prop_price", Visible: true, Width: 90},
			database.ViewProperty{PropertyID: "prop_note", Visible: true, Width: 140},
			database.ViewProperty{PropertyID: "prop_subtotal", Visible: true, Width: 100},
		)
	}
	rawDB, err := database.EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root, "筛选测试.db.md", rawDB); err != nil {
		t.Fatal(err)
	}
	writeRec := func(name, md string) {
		t.Helper()
		if err := vault.Write(root, filepath.ToSlash(filepath.Join("筛选测试", name)), md); err != nil {
			t.Fatal(err)
		}
	}
	writeRec("a.md", "---\nqty: 1\nprice: 50\nnote: 编号1\n---\n\n# 计划开发\n")
	writeRec("b.md", "---\nqty: 2\nprice: 50\nnote: 编号100\n---\n\n# 界面设计\n")
	writeRec("c.md", "---\nqty: 3\nprice: 100\nnote: 其他事项\n---\n\n# 质量验收\n")

	st, err := database.Open(root, "筛选测试.db.md", nil)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func clickFilterValueField(t *testing.T, tt *ui.Tester) {
	t.Helper()
	field, ok := tt.AccessByRole(ui.RoleTextField, "筛选值")
	if !ok {
		t.Fatalf("missing filter value TextField '筛选值', access=%v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: field.Bounds.X + field.Bounds.W/2, Y: field.Bounds.Y + field.Bounds.H/2})
	tt.Frame()
}

func TestFilterValueInputKeepsFocusAndUpdatesTextColumn(t *testing.T) {
	st := buildFilterInputTestStore(t)
	vc := st.Database().Views[0].Clone()
	vc.Filter = &database.FilterGroup{
		Conjunction: "and",
		Rules: []database.FilterRule{{
			ID:         "fr_note",
			PropertyID: "prop_note",
			Op:         database.OpContains,
		}},
	}
	if err := st.UpdateView(vc); err != nil {
		t.Fatal(err)
	}

	state, tt, _, _, _ := makeTester(t, st)
	if err := tt.Click("筛选 (1)"); err != nil {
		t.Fatalf("open filter popover failed: %v", err)
	}
	tt.Frame()

	clickFilterValueField(t, tt)
	client := tt.TextInputState().Client
	if client == nil {
		t.Fatal("expected active TextInputClient after clicking filter value input")
	}

	for _, ch := range []string{"1", "0", "0"} {
		tt.Type(ch)
		tt.Frame()
		tt.Frame()
		if got := tt.TextInputState().Client; got == nil || got != client {
			t.Fatalf("filter value input lost focus/client after typing %q (got=%v want=%v)", ch, got, client)
		}
	}

	v := state.ActiveView()
	if v == nil || v.Filter == nil || len(v.Filter.Rules) != 1 {
		t.Fatalf("unexpected filter view: %#v", v)
	}
	if got := v.Filter.Rules[0].Value.Text; got != "100" {
		t.Fatalf("filter rule value = %q, want %q", got, "100")
	}
	if got := state.FilterDrafts["fr_note"]; got != "100" {
		t.Fatalf("filter draft = %q, want %q", got, "100")
	}
	field, ok := tt.AccessByRole(ui.RoleTextField, "筛选值")
	if !ok || field.Value != "100" {
		t.Fatalf("filter input field value = %q (ok=%v), want %q", field.Value, ok, "100")
	}
	if !tt.HasText("界面设计") || tt.HasText("计划开发") || tt.HasText("质量验收") {
		t.Fatalf("expected only '界面设计' (note=编号100) visible after filtering by 100, texts=%v", tt.Texts())
	}
}

func TestFilterValueInputKeepsFocusAndUpdatesFormulaColumn(t *testing.T) {
	st := buildFilterInputTestStore(t)
	vc := st.Database().Views[0].Clone()
	vc.Filter = &database.FilterGroup{
		Conjunction: "and",
		Rules: []database.FilterRule{{
			ID:         "fr_subtotal",
			PropertyID: "prop_subtotal",
			Op:         database.OpGT,
		}},
	}
	if err := st.UpdateView(vc); err != nil {
		t.Fatal(err)
	}

	state, tt, _, _, _ := makeTester(t, st)
	if err := tt.Click("筛选 (1)"); err != nil {
		t.Fatalf("open filter popover failed: %v", err)
	}
	tt.Frame()

	clickFilterValueField(t, tt)
	client := tt.TextInputState().Client
	if client == nil {
		t.Fatal("expected active TextInputClient after clicking formula filter value input")
	}

	for _, ch := range []string{"1", "0", "0"} {
		tt.Type(ch)
		tt.Frame()
		tt.Frame()
		if got := tt.TextInputState().Client; got == nil || got != client {
			t.Fatalf("formula filter value input lost focus/client after typing %q (got=%v want=%v)", ch, got, client)
		}
	}

	v := state.ActiveView()
	if v == nil || v.Filter == nil || len(v.Filter.Rules) != 1 {
		t.Fatalf("unexpected filter view: %#v", v)
	}
	if got := v.Filter.Rules[0].Value.Text; got != "100" {
		t.Fatalf("formula filter rule value = %q, want %q", got, "100")
	}
	field, ok := tt.AccessByRole(ui.RoleTextField, "筛选值")
	if !ok || field.Value != "100" {
		t.Fatalf("formula filter input field value = %q (ok=%v), want %q", field.Value, ok, "100")
	}
	// a: 50, b: 100, c: 300 -> only c ("质量验收") has subtotal > 100.
	if !tt.HasText("质量验收") || tt.HasText("计划开发") || tt.HasText("界面设计") {
		t.Fatalf("expected only '质量验收' (subtotal=300 > 100) visible, texts=%v", tt.Texts())
	}

	// Adding a second rule while the first rule has typed value "100" must preserve "100".
	if err := tt.Click("+ 添加筛选条件"); err != nil {
		t.Fatalf("add second filter rule failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	v = state.ActiveView()
	if v == nil || v.Filter == nil || len(v.Filter.Rules) != 2 {
		t.Fatalf("expected 2 filter rules after add, got %#v", v)
	}
	if got := v.Filter.Rules[0].Value.Text; got != "100" {
		t.Fatalf("first filter rule lost its value after adding second rule: got %q, want %q", got, "100")
	}

	// Undoing while the filter popover is open syncs the remaining rule cleanly.
	if _, ok := st.Undo(); !ok {
		t.Fatal("expected Undo to revert adding the second filter rule")
	}
	tt.Frame()
	tt.Frame()
	if _, ok := st.Undo(); !ok {
		t.Fatal("expected Undo to revert typing last digit")
	}
	tt.Frame()
	tt.Frame()
	field, ok = tt.AccessByRole(ui.RoleTextField, "筛选值")
	if !ok || field.Value != "10" {
		t.Fatalf("expected filter input synced to '10' after Undo, got %q (ok=%v)", field.Value, ok)
	}
}

func TestFilterValueInputIMEComposition(t *testing.T) {
	st := buildFilterInputTestStore(t)
	vc := st.Database().Views[0].Clone()
	vc.Filter = &database.FilterGroup{
		Conjunction: "and",
		Rules: []database.FilterRule{{
			ID:         "fr_title",
			PropertyID: "prop_title",
			Op:         database.OpContains,
		}},
	}
	if err := st.UpdateView(vc); err != nil {
		t.Fatal(err)
	}

	state, tt, _, _, _ := makeTester(t, st)
	if err := tt.Click("筛选 (1)"); err != nil {
		t.Fatalf("open filter popover failed: %v", err)
	}
	tt.Frame()

	clickFilterValueField(t, tt)
	client := tt.TextInputState().Client
	if client == nil {
		t.Fatal("expected active TextInputClient for IME test")
	}

	// Compose first Chinese phrase "计划".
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

	// Compose second Chinese phrase "开发" immediately after.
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

	v := state.ActiveView()
	if got := v.Filter.Rules[0].Value.Text; got != "计划开发" {
		t.Fatalf("filter rule value after IME = %q, want %q", got, "计划开发")
	}
	field, ok := tt.AccessByRole(ui.RoleTextField, "筛选值")
	if !ok || field.Value != "计划开发" {
		t.Fatalf("filter input field value after IME = %q (ok=%v), want %q", field.Value, ok, "计划开发")
	}
	if !tt.HasText("计划开发") || tt.HasText("界面设计") || tt.HasText("质量验收") {
		t.Fatalf("expected only '计划开发' visible after IME filter, texts=%v", tt.Texts())
	}
}
