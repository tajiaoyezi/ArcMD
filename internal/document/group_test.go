package document

import (
	"slices"
	"strings"
	"testing"
)

func TestGroupSelectedParagraphs(t *testing.T) {
	for _, kind := range []string{"quote", "callout", "code"} {
		for _, whole := range []bool{false, true} {
			name := kind + "/text"
			if whole {
				name = kind + "/blocks"
			}
			t.Run(name, func(t *testing.T) {
				d := New()
				p := NewBlock("paragraph", "a😀\u2028b")
				p.Runs[0].Style.Bold = true
				p.Comments = []InlineComment{{Offset: 1, Text: "<!-- keep -->"}}
				n := NewBlock("numbered", "second")
				n.Start = 3
				task := NewBlock("task", "task")
				task.Checked, task.Indent, task.Runs[0].Style.Underline = true, 1, true
				d.Blocks = []*Block{NewBlock("paragraph", "before"), p, NewBlock("paragraph", ""), n, task, NewBlock("paragraph", "after")}
				e := NewEngine(d)
				lo, hi := d.Leaves()[1].Start+1, d.Leaves()[4].End
				e.SetSelection(hi, lo)
				if whole {
					e.SetBlocksKind([]string{task.ID, p.ID, n.ID, d.Blocks[2].ID}, kind, 0)
				} else {
					e.SetKind(kind, 0)
				}
				if len(e.Doc.Blocks) != 3 || e.Doc.Blocks[0].Text() != "before" || e.Doc.Blocks[2].Text() != "after" {
					t.Fatalf("expected a single group between unchanged neighbors, got %d blocks", len(e.Doc.Blocks))
				}
				group := e.Doc.Blocks[1]
				if kind == "code" {
					if group.Kind != "code" || group.ID != p.ID || group.Text() != "a😀\nb\n\nsecond\n  task" || len(group.Runs) != 1 || group.Runs[0].Style != (Style{}) || len(group.Comments) != 0 {
						t.Fatalf("code lost line structure or retained rich styling: %+v", group)
					}
					hi += 2
				} else {
					want := kind
					if kind == "quote" {
						want = "blockquote"
					}
					if group.Kind != want || !slices.EqualFunc(group.Children, d.Blocks[1:5], SameBlock) {
						t.Fatalf("lost child attributes: %+v", group)
					}
				}
				if e.Anchor != hi || e.Caret != lo {
					t.Fatalf("backward selection = %d..%d, want %d..%d", e.Anchor, e.Caret, hi, lo)
				}
				raw, err := e.Doc.EncodeFile()
				if err != nil {
					t.Fatal(err)
				}
				reloaded, err := Decode(raw)
				if err != nil || !SameDocument(reloaded, e.Doc) {
					t.Fatalf("native round trip: %v", err)
				}
				e.Undo()
				if !SameDocument(d, e.Doc) || e.CanUndo() || e.Anchor != d.Leaves()[4].End || e.Caret != lo {
					t.Fatal("one undo should restore every paragraph and the text selection")
				}
				e.Redo()
				if !SameDocument(reloaded, e.Doc) {
					t.Fatal("redo lost the group")
				}
			})
		}
	}
}

func TestChangeGroupedParagraphs(t *testing.T) {
	e := pageOf("one", "two", "three", "four")
	for _, b := range e.Doc.Blocks {
		b.Kind = "numbered"
	}
	leaves := e.Doc.Leaves()
	e.SetSelection(leaves[1].Start, leaves[3].Start)
	e.SetKind("callout", 0)
	if len(e.Doc.Blocks) != 3 || len(e.Doc.Blocks[1].Children) != 2 || e.Doc.Blocks[1].Children[0].Start != 2 {
		t.Fatal("selection lost its first number or included the next line")
	}
	v := e.Version()
	e.SetKind("callout", 0)
	if e.Version() != v {
		t.Fatal("reapplying the same callout should have no effect")
	}
	e.SetKind("quote", 0)
	if b := e.Doc.Blocks[1]; b.Kind != "blockquote" || len(b.Children) != 2 || b.Children[0].Kind != "numbered" {
		t.Fatal("converting a callout to a quote nested a frame")
	}
	e.SetKind("code", 0)
	if b := e.Doc.Blocks[1]; b.Kind != "code" || b.Text() != "two\nthree" {
		t.Fatalf("quoting left stale decoration: %+v", b)
	}
}

func TestGroupRespectsBoundaries(t *testing.T) {
	d := New()
	d.Blocks = []*Block{NewBlock("paragraph", "a"), NewBlock("paragraph", "b"), Table(1, 1), NewBlock("paragraph", "c"), NewBlock("paragraph", "skip"), NewBlock("paragraph", "d")}
	e := NewEngine(d)
	e.SetBlocksKind([]string{d.Blocks[0].ID, d.Blocks[1].ID, d.Blocks[2].ID, d.Blocks[3].ID, d.Blocks[5].ID}, "code", 0)
	b := e.Doc.Blocks
	if len(b) != 5 || b[0].Text() != "a\nb" || b[1].Kind != "table" || b[2].Text() != "c" || b[3].Kind != "paragraph" || b[4].Text() != "d" {
		t.Fatal("merged across a table or unselected text")
	}
	e.Undo()
	e.SetSelection(0, e.Doc.Leaves()[3].End)
	e.SetKind("callout", 0)
	if err := e.Doc.Validate(); err != nil || len(e.Doc.Blocks) != 5 || e.Doc.Blocks[1].Kind != "table" {
		t.Fatalf("text selection damaged a table: %v", err)
	}
}

func TestGroupCodePreservesWhitespaceAndImageAlt(t *testing.T) {
	d := New()
	first := NewBlock("paragraph", "\tfoo  ")
	first.Runs = append(first.Runs, InlineImageRun(InlineImage{URL: "x.jpg", Alt: "图😀"}, Style{}))
	d.Blocks = []*Block{first, NewBlock("paragraph", ""), NewBlock("paragraph", "    bar  ")}
	e := NewEngine(d)
	e.SetSelection(0, Len(d.PlainText()))
	e.SetKind("code", 0)
	want := "\tfoo  图😀\n\n    bar  "
	if len(e.Doc.Blocks) != 1 || e.Doc.Blocks[0].Text() != want || e.Caret != Len(want) || strings.Contains(e.Doc.PlainText(), InlineImagePlaceholder) {
		t.Fatalf("code = %q, caret = %d", e.Doc.PlainText(), e.Caret)
	}
}
