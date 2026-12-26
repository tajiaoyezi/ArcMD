// Package spacegit provides pure-Go Git repository management backed by
// go-git/v5 with zero cgo and zero UI dependencies.
package spacegit

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/go-git/go-billy/v5"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	format "github.com/go-git/go-git/v5/plumbing/format/config"
	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/filesystem/dotgit"
)

var (
	repoLocksMu sync.Mutex
	repoLocks   = map[string]*sync.Mutex{}
)

func lockRepo(root string) func() {
	mu := repoLock(root)
	mu.Lock()
	return mu.Unlock
}

func repoLock(root string) *sync.Mutex {
	key := filepath.Clean(root)
	repoLocksMu.Lock()
	defer repoLocksMu.Unlock()
	mu, ok := repoLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		repoLocks[key] = mu
	}
	return mu
}

// Working reports whether something reads or changes the repository right now.
// What waits for the network does not count.
func Working(root string) bool {
	mu := repoLock(root)
	if mu.TryLock() {
		mu.Unlock()
		return false
	}
	return true
}

// resolveRepoPath returns where the document rel is on the disk. Git's folder
// and those of ArcMD have none.
func resolveRepoPath(root, rel string) (string, error) {
	if isIgnoredPath(rel) {
		return "", fmt.Errorf("refusing internal path %q", rel)
	}
	return treePath(root, rel)
}

const (
	defaultBranch      = "main"
	defaultAuthorName  = "ArcMD"
	defaultAuthorEmail = "arcmd@local"
)

// defaultGitignoreEntries are appended idempotently when initializing a Space repo.
var defaultGitignoreEntries = []string{
	".arcmd/",
	".DS_Store",
}

// IsRepo reports whether root itself is a Git repository (it does not walk parent directories).
func IsRepo(root string) bool {
	if root == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(root, ".git"))
	return err == nil && (info.IsDir() || info.Mode().IsRegular())
}

// ErrNotSupported is returned for a repository that needs what go-git does not
// know, as one does that `git sparse-checkout` or `git clone --filter` set up.
var ErrNotSupported = errors.New("this repository needs what ArcMD does not support")

// ErrBrokenBranch is returned when the file of a branch names no commit, as
// after a power cut.
var ErrBrokenBranch = dotgit.ErrEmptyRefFile

// openRepo opens the repository strictly at root without upward discovery.
func openRepo(root string) (*git.Repository, error) {
	repo, err := openConfig(root)
	if err != nil {
		return nil, err
	}
	head, err := repo.Reference(plumbing.HEAD, false)
	if err != nil {
		return nil, err
	}
	if head.Type() == plumbing.HashReference {
		if head.Hash().IsZero() {
			return nil, ErrBrokenBranch
		}
		return repo, nil
	}
	// go-git takes a file it cannot read for a branch without a commit, or goes
	// back to an older one.
	at := filepath.Join(commonDir(root), filepath.FromSlash(head.Target().String()))
	if info, err := os.Stat(at); err != nil || info.IsDir() {
		return repo, nil
	}
	raw, err := os.ReadFile(at)
	if err != nil {
		return nil, err
	}
	if is := strings.TrimSpace(string(raw)); !plumbing.IsHash(is) && !strings.HasPrefix(is, "ref:") {
		return nil, ErrBrokenBranch
	}
	return repo, nil
}

// openConfig opens it for what is configured alone.
func openConfig(root string) (*git.Repository, error) {
	if root == "" {
		return nil, errors.New("empty repository root")
	}
	repo, err := git.PlainOpenWithOptions(root, &git.PlainOpenOptions{
		DetectDotGit:          false,
		EnableDotGitCommonDir: true,
	})
	if errors.Is(err, git.ErrUnsupportedExtensionRepositoryFormatVersion) || errors.Is(err, git.ErrUnknownExtension) {
		err = fmt.Errorf("%w: %w", ErrNotSupported, err)
	}
	return repo, err
}

// openTree opens the repository at root with its documents.
func openTree(root string) (*git.Repository, *git.Worktree, error) {
	repo, err := openRepo(root)
	if err != nil {
		return nil, nil, err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return nil, nil, err
	}
	rules := rulesOf(root, repo, func(rel string) []byte {
		raw, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		return raw
	})
	wt.Filesystem = &treeFiles{Filesystem: wt.Filesystem, repo: repo, rules: rules}
	wt.Excludes = []gitignore.Pattern{rules}
	return repo, wt, nil
}

// rulesOf are the rules of the user for the repository at root, and of the
// lists that read has.
func rulesOf(root string, repo *git.Repository, read func(rel string) []byte) *ignoreRules {
	var user []byte
	for _, file := range []string{userFile(root, "core.excludesfile", "ignore"), filepath.Join(commonDir(root), "info", "exclude")} {
		raw, _ := os.ReadFile(file)
		user = slices.Concat(user, bytes.TrimPrefix(raw, []byte("\ufeff")), lf)
	}
	cfg, err := repo.Config()
	fold := err == nil && strings.EqualFold(cfg.Raw.Section("core").Option("ignorecase"), "true")
	return newIgnoreRules(user, fold, read)
}

// treeFiles are the documents for go-git, which looks into every folder.
type treeFiles struct {
	billy.Filesystem
	repo    *git.Repository
	rules   *ignoreRules
	holding map[string]bool // the folders with files that Git has
}

// ReadDir leaves out what is ignored in whole, and folders that nobody may look
// into, such as those Windows and Linux keep on a disk. Files that Git has in
// them would seem deleted.
func (t *treeFiles) ReadDir(name string) ([]os.FileInfo, error) {
	rel := filepath.ToSlash(filepath.Clean(name))
	if rel == "." || rel == "/" { // a new look at all of them
		t.holding = nil
		t.rules.forget()
		return t.Filesystem.ReadDir(name)
	}
	if t.rules.ignored(rel, true) && !t.holds(rel) {
		return nil, nil
	}
	infos, err := t.Filesystem.ReadDir(name)
	if errors.Is(err, fs.ErrPermission) && !t.holds(rel) {
		return nil, nil
	}
	return infos, err
}

func (t *treeFiles) holds(folder string) bool {
	if t.holding == nil {
		idx, err := t.repo.Storer.Index()
		if err != nil {
			return true
		}
		t.holding = map[string]bool{}
		for _, e := range idx.Entries {
			for in := path.Dir(e.Name); in != "." && !t.holding[in]; in = path.Dir(in) {
				t.holding[in] = true
			}
		}
	}
	return t.holding[folder]
}

// userFile returns the file for all repositories of the user that a setting of
// Git names for the one at root, or else the one called name.
func userFile(root, setting, name string) string {
	file := ""
	set := func(key, value string) {
		if key == setting {
			file = value
		}
	}
	userSettings(root, set)
	readSettings(root, filepath.Join(commonDir(root), "config"), 0, set)
	if file != "" {
		return under(root, ExpandHomePath(file))
	}
	return filepath.Join(cmp.Or(os.Getenv("XDG_CONFIG_HOME"), ExpandHomePath("~/.config")), "git", name)
}

// gitDir returns the folder of the repository at root. For a second working
// tree of a repository, and for a submodule, a file tells where it is.
func gitDir(root string) string {
	dir := filepath.Join(root, ".git")
	raw, err := os.ReadFile(dir)
	if err != nil {
		return dir
	}
	at, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir:")
	if !ok {
		return dir
	}
	return under(root, at)
}

// commonDir is gitDir, or for a second working tree the folder it shares with
// the first one.
func commonDir(root string) string {
	dir := gitDir(root)
	at, err := os.ReadFile(filepath.Join(dir, "commondir"))
	if err != nil {
		return dir
	}
	return under(dir, string(at))
}

func under(dir, path string) string {
	path = filepath.FromSlash(strings.TrimSpace(path))
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}

// ErrUnfinished is returned when another Git program has begun a merge, a
// rebase or the like here. Only that program knows how it goes on.
var ErrUnfinished = errors.New("another Git program has not finished what it does here")

func unfinished(root string) error {
	for _, name := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply"} {
		if _, err := os.Stat(filepath.Join(gitDir(root), name)); err == nil {
			return ErrUnfinished
		}
	}
	return nil
}

// Init initializes a new Git repository at root using main as the default branch,
// ensures .gitignore excludes ArcMD internal directories, and creates an initial
// commit if trackable files already exist.
func Init(root string) error {
	if root == "" {
		return errors.New("empty repository root")
	}
	unlock := lockRepo(root)
	defer unlock()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	if IsRepo(root) {
		return EnsureGitignore(root)
	}
	if _, err := git.PlainInitWithOptions(root, &git.PlainInitOptions{
		InitOptions: git.InitOptions{
			DefaultBranch: plumbing.NewBranchReferenceName(defaultBranch),
		},
		Bare: false,
	}); err != nil {
		return fmt.Errorf("git init: %w", err)
	}
	err := tellDisk(root, true)
	if err == nil {
		err = firstCommit(root)
	}
	if err != nil {
		// Half a repository would count as one and could not be started again.
		_ = os.RemoveAll(filepath.Join(root, ".git"))
		return err
	}
	return nil
}

// tellDisk writes into the configuration what the disk of the repository at root
// can do, as `git init` does and go-git does not. Git on Windows would take a
// note whose name got another case for a second one, and a script for changed.
// In a repository that is not new, what somebody has set stays, there or for
// all repositories, and so does all of one that `git init` made.
func tellDisk(root string, isNew bool) error {
	dir := commonDir(root)
	file := filepath.Join(dir, "config")
	known, users := map[string]string{}, map[string]string{}
	readSettings(root, file, 0, func(key, value string) { known[key] = value })
	// git init always sets core.fileMode. Without any setting, the file cannot be
	// read.
	if known["core.filemode"] != "" || len(known) == 0 {
		return nil
	}
	if !isNew {
		userSettings(root, func(key, value string) { users[key] = value })
	}
	// It is there from now on, so that this is done only once.
	modes := users["core.filemode"]
	if modes == "" {
		modes = strconv.FormatBool(keepsModes(file))
	}
	lines := "\tfilemode = " + modes + "\n"
	unset := func(key string) bool { return known[key] == "" && users[key] == "" }
	link := filepath.Join(dir, "link-"+rand.Text())
	if os.Symlink("config", link) != nil && unset("core.symlinks") {
		lines += "\tsymlinks = false\n"
	}
	_ = os.Remove(link)
	if _, err := os.Stat(filepath.Join(dir, "CoNfIg")); err == nil && unset("core.ignorecase") {
		lines += "\tignorecase = true\n"
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	const core = "[core]\n"
	text := string(raw)
	if at := strings.Index("\n"+text, "\n"+core); at >= 0 {
		text = text[:at] + core + lines + text[at+len(core):]
	} else {
		text = strings.TrimSuffix(text, "\n") + "\n" + core + lines
	}
	return fsutil.WriteFileAtomic(file, []byte(text), 0o644)
}

// keepsModes tells whether the disk of file, which nobody can run, keeps who may
// run a file.
func keepsModes(file string) bool {
	was, err := os.Lstat(file)
	if err != nil || was.Mode()&0o100 != 0 || os.Chmod(file, was.Mode()|0o100) != nil {
		return false
	}
	now, err := os.Lstat(file)
	return err == nil && now.Mode() != was.Mode() && os.Chmod(file, was.Mode()) == nil
}

func firstCommit(root string) error {
	if err := EnsureGitignore(root); err != nil {
		return err
	}
	if !hasTrackableFiles(root) {
		return nil
	}
	repo, wt, err := openTree(root)
	if err != nil {
		return err
	}
	if err := stageAll(root, repo, wt); err != nil {
		return err
	}
	name, email := Author(root)
	if _, err := writeCommit(repo, "初始提交", &object.Signature{Name: name, Email: email, When: time.Now()}, nil); err != nil {
		return fmt.Errorf("initial commit: %w", err)
	}
	return nil
}

// EnsureGitignore appends missing default ignore entries without overwriting user rules.
func EnsureGitignore(root string) error {
	p := filepath.Join(root, ".gitignore")
	existing, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	text := strings.ReplaceAll(string(existing), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	have := make(map[string]bool, len(lines))
	for _, l := range lines {
		have[strings.TrimSpace(l)] = true
	}
	var missing []string
	for _, entry := range defaultGitignoreEntries {
		if !have[entry] {
			missing = append(missing, entry)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	var sb strings.Builder
	sb.WriteString(text)
	if len(text) > 0 && !strings.HasSuffix(text, "\n") {
		sb.WriteByte('\n')
	}
	for _, m := range missing {
		sb.WriteString(m)
		sb.WriteByte('\n')
	}
	return fsutil.WriteFileAtomic(p, []byte(sb.String()), 0o644)
}

// editConfig changes the repository's configuration and leaves alone what it
// does not know. The file is replaced as a whole, for whoever reads it now.
func editConfig(root string, edit func(cfg *format.Config)) error {
	if root == "" {
		return errors.New("empty repository root")
	}
	defer lockRepo(root)()
	path := filepath.Join(commonDir(root), "config")
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	cfg := format.New()
	if err := format.NewDecoder(bytes.NewReader(raw)).Decode(cfg); err != nil {
		return err
	}
	var before, after bytes.Buffer
	if err := format.NewEncoder(&before).Encode(cfg); err != nil {
		return err
	}
	edit(cfg)
	if err := format.NewEncoder(&after).Encode(cfg); err != nil {
		return err
	}
	if bytes.Equal(before.Bytes(), after.Bytes()) {
		return nil
	}
	return fsutil.WriteFileAtomic(path, after.Bytes(), 0o644)
}

func isIgnoredPath(rel string) bool {
	s := filepath.ToSlash(rel)
	s = strings.TrimPrefix(s, "./")
	s = strings.TrimPrefix(s, "/")
	if s == ".git" || strings.HasPrefix(s, ".git/") ||
		s == ".arcmd" || strings.HasPrefix(s, ".arcmd/") {
		return true
	}
	parts := strings.Split(s, "/")
	for _, p := range parts {
		if p == ".DS_Store" {
			return true
		}
	}
	// Office keeps "~$name.docx" beside a document that is open in it.
	return strings.HasPrefix(path.Base(s), "~$") && !vault.IsDocument(s)
}

func hasTrackableFiles(root string) bool {
	found := false
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == ".arcmd" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		if !isIgnoredPath(rel) {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

func isBinaryBytes(b []byte) bool {
	limit := len(b)
	if limit > 8192 {
		limit = 8192
	}
	for i := 0; i < limit; i++ {
		if b[i] == 0 {
			return true
		}
	}
	return false
}

func readTreeFile(tree *object.Tree, rel string) (data []byte, exists bool, err error) {
	if tree == nil {
		return nil, false, nil
	}
	f, err := tree.File(filepath.ToSlash(rel))
	if err != nil {
		if errors.Is(err, object.ErrFileNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	content, err := f.Contents()
	if err != nil {
		return nil, false, err
	}
	return []byte(content), true, nil
}
