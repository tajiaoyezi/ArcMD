package spacegit

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	format "github.com/go-git/go-git/v5/plumbing/format/config"
)

func TestTryingARemote(t *testing.T) {
	bare := t.TempDir()
	if _, err := git.PlainInitWithOptions(bare, &git.PlainInitOptions{
		InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")}, Bare: true,
	}); err != nil {
		t.Fatal(err)
	}
	try := func(url string) error {
		return TestRemote(context.Background(), RemoteConfig{Name: "origin", URL: url})
	}
	// One without a commit is there all the same.
	if err := try(" " + bare + "\n"); err != nil {
		t.Fatalf("expected the empty remote to answer, got %v", err)
	}
	if err := try(filepath.Join(bare, "missing")); err == nil {
		t.Fatal("expected no remote there")
	}

	a, _ := remotePair(t)
	st, err := Status(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := try(st.RemoteURL); err != nil {
		t.Fatalf("expected the remote to answer, got %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := TestRemote(ctx, RemoteConfig{Name: "origin", URL: "https://example.invalid/notes.git"}); err == nil {
		t.Fatal("expected a canceled test to fail")
	}
}

// The address of a remote can go from the configuration at any time, also just
// before the panel asks the remote for something.
func TestRemoteWithoutAnAddress(t *testing.T) {
	root, _ := remotePair(t)
	must(t, editConfig(root, func(cfg *format.Config) { cfg.Section("remote").Subsection("origin").RemoveOption("url") }))
	ctx, cfg := t.Context(), RemoteConfig{Name: "origin"}
	_, pushed := Push(ctx, root, cfg)
	_, pulled := Pull(ctx, root, cfg)
	_, moved := RemoteMoved(ctx, root, cfg)
	for what, err := range map[string]error{"push": pushed, "pull": pulled, "check": moved, "fetch": Fetch(ctx, root, cfg)} {
		if ProblemOf(err) != ProblemNotFound {
			t.Errorf("%s: %v", what, err)
		}
	}
	snap, err := Status(root)
	must(t, err)
	if _, url, err := GetRemote(root); err != nil || url != "" || snap.RemoteURL != "" || snap.RemoteName != "" {
		t.Errorf("the remote is %q at %q, and has the address %q (%v)", snap.RemoteName, snap.RemoteURL, url, err)
	}
}
