package editor

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
)

const webTestURL = "https://example.org/docs?a=1&b=2#read"

func webSnapshot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ARCMD_LINK_SNAPSHOT")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestWebLinkSnapshot(t *testing.T) {
	e, tt := newTester("")
	var done func(LinkMetadata)
	var opened string
	calls := 0
	changeOptions(e, func(o *Options) {
		o.LoadLink = func(ctx context.Context, url string, card bool, m LinkMetadata, f func(LinkMetadata)) {
			if url != webTestURL {
				t.Fatal(url)
			}
			calls++
			done = f
		}
		o.OpenLink = func(u string) { opened = u }
	})
	focus(e, tt)
	tt.SetClipboard(webTestURL)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	webSnapshot(t, tt, "paste")
	if !tt.HasText("显示为") || tt.HasText("预览视图") || !tt.HasText("卡片视图") || calls != 0 {
		t.Fatalf("paste %q %+v", e.Text(), e.web.hover)
	}
	tt.Click("标题视图")
	if calls != 1 {
		t.Fatalf("load %d %+v", calls, e.web.hover)
	}
	meta := LinkMetadata{Title: "ArcMD · 编辑器使用指南", Summary: "如何用 Markdown 组织笔记、添加链接和引用文档。", Cover: "https://example.org/thumb"}
	done(meta)
	tt.Frame()
	if e.Text() != meta.Title {
		t.Fatal(e.Text())
	}
	b, _ := tt.Find("文档")
	r := e.rows[0]
	tt.MoveTo(ui.Point{X: b.X + r.x + 14, Y: b.Y + r.y + 10})
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	webSnapshot(t, tt, "title")
	if !tt.HasText("标题视图") || tt.HasText("打开链接") {
		t.Fatalf("hover %+v", e.web.hover)
	}
	tt.Click("复制链接地址")
	if tt.Clipboard() != webTestURL || !tt.HasText("已复制链接地址") {
		t.Fatal(tt.Clipboard(), e.web.hover)
	}
	tt.Click("切换链接视图")
	tt.Click("卡片视图")
	tt.Frame()
	if calls != 2 || e.rows[0].webCard == nil || !e.rows[0].webCard.loading {
		t.Fatalf("loading %d %+v %+v", calls, e.web.hover, e.web.pending)
	}
	done(meta)
	tt.Frame()
	tt.Advance(time.Second)
	if !isWebCard(e.Doc.Blocks[0]) || e.rows[0].webCard == nil {
		t.Fatal(ExportMarkdown(e.Doc))
	}
	r = e.rows[0]
	pt := ui.Point{X: b.X + r.rect.X + 100, Y: b.Y + r.rect.Y + 60}
	tt.MoveTo(pt)
	tt.Advance(420 * time.Millisecond)
	tt.Frame()
	webSnapshot(t, tt, "card")
	if !tt.HasText("卡片视图") {
		t.Fatal(e.web.hover)
	}
	tt.ClickAt(pt)
	if opened != webTestURL || e.linkOpen {
		t.Fatal("card click", opened, e.linkOpen)
	}
	opened = ""
	tt.Key(0, ui.KeyEnter)
	if opened != webTestURL {
		t.Fatal("card enter", opened, e.BlockSelection())
	}
	tt.Key(0, ui.KeyBackspace)
	if e.Text() != "" {
		t.Fatal("delete", e.Text())
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	if !isWebCard(e.Doc.Blocks[0]) {
		t.Fatal("undo", e.Text())
	}
}

func webTestTarget(t *testing.T, e *Editor, index int) webTarget {
	t.Helper()
	l := e.Doc.Leaves()[index]
	spans := linkSpansInLeaf(l)
	if len(spans) != 1 {
		t.Fatalf("missing link %q %+v", ExportMarkdown(e.Doc), l.Block.Runs)
	}
	return webTargetAt(l, spans[0])
}
func TestWebLinkViewRoundTrip(t *testing.T) {
	e, tt := newTester("**前😀**[标签](" + webTestURL + ")后")
	focus(e, tt)
	m := LinkMetadata{Title: "站点", Summary: "甲 & 乙 <文> \"摘录\""}
	e.applyWebLink(webTestTarget(t, e, 0), viewCard, m)
	tt.Frame()
	md := ExportMarkdown(e.Doc)
	if len(e.Doc.Blocks) != 3 || !isWebCard(e.Doc.Blocks[1]) || e.Doc.Blocks[1].Text() != "标签" {
		t.Fatal("split", md)
	}
	htmlDoc := ImportHTML(ExportHTML(e.Doc))
	if len(htmlDoc.Blocks) != 3 || !isWebCard(htmlDoc.Blocks[1]) {
		t.Fatalf("html round trip %q", ExportHTML(e.Doc))
	}
	restored := New(md)
	w := webTestTarget(t, restored, 1)
	if !w.display.Card || w.display.Summary != m.Summary || w.url != webTestURL || w.text != "标签" {
		t.Fatalf("restore %q %+v", md, w)
	}
	e.applyWebLink(webTestTarget(t, e, 1), viewURL, m)
	tt.Frame()
	if len(e.Doc.Blocks) != 1 || !e.Doc.Blocks[0].Runs[0].Style.Bold || e.Text() != "前😀"+webTestURL+"后" {
		t.Fatalf("join %q", ExportMarkdown(e.Doc))
	}
	restored = New(ExportMarkdown(e.Doc))
	w = webTestTarget(t, restored, 0)
	if w.display.Label != "标签" || w.url != webTestURL {
		t.Fatalf("restore label %q %+v", ExportMarkdown(e.Doc), w)
	}
	e.applyWebLink(webTestTarget(t, e, 0), viewTitle, m)
	if e.Text() != "前😀标签后" {
		t.Fatal(e.Text())
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	if e.Text() != "前😀"+webTestURL+"后" {
		t.Fatal("undo", e.Text())
	}
}
func TestWebLinkKeyAndStaleLoad(t *testing.T) {
	e, tt := newTester("")
	var done func(LinkMetadata)
	changeOptions(e, func(o *Options) {
		o.LoadLink = func(_ context.Context, _ string, _ bool, _ LinkMetadata, f func(LinkMetadata)) { done = f }
	})
	focus(e, tt)
	tt.SetClipboard(webTestURL)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	if done == nil {
		t.Fatal("no loader")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	done(LinkMetadata{Title: "late"})
	if e.Text() != "" {
		t.Fatal(e.Text())
	}
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Type("!")
	if e.Text() != webTestURL+"!" || tt.HasText("显示为") || e.Doc.Blocks[0].Runs[len(e.Doc.Blocks[0].Runs)-1].Style.Link != "" {
		t.Fatal(e.Text(), e.web.hover)
	}
	if e.Caret != document.Len(e.Text()) {
		t.Fatal(e.Caret)
	}

	// Pressing Enter immediately after pasting a URL dismisses the paste menu
	// and inserts a newline instead of swallowing the first Enter.
	e2, tt2 := newTester("")
	focus(e2, tt2)
	tt2.SetClipboard(webTestURL)
	tt2.Key(ui.Cmd, ui.KeyV)
	tt2.Frame()
	if !tt2.HasText("显示为") {
		t.Fatal("missing paste menu")
	}
	tt2.Key(0, ui.KeyEnter)
	tt2.Frame()
	if tt2.HasText("显示为") || len(e2.Doc.Blocks) != 2 || e2.Doc.Blocks[0].Text() != webTestURL || e2.Doc.Blocks[1].Text() != "" {
		t.Fatalf("paste+Enter should dismiss menu and split line: blocks=%d text=%q hover=%+v", len(e2.Doc.Blocks), e2.Text(), e2.web.hover)
	}
	e2.web.cache = map[string]LinkMetadata{webTestURL: {Title: "cached"}}
	e2.ClearImages()
	if len(e2.web.cache) != 0 {
		t.Fatal("ClearImages did not clear web link cache")
	}
}

func TestWebLinkLongPasteAndEscape(t *testing.T) {
	e, tt := newTester("")
	tt.Resize(470, 480)
	focus(e, tt)
	raw := "https://example.org/docs?value=" + strings.Repeat("a+b%20c&", 25) + "title=%E6%B5%8B%E8%AF%95#read"
	tt.SetClipboard(raw)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	menu, ok := tt.Find("显示为")
	surface, _ := tt.Find("文档")
	caret, _, _ := e.BoundsForRange(ui.TextInputRange{Start: e.Caret, End: e.Caret})
	if !ok || menu.Y < surface.Y+caret.Y || menu.X+menu.W > surface.X+surface.W {
		t.Fatal(menu, caret, surface)
	}
	tt.Key(0, ui.KeyEscape)
	if tt.HasText("显示为") || e.Doc.Blocks[0].Runs[0].Style.Link != raw {
		t.Fatal(e.Text())
	}
	tt.Type("继续")
	if !strings.HasSuffix(e.Text(), "继续") {
		t.Fatal(e.Text())
	}
}

func TestWebLinkStaleTargetAndDuplicate(t *testing.T) {
	e, tt := newTester("[" + webTestURL + "](" + webTestURL + ")\n\n[" + webTestURL + "](" + webTestURL + ")\n\nEnd")
	focus(e, tt)
	var done func(LinkMetadata)
	load := func(_ context.Context, _ string, _ bool, _ LinkMetadata, f func(LinkMetadata)) { done = f }
	w := webTestTarget(t, e, 1)
	e.switchWebLink(w, viewTitle, load)
	old := done
	e.switchWebLink(w, viewURL, load)
	old(LinkMetadata{Title: "late"})
	if e.Doc.Blocks[1].Text() != webTestURL {
		t.Fatal("cancel failed")
	}
	e.switchWebLink(w, viewTitle, load)
	e.SetSelection(e.Len(), e.Len())
	tt.Type("!")
	done(LinkMetadata{Title: "第二处"})
	if e.Doc.Blocks[0].Text() != webTestURL || e.Doc.Blocks[1].Text() != "第二处" || e.Doc.Blocks[2].Text() != "End!" || e.Caret != e.Len() {
		t.Fatal(e.Text(), e.Caret)
	}
	e.switchWebLink(webTestTarget(t, e, 1), viewCard, func(_ context.Context, _ string, _ bool, _ LinkMetadata, _ func(LinkMetadata)) {
		t.Fatal("cache missed")
	})
	if !isWebCard(e.Doc.Blocks[1]) {
		t.Fatal(e.Text())
	}
}

func TestWebLinkEditAndRestrictions(t *testing.T) {
	e, tt := newTester("[作者标题](" + webTestURL + ")")
	focus(e, tt)
	e.applyWebLink(webTestTarget(t, e, 0), viewCard, LinkMetadata{Summary: "old"})
	tt.Frame()
	b, _ := tt.Find("文档")
	r := e.rows[0].rect
	tt.MoveTo(ui.Point{X: b.X + r.X + 80, Y: b.Y + r.Y + 55})
	tt.Advance(400 * time.Millisecond)
	tt.Click("编辑链接")
	if !e.linkOpen || e.linkURL != webTestURL || e.linkText != "作者标题" {
		t.Fatal(e.linkOpen, e.linkURL, e.linkText)
	}
	e.linkURL = "https://example.com/new"
	e.applyLink(false)
	w := webTestTarget(t, e, 0)
	if w.url != e.linkURL || !w.display.Card || w.display.Summary != "" {
		t.Fatal(w)
	}
	e.ReadOnly = true
	e.switchWebLink(w, viewURL, nil)
	if !isWebCard(e.Doc.Blocks[0]) {
		t.Fatal("edited read-only card")
	}
	for _, prefix := range []string{"- ", "# "} {
		e := New(prefix + "[作者标题](" + webTestURL + ")")
		if canCard(e.Doc.Leaves()[0]) {
			t.Fatal(prefix)
		}
	}
}

func TestWebLinkEditedNeighbour(t *testing.T) {
	e, tt := newTester("A [文档](" + webTestURL + ") B")
	focus(e, tt)
	e.applyWebLink(webTestTarget(t, e, 0), viewCard, LinkMetadata{})
	e.SetSelection(e.Len(), e.Len())
	tt.Type("!")
	e.applyWebLink(webTestTarget(t, e, 1), viewTitle, LinkMetadata{})
	if len(e.Doc.Blocks) != 2 || e.Doc.Blocks[0].Text() != "A 文档" || e.Doc.Blocks[1].Text() != " B!" {
		t.Fatal(ExportMarkdown(e.Doc))
	}
}

func TestWebLinkUnavailableTitleAndUndo(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	tt.SetClipboard(webTestURL)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Click("标题视图")
	tt.Frame()
	if e.Text() != webTestURL || !tt.HasText("未获取到网页标题，可编辑链接文字") {
		t.Fatal(e.Text())
	}
	e.switchWebLink(webTestTarget(t, e, 0), viewCard, nil)
	if e.Text() != "example.org" {
		t.Fatal(e.Text())
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	if e.Text() != webTestURL {
		t.Fatal("undo view", e.Text())
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	if e.Text() != "" {
		t.Fatal("undo paste", e.Text())
	}
}

func TestWebLinkMixedLabel(t *testing.T) {
	e, tt := newTester("[**Arc**MD](" + webTestURL + ")")
	focus(e, tt)
	w := webTestTarget(t, e, 0)
	if !w.mixed || w.preservesMarks(viewURL) {
		t.Fatalf("%+v", w)
	}
	e.switchWebLink(w, viewCard, nil)
	if !isWebCard(e.Doc.Blocks[0]) {
		t.Fatal(ExportMarkdown(e.Doc))
	}
	restored := New(ExportMarkdown(e.Doc))
	w = webTestTarget(t, restored, 0)
	if !w.display.Card || !w.mixed {
		t.Fatal(ExportMarkdown(e.Doc))
	}
	e.switchWebLink(webTestTarget(t, e, 0), viewTitle, nil)
	runs := e.Doc.Blocks[0].Runs
	if len(runs) != 2 || !runs[0].Style.Bold || runs[1].Style.Bold {
		t.Fatal(runs)
	}
}

func TestWebLinkDomainCardDoesNotRetry(t *testing.T) {
	const raw = "https://github.com/Ciao1019/ArcMD"
	const card = `<a href="https://github.com/Ciao1019/ArcMD" data-arcmd-link-view="card">github.com</a>`
	e, tt := newTester(card)
	changeOptions(e, func(o *Options) {
		o.LoadLink = func(context.Context, string, bool, LinkMetadata, func(LinkMetadata)) {
			t.Fatal("unexpected request on existing card")
		}
	})
	focus(e, tt)
	b, _ := tt.Find("文档")
	r := e.rows[0]
	tt.MoveTo(ui.Point{X: b.X + r.rect.X + 100, Y: b.Y + r.rect.Y + 60})
	tt.Advance(420 * time.Millisecond)
	tt.Frame()
	tt.Click("切换链接视图")
	// Both the toolbar and the checked menu row show the current view.
	row, ok := tt.Find("标题视图")
	if !ok {
		t.Fatal("missing view menu")
	}
	tt.ClickAt(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2 + GlassMenuRowHeight + 2})
	tt.Advance(10 * time.Second)
	tt.Frame()
	if e.web.hover.menu || e.Text() != "github.com" || e.CanUndo() {
		t.Fatal("reselecting the current view changed the card", ExportMarkdown(e.Doc))
	}

	e.switchWebLink(webTestTarget(t, e, 0), viewTitle, func(_ context.Context, url string, asCard bool, _ LinkMetadata, cb func(LinkMetadata)) {
		if url != raw || asCard {
			t.Fatal(url, asCard)
		}
		cb(LinkMetadata{Title: "GitHub - ArcMD"})
	})
	if e.Text() != "GitHub - ArcMD" || isWebCard(e.Doc.Blocks[0]) {
		t.Fatal(e.Text())
	}
}

func TestWebLinkCompactCard(t *testing.T) {
	const raw = "https://www.example.org/path?x=1&b=2#part"
	e, tt := newTester("[" + raw + "](" + raw + ")\n\nNext")
	var opened string
	changeOptions(e, func(o *Options) { o.OpenLink = func(url string) { opened = url } })
	focus(e, tt)
	e.switchWebLink(webTestTarget(t, e, 0), viewCard, nil)
	tt.Frame()
	saved := ExportMarkdown(e.Doc)
	for _, z := range []float32{1, 1.5} {
		changeOptions(e, func(o *Options) { o.Zoom = z })
		tt.Frame()
		r, _, ok := e.BoundsForRange(ui.TextInputRange{})
		if !ok || r.H != 64*z || r.Y+r.H > e.rows[1].rect.Y {
			t.Fatal("compact card geometry", r, e.rows[1].rect)
		}
		card := e.rows[0].webCard
		if card == nil || !card.compact || card.title.text != "www.example.org" || card.url.text != raw || card.icon != nil {
			t.Fatal("missing fallback details", card)
		}
		if hit, _ := e.webAt(r.X+12, r.Y+r.H+1); hit.url != "" {
			t.Fatal("gap below card opened link")
		}
		if hit, box := e.webAt(r.X+12, r.Y+r.H-1); hit.url != raw || box != r {
			t.Fatal("link hit area", hit, box)
		}
	}
	if !webTestTarget(t, New(saved), 0).domainOnlyCard() {
		t.Fatal(saved)
	}
	b, _ := tt.Find("文档")
	r, _, _ := e.BoundsForRange(ui.TextInputRange{})
	tt.ClickAt(ui.Point{X: b.X + r.X + 18, Y: b.Y + r.Y + r.H/2})
	if opened != raw || e.linkOpen {
		t.Fatal(opened, e.linkOpen)
	}
}

func TestWebLinkToolbarAlignment(t *testing.T) {
	const repo = "https://github.com/Ciao1019/ArcMD"
	for _, tc := range []struct {
		name, prefix, label, url string
		width                    float32
	}{
		{"url", "", repo, repo, 820},
		{"title", "常用链接\n\n", "哔哩哔哩 (゜-゜)つロ 干杯~bilibili", "https://www.bilibili.com/", 820},
		{"inline", "更多信息请看 ", "项目主页", repo, 820},
		{"narrow", "", "项目主页", repo, 410},
		{"right", strings.Repeat("字", 24), "项目主页", repo, 680},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, tt := newTester(tc.prefix + "[" + tc.label + "](" + tc.url + ")")
			tt.Resize(tc.width, 250)
			tt.Frame()
			b, _ := tt.Find("文档")
			at := document.Len(e.Text()) - document.Len(tc.label)
			r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: at, End: at})
			if !ok {
				t.Fatal("missing link bounds")
			}
			tt.MoveTo(ui.Point{X: b.X + r.X + 5, Y: b.Y + r.Y + r.H/2})
			tt.Advance(450 * time.Millisecond)
			tt.Frame()
			webSnapshot(t, tt, "hover-"+tc.name)
			addr, ok := tt.Find(tc.url)
			mode, hasMode := tt.Find("切换链接视图")
			if !ok || !hasMode || mode.X+mode.W > b.X+b.W || addr.X < b.X+e.padding {
				t.Fatalf("toolbar outside text margin or pane: address=%v mode=%v pane=%v", addr, mode, b)
			}
			// The address button sits just inside the toolbar's left padding.
			if tc.name != "right" && (addr.X < b.X+r.X || addr.X > b.X+r.X+10) {
				t.Fatalf("toolbar offset from link: address=%v link=%v", addr, r)
			}
		})
	}
}
