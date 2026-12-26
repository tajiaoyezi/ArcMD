package merge

import "testing"

func TestFootnotesOfBothVersions(t *testing.T) {
	const base = "One.\n\nTwo.\n\nThree.\n"
	for _, c := range []struct{ name, base, local, remote, want string }{
		{"another one", base, "One[^1].\n\nTwo.\n\n[^1]: Mine\n", "One.\n\nTwo[^1] and `[^1]`.\n\n```\n[^1]: code\n```\n\n[^1]: Theirs\n    goes on [^1]\n",
			"One.\n\nTwo[^1-2] and `[^1]`.\n\n```\n[^1]: code\n```\n\n[^1-2]: Theirs\n    goes on [^1-2]\n"},
		{"a label that is taken", base, "One[^1].\n\n[^1]: Mine\n\n[^1-2]: Mine\n", "One.\n\nTwo[^1].\n\n[^1]: Theirs\n", "One.\n\nTwo[^1-3].\n\n[^1-3]: Theirs\n"},
		{"the same one", base, "One[^1].\n\n[^1]: Both\n", "One[^1].\n\nTwo.\n\n[^1]: Both\n", "One[^1].\n\nTwo.\n\n[^1]: Both\n"},
		{"one that was there", "One[^1].\n\n[^1]: Was\n", "One[^1].\n\n[^1]: Mine\n", "One[^1].\n\n[^1]: Theirs\n", "One[^1].\n\n[^1]: Theirs\n"},
		{"only theirs", base, "One.\n", "One[^1].\n\n[^1]: Theirs\n", "One[^1].\n\n[^1]: Theirs\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := JoinLines(ownFootnotes(SplitLines(c.base), SplitLines(c.local), SplitLines(c.remote)), true)
			if got != c.want {
				t.Fatalf("got\n%s\nwant\n%s", got, c.want)
			}
		})
	}
	s := NewSession("One.\n\nTwo.\n\nThree.\n", "One[^1].\n\n[^1]: Mine\n\nTwo.\n\nThree.\n", "One.\n\nTwo.\n\nThree[^1].\n\n[^1]: Theirs\n")
	s.ApplyNonConflicting()
	if got, want := s.ResultText(), "One[^1].\n\n[^1]: Mine\n\nTwo.\n\nThree[^1-2].\n\n[^1-2]: Theirs\n"; s.UnresolvedConflicts() != 0 || got != want {
		t.Fatalf("merged to\n%s", got)
	}
}
