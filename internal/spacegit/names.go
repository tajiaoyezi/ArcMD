package spacegit

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"github.com/Ciao1019/ArcMD/internal/vault"
)

// NameError tells of a file in a version whose name cannot be used here: this
// system has no such names, or it leads into the repository itself.
type NameError struct{ Path string }

func (e *NameError) Error() string {
	return fmt.Sprintf("%q cannot be the name of a file here", e.Path)
}

// treePath returns where the file rel of a version is on the disk. It may be a
// link, and then is that link. A folder on the way to it must not be one: a
// version can have a link and a file below it, which would end up where the
// link leads, in the repository's own folder for one.
func treePath(root, rel string) (string, error) {
	if !staysOutside(rel) {
		return "", &NameError{rel}
	}
	dir := path.Dir(filepath.ToSlash(rel))
	for d := dir; d != "."; d = path.Dir(d) {
		if info, err := os.Lstat(filepath.Join(root, d)); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", &InTheWayError{rel}
		}
	}
	if dir != "." {
		if _, err := vault.Resolve(root, dir); err != nil {
			return "", err
		}
	}
	return filepath.Join(root, rel), nil
}

// staysOutside tells whether rel leads neither out of the space nor into the
// repository, whose hooks other programs run. A version may come from anybody.
func staysOutside(rel string) bool {
	for part := range strings.SplitSeq(filepath.ToSlash(rel), "/") {
		if part == "" || part == "." || part == ".." || leadsToGit(part) {
			return false
		}
	}
	return true
}

// leadsToGit tells whether part of a path is the repository's own folder on
// some disk. Windows ignores case, dots and spaces at the end and what follows
// a colon, and knows the folder as git~1 too. macOS ignores case and characters
// without a width.
func leadsToGit(part string) bool {
	part, _, _ = strings.Cut(part, ":")
	part = strings.Map(func(r rune) rune {
		switch {
		case r >= 0x200c && r <= 0x200f, r >= 0x202a && r <= 0x202e, r >= 0x206a && r <= 0x206f, r == 0xfeff:
			return -1
		}
		return unicode.ToLower(r)
	}, part)
	part = strings.TrimRight(part, ". ")
	return part == ".git" || part == "git~1"
}

// systemHolds tells whether this system can have a file called rel. Windows
// would drop the end of some names, and write others somewhere else.
func systemHolds(rel string) bool {
	if runtime.GOOS != "windows" {
		return true
	}
	for part := range strings.SplitSeq(rel, "/") {
		if !filepath.IsLocal(part) || strings.TrimRight(part, ". ") != part ||
			strings.ContainsFunc(part, func(r rune) bool { return r < ' ' || strings.ContainsRune(`<>:"\|?*`, r) }) {
			return false
		}
	}
	return true
}
