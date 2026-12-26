package editor

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
)

func TestQuotedListLayoutAndRoundTrip(t *testing.T) {
	const md = "> 测试方案\n> 有两种选择：\n> 1. 修改软件\n> 2. 保持原样\n\n## 上线检查\n"
	e, tt := newTester(md)
	tt.Frame()
	if len(e.Doc.Blocks) != 2 || e.Doc.Blocks[0].Kind != "blockquote" {
		t.Fatalf("expected one quote followed by a heading, got %d blocks starting with %q", len(e.Doc.Blocks), e.Doc.Blocks[0].Kind)
	}
	quote := e.Doc.Blocks[0]
	if len(quote.Children) != 3 || quote.Children[1].Kind != "numbered" || quote.Children[2].Kind != "numbered" {
		t.Fatalf("expected two editable list items after the introduction: %+v", quote.Children)
	}
	bar := e.decorations[e.decorationIDs[quote.ID]]
	last := e.rows[e.rowIDs[quote.Children[2].ID]]
	heading := e.rows[e.rowIDs[e.Doc.Blocks[1].ID]]
	if bar.kind != "quote" || bar.rect.X >= last.x || bar.rect.Y+bar.rect.H < last.y+last.layout.Caret(0).H ||
		bar.rect.Y+bar.rect.H > heading.rect.Y || last.number != 2 {
		t.Fatalf("quote bar %+v, item at (%v, %v) numbered %d, heading at %v", bar.rect, last.x, last.y, last.number, heading.rect.Y)
	}
	m := BuildMarkdownSourceMap(md)
	sourceOff := utf8.RuneCountInString(md[:strings.Index(md, "原样")])
	anchor, _, _ := m.AnchorAtRuneOffset(e.Doc, sourceOff)
	if anchor.BlockID != quote.ID || anchor.LeafID != last.leaf.Block.ID || anchor.UTF16Off != 2 || m.SourceOffset(e.Doc, anchor) != sourceOff {
		t.Fatalf("second quoted item mapped to %+v", anchor)
	}
	e.Engine.Replace(last.leaf.Start, last.leaf.End, "保留原文")
	for _, source := range []string{md, ""} {
		e.Doc.ImportSource = source
		out := ExportMarkdown(e.Doc)
		if !strings.Contains(out, "> 1. 修改软件\n> 2. 保留原文\n\n## 上线检查") || !sameBlockSliceSemantics(ImportMarkdown(out).Blocks, e.Doc.Blocks) {
			t.Fatalf("edited quote did not round-trip:\n%s", out)
		}
	}
	encoded, err := e.Doc.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if doc, err := document.Decode(encoded); err != nil || !sameBlockSliceSemantics(doc.Blocks, e.Doc.Blocks) {
		t.Fatalf("native quote round-trip: %v", err)
	}
	html := ExportHTML(e.Doc)
	if !strings.Contains(html, "<ol><li>修改软件</li><li>保留原文</li></ol></blockquote>") {
		t.Fatalf("HTML list escaped the quote: %s", html)
	}
	pasted := ImportHTML(html)
	if len(pasted.Blocks) != 2 || pasted.Blocks[0].Kind != "blockquote" || pasted.Blocks[0].Children[len(pasted.Blocks[0].Children)-1].Text() != "保留原文" {
		t.Fatalf("lost quoted list on HTML paste: %s", ExportMarkdown(pasted))
	}
}

func TestQuotedListNumberingAndNesting(t *testing.T) {
	const md = "1. Before\n\n> 3. Three\n>    - [x] Checked\n> 4. Four\n\n1. After"
	e, _ := newTester(md)
	if len(e.Doc.Blocks) != 3 || e.Doc.Blocks[1].Kind != "blockquote" {
		t.Fatal("expected one quote between two ordinary list items")
	}
	quote := e.Doc.Blocks[1]
	num := func(b *document.Block) int { return e.rows[e.rowIDs[b.ID]].number }
	if len(quote.Children) != 3 || num(quote.Children[0]) != 3 || num(quote.Children[2]) != 4 || num(e.Doc.Blocks[2]) != 1 {
		t.Fatal("numbering crossed a quote boundary")
	}
	task := quote.Children[1]
	if task.Kind != "task" || !task.Checked || task.Indent != 1 {
		t.Fatalf("nested task = %+v", task)
	}
	e.Engine.ToggleTask(task.ID)
	e.Doc.ImportSource = ""
	out := ExportMarkdown(e.Doc)
	if !sameBlockSliceSemantics(ImportMarkdown(out).Blocks, e.Doc.Blocks) {
		t.Fatalf("nested task did not round-trip:\n%s", out)
	}
	for _, outer := range []string{
		"1. Parent\n\n   > 3. Inside\n   > 4. More\n\n2. Next",
		"1. > 3. Inside\n   > 4. More\n\n2. Next",
		"> > 3. Inside\n> > 4. More\n\nAfter",
	} {
		doc := ImportMarkdown(outer)
		doc.ImportSource = ""
		out := ExportMarkdown(doc)
		if !sameBlockSliceSemantics(ImportMarkdown(out).Blocks, doc.Blocks) {
			t.Errorf("changed nesting after saving %q:\n%s", outer, out)
		}
	}
}

func TestQuotedListExitAndUndo(t *testing.T) {
	e, tt := newTester("> - One")
	focus(e, tt)
	e.Engine.SetSelection(e.Len(), e.Len())
	tt.Key(0, ui.KeyEnter) // Continue the list.
	tt.Key(0, ui.KeyEnter) // Leave the empty item.
	tt.Key(0, ui.KeyEnter) // Leave the quote.
	if len(e.Doc.Blocks) != 2 || len(e.Doc.Blocks[0].Children) != 1 || e.Engine.LeafAt(e.Caret).Owner != e.Doc.Blocks[1].ID {
		t.Fatal("Enter on the last empty line did not leave the quote")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	if len(e.Doc.Blocks) != 1 || len(e.Doc.Blocks[0].Children) != 2 {
		t.Fatal("undo did not restore the empty line inside the quote")
	}
}

// HTML in a quote or a list goes without their markers and indentation, which
// each write would have added once more.
func TestHTMLInAQuoteKeepsItsLines(t *testing.T) {
	for _, tc := range []struct{ source, html string }{
		{"> said\n> \n> <div>\n> inside\n> </div>\n", "<div>\ninside\n</div>"},
		{"> said\n> \n> <!-- one\n>   two -->\n", "<!-- one\n  two -->"},
		{"> > said\n> > \n> > <div>\n> > inside\n> > </div>\n", "<div>\ninside\n</div>"},
		{"> [!NOTE]\n> said\n>\n> <div>\n> inside\n> </div>\n", "<div>\ninside\n</div>"},
		{"- said\n\n  <div>\n    inside\n  </div>\n", "<div>\n  inside\n</div>"},
		{"> said\r\n> \r\n> <div>\r\n> inside\r\n> </div>\r\n", "<div>\ninside\n</div>"},
	} {
		text := tc.source
		doc, m := ImportMarkdown(text), BuildMarkdownSourceMap(text)
		leaves := doc.Leaves()
		html := leaves[len(leaves)-1].Block
		at := utf8.RuneCountInString(html.Text()[:strings.LastIndex(html.Text(), "\n")+1])
		if got, want := m.SourceOffset(doc, SourceAnchor{BlockID: doc.Blocks[len(doc.Blocks)-1].ID, LeafID: html.ID, UTF16Off: at, FromCaret: true}), utf8.RuneCountInString(text[:strings.LastIndex(text, html.Text()[at:])]); got != want {
			t.Errorf("the last line of the HTML in %q is at %d, want %d", text, got, want)
		}
		for _, more := range []string{" and", " more", " again"} {
			e, _ := newTester(text)
			said, html := false, ""
			for _, l := range e.Doc.Leaves() {
				if l.Block.Kind == "raw" {
					html = l.Block.Text()
				} else if !said {
					e.Engine.Replace(l.End, l.End, more)
					said = true
				}
			}
			if html != tc.html {
				t.Fatalf("%q in %q, want %q", html, text, tc.html)
			}
			text = ExportMarkdown(e.Doc)
		}
		if want := strings.Replace(tc.source, "said", "said and more again", 1); strings.HasPrefix(tc.source, ">") && !strings.Contains(tc.source, "[!") && text != want {
			t.Errorf("%q became %q", tc.source, text)
		}
	}
}

// A tab belongs partly to the list or the quote, and partly to the HTML.
func TestHTMLBehindATabInAList(t *testing.T) {
	const html = "<div>\n  inside\n  </div>"
	for name, c := range map[string]struct{ text, html string }{
		"list":           {"- said\n\n\t<div>\n\tinside\n\t</div>", html},
		"more below":     {"- said\n\n\t<div>\n\tinside\n\t</div>\n\nafter\n", html},
		"CRLF":           {"- said\r\n\r\n\t<div>\r\n\tinside\r\n\t</div>\r\n\r\nafter\r\n", html},
		"numbered":       {"1. said\n\n\t<div>\n\tinside\n\t</div>", "<div>\n inside\n </div>"},
		"with a bracket": {"- said \\[ a\n\n\t<div>\n\tin \\[ side\n\t</div>", "<div>\n  in \\[ side\n  </div>"},
		"quote":          {"> said\n>\n>\t<div>\n>\tinside\n>\t</div>", html},
	} {
		t.Run(name, func(t *testing.T) {
			text := c.text
			for range 3 {
				e, _ := newTester(text)
				if got := e.Doc.Leaves()[1].Block.Text(); got != c.html {
					t.Fatalf("the HTML is %q, not %q", got, c.html)
				}
				at := e.Doc.Leaves()[0].End
				e.Engine.Replace(at, at, "+")
				text = ExportMarkdown(e.Doc)
			}
		})
	}
}

// A footnote holds one text. What it has besides text shows as it is written,
// and is still there and in the footnote when something is written in it.
func TestFootnoteKeepsWhatIsInIt(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"HTML":  {"<div>\none\n</div>", "<div>|one|</div>"},
		"code":  {"```go\na := 1\nb := 2\n```", "a := 1|b := 2"},
		"table": {"| a | b |\n| --- | --- |\n| 1 | 2 |", "| a | b ||| --- | --- ||| 1 | 2 |"},
		"image": {"![pic](a.png)", "![pic](a.png)"},
	} {
		t.Run(name, func(t *testing.T) {
			text := "x[^1]\n\n[^1]: said\n\n    " + strings.ReplaceAll(c.in, "\n", "\n    ") + "\n\n    end\n\nafter\n"
			for i := range 3 {
				e, _ := newTester(text)
				var got []string
				for _, l := range e.Doc.Leaves() {
					got = append(got, strings.ReplaceAll(l.Block.Text(), "\u2028", "|"))
				}
				want := []string{"x[^1]", "said|" + c.want + "|end" + strings.Repeat("+", i), "after"}
				if !slices.Equal(got, want) {
					t.Fatalf("after %d edits it reads %q, not %q", i, got, want)
				}
				at := e.Doc.Leaves()[1].End
				e.Engine.Replace(at, at, "+")
				text = ExportMarkdown(e.Doc)
			}
		})
	}
}

// Lines of a paragraph that look like a table are still lines when read again.
func TestLinesLikeATableStayLines(t *testing.T) {
	for _, want := range []string{"| a | b |\u2028| --- | --- |\u2028| 1 | 2 |", "a | b\u2028--- | :-:", "a\u2028:-:"} {
		doc := document.New()
		doc.Blocks = []*document.Block{document.NewBlock("paragraph", want)}
		text := ExportMarkdown(doc)
		if b := ImportMarkdown(text).Blocks[0]; b.Kind != "paragraph" || b.Text() != want {
			t.Errorf("%q is read as a %s with %q", text, b.Kind, b.Text())
		}
	}
}
