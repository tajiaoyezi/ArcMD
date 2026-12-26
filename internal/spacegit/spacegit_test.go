package spacegit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func writeTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestInitGitignoreAndCommit(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "README.md", "# Hello\nline 1\n")
	writeTestFile(t, dir, ".arcmd/history/snap.json", "{}")

	if IsRepo(dir) {
		t.Fatal("expected non-repo initially")
	}
	if err := Init(dir); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if !IsRepo(dir) {
		t.Fatal("expected repo after Init")
	}
	gi := readTestFile(t, dir, ".gitignore")
	if !strings.Contains(gi, ".arcmd/") || !strings.Contains(gi, ".DS_Store") {
		t.Fatalf("unexpected .gitignore: %q", gi)
	}

	snap, err := Status(dir)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !snap.HasHead || snap.Branch != "main" {
		t.Fatalf("unexpected head/branch: %+v", snap)
	}
	if len(snap.Changes) != 0 {
		t.Fatalf("expected clean tree after initial commit, got %+v", snap.Changes)
	}

	writeTestFile(t, dir, "README.md", "# Hello\nline 1\nline 2\nline 3\n")
	writeTestFile(t, dir, "notes/a.md", "new note\n")
	writeTestFile(t, dir, ".arcmd/cache.json", "ignored")

	snap, err = Status(dir)
	if err != nil {
		t.Fatalf("Status dirty: %v", err)
	}
	if len(snap.Changes) != 2 {
		t.Fatalf("expected 2 changes (excluding .arcmd), got %+v", snap.Changes)
	}
	if snap.TotalAdded < 3 {
		t.Fatalf("expected >=3 added lines, got %d", snap.TotalAdded)
	}

	c, err := CommitAll(dir, "Add notes", "Detailed note body", "Alice", "alice@example.com")
	if err != nil {
		t.Fatalf("CommitAll: %v", err)
	}
	if c.Title != "Add notes" || c.Body != "Detailed note body" || c.Author != "Alice" {
		t.Fatalf("unexpected commit: %+v", c)
	}
	if _, err := CommitAll(dir, "Empty", "", "Alice", "alice@example.com"); !errors.Is(err, ErrNothingToCommit) {
		t.Fatalf("expected ErrNothingToCommit, got %v", err)
	}
}

func TestRewindBranchesAndTimelineSides(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "doc.md", "v1\n")
	if err := Init(dir); err != nil {
		t.Fatal(err)
	}
	tl0, err := BuildTimeline(dir, 20)
	if err != nil || len(tl0.Nodes) != 1 {
		t.Fatalf("expected 1 node, got %+v err=%v", tl0, err)
	}
	c1 := tl0.Nodes[0].Hash

	writeTestFile(t, dir, "doc.md", "v2\n")
	if _, err := CommitAll(dir, "Second", "", "Alice", "a@e.com"); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "doc.md", "v3\n")
	if _, err := CommitAll(dir, "Third", "", "Alice", "a@e.com"); err != nil {
		t.Fatal(err)
	}

	// Dirty worktree blocks rewind.
	writeTestFile(t, dir, "doc.md", "dirty\n")
	if _, _, err := RewindToCommit(dir, c1); !errors.Is(err, ErrDirtyWorktree) {
		t.Fatalf("expected ErrDirtyWorktree, got %v", err)
	}
	writeTestFile(t, dir, "doc.md", "v3\n")

	branch, _, err := RewindToCommit(dir, c1)
	if err != nil {
		t.Fatalf("RewindToCommit: %v", err)
	}
	if branch != "checkpoint-2" {
		t.Fatalf("expected checkpoint-2, got %q", branch)
	}
	if got := readTestFile(t, dir, "doc.md"); got != "v1\n" {
		t.Fatalf("expected v1 after rewind, got %q", got)
	}

	writeTestFile(t, dir, "doc.md", "v1-alt\n")
	if _, err := CommitAll(dir, "Alt path", "", "Alice", "a@e.com"); err != nil {
		t.Fatal(err)
	}

	tl, err := BuildTimeline(dir, 20)
	if err != nil {
		t.Fatalf("BuildTimeline: %v", err)
	}
	if tl.BranchCount != 2 {
		t.Fatalf("expected 2 branches, got %d", tl.BranchCount)
	}
	var headFound bool
	for _, n := range tl.Nodes {
		if n.IsHead {
			headFound = true
			if !n.Reachable || n.Title != "Alt path" {
				t.Fatalf("HEAD should be the newest commit of the current version, got %+v", n)
			}
		}
	}
	if !headFound {
		t.Fatalf("no HEAD in %+v", tl.Nodes)
	}
	// The branch left behind keeps the two commits after the chosen one.
	if len(tl.Sides) != 1 || tl.Sides[0].Name != "main" || len(tl.Sides[0].Rows) != 2 {
		t.Fatalf("expected main to be left behind with 2 commits, got %+v", tl.Sides)
	}
	for i, want := range []string{"Second", "Third"} {
		n := tl.Nodes[tl.Sides[0].Rows[i]]
		if n.Title != want || n.Reachable {
			t.Fatalf("side row %d: want %s outside the current version, got %+v", i, want, n)
		}
	}
}

func TestRemotePushPullAutoMergeAndConflict(t *testing.T) {
	ctx := context.Background()
	bareDir := t.TempDir()
	if _, err := git.PlainInitWithOptions(bareDir, &git.PlainInitOptions{
		InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")},
		Bare:        true,
	}); err != nil {
		t.Fatal(err)
	}

	cloneA := t.TempDir()
	cloneB := t.TempDir()
	writeTestFile(t, cloneA, "shared.md", "line1\nline2\nline3\nline4\n")
	if err := Init(cloneA); err != nil {
		t.Fatal(err)
	}
	if err := SetRemote(cloneA, "origin", bareDir); err != nil {
		t.Fatal(err)
	}
	if _, err := Push(ctx, cloneA, RemoteConfig{Name: "origin"}); err != nil {
		t.Fatalf("Push A: %v", err)
	}

	// Clone B from bare repo.
	if _, err := git.PlainClone(cloneB, false, &git.CloneOptions{URL: bareDir}); err != nil {
		t.Fatalf("Clone B: %v", err)
	}

	// 1. Fast-forward pull.
	writeTestFile(t, cloneA, "shared.md", "line1\nline2\nline3\nline4\nfromA\n")
	if _, err := CommitAll(cloneA, "A adds line", "", "Alice", "a@e.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := Push(ctx, cloneA, RemoteConfig{Name: "origin"}); err != nil {
		t.Fatal(err)
	}
	resFF, err := Pull(ctx, cloneB, RemoteConfig{Name: "origin"})
	if err != nil || !resFF.FastForwarded {
		t.Fatalf("expected fast-forward pull, got res=%+v err=%v", resFF, err)
	}
	if !strings.Contains(readTestFile(t, cloneB, "shared.md"), "fromA") {
		t.Fatal("missing fromA after fast-forward")
	}

	// 2. Diverged non-conflicting auto 3-way merge.
	writeTestFile(t, cloneA, "shared.md", "line1-A\nline2\nline3\nline4\nfromA\n")
	if _, err := CommitAll(cloneA, "A edits top", "", "Alice", "a@e.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := Push(ctx, cloneA, RemoteConfig{Name: "origin"}); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, cloneB, "shared.md", "line1\nline2\nline3\nline4\nfromA\nbottom-B\n")
	if _, err := CommitAll(cloneB, "B edits bottom", "", "Bob", "b@e.com"); err != nil {
		t.Fatal(err)
	}
	resMerge, err := Pull(ctx, cloneB, RemoteConfig{Name: "origin"})
	if err != nil || !resMerge.AutoMerged {
		t.Fatalf("expected auto 3-way merge, got res=%+v err=%v", resMerge, err)
	}
	merged := readTestFile(t, cloneB, "shared.md")
	if !strings.Contains(merged, "line1-A") || !strings.Contains(merged, "bottom-B") {
		t.Fatalf("unexpected merged content: %q", merged)
	}

	// 3. Conflicting pull produces PendingMerge with snippets and resolves cleanly.
	if _, err := Push(ctx, cloneB, RemoteConfig{Name: "origin"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Pull(ctx, cloneA, RemoteConfig{Name: "origin"}); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, cloneA, "shared.md", "CONFLICT-A\nline2\nline3\nline4\nfromA\nbottom-B\n")
	if _, err := CommitAll(cloneA, "A conflict", "", "Alice", "a@e.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := Push(ctx, cloneA, RemoteConfig{Name: "origin"}); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, cloneB, "shared.md", "CONFLICT-B\nline2\nline3\nline4\nfromA\nbottom-B\n")
	if _, err := CommitAll(cloneB, "B conflict", "", "Bob", "b@e.com"); err != nil {
		t.Fatal(err)
	}
	resConflict, err := Pull(ctx, cloneB, RemoteConfig{Name: "origin"})
	if err != nil {
		t.Fatalf("Pull conflict: %v", err)
	}
	if len(resConflict.Conflicts) != 1 {
		t.Fatalf("expected 1 conflict, got %+v", resConflict)
	}
	if len(resConflict.Conflicts[0].Snippets) == 0 {
		t.Fatalf("expected conflict snippets, got %+v", resConflict.Conflicts[0])
	}
	if _, err := CommitAll(cloneB, "Should fail", "", "Bob", "b@e.com"); !errors.Is(err, ErrUnresolvedConflicts) {
		t.Fatalf("expected ErrUnresolvedConflicts, got %v", err)
	}

	// Resolve conflict and finalize two-parent merge commit.
	writeTestFile(t, cloneB, "shared.md", "CONFLICT-RESOLVED\nline2\nline3\nline4\nfromA\nbottom-B\n")
	rem, err := MarkConflictResolved(cloneB, "shared.md")
	if err != nil || len(rem) != 0 {
		t.Fatalf("MarkConflictResolved: rem=%v err=%v", rem, err)
	}
	mc, err := CommitAll(cloneB, "Merge resolved", "", "Bob", "b@e.com")
	if err != nil {
		t.Fatalf("CommitAll merge: %v", err)
	}
	if !mc.IsMerge || len(mc.Parents) != 2 {
		t.Fatalf("expected 2-parent merge commit, got %+v", mc)
	}
	if pm, _ := LoadPendingMerge(cloneB); pm != nil {
		t.Fatalf("expected PendingMerge cleared after merge commit")
	}
}

// Lines of JSON do not tell which block they are of. A pull takes the lines of
// both sides of an old document together only where each block is as the side
// has it that changed it.
func TestPullOfNativeDocuments(t *testing.T) {
	block := func(id, kind string, runs ...document.Run) *document.Block {
		return &document.Block{ID: id, Kind: kind, Runs: runs}
	}
	words := func(text string) document.Run { return document.Run{Text: text} }
	bold := func(text string) document.Run {
		return document.Run{Text: text, Style: document.Style{Bold: true}}
	}
	page := func(blocks ...*document.Block) string {
		doc := document.New()
		doc.Blocks = blocks
		text, err := doc.EncodeFile()
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	one, two, three := block("one", "paragraph", words("One.")), block("two", "paragraph", words("Two.")), block("three", "paragraph", words("Three."))
	task, code := block("task", "task", words("Task.")), block("code", "code", words("go build"))
	ticked := block("task", "task", words("Task."))
	ticked.Checked = true
	for name, c := range map[string]struct {
		base, local, remote string
		merged              string // nothing if the user has to say
	}{
		"words beside new paragraphs": {
			base: page(one, two), local: page(block("one", "paragraph", words("One."), bold("Mine.")), two),
			remote: page(block("above", "paragraph", words("Above.")), one, block("below", "paragraph", words("Below.")), two),
			merged: page(block("above", "paragraph", words("Above.")), block("one", "paragraph", words("One."), bold("Mine.")), block("below", "paragraph", words("Below.")), two),
		},
		"words beside a divider": {
			base:   page(task, code, block("last", "task", words("Last."))),
			local:  page(block("above", "paragraph", words("Above.")), task, block("rule", "rule", words("")), code, block("last", "task", words("Last."))),
			remote: page(block("task", "task", words("Task."), bold("Theirs.")), code, block("last", "task", words("Last."))),
			merged: page(block("above", "paragraph", words("Above.")), block("task", "task", words("Task."), bold("Theirs.")), block("rule", "rule", words("")), code, block("last", "task", words("Last."))),
		},
		"a block that both moved": {
			base: page(one, two, three, task, code), local: page(two, one, three, task, code), remote: page(two, three, task, one, code),
		},
		"blocks apart": {
			base: page(one, two, three), local: page(block("one", "paragraph", words("One, mine.")), two, three), remote: page(one, two, block("three", "paragraph", words("Three, theirs."))),
			merged: page(block("one", "paragraph", words("One, mine.")), two, block("three", "paragraph", words("Three, theirs."))),
		},
		"words of a task and its box": {
			base: page(one, task, three), local: page(one, block("task", "task", words("Task, mine.")), three), remote: page(one, ticked, three),
			merged: page(one, &document.Block{ID: "task", Kind: "task", Runs: []document.Run{words("Task, mine.")}, Checked: true}, three),
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, sides := range [][2]string{{c.local, c.remote}, {c.remote, c.local}} {
				root := t.TempDir()
				if err := Init(root); err != nil {
					t.Fatal(err)
				}
				repo, err := openRepo(root)
				if err != nil {
					t.Fatal(err)
				}
				var versions [3]object.TreeEntry
				for i, text := range [...]string{c.base, sides[0], sides[1]} {
					hash, err := writeBlob(repo, []byte(text))
					if err != nil {
						t.Fatal(err)
					}
					versions[i] = object.TreeEntry{Mode: filemode.Regular, Hash: hash}
				}
				to, conflict, err := mergeFile(repo, "a.arcmd", versions[0], versions[1], versions[2])
				if err != nil {
					t.Fatal(err)
				}
				if c.merged == "" {
					if conflict == nil || conflict.Binary || to != versions[1] || conflict.RemoteText != sides[1] {
						t.Errorf("the user is not asked: %+v", conflict)
					}
					continue
				}
				if got, _ := readBlob(repo, to.Hash); conflict != nil || string(got) != c.merged {
					t.Errorf("got %s, %+v", got, conflict)
				}
			}
		})
	}
}

// Lines that both sides changed in different places are not always a file when
// they are put together. A pull leaves those to the user.
func TestPullLeavesWhatLinesCannotMerge(t *testing.T) {
	const board = "a.excalidraw.svg"
	lines := func(text ...string) string { return strings.Join(text, "\n") + "\n" }
	native := func(blocks ...string) string {
		doc := document.New()
		doc.Blocks = nil
		for _, id := range blocks {
			b := document.NewBlock("paragraph", "Text of "+id)
			b.ID = id
			doc.Blocks = append(doc.Blocks, b)
		}
		text, err := doc.EncodeFile()
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	for name, c := range map[string]struct {
		rel, base, local, remote string // a side without text deleted the file
		whole                    bool
	}{
		"drawing": {rel: board, base: lines("<svg>", "a", "b", "c", "d", "</svg>"), local: lines("<svg>", "A", "b", "c", "d", "</svg>"),
			remote: lines("<svg>", "a", "b", "c", "D", "</svg>"), whole: true},
		"native document": {rel: "a.arcmd", base: native("moved", "b", "c", "d", "e", "f", "g"), local: native("b", "c", "moved", "d", "e", "f", "g"), remote: native("b", "c", "d", "e", "moved", "f", "g")},
		"document of a newer ArcMD": {rel: "a.arcmd", base: native("b", "c"), local: native("b", "c", "mine"),
			remote: regexp.MustCompile(`"version": \d+`).ReplaceAllString(native("theirs", "b", "c"), `"version": 999`), whole: true},
		"deleted here":  {rel: "a.md", base: lines("a", "b"), remote: lines("new", "a", "b")},
		"deleted there": {rel: "a.md", base: lines("a", "b"), local: lines("a", "b", "new")},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, remote := context.Background(), RemoteConfig{Name: "origin"}
			bare, mine, theirs := t.TempDir(), t.TempDir(), t.TempDir()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			_, err := git.PlainInit(bare, true)
			check(err)
			writeTestFile(t, mine, c.rel, c.base)
			check(Init(mine))
			check(SetRemote(mine, "origin", bare))
			_, err = Push(ctx, mine, remote)
			check(err)
			_, err = git.PlainClone(theirs, false, &git.CloneOptions{URL: bare, ReferenceName: plumbing.NewBranchReferenceName("main")})
			check(err)
			change := func(root, text string) {
				t.Helper()
				if text == "" {
					check(os.Remove(filepath.Join(root, c.rel)))
				} else {
					writeTestFile(t, root, c.rel, text)
				}
				_, err := CommitAll(root, "Change", "", "Ann", "ann@example.com")
				check(err)
			}
			change(theirs, c.remote)
			_, err = Push(ctx, theirs, remote)
			check(err)
			change(mine, c.local)
			got, err := Pull(ctx, mine, remote)
			check(err)
			if len(got.Conflicts) != 1 {
				t.Fatalf("expected the user to decide, got %+v", got)
			}
			cf := got.Conflicts[0]
			if cf.Path != c.rel || cf.Binary != c.whole || cf.LocalExists != (c.local != "") || cf.RemoteExists != (c.remote != "") {
				t.Fatalf("got %+v", cf)
			}
			if !c.whole && (cf.BaseText != c.base || cf.LocalText != c.local || cf.RemoteText != c.remote) {
				t.Fatalf("expected the texts of both sides, got %+v", cf)
			}
			if c.local != "" && readTestFile(t, mine, c.rel) != c.local {
				t.Fatal("the file here changed before the user decided")
			}
		})
	}
}

func TestAbortMergeRollbackAndBinaryConflict(t *testing.T) {
	ctx := context.Background()
	bareDir := t.TempDir()
	if _, err := git.PlainInitWithOptions(bareDir, &git.PlainInitOptions{
		InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")},
		Bare:        true,
	}); err != nil {
		t.Fatal(err)
	}

	cloneA := t.TempDir()
	cloneB := t.TempDir()
	binV1 := "\x89PNG\r\n\x1a\n\x00\x01V1"
	binA := "\x89PNG\r\n\x1a\n\x00\x02REMOTE"
	binB := "\x89PNG\r\n\x1a\n\x00\x03LOCAL"

	writeTestFile(t, cloneA, "note.md", "base\n")
	writeTestFile(t, cloneA, "logo.png", binV1)
	if err := Init(cloneA); err != nil {
		t.Fatal(err)
	}
	if err := SetRemote(cloneA, "origin", bareDir); err != nil {
		t.Fatal(err)
	}
	if _, err := Push(ctx, cloneA, RemoteConfig{Name: "origin"}); err != nil {
		t.Fatal(err)
	}
	if _, err := git.PlainClone(cloneB, false, &git.CloneOptions{URL: bareDir}); err != nil {
		t.Fatal(err)
	}

	// Remote modifies logo.png and adds a brand-new file remote-only.md.
	writeTestFile(t, cloneA, "logo.png", binA)
	writeTestFile(t, cloneA, "remote-only.md", "from remote\n")
	if _, err := CommitAll(cloneA, "Remote update", "", "Alice", "a@e.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := Push(ctx, cloneA, RemoteConfig{Name: "origin"}); err != nil {
		t.Fatal(err)
	}

	// Local modifies logo.png differently.
	writeTestFile(t, cloneB, "logo.png", binB)
	if _, err := CommitAll(cloneB, "Local binary update", "", "Bob", "b@e.com"); err != nil {
		t.Fatal(err)
	}

	res, err := Pull(ctx, cloneB, RemoteConfig{Name: "origin"})
	if err != nil {
		t.Fatalf("Pull: %v", err)
	}
	if len(res.Conflicts) != 1 || !res.Conflicts[0].Binary {
		t.Fatalf("expected 1 binary conflict, got %+v", res.Conflicts)
	}
	// AbortMerge must delete remote-only.md and restore cloneB cleanly.
	if err := AbortMerge(cloneB, nil); err != nil {
		t.Fatalf("AbortMerge: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cloneB, "remote-only.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected remote-only.md cleaned up on AbortMerge, stat err=%v", err)
	}
	if got := readTestFile(t, cloneB, "logo.png"); got != binB {
		t.Fatalf("expected local binary preserved after AbortMerge, got %q", got)
	}

	// Pull again and resolve binary conflict by choosing remote version.
	res2, err := Pull(ctx, cloneB, RemoteConfig{Name: "origin"})
	if err != nil || len(res2.Conflicts) != 1 {
		t.Fatalf("second Pull: res=%+v err=%v", res2, err)
	}
	rem, err := ResolveBinaryConflict(cloneB, "logo.png", true, nil)
	if err != nil || len(rem) != 0 {
		t.Fatalf("ResolveBinaryConflict: rem=%v err=%v", rem, err)
	}
	if got := readTestFile(t, cloneB, "logo.png"); got != binA {
		t.Fatalf("expected exact remote binary bytes written, got %q", got)
	}
	if _, err := CommitAll(cloneB, "Merge binary", "", "Bob", "b@e.com"); err != nil {
		t.Fatalf("CommitAll after binary resolve: %v", err)
	}
}

func TestDiscardBranchOpsAndPathSecurity(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.md", "original\n")
	if err := Init(dir); err != nil {
		t.Fatal(err)
	}

	// Path traversal blocked.
	if _, err := DiscardFile(dir, "../escape.md", nil); err == nil {
		t.Fatal("expected path traversal blocked in DiscardFile")
	}

	// Modify tracked file and add untracked file, then discard both.
	writeTestFile(t, dir, "a.md", "modified\n")
	writeTestFile(t, dir, "scratch.md", "temp\n")
	if _, err := DiscardFile(dir, "a.md", []byte("modified\n")); err != nil {
		t.Fatalf("DiscardFile tracked: %v", err)
	}
	if got := readTestFile(t, dir, "a.md"); got != "original\n" {
		t.Fatalf("expected original content restored, got %q", got)
	}
	if _, err := DiscardFile(dir, "scratch.md", []byte("temp\n")); err != nil {
		t.Fatalf("DiscardFile untracked: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "scratch.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected untracked file removed, err=%v", err)
	}

	// Create and delete branch.
	if err := CreateBranch(dir, "feature/test"); err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	if err := DeleteBranch(dir, "feature/test"); err == nil {
		t.Fatal("expected deleting active branch to fail")
	}
	if _, err := SwitchBranch(dir, "main"); err != nil {
		t.Fatalf("SwitchBranch main: %v", err)
	}
	if err := DeleteBranch(dir, "feature/test"); err != nil {
		t.Fatalf("DeleteBranch inactive: %v", err)
	}

	if got := ExpandHomePath("~/ssh_key"); strings.HasPrefix(got, "~/") {
		t.Fatalf("expected ~ expanded, got %q", got)
	}
}
