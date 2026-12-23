package spacegit

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVersionsOfAFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	must(t, Init(dir))
	must(t, SetAuthor(dir, "Alice", "a@e.com"))
	check := func(v *Versions, rel, before, after string) {
		t.Helper()
		for _, side := range []struct {
			read func(string) ([]byte, bool, error)
			want string
		}{{v.Old, before}, {v.New, after}} {
			data, ok, err := side.read(rel)
			must(t, err)
			if got := string(data); got != side.want || ok != (side.want != "") {
				t.Fatalf("%s: want %q, got %q (%t)", rel, side.want, got, ok)
			}
		}
	}
	open := func(hash string) *Versions {
		t.Helper()
		v, err := OpenVersions(dir, hash)
		must(t, err)
		return v
	}

	writeTestFile(t, dir, "a/doc.md", "one\n")
	check(open(""), "a/doc.md", "", "one\n") // nothing is committed yet
	first, err := CommitAll(dir, "first", "", "", "")
	must(t, err)
	writeTestFile(t, dir, "a/doc.md", "two\n")
	writeTestFile(t, dir, "new.md", "new\n")
	second, err := CommitAll(dir, "second", "", "", "")
	must(t, err)
	writeTestFile(t, dir, "a/doc.md", "three\n")
	must(t, os.Remove(filepath.Join(dir, "new.md")))

	check(open(""), "a/doc.md", "two\n", "three\n")
	check(open(""), "new.md", "new\n", "")
	check(open(""), "none.md", "", "")
	check(open(second.Hash), "a/doc.md", "one\n", "two\n")
	check(open(second.Hash), "new.md", "", "new\n")
	check(open(first.Hash), "a/doc.md", "", "one\n") // it has no parent

	if _, _, err := open("").New("../outside.md"); err == nil {
		t.Fatal("want an error for a path outside of the space")
	}
	if _, err := OpenVersions(dir, "0123456789012345678901234567890123456789"); err == nil {
		t.Fatal("want an error for a commit that is not there")
	}
}
