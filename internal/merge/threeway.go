package merge

import (
	"slices"
	"strings"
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

	// What a document says about itself at its top is not compared with its text.
	// The blank line below comes and goes with it.
	b, l, r := FrontMatter(base), FrontMatter(local), FrontMatter(remote)
	if (l == 0) != (r == 0) {
		b, l, r = b+blankAfter(base, b), l+blankAfter(local, l), r+blankAfter(remote, r)
	}

	marks := [2][]mark{marksOf(local[l:]), marksOf(remote[r:])}
	texts := [3]passage{
		newPassage(base[b:], marksOf(base[b:])),
		newPassage(local[l:], marks[0]),
		newPassage(remote[r:], marks[1]),
	}

	// When no prior baseline exists (e.g. two devices independently created the
	// same filename before their first sync), synthesize common LCS lines of
	// local and remote as the anchor spine so unchanged paragraphs are not
	// painted as one monolithic conflict block.
	apart := len(base) == 0 && len(local) > 0 && len(remote) > 0
	if apart {
		base = sameProperties(local[:l], remote[:r])
		b = len(base)
		texts[0] = common(texts[1], texts[2])
		base = append(base, texts[0].lines...)
	}

	chunks, yaml := alignLines(texts[0], texts[1], texts[2]), alignProperties(base[:b], local[:l], remote[:r])
	if apart {
		leaveOpen(chunks)
		leaveOpen(yaml)
	}
	tie(chunks, marks)
	chunks = append(yaml, chunks...)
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
func newPassage(lines []string, marks []mark) passage {
	p := passage{lines: lines, keys: slices.Clone(lines)}
	keySchema(lines, p.keys)
	for _, m := range marks {
		if m.open {
			p.keys[m.line] += "\x00"
		}
	}
	return p
}

// alignLines aligns three versions at the lines that all of them have.
func alignLines(was, left, right passage) []Chunk {
	base, local, remote := was.lines, left.lines, right.lines
	b2l := matchAnchors(was.keys, left.keys)
	b2r := matchAnchors(was.keys, right.keys)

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

	// Any line with text counts more than all blank ones: otherwise what one
	// side added above a paragraph meets what the other one added below it.
	text := int32(min(len(ma), len(mb)) + 1)
	dp := make([][]int32, len(ma)+1)
	for i := range dp {
		dp[i] = make([]int32, len(mb)+1)
	}
	for i := len(ma) - 1; i >= 0; i-- {
		weight := text
		if strings.TrimSpace(ma[i]) == "" {
			weight = 1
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

// common is what a and b both have.
func common(a, b passage) passage {
	var out passage
	for i, j := range matchAnchors(a.keys, b.keys) {
		if j >= 0 {
			out.lines, out.keys = append(out.lines, a.lines[i]), append(out.keys, a.keys[i])
		}
	}
	return out
}
