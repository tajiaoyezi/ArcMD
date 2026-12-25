package document

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// An edited page whose embeds get another name is the page that had this name
// all along, in every state of its history and with the same selections.
func TestRelocateRawInEveryState(t *testing.T) {
	for _, names := range [][2]string{{"Tasks", "A much longer name"}, {"Tasks", "T"}} {
		embed := func(name string, rows int) string {
			return "<!-- " + name + " -->\n" + strings.Repeat("| "+name+" 中 |\n", rows) + "<!-- / -->"
		}
		for seed := range uint64(40) {
			rng := rand.New(rand.NewPCG(seed, 7))
			doc := New()
			doc.Blocks = []*Block{NewBlock("paragraph", "First words"), NewBlock("raw", "@1"), NewBlock("paragraph", "Between"), NewBlock("raw", "<p>plain</p>"), NewBlock("raw", "@3"), NewBlock("paragraph", "Last words")}
			var pages [2]*Engine
			for i, name := range names {
				d := doc.Clone()
				d.Frontmatter = "see: " + name
				d.Blocks[1].Runs[0].Text, d.Blocks[4].Runs[0].Text = embed(name, 1), embed(name, 3)
				pages[i] = NewEngineOwned(d)
			}
			both := func(change func(e *Engine, name string)) {
				for i, e := range pages {
					change(e, names[i])
				}
			}
			// A place that is in the same text in both pages: anywhere in a
			// paragraph or, to select, at the start of an embed.
			place := func(edit bool) func(e *Engine) int {
				leaves := pages[0].Doc.Leaves()
				at := rng.IntN(len(leaves))
				for edit && leaves[at].Block.Kind == "raw" {
					at = rng.IntN(len(leaves))
				}
				off := 0
				if leaves[at].Block.Kind != "raw" {
					off = rng.IntN(leaves[at].End - leaves[at].Start + 1)
				}
				return func(e *Engine) int { return e.LeafAtIndex(at).Start + off }
			}
			for step := range 60 {
				op, rows := rng.IntN(12), rng.IntN(5)
				a, z := place(op < 3 || op == 5 || op == 7), place(op == 7)
				switch op {
				case 0, 1, 2: // type, which keeps only the paragraph
					both(func(e *Engine, _ string) { p := a(e); e.SetSelection(p, p); e.Replace(p, p, "x") })
				case 3, 4: // another view of an embed, with the caret elsewhere
					both(func(e *Engine, name string) {
						e.SetSelection(a(e), z(e))
						for _, b := range e.Doc.Blocks {
							if b.Kind == "raw" && strings.HasPrefix(b.Text(), "<!--") {
								e.ReplaceBlockRuns(b.ID, []Run{{Text: embed(name, rows)}}, e.Anchor, e.Caret, Style{}, false)
								break
							}
						}
						e.SetSelection(a(e), z(e))
					})
				case 5: // a new embed
					both(func(e *Engine, name string) {
						p := a(e)
						e.SetSelection(p, p)
						e.Edit(func() { e.Insert(NewBlock("raw", embed(name, rows))); e.Insert(NewBlock("paragraph", "New")) })
					})
				case 6:
					both(func(e *Engine, name string) { e.SetFrontmatter(fmt.Sprintf("see: %s\nstep: %d", name, step)) })
				case 7: // delete across blocks
					both(func(e *Engine, _ string) {
						from, to := a(e), z(e)
						e.SetSelection(from, to)
						e.Replace(min(from, to), max(from, to), "")
					})
				case 8, 9:
					both(func(e *Engine, _ string) { e.SetSelection(a(e), z(e)) })
				case 10:
					both(func(e *Engine, _ string) { e.Undo() })
				case 11:
					both(func(e *Engine, _ string) { e.Redo() })
				}
			}
			for range rng.IntN(20) {
				both(func(e *Engine, _ string) { e.Undo() })
			}
			moved, want := pages[0], pages[1]
			rename := func(s string) string { return strings.ReplaceAll(s, names[0], names[1]) }
			undos, redos := len(moved.undo), len(moved.redo)
			if !moved.RelocateRaw(rename, rename) {
				t.Fatal("nothing changed")
			}
			if len(moved.undo) != undos || len(moved.redo) != redos {
				t.Fatal("the change is a step")
			}
			check := func(when string) {
				t.Helper()
				got, wanted := strings.Join(blockTexts(moved.Doc.Blocks), "|"), strings.Join(blockTexts(want.Doc.Blocks), "|")
				if got != wanted || moved.Doc.Frontmatter != want.Doc.Frontmatter {
					t.Fatalf("seed %d, %s: the page is\n%s\n%s\nnot\n%s\n%s", seed, when, moved.Doc.Frontmatter, got, want.Doc.Frontmatter, wanted)
				}
				if moved.Anchor != want.Anchor || moved.Caret != want.Caret || moved.TextLength() != want.TextLength() {
					t.Fatalf("seed %d, %s: the selection is %d–%d of %d, not %d–%d of %d", seed, when, moved.Anchor, moved.Caret, moved.TextLength(), want.Anchor, want.Caret, want.TextLength())
				}
			}
			check("now")
			for n := 0; moved.CanUndo() || want.CanUndo(); n++ {
				both(func(e *Engine, _ string) { e.Undo() })
				check(fmt.Sprintf("undo %d", n))
			}
			for n := 0; moved.CanRedo() || want.CanRedo(); n++ {
				both(func(e *Engine, _ string) { e.Redo() })
				check(fmt.Sprintf("redo %d", n))
			}
			if moved.RelocateRaw(rename, rename) {
				t.Fatal("the same change did something again")
			}
		}
	}
}

// A caret in an embed that gets shorter stays in it.
func TestRelocateRawKeepsCaretInside(t *testing.T) {
	doc := New()
	doc.Blocks = []*Block{NewBlock("paragraph", "One"), NewBlock("raw", "a long name"), NewBlock("paragraph", "Two")}
	e := NewEngine(doc)
	short := func(s string) string { return strings.ReplaceAll(s, "a long name", "short") }
	e.SetSelection(e.LeafAtIndex(1).Start+9, e.LeafAtIndex(2).Start+2)
	e.RelocateRaw(short, short)
	raw, last := e.LeafAtIndex(1), e.LeafAtIndex(2)
	if e.Anchor != raw.End || e.Caret != last.Start+2 {
		t.Errorf("the selection is %d–%d, the blocks end at %d and %d", e.Anchor, e.Caret, raw.End, last.End)
	}
}
