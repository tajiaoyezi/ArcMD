package editor

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
)

// Comparison is one read-only page that shows how a document changed: the new
// version, with what was taken out of the old one put back in its place.
type Comparison struct {
	Doc     *document.Document
	Changes Changes
	// Places are what a reader steps through, top to bottom.
	Places []Place
	// Slots are the parts of the page the host draws, top to bottom.
	Slots []ComparedSlot

	again func(CompareOptions) *Comparison
}

// With is the same comparison with other options.
func (c *Comparison) With(o CompareOptions) *Comparison { return c.again(o) }

// ComparedSlot is one part of a compared page that is not a block of it.
type ComparedSlot struct {
	Key    string
	Before string // the block it stands before; "" at the end of the page
	// Hidden is how many unchanged paragraphs the row stands for, or how many
	// lines with Lines. Its key in CompareOptions.Open shows them instead.
	Hidden int
	Lines  bool
	// Old and New are a picture, formula or diagram before and after, to show
	// side by side; Caption is a picture's caption with both versions in it.
	Old, New     *document.Block
	Caption      *document.Block
	CaptionSpans []ChangeSpan
	// Note says what changed about the block above when it has no text of its
	// own to say it after.
	Note string
	// Page lists what changed about the page itself.
	Page []PageChange
}

// PageChange is a property of the page before and after.
type PageChange struct{ Name, Old, New string }

// CompareOptions says how much of a comparison to show.
type CompareOptions struct {
	// Open has the keys of the slots whose unchanged paragraphs show.
	Open map[string]bool
}

const (
	// minFold is the fewest unchanged paragraphs worth a row in their place.
	minFold = 3
	// sameText is how much two texts must have in common to be shown as one
	// text that changed. Below it the old one goes and the new one comes.
	sameText = .3
	// codeContext and longCode say when a code block shows only the lines
	// around its changes, and how many of them.
	codeContext = 3
	longCode    = 40
)

type unitKind uint8

const (
	unitSame unitKind = iota
	unitAdded
	unitRemoved
	unitChanged
)

// comparedUnit is one block of either version, or both of a block that changed.
type comparedUnit struct {
	kind     unitKind
	old, new *document.Block
	oi, ni   int
}

func (u comparedUnit) block() *document.Block {
	if u.new != nil {
		return u.new
	}
	return u.old
}

type comparer struct {
	out *Comparison
	// waiting are the slots whose following block is not on the page yet.
	waiting []int
	// whole reports that the last place is a run of blocks that came or went
	// whole, which the next such block joins.
	whole                  bool
	oldNumbers, newNumbers []int
}

// comparedYAML is the block with the YAML of both versions, where that
// changed. It stands above the page.
const comparedYAML = "frontmatter"

// Compare puts old and new into one page. A nil document stands for a file
// that is not there: the other version then shows whole, marked as new or as
// deleted.
func Compare(old, new *document.Document, o CompareOptions) *Comparison {
	var units []comparedUnit
	if old != nil && new != nil {
		units = matchBlocks(old.Blocks, new.Blocks)
	}
	return comparedPage(old, new, units, o)
}

func comparedPage(old, new *document.Document, units []comparedUnit, o CompareOptions) *Comparison {
	c := &comparer{out: &Comparison{Doc: document.New()}}
	c.out.again = func(o CompareOptions) *Comparison { return comparedPage(old, new, units, o) }
	c.out.Doc.Blocks = nil
	if old == nil || new == nil {
		c.one(old, new)
		return c.finish()
	}
	page := c.out.Doc
	page.Icon, page.Cover, page.CoverY, page.Goal = new.Icon, new.Cover, new.CoverY, new.Goal
	page.HeadingNumbering, page.ListNumbering = new.HeadingNumbering, new.ListNumbering
	c.oldNumbers, c.newNumbers = document.ListNumbers(old.Blocks), document.ListNumbers(new.Blocks)
	c.out.Changes.Numbers = comparedNumbers(old, new)
	if changes := PageChanges(old, new); len(changes) > 0 {
		c.slot(ComparedSlot{Key: "page", Page: changes})
		c.place(Place{Slots: []string{"page"}})
	}
	if old.Frontmatter == new.Frontmatter {
		page.Frontmatter = new.Frontmatter
	} else {
		before, after := document.NewBlock("code", old.Frontmatter), document.NewBlock("code", new.Frontmatter)
		before.Language, after.Language = "yaml", "yaml"
		c.block(c.code(before, after, comparedYAML))
		c.place(Place{Blocks: []string{comparedYAML}})
	}
	keep := shownUnits(units, len(c.out.Places) > 0)
	for i := 0; i < len(units); i++ {
		if keep[i] {
			c.unit(units[i])
			continue
		}
		end, hidden, first := i, 0, 0
		for ; end < len(units) && !keep[end]; end++ {
			if emptyParagraph(units[end].block()) {
				continue // it may be of the old version only
			}
			if hidden == 0 {
				first = units[end].ni
			}
			hidden++
		}
		key := "fold:n" + strconv.Itoa(first)
		if o.Open[key] {
			for ; i < end; i++ {
				c.unit(units[i])
			}
		} else {
			c.slot(ComparedSlot{Key: key, Hidden: hidden})
			c.whole = false
		}
		i = end - 1
	}
	return c.finish()
}

// one shows a version that has nothing to be compared with.
func (c *comparer) one(old, new *document.Document) {
	doc, mark := new, ChangeBlock{Kind: ChangeAdded, LeftBar: ChangeBarAdded}
	if doc == nil {
		doc, mark = old, ChangeBlock{Kind: ChangeRemoved, LeftBar: ChangeBarRemoved}
	}
	if doc == nil {
		return
	}
	page := doc.Clone()
	page.ImportSource = ""
	for i, b := range page.Blocks {
		page.Blocks[i] = stamp(b, "n"+strconv.Itoa(i))
	}
	c.out.Doc = page
	c.out.Changes.Blocks = []ChangeBlock{mark}
}

func (c *comparer) finish() *Comparison {
	if len(c.out.Doc.Blocks) == 0 {
		c.block(&document.Block{ID: "empty", Kind: "paragraph"})
	}
	return c.out
}

func (c *comparer) block(b *document.Block) {
	for _, i := range c.waiting {
		c.out.Slots[i].Before = b.ID
	}
	c.waiting = c.waiting[:0]
	c.out.Doc.Blocks = append(c.out.Doc.Blocks, b)
}

func (c *comparer) slot(s ComparedSlot) {
	c.waiting = append(c.waiting, len(c.out.Slots))
	c.out.Slots = append(c.out.Slots, s)
}

func (c *comparer) place(p Place) {
	c.out.Places = append(c.out.Places, p)
	c.whole = false
}

func (c *comparer) note(id, note string) {
	if note == "" {
		return
	}
	if c.out.Changes.Notes == nil {
		c.out.Changes.Notes = make(map[string]string)
	}
	c.out.Changes.Notes[id] = note
}

// unit puts one unit on the page.
func (c *comparer) unit(u comparedUnit) {
	switch u.kind {
	case unitSame:
		c.block(c.stampNew(u))
		c.whole = false
	case unitAdded, unitRemoved:
		b, kind := c.stampNew(u), ChangeAdded
		if u.kind == unitRemoved {
			b, kind = c.stampOld(u), ChangeRemoved
		}
		if emptyParagraph(b) {
			// Blank lines that came or went are not worth stopping at.
			if kind == ChangeAdded {
				c.block(b)
			}
			return
		}
		c.block(b)
		c.markWhole(b, kind)
		if c.whole {
			last := &c.out.Places[len(c.out.Places)-1]
			last.Blocks = append(last.Blocks, b.ID)
			return
		}
		c.place(Place{Blocks: []string{b.ID}})
		c.whole = true
	case unitChanged:
		c.changed(u)
	}
}

func (c *comparer) stampNew(u comparedUnit) *document.Block {
	if u.new == nil {
		return nil
	}
	b := stamp(u.new.Clone(), "n"+strconv.Itoa(u.ni))
	if b.Kind == "numbered" {
		b.Start = c.newNumbers[u.ni]
	}
	return b
}

func (c *comparer) stampOld(u comparedUnit) *document.Block {
	b := stamp(u.old.Clone(), "o"+strconv.Itoa(u.oi))
	if b.Kind == "numbered" {
		b.Start = c.oldNumbers[u.oi]
	}
	return b
}

// stamp gives b and everything in it IDs that are the same each time the two
// versions are compared, and unfolds it, so that no change hides.
func stamp(b *document.Block, id string) *document.Block {
	b.ID, b.Folded, b.Comments = id, false, nil
	for i, child := range b.Children {
		stamp(child, id+"/"+strconv.Itoa(i))
	}
	return b
}

// markWhole marks b as added or removed, with everything in it.
func (c *comparer) markWhole(b *document.Block, kind ChangeKind) {
	if b.Kind != "columns" && b.Kind != "column" {
		c.out.Changes.Blocks = append(c.out.Changes.Blocks, ChangeBlock{BlockID: b.ID, Kind: kind})
		c.markInside(b, kind)
		return
	}
	for _, child := range b.Children {
		c.markWhole(child, kind)
	}
}

// markInside marks what covers the color behind it in a quote or callout that
// has a mark.
func (c *comparer) markInside(b *document.Block, kind ChangeKind) {
	for _, child := range b.Children {
		if isNormalCodeBlock(child) || child.Kind == "table" || child.Kind == "callout" {
			c.out.Changes.Blocks = append(c.out.Changes.Blocks, ChangeBlock{BlockID: child.ID, Kind: kind})
		}
		c.markInside(child, kind)
	}
}

// changed puts a block that is in both versions on the page.
func (c *comparer) changed(u comparedUnit) {
	id := "n" + strconv.Itoa(u.ni)
	place := Place{Blocks: []string{id}}
	family := comparedFamily(u.new)
	if family == "image" && u.old.URL != u.new.URL {
		c.pair(u, c.caption(u.old, u.new, "caption:"+id))
		return
	}
	b, notes := c.nestedChanged(u.old, u.new, id)
	if b == nil && (family == "math" || family == "diagram") {
		c.pair(u, ComparedSlot{})
		return
	}
	if b == nil {
		// The two do not fit into one block after all.
		c.unit(comparedUnit{kind: unitRemoved, old: u.old, oi: u.oi})
		c.unit(comparedUnit{kind: unitAdded, new: u.new, ni: u.ni})
		return
	}
	if b.Kind == "numbered" {
		b.Start = c.newNumbers[u.ni]
	}
	c.block(b)
	if len(notes) > 0 {
		key := "note:" + id
		c.slot(ComparedSlot{Key: key, Note: joinNotes(notes)})
		place.Slots = []string{key}
	}
	c.place(place)
}

// pair shows the old and the new block side by side.
func (c *comparer) pair(u comparedUnit, s ComparedSlot) {
	id := "n" + strconv.Itoa(u.ni)
	s.Key = "pair:" + id
	s.Old, s.New = c.stampOld(u), c.stampNew(u)
	c.slot(s)
	place := Place{Slots: []string{s.Key}}
	if notes := indentNotes(u.old, u.new); len(notes) > 0 {
		c.slot(ComparedSlot{Key: "note:" + id, Note: joinNotes(notes)})
		place.Slots = append(place.Slots, "note:"+id)
	}
	c.place(place)
}

// caption is a picture's caption with both versions in it.
func (c *comparer) caption(old, new *document.Block, id string) ComparedSlot {
	if old.Text() == "" && new.Text() == "" {
		return ComparedSlot{}
	}
	runs, spans, _ := mergeRuns(old, new)
	for i := range spans {
		spans[i].BlockID = id
	}
	return ComparedSlot{Caption: &document.Block{ID: id, Kind: "paragraph", Align: "center", Runs: runs}, CaptionSpans: spans}
}

// nestedChanged is a changed block that stays one block, and what to say about
// it when it has no text to say that after. It returns nil when the two
// versions do not fit into one block.
func (c *comparer) nestedChanged(old, new *document.Block, id string) (b *document.Block, notes []string) {
	switch comparedFamily(new) {
	case "code":
		if old.Language != new.Language {
			notes = append(notes, languageLabel(old.Language)+" → "+languageLabel(new.Language))
		}
		b = c.code(old, new, id)
	case "math", "diagram":
		if notes = blockNotes(old, new); old.Text() != new.Text() || len(notes) == 0 {
			return nil, nil
		}
		return stamp(new.Clone(), id), notes
	case "table":
		b, notes = c.table(old, new, id)
	case "columns":
		b, notes = c.columns(old, new, id)
	case "blockquote":
		b = new.Clone()
		b.ID, b.Folded, b.Comments = id, false, nil
		b.Children, notes = c.children(old.Children, new.Children, id)
		return b, mergeNotes(blockNotes(old, new), notes)
	case "database":
		b, notes = stamp(new.Clone(), id), databaseNotes(old, new)
	case "text", "raw", "image":
		return c.text(old, new, id)
	}
	if b == nil {
		return nil, nil
	}
	return b, append(notes, indentNotes(old, new)...)
}

// text is a block of text with both versions in it, and what to say about it
// when nothing is written after its text.
func (c *comparer) text(old, new *document.Block, id string) (b *document.Block, notes []string) {
	b = stamp(new.Clone(), id)
	runs, spans, notes := mergeRuns(old, new)
	b.Runs = runs
	for _, sp := range spans {
		sp.BlockID = id
		c.out.Changes.Spans = append(c.out.Changes.Spans, sp)
	}
	switch b.Kind {
	case "image":
		return b, mergeNotes(append(imageNotes(old, new), indentNotes(old, new)...), notes)
	case "raw":
		return b, append(blockNotes(old, new), notes...)
	}
	c.note(id, joinNotes(append(blockNotes(old, new), notes...)))
	return b, nil
}

// mergeNotes adds to notes those of more that it does not have.
func mergeNotes(notes, more []string) []string {
	for _, note := range more {
		if !slices.Contains(notes, note) {
			notes = append(notes, note)
		}
	}
	return notes
}

func joinNotes(notes []string) string { return strings.Join(notes, i18n.T("、")) }

// children compares the blocks of a container, which show whole: none of them
// is left out, and pictures that changed show one below the other. notes are
// what the blocks cannot say themselves.
func (c *comparer) children(old, new []*document.Block, id string) (out []*document.Block, notes []string) {
	oldNumbers, newNumbers := document.ListNumbers(old), document.ListNumbers(new)
	whole := func(b *document.Block, name string, start int, kind ChangeKind) {
		b = stamp(b.Clone(), id+"/"+name)
		if b.Kind == "numbered" {
			b.Start = start
		}
		if emptyParagraph(b) && kind == ChangeRemoved {
			return
		}
		if !emptyParagraph(b) {
			c.markWhole(b, kind)
		}
		out = append(out, b)
	}
	for _, u := range matchBlocks(old, new) {
		oldName, newName := "o"+strconv.Itoa(u.oi), "n"+strconv.Itoa(u.ni)
		switch u.kind {
		case unitSame:
			b := stamp(u.new.Clone(), id+"/"+newName)
			if b.Kind == "numbered" {
				b.Start = newNumbers[u.ni]
			}
			out = append(out, b)
		case unitAdded:
			whole(u.new, newName, newNumbers[u.ni], ChangeAdded)
		case unitRemoved:
			whole(u.old, oldName, oldNumbers[u.oi], ChangeRemoved)
		case unitChanged:
			var b *document.Block
			var more []string
			if u.old.URL == u.new.URL {
				b, more = c.nestedChanged(u.old, u.new, id+"/"+newName)
			}
			if b == nil {
				whole(u.old, oldName, oldNumbers[u.oi], ChangeRemoved)
				whole(u.new, newName, newNumbers[u.ni], ChangeAdded)
				continue
			}
			if b.Kind == "numbered" {
				b.Start = newNumbers[u.ni]
			}
			out, notes = append(out, b), mergeNotes(notes, more)
		}
	}
	if len(out) == 0 {
		out = append(out, &document.Block{ID: id + "/empty", Kind: "paragraph"})
	}
	return out, notes
}

func (c *comparer) columns(old, new *document.Block, id string) (b *document.Block, notes []string) {
	b = new.Clone()
	b.ID, b.Children = id, nil
	if n, m := len(old.Children), len(new.Children); n != m {
		notes = append(notes, fmt.Sprintf(i18n.T("%d 栏 → %d 栏"), n, m))
	} else if !slices.Equal(old.Widths, new.Widths) {
		notes = append(notes, i18n.T("列宽"))
	}
	for i := range max(len(old.Children), len(new.Children)) {
		column := &document.Block{ID: id + "/" + strconv.Itoa(i), Kind: "column"}
		var before, after []*document.Block
		if i < len(old.Children) {
			before = old.Children[i].Children
		}
		if i < len(new.Children) {
			after = new.Children[i].Children
		}
		var more []string
		column.Children, more = c.children(before, after, column.ID)
		b.Children, notes = append(b.Children, column), mergeNotes(notes, more)
	}
	if len(b.Widths) != len(b.Children) {
		b.Widths = nil
	}
	return b, notes
}

// code is a code block with the lines of both versions.
func (c *comparer) code(old, new *document.Block, id string) *document.Block {
	lines := compareLines(codeLines(old.Text()), codeLines(new.Text()))
	if len(lines) == 0 {
		lines = []comparedLine{{number: 1}}
	}
	if len(lines) > longCode {
		lines = nearChanges(lines, codeContext)
	}
	b := new.Clone()
	stamp(b, id)
	c.codeText(b, lines)
	return b
}

// codeText fills b with lines, and marks and numbers them.
func (c *comparer) codeText(b *document.Block, lines []comparedLine) {
	var text strings.Builder
	numbers := make([]int, len(lines))
	at := 0
	for i, l := range lines {
		if i > 0 {
			text.WriteByte('\n')
			at++
		}
		for _, sp := range l.spans {
			sp.BlockID, sp.Start, sp.End = b.ID, sp.Start+at, sp.End+at
			c.out.Changes.Spans = append(c.out.Changes.Spans, sp)
		}
		text.WriteString(l.text)
		at += document.Len(l.text)
		numbers[i] = l.number
	}
	for i := 0; i < len(lines); {
		end := i + 1
		for end < len(lines) && lines[end].kind == lines[i].kind {
			end++
		}
		if kind := lines[i].kind; kind != unitSame {
			mark := ChangeBlock{BlockID: b.ID, Target: ChangeCodeLines, LineStart: i, LineEnd: end}
			if kind == unitRemoved {
				mark.Kind = ChangeRemoved
			}
			c.out.Changes.Blocks = append(c.out.Changes.Blocks, mark)
		}
		i = end
	}
	b.Runs = []document.Run{{Text: text.String()}}
	if c.out.Changes.CodeNumbers == nil {
		c.out.Changes.CodeNumbers = make(map[string][]int)
	}
	c.out.Changes.CodeNumbers[b.ID] = numbers
}

// codeLines are the lines of a code block. An empty one has none that could
// come or go.
func codeLines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// comparedLine is a line of either version. number is its number there, 0 for
// a line that stands for others.
type comparedLine struct {
	kind   unitKind
	text   string
	number int
	spans  []ChangeSpan
}

// compareLines puts the lines of both versions in order, the removed ones of a
// change before the added ones, and marks what changed inside them.
func compareLines(old, new []string) []comparedLine {
	var out []comparedLine
	i, j := 0, 0
	changed := func(i1, j1 int) {
		at := len(out)
		for k := i; k < i1; k++ {
			out = append(out, comparedLine{kind: unitRemoved, text: old[k], number: k + 1})
		}
		for k := j; k < j1; k++ {
			out = append(out, comparedLine{kind: unitAdded, text: new[k], number: k + 1})
		}
		for k := range min(i1-i, j1-j) {
			before, after := &out[at+k], &out[at+i1-i+k]
			a, b := plainTokens(before.text), plainTokens(after.text)
			edits := editTokens(a, b)
			if commonShare(a, b, edits) < sameText {
				continue
			}
			for _, e := range edits {
				if e.same {
					continue
				}
				if from, to := tokenRange(a, e.a0, e.a1); to > from {
					before.spans = append(before.spans, ChangeSpan{Start: from, End: to, Kind: ChangeRemoved})
				}
				if from, to := tokenRange(b, e.b0, e.b1); to > from {
					after.spans = append(after.spans, ChangeSpan{Start: from, End: to, Kind: ChangeAdded})
				}
			}
		}
	}
	for _, p := range align(old, new) {
		changed(p[0], p[1])
		out = append(out, comparedLine{text: new[p[1]], number: p[1] + 1})
		i, j = p[0]+1, p[1]+1
	}
	changed(len(old), len(new))
	return out
}

// nearLines tells which lines are within context lines of a change, or that
// all are when none has changed.
func nearLines(lines []comparedLine, context int) []bool {
	if !slices.ContainsFunc(lines, func(l comparedLine) bool { return l.kind != unitSame }) {
		return slices.Repeat([]bool{true}, len(lines))
	}
	near := make([]bool, len(lines))
	for i, l := range lines {
		if l.kind == unitSame {
			continue
		}
		for k := max(0, i-context); k <= min(len(lines)-1, i+context); k++ {
			near[k] = true
		}
	}
	return near
}

// nearChanges leaves out lines far from any change, with a line in their place.
func nearChanges(lines []comparedLine, context int) []comparedLine {
	near := nearLines(lines, context)
	var out []comparedLine
	for i := 0; i < len(lines); i++ {
		if near[i] {
			out = append(out, lines[i])
			continue
		}
		end := i
		for end < len(lines) && !near[end] {
			end++
		}
		if end-i < minFold {
			out = append(out, lines[i:end]...)
		} else {
			out = append(out, comparedLine{text: "⋯"})
		}
		i = end - 1
	}
	return out
}

// CompareLines compares two versions of a file by its lines, for files whose
// own view cannot show changes. name heads each stretch of lines shown.
func CompareLines(old, new, name string, o CompareOptions) *Comparison {
	return pageOfLines(compareLines(textLines(old), textLines(new)), name, o)
}

// FileLanguage is the language of a code block that shows the lines of the
// file name, which heads the block. A name that means a drawing in a document
// is written as a path: it is the lines that show.
func FileLanguage(name string) string {
	if !isNormalCodeBlock(&document.Block{Kind: "code", Language: name}) {
		return "./" + name
	}
	return name
}

func pageOfLines(lines []comparedLine, name string, o CompareOptions) *Comparison {
	c := &comparer{out: &Comparison{Doc: document.New()}}
	c.out.again = func(o CompareOptions) *Comparison { return pageOfLines(lines, name, o) }
	c.out.Doc.Blocks = nil
	near := nearLines(lines, 1)
	card := func(from, to int) {
		b := &document.Block{ID: "l" + strconv.Itoa(from), Kind: "code", Language: FileLanguage(name)}
		c.codeText(b, lines[from:to])
		c.block(b)
		if slices.ContainsFunc(lines[from:to], func(l comparedLine) bool { return l.kind != unitSame }) {
			c.place(Place{Blocks: []string{b.ID}})
		}
	}
	from := 0
	for i := 0; i < len(lines); i++ {
		if near[i] {
			continue
		}
		end := i
		for end < len(lines) && !near[end] {
			end++
		}
		key := "fold:l" + strconv.Itoa(i)
		if end-i >= minFold && !o.Open[key] {
			if i > from {
				card(from, i)
			}
			c.slot(ComparedSlot{Key: key, Hidden: end - i, Lines: true})
			from = end
		}
		i = end - 1
	}
	if from < len(lines) {
		card(from, len(lines))
	}
	return c.finish()
}

func textLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// shownUnits tells which units show. The rest are unchanged and stand far from
// any change; a row takes their place.
func shownUnits(units []comparedUnit, pageChanged bool) []bool {
	keep := make([]bool, len(units))
	changed := pageChanged
	show := func(i int) {
		if i >= 0 && i < len(units) {
			keep[i] = true
		}
	}
	for i, u := range units {
		if u.kind == unitSame || u.kind != unitChanged && emptyParagraph(u.block()) {
			continue // blank lines that came or went are no change to show
		}
		changed = true
		keep[i] = true
		before := i - 1
		for before > 0 && emptyParagraph(units[before].block()) {
			before--
		}
		show(before)
		after := i + 1
		for after < len(units) && emptyParagraph(units[after].block()) {
			after++
		}
		if after < len(units) && units[after].block().Kind != "heading" {
			show(after)
		}
		indent := units[i].block().Indent
		for k := i - 1; k >= 0; k-- {
			b := units[k].block()
			if b.Kind == "heading" {
				keep[k] = true
				break
			}
			if b.Indent < indent {
				keep[k], indent = true, b.Indent
			}
		}
	}
	if !changed {
		for i := range keep {
			keep[i] = true
		}
		return keep
	}
	if len(units) > 0 && units[0].block().Kind == "heading" && units[0].block().Level <= 1 {
		keep[0] = true
	}
	for i := 0; i < len(units); i++ {
		if keep[i] {
			continue
		}
		end, count := i, 0
		for ; end < len(units) && !keep[end]; end++ {
			if !emptyParagraph(units[end].block()) {
				count++
			}
		}
		if count < minFold {
			for k := i; k < end; k++ {
				keep[k] = true
			}
		}
		i = end - 1
	}
	return keep
}

func emptyParagraph(b *document.Block) bool {
	return b != nil && b.Kind == "paragraph" && len(b.Children) == 0 && strings.TrimSpace(b.Text()) == ""
}

// alike returns two versions of a block with the text in the same place: a
// quote or callout of one paragraph is its text, and one of several has them
// inside.
func alike(old, new *document.Block) (*document.Block, *document.Block) {
	if old.IsQuoteContainer() == new.IsQuoteContainer() {
		return old, new
	}
	open := func(b *document.Block) *document.Block {
		if b.IsQuoteContainer() || b.Kind != "quote" && b.Kind != "callout" {
			return b
		}
		text, out := b.Clone(), b.Clone()
		text.Kind, text.Color, text.Emoji, text.Indent, text.Align, text.Background = "paragraph", "", "", 0, "", ""
		out.Runs, out.Comments, out.Children = nil, nil, []*document.Block{text}
		if out.Kind == "quote" {
			out.Kind = "blockquote"
		}
		return out
	}
	return open(old), open(new)
}

// comparedFamily names the blocks that one block can stand for both versions of.
func comparedFamily(b *document.Block) string {
	switch {
	case b.IsQuoteContainer():
		return "blockquote"
	case isDatabaseBlock(b):
		return "database"
	case isAtomicVisualBlock(b):
		return "embed"
	case isMermaidBlock(b):
		return "diagram"
	}
	switch b.Kind {
	case "code", "image", "table", "math", "columns", "rule", "raw":
		return b.Kind
	}
	return "text"
}

// blockKey is the same for two blocks that look the same, but for the number of
// a list item.
func blockKey(b *document.Block) string {
	var strip func(*document.Block)
	strip = func(b *document.Block) {
		b.ID, b.Folded, b.Comments = "", false, nil
		b.Runs = document.Compact(b.Runs)
		if len(b.Runs) == 1 && b.Runs[0].Text == "" {
			b.Runs = nil
		}
		for _, child := range b.Children {
			strip(child)
		}
	}
	b = b.Clone()
	strip(b)
	if b.Kind == "numbered" {
		b.Start = 0 // see sameNumbers
	}
	key, _ := json.Marshal(b)
	return string(key)
}

// matchBlocks puts the blocks of both versions in one order.
func matchBlocks(old, new []*document.Block) []comparedUnit {
	keys := func(blocks []*document.Block) []string {
		out := make([]string, len(blocks))
		for i, b := range blocks {
			out[i] = blockKey(b)
		}
		return out
	}
	var out []comparedUnit
	i, j := 0, 0
	for _, p := range align(keys(old), keys(new)) {
		out = append(out, matchChanged(old, new, i, p[0], j, p[1])...)
		out = append(out, comparedUnit{old: old[p[0]], new: new[p[1]], oi: p[0], ni: p[1]})
		i, j = p[0]+1, p[1]+1
	}
	out = append(out, matchChanged(old, new, i, len(old), j, len(new))...)
	sameNumbers(old, new, out)
	return out
}

// sameNumbers looks at the items of lists that begin anew at a number in one
// version only. That alone is no change: a paragraph above an item makes it
// say its number, which it had without saying so before.
func sameNumbers(old, new []*document.Block, units []comparedUnit) {
	var numbers [2][]int
	for i := range units {
		u := &units[i]
		if u.old == nil || u.new == nil || u.old.Kind != "numbered" || u.new.Kind != "numbered" || u.old.Start == u.new.Start {
			continue
		}
		if numbers[0] == nil {
			numbers = [2][]int{document.ListNumbers(old), document.ListNumbers(new)}
		}
		before, after := numbers[0][u.oi], numbers[1][u.ni]
		goesOn := func(blocks []*document.Block, i, number int) bool {
			last, _ := document.PreviousListNumber(blocks, i)
			return number == last+1
		}
		if before == after || goesOn(old, u.oi, before) && goesOn(new, u.ni, after) {
			same := *u.old
			same.Start = u.new.Start
			u.old = &same
		} else {
			u.kind = unitChanged
		}
	}
}

// matchChanged finds, among blocks that differ, those that are two versions of
// the same one.
func matchChanged(old, new []*document.Block, i0, i1, j0, j1 int) []comparedUnit {
	var out []comparedUnit
	i, j := i0, j0
	rest := func(iEnd, jEnd int) {
		for ; i < iEnd; i++ {
			out = append(out, comparedUnit{kind: unitRemoved, old: old[i], oi: i})
		}
		for ; j < jEnd; j++ {
			out = append(out, comparedUnit{kind: unitAdded, new: new[j], ni: j})
		}
	}
	if i0 == i1 || j0 == j1 {
		rest(i1, j1)
		return out
	}
	a, b := pairedBlocks(old[i0:i1]), pairedBlocks(new[j0:j1])
	for _, p := range bestPairs(len(a), len(b),
		func(i, j int) float32 { return a[i].likeness(b[j]) },
		func(i, j int) (bool, int) { return a[i].readsAs(b[j]) }) {
		rest(i0+p[0], j0+p[1])
		before, after := alike(old[i], new[j])
		out = append(out, comparedUnit{kind: unitChanged, old: before, new: after, oi: i, ni: j})
		i, j = i+1, j+1
	}
	rest(i1, j1)
	return out
}

// bestPairs picks pairs in order so that their likeness adds up to the most. A
// likeness of 0 is no pair. Nor is a pair that is likely but does not fit; as
// that takes long to find out, fits is only asked about pairs that would be
// picked, says how much work it was, and is not asked for ever.
func bestPairs(n, m int, likeness func(i, j int) float32, fits func(i, j int) (ok bool, work int)) [][2]int {
	if n == 0 || m == 0 {
		return nil
	}
	if n*m > 250_000 && n > 1 && m > 1 {
		// Too many to compare each with each: those in the first half of one
		// have their pairs in the first half of the other.
		n1, m1 := n/2, m/2
		out := bestPairs(n1, m1, likeness, fits)
		for _, p := range bestPairs(n-n1, m-m1,
			func(i, j int) float32 { return likeness(n1+i, m1+j) },
			func(i, j int) (bool, int) { return fits(n1+i, m1+j) }) {
			out = append(out, [2]int{n1 + p[0], m1 + p[1]})
		}
		return out
	}
	like := make([]float32, n*m)
	for i := range n {
		for j := range m {
			like[i*m+j] = likeness(i, j)
		}
	}
	best := make([]float32, (n+1)*(m+1))
	at := func(i, j int) int { return i*(m+1) + j }
	pick := func() (out [][2]int) {
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				best[at(i, j)] = max(best[at(i+1, j)], best[at(i, j+1)])
				if l := like[i*m+j]; l > 0 {
					best[at(i, j)] = max(best[at(i, j)], l+best[at(i+1, j+1)])
				}
			}
		}
		for i, j := 0, 0; i < n && j < m; {
			l := like[i*m+j]
			switch {
			case l > 0 && best[at(i, j)] == l+best[at(i+1, j+1)]:
				out = append(out, [2]int{i, j})
				i, j = i+1, j+1
			case best[at(i, j)] == best[at(i+1, j)]:
				i++
			default:
				j++
			}
		}
		return out
	}
	fit := make([]bool, n*m)
	for done := 0; ; done += n * m {
		pairs := pick()
		picked := len(pairs)
		pairs = slices.DeleteFunc(pairs, func(p [2]int) bool {
			at := p[0]*m + p[1]
			if !fit[at] {
				ok, work := fits(p[0], p[1])
				done += work
				if !ok {
					like[at] = 0
				}
				fit[at] = ok
			}
			return !fit[at]
		})
		if len(pairs) == picked || done > 100_000_000 {
			return pairs
		}
	}
}

// pairedBlock is a block that may be a version of another one.
type pairedBlock struct {
	*document.Block
	family string
	words  words
	tokens []textToken
}

func pairedBlocks(blocks []*document.Block) []*pairedBlock {
	out := make([]*pairedBlock, len(blocks))
	for i, b := range blocks {
		out[i] = &pairedBlock{Block: b, family: comparedFamily(b), words: wordsOf(allText(b))}
	}
	return out
}

// likeness is how much of two blocks may be the same, 0 when they are not two
// versions of one block.
func (a *pairedBlock) likeness(b *pairedBlock) float32 {
	family := a.family
	if a.IsQuoteContainer() != b.IsQuoteContainer() {
		x, y := alike(a.Block, b.Block)
		if family = comparedFamily(x); family != comparedFamily(y) {
			return 0
		}
	} else if family != b.family {
		return 0
	}
	switch family {
	case "rule", "embed":
		return 0
	case "database":
		x, _, _ := ParseDatabaseEmbed(a.Text())
		y, _, _ := ParseDatabaseEmbed(b.Text())
		if x.Target == y.Target {
			return 1
		}
		return 0
	case "image":
		if a.URL == b.URL || a.Text() != "" && a.Text() == b.Text() {
			return 1
		}
		return .35
	case "math", "diagram", "columns":
		return .35 + .65*a.words.likeness(b.words)
	case "table", "blockquote", "code":
		if l := a.words.likeness(b.words); l >= .2 {
			return l
		}
		if family == "code" && (a.Text() == "" || b.Text() == "") {
			return .2 // its first lines, or none any more
		}
		return 0
	}
	if a.Text() == b.Text() {
		return 1.05
	}
	l := a.words.likeness(b.words)
	if l < sameText {
		return 0
	}
	if a.Kind == b.Kind {
		l += .05
	}
	return l
}

// readsAs reports whether two blocks have so much in common that one of both
// versions reads well, and how much work it was to find out.
func (a *pairedBlock) readsAs(b *pairedBlock) (ok bool, work int) {
	if a.family != "text" || b.family != "text" || a.Text() == b.Text() {
		return true, 0
	}
	for _, p := range []*pairedBlock{a, b} {
		if p.tokens == nil {
			p.tokens = blockTokens(p.Block)
		}
	}
	return commonShare(a.tokens, b.tokens, editTokens(a.tokens, b.tokens)) >= sameText, len(a.tokens) * len(b.tokens)
}

func allText(b *document.Block) string {
	var out strings.Builder
	var walk func(*document.Block)
	walk = func(b *document.Block) {
		out.WriteString(b.Text())
		out.WriteByte('\n')
		for _, child := range b.Children {
			walk(child)
		}
	}
	walk(b)
	return out.String()
}

// words are the words of a text in any order, each once with the length of all
// that are the same.
type words struct {
	each  []wordLength
	total int
}

type wordLength struct {
	hash   uint64
	length int
}

func wordsOf(text string) words {
	var w words
	for _, t := range plainTokens(text) {
		if strings.TrimSpace(t.text) != "" {
			w.each = append(w.each, wordLength{fnvMixString(14695981039346656037, t.text), t.size()})
			w.total += t.size()
		}
	}
	slices.SortFunc(w.each, func(a, b wordLength) int { return cmp.Compare(a.hash, b.hash) })
	n := 0
	for _, e := range w.each {
		if n > 0 && w.each[n-1].hash == e.hash {
			w.each[n-1].length += e.length
		} else {
			w.each[n] = e
			n++
		}
	}
	w.each = w.each[:n]
	return w
}

// likeness is the share of words two texts have in common.
func (w words) likeness(other words) float32 {
	if w.total+other.total == 0 {
		return 1
	}
	common := 0
	for a, b := w.each, other.each; len(a) > 0 && len(b) > 0; {
		switch {
		case a[0].hash < b[0].hash:
			a = a[1:]
		case a[0].hash > b[0].hash:
			b = b[1:]
		default:
			common += min(a[0].length, b[0].length)
			a, b = a[1:], b[1:]
		}
	}
	return 2 * float32(common) / float32(w.total+other.total)
}

// PageChanges lists what changed about the page itself.
func PageChanges(old, new *document.Document) []PageChange {
	var out []PageChange
	none := i18n.T("无")
	add := func(name, before, after string) {
		if before == "" {
			before = none
		}
		if after == "" {
			after = none
		}
		if before != after {
			out = append(out, PageChange{name, before, after})
		}
	}
	cover := func(cover string) string {
		if cover == "" {
			return ""
		}
		if name, ok := strings.CutPrefix(cover, "gradient:"); ok {
			return coverName(name)
		}
		if imageName(old.Cover) == imageName(new.Cover) {
			return cover // the same name in another folder
		}
		return imageName(cover)
	}
	percent := func(part float64) string { return strconv.Itoa(int(math.Round(part*100))) + "%" }
	goal := func(words int) string {
		if words == 0 {
			return ""
		}
		return fmt.Sprintf(i18n.T("%d 字"), words)
	}
	numbering := func(on bool) string {
		if on {
			return i18n.T("已开启")
		}
		return i18n.T("已关闭")
	}
	add(i18n.T("页面图标"), old.Icon, new.Icon)
	if old.Cover != new.Cover {
		add(i18n.T("封面"), cover(old.Cover), cover(new.Cover))
	} else {
		add(i18n.T("封面位置"), percent(old.CoverY), percent(new.CoverY))
	}
	add(i18n.T("字数目标"), goal(old.Goal), goal(new.Goal))
	add(i18n.T("标题编号"), numbering(old.HeadingNumbering), numbering(new.HeadingNumbering))
	add(i18n.T("列表编号"), numbering(old.ListNumbering), numbering(new.ListNumbering))
	return out
}

// blockNotes says what changed about a block of text besides its text.
func blockNotes(old, new *document.Block) []string {
	var out []string
	if a, b := blockLabel(old), blockLabel(new); a != b {
		out = append(out, a+" → "+b)
	}
	if old.Kind == "task" && new.Kind == "task" && old.Checked != new.Checked {
		if new.Checked {
			out = append(out, i18n.T("已勾选"))
		} else {
			out = append(out, i18n.T("取消勾选"))
		}
	}
	out = append(out, indentNotes(old, new)...)
	if old.Kind == "numbered" && new.Kind == "numbered" && old.Start != new.Start {
		out = append(out, i18n.T("起始编号"))
	}
	if old.Kind == "footnote" && new.Kind == "footnote" && old.NoteLabel != new.NoteLabel {
		out = append(out, "[^"+old.NoteLabel+"] → [^"+new.NoteLabel+"]")
	}
	if old.Align != new.Align || old.VAlign != new.VAlign {
		out = append(out, i18n.T("对齐方式"))
	}
	if old.Background != new.Background {
		out = append(out, i18n.T("背景颜色"))
	}
	if old.ColSpan != new.ColSpan || old.RowSpan != new.RowSpan {
		out = append(out, i18n.T("合并的单元格"))
	}
	if old.Kind == "callout" && new.Kind == "callout" {
		if old.Color != new.Color {
			out = append(out, i18n.T("高亮块颜色"))
		}
		if old.Emoji != new.Emoji {
			out = append(out, i18n.T("图标"))
		}
	}
	return out
}

// indentNotes says whether a block moved into or out of what holds it.
func indentNotes(old, new *document.Block) []string {
	switch {
	case old.Indent < new.Indent:
		return []string{i18n.T("增加缩进")}
	case old.Indent > new.Indent:
		return []string{i18n.T("减少缩进")}
	}
	return nil
}

// databaseNotes says what changed about where a database is shown. Its records
// are not in the document, which has only a table of them for other programs.
func databaseNotes(old, new *document.Block) []string {
	a, before, _ := ParseDatabaseEmbed(old.Text())
	b, after, _ := ParseDatabaseEmbed(new.Text())
	var out []string
	if a.ViewID != b.ViewID {
		out = append(out, i18n.T("视图"))
	}
	if a.Height != b.Height {
		out = append(out, i18n.T("高度"))
	}
	if len(out) == 0 && before != after {
		out = append(out, i18n.T("快照"))
	}
	return out
}

func imageNotes(old, new *document.Block) []string {
	var out []string
	if old.ImageWidth != new.ImageWidth || old.ImageHeight != new.ImageHeight {
		out = append(out, i18n.T("图片大小"))
	}
	if old.Align != new.Align {
		out = append(out, i18n.T("对齐方式"))
	}
	return out
}
