package spacegit

import (
	"container/heap"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/merge"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// CommitNode is one commit of a Timeline.
type CommitNode struct {
	Hash      string
	ShortHash string
	Title     string
	Body      string
	Author    string
	When      time.Time
	Parents   []string
	Branches  []string
	IsHead    bool
	IsMerge   bool
	// Reachable says that the commit is part of the current version: HEAD or
	// one of its ancestors, those of merged branches included.
	Reachable bool
	// Unpushed says that the remote is not known to have the commit.
	Unpushed bool
	// Incoming marks what an unfinished merge brings in. It becomes reachable
	// once the merge is committed.
	Incoming  bool
	Files     []FileChange
	FileCount int
	TotalAdd  int
	TotalDel  int
	// Renumbered are the records that CommitAll gave another number.
	Renumbered []database.Renumbered
}

// SideBranch is a local branch with commits the current version does not have.
type SideBranch struct {
	Name string
	// Rows are the nodes only this branch leads to, oldest first. A branch
	// started from another side branch has the ones after it left that one.
	Rows []int
}

// Timeline holds the newest commits of all local branches, oldest first and
// every parent before its children.
type Timeline struct {
	Nodes       []CommitNode
	Sides       []SideBranch
	BranchCount int
	// Total counts the commits of all local branches, shown here or not.
	Total int
	// Ahead and Behind compare the current branch with its copy on the
	// remote. While the remote has no such branch, Ahead counts what it has
	// on no branch and Published is false.
	Ahead, Behind int
	Published     bool
}

type commitStatsEntry struct {
	files     []FileChange
	totalAdd  int
	totalDel  int
	fileCount int
}

var (
	commitStatsMu    sync.RWMutex
	commitStatsCache = map[string]commitStatsEntry{}
)

// commitHeap pops the newest commit first.
type commitHeap []*object.Commit

func (h commitHeap) Len() int { return len(h) }
func (h commitHeap) Less(i, j int) bool {
	ti, tj := h[i].Committer.When, h[j].Committer.When
	if !ti.Equal(tj) {
		return ti.After(tj)
	}
	return h[i].Hash.String() > h[j].Hash.String()
}
func (h commitHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *commitHeap) Push(x any)   { *h = append(*h, x.(*object.Commit)) }
func (h *commitHeap) Pop() any {
	old := *h
	c := old[len(old)-1]
	*h = old[:len(old)-1]
	return c
}

// BuildTimeline returns the newest limit commits of all local branches, HEAD
// and an unfinished merge, with what the panel tells about each.
func BuildTimeline(root string, limit int) (Timeline, error) {
	if limit <= 0 {
		limit = 60
	}
	if !IsRepo(root) {
		return Timeline{}, nil
	}
	unlock := lockRepo(root)
	defer unlock()
	repo, err := openRepo(root)
	if err != nil {
		return Timeline{}, err
	}

	var headHash plumbing.Hash
	branch := ""
	if ref, err := repo.Head(); err == nil {
		headHash = ref.Hash()
		if ref.Name().IsBranch() {
			branch = ref.Name().Short()
		}
	}
	branchTips := make(map[plumbing.Hash][]string)
	var local []plumbing.Hash
	tl := Timeline{}
	if refs, err := repo.Branches(); err == nil {
		_ = refs.ForEach(func(ref *plumbing.Reference) error {
			tl.BranchCount++
			branchTips[ref.Hash()] = append(branchTips[ref.Hash()], ref.Name().Short())
			local = append(local, ref.Hash())
			return nil
		})
	}
	if !headHash.IsZero() {
		local = append(local, headHash)
	}
	if len(local) == 0 {
		return tl, nil
	}

	head := reachable(repo, root+"\x00head", []plumbing.Hash{headHash})
	tl.Total = len(reachable(repo, root+"\x00local", local))

	// What the remote has: the current branch is compared with its own copy
	// there, everything else with all branches of the remote.
	remote := remoteName(repo)
	var pushed, theirs map[plumbing.Hash]bool
	if remote != "" {
		pushed = reachable(repo, root+"\x00remote", remoteTips(repo, remote))
		theirs = pushed
		if branch != "" {
			if name, ref := upstream(repo, remote, branch); ref != nil {
				if name == branch {
					tl.Published = true
					theirs = reachable(repo, root+"\x00upstream", []plumbing.Hash{ref.Hash()})
				}
				tl.Behind = countBeyond(repo, ref.Hash(), head)
			}
		}
		tl.Ahead = countBeyond(repo, headHash, theirs)
	}

	tips := local
	incoming := map[plumbing.Hash]bool{}
	if pm, err := loadPendingMergeUnlocked(root); err == nil && pm != nil {
		tip := plumbing.NewHash(pm.RemoteHash)
		tips = append(tips, tip)
		walkCommits(repo, []plumbing.Hash{tip}, head, func(h plumbing.Hash) { incoming[h] = true })
	}

	commits := topoSortChronological(newestCommits(repo, tips, headHash, limit))
	rows := make(map[string]int, len(commits))
	tl.Nodes = make([]CommitNode, len(commits))
	for i, c := range commits {
		h := c.Hash.String()
		rows[h] = i
		title, body := splitCommitMessage(c.Message)
		parents := make([]string, len(c.ParentHashes))
		for k, ph := range c.ParentHashes {
			parents[k] = ph.String()
		}
		branches := append([]string(nil), branchTips[c.Hash]...)
		sort.Strings(branches)
		st := computeCommitStats(c)
		n := CommitNode{
			Hash:      h,
			ShortHash: h[:7],
			Title:     title,
			Body:      body,
			Author:    c.Author.Name,
			When:      c.Author.When,
			Parents:   parents,
			Branches:  branches,
			IsHead:    c.Hash == headHash,
			IsMerge:   len(parents) > 1,
			Reachable: head[c.Hash],
			Incoming:  incoming[c.Hash],
			Files:     st.files,
			FileCount: st.fileCount,
			TotalAdd:  st.totalAdd,
			TotalDel:  st.totalDel,
		}
		if remote != "" && !n.Incoming {
			known := pushed
			if n.Reachable {
				known = theirs
			}
			n.Unpushed = !known[c.Hash]
		}
		tl.Nodes[i] = n
	}
	tl.Sides = sideBranches(tl.Nodes, rows)
	commitStatsMu.Lock()
	if len(commitStatsCache) > 512 {
		maps.DeleteFunc(commitStatsCache, func(hash string, _ commitStatsEntry) bool {
			_, shown := rows[hash]
			return !shown
		})
	}
	commitStatsMu.Unlock()
	return tl, nil
}

// remoteName returns the remote the panel works with: origin, or else the
// first one by name that has an address.
func remoteName(repo *git.Repository) string {
	cfg, err := repo.Config()
	if err != nil {
		return ""
	}
	if r := cfg.Remotes["origin"]; r != nil && len(r.URLs) > 0 {
		return "origin"
	}
	var names []string
	for name, r := range cfg.Remotes {
		if len(r.URLs) > 0 {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	return names[0]
}

// findRemote returns the remote called name. The configuration can also have
// one without an address, which is as good as none.
func findRemote(repo *git.Repository, name string) (*git.Remote, error) {
	remote, err := repo.Remote(name)
	if err == nil && len(remote.Config().URLs) == 0 {
		return nil, git.ErrRemoteNotFound
	}
	return remote, err
}

// newestCommits returns the newest limit commits reachable from tips, oldest
// first, and more if head is an older one.
func newestCommits(repo *git.Repository, tips []plumbing.Hash, head plumbing.Hash, limit int) []*object.Commit {
	h := &commitHeap{}
	seen := make(map[plumbing.Hash]bool)
	push := func(hash plumbing.Hash) {
		if hash.IsZero() || seen[hash] {
			return
		}
		seen[hash] = true
		if c, err := repo.CommitObject(hash); err == nil {
			heap.Push(h, c)
		}
	}
	for _, t := range tips {
		push(t)
	}
	var out []*object.Commit
	for h.Len() > 0 && (len(out) < limit || !head.IsZero()) {
		c := heap.Pop(h).(*object.Commit)
		out = append(out, c)
		if c.Hash == head {
			head = plumbing.ZeroHash
		}
		for _, ph := range c.ParentHashes {
			push(ph)
		}
	}
	slices.Reverse(out)
	return out
}

// sideBranches groups the nodes the current version does not have by the
// branch that leads to them. Tips are taken oldest first, so a branch started
// from another one only gets what came after.
func sideBranches(nodes []CommitNode, rows map[string]int) []SideBranch {
	var sides []SideBranch
	taken := make([]bool, len(nodes))
	for tip := range nodes {
		n := &nodes[tip]
		if n.Reachable || len(n.Branches) == 0 || taken[tip] {
			continue
		}
		side := SideBranch{Name: n.Branches[0]}
		stack := []int{tip}
		for len(stack) > 0 {
			row := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if taken[row] || nodes[row].Reachable {
				continue
			}
			taken[row] = true
			side.Rows = append(side.Rows, row)
			for _, ph := range nodes[row].Parents {
				if p, ok := rows[ph]; ok {
					stack = append(stack, p)
				}
			}
		}
		sort.Ints(side.Rows)
		sides = append(sides, side)
	}
	return sides
}

// topoSortChronological ensures every parent commit appears strictly before
// its descendants while preserving chronological ordering where independent.
func topoSortChronological(commits []*object.Commit) []*object.Commit {
	if len(commits) <= 1 {
		return commits
	}
	byHash := make(map[plumbing.Hash]*object.Commit, len(commits))
	orderIdx := make(map[plumbing.Hash]int, len(commits))
	for i, c := range commits {
		byHash[c.Hash] = c
		orderIdx[c.Hash] = i
	}
	visited := make(map[plumbing.Hash]bool, len(commits))
	out := make([]*object.Commit, 0, len(commits))
	var visit func(c *object.Commit)
	visit = func(c *object.Commit) {
		if visited[c.Hash] {
			return
		}
		visited[c.Hash] = true
		// Visit parents in chronological order before emitting child.
		parents := make([]*object.Commit, 0, len(c.ParentHashes))
		for _, ph := range c.ParentHashes {
			if pc, ok := byHash[ph]; ok {
				parents = append(parents, pc)
			}
		}
		sort.Slice(parents, func(i, j int) bool {
			return orderIdx[parents[i].Hash] < orderIdx[parents[j].Hash]
		})
		for _, pc := range parents {
			visit(pc)
		}
		out = append(out, c)
	}
	for _, c := range commits {
		visit(c)
	}
	return out
}

func splitCommitMessage(msg string) (title, body string) {
	msg = strings.ReplaceAll(msg, "\r\n", "\n")
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return "(no message)", ""
	}
	if idx := strings.IndexByte(msg, '\n'); idx >= 0 {
		title = strings.TrimSpace(msg[:idx])
		body = strings.TrimSpace(msg[idx+1:])
		return title, body
	}
	return msg, ""
}

func computeCommitStats(c *object.Commit) commitStatsEntry {
	key := c.Hash.String()
	var parent *object.Commit
	if c.NumParents() > 0 {
		if parent, _ = c.Parent(0); parent == nil {
			key += " cut" // a shallow clone, and the rest may come later
		}
	}
	commitStatsMu.RLock()
	if cached, ok := commitStatsCache[key]; ok {
		commitStatsMu.RUnlock()
		return cached
	}
	commitStatsMu.RUnlock()

	var entry commitStatsEntry
	newTree, err := c.Tree()
	if err != nil {
		return entry
	}
	var oldTree *object.Tree
	if parent != nil {
		oldTree, _ = parent.Tree()
	}

	if oldTree == nil {
		_ = newTree.Files().ForEach(func(f *object.File) error {
			rel := filepath.ToSlash(f.Name)
			if isIgnoredPath(rel) {
				return nil
			}
			fc := FileChange{Path: rel, Status: StatusAdded}
			content, err := f.Contents()
			if err == nil {
				b := []byte(content)
				if isBinaryBytes(b) {
					fc.Binary = true
				} else {
					lines := merge.SplitLines(content)
					fc.Added = len(lines)
				}
			}
			entry.files = append(entry.files, fc)
			entry.totalAdd += fc.Added
			return nil
		})
	} else {
		changes, err := oldTree.Diff(newTree)
		if err == nil {
			for _, ch := range changes {
				rel := ch.To.Name
				st := StatusModified
				if rel == "" {
					rel = ch.From.Name
					st = StatusDeleted
				} else if ch.From.Name == "" {
					st = StatusAdded
				}
				rel = filepath.ToSlash(rel)
				if isIgnoredPath(rel) {
					continue
				}
				fc := FileChange{Path: rel, Status: st}
				oldBytes, oldOK, _ := readTreeFile(oldTree, rel)
				newBytes, newOK, _ := readTreeFile(newTree, rel)
				if (oldOK && isBinaryBytes(oldBytes)) || (newOK && isBinaryBytes(newBytes)) {
					fc.Binary = true
				} else {
					d := merge.UnifiedDiff(string(oldBytes), string(newBytes), 0)
					fc.Added = d.Added
					fc.Removed = d.Removed
				}
				entry.files = append(entry.files, fc)
				entry.totalAdd += fc.Added
				entry.totalDel += fc.Removed
			}
		}
	}
	sort.Slice(entry.files, func(i, j int) bool { return entry.files[i].Path < entry.files[j].Path })
	entry.fileCount = len(entry.files)

	commitStatsMu.Lock()
	commitStatsCache[key] = entry
	commitStatsMu.Unlock()
	return entry
}
