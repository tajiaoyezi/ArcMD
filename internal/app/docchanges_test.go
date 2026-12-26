package app

import (
	"bytes"
	"cmp"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// review is the page with changes that takes the place of the document's.
func (d *gitDemo) review() *docReview {
	d.t.Helper()
	r := d.a.reviewFor(d.a.doc)
	if r == nil {
		d.t.Fatalf("no page with changes, got %v", d.tt.Texts())
	}
	return r
}

// page is the text of the page with changes.
func (d *gitDemo) page() string { d.t.Helper(); return d.review().ed.Doc.PlainText() }

func (d *gitDemo) noReview() {
	d.t.Helper()
	if d.a.reviewFor(d.a.doc) != nil {
		d.t.Fatal("expected the document itself")
	}
	d.lacks("和上次提交相比", "返回编辑", "关闭")
}

func TestReviewShowsWhatChanged(t *testing.T) {
	d := newDocDemo(t)
	d.press("还有 3 个文件")
	d.click("周会纪要")
	r := d.review()
	if d.a.doc.rel != gitDemoMinutes || !r.own() {
		t.Fatalf("expected the document's own page, got %q", d.a.doc.rel)
	}
	d.has("和上次提交相比 +3 −2", "第 1 处，共 3 处", "6 段没有改动", "返回编辑")
	page := d.page()
	for _, want := range []string{"完成了两四轮", "灰度期间暂停其他功能发布。", "每天下午五点在群里同步一次数据。", "整理灰度名单，周三前发出"} {
		if !strings.Contains(page, want) {
			t.Fatalf("expected %q in %q", want, page)
		}
	}
	if strings.Contains(page, "周二：走一遍") {
		t.Fatal("expected the paragraphs without changes folded")
	}
	if got := d.a.doc.ed.Doc.PlainText(); strings.Contains(got, "两四轮") || d.a.doc.hasUnsavedChanges() {
		t.Fatal("the document must stay as it is")
	}
	// It is only read, and so are the controls over it.
	if !r.ed.ReadOnly || d.a.doc.ed.ReadOnly {
		t.Fatal("expected a page that is only read over a document that is not")
	}
	if n, ok := d.tt.AccessByRole(ui.RoleButton, "编辑中，点击设为只读"); !ok || !n.Disabled {
		t.Fatal("expected the lock at rest")
	}
	d.tt.Type("不会写进去")
	d.settle()
	if strings.Contains(d.page()+d.a.doc.ed.Doc.PlainText(), "不会写进去") {
		t.Fatal("nothing can be typed")
	}

	d.press("6 段没有改动")
	d.lacks("6 段没有改动")
	d.has("第 1 处，共 3 处")
	if page = d.page(); !strings.Contains(page, "周二：走一遍升级和回退。") || !strings.Contains(page, "下周安排") {
		t.Fatalf("expected the paragraphs that were folded, got %q", page)
	}

	d.press("返回编辑")
	d.noReview()
	if !strings.Contains(d.a.doc.ed.Doc.PlainText(), "完成了四轮回归测试") {
		t.Fatal("expected the document as it is")
	}
}

func TestReviewGoesThroughThePlaces(t *testing.T) {
	d := newDocDemo(t)
	d.tt.Resize(1360, 420) // the last place is out of view
	d.a.gitReview(gitDemoMinutes, "")
	d.settle()
	r := d.review()
	bars := func() (at int) {
		full := 0
		for i, b := range r.changes().Bars {
			if b.Bar == editor.ChangeBarAccent {
				full, at = full+1, i
			}
		}
		if full != 1 && r.at != 1 {
			t.Fatalf("expected one bar to stand out, got %d", full)
		}
		return at
	}
	first := bars()
	d.press("下一处")
	d.press("下一处")
	d.has("第 3 处，共 3 处")
	if bars() == first {
		t.Fatal("expected the bar of the third place to stand out")
	}
	y, h, view, ok := r.ed.PlaceView(r.cmp.Places[2])
	if !ok || !placeSeen(y, h, view) || r.ed.Scroll.Y() == 0 {
		t.Fatalf("expected the third place in view, got %v..%v of %v", y, y+h, view)
	}
	// Around the ends, by key too.
	d.tt.Key(0, ui.KeyF7)
	d.settle()
	d.has("第 1 处，共 3 处")
	d.tt.Key(ui.Shift, ui.KeyF7)
	d.settle()
	d.has("第 3 处，共 3 处")

	// The document shows the passage the user came to.
	d.tt.Key(0, ui.KeyEscape)
	d.settle()
	d.noReview()
	ed := d.a.doc.ed
	last := ed.Doc.Blocks[len(ed.Doc.Blocks)-1]
	if y, h, view, ok := ed.PlaceView(editor.Place{Blocks: []string{last.ID}}); !ok || y < 0 || y+h > view {
		t.Fatalf("expected %q in view, got %v..%v of %v", last.Text(), y, y+h, view)
	}
}

// Without a step the document is where it was, also when the page of changes
// went to the first of them by itself.
func TestReviewLeavesTheDocumentWhereItWas(t *testing.T) {
	for _, height := range []float32{420, 250} {
		d := newDocDemo(t)
		d.tt.Resize(1360, height)
		d.settle()
		d.a.doc.ed.SetScrollYImmediate(180)
		d.settle()
		was := d.a.doc.ed.Scroll.Y()
		if was == 0 {
			t.Fatal("expected the document scrolled")
		}
		d.a.gitReview(gitDemoMinutes, "")
		d.settle()
		if y := d.review().ed.Scroll.Y(); (y > 0) != (height == 250) {
			t.Fatalf("expected the first place brought into view when it is not, the page is at %v", y)
		}
		d.press("返回编辑")
		if got := d.a.doc.ed.Scroll.Y(); got != was {
			t.Fatalf("expected the document at %v, got %v", was, got)
		}
	}
}

func TestReviewOfNewAndDeletedFiles(t *testing.T) {
	d := newDocDemo(t)
	d.a.gitReview(gitDemoCheck, "")
	d.settle()
	d.has("新建的文档，还没有提交", "返回编辑")
	if st := d.a.docStripFor(d.a.doc); st.added != 0 || st.place != "" {
		t.Fatalf("a new document has no numbers and places, got %+v", st)
	}
	if !strings.Contains(d.page(), "更新日志和官网下载页") {
		t.Fatal("expected the new document")
	}
	d.press("返回编辑")
	if d.noReview(); d.a.doc.rel != gitDemoCheck {
		t.Fatalf("expected the new document to be open, got %q", d.a.doc.rel)
	}

	// A deleted one shows over the document that was there.
	d.a.gitReview(gitDemoOld, "")
	d.settle()
	d.has("已经删除，提交以后其他人那里也会删除", "关闭", "旧版路线图草稿.md")
	d.lacks("返回编辑")
	if !strings.Contains(d.page(), "云端同步只支持坚果云") || d.a.doc.rel != gitDemoCheck {
		t.Fatalf("expected the deleted document over %q", d.a.doc.rel)
	}
	d.press("关闭")
	if d.noReview(); d.a.doc.rel != gitDemoCheck {
		t.Fatal("expected the document from before")
	}

	// Without a document it shows in the place of the space's home.
	d.a.doc = nil
	d.a.modelChanged()
	d.a.gitReview(gitDemoOld, "")
	d.settle()
	d.has("已经删除，提交以后其他人那里也会删除", "关闭")
	d.press("关闭")
	d.noReview()
}

func TestReviewOfACommit(t *testing.T) {
	d := newDocDemo(t)
	d.click("放大灰度范围")
	d.click("Q4 产品路线图")
	r := d.review()
	if r.hash != d.at("放大灰度范围") || !r.own() {
		t.Fatalf("expected the file in that commit, got %q %q", r.rel, r.hash)
	}
	d.has("周远 · 昨天 15:12 +3 −2", "第 1 处，共 2 处", "返回编辑")
	d.lacks("回到这个版本") // the space is there
	if !strings.Contains(d.page(), "每周五汇总一次反馈。") {
		t.Fatal("expected the removed line")
	}

	// The document in it is as the commit left it, whatever it is now.
	d.write(gitDemoRoadmap, "# 全新的路线图\n")
	d.a.refreshGitState(true)
	d.settle()
	if !strings.Contains(d.page(), "放大到一半") || d.review() != r {
		t.Fatal("a commit does not change")
	}
	d.press("返回编辑")
	d.noReview()

	// From an older one the space can go back, after a question.
	d.a.gitReview(gitDemoRoadmap, d.at("更新灰度范围"))
	d.settle()
	d.has("周远 · 昨天 15:12", "回到这个版本")
	d.press("回到这个版本")
	d.has("提交并回到这个版本")
	d.press("提交并回到这个版本")
	d.settle()
	if p := &d.a.gitPanel; p.snap.HeadHash != d.at("更新灰度范围") {
		t.Fatalf("expected the old version, got %+v", p.snap)
	}
	d.noReview()
}

// Going back is also there when the panel is not.
func TestReviewGoesBackWithoutThePanel(t *testing.T) {
	d := newDocDemo(t)
	d.a.gitReview(gitDemoRoadmap, d.at("更新灰度范围"))
	d.a.closeGitPanel()
	d.settle()
	d.press("回到这个版本")
	d.settle()
	if !d.a.gitPanel.open {
		t.Fatal("expected the panel to ask")
	}
	d.press("提交并回到这个版本")
	d.settle()
	if p := &d.a.gitPanel; p.snap.HeadHash != d.at("更新灰度范围") {
		t.Fatalf("expected the old version, got %+v", p.snap)
	}
}

func TestReviewFollowsTheFile(t *testing.T) {
	d := newDocDemo(t)
	d.a.gitReview(gitDemoMinutes, "")
	d.settle()
	d.press("下一处")
	d.press("6 段没有改动")
	d.write(gitDemoMinutes, strings.Replace(docDemoMinutesNew, "周三：确认灰度名单。", "周三：确认灰度名单和下载页。", 1))
	d.a.checkDisk()
	d.a.refreshGitState(true)
	d.settle()
	d.has("第 2 处，共 4 处", "+4 −3")
	d.lacks("没有改动")
	if !strings.Contains(d.page(), "名单和下载页。") {
		t.Fatalf("expected the new text, got %q", d.page())
	}

	// What is typed shows as well, before it is saved.
	d.press("返回编辑")
	d.a.doc.ed.SetSelection(0, 0)
	d.a.doc.ed.ReplaceText(nil, "十月")
	if !d.a.doc.hasUnsavedChanges() {
		t.Fatal("expected something unsaved")
	}
	d.a.gitReview(gitDemoMinutes, "")
	d.tt.Frame()
	if !strings.Contains(d.page(), "十月周会纪要") {
		t.Fatalf("expected what was typed, got %q", d.page())
	}

	// Once it is committed there is nothing to show.
	d.settle()
	d.fill("提交说明", "周会")
	d.click("提交")
	d.settle()
	if n := len(d.a.gitPanel.snap.Changes); n != 0 {
		t.Fatalf("expected everything committed, %d left, %+v %v", n, d.a.gitPanel.failed, d.tt.Texts())
	}
	d.noReview()
}

// A choice about the document itself comes first.
func TestReviewMakesRoomForAConflict(t *testing.T) {
	d := newDocDemo(t)
	d.a.gitReview(gitDemoMinutes, "")
	d.settle()
	d.press("返回编辑")
	d.a.doc.ed.SetSelection(0, 0)
	d.a.doc.ed.ReplaceText(nil, "十月")
	d.a.gitReview(gitDemoMinutes, "")
	d.write(gitDemoMinutes, docDemoMinutesOld+"\n别处写的。\n")
	d.a.checkDisk()
	d.a.refreshGitState(true)
	d.settle()
	d.noReview()
	if !d.a.doc.conflict || !strings.Contains(d.a.doc.ed.Doc.PlainText(), "十月周会纪要") {
		t.Fatal("expected the document with what was typed")
	}
	d.has("保留我的修改")

	// What changed about another file still shows when the user asks for it.
	d.a.gitReview(gitDemoPicture, "")
	d.settle()
	if r := d.review(); r.rel != gitDemoPicture {
		t.Fatalf("expected the picture, got %q", r.rel)
	}
	d.lacks("保留我的修改")
	d.press("关闭")
	d.noReview()
	d.has("保留我的修改")
}

// Only the way it is written changed.
func TestReviewWithoutChangesInTheText(t *testing.T) {
	d := newDocDemo(t)
	d.write(gitDemoMinutes, strings.ReplaceAll(docDemoMinutesOld, "\n- 周", "\n* 周"))
	d.a.refreshGitState(true)
	d.a.gitReview(gitDemoMinutes, "")
	d.settle()
	d.has("和上次提交相比 +5 −5", "正文内容没有变化", "返回编辑")
	d.lacks("第 1 处")
	if !strings.Contains(d.page(), "周二：走一遍升级和回退。") {
		t.Fatal("expected the whole page")
	}
}

func TestReviewEndsWhenTheDocumentIsOpened(t *testing.T) {
	d := newDocDemo(t)
	d.a.gitReview(gitDemoMinutes, "")
	d.settle()
	d.a.open("Welcome.md")
	d.settle()
	d.noReview()
	d.a.open(gitDemoMinutes)
	d.settle()
	d.noReview()

	// An answer that comes after another file was asked for is dropped.
	var later []func()
	d.a.gitPanel.background = func(work func() func()) { later = append(later, work()) }
	d.a.gitReview(gitDemoMinutes, "")
	d.a.gitReview(gitDemoCheck, "")
	later[1]()
	later[0]()
	d.a.gitPanel.background = nil
	d.settle()
	if r := d.review(); r.rel != gitDemoCheck || d.a.doc.rel != gitDemoCheck {
		t.Fatalf("expected the last file asked for, got %q", r.rel)
	}
}

func TestReviewInPanesFocusAndWindows(t *testing.T) {
	d := newDocDemo(t)
	d.tt.Resize(1800, 820)
	d.a.openSplit(d.a.state.ActiveSpace(), "Welcome.md", false, true)
	d.settle()
	if len(d.a.split.panes) != 2 {
		t.Fatal("expected two panes")
	}
	minutes, welcome := d.a.split.panes[0].doc, d.a.split.panes[1].doc
	d.a.focusPane(0, false)
	d.a.gitReview(gitDemoMinutes, "")
	d.settle()
	if minutes.review == nil || welcome.review != nil {
		t.Fatal("expected the changes in one pane")
	}
	d.a.focusPane(1, false)
	d.a.gitReview(gitDemoOld, "")
	d.settle()
	d.has("第 1 处，共 3 处", "已经删除，提交以后其他人那里也会删除")
	d.press("关闭")
	if minutes.review == nil || welcome.review != nil {
		t.Fatal("expected the other pane to stay")
	}
	d.press("返回编辑")
	if minutes.review != nil {
		t.Fatal("expected the document in its pane")
	}
	d.a.closePane(1)
	d.settle()

	d.a.gitReview(gitDemoMinutes, "")
	d.a.toggleFocus()
	d.settle()
	d.has("和上次提交相比 +3 −2", "第 1 处，共 3 处", "6 段没有改动")
	d.press("下一处")
	d.has("第 2 处，共 3 处")
	d.press("返回编辑")
	d.noReview()
	d.a.toggleFocus()
	d.settle()

	var made *fakeWindow
	d.a.newWindow = func(title string, view func(), close func() bool) windowHandle {
		made = &fakeWindow{title: title, view: view, close: close}
		return made
	}
	d.a.openInWindow(d.a.state.ActiveSpace(), gitDemoMinutes)
	wt := ui.NewTester(made.view, 1000, 700)
	settle := func() {
		for range 4 {
			wt.Frame()
			wt.Advance(300 * time.Millisecond)
		}
	}
	settle()
	d.a.gitReview(gitDemoMinutes, "")
	settle()
	if made.focused != 1 || !wt.HasText("和上次提交相比 +3 −2") || !wt.HasText("6 段没有改动") {
		t.Fatalf("expected the changes in the document's window, got %v", wt.Texts())
	}
	d.must(wt.Click("下一处"))
	settle()
	if !wt.HasText("第 2 处，共 3 处") {
		t.Fatal(wt.Texts())
	}
	d.must(wt.Click("返回编辑"))
	settle()
	if wt.HasText("和上次提交相比") || d.a.windows[0].doc.review != nil {
		t.Fatal(wt.Texts())
	}
}

func TestReviewChangesLanguage(t *testing.T) {
	d := newDocDemo(t)
	t.Cleanup(func() { i18n.SetLanguage("zh-Hans") })
	d.a.gitReview(docDemoKinds, "")
	d.settle()
	d.has("页面图标", "封面")
	d.review().step(2)
	at := d.review().at
	d.a.prefs.Language = "en"
	d.a.applyLanguage()
	d.settle()
	d.has("Page icon", "Cover")
	if d.tt.HasText("页面图标") || d.review().at != at {
		t.Fatal(d.review().at, d.tt.Texts())
	}
}

func TestReviewOfOtherKinds(t *testing.T) {
	d := newDocDemo(t)
	d.a.gitReview(docDemoKinds, "")
	d.settle()
	d.has("第 1 处，共 10 处", "页面图标", "封面", "字数目标", "1000 字")
	d.review().ed.SetScrollYImmediate(700)
	d.settle()
	d.has("上次提交时", "现在", "首页", "旧", "新", "版截图")

	// The wheel moves the page also over what stands side by side, and a
	// formula there is no page of its own to scroll or write in.
	for _, slot := range d.review().cmp.Slots {
		if slot.New == nil || slot.New.Kind != "math" {
			continue
		}
		ed := d.review().ed
		ed.GlideToPlace(editor.Place{Slots: []string{slot.Key}})
		d.settle()
		y := ed.Scroll.Y()
		in, _ := ed.SlotRect(slot.Key)
		node, _ := d.tt.AccessByRole(ui.RoleTextField, "文档")
		page := node.Bounds
		d.tt.Scroll(ui.Point{X: page.X + in.X + in.W*.75, Y: page.Y + in.Y - y + in.H*.6}, 0, 90)
		d.settle()
		if got := ed.Scroll.Y(); got <= y {
			t.Fatalf("expected the page to scroll over the formula, it stayed at %v", got)
		}
	}

	d.a.gitReview(docDemoTasks, "")
	d.settle()
	d.has("和上次提交相比 +4 −2", "第 1 处，共 2 处", "返回编辑") // its row in the order, and in the table
	for _, status := range []string{"未开始", "进行中"} {
		if line := "| [灰度名单](任务/灰度名单.md) | 林夏 | " + status + " |"; !strings.Contains(d.page(), line) {
			t.Fatalf("expected %q in %q", line, d.page())
		}
	}

	// Of a picture both show, and the file is not one that can be written.
	d.a.gitReview(gitDemoPicture, "")
	d.settle()
	d.has("和上次提交相比", "上次提交时", "现在", "1000 × 600 · ", "关闭", "首页截图.png")
	d.lacks("第 1 处", "返回编辑")
	if d.a.pageShows(d.a.doc.space.ID, d.a.doc.rel) {
		t.Fatal("the side bar marks a document the page does not show")
	}
	d.press("关闭")
	d.noReview()
	if !d.a.pageShows(d.a.doc.space.ID, docDemoTasks) {
		t.Fatal("expected the document before back on the page")
	}

	// A file that is neither has a card with its name and size.
	d.write("清单.zip", "PK\x03\x04\x00\x00")
	d.a.refreshGitState(true)
	d.a.gitReview("清单.zip", "")
	d.settle()
	d.has("新加的文件，还没有提交", "清单.zip", "6 B", "关闭")
	d.lacks("上次提交时")
}

func TestReviewOfAnArcmdFile(t *testing.T) {
	d := newDocDemo(t)
	old := editor.ImportMarkdown("# 旧格式\n\n先写一段。\n")
	text, err := old.EncodeFile()
	d.must(err)
	d.write("旧格式.arcmd", string(text))
	d.commit("旧格式", "", "林夏", d.now)
	next := old.Clone()
	next.Blocks[1].Runs[0].Text = "先写两段。"
	text, err = next.EncodeFile()
	d.must(err)
	d.write("旧格式.arcmd", string(text))
	d.a.refreshTree()
	d.a.refreshGitState(true)
	d.a.gitReview("旧格式.arcmd", "")
	d.settle()
	d.has("和上次提交相比 +1 −1", "第 1 处，共 1 处")
	if page := d.page(); !strings.Contains(page, "先写一两段。") || strings.Contains(page, "\"") {
		t.Fatalf("expected the text and not the file's code, got %q", page)
	}
}

func TestReviewCommands(t *testing.T) {
	d := newDocDemo(t)
	d.a.gitReview(gitDemoMinutes, "")
	d.settle()
	run := func(query, name string) {
		t.Helper()
		d.a.openPalette()
		d.a.palette.query = query
		d.settle()
		d.press(name)
		d.settle()
	}
	run("下一处改动", "下一处改动")
	d.has("第 2 处，共 3 处")
	d.a.openPalette()
	for _, item := range d.a.actions() {
		if item.title == i18n.T("插入表格") || item.title == i18n.T("粗体") {
			t.Fatalf("%q would edit a page that is only read", item.title)
		}
	}
	d.a.palette.open = false
	d.a.modelChanged()
	run("返回编辑", "返回编辑")
	d.noReview()

	// The source is the document's, so the page with changes makes room.
	d.a.gitReview(gitDemoMinutes, "")
	d.settle()
	d.a.toggleSource()
	d.settle()
	if d.noReview(); !d.a.doc.source {
		t.Fatal("expected the source")
	}
}

func TestReviewInEnglish(t *testing.T) {
	d := newDocDemo(t)
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("zh-Hans") })
	d.a.gitReview(gitDemoMinutes, "")
	d.settle()
	d.has("Changes since the last commit +3 −2", "Change 1 of 3", "6 unchanged paragraphs", "Back to Editing")
	d.a.gitReview(gitDemoOld, "")
	d.settle()
	d.has("Deleted. Others lose it too once this is committed", "Close")
	d.a.gitReview(docDemoKinds, "")
	d.settle()
	d.has("Page icon", "Cover", "Word Goal")
}

func TestReadableLinks(t *testing.T) {
	for text, want := range map[string]string{
		"[灰度](%E4%BB%BB%E5%8A%A1/%E7%81%B0%E5%BA%A6%20a.md)": "[灰度](任务/灰度%20a.md)",
		"100%, %E4%BB, %e4%bb%bb":                            "100%, %E4%BB, 任",
		"%C2%A0%E2%80%AE":                                    "%C2%A0%E2%80%AE", // nothing one could see
	} {
		if got := readableLinks(text); got != want {
			t.Errorf("readableLinks(%q) = %q, want %q", text, got, want)
		}
	}

	// A change that is only one of the escapes shows them.
	v := fileVersions{before: []byte("[a](任.md)\n"), after: []byte("[a](%E4%BB%BB.md)\n"), added: 1, removed: 1}
	v.compare(docDemoTasks, nil)
	if page := blockTexts(v.cmp.Doc.Blocks); !strings.Contains(page, "(任.md)") || !strings.Contains(page, "%E4%BB%BB") {
		t.Fatalf("the page is %q", page)
	}
}

// The page is up to date again without the places it showed.
func TestReviewWhosePlacesWent(t *testing.T) {
	d := newDocDemo(t)
	d.tt.Resize(1360, 250) // the page goes to the first place by itself
	d.settle()
	d.a.gitReview(gitDemoMinutes, "")
	d.settle()
	if r := d.review(); !r.glided || r.ed.Scroll.Y() == 0 {
		t.Fatal("setup: the first place shows at the top")
	}
	d.write(gitDemoMinutes, strings.ReplaceAll(docDemoMinutesOld, "\n- 周", "\n* 周"))
	d.a.checkDisk()
	d.a.refreshGitState(true)
	d.settle()
	if n := len(d.review().cmp.Places); n != 0 {
		t.Fatalf("setup: %d places", n)
	}
	d.press("返回编辑")
	d.settle()
	d.noReview()
}

// The user looks at an older version while there is something to decide, and
// goes on where they were.
func TestReviewWhileAMergeShows(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	d.tap("采用远端")
	d.a.gitReview(gitDemoMinutes, d.at("十月第二周周会纪要"))
	d.settle()
	d.noMerge()
	if r := d.review(); r.rel != gitDemoMinutes || r.hash == "" {
		t.Fatalf("expected the older version, got %q of %q", r.rel, r.hash)
	}
	d.lacks("需要你决定的地方")
	d.tap("返回编辑")
	d.has("这篇文档在本机和远端都改过")
	d.tap("解决冲突")
	d.noReview()
	if m := d.merge(); len(m.left()) != 1 {
		t.Fatalf("the decision is gone, %d left", len(m.left()))
	}
	// Another file over the same page, and then the conflict again.
	d.a.gitReview(gitDemoPicture, d.at("换一张首页截图"))
	d.settle()
	d.noMerge()
	d.a.gitResolve(gitDemoMinutes)
	settleMerge(d.tt)
	d.noReview()
	d.merge()
}

// A row the user opens stays open when the file is read at the same time.
func TestReviewUnfoldsWhileItIsRead(t *testing.T) {
	d := newDocDemo(t)
	d.a.gitReview(gitDemoMinutes, "")
	d.settle()
	r := d.review()
	key := ""
	for _, f := range r.cmp.Slots {
		if f.New == nil && f.Old == nil {
			key = f.Key
		}
	}
	if key == "" {
		t.Fatal("setup: nothing is folded")
	}
	var ends []func()
	d.a.gitPanel.background = func(work func() func()) { ends = append(ends, work()) }
	d.add(gitDemoMinutes, "\n又一段。\n")
	d.a.checkDisk()
	d.a.refreshReviews(false)
	r.unfold(key)
	for _, end := range ends {
		end()
	}
	d.a.gitPanel.background = nil
	d.settle()
	now := d.review()
	if !strings.Contains(d.page(), "又一段。") {
		t.Fatal("setup: the page is not up to date")
	}
	for _, f := range now.cmp.Slots {
		if f.Key == key && f.New == nil && f.Old == nil {
			t.Fatal("the row is closed again")
		}
	}
}

// Two readings at the same time: the later one counts, whichever ends first.
func TestReviewShowsTheLastReading(t *testing.T) {
	for _, order := range [][2]int{{0, 1}, {1, 0}} {
		d := newDocDemo(t)
		d.a.gitReview(gitDemoMinutes, "")
		d.settle()
		var ends []func()
		d.a.gitPanel.background = func(work func() func()) { ends = append(ends, work()) }
		for _, text := range []string{"\n第一次加的。\n", "\n第二次加的。\n"} {
			d.add(gitDemoMinutes, text)
			d.a.checkDisk()
			d.a.refreshReviews(false)
		}
		if len(ends) != 2 {
			t.Fatalf("setup: read %d times", len(ends))
		}
		for _, i := range order {
			ends[i]()
		}
		d.a.gitPanel.background = nil
		d.settle()
		if page := d.page(); !strings.Contains(page, "第一次加的。") || !strings.Contains(page, "第二次加的。") {
			t.Fatalf("%v: the page shows an older text", order)
		}
	}
}

// The file is saved, or committed, after its versions were read and before the
// page shows them.
func TestReviewOfAFileThatChangesMeanwhile(t *testing.T) {
	for _, commits := range []bool{false, true} {
		d := newDocDemo(t)
		var shows []func()
		d.a.gitPanel.background = func(work func() func()) { shows = append(shows, work()) }
		d.a.gitReview(gitDemoMinutes, "")
		d.a.gitPanel.background = nil
		if len(shows) != 1 {
			t.Fatalf("setup: read %d times", len(shows))
		}
		if d.add(gitDemoMinutes, "\n又一段。\n"); commits {
			gitCommitAt(t, d.root, "补一段", "", "我", d.now)
		}
		d.a.checkDisk()
		d.a.refreshGitState(true)
		d.settle()
		d.noReview()
		shows[0]()
		d.settle()
		if commits {
			d.noReview()
		} else if !strings.Contains(d.page(), "又一段。") {
			t.Fatal("the page shows an older text")
		}
	}
}

// The versions of a file come while the user is somewhere else already.
func TestReviewThatComesTooLate(t *testing.T) {
	for name, c := range map[string]struct {
		home      bool // no document shows
		meanwhile func(d *gitDemo)
	}{
		"another document": {false, func(d *gitDemo) { d.a.open("Welcome.md") }},
		"a conflict":       {false, func(d *gitDemo) { d.a.gitResolve(gitDemoMinutes) }},
		"the home":         {false, func(d *gitDemo) { d.a.openSpaceHome() }},
		"the home again":   {true, func(d *gitDemo) { d.a.openSpaceHome() }},
		"there and back": {true, func(d *gitDemo) {
			here := d.a.state.ActiveSpace()
			d.a.switchSpace(d.another("Work").ID)
			d.a.switchSpace(here.ID)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			d := newMergeDemo(t, gitDemoMinutes)
			if c.home {
				d.a.openSpaceHome()
				d.settle()
			}
			release := d.held()
			d.a.gitReview(gitDemoRoadmap, d.at("更新灰度范围"))
			c.meanwhile(d)
			settleMerge(d.tt)
			was, merges := d.a.doc, d.a.openMerge(d.a.doc)
			release()
			if d.a.reviewFor(d.a.doc) != nil || d.a.doc != was || d.a.openMerge(was) != merges {
				t.Fatalf("something else shows: %q", d.tt.Texts())
			}
		})
	}
}

// The home of the space comes when it is asked for, also in the place of what
// was changed about a file that is not there.
func TestReviewLeavesTheHome(t *testing.T) {
	d := newDocDemo(t)
	d.a.openSpaceHome()
	d.a.gitReview(gitDemoOld, "")
	d.settle()
	d.has("已经删除，提交以后其他人那里也会删除")
	d.a.openSpaceHome()
	d.settle()
	if d.a.homeReview != nil || d.a.doc != nil {
		t.Fatalf("the home does not show: %q", d.tt.Texts())
	}
}

// The pane in front has no document yet, and the file is none that would open
// in it.
func TestPagesBesideAnEmptyPane(t *testing.T) {
	for name, c := range map[string]struct {
		start func(t *testing.T) *gitDemo
		open  func(d *gitDemo)
		says  string
	}{
		"changes":  {newDocDemo, func(d *gitDemo) { d.a.gitReview(gitDemoOld, "") }, "已经删除，提交以后其他人那里也会删除"},
		"conflict": {func(t *testing.T) *gitDemo { return newMergeDemo(t, gitDemoPicture) }, func(d *gitDemo) { d.a.gitResolve(gitDemoPicture) }, "两边都换过「首页截图.png」"},
	} {
		t.Run(name, func(t *testing.T) {
			d := c.start(t)
			d.a.open(gitDemoIdeas)
			d.a.addSplitPane()
			d.a.palette.open = false
			d.settle()
			if d.a.doc != nil {
				t.Fatal("setup: the pane is not empty")
			}
			c.open(d)
			settleMerge(d.tt)
			d.has(c.says)
			if len(d.a.split.panes) != 2 || d.a.doc == nil || d.a.doc.rel != gitDemoIdeas {
				t.Fatalf("%d panes, %v is in front", len(d.a.split.panes), d.a.doc)
			}
		})
	}
}

// The user goes from there to the panes they had, and then to the home.
func TestReviewDoesNotComeBackToTheHome(t *testing.T) {
	d := newDocDemo(t)
	d.a.open(gitDemoIdeas)
	d.a.openSplit(d.a.state.ActiveSpace(), "Welcome.md", false, false)
	d.settle()
	d.a.openSpaceHome()
	d.settle()
	d.a.gitReview(gitDemoOld, "")
	d.settle()
	d.has("已经删除，提交以后其他人那里也会删除")
	d.press("打开分屏 1：Ideas")
	if d.a.split == nil {
		t.Fatal("setup: no panes")
	}
	d.a.openSpaceHome()
	d.settle()
	d.lacks("已经删除，提交以后其他人那里也会删除")
}

// Git gives files the line endings of Windows there. Without another change
// they are what the last commit has.
func TestReviewEndsWithLineEndingsOfWindows(t *testing.T) {
	d := newDocDemo(t)
	d.write(gitDemoRoadmap, strings.ReplaceAll(d.read(gitDemoRoadmap)+"\n又一条。\n", "\n", "\r\n"))
	d.a.checkDisk()
	d.a.refreshGitState(true)
	d.settle()
	d.a.gitReview(gitDemoRoadmap, "")
	d.settle()
	d.review()
	d.fill("提交说明", "补一条")
	d.click("提交")
	d.settle()
	if n := len(d.a.gitPanel.snap.Changes); n != 0 {
		t.Fatalf("%d files are left", n)
	}
	d.noReview()
}

// The list of commits may not reach back any more to the one that shows.
func TestReviewGoesBackFurtherThanTheList(t *testing.T) {
	d := newDocDemo(t)
	old := d.at("更新灰度范围")
	d.a.gitReview(gitDemoRoadmap, old)
	d.settle()
	d.review()
	d.a.closeGitPanel()
	d.a.gitPanel.limit = 3
	d.a.refreshGitPanel()
	d.settle()
	if d.a.gitPanel.node(old) != nil {
		t.Fatal("the list still has it")
	}
	d.press("回到这个版本")
	d.settle()
	d.press("提交并回到这个版本")
	d.settle()
	if p := &d.a.gitPanel; p.snap.HeadHash != old {
		t.Fatalf("it is at %+v", p.snap)
	}
}

// A picture from the network may come when the page is there already, also one
// that another page asked for.
func TestReviewShowsAPictureThatComesLater(t *testing.T) {
	red := image.NewRGBA(image.Rect(0, 0, 64, 48))
	draw.Draw(red, red.Bounds(), image.NewUniform(color.RGBA{230, 20, 20, 255}), image.Point{}, draw.Src)
	var picture bytes.Buffer
	if err := png.Encode(&picture, red); err != nil {
		t.Fatal(err)
	}
	const rel = "远程图片.md"
	for name, c := range map[string]struct {
		change [2]string
		open   bool // its document shows first
	}{
		"in the text":               {[2]string{"最后一段", "改过的一段"}, false},
		"side by side":              {[2]string{"/a.png", "/b.png"}, false},
		"asked for by the document": {[2]string{"最后一段", "改过的一段"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				<-release
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(picture.Bytes())
			}))
			defer srv.Close()
			d := newDocDemo(t)
			d.a.pluginsUI.httpClient = srv.Client()
			old := "# 远程图片\n\n第一段。\n\n![图](" + srv.URL + "/a.png)\n\n最后一段。\n"
			d.write(rel, old)
			d.commit("图", "", "林夏", d.now)
			d.write(rel, strings.Replace(old, c.change[0], c.change[1], 1))
			d.a.refreshTree()
			d.a.refreshGitState(true)
			d.settle()
			posted := make(chan func(), 64)
			d.a.search.async, d.a.runAsync = true, func(fn func()) { posted <- fn }
			defer func() { d.a.search.async, d.a.runAsync = false, nil }()
			if c.open {
				d.a.open(rel)
				d.tt.Frame()
			}
			d.a.gitReview(rel, "")
			for range 5 {
				d.tt.Frame()
			}
			shows := func() (points int) {
				img := d.tt.Image()
				for i := 0; i < len(img.Pix); i += 4 {
					if img.Pix[i] > 200 && img.Pix[i+1] < 40 && img.Pix[i+2] < 40 {
						points++
					}
				}
				return points
			}
			if d.review(); shows() > 1000 {
				t.Fatal("the picture is there already")
			}
			close(release)
			for shows() < 1000 {
				select {
				case fn := <-posted:
					fn()
					for range 3 {
						d.tt.Frame()
					}
				case <-time.After(5 * time.Second):
					t.Fatal("the picture does not show")
				}
			}
		})
	}
}

// Nobody writes in a PDF.
func TestReviewOfAPDFCloses(t *testing.T) {
	d := newDocDemo(t)
	const rel = "说明.pdf"
	d.write(rel, "%PDF-1.4\n\x00\x01old\n%%EOF\n")
	d.commit("加一份说明", "", "林夏", d.now)
	d.write(rel, "%PDF-1.4\n\x00\x01new new\n%%EOF\n")
	d.a.refreshTree()
	d.a.open(rel)
	d.a.refreshGitState(true)
	d.a.gitReview(rel, "")
	d.settle()
	if r := d.review(); !r.own() {
		t.Fatal("setup: expected the page of the file itself")
	}
	d.has("关闭")
	d.lacks("返回编辑")
}

// eachPageToRead runs run on the pages that only show a document: here one
// with a database in it.
func eachPageToRead(t *testing.T, run func(t *testing.T, d *gitDemo)) {
	const rel = "手册.md"
	page := "# 手册\n\n先看这一节。\n\n" + editor.FormatDatabaseEmbed(editor.DatabaseEmbedSpec{Target: docDemoTasks, Height: 420}, "| 名称 |\n| --- |\n| 发布清单 |") + "\n\n再继续。\n"
	changed := strings.Replace(page, "再继续", "下周再继续", 1)
	for _, c := range []struct {
		name string
		open func(d *gitDemo)
	}{
		{"changes", func(d *gitDemo) {
			d.write(rel, changed)
			d.a.checkDisk()
			d.a.refreshGitState(true)
			d.a.gitReview(rel, "")
			d.settle()
			d.review()
		}},
		{"conflict", func(d *gitDemo) {
			d.a.open(rel)
			d.settle()
			d.a.doc.ed.SetSelection(0, 0)
			d.a.doc.ed.ReplaceText(nil, "团队")
			d.write(rel, strings.Replace(changed, "# 手册", "# 新手册", 1))
			d.a.checkDisk()
			d.a.settleOn(d.a.doc)
			settleMerge(d.tt)
			d.merge()
		}},
		{"locked", func(d *gitDemo) {
			d.a.open(rel)
			d.a.setDocumentReadOnly(d.a.doc, true)
			d.settle()
		}},
		{"locked source", func(d *gitDemo) {
			d.a.open(rel)
			d.a.prefs.SourceSplit = true
			d.a.toggleSource()
			d.a.setDocumentReadOnly(d.a.doc, true)
			d.settle()
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDocDemo(t)
			d.tt.Resize(1360, 1100)
			d.write(rel, page)
			d.commit("写手册", "", "林夏", d.now)
			d.a.refreshTree()
			c.open(d)
			run(t, d)
		})
	}
}

// A page that only shows a database shows it as it is now.
func TestDatabaseOnAPageToReadIsUpToDate(t *testing.T) {
	const added = "新的一行"
	add := func(d *gitDemo, store *database.Store) *database.Record {
		rec, err := store.CreateRecord(added, map[string]database.Value{"prop_status": database.TextValue("未开始")}, "")
		d.must(err)
		return rec
	}
	for name, change := range map[string]func(d *gitDemo){
		"another program": func(d *gitDemo) {
			store, err := database.Open(d.root, docDemoTasks, nil)
			d.must(err)
			add(d, store)
			text, err := store.EncodeMarkdown(d.now)
			d.must(err)
			d.write(docDemoTasks, text)
			d.a.filesChanged(d.a.state.ActiveSpace().ID, []mygo.FileEvent{written(docDemoTasks), {Path: "任务/" + added + ".md", Op: mygo.FileCreate}})
		},
		"another window": func(d *gitDemo) {
			sp, page := d.a.state.ActiveSpace(), d.a.coverFor(d.a.doc)
			d.a.openDocs[place{sp.ID, docDemoTasks}] = d.a.openDoc(sp, docDemoTasks, d.read(docDemoTasks), false)
			sp.Pins = append(sp.Pins, docDemoTasks)
			d.a.modelChanged()
			d.settle()
			if d.a.coverFor(d.a.doc) != page {
				t.Fatal("the page is gone")
			}
			res := d.a.residentDocument(sp.ID, docDemoTasks)
			rec := add(d, res.dbView.Store)
			d.a.databaseOptionsForStore(sp, res.dbView.Store, res, res).OnChanged([]string{rec.Path})
		},
	} {
		t.Run(name, func(t *testing.T) {
			eachPageToRead(t, func(t *testing.T, d *gitDemo) {
				d.a.toggleSidebar() // it lists the record too, as the panel does
				d.a.closeGitPanel()
				d.settle()
				shows := func() bool { _, ok := d.tt.Find(added); return ok }
				if shows() {
					t.Fatal("it is there already")
				}
				change(d)
				d.a.modelChanged()
				d.settle()
				if !shows() {
					t.Errorf("the page has the old records")
				}
			})
		})
	}
}

// A database whose file is away for a moment, as some programs replace files,
// shows again on a page that only shows it.
func TestDatabaseOnAPageToReadComesBack(t *testing.T) {
	eachPageToRead(t, func(t *testing.T, d *gitDemo) {
		d.a.toggleSidebar()
		d.a.closeGitPanel()
		d.settle()
		shows := func() bool { _, ok := d.tt.Find("回归测试"); return ok }
		id, text := d.a.state.ActiveSpace().ID, d.read(docDemoTasks)
		if !shows() {
			t.Fatal("setup: the database does not show")
		}
		d.must(os.Remove(filepath.Join(d.root, docDemoTasks)))
		d.a.filesChanged(id, []mygo.FileEvent{{Op: mygo.FileRemove, Path: docDemoTasks}})
		d.settle()
		d.write(docDemoTasks, text)
		d.a.filesChanged(id, []mygo.FileEvent{{Op: mygo.FileCreate, Path: docDemoTasks}})
		d.settle()
		if !shows() {
			t.Fatalf("the page has %q", d.tt.Texts())
		}
	})
}

// taskOrder is the order in which the database of the demo shows its records.
func (d *gitDemo) taskOrder() (names []string) {
	d.t.Helper()
	at := map[string]float32{}
	for _, name := range []string{"内测名单", "回归测试", "灰度名单", "官网文案"} {
		box, ok := d.tt.Find(name)
		if !ok {
			d.t.Fatalf("%s does not show", name)
		}
		at[name] = box.Y
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int { return cmp.Compare(at[a], at[b]) })
	return names
}

// sortTasks sorts it by name, the other way round the second time.
func (d *gitDemo) sortTasks() {
	d.t.Helper()
	d.tt.ClickAt(d.spot("名称"))
	d.settle()
}

// The view of a database can be sorted on a page that only shows it, but that
// stays there: neither its file nor another page changes.
func TestDatabaseOnAPageToReadStaysAsItIs(t *testing.T) {
	eachPageToRead(t, func(t *testing.T, d *gitDemo) {
		order := d.taskOrder
		file, was := d.read(docDemoTasks), order()
		for range 2 {
			d.sortTasks()
		}
		if slices.Equal(order(), was) {
			t.Fatalf("the table is still in the order %q", was)
		}
		if d.read(docDemoTasks) != file {
			t.Fatal("the file of the database changed")
		}
		d.a.leaveCover(d.a.doc)
		d.a.open(docDemoTasks)
		d.settle()
		if got := order(); !slices.Equal(got, was) {
			t.Fatalf("the database itself is in another order now: %q", got)
		}
	})
}

// Sorting a database in a document changes it again once the document is
// unlocked, and what was sorted before is gone.
func TestDatabaseInADocumentThatGetsUnlocked(t *testing.T) {
	eachPageToRead(t, func(t *testing.T, d *gitDemo) {
		if d.a.coverFor(d.a.doc) != nil {
			return // no document of its own
		}
		lock := func(on bool) {
			d.a.setDocumentReadOnly(d.a.doc, on)
			d.a.modelChanged()
			d.settle()
		}
		file, was := d.read(docDemoTasks), d.taskOrder()
		d.sortTasks()
		d.sortTasks()
		lock(false)
		if got := d.taskOrder(); !slices.Equal(got, was) {
			t.Fatalf("unlocked, the table is in the order %q, not %q", got, was)
		}
		lock(true)
		if got := d.taskOrder(); !slices.Equal(got, was) {
			t.Fatalf("locked again, the table is in the order %q, not %q", got, was)
		}
		lock(false)
		d.sortTasks()
		d.sortTasks()
		sorted := d.taskOrder()
		if slices.Equal(sorted, was) || d.read(docDemoTasks) == file {
			t.Fatalf("the table is in the order %q, its file changed: %v", sorted, d.read(docDemoTasks) != file)
		}
		lock(true)
		if got := d.taskOrder(); !slices.Equal(got, sorted) {
			t.Fatalf("locked, the table is in the order %q, not %q", got, sorted)
		}
	})
}

func TestReviewShowsTheIconOfACard(t *testing.T) {
	const rel, page = "网页卡片.md", "https://example.com/guide"
	d := newDocDemo(t)
	icon := d.a.linkIconPath(page)
	d.must(os.MkdirAll(filepath.Dir(icon), 0o755))
	d.must(os.WriteFile(icon, encodePNG(t, 32, 32), 0o600))
	card := func(title string) string {
		return "# 资料\n\n<a href=\"" + page + "\" data-arcmd-link-view=\"card\">" + title + "</a>\n"
	}
	d.write(rel, card("入门指南"))
	d.commit("资料", "", "林夏", d.now)
	d.write(rel, card("新手指南"))
	d.a.refreshTree()
	d.a.refreshGitState(true)
	d.settle()
	d.a.gitReview(rel, "")
	d.settle()
	r := d.review()
	if d.a.coverOptions(r, r.files, r.over, 800, false).CachedLinkIcon(page) == nil {
		t.Fatal("the card has no icon")
	}
}

// A change far down a table that is longer than the window shows, and so does
// the next one in the same table.
func TestReviewGoesToAChangeInATallBlock(t *testing.T) {
	table := func(states map[int]string) string {
		var b strings.Builder
		b.WriteString("# 设备清单\n\n每个月更新一次。\n\n| 编号 | 名称 | 状态 |\n| --- | --- | --- |\n")
		for i := range 90 {
			fmt.Fprintf(&b, "| %d | 第 %d 台打印机 | %s |\n", i+1, i+1, cmp.Or(states[i], "正常"))
		}
		return b.String() + "\n负责人：林夏。\n"
	}
	d := newDocDemo(t)
	d.write("设备清单.md", table(nil))
	d.commit("设备清单", "", "林夏", d.now)
	d.write("设备清单.md", strings.Replace(table(map[int]string{40: "停用", 80: "送修"}), "负责人：林夏", "负责人：周宁", 1))
	d.a.refreshTree()
	d.a.gitReview("设备清单.md", "")
	r := d.review()
	settled := func() {
		d.settle()
		d.tt.Advance(time.Second)
		d.settle()
	}
	seen := func(text string) bool {
		found := false
		var walk func(blocks []*model.Block)
		walk = func(blocks []*model.Block) {
			for _, b := range blocks {
				if len(b.Children) == 0 && strings.Contains(b.Text(), text) {
					y, h, view, ok := r.ed.PlaceView(editor.Place{Blocks: []string{b.ID}})
					found = found || ok && placeSeen(y, h, view)
				}
				walk(b.Children)
			}
		}
		walk(r.ed.Doc.Blocks)
		return found
	}
	settled()
	if !seen("停用") {
		t.Fatalf("the page opens at %.0f, where nothing changed", r.ed.Scroll.Y())
	}
	for _, step := range []struct {
		key         ui.Modifiers
		text, place string
	}{
		{0, "送修", "第 1 处，共 2 处"},
		{0, "周宁", "第 2 处，共 2 处"},
		{0, "停用", "第 1 处，共 2 处"},
		{ui.Shift, "周宁", "第 2 处，共 2 处"},
		{ui.Shift, "送修", "第 1 处，共 2 处"},
		{ui.Shift, "停用", "第 1 处，共 2 处"},
	} {
		d.tt.Key(step.key, ui.KeyF7)
		settled()
		d.has(step.place)
		if !seen(step.text) {
			t.Fatalf("a step to %q leaves the page at %.0f", step.text, r.ed.Scroll.Y())
		}
	}
}

// A whiteboard in the text is the one the version has, and not today's.
func TestReviewShowsTheWhiteboardOfAVersion(t *testing.T) {
	drawing := func(shapes int) string {
		scene := whiteboard.NewScene()
		for i := range shapes {
			scene.Elements = append(scene.Elements, whiteboard.NewElement(whiteboard.KindRectangle, float32(i*120), 0, 90, 60))
		}
		data, err := encodeWhiteboardFile("画.excalidraw.svg", scene)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	const text = "# 方案\n\n![画](画.excalidraw.svg)\n\n正文。\n"
	d := newDocDemo(t)
	d.write("画.excalidraw.svg", drawing(1))
	d.write("画图.md", text)
	d.commit("第一版的画", "", "林夏", d.now)
	d.write("画.excalidraw.svg", drawing(5))
	d.commit("第二版的画", "", "林夏", d.now)
	shows := func(shapes int) {
		t.Helper()
		d.settle()
		r := d.review()
		scene, _, err := r.options(800, false).LoadWhiteboard("画.excalidraw.svg")
		if err != nil || scene == nil || len(scene.Elements) != shapes {
			t.Fatalf("the drawing is %+v, %v, and not the one with %d shapes", scene, err, shapes)
		}
	}
	d.a.refreshTree()
	d.a.refreshGitState(true)
	d.settle()
	d.a.gitReview("画图.md", d.at("第一版的画"))
	shows(1)
	d.write("画图.md", text+"\n又一段。\n")
	d.a.gitReview("画图.md", "")
	shows(5)
	d.must(os.Remove(filepath.Join(d.root, "画图.md")))
	d.must(os.Remove(filepath.Join(d.root, "画.excalidraw.svg")))
	d.a.refreshTree()
	d.a.gitReview("画图.md", "")
	shows(5)
}

// The page of what changed breaks its lines where the document does.
func TestChangesPageTakesTheTypographySettings(t *testing.T) {
	a, _ := newTestApp(t)
	o := a.readingOptions(false)
	if o.NoVisualAutoSpace || o.NoSmartWrap || o.ParagraphIndent {
		t.Fatalf("unexpected defaults: %v %v %v", o.NoVisualAutoSpace, o.NoSmartWrap, o.ParagraphIndent)
	}
	a.prefs.AutoSpaceMode, a.prefs.NoSmartWrap, a.prefs.ParagraphIndent = prefs.AutoSpaceOff, true, true
	if o = a.readingOptions(false); !o.NoVisualAutoSpace || !o.NoSmartWrap || !o.ParagraphIndent {
		t.Fatalf("the settings did not reach the page: %v %v %v", o.NoVisualAutoSpace, o.NoSmartWrap, o.ParagraphIndent)
	}
}
