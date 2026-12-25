package app

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// mergeShot is a picture of a page on which a conflict is settled.
type mergeShot struct {
	name string
	open func(t *testing.T) *gitDemo
	do   func(d *gitDemo)
}

func mergeOf(files ...string) func(*testing.T) *gitDemo {
	return func(t *testing.T) *gitDemo { return newMergeDemo(t, files...) }
}

// tap clicks what is labelled label and lets the page come to rest.
func (d *gitDemo) tap(label string) {
	d.t.Helper()
	d.must(d.tt.Click(label))
	settleMerge(d.tt)
}

func (d *gitDemo) merge() *docMerge {
	d.t.Helper()
	m := d.a.openMerge(d.a.doc)
	if m == nil {
		d.t.Fatalf("no merge is open: %q", d.tt.Texts())
	}
	return m
}

var mergeShots = []mergeShot{
	{"offer", mergeOf(gitDemoMinutes), nil},
	{"conf", mergeOf(gitDemoMinutes), func(d *gitDemo) { d.tap("解决冲突") }},
	{"a", mergeOf(gitDemoMinutes), func(d *gitDemo) { d.tap("解决冲突"); d.tap("采用本机") }},
	{"b", mergeOf(gitDemoMinutes), func(d *gitDemo) { d.tap("解决冲突"); d.tap("采用远端") }},
	{"both", mergeOf(gitDemoMinutes), func(d *gitDemo) { d.tap("解决冲突"); d.tap("两段都保留") }},
	{"edit", mergeOf(gitDemoMinutes), func(d *gitDemo) { d.tap("解决冲突"); d.tap("自己改") }},
	{"own", mergeOf(gitDemoMinutes), func(d *gitDemo) {
		d.tap("解决冲突")
		d.tap("自己改")
		d.tt.Type("十月第三周开始灰度，先给报名的内测用户。")
		d.tap("用这段")
	}},
	{"all", mergeOf(gitDemoMinutes), func(d *gitDemo) {
		d.tap("解决冲突")
		d.tap("采用远端")
		d.merge().choose(d.merge().places[1], chooseLocal)
		settleMerge(d.tt)
	}},
	{"undo", mergeOf(gitDemoMinutes), func(d *gitDemo) { d.tap("解决冲突"); d.tap("来自本机，已自动合并") }},
	{"undone", mergeOf(gitDemoMinutes), func(d *gitDemo) {
		d.tap("解决冲突")
		d.tap("来自本机，已自动合并")
		d.tap("撤销这处")
	}},
	{"rest", mergeOf(gitDemoMinutes), func(d *gitDemo) { d.tap("解决冲突"); d.tap("全部采用") }},
	{"gone", mergeOf(gitDemoRoadmap), func(d *gitDemo) { d.tap("解决冲突") }},
	{"gone2", mergeOf(gitDemoRoadmap), func(d *gitDemo) { d.tap("解决冲突"); d.tap("删掉这段") }},
	{"lines", func(t *testing.T) *gitDemo {
		return newDatabaseDemo(t, renameTasks(t, "本周任务"), renameTasks(t, "任务清单"))
	}, func(d *gitDemo) {
		d.a.gitResolve(docDemoTasks)
	}},
	{"props", newRecordDemo, func(d *gitDemo) { d.a.gitResolve(taskRecord) }},
	{"props2", newRecordDemo, func(d *gitDemo) {
		d.a.gitResolve(taskRecord)
		settleMerge(d.tt)
		d.tap("采用远端")
	}},
	{"image", mergeOf(gitDemoPicture), func(d *gitDemo) { d.a.gitResolve(gitDemoPicture) }},
	{"picked", mergeOf(gitDemoPicture, gitDemoMinutes), func(d *gitDemo) {
		d.a.gitResolve(gitDemoPicture)
		settleMerge(d.tt)
		d.must(d.tt.Click("采用远端"))
		d.tt.Advance(500 * time.Millisecond)
	}},
	{"disk", newDiskDemo, nil},
	{"disk-taken", newDiskDemo, func(d *gitDemo) { d.tap("用磁盘上的版本") }},
	{"disk-no-copy", newDiskDemo, func(d *gitDemo) {
		d.must(os.RemoveAll(filepath.Join(d.root, ".arcmd")))
		d.must(os.WriteFile(filepath.Join(d.root, ".arcmd"), nil, 0o600))
		d.tap("用磁盘上的版本")
	}},
	{"each", newDiskDemo, func(d *gitDemo) { d.tap("逐处选择") }},
	{"first", newFirstSyncDemo, func(d *gitDemo) { d.tap("解决冲突") }},
	{"nooverlap", newNoOverlapDemo, func(d *gitDemo) { d.tap("解决冲突") }},
	{"toggle", newToggleDemo, func(d *gitDemo) { d.tap("解决冲突") }},
	{"links", newLinksDemo, func(d *gitDemo) { d.tap("解决冲突") }},
	{"copy", newCopyDemo, nil},
	{"copy2", newCopyDemo, func(d *gitDemo) { d.tap("合并到原文档") }},
	{"locked", func(t *testing.T) *gitDemo {
		d := newMergeDemo(t, gitDemoMinutes)
		d.a.setDocumentReadOnly(d.a.doc, true)
		return d
	}, nil},
	{"failed", mergeOf(gitDemoMinutes), func(d *gitDemo) {
		d.tap("解决冲突")
		d.tap("采用远端")
		d.merge().choose(d.merge().places[1], chooseLocal)
		settleMerge(d.tt)
		d.merge().failed = saveProblem(&fs.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC})
		d.a.modelChanged()
	}},
	{"next", mergeOf(gitDemoMinutes, gitDemoPicture), func(d *gitDemo) {
		d.tap("解决冲突")
		d.merge().chooseRest(1)
		settleMerge(d.tt)
		d.tap("完成合并")
	}},
	{"missing", newDiskDemo, func(d *gitDemo) {
		d.a.doc.conflict, d.a.doc.missing = false, true
		d.a.modelChanged()
	}},
	{"narrow", func(t *testing.T) *gitDemo {
		d := newMergeDemo(t, gitDemoMinutes)
		d.tt.Resize(800, 820)
		return d
	}, func(d *gitDemo) { d.tap("解决冲突") }},
	{"split", mergeOf(gitDemoMinutes, gitDemoRoadmap), func(d *gitDemo) {
		d.a.toggleGitPanel()
		d.a.openSplit(d.a.state.ActiveSpace(), gitDemoRoadmap, false, false)
		settleMerge(d.tt)
		d.a.openAnywhere(d.a.state.ActiveSpace().ID, gitDemoMinutes)
		d.a.settleOn(d.a.doc)
	}},
	{"focus", mergeOf(gitDemoMinutes), func(d *gitDemo) {
		d.tap("解决冲突")
		d.a.toggleFocus()
	}},
	{"source", mergeOf(gitDemoMinutes), func(d *gitDemo) { d.a.toggleSource() }},
}

// newRecordDemo is about a record of which both devices changed the status and
// the tags, and wrote what it is about.
func newRecordDemo(t *testing.T) *gitDemo {
	change := func(status, tags, text string) func(root string) {
		return func(root string) {
			setTask(t, root, "灰度名单", status)
			b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(taskRecord)))
			if err != nil {
				t.Fatal(err)
			}
			_, rest, _ := strings.Cut(string(b), "---\n")
			writeGitTestDoc(t, root, taskRecord, "---\nicon: 📋\ntags:\n"+tags+strings.TrimRight(rest, "\n")+"\n\n"+text+"\n")
		}
	}
	return newDatabaseDemo(t, change("进行中", "  - 灰度\n  - 名单\n", "名单先从客服登记的 40 位里选。"), change("已完成", "  - 灰度\n", "名单已经选好，共 36 位。"))
}

// writtenAt writes a file as if at that time of the demo's day.
func (d *gitDemo) writtenAt(rel, text string, hour, minute int) {
	d.t.Helper()
	d.write(rel, text)
	when := time.Date(2026, 10, 15, hour, minute, 0, 0, time.Local)
	d.must(os.Chtimes(filepath.Join(d.root, filepath.FromSlash(rel)), when, when))
}

// newSyncDemo is a space of which the sync left a conflict about rel. sides
// are what both had, what is here and what is in the cloud.
func newSyncDemo(t *testing.T, rel string, sides [3]string, cf persistedConflict) *gitDemo {
	t.Helper()
	a, tt, _ := setupSyncedWebDAVApp(t)
	d := &gitDemo{t: t, a: a, tt: tt, root: root(a), now: time.Date(2026, 10, 15, 14, 35, 0, 0, time.Local)}
	a.gitPanel.clock = func() time.Time { return d.now }
	d.writtenAt(rel, sides[1], 14, 25)
	sp := a.state.ActiveSpace()
	cf.SpaceID, cf.SpaceName, cf.Path = sp.ID, sp.Name, rel
	cf.BaseText, cf.LocalText, cf.RemoteText = sides[0], sides[1], sides[2]
	cf.RemoteModUnix = time.Date(2026, 10, 15, 13, 47, 0, 0, time.Local).Unix()
	a.savePersistedConflicts([]persistedConflict{cf})
	a.refreshTree()
	a.open(rel)
	settleMerge(tt)
	return d
}

// newFirstSyncDemo is a document of which this space and the cloud each had
// one before they were synced.
func newFirstSyncDemo(t *testing.T) *gitDemo {
	const rest = "开例会，会前把进度写进周报。\n\n每次不超过半小时，决定写进当周的「周会纪要」。\n"
	return newSyncDemo(t, "Journal/例会安排.md", [3]string{"", "# 例会安排\n\n每周一上午十点" + rest, "# 例会安排\n\n每周一上午九点半" + rest}, persistedConflict{})
}

// newNoOverlapDemo is a document the two sides changed in different places.
func newNoOverlapDemo(t *testing.T) *gitDemo {
	const head, old, now = "# 周会纪要\n\n## 本周进展\n\n", "桌面端完成了两轮回归测试，剩下 12 个问题。\n", "桌面端完成了四轮回归测试，剩下 5 个问题，都不影响上线。\n"
	const decided, todo, sent = "\n## 决定\n\n- 十月第三周开始灰度，先覆盖 10% 的用户。\n", "\n## 待办\n\n- [ ] 补充升级失败时的回退步骤\n- [ ] 整理灰度名单，周三前发", "- 每天下午五点在群里同步一次数据。\n"
	return newSyncDemo(t, gitDemoMinutes, [3]string{head + old + decided + todo + "出\n", head + now + decided + todo + "出\n", head + old + decided + sent + todo + "给周远\n"}, persistedConflict{})
}

// newToggleDemo is a document with a toggle to which both sides gave another
// title.
func newToggleDemo(t *testing.T) *gitDemo {
	const text = "# 安装说明\n\n<details open>\n<summary>安装</summary>\n\n先装好依赖，再打开终端。\n\n</details>\n\n装好以后重启一次。\n"
	return newSyncDemo(t, "Journal/安装说明.md", [3]string{text, strings.Replace(text, "安装</", "安装步骤</", 1), strings.Replace(text, "安装</", "怎样安装</", 1)}, persistedConflict{})
}

// newLinksDemo is a document of which only lines changed that no page shows:
// where its links lead.
func newLinksDemo(t *testing.T) *gitDemo {
	const text = "# 常用链接\n\n下载和说明都在 [官网][site]。\n\n[site]: https://example.com/old\n\n有问题先看说明。\n"
	return newSyncDemo(t, "Journal/常用链接.md", [3]string{text, strings.Replace(text, "old", "download", 1), strings.Replace(text, "old", "start", 1)}, persistedConflict{})
}

// newCopyDemo is a document with the copy an older version of the sync made of
// what was in the cloud; the copy is open.
func newCopyDemo(t *testing.T) *gitDemo {
	const copy = "Journal/周会纪要（冲突副本 2026-10-15）.md"
	const head, tail = "# 周会纪要\n\n## 本周进展\n\n桌面端完成了两轮回归测试，剩下 12 个问题。\n\n## 决定\n\n", "\n## 待办\n\n- [ ] 补充升级失败时的回退步骤\n"
	sides := [3]string{
		head + "- 十月第三周开始灰度，先覆盖 10% 的用户。\n" + tail,
		head + "- 十月第三周开始灰度，先覆盖 5% 的用户。\n" + tail,
		head + "- 十月第四周开始灰度，先覆盖 10% 的用户。\n" + tail,
	}
	d := newSyncDemo(t, gitDemoMinutes, sides, persistedConflict{})
	d.writtenAt(copy, sides[2], 13, 47)
	kept := d.a.loadPersistedConflicts()[0]
	kept.ConflictCopyPath = copy
	d.a.savePersistedConflicts([]persistedConflict{kept})
	d.a.refreshTree()
	d.a.open(copy)
	settleMerge(d.tt)
	return d
}

func eachMergeShot(fn func(name string, dark bool, shot mergeShot)) {
	for _, dark := range []bool{false, true} {
		for _, shot := range mergeShots {
			fn("merge-"+shot.name+"-"+map[bool]string{false: "light", true: "dark"}[dark], dark, shot)
		}
	}
}

func TestMergeSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render the pages on which conflicts are settled")
	eachMergeShot(func(name string, dark bool, shot mergeShot) {
		t.Run(name, func(t *testing.T) {
			d := shot.open(t)
			if shot.name != "narrow" {
				d.tt.Resize(1360, 820)
			}
			d.tt.SetScale(2)
			d.tt.SetDark(dark)
			settleMerge(d.tt)
			if shot.do != nil {
				shot.do(d)
			}
			if shot.name != "picked" {
				settleMerge(d.tt)
			}
			savePNG(t, filepath.Join(dir, name+".png"), d.tt)
		})
	})
}

func TestMergeShotNames(t *testing.T) {
	eachMergeShot(func(name string, _ bool, _ mergeShot) { fmt.Println(name) })
}
