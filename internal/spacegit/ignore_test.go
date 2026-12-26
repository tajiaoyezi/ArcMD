package spacegit

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// What Git itself shows for these lists, with core.ignorecase as on Windows.
func TestIgnoreListsCountAsInGit(t *testing.T) {
	t.Parallel()
	files := []string{
		"a.md", "b.txt", "c.key", "#x.md", "build/a.md", "build/keep/a.md", "public/c.key", "sub/a.md", "sub/build/a.md",
		"sub/deep/b.txt", "trail .md", "x1.md", "xa.md", "日记.md", "node_modules/p/index.js", "node_modules/p/.gitignore",
	}
	for list, ignored := range map[string]string{
		"*\n!*/\n!*.md\n":                  "b.txt|c.key|public/c.key|sub/deep/b.txt|node_modules/p/.gitignore",
		"*.key\n!public/\n":                "c.key|public/c.key",
		"*.key\n!public/*.key\n":           "c.key",
		"build/\n!build/keep/\n":           "build/a.md|build/keep/a.md|sub/build/a.md",
		"/build/*\n!/build/keep/\n":        "build/a.md",
		"\ufeff*.KEY\r\n# b\r\nBuild\r\n":  "c.key|public/c.key|build/a.md|build/keep/a.md|sub/build/a.md",
		"x[!0-9].md\n\\#x.md\n":            "xa.md|#x.md",
		"x[[:digit:]].md\ntrail\\ .md  \n": "x1.md|trail .md",
		"sub/**/b.txt\n**/build\n日*\n":     "sub/deep/b.txt|build/a.md|build/keep/a.md|sub/build/a.md|日记.md",
		"sub/**\n!sub/a.md\na.md/\n[b\n":   "sub/build/a.md|sub/deep/b.txt",
		"node_modules/\n":                  "node_modules/p/index.js|node_modules/p/.gitignore",
		"sub/*.md\ns?b/deep\n!\n/\n":       "sub/a.md|sub/deep/b.txt",
	} {
		root := t.TempDir()
		must(t, Init(root))
		must(t, os.WriteFile(filepath.Join(root, ".git", "config"), []byte("[core]\n\tignorecase = true\n"), 0o644))
		writeTestFile(t, root, ".gitignore", list)
		var want []string
		for _, rel := range files {
			writeTestFile(t, root, rel, "!*.js\n")
			if !slices.Contains(strings.Split(ignored, "|"), rel) {
				want = append(want, rel)
			}
		}
		st, err := Status(root)
		must(t, err)
		var got []string
		for _, f := range st.Changes {
			if f.Path != ".gitignore" {
				got = append(got, f.Path)
			}
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%q: shows\n%q, not\n%q", list, got, want)
		}
	}
}

// A version from before a folder was ignored shows it as new. Whoever commits
// that to go on with the newest version still has the files.
func TestIgnoredFilesStayInTheFolder(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTestFile(t, root, "doc.md", "one\n")
	must(t, Init(root))
	first := headOf(t, root)
	writeTestFile(t, root, "sub/.gitignore", "private/\n")
	commitFile(t, root, "doc.md", "two\n", "Two")
	writeTestFile(t, root, "sub/private/diary.md", "my diary\n")
	_, _, err := RewindToCommit(root, first)
	must(t, err)
	commitFile(t, root, "idea.md", "idea\n", "Idea")
	switchTo(t, root, "main")
	files := readAll(t, root)
	if files["sub/private/diary.md"] != "my diary\n" {
		t.Errorf("the diary is gone: %q", files)
	}
	if _, ok := files["idea.md"]; ok {
		t.Error("the idea belongs to the other version")
	}
	if st, err := Status(root); err != nil || len(st.Changes) > 0 {
		t.Errorf("status: %+v, %v", st.Changes, err)
	}
}

// Windows and Linux keep folders on a disk that nobody may look into.
func TestFolderThatNobodyMayRead(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "doc.md", "one\n")
	writeTestFile(t, root, "known/a.md", "a\n")
	must(t, Init(root))
	writeTestFile(t, root, "System Volume Information/a.md", "a\n")
	shut := func(rel string) {
		t.Helper()
		dir := filepath.Join(root, rel)
		if runtime.GOOS == "windows" {
			who := os.Getenv("USERNAME")
			if out, err := exec.Command("icacls", dir, "/deny", who+":(RD)").CombinedOutput(); err != nil {
				t.Skipf("icacls: %v, %s", err, out)
			}
			t.Cleanup(func() { _ = exec.Command("icacls", dir, "/remove:d", who).Run() })
		} else {
			must(t, os.Chmod(dir, 0))
			t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		}
		if _, err := os.ReadDir(dir); err == nil {
			t.Skip("this user may read everything")
		}
	}
	shut("System Volume Information")
	writeTestFile(t, root, "doc.md", "two\n")
	c, err := CommitAll(root, "Two", "", "Alice", "a@e.com")
	must(t, err)
	if files := filesAt(t, root, c.Hash); files["doc.md"] != "two\n" || files["known/a.md"] != "a\n" {
		t.Errorf("committed %q", files)
	}
	// The files of this one would seem deleted.
	shut("known")
	if st, err := Status(root); err == nil {
		t.Errorf("status: %+v", st.Changes)
	}
}

// Word and Excel keep such a file beside a document that is open in them.
func TestOwnerFilesOfOfficeAreNoChanges(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTestFile(t, root, "doc.md", "one\n")
	must(t, Init(root))
	for _, rel := range []string{"~$临时.docx", "sub/~$plan.xlsx", "~$note.md", "report.docx"} {
		writeTestFile(t, root, rel, "x")
	}
	st, err := Status(root)
	must(t, err)
	var got []string
	for _, f := range st.Changes {
		got = append(got, f.Path)
	}
	slices.Sort(got)
	if want := []string{"report.docx", "~$note.md"}; !slices.Equal(got, want) {
		t.Fatalf("shows %q, not %q", got, want)
	}
	_, err = CommitAll(root, "All", "", "", "")
	must(t, err)
	for rel := range filesAt(t, root, headOf(t, root)) {
		if strings.HasSuffix(rel, "临时.docx") || strings.HasSuffix(rel, "plan.xlsx") {
			t.Errorf("the commit has %q", rel)
		}
	}
}
