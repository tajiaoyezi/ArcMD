package fsutil

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestFolderID(t *testing.T) {
	dir := t.TempDir()
	at, moved := filepath.Join(dir, "space"), filepath.Join(dir, "moved")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Mkdir(at, 0o755))
	first := FolderID(at)
	if first == "" {
		t.Fatal("the folder has no identity")
	}
	must(os.WriteFile(filepath.Join(at, "a.md"), []byte("text"), 0o644))
	must(os.Rename(at, moved))
	if got := FolderID(moved); got != first {
		t.Errorf("moved it is %q, before %q", got, first)
	}
	if got := FolderID(at); got != "" {
		t.Errorf("no folder is %q", got)
	}
	for range 3 { // a system may give what is free again
		must(os.Mkdir(at, 0o755))
		if FolderID(at) == first {
			t.Error("another folder at the same path is taken for the first")
		}
		must(os.Remove(at))
	}
	// Linux gives the number of the deleted folder to the next, and counts the
	// time it was made at in steps of a few milliseconds.
	must(os.RemoveAll(moved))
	must(os.Mkdir(at, 0o755))
	for range 100000 {
		if FolderID(at) != first {
			break
		}
		must(os.Remove(at))
		must(os.Mkdir(at, 0o755))
	}
	if FolderID(at) == first {
		t.Error("a folder made after the first was deleted is taken for it")
	}
	if got := FolderID(filepath.Join(at, "a.md")); got != "" {
		t.Errorf("a missing file is %q", got)
	}
	must(os.WriteFile(filepath.Join(at, "a.md"), []byte("text"), 0o644))
	if got := FolderID(filepath.Join(at, "a.md")); got != "" {
		t.Errorf("a file is the folder %q", got)
	}
}

// Not every disk keeps what tells its folders apart. That a folder has another
// ID there does not say that it is another one.
func TestFolderIDOfOtherDisks(t *testing.T) {
	path := map[string]string{"linux": "/proc", "darwin": "/dev", "windows": `\\localhost\C$`}[runtime.GOOS]
	if _, err := os.ReadDir(path); err != nil {
		t.Skip(err)
	}
	here, there := FolderID(t.TempDir()), FolderID(path)
	if same, known := SameFolder(there, there); !same || !known {
		t.Errorf("%s with the ID %q is not the same", path, there)
	}
	if _, known := SameFolder(there, there+"0"); known {
		t.Errorf("%s is known to be another folder when its ID %q changes", path, there)
	}
	if same, known := SameFolder(here, there); same || !known {
		t.Errorf("%s with the ID %q is not told from the folder %q", path, there, here)
	}
	if same, known := SameFolder(here, here+"0"); same || !known {
		t.Errorf("two folders are not told apart by the ID %q", here)
	}
	for _, id := range []string{"", here, there} {
		if same, known := SameFolder("", id); same || known {
			t.Errorf("no ID and %q: %v, %v", id, same, known)
		}
	}
}
