package spacegit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
)

// What ArcMD has no field for belongs to whoever wrote it.
func TestSettingsKeepTheRest(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	must(t, Init(root))
	const settings = `# written by hand
[core]
	repositoryformatversion = 0
	bare = false
	hooksPath = tools/hooks
[remote "origin"]
	url = https://example.invalid/notes.git
	pushurl = git@example.invalid:notes.git
	fetch = +refs/heads/main:refs/remotes/origin/main
	fetch = +refs/pull/*/head:refs/remotes/origin/pr/*
[remote "backup"]
	url = https://example.invalid/backup.git
	fetch = +refs/heads/*:refs/remotes/backup/*
[user]
	name = Alice
	email = a@example.invalid
	signingkey = ABC
[lfs]
	locksverify = true
`
	writeTestFile(t, root, ".git/config", settings)
	must(t, SetRemote(root, "", "https://example.invalid/notes.git"))
	must(t, SetAuthor(root, "Alice", "a@example.invalid"))
	if got := readTestFile(t, root, ".git/config"); got != settings {
		t.Fatalf("nothing is new, and still it was written:\n%s", got)
	}
	must(t, SetRemote(root, "origin", "https://example.invalid/new.git"))
	must(t, SetAuthor(root, "Bob", "b@example.invalid"))
	got := readTestFile(t, root, ".git/config")
	for _, want := range strings.Split(settings, "\n")[1:] {
		switch {
		case strings.Contains(want, "notes.git") && !strings.Contains(want, "pushurl"):
			want = "\turl = https://example.invalid/new.git"
		case strings.Contains(want, "Alice"):
			want = "\tname = Bob"
		case strings.Contains(want, "a@"):
			want = "\temail = b@example.invalid"
		}
		if !strings.Contains(got, want+"\n") {
			t.Errorf("%q is gone from\n%s", want, got)
		}
	}
	if name, url, err := GetRemote(root); err != nil || name != "origin" || url != "https://example.invalid/new.git" {
		t.Fatalf("remote %s at %s, %v", name, url, err)
	}
	must(t, SetRemote(root, "origin", ""))
	if name, url, err := GetRemote(root); err != nil || name != "backup" || url != "https://example.invalid/backup.git" {
		t.Fatalf("remote %s at %s, %v", name, url, err)
	}
}

// After a power cut the file of a branch can be empty or full of zeros. That
// is not a branch without a commit, whose files are all new.
func TestBrokenBranch(t *testing.T) {
	t.Parallel()
	for _, holds := range []string{"", strings.Repeat("\x00", 41), "something else\n"} {
		for _, packed := range []bool{false, true} {
			_, b := remotePair(t)
			first := headOf(t, b)
			commitFile(t, b, "doc.md", "two\n", "Second")
			if packed {
				writeTestFile(t, b, ".git/packed-refs", "# pack-refs with: peeled fully-peeled sorted \n"+first+" refs/heads/main\n")
			}
			writeTestFile(t, b, "doc.md", "mine\n")
			writeTestFile(t, b, ".git/refs/heads/main", holds)
			_, status := Status(b)
			_, commit := CommitAll(b, "Third", "", "", "")
			_, change := SwitchBranch(b, "main")
			_, history := BuildTimeline(b, 0)
			_, pulled := Pull(t.Context(), b, RemoteConfig{Name: "origin"})
			_, discard := DiscardFile(b, "doc.md", []byte("mine\n"))
			for what, err := range map[string]error{"status": status, "commit": commit, "switch": change, "timeline": history, "pull": pulled, "discard": discard} {
				if !errors.Is(err, ErrBrokenBranch) {
					t.Errorf("%q, packed %v, %s: %v", holds, packed, what, err)
				}
			}
			if got := readTestFile(t, b, "doc.md"); got != "mine\n" {
				t.Fatalf("the document is %q", got)
			}
			if _, url, err := GetRemote(b); err != nil || url == "" {
				t.Fatalf("the remote %q, %v", url, err)
			}
		}
	}
}

// As `git sparse-checkout set` and `git clone --filter` leave them.
func TestRepositoryOfAnotherKind(t *testing.T) {
	t.Parallel()
	for _, needs := range []string{
		"[extensions]\n\tworktreeConfig = true\n",
		"[core]\n\trepositoryformatversion = 1\n[extensions]\n\tpartialclone = origin\n",
	} {
		_, b := remotePair(t)
		writeTestFile(t, b, ".git/config", readTestFile(t, b, ".git/config")+needs)
		if _, err := Status(b); !errors.Is(err, ErrNotSupported) {
			t.Errorf("%q: %v", needs, err)
		}
	}
}

// `git worktree add` leaves a file in place of .git, and most of the
// repository stays with the first working tree.
func TestSecondWorkingTree(t *testing.T) {
	t.Parallel()
	a, _ := remotePair(t)
	base := headOf(t, a)
	w := t.TempDir()
	own := filepath.Join(a, ".git", "worktrees", "w")
	writeTestFile(t, own, "HEAD", "ref: refs/heads/w\n")
	writeTestFile(t, own, "commondir", "../..\n")
	writeTestFile(t, own, "gitdir", filepath.ToSlash(filepath.Join(w, ".git"))+"\n")
	writeTestFile(t, w, ".git", "gitdir: "+filepath.ToSlash(own)+"\n")
	repo, err := openRepo(a)
	must(t, err)
	must(t, repo.Storer.SetReference(plumbing.NewHashReference("refs/heads/w", plumbing.NewHash(base))))
	writeTestFile(t, w, "doc.md", "one\ntwo\nthree\nfour\nfive\n")
	writeTestFile(t, w, ".gitignore", readTestFile(t, a, ".gitignore"))

	c := commitFile(t, w, "doc.md", "in the second tree\n", "Second")
	if st, err := Status(w); err != nil || st.Branch != "w" || st.HeadHash != c || len(st.Changes) != 0 {
		t.Fatalf("status: %+v, %v", st, err)
	}
	if st, err := Status(a); err != nil || st.HeadHash != base || len(st.Changes) != 0 {
		t.Fatalf("status of the first: %+v, %v", st, err)
	}
	// The configuration is that of both.
	must(t, SetAuthor(w, "Carol", "c@e.com"))
	if name, _ := Author(a); name != "Carol" {
		t.Fatalf("author of the first: %q", name)
	}
	push(t, w)
	if st, err := Status(a); err != nil || st.RemoteURL == "" || len(st.Branches) != 2 {
		t.Fatalf("status of the first: %+v, %v", st, err)
	}
	// Neither changes the branch of the other behind its back.
	for _, c := range [][3]string{{a, "w", w}, {w, "main", a}} {
		open := new(BranchOpenError)
		if _, err := SwitchBranch(c[0], c[1]); !errors.As(err, &open) || open.Name != c[1] || !sameFile(open.Folder, c[2]) {
			t.Fatalf("switched to %s: %v", c[1], err)
		}
		if err := DeleteBranch(c[0], c[1]); !errors.As(err, &open) {
			t.Fatalf("deleted %s: %v", c[1], err)
		}
	}
	// A merge that waits is not.
	must(t, savePendingMerge(w, &PendingMerge{LocalHash: c, RemoteHash: strings.Repeat("1", 40), Conflicts: []MergeConflict{{Path: "doc.md"}}}))
	if pm, err := LoadPendingMerge(a); err != nil || pm != nil {
		t.Fatalf("the first tree has %+v waiting, %v", pm, err)
	}
	if pm, err := LoadPendingMerge(w); err != nil || pm == nil {
		t.Fatalf("the second tree has %+v waiting, %v", pm, err)
	}
	if info, err := os.Stat(filepath.Join(w, ".git")); err != nil || info.IsDir() {
		t.Fatalf(".git of the second tree: %v, %v", info, err)
	}
	// Once its folder is gone, nobody has the branch.
	must(t, os.RemoveAll(w))
	_, err = SwitchBranch(a, "w")
	must(t, err)
	_, err = SwitchBranch(a, "main")
	must(t, err)
	must(t, DeleteBranch(a, "w"))
}

// onDisk is what git takes the disk of a repository for.
func onDisk(t *testing.T, root string) string {
	t.Helper()
	is := ""
	for _, setting := range [][2]string{{"filemode", "true"}, {"symlinks", "false"}, {"ignorecase", "false"}} {
		is += setting[0] + " " + realGit(t, root, "config", "--type=bool", "--default="+setting[1], "core."+setting[0])
	}
	return is
}

// Somebody goes on in a terminal in a repository that ArcMD began. Git has to
// know there what the disk can do.
func TestGitInARepositoryOfArcMD(t *testing.T) {
	dir := t.TempDir()
	root, other := filepath.Join(dir, "root"), filepath.Join(dir, "other")
	writeTestFile(t, root, "note.md", "one\n")
	must(t, Init(root))
	realGit(t, dir, "init", "-q", "-b", "main", other)
	if got, want := onDisk(t, root), onDisk(t, other); got != want {
		t.Fatalf("the disk is\n%s for a repository of git\n%s", got, want)
	}
	must(t, os.Rename(filepath.Join(root, "note.md"), filepath.Join(root, "Note.md")))
	writeTestFile(t, root, "Note.md", "one\ntwo\n")
	inGit(t, root, "renamed")
	if files := realGit(t, root, "ls-tree", "-r", "--name-only", "HEAD"); strings.Count(strings.ToLower(files), "note.md") != 1 {
		t.Fatalf("the note is committed twice: %s", files)
	}

	// A script comes from elsewhere, and a note is written.
	writeTestFile(t, other, "run.sh", "#!/bin/sh\n")
	writeTestFile(t, other, "note.md", "one\n")
	realGit(t, other, "add", "-A")
	realGit(t, other, "update-index", "--chmod=+x", "run.sh")
	realGit(t, other, "commit", "-qm", "script")
	space := filepath.Join(dir, "space")
	must(t, Init(space))
	must(t, SetRemote(space, "origin", other))
	pull(t, space)
	if is := realGit(t, space, "status", "--porcelain", "-uno"); is != "" {
		t.Fatalf("changed right after the pull: %s", is)
	}
	writeTestFile(t, space, "note.md", "two\n")
	realGit(t, space, "commit", "-qam", "note")
	if is := realGit(t, space, "ls-tree", "HEAD", "run.sh"); !strings.HasPrefix(is, "100755") {
		t.Fatalf("the script is now %s", is)
	}
}

// The first repositories that ArcMD made do not say what the disk can do. What
// the user has set there or for all of them stays.
func TestOldRepositoryLearnsAboutItsDisk(t *testing.T) {
	home := gitHome(t)
	dir := t.TempDir()
	root, other := filepath.Join(dir, "root"), filepath.Join(dir, "other")
	must(t, Init(root))
	realGit(t, dir, "init", "-q", other)
	const old = "# mine\n[user]\n\tname = Lin\n[core]\n\tbare = false\n[alias]\n\tst = status ; short\n"
	writeTestFile(t, root, ".git/config", old)
	_, err := Status(root)
	must(t, err)
	if got, want := onDisk(t, root), onDisk(t, other); got != want {
		t.Fatalf("the disk is\n%s for a repository of git\n%s", got, want)
	}
	now := readTestFile(t, root, ".git/config")
	for line := range strings.Lines(old) {
		if !strings.Contains(now, line) {
			t.Errorf("%q is gone from\n%s", line, now)
		}
	}
	if _, err = Status(root); err != nil || readTestFile(t, root, ".git/config") != now {
		t.Errorf("it was written again, %v:\n%s", err, readTestFile(t, root, ".git/config"))
	}

	writeTestFile(t, home, ".gitconfig", "[core]\n\tignoreCase = false\n")
	writeTestFile(t, root, ".git/config", "[core]\n\tbare = false\n\tsymlinks = true\n")
	_, err = Status(root)
	must(t, err)
	if now := readTestFile(t, root, ".git/config"); strings.Contains(now, "ignorecase") || strings.Contains(now, "symlinks = false") {
		t.Errorf("a setting of the user is another one:\n%s", now)
	}
	made := readTestFile(t, other, ".git/config")
	made = strings.ReplaceAll(made, "\tignorecase = true\n", "")
	writeTestFile(t, other, ".git/config", made)
	_, err = Status(other)
	must(t, err)
	if now := readTestFile(t, other, ".git/config"); now != made {
		t.Errorf("the configuration that git made is\n%s", now)
	}
}
