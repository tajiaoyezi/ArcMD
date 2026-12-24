package merge

import (
	"slices"
	"strings"
)

// Property is one entry of the YAML at the top of a document: its name and the
// lines it takes. A comment has an entry of its own, named by its text: it may
// be about what stands above it or about what stands below. What stands before
// the first name has none.
type Property struct {
	Name    string
	Lines   []string
	Comment bool
}

func (p Property) is(q Property) bool { return p.Name == q.Name && p.Comment == q.Comment }

// FrontMatter is how many lines the YAML at the top of lines takes, with the
// two lines around it, or 0 when there is none.
func FrontMatter(lines []string) int {
	if len(lines) == 0 || lines[0] != "---" {
		return 0
	}
	end := slices.IndexFunc(lines[1:], func(line string) bool {
		line = strings.TrimSpace(line)
		return line == "---" || line == "..."
	})
	if end < 0 {
		return 0
	}
	return end + 2
}

// blankAfter is how many blank lines follow the YAML that takes n lines.
func blankAfter(lines []string, n int) int {
	at := n
	for n > 0 && at < len(lines) && lines[at] == "" {
		at++
	}
	return at - n
}

// Properties are the entries of YAML. It reports false when two of them have
// the same name.
func Properties(yaml []string) ([]Property, bool) {
	var out []Property
	add := func(lines ...string) {
		if len(out) == 0 {
			out = append(out, Property{})
		}
		out[len(out)-1].Lines = append(out[len(out)-1].Lines, lines...)
	}
	var open []string // comments and blank lines, which may still stand inside a value
	same := map[string]int{}
	closed := func() {
		for _, line := range open {
			if line != "" && line[0] == '#' {
				same[line]++
				out = append(out, Property{Name: line + strings.Repeat("\x00", same[line]-1), Comment: true})
			}
			add(line)
		}
		open = nil
	}
	for _, line := range yaml {
		switch p := (Property{Name: propertyName(line)}); {
		case p.Name != "":
			closed()
			if indexOf(out, p) >= 0 {
				return nil, false
			}
			out = append(out, p)
			add(line)
		case strings.TrimSpace(line) == "" || line[0] == '#':
			open = append(open, line)
		default:
			add(append(open, line)...)
			open = nil
		}
	}
	closed()
	return out, true
}

// propertyName is the name of the property that begins in line, "" when it is
// not the first line of one.
func propertyName(line string) string {
	name, value, ok := strings.Cut(line, ":")
	if !ok || strings.ContainsAny(line[:1], " \t#-") || value != "" && value[0] != ' ' && value[0] != '\t' {
		return ""
	}
	return strings.Trim(strings.TrimSpace(name), `"'`)
}

// sameProperties is YAML with the entries that a and b have alike.
func sameProperties(a, b []string) []string {
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	mine, ok := Properties(a[1 : len(a)-1])
	theirs, also := Properties(b[1 : len(b)-1])
	if !ok || !also {
		return nil
	}
	out := a[:1:1]
	for _, p := range mine {
		if i := indexOf(theirs, p); i >= 0 && slices.Equal(p.Lines, theirs[i].Lines) {
			out = append(out, p.Lines...)
		}
	}
	return append(out, a[len(a)-1])
}

// alignProperties aligns the YAML at the top of three versions. Every property
// is a region of its own: two that were changed do not meet for standing next
// to each other, and no side gets half of one. Where that cannot be, the YAML
// is a single region.
func alignProperties(base, left, right []string) []Chunk {
	if len(base)+len(left)+len(right) == 0 {
		return nil
	}
	whole := []Chunk{newChunk(base, left, right)}
	var first, last []string
	if len(base) > 0 {
		first, last = base[:1], base[len(base)-1:]
	}
	var rest [3][]Property
	for i, lines := range [3][]string{base, left, right} {
		if i == 0 && len(lines) == 0 {
			continue // both sides gave the document its first properties
		}
		if len(lines) == 0 || FrontMatter(lines) != len(lines) {
			return whole
		}
		props, ok := Properties(lines[1 : len(lines)-1])
		if !ok {
			return whole
		}
		rest[i] = props
	}
	chunks := []Chunk{newChunk(first, left[:1], right[:1])}
	for len(rest[0])+len(rest[1])+len(rest[2]) > 0 {
		// The next one is the first of a version that no version has later on.
		at := slices.IndexFunc(rest[:], func(props []Property) bool {
			return len(props) > 0 && !slices.ContainsFunc(rest[:], func(other []Property) bool { return indexOf(other, props[0]) > 0 })
		})
		if at < 0 {
			return whole // they stand in different orders
		}
		next := rest[at][0]
		var lines [3][]string
		for i := range rest {
			if indexOf(rest[i], next) == 0 {
				lines[i], rest[i] = rest[i][0].Lines, rest[i][1:]
			}
		}
		chunks = append(chunks, newChunk(lines[0], lines[1], lines[2]))
	}
	return append(chunks, newChunk(last, left[len(left)-1:], right[len(right)-1:]))
}

func indexOf(props []Property, p Property) int { return slices.IndexFunc(props, p.is) }
