package spacegit

import (
	"bytes"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// ErrFilters is returned for a repository whose files go through a program on
// their way in and out, as the large ones do with Git LFS. ArcMD runs none. It
// would commit what shall not get there, and put into the folder what only
// stands for a file.
var ErrFilters = errors.New("files in this repository go through a program such as Git LFS")

const attributesFile = ".gitattributes"

// setsFilters reports whether text, which tells Git how to treat files, names
// a program for some.
func setsFilters(text []byte) bool {
	for line := range bytes.Lines(text) {
		words := strings.Fields(string(line))
		if len(words) > 1 && !strings.HasPrefix(words[0], "#") &&
			slices.ContainsFunc(words[1:], func(w string) bool { return strings.HasPrefix(w, "filter=") }) {
			return true
		}
	}
	return false
}

// filtersAt reports whether rel is a file of the space that tells Git to run a
// program on others.
func filtersAt(root, rel string) bool {
	if path.Base(rel) != attributesFile {
		return false
	}
	file, err := resolveRepoPath(root, rel)
	if err != nil {
		return false
	}
	text, _ := os.ReadFile(file)
	return setsFilters(text)
}

// filtersHere returns ErrFilters if Git would run a program on files of the
// space. Of the files that tell so, only workingStatus knows those that are new
// and in a folder.
func filtersHere(root string, repo *git.Repository) error {
	idx, err := repo.Storer.Index()
	if err != nil {
		return err
	}
	own, _ := os.ReadFile(filepath.Join(commonDir(root), "info", "attributes"))
	if setsFilters(own) || filtersAt(root, attributesFile) ||
		slices.ContainsFunc(idx.Entries, func(e *index.Entry) bool { return filtersAt(root, e.Name) }) {
		return ErrFilters
	}
	return nil
}

// filtersIn returns ErrFilters if Git would run a program on files of a
// version.
func filtersIn(repo *git.Repository, files map[string]object.TreeEntry) error {
	for rel, e := range files {
		if path.Base(rel) != attributesFile {
			continue
		}
		text, err := readBlob(repo, e.Hash)
		if err != nil {
			return err
		}
		if setsFilters(text) {
			return ErrFilters
		}
	}
	return nil
}
