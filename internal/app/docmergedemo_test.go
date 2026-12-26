package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/egoist/mygo/ui"
	"github.com/go-git/go-git/v5"
)

// The documents of the design of a merge: each as both sides had it, as it was
// changed here, and as someone else changed it.

var (
	mergeDemoMinutes = [3]string{
		`# 周会纪要

## 本周进展

桌面端完成了两轮回归测试，剩下 12 个问题。周四前把安装包发给内测用户，收集启动速度和同步稳定性的反馈。

## 决定

- 十月第三周开始灰度，先覆盖 10% 的用户。

## 待办

- [ ] 整理灰度名单，周三前发出
`,
		`# 周会纪要

## 本周进展

桌面端完成了四轮回归测试，剩下 5 个问题，都不影响上线。周四前把安装包发给内测用户，收集启动速度和同步稳定性的反馈。

## 决定

- 十月第三周开始灰度，先覆盖 5% 的用户，每两天翻一倍，出现严重问题就停下来，先修好再继续。

## 待办

- [ ] 整理灰度名单，周二前发出
`,
		`# 周会纪要

## 本周进展

桌面端完成了两轮回归测试，剩下 12 个问题。周四前把安装包发给内测用户，收集启动速度和同步稳定性的反馈。

## 决定

- 十月第四周开始灰度，先覆盖 10% 的用户，只开放给报名的内测用户，提前一天在群里说明怎么回退。

## 待办

- [ ] 整理灰度名单，周三前发给周远
`,
	}

	// Someone else took out what was changed here.
	mergeDemoRoadmap = [3]string{
		`# Q4 产品路线图

## 上线安排

10 月 18 日上线桌面版，先开放给内测用户，官网和更新日志当天一起发布。

## 风险

安装包签名还没有通过审核。

## 下一步

- 周一更新进度，周五看一遍数据。
`,
		`# Q4 产品路线图

## 上线安排

10 月 18 日上线桌面版，先开放给内测用户，官网和更新日志当天一起发布。

## 风险

安装包签名还没有通过审核，上线前预留三天处理。

## 下一步

- 周一更新进度，周五看一遍数据。
`,
		`# Q4 产品路线图

## 上线安排

10 月 18 日上线桌面版，先开放给内测用户，官网和更新日志当天一起发布。

## 风险

## 下一步

- 周一更新进度，周五看一遍数据。
`,
	}

	// The document as it was saved, as it is being written, and as another
	// program wrote it.
	mergeDemoDisk = [3]string{
		`# 周会纪要

## 决定

- 十月第三周开始灰度，先覆盖 10% 的用户。

- 灰度期间暂停其他功能发布。

## 待办

- [ ] 补充升级失败时的回退步骤
`,
		`# 周会纪要

## 决定

- 十月第三周开始灰度，先覆盖 10% 的用户。

- 灰度期间只发布修复，不发布新功能。

## 待办

- [ ] 补充升级失败时的回退步骤
`,
		`# 周会纪要

## 决定

- 十月第三周开始灰度，先覆盖 10% 的用户。

- 灰度期间暂停其他功能发布，紧急修复除外。

## 待办

- [ ] 补充升级失败时的回退步骤
`,
	}
)

func mergeDemoText(t *testing.T, rel string) [3]string {
	switch rel {
	case gitDemoMinutes:
		return mergeDemoMinutes
	case gitDemoRoadmap:
		return mergeDemoRoadmap
	case gitDemoPicture:
		day := docDemoPicture(t, false)
		return [3]string{string(day) + "old", string(day), string(docDemoPicture(t, true))}
	}
	t.Fatalf("no conflict of %s", rel)
	return [3]string{}
}

// newMergeDemo is a gitDemo that pulled changes to files that were changed
// here too, with the first of them open.
func newMergeDemo(t *testing.T, files ...string) *gitDemo {
	t.Helper()
	d := newGitSpace(t)
	d.now = time.Date(2026, 10, 15, 14, 35, 0, 0, time.Local)
	put := func(dir string, side int) {
		for _, rel := range files {
			writeGitTestDoc(t, dir, rel, mergeDemoText(t, rel)[side])
		}
	}
	d.start("both changed "+strings.Join(files, ", "), func() {
		d.makeHistory()
		put(d.root, 0)
		d.commit("准备十月的文档", "", "林夏", time.Date(2026, 10, 14, 19, 0, 0, 0, time.Local))
		d.push()
		other := t.TempDir()
		_, err := git.PlainClone(other, false, &git.CloneOptions{URL: d.bare})
		d.must(err)
		put(other, 2)
		gitCommitAt(t, other, "调整灰度时间", "", "周远", time.Date(2026, 10, 15, 13, 47, 0, 0, time.Local))
		_, err = spacegit.Push(context.Background(), other, spacegit.RemoteConfig{Name: "origin"})
		d.must(err)
		put(d.root, 1)
		d.commit("补充灰度安排", "", "林夏", time.Date(2026, 10, 15, 14, 25, 0, 0, time.Local))
	})
	d.show()
	if files[0] != gitDemoPicture {
		d.a.open(files[0])
	}
	d.a.gitPull()
	settleGit(d.tt)
	d.a.gitPanel.pending.Since = d.now
	d.a.gitRows(gitCue{})
	settleMerge(d.tt)
	if d.a.gitPanelConflictCount() != len(files) {
		t.Fatalf("setup: %d conflicts", d.a.gitPanelConflictCount())
	}
	return d
}

// newPullDemo is a space that pulled the file rel, which both sides changed.
// sides are what both had, what is here, and what came. No document is open.
func newPullDemo(t *testing.T, rel string, sides [3]string) *gitDemo {
	t.Helper()
	d := newGitSpace(t)
	d.now = time.Date(2026, 10, 15, 14, 35, 0, 0, time.Local)
	d.bare = t.TempDir()
	d.makeHistory()
	d.write(rel, sides[0])
	d.commit("base", "", "林夏", d.now.Add(-20*time.Hour))
	d.push()
	other := t.TempDir()
	d.must(cloneInto(d.bare, other))
	writeGitTestDoc(t, other, rel, sides[2])
	gitCommitAt(t, other, "theirs", "", "周远", d.now.Add(-time.Hour))
	d.must(pushFrom(other))
	d.write(rel, sides[1])
	d.commit("mine", "", "林夏", d.now.Add(-10*time.Minute))
	d.show()
	d.a.gitPull()
	settleGit(d.tt)
	settleMerge(d.tt)
	if d.a.gitPanelConflictCount() != 1 {
		t.Fatalf("setup: %d conflicts", d.a.gitPanelConflictCount())
	}
	return d
}

// newDiskDemo is a document that another program changed while it was written.
func newDiskDemo(t *testing.T) *gitDemo {
	t.Helper()
	a, tt, w := watchApp(t)
	d := &gitDemo{t: t, a: a, tt: tt, root: root(a), now: time.Date(2026, 10, 15, 14, 35, 0, 0, time.Local)}
	a.gitPanel.clock = func() time.Time { return d.now }
	d.write(gitDemoMinutes, mergeDemoDisk[0])
	a.refreshTree()
	a.open(gitDemoMinutes)
	settleMerge(tt)
	const was, is = "暂停其他功能发布", "只发布修复，不发布新功能"
	at := strings.Index(mergeDocText(a.doc), was)
	if at < 0 {
		t.Fatalf("setup: %q", mergeDocText(a.doc))
	}
	from := ui.UTF16Len(mergeDocText(a.doc)[:at])
	a.doc.ed.SetSelection(from, from+ui.UTF16Len(was))
	a.doc.ed.ReplaceText(nil, is)
	tt.Frame()
	d.writtenAt(gitDemoMinutes, mergeDemoDisk[2], 14, 26)
	w.fire(t, a, tt, written(gitDemoMinutes))
	settleMerge(tt)
	if !a.doc.conflict {
		t.Fatal("setup: no conflict")
	}
	return d
}

// mergeDocText is the text in the editor of d.
func mergeDocText(d *document) string { return d.ed.Text() }

func cloneInto(bare, dir string) error {
	_, err := git.PlainClone(dir, false, &git.CloneOptions{URL: bare})
	return err
}

func pushFrom(dir string) error {
	_, err := spacegit.Push(context.Background(), dir, spacegit.RemoteConfig{Name: "origin"})
	return err
}
