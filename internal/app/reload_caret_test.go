package app

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// writtenElsewhere is what another program does to a document, or the sync.
func writtenElsewhere(t *testing.T, a *App, tt *ui.Tester, rel, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root(a), filepath.FromSlash(rel)), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	a.filesChanged(a.state.ActiveSpace().ID, []mygo.FileEvent{{Op: mygo.FileWrite, Path: rel}})
	settle(tt)
}

// caretBehind puts the caret behind the text of a paragraph.
func caretBehind(t *testing.T, a *App, text string) {
	t.Helper()
	for _, l := range a.doc.ed.Doc.Leaves() {
		if l.Block.Text() == text {
			a.doc.ed.SetSelection(l.End, l.End)
			a.doc.ed.Focus()
			return
		}
	}
	t.Fatalf("no paragraph %q", text)
}

const (
	readingClub      = "# 读书会\n\n开头。\n\n这个月\n\n- 第一本\n- 第二本\n\n结尾。\n"
	readingClubLater = "# 读书会安排\n\n新的一段。\n\n开头改了。\n\n这个月读\n\n- 第一本\n- 第二本\n\n结尾也改了。\n"
)

// Another place of the document changes while the user writes: the caret stays
// in the words it stands in.
func TestTypingGoesOnWhereItWasAfterAReload(t *testing.T) {
	want := strings.Replace(readingClubLater, "这个月读", "这个月读XYZ", 1)
	t.Run("page", func(t *testing.T) {
		a, tt := newTestApp(t)
		writePage(t, a, "读书会.md", readingClub)
		a.open("读书会.md")
		settle(tt)
		caretBehind(t, a, "这个月")
		settle(tt)
		tt.Type("读")
		settle(tt)
		writtenElsewhere(t, a, tt, "读书会.md", readingClubLater)
		tt.Type("XYZ")
		settle(tt)
		if got := mustRead(t, root(a), "读书会.md"); got != want {
			t.Errorf("the file is\n%s\nwant\n%s", got, want)
		}
	})
	t.Run("source", func(t *testing.T) {
		a, tt := newTestApp(t)
		d := openSource(t, a, tt, "读书会.md", readingClub)
		before, _, _ := strings.Cut(readingClub, "这个月")
		at := utf8.RuneCountInString(before) + 3
		d.previewCaret, d.previewCaretPending = at, true
		d.sourceCaret, d.sourceSelStart, d.sourceSelEnd = at, at, at
		a.modelChanged()
		settle(tt)
		tt.Type("读")
		settle(tt)
		writtenElsewhere(t, a, tt, "读书会.md", readingClubLater)
		tt.Type("XYZ")
		settle(tt)
		if got := mustRead(t, root(a), "读书会.md"); got != want {
			t.Errorf("the file is\n%s\nwant\n%s", got, want)
		}
	})
}

// An input method composes while another place of the document changes. What it
// composes is not in the document yet, and goes where it was begun.
func TestComposingGoesOnWhereItWasAfterAReload(t *testing.T) {
	const text = "# 日记\n\n今天\n\n明天要做的事情有很多，先列在这里。\n\n| 事情 | 时间 |\n| --- | --- |\n| 开会 | 十点 |\n\n结尾。\n"
	later := strings.Replace("先看这里。\n\n"+text, "结尾。", "结尾改了。", 1)
	for _, tc := range []struct{ name, block, selected, typed, becomes string }{
		{"behind a word", "今天", "", "今天", "今天下雨了"},
		{"in a cell", "开会", "", "开会", "开会下雨了"},
		{"instead of words", "明天要做的事情有很多，先列在这里。", "先列在这里。", "先列在这里。", "下雨了"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := newTestApp(t)
			writePage(t, a, "日记.md", text)
			a.open("日记.md")
			settle(tt)
			caretBehind(t, a, tc.block)
			end := a.doc.ed.Caret
			a.doc.ed.SetSelection(end-utf8.RuneCountInString(tc.selected), end)
			settle(tt)
			tt.Compose("xia'yu", 6)
			tt.Frame()
			writtenElsewhere(t, a, tt, "日记.md", later)
			tt.Compose("xia'yu'le", 9)
			tt.Frame()
			tt.Type("下雨了")
			settle(tt)
			saveSettle(tt)
			if got, want := mustRead(t, root(a), "日记.md"), strings.Replace(later, tc.typed, tc.becomes, 1); got != want {
				t.Errorf("the file is\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// What is selected stays selected, and the page where it was scrolled to.
func TestReloadKeepsSelectionAndScroll(t *testing.T) {
	a, tt := newTestApp(t)
	text := "# 长文档\n\n" + strings.Repeat("一段。\n\n", 200) + "选中这几个字。\n"
	writePage(t, a, "长.md", text)
	a.open("长.md")
	settle(tt)
	caretBehind(t, a, "选中这几个字。")
	settle(tt)
	end := a.doc.ed.Caret
	a.doc.ed.SetSelection(end-5, end-1)
	a.doc.ed.SetScrollYImmediate(300)
	settle(tt)
	writtenElsewhere(t, a, tt, "长.md", strings.Replace(text, "一段。", "这一段改了。", 1))
	if y := a.doc.ed.Scroll.Y(); y != 300 {
		t.Errorf("scrolled to %v", y)
	}
	all := []rune(a.doc.ed.Text())
	if got := string(all[a.doc.ed.Anchor:a.doc.ed.Caret]); got != "这几个字" {
		t.Errorf("%q is selected", got)
	}
}

// A page scrolled to its end stays there: the backlinks below the text are part
// of its height from the first frame on.
func TestReloadAtTheEndKeepsScroll(t *testing.T) {
	a, tt := newTestApp(t)
	text := "# 长文档\n\n" + strings.Repeat("一段。\n\n", 200)
	writePage(t, a, "长.md", text)
	a.open("长.md")
	settle(tt)
	a.doc.ed.SetScrollYImmediate(a.doc.ed.Scroll.MaxY())
	settle(tt)
	at := a.doc.ed.Scroll.Y()
	if at < 1000 {
		t.Fatalf("the end of the page is at %v", at)
	}
	writtenElsewhere(t, a, tt, "长.md", strings.Replace(text, "一段。", "这一段改了。", 1))
	if y := a.doc.ed.Scroll.Y(); y != at {
		t.Errorf("scrolled from %v to %v", at, y)
	}
}

// The same in the source.
func TestTypingGoesOnInTheSourceAfterADialogOverAReload(t *testing.T) {
	a, tt := newTestApp(t)
	d := openSource(t, a, tt, "读书会.md", readingClub)
	before, _, _ := strings.Cut(readingClub, "这个月")
	at := utf8.RuneCountInString(before) + 3
	d.previewCaret, d.previewCaretPending = at, true
	d.sourceCaret, d.sourceSelStart, d.sourceSelEnd = at, at, at
	a.modelChanged()
	settle(tt)
	tt.Type("读")
	settle(tt)
	a.openPalette()
	settle(tt)
	writtenElsewhere(t, a, tt, "读书会.md", readingClubLater)
	tt.Key(0, ui.KeyEscape)
	settle(tt)
	tt.Type("XYZ")
	settle(tt)
	if got, want := mustRead(t, root(a), "读书会.md"), strings.Replace(readingClubLater, "这个月读", "这个月读XYZ", 1); got != want {
		t.Errorf("the file is\n%s\nwant\n%s", got, want)
	}
}

// The button that syncs leaves the caret in the document.
func TestTypingGoesOnAfterTheSyncButton(t *testing.T) {
	const line = "桌面端完成了两轮回归测试，剩下 12 个问题。周四前把安装包发给内测用户，收集启动速度和同步稳定性的反馈。"
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprint(changed), func(t *testing.T) {
			d := newCloudDemo(t)
			a := d.a
			a.open(gitDemoMinutes)
			a.openCloudPanel()
			settle(d.tt)
			caretBehind(t, a, line)
			settle(d.tt)
			want := strings.Replace(d.read(gitDemoMinutes), line, line+"接着写", 1)
			if changed {
				d.cloudGets(a.state.ActiveSpace(), gitDemoMinutes, "先看这里。\n\n"+d.read(gitDemoMinutes))
				want = "先看这里。\n\n" + want
			}
			d.tap("立即同步")
			settle(d.tt)
			d.tt.Type("接着写")
			settle(d.tt)
			if got := d.read(gitDemoMinutes); got != want {
				t.Errorf("the file is\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// A dialog has the keys while another place of the document changes. The
// document has them again once the dialog is closed.
func TestTypingGoesOnAfterADialogOverAReload(t *testing.T) {
	want := strings.Replace(readingClubLater, "这个月读", "这个月读XYZ", 1)
	for name, dialog := range map[string]func(a *App){
		"command bar": func(a *App) { a.openPalette() },
		"settings":    func(a *App) { a.settingsOpen = true; a.modelChanged() },
	} {
		t.Run(name, func(t *testing.T) {
			a, tt := newTestApp(t)
			writePage(t, a, "读书会.md", readingClub)
			a.open("读书会.md")
			settle(tt)
			caretBehind(t, a, "这个月")
			settle(tt)
			tt.Type("读")
			settle(tt)
			dialog(a)
			settle(tt)
			writtenElsewhere(t, a, tt, "读书会.md", readingClubLater)
			tt.Key(0, ui.KeyEscape)
			settle(tt)
			tt.Type("XYZ")
			settle(tt)
			if got := mustRead(t, root(a), "读书会.md"); got != want {
				t.Errorf("the file is\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestFollowPlaces(t *testing.T) {
	for _, tc := range []struct{ name, was, now string }{ // | is the place
		{"nothing changed", "一\n二|\n三", "一\n二|\n三"},
		{"a line before", "一\n二|\n三", "新\n一\n二|\n三"},
		{"lines on both sides", "一\n二|\n三", "一改\n二|\n三改"},
		{"more in the line", "一\n今天下雨|\n三", "一\n今天下雨|，不出门\n三"},
		{"more before it in the line", "今天|下雨", "听说今天|下雨"},
		{"other words around it", "今天下|雨了", "今天放晴|了"},
		{"the line and those beside it", "一一\n今天下雨|\n三三", "一二三\n四五六\n今天下雨|了\n七八九"},
		{"the line is gone", "一\n二|\n三", "一\n|三"},
		{"the last line is gone", "一\n二|", "一|"},
		{"all is gone", "一\n二|", "|"},
		{"all is new", "|", "|一\n二"},
		{"an emoji half alike", "😀|", "|😁"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := strings.Index(tc.was, "|")
			was, now := strings.Replace(tc.was, "|", "", 1), strings.Replace(tc.now, "|", "", 1)
			got := followPlaces(was, now, at)[0]
			if shown := now[:got] + "|" + now[got:]; shown != tc.now {
				t.Errorf("at %q, want %q", shown, tc.now)
			}
		})
	}
	r := rand.New(rand.NewPCG(1, 2))
	text := func() string {
		var b strings.Builder
		for range r.IntN(12) {
			b.WriteString([]string{"\n", "a", "字", "😀", "\n\n", "é"}[r.IntN(6)])
		}
		return b.String()
	}
	for range 20000 {
		was, now := text(), text()
		at := []int{}
		for i := range was + " " {
			at = append(at, i)
		}
		for i, b := range followPlaces(was, now, at...) {
			if b < 0 || b > len(now) || !utf8.ValidString(now[:b]) {
				t.Fatalf("%q at %d is at %d of %q", was, at[i], b, now)
			}
		}
	}
}
