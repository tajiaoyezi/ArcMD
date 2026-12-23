package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/merge"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// settleGit runs what the panel does, and what moves in it, to its end.
func settleGit(tt *ui.Tester) {
	for range 6 {
		tt.Frame()
	}
	tt.Advance(3 * time.Second)
	tt.Frame()
}

// gitRemotePair makes an empty remote for the space in dir, pushes to it, and
// returns the folder of someone else who has the same.
func gitRemotePair(t *testing.T, dir string) (other string) {
	t.Helper()
	ctx, bare := context.Background(), t.TempDir()
	if _, err := git.PlainInitWithOptions(bare, &git.PlainInitOptions{
		InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")},
		Bare:        true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := spacegit.SetRemote(dir, "origin", bare); err != nil {
		t.Fatal(err)
	}
	if _, err := spacegit.Push(ctx, dir, spacegit.RemoteConfig{Name: "origin"}); err != nil {
		t.Fatal(err)
	}
	other = t.TempDir()
	if _, err := git.PlainClone(other, false, &git.CloneOptions{URL: bare}); err != nil {
		t.Fatal(err)
	}
	return other
}

func TestGitPanelToggleAndMutex(t *testing.T) {
	a, tt := newTestApp(t)
	if err := vault.Write(root(a), "Hello.md", "# Hello\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("Hello.md")
	tt.Resize(1280, 820)
	tt.Frame()

	// The button in the toolbar opens the panel, right of the document.
	if err := tt.Click("版本控制"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	if !a.gitPanel.open || !a.sideBesideDoc() || a.rightPanelKind() != rightPanelNone {
		t.Fatalf("the button opens the panel beside the document: open=%v kind=%v", a.gitPanel.open, a.rightPanelKind())
	}

	// There, the assistant and the panel take each other's room.
	a.toggleQA()
	settleGit(tt)
	if a.gitPanel.open || !a.qa.open || a.rightPanelKind() != rightPanelQA {
		t.Fatalf("the assistant takes the panel's room: git=%v qa=%v", a.gitPanel.open, a.qa.open)
	}
	a.toggleGitPanel()
	settleGit(tt)
	if !a.gitPanel.open || a.qa.open {
		t.Fatalf("the panel takes the assistant's room: git=%v qa=%v", a.gitPanel.open, a.qa.open)
	}

	// Below the document, it and the assistant show at the same time.
	a.switchSidePlace()
	a.toggleQA()
	settleGit(tt)
	if !a.gitPanel.open || !a.qa.open || a.rightPanelKind() != rightPanelQA {
		t.Fatalf("expected the panel below and the assistant to coexist: git=%v qa=%v", a.gitPanel.open, a.qa.open)
	}

	// Closing the panel leaves the assistant.
	a.toggleGitPanel()
	settleGit(tt)
	if a.gitPanel.open || !a.qa.open {
		t.Fatalf("expected the panel closed and the assistant still open: git=%v qa=%v", a.gitPanel.open, a.qa.open)
	}
}

func TestGitPanelInitCommitAndAnimation(t *testing.T) {
	a, tt := newTestApp(t)
	if err := vault.Write(root(a), "Notes.md", "# Notes\nline 1\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("Notes.md")
	tt.Resize(1280, 860)
	tt.Frame()

	a.openGitPanel()
	settleGit(tt)
	if a.gitPanel.snap.IsRepo {
		t.Fatal("expected space not to be a git repo yet")
	}

	if err := tt.Click("开启 Git"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	if !a.gitPanel.snap.IsRepo || !a.gitPanel.snap.HasHead {
		t.Fatalf("expected initialized repo with initial commit, got %+v", a.gitPanel.snap)
	}

	// Edit file and refresh.
	if err := vault.Write(root(a), "Notes.md", "# Notes\nline 1\nline 2\nline 3\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshGitPanel()
	settleGit(tt)
	if len(a.gitPanel.snap.Changes) != 1 || a.gitPanel.snap.TotalAdded < 2 {
		t.Fatalf("expected 1 modified file with >=2 added lines, got %+v", a.gitPanel.snap)
	}

	// Committing shows the version arriving, and then it rests.
	a.gitPanel.commitMsg = "Add two lines"
	a.gitSubmitCommit()
	tt.Frame()
	if len(a.gitPanel.timeline.Nodes) != 2 {
		t.Fatalf("expected 2 commits on timeline, got %d", len(a.gitPanel.timeline.Nodes))
	}
	if !tt.FrameRequested() {
		t.Fatal("expected the new version to move in right after commit")
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("expected everything at rest two seconds after the commit")
	}
	if !tt.HasText("Add two lines") || !tt.HasText("没有要提交的改动") {
		t.Fatalf("expected the new version and nothing left to commit, got %v", tt.Texts())
	}

	// The activity tells about the commit and its file.
	if err := tt.Click("动态"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	if !tt.HasText("Add two lines") || !tt.HasText("Notes") {
		t.Fatalf("expected commit and file chip in Activity view, got %v", tt.Texts())
	}
}

func TestGitPanelRewindAndDirtyGuard(t *testing.T) {
	a, tt := newTestApp(t)
	dir := root(a)
	if err := vault.Write(dir, "doc.md", "v1\n"); err != nil {
		t.Fatal(err)
	}
	if err := spacegit.Init(dir); err != nil {
		t.Fatal(err)
	}
	tl0, err := spacegit.BuildTimeline(dir, 10)
	if err != nil || len(tl0.Nodes) != 1 {
		t.Fatalf("expected 1 node, got %+v err=%v", tl0, err)
	}
	firstHash := tl0.Nodes[0].Hash

	writeGitTestDoc(t, dir, "doc.md", "v2\n")
	if _, err := spacegit.CommitAll(dir, "Second step", "", "Alice", "a@e.com"); err != nil {
		t.Fatal(err)
	}
	writeGitTestDoc(t, dir, "doc.md", "v3\n")
	if _, err := spacegit.CommitAll(dir, "Third step", "", "Alice", "a@e.com"); err != nil {
		t.Fatal(err)
	}

	a.refreshTree()
	a.open("doc.md")
	tt.Resize(1280, 860)
	a.openGitPanel()
	settleGit(tt)

	// Uncommitted changes ask first instead of being overwritten.
	writeGitTestDoc(t, dir, "doc.md", "dirty local draft\n")
	a.refreshGitPanel()
	a.gitRewind(firstHash, ui.Element{})
	settleGit(tt)
	if a.gitPanel.question == nil || !tt.HasText("先提交现在的 1 个改动？") {
		t.Fatalf("expected to be asked first, got %v", tt.Texts())
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "doc.md")); string(got) != "dirty local draft\n" {
		t.Fatalf("expected dirty draft preserved, got %q", string(got))
	}

	// Saying yes commits them and goes on from the old version on its own
	// branch.
	if err := tt.Click("提交并回到这个版本"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	settleGit(tt)
	if a.gitPanel.question != nil {
		t.Fatal("expected the question gone after going back")
	}
	if a.gitPanel.snap.Branch != "checkpoint-2" {
		t.Fatalf("expected branch checkpoint-2, got %q", a.gitPanel.snap.Branch)
	}
	if len(a.gitPanel.timeline.Sides) != 1 || a.gitPanel.timeline.BranchCount != 2 {
		t.Fatalf("expected one branch left behind and 2 branches, got %+v", a.gitPanel.timeline)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "doc.md")); string(got) != "v1\n" {
		t.Fatalf("expected doc.md rewound to v1, got %q", string(got))
	}
	// Nothing is lost: the draft is the last commit of main.
	a.gitSwitchBranch("main")
	settleGit(tt)
	if got, _ := os.ReadFile(filepath.Join(dir, "doc.md")); string(got) != "dirty local draft\n" {
		t.Fatalf("expected the draft back on main, got %q", string(got))
	}
}

func TestGitPanelRemoteConflictAndThreeWayMerge(t *testing.T) {
	ctx := context.Background()
	a, tt := newTestApp(t)
	dir := root(a)
	writeGitTestDoc(t, dir, "shared.md", "alpha\nbeta\ngamma\n")
	if err := spacegit.Init(dir); err != nil {
		t.Fatal(err)
	}
	other := gitRemotePair(t, dir)
	writeGitTestDoc(t, other, "shared.md", "REMOTE-CHANGE\nbeta\ngamma\n")
	if _, err := spacegit.CommitAll(other, "Remote edits line 1", "", "Lena", "lena@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := spacegit.Push(ctx, other, spacegit.RemoteConfig{Name: "origin"}); err != nil {
		t.Fatal(err)
	}

	writeGitTestDoc(t, dir, "shared.md", "LOCAL-CHANGE\nbeta\ngamma\n")
	if _, err := spacegit.CommitAll(dir, "Local edits line 1", "", "You", "you@example.com"); err != nil {
		t.Fatal(err)
	}

	a.refreshTree()
	a.open("shared.md")
	tt.Resize(1280, 860)
	a.openGitPanel()
	settleGit(tt)

	a.gitPull()
	settleGit(tt)
	if a.gitPanelConflictCount() != 1 {
		t.Fatalf("expected conflict state with 1 conflict, got %d", a.gitPanelConflictCount())
	}
	for _, want := range []string{"需要你决定", "两边都改过 · 1 处冲突", "等你决定", "正在合并远端的提交", "还没完成", "Remote edits line 1"} {
		if !tt.HasText(want) {
			t.Fatalf("expected the panel to show %q, got %v", want, tt.Texts())
		}
	}

	// Resolving takes the local side here, and the last one commits the merge.
	if err := tt.Click("解决「shared」的冲突"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.mergeUI.open || !a.mergeUI.gitMerge || a.mergeUI.session == nil {
		t.Fatalf("expected git 3-way merge modal open")
	}
	if !strings.Contains(a.mergeUI.session.DraftText()+strings.Join(a.mergeUI.session.RightLines, "\n"), "REMOTE-CHANGE") {
		t.Fatal("expected the remote's text to choose from")
	}
	for i := range a.mergeUI.session.Chunks {
		if a.mergeUI.session.Chunks[i].Kind == merge.ChunkConflict {
			a.mergeUI.session.AcceptLeft(i)
		}
	}
	a.commitThreeWayMerge()
	tt.Frame()
	if a.mergeUI.open {
		t.Fatal("expected merge modal closed after resolving last conflict")
	}
	if a.gitPanelConflictCount() != 0 {
		t.Fatalf("expected 0 remaining conflicts, got %d", a.gitPanelConflictCount())
	}
	settleGit(tt)
	got := a.gitPanel.timeline.Nodes[len(a.gitPanel.timeline.Nodes)-1]
	if !got.IsMerge || len(got.Parents) != 2 || !got.IsHead {
		t.Fatalf("expected 2-parent merge commit at HEAD, got %+v", got)
	}
	if tt.HasText("还没完成") || !tt.HasText("合并完成，已经自动提交") {
		t.Fatalf("expected the merge told as done, got %v", tt.Texts())
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "shared.md")); !strings.Contains(string(data), "LOCAL-CHANGE") {
		t.Fatalf("expected resolved content written to disk, got %q", string(data))
	}
}

func TestGitPanelClosedSummaryAndSpaceSwitch(t *testing.T) {
	a, tt := newTestApp(t)
	dirA := root(a)
	writeGitTestDoc(t, dirA, "a.md", "# A\n")
	if err := spacegit.Init(dirA); err != nil {
		t.Fatal(err)
	}
	if err := spacegit.CreateBranch(dirA, "feature-a"); err != nil {
		t.Fatal(err)
	}
	writeGitTestDoc(t, dirA, "a.md", "# A modified\n")

	// Even while closed, a change is noticed after a moment.
	a.onGitSpaceChanged(a.state.ActiveSpace().ID)
	a.refreshTree()
	a.open("a.md")
	tt.Resize(1280, 820)
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	if a.gitPanel.open {
		t.Fatal("panel should still be closed")
	}
	if !a.gitPanel.snap.IsRepo || a.gitPanel.snap.Branch != "feature-a" || len(a.gitPanel.snap.Changes) != 1 {
		t.Fatalf("expected closed summary to track feature-a + 1 dirty file, got %+v", a.gitPanel.snap)
	}
	if got := a.gitBadge(); got != (gitBadge{gitBadgeChanges, 1}) || !tt.HasText("1") {
		t.Fatalf("expected the toolbar's button to count the change, got %+v, texts=%v", got, tt.Texts())
	}

	// A space without Git takes all of that away.
	dirB := t.TempDir()
	writeGitTestDoc(t, dirB, "b.md", "# B\n")
	spB := a.state.Add("Work", dirB)
	a.switchSpace(spB.ID)
	tt.Frame()
	if a.gitPanel.snap.IsRepo || a.gitPanel.snap.Branch != "" || len(a.gitPanel.snap.Changes) != 0 {
		t.Fatalf("expected Space A git state cleared after switching to non-repo Space B, got %+v", a.gitPanel.snap)
	}
	if got := a.gitBadge(); got != (gitBadge{}) {
		t.Fatalf("expected no badge in Space B, got %+v", got)
	}
}

func TestGitPanelComposerFocusStableAndRemotePrompt(t *testing.T) {
	a, tt := newTestApp(t)
	dir := root(a)
	writeGitTestDoc(t, dir, "note.md", "# Note\n")
	if err := spacegit.Init(dir); err != nil {
		t.Fatal(err)
	}
	writeGitTestDoc(t, dir, "note.md", "# Note\nedited\n")
	a.refreshTree()
	a.open("note.md")
	tt.Resize(1280, 860)
	a.openGitPanel()
	settleGit(tt)

	// Reading the repository again leaves the message alone.
	if err := tt.Click("提交说明"); err != nil {
		t.Fatalf("click commit input: %v", err)
	}
	tt.Type("Fix ")
	a.refreshGitPanel()
	tt.Frame()
	tt.Type("header")
	tt.Frame()
	if a.gitPanel.commitMsg != "Fix header" {
		t.Fatalf("expected commit input to keep focus across refresh, got %q", a.gitPanel.commitMsg)
	}

	// Pushing without a remote asks for one instead of silently committing.
	if err := tt.Click("其他提交方式"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	if err := tt.Click("提交并推送"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	if !a.gitPanel.remote.open {
		t.Fatal("expected remote settings to open when pushing without a remote")
	}
	if len(a.gitPanel.snap.Changes) != 1 || a.gitPanel.commitMsg != "Fix header" {
		t.Fatalf("expected uncommitted change and message preserved, got %+v %q", a.gitPanel.snap.Changes, a.gitPanel.commitMsg)
	}
	a.closeGitRemoteModal()
}

func TestGitPanelMultiConflictSequenceAbortAndBinary(t *testing.T) {
	ctx := context.Background()
	a, tt := newTestApp(t)
	dir := root(a)
	binBase := "\x89PNG\r\n\x1a\n\x00BASE"
	binRem := "\x89PNG\r\n\x1a\n\x00REMOTE"
	binLoc := "\x89PNG\r\n\x1a\n\x00LOCAL"

	writeGitTestDoc(t, dir, "first.md", "one\n")
	writeGitTestDoc(t, dir, "second.md", "two\n")
	writeGitTestDoc(t, dir, "img.png", binBase)
	if err := spacegit.Init(dir); err != nil {
		t.Fatal(err)
	}
	other := gitRemotePair(t, dir)
	writeGitTestDoc(t, other, "first.md", "REMOTE-1\n")
	writeGitTestDoc(t, other, "second.md", "REMOTE-2\n")
	writeGitTestDoc(t, other, "img.png", binRem)
	writeGitTestDoc(t, other, "extra.md", "remote extra\n")
	if _, err := spacegit.CommitAll(other, "Remote multi", "", "Lena", "l@e.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := spacegit.Push(ctx, other, spacegit.RemoteConfig{Name: "origin"}); err != nil {
		t.Fatal(err)
	}

	writeGitTestDoc(t, dir, "first.md", "LOCAL-1\n")
	writeGitTestDoc(t, dir, "second.md", "LOCAL-2\n")
	writeGitTestDoc(t, dir, "img.png", binLoc)
	if _, err := spacegit.CommitAll(dir, "Local multi", "", "You", "y@e.com"); err != nil {
		t.Fatal(err)
	}

	a.refreshTree()
	a.open("first.md")
	tt.Resize(1280, 860)
	a.openGitPanel()
	settleGit(tt)

	// Pull produces 3 conflicts (first.md, img.png, second.md) + writes extra.md.
	a.gitPull()
	settleGit(tt)
	if a.gitPanelConflictCount() != 3 {
		t.Fatalf("expected 3 conflicts, got %d", a.gitPanelConflictCount())
	}

	// Abort merge rolls back extra.md and clears conflict state.
	if err := tt.Click("放弃合并"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	if a.gitPanelConflictCount() != 0 {
		t.Fatalf("expected 0 conflicts after abort, got %d", a.gitPanelConflictCount())
	}
	if _, err := os.Stat(filepath.Join(dir, "extra.md")); !os.IsNotExist(err) {
		t.Fatalf("expected extra.md rolled back on abort, err=%v", err)
	}
	for rel, want := range map[string]string{"first.md": "LOCAL-1\n", "second.md": "LOCAL-2\n", "img.png": binLoc} {
		if got, _ := os.ReadFile(filepath.Join(dir, rel)); string(got) != want {
			t.Fatalf("expected %s as before the pull, got %q", rel, got)
		}
	}

	// Pull again and resolve all 3 conflicts cleanly without race re-opening first.md.
	a.gitPull()
	settleGit(tt)
	a.gitOpenNextConflict()
	tt.Frame()
	if !a.mergeUI.open || a.mergeUI.rel != "first.md" {
		t.Fatalf("expected first.md opened first, got open=%v rel=%q", a.mergeUI.open, a.mergeUI.rel)
	}
	a.mergeUI.session.AcceptAllLeft()
	a.commitThreeWayMerge()
	tt.Frame()

	// Next conflict in alphabetical order is img.png (binary), so modal closes and focuses panel; resolve binary to remote.
	if a.mergeUI.open {
		t.Fatalf("expected binary conflict not to open text merge modal, got rel=%q", a.mergeUI.rel)
	}
	settleGit(tt)
	if err := tt.Click("解决「img.png」的冲突"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	if err := tt.Click("采用远端的版本"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	if got, _ := os.ReadFile(filepath.Join(dir, "img.png")); string(got) != binRem {
		t.Fatalf("expected binary img.png resolved to remote bytes, got %q", string(got))
	}
	if a.gitPanelConflictCount() != 1 || !tt.HasText("已合并") {
		t.Fatalf("expected the resolved files to stay in the list, got %d open, %v", a.gitPanelConflictCount(), tt.Texts())
	}

	// Now resolve the final text conflict (second.md) -> auto-creates 2-parent merge commit.
	a.gitOpenNextConflict()
	tt.Frame()
	if !a.mergeUI.open || a.mergeUI.rel != "second.md" {
		t.Fatalf("expected second.md opened next (never re-opening first.md), got open=%v rel=%q", a.mergeUI.open, a.mergeUI.rel)
	}
	a.mergeUI.session.AcceptAllRight()
	a.commitThreeWayMerge()
	settleGit(tt)
	if a.mergeUI.open || a.gitPanelConflictCount() != 0 || a.gitPanel.snap.PendingMerge != nil {
		t.Fatalf("expected all conflicts resolved and merge committed, open=%v conflicts=%d", a.mergeUI.open, a.gitPanelConflictCount())
	}
	for rel, want := range map[string]string{"first.md": "LOCAL-1\n", "second.md": "REMOTE-2\n", "img.png": binRem, "extra.md": "remote extra\n"} {
		if got, _ := os.ReadFile(filepath.Join(dir, rel)); string(got) != want {
			t.Fatalf("expected the chosen %s, got %q", rel, got)
		}
	}
}

func TestGitPanelDiscardBranchAndFoldedTopBar(t *testing.T) {
	a, tt := newTestApp(t)
	dir := root(a)
	writeGitTestDoc(t, dir, "doc.md", "clean\n")
	if err := spacegit.Init(dir); err != nil {
		t.Fatal(err)
	}
	writeGitTestDoc(t, dir, "doc.md", "dirty edit\n")
	a.refreshTree()
	a.open("doc.md")
	tt.Resize(1280, 860)
	a.openGitPanel()
	settleGit(tt)

	// Discarding asks, and then restores "clean\n".
	a.gitAskDiscard("doc.md", ui.Element{})
	settleGit(tt)
	if len(a.gitPanel.snap.Changes) != 1 {
		t.Fatal("expected nothing discarded before the answer")
	}
	if err := tt.Click("放弃改动"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	if len(a.gitPanel.snap.Changes) != 0 {
		t.Fatalf("expected 0 changes after discard, got %+v", a.gitPanel.snap.Changes)
	}
	if got := a.doc.text(); strings.TrimSpace(got) != "clean" {
		t.Fatalf("expected live open document reloaded to clean, got %q", got)
	}

	// Create and switch/delete branch.
	a.openBranchCard()
	settleGit(tt)
	tt.Type("draft-v2")
	if err := tt.Click("创建并切换"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	if a.gitPanel.snap.Branch != "draft-v2" {
		t.Fatalf("expected active branch draft-v2, got %q", a.gitPanel.snap.Branch)
	}
	a.gitSwitchBranch("main")
	settleGit(tt)
	a.gitAskDelete("draft-v2")
	settleGit(tt)
	if len(a.gitPanel.snap.Branches) != 2 {
		t.Fatal("expected no branch deleted before the answer")
	}
	if err := tt.Click("删除"); err != nil {
		t.Fatal(err)
	}
	settleGit(tt)
	if len(a.gitPanel.snap.Branches) != 1 {
		t.Fatalf("expected 1 remaining branch after delete, got %+v", a.gitPanel.snap.Branches)
	}

	// With the sidebar folded into the bar at the top, the button is there.
	a.toggleSidebar()
	settleGit(tt)
	if err := tt.Click("收起面板"); err != nil {
		t.Fatalf("collapse git panel: %v", err)
	}
	settleGit(tt)
	if a.gitPanel.open {
		t.Fatal("expected the panel closed")
	}
	if err := tt.Click("版本控制"); err != nil {
		t.Fatalf("expected Git button accessible when sidebar is folded into topTabBar: %v", err)
	}
	if !a.gitPanel.open {
		t.Fatal("expected Git panel reopened from folded top bar")
	}
}

var _ = prefs.PanelBottom
