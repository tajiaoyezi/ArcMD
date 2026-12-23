package app

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/merge"
	"github.com/Ciao1019/ArcMD/internal/vault"
)

// mergeText is a text that two sides changed, put together as far as their
// changes do not meet. The rest are its places, where the user has to choose.
type mergeText struct {
	name    string // of a file that is no document: it shows as lines of code
	parts   []merge.Part
	newline bool // the text ends with one
	places  []*mergePlace
	autos   []*mergeAuto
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
	key    string          // the same for the same texts, so that a choice outlives them being read again
	name   string          // the heading it stands under
	page   bool            // it is about the page itself, in the YAML at the top
	before mergeVersion    // what stood there before both changed it
	old    mergeVersion    // before, with what only one side changed about it
	sides  [2]mergeVersion // this device's and the other one
	choice mergeChoice
	own    mergeVersion // what the user wrote instead
}

// mergeVersion is what one version of the text has in a place.
type mergeVersion struct {
	lines  []string
	first  int // the number of its first line in the whole text
	blocks []*model.Block
	starts []int               // the numbers its list items begin a list with, 0 to go on counting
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
	part    int
	changes []int // of the part
	origin  merge.Origin
	key     string
	block   string              // the first block it changed; "" when it only took blocks out
	page    []editor.PageChange // what it changed about the page itself
	undone  bool
}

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
	m := &mergeText{name: name}
	blocks := blockLines
	if name != "" {
		blocks = nil
	}
	m.parts, m.newline = merge.Places(base, local, remote, blocks)
	seen := map[string]int{}
	once := func(parts ...[]string) string {
		var b strings.Builder
		for _, lines := range parts {
			b.WriteString(strings.Join(lines, "\n") + "\x00")
		}
		key := b.String()
		seen[key]++
		return key + strconv.Itoa(seen[key])
	}
	for i, part := range m.parts {
		if part.Conflict {
			p := &mergePlace{part: i, key: once(part.Base, part.Local, part.Remote)}
			p.old.lines, p.sides[0].lines, p.sides[1].lines = part.Base, part.Local, part.Remote
			m.places = append(m.places, p)
		}
	}
	m.readPlaces()
	m.readAutos(once)
	return m
}

// blockLines are the lines of each block of a document.
func blockLines(text string) []merge.LineRange {
	source := editor.BuildMarkdownSourceMap(text)
	var out []merge.LineRange
	for _, sp := range source.BlockLineSpans(source.Document()) {
		out = append(out, merge.LineRange{From: sp.StartLine, To: sp.EndLine + 1})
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
	doc   *model.Document
	from  []mergeLine
	start []int
	end   []int
	yaml  int            // how many lines the YAML has
	at    map[int][2]int // the lines of each part
	autos map[*mergeAuto][2]int
}

// parse puts a version of the whole text together from the lines pick gives
// for each place, and reads it.
func (m *mergeText) parse(pick func(*mergePlace) []string, undone func(*mergeAuto) bool) mergeParse {
	out := mergeParse{at: map[int][2]int{}, autos: map[*mergeAuto][2]int{}}
	var lines []string
	add := func(part int, name string, line string) {
		lines = append(lines, line)
		out.from = append(out.from, mergeLine{part, name})
	}
	place, auto := 0, 0
	for i, part := range m.parts {
		first := len(lines)
		for auto < len(m.autos) && m.autos[auto].part < i {
			auto++
		}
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
			for c, change := range part.Merged {
				until(change.From)
				var of *mergeAuto
				for k := auto; k < len(m.autos) && m.autos[k].part == i; k++ {
					if slices.Contains(m.autos[k].changes, c) {
						of, auto = m.autos[k], k
						break
					}
				}
				start := len(lines)
				if of != nil && undone(of) {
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
				if of != nil {
					r, ok := out.autos[of]
					if !ok {
						r[0] = start
					}
					out.autos[of] = [2]int{r[0], len(lines)}
				}
			}
			until(len(part.Lines))
		}
		out.at[i] = [2]int{first, len(lines)}
	}
	out.read(m, lines)
	return out
}

func (p *mergeParse) read(m *mergeText, lines []string) {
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
			b.Language = m.name
			p.doc.Blocks = append(p.doc.Blocks, b)
			p.start, p.end = append(p.start, from), append(p.end, end)
			from = end
		}
		return
	}
	source := editor.BuildMarkdownSourceMap(merge.JoinLines(lines, m.newline))
	p.doc, p.yaml = source.Document(), merge.FrontMatter(lines)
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

func notUndone(*mergeAuto) bool { return false }

func (a *mergeAuto) isUndone() bool { return a.undone }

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
		whole := m.parse(func(p *mergePlace) []string { return of(p).lines }, notUndone)
		heading := ""
		for i, b := range whole.doc.Blocks {
			if b.Kind == "heading" {
				heading = b.VisibleText()
			}
			p := placeOf[whole.part(i)]
			if p == nil {
				continue
			}
			v := of(p)
			if len(v.blocks) == 0 && prefix != "o" && p.name == "" {
				p.name = heading
			}
			v.add(b, prefix+strconv.Itoa(len(v.blocks)))
		}
		return whole
	}
	local := fill("a", func(p *mergePlace) *mergeVersion { return &p.sides[0] })
	remote := fill("b", func(p *mergePlace) *mergeVersion { return &p.sides[1] })
	fill("o", func(p *mergePlace) *mergeVersion { return &p.old })
	for _, p := range m.places {
		if m.name == "" && max(local.yaml, remote.yaml) > 0 && local.at[p.part][1] <= local.yaml && remote.at[p.part][1] <= remote.yaml {
			m.readPage(p)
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

// readPage puts into p, a place in the YAML at the top, what the versions say
// about the page itself.
func (m *mergeText) readPage(p *mergePlace) {
	page := func(v *mergeVersion) *model.Document {
		return m.parse(func(q *mergePlace) []string {
			if q == p {
				return v.lines
			}
			return q.sides[0].lines
		}, notUndone).doc
	}
	old, local, remote := page(&p.old), page(&p.sides[0]), page(&p.sides[1])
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
	value := func(props []merge.Property, name string) string {
		i := slices.IndexFunc(props, func(p merge.Property) bool { return p.Name == name })
		if i < 0 {
			return i18n.T("无")
		}
		lines := slices.Clone(props[i].Lines)
		if name != "" {
			lines[0] = lines[0][len(name)+1:]
		}
		for k := range lines {
			lines[k] = strings.TrimSpace(lines[k])
		}
		return strings.TrimSpace(strings.Join(lines, "\n"))
	}
	for i, p := range slices.Concat(before, after) {
		if i >= len(before) && slices.ContainsFunc(before, func(q merge.Property) bool { return q.Name == p.Name }) {
			continue
		}
		row := editor.PageChange{Name: p.Name, Old: value(before, p.Name), New: value(after, p.Name)}
		if row.Name == "" {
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
// each is about. Several about one block count as one.
func (m *mergeText) readAutos(key func(...[]string) string) {
	local := func(p *mergePlace) []string { return p.sides[0].lines }
	whole := m.parse(local, notUndone)
	for i, part := range m.parts {
		if part.Conflict {
			continue
		}
		first := whole.at[i][0]
		var last *mergeAuto
		reach := -1 // the last block of it
		for c, change := range part.Merged {
			lines := part.Lines[change.From:change.To]
			if change.Origin == merge.OriginBoth || blankLines(change.Base) && blankLines(lines) {
				continue
			}
			from, to := first+change.From, first+change.To
			block, end := -1, -1
			for k := range whole.doc.Blocks {
				if whole.end[k] > from && whole.start[k] < to && whole.start[k] < whole.end[k] {
					if block < 0 {
						block = k
					}
					end = k
				}
			}
			if from == to {
				block = m.takenOutOf(whole, i, c)
				end = block
			}
			if last != nil && block >= 0 && block <= reach {
				last.changes = append(last.changes, c)
				last.key += key(change.Base, lines)
				if last.origin != change.Origin {
					last.origin = merge.OriginBoth
				}
				reach = max(reach, end)
				continue
			}
			auto := &mergeAuto{part: i, changes: []int{c}, origin: change.Origin, key: key(change.Base, lines)}
			if block >= 0 {
				auto.block = m.blockID(whole, block)
			} else if to <= whole.yaml && m.name == "" {
				auto.page = []editor.PageChange{{}}
			} else if from != to {
				continue // nothing that shows
			}
			m.autos = append(m.autos, auto)
			last, reach = auto, end
			if auto.page != nil {
				last = nil
			}
		}
	}
	for _, auto := range m.autos {
		if auto.page != nil {
			before := m.parse(local, func(x *mergeAuto) bool { return x == auto })
			auto.page = pageChanges(before.doc, whole.doc) // none for text taken out at the top
		}
	}
}

// takenOutOf is the block of whole that change c of a part took lines out of,
// -1 when it took out whole blocks.
func (m *mergeText) takenOutOf(whole mergeParse, part, c int) int {
	probe := &mergeAuto{part: part, changes: []int{c}}
	autos := m.autos
	m.autos = []*mergeAuto{probe}
	before := m.parse(func(p *mergePlace) []string { return p.sides[0].lines }, func(x *mergeAuto) bool { return x == probe })
	m.autos = autos
	at := before.autos[probe]
	for i := range before.doc.Blocks {
		if before.start[i] < at[0] && before.end[i] > at[0] {
			name := before.from[before.start[i]]
			for k := range whole.doc.Blocks {
				if s := whole.start[k]; s < len(whole.from) && whole.from[s] == name {
					return k
				}
			}
		}
	}
	return -1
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
		return m.both(p)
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
			if slices.ContainsFunc(m.autos, func(a *mergeAuto) bool { return a.undone && a.part == i && slices.Contains(a.changes, c) }) {
				lines = append(lines, change.Base...)
			} else {
				lines = append(lines, part.Lines[change.From:change.To]...)
			}
			at = change.To
		}
		lines = append(lines, part.Lines[at:]...)
	}
	return merge.JoinLines(lines, m.newline)
}

// both are the lines of both sides, one after the other.
func (m *mergeText) both(p *mergePlace) []string {
	a, b := p.sides[0].lines, p.sides[1].lines
	want := len(p.sides[0].blocks) + len(p.sides[1].blocks)
	joined := slices.Concat(a, b)
	if m.name != "" || m.blocksIn(joined) == want {
		return joined
	}
	return slices.Concat(a, []string{""}, b)
}

func (m *mergeText) blocksIn(lines []string) int {
	return len(editor.ImportMarkdown(merge.JoinLines(lines, true)).Blocks)
}

// write takes text, Markdown, for a place, with the blank lines it takes to
// stand apart from what is before and after it.
func (m *mergeText) write(p *mergePlace, text string) {
	lines := merge.SplitLines(strings.Trim(text, "\n"))
	read := func() (own mergeVersion, around int) {
		whole := m.parse(m.lines, (*mergeAuto).isUndone)
		own.lines = m.lines(p)
		for i, b := range whole.doc.Blocks {
			if whole.part(i) == p.part {
				own.add(b, "c"+strconv.Itoa(len(own.blocks)))
			} else {
				around++
			}
		}
		return own, around
	}
	// Whatever stands around the place is not to change by it.
	p.choice = chooseLocal
	_, around := read()
	p.choice = chooseOwn
	want := m.blocksIn(lines)
	for _, blank := range [4][2]bool{{}, {true, false}, {false, true}, {true, true}} {
		p.own.lines = lines
		if blank[0] {
			p.own.lines = slices.Concat([]string{""}, p.own.lines)
		}
		if blank[1] {
			p.own.lines = slices.Concat(p.own.lines, []string{""})
		}
		own, others := read()
		p.own = own
		if m.name != "" || len(own.blocks) == want && others == around {
			return
		}
	}
}

// chosen are the blocks that show for the choice of p.
func (m *mergeText) chosen(p *mergePlace) []*model.Block {
	switch p.choice {
	case chooseLocal:
		return p.sides[0].blocks
	case chooseRemote:
		return p.sides[1].blocks
	case chooseBoth:
		return slices.Concat(p.sides[0].blocks, p.sides[1].blocks)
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
		first := whole.at[p.part][0] + 1
		p.old.first, p.own.first, p.sides[0].first, p.sides[1].first = first, first, first, first
		if p.choice == chooseBoth {
			p.sides[1].first += len(p.sides[0].lines)
		}
		for ; at < len(whole.doc.Blocks) && whole.start[at] < whole.at[p.part][0]; at++ {
			counters, _ = model.AdvanceListCounters(whole.doc.Blocks[at], counters)
		}
		after := p.sides[0].count(counters)
		if p.choice != chooseBoth {
			after = counters
		}
		p.sides[1].count(after)
		p.own.count(counters)
		p.old.count(counters)
	}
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
	whole := m.parse(m.lines, (*mergeAuto).isUndone)
	m.count(whole)
	blocks, start := around(whole)
	out := mergePage{doc: whole.doc.Clone()}
	if len(m.autos) > 0 {
		before, _ := around(m.parse(m.lines, func(*mergeAuto) bool { return true }))
		out.marks = editor.AddedTo(before, blocks)
	}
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
		at int
	}
	var slots []slot
	for i, p := range m.places {
		slots = append(slots, slot{mergeSlot{key: "place:" + strconv.Itoa(i), place: p}, whole.at[p.part][1]})
	}
	for i, auto := range m.autos {
		at := whole.autos[auto]
		s := mergeSlot{key: "auto:" + strconv.Itoa(i), auto: auto}
		if !auto.undone && auto.block != "" {
			s.beside, s.before = true, auto.block
			slots = append(slots, slot{s, at[0]})
			continue
		}
		if auto.undone {
			s.key = "undone:" + strconv.Itoa(i)
		}
		slots = append(slots, slot{s, at[1]})
	}
	slices.SortStableFunc(slots, func(a, b slot) int { return a.at - b.at })
	for _, s := range slots {
		if !s.beside {
			for i, b := range blocks {
				if start[i] >= s.at {
					s.before = b.ID
					break
				}
			}
		}
		out.slots = append(out.slots, s.mergeSlot)
	}
	return out
}

// carry takes over what the user decided in was, for the places and changes
// that are the same.
func (m *mergeText) carry(was *mergeText) {
	for _, p := range m.places {
		for _, q := range was.places {
			if p.key == q.key {
				p.choice, p.own = q.choice, q.own
			}
		}
	}
	for _, a := range m.autos {
		for _, b := range was.autos {
			if a.key == b.key {
				a.undone = b.undone
			}
		}
	}
}
