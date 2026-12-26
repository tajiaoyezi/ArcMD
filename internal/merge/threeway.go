package merge

import (
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ChunkKind classifies a 3-way merge region across Left (Yours), Base, and Right (Theirs).
type ChunkKind uint8

const (
	ChunkUnchanged ChunkKind = iota
	ChunkLeftOnly            // Only Left changed relative to Base
	ChunkRightOnly           // Only Right changed relative to Base
	ChunkBothSame            // Both Left and Right made the exact same change
	ChunkConflict            // Both Left and Right changed Base in different ways
)

// Chunk is one aligned region across Base, Left (Yours), and Right (Theirs).
type Chunk struct {
	Kind ChunkKind

	BaseLines   []string
	LeftLines   []string
	RightLines  []string
	ResultLines []string

	LeftStart int // 0-based line of the Left text the region starts at

	tie int // regions with the same one, unless 0, are taken or left together
}

// Session is a 3-way merge between Left (Yours), Base, and Right (Theirs).
type Session struct {
	BaseLines       []string
	Chunks          []Chunk
	TrailingNewline bool
}

// NewSession constructs a 3-way merge session from base, local (Left/Yours),
// and remote (Right/Theirs). Every region says what base says until
// ApplyNonConflicting takes the changes of a single side.
func NewSession(baseText, localText, remoteText string) *Session {
	trailingNL := strings.HasSuffix(localText, "\n") || strings.HasSuffix(remoteText, "\n") || strings.HasSuffix(baseText, "\n")
	base := SplitLines(baseText)
	local := SplitLines(localText)
	remote := SplitLines(remoteText)
	if len(base) > 0 {
		remote = ownFootnotes(base, local, remote)
	}

	// What a document says about itself at its top is not compared with its text.
	// The blank line below comes and goes with it.
	b, l, r := FrontMatter(base), FrontMatter(local), FrontMatter(remote)
	if (l == 0) != (r == 0) {
		b, l, r = b+blankAfter(base, b), l+blankAfter(local, l), r+blankAfter(remote, r)
	}

	texts := [3]passage{newPassage(base[b:]), newPassage(local[l:]), newPassage(remote[r:])}
	b2l, b2r := matchLines(texts[0], texts[1]), matchLines(texts[0], texts[2])

	// When no prior baseline exists (e.g. two devices independently created the
	// same filename before their first sync), synthesize common LCS lines of
	// local and remote as the anchor spine so unchanged paragraphs are not
	// painted as one monolithic conflict block.
	apart := len(base) == 0 && len(local) > 0 && len(remote) > 0
	if apart {
		base = sameProperties(local[:l], remote[:r])
		b = len(base)
		texts[0], b2l, b2r = common(texts[1], texts[2])
		base = append(base, texts[0].lines...)
	}

	setApart(texts[0].lines, texts[1].lines, texts[2].lines, b2l, b2r)
	setApart(texts[0].lines, texts[2].lines, texts[1].lines, b2r, b2l)
	chunks, yaml := alignLines(texts[0], texts[1], texts[2], b2l, b2r), alignProperties(base[:b], local[:l], remote[:r])
	if apart {
		leaveOpen(chunks)
		leaveOpen(yaml)
	}
	askTwice(chunks)
	chunks = append(yaml, keepWhole(chunks)...)
	left := 0
	for i := range chunks {
		chunks[i].LeftStart = left
		left += len(chunks[i].LeftLines)
	}
	return &Session{BaseLines: base, Chunks: chunks, TrailingNewline: trailingNL}
}

// leaveOpen makes conflicts of what only one of two versions has. Without the
// one they began with, nobody knows whether it was added there or deleted on
// the other side.
func leaveOpen(chunks []Chunk) {
	blank := func(lines []string) bool {
		return !slices.ContainsFunc(lines, func(l string) bool { return strings.TrimSpace(l) != "" })
	}
	for i := range chunks {
		if ch := &chunks[i]; (ch.Kind == ChunkLeftOnly || ch.Kind == ChunkRightOnly) && !(blank(ch.LeftLines) && blank(ch.RightLines)) {
			ch.Kind = ChunkConflict
		}
	}
}

// newChunk is a region where three versions have these lines.
func newChunk(base, left, right []string) Chunk {
	kind := ChunkConflict
	switch sameLeft, sameRight := slices.Equal(left, base), slices.Equal(right, base); {
	case sameLeft && sameRight:
		kind = ChunkUnchanged
	case sameRight:
		kind = ChunkLeftOnly
	case sameLeft:
		kind = ChunkRightOnly
	case slices.Equal(left, right):
		kind = ChunkBothSame
	}
	return Chunk{
		Kind:        kind,
		BaseLines:   slices.Clone(base),
		LeftLines:   slices.Clone(left),
		RightLines:  slices.Clone(right),
		ResultLines: slices.Clone(base),
	}
}

// passage is what stands below the YAML of a version.
type passage struct {
	lines []string
	keys  []string // what each line is compared by
}

// newPassage tells the fences of code apart by whether it begins or ends there,
// and the lines of a database by what they are about.
func newPassage(lines []string) passage {
	p := passage{lines: lines, keys: slices.Clone(lines)}
	keySchema(lines, p.keys)
	for _, m := range marksOf(lines) {
		if m.open {
			p.keys[m.line] += "\x00"
		}
	}
	return p
}

// setApart keeps what one side wrote or deleted above a paragraph apart from the
// paragraph itself, where the other side changed or deleted that one: the empty
// lines between them, which are matched with those above, are matched with those
// below. Where the other side wrote something there too, they stay: that is the
// same place. And so is what one side wrote below a paragraph, where the other
// side deleted that one, wrote something below it as well, or put a title there.
func setApart(base, side, other []string, b2s, b2o []int) {
	blank := func(l string) bool { return strings.TrimSpace(l) == "" }
	// instead is what the other side has in the place of the lines from line from
	// to line to, and many whether it has as many paragraphs there.
	instead := func(from, to int) []string {
		first, last := 0, len(other)
		if from > 0 {
			first = b2o[from-1] + 1
		}
		if to < len(base) {
			last = b2o[to]
		}
		return other[first:last]
	}
	many := func(from, to int) bool {
		is := instead(from, to)
		return len(paragraphs(is, 0, len(is))) == len(paragraphs(base, from, to))
	}
	titled := func(lines []string) bool { return len(sectionsOf(passage{lines: lines})) > 1 }
	for i := 0; i < len(base); i++ {
		from := i
		for i < len(base) && blank(base[i]) && b2s[i] >= 0 && b2o[i] >= 0 && (i == from || b2s[i] == b2s[i-1]+1 && b2o[i] == b2o[i-1]+1) {
			i++
		}
		n := i - from
		if n == 0 || i == len(base) || blank(base[i]) {
			continue
		}
		at := b2s[i-1] + 1 // in side
		if next := b2s[i]; next > at && !blank(side[at]) {
			// It wrote something between two paragraphs.
			above := from
			for above > 0 && b2o[above-1] < 0 {
				above--
			}
			end := i
			for end < len(base) && b2o[end] < 0 {
				end++
			}
			switch {
			case above < from && (!many(above, from) || titled(instead(above, from)) && !titled(base[above:from])):
				for k := from; k < i; k++ {
					b2o[k] = -1
				}
			case end > i && next-n >= at && slices.Equal(side[next-n:next], base[from:i]) && (many(i, end) || b2o[i-1]+1 == endOf(b2o, end, len(other))):
				for k := from; k < i; k++ {
					b2s[k] = next - (i - k)
				}
			}
			continue
		}
		below := i // the paragraph below what it deleted
		for below < len(base) && b2s[below] < 0 {
			below++
		}
		if below == i || below == len(base) || b2s[below] != at || b2o[below] >= 0 || b2o[below-1] < 0 || below-n < i || !slices.Equal(base[below-n:below], base[from:i]) {
			continue
		}
		end := below
		for end < len(base) && b2o[end] < 0 {
			end++
		}
		if many(below, end) {
			for k := range n {
				b2s[below-n+k], b2s[from+k] = b2s[from+k], -1
			}
		}
	}
}

// endOf is where line i of the base stands on a side with n lines.
func endOf(b2o []int, i, n int) int {
	if i < len(b2o) {
		return b2o[i]
	}
	return n
}

// alignLines aligns three versions at the lines that all of them have: line i
// of was is line b2l[i] of left and line b2r[i] of right.
func alignLines(was, left, right passage, b2l, b2r []int) []Chunk {
	base, local, remote := was.lines, left.lines, right.lines

	// Common anchors are base indices matched monotonically in BOTH local and remote.
	type anchor struct {
		b, l, r int
	}
	var anchors []anchor
	for bi := 0; bi < len(base); bi++ {
		if b2l[bi] >= 0 && b2r[bi] >= 0 {
			anchors = append(anchors, anchor{b: bi, l: b2l[bi], r: b2r[bi]})
		}
	}

	var chunks []Chunk
	pb, pl, pr := 0, 0, 0

	emitChange := func(bEnd, lEnd, rEnd int) {
		if bEnd > pb || lEnd > pl || rEnd > pr {
			chunks = append(chunks, newChunk(base[pb:bEnd], local[pl:lEnd], remote[pr:rEnd]))
		}
	}

	i := 0
	for i < len(anchors) {
		a := anchors[i]
		if a.b > pb || a.l > pl || a.r > pr {
			emitChange(a.b, a.l, a.r)
		}
		// Coalesce contiguous unchanged anchors into one ChunkUnchanged run.
		j := i + 1
		for j < len(anchors) &&
			anchors[j].b == anchors[j-1].b+1 &&
			anchors[j].l == anchors[j-1].l+1 &&
			anchors[j].r == anchors[j-1].r+1 {
			j++
		}
		runLen := j - i
		same := base[a.b : a.b+runLen]
		chunks = append(chunks, newChunk(same, same, same))
		pb = a.b + runLen
		pl = a.l + runLen
		pr = a.r + runLen
		i = j
	}
	if pb < len(base) || pl < len(local) || pr < len(remote) {
		emitChange(len(base), len(local), len(remote))
	}
	return chunks
}

// ApplyNonConflicting takes what only one side changed, and what both changed
// alike, and leaves true conflicts to the user. It returns how many regions
// that were.
func (s *Session) ApplyNonConflicting() int {
	applied := 0
	for i := range s.Chunks {
		ch := &s.Chunks[i]
		switch ch.Kind {
		case ChunkLeftOnly, ChunkBothSame:
			ch.ResultLines = slices.Clone(ch.LeftLines)
		case ChunkRightOnly:
			ch.ResultLines = slices.Clone(ch.RightLines)
		default:
			continue
		}
		applied++
	}
	return applied
}

// UnresolvedConflicts returns the number of conflicts.
func (s *Session) UnresolvedConflicts() int {
	n := 0
	for i := range s.Chunks {
		if s.Chunks[i].Kind == ChunkConflict {
			n++
		}
	}
	return n
}

// ResultText returns the merged text, where conflicts say what base says.
func (s *Session) ResultText() string {
	var lines []string
	for i := range s.Chunks {
		lines = append(lines, s.Chunks[i].ResultLines...)
	}
	return JoinLines(lines, s.TrailingNewline)
}

// matchText returns a mapping from each index in a to that of the same line in
// b, or -1. A line that stands more than once, or that says nothing, does not
// tell which of them it is. It is matched next to one that is certain, and
// between paragraphs that are versions of each other. Anywhere else a paragraph
// that one side changed would be taken for the one above it, and be lost.
//
// Where a line could go on from the certain one above it as well as from the one
// below, it is the one above that counts, on both sides: what they write in the
// same place is only seen to be there when they are matched in the same way.
func matchText(a, b []string) []int {
	inA, inB := countOf(a), countOf(b)
	m := matchAnchors(a, b)
	i, j := 0, 0
	for k := 0; k <= len(a); k++ {
		l := len(b)
		if k < len(a) {
			if l = m[k]; l < 0 || inA[a[k]] > 1 || inB[a[k]] > 1 || saysNothing(a[k]) {
				continue
			}
		}
		// What goes on from the certain lines is certain, too, if it is a whole
		// paragraph on both sides or on neither.
		from, to := i, k
		at := func(n int) int { return j + n - i }   // in b, counted from above
		up := func(n int) int { return l - (k - n) } // and from below
		for from < k && at(from) < l && a[from] == b[at(from)] {
			from++
		}
		for from > i && parted(a, from) != parted(b, at(from)) {
			from--
		}
		for to > from && up(to) > at(from) && a[to-1] == b[up(to)-1] {
			to--
		}
		for to < k && parted(a, to) != parted(b, up(to)) {
			to++
		}
		some := slices.ContainsFunc(m[from:to], func(at int) bool { return at >= 0 })
		for n := i; n < from; n++ {
			m[n] = at(n)
		}
		for n := to; n < k; n++ {
			m[n] = up(n)
		}
		if some {
			for n, is := range matchBetween(a[from:to], b[at(from):up(to)], from > 0 && !parted(a, from), to < len(a) && !parted(a, to)) {
				if m[from+n] = -1; is >= 0 {
					m[from+n] = at(from) + is
				}
			}
		}
		i, j = k+1, l+1
	}
	return m
}

// countOf is how often each line stands in lines.
func countOf(lines []string) map[string]int {
	n := make(map[string]int, len(lines))
	for _, line := range lines {
		n[line]++
	}
	return n
}

// parted reports whether no paragraph goes on from the line before n to line n.
func parted(lines []string, n int) bool {
	return n == 0 || n == len(lines) || strings.TrimSpace(lines[n-1]) == "" || strings.TrimSpace(lines[n]) == ""
}

// saysNothing reports whether a line, by its key, is an empty one, or only
// begins or ends what holds other lines.
func saysNothing(key string) bool {
	return strings.HasSuffix(key, "\x00") || strings.HasPrefix(strings.TrimSpace(key), "</") ||
		!strings.ContainsFunc(key, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}

// matchBetween is matchText for what stands between two lines that are certain, or
// below the last or above the first of them. With above, or below, a paragraph
// goes on from there.
func matchBetween(a, b []string, above, below bool) []int {
	m := make([]int, len(a))
	for i := range m {
		m[i] = -1
	}
	blank := func(line string) bool { return strings.TrimSpace(line) == "" }
	from := 0
	for from < min(len(a), len(b)) && a[from] == b[from] && blank(a[from]) {
		m[from] = from
		from++
	}
	endA, endB := len(a), len(b)
	for endA > from && endB > from && a[endA-1] == b[endB-1] && blank(a[endA-1]) {
		endA, endB = endA-1, endB-1
		m[endA] = endB
	}
	next := from // of b, which nothing is matched with yet
	x, y := paragraphs(a, from, endA), paragraphs(b, from, endB)
	for _, pair := range versions(a, b, x, y, above && from == 0, below && endA == len(a)) {
		p, q := x[pair[0]], y[pair[1]]
		for i, j := p.From-1, q.From-1; i >= from && j >= next && m[i] < 0 && a[i] == b[j]; i, j = i-1, j-1 {
			m[i] = j
		}
		for i, j := range matchAnchors(a[p.From:p.To], b[q.From:q.To]) {
			if j >= 0 {
				m[p.From+i] = q.From + j
			}
		}
		next = q.To
		for i := p.To; i < endA && next < endB && a[i] == b[next] && blank(a[i]); i++ {
			m[i] = next
			next++
		}
	}
	return m
}

// paragraphs are the lines from to end without the empty ones.
func paragraphs(lines []string, from, end int) []LineRange {
	var out []LineRange
	for i := from; i < end; i++ {
		switch {
		case strings.TrimSpace(lines[i]) == "":
		case len(out) > 0 && out[len(out)-1].To == i:
			out[len(out)-1].To = i + 1
		default:
			out = append(out, LineRange{i, i + 1})
		}
	}
	return out
}

// versions pairs paragraphs x of a with those y of b that are the same ones,
// whatever changed about them, from the top and from the bottom: they have more
// in common than either has with the others around, and no words went from one
// to the next. The first ones, or the last, may go on from a line that is
// certain.
func versions(a, b []string, x, y []LineRange, above, below bool) (pairs [][2]int) {
	words := func(lines []string, all []LineRange) []map[string]int {
		out := make([]map[string]int, len(all))
		for i, p := range all {
			out[i] = wordsOf(lines[p.From:p.To])
		}
		return out
	}
	inA, inB := words(a, x), words(b, y)
	alike := func(i, j int) bool {
		if above && i == 0 && j == 0 && x[0].From == 0 && y[0].From == 0 || below && i == len(x)-1 && j == len(y)-1 && x[i].To == len(a) && y[j].To == len(b) {
			return true
		}
		const around = 8 // how far to look
		own := likeness(inA[i], inB[j])
		if own < sameLeast {
			return false
		}
		for k := max(0, j-around); k < min(len(y), j+around+1); k++ {
			if likeness(inA[i], inB[k]) >= own && !maps.Equal(inB[k], inB[j]) {
				return false
			}
		}
		for k := max(0, i-around); k < min(len(x), i+around+1); k++ {
			if likeness(inA[k], inB[j]) >= own && !maps.Equal(inA[k], inA[i]) {
				return false
			}
		}
		return true
	}
	top, i, j := 0, len(x), len(y)
	for top < min(i, j) && alike(top, top) {
		top++
	}
	for i > top && j > top && alike(i-1, j-1) {
		i, j = i-1, j-1
	}

	var parts []change
	put := func(was, is map[string]int, pair ...[2]int) {
		p := newChange(was, is, pair)
		for n := len(parts); n > 0 && (moved(parts[n-1], p) || moved(p, parts[n-1])); n = len(parts) {
			p = newChange(sum(parts[n-1].was, p.was), sum(parts[n-1].is, p.is), nil)
			parts = parts[:n-1]
		}
		parts = append(parts, p)
	}
	for k := range top {
		put(inA[k], inB[k], [2]int{k, k})
	}
	if top < max(i, j) {
		put(sum(inA[top:i]...), sum(inB[top:j]...))
	}
	for ; i < len(x); i, j = i+1, j+1 {
		put(inA[i], inB[j], [2]int{i, j})
	}
	for _, p := range parts {
		pairs = append(pairs, p.pair...)
	}
	return pairs
}

// moved reports whether words went from one paragraph to another: most of what
// is gone from the first came to the second, or most of all that the one had or
// the other has.
func moved(from, to change) bool {
	most := func(a, b map[string]int) bool {
		common, all := 0, 0
		for word, n := range a {
			common, all = common+min(n, b[word]), all+n
		}
		return common >= 3 && 2*common >= all
	}
	return most(from.gone, to.came) || most(to.came, from.gone) || most(from.was, to.came) || most(to.is, from.gone)
}

// change is what became of the words of paragraphs.
type change struct {
	was, is, gone, came map[string]int
	pair                [][2]int // the two paragraphs, if it is one that changed
}

func newChange(was, is map[string]int, pair [][2]int) change {
	return change{was, is, without(was, is), without(is, was), pair}
}

// without returns what a has more of than b.
func without(a, b map[string]int) map[string]int {
	out := map[string]int{}
	for word, n := range a {
		if n > b[word] {
			out[word] = n - b[word]
		}
	}
	return out
}

func sum(all ...map[string]int) map[string]int {
	out := map[string]int{}
	for _, words := range all {
		for word, n := range words {
			out[word] += n
		}
	}
	return out
}

// wordsOf counts the words of lines, and the characters that are none.
func wordsOf(lines []string) map[string]int {
	words := map[string]int{}
	for _, line := range lines {
		word := 0 // where one begins
		for i, r := range line {
			if (unicode.IsLetter(r) || unicode.IsDigit(r)) && !unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai) {
				continue
			}
			if word < i {
				words[line[word:i]]++
			}
			if word = i + utf8.RuneLen(r); !unicode.IsSpace(r) {
				words[string(r)]++
			}
		}
		if word < len(line) {
			words[line[word:]]++
		}
	}
	return words
}

// likeness is the share of words that two texts have in common.
func likeness(a, b map[string]int) float64 {
	common, all := 0, 0
	for word, n := range a {
		common, all = common+min(n, b[word]), all+n
	}
	for _, n := range b {
		all += n
	}
	return 2 * float64(common) / float64(max(all, 1))
}

// matchAnchors returns a mapping from each index in a to its matched LCS index
// in b, or -1 if unmatched.
func matchAnchors(a, b []string) []int {
	m := make([]int, len(a))
	for i := range m {
		m[i] = -1
	}
	if len(a) == 0 || len(b) == 0 {
		return m
	}

	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		m[head] = head
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		m[len(a)-1-tail] = len(b) - 1 - tail
		tail++
	}

	ma := a[head : len(a)-tail]
	mb := b[head : len(b)-tail]
	if len(ma) == 0 || len(mb) == 0 {
		return m
	}
	if len(ma)*len(mb) > 4_000_000 {
		// Too long to compare every line with every other one. The lines that
		// both have once split them into parts that are short enough.
		pairs := uniqueAnchors(ma, mb)
		if len(pairs) == 0 {
			return m
		}
		i, j := 0, 0
		for _, p := range append(pairs, [2]int{len(ma), len(mb)}) {
			for k, l := range matchAnchors(ma[i:p[0]], mb[j:p[1]]) {
				if l >= 0 {
					m[head+i+k] = head + j + l
				}
			}
			if p[0] < len(ma) {
				m[head+p[0]] = head + p[1]
			}
			i, j = p[0]+1, p[1]+1
		}
		return m
	}

	// A line that stands there once counts more than all others, one that says
	// something more than those that do not, and any of these more than all blank
	// ones: otherwise what one side added above a paragraph meets what the other
	// one added below it.
	more := int64(min(len(ma), len(mb)) + 1)
	inA, inB := countOf(ma), countOf(mb)
	dp := make([][]int64, len(ma)+1)
	for i := range dp {
		dp[i] = make([]int64, len(mb)+1)
	}
	for i := len(ma) - 1; i >= 0; i-- {
		weight := more
		switch line := ma[i]; {
		case strings.TrimSpace(line) == "":
			weight = 1
		case saysNothing(line):
		case inA[line] == 1 && inB[line] == 1:
			weight = more * more * more
		default:
			weight = more * more
		}
		for j := len(mb) - 1; j >= 0; j-- {
			if ma[i] == mb[j] {
				dp[i][j] = dp[i+1][j+1] + weight
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(ma) && j < len(mb) {
		switch {
		case ma[i] == mb[j]:
			m[head+i] = head + j
			i++
			j++
		case dp[i][j+1] >= dp[i+1][j]:
			j++
		default:
			i++
		}
	}
	return m
}

// uniqueAnchors pairs the lines that stand once in a and once in b, as many of
// them as keep their order.
func uniqueAnchors(a, b []string) [][2]int {
	type line struct{ inA, inB, at int }
	lines := make(map[string]*line, len(b))
	for j, text := range b {
		if l := lines[text]; l != nil {
			l.inB++
		} else {
			lines[text] = &line{inB: 1, at: j}
		}
	}
	for _, text := range a {
		if l := lines[text]; l != nil {
			l.inA++
		}
	}
	// ends[n] is the pair that ends the best run of n+1 pairs so far, and
	// before[p] the pair that comes before p in its run.
	var pairs [][2]int
	var ends, before []int
	for i, text := range a {
		l := lines[text]
		if l == nil || l.inA != 1 || l.inB != 1 {
			continue
		}
		n, _ := slices.BinarySearchFunc(ends, l.at, func(end, at int) int { return pairs[end][1] - at })
		prev := -1
		if n > 0 {
			prev = ends[n-1]
		}
		if n == len(ends) {
			ends = append(ends, len(pairs))
		} else {
			ends[n] = len(pairs)
		}
		pairs, before = append(pairs, [2]int{i, l.at}), append(before, prev)
	}
	if len(ends) == 0 {
		return nil
	}
	run := make([][2]int, len(ends))
	for n, p := len(ends)-1, ends[len(ends)-1]; p >= 0; n, p = n-1, before[p] {
		run[n] = pairs[p]
	}
	return run
}

// common is what a and b both have, and which lines of them that is.
func common(a, b passage) (out passage, inA, inB []int) {
	for i, j := range matchLines(a, b) {
		if j >= 0 {
			out.lines, out.keys = append(out.lines, a.lines[i]), append(out.keys, a.keys[i])
			inA, inB = append(inA, i), append(inB, j)
		}
	}
	return out, inA, inB
}
