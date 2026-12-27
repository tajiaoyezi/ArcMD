package spacegit

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/merge"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	format "github.com/go-git/go-git/v5/plumbing/format/config"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/go-git/go-git/v5/storage/memory"
	"golang.org/x/crypto/ssh"
)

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
	// MergeTitle is the title of the commit when Pull merges, with a %s for
	// the branch of the remote. Without it Pull writes one in English.
	MergeTitle string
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
	// Renumbered are records that got another number, as the other side gave
	// theirs to one that was made earlier.
	Renumbered []database.Renumbered
	// NoBranch says that the remote has no branch to go with the current one.
	// Others are those it has.
	NoBranch bool
	Others   []string
}

// ErrDetached is returned by Push and Pull when a version is open that no
// branch leads to.
var ErrDetached = errors.New("HEAD is on no branch")

// ErrShallow is returned by Pull when the commit both sides began with is not
// in this repository, which only has the newest ones, or when the remote does
// not know about such repositories.
var ErrShallow = errors.New("the history is cut off before the common commit")

// GetRemote reads the configured remote URL (origin preferred). It only reads
// the configuration and does not wait for a commit or a pull.
func GetRemote(root string) (name, url string, err error) {
	repo, err := openConfig(root)
	if err != nil {
		return "origin", "", err
	}
	name = remoteName(repo)
	if name == "" {
		return "origin", "", nil
	}
	remote, err := findRemote(repo, name)
	if err != nil {
		return name, "", err
	}
	return name, remote.Config().URLs[0], nil
}

// SetRemote creates or updates a named remote (defaulting to origin). What
// else is configured for it stays. Without a URL the remote is removed. What
// was known of its branches is forgotten with the address: there may be none at
// the new one.
func SetRemote(root, name, url string) error {
	name = remoteOr(name)
	url = strings.TrimSpace(url)
	moved := false
	if err := editConfig(root, func(cfg *format.Config) {
		moved = cfg.Section("remote").Subsection(name).Option("url") != url
		if url == "" {
			cfg.RemoveSubsection("remote", name)
			return
		}
		remote := cfg.Section("remote").Subsection(name)
		remote.SetOption("url", url)
		if !remote.HasOption("fetch") {
			remote.SetOption("fetch", string(branchesOf(name)))
		}
	}); err != nil || !moved {
		return err
	}
	defer lockRepo(root)()
	repo, err := openConfig(root)
	if err != nil {
		return err
	}
	refs := memory.ReferenceStorage{}
	if err := copyRefs(repo, refs); err != nil {
		return err
	}
	for ref := range maps.Keys(refs) {
		if strings.HasPrefix(string(ref), "refs/remotes/"+name+"/") {
			if err := forgetRef(root, repo, ref); err != nil {
				return err
			}
		}
	}
	return nil
}

func remoteOr(name string) string {
	if name = strings.TrimSpace(name); name == "" {
		return "origin"
	}
	return name
}

// branchesOf has a fetch keep every branch of the remote called name.
func branchesOf(name string) config.RefSpec {
	return config.RefSpec(fmt.Sprintf("+refs/heads/*:refs/remotes/%s/*", name))
}

// sshKey logs in with a private key. It says nothing about the keys of the
// server: go-git then asks for one of the kind that is in known_hosts, where
// ssh writes down only one, and still checks that it is the same.
type sshKey struct{ *gitssh.PublicKeys }

func (k sshKey) ClientConfig() (*ssh.ClientConfig, error) {
	return &ssh.ClientConfig{User: k.User, Auth: []ssh.AuthMethod{ssh.PublicKeys(k.Signer)}}, nil
}

// BuildAuth converts RemoteConfig into a go-git transport.AuthMethod. The user
// name goes with the token. Over SSH the address says who logs in, and is "git"
// for all the usual servers.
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
		user := "git"
		if ep, err := transport.NewEndpoint(strings.TrimSpace(cfg.URL)); err == nil {
			user = cmp.Or(ep.User, user)
		}
		if strings.TrimSpace(cfg.SSHKeyPEM) != "" {
			keys, err := gitssh.NewPublicKeys(user, []byte(cfg.SSHKeyPEM), cfg.SSHPassphrase)
			if err != nil {
				return nil, err
			}
			return sshKey{keys}, nil
		}
		if strings.TrimSpace(cfg.SSHKeyPath) != "" {
			keys, err := gitssh.NewPublicKeysFromFile(user, ExpandHomePath(cfg.SSHKeyPath), cfg.SSHPassphrase)
			if err != nil {
				return nil, fmt.Errorf("private key: %w", err)
			}
			return sshKey{keys}, nil
		}
		return nil, errors.New("SSH key path or PEM is required")
	default:
		return nil, nil
	}
}

// Fetch updates remote-tracking references for cfg.Name.
func Fetch(ctx context.Context, root string, cfg RemoteConfig) error {
	_, err := fetch(ctx, root, cfg)
	return err
}

// fetch is Fetch and tells whether the remote has no branch at all.
func fetch(ctx context.Context, root string, cfg RemoteConfig) (empty bool, err error) {
	name := remoteOr(cfg.Name)
	err = exchange(ctx, root, name, func(ctx context.Context, remote *git.Remote, refs memory.ReferenceStorage) error {
		cfg.URL = remote.Config().URLs[0]
		auth, err := BuildAuth(cfg)
		if err != nil {
			return err
		}
		via, done := overSSH(ctx, cfg.URL)
		defer done()
		err = remote.FetchContext(ctx, &git.FetchOptions{
			RemoteName:   name,
			Auth:         auth,
			RefSpecs:     []config.RefSpec{branchesOf(name)},
			Prune:        true, // what is gone there does not hold our commits
			Tags:         git.NoTags,
			Progress:     io.Discard, // else the remote may be silent for long
			ProxyOptions: via,
		})
		switch {
		case errors.Is(err, git.NoErrAlreadyUpToDate):
			return nil
		case errors.Is(err, transport.ErrEmptyRemoteRepository):
			empty = true
			forgetGone(refs, name, func(string) bool { return true })
			return nil
		}
		return err
	})
	return empty, err
}

// RemoteMoved asks the remote whether the current branch ends at another
// commit there than when it was last heard of. Nothing else waits for the
// answer: it does not hold the repository meanwhile.
func RemoteMoved(ctx context.Context, root string, cfg RemoteConfig) (bool, error) {
	name := remoteOr(cfg.Name)
	unlock := lockRepo(root)
	repo, err := openRepo(root)
	var remote *git.Remote
	if err == nil {
		remote, err = findRemote(repo, name)
	}
	var branch string
	if err == nil {
		branch, err = currentBranch(repo)
	}
	var known *plumbing.Reference
	if err == nil {
		branch, known = upstream(repo, name, branch)
	}
	unlock()
	if err != nil {
		return false, err
	}
	refs, err := list(ctx, remote, cfg)
	if err != nil {
		return false, err
	}
	for _, ref := range refs {
		if ref.Name() == plumbing.NewBranchReferenceName(branch) {
			return known == nil || ref.Hash() != known.Hash(), nil
		}
	}
	return known != nil, nil
}

// TestRemote asks the remote at cfg.URL for its branches, without saving
// anything and without a repository on this machine.
func TestRemote(ctx context.Context, cfg RemoteConfig) error {
	_, err := list(ctx, git.NewRemote(memory.NewStorage(), &config.RemoteConfig{Name: "origin", URLs: []string{strings.TrimSpace(cfg.URL)}}), cfg)
	return err
}

// list asks a remote for its refs.
func list(ctx context.Context, remote *git.Remote, cfg RemoteConfig) (refs []*plumbing.Reference, err error) {
	cfg.URL = remote.Config().URLs[0]
	auth, err := BuildAuth(cfg)
	if err != nil {
		return nil, err
	}
	installTransports()
	err = overLink(ctx, func(ctx context.Context, _ *link) (err error) {
		via, done := overSSH(ctx, cfg.URL)
		defer done()
		refs, err = remote.ListContext(ctx, &git.ListOptions{Auth: auth, ProxyOptions: via})
		return err
	})
	if errors.Is(err, transport.ErrEmptyRemoteRepository) {
		return nil, nil
	}
	return refs, err
}

// currentBranch returns the branch HEAD is on, which may have no commit yet.
func currentBranch(repo *git.Repository) (string, error) {
	head, err := repo.Reference(plumbing.HEAD, false)
	switch {
	case err != nil:
		return "", err
	case head.Type() != plumbing.SymbolicReference || !head.Target().IsBranch():
		return "", ErrDetached
	}
	return head.Target().Short(), nil
}

// upstream returns the branch of the remote that the local branch goes with:
// the one of the same name, or else the one another Git program has set for
// it. ref is where it was when last heard of, nil if it is not known there.
func upstream(repo *git.Repository, remote, branch string) (name string, ref *plumbing.Reference) {
	if ref, err := repo.Reference(plumbing.NewRemoteReferenceName(remote, branch), true); err == nil {
		return branch, ref
	}
	if cfg, err := repo.Config(); err == nil {
		if b := cfg.Branches[branch]; b != nil && b.Remote == remote {
			if ref, err := repo.Reference(plumbing.NewRemoteReferenceName(remote, b.Merge.Short()), true); err == nil {
				return b.Merge.Short(), ref
			}
		}
	}
	return branch, nil
}

// Push pushes the current branch to cfg.Name.
func Push(ctx context.Context, root string, cfg RemoteConfig) (PushResult, error) {
	if err := func() error {
		defer lockRepo(root)()
		repo, err := openRepo(root)
		if err != nil {
			return err
		}
		return filtersHere(root, repo) // which would have to push files of its own
	}(); err != nil {
		return PushResult{}, err
	}
	name := remoteOr(cfg.Name)
	var res PushResult
	err := exchange(ctx, root, name, func(ctx context.Context, remote *git.Remote, refs memory.ReferenceStorage) error {
		head, err := storer.ResolveReference(refs, plumbing.HEAD)
		if err != nil {
			return err
		}
		if !head.Name().IsBranch() {
			return ErrDetached
		}
		res.Branch = head.Name().Short()
		urls := remote.Config().URLs
		cfg.URL = urls[len(urls)-1]
		auth, err := BuildAuth(cfg)
		if err != nil {
			return err
		}
		via, done := overSSH(ctx, cfg.URL)
		defer done()
		// The branch may have gone on by the time the remote asks for it.
		err = remote.PushContext(ctx, &git.PushOptions{
			RemoteName:   name,
			Auth:         auth,
			RefSpecs:     []config.RefSpec{config.RefSpec(head.Hash().String() + ":" + head.Name().String())},
			Progress:     io.Discard, // else the remote may be silent for long
			ProxyOptions: via,
		})
		if errors.Is(err, git.NoErrAlreadyUpToDate) {
			res.UpToDate, err = true, nil
		}
		if err != nil {
			return err
		}
		// A branch "draft" is gone there when "draft/2026" is not refused.
		forgetGone(refs, name, func(branch string) bool {
			return strings.HasPrefix(branch, res.Branch+"/") || strings.HasPrefix(res.Branch, branch+"/")
		})
		return refs.SetReference(plumbing.NewHashReference(plumbing.NewRemoteReferenceName(name, res.Branch), head.Hash()))
	})
	if err != nil {
		return PushResult{}, err
	}
	return res, nil
}

// Pull fetches the remote branch and merges it into HEAD. If the histories diverge,
// it computes the MergeBase and runs internal/merge 3-way merging per file.
// Clean merges create a two-parent commit automatically; conflicting files are
// persisted in .git/arcmd-merge.json and returned for interactive resolution.
// Records that are locked keep their numbers.
func Pull(ctx context.Context, root string, cfg RemoteConfig, locked ...string) (PullResult, error) {
	if err := func() error {
		defer lockRepo(root)()
		repo, _, err := openClean(root)
		if err == nil {
			_, err = currentBranch(repo)
		}
		return err
	}(); err != nil {
		return PullResult{}, err
	}
	empty, err := fetch(ctx, root, cfg)
	if err != nil {
		return PullResult{}, err
	}
	if empty {
		return PullResult{AlreadyUpToDate: true, NoBranch: true}, nil
	}
	defer lockRepo(root)()
	// The fetch may have taken a while, and documents can be edited meanwhile.
	repo, wt, err := openClean(root)
	if err != nil {
		return PullResult{}, err
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return PullResult{}, ctx.Err()
	}
	return takeIn(root, repo, wt, cfg, locked...)
}

// takeIn merges what was fetched from the remote into HEAD.
func takeIn(root string, repo *git.Repository, wt *git.Worktree, cfg RemoteConfig, locked ...string) (PullResult, error) {
	remote := remoteOr(cfg.Name)
	branch, err := currentBranch(repo)
	if err != nil {
		return PullResult{}, err
	}
	head, err := repo.Head()
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return takeOver(root, repo, wt, remote, branch)
	}
	if err != nil {
		return PullResult{}, err
	}
	from, ref := upstream(repo, remote, branch)
	if ref == nil {
		return PullResult{AlreadyUpToDate: true, NoBranch: true, Others: remoteBranches(repo, remote)}, nil
	}
	if reachable(repo, root+"\x00head", []plumbing.Hash{head.Hash()})[ref.Hash()] {
		return PullResult{AlreadyUpToDate: true}, nil
	}
	history := reachable(repo, root+"\x00upstream", []plumbing.Hash{ref.Hash()})
	if history[head.Hash()] {
		if _, err := moveTo(root, repo, wt, head.Name(), head.Hash(), ref.Hash()); err != nil {
			return PullResult{}, err
		}
		return PullResult{FastForwarded: true, CommitHash: ref.Hash().String()}, nil
	}
	local, err := repo.CommitObject(head.Hash())
	if err != nil {
		return PullResult{}, err
	}
	theirs, err := repo.CommitObject(ref.Hash())
	if err != nil {
		return PullResult{}, err
	}
	bases := mergeBases(repo, head.Hash(), history)
	if len(bases) == 0 {
		if cut, err := repo.Storer.Shallow(); err != nil || len(cut) > 0 {
			return PullResult{}, cmp.Or(err, ErrShallow)
		}
	}
	base, err := commonFiles(repo, bases)
	if err != nil {
		return PullResult{}, err
	}
	from = remote + "/" + from
	title := fmt.Sprintf("Merge %s into %s", from, branch)
	if cfg.MergeTitle != "" {
		title = fmt.Sprintf(cfg.MergeTitle, from)
	}
	return mergeCommits(root, repo, wt, base, local, theirs, from, title, locked...)
}

// takeOver gives a repository without a commit the branch of the remote.
func takeOver(root string, repo *git.Repository, wt *git.Worktree, remote, branch string) (PullResult, error) {
	have := remoteBranches(repo, remote)
	if len(have) == 0 {
		return PullResult{AlreadyUpToDate: true, NoBranch: true}, nil
	}
	if !slices.Contains(have, branch) {
		branch = have[0]
		for _, usual := range []string{"master", "main"} {
			if slices.Contains(have, usual) {
				branch = usual
			}
		}
	}
	name := plumbing.NewBranchReferenceName(branch)
	if _, err := repo.Storer.Reference(name); err == nil {
		return PullResult{AlreadyUpToDate: true, NoBranch: true, Others: have}, nil // it is here, with commits of its own
	}
	ref, err := repo.Reference(plumbing.NewRemoteReferenceName(remote, branch), true)
	if err != nil {
		return PullResult{}, err
	}
	if _, err := moveTo(root, repo, wt, name, plumbing.ZeroHash, ref.Hash()); err != nil {
		return PullResult{}, err
	}
	return PullResult{FastForwarded: true, CommitHash: ref.Hash().String()}, nil
}

// remoteBranches lists the branches the remote is known to have, by name.
func remoteBranches(repo *git.Repository, remote string) []string {
	var names []string
	refs, err := repo.References()
	if err != nil {
		return nil
	}
	_ = refs.ForEach(func(ref *plumbing.Reference) error {
		if name, ok := strings.CutPrefix(string(ref.Name()), "refs/remotes/"+remote+"/"); ok && name != "HEAD" {
			names = append(names, name)
		}
		return nil
	})
	slices.Sort(names)
	return names
}

// mergeCommits brings what theirs, the commit at the end of from, changed
// since base into the space, where local is the current version. Unless
// something has to be decided it commits the result.
func mergeCommits(root string, repo *git.Repository, wt *git.Worktree, base map[string]object.TreeEntry, local, theirs *object.Commit, from, title string, locked ...string) (PullResult, error) {
	mine, err := commitFiles(repo, local.Hash)
	if err != nil {
		return PullResult{}, err
	}
	their, err := commitFiles(repo, theirs.Hash)
	if err != nil {
		return PullResult{}, err
	}
	if err := filtersIn(root, repo, their); err != nil {
		return PullResult{}, err
	}
	here, there := sameNames(base, mine, their)
	m := merged{repo: repo, base: base, mine: mine, their: their, files: map[string]object.TreeEntry{}, conflicts: map[string]*MergeConflict{}, locked: locked}
	paths := allPaths(base, mine, their)
	for _, rel := range paths {
		to, cf, err := mergeFile(repo, rel, base[rel], mine[rel], their[rel])
		if err != nil {
			return PullResult{}, err
		}
		if !to.Hash.IsZero() {
			m.files[rel] = to
		}
		if cf != nil {
			cf.RemotePath = there[rel]
			m.conflicts[rel] = cf
		}
	}
	made := func(rels []string) map[string]time.Time {
		when := firstWith(repo, theirs.Hash, reachable(repo, root+"\x00head", []plumbing.Hash{local.Hash}), rels, there)
		maps.Copy(when, firstWith(repo, local.Hash, reachable(repo, root+"\x00upstream", []plumbing.Hash{theirs.Hash}), rels, here))
		return when
	}
	renumbered, renewed, err := m.numberApart(made)
	if err != nil {
		return PullResult{}, err
	}

	var changes, runs []fileChange
	var conflicts []MergeConflict
	var tables []string
	for _, rel := range paths {
		b, l, r, to, cf := base[rel], mine[rel], their[rel], m.files[rel], m.conflicts[rel]
		if cf != nil {
			conflicts = append(conflicts, *cf)
		}
		table := vault.IsDatabase(rel) && !l.Hash.IsZero() && !r.Hash.IsZero() && (l.Hash != b.Hash && r.Hash != b.Hash && l.Hash != r.Hash || renewed[rel])
		if table {
			tables = append(tables, rel)
		}
		old, renamed := here[rel]
		switch {
		case renamed:
			changes = append(changes, fileChange{rel: old, from: l})
			if !to.Hash.IsZero() {
				changes = append(changes, fileChange{rel: rel, to: to})
			}
		case to == l && !table:
		case cf != nil: // whether a script can be run is no part of what has to be decided
			runs = append(runs, fileChange{rel: rel, from: l, to: to})
		default:
			changes = append(changes, fileChange{rel: rel, from: l, to: to})
		}
	}

	listed, err := repo.Storer.Index()
	if err != nil {
		return PullResult{}, err
	}
	all := append(changes, runs...)
	undo, err := applyChanges(root, repo, wt, all)
	if err != nil {
		return PullResult{}, err
	}
	if len(conflicts) > 0 {
		pm := &PendingMerge{
			LocalHash:    local.Hash.String(),
			RemoteHash:   theirs.Hash.String(),
			RemoteBranch: from,
			RemoteAuthor: theirs.Author.Name,
			Conflicts:    conflicts,
			Tables:       tables,
		}
		for _, ch := range changes {
			pm.wrote(ch)
		}
		// The disk does not show all of it: some files are ignored, and Windows
		// has no executable ones.
		err := indexChanges(repo, all)
		if err == nil {
			err = savePendingMerge(root, pm)
		}
		if err != nil {
			_ = repo.Storer.SetIndex(listed)
			undo()
			return PullResult{}, err
		}
		return PullResult{Conflicts: conflicts, Renumbered: renumbered}, nil
	}

	// All files merged cleanly: stage and create a two-parent merge commit.
	refreshTables(root, repo, tables, all)
	var done plumbing.Hash
	if err = indexChanges(repo, all); err == nil {
		name, email := Author(root)
		sig := &object.Signature{Name: name, Email: email, When: time.Now()}
		done, err = writeCommit(repo, title, sig, []plumbing.Hash{local.Hash, theirs.Hash})
	}
	if err != nil {
		_ = repo.Storer.SetIndex(listed)
		undo()
		return PullResult{}, err
	}
	return PullResult{AutoMerged: true, CommitHash: done.String(), Renumbered: renumbered}, nil
}

// mergeFile merges the versions b, l and r of a file, that of the common commit
// and those of both sides, and returns what the file becomes. With a conflict
// that is what it holds now.
func mergeFile(repo *git.Repository, rel string, b, l, r object.TreeEntry) (object.TreeEntry, *MergeConflict, error) {
	// Only local changed relative to base, or both the same way: keep local.
	if l == r || r == b {
		return l, nil, nil
	}
	ch, err := changeOf(rel, l, r)
	if err != nil {
		return l, nil, err
	}
	// Only remote changed relative to base.
	if l == b {
		return r, nil, nil
	}
	// Nobody can be asked about these.
	if isIgnoredPath(rel) || l.Mode == filemode.Submodule || r.Mode == filemode.Submodule {
		return l, nil, nil
	}
	to := ch.to
	if l.Mode != b.Mode {
		to.Mode = l.Mode
	}
	if l.Hash == r.Hash {
		return to, nil, nil
	}

	// Both sides changed: handle binary conflict without destroying binary bytes, or 3-way text merge.
	// A drawing is text, and a PDF may be, but lines of both sides put together
	// are neither.
	cf := &MergeConflict{Path: rel, Binary: vault.IsWhiteboard(rel) || vault.IsPDF(rel), LocalExists: !l.Hash.IsZero(), RemoteExists: !r.Hash.IsZero()}
	var texts [3]string
	inUTF8 := true
	for i, e := range []object.TreeEntry{b, l, r} {
		data, err := readBlob(repo, e.Hash)
		if err != nil {
			return l, nil, err
		}
		cf.Binary = cf.Binary || e.Mode == filemode.Symlink || isBinaryBytes(data)
		inUTF8 = inUTF8 && utf8.Valid(data)
		texts[i] = string(data)
	}
	sides := texts
	// A document one side deleted has no text to merge with.
	both := !cf.Binary && cf.LocalExists && cf.RemoteExists
	if both && vault.IsDatabase(rel) {
		var ok bool
		texts[0], texts[1], texts[2], ok = database.MergeTexts(texts[0], texts[1], texts[2])
		cf.Binary = !ok || !inUTF8
	}
	if both && strings.EqualFold(filepath.Ext(rel), ".arcmd") {
		for _, side := range texts[1:] {
			if _, err := document.Decode(side); err != nil {
				cf.Binary = true // a newer ArcMD wrote it, and nobody can choose among lines of JSON
			}
		}
	}
	if both && !cf.Binary {
		sess := merge.NewSession(texts[0], texts[1], texts[2])
		sess.ApplyNonConflicting()
		if sess.UnresolvedConflicts() == 0 {
			text := sess.ResultText()
			var wrong error
			if strings.EqualFold(filepath.Ext(rel), ".arcmd") {
				wrong = blocksAgree(texts[0], texts[1], texts[2], text)
			} else if vault.IsDatabase(rel) {
				text = database.MergedText(text, texts[1], texts[2])
			}
			if wrong == nil {
				to.Hash, err = writeBlob(repo, []byte(merge.WithLineEndingsOf(text, sides[1])))
				return to, nil, err
			}
		}
	}
	// The conflicts are kept as JSON, which holds no other encoding.
	if cf.Binary = cf.Binary || !inUTF8; cf.Binary {
		return l, cf, nil
	}
	cf.BaseText, cf.LocalText, cf.RemoteText = sides[0], sides[1], sides[2]
	cf.Snippets = extractConflictSnippets(texts[0], texts[1], texts[2], 4)
	if both {
		return object.TreeEntry{Mode: to.Mode, Hash: l.Hash}, cf, nil
	}
	return l, cf, nil
}

// blocksAgree reports what is wrong with merged, which the lines of the versions
// of an old .arcmd document were put together to. Lines of JSON do not tell
// which block they are of: what one side wrote may stand in another block now,
// or one that both moved be there twice.
func blocksAgree(base, local, remote, merged string) error {
	var parts [4]map[string]string
	for i, text := range [...]string{base, local, remote, merged} {
		doc, err := document.Decode(text)
		if err != nil {
			return err
		}
		parts[i] = blockParts(doc)
	}
	for _, version := range parts {
		for part := range version {
			b, l, r, is := parts[0][part], parts[1][part], parts[2][part], parts[3][part]
			want := l
			if l == b {
				want = r
			}
			if is != want || l != r && l != b && r != b {
				return fmt.Errorf("%s is %s here, %s there, and %s when merged", part, l, r, is)
			}
		}
	}
	return nil
}

// blockParts are the attributes of doc and of each of its blocks, and which
// block that is in.
func blockParts(doc *document.Document) map[string]string {
	parts := map[string]string{}
	add := func(id string, v any) {
		var attributes map[string]json.RawMessage
		data, _ := json.Marshal(v)
		_ = json.Unmarshal(data, &attributes)
		for name, value := range attributes {
			parts[id+" "+name] = string(value)
		}
	}
	var walk func(in string, blocks []*document.Block)
	walk = func(in string, blocks []*document.Block) {
		for _, b := range blocks {
			own := *b
			own.Children = nil
			add(b.ID, own)
			parts[b.ID+" in"] = in
			walk(b.ID, b.Children)
		}
	}
	page := *doc
	page.Blocks = nil
	add("", page)
	walk("the page", doc.Blocks)
	return parts
}

// sameNames has every file go by one name in the versions that are to be
// merged. Names that differ only in case are one file on most disks: a side may
// have renamed it, or a folder on the way to it. That counts, and what both
// sides did as in mine. It returns what files of mine and of their were called
// that have another name now.
func sameNames(base, mine, their map[string]object.TreeEntry) (here, there map[string]string) {
	b, l, r := spellings(base), spellings(mine), spellings(their)
	name := func(key, part string) string {
		bp, inBase := b[key]
		lp, inMine := l[key]
		rp, inTheir := r[key]
		switch {
		case inBase && bp == "" || inMine && lp == "" || inTheir && rp == "":
			return part // there are two of them
		case inMine && lp != bp:
			return lp
		case inTheir && rp != bp:
			return rp
		}
		return part
	}
	rename := func(files map[string]object.TreeEntry) map[string]string {
		were := map[string]string{}
		for _, rel := range allPaths(files) {
			key, parts := "", strings.Split(rel, "/")
			for i, part := range parts {
				key += "/" + strings.ToLower(part)
				parts[i] = name(key, part)
			}
			if is := strings.Join(parts, "/"); is != rel {
				were[is] = rel
			}
		}
		moved := map[string]object.TreeEntry{}
		for is, rel := range were {
			e := files[rel]
			e.Name = path.Base(is)
			moved[is] = e
			delete(files, rel)
		}
		maps.Copy(files, moved)
		return were
	}
	rename(base)
	return rename(mine), rename(their)
}

// spellings returns what files calls each folder and file, by its whole path in
// lower case. Where that is not one name, it is "".
func spellings(files map[string]object.TreeEntry) map[string]string {
	names := map[string]string{}
	for rel := range files {
		key := ""
		for part := range strings.SplitSeq(rel, "/") {
			key += "/" + strings.ToLower(part)
			if was, ok := names[key]; ok && was != part {
				part = ""
			}
			names[key] = part
		}
	}
	return names
}

// refreshTables writes the tables of the databases rels anew, now that their
// records are merged, and has changes go to them, so that these are undone as
// one. They are for readers outside ArcMD: one that cannot be written stays as
// it is, and does not keep the merge from being committed.
func refreshTables(root string, repo *git.Repository, rels []string, changes []fileChange) {
	for _, rel := range rels {
		dst, err := resolveRepoPath(root, rel)
		if err != nil {
			continue
		}
		was, err := readDisk(dst)
		if err != nil || was.info == nil || !was.info.Mode().IsRegular() {
			continue
		}
		text, err := database.RefreshSnapshot(root, rel, string(was.data), time.Now())
		if err != nil || text == string(was.data) {
			continue
		}
		fresh := fileChange{rel: rel, from: object.TreeEntry{Mode: filemode.Regular, Hash: was.hash}}
		fresh.to = fresh.from
		if fresh.to.Hash, err = writeBlob(repo, []byte(text)); err != nil || fresh.apply(root, repo) != nil || fresh.written == nil {
			continue
		}
		for i := range changes {
			ch := &changes[i]
			if ch.rel != rel || !was.holds(ch.to.Hash) {
				continue
			}
			now := &diskFile{info: fresh.written, data: []byte(text)}
			if to, err := now.store(repo, ch.to, false); err == nil {
				ch.to, ch.written, ch.made = to, fresh.written, true
			}
		}
	}
}

// buildTreeFromIndex recursively builds Git tree objects from flat index entries.
func buildTreeFromIndex(s storer.EncodedObjectStorer, entries []*index.Entry) (plumbing.Hash, error) {
	type dirNode struct {
		dirs  map[string]*dirNode
		files []object.TreeEntry
	}
	root := &dirNode{dirs: make(map[string]*dirNode)}
	for _, e := range entries {
		parts := strings.Split(e.Name, "/")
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
