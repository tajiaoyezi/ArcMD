package editor

import (
	"fmt"
	"strings"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// mountMap shows only the map of a new editor, as the dock does while the
// writing surface is elsewhere.
func mountMap(t *testing.T, md string) (*Editor, *MindMap, *ui.Tester) {
	t.Helper()
	ed := New(md)
	m := &MindMap{}
	opts := Options{Theme: ui.LightTheme()}
	tt := ui.NewTester(func() {
		opts.Theme = ui.Current().Theme()
		m.View(ed, opts, 900, nil, false, func(bool) {}, "", nil)
	}, 900, 700)
	for range 4 {
		tt.Frame()
	}
	return ed, m, tt
}

func blockWithText(t *testing.T, ed *Editor, text string) string {
	t.Helper()
	for _, b := range ed.Doc.Blocks {
		if strings.Contains(blockPlainText(b), text) {
			return b.ID
		}
	}
	t.Fatalf("no block with %q", text)
	return ""
}

const xmindSample = "# 项目计划\n\n## 设计阶段\n- 架构拆分\n  - 网关模块\n\n## 开发阶段\n- 网关压测\n- 灰度发布"

// Clicking a node keeps the focus in the map, so the map has to answer
// Cmd+Z and Shift+Cmd+Z itself, as typed, not through Editor.Undo.
func TestMapNodeUndoRedoKeys(t *testing.T) {
	ed, _, tt := mountMap(t, xmindSample)
	if err := tt.Click("灰度发布"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyDelete)
	if strings.Contains(ExportMarkdown(ed.Doc), "灰度发布") {
		t.Fatal("Delete did not remove the branch")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	if !strings.Contains(ExportMarkdown(ed.Doc), "灰度发布") {
		t.Fatal("Cmd+Z with a map node focused did not undo the delete")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	if strings.Contains(ExportMarkdown(ed.Doc), "灰度发布") {
		t.Fatal("Shift+Cmd+Z with the map focused did not redo the delete")
	}
	tt.Key(ui.Cmd, ui.KeyZ)

	// The search field keeps Cmd+Z for its own text.
	if err := tt.Click("查找节点"); err != nil {
		t.Fatal(err)
	}
	tt.Type("网关")
	rev := ed.Revision()
	tt.Key(ui.Cmd, ui.KeyZ)
	if ed.Revision() != rev {
		t.Fatal("Cmd+Z in the node search field undid a document edit")
	}
}

// After a delete the focus moves to the next node, so key repeat must not
// go on deleting.
func TestMapNodeDeleteIgnoresKeyRepeat(t *testing.T) {
	ed, m, tt := mountMap(t, xmindSample)
	id := blockWithText(t, ed, "网关压测")
	if err := tt.Click("网关压测"); err != nil {
		t.Fatal(err)
	}
	before := len(ed.Doc.Blocks)
	for _, key := range []ui.Key{ui.KeyDelete, ui.KeyBackspace} {
		if !m.handleNodeKey(ed, id, ui.KeyEvent{Key: key, Repeat: true}) {
			t.Fatalf("repeated %v was passed on", key)
		}
	}
	if len(ed.Doc.Blocks) != before {
		t.Fatalf("held Delete removed branches: %d blocks, want %d", len(ed.Doc.Blocks), before)
	}
	tt.Key(0, ui.KeyDelete)
	if len(ed.Doc.Blocks) != before-1 {
		t.Fatalf("a single Delete left %d blocks, want %d", len(ed.Doc.Blocks), before-1)
	}
}

// Document.Validate accepts indents up to 12, so a child of a node at 12
// cannot be added; saving would fail otherwise.
func TestMapAddChildStopsAtMaxIndent(t *testing.T) {
	for _, kind := range []string{"bullet", "paragraph"} {
		t.Run(kind, func(t *testing.T) {
			ed, m, tt := mountMap(t, "# 根\n\n深层节点")
			var notes []string
			m.SetActions(MapActions{Notify: func(s string) { notes = append(notes, s) }})
			id := blockWithText(t, ed, "深层节点")
			ed.Engine.Edit(func() {
				b := ed.blockByID(id)
				b.Kind, b.Indent = kind, mapMaxIndent
			})
			ed.sync()
			tt.Frame()
			tt.Frame()
			if err := tt.Click("深层节点"); err != nil {
				t.Fatal(err)
			}
			before := len(ed.Doc.Blocks)
			tt.Key(0, ui.KeyTab)
			if m.addChildNode(ed, id, "todo") {
				t.Fatal("added a sub-task past the maximum indent")
			}
			if len(ed.Doc.Blocks) != before {
				t.Fatalf("Tab at the maximum indent added a node: %d blocks, want %d", len(ed.Doc.Blocks), before)
			}
			if err := ed.Doc.Validate(); err != nil {
				t.Fatalf("document no longer saves: %v", err)
			}
			if len(notes) == 0 {
				t.Fatal("no notice said why the node was not added")
			}
		})
	}
}

// A node reached with Tab passes Tab on; only a node picked with a click or
// the arrow keys adds a child with it.
func TestMapTabOnlyAddsOnPickedNode(t *testing.T) {
	ed, _, tt := mountMap(t, xmindSample)
	before := len(ed.Doc.Blocks)
	if err := tt.Focus("设计阶段"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyTab)
	if len(ed.Doc.Blocks) != before {
		t.Fatal("Tab on a node reached by focus traversal added a child")
	}
	if tt.Focused("设计阶段") {
		t.Fatal("Tab did not move the focus on")
	}

	// An arrow key picks the node it lands on.
	if err := tt.Focus("设计阶段"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.Focused("架构拆分") {
		t.Fatal("Right did not move to the first child")
	}
	tt.Key(0, ui.KeyTab)
	if len(ed.Doc.Blocks) != before+1 {
		t.Fatalf("Tab after an arrow key: %d blocks, want %d", len(ed.Doc.Blocks), before+1)
	}
	tt.Key(ui.Cmd, ui.KeyZ)

	// A click picks the node until it loses the focus.
	if err := tt.Click("开发阶段"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Focus("设计阶段"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Focus("开发阶段"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyTab)
	if len(ed.Doc.Blocks) != before {
		t.Fatal("Tab added a child on a node the focus had left and come back to")
	}
	if err := tt.Click("开发阶段"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyTab)
	if len(ed.Doc.Blocks) != before+1 {
		t.Fatalf("Tab after a click: %d blocks, want %d", len(ed.Doc.Blocks), before+1)
	}
}

// Siblings in the map need not be siblings in the document; a move that
// would change a node's level is refused.
func TestMapMoveBranchKeepsLevels(t *testing.T) {
	cases := []struct {
		name, md, node string
		dir            int
	}{
		{"intro paragraph past a heading", "# Root\n\nIntro paragraph\n\n## A\n\nText under A", "Intro paragraph", 1},
		{"heading past a shallower sibling", "# Root\n\n### Deep\n\n## B\n\n### Under B", "Deep", 1},
		{"heading before a deeper sibling", "# Root\n\n### Deep\n\n## B\n\n### Under B", "B", -1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ed, m, tt := mountMap(t, c.md)
			if err := tt.Click(c.node); err != nil {
				t.Fatal(err)
			}
			id := blockWithText(t, ed, c.node)
			if m.canMoveBranch(ed, id, c.dir) {
				t.Fatal("the context menu would offer the move")
			}
			before := ExportMarkdown(ed.Doc)
			key := ui.KeyDown
			if c.dir < 0 {
				key = ui.KeyUp
			}
			tt.Key(ui.Alt, key)
			if got := ExportMarkdown(ed.Doc); got != before {
				t.Fatalf("Alt+arrow changed a level:\n%s", got)
			}
		})
	}

	// Real siblings still move.
	ed, _, tt := mountMap(t, xmindSample)
	if err := tt.Click("网关压测"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Alt, ui.KeyDown)
	md := ExportMarkdown(ed.Doc)
	if strings.Index(md, "灰度发布") > strings.Index(md, "网关压测") {
		t.Fatalf("Alt+Down did not swap list siblings:\n%s", md)
	}
}

// With a branch focused, Enter on its root adds a child the view shows.
func TestMapEnterOnFocusedBranchRootAddsChild(t *testing.T) {
	ed, m, tt := mountMap(t, xmindSample)
	root := blockWithText(t, ed, "设计阶段")
	m.setFocusRoot(root)
	m.refresh()
	tt.Frame()
	tt.Frame()
	if err := tt.Click("设计阶段"); err != nil {
		t.Fatal(err)
	}
	before := len(ed.Doc.Blocks)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(ed.Doc.Blocks) != before+1 {
		t.Fatalf("Enter on the focused root: %d blocks, want %d", len(ed.Doc.Blocks), before+1)
	}
	added := ed.Engine.LeafAt(ed.Caret).Owner
	viewRoot, items, _ := m.viewTree()
	if viewRoot.ID != root {
		t.Fatalf("the branch lost its focus: view root %q", viewRoot.ID)
	}
	found := false
	for _, it := range items {
		found = found || it.ID == added
	}
	if !found {
		t.Fatal("the new node is outside the focused branch")
	}
}

// Node search reads whole blocks, not the excerpt a node shows.
func TestMapSearchMatchesFullBlockText(t *testing.T) {
	long := strings.Repeat("前文内容很长", 16) + " gateway " + strings.Repeat("后文", 40)
	md := "# 根\n\n" + long + "\n\n- " + strings.Repeat("列表", 50) + "末尾关键词\n\n| 列一 | 列二 |\n| --- | --- |\n| a | 表格深处 |"
	ed, m, tt := mountMap(t, md)
	for _, it := range m.items {
		if strings.Contains(it.Text, "gateway") || strings.Contains(it.Text, "末尾关键词") {
			t.Fatalf("the excerpt already holds the query; the test proves nothing: %q", it.Text)
		}
	}
	if err := tt.Click("查找节点"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct{ query, block string }{
		{"GATEWAY", "gateway"},
		{"末尾关键词", "末尾关键词"},
		{"表格深处", "表格深处"},
	} {
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Type(q.query)
		tt.Frame()
		want := ""
		for _, b := range ed.Doc.Blocks {
			if strings.Contains(blockPlainText(b), q.block) {
				want = b.ID
			}
		}
		if len(m.searchMatches) != 1 || m.searchMatches[0] != want {
			t.Fatalf("search %q matched %v; want [%s]", q.query, m.searchMatches, want)
		}
	}
}

// The fold button follows the tree: it is there when a small map opens,
// and it changes when a node's own toggle folds a branch.
func TestMapFoldButtonFollowsTree(t *testing.T) {
	_, m, tt := mountMap(t, xmindSample)
	if _, ok := tt.Find("折叠分支"); !ok {
		t.Fatal("no Collapse Branches button when the map opened")
	}
	if err := tt.Click("设计阶段"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if !m.tree.HasFolded() {
		t.Fatal("Space did not fold the branch")
	}
	if _, ok := tt.Find("全部展开"); !ok {
		t.Fatal("the fold button did not change to Expand All after a node folded")
	}
}

// Undo and redo can remove the focused node. The focus moves to a node that
// is left, so the map still answers the next Cmd+Z.
func TestMapHistoryKeepsFocusInMap(t *testing.T) {
	ed, m, tt := mountMap(t, xmindSample)
	click := func() {
		t.Helper()
		for range 60 {
			tt.Advance(16 * time.Millisecond)
		}
		if err := tt.Click("灰度发布"); err != nil {
			t.Fatal(err)
		}
	}
	has := func() bool { return strings.Contains(ExportMarkdown(ed.Doc), "灰度发布") }
	click()
	tt.Key(0, ui.KeyDelete)
	tt.Key(ui.Cmd, ui.KeyZ)
	click()
	for i := range 3 {
		tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
		tt.Frame()
		if has() {
			t.Fatalf("round %d: Shift+Cmd+Z did not redo the delete", i)
		}
		if m.focusedNode == "" {
			t.Fatalf("round %d: no node has the focus after redo removed it", i)
		}
		tt.Key(ui.Cmd, ui.KeyZ)
		tt.Frame()
		if !has() {
			t.Fatalf("round %d: Cmd+Z did nothing after the focused node vanished", i)
		}
	}
}

// Enter on a block that is neither a heading nor a list item adds an empty
// paragraph. The map leaves out empty paragraphs, but shows this one until
// the caret leaves it.
func TestMapEnterShowsEmptySibling(t *testing.T) {
	for name, md := range map[string]string{
		"paragraph": "节点文字",
		"quote":     "> 节点文字",
		"code":      "```go\n节点文字\n```",
		"callout":   "> [!NOTE]\n> 节点文字",
	} {
		t.Run(name, func(t *testing.T) {
			ed, m, tt := mountMap(t, "# 根\n\n## 甲\n\n"+md+"\n\n## 乙")
			id := ed.Doc.Blocks[2].ID
			depth := m.items[m.itemIndex[id]].Depth
			m.selected, m.focusID = id, id
			m.refresh()
			tt.Frame()
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			added := ed.Engine.LeafAt(ed.Caret).Owner
			if added == id || ed.blockByID(added).Kind != "paragraph" {
				t.Fatal("Enter did not add a paragraph")
			}
			idx := m.itemIndex[added]
			if idx < 0 {
				t.Fatal("the new node is not in the map")
			}
			if got := m.items[idx].Depth; got != depth {
				t.Fatalf("the new node is at depth %d, want its sibling's %d", got, depth)
			}
			if m.selected != added {
				t.Fatal("the new node is not selected")
			}
			if err := ed.Doc.Validate(); err != nil {
				t.Fatal(err)
			}

			// Left empty, it goes once the caret is elsewhere.
			ed.revealBlock(id, false)
			m.refresh()
			tt.Frame()
			if m.itemIndex[added] != -2 {
				t.Fatal("the abandoned empty paragraph is still a node")
			}
		})
	}
}

// Only blocks that can own others take a child; on the rest it would land
// beside them, so Tab refuses with a notice and keeps the focus.
func TestMapChildOnlyOnOwningBlocks(t *testing.T) {
	for _, c := range []struct {
		name, md string
		owns     bool
	}{
		{"quote", "> 节点文字", false},
		{"code", "```go\n节点文字\n```", false},
		{"callout", "> [!NOTE]\n> 节点文字", false},
		{"table", "| 节点文字 | 列 |\n| --- | --- |\n| 1 | 2 |", false},
		{"paragraph", "节点文字", true},
		{"task", "- [ ] 节点文字", true},
		{"toggle", "<details open>\n<summary>节点文字</summary>\n\n折叠内容\n\n</details>", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			ed, m, tt := mountMap(t, "# 根\n\n## 甲\n\n"+c.md+"\n\n## 乙")
			var notes []string
			m.SetActions(MapActions{Notify: func(s string) { notes = append(notes, s) }})
			id := ed.Doc.Blocks[2].ID
			depth := m.items[m.itemIndex[id]].Depth
			before := len(ed.Doc.Blocks)
			if m.canAddChild(ed, id) != c.owns {
				t.Fatalf("canAddChild = %v, want %v", !c.owns, c.owns)
			}
			// An arrow key picks a node, so Tab is its "add child".
			m.selected, m.focusID = id, id
			m.refresh()
			tt.Frame()
			m.keyNode = id
			tt.Key(0, ui.KeyTab)
			tt.Frame()
			if !c.owns {
				if len(ed.Doc.Blocks) != before || len(notes) != 1 || m.focusedNode != id {
					t.Fatalf("Tab: blocks %d -> %d, notices %q, focus %q", before, len(ed.Doc.Blocks), notes, m.focusedNode)
				}
				return
			}
			added := ed.Engine.LeafAt(ed.Caret).Owner
			if len(ed.Doc.Blocks) != before+1 || m.itemIndex[added] < 0 {
				t.Fatal("Tab did not add a visible node")
			}
			if got := m.items[m.itemIndex[added]].Depth; got != depth+1 {
				t.Fatalf("the child is at depth %d, want %d", got, depth+1)
			}
		})
	}
}

// A toggle owns its content in the map as in the document, so a sibling goes
// after the content and deleting the branch takes the content along.
func TestMapToggleOwnsContent(t *testing.T) {
	const md = "# 根\n\n<details open>\n<summary>折叠标题</summary>\n\n折叠内容\n\n</details>\n\n结尾"
	ed, m, _ := mountMap(t, md)
	toggle, content := blockWithText(t, ed, "折叠标题"), blockWithText(t, ed, "折叠内容")
	if a, b := m.items[m.itemIndex[toggle]].Depth, m.items[m.itemIndex[content]].Depth; b != a+1 {
		t.Fatalf("toggle at depth %d, its content at %d", a, b)
	}
	m.addSiblingNode(ed, toggle)
	if i := blockIndexByID(ed.Doc.Blocks, content); i != 2 {
		t.Fatalf("the sibling separated the toggle from its content (now at %d)", i)
	}
	ed.Undo()
	m.sync(ed, Options{Theme: ui.LightTheme()})
	m.deleteBranch(ed, toggle)
	if got := ExportMarkdown(ed.Doc); strings.Contains(got, "折叠内容") || !strings.Contains(got, "结尾") {
		t.Fatalf("deleting the toggle's branch left:\n%s", got)
	}
}

// "Add Child Task" makes a task the document model knows, so it still saves.
func TestMapAddChildTaskIsValid(t *testing.T) {
	for _, node := range []string{"项目计划", "设计阶段", "架构拆分"} {
		ed, m, _ := mountMap(t, xmindSample)
		if !m.addChildNode(ed, blockWithText(t, ed, node), "todo") {
			t.Fatalf("%s: no task added", node)
		}
		if err := ed.Doc.Validate(); err != nil {
			t.Fatalf("%s: document no longer saves: %v", node, err)
		}
		if kind := ed.Engine.LeafAt(ed.Caret).Block.Kind; kind != "task" {
			t.Fatalf("%s: added a %q block, want a task", node, kind)
		}
	}
}

// A match in a folded branch opens it as its dot does: the branch stays where
// it is on the screen if the match has room there.
func TestMapSearchOpensBranchInPlace(t *testing.T) {
	for _, bothSides := range []bool{false, true} {
		for _, name := range []string{"Branch 1", "Branch 4"} {
			_, m, tt := mapTester(branchedMap(), bothSides, 1100, 720, name)
			m.pan(-20, 30)
			tt.Advance(time.Second)
			was := mapNode(t, tt, name)
			left := was.X < mapNode(t, tt, "Root").X
			m.OpenSearch()
			tt.Frame()
			twig := "Twig " + strings.TrimPrefix(name, "Branch ") + "-2"
			tt.Type(twig)
			tt.Advance(time.Second)
			mapNode(t, tt, twig)
			if now := mapNode(t, tt, name); !sameSpot(was, now, left) {
				t.Errorf("both sides %v: %s moved from %v to %v as search opened it", bothSides, name, was, now)
			}
		}
	}
}

// What a search finds is in view, also in a branch that was never open, whose
// nodes have only estimated sizes.
func TestMapSearchShowsMatchInUnmeasuredBranch(t *testing.T) {
	var b strings.Builder
	b.WriteString("# 项目计划\n")
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&b, "\n## 阶段 %d\n\n- 模块 %d\n  - 子项 %d\n    - 目标%d号\n  - 其他 %d\n- 说明 %d\n", i, i, i, i, i, i)
	}
	for _, bothSides := range []bool{false, true} {
		for _, match := range []string{"目标1号", "目标30号", "目标60号"} {
			ed, m, tt := mapTester(b.String(), bothSides, 640, 700)
			m.CollapseBranches()
			m.refresh()
			tt.Advance(time.Second)
			m.OpenSearch()
			tt.Frame()
			// In one go, as an input method commits it.
			m.searchQuery = match
			root, items, _ := m.viewTree()
			m.refreshSearchMatches(ed, root, items)
			m.jumpToSearchMatch(ed, items)
			m.refresh()
			tt.Advance(time.Second)
			r := m.tree.Target
			x, y := m.panX+r.X*m.zoom, m.panY+r.Y*m.zoom
			if x < 0 || y < 0 || x+r.W*m.zoom > m.viewW || y+r.H*m.zoom > m.viewH {
				t.Errorf("both sides %v: %s is at %v, %v, outside the view of %v by %v", bothSides, match, x, y, m.viewW, m.viewH)
			}
		}
	}
}

// The search button is lit while the search bar is open.
func TestMapSearchButtonFollowsSearchBar(t *testing.T) {
	_, _, tt := mountMap(t, xmindSample)
	r, ok := tt.Find("查找节点")
	if !ok {
		t.Fatal("no search button")
	}
	fill := func() any {
		tt.MoveTo(ui.Point{X: 5, Y: 400})
		tt.Advance(time.Second)
		return tt.Image().At(int(r.X+r.W/2), int(r.Y+3))
	}
	off := fill()
	tt.Key(ui.Cmd, ui.KeyF)
	tt.ClickAt(r.Center())
	if fill() == off {
		t.Error("the button does not show that the search bar is open")
	}
	tt.Key(0, ui.KeyEscape)
	if fill() != off {
		t.Error("the button still looks pressed after the search bar closed")
	}
}

// settle runs the map's animations to their end.
func settle(tt *ui.Tester) {
	for range 60 {
		tt.Advance(16 * time.Millisecond)
	}
}

// Undoing a move leaves the focus and the highlight on the moved branch. The
// caret is still where the last click put it, and the focus must not stay
// behind at the branch's old place: Delete would remove a neighbor.
func TestMapUndoMoveStaysOnBranch(t *testing.T) {
	for _, c := range []struct {
		picked string
		ups    int
		dir    ui.Key
	}{{"丙", 1, ui.KeyUp}, {"乙", 2, ui.KeyDown}} {
		ed, m, tt := mountMap(t, "# 根\n\n## 甲\n\n- 一\n\n## 乙\n\n- 二\n\n## 丙\n\n- 三\n\n## 丁\n\n- 四")
		settle(tt)
		if err := tt.Click("丁"); err != nil {
			t.Fatal(err)
		}
		settle(tt)
		for range c.ups {
			tt.Key(0, ui.KeyUp)
			settle(tt)
		}
		id := blockWithText(t, ed, c.picked)
		if m.focusedNode != id {
			t.Fatalf("%s does not have the focus", c.picked)
		}
		before := ExportMarkdown(ed.Doc)
		tt.Key(ui.Alt, c.dir)
		settle(tt)
		moved := ExportMarkdown(ed.Doc)
		for _, step := range []struct {
			name string
			mods ui.Modifiers
			want string
		}{{"undo", ui.Cmd, before}, {"redo", ui.Cmd | ui.Shift, moved}, {"second undo", ui.Cmd, before}} {
			tt.Key(step.mods, ui.KeyZ)
			settle(tt)
			if got := ExportMarkdown(ed.Doc); got != step.want {
				t.Fatalf("%s of moving %s gave\n%s", step.name, c.picked, got)
			}
			if m.focusedNode != id || m.selected != id {
				t.Errorf("%s of moving %s: focus on %s, highlight on %s", step.name, c.picked, ed.blockByID(m.focusedNode).Text(), ed.blockByID(m.selected).Text())
			}
		}
		tt.Key(0, ui.KeyBackspace)
		settle(tt)
		got := ExportMarkdown(ed.Doc)
		for _, name := range []string{"甲", "乙", "丙", "丁"} {
			if strings.Contains(got, "## "+name) == (name == c.picked) {
				t.Errorf("Delete on %s left\n%s", c.picked, got)
				break
			}
		}
	}
}

// F2 goes on writing where the node's text ends.
func TestMapF2EditsAtEnd(t *testing.T) {
	for _, c := range []struct{ md, node, want string }{
		{"- 回归测试\n- 上线检查", "回归测试", "- 回归测试9\n- 上线检查"},
		{"## 验收\n\n- 上线检查", "验收", "## 验收9"},
		{"> 第一段\n>\n> 第二段", "第一段", "> 第一段9\n> \n> 第二段"},
	} {
		ed := New("# 根\n\n" + c.md)
		m := &MindMap{}
		opts := Options{Theme: ui.LightTheme()}
		tt := ui.NewTester(func() {
			opts.Theme = ui.Current().Theme()
			ui.Row().Children(func() {
				ui.Column().Style(mygostyle.Width(500), mygostyle.Height(700)).Children(func() { View(ed, opts) })
				ui.Column().Style(mygostyle.Width(600), mygostyle.Height(700)).Children(func() {
					m.View(ed, opts, 600, nil, false, func(bool) {}, "", nil)
				})
			})
		}, 1100, 700)
		settle(tt)
		id := blockWithText(t, ed, c.node)
		m.selected, m.focusID, m.keyNode = id, id, id
		m.refresh()
		settle(tt)
		tt.Key(0, ui.KeyF2)
		settle(tt)
		tt.Type("9")
		settle(tt)
		if got := ExportMarkdown(ed.Doc); !strings.Contains(got, c.want) {
			t.Errorf("F2 on %s, then typing 9, gave\n%s", c.node, got)
		}
	}
}

// The search bar counts from the node that is lit, also when it opens again
// with the last query.
func TestMapSearchGoesOnFromSelectedMatch(t *testing.T) {
	ed, m, tt := mountMap(t, "# 根\n\n- 目标1\n- 目标2\n- 其他\n- 目标3\n- 目标4")
	settle(tt)
	at := func(when, text string, index int) {
		t.Helper()
		settle(tt)
		if got := ed.blockByID(m.selected).Text(); got != text || m.searchIndex != index {
			t.Errorf("%s: on %s, counted as %d; want %s, %d", when, got, m.searchIndex+1, text, index+1)
		}
	}
	click := func(text string) {
		t.Helper()
		if err := tt.Click(text); err != nil {
			t.Fatal(err)
		}
	}
	click("其他")
	settle(tt)
	tt.Key(ui.Cmd, ui.KeyF)
	settle(tt)
	tt.Type("目标")
	at("typing", "目标1", 0)
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyEnter)
	at("two steps", "目标3", 2)
	tt.Key(0, ui.KeyEscape)
	settle(tt)
	tt.Key(ui.Cmd, ui.KeyF)
	at("opened again", "目标3", 2)
	tt.Key(0, ui.KeyEnter)
	at("next", "目标4", 3)
	click("目标2")
	at("picked another match", "目标2", 1)
	click("其他")
	settle(tt)
	tt.Key(0, ui.KeyEscape)
	settle(tt)
	tt.Key(ui.Cmd, ui.KeyF)
	settle(tt)
	tt.Key(0, ui.KeyEnter)
	at("first step from another node", "目标1", 0)
}

// Closing the search leaves the found node picked, so Tab adds a child to it.
func TestMapTabAfterSearchAddsChild(t *testing.T) {
	ed, _, tt := mountMap(t, xmindSample)
	settle(tt)
	if err := tt.Click("架构拆分"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	tt.Key(ui.Cmd, ui.KeyF)
	settle(tt)
	tt.Type("压测")
	settle(tt)
	tt.Key(0, ui.KeyEscape)
	settle(tt)
	tt.Key(0, ui.KeyTab)
	settle(tt)
	blocks := ed.Doc.Blocks
	for i, b := range blocks {
		if b.Text() == "网关压测" {
			if i+1 == len(blocks) || blocks[i+1].Text() != "" || blocks[i+1].Indent != b.Indent+1 {
				t.Errorf("Tab on the found node gave\n%s", ExportMarkdown(ed.Doc))
			}
		}
	}
}

// Closing node search returns keyboard ownership (keyNode) to the matched node
// so Tab adds a child immediately, and reopening search selects the old query
// so typing replaces it cleanly.
func TestMapCloseSearchRestoresTabAndReopenSelectsQuery(t *testing.T) {
	ed, m, tt := mountMap(t, xmindSample)
	if err := tt.Click("查找节点"); err != nil {
		t.Fatal(err)
	}
	tt.Type("网关压测")
	tt.Frame()
	if len(m.searchMatches) != 1 {
		t.Fatalf("search matched %d nodes, want 1", len(m.searchMatches))
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if m.searchOpen {
		t.Fatal("Esc did not close node search")
	}
	if !tt.Focused("网关压测") {
		t.Fatal("closing node search did not focus the matched node")
	}
	before := len(ed.Doc.Blocks)
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if len(ed.Doc.Blocks) != before+1 {
		t.Fatalf("Tab after closing search: %d blocks, want %d", len(ed.Doc.Blocks), before+1)
	}

	// Reopening search with Cmd+F selects the existing query so typing replaces it.
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	tt.Type("灰度发布")
	tt.Frame()
	if m.searchQuery != "灰度发布" {
		t.Fatalf("reopening search and typing left query %q, want %q", m.searchQuery, "灰度发布")
	}
}

// Read-only documents and an open search input with no text-undo history must
// not undo or redo document edits via the map pane's Cmd+Z shortcut.
func TestMapUndoRedoRespectsReadOnlyAndEmptySearch(t *testing.T) {
	ed, m, tt := mountMap(t, xmindSample)
	if err := tt.Click("灰度发布"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	if strings.Contains(ExportMarkdown(ed.Doc), "灰度发布") {
		t.Fatal("Delete did not remove the branch")
	}

	// ReadOnly blocks both Undo and Redo from the map pane.
	ed.ReadOnly = true
	rev := ed.Revision()
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if ed.Revision() != rev || strings.Contains(ExportMarkdown(ed.Doc), "灰度发布") {
		t.Fatal("Cmd+Z undid a read-only document from the map")
	}
	ed.ReadOnly = false

	// Opening search clears node focus; Cmd+Z in an empty search box must not
	// fall through to undo the document.
	m.OpenSearch()
	tt.Frame()
	tt.Frame()
	rev = ed.Revision()
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if ed.Revision() != rev {
		t.Fatal("Cmd+Z in an empty node search input undid a document edit")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	tt.Frame()
	if ed.Revision() != rev {
		t.Fatal("Shift+Cmd+Z in an empty node search input redid a document edit")
	}
}

// Deleting the only child flips the toolbar fold button off and schedules a
// second frame refresh; focus must survive that refresh so Cmd+Z works right away.
func TestMapDeleteLastChildKeepsFocusForUndo(t *testing.T) {
	ed, m, tt := mountMap(t, "# 根\n\n## 分支\n- 唯一子节点")
	if err := tt.Click("唯一子节点"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	tt.Frame()
	if strings.Contains(ExportMarkdown(ed.Doc), "唯一子节点") {
		t.Fatal("Delete did not remove the only child")
	}
	if m.focusedNode == "" {
		t.Fatal("deleting the last child dropped map focus after the fold-button refresh")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if !strings.Contains(ExportMarkdown(ed.Doc), "唯一子节点") {
		t.Fatal("Cmd+Z right after deleting the last child did not restore it")
	}
}

// While focused on a branch, Alt+Up/Down on the focused root must not silently
// reorder unseen siblings outside the focused view; children inside still move.
func TestMapAltArrowOnFocusedBranchRootDoesNotReorderHiddenSiblings(t *testing.T) {
	ed, m, tt := mountMap(t, xmindSample)
	root := blockWithText(t, ed, "设计阶段")
	m.setFocusRoot(root)
	m.refresh()
	tt.Frame()
	tt.Frame()
	if err := tt.Click("设计阶段"); err != nil {
		t.Fatal(err)
	}
	before := ExportMarkdown(ed.Doc)
	tt.Key(ui.Alt, ui.KeyDown)
	tt.Frame()
	tt.Key(ui.Alt, ui.KeyUp)
	tt.Frame()
	if got := ExportMarkdown(ed.Doc); got != before {
		t.Fatalf("Alt+arrow on focused branch root reordered hidden siblings:\n%s", got)
	}

	// Siblings inside a focused branch can still be reordered.
	dev := blockWithText(t, ed, "开发阶段")
	m.setFocusRoot(dev)
	m.refresh()
	tt.Frame()
	tt.Frame()
	if err := tt.Click("网关压测"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Alt, ui.KeyDown)
	tt.Frame()
	md := ExportMarkdown(ed.Doc)
	if strings.Index(md, "灰度发布") > strings.Index(md, "网关压测") {
		t.Fatalf("Alt+Down on a child inside the focused branch did not swap siblings:\n%s", md)
	}
}

// The node search bar width follows the live pane size when the divider shrinks
// the dock, even though MindMap.View's initial width argument stays unchanged.
func TestMapSearchBarFollowsNarrowPaneWidth(t *testing.T) {
	ed := New(xmindSample)
	m := &MindMap{}
	opts := Options{Theme: ui.LightTheme()}
	paneW := ui.NewSignal(float32(900))
	tt := ui.NewTester(func() {
		opts.Theme = ui.Current().Theme()
		ui.Box().Style(
			mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(paneW.Get()) }),
			mygostyle.Height(mygostyle.Fill),
		).Children(func() {
			m.View(ed, opts, 900, nil, false, func(bool) {}, "", nil)
		})
	}, 900, 700)
	for range 4 {
		tt.Frame()
	}
	m.OpenSearch()
	tt.Frame()
	tt.Frame()

	paneW.Set(240)
	tt.Frame()
	tt.Frame()

	inputRect, ok := tt.Find("查找节点")
	if !ok {
		t.Fatal("search input not found after shrinking pane")
	}
	closeRect, ok := tt.Find("关闭 (Esc)")
	if !ok {
		t.Fatal("search close button not found after shrinking pane")
	}
	if inputRect.X < 12 {
		t.Fatalf("search bar overflowed left edge in 240px pane: input.X = %.1f", inputRect.X)
	}
	if closeRect.X+closeRect.W > 240-12+0.5 {
		t.Fatalf("search bar overflowed right edge in 240px pane: close right = %.1f", closeRect.X+closeRect.W)
	}
}

// The find bar floats over the map, so the node it leads to must not end up
// behind it, neither right after the jump nor once the map has settled.
func TestMapFindBarLeavesMatchInSight(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Root\n")
	for i := 1; i <= 6; i++ {
		fmt.Fprintf(&b, "\n## Branch %d\n\n", i)
		for j := 1; j <= 5; j++ {
			fmt.Fprintf(&b, "- Item %d-%d\n", i, j)
		}
	}
	_, m, tt := mapTester(b.String(), false, 500, 740)
	settle(tt)
	uncovered := func(when, name string) {
		t.Helper()
		// The bar is 340 wide and 12 from the pane's edge, its button centered.
		button, node := mapNode(t, tt, "关闭 (Esc)"), mapNode(t, tt, name)
		bottom := button.Y + button.H + 11
		if node.X+node.W > 500-12-340 && node.Y < bottom {
			t.Errorf("%s: %s at %+v is behind the find bar, which ends at %.1f", when, name, node, bottom)
		}
	}
	if first := mapNode(t, tt, "Item 1-1"); first.Y > 80 {
		t.Fatalf("the first item is at %+v, not where the find bar opens", first)
	}

	m.OpenSearch()
	settle(tt)
	tt.Type("Item")
	settle(tt)
	uncovered("typing", "Item 1-1")
	for i := 2; i <= 5; i++ {
		tt.Key(0, ui.KeyEnter)
		settle(tt)
		uncovered("Enter", fmt.Sprintf("Item 1-%d", i))
	}

	// The bar also opens over a map that was fitted to the pane again.
	tt.Key(0, ui.KeyEscape)
	settle(tt)
	if err := tt.Click("Item 1-1"); err != nil {
		t.Fatal(err)
	}
	m.CenterAndFit()
	m.refresh()
	settle(tt)
	m.OpenSearch()
	settle(tt)
	uncovered("opening the bar again", "Item 1-1")
}

// The buttons above the map stay inside the pane at every width the divider
// allows, and the ones left out come back when there is room again.
func TestMapControlsFitNarrowPane(t *testing.T) {
	ed, m := New(xmindSample), &MindMap{}
	paneW := ui.NewSignal(float32(600))
	tt := ui.NewTester(func() {
		ui.Box().Style(
			mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(paneW.Get()) }),
			mygostyle.Height(mygostyle.Fill),
		).Children(func() {
			m.View(ed, Options{Theme: ui.Current().Theme()}, 600, nil, false, func(bool) {}, "", func() {})
		})
	}, 900, 700)
	for _, w := range []float32{600, 330, 310, 295, 273, 256, 233, 600} {
		paneW.Set(w)
		settle(tt)
		for _, name := range []string{"单侧布局", "折叠分支", "缩小", "放大", "居中并适应画布", "查找节点", "关闭思维导图"} {
			r := mapNode(t, tt, name)
			if r.X < 0 || r.X+r.W > w-3 || r.W < 26 {
				t.Errorf("pane %.0f wide: %s at %+v does not fit", w, name, r)
			}
		}
		if _, ok := tt.Find("重置缩放"); !ok && w >= 310 {
			t.Errorf("pane %.0f wide: the zoom level is missing", w)
		}
	}
}
