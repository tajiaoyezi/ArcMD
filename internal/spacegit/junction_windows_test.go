//go:build windows

package spacegit

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5/plumbing/object"
)

// Git takes a junction for a folder, and has the files in it. ArcMD does not
// open them, so it must not take them for deleted either.
func TestFilesBehindAJunctionStay(t *testing.T) {
	t.Parallel()
	_, b := remotePair(t)
	writeTestFile(t, b, "photos/2026/x.md", "x\n")
	commitFile(t, b, "photos/y.md", "y\n", "Photos")
	push(t, b)
	junction := func(name string) string {
		to, at := filepath.Join(t.TempDir(), name), filepath.Join(b, name)
		if err := os.Rename(at, to); err != nil {
			must(t, os.Mkdir(to, 0o755))
		}
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", at, to).CombinedOutput(); err != nil {
			t.Fatalf("mklink: %v\n%s", err, out)
		}
		t.Cleanup(func() { _ = os.Remove(at) })
		return to
	}
	photos := junction("photos")
	writeTestFile(t, junction("fresh"), "new.md", "new\n")
	st, err := Status(b)
	must(t, err)
	if len(st.Changes) != 0 {
		t.Fatalf("status: %+v", st.Changes)
	}
	made := commitFile(t, b, "doc.md", "one\n", "Edit")
	if got := filesAt(t, b, made); got["photos/2026/x.md"] != "x\n" || got["photos/y.md"] != "y\n" || got["photos"] != "" || got["fresh"] != "" {
		t.Fatalf("committed: %v", got)
	}
	push(t, b)
	onRemote(t, b, map[string]*object.TreeEntry{"photos/y.md": text("Y\n")})
	way := new(InTheWayError)
	if res, err := Pull(t.Context(), b, RemoteConfig{}); !errors.As(err, &way) || *way != (InTheWayError{"photos", IsNoFolder}) {
		t.Fatalf("pull: %+v, %v", res, err)
	}
	if got := readTestFile(t, photos, "y.md"); got != "y\n" {
		t.Fatalf("y.md is %q", got)
	}
}
