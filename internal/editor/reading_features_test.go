package editor

import (
	"image"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func TestInlineMathUTF16EditingAndRoundTrip(t *testing.T) {
	source := `😀 before $\frac{x^2}{2}$ middle $y_1$ after`
	e, tt := newTester(source)
	r := e.rows[0]
	if len(r.layout.objects) != 2 {
		t.Fatalf("objects: %d, %q", len(r.layout.objects), e.Text())
	}
	for _, o := range r.layout.objects {
		if r.layout.model(o.index) != o.start || r.layout.model(o.index+1) != o.end {
			t.Fatal("UTF16 mapping")
		}
		if len(r.layout.SelectionRects(ui.TextInputRange{Start: o.start + 1, End: o.end - 1})) == 0 {
			t.Fatal("hidden-source selection missing")
		}
	}
	last := r.layout.Caret(document.Len(source))
	if last.X <= r.layout.objects[1].rect.X {
		t.Fatal("trailing text offset lost")
	}
	if strings.TrimSpace(ExportMarkdown(e.Doc)) != source {
		t.Fatal("TeX escaped on export", ExportMarkdown(e.Doc))
	}
	b, _ := tt.Find("文档")
	o := r.layout.objects[0]
	tt.ClickAt(ui.Point{X: b.X + r.x + o.rect.X + o.rect.W/2, Y: b.Y + r.y + o.rect.Y + o.rect.H/2})
	tt.Frame()
	if e.inlineEditing == "" || len(e.rows[0].layout.objects) != 2 || !e.rows[0].layout.objects[0].editing {
		t.Fatal("formula did not enter live inline editing")
	}
	e.SetSelection(e.Len(), e.Len())
	tt.Frame()
	if len(e.rows[0].layout.objects) != 2 {
		t.Fatal("formula did not restore")
	}
	for _, s := range []string{`price $5 and $6`, "`$x$`", `\$escaped\$`, "$$x$$", "$ x$", "$x $"} {
		x, _ := newTester(s)
		if len(x.rows[0].layout.objects) > 0 {
			t.Errorf("literal rendered: %s", s)
		}
	}
}

func TestInlineMathSourceDragSelection(t *testing.T) {
	const formula = `\frac{x^2}{2}`
	e, tt := newTester("😀 before $" + formula + "$ after.\n\nAnother paragraph.")
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	r := e.rows[0]
	o := r.layout.objects[0]
	bounds, _ := tt.Find("文档")
	tt.ClickAt(ui.Point{X: bounds.X + r.x + o.rect.X + o.rect.W/2, Y: bounds.Y + r.y + o.rect.Y + o.rect.H/2})
	if e.inlinePopLayout == nil {
		t.Fatal("source popover did not open")
	}
	start := e.inlinePopStart
	x, y := bounds.X+e.inlinePopSource.X, bounds.Y+e.inlinePopRect.Y+e.inlinePopRect.H/2
	point := func(i int) float32 { return x + e.inlinePopLayout.Caret(i).X }
	a, z := point(6), point(9)
	tt.Press(ui.Point{X: a, Y: y}, 0)
	tt.MoveTo(ui.Point{X: z, Y: y})
	tt.Release(ui.Point{X: z, Y: y})
	if got := e.Selection().Range; got.Start != start+6 || got.End != start+9 {
		t.Fatalf("wrong source selection: %+v", got)
	}
	tt.Key(ui.Cmd, ui.KeyC)
	if got := tt.Clipboard(); got != "x^2" {
		t.Fatalf("copied %q, want x^2", got)
	}

	// A reverse drag beyond the popover stays in the TeX rather than
	// selecting the paragraph behind it or including the opening dollar.
	tt.Press(ui.Point{X: z, Y: y}, 0)
	tt.MoveTo(ui.Point{X: x - 30, Y: y + 40})
	tt.Release(ui.Point{X: x - 30, Y: y + 40})
	if e.Anchor != start+9 || e.Caret != start || e.inlinePopLayout == nil {
		t.Fatalf("reverse drag left the TeX source: anchor %d, caret %d", e.Anchor, e.Caret)
	}

	tt.Advance(600 * time.Millisecond)
	tt.Press(ui.Point{X: point(len(formula)), Y: y}, ui.Shift)
	tt.Release(ui.Point{X: point(len(formula)), Y: y})
	if e.Anchor != start+9 || e.Caret != start+len(formula) {
		t.Fatalf("Shift-click did not extend the TeX selection: anchor %d, caret %d", e.Anchor, e.Caret)
	}

	tt.Advance(600 * time.Millisecond)
	tt.ClickCount(ui.Point{X: a, Y: y}, 2)
	if got := e.Selection().Range; got.Start != start || got.End != start+len(formula) {
		t.Fatalf("double-click should select the TeX token without delimiters: %+v", got)
	}
}

func TestInlineMathSourcePointerStaysInPopover(t *testing.T) {
	const formula = `\frac{x^2}{2}`
	for _, name := range []string{"right click", "drag to viewport edge"} {
		t.Run(name, func(t *testing.T) {
			e, tt := newTester("Before $" + formula + "$ after.\n\n" + strings.Repeat("Another paragraph for scrolling.\n\n", 35))
			tt.SetPreferences(ui.Preferences{ReduceMotion: true})
			r := e.rows[0]
			o := r.layout.objects[0]
			bounds, _ := tt.Find("文档")
			tt.ClickAt(ui.Point{X: bounds.X + r.x + o.rect.X + o.rect.W/2, Y: bounds.Y + r.y + o.rect.Y + o.rect.H/2})
			if e.inlinePopLayout == nil {
				t.Fatal("source popover did not open")
			}
			x := bounds.X + e.inlinePopSource.X
			y := bounds.Y + e.inlinePopRect.Y + e.inlinePopRect.H/2
			point := func(i int) float32 { return x + e.inlinePopLayout.Caret(i).X }
			if name == "right click" {
				anchor, caret := e.Anchor, e.Caret
				tt.RightClickAt(ui.Point{X: point(6), Y: y})
				if e.inlinePopLayout == nil || e.Anchor != anchor || e.Caret != caret {
					t.Fatalf("right-click moved the selection from %d:%d to %d:%d or closed the popover", anchor, caret, e.Anchor, e.Caret)
				}
				if !e.ctxMenuOpen {
					t.Fatal("right-click did not open the context menu")
				}
				tt.Key(0, ui.KeyEscape)
				tt.Frame()
				if e.ctxMenuOpen || e.inlinePopLayout == nil || e.Anchor != anchor || e.Caret != caret {
					t.Fatalf("dismissing the context menu did not return to the same source position: menu=%v, popover=%v, focus=%v, selection=%d:%d", e.ctxMenuOpen, e.inlinePopLayout != nil, e.focused, e.Anchor, e.Caret)
				}
				return
			}
			if e.Scroll.Y() >= e.Scroll.MaxY() {
				t.Fatal("document needs room to scroll down")
			}
			initialY, start := e.Scroll.Y(), e.inlinePopStart
			a, z := point(6), point(9)
			edge := bounds.Y + e.viewport - 5
			tt.Press(ui.Point{X: a, Y: y}, 0)
			tt.MoveTo(ui.Point{X: z, Y: edge})
			for range 10 {
				tt.Advance(20 * time.Millisecond)
				tt.Frame()
			}
			tt.Release(ui.Point{X: z, Y: edge})
			if e.Scroll.Y() != initialY {
				t.Errorf("dragging TeX source scrolled the document: %g → %g", initialY, e.Scroll.Y())
			}
			if e.inlinePopLayout == nil || e.Anchor != start+6 || e.Caret != start+9 {
				t.Errorf("drag at the viewport edge lost the source selection: %d:%d", e.Anchor, e.Caret)
			}
		})
	}
}

func TestInlineMathDigitStartAndAdjacentLiteralDollarRoundTrip(t *testing.T) {
	// Issue #91: digit-starting inline formulas ($1$, $0$, $1 \le i \le n$)
	// followed by $a_i$, plus adjacent escaped/code '$' and spaced \(...\)/$$...$$.
	cases := []struct {
		name      string
		src       string
		wantCount int
		wantNoEsc bool
	}{
		{
			name:      "digit-range-then-ai",
			src:       `设 $1 \le i \le n$，则 $a_i$ 满足条件。`,
			wantCount: 2,
			wantNoEsc: true,
		},
		{
			name:      "digit-only-and-ai",
			src:       `取 $0$、$1$ 与 $a_i$`,
			wantCount: 3,
			wantNoEsc: true,
		},
		{
			name:      "digit-coeff",
			src:       `系数 $2a_i + 1$ 为正`,
			wantCount: 1,
			wantNoEsc: true,
		},
		{
			name:      "escaped-dollar-before-ai",
			src:       `花费 \$5，$a_i$ 成立`,
			wantCount: 1,
		},
		{
			name:      "code-dollar-before-ai",
			src:       "符号 `$`，$a_i$ 成立",
			wantCount: 1,
		},
		{
			name:      "code-backslash-before-ai",
			src:       "符号 `\\`$a_i$ 成立",
			wantCount: 1,
		},
		{
			name:      "unclosed-dollar-prev-line-soft",
			src:       "unclosed $foo\nnext line $a_i$",
			wantCount: 1,
		},
		{
			name:      "unclosed-dollar-prev-line-hard",
			src:       "unclosed $foo  \nnext line $a_i$",
			wantCount: 1,
		},
		{
			name:      "spaced-paren-and-inline-double-dollar",
			src:       `前缀 \( a_i \) 与 $$ b_j $$ 后缀`,
			wantCount: 2,
		},
		{
			name:      "heading-digit-and-ai",
			src:       `## $1 \le i \le n$ 与 $a_i$`,
			wantCount: 2,
			wantNoEsc: true,
		},
		{
			name:      "digit-math-and-local-image-with-spaces",
			src:       "See $1$ and ![a](assets/a b.png)\nthen $a_i$.",
			wantCount: 3, // Two formulas and one image.
			wantNoEsc: true,
		},
	}

	countObjects := func(ed *Editor) int {
		total := 0
		for _, r := range ed.rows {
			if r.layout != nil {
				total += len(r.layout.objects)
			}
		}
		return total
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, _ := newTester(tc.src)
			if got := countObjects(e); got != tc.wantCount {
				t.Fatalf("initial render objects = %d, want %d; runs=%+v", got, tc.wantCount, e.Doc.Blocks[0].Runs)
			}
			// Edit end of paragraph to force re-serialization (not raw ImportSource reuse),
			// then re-import and verify formulas still render without corrupting into $a_i\$.
			e.SetSelection(e.Len(), e.Len())
			e.ReplaceText(nil, "!")
			exported := ExportMarkdown(e.Doc)
			if strings.Contains(exported, `$a_i\$`) || strings.Contains(exported, `a_i\$`) {
				t.Fatalf("exported Markdown corrupted closing dollar into \\$: %q", exported)
			}
			if tc.wantNoEsc && strings.Contains(exported, `\$`) {
				t.Fatalf("unexpected escaped dollar in exported Markdown: %q", exported)
			}
			reopened, _ := newTester(exported)
			if got := countObjects(reopened); got != tc.wantCount {
				t.Fatalf("reopened render objects = %d, want %d; exported=%q runs=%+v", got, tc.wantCount, exported, reopened.Doc.Blocks[0].Runs)
			}
		})
	}

	// Link URL containing '$' must stay untouched while math in link/prose still works.
	linkSrc := `见 [链接](https://example.com/$a$/$b$) 与 $1 \le i \le n$ 和 $a_i$`
	e, _ := newTester(linkSrc)
	if got := len(e.rows[0].layout.objects); got != 2 {
		t.Fatalf("link case objects = %d, want 2; runs=%+v", got, e.Doc.Blocks[0].Runs)
	}
	foundLink := false
	for _, r := range e.Doc.Blocks[0].Runs {
		if r.Style.Link == "https://example.com/$a$/$b$" {
			foundLink = true
			break
		}
	}
	if !foundLink {
		t.Fatalf("link destination corrupted: %+v", e.Doc.Blocks[0].Runs)
	}

	// GFM table cells with digit-starting math and $a_i$.
	tableSrc := "| 序号 | 公式 |\n| --- | --- |\n| $1$ | $1 \\le i \\le n$，$a_i$ |\n"
	te, _ := newTester(tableSrc)
	row := te.Doc.Blocks[0].Children[1]
	c0 := row.Children[0]
	c1 := row.Children[1]
	if got := len(inlineTokensInBlock(c0, c0.Text())); got != 1 {
		t.Fatalf("table cell 0 tokens = %d, want 1; runs=%+v", got, c0.Runs)
	}
	if got := len(inlineTokensInBlock(c1, c1.Text())); got != 2 {
		t.Fatalf("table cell 1 tokens = %d, want 2; runs=%+v", got, c1.Runs)
	}
}

func TestClipboardMarkdownHTMLAndLiteralPaste(t *testing.T) {
	for _, source := range []string{"# Title", "- one\n- two", "| a | b |\n|---|---|\n| 1 | 2 |", "```go\nx := 1\n```"} {
		e, tt := newTester("")
		focus(e, tt)
		tt.SetClipboard(source)
		tt.Key(ui.Cmd, ui.KeyV)
		if e.Doc.Blocks[0].Kind == "paragraph" {
			t.Fatal("flattened Markdown", source)
		}
		e.SetSelection(0, e.Len())
		tt.Key(ui.Cmd, ui.KeyC)
		data, err := tt.ClipboardData().Read(transfer.HTML)
		if err != nil || !strings.Contains(string(data), "<!--StartFragment-->") {
			t.Fatal("no HTML", err)
		}
		tt.Key(ui.Cmd, ui.KeyZ)
		if e.Text() != "" {
			t.Fatal("paste not one undo")
		}
	}
	d := ImportHTML(`<p>H<sub>2</sub>O and x<sup>2</sup> <a href="https://example.com/?x=1&amp;y=2">link</a></p>`)
	round := ImportMarkdown(ExportMarkdown(d))
	if !reflect.DeepEqual(d.Blocks[0].Runs, round.Blocks[0].Runs) {
		t.Fatal("scripts roundtrip", ExportMarkdown(d), round.Blocks[0].Runs)
	}
	html := ExportHTML(d)
	if !strings.Contains(html, "<sub>2</sub>") || !strings.Contains(html, "&amp;y=2") {
		t.Fatal(html)
	}
	e, tt := newTester("```\ncode\n```")
	focus(e, tt)
	e.SetSelection(4, 4)
	tt.SetClipboard("# literal")
	tt.Key(ui.Cmd, ui.KeyV)
	if e.Text() != "code# literal" || e.Doc.Blocks[0].Kind != "code" {
		t.Fatal("literal paste")
	}
}

func TestBracketPairingSelectionIMEAndUndo(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	tt.Type("（")
	if e.Text() != "（）" || e.Caret != 1 {
		t.Fatal(e.Text(), e.Caret)
	}
	tt.Key(0, ui.KeyBackspace)
	if e.Text() != "" {
		t.Fatal("paired deletion")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	if e.Text() != "（）" {
		t.Fatal("paired undo")
	}
	e.SetSelection(0, e.Len())
	tt.Type("你好😀")
	e.SetSelection(0, e.Len())
	tt.Type("「")
	if e.Text() != "「你好😀」" || e.Selection().Range.End != 5 {
		t.Fatal("wrap", e.Text(), e.Selection())
	}
	e.SetSelection(0, e.Len())
	tt.Type("")
	tt.Compose("（", 1)
	if e.Text() != "" {
		t.Fatal("preedit saved")
	}
	tt.Type("（")
	if e.Text() != "（）" || e.Caret != 1 {
		t.Fatal("IME pair", e.Text(), e.Caret)
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	if e.Text() != "" {
		t.Fatal("IME pair undo")
	}
	tt.Type("(")
	tt.Type("x")
	tt.Type(")")
	if e.Text() != "(x)" || e.Caret != 3 {
		t.Fatal("closer duplicated", e.Text(), e.Caret)
	}
	e.SetSelection(0, e.Len())
	tt.Type("don't")
	if e.Text() != "don't" {
		t.Fatal("apostrophe paired")
	}
}

func TestFootnoteClickReturnAndScripts(t *testing.T) {
	e, tt := newTester("Text[^proof] and x<sup>2</sup>.\n\n[^proof]: A note with **bold** text.")
	if len(e.Doc.Blocks) != 2 || e.Doc.Blocks[1].Kind != "footnote" || len(e.rows[0].layout.objects) != 2 {
		t.Fatal("footnote import", e.Doc.Blocks)
	}
	r := e.rows[0]
	o := r.layout.objects[0]
	b, _ := tt.Find("文档")
	tt.ClickAt(ui.Point{X: b.X + r.x + o.rect.X + 2, Y: b.Y + r.y + o.rect.Y + 2})
	if e.LeafAt(e.Caret).Block.Kind != "footnote" {
		t.Fatal("click did not jump")
	}
	if !e.ReturnFootnote() || e.Caret != 4 {
		t.Fatal("return lost originating reference", e.Caret)
	}
	md := ExportMarkdown(e.Doc)
	round := ImportMarkdown(md)
	if round.Blocks[1].NoteLabel != "proof" || round.Blocks[0].Text() != e.Doc.Blocks[0].Text() {
		t.Fatal("footnote round trip", md)
	}
	e.SetSelection(1, 1)
	e.InsertFootnote()
	tt.Frame()
	if e.LeafAt(e.Caret).Block.Kind != "footnote" || !e.ReturnFootnote() || e.Caret != 1 {
		t.Fatal("new footnote has no return target")
	}
}

func TestReadOnlyBlocksAllInputsAndReadingReflow(t *testing.T) {
	e, tt := newTester("Read **this** $x^2$.")
	focus(e, tt)
	e.SetSelection(0, 4)
	before := e.Doc.Clone()
	e.SetReadOnly(true)
	tt.Type("overwrite")
	tt.Compose("候选", 2)
	tt.Key(0, ui.KeyBackspace)
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.SetClipboard("# change")
	tt.Key(ui.Cmd, ui.KeyV)
	e.SetScript("sup")
	e.InsertFootnote()
	if !reflect.DeepEqual(e.Doc, before) || e.composition != nil {
		t.Fatal("reading lock failed")
	}
	tt.Key(ui.Cmd, ui.KeyC)
	if tt.Clipboard() != "Read" {
		t.Fatal("lock blocked copy", tt.Clipboard())
	}
	e.SetReadOnly(false)
	tt.Type("Write")
	if !strings.HasPrefix(e.Text(), "Write") {
		t.Fatal("unlock")
	}
	x, _ := newTester(strings.Repeat("content ", 80))
	old := x.rows[0].rect.H
	x.layout(Options{Width: 900, Theme: ui.LightTheme(), FontSize: 24, LineHeight: 2})
	if x.rows[0].rect.H <= old {
		t.Fatal("reading settings did not reflow")
	}
}

func TestLinkPopoverDecodePastedURLs(t *testing.T) {
	const address = "https://example.org/%E4%B8%AD%E6%96%87%2F?q=%E6%97%A5"
	const decoded = "https://example.org/中文%2F?q=日"
	for _, tc := range []struct {
		name    string
		enabled bool
		text    string
		want    string
	}{
		{"disabled", false, "", address},
		{"empty label", true, "", decoded},
		{"URL as label", true, address, decoded},
		{"custom label", true, "阅读原文", "阅读原文"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, tt := newTester("")
			focus(e, tt)
			changeOptions(e, func(o *Options) { o.DecodePastedURLs = tc.enabled })
			e.OpenLinkPopover()
			tt.Frame()
			tt.SetClipboard(address)
			tt.Key(ui.Cmd, ui.KeyV)
			if e.linkURL != address {
				t.Fatalf("pasted address = %q", e.linkURL)
			}
			field, ok := tt.AccessNamed("链接文字")
			if !ok || field.Value != "" || (field.Placeholder == decoded) != tc.enabled {
				t.Fatalf("unexpected label preview: %+v", field)
			}
			if tc.text != "" {
				if err := tt.Click("链接文字"); err != nil {
					t.Fatal(err)
				}
				tt.Type(tc.text)
			}
			if err := tt.Click("应用链接"); err != nil {
				t.Fatal(err)
			}
			if e.Text() != tc.want || e.linkAt(1) != address {
				t.Fatalf("applied link = %q -> %q", e.Text(), e.linkAt(1))
			}
			e.SetSelection(1, 1)
			e.EditLink()
			if e.linkText != tc.want || e.linkURL != address {
				t.Fatalf("reopened link = %q -> %q", e.linkText, e.linkURL)
			}
		})
	}
}

func TestLinkPopoverEditsWholeStyledLink(t *testing.T) {
	e, tt := newTester("Visit [**our** site](https://example.com) today.")
	focus(e, tt)
	e.SetSelection(8, 8)
	e.EditLink()
	tt.Frame()
	if e.linkText != "our site" || !tt.HasText("编辑链接") {
		t.Fatal("link range", e.linkText)
	}
	e.linkText = "新链接"
	e.linkURL = "https://example.org"
	tt.Frame()
	if err := tt.Click("应用链接"); err != nil {
		t.Fatal(err)
	}
	if e.Text() != "Visit 新链接 today." || e.linkAt(7) != "https://example.org" {
		t.Fatal("link not applied", e.Text())
	}
	e.Undo()
	if e.Text() != "Visit our site today." {
		t.Fatal("link undo")
	}
	e.EditLink()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if e.linkOpen {
		t.Fatal("escape")
	}
}

func TestWikiHoverDelayAndDismissal(t *testing.T) {
	e := New("Read [[Target]] here.")
	calls := 0
	tt := ui.NewTester(func() {
		c := ui.Current()
		View(e, Options{Width: 800, Theme: c.Theme(), PreviewWiki: func(name string) WikiPreview { calls++; return WikiPreview{Title: name, Text: "Preview content"} }})
	}, 800, 600)
	tt.Frame()
	r, _, _ := e.BoundsForRange(ui.TextInputRange{Start: 9, End: 9})
	b, _ := tt.Find("文档")
	tt.MoveTo(ui.Point{X: b.X + r.X, Y: b.Y + r.Y + 8})
	tt.Frame()
	if calls != 0 {
		t.Fatal("loaded before hover delay")
	}
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if calls != 1 || !tt.HasText("Preview content") {
		t.Fatal("no preview", calls)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if e.wikiHover.open {
		t.Fatal("preview not dismissed")
	}
}

func TestImageResizeAndContinuousZoom(t *testing.T) {
	bitmap := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 800, 400)))
	e, tt := imageTester("![picture](photo.png)\n\nAfter", 900, ImageResource{Bitmap: bitmap}, nil, nil)
	r, ok := tt.Find("调整图片宽度")
	if !ok {
		t.Fatal("no image handle")
	}
	before := e.Doc.Clone()
	tt.Press(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, 0)
	tt.MoveTo(ui.Point{X: r.X + 70, Y: r.Y + r.H/2})
	tt.Frame()
	tt.Release(ui.Point{X: r.X + 70, Y: r.Y + r.H/2})
	tt.Frame()
	if e.Doc.Blocks[0].ImageWidth <= 0 || e.Doc.Blocks[0].ImageWidth >= 800 {
		t.Fatal("resize", e.Doc.Blocks[0].ImageWidth)
	}
	e.Undo()
	if !reflect.DeepEqual(before, e.Doc) {
		t.Fatal("resize undo")
	}
	tt.Frame()
	tt.Click("查看图片：photo.png")
	tt.Key(0, ui.KeyEnter)
	tt.Click("放大图片")
	if e.imageViewer.zoom <= 1 {
		t.Fatal("zoom button", e.imageViewer.zoom)
	}
	canvas, ok := tt.Find("图片预览画布：滚轮缩放，拖动平移")
	if !ok {
		t.Fatal("canvas")
	}
	old := e.imageViewer.zoom
	tt.Scroll(ui.Point{X: canvas.X + 80, Y: canvas.Y + 80}, 0, -100)
	if e.imageViewer.zoom <= old {
		t.Fatal("continuous wheel zoom")
	}
	tt.Press(ui.Point{X: canvas.X + 100, Y: canvas.Y + 100}, 0)
	tt.MoveTo(ui.Point{X: canvas.X + 150, Y: canvas.Y + 120})
	tt.Frame()
	tt.Release(ui.Point{X: canvas.X + 150, Y: canvas.Y + 120})
	if e.imageViewer.pan.X == 0 {
		t.Fatal("pan")
	}
}

func TestScriptsHaveDistinctBaselinesAndPrintableText(t *testing.T) {
	e, _ := newTester("H<sub>2</sub>O x<sup>2</sup> 😀")
	r := e.rows[0]
	objects := r.layout.objects
	if len(objects) != 2 || !objects[0].script || !objects[1].script {
		t.Fatal("script layout")
	}
	sub := objects[0].rect.Y + objects[0].label.Lines()[0].Baseline
	sup := objects[1].rect.Y + objects[1].label.Lines()[0].Baseline
	base := r.layout.Lines()[0].Baseline
	if sub <= base || sup >= base {
		t.Fatal("script baselines", sub, base, sup)
	}
	e.Paginate(Options{Width: 600, Theme: ui.LightTheme()}, 900)
	var text strings.Builder
	for _, cluster := range e.PageText(0, 900) {
		text.WriteString(cluster.Text)
	}
	if text.String() != "H2O x2 😀" {
		t.Fatal("script PDF text", text.String())
	}
}

func TestClickingAfterLinkPlacesCaretWithoutOpeningPopover(t *testing.T) {
	url := "https://github.com/Ciao1019/ArcMD/issues/20"
	e := New("- [" + url + "](" + url + ")")
	var opened string
	tt := ui.NewTester(func() {
		c := ui.Current()
		View(e, Options{Width: 820, Theme: c.Theme(), OpenLink: func(u string) { opened = u }})
	}, 820, 600)
	tt.Frame()

	b, ok := tt.Find("文档")
	if !ok {
		t.Fatal("missing editor surface")
	}
	r := e.rows[0]
	rects := r.layout.SelectionRects(ui.TextInputRange{Start: 0, End: r.leaf.End - r.leaf.Start})
	if len(rects) == 0 {
		t.Fatal("missing link selection rects")
	}
	linkRect := rects[0]
	cy := b.Y + r.y + linkRect.Y + linkRect.H/2
	afterX := b.X + r.x + linkRect.X + linkRect.W + 48
	midX := b.X + r.x + linkRect.X + linkRect.W/2

	// Clicking in blank space to the right of the link places caret at end without opening popover.
	tt.ClickAt(ui.Point{X: afterX, Y: cy})
	tt.Frame()
	if e.linkOpen || tt.HasText("编辑链接") {
		t.Fatal("clicking after link unexpectedly opened link popover")
	}
	if e.Caret != r.leaf.End || e.Anchor != r.leaf.End {
		t.Fatalf("expected caret at line end %d, got (%d, %d)", r.leaf.End, e.Anchor, e.Caret)
	}
	tt.Type(" 已修复")
	tt.Frame()
	if e.Text() != url+" 已修复" || e.Doc.Blocks[0].Runs[len(e.Doc.Blocks[0].Runs)-1].Style.Link != "" {
		t.Fatalf("typing after link failed or extended link: %+v", e.Doc.Blocks[0].Runs)
	}

	// Cmd-clicking in blank space to the right of the link does not trigger OpenLink.
	tt.Press(ui.Point{X: afterX + 60, Y: cy}, ui.Cmd)
	tt.Release(ui.Point{X: afterX + 60, Y: cy})
	tt.Frame()
	if opened != "" {
		t.Fatalf("Cmd-clicking blank space after link opened %q", opened)
	}

	// Dragging across the link selects text without opening the popover.
	tt.Press(ui.Point{X: midX - 30, Y: cy}, 0)
	tt.MoveTo(ui.Point{X: midX + 30, Y: cy})
	tt.Frame()
	tt.Release(ui.Point{X: midX + 30, Y: cy})
	tt.Frame()
	if opened != "" || e.linkOpen || e.Anchor == e.Caret {
		t.Fatalf("dragging across link should select text without popover: linkOpen=%v sel=(%d,%d)", e.linkOpen, e.Anchor, e.Caret)
	}

	// Both a plain click and a Cmd-click follow the web address.
	tt.Press(ui.Point{X: midX, Y: cy}, ui.Cmd)
	tt.Release(ui.Point{X: midX, Y: cy})
	tt.Frame()
	if opened != url {
		t.Fatalf("Cmd-clicking link glyphs got %q, want %q", opened, url)
	}
	opened = ""
	tt.Advance(time.Second)
	tt.ClickAt(ui.Point{X: midX, Y: cy})
	tt.Frame()
	if e.linkOpen || opened != url {
		t.Fatalf("plain click opened %q, editor open=%v", opened, e.linkOpen)
	}
}

func TestLinkPopoverPencilEditsWithoutOpening(t *testing.T) {
	url := "https://github.com/Ciao1019/ArcMD/issues/20"
	e := New("- [" + url + "](" + url + ")")
	var opened string
	tt := ui.NewTester(func() {
		c := ui.Current()
		View(e, Options{Width: 820, Theme: c.Theme(), OpenLink: func(u string) { opened = u }})
	}, 820, 600)
	tt.Frame()

	b, ok := tt.Find("文档")
	if !ok {
		t.Fatal("missing editor surface")
	}
	r := e.rows[0]
	rects := r.layout.SelectionRects(ui.TextInputRange{Start: 0, End: r.leaf.End - r.leaf.Start})
	if len(rects) == 0 {
		t.Fatal("missing link selection rects")
	}
	linkRect := rects[0]
	x := b.X + r.x + linkRect.X + linkRect.W/2
	y := b.Y + r.y + linkRect.Y + linkRect.H/2
	tt.MoveTo(ui.Point{X: x, Y: y})
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("编辑链接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !e.linkOpen || !tt.HasText("编辑链接") || opened != "" {
		t.Fatal("the pencil should edit without navigating")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if opened != "" || e.linkOpen || e.CanUndo() {
		t.Fatal("dismissing the editor should leave the link intact")
	}
	tt.ClickAt(ui.Point{X: x, Y: y})
	tt.Frame()
	if opened != url || e.linkOpen {
		t.Fatal("clicking the original link should navigate", opened)
	}
}

func TestReadOnlyDirectLinksAndCustomNotice(t *testing.T) {
	e := New("[Jump](guide/setup.md)")
	e.ReadOnly = true
	var opened string
	tt := ui.NewTester(func() {
		c := ui.Current()
		View(e, Options{
			Width:          820,
			Theme:          c.Theme(),
			DirectLinks:    true,
			ReadOnlyNotice: "MDZip archive is read-only",
			OpenLink:       func(u string) { opened = u },
		})
	}, 820, 600)
	tt.Frame()

	b, ok := tt.Find("文档")
	if !ok {
		t.Fatal("missing editor surface")
	}
	r := e.rows[0]
	rects := r.layout.SelectionRects(ui.TextInputRange{Start: 0, End: r.leaf.End - r.leaf.Start})
	if len(rects) == 0 {
		t.Fatal("missing link rect")
	}
	cx := b.X + r.x + rects[0].X + rects[0].W/2
	cy := b.Y + r.y + rects[0].Y + rects[0].H/2
	tt.ClickAt(ui.Point{X: cx, Y: cy})
	tt.Frame()
	if opened != "guide/setup.md" {
		t.Fatalf("single click with DirectLinks=true opened %q, want guide/setup.md", opened)
	}
	if e.readOnlyNotice != "MDZip archive is read-only" {
		t.Fatalf("readOnlyNotice = %q", e.readOnlyNotice)
	}
}

func TestOverlayBlocksEditorHover(t *testing.T) {
	e := New("# Heading\n\nFirst paragraph\n\nSecond paragraph")
	overlayOpen := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		c := ui.Current()
		View(e, Options{Width: 800, Theme: c.Theme()})
		ui.Show(overlayOpen.Get, func() {
			ui.Overlay(func() {
				ui.Box().OnPointerMove(func(float32, float32) {}).Key("test-overlay").Style(style.Position(style.Absolute), style.Left(500), style.Top(0), style.Background(style.Palette.Surface)).Style(style.Width(260), style.Height(400)).
					Children(func() {
						ui.Text("Overlay Menu")
					})
			})
		})
	}, 800, 600)
	tt.Frame()

	b, ok := tt.Find("文档")
	if !ok {
		t.Fatal("missing editor surface")
	}
	targetLeaf := e.Doc.Leaves()[2]
	r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: targetLeaf.Start, End: targetLeaf.Start})
	if !ok {
		t.Fatal("missing bounds for target paragraph")
	}
	px := b.X + 560
	py := b.Y + r.Y + r.H/2

	// Unoccluded hover over the paragraph updates pointerInside and hoverID.
	tt.MoveTo(ui.Point{X: px, Y: py})
	tt.Frame()
	if !e.pointerInside || e.hoverID != targetLeaf.Owner {
		t.Fatalf("expected hover on %q, got inside=%v hoverID=%q", targetLeaf.Owner, e.pointerInside, e.hoverID)
	}

	// Opening an overlay covering the pointer at the same Y blocks editor hover.
	overlayOpen.Set(true)
	tt.Frame()
	tt.MoveTo(ui.Point{X: px + 4, Y: py})
	tt.Frame()
	if e.pointerInside || e.hoverID != "" {
		t.Fatalf("overlay failed to block editor hover: inside=%v hoverID=%q", e.pointerInside, e.hoverID)
	}

	// Moving onto the sibling "添加图标" header button keeps pointerInside true
	// and does not flicker/unmount the button.
	overlayOpen.Set(false)
	tt.Frame()
	tt.MoveTo(ui.Point{X: b.X + e.padding + 10, Y: b.Y + 16})
	tt.Frame()
	addIcon, ok := tt.Find("添加图标")
	if !ok {
		t.Fatal("expected 添加图标 button when pointer is near top of page")
	}
	tt.MoveTo(ui.Point{X: addIcon.X + addIcon.W/2, Y: addIcon.Y + addIcon.H/2})
	tt.Frame()
	if !e.pointerInside {
		t.Fatal("pointerInside became false when hovering sibling header button")
	}
	if _, ok := tt.Find("添加图标"); !ok {
		t.Fatal("添加图标 button unmounted while hovered")
	}
}

// A local attachment link offers "在文件夹中显示" in its popover, and web
// links do not.
func TestLinkPopoverRevealsAttachment(t *testing.T) {
	url := "assets/archive.zip"
	e := New("- [" + url + "](" + url + ")")
	var revealed string
	tt := ui.NewTester(func() {
		c := ui.Current()
		View(e, Options{
			Width:         820,
			Theme:         c.Theme(),
			CanRevealLink: func(u string) bool { return u == url },
			RevealLink:    func(u string) { revealed = u },
		})
	}, 820, 600)
	tt.Frame()
	openFirstLinkPopover(t, e, tt)
	if !tt.HasText("在文件夹中显示") {
		t.Fatalf("attachment link popover has no reveal: %q", tt.Texts())
	}
	openRect, _ := tt.Find("打开链接")
	revealRect, _ := tt.Find("在文件夹中显示")
	applyRect, _ := tt.Find("应用链接")
	titleRect, _ := tt.Find("编辑链接")
	if revealRect.Y != openRect.Y || revealRect.X <= openRect.X || applyRect.X <= revealRect.X {
		t.Fatalf("reveal not on the same row: open=%v reveal=%v apply=%v", openRect, revealRect, applyRect)
	}
	if right := titleRect.X - 12 + 430; applyRect.X+applyRect.W > right {
		t.Fatalf("button row overflows popover: apply right %.1f > %.1f", applyRect.X+applyRect.W, right)
	}
	if err := tt.Click("在文件夹中显示"); err != nil {
		t.Fatalf("click 在文件夹中显示: %v", err)
	}
	tt.Frame()
	if revealed != url {
		t.Fatalf("revealed %q, want %q", revealed, url)
	}
}

func TestLinkPopoverHidesRevealForWebLink(t *testing.T) {
	url := "https://example.com/x"
	e := New("- [" + url + "](" + url + ")")
	tt := ui.NewTester(func() {
		c := ui.Current()
		View(e, Options{
			Width:         820,
			Theme:         c.Theme(),
			CanRevealLink: func(string) bool { return false },
			RevealLink:    func(string) {},
		})
	}, 820, 600)
	tt.Frame()
	e.SetSelection(1, 1)
	e.EditLink()
	tt.Frame()
	if !e.linkOpen || !tt.HasText("编辑链接") {
		t.Fatal("missing web link editor")
	}
	if tt.HasText("在文件夹中显示") {
		t.Fatalf("web link popover shows reveal: %q", tt.Texts())
	}
}

func openFirstLinkPopover(t *testing.T, e *Editor, tt *ui.Tester) {
	t.Helper()
	b, ok := tt.Find("文档")
	if !ok {
		t.Fatal("missing editor surface")
	}
	r := e.rows[0]
	rects := r.layout.SelectionRects(ui.TextInputRange{Start: 0, End: r.leaf.End - r.leaf.Start})
	if len(rects) == 0 {
		t.Fatal("missing link selection rects")
	}
	linkRect := rects[0]
	tt.ClickAt(ui.Point{X: b.X + r.x + linkRect.X + linkRect.W/2, Y: b.Y + r.y + linkRect.Y + linkRect.H/2})
	tt.Frame()
	if !e.linkOpen || !tt.HasText("编辑链接") {
		t.Fatal("clicking the link did not open the link popover")
	}
}
