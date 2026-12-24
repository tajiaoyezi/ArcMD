package editor

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
)

func TestGroupedRichTextRoundTrip(t *testing.T) {
	for _, kind := range []string{"callout", "quote"} {
		for _, src := range []string{
			"**first**  \ncontinued\n\nsecond\n\n3. third\n   - [x] <u>done</u>\n\nlast",
			"first\n\n\nsecond",
			"3. three\n4. four",
			"one\n\ntwo",
		} {
			t.Run(kind+"/"+strings.Fields(src)[0], func(t *testing.T) {
				e, tt := newTester(src)
				focus(e, tt)
				e.SetSelection(0, e.Len())
				e.SetBlockKind(kind, 0)
				if len(e.Doc.Blocks) != 1 || len(e.Doc.Blocks[0].Children) < 2 {
					t.Fatalf("expected a single editable group: %s", ExportMarkdown(e.Doc))
				}
				b := e.Doc.Blocks[0]
				if kind == "callout" {
					e.Engine.SetColor("", "green")
					e.Engine.SetEmoji(b.ID, "🌱")
					if b.Color != "green" {
						t.Fatal("caret did not target the shared callout")
					}
				}
				e.SetSelection(e.Len(), e.Len())
				tt.Frame()
				if len(e.decorations) != 1 || e.decorations[0].kind != kind || len(e.rows) != len(b.Children) {
					t.Fatalf("got %d decorations, %d rows", len(e.decorations), len(e.rows))
				}
				d, last := e.decorations[0], e.rows[len(e.rows)-1]
				if d.id != b.ID || d.rect.X >= last.x || d.rect.Y+d.rect.H < last.y+last.layout.Caret(0).H {
					t.Fatalf("last child is outside decoration: %+v", d.rect)
				}
				for _, source := range []string{src, ""} {
					e.Doc.ImportSource = source
					out := ExportMarkdown(e.Doc)
					parsed := ImportMarkdown(out)
					if !sameBlockSliceSemantics(parsed.Blocks, e.Doc.Blocks) {
						t.Fatalf("lost group on reload: %s\nwant %s\ngot %s", out, blockKindsAndTexts(b.Children), blockKindsAndTexts(parsed.Blocks))
					}
					lastText := b.Children[len(b.Children)-1].Text()
					if !strings.Contains(ExportHTML(parsed), lastText) || !strings.Contains(exportFragmentPlainText(parsed), lastText) {
						t.Fatal("group missing from clipboard")
					}
					offset := utf8.RuneCountInString(strings.TrimRight(out, "\n")) - 1
					m := BuildMarkdownSourceMap(out)
					a, _, _ := m.AnchorAtRuneOffset(e.Doc, offset)
					if a.BlockID != b.ID || a.LeafID != last.leaf.Block.ID || m.SourceOffset(e.Doc, a) != offset {
						t.Fatalf("last child did not map to source: %+v, offset %d of %d", a, m.SourceOffset(e.Doc, a), offset)
					}
				}
			})
		}
	}
}

func TestGroupedBlockMenuAndEditing(t *testing.T) {
	for label, kind := range map[string]string{"高亮块": "callout", "引用": "quote", "代码块": "code"} {
		t.Run(kind, func(t *testing.T) {
			e, tt := newTester("one\n\ntwo")
			focus(e, tt)
			e.SelectAllBlocks()
			e.OpenBlockMenu(e.Doc.Blocks[0].ID, "")
			tt.Frame()
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if len(e.Doc.Blocks) != 1 || len(e.decorations) != 1 || e.decorations[0].kind != kind {
				t.Fatalf("menu did not create one %s", kind)
			}
			b := e.Doc.Blocks[0]
			if ids := e.BlockSelection(); len(ids) != 1 || ids[0] != b.ID {
				t.Fatalf("selection after conversion = %q", ids)
			}
			tt.Key(0, ui.KeyEnter)
			tt.Key(0, ui.KeyEnter)
			tt.Type("three")
			tt.Frame()
			if len(e.Doc.Blocks) != 1 || e.Text() != "one\ntwo\nthree" || len(e.decorations) != 1 {
				t.Fatalf("Enter escaped the group: %q", ExportMarkdown(e.Doc))
			}
			if kind == "code" {
				surface, _ := tt.Find("文档")
				r := copyButton(e.decorations[0])
				tt.ClickAt(ui.Point{X: surface.X + r.X + r.W/2, Y: surface.Y + r.Y + r.H/2})
				if tt.Clipboard() != "one\ntwo\nthree" {
					t.Fatalf("copy = %q", tt.Clipboard())
				}
				return
			}
			tt.Key(0, ui.KeyEnter)
			tt.Key(0, ui.KeyEnter)
			if len(b.Children) != 3 || len(e.Doc.Blocks) != 2 || e.Engine.LeafAt(e.Caret).Owner != e.Doc.Blocks[1].ID {
				t.Fatal("Enter on final empty line did not leave group")
			}
		})
	}
}

func TestGroupFromSelectionToolbar(t *testing.T) {
	for label, kind := range map[string]string{"高亮块": "callout", "引用": "quote", "代码块": "code"} {
		t.Run(kind, func(t *testing.T) {
			e, tt := newTester("before\n\none\n\ntwo\n\nafter")
			focus(e, tt)
			leaves := e.Doc.Leaves()
			e.SetSelection(leaves[2].End, leaves[1].Start)
			tt.Frame()
			if err := tt.Click("转换为"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if len(e.Doc.Blocks) != 3 || len(e.decorations) != 1 || e.decorations[0].kind != kind || e.Text() != "before\none\ntwo\nafter" {
				t.Fatalf("selection toolbar produced %q", ExportMarkdown(e.Doc))
			}
			tt.Key(ui.Cmd, ui.KeyZ)
			if len(e.Doc.Blocks) != 4 || e.CanUndo() {
				t.Fatal("toolbar conversion did not undo in a single step")
			}
		})
	}
}

func TestGroupedCodeRoundTrip(t *testing.T) {
	doc := document.New()
	doc.Blocks = []*document.Block{document.NewBlock("paragraph", "first\u2028\tsecond"), document.NewBlock("paragraph", ""), document.NewBlock("paragraph", "    third")}
	e := FromOwnedDocument(doc)
	e.SetSelection(0, e.Len())
	e.InsertCodeBlock()
	out := ExportMarkdown(e.Doc)
	got := ImportMarkdown(out)
	if len(got.Blocks) != 1 || got.Blocks[0].Kind != "code" || got.Blocks[0].Text() != "first\n\tsecond\n\n    third" {
		t.Fatalf("code changed on reload: %q", out)
	}
}
