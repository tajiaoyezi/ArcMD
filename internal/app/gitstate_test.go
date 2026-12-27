package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/comments"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/Ciao1019/ArcMD/internal/trashbin"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// held keeps what the panel does in the background from running until release.
func (d *gitDemo) held() (release func()) {
	var works []func() func()
	d.a.gitPanel.background = func(w func() func()) { works = append(works, w) }
	return func() {
		d.a.gitPanel.background = nil
		for _, work := range works {
			work()()
		}
		works = nil
		settleGit(d.tt)
	}
}

// another adds a space with a repository of its own and one change in it.
func (d *gitDemo) another(name string) *space.Space {
	d.t.Helper()
	sp := d.a.state.Add(name, d.t.TempDir())
	writeGitTestDoc(d.t, sp.Root, name+" 的文档.md", gitLines(name, 4))
	d.must(spacegit.Init(sp.Root))
	writeGitTestDoc(d.t, sp.Root, name+" 的草稿.md", gitLines("草稿", 3))
	return sp
}

// soon waits up to a second for a text that shows for a while only.
func (d *gitDemo) soon(text string) bool {
	for range 60 {
		if d.tt.HasText(text) {
			return true
		}
		d.tt.Frame()
	}
	return false
}

// visit makes sp the current space as another program does. told are the first
// texts to show there.
func (d *gitDemo) visit(sp *space.Space) (told []string) {
	d.t.Helper()
	d.must(d.a.state.SetActive(sp.ID))
	d.a.modelChanged()
	for range 6 {
		d.tt.Frame()
	}
	told = d.tt.Texts()
	d.settle()
	settleGit(d.tt)
	return told
}

// detach opens a version without its branch, as other Git programs can.
func (d *gitDemo) detach(hash string) {
	d.t.Helper()
	repo, err := git.PlainOpen(d.root)
	d.must(err)
	wt, err := repo.Worktree()
	d.must(err)
	d.must(wt.Checkout(&git.CheckoutOptions{Hash: plumbing.NewHash(hash)}))
}

// offers reports whether something with exactly this name can be used.
func (d *gitDemo) offers(name string) bool {
	n, ok := d.tt.AccessNamed(name)
	return ok && !n.Disabled
}

func (d *gitDemo) titles() []string {
	var titles []string
	for _, k := range d.a.gitPanel.commits.shown {
		titles = append(titles, d.a.gitPanel.commits.rows[k].title)
	}
	return titles
}

// Not only the user goes to another space. Whatever did, the panel shows and
// changes the one that is open.
func TestGitPanelFollowsTheSpace(t *testing.T) {
	d := newGitDemo(t)
	d.changes(3)
	d.show()
	first := d.a.state.ActiveSpace()
	d.a.gitToast("已经做完", "", "撤销", func() {})
	work := d.another("工作")
	d.visit(work)
	d.has("工作 的草稿")
	d.lacks("整理上线安排", "发布清单", "已经做完")
	d.fill("提交说明", "写了草稿")
	d.press("提交")
	if tl, err := spacegit.BuildTimeline(work.Root, 5); err != nil || tl.Nodes[len(tl.Nodes)-1].Title != "写了草稿" {
		t.Fatalf("expected the commit in the space that is open, got %+v %v", tl.Nodes, err)
	}
	if snap, err := spacegit.Status(first.Root); err != nil || len(snap.Changes) != 3 {
		t.Fatalf("expected the changes of the other space left alone, got %+v %v", snap.Changes, err)
	}
	d.a.removeSpace(work.ID)
	d.settle()
	settleGit(d.tt)
	d.has("整理上线安排", "发布清单")
}

// A push or a pull goes on when the user goes to another space. The panel
// shows it again when they come back, where it can be stopped as before.
func TestGitGoesOnInAnotherSpace(t *testing.T) {
	leave := func(t *testing.T, run func(d *gitDemo)) (d *gitDemo, first, work *space.Space, end func()) {
		d = newGitDemo(t)
		d.show()
		first, work = d.a.state.ActiveSpace(), d.another("工作")
		var held func() func()
		d.a.gitPanel.background = func(w func() func()) { held = w }
		run(d)
		d.a.gitPanel.background = nil
		d.visit(work)
		d.has("工作 的草稿")
		d.lacks("正在推送", "正在拉取")
		return d, first, work, func() {
			held()()
			settleGit(d.tt)
		}
	}
	pull := func(d *gitDemo) { d.theirs(); d.a.gitPull() }
	refused := func(d *gitDemo) { d.theirs(); d.a.gitPush() }

	t.Run("pushes", func(t *testing.T) {
		d, first, work, end := leave(t, func(d *gitDemo) { d.a.gitPush() })
		d.visit(first)
		d.has("正在推送", "取消")
		d.visit(work)
		end()
		if head, err := spacegit.Status(first.Root); err != nil || d.remoteHead("main") != head.HeadHash {
			t.Fatalf("not pushed: %v", err)
		}
		d.visit(first)
		d.lacks("正在推送", "推送失败")
	})
	t.Run("pulls", func(t *testing.T) {
		d, first, _, end := leave(t, pull)
		end()
		d.visit(first)
		d.has("调整灰度时间")
	})
	t.Run("stops", func(t *testing.T) {
		d, first, _, end := leave(t, pull)
		d.visit(first)
		d.press("取消")
		d.has("正在取消…")
		end()
		d.lacks("正在取消…", "调整灰度时间", "拉取失败")
	})
	t.Run("stops with the app", func(t *testing.T) {
		d, first, _, end := leave(t, pull)
		closed := false
		if !d.a.waitForGit(func() { closed = true }) {
			t.Fatal("expected to wait")
		}
		end()
		d.visit(first)
		d.lacks("调整灰度时间")
		if !closed {
			t.Fatal("still waiting")
		}
	})
	t.Run("fails elsewhere", func(t *testing.T) {
		d, first, _, end := leave(t, refused)
		end()
		d.has("「" + first.Name + "」推送失败。远端有这台电脑还没有的提交，先拉取，再推送。")
	})
	t.Run("fails after the return", func(t *testing.T) {
		d, first, _, end := leave(t, refused)
		d.visit(first)
		end()
		d.has("推送失败", "远端有这台电脑还没有的提交，先拉取，再推送。")
		if !d.offers("拉取") || d.offers("重试") {
			t.Fatal("to push again would fail again")
		}
	})
	t.Run("does not overwrite", func(t *testing.T) {
		d, first, work, end := leave(t, pull)
		d.write("Welcome.md", "刚刚写的\n")
		end()
		d.has("「" + first.Name + "」拉取失败。拉取会更新文件夹里的文档，要先把现在的内容提交下来。")
		if d.read("Welcome.md") != "刚刚写的\n" {
			t.Fatal("overwritten")
		}
		d.visit(first)
		end = d.held()
		d.a.gitPanel.snap.Changes = nil // it does not know them yet
		d.a.gitPull()
		d.visit(work)
		d.visit(first)
		end()
		d.has("拉取失败", "拉取会更新文件夹里的文档，要先把现在的内容提交下来。")
		d.lacks("打开远端设置")
	})
	t.Run("says that a commit failed", func(t *testing.T) {
		d, first, _, end := leave(t, func(d *gitDemo) { d.changes(2); d.a.gitSubmitCommit() })
		d.write(".git/MERGE_HEAD", "")
		end()
		d.has("「" + first.Name + "」提交失败。另一个 Git 程序在这个文件夹里还有没做完的操作，例如合并。请先在那个程序里完成或取消。")
	})
	t.Run("says that the version stayed", func(t *testing.T) {
		for want, run := range map[string]func(d *gitDemo){
			"回到旧版本失败。": func(d *gitDemo) { d.a.gitRewind(d.at("更新灰度范围"), ui.Element{}) },
			"切换分支失败。": func(d *gitDemo) {
				d.a.gitSwitchBranch("checkpoint-2")
				d.tt.Frame()
				d.tt.Advance(200 * time.Millisecond) // its commits unfold first
				d.tt.Frame()
			},
		} {
			d, _, _, end := leave(t, run)
			d.write("Welcome.md", "刚刚写的\n")
			end()
			d.has(want + "文件夹里的内容刚刚又变了，还没有提交。请再试一次。")
		}
	})
}

// What goes wrong in a space is told also when the user is in another one by
// then, and so is where something was put.
func TestGitTellsHowItEndedElsewhere(t *testing.T) {
	noIndex := func(d *gitDemo) {
		index := filepath.Join(d.root, ".git", "index")
		d.must(os.Rename(index, index+".away"))
		d.must(os.Mkdir(index, 0o755))
	}
	nothing := func(*gitDemo) {}
	picture := func(d *gitDemo) {
		d.conflict()
		d.a.gitResolve(gitDemoPicture)
		settleMerge(d.tt)
	}
	for want, test := range map[string]struct{ before, run, after func(d *gitDemo) }{
		"开启 Git 失败。": {func(d *gitDemo) { d.visit(d.a.state.Add("空的", t.TempDir())) },
			func(d *gitDemo) { d.a.gitInitRepo() },
			func(d *gitDemo) {
				d.must(os.Mkdir(filepath.Join(d.a.state.Spaces[len(d.a.state.Spaces)-2].Root, ".gitignore"), 0o755))
			}},
		"新建分支失败。": {nothing,
			func(d *gitDemo) { d.a.gitPanel.branchName = "想法"; d.a.gitCreateBranch() },
			func(d *gitDemo) { d.must(spacegit.CreateBranch(d.root, "想法")) }},
		"分支名里不能有": {nothing,
			func(d *gitDemo) { d.a.gitPanel.branchName = "a..b"; d.a.gitCreateBranch() }, nothing},
		"删除分支失败。": {nothing,
			func(d *gitDemo) { d.a.gitDeleteBranch("checkpoint-2") },
			func(d *gitDemo) {
				_, err := spacegit.SwitchBranch(d.root, "checkpoint-2")
				d.must(err)
			}},
		"「周会纪要」刚刚又改过，没有放弃它的改动。": {func(d *gitDemo) { d.changes(2); d.show() },
			func(d *gitDemo) { d.a.gitDiscardFile(gitDemoMinutes) },
			func(d *gitDemo) { d.write(gitDemoMinutes, "刚刚写的") }},
		"放弃合并失败。": {(*gitDemo).conflict,
			func(d *gitDemo) { d.a.gitAbortMerge() }, noIndex},
		"文档回到了拉取之前的样子，合并时改过的 1 篇在「最近删除」里": {(*gitDemo).conflict,
			func(d *gitDemo) { d.a.gitAbortMerge() },
			func(d *gitDemo) { d.write("Welcome.md", "刚刚写的") }},
		"保存合并结果失败。": {picture, func(d *gitDemo) { d.tap("采用远端") }, noIndex},
		"「首页截图.png」后来改过的内容在「最近删除」里。": {picture, func(d *gitDemo) { d.tap("采用远端") },
			func(d *gitDemo) { d.write(gitDemoPicture, "刚刚换的") }},
		"保存合并结果失败。 (page)": {func(d *gitDemo) {
			d.conflict()
			d.a.gitResolve(gitDemoMinutes)
			settleMerge(d.tt)
			d.tap("全部采用")
			d.tap("剩下的都采用远端的写法")
		}, func(d *gitDemo) { d.tap("完成合并") },
			func(d *gitDemo) { d.write(".git/arcmd-merge.json", "{") }},
	} {
		t.Run(want, func(t *testing.T) {
			want, _, _ := strings.Cut(want, " (")
			d := newGitDemo(t)
			d.show()
			if test.before(d); d.a.gitReady() == nil && d.a.gitPanel.snap.IsRepo {
				t.Fatal("the panel is busy")
			}
			settleGit(d.tt)
			release := d.held()
			test.run(d)
			d.visit(d.another("工作"))
			d.lacks(want)
			test.after(d)
			release()
			if !slices.ContainsFunc(d.tt.Texts(), func(s string) bool { return strings.Contains(s, want) }) {
				t.Fatalf("told %q", d.tt.Texts())
			}
		})
	}
}

// The user goes to another space while the commit is made, right after it, or
// goes and comes back.
func TestGitCommitIsPushedFromAnotherSpace(t *testing.T) {
	for _, when := range []string{"during the commit", "after it", "after it, reading again", "and back"} {
		for _, refused := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, refused %v", when, refused), func(t *testing.T) {
				d := newGitDemo(t)
				d.changes(3)
				d.show()
				if refused {
					d.theirs()
				}
				first, work := d.a.state.ActiveSpace(), d.another("工作")
				var told []string
				p := &d.a.gitPanel
				p.pushAfter = true
				d.fill("提交说明", "写了三个文件")
				if strings.HasPrefix(when, "after it") {
					d.a.gitSubmitCommit()
					d.tt.Frame()
					if p.busy != gitIdle || p.commitMsg != "" {
						t.Fatalf("busy with %v, the message is %q", p.busy, p.commitMsg)
					}
					if when != "after it" {
						d.a.gitReload()
					}
					told = d.visit(work)
				} else {
					release := d.held()
					d.a.gitSubmitCommit()
					d.visit(work)
					if when == "and back" {
						d.visit(first)
					}
					release()
					told = d.tt.Texts()
				}
				const why = "远端有这台电脑还没有的提交，先拉取，再推送。"
				if slices.Contains(told, "「"+first.Name+"」推送失败。"+why) != (refused && when != "and back") {
					t.Fatalf("told %v", told)
				}
				snap, err := spacegit.Status(first.Root)
				d.must(err)
				if len(snap.Changes) != 0 || (d.remoteHead("main") == snap.HeadHash) == refused {
					t.Fatalf("%d changes left, the remote is at %s, we are at %s", len(snap.Changes), d.remoteHead("main"), snap.HeadHash)
				}
				d.visit(first)
				if when == "and back" && refused {
					d.has("推送失败", why)
				} else if !refused {
					d.has("和远端一致")
				}
				if p.commitMsg != "" || len(p.running) != 0 {
					t.Fatalf("the message is %q, %v still run", p.commitMsg, p.running)
				}
				acts := spacegit.ReadActivity(first.Root)
				if act := acts[len(acts)-1]; act.Kind != spacegit.ActivityPush || act.Head != snap.HeadHash || act.Count != 3 {
					t.Fatalf("the activity ends with %+v", act)
				}
			})
		}
	}
}

// The user may be back when that push begins.
func TestGitCommitIsPushedAfterTheReturn(t *testing.T) {
	d := newGitDemo(t)
	d.changes(3)
	d.show()
	first, work := d.a.state.ActiveSpace(), d.another("工作")
	d.a.gitPanel.pushAfter = true
	var works []func() func()
	d.a.gitPanel.background = func(w func() func()) { works = append(works, w) }
	d.a.gitSubmitCommit()
	d.visit(work)
	d.visit(first)
	for range len(works) { // the commit, and what the panel reads since
		works[0]()()
		works = works[1:]
	}
	d.settle()
	d.has("正在推送 3 个提交…", "取消")
	d.press("取消")
	d.has("正在取消…")
	d.a.gitPanel.background = nil
	for _, w := range works {
		w()()
	}
	settleGit(d.tt)
	d.has("3 个提交还没推送")
	d.lacks("推送失败")
}

// What went wrong shows half a second later, so that quick work does not flash.
func TestGitTellsOfAFailureWhenTheSpaceIsLeftAtOnce(t *testing.T) {
	for what, run := range map[string]func(a *App){"推送": (*App).gitPush, "拉取": (*App).gitPull} {
		d := newGitDemo(t)
		d.show()
		first, work := d.a.state.ActiveSpace(), d.another("工作")
		d.must(os.RemoveAll(d.bare))
		run(d.a)
		d.tt.Frame()
		d.lacks(what + "失败")
		if told := d.visit(work); !slices.Contains(told, "「"+first.Name+"」"+what+"失败。没有找到这个仓库，请检查地址有没有写错。") {
			t.Errorf("told %v", told)
		}
	}
}

// What another program commits shows once the window has the focus again.
func TestGitReadsAgainWithTheFocus(t *testing.T) {
	d := newGitDemo(t)
	d.changes(3)
	d.show()
	d.commit("在终端里提交的", "", "林夏", d.now)
	d.settle()
	d.lacks("在终端里提交的")
	d.a.onWindowFocus()
	d.settle()
	settleGit(d.tt)
	d.has("在终端里提交的")
}

// What is not a document opens in the program for it.
func TestGitOpensOtherFiles(t *testing.T) {
	d := newGitDemo(t)
	var opened []string
	d.a.openPath = func(p string) { opened = append(opened, p) }
	d.write("tool.py", "print(1)\n")
	d.show()
	doc := d.a.doc
	d.menu("tool.py")
	d.press("打开")
	if want := filepath.Join(d.root, "tool.py"); !slices.Equal(opened, []string{want}) || d.a.doc != doc {
		t.Fatalf("expected %q opened outside, got %q and the document %q", want, opened, d.a.doc.rel)
	}
}

// Other Git programs can open a version without a branch. Commits made there
// are kept when the user leaves it.
func TestGitWithoutABranch(t *testing.T) {
	d := newGitDemo(t)
	head, err := spacegit.Status(d.root)
	d.must(err)
	d.detach(head.HeadHash)
	d.changes(3)
	d.show()
	d.has("不在分支上", "现在不在任何分支上", "新建一个分支，就可以推送和拉取了")
	d.fill("提交说明", "没有分支时写的")
	d.press("提交")
	stray := d.at("没有分支时写的")

	// It has nowhere to push to: the panel offers a branch.
	before := d.remoteHead("main")
	d.a.gitPush()
	d.settle()
	d.has("新建一个分支，就可以推送和拉取了", "创建并切换")
	d.press("取消")
	if got := d.remoteHead("main"); got != before {
		t.Fatal("pushed without a branch")
	}

	d.a.gitRewind(d.at("更新灰度范围"), ui.Element{})
	settleGit(d.tt)
	branches, err := spacegit.ListBranches(d.root)
	d.must(err)
	i := slices.IndexFunc(branches, func(b spacegit.BranchInfo) bool { return b.Hash == stray })
	if i < 0 {
		t.Fatalf("no branch has the commit any more: %+v", branches)
	}
	d.press("切回 " + branches[i].Name)
	settleGit(d.tt)
	if !d.exists(gitDemoCheck) || d.a.gitPanel.snap.Branch != branches[i].Name {
		t.Fatalf("expected to be back at the commit, on %q", d.a.gitPanel.snap.Branch)
	}
}

// Leaving such a version for a branch says where its commits went.
func TestGitSwitchFromNoBranchTellsWhereCommitsWent(t *testing.T) {
	d := newGitDemo(t)
	head, err := spacegit.Status(d.root)
	d.must(err)
	d.detach(head.HeadHash)
	d.write("临时.md", gitLines("临时", 3))
	stray := d.commit("没有分支时写的", "", "林夏", d.now)
	d.show()
	d.a.gitSwitchBranch("main")
	d.tt.Advance(50 * time.Millisecond)
	d.tt.Frame()
	d.has("已切换到 main")
	branches, err := spacegit.ListBranches(d.root)
	d.must(err)
	i := slices.IndexFunc(branches, func(b spacegit.BranchInfo) bool { return b.Hash == stray })
	if i < 0 {
		t.Fatalf("no branch has the commit any more: %+v", branches)
	}
	d.has("刚才的提交不在任何分支上，已经放进新分支 " + branches[i].Name)
}

// The panel says what keeps it from a repository instead of offering to begin
// one.
func TestGitRepositoryThatCannotBeRead(t *testing.T) {
	d := newGitDemo(t)
	config := filepath.Join(d.root, ".git", "config")
	good, err := os.ReadFile(config)
	d.must(err)
	d.must(os.WriteFile(config, []byte("[core\nnonsense"), 0o644))
	d.show()
	d.has("ArcMD 用不了这个空间的 Git 仓库", "文档不受影响，仍然可以打开和编辑。")
	d.lacks("开启 Git")
	d.must(os.WriteFile(config, good, 0o644))
	d.press("重新读取")
	d.has("整理上线安排")

	// Once read, what was read stays.
	d.must(os.WriteFile(config, []byte("[core\nnonsense"), 0o644))
	d.press("版本控制的更多操作")
	d.press("重新读取")
	d.has("整理上线安排", "读取失败", "上面可能不是最新的")
	d.must(os.WriteFile(config, good, 0o644))
	d.press("重新读取")
	d.lacks("读取失败")
}

// A repository that needs Git LFS is not for ArcMD, also when it begins to need
// it while the panel shows it.
func TestGitRepositoryWithLargeFiles(t *testing.T) {
	d := newGitDemo(t)
	d.changes(3)
	why := "这个仓库的文件要经过 Git LFS 这样的附加程序，ArcMD 还不支持。请改用别的 Git 程序。"
	rules := filepath.Join(d.root, ".gitattributes")
	needs := func() { d.must(os.WriteFile(rules, []byte("*.psd filter=lfs diff=lfs merge=lfs -text\n"), 0o644)) }
	refused := func() {
		t.Helper()
		d.has("ArcMD 用不了这个空间的 Git 仓库", "文档不受影响，仍然可以打开和编辑。", why)
		d.lacks("开启 Git", "整理上线安排", "提交", "读取失败")
		if badge := d.a.gitBadge(); badge != (gitBadge{}) {
			t.Fatalf("the toolbar tells %+v", badge)
		}
		d.a.openPalette()
		d.a.palette.query = "Git："
		d.tt.Frame()
		d.has("Git：收起版本控制")
		d.lacks("Git：在这个空间开启 Git", "Git：提交改动…", "Git：推送")
		d.a.palette.open = false
		d.a.modelChanged()
		d.tt.Frame()
	}
	needs()
	d.show()
	refused()
	d.must(os.Remove(rules))
	d.press("重新读取")
	d.has("整理上线安排", "提交")
	needs()
	d.a.onGitSpaceChanged(d.a.state.Active)
	settleGit(d.tt)
	settleGit(d.tt)
	refused()
}

// Git is not begun either where the files need it.
func TestGitStartWithLargeFiles(t *testing.T) {
	d := newGitSpace(t)
	d.must(os.WriteFile(filepath.Join(d.root, ".gitattributes"), []byte("*.psd filter=lfs\n"), 0o644))
	d.show()
	d.must(d.tt.Click("开启 Git"))
	if !d.soon("开启 Git 失败。这个仓库的文件要经过 Git LFS 这样的附加程序，ArcMD 还不支持。请改用别的 Git 程序。") {
		t.Fatalf("told %q", d.tt.Texts())
	}
	if spacegit.IsRepo(d.root) {
		t.Fatal("there is a repository")
	}
}

func TestGitExternalSpace(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	d.visit(d.a.state.EnsureExternal("外部空间", t.TempDir()))
	d.has("这个空间不能开启 Git")
	d.lacks("先设置远端…", "整理上线安排")
	if d.offers("开启 Git") {
		t.Fatal("offers what it says is not possible")
	}
}

// A repository that is made anew has nothing of the one before.
func TestGitEnabledAgainShowsNothingOld(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	d.must(os.RemoveAll(filepath.Join(d.root, ".git")))
	d.press("版本控制的更多操作")
	d.press("重新读取")
	d.press("开启 Git")
	settleGit(d.tt)
	d.has("初始提交")
	d.lacks("整理上线安排")
}

// What asks first asks where it can be seen.
func TestGitQuestionOpensThePanel(t *testing.T) {
	for name, hide := range map[string]func(d *gitDemo){
		"closed":  func(d *gitDemo) { d.a.closeGitPanel() },
		"focus":   func(d *gitDemo) { d.a.toggleFocus() },
		"library": func(d *gitDemo) { d.a.toggleLibrary() },
	} {
		t.Run(name, func(t *testing.T) {
			d := newGitDemo(t)
			d.changes(3)
			d.show()
			hide(d)
			d.settle()
			d.a.gitPull()
			d.settle()
			d.has("先提交现在的 3 个改动？")
			if !d.tt.Focused("提交并拉取") {
				t.Fatal("expected the answer to take the keys")
			}
		})
	}
}

// A double click does the first thing only.
func TestGitDoubleClicks(t *testing.T) {
	twice := func(d *gitDemo, name string) {
		d.t.Helper()
		at := d.spot(name)
		d.tt.ClickAt(at)
		d.tt.Frame()
		d.tt.ClickAt(at)
		d.settle()
		settleGit(d.tt)
	}
	t.Run("push", func(t *testing.T) {
		d := newGitDemo(t)
		d.show()
		release := d.held()
		twice(d, "推送")
		d.has("正在推送 2 个提交…", "取消")
		release()
		if d.remoteHead("main") != d.a.gitPanel.snap.HeadHash {
			t.Fatal("the second click canceled the push")
		}
	})
	t.Run("go back", func(t *testing.T) {
		d := newGitDemo(t)
		d.show()
		d.must(d.tt.Hover("更新灰度范围"))
		d.settle()
		twice(d, "回到这个版本")
		d.has("从这里继续")
		if d.a.gitPanel.expanded != "" {
			t.Fatal("the second click opened what lay below the button")
		}
	})
	t.Run("question", func(t *testing.T) {
		d := newGitDemo(t)
		d.changes(2)
		d.push()
		d.theirs()
		d.show()
		twice(d, "拉取")
		d.has("先提交现在的 2 个改动？")
	})
}

// The buttons that would do nothing during an operation show that, unless it
// is over before anybody can tell.
func TestGitButtonsWaitForAnOperation(t *testing.T) {
	d := newGitDemo(t)
	d.changes(3)
	d.show()
	release := d.held()
	d.must(d.tt.Click("提交"))
	d.tt.Frame()
	off := func() bool { n, _ := d.tt.AccessNamed("推送"); return n.Disabled }
	if off() {
		t.Fatal("the button flickers for a short operation")
	}
	d.tt.Advance(gitSoon + 20*time.Millisecond)
	d.tt.Frame()
	if !off() {
		t.Fatal("the button looks as if it could be used")
	}
	release()
	if off() {
		t.Fatal("the button can be used again")
	}
}

// A cancelled push tells so until it has ended, and what it did then.
func TestGitCancelTellsHowItEnded(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	release := d.held()
	d.must(d.tt.Click("推送"))
	d.settle()
	d.press("取消")
	d.has("正在取消…")
	d.lacks("正在推送")
	if d.offers("取消") {
		t.Fatal("offers to cancel once more")
	}
	d.a.gitPull() // waits for its turn
	if d.a.gitPanel.busy != gitPushing {
		t.Fatal("something else began before the push had ended")
	}
	release()
	d.lacks("正在取消…", "推送失败")
	d.has("2 个提交还没推送")
}

// The last thing that was done has the panel at rest.
func TestGitPanelRests(t *testing.T) {
	for name, move := range map[string]func(d *gitDemo){
		"below":  func(d *gitDemo) { d.a.switchSidePlace() },
		"narrow": func(d *gitDemo) { d.tt.Resize(1000, 820) },
		"stays":  func(d *gitDemo) {},
	} {
		t.Run(name, func(t *testing.T) {
			d := newGitDemo(t)
			d.tt.Resize(1360, 820)
			d.changes(3)
			d.show()
			d.must(d.tt.Click("提交"))
			d.tt.Frame()
			move(d)
			d.tt.MoveTo(ui.Point{X: 600, Y: 300})
			d.tt.Advance(time.Minute)
			d.tt.Frame()
			d.tt.Frame()
			if d.tt.FrameRequested() {
				t.Fatal("the window is still drawn again and again")
			}
		})
	}
}

// Only a merge with the remote is called one.
func TestGitMergeTitles(t *testing.T) {
	for title, want := range map[string]string{
		"Merge branch '草稿' into main":                             "",
		"Merge pull request #12 from zhou/fix-title":              "",
		"Merge branch 'main' of https://example.com/linxia/notes": "合并远端的 1 个提交",
		"Merge remote-tracking branch 'origin/main'":              "合并远端的 1 个提交",
		"合并 origin/main":                                          "合并远端的 1 个提交",
		"Merge origin/main into main":                             "合并远端的 1 个提交",
	} {
		d := newGitDemo(t)
		repo, err := git.PlainOpen(d.root)
		d.must(err)
		base, err := repo.Head()
		d.must(err)
		d.must(spacegit.CreateBranch(d.root, "草稿"))
		d.write("草稿.md", gitLines("草稿", 3))
		side := d.commit("写草稿", "", "周远", d.now)
		_, err = spacegit.SwitchBranch(d.root, "main")
		d.must(err)
		d.must(spacegit.DeleteBranch(d.root, "草稿"))
		wt, err := repo.Worktree()
		d.must(err)
		d.write("草稿.md", gitLines("草稿", 3))
		_, err = wt.Add("草稿.md")
		d.must(err)
		_, err = wt.Commit(title, &git.CommitOptions{Parents: []plumbing.Hash{base.Hash(), plumbing.NewHash(side)}})
		d.must(err)
		d.show()
		if want == "" {
			want = title
		}
		if got := d.titles(); !slices.Contains(got, want) {
			t.Errorf("%q: expected the row %q, got %q", title, want, got)
		}
	}
}

// With many lanes the titles keep their room.
func TestGitManyLanesLeaveRoomForTitles(t *testing.T) {
	d := newGitDemo(t)
	base, err := spacegit.Status(d.root)
	d.must(err)
	repo, err := git.PlainOpen(d.root)
	d.must(err)
	for i := range 12 {
		name := "分支" + string(rune('A'+i))
		d.must(repo.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName(name), plumbing.NewHash(base.HeadHash))))
		_, err := spacegit.SwitchBranch(d.root, name)
		d.must(err)
		d.write(name+".md", gitLines(name, 3))
		d.commit("在"+name+"上写的", "", "林夏", d.now.Add(time.Duration(i)*time.Minute))
	}
	d.tt.Resize(1360, 820)
	d.show()
	for i := range 11 {
		d.a.gitPanel.sides["分支"+string(rune('A'+i))] = gitSideOpen
	}
	d.a.gitRows(gitCue{})
	d.settle()
	l := d.a.gitPanel.commits
	if l.lanes() < 10 {
		t.Fatalf("expected many lanes, got %d", l.lanes())
	}
	titles := 0
	for _, n := range d.tt.AccessAll() {
		if strings.HasPrefix(n.Name, "在分支") && n.Role == ui.RoleText && n.Bounds.W > 0 {
			if titles++; n.Bounds.W < 60 {
				t.Fatalf("%q has only %.0f to show in", n.Name, n.Bounds.W)
			}
		}
	}
	if titles < 5 {
		t.Fatalf("expected the titles in the list, got %d", titles)
	}
}

// The list stays where the user scrolled it while the paper changes.
func TestGitListStaysWithAnotherPaper(t *testing.T) {
	d := newGitDemo(t)
	for i := range 30 {
		d.write("多.md", gitLines("多", 3+i))
		d.commit("第 "+string(rune('一'+i))+" 版", "", "林夏", d.now.Add(time.Duration(i)*time.Minute))
	}
	d.show()
	l := d.a.gitPanel.commits
	if l.scroll.Y() < 100 {
		t.Fatalf("expected the newest version in view, the list is at %.0f", l.scroll.Y())
	}
	l.scroll.ScrollTo(0, 40)
	d.settle()
	d.tt.SetDark(true)
	d.settle()
	if got := d.a.gitPanel.commits.scroll.Y(); got != 40 {
		t.Fatalf("the list went to %.0f", got)
	}
}

func TestGitPanelFollowsTheLanguage(t *testing.T) {
	d := newGitDemo(t)
	d.push()
	d.theirs()
	d.show()
	d.press("拉取")
	settleGit(d.tt)
	t.Cleanup(func() { i18n.SetLanguage("zh-Hans") })
	d.a.prefs.Language = "en"
	d.a.applyLanguage()
	d.a.modelChanged()
	d.settle()
	d.has("Yesterday 18:05", "In sync with the remote")
	d.lacks("昨天 18:05", "和远端一致")
}

// Going back tells what is in the way in plain words.
func TestGitSaysWhyInPlainWords(t *testing.T) {
	held := &os.PathError{Op: "open", Path: filepath.Join("C:", "x", "周会纪要.md"), Err: os.ErrPermission}
	for _, c := range []struct {
		err  error
		want string
	}{
		{&spacegit.InTheWayError{Path: "新.md"}, "文件夹里已经有「新.md」"},
		{&spacegit.InTheWayError{Path: "计划", Is: spacegit.IsFolder}, "「计划」在这里是文件夹"},
		{&spacegit.InTheWayError{Path: "计划", Is: spacegit.IsNoFolder}, "「计划」在那个版本里是文件夹"},
		{&spacegit.BranchOpenError{Name: "草稿", Folder: "D:/笔记"}, "分支「草稿」正在另一个文件夹里使用：D:/笔记"},
		{&spacegit.NameError{Path: "a:b.md"}, "那个版本里有一个文件叫「a:b.md」"},
		{&spacegit.BranchTakenError{Name: "草稿"}, "已经有分支「草稿」"},
		{spacegit.ErrUnfinished, "另一个 Git 程序在这个文件夹里还有没做完的操作"},
		{spacegit.ErrBranchMoved, "另一个 Git 程序刚刚在这个分支上提交过"},
		{spacegit.ErrMergeHeadMoved, "合并开始以后，另一个 Git 程序换了版本"},
		{spacegit.ErrShallow, "这个文件夹里只有最近的提交"},
		{spacegit.ErrDetached, "现在不在任何分支上"},
		{spacegit.ErrBrokenBranch, "有一个分支的记录损坏了"},
		{spacegit.ErrNotSupported, "这个仓库用了 ArcMD 还不支持的 Git 功能"},
		{spacegit.ErrSparse, "这个文件夹里只取出了一部分文件"},
		{errors.Join(errors.New("restore"), held), "不能改写「周会纪要.md」"},
		{errors.New("something else"), "something else"},
	} {
		if got := gitWhy(c.err); !strings.HasPrefix(got, c.want) {
			t.Errorf("%v: got %q, want %q", c.err, got, c.want)
		}
	}
}

// closing has the app begin to quit, and returns how to tell that it did.
func (d *gitDemo) closing() (closed func() bool) {
	d.t.Helper()
	d.must(d.a.startAgentIPC())
	d.t.Cleanup(d.a.stopAgentIPC)
	d.a.quitting = true
	return func() bool { return d.a.agentIPC == nil }
}

// Closing while Git changes files waits for it, and closes then by itself.
func TestGitClosingWaitsForIt(t *testing.T) {
	d := newGitDemo(t)
	d.push()
	d.someone("Welcome.md", "他们加的一行。\n", "他们的提交")
	d.show()
	release := d.held()
	d.a.gitPull()
	d.tt.Frame()
	closed := d.closing()
	if d.a.closeMain(&fakeMainWindow{}, "windows") || closed() {
		t.Fatal("closed while a pull writes files")
	}
	if n := d.a.notices; len(n) == 0 || !strings.Contains(n[len(n)-1], "Git 还在改写文件") {
		t.Fatalf("expected a word about it, got %q", n)
	}
	release()
	if !closed() {
		t.Fatal("expected it closed afterwards")
	}
}

// The system does not wait when the user logs out, so what was written is
// saved before the app asks for time.
func TestGitClosingSavesFirst(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	d.a.open("Welcome.md")
	d.settle()
	release := d.held()
	d.a.gitPush()
	d.tt.Frame()
	d.a.doc.ed.ReplaceText(nil, "刚写下的字")
	d.tt.Frame()
	closed := d.closing()
	if d.a.closeMain(&fakeMainWindow{}, "windows") || closed() {
		t.Fatal("closed during a push")
	}
	if got := d.read("Welcome.md"); !strings.Contains(got, "刚写下的字") {
		t.Fatalf("not saved: %q", got)
	}
	release()
}

// It does not wait for ever for something that does not end.
func TestGitClosingGivesUpWaiting(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	d.stuck()
	d.a.gitPush()
	d.tt.Frame()
	closed := d.closing()
	if d.a.closeMain(&fakeMainWindow{}, "windows") {
		t.Fatal("closed at once")
	}
	d.tt.Advance(gitPatience - time.Second)
	d.tt.Frame()
	if closed() {
		t.Fatal("closed too early")
	}
	d.tt.Advance(2 * time.Second)
	d.tt.Frame()
	if !closed() {
		t.Fatalf("expected it closed after %v", gitPatience)
	}
}

// Going to another version of a large space takes longer than that. The files
// would be partly of one and partly of the other.
func TestGitClosingWaitsForManyFiles(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	release := d.held()
	d.a.gitRewind(d.at("初始提交"), ui.Element{})
	d.tt.Frame()
	closed := d.closing()
	if d.a.closeMain(&fakeMainWindow{}, "windows") {
		t.Fatal("closed at once")
	}
	for range 6 {
		d.tt.Advance(gitPatience)
		d.tt.Frame()
	}
	if closed() {
		t.Fatal("closed before all files were written")
	}
	release()
	if !closed() {
		t.Fatal("expected it closed afterwards")
	}
}

func TestGitRestartingWaitsForIt(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	relaunched, _ := withUpdates(d.a, &fakeUpdates{release: &fakeRelease{version: "0.2.0"}})
	d.a.updates.ready = "0.2.0"
	release := d.held()
	d.a.gitPush()
	d.tt.Frame()
	d.a.installUpdate()
	if *relaunched != 0 {
		t.Fatal("restarted during a push")
	}
	release()
	if *relaunched != 1 {
		t.Fatalf("expected one restart afterwards, got %d", *relaunched)
	}
}

// With the keyboard, the focus stays in the panel when what had it goes.
func TestGitKeepsTheFocus(t *testing.T) {
	in := func(d *gitDemo, name string) {
		d.t.Helper()
		if !d.tt.Focused(name) {
			d.t.Fatalf("expected the focus at %q", name)
		}
	}
	press := func(d *gitDemo, name string) {
		d.t.Helper()
		d.must(d.tt.Focus(name))
		d.tt.Key(0, ui.KeyEnter)
		d.settle()
		settleGit(d.tt)
	}
	d := newGitDemo(t)
	d.changes(4)
	d.show()
	press(d, "提交")
	in(d, "推送") // nothing is left to write a message for
	press(d, "推送")
	in(d, "拉取") // the same button, with what is to do next
}

func TestGitActivityScrollsWithKeys(t *testing.T) {
	d := newGitDemo(t)
	for i := range 20 {
		d.write("多.md", gitLines("多", 3+i))
		d.commit("第 "+string(rune('一'+i))+" 版", "", "林夏", d.now.Add(time.Duration(i)*time.Minute))
	}
	d.show()
	d.click("动态")
	l := d.a.gitPanel.events
	bottom := l.scroll.Y()
	if bottom <= 0 {
		t.Fatalf("expected a long list at its end, it is at %.0f", bottom)
	}
	d.must(d.tt.Focus("动态"))
	for range 4 {
		d.tt.Key(0, ui.KeyTab)
		d.tt.Key(0, ui.KeyPageUp)
		d.settle()
		if l.scroll.Y() < bottom {
			return
		}
	}
	t.Fatal("the keys do not scroll the list")
}

// Whatever changes the current version shows it.
func TestGitRevealsTheCurrentVersion(t *testing.T) {
	for _, still := range []bool{false, true} {
		d := newGitDemo(t)
		for i := range 30 {
			d.write("多.md", gitLines("多", 3+i))
			d.commit("第 "+string(rune('一'+i))+" 版", "", "林夏", d.now.Add(time.Duration(i)*time.Minute))
		}
		d.tt.SetReduceMotion(still)
		d.show()
		d.a.gitSwitchBranch("checkpoint-2")
		settleGit(d.tt)
		for range 3 {
			d.settle()
		}
		l := d.a.gitPanel.commits
		row := l.at[gitCommitKey(d.a.gitPanel.snap.HeadHash)]
		if !row.Valid() {
			t.Fatalf("still %v: the current version has no row", still)
		}
		if r, view := row.Bounds(), l.view.Bounds(); r.H <= 0 || r.Y < view.Y || r.Y+r.H > view.Y+view.H {
			t.Fatalf("still %v: the current version is at %+v, outside of %+v", still, r, view)
		}
	}
}

// What the panel tells with colours, signs and places is told in words too.
func TestGitTellsScreenReaders(t *testing.T) {
	d := newGitDemo(t)
	d.changes(3)
	d.write("归档/周会纪要.md", gitLines("归档的", 2))
	d.must(os.Remove(filepath.Join(d.root, gitDemoOld)))
	d.show()
	d.a.gitPanel.allFiles = true
	d.a.modelChanged()
	d.settle()
	told := map[string]string{}
	for _, n := range d.tt.AccessAll() {
		if n.Description != "" {
			told[n.Name+"|"+n.Description] = n.Description
		}
	}
	for _, want := range []string{"周会纪要|Journal", "周会纪要|归档", "旧版路线图草稿|"} {
		name, part, _ := strings.Cut(want, "|")
		found := false
		for k, desc := range told {
			found = found || strings.HasPrefix(k, name+"|") && strings.Contains(desc, part)
		}
		if !found {
			t.Errorf("%q is not told apart by %q: %v", name, part, told)
		}
	}
}

func TestGitBranchNames(t *testing.T) {
	for name, want := range map[string]string{
		"checkpoint-2": "已经有分支「checkpoint-2」",
		"a~b":          "分支名里不能有",
		"a..b":         "连续的点",
		"":             "先填写分支名",
		"HEAD":         "不能用「HEAD」作为分支名",
	} {
		d := newGitDemo(t)
		d.show()
		d.a.openBranchCard()
		d.settle()
		d.fill("分支名", name)
		d.must(d.tt.Click("创建并切换"))
		if !d.soon(want) {
			t.Errorf("%q: got %q", name, d.tt.Alerts())
		}
		if !d.a.gitPanel.branchOpen || d.a.gitPanel.branchName != name {
			t.Errorf("%q: the card is gone", name)
		}
	}
}

func TestGitBranchCardClosesWithEsc(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	for tabs := range 3 {
		d.a.openBranchCard()
		d.settle()
		for range tabs {
			d.tt.Key(0, ui.KeyTab)
		}
		d.tt.Key(0, ui.KeyEscape)
		d.settle()
		if d.a.gitPanel.branchOpen || !d.a.gitPanel.open {
			t.Fatalf("after %d Tab: card %v, panel %v", tabs, d.a.gitPanel.branchOpen, d.a.gitPanel.open)
		}
	}
}

// A remote without anything, or without this branch, is no failure.
func TestGitPullFindsNothing(t *testing.T) {
	told := func(d *gitDemo, want ...string) {
		d.t.Helper()
		d.a.gitPull()
		if !d.soon(want[0]) {
			d.t.Fatalf("expected %q, got %q, foot %+v", want[0], d.tt.Alerts(), d.a.gitPanel.failed)
		}
		d.has(want...)
		d.lacks("拉取失败")
	}
	t.Run("empty", func(t *testing.T) {
		d := newGitDemo(t)
		empty := t.TempDir()
		_, err := git.PlainInit(empty, true)
		d.must(err)
		d.must(spacegit.SetRemote(d.root, "origin", empty))
		d.show()
		told(d, "远端还没有内容", "推送")
	})
	t.Run("other branches", func(t *testing.T) {
		d := newGitDemo(t)
		d.must(spacegit.CreateBranch(d.root, "草稿"))
		d.show()
		told(d, "远端还没有 草稿 分支", "那里有：main")
	})
}

// The line of a version gone back to does not open: it has no files.
func TestGitStartRowDoesNotOpen(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	d.a.gitRewind(d.at("更新灰度范围"), ui.Element{})
	settleGit(d.tt)
	at := d.spot("从这里继续")
	d.tt.MoveTo(at)
	d.settle()
	if c := d.tt.Cursor(); c == style.CursorPointer {
		t.Fatal("it looks as if it could be opened")
	}
	d.tt.ClickAt(at)
	d.settle()
	if got := d.a.gitPanel.expanded; got != "" {
		t.Fatalf("a click opened %q", got)
	}
}

// Another program can commit while the conflicts are decided. The merge goes
// on top of that. Only when the version it began with was left can it not be
// finished: then it can be given up, and what was decided is kept.
func TestGitMergeAfterAnotherProgram(t *testing.T) {
	for _, left := range []bool{false, true} {
		d := newGitDemo(t)
		older := ""
		d.conflict()
		older = d.at("更新灰度范围")
		d.a.gitResolve(gitDemoPicture)
		settleMerge(d.tt)
		d.must(d.tt.Click("采用远端"))
		settleGit(d.tt)
		if !left {
			d.write("别处.md", gitLines("别处", 2))
			d.commit("别的程序提交的", "", "周远", d.now)
		}
		d.a.gitResolve(gitDemoMinutes)
		settleMerge(d.tt)
		for m := d.merge(); len(m.left()) > 0; {
			d.tap("采用远端")
		}
		if left {
			repo, err := git.PlainOpen(d.root)
			d.must(err)
			d.must(repo.Storer.SetReference(plumbing.NewHashReference("refs/heads/main", plumbing.NewHash(older))))
		}
		d.tap("完成合并")
		settleGit(d.tt)
		if !left {
			if d.a.gitPanel.snap.PendingMerge != nil || !d.exists("别处.md") || len(d.a.gitPanel.snap.Changes) != 0 {
				t.Fatalf("expected the merge on top of the other commit, got %+v", d.a.gitPanel.snap)
			}
			continue
		}
		d.has("合并还没有提交", "合并开始以后，另一个 Git 程序换了版本", "现在的内容会先存进「最近删除」")
		if d.offers("重试") {
			t.Fatal("offers to try again what cannot work")
		}
		d.press("放弃合并")
		settleGit(d.tt)
		var kept []string
		for _, it := range d.deleted() {
			kept = append(kept, it.Path)
		}
		if d.a.gitPanel.snap.PendingMerge != nil || !slices.Contains(kept, gitDemoMinutes) {
			t.Fatalf("expected the merge given up and the decision kept, got %q", kept)
		}
	}
}

// A merge that another program has ended meanwhile has not failed any more.
func TestGitFailureGoesWithTheMerge(t *testing.T) {
	d := newGitDemo(t)
	d.conflict()
	d.a.gitResolve(gitDemoPicture)
	settleMerge(d.tt)
	d.tap("采用远端")
	settleGit(d.tt)
	d.a.gitResolve(gitDemoMinutes)
	settleMerge(d.tt)
	for m := d.merge(); len(m.left()) > 0; {
		d.tap("采用远端")
	}
	index, works := filepath.Join(d.root, ".git", "index"), 0
	d.a.gitPanel.background = func(w func() func()) {
		if works++; works != 2 { // not the commit
			w()()
			return
		}
		d.must(os.Rename(index, index+".away"))
		d.must(os.Mkdir(index, 0o755))
		then := w()
		d.must(os.Remove(index))
		d.must(os.Rename(index+".away", index))
		then()
	}
	d.tap("完成合并")
	d.a.gitPanel.background = nil
	settleGit(d.tt)
	d.has("合并还没有提交")
	d.must(spacegit.AbortMerge(d.root, func(string) error { return nil }))
	d.a.refreshGitPanel()
	settleGit(d.tt)
	d.lacks("合并还没有提交", "拉取失败")
	if tip := d.a.gitToolbarTooltip(); strings.Contains(tip, "还没有提交") || strings.Contains(tip, "失败") {
		t.Fatalf("the button in the toolbar says %q", tip)
	}
}

// Another case of a folder's name is no other name of a document that is gone
// from it.
func TestGitRestoresInAFolderOfAnotherCase(t *testing.T) {
	d := newGitDemo(t)
	d.write("notes/a.md", "one\n")
	d.write("notes/b.md", "two\n")
	d.commit("两篇笔记", "", "林夏", d.now)
	d.must(os.Rename(filepath.Join(d.root, "notes"), filepath.Join(d.root, "Notes")))
	d.must(os.Remove(filepath.Join(d.root, "Notes", "a.md")))
	d.show()
	d.a.gitDiscardFile("notes/a.md")
	if !d.soon("已放弃「a」的改动") || d.read("notes/a.md") != "one\n" {
		t.Fatalf("told %q", d.tt.Texts())
	}
}

// A document that an older version does not have is there again on the way
// back, with what the user put on it.
func TestGitBackAndForthKeepsWhatIsOnDocuments(t *testing.T) {
	for _, away := range []string{"初始提交", "checkpoint-2"} {
		t.Run(away, func(t *testing.T) {
			d := newGitDemo(t)
			events := &fakeWatches{changed: map[string]func([]mygo.FileEvent){}}
			d.a.watchFiles = func(root string, changed func([]mygo.FileEvent)) func() {
				events.changed[root] = changed
				return func() { delete(events.changed, root) }
			}
			const pinned, favorite = "访谈提纲.md", "采购清单.md"
			d.write(pinned, gitLines("访谈提纲", 5))
			d.write(favorite, gitLines("采购清单", 5))
			d.commit("两篇新文档", "", "林夏", d.now)
			d.show()
			sp := d.a.state.ActiveSpace()
			sp.Pin(pinned, 0)
			d.a.state.ToggleFavorite(sp.ID, favorite)
			sp.SetReadOnly(favorite, true)
			d.a.open(pinned)
			d.settle()
			b := d.a.doc.committedForRead().Blocks[1]
			d.a.state.AddBookmark(space.Bookmark{Space: sp.ID, Path: pinned, Block: b.ID, Excerpt: "第 1 条内容。", Created: d.now})
			_, err := comments.Update(sp.Root, pinned, 0, func(dc *comments.DocumentComments) error {
				dc.Threads = append(dc.Threads, comments.Thread{ID: comments.NewID(), Status: comments.StatusOpen, CreatedAt: d.now, UpdatedAt: d.now,
					Anchor:  comments.CommentAnchor{BlockID: b.ID, Line: 2, BlockExcerpt: "第 1 条内容。", End: 3, Quote: "第 1", Status: comments.AnchorAttached},
					Replies: []comments.Reply{{ID: comments.NewID(), Author: "周远", Body: "这个问题要改一下", CreatedAt: d.now, UpdatedAt: d.now}}})
				return nil
			})
			d.must(err)
			d.a.reloadDocCommentsFromDisk(d.a.doc)
			d.settle()
			check := func(when string) {
				t.Helper()
				threads := 0
				if dc, err := comments.Load(sp.Root, pinned); err == nil && dc != nil {
					threads = len(dc.Threads)
				}
				if marks := len(d.a.state.BookmarksIn(sp.ID, pinned)); threads != 1 || marks != 1 || !sp.IsPinned(pinned) || !d.a.state.IsFavorite(sp.ID, favorite) || !sp.IsReadOnly(favorite) {
					t.Fatalf("%s: comments %d, bookmarks %d, pinned %v, favorite %v, locked %v", when, threads, marks,
						sp.IsPinned(pinned), d.a.state.IsFavorite(sp.ID, favorite), sp.IsReadOnly(favorite))
				}
			}
			tell := func(op mygo.FileOp) {
				if changed := events.changed[d.root]; changed != nil {
					changed([]mygo.FileEvent{{Op: op, Path: pinned}, {Op: op, Path: favorite}})
				}
				d.settle()
			}
			check("before")
			if away == "checkpoint-2" {
				d.a.gitSwitchBranch(away)
			} else {
				d.a.gitRewind(d.at(away), ui.Element{})
			}
			settleGit(d.tt)
			tell(mygo.FileRemove)
			if d.exists(pinned) || d.exists(favorite) {
				t.Fatal("the other version has them too")
			}
			check("in the other version")
			d.a.gitSwitchBranch("main")
			settleGit(d.tt)
			tell(mygo.FileCreate)
			d.a.open(pinned)
			d.settle()
			check("back")

			// Without Git, a document that is gone takes them along.
			d.must(os.Remove(filepath.Join(d.root, favorite)))
			d.commit("去掉采购清单", "", "林夏", d.now)
			d.must(os.RemoveAll(filepath.Join(d.root, ".git")))
			tell(mygo.FileRemove)
			if sp.IsReadOnly(favorite) {
				t.Fatal("a later document of this name would be locked")
			}
		})
	}
}

// The watch knows files by their numbers, and a disk may give that of a file
// that goes to the next one. A document of the other version then seems to have
// the name of the one that came.
func TestGitFilesOfAnotherVersionAreNotRenamed(t *testing.T) {
	const older, newer = "旧方案.md", "新方案.md"
	d := newGitDemo(t)
	d.write(older, "# 旧方案\n\n第一版的想法。\n")
	d.commit("写旧方案", "", "林夏", d.now)
	d.must(os.Remove(filepath.Join(d.root, older)))
	d.write(newer, "# 新方案\n\n换一种做法。\n")
	d.commit("换成新方案", "", "林夏", d.now)
	d.show()
	sp := d.a.state.ActiveSpace()
	sp.Pin(newer, 0)
	sp.SetReadOnly(newer, true)
	_, err := comments.Update(sp.Root, newer, 0, func(dc *comments.DocumentComments) error {
		dc.Threads = append(dc.Threads, comments.Thread{ID: comments.NewID(), Status: comments.StatusOpen, CreatedAt: d.now, UpdatedAt: d.now,
			Anchor:  comments.CommentAnchor{BlockID: "b", Line: 2, End: 2, Quote: "换一", Status: comments.AnchorAttached},
			Replies: []comments.Reply{{ID: comments.NewID(), Author: "周远", Body: "为什么？", CreatedAt: d.now, UpdatedAt: d.now}}})
		return nil
	})
	d.must(err)
	check := func(when string) {
		t.Helper()
		of := func(rel string) int {
			dc, err := comments.Load(sp.Root, rel)
			d.must(err)
			return len(dc.Threads)
		}
		if of(newer) != 1 || of(older) != 0 || !slices.Equal(sp.Pins, []string{newer}) || !sp.IsReadOnly(newer) || sp.IsReadOnly(older) {
			t.Fatalf("%s: %d and %d comments, the pins are %q, locked %v and %v", when, of(newer), of(older), sp.Pins, sp.IsReadOnly(newer), sp.IsReadOnly(older))
		}
	}
	check("before")
	d.a.gitRewind(d.at("写旧方案"), ui.Element{})
	settleGit(d.tt)
	d.a.filesChanged(sp.ID, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: newer, Path: older}})
	d.settle()
	check("in the older version")
	d.a.gitSwitchBranch("main")
	settleGit(d.tt)
	d.a.filesChanged(sp.ID, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: older, Path: newer}})
	d.settle()
	check("back")

	// A document that somebody renames takes them along.
	d.must(os.Rename(filepath.Join(d.root, newer), filepath.Join(d.root, "方案.md")))
	d.a.filesChanged(sp.ID, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: newer, Path: "方案.md"}})
	d.settle()
	if dc, err := comments.Load(sp.Root, "方案.md"); err != nil || len(dc.Threads) != 1 || !slices.Equal(sp.Pins, []string{"方案.md"}) {
		t.Fatalf("renamed: the pins are %q, %+v, %v", sp.Pins, dc, err)
	}
}

// What is written after 放弃修改, while that waits for its turn, stays.
// On most disks Welcome.md and welcome.md are one file. Saving the document
// under its old name would give the file that name back.
func TestGitOpenDocumentsGoByTheirNewNames(t *testing.T) {
	d := newGitDemo(t)
	if _, err := os.Lstat(filepath.Join(d.root, "WELCOME.md")); err != nil {
		t.Skip("this disk tells them apart")
	}
	sp := d.a.state.ActiveSpace()
	sp.Pin("Welcome.md", 0)
	d.show()
	d.a.open("Welcome.md")
	d.settle()
	d.a.open(gitDemoMinutes)
	d.settle()
	d.push()
	dir := t.TempDir()
	_, err := git.PlainClone(dir, false, &git.CloneOptions{URL: d.bare})
	d.must(err)
	for from, to := range map[string]string{"Welcome.md": "welcome.md", "Journal": "journal"} {
		d.must(os.Rename(filepath.Join(dir, from), filepath.Join(dir, "between")))
		d.must(os.Rename(filepath.Join(dir, "between"), filepath.Join(dir, to)))
	}
	_, err = spacegit.CommitAll(dir, "改了名字的大小写", "", "", "")
	d.must(err)
	_, err = spacegit.Push(t.Context(), dir, spacegit.RemoteConfig{Name: "origin"})
	d.must(err)
	d.a.gitPull()
	d.settle()
	want := strings.Replace(gitDemoMinutes, "Journal", "journal", 1)
	if d.a.doc == nil || d.a.doc.rel != want || d.a.residentDocument(sp.ID, "welcome.md") == nil || !sp.IsPinned("welcome.md") {
		t.Fatalf("open is %+v, pinned are %q", d.a.doc, sp.Pins)
	}
	d.a.doc.ed.Focus()
	d.tt.Frame()
	d.tt.Type("新写的")
	if !d.a.flush() {
		t.Fatal("not saved")
	}
	st, err := spacegit.Status(d.root)
	if d.must(err); len(st.Changes) != 1 || st.Changes[0].Path != want || !strings.Contains(d.read(want), "新写的") {
		t.Fatalf("changes: %+v", st.Changes)
	}
}

func TestGitWritingWhileADiscardWaits(t *testing.T) {
	d := newGitDemo(t)
	d.changes(2)
	d.show()
	release := d.held()
	d.a.gitDiscardFile(gitDemoMinutes)
	d.tt.Frame()
	end := d.a.doc.ed.Len()
	d.a.doc.ed.SetSelection(end, end)
	d.a.doc.ed.ReplaceText(nil, "点了放弃以后又写的话。")
	d.tt.Advance(2 * time.Second)
	d.tt.Frame()
	release()
	d.settle()
	if on := d.read(gitDemoMinutes); !strings.Contains(on, "又写的话") || !strings.Contains(d.a.doc.text(), "又写的话") {
		t.Fatalf("lost what was written: the file is %q", on)
	}
}

// A yes is about what the file held when the question came up.
func TestGitWritingWhileADiscardIsAsked(t *testing.T) {
	const later = "问了以后又写的话。"
	typed := func(d *gitDemo) {
		end := d.a.doc.ed.Len()
		d.a.doc.ed.SetSelection(end, end)
		d.a.doc.ed.ReplaceText(nil, later)
		d.tt.Advance(2 * time.Second)
		d.tt.Frame()
	}
	written := func(rel string) func(d *gitDemo) {
		return func(d *gitDemo) { d.write(rel, later) }
	}
	for name, test := range map[string]struct {
		rel           string
		manual        bool // nothing is saved by itself
		before, after func(d *gitDemo)
	}{
		"elsewhere":                {rel: gitDemoMinutes, after: written(gitDemoMinutes)},
		"in a new file":            {rel: gitDemoCheck, after: written(gitDemoCheck)},
		"in place of a deleted":    {rel: gitDemoOld, after: written(gitDemoOld)},
		"in its document":          {rel: gitDemoMinutes, after: typed},
		"in its document, unsaved": {rel: gitDemoMinutes, manual: true, after: typed},
		"before, and saved":        {rel: gitDemoMinutes, before: typed},
		"before, and unsaved":      {rel: gitDemoMinutes, manual: true, before: typed},
	} {
		t.Run(name, func(t *testing.T) {
			d := newGitDemo(t)
			d.a.trashFile = os.Remove
			d.a.prefs.NoAutosave = test.manual
			d.changes(4)
			d.show()
			if test.before != nil {
				test.before(d)
			}
			d.menu(test.rel)
			d.press("放弃改动…")
			if test.after != nil {
				test.after(d)
			}
			d.must(d.tt.Click("放弃改动"))
			if test.after == nil {
				if !d.soon("已放弃「周会纪要」的改动") {
					t.Fatalf("told %q", d.tt.Texts())
				}
				if d.settle(); d.read(test.rel) != gitDemoMinutesV1 || len(d.deleted()) != 1 {
					t.Fatalf("the file has %q, and 最近删除 %+v", d.read(test.rel), d.deleted())
				}
				return
			}
			if !d.soon("「" + gitFileName(test.rel) + "」刚刚又改过，没有放弃它的改动。") {
				t.Errorf("told %q", d.tt.Texts())
			}
			d.settle()
			if has := d.exists(test.rel) && strings.Contains(d.read(test.rel), later); has == test.manual || len(d.deleted()) != 0 {
				t.Fatalf("the file has it: %v, and 最近删除 %+v", has, d.deleted())
			}
			if test.manual && !strings.Contains(d.a.doc.text(), later) {
				t.Fatalf("the document has %q", d.a.doc.text())
			}
		})
	}
}

// A new file that another program has open stays, and the reason is told without
// its path.
func TestGitDiscardOfAFileInUse(t *testing.T) {
	d := newGitDemo(t)
	d.a.trashFile = func(p string) error { return &fs.PathError{Op: "remove", Path: p, Err: errors.New("busy")} }
	d.changes(4)
	d.show()
	d.menu(gitDemoCheck)
	d.press("放弃改动…")
	d.must(d.tt.Click("放弃改动"))
	if !d.soon("将 " + gitDemoCheck + " 移到废纸篓失败。busy") {
		t.Errorf("told %q", d.tt.Texts())
	}
	if d.settle(); !d.exists(gitDemoCheck) || len(d.deleted()) != 0 {
		t.Fatalf("the file is there: %v, and 最近删除 %+v", d.exists(gitDemoCheck), d.deleted())
	}
}

// Without autosave Git gets what was written in the documents of its space, and
// those of another one stay unsaved.
func TestGitSavesOnlyItsSpace(t *testing.T) {
	for name, do := range map[string]func(d *gitDemo){
		"commit": func(d *gitDemo) { d.a.gitSubmitCommit() },
		"pull":   func(d *gitDemo) { d.a.gitPull() },
		"rewind": func(d *gitDemo) { d.a.gitRewind(d.at("更新灰度范围"), ui.Element{}) },
		"switch": func(d *gitDemo) { d.a.gitSwitchBranch("checkpoint-2") },
	} {
		t.Run(name, func(t *testing.T) {
			d := newGitDemo(t)
			home, other := d.a.state.ActiveSpace(), d.another("别处")
			d.a.prefs.NoAutosave = true
			d.visit(other)
			d.a.togglePin(other, "别处 的草稿.md")
			d.a.open("别处 的草稿.md")
			d.settle()
			draft := d.a.doc
			draft.ed.ReplaceText(nil, "没有保存。")
			d.visit(home)
			d.a.open(gitDemoMinutes)
			d.show()
			d.a.doc.ed.ReplaceText(nil, "要提交的话。")
			d.a.gitPanel.commitMsg = "改了纪要"
			do(d)
			d.settle()
			if text, err := os.ReadFile(draft.fullPath()); err != nil || strings.Contains(string(text), "没有保存。") {
				t.Errorf("the other space has %q, %v", text, err)
			}
			if !draft.hasUnsavedChanges() || !strings.Contains(draft.text(), "没有保存。") {
				t.Error("what was written there is gone")
			}
			if !strings.Contains(d.read(gitDemoMinutes), "要提交的话。") {
				t.Errorf("Git has %q", d.read(gitDemoMinutes))
			}
		})
	}
}

// A comment that waits to be saved does not hide that the file changed.
func TestGitDiscardWithACommentToSave(t *testing.T) {
	d := newGitDemo(t)
	d.a.prefs.NoAutosave = true
	d.changes(2)
	d.show()
	d.a.doc.ed.SetSelection(0, 0)
	d.a.doc.ed.ReplaceText(nil, "新")
	addInlineTestNote(t, d.a, 0, 0, 2)
	d.a.doc.ed.Engine.Undo()
	if doc := d.a.doc; doc.rel != gitDemoMinutes || doc.dirty() || !doc.hasUnsavedChanges() {
		t.Fatalf("%q, dirty %v, unsaved %v", doc.rel, doc.dirty(), doc.hasUnsavedChanges())
	}
	d.menu(gitDemoMinutes)
	d.press("放弃改动…")
	d.write(gitDemoMinutes, "别的程序写的。\n")
	d.must(d.tt.Click("放弃改动"))
	if !d.soon("「周会纪要」刚刚又改过，没有放弃它的改动。") {
		t.Errorf("told %q", d.tt.Texts())
	}
	if d.settle(); d.read(gitDemoMinutes) != "别的程序写的。\n" || len(d.deleted()) != 0 {
		t.Fatalf("the file has %q, and 最近删除 %+v", d.read(gitDemoMinutes), d.deleted())
	}
}

// The Markdown of an .arcmd document does not tell all that it holds.
func TestGitStampOfAnArcmdDocument(t *testing.T) {
	const rel = "旧的.arcmd"
	d := newGitDemo(t)
	d.a.prefs.NoAutosave = true
	old, err := editor.ImportMarkdown("# 标题\n\n## 小节\n\n正文\n").Encode()
	d.must(err)
	d.write(rel, old)
	d.a.refreshTree()
	d.a.open(rel)
	d.tt.Frame()
	d.a.doc.ed.SetSelection(0, 0)
	d.a.doc.ed.ReplaceText(nil, "新")
	was := d.a.gitStamp(d.a.state.ActiveSpace(), rel)
	d.a.doc.ed.Engine.ToggleFold(d.a.doc.ed.Doc.Blocks[1].ID)
	if text := d.a.doc.ed.Doc.Blocks[1]; !text.Folded || d.a.gitStamp(d.a.state.ActiveSpace(), rel) == was {
		t.Fatalf("folded %v, and nothing changed", text.Folded)
	}
}

// The question about a branch comes after its commits are counted. By then
// something else may be going on.
func TestGitLateQuestionAboutABranch(t *testing.T) {
	const asks = "删除分支 checkpoint-2？"
	for name, test := range map[string]struct {
		meanwhile func(d *gitDemo)
		asked     bool
	}{
		"nothing": {func(*gitDemo) {}, true},
		"closed":  {func(d *gitDemo) { d.a.closeGitPanel() }, false},
		"another": {func(d *gitDemo) { d.a.gitAskDiscard(gitDemoMinutes, ui.Element{}) }, false},
		"switched": {func(d *gitDemo) {
			_, err := spacegit.SwitchBranch(d.root, "checkpoint-2")
			d.must(err)
			d.a.refreshGitPanel()
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			d := newGitDemo(t)
			d.named()
			if name == "another" {
				d.changes(2)
			}
			d.show()
			var counted func()
			d.a.gitPanel.background = func(work func() func()) {
				counted = work()
				d.a.gitPanel.background = nil
			}
			d.a.gitAskDelete("checkpoint-2")
			test.meanwhile(d)
			d.settle()
			open, before := d.a.sideOpen(), d.a.gitPanel.question
			counted()
			d.settle()
			if d.tt.HasText(asks) != test.asked || d.a.sideOpen() != open || !test.asked && d.a.gitPanel.question != before {
				t.Fatalf("asked %v, open %v and before %v, %q", d.tt.HasText(asks), d.a.sideOpen(), open, d.tt.Texts())
			}
		})
	}
}

// A file that waits for its title is discarded under the name it has. What is
// not saved yet goes along.
func TestGitDiscardOfAnUntitledFile(t *testing.T) {
	const rel, titled = untitled + ".md", "只是草稿.md"
	for _, committed := range []bool{false, true} {
		t.Run(fmt.Sprint("committed ", committed), func(t *testing.T) {
			d := newGitDemo(t)
			d.a.trashFile = os.Remove
			d.a.prefs.NoAutosave = true
			d.a.newDoc("")
			was := d.read(rel)
			if committed {
				d.commit("空的文档", "", "林夏", d.now)
			}
			write := func(at int, text string) {
				d.a.doc.ed.SetSelection(at, at)
				d.a.doc.ed.ReplaceText(nil, text)
				d.tt.Frame()
			}
			write(0, "\n已经保存的话。")
			d.a.saveNow()
			write(0, "只是草稿")
			d.a.openGitPanel()
			d.settle()
			d.menu(rel)
			d.press("放弃改动…")
			d.press("放弃改动")
			if d.exists(titled) || d.exists(rel) != committed || committed && d.read(rel) != was {
				t.Fatalf("there are %q", d.names())
			}
			d.has("已放弃「未命名」的改动")
			if items := d.deleted(); len(items) != 1 || items[0].Path != rel {
				t.Fatalf("最近删除 has %+v", items)
			}
			d.press("撤销")
			for _, name := range d.names() {
				if text := d.read(name); (name == rel || name == titled) && strings.Contains(text, "只是草稿") && strings.Contains(text, "已经保存的话。") {
					return
				}
			}
			t.Fatalf("expected the draft back, there are %q", d.names())
		})
	}
}

// A document gets its name from its title after Git is done with the files.
func TestGitWorksBeforeATitleNamesTheFile(t *testing.T) {
	d := newGitDemo(t)
	d.changes(2)
	d.show()
	d.a.newDoc("")
	d.settle()
	release := d.held()
	d.a.gitDiscardFile(gitDemoMinutes)
	d.a.doc.ed.SetSelection(0, 0)
	d.a.doc.ed.ReplaceText(nil, "新的想法")
	saveSettle(d.tt)
	if !d.exists(untitled+".md") || !strings.Contains(d.read(untitled+".md"), "新的想法") {
		t.Fatalf("there are %q", d.names())
	}
	release()
	d.settle()
	if !d.exists("新的想法.md") || d.exists(untitled+".md") || d.a.doc.rel != "新的想法.md" || d.read(gitDemoMinutes) != gitDemoMinutesV1 {
		t.Fatalf("there are %q, open is %q", d.names(), d.a.doc.rel)
	}
}

// names are the files in the space.
func (d *gitDemo) names() []string {
	d.t.Helper()
	list, err := os.ReadDir(d.root)
	d.must(err)
	var names []string
	for _, e := range list {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

// A new file goes once Git can do without it, and else stays as it is.
func TestGitDiscardOfANewFileAsksGitFirst(t *testing.T) {
	for name, test := range map[string]struct {
		change func(d *gitDemo)
		why    string
	}{
		"Git cannot be told": {func(d *gitDemo) {
			index := filepath.Join(d.root, ".git", "index")
			d.must(os.Rename(index, index+".away"))
			d.must(os.Mkdir(index, 0o755))
		}, "放弃「发布清单」的改动失败。"},
		"committed elsewhere": {func(d *gitDemo) {
			d.commit("在别处提交", "", "林夏", d.now)
		}, "放弃「发布清单」的改动失败。另一个 Git 程序刚刚在这个分支上提交过。请再试一次。"},
	} {
		t.Run(name, func(t *testing.T) {
			d := newGitDemo(t)
			d.a.trashFile = os.Remove
			d.changes(3)
			d.show()
			sp := d.a.state.ActiveSpace()
			d.a.togglePin(sp, gitDemoCheck)
			text := d.read(gitDemoCheck)
			test.change(d)
			d.a.gitDiscardFile(gitDemoCheck)
			if !d.soon(test.why) {
				t.Errorf("told %q", d.tt.Texts())
			}
			d.settle()
			if !d.exists(gitDemoCheck) || d.read(gitDemoCheck) != text || !inPins(sp, gitDemoCheck) || len(d.deleted()) != 0 {
				t.Fatalf("there: %v, pins: %q, deleted: %+v", d.exists(gitDemoCheck), sp.Pins, d.deleted())
			}
		})
	}
}

// The pictures of a new document go with it, and what the panel shows follows,
// also when the space was left meanwhile.
func TestGitDiscardOfANewFileIsShown(t *testing.T) {
	for _, away := range []bool{false, true} {
		t.Run(fmt.Sprint("away ", away), func(t *testing.T) {
			d := newGitDemo(t)
			d.a.trashFile = os.RemoveAll
			d.changes(2)
			d.write("稿子.md", "# 稿子\n\n![图](稿子.assets/图.png)\n")
			d.write("稿子.assets/图.png", "\x89PNG\r\n")
			d.a.refreshTree()
			d.show()
			if _, ok := d.a.gitChange("稿子.assets/图.png"); !ok {
				t.Fatalf("changes: %+v", d.a.gitPanel.snap.Changes)
			}
			release := d.held()
			d.a.gitDiscardFile("稿子.md")
			if away {
				here := d.a.state.ActiveSpace()
				d.visit(d.another("别的"))
				d.visit(here)
			}
			release()
			d.settle()
			p := &d.a.gitPanel
			added, removed := 0, 0
			for _, ch := range p.snap.Changes {
				added, removed = added+ch.Added, removed+ch.Removed
			}
			if len(p.snap.Changes) != 2 || p.snap.TotalAdded != added || p.snap.TotalRemoved != removed {
				t.Errorf("%d and %d lines of %+v", p.snap.TotalAdded, p.snap.TotalRemoved, p.snap.Changes)
			}
			if d.exists("稿子.md") || d.exists("稿子.assets") {
				t.Errorf("there are %q", d.names())
			}
			if slices.Contains(d.tt.Texts(), "稿子") {
				t.Errorf("it still shows: %q", d.tt.Texts())
			}
		})
	}
}

// 撤销 is about the version the changes were discarded in.
func TestGitUndoOfADiscardEnds(t *testing.T) {
	d := newGitDemo(t)
	d.changes(2)
	d.show()
	d.a.gitDiscardFile(gitDemoMinutes)
	if !d.soon("撤销") {
		t.Fatalf("it cannot be taken back: %q", d.tt.Texts())
	}
	d.a.gitPanel.branchName = "想法"
	d.a.gitCreateBranch()
	for range 6 {
		d.tt.Frame()
	}
	d.lacks("撤销")
	if d.settle(); d.a.gitPanel.snap.Branch != "想法" || d.read(gitDemoMinutes) != gitDemoMinutesV1 {
		t.Fatalf("on %s the file has %q", d.a.gitPanel.snap.Branch, d.read(gitDemoMinutes))
	}
}

func TestGitRemoteSettingsGoToTheirSpace(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	first := d.a.state.ActiveSpace()
	d.a.openGitRemoteModal()
	d.settle()
	other := d.another("工作")
	d.visit(other)
	d.a.gitPanel.remote.url = d.bare
	d.a.submitGitRemote()
	d.settle()
	if snap, err := spacegit.Status(other.Root); err != nil || snap.RemoteURL != "" {
		t.Fatalf("the address went to the other space: %q %v", snap.RemoteURL, err)
	}
	if snap, err := spacegit.Status(first.Root); err != nil || snap.RemoteURL != d.bare {
		t.Fatalf("expected it at its own space, got %q %v", snap.RemoteURL, err)
	}
}

// Saving waits for what is under way in the repository.
func TestGitRemoteSettingsAreSavedBehind(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	config := filepath.Join(d.root, ".git", "config")
	good := d.read(".git/config")
	save := func(url string) (release func()) {
		t.Helper()
		d.a.openGitRemoteModal()
		d.settle()
		d.a.gitPanel.remote.url = url
		d.a.modelChanged()
		release = d.held()
		d.must(d.tt.Click("保存"))
		d.tt.Frame()
		if !d.a.gitPanel.remote.open || !d.soon("正在保存…") || d.read(".git/config") != good {
			t.Fatalf("open %v, told %q", d.a.gitPanel.remote.open, d.tt.Texts())
		}
		return release
	}
	release := save("https://example.com/a.git")
	release()
	d.settle()
	if snap := d.a.gitPanel.snap; d.a.gitPanel.remote.open || snap.RemoteURL != "https://example.com/a.git" {
		t.Fatalf("open %v, the remote is %q", d.a.gitPanel.remote.open, snap.RemoteURL)
	}

	good = d.read(".git/config")
	release = save("https://example.com/b.git")
	d.must(os.Remove(config))
	release()
	d.tt.Frame()
	if rm := &d.a.gitPanel.remote; !rm.open || rm.saving || rm.testOK || rm.testMsg == "" {
		t.Fatalf("open %v, saving %v, told %q", rm.open, rm.saving, rm.testMsg)
	}
	d.must(os.WriteFile(config, []byte(good), 0o644))
	d.press("保存")
	if snap := d.a.gitPanel.snap; d.a.gitPanel.remote.open || snap.RemoteURL != "https://example.com/b.git" {
		t.Fatalf("open %v, the remote is %q", d.a.gitPanel.remote.open, snap.RemoteURL)
	}

	good = d.read(".git/config")
	release = save("https://example.com/c.git")
	d.a.closeGitRemoteModal()
	d.must(os.Remove(config))
	release()
	if !d.soon("远端设置没有保存。") {
		t.Fatalf("told %q", d.tt.Texts())
	}
}

// Of two saves that wait for the repository the later one counts, whichever
// gets there first.
func TestGitRemoteSettingsSavedTwice(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	p := &d.a.gitPanel
	background := p.background
	var waits []func() func()
	for _, word := range []string{"first", "second"} {
		d.a.openGitRemoteModal()
		p.remote.url, p.remote.authType, p.remote.token = "https://example.com/"+word+".git", spacegit.AuthHTTPSToken, word
		p.background = func(work func() func()) { waits = append(waits, work) }
		d.a.submitGitRemote()
		d.a.closeGitRemoteModal()
		p.background = background
	}
	for _, work := range slices.Backward(waits) {
		work()()
	}
	d.settle()
	if cfg := d.a.loadGitRemoteConfig(d.a.state.ActiveSpace()); cfg.URL != "https://example.com/second.git" || cfg.Token != "second" {
		t.Fatalf("it has the address %q and the token of the %s", cfg.URL, cfg.Token)
	}
}

// gitSignIn lists what is kept to sign in with for a space.
func (d *gitDemo) gitSignIn(id string) (kinds []string) {
	d.t.Helper()
	files, err := filepath.Glob(filepath.Join(d.a.gitSecrets().Dir, gitSecretKey(id, "*")))
	d.must(err)
	for _, f := range files {
		kinds = append(kinds, strings.TrimPrefix(filepath.Base(f), gitSecretKey(id, "")))
	}
	return kinds
}

// A token or a passphrase that is no longer used does not stay on the disk.
func TestGitRemoteKeepsOnlyTheSignInInUse(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	id := d.a.state.ActiveSpace().ID
	d.a.openGitRemoteModal()
	d.settle()
	d.press("访问令牌")
	d.a.gitPanel.remote.url = d.bare
	d.a.gitPanel.remote.username, d.a.gitPanel.remote.token = "linxia", "secret-token"
	d.press("保存")
	if got := d.gitSignIn(id); !slices.Equal(got, []string{"auth", "remote-url", "token", "user"}) {
		t.Fatalf("with a token it keeps %q", got)
	}
	d.a.openGitRemoteModal()
	d.settle()
	d.press("SSH 密钥")
	d.a.gitPanel.remote.sshKeyPath, d.a.gitPanel.remote.sshPass = "id_test", "secret-pass"
	d.press("保存")
	if got := d.gitSignIn(id); !slices.Equal(got, []string{"auth", "remote-url", "ssh-pass", "ssh-path"}) {
		t.Fatalf("with a key it keeps %q", got)
	}
	d.a.openGitRemoteModal()
	d.settle()
	d.press("不用登录")
	d.press("保存")
	if got := d.gitSignIn(id); !slices.Equal(got, []string{"auth", "remote-url"}) {
		t.Fatalf("without signing in it keeps %q", got)
	}
}

// What a space signed in with goes with it, also when its settings are still
// being saved.
func TestGitRemovedSpaceForgetsTheSignIn(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	first := d.a.state.ActiveSpace().ID
	save := func(id string) {
		d.a.gitPanel.remote = gitRemoteModalState{
			open: true, spaceID: id, url: d.bare, authType: spacegit.AuthHTTPSToken, username: "linxia", token: "secret-token",
			tests: d.a.gitPanel.remote.tests,
		}
		d.a.submitGitRemote()
	}
	save(first)
	ctl, menu, late := d.another("一"), d.another("二"), d.another("三")
	for _, sp := range []*space.Space{ctl, menu} {
		save(sp.ID)
		if len(d.gitSignIn(sp.ID)) == 0 {
			t.Fatal("nothing was saved")
		}
	}
	_, err := d.a.ctlSpaceRemove([]byte(`{"space":"` + ctl.ID + `"}`))
	d.must(err)
	d.a.removeSpace(menu.ID)

	background := d.a.gitPanel.background
	var waits []func() func()
	d.a.gitPanel.background = func(work func() func()) { waits = append(waits, work) }
	save(late.ID)
	d.a.removeSpace(late.ID)
	d.a.gitPanel.background = background
	for _, work := range slices.Backward(waits) {
		work()()
	}
	d.settle()

	for _, sp := range []*space.Space{ctl, menu, late} {
		if got := d.gitSignIn(sp.ID); d.a.state.Get(sp.ID) != nil || len(got) != 0 {
			t.Errorf("%s is gone, %q are not", sp.Name, got)
		}
	}
	if got := d.gitSignIn(first); !slices.Contains(got, "token") {
		t.Errorf("the other space has only %q", got)
	}
}

func TestGitRemoteTestEndsInAnotherSpace(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	d.a.openGitRemoteModal()
	d.settle()
	release := d.held()
	d.must(d.tt.Click("测试连接"))
	d.tt.Frame()
	d.visit(d.another("工作"))
	release()
	d.settle()
	if rm := &d.a.gitPanel.remote; rm.testing || !rm.testOK {
		t.Fatalf("testing %v, told %q", rm.testing, rm.testMsg)
	}
}

// A name nobody chose is not written into the repository.
func TestGitRemoteSettingsLeaveTheAuthorAlone(t *testing.T) {
	d := newGitSpace(t)
	d.must(spacegit.Init(d.root))
	d.show()
	d.a.openGitRemoteModal()
	d.settle()
	d.press("保存")
	b, err := os.ReadFile(filepath.Join(d.root, ".git", "config"))
	d.must(err)
	if strings.Contains(string(b), "[user]") {
		t.Fatalf("an author nobody chose was written: %s", b)
	}
}

// The dialog starts with the name the user has set for Git. Only what is
// changed there becomes the repository's own.
func TestGitRemoteSettingsKnowTheUser(t *testing.T) {
	d := newGitSpace(t)
	d.must(os.WriteFile(filepath.Join(d.home, ".gitconfig"), []byte("[user]\n\tname = Lin Xia\n\temail = lin@e.com\n"), 0o644))
	d.must(spacegit.Init(d.root))
	d.show()
	if commits := d.a.gitPanel.timeline.Nodes; len(commits) != 1 || commits[0].Author != "Lin Xia" {
		t.Fatalf("commits: %+v", commits)
	}
	rm := &d.a.gitPanel.remote
	for _, step := range []struct {
		change              func()
		name, email         string // what the dialog shows then
		wantName, wantEmail string // what the repository has then
	}{
		{func() {}, "Lin Xia", "lin@e.com", "", ""},
		{func() { rm.authorName = "Xia" }, "Xia", "lin@e.com", "Xia", ""},
		{func() { rm.authorEmail = "xia@firm.com" }, "Xia", "xia@firm.com", "Xia", "xia@firm.com"},
		{func() { rm.authorName = "" }, "Lin Xia", "xia@firm.com", "", "xia@firm.com"},
		{func() { rm.authorEmail = " " }, "Lin Xia", "lin@e.com", "", ""},
	} {
		d.a.openGitRemoteModal()
		d.settle()
		step.change()
		d.a.modelChanged()
		d.settle()
		// An empty field says whose name counts.
		if field, _ := d.tt.AccessByRole(ui.RoleTextField, "提交时的名字"); field.Value != rm.authorName || field.Placeholder != "Lin Xia" {
			t.Fatalf("the field has %q, else %q", field.Value, field.Placeholder)
		}
		d.press("保存")
		if name, email := spacegit.OwnAuthor(d.root); name != step.wantName || email != step.wantEmail {
			t.Fatalf("the repository has %q, %q, want %q, %q", name, email, step.wantName, step.wantEmail)
		}
		d.a.openGitRemoteModal()
		d.settle()
		if rm.authorName != step.name || rm.authorEmail != step.email {
			t.Fatalf("the dialog has %q, %q, want %q, %q", rm.authorName, rm.authorEmail, step.name, step.email)
		}
		d.press("取消")
	}
}

// Settings that could not be kept say so instead of closing.
func TestGitRemoteSettingsThatCannotBeKept(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	d.a.openGitRemoteModal()
	d.settle()
	dir := filepath.Join(filepath.Dir(d.a.bin.Dir), "credentials")
	d.must(os.RemoveAll(dir))
	d.must(os.WriteFile(dir, []byte("in the way"), 0o644))
	d.press("保存")
	if rm := &d.a.gitPanel.remote; !rm.open || rm.testOK || rm.testMsg == "" {
		t.Fatalf("expected it to say what went wrong, got open %v, %q", rm.open, rm.testMsg)
	}
}

func TestGitKeepsTheMessageOfTheNextCommit(t *testing.T) {
	d := newGitDemo(t)
	d.changes(3)
	d.show()
	d.fill("提交说明", "第一次")
	release := d.held()
	d.must(d.tt.Click("提交"))
	d.tt.Frame()
	d.a.gitPanel.commitMsg = "下一次"
	release()
	if p := &d.a.gitPanel; p.commitMsg != "下一次" || p.timeline.Nodes[len(p.timeline.Nodes)-1].Title != "第一次" {
		t.Fatalf("the message is %q after %q", p.commitMsg, d.titles())
	}
}

func TestGitNewBranchLeavesTheCaretInTheDocument(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	d.a.openBranchCard()
	d.settle()
	d.fill("分支名", "草稿")
	release := d.held()
	d.must(d.tt.Click("创建并切换"))
	d.tt.Frame()
	at := d.paper().Center()
	d.tt.ClickAt(ui.Point{X: at.X, Y: at.Y - 100})
	d.tt.Type("正在写")
	was := d.a.doc.text()
	release()
	if d.tt.Type("接着写"); d.a.gitPanel.snap.Branch != "草稿" || d.a.doc.text() == was {
		t.Fatalf("on %q, what was typed on went nowhere", d.a.gitPanel.snap.Branch)
	}
}

// A pinned document stays open behind the one that shows.
func TestGitSaysNothingOfADocumentBehind(t *testing.T) {
	const rel = "访谈提纲.md"
	for name, test := range map[string]struct {
		open func(d *gitDemo)
		told bool
	}{
		"behind": {func(d *gitDemo) { d.a.open(rel); d.settle(); d.a.open(gitDemoMinutes) }, false},
		"shown":  {func(d *gitDemo) { d.a.open(rel) }, true},
		"in a window": {func(d *gitDemo) {
			d.a.newWindow = func(string, func(), func() bool) windowHandle { return &fakeWindow{} }
			d.a.openInWindow(d.a.state.ActiveSpace(), rel)
		}, true},
	} {
		d := newGitDemo(t)
		d.write(rel, gitLines("访谈提纲", 5))
		d.commit("新文档", "", "林夏", d.now)
		d.show()
		d.a.state.ActiveSpace().Pin(rel, 0)
		test.open(d)
		d.settle()
		if d.a.residentDocument(d.a.state.Active, rel) == nil {
			t.Fatalf("%s: it is not open", name)
		}
		d.a.gitRewind(d.at("更新灰度范围"), ui.Element{})
		if told := d.soon("「访谈提纲」不在现在这个版本里。"); told != test.told {
			t.Errorf("%s: told %v", name, told)
		}
	}
}

// A push changes no files, so a document that goes during one is gone.
func TestGitDocumentDeletedDuringAPush(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	d.a.open(gitDemoIdeas)
	d.settle()
	release := d.held()
	d.a.gitPush()
	d.must(os.Remove(filepath.Join(d.root, filepath.FromSlash(gitDemoIdeas))))
	d.a.withDocument(d.a.doc, d.a.checkDisk)
	if !d.soon("「Ideas」已被移动或删除。") {
		t.Fatalf("told %v", d.tt.Texts())
	}
	release()
}

func TestGitQuestionGoesWithThePanel(t *testing.T) {
	d := newGitDemo(t)
	d.changes(3)
	d.show()
	d.a.closeGitPanel()
	d.settle()
	d.tt.Advance(time.Minute)
	d.tt.Frame()
	rest := d.tt.Timers()
	d.a.gitPull()
	d.tt.Frame()
	d.tt.Frame()
	if d.a.gitPanel.question == nil {
		t.Fatal("nothing was asked")
	}
	d.a.toggleFocus()
	d.settle()
	d.tt.Advance(time.Minute)
	d.tt.Frame()
	if d.a.gitPanel.question != nil || d.tt.Timers() > rest {
		t.Fatalf("still asks: %v, %d timers after %d", d.a.gitPanel.question != nil, d.tt.Timers(), rest)
	}
}

// The panel is made anew for another theme. Made anew while it opens, it shows
// the question, and what waited for the panel before does so no longer.
func TestGitQuestionMeetsAnotherTheme(t *testing.T) {
	timers := func(dark bool) int {
		d := newGitDemo(t)
		d.changes(3)
		d.show()
		d.a.closeGitPanel()
		d.settle()
		d.a.gitPull()
		d.tt.Frame()
		d.tt.Frame()
		if d.tt.HasText("先提交现在的 3 个改动？") {
			t.Fatal("the question did not wait for the panel")
		}
		d.tt.SetDark(dark)
		d.settle()
		if !d.tt.HasText("先提交现在的 3 个改动？") {
			t.Fatalf("dark %v: the question is not shown", dark)
		}
		return d.tt.Timers()
	}
	if light, dark := timers(false), timers(true); dark != light {
		t.Fatalf("%d timers run after the theme changed, %d without that", dark, light)
	}
}

// Nothing is left of a document with the last branch that had it.
func TestGitDeletedBranchTakesRecordsAlong(t *testing.T) {
	t.Run("at once", func(t *testing.T) { deletedBranchTakesRecordsAlong(t, false) })
	t.Run("from another space", func(t *testing.T) { deletedBranchTakesRecordsAlong(t, true) })
}

func deletedBranchTakesRecordsAlong(t *testing.T, left bool) {
	d := newGitDemo(t)
	const locked, noted = "访谈提纲.md", "采购清单.md"
	d.write(locked, gitLines("访谈提纲", 5))
	d.write(noted, gitLines("采购清单", 5))
	d.commit("两篇新文档", "", "林夏", d.now)
	d.show()
	sp := d.a.state.ActiveSpace()
	sp.SetReadOnly(locked, true)
	sp.SetReadOnly(gitDemoMinutes, true)
	sp.Pin(locked, 0)
	sp.Pin(gitDemoMinutes, 1)
	_, err := comments.Update(sp.Root, noted, 0, func(dc *comments.DocumentComments) error {
		dc.Threads = append(dc.Threads, comments.Thread{ID: comments.NewID(), Status: comments.StatusOpen, CreatedAt: d.now, UpdatedAt: d.now,
			Replies: []comments.Reply{{ID: comments.NewID(), Author: "周远", Body: "这个问题要改一下", CreatedAt: d.now, UpdatedAt: d.now}}})
		return nil
	})
	d.must(err)
	records := func() [5]bool {
		dc, err := comments.Load(sp.Root, noted)
		d.must(err)
		return [5]bool{sp.IsReadOnly(locked), len(dc.Threads) > 0, sp.IsPinned(locked), sp.IsReadOnly(gitDemoMinutes), sp.IsPinned(gitDemoMinutes)}
	}
	d.a.gitRewind(d.at("更新灰度范围"), ui.Element{})
	settleGit(d.tt)
	if got := records(); d.exists(locked) || got != [5]bool{true, true, true, true, true} {
		t.Fatalf("in the older version: %v", got)
	}
	d.a.gitAskDelete("main")
	d.settle()
	if left {
		release := d.held()
		d.click("删除")
		d.visit(d.another("工作"))
		release()
		if got := records(); got[0] || got[1] {
			t.Fatalf("locked and noted after the end: %v", got)
		}
		d.visit(sp)
	} else {
		d.click("删除")
		settleGit(d.tt)
	}
	if got := records(); got != [5]bool{false, false, false, true, true} {
		t.Fatalf("without the branch: %v", got)
	}
}

func TestGitCommandIsNotRunLater(t *testing.T) {
	d := newGitDemo(t)
	d.push()
	d.someone("Welcome.md", "他们加的一行。\n", "他们的提交")
	index := filepath.Join(d.root, ".git", "index")
	good, err := os.ReadFile(index)
	d.must(err)
	d.must(os.WriteFile(index, []byte("not an index"), 0o644))
	d.a.refreshTree()
	d.a.open(gitDemoMinutes)
	d.settle()
	d.a.gitCommand(d.a.gitPull)
	settleGit(d.tt)
	if d.a.gitPanel.loadErr == "" {
		t.Fatal("it can be read")
	}
	d.must(os.WriteFile(index, good, 0o644))
	d.a.onGitSpaceChanged(d.a.state.Active)
	settleGit(d.tt)
	settleGit(d.tt)
	if d.a.gitPanel.loadErr != "" || strings.Contains(d.read("Welcome.md"), "他们加的一行") {
		t.Fatalf("pulled by itself, or still not read: %q", d.a.gitPanel.loadErr)
	}
}

func TestGitDiscardOfALargeFile(t *testing.T) {
	d := newGitDemo(t)
	const rel = "录像.bin"
	full := filepath.Join(d.root, rel)
	d.must(os.WriteFile(full, []byte("small\n"), 0o644))
	d.commit("一段录像", "", "林夏", d.now)
	d.must(os.Truncate(full, trashbin.MaxSize+1))
	d.show()
	d.a.gitDiscardFile(rel)
	if !d.soon("没有放弃「录像.bin」的改动，因为现在的内容留不下副本。「录像.bin」超过 200 MB，「最近删除」不保留这么大的副本。") {
		t.Fatalf("told %q", d.tt.Texts())
	}
	if info, err := os.Stat(full); err != nil || info.Size() <= trashbin.MaxSize {
		t.Fatalf("the file: %v, %v", info, err)
	}
}

// The list has room for sixty versions, and the commit made first takes one.
func TestGitGoesBackToTheOldestShown(t *testing.T) {
	d := newGitDemo(t)
	for i := range 80 {
		d.add(gitDemoIdeas, fmt.Sprintf("第 %d 次。\n", i))
		d.commit(fmt.Sprintf("提交 %d", i), "", "林夏", d.now.Add(time.Duration(i)*time.Minute))
	}
	d.write("新的.md", "# 新的\n")
	d.show()
	oldest := slices.MinFunc(d.a.gitPanel.timeline.Nodes, func(a, b spacegit.CommitNode) int { return a.When.Compare(b.When) })
	d.a.gitRewind(oldest.Hash, ui.Element{})
	d.settle()
	d.press("提交并回到这个版本")
	settleGit(d.tt)
	if p := &d.a.gitPanel; p.snap.HeadHash != oldest.Hash {
		t.Fatalf("on %q at %s, want %s", p.snap.Branch, p.snap.HeadHash, oldest.Hash)
	}
}

// Reading a large repository at the end of an operation takes a while, in
// which files change too.
func TestGitReadsWhatChangedAtTheEnd(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	d.a.gitPanel.background = func(work func() func()) {
		done := work()
		d.write("刚刚写的.md", "# 刚刚写的\n")
		d.a.refreshGitState(true)
		d.a.gitPanel.background = nil
		done()
	}
	d.a.gitRewind(d.at("更新灰度范围"), ui.Element{})
	settleGit(d.tt)
	if _, ok := d.a.gitChange("刚刚写的.md"); !ok {
		t.Fatalf("changes: %+v", d.a.gitPanel.snap.Changes)
	}
}

// The panel follows the space to another folder.
func TestGitPanelOfASpaceWithAnotherFolder(t *testing.T) {
	d := newGitDemo(t)
	d.show()
	id, root := d.a.state.ActiveSpace().ID, d.root
	if !d.a.applySpaceFolderRelocation(id, t.TempDir()) {
		t.Fatalf("setup: %q", d.a.notices)
	}
	d.settle()
	d.has("开启 Git")
	d.lacks("检查点")
	if !d.a.applySpaceFolderRelocation(id, root) {
		t.Fatalf("setup: %q", d.a.notices)
	}
	d.settle()
	d.has("检查点", "推送")
	d.lacks("开启 Git")
}
