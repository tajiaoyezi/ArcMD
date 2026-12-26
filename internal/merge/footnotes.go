package merge

import (
	"regexp"
	"strconv"
	"strings"
)

// footnote begins the lines that say what a footnote says.
var footnote = regexp.MustCompile(`^ {0,3}\[\^([^\[\]\s]+)\]:`)

// ownFootnotes returns the lines of remote. Where both versions added a
// footnote and gave it the same label, as the first one of a page has, the one
// of remote gets another: with both in the document, all references would lead
// to one of them.
func ownFootnotes(base, local, remote []string) []string {
	was, mine, theirs := footnotesOf(base), footnotesOf(local), footnotesOf(remote)
	renamed := map[string]string{}
	for label, text := range theirs {
		if other, both := mine[label]; !both || other == text || was[label] != "" {
			continue
		}
		for n := 2; ; n++ {
			next := label + "-" + strconv.Itoa(n)
			if was[next]+mine[next]+theirs[next] == "" {
				renamed[label] = next
				break
			}
		}
	}
	if len(renamed) == 0 {
		return remote
	}
	out := cloneLines(remote)
	outsideCode(remote, func(i int) { out[i] = renameFootnotes(remote[i], renamed) })
	return out
}

// footnotesOf are the footnotes of a document by label.
func footnotesOf(lines []string) map[string]string {
	out, open := map[string]string{}, ""
	outsideCode(lines, func(i int) {
		if m := footnote.FindStringSubmatch(lines[i]); m != nil {
			if open = m[1]; out[open] != "" {
				open = "" // only the first one counts
			}
		} else if !strings.HasPrefix(lines[i], "    ") {
			open = ""
		}
		if open != "" {
			out[open] += strings.TrimSpace(lines[i]) + "\n"
		}
	})
	return out
}

// outsideCode calls fn for the lines that are not in a block of code.
func outsideCode(lines []string, fn func(i int)) {
	fence := ""
	for i, line := range lines {
		if fence != "" {
			if endsFence(line, fence) {
				fence = ""
			}
			continue
		}
		if fence = beginsFence(strings.TrimLeft(line, " >")); fence == "" {
			fn(i)
		}
	}
}

// renameFootnotes gives the footnotes in line their new labels. What is written
// as code stays.
func renameFootnotes(line string, renamed map[string]string) string {
	var out strings.Builder
	for line != "" {
		at := strings.IndexAny(line, "`[")
		if at < 0 {
			break
		}
		out.WriteString(line[:at])
		line = line[at:]
		n := 1
		if line[0] == '`' {
			n = len(line) - len(strings.TrimLeft(line, "`"))
			if end := strings.Index(line[n:], line[:n]); end >= 0 {
				n += end + n
			}
		} else if rest, ok := strings.CutPrefix(line, "[^"); ok {
			if label, _, ok := strings.Cut(rest, "]"); ok && renamed[label] != "" {
				out.WriteString("[^" + renamed[label] + "]")
				line = rest[len(label)+1:]
				continue
			}
		}
		out.WriteString(line[:n])
		line = line[n:]
	}
	return out.String() + line
}
