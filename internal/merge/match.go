package merge

import (
	"math"
	"regexp"
	"slices"
	"strings"
)

// section is what stands under a title, with it. The first section of a text is
// what stands above its first title.
type section struct {
	LineRange
	title string // "" for the first section
	path  string // the titles above it, and its own
}

var (
	heading = regexp.MustCompile(`^ {0,3}(#{1,6})([ \t]|$)`)
	naming  = regexp.MustCompile(`^(\*\*[^*]+\*\*|__[^_]+__|[^\s|>#].*[:：])$`)
)

// sectionsOf splits a text at its headings, and at the paragraphs that name what
// follows them: "**Monday**" or "Decided:".
func sectionsOf(p passage) []section {
	const below = 7 // the level of these paragraphs
	out := []section{{}}
	var above [below + 1]string
	var r reader
	blank := true // the line above
	for i, line := range p.lines {
		inside := r.fence != ""
		r.read(p.lines[i : i+1])
		text, level := strings.TrimSpace(line), 0
		if !inside && r.fence == "" && !r.html && len(r.in) == 0 {
			if m := heading.FindStringSubmatch(line); m != nil {
				level = len(m[1])
			} else if blank && naming.MatchString(text) {
				level = below
			}
		}
		if blank = text == ""; level == 0 {
			continue
		}
		above[level] = text
		clear(above[level+1:])
		out[len(out)-1].To = i
		out = append(out, section{LineRange{i, i}, text, strings.Join(above[1:], "\x00")})
	}
	out[len(out)-1].To = len(p.lines)
	return out
}

// matchLines returns a mapping from each line of a to the same line of b, or -1.
// What stands under a title is looked for under that title first: what else has
// the same lines may be a copy of it that one side made and went on with.
func matchLines(a, b passage) []int {
	x, y := sectionsOf(a), sectionsOf(b)
	if len(x) == 1 && len(y) == 1 {
		return matchText(a.keys, b.keys)
	}
	m := make([]int, len(a.keys))
	for i := range m {
		m[i] = -1
	}
	pairs := pairSections(a, b, x, y)
	for n, p := range pairs {
		next := [2]int{len(x), len(y)}
		if n+1 < len(pairs) {
			next = pairs[n+1]
		}
		s, t := x[p[0]], y[p[1]]
		endA, endB := len(a.keys), len(b.keys) // where the next pair begins
		if n+1 < len(pairs) {
			endA, endB = x[next[0]].From, y[next[1]].From
		}
		titles := n+1 < len(pairs) && x[next[0]].title == y[next[1]].title
		if next == [2]int{p[0] + 1, p[1] + 1} {
			matchInto(m, a.keys, b.keys, s.LineRange, t.LineRange, s.title == t.title && p != [2]int{}, titles)
			continue
		}
		matchInto(m, a.keys, b.keys, s.LineRange, t.LineRange, s.title == t.title && p != [2]int{}, false)
		// There is a title on one side only: it may stand above what was the end
		// of this section, or have taken the place of another one.
		inB := map[int]bool{} // what is matched there
		for _, j := range m[s.From:s.To] {
			inB[j] = true
		}
		fromA, fromB := restOf(m, a.keys, b.keys, s.LineRange, t.LineRange)
		keysA := withoutCopies(a.keys, x[p[0]+1:next[0]], b.keys, t.LineRange, fromB, func(i int) bool { return inB[i] }, "\x01copy in a")
		keysB := withoutCopies(b.keys, y[p[1]+1:next[1]], a.keys, s.LineRange, fromA, func(i int) bool { return m[i] >= 0 }, "\x01copy in b")
		for i := s.From; i < s.To; i++ {
			if i >= fromA || m[i] >= fromB {
				m[i] = -1
			}
		}
		matchInto(m, keysA, keysB, LineRange{fromA, endA}, LineRange{fromB, endB}, false, titles)
	}
	return m
}

// matchInto matches the lines p of a with the lines q of b. With above, the
// first lines of them are a pair, and with below the lines after them are.
func matchInto(m []int, a, b []string, p, q LineRange, above, below bool) {
	const first, last = "\x01first", "\x01last"
	cut := func(keys []string, r LineRange) []string {
		out := slices.Clone(keys[r.From:r.To])
		if above {
			out[0] = first
		}
		if below {
			out = append(out, last)
		}
		return out
	}
	for i, j := range matchText(cut(a, p), cut(b, q)) {
		if j >= 0 && p.From+i < p.To {
			m[p.From+i] = q.From + j
		}
	}
}

// restOf is where the paragraphs begin at the end of a section that have no
// version in the other text of that section.
func restOf(m []int, a, b []string, s, t LineRange) (fromA, fromB int) {
	x, y := paragraphs(a, s.From, s.To), paragraphs(b, t.From, t.To)
	matched := make(map[int]bool, len(m))
	for i := s.From; i < s.To; i++ {
		if m[i] >= 0 && strings.TrimSpace(a[i]) != "" {
			matched[m[i]] = true
		}
	}
	n, k := len(x), len(y)
	for n > 0 && !slices.ContainsFunc(m[x[n-1].From:x[n-1].To], func(at int) bool { return at >= 0 }) {
		n--
	}
	for k > 0 && !slices.ContainsFunc(linesOf(y[k-1]), func(i int) bool { return matched[i] }) {
		k--
	}
	restA, restB := x[n:], y[k:]
	others := newAlike(b, restB)
	for i, p := range restA {
		if last := others.last(a[p.From:p.To], sameLeast); last >= 0 {
			n, k = max(n, len(x)-len(restA)+i+1), max(k, len(y)-len(restB)+last+1)
		}
	}
	end := func(all []LineRange, n int, s LineRange) int {
		if n == 0 {
			return s.From
		}
		return all[n-1].To
	}
	return end(x, n, s), end(y, k, t)
}

func linesOf(r LineRange) []int {
	var out []int
	for i := r.From; i < r.To; i++ {
		out = append(out, i)
	}
	return out
}

// withoutCopies are the keys of a text without those of the sections that repeat
// what the other text has in the section s and is matched already: they are
// copies of it, and what else they have is one, too. From line rest that section
// has what may be in the sections now. They have mark in place of their keys.
func withoutCopies(keys []string, sections []section, others []string, s LineRange, rest int, matched func(i int) bool, mark string) []string {
	if len(sections) == 0 {
		return keys
	}
	const least = 0.6 // how alike a copy is that was changed
	var have []LineRange
	for _, p := range paragraphs(others, s.From, rest) {
		if matched(p.From) && matched(p.To-1) && slices.ContainsFunc(others[p.From:p.To], func(l string) bool { return !saysNothing(l) }) {
			have = append(have, p)
		}
	}
	above, below := newAlike(others, have), newAlike(others, paragraphs(others, rest, s.To))
	keys = slices.Clone(keys)
	for _, sec := range sections {
		if slices.ContainsFunc(paragraphs(keys, sec.From+1, sec.To), func(p LineRange) bool {
			text := keys[p.From:p.To]
			if below.has(text) {
				return false
			}
			l := above.most(text)
			return l >= least && l > below.most(text)
		}) {
			for i := sec.From; i < sec.To; i++ {
				keys[i] = mark
			}
		}
	}
	return keys
}

// alike finds the paragraphs of a text that are like another one. Once it has
// compared the words of many, it only finds those that are the same: a long
// text would take seconds.
type alike struct {
	same   map[string]int // the last of the paragraphs with these lines
	words  []map[string]int
	budget int // of comparisons
}

func newAlike(lines []string, all []LineRange) *alike {
	a := &alike{same: map[string]int{}, budget: 20_000}
	for i, p := range all {
		a.same[strings.Join(lines[p.From:p.To], "\n")] = i
		a.words = append(a.words, wordsOf(lines[p.From:p.To]))
	}
	return a
}

func (a *alike) has(text []string) bool {
	_, ok := a.same[strings.Join(text, "\n")]
	return ok
}

// most is how alike the text and the paragraph are that is most like it.
func (a *alike) most(text []string) float64 {
	if a.has(text) {
		return 1
	}
	most := 0.0
	if a.budget -= len(a.words); a.budget >= 0 {
		words := wordsOf(text)
		for _, of := range a.words {
			most = max(most, likeness(words, of))
		}
	}
	return most
}

// last is the last paragraph that is at least so much like the text, or -1.
func (a *alike) last(text []string, least float64) int {
	last, ok := a.same[strings.Join(text, "\n")]
	if !ok {
		last = -1
	}
	if a.budget -= len(a.words) - last - 1; a.budget >= 0 {
		words := wordsOf(text)
		for i := len(a.words) - 1; i > last; i-- {
			if likeness(words, a.words[i]) >= least {
				return i
			}
		}
	}
	return last
}

const sameLeast = 0.4 // how alike two paragraphs are, at least, of which one may be a version of the other

// pairSections pairs the sections of two texts, in their order: those with the
// same titles, and between them those with the same text. Of several that could
// be meant it takes the first: a copy stands below what it was made from.
func pairSections(a, b passage, x, y []section) [][2]int {
	pairs := [][2]int{{0, 0}}
	ids := map[string]int{}
	id := func(s string) int {
		if _, ok := ids[s]; !ok {
			ids[s] = len(ids)
		}
		return ids[s]
	}
	type info struct {
		title, path int
		words       map[string]int
	}
	read := func(p passage, all []section) (out []info, paths map[int]int) {
		paths = map[int]int{}
		for _, s := range all {
			n := info{title: id("t" + s.title), path: id("p" + s.path)}
			out = append(out, n)
			paths[n.path]++
		}
		return out, paths
	}
	inA, pathsA := read(a, x)
	inB, pathsB := read(b, y)
	budget := 100_000 // of comparisons
	alike := func(i, j int) float64 {
		if budget--; budget < 0 {
			return 0
		}
		if inA[i].words == nil {
			inA[i].words = wordsOf(a.keys[x[i].From+1 : x[i].To])
		}
		if inB[j].words == nil {
			inB[j].words = wordsOf(b.keys[y[j].From+1 : y[j].To])
		}
		return likeness(inA[i].words, inB[j].words)
	}
	steps := func(l float64) int { return int(math.Ceil(3 * l)) }
	pair := func(from, to [2]int, worth func(i, j int) int) [][2]int {
		n, k := to[0]-from[0], to[1]-from[1]
		if n <= 0 || k <= 0 || n*k > 4_000_000 {
			return nil
		}
		best := make([][]int32, n+1)
		for i := range best {
			best[i] = make([]int32, k+1)
		}
		worths := make([][]int32, n)
		for i := n - 1; i >= 0; i-- {
			worths[i] = make([]int32, k)
			for j := k - 1; j >= 0; j-- {
				best[i][j] = max(best[i+1][j], best[i][j+1])
				if w := int32(worth(from[0]+i, from[1]+j)); w > 0 {
					worths[i][j] = w
					best[i][j] = max(best[i][j], w+best[i+1][j+1])
				}
			}
		}
		var out [][2]int
		for i, j := 0, 0; i < n && j < k; {
			switch {
			case worths[i][j] > 0 && best[i][j] == worths[i][j]+best[i+1][j+1]:
				out = append(out, [2]int{from[0] + i, from[1] + j})
				i, j = i+1, j+1
			case best[i][j] == best[i][j+1]:
				j++
			default:
				i++
			}
		}
		return out
	}
	named := pair([2]int{1, 1}, [2]int{len(x), len(y)}, func(i, j int) int {
		p, q := inA[i], inB[j]
		switch {
		case p.path == q.path && pathsA[p.path] == 1 && pathsB[q.path] == 1:
			return 100
		case p.path == q.path:
			return 100 + steps(alike(i, j))
		case p.title == q.title && pathsB[p.path] == 0 && pathsA[q.path] == 0:
			if l := alike(i, j); l >= sameLeast {
				return 10 + steps(l)
			}
		}
		return 0
	})
	for _, next := range append(named, [2]int{len(x), len(y)}) {
		last := pairs[len(pairs)-1]
		pairs = append(pairs, pair([2]int{last[0] + 1, last[1] + 1}, next, func(i, j int) int {
			if l := alike(i, j); l >= sameLeast {
				return steps(l)
			}
			return 0
		})...)
		if next[0] < len(x) {
			pairs = append(pairs, next)
		}
	}
	return pairs
}
