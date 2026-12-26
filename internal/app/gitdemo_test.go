package app

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/egoist/mygo/ui"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// gitDemo is a space with a history as the design of the panel shows it: a
// branch left behind, commits that are not pushed, and changes. The time of
// day is fixed, and the remote is an empty repository on this machine.
type gitDemo struct {
	t    *testing.T
	a    *App
	tt   *ui.Tester
	root string
	home string // of a user who has set nothing for Git
	bare string
	now  time.Time
}

const (
	gitDemoMinutes = "Journal/周会纪要.md"
	gitDemoIdeas   = "Journal/Ideas.md"
	gitDemoRoadmap = "Q4 产品路线图.md"
	gitDemoCheck   = "发布清单.md"
	gitDemoOld     = "旧版路线图草稿.md"
	gitDemoPicture = "首页截图.png"
	gitDemoURL     = "https://example.com/linxia/notes.git"
)

func writeGitTestDoc(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitLines(first string, n int) string {
	var b strings.Builder
	b.WriteString("# " + first + "\n")
	for i := range n - 1 {
		b.WriteString("第 " + string(rune('一'+i)) + " 条内容。\n")
	}
	return b.String()
}

var gitDemoMinutesV1 = `# 周会纪要

## 本周进展

桌面端完成了两轮回归测试，剩下 12 个问题。周四前把安装包发给内测用户，收集启动速度和同步稳定性的反馈。

## 决定

- 十月第三周开始灰度，先覆盖 10% 的用户。
- 灰度期间暂停其他功能发布。

## 待办

- [ ] 补充升级失败时的回退步骤
`

var gitDemoMinutesV2 = `# 周会纪要

## 本周进展

桌面端完成了四轮回归测试，剩下 5 个问题，都不影响上线。周四前把安装包发给内测用户，收集启动速度和同步稳定性的反馈。

## 决定

- 十月第三周开始灰度，先覆盖 10% 的用户。
- 每天下午五点在群里同步一次数据。

## 待办

- [ ] 补充升级失败时的回退步骤
- [ ] 整理灰度名单，周三前发出
`

// newGitSpace is the space of a gitDemo before Git is used in it.
func newGitSpace(t *testing.T) *gitDemo {
	t.Helper()
	a, tt := newTestApp(t)
	d := &gitDemo{t: t, a: a, tt: tt, root: root(a), home: t.TempDir(), now: time.Date(2026, 10, 15, 14, 5, 0, 0, time.Local)}
	t.Setenv("HOME", d.home)
	t.Setenv("USERPROFILE", d.home)
	t.Setenv("XDG_CONFIG_HOME", "")
	ticks := time.Duration(0)
	a.gitPanel.clock = func() time.Time { ticks++; return d.now.Add(ticks * time.Microsecond) }
	return d
}

func newGitDemo(t *testing.T) *gitDemo {
	t.Helper()
	d := newGitSpace(t)
	d.start("history", d.makeHistory)
	return d
}

// gitDemoFiles holds the files of the spaces and of the remotes that tests have
// started from in this run.
var gitDemoFiles = map[string][2]map[string][]byte{}

// start has the space and the remote hold what build writes and commits. Only
// the first test that asks for it builds it. The others get a copy, because a
// history takes most of a second where files are slow.
func (d *gitDemo) start(name string, build func()) {
	d.t.Helper()
	d.bare = d.t.TempDir()
	made, ok := gitDemoFiles[name]
	if !ok {
		build()
		gitDemoFiles[name] = [2]map[string][]byte{d.filesUnder(d.root), d.filesUnder(d.bare)}
		return
	}
	d.putUnder(d.root, made[0])
	d.putUnder(d.bare, made[1])
	d.remoteAt(d.bare)
}

// filesUnder reads every file in dir. A folder has no content.
func (d *gitDemo) filesUnder(dir string) map[string][]byte {
	d.t.Helper()
	files := map[string][]byte{}
	d.must(filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if files[rel] = nil; !e.IsDir() {
			b, err := os.ReadFile(p)
			files[rel] = append([]byte{}, b...)
			return err
		}
		return nil
	}))
	return files
}

func (d *gitDemo) putUnder(dir string, files map[string][]byte) {
	d.t.Helper()
	for _, rel := range slices.Sorted(maps.Keys(files)) { // a folder comes before what is in it
		if p := filepath.Join(dir, rel); files[rel] == nil {
			d.must(os.MkdirAll(p, 0o755))
		} else {
			d.must(os.WriteFile(p, files[rel], 0o644))
		}
	}
}

func (d *gitDemo) makeHistory() {
	d.t.Helper()
	repo, err := git.PlainInitWithOptions(d.root, &git.PlainInitOptions{
		InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")},
	})
	d.must(err)
	d.must(spacegit.EnsureGitignore(d.root))
	d.must(spacegit.SetAuthor(d.root, "林夏", "linxia@example.com"))
	_, err = git.PlainInitWithOptions(d.bare, &git.PlainInitOptions{
		InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")}, Bare: true,
	})
	d.must(err)
	_, err = repo.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{d.bare}})
	d.must(err)

	at := func(day, hour, minute int) time.Time { return time.Date(2026, 10, day, hour, minute, 0, 0, time.Local) }
	d.write("Welcome.md", gitLines("Welcome", 4))
	d.write(gitDemoIdeas, gitLines("Ideas", 6))
	d.write(gitDemoOld, gitLines("旧版路线图草稿", 9))
	d.write("Journal/阅读笔记.md", gitLines("阅读笔记", 3))
	d.commit("初始提交", "", "林夏", at(8, 9, 30))
	d.write(gitDemoRoadmap, gitLines("Q4 产品路线图", 18))
	d.commit("新建 Q4 产品路线图", "", "林夏", at(9, 16, 5))
	d.write(gitDemoPicture, "\x89PNG\r\n\x1a\n\x00first")
	d.commit("换一张首页截图", "", "周远", at(12, 10, 20))
	d.write(gitDemoMinutes, gitDemoMinutesV1)
	d.add(gitDemoIdeas, "再试一种封面。\n")
	d.commit("十月第二周周会纪要", "", "林夏", at(12, 17, 48))

	d.must(spacegit.CreateBranch(d.root, "checkpoint-2"))
	d.write(gitDemoMinutes, strings.Replace(gitDemoMinutesV1, "## 本周进展", "## 决定在前", 1))
	d.commit("把决定放到最前面", "", "林夏", at(13, 10, 5))
	d.write(gitDemoMinutes, strings.Replace(gitDemoMinutesV1, "## 本周进展", "## 短一点的开头", 1))
	d.commit("试一种更短的开头", "", "林夏", at(13, 10, 32))
	_, err = spacegit.SwitchBranch(d.root, "main")
	d.must(err)

	d.write(gitDemoRoadmap, strings.Replace(gitLines("Q4 产品路线图", 18), "第 一 条内容。\n第 丁 条内容。\n", "先覆盖 10% 的用户。\n每天看一次崩溃率。\n超过 0.5% 就暂停。\n", 1))
	d.write(gitDemoMinutes, strings.Replace(gitDemoMinutesV1, "先覆盖 10%", "先覆盖 5%", 1))
	d.commit("更新灰度范围", "和 @林夏 确认过：先开放 10%，两天没有严重问题再放大。", "周远", at(14, 15, 12))
	d.push()
	d.add(gitDemoRoadmap, "安装包签名还没有通过审核。\n上线前预留三天处理。\n")
	d.commit("补充风险和签名进度", "", "林夏", at(14, 16, 40))
	d.add(gitDemoRoadmap, "10 月 18 日上线桌面版。\n官网当天一起发布。\n更新日志当天一起发布。\n下载页提前一天检查。\n")
	d.write(gitDemoMinutes, gitDemoMinutesV1)
	d.commit("整理上线安排", "", "林夏", at(14, 18, 5))
}

func (d *gitDemo) must(err error) {
	d.t.Helper()
	if err != nil {
		d.t.Fatal(err)
	}
}

func (d *gitDemo) write(rel, text string) { writeGitTestDoc(d.t, d.root, rel, text) }

func (d *gitDemo) read(rel string) string {
	d.t.Helper()
	b, err := os.ReadFile(filepath.Join(d.root, filepath.FromSlash(rel)))
	d.must(err)
	return string(b)
}

func (d *gitDemo) add(rel, text string) { d.write(rel, d.read(rel)+text) }

func (d *gitDemo) commit(title, body, who string, when time.Time) string {
	d.t.Helper()
	return gitCommitAt(d.t, d.root, title, body, who, when)
}

func gitCommitAt(t *testing.T, root, title, body, who string, when time.Time) string {
	t.Helper()
	repo, err := git.PlainOpen(root)
	if err != nil {
		t.Fatal(err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	if err := wt.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		t.Fatal(err)
	}
	if body != "" {
		title += "\n\n" + body
	}
	sig := &object.Signature{Name: who, Email: "someone@example.com", When: when}
	h, err := wt.Commit(title, &git.CommitOptions{Author: sig, Committer: sig})
	if err != nil {
		t.Fatal(err)
	}
	return h.String()
}

// push sends the current branch to the remote without the panel.
func (d *gitDemo) push() {
	d.t.Helper()
	_, err := spacegit.Push(context.Background(), d.root, spacegit.RemoteConfig{Name: "origin"})
	d.must(err)
}

// changes leaves what the design shows uncommitted: a document written ten
// minutes ago, one from this morning, a new one and, for n of 4, a deleted one.
func (d *gitDemo) changes(n int) {
	d.write(gitDemoMinutes, gitDemoMinutesV2)
	d.add(gitDemoIdeas, "周末去看展。\n把封面画完。\n写一篇复盘。\n")
	at := map[string]time.Time{gitDemoMinutes: d.now.Add(-10 * time.Minute), gitDemoIdeas: time.Date(2026, 10, 15, 11, 2, 0, 0, time.Local)}
	if n > 2 {
		d.write(gitDemoCheck, gitLines("发布清单", 8))
		at[gitDemoCheck] = time.Date(2026, 10, 15, 9, 40, 0, 0, time.Local)
	}
	if n > 3 {
		d.must(os.Remove(filepath.Join(d.root, gitDemoOld)))
	}
	for rel, when := range at {
		d.must(os.Chtimes(filepath.Join(d.root, filepath.FromSlash(rel)), when, when))
	}
}

// theirs has someone else push three commits that change the same minutes and
// the same picture.
func (d *gitDemo) theirs() {
	d.t.Helper()
	dir := d.t.TempDir()
	_, err := git.PlainClone(dir, false, &git.CloneOptions{URL: d.bare})
	d.must(err)
	write := func(rel, text string) { writeGitTestDoc(d.t, dir, rel, text) }
	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		d.must(err)
		return string(b)
	}
	write("Welcome.md", read("Welcome.md")+"灰度期间怎么回退。\n先停下新版本。\n再发旧版本。\n")
	gitCommitAt(d.t, dir, "写下灰度期间怎么回退", "", "周远", time.Date(2026, 10, 15, 11, 20, 0, 0, time.Local))
	write("Journal/阅读笔记.md", read("Journal/阅读笔记.md")+"两条想法。\n都记在这里。\n")
	gitCommitAt(d.t, dir, "补充两条想法", "", "周远", time.Date(2026, 10, 15, 13, 30, 0, 0, time.Local))
	write(gitDemoMinutes, strings.Replace(gitDemoMinutesV1, "十月第三周开始灰度，先覆盖 10% 的用户。", "十月第四周开始灰度，只开放给报名的内测用户。", 1))
	write(gitDemoPicture, "\x89PNG\r\n\x1a\n\x00theirs")
	gitCommitAt(d.t, dir, "调整灰度时间", "", "周远", time.Date(2026, 10, 15, 13, 47, 0, 0, time.Local))
	_, err = spacegit.Push(context.Background(), dir, spacegit.RemoteConfig{Name: "origin"})
	d.must(err)
}

// someone pushes a commit that adds text to one file.
func (d *gitDemo) someone(rel, text, title string) {
	d.t.Helper()
	dir := d.t.TempDir()
	_, err := git.PlainClone(dir, false, &git.CloneOptions{URL: d.bare})
	d.must(err)
	b, _ := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	writeGitTestDoc(d.t, dir, rel, string(b)+text)
	gitCommitAt(d.t, dir, title, "", "周远", time.Date(2026, 10, 15, 11, 20, 0, 0, time.Local))
	_, err = spacegit.Push(context.Background(), dir, spacegit.RemoteConfig{Name: "origin"})
	d.must(err)
}

// mine commits a picture of one's own, for the other's to conflict with.
func (d *gitDemo) mine() {
	d.write(gitDemoPicture, "\x89PNG\r\n\x1a\n\x00mine")
	d.commit("换成新版首页截图", "", "林夏", time.Date(2026, 10, 14, 18, 20, 0, 0, time.Local))
}

// at returns the version with a title.
func (d *gitDemo) at(title string) string {
	d.t.Helper()
	for _, n := range d.a.gitPanel.timeline.Nodes {
		if n.Title == title {
			return n.Hash
		}
	}
	d.t.Fatalf("no version %q", title)
	return ""
}

// named gives the remote an address that is the same in every run.
func (d *gitDemo) named() { d.remoteAt(gitDemoURL) }

// remoteAt has the remote be elsewhere. It is no other one, so what is known of
// its branches stays.
func (d *gitDemo) remoteAt(url string) {
	file := filepath.Join(d.root, ".git", "config")
	text, err := os.ReadFile(file)
	d.must(err)
	at := regexp.MustCompile(`(?m)^(\s*url = ).*$`)
	d.must(os.WriteFile(file, at.ReplaceAll(text, []byte("${1}"+filepath.ToSlash(url))), 0o644))
}

// spot returns the middle of the button or field in the panel with a name,
// which is translated when it is one of the interface's.
func (d *gitDemo) spot(name string) ui.Point {
	d.t.Helper()
	if branch, ok := strings.CutPrefix(name, "当前分支："); ok {
		name = fmt.Sprintf(i18n.T("当前分支：%s"), branch)
	}
	name = i18n.T(name)
	// The panel comes after the document, which may show the same name.
	for _, n := range slices.Backward(d.tt.AccessAll()) {
		if (n.Name == name || strings.HasPrefix(n.Name, name+i18n.T("，"))) && n.Bounds.X >= 230 && n.Bounds.Y > 0 && n.Bounds.W > 0 {
			return ui.Point{X: n.Bounds.X + n.Bounds.W/2, Y: n.Bounds.Y + n.Bounds.H/2}
		}
	}
	d.t.Fatalf("nothing named %q in the panel", name)
	return ui.Point{}
}

func (d *gitDemo) click(name string) {
	d.t.Helper()
	d.tt.ClickAt(d.spot(name))
	d.settle()
}

// stuck has what the panel does in the background never end.
func (d *gitDemo) stuck() { d.a.gitPanel.background = func(func() func()) {} }

// many leaves eighteen changed files.
func (d *gitDemo) many() {
	d.changes(4)
	for i, name := range []string{"季度目标", "用户访谈 1", "用户访谈 2", "用户访谈 3", "竞品记录", "定价说明", "发布会流程", "常见问题", "内测名单", "视频脚本", "官网文案", "客服回复", "快捷键说明", "更新日志"} {
		d.write(name+".md", gitLines(name, 3+i%7))
		at := time.Date(2026, 10, 15, 9, 39-i, 0, 0, time.Local)
		d.must(os.Chtimes(filepath.Join(d.root, name+".md"), at, at))
	}
}

// conflict pulls someone's commits that change what was changed here too.
func (d *gitDemo) conflict() {
	d.mine()
	d.theirs()
	d.show()
	d.a.gitPull()
	d.tt.Advance(3 * time.Second)
	d.a.gitPanel.pending.Since = d.now
	d.a.gitRows(gitCue{})
	d.settle()
}

func (d *gitDemo) show() {
	d.a.refreshTree()
	d.a.open(gitDemoMinutes)
	d.a.openGitPanel()
	d.settle()
}

// settle runs what moves to its end.
func (d *gitDemo) settle() {
	for range 6 {
		d.tt.Frame()
	}
	d.tt.Advance(700 * time.Millisecond)
	d.tt.Frame()
	d.tt.Advance(700 * time.Millisecond)
	d.tt.Frame()
}
