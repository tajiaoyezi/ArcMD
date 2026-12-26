package spacegit

import (
	"bytes"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
)

// emptyRemote makes a repository to push to.
func emptyRemote(t *testing.T) string {
	t.Helper()
	bare := t.TempDir()
	_, err := git.PlainInit(bare, true)
	must(t, err)
	return bare
}

// What was pushed to the old address says nothing about the new one, and a
// branch that was deleted on the remote holds nothing either.
func TestBranchesTheRemoteDoesNotHave(t *testing.T) {
	t.Parallel()
	a, _ := remotePair(t)
	asked := func(want bool) {
		t.Helper()
		moved, err := RemoteMoved(t.Context(), a, RemoteConfig{})
		must(t, err)
		if moved != want {
			t.Errorf("the remote has news: %v", moved)
		}
		must(t, Fetch(t.Context(), a, RemoteConfig{}))
	}
	shows := func(when string, published bool) {
		t.Helper()
		if tl := timeline(t, a, 50); tl.Published != published || (tl.Ahead == 0) != published {
			t.Errorf("%s: published %v, %d ahead", when, tl.Published, tl.Ahead)
		}
	}
	st, err := Status(a)
	must(t, err)
	old := st.RemoteURL
	must(t, SetRemote(a, "origin", old))
	shows("the same address", true)
	must(t, SetRemote(a, "origin", emptyRemote(t)))
	shows("a new address", false)
	asked(false)
	push(t, a)
	shows("pushed there", true)
	must(t, SetRemote(a, "origin", old))
	asked(true)
	shows("back again", true)

	must(t, CreateBranch(a, "draft"))
	commitFile(t, a, "draft.md", "draft\n", "Draft")
	push(t, a)
	remote, err := git.PlainOpen(old)
	must(t, err)
	must(t, remote.Storer.RemoveReference(plumbing.NewBranchReferenceName("draft")))
	asked(true)
	shows("the branch is deleted", false)
	switchTo(t, a, "main")
	shows("the other one", true)
}

// One branch of the remote must not keep the others from coming.
func TestBranchesThatCannotBeHere(t *testing.T) {
	t.Parallel()
	a, b := remotePair(t)
	st, err := Status(a)
	must(t, err)
	remote, err := git.PlainOpen(st.RemoteURL)
	must(t, err)
	head := plumbing.NewHash(headOf(t, a))
	must(t, remote.Storer.SetReference(plumbing.NewHashReference("refs/heads/draft/old", head)))
	pull(t, b)

	// There draft/old is gone, and what comes has the name of its folder.
	must(t, remote.Storer.RemoveReference("refs/heads/draft/old"))
	must(t, os.RemoveAll(filepath.Join(st.RemoteURL, "refs", "heads", "draft")))
	must(t, remote.Storer.SetReference(plumbing.NewHashReference("refs/heads/draft", head)))
	commitFile(t, a, "new.md", "new\n", "New")
	push(t, a)
	packed, err := os.OpenFile(filepath.Join(st.RemoteURL, "packed-refs"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	must(t, err)
	_, err = packed.WriteString(head.String() + " refs/heads/fix->bug\n")
	must(t, err)
	must(t, packed.Close())
	if res := pull(t, b); !res.FastForwarded || readTestFile(t, b, "new.md") != "new\n" {
		t.Errorf("pull: %+v", res)
	}

	// Then draft goes there, and one below it is made here.
	must(t, remote.Storer.RemoveReference("refs/heads/draft"))
	must(t, CreateBranch(b, "draft/2027"))
	push(t, b)
	if tl := timeline(t, b, 50); !tl.Published || tl.Ahead != 0 {
		t.Errorf("published %v, %d ahead", tl.Published, tl.Ahead)
	}
}

// The address says who logs in with a key. The other name goes with a token.
func TestUserOfAKey(t *testing.T) {
	t.Parallel()
	key := testKey(t)
	for address, want := range map[string]string{
		"ssh://lin@nas/volume1/notes.git": "lin",
		"lin@nas:notes.git":               "lin",
		"git@github.com:lin/notes.git":    "git",
		"ssh://nas/volume1/notes.git":     "git",
	} {
		auth, err := BuildAuth(RemoteConfig{URL: address, AuthType: AuthSSHKey, Username: "token", SSHKeyPEM: key})
		must(t, err)
		if keys := auth.(*gitssh.PublicKeys); keys.User != want {
			t.Errorf("%s: logs in as %q", address, keys.User)
		}
	}
}

// To look for what photos have in common takes minutes, in which the remote
// hears nothing and gives up.
func TestPushSendsLargeFilesAsTheyAre(t *testing.T) {
	t.Parallel()
	bare, root := emptyRemote(t), t.TempDir()
	must(t, os.WriteFile(filepath.Join(bare, "config"), []byte("[core]\n\tbare = true\n[receive]\n\tunpackLimit = 1\n"), 0o644))
	photo := make([]byte, 200_000)
	src := rand.NewChaCha8([32]byte{})
	_, _ = src.Read(photo)
	for _, rel := range []string{"a.jpg", "b.jpg", "c.jpg"} {
		writeTestFile(t, root, rel, string(append(bytes.Clone(photo), rel...)))
	}
	must(t, Init(root))
	must(t, SetRemote(root, "origin", bare))
	push(t, root)
	packs, err := filepath.Glob(filepath.Join(bare, "objects", "pack", "*.pack"))
	must(t, err)
	size := int64(0)
	for _, pack := range packs {
		info, err := os.Stat(pack)
		must(t, err)
		size += info.Size()
	}
	if size < 600_000 {
		t.Errorf("%d bytes came", size)
	}
}
