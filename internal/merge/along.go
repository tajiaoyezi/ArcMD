package merge

import "slices"

// Along puts what changed from was to now into the other versions of that text
// too, as if it had always been there. It leaves out what it changed where one
// of them says anything else than was.
func Along(was, now string, others ...string) []string {
	out := slices.Clone(others)
	if len(SplitLines(was)) == 0 {
		return out
	}
	// lines are those of was that a change is about.
	type lines struct{ from, to int }
	changes := func(s *Session, fn func(at lines, ch *Chunk)) {
		n := 0
		for i := range s.Chunks {
			ch := &s.Chunks[i]
			at := lines{n, n + len(ch.BaseLines)}
			n = at.to
			fn(at, ch)
		}
	}
	sessions := make([]*Session, len(others))
	alone := make([]map[lines][]string, len(others))
	for i, text := range others {
		sessions[i], alone[i] = NewSession(was, text, now), map[lines][]string{}
		changes(sessions[i], func(at lines, ch *Chunk) {
			if ch.Kind == ChunkRightOnly {
				alone[i][at] = ch.RightLines
			}
		})
	}
	for i, s := range sessions {
		changes(s, func(at lines, ch *Chunk) {
			ch.ResultLines = ch.LeftLines
			if ch.Kind == ChunkRightOnly && !slices.ContainsFunc(alone, func(a map[lines][]string) bool {
				new, ok := a[at]
				return !ok || !slices.Equal(new, ch.RightLines)
			}) {
				ch.ResultLines = ch.RightLines
			}
		})
		out[i] = s.ResultText()
	}
	return out
}
