package spacegit

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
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
