package plugin

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
)

func TestIsSyncPath(t *testing.T) {
	allowed := []string{
		"Welcome.md",
		"Notes/Ideas.markdown",
		"Docs/post.mdx",
		"Old/legacy.arcmd",
		"Board.excalidraw.svg",
		"Sketch.excalidraw",
		"Report.pdf",
		"Papers/Spec.pdf",
		"Page.html",
		"Docs/guide.htm",
		"Books/handbook.epub",
		"assets/image.png",
		"Notes/assets/diagram.webp",
		"Notes/assets/custom.bin",
		"images/photo.jpg",
		".arcmd/templates/Weekly.md",
		".arcmd/templates/sub/Meeting.arcmd",
		".arcmd/templates/assets/logo.png",
	}
	for _, p := range allowed {
		if !IsSyncPath(p) {
			t.Errorf("IsSyncPath(%q) = false, want true", p)
		}
	}

	blocked := []string{
		"",
		".",
		"..",
		"/abs/path.md",
		"../escape.md",
		"Notes/../escape.md",
		`Notes\win.md`,
		"Notes//double.md",
		"Notes/",
		".DS_Store",
		"Notes/.DS_Store",
		".atomic-123.tmp",
		".git/config",
		".git/HEAD",
		"node_modules/pkg/README.md",
		"Notes/node_modules/a.md",
		".arcmd",
		".arcmd/templates",
		".arcmd/templates/.DS_Store",
		".arcmd/history/Welcome.md/20261119.md",
		".arcmd/history/labels.json",
		"Export.docx",
		"Notes/archive.zip",
	}
	for _, p := range blocked {
		if IsSyncPath(p) {
			t.Errorf("IsSyncPath(%q) = true, want false", p)
		}
	}
}

func TestFolderSpacesOperations(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.md")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	mustWrite := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("Welcome.md", []byte("# Welcome\n"))
	mustWrite("Notes/Ideas.md", []byte("# Ideas\n"))
	mustWrite("assets/pic.png", []byte{0x89, 'P', 'N', 'G'})
	mustWrite(".arcmd/templates/Daily.md", []byte("# {{date}}\n"))
	mustWrite(".arcmd/history/Welcome.md/20261119-000000.000.md", []byte("old"))
	mustWrite(".git/HEAD", []byte("ref: refs/heads/main\n"))
	mustWrite(".DS_Store", []byte("junk"))
	mustWrite("node_modules/readme.md", []byte("skip"))
	if err := os.Symlink(outsideFile, filepath.Join(root, "escape.md")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	var trashed []string
	dirty := map[SpaceFileKey]bool{
		{SpaceID: "sp1", Path: "Notes/Ideas.md"}: true,
	}
	fs := NewFolderSpaces(
		[]SpaceSnapshot{{ID: "sp1", Name: "Personal", Root: root}},
		dirty,
		func(spaceID, spaceName, spRoot, rel string) error {
			trashed = append(trashed, spaceID+":"+rel)
			return os.Remove(filepath.Join(spRoot, filepath.FromSlash(rel)))
		},
	)
	fixedNow := time.Date(2026, 11, 19, 10, 30, 0, 0, time.Local)
	fs.now = func() time.Time { return fixedNow }

	files, err := fs.ListFiles("sp1")
	if err != nil {
		t.Fatal(err)
	}
	var gotPaths []string
	var sawDirty bool
	for _, f := range files {
		gotPaths = append(gotPaths, f.Path)
		if f.Path == "Notes/Ideas.md" && f.Dirty {
			sawDirty = true
		}
	}
	wantPaths := []string{
		".arcmd/templates/Daily.md",
		"Notes/Ideas.md",
		"Welcome.md",
		"assets/pic.png",
	}
	if strings.Join(gotPaths, ",") != strings.Join(wantPaths, ",") {
		t.Fatalf("ListFiles = %v, want %v", gotPaths, wantPaths)
	}
	if !sawDirty {
		t.Fatal("dirty flag missing on Notes/Ideas.md")
	}

	// Reading symlink escape or history must be rejected.
	if _, _, err := fs.ReadFile("sp1", "escape.md"); err == nil {
		t.Fatal("symlink file read succeeded")
	}
	if _, _, err := fs.ReadFile("sp1", ".arcmd/history/Welcome.md/20261119-000000.000.md"); err == nil {
		t.Fatal("history file read succeeded")
	}

	// Optimistic concurrency on WriteFile.
	b, meta, err := fs.ReadFile("sp1", "Welcome.md")
	if err != nil || string(b) != "# Welcome\n" || meta.SHA256 == "" {
		t.Fatalf("ReadFile = %q, %+v, %v", b, meta, err)
	}
	if _, err := fs.WriteFile("sp1", "Welcome.md", []byte("bad"), "deadbeef", 0); err == nil {
		t.Fatal("WriteFile succeeded with wrong expectedSHA256")
	} else {
		var se *SpaceError
		if !errors.As(err, &se) || se.Code != CodeConflict {
			t.Fatalf("expected conflict error, got %v", err)
		}
	}
	if _, err := fs.WriteFile("sp1", "Notes/Ideas.md", []byte("new"), "", 0); err == nil {
		t.Fatal("WriteFile overwrote dirty open document")
	} else {
		var se *SpaceError
		if !errors.As(err, &se) || se.Code != CodeDirty {
			t.Fatalf("expected dirty error, got %v", err)
		}
	}

	sum := sha256.Sum256(b)
	fs.Hold("sp1", "Welcome.md", true)
	if _, err := fs.WriteFile("sp1", "Welcome.md", []byte("# Welcome v2\n"), hex.EncodeToString(sum[:]), 0); err == nil {
		t.Fatal("WriteFile overwrote a file that is held")
	}
	fs.Hold("sp1", "Welcome.md", false)
	mt := time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC).UnixNano()
	updated, err := fs.WriteFile("sp1", "Welcome.md", []byte("# Welcome v2\n"), hex.EncodeToString(sum[:]), mt)
	if err != nil {
		t.Fatal(err)
	}
	if updated.ModTimeUnixNano != mt {
		t.Errorf("ModTime = %d, want %d", updated.ModTimeUnixNano, mt)
	}

	// WriteConflict creates numbered non-overwriting copies.
	c1, err := fs.WriteConflict("sp1", "Welcome.md", []byte("remote 1"))
	if err != nil {
		t.Fatal(err)
	}
	if c1.Path != "Welcome (冲突副本 2026-11-19 1030).md" {
		t.Fatalf("conflict 1 path = %q", c1.Path)
	}
	c2, err := fs.WriteConflict("sp1", "Welcome.md", []byte("remote 2"))
	if err != nil {
		t.Fatal(err)
	}
	if c2.Path != "Welcome (冲突副本 2026-11-19 1030)-2.md" {
		t.Fatalf("conflict 2 path = %q", c2.Path)
	}

	// DeleteFile uses TrashFunc and verifies expectedSHA256.
	if err := fs.DeleteFile("sp1", "Welcome.md", "wrong"); err == nil {
		t.Fatal("DeleteFile succeeded with wrong SHA")
	}
	if err := fs.DeleteFile("sp1", "Welcome.md", updated.SHA256); err != nil {
		t.Fatal(err)
	}
	if len(trashed) != 1 || trashed[0] != "sp1:Welcome.md" {
		t.Fatalf("trashed = %v", trashed)
	}
	if len(fs.Touched()) == 0 {
		t.Fatal("Touched() is empty")
	}
}

func TestIsSyncPathInAndCustomAttachmentsDir(t *testing.T) {
	if !IsSyncPathIn("attachments/clip.bin", "attachments") ||
		!IsSyncPathIn("Notes/attachments/clip.bin", "attachments") ||
		!IsSyncPathIn("Files/Media/clip.mp4", "Files/Media") ||
		!IsSyncPathIn("Files/Media/2026/clip.mp4", "Files/Media/") ||
		!IsSyncPathIn(".arcmd/templates/attachments/clip.bin", "attachments") ||
		!IsSyncPath("Notes/周报.assets/diagram.png") ||
		!IsSyncPath("Notes/周报.assets/embed.pdf") {
		t.Fatal("IsSyncPathIn rejected valid custom or per-document .assets paths")
	}
	if IsSyncPathIn("Notes/archive.zip", "") ||
		IsSyncPathIn("Notes/archive.zip", ".") ||
		IsSyncPath("Notes/.assets/secret.png") ||
		IsSyncPathIn("attachments/.DS_Store", "attachments") ||
		IsSyncPathIn("Notes/archive.zip", "../escape") {
		t.Fatal("IsSyncPathIn accepted disallowed or unsafe paths")
	}

	root := t.TempDir()
	full := filepath.Join(root, "Files", "Media", "demo.mp4")
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "outside.zip"), []byte("zip"), 0o644); err != nil {
		t.Fatal(err)
	}

	fs := NewFolderSpaces([]SpaceSnapshot{{
		ID:             "sp1",
		Name:           "MediaSpace",
		Root:           root,
		AttachmentsDir: "Files/Media",
	}, {
		ID:   "sp2",
		Name: "FallbackSpace",
		Root: root,
	}}, nil, func(_, _, spRoot, rel string) error {
		return os.Remove(filepath.Join(spRoot, filepath.FromSlash(rel)))
	})
	fs.AttachmentsDir = "attachments"

	spaces := fs.ListSpaces()
	if len(spaces) != 2 || spaces[0].AttachmentsDir != "Files/Media" || spaces[1].AttachmentsDir != "attachments" {
		t.Fatalf("ListSpaces AttachmentsDir = %+v", spaces)
	}

	list, err := fs.ListFiles("sp1")
	if err != nil || len(list) != 1 || list[0].Path != "Files/Media/demo.mp4" {
		t.Fatalf("ListFiles with AttachmentsDir = %+v, %v", list, err)
	}
	data, meta, err := fs.ReadFile("sp1", "Files/Media/demo.mp4")
	if err != nil || string(data) != "video" || meta.SHA256 == "" {
		t.Fatalf("ReadFile with AttachmentsDir = %q, %+v, %v", data, meta, err)
	}
	if _, err := fs.WriteFile("sp1", "Files/Media/new.bin", []byte("bin"), "", 0); err != nil {
		t.Fatalf("WriteFile in AttachmentsDir failed: %v", err)
	}
	if err := fs.DeleteFile("sp1", "Files/Media/demo.mp4", meta.SHA256); err != nil {
		t.Fatalf("DeleteFile in AttachmentsDir failed: %v", err)
	}
}

// ArcMD may save the file that the sync deletes. A save before the sync looks
// at the file keeps it. One after that is refused, so that what goes to the
// trash is what the sync has seen. The trash works on the window's thread,
// which may be waiting for its turn to save.
func TestDeleteFileTakesTurns(t *testing.T) {
	root := t.TempDir()
	full := filepath.Join(root, "Note.md")
	save := func(text string) error {
		defer fsutil.Exclusive()()
		return fsutil.WriteFileAtomic(full, []byte(text), 0o644)
	}
	var late error
	var trashed string
	spaces := NewFolderSpaces([]SpaceSnapshot{{ID: "sp1", Name: "Personal", Root: root}}, nil, func(_, _, _, _ string) error {
		late = save("saved late")
		text, err := os.ReadFile(full)
		trashed = string(text)
		return errors.Join(err, os.Remove(full))
	})
	known := sha256Hex([]byte("old"))

	if err := save("old"); err != nil {
		t.Fatal(err)
	}
	done := fsutil.Exclusive()
	deleted := make(chan error, 1)
	go func() { deleted <- spaces.DeleteFile("sp1", "Note.md", known) }()
	err := fsutil.WriteFileAtomic(full, []byte("saved first"), 0o644)
	done()
	var refused *SpaceError
	if gone := <-deleted; err != nil || !errors.As(gone, &refused) || refused.Code != CodeConflict {
		t.Fatalf("a file that was just saved is deleted: %v, %v", gone, err)
	}

	if err := save("old"); err != nil {
		t.Fatal(err)
	}
	if err := spaces.DeleteFile("sp1", "Note.md", known); err != nil {
		t.Fatal(err)
	}
	if late == nil || trashed != "old" {
		t.Fatalf("the trash has %q, and the save said %v", trashed, late)
	}
	if err := save("again"); err != nil {
		t.Fatal(err)
	}
}

// linkFolder makes a link at that leads to the folder to.
func linkFolder(t *testing.T, at, to string) {
	t.Helper()
	if err := os.Symlink(to, at); err == nil {
		return
	} else if runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", at, to).CombinedOutput(); err != nil {
		t.Skipf("no links here: %s", out)
	}
}

func TestFolderSpacesOfALink(t *testing.T) {
	dir := t.TempDir()
	at, link := filepath.Join(dir, "real"), filepath.Join(dir, "link")
	if err := os.MkdirAll(filepath.Join(at, "Notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(at, "Notes", "a.md"), []byte("# A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkFolder(t, link, at)
	files, err := NewFolderSpaces([]SpaceSnapshot{{ID: "sp1", Root: link}}, nil, nil).ListFiles("sp1")
	if err != nil || len(files) != 1 || files[0].Path != "Notes/a.md" {
		t.Errorf("a space whose folder is a link has %+v, %v", files, err)
	}
	if _, err := NewFolderSpaces([]SpaceSnapshot{{ID: "sp1", Root: filepath.Join(at, "Notes", "a.md")}}, nil, nil).ListFiles("sp1"); err == nil {
		t.Error("a file is taken for a folder without files")
	}
}

// What was synced stays so when the space keeps its attachments elsewhere now,
// for the sync would delete it.
func TestFolderSpacesKeepWhatWasSynced(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"a.md", "files/report.docx", "files/other.docx", ".git/config"} {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(rel), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	was := map[string]bool{"a.md": true, "files/report.docx": true, ".git/config": true, "../outside.docx": true}
	fs := NewFolderSpaces([]SpaceSnapshot{{ID: "sp1", Root: root, AttachmentsDir: "media", LastSynced: func() (map[string]bool, error) { return was, nil }}}, nil, nil)
	files, err := fs.ListFiles("sp1")
	if err != nil || len(files) != 2 || files[0].Path != "a.md" || files[1].Path != "files/report.docx" {
		t.Errorf("lists %+v, %v", files, err)
	}
	if b, _, err := fs.ReadFile("sp1", "files/report.docx"); err != nil || string(b) != "files/report.docx" {
		t.Errorf("reads %q, %v", b, err)
	}
	for _, rel := range []string{"files/other.docx", ".git/config", "../outside.docx"} {
		if _, _, err := fs.ReadFile("sp1", rel); err == nil {
			t.Errorf("reads %q", rel)
		}
	}

	gone := errors.New("another folder")
	fs = NewFolderSpaces([]SpaceSnapshot{{ID: "sp1", Root: root, LastSynced: func() (map[string]bool, error) { return nil, gone }}}, nil, nil)
	if files, err := fs.ListFiles("sp1"); !errors.Is(err, gone) {
		t.Errorf("lists %+v, %v", files, err)
	}
}

// Files in a folder that cannot be read are not deleted.
func TestFolderSpacesOfAFolderNobodyMayRead(t *testing.T) {
	root := t.TempDir()
	shut := filepath.Join(root, "shut")
	if err := os.MkdirAll(shut, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("# A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shut, "b.md"), []byte("# B\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		deny := func(args ...string) error { return exec.Command("icacls", append([]string{shut}, args...)...).Run() }
		if err := deny("/deny", "*S-1-1-0:(RD)"); err != nil {
			t.Skip(err)
		}
		defer deny("/remove:d", "*S-1-1-0")
	} else {
		if err := os.Chmod(shut, 0); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(shut, 0o755)
	}
	if _, err := os.ReadDir(shut); err == nil {
		t.Skip("everything can be read here")
	}
	for _, c := range []struct {
		was  map[string]bool
		fail bool
	}{{map[string]bool{"a.md": true}, false}, {map[string]bool{"a.md": true, "shut/b.md": true}, true}} {
		fs := NewFolderSpaces([]SpaceSnapshot{{ID: "sp1", Root: root, LastSynced: func() (map[string]bool, error) { return c.was, nil }}}, nil, nil)
		if files, err := fs.ListFiles("sp1"); (err != nil) != c.fail {
			t.Errorf("after %v it lists %+v, %v", c.was, files, err)
		}
	}
}

// A link is not followed. What was synced and is a link now, or is behind one,
// was not deleted.
func TestFolderSpacesOfALinkInASpace(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("# A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkFolder(t, filepath.Join(root, "shared"), t.TempDir())
	linkFolder(t, filepath.Join(root, "b.md"), t.TempDir())
	for _, c := range []struct {
		was  []string
		link string // what the user is told about
	}{{[]string{"a.md"}, ""}, {[]string{"a.md", "shared2/c.md"}, ""}, {[]string{"a.md", "shared/c.md"}, "shared"}, {[]string{"b.md"}, "b.md"}} {
		was := map[string]bool{}
		for _, rel := range c.was {
			was[rel] = true
		}
		fs := NewFolderSpaces([]SpaceSnapshot{{ID: "sp1", Root: root, LastSynced: func() (map[string]bool, error) { return was, nil }}}, nil, nil)
		files, err := fs.ListFiles("sp1")
		if c.link == "" && (err != nil || len(files) != 1) || c.link != "" && (err == nil || !strings.Contains(err.Error(), "「"+c.link+"」")) {
			t.Errorf("after %q it lists %+v, %v", c.was, files, err)
		}
	}
}

// Windows does not let everything open a folder with the name of a device.
func TestFolderSpacesOfAFolderNamedLikeADevice(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "aux", "con"), 0o755); err != nil {
		t.Skip(err)
	}
	if err := os.WriteFile(filepath.Join(root, "aux", "con", "a.md"), []byte("# A\n"), 0o644); err != nil {
		t.Skip(err)
	}
	files, err := NewFolderSpaces([]SpaceSnapshot{{ID: "sp1", Root: root}}, nil, nil).ListFiles("sp1")
	if err != nil || len(files) != 1 || files[0].Path != "aux/con/a.md" {
		t.Errorf("lists %+v, %v", files, err)
	}
}

// The folder of a space goes away while a command runs. Nothing makes it again,
// and nobody hears that its files are gone.
func TestFolderSpacesWhoseFolderGoesAway(t *testing.T) {
	root := filepath.Join(t.TempDir(), "space")
	elsewhere := errors.New("elsewhere")
	var same error
	trash := func(_, _, spRoot, rel string) error { return os.Remove(filepath.Join(spRoot, rel)) }
	fs := NewFolderSpaces([]SpaceSnapshot{{ID: "sp1", Root: root, Same: func() error { return same }}}, nil, trash)
	try := func(why string) {
		t.Helper()
		for what, err := range map[string]error{
			"lists":   func() error { _, err := fs.ListFiles("sp1"); return err }(),
			"reads":   func() error { _, _, err := fs.ReadFile("sp1", "a.md"); return err }(),
			"writes":  func() error { _, err := fs.WriteFile("sp1", "b.md", []byte("b"), "", 0); return err }(),
			"copies":  func() error { _, err := fs.WriteConflict("sp1", "a.md", []byte("b")); return err }(),
			"deletes": fs.DeleteFile("sp1", "a.md", ""),
		} {
			var told *SpaceError
			if err == nil || errors.As(err, &told) || same != nil && !errors.Is(err, same) {
				t.Errorf("%s: it %s with %v", why, what, err)
			}
		}
	}
	try("no folder")
	if _, err := os.Stat(root); err == nil {
		t.Fatal("the folder is there again")
	}
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.WriteFile("sp1", "b.md", []byte("b"), "", 0); err != nil || fs.Moved() != nil {
		t.Fatalf("%v, moved: %v", err, fs.Moved())
	}
	same = elsewhere
	try("another folder")
	if !errors.Is(fs.Moved(), elsewhere) {
		t.Errorf("moved: %v", fs.Moved())
	}
	if files, _ := os.ReadDir(root); len(files) != 2 {
		t.Errorf("the other folder has %v", files)
	}
}

// TestWriteConflictTellsOfTheCopy checks what is told of the copies, by the name
// each has at last, and that nothing is of one that could not be made.
func TestWriteConflictTellsOfTheCopy(t *testing.T) {
	root := t.TempDir()
	var told [][2]string
	fs := NewFolderSpaces([]SpaceSnapshot{{ID: "sp1", Root: root, Copied: func(rel, copied string) { told = append(told, [2]string{rel, copied}) }}}, nil, nil)
	var want [][2]string
	for range 2 {
		made, err := fs.WriteConflict("sp1", "Notes/Tasks.db.md", []byte("theirs"))
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, [2]string{"Notes/Tasks.db.md", made.Path})
	}
	if _, err := fs.WriteConflict("sp1", "../Tasks.db.md", []byte("theirs")); err == nil {
		t.Fatal("it wrote outside the space")
	}
	if !slices.Equal(told, want) || want[0] == want[1] {
		t.Fatalf("told %q, want %q", told, want)
	}
}
