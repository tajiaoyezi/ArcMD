package vault

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

// MoveTo moves the file or folder at rel of the vault at from into the
// folder dir ("" for the root) of the vault at to, as a document goes to
// another space, and returns its path there. A name taken there is
// numbered, as new documents are ("Notes 2.arcmd"). A database takes the
// folder of its records along, under its name there. Where the two vaults
// are on different disks, it copies instead and reports copied: the
// original stays for the caller to move to the trash, as ArcMD never
// deletes a user's files itself.
func MoveTo(from, rel, to, dir string) (dest string, copied bool, err error) {
	moves, copied, err := moveAllTo(from, MovesIn(from, rel, path.Join(dir, path.Base(rel))), to)
	if err != nil {
		return "", false, err
	}
	return moves[0].To, copied, nil
}

// moveAllTo moves files and folders that go together, all of them or none: a
// name taken there gives each of them the same number. It returns where they
// went.
func moveAllTo(from string, moves Moves, to string) (done Moves, copied bool, err error) {
	src := make([]string, len(moves))
	exts := make([]string, len(moves))
	for i, m := range moves {
		if src[i], err = Resolve(from, m.From); err != nil {
			return nil, false, err
		}
		fi, err := os.Lstat(src[i])
		if err != nil {
			return nil, false, err
		}
		dir := path.Dir(m.To)
		if dir == "." {
			dir = ""
		}
		dstParent, err := resolveTargetDir(to, dir)
		if err != nil {
			return nil, false, err
		}
		if !fi.IsDir() {
			exts[i] = FileExt(m.To)
		} else if sameOrInsideDir(src[i], dstParent) {
			return nil, false, errors.New("vault: a folder can't move into itself")
		}
	}
	done, dst, err := freeNames(to, moves, exts)
	if err != nil {
		return nil, false, err
	}
	copied, err = moveOrCopy(src, dst)
	if err != nil {
		return nil, false, err
	}
	return done, copied, nil
}

// freeNames are the paths in moves with the first number that leaves all of
// them unused: as they are, then "name 2", "name 3"… before the extension.
func freeNames(root string, moves Moves, exts []string) (Moves, []string, error) {
	done := slices.Clone(moves)
	dst := make([]string, len(moves))
next:
	for n := 1; n < 1000; n++ {
		for i, m := range moves {
			if n > 1 {
				done[i].To = fmt.Sprintf("%s %d%s", strings.TrimSuffix(m.To, exts[i]), n, exts[i])
			}
			var err error
			if dst[i], err = Resolve(root, done[i].To); err != nil {
				return nil, nil, err
			}
			if _, err := os.Lstat(dst[i]); err == nil {
				continue next
			} else if !errors.Is(err, fs.ErrNotExist) {
				return nil, nil, err
			}
		}
		return done, dst, nil
	}
	return nil, nil, errors.New("vault: too many files with that name")
}

// moveOrCopy moves the files and folders src to the paths dst or, where those
// are on another disk, copies them.
func moveOrCopy(src, dst []string) (copied bool, err error) {
	for i := range src {
		err := os.Rename(src[i], dst[i])
		if err == nil {
			continue
		}
		across := crossDevice(err)
		for j := range i {
			if backErr := os.Rename(dst[j], src[j]); backErr != nil {
				return false, errors.Join(err, backErr)
			}
		}
		if !across {
			return false, err
		}
		for j := range src {
			if err := copyTree(src[j], dst[j]); err != nil {
				for _, made := range dst[:j+1] {
					os.RemoveAll(made) // only what this call made
				}
				return false, err
			}
		}
		return true, nil
	}
	return false, nil
}

// crossDevice reports whether a rename failed only because its two paths
// are on different disks.
func crossDevice(err error) bool {
	var le *os.LinkError
	if !errors.As(err, &le) {
		return false
	}
	return isCrossDevice(le.Err)
}

// copyTree copies the file or folder src to dst, which does not exist.
// Symbolic links are skipped rather than followed out of the vault.
func copyTree(src, dst string) error {
	return walkCopy(src, dst, false)
}
