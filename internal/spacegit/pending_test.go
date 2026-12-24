package spacegit

import (
	"context"
	"maps"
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
func TestAbortedMergeKeepsWhatWasEdited(t *testing.T) {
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
	var kept []string
	keep := func(rel string) error {
		kept = append(kept, rel+": "+readTestFile(t, b, rel))
		return nil
	}
	before := readAll(t, b)
	if res := pull(t, b); len(res.Conflicts) != 1 {
		t.Fatalf("conflicts: %+v", res.Conflicts)
	}
	if MergeSince(b).IsZero() {
		t.Fatal("a merge waits")
	}
	must(t, AbortMerge(b, keep))
	if got := readAll(t, b); len(kept) != 0 || !maps.Equal(got, before) {
		t.Fatalf("the merge alone counts as edited: %v, files %v", kept, got)
	}

	pull(t, b)
	writeTestFile(t, b, "other.md", "remote, then me\n")
	writeTestFile(t, b, "gone.md", "me too\n")
	writeTestFile(t, b, "mine.md", "stays when the merge is aborted\n")
	writeTestFile(t, b, "doc.md", "one\nboth\nthree\nfour\nfive\n")
	left, err := MarkConflictResolved(b, "doc.md")
	must(t, err)
	if len(left) != 0 {
		t.Fatalf("left: %+v", left)
	}
	pm, err := LoadPendingMerge(b)
	must(t, err)
	if !slices.Equal(pm.Resolved, []string{"doc.md"}) {
		t.Fatalf("resolved: %v", pm.Resolved)
	}

	must(t, AbortMerge(b, keep))
	slices.Sort(kept)
	if want := []string{"doc.md: one\nboth\nthree\nfour\nfive\n", "gone.md: me too\n", "other.md: remote, then me\n"}; !slices.Equal(kept, want) {
		t.Fatalf("kept: %q, want %q", kept, want)
	}
	before["mine.md"] = "stays when the merge is aborted\n"
	if got := readAll(t, b); !maps.Equal(got, before) {
		t.Fatalf("files are %v, want %v", got, before)
	}
	if !MergeSince(b).IsZero() {
		t.Fatal("no merge waits any more")
	}
}
