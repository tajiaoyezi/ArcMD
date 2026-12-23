package merge

import (
	"cmp"
	"slices"
)

// LineRange is a half-open range of 0-based line indices, [From, To).
// Callers converting inclusive line spans (such as BlockLineSpans, whose
// EndLine includes the last line of the block) should set From = StartLine
// and To = EndLine + 1.
type LineRange struct {
	From, To int
}

// Part is a stretch of the merged document: lines both sides agree on, or a
// conflict expanded to whole top-level blocks where the user has to choose.
type Part struct {
	Conflict bool
	Lines    []string // merged text when Conflict is false
	Local    []string // whole blocks as this device has them, when Conflict is true
	Remote   []string // whole blocks as the remote has them, when Conflict is true
}

// Places merges base, local, and remote and expands every conflict to whole
// top-level blocks so no conflict boundary splits a block on either side.
//
// blocks returns the line ranges of every top-level block of text, in order
// and without overlaps. When blocks is nil or returns no ranges, Places falls
// back to the line-level conflict boundaries from Session.
//
// Lines are split with SplitLines and can be reassembled with JoinLines using
// the returned trailingNewline, which follows the same rule as Session.
func Places(base, local, remote string, blocks func(text string) []LineRange) (parts []Part, trailingNewline bool) {
	s := NewSession(base, local, remote)
	s.ApplyNonConflicting()
	return placesFromSession(s, blocks), s.TrailingNewline
}

// placesFromSession expands the unresolved conflicts of an already auto-merged
// Session to whole top-level blocks. It is separated from Places so callers in
// tests can benchmark and exercise block expansion independently of NewSession.
func placesFromSession(s *Session, blocks func(text string) []LineRange) []Part {
	if s == nil {
		return nil
	}

	atomCount := 0
	lCount := 0
	rCount := 0
	hasConflict := false
	for i := range s.Chunks {
		ch := &s.Chunks[i]
		if ch.Kind == ChunkConflict {
			hasConflict = true
			atomCount++
			lCount += len(ch.LeftLines)
			rCount += len(ch.RightLines)
		} else {
			n := len(ch.ResultLines)
			atomCount += n
			lCount += n
			rCount += n
		}
	}

	// Without conflicts, every chunk is already agreed and no block parsing is
	// needed.
	if !hasConflict {
		if lCount == 0 {
			return nil
		}
		lines := make([]string, 0, lCount)
		for i := range s.Chunks {
			lines = append(lines, s.Chunks[i].ResultLines...)
		}
		return []Part{{Lines: lines}}
	}

	// Build L* (auto-merged plus local conflicts) and R* (auto-merged plus remote
	// conflicts) alongside a sequence of atoms. Each agreed line is one atom of
	// length 1 on both sides, while each conflict chunk is one indivisible atom
	// spanning LeftLines on L* and RightLines on R* (one side may be empty).
	// Prefix sums atomL and atomR map each cut x in [0, atomCount] to its
	// synchronized line positions on L* and R*.
	lLines := make([]string, 0, lCount)
	rLines := make([]string, 0, rCount)
	atomL := make([]int, atomCount+1)
	atomR := make([]int, atomCount+1)
	isConflict := make([]bool, atomCount)

	ai := 0
	for i := range s.Chunks {
		ch := &s.Chunks[i]
		if ch.Kind == ChunkConflict {
			isConflict[ai] = true
			lLines = append(lLines, ch.LeftLines...)
			rLines = append(rLines, ch.RightLines...)
			ai++
			atomL[ai] = len(lLines)
			atomR[ai] = len(rLines)
			continue
		}
		for _, line := range ch.ResultLines {
			lLines = append(lLines, line)
			rLines = append(rLines, line)
			ai++
			atomL[ai] = len(lLines)
			atomR[ai] = len(rLines)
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
	}

	var parts []Part
	agreedStartL := -1
	agreedEndL := -1
	flushAgreed := func() {
		if agreedStartL >= 0 && agreedEndL > agreedStartL {
			parts = append(parts, Part{
				Lines: slices.Clone(lLines[agreedStartL:agreedEndL]),
			})
		}
		agreedStartL = -1
		agreedEndL = -1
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
			parts = append(parts, Part{
				Conflict: true,
				Local:    cloneLineRange(lLines, atomL[start], atomL[end]),
				Remote:   cloneLineRange(rLines, atomR[start], atomR[end]),
			})
		} else if atomL[end] > atomL[start] {
			if agreedStartL < 0 {
				agreedStartL = atomL[start]
			}
			agreedEndL = atomL[end]
		}
		start = end
	}
	flushAgreed()
	return parts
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

func cloneLineRange(lines []string, from, to int) []string {
	if from >= to {
		return nil
	}
	return slices.Clone(lines[from:to])
}
