package dbview_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

func TestTableKeyboardEditCommitAndArrowNavigation(t *testing.T) {
	st := buildTestStore(t)
	state, tt, _, _, _ := makeTester(t, st)

	// 1. Click a text cell ("Alice") to enter inline edit, modify it, and press Enter.
	if err := tt.Click("Alice"); err != nil {
		t.Fatalf("click Alice cell failed: %v", err)
	}
	tt.Frame()
	if !state.Editing.Peek() {
		t.Fatalf("expected inline editing active after clicking Alice")
	}
	origRow, origCol := state.FocusRow, state.FocusCol
	if origRow < 0 || origCol < 0 {
		t.Fatalf("expected valid focused cell coords, got (%d,%d)", origRow, origCol)
	}

	tt.Type(" Smith")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame() // allow posted revision remount to re-acquire grid focus

	if state.Editing.Peek() {
		t.Fatalf("expected inline editing closed after Enter")
	}
	if !tt.HasText("Alice Smith") {
		t.Fatalf("expected committed value 'Alice Smith', texts=%v", tt.Texts())
	}
	if !state.TableHandle.Focused() {
		t.Fatalf("expected table grid to regain focus after Enter commit")
	}

	// 2. Immediately navigate with arrow keys without any mouse click.
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if state.FocusRow != origRow+1 || state.FocusCol != origCol {
		t.Fatalf("expected KeyDown to move to (%d,%d), got (%d,%d)", origRow+1, origCol, state.FocusRow, state.FocusCol)
	}

	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if state.FocusRow != origRow+1 || state.FocusCol != origCol-1 {
		t.Fatalf("expected KeyLeft to move to (%d,%d), got (%d,%d)", origRow+1, origCol-1, state.FocusRow, state.FocusCol)
	}

	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if state.FocusRow != origRow || state.FocusCol != origCol-1 {
		t.Fatalf("expected KeyUp to move to (%d,%d), got (%d,%d)", origRow, origCol-1, state.FocusRow, state.FocusCol)
	}

	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if state.FocusRow != origRow || state.FocusCol != origCol {
		t.Fatalf("expected KeyRight to return to (%d,%d), got (%d,%d)", origRow, origCol, state.FocusRow, state.FocusCol)
	}

	// 3. Press Enter to re-enter edit on the next row's owner cell, then Esc to cancel and keep keyboard control.
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !state.Editing.Peek() {
		t.Fatalf("expected Enter on focused text cell to start inline edit")
	}
	tt.Type("IGNORED")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if state.Editing.Peek() {
		t.Fatalf("expected Esc to cancel inline edit")
	}
	if tt.HasText("IGNORED") {
		t.Fatalf("expected cancelled edit not to persist")
	}
	if !state.TableHandle.Focused() {
		t.Fatalf("expected table grid to regain focus after Esc cancel")
	}

	// 4. Direct text typing on a focused inline-text cell starts editing with that character.
	tt.Type("Z")
	if !state.Editing.Peek() || state.EditText != "Z" {
		t.Fatalf("expected direct typing 'Z' to start editing with 'Z', editing=%v text=%q", state.Editing.Peek(), state.EditText)
	}
	tt.Type("oe")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Zoe") {
		t.Fatalf("expected direct-typed value 'Zoe' committed, texts=%v", tt.Texts())
	}
	if !state.TableHandle.Focused() {
		t.Fatalf("expected grid focus restored after direct-typed Enter commit")
	}

	// 5. Navigate left to Status column (col 1), press Enter to open popover, press Esc to cancel
	// without selecting, verify focus returns to grid, then open again and pick an option.
	tt.Key(0, ui.KeyHome)
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if state.FocusCol != 1 {
		t.Fatalf("expected FocusCol=1 (状态), got %d", state.FocusCol)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !state.EditPopoverOpen.Peek() {
		t.Fatalf("expected Enter on Status cell to open option popover")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if state.EditPopoverOpen.Peek() {
		t.Fatalf("expected Esc to close status popover")
	}
	if !state.TableHandle.Focused() {
		t.Fatalf("expected table grid focused after Esc dismissed status popover")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !state.EditPopoverOpen.Peek() {
		t.Fatalf("expected second Enter on Status cell to re-open popover")
	}
	if err := tt.Click("进行中"); err != nil {
		t.Fatalf("click status option failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if state.EditPopoverOpen.Peek() {
		t.Fatalf("expected status popover closed after selection")
	}
	if !state.TableHandle.Focused() {
		t.Fatalf("expected table grid focused after status popover selection")
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if state.FocusCol != 2 {
		t.Fatalf("expected KeyRight after status selection to move to col 2, got %d", state.FocusCol)
	}

	// 5b. Unchanged Enter commit (no store revision bump) + Tab from inline Title into non-text Status col.
	tt.Key(0, ui.KeyHome)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !state.Editing.Peek() {
		t.Fatalf("expected title edit active")
	}
	// Press Enter without changing text: store revision does not bump, focus must still return.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if state.Editing.Peek() || !state.TableHandle.Focused() {
		t.Fatalf("expected unchanged Enter commit to return grid focus, editing=%v focused=%v", state.Editing.Peek(), state.TableHandle.Focused())
	}
	// Re-enter title edit, press Tab into Status (non-inline cell): grid must stay focused on col 1.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if state.Editing.Peek() {
		t.Fatalf("expected Tab into Status column to stay in cell-selection mode, not text edit")
	}
	if state.FocusCol != 1 || !state.TableHandle.Focused() {
		t.Fatalf("expected Tab from Title to land focused on col 1, col=%d focused=%v", state.FocusCol, state.TableHandle.Focused())
	}

	// 6. Real-mouse blur commit (PointerDown -> frame tick -> PointerUp) after modifying a cell
	// must commit the edit AND still fire the first click on toolbar Search with SearchField focused.
	tt.Key(0, ui.KeyHome)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !state.Editing.Peek() {
		t.Fatalf("expected title inline edit open")
	}
	tt.Type("X")
	searchInfo, ok := tt.AccessByRole(ui.RoleButton, "搜索")
	if !ok {
		t.Fatalf("missing toolbar 搜索 button")
	}
	searchPt := ui.Point{X: searchInfo.Bounds.X + searchInfo.Bounds.W/2, Y: searchInfo.Bounds.Y + searchInfo.Bounds.H/2}
	tt.Press(searchPt, 0)
	tt.Frame() // simulate real click delay so posted blur commit runs before PointerUp
	tt.Release(searchPt)
	tt.Frame()
	tt.Frame()
	if state.Editing.Peek() {
		t.Fatalf("expected inline edit committed on outside click")
	}
	if !state.SearchOpen.Peek() {
		t.Fatalf("expected search field to open on the FIRST click after editing a modified cell")
	}
	if !tt.Focused("搜索记录") {
		t.Fatalf("expected search input focused after opening search from modified cell blur")
	}
	if state.TableHandle.Focused() {
		t.Fatalf("blur commit must not steal focus back from toolbar search")
	}
}

func TestTableNewRecordAppendsDeterministicallyAndFocuses(t *testing.T) {
	root := t.TempDir()
	db := database.NewDefault("迭代任务", database.SourceConfig{Type: database.SourceFolder})
	rawDB, err := database.EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root, "迭代任务.db.md", rawDB); err != nil {
		t.Fatal(err)
	}
	writeRec := func(name, status, title string) {
		t.Helper()
		md := "---\nstatus: " + status + "\n---\n\n# " + title + "\n"
		if err := vault.Write(root, filepath.ToSlash(filepath.Join("迭代任务", name)), md); err != nil {
			t.Fatal(err)
		}
	}
	// Titles chosen so "未命名记录" (U+672A) would have been inserted in the middle under old UTF-8 title sorting.
	writeRec("01-check.md", "进行中", "上线前检查")
	writeRec("02-opt.md", "待办", "功能优化")
	writeRec("03-review.md", "进行中", "需求评审")

	st, err := database.Open(root, "迭代任务.db.md", nil)
	if err != nil {
		t.Fatal(err)
	}
	state, tt, _, _, _ := makeTester(t, st)
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)

	// 1. Click "+ 新建" twice and verify each new record appends strictly at the bottom.
	if err := tt.Click("+ 新建"); err != nil {
		t.Fatalf("click + 新建 failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	res := st.Query(state.ActiveViewID(), database.QueryOptions{Now: now})
	if len(res.Rows) != 4 {
		t.Fatalf("expected 4 rows, got %d", len(res.Rows))
	}
	if res.Rows[3].Title != "未命名记录" {
		t.Fatalf("expected new record at bottom index 3, got titles=%v", []string{
			res.Rows[0].Title, res.Rows[1].Title, res.Rows[2].Title, res.Rows[3].Title,
		})
	}
	if state.FocusRow != 3 || state.FocusCol != 0 {
		t.Fatalf("expected focus synced to new row (3,0), got (%d,%d)", state.FocusRow, state.FocusCol)
	}
	if !state.Editing.Peek() {
		t.Fatalf("expected new record title to start in inline edit mode")
	}

	// Directly typing must replace the auto-selected default title "未命名记录"
	// (never producing "未命名记录AAA 压测"), stay anchored at index 3, and return grid focus.
	tt.Type("AAA 压测")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()

	resAfterRename := st.Query(state.ActiveViewID(), database.QueryOptions{Now: now})
	gotTitles := []string{
		resAfterRename.Rows[0].Title,
		resAfterRename.Rows[1].Title,
		resAfterRename.Rows[2].Title,
		resAfterRename.Rows[3].Title,
	}
	wantTitles := []string{"上线前检查", "功能优化", "需求评审", "AAA 压测"}
	if !slices.Equal(gotTitles, wantTitles) {
		t.Fatalf("row order/title mismatch after direct-typing rename: got %v, want %v", gotTitles, wantTitles)
	}
	if !state.TableHandle.Focused() {
		t.Fatalf("expected table focused after renaming newly created row with Enter")
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if state.FocusRow != 3 || state.FocusCol != 1 {
		t.Fatalf("expected KeyRight on new row to move to (3,1), got (%d,%d)", state.FocusRow, state.FocusCol)
	}

	// Pressing Enter immediately on a newly created record keeps default "未命名记录" at row 4.
	if err := tt.Click("+ 新建"); err != nil {
		t.Fatalf("second + 新建 failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	resFifth := st.Query(state.ActiveViewID(), database.QueryOptions{Now: now})
	if len(resFifth.Rows) != 5 || resFifth.Rows[4].Title != "未命名记录" {
		t.Fatalf("expected 5th row to preserve '未命名记录', got len=%d last=%q", len(resFifth.Rows), resFifth.Rows[len(resFifth.Rows)-1].Title)
	}

	// 2. Grouped view: creating a record inside the "进行中" group appends at the end of that group.
	vc := state.ActiveView().Clone()
	vc.Group = &database.GroupConfig{PropertyID: "prop_status", StatusBy: "option"}
	if err := st.UpdateView(vc); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	createdInGroup, err := st.CreateRecord("未命名记录", map[string]database.Value{
		"prop_status": database.TextValue("进行中"),
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	grouped := st.Query(state.ActiveViewID(), database.QueryOptions{Now: now})
	var inProgRows []*database.Record
	for _, g := range grouped.Groups {
		if g.Label == "进行中" {
			inProgRows = g.Rows
			break
		}
	}
	if len(inProgRows) != 3 || inProgRows[len(inProgRows)-1].ID != createdInGroup.ID {
		t.Fatalf("expected new grouped record at end of 进行中 group, got %d rows (last=%v)", len(inProgRows), inProgRows)
	}
}

func TestTableThreeUngroupEntrances(t *testing.T) {
	st := buildTestStore(t)
	state, tt, _, _, _ := makeTester(t, st)

	groupByStatus := func() {
		t.Helper()
		vc := state.ActiveView().Clone()
		vc.Group = &database.GroupConfig{PropertyID: "prop_status", StatusBy: "option"}
		if err := st.UpdateView(vc); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}

	// Establish a focused table cell before testing ungroup entrances so we can
	// verify keyboard arrow navigation stays immediately usable after ungrouping.
	state.SetTableFocus(0, 0)
	tt.Frame()

	// Entrance 1: Toolbar composite pill ("分组 · 状态") + one-click clear "取消分组" (X) button.
	groupByStatus()
	if !tt.HasText("分组 · 状态") {
		t.Fatalf("expected toolbar active pill '分组 · 状态', texts=%v", tt.Texts())
	}
	clearBtn, ok := tt.AccessByRole(ui.RoleButton, "取消分组")
	if !ok {
		t.Fatalf("missing toolbar '取消分组' clear button, access=%v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: clearBtn.Bounds.X + clearBtn.Bounds.W/2, Y: clearBtn.Bounds.Y + clearBtn.Bounds.H/2})
	tt.Frame()
	tt.Frame()
	if v := state.ActiveView(); v == nil || v.Group != nil {
		t.Fatalf("expected toolbar clear button to remove grouping, got %#v", v.Group)
	}
	if !tt.HasText("分组") || tt.HasText("分组 · 状态") {
		t.Fatalf("expected toolbar pill reverted to '分组', texts=%v", tt.Texts())
	}
	if !state.TableHandle.Focused() {
		t.Fatalf("expected table grid focused after toolbar ungroup")
	}

	// Entrance 2: Column header glass menu ("取消分组" available on grouped column and any other column).
	groupByStatus()
	if err := tt.RightClick("状态"); err != nil {
		t.Fatalf("right click 状态 column header failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("取消分组") {
		t.Fatalf("expected '取消分组' in grouped column header menu, texts=%v", tt.Texts())
	}
	if err := tt.Click("取消分组"); err != nil {
		t.Fatalf("click '取消分组' in column menu failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if v := state.ActiveView(); v == nil || v.Group != nil {
		t.Fatalf("expected column menu '取消分组' to remove grouping, got %#v", v.Group)
	}
	if !state.TableHandle.Focused() {
		t.Fatalf("expected table grid focused after column menu ungroup")
	}

	// Also works when right-clicking a different column ("负责人") while grouped by 状态.
	groupByStatus()
	if err := tt.RightClick("负责人"); err != nil {
		t.Fatalf("right click 负责人 column header failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("取消分组"); err != nil {
		t.Fatalf("click '取消分组' from non-grouped column menu failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if v := state.ActiveView(); v == nil || v.Group != nil {
		t.Fatalf("expected non-grouped column menu '取消分组' to clear grouping, got %#v", v.Group)
	}

	// Entrance 3: Group config popover bottom "取消分组" button.
	groupByStatus()
	if err := tt.Click("分组 · 状态"); err != nil {
		t.Fatalf("click '分组 · 状态' to open group popover failed: %v", err)
	}
	tt.Frame()
	if !state.GroupOpen.Peek() {
		t.Fatalf("expected group popover open")
	}
	// Click the bottom "取消分组" button inside the popover (has visible text "取消分组", whereas toolbar X is icon-only).
	if err := tt.Click("取消分组"); err != nil {
		t.Fatalf("click popover '取消分组' button failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if v := state.ActiveView(); v == nil || v.Group != nil {
		t.Fatalf("expected popover '取消分组' button to clear grouping, got %#v", v.Group)
	}
	if state.GroupOpen.Peek() {
		t.Fatalf("expected group popover closed after ungrouping")
	}
	if !state.TableHandle.Focused() {
		t.Fatalf("expected table grid focused after popover ungroup")
	}
	prevCol := state.FocusCol
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if state.FocusCol != prevCol+1 {
		t.Fatalf("expected immediate KeyRight after popover ungroup to advance col from %d to %d, got %d", prevCol, prevCol+1, state.FocusCol)
	}

	// Verify focus ring follows the same record ID across grouping and ungrouping
	// even when the record moves to a different row index.
	// In flat order (design.md=0 已完成, plan.md=1 进行中, qa.md=2 未开始), focus "质量验收" (qa.md, flat row 2).
	if err := tt.Click("Carol"); err != nil {
		t.Fatalf("click Carol failed: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if state.FocusRecordID != "产品路线图/qa.md" || state.FocusRow != 2 {
		t.Fatalf("expected focus on qa.md at flat row 2, got id=%q row=%d", state.FocusRecordID, state.FocusRow)
	}
	// Group by status: 未开始 group is first, so qa.md moves from row 2 -> row 0.
	groupByStatus()
	tt.Frame()
	if state.FocusRecordID != "产品路线图/qa.md" || state.FocusRow != 0 {
		t.Fatalf("expected focus to follow qa.md to grouped row 0, got id=%q row=%d", state.FocusRecordID, state.FocusRow)
	}
	// Ungroup via toolbar X: qa.md returns to flat row 2 and focus follows it back to row 2.
	clearBtn2, ok := tt.AccessByRole(ui.RoleButton, "取消分组")
	if !ok {
		t.Fatalf("missing toolbar 取消分组 button")
	}
	tt.ClickAt(ui.Point{X: clearBtn2.Bounds.X + clearBtn2.Bounds.W/2, Y: clearBtn2.Bounds.Y + clearBtn2.Bounds.H/2})
	tt.Frame()
	tt.Frame()
	if state.FocusRecordID != "产品路线图/qa.md" || state.FocusRow != 2 {
		t.Fatalf("expected focus to follow qa.md back to flat row 2 after ungroup, got id=%q row=%d", state.FocusRecordID, state.FocusRow)
	}
	if !state.TableHandle.Focused() {
		t.Fatalf("expected table grid focused after ungroup with record tracking")
	}

	// Column menu sort & clear sort also preserve record tracking and restore grid focus.
	if err := tt.RightClick("权重"); err != nil {
		t.Fatalf("right click 权重 header failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("降序排序"); err != nil {
		t.Fatalf("click 降序排序 failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if state.FocusRecordID != "产品路线图/qa.md" || state.FocusRow != 0 {
		t.Fatalf("expected focus to follow qa.md (score=50) to row 0 under desc sort, got id=%q row=%d", state.FocusRecordID, state.FocusRow)
	}
	if !state.TableHandle.Focused() {
		t.Fatalf("expected table grid focused after column menu sort")
	}

	if err := tt.RightClick("权重"); err != nil {
		t.Fatalf("right click 权重 header for clear sort failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("清除排序"); err != nil {
		t.Fatalf("click 清除排序 failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if state.FocusRecordID != "产品路线图/qa.md" || state.FocusRow != 2 {
		t.Fatalf("expected focus to follow qa.md back to row 2 after clear sort, got id=%q row=%d", state.FocusRecordID, state.FocusRow)
	}
	if !state.TableHandle.Focused() {
		t.Fatalf("expected table grid focused after column menu clear sort")
	}
	colBeforeLeft := state.FocusCol
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if state.FocusCol != colBeforeLeft-1 {
		t.Fatalf("expected immediate KeyLeft after clear sort to move col from %d to %d, got %d", colBeforeLeft, colBeforeLeft-1, state.FocusCol)
	}
}

func TestIssue418TableUXSnapshot(t *testing.T) {
	dir := os.Getenv("ARCMD_SNAPSHOT")
	if dir == "" {
		t.Skip("set ARCMD_SNAPSHOT to render Issue #418 table UX screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	st := buildTestStore(t)
	state, tt, _, _, _ := makeTester(t, st)

	// 1. Blue cell focus ring after Enter commit + arrow key navigation.
	if err := tt.Click("Alice"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	saveDBViewSnapshot(t, filepath.Join(dir, "issue418-focus-ring.png"), tt)

	// 2. Grouped view: toolbar "分组 · 状态 | ×" pill + column header glass menu "取消分组".
	vc := state.ActiveView().Clone()
	vc.Group = &database.GroupConfig{PropertyID: "prop_status", StatusBy: "option"}
	if err := st.UpdateView(vc); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.RightClick("状态"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	saveDBViewSnapshot(t, filepath.Join(dir, "issue418-ungroup-colmenu.png"), tt)

	// 3. Group config popover with bottom "取消分组" button.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if err := tt.Click("分组 · 状态"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	saveDBViewSnapshot(t, filepath.Join(dir, "issue418-ungroup-popover.png"), tt)
}

// TestTableNewRecordScrollsIntoView checks that a record made in a table
// longer than its window is shown and takes the name typed next.
func TestTableNewRecordScrollsIntoView(t *testing.T) {
	root := t.TempDir()
	db := database.NewDefault("长表", database.SourceConfig{Type: database.SourceFolder})
	raw, err := database.EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root, "长表.db.md", raw); err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		name := fmt.Sprintf("长表/r%02d.md", i)
		if err := vault.Write(root, name, fmt.Sprintf("# 记录 %02d\n", i)); err != nil {
			t.Fatal(err)
		}
	}
	st, err := database.Open(root, "长表.db.md", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, from := range []string{"top", "scrolled"} {
		state, tt, _, _, _ := makeTester(t, st)
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
		if from == "scrolled" {
			tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 300)
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
		}
		before := len(st.Records())
		if err := tt.Click("+ 新建"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
		first, last := state.RowScroll.Visible()
		if last < before {
			t.Fatalf("from %s: the new record is row %d, the table shows %d to %d", from, before, first, last)
		}
		title := "新的一条 " + from
		tt.Type(title)
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		records := st.Records()
		if len(records) != before+1 {
			t.Fatalf("from %s: %d records became %d", from, before, len(records))
		}
		if !slices.ContainsFunc(records, func(r *database.Record) bool { return r.Title == title }) {
			t.Fatalf("from %s: the typed name is lost", from)
		}
	}
}

// TestNewRecordNameIsTypedOver checks in each view that what is typed right after
// making a record is its name, not an addition to the name it was given.
func TestNewRecordNameIsTypedOver(t *testing.T) {
	for _, kind := range []database.ViewType{
		database.ViewTable, database.ViewBoard, database.ViewCalendar, database.ViewList, database.ViewGallery, database.ViewTimeline,
	} {
		t.Run(string(kind), func(t *testing.T) {
			st := buildTestStore(t)
			view := database.ViewConfig{ID: "view_new", Name: "新视图", Type: kind}
			if err := st.AddView(view, true); err != nil {
				t.Fatal(err)
			}
			state, tt, _, created, _ := makeTester(t, st)
			state.SetActiveView("view_new")
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			button := "+ 新建"
			if kind == database.ViewCalendar {
				button = "快速新建日程" // the other one gives it no day to show it on
			}
			if err := tt.Click(button); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			if len(*created) != 1 {
				t.Fatalf("%d records were made", len(*created))
			}
			tt.Type("新名字")
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if got := st.Record((*created)[0].ID); got == nil || got.Title != "新名字" {
				t.Fatalf("the record is called %q", got.Title)
			}
		})
	}
}
