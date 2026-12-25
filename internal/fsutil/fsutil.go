// Package fsutil holds small file system helpers shared by ArcMD's
// packages.
package fsutil

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var linkFile = os.Link

// IsMissingFile reports whether err indicates that path (or a missing
// directory along path) does not exist, rather than a regular file blocking
// directory traversal (which Windows reports as ERROR_PATH_NOT_FOUND and
// matches os.ErrNotExist).
func IsMissingFile(path string, err error) bool {
	if !errors.Is(err, os.ErrNotExist) {
		return false
	}
	dir := filepath.Dir(path)
	for {
		info, statErr := os.Stat(dir)
		if statErr == nil {
			return info.IsDir()
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			return false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return true
		}
		dir = parent
	}
}

// WriteFileAtomic writes data to path through a temporary file in the same
// directory renamed over it, so that a crash never leaves half a file. It
// creates the directory when missing. When path is an existing regular file
// with additional hard links, it falls back to writing in place so that the
// links remain connected to the same underlying file.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	return writeAtomic(path, data, perm, false, true)
}

var replacing sync.Mutex

// Exclusive keeps apart the parts of ArcMD that look at a file before they
// write it. The autosave, the sync and Git do so at the same time, each to
// leave alone what it does not know, and what one of them wrote between the
// look and the write of another would be gone. It waits for its turn, which
// ends when the returned function is called.
func Exclusive() (done func()) {
	replacing.Lock()
	return replacing.Unlock
}

// leaving has the files on their way to the trash.
var leaving sync.Map

func leavingKey(path string) string { return strings.ToLower(filepath.Clean(path)) }

// Leave is for a file that goes to the trash as it was found: call it during
// one's turn, after the look at the file. The turn cannot last until the file
// is in the trash, for that takes the window's thread, which may be waiting
// for a turn itself. So from here on, and until the returned function is
// called, nothing is written to path any more, as if the file were gone.
func Leave(path string) (done func()) {
	key := leavingKey(path)
	leaving.Store(key, true)
	return func() { leaving.Delete(key) }
}

// WriteFileAtomicNoSync writes atomically via temp file and rename without fsync,
// suitable for rebuildable cache/snapshot files written in bulk.
func WriteFileAtomicNoSync(path string, data []byte, perm os.FileMode) error {
	return writeAtomic(path, data, perm, false, false)
}

// CreateFileAtomic publishes a complete file only if its destination is free.
// Linking the temporary file prevents concurrent imports from overwriting one
// another after a filename availability check.
func CreateFileAtomic(path string, data []byte, perm os.FileMode) error {
	return writeAtomic(path, data, perm, true, true)
}

// IsTemp tells by its name whether path is a file that is being written. It
// is there for a moment, unless ArcMD was stopped just then.
func IsTemp(path string) bool {
	name, ok := strings.CutSuffix(filepath.Base(path), ".tmp")
	at := strings.LastIndexByte(name, '.')
	return ok && at > 0 && name[0] == '.' && at+1 < len(name) && strings.Trim(name[at:], ".0123456789") == ""
}

func writeAtomic(path string, data []byte, perm os.FileMode, exclusive, syncFile bool) error {
	if _, gone := leaving.Load(leavingKey(path)); gone {
		return &fs.PathError{Op: "write", Path: path, Err: fs.ErrNotExist}
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if !exclusive {
		if fi, err := os.Lstat(path); err == nil {
			perm = fi.Mode().Perm()
			if fi.Mode().IsRegular() && hasHardLinks(path, fi) {
				return writeInPlace(path, data, perm, fi)
			}
		}
	} else if fi, err := os.Stat(path); err == nil {
		perm = fi.Mode().Perm()
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // a no-op once renamed
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if syncFile {
		if err := f.Sync(); err != nil {
			f.Close()
			return err
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		return err
	}
	if exclusive {
		err := linkFile(tmp, path)
		if err == nil || errors.Is(err, fs.ErrExist) {
			return err
		}
		return writeExclusiveFallback(path, data, perm)
	}
	return os.Rename(tmp, path)
}

func writeExclusiveFallback(path string, data []byte, perm os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if n, err := f.Write(data); err != nil || n != len(data) {
		_ = f.Close()
		_ = os.Remove(path)
		if err == nil {
			err = io.ErrShortWrite
		}
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func writeInPlace(path string, data []byte, perm os.FileMode, target os.FileInfo) error {
	f, err := os.OpenFile(path, os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	if openInfo, err := f.Stat(); err != nil || !openInfo.Mode().IsRegular() || !os.SameFile(target, openInfo) {
		f.Close()
		if err != nil {
			return err
		}
		return &os.PathError{Op: "write", Path: path, Err: os.ErrInvalid}
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Truncate(int64(len(data))); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
