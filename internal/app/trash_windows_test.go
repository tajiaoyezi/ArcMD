package app

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// The recycle bin only says that it could not take a file. The app finds out
// that another program has it open.
func TestWhyNotTrashed(t *testing.T) {
	p := filepath.Join(t.TempDir(), "表.xlsx")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	refused := errors.New("cannot move it to the recycle bin")
	if err := whyNotTrashed(p, refused); err != refused {
		t.Errorf("a file nobody has open: %v", err)
	}
	name, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	// As Office has it: others can read the file, and not delete it.
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(h)
	if got := saveProblem(whyNotTrashed(p, refused)); got != "别的程序正在使用这个文件" {
		t.Errorf("a file in use: %q", got)
	}
	if err := whyNotTrashed(p, nil); err != nil {
		t.Errorf("a file that went: %v", err)
	}
}
