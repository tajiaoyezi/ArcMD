package merge

import (
	"cmp"
	"slices"
	"sort"
)

// LineRange is a half-open range of 0-based line indices, [From, To).
// Callers converting inclusive line spans (such as BlockLineSpans, whose
// EndLine includes the last line of the block) should set From = StartLine
// and To = EndLine + 1.
type LineRange struct {
	From, To int
}

// Origin identifies which side contributed an automatically merged change.
type Origin uint8

const (
	OriginLocal Origin = iota
	OriginRemote
	OriginBoth
)

// MergedChange is one change that was applied without asking inside a
// non-conflict Part. Replacing Part.Lines[From:To] with Base undoes it.
type MergedChange struct {
	From, To int // range in Part.Lines; From == To for a deletion
	Origin   Origin
	Base     []string // the lines it replaced; empty for an insertion

	// Tie is the same, unless 0, for changes of any Parts that can only be undone
	// together: they are the beginning and the end of what holds the lines between.
	Tie int
}

// Part is a stretch of the merged document: lines both sides agree on, or a
// conflict expanded to whole top-level blocks where the user has to choose.
type Part struct {
	Conflict bool
	Lines    []string       // merged text when Conflict is false
	Merged   []MergedChange // auto-merged changes in Lines, when Conflict is false
	Base     []string       // B* lines matching Local and Remote, when Conflict is true
	Local    []string       // whole blocks as this device has them, when Conflict is true
	Remote   []string       // whole blocks as the remote has them, when Conflict is true
	Before   []string       // Base without what was merged into it; nil when that is nothing
}

// Places merges base, local, and remote and expands every conflict to whole
// top-level blocks so no conflict boundary splits a block on either side.
//
// blocks returns the line ranges of every top-level block of text, in order
// and without overlaps. Block boundaries are determined solely from L* and R*
// (never expanded for B*). When blocks is nil or returns no ranges, Places
// falls back to the line-level conflict boundaries from Session. With blocks, a
// conflict also has both the line an HTML element begins at and the one it ends
// at, or neither of them.
//
// For each non-conflict Part, Merged records every auto-merged chunk that lies
// wholly inside that Part, in order and without overlaps. Auto-merged chunks
// that fall wholly or partially into a conflict are omitted because they cannot
// be undone independently. A pure deletion sitting on the boundary between a
// non-conflict Part and a conflict attaches to that adjacent non-conflict Part,
// unless it took its lines out of the block in conflict; a pure deletion with no
// adjacent non-conflict Part (for example, between two adjacent conflicts, or at
// the start or end of the document next to a conflict) is omitted because there
// is no non-conflict Part to attach it to.
// When all content is automatically deleted without conflicts, Places still
// returns a single non-conflict Part with empty Lines and non-empty Merged so
// the deletion can be undone.
//
// Lines are split with SplitLines and can be reassembled with JoinLines using
// the returned trailingNewline, which follows the same rule as Session.
func Places(base, local, remote string, blocks func(text string) []LineRange) (parts []Part, trailingNewline bool) {
	s := NewSession(base, local, remote)
	s.ApplyNonConflicting()
	return placesFromSession(s, blocks), s.TrailingNewline
}

type autoChunk struct {
	atomFrom int
	atomTo   int
	origin   Origin
	base     []string
	tie      int
}

func chunkOrigin(kind ChunkKind) (Origin, bool) {
	switch kind {
	case ChunkLeftOnly:
		return OriginLocal, true
	case ChunkRightOnly:
		return OriginRemote, true
	case ChunkBothSame:
		return OriginBoth, true
	default:
		return 0, false
	}
}

// placesFromSession expands the unresolved conflicts of an already auto-merged
// Session to whole top-level blocks. It is separated from Places so callers in
// tests can benchmark and exercise block expansion independently of NewSession.
func placesFromSession(s *Session, blocks func(text string) []LineRange) []Part {
	if s == nil {
		return nil
	}

	atomCount := 0
	bCount := 0
	lCount := 0
	rCount := 0
	hasConflict := false
	for i := range s.Chunks {
		ch := &s.Chunks[i]
		if ch.Kind == ChunkConflict {
			hasConflict = true
			atomCount++
			bCount += len(ch.BaseLines)
			lCount += len(ch.LeftLines)
			rCount += len(ch.RightLines)
		} else {
			n := len(ch.ResultLines)
			atomCount += n
			bCount += n
			lCount += n
			rCount += n
		}
	}

	// Without conflicts, every chunk is already agreed and no block parsing is
	// needed. Keep a single non-conflict Part even when Lines is empty if any
	// auto-merged deletion occurred, so callers can still undo it.
	if !hasConflict {
		var lines []string
		if lCount > 0 {
			lines = make([]string, 0, lCount)
		}
		var merged []MergedChange
		for i := range s.Chunks {
			ch := &s.Chunks[i]
			from := len(lines)
			lines = append(lines, ch.ResultLines...)
			to := len(lines)
			if origin, ok := chunkOrigin(ch.Kind); ok {
				merged = append(merged, MergedChange{
					From:   from,
					To:     to,
					Origin: origin,
					Base:   cloneLines(ch.BaseLines),
					Tie:    ch.tie,
				})
			}
		}
		if len(lines) == 0 && len(merged) == 0 {
			return nil
		}
		return []Part{{Lines: lines, Merged: merged}}
	}

	// Build B* (auto-merged plus base conflicts), L* (auto-merged plus local
	// conflicts), and R* (auto-merged plus remote conflicts) alongside a
	// sequence of atoms. Each agreed line is one atom of length 1 on all three
	// sides, while each conflict chunk is one indivisible atom spanning
	// BaseLines on B*, LeftLines on L*, and RightLines on R*. Prefix sums
	// atomB, atomL, and atomR map each cut x in [0, atomCount] to its
	// synchronized line positions on B*, L*, and R*.
	bLines := make([]string, 0, bCount)
	lLines := make([]string, 0, lCount)
	rLines := make([]string, 0, rCount)
	atomB := make([]int, atomCount+1)
	atomL := make([]int, atomCount+1)
	atomR := make([]int, atomCount+1)
	isConflict := make([]bool, atomCount)
	var autoChunks []autoChunk
	// What stood in the place of each atom before either side changed it, and
	// what was deleted without a trace at a cut.
	was := make([][]string, atomCount)
	deleted := make(map[int][]string)

	ai := 0
	for i := range s.Chunks {
		ch := &s.Chunks[i]
		if ch.Kind == ChunkConflict {
			isConflict[ai] = true
			was[ai] = ch.BaseLines
			bLines = append(bLines, ch.BaseLines...)
			lLines = append(lLines, ch.LeftLines...)
			rLines = append(rLines, ch.RightLines...)
			ai++
			atomB[ai] = len(bLines)
			atomL[ai] = len(lLines)
			atomR[ai] = len(rLines)
			continue
		}
		aFrom := ai
		if len(ch.ResultLines) == 0 {
			deleted[ai] = append(deleted[ai], ch.BaseLines...)
		}
		for k, line := range ch.ResultLines {
			was[ai] = replacedBy(ch, k)
			bLines = append(bLines, line)
			lLines = append(lLines, line)
			rLines = append(rLines, line)
			ai++
			atomB[ai] = len(bLines)
			atomL[ai] = len(lLines)
			atomR[ai] = len(rLines)
		}
		if origin, ok := chunkOrigin(ch.Kind); ok {
			autoChunks = append(autoChunks, autoChunk{
				atomFrom: aFrom,
				atomTo:   ai,
				origin:   origin,
				base:     ch.BaseLines,
				tie:      ch.tie,
			})
		}
	}

	// A cut x is forbidden when its line position on L* or R* falls strictly
	// inside a block (From < pos < To). Partitioning atoms at the remaining valid
	// cuts yields the unique minimal expansion where no conflict splits a block
	// on either side and overlapping or same-block conflicts automatically merge.
	forbidden := make([]bool, atomCount+1)
	if blocks != nil {
		if len(lLines) > 0 {
			lBlocks := normalizeBlocks(blocks(JoinLines(lLines, s.TrailingNewline)), len(lLines))
			markForbiddenCuts(forbidden, atomL, lBlocks)
		}
		if len(rLines) > 0 {
			rBlocks := normalizeBlocks(blocks(JoinLines(rLines, s.TrailingNewline)), len(rLines))
			markForbiddenCuts(forbidden, atomR, rBlocks)
		}
		joinElements(forbidden, isConflict, append(atomSpans(elements(lLines), atomL), atomSpans(elements(rLines), atomR)...))
	}
	inConflict := conflictAtoms(forbidden, isConflict)
	taken := map[int]int{} // the deletions, by their cut, of the conflict before (-1) or after it (1)
	if blocks != nil {
		taken = tornOff(autoChunks, forbidden, inConflict, bLines, atomB, func(lines []string) []LineRange {
			return normalizeBlocks(blocks(JoinLines(lines, s.TrailingNewline)), len(lines))
		})
	}

	var parts []Part
	agreedStart := -1
	agreedEnd := -1
	autoIdx := 0
	flushAgreed := func() {
		if agreedStart < 0 || agreedEnd <= agreedStart {
			agreedStart = -1
			agreedEnd = -1
			return
		}
		baseL := atomL[agreedStart]
		endL := atomL[agreedEnd]

		// Because autoChunks are ordered by atom position and consecutive
		// non-conflict super-blocks are coalesced before flushing, an entry
		// belongs to this Part iff [atomFrom, atomTo] lies within
		// [agreedStart, agreedEnd]. This naturally excludes chunks partially or
		// wholly inside a conflict, attaches boundary deletions to their
		// adjacent non-conflict Part, and drops deletions with no adjacent
		// non-conflict Part.
		for autoIdx < len(autoChunks) && autoChunks[autoIdx].atomFrom < agreedStart {
			autoIdx++
		}
		var merged []MergedChange
		for autoIdx < len(autoChunks) && autoChunks[autoIdx].atomTo <= agreedEnd {
			ac := autoChunks[autoIdx]
			autoIdx++
			if ac.atomFrom == ac.atomTo && taken[ac.atomFrom] != 0 {
				continue
			}
			merged = append(merged, MergedChange{
				From:   atomL[ac.atomFrom] - baseL,
				To:     atomL[ac.atomTo] - baseL,
				Origin: ac.origin,
				Base:   cloneLines(ac.base),
				Tie:    ac.tie,
			})
		}

		parts = append(parts, Part{
			Lines:  slices.Clone(lLines[baseL:endL]),
			Merged: merged,
		})
		agreedStart = -1
		agreedEnd = -1
	}

	for start := 0; start < atomCount; {
		end := start + 1
		regionConflict := isConflict[start]
		for end < atomCount && forbidden[end] {
			if isConflict[end] {
				regionConflict = true
			}
			end++
		}

		if regionConflict {
			flushAgreed()
			part := Part{
				Conflict: true,
				Base:     cloneLineRange(bLines, atomB[start], atomB[end]),
				Local:    cloneLineRange(lLines, atomL[start], atomL[end]),
				Remote:   cloneLineRange(rLines, atomR[start], atomR[end]),
			}
			before := []string{}
			for x := start; x < end; x++ {
				// A deletion on the boundary is of the non-conflict Part there.
				if x > start || taken[x] > 0 || taken[x] == 0 && (len(parts) == 0 || parts[len(parts)-1].Conflict) {
					before = append(before, deleted[x]...)
				}
				before = append(before, was[x]...)
			}
			if taken[end] < 0 || end == atomCount {
				before = append(before, deleted[end]...)
			}
			if !slices.Equal(before, part.Base) {
				part.Before = before
			}
			parts = append(parts, part)
		} else if atomL[end] > atomL[start] {
			if agreedStart < 0 {
				agreedStart = start
			}
			agreedEnd = end
		}
		start = end
	}
	flushAgreed()
	return dropHalves(parts, autoChunks)
}

// atomSpans are the first and the last atom of what stands in lines.
func atomSpans(lines [][2]int, atomAt []int) [][2]int {
	atom := func(line int) int {
		return sort.Search(len(atomAt), func(x int) bool { return atomAt[x] > line }) - 1
	}
	out := make([][2]int, len(lines))
	for i, l := range lines {
		out[i] = [2]int{atom(l[0]), atom(l[1])}
	}
	return out
}

// conflictAtoms tells which atoms belong to a conflict once it is expanded.
func conflictAtoms(forbidden, isConflict []bool) []bool {
	out := make([]bool, len(isConflict))
	for start := 0; start < len(out); {
		end := start + 1
		for end < len(out) && forbidden[end] {
			end++
		}
		if slices.Contains(isConflict[start:end], true) {
			for x := start; x < end; x++ {
				out[x] = true
			}
		}
		start = end
	}
	return out
}

// joinElements forbids to cut an element of which a conflict has one end. That
// may put more ends into the conflict.
func joinElements(forbidden, isConflict []bool, spans [][2]int) {
	for again := len(spans) > 0; again; {
		again = false
		in := conflictAtoms(forbidden, isConflict)
		for _, at := range spans {
			if !in[at[0]] && !in[at[1]] {
				continue
			}
			for x := at[0] + 1; x <= at[1]; x++ {
				again = again || !forbidden[x]
				forbidden[x] = true
			}
		}
	}
}

// tornOff finds the deletions beside a conflict that took lines out of the
// block there, by reading what both sides had with these lines in it.
func tornOff(autos []autoChunk, forbidden, inConflict []bool, bLines []string, atomB []int, blocks func([]string) []LineRange) map[int]int {
	var lines []string
	at := map[int][2]int{} // the lines of the deletions, by their cut
	from := 0
	for _, ac := range autos {
		x := ac.atomFrom
		if x < ac.atomTo || ac.tie != 0 || forbidden[x] || (x == 0 || !inConflict[x-1]) && (x == len(inConflict) || !inConflict[x]) {
			continue
		}
		lines = append(lines, bLines[from:atomB[x]]...)
		from = atomB[x]
		first := len(lines)
		if d, ok := at[x]; ok {
			first = d[0]
		}
		lines = append(lines, ac.base...)
		at[x] = [2]int{first, len(lines)}
	}
	out := map[int]int{}
	if len(at) == 0 {
		return out
	}
	all := blocks(append(lines, bLines[from:]...))
	cuts := func(line int) bool {
		return slices.ContainsFunc(all, func(b LineRange) bool { return b.From < line && line < b.To })
	}
	for x, d := range at {
		switch {
		case x > 0 && inConflict[x-1] && cuts(d[0]):
			out[x] = -1
		case x < len(inConflict) && inConflict[x] && cuts(d[1]):
			out[x] = 1
		}
	}
	return out
}

// dropHalves takes out the changes of a tie that is not in parts as a whole.
func dropHalves(parts []Part, autos []autoChunk) []Part {
	missing := map[int]int{}
	for _, ac := range autos {
		if ac.tie != 0 {
			missing[ac.tie]++
		}
	}
	if len(missing) == 0 {
		return parts
	}
	for _, p := range parts {
		for _, c := range p.Merged {
			missing[c.Tie]--
		}
	}
	for i := range parts {
		parts[i].Merged = slices.DeleteFunc(parts[i].Merged, func(c MergedChange) bool { return c.Tie != 0 && missing[c.Tie] > 0 })
	}
	return parts
}

// replacedBy is what line k of an agreed chunk replaced. The lines are taken
// one for one, and the last stands for all that are left.
func replacedBy(ch *Chunk, k int) []string {
	switch {
	case k >= len(ch.BaseLines):
		return nil
	case k == len(ch.ResultLines)-1:
		return ch.BaseLines[k:]
	}
	return ch.BaseLines[k : k+1]
}

// markForbiddenCuts marks every cut x whose monotonically non-decreasing line
// position cutPos[x] lies strictly inside one of the sorted, non-overlapping
// block ranges in blocks.
func markForbiddenCuts(forbidden []bool, cutPos []int, blocks []LineRange) {
	if len(blocks) == 0 {
		return
	}
	bi := 0
	for x, pos := range cutPos {
		for bi < len(blocks) && blocks[bi].To <= pos {
			bi++
		}
		if bi >= len(blocks) {
			break
		}
		if blocks[bi].From < pos {
			forbidden[x] = true
		}
	}
}

// normalizeBlocks returns sorted, non-overlapping, non-empty ranges clamped to
// [0, numLines] without modifying raw.
func normalizeBlocks(raw []LineRange, numLines int) []LineRange {
	if len(raw) == 0 || numLines <= 0 {
		return nil
	}

	valid := true
	prevTo := 0
	for _, r := range raw {
		if r.From < prevTo || r.From >= r.To || r.To > numLines {
			valid = false
			break
		}
		prevTo = r.To
	}
	if valid {
		return raw
	}

	out := make([]LineRange, 0, len(raw))
	for _, r := range raw {
		from := max(0, r.From)
		to := min(numLines, r.To)
		if from < to {
			out = append(out, LineRange{From: from, To: to})
		}
	}
	if len(out) == 0 {
		return nil
	}

	slices.SortFunc(out, func(a, b LineRange) int {
		if c := cmp.Compare(a.From, b.From); c != 0 {
			return c
		}
		return cmp.Compare(a.To, b.To)
	})

	merged := out[:0]
	for _, r := range out {
		// Merge only strictly overlapping ranges; adjacent blocks remain distinct.
		if len(merged) > 0 && r.From < merged[len(merged)-1].To {
			if r.To > merged[len(merged)-1].To {
				merged[len(merged)-1].To = r.To
			}
		} else {
			merged = append(merged, r)
		}
	}
	return merged
}

func cloneLines(lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	return slices.Clone(lines)
}

func cloneLineRange(lines []string, from, to int) []string {
	if from >= to {
		return nil
	}
	return slices.Clone(lines[from:to])
}
