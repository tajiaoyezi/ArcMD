package app

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// reopens closes ArcMD and starts it again, with the document rel in front.
func (d *gitDemo) reopens(rel string) {
	d.t.Helper()
	spaceUsesGit := d.a.gitPanel.snap.IsRepo
	d.restarts()
	if spaceUsesGit {
		d.show()
	}
	d.a.open(rel)
	settleMerge(d.tt)
}

// restarts closes ArcMD and starts it again.
func (d *gitDemo) restarts() {
	d.t.Helper()
	closed := d.closing()
	for range 2 { // it may take two attempts
		d.a.closeMain(&fakeMainWindow{}, "windows")
	}
	if !closed() {
		d.t.Fatal("still open")
	}
	was := d.a
	a, err := New(was.cfg)
	d.must(err)
	d.t.Cleanup(a.closePlugins)
	a.tour, a.pluginsUI.sync, a.pluginsUI.httpClient, a.trashFile = tour{}, true, was.pluginsUI.httpClient, was.trashFile
	a.gitPanel.clock = was.gitPanel.clock
	a.prefs.PetHidden = true
	d.a, d.tt = a, ui.NewTester(a.View, 1200, 760)
	d.tt.SetLocale("zh-Hans")
	d.tt.SetTitleBar(ui.TitleBar{Height: 46, Left: 78})
	d.tt.Frame()
}

// Who changed the sides comes from the history, which ArcMD has not read yet
// when the user settles a conflict right after the start.
func TestMergeTellsWhoWithoutThePanel(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.restarts()
	d.a.refreshTree()
	d.a.open(gitDemoMinutes)
	settleMerge(d.tt)
	if d.a.gitPanel.open || len(d.a.gitPanel.timeline.Nodes) > 0 {
		t.Fatal("setup: the history was read")
	}
	var waiting []func() func()
	d.a.gitPanel.background = func(work func() func()) { waiting = append(waiting, work) }
	d.tap("解决冲突")
	d.has("还有 2 处需要你决定")
	d.lacks("今天 14:25")
	for len(waiting) > 0 {
		work := waiting[0]
		waiting = waiting[1:]
		work()()
	}
	settleMerge(d.tt)
	d.has("还有 2 处需要你决定", "林夏 · 今天 14:25", "周远 · 今天 13:47")
}

// What the user decided about a conflict, and wrote for it, is there again
// when ArcMD was closed before they were done.
func TestMergeGoesOnAfterArcMDWasClosed(t *testing.T) {
	const own = "先给内测用户，再给大家用。"
	for name, start := range map[string]func(*testing.T) *gitDemo{
		"git": func(t *testing.T) *gitDemo { return newMergeDemo(t, gitDemoMinutes) },
		"cloud": func(t *testing.T) *gitDemo {
			return newSyncDemo(t, gitDemoMinutes, mergeDemoMinutes, persistedConflict{})
		},
	} {
		theirs := map[string]string{"git": "采用远端", "cloud": "采用云端"}[name]
		t.Run(name, func(t *testing.T) {
			d := start(t)
			d.tap("解决冲突")
			d.writeOwn(own, true)
			if n := len(d.merge().left()); n != 1 {
				t.Fatalf("setup: %d places left", n)
			}
			d.reopens(gitDemoMinutes)
			d.tap("解决冲突")
			d.has("还有 1 处需要你决定", "用了自己写的这一段")
			if text := d.merge().text(); !strings.Contains(text, own) {
				t.Fatalf("the merge has %q", text)
			}
			d.lacks("请再看一遍")
			d.tap(theirs)
			d.reopens(gitDemoMinutes) // everything is decided, and nothing saved
			d.tap("解决冲突")
			d.tap("完成合并")
			settleGit(d.tt)
			got := d.read(gitDemoMinutes)
			for _, want := range []string{own, mergeTodoTheirs} {
				if !strings.Contains(got, want) {
					t.Errorf("expected %q in %q", want, got)
				}
			}
			// Nothing of it is left behind.
			d.reopens(gitDemoMinutes)
			if _, err := os.Stat(d.a.keptMergesPath()); !os.IsNotExist(err) {
				t.Errorf("merges.json is still there: %v", err)
			}
		})
	}
}

// The card of the file tells how many places are left before it is opened.
func TestMergeCardCountsWhatWasDecidedBefore(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.has("两边都改过 · 2 处冲突")
	d.tap("解决冲突")
	d.tap("采用本机")
	d.reopens(gitDemoMinutes)
	d.has("两边都改过 · 还剩 1 处")
	d.reopens(gitDemoMinutes) // without a look at it
	d.has("两边都改过 · 还剩 1 处")
	d.a.gitAbortMerge()
	settleGit(d.tt)
	d.reopens(gitDemoMinutes)
	if _, err := os.Stat(d.a.keptMergesPath()); !os.IsNotExist(err) {
		t.Errorf("a merge that was given up is still kept: %v", err)
	}
}

// A text the user was still writing is in its box again, and a change they took
// back is taken back.
func TestMergeKeepsWhatWasNotUsedYet(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	m := d.merge()
	m.undo(m.autos[0], true)
	d.writeOwn("先给内测用户", false)
	d.reopens(gitDemoMinutes)
	d.tap("解决冲突")
	d.has("还有 2 处需要你决定")
	if m = d.merge(); !m.autos[0].undone {
		t.Error("the change is there again")
	}
	d.tap("自己改")
	settleMerge(d.tt)
	d.tt.Key(0, ui.KeyEnd)
	d.tt.Type("，再给大家用。")
	settleMerge(d.tt)
	d.tap("用这段")
	d.tap("采用本机")
	d.tap("完成合并")
	settleGit(d.tt)
	if got := d.read(gitDemoMinutes); !strings.Contains(got, "先给内测用户，再给大家用。") || !strings.Contains(got, "两轮回归测试") {
		t.Errorf("the file is %q", got)
	}
}

// The document changed while ArcMD was closed. What was decided about another
// place stays, and the user is told where it does not.
func TestMergeWhoseFileChangedWhileArcMDWasClosed(t *testing.T) {
	for _, tc := range []struct {
		was, is string
		left    int
	}{
		{"# 周会纪要\n", "# 周会纪要\n\n别的程序加的一段。\n", 1},
		{"出现严重问题就停下来", "出现问题就停下来", 2},
	} {
		d := newMergeDemo(t, gitDemoMinutes)
		d.tap("解决冲突")
		d.tap("采用本机")
		d.reopens(gitDemoMinutes)
		text := d.read(gitDemoMinutes)
		if !strings.Contains(text, tc.was) {
			t.Fatalf("setup: %q", text)
		}
		d.write(gitDemoMinutes, strings.Replace(text, tc.was, tc.is, 1))
		d.a.checkDisk()
		settleMerge(d.tt)
		d.tap("解决冲突")
		if n := len(d.merge().left()); n != tc.left {
			t.Errorf("%q: %d places left, want %d", tc.is, n, tc.left)
		}
		if tc.left == 2 {
			d.has("请再看一遍")
		} else {
			d.lacks("请再看一遍")
		}
	}
}

// A merges.json that cannot be read is none.
func TestMergeWithoutWhatWasKept(t *testing.T) {
	for _, text := range []string{"", "{", `{"version":9,"merges":[{}]}`, `{"version":1,"merges":[{"path":"x"}]}`} {
		d := newMergeDemo(t, gitDemoMinutes)
		d.must(os.WriteFile(d.a.keptMergesPath(), []byte(text), 0o600))
		d.tap("解决冲突")
		d.has("还有 2 处需要你决定")
		d.reopens(gitDemoMinutes)
	}
}
