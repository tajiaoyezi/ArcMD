package spacegit

import (
	"context"
	"errors"
	"fmt"
	stdhttp "net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/merge"
	"github.com/Ciao1019/ArcMD/internal/sysproxy"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/go-git/go-git/v5/storage/memory"
)

var installProxyOnce sync.Once

func ensureHTTPProxyTransport() {
	installProxyOnce.Do(func() {
		var tr *stdhttp.Transport
		if base, ok := stdhttp.DefaultTransport.(*stdhttp.Transport); ok && base != nil {
			tr = base.Clone()
		} else {
			tr = &stdhttp.Transport{}
		}
		tr.Proxy = sysproxy.Proxy
		hc := &stdhttp.Client{Transport: tr}
		gitClient := http.NewClient(hc)
		client.InstallProtocol("http", gitClient)
		client.InstallProtocol("https", gitClient)
	})
}

// ExpandHomePath expands a leading "~/" (or "~\" on Windows) to the current user's home directory.
func ExpandHomePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return home
		}
		return p
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// AuthType identifies the authentication strategy for remote Git operations.
type AuthType uint8

const (
	AuthNone AuthType = iota
	AuthHTTPSToken
	AuthSSHKey
)

// RemoteConfig holds remote endpoint details and ephemeral credentials.
// Callers must persist secrets outside the Space directory via prefs.Secrets.
type RemoteConfig struct {
	Name          string
	URL           string
	AuthType      AuthType
	Username      string
	Token         string
	SSHKeyPath    string
	SSHKeyPEM     string
	SSHPassphrase string
}

// PushResult summarizes a Push operation.
type PushResult struct {
	UpToDate bool
	Branch   string
}

// PullResult summarizes a Pull operation.
type PullResult struct {
	AlreadyUpToDate bool
	FastForwarded   bool
	AutoMerged      bool
	CommitHash      string
	Conflicts       []MergeConflict
}

// GetRemote reads the configured remote URL (origin preferred).
func GetRemote(root string) (name, url string, err error) {
	if root == "" {
		return "origin", "", errors.New("empty repository root")
	}
	unlock := lockRepo(root)
	defer unlock()
	repo, err := openRepo(root)
	if err != nil {
		return "", "", err
	}
	cfg, err := repo.Config()
	if err != nil {
		return "", "", err
	}
	if rem, ok := cfg.Remotes["origin"]; ok && len(rem.URLs) > 0 {
		return "origin", rem.URLs[0], nil
	}
	var names []string
	for n, rem := range cfg.Remotes {
		if len(rem.URLs) > 0 {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	if len(names) > 0 {
		n := names[0]
		return n, cfg.Remotes[n].URLs[0], nil
	}
	return "origin", "", nil
}

// SetRemote creates or updates a named remote (defaulting to origin).
func SetRemote(root, name, url string) error {
	if root == "" {
		return errors.New("empty repository root")
	}
	unlock := lockRepo(root)
	defer unlock()
	if strings.TrimSpace(name) == "" {
		name = "origin"
	}
	url = strings.TrimSpace(url)
	repo, err := openRepo(root)
	if err != nil {
		return err
	}
	cfg, err := repo.Config()
	if err != nil {
		return err
	}
	if url == "" {
		delete(cfg.Remotes, name)
	} else {
		cfg.Remotes[name] = &config.RemoteConfig{
			Name: name,
			URLs: []string{url},
			Fetch: []config.RefSpec{
				config.RefSpec(fmt.Sprintf("+refs/heads/*:refs/remotes/%s/*", name)),
			},
		}
	}
	return repo.SetConfig(cfg)
}

// BuildAuth converts RemoteConfig into a go-git transport.AuthMethod.
func BuildAuth(cfg RemoteConfig) (transport.AuthMethod, error) {
	switch cfg.AuthType {
	case AuthHTTPSToken:
		if strings.TrimSpace(cfg.Token) == "" {
			return nil, nil
		}
		user := strings.TrimSpace(cfg.Username)
		if user == "" {
			user = "git"
		}
		return &http.BasicAuth{
			Username: user,
			Password: cfg.Token,
		}, nil
	case AuthSSHKey:
		user := strings.TrimSpace(cfg.Username)
		if user == "" {
			user = "git"
		}
		if strings.TrimSpace(cfg.SSHKeyPEM) != "" {
			return gitssh.NewPublicKeys(user, []byte(cfg.SSHKeyPEM), cfg.SSHPassphrase)
		}
		if strings.TrimSpace(cfg.SSHKeyPath) != "" {
			return gitssh.NewPublicKeysFromFile(user, ExpandHomePath(cfg.SSHKeyPath), cfg.SSHPassphrase)
		}
		return nil, errors.New("SSH key path or PEM is required")
	default:
		return nil, nil
	}
}

// Fetch updates remote-tracking references for cfg.Name.
func Fetch(ctx context.Context, root string, cfg RemoteConfig) error {
	if root == "" {
		return errors.New("empty repository root")
	}
	ensureHTTPProxyTransport()
	unlock := lockRepo(root)
	defer unlock()
	return fetchUnlocked(ctx, root, cfg)
}

// RemoteMoved asks the remote whether the current branch ends at another
// commit there than when it was last heard of. Nothing else waits for the
// answer: it does not hold the repository meanwhile.
func RemoteMoved(ctx context.Context, root string, cfg RemoteConfig) (bool, error) {
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = "origin"
	}
	auth, err := BuildAuth(cfg)
	if err != nil {
		return false, err
	}
	ensureHTTPProxyTransport()
	remote, branch, known, err := trackedBranch(root, cfg.Name)
	if err != nil {
		return false, err
	}
	refs, err := remote.ListContext(ctx, &git.ListOptions{Auth: auth})
	if err != nil {
		return false, err
	}
	for _, ref := range refs {
		if ref.Name() == branch {
			return ref.Hash() != known, nil
		}
	}
	return false, nil
}

// TestRemote asks the remote at cfg.URL for its branches, without saving
// anything and without a repository on this machine.
func TestRemote(ctx context.Context, cfg RemoteConfig) error {
	auth, err := BuildAuth(cfg)
	if err != nil {
		return err
	}
	ensureHTTPProxyTransport()
	remote := git.NewRemote(memory.NewStorage(), &config.RemoteConfig{Name: "origin", URLs: []string{strings.TrimSpace(cfg.URL)}})
	_, err = remote.ListContext(ctx, &git.ListOptions{Auth: auth})
	if errors.Is(err, transport.ErrEmptyRemoteRepository) {
		return nil
	}
	return err
}

// trackedBranch returns the current branch and where the remote had it.
func trackedBranch(root, name string) (*git.Remote, plumbing.ReferenceName, plumbing.Hash, error) {
	unlock := lockRepo(root)
	defer unlock()
	repo, err := openRepo(root)
	if err != nil {
		return nil, "", plumbing.ZeroHash, err
	}
	remote, err := repo.Remote(name)
	if err != nil {
		return nil, "", plumbing.ZeroHash, err
	}
	head, err := repo.Head()
	if err != nil {
		return nil, "", plumbing.ZeroHash, err
	}
	known := plumbing.ZeroHash
	if ref, err := repo.Reference(plumbing.NewRemoteReferenceName(name, head.Name().Short()), true); err == nil {
		known = ref.Hash()
	}
	return remote, head.Name(), known, nil
}

func fetchUnlocked(ctx context.Context, root string, cfg RemoteConfig) error {
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = "origin"
	}
	repo, err := openRepo(root)
	if err != nil {
		return err
	}
	auth, err := BuildAuth(cfg)
	if err != nil {
		return err
	}
	err = repo.FetchContext(ctx, &git.FetchOptions{
		RemoteName: cfg.Name,
		Auth:       auth,
		RefSpecs: []config.RefSpec{
			config.RefSpec(fmt.Sprintf("+refs/heads/*:refs/remotes/%s/*", cfg.Name)),
		},
		Tags: git.NoTags,
	})
	if errors.Is(err, git.NoErrAlreadyUpToDate) {
		return nil
	}
	return err
}

// Push pushes the current branch to cfg.Name.
func Push(ctx context.Context, root string, cfg RemoteConfig) (PushResult, error) {
	if root == "" {
		return PushResult{}, errors.New("empty repository root")
	}
	ensureHTTPProxyTransport()
	unlock := lockRepo(root)
	defer unlock()
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = "origin"
	}
	repo, err := openRepo(root)
	if err != nil {
		return PushResult{}, err
	}
	head, err := repo.Head()
	if err != nil {
		return PushResult{}, err
	}
	if !head.Name().IsBranch() {
		return PushResult{}, errors.New("cannot push from detached HEAD")
	}
	branch := head.Name().Short()
	auth, err := BuildAuth(cfg)
	if err != nil {
		return PushResult{}, err
	}
	refSpec := config.RefSpec(fmt.Sprintf("refs/heads/%s:refs/heads/%s", branch, branch))
	err = repo.PushContext(ctx, &git.PushOptions{
		RemoteName: cfg.Name,
		Auth:       auth,
		RefSpecs:   []config.RefSpec{refSpec},
	})
	if errors.Is(err, git.NoErrAlreadyUpToDate) {
		return PushResult{UpToDate: true, Branch: branch}, nil
	}
	if err != nil {
		return PushResult{}, err
	}
	// Update local remote-tracking ref so ahead/behind drops to zero immediately.
	remRef := plumbing.NewHashReference(plumbing.NewRemoteReferenceName(cfg.Name, branch), head.Hash())
	_ = repo.Storer.SetReference(remRef)
	return PushResult{Branch: branch}, nil
}

// Pull fetches the remote branch and merges it into HEAD. If the histories diverge,
// it computes the MergeBase and runs internal/merge 3-way merging per file.
// Clean merges create a two-parent commit automatically; conflicting files are
// persisted in .git/arcmd-merge.json and returned for interactive resolution.
func Pull(ctx context.Context, root string, cfg RemoteConfig) (PullResult, error) {
	if root == "" {
		return PullResult{}, errors.New("empty repository root")
	}
	ensureHTTPProxyTransport()
	unlock := lockRepo(root)
	defer unlock()
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = "origin"
	}
	repo, err := openRepo(root)
	if err != nil {
		return PullResult{}, err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return PullResult{}, err
	}
	dirty, err := isWorktreeDirty(root, wt)
	if err != nil {
		return PullResult{}, err
	}
	if dirty {
		return PullResult{}, ErrDirtyWorktree
	}
	if err := fetchUnlocked(ctx, root, cfg); err != nil {
		return PullResult{}, err
	}
	// Re-open after fetch so remote-tracking refs are fresh.
	repo, err = openRepo(root)
	if err != nil {
		return PullResult{}, err
	}
	wt, err = repo.Worktree()
	if err != nil {
		return PullResult{}, err
	}
	// The fetch may have taken a while, and documents can be edited meanwhile.
	if dirty, err = isWorktreeDirty(root, wt); err != nil {
		return PullResult{}, err
	}
	if dirty {
		return PullResult{}, ErrDirtyWorktree
	}
	head, err := repo.Head()
	if err != nil {
		return PullResult{}, err
	}
	if !head.Name().IsBranch() {
		return PullResult{}, errors.New("cannot pull into detached HEAD")
	}
	branch := head.Name().Short()
	remRefName := plumbing.NewRemoteReferenceName(cfg.Name, branch)
	remRef, err := repo.Reference(remRefName, true)
	if err != nil {
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			return PullResult{AlreadyUpToDate: true}, nil
		}
		return PullResult{}, err
	}
	localHash := head.Hash()
	remoteHash := remRef.Hash()
	if localHash == remoteHash {
		return PullResult{AlreadyUpToDate: true}, nil
	}

	localCommit, err := repo.CommitObject(localHash)
	if err != nil {
		return PullResult{}, err
	}
	remoteCommit, err := repo.CommitObject(remoteHash)
	if err != nil {
		return PullResult{}, err
	}

	// Check ancestry via MergeBase.
	bases, _ := localCommit.MergeBase(remoteCommit)
	var baseCommit *object.Commit
	if len(bases) > 0 {
		baseCommit = bases[0]
		if baseCommit.Hash == remoteHash {
			return PullResult{AlreadyUpToDate: true}, nil
		}
		if baseCommit.Hash == localHash {
			// Fast-forward: move branch ref and checkout cleanly.
			if err := moveTo(root, repo, wt, head.Name(), remoteHash); err != nil {
				return PullResult{}, err
			}
			return PullResult{FastForwarded: true, CommitHash: remoteHash.String()}, nil
		}
	}

	// Diverged histories: perform 3-way merge per file.
	var base map[string]object.TreeEntry
	if baseCommit != nil {
		if base, err = commitFiles(repo, baseCommit.Hash); err != nil {
			return PullResult{}, err
		}
	}
	local, err := commitFiles(repo, localHash)
	if err != nil {
		return PullResult{}, err
	}
	remote, err := commitFiles(repo, remoteHash)
	if err != nil {
		return PullResult{}, err
	}
	var changes []fileChange
	var conflicts []MergeConflict
	var tables []string
	for _, rel := range allPaths(base, local, remote) {
		b, l, r := base[rel], local[rel], remote[rel]
		// Only local changed relative to base, or both the same way: keep local.
		if l == r || r == b || isIgnoredPath(rel) || l.Mode == filemode.Submodule || r.Mode == filemode.Submodule {
			continue
		}
		dst, err := resolveRepoPath(root, rel)
		if err != nil {
			return PullResult{}, fmt.Errorf("unsafe remote path %q: %w", rel, err)
		}
		ch := fileChange{rel: rel, dst: dst, from: l, to: r}
		// Only remote changed relative to base.
		if l == b {
			changes = append(changes, ch)
			continue
		}
		if l.Mode != b.Mode {
			ch.to.Mode = l.Mode
		}
		if l.Hash == r.Hash {
			if ch.to != l {
				changes = append(changes, ch)
			}
			continue
		}

		// Both sides changed: handle binary conflict without destroying binary bytes, or 3-way text merge.
		// A drawing is text, but lines of both sides put together are no drawing.
		cf := MergeConflict{Path: rel, Binary: vault.IsWhiteboard(rel), LocalExists: !l.Hash.IsZero(), RemoteExists: !r.Hash.IsZero()}
		var texts [3]string
		for i, e := range []object.TreeEntry{b, l, r} {
			data, err := readBlob(repo, e.Hash)
			if err != nil {
				return PullResult{}, err
			}
			cf.Binary = cf.Binary || e.Mode == filemode.Symlink || isBinaryBytes(data)
			texts[i] = string(data)
		}
		// A document one side deleted has no text to merge with.
		if !cf.Binary && cf.LocalExists && cf.RemoteExists {
			table := vault.IsDatabase(rel)
			if table {
				// Two people who changed neighbouring records did not meet anywhere
				// but in the table, which is no text of theirs.
				texts[0], texts[1], texts[2] = database.MergeTexts(texts[0], texts[1], texts[2])
				tables = append(tables, rel)
			}
			sess := merge.NewSession(texts[0], texts[1], texts[2])
			sess.ApplyNonConflicting()
			if sess.UnresolvedConflicts() == 0 {
				var opens error
				switch {
				case table:
					// A database that shows a view the other side deleted cannot be
					// opened,
					_, opens = database.DecodeDatabaseMarkdown(sess.ResultText())
					cf.Binary = opens != nil
				case strings.EqualFold(filepath.Ext(rel), ".arcmd"):
					// nor an old .arcmd document with a block in it twice, which
					// both moved.
					_, opens = document.Decode(sess.ResultText())
				}
				if opens == nil {
					if ch.to.Hash, err = writeBlob(repo, []byte(sess.ResultText())); err != nil {
						return PullResult{}, err
					}
					changes = append(changes, ch)
					continue
				}
			}
		}
		if cf.Binary {
			conflicts = append(conflicts, cf)
			continue
		}
		cf.BaseText, cf.LocalText, cf.RemoteText = texts[0], texts[1], texts[2]
		cf.Snippets = extractConflictSnippets(texts[0], texts[1], texts[2], 4)
		conflicts = append(conflicts, cf)
	}

	undo, err := applyChanges(root, repo, wt, changes)
	if err != nil {
		return PullResult{}, err
	}
	if len(conflicts) > 0 {
		pm := &PendingMerge{
			LocalHash:    localHash.String(),
			RemoteHash:   remoteHash.String(),
			RemoteBranch: cfg.Name + "/" + branch,
			RemoteAuthor: remoteCommit.Author.Name,
			Written:      map[string]string{},
			Conflicts:    conflicts,
			Tables:       tables,
		}
		for _, ch := range changes {
			pm.WrittenPaths = append(pm.WrittenPaths, ch.rel)
			if !ch.to.Hash.IsZero() {
				pm.Written[ch.rel] = ch.to.Hash.String()
			}
		}
		if err := savePendingMerge(root, pm); err != nil {
			undo()
			return PullResult{}, err
		}
		return PullResult{Conflicts: conflicts}, nil
	}

	// All files merged cleanly: stage and create a two-parent merge commit.
	for _, t := range refreshTables(root, repo, tables) {
		for i := range changes {
			if ch := &changes[i]; ch.rel == t.rel && ch.to.Hash == t.from.Hash {
				ch.to.Hash, ch.written = t.to.Hash, t.written
			}
		}
	}
	var mergeHash plumbing.Hash
	if err = indexChanges(repo, changes); err == nil {
		name, email := authorFromRepo(repo)
		sig := &object.Signature{Name: name, Email: email, When: time.Now()}
		msg := fmt.Sprintf("Merge %s/%s into %s", cfg.Name, branch, branch)
		mergeHash, err = writeCommitWithParents(repo, msg, sig, []plumbing.Hash{localHash, remoteHash})
	}
	if err != nil {
		_ = wt.Reset(&git.ResetOptions{Commit: localHash, Mode: git.MixedReset})
		undo()
		return PullResult{}, err
	}
	return PullResult{AutoMerged: true, CommitHash: mergeHash.String()}, nil
}

// refreshTables writes the tables of the databases rels anew, now that their
// records are merged. They are for readers outside ArcMD, so one that cannot
// be written stays as it is, and does not keep the merge from being committed.
func refreshTables(root string, repo *git.Repository, rels []string) []fileChange {
	var fresh []fileChange
	for _, rel := range rels {
		dst, err := resolveRepoPath(root, rel)
		if err != nil {
			continue
		}
		was, err := os.ReadFile(dst)
		if err != nil {
			continue
		}
		text, err := database.RefreshSnapshot(root, rel, string(was), time.Now())
		if err != nil || text == string(was) {
			continue
		}
		ch := fileChange{rel: rel, dst: dst}
		ch.from = object.TreeEntry{Mode: filemode.Regular, Hash: plumbing.ComputeHash(plumbing.BlobObject, was)}
		ch.to = ch.from
		if ch.to.Hash, err = writeBlob(repo, []byte(text)); err == nil && ch.apply(root, repo) == nil {
			fresh = append(fresh, ch)
		}
	}
	return fresh
}

// buildTreeFromIndex recursively builds Git tree objects from flat index entries.
func buildTreeFromIndex(s storer.EncodedObjectStorer, entries []*index.Entry) (plumbing.Hash, error) {
	type dirNode struct {
		dirs  map[string]*dirNode
		files []object.TreeEntry
	}
	root := &dirNode{dirs: make(map[string]*dirNode)}
	for _, e := range entries {
		rel := strings.TrimSpace(filepath.ToSlash(e.Name))
		if rel == "" || isIgnoredPath(rel) || e.Stage != 0 {
			continue
		}
		parts := strings.Split(rel, "/")
		cur := root
		for _, part := range parts[:len(parts)-1] {
			next, ok := cur.dirs[part]
			if !ok {
				next = &dirNode{dirs: make(map[string]*dirNode)}
				cur.dirs[part] = next
			}
			cur = next
		}
		cur.files = append(cur.files, object.TreeEntry{
			Name: parts[len(parts)-1],
			Mode: e.Mode,
			Hash: e.Hash,
		})
	}
	var writeDir func(d *dirNode) (plumbing.Hash, error)
	writeDir = func(d *dirNode) (plumbing.Hash, error) {
		var tEntries []object.TreeEntry
		for name, sub := range d.dirs {
			subHash, err := writeDir(sub)
			if err != nil {
				return plumbing.ZeroHash, err
			}
			tEntries = append(tEntries, object.TreeEntry{
				Name: name,
				Mode: filemode.Dir,
				Hash: subHash,
			})
		}
		tEntries = append(tEntries, d.files...)
		// Git requires tree entries sorted with directories compared as if suffixed by '/'.
		sort.Slice(tEntries, func(i, j int) bool {
			ni := tEntries[i].Name
			nj := tEntries[j].Name
			if tEntries[i].Mode == filemode.Dir {
				ni += "/"
			}
			if tEntries[j].Mode == filemode.Dir {
				nj += "/"
			}
			return ni < nj
		})
		tree := &object.Tree{Entries: tEntries}
		obj := s.NewEncodedObject()
		if err := tree.Encode(obj); err != nil {
			return plumbing.ZeroHash, err
		}
		return s.SetEncodedObject(obj)
	}
	return writeDir(root)
}
