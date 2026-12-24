package merge

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// testMarkdownBlocks splits text into top-level Markdown block ranges:
// fenced code blocks (preserving blank lines inside), pipe tables, headings,
// individual list items (with indented continuations), and blank-line
// separated paragraphs. Blank lines outside fences are not part of any block.
func testMarkdownBlocks(text string) []LineRange {
	lines := SplitLines(text)
	if len(lines) == 0 {
		return nil
	}

	var out []LineRange
	i := 0
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			i++
			continue
		}

		// Fenced code block (``` or ~~~).
		if fenceChar, fenceLen, ok := parseTestFence(trimmed); ok {
			start := i
			i++
			for i < len(lines) {
				if isTestClosingFence(strings.TrimSpace(lines[i]), fenceChar, fenceLen) {
					i++
					break
				}
				i++
			}
			out = append(out, LineRange{From: start, To: i})
			continue
		}

		// Heading (# ...).
		if isTestHeading(trimmed) {
			out = append(out, LineRange{From: i, To: i + 1})
			i++
			continue
		}

		// Pipe table.
		if strings.HasPrefix(trimmed, "|") {
			start := i
			for i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
				i++
			}
			out = append(out, LineRange{From: start, To: i})
			continue
		}

		// List item (including indented continuation lines).
		if isTestListItem(line) {
			start := i
			i++
			for i < len(lines) {
				next := lines[i]
				nt := strings.TrimSpace(next)
				if nt == "" || isTestListItem(next) || isTestHeading(nt) || strings.HasPrefix(nt, "|") {
					break
				}
				if _, _, ok := parseTestFence(nt); ok {
					break
				}
				if strings.HasPrefix(next, "  ") || strings.HasPrefix(next, "\t") {
					i++
					continue
				}
				break
			}
			out = append(out, LineRange{From: start, To: i})
			continue
		}

		// Paragraph: contiguous plain lines.
		start := i
		i++
		for i < len(lines) {
			next := lines[i]
			nt := strings.TrimSpace(next)
			if nt == "" || isTestHeading(nt) || strings.HasPrefix(nt, "|") || isTestListItem(next) {
				break
			}
			if _, _, ok := parseTestFence(nt); ok {
				break
			}
			i++
		}
		out = append(out, LineRange{From: start, To: i})
	}
	return out
}

// testPageBlocks are the blocks below the YAML at the top, which is in none.
func testPageBlocks(text string) []LineRange {
	lines := SplitLines(text)
	n := FrontMatter(lines)
	blocks := testMarkdownBlocks(JoinLines(lines[n:], strings.HasSuffix(text, "\n")))
	for i := range blocks {
		blocks[i].From, blocks[i].To = blocks[i].From+n, blocks[i].To+n
	}
	return blocks
}

func parseTestFence(trimmed string) (byte, int, bool) {
	if len(trimmed) < 3 {
		return 0, 0, false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, false
	}
	return ch, n, true
}

func isTestClosingFence(trimmed string, ch byte, minLen int) bool {
	if len(trimmed) < minLen {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != ch {
			return false
		}
	}
	return true
}

func isTestHeading(trimmed string) bool {
	n := 0
	for n < len(trimmed) && n < 6 && trimmed[n] == '#' {
		n++
	}
	return n > 0 && n < len(trimmed) && trimmed[n] == ' '
}

func isTestListItem(line string) bool {
	trimmed := strings.TrimLeft(line, " \t")
	if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") {
		return true
	}
	d := 0
	for d < len(trimmed) && trimmed[d] >= '0' && trimmed[d] <= '9' {
		d++
	}
	return d > 0 && d+1 < len(trimmed) && (trimmed[d] == '.' || trimmed[d] == ')') && trimmed[d+1] == ' '
}

// assembleParts joins parts by taking Local or Remote at every conflict.
func assembleParts(parts []Part, trailingNL, chooseLocal bool) string {
	var lines []string
	for _, p := range parts {
		if !p.Conflict {
			lines = append(lines, p.Lines...)
		} else if chooseLocal {
			lines = append(lines, p.Local...)
		} else {
			lines = append(lines, p.Remote...)
		}
	}
	return JoinLines(lines, trailingNL)
}

// assemblePartsBase joins parts by taking Base at every conflict.
func assemblePartsBase(parts []Part, trailingNL bool) string {
	var lines []string
	for _, p := range parts {
		if !p.Conflict {
			lines = append(lines, p.Lines...)
		} else {
			lines = append(lines, p.Base...)
		}
	}
	return JoinLines(lines, trailingNL)
}

// undoOneMerged replaces lines[m.From:m.To] with m.Base without mutating lines.
func undoOneMerged(lines []string, m MergedChange) []string {
	out := make([]string, 0, len(lines)-(m.To-m.From)+len(m.Base))
	out = append(out, lines[:m.From]...)
	out = append(out, m.Base...)
	out = append(out, lines[m.To:]...)
	return out
}

// undoAllMerged applies MergedChange undo operations from back to front.
func undoAllMerged(lines []string, merged []MergedChange) []string {
	cur := slices.Clone(lines)
	for i := len(merged) - 1; i >= 0; i-- {
		cur = undoOneMerged(cur, merged[i])
	}
	return cur
}

func countConflicts(parts []Part) int {
	n := 0
	for _, p := range parts {
		if p.Conflict {
			n++
		}
	}
	return n
}

// checkPlacesInvariants verifies all rules on the output of Places.
func checkPlacesInvariants(t *testing.T, base, local, remote string, blocks func(string) []LineRange, parts []Part, trailingNL bool) {
	t.Helper()

	sAuto := NewSession(base, local, remote)
	sAuto.ApplyNonConflicting()
	bStar := sAuto.ResultText()

	lStar, rStar := sideText(sAuto, false), sideText(sAuto, true)

	if trailingNL != sAuto.TrailingNewline {
		t.Fatalf("trailingNewline = %v, want %v", trailingNL, sAuto.TrailingNewline)
	}

	// Basic part structure and MergedChange shape checks.
	for i, p := range parts {
		if !p.Conflict {
			if len(p.Lines) == 0 && len(p.Merged) == 0 {
				t.Fatalf("part[%d] is non-conflict with both Lines and Merged empty", i)
			}
			if len(p.Base) != 0 || len(p.Local) != 0 || len(p.Remote) != 0 {
				t.Fatalf("part[%d] is non-conflict with Base/Local/Remote populated: %+v", i, p)
			}
			if i > 0 && !parts[i-1].Conflict {
				t.Fatalf("parts[%d] and parts[%d] are adjacent non-conflict parts", i-1, i)
			}
			prevTo := 0
			for j, m := range p.Merged {
				if m.From < prevTo || m.From > m.To || m.To > len(p.Lines) {
					t.Fatalf("part[%d].Merged[%d] out of order or bounds: %+v (prevTo=%d, len=%d)",
						i, j, m, prevTo, len(p.Lines))
				}
				if m.From == m.To && len(m.Base) == 0 {
					t.Fatalf("part[%d].Merged[%d] is an empty no-op change: %+v", i, j, m)
				}
				if m.Origin != OriginLocal && m.Origin != OriginRemote && m.Origin != OriginBoth {
					t.Fatalf("part[%d].Merged[%d] has invalid Origin: %v", i, j, m.Origin)
				}
				// Undoing just this change leaves all lines outside [From, To) untouched.
				undoneOne := undoOneMerged(p.Lines, m)
				if !slices.Equal(undoneOne[:m.From], p.Lines[:m.From]) ||
					!slices.Equal(undoneOne[m.From:m.From+len(m.Base)], m.Base) ||
					!slices.Equal(undoneOne[m.From+len(m.Base):], p.Lines[m.To:]) {
					t.Fatalf("part[%d].Merged[%d] single undo corrupted surrounding lines", i, j)
				}
				prevTo = m.To
			}
		} else {
			if len(p.Lines) != 0 || len(p.Merged) != 0 {
				t.Fatalf("part[%d] is conflict with Lines or Merged populated: %+v", i, p)
			}
		}
	}

	// Rule 1 & no-conflict undo: without conflicts, reassembled text matches
	// Session.ResultText() byte-for-byte, and undoing all Merged from back to
	// front reproduces Session.BaseLines.
	if sAuto.UnresolvedConflicts() == 0 {
		if got := countConflicts(parts); got != 0 {
			t.Fatalf("expected 0 conflicts, got %d: %+v", got, parts)
		}
		if got := assembleParts(parts, trailingNL, true); got != bStar {
			t.Fatalf("no-conflict text mismatch:\ngot:  %q\nwant: %q", got, bStar)
		}
		var undone []string
		if len(parts) == 1 {
			undone = undoAllMerged(parts[0].Lines, parts[0].Merged)
		} else if len(parts) > 1 {
			t.Fatalf("expected at most 1 part when there are no conflicts, got %d", len(parts))
		}
		if !slices.Equal(undone, sAuto.BaseLines) {
			t.Fatalf("undoing all Merged did not restore Session.BaseLines:\ngot:  %q\nwant: %q", undone, sAuto.BaseLines)
		}
	}

	// Rule 2 & Base check: choosing all Base == B*, all Local == L*, all Remote == R*.
	if gotB := assemblePartsBase(parts, trailingNL); gotB != bStar {
		t.Fatalf("all-base mismatch:\ngot:  %q\nwant: %q", gotB, bStar)
	}
	if gotL := assembleParts(parts, trailingNL, true); gotL != lStar {
		t.Fatalf("all-local mismatch:\ngot:  %q\nwant: %q", gotL, lStar)
	}
	if gotR := assembleParts(parts, trailingNL, false); gotR != rStar {
		t.Fatalf("all-remote mismatch:\ngot:  %q\nwant: %q", gotR, rStar)
	}

	// Rule 3: auto-merged chunks appear verbatim at their exact positions in
	// Base, Local, and Remote (including when pulled into an expanded Conflict).
	lPos, rPos := 0, 0
	partLStart := make([]int, len(parts))
	partLEnd := make([]int, len(parts))
	partRStart := make([]int, len(parts))
	partREnd := make([]int, len(parts))
	var chosenBaseLines, chosenLocalLines, chosenRemoteLines []string
	for i, p := range parts {
		partLStart[i] = lPos
		partRStart[i] = rPos
		if !p.Conflict {
			lPos += len(p.Lines)
			rPos += len(p.Lines)
			chosenBaseLines = append(chosenBaseLines, p.Lines...)
			chosenLocalLines = append(chosenLocalLines, p.Lines...)
			chosenRemoteLines = append(chosenRemoteLines, p.Lines...)
		} else {
			lPos += len(p.Local)
			rPos += len(p.Remote)
			chosenBaseLines = append(chosenBaseLines, p.Base...)
			chosenLocalLines = append(chosenLocalLines, p.Local...)
			chosenRemoteLines = append(chosenRemoteLines, p.Remote...)
		}
		partLEnd[i] = lPos
		partREnd[i] = rPos
	}
	cb, cl, cr := 0, 0, 0
	for ci := range sAuto.Chunks {
		ch := &sAuto.Chunks[ci]
		if ch.Kind == ChunkConflict {
			cb += len(ch.BaseLines)
			cl += len(ch.LeftLines)
			cr += len(ch.RightLines)
			continue
		}
		n := len(ch.ResultLines)
		if ch.Kind != ChunkUnchanged && n > 0 {
			if !slices.Equal(chosenBaseLines[cb:cb+n], ch.ResultLines) {
				t.Fatalf("auto-merged chunk %d lost from Base at [%d:%d]: got %q, want %q",
					ci, cb, cb+n, chosenBaseLines[cb:cb+n], ch.ResultLines)
			}
			if !slices.Equal(chosenLocalLines[cl:cl+n], ch.ResultLines) {
				t.Fatalf("auto-merged chunk %d lost from Local at [%d:%d]: got %q, want %q",
					ci, cl, cl+n, chosenLocalLines[cl:cl+n], ch.ResultLines)
			}
			if !slices.Equal(chosenRemoteLines[cr:cr+n], ch.ResultLines) {
				t.Fatalf("auto-merged chunk %d lost from Remote at [%d:%d]: got %q, want %q",
					ci, cr, cr+n, chosenRemoteLines[cr:cr+n], ch.ResultLines)
			}
		}
		cb += n
		cl += n
		cr += n
	}

	// Rule 4: no conflict boundary splits any block in L* or R*.
	if blocks != nil {
		lBlocks := normalizeBlocks(blocks(lStar), len(SplitLines(lStar)))
		rBlocks := normalizeBlocks(blocks(rStar), len(SplitLines(rStar)))
		for i, p := range parts {
			if !p.Conflict {
				continue
			}
			for _, b := range lBlocks {
				if b.From < partLStart[i] && partLStart[i] < b.To {
					t.Fatalf("part[%d] left start %d splits L* block %+v", i, partLStart[i], b)
				}
				if b.From < partLEnd[i] && partLEnd[i] < b.To {
					t.Fatalf("part[%d] left end %d splits L* block %+v", i, partLEnd[i], b)
				}
			}
			for _, b := range rBlocks {
				if b.From < partRStart[i] && partRStart[i] < b.To {
					t.Fatalf("part[%d] right start %d splits R* block %+v", i, partRStart[i], b)
				}
				if b.From < partREnd[i] && partREnd[i] < b.To {
					t.Fatalf("part[%d] right end %d splits R* block %+v", i, partREnd[i], b)
				}
			}
		}
	}

	checkBefore(t, sAuto, parts)

	// Rule 5: compare against an independent iterative ping-pong reference implementation.
	refParts, refNL := referencePlaces(base, local, remote, blocks)
	bare := slices.Clone(parts)
	for i := range bare {
		bare[i].Before = nil // the reference does not know it
	}
	if refNL != trailingNL || !reflect.DeepEqual(bare, refParts) {
		t.Fatalf("differs from iterative reference:\ngot:  %#v (nl=%v)\nwant: %#v (nl=%v)", parts, trailingNL, refParts, refNL)
	}

	// Rule 6: deterministic output.
	parts2, nl2 := Places(base, local, remote, blocks)
	if nl2 != trailingNL || !reflect.DeepEqual(parts, parts2) {
		t.Fatalf("non-deterministic output:\n1: %#v (nl=%v)\n2: %#v (nl=%v)", parts, trailingNL, parts2, nl2)
	}
}

// checkBefore checks that the conflicts, as they were, and all other parts with
// everything undone are the base. When a change is only partly in a conflict,
// the rest of what it replaced is missing, and when one change of a tie is in a
// conflict, the others cannot be undone.
func checkBefore(t *testing.T, s *Session, parts []Part) {
	t.Helper()
	tied := 0
	for _, ch := range s.Chunks {
		if ch.tie != 0 {
			tied++
		}
	}
	for _, p := range parts {
		for _, c := range p.Merged {
			if c.Tie != 0 {
				tied--
			}
		}
	}
	if tied > 0 {
		return
	}
	var was []string
	cuts := map[int]bool{}
	at := 0
	for i, p := range parts {
		switch {
		case !p.Conflict:
			was = append(was, undoAllMerged(p.Lines, p.Merged)...)
			at += len(p.Lines)
		case p.Before != nil:
			if slices.Equal(p.Before, p.Base) {
				t.Fatalf("part[%d] repeats Base as Before: %q", i, p.Before)
			}
			was = append(was, p.Before...)
			at += len(p.Local)
		default:
			was = append(was, p.Base...)
			at += len(p.Local)
		}
		cuts[at] = true
	}
	at = 0
	for _, ch := range s.Chunks {
		n := len(ch.ResultLines)
		if ch.Kind == ChunkConflict {
			n = len(ch.LeftLines)
		} else if ch.Kind != ChunkUnchanged {
			for x := at + 1; x < at+n; x++ {
				if cuts[x] {
					return
				}
			}
		}
		at += n
	}
	if !slices.Equal(was, s.BaseLines) {
		t.Fatalf("the text before both changes:\ngot:  %q\nwant: %q\nparts: %#v", was, s.BaseLines, parts)
	}
}

// referencePlaces is a naive, independent implementation of the iterative
// ping-pong expansion algorithm used as a differential oracle in tests.
func referencePlaces(base, local, remote string, blocks func(string) []LineRange) ([]Part, bool) {
	s := NewSession(base, local, remote)
	s.ApplyNonConflicting()

	type origConflict struct {
		chunkIdx   int
		bFrom, bTo int
		lFrom, lTo int
		rFrom, rTo int
	}
	type refAuto struct {
		chunkIdx   int
		bFrom      int
		lFrom, lTo int
		origin     Origin
		base       []string
		tie        int
	}

	var bLines, lLines, rLines []string
	var lToB, lToR, rToL []int
	var lLineChunk []int
	var lConfOwner, rConfOwner []int
	var origs []origConflict
	var autos []refAuto

	for i := range s.Chunks {
		ch := &s.Chunks[i]
		if ch.Kind == ChunkConflict {
			cid := len(origs)
			b0, l0, r0 := len(bLines), len(lLines), len(rLines)
			bLines = append(bLines, ch.BaseLines...)
			for _, line := range ch.LeftLines {
				lLines = append(lLines, line)
				lToB = append(lToB, -1)
				lToR = append(lToR, -1)
				lLineChunk = append(lLineChunk, i)
				lConfOwner = append(lConfOwner, cid)
			}
			for _, line := range ch.RightLines {
				rLines = append(rLines, line)
				rToL = append(rToL, -1)
				rConfOwner = append(rConfOwner, cid)
			}
			origs = append(origs, origConflict{
				chunkIdx: i,
				bFrom:    b0, bTo: len(bLines),
				lFrom: l0, lTo: len(lLines),
				rFrom: r0, rTo: len(rLines),
			})
			continue
		}
		b0, l0 := len(bLines), len(lLines)
		for _, line := range ch.ResultLines {
			bi, li, ri := len(bLines), len(lLines), len(rLines)
			bLines = append(bLines, line)
			lLines = append(lLines, line)
			rLines = append(rLines, line)
			lToB = append(lToB, bi)
			lToR = append(lToR, ri)
			rToL = append(rToL, li)
			lLineChunk = append(lLineChunk, i)
			lConfOwner = append(lConfOwner, -1)
			rConfOwner = append(rConfOwner, -1)
		}
		if origin, ok := chunkOrigin(ch.Kind); ok {
			autos = append(autos, refAuto{
				chunkIdx: i,
				bFrom:    b0,
				lFrom:    l0,
				lTo:      len(lLines),
				origin:   origin,
				base:     cloneLines(ch.BaseLines),
				tie:      ch.tie,
			})
		}
	}

	if len(origs) == 0 {
		var merged []MergedChange
		for _, ac := range autos {
			merged = append(merged, MergedChange{
				From:   ac.lFrom,
				To:     ac.lTo,
				Origin: ac.origin,
				Base:   cloneLines(ac.base),
				Tie:    ac.tie,
			})
		}
		if len(lLines) == 0 && len(merged) == 0 {
			return nil, s.TrailingNewline
		}
		return []Part{{Lines: cloneLines(lLines), Merged: merged}}, s.TrailingNewline
	}

	var lBlocks, rBlocks []LineRange
	var lPairs, rPairs [][2]int
	if blocks != nil {
		lPairs, rPairs = elements(lLines), elements(rLines)
		if len(lLines) > 0 {
			lBlocks = normalizeBlocks(blocks(JoinLines(lLines, s.TrailingNewline)), len(lLines))
		}
		if len(rLines) > 0 {
			rBlocks = normalizeBlocks(blocks(JoinLines(rLines, s.TrailingNewline)), len(rLines))
		}
	}

	type region struct {
		bFrom, bTo int
		lFrom, lTo int
		rFrom, rTo int
		cFrom, cTo int // half-open range of original conflict indices covered
	}
	regions := make([]region, len(origs))
	for i, oc := range origs {
		regions[i] = region{
			bFrom: oc.bFrom, bTo: oc.bTo,
			lFrom: oc.lFrom, lTo: oc.lTo,
			rFrom: oc.rFrom, rTo: oc.rTo,
			cFrom: i, cTo: i + 1,
		}
	}

	expandSpan := func(from, to int, blks []LineRange, pairs [][2]int) (int, int) {
		for _, p := range pairs {
			if from <= p[0] && p[0] < to || from <= p[1] && p[1] < to {
				from, to = min(from, p[0]), max(to, p[1]+1)
			}
		}
		for _, b := range blks {
			if from < to {
				if from < b.To && b.From < to {
					from = min(from, b.From)
					to = max(to, b.To)
				}
			} else if b.From < from && from < b.To {
				from = b.From
				to = b.To
			}
		}
		return from, to
	}

	absorbL := func(reg *region, li int) {
		if ri := lToR[li]; ri >= 0 {
			bi := lToB[li]
			reg.bFrom = min(reg.bFrom, bi)
			reg.bTo = max(reg.bTo, bi+1)
			reg.rFrom = min(reg.rFrom, ri)
			reg.rTo = max(reg.rTo, ri+1)
			return
		}
		cid := lConfOwner[li]
		oc := origs[cid]
		reg.bFrom = min(reg.bFrom, oc.bFrom)
		reg.bTo = max(reg.bTo, oc.bTo)
		reg.lFrom = min(reg.lFrom, oc.lFrom)
		reg.lTo = max(reg.lTo, oc.lTo)
		reg.rFrom = min(reg.rFrom, oc.rFrom)
		reg.rTo = max(reg.rTo, oc.rTo)
		reg.cFrom = min(reg.cFrom, cid)
		reg.cTo = max(reg.cTo, cid+1)
	}

	absorbR := func(reg *region, ri int) {
		if li := rToL[ri]; li >= 0 {
			bi := lToB[li]
			reg.bFrom = min(reg.bFrom, bi)
			reg.bTo = max(reg.bTo, bi+1)
			reg.lFrom = min(reg.lFrom, li)
			reg.lTo = max(reg.lTo, li+1)
			return
		}
		cid := rConfOwner[ri]
		oc := origs[cid]
		reg.bFrom = min(reg.bFrom, oc.bFrom)
		reg.bTo = max(reg.bTo, oc.bTo)
		reg.lFrom = min(reg.lFrom, oc.lFrom)
		reg.lTo = max(reg.lTo, oc.lTo)
		reg.rFrom = min(reg.rFrom, oc.rFrom)
		reg.rTo = max(reg.rTo, oc.rTo)
		reg.cFrom = min(reg.cFrom, cid)
		reg.cTo = max(reg.cTo, cid+1)
	}

	for {
		changed := false

		// Expand each region on L*, sync to R*, expand on R*, sync to L*.
		for idx := range regions {
			reg := &regions[idx]
			for {
				stepChanged := false

				nlFrom, nlTo := expandSpan(reg.lFrom, reg.lTo, lBlocks, lPairs)
				if nlFrom < reg.lFrom || nlTo > reg.lTo {
					oldFrom, oldTo := reg.lFrom, reg.lTo
					reg.lFrom, reg.lTo = nlFrom, nlTo
					stepChanged = true
					for li := nlFrom; li < oldFrom; li++ {
						absorbL(reg, li)
					}
					for li := oldTo; li < nlTo; li++ {
						absorbL(reg, li)
					}
					// Absorb any zero-L-length original conflict strictly inside (lFrom, lTo).
					for cid, oc := range origs {
						if oc.lFrom == oc.lTo && reg.lFrom < oc.lFrom && oc.lFrom < reg.lTo {
							reg.bFrom = min(reg.bFrom, oc.bFrom)
							reg.bTo = max(reg.bTo, oc.bTo)
							reg.rFrom = min(reg.rFrom, oc.rFrom)
							reg.rTo = max(reg.rTo, oc.rTo)
							reg.cFrom = min(reg.cFrom, cid)
							reg.cTo = max(reg.cTo, cid+1)
						}
					}
				}

				nrFrom, nrTo := expandSpan(reg.rFrom, reg.rTo, rBlocks, rPairs)
				if nrFrom < reg.rFrom || nrTo > reg.rTo {
					oldFrom, oldTo := reg.rFrom, reg.rTo
					reg.rFrom, reg.rTo = nrFrom, nrTo
					stepChanged = true
					for ri := nrFrom; ri < oldFrom; ri++ {
						absorbR(reg, ri)
					}
					for ri := oldTo; ri < nrTo; ri++ {
						absorbR(reg, ri)
					}
					// Absorb any zero-R-length original conflict strictly inside (rFrom, rTo).
					for cid, oc := range origs {
						if oc.rFrom == oc.rTo && reg.rFrom < oc.rFrom && oc.rFrom < reg.rTo {
							reg.bFrom = min(reg.bFrom, oc.bFrom)
							reg.bTo = max(reg.bTo, oc.bTo)
							reg.lFrom = min(reg.lFrom, oc.lFrom)
							reg.lTo = max(reg.lTo, oc.lTo)
							reg.cFrom = min(reg.cFrom, cid)
							reg.cTo = max(reg.cTo, cid+1)
						}
					}
				}

				if !stepChanged {
					break
				}
				changed = true
			}
		}

		// Merge overlapping regions.
		merged := regions[:0]
		for _, reg := range regions {
			if len(merged) > 0 {
				prev := &merged[len(merged)-1]
				if prev.lTo > reg.lFrom || prev.rTo > reg.rFrom || prev.cTo > reg.cFrom {
					prev.bFrom = min(prev.bFrom, reg.bFrom)
					prev.bTo = max(prev.bTo, reg.bTo)
					prev.lFrom = min(prev.lFrom, reg.lFrom)
					prev.lTo = max(prev.lTo, reg.lTo)
					prev.rFrom = min(prev.rFrom, reg.rFrom)
					prev.rTo = max(prev.rTo, reg.rTo)
					prev.cFrom = min(prev.cFrom, reg.cFrom)
					prev.cTo = max(prev.cTo, reg.cTo)
					changed = true
					continue
				}
			}
			merged = append(merged, reg)
		}
		regions = merged

		if !changed {
			break
		}
	}

	regionFirstChunk := func(reg region) int {
		first := origs[reg.cFrom].chunkIdx
		if reg.lFrom < reg.lTo {
			first = min(first, lLineChunk[reg.lFrom])
		}
		return first
	}
	regionLastChunk := func(reg region) int {
		last := origs[reg.cTo-1].chunkIdx
		if reg.lFrom < reg.lTo {
			last = max(last, lLineChunk[reg.lTo-1])
		}
		return last
	}
	// What was only deleted out of the block of a conflict belongs to it. The
	// text with all such lines back in it tells.
	torn := map[int]bool{}
	if blocks != nil {
		type back struct{ chunk, from, to, region int }
		var lines []string
		var backs []back
		at := 0
		for _, ac := range autos {
			if ac.lFrom < ac.lTo || ac.tie != 0 {
				continue
			}
			for i, reg := range regions {
				if ac.bFrom == reg.bFrom && ac.chunkIdx < regionFirstChunk(reg) || ac.bFrom == reg.bTo && ac.chunkIdx > regionLastChunk(reg) {
					lines = append(lines, bLines[at:ac.bFrom]...)
					at = ac.bFrom
					backs = append(backs, back{ac.chunkIdx, len(lines), len(lines) + len(ac.base), i})
					lines = append(lines, ac.base...)
					break
				}
			}
		}
		if lines = append(lines, bLines[at:]...); len(backs) > 0 {
			for _, b := range normalizeBlocks(blocks(JoinLines(lines, s.TrailingNewline)), len(lines)) {
				for _, d := range backs {
					before := b.From < d.from && d.from < b.To && regionLastChunk(regions[d.region]) < d.chunk
					after := b.From < d.to && d.to < b.To && (regionFirstChunk(regions[d.region]) > d.chunk || d.region+1 < len(regions) && regions[d.region+1].bFrom == regions[d.region].bTo)
					torn[d.chunk] = torn[d.chunk] || before || after
				}
			}
		}
	}

	left := map[int]int{} // how many of each tie are in no part
	for _, ac := range autos {
		left[ac.tie]++
	}
	agreedMerged := func(lLo, lHi, minChunk, maxChunk int) []MergedChange {
		var out []MergedChange
		for _, ac := range autos {
			if torn[ac.chunkIdx] {
				continue
			}
			if ac.chunkIdx <= minChunk || ac.chunkIdx >= maxChunk {
				continue
			}
			if ac.lFrom < lLo || ac.lTo > lHi {
				continue
			}
			left[ac.tie]--
			out = append(out, MergedChange{
				From:   ac.lFrom - lLo,
				To:     ac.lTo - lLo,
				Origin: ac.origin,
				Base:   cloneLines(ac.base),
				Tie:    ac.tie,
			})
		}
		return out
	}

	var parts []Part
	lCur := 0
	prevLastChunk := -1
	deletedIn := func(minChunk, maxChunk int) bool {
		return slices.ContainsFunc(autos, func(ac refAuto) bool {
			return ac.lFrom == ac.lTo && !torn[ac.chunkIdx] && minChunk < ac.chunkIdx && ac.chunkIdx < maxChunk
		})
	}
	for _, reg := range regions {
		firstChunk := regionFirstChunk(reg)
		if reg.lFrom > lCur || deletedIn(prevLastChunk, firstChunk) {
			parts = append(parts, Part{
				Lines:  append([]string{}, lLines[lCur:reg.lFrom]...),
				Merged: agreedMerged(lCur, reg.lFrom, prevLastChunk, firstChunk),
			})
		}
		parts = append(parts, Part{
			Conflict: true,
			Base:     cloneLineRange(bLines, reg.bFrom, reg.bTo),
			Local:    cloneLineRange(lLines, reg.lFrom, reg.lTo),
			Remote:   cloneLineRange(rLines, reg.rFrom, reg.rTo),
		})
		lCur = reg.lTo
		prevLastChunk = regionLastChunk(reg)
	}
	if lCur < len(lLines) || deletedIn(prevLastChunk, len(s.Chunks)) {
		parts = append(parts, Part{
			Lines:  append([]string{}, lLines[lCur:]...),
			Merged: agreedMerged(lCur, len(lLines), prevLastChunk, len(s.Chunks)),
		})
	}
	for i := range parts {
		parts[i].Merged = slices.DeleteFunc(parts[i].Merged, func(c MergedChange) bool { return c.Tie != 0 && left[c.Tie] > 0 })
	}
	parts = slices.DeleteFunc(parts, func(p Part) bool { return !p.Conflict && len(p.Lines)+len(p.Merged) == 0 })
	return parts, s.TrailingNewline
}

func TestPlacesParagraphs(t *testing.T) {
	base := strings.Join([]string{
		"Intro line 1",
		"Intro line 2",
		"",
		"Body line 1",
		"Body line 2",
		"Body line 3",
		"",
		"Outro line 1",
	}, "\n") + "\n"

	local := strings.Join([]string{
		"Intro line 1",
		"Intro line 2",
		"",
		"Body line 1",
		"Body line 2 local",
		"Body line 3",
		"",
		"Outro line 1",
	}, "\n") + "\n"

	remote := strings.Join([]string{
		"Intro line 1",
		"Intro line 2",
		"",
		"Body line 1",
		"Body line 2 remote",
		"Body line 3",
		"",
		"Outro line 1",
	}, "\n") + "\n"

	parts, nl := Places(base, local, remote, testMarkdownBlocks)
	checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

	want := []Part{
		{Lines: []string{"Intro line 1", "Intro line 2", ""}},
		{
			Conflict: true,
			Base:     []string{"Body line 1", "Body line 2", "Body line 3"},
			Local:    []string{"Body line 1", "Body line 2 local", "Body line 3"},
			Remote:   []string{"Body line 1", "Body line 2 remote", "Body line 3"},
		},
		{Lines: []string{"", "Outro line 1"}},
	}
	if !reflect.DeepEqual(parts, want) {
		t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
	}
}

func TestPlacesTableDifferentRows(t *testing.T) {
	t.Run("adjacent rows conflict expands to whole table", func(t *testing.T) {
		base := strings.Join([]string{
			"Before table.",
			"",
			"| Key | Val |",
			"|---|---|",
			"| a | 1 |",
			"| b | 2 |",
			"| c | 3 |",
			"",
			"After table.",
		}, "\n") + "\n"

		local := strings.Join([]string{
			"Before table.",
			"",
			"| Key | Val |",
			"|---|---|",
			"| a | 10 |",
			"| b | 2 |",
			"| c | 3 |",
			"",
			"After table.",
		}, "\n") + "\n"

		remote := strings.Join([]string{
			"Before table.",
			"",
			"| Key | Val |",
			"|---|---|",
			"| a | 1 |",
			"| b | 20 |",
			"| c | 3 |",
			"",
			"After table.",
		}, "\n") + "\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{
			{Lines: []string{"Before table.", ""}},
			{
				Conflict: true,
				Base:     []string{"| Key | Val |", "|---|---|", "| a | 1 |", "| b | 2 |", "| c | 3 |"},
				Local:    []string{"| Key | Val |", "|---|---|", "| a | 10 |", "| b | 2 |", "| c | 3 |"},
				Remote:   []string{"| Key | Val |", "|---|---|", "| a | 1 |", "| b | 20 |", "| c | 3 |"},
			},
			{Lines: []string{"", "After table."}},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("non-adjacent rows auto-merge with zero conflicts", func(t *testing.T) {
		base := strings.Join([]string{
			"| Key | Val |",
			"|---|---|",
			"| a | 1 |",
			"| b | 2 |",
			"| c | 3 |",
		}, "\n") + "\n"

		local := strings.Join([]string{
			"| Key | Val |",
			"|---|---|",
			"| a | 10 |",
			"| b | 2 |",
			"| c | 3 |",
		}, "\n") + "\n"

		remote := strings.Join([]string{
			"| Key | Val |",
			"|---|---|",
			"| a | 1 |",
			"| b | 2 |",
			"| c | 30 |",
		}, "\n") + "\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		if countConflicts(parts) != 0 {
			t.Fatalf("expected 0 conflicts, got %+v", parts)
		}
	})
}

func TestPlacesCodeBlockWithBlankLines(t *testing.T) {
	base := strings.Join([]string{
		"Before code.",
		"",
		"```go",
		"func f() {",
		"",
		"    x := 1",
		"",
		"    return",
		"}",
		"```",
		"",
		"After code.",
	}, "\n") + "\n"

	local := strings.Replace(base, "x := 1", "x := 2", 1)
	remote := strings.Replace(base, "x := 1", "x := 3", 1)

	parts, nl := Places(base, local, remote, testMarkdownBlocks)
	checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

	if len(parts) != 3 || !parts[1].Conflict {
		t.Fatalf("expected [agreed, conflict, agreed], got %#v", parts)
	}
	if parts[1].Local[0] != "```go" || parts[1].Local[len(parts[1].Local)-1] != "```" {
		t.Fatalf("local code block was split: %#v", parts[1].Local)
	}
	if parts[1].Remote[0] != "```go" || parts[1].Remote[len(parts[1].Remote)-1] != "```" {
		t.Fatalf("remote code block was split: %#v", parts[1].Remote)
	}
}

func TestPlacesListItems(t *testing.T) {
	base := strings.Join([]string{
		"- First item",
		"- Second item line 1",
		"  second item line 2",
		"- Third item",
	}, "\n") + "\n"

	local := strings.Join([]string{
		"- First item",
		"- Second item line 1",
		"  second item line 2 local",
		"- Third item",
	}, "\n") + "\n"

	remote := strings.Join([]string{
		"- First item",
		"- Second item line 1",
		"  second item line 2 remote",
		"- Third item",
	}, "\n") + "\n"

	parts, nl := Places(base, local, remote, testMarkdownBlocks)
	checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

	want := []Part{
		{Lines: []string{"- First item"}},
		{
			Conflict: true,
			Base:     []string{"- Second item line 1", "  second item line 2"},
			Local:    []string{"- Second item line 1", "  second item line 2 local"},
			Remote:   []string{"- Second item line 1", "  second item line 2 remote"},
		},
		{Lines: []string{"- Third item"}},
	}
	if !reflect.DeepEqual(parts, want) {
		t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
	}
}

func TestPlacesDeleteVsModify(t *testing.T) {
	t.Run("delete whole block vs modify whole block", func(t *testing.T) {
		base := "Keep top\n\nOld block\n\nKeep bottom\n"
		local := "Keep top\n\nKeep bottom\n"
		remote := "Keep top\n\nEdited block\n\nKeep bottom\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		if countConflicts(parts) != 1 {
			t.Fatalf("expected 1 conflict, got %#v", parts)
		}
		if parts[0].Conflict || !slices.Equal(parts[0].Lines, []string{"Keep top", ""}) {
			t.Fatalf("unexpected prefix: %#v", parts[0])
		}
		if parts[2].Conflict || !slices.Equal(parts[2].Lines, []string{"Keep bottom"}) {
			t.Fatalf("unexpected suffix: %#v", parts[2])
		}
		if len(parts[1].Local) != 0 {
			t.Fatalf("expected empty Local side, got %#v", parts[1].Local)
		}
	})

	t.Run("delete middle line inside block vs replace with blank line", func(t *testing.T) {
		// On L* lines 0 and 1 form one paragraph [0,2); the zero-length deletion
		// sits at line 1, strictly inside [0,2), so it must expand to cover both
		// lines rather than splitting L*'s paragraph.
		base := "Keep top\n\nline1\nmiddle\nline2\n\nKeep bottom\n"
		local := "Keep top\n\nline1\nline2\n\nKeep bottom\n"
		remote := "Keep top\n\nline1\n\nline2\n\nKeep bottom\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{
			{Lines: []string{"Keep top", ""}},
			{
				Conflict: true,
				Base:     []string{"line1", "middle", "line2"},
				Local:    []string{"line1", "line2"},
				Remote:   []string{"line1", "", "line2"},
			},
			{Lines: []string{"", "Keep bottom"}},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("delete trailing row of table vs modify row", func(t *testing.T) {
		base := "| A | B |\n|---|---|\n| 1 | 2 |\n| 3 | 4 |\n"
		local := "| A | B |\n|---|---|\n| 1 | 2 |\n"
		remote := "| A | B |\n|---|---|\n| 1 | 2 |\n| 3 | 40 |\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		if len(parts) != 1 || !parts[0].Conflict {
			t.Fatalf("expected 1 whole-table conflict, got %#v", parts)
		}
		if len(parts[0].Local) != 3 || len(parts[0].Remote) != 4 {
			t.Fatalf("unexpected table sizes: local=%d remote=%d", len(parts[0].Local), len(parts[0].Remote))
		}
	})

	t.Run("delete entire document vs modify", func(t *testing.T) {
		base := "line1\nline2\n"
		local := ""
		remote := "line1\nline2R\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{{
			Conflict: true,
			Base:     []string{"line1", "line2"},
			Local:    nil,
			Remote:   []string{"line1", "line2R"},
		}}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})
}

func TestPlacesBothInsertSamePosition(t *testing.T) {
	t.Run("insert inside paragraph expands to whole paragraph", func(t *testing.T) {
		base := "Top\n\np1\np2\n\nBottom\n"
		local := "Top\n\np1\nlocal ins\np2\n\nBottom\n"
		remote := "Top\n\np1\nremote ins\np2\n\nBottom\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{
			{Lines: []string{"Top", ""}},
			{
				Conflict: true,
				Base:     []string{"p1", "p2"},
				Local:    []string{"p1", "local ins", "p2"},
				Remote:   []string{"p1", "remote ins", "p2"},
			},
			{Lines: []string{"", "Bottom"}},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("insert new block between paragraphs does not pull neighbors", func(t *testing.T) {
		base := "Para 1\n\nPara 2\n"
		local := "Para 1\n\nLocal para\n\nPara 2\n"
		remote := "Para 1\n\nRemote para\n\nPara 2\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{
			{Lines: []string{"Para 1", ""}},
			{
				Conflict: true,
				Base:     nil,
				Local:    []string{"Local para", ""},
				Remote:   []string{"Remote para", ""},
			},
			{Lines: []string{"Para 2"}},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})
}

func TestPlacesStartAndEndOfFile(t *testing.T) {
	t.Run("conflict at start of file", func(t *testing.T) {
		base := "Head 1\nHead 2\n\nBody\n"
		local := "Head 1 local\nHead 2\n\nBody\n"
		remote := "Head 1 remote\nHead 2\n\nBody\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{
			{
				Conflict: true,
				Base:     []string{"Head 1", "Head 2"},
				Local:    []string{"Head 1 local", "Head 2"},
				Remote:   []string{"Head 1 remote", "Head 2"},
			},
			{Lines: []string{"", "Body"}},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("conflict at end of file", func(t *testing.T) {
		base := "Body\n\nTail 1\nTail 2\n"
		local := "Body\n\nTail 1\nTail 2 local\n"
		remote := "Body\n\nTail 1\nTail 2 remote\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{
			{Lines: []string{"Body", ""}},
			{
				Conflict: true,
				Base:     []string{"Tail 1", "Tail 2"},
				Local:    []string{"Tail 1", "Tail 2 local"},
				Remote:   []string{"Tail 1", "Tail 2 remote"},
			},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("pure insert at start and delete-vs-modify at end", func(t *testing.T) {
		base := "p1\n\np2\np3\n"
		local := "insL\np1\n\np2\n"
		remote := "insR\np1\n\np2\np3R\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{
			{
				Conflict: true,
				Base:     []string{"p1"},
				Local:    []string{"insL", "p1"},
				Remote:   []string{"insR", "p1"},
			},
			{Lines: []string{""}},
			{
				Conflict: true,
				Base:     []string{"p2", "p3"},
				Local:    []string{"p2"},
				Remote:   []string{"p2", "p3R"},
			},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})
}

func TestPlacesNoBase(t *testing.T) {
	t.Run("two devices create same file with shared sections and conflicting table", func(t *testing.T) {
		// Notice "|---|---|" is identical on both sides, so LCS anchors on it
		// and NewSession splits the table into two conflicts. Places must merge
		// them back into one whole-table conflict.
		local := strings.Join([]string{
			"# Notes",
			"",
			"Shared intro.",
			"",
			"| Col | Local |",
			"|---|---|",
			"| a | 1 |",
			"",
			"Shared footer.",
		}, "\n") + "\n"

		remote := strings.Join([]string{
			"# Notes",
			"",
			"Shared intro.",
			"",
			"| Col | Remote |",
			"|---|---|",
			"| b | 2 |",
			"",
			"Shared footer.",
		}, "\n") + "\n"

		parts, nl := Places("", local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, "", local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{
			{Lines: []string{"# Notes", "", "Shared intro.", ""}},
			{
				Conflict: true,
				Base:     []string{"|---|---|"},
				Local:    []string{"| Col | Local |", "|---|---|", "| a | 1 |"},
				Remote:   []string{"| Col | Remote |", "|---|---|", "| b | 2 |"},
			},
			{Lines: []string{"", "Shared footer."}},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("completely disjoint files without base", func(t *testing.T) {
		local := "alpha\nbeta\n"
		remote := "gamma\ndelta\n"
		parts, nl := Places("", local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, "", local, remote, testMarkdownBlocks, parts, nl)

		if len(parts) != 1 || !parts[0].Conflict {
			t.Fatalf("expected 1 conflict, got %#v", parts)
		}
	})
}

func TestPlacesTrailingNewlineAndEmpty(t *testing.T) {
	cases := []struct {
		name               string
		base, local, rem   string
		wantTrailing       bool
		wantConflicts      int
		wantLocalAssembled string
	}{
		{"all empty", "", "", "", false, 0, ""},
		{"both deleted all", "a\n", "", "", true, 0, ""},
		{"single newline unchanged", "\n", "\n", "\n", true, 0, "\n"},
		{"no trailing newline anywhere", "a\nb", "a\nbL", "a\nbR", false, 1, "a\nbL"},
		{"only remote has trailing newline", "a\nb", "a\nbL", "a\nbR\n", true, 1, "a\nbL\n"},
		{"only base has trailing newline", "a\nb\n", "a\nbL", "a\nbR", true, 1, "a\nbL\n"},
		{"only trailing newline differs", "a", "a", "a\n", true, 0, "a\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parts, nl := Places(tc.base, tc.local, tc.rem, testMarkdownBlocks)
			checkPlacesInvariants(t, tc.base, tc.local, tc.rem, testMarkdownBlocks, parts, nl)
			if nl != tc.wantTrailing {
				t.Fatalf("trailingNewline = %v, want %v", nl, tc.wantTrailing)
			}
			if got := countConflicts(parts); got != tc.wantConflicts {
				t.Fatalf("conflicts = %d, want %d", got, tc.wantConflicts)
			}
			if got := assembleParts(parts, nl, true); got != tc.wantLocalAssembled {
				t.Fatalf("assembled local = %q, want %q", got, tc.wantLocalAssembled)
			}
		})
	}
}

func TestPlacesCRLFMatchesSession(t *testing.T) {
	base := "Keep\r\n\r\np1\r\np2\r\n"
	local := "Keep\r\n\r\np1\r\np2L\r\n"
	remote := "Keep\r\n\r\np1\r\np2R\r\n"

	parts, nl := Places(base, local, remote, testMarkdownBlocks)
	checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

	for _, p := range parts {
		for _, s := range append(append(slices.Clone(p.Lines), p.Local...), p.Remote...) {
			if strings.Contains(s, "\r") {
				t.Fatalf("unexpected CR in line %q", s)
			}
		}
	}

	// Also verify clean CRLF merge matches Session.ResultText() byte-for-byte.
	baseClean := "a\r\nb\r\nc\r\n"
	localClean := "aL\r\nb\r\nc\r\n"
	remoteClean := "a\r\nb\r\ncR\r\n"
	partsClean, nlClean := Places(baseClean, localClean, remoteClean, testMarkdownBlocks)
	checkPlacesInvariants(t, baseClean, localClean, remoteClean, testMarkdownBlocks, partsClean, nlClean)
}

func TestPlacesAutoMergedEditsInsideExpandedBlock(t *testing.T) {
	base := strings.Join([]string{
		"Untouched intro.",
		"",
		"| K | V |",
		"|---|---|",
		"| a | 1 |",
		"| b | 2 |",
		"| c | 3 |",
		"| d | 4 |",
		"| e | 5 |",
		"",
		"Untouched outro.",
	}, "\n") + "\n"

	// Local modifies row a (LeftOnly) and row e (Conflict).
	local := strings.Join([]string{
		"Untouched intro.",
		"",
		"| K | V |",
		"|---|---|",
		"| a | 10 |",
		"| b | 2 |",
		"| c | 3 |",
		"| d | 4 |",
		"| e | 5L |",
		"",
		"Untouched outro.",
	}, "\n") + "\n"

	// Remote modifies row c (RightOnly) and row e (Conflict).
	remote := strings.Join([]string{
		"Untouched intro.",
		"",
		"| K | V |",
		"|---|---|",
		"| a | 1 |",
		"| b | 2 |",
		"| c | 30 |",
		"| d | 4 |",
		"| e | 5R |",
		"",
		"Untouched outro.",
	}, "\n") + "\n"

	parts, nl := Places(base, local, remote, testMarkdownBlocks)
	checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

	if len(parts) != 3 || !parts[1].Conflict {
		t.Fatalf("expected 3 parts with middle conflict, got %#v", parts)
	}
	wantBase := []string{"| K | V |", "|---|---|", "| a | 10 |", "| b | 2 |", "| c | 30 |", "| d | 4 |", "| e | 5 |"}
	wantLocal := []string{"| K | V |", "|---|---|", "| a | 10 |", "| b | 2 |", "| c | 30 |", "| d | 4 |", "| e | 5L |"}
	wantRemote := []string{"| K | V |", "|---|---|", "| a | 10 |", "| b | 2 |", "| c | 30 |", "| d | 4 |", "| e | 5R |"}
	wantBefore := []string{"| K | V |", "|---|---|", "| a | 1 |", "| b | 2 |", "| c | 3 |", "| d | 4 |", "| e | 5 |"}
	if !slices.Equal(parts[1].Before, wantBefore) {
		t.Fatalf("Before is not what the base has:\ngot:  %#v\nwant: %#v", parts[1].Before, wantBefore)
	}
	if !slices.Equal(parts[1].Base, wantBase) {
		t.Fatalf("Base lost auto-merged edits:\ngot:  %#v\nwant: %#v", parts[1].Base, wantBase)
	}
	if !slices.Equal(parts[1].Local, wantLocal) {
		t.Fatalf("Local lost auto-merged edits:\ngot:  %#v\nwant: %#v", parts[1].Local, wantLocal)
	}
	if !slices.Equal(parts[1].Remote, wantRemote) {
		t.Fatalf("Remote lost auto-merged edits:\ngot:  %#v\nwant: %#v", parts[1].Remote, wantRemote)
	}
}

func TestPlacesTwoConflictsInSameBlockMerge(t *testing.T) {
	base := strings.Join([]string{
		"| A | B |",
		"|---|---|",
		"| 1 | x |",
		"| 2 | y |",
		"| 3 | z |",
		"",
		"Outside 1",
		"Outside 2",
	}, "\n") + "\n"

	local := strings.Join([]string{
		"| A | B |",
		"|---|---|",
		"| 1 | xL |",
		"| 2 | y |",
		"| 3 | zL |",
		"",
		"Outside 1",
		"Outside 2L",
	}, "\n") + "\n"

	remote := strings.Join([]string{
		"| A | B |",
		"|---|---|",
		"| 1 | xR |",
		"| 2 | y |",
		"| 3 | zR |",
		"",
		"Outside 1",
		"Outside 2R",
	}, "\n") + "\n"

	parts, nl := Places(base, local, remote, testMarkdownBlocks)
	checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

	want := []Part{
		{
			Conflict: true,
			Base:     []string{"| A | B |", "|---|---|", "| 1 | x |", "| 2 | y |", "| 3 | z |"},
			Local:    []string{"| A | B |", "|---|---|", "| 1 | xL |", "| 2 | y |", "| 3 | zL |"},
			Remote:   []string{"| A | B |", "|---|---|", "| 1 | xR |", "| 2 | y |", "| 3 | zR |"},
		},
		{Lines: []string{""}},
		{
			Conflict: true,
			Base:     []string{"Outside 1", "Outside 2"},
			Local:    []string{"Outside 1", "Outside 2L"},
			Remote:   []string{"Outside 1", "Outside 2R"},
		},
	}
	if !reflect.DeepEqual(parts, want) {
		t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
	}
}

func TestPlacesCascadeExpansionAcrossSides(t *testing.T) {
	t.Run("one side merges paragraphs into one big block", func(t *testing.T) {
		base := "Top\n\na1\na2\nb1\nb2\n\nBottom\n"
		// Local replaces a2 with a blank line, splitting the middle into two
		// paragraphs. Remote keeps a1..b2 as one big paragraph.
		local := "Top\n\na1\n\nb1\nb2\n\nBottom\n"
		remote := "Top\n\na1\na2R\nb1\nb2\n\nBottom\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{
			{Lines: []string{"Top", ""}},
			{
				Conflict: true,
				Base:     []string{"a1", "a2", "b1", "b2"},
				Local:    []string{"a1", "", "b1", "b2"},
				Remote:   []string{"a1", "a2R", "b1", "b2"},
			},
			{Lines: []string{"", "Bottom"}},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("the end of a fenced code block goes with its beginning", func(t *testing.T) {
		// Local opens a fence at line 2 and closes it at line 5; Remote edits
		// line 2 to plain text. Without the fence that opens the block, the one
		// that closes it would open another.
		base := strings.Join([]string{
			"before",
			"",
			"x",
			"y",
			"",
			"z",
			"",
			"after",
		}, "\n") + "\n"

		local := strings.Join([]string{
			"before",
			"",
			"```go",
			"y",
			"",
			"```",
			"",
			"after",
		}, "\n") + "\n"

		remote := strings.Join([]string{
			"before",
			"",
			"xR",
			"y",
			"",
			"z",
			"",
			"after",
		}, "\n") + "\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{
			{Lines: []string{"before", ""}},
			{
				Conflict: true,
				Base:     []string{"x", "y", "", "z"},
				Local:    []string{"```go", "y", "", "```"},
				Remote:   []string{"xR", "y", "", "z"},
			},
			{Lines: []string{"", "after"}},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("multi-hop staggered blocks ping-pong across both sides", func(t *testing.T) {
		// L* blocks: [0,1) [1,3) [3,5) [5,7) [7,8)
		// R* blocks: [0,1) [1,2) [2,4) [4,6) [6,7) [7,8)
		// A single conflict at line 3 must cascade across [1,7) while leaving
		// [0,1) and [7,8) untouched.
		base := "k0\na1\na2\nmid\nb1\nb2\nb3\nk7\n"
		local := "k0\na1\na2\nmidL\nb1\nb2\nb3\nk7\n"
		remote := "k0\na1\na2\nmidR\nb1\nb2\nb3\nk7\n"

		staggered := func(text string) []LineRange {
			if strings.Contains(text, "midL") {
				return []LineRange{{0, 1}, {1, 3}, {3, 5}, {5, 7}, {7, 8}}
			}
			return []LineRange{{0, 1}, {1, 2}, {2, 4}, {4, 6}, {6, 7}, {7, 8}}
		}

		parts, nl := Places(base, local, remote, staggered)
		checkPlacesInvariants(t, base, local, remote, staggered, parts, nl)

		want := []Part{
			{Lines: []string{"k0"}},
			{
				Conflict: true,
				Base:     []string{"a1", "a2", "mid", "b1", "b2", "b3"},
				Local:    []string{"a1", "a2", "midL", "b1", "b2", "b3"},
				Remote:   []string{"a1", "a2", "midR", "b1", "b2", "b3"},
			},
			{Lines: []string{"k7"}},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})
}

func TestPlacesAdjacentBlocksStaySeparate(t *testing.T) {
	// Heading immediately followed by a multi-line paragraph (no blank line):
	// both conflict, and expanding the paragraph must not merge it with the heading.
	base := "# Title\npara 1\npara 2\n"
	local := "# Title L\npara 1\npara 2 L\n"
	remote := "# Title R\npara 1\npara 2 R\n"

	parts, nl := Places(base, local, remote, testMarkdownBlocks)
	checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

	want := []Part{
		{Conflict: true, Base: []string{"# Title"}, Local: []string{"# Title L"}, Remote: []string{"# Title R"}},
		{Conflict: true, Base: []string{"para 1", "para 2"}, Local: []string{"para 1", "para 2 L"}, Remote: []string{"para 1", "para 2 R"}},
	}
	if !reflect.DeepEqual(parts, want) {
		t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
	}
}

func TestPlacesEmptyAndMalformedBlocks(t *testing.T) {
	base := "a\nb\nc\n"
	local := "a\nbL\nc\n"
	remote := "a\nbR\nc\n"

	t.Run("nil blocks callback falls back to line-level", func(t *testing.T) {
		parts, nl := Places(base, local, remote, nil)
		checkPlacesInvariants(t, base, local, remote, nil, parts, nl)
		want := []Part{
			{Lines: []string{"a"}},
			{Conflict: true, Base: []string{"b"}, Local: []string{"bL"}, Remote: []string{"bR"}},
			{Lines: []string{"c"}},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("empty slice from blocks falls back to line-level", func(t *testing.T) {
		emptyBlocks := func(string) []LineRange { return nil }
		parts, nl := Places(base, local, remote, emptyBlocks)
		checkPlacesInvariants(t, base, local, remote, emptyBlocks, parts, nl)
		if countConflicts(parts) != 1 || !slices.Equal(parts[1].Local, []string{"bL"}) {
			t.Fatalf("unexpected fallback result: %#v", parts)
		}
	})

	t.Run("malformed ranges do not panic or mutate caller slice", func(t *testing.T) {
		shared := []LineRange{
			{From: 5, To: 2},   // inverted
			{From: 1, To: 1},   // empty
			{From: 1, To: 100}, // out of upper bound
			{From: -5, To: 2},  // negative start & overlapping
		}
		snapshot := slices.Clone(shared)
		malformed := func(string) []LineRange { return shared }

		parts, nl := Places(base, local, remote, malformed)
		checkPlacesInvariants(t, base, local, remote, malformed, parts, nl)
		if !slices.Equal(shared, snapshot) {
			t.Fatalf("caller blocks slice was mutated: got %+v, want %+v", shared, snapshot)
		}
		if len(parts) != 1 || !parts[0].Conflict {
			t.Fatalf("expected merged [0,3) conflict, got %#v", parts)
		}
	})

	t.Run("unsorted adjacent ranges stay distinct after normalization", func(t *testing.T) {
		b2 := "a1\na2\nb1\nb2\n"
		l2 := "a1\na2\nb1\nb2L\n"
		r2 := "a1\na2\nb1\nb2R\n"
		unsorted := []LineRange{{From: 2, To: 4}, {From: 0, To: 2}}
		snapshot := slices.Clone(unsorted)
		fn := func(string) []LineRange { return unsorted }

		parts, nl := Places(b2, l2, r2, fn)
		checkPlacesInvariants(t, b2, l2, r2, fn, parts, nl)
		if !slices.Equal(unsorted, snapshot) {
			t.Fatalf("caller blocks slice was mutated")
		}
		want := []Part{
			{Lines: []string{"a1", "a2"}},
			{Conflict: true, Base: []string{"b1", "b2"}, Local: []string{"b1", "b2L"}, Remote: []string{"b1", "b2R"}},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})
}

func TestPlacesBaseDoesNotExpandBoundaries(t *testing.T) {
	// In B*, lines 0..3 would form a single fenced code block (because base has
	// the opening fence), whereas in both L* and R* line 0 is a heading and
	// lines 2..3 are a separate paragraph. Block boundaries must follow only L*
	// and R*, so lines 2..3 stay outside the conflict.
	base := "```go\n\nkeep 1\nkeep 2\n"
	local := "# Local heading\n\nkeep 1\nkeep 2\n"
	remote := "# Remote heading\n\nkeep 1\nkeep 2\n"

	parts, nl := Places(base, local, remote, testMarkdownBlocks)
	checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

	want := []Part{
		{
			Conflict: true,
			Base:     []string{"```go"},
			Local:    []string{"# Local heading"},
			Remote:   []string{"# Remote heading"},
		},
		{Lines: []string{"", "keep 1", "keep 2"}},
	}
	if !reflect.DeepEqual(parts, want) {
		t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
	}
}

func TestPlacesMergedOriginsAndUndo(t *testing.T) {
	base := strings.Join([]string{
		"keep0",
		"modify_local",
		"keep1",
		"delete_remote",
		"keep2",
		"keep3",
		"both_same",
		"keep4",
	}, "\n") + "\n"

	// Local: modifies line 1, inserts after keep2, makes same edit as remote on both_same.
	local := strings.Join([]string{
		"keep0",
		"modify_local_v2",
		"keep1",
		"delete_remote",
		"keep2",
		"ins_local_a",
		"ins_local_b",
		"keep3",
		"both_same_v2",
		"keep4",
	}, "\n") + "\n"

	// Remote: deletes delete_remote, makes same edit as local on both_same.
	remote := strings.Join([]string{
		"keep0",
		"modify_local",
		"keep1",
		"keep2",
		"keep3",
		"both_same_v2",
		"keep4",
	}, "\n") + "\n"

	parts, nl := Places(base, local, remote, testMarkdownBlocks)
	checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

	want := []Part{{
		Lines: []string{
			"keep0",
			"modify_local_v2",
			"keep1",
			"keep2",
			"ins_local_a",
			"ins_local_b",
			"keep3",
			"both_same_v2",
			"keep4",
		},
		Merged: []MergedChange{
			{From: 1, To: 2, Origin: OriginLocal, Base: []string{"modify_local"}},
			{From: 3, To: 3, Origin: OriginRemote, Base: []string{"delete_remote"}},
			{From: 4, To: 6, Origin: OriginLocal, Base: nil},
			{From: 7, To: 8, Origin: OriginBoth, Base: []string{"both_same"}},
		},
	}}
	if !reflect.DeepEqual(parts, want) {
		t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
	}

	// Undoing only the remote deletion restores delete_remote while keeping every
	// other auto-merged edit intact.
	undoneDeletion := undoOneMerged(parts[0].Lines, parts[0].Merged[1])
	wantAfterOneUndo := []string{
		"keep0",
		"modify_local_v2",
		"keep1",
		"delete_remote",
		"keep2",
		"ins_local_a",
		"ins_local_b",
		"keep3",
		"both_same_v2",
		"keep4",
	}
	if !slices.Equal(undoneDeletion, wantAfterOneUndo) {
		t.Fatalf("undo single deletion:\ngot:  %#v\nwant: %#v", undoneDeletion, wantAfterOneUndo)
	}

	// Undoing only the local insertion drops both inserted lines and keeps all
	// other edits intact.
	undoneInsertion := undoOneMerged(parts[0].Lines, parts[0].Merged[2])
	wantAfterInsertUndo := []string{
		"keep0",
		"modify_local_v2",
		"keep1",
		"keep2",
		"keep3",
		"both_same_v2",
		"keep4",
	}
	if !slices.Equal(undoneInsertion, wantAfterInsertUndo) {
		t.Fatalf("undo single insertion:\ngot:  %#v\nwant: %#v", undoneInsertion, wantAfterInsertUndo)
	}
}

func TestPlacesMergedStartAndEnd(t *testing.T) {
	t.Run("no conflicts with insert at start and delete at end", func(t *testing.T) {
		base := "keep\nremoved_end\n"
		local := "added_start\nkeep\nremoved_end\n"
		remote := "keep\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{{
			Lines: []string{"added_start", "keep"},
			Merged: []MergedChange{
				{From: 0, To: 1, Origin: OriginLocal, Base: nil},
				{From: 2, To: 2, Origin: OriginRemote, Base: []string{"removed_end"}},
			},
		}}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("delete at start and insert at end around a middle conflict", func(t *testing.T) {
		base := "drop_start\nkeep_a\n\nmid\n\nkeep_b\n"
		local := "keep_a\n\nmid_L\n\nkeep_b\n"
		remote := "drop_start\nkeep_a\n\nmid_R\n\nkeep_b\nadd_end\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{
			{
				Lines: []string{"keep_a", ""},
				Merged: []MergedChange{
					{From: 0, To: 0, Origin: OriginLocal, Base: []string{"drop_start"}},
				},
			},
			{
				Conflict: true,
				Base:     []string{"mid"},
				Local:    []string{"mid_L"},
				Remote:   []string{"mid_R"},
			},
			{
				Lines: []string{"", "keep_b", "add_end"},
				Merged: []MergedChange{
					{From: 2, To: 3, Origin: OriginRemote, Base: nil},
				},
			},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})
}

func TestPlacesMergedAllDeleted(t *testing.T) {
	cases := []struct {
		name             string
		base, local, rem string
		wantOrigin       Origin
		wantBase         []string
	}{
		{"deleted by both", "a\nb\n", "", "", OriginBoth, []string{"a", "b"}},
		{"deleted by local", "a\nb\n", "", "a\nb\n", OriginLocal, []string{"a", "b"}},
		{"deleted by remote", "a\nb\n", "a\nb\n", "", OriginRemote, []string{"a", "b"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parts, nl := Places(tc.base, tc.local, tc.rem, testMarkdownBlocks)
			checkPlacesInvariants(t, tc.base, tc.local, tc.rem, testMarkdownBlocks, parts, nl)

			want := []Part{{
				Lines: nil,
				Merged: []MergedChange{{
					From:   0,
					To:     0,
					Origin: tc.wantOrigin,
					Base:   tc.wantBase,
				}},
			}}
			if !reflect.DeepEqual(parts, want) {
				t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
			}
			if got := assembleParts(parts, nl, true); got != "" {
				t.Fatalf("assembled text = %q, want empty", got)
			}
		})
	}
}

func TestPlacesMergedNoBase(t *testing.T) {
	// It may have been added on one side or deleted on the other one.
	t.Run("one side has more than the other", func(t *testing.T) {
		text, more := "# Title\n\nShared\n", "# Title\n\nShared\n\nExtra\n"
		for _, c := range []struct{ local, remote string }{{more, text}, {text, more}} {
			parts, nl := Places("", c.local, c.remote, testMarkdownBlocks)
			checkPlacesInvariants(t, "", c.local, c.remote, testMarkdownBlocks, parts, nl)

			place := Part{Conflict: true, Local: []string{"", "Extra"}}
			if c.local == text {
				place.Local, place.Remote = place.Remote, place.Local
			}
			want := []Part{{Lines: []string{"# Title", "", "Shared"}}, place}
			if !reflect.DeepEqual(parts, want) {
				t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
			}
		}
	})

	t.Run("only blank lines differ", func(t *testing.T) {
		parts, _ := Places("", "One\n\n\nTwo\n", "One\n\nTwo\n", testMarkdownBlocks)
		if len(parts) != 1 || parts[0].Conflict {
			t.Fatalf("got %#v", parts)
		}
	})

	t.Run("only remote created file", func(t *testing.T) {
		parts, nl := Places("", "", "hello\nworld\n", testMarkdownBlocks)
		checkPlacesInvariants(t, "", "", "hello\nworld\n", testMarkdownBlocks, parts, nl)

		want := []Part{{
			Lines: []string{"hello", "world"},
			Merged: []MergedChange{
				{From: 0, To: 2, Origin: OriginRemote, Base: nil},
			},
		}}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})
}

func TestPlacesMergedPartiallyInConflict(t *testing.T) {
	// Chunk 1 (LeftOnly) replaces "old" with ["added_p1", "", "added_p2"].
	// Block expansion pulls "added_p2" into the following conflict paragraph, so
	// Chunk 1 partially overlaps the conflict and must NOT appear in Part[0].Merged,
	// while "added_p2" must appear in Base, Local, and Remote of Part[1].
	base := strings.Join([]string{
		"para1 line1",
		"old",
		"para2 line1",
		"para2 line2",
	}, "\n") + "\n"

	local := strings.Join([]string{
		"para1 line1",
		"added_p1",
		"",
		"added_p2",
		"para2 line1",
		"para2 line2 L",
	}, "\n") + "\n"

	remote := strings.Join([]string{
		"para1 line1",
		"old",
		"para2 line1",
		"para2 line2 R",
	}, "\n") + "\n"

	parts, nl := Places(base, local, remote, testMarkdownBlocks)
	checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

	want := []Part{
		{
			Lines:  []string{"para1 line1", "added_p1", ""},
			Merged: nil,
		},
		{
			Conflict: true,
			Base:     []string{"added_p2", "para2 line1", "para2 line2"},
			Local:    []string{"added_p2", "para2 line1", "para2 line2 L"},
			Remote:   []string{"added_p2", "para2 line1", "para2 line2 R"},
			Before:   []string{"para2 line1", "para2 line2"},
		},
	}
	if !reflect.DeepEqual(parts, want) {
		t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
	}
}

func TestPlacesMergedDeletionAtConflictBoundary(t *testing.T) {
	t.Run("deletion of another block between agreed part on left and conflict on right", func(t *testing.T) {
		base := "# Keep\n\ndeleted_line\n\npara 1\npara 2\n"
		local := "# Keep\n\npara 1\npara 2 L\n"
		remote := "# Keep\n\ndeleted_line\n\npara 1\npara 2 R\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{
			{
				Lines: []string{"# Keep", ""},
				Merged: []MergedChange{
					{From: 2, To: 2, Origin: OriginLocal, Base: []string{"deleted_line", ""}},
				},
			},
			{
				Conflict: true,
				Base:     []string{"para 1", "para 2"},
				Local:    []string{"para 1", "para 2 L"},
				Remote:   []string{"para 1", "para 2 R"},
			},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("deletion out of the block of the conflict on right", func(t *testing.T) {
		base := "# Keep\n\ndeleted_line\npara 1\npara 2\n"
		local := "# Keep\n\npara 1\npara 2 L\n"
		remote := "# Keep\n\ndeleted_line\npara 1\npara 2 R\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{
			{Lines: []string{"# Keep", ""}},
			{
				Conflict: true,
				Base:     []string{"para 1", "para 2"},
				Local:    []string{"para 1", "para 2 L"},
				Remote:   []string{"para 1", "para 2 R"},
				Before:   []string{"deleted_line", "para 1", "para 2"},
			},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("deletion out of the block of the conflict on left", func(t *testing.T) {
		base := "para 1\npara 2\ndeleted_line\n\n# Keep\n"
		local := "para 1 L\npara 2\n\n# Keep\n"
		remote := "para 1 R\npara 2\ndeleted_line\n\n# Keep\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{
			{
				Conflict: true,
				Base:     []string{"para 1", "para 2"},
				Local:    []string{"para 1 L", "para 2"},
				Remote:   []string{"para 1 R", "para 2"},
				Before:   []string{"para 1", "para 2", "deleted_line"},
			},
			{Lines: []string{"", "# Keep"}},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("deletion at BOF next to conflict has no adjacent normal part", func(t *testing.T) {
		base := "deleted_line\npara 1\npara 2\n"
		local := "para 1\npara 2 L\n"
		remote := "deleted_line\npara 1\npara 2 R\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{{
			Conflict: true,
			Base:     []string{"para 1", "para 2"},
			Local:    []string{"para 1", "para 2 L"},
			Remote:   []string{"para 1", "para 2 R"},
			Before:   []string{"deleted_line", "para 1", "para 2"},
		}}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("deletion at EOF next to conflict has no adjacent normal part", func(t *testing.T) {
		base := "para 1\npara 2\ndeleted_line\n"
		local := "para 1 L\npara 2\n"
		remote := "para 1 R\npara 2\ndeleted_line\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{{
			Conflict: true,
			Base:     []string{"para 1", "para 2"},
			Local:    []string{"para 1 L", "para 2"},
			Remote:   []string{"para 1 R", "para 2"},
			Before:   []string{"para 1", "para 2", "deleted_line"},
		}}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("deletion of whole blocks with a conflict on every side", func(t *testing.T) {
		code := func(line string) string { return "```go\n" + line + "\n```\n" }
		base := "# gone 1\n" + code("a") + "# gone 2\n" + code("b") + "# gone 3\n"
		local := code("a L") + code("b L")
		remote := "# gone 1\n" + code("a R") + "# gone 2\n" + code("b R") + "# gone 3\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		gone := func(line string) Part {
			return Part{Lines: []string{}, Merged: []MergedChange{{Origin: OriginLocal, Base: []string{line}}}}
		}
		conflict := func(line string) Part {
			return Part{Conflict: true, Base: SplitLines(code(line)), Local: SplitLines(code(line + " L")), Remote: SplitLines(code(line + " R"))}
		}
		want := []Part{gone("# gone 1"), conflict("a"), gone("# gone 2"), conflict("b"), gone("# gone 3")}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})

	t.Run("deletion pinched between two adjacent conflicts is omitted", func(t *testing.T) {
		base := "```go\nx := 1\n```\ndeleted_line\npara 1\npara 2\n"
		local := "```go\nx := 2\n```\npara 1\npara 2 L\n"
		remote := "```go\nx := 3\n```\ndeleted_line\npara 1\npara 2 R\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)

		want := []Part{
			{
				Conflict: true,
				Base:     []string{"```go", "x := 1", "```"},
				Local:    []string{"```go", "x := 2", "```"},
				Remote:   []string{"```go", "x := 3", "```"},
			},
			{
				Conflict: true,
				Base:     []string{"para 1", "para 2"},
				Local:    []string{"para 1", "para 2 L"},
				Remote:   []string{"para 1", "para 2 R"},
				Before:   []string{"deleted_line", "para 1", "para 2"},
			},
		}
		if !reflect.DeepEqual(parts, want) {
			t.Fatalf("got:\n%#v\nwant:\n%#v", parts, want)
		}
	})
}

func TestPlacesRandomizedArbitraryBlocks(t *testing.T) {
	rng := rand.New(rand.NewSource(987654321))

	randomBlocks := func(seed int64, text string) []LineRange {
		lines := SplitLines(text)
		n := len(lines)
		if n == 0 {
			return nil
		}
		r := rand.New(rand.NewSource(seed))
		var out []LineRange
		for pos := 0; pos < n; {
			if r.Intn(4) == 0 {
				// Leave a gap of 1-2 uncovered lines.
				pos += 1 + r.Intn(2)
				continue
			}
			span := 1 + r.Intn(5)
			to := min(n, pos+span)
			out = append(out, LineRange{From: pos, To: to})
			pos = to
		}
		return out
	}

	for trial := 0; trial < 200; trial++ {
		n := 1 + rng.Intn(20)
		baseLines := make([]string, n)
		for i := range baseLines {
			baseLines[i] = fmt.Sprintf("L%d", i)
		}
		localLines := mutateMarkdown(rng, baseLines)
		remoteLines := mutateMarkdown(rng, baseLines)
		if rng.Intn(8) == 0 {
			baseLines = nil
		}

		base := JoinLines(baseLines, true)
		local := JoinLines(localLines, true)
		remote := JoinLines(remoteLines, true)

		// Deterministic per-text random block partition so L* and R* can have
		// completely independent block layouts while remaining deterministic.
		trialSeed := rng.Int63()
		blocksFn := func(text string) []LineRange {
			var h int64 = trialSeed
			for i := 0; i < len(text); i++ {
				h = h*31 + int64(text[i])
			}
			return randomBlocks(h, text)
		}

		parts, nl := Places(base, local, remote, blocksFn)
		t.Run(fmt.Sprintf("arb_%03d", trial), func(t *testing.T) {
			checkPlacesInvariants(t, base, local, remote, blocksFn, parts, nl)
		})
	}
}

func TestPlacesRandomizedProperties(t *testing.T) {
	rng := rand.New(rand.NewSource(20261223))

	const trials = 300
	for trial := 0; trial < trials; trial++ {
		baseLines := generateRandomMarkdown(rng, 2+rng.Intn(8))
		localLines := mutateMarkdown(rng, baseLines)
		remoteLines := mutateMarkdown(rng, baseLines)

		// Occasionally test baseless merges.
		if rng.Intn(8) == 0 {
			baseLines = nil
		}

		// Vary line endings and trailing newlines.
		sep := "\n"
		if rng.Intn(6) == 0 {
			sep = "\r\n"
		}
		format := func(lines []string) string {
			if len(lines) == 0 {
				return ""
			}
			s := strings.Join(lines, sep)
			if rng.Intn(4) != 0 {
				s += sep
			}
			return s
		}

		base := format(baseLines)
		local := format(localLines)
		remote := format(remoteLines)

		var blocksFn func(string) []LineRange
		switch rng.Intn(10) {
		case 0:
			blocksFn = nil
		case 1:
			blocksFn = func(string) []LineRange { return nil }
		default:
			blocksFn = testMarkdownBlocks
		}

		parts, nl := Places(base, local, remote, blocksFn)
		t.Run(fmt.Sprintf("trial_%03d", trial), func(t *testing.T) {
			checkPlacesInvariants(t, base, local, remote, blocksFn, parts, nl)
		})
	}
}

func generateRandomMarkdown(rng *rand.Rand, numBlocks int) []string {
	var lines []string
	for b := 0; b < numBlocks; b++ {
		if b > 0 && rng.Intn(5) != 0 {
			lines = append(lines, "")
		}
		switch rng.Intn(5) {
		case 0: // paragraph
			n := 1 + rng.Intn(4)
			for i := 0; i < n; i++ {
				lines = append(lines, fmt.Sprintf("p%d_%d", b, i))
			}
		case 1: // table
			lines = append(lines, "| h1 | h2 |", "|---|---|")
			rows := 1 + rng.Intn(4)
			for r := 0; r < rows; r++ {
				lines = append(lines, fmt.Sprintf("| r%d_%d | v%d |", b, r, r))
			}
		case 2: // fenced code block (possibly with internal blank line)
			lines = append(lines, "```go")
			n := 1 + rng.Intn(4)
			for i := 0; i < n; i++ {
				if rng.Intn(4) == 0 {
					lines = append(lines, "")
				} else {
					lines = append(lines, fmt.Sprintf("code_%d_%d()", b, i))
				}
			}
			lines = append(lines, "```")
		case 3: // heading
			lines = append(lines, fmt.Sprintf("## Heading %d", b))
		case 4: // list items
			items := 1 + rng.Intn(3)
			for it := 0; it < items; it++ {
				lines = append(lines, fmt.Sprintf("- item %d_%d", b, it))
				if rng.Intn(2) == 0 {
					lines = append(lines, fmt.Sprintf("  cont %d_%d", b, it))
				}
			}
		}
	}
	return lines
}

func mutateMarkdown(rng *rand.Rand, base []string) []string {
	out := slices.Clone(base)
	edits := 1 + rng.Intn(6)
	vocab := []string{
		"",
		"edited line",
		"another edit",
		"| changed | cell |",
		"```",
		"```go",
		"# Inserted heading",
		"- inserted item",
		"  indented line",
	}
	for e := 0; e < edits; e++ {
		op := rng.Intn(4)
		switch op {
		case 0: // modify a line
			if len(out) == 0 {
				continue
			}
			idx := rng.Intn(len(out))
			if rng.Intn(2) == 0 {
				out[idx] = out[idx] + fmt.Sprintf("_m%d", rng.Intn(5))
			} else {
				out[idx] = vocab[rng.Intn(len(vocab))]
			}
		case 1: // delete 1-2 lines
			if len(out) == 0 {
				continue
			}
			idx := rng.Intn(len(out))
			del := min(1+rng.Intn(2), len(out)-idx)
			out = slices.Delete(out, idx, idx+del)
		case 2: // insert 1-2 lines
			idx := rng.Intn(len(out) + 1)
			cnt := 1 + rng.Intn(2)
			ins := make([]string, cnt)
			for k := range ins {
				if rng.Intn(2) == 0 {
					ins[k] = fmt.Sprintf("ins_%d_%d", e, rng.Intn(6))
				} else {
					ins[k] = vocab[rng.Intn(len(vocab))]
				}
			}
			out = slices.Insert(out, idx, ins...)
		case 3: // delete all (rare)
			if rng.Intn(20) == 0 {
				out = nil
			}
		}
	}
	return out
}

func TestPlacesLargeInputLinearPerformance(t *testing.T) {
	t.Run("placesFromSession 20k lines 1000 conflicts", func(t *testing.T) {
		const numBlocks = 2000 // 2000 * 10 lines = 20,000 lines, 1000 conflicts
		const blockLines = 9   // 9 content lines + 1 blank separator = 10 lines per block

		var chunks []Chunk
		var lBlocks, rBlocks []LineRange
		lineIdx := 0
		for b := 0; b < numBlocks; b++ {
			bStart := lineIdx
			if b%2 == 0 {
				// Agreed prefix of 4 lines, conflict on line 4, agreed suffix of 4 lines.
				pre := make([]string, 4)
				for k := range pre {
					pre[k] = fmt.Sprintf("b%d_pre%d", b, k)
				}
				chunks = append(chunks, Chunk{
					Kind:        ChunkUnchanged,
					BaseLines:   pre,
					LeftLines:   pre,
					RightLines:  pre,
					ResultLines: pre,
				})
				chunks = append(chunks, Chunk{
					Kind:        ChunkConflict,
					BaseLines:   []string{fmt.Sprintf("b%d_mid", b)},
					LeftLines:   []string{fmt.Sprintf("b%d_midL", b)},
					RightLines:  []string{fmt.Sprintf("b%d_midR", b)},
					ResultLines: []string{fmt.Sprintf("b%d_mid", b)},
				})
				post := make([]string, 4)
				for k := range post {
					post[k] = fmt.Sprintf("b%d_post%d", b, k)
				}
				chunks = append(chunks, Chunk{
					Kind:        ChunkUnchanged,
					BaseLines:   post,
					LeftLines:   post,
					RightLines:  post,
					ResultLines: post,
				})
			} else {
				same := make([]string, blockLines-1)
				for k := range same {
					same[k] = fmt.Sprintf("b%d_same%d", b, k)
				}
				chunks = append(chunks, Chunk{
					Kind:        ChunkUnchanged,
					BaseLines:   same,
					LeftLines:   same,
					RightLines:  same,
					ResultLines: same,
				})
				chunks = append(chunks, Chunk{
					Kind:        ChunkLeftOnly,
					BaseLines:   []string{fmt.Sprintf("b%d_old", b)},
					LeftLines:   []string{fmt.Sprintf("b%d_auto", b)},
					RightLines:  []string{fmt.Sprintf("b%d_old", b)},
					ResultLines: []string{fmt.Sprintf("b%d_auto", b)},
				})
			}
			lBlocks = append(lBlocks, LineRange{From: bStart, To: bStart + blockLines})
			rBlocks = append(rBlocks, LineRange{From: bStart, To: bStart + blockLines})
			lineIdx += blockLines

			// Blank separator line between blocks.
			chunks = append(chunks, Chunk{
				Kind:        ChunkUnchanged,
				BaseLines:   []string{""},
				LeftLines:   []string{""},
				RightLines:  []string{""},
				ResultLines: []string{""},
			})
			lineIdx++
		}

		s := &Session{Chunks: chunks, TrailingNewline: true}
		call := 0
		blocks := func(string) []LineRange {
			call++
			if call == 1 {
				return lBlocks
			}
			return rBlocks
		}

		start := time.Now()
		parts := placesFromSession(s, blocks)
		elapsed := time.Since(start)

		if got := countConflicts(parts); got != numBlocks/2 {
			t.Fatalf("conflicts = %d, want %d", got, numBlocks/2)
		}
		mergedTotal := 0
		for _, p := range parts {
			if !p.Conflict {
				mergedTotal += len(p.Merged)
			}
		}
		if mergedTotal != numBlocks/2 {
			t.Fatalf("merged changes = %d, want %d", mergedTotal, numBlocks/2)
		}
		if elapsed > 2*time.Second {
			t.Fatalf("20k lines with 1000 conflicts took %v, expected linear speed", elapsed)
		}
	})

	t.Run("placesFromSession 20k lines worst-case staircase cascade", func(t *testing.T) {
		const totalLines = 20000
		const conflictEvery = 40 // 500 conflicts inside one giant staggered chain

		chunks := make([]Chunk, 0, totalLines)
		for i := 0; i < totalLines; i++ {
			if i%conflictEvery == 20 {
				chunks = append(chunks, Chunk{
					Kind:        ChunkConflict,
					BaseLines:   []string{"b"},
					LeftLines:   []string{"l"},
					RightLines:  []string{"r"},
					ResultLines: []string{"b"},
				})
			} else {
				line := []string{"s"}
				chunks = append(chunks, Chunk{
					Kind:        ChunkUnchanged,
					BaseLines:   line,
					LeftLines:   line,
					RightLines:  line,
					ResultLines: line,
				})
			}
		}

		// L* blocks: [0,2), [2,4), [4,6), ...
		// R* blocks: [0,1), [1,3), [3,5), ..., [N-1,N)
		// Every cut 1..N-1 is forbidden on either L* or R*, so all 500 conflicts
		// must collapse into 1 conflict in linear time.
		var lBlocks, rBlocks []LineRange
		for i := 0; i < totalLines; i += 2 {
			lBlocks = append(lBlocks, LineRange{From: i, To: min(i+2, totalLines)})
		}
		rBlocks = append(rBlocks, LineRange{From: 0, To: 1})
		for i := 1; i < totalLines; i += 2 {
			rBlocks = append(rBlocks, LineRange{From: i, To: min(i+2, totalLines)})
		}

		s := &Session{Chunks: chunks, TrailingNewline: true}
		call := 0
		blocks := func(string) []LineRange {
			call++
			if call == 1 {
				return lBlocks
			}
			return rBlocks
		}

		start := time.Now()
		parts := placesFromSession(s, blocks)
		elapsed := time.Since(start)

		if len(parts) != 1 || !parts[0].Conflict || len(parts[0].Base) != totalLines || len(parts[0].Local) != totalLines || len(parts[0].Remote) != totalLines {
			t.Fatalf("expected 1 full-document conflict, got len=%d", len(parts))
		}
		if elapsed > 2*time.Second {
			t.Fatalf("20k-line staircase cascade took %v, expected linear speed", elapsed)
		}
	})

	t.Run("Places end-to-end 10k lines with 200 conflicts", func(t *testing.T) {
		// 4100 unchanged prefix lines + 1800 middle lines (200 conflicts) + 4100
		// unchanged suffix lines = 10,000 lines total while keeping matchAnchors'
		// middle window under its 4M cell cutoff.
		var baseLines, localLines, remoteLines []string
		for i := 0; i < 4100; i++ {
			line := fmt.Sprintf("pre_%d", i)
			if i%5 == 4 {
				line = ""
			}
			baseLines = append(baseLines, line)
			localLines = append(localLines, line)
			remoteLines = append(remoteLines, line)
		}
		for c := 0; c < 200; c++ {
			// Each block is 8 content lines + 1 blank separator = 9 lines (200 * 9 = 1800).
			for k := 0; k < 8; k++ {
				if k == 4 {
					baseLines = append(baseLines, fmt.Sprintf("mid_%d_b", c))
					localLines = append(localLines, fmt.Sprintf("mid_%d_l", c))
					remoteLines = append(remoteLines, fmt.Sprintf("mid_%d_r", c))
				} else {
					line := fmt.Sprintf("mid_%d_%d", c, k)
					baseLines = append(baseLines, line)
					localLines = append(localLines, line)
					remoteLines = append(remoteLines, line)
				}
			}
			baseLines = append(baseLines, "")
			localLines = append(localLines, "")
			remoteLines = append(remoteLines, "")
		}
		for i := 0; i < 4100; i++ {
			line := fmt.Sprintf("post_%d", i)
			if i%5 == 4 {
				line = ""
			}
			baseLines = append(baseLines, line)
			localLines = append(localLines, line)
			remoteLines = append(remoteLines, line)
		}

		base := strings.Join(baseLines, "\n") + "\n"
		local := strings.Join(localLines, "\n") + "\n"
		remote := strings.Join(remoteLines, "\n") + "\n"

		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		if got := countConflicts(parts); got != 200 {
			t.Fatalf("conflicts = %d, want 200", got)
		}
		if gotB := assemblePartsBase(parts, nl); gotB != base {
			t.Fatalf("all-base mismatch on 10k-line document")
		}
		if gotL := assembleParts(parts, nl, true); gotL != local {
			t.Fatalf("all-local mismatch on 10k-line document")
		}
		if gotR := assembleParts(parts, nl, false); gotR != remote {
			t.Fatalf("all-remote mismatch on 10k-line document")
		}
	})
}

func BenchmarkPlacesFromSession10k(b *testing.B) {
	const numBlocks = 1000 // 10,000 lines, 500 conflicts
	const blockLines = 9

	var chunks []Chunk
	var lBlocks, rBlocks []LineRange
	lineIdx := 0
	for blk := 0; blk < numBlocks; blk++ {
		bStart := lineIdx
		if blk%2 == 0 {
			pre := []string{"p0", "p1", "p2", "p3"}
			post := []string{"q0", "q1", "q2", "q3"}
			chunks = append(chunks,
				Chunk{Kind: ChunkUnchanged, BaseLines: pre, LeftLines: pre, RightLines: pre, ResultLines: pre},
				Chunk{Kind: ChunkConflict, BaseLines: []string{"m"}, LeftLines: []string{"ml"}, RightLines: []string{"mr"}, ResultLines: []string{"m"}},
				Chunk{Kind: ChunkUnchanged, BaseLines: post, LeftLines: post, RightLines: post, ResultLines: post},
			)
		} else {
			same := []string{"s0", "s1", "s2", "s3", "s4", "s5", "s6", "s7", "s8"}
			chunks = append(chunks, Chunk{Kind: ChunkUnchanged, BaseLines: same, LeftLines: same, RightLines: same, ResultLines: same})
		}
		lBlocks = append(lBlocks, LineRange{From: bStart, To: bStart + blockLines})
		rBlocks = append(rBlocks, LineRange{From: bStart, To: bStart + blockLines})
		lineIdx += blockLines
		chunks = append(chunks, Chunk{Kind: ChunkUnchanged, BaseLines: []string{""}, LeftLines: []string{""}, RightLines: []string{""}, ResultLines: []string{""}})
		lineIdx++
	}
	s := &Session{Chunks: chunks, TrailingNewline: true}
	blocks := func(text string) []LineRange {
		if strings.Contains(text, "ml") {
			return lBlocks
		}
		return rBlocks
	}

	b.ResetTimer()
	for b.Loop() {
		parts := placesFromSession(s, blocks)
		if len(parts) == 0 {
			b.Fatal("empty parts")
		}
	}
}
