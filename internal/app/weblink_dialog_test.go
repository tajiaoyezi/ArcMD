package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	docmodel "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/egoist/mygo/ui"
)

func TestWebLinkDialog(t *testing.T) {
	a, tt := newTestApp(t)
	const raw = "https://www.douyin.com/jingxuan"
	writePage(t, a, "Web.md", `<a href="`+raw+`" data-arcmd-link-view="card">www.douyin.com</a>`)
	a.open("Web.md")
	tt.Resize(940, 510)
	settle(tt)
	ed := a.doc.ed
	before := editor.ExportMarkdown(ed.Doc)
	version := ed.Version()
	find := func(name string) ui.Rect {
		t.Helper()
		box, ok := tt.Find(name)
		if !ok {
			t.Fatalf("missing %q", name)
		}
		return box
	}
	show := func() {
		t.Helper()
		b := find("文档")
		r, _, _ := ed.BoundsForRange(ui.TextInputRange{})
		tt.MoveTo(ui.Point{X: b.X + r.X + 60, Y: b.Y + r.Y + r.H/2})
		tt.Advance(450 * time.Millisecond)
		tt.Frame()
		if err := tt.Click("编辑链接"); err != nil {
			t.Fatal(err)
		}
		settle(tt)
		if !ed.HasFullscreenModal() || !tt.HasText("确定") || tt.HasText("打开链接") || tt.HasText("移除链接") {
			t.Fatal("missing web link dialog")
		}
	}
	unchanged := func() {
		t.Helper()
		settle(tt)
		if ed.HasFullscreenModal() || tt.HasText("确定") || ed.CanUndo() || ed.Version() != version || editor.ExportMarkdown(ed.Doc) != before {
			t.Fatal("dismissal changed the note or left the dialog open", ed.HasFullscreenModal(), ed.Version(), version)
		}
	}
	check := func(name string, w float32) {
		t.Helper()
		text, addr, ok := find("链接文字"), find("链接地址"), find("确定")
		if text.X != addr.X || text.Y+text.H >= addr.Y || addr.W < 80 || ok.X <= addr.X+addr.W || ok.X+ok.W > w-20 || ok.Y+ok.H/2 != addr.Y+addr.H/2 {
			t.Fatal(name, text, addr, ok)
		}
		if dir := os.Getenv("ARCMD_SNAPSHOT"); dir != "" {
			savePNG(t, filepath.Join(dir, "link-dialog-"+name+".png"), tt)
		}
	}
	show()
	check("light", 940)
	if err := tt.Click("确定"); err != nil {
		t.Fatal(err)
	}
	unchanged()
	tt.SetDark(true)
	settle(tt)
	show()
	check("dark", 940)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("javascript:alert(1)")
	settle(tt)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !ed.HasFullscreenModal() || !tt.HasText("请输入有效的链接地址") {
		t.Fatal("invalid URL accepted")
	}
	tt.Key(0, ui.KeyEscape)
	unchanged()
	show()
	tt.Type("-uncommitted")
	tt.ClickAt(ui.Point{X: 180, Y: 130})
	unchanged()

	show()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("https://example.org/")
	addr := find("链接地址")
	tt.ClickAt(ui.Point{X: addr.X + 10, Y: addr.Y - 5})
	tt.Frame()
	if !ed.HasFullscreenModal() || !tt.Focused("链接地址") {
		t.Fatal("gap closed the dialog or took focus")
	}
	tt.Resize(340, 340)
	settle(tt)
	check("narrow", 340)
	if !tt.Focused("链接地址") {
		t.Fatal("resize took focus")
	}
	tt.Resize(940, 510)
	settle(tt)
	tt.Type("page")
	text := find("链接文字")
	tt.ClickAt(ui.Point{X: text.X + 20, Y: text.Y + text.H/2})
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("新标题")
	if err := tt.Click("确定"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	run := ed.Doc.Blocks[0].Runs[0]
	if ed.HasFullscreenModal() || run.Text != "新标题" || run.Style.Link != "https://example.org/page" || !run.Style.Web.Display().Card {
		t.Fatal("wrong edit", editor.ExportMarkdown(ed.Doc))
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	settle(tt)
	if editor.ExportMarkdown(ed.Doc) != before {
		t.Fatal("undo", editor.ExportMarkdown(ed.Doc))
	}

	// Verify English labels ("Text" / "URL") stay on one line and align cleanly.
	prevLang := i18n.Language()
	t.Cleanup(func() { i18n.SetLanguage(prevLang) })
	i18n.SetLanguage("en")
	a.modelChanged()
	settle(tt)
	ed.SetSelection(1, 1)
	ed.EditLink()
	settle(tt)
	textLbl, addrLbl := find("Text"), find("URL")
	textIn, addrIn := find("Link text"), find("Link address")
	if textLbl.H > 22 || addrLbl.H > 22 || textLbl.X+textLbl.W > textIn.X || addrLbl.X+addrLbl.W > addrIn.X {
		t.Fatalf("English dialog labels wrapped or overlapped: text=%v->%v url=%v->%v", textLbl, textIn, addrLbl, addrIn)
	}
	if dir := os.Getenv("ARCMD_SNAPSHOT"); dir != "" {
		savePNG(t, filepath.Join(dir, "link-dialog-en.png"), tt)
	}
	tt.Key(0, ui.KeyEscape)
	settle(tt)
}

func TestWebLinkDialogDecodePastedURLs(t *testing.T) {
	const raw = "https://example.org/%E4%B8%AD%E6%96%87%2F"
	const decoded = "https://example.org/中文%2F"
	for _, tc := range []struct {
		name    string
		enabled bool
		want    string
	}{
		{"enabled", true, decoded},
		{"disabled", false, raw},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := newTestApp(t)
			a.prefs.DecodePastedURLs = tc.enabled
			writePage(t, a, "Web.md", "[Example](https://example.org/)")
			a.open("Web.md")
			settle(tt)
			ed := a.doc.ed
			ed.SetSelection(1, 1)
			ed.OpenLinkPopover()
			settle(tt)
			if err := tt.Click("链接文字"); err != nil {
				t.Fatal(err)
			}
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Key(0, ui.KeyBackspace)
			if err := tt.Click("链接地址"); err != nil {
				t.Fatal(err)
			}
			tt.Key(ui.Cmd, ui.KeyA)
			tt.SetClipboard(raw)
			tt.Key(ui.Cmd, ui.KeyV)
			settle(tt)
			field, ok := tt.AccessNamed("链接文字")
			if !ok || field.Value != "" || (field.Placeholder == decoded) != tc.enabled {
				t.Fatalf("unexpected label preview: %+v", field)
			}
			tt.Key(0, ui.KeyEnter)
			settle(tt)
			if ed.Text() != tc.want || ed.Doc.Blocks[0].Runs[0].Style.Link != raw {
				t.Fatalf("wrong label or destination: %s", editor.ExportMarkdown(ed.Doc))
			}
		})
	}
}

// Editing from the hover toolbar must not leave a formatting selection.
func TestWebLinkDialogCaret(t *testing.T) {
	const dest = "https://www.bilibili.com/"
	const original = "哔哩哔哩 (゜-゜)つロ 干杯~bilibili"
	const edited = original + "22133 🎬"
	a, tt := newTestApp(t)
	writePage(t, a, "Title.md", "前文 ["+original+"]("+dest+") 后文")
	a.open("Title.md")
	tt.Resize(940, 440)
	tt.SetDark(true)
	settle(tt)
	ed := a.doc.ed
	ed.SetSelection(1, 1)
	ed.Focus()
	settle(tt)
	open := func() {
		t.Helper()
		surface, _ := tt.Find("文档")
		r, _, ok := ed.BoundsForRange(ui.TextInputRange{Start: 5, End: 5})
		if !ok {
			t.Fatal("link not visible")
		}
		tt.MoveTo(ui.Point{X: surface.X + r.X + 2, Y: surface.Y + r.Y + r.H/2})
		tt.Advance(450 * time.Millisecond)
		tt.Frame()
		if err := tt.Click("编辑链接"); err != nil {
			t.Fatal(err)
		}
		settle(tt)
	}
	check := func(pos int) {
		t.Helper()
		if ed.Anchor != pos || ed.Caret != pos || ed.HasFullscreenModal() || !ed.Focused() {
			t.Fatalf("expected a caret at %d, got selection %d..%d, focused=%t", pos, ed.Anchor, ed.Caret, ed.Focused())
		}
	}
	open()
	field, _ := tt.Find("链接文字")
	tt.ClickAt(ui.Point{X: field.X + 15, Y: field.Y + 10})
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(edited)
	if err := tt.Click("确定"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if dir := os.Getenv("ARCMD_SNAPSHOT"); dir != "" {
		savePNG(t, filepath.Join(dir, "link-caret.png"), tt)
	}
	end := docmodel.Len("前文 " + edited)
	check(end)
	tt.Type("!")
	settle(tt)
	if ed.Text() != "前文 "+edited+"! 后文" || ed.Doc.Blocks[0].Runs[1].Text != edited || ed.Doc.Blocks[0].Runs[1].Style.Link != dest {
		t.Fatal("typing replaced or extended the link", editor.ExportMarkdown(ed.Doc))
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	settle(tt)
	tt.Key(ui.Cmd, ui.KeyZ)
	settle(tt)
	check(1)
	if ed.Text() != "前文 "+original+" 后文" {
		t.Fatal("undo failed", ed.Text())
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	settle(tt)
	check(end)
	tt.Key(ui.Cmd, ui.KeyZ)
	settle(tt)
	check(1)
	open()
	tt.Key(0, ui.KeyEscape)
	settle(tt)
	check(1)
	open()
	tt.Key(0, ui.KeyEnter)
	settle(tt)
	check(1)
	if ed.CanUndo() {
		t.Fatal("unchanged submit created an undo entry")
	}

	// A URL-only change should preserve a caret outside the link.
	ed.SetSelection(ed.Len(), ed.Len())
	settle(tt)
	open()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("https://example.org/new")
	if err := tt.Click("确定"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	check(ed.Len())
	run := ed.Doc.Blocks[0].Runs[1]
	if run.Text != original || run.Style.Link != "https://example.org/new" {
		t.Fatal("URL-only edit", editor.ExportMarkdown(ed.Doc))
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	settle(tt)
	check(ed.Len())
	if ed.Doc.Blocks[0].Runs[1].Style.Link != dest {
		t.Fatal("URL-only undo", editor.ExportMarkdown(ed.Doc))
	}
}
