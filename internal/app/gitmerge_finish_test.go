package app

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

const (
	mergeOld    = "# Plan\n\nTarget: OLD\n\nTail\n"
	mergeLocal  = "# Plan\n\nTarget: LOCAL\n\nTail\n"
	mergeRemote = "# Plan\n\nTarget: REMOTE\n\nTail\n"
)

// waitingMerge is Welcome.md with one conflict in the open merge window.
type waitingMerge struct {
	a  *App
	tt *ui.Tester
	// pending counts the conflicts still to be merged; shared is the copy the
	// other devices get: the cloud's file, or the one in the last Git commit.
	pending func() int
	shared  func() string
}

// eachMerge runs test for a conflict of Cloud Sync and for one of a Git pull,
// which finish in the same window.
func eachMerge(t *testing.T, test func(t *testing.T, m waitingMerge)) {
	t.Helper()
	for name, open := range map[string]func(*testing.T) waitingMerge{
		"cloud": func(t *testing.T) waitingMerge { return cloudMerge(t, "Welcome.md") },
		"git":   gitMerge,
	} {
		t.Run(name, func(t *testing.T) {
			m := open(t)
			m.tt.Frame()
			if !m.a.mergeUI.open || m.a.mergeUI.session.UnresolvedConflicts() != 1 || m.pending() != 1 {
				t.Fatalf("setup: open=%v pending=%d", m.a.mergeUI.open, m.pending())
			}
			test(t, m)
		})
	}
}

func cloudMerge(t *testing.T, files ...string) waitingMerge {
	a, tt, dav := setupSyncedWebDAVApp(t)
	sp := a.state.ActiveSpace()
	a.openIn(sp, files[0])
	write := func(text string) {
		for _, rel := range files {
			if err := vault.Write(sp.Root, rel, text); err != nil {
				t.Fatal(err)
			}
		}
		a.checkDisk()
		tt.Frame()
		a.runPluginCommand(a.findInstalledPlugin(cloudSyncPluginID), "sync-now", nil, false)
		tt.Frame()
	}
	write(mergeOld)
	const cloud = "/dav/ArcMD/Personal/"
	sum := md5.Sum([]byte(mergeRemote))
	dav.mu.Lock()
	for _, rel := range files {
		dav.files[cloud+rel] = appDAVObj{data: []byte(mergeRemote), etag: hex.EncodeToString(sum[:]), modTime: time.Now().Add(5 * time.Second).UTC()}
	}
	dav.mu.Unlock()
	write(mergeLocal)
	return waitingMerge{a, tt, func() int { return len(a.loadPersistedConflicts()) }, func() string {
		dav.mu.Lock()
		defer dav.mu.Unlock()
		return string(dav.files[cloud+files[0]].data)
	}}
}

func gitMerge(t *testing.T) waitingMerge {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	a, tt := newTestApp(t)
	dir, bare, other := root(a), t.TempDir(), t.TempDir()
	_, err := git.PlainInitWithOptions(bare, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")}, Bare: true})
	must(err)
	writeGitTestDoc(t, dir, "Welcome.md", mergeOld)
	must(spacegit.Init(dir))
	must(spacegit.SetRemote(dir, "origin", bare))
	origin := spacegit.RemoteConfig{Name: "origin"}
	_, err = spacegit.Push(context.Background(), dir, origin)
	must(err)
	_, err = git.PlainClone(other, false, &git.CloneOptions{URL: bare})
	must(err)
	writeGitTestDoc(t, other, "Welcome.md", mergeRemote)
	_, err = spacegit.CommitAll(other, "Remote edit", "", "Lena", "lena@example.com")
	must(err)
	_, err = spacegit.Push(context.Background(), other, origin)
	must(err)
	writeGitTestDoc(t, dir, "Welcome.md", mergeLocal)
	_, err = spacegit.CommitAll(dir, "Local edit", "", "You", "you@example.com")
	must(err)
	a.openIn(a.state.ActiveSpace(), "Welcome.md")
	a.checkDisk()
	a.openGitPanel()
	a.gitPull()
	tt.Frame()
	a.gitOpenNextConflict()
	return waitingMerge{a, tt, a.gitPanelConflictCount, func() string {
		repo, err := git.PlainOpen(dir)
		must(err)
		head, err := repo.Head()
		must(err)
		commit, err := repo.CommitObject(head.Hash())
		must(err)
		file, err := commit.File("Welcome.md")
		must(err)
		text, err := file.Contents()
		must(err)
		return text
	}}
}

func (m waitingMerge) click(t *testing.T, label string) {
	t.Helper()
	if err := m.tt.Click(label); err != nil {
		t.Fatal(err)
	}
	m.tt.Frame()
}

// finishAnyway checks that the finish button is off, then does what it does.
func (m waitingMerge) finishAnyway(t *testing.T) {
	t.Helper()
	if button, ok := m.tt.AccessNamed("完成合并并保存"); !ok || !button.Disabled {
		t.Errorf("the finish button is on: %+v", button)
	}
	m.a.commitThreeWayMerge()
	m.tt.Frame()
}

func (m waitingMerge) file(t *testing.T) string {
	t.Helper()
	text, err := vault.Read(root(m.a), "Welcome.md")
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// wantWaiting checks that nothing was merged: the window, the conflict, the
// file and the other devices' copy are as they were.
func (m waitingMerge) wantWaiting(t *testing.T, why, shared string) {
	t.Helper()
	if !m.a.mergeUI.open || m.pending() != 1 {
		t.Fatalf("%s: window open=%v, conflicts waiting=%d", why, m.a.mergeUI.open, m.pending())
	}
	if got := m.file(t); got != mergeLocal {
		t.Fatalf("%s: file is %q", why, got)
	}
	if got := m.shared(); got != shared {
		t.Fatalf("%s: shared copy is %q, was %q", why, got, shared)
	}
}

// wantMerged checks that the merge finished with text everywhere.
func (m waitingMerge) wantMerged(t *testing.T, text string) {
	t.Helper()
	if m.a.mergeUI.open || m.pending() != 0 {
		t.Fatalf("window open=%v, conflicts waiting=%d", m.a.mergeUI.open, m.pending())
	}
	if file, shared, doc := m.file(t), m.shared(), m.a.doc.text(); file != text || shared != text || doc != text {
		t.Fatalf("want %q\nfile   %q\nshared %q\neditor %q", text, file, shared, doc)
	}
}

func TestMergeWaitsForEveryConflict(t *testing.T) {
	eachMerge(t, func(t *testing.T, m waitingMerge) {
		shared := m.shared()
		m.finishAnyway(t)
		m.wantWaiting(t, "nothing decided", shared)
		if !m.tt.HasText("还有 1 处冲突没有决定，决定后才能保存。") {
			t.Fatalf("nothing says what is missing: %q", m.tt.Texts())
		}

		m.click(t, "Target: OLD")
		m.finishAnyway(t)
		m.wantWaiting(t, "old line only clicked", shared)

		m.click(t, "自由编辑结果")
		m.finishAnyway(t)
		m.wantWaiting(t, "free editor only opened", shared)

		m.click(t, "三栏对比")
		m.click(t, "采纳右侧修改")
		m.click(t, "完成合并并保存")
		m.wantMerged(t, mergeRemote)
	})
}

// Finishing a file goes on to the next one, which waits for its own answer.
func TestMergeNextFileWaitsToo(t *testing.T) {
	m := cloudMerge(t, "Welcome.md", "Journal/Ideas.md")
	for left := 2; left > 0; left-- {
		rel := m.a.mergeUI.rel
		if !m.tt.HasText("三栏合并 · " + vault.Title(rel)) {
			t.Errorf("the window does not show %s: %q", rel, m.tt.Texts())
		}
		m.finishAnyway(t)
		if !m.a.mergeUI.open || m.a.mergeUI.rel != rel || m.pending() != left {
			t.Fatalf("%s: open=%v rel=%q pending=%d, want %d", rel, m.a.mergeUI.open, m.a.mergeUI.rel, m.pending(), left)
		}
		m.click(t, "Target: OLD")
		m.tt.Key(ui.Cmd, ui.KeyA)
		m.tt.Type("Target: BOTH")
		m.tt.Key(0, ui.KeyEnter)
		m.click(t, "完成合并并保存")
		text, err := vault.Read(root(m.a), rel)
		if err != nil || text != "# Plan\n\nTarget: BOTH\n\nTail\n" || m.pending() != left-1 {
			t.Fatalf("%s: file=%q err=%v pending=%d", rel, text, err, m.pending())
		}
	}
	if m.a.mergeUI.open {
		t.Fatal("window still open")
	}
}

func TestMergeTypedLineDecidesConflict(t *testing.T) {
	eachMerge(t, func(t *testing.T, m waitingMerge) {
		m.click(t, "Target: OLD")
		m.tt.Key(ui.Cmd, ui.KeyA)
		m.tt.Type("Target: BOTH")
		m.click(t, "完成合并并保存")
		m.wantMerged(t, "# Plan\n\nTarget: BOTH\n\nTail\n")
	})
}

// The free editor starts from a text with both versions of a conflict, so
// that a change elsewhere cannot finish the merge without either.
func TestMergeFreeEditorKeepsBothVersions(t *testing.T) {
	eachMerge(t, func(t *testing.T, m waitingMerge) {
		m.click(t, "自由编辑结果")
		if err := m.tt.Focus("合并结果全文编辑"); err != nil {
			t.Fatal(err)
		}
		m.tt.Type("!")
		m.click(t, "完成合并并保存")
		if m.a.mergeUI.open || m.pending() != 0 {
			t.Fatalf("window open=%v, conflicts waiting=%d", m.a.mergeUI.open, m.pending())
		}
		for _, text := range []string{m.file(t), m.shared()} {
			if !strings.Contains(text, "Target: LOCAL") || !strings.Contains(text, "Target: REMOTE") || strings.Contains(text, "OLD") {
				t.Fatalf("saved %q", text)
			}
		}
	})
}

func TestMergeWaitsForLockedDocument(t *testing.T) {
	const locked = "文档已锁定，解锁后才能保存合并结果。"
	eachMerge(t, func(t *testing.T, m waitingMerge) {
		shared := m.shared()
		m.a.setDocumentReadOnly(m.a.doc, true)
		m.click(t, "采纳右侧修改")
		if !m.tt.HasText(locked) {
			t.Errorf("nothing says that the document is locked: %q", m.tt.Texts())
		}
		m.finishAnyway(t)
		m.wantWaiting(t, "document locked", shared)
		m.click(t, "解锁文档")
		if m.a.doc.ed.ReadOnly || m.a.doc.space.IsReadOnly("Welcome.md") {
			t.Fatal("document still locked")
		}
		m.click(t, "完成合并并保存")
		m.wantMerged(t, mergeRemote)
	})
}

// A locked document that no editor shows is as locked as an open one.
func TestMergeWaitsForLockedClosedDocument(t *testing.T) {
	m := cloudMerge(t, "Welcome.md")
	m.a.openIn(m.a.state.ActiveSpace(), "Journal/Ideas.md")
	m.tt.Frame()
	sp := m.a.state.ActiveSpace()
	if m.a.residentDocument(sp.ID, "Welcome.md") != nil {
		t.Fatal("Welcome.md is still open")
	}
	sp.SetReadOnly("Welcome.md", true)
	m.a.mergeUI.session.AcceptAllRight()
	m.a.modelChanged()
	m.tt.Frame()
	m.finishAnyway(t)
	m.wantWaiting(t, "document locked", mergeRemote)
	m.click(t, "解锁文档")
	m.click(t, "完成合并并保存")
	if sp.IsReadOnly("Welcome.md") || m.a.mergeUI.open || m.pending() != 0 || m.file(t) != mergeRemote {
		t.Fatalf("open=%v pending=%d file=%q", m.a.mergeUI.open, m.pending(), m.file(t))
	}
}

func TestDiskMergeWaitsForLockedDocument(t *testing.T) {
	a, tt, w := watchApp(t)
	a.doc.ed.SetSelection(0, 0)
	a.doc.ed.ReplaceText(nil, "Mine ")
	tt.Frame()
	const theirs = "# Theirs\n\nEdited by another tool.\n"
	writeElsewhere(t, a, "Welcome.md", theirs)
	w.fire(t, a, tt, written("Welcome.md"))
	a.setDocumentReadOnly(a.doc, true)
	a.openMergeForDiskConflict(a.doc)
	a.mergeUI.session.AcceptAllRight()
	a.modelChanged()
	tt.Frame()
	mine := a.doc.text()
	a.commitThreeWayMerge()
	tt.Frame()
	disk, err := vault.Read(root(a), "Welcome.md")
	if err != nil {
		t.Fatal(err)
	}
	if !a.mergeUI.open || !a.doc.conflict || disk != theirs || a.doc.text() != mine {
		t.Fatalf("open=%v conflict=%v disk=%q editor=%q", a.mergeUI.open, a.doc.conflict, disk, a.doc.text())
	}
	if err := tt.Click("解锁文档"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("完成合并并保存"); err != nil {
		t.Fatal(err)
	}
	if a.mergeUI.open || a.doc.conflict || a.doc.text() != theirs {
		t.Fatalf("open=%v conflict=%v editor=%q", a.mergeUI.open, a.doc.conflict, a.doc.text())
	}
}

// failWrites makes every write to the active space fail until the function
// it returns is called.
func failWrites(t *testing.T, a *App) (restore func()) {
	t.Helper()
	sp := a.state.ActiveSpace()
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dir := sp.Root
	sp.Root = filepath.Join(blocker, "space")
	return func() { sp.Root = dir }
}

func TestMergeSaveFailureKeepsConflict(t *testing.T) {
	for _, source := range []bool{false, true} {
		name := "rich"
		if source {
			name = "source"
		}
		t.Run(name, func(t *testing.T) {
			eachMerge(t, func(t *testing.T, m waitingMerge) {
				shared := m.shared()
				if source {
					m.a.toggleSource()
				}
				m.click(t, "采纳右侧修改")
				restore := failWrites(t, m.a)
				m.click(t, "完成合并并保存")
				if !m.tt.HasText("保存合并结果失败") {
					t.Fatalf("nothing says that saving failed: %q", m.tt.Texts())
				}
				restore()
				m.wantWaiting(t, "file not written", shared)
				if m.a.mergeUI.session.UnresolvedConflicts() != 0 {
					t.Fatal("the user's choice is gone")
				}
				if m.a.doc.text() != mergeLocal || m.a.doc.dirty() || m.a.doc.saveErr != nil {
					t.Fatalf("editor kept the unsaved merge: %q dirty=%v err=%v", m.a.doc.text(), m.a.doc.dirty(), m.a.doc.saveErr)
				}
				m.click(t, "完成合并并保存")
				m.wantMerged(t, mergeRemote)
			})
		})
	}
}

// In source mode the rich model lags behind the text, which a failed merge
// must not bring back.
func TestMergeSaveFailureKeepsSourceEdits(t *testing.T) {
	a, tt, w := watchApp(t)
	a.toggleSource()
	tt.Frame()
	const mine, theirs = "# Mine\n\n*  odd   list\n", "# Theirs\n"
	a.doc.preview = mine
	a.modelChanged()
	tt.Frame()
	writeElsewhere(t, a, "Welcome.md", theirs)
	w.fire(t, a, tt, written("Welcome.md"))
	if !a.doc.conflict {
		t.Fatal("setup: no conflict")
	}
	a.openMergeForDiskConflict(a.doc)
	a.mergeUI.session.AcceptAllRight()
	restore := failWrites(t, a)
	a.commitThreeWayMerge()
	restore()
	tt.Frame()
	if !a.mergeUI.open || !a.doc.conflict || a.doc.text() != mine {
		t.Fatalf("open=%v conflict=%v editor=%q", a.mergeUI.open, a.doc.conflict, a.doc.text())
	}
	a.commitThreeWayMerge()
	tt.Frame()
	if a.mergeUI.open || a.doc.conflict || a.doc.text() != theirs {
		t.Fatalf("open=%v conflict=%v editor=%q", a.mergeUI.open, a.doc.conflict, a.doc.text())
	}
}

// Once the file has the merge, the editor gets it and is saved like any other.
// What another program writes in between is not lost, and when that save fails,
// it can be tried again.
func TestMergeIsSavedBeforeTheEditorHasIt(t *testing.T) {
	const merged, newer = "# Merged\n\nBoth\n", "# Newer\n"
	for name, source := range map[string]bool{"rich": false, "source": true} {
		// save returns the document once the merge is saved, while between
		// comes right after the file has it.
		save := func(t *testing.T, between func(file string)) (*App, *document) {
			t.Helper()
			a, tt := newTestApp(t)
			if source {
				a.toggleSource()
			}
			tt.Frame()
			d := a.doc
			changed := d.ed.Engine.OnChange
			d.ed.Engine.OnChange = func() {
				d.ed.Engine.OnChange = changed
				if disk, err := readFile(d.space, d.rel); err != nil || disk != merged {
					t.Fatalf("the file has %q, %v", disk, err)
				}
				between(d.fullPath())
				changed()
			}
			if err := d.saveMerged(merged); err != nil {
				t.Fatal(err)
			}
			if d.text() != merged {
				t.Fatalf("the editor has %q", d.text())
			}
			return a, d
		}
		t.Run(name+", written since", func(t *testing.T) {
			_, d := save(t, func(file string) {
				if err := os.WriteFile(file, []byte(newer), 0o644); err != nil {
					t.Fatal(err)
				}
			})
			if disk, err := readFile(d.space, d.rel); err != nil || disk != newer || !d.conflict || d.diskNow != newer {
				t.Fatalf("the file has %q, %v, conflict=%v with %q", disk, err, d.conflict, d.diskNow)
			}
		})
		t.Run(name+", not saved again", func(t *testing.T) {
			let := func() {}
			a, d := save(t, func(file string) { let = fsutil.Leave(file) })
			if d.saveErr == nil || !d.dirty() || d.conflict {
				t.Fatalf("saveErr=%v dirty=%v conflict=%v", d.saveErr, d.dirty(), d.conflict)
			}
			let()
			if !a.flush() || d.dirty() || d.conflict || d.missing {
				t.Fatalf("saveErr=%v dirty=%v conflict=%v missing=%v", d.saveErr, d.dirty(), d.conflict, d.missing)
			}
		})
	}
}

// What another program writes while the merge is open is in none of its texts.
// Saving leaves it alone, and the merge starts again with it.
func TestMergeKeepsNewerFile(t *testing.T) {
	const newer = "# Plan\n\nTarget: LOCAL\n\nTail\n\nWritten since\n"
	for name, told := range map[string]bool{"unnoticed": false, "reloaded": true} {
		t.Run(name, func(t *testing.T) {
			eachMerge(t, func(t *testing.T, m waitingMerge) {
				shared := m.shared()
				m.click(t, "采纳右侧修改")
				writeGitTestDoc(t, root(m.a), "Welcome.md", newer)
				if told {
					m.a.checkDisk()
				}
				m.click(t, "完成合并并保存")
				if !m.a.mergeUI.open || m.pending() != 1 || m.file(t) != newer || m.shared() != shared {
					t.Fatalf("open=%v pending=%d file=%q", m.a.mergeUI.open, m.pending(), m.file(t))
				}
				m.a.mergeUI.open = false
				m.a.checkDisk()
				if m.a.doc.conflict {
					m.a.useDisk()
				}
				for _, cf := range m.a.loadPersistedConflicts() {
					m.a.openMergeForConflict(cf)
				}
				if !m.a.mergeUI.open {
					m.a.gitOpenNextConflict()
				}
				m.tt.Frame()
				m.click(t, "采纳右侧修改")
				m.click(t, "完成合并并保存")
				m.wantMerged(t, "# Plan\n\nTarget: REMOTE\n\nTail\n\nWritten since\n")
			})
		})
	}
}

func TestMergeKeepsNewerFileOfClosedDocument(t *testing.T) {
	m := cloudMerge(t, "Welcome.md")
	sp := m.a.state.ActiveSpace()
	m.a.mergeUI.open = false
	m.a.openIn(sp, "Journal/Ideas.md")
	m.a.openMergeForConflict(m.a.loadPersistedConflicts()[0])
	m.tt.Frame()
	if m.a.residentDocument(sp.ID, "Welcome.md") != nil {
		t.Fatal("Welcome.md is still open")
	}
	writeGitTestDoc(t, sp.Root, "Welcome.md", "# Written since\n")
	m.click(t, "采纳右侧修改")
	m.click(t, "完成合并并保存")
	if !m.a.mergeUI.open || m.pending() != 1 || m.file(t) != "# Written since\n" {
		t.Fatalf("open=%v pending=%d file=%q", m.a.mergeUI.open, m.pending(), m.file(t))
	}
}

// The same for a merge with what another program wrote before.
func TestDiskMergeKeepsNewerFile(t *testing.T) {
	a, tt, w := watchApp(t)
	a.doc.ed.SetSelection(0, 0)
	a.doc.ed.ReplaceText(nil, "Mine ")
	tt.Frame()
	writeElsewhere(t, a, "Welcome.md", "# Theirs\n")
	w.fire(t, a, tt, written("Welcome.md"))
	mine := a.doc.text()
	for _, told := range []bool{false, true} {
		a.openMergeForDiskConflict(a.doc)
		a.mergeUI.session.AcceptAllRight()
		newer := fmt.Sprintf("# Theirs, newer %v\n", told)
		writeElsewhere(t, a, "Welcome.md", newer)
		if told {
			w.fire(t, a, tt, written("Welcome.md"))
		}
		a.commitThreeWayMerge()
		tt.Frame()
		disk, err := vault.Read(root(a), "Welcome.md")
		if err != nil || disk != newer || !a.mergeUI.open || !a.doc.conflict || a.doc.diskNow != newer || a.doc.text() != mine {
			t.Fatalf("told=%v: open=%v conflict=%v disk=%q (%v) editor=%q", told, a.mergeUI.open, a.doc.conflict, disk, err, a.doc.text())
		}
	}
	a.openMergeForDiskConflict(a.doc)
	a.mergeUI.session.AcceptAllRight()
	a.commitThreeWayMerge()
	if a.mergeUI.open || a.doc.conflict || a.doc.text() != "# Theirs, newer true\n" {
		t.Fatalf("open=%v conflict=%v editor=%q", a.mergeUI.open, a.doc.conflict, a.doc.text())
	}
}

// An open database is left alone when the merged text is no database, and
// when it cannot be saved.
func TestMergeSaveFailureKeepsDatabase(t *testing.T) {
	a, tt := newTestApp(t)
	a.newDatabase("")
	tt.Frame()
	d := a.doc
	old := d.diskText
	merged := strings.Replace(old, "icon:", "goal: 7\nicon:", 1)
	view := d.dbView
	finish := func(text string) {
		a.openThreeWayMerge(d.space.ID, d.space.Name, d.rel, "", old, old, text, "", "", nil)
		a.commitThreeWayMerge()
	}
	untouched := func(why string) {
		t.Helper()
		if disk, err := vault.Read(root(a), d.rel); err != nil || disk != old || !a.mergeUI.open || d.dbView != view || d.loadErr != nil || d.saveErr != nil {
			t.Fatalf("%s: open=%v same view=%v load=%v save=%v read=%v disk=%q", why, a.mergeUI.open, d.dbView == view, d.loadErr, d.saveErr, err, disk)
		}
	}
	finish("# No database\n")
	untouched("not a database")
	restore := failWrites(t, a)
	finish(merged)
	restore()
	untouched("file not written")
	a.commitThreeWayMerge()
	if a.mergeUI.open || d.dbView == view || d.loadErr != nil || d.dirty() {
		t.Fatalf("open=%v same view=%v load=%v dirty=%v", a.mergeUI.open, d.dbView == view, d.loadErr, d.dirty())
	}
}

func TestMergeSavesNativeDocument(t *testing.T) {
	a, tt := newTestApp(t)
	old, err := model.New().EncodeFile()
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root(a), "Old.arcmd", old); err != nil {
		t.Fatal(err)
	}
	a.open("Old.arcmd")
	tt.Frame()
	sp := a.state.ActiveSpace()
	a.openThreeWayMerge(sp.ID, sp.Name, "Old.arcmd", "", "", "", "# Merged\n", "", "", nil)
	a.commitThreeWayMerge()
	text, err := vault.Read(root(a), "Old.arcmd")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := model.Decode(text)
	if err != nil || len(doc.Blocks) == 0 || doc.Blocks[0].Text() != "Merged" || a.doc.dirty() {
		t.Fatalf("dirty=%v err=%v file=%q", a.doc.dirty(), err, text)
	}
}
