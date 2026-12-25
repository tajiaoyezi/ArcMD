package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Ciao1019/ArcMD/internal/comments"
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
	// gitNetworkTimeout is how long the remote may take to answer a question.
	// A push or a pull takes as long as it goes on.
	gitNetworkTimeout = 30 * time.Second
	// gitPatience is how long closing the app waits for an operation.
	gitPatience = 10 * time.Second
	// gitFrame is enough time for what changed to show.
	gitFrame = 32 * time.Millisecond
	// gitSoon is how long an operation takes before the buttons that wait for
	// it show that, and gitTwice how close a second click counts as part of a
	// double click.
	gitSoon  = 300 * time.Millisecond
	gitTwice = 400 * time.Millisecond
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

// gitAway is a push or a pull that goes on while its space is not current.
type gitAway struct {
	busy   gitBusy
	op     *gitOp
	cancel context.CancelFunc
}

// gitFailure is what went wrong last, for the last line of the panel.
type gitFailure struct {
	kind   gitBusy
	why    string
	remote bool // the settings of the remote may help
	final  bool // trying again does not
}

// gitQuestion asks before something that changes files or loses commits.
type gitQuestion struct {
	title, text, action string
	danger              bool
	left                bool // it is aligned with the left of what it points to
	run                 func()
	// at is what it points to in the panel, once it was shown: a panel that is
	// made anew has nothing there yet.
	at ui.Rect
}

type gitDraft struct {
	msg, body string
	note      bool
}

type gitPanelState struct {
	open     bool
	activity bool // shows what happened instead of the versions
	spaceID  string

	// The cards tell about snap; edited is when its files were written, and
	// changeAt where each is among its changes.
	snap     spacegit.RepoSnapshot
	edited   map[string]time.Time
	changeAt map[string]int
	loadErr  string

	// The timelines tell about these. They run ahead of the cards while a
	// pull brings its commits in one after another.
	timeline        spacegit.Timeline
	branch, origin  string
	author          string
	pending         *gitPending
	brought         map[string]int // the newest commit of pending to change a file
	log             []spacegit.Activity
	limit           int
	commits, events *gitList
	sides           map[string]gitSide
	expanded        string // the version that shows its files
	fx              *gitFX

	busy     gitBusy
	begun    time.Time // when the operation or the question began, by the clock of the motions
	op       *gitOp
	failed   *gitFailure
	cancelOp context.CancelFunc // of a push or a pull that was not canceled yet
	canceled bool               // it was, and has not ended
	opID     uint64
	leaving  []func() // what gitLater waits with, for when the space is left first

	// running counts the operations of each space that have not ended, also of
	// one that is no longer current. left says that the one of this space began
	// before the space was left for a while: only its end will be known. away
	// are the pushes and pulls of the other spaces. missed are files that went
	// during an operation, and rested is what waits for all of them to end.
	running map[string]int
	left    bool
	away    map[string]gitAway
	missed  map[string][]string
	rested  func()
	// awayPins are the pins of each space that are known to be in another
	// version of it only.
	awayPins map[string]string

	// reads numbers what is read from the repository. reading is the one on
	// its way, 0 without one, and again says to read once more after it, whole
	// that this is for the timelines too. stale is when files changed during
	// an operation, look says that the remote should be asked for news, and
	// after what to do once the repository is read.
	reads, reading uint64
	again, whole   bool
	stale          time.Time
	look           bool
	refreshQueued  bool
	after          func()
	checked        map[string]time.Time
	stopCheck      context.CancelFunc

	commitMsg, commitBody string
	noteOpen              bool
	pushAfter             bool // committing also pushes
	drafts                map[string]gitDraft
	allFiles, allMerged   bool   // the lists show all their files
	allOf                 string // and so does this version

	branchOpen  bool
	branchFocus bool // the name of the new branch takes the keys
	branchName  string
	question    *gitQuestion
	from        ui.Element // what the question points to
	asker       string     // the version whose button asked it
	branchBtn   ui.Element
	footBtn     ui.Element
	message     ui.Element

	remote gitRemoteModalState
	saves  sync.Map // the *gitSaved of each space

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

// gitBackground runs work in the background and then, in the window, what it
// returns. Without a window it waits for the work.
func (a *App) gitBackground(work func() (done func())) {
	switch {
	case a.gitPanel.background != nil:
		a.gitPanel.background(work)
	case a.win == nil:
		work()()
	default:
		go func() { a.win.Update(work()) }()
	}
}

// gitDo runs work in the background and then done in the window, unless the
// space is no longer the current one.
func gitDo[T any](a *App, work func() T, done func(T)) {
	sp := a.gitSpace()
	if sp == nil {
		return
	}
	id := sp.ID
	a.gitBackground(func() func() {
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
		p.running, p.missed, p.awayPins = map[string]int{}, map[string][]string{}, map[string]string{}
		p.away = map[string]gitAway{}
	}
}

// gitShow has the panel tell what d holds, the rows moving as cue says.
func (a *App) gitShow(d gitData, cue gitCue) {
	a.gitShowRows(d, cue)
	a.gitShowCards(d)
}

// gitShowCards has the cards tell what d holds. Where it could not be read
// whole, what was read before is better.
func (a *App) gitShowCards(d gitData) {
	p := &a.gitPanel
	p.loadErr = ""
	if d.err != nil {
		p.loadErr = gitWhy(d.err)
		if !d.whole && (p.snap.IsRepo || !d.snap.IsRepo) && !errors.Is(d.err, spacegit.ErrFilters) {
			a.modelChanged()
			return
		}
	}
	p.snap, p.edited = d.snap, d.edited
	if p.snap.PendingMerge == nil && p.failed != nil && p.failed.kind == gitCommitting {
		p.failed = nil // another program has ended the merge
	}
	p.changeAt = make(map[string]int, len(p.snap.Changes))
	for i, ch := range p.snap.Changes {
		p.changeAt[ch.Path] = i
	}
	if n := len(p.snap.Changes); n <= gitFewFiles {
		p.allFiles = false
	}
	a.modelChanged()
}

func (a *App) gitShowRows(d gitData, cue gitCue) {
	p := &a.gitPanel
	if !d.whole || d.err != nil {
		return
	}
	was := p.pending
	p.timeline, p.branch, p.origin, p.log, p.author, p.pending = d.timeline, d.snap.Branch, d.snap.RemoteName, d.log, d.author, d.pending
	p.brought = nil
	if p.pending != nil {
		p.brought = map[string]int{}
		for i, n := range p.timeline.Nodes {
			if n.Incoming {
				for _, ch := range n.Files {
					p.brought[ch.Path] = i
				}
			}
		}
	}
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

// leaveGitSpace forgets the repository of the space that was current. A push
// or a pull goes on, and shows again when the user comes back.
func (a *App) leaveGitSpace(next string) {
	p := &a.gitPanel
	p.ensure()
	switch {
	case p.cancelOp == nil:
	case p.spaceID != next:
		p.away[p.spaceID] = gitAway{p.busy, p.op, p.cancelOp}
	default:
		p.cancelOp()
	}
	if p.stopCheck != nil {
		p.stopCheck()
	}
	if p.spaceID != "" {
		p.drafts[p.spaceID] = gitDraft{p.commitMsg, p.commitBody, p.noteOpen}
	}
	var leaving []func()
	if p.spaceID != next {
		a.closeGitToast() // its button is about the space that was left
		leaving = p.leaving
	}
	p.leaving = nil
	draft := p.drafts[next]
	p.spaceID = next
	p.commitMsg, p.commitBody, p.noteOpen = draft.msg, draft.body, draft.note
	p.snap, p.edited, p.changeAt, p.loadErr = spacegit.RepoSnapshot{}, nil, nil, ""
	p.timeline, p.branch, p.pending, p.brought, p.log = spacegit.Timeline{}, "", nil, nil, nil
	p.commits, p.events = newGitList(false), newGitList(true)
	p.sides, p.limit, p.expanded, p.allFiles, p.allMerged = map[string]gitSide{}, gitPage, "", false, false
	p.busy, p.op, p.failed, p.cancelOp, p.canceled, p.stopCheck = gitIdle, nil, nil, nil, false, nil
	if p.left = p.running[next] > 0; p.left {
		p.busy = gitWorking
		if w, ok := p.away[next]; ok {
			p.busy, p.op, p.cancelOp = w.busy, w.op, w.cancel
		}
	}
	delete(p.away, next)
	p.opID++
	p.reading, p.again, p.whole = 0, false, false
	p.stale, p.look, p.after = time.Time{}, p.open, nil
	p.branchOpen, p.branchName, p.question = false, "", nil
	for _, fn := range leaving {
		fn()
	}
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
		p.sides, p.limit, p.expanded, p.allFiles, p.allMerged = map[string]gitSide{}, gitPage, "", false, false
		p.commits.placed, p.events.placed = false, false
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
	p.after = do
	a.openGitPanel()
	if p.after != nil && (p.commits.filled || !p.snap.IsRepo) {
		p.after = nil
		do()
	}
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
	if p.busy != gitIdle && p.busy != gitReading && !p.left {
		p.stale = time.Now()
		return
	}
	if p.reading != 0 {
		// Files may change faster than a large repository can be read.
		p.again, p.whole = true, p.whole || whole
		return
	}
	limit := 0
	if whole {
		limit = p.limit
	}
	p.reads++
	n, root := p.reads, sp.Root
	p.reading = n
	gitDo(a, func() gitData { return readGit(root, limit) }, func(d gitData) {
		if p.reading != n {
			return // an operation changed the repository since
		}
		p.reading = 0
		if p.again {
			whole := p.whole
			p.again, p.whole = false, false
			defer a.refreshGitState(whole)
		}
		if d.whole && !p.commits.filled {
			a.side.layout.ease(sideTimeline, 170*time.Millisecond)
		}
		a.gitShow(d, gitCue{})
		if d.err != nil {
			p.after = nil // it would come as a surprise later
		}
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
	ctx, cancel := context.WithCancel(context.Background())
	p.stopCheck = cancel
	gitDo(a, func() bool {
		defer cancel()
		soon, late := context.WithTimeout(ctx, gitNetworkTimeout)
		defer late()
		moved, err := spacegit.RemoteMoved(soon, root, cfg)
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
	if sp == nil || sp.ID != p.spaceID || !p.snap.IsRepo || p.busy != gitIdle && p.busy != gitReading || p.rested != nil {
		return nil
	}
	return sp
}

// gitRun changes the repository in the background. The panel is busy with
// kind until finish has called gitFree; finish takes what work returned and
// what the repository holds then, so that the panel changes once. When the
// space was left meanwhile only its documents follow, and away, if there is
// one, takes what work returned.
func gitRun[T any](a *App, kind gitBusy, work func(ctx context.Context, root string) T, finish func(res T, d gitData), away ...func(res T)) {
	p := &a.gitPanel
	sp := a.gitSpace()
	keys := a.sideHasFocus() || p.question != nil
	if p.stopCheck != nil {
		p.stopCheck()
		p.stopCheck = nil
	}
	a.closeGitToast() // its button is about what was there before
	p.busy, p.begun, p.canceled, p.failed, p.question, p.leaving = kind, a.gitClockNow(), false, nil, nil, nil
	p.opID++
	p.reading, p.again, p.whole = 0, false, false
	id, root, limit := p.opID, sp.Root, max(p.limit, gitPage)
	ctx, cancel := context.WithCancel(context.Background())
	if kind == gitPushing || kind == gitPulling {
		p.cancelOp = cancel
	}
	p.running[sp.ID]++
	if a.mainCtx != nil {
		a.mainCtx.After(gitSoon, a.modelChanged)
	}
	a.modelChanged()
	a.gitBackground(func() func() {
		defer cancel()
		res := work(ctx, root)
		read := time.Now()
		data := readGit(root, limit)
		return func() {
			a.gitEnded(sp)
			a.followNames(sp)
			a.reloadOpenDocsForSpace(sp)
			if p.opID == id {
				if p.cancelOp, p.canceled = nil, false; p.stale.Before(read) {
					p.stale = time.Time{}
				}
				finish(res, data)
				if keys {
					a.sideRefocus(kind)
				}
			} else {
				a.gitBack(sp)
				for _, tell := range away {
					tell(res)
				}
			}
			a.gitRest()
		}
	})
}

// gitBack has the panel show sp again after an operation that began before the
// space was left, in case the user is back.
func (a *App) gitBack(sp *space.Space) {
	p := &a.gitPanel
	if p.spaceID == sp.ID {
		a.refreshTree()
		p.busy, p.op, p.cancelOp, p.canceled, p.left = gitIdle, nil, nil, false, false
		a.refreshGitState(p.open)
	}
}

// gitRest runs what waits for the end of all operations when none is left.
func (a *App) gitRest() {
	a.modelChanged()
	p := &a.gitPanel
	if then := p.rested; then != nil && len(p.running) == 0 {
		p.rested = nil
		then()
	}
}

// sideHasFocus reports whether something in the side panel takes the keys.
func (a *App) sideHasFocus() bool {
	l := a.side.layout
	return l != nil && l.layer.Valid() && ui.Untrack(l.layer.FocusWithin)
}

// sideRefocus gives the keyboard back to the panel when an operation took the
// button away that had it. A push and a pull keep theirs.
func (a *App) sideRefocus(kind gitBusy) {
	if a.mainCtx == nil || kind == gitPushing || kind == gitPulling {
		return
	}
	p := &a.gitPanel
	a.mainCtx.After(gitFrame, func() {
		if !a.sideOpen() || a.sideHasFocus() || a.mainCtx.FocusTakesText() || a.mainCtx.FocusInOverlay() {
			return
		}
		current := ui.Element{}
		for k, r := range p.commits.rows {
			if el, ok := p.commits.at[k]; ok && r.dot == gitDotCurrent && !p.activity {
				current = el
			}
		}
		next := []ui.Element{p.message, p.footBtn, current}
		if kind == gitWorking {
			next = []ui.Element{current, p.message, p.footBtn}
		}
		for _, el := range next {
			if el.Valid() && el.Bounds().W > 0 {
				el.Focus(ui.FocusOptions{PreventScroll: true})
				return
			}
		}
	})
}

// gitSoonAfter reports whether an operation or a question began a moment ago:
// a click then may be the second half of a double click on what began it.
func (a *App) gitSoonAfter() bool {
	return a.gitClockNow().Sub(a.gitPanel.begun) < gitTwice
}

// gitEnded counts an operation of sp as over.
func (a *App) gitEnded(sp *space.Space) {
	p := &a.gitPanel
	if p.running[sp.ID]--; p.running[sp.ID] > 0 {
		return
	}
	delete(p.running, sp.ID)
	delete(p.away, sp.ID)
	delete(p.awayPins, sp.ID)
	missed := p.missed[sp.ID]
	delete(p.missed, sp.ID)
	a.forgetMissing(sp, missed)
}

// waitForGit has then wait for the operations that run, and reports whether
// any does. The app must not end while one writes files: they would be partly
// of one version and partly of another. A push or a pull stops where it can.
func (a *App) waitForGit(then func()) bool {
	p := &a.gitPanel
	if len(p.running) == 0 {
		return false
	}
	a.cancelGitOp()
	for _, w := range p.away {
		w.cancel()
	}
	p.rested = then
	if a.mainCtx != nil {
		a.mainCtx.After(gitPatience, func() {
			if then := p.rested; then != nil {
				p.rested, p.running = nil, map[string]int{}
				then()
			}
		})
	}
	return true
}

// gitFree ends an operation, and reads what changed during it.
func (a *App) gitFree() {
	p := &a.gitPanel
	p.busy, p.op, p.cancelOp = gitIdle, nil, nil
	if !p.stale.IsZero() {
		p.stale = time.Time{}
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
// moves. Another operation or another space drops it. A step that must not be
// lost has left, which runs when the space is left first.
func (a *App) gitLater(ms float32, fn func(), left ...func()) {
	p := &a.gitPanel
	if ms <= 0 || p.fx.still() || a.mainCtx == nil {
		fn()
		return
	}
	id := p.opID
	if left != nil {
		p.leaving = left
	}
	a.mainCtx.After(millis(ms), func() {
		if p.opID == id {
			if left != nil {
				p.leaving = nil
			}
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

// gitStop is the button that stops a push or a pull. It takes the place of the
// one that began it, where a double click would press it too.
func (a *App) gitStop() {
	if !a.gitSoonAfter() {
		a.cancelGitOp()
	}
}

// cancelGitOp has a push or a pull stop, unless all that is left of it is on
// this machine. How it ended tells which.
func (a *App) cancelGitOp() {
	p := &a.gitPanel
	if p.cancelOp == nil {
		return
	}
	p.cancelOp()
	p.cancelOp, p.canceled = nil, true
	a.modelChanged()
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
	a.showSide()
	p := &a.gitPanel
	p.question, p.from, p.asker, p.begun = &q, from, "", a.gitClockNow()
	a.modelChanged()
}

// gitAskCommit offers to commit n changes before what would overwrite them. An
// open merge comes first, and the foot of the panel tells how it goes on.
func (a *App) gitAskCommit(n int, text, action string, from ui.Element, then func()) {
	if a.gitPanel.snap.PendingMerge != nil {
		return
	}
	a.gitAsk(gitQuestion{
		title: gitPlural("先提交现在的 %d 个改动？", n), text: text, action: action,
		run: func() {
			if !a.flush() {
				return
			}
			a.gitCommitDraft(func() { a.gitLater(320, then) })
		},
	}, from)
}

// gitCommitDraft commits with the message in the panel. One that is written
// while the commit is made stays for the next.
func (a *App) gitCommitDraft(done func(), left ...func(node spacegit.CommitNode)) {
	p := &a.gitPanel
	id, title, body := p.spaceID, p.commitMsg, p.commitBody
	used := func() {
		if d := p.drafts[id]; d.msg == title && d.body == body {
			delete(p.drafts, id)
		}
		if p.spaceID == id && p.commitMsg == title && p.commitBody == body {
			p.commitMsg, p.commitBody, p.noteOpen = "", "", false
		}
	}
	a.gitCommit(strings.TrimSpace(title), strings.TrimSpace(body), func() {
		used()
		done()
	}, func(node spacegit.CommitNode) {
		used()
		for _, fn := range left {
			fn(node)
		}
	})
}

// gitWhy says why Git did not do something here, in plain words when it knows
// some.
func gitWhy(err error) string {
	if why := gitKnown(err); why != "" {
		return why
	}
	return err.Error()
}

func gitKnown(err error) string {
	way, name := new(spacegit.InTheWayError), new(spacegit.NameError)
	taken, open := new(spacegit.BranchTakenError), new(spacegit.BranchOpenError)
	keep := new(gitKeepError)
	switch {
	case errors.As(err, &keep) && trashbin.TooLarge(err):
		return fmt.Sprintf(i18n.T("「%s」超过 200 MB，「最近删除」不保留这么大的副本。"), gitFileName(keep.rel))
	case errors.As(err, &way):
		text := i18n.T("文件夹里已经有「%s」，而且它不在任何提交里。请先给它改名或移走，免得被覆盖。")
		switch way.Is {
		case spacegit.IsFolder:
			text = i18n.T("「%s」在这里是文件夹，在那个版本里是文件。请先给它改名或移走，再试一次。")
		case spacegit.IsNoFolder:
			text = i18n.T("「%s」在那个版本里是文件夹，在这里不是。请先给它改名或移走，再试一次。")
		}
		return fmt.Sprintf(text, way.Path)
	case errors.As(err, &open):
		return fmt.Sprintf(i18n.T("分支「%s」正在另一个文件夹里使用：%s。请先在那边切换到别的分支。"), open.Name, open.Folder)
	case errors.As(err, &name):
		return fmt.Sprintf(i18n.T("那个版本里有一个文件叫「%s」，这台电脑不能用这样的名字。请先在别的电脑上给它改名。"), name.Path)
	case errors.As(err, &taken):
		return fmt.Sprintf(i18n.T("已经有分支「%s」，不能再用这个名字。"), taken.Name)
	case errors.Is(err, spacegit.ErrUnfinished):
		return i18n.T("另一个 Git 程序在这个文件夹里还有没做完的操作，例如合并。请先在那个程序里完成或取消。")
	case errors.Is(err, spacegit.ErrBranchMoved):
		return i18n.T("另一个 Git 程序刚刚在这个分支上提交过。请再试一次。")
	case errors.Is(err, spacegit.ErrDirtyWorktree):
		return i18n.T("文件夹里的内容刚刚又变了，还没有提交。请再试一次。")
	case errors.Is(err, spacegit.ErrMergeHeadMoved):
		return i18n.T("合并开始以后，另一个 Git 程序换了版本，这次合并接不上了。请放弃合并，再拉取一次。")
	case errors.Is(err, spacegit.ErrShallow):
		return i18n.T("这个文件夹里只有最近的提交，找不到两边共同的版本，所以不能合并。请先用别的 Git 程序取回全部提交。")
	case errors.Is(err, spacegit.ErrDetached):
		return i18n.T("现在不在任何分支上。请先新建一个分支，再推送或拉取。")
	case errors.Is(err, spacegit.ErrFilters):
		return i18n.T("这个仓库的文件要经过 Git LFS 这样的附加程序，ArcMD 还不支持。请改用别的 Git 程序。")
	case errors.Is(err, spacegit.ErrNotSupported):
		return i18n.T("这个仓库用了 ArcMD 还不支持的 Git 功能，例如只取回一部分文件。请改用别的 Git 程序。")
	case errors.Is(err, spacegit.ErrSparse):
		return i18n.T("这个文件夹里只取出了一部分文件，ArcMD 还不能在这里换版本或拉取。请改用别的 Git 程序。")
	case errors.Is(err, spacegit.ErrBrokenBranch):
		return i18n.T("有一个分支的记录损坏了，读不出它停在哪个提交，可能是断电造成的。请先用别的 Git 程序修复。")
	}
	if at := gitHeldFile(err); at != "" {
		return fmt.Sprintf(i18n.T("不能改写「%s」，它可能正被别的程序使用。请关掉那个程序，再试一次。"), at)
	}
	return ""
}

// gitHeldFile returns the file that could not be written or removed because of
// another program, or because of what it allows, if that is what err tells.
func gitHeldFile(err error) string {
	file, move := new(fs.PathError), new(os.LinkError)
	at, why := "", error(nil)
	switch {
	case errors.As(err, &file):
		at, why = file.Path, file.Err
	case errors.As(err, &move):
		at, why = move.New, move.Err
	}
	const sharing, locked = syscall.Errno(32), syscall.Errno(33) // on Windows
	if errors.Is(why, fs.ErrPermission) || runtime.GOOS == "windows" && (why == sharing || why == locked) {
		return filepath.Base(at)
	}
	return ""
}

// gitReason says in plain words why a push or a pull did not work, and whether
// the settings of the remote may help.
func gitReason(err error, cfg spacegit.RemoteConfig) (why string, remote bool) {
	if why := gitKnown(err); why != "" {
		return why, false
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
	file := new(fs.PathError)
	return err.Error(), !errors.As(err, &file)
}

// gitFailureOf tells why a push or a pull failed.
func gitFailureOf(kind gitBusy, err error, cfg spacegit.RemoteConfig) *gitFailure {
	why, remote := gitReason(err, cfg)
	return &gitFailure{kind: kind, why: why, remote: remote}
}

// gitFailedAway tells that a push or a pull failed whose space was left before.
func (a *App) gitFailedAway(sp *space.Space, kind gitBusy, err error, cfg spacegit.RemoteConfig) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	f := gitFailureOf(kind, err, cfg)
	if errors.Is(err, spacegit.ErrDirtyWorktree) {
		f.why = i18n.T("拉取会更新文件夹里的文档，要先把现在的内容提交下来。")
	}
	switch {
	case a.gitPanel.spaceID == sp.ID:
		a.gitPanel.failed = f
	case kind == gitPulling:
		a.notify("「%s」拉取失败。%v", sp.Name, f.why)
	default:
		a.notify("「%s」推送失败。%v", sp.Name, f.why)
	}
}

func (a *App) gitInitRepo() {
	p := &a.gitPanel
	sp := a.gitSpace()
	if sp == nil || p.busy != gitIdle || !a.flush() {
		return
	}
	if spacegit.IsRepo(sp.Root) { // another program was faster
		a.refreshGitPanel()
		return
	}
	cfg := a.loadGitRemoteConfig(sp)
	start, act := a.gitClockNow(), spacegit.Activity{Kind: spacegit.ActivityInit, When: a.gitNow()}
	failed := func(err error) {
		if err != nil {
			a.notify("开启 Git 失败。%v", gitWhy(err))
		}
	}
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
		if failed(err); err != nil {
			a.gitFree()
			return
		}
		a.gitLater(a.gitShownFor(start), func() {
			a.refreshTree()
			a.gitShowCards(d)
			p.commits.filled, p.events.filled = true, true
			a.gitLater(260, func() { a.gitEnd(d, gitCue{}) })
		})
	}, failed)
}

// gitClockNow is the time motions go by.
func (a *App) gitClockNow() time.Time {
	if a.mainCtx != nil {
		return a.mainCtx.Now()
	}
	return a.now
}

// gitCommit commits everything, a merge whose files are all decided too, and
// runs done when that worked, or left when the space was left meanwhile. An
// empty title is one that counts the files.
func (a *App) gitCommit(title, body string, done func(), left func(node spacegit.CommitNode)) {
	p := &a.gitPanel
	sp := a.gitReady()
	if sp == nil {
		return
	}
	begun, merging := a.gitBegun(), p.pending
	type result struct {
		node spacegit.CommitNode
		err  error
	}
	why := func(err error) string {
		if name := new(spacegit.NameError); errors.As(err, &name) {
			return fmt.Sprintf(i18n.T("Git 不能保存叫「%s」的文件，请先给它改名。"), name.Path)
		}
		return gitWhy(err)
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
			p.failed = &gitFailure{kind: gitCommitting, why: gitWhy(r.err), final: errors.Is(r.err, spacegit.ErrMergeHeadMoved)}
		default:
			a.notify("提交失败。%v", why(r.err))
		}
	}, func(r result) {
		switch {
		case r.err == nil:
			left(r.node)
		case !errors.Is(r.err, spacegit.ErrNothingToCommit):
			a.notify("「%s」提交失败。%v", sp.Name, why(r.err))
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
	if !p.pushAfter {
		a.gitCommitDraft(func() {})
		return
	}
	sp, act := a.gitSpace(), a.gitPushAct()
	a.gitCommitDraft(func() {
		act := a.gitPushAct()
		a.gitLater(160, func() { a.gitStartPush(true) }, func() { a.gitPushLeft(sp, act) })
	}, func(node spacegit.CommitNode) {
		act.Count, act.Head = act.Count+1, node.Hash
		a.gitPushLeft(sp, act)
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
	}, func(spacegit.CommitNode) {})
}

func (a *App) gitMergedToast(n int, by string) {
	sub := ""
	if n > 0 && by != "" {
		sub = gitPlural("来自 %s 的 %d 个提交", by, n)
	}
	a.gitToast(i18n.T("合并完成，已经自动提交"), sub, i18n.T("推送"), a.gitPush)
}

// gitNeedsBranch has the user start a branch when the open version is on none:
// a push or a pull would not know where to.
func (a *App) gitNeedsBranch() bool {
	if !a.gitPanel.snap.Detached {
		return false
	}
	a.showSide()
	a.openBranchCard()
	a.gitToast(i18n.T("现在不在任何分支上"), i18n.T("新建一个分支，就可以推送和拉取了"), "", nil)
	return true
}

func (a *App) gitPush() { a.gitStartPush(false) }

// gitPushAct is what the activity tells of a push that begins now.
func (a *App) gitPushAct() spacegit.Activity {
	p := &a.gitPanel
	return spacegit.Activity{
		Kind: spacegit.ActivityPush, When: a.gitNow(), Branch: p.snap.Branch, Remote: p.snap.RemoteName,
		Count: p.timeline.Ahead, Head: p.snap.HeadHash, Author: p.author,
	}
}

func gitPushNow(ctx context.Context, root string, cfg spacegit.RemoteConfig, act spacegit.Activity) error {
	_, err := spacegit.Push(ctx, root, cfg)
	switch {
	case err == nil:
	case errors.Is(err, context.Canceled):
		act.Result = spacegit.ActivityCanceled
	default:
		act.Result = spacegit.ActivityFailed
	}
	_ = spacegit.LogActivity(root, act)
	return err
}

// gitPushLeft pushes what was committed for that in a space the user left
// before the push began.
func (a *App) gitPushLeft(sp *space.Space, act spacegit.Activity) {
	p := &a.gitPanel
	if p.rested != nil {
		return // the app is closing
	}
	cfg := a.loadGitRemoteConfig(sp)
	ctx, cancel := context.WithCancel(context.Background())
	p.running[sp.ID]++
	if p.spaceID == sp.ID {
		p.busy, p.op, p.cancelOp, p.left = gitPushing, &gitOp{act}, cancel, true
	} else {
		p.away[sp.ID] = gitAway{gitPushing, &gitOp{act}, cancel}
	}
	a.gitBackground(func() func() {
		defer cancel()
		err := gitPushNow(ctx, sp.Root, cfg, act)
		return func() {
			a.gitEnded(sp)
			a.gitBack(sp)
			a.gitFailedAway(sp, gitPushing, err, cfg)
			a.gitRest()
		}
	})
}

// gitStartPush pushes the current branch. The activity tells it from the
// start, and then how it ended.
func (a *App) gitStartPush(committed bool) {
	p := &a.gitPanel
	sp := a.gitReady()
	if sp == nil || !p.snap.HasHead || p.snap.PendingMerge != nil || a.gitNeedsBranch() {
		return
	}
	if p.snap.RemoteURL == "" {
		a.openGitRemoteModal()
		return
	}
	cfg, start, act := a.loadGitRemoteConfig(sp), a.gitClockNow(), a.gitPushAct()
	p.op = &gitOp{act}
	a.gitRows(gitCue{})
	away := func(err error) { a.gitFailedAway(sp, gitPushing, err, cfg) }
	gitRun(a, gitPushing, func(ctx context.Context, root string) error {
		return gitPushNow(ctx, root, cfg, act)
	}, func(err error, d gitData) {
		if errors.Is(err, context.Canceled) {
			a.gitEnd(d, gitCue{})
			return
		}
		a.gitLater(a.gitShownFor(start), func() {
			if err != nil {
				p.failed = gitFailureOf(gitPushing, err, cfg)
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
		}, func() { away(err) })
	}, away)
}

// gitPull brings in what the remote has: its commits come in one after
// another, then the merge when this machine has commits of its own.
func (a *App) gitPull() {
	p := &a.gitPanel
	sp := a.gitReady()
	if sp == nil || p.snap.PendingMerge != nil || a.gitNeedsBranch() {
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
	cfg, start := a.loadGitRemoteConfig(sp), a.gitClockNow()
	head := p.snap.HeadHash
	type result struct {
		spacegit.PullResult
		count int
		by    string
		err   error
	}
	away := func(r result) { a.gitFailedAway(sp, gitPulling, r.err, cfg) }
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
		if errors.Is(r.err, context.Canceled) {
			a.gitEnd(d, gitCue{})
			return
		}
		a.gitLater(a.gitShownFor(start), func() {
			switch {
			case errors.Is(r.err, spacegit.ErrDirtyWorktree):
				a.gitEnd(d, gitCue{})
				ask(len(d.snap.Changes))
				return
			case r.err != nil:
				p.failed = gitFailureOf(gitPulling, r.err, cfg)
				a.gitEnd(d, gitCue{})
				return
			case r.NoBranch:
				a.gitEnd(d, gitCue{})
				a.gitNoBranchToast(r.Others)
				return
			case r.AlreadyUpToDate:
				a.gitEnd(d, gitCue{})
				a.gitToast(i18n.T("远端没有新提交"), "", "", nil)
				return
			}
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
		}, func() { away(r) })
	}, away)
}

// gitNoBranchToast tells that the remote has nothing for the current branch,
// only others.
func (a *App) gitNoBranchToast(others []string) {
	p := &a.gitPanel
	title, sub, action := i18n.T("远端还没有内容"), "", ""
	if len(others) > 0 {
		title = fmt.Sprintf(i18n.T("远端还没有 %s 分支"), p.snap.Branch)
		sub = fmt.Sprintf(i18n.T("那里有：%s"), strings.Join(others[:min(3, len(others))], i18n.T("、")))
		if len(others) > 3 {
			sub = gitPlural("那里有：%s 等 %d 个分支", strings.Join(others[:3], i18n.T("、")), len(others))
		}
	}
	if p.snap.HasHead {
		action = i18n.T("推送")
	}
	a.gitToast(title, sub, action, a.gitPush)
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
	gone := func() string {
		if len(kept) == 0 {
			return i18n.T("文档回到了拉取之前的样子")
		}
		return gitPlural("文档回到了拉取之前的样子，合并时改过的 %d 篇在「最近删除」里", len(kept))
	}
	gitRun(a, gitWorking, func(_ context.Context, root string) error {
		return spacegit.AbortMerge(root, keep)
	}, func(err error, d gitData) {
		a.refreshTree()
		a.gitEnd(d, gitCue{drop: 45})
		if err != nil {
			a.notify("放弃合并失败。%v", gitWhy(err))
			return
		}
		a.gitToast(i18n.T("已放弃合并"), gone(), "", nil)
	}, func(err error) {
		switch {
		case err != nil:
			a.notify("放弃合并失败。%v", gitWhy(err))
		case len(kept) > 0:
			a.notify("%s", gone())
		}
	})
}

// gitKeepError tells which file could not be copied to 最近删除.
type gitKeepError struct {
	rel string
	err error
}

func (e *gitKeepError) Error() string { return e.rel + ": " + e.err.Error() }
func (e *gitKeepError) Unwrap() error { return e.err }

// gitKeeps returns what copies a file of sp to 最近删除 before Git replaces it,
// and the files it copied.
func (a *App) gitKeeps(sp *space.Space) (kept map[string]bool, keep func(rel string) error) {
	bin, id, name, root := a.bin, sp.ID, sp.Name, sp.Root
	kept = map[string]bool{}
	return kept, func(rel string) error {
		if _, err := bin.AddFile(id, name, root, rel, time.Now()); err != nil {
			return &gitKeepError{rel, err}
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
	told := func(r result) {
		switch {
		case r.err != nil:
			a.notify("保存合并结果失败。%v", gitWhy(r.err))
		case len(kept) > 0:
			a.notify("「%s」后来改过的内容在「最近删除」里。", gitFileName(rel))
		}
	}
	gitRun(a, gitWorking, func(_ context.Context, root string) result {
		left, err := spacegit.ResolveBinaryConflict(root, rel, chooseRemote, keep)
		return result{left, err}
	}, func(r result, d gitData) {
		a.refreshTree()
		a.gitEnd(d, gitCue{})
		if told(r); r.err == nil && len(r.left) == 0 {
			a.gitFinishMerge()
		}
	}, told)
}

// finalizeGitMergeCommit commits the merge after the last file was decided in
// the merge window.
func (a *App) finalizeGitMergeCommit(sp *space.Space) {
	if cur := a.gitSpace(); cur == nil || sp == nil || cur.ID != sp.ID {
		return
	}
	a.gitFinishMerge()
}

// gitAskDiscard asks before the changes of a file are thrown away. The answer
// is about what the file holds when it is asked, and not about what is written
// while the question is open.
func (a *App) gitAskDiscard(rel string, from ui.Element) {
	ch, ok := a.gitChange(rel)
	sp := a.gitReady()
	if !ok || sp == nil {
		return
	}
	if d := a.residentDocument(sp.ID, rel); d != nil && a.autosaveEnabled() && (!a.flushDocs([]*document{d}) || d.rel != rel) {
		return
	}
	asked := a.gitStamp(sp, rel)
	text := i18n.T("文档会变回上次提交的样子。现在的内容会放进「最近删除」，30 天内可以找回。")
	switch ch.Status {
	case spacegit.StatusAdded, spacegit.StatusUntracked:
		text = i18n.T("这个文件还没有提交过，放弃后会移到废纸篓，30 天内也可以在「最近删除」里找回。")
	case spacegit.StatusDeleted:
		text = i18n.T("文件会恢复成上次提交的样子。")
	}
	a.gitAsk(gitQuestion{
		title: fmt.Sprintf(i18n.T("放弃「%s」的改动？"), gitFileName(rel)), text: text,
		action: i18n.T("放弃改动"), danger: true, run: func() {
			if a.gitStamp(sp, rel) != asked {
				a.gitNotDiscarded(rel, spacegit.ErrDirtyWorktree)
				return
			}
			a.gitDiscardFile(rel)
		},
	}, from)
}

// gitStamp is another one after each change of a file, also after what is typed
// in its document and not saved. It is empty when there is no file.
func (a *App) gitStamp(sp *space.Space, rel string) string {
	stamp := ""
	if full, err := vault.Resolve(sp.Root, rel); err == nil {
		if info, err := os.Lstat(full); err == nil {
			stamp = fmt.Sprint(info.Size(), info.ModTime().UnixNano())
		}
	}
	if d := a.residentDocument(sp.ID, rel); d != nil && d.hasUnsavedChanges() {
		stamp += fmt.Sprint(" ", d.mdzRevision(), d.ed.Revision(), d.text())
	}
	return stamp
}

func (a *App) gitChange(rel string) (spacegit.FileChange, bool) {
	i, ok := a.gitPanel.changeAt[rel]
	if !ok {
		return spacegit.FileChange{}, false
	}
	return a.gitPanel.snap.Changes[i], true
}

// gitNotDiscarded says why the changes of a file are still there.
func (a *App) gitNotDiscarded(rel string, err error) {
	if errors.Is(err, spacegit.ErrDirtyWorktree) {
		a.notify("「%s」刚刚又改过，没有放弃它的改动。", gitFileName(rel))
		return
	}
	a.notify("放弃「%s」的改动失败。%v", gitFileName(rel), gitWhy(err))
}

// gitDiscardFile takes a file back to the last commit. What it held is copied
// to 最近删除 first, and 撤销 puts it back. A document that waits for its title
// is not named by it now.
func (a *App) gitDiscardFile(rel string) {
	sp := a.gitReady()
	if sp == nil || a.gitPanel.snap.PendingMerge != nil || !a.saveEach([]*document{a.residentDocument(sp.ID, rel)}, a.saveCurrent) {
		return
	}
	ch, ok := a.gitChange(rel)
	full, err := vault.Resolve(sp.Root, rel)
	if !ok || err != nil {
		return
	}
	var was []byte
	var kept trashbin.Item
	switch ch.Status {
	case spacegit.StatusAdded, spacegit.StatusUntracked:
		a.gitDiscardNew(sp, rel, full)
		return
	case spacegit.StatusDeleted:
		if is := vault.Spelling(sp.Root, rel); is != rel {
			a.notify("「%s」没有被删除，它现在叫「%s」。", rel, is)
			return
		}
		if info, err := os.Lstat(full); err == nil && !info.IsDir() { // only Git leaves it out
			a.notify("「%s」还在文件夹里，不需要恢复。", gitFileName(rel))
			return
		}
	default:
		if was, err = spacegit.ReadFile(full); err == nil {
			kept, err = a.bin.AddFile(sp.ID, sp.Name, sp.Root, rel, time.Now())
		}
		if err != nil {
			a.notify("没有放弃「%s」的改动，因为现在的内容留不下副本。%v", gitFileName(rel), gitWhy(&gitKeepError{rel, err}))
			return
		}
	}
	type result struct {
		undo  func() error
		clean []byte // what the file holds once its changes are gone
		err   error
	}
	failed := func(r result) {
		if r.err != nil {
			a.gitNotDiscarded(rel, r.err)
		}
	}
	gitRun(a, gitWorking, func(_ context.Context, root string) result {
		undo, err := spacegit.DiscardFile(root, rel, was)
		if err != nil {
			return result{err: err}
		}
		clean, _ := os.ReadFile(full)
		return result{undo: undo, clean: clean}
	}, func(r result, d gitData) {
		a.gitFileChanged(sp, rel)
		a.gitEnd(d, gitCue{})
		if r.err != nil {
			failed(r)
			return
		}
		a.gitToast(fmt.Sprintf(i18n.T("已放弃「%s」的改动"), gitFileName(rel)), "", i18n.T("撤销"), func() {
			if ch.Status != spacegit.StatusDeleted {
				a.gitTakeBack(sp, rel, r.undo, kept)
				return
			}
			if now, err := os.ReadFile(full); err != nil || a.gitTyped(sp, rel) || !bytes.Equal(now, r.clean) {
				a.notify("「%s」又改过了，没有撤销。", gitFileName(rel))
				return
			}
			if err := a.trashItem(full); err != nil {
				a.notify("撤销失败。%v", err)
				return
			}
			a.forgetRemovedFile(sp, rel)
			a.gitFileChanged(sp, rel)
			a.refreshGitPanel()
		})
	}, failed)
}

// gitTyped reports whether something was typed in a file that it does not hold
// yet.
func (a *App) gitTyped(sp *space.Space, rel string) bool {
	d := a.residentDocument(sp.ID, rel)
	return d != nil && d.hasUnsavedChanges()
}

// gitTakeBack puts the discarded changes of a file back with undo.
func (a *App) gitTakeBack(sp *space.Space, rel string, undo func() error, kept trashbin.Item) {
	if now := a.gitReady(); now == nil || now.ID != sp.ID {
		return
	}
	if a.gitTyped(sp, rel) {
		undo = func() error { return spacegit.ErrDirtyWorktree }
	}
	told := func(err error) {
		switch {
		case errors.Is(err, spacegit.ErrDirtyWorktree):
			a.notify("「%s」又改过了，没有撤销。放弃的内容在「最近删除」里。", gitFileName(rel))
		case err != nil:
			a.notify("撤销失败。%v", gitWhy(err))
		default:
			_ = a.bin.Forget(kept)
		}
	}
	gitRun(a, gitWorking, func(context.Context, string) error { return undo() }, func(err error, d gitData) {
		a.gitFileChanged(sp, rel)
		a.gitEnd(d, gitCue{})
		told(err)
	}, told)
}

// gitDiscardNew moves a file that was never committed to the trash. Git goes
// first: when it cannot let go of the file, or has committed it meanwhile, the
// file stays, with its pins, its lock and its comments.
func (a *App) gitDiscardNew(sp *space.Space, rel, full string) {
	was := a.gitStamp(sp, rel)
	var kept trashbin.Item
	discard := func(err error) bool {
		if err == nil && a.gitStamp(sp, rel) != was {
			err = spacegit.ErrDirtyWorktree
		}
		if err != nil {
			a.gitNotDiscarded(rel, err)
			return false
		}
		var ok bool
		kept, ok = a.gitTrashFile(sp, rel, full)
		return ok
	}
	gitRun(a, gitWorking, func(_ context.Context, root string) error { return spacegit.Unlist(root, rel) }, func(err error, d gitData) {
		gone := discard(err)
		if gone {
			d.dropGone(sp.Root)
		}
		a.gitFileChanged(sp, rel)
		a.gitEnd(d, gitCue{})
		if !gone {
			return
		}
		done := fmt.Sprintf(i18n.T("已放弃「%s」的改动"), gitFileName(rel))
		if kept.ID == "" {
			a.gitToast(done, i18n.T("文件在系统的废纸篓里"), "", nil)
			return
		}
		a.gitToast(done, "", i18n.T("撤销"), func() {
			if at, err := a.restoreTrashItem(sp, kept); at == "" {
				a.notify("恢复「%s」失败。%v", gitFileName(rel), err)
				return
			}
			a.gitFileChanged(sp, rel)
			a.refreshGitPanel()
		})
	}, func(err error) {
		if discard(err) {
			a.gitFileChanged(sp, rel)
			a.gitBack(sp)
		}
	})
}

// dropGone takes the new files out of d that went after it was read, such as a
// document with its pictures.
func (d *gitData) dropGone(root string) {
	snap := &d.snap
	snap.TotalAdded, snap.TotalRemoved = 0, 0
	snap.Changes = slices.DeleteFunc(snap.Changes, func(ch spacegit.FileChange) bool {
		if ch.Status == spacegit.StatusAdded || ch.Status == spacegit.StatusUntracked {
			if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(ch.Path))); errors.Is(err, fs.ErrNotExist) {
				return true
			}
		}
		snap.TotalAdded, snap.TotalRemoved = snap.TotalAdded+ch.Added, snap.TotalRemoved+ch.Removed
		return false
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
	if node := a.gitPanel.node(hash); node != nil {
		a.gitRewindTo(*node, from)
	}
}

// gitRewindTo also takes a version that the list has no room for any more, as
// after a commit made first.
func (a *App) gitRewindTo(node spacegit.CommitNode, from ui.Element) {
	p := &a.gitPanel
	sp, hash := a.gitReady(), node.Hash
	if sp == nil || hash == p.snap.HeadHash || p.snap.PendingMerge != nil || !a.flush() {
		return
	}
	when := gitWhen(node.When, a.gitNow())
	ask := func(n int) {
		a.gitAskCommit(n, gitFill(i18n.T("会先自动提交一次，再回到%s的版本，现在的内容不会丢。"), when),
			i18n.T("提交并回到这个版本"), from, func() { a.gitRewindTo(node, ui.Element{}) })
	}
	if n := len(p.snap.Changes); n > 0 {
		ask(n)
		return
	}
	begun := a.gitBegun()
	old, head := a.gitCurrentBranch(), p.snap.HeadHash
	if begun != nil && begun.From != "" {
		old = begun.From
	}
	act := spacegit.Activity{
		Kind: spacegit.ActivityRewind, When: a.gitNow(), From: old, Head: head, Commit: hash, CommitTime: node.When,
	}
	type result struct {
		kept  string
		after int
		err   error
	}
	failed := func(r result) {
		if r.err != nil {
			a.notify("回到旧版本失败。%v", gitWhy(r.err))
		}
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
		branch, kept, err := spacegit.RewindToCommit(root, hash)
		if err != nil {
			return result{err: err}
		}
		if act.Branch = branch; kept != "" {
			act.From = kept
		}
		gitLeaveBegun(root, begun)
		_ = spacegit.LogActivity(root, act)
		n, _ := spacegit.CommitsAfter(root, hash, tip)
		return result{kept: kept, after: n}
	}, func(r result, d gitData) {
		if errors.Is(r.err, spacegit.ErrDirtyWorktree) {
			a.gitEnd(d, gitCue{})
			ask(len(d.snap.Changes))
			return
		}
		a.refreshTree()
		if r.err != nil {
			a.gitEnd(d, gitCue{})
			failed(r)
			return
		}
		a.gitTab(false)
		p.expanded = ""
		if r.kept != "" {
			old = r.kept
		}
		sub, back := "", ""
		if old != "" {
			if begun == nil {
				p.sides[old] = gitSideLeft
			}
			if back = fmt.Sprintf(i18n.T("切回 %s"), old); r.after > 0 {
				sub = gitPlural("%s 后面的 %d 个提交还在", old, r.after)
			}
		}
		a.gitEnd(d, gitCue{})
		a.gitLater(260, func() {
			a.gitToast(gitFill(i18n.T("已回到%s的版本"), when), sub, back, func() { a.gitSwitchBranch(old) })
		})
	}, failed)
}

// gitCurrentBranch is the branch the open version is on, empty for none.
func (a *App) gitCurrentBranch() string {
	if p := &a.gitPanel; !p.snap.Detached {
		return p.snap.Branch
	}
	return ""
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
	old := a.gitCurrentBranch()
	act := spacegit.Activity{Kind: spacegit.ActivitySwitch, When: a.gitNow(), Branch: name, From: old, Head: p.snap.HeadHash}
	type result struct {
		kept string
		err  error
	}
	failed := func(r result) {
		if r.err != nil {
			a.notify("切换分支失败。%v", gitWhy(r.err))
		}
	}
	run := func() {
		if a.gitReady() == nil {
			return
		}
		gitRun(a, gitWorking, func(_ context.Context, root string) result {
			kept, err := spacegit.SwitchBranch(root, name)
			if err != nil {
				return result{err: err}
			}
			if kept != "" {
				act.From = kept
			}
			gitLeaveBegun(root, begun)
			_ = spacegit.LogActivity(root, act)
			return result{kept: kept}
		}, func(r result, d gitData) {
			if errors.Is(r.err, spacegit.ErrDirtyWorktree) {
				a.gitEnd(d, gitCue{})
				ask(len(d.snap.Changes))
				return
			}
			a.refreshTree()
			if r.err != nil {
				a.gitEnd(d, gitCue{})
				failed(r)
				return
			}
			p.expanded = ""
			delete(p.sides, name)
			for _, left := range []string{old, r.kept} {
				if left != "" {
					p.sides[left] = gitSideLeft
				}
			}
			a.gitEnd(d, gitCue{})
			if r.kept != "" {
				a.gitToast(fmt.Sprintf(i18n.T("已切换到 %s"), name), fmt.Sprintf(i18n.T("刚才的提交不在任何分支上，已经放进新分支 %s"), r.kept), "", nil)
			}
			a.gitLater(420, a.gitRevealHead)
		}, failed)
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
	reveal := func(how *ui.Animation) {
		for _, k := range p.commits.order {
			if el, ok := p.commits.at[k]; ok && el.Valid() && p.commits.rows[k].dot == gitDotCurrent {
				el.ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true, Animation: how})
			}
		}
	}
	switch {
	case !p.fx.still():
		reveal(&ui.Animation{Duration: 240 * time.Millisecond, Ease: sideEase})
	case a.mainCtx != nil:
		a.mainCtx.After(gitFrame, func() { reveal(nil) }) // the rows are not there yet
	}
}

// gitCreateBranch starts the branch named in the card at the current version.
// Uncommitted changes go along.
func (a *App) gitCreateBranch() {
	p := &a.gitPanel
	name := strings.Join(strings.Fields(p.branchName), "-")
	sp := a.gitReady()
	if sp == nil || name == "" || p.snap.PendingMerge != nil {
		return
	}
	begun := a.gitBegun()
	act := spacegit.Activity{Kind: spacegit.ActivityCreate, When: a.gitNow(), Branch: name, From: a.gitCurrentBranch(), Head: p.snap.HeadHash}
	failed := func(err error) {
		switch {
		case err == nil:
		case strings.Contains(err.Error(), "invalid branch name"):
			a.notify("分支名里不能有 ~ ^ : ? * [ \\ 这些符号，也不能以点或斜杠结尾。")
		default:
			a.notify("新建分支失败。%v", gitWhy(err))
		}
	}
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
			failed(err)
			return
		}
		a.closeBranchCard()
		a.gitTab(false)
		a.gitEnd(d, gitCue{})
		p.commits.greet(p.fx, p.commits.keyOf(gitCommitKey(d.snap.HeadHash)))
	}, failed)
}

func (a *App) openBranchCard() {
	p := &a.gitPanel
	p.branchOpen, p.branchFocus, p.branchName = true, true, ""
	a.modelChanged()
}

func (a *App) closeBranchCard() {
	p := &a.gitPanel
	p.branchOpen, p.branchName = false, ""
	if p.branchBtn.Valid() && a.sideHasFocus() {
		p.branchBtn.Focus(ui.FocusOptions{PreventScroll: true})
	}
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
		if p := &a.gitPanel; !a.sideOpen() || p.question != nil || a.gitReady() == nil || name == p.snap.Branch {
			return // something else came up meanwhile
		}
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
	sp := a.gitReady()
	if sp == nil {
		return
	}
	act := spacegit.Activity{Kind: spacegit.ActivityDelete, When: a.gitNow(), Branch: name, Head: p.snap.HeadHash}
	ended := func(err error) {
		if err != nil {
			a.notify("删除分支失败。%v", gitWhy(err))
			return
		}
		a.forgetGone(sp)
	}
	gitRun(a, gitWorking, func(_ context.Context, root string) error {
		if err := spacegit.DeleteBranch(root, name); err != nil {
			return err
		}
		_ = spacegit.LogActivity(root, act)
		return nil
	}, func(err error, d gitData) {
		a.gitEnd(d, gitCue{})
		if ended(err); err != nil {
			return
		}
		delete(p.sides, name)
		a.gitLater(gitLeave, func() { a.gitToast(fmt.Sprintf(i18n.T("已删除分支 %s"), name), "", "", nil) })
	}, ended)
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
	l.placed = false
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

// followNames has the open documents of sp go by the names they have on the
// disk now. Another version may spell one or its folder in another case, which
// saving it under the old name would take back.
func (a *App) followNames(sp *space.Space) {
	for _, d := range a.residentDocuments() {
		if d.space != sp || sp.IsExternal() {
			continue
		}
		for i, name := range strings.Split(vault.Spelling(sp.Root, d.rel), "/") {
			was := strings.Split(d.rel, "/")
			if was[i] != name {
				a.moved(sp, path.Join(was[:i+1]...), path.Join(path.Join(was[:i]...), name))
			}
		}
	}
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
