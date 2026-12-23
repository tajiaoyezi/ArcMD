package spacegit

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestRemoteMoved(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	moved := func() bool {
		t.Helper()
		m, err := RemoteMoved(context.Background(), b, RemoteConfig{Name: "origin"})
		must(t, err)
		return m
	}
	if moved() {
		t.Fatal("nothing was pushed yet")
	}
	commitFile(t, a, "doc.md", "one\nTWO\n", "Change two")
	push(t, a)
	if !moved() {
		t.Fatal("the remote has a new commit")
	}
	must(t, Fetch(context.Background(), b, RemoteConfig{Name: "origin"}))
	if moved() {
		t.Fatal("the new commit was fetched")
	}
	if tl := timeline(t, b, 0); tl.Behind != 1 {
		t.Fatalf("behind by %d, want 1", tl.Behind)
	}
	must(t, CreateBranch(b, "draft"))
	if moved() {
		t.Fatal("the remote does not have this branch")
	}
}

// What a merge itself wrote can be thrown away with it, what was done since
// cannot.
func TestEditedDuringMerge(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	writeTestFile(t, a, "other.md", "other\n")
	commitFile(t, a, "gone.md", "gone\n", "Add two")
	push(t, a)
	pull(t, b)
	writeTestFile(t, a, "new.md", "new\n")
	writeTestFile(t, a, "other.md", "remote\n")
	commitFile(t, a, "doc.md", "one\nremote\nthree\nfour\nfive\n", "Remote")
	push(t, a)
	commitFile(t, b, "doc.md", "one\nlocal\nthree\nfour\nfive\n", "Local")
	if res := pull(t, b); len(res.Conflicts) != 1 {
		t.Fatalf("conflicts: %+v", res.Conflicts)
	}
	edited := func() []string {
		t.Helper()
		got, err := EditedDuringMerge(b)
		must(t, err)
		slices.Sort(got)
		return got
	}
	if got := edited(); len(got) != 0 {
		t.Fatalf("the merge alone counts as edited: %v", got)
	}
	if MergeSince(b).IsZero() {
		t.Fatal("a merge waits")
	}

	writeTestFile(t, b, "other.md", "remote, then me\n")
	writeTestFile(t, b, "gone.md", "me too\n")
	writeTestFile(t, b, "mine.md", "stays when the merge is aborted\n")
	writeTestFile(t, b, "doc.md", "one\nboth\nthree\nfour\nfive\n")
	left, err := MarkConflictResolved(b, "doc.md")
	must(t, err)
	if len(left) != 0 {
		t.Fatalf("left: %+v", left)
	}
	if want := []string{"doc.md", "gone.md", "other.md"}; !slices.Equal(edited(), want) {
		t.Fatalf("edited: %v, want %v", edited(), want)
	}
	pm, err := LoadPendingMerge(b)
	must(t, err)
	if !slices.Equal(pm.Resolved, []string{"doc.md"}) {
		t.Fatalf("resolved: %v", pm.Resolved)
	}

	must(t, AbortMerge(b))
	if data, err := os.ReadFile(filepath.Join(b, "mine.md")); err != nil || string(data) != "stays when the merge is aborted\n" {
		t.Fatalf("a new document went with the merge: %q %v", data, err)
	}
	if got, err := EditedDuringMerge(b); err != nil || got != nil || !MergeSince(b).IsZero() {
		t.Fatalf("no merge waits any more: %v %v", got, err)
	}
}
