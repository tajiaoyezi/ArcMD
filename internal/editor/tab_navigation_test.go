package editor

import (
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
)

const tabNavigationDoc = "before\n\n| A | B |\n|---|---|\n| 中文 | 😀x |\n\nafter"

func TestTabTableBoundaries(t *testing.T) {
	e, tt := newTester(tabNavigationDoc)
	focus(e, tt)
	cells := e.Doc.Leaves()
	e.SetSelection(cells[1].Start, cells[1].Start)
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyTab)
	if e.Caret != cells[1].Start || e.Anchor != e.Caret {
		t.Fatal("Shift+Tab left the first cell")
	}
	for _, want := range []string{"B", "中文", "😀x"} {
		tt.Key(0, ui.KeyTab)
		if got := e.SelectedText(); got != want {
			t.Fatalf("selected %q, want %q", got, want)
		}
	}
	tt.Key(0, ui.KeyTab)
	if len(e.Doc.Blocks[1].Children) != 3 || e.Caret != e.Doc.Leaves()[5].Start || e.Anchor != e.Caret {
		t.Fatal("expected caret in new row before trailing paragraph")
	}
	tt.Key(ui.Shift, ui.KeyTab)
	if e.SelectedText() != "😀x" {
		t.Fatal("Shift+Tab did not return to previous row")
	}
}

func TestTabOutsideTable(t *testing.T) {
	e, tt := newTester(tabNavigationDoc)
	focus(e, tt)
	for _, i := range []int{0, 5} {
		leaf := e.Doc.Leaves()[i]
		before := leaf.Block.Text()
		e.SetSelection(leaf.End, leaf.End)
		tt.Frame()
		tt.Key(0, ui.KeyTab)
		if got := e.Doc.Leaves()[i].Block.Text(); got != before+"\t" {
			t.Fatalf("paragraph Tab: %q", got)
		}
		tt.Key(ui.Shift, ui.KeyTab)
		if got := e.Doc.Leaves()[i].Block.Text(); got != before {
			t.Fatalf("paragraph Shift+Tab: %q", got)
		}
		e.SetSelection(leaf.End, leaf.Start)
		tt.Frame()
		tt.Key(0, ui.KeyTab)
		if e.Doc.Leaves()[i].Block.Indent != 1 || e.SelectedText() != before {
			t.Fatal("Tab lost reverse selection or failed to indent")
		}
		tt.Key(ui.Shift, ui.KeyTab)
		if e.Doc.Leaves()[i].Block.Indent != 0 || e.SelectedText() != before {
			t.Fatal("Shift+Tab failed to restore paragraph")
		}
	}
}

func TestModifiedTabPreservesDocument(t *testing.T) {
	for _, mods := range []ui.Modifiers{ui.Ctrl, ui.Alt, ui.Cmd, ui.Ctrl | ui.Shift} {
		for _, i := range []int{0, 4} {
			e, tt := newTester(tabNavigationDoc)
			focus(e, tt)
			at := e.Doc.Leaves()[i].End
			e.SetSelection(at, at)
			tt.Frame()
			before := e.Text()
			tt.Key(mods, ui.KeyTab)
			if e.Text() != before || e.Caret != at || e.Anchor != at {
				t.Errorf("mods=%v leaf=%d changed text or selection", mods, i)
			}
		}
	}
}

func TestTableTabReadOnly(t *testing.T) {
	e, tt := newTester(tabNavigationDoc)
	focus(e, tt)
	e.ReadOnly = true
	at := e.Doc.Leaves()[3].Start
	e.SetSelection(at, at)
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	if e.SelectedText() != "😀x" {
		t.Fatal("read-only navigation failed")
	}
	tt.Key(0, ui.KeyTab)
	if len(e.Doc.Blocks[1].Children) != 2 || e.SelectedText() != "😀x" {
		t.Fatal("read-only Tab moved past the last cell or added a row")
	}
}

func TestTableTabThenKeyboardReselect(t *testing.T) {
	e, tt := newTester(tabNavigationDoc)
	focus(e, tt)
	at := e.Doc.Leaves()[2].End
	e.SetSelection(at, at)
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyLeft)
	tt.Key(ui.Shift, ui.KeyRight)
	tt.Key(ui.Shift, ui.KeyRight)
	tt.Frame()
	if _, ok := tt.Find("加粗"); !ok || e.SelectedText() != "中文" {
		t.Fatal("manual keyboard selection inherited Tab suppression")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyTab)
	if !e.tableCellSel.ok || e.tableCellSel.cellID != e.Doc.Leaves()[4].Block.ID {
		t.Fatal("whole-cell Tab must keep cell selection mode")
	}
}

func TestTableTabDuringComposition(t *testing.T) {
	e, tt := newTester(tabNavigationDoc)
	focus(e, tt)
	at := e.Doc.Leaves()[2].End
	e.SetSelection(at, at)
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	e.SetMarkedText(nil, "拼", ui.TextInputRange{Start: 1, End: 1})
	tt.Frame()
	before := e.Selection()
	for _, mods := range []ui.Modifiers{0, ui.Shift} {
		tt.Key(mods, ui.KeyTab)
		if _, ok := e.MarkedRange(); !ok || e.Selection() != before {
			t.Fatal("Tab moved selection during IME composition")
		}
	}
}

func TestTableTabSkipsMergedCells(t *testing.T) {
	e, tt := newTester(tabNavigationDoc)
	focus(e, tt)
	table := e.Doc.Blocks[1]
	e.Engine.MergeCells(table.ID, document.CellRange{Row0: 0, Col0: 0, Row1: 0, Col1: 1})
	e.sync()
	e.invalidate()
	merged := e.Doc.Leaves()[1]
	e.SetSelection(merged.End, merged.End)
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	if e.SelectedText() != "中文" {
		t.Fatal("Tab did not skip covered cell")
	}
	tt.Key(ui.Shift, ui.KeyTab)
	if e.Anchor != merged.Start || e.Caret != merged.End {
		t.Fatal("Shift+Tab did not select merged content")
	}
}

func TestTableTabClipboardAndDeletion(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  ui.Key
		mods ui.Modifiers
		want string
	}{
		{"paste", ui.KeyV, ui.Cmd, "替换"},
		{"cut", ui.KeyX, ui.Cmd, ""},
		{"backspace", ui.KeyBackspace, 0, ""},
		{"delete", ui.KeyDelete, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, tt := newTester(tabNavigationDoc)
			focus(e, tt)
			before := e.Text()
			at := e.Doc.Leaves()[2].End
			e.SetSelection(at, at)
			tt.Frame()
			tt.Key(0, ui.KeyTab)
			tt.Key(ui.Cmd, ui.KeyC)
			if tt.Clipboard() != "中文" || e.SelectedText() != "中文" {
				t.Fatal("copy changed selection or included adjacent cells")
			}
			tt.SetClipboard("替换")
			tt.Key(tc.mods, tc.key)
			if tc.key == ui.KeyX && tt.Clipboard() != "中文" {
				t.Fatal("cut included adjacent cells")
			}
			cells := e.Doc.Leaves()
			if len(cells) != 6 || cells[2].Block.Text() != "B" || cells[3].Block.Text() != tc.want || cells[4].Block.Text() != "😀x" {
				t.Fatalf("unexpected table after edit: %q", e.Text())
			}
			tt.Key(ui.Cmd, ui.KeyZ)
			if e.Text() != before {
				t.Fatalf("undo did not restore table: %q", e.Text())
			}
		})
	}
}

func TestTabAcrossParagraphAndTable(t *testing.T) {
	for _, pair := range [][2]int{{0, 4}, {4, 0}, {5, 1}, {1, 5}} {
		e, tt := newTester(tabNavigationDoc)
		focus(e, tt)
		cells := e.Doc.Leaves()
		paragraph := 0
		if pair[0] == 5 || pair[1] == 5 {
			paragraph = 5
		}
		a, z := cells[pair[0]].Start, cells[pair[1]].End
		if pair[0] > pair[1] {
			a, z = cells[pair[0]].End, cells[pair[1]].Start
		}
		e.SetSelection(a, z)
		tt.Frame()
		old := e.Text()
		for _, mods := range []ui.Modifiers{0, ui.Shift} {
			tt.Key(mods, ui.KeyTab)
			tt.Frame()
			want := 1
			if mods == ui.Shift {
				want = 0
			}
			if e.Text() != old || e.Anchor != a || e.Caret != z || e.Doc.Leaves()[paragraph].Block.Indent != want {
				t.Errorf("selection %v mods=%v: got %d..%d, want %d..%d with indent %d", pair, mods, e.Anchor, e.Caret, a, z, want)
				break
			}
		}
	}
}

func TestTabLongTableScroll(t *testing.T) {
	e, tt := newTester("| A | B |\n|---|---|\n" + strings.Repeat("| left | right |\n", 100))
	focus(e, tt)
	leaves := e.Doc.Leaves()
	e.SetSelection(0, 0)
	tt.Frame()
	check := func(i int) {
		t.Helper()
		for range 24 {
			tt.Advance(time.Second / 60)
		}
		r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: e.Caret, End: e.Caret})
		if !ok || e.Caret != e.Doc.Leaves()[i].End || r.Y < e.Scroll.Y()-1 || r.Y+r.H > e.Scroll.Y()+e.viewport+1 {
			t.Fatalf("cell %d: caret=%d y=%v..%v viewport=%v..%v", i, e.Caret, r.Y, r.Y+r.H, e.Scroll.Y(), e.Scroll.Y()+e.viewport)
		}
	}
	for i := 1; i < len(leaves); i++ {
		tt.Key(0, ui.KeyTab)
		if i%50 == 0 || i == len(leaves)-1 {
			check(i)
		}
	}
	tt.Key(0, ui.KeyTab)
	check(len(leaves))
	for i := len(leaves) - 1; i >= 0; i-- {
		tt.Key(ui.Shift, ui.KeyTab)
		if i%50 == 0 {
			check(i)
		}
	}
}

func TestTabRichCellReplacement(t *testing.T) {
	e, tt := newTester("| A | 图片 | 公式 | 链接 |\n|---|---|---|---|\n| 开始 | 前![图](assets/a.png)后 | $x^2$ | [查看](https://example.org) |")
	focus(e, tt)
	cells := e.Doc.Leaves()
	if !strings.Contains(cells[5].Block.Text(), document.InlineImagePlaceholder) || cells[6].Block.Text() != "$x^2$" || cells[7].Block.Runs[0].Style.Link == "" {
		t.Fatalf("invalid fixture: %s", e.Text())
	}
	before := ExportMarkdown(e.Doc)
	for i := 5; i <= 7; i++ {
		e.SetSelection(cells[i-1].Start, cells[i-1].End)
		tt.Frame()
		tt.Key(0, ui.KeyTab)
		if e.Anchor != cells[i].Start || e.Caret != cells[i].End || ExportMarkdown(e.Doc) != before {
			t.Fatalf("navigation changed rich cell %d", i)
		}
		tt.Type("新")
		if got := e.Doc.Leaves()[i].Block.Text(); got != "新" {
			t.Fatalf("cell %d replaced with %q", i, got)
		}
		tt.Key(ui.Cmd, ui.KeyZ)
		if ExportMarkdown(e.Doc) != before {
			t.Fatalf("undo lost rich content: %s", ExportMarkdown(e.Doc))
		}
	}
}

func TestTabAfterIMECommitOrCancel(t *testing.T) {
	for _, action := range []string{"commit", "cancel"} {
		t.Run(action, func(t *testing.T) {
			e, tt := newTester(tabNavigationDoc)
			focus(e, tt)
			at := e.Doc.Leaves()[2].End
			e.SetSelection(at, at)
			tt.Frame()
			tt.Key(0, ui.KeyTab)
			tt.Compose("pin", 3)
			tt.Compose("pinyin", 6)
			if _, ok := e.MarkedRange(); !ok {
				t.Fatal("expected composing text")
			}
			want := "中文"
			if action == "commit" {
				tt.Type("拼音")
				want = "拼音"
			} else {
				tt.Key(0, ui.KeyEscape)
				tt.Compose("", 0)
			}
			if got := e.Doc.Leaves()[3].Block.Text(); got != want || e.Composing() {
				t.Fatalf("after %s: %q, composing=%v", action, got, e.Composing())
			}
			tt.Key(0, ui.KeyTab)
			if e.SelectedText() != "😀x" {
				t.Fatalf("Tab after %s selected %q", action, e.SelectedText())
			}
		})
	}
}

func TestTableTabArrowCaret(t *testing.T) {
	for _, tc := range []struct {
		name string
		from int
		mods ui.Modifiers
		key  ui.Key
	}{
		{"forward-left", 3, 0, ui.KeyLeft},
		{"forward-right", 3, 0, ui.KeyRight},
		{"backward-left", 5, ui.Shift, ui.KeyLeft},
		{"backward-right", 5, ui.Shift, ui.KeyRight},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, tt := newTester("| 姓名 | 城市 | 职业 |\n|---|---|---|\n| 张三 | 杭州 | 作者 |")
			focus(e, tt)
			cells := e.Doc.Leaves()
			from, city := cells[tc.from], cells[4]
			e.SetSelection(from.End, from.End)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.Key(tc.mods, ui.KeyTab)
			if e.SelectedText() != "杭州" {
				t.Fatal("expected city selection")
			}
			tt.Key(0, tc.key)
			tt.Frame()
			want := city.Start
			if tc.key == ui.KeyRight {
				want = city.End
			}
			g := e.motion.caret
			if e.Anchor != want || e.Caret != want || !g.ok || g.gliding || g.current != g.target {
				t.Fatalf("selection %d..%d want %d, first frame %v target %v", e.Anchor, e.Caret, want, g.current, g.target)
			}
		})
	}
}

func TestManualCellSelectionKeepsCaretGlide(t *testing.T) {
	e, tt := newTester(tabNavigationDoc)
	focus(e, tt)
	cell := e.Doc.Leaves()[3]
	e.SetSelection(cell.Start, cell.Start)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Key(ui.Shift, ui.KeyRight)
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if e.Caret != cell.Start+1 || !e.motion.caret.gliding {
		t.Fatal("manual selection lost normal caret glide")
	}
}
