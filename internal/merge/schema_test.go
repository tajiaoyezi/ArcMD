package merge

import (
	"slices"
	"strings"
	"testing"
)

// Two records of a database have most of their lines in common. The one that
// is deleted is not mixed with the one before it.
func TestRecordsAreNotMixed(t *testing.T) {
	record := func(id, owner, end string) string {
		return "    {\n      \"id\": \"" + id + "\",\n      \"props\": {\n        \"owner\": \"" + owner + "\",\n        \"status\": \"Todo\"\n      }\n    }" + end + "\n"
	}
	file := func(records ...string) string {
		return "# Tasks\n\n<!-- arcmd-db:schema\n{\n  \"version\": 1,\n  \"rows\": [\n" + strings.Join(records, "") + "  ]\n}\n-->\n"
	}
	split := func(text string) []string { return strings.Split(strings.TrimSuffix(text, "\n"), "\n") }
	for name, c := range map[string]struct{ base, local, remote, was, mine, theirs string }{
		"the last one": {
			file(record("a", "Ann", ","), record("b", "Ann", "")), file(record("a", "Ann", ","), record("b", "Bob", "")), file(record("a", "Ann", "")),
			"    },\n" + record("b", "Ann", ""), "    },\n" + record("b", "Bob", ""), "    }\n",
		},
		"one between": {
			file(record("a", "Ann", ","), record("b", "Ann", ","), record("c", "Ann", "")), file(record("a", "Ann", ","), record("c", "Ann", "")), file(record("a", "Ann", ","), record("b", "Bob", ","), record("c", "Ann", "")),
			record("b", "Ann", ","), "", record("b", "Bob", ","),
		},
	} {
		parts, _ := Places(c.base, c.local, c.remote, nil)
		if len(parts) != 3 || !parts[1].Conflict || len(parts[0].Merged)+len(parts[2].Merged) > 0 {
			t.Fatalf("%s: got %+v", name, parts)
		}
		for i, got := range [][]string{parts[1].Base, parts[1].Local, parts[1].Remote} {
			want := []string{c.was, c.mine, c.theirs}[i]
			if want == "" && len(got) == 0 {
				continue
			}
			if !slices.Equal(got, split(want)) {
				t.Errorf("%s: version %d has %q, want %q", name, i, got, split(want))
			}
		}
	}
}
