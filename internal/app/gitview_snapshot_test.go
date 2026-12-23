package app

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/egoist/mygo/ui"
)

type gitShot struct {
	name string
	make func(t *testing.T) *gitDemo
	do   func(d *gitDemo)
}

var gitShots = []gitShot{
	{"idle", newGitDemo, func(d *gitDemo) { d.changes(3); d.named(); d.show() }},
	{"clean", newGitDemo, func(d *gitDemo) { d.named(); d.show() }},
	{"act", newGitDemo, func(d *gitDemo) { d.changes(3); d.named(); d.a.gitPanel.activity = true; d.show() }},
	{"conf", newGitDemo, func(d *gitDemo) { d.conflict() }},
	{"confact", newGitDemo, func(d *gitDemo) { d.a.gitPanel.activity = true; d.conflict() }},
	{"back", newGitDemo, func(d *gitDemo) {
		d.named()
		d.show()
		d.a.gitRewind(d.at("更新灰度范围"), ui.Element{})
		d.settle()
	}},
	{"empty", newGitSpace, func(d *gitDemo) { d.write(gitDemoMinutes, gitDemoMinutesV2); d.show() }},
	{"noremote", newGitDemo, func(d *gitDemo) {
		d.changes(2)
		d.must(spacegit.SetRemote(d.root, "origin", ""))
		d.show()
	}},
	{"open", newGitDemo, func(d *gitDemo) { d.named(); d.show(); d.click("更新灰度范围") }},
	{"hover", newGitDemo, func(d *gitDemo) {
		d.named()
		d.show()
		d.must(d.tt.Hover("更新灰度范围"))
		d.settle()
	}},
	{"side", newGitDemo, func(d *gitDemo) { d.named(); d.show(); d.click("checkpoint-2") }},
	{"newbranch", newGitDemo, func(d *gitDemo) { d.named(); d.show(); d.a.openBranchCard(); d.settle() }},
	{"branches", newGitDemo, func(d *gitDemo) { d.named(); d.show(); d.click("当前分支：main") }},
	{"more", newGitDemo, func(d *gitDemo) { d.changes(3); d.named(); d.show(); d.click("版本控制的更多操作") }},
	{"how", newGitDemo, func(d *gitDemo) { d.changes(3); d.named(); d.show(); d.click("其他提交方式") }},
	{"ctx", newGitDemo, func(d *gitDemo) {
		d.changes(3)
		d.named()
		d.show()
		d.tt.RightClickAt(d.spot("Ideas"))
		d.settle()
	}},
	{"askpull", newGitDemo, func(d *gitDemo) { d.changes(3); d.named(); d.show(); d.a.gitPull(); d.settle() }},
	{"askback", newGitDemo, func(d *gitDemo) {
		d.changes(3)
		d.named()
		d.show()
		d.must(d.tt.Hover("更新灰度范围"))
		d.settle()
		d.click("回到这个版本")
	}},
	{"askdrop", newGitDemo, func(d *gitDemo) {
		d.changes(3)
		d.named()
		d.show()
		d.tt.RightClickAt(d.spot("Ideas"))
		d.settle()
		d.click("放弃改动…")
	}},
	{"askdel", newGitDemo, func(d *gitDemo) { d.named(); d.show(); d.a.gitAskDelete("checkpoint-2"); d.settle() }},
	{"note", newGitDemo, func(d *gitDemo) { d.changes(3); d.named(); d.show(); d.click("添加备注") }},
	{"many", newGitDemo, func(d *gitDemo) { d.many(); d.named(); d.show() }},
	{"manyall", newGitDemo, func(d *gitDemo) { d.many(); d.named(); d.show(); d.click("还有 14 个文件") }},
	{"toast", newGitDemo, func(d *gitDemo) {
		d.named()
		d.show()
		d.a.gitRewind(d.at("更新灰度范围"), ui.Element{})
		d.settle()
	}},
	{"remote", newGitDemo, func(d *gitDemo) { d.named(); d.show(); d.a.openGitRemoteModal(); d.settle(); d.click("访问令牌") }},
	{"remotessh", newGitDemo, func(d *gitDemo) { d.named(); d.show(); d.a.openGitRemoteModal(); d.settle(); d.click("SSH 密钥") }},
	{"failed", newGitDemo, func(d *gitDemo) {
		d.must(spacegit.SetRemote(d.root, "origin", filepath.Join(d.bare, "gone")))
		d.show()
		d.a.gitPush()
		d.tt.Advance(time.Second)
		d.settle()
	}},
	{"pushing", newGitDemo, func(d *gitDemo) { d.named(); d.show(); d.stuck(); d.a.gitPush(); d.settle() }},
	{"pushact", newGitDemo, func(d *gitDemo) {
		d.named()
		d.a.gitPanel.activity = true
		d.show()
		d.stuck()
		d.a.gitPush()
		d.settle()
	}},
}

func eachGitShot(fn func(name string, bottom, dark bool, shot gitShot)) {
	for _, bottom := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			for _, shot := range gitShots {
				fn("git-"+shot.name+"-"+map[bool]string{false: "right", true: "bottom"}[bottom]+"-"+map[bool]string{false: "light", true: "dark"}[dark], bottom, dark, shot)
			}
		}
	}
}

func TestGitPanelSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render the version control panel")
	eachGitShot(func(name string, bottom, dark bool, shot gitShot) {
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

func TestGitShotNames(t *testing.T) {
	eachGitShot(func(name string, _, _ bool, _ gitShot) { fmt.Println(name) })
}
