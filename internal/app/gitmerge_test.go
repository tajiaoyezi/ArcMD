package app

import (
	"crypto/md5"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

func setupSyncedWebDAVApp(t *testing.T) (*App, *ui.Tester, *appDAVServer) {
	t.Helper()
	dav, srv := newAppDAVServer(t, "alice", "app-pass")
	a, tt := newTestApp(t)
	a.pluginsUI.httpClient = srv.Client()
	a.trashFile = os.RemoveAll

	installCloudSyncViaUI(t, a, tt)
	if err := tt.Click("WebDAV"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	*a.pluginsUI.settings.strBufs["webdavURL"] = srv.URL + "/dav/"
	*a.pluginsUI.settings.strBufs["webdavUsername"] = "alice"
	*a.pluginsUI.settings.secretBufs["webdavPassword"] = "app-pass"
	*a.pluginsUI.settings.spaceBufs[a.state.ActiveSpace().ID] = true
	a.savePluginSettings()
	a.savePendingPluginSecrets()
	tt.Frame()

	// Close settings + library modals.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	return a, tt, dav
}

func TestCloudPanelListsChangesAndShowsThem(t *testing.T) {
	a, tt, _ := setupSyncedWebDAVApp(t)
	sp := a.state.ActiveSpace()

	// Between what changes are paragraphs that do not.
	var baseLines []string
	baseLines = append(baseLines, "# Architecture Overview", "Status: Draft")
	for i := 1; i <= 14; i++ {
		baseLines = append(baseLines, "Paragraph line "+string(rune('A'+i-1))+" — unchanged specification detail.")
	}
	baseLines = append(baseLines, "Footer: v0.1")
	if err := vault.Write(sp.Root, "Architecture.md", strings.Join(baseLines, "\n\n")+"\n"); err != nil {
		t.Fatal(err)
	}

	p := a.findInstalledPlugin(cloudSyncPluginID)
	a.runPluginCommand(p, "sync-now", nil, false)
	tt.Frame()

	// Modify top & bottom of Architecture.md and add Roadmap.md locally.
	modLines := append([]string(nil), baseLines...)
	modLines[1] = "Status: Approved for Release"
	modLines[len(modLines)-1] = "Footer: v1.0"
	if err := vault.Write(sp.Root, "Architecture.md", strings.Join(modLines, "\n\n")+"\n"); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "Roadmap.md", "# Roadmap\n\n- 3-Way Merge\n"); err != nil {
		t.Fatal(err)
	}

	// The toolbar's button opens the panel.
	if err := tt.Click("变更"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	for _, want := range []string{"本机改动", "2", "Architecture", "+2", "−2", "Roadmap", "新建", "2 篇文档等待上传"} {
		if !a.cloud.open || !tt.HasText(want) {
			t.Fatalf("the panel does not show %q: %q", want, tt.Texts())
		}
	}

	// A row shows what changed on the page. What did not is folded, and shows
	// when asked for.
	if err := tt.Click("Architecture"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	middle := "Paragraph line G — unchanged specification detail."
	cmp := a.reviewFor(a.doc)
	if cmp == nil || !tt.HasText("和上次同步时相比") {
		t.Fatalf("the page does not show the changes: %q", tt.Texts())
	}
	page := func() string { return a.reviewFor(a.doc).ed.Text() }
	if strings.Contains(page(), middle) || !strings.Contains(page(), "Approved for Release") || !strings.Contains(page(), "Footer: v0.1") {
		t.Fatalf("the page of changes shows:\n%s", page())
	}
	if err := tt.Click("12 段没有改动"); err != nil {
		t.Fatalf("%v: %q", err, tt.Texts())
	}
	settleGit(tt)
	if !strings.Contains(page(), middle) {
		t.Fatalf("the unchanged lines do not show when asked for:\n%s", page())
	}

	// The menu of a row copies where its file is.
	if err := tt.RightClick("Architecture"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	if err := tt.Click("复制路径"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "Architecture.md" {
		t.Fatalf("clipboard = %q, want Architecture.md", got)
	}

	if err := tt.Click("收起面板"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	if a.cloud.open || tt.HasText("本机改动") {
		t.Fatal("the panel still shows after it was closed")
	}
}

func TestThreeWayMergeCloudSyncConflict(t *testing.T) {
	a, tt, dav := setupSyncedWebDAVApp(t)
	sp := a.state.ActiveSpace()

	// 1. Write initial shared Base version of Welcome.md and sync to WebDAV.
	baseDoc := strings.Join([]string{
		"# Product Sync Plan",
		"",
		"Owner: Core Team",
		"",
		"## Milestone",
		"Target: Q3 Beta",
		"",
		"## Notes",
		"Keep calm and write docs.",
	}, "\n") + "\n"
	if err := vault.Write(sp.Root, "Welcome.md", baseDoc); err != nil {
		t.Fatal(err)
	}
	a.openIn(sp, "Welcome.md")
	a.checkDisk()
	tt.Frame()

	p := a.findInstalledPlugin(cloudSyncPluginID)
	a.runPluginCommand(p, "sync-now", nil, false)
	tt.Frame()

	// 2. Modify Section 1 (non-conflicting) + Section 2 (conflicting) locally.
	localDoc := strings.Join([]string{
		"# Product Sync Plan",
		"",
		"Owner: Core & Desktop Team",
		"",
		"## Milestone",
		"Target: October Local Cut",
		"",
		"## Notes",
		"Keep calm and write docs.",
	}, "\n") + "\n"
	if err := vault.Write(sp.Root, "Welcome.md", localDoc); err != nil {
		t.Fatal(err)
	}
	a.checkDisk()
	tt.Frame()

	// 3. Modify Section 2 (conflicting) + Section 3 (non-conflicting) remotely on WebDAV.
	remoteDoc := strings.Join([]string{
		"# Product Sync Plan",
		"",
		"Owner: Core Team",
		"",
		"## Milestone",
		"Target: November Cloud Release",
		"",
		"## Notes",
		"Synced across S3 and WebDAV.",
	}, "\n") + "\n"
	sum := md5.Sum([]byte(remoteDoc))
	dav.mu.Lock()
	dav.files["/dav/ArcMD/Personal/Welcome.md"] = appDAVObj{
		data:    []byte(remoteDoc),
		etag:    hex.EncodeToString(sum[:]),
		modTime: time.Now().Add(5 * time.Second).UTC(),
	}
	dav.mu.Unlock()

	// 4. Sync -> detects 3-way conflict, creates ZERO "(冲突副本)" files, and says so: nothing opens by itself.
	a.runPluginCommand(p, "sync-now", nil, false)
	settleMerge(tt)

	matches, _ := filepath.Glob(filepath.Join(sp.Root, "Welcome (冲突副本*).md"))
	if len(matches) != 0 {
		t.Fatalf("expected ZERO conflict copy files on disk, got %v", matches)
	}
	for _, want := range []string{"同步完成，1 篇文档需要你决定", "这篇文档在本机和云端都改过", "解决冲突"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q after a sync with a conflict, got %q", want, tt.Texts())
		}
	}
	if a.openMerge(a.doc) != nil {
		t.Fatal("the merge opened by itself")
	}
	m := waitingMerge{a: a, tt: tt}
	m.click(t, "解决冲突")
	at := m.open()
	if at == nil || len(at.places) != 1 || !tt.HasText("还有 1 处需要你决定") {
		t.Fatalf("expected exactly 1 place to decide (non-conflicting sections auto-applied), got: %q", tt.Texts())
	}
	// Non-conflicting edits from both sides are on the page and in the text already.
	if text := at.text(); !strings.Contains(text, "Owner: Core & Desktop Team") || !strings.Contains(text, "Synced across S3 and WebDAV.") {
		t.Fatalf("non-conflicting changes were not auto-merged:\n%s", text)
	}
	if n := at.taken(); n != [2]int{1, 1} {
		t.Fatalf("expected one change taken from each side, got %v", n)
	}

	// 5. Keep both texts of the Milestone.
	m.click(t, "两段都保留")
	if !tt.HasText("已经决定好了") || !tt.HasText("两段都保留了") {
		t.Fatalf("nothing says that all is decided: %q", tt.Texts())
	}

	// 6. Finish -> writes merged document locally, clears conflicts.json, AND pushes merged result to WebDAV!
	m.click(t, "完成合并")
	if m.open() != nil {
		t.Fatal("the merge remained open after save")
	}
	saved, err := vault.Read(sp.Root, "Welcome.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Owner: Core & Desktop Team",
		"Target: October Local Cut",
		"Target: November Cloud Release",
		"Synced across S3 and WebDAV.",
	} {
		if !strings.Contains(saved, want) {
			t.Fatalf("saved Welcome.md missing %q:\n%s", want, saved)
		}
	}
	if len(a.loadPersistedConflicts()) != 0 {
		t.Fatalf("persisted conflicts not cleared: %+v", a.loadPersistedConflicts())
	}

	// Verify WebDAV remote ALSO received the merged result automatically!
	dav.mu.Lock()
	remAfter := string(dav.files["/dav/ArcMD/Personal/Welcome.md"].data)
	dav.mu.Unlock()
	if !strings.Contains(remAfter, "Target: October Local Cut") || !strings.Contains(remAfter, "Target: November Cloud Release") {
		t.Fatalf("merged document was not pushed back to WebDAV:\n%s", remAfter)
	}
}

func TestMarkBaselineResolvedPreservesTargetAndResetsLocalStat(t *testing.T) {
	stateDir := t.TempDir()
	baseFile := filepath.Join(stateDir, "baseline_sp1.json")
	initial := `{"version":1,"target":"s3|https://s3.example.com|bkt|ArcMD/Work","files":{"Note.md":{"localSize":42,"localModNano":123456789,"localSha256":"abc","remoteSize":50,"remoteEtag":"e1","remoteModUnix":100}}}`
	if err := os.WriteFile(baseFile, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	markBaselineResolvedAgainstRemote(stateDir, "sp1", "Note.md", "", 99, "e2", 200)

	pb, ok := readCloudBaseline(stateDir, "sp1")
	if !ok {
		t.Fatal("readCloudBaseline returned ok=false")
	}
	if pb.Target != "s3|https://s3.example.com|bkt|ArcMD/Work" {
		t.Fatalf("Target was lost: %q", pb.Target)
	}
	row := pb.Files["Note.md"]
	if row.LocalSize != -1 || row.LocalModNano != 0 || row.LocalSHA256 != "resolved-pending-upload" {
		t.Fatalf("unexpected row after resolve: %+v", row)
	}
	if row.RemoteSize != 99 || row.RemoteETag != "e2" || row.RemoteModUnix != 200 {
		t.Fatalf("unexpected remote fields: %+v", row)
	}
}

// A record that does not name its cloud may be used with any: a document missing
// there must not be taken for one that was deleted since.
func TestMarkBaselineResolvedNeedsTheRecordOfASync(t *testing.T) {
	const text = "# Note\n\nFrom the cloud.\n"
	for name, c := range map[string]struct{ record, want string }{
		"no record":           {"", "resolved-pending-upload"},
		"a record of a merge": {`{"version":1,"files":{"Other.md":{"localSha256":"resolved-pending-upload"}}}`, "resolved-pending-upload"},
		"a first sync":        {`{"version":1,"target":"s3|bkt|Work","files":{}}`, textSum(text)},
	} {
		t.Run(name, func(t *testing.T) {
			stateDir := t.TempDir()
			if c.record != "" {
				if err := os.WriteFile(filepath.Join(stateDir, "baseline_sp1.json"), []byte(c.record), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			markBaselineResolvedAgainstRemote(stateDir, "sp1", "Note.md", text, 99, "e2", 200)
			pb, _ := readCloudBaseline(stateDir, "sp1")
			if got := pb.Files["Note.md"]; got.LocalSHA256 != c.want || got.RemoteETag != "e2" {
				t.Fatalf("recorded is %+v", got)
			}
			if kept, ok := readCloudBaseSnapshot(stateDir, "sp1", "Note.md"); ok != (c.want == textSum(text)) || ok && kept != text {
				t.Fatalf("kept is %q", kept)
			}
		})
	}
}

func TestThreeWayMergeDiskConflict(t *testing.T) {
	a, tt, w := watchApp(t)
	// Base is initial Welcome.md. Make an unsaved edit in editor, and write conflicting edit on disk.
	a.doc.ed.SetSelection(0, 0)
	a.doc.ed.ReplaceText(nil, "Local Header Note\n\n")
	tt.Frame()

	writeElsewhere(t, a, "Welcome.md", "# Welcome\n\nEdited externally by another tool.\n")
	w.fire(t, a, tt, written("Welcome.md"))

	m := waitingMerge{a: a, tt: tt}
	settleMerge(tt)
	for _, want := range []string{"文件在别处改过，这里还有没保存的修改", "用磁盘上的版本", "保留我的修改", "逐处选择"} {
		if !a.doc.conflict || !tt.HasText(want) {
			t.Fatalf("strip of a disk conflict without %q: conflict=%v texts=%q", want, a.doc.conflict, tt.Texts())
		}
	}
	m.click(t, "逐处选择")
	at := m.open()
	if at == nil {
		t.Fatal("the merge did not open for a disk conflict")
	}
	for len(at.left()) > 0 {
		m.click(t, "两段都保留")
	}
	m.click(t, "完成合并")

	if a.doc.conflict {
		t.Fatal("document conflict flag was not cleared after 3-way merge save")
	}
	diskAfter, err := vault.Read(root(a), "Welcome.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diskAfter, "Local Header Note") || !strings.Contains(diskAfter, "Edited externally by another tool.") {
		t.Fatalf("merged disk document missing expected content:\n%s", diskAfter)
	}
}
