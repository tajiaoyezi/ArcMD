package editor

import (
	"slices"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
)

// AddedTo marks what blocks have that old has not: words, their format, lines
// of code, rows and whole blocks. The blocks stay as they are, so nothing in
// them tells what old had instead.
func AddedTo(old, blocks []*document.Block) Changes {
	c := &comparer{out: &Comparison{}}
	c.added(old, blocks)
	return c.out.Changes
}

func (c *comparer) added(old, new []*document.Block) {
	for _, u := range matchBlocks(old, new) {
		switch {
		case u.kind == unitAdded && !emptyParagraph(u.new):
			c.markWhole(u.new, ChangeAdded)
		case u.kind == unitChanged:
			c.addedIn(u.old, u.new)
		}
	}
}

func (c *comparer) addedIn(old, new *document.Block) {
	switch comparedFamily(new) {
	case "code":
		c.addedLines(old, new)
	case "table":
		c.addedCells(old, new)
	case "columns":
		for i, column := range new.Children {
			var before []*document.Block
			if i < len(old.Children) {
				before = old.Children[i].Children
			}
			c.added(before, column.Children)
		}
	case "blockquote":
		c.added(old.Children, new.Children)
		if notes := blockNotes(old, new); len(notes) > 0 {
			first := firstBookmarkBlock(new).ID
			if note := c.out.Changes.Notes[first]; note != "" {
				notes = append(notes, note)
			}
			c.note(first, strings.Join(notes, i18n.T("、")))
		}
	case "math", "diagram":
		c.markWhole(new, ChangeAdded)
	case "database":
		// The records are the same in both: those the database has now.
	case "image":
		if old.URL != new.URL {
			c.markWhole(new, ChangeAdded)
			return
		}
		c.addedText(old, new)
	default:
		notes := append(blockNotes(old, new), c.addedText(old, new)...)
		c.note(new.ID, strings.Join(notes, i18n.T("、")))
	}
}

// addedText marks the words new has, and the text both have in another format,
// and says which.
func (c *comparer) addedText(old, new *document.Block) (notes []string) {
	mark := func(start, end int, kind ChangeKind) {
		if end > start {
			c.out.Changes.Spans = append(c.out.Changes.Spans, ChangeSpan{BlockID: new.ID, Start: start, End: end, Kind: kind})
		}
	}
	a, b := blockTokens(old), blockTokens(new)
	for _, e := range editTokens(a, b) {
		start, end := tokenRange(b, e.b0, e.b1)
		if !e.same {
			mark(start, end, ChangeAdded)
			continue
		}
		a0, a1 := tokenRange(a, e.a0, e.a1)
		for _, f := range formatEdits(document.SliceRuns(old.Runs, a0, a1), document.SliceRuns(new.Runs, start, end)) {
			if !f.changed {
				continue
			}
			mark(start+f.start, start+f.end, ChangeFormat)
			for _, note := range f.notes {
				if !slices.Contains(notes, note) {
					notes = append(notes, note)
				}
			}
		}
	}
	return notes
}

func (c *comparer) addedLines(old, new *document.Block) {
	line, at := 0, 0
	var mark *ChangeBlock
	for _, l := range compareLines(codeLines(old.Text()), codeLines(new.Text())) {
		if l.kind == unitRemoved {
			continue
		}
		if l.kind == unitAdded {
			if mark == nil || mark.LineEnd != line {
				c.out.Changes.Blocks = append(c.out.Changes.Blocks, ChangeBlock{BlockID: new.ID, Target: ChangeCodeLines, LineStart: line})
				mark = &c.out.Changes.Blocks[len(c.out.Changes.Blocks)-1]
			}
			mark.LineEnd = line + 1
			for _, sp := range l.spans {
				c.out.Changes.Spans = append(c.out.Changes.Spans, ChangeSpan{BlockID: new.ID, Start: at + sp.Start, End: at + sp.End, Kind: ChangeAdded})
			}
		}
		line, at = line+1, at+document.Len(l.text)+1
	}
}

func (c *comparer) addedCells(old, new *document.Block) {
	if len(old.Children) == 0 || len(new.Children) == 0 {
		return
	}
	cols := matchColumns(old, new)
	for _, row := range matchRows(old, new, cols) {
		if row[1] < 0 {
			continue
		}
		if row[0] < 0 {
			c.out.Changes.Blocks = append(c.out.Changes.Blocks, ChangeBlock{BlockID: new.ID, Target: ChangeTableRow, Row: row[1]})
			continue
		}
		for _, col := range cols {
			switch {
			case col[1] < 0 || col[1] >= len(new.Children[row[1]].Children):
			case col[0] < 0:
				c.out.Changes.Blocks = append(c.out.Changes.Blocks, ChangeBlock{BlockID: new.ID, Target: ChangeTableCell, Row: row[1], Col: col[1]})
			default:
				cell := cellAt(new, row[1], col[1])
				c.note(cell.ID, strings.Join(c.addedText(cellAt(old, row[0], col[0]), cell), i18n.T("、")))
			}
		}
	}
}
