package editor

import (
	"encoding/json"
	"fmt"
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
}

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
	c := &comparer{out: &Comparison{Doc: document.New()}}
	c.out.Doc.Blocks = nil
	if old == nil || new == nil {
		c.one(old, new)
		return c.finish()
	}
	page := c.out.Doc
	page.Icon, page.Cover, page.CoverY, page.Goal = new.Icon, new.Cover, new.CoverY, new.Goal
	page.HeadingNumbering, page.ListNumbering = new.HeadingNumbering, new.ListNumbering
	c.oldNumbers, c.newNumbers = document.ListNumbers(old.Blocks), document.ListNumbers(new.Blocks)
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
	units := matchBlocks(old.Blocks, new.Blocks)
	keep := shownUnits(units, len(c.out.Places) > 0)
	for i := 0; i < len(units); i++ {
		if keep[i] {
			c.unit(units[i])
			continue
		}
		end, hidden := i, 0
		for ; end < len(units) && !keep[end]; end++ {
			if !emptyParagraph(units[end].new) {
				hidden++
			}
		}
		key := "fold:n" + strconv.Itoa(units[i].ni)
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
		return
	}
	for _, child := range b.Children {
		c.markWhole(child, kind)
	}
}

// changed puts a block that is in both versions on the page.
func (c *comparer) changed(u comparedUnit) {
	id := "n" + strconv.Itoa(u.ni)
	place := Place{Blocks: []string{id}}
	note := ""
	switch comparedFamily(u.new) {
	case "image":
		if u.old.URL != u.new.URL {
			c.pair(u, c.caption(u.old, u.new, "caption:"+id))
			return
		}
		b, _ := c.text(u.old, u.new, id)
		c.block(b)
		note = imageNote(u.old, u.new)
	case "math", "diagram":
		c.pair(u, ComparedSlot{})
		return
	default:
		blocks, text := c.nestedChanged(u.old, u.new, id)
		if len(blocks) == 0 {
			// The two do not fit into one block after all.
			c.unit(comparedUnit{kind: unitRemoved, old: u.old, oi: u.oi})
			c.unit(comparedUnit{kind: unitAdded, new: u.new, ni: u.ni})
			return
		}
		c.block(blocks[0])
		note = text
	}
	if note != "" {
		key := "note:" + id
		c.slot(ComparedSlot{Key: key, Note: note})
		place.Slots = []string{key}
	}
	c.place(place)
}

// pair shows the old and the new block side by side.
func (c *comparer) pair(u comparedUnit, s ComparedSlot) {
	s.Key = "pair:n" + strconv.Itoa(u.ni)
	s.Old, s.New = c.stampOld(u), c.stampNew(u)
	c.slot(s)
	c.place(Place{Slots: []string{s.Key}})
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
// it when it has no text to say that after. It returns nothing when the two
// versions do not fit into one block.
func (c *comparer) nestedChanged(old, new *document.Block, id string) (blocks []*document.Block, note string) {
	switch comparedFamily(new) {
	case "code":
		b := c.code(old, new, id)
		if old.Language != new.Language {
			note = languageLabel(old.Language) + " → " + languageLabel(new.Language)
		}
		return []*document.Block{b}, note
	case "table":
		b, text, ok := c.table(old, new, id)
		if !ok {
			return nil, ""
		}
		return []*document.Block{b}, text
	case "columns":
		return []*document.Block{c.columns(old, new, id)}, ""
	case "blockquote":
		b := new.Clone()
		b.ID, b.Folded, b.Comments = id, false, nil
		b.Children = c.children(old.Children, new.Children, id)
		return []*document.Block{b}, strings.Join(blockNotes(old, new), i18n.T("、"))
	case "text", "raw", "image":
		b, _ := c.text(old, new, id)
		return []*document.Block{b}, ""
	}
	return nil, ""
}

// text is a block of text with both versions in it.
func (c *comparer) text(old, new *document.Block, id string) (*document.Block, bool) {
	b := new.Clone()
	stamp(b, id)
	runs, spans, notes := mergeRuns(old, new)
	b.Runs = runs
	for _, sp := range spans {
		sp.BlockID = id
		c.out.Changes.Spans = append(c.out.Changes.Spans, sp)
	}
	if b.Kind != "image" {
		c.note(id, strings.Join(append(blockNotes(old, new), notes...), i18n.T("、")))
	}
	return b, len(spans) > 0
}

// children compares the blocks of a container, which show whole: none of them
// is left out, and pictures that changed show one below the other.
func (c *comparer) children(old, new []*document.Block, id string) []*document.Block {
	var out []*document.Block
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
			var blocks []*document.Block
			if u.old.URL == u.new.URL {
				blocks, _ = c.nestedChanged(u.old, u.new, id+"/"+newName)
			}
			if len(blocks) == 0 {
				whole(u.old, oldName, oldNumbers[u.oi], ChangeRemoved)
				whole(u.new, newName, newNumbers[u.ni], ChangeAdded)
				continue
			}
			if blocks[0].Kind == "numbered" {
				blocks[0].Start = newNumbers[u.ni]
			}
			out = append(out, blocks...)
		}
	}
	if len(out) == 0 {
		out = append(out, &document.Block{ID: id + "/empty", Kind: "paragraph"})
	}
	return out
}

func (c *comparer) columns(old, new *document.Block, id string) *document.Block {
	b := new.Clone()
	b.ID, b.Children = id, nil
	for i := range max(len(old.Children), len(new.Children)) {
		column := &document.Block{ID: id + "/" + strconv.Itoa(i), Kind: "column"}
		var before, after []*document.Block
		if i < len(old.Children) {
			before = old.Children[i].Children
		}
		if i < len(new.Children) {
			after = new.Children[i].Children
		}
		column.Children = c.children(before, after, column.ID)
		b.Children = append(b.Children, column)
	}
	if len(b.Widths) != len(b.Children) {
		b.Widths = nil
	}
	return b
}

// code is a code block with the lines of both versions.
func (c *comparer) code(old, new *document.Block, id string) *document.Block {
	lines := compareLines(codeLines(old.Text()), codeLines(new.Text()))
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

func codeLines(text string) []string { return strings.Split(text, "\n") }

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

// nearLines tells which lines are within context lines of a change.
func nearLines(lines []comparedLine, context int) []bool {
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
	c := &comparer{out: &Comparison{Doc: document.New()}}
	c.out.Doc.Blocks = nil
	lines := compareLines(textLines(old), textLines(new))
	near := nearLines(lines, 1)
	if !slices.Contains(near, true) {
		for i := range near {
			near[i] = true
		}
	}
	card := func(from, to int) {
		b := &document.Block{ID: "l" + strconv.Itoa(from), Kind: "code", Language: name}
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
		if u.kind == unitSame {
			continue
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
	if b.IsQuoteContainer() {
		return "blockquote"
	}
	switch b.Kind {
	case "code":
		if isMermaidBlock(b) {
			return "diagram"
		}
		return "code"
	case "image":
		if isWhiteboardEmbed(b) || isPDFEmbed(b) || isBookEmbed(b) {
			return "embed"
		}
		return "image"
	case "table", "math", "columns", "rule", "raw":
		return b.Kind
	}
	return "text"
}

// blockKey is the same for two blocks that look the same.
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
	return append(out, matchChanged(old, new, i, len(old), j, len(new))...)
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
	for _, p := range bestPairs(i1-i0, j1-j0, func(a, b int) float32 {
		return blockLikeness(old[i0+a], new[j0+b])
	}) {
		rest(i0+p[0], j0+p[1])
		before, after := alike(old[i], new[j])
		out = append(out, comparedUnit{kind: unitChanged, old: before, new: after, oi: i, ni: j})
		i, j = i+1, j+1
	}
	rest(i1, j1)
	return out
}

// bestPairs picks pairs in order so that their likeness adds up to the most. A
// likeness of 0 is no pair.
func bestPairs(n, m int, likeness func(i, j int) float32) [][2]int {
	if n == 0 || m == 0 || n*m > 40_000 {
		return nil
	}
	like := make([]float32, n*m)
	for i := range n {
		for j := range m {
			like[i*m+j] = likeness(i, j)
		}
	}
	best := make([]float32, (n+1)*(m+1))
	at := func(i, j int) int { return i*(m+1) + j }
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			best[at(i, j)] = max(best[at(i+1, j)], best[at(i, j+1)])
			if l := like[i*m+j]; l > 0 {
				best[at(i, j)] = max(best[at(i, j)], l+best[at(i+1, j+1)])
			}
		}
	}
	var out [][2]int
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

// blockLikeness is how much of two blocks is the same, 0 when they are not two
// versions of one block.
func blockLikeness(a, b *document.Block) float32 {
	a, b = alike(a, b)
	family := comparedFamily(a)
	if family != comparedFamily(b) {
		return 0
	}
	switch family {
	case "rule", "embed":
		return 0
	case "image":
		if a.URL == b.URL || a.Text() != "" && a.Text() == b.Text() {
			return 1
		}
		return .35
	case "math", "diagram":
		return .35 + .65*textLikeness(a.Text(), b.Text())
	case "columns":
		return .35 + .65*textLikeness(allText(a), allText(b))
	case "table", "blockquote":
		if l := textLikeness(allText(a), allText(b)); l >= .2 {
			return l
		}
		return 0
	case "code":
		if l := textLikeness(a.Text(), b.Text()); l >= .2 {
			return l
		}
		return 0
	}
	if a.Text() == b.Text() {
		return 1.05
	}
	l := textLikeness(a.Text(), b.Text())
	if l < sameText {
		return 0
	}
	x, y := blockTokens(a), blockTokens(b)
	if commonShare(x, y, editTokens(x, y)) < sameText {
		return 0
	}
	if a.Kind == b.Kind {
		l += .05
	}
	return l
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

// textLikeness is the share of words two texts have in common, in any order.
func textLikeness(a, b string) float32 {
	x, y := plainTokens(a), plainTokens(b)
	count := make(map[string]int, len(x))
	total := 0
	for _, t := range x {
		if strings.TrimSpace(t.text) != "" {
			count[t.text] += t.size()
			total += t.size()
		}
	}
	common := 0
	for _, t := range y {
		if strings.TrimSpace(t.text) == "" {
			continue
		}
		total += t.size()
		if count[t.text] > 0 {
			count[t.text] -= t.size()
			common += t.size()
		}
	}
	if total == 0 {
		return 1
	}
	return 2 * float32(common) / float32(total)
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
		return imageName(cover)
	}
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
	if old.Indent < new.Indent {
		out = append(out, i18n.T("增加缩进"))
	} else if old.Indent > new.Indent {
		out = append(out, i18n.T("减少缩进"))
	}
	if old.Align != new.Align {
		out = append(out, i18n.T("对齐方式"))
	}
	if old.Background != new.Background {
		out = append(out, i18n.T("背景颜色"))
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

func imageNote(old, new *document.Block) string {
	var out []string
	if old.ImageWidth != new.ImageWidth || old.ImageHeight != new.ImageHeight {
		out = append(out, i18n.T("图片大小"))
	}
	if old.Align != new.Align {
		out = append(out, i18n.T("对齐方式"))
	}
	return strings.Join(out, i18n.T("、"))
}
