package spacegit

import (
	"os"
	"path/filepath"
	"testing"
)

// The history and the templates of a space live in .arcmd, which Git
// ignores. No change of version may touch them, nor anything else ignored.
func TestIgnoredFilesStay(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	ignored := []string{".arcmd/history/doc.md/1.md", ".arcmd/templates/Daily.md", "private/key.txt"}
	check := func(root, after string) {
		t.Helper()
		for _, rel := range ignored {
			if data, err := os.ReadFile(filepath.Join(root, rel)); err != nil || string(data) != "keep\n" {
				t.Fatalf("after %s: %s is %q, %v", after, rel, data, err)
			}
		}
	}
	first := commitFile(t, a, ".gitignore", ".arcmd/\nprivate/\n", "Ignore")
	push(t, a)
	pull(t, b)
	for _, root := range []string{a, b} {
		for _, rel := range ignored {
			writeTestFile(t, root, rel, "keep\n")
		}
	}
	commitFile(t, a, "doc.md", "one\ntwo\nthree\nfour\nfive\nsix\n", "Six")
	push(t, a)
	if res := pull(t, b); !res.FastForwarded {
		t.Fatalf("pull: %+v", res)
	}
	check(b, "a fast-forward")

	_, _, err := RewindToCommit(a, first)
	must(t, err)
	check(a, "going back")
	switchTo(t, a, "main")
	check(a, "switching")

	commitFile(t, a, "doc.md", "one\nremote\nthree\nfour\nfive\nsix\n", "Remote")
	push(t, a)
	commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\nsix\n", "Local")
	if res := pull(t, b); len(res.Conflicts) != 1 {
		t.Fatalf("pull: %+v", res)
	}
	check(b, "a pull with conflicts")
	must(t, AbortMerge(b, nil))
	check(b, "aborting a merge")
}

// A document deleted here and taken back from the remote is part of the merge,
// not of what was there before.
func TestAbortedMergeTakesBackAWholeFileChoice(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	commitFile(t, a, "gone.md", "one\n", "Gone")
	push(t, a)
	pull(t, b)
	writeTestFile(t, a, "gone.md", "changed there\n")
	commitFile(t, a, "doc.md", "there\n", "There")
	push(t, a)
	must(t, os.Remove(filepath.Join(b, "gone.md")))
	commitFile(t, b, "doc.md", "here\n", "Here")
	if res := pull(t, b); len(res.Conflicts) != 2 {
		t.Fatalf("pull: %+v", res)
	}
	keep := func(rel string) error {
		t.Errorf("a copy of %s, which the remote has", rel)
		return nil
	}
	_, err := ResolveBinaryConflict(b, "gone.md", true, keep)
	must(t, err)
	if got := readTestFile(t, b, "gone.md"); got != "changed there\n" {
		t.Fatalf("gone.md is %q", got)
	}
	must(t, AbortMerge(b, keep))
	if st, err := Status(b); err != nil || len(st.Changes) != 0 {
		t.Fatalf("status: %+v, %v", st.Changes, err)
	}
	if _, err := os.Stat(filepath.Join(b, "gone.md")); err == nil {
		t.Fatal("gone.md stays")
	}
}
