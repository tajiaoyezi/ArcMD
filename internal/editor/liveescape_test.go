package editor

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
)

func TestLiveMarkdownEscape(t *testing.T) {
	for _, tc := range []struct{ typed, visible string }{
		{`\*示例\*`, `*示例*`},
		{`\*示例*`, `*示例*`},
		{`\*\*粗体\*\*`, `**粗体**`},
		{`\_文字\_`, `_文字_`},
		{`\==文字==`, `==文字==`},
		{`\~~文字~~`, `~~文字~~`},
		{`\# 标题`, `# 标题`},
		{`\## 标题`, `## 标题`},
		{`\* 项目`, `* 项目`},
		{`\- 项目`, `- 项目`},
		{`\+ 项目`, `+ 项目`},
		{`1\. 项目`, `1. 项目`},
		{`\> 引用`, `> 引用`},
		{`\-- \...`, `-- ...`},
		{`\$x\$`, `$x$`},
		{`😀 \*x\*`, `😀 *x*`},
		{`\\`, `\`},
		{`\\\\`, `\\`},
		{`\\\*`, `\*`},
		{"\\`", "`"},
		{`\|`, `|`},
		{`\^`, `^`},
		{"😀 \\`a\\` \\| \\^ \\*", "😀 `a` | ^ *"},
	} {
		t.Run(tc.typed, func(t *testing.T) {
			for _, noPair := range []bool{false, true} {
				e, tt := newTester("")
				focus(e, tt)
				changeOptions(e, func(o *Options) { o.NoAutoPair = noPair })
				typeKeys(tt, tc.typed)
				doc := e.Committed()
				md := ExportMarkdown(doc)
				for _, d := range []*document.Document{doc, ImportMarkdown(md)} {
					b := d.Blocks[0]
					if len(d.Blocks) != 1 || b.Kind != "paragraph" || b.Text() != tc.visible || len(inlineTokensInBlock(b, b.Text())) != 0 {
						t.Fatalf("NoAutoPair=%v: typed %q, md %q, got %s %q, want %q", noPair, tc.typed, md, b.Kind, b.Text(), tc.visible)
					}
					for _, r := range b.Runs {
						if r.Style != (document.Style{NoMath: r.Style.NoMath}) {
							t.Fatalf("escaped text acquired formatting: %+v", r)
						}
					}
				}
			}
		})
	}
}

func TestLiveEscapeRollbackAndUndo(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	typeKeys(tt, `😀\*`)
	check := func(want string) {
		t.Helper()
		if e.Text() != want || e.Caret != document.Len(want) || e.Anchor != e.Caret {
			t.Fatalf("got %q at %d, want %q at end", e.Text(), e.Caret, want)
		}
	}
	check("😀*")
	tt.Key(0, ui.KeyBackspace)
	check(`😀\*`)
	tt.Key(ui.Cmd, ui.KeyZ)
	check("😀*")
	tt.Key(ui.Cmd, ui.KeyZ)
	check(`😀\`)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	check("😀*")
	typeKeys(tt, "word*")
	check("😀*word*")

	e, tt = newTester("")
	focus(e, tt)
	typeKeys(tt, `\#`)
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	typeKeys(tt, " text")
	check("# text")
	if e.Doc.Blocks[0].Kind != "paragraph" {
		t.Fatal("redone escape became a heading")
	}
}

func TestLiveEscapeOnlyTintsPendingInput(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	typeKeys(tt, `😀\`)
	check := func(want int) {
		t.Helper()
		tt.Frame()
		if hint := e.cache[e.Doc.Blocks[0].ID].key.escapeHint; hint != want {
			t.Fatalf("hint at %d, want %d with caret at %d in %q", hint, want, e.Caret, e.Text())
		}
	}
	check(3)
	tt.Key(0, ui.KeyLeft)
	check(0)
	tt.Key(0, ui.KeyRight)
	check(3)
	tt.Type("d")
	check(0)
	checkBackslashExport(t, e.Committed(), "😀\\d\n")
}

func TestLiveEscapeProtectedContexts(t *testing.T) {
	for _, src := range []string{
		`C:\Users\Alice\.config\_notes`, `\\server\share`, `\d+\w`, `\alpha`,
		`\(a\_b\)`, `\[a\_b\]`, `$a\_b$`, `$\frac{a\_b}{c}$`,
		`https://example.com/a\*b`, `https://example.com/\|\^`,
		`C:\work\^notes\file`, `路径 \\服务器\共享\^notes`, `\\?\C:\work`,
		`$a\|b\^c\\d$`, `\(x\|y\^z\)`, `\[x\|y\^z\]`,
	} {
		t.Run(src, func(t *testing.T) {
			e, tt := newTester("")
			focus(e, tt)
			changeOptions(e, func(o *Options) { o.NoAutoPair = true })
			typeKeys(tt, src)
			if got := e.Text(); got != src {
				t.Fatalf("typed %q, got %q", src, got)
			}
		})
	}
	e, tt := newTester("")
	focus(e, tt)
	typeKeys(tt, "`a\\*b`")
	r := e.Doc.Blocks[0].Runs[0]
	if !r.Style.Code || r.Text != `a\*b` {
		t.Fatalf("literal inline code changed: %+v", r)
	}
}

func TestLiveEscapeNextFormatting(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	typeKeys(tt, `\*literal\* and *italic* and **bold** and $a\_b$`)
	md := strings.TrimSpace(ExportMarkdown(e.Committed()))
	if want := `\*literal\* and *italic* and **bold** and $a\_b$`; md != want {
		t.Fatalf("got %q, want %q", md, want)
	}
	if !sameDocumentSemantics(e.Committed(), ImportMarkdown(md)) {
		t.Fatalf("text or marks changed after reopening %q", md)
	}
}

func TestLiveEscapeWithIMEAndNativeRanges(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	tt.Type("\\")
	tt.Compose("xing", 4)
	if e.Text() != "\\" || !e.Composing() {
		t.Fatalf("preedit leaked into saved text %q", e.Text())
	}
	rng, _ := e.MarkedRange()
	e.ReplaceText(&rng, "*")
	if e.Text() != "*" || e.Composing() {
		t.Fatalf("escape commit got %q, composing=%v", e.Text(), e.Composing())
	}
	tt.Compose("zi", 2)
	tt.Type("字")
	tt.Type("*")
	if e.Text() != "*字*" || e.CurrentStyle().Italic {
		t.Fatalf("escaped opener compiled after IME: %+v", e.Doc.Blocks[0].Runs)
	}

	e, tt = newTester("")
	focus(e, tt)
	tt.Type("\\")
	e.ReplaceText(&ui.TextInputRange{Start: 0, End: 1}, "*")
	tt.Type("word")
	tt.Type("*")
	if e.Text() != "word" || !e.Doc.Blocks[0].Runs[0].Style.Italic {
		t.Fatalf("arbitrary replacement was treated as an escape: %+v", e.Doc.Blocks[0].Runs)
	}
}

func TestLiveEscapeInsideFormatting(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	typeKeys(tt, "*a\\*b*")
	if e.Text() != "a*b" || !e.Doc.Blocks[0].Runs[0].Style.Italic {
		t.Fatalf("escaped star blocked outer emphasis: %+v", e.Doc.Blocks[0].Runs)
	}

	e, tt = newTester("")
	focus(e, tt)
	typeKeys(tt, `\***bold**`)
	if runs := e.Doc.Blocks[0].Runs; len(runs) != 2 || runs[0].Text != "*" || runs[0].Style.Bold || runs[1].Text != "bold" || !runs[1].Style.Bold {
		t.Fatalf("escaped star blocked adjacent bold: %+v", runs)
	}
	checkBackslashExport(t, e.Committed(), "\\***bold**\n")
}

func TestLiveEscapeMathRendering(t *testing.T) {
	for _, src := range []string{`Cost $5 and $x\_1$`, `价格 $5　$x\_1$`} {
		e, tt := newTester("")
		focus(e, tt)
		changeOptions(e, func(o *Options) { o.NoAutoPair = true })
		typeKeys(tt, src)
		md := ExportMarkdown(e.Committed())
		for _, d := range []*document.Document{e.Committed(), ImportMarkdown(md)} {
			b := d.Blocks[0]
			tokens := inlineTokensInBlock(b, b.Text())
			if b.Text() != src || len(tokens) != 1 || tokens[0].source != `x\_1` {
				t.Fatalf("price changed subsequent TeX: %q, tokens %+v, md %q", b.Text(), tokens, md)
			}
		}
	}
	for _, noPair := range []bool{false, true} {
		e, tt := newTester("")
		focus(e, tt)
		changeOptions(e, func(o *Options) { o.NoAutoPair = noPair })
		typeKeys(tt, "\\$5 and $x\\_1$ and \\*")
		if e.Text() != "$5 and $x\\_1$ and *" {
			t.Fatalf("formula source changed: %q", e.Text())
		}
		if objects := e.rows[0].layout.objects; len(objects) != 1 || objects[0].box == nil {
			t.Fatalf("expected exactly one rendered formula, got %+v", objects)
		}
		checkBackslashExport(t, e.Committed(), "\\$5 and $x\\_1$ and \\*\n")

		e, tt = newTester("")
		focus(e, tt)
		changeOptions(e, func(o *Options) { o.NoAutoPair = noPair })
		typeKeys(tt, "$$x\\_1")
		if noPair {
			typeKeys(tt, "$$")
			if e.Text() != "$$x\\_1$$" {
				t.Fatalf("unpaired display fence changed: %q", e.Text())
			}
			tt.Key(0, ui.KeyEnter)
		} else {
			tt.Key(0, ui.KeyTab)
		}
		if b := e.Doc.Blocks[0]; b.Kind != "math" || b.Text() != "x\\_1" || e.rows[0].math == nil {
			t.Fatalf("invalid display formula: %s %q", b.Kind, b.Text())
		}
	}
}

func TestLiveEscapeSnapshot(t *testing.T) {
	dir := os.Getenv("ARCMD_SNAPSHOT")
	if dir == "" {
		t.Skip("set ARCMD_SNAPSHOT to save escape previews")
	}
	e, tt := newTester("# Markdown 转义\n\n正文与 *斜体*、**粗体** 和 $x^2+y^2$。\n\n输入示例  ")
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	focus(e, tt)
	e.SetSelection(e.Len(), e.Len())
	for _, tc := range []struct{ name, keys string }{
		{"pending", "  \\\\  \\`  \\|  \\^  \\"}, {"complete", `*示例\*`}, {"revisit", ""},
	} {
		typeKeys(tt, tc.keys)
		if tc.name == "revisit" {
			tt.Key(0, ui.KeyLeft)
		}
		tt.Frame()
		f, err := os.Create(filepath.Join(dir, "escape-"+tc.name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(f, tt.Image())
		if closeErr := f.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestLiveEscapeRetry(t *testing.T) {
	for _, ch := range []string{"#", "*", "$", "\\", "`", "|", "^"} {
		for _, sep := range []string{" ", "\n"} {
			name := "space"
			if sep == "\n" {
				name = "enter"
			}
			t.Run(ch+"/"+name, func(t *testing.T) {
				e, tt := newTester("")
				focus(e, tt)
				src := "\\" + ch
				typeKeys(tt, src)
				tt.Key(0, ui.KeyBackspace)
				if e.Text() != src {
					t.Fatalf("Backspace restored %q, want %q", e.Text(), src)
				}
				if sep == " " {
					tt.Type(" ")
				} else {
					tt.Key(0, ui.KeyEnter)
				}
				want := ch + sep
				if e.Text() != want || e.Caret != 2 || e.Anchor != e.Caret || e.Doc.Blocks[0].Kind != "paragraph" {
					t.Fatalf("retry got %q at %d, want %q in prose", e.Text(), e.Caret, want)
				}
				if ch == "$" && !e.Doc.Blocks[0].Runs[0].Style.NoMath {
					t.Fatal("retry lost literal dollar")
				}
				tt.Key(ui.Cmd, ui.KeyZ)
				if e.Text() != src || e.Caret != 2 {
					t.Fatalf("undo retry got %q at %d", e.Text(), e.Caret)
				}
				tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
				if e.Text() != want {
					t.Fatalf("redo retry got %q", e.Text())
				}
			})
		}
	}
}

func TestLiveEscapeRetryOnlyImmediatelyAfterRollback(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	tt.Type(`\*`)
	tt.Type(" ")
	typeKeys(tt, `😀\#`)
	tt.Key(0, ui.KeyBackspace)
	tt.Key(0, ui.KeyLeft)
	tt.Key(0, ui.KeyRight)
	tt.Type(" ")
	if e.Text() != `\* 😀\# ` {
		t.Fatalf("unrelated text reinterpreted: %q", e.Text())
	}
}

func TestLiveEscapeTableAndFence(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	typeKeys(tt, `| a\|b | c |`)
	tt.Key(0, ui.KeyEnter)
	b := e.Doc.Blocks[0]
	if b.Kind != "table" || len(b.Children[0].Children) != 2 || b.Children[0].Children[0].Text() != "a|b" {
		t.Fatalf("escaped pipe split the header: %+v", b)
	}
	e, tt = newTester("")
	focus(e, tt)
	typeKeys(tt, `| a\\| b |`)
	tt.Key(0, ui.KeyEnter)
	b = e.Doc.Blocks[0]
	if b.Kind != "table" || len(b.Children[0].Children) != 2 || b.Children[0].Children[0].Text() != `a\` {
		t.Fatalf("literal slash swallowed a column delimiter: %+v", b)
	}
	for _, src := range []string{"\\| a | b |", "\\`\\`\\`go"} {
		e, tt := newTester("")
		focus(e, tt)
		typeKeys(tt, src)
		tt.Key(0, ui.KeyEnter)
		if e.Doc.Blocks[0].Kind != "paragraph" || e.Doc.Blocks[0].Text() != strings.ReplaceAll(src, "\\", "") {
			t.Fatalf("escaped prefix became %s %q", e.Doc.Blocks[0].Kind, e.Text())
		}
	}
}

func TestLiveEscapeRetryInProse(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	typeKeys(tt, "说明😀\\`")
	tt.Key(0, ui.KeyBackspace)
	tt.Type(" ")
	typeKeys(tt, "\\| \\^ `code` \\$5 and $x$")
	if got := e.Text(); got != "说明😀` | ^ code $5 and $x$" {
		t.Fatalf("typing after retry: %q", got)
	}
	checkBackslashExport(t, e.Committed(), "说明😀\\` | ^ `code` \\$5 and $x$\n")
}

func TestLiveEscapeBackslashEndsPendingHint(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	typeKeys(tt, `\\`)
	if e.showingEscape() || e.escapeHint(e.Doc.Blocks[0]) != 0 {
		t.Fatal("consumed slash is still pending")
	}
	checkBackslashExport(t, e.Committed(), "\\\\\n")
	tt.Type("*")
	if e.Text() != `\*` {
		t.Fatalf("consumed slash escaped the next character: %q", e.Text())
	}
}

func TestLiveEscapeRetryInCell(t *testing.T) {
	e, tt := newTester("| A | B |\n| --- | --- |\n| a | b |")
	focus(e, tt)
	table := e.Doc.Blocks[0]
	first := table.Children[0].Children[0]
	e.Engine.FocusBlock(first.ID)
	e.SetSelection(e.Caret+1, e.Caret+1)
	typeKeys(tt, `\|`)
	tt.Key(0, ui.KeyBackspace)
	tt.Key(0, ui.KeyEnter)
	if first.Text() != "A|" || e.LeafAt(e.Caret).Block.ID != table.Children[1].Children[0].ID {
		t.Fatalf("cell retry got %q, caret %d", first.Text(), e.Caret)
	}
}
