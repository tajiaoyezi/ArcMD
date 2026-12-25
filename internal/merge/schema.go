package merge

import (
	"slices"
	"strings"
)

// keySchema tells the lines of a database's schema apart by the column, the
// view or the record they are about, which begins with its id, as what a view
// is grouped by begins with the id of that column. Most of these lines are the
// same for all of them, and a change to one of two records must not be taken
// for one to the other.
func keySchema(lines, keys []string) {
	from := slices.Index(lines, "<!-- arcmd-db:schema") + 1
	if from == 0 {
		return
	}
	var in []string // what holds the line, each with all that holds it
	for i := from; i < len(lines) && lines[i] != "-->"; i++ {
		text := strings.TrimSpace(lines[i])
		if begins := strings.HasSuffix(text, "{") || strings.HasSuffix(text, "["); begins {
			if strings.HasSuffix(text, "{") && i+1 < len(lines) {
				if next := strings.TrimSpace(lines[i+1]); strings.HasPrefix(next, `"id":`) || strings.HasPrefix(next, `"propertyID":`) {
					text += next
				}
			}
			if len(in) > 0 {
				text = in[len(in)-1] + "\x00" + text
			}
			in = append(in, text)
		}
		if len(in) == 0 {
			continue
		}
		keys[i] += "\x00" + in[len(in)-1]
		if ends := strings.HasPrefix(text, "}") || strings.HasPrefix(text, "]"); ends {
			in = in[:len(in)-1]
		}
	}
}
