package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo/ui"
)

func TestVersionGraphemeDiffAndMilestones(t *testing.T) {
	a, tt := newTestApp(t)
	if err := writeNative(root(a), "Roadmap.arcmd", "# 发布计划\n\n第一阶段完成 核心引擎 编写与自测。"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("Roadmap.arcmd")
	tt.Frame()

	// Edit a few characters inline to trigger intra-line grapheme spans.
	caretAtEnd(a, tt)
	for range len([]rune(" 编写与自测。")) {
		tt.Key(0, ui.KeyBackspace)
	}
	tt.Type(" 发布与验收。")
	saveSettle(tt)

	a.openVersions()
	tt.Frame()
	if !a.versions.open || len(a.versions.versions) < 2 {
		t.Fatalf("expected versions modal open with >= 2 versions, got %+v", a.versions)
	}
	a.selectVersion(1)
	tt.Frame()

	hasSpans := false
	for _, l := range a.versions.diff {
		if len(l.Spans) > 0 {
			hasSpans = true
			break
		}
	}
	if !hasSpans {
		t.Fatalf("expected intra-line grapheme Spans on diff lines, got %+v", a.versions.diff)
	}
	if !tt.HasText("编写与自测") || !tt.HasText("发布与验收") {
		t.Fatalf("expected grapheme diff fragments in rendered modal: %q", tt.Texts())
	}

	// Create a named milestone from the modal bar.
	if err := tt.Click("保存里程碑…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Type("定稿 v1")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	vs, err := history.List(root(a), "Roadmap.arcmd")
	if err != nil {
		t.Fatal(err)
	}
	foundLabel := false
	for _, ver := range vs {
		if ver.Label == "定稿 v1" && ver.Kept {
			foundLabel = true
		}
	}
	if !foundLabel {
		t.Fatalf("milestone not saved to labels.json: %+v", vs)
	}
	if !tt.HasText("定稿 v1") {
		t.Fatalf("milestone badge not visible in version list: %q", tt.Texts())
	}

	// Filter to milestones only.
	if err := tt.Click("里程碑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.versions.milestonesOnly {
		t.Fatal("expected milestonesOnly filter active")
	}

	// Rename the selected milestone inline via the action button.
	if err := tt.Click("命名里程碑…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.versions.renamingFile == "" {
		t.Fatal("expected inline rename input to open")
	}
	for range len([]rune("定稿 v1")) {
		tt.Key(0, ui.KeyBackspace)
	}
	tt.Type("归档 v2")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if !tt.HasText("归档 v2") {
		t.Fatalf("expected renamed milestone in UI: %q", tt.Texts())
	}
	labelsPath := filepath.Join(root(a), history.Dir, "Roadmap.arcmd", "labels.json")
	data, err := os.ReadFile(labelsPath)
	if err != nil || !strings.Contains(string(data), "归档 v2") {
		t.Fatalf("expected labels.json to contain renamed milestone, err=%v data=%q", err, string(data))
	}
}

// The versions of a database can be compared and brought back.
func TestDatabaseVersions(t *testing.T) {
	a, tt := newTestApp(t)
	a.newDatabaseNamed("", "Tasks")
	settle(tt)
	setTitle := func(title string) {
		t.Helper()
		if err := a.doc.dbView.Store.SetTitle(title); err != nil {
			t.Fatal(err)
		}
	}
	version := func(text string) int {
		t.Helper()
		versions, err := history.List(root(a), a.doc.rel)
		if err != nil {
			t.Fatal(err)
		}
		return slices.IndexFunc(versions, func(v history.Version) bool {
			was, err := history.Read(root(a), a.doc.rel, v)
			return err == nil && strings.Contains(was, text)
		})
	}
	restore := func() {
		t.Helper()
		a.openVersions()
		settle(tt)
		a.selectVersion(len(a.versions.versions) - 1)
		tt.Frame()
		if !tt.HasText("First plan") || !tt.HasText("Second plan") && !tt.HasText("Mine") {
			t.Fatalf("no difference shows: %q", tt.Texts())
		}
		if err := tt.Click("恢复此版本"); err != nil {
			t.Fatal(err)
		}
		settle(tt)
		if got := a.doc.dbView.Store.Database().Title; got != "First plan" || a.versions.open {
			t.Fatalf("the title is %q, still open %v", got, a.versions.open)
		}
	}
	setTitle("First plan")
	if err := history.Record(root(a), a.doc.rel, a.doc.text(), time.Now().Add(-2*time.Hour), false); err != nil {
		t.Fatal(err)
	}
	setTitle("Second plan")
	restore()
	if at := version("Second plan"); at != 1 {
		t.Fatalf("what the database was before is version %d", at)
	}

	// What another program wrote meanwhile is not replaced without a question.
	setTitle("Mine")
	at := filepath.Join(root(a), a.doc.rel)
	theirs := strings.ReplaceAll(a.doc.text(), "Mine", "Theirs")
	if err := os.WriteFile(at, []byte(theirs), 0o644); err != nil {
		t.Fatal(err)
	}
	a.checkDisk()
	settle(tt)
	restore()
	if text, err := os.ReadFile(at); err != nil || string(text) != theirs || !tt.HasText("保留我的修改") {
		t.Fatalf("the file holds %q, %v; asks %v", text, err, tt.HasText("保留我的修改"))
	}
	if at := version("Mine"); at != 0 || tt.HasText("已恢复到") {
		t.Fatalf("what was not saved is version %d; told %q", at, tt.Texts())
	}
}

// A version does not take the place of a locked document, and none is said to
// be back that could not be saved.
func TestVersionOfWhatStaysAsItIs(t *testing.T) {
	const page, board, tasks = "Page.md", "Board.excalidraw.svg", "Tasks.db.md"
	text := func(rel string, n int) string {
		title := fmt.Sprintf("Plan %d", n)
		text, err := "# "+title+"\n", error(nil)
		switch rel {
		case board:
			scene := whiteboard.NewScene()
			scene.Elements = append(scene.Elements, whiteboard.NewElement(whiteboard.KindRectangle, float32(n), 20, 120, 60))
			text, err = encodeWhiteboardFile(rel, scene)
		case tasks:
			text, err = database.EncodeDatabaseMarkdown(database.NewDefault(title, database.SourceConfig{Type: database.SourceFolder}), nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	open := func(t *testing.T, rel string) (a *App, tt *ui.Tester, was, is string) {
		a, tt = newTestApp(t)
		was, is = text(rel, 1), text(rel, 2)
		if err := history.Record(root(a), rel, was, time.Now().Add(-2*time.Hour), false); err != nil {
			t.Fatal(err)
		}
		writePage(t, a, rel, is)
		a.open(rel)
		settle(tt)
		a.openVersions()
		settle(tt)
		a.selectVersion(len(a.versions.versions) - 1)
		tt.Frame()
		return a, tt, was, is
	}
	file := func(a *App, rel string) string {
		text, _ := vault.Read(root(a), rel)
		return text
	}
	const locked = "文档已锁定，解锁后才能恢复"
	for _, rel := range []string{page, board, tasks} {
		t.Run("locked "+rel, func(t *testing.T) {
			a, tt, _, is := open(t, rel)
			if tt.HasText(locked) {
				t.Fatal("it is locked from the start")
			}
			a.setDocumentReadOnly(a.doc, true)
			settle(tt)
			_ = tt.Click("恢复此版本")
			a.restoreVersion()
			saveSettle(tt)
			if got := file(a, rel); got != is || !tt.HasText(locked) || tt.HasText("已恢复到") {
				t.Fatalf("the file has changed: %v; told %q", got != is, tt.Texts())
			}
			a.setDocumentReadOnly(a.doc, false)
			settle(tt)
			if err := tt.Click("恢复此版本"); err != nil {
				t.Fatal(err)
			}
			saveSettle(tt)
			if got := file(a, rel); got == is || !tt.HasText("已恢复到") {
				t.Fatalf("the file has changed: %v; told %q", got != is, tt.Texts())
			}
		})
	}
	for _, rel := range []string{board, tasks} {
		t.Run("not saved "+rel, func(t *testing.T) {
			a, tt, _, _ := open(t, rel)
			at := a.doc.fullPath()
			if err := os.Remove(at); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(at, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click("恢复此版本"); err != nil {
				t.Fatal(err)
			}
			settle(tt)
			if tt.HasText("已恢复到") || !tt.HasText("保存 "+a.doc.title()+" 失败。") {
				t.Fatalf("told %q", tt.Texts())
			}
		})
	}
}

// TestBoardVersionInAConflict does not replace what another program wrote.
func TestBoardVersionInAConflict(t *testing.T) {
	a, tt := newTestApp(t)
	const rel = "Board.excalidraw.svg"
	at := filepath.Join(root(a), rel)
	board := func(x float32) string {
		scene := whiteboard.NewScene()
		scene.Elements = append(scene.Elements, whiteboard.NewElement(whiteboard.KindRectangle, x, 20, 120, 60))
		text, err := encodeWhiteboardFile(rel, scene)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	for i, x := range []float32{10, 20} {
		text := board(x)
		if err := history.Record(root(a), rel, text, time.Now().Add(time.Duration(i-2)*time.Hour), false); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a.open(rel)
	settle(tt)
	a.openVersions()
	settle(tt)
	a.selectVersion(len(a.versions.versions) - 1)
	tt.Frame()
	theirs := board(30)
	if err := os.WriteFile(at, []byte(theirs), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("恢复此版本"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if text, err := os.ReadFile(at); err != nil || string(text) != theirs || !tt.HasText("保留我的修改") || tt.HasText("已恢复到") {
		t.Fatalf("the other program's board is there %v, %v; told %q", string(text) == theirs, err, tt.Texts())
	}
}

const (
	justWritten = "This took the whole afternoon to write."
	unsavedText = "And this is not saved yet."
)

// writtenPage is a page with a line that the user just wrote and that is saved,
// open at its end.
func writtenPage(t *testing.T, rel string) (*App, *ui.Tester) {
	t.Helper()
	a, tt := newTestApp(t)
	if err := writeNative(root(a), rel, "# Work\n\nStart.\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open(rel)
	caretAtEnd(a, tt)
	tt.Type(" " + justWritten)
	saveSettle(tt)
	if text, _ := vault.Read(root(a), rel); !strings.Contains(text, justWritten) {
		t.Fatalf("not saved: %q", text)
	}
	return a, tt
}

// Saves of one session within ten minutes are one version, besides the one
// that the document had before.
func TestWritingOnIsOneVersion(t *testing.T) {
	a, tt := writtenPage(t, "Work.md")
	for range 5 {
		tt.Type(" More.")
		saveSettle(tt)
	}
	versions, err := history.List(root(a), "Work.md")
	if err != nil || len(versions) != 2 || versions[0].Kept || !versions[1].Kept {
		t.Fatalf("versions %+v, %v", versions, err)
	}
}

// The user goes back to a version from before what they just wrote, and then
// to another document, where no undo brings it back.
func TestRestoringAVersionKeepsWhatItReplaces(t *testing.T) {
	for _, rel := range []string{"Work.md", "Work.arcmd"} {
		for _, saved := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, saved %v", rel, saved), func(t *testing.T) {
				a, tt := writtenPage(t, rel)
				if !saved {
					a.prefs.NoAutosave = true
					tt.Type(" " + unsavedText)
				}
				a.openVersions()
				settle(tt)
				a.selectVersion(len(a.versions.versions) - 1)
				tt.Frame()
				if err := tt.Click("恢复此版本"); err != nil {
					t.Fatal(err)
				}
				tt.Key(ui.Cmd, ui.KeyS)
				settle(tt)
				a.open("Welcome.md")
				settle(tt)
				if text, _ := vault.Read(root(a), rel); strings.Contains(text, justWritten) {
					t.Fatalf("the old version is not back: %q", text)
				}
				if versionsWith(t, a, a.state.ActiveSpace(), rel, justWritten) != 1 && saved {
					t.Error("what the user wrote is no version")
				}
				if versionsWith(t, a, a.state.ActiveSpace(), rel, unsavedText) != 1 && !saved {
					t.Error("what the user did not save is no version")
				}
			})
		}
	}
}

// The user closes the document, comes back within minutes and replaces all of
// it. What it had then was the end of a session of its own.
func TestNextSessionKeepsWhatTheLastOneWrote(t *testing.T) {
	a, tt := writtenPage(t, "Work.md")
	a.open("Welcome.md")
	settle(tt)
	a.open("Work.md")
	focusDocument(a, tt)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("x")
	saveSettle(tt)
	a.open("Welcome.md")
	settle(tt)
	if text, _ := vault.Read(root(a), "Work.md"); strings.Contains(text, justWritten) {
		t.Fatalf("the document is not replaced: %q", text)
	}
	if versionsWith(t, a, a.state.ActiveSpace(), "Work.md", justWritten) != 1 {
		t.Error("what the user wrote is no version")
	}
}

// Another program puts an older file in the place of the document, with the
// time that file had, and the user writes on in that.
func TestVersionReplacedByAnOlderFile(t *testing.T) {
	a, tt := writtenPage(t, "Work.md")
	at := a.doc.fullPath()
	if err := os.WriteFile(at, []byte("# Work\n\nOlder.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	then := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(at, then, then); err != nil {
		t.Fatal(err)
	}
	a.checkDisk()
	settle(tt)
	caretAtEnd(a, tt)
	tt.Type(" New.")
	saveSettle(tt)
	if text, _ := vault.Read(root(a), "Work.md"); !strings.Contains(text, "Older. New.") {
		t.Fatalf("the file has %q", text)
	}
	for _, want := range []string{justWritten, "Older."} {
		if versionsWith(t, a, a.state.ActiveSpace(), "Work.md", want) == 0 {
			t.Errorf("no version has %q", want)
		}
	}
}

// A merge takes the place of what the user just wrote.
func TestMergeKeepsWhatItReplaces(t *testing.T) {
	a, tt := writtenPage(t, "Work.md")
	if err := a.doc.saveMerged("# Work\n\nTheirs.\n"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if versionsWith(t, a, a.state.ActiveSpace(), "Work.md", justWritten) != 1 {
		t.Error("what the user wrote is no version")
	}
}

// Another program writes the file while something in the document is not saved,
// and the user puts both together. Nobody else has what they do not take.
func TestDiskMergeKeepsBothSides(t *testing.T) {
	for name, tc := range map[string]struct {
		choice    string
		autosaves bool
	}{
		"the file":                {"采用磁盘上的文件", false},
		"the file, with autosave": {"采用磁盘上的文件", true},
		"what is here":            {"采用这里的修改", false},
	} {
		t.Run(name, func(t *testing.T) {
			a, tt := writtenPage(t, "Work.md")
			a.prefs.NoAutosave = !tc.autosaves
			tt.Type(" " + unsavedText)
			tt.Frame()
			theirs := strings.Replace(mustRead(t, root(a), "Work.md"), justWritten, "Theirs.", 1)
			if err := os.WriteFile(a.doc.fullPath(), []byte(theirs), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.autosaves {
				saveSettle(tt)
			} else {
				a.checkDisk()
				settle(tt)
			}
			for _, button := range []string{"逐处选择", tc.choice, "完成合并"} {
				if err := tt.Click(button); err != nil {
					t.Fatal(err, tt.Texts())
				}
				settleMerge(tt)
			}
			settle(tt)
			if a.openMerge(a.doc) != nil || a.doc.conflict {
				t.Fatal("the merge is not saved")
			}
			for _, want := range []string{justWritten, unsavedText, "Theirs."} {
				if versionsWith(t, a, a.state.ActiveSpace(), "Work.md", want) == 0 {
					t.Errorf("no version has %q", want)
				}
			}
		})
	}
}

// The user pulls while something is not saved, and takes the other side.
func TestGitMergeKeepsWhatWasNotSaved(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.a.prefs.NoAutosave = true
	caretAtEnd(d.a, d.tt)
	d.tt.Type(unsavedText)
	settleMerge(d.tt)
	d.tap("解决冲突")
	d.merge().chooseRest(1)
	settleMerge(d.tt)
	d.tap("完成合并")
	settleGit(d.tt)
	if strings.Contains(d.read(gitDemoMinutes), unsavedText) {
		t.Fatal("the other side is not taken")
	}
	if versionsWith(t, d.a, d.a.state.ActiveSpace(), gitDemoMinutes, unsavedText) == 0 {
		t.Error("what was not saved is no version")
	}
}

// The document of a merge need not be open when the merge is saved.
func TestMergeOfAClosedDocumentKeepsWhatItReplaces(t *testing.T) {
	const page = "# Work\n\nOurs.\n"
	a, tt, _ := setupSyncedWebDAVApp(t)
	if err := vault.Write(root(a), "Work.md", page); err != nil {
		t.Fatal(err)
	}
	a.open("Work.md")
	tt.Frame()
	m := cloudConflict(t, a, "Work.md", "# Work\n\nTheirs.\n")
	a.open("Welcome.md")
	settleMerge(tt)
	if a.residentDocument(m.space.ID, "Work.md") != nil {
		t.Fatal("the document is open")
	}
	m.finish()
	settleMerge(tt)
	if got := mustRead(t, root(a), "Work.md"); got == page || !strings.Contains(got, "Theirs.") {
		t.Fatalf("the file has %q", got)
	}
	versions, err := history.List(a.historyRoot(m.space), "Work.md")
	if err != nil || len(versions) != 2 {
		t.Fatalf("%d versions, %v", len(versions), err)
	}
	for i, want := range []string{"Theirs.", "Ours."} {
		if text, _ := history.Read(a.historyRoot(m.space), "Work.md", versions[i]); !strings.Contains(text, want) {
			t.Errorf("version %d has %q, want %q", i, text, want)
		}
	}
}

// What is not saved is nowhere else, so a merge waits when no version of it can
// be kept.
func TestMergeWaitsWhenNothingCanBeKept(t *testing.T) {
	a, tt := writtenPage(t, "Work.md")
	a.prefs.NoAutosave = true
	tt.Type(" " + unsavedText)
	tt.Frame()
	was := mustRead(t, root(a), "Work.md")
	versions := filepath.Join(a.historyRoot(a.state.ActiveSpace()), filepath.FromSlash(history.Dir))
	if err := os.RemoveAll(versions); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(versions, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.doc.saveMerged("# Work\n\nTheirs.\n"); err == nil {
		t.Error("the merge is saved")
	}
	if got := mustRead(t, root(a), "Work.md"); got != was || !strings.Contains(a.doc.text(), unsavedText) {
		t.Errorf("the file has %q, the editor %q", got, a.doc.text())
	}
}
