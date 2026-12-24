package document

import (
	"slices"
	"strings"
)

func groupsParagraphs(kind string) bool {
	return kind == "quote" || kind == "callout" || kind == "code"
}

// paragraphRange formats whole paragraphs in one writing area. Crossing
// a table or column layout leaves its contents alone. A range ending at
// column zero excludes the next paragraph unless it is an empty last line.
func (e *Engine) paragraphRange(a, z int) []Leaf {
	leaves := e.Doc.Leaves()
	selected := leaves[:0]
	for _, l := range leaves {
		if l.End < a || l.Start > z || a < z && l.Start == z && l.End > z {
			continue
		}
		selected = append(selected, l)
	}
	if len(selected) < 2 {
		return selected
	}
	parent := selected[0].Parent
	if parent != selected[len(selected)-1].Parent {
		parent = &e.Doc.Blocks
	}
	return slices.DeleteFunc(selected, func(l Leaf) bool { return l.Parent != parent })
}

func canGroup(b *Block, kind string) bool {
	switch b.Kind {
	case "paragraph", "heading", "bullet", "numbered", "task", "toggle", "quote":
		return true
	case "callout":
		return kind != "code"
	case "code":
		return kind != "callout" && IsFoldableCodeLanguage(b.Language)
	}
	return false
}

// groupParagraphs receives sibling leaves in document order. Work backwards
// so replacing one contiguous range leaves earlier indexes and offsets valid.
// Unselected siblings, attachments and other structures split the selection.
func (e *Engine) groupParagraphs(leaves []Leaf, kind string) {
	for end := len(leaves); end > 0; {
		i := end - 1
		if !canGroup(leaves[i].Block, kind) {
			end--
			continue
		}
		for i > 0 && leaves[i-1].Index+1 == leaves[i].Index && canGroup(leaves[i-1].Block, kind) {
			i--
		}
		e.convertParagraphs(leaves[i:end], kind)
		end = i
	}
}

func (e *Engine) convertParagraphs(leaves []Leaf, kind string) {
	first := leaves[0]
	parent, start, end := first.Parent, first.Index, leaves[len(leaves)-1].Index+1
	// Reapplying a format to all children changes the existing frame.
	// In particular, a second click must not add another icon or bar.
	if start == 0 && end == len(*parent) && parent != &e.Doc.Blocks {
		if outer := enclosingQuote(e.BlockByID(first.Owner), parent); outer != nil {
			if kind == "code" {
				p, i := e.find(outer.ID)
				(*p)[i] = e.joinCode(leaves)
			} else if kind == "quote" {
				outer.Kind = "blockquote"
			} else {
				outer.Kind = "callout"
			}
			return
		}
	}
	if kind == "code" {
		if len(leaves) > 1 || first.Block.Kind != "code" {
			*parent = slices.Replace(*parent, start, end, e.joinCode(leaves))
		}
		return
	}
	if len(leaves) == 1 {
		e.setBlockKind(first.Block, kind, 0)
		return
	}
	group := &Block{ID: NewID(), Kind: kind, Children: slices.Clone((*parent)[start:end])}
	if kind == "quote" {
		group.Kind = "blockquote"
	} else {
		group.Color, group.Emoji = first.Block.Color, first.Block.Emoji
	}
	// Continue a selection that begins partway through a numbered list.
	if b := first.Block; b.Kind == "numbered" && b.Start == 0 {
		if prev, adjacent := PreviousListNumber(*parent, start); adjacent && prev < 999999 {
			b.Start = prev + 1
		}
	}
	for _, b := range group.Children {
		if b.Kind == "quote" || b.Kind == "callout" {
			b.Kind = "paragraph"
		}
	}
	*parent = slices.Replace(*parent, start, end, group)
}

// joinCode turns paragraph separators and soft breaks into physical lines.
// Structural indentation and image alt text can change UTF-16 offsets, even
// for a caret outside a whole-block selection.
func (e *Engine) joinCode(leaves []Leaf) *Block {
	var text strings.Builder
	anchor, caret := e.Anchor, e.Caret
	shift := func(at, delta int) {
		if anchor > at {
			e.Anchor += delta
		}
		if caret > at {
			e.Caret += delta
		}
	}
	for i, leaf := range leaves {
		if i > 0 {
			text.WriteByte('\n')
		}
		b := leaf.Block
		if leaf.End > leaf.Start && b.Indent > 0 {
			indent := 2 * b.Indent
			text.WriteString(strings.Repeat(" ", indent))
			shift(leaf.Start, indent)
		}
		at := leaf.Start
		for _, r := range b.Runs {
			s := r.Text
			if r.IsImage() {
				s = r.Image.Alt
				shift(at, Len(s)-1)
			}
			text.WriteString(strings.ReplaceAll(s, "\u2028", "\n"))
			at += Len(r.Text)
		}
	}
	first := leaves[0].Block
	code := &Block{ID: first.ID, Kind: "code", Runs: []Run{{Text: text.String()}}}
	if first.Kind == "code" {
		code.Language = first.Language
	}
	return code
}
