package app

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/merge"
	"github.com/Ciao1019/ArcMD/internal/plugin"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/trashbin"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// files are the changed files the panel knows of in the space id.
func (d *cloudDemo) files(id string) map[string]cloudFile {
	out := map[string]cloudFile{}
	for _, f := range d.a.cloudRows(id) {
		out[f.path] = f
	}
	return out
}

// forgets has the sync not keep what a file was when it was last synced.
func (d *cloudDemo) forgets(rel string) {
	d.t.Helper()
	sum := sha256.Sum256([]byte(d.here() + "\x00" + rel))
	d.must(os.Remove(filepath.Join(d.a.cloudSyncStateDir(), "base_"+hex.EncodeToString(sum[:])[:32]+".txt")))
}

func (d *cloudDemo) here() string { return d.a.state.ActiveSpace().ID }

// says reports whether one of the texts is just this one.
func (d *cloudDemo) says(text string) bool { return slices.Contains(d.tt.Texts(), text) }

func (d *cloudDemo) foot(want ...string) {
	d.t.Helper()
	f := d.a.cloudFoot()
	got := []string{f.title, f.sub, f.button, f.reason}
	for len(want) < len(got) {
		want = append(want, "")
	}
	if !slices.Equal(got, want) {
		d.t.Fatalf("the last line says %q, expected %q", got, want)
	}
	for _, text := range want {
		if text != "" {
			d.has(text)
		}
	}
}

func TestCloudPanelSinceTheLastSync(t *testing.T) {
	cloudPlaces(t, func(t *testing.T, d *cloudDemo) {
		d.changes(4)
		d.show()
		d.has("变更", "Personal", "本机改动", "4", "周会纪要", "Ideas", "发布清单", "旧版路线图草稿", "+3", "新建", "已删除", "10 分钟前", "今天 11:02")
		d.lacks("需要你决定", "其他空间", "和云端一致")
		d.foot("上次同步 14:20", "4 篇文档等待上传", "立即同步")
		last := float32(0)
		for _, name := range []string{"周会纪要", "Ideas", "发布清单", "旧版路线图草稿"} {
			if y := d.spot(name).Y; y <= last {
				t.Fatalf("%q is not below what was written after it", name)
			} else {
				last = y
			}
		}
		d.click("收起面板")
		if d.a.cloud.open || d.tt.HasText("本机改动") {
			t.Fatal("expected the panel closed")
		}
	})
}

// TestCloudPanelKnowsWhatChanged covers what a file can be since the last
// sync.
func TestCloudPanelKnowsWhatChanged(t *testing.T) {
	d := newCloudDemo(t)
	const lone = "没留旧内容.md"
	d.write(lone, gitLines("没留旧内容", 4))
	d.sync()
	d.forgets(lone)

	d.add(gitDemoIdeas, "再写一条。\n")
	d.add(lone, "再写一条。\n")
	d.write(gitDemoPicture, "\x89PNG\r\n\x1a\n\x00second")
	d.write(gitDemoRoadmap, d.read(gitDemoRoadmap)) // written again, but the same
	d.write("assets/封面.png", "\x89PNG\r\n\x1a\n\x00cover")
	d.write("录音.xyz", "\x00\x01") // the sync leaves it alone
	d.write(".arcmd/history/x.md", "# 隐藏\n")
	d.must(os.Remove(filepath.Join(d.root, gitDemoOld)))
	d.a.prefs.NoAutosave = true
	d.a.refreshTree()
	d.a.open("Welcome.md")
	d.a.doc.ed.SetSelection(0, 0)
	d.a.doc.ed.ReplaceText(nil, "New ")
	d.a.openCloudPanel()
	d.settle()

	got := d.files(d.here())
	want := map[string]cloudFile{
		gitDemoIdeas:    {status: merge.StatusModified, added: 1, counted: true},
		lone:            {status: merge.StatusModified},
		gitDemoPicture:  {status: merge.StatusModified},
		"assets/封面.png": {status: merge.StatusAdded},
		gitDemoOld:      {status: merge.StatusDeleted},
		"Welcome.md":    {status: merge.StatusModified, added: 2, removed: 1, counted: true},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for rel, w := range want {
		g := got[rel]
		if g.status != w.status || g.added != w.added || g.removed != w.removed || g.counted != w.counted {
			t.Fatalf("%s: got %+v, expected %+v", rel, g, w)
		}
	}
	d.has("已修改", "首页截图.png", "封面.png")
	d.foot("上次同步 刚刚", "6 个文件等待上传", "立即同步")

	// What is as it was again is no change.
	d.a.doc.ed.Undo()
	d.write(gitDemoIdeas, gitLines("Ideas", 6))
	d.a.onCloudFilesChanged(d.here())
	d.settle()
	got = d.files(d.here())
	if _, ok := got["Welcome.md"]; ok || len(got) != 4 {
		t.Fatalf("got %+v", got)
	}
}

// TestCloudPanelComparesDatabases checks the files of which only ArcMD keeps
// what they were when they were last synced.
func TestCloudPanelComparesDatabases(t *testing.T) {
	d := newCloudDemo(t)
	const old = "旧格式.arcmd"
	writeTasks(t, d.root)
	text, err := editor.ImportMarkdown("# 旧格式\n\n第一段。\n").EncodeFile()
	d.must(err)
	d.write(old, text)
	d.sync()
	addTask(t, d.root, "发布说明")
	d.write(old, strings.Replace(text, "第一段", "第二段", 1))
	d.show()
	for _, rel := range []string{docDemoTasks, old} {
		if f := d.files(d.here())[rel]; !f.counted || f.added == 0 {
			t.Fatalf("%s: got %+v", rel, f)
		}
		d.a.cloudReview(d.here(), rel)
		settleGit(d.tt)
		d.has("和上次同步时相比")
	}

	// What an earlier sync left is not what was last synced.
	d.sync()
	writeCloudBaseSnapshot(d.a.cloudSyncStateDir(), d.here(), docDemoTasks, "# 任务\n")
	addTask(t, d.root, "定价说明")
	d.click("重新读取")
	settleGit(d.tt)
	if f, ok := d.files(d.here())[docDemoTasks]; !ok || f.counted {
		t.Fatalf("got %+v", f)
	}
	d.a.cloudReview(d.here(), docDemoTasks)
	settleGit(d.tt)
	d.has("没有保留上次同步时的内容，看不到改了哪里。")
}

func TestCloudPanelShowsAChange(t *testing.T) {
	cloudPlaces(t, func(t *testing.T, d *cloudDemo) {
		d.changes(4)
		d.show()
		d.click("周会纪要")
		settleGit(d.tt)
		r := d.a.reviewFor(d.a.doc)
		if r == nil || d.a.doc.rel != gitDemoMinutes || !d.a.cloudReviewing(d.here(), gitDemoMinutes) {
			t.Fatal("the page does not show what changed")
		}
		d.has("和上次同步时相比", "返回编辑")
		d.click("发布清单")
		settleGit(d.tt)
		d.has("新建的文档，还没有上传")
		d.click("旧版路线图草稿")
		settleGit(d.tt)
		d.has("已经在本机删除，下次同步时云端也会删除")
		d.tap("关闭")
		if d.a.cloudReviewing(d.here(), gitDemoOld) {
			t.Fatal("the page of changes stays")
		}
	})
}

func TestCloudPanelFollowsSaves(t *testing.T) {
	d := newCloudDemo(t)
	d.show()
	d.has("和云端一致", "改过的文档会出现在这里")
	d.lacks("本机改动")
	d.foot("上次同步 14:20", "没有等待上传的文档", "立即同步")

	d.a.doc.ed.SetSelection(0, 0)
	d.a.doc.ed.ReplaceText(nil, "New ")
	d.must(d.a.doc.save())
	settleGit(d.tt)
	d.has("本机改动", "+2", "−1")
	d.lacks("和云端一致")
	d.foot("上次同步 14:20", "1 篇文档等待上传", "立即同步")

	d.click("立即同步")
	settleGit(d.tt)
	d.has("和云端一致")
	d.lacks("本机改动")
	if got := d.cloudHas(d.a.state.ActiveSpace(), gitDemoIdeas); got != d.read(gitDemoIdeas) {
		t.Fatalf("the cloud has %q", got)
	}
}

// TestCloudPanelWithoutRoom checks that nothing of a conflict's card is cut
// off when three cards share a narrow window.
func TestCloudPanelWithoutRoom(t *testing.T) {
	d := newCloudDemo(t)
	d.conflicts(gitDemoMinutes)
	d.sync()
	d.changes(3)
	d.others()
	d.a.prefs.PanelPlace = prefs.PanelBottom
	for _, width := range []float32{640, 700, 1360} {
		d.tt.Resize(width, 700)
		d.show()
		settleGit(d.tt)
		card := d.sideParts()[sideConflicts]
		button, ok := d.tt.AccessNamed("解决「周会纪要」的冲突")
		if !ok || button.Bounds.X+button.Bounds.W > card.X+card.W-10 {
			t.Fatalf("%v wide: the button is at %v in the card at %v", width, button.Bounds, card)
		}
		// What is cut shows whole under the pointer.
		says, _ := d.tt.Find("两边都改过 · 2 处冲突")
		d.tt.MoveTo(says.Center())
		d.tt.Advance(time.Second)
		if whole := strings.Count(strings.Join(d.tt.Texts(), "\n"), "两边都改过 · 2 处冲突") == 2; whole != (width < 800) {
			t.Fatalf("%v wide: a tooltip shows: %v", width, whole)
		}
		d.tt.MoveTo(d.paper().Center())
	}
}

func TestCloudPanelOtherSpaces(t *testing.T) {
	cloudPlaces(t, func(t *testing.T, d *cloudDemo) {
		d.changes(2)
		d.others()
		d.show()
		d.has("其他空间", "1", "工作", "3 篇改动")
		d.lacks("季度复盘")
		d.foot("上次同步 14:20", "2 篇文档等待上传", "立即同步") // it is about this space

		d.click("工作")
		d.has("季度复盘", "+12", "客户名单", "旧合同说明", "已删除", "今天 10:05", "昨天 17:30")
		here := d.here()
		d.click("季度复盘")
		settleGit(d.tt)
		if d.here() != here || !d.a.cloudReviewing(d.work.ID, cloudDemoReview) {
			t.Fatal("expected the changes of the other space without a switch to it")
		}
		d.has("和上次同步时相比")

		d.menu(cloudDemoReview)
		d.has("打开", "复制路径")
		d.lacks("放弃改动…")
		d.press("复制路径")
		if got := d.tt.Clipboard(); got != cloudDemoReview {
			t.Fatalf("copied %q", got)
		}
		d.menu(cloudDemoReview)
		d.press("打开")
		if d.here() != d.work.ID || d.a.doc.rel != cloudDemoReview {
			t.Fatalf("expected the document opened in its space, got %s", d.a.doc.rel)
		}
		// Now it is the current space, and the other one has two.
		d.has("本机改动", "3", "其他空间", "Personal", "2 篇改动")
	})
}

// TestCloudPanelFollowsTheNamesOfSpaces has the spaces get other names while the
// panel shows them, the current one in the sidebar and another one by the
// command line, which sets its icon, too.
func TestCloudPanelFollowsTheNamesOfSpaces(t *testing.T) {
	d := newCloudDemo(t)
	const rel, copied = "封面.png", "封面 (冲突副本 2026-10-15 1001).png"
	sides := mergeDemoText(t, gitDemoPicture)
	d.workWrites(rel, sides[1])
	d.workWrites(copied, sides[2])
	d.others()
	d.show()
	here := d.a.state.ActiveSpace()
	count := func(text string) (n int) {
		for _, shown := range d.tt.Texts() {
			n += b2i(shown == text)
		}
		return n
	}
	was := [3]int{count(here.Name), count(d.work.Name), count(d.work.Icon)}
	d.a.editSpaceProperty(here, "name")
	d.a.spaceForm.name = "我的笔记"
	d.a.submitSpace()
	d.work.Name = "项目"
	d.work.SetIcon("🚀", "")
	d.a.modelChanged()
	d.settle()
	if now := [3]int{count("我的笔记"), count("项目"), count("🚀")}; now != was || was[0] < 2 || was[1] < 2 {
		t.Fatalf("the names show %v times, before %v: %q", now, was, d.tt.Texts())
	}
	d.press("项目，3 篇改动")
}

// TestCloudPanelManyFiles checks that a long list shows its first files, and
// all of them when asked to.
func TestCloudPanelManyFiles(t *testing.T) {
	d := newCloudDemo(t)
	for i := range 60 {
		d.write(filepath.ToSlash(filepath.Join("many", "第"+string(rune('A'+i/26))+string(rune('a'+i%26))+".md")), "# 新\n")
	}
	d.add(gitDemoRoadmap, "最新的一条。\n")
	d.must(os.Chtimes(filepath.Join(d.root, gitDemoRoadmap), time.Now().Add(time.Hour), time.Now().Add(time.Hour)))
	d.show()
	rows := func() (n int) {
		for _, el := range d.tt.AccessAll() {
			if strings.HasPrefix(el.Name, "第") {
				n++
			}
		}
		return n
	}
	more := gitPlural("还有 %d 个文件", 61-cloudFewFiles)
	d.has("61", more)
	d.tt.Scroll(d.spot("Q4 产品路线图"), 0, 4000)
	d.settle()
	if n := rows(); n != cloudFewFiles-1 {
		t.Fatalf("%d rows", n)
	}
	d.must(d.tt.Click(more))
	d.settle()
	if n := rows(); n != 60 {
		t.Fatalf("%d rows", n)
	}
	d.lacks(more)
}

// TestCloudPanelFillsWhileACardComes checks that a long list beside the document
// gives way as another card grows, and takes the place back as that one goes.
func TestCloudPanelFillsWhileACardComes(t *testing.T) {
	d := newCloudDemo(t)
	for i := range 60 {
		d.write(fmt.Sprintf("many/%d.md", i), "# 新\n")
	}
	d.tt.Resize(1280, 480)
	d.show()
	fills := func(when string) {
		t.Helper()
		steps, last := 0, float32(0)
		for ms := 0; ms < 700; ms += 16 {
			d.tt.Advance(16 * time.Millisecond)
			at := d.a.side.layout.at
			end, bottom := at[sideFoot].Y-sideMargin, float32(0)
			for _, i := range cloudParts {
				bottom = max(bottom, at[i].Y+at[i].H)
			}
			if end-bottom > 1 {
				t.Fatalf("%s, after %d ms: the cards end at %.0f, the room at %.0f", when, ms, bottom, end)
			}
			if at[sideChanges].H != last {
				steps, last = steps+1, at[sideChanges].H
			}
		}
		if steps < 5 {
			t.Fatalf("setup: %s, the list did not move", when)
		}
	}
	waits := func(files ...string) {
		sp, records := d.a.state.ActiveSpace(), []persistedConflict{}
		for _, rel := range files {
			records = append(records, persistedConflict{SpaceID: sp.ID, SpaceName: sp.Name, Path: rel, BaseText: "# 甲\n", LocalText: "# 乙\n", RemoteText: "# 丙\n"})
		}
		d.a.savePersistedConflicts(records)
		d.a.invalidateConflictsCache()
		d.a.refreshCloud(cloudAll)
		d.a.modelChanged()
	}
	waits(gitDemoRoadmap, gitDemoMinutes, gitDemoIdeas)
	fills("as the conflicts come")
	waits()
	fills("as they go")
}

// ---- what the user has to decide about

func TestCloudPanelConflicts(t *testing.T) {
	cloudPlaces(t, func(t *testing.T, d *cloudDemo) {
		d.conflicts(gitDemoRoadmap, gitDemoMinutes)
		d.write(gitDemoCheck, gitLines("发布清单", 8))
		d.sync()
		settleGit(d.tt)
		// In the order in which the panel lists them, however the sync did.
		d.has("同步完成，2 篇文档需要你决定", "周会纪要、Q4 产品路线图", "查看")
		if d.a.cloud.open || d.says("需要你决定") {
			t.Fatal("the panel opened by itself")
		}
		d.press("查看")
		d.settle()
		if !d.a.cloud.open || d.tt.HasText("同步完成，2 篇文档需要你决定") {
			t.Fatal("expected the panel in place of the notice")
		}
		d.a.open("Welcome.md")
		d.diskConflict(gitDemoCheck, "第 1 条内容。", "这里写的。", "别处写的。")
		d.settle()
		d.has("需要你决定", "3", "Q4 产品路线图", "两边都改过 · 2 处冲突", "周会纪要", "两边都改过 · 2 处冲突", "发布清单", "文件在别处改过 · 1 处冲突")
		if _, ok := d.files(d.here())[gitDemoMinutes]; ok || d.tt.HasText("本机改动") {
			t.Fatal("what is to be decided about is listed twice")
		}
		if got := d.a.cloudBadge(); got != (gitBadge{gitBadgeConflicts, 3}) {
			t.Fatalf("the button shows %+v", got)
		}
		d.foot("上次同步 刚刚", "合并完成后自动上传", "立即同步")

		// A document in conflict with the disk is not left before that is
		// settled.
		d.click("解决「发布清单」的冲突")
		settleMerge(d.tt)
		d.tap("采用这里的修改")
		d.tap("完成合并")
		settleGit(d.tt)
		if got := d.read(gitDemoCheck); !strings.Contains(got, "这里写的。") {
			t.Fatalf("got %q", got)
		}
		if got := d.a.cloudBadge(); got != (gitBadge{gitBadgeConflicts, 2}) {
			t.Fatalf("the button shows %+v", got)
		}

		// The card shows what is decided on the page.
		d.click("解决「Q4 产品路线图」的冲突")
		settleMerge(d.tt)
		if d.a.doc.rel != gitDemoRoadmap || d.merge() == nil {
			t.Fatal("expected the document with both sides")
		}
		d.has("两边都改过 · 还剩 2 处", "上线安排", "风险", "未决定", "已自动合并 2 处")
		d.tap("采用本机")
		d.has("两边都改过 · 还剩 1 处")
		d.tap("采用云端")
		d.has("两边都改过 · 都决定好了")
		d.tap("完成合并")
		d.has("需要你决定", "1")
		if got := d.read(gitDemoRoadmap); !strings.Contains(got, "10 月 20 日") || !strings.Contains(got, "周五前会有结果") || !strings.Contains(got, "一万二") || !strings.Contains(got, "看一遍数据") {
			t.Fatalf("got %q", got)
		}

		d.click("解决「周会纪要」的冲突")
		settleMerge(d.tt)
		for len(d.merge().left()) > 0 {
			d.tap("采用云端")
		}
		d.tap("完成合并")
		settleGit(d.tt)
		// The last one from the cloud was merged, so all are uploaded.
		d.has("合并完成，已经上传到云端")
		for _, rel := range []string{gitDemoRoadmap, gitDemoMinutes} {
			if got := d.cloudHas(d.a.state.ActiveSpace(), rel); got != d.read(rel) {
				t.Fatalf("the cloud has %q of %s", got, rel)
			}
		}

		if d.says("需要你决定") {
			t.Fatal("a card is left")
		}
		if got := d.a.cloudBadge(); got != (gitBadge{}) {
			t.Fatalf("the button shows %+v", got)
		}
	})
}

// TestCloudPanelSaysMerged checks the moment between a merge and its card
// leaving.
func TestCloudPanelSaysMerged(t *testing.T) {
	cloudPlaces(t, func(t *testing.T, d *cloudDemo) {
		d.conflicts(gitDemoRoadmap, gitDemoMinutes)
		d.sync()
		d.show()
		d.click("解决「周会纪要」的冲突")
		settleMerge(d.tt)
		for len(d.merge().left()) > 0 {
			d.tap("采用云端")
		}
		settleMerge(d.tt)
		d.must(d.tt.Click("完成合并"))
		d.tt.Frame()
		d.tt.Advance(200 * time.Millisecond)
		// The number is that of the cards, and the button already knows.
		if !d.says("已合并") || !d.says("2") {
			t.Fatalf("got %q", d.tt.Texts())
		}
		if got := d.a.cloudBadge(); got != (gitBadge{gitBadgeConflicts, 1}) {
			t.Fatalf("the button shows %+v", got)
		}
		settleGit(d.tt)
		if d.says("已合并") || d.says("2") {
			t.Fatal("the card stays")
		}
		d.has("需要你决定", "Q4 产品路线图")
		d.lacks("已经上传到云端") // one is still to be decided about
	})
}

// TestCloudPanelCardBesideAnother checks that a card below the document keeps
// its height while the one beside it opens.
func TestCloudPanelCardBesideAnother(t *testing.T) {
	d := newCloudDemo(t)
	d.a.prefs.PanelPlace = prefs.PanelBottom
	d.tt.Resize(1360, 820)
	d.conflicts(gitDemoRoadmap, gitDemoMinutes)
	d.sync()
	d.show()
	button := d.spot("解决「周会纪要」的冲突")
	x, y := int(button.X), int(button.Y)
	card := func() (px []color.Color) {
		img := d.tt.Image()
		for dy := range 130 {
			px = append(px, img.At(x-60, y+dy))
		}
		return px
	}
	was := card()
	d.click("解决「Q4 产品路线图」的冲突")
	settleMerge(d.tt)
	d.has("上线安排", "已自动合并 2 处")
	if d.spot("解决「周会纪要」的冲突") != button || !slices.Equal(card(), was) {
		t.Fatal("the card beside the one that opened changed")
	}
}

// TestCloudPanelFindsConflictCopies checks that a copy an older version of the
// sync left is offered beside its document, until it is gone.
func TestCloudPanelFindsConflictCopies(t *testing.T) {
	d := newCloudDemo(t)
	const kept = "Journal/周会纪要 (冲突副本 2026-10-15 1001).md"
	d.a.trashFile = os.Remove
	d.write(gitDemoMinutes, mergeDemoMinutes[1])
	d.write(kept, mergeDemoMinutes[2])
	d.show()
	d.has("需要你决定", "两边都改过 · ")
	if n := len(d.a.cloudConflicts()); n != 1 {
		t.Fatalf("%d conflicts", n)
	}
	files := d.files(d.here())
	if _, ok := files[kept]; ok {
		t.Fatal("the copy is listed as a new file")
	}
	d.foot("上次同步 14:20", "没有等待上传的文档", "立即同步") // the next sync takes what is decided

	d.must(os.Remove(filepath.Join(d.root, filepath.FromSlash(kept))))
	d.click("重新读取")
	settleGit(d.tt)
	d.lacks("需要你决定")
	if _, ok := d.files(d.here())[gitDemoMinutes]; !ok {
		t.Fatal("what changed here is not listed")
	}
}

// TestCloudCopyOfWhatWasSynced checks a copy beside a document that was synced
// since, so that what the sync keeps of it is just one of the two sides: each
// difference is asked about, and none is taken for what only the other changed.
func TestCloudCopyOfWhatWasSynced(t *testing.T) {
	for _, take := range []string{"本机", "云端"} {
		d := newCloudDemo(t)
		const kept = "Journal/周会纪要 (冲突副本 2026-10-15 1001).md"
		d.a.trashFile = os.Remove
		sides := map[string]string{"本机": mergeDemoMinutes[1], "云端": mergeDemoMinutes[2]}
		d.write(gitDemoMinutes, sides["本机"])
		d.write(kept, sides["云端"])
		d.sync()
		d.show()
		id := d.a.cloudConflicts()[0].id()
		asks := d.a.cloud.spaces[d.here()].places[id]
		d.click("解决「周会纪要」的冲突")
		settleMerge(d.tt)
		d.has("没有上次同步时的版本可以对照，只标出不一样的字。")
		d.lacks("两边第一次同步")
		m := d.merge()
		if n := len(m.left()); n < 3 || n != asks {
			t.Fatalf("%d places are asked about, and the card says %d", n, asks)
		}
		for len(m.left()) > 0 {
			d.tap("采用" + take)
		}
		d.tap("完成合并")
		if got := d.read(gitDemoMinutes); got != sides[take] || d.exists(kept) {
			t.Fatalf("got %q, the copy is there: %v", got, d.exists(kept))
		}
		if f := d.files(d.here())[gitDemoMinutes]; take == "云端" && !f.counted || f.path != "" && take == "本机" {
			t.Fatalf("what waits for the next sync is %+v", f)
		}
	}
}

// TestCloudConflictInADatabase has a sync make a copy of a database both sides
// changed, for the plugin does not put it together.
func TestCloudConflictInADatabase(t *testing.T) {
	const other = "任务/定价说明.md"
	d := newCloudDemo(t)
	d.a.trashFile = os.Remove
	writeTasks(t, d.root)
	d.sync()
	was := d.read(docDemoTasks)
	addTask(t, d.root, "定价说明")
	theirs, record := d.read(docDemoTasks), d.read(other)
	d.write(docDemoTasks, was)
	d.must(os.Remove(filepath.Join(d.root, filepath.FromSlash(other))))
	addTask(t, d.root, "发布说明")
	d.cloudGets(d.a.state.ActiveSpace(), docDemoTasks, theirs)
	d.a.closeGitToast()
	d.sync()
	settleGit(d.tt)
	d.has("同步完成，1 篇文档需要你决定", "任务")
	if got := d.a.cloudBadge(); got != (gitBadge{gitBadgeConflicts, 1}) {
		t.Fatalf("the button shows %+v", got)
	}
	d.write(other, record)

	d.tap("查看")
	settleGit(d.tt)
	d.has("需要你决定")
	for rel := range d.files(d.here()) {
		if _, ok := parseConflictCopyPath(rel); ok || rel == docDemoTasks {
			t.Fatalf("%q is listed as changed", rel)
		}
	}
	d.click("解决「任务」的冲突")
	settleMerge(d.tt)
	d.lacks("需要你决定") // the order of the rows is nothing to ask about
	db, err := database.DecodeDatabaseMarkdown(d.read(docDemoTasks))
	d.must(err)
	if got, want := strings.Join(db.Views[0].ManualOrder, " "), "任务/回归测试.md 任务/灰度名单.md 任务/官网文案.md 任务/发布说明.md 任务/定价说明.md"; got != want {
		t.Fatalf("the order is %q, want %q", got, want)
	}
	if items := d.deleted(); len(items) != 1 || !strings.HasPrefix(items[0].Path, "任务 (冲突副本 ") {
		t.Fatalf("expected the copy kept, got %+v", items)
	}
	d.sync()
	if got := d.cloudHas(d.a.state.ActiveSpace(), docDemoTasks); got != d.read(docDemoTasks) {
		t.Fatalf("the cloud has %q", got)
	}
}

// TestMergedDatabaseTellsOfItsNextConflict has the cloud change a database again
// after it was merged: the page says so, not that all of it is saved.
func TestMergedDatabaseTellsOfItsNextConflict(t *testing.T) {
	d := newCloudDemo(t)
	d.a.trashFile = os.Remove
	writeTasks(t, d.root)
	was := d.read(docDemoTasks)
	names := func(status string) string { return strings.Replace(was, `"name": "状态"`, `"name": "`+status+`"`, 1) }
	if names("进度") == was {
		t.Fatalf("setup: no column to rename in %q", was)
	}
	d.bothChange(gitDemoMinutes, mergeDemoMinutes)
	d.bothChange(docDemoTasks, [3]string{was, names("当前状态"), names("进度")})
	d.show()
	d.click("解决「任务」的冲突")
	settleMerge(d.tt)
	d.tap("采用云端")
	d.tap("完成合并")
	d.has("这篇已合并并保存，还有 1 篇需要你决定")
	d.sync()

	d.write(docDemoTasks, names("现在"))
	d.cloudGets(d.a.state.ActiveSpace(), docDemoTasks, names("阶段"))
	d.a.checkDisk()
	d.sync()
	settleGit(d.tt)
	if n := len(d.a.syncedConflicts()); n != 2 {
		t.Fatalf("%d conflicts, want 2", n)
	}
	d.has("这篇文档在本机和云端都改过")
	d.lacks("这篇已合并并保存，还有 2 篇需要你决定")
}

// TestCloudCopyHasWhatWasSynced has a sync make a copy of a file of which the
// plugin puts no two versions together. ArcMD does, by what both sides had
// before: only a place that both changed is asked about, and what one side
// deleted is gone.
func TestCloudCopyHasWhatWasSynced(t *testing.T) {
	type rows map[string]string
	tasks := func(columns []string, status rows) string {
		db := database.NewDefault("任务", database.SourceConfig{Type: database.SourceInline})
		db.ID = "db"
		for _, name := range []string{"回归测试", "灰度名单", "官网文案", "发布说明"} {
			if status[name] != "" {
				db.InlineRows = append(db.InlineRows, &database.Record{ID: name, Title: name, Props: map[string]database.Value{"prop_status": database.TextValue(status[name])}})
			}
		}
		for _, name := range columns {
			db.Properties = append(db.Properties, database.Property{ID: "column-" + name, Key: name, Name: name, Type: database.PropText})
			db.Views[0].Properties = append(db.Views[0].Properties, database.ViewProperty{PropertyID: "column-" + name, Visible: true})
		}
		text, err := database.EncodeDatabaseMarkdown(db, nil)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	note := func(first, last string) string {
		text, err := editor.ImportMarkdown("# 旧文档\n\n" + first + "\n\n中间没有动。\n\n" + last + "\n").EncodeFile()
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	const old = "Journal/旧文档.arcmd"
	for name, c := range map[string]struct {
		rel   string
		sides [3]string
		asks  int
		take  string
		want  []string
		gone  []string
	}{
		"a column here, records there": {docDemoTasks, [3]string{
			tasks(nil, rows{"回归测试": "未开始", "灰度名单": "未开始", "官网文案": "未开始"}),
			tasks([]string{"负责人"}, rows{"回归测试": "未开始", "灰度名单": "未开始", "官网文案": "未开始"}),
			tasks(nil, rows{"回归测试": "未开始", "官网文案": "已完成", "发布说明": "未开始"}),
		}, 0, "", []string{"负责人", "回归测试", "发布说明", "已完成"}, []string{"灰度名单"}},
		"the same value": {docDemoTasks, [3]string{
			tasks(nil, rows{"回归测试": "未开始", "灰度名单": "未开始"}),
			tasks(nil, rows{"回归测试": "进行中", "灰度名单": "未开始"}),
			tasks(nil, rows{"回归测试": "已完成", "官网文案": "未开始"}),
		}, 1, "采用云端", []string{"已完成", "官网文案"}, []string{"进行中", "灰度名单"}},
		"an .arcmd document": {old, [3]string{note("第一段。", "最后一段。"), note("第一段，本机改过。", "最后一段。"), note("第一段。", "最后一段，云端改过。")},
			0, "", []string{"第一段，本机改过。", "最后一段，云端改过。"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			d := newCloudDemo(t)
			d.a.trashFile = os.Remove
			d.bothChange(c.rel, c.sides)
			copies := d.a.syncedConflicts()
			if len(copies) != 1 || copies[0].ConflictCopyPath == "" {
				t.Fatalf("setup: %+v", copies)
			}
			d.sync() // another one changes nothing about it
			d.restarts()
			d.a.pluginsUI.startInstance = func(p *plugin.Installed) (plugin.Instance, error) {
				return &mockCloudSyncInstance{app: d.a, p: p}, nil
			}
			d.show()
			if n := d.a.cloud.spaces[d.here()].places[d.a.cloudConflicts()[0].id()]; n != c.asks {
				t.Fatalf("the card says %d places", n)
			}
			d.click("解决「" + vault.Title(c.rel) + "」的冲突")
			settleMerge(d.tt)
			d.lacks("没有上次同步时的版本可以对照，只标出不一样的字。")
			if c.asks > 0 || !vault.IsDatabase(c.rel) { // one is put together by its entries, and has nothing to show then
				if n := len(d.merge().left()); n != c.asks {
					t.Fatalf("asks about %d places, want %d: %q", n, c.asks, d.tt.Texts())
				}
				if c.asks == 0 {
					d.has("两边改的地方不重叠，已经合到一起")
				} else {
					d.has("上次同步时")
					d.tap(c.take)
				}
				d.tap("完成合并")
			}
			d.noMerge()
			got := d.read(c.rel)
			shows := got
			if vault.IsDatabase(c.rel) { // without what a value may be
				shows = database.SnapshotMarkdown(got)
			}
			for _, want := range c.want {
				if !strings.Contains(shows, want) {
					t.Errorf("no %q in %q", want, shows)
				}
			}
			for _, gone := range c.gone {
				if strings.Contains(shows, gone) {
					t.Errorf("%q is still in %q", gone, shows)
				}
			}
			if d.exists(copies[0].ConflictCopyPath) || len(d.a.syncedConflicts()) != 0 {
				t.Error("the copy still waits")
			}
			if _, kept := readCloudBaseSnapshot(d.a.cloudSyncStateDir(), d.here(), beforeCopy(copies[0].ConflictCopyPath)); kept {
				t.Error("what both had is still kept")
			}
			d.sync()
			if there := d.cloudHas(d.a.state.ActiveSpace(), c.rel); there != got || len(d.cloudCopies()) != 0 {
				t.Errorf("the cloud has %q and the copies %q", there, d.cloudCopies())
			}
		})
	}
}

// TestCopiedTexts checks when what a file was at the last sync counts for its
// conflict copy: a wrong one would have the merge delete what only one side
// has.
func TestCopiedTexts(t *testing.T) {
	const rel, copied, was = "任务.db.md", "任务 (冲突副本 2026-10-15 1001).db.md", "both had this"
	before := persistedBaseline{Version: 1, Target: "s3|one", Files: map[string]persistedBaselineRow{rel: {LocalSHA256: textSum(was)}}}
	after := func(target string, files ...string) persistedBaseline {
		out := persistedBaseline{Version: 1, Target: target, Files: map[string]persistedBaselineRow{}}
		for _, rel := range files {
			out.Files[rel] = persistedBaselineRow{LocalSHA256: textSum("this side")}
		}
		return out
	}
	unknown := before
	unknown.Files = map[string]persistedBaselineRow{rel: {LocalSHA256: "merged-pending-upload"}}
	for name, c := range map[string]struct {
		kept   string
		before persistedBaseline
		after  persistedBaseline
		want   bool
	}{
		"the last sync":               {was, before, after("s3|one", rel, copied), true},
		"another place in the cloud":  {was, before, after("s3|two", rel, copied), false},
		"a sync that wrote no record": {was, before, before, false},
		"an older text":               {"older", before, after("s3|one", rel, copied), false},
		"a text not uploaded":         {was, unknown, after("s3|one", rel, copied), false},
		"never synced":                {was, after("s3|one"), after("s3|one", rel, copied), false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			records := func(last persistedBaseline) {
				out, err := json.Marshal(last)
				if err == nil {
					err = os.WriteFile(cloudBaselineFile(dir, "a"), out, 0o600)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			records(c.before)
			writeCloudBaseSnapshot(dir, "a", rel, c.kept)
			writeCloudBaseSnapshot(dir, "a", beforeCopy(copied), "of a copy that had this name")
			texts := &copiedTexts{}
			texts.of(dir, "a")(rel, copied)
			records(c.after)
			texts.keep(dir)
			got, ok := readCloudBaseSnapshot(dir, "a", beforeCopy(copied))
			if ok != c.want || ok && got != was {
				t.Fatalf("kept %q, %v", got, ok)
			}
			forgetLastSync(dir, "a")
			if _, ok := readCloudBaseSnapshot(dir, "a", beforeCopy(copied)); ok {
				t.Fatal("it is still there when the last sync is forgotten")
			}
		})
	}
}

// bothChange has this device and the cloud change the file rel after a sync,
// and syncs again. sides are what both had, what is here and what the cloud has.
func (d *cloudDemo) bothChange(rel string, sides [3]string) {
	d.t.Helper()
	d.write(rel, sides[0])
	d.a.checkDisk()
	d.sync()
	d.write(rel, sides[1])
	d.cloudGets(d.a.state.ActiveSpace(), rel, sides[2])
	d.a.checkDisk()
	d.a.closeGitToast()
	d.sync()
	settleGit(d.tt)
}

// cloudCopies are the conflict copies the cloud has.
func (d *cloudDemo) cloudCopies() (copies []string) {
	d.dav.mu.Lock()
	defer d.dav.mu.Unlock()
	for rel := range d.dav.files {
		if _, ok := parseConflictCopyPath(rel); ok {
			copies = append(copies, rel)
		}
	}
	return copies
}

// keeps reports whether 最近删除 has a file with this content.
func (d *gitDemo) keeps(content string) bool {
	return slices.ContainsFunc(d.deleted(), func(it trashbin.Item) bool {
		data, err := os.ReadFile(filepath.Join(d.a.bin.Dir, it.ID, "item"))
		return err == nil && string(data) == content
	})
}

// apartDatabases are three versions of a database. On both devices it was made
// anew since, with another column, as an import makes one. Each has a column of
// titles of its own, and there is no database with both of them.
func apartDatabases(t *testing.T) (out [3]string) {
	t.Helper()
	for i, column := range []string{"", "负责人", "截止日期"} {
		db := database.NewDefault("任务", database.SourceConfig{Type: database.SourceInline})
		db.ID = "db"
		for _, name := range []string{"回归测试", "灰度名单", "官网文案"} {
			db.InlineRows = append(db.InlineRows, &database.Record{ID: name, Title: name, Props: map[string]database.Value{"prop_status": database.TextValue("未开始")}})
		}
		if column != "" {
			id := "column-" + column
			db.Properties = append(db.Properties, database.Property{ID: id, Key: "field", Name: column, Type: database.PropText})
			db.Views[0].Properties = append(db.Views[0].Properties, database.ViewProperty{PropertyID: id, Visible: true})
			db.InlineRows[0].Props[id] = database.TextValue(column + "一")
		}
		text, err := database.EncodeDatabaseMarkdown(db, nil)
		if err != nil {
			t.Fatal(err)
		}
		if column != "" {
			text = strings.ReplaceAll(text, `"prop_title"`, `"title-`+column+`"`)
		}
		out[i] = text
	}
	return out
}

// syncNotes has a sync find that both sides changed the file rel, and only note
// what is in the cloud, as the first versions of the plugin do.
func (d *cloudDemo) syncNotes(rel string, sides [3]string) {
	d.t.Helper()
	sp, sum := d.a.state.ActiveSpace(), md5.Sum([]byte(sides[2]))
	d.cloudGets(sp, rel, sides[2])
	d.a.savePersistedConflicts([]persistedConflict{{
		SpaceID: sp.ID, SpaceName: sp.Name, Path: rel, BaseText: sides[0], LocalText: sides[1], RemoteText: sides[2],
		RemoteETag: hex.EncodeToString(sum[:]), RemoteSize: int64(len(sides[2])),
	}})
	d.a.refreshTree()
}

// columns names the columns of the database in the file text.
func columns(t *testing.T, text string) string {
	t.Helper()
	db, err := database.DecodeDatabaseMarkdown(text)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range db.Properties {
		names = append(names, p.Name)
	}
	return strings.Join(names, " ")
}

// TestCloudDatabasesThatDoNotFit has the user take one of two databases that
// cannot be put together, whether the sync made a copy of the other device's or
// only noted what was in it. The one not taken is kept.
func TestCloudDatabasesThatDoNotFit(t *testing.T) {
	const copied = "任务 (冲突副本 2026-10-15 1001).db.md"
	sides := apartDatabases(t)
	for _, noted := range []bool{true, false} {
		for side, take := range []string{"采用本机", "采用云端"} {
			d := newCloudDemo(t)
			d.a.trashFile = os.Remove
			if noted {
				d.write(docDemoTasks, sides[0])
				d.sync()
				d.write(docDemoTasks, sides[1])
				d.syncNotes(docDemoTasks, sides)
			} else {
				d.write(docDemoTasks, sides[1])
				d.write(copied, sides[2])
				d.a.refreshTree()
			}
			if side == 0 {
				d.show()
				d.has("两边都换过这个文件")
				d.click("解决「任务」的冲突")
			} else if noted { // the panel stays closed, and was not read
				d.a.open(docDemoTasks)
				settleMerge(d.tt)
				d.tap("解决冲突")
			} else {
				d.a.open(copied)
				settleMerge(d.tt)
				d.tap("合并到原文档")
			}
			settleMerge(d.tt)
			m := d.merge()
			if m.whole == nil {
				t.Fatalf("noted %v: the page asks about lines: %q", noted, mergePageLines(m.mergeText))
			}
			d.has("两边都换过「任务」")
			d.click(take)
			settleMerge(d.tt)

			want, other := columns(t, sides[1+side]), sides[2-side]
			if got := columns(t, d.read(docDemoTasks)); got != want {
				t.Fatalf("noted %v, %s: the columns are %q, want %q", noted, take, got, want)
			}
			if d.a.doc.dbView == nil || columns(t, d.a.doc.text()) != want {
				t.Fatalf("noted %v, %s: the open database is another one", noted, take)
			}
			if inTrash, inHistory := d.keeps(other), d.kept(docDemoTasks, other) > 0; inTrash == inHistory || inHistory != (noted && side == 0) {
				t.Fatalf("noted %v, %s: in the trash %v, in the history %v", noted, take, inTrash, inHistory)
			}
			if len(d.a.syncedConflicts()) > 0 || len(d.a.merges) > 0 || d.exists(copied) {
				t.Fatalf("noted %v, %s: something is left to decide: %+v", noted, take, d.a.syncedConflicts())
			}
			d.sync()
			settleGit(d.tt)
			if got := columns(t, d.cloudHas(d.a.state.ActiveSpace(), docDemoTasks)); got != want || len(d.a.syncedConflicts()) > 0 {
				t.Fatalf("noted %v, %s: the cloud has %q, want %q; conflicts %+v", noted, take, got, want, d.a.syncedConflicts())
			}
		}
	}
}

// TestCloudBrokenDatabase has the user take a database that ArcMD cannot open.
// It cannot show its version history either, so the other one goes to
// Recently Deleted.
func TestCloudBrokenDatabase(t *testing.T) {
	sides := apartDatabases(t)
	sides[1] = strings.Replace(sides[1], `"version": `, `"version": 9`, 1)
	d := newCloudDemo(t)
	d.write(docDemoTasks, sides[0])
	d.sync()
	d.write(docDemoTasks, sides[1])
	d.syncNotes(docDemoTasks, sides)
	d.a.open(docDemoTasks)
	settleMerge(d.tt)
	if d.a.doc.loadErr == nil {
		t.Fatal("setup: it can be opened")
	}
	d.tap("解决冲突")
	d.must(d.tt.Click("采用本机"))
	d.tells("没有采用的那份在「最近删除」里")
	if !d.keeps(sides[2]) || d.kept(docDemoTasks, "截止日期") > 0 || d.read(docDemoTasks) != sides[1] {
		t.Fatalf("in the trash %v, in the history %d", d.keeps(sides[2]), d.kept(docDemoTasks, "截止日期"))
	}
}

// TestCloudHasADocumentOfANewerArcMD has the cloud get a document that this
// ArcMD cannot read, before or while the user settles what is different. One of
// the two is taken whole then.
func TestCloudHasADocumentOfANewerArcMD(t *testing.T) {
	const rel, own = "Journal/旧文档.arcmd", "第一段，我自己写的。"
	encode := func(text string) string {
		out, err := editor.ImportMarkdown(text).EncodeFile()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	base, mine, theirs := encode("# 旧文档\n\n第一段。\n"), encode("# 旧文档\n\n第一段，本机改过。\n"), encode("# 旧文档\n\n第一段，云端改过。\n")
	newer := func(text string) string {
		return regexp.MustCompile(`"version": \d+`).ReplaceAllString(text, fmt.Sprintf(`"version": %d`, model.CurrentVersion+1))
	}
	for side, take := range []string{"采用本机", "采用云端"} {
		for _, while := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, meanwhile %v", take, while), func(t *testing.T) {
				says := newer(theirs)
				if while {
					says = theirs
				}
				d := newSyncDemo(t, rel, [3]string{base, mine, says}, persistedConflict{})
				d.tap("解决冲突")
				if while {
					d.writeOwn(own, true)
					list := d.a.loadPersistedConflicts()
					list[0].RemoteText = newer(theirs)
					d.a.savePersistedConflicts(list)
					d.a.refreshMerges()
					d.a.modelChanged()
					settleMerge(d.tt)
					d.noMerge()
					d.tap("解决冲突")
				}
				if d.merge().whole == nil {
					t.Fatal("the page asks about lines")
				}
				d.must(d.tt.Click(take))
				d.tells("「旧文档」已合并并保存")
				if while {
					d.tells("「旧文档」没有用上你写的内容")
				}
				settleMerge(d.tt)
				if want := [2]string{mine, newer(theirs)}[side]; d.read(rel) != want {
					t.Fatalf("the file has %q", d.read(rel))
				}
				if n := d.kept(rel, own); n > 0 != while {
					t.Fatalf("%d versions with the user's own text", n)
				}
			})
		}
	}

	// What both had once is of no use when it cannot be read.
	d := newSyncDemo(t, rel, [3]string{newer(base), mine, theirs}, persistedConflict{})
	d.tap("解决冲突")
	if m := d.merge(); m.whole != nil || len(m.places) != 1 || !slices.Equal(m.places[0].sides[0].lines, []string{"第一段，本机改过。"}) {
		t.Fatalf("whole %v, %d places: %q", m.whole != nil, len(m.places), mergePageLines(m.mergeText))
	}

	// The open document is compared as Markdown, which may begin with a brace.
	d = newSyncDemo(t, rel, [3]string{encode("{待定} 第一段。\n"), encode("{待定} 第一段，本机改过。\n"), encode("{待定} 第一段，云端改过。\n")}, persistedConflict{})
	d.tap("解决冲突")
	if m := d.merge(); m.whole != nil || len(m.places) != 1 {
		t.Fatalf("one of them is to be taken whole: %v", m.whole != nil)
	}
}

// TestCloudVersionStays checks that the cloud's version of a document stays in
// the versions when it is not taken. An ordinary one that has it already would
// be replaced by the next.
func TestCloudVersionStays(t *testing.T) {
	const rel = "Journal/旧文档.arcmd"
	base, err := editor.ImportMarkdown("# 旧文档\n\n第一段。\n").EncodeFile()
	if err != nil {
		t.Fatal(err)
	}
	mine := strings.Replace(base, "第一段。", "第一段，本机改过。", 1)
	newer := fmt.Sprintf(`"version": %d`, model.CurrentVersion+1)
	theirs := regexp.MustCompile(`"version": \d+`).ReplaceAllString(base, newer)
	d := newSyncDemo(t, rel, [3]string{base, mine, theirs}, persistedConflict{})
	root, now := d.a.historyRoot(d.a.state.ActiveSpace()), time.Now()
	d.must(history.Record(root, rel, theirs, now, false))
	d.tap("解决冲突")
	d.must(d.tt.Click("采用本机"))
	d.tells("「旧文档」已合并并保存", "没有采用的那份在版本历史里")
	d.must(history.Record(root, rel, base, now.Add(time.Minute), false))
	if n := d.kept(rel, newer); n != 1 {
		t.Fatalf("%d versions with what the cloud had", n)
	}
}

// TestCloudDatabaseStopsFitting changes one of two databases while the user
// settles what is different about them, so that they do not fit any more.
func TestCloudDatabaseStopsFitting(t *testing.T) {
	const copied = "任务 (冲突副本 2026-10-15 1001).db.md"
	sides := apartDatabases(t)
	other := func(from, to string) string { return strings.ReplaceAll(sides[1], from, to) }
	for _, told := range []bool{true, false} {
		d := newCloudDemo(t)
		d.write(docDemoTasks, sides[1])
		d.write(copied, other("负责人一", "周远"))
		d.a.refreshTree()
		d.show()
		d.click("解决「任务」的冲突")
		settleMerge(d.tt)
		m := d.merge()
		if m.whole != nil || len(m.left()) != 1 {
			t.Fatalf("setup: whole %v, %d places", m.whole != nil, len(m.left()))
		}
		d.tap("采用本机")
		d.write(copied, sides[2])
		if told {
			d.a.filesChanged(d.here(), []mygo.FileEvent{written(copied), written(docDemoTasks)})
		} else {
			d.tap("完成合并") // nothing told of the change
		}
		settleMerge(d.tt)
		if d.a.openMerge(d.a.doc) != nil || d.read(docDemoTasks) != sides[1] || !d.exists(copied) {
			t.Fatalf("told %v: the page goes on with what is no question any more", told)
		}
		d.tap("解决冲突")
		settleMerge(d.tt)
		if d.merge().whole == nil {
			t.Fatalf("told %v: the page asks about lines", told)
		}
	}
}

// TestCloudDatabasePageFollows has the cloud get another version of a database
// while the page about it is open. The page is about one side to take whole, or
// about what is different, as it was asked for last.
func TestCloudDatabasePageFollows(t *testing.T) {
	d := newCloudDemo(t)
	sides := apartDatabases(t)
	d.write(docDemoTasks, sides[1])
	for i, theirs := range []string{sides[2], strings.ReplaceAll(sides[1], "负责人一", "周远"), sides[2]} {
		d.syncNotes(docDemoTasks, [3]string{sides[0], sides[1], theirs})
		if i == 0 {
			d.show()
		}
		d.a.refreshCloud(cloudAll)
		d.settle()
		d.click("解决「任务」的冲突")
		settleMerge(d.tt)
		_, asks := d.tt.Find("自己改")
		if whole := theirs == sides[2]; (d.merge().whole != nil) != whole || d.tt.HasText(" KB") != whole || asks == whole {
			t.Fatalf("version %d: whole %v, but the page has %q", i, whole, d.tt.Texts())
		}
	}
}

// TestCloudConflictInAPicture has a sync make a copy of a picture both sides
// changed. One of them is taken whole, and the other one is not lost.
func TestCloudConflictInAPicture(t *testing.T) {
	for side, press := range []string{"采用本机", "采用云端"} {
		d := newCloudDemo(t)
		sides := mergeDemoText(t, gitDemoPicture)
		d.bothChange(gitDemoPicture, sides)
		d.has("同步完成，1 个文件需要你决定", "首页截图.png", "查看")
		if got := d.a.cloudBadge(); got != (gitBadge{gitBadgeConflicts, 1}) || d.a.cloudToolbarTooltip() != "变更 · 1 个文件有冲突" {
			t.Fatalf("the button shows %+v and says %q", got, d.a.cloudToolbarTooltip())
		}
		d.tap("查看")
		settleGit(d.tt)
		d.has("需要你决定", "两边都换过这张图")
		d.lacks("本机改动", "冲突副本", "和云端一致")

		d.click("解决「首页截图.png」的冲突")
		settleMerge(d.tt)
		d.has("两边都换过「首页截图.png」", "本机", "云端", "1000 × 600")
		d.must(d.tt.Click(press))
		d.tt.Advance(300 * time.Millisecond)
		d.has("已采用")
		if got := d.read(gitDemoPicture); got != sides[1] {
			t.Fatal("it is written a moment after the choice shows")
		}
		if !d.soon("「首页截图.png」已合并并保存") {
			t.Fatalf("nothing says that it is done: %q", d.tt.Texts())
		}
		d.has("没有采用的那份在「最近删除」里")
		settleGit(d.tt)
		d.noMerge()
		d.lacks("需要你决定")
		if got := d.read(gitDemoPicture); got != sides[1+side] {
			t.Fatalf("%s: the file has %d bytes", press, len(got))
		}
		if !d.keeps(sides[2-side]) {
			t.Fatalf("%s: the other side is not in 最近删除", press)
		}

		// The next sync takes it to the cloud, without the copy.
		d.sync()
		if got := d.cloudHas(d.a.state.ActiveSpace(), gitDemoPicture); got != sides[1+side] || len(d.cloudCopies()) != 0 {
			t.Fatalf("%s: the cloud has %d bytes and the copies %q", press, len(got), d.cloudCopies())
		}
		settleGit(d.tt)
		d.has("和云端一致")
	}
}

// TestCloudConflictRenamedInCase has the folder of a document that waits get its
// name in another case, for which many disks do not care. The sync that recorded
// it still calls it by the old name, which is no file that went.
func TestCloudConflictRenamedInCase(t *testing.T) {
	const copied = "Journal/周会纪要 (冲突副本 2026-10-15 1001).md"
	for _, copy := range []bool{false, true} {
		t.Run(fmt.Sprint("copy ", copy), func(t *testing.T) {
			d := newCloudDemo(t)
			if _, err := os.Stat(filepath.Join(d.root, "JOURNAL")); err != nil {
				t.Skip("this disk has both")
			}
			if copy {
				d.write(copied, mergeDemoMinutes[2])
				d.a.refreshTree()
			} else {
				d.conflicts(gitDemoMinutes)
				d.sync()
			}
			d.show()
			d.has("需要你决定")
			d.a.closeCloudPanel()
			d.moves("Journal", "journal")
			waits := d.a.syncedConflicts()
			if len(waits) != 1 || waits[0].Path != strings.ToLower(gitDemoMinutes) || copy && waits[0].ConflictCopyPath != strings.ToLower(copied) {
				t.Fatalf("waiting are %+v", waits)
			}
			d.show()
			d.has("需要你决定")
			for _, f := range d.a.cloudRows(d.here()) {
				if !copy && strings.Contains(f.path, "周会纪要") {
					t.Errorf("%q is listed as %v", f.path, f.status)
				}
			}
		})
	}
}

// TestCloudConflictInAPictureOfAnotherSpace has the user settle one from the
// space they are in.
func TestCloudConflictInAPictureOfAnotherSpace(t *testing.T) {
	d := newCloudDemo(t)
	const rel, copied = "封面.png", "封面 (冲突副本 2026-10-15 1001).png"
	sides := mergeDemoText(t, gitDemoPicture)
	d.workWrites(rel, sides[1])
	d.workWrites(copied, sides[2])
	d.show()
	d.has("需要你决定", "封面.png", "工作", "两边都换过这张图")
	d.click("解决「封面.png」的冲突")
	settleMerge(d.tt)
	d.has("两边都换过「封面.png」", "1000 × 600")
	d.tap("采用云端")
	settleGit(d.tt)
	d.noMerge()
	got, err := os.ReadFile(filepath.Join(d.work.Root, rel))
	d.must(err)
	if _, err := os.Stat(filepath.Join(d.work.Root, copied)); string(got) != sides[2] || !os.IsNotExist(err) || !d.keeps(sides[1]) {
		t.Fatalf("the file has %d bytes, the copy is there: %v, 最近删除 has it: %v", len(got), err == nil, d.keeps(sides[1]))
	}
	if sp := d.a.state.ActiveSpace(); sp == d.work || d.a.doc == nil || d.a.doc.rel != gitDemoIdeas {
		t.Fatalf("%q shows now", sp.Name)
	}
}

// TestCloudConflictInADrawing settles one from the strips over the drawing and
// over its copy.
func TestCloudConflictInADrawing(t *testing.T) {
	const rel = "草图.excalidraw.svg"
	for side, press := range []string{"采用本机", "采用云端"} {
		d := newCloudDemo(t)
		sides := [3]string{demoBoard(t, rel, 10), demoBoard(t, rel, 150), demoBoard(t, rel, 300)}
		d.bothChange(rel, sides)
		d.has("同步完成，1 篇文档需要你决定")
		waits := d.a.cloudConflicts()
		if len(waits) != 1 || !waits[0].whole {
			t.Fatalf("got %+v", waits)
		}
		copied := waits[0].cloud.ConflictCopyPath
		d.a.refreshTree()
		d.a.open(rel)
		settleMerge(d.tt)
		d.has("这篇文档在本机和云端都改过", "解决冲突")
		d.a.open(copied)
		settleMerge(d.tt)
		d.has("这是「草图」的冲突副本，内容来自云端")
		d.lacks("合并到原文档")
		d.tap("解决冲突")
		settleGit(d.tt)
		if m := d.merge(); m.whole == nil || d.a.doc.rel != rel {
			t.Fatalf("a drawing is not merged as text, and %q shows", d.a.doc.rel)
		}
		d.tap(press)
		settleGit(d.tt)
		d.noMerge()
		if got, x := d.read(rel), d.a.doc.board.Scene.Elements[0].X; got != sides[1+side] || x != []float32{150, 300}[side] || d.exists(copied) {
			t.Fatalf("%s: the file has %d bytes, the page has it at %v, and the copy is there: %v", press, len(got), x, d.exists(copied))
		}
		d.lacks("这篇文档在本机和云端都改过")
	}
}

// TestCloudCopiesFromTheLastRun starts ArcMD anew while conflict copies wait.
// It tells of them without the panel, once it looked through the folders in the
// background.
func TestCloudCopiesFromTheLastRun(t *testing.T) {
	const rel, other = "草图.excalidraw.svg", "封面.png"
	d := newCloudDemo(t)
	d.bothChange(rel, [3]string{demoBoard(t, rel, 10), demoBoard(t, rel, 150), demoBoard(t, rel, 300)})
	for _, name := range []string{other, "封面 (冲突副本 2026-10-15 1430).png"} {
		d.must(os.WriteFile(filepath.Join(d.work.Root, name), encodePNG(t, 8, 8), 0o644))
	}
	d.a.refreshTree()
	d.settle()
	const strip = "这篇文档在本机和云端都改过"
	waits := func(n int) {
		t.Helper()
		if got := d.a.cloudBadge().count; got != n || d.a.sideShows() == sideCloud {
			t.Fatalf("the button shows %d, expected %d", got, n)
		}
	}

	start := func() {
		d.a.cloud, d.a.search.async = cloudPanelState{}, false
		d.a.invalidateConflictsCache()
		d.a.modelChanged()
	}
	start()
	d.a.reloadPlugins() // as New does, before there is a window
	d.a.open(rel)
	settleMerge(d.tt)
	waits(0)
	folder, away := d.work.Root, d.work.Root+"-away"
	d.must(os.Rename(folder, away))
	d.a.search.async = true
	var looks []func() func()
	d.a.gitPanel.background = func(look func() func()) { looks = append(looks, look) }
	d.a.findCloudCopies()
	d.a.findCloudCopies()
	d.a.gitPanel.background = nil
	if waits(0); len(looks) != 1 {
		t.Fatalf("it looks through the folders %d times", len(looks))
	}
	looks[0]()()
	settleMerge(d.tt)
	waits(1)
	d.has(strip, "解决冲突")

	d.must(os.Rename(away, folder))
	d.a.switchSpace(d.work.ID)
	settleMerge(d.tt)
	waits(2)

	// Nobody is asked about a space the sync does not take.
	start()
	d.takes(d.a.state.Spaces[0])
	d.a.search.async = true
	d.a.findCloudCopies()
	settleMerge(d.tt)
	waits(1)
	d.takes(d.a.state.Spaces[0], d.work)
	settleMerge(d.tt)
	waits(2)
}

// TestCloudConflictWhileItIsDrawn has the user go on with a drawing whose
// other side they take then. What they drew is kept.
func TestCloudConflictWhileItIsDrawn(t *testing.T) {
	const rel = "草图.excalidraw.svg"
	d := newCloudDemo(t)
	sides := [3]string{demoBoard(t, rel, 10), demoBoard(t, rel, 150), demoBoard(t, rel, 300)}
	d.bothChange(rel, sides)
	d.a.refreshTree()
	d.a.open(rel)
	settleMerge(d.tt)
	d.tap("解决冲突")
	settleGit(d.tt)
	later := demoBoard(t, rel, 200)
	d.write(rel, later)
	d.a.checkDisk()
	d.tap("采用云端")
	settleGit(d.tt)
	if got := d.read(rel); got != sides[2] {
		t.Fatalf("the file has %d bytes", len(got))
	}
	if !d.keeps(later) {
		t.Fatal("what was drawn since is lost")
	}
}

// TestCloudConflictCannotBeWritten checks that the choice is offered again when
// the file cannot be written.
func TestCloudConflictCannotBeWritten(t *testing.T) {
	d := newCloudDemo(t)
	sides := mergeDemoText(t, gitDemoPicture)
	d.bothChange(gitDemoPicture, sides)
	d.show()
	d.click("解决「首页截图.png」的冲突")
	settleMerge(d.tt)
	bin := d.a.bin.Dir
	d.a.bin.Dir = filepath.Join(d.root, "Welcome.md") // no folder
	d.must(d.tt.Click("采用云端"))
	if !d.soon("保存合并结果失败。") {
		t.Fatalf("nothing tells why: %q", d.tt.Texts())
	}
	d.settle()
	if got := d.read(gitDemoPicture); got != sides[1] || !d.offers("采用云端") {
		t.Fatalf("the file has %d bytes, and it can be tried again: %v", len(got), d.offers("采用云端"))
	}
	d.a.bin.Dir = bin
	d.tap("采用云端")
	settleGit(d.tt)
	if got := d.read(gitDemoPicture); got != sides[2] {
		t.Fatalf("the file has %d bytes", len(got))
	}
}

// TestCloudSecondCopy has two syncs each leave a copy of a document. Once the
// first is merged the second is asked about.
func TestCloudSecondCopy(t *testing.T) {
	d := newCloudDemo(t)
	const first, second = "Journal/周会纪要 (冲突副本 2026-10-15 1001).md", "Journal/周会纪要 (冲突副本 2026-10-15 1002).md"
	d.write(gitDemoMinutes, mergeDemoMinutes[1])
	d.write(first, mergeDemoMinutes[2])
	d.write(second, strings.Replace(mergeDemoMinutes[2], "## 决定", "## 会上的决定", 1))
	d.show()
	if n := len(d.a.cloudConflicts()); n != 1 {
		t.Fatalf("%d conflicts", n)
	}
	if files := d.files(d.here()); len(files) != 0 {
		t.Fatalf("got %+v", files)
	}
	d.a.closeCloudPanel()
	settleGit(d.tt)
	for i, rel := range []string{first, second} {
		waits := d.a.cloudConflicts()
		if len(waits) != 1 || waits[0].cloud.ConflictCopyPath != rel {
			t.Fatalf("copy %d: got %+v", i+1, waits)
		}
		d.a.openConflict(waits[0])
		settleMerge(d.tt)
		for len(d.merge().left()) > 0 {
			d.tap("采用本机")
		}
		d.tap("完成合并")
		settleGit(d.tt)
		if got := d.a.cloudBadge(); d.exists(rel) || got.count != 1-i {
			t.Fatalf("copy %d is there: %v, the button shows %+v", i+1, d.exists(rel), got)
		}
	}
}

// TestCloudCopyOfANameInOtherCase checks that a copy is offered beside its
// document where the disk ignores case, whether the panel is open or not.
func TestCloudCopyOfANameInOtherCase(t *testing.T) {
	d := newCloudDemo(t)
	d.a.trashFile = os.Remove
	const kept = "Journal/notes (冲突副本 2026-10-15 1001).md"
	d.write("Journal/Notes.md", mergeDemoMinutes[1])
	if _, err := os.Stat(filepath.Join(d.root, "Journal", "notes.md")); err != nil {
		t.Skip("this disk has both")
	}
	d.sync()
	d.write(kept, mergeDemoMinutes[2])
	d.a.cloudCopied([]plugin.SpaceFileKey{{SpaceID: d.here(), Path: kept}})
	asks := func(when, rel string) conflict {
		t.Helper()
		waits := d.a.cloudConflicts()
		if len(waits) != 1 || waits[0].rel != rel || waits[0].cloud.ConflictCopyPath != kept {
			t.Fatalf("%s: got %+v", when, waits)
		}
		for _, open := range []string{rel, kept} {
			d.a.refreshTree()
			d.a.open(open)
			settleMerge(d.tt)
			if c, ok := d.a.conflictOf(d.a.doc); !ok || c.rel != rel || c.copy != (open == kept) {
				t.Fatalf("%s, over %q: got %+v", when, open, c)
			}
		}
		return waits[0]
	}
	asks("with the panel closed", "Journal/Notes.md")
	d.show()
	asks("with the panel open", "Journal/Notes.md")
	if files := d.files(d.here()); len(files) != 0 {
		t.Fatalf("the panel lists %+v", files)
	}
	d.a.closeCloudPanel()
	settleGit(d.tt)
	d.moves("Journal/Notes.md", "Journal/NOTES.md")
	d.a.openConflict(asks("renamed since", "Journal/NOTES.md"))
	settleMerge(d.tt)
	for len(d.merge().left()) > 0 {
		d.tap("采用云端")
	}
	d.tap("完成合并")
	settleGit(d.tt)
	if got := d.read("Journal/NOTES.md"); got != mergeDemoMinutes[2] || d.exists(kept) || len(d.a.cloudConflicts()) != 0 {
		t.Fatalf("got %q, the copy is there: %v", got, d.exists(kept))
	}
}

// TestCloudCopyAmongExternalFiles checks files that were opened one by one and
// are in no sync.
func TestCloudCopyAmongExternalFiles(t *testing.T) {
	a, tt := newExternalTestApp(t)
	dir := t.TempDir()
	for _, name := range []string{"说明.md", "说明 (冲突副本 2026-10-15 1001).md"} {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte("# "+name+"\n"), 0o644); err != nil || !a.openSystemFile(file) {
			t.Fatalf("setup: %v", err)
		}
	}
	settleMerge(tt)
	a.openCloudPanel()
	settleMerge(tt)
	if waits := a.cloudConflicts(); len(waits) != 0 {
		t.Fatalf("got %+v", waits)
	}
}

func TestConflictCopyNames(t *testing.T) {
	folder := plugin.NewFolderSpaces([]plugin.SpaceSnapshot{{ID: "a", Root: t.TempDir()}}, nil, nil)
	for _, rel := range []string{"周会纪要.md", "Journal/例会 (一).md", "任务.db.md", "图/草图.excalidraw.svg"} {
		for range 2 {
			made, err := folder.WriteConflict("a", rel, []byte("x"))
			if err != nil {
				t.Fatal(err)
			}
			if got, ok := parseConflictCopyPath(made.Path); !ok || got != rel {
				t.Fatalf("%q is taken for a copy of %q", made.Path, got)
			}
		}
	}
	for _, rel := range []string{"周会纪要.md", "周会纪要 (冲突副本).md", "合同 (冲突副本 给法务看).md", " (冲突副本 2026-10-15 1001).md", "关于 (冲突副本 2026-10-15 1001) 的说明.md"} {
		if got, ok := parseConflictCopyPath(rel); ok {
			t.Fatalf("%q is taken for a copy of %q", rel, got)
		}
	}
}

// TestCloudPanelAsksInOtherSpaces checks a conflict in a space that is not the
// current one.
func TestCloudPanelAsksInOtherSpaces(t *testing.T) {
	d := newCloudDemo(t)
	d.workWrites(cloudDemoReview, mergeDemoMinutes[0])
	d.sync()
	d.workWrites(cloudDemoReview, mergeDemoMinutes[1])
	d.cloudGets(d.work, cloudDemoReview, mergeDemoMinutes[2])
	d.sync()
	d.show()
	d.has("需要你决定", "季度复盘", "工作", "两边都改过 · ")
	d.lacks("其他空间")
	d.click("解决「季度复盘」的冲突")
	settleMerge(d.tt)
	if d.here() != d.work.ID || d.a.doc.rel != cloudDemoReview || d.merge() == nil {
		t.Fatal("expected the document of the other space with both sides")
	}
}

// ---- without a sync

func TestCloudPanelWithoutASync(t *testing.T) {
	// history leaves a document that was changed since it was opened, one
	// that was not, and one that has no older version.
	history := func(d *cloudDemo) {
		d.a.refreshTree()
		d.a.open(gitDemoIdeas)
		d.a.doc.ed.SetSelection(0, 0)
		d.a.doc.ed.ReplaceText(nil, "New ")
		d.must(d.a.doc.save())
		d.tt.Frame()
		d.write("没有历史.md", "# 没有历史\n")
	}
	check := func(d *cloudDemo) {
		d.t.Helper()
		d.has("本机改动", "1", "Ideas", "+2", "−1")
		d.lacks("其他空间")
		if files := d.files(d.here()); len(files) != 1 {
			d.t.Fatalf("got %+v", files)
		}
		d.click("Ideas")
		settleGit(d.tt)
		d.has("和版本历史里的旧版本相比")
		d.click("Ideas")
		settleGit(d.tt)
	}
	t.Run("off", func(t *testing.T) {
		d := newCloudDemo(t)
		history(d)
		d.a.setPluginEnabled(cloudSyncPluginID, false)
		d.show()
		check(d)
		d.foot("没有开启云端同步", "和版本历史里的旧版本对照")
		if !d.a.cloudInToolbar() {
			t.Fatal("the panel shows, and its button does not")
		}
		d.click("收起面板")
		settleGit(d.tt)
		if d.a.cloudInToolbar() {
			t.Fatal("there is a button for a sync that is off")
		}
	})
	t.Run("never", func(t *testing.T) {
		d := unsyncedCloudDemo(t)
		history(d)
		d.show()
		check(d)
		d.foot("还没有同步过", "先和版本历史对照", "立即同步")
		d.click("立即同步")
		settleGit(d.tt)
		d.has("和云端一致")
		d.foot("上次同步 刚刚", "没有等待上传的文档", "立即同步")
	})
	t.Run("another space", func(t *testing.T) {
		d := newCloudDemo(t)
		history(d)
		d.takes(d.work)
		d.others()
		d.show()
		d.has("本机改动", "Ideas", "其他空间", "工作", "3 篇改动")
		d.foot("这个空间没有加入云端同步", "和版本历史里的旧版本对照", "设置…")
		d.click("设置…")
		if !d.a.pluginsUI.settings.open || d.a.pluginsUI.settings.pluginID != cloudSyncPluginID {
			t.Fatal("expected the settings of the sync")
		}
	})
	t.Run("external", func(t *testing.T) {
		d := newCloudDemo(t)
		d.a.prefs.ExternalRemember = true
		file := externalFile(t, "说明.md", "# 说明\n\n第一条。\n")
		other := externalFile(t, "清单.md", "# 清单\n")
		if !d.a.openSystemFile(other) || !d.a.openSystemFile(file) {
			t.Fatal("setup: a file did not open")
		}
		d.a.doc.ed.SetSelection(0, 0)
		d.a.doc.ed.ReplaceText(nil, "New ")
		d.must(d.a.doc.save())
		d.a.openCloudPanel()
		d.settle()
		d.has("外部空间", "本机改动", "1", "说明", "+1", "−1")
		d.foot("外部空间不能加入云端同步", "和版本历史里的旧版本对照")
		// Another program changes the file that does not show.
		d.must(os.WriteFile(other, []byte("# 清单\n\n新的一条。\n"), 0o600))
		ext := d.a.state.ActiveSpace()
		var asked bool
		d.a.gitPanel.background = func(work func() func()) { asked = true; work()() }
		d.a.externalChanged(ext, "清单.md", other, []mygo.FileEvent{{Op: mygo.FileWrite, Path: "清单.md"}})
		settleGit(d.tt)
		if !asked {
			t.Fatal("the panel does not follow the file")
		}
	})
	t.Run("nothing", func(t *testing.T) {
		d := unsyncedCloudDemo(t)
		d.show()
		d.has("最近没有改动", "改过的文档会出现在这里")
		d.lacks("和云端一致")
	})
}

// ---- how a sync goes

// soft has the sync answer as the plugin does when something went wrong.
func (d *cloudDemo) soft(status string) (restore func()) {
	instances := d.a.pluginsUI.instances
	was := instances[cloudSyncPluginID]
	instances[cloudSyncPluginID] = pullCommand(func(plugin.Request) *plugin.Response {
		return &plugin.Response{Toast: "云端同步部分失败：" + status, Status: "同步失败：" + status}
	})
	return func() { instances[cloudSyncPluginID] = was }
}

func TestCloudPanelSyncFails(t *testing.T) {
	cloudPlaces(t, func(t *testing.T, d *cloudDemo) {
		d.changes(3)
		d.show()
		restore := d.soft("云端拒绝写入。")
		d.click("立即同步")
		settleGit(d.tt)
		d.foot("同步失败", "改动还在本机，没有丢", "重试", "云端拒绝写入。")
		d.has("本机改动", "3")
		d.lacks("云端同步部分失败：云端拒绝写入。") // the panel says it already
		if got := d.a.cloudBadge(); got != (gitBadge{kind: gitBadgeFailed}) || d.a.cloudToolbarTooltip() != "变更 · 同步失败" {
			t.Fatalf("the button shows %+v and says %q", got, d.a.cloudToolbarTooltip())
		}
		restore()
		d.click("重试")
		settleGit(d.tt)
		d.has("和云端一致")
		if got := d.a.cloudBadge(); got != (gitBadge{}) {
			t.Fatalf("the button shows %+v", got)
		}
	})
}

// TestCloudReason has what the plugin says when it reaches no server, and when
// one answers.
func TestCloudReason(t *testing.T) {
	const asked = `工作: PROPFIND https://dav.example.com/dav/ArcMD/%E5%B7%A5%E4%BD%9C/: Propfind "https://dav.example.com/dav/ArcMD/%E5%B7%A5%E4%BD%9C/": `
	const unreached, silent = "连接不上云端，请检查网络和服务器地址。", "云端没有回应，请检查网络，稍后再试一次。"
	for said, want := range map[string]string{
		asked + "dial tcp: lookup dav.example.com: no such host":                                                                unreached,
		asked + "dial tcp 10.0.0.2:443: connectex: No connection could be made because the target machine actively refused it.": unreached,
		asked + "EOF": unreached,
		asked + "http: server gave HTTP response to HTTPS client":                                                                     unreached,
		asked + "context deadline exceeded (Client.Timeout exceeded while awaiting headers)":                                          silent,
		asked + "net/http: TLS handshake timeout":                                                                                     silent,
		"plugin: dev.arcmd.cloud-sync: module closed with context deadline exceeded":                                                  "同步用了 10 分钟还没有完成，已经停下来，请再同步一次。",
		"plugin: dev.arcmd.cloud-sync: module closed with context canceled":                                                           "同步到一半时插件停止了运行，请再试一次。",
		asked + "tls: failed to verify certificate: x509: certificate signed by unknown authority":                                    "云端的安全证书没有通过检查，所以没有连接。",
		`工作: GET http://nas.example.com/notes: plugin: "http://nas.example.com/notes" requires https (or enable Allow Insecure HTTP)`: "服务器地址没有加密。请换成 https 开头的地址，或者在云端同步设置里打开「允许非加密 HTTP」。",
		"工作: WebDAV 认证或权限失败 (HTTP 401)":                                                                                               "工作: WebDAV 认证或权限失败 (HTTP 401)",
		"工作: S3 错误 403 (AccessDenied): Access Denied.":                                                                                "工作: S3 错误 403 (AccessDenied): Access Denied.",
		"": "",
	} {
		if got := cloudReason(said); got != want {
			t.Errorf("%q is said as %q", said, got)
		}
	}
}

// TestCloudSyncFailsUnseen checks who tells of a sync that failed while the
// panel does not show.
func TestCloudSyncFailsUnseen(t *testing.T) {
	d := newCloudDemo(t)
	d.changes(1)
	restore := d.soft("云端拒绝写入。")
	d.a.cloudSync()
	settle(d.tt)
	d.has("云端同步部分失败：云端拒绝写入。")
	restore()
	d.a.notices = nil

	d.a.pluginsUI.startInstance = func(*plugin.Installed) (plugin.Instance, error) { return nil, errors.New("读不了插件") }
	delete(d.a.pluginsUI.instances, cloudSyncPluginID)
	d.a.cloudSync()
	settle(d.tt)
	d.has("读不了插件")
	d.show()
	d.foot("同步失败", "改动还在本机，没有丢", "重试", d.a.cloud.failed)
	if !strings.Contains(d.a.cloud.failed, "读不了插件") {
		t.Fatalf("the reason is %q", d.a.cloud.failed)
	}
}

// TestCloudSyncFailsInPlainWords has the network fail while the panel does not
// show.
func TestCloudSyncFailsInPlainWords(t *testing.T) {
	const raw = `工作: PROPFIND https://dav.example.com/dav/: Propfind "https://dav.example.com/dav/": dial tcp: lookup dav.example.com: no such host`
	for name, run := range map[string]func(plugin.SpaceService) (*plugin.Response, error){
		"all of it": func(plugin.SpaceService) (*plugin.Response, error) { return nil, errors.New(raw) },
		"a part": func(plugin.SpaceService) (*plugin.Response, error) {
			return &plugin.Response{Toast: "云端同步部分失败：" + raw, Status: "同步失败：" + raw}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newCloudDemo(t)
			d.changes(1)
			d.a.pluginsUI.instances[cloudSyncPluginID] = syncPlugin(run)
			d.a.cloudSync()
			if !d.soon("连接不上云端，请检查网络和服务器地址。") || d.tt.HasText("dial tcp") {
				t.Fatalf("got %q", d.tt.Texts())
			}
		})
	}
}

// TestCloudMergeWhenArcMDCloses settles a conflict while a sync runs, which has
// the old records, and closes ArcMD before it ends.
func TestCloudMergeWhenArcMDCloses(t *testing.T) {
	d := newCloudDemo(t)
	d.conflicts(gitDemoMinutes)
	d.sync()
	d.a.open(gitDemoMinutes)
	settleMerge(d.tt)
	d.syncWaits()
	d.tap("解决冲突")
	d.merge().chooseRest(0)
	settleMerge(d.tt)
	d.tap("完成合并")
	if n := len(d.a.settledUntold); n != 1 {
		t.Fatalf("setup: %d wait for the end of the sync", n)
	}
	closed := d.closing()
	if !d.a.closeMain(&fakeMainWindow{}, "windows") || !closed() {
		t.Fatal("still open")
	}
	d.a.settledUntold = nil // as after a start
	d.a.invalidateConflictsCache()
	if cfs := d.a.loadPersistedConflicts(); len(cfs) != 0 {
		t.Fatalf("the conflict is back: %+v", cfs)
	}
}

// TestCloudMergeStaysWhileASyncRuns takes back what the cloud changed alone. A
// sync on its way, which knows nothing of that, would merge it in once more.
func TestCloudMergeStaysWhileASyncRuns(t *testing.T) {
	d := newCloudDemo(t)
	d.conflicts(gitDemoRoadmap)
	d.sync()
	d.a.open(gitDemoRoadmap)
	settleMerge(d.tt)
	d.tap("解决冲突")
	d.merge().chooseRest(1)
	settleMerge(d.tt)
	d.tap("来自云端，已自动合并")
	d.tap("撤销这处")
	want := strings.Replace(cloudDemoSides(gitDemoRoadmap)[2], "，周五看一遍数据", "", 1)
	want = strings.Replace(want, "日活到一万。", "日活到一万二。", 1)

	id, runs := d.a.state.ActiveSpace().ID, 0
	d.a.pluginsUI.instances[cloudSyncPluginID] = pluginRuns(func() {
		if runs++; runs > 1 {
			return
		}
		files := d.a.cloud.writes
		d.merge().finish()
		_, now, err := files.ReadFile(id, gitDemoRoadmap)
		d.must(err)
		if _, err := files.WriteFile(id, gitDemoRoadmap, []byte(cloudDemoSides(gitDemoRoadmap)[2]), now.SHA256, 0); err == nil {
			t.Error("the sync wrote over the merged text")
		}
	})
	d.a.runPluginCommand(d.a.cloudPlugin(), "sync-now", map[string]any{"trigger": "auto"}, true)
	settleMerge(d.tt)
	if runs == 0 || d.a.openMerge(d.a.doc) != nil {
		t.Fatalf("setup: %d syncs, and the merge is over: %v", runs, d.a.openMerge(d.a.doc) == nil)
	}
	if got := d.read(gitDemoRoadmap); got != want {
		t.Errorf("the file has\n%s\nwant\n%s", got, want)
	}
	if n := len(d.a.cloudConflicts()); n != 0 {
		t.Errorf("%d conflicts are left", n)
	}
}

// beforeCommand is a plugin that runs fn before each of its commands.
type beforeCommand struct {
	plugin.Instance
	fn func(cmd string)
}

func (b beforeCommand) Invoke(ctx context.Context, req plugin.Request) (*plugin.Response, error) {
	b.fn(req.Command)
	return b.Instance.Invoke(ctx, req)
}

// TestCloudMergeWhileTheConnectionIsTested finishes a merge while the plugin
// does something else. The sync that waits for it finds the conflict settled,
// or it would leave the file out, or merge in again what the user took back.
func TestCloudMergeWhileTheConnectionIsTested(t *testing.T) {
	for _, takenBack := range []bool{false, true} {
		t.Run(fmt.Sprintf("taken back %v", takenBack), func(t *testing.T) {
			d := newCloudDemo(t)
			d.conflicts(gitDemoRoadmap)
			d.sync()
			d.a.open(gitDemoRoadmap)
			settleMerge(d.tt)
			d.tap("解决冲突")
			d.merge().chooseRest(1)
			settleMerge(d.tt)
			want := strings.Replace(cloudDemoSides(gitDemoRoadmap)[2], "日活到一万。", "日活到一万二。", 1)
			if takenBack {
				d.tap("来自云端，已自动合并")
				d.tap("撤销这处")
				want = strings.Replace(want, "，周五看一遍数据", "", 1)
			}

			sp, cmds := d.a.state.ActiveSpace(), []string(nil)
			theirs := d.a.recordedConflicts()[0].RemoteETag
			d.a.pluginsUI.instances[cloudSyncPluginID] = beforeCommand{d.a.pluginsUI.instances[cloudSyncPluginID], func(cmd string) {
				cmds = append(cmds, cmd)
				if cmd == "test-connection" {
					d.merge().finish()
					return
				}
				last, _ := readCloudBaseline(d.a.cloudSyncStateDir(), sp.ID)
				if n, etag := len(d.a.recordedConflicts()), last.Files[gitDemoRoadmap].RemoteETag; n != 0 || etag != theirs {
					t.Errorf("the sync begins with %d conflicts, merged with %q, not %q", n, etag, theirs)
				}
			}}
			d.a.runPluginCommand(d.a.cloudPlugin(), "test-connection", nil, false)
			settleMerge(d.tt)
			if !slices.Equal(cmds, []string{"test-connection", "sync-now"}) {
				t.Fatalf("the plugin was told to %q", cmds)
			}
			if got := d.read(gitDemoRoadmap); got != want {
				t.Errorf("the file has\n%s\nwant\n%s", got, want)
			}
			if got := d.cloudHas(sp, gitDemoRoadmap); got != want {
				t.Errorf("the cloud has\n%s\nwant\n%s", got, want)
			}
			if !d.tt.HasText("合并完成，已经上传到云端") {
				t.Errorf("the user is told %q", d.a.notices)
			}
		})
	}
}

// TestCloudSyncLeavesOut has a sync leave out what is not saved or too large.
// The panel does not know, so the plugin tells.
func TestCloudSyncLeavesOut(t *testing.T) {
	const says = "云端同步完成：上传 1，跳过未保存 1，跳过超大文件 1"
	d := newCloudDemo(t)
	d.show()
	d.a.pluginsUI.instances[cloudSyncPluginID] = syncPlugin(func(plugin.SpaceService) (*plugin.Response, error) {
		return &plugin.Response{Toast: says, Status: says}, nil
	})
	d.click("立即同步")
	if !d.soon(says) {
		t.Fatalf("got %q", d.tt.Texts())
	}
	d.settle()
	d.tt.Advance(20 * time.Second)
	d.lacks(says)
	d.a.runPluginCommand(d.a.cloudPlugin(), "sync-now", map[string]any{"trigger": "auto"}, true)
	if d.soon(says) {
		t.Fatal("it tells of a sync nobody asked for")
	}
}

func TestCloudPanelWhileItSyncs(t *testing.T) {
	d := newCloudDemo(t)
	d.changes(3)
	d.show()
	st := d.a.pluginRunState(cloudSyncPluginID)
	st.busy, st.busyCmd = true, "sync-now"
	d.a.modelChanged()
	d.settle()
	d.foot("正在同步…", "3 篇文档等待上传", "立即同步")
	button, ok := d.tt.AccessByRole(ui.RoleButton, "立即同步")
	if !ok || !button.Disabled {
		t.Fatal("the button works while a sync is under way")
	}
	if got := d.a.cloudBadge(); got != (gitBadge{kind: gitBadgeBusy}) || d.a.cloudToolbarTooltip() != "变更 · 正在同步" {
		t.Fatalf("the button shows %+v and says %q", got, d.a.cloudToolbarTooltip())
	}
	// What changed can be read meanwhile.
	d.click("周会纪要")
	settleGit(d.tt)
	d.has("和上次同步时相比")

	// Another command of the plugin is no sync.
	st.busyCmd = "test-connection"
	d.a.modelChanged()
	d.settle()
	d.foot("上次同步 14:20", "3 篇文档等待上传", "立即同步")
}

// TestCloudPanelReadsAfterTheSync checks that what a sync writes on this device
// is not taken for a change made here while the sync goes on.
func TestCloudPanelReadsAfterTheSync(t *testing.T) {
	d := newCloudDemo(t)
	d.changes(3)
	d.show()
	st := d.a.pluginRunState(cloudSyncPluginID)
	st.busy, st.busyCmd = true, "sync-now"
	d.a.modelChanged()
	d.write(gitDemoOld, gitLines("旧版路线图草稿", 9)+"从云端来的一行。\n")
	d.a.onCloudFilesChanged(d.here())
	d.settle()
	if n := len(d.a.cloudRows(d.here())); n != 3 {
		t.Fatalf("%d files are listed", n)
	}
	d.foot("正在同步…", "3 篇文档等待上传", "立即同步")

	// All is read again when it ends.
	st.busy, st.busyCmd = false, ""
	d.a.cloudSyncEnds("", "", false, false)
	d.settle()
	d.has("旧版路线图草稿")
	d.foot("上次同步 14:20", "4 篇文档等待上传", "立即同步")
}

// TestCloudPanelRowsLeave checks that the files a sync took leave one after
// another, and that it is said to go on until the last did.
func TestCloudPanelRowsLeave(t *testing.T) {
	d := newCloudDemo(t)
	d.changes(3)
	d.show()
	d.tt.ClickAt(d.spot("立即同步"))
	d.tt.Frame()
	seen := []int{3}
	for range 60 {
		d.tt.Advance(50 * time.Millisecond)
		n := len(d.a.cloudRows(d.here()))
		if n != seen[len(seen)-1] {
			seen = append(seen, n)
		}
		if busy := d.a.cloudSyncing(); n > 0 && !busy {
			t.Fatalf("%d files are left, and the sync is said to have ended", n)
		}
	}
	if !slices.Equal(seen, []int{3, 2, 1, 0}) {
		t.Fatalf("the counts were %v", seen)
	}
	d.settle()
	d.has("和云端一致")
	d.foot("上次同步 刚刚", "没有等待上传的文档", "立即同步")

	// Without motion they are gone at once.
	d.tt.SetReduceMotion(true)
	d.changes(3)
	d.click("重新读取")
	d.has("本机改动")
	d.tt.ClickAt(d.spot("立即同步"))
	d.tt.Frame()
	d.tt.Frame()
	if n := len(d.a.cloudRows(d.here())); n != 0 || d.a.cloudSyncing() {
		t.Fatalf("%d files are left", n)
	}
}

// TestCloudPanelGoesEmpty checks that the card for no changes has its whole
// place from the first frame on, whatever leaves for it.
func TestCloudPanelGoesEmpty(t *testing.T) {
	cloudPlaces(t, func(t *testing.T, d *cloudDemo) {
		d.changes(1)
		d.show()
		d.tt.ClickAt(d.spot("立即同步"))
		var first, last ui.Rect
		for range 120 {
			d.tt.Frame()
			r, ok := d.tt.Find("和云端一致")
			if !ok {
				continue
			}
			if last = r; first == (ui.Rect{}) {
				first = r
			}
			if r.X != first.X || r.W != first.W {
				t.Fatalf("it came at %+v and is at %+v", first, r)
			}
		}
		if dy := first.Y - last.Y; first == (ui.Rect{}) || dy < 0 || dy > 8 {
			t.Fatalf("it came at %+v and stays at %+v", first, last)
		}
	})
}

// TestCloudSyncByItself checks that a sync nobody asked for says nothing, and
// leaves its number on the button.
func TestCloudSyncByItself(t *testing.T) {
	d := newCloudDemo(t)
	d.conflicts(gitDemoMinutes)
	settleGit(d.tt)
	d.a.notices = nil
	d.a.closeGitToast()
	d.a.runPluginCommand(d.a.cloudPlugin(), "sync-now", map[string]any{"trigger": "auto"}, true)
	settleGit(d.tt)
	d.lacks("需要你决定", "同步完成")
	if got := d.a.cloudBadge(); got != (gitBadge{gitBadgeConflicts, 1}) || d.a.cloudToolbarTooltip() != "变更 · 1 篇文档有冲突" {
		t.Fatalf("the button shows %+v and says %q", got, d.a.cloudToolbarTooltip())
	}
	d.has("1")
}

// syncPlugin does what a sync does in its place.
type syncPlugin func(spaces plugin.SpaceService) (*plugin.Response, error)

func (syncPlugin) Close() error { return nil }
func (run syncPlugin) Invoke(ctx context.Context, _ plugin.Request) (*plugin.Response, error) {
	return run(plugin.SpaceServiceFromContext(ctx))
}

// TestCloudPanelOpensWhileItSyncs checks that the panel leaves out what the
// sync has written so far. It did not change here.
func TestCloudPanelOpensWhileItSyncs(t *testing.T) {
	d := newCloudDemo(t)
	d.changes(3)
	d.a.pluginsUI.instances[cloudSyncPluginID] = syncPlugin(func(spaces plugin.SpaceService) (*plugin.Response, error) {
		_, err := spaces.WriteFile(d.here(), "云端来的.md", []byte("# 云端来的\n"), "", 0)
		d.must(err)
		d.a.openCloudPanel()
		d.settle()
		d.has("本机改动", "3")
		d.lacks("云端来的")
		d.foot("正在同步…", "3 篇文档等待上传", "立即同步")
		return &plugin.Response{Toast: "云端同步完成：下载 1"}, nil
	})
	d.a.refreshTree()
	d.a.open(gitDemoIdeas)
	d.sync()
	settleGit(d.tt)
	if d.a.sideShows() != sideCloud || d.a.cloud.writes != nil {
		t.Fatal("the sync did not run")
	}
}

// TestCloudTurnedOffWhileItSyncs checks that the end of a sync the user broke
// off is no failure.
func TestCloudTurnedOffWhileItSyncs(t *testing.T) {
	d := newCloudDemo(t)
	d.changes(2)
	d.show()
	was := d.a.pluginsUI.instances[cloudSyncPluginID]
	d.a.pluginsUI.instances[cloudSyncPluginID] = syncPlugin(func(plugin.SpaceService) (*plugin.Response, error) {
		d.a.setPluginEnabled(cloudSyncPluginID, false)
		return nil, errors.New("module closed with exit_code(4022250974)")
	})
	d.sync()
	d.settle()
	d.foot("没有开启云端同步", "和版本历史里的旧版本对照")
	d.lacks("exit_code")
	d.a.setPluginEnabled(cloudSyncPluginID, true)
	d.a.pluginsUI.instances[cloudSyncPluginID] = was
	d.a.modelChanged()
	d.settle()
	d.foot("上次同步 14:20", "2 篇文档等待上传", "立即同步")
}

// TestCloudTurnedOffUnseen turns the plugin off while a sync runs and the panel
// is closed: nothing says that the sync went well, or in what way it did not.
func TestCloudTurnedOffUnseen(t *testing.T) {
	broken := func(d *cloudDemo) {
		d.a.pluginsUI.instances[cloudSyncPluginID] = syncPlugin(func(plugin.SpaceService) (*plugin.Response, error) {
			d.a.setPluginEnabled(cloudSyncPluginID, false)
			return nil, errors.New("module closed with exit_code(4022250974)")
		})
	}
	quiet := func(d *cloudDemo) {
		t.Helper()
		if len(d.a.notices) > 0 || len(d.a.undos) > 0 || d.a.pluginRunState(cloudSyncPluginID).err != "" {
			t.Fatalf("it says %q %+v %q", d.a.notices, d.a.undos, d.a.pluginRunState(cloudSyncPluginID).err)
		}
	}
	start := func() *cloudDemo {
		d := newCloudDemo(t)
		d.conflicts(gitDemoRoadmap)
		d.sync()
		d.settle()
		d.a.closeGitToast()
		d.a.notices, d.a.undos = nil, nil
		broken(d)
		return d
	}

	d := start()
	d.sync()
	quiet(d)

	d = start()
	d.a.runPluginCommand(d.a.cloudPlugin(), "sync-now", map[string]any{"trigger": "post-merge"}, true)
	if !d.soon("合并结果已经保存，还没有上传") || d.tt.HasText("已经上传到云端") || d.tt.HasText("需要你决定") || d.tt.HasText("exit_code") {
		t.Fatalf("after a merge: %q", d.tt.Texts())
	}

	d = start()
	d.a.openPluginSettings(cloudSyncPluginID)
	items := []remoteSpaceItem{{Name: "归档", Folder: "归档"}}
	d.a.setCloudSyncRemoteSpaces(items)
	d.a.pullAllRemoteSpaces(items)
	if d.soon("执行失败") || d.tt.HasText("exit_code") {
		t.Fatalf("after fetching a space: %q", d.tt.Texts())
	}
}

// waitingPlugin syncs until it is told to stop. It is closed once it has begun.
type waitingPlugin chan struct{}

func (waitingPlugin) Close() error { return nil }
func (began waitingPlugin) Invoke(ctx context.Context, _ plugin.Request) (*plugin.Response, error) {
	close(began)
	<-ctx.Done()
	return nil, fmt.Errorf("module closed with %w", ctx.Err())
}

// syncWaits starts a sync that goes on in the background until it is told to
// stop. ended takes what it left for the window to do.
func (d *cloudDemo) syncWaits() (ended func()) {
	d.t.Helper()
	posts, began := make(chan func(), 64), make(waitingPlugin)
	d.a.search.async, d.a.pluginsUI.sync, d.a.runAsync = true, false, func(fn func()) { posts <- fn }
	d.a.pluginsUI.instances[cloudSyncPluginID] = began
	d.a.cloudSync()
	<-began
	st := d.a.pluginRunState(cloudSyncPluginID)
	if !st.busy || d.a.cloud.writes == nil {
		d.t.Fatal("setup: no sync runs")
	}
	return func() {
		d.t.Helper()
		for st.busy {
			select {
			case fn := <-posts:
				fn()
			case <-time.After(20 * time.Second):
				d.t.Fatal("the sync goes on")
			}
		}
		d.settle()
	}
}

// TestCloudSyncStopsWithItsPlugin has the user turn the plugin off or remove it
// while it syncs. It does not go on where nobody sees it.
func TestCloudSyncStopsWithItsPlugin(t *testing.T) {
	for how, end := range map[string]func(d *cloudDemo){
		"off":     func(d *cloudDemo) { d.a.setPluginEnabled(cloudSyncPluginID, false) },
		"removed": func(d *cloudDemo) { d.a.uninstallPlugin(cloudSyncPluginID) },
		"elsewhere": func(d *cloudDemo) {
			d.must(d.a.plugins.SetEnabled(cloudSyncPluginID, false))
			d.a.reloadPlugins()
		},
	} {
		t.Run(how, func(t *testing.T) {
			d := newCloudDemo(t)
			d.changes(2)
			d.show()
			ended := d.syncWaits()
			end(d)
			d.a.notices = nil
			ended()
			d.foot("没有开启云端同步", "和版本历史里的旧版本对照")
			if len(d.a.notices) > 0 || d.a.cloudRuns() || d.a.cloud.writes != nil {
				t.Fatalf("it runs %v, writes %v and says %q", d.a.cloudRuns(), d.a.cloud.writes != nil, d.a.notices)
			}
		})
	}
}

// TestCloudSyncAfterAStoppedOne installs the plugin again and syncs before the
// sync that ended with the old one was heard of.
func TestCloudSyncAfterAStoppedOne(t *testing.T) {
	d := newCloudDemo(t)
	d.show()
	first := d.syncWaits()
	d.a.uninstallPlugin(cloudSyncPluginID)
	d.a.search.async = false
	installCloudSyncViaUI(t, d.a, d.tt)
	d.a.pluginsUI.settings.open = false
	second := d.syncWaits()
	writes := d.a.cloud.writes
	d.a.notices = nil
	first()
	if d.a.cloud.writes != writes || !d.a.cloudRuns() || d.a.cloud.failed != "" || len(d.a.notices) > 0 {
		t.Fatalf("the end of the first sync counts for the second: %q %q", d.a.cloud.failed, d.a.notices)
	}
	d.a.setPluginEnabled(cloudSyncPluginID, false)
	second()
}

// TestCloudStoppedSyncEndsLast hears of the sync that ended with the old plugin
// only after one of the new plugin did not work. The panel goes on telling why.
func TestCloudStoppedSyncEndsLast(t *testing.T) {
	d := newCloudDemo(t)
	d.show()
	first := d.syncWaits()
	d.a.uninstallPlugin(cloudSyncPluginID)
	d.a.search.async = false
	installCloudSyncViaUI(t, d.a, d.tt)
	d.a.pluginsUI.settings.open = false
	second := d.syncWaits()
	d.a.pluginsUI.stops[cloudSyncPluginID]()
	second()
	said := d.a.cloudFoot()
	if said.title != "同步失败" {
		t.Fatalf("setup: the panel says %+v", said)
	}
	first()
	if got := d.a.cloudFoot(); got.title != said.title || got.reason != said.reason {
		t.Fatalf("the panel says %+v, before %+v", got, said)
	}
}

// TestCloudAnswerOfAStoppedSync has the plugin answer after the user turned it
// off and on again. What it says did not work is no news then, but a merge that
// did not go up is.
func TestCloudAnswerOfAStoppedSync(t *testing.T) {
	const status = "同步失败：请求已取消"
	start := func() *cloudDemo {
		d := newCloudDemo(t)
		d.changes(2)
		d.a.pluginsUI.instances[cloudSyncPluginID] = syncPlugin(func(plugin.SpaceService) (*plugin.Response, error) {
			d.a.setPluginEnabled(cloudSyncPluginID, false)
			d.a.setPluginEnabled(cloudSyncPluginID, true)
			return &plugin.Response{Status: status, Toast: status}, nil
		})
		return d
	}
	for _, open := range []bool{false, true} {
		d := start()
		if open {
			d.show()
		}
		d.sync()
		d.settle()
		if st := d.a.pluginRunState(cloudSyncPluginID); st.err != "" || st.status == status || len(d.a.notices) > 0 || d.a.cloud.failed != "" {
			t.Fatalf("with the panel open %v: %q %q %q %q", open, st.err, st.status, d.a.notices, d.a.cloud.failed)
		}
	}
	d := start()
	d.a.runPluginCommand(d.a.cloudPlugin(), "sync-now", map[string]any{"trigger": "post-merge"}, true)
	if !d.soon("合并结果已经保存，还没有上传") || d.tt.HasText("已经上传到云端") {
		t.Fatalf("after a merge: %q", d.tt.Texts())
	}
}

// TestCloudSyncForgottenWithItsPlugin has the user turn the plugin off and on
// again. How the last sync went, and that this ended one, is no news then.
func TestCloudSyncForgottenWithItsPlugin(t *testing.T) {
	for how, turn := range map[string]func(d *cloudDemo, on bool){
		"here": func(d *cloudDemo, on bool) { d.a.setPluginEnabled(cloudSyncPluginID, on) },
		"elsewhere": func(d *cloudDemo, on bool) {
			d.must(d.a.plugins.SetEnabled(cloudSyncPluginID, on))
			d.a.reloadPlugins()
		},
	} {
		t.Run(how, func(t *testing.T) {
			d := newCloudDemo(t)
			d.changes(2)
			d.show()
			fits := func(when string) {
				t.Helper()
				d.settle()
				d.foot("上次同步 14:20", "2 篇文档等待上传", "立即同步")
				if got := d.a.cloudBadge(); got.kind == gitBadgeFailed || len(d.a.notices) > 0 {
					t.Fatalf("%s: the button shows %+v, and it says %q", when, got, d.a.notices)
				}
			}
			d.soft("云端拒绝写入。")
			d.sync()
			d.settle()
			d.foot("同步失败", "改动还在本机，没有丢", "重试", "云端拒绝写入。")
			turn(d, false)
			d.settle()
			turn(d, true)
			fits("after a sync that failed")

			ended := d.syncWaits()
			turn(d, false)
			turn(d, true)
			ended()
			fits("after a sync that ended")
		})
	}
}

// TestCloudPluginUpdatedWhileItSyncs has the plugin replaced under a sync.
func TestCloudPluginUpdatedWhileItSyncs(t *testing.T) {
	d := newCloudDemo(t)
	d.show()
	d.a.pluginsUI.instances[cloudSyncPluginID] = syncPlugin(func(plugin.SpaceService) (*plugin.Response, error) {
		return nil, errors.New("module closed with exit_code(4022250974)")
	})
	d.sync()
	d.settle()
	d.foot("同步失败", "改动还在本机，没有丢", "重试", "同步到一半时插件停止了运行，请再试一次。")
}

// TestCloudPullFails checks that a space that could not be fetched is told of
// beside the panel too, for it says nothing of that. The panel knows what the
// user did meanwhile.
func TestCloudPullFails(t *testing.T) {
	d := newCloudDemo(t)
	d.show()
	d.a.pluginsUI.instances[cloudSyncPluginID] = syncPlugin(func(plugin.SpaceService) (*plugin.Response, error) {
		d.a.pluginsUI.settings.open = false
		d.write("新的一篇.md", "# 新的一篇\n")
		d.a.filesChanged(d.here(), []mygo.FileEvent{{Op: mygo.FileCreate, Path: "新的一篇.md"}})
		d.settle()
		return nil, errors.New("云端没有回应")
	})
	items := []remoteSpaceItem{{Name: "归档", Folder: "归档"}}
	d.a.openPluginSettings(cloudSyncPluginID)
	d.a.setCloudSyncRemoteSpaces(items)
	d.a.pullAllRemoteSpaces(items)
	if !d.soon("插件「云端同步」执行失败。云端没有回应") {
		t.Fatalf("nothing tells of it: %q", d.tt.Texts())
	}
	d.settle()
	d.foot("上次同步 14:20", "1 篇文档等待上传", "立即同步")
}

// TestCloudChangesOfWhatIsNotSynced shows what changed since the last sync when
// there is none to compare with any more. The page then has what is older in
// the space's version history, or is the document again when that has nothing.
func TestCloudChangesOfWhatIsNotSynced(t *testing.T) {
	for how, end := range map[string]func(d *cloudDemo){
		"another place": func(d *cloudDemo) {
			d.a.openPluginSettings(cloudSyncPluginID)
			*d.a.pluginsUI.settings.strBufs["webdavRoot"] = "备份"
			if !d.a.savePluginSettings() {
				d.t.Fatal("the settings were not saved")
			}
			d.a.pluginsUI.settings.open = false
		},
		"off":              func(d *cloudDemo) { d.a.setPluginEnabled(cloudSyncPluginID, false) },
		"only another one": func(d *cloudDemo) { d.takes(d.work) },
	} {
		for _, older := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, older %v", how, older), func(t *testing.T) {
				d := newCloudDemo(t)
				d.a.open(gitDemoMinutes)
				d.settle()
				if older {
					d.a.doc.ed.SetSelection(0, 0)
					d.a.doc.ed.ReplaceText(nil, "改")
					d.a.flush()
				} else {
					d.write(gitDemoMinutes, "改"+d.read(gitDemoMinutes))
					d.a.checkDisk()
				}
				d.show()
				d.a.cloudReview(d.here(), gitDemoMinutes)
				d.settle()
				d.has("和上次同步时相比")
				end(d)
				d.settle()
				if !older {
					d.noReview()
					return
				}
				if d.review().base != sinceVersion {
					t.Fatal("it still compares with the last sync")
				}
				d.has("和版本历史里的旧版本相比")
			})
		}
	}
}

// TestCloudAnotherServer has the user sync with another place. What the sync
// kept is about the one before, so it tells nothing any more.
func TestCloudAnotherServer(t *testing.T) {
	d := newCloudDemo(t)
	d.show()
	d.has("和云端一致")
	save := func(id, value string) {
		t.Helper()
		d.a.openPluginSettings(cloudSyncPluginID)
		*d.a.pluginsUI.settings.strBufs[id] = value
		if !d.a.savePluginSettings() {
			t.Fatal("the settings were not saved")
		}
		d.a.pluginsUI.settings.open = false
		d.settle()
	}
	was, _ := d.a.pluginConfig(d.a.cloudPlugin())["webdavURL"].(string)
	save("webdavURL", strings.TrimSuffix(was, "/"))
	d.foot("上次同步 14:20", "没有等待上传的文档", "立即同步") // the same place
	for _, change := range [][2]string{{"webdavURL", "https://other.example.com/dav/"}, {"webdavRoot", "备份"}, {"webdavUsername", "bob"}} {
		save(change[0], change[1])
		save(change[0], change[1]) // which changes nothing
		d.has("最近没有改动")
		d.lacks("和云端一致")
		d.foot("还没有同步过", "先和版本历史对照", "立即同步")
		if got := d.a.cloudBadge(); got != (gitBadge{}) {
			t.Fatalf("%s: the button shows %+v", change[0], got)
		}
		d.now = d.now.Add(time.Minute)
		d.syncTakesNothing(nil)
		d.sync()
		settleGit(d.tt)
		d.has("和云端一致")
		d.now = d.now.Add(time.Minute)
	}
}

// TestCloudSyncWithinATick has a sync with another server end at what the disk
// calls the same time as the one before. The plugin says what it synced.
func TestCloudSyncWithinATick(t *testing.T) {
	d := newCloudDemo(t)
	d.show()
	d.a.openPluginSettings(cloudSyncPluginID)
	*d.a.pluginsUI.settings.strBufs["webdavURL"] = "https://other.example.com/dav/"
	if !d.a.savePluginSettings() {
		t.Fatal("the settings were not saved")
	}
	d.a.pluginsUI.settings.open = false
	d.settle()
	d.foot("还没有同步过", "先和版本历史对照", "立即同步")
	d.a.pluginsUI.instances[cloudSyncPluginID] = syncPlugin(func(plugin.SpaceService) (*plugin.Response, error) {
		return &plugin.Response{Data: map[string]any{"syncedSpaceIds": []any{d.here()}}}, nil
	})
	d.sync()
	d.settle()
	d.foot("上次同步 14:20", "没有等待上传的文档", "立即同步")
}

// syncTakesNothing has the next syncs find nothing to do on any server, and
// note that. meanwhile is what the user does while they run.
func (d *cloudDemo) syncTakesNothing(meanwhile func()) {
	d.a.pluginsUI.instances[cloudSyncPluginID] = syncPlugin(func(plugin.SpaceService) (*plugin.Response, error) {
		if meanwhile != nil {
			meanwhile()
		}
		d.syncedAt(d.a.state.ActiveSpace(), d.now.Hour(), d.now.Minute())
		d.syncedAt(d.work, d.now.Hour(), d.now.Minute())
		return &plugin.Response{Toast: "云端同步完成：没有变化", Status: "云端同步完成：没有变化"}, nil
	})
}

// TestCloudServerWhileItIsTyped goes through the settings as the user does, who
// types an address, looks at the other kind of server, or gives a space another
// folder. What is synced is so again once the settings are as they were.
func TestCloudServerWhileItIsTyped(t *testing.T) {
	d := newCloudDemo(t)
	d.changes(2)
	// Synced by an ArcMD that did not keep where to.
	d.must(os.Remove(filepath.Join(d.a.cloudSyncStateDir(), cloudSyncedToFile)))
	d.a.cloud = cloudPanelState{}
	d.show()
	synced := func() { t.Helper(); d.foot("上次同步 14:20", "2 篇文档等待上传", "立即同步") }
	moved := func() {
		t.Helper()
		d.foot("还没有同步过", "先和版本历史对照", "立即同步")
		if !d.a.cloudSyncedAt(d.work.ID).IsZero() {
			t.Fatal("the other space counts as synced")
		}
	}
	synced()
	ss := &d.a.pluginsUI.settings
	set := func(change func()) {
		t.Helper()
		d.a.openPluginSettings(cloudSyncPluginID)
		change()
		if !d.a.savePluginSettings() {
			t.Fatal("the settings were not saved")
		}
		ss.open = false
		d.settle()
	}
	address, server := *ss.strBufs["webdavURL"], *ss.segBufs["provider"]
	for _, change := range [][2]func(){
		{func() { *ss.strBufs["webdavURL"] = address + "x" }, func() { *ss.strBufs["webdavURL"] = address }},
		{func() { *ss.segBufs["provider"] = 1 - server }, func() { *ss.segBufs["provider"] = server }},
	} {
		set(change[0])
		moved()
		d.a.cloud = cloudPanelState{} // the next start
		d.show()
		moved()
		d.a.pluginsUI.instances[cloudSyncPluginID] = syncPlugin(func(plugin.SpaceService) (*plugin.Response, error) {
			return nil, errors.New("云端没有回应")
		})
		d.sync()
		d.settle()
		if d.a.cloud.failed == "" || !d.a.cloudSyncedAt(d.here()).IsZero() {
			t.Fatal("a sync that failed counts")
		}
		d.a.cloud.failed = ""
		set(change[1])
		synced()
	}
	bind := func(folder string) func() {
		return func() { setPluginSpaceBinding(ss.values, d.here(), folder, "") }
	}
	set(bind("别的文件夹"))
	d.foot("还没有同步过", "先和版本历史对照", "立即同步")
	if d.a.cloudSyncedAt(d.work.ID).IsZero() {
		t.Fatal("the other space counts as moved")
	}
	set(bind(""))
	synced()

	// A sync under way still goes to where it began.
	d.now = d.now.Add(time.Minute)
	d.syncTakesNothing(func() { set(func() { *ss.strBufs["webdavURL"] = "https://other.example.com/dav/" }) })
	d.sync()
	settleGit(d.tt)
	moved()
	set(func() { *ss.strBufs["webdavURL"] = address })
	d.foot("上次同步 刚刚", "2 篇文档等待上传", "立即同步")
}

// TestCloudMergeOfASpaceNotSynced has the user take a space out of the sync
// before they settle its conflict: nothing is uploaded, and nothing says so.
func TestCloudMergeOfASpaceNotSynced(t *testing.T) {
	d := newCloudDemo(t)
	d.conflicts(gitDemoMinutes)
	d.sync()
	d.takes(d.work)
	d.show()
	d.a.closeGitToast()
	theirs := d.cloudHas(d.a.state.ActiveSpace(), gitDemoMinutes)
	d.foot("这个空间没有加入云端同步", "和版本历史里的旧版本对照", "设置…")
	d.click("解决「周会纪要」的冲突")
	settleMerge(d.tt)
	d.lacks("合并完成后自动上传")
	for len(d.merge().left()) > 0 {
		d.tap("采用本机")
	}
	d.must(d.tt.Click("完成合并"))
	if !d.soon("「周会纪要」已合并并保存") {
		t.Fatalf("nothing says that it is saved: %q", d.tt.Texts())
	}
	settleGit(d.tt)
	d.lacks("已经上传到云端")
	if got := d.cloudHas(d.a.state.ActiveSpace(), gitDemoMinutes); got != theirs {
		t.Fatalf("the cloud has %q", got)
	}
}

// TestCloudPanelFollowsTyping checks that the panel shows what is typed and not
// saved when autosave is off, once the user pauses.
func TestCloudPanelFollowsTyping(t *testing.T) {
	d := newCloudDemo(t)
	d.a.prefs.NoAutosave = true
	d.show()
	d.has("和云端一致")
	d.a.doc.ed.SetSelection(0, 0)
	d.a.doc.ed.ReplaceText(nil, "New ")
	d.tt.Frame()
	d.tt.Advance(autosaveDelay / 2)
	if n := len(d.a.cloudRows(d.here())); n != 0 {
		t.Fatalf("%d files are listed while the user types", n)
	}
	d.settle()
	d.has("本机改动", "+2", "−1")
	d.foot("上次同步 14:20", "1 篇文档等待上传", "立即同步")
	if d.read(gitDemoIdeas) == d.a.doc.text() {
		t.Fatal("it was saved")
	}
	d.a.doc.ed.Undo()
	d.settle()
	d.has("和云端一致")
}

// TestCloudCountsWhatIsTyped types on in a document two programs changed. It
// is not saved until the user decides, and the card counts what is there.
func TestCloudCountsWhatIsTyped(t *testing.T) {
	d := newCloudDemo(t)
	d.write(gitDemoIdeas, "# Ideas\n\n第 1 条。\n\n第 2 条。\n\n第 3 条。\n\n第 4 条。\n")
	d.a.checkDisk()
	d.show()
	d.diskConflict(gitDemoIdeas, "第 1 条", "这里的第 1 条", "别处的第 1 条")
	d.a.prefs.NoAutosave = false
	d.a.onCloudFilesChanged(d.here())
	d.settle()
	places := func() int {
		return d.a.cloud.spaces[d.here()].places[conflictID{mergeDisk, place{d.here(), gitDemoIdeas}}]
	}
	if n := places(); n != 1 {
		t.Fatalf("setup: %d places", n)
	}
	d.writtenAt(gitDemoIdeas, strings.Replace(d.a.doc.diskNow, "第 4 条", "别处的第 4 条", 1), 14, 31)
	d.a.checkDisk()
	d.a.onCloudFilesChanged(d.here())
	d.settle()
	if n := places(); n != 1 {
		t.Fatalf("setup: %d places before it is changed here too", n)
	}
	at := ui.UTF16Len(before(mergeDocText(d.a.doc), "第 4 条"))
	d.a.doc.ed.SetSelection(at, at)
	d.a.doc.ed.ReplaceText(nil, "这里的")
	d.settle()
	if n := places(); n != 2 || !d.a.doc.conflict {
		t.Fatalf("the card counts %d places", n)
	}
}

func before(s, sep string) string { s, _, _ = strings.Cut(s, sep); return s }

// TestCloudChangesOverAnotherHome syncs in one space while the page of a file
// that is gone waits over the home of another. Nothing waits there any more.
func TestCloudChangesOverAnotherHome(t *testing.T) {
	d := newCloudDemo(t)
	here := d.here()
	d.must(os.Remove(filepath.Join(d.root, gitDemoOld)))
	d.a.refreshTree()
	d.a.openSpaceHome()
	d.settle()
	d.a.switchSpace(d.work.ID)
	d.a.openSpaceHome()
	d.settle()
	d.a.switchSpace(here)
	d.settle()
	d.a.cloudReview(here, gitDemoOld)
	d.settle()
	d.has("已经在本机删除，下次同步时云端也会删除")
	d.a.switchSpace(d.work.ID)
	d.settle()
	d.sync()
	d.settle()
	if d.cloudHas(d.a.state.Get(here), gitDemoOld) != "" {
		t.Fatal("setup: the cloud still has it")
	}
	d.a.switchSpace(here)
	d.settle()
	d.lacks("已经在本机删除，下次同步时云端也会删除")
	d.noReview()
}

// TestCloudChangesCloseAfterTheSync syncs while the page of a changed file
// shows. Nothing is changed about it any more, also where the sync keeps no
// text of what it took.
func TestCloudChangesCloseAfterTheSync(t *testing.T) {
	arcmd := func(text string) string {
		out, err := editor.ImportMarkdown(text).EncodeFile()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	db := apartDatabases(t)
	for rel, versions := range map[string][2]string{
		"旧格式.arcmd":    {arcmd("# 旧格式\n\n第一段。\n"), arcmd("# 旧格式\n\n第一段改过。\n")},
		"任务.db.md":     {db[0], db[1]},
		gitDemoPicture: {string(encodePNG(t, 8, 8)), string(encodePNG(t, 9, 8))},
		gitDemoIdeas:   {"# Ideas\n\n一。\n", "# Ideas\n\n一。\n\n二。\n"},
	} {
		t.Run(rel, func(t *testing.T) {
			d := newCloudDemo(t)
			d.write(rel, versions[0])
			d.a.checkDisk()
			d.sync()
			d.write(rel, versions[1])
			d.a.checkDisk()
			d.a.refreshTree()
			d.a.cloudReview(d.here(), rel)
			d.settle()
			if r := d.a.reviewFor(d.a.doc); r == nil || r.rel != rel || r.strip().text != "和上次同步时相比" {
				t.Fatal("setup: its changes do not show")
			}
			d.sync()
			d.settle()
			if got := d.cloudHas(d.a.state.ActiveSpace(), rel); got != versions[1] {
				t.Fatalf("setup: the cloud has %d bytes", len(got))
			}
			d.noReview()
		})
	}
}

// TestCloudChangesOfAForgottenText has a sync cut off after it kept the text of
// the document whose changes show, and before it wrote down that it did.
func TestCloudChangesOfAForgottenText(t *testing.T) {
	d := newCloudDemo(t)
	d.changes(1)
	d.a.cloudReview(d.here(), gitDemoMinutes)
	d.settle()
	d.review()
	d.a.pluginsUI.instances[cloudSyncPluginID] = syncPlugin(func(plugin.SpaceService) (*plugin.Response, error) {
		writeCloudBaseSnapshot(d.a.cloudSyncStateDir(), d.here(), gitDemoMinutes, d.read(gitDemoMinutes))
		return nil, errors.New("module closed with context canceled")
	})
	d.sync()
	if !d.soon("没有保留上次同步时的内容，看不到改了哪里。") {
		t.Fatalf("nothing tells why: %q", d.tt.Texts())
	}
	d.settle()
	d.noReview()
}

// ---- reading

// TestCloudChangesReadBeforeTheSyncEnds has a sync end between the reading of
// a file's versions and the moment its page shows.
func TestCloudChangesReadBeforeTheSyncEnds(t *testing.T) {
	d := newCloudDemo(t)
	d.changes(1)
	var held heldWork
	d.a.gitPanel.background = held.add
	d.a.cloudReview(d.here(), gitDemoMinutes)
	if len(held.jobs) != 1 {
		t.Fatalf("setup: read %d times", len(held.jobs))
	}
	show := held.jobs[0]()
	d.a.gitPanel.background = nil
	d.sync()
	d.settle()
	if got := d.cloudHas(d.a.state.ActiveSpace(), gitDemoMinutes); got != d.read(gitDemoMinutes) {
		t.Fatal("setup: it was not uploaded")
	}
	show()
	d.settle()
	if d.noReview(); d.a.doc == nil || d.a.doc.rel != gitDemoMinutes {
		t.Fatal("the document does not show")
	}
}

// held has what is read in the background wait.
type heldWork struct{ jobs []func() func() }

func (h *heldWork) add(work func() func()) { h.jobs = append(h.jobs, work) }

// run does the first n jobs, or all with 0.
func (h *heldWork) run(n int) {
	for i := 0; len(h.jobs) > 0 && (n == 0 || i < n); i++ {
		job := h.jobs[0]
		h.jobs = h.jobs[1:]
		job()()
	}
}

// TestCloudPanelDropsAnotherSpace checks that what was still being read when
// the space changed does not show in the new one.
func TestCloudPanelDropsAnotherSpace(t *testing.T) {
	d := newCloudDemo(t)
	d.changes(4)
	d.others()
	d.a.refreshTree()
	d.a.open(gitDemoIdeas)
	var held heldWork
	d.a.gitPanel.background = held.add
	personal := d.here()
	d.a.openCloudPanel()
	d.settle()
	d.has("正在读取改动…")
	if len(held.jobs) == 0 {
		t.Fatal("nothing is read in the background")
	}
	old := held.jobs
	held.jobs = nil

	d.a.switchSpace(d.work.ID)
	d.settle()
	for _, job := range old {
		job()()
	}
	d.settle()
	if known := d.a.cloud.spaces[personal]; known.read {
		t.Fatal("what was read for the space before was kept")
	}
	d.lacks("本机改动", "周会纪要")
	held.run(0)
	d.settle()
	d.has("本机改动", "季度复盘", "其他空间", "Personal")
	if d.a.cloud.reading != nil {
		t.Fatal("something is still being read")
	}

	// Closing the panel ends it as well.
	d.click("重新读取")
	d.a.closeCloudPanel()
	held.run(0)
	d.settle()
	if d.a.cloud.reading != nil {
		t.Fatal("something is still being read")
	}
}

// The user need not switch to another space for it to become the current one.
func TestCloudPanelWhenItsSpaceGoes(t *testing.T) {
	for name, goes := range map[string]func(d *cloudDemo) (gone string){
		"it is removed": func(d *cloudDemo) string {
			id := d.here()
			d.a.removeSpace(id)
			return id
		},
		"the external space is hidden": func(d *cloudDemo) string {
			d.a.openSystemFile(externalFile(t, "外部.md", "# 外部\n"))
			d.settle()
			d.a.openCloudPanel()
			d.settle()
			id := d.here()
			d.a.clearAndHideExternal()
			return id
		},
		"another program asks for a document of another one": func(d *cloudDemo) string {
			d.must(d.a.state.SetActive(d.work.ID))
			d.a.modelChanged()
			return ""
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newCloudDemo(t)
			d.takes(d.a.state.Add("第三个", t.TempDir())) // what is not synced is read while it is the current one
			d.show()
			gone := goes(d)
			d.settle()
			d.tt.Advance(time.Second)
			d.settle()
			if d.here() == gone {
				t.Fatal("the space is still the current one")
			}
			if known := d.a.cloud.spaces[d.here()]; !known.read {
				t.Fatalf("nothing was read of the space that shows now: %q", d.tt.Texts())
			}
			d.lacks("正在读取改动…")
			if _, ok := d.a.cloud.spaces[gone]; ok {
				t.Fatal("the panel still knows the space that is gone")
			}
		})
	}
}

// TestCloudPanelReadsOnceMore checks that what changes while it reads is read
// after it, once.
func TestCloudPanelReadsOnceMore(t *testing.T) {
	d := newCloudDemo(t)
	d.show()
	var held heldWork
	d.a.gitPanel.background = held.add
	d.changes(1)
	for range 5 {
		d.a.onCloudFilesChanged(d.here())
	}
	d.settle()
	if n := len(held.jobs); n != 1 {
		t.Fatalf("%d jobs for one burst of changes", n)
	}
	d.write("新的.md", "# 新\n")
	for range 3 {
		d.a.onCloudFilesChanged(d.here())
		d.settle()
	}
	held.run(1)
	d.settle()
	if n := len(held.jobs); n != 1 {
		t.Fatalf("%d jobs after more changes", n)
	}
	held.run(1)
	d.settle()
	d.has("新的", "周会纪要", "2")
	if len(held.jobs) != 0 || d.a.cloud.reading != nil {
		t.Fatal("it does not come to an end")
	}
}

func TestCloudPanelFolderGone(t *testing.T) {
	d := newCloudDemo(t)
	d.changes(3)
	d.show()
	away := d.root + "-away"
	d.must(os.Rename(d.root, away))
	d.click("重新读取")
	settleGit(d.tt)
	d.has("读取改动失败", "上面可能不是最新的", "找不到这个空间的文件夹，它可能被移走了。", "重新读取")
	d.has("本机改动", "3") // as it was known
	d.must(os.Rename(away, d.root))
	d.tt.ClickAt(d.spot("重新读取"))
	settleGit(d.tt)
	d.lacks("读取改动失败")
	d.foot("上次同步 14:20", "3 篇文档等待上传", "立即同步")
}

// ---- where it opens from

func TestCloudPanelTakesTurnsWithGit(t *testing.T) {
	d := newCloudDemo(t)
	d.a.gitPanel.open = false
	d.write(".gitignore", ".arcmd\n")
	d.tt.Resize(1360, 820)
	d.changes(2)
	d.show()
	width := d.a.sideWidth(ui.Size{Width: 1360, Height: 820})
	d.a.openGitPanel()
	d.settle()
	if d.a.cloud.open || !d.a.gitPanel.open || d.a.sideShows() != sideGit {
		t.Fatal("expected version control in the place of the changes")
	}
	d.a.openCloudPanel()
	d.settle()
	if !d.a.cloud.open || d.a.gitPanel.open || d.a.sideShows() != sideCloud {
		t.Fatal("expected the changes in the place of version control")
	}
	if now := d.a.sideWidth(ui.Size{Width: 1360, Height: 820}); now != width {
		t.Fatalf("the document is moved: %v, then %v", width, now)
	}
	d.click("移到下边")
	settleGit(d.tt)
	if !d.a.sideBelow() || !d.a.cloud.open {
		t.Fatal("expected the panel below the document")
	}
	d.has("本机改动", "周会纪要")
	d.click("移到右边")
	settleGit(d.tt)
	if d.a.sideBelow() {
		t.Fatal("expected the panel right of the document")
	}
}

func TestCloudPanelCommands(t *testing.T) {
	d := newCloudDemo(t)
	d.conflicts(gitDemoMinutes)
	d.sync()
	run := func(title string) {
		t.Helper()
		for _, act := range d.a.actions() {
			if act.title == title {
				act.run()
				settleGit(d.tt)
				return
			}
		}
		t.Fatalf("no command %q", title)
	}
	run("查看变更和冲突")
	if d.a.sideShows() != sideCloud {
		t.Fatal("the panel did not open")
	}
	place := d.a.sideBelow()
	run(map[bool]string{false: "面板：移到下边", true: "面板：移到右边"}[place])
	if d.a.sideBelow() == place {
		t.Fatal("the panel did not move")
	}
	d.a.closeCloudPanel()
	d.a.open(gitDemoMinutes)
	settleGit(d.tt)
	run("解决这篇文档的冲突")
	if d.merge() == nil {
		t.Fatal("the merge did not open")
	}
	// The page of the plugin has a button for it.
	d.a.openPlugins()
	settle(d.tt)
	d.must(d.tt.Click("变更"))
	settleGit(d.tt)
	if d.a.library.open || d.a.sideShows() != sideCloud {
		t.Fatal("the button of the plugin did not open the panel")
	}
}

func TestCloudPanelInEnglish(t *testing.T) {
	d := newCloudDemo(t)
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("zh-Hans") })
	d.changes(1)
	d.others()
	d.show()
	d.has("Changes", "Changes on this computer", "Other spaces", "3 documents changed", "Last synced 14:20", "2 documents waiting to upload", "Sync Now")
	d.click("Sync Now")
	settleGit(d.tt)
	d.has("In sync with the cloud", "Documents you change show up here", "Last synced just now", "Nothing waiting to upload")
	d.add("Welcome.md", "One more line.\n")
	d.click("Refresh")
	settleGit(d.tt)
	d.has("1 document waiting to upload")
}

// A panel that is made anew in other colors shows what the one before it did,
// at the same places.
func TestCloudPanelMadeAnewIsTheSame(t *testing.T) {
	down := func(d *cloudDemo, name string, by float32) {
		d.tt.Scroll(d.spot(name), 0, by)
		d.settle()
	}
	for _, tc := range []struct {
		name string
		open func(d *cloudDemo)
	}{
		{"all changes", func(d *cloudDemo) {
			d.lots(60)
			d.show()
			down(d, "本机改动", 5000)
			d.click(gitPlural("还有 %d 个文件", 10))
		}},
		{"conflicts", func(d *cloudDemo) {
			files := make([]string, 12)
			for i := range files {
				files[i] = fmt.Sprintf("Plans/%02d.md", i)
			}
			d.conflicts(files...)
			d.sync()
			d.show()
			down(d, "需要你决定", 90)
		}},
		{"another space", func(d *cloudDemo) {
			for i := range 30 {
				d.workWrites(fmt.Sprintf("Plans/%02d.md", i), gitLines("计划", 3))
			}
			d.show()
			d.click("工作")
			down(d, "工作", 90)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cloudPlaces(t, func(t *testing.T, d *cloudDemo) {
				tc.open(d)
				d.staysInTheDark()
			})
		})
	}
}

// The band crosses the cards when the changes are read again, not when the
// panel is made anew in other colors.
func TestCloudBandIsForReading(t *testing.T) {
	cloudPlaces(t, func(t *testing.T, d *cloudDemo) {
		d.changes(4)
		d.show()
		// early is the card 200 ms after do, and late when all is at rest.
		early := func(do func()) (early, late *image.RGBA) {
			card := func() *image.RGBA {
				r := d.a.side.layout.parts[sideChanges].Bounds()
				return d.tt.Image().SubImage(image.Rect(int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H))).(*image.RGBA)
			}
			do()
			d.tt.Frame()
			d.tt.Advance(200 * time.Millisecond)
			early = card()
			d.settle()
			return early, card()
		}
		if early, late := early(func() { d.tt.ClickAt(d.spot("重新读取")) }); slices.Equal(early.Pix, late.Pix) {
			t.Fatal("setup: no band crossed the card")
		}
		d.tt.MoveTo(ui.Point{X: 600, Y: 30}) // for no tooltip
		d.settle()
		now, late := early(func() { d.tt.SetDark(true) })
		samePicture(t, "card", now, late)
	})
}

// Another folder of the space is not taken for one whose files are deleted.
func TestCloudPanelOfASpaceWithAnotherFolder(t *testing.T) {
	d := newCloudDemo(t)
	d.show()
	sp := d.a.state.ActiveSpace()
	root := sp.Root
	deleted := func() (n int) {
		d.settle()
		for _, f := range d.a.cloudRows(sp.ID) {
			if f.status == merge.StatusDeleted {
				n++
			}
		}
		return n
	}
	was := deleted()
	if !d.a.applySpaceFolderRelocation(sp.ID, t.TempDir()) {
		t.Fatalf("setup: %q", d.a.notices)
	}
	if n := deleted(); n != 0 || !d.a.cloudHere().synced.IsZero() {
		t.Errorf("%d files are deleted, and the space was synced at %v", n, d.a.cloudHere().synced)
	}
	if !d.a.applySpaceFolderRelocation(sp.ID, root) {
		t.Fatalf("setup: %q", d.a.notices)
	}
	if n := deleted(); n != was || d.a.cloudHere().synced.IsZero() {
		t.Errorf("back in its folder %d files are deleted, before %d; synced at %v", n, was, d.a.cloudHere().synced)
	}

	// An empty folder in the place of the one that was synced.
	d.must(os.Rename(root, filepath.Join(t.TempDir(), "away")))
	d.must(os.Mkdir(root, 0o755))
	d.a.cloudReadAgain()
	if n := deleted(); n != 0 || !strings.Contains(d.a.cloudHere().failed, "更换文件夹…") {
		t.Errorf("%d files are deleted, and the panel says %q", n, d.a.cloudHere().failed)
	}

	// One with a document that was synced. The next sync compares them all.
	d.write(gitDemoIdeas, "# 灵感\n")
	d.a.cloudReadAgain()
	if n := deleted(); n != 0 || d.a.cloudHere().failed != "" {
		t.Errorf("with one of the files %d are deleted, and the panel says %q", n, d.a.cloudHere().failed)
	}
}
