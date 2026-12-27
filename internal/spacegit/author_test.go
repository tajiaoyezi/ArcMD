package spacegit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
)

// Whoever runs the tests has settings of their own for Git.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "arcmd-git-home")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	os.Unsetenv("XDG_CONFIG_HOME")
	// Git packs a repository in the background after it fetched or was pushed
	// to. That takes away objects a test reads, and adds some to a folder the
	// test removes, so git is to end only when it is done with that.
	os.Setenv("GIT_CONFIG_COUNT", "1")
	os.Setenv("GIT_CONFIG_KEY_0", "maintenance.autoDetach")
	os.Setenv("GIT_CONFIG_VALUE_0", "false")
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// gitHome gives the test a user who has set nothing for Git, and returns the
// folder to set it in.
func gitHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	return home
}

func authorOf(root string) string {
	name, email := Author(root)
	return name + " <" + email + ">"
}

// Commits get the name the user has set for Git, except where the repository
// has one.
func TestAuthorOfTheUser(t *testing.T) {
	home := gitHome(t)
	root := t.TempDir()
	must(t, Init(root))
	is := func(want string) {
		t.Helper()
		if got := authorOf(root); got != want {
			t.Fatalf("author %s, want %s", got, want)
		}
	}
	is("ArcMD <arcmd@local>")
	writeTestFile(t, home, ".config/git/config", "[user]\n\tname = Config\n\temail = config@e.com\n")
	is("Config <config@e.com>")
	writeTestFile(t, home, ".gitconfig", "[User]\n\tName = \"Lin Xia\" ; me\n\temail =\n")
	is("Lin Xia <config@e.com>")
	writeTestFile(t, home, "xdg/git/config", "[user]\n\temail = xdg@e.com\n")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	is("Lin Xia <xdg@e.com>")

	must(t, SetAuthor(root, "", "own@e.com"))
	is("Lin Xia <own@e.com>")
	if name, email := OwnAuthor(root); name != "" || email != "own@e.com" {
		t.Fatalf("the repository has %q, %q", name, email)
	}
	if name, email := UserAuthor(root); name != "Lin Xia" || email != "xdg@e.com" {
		t.Fatalf("the user has %q, %q", name, email)
	}
	must(t, SetAuthor(root, "Own", ""))
	is("Own <xdg@e.com>")
	must(t, SetAuthor(root, "", ""))
	is("Lin Xia <xdg@e.com>")
	if raw := readTestFile(t, root, ".git/config"); strings.Contains(raw, "name") || strings.Contains(raw, "email") {
		t.Fatalf("other Git programs find\n%s", raw)
	}

	// What cannot be read says nothing.
	writeTestFile(t, home, ".gitconfig", "[user\nname = Broken\n")
	is("ArcMD <xdg@e.com>")
}

// Every kind of commit has the name, the first one too.
func TestCommitsOfTheUser(t *testing.T) {
	home := gitHome(t)
	writeTestFile(t, home, ".gitconfig", "[user]\n\tname = Lin Xia\n\temail = lin@e.com\n")
	made := func(root, title string) {
		t.Helper()
		repo, err := openRepo(root)
		must(t, err)
		c, err := repo.CommitObject(plumbing.NewHash(headOf(t, root)))
		must(t, err)
		if by := c.Author.Name + " <" + c.Author.Email + ">"; by != "Lin Xia <lin@e.com>" || c.Committer.Name != c.Author.Name || !strings.HasPrefix(c.Message, title) {
			t.Fatalf("%q is by %s", c.Message, by)
		}
	}
	a, b := remotePair(t)
	made(a, "初始提交")
	writeTestFile(t, a, "here.md", "here\n")
	_, err := CommitAll(a, "Here", "", "", "")
	must(t, err)
	made(a, "Here")
	commitFile(t, b, "there.md", "there\n", "There")
	push(t, b)
	if res := pull(t, a); !res.AutoMerged {
		t.Fatalf("pulled %+v", res)
	}
	made(a, "Merge")
	must(t, LogActivity(a, Activity{Kind: ActivityPush}))
	if log := ReadActivity(a); len(log) != 1 || log[0].Author != "Lin Xia" {
		t.Fatalf("log: %+v", log)
	}
}

// Many commit to the repositories of their work under another name than their
// own, and tell Git so with a condition.
func TestAuthorOfAFolder(t *testing.T) {
	home := gitHome(t)
	root := filepath.Join(home, "work", "notes")
	must(t, Init(root))
	must(t, SetRemote(root, "", "git@example.invalid:firm/notes.git"))
	must(t, CreateBranch(root, "feat/one"))
	writeTestFile(t, home, "settings/work", "[user]\n\temail = me@firm.com\n")
	for when, holds := range map[string]bool{
		"gitdir:~/work/":           true,
		"gitdir:~/work":            false,
		"gitdir:~/work/notes/.git": true,
		"gitdir:~/work/*/.git":     true,
		"gitdir:~/*/.git":          false,
		"gitdir:~/other/":          false,
		"gitdir:./work/":           true,
		"gitdir:work/":             true,
		"gitdir:notes/":            true,
		"gitdir:ork/":              false,
		"gitdir:WORK/":             false,
		"gitdir/i:WORK/":           true,
		"gitdir:" + filepath.ToSlash(home) + "/work/": true,
		"onbranch:feat/":    true,
		"onbranch:feat/one": true,
		"onbranch:feat":     false,
		"onbranch:main":     false,
		"hasconfig:remote.*.url:git@example.invalid:firm/**": true,
		"hasconfig:remote.*.url:git@example.invalid:me/**":   false,
		"hasconfig:git@example.invalid:firm/**":              false,
		"another:work/":                                      false,
	} {
		writeTestFile(t, home, ".gitconfig", "[user]\n\tname = Me\n\temail = me@home.com\n[includeIf \""+when+"\"]\n\tpath = settings/work\n")
		want := "Me <me@home.com>"
		if holds {
			want = "Me <me@firm.com>"
		}
		if got := authorOf(root); got != want {
			t.Errorf("%s: author %s, want %s", when, got, want)
		}
	}

	// The later one counts of what has the same name, wherever it stands.
	in := "[includeIf \"gitdir:~/work/\"]\n\tpath = settings/work\n"
	me := "[user]\n\tname = Me\n\temail = me@home.com\n"
	for text, want := range map[string]string{
		in + me:      "Me <me@home.com>",
		in + me + in: "Me <me@firm.com>",
		me + in + "[user]\n\temail = me@home.com\n":                               "Me <me@home.com>",
		"[includeIf \"gitdir:~/other/\"]\n\tpath = gone\n" + me + in:              "Me <me@firm.com>",
		"[include]\n\tpath = gone\n" + me + "[include]\n\tpath = settings/work\n": "Me <me@firm.com>",
	} {
		writeTestFile(t, home, ".gitconfig", text)
		if got := authorOf(root); got != want {
			t.Errorf("author %s, want %s, with\n%s", got, want, text)
		}
	}

	// A file always included, which includes itself.
	writeTestFile(t, home, ".gitconfig", "[include]\n\tpath = ~/settings/me\n")
	writeTestFile(t, home, "settings/me", "[user]\n\tname = Included\n[include]\n\tpath = me\n\tpath = gone\n\tpath = work\n")
	if got := authorOf(root); got != "Included <me@firm.com>" {
		t.Errorf("author %s", got)
	}
}
