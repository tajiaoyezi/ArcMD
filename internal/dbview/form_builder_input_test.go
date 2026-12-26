package dbview_test

import (
	"slices"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/egoist/mygo/ui"
)

func formBuilderTextField(t *testing.T, tt *ui.Tester, label string, fallbackIdx int) ui.AccessInfo {
	t.Helper()
	if info, ok := tt.AccessByRole(ui.RoleTextField, label); ok {
		return info
	}
	var fields []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleTextField {
			fields = append(fields, info)
		}
	}
	slices.SortFunc(fields, func(a, b ui.AccessInfo) int {
		if a.Bounds.Y < b.Bounds.Y {
			return -1
		}
		if a.Bounds.Y > b.Bounds.Y {
			return 1
		}
		return 0
	})
	if fallbackIdx < 0 || fallbackIdx >= len(fields) {
		t.Fatalf("missing form builder TextField %q (idx=%d), found=%+v", label, fallbackIdx, fields)
	}
	return fields[fallbackIdx]
}

func clickFormBuilderField(t *testing.T, tt *ui.Tester, label string, fallbackIdx int) ui.AccessInfo {
	t.Helper()
	info := formBuilderTextField(t, tt, label, fallbackIdx)
	// Click near the right inner edge so the caret starts at the end of existing text.
	x := info.Bounds.X + info.Bounds.W - 8
	if x < info.Bounds.X+4 {
		x = info.Bounds.X + info.Bounds.W/2
	}
	tt.ClickAt(ui.Point{X: x, Y: info.Bounds.Y + info.Bounds.H/2})
	tt.Frame()
	return info
}

func buildFormBuilderTestStore(t *testing.T, fcfg *database.FormViewConfig) *database.Store {
	t.Helper()
	st := buildTestStore(t)
	if err := st.AddView(database.ViewConfig{
		ID:       "view_form_edit",
		Name:     "编辑测试表单",
		Type:     database.ViewForm,
		OpenMode: dbview.OpenSidePeek,
		Form:     fcfg,
	}, true); err != nil {
		t.Fatalf("AddView: %v", err)
	}
	return st
}

func TestFormBuilderInputsTypingBeginningMiddleEnd(t *testing.T) {
	cases := []struct {
		label      string
		idx        int
		midBack    int
		wantMid    string
		wantMidPos int
		wantBeg    string
		wantBegPos int
		wantEnd    string
		wantEndPos int
		getSaved   func(*dbview.State) string
	}{
		{
			label:      "表单标题",
			idx:        0,
			midBack:    2,
			wantMid:    "筛选abc测试",
			wantMidPos: 5,
			wantBeg:    "12筛选abc测试",
			wantBegPos: 2,
			wantEnd:    "12筛选abc测试!?",
			wantEndPos: 11,
			getSaved:   func(state *dbview.State) string { return state.ActiveView().Form.Title },
		},
		{
			label:      "表单说明",
			idx:        1,
			midBack:    2,
			wantMid:    "填写abc说明",
			wantMidPos: 5,
			wantBeg:    "12填写abc说明",
			wantBegPos: 2,
			wantEnd:    "12填写abc说明!?",
			wantEndPos: 11,
			getSaved:   func(state *dbview.State) string { return state.ActiveView().Form.Description },
		},
		{
			label:      "提交按钮文案",
			idx:        2,
			midBack:    2,
			wantMid:    "提交abc需求",
			wantMidPos: 5,
			wantBeg:    "12提交abc需求",
			wantBegPos: 2,
			wantEnd:    "12提交abc需求!?",
			wantEndPos: 11,
			getSaved:   func(state *dbview.State) string { return state.ActiveView().Form.SubmitText },
		},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			st := buildFormBuilderTestStore(t, &database.FormViewConfig{
				Title:            "筛选测试",
				Description:      "填写说明",
				SubmitText:       "提交需求",
				ContinueOnSubmit: true,
			})
			state, tt, _, _, _ := makeTesterWithOptions(t, st, nil)
			clickRole(t, tt, ui.RoleTab, "编辑表单")

			clickFormBuilderField(t, tt, tc.label, tc.idx)
			client := tt.TextInputState().Client
			if client == nil {
				t.Fatalf("%s: expected active TextInputClient", tc.label)
			}

			// Place caret in the middle: End then Left x midBack.
			tt.Key(0, ui.KeyEnd)
			tt.Frame()
			for range tc.midBack {
				tt.Key(0, ui.KeyLeft)
				tt.Frame()
			}
			startCaret := client.Selection().Caret()
			clientChanged := false
			for i, ch := range []string{"a", "b", "c"} {
				tt.Type(ch)
				tt.Frame()
				tt.Frame()
				curClient := tt.TextInputState().Client
				if curClient == nil || curClient != client {
					clientChanged = true
				}
				if curClient != nil && curClient.Selection().Caret() != startCaret+i+1 && !clientChanged {
					t.Errorf("%s: caret jumped after typing %q in middle: got=%d want=%d", tc.label, ch, curClient.Selection().Caret(), startCaret+i+1)
				}
			}
			if got := tc.getSaved(state); got != tc.wantMid {
				t.Errorf("%s: middle saved = %q, want %q", tc.label, got, tc.wantMid)
			}
			if clientChanged {
				t.Fatalf("%s: TextInputClient was replaced during middle typing", tc.label)
			}
			if got := client.Selection().Caret(); got != tc.wantMidPos {
				t.Fatalf("%s: middle caret = %d, want %d", tc.label, got, tc.wantMidPos)
			}
			if got := formBuilderTextField(t, tt, tc.label, tc.idx).Value; got != tc.wantMid {
				t.Fatalf("%s: middle field value = %q, want %q", tc.label, got, tc.wantMid)
			}

			// Move caret to the beginning and type "1", "2".
			tt.Key(0, ui.KeyHome)
			tt.Frame()
			if got := client.Selection().Caret(); got != 0 {
				t.Fatalf("%s: expected caret 0 after KeyHome, got %d", tc.label, got)
			}
			for i, ch := range []string{"1", "2"} {
				tt.Type(ch)
				tt.Frame()
				tt.Frame()
				if got := tt.TextInputState().Client; got == nil || got != client {
					t.Fatalf("%s: TextInputClient replaced after typing %q at beginning", tc.label, ch)
				}
				if got := client.Selection().Caret(); got != i+1 {
					t.Fatalf("%s: caret jumped after typing %q at beginning: got=%d want=%d (saved=%q)", tc.label, ch, got, i+1, tc.getSaved(state))
				}
			}
			if got := tc.getSaved(state); got != tc.wantBeg {
				t.Fatalf("%s: beginning saved = %q, want %q", tc.label, got, tc.wantBeg)
			}
			if got := client.Selection().Caret(); got != tc.wantBegPos {
				t.Fatalf("%s: beginning caret = %d, want %d", tc.label, got, tc.wantBegPos)
			}

			// Move caret to the end and type "!", "?".
			tt.Key(0, ui.KeyEnd)
			tt.Frame()
			for _, ch := range []string{"!", "?"} {
				tt.Type(ch)
				tt.Frame()
				tt.Frame()
				if got := tt.TextInputState().Client; got == nil || got != client {
					t.Fatalf("%s: TextInputClient replaced after typing %q at end", tc.label, ch)
				}
			}
			if got := tc.getSaved(state); got != tc.wantEnd {
				t.Fatalf("%s: end saved = %q, want %q", tc.label, got, tc.wantEnd)
			}
			if got := client.Selection().Caret(); got != tc.wantEndPos {
				t.Fatalf("%s: end caret = %d, want %d", tc.label, got, tc.wantEndPos)
			}
			if got := formBuilderTextField(t, tt, tc.label, tc.idx).Value; got != tc.wantEnd {
				t.Fatalf("%s: end field value = %q, want %q", tc.label, got, tc.wantEnd)
			}
		})
	}
}

func TestFormBuilderInputsIMECompositionInMiddle(t *testing.T) {
	cases := []struct {
		label     string
		idx       int
		back      int
		pre1      string
		commit1   string
		pre2      string
		commit2   string
		want      string
		wantCaret int
		getSaved  func(*dbview.State) string
	}{
		{
			label:     "表单标题",
			idx:       0,
			back:      2,
			pre1:      "zhongwen",
			commit1:   "中文",
			pre2:      "shuru",
			commit2:   "输入",
			want:      "筛选中文输入测试",
			wantCaret: 6,
			getSaved:  func(state *dbview.State) string { return state.ActiveView().Form.Title },
		},
		{
			label:     "表单说明",
			idx:       1,
			back:      2,
			pre1:      "xiangxi",
			commit1:   "详细",
			pre2:      "neirong",
			commit2:   "内容",
			want:      "请填写详细内容信息",
			wantCaret: 7,
			getSaved:  func(state *dbview.State) string { return state.ActiveView().Form.Description },
		},
		{
			label:     "提交按钮文案",
			idx:       2,
			back:      2,
			pre1:      "liji",
			commit1:   "立即",
			pre2:      "fasong",
			commit2:   "发送",
			want:      "确认立即发送提交",
			wantCaret: 6,
			getSaved:  func(state *dbview.State) string { return state.ActiveView().Form.SubmitText },
		},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			st := buildFormBuilderTestStore(t, &database.FormViewConfig{
				Title:            "筛选测试",
				Description:      "请填写信息",
				SubmitText:       "确认提交",
				ContinueOnSubmit: true,
			})
			state, tt, _, _, _ := makeTesterWithOptions(t, st, nil)
			clickRole(t, tt, ui.RoleTab, "编辑表单")

			clickFormBuilderField(t, tt, tc.label, tc.idx)
			client := tt.TextInputState().Client
			if client == nil {
				t.Fatalf("%s: expected active TextInputClient", tc.label)
			}
			tt.Key(0, ui.KeyEnd)
			tt.Frame()
			for range tc.back {
				tt.Key(0, ui.KeyLeft)
				tt.Frame()
			}

			tt.Compose(tc.pre1, len(tc.pre1))
			tt.Frame()
			if tt.TextInputState().Client != client {
				t.Fatalf("%s: TextInputClient changed during 1st IME composition", tc.label)
			}
			tt.Type(tc.commit1)
			tt.Frame()
			tt.Frame()
			if tt.TextInputState().Client != client {
				t.Fatalf("%s: TextInputClient changed after committing 1st IME phrase", tc.label)
			}

			tt.Compose(tc.pre2, len(tc.pre2))
			tt.Frame()
			if tt.TextInputState().Client != client {
				t.Fatalf("%s: TextInputClient changed during 2nd IME composition", tc.label)
			}
			tt.Type(tc.commit2)
			tt.Frame()
			tt.Frame()
			if tt.TextInputState().Client != client {
				t.Fatalf("%s: TextInputClient changed after committing 2nd IME phrase", tc.label)
			}

			if got := tc.getSaved(state); got != tc.want {
				t.Fatalf("%s: saved IME text = %q, want %q", tc.label, got, tc.want)
			}
			if got := formBuilderTextField(t, tt, tc.label, tc.idx).Value; got != tc.want {
				t.Fatalf("%s: field IME value = %q, want %q", tc.label, got, tc.want)
			}
			if got := client.Selection().Caret(); got != tc.wantCaret {
				t.Fatalf("%s: IME caret = %d, want %d", tc.label, got, tc.wantCaret)
			}
		})
	}
}

func TestFormBuilderInputsSelectionReplaceAndContinue(t *testing.T) {
	cases := []struct {
		label     string
		idx       int
		startOff  int
		selLen    int
		typeChars []string
		want      string
		wantCaret int
		getSaved  func(*dbview.State) string
	}{
		{
			label:     "表单标题",
			idx:       0,
			startOff:  2,
			selLen:    2,
			typeChars: []string{"新", "项"},
			want:      "筛选新项数据",
			wantCaret: 4,
			getSaved:  func(state *dbview.State) string { return state.ActiveView().Form.Title },
		},
		{
			label:     "表单说明",
			idx:       1,
			startOff:  0,
			selLen:    2,
			typeChars: []string{"新", "版"},
			want:      "新版说明文字",
			wantCaret: 2,
			getSaved:  func(state *dbview.State) string { return state.ActiveView().Form.Description },
		},
		{
			label:     "提交按钮文案",
			idx:       2,
			startOff:  2,
			selLen:    2,
			typeChars: []string{"保", "存"},
			want:      "立即保存表单",
			wantCaret: 4,
			getSaved:  func(state *dbview.State) string { return state.ActiveView().Form.SubmitText },
		},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			st := buildFormBuilderTestStore(t, &database.FormViewConfig{
				Title:            "筛选测试数据",
				Description:      "旧的说明文字",
				SubmitText:       "立即提交表单",
				ContinueOnSubmit: true,
			})
			state, tt, _, _, _ := makeTesterWithOptions(t, st, nil)
			clickRole(t, tt, ui.RoleTab, "编辑表单")

			clickFormBuilderField(t, tt, tc.label, tc.idx)
			client := tt.TextInputState().Client
			if client == nil {
				t.Fatalf("%s: expected active TextInputClient", tc.label)
			}
			tt.Key(0, ui.KeyHome)
			tt.Frame()
			for range tc.startOff {
				tt.Key(0, ui.KeyRight)
				tt.Frame()
			}
			for range tc.selLen {
				tt.Key(ui.Shift, ui.KeyRight)
				tt.Frame()
			}
			sel := client.Selection().Range
			if sel.Start != tc.startOff || sel.End != tc.startOff+tc.selLen {
				t.Fatalf("%s: selection = %+v, want {%d %d}", tc.label, sel, tc.startOff, tc.startOff+tc.selLen)
			}
			clientChanged := false
			for _, ch := range tc.typeChars {
				tt.Type(ch)
				tt.Frame()
				tt.Frame()
				if tt.TextInputState().Client != client {
					clientChanged = true
				}
			}
			if got := tc.getSaved(state); got != tc.want {
				t.Errorf("%s: saved text after selection replace = %q, want %q", tc.label, got, tc.want)
			}
			if clientChanged {
				t.Fatalf("%s: TextInputClient changed after typing over selection", tc.label)
			}
			if got := formBuilderTextField(t, tt, tc.label, tc.idx).Value; got != tc.want {
				t.Fatalf("%s: field value after selection replace = %q, want %q", tc.label, got, tc.want)
			}
			if got := client.Selection().Caret(); got != tc.wantCaret {
				t.Fatalf("%s: caret after selection replace = %d, want %d", tc.label, got, tc.wantCaret)
			}
		})
	}
}

func TestFormBuilderSequentialEditsNeverOverwriteWithStaleView(t *testing.T) {
	st := buildFormBuilderTestStore(t, &database.FormViewConfig{
		Title:            "初始",
		Description:      "说明",
		SubmitText:       "提交",
		ContinueOnSubmit: true,
	})
	state, tt, _, _, _ := makeTesterWithOptions(t, st, nil)
	clickRole(t, tt, ui.RoleTab, "编辑表单")

	// 1. Edit title -> immediately saved.
	clickFormBuilderField(t, tt, "表单标题", 0)
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	tt.Type("A")
	tt.Frame()
	tt.Frame()
	if got := state.ActiveView().Form.Title; got != "初始A" {
		t.Fatalf("after title edit, Title = %q, want %q", got, "初始A")
	}

	// 2. Edit description -> immediately saved, title preserved.
	clickFormBuilderField(t, tt, "表单说明", 1)
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	tt.Type("B")
	tt.Frame()
	tt.Frame()
	if f := state.ActiveView().Form; f.Title != "初始A" || f.Description != "说明B" {
		t.Fatalf("after desc edit, got Title=%q Desc=%q", f.Title, f.Description)
	}

	// 3. Edit submit button text -> immediately saved, title & desc preserved.
	clickFormBuilderField(t, tt, "提交按钮文案", 2)
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	tt.Type("C")
	tt.Frame()
	tt.Frame()
	if f := state.ActiveView().Form; f.Title != "初始A" || f.Description != "说明B" || f.SubmitText != "提交C" {
		t.Fatalf("after submit text edit, got %+v", f)
	}

	// 4. Toggle ContinueOnSubmit -> text fields preserved.
	clickRole(t, tt, ui.RoleSwitch, "提交后继续填写")
	tt.Frame()
	if f := state.ActiveView().Form; f.ContinueOnSubmit || f.Title != "初始A" || f.Description != "说明B" || f.SubmitText != "提交C" {
		t.Fatalf("after toggle ContinueOnSubmit, got %+v", f)
	}

	// 5. Mutate field settings (Required, Hidden, Move Up) -> text fields & ContinueOnSubmit preserved.
	clickRole(t, tt, ui.RoleCheckBox, "必填: 权重")
	tt.Frame()
	clickRole(t, tt, ui.RoleButton, "切换显示: 负责人")
	tt.Frame()
	clickRole(t, tt, ui.RoleButton, "上移: 权重")
	tt.Frame()

	f := state.ActiveView().Form
	if f.Title != "初始A" || f.Description != "说明B" || f.SubmitText != "提交C" || f.ContinueOnSubmit {
		t.Fatalf("field edits overwrote form metadata: %+v", f)
	}
	var scoreIdx, ownerIdx int = -1, -1
	var scoreReq, ownerHidden bool
	for i, fld := range f.Fields {
		if fld.PropertyID == "prop_score" {
			scoreIdx = i
			scoreReq = fld.Required
		}
		if fld.PropertyID == "prop_owner" {
			ownerIdx = i
			ownerHidden = fld.Hidden
		}
	}
	if !scoreReq || !ownerHidden || scoreIdx < 0 || ownerIdx < 0 {
		t.Fatalf("unexpected field settings after edits: %+v", f.Fields)
	}

	// 6. Edit title again -> ContinueOnSubmit and field settings must NOT be overwritten.
	clickFormBuilderField(t, tt, "表单标题", 0)
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	tt.Type("D")
	tt.Frame()
	tt.Frame()

	f = state.ActiveView().Form
	if f.Title != "初始AD" || f.Description != "说明B" || f.SubmitText != "提交C" || f.ContinueOnSubmit {
		t.Fatalf("second title edit lost earlier changes: %+v", f)
	}
	if f.Fields[scoreIdx].PropertyID != "prop_score" || !f.Fields[scoreIdx].Required || !f.Fields[ownerIdx].Hidden {
		t.Fatalf("second title edit overwrote field settings: %+v", f.Fields)
	}

	// 7. Toggle ContinueOnSubmit from Layout popover -> builder switch updates and metadata stays intact.
	if err := tt.Click("布局"); err != nil {
		t.Fatalf("open layout popover failed: %v", err)
	}
	tt.Frame()
	clickRole(t, tt, ui.RoleSwitch, "提交后继续填写")
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if f := state.ActiveView().Form; !f.ContinueOnSubmit || f.Title != "初始AD" {
		t.Fatalf("layout toggle failed or overwrote title: %+v", f)
	}
	swInfo, ok := tt.AccessByRole(ui.RoleSwitch, "提交后继续填写")
	if !ok || !swInfo.Checked {
		t.Fatalf("expected builder ContinueOnSubmit switch checked after layout toggle, info=%+v ok=%v", swInfo, ok)
	}
}

func TestFormBuilderUndoRedoSyncsInputsAndConfig(t *testing.T) {
	st := buildFormBuilderTestStore(t, &database.FormViewConfig{
		Title:            "原始标题",
		Description:      "原始说明",
		SubmitText:       "提交",
		ContinueOnSubmit: true,
	})
	state, tt, _, _, _ := makeTesterWithOptions(t, st, nil)
	clickRole(t, tt, ui.RoleTab, "编辑表单")

	// Step 1 & 2: type "1", "2" at end of title.
	clickFormBuilderField(t, tt, "表单标题", 0)
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	for _, ch := range []string{"1", "2"} {
		tt.Type(ch)
		tt.Frame()
		tt.Frame()
	}

	// Step 3: type "新" at end of description.
	clickFormBuilderField(t, tt, "表单说明", 1)
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	tt.Type("新")
	tt.Frame()
	tt.Frame()

	// Step 4: type "吧" at end of submit button text.
	clickFormBuilderField(t, tt, "提交按钮文案", 2)
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	tt.Type("吧")
	tt.Frame()
	tt.Frame()

	// Step 5: toggle ContinueOnSubmit -> false.
	clickRole(t, tt, ui.RoleSwitch, "提交后继续填写")
	tt.Frame()

	// Step 6: hide 负责人 field.
	clickRole(t, tt, ui.RoleButton, "切换显示: 负责人")
	tt.Frame()

	assertState := func(step, wantTitle, wantDesc, wantSubmit string, wantCont, wantOwnerHidden bool) {
		t.Helper()
		f := state.ActiveView().Form
		if f.Title != wantTitle || f.Description != wantDesc || f.SubmitText != wantSubmit || f.ContinueOnSubmit != wantCont {
			t.Fatalf("%s: saved Form = {Title:%q Desc:%q Submit:%q Cont:%v}, want {%q %q %q %v}", step, f.Title, f.Description, f.SubmitText, f.ContinueOnSubmit, wantTitle, wantDesc, wantSubmit, wantCont)
		}
		var ownerHidden bool
		for _, fld := range f.Fields {
			if fld.PropertyID == "prop_owner" {
				ownerHidden = fld.Hidden
			}
		}
		if ownerHidden != wantOwnerHidden {
			t.Fatalf("%s: ownerHidden = %v, want %v", step, ownerHidden, wantOwnerHidden)
		}
		if got := formBuilderTextField(t, tt, "表单标题", 0).Value; got != wantTitle {
			t.Fatalf("%s: title field value = %q, want %q", step, got, wantTitle)
		}
		if got := formBuilderTextField(t, tt, "表单说明", 1).Value; got != wantDesc {
			t.Fatalf("%s: desc field value = %q, want %q", step, got, wantDesc)
		}
		if got := formBuilderTextField(t, tt, "提交按钮文案", 2).Value; got != wantSubmit {
			t.Fatalf("%s: submit field value = %q, want %q", step, got, wantSubmit)
		}
		if sw, ok := tt.AccessByRole(ui.RoleSwitch, "提交后继续填写"); !ok || sw.Checked != wantCont {
			t.Fatalf("%s: ContinueOnSubmit switch checked = %v (ok=%v), want %v", step, sw.Checked, ok, wantCont)
		}
	}

	assertState("before undo", "原始标题12", "原始说明新", "提交吧", false, true)

	// Undo 6 times via toolbar undo button.
	clickRole(t, tt, ui.RoleButton, "撤销")
	tt.Frame()
	assertState("undo 1 (owner hidden)", "原始标题12", "原始说明新", "提交吧", false, false)

	clickRole(t, tt, ui.RoleButton, "撤销")
	tt.Frame()
	assertState("undo 2 (cont)", "原始标题12", "原始说明新", "提交吧", true, false)

	clickRole(t, tt, ui.RoleButton, "撤销")
	tt.Frame()
	assertState("undo 3 (submit)", "原始标题12", "原始说明新", "提交", true, false)

	clickRole(t, tt, ui.RoleButton, "撤销")
	tt.Frame()
	assertState("undo 4 (desc)", "原始标题12", "原始说明", "提交", true, false)

	clickRole(t, tt, ui.RoleButton, "撤销")
	tt.Frame()
	assertState("undo 5 (title '2')", "原始标题1", "原始说明", "提交", true, false)

	clickRole(t, tt, ui.RoleButton, "撤销")
	tt.Frame()
	assertState("undo 6 (title '1')", "原始标题", "原始说明", "提交", true, false)

	// Redo 6 times via toolbar redo button.
	clickRole(t, tt, ui.RoleButton, "重做")
	tt.Frame()
	assertState("redo 1", "原始标题1", "原始说明", "提交", true, false)

	clickRole(t, tt, ui.RoleButton, "重做")
	tt.Frame()
	assertState("redo 2", "原始标题12", "原始说明", "提交", true, false)

	clickRole(t, tt, ui.RoleButton, "重做")
	tt.Frame()
	assertState("redo 3", "原始标题12", "原始说明新", "提交", true, false)

	clickRole(t, tt, ui.RoleButton, "重做")
	tt.Frame()
	assertState("redo 4", "原始标题12", "原始说明新", "提交吧", true, false)

	clickRole(t, tt, ui.RoleButton, "重做")
	tt.Frame()
	assertState("redo 5", "原始标题12", "原始说明新", "提交吧", false, false)

	clickRole(t, tt, ui.RoleButton, "重做")
	tt.Frame()
	assertState("redo 6", "原始标题12", "原始说明新", "提交吧", false, true)

	// Continue typing in the middle after Redo -> caret & client must remain stable.
	clickFormBuilderField(t, tt, "表单标题", 0)
	client := tt.TextInputState().Client
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	tt.Key(0, ui.KeyLeft)
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	tt.Type("X")
	tt.Frame()
	tt.Frame()
	tt.Type("Y")
	tt.Frame()
	tt.Frame()
	if tt.TextInputState().Client != client {
		t.Fatal("TextInputClient changed when typing in middle after Redo")
	}
	if got := state.ActiveView().Form.Title; got != "原始标题XY12" {
		t.Fatalf("after Redo + middle typing, Title = %q, want %q", got, "原始标题XY12")
	}
}

func TestFormBuilderSwitchFormViewsModeAndReadOnly(t *testing.T) {
	st := buildTestStore(t)
	if err := st.AddView(database.ViewConfig{
		ID:       "view_form_1",
		Name:     "表单一",
		Type:     database.ViewForm,
		OpenMode: dbview.OpenSidePeek,
		Form: &database.FormViewConfig{
			Title:            "第一表单",
			Description:      "说明一",
			SubmitText:       "提交一",
			ContinueOnSubmit: true,
		},
	}, true); err != nil {
		t.Fatalf("AddView form1: %v", err)
	}
	if err := st.AddView(database.ViewConfig{
		ID:       "view_form_2",
		Name:     "表单二",
		Type:     database.ViewForm,
		OpenMode: dbview.OpenSidePeek,
		Form: &database.FormViewConfig{
			Title:            "第二表单",
			Description:      "说明二",
			SubmitText:       "提交二",
			ContinueOnSubmit: false,
		},
	}, false); err != nil {
		t.Fatalf("AddView form2: %v", err)
	}
	if err := st.AddView(database.ViewConfig{
		ID:       "view_form_3",
		Name:     "表单三",
		Type:     database.ViewForm,
		OpenMode: dbview.OpenSidePeek,
		// Form intentionally nil to verify default values without leaking Description.
	}, false); err != nil {
		t.Fatalf("AddView form3: %v", err)
	}

	state, tt, _, _, _ := makeTesterWithOptions(t, st, nil)

	// Enter Edit mode on form 1 and modify all 3 inputs.
	clickRole(t, tt, ui.RoleTab, "编辑表单")
	clickFormBuilderField(t, tt, "表单标题", 0)
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	tt.Type("改")
	tt.Frame()
	tt.Frame()

	clickFormBuilderField(t, tt, "表单说明", 1)
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	tt.Type("改")
	tt.Frame()
	tt.Frame()

	clickFormBuilderField(t, tt, "提交按钮文案", 2)
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	tt.Type("改")
	tt.Frame()
	tt.Frame()

	// Switch to Fill mode -> updated values rendered.
	clickRole(t, tt, ui.RoleTab, "填写表单")
	if !tt.HasText("第一表单改") || !tt.HasText("说明一改") {
		t.Fatalf("expected updated form 1 title/desc in fill mode, texts=%v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "提交一改"); !ok {
		t.Fatalf("expected updated submit button '提交一改' in fill mode, access=%v", tt.AccessAll())
	}

	// Switch back to Edit mode -> inputs show form 1 edited values.
	clickRole(t, tt, ui.RoleTab, "编辑表单")
	if got := formBuilderTextField(t, tt, "表单标题", 0).Value; got != "第一表单改" {
		t.Fatalf("form 1 title input = %q, want %q", got, "第一表单改")
	}
	if got := formBuilderTextField(t, tt, "表单说明", 1).Value; got != "说明一改" {
		t.Fatalf("form 1 desc input = %q, want %q", got, "说明一改")
	}
	if got := formBuilderTextField(t, tt, "提交按钮文案", 2).Value; got != "提交一改" {
		t.Fatalf("form 1 submit input = %q, want %q", got, "提交一改")
	}

	// Switch directly to form 2 while staying in Edit mode.
	clickRole(t, tt, ui.RoleTab, "表单二")
	tt.Frame()
	if got := formBuilderTextField(t, tt, "表单标题", 0).Value; got != "第二表单" {
		t.Fatalf("form 2 title input = %q, want %q", got, "第二表单")
	}
	if got := formBuilderTextField(t, tt, "表单说明", 1).Value; got != "说明二" {
		t.Fatalf("form 2 desc input = %q, want %q", got, "说明二")
	}
	if got := formBuilderTextField(t, tt, "提交按钮文案", 2).Value; got != "提交二" {
		t.Fatalf("form 2 submit input = %q, want %q", got, "提交二")
	}

	// Switch directly to form 3 (nil Form config) -> defaults, no leaked description from form 2.
	clickRole(t, tt, ui.RoleTab, "表单三")
	tt.Frame()
	if got := formBuilderTextField(t, tt, "表单标题", 0).Value; got != st.Database().Title {
		t.Fatalf("form 3 default title input = %q, want %q", got, st.Database().Title)
	}
	if got := formBuilderTextField(t, tt, "表单说明", 1).Value; got != "" {
		t.Fatalf("form 3 default desc input = %q, want empty (must not leak form 2 desc)", got)
	}
	if got := formBuilderTextField(t, tt, "提交按钮文案", 2).Value; got != "提交" {
		t.Fatalf("form 3 default submit input = %q, want %q", got, "提交")
	}

	// Switch back to form 1 -> edited values restored.
	clickRole(t, tt, ui.RoleTab, "表单一")
	tt.Frame()
	if got := formBuilderTextField(t, tt, "表单标题", 0).Value; got != "第一表单改" {
		t.Fatalf("back to form 1 title input = %q, want %q", got, "第一表单改")
	}

	// Switch to Fill mode, then enter Edit mode via Layout popover ("编辑表单配置").
	clickRole(t, tt, ui.RoleTab, "填写表单")
	if err := tt.Click("布局"); err != nil {
		t.Fatalf("open layout popover failed: %v", err)
	}
	tt.Frame()
	clickRole(t, tt, ui.RoleButton, "编辑表单配置")
	tt.Frame()
	if !state.FormEditMode.Peek() {
		t.Fatal("expected FormEditMode true after clicking 编辑表单配置 in layout popover")
	}
	if got := formBuilderTextField(t, tt, "表单标题", 0).Value; got != "第一表单改" {
		t.Fatalf("layout-entered edit mode title input = %q, want %q", got, "第一表单改")
	}
	if got := formBuilderTextField(t, tt, "表单说明", 1).Value; got != "说明一改" {
		t.Fatalf("layout-entered edit mode desc input = %q, want %q", got, "说明一改")
	}
	if got := formBuilderTextField(t, tt, "提交按钮文案", 2).Value; got != "提交一改" {
		t.Fatalf("layout-entered edit mode submit input = %q, want %q", got, "提交一改")
	}

	// ReadOnly behavior remains unchanged even if FormEditMode is true.
	roState := dbview.NewState(st)
	roState.FormEditMode.Set(true)
	roTT := ui.NewTester(func() {
		dbview.View(roState, dbview.Options{ReadOnly: true})
	}, 1100, 760)
	defer roTT.Close()
	roTT.Frame()
	if _, ok := roTT.AccessByRole(ui.RoleTab, "编辑表单"); ok {
		t.Fatal("ReadOnly form view must not expose 编辑表单 tab")
	}
	if roTT.HasText("编辑表单配置") {
		t.Fatal("ReadOnly form view must not render form builder card")
	}
	if _, ok := roTT.AccessByRole(ui.RoleButton, "提交一改"); ok {
		t.Fatal("ReadOnly form view must not render submit button")
	}
	if !roTT.HasText("第一表单改") {
		t.Fatalf("ReadOnly form view should still show form title, texts=%v", roTT.Texts())
	}
}
