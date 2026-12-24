package spacegit

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// remotePair returns two clones of one empty bare repository on this disk,
// the first with a pushed commit that both have.
func remotePair(t *testing.T) (a, b string) {
	t.Helper()
	bare := t.TempDir()
	if _, err := git.PlainInitWithOptions(bare, &git.PlainInitOptions{
		InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")},
		Bare:        true,
	}); err != nil {
		t.Fatal(err)
	}
	a, b = t.TempDir(), t.TempDir()
	writeTestFile(t, a, "doc.md", "one\ntwo\nthree\nfour\nfive\n")
	must(t, Init(a))
	must(t, SetRemote(a, "origin", bare))
	push(t, a)
	if _, err := git.PlainClone(b, false, &git.CloneOptions{URL: bare}); err != nil {
		t.Fatal(err)
	}
	return a, b
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func push(t *testing.T, root string) {
	t.Helper()
	_, err := Push(context.Background(), root, RemoteConfig{Name: "origin"})
	must(t, err)
}

func pull(t *testing.T, root string) PullResult {
	t.Helper()
	res, err := Pull(context.Background(), root, RemoteConfig{Name: "origin"})
	must(t, err)
	return res
}

func commitFile(t *testing.T, root, rel, text, title string) string {
	t.Helper()
	writeTestFile(t, root, rel, text)
	c, err := CommitAll(root, title, "", "Alice", "a@e.com")
	must(t, err)
	return c.Hash
}

func timeline(t *testing.T, root string, limit int) Timeline {
	t.Helper()
	tl, err := BuildTimeline(root, limit)
	must(t, err)
	return tl
}

// unpushed returns the titles of the commits the remote does not have.
func unpushed(tl Timeline) []string {
	out := []string{}
	for _, n := range tl.Nodes {
		if n.Unpushed {
			out = append(out, n.Title)
		}
	}
	return out
}

func TestTimelineTellsWhatIsPushed(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	tl := timeline(t, a, 20)
	if !tl.Published || tl.Ahead != 0 || tl.Behind != 0 || len(unpushed(tl)) != 0 {
		t.Fatalf("everything is pushed, got %+v", tl)
	}

	commitFile(t, a, "a.md", "a1\n", "A1")
	commitFile(t, a, "a.md", "a1\na2\n", "A2")
	tl = timeline(t, a, 20)
	if got := fmt.Sprint(unpushed(tl)); got != "[A1 A2]" || tl.Ahead != 2 {
		t.Fatalf("want A1 and A2 ahead, got %s ahead=%d", got, tl.Ahead)
	}

	// The other side moves on: the histories split and are merged here.
	commitFile(t, b, "b.md", "b1\n", "B1")
	push(t, b)
	must(t, Fetch(context.Background(), a, RemoteConfig{Name: "origin"}))
	tl = timeline(t, a, 20)
	if tl.Ahead != 2 || tl.Behind != 1 {
		t.Fatalf("want 2 ahead and 1 behind after the fetch, got %d and %d", tl.Ahead, tl.Behind)
	}
	if res := pull(t, a); !res.AutoMerged {
		t.Fatalf("want an automatic merge, got %+v", res)
	}
	// The merge is new as well, B1 came from the remote: exactly three.
	tl = timeline(t, a, 20)
	if tl.Ahead != 3 || tl.Behind != 0 || len(unpushed(tl)) != 3 || tl.Total != 5 {
		t.Fatalf("want 3 ahead of 5 commits after the merge, got %+v", tl)
	}
	for _, n := range tl.Nodes {
		if !n.Reachable {
			t.Fatalf("a merged commit is part of the current version: %+v", n)
		}
	}
	push(t, a)
	if tl = timeline(t, a, 20); tl.Ahead != 0 || len(unpushed(tl)) != 0 {
		t.Fatalf("nothing is left to push, got %+v", tl)
	}
}

func TestTimelineOfABranchTheRemoteDoesNotHave(t *testing.T) {
	t.Parallel()
	a, _ := remotePair(t)
	must(t, CreateBranch(a, "idea"))
	tl := timeline(t, a, 20)
	if tl.Published || tl.Ahead != 0 {
		t.Fatalf("a new branch has nothing of its own yet, got %+v", tl)
	}
	commitFile(t, a, "a.md", "a1\n", "A1")
	if tl = timeline(t, a, 20); tl.Published || tl.Ahead != 1 {
		t.Fatalf("want one commit that is on no remote branch, got %+v", tl)
	}
	// Pushed under this name, main on the remote still lacks it.
	push(t, a)
	switchTo(t, a, "main")
	repo, err := openRepo(a)
	must(t, err)
	idea, err := repo.Reference(plumbing.NewBranchReferenceName("idea"), true)
	must(t, err)
	wt, err := repo.Worktree()
	must(t, err)
	must(t, wt.Reset(&git.ResetOptions{Commit: idea.Hash(), Mode: git.HardReset}))
	if tl = timeline(t, a, 20); !tl.Published || tl.Ahead != 1 || fmt.Sprint(unpushed(tl)) != "[A1]" {
		t.Fatalf("the remote's main lacks A1 although another branch there has it, got %+v", tl)
	}
}

func TestTimelineWithoutARemote(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeTestFile(t, dir, "doc.md", "v1\n")
	must(t, Init(dir))
	commitFile(t, dir, "doc.md", "v2\n", "Second")
	if tl := timeline(t, dir, 20); tl.Ahead != 0 || len(unpushed(tl)) != 0 || tl.Total != 2 {
		t.Fatalf("nothing waits for a push without a remote, got %+v", tl)
	}
}

func TestTimelineShowsWhatAnUnfinishedMergeBringsIn(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	commitFile(t, b, "doc.md", "one\nTHEIRS\nthree\nfour\nfive\n", "Theirs")
	push(t, b)
	commitFile(t, a, "doc.md", "one\nOURS\nthree\nfour\nfive\n", "Ours")
	if res := pull(t, a); len(res.Conflicts) != 1 {
		t.Fatalf("want a conflict, got %+v", res)
	}
	tl := timeline(t, a, 20)
	var incoming []string
	for _, n := range tl.Nodes {
		if n.Incoming {
			incoming = append(incoming, n.Title)
			if n.Reachable || n.Unpushed {
				t.Fatalf("an incoming commit is neither here yet nor waiting for a push: %+v", n)
			}
		}
	}
	if fmt.Sprint(incoming) != "[Theirs]" || len(tl.Sides) != 0 {
		t.Fatalf("want the remote's commit as incoming, got %v and sides %+v", incoming, tl.Sides)
	}
}

func TestTimelineLimitKeepsTheNewestCommits(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeTestFile(t, dir, "doc.md", "v0\n")
	must(t, Init(dir))
	for i := 1; i <= 6; i++ {
		commitFile(t, dir, "doc.md", fmt.Sprintf("v%d\n", i), fmt.Sprintf("C%d", i))
	}
	tl := timeline(t, dir, 3)
	if len(tl.Nodes) != 3 || tl.Total != 7 {
		t.Fatalf("want 3 of 7 commits, got %d of %d", len(tl.Nodes), tl.Total)
	}
	if !tl.Nodes[2].IsHead || tl.Nodes[2].Title != "C6" {
		t.Fatalf("the newest commit comes last, got %+v", tl.Nodes[2])
	}
}

// Going back far leaves many newer commits on another branch.
func TestTimelineAlwaysHasTheOpenVersion(t *testing.T) {
	t.Parallel()
	a, _ := remotePair(t)
	first := headOf(t, a)
	repo, err := git.PlainOpen(a)
	must(t, err)
	wt, err := repo.Worktree()
	must(t, err)
	for i := range 5 {
		writeTestFile(t, a, "doc.md", fmt.Sprint(i, "\n"))
		_, err := wt.Add("doc.md")
		must(t, err)
		// Commits made in the same second have no order.
		at := &object.Signature{Name: "Alice", Email: "a@e.com", When: time.Now().Add(time.Duration(i+1) * time.Minute)}
		_, err = wt.Commit(fmt.Sprint(i), &git.CommitOptions{Author: at})
		must(t, err)
	}
	_, _, err = RewindToCommit(a, first)
	must(t, err)
	tl := timeline(t, a, 3)
	if n := tl.Nodes[0]; n.Hash != first || !n.IsHead || len(tl.Nodes) != 6 {
		t.Fatalf("%d commits, the oldest is %q", len(tl.Nodes), n.Title)
	}
	switchTo(t, a, "main")
	if tl := timeline(t, a, 3); len(tl.Nodes) != 3 || !tl.Nodes[2].IsHead {
		t.Fatalf("%d commits of the newest three", len(tl.Nodes))
	}
}

func TestSideBranchesStartedFromEachOther(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeTestFile(t, dir, "doc.md", "v1\n")
	must(t, Init(dir))
	must(t, CreateBranch(dir, "first"))
	commitFile(t, dir, "doc.md", "f1\n", "F1")
	must(t, CreateBranch(dir, "second"))
	commitFile(t, dir, "doc.md", "s1\n", "S1")
	commitFile(t, dir, "doc.md", "s2\n", "S2")
	switchTo(t, dir, "main")
	tl := timeline(t, dir, 20)
	got := ""
	for _, side := range tl.Sides {
		got += side.Name + ":"
		for _, r := range side.Rows {
			got += tl.Nodes[r].Title + " "
		}
	}
	if got != "first:F1 second:S1 S2 " {
		t.Fatalf("each branch lists its own commits once, got %q", got)
	}
}

func TestBranchOnlyCommitsAndCommitsAfter(t *testing.T) {
	t.Parallel()
	a, _ := remotePair(t)
	base := timeline(t, a, 20).Nodes[0].Hash
	must(t, CreateBranch(a, "idea"))
	commitFile(t, a, "a.md", "a1\n", "A1")
	tip := commitFile(t, a, "a.md", "a1\na2\n", "A2")
	switchTo(t, a, "main")

	if n, err := BranchOnlyCommits(a, "idea"); err != nil || n != 2 {
		t.Fatalf("want 2 commits only idea has, got %d, %v", n, err)
	}
	if n, err := CommitsAfter(a, base, tip); err != nil || n != 2 {
		t.Fatalf("want 2 commits after the first, got %d, %v", n, err)
	}
	if n, err := CommitsAfter(a, tip, base); err != nil || n != 0 {
		t.Fatalf("an older version has nothing the newer one lacks, got %d, %v", n, err)
	}
	// main has everything main has: deleting it loses nothing while idea stays.
	switchTo(t, a, "idea")
	if n, err := BranchOnlyCommits(a, "main"); err != nil || n != 0 {
		t.Fatalf("idea still leads to main's commits, got %d, %v", n, err)
	}
	// The copy on the remote keeps the commits too.
	push(t, a)
	switchTo(t, a, "main")
	if n, err := BranchOnlyCommits(a, "idea"); err != nil || n != 0 {
		t.Fatalf("the remote keeps idea's commits, got %d, %v", n, err)
	}
	if _, err := BranchOnlyCommits(a, "missing"); err == nil {
		t.Fatal("want an error for a branch that does not exist")
	}
}

func TestPushedCommitsForgetARewrittenRemoteBranch(t *testing.T) {
	t.Parallel()
	a, _ := remotePair(t)
	commitFile(t, a, "a.md", "a1\n", "A1")
	push(t, a)
	if tl := timeline(t, a, 20); len(unpushed(tl)) != 0 {
		t.Fatalf("A1 is pushed, got %v", unpushed(tl))
	}
	// Someone resets the branch on the remote to the first commit.
	repo, err := openRepo(a)
	must(t, err)
	first := plumbing.NewHash(timeline(t, a, 20).Nodes[0].Hash)
	must(t, repo.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName("old"), first)))
	must(t, repo.Push(&git.PushOptions{RemoteName: "origin", Force: true, RefSpecs: []config.RefSpec{"+refs/heads/old:refs/heads/main"}}))
	must(t, repo.Storer.SetReference(plumbing.NewHashReference(plumbing.NewRemoteReferenceName("origin", "main"), first)))
	if tl := timeline(t, a, 20); fmt.Sprint(unpushed(tl)) != "[A1]" || tl.Ahead != 1 {
		t.Fatalf("the remote dropped A1, got %v ahead=%d", unpushed(tl), tl.Ahead)
	}
}

// Another Git program can fetch the rest of a shallow clone at any time.
func TestRestOfAShallowClone(t *testing.T) {
	t.Parallel()
	a, _ := remotePair(t)
	commitFile(t, a, "two.md", "two\n", "Two")
	commitFile(t, a, "three.md", "three\n", "Three")
	push(t, a)
	st, err := Status(a)
	must(t, err)
	b := t.TempDir()
	_, err = git.PlainClone(b, false, &git.CloneOptions{URL: st.RemoteURL, Depth: 1})
	must(t, err)
	if tl := timeline(t, b, 0); tl.Total != 1 {
		t.Fatalf("shallow: %+v", tl)
	}
	must(t, os.CopyFS(filepath.Join(b, ".git", "objects"), os.DirFS(filepath.Join(a, ".git", "objects"))))
	must(t, os.Remove(filepath.Join(b, ".git", "shallow")))
	tl := timeline(t, b, 0)
	if tl.Total != 3 || len(tl.Nodes) != 3 || len(unpushed(tl)) != 0 || !tl.Nodes[0].Reachable {
		t.Fatalf("whole: %+v", tl)
	}
	if n := tl.Nodes[2]; n.Title != "Three" || n.FileCount != 1 {
		t.Fatalf("the last commit changed three.md, the timeline says %+v", n.Files)
	}
}
