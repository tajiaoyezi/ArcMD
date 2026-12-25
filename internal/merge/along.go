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
	// change puts lines in the place of those from to to of was. Properties
	// that are new in one place are a change each.
	type change struct {
		from, to int
		lines    string
	}
	changes := func(s *Session, fn func(c change, ch *Chunk)) {
		n := 0
		for i := range s.Chunks {
			ch := &s.Chunks[i]
			c := change{n, n + len(ch.BaseLines), JoinLines(ch.RightLines, true)}
			n = c.to
			fn(c, ch)
		}
	}
	sessions := make([]*Session, len(others))
	alone := make([]map[change]bool, len(others))
	for i, text := range others {
		sessions[i], alone[i] = NewSession(was, text, now), map[change]bool{}
		changes(sessions[i], func(c change, ch *Chunk) {
			alone[i][c] = ch.Kind == ChunkRightOnly
		})
	}
	for i, s := range sessions {
		changes(s, func(c change, ch *Chunk) {
			ch.ResultLines = ch.LeftLines
			if !slices.ContainsFunc(alone, func(a map[change]bool) bool { return !a[c] }) {
				ch.ResultLines = ch.RightLines
			}
		})
		out[i] = s.ResultText()
	}
	return out
}
