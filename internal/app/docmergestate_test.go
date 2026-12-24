package app

import (
	"bytes"
	"errors"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	d.tap("采用云端")
	d.tap("完成合并")
	b, err := os.ReadFile(filepath.Join(other.Root, rel))
	if d.must(err); string(b) != theirs {
		t.Fatalf("got %q", b)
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
	for _, row := range []bool{true, false} {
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
