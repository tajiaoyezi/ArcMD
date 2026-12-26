package database

import (
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/vault"
)

// Numbering is how a database numbers records that are files of their own. Two
// versions of a space each give the next number to what is added there, so
// different records have the same one when the versions are put together.
type Numbering struct {
	columns   []Property
	rel, dir  string
	recursive bool
}

// NumberingOf returns how text, the database at rel, numbers its records. ok is
// false when it does not, keeps them itself, or picks them by a tag: a path does
// not tell what is a record then.
func NumberingOf(rel, text string) (n Numbering, ok bool) {
	db, err := DecodeDatabaseMarkdown(text)
	if err != nil || db.Source.Type == SourceInline || len(db.Source.TagFilter) > 0 {
		return n, false
	}
	n = Numbering{
		rel:       rel,
		dir:       NewStore("", rel, db).ResolveSourceDir(),
		recursive: db.Source.Type == SourceSpace || db.Source.Recursive,
	}
	for _, p := range db.Properties {
		if p.Type == PropUniqueID && p.UniqueID != nil {
			n.columns = append(n.columns, p.Clone())
		}
	}
	return n, len(n.columns) > 0
}

// Has reports whether the file at rel is a record of the database.
func (n Numbering) Has(rel string) bool {
	if rel == n.rel || !vault.IsMarkdown(rel) || !pathInsideSource(rel, n.dir, n.recursive) {
		return false
	}
	for part := range strings.SplitSeq(strings.TrimPrefix(rel, n.dir), "/") {
		if strings.HasPrefix(part, ".") || part == "node_modules" || vault.IsAssetsDirName(part) && part != path.Base(rel) {
			return false
		}
	}
	return true
}

// Changed reports whether text, a record, has a number that was does not have.
func (n Numbering) Changed(was, text string) bool {
	before, _, _, _ := SplitFrontmatter(was)
	now, _, _, _ := SplitFrontmatter(text)
	return slices.ContainsFunc(n.columns, func(p Property) bool {
		no := numberIn(now, p)
		return no != "" && no != numberIn(before, p)
	})
}

// numberIn is the number in the column p of the record with fm, "" for none.
func numberIn(fm *FrontmatterDoc, p Property) string {
	v, _ := fm.Get(p.Key)
	return CoerceValue(p, TextValue(v.Scalar)).Text
}

// Shared returns those of the records rels that have a number together.
func (n Numbering) Shared(rels []string, text func(rel string) string) []string {
	with := map[[2]string][]string{}
	for _, rel := range rels {
		fm, _, _, _ := SplitFrontmatter(text(rel))
		for _, p := range n.columns {
			if no := numberIn(fm, p); no != "" {
				key := [2]string{p.ID, no}
				with[key] = append(with[key], rel)
			}
		}
	}
	shared := map[string]bool{}
	for _, rels := range with {
		for _, rel := range rels {
			if len(rels) > 1 {
				shared[rel] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(shared))
}

// Renumbered is a record that got other numbers.
type Renumbered struct {
	Path     string
	columns  []Property
	was, now map[string]string // by the column
}

// Number is the first of its new numbers.
func (r Renumbered) Number() string {
	for _, p := range r.columns {
		if no := r.now[p.ID]; no != "" {
			return no
		}
	}
	return ""
}

// Apply writes the numbers into the frontmatter of the record, unless it has
// got others since. ok reports whether it did.
func (r Renumbered) Apply(fm *FrontmatterDoc) (ok bool) {
	for _, p := range r.columns {
		if no := r.now[p.ID]; no != "" && numberIn(fm, p) == r.was[p.ID] {
			WritePropsToFrontmatter([]Property{p}, fm, map[string]Value{p.ID: TextValue(no)})
			ok = true
		}
	}
	return ok
}

// Apart gives new numbers to records that have the same one only since versions
// of the space were put together. text is a record as it is now. made are those
// that a version gave a number, in the order they were made: the first one of
// two keeps it. Numbers that one version had twice itself, as an import may have
// them, stay. all are the records of the database, which are read only when a
// free number is looked for.
func (n Numbering) Apart(made, all []string, text func(rel string) string, versions ...func(rel string) string) []Renumbered {
	read := func(text func(string) string) func(string, Property) string {
		known := map[string]*FrontmatterDoc{}
		return func(rel string, p Property) string {
			if known[rel] == nil {
				known[rel], _, _, _ = SplitFrontmatter(text(rel))
			}
			return numberIn(known[rel], p)
		}
	}
	now := read(text)
	before := make([]func(string, Property) string, len(versions))
	for i, version := range versions {
		before[i] = read(version)
	}
	changed := map[string]Renumbered{}
	for _, p := range n.columns {
		numbers, _ := apart(made, *p.UniqueID, func(rel string) string { return now(rel, p) }, func(a, b, no string) bool {
			return slices.ContainsFunc(before, func(in func(string, Property) string) bool {
				return in(a, p) == no && in(b, p) == no
			})
		}, func() map[string]bool {
			taken := map[string]bool{}
			for _, rel := range slices.Concat(made, all) {
				taken[now(rel, p)] = true
			}
			return taken
		})
		for rel, no := range numbers {
			r, ok := changed[rel]
			if !ok {
				r = Renumbered{Path: rel, columns: n.columns, was: map[string]string{}, now: map[string]string{}}
			}
			r.was[p.ID], r.now[p.ID] = now(rel, p), no
			changed[rel] = r
		}
	}
	return slices.SortedFunc(maps.Values(changed), func(a, b Renumbered) int { return strings.Compare(a.Path, b.Path) })
}

// apart returns new numbers for those of ids, which stand in the order they
// were made, that have the number of one before them. now is the number of a
// record, had reports whether two had the same one before, and taken are the
// numbers that are not free. next is the one that comes after them, 0 if there
// are none.
func apart(ids []string, c UniqueIDConfig, now func(id string) string, had func(a, b, no string) bool, taken func() map[string]bool) (numbers map[string]string, next int) {
	var used map[string]bool
	keep := map[string][]string{} // the records that keep a number
	numbers = map[string]string{}
	for _, id := range ids {
		no := now(id)
		if no == "" {
			continue
		}
		if !slices.ContainsFunc(keep[no], func(other string) bool { return !had(id, other, no) }) {
			keep[no] = append(keep[no], id)
			continue
		}
		if used == nil {
			used = taken()
		}
		c.Next = c.free(used)
		numbers[id] = c.number(c.Next)
		used[numbers[id]] = true
		next = c.Next + 1
	}
	return numbers, next
}

// free returns the next number that is not in used.
func (c UniqueIDConfig) free(used map[string]bool) int {
	next := max(c.Next, 1)
	for used[c.number(next)] {
		next++
	}
	return next
}
