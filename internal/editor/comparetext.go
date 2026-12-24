package editor

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/wiki"
)

// textToken is a piece of text that changes whole: a word, a number, a CJK
// character, a mark, or a formula or link with everything in it. start and end
// are UTF-16 offsets.
type textToken struct {
	text       string
	start, end int
}

func (t textToken) size() int { return t.end - t.start }

func tokenRange(tokens []textToken, from, to int) (start, end int) {
	if from >= to {
		return 0, 0
	}
	return tokens[from].start, tokens[to-1].end
}

func wordRune(r rune) bool {
	return r == '_' || (unicode.IsLetter(r) || unicode.IsDigit(r)) &&
		!unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Thai)
}

// joinsRune reports whether r belongs to the character before it.
func joinsRune(r rune) bool {
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc) || r == 0xFE0F || r == 0x20E3 || r >= 0x1F3FB && r <= 0x1F3FF ||
		r >= 0xE0020 && r <= 0xE007F // the flags of England, Scotland and Wales
}

func isFlagRune(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

func plainTokens(text string) []textToken { return splitTokens(text, nil) }

// splitTokens splits text, keeping each of the byte ranges in atoms whole.
func splitTokens(text string, atoms [][2]int) []textToken {
	out := make([]textToken, 0, len(text)/3+1)
	at := 0 // UTF-16
	add := func(from, to int) {
		n := document.Len(text[from:to])
		out = append(out, textToken{text[from:to], at, at + n})
		at += n
	}
	for i := 0; i < len(text); {
		for len(atoms) > 0 && atoms[0][0] < i {
			atoms = atoms[1:]
		}
		limit := len(text)
		if len(atoms) > 0 {
			if atoms[0][0] == i {
				add(i, atoms[0][1])
				i = atoms[0][1]
				atoms = atoms[1:]
				continue
			}
			limit = atoms[0][0]
		}
		r, n := utf8.DecodeRuneInString(text[i:])
		end := i + n
		switch {
		case wordRune(r):
			for end < limit {
				r, n := utf8.DecodeRuneInString(text[end:])
				if !wordRune(r) && !joinsRune(r) {
					break
				}
				end += n
			}
		case r == ' ' || r == '\t':
			for end < limit && (text[end] == ' ' || text[end] == '\t') {
				end++
			}
		default:
			flag := isFlagRune(r)
			for end < limit {
				next, n := utf8.DecodeRuneInString(text[end:])
				if next == 0x200D {
					end += n
					if end < limit {
						_, n = utf8.DecodeRuneInString(text[end:])
						end += n
					}
					continue
				}
				if flag && isFlagRune(next) {
					flag = false
				} else if !joinsRune(next) {
					break
				}
				end += n
			}
		}
		add(i, end)
		i = end
	}
	return out
}

// blockTokens splits the text of b, keeping its formulas, footnote references,
// links to documents and inline pictures whole.
func blockTokens(b *document.Block) []textToken {
	text := b.Text()
	var atoms [][2]int
	for _, t := range inlineTokensInBlock(b, text) {
		atoms = append(atoms, [2]int{t.start, t.end})
	}
	if strings.Contains(text, "[[") {
		for _, l := range wiki.Links(text) {
			atoms = append(atoms, [2]int{l.Start, l.End})
		}
	}
	at := 0
	pictures := make(map[int]string)
	for _, r := range b.Runs {
		if r.IsImage() {
			atoms = append(atoms, [2]int{at, at + len(r.Text)})
			pictures[at] = r.Image.URL
		}
		at += len(r.Text)
	}
	slices.SortFunc(atoms, func(a, b [2]int) int { return cmp.Or(a[0]-b[0], b[1]-a[1]) })
	tokens := splitTokens(text, atoms)
	if len(pictures) > 0 {
		// Every picture has the same text; its address tells it apart.
		at := 0
		for i, t := range tokens {
			if url, ok := pictures[at]; ok {
				tokens[i].text = "\x00" + url
			}
			at += len(t.text)
		}
	}
	return tokens
}

// textEdit is a stretch of two texts, as ranges of their tokens: the same in
// both, or taken out of one and put into the other.
type textEdit struct {
	same           bool
	a0, a1, b0, b1 int
}

// editTokens tells how a became b. A few words in common between two larger
// changes count as changed too: that reads better than a change word by word.
func editTokens(a, b []textToken) []textEdit {
	names := make(map[string]int32) // numbers are faster to compare
	number := func(tokens []textToken) []int32 {
		out := make([]int32, len(tokens))
		for i, t := range tokens {
			n, ok := names[t.text]
			if !ok {
				n = int32(len(names))
				names[t.text] = n
			}
			out[i] = n
		}
		return out
	}
	var out []textEdit
	i, j := 0, 0
	push := func(e textEdit) {
		if e.a0 == e.a1 && e.b0 == e.b1 {
			return
		}
		if n := len(out); n > 0 && out[n-1].same == e.same {
			out[n-1].a1, out[n-1].b1 = e.a1, e.b1
			return
		}
		out = append(out, e)
	}
	for _, p := range align(number(a), number(b)) {
		push(textEdit{a0: i, a1: p[0], b0: j, b1: p[1]})
		push(textEdit{true, p[0], p[0] + 1, p[1], p[1] + 1})
		i, j = p[0]+1, p[1]+1
	}
	push(textEdit{a0: i, a1: len(a), b0: j, b1: len(b)})

	size := func(e textEdit) int {
		a0, a1 := tokenRange(a, e.a0, e.a1)
		b0, b1 := tokenRange(b, e.b0, e.b1)
		return max(a1-a0, b1-b0)
	}
	for k := 1; k+1 < len(out); {
		if e := out[k]; !e.same || size(e) > size(out[k-1]) || size(e) > size(out[k+1]) {
			k++
			continue
		}
		out[k-1].a1, out[k-1].b1 = out[k+1].a1, out[k+1].b1
		out = slices.Delete(out, k, k+2)
		k = max(1, k-2)
	}
	for k := 1; k+1 < len(out); k++ {
		switch e := out[k]; {
		case e.same:
		case e.a0 == e.a1:
			slideEdit(out[k-1:k+2], b, e.b0, e.b1)
		case e.b0 == e.b1:
			slideEdit(out[k-1:k+2], a, e.a0, e.a1)
		}
	}
	return out
}

// slideEdit moves what only one text has, tokens[from:to], to where it reads
// best. "for users[, only testers who are users]." is the same change as "for
// [users, only testers who are ]users.", but one can tell what was added.
func slideEdit(around []textEdit, tokens []textToken, from, to int) {
	before, edit, after := &around[0], &around[1], &around[2]
	best, by := edgeScore(tokens, from, to), 0
	try := func(shift int) {
		if score := edgeScore(tokens, from+shift, to+shift); score > best {
			best, by = score, shift
		}
	}
	for n := 1; n < before.a1-before.a0 && tokens[from-n].text == tokens[to-n].text; n++ {
		try(-n)
	}
	for n := 1; n < after.a1-after.a0 && tokens[from+n-1].text == tokens[to+n-1].text; n++ {
		try(n)
	}
	before.a1, before.b1 = before.a1+by, before.b1+by
	edit.a0, edit.a1, edit.b0, edit.b1 = edit.a0+by, edit.a1+by, edit.b0+by, edit.b1+by
	after.a0, after.b0 = after.a0+by, after.b0+by
}

// edgeScore is how well tokens[from:to] stands alone: a whole sentence best,
// then a clause with the mark before or after it.
func edgeScore(tokens []textToken, from, to int) int {
	first, last := tokens[from].text, tokens[to-1].text
	switch {
	case strings.ContainsAny(last, "。！？.!?\n"):
		return 3
	case strings.ContainsAny(first, "，、；：,;:（(") || strings.ContainsAny(last, "，、；：,;:）)"):
		return 2
	case strings.TrimSpace(first) == "" || strings.TrimSpace(last) == "":
		return 1
	}
	return 0
}

// commonShare is how much of two texts is the same, from 0 to 1.
func commonShare(a, b []textToken, edits []textEdit) float32 {
	total := 0
	for _, tokens := range [][]textToken{a, b} {
		if n := len(tokens); n > 0 {
			total += tokens[n-1].end
		}
	}
	if total == 0 {
		return 1
	}
	common := 0
	for _, e := range edits {
		if e.same {
			from, to := tokenRange(a, e.a0, e.a1)
			common += to - from
		}
	}
	return 2 * float32(common) / float32(total)
}

// mergeRuns is the text of both versions in one: what was taken out before what
// was put in, with what marks it, and what changed about its formatting.
func mergeRuns(old, new *document.Block) (runs []document.Run, spans []ChangeSpan, notes []string) {
	a, b := blockTokens(old), blockTokens(new)
	at := 0
	add := func(part []document.Run, kind ChangeKind, mark bool) {
		n := 0
		for _, r := range part {
			n += document.Len(r.Text)
		}
		if n == 0 {
			return
		}
		runs = append(runs, part...)
		if mark {
			spans = append(spans, ChangeSpan{Start: at, End: at + n, Kind: kind})
		}
		at += n
	}
	for _, e := range editTokens(a, b) {
		a0, a1 := tokenRange(a, e.a0, e.a1)
		b0, b1 := tokenRange(b, e.b0, e.b1)
		before, after := document.SliceRuns(old.Runs, a0, a1), document.SliceRuns(new.Runs, b0, b1)
		if !e.same {
			add(before, ChangeRemoved, true)
			if a1 > a0 && b1 > b0 && (e.a1 > 0 && wholeToken(a[e.a1-1]) || wholeToken(b[e.b0])) {
				// Two formulas or links side by side would read as one.
				add([]document.Run{{Text: " "}}, 0, false)
			}
			add(after, ChangeAdded, true)
			continue
		}
		for _, f := range formatEdits(before, after) {
			part := document.SliceRuns(after, f.start, f.end)
			add(part, ChangeFormat, f.changed)
			for _, note := range f.notes {
				if !slices.Contains(notes, note) {
					notes = append(notes, note)
				}
			}
		}
	}
	return runs, spans, notes
}

func wholeToken(t textToken) bool {
	return strings.HasPrefix(t.text, "$") || strings.HasPrefix(t.text, "[") || strings.HasPrefix(t.text, "\x00")
}

type formatEdit struct {
	start, end int
	changed    bool
	notes      []string
}

// formatEdits splits text that both versions have by whether its style changed.
func formatEdits(old, new []document.Run) []formatEdit {
	var out []formatEdit
	i, j, atOld, atNew, at := 0, 0, 0, 0, 0
	for i < len(old) && j < len(new) {
		oldEnd, newEnd := atOld+document.Len(old[i].Text), atNew+document.Len(new[j].Text)
		end := min(oldEnd, newEnd)
		if end > at {
			f := formatEdit{start: at, end: end, notes: styleNotes(old[i].Style, new[j].Style)}
			if a, b := old[i].Image, new[j].Image; a.Width != b.Width || a.Height != b.Height {
				f.notes = append(f.notes, i18n.T("图片大小"))
			}
			if old[i].Image.Alt != new[j].Image.Alt {
				f.notes = append(f.notes, i18n.T("图片说明"))
			}
			f.changed = len(f.notes) > 0
			if n := len(out); n > 0 && out[n-1].changed == f.changed && slices.Equal(out[n-1].notes, f.notes) {
				out[n-1].end = end
			} else {
				out = append(out, f)
			}
			at = end
		}
		if oldEnd == end {
			atOld = oldEnd
			i++
		}
		if newEnd == end {
			atNew = newEnd
			j++
		}
	}
	return out
}

// styleNotes names what changed from one text style to another.
func styleNotes(old, new document.Style) []string {
	var out []string
	flag := func(name string, before, after bool) {
		if before == after {
			return
		}
		if !after {
			name = fmt.Sprintf(i18n.T("取消%s"), name)
		}
		out = append(out, name)
	}
	flag(i18n.T("加粗"), old.Bold, new.Bold)
	flag(i18n.T("斜体"), old.Italic, new.Italic)
	flag(i18n.T("下划线"), old.Underline, new.Underline)
	flag(i18n.T("删除线"), old.Strike, new.Strike)
	flag(i18n.T("行内代码"), old.Code, new.Code)
	flag(i18n.T("按键"), old.Kbd, new.Kbd)
	if (old.Link == "") != (new.Link == "") {
		flag(i18n.T("超链接"), old.Link != "", new.Link != "")
	} else if old.Link != new.Link {
		out = append(out, i18n.T("链接地址"))
	} else if a, b := old.Web.Display(), new.Web.Display(); a.Label != b.Label {
		out = append(out, i18n.T("链接文字"))
	} else if a != b {
		out = append(out, i18n.T("链接视图"))
	}
	if old.Script != new.Script {
		out = append(out, i18n.T("上标或下标"))
	}
	if old.Color != new.Color {
		out = append(out, i18n.T("文字颜色"))
	}
	if old.Highlight != new.Highlight || old.Background != new.Background {
		out = append(out, i18n.T("背景颜色"))
	}
	if old.Annotation != new.Annotation || old.AnnotationColor != new.AnnotationColor {
		out = append(out, i18n.T("手绘标注"))
	}
	return out
}

// alignCells is the most pairs of items align compares one by one.
const alignCells = 4_000_000

// align pairs the items a and b have in common, in order, as many as it can.
func align[T comparable](a, b []T) [][2]int {
	var out [][2]int
	var walk func(a0, a1, b0, b1 int)
	walk = func(a0, a1, b0, b1 int) {
		for a0 < a1 && b0 < b1 && a[a0] == b[b0] {
			out = append(out, [2]int{a0, b0})
			a0, b0 = a0+1, b0+1
		}
		tail := 0
		for a0 < a1 && b0 < b1 && a[a1-1] == b[b1-1] {
			a1, b1, tail = a1-1, b1-1, tail+1
		}
		n, m := a1-a0, b1-b0
		switch {
		case n == 0 || m == 0:
		case n*m <= alignCells:
			common := make([]int32, (n+1)*(m+1))
			at := func(i, j int) int { return i*(m+1) + j }
			for i := n - 1; i >= 0; i-- {
				for j := m - 1; j >= 0; j-- {
					if a[a0+i] == b[b0+j] {
						common[at(i, j)] = common[at(i+1, j+1)] + 1
					} else {
						common[at(i, j)] = max(common[at(i+1, j)], common[at(i, j+1)])
					}
				}
			}
			for i, j := 0, 0; i < n && j < m; {
				switch {
				case a[a0+i] == b[b0+j]:
					out = append(out, [2]int{a0 + i, b0 + j})
					i, j = i+1, j+1
				case common[at(i+1, j)] >= common[at(i, j+1)]:
					i++
				default:
					j++
				}
			}
		default:
			// Too much to compare item by item: what each has only once
			// divides it into parts that are not.
			i, j := a0, b0
			for _, p := range onlyOnce(a[a0:a1], b[b0:b1]) {
				walk(i, a0+p[0], j, b0+p[1])
				out = append(out, [2]int{a0 + p[0], b0 + p[1]})
				i, j = a0+p[0]+1, b0+p[1]+1
			}
			if i > a0 {
				walk(i, a1, j, b1)
			}
		}
		for k := range tail {
			out = append(out, [2]int{a1 + k, b1 + k})
		}
	}
	walk(0, len(a), 0, len(b))
	return out
}

// onlyOnce pairs, in order, the items that both a and b have exactly once.
func onlyOnce[T comparable](a, b []T) [][2]int {
	type seen struct{ inA, inB, a, b int }
	items := make(map[T]seen)
	for i, v := range a {
		s := items[v]
		s.inA, s.a = s.inA+1, i
		items[v] = s
	}
	for j, v := range b {
		s := items[v]
		s.inB, s.b = s.inB+1, j
		items[v] = s
	}
	var pairs [][2]int
	for i, v := range a {
		if s := items[v]; s.inA == 1 && s.inB == 1 {
			pairs = append(pairs, [2]int{i, s.b})
		}
	}
	// The longest run of pairs that also goes up in b.
	ends, before := []int{}, make([]int, len(pairs))
	for k, p := range pairs {
		n, _ := slices.BinarySearchFunc(ends, p[1], func(e, at int) int { return cmp.Compare(pairs[e][1], at) })
		before[k] = -1
		if n > 0 {
			before[k] = ends[n-1]
		}
		if n == len(ends) {
			ends = append(ends, k)
		} else {
			ends[n] = k
		}
	}
	if len(ends) == 0 {
		return nil
	}
	var out [][2]int
	for k := ends[len(ends)-1]; k >= 0; k = before[k] {
		out = append(out, pairs[k])
	}
	slices.Reverse(out)
	return out
}

// table is a table with the rows and columns of both versions, and what changed
// about how it looks. It is nil when merged cells keep the two from fitting into
// one.
func (c *comparer) table(old, new *document.Block, id string) (_ *document.Block, notes []string) {
	if len(old.Children) == 0 || len(new.Children) == 0 {
		return nil, nil
	}
	cols := matchColumns(old, new)
	rows := matchRows(old, new, cols)
	uneven := func(pairs [][2]int) bool {
		return slices.ContainsFunc(pairs, func(p [2]int) bool { return p[0] < 0 || p[1] < 0 })
	}
	covered := document.CoveredCells(new)
	if (len(document.CoveredCells(old)) > 0 || len(covered) > 0) && (uneven(rows) || uneven(cols)) {
		return nil, nil
	}
	b := new.Clone()
	b.ID, b.Comments, b.Children = id, nil, nil
	if uneven(cols) {
		b.Widths, b.TableWidth = nil, 0
	} else if !slices.Equal(old.Widths, new.Widths) || old.TableWidth != new.TableWidth {
		notes = append(notes, i18n.T("列宽"))
	}
	if old.TableStyle != new.TableStyle {
		notes = append(notes, i18n.T("表格样式"))
	}
	if old.NoHeader != new.NoHeader || old.HeaderCol != new.HeaderCol {
		notes = append(notes, i18n.T("表头"))
	}
	mark := func(m ChangeBlock) {
		m.BlockID = id
		c.out.Changes.Blocks = append(c.out.Changes.Blocks, m)
	}
	for r, row := range rows {
		from := new
		at := row[1]
		if at < 0 {
			from, at = old, row[0]
		}
		line := &document.Block{ID: id + "/" + strconv.Itoa(r), Kind: "row", RowHeight: from.Children[at].RowHeight}
		if row[0] >= 0 && row[1] >= 0 && old.Children[row[0]].RowHeight != line.RowHeight {
			notes = mergeNotes(notes, []string{i18n.T("行高")})
		}
		for i, col := range cols {
			var before, after *document.Block
			if row[0] >= 0 && col[0] >= 0 {
				before = cellAt(old, row[0], col[0])
			}
			if row[1] >= 0 && col[1] >= 0 {
				after = cellAt(new, row[1], col[1])
			}
			cell := document.NewBlock("cell", "")
			cellID := line.ID + "/" + strconv.Itoa(i)
			switch {
			case covered[after]: // what was in it shows in the cell over it
				cell = after.Clone()
			case before != nil && after != nil:
				before = spannedCell(old, before, after, row[0], col[0])
				cell = after.Clone()
				runs, spans, styles := mergeRuns(before, after)
				cell.Runs = runs
				for _, sp := range spans {
					sp.BlockID = cellID
					c.out.Changes.Spans = append(c.out.Changes.Spans, sp)
				}
				c.note(cellID, joinNotes(styles))
				notes = mergeNotes(notes, blockNotes(before, after))
			case after != nil:
				cell = after.Clone()
			case before != nil:
				cell = before.Clone()
			}
			stamp(cell, cellID)
			line.Children = append(line.Children, cell)
			if row[0] >= 0 && row[1] >= 0 && col[1] < 0 {
				mark(ChangeBlock{Target: ChangeTableCell, Row: r, Col: i, Kind: ChangeRemoved})
			} else if row[0] >= 0 && row[1] >= 0 && col[0] < 0 {
				mark(ChangeBlock{Target: ChangeTableCell, Row: r, Col: i, Kind: ChangeAdded})
			}
		}
		if row[1] < 0 {
			mark(ChangeBlock{Target: ChangeTableRow, Row: r, Kind: ChangeRemoved})
		} else if row[0] < 0 {
			mark(ChangeBlock{Target: ChangeTableRow, Row: r, Kind: ChangeAdded})
		}
		b.Children = append(b.Children, line)
	}
	return b, notes
}

// spannedCell is the cell before at row and col of table with what was in all
// the cells that after takes the place of, as when cells are merged.
func spannedCell(table, before, after *document.Block, row, col int) *document.Block {
	cols, rows := document.Span(after)
	var runs []document.Run
	for r := row; r < row+rows; r++ {
		for c := col; c < col+cols; c++ {
			cell := cellAt(table, r, c)
			if cell.Text() == "" {
				continue
			}
			if len(runs) > 0 {
				runs = append(runs, document.Run{Text: "\n"})
			}
			runs = append(runs, cell.Runs...)
		}
	}
	before = before.Clone()
	before.Runs = document.Compact(runs)
	return before
}

func cellAt(table *document.Block, row, col int) *document.Block {
	if row < len(table.Children) && col < len(table.Children[row].Children) {
		return table.Children[row].Children[col]
	}
	return document.NewBlock("cell", "")
}

// matchColumns pairs the columns of two tables by their headers, or by what is
// in them. -1 stands for a column only the other table has.
func matchColumns(old, new *document.Block) [][2]int {
	n, m := len(old.Children[0].Children), len(new.Children[0].Children)
	head := func(t *document.Block, count int) []string {
		out := make([]string, count)
		for i := range out {
			out[i] = strings.TrimSpace(cellAt(t, 0, i).Text())
		}
		return out
	}
	a, b := head(old, n), head(new, m)
	pairs := align(a, b)
	if old.NoHeader || new.NoHeader || len(pairs) == 0 {
		texts := func(t *document.Block, count int) []words {
			out := make([]words, count)
			for i := range out {
				var text strings.Builder
				for r := range t.Children {
					text.WriteString(cellAt(t, r, i).Text() + "\n")
				}
				out[i] = wordsOf(text.String())
			}
			return out
		}
		x, y := texts(old, n), texts(new, m)
		pairs = bestPairs(n, m, func(i, j int) float32 {
			if l := x[i].likeness(y[j]); l >= sameText {
				return l
			}
			return 0
		}, func(int, int) (bool, int) { return true, 0 })
	}
	if len(pairs) == 0 {
		for i := range min(n, m) {
			pairs = append(pairs, [2]int{i, i})
		}
	}
	return withRest(pairs, n, m, true)
}

// withRest adds to pairs the items that have no pair. With renamed, as many
// items on both sides between two pairs are pairs too.
func withRest(pairs [][2]int, n, m int, renamed bool) [][2]int {
	var out [][2]int
	i, j := 0, 0
	rest := func(i1, j1 int) {
		if renamed && i1-i == j1-j {
			for ; i < i1; i, j = i+1, j+1 {
				out = append(out, [2]int{i, j})
			}
			return
		}
		for ; i < i1; i++ {
			out = append(out, [2]int{i, -1})
		}
		for ; j < j1; j++ {
			out = append(out, [2]int{-1, j})
		}
	}
	for _, p := range pairs {
		rest(p[0], p[1])
		out = append(out, p)
		i, j = p[0]+1, p[1]+1
	}
	rest(n, m)
	return out
}

// matchRows pairs the rows of two tables by what their common columns say, the
// first of them above all.
func matchRows(old, new *document.Block, cols [][2]int) [][2]int {
	var common [][2]int
	for _, c := range cols {
		if c[0] >= 0 && c[1] >= 0 {
			common = append(common, c)
		}
	}
	texts := func(t *document.Block, side int) (lines []string, cells [][]words) {
		lines, cells = make([]string, len(t.Children)), make([][]words, len(t.Children))
		for r := range t.Children {
			for _, c := range common {
				text := strings.TrimSpace(cellAt(t, r, c[side]).Text())
				lines[r] += text + "\x00"
				cells[r] = append(cells[r], wordsOf(text))
			}
		}
		return lines, cells
	}
	oldLines, a := texts(old, 0)
	newLines, b := texts(new, 1)
	// The header is a pair of its own whatever it says.
	first := 0
	var pairs [][2]int
	if !old.NoHeader && !new.NoHeader {
		first = 1
		pairs = append(pairs, [2]int{0, 0})
	}
	i, j := first, first
	near := func(i1, j1 int) {
		for _, p := range bestPairs(i1-i, j1-j, func(x, y int) float32 {
			var sum, weight float32
			for k := range common {
				w := float32(1)
				if k == 0 {
					w = 2
				}
				weight += w
				sum += w * a[i+x][k].likeness(b[j+y][k])
			}
			if weight == 0 || sum/weight < .4 {
				return 0
			}
			return sum / weight
		}, func(int, int) (bool, int) { return true, 0 }) {
			pairs = append(pairs, [2]int{i + p[0], j + p[1]})
		}
	}
	for _, p := range align(oldLines[first:], newLines[first:]) {
		near(p[0]+first, p[1]+first)
		pairs = append(pairs, [2]int{p[0] + first, p[1] + first})
		i, j = p[0]+first+1, p[1]+first+1
	}
	near(len(a), len(b))
	return withRest(pairs, len(a), len(b), false)
}
