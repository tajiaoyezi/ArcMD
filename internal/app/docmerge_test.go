package app

import (
	"errors"
	"fmt"
	"image"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// noMerge fails while a conflict is being settled on the current page.
func (d *gitDemo) noMerge() {
	d.t.Helper()
	if d.a.openMerge(d.a.doc) != nil {
		d.t.Fatalf("a merge is still open: %q", d.tt.Texts())
	}
}

// merged is a document of the design with what was decided about it.
func mergedMinutes(decision, todo string) string {
	return strings.NewReplacer("十月第三周开始灰度，先覆盖 10% 的用户。", decision, "整理灰度名单，周三前发出", todo).Replace(
		strings.Replace(mergeDemoMinutes[0], "两轮回归测试，剩下 12 个问题", "四轮回归测试，剩下 5 个问题，都不影响上线", 1))
}

const (
	mergeDecisionMine   = "十月第三周开始灰度，先覆盖 5% 的用户，每两天翻一倍，出现严重问题就停下来，先修好再继续。"
	mergeDecisionTheirs = "十月第四周开始灰度，先覆盖 10% 的用户，只开放给报名的内测用户，提前一天在群里说明怎么回退。"
	mergeTodoMine       = "整理灰度名单，周二前发出"
	mergeTodoTheirs     = "整理灰度名单，周三前发给周远"
)

func TestMergeOfAPullFromStartToEnd(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.has("这篇文档在本机和远端都改过")
	d.lacks("改动之前", "完成合并")
	doc := d.a.doc
	d.tap("解决冲突")
	m := d.merge()
	if len(m.places) != 2 || !m.own() || m.source != mergeGit {
		t.Fatalf("expected two places on the document's own page, got %d", len(m.places))
	}
	d.has("还有 2 处需要你决定", "改动之前", "本机", "林夏 · 今天 14:25", "远端", "周远 · 今天 13:47", "两段都保留", "自己改")
	if doc.text() != mergeDemoMinutes[1] || doc.hasUnsavedChanges() || !m.ed.ReadOnly {
		t.Fatal("the document stays as it is until the merge is saved")
	}
	if b, ok := d.tt.AccessNamed("完成合并"); !ok || !b.Disabled {
		t.Fatal("expected the merge to wait for every decision")
	}

	d.tap("采用远端")
	d.has("还有 1 处需要你决定", "已采用远端的写法", "重新选择")
	d.tap("采用本机")
	d.has("2 处都决定好了", "已采用本机的写法")
	d.lacks("改动之前", "全部采用", "自己改")
	if got := d.read(gitDemoMinutes); got != mergeDemoMinutes[1] {
		t.Fatalf("nothing may be written yet, got %q", got)
	}

	d.tap("完成合并")
	settleGit(d.tt)
	d.noMerge()
	want := mergedMinutes(mergeDecisionTheirs, mergeTodoMine)
	if got := d.read(gitDemoMinutes); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if d.a.doc.text() != want || d.a.doc.hasUnsavedChanges() {
		t.Fatalf("the document shows %q", d.a.doc.text())
	}
	d.has("合并完成，已经自动提交")
	d.lacks("需要你决定", "都决定好了", "解决冲突")
	if head := d.a.gitPanel.timeline.Nodes[len(d.a.gitPanel.timeline.Nodes)-1]; !head.IsMerge || len(d.a.merges) != 0 {
		t.Fatalf("expected the merge committed, got %+v", head)
	}
}

// Each part of the page tells what was decided, and takes it back.
func TestMergeChoices(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	m := d.merge()
	p := m.places[0]
	for _, c := range []struct {
		press  string
		choice mergeChoice
		says   string
		row    string
		text   string
	}{
		{"采用本机", chooseLocal, "已采用本机的写法", "采用本机", "- " + mergeDecisionMine},
		{"采用远端", chooseRemote, "已采用远端的写法", "采用远端", "- " + mergeDecisionTheirs},
		{"两段都保留", chooseBoth, "两段都保留了", "两段都保留", "- " + mergeDecisionMine + "\n- " + mergeDecisionTheirs},
	} {
		d.tap(c.press)
		if p.choice != c.choice {
			t.Fatalf("%s: choice is %d", c.press, p.choice)
		}
		d.has(c.says, c.row, "还有 1 处需要你决定")
		if text := m.text(); !strings.Contains(text, "## 决定\n\n"+c.text+"\n\n## 待办") {
			t.Fatalf("%s: %q", c.press, text)
		}
		d.tap("重新选择")
		if p.choice != chooseNone {
			t.Fatalf("%s: the decision stays", c.press)
		}
		d.has("还有 2 处需要你决定")
		d.lacks(c.says)
	}
}

func TestMergeOwnText(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	m := d.merge()
	d.tap("自己改")
	d.has("用这段", "返回选择")
	const own = "十月第三周开始灰度，先给报名的内测用户。"
	d.tt.Type(own)
	// Going back keeps what was written.
	d.tap("返回选择")
	d.lacks("用这段")
	d.tap("自己改")
	d.tap("用这段")
	d.has("用了自己写的这一段", "自己写的", "还有 1 处需要你决定")
	d.tap("采用远端")
	d.tap("完成合并")
	settleGit(d.tt)
	if got, want := d.read(gitDemoMinutes), mergedMinutes(own, mergeTodoTheirs); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if len(d.a.merges) != 0 || m.open {
		t.Fatal("the merge is over")
	}
}

// The user can write several blocks, and Escape leads from there to both
// sides and only then back to the document.
func TestMergeOwnTextTakesBlocks(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	m := d.merge()
	d.tap("自己改")
	d.tt.Type("第一条")
	d.tt.Key(0, ui.KeyEnter)
	d.tt.Type("第二条")
	d.tt.Key(0, ui.KeyEscape)
	settleMerge(d.tt)
	if !m.open || m.writing != nil {
		t.Fatalf("Escape leads to both sides: open=%v writing=%v", m.open, m.writing != nil)
	}
	d.tap("自己改")
	d.tap("用这段")
	if text := m.text(); !strings.Contains(text, "## 决定\n\n- 第一条\n- 第二条\n\n## 待办") {
		t.Fatalf("got %q", text)
	}
	d.tt.Key(0, ui.KeyEscape)
	settleMerge(d.tt)
	d.noMerge()
	d.has("解决冲突")
}

// The title of a toggle is changed together with what the toggle holds.
func TestMergeOwnTitleOfAToggle(t *testing.T) {
	d := newToggleDemo(t)
	d.tap("解决冲突")
	d.tap("自己改")
	d.tt.Type("快速")
	d.tap("用这段")
	d.tap("完成合并")
	d.noMerge()
	want := "# 安装说明\n\n<details open>\n<summary>快速安装步骤</summary>\n\n先装好依赖，再打开终端。\n\n</details>\n\n装好以后重启一次。\n"
	if got := d.read("Journal/安装说明.md"); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

// Lines that show nowhere on the page can be chosen all the same.
func TestMergeOfLinesThatDoNotShow(t *testing.T) {
	d := newLinksDemo(t)
	d.tap("解决冲突")
	d.has("还有 1 处需要你决定", "上次同步时", "采用云端")
	for k, want := range []string{"[site]: https://example.com/download", "[site]: https://example.com/start"} {
		if got := d.merge().places[0].sides[k].blocks[0].Text(); got != want {
			t.Fatalf("side %d shows %q, want %q", k, got, want)
		}
	}
	d.tap("采用云端")
	d.tap("完成合并")
	if got := d.read("Journal/常用链接.md"); !strings.Contains(got, "example.com/start") {
		t.Fatalf("got %q", got)
	}
}

// A change that was taken without asking can be taken back, and again.
func TestMergeTakesBackWhatItTook(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	m := d.merge()
	icon, ok := d.tt.AccessNamed("来自本机，已自动合并")
	if !ok {
		t.Fatalf("no icon beside the paragraph: %q", d.tt.Texts())
	}
	para, ok := d.tt.Find("文档")
	if !ok || icon.Bounds.X < para.X {
		t.Fatalf("the icon stands outside of the page: %+v in %+v", icon.Bounds, para)
	}
	d.tt.ClickAt(icon.Bounds.Center())
	settleMerge(d.tt)
	d.has("本机今天 14:25 的改动，已自动合并")
	d.tap("撤销这处")
	d.has("已撤销本机的改动", "恢复")
	if text := m.text(); !strings.Contains(text, "桌面端完成了两轮回归测试") || m.taken() != [2]int{} {
		t.Fatalf("got %q", text)
	}
	d.lacks("已自动合并 1 处")
	d.tap("恢复")
	if text := m.text(); !strings.Contains(text, "桌面端完成了四轮回归测试") || m.taken() != [2]int{1, 0} {
		t.Fatalf("got %q", text)
	}
	d.tt.ClickAt(icon.Bounds.Center())
	settleMerge(d.tt)
	d.tap("撤销这处")
	m.chooseRest(0)
	settleMerge(d.tt)
	d.tap("完成合并")
	settleGit(d.tt)
	want := strings.NewReplacer("十月第三周开始灰度，先覆盖 10% 的用户。", mergeDecisionMine, "整理灰度名单，周三前发出", mergeTodoMine).Replace(mergeDemoMinutes[0])
	if got := d.read(gitDemoMinutes); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestMergeTakesTheRestOfASide(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	m := d.merge()
	m.choose(m.places[1], chooseLocal)
	settleMerge(d.tt)
	d.tap("全部采用")
	d.has("剩下的都采用本机的写法")
	d.tap("剩下的都采用远端的写法")
	if m.places[0].choice != chooseRemote || m.places[1].choice != chooseLocal {
		t.Fatalf("what was decided stays: %d %d", m.places[0].choice, m.places[1].choice)
	}
	d.has("2 处都决定好了")
}

// The strip counts the places when the last of them is decided, and not one
// after another.
func TestMergeCountsTheRestAtOnce(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	m := d.merge()
	m.chooseRest(1)
	d.tt.Advance(100 * time.Millisecond)
	if m.places[0].choice != chooseRemote || m.places[1].choice != chooseNone {
		t.Fatal("expected one place after another")
	}
	d.has("还有 2 处需要你决定")
	settleMerge(d.tt)
	d.has("2 处都决定好了")
}

func TestMergeGoesThroughWhatIsLeft(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	m := d.merge()
	at := func(want int) {
		t.Helper()
		settleMerge(d.tt)
		if m.at != m.places[want] {
			t.Fatalf("expected place %d", want)
		}
		if y, h, view, ok := m.ed.PlaceView(m.placeOf(m.at)); !ok || y < 0 || y+min(h, 100) > view {
			t.Fatalf("place %d does not show: %v %v of %v", want, y, h, view)
		}
	}
	d.tap("下一处")
	at(0)
	d.tap("下一处")
	at(1)
	d.tap("下一处")
	at(0)
	d.tap("上一处")
	at(1)
	d.tt.Key(0, ui.KeyF7)
	at(0)
	d.tt.Key(ui.Shift, ui.KeyF7)
	at(1)
	// A row of the panel leads there too.
	d.tap("决定")
	at(0)
	m.choose(m.places[0], chooseLocal)
	d.tap("下一处")
	at(1)
	d.tap("下一处")
	at(1)
}

// After a decision the page goes on to the next place when that is out of
// sight.
func TestMergeGoesOnToTheNextPlace(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tt.Resize(1280, 560)
	d.tap("解决冲突")
	m := d.merge()
	m.ed.SetScrollYImmediate(0)
	d.tt.Frame()
	if y, _, view, _ := m.ed.PlaceView(m.placeOf(m.places[1])); y < view {
		t.Fatalf("setup: the second place shows at %v of %v", y, view)
	}
	m.choose(m.places[0], chooseRemote)
	settleMerge(d.tt)
	if y, h, view, ok := m.ed.PlaceView(m.placeOf(m.places[1])); !ok || !placeSeen(y, h, view) {
		t.Fatalf("the next place does not show: %v %v of %v", y, h, view)
	}
}

// What was decided stays while the document shows again, is closed, and while
// another space shows. Texts that changed since ask again.
// The buttons of a place go when it is decided. The keyboard stays on the page,
// where Tab leads to the next place.
func TestMergeKeepsTheKeyboard(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	settleMerge(d.tt)
	// The text of a side takes the keyboard too, so there are some stops between.
	reach := func(mods ui.Modifiers, name string) {
		t.Helper()
		for range 6 {
			d.tt.Key(mods, ui.KeyTab)
			d.tt.Frame()
			if d.tt.Focused(name) {
				return
			}
		}
		t.Fatalf("Tab does not go on from the page to %q", name)
	}
	at := func(name string) {
		t.Helper()
		if !d.tt.Focused(name) {
			t.Fatalf("the keyboard is not at %q", name)
		}
	}
	reach(0, "采用本机")
	d.tt.Key(0, ui.KeySpace)
	settleMerge(d.tt)
	d.has("还有 1 处需要你决定")
	at("重新选择")
	d.tt.Key(0, ui.KeySpace)
	settleMerge(d.tt)
	d.has("还有 2 处需要你决定")
	reach(0, "采用本机")
	d.tt.Key(0, ui.KeySpace)
	settleMerge(d.tt)
	at("重新选择")
	reach(0, "采用本机")
	d.tt.Key(0, ui.KeySpace)
	settleMerge(d.tt)
	d.has("2 处都决定好了")
	reach(ui.Shift, "完成合并")
}

// After a choice Tab goes on from the place it was made for, not from the top
// of the page.
func TestMergeKeepsTheKeyboardAtThePlace(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	m := d.merge()
	first, second := m.places[0], m.places[1]
	tab := func(name string) { t.Helper(); tabTo(d, name) }
	press := func() {
		d.tt.Key(0, ui.KeySpace)
		settleMerge(d.tt)
	}
	tab("采用本机")
	for d.tt.Focused("采用本机") {
		d.tt.Key(0, ui.KeyTab)
		d.tt.Frame()
	}
	tab("采用本机")
	press()
	if first.choice != chooseNone || second.choice != chooseLocal {
		t.Fatalf("setup: decided %v and %v", first.choice, second.choice)
	}
	if !d.tt.Focused("重新选择") {
		t.Fatal("the keyboard is not at the link that takes the choice back")
	}
	press()
	if second.choice != chooseNone {
		t.Fatal("the link did not take the choice back")
	}
	tab("采用本机")
	press()
	if first.choice != chooseNone || second.choice != chooseLocal {
		t.Fatalf("Tab went on from another place: decided %v and %v", first.choice, second.choice)
	}
}

// tabTo presses Tab until name has the keyboard. The text of a side takes it
// too, so there are some stops between.
func tabTo(d *gitDemo, name string) {
	d.t.Helper()
	for range 6 {
		d.tt.Key(0, ui.KeyTab)
		d.tt.Frame()
		if d.tt.Focused(name) {
			return
		}
	}
	d.t.Fatalf("Tab does not lead to %q", name)
}

// Space after a click scrolls, as it does on every page, and does not take the
// choice back.
func TestMergeKeepsTheChoiceOfAClick(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	m := d.merge()
	first, second := m.places[0], m.places[1]
	d.tap("采用本机")
	d.tap("采用本机")
	d.tt.Key(0, ui.KeySpace)
	settleMerge(d.tt)
	if first.choice != chooseLocal || second.choice != chooseLocal {
		t.Fatalf("Space changed what was decided: %v and %v", first.choice, second.choice)
	}
	tabTo(d, "重新选择")
	d.tt.Key(0, ui.KeySpace)
	settleMerge(d.tt)
	if first.choice != chooseLocal || second.choice != chooseNone {
		t.Fatalf("Tab went on from another place: decided %v and %v", first.choice, second.choice)
	}
}

// Without motion nothing waits, and the button in the panel that opens the page
// still has the keyboard when it does.
func TestMergeTakesTheKeyboardWithoutMotion(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tt.SetReduceMotion(true)
	d.tt.Frame()
	d.tap("解决「周会纪要」的冲突")
	for range 6 {
		d.tt.Key(0, ui.KeyTab)
		d.tt.Frame()
		if d.tt.Focused("采用本机") {
			return
		}
	}
	t.Fatal("Tab does not go on from the page")
}

func TestMergeKeepsWhatWasDecided(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	sp := d.a.state.ActiveSpace()
	d.tap("解决冲突")
	d.tap("采用远端")
	decided := func(why string, want ...mergeChoice) {
		t.Helper()
		m := d.merge()
		for i, p := range m.places {
			if p.choice != want[i] {
				t.Fatalf("%s: place %d is %d, want %d", why, i, p.choice, want[i])
			}
		}
	}
	d.tap("以后再说")
	d.noMerge()
	d.has("这篇文档在本机和远端都改过", "两边都改过 · 还剩 1 处")
	if d.a.doc.text() != mergeDemoMinutes[1] {
		t.Fatalf("the document changed: %q", d.a.doc.text())
	}
	d.tap("解决冲突")
	decided("later", chooseRemote, chooseNone)

	d.a.open("Welcome.md")
	settleMerge(d.tt)
	d.a.open(gitDemoMinutes)
	settleMerge(d.tt)
	decided("another document", chooseRemote, chooseNone)

	other := d.a.state.Add("Work", t.TempDir())
	d.a.switchSpace(other.ID)
	settleGit(d.tt)
	d.a.switchSpace(sp.ID)
	settleGit(d.tt)
	d.a.open(gitDemoMinutes)
	settleMerge(d.tt)
	if d.a.openMerge(d.a.doc) == nil {
		d.a.settleOn(d.a.doc)
		settleMerge(d.tt)
	}
	decided("another space", chooseRemote, chooseNone)

	// The user goes on writing in the document in between.
	d.tap("以后再说")
	edited := strings.Replace(mergeDemoMinutes[1], mergeTodoMine, "整理灰度名单，周一前发出", 1)
	d.write(gitDemoMinutes, edited)
	d.a.checkDisk()
	settleGit(d.tt)
	d.tap("解决冲突")
	decided("text changed", chooseRemote, chooseNone)
	if m := d.merge(); m.places[1].sides[0].lines[0] != "- [ ] 整理灰度名单，周一前发出" {
		t.Fatalf("expected the new text, got %q", m.places[1].sides[0].lines)
	}
	m := d.merge()
	m.choose(m.places[1], chooseLocal)
	settleMerge(d.tt)
	d.tap("以后再说")
	d.write(gitDemoMinutes, strings.Replace(edited, "周一前", "今天", 1))
	d.a.checkDisk()
	settleGit(d.tt)
	d.tap("解决冲突")
	decided("text of a decision changed", chooseRemote, chooseNone)
}

// Leaving the merge shows the document at the same passage.
func TestMergeLeavesTheDocumentWhereItIs(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tt.Resize(1280, 460)
	settleMerge(d.tt)
	d.tap("解决冲突")
	m := d.merge()
	m.goTo(m.places[1])
	settleMerge(d.tt)
	if m.ed.Scroll.Y() < 100 {
		t.Fatalf("setup: at %v", m.ed.Scroll.Y())
	}
	d.tap("以后再说")
	if y := d.a.doc.ed.Scroll.Y(); y == 0 {
		t.Fatal("the document jumped to its start")
	}
}

func TestMergeOfADeletedPassage(t *testing.T) {
	for _, c := range []struct{ press, says, row, text string }{
		{"删掉这段", "已按远端删掉这段", "删掉这段", mergeDemoRoadmap[2]},
		{"采用本机", "已采用本机的写法", "采用本机", mergeDemoRoadmap[1]},
	} {
		d := newMergeDemo(t, gitDemoRoadmap)
		d.tap("解决冲突")
		d.has("远端已经没有这一段", "自己改")
		d.lacks("两段都保留")
		d.tap(c.press)
		d.has(c.says, c.row)
		d.tap("完成合并")
		settleGit(d.tt)
		if got := d.read(gitDemoRoadmap); got != c.text {
			t.Fatalf("%s: got %q\nwant %q", c.press, got, c.text)
		}
	}
}

// ---- files of which one side is taken

func TestMergeOfAPicture(t *testing.T) {
	for side, press := range []string{"采用本机", "采用远端"} {
		d := newMergeDemo(t, gitDemoPicture, gitDemoMinutes)
		sides := mergeDemoText(t, gitDemoPicture)
		d.a.gitResolve(gitDemoPicture)
		settleMerge(d.tt)
		d.has("两边都换过「首页截图.png」", "以后再说", "1000 × 600")
		d.tap("以后再说")
		d.has("这篇文档在本机和远端都改过")
		d.a.gitResolve(gitDemoPicture)
		settleMerge(d.tt)
		d.must(d.tt.Click(press))
		d.tt.Advance(300 * time.Millisecond)
		d.has("已采用", "两边都换过「首页截图.png」")
		if got := d.read(gitDemoPicture); got != sides[1] {
			t.Fatal("it is written a moment after the choice shows")
		}
		settleGit(d.tt)
		if got := d.read(gitDemoPicture); got != sides[1+side] {
			t.Fatalf("%s: the file has %d bytes", press, len(got))
		}
		// It stays while others wait, and the strip leads on.
		d.has("「首页截图.png」已合并，还有 1 个文件需要你决定", "已采用")
		d.tap("下一个")
		if m := d.merge(); m.rel != gitDemoMinutes || !m.own() {
			t.Fatalf("expected the minutes next, got %q", m.rel)
		}
	}
}

// The user takes a side, and thinks again before it is written.
func TestMergeOfAPictureThatIsPutOff(t *testing.T) {
	d := newMergeDemo(t, gitDemoPicture)
	d.a.gitResolve(gitDemoPicture)
	settleMerge(d.tt)
	d.must(d.tt.Click("采用远端"))
	d.tt.Advance(300 * time.Millisecond)
	d.must(d.tt.Click("以后再说"))
	settleGit(d.tt)
	if d.read(gitDemoPicture) != mergeDemoText(t, gitDemoPicture)[1] || d.a.gitPanelConflictCount() != 1 {
		t.Fatal("it was written")
	}
	d.a.gitResolve(gitDemoPicture)
	settleMerge(d.tt)
	d.lacks("已采用")
	d.tap("采用本机")
	settleGit(d.tt)
	d.noMerge()
}

// A name that only this device wrote in another way is no other picture.
func TestMergeOfAPictureUnderAnotherName(t *testing.T) {
	sides := mergeDemoText(t, gitDemoPicture)
	d := newGitDemo(t)
	d.write("Photo.png", sides[0])
	d.commit("一张照片", "", "林夏", d.now)
	d.push()
	other := t.TempDir()
	d.must(cloneInto(d.bare, other))
	writeGitTestDoc(t, other, "Photo.png", sides[2])
	gitCommitAt(t, other, "换一张照片", "", "周远", d.now)
	d.must(pushFrom(other))
	d.must(os.Remove(filepath.Join(d.root, "Photo.png")))
	d.write("photo.png", sides[1])
	_, err := spacegit.CommitAll(d.root, "改名并换一张", "", "林夏", "lin@example.com")
	d.must(err)
	d.show()
	d.a.gitPull()
	settleGit(d.tt)
	d.a.gitResolve("photo.png")
	settleMerge(d.tt)
	d.has("两边都换过「photo.png」")
	d.tap("采用远端")
	settleGit(d.tt)
	if got := d.read("photo.png"); got != sides[2] {
		t.Fatalf("the file has %d bytes, want %d", len(got), len(sides[2]))
	}
}

// The last file leaves the page to the document.
func TestMergeOfTheLastPicture(t *testing.T) {
	d := newMergeDemo(t, gitDemoPicture)
	d.a.gitResolve(gitDemoPicture)
	settleMerge(d.tt)
	d.tap("采用远端")
	settleGit(d.tt)
	d.noMerge()
	d.has("合并完成，已经自动提交")
	d.lacks("已采用", "两边都换过")
}

// demoBoard is the drawing rel with a rectangle at x.
func demoBoard(t *testing.T, rel string, x float32) string {
	t.Helper()
	scene := whiteboard.NewScene()
	scene.Elements = append(scene.Elements, &whiteboard.Element{ID: "a", Kind: "rectangle", X: x, Y: 10, W: 80, H: 40})
	text, err := encodeWhiteboardFile(rel, scene)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// A drawing is taken whole: lines of both files make no drawing.
func TestMergeOfAWhiteboard(t *testing.T) {
	d := newGitDemo(t)
	const rel = "草图.excalidraw.svg"
	board := func(x float32) string { return demoBoard(t, rel, x) }
	d.write(rel, board(10))
	d.commit("画一张草图", "", "林夏", d.now)
	d.push()
	other := t.TempDir()
	d.must(cloneInto(d.bare, other))
	theirs := board(300)
	writeGitTestDoc(t, other, rel, theirs)
	gitCommitAt(t, other, "移到右边", "", "周远", d.now)
	d.must(pushFrom(other))
	mine := board(150)
	d.write(rel, mine)
	d.commit("移到中间", "", "林夏", d.now)
	d.show()
	d.a.gitPull()
	settleGit(d.tt)
	d.has("两边都换过这张图")
	d.a.gitResolve(rel)
	settleMerge(d.tt)
	if m := d.merge(); m.whole == nil || m.mergeText != nil {
		t.Fatal("a drawing is not merged as text")
	}
	if got := d.read(rel); got != mine {
		t.Fatal("the file changed already")
	}
	d.tap("采用远端")
	settleGit(d.tt)
	got := d.read(rel)
	if got != theirs {
		t.Fatalf("expected their drawing, got %d bytes of %d", len(got), len(theirs))
	}
	if _, err := whiteboard.Decode(got); err != nil {
		t.Fatal(err)
	}
	if d.a.doc.rel == rel && d.a.doc.board == nil {
		t.Fatal("the drawing does not show")
	}
}

const taskRecord = "任务/灰度名单.md"

// writeTasks makes a database with three records in the space at root.
func writeTasks(t *testing.T, root string) {
	t.Helper()
	store := database.NewStore(root, docDemoTasks, database.NewDefault("任务", database.SourceConfig{Type: database.SourceFolder}))
	for _, name := range []string{"回归测试", "灰度名单", "官网文案"} {
		if _, err := store.CreateRecord(name, map[string]database.Value{"prop_status": database.TextValue("未开始")}, ""); err != nil {
			t.Fatal(err)
		}
	}
	text, err := store.EncodeMarkdown(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	writeGitTestDoc(t, root, docDemoTasks, text)
}

// editTasks changes the database in the space at root as another ArcMD does,
// which writes its table with it.
func editTasks(t *testing.T, root string, edit func(*database.Store) error) {
	t.Helper()
	store, err := database.Open(root, docDemoTasks, nil)
	if err == nil {
		err = edit(store)
	}
	if err != nil {
		t.Fatal(err)
	}
	text, err := store.EncodeMarkdown(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	writeGitTestDoc(t, root, docDemoTasks, text)
}

// setTask changes the status of a record.
func setTask(t *testing.T, root, name, status string) {
	t.Helper()
	editTasks(t, root, func(store *database.Store) error {
		if _, err := store.SetCell("任务/"+name+".md", "prop_status", database.TextValue(status)); err != nil {
			return err
		}
		return store.FlushRecord("任务/" + name + ".md")
	})
}

func addTask(t *testing.T, root, name string) {
	t.Helper()
	editTasks(t, root, func(store *database.Store) error {
		_, err := store.CreateRecord(name, map[string]database.Value{"prop_status": database.TextValue("未开始")}, "")
		return err
	})
}

func renameTasks(t *testing.T, title string) func(root string) {
	return func(root string) {
		t.Helper()
		editTasks(t, root, func(store *database.Store) error { return store.SetTitle(title) })
	}
}

// taskRows are the records in the table of a database file, with their status.
func taskRows(text string) string {
	_, table, _ := strings.Cut(database.SnapshotMarkdown(text), "| --- |\n")
	var rows []string
	for _, line := range strings.Split(table, "\n") {
		if cells := strings.Split(line, "|"); len(cells) > 2 {
			name, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(cells[1]), "["), "]")
			rows = append(rows, name+" "+strings.TrimSpace(cells[2]))
		}
	}
	return strings.Join(rows, "，")
}

// newDatabaseDemo has a database open that was changed here and on another
// device, and pulls.
func newDatabaseDemo(t *testing.T, mine, theirs func(root string)) *gitDemo {
	t.Helper()
	d := newGitDemo(t)
	writeTasks(t, d.root)
	d.commit("建一张任务表", "", "林夏", d.now)
	d.push()
	other := t.TempDir()
	d.must(cloneInto(d.bare, other))
	theirs(other)
	gitCommitAt(t, other, "改任务表", "", "周远", d.now)
	d.must(pushFrom(other))
	mine(d.root)
	d.commit("改任务表", "", "林夏", d.now)
	d.show()
	d.a.open(docDemoTasks)
	d.a.togglePin(d.a.doc.space, docDemoTasks)
	settleMerge(d.tt)
	d.a.gitPull()
	settleGit(d.tt)
	return d
}

// A press on 完成合并 takes the button away that had the keyboard. Where the
// page that shows then is not one to write in, the button that goes on has it,
// so that Enter does. A document has it itself.
func TestEnterGoesOnAfterAMerge(t *testing.T) {
	next := func(d *gitDemo, rel string) {
		d.t.Helper()
		d.has("还有 1 个文件需要你决定")
		if !d.tt.Focused("下一个") {
			d.t.Fatal("the keyboard is not at the button that goes on")
		}
		d.tt.Key(0, ui.KeyEnter)
		settleMerge(d.tt)
		if m := d.merge(); m.rel != rel {
			d.t.Fatalf("expected %s next, got %s", rel, m.rel)
		}
	}
	t.Run("database", func(t *testing.T) {
		both := func(name string) func(string) {
			return func(root string) {
				editTasks(t, root, func(store *database.Store) error {
					v := store.Database().Views[0].Clone()
					v.Name = name
					return store.UpdateView(v)
				})
				writeGitTestDoc(t, root, gitDemoMinutes, "# 周会纪要\n\n"+name+"\n")
			}
		}
		d := newDatabaseDemo(t, both("冲刺看板"), both("迭代表"))
		if n := d.a.gitPanelConflictCount(); n != 2 {
			t.Fatalf("setup: %d conflicts", n)
		}
		d.a.gitResolve(docDemoTasks)
		settleMerge(d.tt)
		d.tap("采用远端")
		d.tap("完成合并")
		settleGit(d.tt)
		next(d, gitDemoMinutes)
	})
	t.Run("picture", func(t *testing.T) {
		d := newMergeDemo(t, gitDemoPicture, gitDemoMinutes)
		d.a.gitResolve(gitDemoPicture)
		settleMerge(d.tt)
		d.tap("采用远端")
		settleGit(d.tt)
		next(d, gitDemoMinutes)
	})
	t.Run("document", func(t *testing.T) {
		d := newMergeDemo(t, gitDemoRoadmap, gitDemoMinutes)
		d.a.gitResolve(gitDemoRoadmap)
		settleMerge(d.tt)
		d.merge().chooseRest(1)
		settleMerge(d.tt)
		d.tap("完成合并")
		settleGit(d.tt)
		d.has("还有 1 个文件需要你决定")
		if d.tt.Focused("下一个") || !d.a.doc.ed.Focused() {
			t.Fatal("the document has lost the keyboard")
		}
	})
}

// settledTasks fails unless everything is committed, and the open database and
// the table in its file have rows.
func (d *gitDemo) settledTasks(rows string) {
	d.t.Helper()
	if d.a.gitPanelConflictCount() > 0 || len(d.a.merges) > 0 {
		d.t.Fatalf("a question is left: %q", d.tt.Texts())
	}
	text := d.read(docDemoTasks)
	if got := taskRows(text); got != rows {
		d.t.Fatalf("the table has %q, want %q", got, rows)
	}
	if n := len(d.a.gitPanel.snap.Changes); n > 0 {
		d.t.Fatalf("%d files are left to commit", n)
	}
	doc := d.a.residentDocument(d.a.doc.space.ID, docDemoTasks)
	if doc == nil || doc.conflict || doc.diskText != text {
		d.t.Fatalf("the open database does not know its file: %+v", doc)
	}
	shown, err := doc.dbView.Store.EncodeMarkdown(time.Now())
	d.must(err)
	if got := taskRows(shown); got != rows {
		d.t.Fatalf("the open database has %q, want %q", got, rows)
	}
}

// Whoever changes a record changes a line of the database's table with it. The
// table is written from the records, so only those can be asked about.
func TestPullAsksNothingAboutTheTableOfADatabase(t *testing.T) {
	d := newDatabaseDemo(t, func(root string) { setTask(t, root, "官网文案", "进行中") }, func(root string) { setTask(t, root, "灰度名单", "已完成") })
	d.settledTasks("回归测试 未开始，灰度名单 已完成，官网文案 进行中")

	d = newDatabaseDemo(t, func(root string) { addTask(t, root, "发布说明") }, func(root string) { addTask(t, root, "定价说明") })
	d.settledTasks("回归测试 未开始，灰度名单 未开始，官网文案 未开始，发布说明 未开始，定价说明 未开始")

	d = newDatabaseDemo(t, func(root string) { setTask(t, root, "灰度名单", "进行中") }, func(root string) { setTask(t, root, "灰度名单", "已完成") })
	if pm := d.a.gitPanel.snap.PendingMerge; pm == nil || len(pm.Conflicts) != 1 || pm.Conflicts[0].Path != taskRecord {
		t.Fatalf("expected a question about the record alone, got %+v", pm)
	}
	d.a.gitResolve(taskRecord)
	settleMerge(d.tt)
	d.tap("采用远端")
	d.tap("完成合并")
	settleGit(d.tt)
	d.settledTasks("回归测试 未开始，灰度名单 已完成，官网文案 未开始")
}

// setOwner writes who is to do a record, which stands next to its status.
func setOwner(t *testing.T, root, name, owner string) {
	t.Helper()
	rel := "任务/" + name + ".md"
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	lines := slices.DeleteFunc(strings.Split(string(b), "\n"), func(line string) bool { return strings.HasPrefix(line, "负责人:") })
	writeGitTestDoc(t, root, rel, strings.Join(slices.Insert(lines, 1, "负责人: "+owner), "\n"))
}

// Two devices that changed different properties of a record did not meet. The
// same property is one passage, which has the value of one side or the other.
func TestPullAsksAboutTheSamePropertyOnly(t *testing.T) {
	d := newDatabaseDemo(t, func(root string) { setTask(t, root, "灰度名单", "进行中") }, func(root string) { setOwner(t, root, "灰度名单", "周远") })
	d.settledTasks("回归测试 未开始，灰度名单 进行中，官网文案 未开始")
	if got := d.read(taskRecord); !strings.Contains(got, "负责人: 周远\n") || !strings.Contains(got, "进行中\n") {
		t.Fatalf("a property is missing:\n%s", got)
	}

	d = newDatabaseDemo(t, func(root string) {
		setTask(t, root, "灰度名单", "进行中")
		setOwner(t, root, "灰度名单", "林夏")
	}, func(root string) { setTask(t, root, "灰度名单", "已完成") })
	was := d.read(taskRecord)
	d.a.gitResolve(taskRecord)
	settleMerge(d.tt)
	m := d.merge()
	if len(m.places) != 1 || !m.places[0].page || m.placeName(m.places[0]) != "状态" {
		t.Fatalf("expected one place about the status, got %+v", m.places)
	}
	d.has("状态", "未开始", "进行中", "已完成")
	d.lacks("status", "两段都保留", "自己改", "status: 进行中", "status: 已完成", "---")
	d.tap("采用远端")
	d.has("状态", "已采用远端的写法")
	d.lacks("两段都保留", "自己改", "status: 已完成", "进行中")
	if got, want := m.text(), strings.Replace(was, "进行中", "已完成", 1); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	d.tap("完成合并")
	settleGit(d.tt)
	d.settledTasks("回归测试 未开始，灰度名单 已完成，官网文案 未开始")
	if got, want := d.read(taskRecord), strings.Replace(was, "进行中", "已完成", 1); got != want {
		t.Fatalf("the file has\n%s\nwant\n%s", got, want)
	}
}

// The lines of a file that is no document show as code. What is written
// instead of them goes into the file as it is, and not as a block of code.
func TestMergeOfADatabaseWithOwnText(t *testing.T) {
	d := newDatabaseDemo(t, renameTasks(t, "本周任务"), renameTasks(t, "任务清单"))
	d.a.gitResolve(docDemoTasks)
	settleMerge(d.tt)
	m := d.merge()
	if len(m.places) != 1 {
		t.Fatalf("expected only the name in the schema, got %d places", len(m.places))
	}
	d.has("第 7 行")
	d.lacks("两段都保留") // it has one name
	d.tap("自己改")
	ed := m.places[0].draft
	before, _, ok := strings.Cut(ed.Text(), "本周任务")
	if !ok {
		t.Fatalf("the text to change is %q", ed.Text())
	}
	from := ui.UTF16Len(before)
	ed.SetSelection(from, from+ui.UTF16Len("本周任务"))
	d.tt.Type("灰度任务")
	d.tap("用这段")
	named := strings.NewReplacer(`"title": "本周任务"`, `"title": "灰度任务"`, "# 本周任务\n", "# 灰度任务\n")
	if got, want := m.text(), named.Replace(d.read(docDemoTasks)); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	d.tap("完成合并")
	settleGit(d.tt)
	d.settledTasks("回归测试 未开始，灰度名单 未开始，官网文案 未开始")
	if db, err := database.DecodeDatabaseMarkdown(d.read(docDemoTasks)); err != nil || db.Title != "灰度任务" {
		t.Fatalf("got %+v, %v", db, err)
	}

	// A database that is not open is written as carefully as one that is.
	d.a.open(gitDemoMinutes)
	d.a.togglePin(d.a.doc.space, docDemoTasks)
	settleMerge(d.tt)
	if d.a.residentDocument(d.a.doc.space.ID, docDemoTasks) != nil {
		t.Fatal("setup: the database is still open")
	}
	closed := &docMerge{a: d.a, source: mergeCloud, space: d.a.doc.space, rel: docDemoTasks}
	closed.from, _ = closed.texts()
	was := d.read(docDemoTasks)
	if err := closed.save("# 任务\n"); err == nil || d.read(docDemoTasks) != was {
		t.Fatalf("a text that is no database was saved: %v", err)
	}
	d.must(closed.save(strings.Replace(strings.Replace(was, "| 未开始 |", "| 进行中 |", 1), "# 灰度任务", "# 本周任务", 1)))
	if got := d.read(docDemoTasks); got != was {
		t.Fatalf("expected the heading and the table of the records, got %q", got)
	}
}

// A view that one side deleted while the other one looked at it leaves nothing
// to ask, and nothing that cannot be saved.
func TestMergeOfADatabaseWithoutTheOpenView(t *testing.T) {
	board := func(s *database.Store) error {
		return s.AddView(database.ViewConfig{ID: "view_board", Name: "看板", Type: database.ViewBoard}, false)
	}
	root := t.TempDir()
	writeTasks(t, root)
	editTasks(t, root, board)
	read := func() string {
		b, err := os.ReadFile(filepath.Join(root, docDemoTasks))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	was := read()
	editTasks(t, root, func(s *database.Store) error { return s.DeleteView("view_board") })
	without := read()
	writeGitTestDoc(t, root, docDemoTasks, was)
	editTasks(t, root, func(s *database.Store) error { return s.SetActiveView("view_board") })
	for _, sides := range [][3]string{{was, without, read()}, {was, read(), without}} {
		d := newSyncDemo(t, docDemoTasks, sides, persistedConflict{})
		d.tap("解决冲突")
		d.noMerge()
		db, err := database.DecodeDatabaseMarkdown(d.read(docDemoTasks))
		if err != nil || len(db.Views) != 1 || db.ActiveView != "view_table" {
			t.Fatalf("got %+v, %v", db, err)
		}
	}
}

// Where two versions of a database differ in nothing but its table there is
// nothing to look at either.
func TestCloudConflictAboutTheTableOfADatabase(t *testing.T) {
	root := t.TempDir()
	writeTasks(t, root)
	read := func() string {
		b, err := os.ReadFile(filepath.Join(root, docDemoTasks))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	sides := [3]string{read()}
	setTask(t, root, "灰度名单", "进行中")
	addTask(t, root, "发布说明")
	sides[1] = read()
	writeGitTestDoc(t, root, docDemoTasks, sides[0])
	if err := os.Remove(filepath.Join(root, "任务", "发布说明.md")); err != nil {
		t.Fatal(err)
	}
	setTask(t, root, "灰度名单", "已完成")
	addTask(t, root, "定价说明")
	sides[2] = read()
	d := newSyncDemo(t, docDemoTasks, sides, persistedConflict{})
	d.tap("解决冲突")
	settleMerge(d.tt)
	d.noMerge()
	if left := d.a.loadPersistedConflicts(); len(left) > 0 {
		t.Fatalf("the conflict is still there: %+v", left)
	}
	db, err := database.DecodeDatabaseMarkdown(d.read(docDemoTasks))
	d.must(err)
	if got, want := strings.Join(db.Views[0].ManualOrder, " "), "任务/回归测试.md 任务/灰度名单.md 任务/官网文案.md 任务/发布说明.md 任务/定价说明.md"; got != want {
		t.Fatalf("the order is %q, want %q", got, want)
	}
}

// A web page that is open is only read, and has the text of its file.
func TestMergeOfAWebPage(t *testing.T) {
	const rel = "说明.html"
	page := func(first, last string) string {
		return "<!DOCTYPE html>\n<html>\n<body>\n<p>" + first + "</p>\n<p>第二段没有人改。</p>\n<p>" + last + "</p>\n</body>\n</html>\n"
	}
	mine := page("先装好依赖，再重启。", "完，我加的。")
	settle := func(side int, meanwhile, want string) {
		t.Helper()
		d := newPullDemo(t, rel, [3]string{page("先装好依赖。", "完。"), mine, page("先下载安装包。", "完。")})
		d.a.gitResolve(rel)
		settleMerge(d.tt)
		if meanwhile != "" { // by another program
			d.write(rel, meanwhile)
			d.a.checkDisk()
			settleMerge(d.tt)
		}
		d.merge().chooseRest(side)
		settleMerge(d.tt)
		d.tap("完成合并")
		settleGit(d.tt)
		d.noMerge()
		if got := d.read(rel); got != want {
			t.Errorf("the file has %q, want %q", got, want)
		}
	}
	settle(0, "", mine)
	settle(1, "", page("先下载安装包。", "完，我加的。"))
	settle(1, page("先装好依赖，再重启。", "完，刚刚在别处写的。"), page("先下载安装包。", "完，刚刚在别处写的。"))
}

// A file takes the name of its title once its conflict is settled, which is
// about the name it has.
func TestMergeOfAnUntitledNote(t *testing.T) {
	const rel = "未命名.md"
	list := func(milk string) string { return "# 购物清单\n\n- " + milk + "\n\n- 鸡蛋\n" }
	d := newPullDemo(t, rel, [3]string{list("牛奶"), list("牛奶两盒"), list("牛奶三盒")})
	d.a.gitResolve(rel)
	settleMerge(d.tt)
	d.tt.Advance(3 * time.Second)
	settleGit(d.tt)
	if d.a.doc.rel != rel {
		t.Fatalf("it is called %q", d.a.doc.rel)
	}
	d.merge().chooseRest(1)
	settleMerge(d.tt)
	d.tap("完成合并")
	settleGit(d.tt)
	d.noMerge()
	if got := d.read("购物清单.md"); got != list("牛奶三盒") || d.exists(rel) {
		t.Errorf("the file has %q", got)
	}
}

// A file that one side deleted is taken or deleted whole.
func TestMergeOfADeletedFile(t *testing.T) {
	for _, keep := range []bool{true, false} {
		d := newGitDemo(t)
		d.push()
		other := t.TempDir()
		d.must(cloneInto(d.bare, other))
		d.must(os.Remove(filepath.Join(other, gitDemoRoadmap)))
		gitCommitAt(t, other, "删掉路线图", "", "周远", d.now)
		d.must(pushFrom(other))
		d.add(gitDemoRoadmap, "再加一条。\n")
		mine := d.read(gitDemoRoadmap)
		d.commit("补充路线图", "", "林夏", d.now)
		d.show()
		d.a.gitPull()
		settleGit(d.tt)
		d.a.gitResolve(gitDemoRoadmap)
		settleMerge(d.tt)
		d.has("「Q4 产品路线图」在远端已经删除，在本机改过", "删掉这个文件")
		if keep {
			d.tap("采用本机")
		} else {
			d.tap("删掉这个文件")
		}
		settleGit(d.tt)
		if d.exists(gitDemoRoadmap) != keep {
			t.Fatalf("keep=%v exists=%v", keep, d.exists(gitDemoRoadmap))
		}
		if keep && d.read(gitDemoRoadmap) != mine {
			t.Fatal("the text changed")
		}
		if d.a.gitPanel.snap.PendingMerge != nil {
			t.Fatal("expected the merge committed")
		}
	}
}

// newDeletedDemo pulled what another device did: it deleted a document that was
// changed here, and changed more documents that were changed here too. The page
// of the first one asks which side to take.
func newDeletedDemo(t *testing.T, more ...string) *gitDemo {
	t.Helper()
	d := newGitSpace(t)
	d.now = time.Date(2026, 10, 15, 14, 35, 0, 0, time.Local)
	d.bare = t.TempDir()
	d.makeHistory()
	for _, rel := range more {
		d.write(rel, mergeDemoText(t, rel)[0])
	}
	if len(more) > 0 {
		d.commit("准备十月的文档", "", "林夏", d.now.Add(-20*time.Hour))
	}
	d.push()
	other := t.TempDir()
	d.must(cloneInto(d.bare, other))
	d.must(os.Remove(filepath.Join(other, gitDemoRoadmap)))
	for _, rel := range more {
		writeGitTestDoc(t, other, rel, mergeDemoText(t, rel)[2])
		d.write(rel, mergeDemoText(t, rel)[1])
	}
	gitCommitAt(t, other, "删掉路线图", "", "周远", d.now.Add(-time.Hour))
	d.must(pushFrom(other))
	d.add(gitDemoRoadmap, "再加一条。\n")
	d.commit("补充路线图", "", "林夏", d.now.Add(-10*time.Minute))
	d.show()
	d.a.gitPull()
	settleGit(d.tt)
	d.a.gitResolve(gitDemoRoadmap)
	settleMerge(d.tt)
	d.has("「Q4 产品路线图」在远端已经删除，在本机改过", "删掉这个文件")
	return d
}

// deletes presses the button that deletes the file, and fails when a notice
// says that it went.
func (d *gitDemo) deletes() {
	d.t.Helper()
	d.must(d.tt.Click("删掉这个文件"))
	for range 90 {
		if d.tt.HasText("已被移动或删除") {
			d.t.Fatalf("told that the file went: %q", d.tt.Texts())
		}
		d.tt.Frame()
	}
	settleGit(d.tt)
	if d.exists(gitDemoRoadmap) || d.a.doc != nil && d.a.doc.rel == gitDemoRoadmap {
		d.t.Fatalf("the file is there: %v", d.exists(gitDemoRoadmap))
	}
}

// The document of a file the user has deleted closes. What shows in its place
// tells of the next conflict, and nothing says that the file went.
func TestMergeGoesOnAfterADeletedFile(t *testing.T) {
	const waits = "「Q4 产品路线图」已合并，还有 1 个文件需要你决定"
	next := func(d *gitDemo) {
		d.t.Helper()
		d.has(waits)
		d.tap("下一个")
		if m := d.merge(); m.rel != gitDemoMinutes {
			d.t.Fatalf("expected the next file, got %q", m.rel)
		}
	}
	t.Run("another one waits", func(t *testing.T) {
		d := newDeletedDemo(t, gitDemoMinutes)
		d.deletes()
		if d.a.doc != nil {
			t.Fatalf("%q shows", d.a.doc.rel)
		}
		next(d)
	})
	t.Run("it was the last one", func(t *testing.T) {
		d := newDeletedDemo(t)
		d.deletes()
		if d.a.doc != nil || d.a.gitPanel.snap.PendingMerge != nil {
			t.Fatal("expected the home, and the merge committed")
		}
		d.lacks("需要你决定", "下一个")
	})
	t.Run("the watch tells first", func(t *testing.T) {
		d := newDeletedDemo(t, gitDemoMinutes)
		release := d.held()
		d.must(d.tt.Click("删掉这个文件"))
		settleMerge(d.tt)
		d.must(os.Remove(filepath.Join(d.root, gitDemoRoadmap)))
		d.a.filesChanged(d.a.state.ActiveSpace().ID, []mygo.FileEvent{{Op: mygo.FileRemove, Path: gitDemoRoadmap}})
		if d.soon("已被移动或删除") {
			t.Fatal("told that the file went")
		}
		release()
		next(d)
	})
	t.Run("next to another document", func(t *testing.T) {
		d := newDeletedDemo(t, gitDemoMinutes)
		sp := d.a.state.ActiveSpace()
		d.a.openSplit(sp, gitDemoCheck, false, false)
		settleMerge(d.tt)
		if !d.a.activateDocument(d.a.residentDocument(sp.ID, gitDemoRoadmap)) {
			t.Fatal("setup: no two panes")
		}
		settleMerge(d.tt)
		d.deletes()
		next(d)
	})
	t.Run("with the keyboard", func(t *testing.T) {
		d := newDeletedDemo(t, gitDemoMinutes)
		d.must(d.tt.Focus("以后再说"))
		tabTo(d, "删掉这个文件")
		d.tt.Key(0, ui.KeyEnter)
		settleGit(d.tt)
		d.has(waits)
		if !d.tt.Focused("下一个") {
			t.Fatal("the keyboard is not at the button that goes on")
		}
		d.tt.Key(0, ui.KeyEnter)
		settleMerge(d.tt)
		if m := d.merge(); m.rel != gitDemoMinutes {
			t.Fatalf("expected the next file, got %q", m.rel)
		}
	})
}

// A sync leaves no conflict about a file that is gone. One that goes before
// the next sync, while nothing tells of it, is asked about and deleted like
// that of a pull.
func TestCloudMergeGoesOnAfterADeletedFile(t *testing.T) {
	for _, more := range []bool{true, false} {
		t.Run(fmt.Sprintf("another one waits: %v", more), func(t *testing.T) {
			d := newCloudDemo(t)
			if more {
				d.bothChange(gitDemoMinutes, mergeDemoMinutes)
			}
			d.bothChange(gitDemoRoadmap, mergeDemoRoadmap)
			d.show()
			d.a.open(gitDemoRoadmap)
			settleMerge(d.tt)
			c, ok := d.a.conflictOf(d.a.doc)
			if !ok || c.source != mergeCloud {
				t.Fatal("setup: no conflict of the cloud")
			}
			d.must(os.Remove(filepath.Join(d.root, gitDemoRoadmap))) // no watch tells
			c.whole = true
			d.a.openConflict(c)
			settleMerge(d.tt)
			d.deletes()
			if d.a.doc != nil {
				t.Fatalf("%q shows", d.a.doc.rel)
			}
			if !more {
				d.lacks("需要你决定", "下一篇")
				return
			}
			d.has("这篇已合并并保存，还有 1 篇需要你决定")
			d.tap("下一篇")
			if m := d.merge(); m.rel != gitDemoMinutes || !m.own() {
				t.Fatalf("expected the next document, got %q", m.rel)
			}
		})
	}
}

// Another program that deletes the file is told of, also while the page asks
// about it and after the user had a file of that name deleted.
func TestMergeTellsOfAFileAnotherProgramDeleted(t *testing.T) {
	gone := func(d *gitDemo) {
		d.t.Helper()
		d.must(os.Remove(filepath.Join(d.root, gitDemoRoadmap)))
		d.a.checkDisk()
		if !d.soon("「Q4 产品路线图」已被移动或删除。") {
			d.t.Fatalf("not told: %q", d.tt.Texts())
		}
	}
	t.Run("while it is asked about", func(t *testing.T) {
		gone(newDeletedDemo(t, gitDemoMinutes))
	})
	t.Run("after it was deleted and made again", func(t *testing.T) {
		d := newDeletedDemo(t, gitDemoMinutes)
		d.deletes()
		d.write(gitDemoRoadmap, "# 新的路线图\n")
		d.a.refreshTree()
		d.a.open(gitDemoRoadmap)
		settleMerge(d.tt)
		gone(d)
	})
}

// ---- a file that another program changed

func TestMergeOfADiskConflict(t *testing.T) {
	d := newDiskDemo(t)
	d.has("文件在别处改过，这里还有没保存的修改", "用磁盘上的版本", "保留我的修改")
	doc := d.a.doc
	d.tap("逐处选择")
	d.has("上次保存时", "这里的修改", "还没保存", "磁盘上的文件", "今天 14:26")
	d.tap("采用这里的修改")
	d.has("已经决定好了", "已采用这里的修改")
	d.tap("重新选择")
	d.tap("以后再说")
	d.has("解决冲突")
	d.lacks("用磁盘上的版本", "逐处选择")
	if d.read(gitDemoMinutes) != mergeDemoDisk[2] || !doc.conflict {
		t.Fatal("nothing may be written yet")
	}
	d.tap("解决冲突")
	d.tap("采用磁盘上的文件")
	d.tap("完成合并")
	d.noMerge()
	if got := d.read(gitDemoMinutes); got != mergeDemoDisk[2] || doc.text() != got || doc.conflict || doc.hasUnsavedChanges() {
		t.Fatalf("got %q, conflict=%v", got, doc.conflict)
	}
	d.lacks("解决冲突", "需要你决定")
}

// TestMergeKeepsBookmarks checks that the merged text still has its bookmarks,
// and the text before it, too, once the merge is undone.
func TestMergeKeepsBookmarks(t *testing.T) {
	d := newDiskDemo(t)
	doc := d.a.doc
	last := doc.ed.Doc.Blocks[len(doc.ed.Doc.Blocks)-1]
	d.a.toggleBookmark(doc, last.ID)
	d.tap("逐处选择")
	d.tap("采用磁盘上的文件")
	d.tap("完成合并")
	d.noMerge()
	for _, when := range []string{"merged", "undone"} {
		blocks := doc.ed.Doc.Blocks
		if _, ok := d.a.marksOf(doc)[blocks[len(blocks)-1].ID]; !ok {
			t.Fatalf("%s: %q has no bookmark", when, blocks[len(blocks)-1].Text())
		}
		doc.ed.Engine.Undo()
	}
}

func TestDiskConflictStrip(t *testing.T) {
	for _, press := range []string{"用磁盘上的版本", "保留我的修改"} {
		d := newDiskDemo(t)
		want, told := mergeDemoDisk[2], "你写的内容已经存进版本历史"
		if press == "保留我的修改" {
			want, told = d.a.doc.text(), "磁盘上的那一份已经存进版本历史"
		}
		d.tap(press)
		if got := d.read(gitDemoMinutes); got != want || d.a.doc.text() != want || d.a.doc.conflict {
			t.Fatalf("%s: got %q and %q\nwant %q, conflict=%v", press, got, d.a.doc.text(), want, d.a.doc.conflict)
		}
		d.lacks("文件在别处改过")
		d.has(told)
		d.tap("查看")
		if v := &d.a.versions; !v.open || v.for_ != d.a.doc {
			t.Fatalf("%s: the versions do not show", press)
		}
	}
}

// Whatever kind of document it is, its versions have the side that goes, and
// what the user wrote can be brought back from there.
func TestTheSideOfADiskConflictThatGoes(t *testing.T) {
	for _, kind := range []string{"Markdown", "source", "arcmd", "whiteboard", "database"} {
		for _, press := range []string{"用磁盘上的版本", "保留我的修改"} {
			t.Run(kind+" "+press, func(t *testing.T) {
				a, tt := newTestApp(t)
				sp := a.state.ActiveSpace()
				switch kind {
				case "whiteboard":
					a.newWhiteboard("")
				case "database":
					a.newDatabaseNamed("", "Tasks")
				case "arcmd":
					if err := writeNative(sp.Root, "Old.arcmd", "# Old\n\nText"); err != nil {
						t.Fatal(err)
					}
					a.refreshTree()
					a.open("Old.arcmd")
				default:
					a.open("Journal/Ideas.md")
				}
				settle(tt)
				if kind == "source" {
					a.toggleSource()
					settle(tt)
				}
				a.prefs.NoAutosave = true
				d := a.doc
				switch {
				case d.isWhiteboard():
					d.board.InsertDocCardAt(40, 40, "Card", "not saved")
				case d.isDatabase():
					if err := d.dbView.Store.SetTitle("not saved"); err != nil {
						t.Fatal(err)
					}
				default:
					caretAtEnd(a, tt)
					tt.Type(" not saved")
				}
				settle(tt)
				was, err := os.ReadFile(d.fullPath())
				if err != nil {
					t.Fatal(err)
				}
				theirs := string(was) + "\n"
				if err := os.WriteFile(d.fullPath(), []byte(theirs), 0o600); err != nil {
					t.Fatal(err)
				}
				a.checkDisk()
				settle(tt)
				if err := tt.Click(press); err != nil {
					t.Fatalf("%v: %q", err, tt.Texts())
				}
				settle(tt)
				d = a.doc
				file, err := os.ReadFile(d.fullPath())
				if err != nil || d.conflict || (string(file) == theirs) != (press == "用磁盘上的版本") {
					t.Fatalf("the file is %q, %v, conflict %v", file, err, d.conflict)
				}

				if err := tt.Click("查看"); err != nil {
					t.Fatalf("%v: %q", err, tt.Texts())
				}
				settle(tt)
				at := slices.IndexFunc(a.versions.versions, func(v history.Version) bool {
					text, err := history.Read(a.historyRoot(sp), d.rel, v)
					if press == "保留我的修改" {
						return err == nil && text == theirs
					}
					return err == nil && strings.Contains(text, "not saved")
				})
				if at < 0 {
					t.Fatalf("none of the %d versions has the side that went", len(a.versions.versions))
				}
				if sel := a.versions.sel; sel != at || a.versions.shown != a.versions.versions[at].File {
					t.Fatalf("version %d shows and not %d, which has the side that went", sel, at)
				}
				if press == "用磁盘上的版本" {
					a.restoreVersion()
					settle(tt)
					if text := a.doc.text(); !strings.Contains(text, "not saved") {
						t.Fatalf("the version brings back %q", text)
					}
				}
			})
		}
	}
}

// Where the versions cannot be written the user has to say it twice.
func TestTheSideOfADiskConflictThatCannotBeKept(t *testing.T) {
	for _, press := range []string{"用磁盘上的版本", "保留我的修改"} {
		d := newDiskDemo(t)
		doc, mine := d.a.doc, d.a.doc.text()
		d.must(os.RemoveAll(filepath.Join(d.root, ".arcmd")))
		d.must(os.WriteFile(filepath.Join(d.root, ".arcmd"), nil, 0o600))
		d.tap(press)
		d.has("另一份留不下副本", "再选一次就不保留它", "用磁盘上的版本", "保留我的修改")
		if d.a.doc != doc || !doc.conflict || doc.text() != mine || d.read(gitDemoMinutes) != mergeDemoDisk[2] {
			t.Fatalf("%s: a side is gone", press)
		}
		d.tap(press)
		want := mergeDemoDisk[2]
		if press == "保留我的修改" {
			want = mine
		}
		if got := d.read(gitDemoMinutes); got != want || d.a.doc.text() != want || d.a.doc.conflict {
			t.Fatalf("%s: got %q and %q, conflict=%v", press, got, d.a.doc.text(), d.a.doc.conflict)
		}
		d.lacks("留不下副本", "已经存进版本历史")
	}
}

func TestMissingFileStrip(t *testing.T) {
	d := newDiskDemo(t)
	d.tap("保留我的修改")
	d.a.doc.ed.SetSelection(0, 0)
	d.a.doc.ed.ReplaceText(nil, "新的")
	d.must(os.Remove(filepath.Join(d.root, filepath.FromSlash(gitDemoMinutes))))
	d.a.checkDisk()
	settleMerge(d.tt)
	d.has("文件已被移动或删除，这里还有没保存的修改", "放弃修改并关闭")
	d.tap("重新保存到原位置")
	if got := d.read(gitDemoMinutes); !strings.Contains(got, "新的周会纪要") {
		t.Fatalf("got %q", got)
	}
	d.lacks("文件已被移动或删除")
}

// ---- the cloud

func TestMergeOfAConflictCopy(t *testing.T) {
	d := newCopyDemo(t)
	copyRel := d.a.doc.rel
	trashed := ""
	d.a.trashFile = func(p string) error { trashed = p; return os.Remove(p) }
	d.has("这是「周会纪要」的冲突副本，内容来自云端")
	d.tap("合并到原文档")
	if d.a.doc.rel != gitDemoMinutes {
		t.Fatalf("expected the original, got %q", d.a.doc.rel)
	}
	d.has("上次同步时", "云端", "今天 13:47")
	d.tap("采用云端")
	d.tap("完成合并")
	if got := d.read(gitDemoMinutes); !strings.Contains(got, "十月第四周开始灰度") {
		t.Fatalf("got %q", got)
	}
	if d.exists(copyRel) || filepath.Base(trashed) != filepath.Base(copyRel) || len(d.a.loadPersistedConflicts()) != 0 {
		t.Fatalf("expected the copy in the trash, got %q", trashed)
	}
	if items := d.deleted(); len(items) != 1 || items[0].Path != copyRel {
		t.Fatalf("expected the copy kept, got %+v", items)
	}
}

// The copy goes away with what was written in it and not saved.
func TestMergeSavesTheCopyFirst(t *testing.T) {
	const typed = "在副本里新写的一段。"
	d := newCopyDemo(t)
	a, copy := d.a, d.a.doc
	trashed := ""
	a.trashFile = func(p string) error {
		data, _ := os.ReadFile(p)
		trashed = string(data)
		return os.Remove(p)
	}
	a.prefs.NoAutosave = true
	a.openSplit(a.state.ActiveSpace(), gitDemoMinutes, false, false)
	settleMerge(d.tt)
	end := copy.ed.Engine.LeafAtIndex(copy.ed.Engine.LeafCount() - 1).End
	copy.ed.SetSelection(end, end)
	copy.ed.ReplaceText(nil, typed)
	settleMerge(d.tt)
	if a.doc == copy || !copy.dirty() {
		t.Fatalf("setup: %s is open", a.doc.rel)
	}
	a.settleOn(a.doc)
	settleMerge(d.tt)
	d.merge().chooseRest(0)
	settleMerge(d.tt)
	d.tap("完成合并")
	settleMerge(d.tt)
	d.noMerge()
	if !strings.Contains(trashed, typed) {
		t.Errorf("deleted was %q", trashed)
	}
}

func TestMergeOfAFirstSync(t *testing.T) {
	d := newFirstSyncDemo(t)
	d.tap("解决冲突")
	d.has("两边第一次同步，没有上次的版本可以对照，只标出不一样的字。", "还有 1 处需要你决定")
	d.tap("采用云端")
	d.tap("完成合并")
	if got := d.read("Journal/例会安排.md"); got != "# 例会安排\n\n每周一上午九点半开例会，会前把进度写进周报。\n\n每次不超过半小时，决定写进当周的「周会纪要」。\n" {
		t.Fatalf("got %q", got)
	}
}

// What only one side has may have been added there or deleted on the other one,
// so that is asked about too.
func TestMergeOfAFirstSyncAsksAboutEverything(t *testing.T) {
	const rel, text = "Journal/例会安排.md", "# 例会安排\n\n每周一上午十点开。\n\n会前写周报。\n"
	d := newSyncDemo(t, rel, [3]string{"", strings.Replace(text, "会前", "会议室在三楼。\n\n会前", 1), text + "\n每次不超过半小时。\n"}, persistedConflict{})
	d.tap("解决冲突")
	d.has("还有 2 处需要你决定", "云端没有这一段", "本机没有这一段")
	d.lacks("已自动合并")
	d.tap("删掉这段")
	d.has("已按云端删掉这段")
	d.tap("不要这段")
	d.has("没有加上这一段", "2 处都决定好了")
	d.tap("完成合并")
	if got := d.read(rel); got != text {
		t.Fatalf("got %q", got)
	}
}

func TestMergeWithoutOverlap(t *testing.T) {
	d := newNoOverlapDemo(t)
	d.tap("解决冲突")
	m := d.merge()
	d.has("两边改的地方不重叠，已经合到一起", "以后再说")
	if m.taken() != [2]int{1, 2} {
		t.Fatalf("took %v", m.taken())
	}
	d.tap("完成合并")
	got := d.read(gitDemoMinutes)
	for _, want := range []string{"完成了四轮回归测试", "每天下午五点在群里同步一次数据。", "周三前发给周远"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in %q", want, got)
		}
	}
	d.has("合并完成，已经上传到云端")
	d.lacks("「周会纪要」已合并并保存") // one notice is enough
}

// ---- where a document shows

func TestMergeInSplitPanes(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes, gitDemoRoadmap)
	d.a.toggleGitPanel()
	sp := d.a.state.ActiveSpace()
	d.a.openSplit(sp, gitDemoRoadmap, false, false)
	settleMerge(d.tt)
	minutes, roadmap := d.a.residentDocument(sp.ID, gitDemoMinutes), d.a.residentDocument(sp.ID, gitDemoRoadmap)
	if minutes == nil || roadmap == nil || !d.a.activateDocument(minutes) {
		t.Fatal("setup: no two panes")
	}
	settleMerge(d.tt)
	d.a.settleOn(minutes)
	settleMerge(d.tt)
	first := d.a.openMerge(minutes)
	if first == nil || d.a.openMerge(roadmap) != nil {
		t.Fatal("expected only the first pane to change")
	}
	d.has("还有 2 处需要你决定", "这篇文档在本机和远端都改过")
	d.tap("采用远端")
	d.a.activateDocument(roadmap)
	d.a.settleOn(roadmap)
	settleMerge(d.tt)
	second := d.a.openMerge(roadmap)
	if second == nil || d.a.openMerge(minutes) != first || first.places[0].choice != chooseRemote {
		t.Fatal("expected both panes to merge on their own")
	}
	d.has("还有 1 处需要你决定", "远端已经没有这一段")
	d.tap("删掉这段")
	if len(first.left()) != 1 || len(second.left()) != 0 {
		t.Fatal("a decision in one pane is none in the other")
	}
	second.finish()
	settleGit(d.tt)
	if d.a.openMerge(roadmap) != nil || d.a.openMerge(minutes) != first || d.read(gitDemoRoadmap) != mergeDemoRoadmap[2] {
		t.Fatal("expected one of them merged")
	}
	first.chooseRest(1)
	settleMerge(d.tt)
	first.finish()
	settleGit(d.tt)
	if got, want := d.read(gitDemoMinutes), mergedMinutes(mergeDecisionTheirs, mergeTodoTheirs); got != want || d.a.gitPanel.snap.PendingMerge != nil {
		t.Fatalf("got %q", got)
	}
}

func TestMergeInItsOwnWindow(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes, gitDemoRoadmap)
	var win *fakeWindow
	d.a.newWindow = func(title string, view func(), close func() bool) windowHandle {
		win = &fakeWindow{title: title, view: view, close: close}
		return win
	}
	d.a.openInWindow(d.a.state.ActiveSpace(), gitDemoMinutes)
	settleMerge(d.tt)
	wt := ui.NewTester(win.view, 900, 700)
	own := *d
	own.tt = wt
	// Both windows have one clock.
	tap := func(label string) {
		t.Helper()
		own.tap(label)
		settleMerge(d.tt)
		settleMerge(wt)
	}
	settleMerge(wt)
	own.has("这篇文档在本机和远端都改过")
	tap("解决冲突")
	own.has("还有 2 处需要你决定", "改动之前")
	doc := d.a.windows[0].doc
	m := d.a.openMerge(doc)
	if m == nil || d.a.openMerge(d.a.doc) != nil {
		t.Fatal("expected the merge in the window alone")
	}
	tap("采用远端")
	tap("下一处")
	tap("采用本机")
	tap("完成合并")
	settleGit(d.tt)
	settleMerge(wt)
	want := mergedMinutes(mergeDecisionTheirs, mergeTodoMine)
	if got := d.read(gitDemoMinutes); got != want || doc.text() != want || d.a.openMerge(doc) != nil {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	own.has("「周会纪要」已合并，还有 1 个文件需要你决定")
	tap("下一个")
	if m := d.a.openMerge(d.a.doc); m == nil || m.rel != gitDemoRoadmap {
		t.Fatal("expected the next file in the main window")
	}
}

func TestMergeInFocusMode(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.a.toggleFocus()
	settleMerge(d.tt)
	d.tap("解决冲突")
	d.has("还有 2 处需要你决定", "改动之前")
	d.tap("采用本机")
	d.has("还有 1 处需要你决定")
	d.tt.Key(0, ui.KeyEscape)
	settleMerge(d.tt)
	d.noMerge()
	if !d.a.focus {
		t.Fatal("Escape ends the merge first")
	}
}

func TestMergeInSourceMode(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.a.toggleSource()
	settleMerge(d.tt)
	d.has("这篇文档在本机和远端都改过")
	d.tap("解决冲突")
	if d.a.doc.source || d.a.openMerge(d.a.doc) == nil {
		t.Fatal("expected the page out of source mode")
	}
	d.has("还有 2 处需要你决定")
}

// The wheel over a text inside of a card scrolls the page.
func TestMergeScrollsOverTheCards(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tt.Resize(1280, 460)
	d.tap("解决冲突")
	m := d.merge()
	m.ed.SetScrollYImmediate(0)
	settleMerge(d.tt)
	m.goTo(m.places[0])
	settleMerge(d.tt)
	at, ok := d.tt.AccessNamed("采用本机")
	if !ok || at.Bounds.Y > 380 {
		t.Fatalf("no card at %+v", at.Bounds)
	}
	from := m.ed.Scroll.Y()
	d.tt.Scroll(ui.Point{X: at.Bounds.X - 200, Y: at.Bounds.Y + at.Bounds.H + 14}, 0, 60)
	settleMerge(d.tt)
	if y := m.ed.Scroll.Y(); y < from+40 {
		t.Fatalf("the page stays at %v, it was at %v", y, from)
	}
}

func TestMergeCommands(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	titles := func() string {
		var all []string
		for _, act := range d.a.actions() {
			all = append(all, act.title)
		}
		return "\n" + strings.Join(all, "\n") + "\n"
	}
	run := func(title string) {
		t.Helper()
		for _, act := range d.a.actions() {
			if act.title == title {
				act.run()
				settleMerge(d.tt)
				return
			}
		}
		t.Fatalf("no command %q in %s", title, titles())
	}
	run("解决这篇文档的冲突")
	m := d.merge()
	if all := titles(); strings.Contains(all, "\n完成合并\n") || !strings.Contains(all, "\n下一处冲突\n") {
		t.Fatalf("got %s", all)
	}
	run("剩下的都采用远端的写法")
	if len(m.left()) != 0 {
		t.Fatal("nothing decided")
	}
	run("以后再说")
	d.noMerge()
	run("解决这篇文档的冲突")
	run("完成合并")
	settleGit(d.tt)
	if d.read(gitDemoMinutes) != mergedMinutes(mergeDecisionTheirs, mergeTodoTheirs) {
		t.Fatalf("got %q", d.read(gitDemoMinutes))
	}
	// One command only opens the panel of the cloud sync.
	if all := strings.Replace(titles(), "\n查看变更和冲突\n", "\n", 1); strings.Contains(all, "冲突\n") {
		t.Fatalf("still offers to settle something: %s", all)
	}
}

// Giving the pull up takes the page away with it.
func TestMergeGivenUp(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	d.tap("采用远端")
	d.press("放弃合并")
	d.noMerge()
	if len(d.a.merges) != 0 || d.read(gitDemoMinutes) != mergeDemoMinutes[1] {
		t.Fatalf("got %q", d.read(gitDemoMinutes))
	}
	d.lacks("需要你决定", "解决冲突")
}

// With less motion everything is there at once.
func TestMergeWithoutMotion(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tt.SetReduceMotion(true)
	d.tt.Frame()
	d.must(d.tt.Click("解决冲突"))
	d.tt.Frame()
	d.tt.Frame()
	m := d.merge()
	d.has("还有 2 处需要你决定", "改动之前")
	m.chooseRest(1)
	d.tt.Frame()
	d.tt.Frame()
	d.has("2 处都决定好了")
	m.finish()
	settleGit(d.tt)
	if d.read(gitDemoMinutes) != mergedMinutes(mergeDecisionTheirs, mergeTodoTheirs) {
		t.Fatalf("got %q", d.read(gitDemoMinutes))
	}
}

// The page begins as the document stood and ends as it stands then. What is
// below a place moves down while that opens and up while it closes, and never
// back and forth.
func TestMergeMovesTheTextOneWay(t *testing.T) {
	const (
		head = "---\nicon: %s\n---\n\n# 甲\n\n%s第一段。\n\n"
		tail = "\n\n最后一段。\n"
		cut  = "一段本机删掉的文字。\n\n"
	)
	for name, texts := range map[string][3]string{
		"a paragraph": {"第二段。", "第二段，本机。", "第二段，远端。"},
		"a heading":   {"## 第二节", "## 第二节，本机", "## 第二节，远端"},
		"a list":      {"- 一\n- 二", "- 一，本机\n- 二，本机", "- 一，远端\n- 二，远端"},
		"a table":     {"| 甲 | 乙 |\n| --- | --- |\n| 1 | 2 |", "| 甲 | 乙 |\n| --- | --- |\n| 1 | 本机 |", "| 甲 | 乙 |\n| --- | --- |\n| 1 | 远端 |"},
		"code":        {"```go\na\nb\n```", "```go\na\n本机\n```", "```go\na\n远端\n```"},
		"a callout":   {"> [!NOTE]\n> 注意。", "> [!NOTE]\n> 注意，本机。", "> [!NOTE]\n> 注意，远端。"},
	} {
		t.Run(name, func(t *testing.T) {
			d := newSyncDemo(t, gitDemoMinutes, [3]string{
				fmt.Sprintf(head, "🗓", cut) + texts[0] + tail,
				fmt.Sprintf(head, "🗓", "") + texts[1] + tail,
				fmt.Sprintf(head, "📌", cut) + texts[2] + tail,
			}, persistedConflict{})
			d.settle()
			last := func() (y float32, covered bool) {
				ed, c := d.a.doc.ed, d.a.coverFor(d.a.doc)
				if c != nil {
					ed = c.pageEditor()
				}
				r, ok := ed.BlockRect(ed.Doc.Blocks[len(ed.Doc.Blocks)-1].ID)
				if !ok {
					t.Fatal("the last paragraph is not there")
				}
				return r.Y, c != nil
			}
			frame := func() { d.tt.Advance(16 * time.Millisecond) }
			was, _ := last()
			d.must(d.tt.Click("解决冲突"))
			at, covered := last()
			if !covered || at < was-2.5 || at > was+2.5 {
				t.Fatalf("the page begins with its last paragraph at %.1f, the document had it at %.1f", at, was)
			}
			for range 20 {
				before := at
				frame()
				if at, _ = last(); at < before-.5 {
					t.Fatalf("it moved up from %.1f to %.1f while the places opened", before, at)
				}
			}
			if at < was+150 {
				t.Fatalf("nothing opened: %.1f, before %.1f", at, was)
			}
			d.settle()
			d.merge().chooseRest(1)
			d.settle()
			d.merge().finish()
			at, covered = last()
			for i := 0; covered; i++ {
				if i > 60 {
					t.Fatal("the page did not close")
				}
				before := at
				frame()
				if at, covered = last(); at > before+.5 {
					t.Fatalf("it moved down from %.1f to %.1f while the places closed", before, at)
				}
				if !covered {
					frame()
					if at, _ = last(); at < before-4 {
						t.Fatalf("it jumped from %.1f to %.1f when the document came back", before, at)
					}
				}
			}
		})
	}
}

func TestMergeInEnglish(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes, gitDemoPicture)
	t.Cleanup(func() { i18n.SetLanguage("zh-Hans") })
	d.a.prefs.Language = "en"
	d.a.applyLanguage()
	settleGit(d.tt)
	d.has("This document changed on this computer and on the remote")
	d.tap("Resolve Conflict")
	d.has("2 passages left for you to decide", "Before the changes", "This computer", "Remote")
	d.tap("Keep Both")
	d.has("1 passage left for you to decide", "Both are kept")
	// The Chinese that is left was written by the people of the demo.
	written := strings.Join(mergeDemoMinutes[:], "")
	names := []string{"周会纪要", "", "首页截图", "", "待办 · ", "", "阅读笔记", "", "Q4 产品路线图", "", "旧版路线图草稿", "", "合并远端的 1 个提交", "", "决定 · ", "", "Before the changes", ""}
	for _, c := range d.a.gitPanel.timeline.Nodes {
		names = append(names, c.Title, "", c.Author, "")
	}
	for _, text := range d.tt.Texts() {
		if left := strings.NewReplacer(names...).Replace(text); strings.ContainsFunc(left, func(r rune) bool { return unicode.Is(unicode.Han, r) }) && !strings.Contains(written, strings.TrimSpace(left)) {
			t.Errorf("not translated: %q", text)
		}
	}
}

func TestSaveProblem(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&fs.PathError{Op: "write", Path: "x.md", Err: syscall.ENOSPC}, "磁盘空间不足"},
		{&fs.PathError{Op: "open", Path: "x.md", Err: fs.ErrPermission}, "没有权限写入这个文件"},
		{&fs.PathError{Op: "open", Path: "x.md", Err: errors.New("busy")}, "busy"},
		{&os.LinkError{Op: "rename", Old: "a", New: "b", Err: errors.New("busy.")}, "busy"},
		{errors.New("这不是数据库。"), "这不是数据库"},
	} {
		if got := saveProblem(c.err); got != c.want {
			t.Errorf("%v: got %q, want %q", c.err, got, c.want)
		}
	}
	if runtime.GOOS != "windows" {
		return
	}
	for _, code := range []syscall.Errno{32, 33} { // the system says it in English
		if got := saveProblem(&fs.PathError{Op: "open", Path: "x.md", Err: code}); got != "别的程序正在使用这个文件" {
			t.Errorf("%d: got %q", code, got)
		}
	}
}

// Putting the versions of a long document together must not hold the window
// up for long.
func TestMergeOfALongDocument(t *testing.T) {
	var old, mine, theirs strings.Builder
	for i := range 4000 {
		line := fmt.Sprintf("第 %d 段。", i) + strings.Repeat("一段很长的文字，", 12) + "\n\n"
		old.WriteString(line)
		switch {
		case i%400 == 7:
			mine.WriteString("本机" + line)
			theirs.WriteString("远端" + line)
		case i%400 == 90:
			mine.WriteString("本机" + line)
			theirs.WriteString(line)
		default:
			mine.WriteString(line)
			theirs.WriteString(line)
		}
	}
	from := time.Now()
	m := newMergeText(old.String(), mine.String(), theirs.String(), "")
	m.page()
	took := time.Since(from)
	if len(m.places) != 10 || len(m.autos) != 10 {
		t.Fatalf("got %d places and %d changes", len(m.places), len(m.autos))
	}
	t.Logf("%d KB in %v", old.Len()/1024, took)
}

// A card is as high as its text needs at the width of the page, also while
// the user writes in it.
func TestMergeFollowsTheWidth(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tt.Resize(1500, 800)
	settleMerge(d.tt)
	d.tap("解决冲突")
	m := d.merge()
	key := m.placeOf(m.places[0]).Slots[0]
	resize := func(width float32) float32 {
		t.Helper()
		d.tt.Resize(width, 800)
		settleMerge(d.tt)
		at, ok := m.ed.SlotRect(key)
		if !ok || d.merge() != m {
			t.Fatalf("the page was built anew at %v", width)
		}
		return at.H
	}
	wide := resize(1500)
	if narrow := resize(460); narrow < wide+26 {
		t.Fatalf("a card of %v is %v high on a narrow page", wide, narrow)
	}
	if again := resize(1500); abs32(again-wide) > 1 {
		t.Fatalf("a card of %v is %v high afterwards", wide, again)
	}
	d.tap("自己改")
	const first = "先在自己的设备上试一周，每天看一遍崩溃报告，没有新问题再往下走，"
	d.tt.Type(first)
	wide = resize(1500)
	if narrow := resize(460); narrow < wide+26 {
		t.Fatalf("a text of %v is %v high on a narrow page", wide, narrow)
	}
	d.tt.Type("再给大家用。")
	if got := m.places[0].draft.Text(); !strings.Contains(got, first+"再给大家用。") {
		t.Fatalf("the text is now %q", got)
	}
}

// The cards and the user's own text are as high as what they hold: at any zoom
// of the page, and when long code in them is unfolded.
// Headings and footnotes have the numbers of the whole text, wherever the page
// shows them.
func TestMergePageNumbersTheWholeText(t *testing.T) {
	text := func(section string) string {
		return "---\narcmd-heading-numbering: true\n---\n# 手册\n\n## 准备\n\n先看说明[^a]。\n\n" + section + "## 上线\n\n按计划上线。\n\n[^a]: 旧版说明\n\n[^b]: 新版说明\n"
	}
	d := newSyncDemo(t, "手册.md", [3]string{text(""), text("## 灰度\n\n先覆盖一成用户[^b]。\n\n"), text("## 内测\n\n先开放给内测用户[^b]。\n\n")}, persistedConflict{})
	d.tap("解决冲突")
	m := d.merge()
	outlined := func(want string) {
		t.Helper()
		if !slices.Contains(d.tt.Texts(), want) {
			t.Fatalf("%q is not in the outline: %q", want, d.tt.Texts())
		}
	}
	outlined("1 准备")
	outlined("3 上线")
	p := m.places[0]
	card := m.passages[m.slotOf(p)+"b"]
	if n := card.options.Changes.Numbers; n == nil || !strings.Contains(fmt.Sprint(*n), "b:2") {
		t.Fatalf("the footnotes in a card: %+v", n)
	}
	d.tap("采用云端")
	chosen := p.sides[1].blocks[0].ID
	if n := fmt.Sprint(*m.page.marks.Numbers); !strings.Contains(n, chosen+":2") {
		t.Fatalf("the heading that was chosen, %s, has no number: %s", chosen, n)
	}
	outlined("3 上线")
}

func TestMergePlacesFitWhatTheyHold(t *testing.T) {
	code := func(region string) string {
		return "# 部署\n\n先看脚本。\n\n```bash\ndeploy --region " + region + "\n" + strings.Repeat("echo step\n", 40) + "```\n\n之后再看日志。\n"
	}
	d := newSyncDemo(t, "部署.md", [3]string{code("cn"), code("cn-north"), code("cn-south")}, persistedConflict{})
	d.a.prefs.CodeMaxHeight = 200
	d.a.savePrefs()
	d.tt.Resize(1360, 1600)
	settleMerge(d.tt)
	d.tap("解决冲突")
	m := d.merge()
	fits := func(when string) (slot float32) {
		t.Helper()
		p := m.places[0]
		for _, side := range []string{"a", "b"} {
			ps := m.passages[m.slotOf(p)+side]
			if ps == nil {
				t.Fatalf("%s: no card %q", when, side)
			}
			_, h, view, ok := ps.ed.PlaceView(editor.Place{Blocks: []string{ps.ed.Doc.Blocks[1].ID}})
			if !ok || h < 200 || h > ps.cardHeight || h < ps.cardHeight-24 || view != ps.page {
				t.Fatalf("%s: %.0f high in %.0f, on a page %.0f high in %.0f", when, h, ps.cardHeight, ps.page, view)
			}
		}
		rc, _ := m.ed.SlotRect(m.slotOf(p))
		top, h, _, _ := m.ed.PlaceView(m.placeOf(p))
		next, _ := m.ed.BlockRect(m.page.doc.Blocks[len(m.page.doc.Blocks)-1].ID)
		if end := top + m.ed.Scroll.Y() + h; end > next.Y || next.Y-end > 40 {
			t.Fatalf("%s: the place ends at %.0f, and what follows begins at %.0f", when, end, next.Y)
		}
		return rc.H
	}
	at := fits("folded")
	for _, zoom := range []float32{1.5, .75, 1} {
		d.a.setPageZoomFor(d.a.doc, zoom)
		settleMerge(d.tt)
		fits(fmt.Sprintf("at %.0f%%", zoom*100))
	}
	if got := fits("back at 100%"); got != at {
		t.Fatalf("the place is %.0f high now, not %.0f", got, at)
	}
	card := slices.IndexFunc(d.tt.AccessAll(), func(n ui.AccessInfo) bool { return n.Role == ui.RoleButton && n.Name == "采用本机" })
	text := d.tt.AccessAll()[card+2].Bounds
	unfold := ui.Point{X: text.Center().X, Y: text.Y + text.H - 30} // below the code
	d.tt.MoveTo(unfold)
	d.tt.Frame()
	d.tt.ClickAt(unfold)
	settleMerge(d.tt)
	if got := fits("unfolded"); got < at+300 {
		t.Fatalf("the place is %.0f high now, was %.0f", got, at)
	}
}

// The strip and what a conflict offers stand on the paper of the space, which
// can be dark on a light desktop and light on a dark one.
func TestMergeTakesTheColorsOfThePaper(t *testing.T) {
	for _, shot := range mergeShots {
		if !slices.Contains([]string{"offer", "failed", "gone", "picked"}, shot.name) {
			continue
		}
		for _, paper := range []string{space.AppearanceLight, space.AppearanceDark} {
			t.Run(shot.name+"-"+paper, func(t *testing.T) {
				page := func(darkDesktop bool) image.Image {
					d := shot.open(t)
					d.tt.Resize(1360, 820)
					d.a.state.ActiveSpace().Theme = &space.Theme{Colors: []string{"#10B981"}, Intensity: .6, Appearance: paper}
					d.tt.SetDark(darkDesktop)
					d.a.modelChanged()
					settleMerge(d.tt)
					if shot.do != nil {
						shot.do(d)
					}
					settleMerge(d.tt)
					return d.tt.Image()
				}
				light, dark := page(false), page(true)
				n, where := 0, image.Rectangle{}
				for y := 56; y < 800; y++ { // inside the card
					for x := 246; x < 915; x++ {
						if light.At(x, y) != dark.At(x, y) {
							n++
							where = where.Union(image.Rect(x, y, x+1, y+1))
						}
					}
				}
				if n > 0 {
					t.Errorf("%d pixels at %v follow the desktop", n, where)
				}
			})
		}
	}
}

// Several places that stand under no heading, or under the same one, are told
// apart in the panel by what they say.
func TestMergePlacesHaveNamesOfTheirOwn(t *testing.T) {
	for name, c := range map[string]struct{ head, last string }{
		"no heading":   {"", ""},
		"one heading":  {"## 安排\n\n", ""},
		"another, too": {"## 安排\n\n", "\n## 其他\n\n名单一。\n"},
	} {
		t.Run(name, func(t *testing.T) {
			text := func(a, b, c2 string) string {
				return c.head + "早会" + a + "。\n\n中间不变。\n\n晚会" + b + "。\n" + strings.Replace(c.last, "名单一", "名单"+c2, 1)
			}
			d := newGitDemo(t)
			d.write("安排.md", text("九点", "七点", "一"))
			d.commit("写安排", "", "林夏", d.now)
			d.push()
			other := t.TempDir()
			d.must(cloneInto(d.bare, other))
			writeGitTestDoc(t, other, "安排.md", text("十点", "八点", "二"))
			gitCommitAt(t, other, "改安排", "", "周远", d.now)
			d.must(pushFrom(other))
			d.write("安排.md", text("十一点", "九点", "三"))
			d.commit("改安排", "", "林夏", d.now)
			d.show()
			d.a.gitPull()
			settleGit(d.tt)
			d.a.gitResolve("安排.md")
			settleMerge(d.tt)
			var got []string
			for _, p := range d.merge().places {
				got = append(got, d.merge().placeName(p))
			}
			want := []string{"早会十一点。", "晚会九点。"}
			if c.last != "" {
				want = append(want, "其他")
			}
			if !slices.Equal(got, want) {
				t.Fatalf("the places are called %q, want %q", got, want)
			}
			d.has(want...)
		})
	}
}
