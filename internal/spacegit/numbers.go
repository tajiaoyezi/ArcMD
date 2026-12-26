package spacegit

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// merged are the files of two versions, mine and their, put together, with
// those that somebody has to decide about.
type merged struct {
	repo                     *git.Repository
	base, mine, their, files map[string]object.TreeEntry
	conflicts                map[string]*MergeConflict
}

// numberApart gives records of a database, which are files of their own, new
// numbers where each side gave the same one to another record: the one that was
// made first keeps it. renewed are the databases with such records.
func (m merged) numberApart(made func(rel string) time.Time) (records []database.Renumbered, renewed map[string]bool, err error) {
	texts := map[plumbing.Hash]string{}
	text := func(e object.TreeEntry) string {
		if e.Hash.IsZero() || e.Mode == filemode.Symlink || e.Mode == filemode.Submodule {
			return ""
		}
		known, ok := texts[e.Hash]
		if !ok {
			data, readErr := readBlob(m.repo, e.Hash)
			err = cmp.Or(err, readErr)
			if utf8.Valid(data) {
				known = string(data)
			}
			texts[e.Hash] = known
		}
		return known
	}
	in := func(files map[string]object.TreeEntry) func(string) string {
		return func(rel string) string { return text(files[rel]) }
	}

	renewed = map[string]bool{}
	var added []string // what either side gave a number to
	for rel, e := range m.files {
		if vault.IsMarkdown(rel) && !vault.IsDatabase(rel) && (e != m.base[rel] || m.conflicts[rel] != nil) {
			added = append(added, rel)
		}
	}
	slices.Sort(added)
	for _, rel := range slices.Sorted(maps.Keys(m.files)) {
		if !vault.IsDatabase(rel) || len(added) < 2 {
			continue
		}
		numbering, ok := database.NumberingOf(rel, text(m.files[rel]))
		if !ok {
			continue
		}
		ids := slices.DeleteFunc(slices.Clone(added), func(rel string) bool {
			return !numbering.Has(rel) || !numbering.Changed(text(m.base[rel]), text(m.files[rel]))
		})
		if !numbering.Shared(ids, in(m.files)) {
			continue
		}
		when := make(map[string]time.Time, len(ids))
		for _, id := range ids {
			if m.conflicts[id] == nil { // or else it stands first, as it cannot be changed
				when[id] = made(id)
			}
		}
		slices.SortFunc(ids, func(a, b string) int {
			return cmp.Or(when[a].Compare(when[b]), strings.Compare(a, b))
		})
		all := slices.DeleteFunc(slices.Collect(maps.Keys(m.files)), func(rel string) bool { return !numbering.Has(rel) })
		for _, r := range numbering.Apart(ids, all, in(m.files), in(m.base), in(m.mine), in(m.their)) {
			if m.conflicts[r.Path] != nil {
				continue
			}
			e := m.files[r.Path]
			hash, writeErr := writeBlob(m.repo, []byte(database.ApplyFrontmatter(text(e), func(fm *database.FrontmatterDoc) { r.Apply(fm) })))
			if writeErr != nil {
				return nil, nil, writeErr
			}
			e.Hash = hash
			m.files[r.Path] = e
			records = append(records, r)
			renewed[rel] = true
		}
	}
	return records, renewed, err
}

// firstWith is when the first commit with the file rel was made on the way to
// tip, after those in known.
func firstWith(repo *git.Repository, tip plumbing.Hash, known map[plumbing.Hash]bool, rel string) (first time.Time) {
	walkCommits(repo, []plumbing.Hash{tip}, known, func(h plumbing.Hash) {
		c, err := repo.CommitObject(h)
		if err != nil || !first.IsZero() && !c.Author.When.Before(first) {
			return
		}
		tree, err := c.Tree()
		if err != nil {
			return
		}
		if _, err := tree.FindEntry(rel); err == nil {
			first = c.Author.When
		}
	})
	return first
}
