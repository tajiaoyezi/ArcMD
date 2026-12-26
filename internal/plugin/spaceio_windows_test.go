package plugin

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A file that another program has open stops a sync, and is named without its
// whole path and what Windows says.
func TestFolderSpacesOfAFileInUse(t *testing.T) {
	root := t.TempDir()
	full := filepath.Join(root, "封面.png")
	if err := os.WriteFile(full, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	spaces := NewFolderSpaces([]SpaceSnapshot{{ID: "sp1", Root: root}}, nil, func(_, _, _, _ string) error { return os.Remove(full) })
	name, err := syscall.UTF16PtrFromString(full)
	if err != nil {
		t.Fatal(err)
	}
	const want = "不能读写「封面.png」，它可能正被别的程序使用。请关掉那个程序，再试一次。"
	for how, share := range map[string]uint32{"nobody else": 0, "others read": syscall.FILE_SHARE_READ} {
		h, err := syscall.CreateFile(name, syscall.GENERIC_READ, share, nil, syscall.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if share == 0 {
			if _, _, err := spaces.ReadFile("sp1", "封面.png"); err == nil || err.Error() != want {
				t.Errorf("%s: reading it: %v", how, err)
			}
		}
		if _, err := spaces.WriteFile("sp1", "封面.png", []byte("new"), sha256Hex([]byte("old")), 0); err == nil || err.Error() != want {
			t.Errorf("%s: writing it: %v", how, err)
		}
		if err := spaces.DeleteFile("sp1", "封面.png", ""); err == nil || err.Error() != want {
			t.Errorf("%s: deleting it: %v", how, err)
		}
		syscall.CloseHandle(h)
		if b, err := os.ReadFile(full); err != nil || string(b) != "old" {
			t.Fatalf("%s: the file has %q, %v", how, b, err)
		}
	}
}
