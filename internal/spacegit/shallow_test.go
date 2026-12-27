package spacegit

import (
	"errors"
	stdhttp "net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// realGit runs git itself in dir, without the settings of this computer.
func realGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_EDITOR=true",
		"GIT_AUTHOR_NAME=Git", "GIT_AUTHOR_EMAIL=g@e.com", "GIT_COMMITTER_NAME=Git", "GIT_COMMITTER_EMAIL=g@e.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// inGit commits what is in the folder root with git itself.
func inGit(t *testing.T, root, title string) {
	t.Helper()
	realGit(t, root, "add", "-A")
	realGit(t, root, "commit", "-qm", title)
}

// shallowPair returns a clone whose note.md went through versions, one commit
// each, and one that only has the last of them. The remote knows what each
// commit leads to, as servers do, and does not look at what it is asked for.
func shallowPair(t *testing.T, versions ...string) (bare, a, b string) {
	t.Helper()
	dir := t.TempDir()
	bare, a, b = filepath.Join(dir, "bare"), filepath.Join(dir, "a"), filepath.Join(dir, "b")
	realGit(t, dir, "init", "-q", "--bare", "-b", "main", bare)
	// A push to a folder does not hand on the settings of TestMain.
	realGit(t, bare, "config", "maintenance.autoDetach", "false")
	realGit(t, dir, "clone", "-q", bare, a)
	for _, text := range versions {
		writeTestFile(t, a, "note.md", text)
		inGit(t, a, text)
	}
	realGit(t, a, "push", "-q", "origin", "HEAD:main")
	realGit(t, bare, "repack", "-adbq")
	realGit(t, dir, "clone", "-q", "--depth", "1", "file://"+filepath.ToSlash(bare), b)
	// go-git takes the drive in such an address for a server.
	realGit(t, b, "remote", "set-url", "origin", bare)
	return bare, a, b
}

// Somebody merges a branch that began before the first commit of a shallow
// clone, or takes a note back to a version from before it. The remote has to
// send what the clone does not have of that.
func TestPullOfWhatWasBeforeAShallowClone(t *testing.T) {
	t.Parallel()
	bare, a, b := shallowPair(t, "one\n", "two\n", "three\n", "four\n")
	whole := func() {
		t.Helper()
		realGit(t, b, "fsck", "--full")
		realGit(t, b, "log", "--stat")
		if st, err := Status(b); err != nil || len(st.Changes) > 0 {
			t.Fatalf("status: %+v, %v", st.Changes, err)
		}
	}
	writeTestFile(t, a, "note.md", "one\n")
	inGit(t, a, "back")
	realGit(t, a, "push", "-q")
	realGit(t, bare, "repack", "-adbq")
	if res := pull(t, b); !res.FastForwarded || readTestFile(t, b, "note.md") != "one\n" {
		t.Fatalf("pull of an old version: %+v", res)
	}
	whole()

	realGit(t, a, "checkout", "-q", "-b", "old", "HEAD~3")
	writeTestFile(t, a, "old.md", "old\n")
	inGit(t, a, "old")
	realGit(t, a, "checkout", "-q", "main")
	realGit(t, a, "merge", "-q", "--no-edit", "old")
	realGit(t, a, "push", "-q")
	if res := pull(t, b); !res.FastForwarded || readTestFile(t, b, "old.md") != "old\n" {
		t.Fatalf("pull of an old branch: %+v", res)
	}
	whole()
	if res := pull(t, b); !res.AlreadyUpToDate {
		t.Fatalf("pull once more: %+v", res)
	}
	realGit(t, b, "fetch", "-q", "--unshallow")
	whole()
}

// The first commits of a shallow clone have parents that are not there. That
// is no reason to refuse a push, nor to let one through that would undo what
// others have pushed.
func TestPushFromAShallowClone(t *testing.T) {
	t.Parallel()
	bare, a, b := shallowPair(t, "one\n", "two\n", "three\n")
	first := strings.TrimSpace(realGit(t, a, "rev-list", "--max-parents=0", "HEAD"))
	writeTestFile(t, a, "there.md", "there\n")
	inGit(t, a, "There")
	realGit(t, a, "push", "-q")
	there := headOf(t, a)
	mine := commitFile(t, b, "here.md", "here\n", "Here")
	refused := func(when, at string) {
		t.Helper()
		if _, err := Push(t.Context(), b, RemoteConfig{}); err == nil || !strings.Contains(err.Error(), "non-fast-forward") {
			t.Fatalf("push %s: %v", when, err)
		}
		if is := strings.TrimSpace(realGit(t, bare, "rev-parse", "main")); is != at {
			t.Fatalf("push %s: the remote is at %s, was at %s", when, is, at)
		}
	}
	refused("without what the remote has", there)
	must(t, Fetch(t.Context(), b, RemoteConfig{}))
	refused("with it fetched only", there)

	if res := pull(t, b); !res.AutoMerged {
		t.Fatalf("pull: %+v", res)
	}
	push(t, b)
	realGit(t, bare, "fsck", "--full")
	realGit(t, b, "fsck", "--full")
	if out := realGit(t, bare, "log", "--format=%H", "main"); !strings.Contains(out, mine) || !strings.Contains(out, there) || !strings.Contains(out, first) {
		t.Fatalf("the remote has %s", out)
	}
	// Somebody took the branch back to a commit that is not here.
	realGit(t, bare, "update-ref", "refs/heads/main", first)
	commitFile(t, b, "here.md", "here again\n", "Again")
	refused("to a branch that was taken back", first)
}

// A remote that does not know about shallow clones would leave out what they
// do not have.
func TestPullIntoAShallowCloneFromAServerWithoutThem(t *testing.T) {
	t.Parallel()
	_, a, b := shallowPair(t, "one\n", "two\n", "three\n")
	writeTestFile(t, a, "note.md", "one\n")
	inGit(t, a, "back")
	realGit(t, a, "push", "-q")
	overHTTP(t, b, func(*stdhttp.Request) {})
	refs := realGit(t, b, "for-each-ref")
	if res, err := Pull(t.Context(), b, RemoteConfig{}); !errors.Is(err, ErrShallow) {
		t.Fatalf("pull: %+v, %v", res, err)
	}
	if now := realGit(t, b, "for-each-ref"); now != refs {
		t.Fatalf("refs are %s, were %s", now, refs)
	}
	realGit(t, b, "fsck", "--full")
}
