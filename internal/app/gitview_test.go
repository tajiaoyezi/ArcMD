package app

import (
	"context"
	"fmt"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/Ciao1019/ArcMD/internal/trashbin"
	"github.com/egoist/mygo/ui"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// has fails unless all texts show.
func (d *gitDemo) has(want ...string) {
	d.t.Helper()
	for _, w := range want {
		if !d.tt.HasText(w) {
			d.t.Fatalf("expected %q, got %v", w, d.tt.Texts())
		}
	}
}

// lacks fails when one of the texts shows.
func (d *gitDemo) lacks(unwanted ...string) {
	d.t.Helper()
	for _, w := range unwanted {
		if d.tt.HasText(w) {
			d.t.Fatalf("expected no %q, got %v", w, d.tt.Texts())
		}
	}
}

// press clicks the first thing with a name anywhere, for menus and questions,
// and waits for what it does.
func (d *gitDemo) press(name string) {
	d.t.Helper()
	d.must(d.tt.Click(name))
	settleGit(d.tt)
}

// fill clicks into the field with a name and types text.
func (d *gitDemo) fill(name, text string) {
	d.t.Helper()
	field, ok := d.tt.AccessByRole(ui.RoleTextField, name)
	if !ok {
		d.t.Fatalf("no field %q", name)
	}
	d.tt.ClickAt(field.Bounds.Center())
	d.tt.Type(text)
}

// menu opens the menu of a file.
func (d *gitDemo) menu(rel string) {
	d.t.Helper()
	d.tt.RightClickAt(d.spot(gitFileName(rel)))
	d.settle()
}

// remoteHead is what a branch of the remote is at.
func (d *gitDemo) remoteHead(branch string) string {
	d.t.Helper()
	repo, err := git.PlainOpen(d.bare)
	d.must(err)
	ref, err := repo.Reference(plumbing.NewBranchReferenceName(branch), true)
	if err != nil {
		return ""
	}
	return ref.Hash().String()
}

func (d *gitDemo) deleted() []trashbin.Item {
	d.t.Helper()
	items, err := d.a.bin.List(time.Now())
	d.must(err)
	return items
}

func (d *gitDemo) exists(rel string) bool {
	_, err := os.Stat(filepath.Join(d.root, filepath.FromSlash(rel)))
	return err == nil
}

// bothPlaces runs a test with the panel right of the document and below it.
func bothPlaces(t *testing.T, run func(t *testing.T, d *gitDemo)) {
	for _, place := range []string{sideRight, prefs.PanelBottom} {
		t.Run(place, func(t *testing.T) {
			d := newGitDemo(t)
			d.a.prefs.PanelPlace = place
			d.tt.Resize(1360, 820)
			run(t, d)
		})
	}
}

func TestGitPanelShowsTheSpace(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.changes(4)
		d.show()
		d.has("版本控制", "main", "检查点", "动态", "9 个版本 · 2 个分支", "改动", "4", "提交", "2 个提交还没推送", "推送")
		d.has("整理上线安排", "补充风险和签名进度", "更新灰度范围", "初始提交", "checkpoint-2")
		d.has("周会纪要", "Ideas", "发布清单", "旧版路线图草稿", "新建", "已删除", "10 分钟前", "今天 11:02")
		// The newest version is in sight, above the changes.
		list, _ := d.tt.AccessByRole(ui.RoleList, "检查点")
		if head := d.spot("整理上线安排"); head.Y < list.Bounds.Y || head.Y > list.Bounds.Y+list.Bounds.H {
			t.Fatalf("the current version is out of sight: %v in %v", head, list.Bounds)
		}
		d.click("收起面板")
		if d.a.gitPanel.open || d.tt.HasText("检查点") {
			t.Fatal("expected the panel closed")
		}
	})
}

func TestGitEnableWithRemoteFirst(t *testing.T) {
	d := newGitSpace(t)
	d.write("笔记.md", "# 笔记\n")
	d.bare = t.TempDir()
	_, err := git.PlainInitWithOptions(d.bare, &git.PlainInitOptions{
		InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")}, Bare: true,
	})
	d.must(err)
	d.a.refreshTree()
	d.a.openGitPanel()
	d.settle()
	d.has("这个空间还没有开启 Git", "开启 Git", ".arcmd 和系统临时文件会自动忽略")
	d.lacks("检查点", "改动", "main")

	d.click("先设置远端…")
	if !d.a.gitPanel.remote.open || spacegit.IsRepo(d.root) {
		t.Fatal("expected only the remote's settings to open")
	}
	d.fill("地址", d.bare)
	d.press("保存")
	if spacegit.IsRepo(d.root) {
		t.Fatal("saving the remote enabled Git")
	}
	d.has("远端已设好："+gitOrigin("", d.bare), "修改远端…")
	d.lacks("先设置远端…")
	d.click("修改远端…")
	if got := d.a.gitPanel.remote.url; got != d.bare {
		t.Fatalf("the settings open with %q", got)
	}
	d.press("取消")

	d.click("开启 Git")
	settleGit(d.tt)
	snap := d.a.gitPanel.snap
	if !snap.IsRepo || !snap.HasHead || snap.RemoteURL != d.bare {
		t.Fatalf("expected a repository with the remote, got %+v", snap)
	}
	d.has("初始提交", "这个分支还没推送过", "没有要提交的改动")
	if ignored := d.read(".gitignore"); !strings.Contains(ignored, ".arcmd") {
		t.Fatalf("expected .arcmd ignored, got %q", ignored)
	}
}

func TestGitCommitWithoutMessage(t *testing.T) {
	d := newGitDemo(t)
	d.changes(3)
	d.show()
	before := d.a.gitPanel.snap.HeadHash
	d.click("提交")
	settleGit(d.tt)
	snap := d.a.gitPanel.snap
	if snap.HeadHash == before || len(snap.Changes) != 0 {
		t.Fatalf("expected everything committed, got %+v", snap)
	}
	if n := d.a.gitPanel.node(snap.HeadHash); n.Title != "更新 3 个文件" || n.Author != "林夏" {
		t.Fatalf("expected the files counted, got %+v", n)
	}
	d.has("更新 3 个文件", "10 个版本 · 2 个分支", "没有要提交的改动", "3 个提交还没推送")
	if got := d.a.gitBadge(); got != (gitBadge{}) {
		t.Fatalf("expected no badge, got %+v", got)
	}

	// There is nothing to commit twice.
	d.a.gitSubmitCommit()
	settleGit(d.tt)
	if d.a.gitPanel.snap.HeadHash != snap.HeadHash {
		t.Fatal("committed nothing as a version")
	}
}

// TestGitPanelInEnglish checks that one of something reads as one, that a day
// within a sentence begins small, and that a title nobody wrote is known.
func TestGitPanelInEnglish(t *testing.T) {
	d := newGitDemo(t)
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("zh-Hans") })
	d.push()
	d.add("Welcome.md", "One more line.\n")
	d.show()
	d.has("Version Control", "9 versions · 2 branches", "Changes", "In sync with the remote")
	d.click("Commit")
	settleGit(d.tt)
	d.has("Update 1 file", "10 versions · 2 branches", "1 commit not pushed")
	d.click("Activity")
	d.has("updated", "Yesterday")
	d.must(spacegit.SetRemote(d.root, "origin", filepath.Join(d.bare, "gone")))
	d.a.gitPush()
	d.tt.Advance(200 * time.Millisecond)
	d.has("is pushing 1 commit to")
	settleGit(d.tt)
	d.has("tried to push 1 commit to", "Push failed")
	d.a.gitRewind(d.at("整理上线安排"), ui.Element{})
	settleGit(d.tt)
	d.has("Back at the version from yesterday 18:05", "main still has its 1 later commit", "Switch Back to main")
}

func TestGitCommitWithNoteAndPush(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.changes(2)
		d.show()
		d.must(d.tt.Click("提交说明"))
		d.tt.Type("写下灰度安排")
		d.click("添加备注")
		d.must(d.tt.Focus("备注"))
		d.tt.Type("名单周三前发出")
		d.settle()
		d.click("其他提交方式")
		d.press("提交并推送")
		n := d.a.gitPanel.node(d.a.gitPanel.snap.HeadHash)
		if n.Title != "写下灰度安排" || strings.TrimSpace(n.Body) != "名单周三前发出" {
			t.Fatalf("expected the message and the note, got %+v", n)
		}
		if got := d.remoteHead("main"); got != n.Hash {
			t.Fatalf("expected the commit pushed, the remote is at %q", got)
		}
		d.has("和远端一致", "已提交并推送到 origin")
		if p := &d.a.gitPanel; p.commitMsg != "" || p.commitBody != "" || p.noteOpen {
			t.Fatalf("expected an empty message, got %q %q", p.commitMsg, p.commitBody)
		}

		// The button now does the same.
		d.add(gitDemoIdeas, "又一条想法。\n")
		d.a.refreshGitPanel()
		d.settle()
		d.click("提交并推送")
		settleGit(d.tt)
		if got := d.remoteHead("main"); got != d.a.gitPanel.snap.HeadHash || got == n.Hash {
			t.Fatalf("expected the next commit pushed too, the remote is at %q", got)
		}
	})
}

// Without animations the note is there in full at once, and takes the keys
// just the same.
// Below the document the field is a card, of which the message has the first
// line. A press under it writes there too.
func TestGitWritesWhereTheCardIsEmpty(t *testing.T) {
	d := newGitDemo(t)
	d.changes(1)
	d.show()
	d.press("移到下边")
	d.settle()
	message, button := d.spot("提交说明"), d.spot("添加备注")
	if button.Y-message.Y < 50 {
		t.Fatalf("no empty space between %v and %v", message, button)
	}
	empty := ui.Point{X: message.X, Y: (message.Y + button.Y) / 2}
	d.tt.ClickAt(empty)
	d.tt.Type("标题")
	d.click("添加备注")
	d.tt.Type("一行")
	d.must(d.tt.Focus("提交说明"))
	d.tt.ClickAt(ui.Point{X: message.X, Y: button.Y - 22})
	d.settle()
	d.tt.Type("。")
	if p := &d.a.gitPanel; p.commitMsg != "标题" || p.commitBody != "一行。" {
		t.Fatalf("the message is %q and the note %q", p.commitMsg, p.commitBody)
	}
}

func TestGitNoteTakesTheKeys(t *testing.T) {
	for _, still := range []bool{false, true} {
		bothPlaces(t, func(t *testing.T, d *gitDemo) {
			d.tt.SetReduceMotion(still)
			d.changes(1)
			d.show()
			d.must(d.tt.Click("提交说明"))
			d.tt.Type("标题")
			d.click("添加备注")
			d.tt.Type("第一行")
			d.tt.Key(0, ui.KeyEnter)
			d.tt.Type("第二行")
			d.settle()
			if p := &d.a.gitPanel; p.commitMsg != "标题" || p.commitBody != "第一行\n第二行" {
				t.Fatalf("still=%v: the message is %q and the note %q", still, p.commitMsg, p.commitBody)
			}
		})
	}
}

// Two lines of a note fit without scrolling.
func TestGitNoteHoldsTwoLines(t *testing.T) {
	d := newGitDemo(t)
	d.changes(1)
	d.show()
	d.click("添加备注")
	d.tt.Type("第一行\n第二行")
	d.settle()
	if e, ok := d.tt.AccessByRole(ui.RoleTextField, "备注"); !ok || e.Bounds.H < 8+2*19+8 {
		t.Fatalf("the note is %v high", e.Bounds.H)
	}
}

// A merge that a pull makes by itself has its title in the user's language, as
// one has that the user decided.
func TestGitPullTitlesItsMerge(t *testing.T) {
	for lang, want := range map[string]string{"zh-Hans": "合并 origin/main", "zh-Hant": "合併 origin/main", "en": "Merge origin/main"} {
		t.Run(lang, func(t *testing.T) {
			d := newGitDemo(t)
			t.Cleanup(func() { i18n.SetLanguage("zh-Hans") })
			d.a.prefs.Language = lang
			d.a.applyLanguage()
			d.write("随记.md", "# 随记\n")
			d.commit("写随记", "", "林夏", d.now)
			d.someone(gitDemoIdeas, "一条想法。\n", "补充想法")
			d.show()
			d.a.gitPull()
			settleGit(d.tt)
			snap := d.a.gitPanel.snap
			if n := d.a.gitPanel.node(snap.HeadHash); snap.PendingMerge != nil || !n.IsMerge || n.Title != want {
				t.Fatalf("the merge is %+v", n)
			}
			if !gitMergesRemote(want, "origin") {
				t.Fatal("the panel takes it for a merge with something else")
			}
		})
	}
}

// The title that ArcMD writes counts what the list of commits counts: a file
// under another name is one file, also when a little was changed in it.
func TestGitCommitCountsARenameOnce(t *testing.T) {
	d := newGitDemo(t)
	text := d.read(gitDemoMinutes)
	d.must(os.Remove(filepath.Join(d.root, filepath.FromSlash(gitDemoMinutes))))
	d.write("改名后的纪要.md", text+"\n补一句。\n")
	d.show()
	commit := func(want string, files int) {
		t.Helper()
		d.click("提交")
		settleGit(d.tt)
		if n := d.a.gitPanel.node(d.a.gitPanel.snap.HeadHash); n.Title != want || n.FileCount != files {
			t.Fatalf("the commit %q lists %d files, want %q and %d", n.Title, n.FileCount, want, files)
		}
	}
	commit("更新 1 个文件", 1)
	d.must(os.Rename(filepath.Join(d.root, "改名后的纪要.md"), filepath.Join(d.root, "纪要.md")))
	d.add(gitDemoIdeas, "又一条想法。\n")
	d.a.refreshGitPanel()
	d.settle()
	commit("更新 2 个文件", 2)
}

func TestGitNoteCanBeTakenAway(t *testing.T) {
	d := newGitDemo(t)
	d.changes(1)
	d.show()
	d.click("添加备注")
	d.must(d.tt.Focus("备注"))
	d.tt.Type("不要了")
	d.click("去掉备注")
	d.must(d.tt.Click("提交说明"))
	d.tt.Type("只有标题")
	d.click("提交")
	settleGit(d.tt)
	if n := d.a.gitPanel.node(d.a.gitPanel.snap.HeadHash); n.Title != "只有标题" || n.Body != "" {
		t.Fatalf("expected no note, got %+v", n)
	}
}

func TestGitManyFilesFold(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.many()
		d.show()
		rows := func() (n int) {
			for _, ch := range d.a.gitPanel.snap.Changes {
				for _, x := range d.tt.AccessAll() {
					if x.Role == ui.RoleButton && x.Name == gitFileName(ch.Path) {
						n++
						break
					}
				}
			}
			return n
		}
		d.has("改动", "18")
		if n := rows(); n >= 18 || n == 0 {
			t.Fatalf("expected a few of 18 files, got %d", n)
		}
		more := "还有 14 个文件"
		d.has(more)
		d.click(more)
		if n := len(d.a.gitPanel.snap.Changes); n != 18 || !d.a.gitPanel.allFiles {
			t.Fatalf("expected all files, got %d", n)
		}
		d.lacks(more)
		d.tt.Scroll(d.spot(gitFileName(gitDemoMinutes)), 0, 2000)
		d.settle()
		d.click("收起")
		d.has(more)
	})
}

func TestGitFileMenu(t *testing.T) {
	d := newGitDemo(t)
	d.changes(4)
	d.show()
	d.menu(gitDemoIdeas)
	d.press("复制路径")
	if got := d.tt.Clipboard(); got != gitDemoIdeas {
		t.Fatalf("expected the path, got %q", got)
	}
	d.has("已复制路径")
	d.menu(gitDemoIdeas)
	d.press("打开")
	if d.a.doc == nil || d.a.doc.rel != gitDemoIdeas {
		t.Fatalf("expected the document open, got %+v", d.a.doc)
	}
	// A deleted file cannot be opened.
	d.menu(gitDemoOld)
	if err := d.tt.Click("打开"); err == nil {
		d.settle()
		if d.a.doc.rel == gitDemoOld {
			t.Fatal("opened a deleted file")
		}
	}
}

// Discarding never loses what was written: each kind of change asks first,
// and can be taken back at once and later.
func TestGitDiscardKeepsWhatWasWritten(t *testing.T) {
	setUp := func(t *testing.T) *gitDemo {
		d := newGitDemo(t)
		d.a.trashFile = os.Remove
		d.changes(4)
		d.show()
		return d
	}
	discard := func(d *gitDemo, rel, text string) {
		d.t.Helper()
		was := d.exists(rel)
		d.menu(rel)
		d.press("放弃改动…")
		d.has("放弃「"+gitFileName(rel)+"」的改动？", text)
		if _, changed := d.a.gitChange(rel); !changed || d.exists(rel) != was {
			d.t.Fatal("discarded before the answer")
		}
		d.press("放弃改动")
		if _, changed := d.a.gitChange(rel); changed {
			d.t.Fatalf("expected %s without changes", rel)
		}
		d.has("已放弃「" + gitFileName(rel) + "」的改动")
	}

	t.Run("a document never committed", func(t *testing.T) {
		d := setUp(t)
		d.a.open(gitDemoCheck)
		d.settle()
		text := d.read(gitDemoCheck)
		discard(d, gitDemoCheck, "这个文件还没有提交过，放弃后会移到废纸篓，30 天内也可以在「最近删除」里找回。")
		if d.exists(gitDemoCheck) {
			t.Fatal("expected the new document gone")
		}
		if d.a.doc != nil && d.a.doc.rel == gitDemoCheck {
			t.Fatal("expected the document closed")
		}
		d.press("撤销")
		if got := d.read(gitDemoCheck); got != text {
			t.Fatalf("expected the document back, got %q", got)
		}

		// Without 撤销 it is among the deleted ones.
		discard(d, gitDemoCheck, "放弃后会移到废纸篓")
		items := d.deleted()
		if len(items) != 1 || items[0].Path != gitDemoCheck {
			t.Fatalf("expected it in 最近删除, got %+v", items)
		}
		if at, err := d.a.restoreTrashItem(d.a.state.ActiveSpace(), items[0]); err != nil || at != gitDemoCheck {
			t.Fatalf("restore: %q %v", at, err)
		}
		if got := d.read(gitDemoCheck); got != text {
			t.Fatalf("expected the document back from 最近删除, got %q", got)
		}
	})

	t.Run("a changed document", func(t *testing.T) {
		d := setUp(t)
		text := d.read(gitDemoMinutes)
		discard(d, gitDemoMinutes, "文档会变回上次提交的样子。现在的内容会放进「最近删除」，30 天内可以找回。")
		if got := d.read(gitDemoMinutes); got != gitDemoMinutesV1 {
			t.Fatalf("expected the committed text, got %q", got)
		}
		if !strings.Contains(d.a.doc.text(), "两轮回归测试") {
			t.Fatalf("expected the open document to follow, got %q", d.a.doc.text())
		}
		items := d.deleted()
		if len(items) != 1 || items[0].Path != gitDemoMinutes {
			t.Fatalf("expected the changes in 最近删除, got %+v", items)
		}
		d.press("撤销")
		if got := d.read(gitDemoMinutes); got != text {
			t.Fatalf("expected the changes back, got %q", got)
		}
		if !strings.Contains(d.a.doc.text(), "四轮回归测试") {
			t.Fatalf("expected the open document to follow back, got %q", d.a.doc.text())
		}
		if items := d.deleted(); len(items) != 0 {
			t.Fatalf("expected nothing deleted any more, got %+v", items)
		}

		// What was written since is not overwritten.
		discard(d, gitDemoMinutes, "文档会变回上次提交的样子。")
		d.write(gitDemoMinutes, "# 重新写\n")
		d.press("撤销")
		if got := d.read(gitDemoMinutes); got != "# 重新写\n" {
			t.Fatalf("overwrote what was written since, got %q", got)
		}
		if items := d.deleted(); len(items) != 1 {
			t.Fatalf("expected the discarded text kept, got %+v", items)
		}
	})

	// A save or a sync may still come in between.
	t.Run("a document that changes again", func(t *testing.T) {
		d := setUp(t)
		d.a.gitPanel.background = func(work func() func()) {
			d.write(gitDemoMinutes, "# 刚刚写的\n")
			d.a.gitPanel.background = nil
			work()()
		}
		d.a.gitDiscardFile(gitDemoMinutes)
		d.settle()
		if got := d.read(gitDemoMinutes); got != "# 刚刚写的\n" {
			t.Fatalf("overwrote what was written meanwhile, got %q", got)
		}
		d.has("「周会纪要」刚刚又改过，没有放弃它的改动。")
	})

	t.Run("a document whose name has another case now", func(t *testing.T) {
		d := setUp(t)
		if _, err := os.Lstat(filepath.Join(d.root, "WELCOME.md")); err != nil {
			t.Skip("this disk tells them apart")
		}
		d.must(os.Rename(filepath.Join(d.root, "Welcome.md"), filepath.Join(d.root, "welcome.md")))
		d.a.refreshGitPanel()
		d.settle()
		d.menu("Welcome.md")
		d.press("放弃改动…")
		d.press("放弃改动")
		if d.has("「Welcome.md」没有被删除，它现在叫「welcome.md」。"); !d.exists("welcome.md") {
			t.Fatal("the document is gone")
		}
	})

	t.Run("a deleted document", func(t *testing.T) {
		d := setUp(t)
		discard(d, gitDemoOld, "文件会恢复成上次提交的样子。")
		if !d.exists(gitDemoOld) {
			t.Fatal("expected the document back")
		}
		d.press("撤销")
		if d.exists(gitDemoOld) {
			t.Fatal("expected the document deleted again")
		}
	})

	// What is typed after that is not in the file yet.
	for _, rel := range []string{gitDemoOld, gitDemoMinutes} {
		t.Run("writing goes on in "+gitFileName(rel), func(t *testing.T) {
			d := setUp(t)
			d.a.gitDiscardFile(rel)
			if !d.soon("撤销") {
				t.Fatal("it cannot be taken back")
			}
			d.a.open(rel)
			d.a.doc.ed.SetSelection(3, 3)
			d.a.doc.ed.ReplaceText(nil, "接着写")
			d.must(d.tt.Click("撤销"))
			if !d.soon("「" + gitFileName(rel) + "」又改过了，没有撤销。") {
				t.Errorf("nothing is said: %q", d.tt.Texts())
			}
			d.settle()
			if d.a.doc.rel != rel || d.a.doc.conflict || !strings.Contains(d.read(rel), "接着写") {
				t.Fatalf("%q shows, conflict %v; the file has %q", d.a.doc.rel, d.a.doc.conflict, d.read(rel))
			}
		})
	}

	// Another program can have Git leave out a file that stays in the folder.
	t.Run("a file that Git leaves out", func(t *testing.T) {
		d := newGitDemo(t)
		text := d.read(gitDemoMinutes)
		repo, err := git.PlainOpen(d.root)
		d.must(err)
		idx, err := repo.Storer.Index()
		d.must(err)
		_, err = idx.Remove(gitDemoMinutes)
		d.must(err)
		d.must(repo.Storer.SetIndex(idx))
		d.write(".gitignore", gitDemoMinutes+"\n")
		d.show()
		d.menu(gitDemoMinutes)
		d.press("放弃改动…")
		d.must(d.tt.Click("放弃改动"))
		if !d.soon("「周会纪要」还在文件夹里，不需要恢复。") {
			t.Errorf("nothing is said: %q", d.tt.Texts())
		}
		if d.settle(); d.read(gitDemoMinutes) != text {
			t.Fatal("the file changed")
		}
	})
	t.Run("a file whose place a folder took", func(t *testing.T) {
		d := newGitDemo(t)
		full := filepath.Join(d.root, filepath.FromSlash(gitDemoMinutes))
		text := d.read(gitDemoMinutes)
		d.must(os.Remove(full))
		d.write(gitDemoMinutes+"/一.md", "# 一\n")
		d.show()
		d.a.gitDiscardFile(gitDemoMinutes)
		if !d.soon("放弃「周会纪要」的改动失败。「" + gitDemoMinutes + "」在这里是文件夹，在那个版本里是文件。") {
			t.Errorf("told %q", d.tt.Texts())
		}
		d.must(os.Remove(filepath.Join(full, "一.md")))
		d.a.refreshGitState(true)
		d.a.gitDiscardFile(gitDemoMinutes)
		if d.settle(); d.read(gitDemoMinutes) != text {
			t.Fatal("it did not come back")
		}
	})

	t.Run("no", func(t *testing.T) {
		d := setUp(t)
		text := d.read(gitDemoMinutes)
		d.menu(gitDemoMinutes)
		d.press("放弃改动…")
		d.press("取消")
		if got := d.read(gitDemoMinutes); got != text || len(d.a.gitPanel.snap.Changes) != 4 {
			t.Fatal("discarded without a yes")
		}
	})
}

func TestGitHistoryShowsAVersion(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.show()
		d.click("更新灰度范围")
		hash := d.at("更新灰度范围")
		d.has("确认过：先开放 10%，两天没有严重问题再放大。", "周远 · 提交编号", hash[:7], "Q4 产品路线图", "周会纪要")
		d.click("复制提交编号")
		if got := d.tt.Clipboard(); got != hash {
			t.Fatalf("expected the whole hash, got %q", got)
		}
		// Only one version is open at a time.
		d.tt.Scroll(d.spot("更新灰度范围"), 0, 400)
		d.settle()
		d.click("补充风险和签名进度")
		d.has("林夏 · 提交编号", d.at("补充风险和签名进度")[:7])
		d.lacks("确认过：先开放 10%，两天没有严重问题再放大。")
		d.click("补充风险和签名进度")
		d.lacks(d.at("补充风险和签名进度")[:7])
	})
}

// The top of the list fades over what is hidden above it, and no further.
func TestGitVersionsFadeWhereTheyGoOn(t *testing.T) {
	d := newGitDemo(t)
	d.tt.Resize(1360, 460)
	d.show()
	list := d.a.gitPanel.commits
	// line is how much the line between the versions stands out, y below the
	// top of the list.
	line := func(y float32) int {
		b, img, most := list.view.LayoutBounds(), d.tt.Image(), 0
		at := func(x float32) color.RGBA { return img.RGBAAt(int(b.X+x), int(b.Y+y)) }
		for x := range 40 {
			p, paper := at(float32(x)), at(0)
			most = max(most, max(int(p.R), int(paper.R))-min(int(p.R), int(paper.R)))
		}
		return most
	}
	to := func(y float32) {
		t.Helper()
		list.scroll.ScrollTo(0, y)
		d.settle()
		if list.scroll.Y() != y {
			t.Fatalf("scrolled to %v, not %v", list.scroll.Y(), y)
		}
	}
	for _, dark := range []bool{false, true} { // which makes the list anew, at its end
		to(list.scroll.MaxY())
		d.tt.SetDark(dark)
		d.settle()
		if top, below := line(1), line(27); top*3 > below {
			t.Errorf("dark %v: the line at the top is %d, further down %d", dark, top, below)
		}
		to(5)
		if first, below := line(12), line(27); first != below {
			t.Errorf("dark %v: with little hidden the first version is %d, the line below it %d", dark, first, below)
		}
	}
}

func TestGitActivity(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.changes(1)
		d.show()
		d.click("提交")
		settleGit(d.tt)
		d.click("推送")
		settleGit(d.tt)
		d.click("动态")
		d.has("10 月 8 日", "昨天", "今天", "已推送", "条动态")
		d.has("推送 3 个提交到")
		d.lacks("个版本 ·")
		d.click("检查点")
		d.has("10 个版本 · 2 个分支")
		d.lacks("条动态")
	})
}

// A clock set back can give two things the same time. They stay two rows, and
// the lines between them end.
func TestGitActivityAtTheSameTime(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	d.click("动态")
	rows := len(d.a.gitPanel.events.order)
	for _, name := range []string{"checkpoint-3", "checkpoint-4"} {
		d.must(spacegit.LogActivity(d.root, spacegit.Activity{
			Kind: spacegit.ActivityCreate, Author: "林夏", Branch: name, From: "main",
			Head: d.a.gitPanel.snap.HeadHash, When: d.now,
		}))
	}
	d.press("版本控制的更多操作")
	d.press("重新读取")
	settleGit(d.tt)
	list := d.a.gitPanel.events
	if n := len(list.order); n != rows+2 {
		t.Fatalf("expected two more rows than %d, got %d", rows, n)
	}
	for i, k := range list.order {
		if slices.Contains(list.order[:i], k) {
			t.Fatalf("two rows are called %s", k)
		}
	}
	d.has("checkpoint-3", "checkpoint-4")
}

func TestGitGoBackAndForth(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	head := d.a.gitPanel.snap.HeadHash
	d.tt.MoveTo(d.spot("更新灰度范围"))
	d.settle()
	d.click("回到这个版本")
	settleGit(d.tt)
	p := &d.a.gitPanel
	if p.snap.Branch != "checkpoint-3" || p.snap.HeadHash != d.at("更新灰度范围") {
		t.Fatalf("expected a branch at the old version, got %+v", p.snap)
	}
	if got := d.read(gitDemoRoadmap); strings.Contains(got, "10 月 18 日上线桌面版") {
		t.Fatal("expected the old text on disk")
	}
	d.has("已回到昨天 15:12 的版本", "main 后面的 2 个提交还在", "从这里继续", "main")

	// Going forth again leaves no trace: nobody made the branch.
	d.press("切回 main")
	if p.snap.Branch != "main" || p.snap.HeadHash != head {
		t.Fatalf("expected main again, got %+v", p.snap)
	}
	if slices.ContainsFunc(p.snap.Branches, func(b spacegit.BranchInfo) bool { return b.Name == "checkpoint-3" }) {
		t.Fatal("expected the unused branch gone")
	}
	if got := d.read(gitDemoRoadmap); !strings.Contains(got, "10 月 18 日上线桌面版") {
		t.Fatal("expected the newest text on disk")
	}
}

// The keyboard goes back to a version as the pointer does, also after a click
// in the list.
func TestGitGoBackByKeyboard(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	d.click("补充风险和签名进度")
	d.click("补充风险和签名进度")
	d.tt.MoveTo(d.paper().Center())
	d.settle()
	d.lacks("回到这个版本")
	d.tt.Key(0, ui.KeyUp)
	d.settle()
	d.has("回到这个版本")
	d.tt.Key(0, ui.KeyTab)
	d.tt.Key(0, ui.KeyEnter)
	settleGit(d.tt)
	if p := &d.a.gitPanel; p.snap.Branch != "checkpoint-3" || p.snap.HeadHash != d.at("更新灰度范围") {
		t.Fatalf("expected a branch at the old version, got %+v", p.snap)
	}
}

func TestGitGoBackKeepsABranchWithCommits(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	d.a.gitRewind(d.at("更新灰度范围"), ui.Element{})
	settleGit(d.tt)
	d.add(gitDemoIdeas, "从旧版本继续写。\n")
	d.a.refreshGitPanel()
	d.settle()
	d.click("提交")
	settleGit(d.tt)
	d.a.gitSwitchBranch("main")
	settleGit(d.tt)
	if !slices.ContainsFunc(d.a.gitPanel.snap.Branches, func(b spacegit.BranchInfo) bool { return b.Name == "checkpoint-3" }) {
		t.Fatal("lost the branch with the commit made after going back")
	}
	d.has("checkpoint-3")
}

func TestGitSwitchBranchAsksToCommit(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.changes(2)
		mine := d.read(gitDemoMinutes)
		d.show()
		d.click("当前分支：main")
		d.press("checkpoint-2")
		d.has("先提交现在的 2 个改动？", "切换分支会更新文件夹里的文档，要先把现在的内容提交下来。")
		if d.a.gitPanel.snap.Branch != "main" || d.read(gitDemoMinutes) != mine {
			t.Fatal("switched before the answer")
		}
		d.press("提交并切换")
		settleGit(d.tt)
		if got := d.a.gitPanel.snap.Branch; got != "checkpoint-2" {
			t.Fatalf("expected checkpoint-2, got %q", got)
		}
		if got := d.read(gitDemoMinutes); !strings.Contains(got, "短一点的开头") {
			t.Fatalf("expected the other branch's text, got %q", got)
		}
		d.a.gitSwitchBranch("main")
		settleGit(d.tt)
		if got := d.read(gitDemoMinutes); got != mine {
			t.Fatalf("lost what was committed on the way, got %q", got)
		}
	})
}

func TestGitNewBranch(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.changes(2)
		mine := d.read(gitDemoMinutes)
		d.show()
		d.click("当前分支：main")
		d.press("新建分支…")
		d.has("从当前版本新开一个分支")
		if !d.tt.Focused("分支名") {
			t.Fatal("expected the caret in the name")
		}

		// A name that exists or that Git refuses makes nothing.
		for _, name := range []string{"checkpoint-2", "不行~"} {
			d.a.gitPanel.branchName = ""
			d.a.modelChanged()
			d.tt.Frame()
			d.must(d.tt.Focus("分支名"))
			d.tt.Type(name)
			d.tt.Key(0, ui.KeyEnter)
			settleGit(d.tt)
			if d.a.gitPanel.snap.Branch != "main" || !d.a.gitPanel.branchOpen {
				t.Fatalf("made a branch %q", name)
			}
		}
		d.tt.Key(0, ui.KeyEscape)
		d.settle()
		if d.a.gitPanel.branchOpen {
			t.Fatal("expected Escape to close the card")
		}

		// The changes go along.
		d.click("版本控制的更多操作")
		d.press("新建分支…")
		d.tt.Type("灰度 方案")
		d.tt.Key(0, ui.KeyEnter)
		settleGit(d.tt)
		if got := d.a.gitPanel.snap; got.Branch != "灰度-方案" || len(got.Changes) != 2 || d.read(gitDemoMinutes) != mine {
			t.Fatalf("expected the new branch with the changes, got %+v", got)
		}
		d.lacks("从当前版本新开一个分支")
	})
}

// TestGitLongNames checks that a name with too little room shows whole under
// the pointer.
func TestGitLongNames(t *testing.T) {
	d := newGitDemo(t)
	const name = "feature/把会议纪要整理成待办清单并提醒负责人"
	d.must(spacegit.CreateBranch(d.root, name))
	d.show()
	shown := func() int { return strings.Count(strings.Join(d.tt.Texts(), "\n"), name) }
	before, at := shown(), d.spot("当前分支："+name)
	d.tt.MoveTo(ui.Point{X: at.X - 20, Y: at.Y})
	d.tt.Advance(time.Second)
	if after := shown(); after != before+1 {
		t.Fatalf("the name shows %d times, %d before", after, before)
	}
}

func TestGitSideBranchFolds(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.show()
		d.lacks("试一种更短的开头", "把决定放到最前面")
		fold := "checkpoint-2，2 个提交"
		at := d.spot(fold)
		d.click(fold)
		d.has("试一种更短的开头", "把决定放到最前面")
		if now := d.spot(fold); now.Y != at.Y {
			t.Fatalf("the row clicked moved from %v to %v", at.Y, now.Y)
		}
		d.click(fold)
		d.lacks("试一种更短的开头", "把决定放到最前面")
	})
}

func TestGitOlderVersions(t *testing.T) {
	d := newGitDemo(t)
	for i := range 58 {
		d.write("流水.md", strings.Repeat("一行\n", i+1))
		d.commit(fmt.Sprintf("第 %d 次", i+1), "", "林夏", time.Date(2026, 10, 15, 8, i, 0, 0, time.Local))
	}
	d.show()
	older := "更早的 7 个版本"
	d.has("67 个版本 · 2 个分支", older)
	d.lacks("初始提交")
	d.tt.Scroll(d.spot("第 58 次"), 0, -4000)
	d.settle()
	first := ""
	for _, title := range []string{"更新灰度范围", "补充风险和签名进度", "整理上线安排"} {
		if d.tt.HasText(title) {
			first = title
			break
		}
	}
	at := d.spot(first)
	d.click(older)
	d.has("初始提交", "新建 Q4 产品路线图")
	d.lacks(older)
	if now := d.spot(first); math.Abs(float64(now.Y-at.Y)) > 40 {
		t.Fatalf("%s moved from %v to %v", first, at.Y, now.Y)
	}
}

func TestGitDeleteBranchSaysWhatIsLost(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.must(spacegit.CreateBranch(d.root, "同一个版本"))
		_, err := spacegit.SwitchBranch(d.root, "main")
		d.must(err)
		d.show()
		ask := func(name, text string) {
			t.Helper()
			d.click("当前分支：main")
			d.press("删除分支")
			d.press(name)
			d.has("删除分支 "+name+"？", text)
			if len(d.a.gitPanel.snap.Branches) != 3 {
				t.Fatal("deleted before the answer")
			}
		}
		ask("checkpoint-2", "有 2 个提交只在这个分支上，删除以后就找不回来了。")
		d.press("取消")
		if len(d.a.gitPanel.snap.Branches) != 3 {
			t.Fatal("deleted without a yes")
		}
		ask("同一个版本", "这个分支上的提交在别的分支上也有，删除以后不会丢内容。")
		d.press("删除")
		if got := d.a.gitPanel.snap; len(got.Branches) != 2 || got.Branch != "main" {
			t.Fatalf("expected the branch gone, got %+v", got.Branches)
		}
		d.has("已删除分支 同一个版本")
	})
}

func TestGitPush(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.show()
		var work func() func()
		d.a.gitPanel.background = func(w func() func()) { work = w }
		d.must(d.tt.Click("推送"))
		d.tt.Frame()
		d.has("正在推送 2 个提交…", "正在推送…", "取消")
		if got := d.a.gitBadge(); got.kind != gitBadgeBusy {
			t.Fatalf("expected the toolbar to tell, got %+v", got)
		}
		// Once everything is at the remote there is nothing to cancel. It still
		// tells what it did for as long as that takes to read.
		d.a.gitPanel.background = nil
		work()()
		d.tt.Frame()
		d.has("正在推送 2 个提交…")
		d.lacks("取消")
		settleGit(d.tt)
		if got := d.remoteHead("main"); got != d.a.gitPanel.snap.HeadHash {
			t.Fatalf("expected everything pushed, the remote is at %q", got)
		}
		d.has("和远端一致")
		if n := d.a.gitPanel.commits.ups(); n != 0 {
			t.Fatalf("expected no arrows left, got %d", n)
		}
	})
}

func TestGitPushCanBeCanceled(t *testing.T) {
	d := newGitDemo(t)
	before := d.remoteHead("main")
	d.show()
	var works []func() func()
	d.a.gitPanel.background = func(w func() func()) { works = append(works, w) }
	d.must(d.tt.Click("推送"))
	d.settle()
	d.has("正在推送 2 个提交…")
	d.press("取消")
	d.a.gitPanel.background = nil
	for _, work := range works {
		work()()
	}
	settleGit(d.tt)
	if got := d.remoteHead("main"); got != before {
		t.Fatal("pushed after it was canceled")
	}
	d.lacks("推送失败", "正在推送")
	d.has("2 个提交还没推送")
	d.click("动态")
	d.has("已取消")
}

func TestGitPushFailureTellsWhyAndRetries(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.must(spacegit.SetRemote(d.root, "origin", filepath.Join(t.TempDir(), "missing")))
		d.show()
		d.a.gitPush()
		settleGit(d.tt)
		d.has("推送失败", "提交还在本机，没有丢", "没有找到这个仓库，请检查地址有没有写错。", "打开远端设置", "重试")
		if got := d.a.gitBadge(); got.kind != gitBadgeFailed || !strings.Contains(d.a.gitToolbarTooltip(), "推送失败") {
			t.Fatalf("expected the toolbar to tell, got %+v %q", got, d.a.gitToolbarTooltip())
		}
		// The settings can be reached with the keyboard too.
		d.must(d.tt.Focus("重试"))
		d.tt.Key(0, ui.KeyTab)
		if !d.tt.Focused("打开远端设置") {
			t.Fatal("expected the link to take the focus")
		}
		d.tt.Key(0, ui.KeyEnter)
		d.settle()
		if !d.a.gitPanel.remote.open {
			t.Fatal("expected the remote's settings")
		}
		d.a.closeGitRemoteModal()
		d.must(spacegit.SetRemote(d.root, "origin", d.bare))
		d.settle()
		d.press("重试")
		if got := d.remoteHead("main"); got != d.a.gitPanel.snap.HeadHash {
			t.Fatalf("expected it pushed now, the remote is at %q", got)
		}
		d.lacks("推送失败")
	})
}

// To push again fails again when the remote has more. What helps is to pull.
func TestGitPushRefusedOffersToPull(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.push()
		d.theirs()
		d.write(gitDemoMinutes, d.read(gitDemoMinutes)+"\n补充：下周再看。\n")
		d.commit("记下补充", "", "林夏", d.now)
		d.must(spacegit.SetRemote(d.root, "origin", d.bare))
		d.show()
		d.a.gitPush()
		settleGit(d.tt)
		d.has("推送失败", "提交还在本机，没有丢", "远端有这台电脑还没有的提交，先拉取，再推送。", "拉取")
		d.lacks("重试", "打开远端设置")
		d.press("拉取")
		settleGit(d.tt)
		d.lacks("推送失败")
		if at := d.a.gitPanel.timeline; at.Behind != 0 {
			t.Fatalf("expected the remote's commits, it still has %d more", at.Behind)
		}
	})
}

func TestGitPullBringsNewVersions(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.push()
		d.theirs()
		d.show()
		d.must(d.tt.Click("拉取"))
		d.tt.Frame()
		d.has("正在拉取远端的提交…")
		settleGit(d.tt)
		settleGit(d.tt)
		if got := d.a.gitPanel.snap.HeadHash; got != d.remoteHead("main") {
			t.Fatalf("expected the remote's version, got %q", got)
		}
		d.has("写下灰度期间怎么回退", "补充两条想法", "调整灰度时间", "已拉取 3 个新提交", "来自 周远", "和远端一致")
		if !strings.Contains(d.a.doc.text(), "只开放给报名的内测用户") {
			t.Fatalf("expected the open document to follow, got %q", d.a.doc.text())
		}
		d.press("拉取")
		d.has("远端没有新提交")
	})
}

// The menu pushes with nothing to push too: a push that ends without a word
// looks as if it was never taken.
func TestGitPushWithNothingToPush(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.push()
		d.show()
		d.a.gitStartPush(false)
		settleGit(d.tt)
		settleGit(d.tt)
		d.has("没有要推送的提交", "和远端一致")
	})
}

func TestGitPullAsksToCommitAndMerges(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.someone("Welcome.md", "灰度期间怎么回退。\n", "写下灰度期间怎么回退")
		d.write(gitDemoCheck, "# 发布清单\n")
		d.show()
		d.a.gitPull()
		d.settle()
		d.has("先提交现在的 1 个改动？", "拉取会更新文件夹里的文档，要先把现在的内容提交下来。")
		if d.remoteHead("main") == d.a.gitPanel.snap.HeadHash || len(d.a.gitPanel.snap.Changes) != 1 {
			t.Fatal("pulled before the answer")
		}
		d.press("提交并拉取")
		settleGit(d.tt)
		snap := d.a.gitPanel.snap
		if n := d.a.gitPanel.node(snap.HeadHash); n == nil || !n.IsMerge || len(snap.Changes) != 0 || snap.PendingMerge != nil {
			t.Fatalf("expected a merge, got %+v %+v", n, snap)
		}
		if !d.exists(gitDemoCheck) || !strings.Contains(d.read("Welcome.md"), "灰度期间怎么回退") {
			t.Fatal("expected both sides' files")
		}
		d.has("合并完成，已经自动提交", "来自 周远 的 1 个提交")
	})
}

func TestGitWithoutRemote(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.must(spacegit.SetRemote(d.root, "origin", ""))
		d.show()
		d.has("还没有设置远端", "提交只保存在本机")
		d.press("设置…")
		if !d.a.gitPanel.remote.open {
			t.Fatal("expected the remote's settings")
		}
		d.press("取消")
		if d.a.gitPanel.remote.open {
			t.Fatal("expected the settings closed")
		}
		d.click("版本控制的更多操作")
		d.press("推送")
		if !d.a.gitPanel.remote.open {
			t.Fatal("expected pushing to ask for a remote")
		}
	})
}

func TestGitRemoteSettings(t *testing.T) {
	d := newGitDemo(t)
	d.must(spacegit.SetRemote(d.root, "origin", ""))
	d.show()
	d.a.openGitRemoteModal()
	d.settle()

	// Testing says how it went and saves nothing.
	d.fill("地址", filepath.Join(t.TempDir(), "missing"))
	d.press("测试连接")
	d.has("没有找到这个仓库，请检查地址有没有写错。")
	d.a.gitPanel.remote.url = d.bare
	d.a.modelChanged()
	d.settle()
	d.press("测试连接")
	d.lacks("没有找到这个仓库，请检查地址有没有写错。")
	d.has("连接成功")
	if snap, err := spacegit.Status(d.root); err != nil || snap.RemoteURL != "" {
		t.Fatalf("testing saved the remote: %q %v", snap.RemoteURL, err)
	}

	// Only what the way of signing in needs is asked for.
	d.press("访问令牌")
	d.has("用户名")
	d.press("SSH 密钥")
	d.has("私钥文件", "私钥密码")
	d.lacks("用户名")
	d.press("访问令牌")
	d.fill("访问令牌", "secret-token")
	d.a.gitPanel.remote.authorName, d.a.gitPanel.remote.authorEmail = "林夏夏", "xia@example.com"
	d.a.modelChanged()
	d.press("保存")
	if d.a.gitPanel.remote.open || d.a.gitPanel.snap.RemoteURL != d.bare {
		t.Fatalf("expected the remote saved, got %+v", d.a.gitPanel.snap)
	}
	if name, mail := spacegit.Author(d.root); name != "林夏夏" || mail != "xia@example.com" {
		t.Fatalf("expected the author saved, got %q %q", name, mail)
	}
	if cfg := d.a.loadGitRemoteConfig(d.a.state.ActiveSpace()); cfg.Token != "secret-token" || cfg.AuthType != spacegit.AuthHTTPSToken {
		t.Fatalf("expected the token kept, got %+v", cfg.AuthType)
	}
	// The secret is in its own file and nowhere else.
	conf := filepath.Dir(d.a.bin.Dir)
	d.must(filepath.WalkDir(conf, func(p string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() || strings.Contains(filepath.ToSlash(p), "/credentials/") {
			return err
		}
		if b, _ := os.ReadFile(p); strings.Contains(string(b), "secret-token") {
			t.Errorf("the token is in %s", p)
		}
		return nil
	}))
	if b, _ := os.ReadFile(filepath.Join(d.root, ".git", "config")); strings.Contains(string(b), "secret-token") {
		t.Error("the token is in the repository")
	}
}

func TestGitAbandonedMergeKeepsDecisions(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		d.conflict()
		d.has("需要你决定", "两边都改过 · 1 处冲突", "两边都换过这张图", "已自动合并", "等你决定", "放弃合并")
		if got := d.a.gitBadge(); got != (gitBadge{gitBadgeConflicts, 2}) {
			t.Fatalf("expected the toolbar to count, got %+v", got)
		}
		d.a.gitResolve(gitDemoMinutes)
		d.tt.Frame()
		m := d.a.openMerge(d.a.doc)
		m.chooseRest(1)
		settleMerge(d.tt)
		m.finish()
		d.settle()
		if !strings.Contains(d.read(gitDemoMinutes), "只开放给报名的内测用户") || d.a.gitPanelConflictCount() != 1 {
			t.Fatal("expected one file decided")
		}
		d.press("放弃合并")
		if d.a.gitPanel.snap.PendingMerge != nil || d.read(gitDemoMinutes) != gitDemoMinutesV1 {
			t.Fatalf("expected the files from before, got %q", d.read(gitDemoMinutes))
		}
		d.has("已放弃合并", "1 篇在「最近删除」里")
		if items := d.deleted(); len(items) != 1 || items[0].Path != gitDemoMinutes {
			t.Fatalf("expected the decision kept, got %+v", items)
		}
	})
}

// A merge can be all decided before the panel hears of it, and leave the files
// as they were. It still comes first, and the panel says how it goes on.
func TestGitDecidedMergeComesFirst(t *testing.T) {
	for name, change := range map[string]func(d *gitDemo){
		"switch": func(d *gitDemo) { d.a.gitSwitchBranch("checkpoint-2") },
		"rewind": func(d *gitDemo) { d.a.gitRewind(d.at("新建 Q4 产品路线图"), ui.Element{}) },
		"pull":   func(d *gitDemo) { d.a.gitPull() },
	} {
		t.Run(name, func(t *testing.T) {
			d := newGitDemo(t)
			d.mine()
			d.theirs()
			d.show()
			res, err := spacegit.Pull(t.Context(), d.root, spacegit.RemoteConfig{Name: "origin"})
			d.must(err)
			for _, c := range res.Conflicts {
				_, err := spacegit.ResolveBinaryConflict(d.root, c.Path, false, nil)
				d.must(err)
			}
			snap, err := spacegit.Status(d.root)
			d.must(err)
			if len(res.Conflicts) != 2 || snap.PendingMerge == nil || len(snap.PendingMerge.Conflicts) != 0 || d.a.gitPanel.snap.PendingMerge != nil {
				t.Fatalf("setup: %+v", snap.PendingMerge)
			}
			change(d)
			settleGit(d.tt)
			now := d.a.gitPanel.snap
			if now.PendingMerge == nil || now.Branch != "main" || now.HeadHash != snap.HeadHash {
				t.Fatalf("the merge is gone: %+v", now)
			}
			d.lacks("先提交现在的")
			d.has("冲突都解决了", "提交以后合并就完成了")
		})
	}
}

// The side of this device is what the picture is by now, not what the last
// commit has, and the other side does not replace it without a copy.
func TestGitWholeFileChoiceKeepsLaterEdits(t *testing.T) {
	const later = "\x89PNG\r\n\x1a\n\x00mine, then more"
	for _, remote := range []bool{false, true} {
		d := newGitDemo(t)
		d.conflict()
		d.write(gitDemoPicture, later)
		d.a.gitResolve(gitDemoPicture)
		settleMerge(d.tt)
		if !remote {
			d.press("采用本机")
		} else {
			d.press("采用远端")
			d.has("「首页截图.png」后来改过的内容在「最近删除」里。")
		}
		if got := d.a.gitPanelConflictCount(); got != 1 {
			t.Fatalf("remote %v: %d conflicts left", remote, got)
		}
		items := d.deleted()
		if !remote {
			if got := d.read(gitDemoPicture); got != later || len(items) != 0 {
				t.Fatalf("the picture is %q, deleted %+v", got, items)
			}
			continue
		}
		if got := d.read(gitDemoPicture); got == later || len(items) != 1 || items[0].Path != gitDemoPicture {
			t.Fatalf("the picture is %q, deleted %+v", got, items)
		}
	}
}

func TestGitPullStopsAtAnIgnoredFile(t *testing.T) {
	d := newGitDemo(t)
	d.push()
	d.someone("Private/plan.md", "theirs\n", "Plan")
	d.write("Private/.gitignore", "*\n")
	d.write("Private/plan.md", "mine\n")
	d.show()
	d.press("拉取")
	settleGit(d.tt)
	d.has("文件夹里已经有「Private/plan.md」，而且它不在任何提交里。请先给它改名或移走，免得被覆盖。")
	if got := d.read("Private/plan.md"); got != "mine\n" {
		t.Fatalf("the ignored document is %q", got)
	}
}

func TestGitMoreMenuAndCommands(t *testing.T) {
	d := newGitDemo(t)
	d.theirs()
	d.must(spacegit.Fetch(context.Background(), d.root, spacegit.RemoteConfig{Name: "origin"}))
	d.show()
	d.has("远端有 3 个新提交", "先拉取，再推送本机的 2 个")
	d.click("版本控制的更多操作")
	d.has("拉取", "推送", "新建分支…", "远端设置…", "重新读取", "3 个提交", "2 个提交")
	d.add(gitDemoIdeas, "再读一次。\n")
	d.must(d.tt.Click("重新读取"))
	d.tt.Frame()
	d.has("正在读取…")
	settleGit(d.tt)
	if n := len(d.a.gitPanel.snap.Changes); n != 1 {
		t.Fatalf("expected the change found, got %d", n)
	}

	names := func() (all []string) {
		d.a.openPalette()
		d.tt.Frame()
		d.tt.Type("git")
		d.settle()
		all = d.tt.Texts()
		d.tt.Key(0, ui.KeyEscape)
		d.settle()
		return all
	}
	for _, want := range []string{"Git：收起版本控制", "Git：提交改动…", "Git：拉取", "Git：推送"} {
		if all := names(); !slices.Contains(all, want) {
			t.Fatalf("expected the command %q, got %v", want, all)
		}
	}

	// The command to commit puts the caret into the message.
	d.a.closeGitPanel()
	d.settle()
	d.a.openPalette()
	d.tt.Frame()
	d.tt.Type("Git：提交改动")
	d.settle()
	d.tt.Key(0, ui.KeyEnter)
	settleGit(d.tt)
	if !d.a.gitPanel.open || !d.tt.Focused("提交说明") {
		t.Fatal("expected the panel open with the caret in the message")
	}

	// A space without Git offers to enable it.
	other := t.TempDir()
	writeGitTestDoc(t, other, "b.md", "# B\n")
	d.a.switchSpace(d.a.state.Add("别的空间", other).ID)
	settleGit(d.tt)
	if all := names(); !slices.Contains(all, "Git：在这个空间开启 Git") || slices.Contains(all, "Git：推送") {
		t.Fatalf("expected the command to enable Git, got %v", all)
	}
}

// What has the color of the space follows it to another one.
func TestGitPanelTakesTheColorOfTheSpace(t *testing.T) {
	d := newGitDemo(t)
	d.changes(1)
	work := d.a.state.ActiveSpace()
	books := d.a.state.Add("读书笔记", t.TempDir())
	theme := space.NewTheme(0)
	theme.Colors = []string{"#E0A86B"}
	books.SetTheme(theme)
	d.show()
	shade := func(button string) color.RGBA {
		t.Helper()
		n, ok := d.tt.AccessNamed(button)
		if !ok {
			t.Fatalf("no button %q", button)
		}
		return d.tt.Image().RGBAAt(int(n.Bounds.X+5), int(n.Bounds.Y+n.Bounds.H/2))
	}
	var last color.RGBA
	for _, to := range []struct {
		sp     *space.Space
		button string
	}{{books, "开启 Git"}, {work, "提交"}} {
		d.a.switchSpace(to.sp.ID)
		d.settle()
		came := shade(to.button)
		d.a.closeGitPanel()
		d.settle()
		d.a.openGitPanel()
		d.settle()
		if opened := shade(to.button); came != opened || came == last {
			t.Errorf("%s: %q is %v, but %v once the panel opens there; it was %v in the other space", to.sp.Name, to.button, came, opened, last)
		}
		last = came
	}
}

// What has the color of the space follows it while its theme is edited, too.
func TestGitPanelTakesTheColorOfAnEditedTheme(t *testing.T) {
	for _, tc := range []struct {
		button string
		open   func(d *gitDemo)
	}{
		{"提交", func(d *gitDemo) {}},
		{"创建并切换", func(d *gitDemo) { d.a.openBranchCard() }},
		{"提交并拉取", func(d *gitDemo) { d.a.gitPull() }},
	} {
		t.Run(tc.button, func(t *testing.T) {
			shade := func(before bool) color.RGBA {
				d := newGitDemo(t)
				d.changes(3)
				d.named()
				theme := space.NewTheme(0)
				theme.Colors = []string{"#E0A86B"}
				if before {
					d.a.state.ActiveSpace().SetTheme(theme)
				}
				d.show()
				tc.open(d)
				d.settle()
				d.a.state.ActiveSpace().SetTheme(theme)
				d.a.modelChanged()
				d.settle()
				n, ok := d.tt.AccessNamed(tc.button)
				if !ok {
					t.Fatalf("no button %q", tc.button)
				}
				return d.tt.Image().RGBAAt(int(n.Bounds.X+5), int(n.Bounds.Y+n.Bounds.H/2))
			}
			if got, want := shade(false), shade(true); got != want {
				t.Errorf("%q is %v in the new theme, but %v once opened there", tc.button, got, want)
			}
		})
	}
}

func TestGitToolbarButton(t *testing.T) {
	d := newGitDemo(t)
	tells := func(kind uint8, count int, tip string) {
		t.Helper()
		if got := d.a.gitBadge(); got != (gitBadge{kind, count}) {
			t.Fatalf("expected badge %v with %d, got %+v", kind, count, got)
		}
		if got := d.a.gitToolbarTooltip(); !strings.HasPrefix(got, "版本控制"+tip) {
			t.Fatalf("expected %q, got %q", tip, got)
		}
	}
	d.a.refreshGitPanel()
	d.settle()
	tells(gitBadgeNone, 0, "")
	d.changes(4)
	d.a.refreshGitPanel()
	d.settle()
	tells(gitBadgeChanges, 4, " · 4 个文件有改动")
	n, ok := d.tt.AccessNamed("版本控制")
	if !ok || n.Role != ui.RoleButton && n.Role != ui.RoleToggleButton {
		t.Fatalf("expected the toolbar's button, got %+v", n)
	}
	d.press("版本控制")
	if !d.a.gitPanel.open {
		t.Fatal("expected the button to open the panel")
	}
	d.must(d.tt.Click("版本控制"))
	d.settle()
	if d.a.gitPanel.open {
		t.Fatal("expected the button to close the panel")
	}

	// It tells what goes on while the panel is closed.
	var works []func() func()
	d.a.gitPanel.background = func(w func() func()) { works = append(works, w) }
	d.a.gitPush()
	d.tt.Frame()
	tells(gitBadgeBusy, 0, " · 正在推送或拉取")
	d.a.gitPanel.background = nil
	for _, work := range works {
		work()()
	}
	settleGit(d.tt)
	tells(gitBadgeChanges, 4, " · 4 个文件有改动")

	d.must(spacegit.SetRemote(d.root, "origin", filepath.Join(t.TempDir(), "missing")))
	d.a.gitPush()
	settleGit(d.tt)
	settleGit(d.tt)
	tells(gitBadgeFailed, 0, " · 推送失败")

	c := newGitDemo(t)
	c.conflict()
	c.a.refreshGitPanel()
	c.settle()
	d = c
	tells(gitBadgeConflicts, 2, " · 2 个文件有冲突")
}

// The panel is made anew in other colors when the desktop turns dark. Who is
// typing in it goes on where they were, and who types elsewhere does too.
// A panel that is made anew in other colors shows what the one before it did,
// at the same places.
func TestPanelMadeAnewIsTheSame(t *testing.T) {
	shot := func(name string) func(d *gitDemo) {
		i := slices.IndexFunc(gitShots, func(shot gitShot) bool { return shot.name == name })
		return gitShots[i].do
	}
	// down scrolls what the name is in.
	down := func(d *gitDemo, name string, by float32) {
		d.tt.Scroll(d.spot(name), 0, by)
		d.settle()
	}
	for _, tc := range []struct {
		name string
		open func(d *gitDemo)
	}{
		{"all files", func(d *gitDemo) { shot("manyall")(d); down(d, "Ideas", 90) }},
		{"all merged files", func(d *gitDemo) {
			dir := d.t.TempDir()
			_, err := git.PlainClone(dir, false, &git.CloneOptions{URL: d.bare})
			d.must(err)
			for i := range 15 {
				writeGitTestDoc(d.t, dir, fmt.Sprintf("Plans/%02d.md", i), gitLines("计划", 3))
			}
			gitCommitAt(d.t, dir, "写下计划", "", "周远", d.now)
			_, err = spacegit.Push(context.Background(), dir, spacegit.RemoteConfig{Name: "origin"})
			d.must(err)
			d.conflict()
			down(d, "需要你决定", 2000)
			d.click(gitPlural("还有 %d 个文件", 5))
		}},
		{"all files of a version", func(d *gitDemo) {
			for i := range 20 {
				d.write(fmt.Sprintf("Plans/%02d.md", i), gitLines("计划", 3))
			}
			d.commit("写下计划", "", "林夏", d.now)
			d.show()
			d.click("写下计划")
			d.click(gitPlural("还有 %d 个文件", 8))
			down(d, "写下计划", 90)
		}},
		{"question before a pull", shot("askpull")},
		{"question before going back", shot("askback")},
		{"question about a file", shot("askdrop")},
		{"question about a branch", shot("askdel")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bothPlaces(t, func(t *testing.T, d *gitDemo) {
				tc.open(d)
				d.staysInTheDark()
			})
		})
	}
}

// staysInTheDark turns the desktop dark and fails unless everything stays in
// its place.
func (d *gitDemo) staysInTheDark() {
	d.t.Helper()
	d.tt.MoveTo(ui.Point{X: 600, Y: 30}) // for no tooltip
	d.settle()
	shows := func() map[string]ui.Rect {
		all := map[string]ui.Rect{}
		for _, n := range d.tt.AccessAll() {
			all[fmt.Sprintf("%v %s", n.Role, n.Name)] = n.Bounds
		}
		return all
	}
	was := shows()
	d.tt.SetDark(true)
	d.settle()
	now := shows()
	for name, at := range was {
		if now[name] != at {
			d.t.Errorf("%s went from %v to %v", name, at, now[name])
		}
	}
	if len(now) != len(was) {
		d.t.Errorf("%d things show, before %d", len(now), len(was))
	}
}

func TestTypingGoesOnWhenThePanelIsMadeAnew(t *testing.T) {
	branch := func(d *gitDemo) {
		d.a.openBranchCard()
		d.settle()
	}
	for _, tc := range []struct {
		name string
		open func(d *gitDemo)
		text func(d *gitDemo) string
	}{
		{"message", func(d *gitDemo) { d.fill("提交说明", "") }, func(d *gitDemo) string { return d.a.gitPanel.commitMsg }},
		{"note", func(d *gitDemo) { d.click("添加备注") }, func(d *gitDemo) string { return d.a.gitPanel.commitBody }},
		{"new branch", branch, func(d *gitDemo) string { return d.a.gitPanel.branchName }},
		{"document beside a new branch", func(d *gitDemo) {
			branch(d)
			d.a.doc.ed.Focus()
			d.settle()
		}, func(d *gitDemo) string { return d.a.doc.ed.Doc.Blocks[0].Text() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newGitDemo(t)
			d.tt.Resize(1360, 820)
			d.changes(2)
			d.show()
			tc.open(d)
			d.tt.Type("abcd")
			d.tt.Key(0, ui.KeyLeft)
			d.settle()
			d.tt.SetDark(true)
			d.settle()
			d.tt.Type("X")
			d.settle()
			if got := tc.text(d); !strings.Contains(got, "abcXd") {
				t.Errorf("typed abcd, went back one, turned dark and typed X: %q", got)
			}
		})
	}
}

// The number of files of a version stays apart from its time.
func TestVersionWithManyFiles(t *testing.T) {
	bothPlaces(t, func(t *testing.T, d *gitDemo) {
		for i := range 128 {
			d.write(fmt.Sprintf("Many/%d.md", i), "x\n")
		}
		d.commit("很多文件", "", "林夏", time.Date(2026, 10, 15, 11, 20, 0, 0, time.Local))
		d.show()
		var count, when ui.Rect
		for _, n := range d.tt.AccessAll() {
			switch n.Name {
			case "128":
				count = n.Bounds
			case "今天 11:20":
				when = n.Bounds
			}
		}
		if count.W == 0 || when.W == 0 {
			t.Fatalf("got %v", d.tt.Texts())
		}
		if gap := when.X - count.X - count.W; gap < 6 {
			t.Errorf("%v apart: %+v and %+v", gap, count, when)
		}
	})
}
