package app

import (
	"fmt"
	"os"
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
	{"manyall", newGitDemo, func(d *gitDemo) { d.many(); d.named(); d.show(); d.click(gitPlural("还有 %d 个文件", 14)) }},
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
	{"filters", newGitDemo, func(d *gitDemo) {
		d.must(os.WriteFile(filepath.Join(d.root, ".gitattributes"), []byte("*.psd filter=lfs\n"), 0o644))
		d.show()
	}},
	{"narrow", newGitDemo, func(d *gitDemo) { d.changes(3); d.named(); d.tt.Resize(960, 720); d.show() }},
	{"narrowmany", newGitDemo, func(d *gitDemo) {
		d.many()
		d.named()
		d.tt.Resize(960, 720)
		d.show()
		d.click("添加备注")
	}},
	{"narrowconf", newGitDemo, func(d *gitDemo) { d.tt.Resize(960, 720); d.conflict() }},
	{"tight", newGitDemo, func(d *gitDemo) { d.changes(3); d.named(); d.tight(); d.click("更新灰度范围") }},
	{"tightact", newGitDemo, func(d *gitDemo) { d.a.gitPanel.activity = true; d.conflict(); d.tight() }},
	{"assistant", newGitDemo, func(d *gitDemo) { d.changes(3); d.named(); d.show(); d.a.toggleQA(); d.settle() }},
	{"badge", newGitDemo, func(d *gitDemo) { d.changes(3); d.show(); d.a.closeGitPanel(); d.settle() }},
	{"badgeconf", newGitDemo, func(d *gitDemo) { d.conflict(); d.a.closeGitPanel(); d.settle() }},
	{"badgebusy", newGitDemo, func(d *gitDemo) { d.show(); d.stuck(); d.a.gitPush(); d.a.closeGitPanel(); d.settle() }},
	{"badgefailed", newGitDemo, func(d *gitDemo) {
		d.must(spacegit.SetRemote(d.root, "origin", filepath.Join(d.bare, "gone")))
		d.show()
		d.a.gitPush()
		d.tt.Advance(time.Second)
		d.settle()
		d.a.closeGitPanel()
		d.settle()
	}},
}

// tight has the panel right of a document that has no room for it there.
func (d *gitDemo) tight() {
	d.t.Helper()
	d.tt.Resize(960, 820)
	d.show()
	if d.a.sideBelow() {
		d.a.switchSidePlace()
	}
	d.settle()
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
