package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/comments"
	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/merge"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/Ciao1019/ArcMD/internal/trashbin"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

// This file has the state of the version control panel and what its buttons
// do. gitrows.go makes the rows of its two timelines from the state,
// gitrail.go draws the lines between them, and gitview.go the panel.

const (
	gitNetworkTimeout = 30 * time.Second
	// gitWorkShown is the least time, in milliseconds, that the panel says
	// what it is doing, so that quick work does not flash.
	gitWorkShown = float32(500)
	gitPage      = 60
	gitCheckGap  = 5 * time.Minute
	gitToastTime = 6500 * time.Millisecond
	gitToastID   = "git"
	// gitFewFiles is how many changed files show before the others are asked
	// for.
	gitFewFiles = 4
)

// gitBusy is what the panel is doing.
type gitBusy uint8

const (
	gitIdle gitBusy = iota
	gitReading
	gitStarting // making the repository
	gitCommitting
	gitPushing
	gitPulling
	gitWorking // something short that needs no words
)

// gitPending is a merge that is not finished.
type gitPending struct {
	*spacegit.PendingMerge
	Since time.Time
	Count int // the commits it brings
}

// gitOp is a push on its way, as the activity tells it.
type gitOp struct{ act spacegit.Activity }

// gitFailure is what went wrong last, for the last line of the panel.
type gitFailure struct {
	kind   gitBusy
	why    string
	remote bool // the settings of the remote may help
}

// gitQuestion asks before something that changes files or loses commits.
type gitQuestion struct {
	title, text, action string
	danger              bool
	left                bool // it is aligned with the left of what it points to
	run                 func()
}

type gitDraft struct {
	msg, body string
	note      bool
}

type gitPanelState struct {
	open     bool
	activity bool // shows what happened instead of the versions
	spaceID  string

	// The cards tell about snap; edited is when its files were written.
	snap    spacegit.RepoSnapshot
	edited  map[string]time.Time
	loadErr string

	// The timelines tell about these. They run ahead of the cards while a
	// pull brings its commits in one after another.
	timeline        spacegit.Timeline
	branch          string
	author          string
	pending         *gitPending
	log             []spacegit.Activity
	limit           int
	commits, events *gitList
	sides           map[string]gitSide
	expanded        string // the version that shows its files
	fx              *gitFX

	busy     gitBusy
	op       *gitOp
	failed   *gitFailure
	cancelOp context.CancelFunc
	opID     uint64

	// reads numbers what is read from the repository and shown is the newest
	// that shows. stale says that files changed during an operation, look
	// that the remote should be asked for news, and after what to do once
	// the repository is read.
	reads, shown  uint64
	stale, look   bool
	refreshQueued bool
	after         func()
	checked       map[string]time.Time
	stopCheck     context.CancelFunc

	commitMsg, commitBody string
	noteOpen              bool
	pushAfter             bool // committing also pushes
	drafts                map[string]gitDraft
	allFiles              bool

	branchOpen bool
	branchName string
	question   *gitQuestion
	from       ui.Element // what the question points to
	branchBtn  ui.Element
	footBtn    ui.Element
	message    ui.Element

	remote gitRemoteModalState

	// Tests replace these: clock is the time of day, and background runs
	// work and then, in the window, what it returns.
	clock      func() time.Time
	background func(work func() (done func()))
}

// gitSpace returns the current space when it is a folder Git can keep.
func (a *App) gitSpace() *space.Space {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() || sp.Root == "" {
		return nil
	}
	return sp
}

func (a *App) gitNow() time.Time {
	if a.gitPanel.clock != nil {
		return a.gitPanel.clock()
	}
	return time.Now()
}

// gitDo runs work in the background and then done in the window, unless the
// space is no longer the current one. Without a window it waits for the work.
func gitDo[T any](a *App, work func() T, done func(T)) {
	sp := a.gitSpace()
	if sp == nil {
		return
	}
	id := sp.ID
	run := a.gitPanel.background
	if run == nil {
		run = func(work func() func()) {
			if a.win == nil {
				work()()
				return
			}
			go func() { a.win.Update(work()) }()
		}
	}
	run(func() func() {
		v := work()
		return func() {
			if cur := a.state.ActiveSpace(); cur != nil && cur.ID == id {
				done(v)
				a.modelChanged()
			}
		}
	})
}

// gitData is what a repository holds at one moment. A limit of 0 reads only
// what the cards tell.
type gitData struct {
	snap     spacegit.RepoSnapshot
	edited   map[string]time.Time
	timeline spacegit.Timeline
	pending  *gitPending
	log      []spacegit.Activity
	author   string
	whole    bool
	err      error
}

func readGit(root string, limit int) gitData {
	var d gitData
	d.snap, d.err = spacegit.Status(root)
	if d.err != nil || !d.snap.IsRepo || limit == 0 {
		return d
	}
	d.edited = map[string]time.Time{}
	for _, ch := range d.snap.Changes {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(ch.Path))); err == nil {
			d.edited[ch.Path] = info.ModTime()
		}
	}
	// What was written last is what the user is at.
	slices.SortStableFunc(d.snap.Changes, func(a, b spacegit.FileChange) int { return d.edited[b.Path].Compare(d.edited[a.Path]) })
	if pm := d.snap.PendingMerge; pm != nil {
		d.pending = &gitPending{PendingMerge: pm, Since: spacegit.MergeSince(root)}
		d.pending.Count, _ = spacegit.CommitsAfter(root, pm.LocalHash, pm.RemoteHash)
	}
	d.author, _ = spacegit.Author(root)
	d.log = spacegit.ReadActivity(root)
	d.timeline, d.err = spacegit.BuildTimeline(root, limit)
	d.whole = true
	return d
}

// ensure makes what the panel keeps while the app runs.
func (p *gitPanelState) ensure() {
	if p.commits == nil {
		p.commits, p.events = newGitList(false), newGitList(true)
		p.limit = gitPage
	}
	if p.sides == nil {
		p.sides = map[string]gitSide{}
	}
	if p.drafts == nil {
		p.drafts, p.checked = map[string]gitDraft{}, map[string]time.Time{}
	}
}

// gitShow has the panel tell what d holds, the rows moving as cue says.
func (a *App) gitShow(d gitData, cue gitCue) {
	a.gitShowRows(d, cue)
	a.gitShowCards(d)
}

func (a *App) gitShowCards(d gitData) {
	p := &a.gitPanel
	p.loadErr = ""
	if d.err != nil {
		p.loadErr = d.err.Error()
		if !d.snap.IsRepo {
			return
		}
	}
	p.snap, p.edited = d.snap, d.edited
	if n := len(p.snap.Changes); n <= gitFewFiles {
		p.allFiles = false
	}
	a.modelChanged()
}

func (a *App) gitShowRows(d gitData, cue gitCue) {
	p := &a.gitPanel
	if !d.whole {
		return
	}
	was := p.pending
	p.timeline, p.branch, p.log, p.author, p.pending = d.timeline, d.snap.Branch, d.log, d.author, d.pending
	if was != nil && p.pending != nil && was.RemoteHash == p.pending.RemoteHash && was.LocalHash == p.pending.LocalHash {
		p.pending.Since = was.Since
	}
	a.gitRows(cue)
}

// gitRows brings the rows of both timelines up to date with the state.
func (a *App) gitRows(cue gitCue) {
	p := &a.gitPanel
	p.ensure()
	hidden := gitCue{quiet: true}
	if p.activity {
		p.commits.update(p.fx, a.gitCommitRows(), hidden)
		p.events.update(p.fx, a.gitEventRows(), cue)
	} else {
		p.commits.update(p.fx, a.gitCommitRows(), cue)
		p.events.update(p.fx, a.gitEventRows(), hidden)
	}
	a.modelChanged()
}

// leaveGitSpace forgets the repository of the space that was current.
func (a *App) leaveGitSpace(next string) {
	p := &a.gitPanel
	p.ensure()
	if p.cancelOp != nil {
		p.cancelOp()
	}
	if p.stopCheck != nil {
		p.stopCheck()
	}
	if p.spaceID != "" {
		p.drafts[p.spaceID] = gitDraft{p.commitMsg, p.commitBody, p.noteOpen}
	}
	draft := p.drafts[next]
	p.spaceID = next
	p.commitMsg, p.commitBody, p.noteOpen = draft.msg, draft.body, draft.note
	p.snap, p.edited, p.loadErr = spacegit.RepoSnapshot{}, nil, ""
	p.timeline, p.branch, p.pending, p.log = spacegit.Timeline{}, "", nil, nil
	p.commits, p.events = newGitList(false), newGitList(true)
	p.sides, p.limit, p.expanded, p.allFiles = map[string]gitSide{}, gitPage, "", false
	p.busy, p.op, p.failed, p.cancelOp, p.stopCheck = gitIdle, nil, nil, nil, nil
	p.opID++
	p.stale, p.look, p.after = false, p.open, nil
	p.branchOpen, p.branchName, p.question = false, "", nil
	a.modelChanged()
}

// syncGitSpace follows the current space: the toolbar tells about it even
// while the panel is closed.
func (a *App) syncGitSpace() {
	id := ""
	if sp := a.gitSpace(); sp != nil {
		id = sp.ID
	}
	if a.gitPanel.spaceID != id || a.gitPanel.commits == nil {
		a.leaveGitSpace(id)
	}
	a.refreshGitState(a.gitPanel.open)
}

func (a *App) gitPanelConflictCount() int {
	if pm := a.gitPanel.snap.PendingMerge; pm != nil {
		return len(pm.Conflicts)
	}
	return 0
}

func (a *App) toggleGitPanel() {
	switch {
	case a.state.ActiveSpace() == nil:
	case a.focus || a.library.open:
		a.focus = false
		a.clearLibraryState()
		a.moreMenuOpen = false
		a.peek = false
		a.peekLeave = time.Time{}
		a.openGitPanel()
	case a.gitPanel.open:
		a.closeGitPanel()
	default:
		a.openGitPanel()
	}
}

func (a *App) openGitPanel() {
	if a.state.ActiveSpace() == nil {
		return
	}
	p := &a.gitPanel
	p.ensure()
	if !p.open {
		p.sides, p.limit, p.expanded, p.allFiles = map[string]gitSide{}, gitPage, "", false
	}
	p.open, p.look = true, true
	a.makeRoomBeside()
	a.refreshGitPanel()
	a.modelChanged()
}

func (a *App) closeGitPanel() {
	p := &a.gitPanel
	p.open, p.branchOpen, p.question, p.after = false, false, nil, nil
	a.modelChanged()
}

// gitCommand opens the panel and runs do once it knows the repository.
func (a *App) gitCommand(do func()) {
	p := &a.gitPanel
	if a.focus || a.library.open {
		a.toggleGitPanel()
	}
	if p.open && p.commits != nil && p.commits.filled {
		do()
		return
	}
	a.openGitPanel()
	if p.commits.filled || !p.snap.IsRepo {
		do()
		return
	}
	p.after = do
}

// gitWriteMessage opens the panel with the caret in the message of the next
// commit.
func (a *App) gitWriteMessage() {
	a.gitCommand(func() {
		focus := func() {
			if a.gitPanel.message.Valid() {
				a.gitPanel.message.Focus(ui.FocusOptions{PreventScroll: true})
			}
		}
		if a.mainCtx == nil {
			focus()
			return
		}
		// The command bar gives the focus back first, and a panel that
		// opens has no message yet.
		a.mainCtx.After(200*time.Millisecond, focus)
	})
}

// onGitSpaceChanged is told that files of a space changed.
func (a *App) onGitSpaceChanged(spaceID string) {
	p := &a.gitPanel
	if sp := a.gitSpace(); sp == nil || sp.ID != spaceID || p.refreshQueued {
		return
	}
	run := func() {
		p.refreshQueued = false
		a.refreshGitState(p.open)
	}
	if a.mainCtx == nil {
		run()
		return
	}
	p.refreshQueued = true
	a.mainCtx.After(180*time.Millisecond, run)
}

func (a *App) refreshGitPanel() { a.refreshGitState(true) }

// refreshGitState reads the repository again. During an operation it waits:
// the operation reads what it leaves.
func (a *App) refreshGitState(whole bool) {
	p := &a.gitPanel
	p.ensure()
	sp := a.gitSpace()
	if sp == nil || !spacegit.IsRepo(sp.Root) {
		if p.snap.IsRepo {
			a.leaveGitSpace(p.spaceID)
		}
		p.loadErr = ""
		a.modelChanged()
		return
	}
	if p.busy != gitIdle && p.busy != gitReading {
		p.stale = true
		return
	}
	limit := 0
	if whole {
		limit = p.limit
	}
	p.reads++
	n, id, root := p.reads, p.opID, sp.Root
	gitDo(a, func() gitData { return readGit(root, limit) }, func(d gitData) {
		if n < p.shown || id != p.opID {
			return
		}
		p.shown = n
		if d.whole && !p.commits.filled {
			a.side.layout.ease(sideTimeline, 170*time.Millisecond)
		}
		a.gitShow(d, gitCue{})
		if !d.whole {
			return
		}
		if do := p.after; do != nil {
			p.after = nil
			do()
		}
		if p.look {
			p.look = false
			a.gitCheckRemote()
		}
	})
}

// gitReload reads the repository again because the user asked for it, and
// says so.
func (a *App) gitReload() {
	p := &a.gitPanel
	if p.busy != gitIdle {
		return
	}
	p.busy, p.failed = gitReading, nil
	p.look = true
	delete(p.checked, p.spaceID)
	a.refreshGitPanel()
	a.gitLater(650, func() {
		if p.busy == gitReading {
			a.gitFree()
		}
	})
}

// gitCheckRemote asks the remote for news in the background. It says nothing
// when that fails: pushing and pulling do.
func (a *App) gitCheckRemote() {
	p := &a.gitPanel
	sp := a.gitSpace()
	if sp == nil || p.snap.RemoteURL == "" || p.busy != gitIdle && p.busy != gitReading ||
		a.win == nil && p.background == nil {
		return
	}
	now := a.gitNow()
	if now.Sub(p.checked[sp.ID]) < gitCheckGap {
		return
	}
	p.checked[sp.ID] = now
	cfg, root := a.loadGitRemoteConfig(sp), sp.Root
	ctx, cancel := context.WithTimeout(context.Background(), gitNetworkTimeout)
	p.stopCheck = cancel
	gitDo(a, func() bool {
		defer cancel()
		moved, err := spacegit.RemoteMoved(ctx, root, cfg)
		return err == nil && moved && spacegit.Fetch(ctx, root, cfg) == nil
	}, func(moved bool) {
		if moved {
			a.refreshGitPanel()
		}
	})
}

// gitReady returns the space when an operation can begin.
func (a *App) gitReady() *space.Space {
	p := &a.gitPanel
	sp := a.gitSpace()
	if sp == nil || !p.snap.IsRepo || p.busy != gitIdle && p.busy != gitReading {
		return nil
	}
	return sp
}

// gitRun changes the repository in the background. The panel is busy with
// kind until finish has called gitFree; finish takes what work returned and
// what the repository holds then, so that the panel changes once. A canceled
// run only has the panel read again what it left.
func gitRun[T any](a *App, kind gitBusy, work func(ctx context.Context, root string) T, finish func(res T, d gitData)) {
	p := &a.gitPanel
	sp := a.gitSpace()
	if p.stopCheck != nil {
		p.stopCheck()
		p.stopCheck = nil
	}
	p.busy, p.failed, p.question = kind, nil, nil
	p.opID++
	id, root, limit := p.opID, sp.Root, max(p.limit, gitPage)
	ctx, cancel := context.WithCancel(context.Background())
	if kind == gitPushing || kind == gitPulling {
		ctx, cancel = context.WithTimeout(context.Background(), gitNetworkTimeout)
		p.cancelOp = cancel
	}
	type result struct {
		res  T
		data gitData
	}
	a.modelChanged()
	gitDo(a, func() result {
		defer cancel()
		res := work(ctx, root)
		return result{res, readGit(root, limit)}
	}, func(r result) {
		if p.opID != id {
			a.reloadOpenDocsForSpace(sp)
			a.refreshTree()
			a.refreshGitPanel()
			return
		}
		p.cancelOp, p.stale = nil, false
		p.reads++
		p.shown = p.reads
		finish(r.res, r.data)
	})
}

// gitFree ends an operation, and reads what changed during it.
func (a *App) gitFree() {
	p := &a.gitPanel
	p.busy, p.op, p.cancelOp = gitIdle, nil, nil
	if p.stale {
		p.stale = false
		a.refreshGitPanel()
	}
	a.modelChanged()
}

// gitEnd ends an operation and has the panel show d, what it left.
func (a *App) gitEnd(d gitData, cue gitCue) {
	a.gitPanel.busy, a.gitPanel.op = gitIdle, nil
	a.gitShow(d, cue)
	a.gitFree()
}

// gitLater runs fn after a part of a motion took ms, or at once when nothing
// moves. Another operation or another space drops it.
func (a *App) gitLater(ms float32, fn func()) {
	p := &a.gitPanel
	if ms <= 0 || p.fx.still() || a.mainCtx == nil {
		fn()
		return
	}
	id := p.opID
	a.mainCtx.After(millis(ms), func() {
		if p.opID == id {
			fn()
			a.modelChanged()
		}
	})
}

// gitShownFor is how long what the panel does still has to show for.
func (a *App) gitShownFor(start time.Time) float32 {
	if a.mainCtx == nil {
		return 0
	}
	return gitWorkShown - float32(a.mainCtx.Now().Sub(start).Milliseconds())
}

// cancelGitOp stops a push or a pull while it uses the network.
func (a *App) cancelGitOp() {
	p := &a.gitPanel
	if p.cancelOp == nil {
		return
	}
	p.cancelOp()
	p.cancelOp = nil
	p.opID++
	if p.op != nil {
		act := p.op.act
		act.Result = spacegit.ActivityCanceled
		p.log = append(slices.Clone(p.log), act)
	}
	p.op, p.stale = nil, true
	a.gitRows(gitCue{})
	a.gitFree()
}

// gitToast says what was done. A new one takes the place of the last.
func (a *App) gitToast(title, sub, action string, run func()) {
	a.undos = append(a.undos, ui.Toast{
		ID: gitToastID, Title: title, Description: sub, Timeout: gitToastTime, Action: action, OnAction: run,
	})
	a.modelChanged()
}

func (a *App) closeGitToast() {
	a.undos = slices.DeleteFunc(a.undos, func(t ui.Toast) bool { return t.ID == gitToastID })
	if a.mainCtx != nil {
		a.mainCtx.CloseToast(gitToastID)
	}
}

// gitAsk asks q at from, or at the last line of the panel.
func (a *App) gitAsk(q gitQuestion, from ui.Element) {
	a.gitPanel.question, a.gitPanel.from = &q, from
	a.modelChanged()
}

// gitAskCommit offers to commit n changes before what would overwrite them.
func (a *App) gitAskCommit(n int, text, action string, from ui.Element, then func()) {
	a.gitAsk(gitQuestion{
		title: gitPlural("先提交现在的 %d 个改动？", n), text: text, action: action,
		run: func() {
			a.gitCommit(strings.TrimSpace(a.gitPanel.commitMsg), strings.TrimSpace(a.gitPanel.commitBody), func() {
				a.clearGitDraft()
				a.gitLater(320, then)
			})
		},
	}, from)
}

func (a *App) clearGitDraft() {
	p := &a.gitPanel
	p.commitMsg, p.commitBody, p.noteOpen = "", "", false
}

// gitReason says in plain words why the remote could not be used.
func gitReason(err error, cfg spacegit.RemoteConfig) (why string, remote bool) {
	if way := new(spacegit.InTheWayError); errors.As(err, &way) {
		return gitInTheWay(way), false
	}
	switch spacegit.ProblemOf(err) {
	case spacegit.ProblemLogin:
		switch cfg.AuthType {
		case spacegit.AuthHTTPSToken:
			return i18n.T("登录没有通过。访问令牌可能已经过期，换一个新的令牌再试一次。"), true
		case spacegit.AuthSSHKey:
			return i18n.T("登录没有通过。请检查这把密钥的公钥有没有加到远端的账号里。"), true
		}
		return i18n.T("这个仓库需要登录。请在远端设置里填写访问令牌或 SSH 密钥。"), true
	case spacegit.ProblemSSHKey:
		return i18n.T("私钥用不了。请检查私钥文件的位置和私钥密码。"), true
	case spacegit.ProblemHostKey:
		return i18n.T("这台电脑还不认识这个服务器。请先在终端里用 ssh 连接一次，再回来重试。"), false
	case spacegit.ProblemNotFound:
		return i18n.T("没有找到这个仓库，请检查地址有没有写错。"), true
	case spacegit.ProblemTimeout:
		return i18n.T("远端没有回应，请检查网络，稍后再试一次。"), false
	case spacegit.ProblemUnreachable:
		return i18n.T("连接不上远端，请检查网络和仓库地址。"), true
	case spacegit.ProblemBehind:
		return i18n.T("远端有这台电脑还没有的提交，先拉取，再推送。"), false
	}
	return err.Error(), true
}

func gitInTheWay(way *spacegit.InTheWayError) string {
	return fmt.Sprintf(i18n.T("文件夹里已经有「%s」，而且它不在任何提交里。请先给它改名或移走，免得被覆盖。"), way.Path)
}

// gitMoveFailed tells why the documents could not change to another version.
func (a *App) gitMoveFailed(format string, err error) {
	if way := new(spacegit.InTheWayError); errors.As(err, &way) {
		a.notify(format, gitInTheWay(way))
		return
	}
	a.notify(format, err)
}

func (a *App) gitInitRepo() {
	p := &a.gitPanel
	sp := a.gitSpace()
	if sp == nil || p.busy != gitIdle || spacegit.IsRepo(sp.Root) || !a.flush() {
		return
	}
	cfg := a.loadGitRemoteConfig(sp)
	start, act := a.gitClockNow(), spacegit.Activity{Kind: spacegit.ActivityInit, When: a.gitNow()}
	gitRun(a, gitStarting, func(_ context.Context, root string) error {
		if err := spacegit.Init(root); err != nil {
			return err
		}
		if strings.TrimSpace(cfg.URL) != "" {
			_ = spacegit.SetRemote(root, cfg.Name, cfg.URL)
		}
		if tl, err := spacegit.BuildTimeline(root, 1); err == nil && len(tl.Nodes) > 0 {
			act.Commit = tl.Nodes[0].Hash
		}
		_ = spacegit.LogActivity(root, act)
		return nil
	}, func(err error, d gitData) {
		if err != nil {
			a.gitFree()
			a.notify("开启 Git 失败。%v", err)
			return
		}
		a.gitLater(a.gitShownFor(start), func() {
			a.refreshTree()
			a.gitShowCards(d)
			p.commits.filled, p.events.filled = true, true
			a.gitLater(260, func() { a.gitEnd(d, gitCue{}) })
		})
	})
}

// gitClockNow is the time motions go by.
func (a *App) gitClockNow() time.Time {
	if a.mainCtx != nil {
		return a.mainCtx.Now()
	}
	return a.now
}

// gitCommit commits everything, a merge whose files are all decided too, and
// runs done when that worked. An empty title is one that counts the files.
func (a *App) gitCommit(title, body string, done func()) {
	p := &a.gitPanel
	if a.gitReady() == nil {
		return
	}
	begun, merging := a.gitBegun(), p.pending
	type result struct {
		node spacegit.CommitNode
		err  error
	}
	merged := i18n.T("合并 %s")
	gitRun(a, gitCommitting, func(_ context.Context, root string) result {
		if title == "" {
			snap, err := spacegit.Status(root)
			switch {
			case err != nil:
				return result{err: err}
			case snap.PendingMerge != nil:
				title = fmt.Sprintf(merged, snap.PendingMerge.RemoteBranch)
			case len(snap.Changes) == 0:
				return result{err: spacegit.ErrNothingToCommit}
			default:
				title = gitPlural("更新 %d 个文件", len(snap.Changes))
			}
		}
		node, err := spacegit.CommitAll(root, title, body, "", "")
		return result{node, err}
	}, func(r result, d gitData) {
		switch key := gitCommitKey(r.node.Hash); {
		case r.err != nil:
		case merging != nil:
			p.commits.alias[key], p.events.alias[key] = gitMergeKey(merging), gitMergeKey(merging)
		case begun != nil:
			p.commits.alias[key] = gitStartKey(begun)
		}
		if r.err == nil {
			p.expanded, p.allFiles = "", false
		}
		a.gitEnd(d, gitCue{})
		switch {
		case r.err == nil:
			done()
		case errors.Is(r.err, spacegit.ErrNothingToCommit):
			a.gitToast(i18n.T("没有要提交的改动"), "", "", nil)
		case merging != nil:
			p.failed = &gitFailure{kind: gitCommitting, why: r.err.Error()}
		default:
			a.notify("提交失败。%v", r.err)
		}
	})
}

// gitSubmitCommit is the button below the message.
func (a *App) gitSubmitCommit() {
	p := &a.gitPanel
	if a.gitReady() == nil {
		return
	}
	if a.gitPanelConflictCount() > 0 {
		a.gitOpenNextConflict()
		return
	}
	if p.pushAfter && p.snap.RemoteURL == "" {
		a.notify("请先设置远端，再提交并推送。")
		a.openGitRemoteModal()
		return
	}
	if !a.flush() {
		return
	}
	push := p.pushAfter
	a.gitCommit(strings.TrimSpace(p.commitMsg), strings.TrimSpace(p.commitBody), func() {
		a.clearGitDraft()
		if push {
			a.gitLater(160, func() { a.gitStartPush(true) })
		}
	})
}

// gitFinishMerge commits a merge once nothing of it is left to decide.
func (a *App) gitFinishMerge() {
	p := &a.gitPanel
	if a.gitReady() == nil || a.gitPanelConflictCount() > 0 || p.snap.PendingMerge == nil {
		return
	}
	n, by := 0, ""
	if p.pending != nil {
		n, by = p.pending.Count, p.pending.RemoteAuthor
	}
	a.gitCommit("", "", func() {
		a.gitLater(420, func() { a.gitMergedToast(n, by) })
	})
}

func (a *App) gitMergedToast(n int, by string) {
	sub := ""
	if n > 0 && by != "" {
		sub = gitPlural("来自 %s 的 %d 个提交", by, n)
	}
	a.gitToast(i18n.T("合并完成，已经自动提交"), sub, i18n.T("推送"), a.gitPush)
}

func (a *App) gitPush() { a.gitStartPush(false) }

// gitStartPush pushes the current branch. The activity tells it from the
// start, and then how it ended.
func (a *App) gitStartPush(committed bool) {
	p := &a.gitPanel
	sp := a.gitReady()
	if sp == nil || !p.snap.HasHead || p.snap.PendingMerge != nil {
		return
	}
	if p.snap.RemoteURL == "" {
		a.openGitRemoteModal()
		return
	}
	a.closeGitToast()
	cfg, start := a.loadGitRemoteConfig(sp), a.gitClockNow()
	act := spacegit.Activity{
		Kind: spacegit.ActivityPush, When: a.gitNow(), Branch: p.snap.Branch, Remote: p.snap.RemoteName,
		Count: p.timeline.Ahead, Head: p.snap.HeadHash, Author: p.author,
	}
	p.op = &gitOp{act}
	a.gitRows(gitCue{})
	gitRun(a, gitPushing, func(ctx context.Context, root string) error {
		_, err := spacegit.Push(ctx, root, cfg)
		switch {
		case err == nil:
		case errors.Is(ctx.Err(), context.Canceled):
			act.Result = spacegit.ActivityCanceled
		default:
			act.Result = spacegit.ActivityFailed
		}
		_ = spacegit.LogActivity(root, act)
		return err
	}, func(err error, d gitData) {
		a.gitLater(a.gitShownFor(start), func() {
			if err != nil {
				why, remote := gitReason(err, cfg)
				p.failed = &gitFailure{gitPushing, why, remote}
				a.gitEnd(d, gitCue{})
				return
			}
			n := float32(p.commits.ups())
			drop := min(200, 1200/max(1, n))
			a.gitShowRows(d, gitCue{drop: drop})
			a.gitLater(n*drop+200, func() {
				a.gitEnd(d, gitCue{})
				if committed {
					a.gitToast(fmt.Sprintf(i18n.T("已提交并推送到 %s"), act.Remote), "", "", nil)
				}
			})
		})
	})
}

// gitPull brings in what the remote has: its commits come in one after
// another, then the merge when this machine has commits of its own.
func (a *App) gitPull() {
	p := &a.gitPanel
	sp := a.gitReady()
	if sp == nil || p.snap.PendingMerge != nil {
		return
	}
	if p.snap.RemoteURL == "" {
		a.openGitRemoteModal()
		return
	}
	if !a.flush() {
		return
	}
	ask := func(n int) {
		a.gitAskCommit(n, i18n.T("拉取会更新文件夹里的文档，要先把现在的内容提交下来。"), i18n.T("提交并拉取"), ui.Element{}, a.gitPull)
	}
	if n := len(p.snap.Changes); n > 0 {
		ask(n)
		return
	}
	a.closeGitToast()
	cfg, start := a.loadGitRemoteConfig(sp), a.gitClockNow()
	head := p.snap.HeadHash
	type result struct {
		spacegit.PullResult
		count int
		by    string
		err   error
	}
	gitRun(a, gitPulling, func(ctx context.Context, root string) result {
		res, err := spacegit.Pull(ctx, root, cfg)
		r := result{PullResult: res, err: err}
		if err == nil && res.CommitHash != "" {
			r.count, _ = spacegit.CommitsAfter(root, head, res.CommitHash)
			if res.AutoMerged {
				r.count-- // the merge itself
			}
		}
		return r
	}, func(r result, d gitData) {
		a.gitLater(a.gitShownFor(start), func() {
			switch {
			case errors.Is(r.err, spacegit.ErrDirtyWorktree):
				a.gitEnd(d, gitCue{})
				ask(len(d.snap.Changes))
				return
			case r.err != nil:
				why, remote := gitReason(r.err, cfg)
				p.failed = &gitFailure{gitPulling, why, remote}
				a.gitEnd(d, gitCue{})
				return
			case r.AlreadyUpToDate:
				a.gitEnd(d, gitCue{})
				a.gitToast(i18n.T("远端没有新提交"), "", "", nil)
				return
			}
			a.reloadOpenDocsForSpace(sp)
			a.refreshTree()
			known := map[string]bool{}
			for _, n := range p.timeline.Nodes {
				known[n.Hash] = true
			}
			fresh, people := 0, []string{}
			for _, n := range d.timeline.Nodes {
				if known[n.Hash] {
					continue
				}
				fresh++
				if n.Hash != r.CommitHash || r.FastForwarded {
					people = append(people, n.Author)
				}
			}
			if d.pending != nil {
				fresh++
			}
			gap := min(620, 1900/max(1, float32(fresh)))
			a.gitShowRows(d, gitCue{gap: gap})
			a.gitLater(gap*float32(fresh), func() {
				a.gitEnd(d, gitCue{})
				by := gitPeople(people)
				switch {
				case r.AutoMerged:
					a.gitMergedToast(r.count, by)
				case r.FastForwarded:
					sub := ""
					if by != "" {
						sub = fmt.Sprintf(i18n.T("来自 %s"), by)
					}
					a.gitToast(gitPlural("已拉取 %d 个新提交", r.count), sub, "", nil)
				}
			})
		})
	})
}

// gitPeople names those who made commits, each once.
func gitPeople(authors []string) string {
	var names []string
	for _, n := range authors {
		if n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	if len(names) > 3 {
		return gitPlural("%s 等 %d 人", names[0], len(names))
	}
	return strings.Join(names, i18n.T("、"))
}

// gitAbortMerge takes the files back to what they were before the pull. What
// was changed since, the decided conflicts too, is kept in 最近删除 first.
func (a *App) gitAbortMerge() {
	p := &a.gitPanel
	sp := a.gitReady()
	if sp == nil || p.snap.PendingMerge == nil || !a.flush() {
		return
	}
	kept, keep := a.gitKeeps(sp)
	gitRun(a, gitWorking, func(_ context.Context, root string) error {
		return spacegit.AbortMerge(root, keep)
	}, func(err error, d gitData) {
		a.reloadOpenDocsForSpace(sp)
		a.refreshTree()
		a.gitEnd(d, gitCue{drop: 45})
		if err != nil {
			a.notify("放弃合并失败。%v", err)
			return
		}
		sub := i18n.T("文档回到了拉取之前的样子")
		if len(kept) > 0 {
			sub = gitPlural("文档回到了拉取之前的样子，合并时改过的 %d 篇在「最近删除」里", len(kept))
		}
		a.gitToast(i18n.T("已放弃合并"), sub, "", nil)
	})
}

// gitKeeps returns what copies a file of sp to 最近删除 before Git replaces it,
// and the files it copied.
func (a *App) gitKeeps(sp *space.Space) (kept map[string]bool, keep func(rel string) error) {
	bin, id, name, root := a.bin, sp.ID, sp.Name, sp.Root
	kept = map[string]bool{}
	return kept, func(rel string) error {
		if _, err := bin.AddFile(id, name, root, rel, time.Now()); err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		kept[rel] = true
		return nil
	}
}

// gitDecided takes a conflict off the merge once its file is written.
func (a *App) gitDecided(rel string, left []spacegit.MergeConflict) {
	p := &a.gitPanel
	merges := []*spacegit.PendingMerge{p.snap.PendingMerge}
	if p.pending != nil && p.pending.PendingMerge != p.snap.PendingMerge {
		merges = append(merges, p.pending.PendingMerge)
	}
	for _, pm := range merges {
		if pm == nil {
			continue
		}
		if len(left) < len(pm.Conflicts) && !slices.Contains(pm.Resolved, rel) {
			pm.Resolved = append(pm.Resolved, rel)
		}
		pm.Conflicts = left
	}
	a.gitRows(gitCue{})
}

// gitResolveBinaryConflict takes one side of a file whose sides cannot be put
// together.
func (a *App) gitResolveBinaryConflict(rel string, chooseRemote bool) {
	sp := a.gitReady()
	if sp == nil || !a.flush() {
		return
	}
	type result struct {
		left []spacegit.MergeConflict
		err  error
	}
	kept, keep := a.gitKeeps(sp)
	gitRun(a, gitWorking, func(_ context.Context, root string) result {
		left, err := spacegit.ResolveBinaryConflict(root, rel, chooseRemote, keep)
		return result{left, err}
	}, func(r result, d gitData) {
		a.reloadOpenDocsForSpace(sp)
		a.refreshTree()
		a.gitEnd(d, gitCue{})
		if r.err != nil {
			a.notify("保存合并结果失败。%v", r.err)
			return
		}
		if len(kept) > 0 {
			a.notify("「%s」后来改过的内容在「最近删除」里。", gitFileName(rel))
		}
		if len(r.left) == 0 {
			a.gitFinishMerge()
		}
	})
}

// finalizeGitMergeCommit commits the merge after the last file was decided in
// the merge window.
func (a *App) finalizeGitMergeCommit(sp *space.Space) {
	if cur := a.gitSpace(); cur == nil || sp == nil || cur.ID != sp.ID {
		return
	}
	a.gitFinishMerge()
}

// gitAskDiscard asks before the changes of a file are thrown away.
func (a *App) gitAskDiscard(rel string, from ui.Element) {
	ch, ok := a.gitChange(rel)
	if !ok || a.gitReady() == nil {
		return
	}
	text := i18n.T("文档会变回上次提交的样子。现在的内容会放进「最近删除」，30 天内可以找回。")
	switch ch.Status {
	case spacegit.StatusAdded, spacegit.StatusUntracked:
		text = i18n.T("这个文件还没有提交过，放弃后会移到废纸篓，30 天内也可以在「最近删除」里找回。")
	case spacegit.StatusDeleted:
		text = i18n.T("文件会恢复成上次提交的样子。")
	}
	a.gitAsk(gitQuestion{
		title: fmt.Sprintf(i18n.T("放弃「%s」的改动？"), gitFileName(rel)), text: text,
		action: i18n.T("放弃改动"), danger: true, run: func() { a.gitDiscardFile(rel) },
	}, from)
}

func (a *App) gitChange(rel string) (spacegit.FileChange, bool) {
	for _, ch := range a.gitPanel.snap.Changes {
		if ch.Path == rel {
			return ch, true
		}
	}
	return spacegit.FileChange{}, false
}

// gitDiscardFile takes a file back to the last commit. What it held is copied
// to 最近删除 first, and 撤销 puts it back.
func (a *App) gitDiscardFile(rel string) {
	sp := a.gitReady()
	if sp == nil || a.gitPanel.snap.PendingMerge != nil || !a.flush() {
		return
	}
	ch, ok := a.gitChange(rel)
	full, err := vault.Resolve(sp.Root, rel)
	if !ok || err != nil {
		return
	}
	fresh := ch.Status == spacegit.StatusAdded || ch.Status == spacegit.StatusUntracked
	var was []byte
	var kept trashbin.Item
	switch {
	case ch.Status == spacegit.StatusDeleted:
	case fresh:
		if kept, ok = a.gitTrashFile(sp, rel, full); !ok {
			return
		}
	default:
		if was, err = os.ReadFile(full); err == nil {
			kept, err = a.bin.AddFile(sp.ID, sp.Name, sp.Root, rel, time.Now())
		}
		if err != nil {
			a.notify("没有放弃「%s」的改动，因为现在的内容留不下副本。%v", gitFileName(rel), err)
			return
		}
	}
	type result struct {
		clean []byte // what the file holds once its changes are gone
		err   error
	}
	gitRun(a, gitWorking, func(_ context.Context, root string) result {
		if err := spacegit.DiscardFile(root, rel, was); err != nil {
			return result{err: err}
		}
		clean, _ := os.ReadFile(full)
		return result{clean: clean}
	}, func(r result, d gitData) {
		a.gitFileChanged(sp, rel)
		a.gitEnd(d, gitCue{})
		if errors.Is(r.err, spacegit.ErrDirtyWorktree) {
			a.notify("「%s」刚刚又改过，没有放弃它的改动。", gitFileName(rel))
			return
		}
		if r.err != nil {
			a.notify("放弃「%s」的改动失败。%v", gitFileName(rel), r.err)
			return
		}
		done := fmt.Sprintf(i18n.T("已放弃「%s」的改动"), gitFileName(rel))
		if fresh && kept.ID == "" {
			a.gitToast(done, i18n.T("文件在系统的废纸篓里"), "", nil)
			return
		}
		a.gitToast(done, "", i18n.T("撤销"), func() {
			switch {
			case ch.Status == spacegit.StatusDeleted:
				if now, err := os.ReadFile(full); err != nil || !bytes.Equal(now, r.clean) {
					a.notify("「%s」又改过了，没有撤销。", gitFileName(rel))
					return
				}
				if err := a.trashItem(full); err != nil {
					a.notify("撤销失败。%v", err)
					return
				}
				a.forgetRemovedFile(sp, rel)
			case fresh:
				if at, err := a.restoreTrashItem(sp, kept); at == "" {
					a.notify("恢复「%s」失败。%v", gitFileName(rel), err)
					return
				}
			default:
				done := fsutil.Exclusive()
				now, err := os.ReadFile(full)
				clean := err == nil && bytes.Equal(now, r.clean)
				if clean {
					err = fsutil.WriteFileAtomic(full, was, 0o644)
				}
				done()
				if !clean {
					a.notify("「%s」又改过了，没有撤销。放弃的内容在「最近删除」里。", gitFileName(rel))
					return
				}
				if err != nil {
					a.notify("撤销失败。%v", err)
					return
				}
				_ = a.bin.Forget(kept)
			}
			a.gitFileChanged(sp, rel)
			a.refreshGitPanel()
		})
	})
}

// gitTrashFile moves a file that was never committed to the system's trash,
// with a copy for 最近删除 unless it is too large.
func (a *App) gitTrashFile(sp *space.Space, rel, full string) (trashbin.Item, bool) {
	kept, ok, comment, err := a.keepDeletedChecked(sp.ID, sp.Name, sp.Root, rel)
	if err != nil {
		a.notify("将 %s 移到废纸篓失败：%v", path.Base(rel), err)
		return kept, false
	}
	a.releasePDFHandles(sp, rel)
	item, assets, err := a.trashDocOrItemResult(sp, rel, full)
	if err != nil {
		a.reopenResidentPDFs(sp, rel)
		if ok {
			_ = a.bin.Forget(kept)
		}
		if comment != "" {
			comments.DiscardTrashBackup(sp.Root, comment)
		}
		a.notify("将 %s 移到废纸篓失败。%v", path.Base(rel), err)
		return kept, false
	}
	a.recordOSTrashPaths(&kept, ok, item, assets)
	a.forgetRemovedFile(sp, rel)
	return kept, true
}

// gitFileChanged has the app follow a file that an operation wrote.
func (a *App) gitFileChanged(sp *space.Space, rel string) {
	for _, d := range a.residentDocuments() {
		if d.space == sp && d.rel == rel {
			a.withDocument(d, a.checkDisk)
		}
	}
	a.invalidateConflictsCache()
	a.saveState()
	a.refreshTree()
	a.refreshSearch()
}

func (p *gitPanelState) node(hash string) *spacegit.CommitNode {
	for i := range p.timeline.Nodes {
		if p.timeline.Nodes[i].Hash == hash {
			return &p.timeline.Nodes[i]
		}
	}
	return nil
}

// gitLeaveBegun deletes a branch that going back started when it is left
// without a commit of its own: nobody made it, and nothing is lost with it.
func gitLeaveBegun(root string, begun *spacegit.Activity) bool {
	if begun == nil {
		return false
	}
	n, err := spacegit.BranchOnlyCommits(root, begun.Branch)
	return err == nil && n == 0 && spacegit.DeleteBranch(root, begun.Branch) == nil
}

// gitRewind goes back to an older version on a branch of its own, so that
// what came after it stays.
func (a *App) gitRewind(hash string, from ui.Element) {
	p := &a.gitPanel
	sp, node := a.gitReady(), p.node(hash)
	if sp == nil || node == nil || node.IsHead || p.snap.PendingMerge != nil || !a.flush() {
		return
	}
	when := gitWhen(node.When, a.gitNow())
	ask := func(n int) {
		a.gitAskCommit(n, gitFill(i18n.T("会先自动提交一次，再回到%s的版本，现在的内容不会丢。"), when),
			i18n.T("提交并回到这个版本"), from, func() { a.gitRewind(hash, ui.Element{}) })
	}
	if n := len(p.snap.Changes); n > 0 {
		ask(n)
		return
	}
	begun := a.gitBegun()
	old, head := p.snap.Branch, p.snap.HeadHash
	if begun != nil && begun.From != "" {
		old = begun.From
	}
	act := spacegit.Activity{
		Kind: spacegit.ActivityRewind, When: a.gitNow(), From: old, Head: head, Commit: hash, CommitTime: node.When,
	}
	type result struct {
		after int
		err   error
	}
	gitRun(a, gitWorking, func(_ context.Context, root string) result {
		tip := head
		if infos, err := spacegit.ListBranches(root); err == nil {
			for _, b := range infos {
				if b.Name == old {
					tip = b.Hash
				}
			}
		}
		branch, err := spacegit.RewindToCommit(root, hash)
		if err != nil {
			return result{err: err}
		}
		act.Branch = branch
		gitLeaveBegun(root, begun)
		_ = spacegit.LogActivity(root, act)
		n, _ := spacegit.CommitsAfter(root, hash, tip)
		return result{after: n}
	}, func(r result, d gitData) {
		if errors.Is(r.err, spacegit.ErrDirtyWorktree) {
			a.gitEnd(d, gitCue{})
			ask(len(d.snap.Changes))
			return
		}
		a.reloadOpenDocsForSpace(sp)
		a.refreshTree()
		if r.err != nil {
			a.gitEnd(d, gitCue{})
			a.gitMoveFailed("回到旧版本失败。%v", r.err)
			return
		}
		a.gitTab(false)
		p.expanded = ""
		if begun == nil {
			p.sides[old] = gitSideLeft
		}
		a.gitEnd(d, gitCue{})
		sub := ""
		if r.after > 0 {
			sub = gitPlural("%s 后面的 %d 个提交还在", old, r.after)
		}
		a.gitLater(260, func() {
			a.gitToast(gitFill(i18n.T("已回到%s的版本"), when), sub, fmt.Sprintf(i18n.T("切回 %s"), old), func() { a.gitSwitchBranch(old) })
		})
	})
}

// gitSwitchBranch goes to the newest version of another branch.
func (a *App) gitSwitchBranch(name string) {
	p := &a.gitPanel
	sp := a.gitReady()
	if sp == nil || name == p.snap.Branch || p.snap.PendingMerge != nil || !a.flush() {
		return
	}
	a.closeGitToast()
	ask := func(n int) {
		a.gitAskCommit(n, i18n.T("切换分支会更新文件夹里的文档，要先把现在的内容提交下来。"),
			i18n.T("提交并切换"), p.branchBtn, func() { a.gitSwitchBranch(name) })
	}
	if n := len(p.snap.Changes); n > 0 {
		ask(n)
		return
	}
	begun := a.gitBegun()
	old := p.snap.Branch
	act := spacegit.Activity{Kind: spacegit.ActivitySwitch, When: a.gitNow(), Branch: name, From: old, Head: p.snap.HeadHash}
	run := func() {
		if a.gitReady() == nil {
			return
		}
		gitRun(a, gitWorking, func(_ context.Context, root string) error {
			if err := spacegit.SwitchBranch(root, name); err != nil {
				return err
			}
			gitLeaveBegun(root, begun)
			_ = spacegit.LogActivity(root, act)
			return nil
		}, func(err error, d gitData) {
			if errors.Is(err, spacegit.ErrDirtyWorktree) {
				a.gitEnd(d, gitCue{})
				ask(len(d.snap.Changes))
				return
			}
			a.reloadOpenDocsForSpace(sp)
			a.refreshTree()
			if err != nil {
				a.gitEnd(d, gitCue{})
				a.gitMoveFailed("切换分支失败。%v", err)
				return
			}
			p.expanded = ""
			delete(p.sides, name)
			p.sides[old] = gitSideLeft
			a.gitEnd(d, gitCue{})
			a.gitLater(420, a.gitRevealHead)
		})
	}
	a.gitTab(false)
	if p.commits.rows[gitFoldKey(name)] == nil {
		run()
		return
	}
	// The commits of the branch unfold before the line reaches them.
	p.sides[name] = gitSideLeft
	a.gitRows(gitCue{})
	a.gitLater(190, run)
}

// gitRevealHead scrolls to the current version when it is out of sight.
func (a *App) gitRevealHead() {
	p := &a.gitPanel
	for _, k := range p.commits.order {
		if p.commits.rows[k].dot == gitDotCurrent {
			if el, ok := p.commits.at[k]; ok && !p.fx.still() {
				el.ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true,
					Animation: &ui.Animation{Duration: 240 * time.Millisecond, Ease: sideEase}})
			}
		}
	}
}

// gitCreateBranch starts the branch named in the card at the current version.
// Uncommitted changes go along.
func (a *App) gitCreateBranch() {
	p := &a.gitPanel
	name := strings.Join(strings.Fields(p.branchName), "-")
	sp := a.gitReady()
	if sp == nil || name == "" || p.snap.PendingMerge != nil ||
		slices.ContainsFunc(p.snap.Branches, func(b spacegit.BranchInfo) bool { return b.Name == name }) {
		return
	}
	begun := a.gitBegun()
	act := spacegit.Activity{Kind: spacegit.ActivityCreate, When: a.gitNow(), Branch: name, From: p.snap.Branch, Head: p.snap.HeadHash}
	gitRun(a, gitWorking, func(_ context.Context, root string) error {
		if err := spacegit.CreateBranch(root, name); err != nil {
			return err
		}
		gitLeaveBegun(root, begun)
		_ = spacegit.LogActivity(root, act)
		return nil
	}, func(err error, d gitData) {
		if err != nil {
			a.gitEnd(d, gitCue{})
			if strings.Contains(err.Error(), "invalid branch name") {
				a.notify("分支名里不能有 ~ ^ : ? * [ \\ 这些符号，也不能以点或斜杠结尾。")
			} else {
				a.notify("新建分支失败。%v", err)
			}
			return
		}
		a.closeBranchCard()
		a.gitTab(false)
		a.gitEnd(d, gitCue{})
		p.commits.greet(p.fx, p.commits.keyOf(gitCommitKey(d.snap.HeadHash)))
	})
}

func (a *App) openBranchCard() {
	a.gitPanel.branchOpen, a.gitPanel.branchName = true, ""
	a.modelChanged()
}

func (a *App) closeBranchCard() {
	a.gitPanel.branchOpen, a.gitPanel.branchName = false, ""
	a.modelChanged()
}

// gitAskDelete asks before a branch is deleted, saying what is lost with it.
func (a *App) gitAskDelete(name string) {
	sp := a.gitReady()
	if sp == nil || name == a.gitPanel.snap.Branch {
		return
	}
	root := sp.Root
	gitDo(a, func() int {
		n, err := spacegit.BranchOnlyCommits(root, name)
		if err != nil {
			return -1
		}
		return n
	}, func(n int) {
		text := i18n.T("这个分支上的提交在别的分支上也有，删除以后不会丢内容。")
		if n > 0 {
			text = gitPlural("有 %d 个提交只在这个分支上，删除以后就找不回来了。", n)
		} else if n < 0 {
			text = i18n.T("只在这个分支上的提交，删除以后就找不回来了。")
		}
		a.gitAsk(gitQuestion{
			title: fmt.Sprintf(i18n.T("删除分支 %s？"), name), text: text, action: i18n.T("删除"),
			danger: true, left: true, run: func() { a.gitDeleteBranch(name) },
		}, a.gitPanel.branchBtn)
	})
}

func (a *App) gitDeleteBranch(name string) {
	p := &a.gitPanel
	if a.gitReady() == nil {
		return
	}
	act := spacegit.Activity{Kind: spacegit.ActivityDelete, When: a.gitNow(), Branch: name, Head: p.snap.HeadHash}
	gitRun(a, gitWorking, func(_ context.Context, root string) error {
		if err := spacegit.DeleteBranch(root, name); err != nil {
			return err
		}
		_ = spacegit.LogActivity(root, act)
		return nil
	}, func(err error, d gitData) {
		a.gitEnd(d, gitCue{})
		if err != nil {
			a.notify("删除分支失败。%v", err)
			return
		}
		delete(p.sides, name)
		a.gitLater(gitLeave, func() { a.gitToast(fmt.Sprintf(i18n.T("已删除分支 %s"), name), "", "", nil) })
	})
}

// gitTab shows the versions, or what happened.
func (a *App) gitTab(activity bool) {
	p := &a.gitPanel
	if p.activity == activity {
		return
	}
	p.activity = activity
	l := p.commits
	if activity {
		l = p.events
	}
	l.settle()
	l.rev.Set(l.rev.Peek() + 1)
	a.side.layout.ease(sideTimeline, 170*time.Millisecond)
	l.arrive(p.fx)
	a.modelChanged()
}

// gitFold shows or hides the commits of a branch left behind.
func (a *App) gitFold(name string) {
	p := &a.gitPanel
	if p.sides[name] == gitSideOpen {
		delete(p.sides, name)
	} else {
		p.sides[name] = gitSideOpen
	}
	p.commits.hold(p.fx, 170)
	a.gitRows(gitCue{})
}

// gitMore reads older versions and what happened before.
func (a *App) gitMore() {
	p := &a.gitPanel
	if p.busy != gitIdle {
		return
	}
	p.limit += gitPage
	p.commits.older, p.events.older = !p.activity, p.activity
	a.refreshGitPanel()
}

// gitResolve opens a file that both sides changed for the user to decide.
func (a *App) gitResolve(rel string) {
	sp, pm := a.gitReady(), a.gitPanel.snap.PendingMerge
	if sp == nil || pm == nil {
		return
	}
	for _, cf := range pm.Conflicts {
		if cf.Path == rel {
			a.openMergeForGitConflict(sp, cf)
			return
		}
	}
}

// gitOpenNextConflict opens the first file whose sides can be put together.
func (a *App) gitOpenNextConflict() {
	sp := a.gitSpace()
	pm := a.gitPanel.snap.PendingMerge
	if sp == nil || pm == nil {
		return
	}
	for _, cf := range pm.Conflicts {
		if !cf.Binary {
			a.openMergeForGitConflict(sp, cf)
			return
		}
	}
}

func mapGitFileStatus(st spacegit.FileStatus) merge.FileStatus {
	switch st {
	case spacegit.StatusAdded, spacegit.StatusUntracked:
		return merge.StatusAdded
	case spacegit.StatusDeleted:
		return merge.StatusDeleted
	case spacegit.StatusConflicted:
		return merge.StatusConflict
	default:
		return merge.StatusModified
	}
}

// gitShowDiff opens the differences read by read in the window for them.
func (a *App) gitShowDiff(title, rel string, st merge.FileStatus, read func(root string) (oldText, newText string, err error)) {
	sp := a.gitSpace()
	if sp == nil {
		return
	}
	type diff struct {
		from, to string
		err      error
	}
	root := sp.Root
	gitDo(a, func() diff {
		from, to, err := read(root)
		return diff{from, to, err}
	}, func(d diff) {
		if d.err != nil {
			a.notify("无法读取差异：%v", d.err)
			return
		}
		a.openGitFileDiff(sp, title, rel, d.from, d.to, st)
	})
}

func (a *App) gitOpenWorkingDiff(rel string) {
	st := merge.StatusModified
	if ch, ok := a.gitChange(rel); ok {
		st = mapGitFileStatus(ch.Status)
	}
	a.gitShowDiff(rel, rel, st, func(root string) (string, string, error) {
		from, to, _, err := spacegit.WorkingFileDiff(root, rel)
		return from, to, err
	})
}

func (a *App) gitOpenCommitDiff(hash, rel string) {
	a.gitShowDiff(rel+" · "+hash[:min(7, len(hash))], rel, merge.StatusModified, func(root string) (string, string, error) {
		from, to, _, err := spacegit.CommitFileDiff(root, hash, rel)
		return from, to, err
	})
}

func (a *App) reloadOpenDocsForSpace(sp *space.Space) {
	if sp == nil {
		return
	}
	for _, d := range a.residentDocuments() {
		if d.space == sp {
			a.withDocument(d, a.checkDisk)
		}
	}
}
