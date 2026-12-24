package editor

import (
	"maps"
	"strconv"

	"github.com/Ciao1019/ArcMD/internal/document"
)

// Numbers are the numbers of headings, list items and footnotes on a page that
// has only a part of its document, and so cannot count them.
type Numbers struct {
	headings map[string]string
	lists    map[string]hierarchicalListNumber
	notes    map[string]int
}

// NumbersOf returns the numbers in doc by the IDs of its blocks.
func NumbersOf(doc *document.Document) *Numbers {
	var n *Numbers
	return n.add(doc, func(i int) string { return doc.Blocks[i].ID })
}

// comparedNumbers returns the numbers both versions of a compared page have. A
// footnote that is in both has the one of the new version.
func comparedNumbers(old, new *document.Document) *Numbers {
	var n *Numbers
	n = n.add(old, func(i int) string { return "o" + strconv.Itoa(i) })
	return n.add(new, func(i int) string { return "n" + strconv.Itoa(i) })
}

// add adds the numbers in doc, whose blocks have the names id gives them. The
// result is nil when nothing has a number that depends on the whole document.
func (n *Numbers) add(doc *document.Document, id func(i int) string) *Numbers {
	headings, lists, notes := headingNumbers(doc), hierarchicalListNumbers(doc), noteNumbers(doc)
	if len(headings)+len(lists)+len(notes) == 0 {
		return n
	}
	if n == nil {
		n = &Numbers{headings: map[string]string{}, lists: map[string]hierarchicalListNumber{}, notes: map[string]int{}}
	}
	for i, b := range doc.Blocks {
		if number := headings[b.ID]; number != "" {
			n.headings[id(i)] = number
		}
		if number, ok := lists[b.ID]; ok {
			n.lists[id(i)] = number
		}
	}
	maps.Copy(n.notes, notes)
	return n
}

// noteNumbers returns the numbers of the footnotes in doc by their labels.
func noteNumbers(doc *document.Document) map[string]int {
	notes, order, refs := findNotes(doc)
	numberNotes(notes, order, refs)
	numbers := make(map[string]int, len(notes))
	for label, note := range notes {
		numbers[label] = note.number
	}
	return numbers
}
