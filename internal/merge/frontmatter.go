package merge

import (
	"slices"
	"strings"
)

// Property is one entry of the YAML at the top of a document: its name and the
// lines it takes. What stands before the first name has none.
type Property struct {
	Name  string
	Lines []string
}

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

// Properties are the entries of YAML. It reports false when two of them have
// the same name.
func Properties(yaml []string) ([]Property, bool) {
	var out []Property
	for _, line := range yaml {
		name, _, named := strings.Cut(line, ":")
		named = named && name != "" && !strings.ContainsAny(name[:1], " \t#-")
		switch {
		case named:
			if slices.ContainsFunc(out, func(p Property) bool { return p.Name == name }) {
				return nil, false
			}
			out = append(out, Property{name, []string{line}})
		case len(out) == 0:
			out = append(out, Property{"", []string{line}})
		default:
			out[len(out)-1].Lines = append(out[len(out)-1].Lines, line)
		}
	}
	return out, true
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
	var rest [3][]Property
	for i, lines := range [3][]string{base, left, right} {
		if len(lines) == 0 || FrontMatter(lines) != len(lines) {
			return whole
		}
		props, ok := Properties(lines[1 : len(lines)-1])
		if !ok {
			return whole
		}
		rest[i] = props
	}
	chunks := []Chunk{newChunk(base[:1], left[:1], right[:1])}
	for len(rest[0])+len(rest[1])+len(rest[2]) > 0 {
		// The next one is the first of a version that no version has later on.
		at := slices.IndexFunc(rest[:], func(props []Property) bool {
			return len(props) > 0 && !slices.ContainsFunc(rest[:], func(other []Property) bool { return indexOf(other, props[0].Name) > 0 })
		})
		if at < 0 {
			return whole // they stand in different orders
		}
		name := rest[at][0].Name
		var lines [3][]string
		for i := range rest {
			if indexOf(rest[i], name) == 0 {
				lines[i], rest[i] = rest[i][0].Lines, rest[i][1:]
			}
		}
		chunks = append(chunks, newChunk(lines[0], lines[1], lines[2]))
	}
	return append(chunks, newChunk(base[len(base)-1:], left[len(left)-1:], right[len(right)-1:]))
}

func indexOf(props []Property, name string) int {
	return slices.IndexFunc(props, func(p Property) bool { return p.Name == name })
}
