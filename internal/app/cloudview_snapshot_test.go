package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// cloudShotTexts are documents of the pictures as they were at the last sync,
// and as they are now.
var cloudShotTexts = map[string][2]string{
	gitDemoIdeas: {
		"# Ideas\n\n- 命令栏里直接新建今日笔记\n- 给白板加一组常用图形\n",
		"# Ideas\n\n- 命令栏里直接新建今日笔记\n- 给白板加一组常用图形\n- 同步失败时写清原因，点一下就能重试\n- 把常用模板放进「/」菜单\n- 分屏时记住每篇文档的滚动位置\n",
	},
	gitDemoMinutes: {gitDemoMinutesV1, gitDemoMinutesV2},
	gitDemoCheck: {
		"# 发布清单\n\n- [ ] 安装包签名和公证\n- [ ] 更新日志和下载页\n- [ ] 给内测用户发通知\n",
		"# 发布清单\n\n- [ ] 安装包签名和公证\n- [ ] 更新日志和官网下载页\n- [ ] 给内测用户发通知\n",
	},
	gitDemoOld: {"# 旧版路线图草稿\n\n先做桌面端的编辑和空间管理，移动端放到明年。\n\n这份草稿已经被「Q4 产品路线图」代替。\n", ""},
	cloudDemoReview: {
		"# 季度复盘\n\n第三季度完成了编辑器和资料库。\n\n## 数据\n\n- 内测用户 260 人，每周活跃 174 人。\n- 崩溃率从 1.2% 降到 0.6%。\n",
		"# 季度复盘\n\n第三季度完成了编辑器和资料库，第四季度重点是上线。\n\n## 数据\n\n- 内测用户 320 人，每周活跃 211 人。\n- 崩溃率从 1.2% 降到 0.4%。\n- 同步失败的反馈少了一半。\n",
	},
}

// cloudShotDemo is a cloudDemo with documents one can read.
func cloudShotDemo(t *testing.T) *cloudDemo {
	t.Helper()
	d := unreadCloudShotDemo(t)
	d.sync()
	d.syncedAt(d.a.state.ActiveSpace(), 14, 20)
	d.syncedAt(d.work, 14, 20)
	settle(d.tt)
	d.quiet()
	return d
}

func unreadCloudShotDemo(t *testing.T) *cloudDemo {
	t.Helper()
	d := unsyncedCloudDemo(t)
	for _, rel := range []string{gitDemoIdeas, gitDemoMinutes, gitDemoOld} {
		d.writtenAt(rel, cloudShotTexts[rel][0], 9, 0)
	}
	d.workWrites(cloudDemoReview, cloudShotTexts[cloudDemoReview][0])
	d.a.checkDisk()
	settle(d.tt)
	d.quiet()
	return d
}

// quiet lets the notices of the setup go.
func (d *cloudDemo) quiet() {
	d.a.notices, d.a.undos = nil, nil
	d.tt.Advance(12 * time.Second)
	d.tt.Frame()
}

// edits makes the first n of the changes of the design.
func (d *cloudDemo) edits(n int) {
	d.t.Helper()
	for i, x := range []struct {
		rel          string
		hour, minute int
	}{{gitDemoMinutes, 14, 25}, {gitDemoIdeas, 11, 2}, {gitDemoCheck, 9, 40}} {
		if i < n {
			d.writtenAt(x.rel, cloudShotTexts[x.rel][1], x.hour, x.minute)
		}
	}
	if n > 3 {
		d.must(os.Remove(filepath.Join(d.root, gitDemoOld)))
	}
	d.a.checkDisk()
}

func (d *cloudDemo) otherEdits() {
	d.t.Helper()
	d.others()
	d.workWrites(cloudDemoReview, cloudShotTexts[cloudDemoReview][1])
	at := time.Date(2026, 10, 15, 10, 5, 0, 0, time.Local)
	d.must(os.Chtimes(filepath.Join(d.work.Root, cloudDemoReview), at, at))
}

// asks has two documents both sides changed, one another program changed, and
// two changes that wait. The sync has just found the first two.
func (d *cloudDemo) asks() {
	d.t.Helper()
	d.write(gitDemoCheck, cloudShotTexts[gitDemoCheck][0])
	d.conflicts(gitDemoRoadmap, gitDemoMinutes)
	d.sync()
	settle(d.tt)
	d.quiet()
	d.writtenAt(gitDemoIdeas, cloudShotTexts[gitDemoIdeas][1], 11, 2)
	d.must(os.Remove(filepath.Join(d.root, gitDemoOld)))
	d.a.checkDisk()
	d.a.refreshTree()
	d.a.openCloudPanel()
	d.settle()
}

// syncs has a sync be under way that does not end.
func (d *cloudDemo) syncs() {
	st := d.a.pluginRunState(cloudSyncPluginID)
	st.busy, st.busyCmd = true, "sync-now"
	d.a.modelChanged()
	d.settle()
}

// repository has the space use version control as well.
func (d *cloudDemo) repository() {
	d.t.Helper()
	_, err := git.PlainInitWithOptions(d.root, &git.PlainInitOptions{
		InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")},
	})
	d.must(err)
	d.must(spacegit.EnsureGitignore(d.root))
	d.must(spacegit.SetAuthor(d.root, "林夏", "linxia@example.com"))
	d.commit("初始提交", "", "林夏", time.Date(2026, 10, 14, 9, 30, 0, 0, time.Local))
}

type cloudShot struct {
	name string
	make func(t *testing.T) *cloudDemo
	do   func(d *cloudDemo)
}

var cloudShots = []cloudShot{
	{"idle", cloudShotDemo, func(d *cloudDemo) { d.edits(4); d.show() }},
	{"change", cloudShotDemo, func(d *cloudDemo) { d.edits(4); d.show(); d.click("周会纪要"); settleGit(d.tt) }},
	{"others", cloudShotDemo, func(d *cloudDemo) { d.edits(2); d.otherEdits(); d.show(); d.click("工作") }},
	{"other", cloudShotDemo, func(d *cloudDemo) { d.edits(2); d.otherEdits(); d.show() }},
	{"review", cloudShotDemo, func(d *cloudDemo) {
		d.edits(2)
		d.otherEdits()
		d.show()
		d.click("工作")
		d.click("季度复盘")
		settleGit(d.tt)
	}},
	{"ctx", cloudShotDemo, func(d *cloudDemo) {
		d.edits(4)
		d.show()
		d.tt.RightClickAt(d.spot("Ideas"))
		d.settle()
	}},
	{"conf", cloudShotDemo, func(d *cloudDemo) {
		d.asks()
		d.diskConflict(gitDemoCheck, "更新日志和下载页", "更新日志和官网下载页", "更新日志和下载页，加上旧版本入口")
		d.settle()
	}},
	{"open", cloudShotDemo, func(d *cloudDemo) {
		d.asks()
		d.click("解决「Q4 产品路线图」的冲突")
		settleMerge(d.tt)
		d.tap("采用本机")
	}},
	{"merged", cloudShotDemo, func(d *cloudDemo) {
		d.asks()
		d.click("解决「周会纪要」的冲突")
		settleMerge(d.tt)
		for len(d.merge().left()) > 0 {
			d.tap("采用云端")
		}
		d.must(d.tt.Click("完成合并"))
		at := time.Date(2026, 10, 15, 14, 34, 0, 0, time.Local)
		d.must(os.Chtimes(filepath.Join(d.root, gitDemoMinutes), at, at))
		d.tt.Frame()
		d.tt.Advance(300 * time.Millisecond)
	}},
	{"uploaded", cloudShotDemo, func(d *cloudDemo) {
		d.conflicts(gitDemoMinutes)
		d.sync()
		settle(d.tt)
		d.quiet()
		d.show()
		d.click("解决「周会纪要」的冲突")
		settleMerge(d.tt)
		for len(d.merge().left()) > 0 {
			d.tap("采用云端")
		}
		d.tap("完成合并")
		settleMerge(d.tt)
		settleMerge(d.tt)
	}},
	{"found", cloudShotDemo, func(d *cloudDemo) {
		d.conflicts(gitDemoRoadmap, gitDemoMinutes)
		settle(d.tt)
		d.quiet()
		d.a.refreshTree()
		d.a.open(gitDemoIdeas)
		d.sync()
		settleMerge(d.tt)
	}},
	{"busy", cloudShotDemo, func(d *cloudDemo) { d.edits(3); d.show(); d.syncs() }},
	{"sweep", cloudShotDemo, func(d *cloudDemo) {
		d.edits(3)
		d.show()
		d.tt.ClickAt(d.spot("立即同步"))
		d.tt.Frame()
		d.tt.Advance(210 * time.Millisecond)
	}},
	{"clean", cloudShotDemo, func(d *cloudDemo) { d.show() }},
	{"failed", cloudShotDemo, func(d *cloudDemo) {
		d.edits(3)
		d.show()
		d.soft("云端拒绝写入（403）。请检查这个账号有没有写入权限。")
		d.click("立即同步")
		settle(d.tt)
		d.quiet()
	}},
	{"never", unreadCloudShotDemo, func(d *cloudDemo) { d.opened(); d.show() }},
	{"off", cloudShotDemo, func(d *cloudDemo) {
		d.opened()
		d.a.setPluginEnabled(cloudSyncPluginID, false)
		d.show()
		d.quiet()
	}},
	{"apart", cloudShotDemo, func(d *cloudDemo) { d.opened(); d.takes(d.work); d.otherEdits(); d.show(); d.quiet() }},
	{"nothing", unreadCloudShotDemo, func(d *cloudDemo) { d.show() }},
	{"external", cloudShotDemo, func(d *cloudDemo) {
		d.a.prefs.ExternalRemember = true
		d.a.openSystemFile(externalFile(d.t, "说明.md", cloudShotTexts[gitDemoIdeas][0]))
		d.typed()
		d.a.openCloudPanel()
		d.settle()
	}},
	{"many", cloudShotDemo, func(d *cloudDemo) { d.edits(4); d.lots(14); d.otherEdits(); d.show() }},
	{"manyall", cloudShotDemo, func(d *cloudDemo) {
		d.edits(4)
		d.lots(60)
		d.show()
		d.tt.Scroll(d.spot("Ideas"), 0, 5000)
		d.settle()
	}},
	{"reading", cloudShotDemo, func(d *cloudDemo) { d.edits(4); d.stuck(); d.show() }},
	{"gone", cloudShotDemo, func(d *cloudDemo) {
		d.edits(3)
		d.show()
		d.must(os.Rename(d.root, d.root+"-away"))
		d.click("重新读取")
		settleGit(d.tt)
		d.must(os.Rename(d.root+"-away", d.root))
	}},
	{"both", cloudShotDemo, func(d *cloudDemo) { d.repository(); d.edits(2); d.a.refreshGitPanel(); d.show() }},
	{"bothgit", cloudShotDemo, func(d *cloudDemo) {
		d.repository()
		d.edits(2)
		d.conflicts(gitDemoRoadmap)
		d.sync()
		settle(d.tt)
		d.quiet()
		d.show()
		d.a.openGitPanel()
		d.settle()
	}},
	{"narrow", cloudShotDemo, func(d *cloudDemo) { d.edits(4); d.otherEdits(); d.tt.Resize(960, 720); d.show() }},
	{"tight", cloudShotDemo, func(d *cloudDemo) {
		d.asks()
		d.tt.Resize(960, 820)
		d.settle()
		if d.a.sideBelow() {
			d.a.switchSidePlace()
		}
		d.settle()
	}},
	{"assistant", cloudShotDemo, func(d *cloudDemo) { d.edits(4); d.show(); d.a.toggleQA(); d.settle() }},
	{"badge", cloudShotDemo, func(d *cloudDemo) {
		d.conflicts(gitDemoRoadmap)
		d.sync()
		settle(d.tt)
		d.quiet()
		d.a.open(gitDemoIdeas)
		d.settle()
	}},
	{"badgebusy", cloudShotDemo, func(d *cloudDemo) { d.a.open(gitDemoIdeas); d.syncs() }},
	{"badgefailed", cloudShotDemo, func(d *cloudDemo) {
		d.a.open(gitDemoIdeas)
		d.soft("云端拒绝写入。")
		d.sync()
		settle(d.tt)
		d.quiet()
	}},
	{"english", cloudShotDemo, func(d *cloudDemo) {
		i18n.SetLanguage("en")
		d.t.Cleanup(func() { i18n.SetLanguage("zh-Hans") })
		d.asks()
		d.otherEdits()
		d.show()
	}},
}

// opened changes a document since it was opened, which has versions then.
func (d *cloudDemo) opened() {
	d.t.Helper()
	d.a.refreshTree()
	d.a.open(gitDemoIdeas)
	d.typed()
}

func (d *cloudDemo) typed() {
	d.t.Helper()
	d.tt.Frame()
	n := len([]rune(mergeDocText(d.a.doc)))
	d.a.doc.ed.SetSelection(n, n)
	d.a.doc.ed.ReplaceText(nil, "，按类型分组")
	d.must(d.a.doc.save())
	at := time.Date(2026, 10, 15, 14, 25, 0, 0, time.Local)
	d.must(os.Chtimes(d.a.doc.fullPath(), at, at))
	d.tt.Frame()
}

// lots leaves n more changed files.
func (d *cloudDemo) lots(n int) {
	names := []string{"季度目标", "用户访谈 1", "用户访谈 2", "用户访谈 3", "竞品记录", "定价说明", "发布会流程", "常见问题", "内测名单", "视频脚本", "官网文案", "客服回复", "快捷键说明", "更新日志"}
	for i := range n {
		name := names[i%len(names)]
		if i >= len(names) {
			name = fmt.Sprintf("%s（%d）", name, i/len(names)+1)
		}
		d.writtenAt(name+".md", gitLines(name, 3+i%7), 9, 39-i%39)
	}
}

func eachCloudShot(fn func(name string, bottom, dark bool, shot cloudShot)) {
	for _, bottom := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			for _, shot := range cloudShots {
				fn("cloud-"+shot.name+"-"+map[bool]string{false: "right", true: "bottom"}[bottom]+"-"+map[bool]string{false: "light", true: "dark"}[dark], bottom, dark, shot)
			}
		}
	}
}

func TestCloudPanelSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render the changes panel")
	eachCloudShot(func(name string, bottom, dark bool, shot cloudShot) {
		t.Run(name, func(t *testing.T) {
			d := shot.make(t)
			d.tt.Resize(1360, 820)
			d.tt.SetScale(2)
			d.tt.SetDark(dark)
			if bottom {
				d.a.prefs.PanelPlace = prefs.PanelBottom
			}
			shot.do(d)
			savePNG(t, filepath.Join(dir, name+".png"), d.tt)
		})
	})
}

func TestCloudShotNames(t *testing.T) {
	eachCloudShot(func(name string, _, _ bool, _ cloudShot) { fmt.Println(name) })
}
