package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/plugin"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The user decides the last place by hand while the others are taken one after
// another.
func TestMergeTakesTheRestWhileOneIsDecided(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	m := d.merge()
	m.chooseRest(1)
	d.tt.Frame()
	m.choose(m.places[1], chooseLocal)
	settleMerge(d.tt)
	d.has("2 处都决定好了")
	if !d.offers("完成合并") {
		t.Fatal("expected the merge to be ready")
	}
	d.tap("完成合并")
	settleGit(d.tt)
	if got, want := d.read(gitDemoMinutes), mergedMinutes(mergeDecisionTheirs, mergeTodoMine); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

// The texts are read again while the rest is taken.
func TestMergeTakesTheRestOfNewTexts(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	m := d.merge()
	m.chooseRest(1)
	d.tt.Frame()
	d.write(gitDemoMinutes, strings.Replace(mergeDemoMinutes[1], "## 决定\n", "这里又写了一段。\n\n## 决定\n", 1))
	d.a.checkDisk()
	settleMerge(d.tt)
	if m.reads != 2 || len(m.left()) != 0 || !d.offers("完成合并") {
		t.Fatalf("read %d times, %d places left", m.reads, len(m.left()))
	}
}

// What was decided outlives a look at another space, whatever happens before
// this one was read again.
func TestMergeWaitsForItsSpaceToBeRead(t *testing.T) {
	for name, meanwhile := range map[string]func(d *gitDemo, id string){
		"nothing": func(*gitDemo, string) {},
		"a file changed": func(d *gitDemo, id string) {
			d.a.filesChanged(id, []mygo.FileEvent{{Op: mygo.FileWrite, Path: gitDemoMinutes}})
		},
		"unsaved text": func(d *gitDemo, _ string) { d.a.checkDisk() },
	} {
		t.Run(name, func(t *testing.T) {
			d := newMergeDemo(t, gitDemoMinutes)
			sp, other := d.a.state.ActiveSpace(), d.another("读书")
			d.tap("解决冲突")
			d.tap("采用远端")
			if name == "unsaved text" {
				d.tap("以后再说")
				d.a.prefs.NoAutosave = true
				end := ui.UTF16Len(d.a.doc.ed.Text())
				d.a.doc.ed.SetSelection(end, end)
				d.a.doc.ed.ReplaceText(nil, "还没保存的一句。")
				d.tt.Frame()
			}
			release := d.held()
			d.a.switchSpace(other.ID)
			settleMerge(d.tt)
			d.a.switchSpace(sp.ID)
			settleMerge(d.tt)
			meanwhile(d, sp.ID)
			settleMerge(d.tt)
			if d.a.openMerge(d.a.doc) != nil && d.offers("完成合并") {
				t.Fatal("the space is not known yet")
			}
			release()
			if d.a.openMerge(d.a.doc) == nil {
				d.tap("解决冲突")
			}
			m := d.merge()
			if len(m.places) != 2 || m.places[0].choice != chooseRemote || m.places[1].choice != chooseNone {
				t.Fatalf("the decision is gone: %d places", len(m.places))
			}
		})
	}
}

// What the user began to write is there again after the document changed
// somewhere else.
func TestMergeKeepsAnUnusedText(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	d.tap("自己改")
	const own = "先给报名的内测用户。"
	d.tt.Type(own)
	d.tap("返回选择")
	d.tap("以后再说")
	d.a.doc.ed.SetSelection(5, 5)
	d.a.doc.ed.ReplaceText(nil, "（十月）")
	settleGit(d.tt)
	d.tap("解决冲突")
	m := d.merge()
	if m.reads != 2 {
		t.Fatalf("setup: read %d times", m.reads)
	}
	d.tap("自己改")
	d.tap("用这段")
	if p := m.places[0]; p.choice != chooseOwn || !strings.Contains(strings.Join(p.own.lines, "\n"), own) {
		t.Fatalf("got %q", p.own.lines)
	}
}

// Without a word there is nothing to use.
func TestMergeOwnTextNeedsText(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	d.tap("自己改")
	if d.offers("用这段") {
		t.Fatal("expected the button to wait for a text")
	}
	d.tt.Type("先给")
	settleMerge(d.tt)
	if !d.offers("用这段") {
		t.Fatal("expected the text to be used")
	}
	d.tt.Key(0, ui.KeyBackspace)
	d.tt.Key(0, ui.KeyBackspace)
	settleMerge(d.tt)
	if d.offers("用这段") {
		t.Fatal("expected the button to wait again")
	}
}

// The other side has nothing to be put together with once the file is gone.
func TestMergeOfAFileThatWent(t *testing.T) {
	const moved = "Journal/十月周会.md"
	for _, c := range []struct {
		name, press string
		moves       bool
		back        bool // the file is there again
	}{
		{"deleted, and gone for good", "删掉这个文件", false, false},
		{"deleted, but wanted", "采用远端", false, true},
		{"moved", "删掉这个文件", true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newMergeDemo(t, gitDemoMinutes)
			d.a.trashFile = os.Remove
			d.tap("解决冲突")
			d.tap("采用远端")
			if c.moves {
				d.must(os.Rename(filepath.Join(d.root, filepath.FromSlash(gitDemoMinutes)), filepath.Join(d.root, filepath.FromSlash(moved))))
				d.a.moved(d.a.state.ActiveSpace(), gitDemoMinutes, moved)
			} else {
				d.a.trash(gitDemoMinutes)
			}
			d.a.refreshGitState(true)
			settleGit(d.tt)
			d.noMerge()
			d.has("本机已经删除，远端改过")
			d.a.gitResolve(gitDemoMinutes)
			settleMerge(d.tt)
			d.has("「周会纪要」在本机已经删除，在远端改过")
			d.lacks("还有 2 处", "删掉这段")
			d.tap(c.press)
			settleGit(d.tt)
			if d.exists(gitDemoMinutes) != c.back {
				t.Fatalf("exists: %v", d.exists(gitDemoMinutes))
			}
			if c.back && d.read(gitDemoMinutes) != mergeDemoMinutes[2] {
				t.Fatalf("got %q", d.read(gitDemoMinutes))
			}
			if c.moves && d.read(moved) != mergeDemoMinutes[1] {
				t.Fatalf("got %q", d.read(moved))
			}
			if d.a.gitPanel.snap.PendingMerge != nil {
				t.Fatal("expected the merge committed")
			}
		})
	}
}

// The file is gone when the merge is to be saved, and its document has what was
// never saved. The user is told before it is there again.
func TestMergeOfADocumentWhoseFileWent(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.a.prefs.NoAutosave = true
	d.a.doc.ed.SetSelection(0, 0)
	d.a.doc.ed.ReplaceText(nil, "新的")
	d.tap("解决冲突")
	d.merge().chooseRest(1)
	settleMerge(d.tt)
	d.must(os.Remove(filepath.Join(d.root, filepath.FromSlash(gitDemoMinutes)))) // no watch tells
	d.tap("完成合并")
	settleGit(d.tt)
	settleMerge(d.tt)
	if d.exists(gitDemoMinutes) || d.a.gitPanel.snap.PendingMerge == nil {
		t.Fatalf("the file is there again: %v, the merge waits: %v", d.exists(gitDemoMinutes), d.a.gitPanel.snap.PendingMerge != nil)
	}
	d.has("文件已被移动或删除，这里还有没保存的修改")
	d.tap("重新保存到原位置")
	settleGit(d.tt)
	d.tap("解决冲突")
	d.has("2 处都决定好了")
	d.tap("完成合并")
	settleGit(d.tt)
	d.noMerge()
	got := d.read(gitDemoMinutes)
	for _, want := range []string{"新的周会纪要", mergeDecisionTheirs, mergeTodoTheirs} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in %q", want, got)
		}
	}
}

// The document that both devices changed is gone, but the copy of the other
// one stays: that is a document like any other.
func TestConflictCopyOfADocumentThatWent(t *testing.T) {
	d := newCopyDemo(t)
	d.must(os.Remove(filepath.Join(d.root, filepath.FromSlash(gitDemoMinutes))))
	d.a.refreshTree()
	d.a.invalidateConflictsCache()
	d.a.modelChanged()
	settleMerge(d.tt)
	d.lacks("冲突副本，内容来自云端", "合并到原文档")
	if n := d.a.conflictsLeft(mergeCloud); n != 0 {
		t.Fatalf("%d documents still wait", n)
	}
}

// A file that is no document, of another space, while no page is open.
func TestMergeOfATextInAnotherSpace(t *testing.T) {
	d := newSyncDemo(t, gitDemoMinutes, mergeDemoMinutes, persistedConflict{})
	other := d.another("读书")
	const rel, mine, theirs = "清单.txt", "第一行\n本机的第二行\n第三行\n", "第一行\n云端的第二行\n第三行\n"
	writeGitTestDoc(t, other.Root, rel, mine)
	d.a.savePersistedConflicts([]persistedConflict{{SpaceID: other.ID, SpaceName: other.Name, Path: rel, BaseText: "第一行\n第二行\n第三行\n", LocalText: mine, RemoteText: theirs}})
	d.a.doc = nil
	d.a.modelChanged()
	settleMerge(d.tt)
	d.a.settleNext(mergeCloud)
	settleMerge(d.tt)
	if m := d.a.openMerge(d.a.doc); m == nil || m.rel != rel || d.a.state.ActiveSpace() != other {
		t.Fatalf("expected the file in its own space, which is %q", d.a.state.ActiveSpace().Name)
	}
	if d.a.isSpaceDeskActive() {
		t.Fatal("the file is on the glass of the home page, not on paper")
	}
	d.tap("采用云端")
	d.tap("完成合并")
	b, err := os.ReadFile(filepath.Join(other.Root, rel))
	if d.must(err); string(b) != theirs {
		t.Fatalf("got %q", b)
	}
	if !d.a.isSpaceDeskActive() {
		t.Fatal("the home page did not come back")
	}
}

// The main window has something else to show; a document's own does not.
func TestStripOfAWindowStays(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes, gitDemoRoadmap)
	var win *fakeWindow
	d.a.newWindow = func(title string, view func(), close func() bool) windowHandle {
		win = &fakeWindow{title: title, view: view, close: close}
		return win
	}
	d.a.openInWindow(d.a.state.ActiveSpace(), gitDemoMinutes)
	settleMerge(d.tt)
	own := *d
	own.tt = ui.NewTester(win.view, 900, 700)
	settleMerge(own.tt)
	own.tap("解决冲突")
	d.a.openWhatsNew(Version)
	settleMerge(d.tt)
	settleMerge(own.tt)
	own.has("采用远端", "还有 2 处需要你决定", "完成合并")
	d.lacks("还有 2 处需要你决定", "这篇文档在本机和远端都改过")
}

// Every button of the strip can be reached in a narrow pane.
func TestStripInNarrowPanes(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes, gitDemoRoadmap)
	d.a.toggleGitPanel()
	sp := d.a.state.ActiveSpace()
	for _, rel := range []string{gitDemoRoadmap, gitDemoIdeas, "Welcome.md"} {
		d.a.openSplit(sp, rel, false, false)
		settleMerge(d.tt)
	}
	minutes := d.a.residentDocument(sp.ID, gitDemoMinutes)
	d.a.activateDocument(minutes)
	d.a.settleOn(minutes)
	settleMerge(d.tt)
	for _, w := range []float32{1600, 1280, 1100} {
		d.tt.Resize(w, 760)
		settleMerge(d.tt)
		var strip ui.Rect
		for _, n := range d.tt.AccessAll() {
			if n.Role == ui.RoleStatus && strings.HasPrefix(n.Name, "还有") {
				strip = n.Bounds
			}
		}
		for _, name := range []string{"全部采用", "以后再说", "完成合并"} {
			b, ok := d.tt.AccessNamed(name)
			if !ok || b.Bounds.W < 40 || b.Bounds.X < strip.X || b.Bounds.X+b.Bounds.W > strip.X+strip.W || b.Bounds.Y+b.Bounds.H > strip.Y+strip.H {
				t.Errorf("%v wide: %s is at %+v, the strip at %+v", w, name, b.Bounds, strip)
			}
		}
	}
}

// The buttons that would do nothing while Git is at work rest.
func TestMergeWaitsForGit(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	d.tap("采用远端")
	d.tap("采用本机")
	busy := func(kind gitBusy) {
		d.a.gitPanel.busy = kind
		d.a.modelChanged()
		settleMerge(d.tt)
	}
	busy(gitWorking)
	if d.offers("完成合并") || !d.offers("以后再说") {
		t.Fatal("expected the merge to wait")
	}
	for _, act := range d.a.actions() {
		if act.title == "完成合并" {
			t.Fatal("the command bar still offers it")
		}
	}
	busy(gitIdle)
	if !d.offers("完成合并") {
		t.Fatal("expected the merge to go on")
	}

	p := newGitDemo(t)
	p.conflict()
	p.show()
	p.a.gitResolve(gitDemoPicture)
	settleMerge(p.tt)
	p.a.gitPanel.busy = gitWorking
	p.a.modelChanged()
	settleMerge(p.tt)
	if p.offers("采用远端") {
		t.Fatal("expected the picture to wait")
	}
}

// Leaving a page gives the document the keyboard, where it was.
func TestLeavingAPageGoesOnWriting(t *testing.T) {
	leave := map[string]func(d *gitDemo){
		"button": func(d *gitDemo) {
			if d.offers("以后再说") {
				d.tap("以后再说")
			} else {
				d.tap("返回编辑")
			}
		},
		"Esc": func(d *gitDemo) { d.tt.Key(0, ui.KeyEscape); settleMerge(d.tt) },
	}
	open := map[string]func(t *testing.T) *gitDemo{
		"merge": func(t *testing.T) *gitDemo {
			d := newMergeDemo(t, gitDemoMinutes)
			d.tap("解决冲突")
			return d
		},
		"changes": func(t *testing.T) *gitDemo {
			d := newDocDemo(t)
			d.a.gitReview(gitDemoMinutes, "")
			d.settle()
			return d
		},
	}
	for page, open := range open {
		for how, leave := range leave {
			t.Run(page+" by "+how, func(t *testing.T) {
				d := open(t)
				doc := d.a.doc
				doc.ed.SetSelection(6, 6)
				leave(d)
				if d.a.coverFor(doc) != nil {
					t.Fatal("still covered")
				}
				d.tt.Type("甲")
				d.tt.Frame()
				if !strings.HasPrefix(doc.ed.Text()[len("周会纪要\n"):], "本甲周") {
					t.Fatalf("got %.60q", doc.ed.Text())
				}
			})
		}
	}
	t.Run("finished", func(t *testing.T) {
		d := newMergeDemo(t, gitDemoMinutes)
		d.tap("解决冲突")
		d.tap("采用远端")
		d.tap("采用本机")
		d.tap("完成合并")
		settleGit(d.tt)
		if !d.a.doc.ed.Focused() {
			t.Fatal("expected the document to have the keyboard")
		}
	})
}

// A sync that began before the merge was finished has the old records, and
// writes them again at its end.
func TestCloudMergeDuringASync(t *testing.T) {
	for _, method := range []string{"PROPFIND", http.MethodGet} {
		t.Run(method, func(t *testing.T) {
			m := cloudMerge(t, "Welcome.md")
			m.click(t, "解决冲突")
			m.click(t, m.theirs)
			finished := false
			m.a.pluginsUI.httpClient.Transport = onRequest{m.a.pluginsUI.httpClient.Transport, method, func() {
				if finished {
					return
				}
				finished = true
				m.open().finish()
				if n := m.pending(); n != 0 {
					t.Errorf("%d documents still wait", n)
				}
			}}
			m.a.runPluginCommand(m.a.findInstalledPlugin(cloudSyncPluginID), "sync-now", nil, true)
			settleMerge(m.tt)
			settleMerge(m.tt)
			if !finished {
				t.Fatal("setup: nothing asked the server")
			}
			if n := m.pending(); n != 0 || m.open() != nil {
				t.Fatalf("the conflict is back, %d wait", n)
			}
			if m.file(t) != mergeRemote || m.shared() != mergeRemote {
				t.Fatalf("got %q here and %q in the cloud", m.file(t), m.shared())
			}
		})
	}
}

// The sync on its way may take the merged text to the cloud itself. Then it
// knows more of the file than the conflict did.
func TestCloudMergeSentByTheSync(t *testing.T) {
	m := cloudMerge(t, "Welcome.md")
	m.click(t, "解决冲突")
	m.click(t, m.theirs)
	id, dir := m.a.state.ActiveSpace().ID, m.a.cloudSyncStateDir()
	sent := persistedBaselineRow{LocalSize: 31, LocalSHA256: "as merged", RemoteSize: 31, RemoteETag: "v3"}
	runs := 0
	m.a.pluginsUI.instances[cloudSyncPluginID] = pluginRuns(func() {
		if runs++; runs > 1 {
			return
		}
		m.open().finish()
		last, _ := readCloudBaseline(dir, id)
		last.Files["Welcome.md"] = sent
		out, err := json.Marshal(last)
		if err == nil {
			err = errors.Join(os.WriteFile(filepath.Join(dir, "baseline_"+id+".json"), out, 0o600), os.Remove(filepath.Join(dir, "conflicts.json")))
		}
		if err != nil {
			t.Error(err)
		}
	})
	m.a.runPluginCommand(m.a.findInstalledPlugin(cloudSyncPluginID), "sync-now", nil, true)
	settleMerge(m.tt)
	if m.pending() != 0 || m.open() != nil || m.file(t) != mergeRemote {
		t.Fatalf("setup: %d wait, the file has %q", m.pending(), m.file(t))
	}
	if last, _ := readCloudBaseline(dir, id); last.Files["Welcome.md"] != sent {
		t.Fatalf("the sync knew %+v, and now %+v", sent, last.Files["Welcome.md"])
	}
}

// pluginRuns is a plugin of which each command runs fn.
type pluginRuns func()

func (fn pluginRuns) Close() error { return nil }

func (fn pluginRuns) Invoke(context.Context, plugin.Request) (*plugin.Response, error) {
	fn()
	return &plugin.Response{}, nil
}

// onRequest runs fn before each request with the method goes out.
type onRequest struct {
	http.RoundTripper
	method string
	fn     func()
}

func (o onRequest) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == o.method {
		o.fn()
	}
	if o.RoundTripper == nil {
		return http.DefaultTransport.RoundTrip(r)
	}
	return o.RoundTripper.RoundTrip(r)
}

func TestConflictCopyThatCannotBeTakenAway(t *testing.T) {
	d := newCopyDemo(t)
	copyRel := d.a.doc.rel
	d.a.trashFile = func(string) error { return errors.New("文件正在使用") }
	d.tap("合并到原文档")
	d.tap("采用云端")
	d.press("完成合并")
	if !d.soon("移到废纸篓失败。文件正在使用") {
		t.Fatalf("nothing tells about the copy: %q", d.tt.Texts())
	}
	if !d.exists(copyRel) || len(d.deleted()) != 0 || !strings.Contains(d.read(gitDemoMinutes), "十月第四周开始灰度") {
		t.Fatal("expected the text merged, and the copy where it was")
	}
}

// The cloud has the merged text once it was uploaded. Until then it is no text
// that both sides have, or the next change there would replace it.
func TestMergeOfAConflictCopyIsNotInTheCloudYet(t *testing.T) {
	d := newCopyDemo(t)
	d.a.trashFile = os.Remove
	copied := d.a.loadPersistedConflicts()[0]
	copied.RemoteModUnix = 0 // versions of the sync that made copies told nothing about the cloud
	d.a.savePersistedConflicts([]persistedConflict{copied})
	sp, before := d.a.state.ActiveSpace(), "# 周会纪要\n\n上次同步的正文。\n"
	writeCloudBaseSnapshot(d.a.cloudSyncStateDir(), sp.ID, gitDemoMinutes, before)
	d.tap("合并到原文档")
	d.tap("采用云端")
	d.tap("完成合并")
	if got, _ := readCloudBaseSnapshot(d.a.cloudSyncStateDir(), sp.ID, gitDemoMinutes); got != before {
		t.Fatalf("both sides are said to have %q", got)
	}
}

// The light over a row goes all the way, though nothing else moves in the
// panel, and other changes of the app come while it is under way.
func TestGitLightEndsByItself(t *testing.T) {
	for _, row := range []float32{0, .25} {
		a := &App{}
		begun := ui.NewSignal(time.Time{})
		var fx *gitFX
		tt := ui.NewTester(func() {
			fx = newGitFX(a, func(time.Time) {})
			el := ui.Box().Style(style.Width(300), style.Height(30), style.Background(style.RGB(0, 0, 0)))
			fx.sweeps(el, func() time.Time { a.watchModel(); return begun.Get() }, 0, row)
		}, 320, 40)
		picture := func() []byte {
			var out bytes.Buffer
			if err := png.Encode(&out, tt.Image()); err != nil {
				t.Fatal(err)
			}
			return out.Bytes()
		}
		tt.Frame()
		plain := picture()
		begun.Set(fx.now())
		tt.Frame()
		tt.Advance(100 * time.Millisecond)
		a.modelChanged()
		tt.Frame()
		if bytes.Equal(picture(), plain) {
			t.Fatal("setup: no light")
		}
		for i := 0; i < 600 && tt.FrameRequested(); i++ {
			tt.Frame()
		}
		if !bytes.Equal(picture(), plain) {
			t.Fatalf("row %v: the light stays where it is", row)
		}
	}
}

// A document that waits for the user does not keep another file from being
// decided about, and asks again when the user wants to leave it.
func TestMergeOverADocumentThatWaits(t *testing.T) {
	d := newGitDemo(t)
	d.conflict()
	d.a.open("Welcome.md")
	d.settle()
	d.a.doc.ed.SetSelection(0, 0)
	d.a.doc.ed.ReplaceText(nil, "这里写的")
	d.write("Welcome.md", "# 欢迎\n\n别处写的。\n")
	d.a.checkDisk()
	d.settle()
	d.has("保留我的修改")

	for _, c := range []struct {
		open  func()
		shows string
	}{
		{func() { d.a.gitResolve(gitDemoPicture) }, "两边都换过「首页截图.png」"},
		{func() { d.a.gitReview(gitDemoPicture, "") }, "关闭"},
	} {
		c.open()
		settleMerge(d.tt)
		d.has(c.shows)
		d.lacks("保留我的修改")
		if d.a.open(gitDemoIdeas); d.a.doc.rel != "Welcome.md" || !strings.Contains(d.a.doc.text(), "这里写的") {
			t.Fatal("the text that is not saved was left behind")
		}
		d.tt.Frame()
		d.has("保留我的修改")
		d.settle()
	}
}

// kept are the versions of rel that hold text.
func (d *gitDemo) kept(rel, text string) int {
	d.t.Helper()
	sp := d.a.state.ActiveSpace()
	versions, err := history.List(d.a.historyRoot(sp), rel)
	d.must(err)
	n := 0
	for _, v := range versions {
		if got, err := history.Read(d.a.historyRoot(sp), rel, v); err == nil && strings.Contains(got, text) {
			n++
		}
	}
	return n
}

// showsVersion reports a fatal error unless the history of rel is open at a
// version that holds text.
func (d *gitDemo) showsVersion(rel, text string) {
	d.t.Helper()
	v := &d.a.versions
	if !v.open || v.for_ != d.a.doc || d.a.doc.rel != rel || v.sel >= len(v.versions) {
		d.t.Fatalf("open %v with %d versions, %q shows", v.open, len(v.versions), d.a.doc.rel)
	}
	got, err := history.Read(d.a.historyRoot(d.a.doc.space), rel, v.versions[v.sel])
	d.must(err)
	if !strings.Contains(got, text) || v.shown != v.versions[v.sel].File {
		d.t.Fatalf("version %d of %d shows, which has %q", v.sel, len(v.versions), got)
	}
}

// tells waits for what a notice says.
func (d *gitDemo) tells(texts ...string) {
	d.t.Helper()
	for _, text := range texts {
		if !d.soon(text) {
			d.t.Fatalf("expected %q, got %q", text, d.tt.Texts())
		}
	}
}

// Another program writes far away while the user writes a text of their own.
func TestMergeWhileTheFileChanges(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	d.tap("自己改")
	d.tt.Type("先给内测用户，")
	settleMerge(d.tt)
	mine := strings.Replace(mergeDemoMinutes[1], "# 周会纪要\n\n", "# 周会纪要\n\n别的程序加的一段。\n\n", 1)
	d.write(gitDemoMinutes, mine)
	d.a.checkDisk()
	settleMerge(d.tt)
	d.tt.Type("再给大家用。")
	settleMerge(d.tt)
	d.tap("用这段")
	d.tap("采用远端")
	d.has("2 处都决定好了")
	d.lacks("请再看一遍")
	d.write(gitDemoMinutes, strings.Replace(mine, "一段。", "一段，又写了几个字。", 1)) // no watch tells
	d.tap("完成合并")
	settleGit(d.tt)
	d.noMerge()
	got := d.read(gitDemoMinutes)
	for _, want := range []string{"别的程序加的一段，又写了几个字。", "先给内测用户，再给大家用。", mergeTodoTheirs} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in %q", want, got)
		}
	}
	if n := d.kept(gitDemoMinutes, "先给内测用户，再给大家用。"); n != 1 {
		t.Fatalf("%d versions with the text", n)
	}
}

// Another program writes what is just being decided. The user is asked again,
// also when they learn of it only at the end.
func TestMergeAsksAgainForAnotherText(t *testing.T) {
	const own, third = "先给内测用户，再给大家用。", "灰度期间照常发布，但先在群里说一声。"
	d := newDiskDemo(t)
	d.tap("逐处选择")
	d.tap("自己改")
	d.tt.Type(own)
	d.tap("用这段")
	d.has("已经决定好了")
	theirs := strings.Replace(mergeDemoDisk[2], "灰度期间暂停其他功能发布，紧急修复除外。", third, 1)
	d.writtenAt(gitDemoMinutes, theirs, 14, 27)
	d.must(d.tt.Click("完成合并"))
	d.tells("「周会纪要」刚才又被改过，请再看一遍", "你写的内容还在，点「自己改」就能看到")
	settleMerge(d.tt)
	d.has("还有 1 处需要你决定", "今天 14:27")
	if got := d.read(gitDemoMinutes); got != theirs {
		t.Fatalf("it was written: %q", got)
	}
	d.tap("自己改")
	d.tt.Type("记得写进周报。")
	d.tap("用这段")
	d.tap("完成合并")
	d.noMerge()
	if got := d.read(gitDemoMinutes); !strings.Contains(got, "记得写进周报。") || !strings.Contains(got, own) || strings.Contains(got, third) {
		t.Fatalf("got %q", got)
	}
}

// The conflict is over before the user is done with it, and whatever they
// wrote for it is in the versions of the document.
func TestMergeOfAConflictThatIsGone(t *testing.T) {
	const own = "先给内测用户，再给大家用。"
	for name, c := range map[string]struct {
		gone func(d *gitDemo)
		says string
	}{
		"the sync knows none": {func(d *gitDemo) { d.a.savePersistedConflicts(nil) }, "「周会纪要」的冲突已经不在了"},
		"the other side is as it was": {func(d *gitDemo) {
			list := d.a.loadPersistedConflicts()
			list[0].RemoteText = list[0].BaseText
			d.a.savePersistedConflicts(list)
		}, "「周会纪要」刚才又被改过，请再看一遍"},
	} {
		for _, told := range []bool{false, true} {
			for _, wrote := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, told %v, own text %v", name, told, wrote), func(t *testing.T) {
					d := newSyncDemo(t, gitDemoMinutes, mergeDemoMinutes, persistedConflict{})
					d.tap("解决冲突")
					d.tap("采用云端")
					if wrote {
						d.tap("自己改")
						d.tt.Type(own)
						d.tap("用这段")
					} else {
						d.tap("采用本机")
					}
					was := d.read(gitDemoMinutes)
					c.gone(d)
					if told {
						d.a.checkDisk()
						d.tt.Frame()
					} else {
						d.must(d.tt.Click("完成合并"))
					}
					if wrote || !told || strings.Contains(c.says, "又被改过") {
						d.tells(c.says)
					}
					if wrote {
						d.tells("你写的内容已经存进版本历史")
					}
					if got := d.kept(gitDemoMinutes, own); (got > 0) != wrote {
						t.Fatalf("%d versions with the text", got)
					}
					if d.read(gitDemoMinutes) != was {
						t.Fatal("the file was written")
					}
					if wrote {
						d.must(d.tt.Click("查看"))
						settleMerge(d.tt)
						d.showsVersion(gitDemoMinutes, own)
						d.a.versions.open = false
						d.a.modelChanged()
						settleMerge(d.tt)
					}
					if strings.Contains(c.says, "不在了") {
						d.noMerge()
						return
					}
					d.has("两边改的地方不重叠，已经合到一起")
					d.tap("完成合并")
					d.noMerge()
				})
			}
		}
	}
}

// Taking the rest from one side ends with the page. Later the user takes it
// from the other one.
func TestMergeTakesTheRestTwice(t *testing.T) {
	d := newListDemo(t, 8)
	m := d.merge()
	m.chooseRest(0)
	d.tt.Advance(20 * time.Millisecond)
	m.close()
	d.tt.Advance(200 * time.Millisecond)
	d.a.settleOn(d.a.doc)
	d.tt.Advance(20 * time.Millisecond)
	m.chooseRest(1)
	settleMerge(d.tt)
	settleMerge(d.tt)
	for i, p := range m.places {
		if want := map[bool]mergeChoice{true: chooseLocal, false: chooseRemote}[i == 0]; p.choice != want {
			t.Fatalf("place %d: got %v, want %v", i, p.choice, want)
		}
	}
}

// newListDemo shows the conflict page of a document with n places to decide.
func newListDemo(t *testing.T, n int) *gitDemo {
	text := func(what string) string {
		var b strings.Builder
		b.WriteString("# 清单\n")
		for i := range n {
			fmt.Fprintf(&b, "\n第 %d 段%s。\n\n中间的第 %d 段。\n", i, what, i)
		}
		return b.String()
	}
	d := newSyncDemo(t, "Journal/清单.md", [3]string{text(""), text("，本机写的"), text("，云端写的")}, persistedConflict{})
	d.tap("解决冲突")
	return d
}

// Nobody waits a minute for hundreds of places.
func TestMergeTakesManyInAShortTime(t *testing.T) {
	d := newListDemo(t, 200)
	m := d.merge()
	m.chooseRest(1)
	d.tt.Advance(3 * time.Second)
	if left := len(m.left()); len(m.places) != 200 || left != 0 || m.held != 0 {
		t.Fatalf("%d of %d are left, %d are counted", left, len(m.places), m.held)
	}
}

// A copy is settled although the sync has a conflict of the same document.
func TestMergeOfACopyBesideAConflict(t *testing.T) {
	d := newCopyDemo(t)
	copyRel := d.a.doc.rel
	cf := d.a.loadPersistedConflicts()[0]
	recorded := cf
	recorded.ConflictCopyPath, recorded.RemoteText = "", strings.Replace(cf.RemoteText, "第四周", "最后一周", 1)
	d.a.savePersistedConflicts([]persistedConflict{cf, recorded})
	d.a.trashFile = os.Remove
	d.tap("合并到原文档")
	d.tap("采用云端")
	d.a.openConflict(conflict{source: mergeCloud, space: d.a.doc.space, rel: gitDemoMinutes, cloud: recorded})
	settleMerge(d.tt)
	if m := d.merge(); m.decided() != 0 || len(d.a.merges) != 2 {
		t.Fatalf("%d decided about the other one, of %d", m.decided(), len(d.a.merges))
	}
	d.a.openConflict(conflict{source: mergeCloud, space: d.a.doc.space, rel: gitDemoMinutes, cloud: cf})
	settleMerge(d.tt)
	d.a.checkDisk()
	d.tap("完成合并")
	if got := d.read(gitDemoMinutes); !strings.Contains(got, "十月第四周") || d.exists(copyRel) {
		t.Fatalf("got %q", got)
	}
	if left := d.a.loadPersistedConflicts(); len(left) != 1 || left[0].ConflictCopyPath != "" {
		t.Fatalf("left %+v", left)
	}
	d.tap("下一篇")
	d.tap("采用云端")
	d.tap("完成合并")
	if got := d.read(gitDemoMinutes); !strings.Contains(got, "十月最后一周") || len(d.a.loadPersistedConflicts()) != 0 {
		t.Fatalf("got %q", got)
	}
}

// There is nothing to decide any more, and the repository is busy.
func TestMergeWithoutAPlaceWhileBusy(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes, gitDemoPicture)
	d.write(gitDemoMinutes, mergeDemoMinutes[2])
	d.a.checkDisk()
	settleGit(d.tt)
	d.a.gitPanel.busy = gitWorking
	d.a.modelChanged()
	d.tap("解决冲突")
	d.has("两边改的地方不重叠，已经合到一起")
	if d.offers("完成合并") {
		t.Fatal("it cannot be saved yet")
	}
	d.a.gitPanel.busy = gitIdle
	d.a.modelChanged()
	settleMerge(d.tt)
	d.tap("完成合并")
	settleGit(d.tt)
	if n := d.a.gitPanelConflictCount(); n != 1 {
		t.Fatalf("%d conflicts", n)
	}
}

// A copy leads to its original by the name alone. Nothing says over a locked
// original why it is not merged, so that is told.
func TestMergeOfACopyIntoALockedDocument(t *testing.T) {
	const copied = "Journal/周会纪要 (冲突副本 2026-10-15 1347).md"
	d := newCopyDemo(t)
	d.write(copied, d.a.doc.text())
	d.a.savePersistedConflicts(nil)
	d.a.refreshTree()
	d.a.state.ActiveSpace().SetReadOnly(gitDemoMinutes, true)
	d.a.open(copied)
	settleMerge(d.tt)
	d.tap("合并到原文档")
	if d.a.doc.rel != gitDemoMinutes || d.a.openMerge(d.a.doc) != nil || !d.tt.HasText(mergeLockedText) {
		t.Fatalf("on %s, merging %v: %q", d.a.doc.rel, d.a.openMerge(d.a.doc) != nil, d.tt.Texts())
	}
	d.a.setDocumentReadOnly(d.a.doc, false)
	d.a.open(copied)
	settleMerge(d.tt)
	d.tap("合并到原文档")
	d.merge()
}

// shortMinutes has two places to decide, and nothing else.
func shortMinutes(first, second string) string {
	return "# 周会纪要\n\n## 灰度\n\n十月第三周开始灰度。\n\n负责人：" + first + "\n\n## 官网\n\n更新日志当天一起发布。\n\n负责人：" + second + "\n\n## 下一步\n\n周五看一遍数据。\n"
}

// The place the user wrote a text for is none any more. They have decided about
// the other one, so the text does not go there.
func TestMergeOwnTextOfAPlaceThatIsGone(t *testing.T) {
	const own = "负责人：林夏写文案，陈默负责上线。"
	for name, change := range map[string]func(d *gitDemo){
		"the cloud has the old text": func(d *gitDemo) {
			list := d.a.loadPersistedConflicts()
			list[0].RemoteText = shortMinutes("周远", "待定")
			d.a.savePersistedConflicts(list)
		},
		"the file has the text of the cloud": func(d *gitDemo) { d.write(gitDemoMinutes, shortMinutes("林夏", "陈默")) },
	} {
		t.Run(name, func(t *testing.T) {
			d := newSyncDemo(t, gitDemoMinutes, [3]string{shortMinutes("待定", "待定"), shortMinutes("林夏", "林夏"), shortMinutes("周远", "陈默")}, persistedConflict{})
			d.tap("解决冲突")
			d.tap("采用本机")
			d.tap("自己改")
			d.tt.Type(own)
			d.tap("用这段")
			d.has("2 处都决定好了")
			change(d)
			d.a.checkDisk()
			d.tells("「周会纪要」刚才又被改过，请再看一遍", "你写的内容已经存进版本历史")
			settleMerge(d.tt)
			if places := d.merge().places; len(places) != 1 || places[0].choice != chooseLocal || places[0].draft != nil {
				t.Fatalf("%d places, the first with %d and a text %v", len(places), places[0].choice, places[0].draft != nil)
			}
			if n := d.kept(gitDemoMinutes, own); n != 1 {
				t.Fatalf("%d versions with the text", n)
			}
		})
	}
}

// moves gives a file another name, as other programs do.
func (d *gitDemo) moves(from, to string) {
	d.t.Helper()
	d.must(os.MkdirAll(filepath.Dir(filepath.Join(d.root, filepath.FromSlash(to))), 0o755))
	d.must(os.Rename(filepath.Join(d.root, filepath.FromSlash(from)), filepath.Join(d.root, filepath.FromSlash(to))))
	d.a.moved(d.a.state.ActiveSpace(), from, to)
}

// writeOwn has the user write text for the first place of a conflict.
func (d *gitDemo) writeOwn(text string, used bool) {
	d.t.Helper()
	d.tap("自己改")
	d.tt.Type(text)
	settleMerge(d.tt)
	if used {
		d.tap("用这段")
	}
}

// One side of the file is taken whole in the end, as it went from the folder.
// What the user wrote for a place before that is in the versions of their
// document, wherever that is.
func TestMergeOwnTextOfAFileTakenWhole(t *testing.T) {
	const own, moved = "先给内测用户，再给大家用。", "归档/十月周会.md"
	for _, used := range []bool{true, false} {
		for _, press := range []string{"采用远端", "删掉这个文件"} {
			for _, moves := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, used %v, moved %v", press, used, moves), func(t *testing.T) {
					d := newMergeDemo(t, gitDemoMinutes)
					d.a.trashFile = os.Remove
					d.tap("解决冲突")
					d.writeOwn(own, used)
					at := gitDemoMinutes
					if moves {
						d.moves(gitDemoMinutes, moved)
						at = moved
					} else {
						d.a.trash(gitDemoMinutes)
					}
					d.a.refreshGitState(true)
					settleGit(d.tt)
					d.noMerge()
					d.a.gitResolve(gitDemoMinutes)
					settleMerge(d.tt)
					d.must(d.tt.Click(press))
					d.tells("「周会纪要」没有用上你写的内容", "你写的内容已经存进版本历史")
					if n := d.kept(at, own); n != 1 {
						t.Fatalf("%d versions with the text", n)
					}
					if d.offers("查看") != d.exists(at) {
						t.Fatalf("offers to show it: %v", d.offers("查看"))
					}
					if !d.exists(at) {
						return
					}
					settleGit(d.tt)
					d.must(d.tt.Click("查看"))
					settleMerge(d.tt)
					d.showsVersion(at, own)
				})
			}
		}
	}
}

// What the user wrote stays in the versions also when an ordinary one, which
// the next that is taken would replace, has it already.
func TestMergeOwnTextStaysAVersion(t *testing.T) {
	const own = "先给内测用户，再给大家用。"
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	d.writeOwn(own, true)
	text, err := d.merge().recordOwn()
	d.must(err)
	root, now := d.a.historyRoot(d.a.state.ActiveSpace()), time.Now()
	d.must(os.RemoveAll(filepath.Join(root, filepath.FromSlash(history.Dir))))
	d.must(history.Record(root, gitDemoMinutes, text, now, false))
	_, err = d.merge().recordOwn()
	d.must(err)
	d.must(history.Record(root, gitDemoMinutes, "later", now.Add(time.Minute), false))
	if n := d.kept(gitDemoMinutes, own); n != 1 {
		t.Fatalf("%d versions with the text", n)
	}
}

// A document gets another name while the cloud's version waits. That is
// another document to the cloud, so nothing is left to decide.
func TestMergeOfADocumentThatGetsAnotherName(t *testing.T) {
	const own, moved = "先给内测用户，再给大家用。", "归档/十月周会.md"
	for name, c := range map[string]struct {
		open  func(t *testing.T) *gitDemo
		start string
	}{
		"cloud": {func(t *testing.T) *gitDemo {
			return newSyncDemo(t, gitDemoMinutes, mergeDemoMinutes, persistedConflict{})
		}, "解决冲突"},
		"copy": {newCopyDemo, "合并到原文档"},
	} {
		for _, open := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, open %v", name, open), func(t *testing.T) {
				d := c.open(t)
				d.tap(c.start)
				d.writeOwn(own, true)
				if !open {
					d.tap("以后再说")
				}
				d.moves(gitDemoMinutes, moved)
				d.tells("「周会纪要」的冲突已经不在了", "你写的内容已经存进版本历史")
				d.noMerge()
				if n := d.kept(moved, own); n != 1 || len(d.a.merges) != 0 {
					t.Fatalf("%d versions with the text, %d merges", n, len(d.a.merges))
				}
				d.must(d.tt.Click("查看"))
				settleMerge(d.tt)
				d.showsVersion(moved, own)
			})
		}
	}
}

// What is left to decide between a document and its file goes with both.
func TestMergeWithTheDiskFollowsTheDocument(t *testing.T) {
	const own, moved = "先给内测用户，再给大家用。", "归档/十月周会.md"
	for _, open := range []bool{true, false} {
		d := newDiskDemo(t)
		d.tap("逐处选择")
		d.writeOwn(own, true)
		if !open {
			d.tap("以后再说")
		}
		d.moves(gitDemoMinutes, moved)
		settleMerge(d.tt)
		d.lacks("的冲突已经不在了")
		if !open {
			d.tap("解决冲突")
		}
		if m := d.merge(); m.decided() != 1 || d.a.doc.rel != moved {
			t.Fatalf("%d places are decided in %q", m.decided(), d.a.doc.rel)
		}
		d.tap("完成合并")
		d.noMerge()
		if got := d.read(moved); !strings.Contains(got, own) || d.exists(gitDemoMinutes) || d.a.doc.conflict {
			t.Fatalf("still in conflict: %v, the file has %q", d.a.doc.conflict, got)
		}
	}
}

// A document that is moved to another space takes along what the user wrote.
func TestMergeOwnTextGoesToAnotherSpace(t *testing.T) {
	const own = "先给内测用户，再给大家用。"
	d := newSyncDemo(t, gitDemoMinutes, mergeDemoMinutes, persistedConflict{})
	other := d.another("读书")
	d.tap("解决冲突")
	d.writeOwn(own, true)
	d.tap("以后再说")
	to := d.a.moveAcross(d.a.state.ActiveSpace().ID, gitDemoMinutes, other.ID, "")
	d.tells("你写的内容已经存进版本历史")
	if d.a.state.ActiveSpace() != other || d.kept(to, own) != 1 {
		t.Fatalf("%q in %q has %d versions with the text", to, d.a.state.ActiveSpace().Name, d.kept(to, own))
	}
}

// The user begins to write in one place while the rest is taken from a side.
func TestMergeTakesTheRestAroundWhatIsWritten(t *testing.T) {
	const own = "整理灰度名单，周四前发出"
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	m := d.merge()
	m.chooseRest(1)
	d.tt.Frame()
	last := m.places[1]
	m.writeOwn(last)
	settleMerge(d.tt)
	if m.places[0].choice != chooseRemote || last.choice != chooseNone || m.writing != last || m.held != 0 {
		t.Fatalf("got %d and %d, %d are counted", m.places[0].choice, last.choice, m.held)
	}
	d.tt.Type(own)
	settleMerge(d.tt)
	d.tap("用这段")
	d.tap("完成合并")
	settleGit(d.tt)
	if got := d.read(gitDemoMinutes); !strings.Contains(got, own) || !strings.Contains(got, mergeDecisionTheirs) {
		t.Fatalf("got %q", got)
	}
}

// To take the rest from a side leaves alone what the user is writing.
func TestMergeTakesTheRestWhileOneIsWritten(t *testing.T) {
	const own = "先给内测用户，再给大家用。"
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	d.writeOwn(own, false)
	m := d.merge()
	d.tap("全部采用")
	d.tap("剩下的都采用本机的写法")
	m.chooseRest(1) // from a menu that was open all the time
	settleMerge(d.tt)
	if m.writing != m.places[0] || m.places[0].choice != chooseNone || m.places[1].choice != chooseLocal || m.held != 0 {
		t.Fatalf("got %d and %d, %d are counted, writing %v", m.places[0].choice, m.places[1].choice, m.held, m.writing != nil)
	}
	if rest := m.strip().buttons[0]; rest.do != stripDoRest || !rest.off {
		t.Fatalf("no other place is left to take: %+v", rest)
	}
	d.tap("用这段")
	d.tap("完成合并")
	settleGit(d.tt)
	if got := d.read(gitDemoMinutes); !strings.Contains(got, own) || !strings.Contains(got, mergeTodoMine) {
		t.Fatalf("got %q", got)
	}
}

// A merge that is over is forgotten, whatever shows by then. The next conflict
// of the document begins anew.
func TestMergeThatIsOverIsForgotten(t *testing.T) {
	const own = "先给内测用户，再给大家用。"
	for name, end := range map[string]func(t *testing.T) (d *gitDemo, told []string){
		"the disk has the same": func(t *testing.T) (*gitDemo, []string) {
			d := newDiskDemo(t)
			d.write(gitDemoMinutes, d.a.doc.text())
			d.a.checkDisk()
			settleMerge(d.tt)
			d.tap("逐处选择")
			return d, nil
		},
		"Escape at once": func(t *testing.T) (*gitDemo, []string) {
			d := newDiskDemo(t)
			d.tap("逐处选择")
			d.writeOwn(own, true)
			d.must(d.tt.Click("完成合并"))
			d.tt.Advance(60 * time.Millisecond)
			d.tt.Key(0, ui.KeyEscape)
			return d, nil
		},
		"put off meanwhile": func(t *testing.T) (*gitDemo, []string) {
			d := newMergeDemo(t, gitDemoMinutes)
			d.tap("解决冲突")
			d.writeOwn(own, true)
			d.tap("采用本机")
			release := d.held()
			d.must(d.tt.Click("完成合并"))
			d.tt.Advance(400 * time.Millisecond)
			d.must(d.tt.Click("以后再说"))
			release()
			settleGit(d.tt)
			return d, nil
		},
		"another space shows": func(t *testing.T) (*gitDemo, []string) {
			d := newMergeDemo(t, gitDemoMinutes, gitDemoRoadmap)
			home, other := d.a.state.ActiveSpace(), d.another("读书")
			d.tap("解决冲突")
			d.writeOwn(own, true)
			d.tap("采用本机")
			release := d.held()
			d.must(d.tt.Click("完成合并"))
			d.tt.Advance(400 * time.Millisecond)
			d.visit(other)
			release()
			settleGit(d.tt)
			return d, d.visit(home)
		},
	} {
		t.Run(name, func(t *testing.T) {
			d, told := end(t)
			settleMerge(d.tt)
			if len(d.a.merges) != 0 || d.a.doc.conflict {
				t.Fatalf("%d merges are left, in conflict %v", len(d.a.merges), d.a.doc.conflict)
			}
			if slices.Contains(told, "「周会纪要」的冲突已经不在了") || d.kept(gitDemoMinutes, own) > 1 {
				t.Fatalf("the text is used, and still kept: %q", told)
			}
			d.a.doc.ed.SetSelection(0, 0)
			d.a.doc.ed.ReplaceText(nil, "又改了")
			d.write(gitDemoMinutes, "# 别处\n\n完全不同的一篇。\n")
			d.a.checkDisk()
			settleMerge(d.tt)
			d.has("用磁盘上的版本", "保留我的修改", "逐处选择")
		})
	}
}

// The file that was deleted is there again while the user is asked which side
// to take whole.
func TestMergeOfAFileThatIsBack(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.a.trashFile = os.Remove
	d.a.trash(gitDemoMinutes)
	d.a.refreshGitState(true)
	settleGit(d.tt)
	d.a.gitResolve(gitDemoMinutes)
	settleMerge(d.tt)
	d.has("「周会纪要」在本机已经删除，在远端改过")
	d.write(gitDemoMinutes, mergeDemoMinutes[1])
	d.a.filesChanged(d.a.state.ActiveSpace().ID, []mygo.FileEvent{{Op: mygo.FileCreate, Path: gitDemoMinutes}})
	settleMerge(d.tt)
	settleGit(d.tt)
	d.noMerge()
	d.a.gitResolve(gitDemoMinutes)
	settleMerge(d.tt)
	d.has("还有 2 处需要你决定")
}

// Nobody has the copy open that the page puts together with its document.
func TestMergeHearsOfAChangeToTheCopy(t *testing.T) {
	d := newCopyDemo(t)
	copy := d.a.doc.rel
	d.tap("合并到原文档")
	m := d.merge()
	if d.a.residentDocument(d.a.state.ActiveSpace().ID, copy) != nil {
		t.Fatal("setup: the copy is open")
	}
	d.write(copy, strings.Replace(d.read(copy), "10% 的用户", "20% 的用户", 1))
	d.a.filesChanged(d.a.state.ActiveSpace().ID, []mygo.FileEvent{written(copy)})
	settleMerge(d.tt)
	if m.reads != 2 || !strings.Contains(strings.Join(m.places[0].sides[1].lines, "\n"), "20% 的用户") {
		t.Fatalf("read %d times, the copy says %q", m.reads, m.places[0].sides[1].lines)
	}
}

// Files still wait when another program changes the document that was merged
// last, while the user writes in it. That comes first.
func TestStripTellsOfTheDiskFirst(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes, gitDemoRoadmap)
	d.tap("解决冲突")
	d.merge().chooseRest(1)
	settleMerge(d.tt)
	d.tap("完成合并")
	settleGit(d.tt)
	settleMerge(d.tt)
	d.has("「周会纪要」已合并，还有 1 个文件需要你决定")
	d.a.doc.ed.SetSelection(3, 3)
	d.a.doc.ed.ReplaceText(nil, "刚写的")
	d.write(gitDemoMinutes, mergeDemoMinutes[0])
	d.a.checkDisk()
	settleMerge(d.tt)
	d.has("文件在别处改过，这里还有没保存的修改", "用磁盘上的版本", "保留我的修改")
	d.lacks("还有 1 个文件需要你决定")
	d.tap("保留我的修改")
	d.has("「周会纪要」已合并，还有 1 个文件需要你决定")
}

// A newer ArcMD has written the document. There are no words to choose among.
func TestDiskConflictWithANewerArcMD(t *testing.T) {
	const rel = "Journal/旧文档.arcmd"
	encode := func(text string) string {
		out, err := editor.ImportMarkdown(text).EncodeFile()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, newer := range []bool{false, true} {
		a, tt, w := watchApp(t)
		d := &gitDemo{t: t, a: a, tt: tt, root: root(a), now: time.Now()}
		d.write(rel, encode("第一段。\n"))
		a.refreshTree()
		a.open(rel)
		settleMerge(tt)
		a.doc.ed.SetSelection(0, 0)
		a.doc.ed.ReplaceText(nil, "{待定} ") // which is no JSON
		tt.Frame()
		writes := func(newer bool) {
			theirs := encode("第一段，别处改过。\n")
			if newer {
				theirs = regexp.MustCompile(`"version": \d+`).ReplaceAllString(theirs, fmt.Sprintf(`"version": %d`, model.CurrentVersion+1))
			}
			if unread(rel, theirs) != newer || unread(rel, a.doc.text()) {
				t.Fatalf("%q and %q", theirs, a.doc.text())
			}
			d.write(rel, theirs)
			w.fire(t, a, tt, written(rel))
			settleMerge(tt)
		}
		writes(newer)
		d.has("用磁盘上的版本", "保留我的修改")
		if d.offers("逐处选择") == newer {
			t.Fatalf("a newer one: %v, offers its places: %v", newer, !newer)
		}
		if newer {
			continue
		}
		d.tap("逐处选择")
		if m := d.merge(); len(m.places) != 1 {
			t.Fatalf("%d places", len(m.places))
		}
		// It gets a newer one after the user put that off.
		d.tap("以后再说")
		writes(true)
		d.has("用磁盘上的版本", "保留我的修改")
		if d.offers("逐处选择") || d.offers("解决冲突") {
			t.Fatal("there is nothing to choose among any more")
		}
	}
}

// What the user writes may look like the file itself.
func TestDiskConflictAboutTextLikeAFile(t *testing.T) {
	const rel = "Journal/格式.arcmd"
	encode := func(text string) string {
		out, err := editor.ImportMarkdown(text).EncodeFile()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	whole := strings.Join(strings.Fields(encode("别的内容。\n")), " ")
	for name, typed := range map[string]string{"its beginning": `{"format":"arcmd"}`, "all of one": whole} {
		t.Run(name, func(t *testing.T) {
			a, tt, w := watchApp(t)
			d := &gitDemo{t: t, a: a, tt: tt, root: root(a), now: time.Now()}
			d.write(rel, encode("第一段。\n\n第二段。\n"))
			a.refreshTree()
			a.open(rel)
			settleMerge(tt)
			a.doc.ed.SetSelection(0, len([]rune("第一段。")))
			a.doc.ed.ReplaceText(nil, typed)
			tt.Frame()
			mine := a.doc.text()
			d.write(rel, encode("第一段，别处改过。\n\n第二段。\n"))
			w.fire(t, a, tt, written(rel))
			settleMerge(tt)
			a.openCloudPanel()
			settleMerge(tt)
			d.has("文件在别处改过 · 1 处冲突")
			d.tap("逐处选择")
			m := d.merge()
			if len(m.places) != 1 || m.from[1] != mine {
				t.Fatalf("%d places, and mine is %q", len(m.places), m.from[1])
			}
			m.chooseRest(0)
			settleMerge(tt)
			m.finish()
			settleMerge(tt)
			if got := a.doc.text(); got != mine || a.doc.dirty() {
				t.Fatalf("the document is %q", got)
			}
			if doc, err := model.Decode(d.read(rel)); err != nil || editor.ExportMarkdown(doc) != mine {
				t.Fatalf("the file holds %q: %v", d.read(rel), err)
			}
		})
	}
}

// What the user wrote for a conflict that is not settled is in the versions of
// the document when ArcMD has closed.
func TestMergeWhenArcMDCloses(t *testing.T) {
	const own = "先给内测用户，再给大家用。"
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	d.tap("自己改")
	d.tt.Type(own)
	settleMerge(d.tt)
	closed := d.closing()
	for range 2 { // it may take two attempts
		d.a.closeMain(&fakeMainWindow{}, "windows")
	}
	if !closed() {
		t.Fatal("still open")
	}
	if n := d.kept(gitDemoMinutes, own); n != 1 {
		t.Fatalf("%d versions with the text", n)
	}
}

// ArcMD waits for Git before it closes, while the user writes on. Nothing is
// decided by that, and all of the text is kept.
func TestMergeWhenArcMDClosesLater(t *testing.T) {
	const first, rest = "先给内测用户", "，再给大家用。"
	d := newSyncDemo(t, gitDemoMinutes, mergeDemoMinutes, persistedConflict{})
	d.tap("解决冲突")
	d.writeOwn(first, false)
	d.closing()
	d.a.gitPanel.ensure()
	d.a.gitPanel.running[d.a.state.ActiveSpace().ID] = 1 // a push that is on its way
	if d.a.closeMain(&fakeMainWindow{}, "windows") {
		t.Fatal("closed while Git works")
	}
	if n := d.merge().decided(); n != 0 || d.kept(gitDemoMinutes, first) != 1 {
		t.Fatalf("%d places are decided, %d versions have the text", n, d.kept(gitDemoMinutes, first))
	}
	d.tt.Type(rest)
	settleMerge(d.tt)
	d.a.gitPanel.running = map[string]int{}
	if !d.a.closeMain(&fakeMainWindow{}, "windows") || d.kept(gitDemoMinutes, first+rest) != 1 {
		t.Fatalf("%d versions have all of the text", d.kept(gitDemoMinutes, first+rest))
	}
}

// Before the user is done with a text for a database it is none. It is kept all
// the same, for them to read.
func TestMergeOwnTextThatIsNoDatabase(t *testing.T) {
	d := newDatabaseDemo(t, renameTasks(t, "本周任务"), renameTasks(t, "任务清单"))
	d.a.gitResolve(docDemoTasks)
	settleMerge(d.tt)
	d.tap("自己改")
	ed := d.merge().places[0].draft
	before, _, _ := strings.Cut(ed.Text(), "本周任务")
	ed.SetSelection(ui.UTF16Len(before), ed.Len()) // with the quote behind it
	d.tt.Type("灰度任务")
	settleMerge(d.tt)
	d.a.gitAbortMerge()
	settleGit(d.tt)
	d.tells("你写的内容已经存进版本历史")
	d.must(d.tt.Click("查看"))
	settleMerge(d.tt)
	d.has("版本历史 · 任务", `"title": "灰度任务`)
	d.lacks("恢复此版本")
}

// 自己改 begins with what stands there when that is a table or code. Nothing
// is kept of it when the user does not touch it.
func TestMergeNothingIsWritten(t *testing.T) {
	for kind, text := range map[string]string{
		"code":   "```go\nfmt.Println(%s)\n```",
		"table":  "| 项目 | 数量 |\n| --- | --- |\n| 问题 | %s |",
		"toggle": "<details>\n<summary>一共 %s 个</summary>\n\n先看这里。\n\n</details>",
	} {
		for _, write := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, written %v", kind, write), func(t *testing.T) {
				var sides [3]string
				for i, n := range [...]string{"1", "2", "3"} {
					sides[i] = "# 说明\n\n第一段。\n\n" + fmt.Sprintf(text, n) + "\n\n完。\n"
				}
				d := newSyncDemo(t, gitDemoMinutes, sides, persistedConflict{})
				d.tap("解决冲突")
				d.tap("自己改")
				ed := d.merge().writing.draft
				if ed.Text() == "" {
					t.Fatal("setup: it begins with nothing")
				}
				if write {
					ed.SetSelection(ed.Len(), ed.Len())
					ed.ReplaceText(nil, "0")
					d.tt.Frame()
				}
				d.tt.Key(0, ui.KeyEscape)
				settleMerge(d.tt)
				d.a.savePersistedConflicts(nil)
				d.a.checkDisk()
				if told := d.soon("你写的内容已经存进版本历史"); told != write || d.kept(gitDemoMinutes, "说明") > 0 != write {
					t.Fatalf("told %v, %d versions", told, d.kept(gitDemoMinutes, "说明"))
				}
			})
		}
	}
}

// What the user wrote is in the versions of the document, also when that has a
// window of its own.
func TestMergeOwnTextOfAWindow(t *testing.T) {
	const own = "先给内测用户，再给大家用。"
	d := newSyncDemo(t, gitDemoMinutes, mergeDemoMinutes, persistedConflict{})
	d.a.open(gitDemoIdeas)
	settleMerge(d.tt)
	var win *fakeWindow
	d.a.newWindow = func(title string, view func(), close func() bool) windowHandle {
		win = &fakeWindow{title: title, view: view, close: close}
		return win
	}
	d.a.openInWindow(d.a.state.ActiveSpace(), gitDemoMinutes)
	settleMerge(d.tt)
	there := *d
	there.tt = ui.NewTester(win.view, 900, 700)
	settleMerge(there.tt)
	tap := func(label string) {
		t.Helper()
		there.tap(label)
		settleMerge(d.tt) // both have one clock
		settleMerge(there.tt)
	}
	tap("解决冲突")
	tap("自己改")
	there.tt.Type(own)
	tap("用这段")
	d.a.savePersistedConflicts(nil)
	d.a.refreshMerges()
	d.tells("你写的内容已经存进版本历史")
	d.must(d.tt.Click("查看"))
	settleMerge(d.tt)
	d.showsVersion(gitDemoMinutes, own)
	if len(d.a.windows) != 0 {
		t.Fatalf("%d windows", len(d.a.windows))
	}
}

// A database that stands in the places to decide about shows what is changed in
// it meanwhile.
func TestMergePlacesShowAChangedDatabase(t *testing.T) {
	var sides [3]string
	for i, h := range [...]float32{400, 420, 440} {
		sides[i] = "# 手册\n\n先看这一节。\n\n" + editor.FormatDatabaseEmbed(editor.DatabaseEmbedSpec{Target: docDemoTasks, Height: h}, "| 名称 |\n| --- |\n| 发布清单 |") + "\n\n再继续。\n"
	}
	d := newSyncDemo(t, "手册.md", sides, persistedConflict{})
	writeTasks(t, d.root)
	d.a.refreshTree()
	d.a.toggleSidebar()
	d.tt.Resize(1500, 1400)
	settleMerge(d.tt)
	d.tap("解决冲突")
	done := func() (n int) {
		for _, text := range d.tt.Texts() {
			if text == "已完成" {
				n++
			}
		}
		return n
	}
	if n := done(); n != 0 {
		t.Fatalf("setup: %d are done", n)
	}
	setTask(t, d.root, "回归测试", "已完成")
	d.a.filesChanged(d.a.state.ActiveSpace().ID, []mygo.FileEvent{written(docDemoTasks), written("任务/回归测试.md")})
	settleMerge(d.tt)
	if n := done(); n != 2 {
		t.Fatalf("%d of the two places show it", n)
	}
}

// What the user decided about a change to the file is over with it. The next
// one is asked about from the start.
func TestMergeOfAnotherConflictWithTheDisk(t *testing.T) {
	for name, end := range map[string]func(d *gitDemo){
		"the file's version":    func(d *gitDemo) { d.a.useDisk() },
		"mine":                  func(d *gitDemo) { d.a.keepMine() },
		"restored in its place": func(d *gitDemo) { d.must(d.a.doc.write(true)) },
	} {
		d := newDiskDemo(t)
		d.tap("逐处选择")
		d.tap("采用这里的修改")
		d.tap("以后再说")
		end(d)
		d.a.modelChanged()
		settleMerge(d.tt)
		d.lacks("解决冲突", "文件在别处改过")

		d.a.doc.ed.SetSelection(0, 0)
		d.a.doc.ed.ReplaceText(nil, "又改了")
		d.write(gitDemoMinutes, "# 别处\n\n完全不同的一篇。\n")
		d.a.checkDisk()
		settleMerge(d.tt)
		d.has("文件在别处改过，这里还有没保存的修改", "用磁盘上的版本", "保留我的修改")
		d.tap("逐处选择")
		if m := d.merge(); m.decided() != 0 || len(d.a.merges) != 1 {
			t.Fatalf("%s: %d decided in one of %d merges", name, m.decided(), len(d.a.merges))
		}
	}
}

// It may come while the page of the last one still folds away.
func TestMergeOfAnotherConflictAtOnce(t *testing.T) {
	d := newDiskDemo(t)
	d.tap("逐处选择")
	d.tap("采用这里的修改")
	d.must(d.tt.Click("完成合并"))
	was := d.a.merges[0]
	d.a.doc.ed.SetSelection(0, 0)
	d.a.doc.ed.ReplaceText(nil, "又改了")
	d.write(gitDemoMinutes, "# 别处\n\n完全不同的一篇。\n")
	d.a.checkDisk()
	d.a.settleOn(d.a.doc)
	settleMerge(d.tt)
	if m := d.merge(); m == was || m.decided() != 0 || len(d.a.merges) != 1 {
		t.Fatalf("the last one: %v, %d decided, %d merges", m == was, m.decided(), len(d.a.merges))
	}
}

// Both versions of a picture take a while to be read. What the user turned to
// in the meantime stays in front.
func TestMergeOfAPictureThatComesTooLate(t *testing.T) {
	for name, goes := range map[string]func(d *gitDemo){
		"another conflict":             func(d *gitDemo) { d.a.settleOn(d.a.doc) },
		"what changed in the document": func(d *gitDemo) { d.a.gitReview(gitDemoMinutes, "") },
	} {
		t.Run(name, func(t *testing.T) {
			d := newMergeDemo(t, gitDemoMinutes, gitDemoPicture)
			d.add(gitDemoMinutes, "再加一条。\n")
			d.a.checkDisk()
			release := d.held()
			d.a.gitResolve(gitDemoPicture)
			d.a.gitPanel.background = nil
			goes(d)
			settleMerge(d.tt)
			shows := func() (*docMerge, *docReview) { return d.a.openMerge(d.a.doc), d.a.doc.review }
			merge, review := shows()
			if merge == nil && review == nil {
				t.Fatalf("setup: %q", d.tt.Texts())
			}
			release()
			settleMerge(d.tt)
			if m, r := shows(); m != merge || r != review {
				t.Fatalf("the picture came over it: %q", d.tt.Texts())
			}
			d.a.gitResolve(gitDemoPicture)
			settleMerge(d.tt)
			d.has("两边都换过「首页截图.png」")
		})
	}
}

// A folder is renamed only in case while a document in it waits. On many disks
// that is still the same file: it opens once, and stays in conflict. A page that
// shows keeps what was decided, and the sync hears of it by the name it knows.
func TestConflictOfADocumentRenamedInCase(t *testing.T) {
	const renamed = "journal/周会纪要.md"
	both := mergedMinutes(mergeDecisionMine, mergeTodoTheirs)
	for name, c := range map[string]struct {
		open  func(t *testing.T) *gitDemo
		start string
		taps  []string
		want  string
	}{
		"of a pull": {func(t *testing.T) *gitDemo { return newMergeDemo(t, gitDemoMinutes) },
			"解决冲突", []string{"采用本机", "采用远端"}, both},
		"of the cloud's": {func(t *testing.T) *gitDemo {
			return newSyncDemo(t, gitDemoMinutes, mergeDemoMinutes, persistedConflict{RemoteETag: "v2"})
		}, "解决冲突", []string{"采用本机", "采用云端"}, both},
		"of a copy": {newCopyDemo, "合并到原文档", []string{"采用云端"}, "十月第四周开始灰度，先覆盖 10%"},
	} {
		for _, begun := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, begun %v", name, begun), func(t *testing.T) {
				d := c.open(t)
				if _, err := os.Stat(filepath.Join(d.root, "JOURNAL")); err != nil {
					t.Skip("this disk has both")
				}
				d.a.trashFile = os.Remove
				waits, ok := d.a.conflictOf(d.a.doc)
				if !ok {
					t.Fatal("setup: no conflict")
				}
				taps := append([]string{c.start}, c.taps...)
				if begun {
					for ; len(taps) > 1; taps = taps[1:] {
						d.tap(taps[0])
					}
				}
				d.moves("Journal", "journal")
				if !begun {
					d.a.openConflict(waits) // which still says how the folder was called
					settleMerge(d.tt)
					taps = taps[1:]
				}
				for _, r := range d.a.residentDocuments() {
					if !strings.HasPrefix(r.rel, "journal/") {
						t.Fatalf("%q is open twice", r.rel)
					}
				}
				d.a.refreshGitPanel()
				settleGit(d.tt)
				for _, label := range append(taps, "完成合并") {
					d.tap(label)
				}
				settleGit(d.tt)
				d.noMerge()
				if got := d.read(renamed); !strings.Contains(got, c.want) || d.a.doc.rel != renamed || d.a.gitPanel.snap.PendingMerge != nil {
					t.Fatalf("%q has %q", d.a.doc.rel, got)
				}
				last, _ := readCloudBaseline(d.a.cloudSyncStateDir(), d.a.state.ActiveSpace().ID)
				told := last.Files[gitDemoMinutes]
				if left := d.a.recordedConflicts(); len(left) != 0 || told.RemoteETag != waits.cloud.RemoteETag || (told.LocalSHA256 == "resolved-pending-upload") != (waits.source == mergeCloud) {
					t.Fatalf("%d are left, and the sync was told %+v", len(left), told)
				}
			})
		}
	}
}

// A document that gets locked while the user has to take one side whole stays
// as it is.
func TestMergeOfAWholeFileThatGetsLocked(t *testing.T) {
	d := newGitDemo(t)
	d.push()
	other := t.TempDir()
	d.must(cloneInto(d.bare, other))
	d.must(os.Remove(filepath.Join(other, gitDemoRoadmap)))
	gitCommitAt(t, other, "删掉路线图", "", "周远", d.now)
	d.must(pushFrom(other))
	d.add(gitDemoRoadmap, "再加一条。\n")
	d.commit("补充路线图", "", "林夏", d.now)
	d.show()
	d.a.gitPull()
	settleGit(d.tt)
	d.a.gitResolve(gitDemoRoadmap)
	settleMerge(d.tt)
	d.has("「Q4 产品路线图」在远端已经删除，在本机改过")

	d.a.setDocumentReadOnly(d.a.doc, true)
	d.a.modelChanged()
	settleMerge(d.tt)
	d.has("两边都改过，但这篇文档已锁定，解锁后才能合并")
	_ = d.tt.Click("删掉这个文件")
	settleGit(d.tt)
	if !d.exists(gitDemoRoadmap) {
		t.Fatal("the locked document was deleted")
	}
	d.tap("解锁并解决")
	d.has("「Q4 产品路线图」在远端已经删除，在本机改过")
	// It counts when it is locked just after that, too.
	d.must(d.tt.Click("删掉这个文件"))
	d.a.setDocumentReadOnly(d.a.doc, true)
	settleGit(d.tt)
	if !d.exists(gitDemoRoadmap) {
		t.Fatal("the document was deleted after it was locked")
	}
	d.tap("解锁并解决")
	d.tap("删掉这个文件")
	settleGit(d.tt)
	if d.exists(gitDemoRoadmap) || d.a.gitPanel.snap.PendingMerge != nil {
		t.Fatal("the conflict is still there")
	}
}

// The page of a conflict may turn dark, or light again, while it is open. The
// texts in its places do so too.
func TestMergeFollowsTheTheme(t *testing.T) {
	page := func(dark ...bool) *image.RGBA {
		d := newMergeDemo(t, gitDemoMinutes)
		d.tt.SetDark(dark[0])
		d.tap("解决冲突")
		d.tap("采用本机")
		d.tap("自己改")
		for _, now := range dark[1:] {
			d.tt.SetDark(now)
			settleMerge(d.tt)
		}
		at := d.paper()
		return d.tt.Image().SubImage(image.Rect(int(at.X), int(at.Y), int(at.X+at.W), int(at.Y+at.H))).(*image.RGBA)
	}
	for _, dark := range []bool{true, false} {
		turned, from := page(!dark, dark), page(dark)
		differ := 0
		for y := from.Rect.Min.Y; y < from.Rect.Max.Y; y++ {
			for x := from.Rect.Min.X; x < from.Rect.Max.X; x++ {
				if turned.RGBAAt(x, y) != from.RGBAAt(x, y) {
					differ++
				}
			}
		}
		if differ > 0 {
			t.Errorf("dark=%v: %d pixels are not as on a page that opens like that", dark, differ)
		}
	}
}

// Git takes a while to note that a file is decided. What the user would choose
// or write in its page until then would be in no file.
func TestMergeTakesNothingWhileItIsSaved(t *testing.T) {
	d := newMergeDemo(t, gitDemoMinutes)
	d.tap("解决冲突")
	d.tap("采用本机")
	d.tap("采用本机")
	m := d.merge()
	release := d.held()
	d.must(d.tt.Click("完成合并"))
	d.tt.Advance(400 * time.Millisecond)
	d.tt.Frame()
	saved := d.read(gitDemoMinutes)
	_ = d.tt.Click("重新选择")
	settleMerge(d.tt)
	if left := len(m.left()); left != 0 || d.read(gitDemoMinutes) != saved {
		t.Fatalf("%d places are open again in a merge that is saved", left)
	}
	release()
	if len(d.a.merges) != 0 || d.read(gitDemoMinutes) != saved {
		t.Fatalf("the merge is not over: %q", d.tt.Texts())
	}
}
