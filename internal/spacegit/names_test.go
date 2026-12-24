package spacegit

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// onRemote adds a commit to main of the remote of root. Its files need not be
// ones that any disk could have. A nil entry takes the file away.
func onRemote(t *testing.T, root string, files map[string]*object.TreeEntry) plumbing.Hash {
	t.Helper()
	st, err := Status(root)
	must(t, err)
	repo, err := git.PlainOpen(st.RemoteURL)
	must(t, err)
	head, err := repo.Head()
	must(t, err)
	all, err := commitFiles(repo, head.Hash())
	must(t, err)
	for rel, e := range files {
		if delete(all, rel); e != nil {
			hash := e.Hash
			if hash.IsZero() {
				hash, err = writeBlob(repo, []byte(e.Name))
				must(t, err)
			}
			all[rel] = object.TreeEntry{Mode: e.Mode, Hash: hash}
		}
	}
	var entries []*index.Entry
	for rel, e := range all {
		entries = append(entries, &index.Entry{Name: rel, Mode: e.Mode, Hash: e.Hash})
	}
	must(t, repo.Storer.SetIndex(&index.Index{Version: 2, Entries: entries}))
	made, err := writeCommit(repo, "On the remote", &object.Signature{Name: "Eve", When: time.Now()}, []plumbing.Hash{head.Hash()})
	must(t, err)
	return made
}

// text is a file with that content for onRemote.
func text(content string) *object.TreeEntry {
	return &object.TreeEntry{Name: content, Mode: filemode.Regular}
}

// A name in a version must not lead into the repository, whose hooks other Git
// programs run, nor out of the space. Every disk has its own ways to say it.
func TestPullRefusesNamesThatLeadToGit(t *testing.T) {
	t.Parallel()
	for _, diverged := range []bool{false, true} {
		_, b := remotePair(t)
		if diverged {
			commitFile(t, b, "mine.md", "mine\n", "Mine")
		}
		before, head := readAll(t, b), headOf(t, b)
		last := "doc.md"
		for _, rel := range []string{
			".git/hooks/post-commit", ".GIT/hooks/post-commit", "git~1/hooks/post-commit", ".git./hooks/post-commit",
			".git ./hooks/post-commit", ".git::$INDEX_ALLOCATION/hooks/post-commit", ".g\u200cit/hooks/post-commit",
			"notes/.Git/config", "../outside.md", "notes/../../outside.md",
		} {
			onRemote(t, b, map[string]*object.TreeEntry{last: nil, rel: text("#!/bin/sh\n")})
			last = rel
			var name *NameError
			if res, err := Pull(t.Context(), b, RemoteConfig{}); !errors.As(err, &name) || name.Path != rel {
				t.Fatalf("%q, diverged %v: %+v, %v", rel, diverged, res, err)
			}
			if got := readAll(t, b); !maps.Equal(got, before) || headOf(t, b) != head {
				t.Fatalf("%q, diverged %v: files are %v, were %v", rel, diverged, got, before)
			}
			for _, made := range []string{".git/hooks/post-commit", "../outside.md"} {
				if _, err := os.Stat(filepath.Join(b, made)); err == nil {
					t.Fatalf("%q, diverged %v: %s is there", rel, diverged, made)
				}
			}
		}
	}
}

// The link itself is harmless, and so is the name of the file below it.
func TestPullRefusesToWriteThroughALink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links are files here")
	}
	t.Parallel()
	for _, target := range []string{".git", "../elsewhere"} {
		_, b := remotePair(t)
		must(t, os.MkdirAll(filepath.Join(b, "..", "elsewhere", "hooks"), 0o755))
		onRemote(t, b, map[string]*object.TreeEntry{"a": {Name: target, Mode: filemode.Symlink}, "c": {Name: target, Mode: filemode.Symlink}})
		pull(t, b)
		onRemote(t, b, map[string]*object.TreeEntry{"a/hooks/post-commit": text("#!/bin/sh\n")})
		var way *InTheWayError
		if res, err := Pull(t.Context(), b, RemoteConfig{}); !errors.As(err, &way) {
			t.Fatalf("a link to %s: %+v, %v", target, res, err)
		}
		if _, err := os.Stat(filepath.Join(b, target, "hooks", "post-commit")); err == nil {
			t.Fatalf("a link to %s: the file is there", target)
		}
		// The links themselves come and go.
		onRemote(t, b, map[string]*object.TreeEntry{"a/hooks/post-commit": nil, "a": text("no link\n"), "c": nil})
		pull(t, b)
		if got := readTestFile(t, b, "a"); got != "no link\n" {
			t.Fatalf("a link to %s: a is %q", target, got)
		}
		must(t, os.Symlink(target, filepath.Join(b, "mine")))
		c, err := CommitAll(b, "Mine", "", "", "")
		must(t, err)
		if got := filesAt(t, b, c.Hash); got["mine"] != target || got["c"] != "" || len(got) != 4 {
			t.Fatalf("a link to %s: committed %v", target, got)
		}
	}
}

// Files that only other systems can have stop a pull before it changes
// anything, and are not taken for deleted ones here.
func TestNamesOfOtherSystems(t *testing.T) {
	t.Parallel()
	names := []string{"9:30 meeting.md", "why?.md", "end.", `a\b.md`, "notes./a.md", "tab\t.md"}
	all := map[string]*object.TreeEntry{}
	gone := map[string]*object.TreeEntry{"good.md": text("text\n")}
	for _, rel := range names {
		all[rel], gone[rel] = text("text\n"), nil
	}
	for _, diverged := range []bool{false, true} {
		_, b := remotePair(t)
		if diverged {
			commitFile(t, b, "mine.md", "mine\n", "Mine")
		}
		before := readAll(t, b)
		last := "doc.md"
		for _, rel := range names {
			onRemote(t, b, map[string]*object.TreeEntry{last: nil, rel: text("text\n")})
			last = rel
			res, err := Pull(t.Context(), b, RemoteConfig{})
			if runtime.GOOS != "windows" {
				if err != nil || readTestFile(t, b, rel) != "text\n" {
					t.Fatalf("%q, diverged %v: %+v, %v", rel, diverged, res, err)
				}
				continue
			}
			var name *NameError
			if !errors.As(err, &name) || name.Path != rel {
				t.Fatalf("%q, diverged %v: %+v, %v", rel, diverged, res, err)
			}
			if got := readAll(t, b); !maps.Equal(got, before) {
				t.Fatalf("%q, diverged %v: files are %v, were %v", rel, diverged, got, before)
			}
		}
	}
	if runtime.GOOS != "windows" {
		return
	}

	// Another program may have taken such a version all the same.
	_, b := remotePair(t)
	head := onRemote(t, b, all)
	must(t, Fetch(t.Context(), b, RemoteConfig{}))
	repo, err := openRepo(b)
	must(t, err)
	files, err := commitFiles(repo, head)
	must(t, err)
	var entries []*index.Entry
	for rel, e := range files {
		entries = append(entries, &index.Entry{Name: rel, Mode: e.Mode, Hash: e.Hash})
	}
	must(t, repo.Storer.SetIndex(&index.Index{Version: 2, Entries: entries}))
	must(t, repo.Storer.SetReference(plumbing.NewHashReference("refs/heads/main", head)))
	if st, err := Status(b); err != nil || len(st.Changes) != 0 {
		t.Fatalf("status: %+v, %v", st.Changes, err)
	}
	commitFile(t, b, "mine.md", "mine\n", "Go on")
	onRemote(t, b, gone)
	if res := pull(t, b); !res.AutoMerged || readTestFile(t, b, "good.md") != "text\n" {
		t.Fatalf("once they have other names: %+v", res)
	}
}

func TestBranchNames(t *testing.T) {
	t.Parallel()
	a, _ := remotePair(t)
	must(t, CreateBranch(a, "ideas/2026"))
	for _, name := range []string{"", "HEAD", "-f", "a b", "a..b", "a.lock", ".a", "草稿/.二", "a~1", "@"} {
		if err := CreateBranch(a, name); err == nil {
			t.Errorf("a branch called %q", name)
		}
	}
	for _, name := range []string{"main", "Main", "ideas", "main/2", "IDEAS/2026"} {
		var taken *BranchTakenError
		if err := CreateBranch(a, name); !errors.As(err, &taken) || !strings.Contains("main ideas/2026", taken.Name) {
			t.Errorf("a branch called %q: %v", name, err)
		}
	}
	must(t, CreateBranch(a, "草稿/第二版"))
	if st, err := Status(a); err != nil || st.Branch != "草稿/第二版" {
		t.Fatalf("on %q, %v", st.Branch, err)
	}
}
