package app

import (
	"crypto/md5"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/egoist/mygo/ui"
)

// cloudDemo is a space as the design of the changes panel shows it: it was
// synced at 14:20, and it is 14:35 now.
type cloudDemo struct {
	*gitDemo
	dav  *appDAVServer
	work *space.Space // another space the sync takes
}

const (
	cloudDemoReview    = "季度复盘.md"
	cloudDemoCustomers = "客户名单.db.md"
	cloudDemoContract  = "旧合同说明.md"
)

func newCloudDemo(t *testing.T) *cloudDemo {
	t.Helper()
	d := unsyncedCloudDemo(t)
	d.sync()
	d.syncedAt(d.a.state.ActiveSpace(), 14, 20)
	d.syncedAt(d.work, 14, 20)
	d.a.notices, d.a.undos = nil, nil
	return d
}

// unsyncedCloudDemo is a cloudDemo before its first sync.
func unsyncedCloudDemo(t *testing.T) *cloudDemo {
	t.Helper()
	a, tt, dav := setupSyncedWebDAVApp(t)
	d := &cloudDemo{gitDemo: &gitDemo{t: t, a: a, tt: tt, root: root(a), now: time.Date(2026, 10, 15, 14, 35, 0, 0, time.Local)}, dav: dav}
	a.gitPanel.clock = func() time.Time { return d.now }
	d.write("Welcome.md", gitLines("Welcome", 4))
	d.write(gitDemoIdeas, gitLines("Ideas", 6))
	d.write(gitDemoOld, gitLines("旧版路线图草稿", 9))
	d.write(gitDemoRoadmap, mergeDemoRoadmap[0])
	d.write(gitDemoMinutes, gitDemoMinutesV1)
	d.write(gitDemoPicture, "\x89PNG\r\n\x1a\n\x00first")
	d.work = a.state.Add("工作", t.TempDir())
	d.work.SetIcon("📁", "")
	d.workWrites(cloudDemoReview, gitLines("季度复盘", 12))
	d.workWrites(cloudDemoCustomers, gitLines("客户名单", 9))
	d.workWrites(cloudDemoContract, gitLines("旧合同说明", 5))
	d.takes(a.state.ActiveSpace(), d.work)
	a.refreshTree()
	a.checkDisk()
	return d
}

// takes has the sync take these spaces and no others.
func (d *cloudDemo) takes(spaces ...*space.Space) {
	d.t.Helper()
	d.a.openPluginSettings(cloudSyncPluginID)
	bufs := d.a.pluginsUI.settings.spaceBufs
	for _, on := range bufs {
		*on = false
	}
	for _, sp := range spaces {
		*bufs[sp.ID] = true
	}
	if !d.a.savePluginSettings() {
		d.t.Fatal("setup: the settings were not saved")
	}
	d.a.pluginsUI.settings.open = false
}

func (d *cloudDemo) workWrites(rel, text string) { writeGitTestDoc(d.t, d.work.Root, rel, text) }

// others changes three files of the other space.
func (d *cloudDemo) others() {
	d.t.Helper()
	d.workWrites(cloudDemoReview, gitLines("季度复盘", 9)+strings.Repeat("新的一条。\n", 12))
	d.workWrites(cloudDemoCustomers, gitLines("客户名单", 8)+"周远\n林夏\n")
	d.must(os.Remove(filepath.Join(d.work.Root, cloudDemoContract)))
	for rel, at := range map[string]time.Time{
		cloudDemoReview:    time.Date(2026, 10, 15, 10, 5, 0, 0, time.Local),
		cloudDemoCustomers: time.Date(2026, 10, 14, 17, 30, 0, 0, time.Local),
	} {
		d.must(os.Chtimes(filepath.Join(d.work.Root, rel), at, at))
	}
}

// sync syncs as the button of the panel does.
func (d *cloudDemo) sync() {
	d.t.Helper()
	d.a.cloudSync()
	d.tt.Frame()
}

// syncedAt has the space sp be synced at that time of the demo's day.
func (d *cloudDemo) syncedAt(sp *space.Space, hour, minute int) {
	d.t.Helper()
	at := time.Date(2026, 10, 15, hour, minute, 0, 0, time.Local)
	d.must(os.Chtimes(cloudBaselineFile(d.a.cloudSyncStateDir(), sp.ID), at, at))
}

// cloudHas is what the cloud has of a file of the space sp, and changes it.
func (d *cloudDemo) cloudHas(sp *space.Space, rel string) string {
	d.dav.mu.Lock()
	defer d.dav.mu.Unlock()
	return string(d.dav.files["/dav/ArcMD/"+sp.Name+"/"+rel].data)
}

func (d *cloudDemo) cloudGets(sp *space.Space, rel, text string) {
	sum := md5.Sum([]byte(text))
	d.dav.mu.Lock()
	defer d.dav.mu.Unlock()
	d.dav.files["/dav/ArcMD/"+sp.Name+"/"+rel] = appDAVObj{data: []byte(text), etag: hex.EncodeToString(sum[:]), modTime: time.Date(2026, 10, 15, 13, 47, 0, 0, time.Local).UTC()}
}

// conflicts has both sides change the files, and the next sync find that.
func (d *cloudDemo) conflicts(files ...string) {
	d.t.Helper()
	for _, rel := range files {
		sides := cloudDemoSides(rel)
		d.write(rel, sides[0])
	}
	d.a.checkDisk()
	d.sync()
	for _, rel := range files {
		sides := cloudDemoSides(rel)
		d.writtenAt(rel, sides[1], 14, 25)
		d.cloudGets(d.a.state.ActiveSpace(), rel, sides[2])
	}
	d.a.checkDisk()
}

func cloudDemoSides(rel string) [3]string {
	if rel != gitDemoRoadmap {
		return mergeDemoMinutes
	}
	// Two places to decide about, and one that each side changed alone.
	const plan = "# Q4 产品路线图\n\n## 上线安排\n\n%1，官网和更新日志当天一起发布。\n\n## 风险\n\n%2\n\n## 目标\n\n%3\n\n## 下一步\n\n%4\n"
	side := func(texts ...string) string {
		return strings.NewReplacer("%1", texts[0], "%2", texts[1], "%3", texts[2], "%4", texts[3]).Replace(plan)
	}
	return [3]string{
		side("10 月 18 日上线桌面版", "安装包签名还没有通过审核。", "日活到一万。", "- 周一更新进度。"),
		side("10 月 20 日上线桌面版", "安装包签名还没有通过审核，上线前预留三天处理。", "日活到一万二。", "- 周一更新进度。"),
		side("10 月 25 日上线桌面版", "安装包签名已经提交，周五前会有结果。", "日活到一万。", "- 周一更新进度，周五看一遍数据。"),
	}
}

// diskConflict has another program change the file rel while it is written.
func (d *cloudDemo) diskConflict(rel, was, is, theirs string) {
	d.t.Helper()
	d.a.prefs.NoAutosave = true
	d.a.open(rel)
	settleMerge(d.tt)
	text := d.read(rel)
	at := strings.Index(mergeDocText(d.a.doc), was)
	if at < 0 {
		d.t.Fatalf("setup: no %q in %q", was, mergeDocText(d.a.doc))
	}
	from := ui.UTF16Len(mergeDocText(d.a.doc)[:at])
	d.a.doc.ed.SetSelection(from, from+ui.UTF16Len(was))
	d.a.doc.ed.ReplaceText(nil, is)
	d.tt.Frame()
	d.writtenAt(rel, strings.Replace(text, was, theirs, 1), 14, 30)
	d.a.checkDisk()
	d.tt.Frame()
	if !d.a.doc.conflict {
		d.t.Fatal("setup: no conflict with the disk")
	}
}

// show opens the panel beside a document.
func (d *cloudDemo) show() {
	d.t.Helper()
	d.a.refreshTree()
	d.a.open(gitDemoIdeas)
	d.a.openCloudPanel()
	d.settle()
}

// cloudPlaces runs a test with the panel right of the document and below it.
func cloudPlaces(t *testing.T, run func(t *testing.T, d *cloudDemo)) {
	for _, place := range []string{sideRight, prefs.PanelBottom} {
		t.Run(place, func(t *testing.T) {
			d := newCloudDemo(t)
			d.a.prefs.PanelPlace = place
			d.tt.Resize(1360, 820)
			run(t, d)
		})
	}
}
