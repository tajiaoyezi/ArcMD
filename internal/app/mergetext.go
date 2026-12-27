package app

import (
	"cmp"
	"encoding/json"
	"maps"
	"math"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/database"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/merge"
	"github.com/Ciao1019/ArcMD/internal/vault"
)

// mergeText is a text that two sides changed, put together as far as their
// changes do not meet. The rest are its places, where the user has to choose.
type mergeText struct {
	name    string    // of a file that is no document: it shows as lines of code
	texts   [3]string // what it was read from: what both began with, this device's and the other one
	found   [3]string // the same with what changed far away since, as if it had always been there
	parts   []merge.Part
	newline bool // the text ends with one
	places  []*mergePlace
	autos   []*mergeAuto
	autoOf  map[mergeChange]*mergeAuto
}

// mergeKey tells a place, or what was taken without asking, from the others of
// a text. It is the same when the text is read again, as long as there are as
// many that say the same.
type mergeKey struct {
	text    string
	nth, of int
}

func numberKeys(keys []*mergeKey) {
	n := map[string]int{}
	for _, k := range keys {
		n[k.text]++
		k.nth = n[k.text]
	}
	for _, k := range keys {
		k.of = n[k.text]
	}
}

func keyText(parts ...[]string) string {
	var b strings.Builder
	for _, lines := range parts {
		b.WriteString(strings.Join(lines, "\n") + "\x00")
	}
	return b.String()
}

type mergeChoice uint8

const (
	chooseNone mergeChoice = iota
	chooseLocal
	chooseRemote
	chooseBoth
	chooseOwn
)

// mergePlace is where both sides changed the same.
type mergePlace struct {
	part   int
	key    mergeKey        // of all its texts, so that a choice outlives them being read again
	name   string          // the heading it stands under, or what of a database it is about
	page   bool            // it is about the page itself, in the YAML at the top
	before mergeVersion    // what stood there before both changed it
	old    mergeVersion    // before, with what only one side changed about it
	sides  [2]mergeVersion // this device's and the other one
	choice mergeChoice
	own    mergeVersion   // what the user wrote instead
	draft  *editor.Editor // where they write that, used or not
	began  string         // what draft had in it at first, as Markdown
	both   []string       // the lines of both sides once they were put together

	columns bool // it is about columns that one side deleted, and says so in words
}

// writes reports whether the user began to write a text for p.
func (p *mergePlace) writes() bool {
	return p.draft != nil && writesText(p.draft) && editor.ExportMarkdown(p.draft.Committed()) != p.began
}

// wantsOwn reports whether p is to have the text the user wrote, as far as
// they decided.
func (p *mergePlace) wantsOwn() bool {
	return p.choice == chooseOwn || p.choice == chooseNone && p.writes()
}

// shown is the version that shows best what p is about, nil when none has a
// block.
func (p *mergePlace) shown() *mergeVersion {
	all := [...]*mergeVersion{&p.sides[0], &p.sides[1], &p.old}
	for _, source := range [...]bool{false, true} {
		for _, v := range all {
			if len(v.blocks) > 0 && v.source == source {
				return v
			}
		}
	}
	return nil
}

// order is how the texts of the sides follow each other. What stands below an
// item before the place comes first, or it would end up below another one. And
// an item with more of it after the place comes last.
func (p *mergePlace) order() [2]int {
	takes := func(a, b *mergeVersion) bool {
		return len(b.blocks) > 0 && slices.ContainsFunc(a.blocks, func(x *model.Block) bool { return x.Indent < b.blocks[0].Indent })
	}
	a, b := &p.sides[0], &p.sides[1]
	if last, first := takes(a, b), takes(b, a); last && !first || last == first && a.goesOn && !b.goesOn {
		return [2]int{1, 0}
	}
	return [2]int{0, 1}
}

// mergeVersion is what one version of the text has in a place.
type mergeVersion struct {
	lines  []string
	first  int // the number of its first line in the whole text
	blocks []*model.Block
	starts []int               // the numbers its list items begin a list with, 0 to go on counting
	goesOn bool                // what follows the place stands below its last block
	source bool                // it has nothing that shows on a page: its block is the lines themselves
	page   []editor.PageChange // what it says about the page itself, as New, where the sides differ
	marks  editor.Changes      // what is new in it
}

func (v *mergeVersion) add(b *model.Block, id string) {
	v.starts = append(v.starts, b.Start)
	v.blocks = append(v.blocks, stampBlock(b, id))
}

// count numbers the list items of v, which go on from counters.
func (v *mergeVersion) count(counters []int) []int {
	counters = slices.Clone(counters)
	for i, b := range v.blocks {
		if b.Kind == "numbered" {
			b.Start = v.starts[i]
		}
		counters, _ = model.AdvanceListCounters(b, counters)
		if b.Kind == "numbered" {
			b.Start = counters[b.Indent]
		}
	}
	return counters
}

// gone reports whether the version has nothing there.
func (v mergeVersion) gone() bool { return blankLines(v.lines) }

func blankLines(lines []string) bool {
	return !slices.ContainsFunc(lines, func(l string) bool { return strings.TrimSpace(l) != "" })
}

// mergeAuto is what one side changed about a block, or a few in a row, and the
// other did not: it was taken without asking, and can be taken back.
type mergeAuto struct {
	changes []mergeChange // in order
	origin  merge.Origin
	key     mergeKey
	block   string              // the first block it changed; "" when it only took blocks out
	page    []editor.PageChange // what it changed about the page itself
	undone  bool
}

// mergeChange is one of the changes of a part, by its number.
type mergeChange struct{ part, at int }

// apart reports whether nothing is known that both sides began with.
func (m *mergeText) apart() bool { return m.texts[0] == "" }

func (m *mergeText) undone(c mergeChange) bool {
	auto := m.autoOf[c]
	return auto != nil && auto.undone
}

func nothingUndone(mergeChange) bool { return false }

// decided is how many places have a choice.
func (m *mergeText) decided() int {
	n := 0
	for _, p := range m.places {
		if p.choice != chooseNone {
			n++
		}
	}
	return n
}

// newMergeText puts base, local and remote together. A name is that of a file
// that is no document.
func newMergeText(base, local, remote, name string) *mergeText {
	m := &mergeText{name: name, texts: [3]string{base, local, remote}}
	m.found = m.texts
	m.parts, m.newline = mergeParts(name, m.texts)
	var keys []*mergeKey
	for i, part := range m.parts {
		if part.Conflict {
			p := &mergePlace{part: i, key: mergeKey{text: keyText(part.Base, part.Local, part.Remote)}}
			p.old.lines, p.sides[0].lines, p.sides[1].lines = part.Base, part.Local, part.Remote
			m.places, keys = append(m.places, p), append(keys, &p.key)
		}
	}
	m.readPlaces()
	m.readAutos()
	for _, auto := range m.autos {
		keys = append(keys, &auto.key)
	}
	numberKeys(keys)
	return m
}

// fileName is what newMergeText has to know of the file rel.
func fileName(rel string) string {
	if mergesText(rel) {
		return ""
	}
	return path.Base(rel)
}

// mergeParts merges three versions, as newMergeText does.
func mergeParts(name string, texts [3]string) (parts []merge.Part, newline bool) {
	blocks := blockLines
	if name != "" {
		blocks = nil
	}
	parts, newline = merge.Places(texts[0], texts[1], texts[2], blocks)
	if texts[0] != "" {
		if vault.IsDatabase(name) {
			parts = askForColumns(parts)
		}
		return parts, newline
	}
	for i := range parts {
		parts[i].Base, parts[i].Before = nil, nil // what both sides have is not what stood there before
	}
	if vault.IsDatabase(name) {
		parts = askForItems(parts)
	}
	return parts, newline
}

// askForItems makes a place of each of the records, columns and views that
// only one version of a database has, where several follow each other.
func askForItems(parts []merge.Part) []merge.Part {
	var out []merge.Part
	for _, part := range parts {
		local, mine := itemsOf(part.Local)
		remote, theirs := itemsOf(part.Remote)
		if !mine || !theirs || len(local)+len(remote) < 2 {
			out = append(out, part)
			continue
		}
		for _, item := range local {
			out = append(out, merge.Part{Conflict: true, Local: item})
		}
		for _, item := range remote {
			out = append(out, merge.Part{Conflict: true, Remote: item})
		}
	}
	return out
}

// itemsOf cuts lines of the schema of a database into the records, columns or
// views they are. It reports false when they are none.
func itemsOf(lines []string) (items [][]string, ok bool) {
	for from := 0; from < len(lines); {
		size := slices.IndexFunc(lines[from:], func(l string) bool { return strings.HasPrefix(l, lineIndent(lines[from])+"}") })
		if strings.TrimSpace(lines[from]) != "{" || size < 0 {
			return nil, false
		}
		items = append(items, lines[from:from+size+1])
		from += size + 1
	}
	return items, true
}

func lineIndent(line string) string { return line[:len(line)-len(strings.TrimLeft(line, " "))] }

// itemName is the title of the record, or the name of the column or view, that
// line at of a database is about. It is "" for the database itself.
func itemName(lines []string, at int) string {
	for i := at; i >= 0; i-- {
		in := lineIndent(lines[i])
		if in == "" || !strings.HasSuffix(lines[i], "{") || i < at && len(in) >= len(lineIndent(lines[at])) {
			continue
		}
		for _, l := range lines[i+1:] {
			if !strings.HasPrefix(l, in+"  ") {
				break
			}
			for _, field := range []string{`"title": `, `"name": `} {
				var name string
				if value, ok := strings.CutPrefix(l, in+"  "+field); ok && json.Unmarshal([]byte(strings.TrimSuffix(value, ",")), &name) == nil && name != "" {
					return name
				}
			}
		}
		at = i
	}
	return ""
}

// blockLines are the lines of each block of a document. A quote or callout has
// the lines above its text, too, such as the one that tells its color.
func blockLines(text string) []merge.LineRange {
	source, lines := editor.BuildMarkdownSourceMap(text), merge.SplitLines(text)
	var out []merge.LineRange
	end := 0
	for _, sp := range source.BlockLineSpans(source.Document()) {
		from := sp.StartLine
		for end < from && from <= len(lines) && strings.HasPrefix(strings.TrimLeft(lines[from-1], " "), ">") {
			from--
		}
		end = sp.EndLine + 1
		out = append(out, merge.LineRange{From: from, To: end})
	}
	return out
}

// mergeLine is where a line of the text comes from: a line of a part, by a
// name it keeps whatever is decided.
type mergeLine struct {
	part int
	name string
}

// mergeParse is one version of the whole text, and the lines each of its
// blocks stands in, as [start, end).
type mergeParse struct {
	doc     *model.Document
	lines   []string
	from    []mergeLine
	start   []int
	end     []int
	yaml    int                    // how many lines the YAML has, and the blank ones below
	at      map[int][2]int         // the lines of each part
	changes map[mergeChange][2]int // and of what was changed in it
}

// parse puts a version of the whole text together from the lines pick gives
// for each place, and reads it.
func (m *mergeText) parse(pick func(*mergePlace) []string, undone func(mergeChange) bool) mergeParse {
	out := mergeParse{at: map[int][2]int{}, changes: map[mergeChange][2]int{}}
	add := func(part int, name string, line string) {
		out.lines = append(out.lines, line)
		out.from = append(out.from, mergeLine{part, name})
	}
	place := 0
	for i, part := range m.parts {
		first := len(out.lines)
		if part.Conflict {
			for k, line := range pick(m.places[place]) {
				add(i, strconv.Itoa(k), line)
			}
			place++
		} else {
			at := 0
			until := func(end int) {
				for ; at < end; at++ {
					add(i, strconv.Itoa(at), part.Lines[at])
				}
			}
			for n, change := range part.Merged {
				until(change.From)
				c, start := mergeChange{i, n}, len(out.lines)
				if undone(c) {
					for k, line := range change.Base {
						name := strconv.Itoa(change.From + k)
						if change.From+k >= change.To {
							name = strconv.Itoa(change.From) + "+" + strconv.Itoa(k)
						}
						add(i, name, line)
					}
					at = change.To
				} else {
					until(change.To)
				}
				out.changes[c] = [2]int{start, len(out.lines)}
			}
			until(len(part.Lines))
		}
		out.at[i] = [2]int{first, len(out.lines)}
	}
	out.read(m)
	return out
}

func (p *mergeParse) read(m *mergeText) {
	lines := p.lines
	if m.name != "" {
		p.doc = model.New()
		p.doc.Blocks = nil
		for from := 0; from < len(lines); {
			end := from + 1
			for end < len(lines) && p.from[end].part == p.from[from].part {
				end++
			}
			text := strings.Join(lines[from:end], "\n")
			if vault.IsDatabase(m.name) && !m.parts[p.from[from].part].Conflict {
				text = readableLinks(text) // only to look at, unlike what the user may change
			}
			b := model.NewBlock("code", text)
			b.Language = editor.FileLanguage(m.name)
			p.doc.Blocks = append(p.doc.Blocks, b)
			p.start, p.end = append(p.start, from), append(p.end, end)
			from = end
		}
		return
	}
	source := editor.BuildMarkdownSourceMap(merge.JoinLines(lines, m.newline))
	p.doc, p.yaml = source.Document(), merge.FrontMatter(lines)
	for p.yaml > 0 && p.yaml < len(lines) && lines[p.yaml] == "" {
		p.yaml++
	}
	spans := map[string][2]int{}
	for _, sp := range source.BlockLineSpans(p.doc) {
		spans[sp.BlockID] = [2]int{sp.StartLine, sp.EndLine + 1}
	}
	last := [2]int{p.yaml, p.yaml}
	for _, b := range p.doc.Blocks {
		if at, ok := spans[b.ID]; ok && at[0] < len(lines) {
			last = at
		}
		p.start, p.end = append(p.start, last[0]), append(p.end, last[1])
	}
}

// part is the part block i stands in, -1 for an empty text.
func (p *mergeParse) part(i int) int {
	if at := p.start[i]; at < len(p.from) {
		return p.from[at].part
	}
	return -1
}

// blocks are the first and the last block with a line of at, or for no lines
// the one that has those before and after it; -1 for none.
func (p *mergeParse) blocks(at [2]int) (first, last int) {
	first, last = -1, -1
	for i := sort.Search(len(p.end), func(i int) bool { return p.end[i] > at[0] }); i < len(p.start) && p.start[i] < at[1]; i++ {
		if p.start[i] < p.end[i] {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	return first, last
}

// page is what the YAML at the top says with lines in place of those of at.
func (p *mergeParse) page(at [2]int, lines []string) *model.Document {
	return editor.ImportMarkdown(merge.JoinLines(slices.Concat(p.lines[:at[0]], lines, p.lines[at[1]:max(at[1], p.yaml)]), true))
}

// readPlaces reads what each version has in the places, in the context of its
// whole text: numbers go on counting, and links and notes find what they name.
func (m *mergeText) readPlaces() {
	if len(m.places) == 0 {
		return
	}
	placeOf := map[int]*mergePlace{}
	for _, p := range m.places {
		placeOf[p.part] = p
	}
	fill := func(prefix string, of func(*mergePlace) *mergeVersion) mergeParse {
		whole := m.parse(func(p *mergePlace) []string { return of(p).lines }, nothingUndone)
		heading := ""
		for i, b := range whole.doc.Blocks {
			if b.Kind == "heading" {
				heading = b.VisibleText()
			}
			p := placeOf[whole.part(i)]
			if i > 0 && b.Indent > whole.doc.Blocks[i-1].Indent {
				if before := placeOf[whole.part(i-1)]; before != nil && before != p {
					of(before).goesOn = true
				}
			}
			if p == nil {
				continue
			}
			v := of(p)
			if len(v.blocks) == 0 && prefix != "o" && p.name == "" {
				p.name = heading
			}
			v.add(b, prefix+strconv.Itoa(len(v.blocks)))
		}
		for _, p := range m.places {
			at := whole.at[p.part]
			if v := of(p); len(v.blocks) == 0 && !v.gone() && at[1] > whole.yaml {
				// Where a link leads and the like: the page does not show it.
				v.source = true
				v.add(model.NewBlock("code", strings.Trim(strings.Join(v.lines, "\n"), "\n")), prefix+"0")
				if p.name == "" {
					p.name = whole.heading(at[0])
				}
			}
		}
		return whole
	}
	local := fill("a", func(p *mergePlace) *mergeVersion { return &p.sides[0] })
	remote := fill("b", func(p *mergePlace) *mergeVersion { return &p.sides[1] })
	fill("o", func(p *mergePlace) *mergeVersion { return &p.old })
	for _, p := range m.places {
		if vault.IsDatabase(m.name) {
			whole := local
			if p.sides[0].gone() {
				whole = remote
			}
			p.name = itemName(whole.lines, whole.at[p.part][0])
		}
		if m.name == "" && max(local.yaml, remote.yaml) > 0 && local.at[p.part][1] <= local.yaml && remote.at[p.part][1] <= remote.yaml {
			m.readPage(p, &local)
		}
		for k := range p.sides {
			before := p.old.blocks
			if blankLines(p.old.lines) {
				before = p.sides[1-k].blocks
			}
			p.sides[k].marks = editor.AddedTo(before, p.sides[k].blocks)
		}
		p.before = p.old
		if was := m.parts[p.part].Before; was != nil {
			p.before = mergeVersion{lines: was, blocks: editor.ImportMarkdown(strings.Join(was, "\n")).Blocks}
		}
	}
}

// heading is the one above a line.
func (p *mergeParse) heading(line int) string {
	name := ""
	for i, b := range p.doc.Blocks {
		if p.start[i] >= line {
			break
		}
		if b.Kind == "heading" {
			name = b.VisibleText()
		}
	}
	return name
}

// readPage puts into p, a place in the YAML at the top, what the versions say
// about the page itself.
func (m *mergeText) readPage(p *mergePlace, whole *mergeParse) {
	at := whole.at[p.part]
	old, local, remote := whole.page(at, p.old.lines), whole.page(at, p.sides[0].lines), whole.page(at, p.sides[1].lines)
	p.page, p.name = true, i18n.T("元数据")
	p.sides[0].page, p.sides[1].page = pageChanges(remote, local), pageChanges(local, remote)
	if len(p.sides[0].page) == 0 { // they only differ in how it is written
		for k := range p.sides {
			p.sides[k].page = []editor.PageChange{{Name: p.name, New: strings.Join(p.sides[k].lines, "\n")}}
		}
		return
	}
	was := pageChanges(local, old)
	for _, row := range p.sides[0].page {
		if i := slices.IndexFunc(was, func(c editor.PageChange) bool { return c.Name == row.Name }); i >= 0 {
			row.New = was[i].New
		}
		p.old.page = append(p.old.page, row)
	}
	if len(p.old.page) == 1 {
		p.name = p.old.page[0].Name
	}
}

// pageChanges are what two versions say differently about the page itself: its
// icon and the like, and every other property of its YAML.
func pageChanges(old, new *model.Document) []editor.PageChange {
	out := editor.PageChanges(old, new)
	before, ok := merge.Properties(merge.SplitLines(old.Frontmatter))
	after, also := merge.Properties(merge.SplitLines(new.Frontmatter))
	if !ok || !also {
		before, after = []merge.Property{{Lines: merge.SplitLines(old.Frontmatter)}}, []merge.Property{{Lines: merge.SplitLines(new.Frontmatter)}}
	}
	// What has no name of its own, such as the comments, shows as one.
	name := func(p merge.Property) string {
		if p.Comment {
			return ""
		}
		return p.Name
	}
	value := func(props []merge.Property, of string) string {
		var lines []string
		for _, p := range props {
			if name(p) == of {
				lines = append(lines, p.Lines...)
			}
		}
		if len(lines) == 0 {
			return i18n.T("无")
		}
		if of != "" {
			_, lines[0], _ = strings.Cut(lines[0], ":")
		}
		for k := range lines {
			lines[k] = strings.TrimSpace(lines[k])
		}
		return strings.TrimSpace(strings.Join(lines, "\n"))
	}
	told := map[string]bool{}
	for _, p := range slices.Concat(before, after) {
		of := name(p)
		if told[of] {
			continue
		}
		told[of] = true
		row := editor.PageChange{Name: of, Old: value(before, of), New: value(after, of)}
		if of == "" {
			row.Name = i18n.T("元数据")
		}
		if row.Old != row.New {
			out = append(out, row)
		}
	}
	return out
}

// stampBlock gives b and all in it IDs that stay the same when the text is put
// together again, and unfolds it.
func stampBlock(b *model.Block, id string) *model.Block {
	b.ID, b.Folded, b.Comments = id, false, nil
	for i, child := range b.Children {
		stampBlock(child, id+"/"+strconv.Itoa(i))
	}
	return b
}

// readAutos finds the changes that were taken without asking and which block
// each is about. Several about one block, as it is or as it was, count as one,
// and so do those that can only be undone together.
func (m *mergeText) readAutos() {
	local := func(p *mergePlace) []string { return p.sides[0].lines }
	whole, before := m.parse(local, nothingUndone), m.parse(local, func(mergeChange) bool { return true })
	lineOf := make(map[mergeLine]int, len(whole.from))
	for i, from := range whole.from {
		lineOf[from] = i
	}
	// left is what there still is of block k of the text before.
	left := func(k int) int {
		for i := before.start[k]; i < before.end[k]; i++ {
			if at, ok := lineOf[before.from[i]]; ok {
				if first, _ := whole.blocks([2]int{at, at + 1}); first >= 0 {
					return first
				}
			}
		}
		return -1
	}

	var found []*mergeAuto
	var into []int // the first one each belongs to
	first := func(i int) int {
		for into[i] != i {
			i = into[i]
		}
		return i
	}
	type thing struct{ kind, n int } // a block as it is or was, or a tie
	owner := map[thing]int{}
	for i, part := range m.parts {
		for n, change := range part.Merged {
			c, lines := mergeChange{i, n}, part.Lines[change.From:change.To]
			at, was := whole.changes[c], before.changes[c]
			block, last := whole.blocks(at)
			old, oldLast := before.blocks(was)
			auto := &mergeAuto{changes: []mergeChange{c}, origin: change.Origin, key: mergeKey{text: keyText(change.Base, lines)}}
			blank := blankLines(lines)
			if change.Origin == merge.OriginBoth || blank && blankLines(change.Base) && block < 0 && old < 0 {
				continue
			}
			if m.name == "" && block < 0 && at[1] <= whole.yaml {
				auto.page = pageChanges(whole.page(at, change.Base), whole.doc)
			}
			if block < 0 && old >= 0 {
				block = left(old)
				last = block
			}
			tie := thing{2, change.Tie}
			_, told := owner[tie] // where it begins
			if block < 0 && auto.page == nil && (old < 0 || !blank) && !told {
				// It does not show itself: tell of it beside the block next to it.
				if block, _ = whole.blocks([2]int{at[1], len(whole.lines)}); block < 0 {
					_, block = whole.blocks([2]int{0, at[0]})
				}
				if last = block; block < 0 {
					continue
				}
			}
			if block >= 0 {
				auto.block = m.blockID(whole, block)
			}
			k := len(found)
			found, into = append(found, auto), append(into, k)
			var about []thing
			for b := block; b >= 0 && b <= last; b++ {
				about = append(about, thing{0, b})
			}
			for b := old; b >= 0 && b <= oldLast; b++ {
				about = append(about, thing{1, b})
			}
			if change.Tie != 0 {
				about = append(about, tie)
			}
			for _, t := range about {
				if other, ok := owner[t]; ok {
					a, b := first(k), first(other)
					into[max(a, b)] = min(a, b)
				}
				owner[t] = k
			}
		}
	}
	m.autoOf = map[mergeChange]*mergeAuto{}
	for k, auto := range found {
		of := found[first(k)]
		if of == auto {
			m.autos = append(m.autos, auto)
		} else {
			of.changes = append(of.changes, auto.changes...)
			of.key.text += auto.key.text
			of.block = cmp.Or(of.block, auto.block)
			if of.origin != auto.origin {
				of.origin = merge.OriginBoth
			}
		}
		m.autoOf[auto.changes[0]] = of
	}
}

// blockID names block i of p by the line it starts at.
func (m *mergeText) blockID(p mergeParse, i int) string {
	id := "p"
	if at := p.start[i]; at < len(p.from) {
		id += strconv.Itoa(p.from[at].part) + "." + p.from[at].name
	}
	n := 0
	for k := i - 1; k >= 0 && p.start[k] == p.start[i]; k-- {
		n++
	}
	if n > 0 {
		id += "~" + strconv.Itoa(n)
	}
	return id
}

// lines are those the text gets in a place: this device's until the user chose.
func (m *mergeText) lines(p *mergePlace) []string {
	switch p.choice {
	case chooseRemote:
		return p.sides[1].lines
	case chooseBoth:
		return m.bothLines(p)
	case chooseOwn:
		return p.own.lines
	}
	return p.sides[0].lines
}

// text is the whole text as it was decided.
func (m *mergeText) text() string {
	var lines []string
	place := 0
	for i, part := range m.parts {
		if part.Conflict {
			lines = append(lines, m.lines(m.places[place])...)
			place++
			continue
		}
		at := 0
		for c, change := range part.Merged {
			lines = append(lines, part.Lines[at:change.From]...)
			if m.undone(mergeChange{i, c}) {
				lines = append(lines, change.Base...)
			} else {
				lines = append(lines, part.Lines[change.From:change.To]...)
			}
			at = change.To
		}
		lines = append(lines, part.Lines[at:]...)
	}
	text := merge.JoinLines(lines, m.newline)
	if vault.IsDatabase(m.name) {
		text = database.MergedText(text, m.texts[1], m.texts[2])
	}
	return text
}

// bothLines are the lines of both sides, one after the other.
func (m *mergeText) bothLines(p *mergePlace) []string {
	if p.both == nil {
		order := p.order()
		a, b := &p.sides[order[0]], &p.sides[order[1]]
		var want []*model.Block
		for _, v := range [...]*mergeVersion{a, b} {
			if !v.source {
				want = append(want, v.blocks...)
			}
		}
		ways := [][]string{slices.Concat(a.lines, b.lines), slices.Concat(a.lines, []string{""}, b.lines)}
		if n := len(a.lines); n > 0 && len(b.lines) > 0 && a.lines[n-1] == "" && b.lines[0] == "" {
			ways[1] = slices.Concat(a.lines, b.lines[1:])
		}
		p.both = ways[0]
		if m.name == "" {
			p.both = m.fit(p, want, ways, func(q *mergePlace) []string { return q.sides[0].lines })
		}
	}
	return p.both
}

// with reads the text with lines in place p and what pick gives in the others.
func (m *mergeText) with(p *mergePlace, lines []string, pick func(*mergePlace) []string) (here, around []*model.Block) {
	whole := m.parse(func(q *mergePlace) []string {
		if q == p {
			return lines
		}
		return pick(q)
	}, m.undone)
	for i, b := range whole.doc.Blocks {
		if whole.part(i) == p.part {
			here = append(here, b)
		} else {
			around = append(around, b)
		}
	}
	return here, around
}

// fit is the first of ways to write want down in place p that is read as just
// that and leaves what is around it as it is, or the one that comes closest.
func (m *mergeText) fit(p *mergePlace, want []*model.Block, ways [][]string, pick func(*mergePlace) []string) []string {
	_, around := m.with(p, p.sides[0].lines, pick)
	filled := filledBlocks(want)
	best, off := ways[0], math.MaxInt
	for _, lines := range ways {
		here, others := m.with(p, lines, pick)
		n := 0
		switch rest := filledBlocks(here); {
		case alikeBlocks(here, want) || alikeBlocks(here, filled):
		case alikeBlocks(rest, filled):
			n = 1
		case len(rest) == len(filled):
			n = 2
		default:
			n = 3
		}
		switch {
		case alikeBlocks(others, around):
		case alikeBlocks(filledBlocks(others), filledBlocks(around)):
			n++
		default:
			n += 4
		}
		if n < off {
			best, off = lines, n
		}
		if n == 0 {
			break
		}
	}
	return best
}

// filledBlocks are blocks without the empty paragraphs that blank lines are.
func filledBlocks(blocks []*model.Block) []*model.Block {
	return slices.DeleteFunc(slices.Clone(blocks), func(b *model.Block) bool { return b.Kind == "paragraph" && b.Text() == "" })
}

// alikeBlocks reports whether a and b say the same, at the same depth.
func alikeBlocks(a, b []*model.Block) bool {
	return slices.EqualFunc(a, b, func(x, y *model.Block) bool {
		return x.Kind == y.Kind && x.Indent == y.Indent && x.Text() == y.Text() && alikeBlocks(x.Children, y.Children)
	})
}

// write takes the text of own for a place, as deep as the user has it there and
// with the blank lines it takes to stand apart from what is before and after it.
func (m *mergeText) write(p *mergePlace, own *model.Document) {
	p.choice, p.own = chooseOwn, mergeVersion{}
	like := p.shown()
	var lines []string
	if m.name != "" || like != nil && like.source {
		// Lines that only show as code.
		for _, b := range own.Blocks {
			lines = append(lines, strings.Split(b.Text(), "\n")...)
		}
	} else {
		lines = m.fit(p, own.Blocks, ownLines(p, own), m.lines)
	}
	m.useOwn(p, lines)
}

// useOwn takes lines for p, which the user wrote.
func (m *mergeText) useOwn(p *mergePlace, lines []string) {
	p.choice, p.own = chooseOwn, mergeVersion{lines: lines}
	here, _ := m.with(p, lines, m.lines)
	for i, b := range here {
		p.own.add(b, "c"+strconv.Itoa(i))
	}
}

// ownLines are the ways to write own for p. How far a line is to be indented is
// up to the list it stands in, which the lines of the sides tell.
func ownLines(p *mergePlace, own *model.Document) [][]string {
	depth := 0
	for i, b := range own.Blocks {
		if i == 0 || b.Indent < depth {
			depth = b.Indent
		}
	}
	flat := own.Clone()
	for _, b := range flat.Blocks {
		b.Indent -= depth
	}
	text := merge.SplitLines(strings.Trim(editor.ExportMarkdown(flat), "\n"))

	var indents []string
	if like := p.shown(); like != nil && like.blocks[0].Indent > 0 {
		if i := slices.IndexFunc(like.lines, func(l string) bool { return strings.TrimSpace(l) != "" }); i >= 0 {
			margin := like.lines[i][:len(like.lines[i])-len(strings.TrimLeft(like.lines[i], " \t"))]
			indents = append(indents, margin[:min(len(margin), len(margin)*depth/like.blocks[0].Indent)])
		}
	}
	for _, n := range [...]int{0, 2, 3, 4} {
		indents = append(indents, strings.Repeat(" ", n*depth))
	}
	var ways [][]string
	for i, indent := range indents {
		if slices.Contains(indents[:i], indent) {
			continue
		}
		lines := slices.Clone(text)
		for k, line := range lines {
			if line != "" {
				lines[k] = indent + line
			}
		}
		for _, blank := range [4][2]bool{{}, {true, false}, {false, true}, {true, true}} {
			way := lines
			if blank[0] {
				way = slices.Concat([]string{""}, way)
			}
			if blank[1] {
				way = slices.Concat(way, []string{""})
			}
			ways = append(ways, way)
		}
	}
	return ways
}

// chosen are the blocks that show for the choice of p.
func (m *mergeText) chosen(p *mergePlace) []*model.Block {
	switch p.choice {
	case chooseLocal:
		return p.sides[0].blocks
	case chooseRemote:
		return p.sides[1].blocks
	case chooseBoth:
		order := p.order()
		return slices.Concat(p.sides[order[0]].blocks, p.sides[order[1]].blocks)
	case chooseOwn:
		return p.own.blocks
	}
	return nil
}

// lineNumbers are those of the lines of blocks of code, one after another from
// first on.
func lineNumbers(blocks []*model.Block, first int) map[string][]int {
	numbers := make(map[string][]int, len(blocks))
	for _, b := range blocks {
		of := make([]int, strings.Count(b.Text(), "\n")+1)
		for i := range of {
			of[i] = first
			first++
		}
		numbers[b.ID] = of
	}
	return numbers
}

// count numbers the lists and lines in the places as the whole text now counts
// them.
func (m *mergeText) count(whole mergeParse) {
	var counters []int
	at := 0
	for _, p := range m.places {
		order := p.order()
		first := whole.at[p.part][0] + 1
		p.old.first, p.own.first, p.sides[0].first, p.sides[1].first = first, first, first, first
		if p.choice == chooseBoth {
			p.sides[order[1]].first += len(p.sides[order[0]].lines)
		}
		for ; at < len(whole.doc.Blocks) && whole.start[at] < whole.at[p.part][0]; at++ {
			counters, _ = model.AdvanceListCounters(whole.doc.Blocks[at], counters)
		}
		after := p.sides[order[0]].count(counters)
		if p.choice != chooseBoth {
			after = counters
		}
		p.sides[order[1]].count(after)
		p.own.count(counters)
		p.old.count(counters)
	}
}

// numbers are those of the headings and footnotes in the whole text, with what
// was decided for the places.
func (m *mergeText) numbers(whole mergeParse) *editor.Numbers {
	i := 0
	for _, p := range m.places {
		for i < len(whole.start) && whole.start[i] < whole.at[p.part][0] {
			i++
		}
		for _, b := range m.chosen(p) {
			if i < len(whole.start) && whole.part(i) == p.part {
				whole.doc.Blocks[i].ID = b.ID
				i++
			}
		}
	}
	return editor.NumbersOf(whole.doc)
}

// mergeSlot is what stands between the blocks of the page: a place, or what
// tells about a change that was taken without asking.
type mergeSlot struct {
	key, before string
	place       *mergePlace
	auto        *mergeAuto
	beside      bool // only a mark beside the block it stands before
}

// mergePage is the page of a merge: the text around the places.
type mergePage struct {
	doc   *model.Document
	marks editor.Changes // what was taken without asking
	slots []mergeSlot
}

// page puts the page together. Its blocks keep their IDs whatever is decided.
func (m *mergeText) page() mergePage {
	around := func(p mergeParse) (blocks []*model.Block, start []int) {
		numbers := model.ListNumbers(p.doc.Blocks)
		for i, b := range p.doc.Blocks {
			if at := p.part(i); at >= 0 && m.parts[at].Conflict {
				continue
			}
			if b.Kind == "numbered" {
				b.Start = numbers[i]
			}
			blocks = append(blocks, stampBlock(b, m.blockID(p, i)))
			start = append(start, p.start[i])
		}
		return blocks, start
	}
	whole := m.parse(m.lines, m.undone)
	m.count(whole)
	blocks, start := around(whole)
	numbers := m.numbers(whole)
	// next is the first block from line at on, "" after the last one.
	next := func(at int) string {
		for i, b := range blocks {
			if start[i] >= at {
				return b.ID
			}
		}
		return ""
	}
	out := mergePage{doc: whole.doc.Clone()}
	if len(m.autos) > 0 {
		before, _ := around(m.parse(m.lines, func(c mergeChange) bool { return m.autoOf[c] != nil }))
		out.marks = editor.AddedTo(before, blocks)
	}
	out.marks.Numbers = numbers
	if m.name != "" {
		out.marks.CodeNumbers = map[string][]int{}
		for i, b := range blocks {
			maps.Copy(out.marks.CodeNumbers, lineNumbers([]*model.Block{b}, start[i]+1))
		}
	}
	if len(blocks) == 0 { // a page is never without a block
		blocks, start = []*model.Block{stampBlock(model.NewBlock("paragraph", ""), "end")}, []int{math.MaxInt}
	}
	out.doc.Blocks, out.doc.ImportSource = blocks, ""

	type slot struct {
		mergeSlot
		at, part int
	}
	var slots []slot
	for i, p := range m.places {
		slots = append(slots, slot{mergeSlot{key: "place:" + strconv.Itoa(i), place: p}, whole.at[p.part][1], p.part})
	}
	for i, auto := range m.autos {
		at, part := whole.changes[auto.changes[0]][0], auto.changes[0].part
		s := mergeSlot{key: "auto:" + strconv.Itoa(i), auto: auto}
		if !auto.undone && auto.block != "" {
			s.beside, s.before = true, auto.block
			if !slices.ContainsFunc(blocks, func(b *model.Block) bool { return b.ID == s.before }) {
				s.before = cmp.Or(next(at), blocks[len(blocks)-1].ID) // it is part of another one by now
			}
			slots = append(slots, slot{s, at, part})
			continue
		}
		if auto.undone {
			s.key = "undone:" + strconv.Itoa(i)
			last := auto.changes[len(auto.changes)-1]
			at, part = whole.changes[last][1], last.part
		}
		slots = append(slots, slot{s, at, part})
	}
	slices.SortStableFunc(slots, func(a, b slot) int { return cmp.Or(a.at-b.at, a.part-b.part) })
	for _, s := range slots {
		if !s.beside {
			s.before = next(s.at)
		}
		out.slots = append(out.slots, s.mergeSlot)
	}
	return out
}

// same is the place of m that is about the same as p, which may be one of
// another text. It is nil when there is none.
func (m *mergeText) same(p *mergePlace) *mergePlace {
	if i := slices.IndexFunc(m.places, func(q *mergePlace) bool { return q.key == p.key }); i >= 0 {
		return m.places[i]
	}
	return nil
}

// like is the place of m that has most of the lines of p, of those where
// nothing was decided or written. It is nil when none has any.
func (m *mergeText) like(p *mergePlace) *mergePlace {
	lines := func(p *mergePlace) []string {
		return slices.DeleteFunc(slices.Concat(p.old.lines, p.sides[0].lines, p.sides[1].lines), func(l string) bool { return strings.TrimSpace(l) == "" })
	}
	has := map[string]bool{}
	for _, l := range lines(p) {
		has[l] = true
	}
	var like *mergePlace
	most := 0
	for _, q := range m.places {
		n := 0
		for _, l := range lines(q) {
			if has[l] {
				n++
			}
		}
		if n > most && q.choice == chooseNone && q.draft == nil {
			like, most = q, n
		}
	}
	return like
}

// mergeAgain is a text that was read again.
type mergeAgain struct {
	*mergeText
	now    map[*mergePlace]*mergePlace // the places as they are by now
	lost   []*mergePlace               // where the user decided, and there is something else now
	redone int                         // how many changes the user had undone that are another by now
}

// carry takes over what the user decided in was, for the places and changes
// that are the same. A text of the user's goes to the place that is most like
// the one they wrote it for, for them to use it there.
func (m *mergeText) carry(was *mergeText) mergeAgain {
	out := mergeAgain{mergeText: m, now: map[*mergePlace]*mergePlace{}}
	for _, p := range was.places {
		if q := m.same(p); q != nil {
			q.choice, q.own, q.draft, q.began = p.choice, p.own, p.draft, p.began
			out.now[p] = q
		} else if p.choice != chooseNone || p.writes() {
			out.lost = append(out.lost, p)
		}
	}
	for _, p := range out.lost {
		if p.writes() {
			if q := m.like(p); q != nil {
				q.draft, q.began = p.draft, p.began
				out.now[p] = q
			}
		}
	}
	for _, a := range was.autos {
		if !a.undone {
			continue
		}
		if i := slices.IndexFunc(m.autos, func(b *mergeAuto) bool { return b.key == a.key }); i >= 0 {
			m.autos[i].undone = true
		} else {
			out.redone++
		}
	}
	return out
}

// again reads m from texts, which is what the versions say by now. As the
// lines around a place tell where it ends, a change far away can make it
// another one. What the user decided there stays: such a change is then read
// as if it had always been in the text.
func (m *mergeText) again(texts [3]string) mergeAgain {
	read := func(texts [3]string) mergeAgain { return newMergeText(texts[0], texts[1], texts[2], m.name).carry(m) }
	next := read(texts)
	if missed := len(next.lost) + next.redone; missed > 0 {
		if along, ok := m.along(texts); ok {
			if other := read(along); len(other.lost)+other.redone < missed {
				other.texts = m.texts
				return other
			}
		}
	}
	return next
}

// along puts what one side has changed since m was read into the other texts,
// too. It reports false when that cannot be.
func (m *mergeText) along(texts [3]string) ([3]string, bool) {
	side := 1
	if texts[1] == m.texts[1] {
		side = 2
	}
	other := 3 - side
	if texts[0] != m.texts[0] || texts[other] != m.texts[other] {
		return texts, false
	}
	others := []string{m.texts[other]}
	if m.texts[0] != "" {
		others = append(others, m.texts[0])
	}
	with := merge.Along(m.texts[side], texts[side], others...)
	texts[other] = with[0]
	if len(with) > 1 {
		texts[0] = with[1]
	}
	return texts, true
}
