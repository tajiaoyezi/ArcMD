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
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/gitattributes"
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

// isAttributes reports whether rel tells Git how to treat files. Where the disk
// ignores case, it does so under any name that differs only in that.
func isAttributes(rel string) bool { return strings.EqualFold(path.Base(rel), attributesFile) }

// filtersAt reports whether rel is a file of the space that tells Git to run a
// program on others.
func filtersAt(root, rel string) bool {
	if !isAttributes(rel) {
		return false
	}
	file, err := resolveRepoPath(root, path.Join(path.Dir(rel), attributesFile))
	if err != nil {
		return false
	}
	text, _ := os.ReadFile(file)
	return setsFilters(text)
}

// userFilters returns whether the user has Git run a program on a file, in
// whatever repository it is.
func userFilters(root string) func(rel string) bool {
	text, _ := os.ReadFile(userFile(root, "core.attributesfile", "attributes"))
	var rules []gitattributes.Pattern
	named := map[string]bool{} // what sets a filter by another name
	for line := range strings.Lines(strings.ToLower(string(text))) {
		rule, err := gitattributes.ParseAttributesLine(line, nil, true)
		if err != nil || !slices.ContainsFunc(rule.Attributes, func(a gitattributes.Attribute) bool {
			return a.IsValueSet() && a.Name() == "filter" || a.IsSet() && named[a.Name()]
		}) {
			continue
		}
		if rule.Pattern == nil {
			named[rule.Name] = true
		} else {
			rules = append(rules, rule.Pattern)
		}
	}
	return func(rel string) bool {
		at := strings.Split(strings.ToLower(rel), "/")
		return slices.ContainsFunc(rules, func(p gitattributes.Pattern) bool { return p.Match(at) })
	}
}

// filtersHere returns ErrFilters if Git would run a program on files of the
// space, or did so for the last commit: what tells it to may have gone since.
// Of the files that tell so, only workingStatus knows those that are new and in
// a folder.
func filtersHere(root string, repo *git.Repository) error {
	own, _ := os.ReadFile(filepath.Join(commonDir(root), "info", "attributes"))
	if setsFilters(own) || filtersAt(root, attributesFile) {
		return ErrFilters
	}
	idx, err := repo.Storer.Index()
	if err != nil {
		return err
	}
	listed := map[string]object.TreeEntry{}
	for _, e := range idx.Entries {
		if filtersAt(root, e.Name) {
			return ErrFilters
		}
		listed[e.Name] = object.TreeEntry{Mode: e.Mode, Hash: e.Hash}
	}
	if err := filtersIn(root, repo, listed); err != nil {
		return err
	}
	head, err := repo.Head()
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	files, err := commitFiles(repo, head.Hash())
	if err != nil {
		return err
	}
	return filtersIn(root, repo, files)
}

// filtersIn returns ErrFilters if Git would run a program on files of a
// version.
func filtersIn(root string, repo *git.Repository, files map[string]object.TreeEntry) error {
	byUser := userFilters(root)
	for rel, e := range files {
		if byUser(rel) {
			return ErrFilters
		}
		if !isAttributes(rel) {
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
