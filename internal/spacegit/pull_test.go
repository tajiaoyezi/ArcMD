package spacegit

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	"github.com/go-git/go-git/v5/plumbing/transport/file"
)

// detach opens a version without a branch, as `git checkout <commit>` does.
func detach(t *testing.T, root, hash string) {
	t.Helper()
	repo, err := openRepo(root)
	must(t, err)
	must(t, repo.Storer.SetReference(plumbing.NewHashReference(plumbing.HEAD, plumbing.NewHash(hash))))
}

// Nothing but HEAD leads to a commit made without a branch.
func TestLeavingCommitsWithoutABranch(t *testing.T) {
	t.Parallel()
	a, _ := remotePair(t)
	first := headOf(t, a)
	second := commitFile(t, a, "doc.md", "two\n", "Two")
	for i, back := range []bool{false, true} {
		content := strings.Repeat("a day of work\n", i+1)
		leave := func() string {
			t.Helper()
			var kept string
			var err error
			if back {
				_, kept, err = RewindToCommit(a, first)
			} else {
				kept, err = SwitchBranch(a, "main")
			}
			must(t, err)
			return kept
		}
		detach(t, a, second)
		if kept := leave(); kept != "" {
			t.Fatalf("back %v: main has it, and still %s is new", back, kept)
		}
		switchTo(t, a, "main")
		detach(t, a, second)
		work := commitFile(t, a, "work.md", content, "Work")
		if _, err := Push(t.Context(), a, RemoteConfig{}); !errors.Is(err, ErrDetached) {
			t.Fatalf("push: %v", err)
		}
		if _, err := Pull(t.Context(), a, RemoteConfig{}); !errors.Is(err, ErrDetached) {
			t.Fatalf("pull: %v", err)
		}
		kept := leave()
		if kept == "" {
			t.Fatalf("back %v: the work is lost", back)
		}
		switchTo(t, a, kept)
		if headOf(t, a) != work || readTestFile(t, a, "work.md") != content {
			t.Fatalf("back %v: %s is at %s, want %s", back, kept, headOf(t, a), work)
		}
		switchTo(t, a, "main")
	}
}

func TestPullIntoAnEmptySpace(t *testing.T) {
	t.Parallel()
	a, _ := remotePair(t)
	st, err := Status(a)
	must(t, err)
	begin := func(branch string) string {
		root := t.TempDir()
		_, err := git.PlainInitWithOptions(root, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName(branch)}})
		must(t, err)
		must(t, SetRemote(root, "origin", st.RemoteURL))
		return root
	}
	for _, branch := range []string{"main", "trunk"} {
		root := begin(branch)
		if st, err := Status(root); err != nil || st.HasHead || st.Branch != branch {
			t.Fatalf("%s: status: %+v, %v", branch, st, err)
		}
		// A document that would be replaced stops it.
		writeTestFile(t, root, "doc.md", "mine\n")
		if _, err := Pull(t.Context(), root, RemoteConfig{}); !errors.Is(err, ErrDirtyWorktree) {
			t.Fatalf("%s: pull: %v", branch, err)
		}
		must(t, os.Remove(filepath.Join(root, "doc.md")))
		if res := pull(t, root); !res.FastForwarded || res.CommitHash != headOf(t, a) {
			t.Fatalf("%s: pull: %+v", branch, res)
		}
		if st, err := Status(root); err != nil || st.Branch != "main" || len(st.Changes) != 0 || readTestFile(t, root, "doc.md") != readTestFile(t, a, "doc.md") {
			t.Fatalf("%s: status: %+v, %v", branch, st, err)
		}
	}
	// A new branch may get its name before its first commit.
	root := begin("main")
	must(t, CreateBranch(root, "draft"))
	c := commitFile(t, root, "x.md", "x\n", "X")
	if st, err := Status(root); err != nil || st.Branch != "draft" || st.HeadHash != c || len(st.Branches) != 1 {
		t.Fatalf("status: %+v, %v", st, err)
	}
	// So may one in a space that has others, and those keep their commits.
	root = begin("main")
	c = commitFile(t, root, "x.md", "x\n", "X")
	repo := inTerminalIndex(t, root, func(idx *index.Index) { idx.Entries = nil })
	must(t, repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, "refs/heads/draft")))
	must(t, os.Remove(filepath.Join(root, "x.md")))
	if res := pull(t, root); !res.NoBranch || !slices.Equal(res.Others, []string{"main"}) {
		t.Fatalf("pull: %+v", res)
	}
	if ref, err := repo.Reference("refs/heads/main", false); err != nil || ref.Hash().String() != c {
		t.Fatalf("main is %v, %v, want %s", ref, err, c)
	}
}

func TestPullWithNothingToTake(t *testing.T) {
	t.Parallel()
	bare := t.TempDir()
	_, err := git.PlainInit(bare, true)
	must(t, err)
	root := t.TempDir()
	writeTestFile(t, root, "a.md", "a\n")
	must(t, Init(root))
	must(t, SetRemote(root, "origin", bare))
	must(t, Fetch(t.Context(), root, RemoteConfig{}))
	if res := pull(t, root); !res.NoBranch || !res.AlreadyUpToDate || len(res.Others) != 0 {
		t.Fatalf("an empty remote: %+v", res)
	}
	push(t, root)
	if res := pull(t, root); res.NoBranch || !res.AlreadyUpToDate {
		t.Fatalf("after a push: %+v", res)
	}
	must(t, CreateBranch(root, "idea"))
	if res := pull(t, root); !res.NoBranch || !slices.Equal(res.Others, []string{"main"}) {
		t.Fatalf("a branch the remote does not have: %+v", res)
	}
}

// `git clone -b` and `git branch -u` can set another name for the remote side.
func TestUpstreamOfAnotherName(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	commitFile(t, a, "new.md", "new\n", "New")
	push(t, a)
	repo, err := openRepo(b)
	must(t, err)
	cfg, err := repo.Config()
	must(t, err)
	cfg.Branches["main"].Name = "work"
	cfg.Branches["work"] = cfg.Branches["main"]
	delete(cfg.Branches, "main")
	must(t, repo.SetConfig(cfg))
	must(t, CreateBranch(b, "work"))
	must(t, DeleteBranch(b, "main"))
	if res := pull(t, b); !res.FastForwarded || readTestFile(t, b, "new.md") != "new\n" {
		t.Fatalf("pull: %+v", res)
	}
	mine := commitFile(t, b, "mine.md", "mine\n", "Mine")
	commitFile(t, a, "new.md", "newer\n", "Newer")
	push(t, a)
	must(t, Fetch(t.Context(), b, RemoteConfig{}))
	if tl := timeline(t, b, 0); tl.Published || tl.Ahead != 1 || tl.Behind != 1 {
		t.Fatalf("timeline: published %v, ahead %d, behind %d", tl.Published, tl.Ahead, tl.Behind)
	}
	if moved, err := RemoteMoved(t.Context(), b, RemoteConfig{}); err != nil || moved {
		t.Fatalf("moved: %v, %v", moved, err)
	}
	// The name is new to the remote. Its main has not been asked for.
	push(t, b)
	if pull(t, a); headOf(t, a) == mine {
		t.Fatal("the push went to main")
	}
	if tl := timeline(t, b, 0); !tl.Published || tl.Ahead != 0 {
		t.Fatalf("timeline: published %v, ahead %d", tl.Published, tl.Ahead)
	}
}

// A clone of the newest commits alone does not know what came before. That is
// no reason to take everything for new, or for deleted.
func TestPullIntoAShallowClone(t *testing.T) {
	t.Parallel()
	a, _ := remotePair(t)
	commitFile(t, a, "between.md", "between\n", "Between")
	commitFile(t, a, "gone.md", "gone\n", "Two")
	push(t, a)
	st, err := Status(a)
	must(t, err)
	b := t.TempDir()
	_, err = git.PlainClone(b, false, &git.CloneOptions{URL: st.RemoteURL, Depth: 1})
	must(t, err)
	must(t, os.Remove(filepath.Join(a, "gone.md")))
	commitFile(t, a, "doc.md", "three\n", "Three")
	push(t, a)
	if res := pull(t, b); !res.FastForwarded || readTestFile(t, b, "doc.md") != "three\n" {
		t.Fatalf("pull: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(b, "gone.md")); err == nil {
		t.Fatal("gone.md is still there")
	}
	// Both go on from a commit that is here.
	commitFile(t, a, "there.md", "there\n", "There")
	push(t, a)
	commitFile(t, b, "here.md", "here\n", "Here")
	if res := pull(t, b); !res.AutoMerged || readTestFile(t, b, "there.md") != "there\n" || readTestFile(t, b, "here.md") != "here\n" {
		t.Fatalf("pull: %+v", res)
	}
	// Two histories without a commit in common that is still here.
	first := timeline(t, a, 0).Nodes[0].Hash
	repo, err := git.PlainOpen(st.RemoteURL)
	must(t, err)
	must(t, repo.Storer.SetReference(plumbing.NewHashReference("refs/heads/main", plumbing.NewHash(first))))
	onRemote(t, a, map[string]*object.TreeEntry{"other.md": text("other\n")})
	before := readAll(t, b)
	if res, err := Pull(t.Context(), b, RemoteConfig{}); !errors.Is(err, ErrShallow) {
		t.Fatalf("pull: %+v, %v", res, err)
	}
	if got := readAll(t, b); !maps.Equal(got, before) {
		t.Fatalf("files are %v, were %v", got, before)
	}
}

// Git may have ArcMD's own folder, and names that begin with a space. A merge
// has to hand on what it does not show.
func TestMergeKeepsWhatThePanelDoesNotShow(t *testing.T) {
	t.Parallel()
	_, b := remotePair(t)
	onRemote(t, b, map[string]*object.TreeEntry{
		".arcmd/templates/a.md": text("a\n"), ".arcmd/templates/b.md": text("b\n"), "sub/.DS_Store": text("x\n"), " space.md": text("space\n"),
	})
	pull(t, b)
	if got := readTestFile(t, b, ".arcmd/templates/a.md"); got != "a\n" {
		t.Fatalf("a.md is %q", got)
	}
	mine := commitFile(t, b, "mine.md", "mine\n", "Mine")
	if got := filesAt(t, b, mine); got[".arcmd/templates/a.md"] != "a\n" || got[" space.md"] != "space\n" {
		t.Fatalf("committed %v", got)
	}
	// Here somebody works with one of the templates, there both changed.
	writeTestFile(t, b, ".arcmd/templates/b.md", "mine\n")
	onRemote(t, b, map[string]*object.TreeEntry{".arcmd/templates/a.md": text("A\n"), ".arcmd/templates/b.md": text("B\n"), "new.md": text("new\n")})
	res := pull(t, b)
	if !res.AutoMerged {
		t.Fatalf("pull: %+v", res)
	}
	got := filesAt(t, b, res.CommitHash)
	want := map[string]string{
		".arcmd/templates/a.md": "A\n", ".arcmd/templates/b.md": "B\n", "sub/.DS_Store": "x\n", " space.md": "space\n",
		"mine.md": "mine\n", "new.md": "new\n",
	}
	for rel, content := range want {
		if got[rel] != content {
			t.Errorf("%s: %q in the merge, want %q", rel, got[rel], content)
		}
	}
	if a, b := readTestFile(t, b, ".arcmd/templates/a.md"), readTestFile(t, b, ".arcmd/templates/b.md"); a != "A\n" || b != "mine\n" {
		t.Errorf("on the disk: %q and %q", a, b)
	}
}

// The conflicts are kept as JSON, which would spoil any other encoding.
func TestConflictInAnotherEncoding(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	const line = "\xc4\xe3\xba\xc3" // 你好 in GBK
	commitFile(t, a, "gbk.txt", line+"\n1\n2\n3\n", "GBK")
	push(t, a)
	pull(t, b)
	commitFile(t, a, "gbk.txt", line+"\n1\n2\nremote\n", "Remote")
	push(t, a)
	commitFile(t, b, "gbk.txt", line+" local\n1\n2\n3\n", "Local")
	if res := pull(t, b); !res.AutoMerged || readTestFile(t, b, "gbk.txt") != line+" local\n1\n2\nremote\n" {
		t.Fatalf("pull: %+v, %q", res, readTestFile(t, b, "gbk.txt"))
	}
	push(t, b)
	pull(t, a)
	commitFile(t, a, "gbk.txt", line+" local\n1\n2\nthere\n", "There")
	push(t, a)
	commitFile(t, b, "gbk.txt", line+" local\n1\n2\nhere\n", "Here")
	pull(t, b)
	pm, err := LoadPendingMerge(b)
	must(t, err)
	if pm == nil || len(pm.Conflicts) != 1 || !pm.Conflicts[0].Binary {
		saved, _ := json.Marshal(pm)
		t.Fatalf("waiting: %s", saved)
	}
	_, err = ResolveBinaryConflict(b, "gbk.txt", true, func(string) error { return nil })
	must(t, err)
	if got := readTestFile(t, b, "gbk.txt"); got != line+" local\n1\n2\nthere\n" {
		t.Fatalf("the remote side: %q", got)
	}
}

func TestFolderTakesThePlaceOfAFile(t *testing.T) {
	t.Parallel()
	for _, diverged := range []bool{false, true} {
		_, b := remotePair(t)
		if diverged {
			commitFile(t, b, "mine.md", "mine\n", "Mine")
		}
		onRemote(t, b, map[string]*object.TreeEntry{"notes": text("a file\n")})
		pull(t, b)
		onRemote(t, b, map[string]*object.TreeEntry{"notes": nil, "notes/a.md": text("in a folder\n")})
		pull(t, b)
		if got := readTestFile(t, b, "notes/a.md"); got != "in a folder\n" {
			t.Fatalf("diverged %v: %q", diverged, got)
		}
		onRemote(t, b, map[string]*object.TreeEntry{"notes": text("a file\n"), "notes/a.md": nil})
		// A document in there that no commit has.
		writeTestFile(t, b, ".git/info/exclude", "*.txt\n")
		writeTestFile(t, b, "notes/mine.txt", "mine\n")
		var way *InTheWayError
		if res, err := Pull(t.Context(), b, RemoteConfig{}); !errors.As(err, &way) || way.Path != "notes" {
			t.Fatalf("diverged %v: %+v, %v", diverged, res, err)
		}
		if got := readAll(t, b); got["notes/a.md"] != "in a folder\n" || got["notes/mine.txt"] != "mine\n" {
			t.Fatalf("diverged %v: files are %v", diverged, got)
		}
		must(t, os.Remove(filepath.Join(b, "notes", "mine.txt")))
		pull(t, b)
		if got := readTestFile(t, b, "notes"); got != "a file\n" {
			t.Fatalf("diverged %v: %q", diverged, got)
		}
	}
}

// A script one side made runnable and the other edited is both.
func TestMergeOfModes(t *testing.T) {
	t.Parallel()
	_, b := remotePair(t)
	onRemote(t, b, map[string]*object.TreeEntry{"run.sh": text("1\n2\n3\n4\n")})
	pull(t, b)
	mine := commitFile(t, b, "run.sh", "one\n2\n3\n4\n", "One")
	onRemote(t, b, map[string]*object.TreeEntry{"run.sh": {Name: "1\n2\n3\nfour\n", Mode: filemode.Executable}})
	res := pull(t, b)
	repo, err := openRepo(b)
	must(t, err)
	files, err := commitFiles(repo, plumbing.NewHash(res.CommitHash))
	must(t, err)
	if got := filesAt(t, b, res.CommitHash)["run.sh"]; got != "one\n2\n3\nfour\n" || files["run.sh"].Mode != filemode.Executable {
		t.Fatalf("merged from %s: %q, mode %s", mine, got, files["run.sh"].Mode)
	}
	if st, err := Status(b); err != nil || len(st.Changes) != 0 {
		t.Fatalf("status: %+v, %v", st.Changes, err)
	}
}

// endOfFetch is a remote at a folder that lets a test act once a fetch has
// everything.
type endOfFetch struct{ whileFetching }

func (e endOfFetch) NewUploadPackSession(at *transport.Endpoint, auth transport.AuthMethod) (transport.UploadPackSession, error) {
	act := e.act
	e.act = func() {}
	s, err := e.whileFetching.NewUploadPackSession(at, auth)
	return closing{s, act}, err
}

type closing struct {
	transport.UploadPackSession
	act func()
}

func (c closing) Close() error {
	c.act()
	return c.UploadPackSession.Close()
}

// Cancel can come when the download is over and nothing waits any more.
func TestCanceledPullChangesNothing(t *testing.T) {
	for _, diverged := range []bool{false, true} {
		a, b := remotePair(t)
		st, err := Status(b)
		must(t, err)
		commitFile(t, a, "doc.md", "remote\n", "Remote")
		push(t, a)
		if diverged {
			commitFile(t, b, "mine.md", "mine\n", "Mine")
		}
		ctx, cancel := context.WithCancel(t.Context())
		client.InstallProtocol("canceling", endOfFetch{whileFetching{file.DefaultClient, st.RemoteURL, cancel}})
		must(t, SetRemote(b, "origin", "canceling://remote/notes"))
		before, head := readAll(t, b), headOf(t, b)
		if res, err := Pull(ctx, b, RemoteConfig{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("diverged %v: %+v, %v", diverged, res, err)
		}
		if got := readAll(t, b); !maps.Equal(got, before) || headOf(t, b) != head {
			t.Fatalf("diverged %v: files are %v, were %v", diverged, got, before)
		}
	}
	client.InstallProtocol("canceling", nil)
}

// cutOff is a remote at a folder that stops in the middle of what it sends.
type cutOff struct{ whileFetching }

func (c cutOff) NewUploadPackSession(at *transport.Endpoint, auth transport.AuthMethod) (transport.UploadPackSession, error) {
	s, err := c.whileFetching.NewUploadPackSession(at, auth)
	return stopping{s}, err
}

type stopping struct{ transport.UploadPackSession }

func (s stopping) UploadPack(ctx context.Context, req *packp.UploadPackRequest) (*packp.UploadPackResponse, error) {
	res, err := s.UploadPackSession.UploadPack(ctx, req)
	if err != nil {
		return nil, err
	}
	// Whoever sends a pack waits until all of it is read.
	pack, err := io.ReadAll(res)
	if err != nil {
		return nil, err
	}
	return packp.NewUploadPackResponseWithPackfile(req, struct {
		io.Reader
		io.Closer
	}{bytes.NewReader(pack[:len(pack)/2]), res}), nil
}

// What came of a pack that ended too soon is of no use, and could be large.
func TestBrokenPullLeavesNoFiles(t *testing.T) {
	a, b := remotePair(t)
	st, err := Status(b)
	must(t, err)
	noise := make([]byte, 100_000)
	_, _ = rand.Read(noise)
	commitFile(t, a, "photo.png", string(noise), "Photo")
	push(t, a)
	client.InstallProtocol("stopping", cutOff{whileFetching{file.DefaultClient, st.RemoteURL, func() {}}})
	defer client.InstallProtocol("stopping", nil)
	must(t, SetRemote(b, "origin", "stopping://remote/notes"))
	packs := func() []string {
		files, err := filepath.Glob(filepath.Join(b, ".git", "objects", "pack", "*"))
		must(t, err)
		return files
	}
	before := packs()
	if res, err := Pull(t.Context(), b, RemoteConfig{}); err == nil {
		t.Fatalf("pull: %+v", res)
	}
	if got := packs(); !slices.Equal(got, before) {
		t.Fatalf("left: %v, before: %v", got, before)
	}
	must(t, SetRemote(b, "origin", st.RemoteURL))
	if res := pull(t, b); !res.FastForwarded || readTestFile(t, b, "photo.png") != string(noise) {
		t.Fatalf("pull: %+v", res)
	}
}

// One side has a file where the other has a folder. Neither goes away for it.
func TestPullOfAFolderForAFile(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		mine, theirs string
		is           InTheWay
	}{{"plan", "plan/a.md", IsNoFolder}, {"plan/a.md", "plan", IsFolder}} {
		_, b := remotePair(t)
		commitFile(t, b, c.mine, "mine\n", "Mine")
		onRemote(t, b, map[string]*object.TreeEntry{c.theirs: text("theirs\n"), "new.md": text("new\n")})
		before, way := readAll(t, b), new(InTheWayError)
		if res, err := Pull(t.Context(), b, RemoteConfig{}); !errors.As(err, &way) || *way != (InTheWayError{"plan", c.is}) {
			t.Fatalf("%s here, %s there: %+v, %v", c.mine, c.theirs, res, err)
		}
		if got := readAll(t, b); !maps.Equal(got, before) {
			t.Fatalf("%s here, %s there: files are %v, want %v", c.mine, c.theirs, got, before)
		}
	}
}

// Both sides merged the same branch, so that they have two versions in common.
// What one of them took back since stays taken back.
func TestPullAfterBothMergedTheSameBranch(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	const rest = "\n\nIntroduction\n\nTeam\n"
	hour := 0
	// commit makes a commit of what is in the folder with these parents, each
	// one an hour after the last.
	commit := func(root string, parents ...string) string {
		t.Helper()
		repo, err := openRepo(root)
		must(t, err)
		wt, err := repo.Worktree()
		must(t, err)
		must(t, wt.AddWithOptions(&git.AddOptions{All: true}))
		hour++
		who := &object.Signature{Name: "Alice", Email: "a@e.com", When: time.Date(2026, 12, 1, hour, 0, 0, 0, time.UTC)}
		opts := &git.CommitOptions{Author: who, Committer: who, AllowEmptyCommits: true}
		for _, p := range parents {
			opts.Parents = append(opts.Parents, plumbing.NewHash(p))
		}
		hash, err := wt.Commit("Commit", opts)
		must(t, err)
		return hash.String()
	}
	writeTestFile(t, a, "plan.md", "Status: open"+rest)
	first := commit(a)
	writeTestFile(t, a, "plan.md", "Status: done"+rest)
	writeTestFile(t, a, "old.md", "old\n")
	done := commit(a, first)
	writeTestFile(t, a, "plan.md", "Status: open"+rest)
	must(t, os.Remove(filepath.Join(a, "old.md")))
	writeTestFile(t, a, "notes.md", "notes\n")
	notes := commit(a, first)
	writeTestFile(t, a, "plan.md", "Status: done"+rest)
	writeTestFile(t, a, "old.md", "old\n")
	commit(a, done, notes)
	push(t, a)
	pull(t, b)

	// b has the same merge, made by itself.
	commit(b, done, notes)
	writeTestFile(t, b, "plan.md", "Status: done\n\nIntroduction\n\nTeam of three\n")
	commit(b)
	must(t, os.Remove(filepath.Join(a, "old.md")))
	writeTestFile(t, a, "plan.md", "Status: open"+rest)
	commit(a)
	push(t, a)
	res := pull(t, b)
	files := readAll(t, b)
	if _, ok := files["old.md"]; ok {
		t.Error("the deleted document is there again")
	}
	if want := "Status: open\n\nIntroduction\n\nTeam of three\n"; len(res.Conflicts) != 0 || files["plan.md"] != want || files["notes.md"] != "notes\n" {
		t.Errorf("%d conflicts, the documents are %q", len(res.Conflicts), files)
	}
}
