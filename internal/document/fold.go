package document

import "strings"

// Folding: a folded heading hides what follows it up to the next
// heading of its level or above; a folded list item or toggle hides the
// blocks after it indented deeper, which for a toggle are its content; a
// folded code block collapses its own body without hiding sibling blocks.
// A toggle has an authored default and a per-editor disclosure state. Other
// foldable blocks save their current state. Folding is outside undo history.

func isListKind(kind string) bool {
	return kind == "bullet" || kind == "numbered" || kind == "task"
}

// IsFoldableCodeLanguage reports whether a code block with fence language lang
// supports code-card folding (diagrams and whiteboards manage their own views).
func IsFoldableCodeLanguage(lang string) bool {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "mermaid", "excalidraw", "whiteboard":
		return false
	default:
		return true
	}
}

func isFoldableCode(b *Block) bool {
	return b != nil && b.Kind == "code" && IsFoldableCodeLanguage(b.Language)
}

func canHoldFold(b *Block) bool {
	return b != nil && (b.Kind == "heading" || isListKind(b.Kind) || b.Kind == "toggle" || isFoldableCode(b))
}

// foldReach is how many blocks after blocks[i] it hides when folded.
func foldReach(blocks []*Block, i int) int {
	b := blocks[i]
	n := 0
	for _, next := range blocks[i+1:] {
		switch {
		case b.Kind == "heading":
			if b.Indent > 0 && next.Indent < b.Indent {
				return n
			}
			if next.Kind == "heading" && next.Level <= b.Level {
				return n
			}
		case isListKind(b.Kind):
			if next.Kind == "heading" || next.Indent <= b.Indent {
				return n
			}
		case b.Kind == "toggle":
			if next.Indent <= b.Indent {
				return n
			}
		default:
			return 0
		}
		n++
	}
	return n
}

// siblingLists collects each writing area with its own heading and list scope.
func siblingLists(d *Document) [][]*Block {
	out := [][]*Block{d.Blocks}
	for i := 0; i < len(out); i++ {
		for _, b := range out[i] {
			switch {
			case b.IsQuoteContainer():
				out = append(out, b.Children)
			case b.Kind == "columns":
				for _, column := range b.Children {
					out = append(out, column.Children)
				}
			}
		}
	}
	return out
}

// CanFold reports whether block id can fold: a heading, a toggle, a normal
// code block, or a list item with deeper items after it (or one already folded).
func (d *Document) CanFold(id string) bool {
	for _, list := range siblingLists(d) {
		for i, b := range list {
			if b.ID != id {
				continue
			}
			switch {
			case b.Kind == "heading" || b.Kind == "toggle" || isFoldableCode(b):
				return true
			case isListKind(b.Kind):
				return b.Folded || i+1 < len(list) && list[i+1].Kind != "heading" && list[i+1].Indent > b.Indent
			}
			return false
		}
	}
	return false
}

// FoldableBlocks computes the fold controls once for a layout, rather than
// searching the complete document separately for every block.
func (d *Document) FoldableBlocks() map[string]bool {
	out := make(map[string]bool)
	for _, list := range siblingLists(d) {
		for i, b := range list {
			if b.Kind == "heading" || b.Kind == "toggle" || isFoldableCode(b) || isListKind(b.Kind) && (b.Folded || i+1 < len(list) && list[i+1].Kind != "heading" && list[i+1].Indent > b.Indent) {
				out[b.ID] = true
			}
		}
	}
	return out
}

// HiddenBlocks are the blocks folded away, by ID, each with the folded
// block that hides it.
func (d *Document) HiddenBlocks() map[string]string {
	return d.hiddenBlocks(func(b *Block) bool { return b.Folded })
}

func (d *Document) hiddenBlocks(isFolded func(*Block) bool) map[string]string {
	hidden := map[string]string{}
	var hide func([]*Block, string)
	hide = func(blocks []*Block, by string) {
		for _, b := range blocks {
			hidden[b.ID] = by
			hide(b.Children, by)
		}
	}
	for _, list := range siblingLists(d) {
		for i := 0; i < len(list); i++ {
			b := list[i]
			if !isFolded(b) {
				continue
			}
			n := foldReach(list, i)
			hide(list[i+1:i+1+n], b.ID)
			i += n
		}
	}
	return hidden
}

// IsFolded reports what the editor currently shows.
func (e *Engine) IsFolded(b *Block) bool {
	if b.Kind == "toggle" {
		if folded, ok := e.toggleFolds[b.ID]; ok {
			return folded
		}
	}
	return b.Folded
}

// setToggleFolded records a view override only while it differs from the source.
func (e *Engine) setToggleFolded(b *Block, folded bool) {
	if folded == b.Folded {
		delete(e.toggleFolds, b.ID)
		return
	}
	if e.toggleFolds == nil {
		e.toggleFolds = make(map[string]bool)
	}
	e.toggleFolds[b.ID] = folded
}

func (e *Engine) setFolded(b *Block, folded bool) {
	if b.Kind == "toggle" {
		e.setToggleFolded(b, folded)
	} else {
		e.notifyBeforeChange()
		b.Folded = folded
		e.version++
	}
	e.changed()
}

// ToggleFold changes the visible state of block id without adding an undo step.
func (e *Engine) ToggleFold(id string) {
	if !e.Doc.CanFold(id) {
		return
	}
	if parent, index := e.find(id); parent != nil {
		b := (*parent)[index]
		e.setFolded(b, !e.IsFolded(b))
	}
}

// Reveal unfolds whatever hides block id (including a folded code block itself),
// as when the caret or a search moves into a folded section. It reports whether
// anything unfolded.
func (e *Engine) Reveal(id string) bool {
	changed := false
	if parent, index := e.find(id); parent != nil {
		b := (*parent)[index]
		if isFoldableCode(b) && b.Folded {
			e.setFolded(b, false)
			changed = true
		}
	}
	for {
		by, ok := e.HiddenBlocks()[id]
		if !ok {
			return changed
		}
		if parent, index := e.find(by); parent != nil {
			e.setFolded((*parent)[index], false)
			changed = true
		} else {
			return changed
		}
	}
}

// folds records which blocks are folded, to carry over undo and redo.
func (e *Engine) folds() map[string]bool {
	out := map[string]bool{}
	var walk func([]*Block)
	walk = func(blocks []*Block) {
		for _, b := range blocks {
			if b.Kind != "toggle" && b.Folded {
				out[b.ID] = true
			}
			walk(b.Children)
		}
	}
	walk(e.Doc.Blocks)
	return out
}

// keepFolds puts back folds after undo or redo restored a document.
func (e *Engine) keepFolds(folded map[string]bool) {
	var walk func([]*Block)
	walk = func(blocks []*Block) {
		for _, b := range blocks {
			if b.Kind != "toggle" {
				b.Folded = folded[b.ID] && canHoldFold(b)
			}
			walk(b.Children)
		}
	}
	walk(e.Doc.Blocks)
}

// HiddenBlocks returns the current read-only lookup of hidden blocks and their
// folded owners. Text edits reuse this lookup. Structural and fold changes
// rebuild it.
func (e *Engine) HiddenBlocks() map[string]string {
	if e.depth > 0 {
		return e.Doc.hiddenBlocks(e.IsFolded)
	}
	if e.hiddenDoc != e.Doc || e.hiddenRevision != e.revision {
		e.hidden = e.Doc.hiddenBlocks(e.IsFolded)
		e.hiddenDoc, e.hiddenRevision = e.Doc, e.revision
	}
	return e.hidden
}
