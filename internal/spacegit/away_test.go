package spacegit

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// A document that only another version has is not gone: what the user put on it
// has to be there when that version is open again.
func TestElsewhere(t *testing.T) {
	root := t.TempDir()
	must(t, Init(root))
	first := commitFile(t, root, "always.md", "a\n", "always")
	commitFile(t, root, "notes/new.md", "b\n", "new")
	ask := func(rels ...string) []string { return slices.Sorted(maps.Keys(Elsewhere(root, rels))) }
	if got := ask("notes/new.md", "always.md", "never.md"); len(got) != 0 {
		t.Fatalf("the open version has them all, or none does: %v", got)
	}

	branch, _, err := RewindToCommit(root, first)
	must(t, err)
	if _, err := os.Stat(filepath.Join(root, "notes")); !os.IsNotExist(err) {
		t.Fatal("the older version has no folder notes")
	}
	if got := ask("notes/new.md", "notes", "always.md", "never.md"); !slices.Equal(got, []string{"notes", "notes/new.md"}) {
		t.Fatalf("in the older version: %v", got)
	}
	// One the user deletes is gone, although main has it too.
	must(t, os.Remove(filepath.Join(root, "always.md")))
	if got := ask("always.md"); len(got) != 0 {
		t.Fatalf("a deleted file: %v", got)
	}
	must(t, os.WriteFile(filepath.Join(root, "always.md"), []byte("a\n"), 0o644))

	// Only the version somebody went back to has old.md, and no branch does.
	_, err = SwitchBranch(root, "main")
	must(t, err)
	old := commitFile(t, root, "old.md", "c\n", "old")
	must(t, os.Remove(filepath.Join(root, "old.md")))
	_, err = CommitAll(root, "without old.md", "", "", "")
	must(t, err)
	if got := ask("old.md"); len(got) != 0 {
		t.Fatalf("deleted and committed: %v", got)
	}
	must(t, DeleteBranch(root, branch))
	must(t, LogActivity(root, Activity{Kind: ActivityRewind, When: time.Now(), Branch: "checkpoint-2", Commit: old}))
	if got := ask("old.md"); !slices.Equal(got, []string{"old.md"}) {
		t.Fatalf("in a version somebody went back to: %v", got)
	}
	if got := Elsewhere(t.TempDir(), []string{"a.md"}); got != nil {
		t.Fatalf("without a repository: %v", got)
	}
}
