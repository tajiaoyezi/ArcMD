package merge

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func TestUnifiedDiffHunksAndSkipBlocks(t *testing.T) {
	var oldB, newB []string
	for i := 1; i <= 20; i++ {
		line := "line " + string(rune('A'+i-1))
		oldB = append(oldB, line)
		if i == 10 {
			newB = append(newB, "line J modified")
		} else {
			newB = append(newB, line)
		}
	}
	fd := UnifiedDiff(strings.Join(oldB, "\n")+"\n", strings.Join(newB, "\n")+"\n", 2)
	if fd.Added != 1 || fd.Removed != 1 {
		t.Fatalf("got +%d -%d, want +1 -1", fd.Added, fd.Removed)
	}
	if len(fd.Blocks) != 3 || !fd.Blocks[0].IsSkip || fd.Blocks[1].IsSkip || !fd.Blocks[2].IsSkip {
		t.Fatalf("expected [Skip, Hunk, Skip], got %+v", fd.Blocks)
	}
	if fd.Blocks[0].HiddenCount != 7 || fd.Blocks[2].HiddenCount != 8 {
		t.Fatalf("unexpected skip counts: %d and %d", fd.Blocks[0].HiddenCount, fd.Blocks[2].HiddenCount)
	}
	hasSpans := false
	for _, l := range fd.Blocks[1].Lines {
		if len(l.Spans) > 0 {
			hasSpans = true
		}
	}
	if !hasSpans {
		t.Fatal("expected intra-line grapheme spans on modified line pair")
	}
}

// sideText is the merged text with the lines of one side for each conflict.
func sideText(s *Session, right bool) string {
	var lines []string
	for _, ch := range s.Chunks {
		switch {
		case ch.Kind != ChunkConflict:
			lines = append(lines, ch.ResultLines...)
		case right:
			lines = append(lines, ch.RightLines...)
		default:
			lines = append(lines, ch.LeftLines...)
		}
	}
	return JoinLines(lines, s.TrailingNewline)
}

func TestThreeWayAutoMerge(t *testing.T) {
	base := "# 标题\n\n第一段原文\n\n中间公共段\n\n最后一段原文\n"
	local := "# 标题（本地微调）\n\n第一段本地修改\n\n中间公共段\n\n最后一段原文\n"
	remote := "# 标题\n\n第一段云端修改\n\n中间公共段\n\n最后一段云端补充\n"

	s := NewSession(base, local, remote)
	if s.UnresolvedConflicts() != 1 {
		t.Fatalf("expected 1 conflict, got %d (chunks=%+v)", s.UnresolvedConflicts(), s.Chunks)
	}
	if got := s.ResultText(); got != base {
		t.Fatalf("nothing is taken yet, got %q", got)
	}
	if applied := s.ApplyNonConflicting(); applied != 2 || s.UnresolvedConflicts() != 1 {
		t.Fatalf("after ApplyNonConflicting: applied=%d conflicts=%d", applied, s.UnresolvedConflicts())
	}
	for _, ch := range s.Chunks {
		if ch.Kind == ChunkConflict && (ch.LeftStart != 2 || strings.Join(ch.LeftLines, "|") != "第一段本地修改" || strings.Join(ch.RightLines, "|") != "第一段云端修改") {
			t.Fatalf("got %+v", ch)
		}
	}
	merged := "# 标题（本地微调）\n\n%s\n\n中间公共段\n\n最后一段云端补充\n"
	for got, want := range map[string]string{s.ResultText(): "第一段原文", sideText(s, false): "第一段本地修改", sideText(s, true): "第一段云端修改"} {
		if got != fmt.Sprintf(merged, want) {
			t.Fatalf("got %q, want it with %q", got, want)
		}
	}
}

func TestThreeWayBaselessSyntheticAnchors(t *testing.T) {
	local := "# Project\n\nShared intro\n\nLocal bullet\n\nShared footer\n"
	remote := "# Project\n\nShared intro\n\nRemote bullet\n\nShared footer\n"

	s := NewSession("", local, remote)
	if s.UnresolvedConflicts() != 1 {
		t.Fatalf("expected 1 pinpoint conflict without base, got %d", s.UnresolvedConflicts())
	}
	if got := sideText(s, true); got != remote {
		t.Fatalf("the remote text comes out as\n%s", got)
	}
	if got := sideText(s, false); got != local {
		t.Fatalf("the local text comes out as\n%s", got)
	}
}

// Blank lines are no reason to take one paragraph for another.
func TestThreeWayMatchesTextBeforeBlankLines(t *testing.T) {
	const above, below = "Added above.\n\n", "\nAdded below.\n"
	s := NewSession("", "# T\n\n"+above+"Shared.\n", "# T\n\nShared.\n"+below)
	var got []string
	for _, ch := range s.Chunks {
		if ch.Kind == ChunkConflict {
			got = append(got, JoinLines(ch.LeftLines, true)+"|"+JoinLines(ch.RightLines, true))
		}
	}
	if want := []string{above + "|", "|" + below}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	// One side put a paragraph elsewhere, the other one changed it.
	s = NewSession("A\n\nB\n\nC\n", "A\n\nC\n\nD\n", "A\n\nB\n\nC, changed\n")
	s.ApplyNonConflicting()
	if got := s.ResultText(); s.UnresolvedConflicts() > 1 || strings.Contains(sideText(s, true), "C\n") {
		t.Fatalf("%d conflicts, %q", s.UnresolvedConflicts(), got)
	}
}

// Changes far apart in a long text are places of their own.
func TestThreeWayLongText(t *testing.T) {
	text := func(changed map[int]string) string {
		var b strings.Builder
		for i := range 3000 {
			line, ok := changed[i]
			if !ok {
				line = fmt.Sprintf("Paragraph %d", i)
			}
			b.WriteString(line + "\n\n")
		}
		return b.String()
	}
	sess := NewSession(text(nil), text(map[int]string{3: "mine", 1500: "left", 2990: "end"}), text(map[int]string{3: "theirs", 700: "right"}))
	kinds := map[ChunkKind]int{}
	for _, ch := range sess.Chunks {
		kinds[ch.Kind]++
	}
	if kinds[ChunkConflict] != 1 || kinds[ChunkLeftOnly] != 2 || kinds[ChunkRightOnly] != 1 {
		t.Fatalf("got %v", kinds)
	}
	sess.ApplyNonConflicting()
	if got := sess.UnresolvedConflicts(); got != 1 {
		t.Fatalf("%d conflicts", got)
	}
	// Without a line that stands once there is nothing to hold on to.
	same := strings.Repeat("a\nb\n", 1500)
	sess = NewSession("x\n"+same+"x\n", "y\n"+same+"y\n", "x\n"+same+"x\n")
	sess.ApplyNonConflicting()
	if got := sess.ResultText(); got != "y\n"+same+"y\n" {
		t.Fatal("the text of the only side that changed is gone")
	}
}

func TestUniqueAnchors(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	for range 2000 {
		random := func() []string {
			out := make([]string, rng.IntN(12))
			for i := range out {
				out[i] = string(rune('a' + rng.IntN(16)))
			}
			return out
		}
		a, b := random(), random()
		count := func(in []string, line string) (n int) {
			for _, l := range in {
				if l == line {
					n++
				}
			}
			return n
		}
		// best[i] is the longest run that ends with line i of a.
		best, want := make([]int, len(a)), 0
		for i, line := range a {
			if count(a, line) != 1 || count(b, line) != 1 {
				continue
			}
			best[i] = 1
			for k := range i {
				if best[k] > 0 && slices.Index(b, a[k]) < slices.Index(b, line) {
					best[i] = max(best[i], best[k]+1)
				}
			}
			want = max(want, best[i])
		}
		got := uniqueAnchors(a, b)
		if len(got) != want {
			t.Fatalf("%v and %v: %d pairs, want %d", a, b, len(got), want)
		}
		for n, p := range got {
			if a[p[0]] != b[p[1]] || count(a, a[p[0]]) != 1 || count(b, a[p[0]]) != 1 || n > 0 && (p[0] <= got[n-1][0] || p[1] <= got[n-1][1]) {
				t.Fatalf("%v and %v: %v", a, b, got)
			}
		}
	}
}

func TestWithLineEndingsOf(t *testing.T) {
	for _, c := range []struct{ like, want string }{
		{"", "a\nb\n"},
		{"one line", "a\nb\n"},
		{"1\n2\n", "a\nb\n"},
		{"1\r\n2\r\n", "a\r\nb\r\n"},
		{"1\r\n2\r\n3\n", "a\r\nb\r\n"},
		{"1\r\n2\n", "a\nb\n"},
		{"1\r\n2\n3\n", "a\nb\n"},
	} {
		if got := WithLineEndingsOf("a\nb\n", c.like); got != c.want {
			t.Errorf("like %q: %q, want %q", c.like, got, c.want)
		}
	}
}
