package app

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/plugin"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

const (
	mergeOld    = "# Plan\n\nTarget: OLD\n\nTail\n"
	mergeLocal  = "# Plan\n\nTarget: LOCAL\n\nTail\n"
	mergeRemote = "# Plan\n\nTarget: REMOTE\n\nTail\n"
)

// waitingMerge is Welcome.md with one place to decide about on its page.
type waitingMerge struct {
	a  *App
	tt *ui.Tester
	// pending counts the files still to be merged; shared is the copy the
	// other devices get: the cloud's file, or the one in the last Git commit.
	pending func() int
	shared  func() string
	theirs  string // the button that takes the other side
}

// eachMerge runs test for a conflict of Cloud Sync and for one of a Git pull,
// which are settled in the same way.
func eachMerge(t *testing.T, test func(t *testing.T, m waitingMerge)) {
	t.Helper()
	for name, open := range map[string]func(*testing.T) waitingMerge{
		"cloud": func(t *testing.T) waitingMerge { return cloudMerge(t, "Welcome.md") },
		"git":   gitMerge,
	} {
		t.Run(name, func(t *testing.T) {
			m := open(t)
			m.click(t, "解决冲突")
			if at := m.open(); at == nil || len(at.left()) != 1 || m.pending() != 1 {
				t.Fatalf("setup: open=%v pending=%d, %q", at != nil, m.pending(), m.tt.Texts())
			}
			test(t, m)
		})
	}
}

// settleMerge lets everything that moves on a page come to rest.
func settleMerge(tt *ui.Tester) {
	tt.Advance(1200 * time.Millisecond)
	tt.Frame()
}

// open is the merge on the page of the current document.
func (m waitingMerge) open() *docMerge { return m.a.openMerge(m.a.doc) }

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
	}, "采用云端"}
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
	settleGit(tt)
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
	}, "采用远端"}
}

func (m waitingMerge) click(t *testing.T, label string) {
	t.Helper()
	settleMerge(m.tt)
	if err := m.tt.Click(label); err != nil {
		t.Fatal(err)
	}
	settleMerge(m.tt)
}

// finishAnyway checks that the finish button is off, then does what it does.
func (m waitingMerge) finishAnyway(t *testing.T) {
	t.Helper()
	if button, ok := m.tt.AccessNamed("完成合并"); !ok || !button.Disabled {
		t.Errorf("the finish button is on: %+v", button)
	}
	m.open().finish()
	settleMerge(m.tt)
}

// writeOwn has the user write text in the one place there is.
func (m waitingMerge) writeOwn(t *testing.T, text string) {
	t.Helper()
	m.click(t, "自己改")
	m.tt.Type(text)
	m.click(t, "用这段")
}

func (m waitingMerge) file(t *testing.T) string {
	t.Helper()
	text, err := vault.Read(root(m.a), "Welcome.md")
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// wantWaiting checks that nothing was merged: the page, the conflict, the
// file and the other devices' copy are as they were.
func (m waitingMerge) wantWaiting(t *testing.T, why, shared string) {
	t.Helper()
	if m.open() == nil || m.pending() != 1 {
		t.Fatalf("%s: page open=%v, conflicts waiting=%d", why, m.open() != nil, m.pending())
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
	if m.open() != nil || len(m.a.merges) != 0 || m.pending() != 0 {
		t.Fatalf("page open=%v, kept %d, conflicts waiting=%d", m.open() != nil, len(m.a.merges), m.pending())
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
		if !m.tt.HasText("还有 1 处需要你决定") {
			t.Fatalf("nothing says what is missing: %q", m.tt.Texts())
		}

		m.click(t, "自己改")
		m.finishAnyway(t)
		m.wantWaiting(t, "own text only begun", shared)

		m.click(t, "用这段")
		m.finishAnyway(t)
		m.wantWaiting(t, "own text empty", shared)

		m.click(t, "返回选择")
		m.click(t, m.theirs)
		m.click(t, "重新选择")
		m.finishAnyway(t)
		m.wantWaiting(t, "decision taken back", shared)

		m.click(t, m.theirs)
		m.click(t, "完成合并")
		m.wantMerged(t, mergeRemote)
	})
}

// Finishing a file offers the next one, which waits for its own answer.
func TestMergeNextFileWaitsToo(t *testing.T) {
	m := cloudMerge(t, "Welcome.md", "Journal/Ideas.md")
	seen := map[string]bool{}
	m.click(t, "解决冲突")
	for left := 2; left > 0; left-- {
		at := m.open()
		if at == nil || !at.own() || seen[at.rel] {
			t.Fatalf("no other file opened after %v", seen)
		}
		rel := at.rel
		seen[rel] = true
		m.finishAnyway(t)
		if m.open() != at || m.pending() != left {
			t.Fatalf("%s: open=%v pending=%d, want %d", rel, m.open() == at, m.pending(), left)
		}
		m.writeOwn(t, "Target: BOTH")
		m.click(t, "完成合并")
		text, err := vault.Read(root(m.a), rel)
		if err != nil || text != "# Plan\n\nTarget: BOTH\n\nTail\n" || m.pending() != left-1 || m.open() != nil {
			t.Fatalf("%s: file=%q err=%v pending=%d open=%v", rel, text, err, m.pending(), m.open() != nil)
		}
		if left == 2 {
			if !m.tt.HasText("这篇已合并并保存，还有 1 篇需要你决定") {
				t.Fatalf("nothing tells of the next file: %q", m.tt.Texts())
			}
			m.click(t, "下一篇")
		}
	}
	if m.tt.HasText("需要你决定") || m.tt.HasText("下一篇") {
		t.Fatalf("something still waits: %q", m.tt.Texts())
	}
}

// The cloud can have another version before the merged text is there. The page
// says so then, not that all is merged.
func TestMergeTellsOfTheNextConflictOfTheSameDocument(t *testing.T) {
	a, tt, dav := setupSyncedWebDAVApp(t)
	sp := a.state.ActiveSpace()
	files := []string{"Welcome.md", "Journal/Ideas.md"}
	a.openIn(sp, files[0])
	sync := func() {
		a.checkDisk()
		tt.Frame()
		a.runPluginCommand(a.findInstalledPlugin(cloudSyncPluginID), "sync-now", nil, false)
		tt.Frame()
	}
	write := func(text string) {
		for _, rel := range files {
			if err := vault.Write(sp.Root, rel, text); err != nil {
				t.Fatal(err)
			}
		}
		sync()
	}
	remote := func(rel, text string) {
		sum := md5.Sum([]byte(text))
		dav.mu.Lock()
		defer dav.mu.Unlock()
		dav.files["/dav/ArcMD/Personal/"+rel] = appDAVObj{data: []byte(text), etag: hex.EncodeToString(sum[:]), modTime: time.Now().Add(5 * time.Second).UTC()}
	}
	write(mergeOld)
	for _, rel := range files {
		remote(rel, mergeRemote)
	}
	write(mergeLocal)
	m := waitingMerge{a: a, tt: tt, pending: func() int { return len(a.loadPersistedConflicts()) }}
	m.click(t, "解决冲突")
	at := m.open().rel
	m.writeOwn(t, "Target: BOTH")
	m.click(t, "完成合并")
	if !tt.HasText("这篇已合并并保存，还有 1 篇需要你决定") {
		t.Fatalf("nothing tells of the other file: %q", tt.Texts())
	}
	remote(at, "# Plan\n\nTarget: later\n\nTail\n")
	sync()
	if n := m.pending(); n != 2 {
		t.Fatalf("%d conflicts, want 2", n)
	}
	if !tt.HasText("这篇文档在本机和云端都改过") || tt.HasText("这篇已合并并保存，还有 2 篇需要你决定") {
		t.Fatalf("the page does not tell of its own conflict: %q", tt.Texts())
	}
}

// TestCloudChangesAgainBeforeTheMergeIsUploaded has another device change a
// document between the merge and the sync that would upload it. Both sides have
// the version of the cloud that was merged, so only what is different from that
// one is a change, and the rest is not asked about again.
func TestCloudChangesAgainBeforeTheMergeIsUploaded(t *testing.T) {
	plan := func(target, tail string) string {
		return "# Plan\n\nTarget: " + target + "\n\nBudget: none\n\nTeam: two\n\n" + tail + "\n"
	}
	for name, c := range map[string]struct {
		take, again, want string // what the user takes, and then the cloud and the file have
		asks              int
	}{
		"elsewhere":              {"采用本机", plan("REMOTE", "Tail, longer"), plan("LOCAL", "Tail, longer"), 0},
		"in the same place":      {"采用本机", plan("LATER", "Tail"), plan("LATER", "Tail"), 1},
		"after it was taken":     {"采用云端", plan("REMOTE", "Tail, longer"), plan("REMOTE", "Tail, longer"), 0},
		"not, after it was":      {"采用云端", "", plan("REMOTE", "Tail"), 0},
		"not, after it was left": {"采用本机", "", plan("LOCAL", "Tail"), 0},
	} {
		t.Run(name, func(t *testing.T) {
			a, tt, dav := setupSyncedWebDAVApp(t)
			sp, files := a.state.ActiveSpace(), []string{"Welcome.md", "Journal/Ideas.md"}
			a.openIn(sp, files[0])
			sync := func() {
				a.checkDisk()
				tt.Frame()
				a.runPluginCommand(a.findInstalledPlugin(cloudSyncPluginID), "sync-now", nil, false)
				settleMerge(tt)
			}
			write := func(text string) {
				for _, rel := range files {
					if err := vault.Write(sp.Root, rel, text); err != nil {
						t.Fatal(err)
					}
				}
				sync()
			}
			const cloud = "/dav/ArcMD/Personal/"
			remote := func(rel, text string) {
				sum := md5.Sum([]byte(text))
				dav.mu.Lock()
				defer dav.mu.Unlock()
				dav.files[cloud+rel] = appDAVObj{data: []byte(text), etag: hex.EncodeToString(sum[:]), modTime: time.Now().Add(5 * time.Second).UTC()}
			}
			write(plan("OLD", "Tail"))
			for _, rel := range files {
				remote(rel, plan("REMOTE", "Tail"))
			}
			write(plan("LOCAL", "Tail"))
			m := waitingMerge{a: a, tt: tt, pending: func() int { return len(a.loadPersistedConflicts()) }}
			m.click(t, "解决冲突")
			m.click(t, c.take)
			m.click(t, "完成合并") // the other document still waits, so nothing is uploaded yet
			settleMerge(tt)
			last, _ := readCloudBaseline(a.cloudSyncStateDir(), sp.ID)
			if text, ok := lastSynced(a.cloudSyncStateDir(), sp.ID, files[0], last.Files[files[0]]); !ok || text != plan("REMOTE", "Tail") {
				t.Fatalf("both sides are said to have %q", text)
			}
			waiting, _ := (&cloudRoot{Space: *sp, stateDir: a.cloudSyncStateDir()}).sinceSync(fileEntry(t, sp.Root, files[0]), last)
			if changed := waiting.path != ""; changed != (c.take == "采用本机") || changed && (waiting.added != 1 || waiting.removed != 1) {
				t.Fatalf("what waits for the next sync is %+v", waiting)
			}
			if c.again != "" {
				remote(files[0], c.again)
			}
			sync()
			if c.asks > 0 || c.again != "" && c.take == "采用本机" { // the plugin itself puts together what does not overlap
				if m.pending() != 2 {
					t.Fatalf("%d documents wait", m.pending())
				}
				m.click(t, "解决冲突")
				if n := len(m.open().left()); n != c.asks {
					t.Fatalf("asks about %d places, want %d: %q", n, c.asks, tt.Texts())
				}
				if tt.HasText("两边第一次同步，没有上次的版本可以对照，只标出不一样的字。") {
					t.Fatal("it takes it for the first sync")
				}
				if c.asks > 0 {
					m.click(t, "采用云端")
				}
				m.click(t, "完成合并")
				settleMerge(tt)
				sync()
			}
			if n := m.pending(); n != 1 {
				t.Fatalf("%d documents wait", n)
			}
			here, _ := vault.Read(sp.Root, files[0])
			dav.mu.Lock()
			there := string(dav.files[cloud+files[0]].data)
			dav.mu.Unlock()
			if here != c.want || there != c.want {
				t.Fatalf("the file has %q, the cloud %q, want %q", here, there, c.want)
			}
		})
	}
}

// fileEntry is the file rel under root as a sync lists it.
func fileEntry(t *testing.T, root, rel string) plugin.SpaceFileEntry {
	t.Helper()
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return plugin.SpaceFileEntry{Path: rel, Size: info.Size(), ModTimeUnixNano: info.ModTime().UnixNano()}
}

func TestMergeOwnTextDecidesConflict(t *testing.T) {
	eachMerge(t, func(t *testing.T, m waitingMerge) {
		m.writeOwn(t, "Target: BOTH")
		m.click(t, "完成合并")
		m.wantMerged(t, "# Plan\n\nTarget: BOTH\n\nTail\n")
	})
}

// TestMergeShowsWhatCameWhileWriting has another program change the document
// while the user writes an own text. The page stays as it is meanwhile, and
// has the change as soon as the user is done with the text.
func TestMergeShowsWhatCameWhileWriting(t *testing.T) {
	for _, done := range []string{"用这段", "返回选择"} {
		eachMerge(t, func(t *testing.T, m waitingMerge) {
			m.click(t, "自己改")
			m.tt.Type("Target: BOTH")
			if err := vault.Write(root(m.a), "Welcome.md", mergeLocal+"\nFrom elsewhere\n"); err != nil {
				t.Fatal(err)
			}
			m.a.checkDisk()
			settleMerge(m.tt)
			at := m.open()
			if at == nil || at.writing == nil || strings.Contains(at.text(), "From elsewhere") {
				t.Fatalf("%s: the page changed while the user wrote", done)
			}
			m.click(t, done)
			if !strings.Contains(at.text(), "From elsewhere") {
				t.Fatalf("%s: the page has %q", done, at.text())
			}
			if done == "返回选择" {
				if len(at.left()) != 1 {
					t.Fatalf("%d places are left", len(at.left()))
				}
				m.click(t, "自己改") // which still has the text
				m.click(t, "用这段")
			}
			m.click(t, "完成合并")
			m.wantMerged(t, "# Plan\n\nTarget: BOTH\n\nTail\n\nFrom elsewhere\n")
		})
	}
}

func TestMergeKeepsBothVersions(t *testing.T) {
	eachMerge(t, func(t *testing.T, m waitingMerge) {
		m.click(t, "两段都保留")
		m.click(t, "完成合并")
		m.wantMerged(t, "# Plan\n\nTarget: LOCAL\n\nTarget: REMOTE\n\nTail\n")
	})
}

const mergeLockedText = "两边都改过，但这篇文档已锁定，解锁后才能合并"

func TestMergeWaitsForLockedDocument(t *testing.T) {
	eachMerge(t, func(t *testing.T, m waitingMerge) {
		shared := m.shared()
		m.a.setDocumentReadOnly(m.a.doc, true)
		m.click(t, m.theirs)
		if !m.tt.HasText(mergeLockedText) {
			t.Errorf("nothing says that the document is locked: %q", m.tt.Texts())
		}
		if _, ok := m.tt.AccessNamed("完成合并"); ok {
			t.Error("the merge can be finished")
		}
		m.open().finish()
		settleMerge(m.tt)
		m.wantWaiting(t, "document locked", shared)
		m.click(t, "解锁并解决")
		if m.a.doc.ed.ReadOnly || m.a.doc.space.IsReadOnly("Welcome.md") {
			t.Fatal("document still locked")
		}
		m.click(t, "完成合并")
		m.wantMerged(t, mergeRemote)
	})
}

// A document that was locked before is not opened for merging at all.
func TestMergeOfLockedDocumentAsksToUnlock(t *testing.T) {
	for name, open := range map[string]func(*testing.T) waitingMerge{
		"cloud": func(t *testing.T) waitingMerge { return cloudMerge(t, "Welcome.md") },
		"git":   gitMerge,
	} {
		t.Run(name, func(t *testing.T) {
			m := open(t)
			m.a.setDocumentReadOnly(m.a.doc, true)
			settleMerge(m.tt)
			m.a.settleOn(m.a.doc)
			settleMerge(m.tt)
			if m.open() != nil || !m.tt.HasText(mergeLockedText) {
				t.Fatalf("open=%v, %q", m.open() != nil, m.tt.Texts())
			}
			m.click(t, "解锁并解决")
			m.click(t, m.theirs)
			m.click(t, "完成合并")
			m.wantMerged(t, mergeRemote)
		})
	}
}

// A locked document that no editor shows is as locked as an open one.
func TestMergeWaitsForLockedClosedDocument(t *testing.T) {
	m := cloudMerge(t, "Welcome.md")
	m.click(t, "解决冲突")
	at, sp := m.open(), m.a.state.ActiveSpace()
	m.a.openIn(sp, "Journal/Ideas.md")
	settleMerge(m.tt)
	if m.a.residentDocument(sp.ID, "Welcome.md") != nil {
		t.Fatal("Welcome.md is still open")
	}
	sp.SetReadOnly("Welcome.md", true)
	at.chooseRest(1)
	settleMerge(m.tt)
	if len(at.left()) != 0 {
		t.Fatal("setup: nothing decided")
	}
	at.finish()
	settleMerge(m.tt)
	if m.pending() != 1 || m.file(t) != mergeLocal || m.shared() != mergeRemote {
		t.Fatalf("pending=%d file=%q", m.pending(), m.file(t))
	}
	m.a.openIn(sp, "Welcome.md")
	settleMerge(m.tt)
	if m.open() != at || !m.tt.HasText(mergeLockedText) {
		t.Fatalf("the merge does not go on: open=%v, %q", m.open() == at, m.tt.Texts())
	}
	m.click(t, "解锁并解决")
	m.click(t, "完成合并")
	if sp.IsReadOnly("Welcome.md") {
		t.Fatal("still locked")
	}
	m.wantMerged(t, mergeRemote)
}

// diskMerge is Welcome.md with unsaved edits, changed on disk to theirs.
func diskMerge(t *testing.T, theirs string) (*App, *ui.Tester) {
	t.Helper()
	a, tt, w := watchApp(t)
	a.doc.ed.SetSelection(0, 0)
	a.doc.ed.ReplaceText(nil, "Mine ")
	tt.Frame()
	writeElsewhere(t, a, "Welcome.md", theirs)
	w.fire(t, a, tt, written("Welcome.md"))
	settleMerge(tt)
	if !a.doc.conflict {
		t.Fatal("setup: no conflict")
	}
	return a, tt
}

func TestDiskMergeWaitsForLockedDocument(t *testing.T) {
	const theirs = "# Theirs\n\nEdited by another tool.\n"
	a, tt := diskMerge(t, theirs)
	m := waitingMerge{a: a, tt: tt}
	a.setDocumentReadOnly(a.doc, true)
	m.click(t, "逐处选择")
	at := m.open()
	if at == nil || !tt.HasText(mergeLockedText) {
		t.Fatalf("open=%v, %q", at != nil, tt.Texts())
	}
	at.chooseRest(1)
	settleMerge(tt)
	mine := a.doc.text()
	at.finish()
	settleMerge(tt)
	disk, err := vault.Read(root(a), "Welcome.md")
	if err != nil {
		t.Fatal(err)
	}
	if m.open() != at || !a.doc.conflict || disk != theirs || a.doc.text() != mine {
		t.Fatalf("open=%v conflict=%v disk=%q editor=%q", m.open() == at, a.doc.conflict, disk, a.doc.text())
	}
	m.click(t, "解锁并解决")
	m.click(t, "完成合并")
	if m.open() != nil || a.doc.conflict || a.doc.text() != theirs || m.file(t) != theirs {
		t.Fatalf("open=%v conflict=%v editor=%q", m.open() != nil, a.doc.conflict, a.doc.text())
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
	return func() {
		sp.Root = dir
		a.invalidateConflictsCache()
	}
}

func TestMergeSaveFailureKeepsConflict(t *testing.T) {
	eachMerge(t, func(t *testing.T, m waitingMerge) {
		shared := m.shared()
		m.click(t, m.theirs)
		restore := failWrites(t, m.a)
		m.click(t, "完成合并")
		if !m.tt.HasText("没有保存成功：") || !m.tt.HasText("你的选择都还在") {
			t.Fatalf("nothing says that saving failed: %q", m.tt.Texts())
		}
		restore()
		m.wantWaiting(t, "file not written", shared)
		if len(m.open().left()) != 0 {
			t.Fatal("the user's choice is gone")
		}
		if m.a.doc.text() != mergeLocal || m.a.doc.dirty() || m.a.doc.saveErr != nil {
			t.Fatalf("editor kept the unsaved merge: %q dirty=%v err=%v", m.a.doc.text(), m.a.doc.dirty(), m.a.doc.saveErr)
		}
		m.click(t, "重试")
		m.wantMerged(t, mergeRemote)
	})
}

// In source mode the rich model lags behind the text, which a merge must not
// bring back: neither when it begins nor when it cannot be saved.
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
	settleMerge(tt)
	if !a.doc.conflict {
		t.Fatal("setup: no conflict")
	}
	m := waitingMerge{a: a, tt: tt}
	m.click(t, "逐处选择")
	at := m.open()
	if at == nil || a.doc.source || a.doc.text() != mine {
		t.Fatalf("open=%v source=%v editor=%q", at != nil, a.doc.source, a.doc.text())
	}
	at.chooseRest(1)
	settleMerge(tt)
	restore := failWrites(t, a)
	at.finish()
	restore()
	settleMerge(tt)
	if m.open() != at || !a.doc.conflict || a.doc.text() != mine {
		t.Fatalf("open=%v conflict=%v editor=%q", m.open() == at, a.doc.conflict, a.doc.text())
	}
	m.click(t, "重试")
	if m.open() != nil || a.doc.conflict || a.doc.text() != theirs {
		t.Fatalf("open=%v conflict=%v editor=%q", m.open() != nil, a.doc.conflict, a.doc.text())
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
		save := func(t *testing.T, between func(a *App)) (*App, *document) {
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
				between(a)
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
			_, d := save(t, func(a *App) {
				if err := os.WriteFile(a.doc.fullPath(), []byte(newer), 0o644); err != nil {
					t.Fatal(err)
				}
			})
			if disk, err := readFile(d.space, d.rel); err != nil || disk != newer || !d.conflict || d.diskNow != newer {
				t.Fatalf("the file has %q, %v, conflict=%v with %q", disk, err, d.conflict, d.diskNow)
			}
		})
		t.Run(name+", not saved again", func(t *testing.T) {
			let := func() {}
			a, d := save(t, func(a *App) { let = failWrites(t, a) })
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

// What another program writes while the merge is on the page is in none of its
// texts, whether ArcMD was told of it or not. Elsewhere in the document it goes
// into the merged text, and in the place itself the user decides again.
func TestMergeKeepsNewerFile(t *testing.T) {
	for name, told := range map[string]bool{"unnoticed": false, "told": true} {
		t.Run(name, func(t *testing.T) {
			eachMerge(t, func(t *testing.T, m waitingMerge) {
				write := func(text string) {
					writeGitTestDoc(t, root(m.a), "Welcome.md", text)
					if told {
						m.a.checkDisk()
					}
				}
				shared := m.shared()
				m.click(t, m.theirs)
				newer := strings.Replace(mergeLocal, "LOCAL", "LOCAL, newer", 1)
				write(newer)
				if at := m.open(); told {
					settleMerge(m.tt)
				} else if m.click(t, "完成合并"); m.open() != at {
					t.Fatal("the merge is over")
				}
				left := m.open().left()
				if m.pending() != 1 || m.file(t) != newer || m.shared() != shared || len(left) != 1 || !strings.Contains(strings.Join(left[0].sides[0].lines, ""), "LOCAL, newer") {
					t.Fatalf("pending=%d file=%q left=%d", m.pending(), m.file(t), len(left))
				}
				m.click(t, m.theirs)
				write(newer + "\nWritten since\n")
				m.click(t, "完成合并")
				m.wantMerged(t, mergeRemote+"\nWritten since\n")
			})
		})
	}
}

// A window of its own may show a document of a space the main window has left.
func TestMergeKeepsNewerFileInAWindow(t *testing.T) {
	m := cloudMerge(t, "Welcome.md")
	a, w := m.a, &fakeWatches{changed: map[string]func([]mygo.FileEvent){}}
	a.watchFiles = func(root string, changed func([]mygo.FileEvent)) func() {
		w.changed[root] = changed
		return func() { delete(w.changed, root) }
	}
	var win *fakeWindow
	a.newWindow = func(title string, view func(), close func() bool) windowHandle {
		win = &fakeWindow{title: title, view: view, close: close}
		return win
	}
	sp := a.state.ActiveSpace()
	a.openInWindow(sp, "Welcome.md")
	settleMerge(m.tt)
	own := waitingMerge{a: a, tt: ui.NewTester(win.view, 900, 700)}
	tap := func(label string) {
		t.Helper()
		own.click(t, label)
		settleMerge(m.tt) // the clock both windows have
		settleMerge(own.tt)
	}
	a.switchSpaceOnly(a.state.Add("Elsewhere", t.TempDir()).ID)
	settleMerge(m.tt)
	if w.changed[sp.Root] == nil {
		t.Error("nothing watches the document in the window")
	}
	tap("解决冲突")
	tap(m.theirs)
	writeGitTestDoc(t, sp.Root, "Welcome.md", mergeLocal+"\nWritten since\n")
	tap("完成合并")
	if got, err := vault.Read(sp.Root, "Welcome.md"); err != nil || got != mergeRemote+"\nWritten since\n" {
		t.Fatalf("got %q, %v", got, err)
	}
}

// A file that is not open is read again as well, last of all right before it
// is written.
func TestMergeKeepsNewerFileOfClosedDocument(t *testing.T) {
	m := cloudMerge(t, "Welcome.md")
	sp := m.a.state.ActiveSpace()
	m.a.openIn(sp, "Journal/Ideas.md")
	at := &docMerge{a: m.a, source: mergeCloud, space: sp, rel: "Welcome.md", cloud: m.a.loadPersistedConflicts()[0]}
	at.read()
	at.choose(at.places[0], chooseRemote)
	const newer = "# Written since\n"
	writeGitTestDoc(t, sp.Root, "Welcome.md", newer)
	if err := at.save(at.text()); !errors.Is(err, errConflict) || m.file(t) != newer {
		t.Fatalf("got %v, the file is %q", err, m.file(t))
	}
	at.finish()
	if m.pending() != 1 || m.file(t) != newer || !at.open {
		t.Fatalf("pending=%d file=%q open=%v", m.pending(), m.file(t), at.open)
	}
}

// Of two changes by another program the second one counts, and an edit that
// is not saved keeps the document in conflict with it.
func TestDiskMergeKeepsNewerFile(t *testing.T) {
	a, tt := diskMerge(t, "# Theirs\n")
	m := waitingMerge{a: a, tt: tt}
	mine := a.doc.text()
	m.click(t, "逐处选择")
	theirs := func() {
		m.open().chooseRest(1)
		settleMerge(tt)
	}
	theirs()
	const newer = "# Theirs, newer\n"
	writeElsewhere(t, a, "Welcome.md", newer)
	m.click(t, "完成合并")
	if m.open() == nil || !a.doc.conflict || a.doc.diskNow != newer || m.file(t) != newer || a.doc.text() != mine {
		t.Fatalf("open=%v conflict=%v file=%q editor=%q", m.open() != nil, a.doc.conflict, m.file(t), a.doc.text())
	}
	theirs()
	m.click(t, "完成合并")
	if m.open() != nil || a.doc.conflict || a.doc.text() != newer || m.file(t) != newer {
		t.Fatalf("open=%v conflict=%v file=%q editor=%q", m.open() != nil, a.doc.conflict, m.file(t), a.doc.text())
	}
}

// With edits that are not saved the document is in conflict with the file
// first, and the merge of the sync waits.
func TestMergeWaitsForDiskConflict(t *testing.T) {
	eachMerge(t, func(t *testing.T, m waitingMerge) {
		m.click(t, m.theirs)
		at, shared := m.open(), m.shared()
		m.a.doc.ed.SetSelection(0, 0)
		m.a.doc.ed.ReplaceText(nil, "Mine ")
		const newer = "# Written since\n"
		writeGitTestDoc(t, root(m.a), "Welcome.md", newer)
		at.finish()
		settleMerge(m.tt)
		if !m.a.doc.conflict || m.file(t) != newer || m.pending() != 1 || m.shared() != shared {
			t.Fatalf("conflict=%v file=%q pending=%d", m.a.doc.conflict, m.file(t), m.pending())
		}
		m.click(t, "用磁盘上的版本")
		if m.open() != at || m.a.doc.text() != newer {
			t.Fatalf("open=%v editor=%q", m.open() == at, m.a.doc.text())
		}
	})
}

// cloudConflict has the sync leave a conflict about rel, whose text now is what
// both sides had, and has the user settle it.
func cloudConflict(t *testing.T, a *App, rel, remote string) *docMerge {
	t.Helper()
	sp := a.state.ActiveSpace()
	old, _, ok := a.currentDocumentText(sp, rel)
	if !ok {
		t.Fatalf("no text of %s", rel)
	}
	a.savePersistedConflicts([]persistedConflict{{SpaceID: sp.ID, SpaceName: sp.Name, Path: rel, BaseText: old, RemoteText: remote}})
	a.settleOn(a.doc)
	m := a.openMerge(a.doc)
	if m == nil {
		t.Fatal("the merge did not open")
	}
	return m
}

// An open database is left alone when the merged text is no database, and
// when it cannot be saved.
func TestMergeSaveFailureKeepsDatabase(t *testing.T) {
	a, tt, _ := setupSyncedWebDAVApp(t)
	a.newDatabase("")
	tt.Frame()
	d := a.doc
	old := d.diskText
	merged := strings.Replace(old, `"name": "状态"`, `"name": "进度"`, 1)
	view := d.dbView
	untouched := func(why string) {
		t.Helper()
		m := a.openMerge(d)
		if disk, err := vault.Read(root(a), d.rel); err != nil || disk != old || m == nil || m.failed == "" || d.dbView != view || d.loadErr != nil || d.saveErr != nil {
			t.Fatalf("%s: merge=%+v same view=%v load=%v save=%v read=%v disk=%q", why, m != nil, d.dbView == view, d.loadErr, d.saveErr, err, disk)
		}
	}
	m := cloudConflict(t, a, d.rel, "# No database\n")
	settleMerge(tt)
	m.take(1)
	settleMerge(tt)
	untouched("not a database")
	if m.whole.chosen != 0 {
		t.Fatal("the side counts as taken")
	}
	cf := a.loadPersistedConflicts()[0]
	cf.BaseText, cf.RemoteText = strings.Replace(old, `"name": "状态"`, `"name": "阶段"`, 1), merged
	a.savePersistedConflicts([]persistedConflict{cf})
	a.settleOn(d)
	m = a.openMerge(d)
	m.chooseRest(1)
	settleMerge(tt)
	restore := failWrites(t, a)
	m.finish()
	restore()
	untouched("file not written")
	m.finish()
	settleMerge(tt)
	if a.openMerge(d) != nil || d.dbView == view || d.loadErr != nil || d.dirty() {
		t.Fatalf("open=%v same view=%v load=%v dirty=%v", a.openMerge(d) != nil, d.dbView == view, d.loadErr, d.dirty())
	}
	if disk, err := vault.Read(root(a), d.rel); err != nil || !strings.Contains(disk, `"name": "进度"`) {
		t.Fatalf("err=%v disk=%q", err, disk)
	}
}

// A native document stays one: what is merged is its text and not its file.
func TestMergeSavesNativeDocument(t *testing.T) {
	for _, closed := range []bool{false, true} {
		a, tt, _ := setupSyncedWebDAVApp(t)
		native := func(md string) string {
			text, err := editor.ImportMarkdown(md).EncodeFile()
			if err != nil {
				t.Fatal(err)
			}
			return text
		}
		if err := vault.Write(root(a), "Old.arcmd", native(mergeOld)); err != nil {
			t.Fatal(err)
		}
		a.open("Old.arcmd")
		tt.Frame()
		m := cloudConflict(t, a, "Old.arcmd", native(mergeRemote))
		if closed {
			a.openIn(m.space, "Welcome.md")
		}
		settleMerge(tt)
		m.finish()
		settleMerge(tt)
		text, err := vault.Read(root(a), "Old.arcmd")
		if err != nil {
			t.Fatal(err)
		}
		doc, err := model.Decode(text)
		if err != nil || editor.ExportMarkdown(doc) != mergeRemote || a.doc.dirty() || len(a.merges) != 0 {
			t.Fatalf("closed=%v: dirty=%v err=%v merges=%d file=%q", closed, a.doc.dirty(), err, len(a.merges), text)
		}
	}
}
