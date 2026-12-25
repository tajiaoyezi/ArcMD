package spacegit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	format "github.com/go-git/go-git/v5/plumbing/format/config"
	"github.com/go-git/go-git/v5/plumbing/object"
)

const (
	lfsRule = "*.psd filter=lfs diff=lfs merge=lfs -text\n"
	// What Git LFS commits instead of a file.
	lfsPointer = "version https://git-lfs.github.com/spec/v1\noid sha256:4d7a214614ab2935c943f9e0ff69d22eadbb8f32b1258daaa5e2ca24d17e2393\nsize 12\n"
)

// byAnother commits files the way another Git program does.
func byAnother(t *testing.T, root string, files map[string]string) {
	t.Helper()
	repo, err := git.PlainOpen(root)
	must(t, err)
	wt, err := repo.Worktree()
	must(t, err)
	for rel, text := range files {
		writeTestFile(t, root, rel, text)
		_, err := wt.Add(rel)
		must(t, err)
	}
	_, err = wt.Commit("Another program's", &git.CommitOptions{Author: &object.Signature{Name: "B", Email: "b@e.com"}})
	must(t, err)
}

// ArcMD runs no programs on the files. Without them it would commit the large
// files of Git LFS themselves, and discard changes in one by replacing it with
// a few lines of text.
func TestFiltersAreRefused(t *testing.T) {
	refused := func(t *testing.T, what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrFilters) {
			t.Errorf("%s: %v", what, err)
		}
	}
	for where, set := range map[string]func(root string){
		"new":              func(root string) { writeTestFile(t, root, ".gitattributes", "# Large files\n"+lfsRule) },
		"new, in a folder": func(root string) { writeTestFile(t, root, "design/.gitattributes", lfsRule) },
		"committed": func(root string) {
			byAnother(t, root, map[string]string{".gitattributes": "[attr]big filter=lfs\n*.psd big\n"})
		},
		"committed, in a folder":     func(root string) { byAnother(t, root, map[string]string{"design/.gitattributes": lfsRule}) },
		"committed, in another case": func(root string) { byAnother(t, root, map[string]string{"design/.GITATTRIBUTES": lfsRule}) },
		"committed, now empty": func(root string) {
			byAnother(t, root, map[string]string{".gitattributes": lfsRule})
			writeTestFile(t, root, ".gitattributes", "")
		},
		"committed, now gone": func(root string) {
			byAnother(t, root, map[string]string{"design/.gitattributes": lfsRule})
			must(t, os.Remove(filepath.Join(root, "design", ".gitattributes")))
		},
		"committed, to be deleted by the next commit": func(root string) {
			byAnother(t, root, map[string]string{".gitattributes": lfsRule})
			repo, err := git.PlainOpen(root)
			must(t, err)
			wt, err := repo.Worktree()
			must(t, err)
			_, err = wt.Remove(".gitattributes")
			must(t, err)
		},
		"not shared":        func(root string) { writeTestFile(t, root, ".git/info/attributes", lfsRule) },
		"another program's": func(root string) { writeTestFile(t, root, ".gitattributes", "keys/** filter=git-crypt\n") },
	} {
		t.Run(where, func(t *testing.T) {
			t.Parallel()
			root, _ := remotePair(t)
			first := headOf(t, root)
			must(t, CreateBranch(root, "other"))
			byAnother(t, root, map[string]string{"design/poster.psd": lfsPointer})
			set(root)
			writeTestFile(t, root, "design/poster.psd", "a large file")
			repo, err := openRepo(root)
			must(t, err)
			head, err := repo.Head()
			must(t, err)

			snap, err := Status(root)
			refused(t, "reading", err)
			if snap.IsRepo {
				t.Errorf("read as %+v", snap)
			}
			_, err = CommitAll(root, "All", "", "", "")
			refused(t, "committing", err)
			_, err = DiscardFile(root, "design/poster.psd", []byte("a large file"))
			if where != "new, in a folder" { // which only the whole status finds
				refused(t, "discarding", err)
				if got := readTestFile(t, root, "design/poster.psd"); got != "a large file" {
					t.Errorf("the file has %q", got)
				}
				_, err = Push(context.Background(), root, RemoteConfig{Name: "origin"})
				refused(t, "pushing", err)
			}
			_, err = SwitchBranch(root, "main")
			refused(t, "switching", err)
			_, _, err = RewindToCommit(root, first)
			refused(t, "rewinding", err)
			_, err = Pull(context.Background(), root, RemoteConfig{Name: "origin"})
			refused(t, "pulling", err)
			if now, err := repo.Head(); err != nil || now.Hash() != head.Hash() || now.Name() != head.Name() {
				t.Errorf("now at %v, %v", now, err)
			}
		})
	}

	// It does not begin such a repository either.
	root := t.TempDir()
	writeTestFile(t, root, ".gitattributes", lfsRule)
	writeTestFile(t, root, "poster.psd", "a large file")
	refused(t, "beginning", Init(root))
	if IsRepo(root) {
		t.Error("there is a repository")
	}
}

// Whatever else is said about files does not need a program.
func TestOtherAttributesAreFine(t *testing.T) {
	root, _ := remotePair(t)
	writeTestFile(t, root, ".gitattributes", "* text=auto\n# *.psd filter=lfs\n*.md text eol=lf diff=markdown\n*.psd -filter\n*.png !filter\nfilter=x.md -text\n\n")
	commitFile(t, root, "doc.md", "new\n", "Attributes")
	push(t, root)
	writeTestFile(t, root, "doc.md", "newer\n")
	_, err := DiscardFile(root, "doc.md", []byte("newer\n"))
	must(t, err)
	if got := readTestFile(t, root, "doc.md"); got != "new\n" {
		t.Fatalf("the document has %q", got)
	}
}

// A version whose files go through a program stays out of the space, with
// everything it has.
func TestFiltersOfAnotherVersion(t *testing.T) {
	for name, mine := range map[string]map[string]string{
		"nothing new here":         nil,
		"something new here":       {"mine.md": "mine\n"},
		"other rules for the same": {".gitattributes": "*.png -text\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, b := remotePair(t)
			commitFile(t, a, "poster.psd", "a large file", "Poster")
			push(t, a)
			pull(t, b)
			byAnother(t, a, map[string]string{".gitattributes": lfsRule, "poster.psd": lfsPointer, "new.psd": lfsPointer})
			repo, err := git.PlainOpen(a)
			must(t, err)
			must(t, repo.Push(&git.PushOptions{RemoteName: "origin", RefSpecs: []config.RefSpec{"refs/heads/main:refs/heads/main"}}))

			for rel, text := range mine {
				commitFile(t, b, rel, text, "Mine")
			}
			before := headOf(t, b)
			if _, err := Pull(context.Background(), b, RemoteConfig{Name: "origin"}); !errors.Is(err, ErrFilters) {
				t.Error(err)
			}
			if got := readTestFile(t, b, "poster.psd"); got != "a large file" {
				t.Errorf("the file has %q", got)
			}
			if _, err := os.Stat(filepath.Join(b, "new.psd")); err == nil {
				t.Error("there is a file that only stands for one")
			}
			if pm, _ := LoadPendingMerge(b); pm != nil || headOf(t, b) != before {
				t.Error("a merge has begun")
			}
			// The space goes on without it.
			commitFile(t, b, "doc.md", "still\n", "Still")
		})
	}
}

// The user can tell Git so for all repositories, too. That is about those that
// have such files.
func TestFiltersOfTheUser(t *testing.T) {
	for where, tell := range map[string]func(home, root string){
		"the usual file": func(home, _ string) { writeTestFile(t, home, ".config/git/attributes", "# Large\n"+lfsRule) },
		"a file of the user": func(home, _ string) {
			writeTestFile(t, home, ".gitconfig", "[core]\n\tattributesFile = ~/large\n")
			writeTestFile(t, home, "large", "[attr]big filter=lfs -text\n/design/** big\n")
		},
		"a file of the repository": func(home, root string) {
			writeTestFile(t, home, "large", "*.PSD filter=lfs\n")
			must(t, editConfig(root, func(cfg *format.Config) { cfg.Section("core").SetOption("attributesFile", "~/large") }))
		},
	} {
		t.Run(where, func(t *testing.T) {
			home := gitHome(t)
			root, other := remotePair(t)
			first := headOf(t, root)
			refused := func(what string, err error) {
				t.Helper()
				if !errors.Is(err, ErrFilters) {
					t.Errorf("%s: %v", what, err)
				}
			}
			tell(home, root)
			commitFile(t, root, "doc.md", "new\n", "No such file")
			push(t, root)

			writeTestFile(t, root, "design/poster.psd", "a large file")
			_, err := Status(root)
			refused("reading a new file", err)
			_, err = CommitAll(root, "All", "", "", "")
			refused("committing it", err)

			byAnother(t, root, map[string]string{"design/poster.psd": lfsPointer})
			writeTestFile(t, root, "design/poster.psd", "a large file")
			_, err = Status(root)
			refused("reading", err)
			_, err = DiscardFile(root, "design/poster.psd", []byte("a large file"))
			refused("discarding", err)
			if got := readTestFile(t, root, "design/poster.psd"); got != "a large file" {
				t.Errorf("the file has %q", got)
			}
			_, err = Push(context.Background(), root, RemoteConfig{Name: "origin"})
			refused("pushing", err)
			_, _, err = RewindToCommit(root, first)
			refused("rewinding", err)

			// Another one of the user's, that gets such a file with a version.
			tell(home, other)
			repo, err := git.PlainOpen(root)
			must(t, err)
			must(t, repo.Push(&git.PushOptions{RemoteName: "origin", RefSpecs: []config.RefSpec{"refs/heads/main:refs/heads/main"}}))
			_, err = Pull(context.Background(), other, RemoteConfig{Name: "origin"})
			refused("pulling", err)
			if _, err := os.Stat(filepath.Join(other, "design")); err == nil {
				t.Error("there is a file that only stands for one")
			}
			commitFile(t, other, "doc.md", "still\n", "Still")
		})
	}
}
