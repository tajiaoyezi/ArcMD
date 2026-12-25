package app

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/merge"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/Ciao1019/ArcMD/internal/vault"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	gitTabCheckpoints uint8 = iota
	gitTabActivity
)

const (
	gitMinDocHeight   = float32(220)
	gitSidePaneWidth  = float32(340)
	gitNetworkTimeout = 30 * time.Second
)

type gitPanelState struct {
	open           bool
	height         float32
	dragStartH     float32
	dragStartY     float32
	dragging       bool
	tab            uint8 // gitTabCheckpoints or gitTabActivity
	spaceID        string
	snap           spacegit.RepoSnapshot
	timeline       spacegit.Timeline
	loadErr        string
	lastErr        string
	commitMsg      string
	commitBody     string
	showNoteInput  bool
	syncTarget     uint8 // 0 = 本地, 1 = 远端 (提交并推送)
	diffExpanded   bool  // toggles detailed per-file list (with discard button) vs compact chips
	conflictPop    bool
	hoveredHash    string
	expandedHash   string // clicked Checkpoint row showing commit note & changed files
	rewindPending  string // non-empty when dirty worktree needs user confirmation
	newBranchOpen  bool
	newBranchName  string
	branchMenuOpen bool
	refreshQueued  bool
	revision       uint64

	cpScroll      *ui.ScrollState
	actScroll     *ui.ScrollState
	scrollToEnd   bool
	lastHeadShown string

	cancelOp context.CancelFunc
	opID     uint64

	anim   gitAnimState
	remote gitRemoteModalState
}

// gitAsyncPost posts background Git callbacks onto the live window thread without
// sharing a.runAsync (which search/autosave unit tests capture with bounded channels).
func (a *App) gitAsyncPost() func(func()) {
	if a.win == nil {
		return nil
	}
	return func(fn func()) {
		a.win.Update(func() {
			fn()
			a.modelChanged()
		})
	}
}

func (a *App) ensureGitScrollStates() {
	if a.gitPanel.cpScroll == nil {
		a.gitPanel.cpScroll = ui.NewScrollState()
	}
	if a.gitPanel.actScroll == nil {
		a.gitPanel.actScroll = ui.NewScrollState()
	}
}

func (a *App) requestGitScrollToBottom() {
	a.ensureGitScrollStates()
	a.gitPanel.scrollToEnd = true
	a.gitPanel.cpScroll.ScrollTo(0, 1e9)
	a.gitPanel.actScroll.ScrollTo(0, 1e9)
}

func (a *App) startGitCancelableOp() (context.Context, uint64) {
	if a.gitPanel.cancelOp != nil {
		a.gitPanel.cancelOp()
		a.gitPanel.cancelOp = nil
	}
	a.gitPanel.opID++
	id := a.gitPanel.opID
	ctx, cancel := context.WithTimeout(context.Background(), gitNetworkTimeout)
	a.gitPanel.cancelOp = cancel
	return ctx, id
}

func (a *App) cancelGitOp() {
	if a.gitPanel.cancelOp != nil {
		a.gitPanel.cancelOp()
		a.gitPanel.cancelOp = nil
	}
	a.gitPanel.opID++
	if a.gitPanel.anim.busy() {
		a.gitPanel.anim.phase = gitAnimIdle
		a.gitPanel.revision++
		a.notify(i18n.T("已取消操作"))
		a.modelChanged()
	}
}

// syncGitSpace clears stale badges from the previous Space immediately and
// refreshes the active Space's Git status summary (even when the panel is closed).
func (a *App) syncGitSpace() {
	sp := a.state.ActiveSpace()
	if a.gitPanel.cancelOp != nil {
		a.gitPanel.cancelOp()
		a.gitPanel.cancelOp = nil
	}
	a.gitPanel.opID++
	if sp == nil || sp.IsExternal() || sp.Root == "" {
		a.gitPanel.spaceID = ""
		a.gitPanel.snap = spacegit.RepoSnapshot{}
		a.gitPanel.timeline = spacegit.Timeline{}
		a.gitPanel.loadErr = ""
		a.gitPanel.lastErr = ""
		a.gitPanel.rewindPending = ""
		a.gitPanel.expandedHash = ""
		a.gitPanel.newBranchOpen = false
		a.gitPanel.newBranchName = ""
		a.gitPanel.lastHeadShown = ""
		a.gitPanel.anim = gitAnimState{}
		a.gitPanel.revision++
		a.modelChanged()
		return
	}
	if a.gitPanel.spaceID != sp.ID {
		a.gitPanel.spaceID = sp.ID
		a.gitPanel.snap = spacegit.RepoSnapshot{}
		a.gitPanel.timeline = spacegit.Timeline{}
		a.gitPanel.loadErr = ""
		a.gitPanel.lastErr = ""
		a.gitPanel.rewindPending = ""
		a.gitPanel.expandedHash = ""
		a.gitPanel.newBranchOpen = false
		a.gitPanel.newBranchName = ""
		a.gitPanel.lastHeadShown = ""
		a.gitPanel.anim = gitAnimState{}
		a.requestGitScrollToBottom()
	}
	a.refreshGitState(a.gitPanel.open)
}

func (a *App) gitPreferredHeight() float32 {
	if a.gitPanel.height > 0 {
		return prefs.NormalizeGitPanelHeight(a.gitPanel.height)
	}
	if a.prefs != nil {
		return a.prefs.EffectiveGitPanelHeight()
	}
	return prefs.DefaultGitPanelHeight
}

func (a *App) gitHeightBounds(winH float32) (minH, maxH float32) {
	avail := max(0, winH-46-gitMinDocHeight)
	maxH = min(prefs.MaxGitPanelHeight, max(prefs.MinGitPanelHeight, avail))
	if maxH > avail && avail > 120 {
		maxH = avail
	}
	minH = min(prefs.MinGitPanelHeight, maxH)
	return minH, maxH
}

func (a *App) gitPanelTargetHeight(winH float32) float32 {
	minH, maxH := a.gitHeightBounds(winH)
	return min(maxH, max(minH, a.gitPreferredHeight()))
}

func (a *App) setGitPanelPrefsHeight(height float32) {
	h := prefs.NormalizeGitPanelHeight(height)
	a.gitPanel.height = h
	if a.prefs == nil {
		return
	}
	stored := h
	if stored == prefs.DefaultGitPanelHeight {
		stored = 0
	}
	if a.prefs.GitPanelHeight == stored {
		return
	}
	a.prefs.GitPanelHeight = stored
	a.savePrefs()
}

func (a *App) gitPanelConflictCount() int {
	if a.gitPanel.snap.PendingMerge == nil {
		return 0
	}
	return len(a.gitPanel.snap.PendingMerge.Conflicts)
}

func (a *App) toggleGitPanel() {
	if a.state.ActiveSpace() == nil {
		return
	}
	if a.focus || a.library.open {
		a.focus = false
		a.clearLibraryState()
		a.moreMenuOpen = false
		a.peek = false
		a.peekLeave = time.Time{}
		a.openGitPanel()
		return
	}
	if a.gitPanel.open {
		a.gitPanel.open = false
		a.gitPanel.conflictPop = false
		a.gitPanel.branchMenuOpen = false
		a.gitPanel.newBranchOpen = false
		a.modelChanged()
		return
	}
	a.openGitPanel()
}

func (a *App) openGitPanel() {
	if a.state.ActiveSpace() == nil {
		return
	}
	a.gitPanel.open = true
	a.requestGitScrollToBottom()
	a.refreshGitPanel()
	a.modelChanged()
}

func (a *App) onGitSpaceChanged(spaceID string) {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.ID != spaceID || sp.IsExternal() {
		return
	}
	if a.gitPanel.refreshQueued {
		return
	}
	a.gitPanel.refreshQueued = true
	if c := a.mainCtx; c != nil {
		c.After(180*time.Millisecond, func() {
			a.gitPanel.refreshQueued = false
			a.refreshGitState(a.gitPanel.open)
		})
	} else {
		a.gitPanel.refreshQueued = false
		a.refreshGitState(a.gitPanel.open)
	}
}

func (a *App) refreshGitPanel() {
	a.refreshGitState(true)
}

func (a *App) refreshGitState(withTimeline bool) {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() || sp.Root == "" {
		a.gitPanel.spaceID = ""
		a.gitPanel.snap = spacegit.RepoSnapshot{}
		a.gitPanel.timeline = spacegit.Timeline{}
		a.gitPanel.loadErr = ""
		a.gitPanel.revision++
		a.modelChanged()
		return
	}
	spaceID := sp.ID
	root := sp.Root
	// Fast-path non-Git spaces synchronously via stat(.git) without spawning goroutines.
	if !spacegit.IsRepo(root) {
		a.gitPanel.spaceID = spaceID
		a.gitPanel.loadErr = ""
		a.gitPanel.snap = spacegit.RepoSnapshot{}
		a.gitPanel.timeline = spacegit.Timeline{}
		if a.gitPanel.anim.phase == gitAnimConflict || a.gitPanel.anim.phase == gitAnimReady {
			a.gitPanel.anim.phase = gitAnimIdle
		}
		a.gitPanel.revision++
		a.modelChanged()
		return
	}
	run := func() (spacegit.RepoSnapshot, spacegit.Timeline, error) {
		snap, err := spacegit.Status(root)
		if err != nil {
			return snap, spacegit.Timeline{}, err
		}
		var tl spacegit.Timeline
		if snap.IsRepo && withTimeline {
			tl, err = spacegit.BuildTimeline(root, 60)
		}
		return snap, tl, err
	}
	apply := func(snap spacegit.RepoSnapshot, tl spacegit.Timeline, err error) {
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID {
			return
		}
		a.gitPanel.spaceID = spaceID
		if err != nil {
			a.gitPanel.loadErr = err.Error()
		} else {
			prevHead := a.gitPanel.lastHeadShown
			a.gitPanel.loadErr = ""
			a.gitPanel.snap = snap
			if withTimeline || !snap.IsRepo {
				a.gitPanel.timeline = tl
			}
			if snap.HeadHash != "" && snap.HeadHash != prevHead {
				a.gitPanel.lastHeadShown = snap.HeadHash
				a.requestGitScrollToBottom()
			}
			if snap.PendingMerge != nil && len(snap.PendingMerge.Conflicts) > 0 && !a.gitPanel.anim.busy() {
				if a.gitPanel.anim.phase != gitAnimConflict {
					a.requestGitScrollToBottom()
				}
				a.gitPanel.anim.phase = gitAnimConflict
				a.gitPanel.anim.totalCnt = len(snap.PendingMerge.Conflicts)
			} else if snap.PendingMerge != nil && len(snap.PendingMerge.Conflicts) == 0 && a.gitPanel.anim.phase == gitAnimConflict {
				a.gitPanel.anim.phase = gitAnimReady
			} else if snap.PendingMerge == nil && (a.gitPanel.anim.phase == gitAnimConflict || a.gitPanel.anim.phase == gitAnimReady) {
				a.gitPanel.anim.phase = gitAnimIdle
			}
		}
		a.gitPanel.revision++
		a.modelChanged()
	}

	if post := a.gitAsyncPost(); post != nil {
		go func() {
			snap, tl, err := run()
			post(func() { apply(snap, tl, err) })
		}()
		return
	}
	snap, tl, err := run()
	apply(snap, tl, err)
}

func (a *App) triggerGitWave(hash string, isMerge bool) {
	now := a.now
	if a.mainCtx != nil {
		now = a.mainCtx.Now()
	}
	a.gitPanel.anim = gitAnimState{
		phase:        gitAnimMergedWave,
		startedAt:    now,
		targetHash:   hash,
		waveDoneHash: hash,
		isMerge:      isMerge,
	}
	a.requestGitScrollToBottom()
	a.gitPanel.revision++
	a.modelChanged()
	if c := a.mainCtx; c != nil && !a.reduceMotion {
		var tick func()
		tick = func() {
			if a.gitPanel.anim.phase != gitAnimMergedWave || a.gitPanel.anim.targetHash != hash {
				return
			}
			now := c.Now()
			if now.Sub(a.gitPanel.anim.startedAt) >= gitWaveDuration {
				a.gitPanel.anim.phase = gitAnimIdle
				a.gitPanel.revision++
				a.modelChanged()
				return
			}
			if now.Sub(a.gitPanel.anim.startedAt) < gitScrambleDuration+45*time.Millisecond {
				a.gitPanel.revision++
				a.modelChanged()
				c.After(45*time.Millisecond, tick)
			} else {
				remaining := gitWaveDuration - now.Sub(a.gitPanel.anim.startedAt) + 16*time.Millisecond
				c.After(remaining, func() {
					if a.gitPanel.anim.phase == gitAnimMergedWave && a.gitPanel.anim.targetHash == hash {
						a.gitPanel.anim.phase = gitAnimIdle
						a.gitPanel.revision++
						a.modelChanged()
					}
				})
			}
		}
		c.After(45*time.Millisecond, tick)
	}
}

func (a *App) gitInitRepo() {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() || sp.Root == "" {
		return
	}
	spaceID := sp.ID
	root := sp.Root
	remCfg := a.loadGitRemoteConfig(sp)
	finish := func(err error) {
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID {
			return
		}
		if err != nil {
			a.gitPanel.lastErr = err.Error()
			a.notify(i18n.T("初始化 Git 仓库失败：%v"), err)
			a.gitPanel.revision++
			a.modelChanged()
			return
		}
		a.gitPanel.lastErr = ""
		a.notify(i18n.T("已初始化 Git 仓库"))
		a.requestGitScrollToBottom()
		a.refreshGitPanel()
		a.refreshTree()
	}
	run := func() error {
		if err := spacegit.Init(root); err != nil {
			return err
		}
		if strings.TrimSpace(remCfg.URL) != "" {
			_ = spacegit.SetRemote(root, remCfg.Name, remCfg.URL)
		}
		return nil
	}
	if post := a.gitAsyncPost(); post != nil {
		go func() {
			err := run()
			post(func() { finish(err) })
		}()
		return
	}
	finish(run())
}

func (a *App) gitSubmitCommit() {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() || sp.Root == "" || !a.gitPanel.snap.IsRepo {
		return
	}
	if a.gitPanel.anim.busy() {
		return
	}
	if a.gitPanel.snap.PendingMerge != nil && len(a.gitPanel.snap.PendingMerge.Conflicts) > 0 {
		a.gitOpenNextConflict()
		return
	}
	if a.gitPanel.syncTarget == 1 && strings.TrimSpace(a.gitPanel.snap.RemoteURL) == "" {
		a.notify(i18n.T("请先配置远端仓库地址"))
		a.openGitRemoteModal()
		return
	}

	title := strings.TrimSpace(a.gitPanel.commitMsg)
	body := strings.TrimSpace(a.gitPanel.commitBody)
	if title == "" {
		if a.gitPanel.snap.PendingMerge != nil {
			title = fmt.Sprintf(i18n.T("合并 %s"), a.gitPanel.snap.PendingMerge.RemoteBranch)
		} else if len(a.gitPanel.snap.Changes) > 0 {
			title = fmt.Sprintf(i18n.T("更新 %d 个文件"), len(a.gitPanel.snap.Changes))
		} else {
			return
		}
	} else if len(a.gitPanel.snap.Changes) == 0 && a.gitPanel.snap.PendingMerge == nil {
		return
	}

	a.flush()
	pushAfter := a.gitPanel.syncTarget == 1 && a.gitPanel.snap.RemoteURL != ""
	isMerge := a.gitPanel.snap.PendingMerge != nil

	now := a.now
	if a.mainCtx != nil {
		now = a.mainCtx.Now()
	}
	a.gitPanel.lastErr = ""
	a.gitPanel.rewindPending = ""
	a.gitPanel.anim = gitAnimState{
		phase:        gitAnimCommitting,
		startedAt:    now,
		pendingTitle: title,
		isMerge:      isMerge,
	}
	a.requestGitScrollToBottom()
	a.gitPanel.revision++
	a.modelChanged()

	spaceID := sp.ID
	root := sp.Root
	remCfg := a.loadGitRemoteConfig(sp)
	ctx, opID := a.startGitCancelableOp()
	run := func() (spacegit.CommitNode, bool, error) {
		node, err := spacegit.CommitAll(root, title, body, "", "")
		if err != nil {
			return node, false, err
		}
		if pushAfter {
			if _, perr := spacegit.Push(ctx, root, remCfg); perr != nil {
				return node, false, perr
			}
		}
		return node, pushAfter, nil
	}
	finish := func(node spacegit.CommitNode, pushed bool, err error) {
		if a.gitPanel.opID != opID {
			return
		}
		if a.gitPanel.cancelOp != nil {
			a.gitPanel.cancelOp()
			a.gitPanel.cancelOp = nil
		}
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID {
			return
		}
		if err != nil {
			// If local commit succeeded before push failed, clear composer and show push error.
			if node.Hash != "" {
				a.gitPanel.commitMsg = ""
				a.gitPanel.commitBody = ""
				a.gitPanel.showNoteInput = false
				a.gitPanel.diffExpanded = false
			}
			a.gitPanel.anim.phase = gitAnimIdle
			a.gitPanel.lastErr = err.Error()
			a.notify(i18n.T("Git 操作失败：%v"), err)
			a.refreshGitPanel()
			return
		}
		a.gitPanel.commitMsg = ""
		a.gitPanel.commitBody = ""
		a.gitPanel.showNoteInput = false
		a.gitPanel.diffExpanded = false
		a.refreshGitPanel()
		a.triggerGitWave(node.Hash, isMerge)
		if pushed && a.gitPanel.snap.RemoteName != "" {
			a.notify(i18n.T("已推送到 %s"), a.gitPanel.snap.RemoteName)
		}
	}

	if post := a.gitAsyncPost(); post != nil {
		go func() {
			node, pushed, err := run()
			post(func() { finish(node, pushed, err) })
		}()
		return
	}
	node, pushed, err := run()
	finish(node, pushed, err)
}

func (a *App) finalizeGitMergeCommit(sp *space.Space, mergedRel string) {
	if sp == nil || sp.Root == "" {
		return
	}
	now := a.now
	if a.mainCtx != nil {
		now = a.mainCtx.Now()
	}
	a.gitPanel.anim = gitAnimState{
		phase:     gitAnimResolving,
		startedAt: now,
		isMerge:   true,
	}
	a.gitPanel.revision++
	a.modelChanged()

	spaceID := sp.ID
	root := sp.Root
	finish := func(node spacegit.CommitNode, err error) {
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID {
			return
		}
		if err == nil {
			a.refreshGitPanel()
			a.triggerGitWave(node.Hash, true)
			a.notify(i18n.T("已合并"))
		} else {
			a.gitPanel.anim.phase = gitAnimReady
			a.gitPanel.lastErr = err.Error()
			a.refreshGitPanel()
			a.notify(i18n.T("已完成「%s」的三栏合并并保存。"), vault.Title(mergedRel))
		}
	}
	if post := a.gitAsyncPost(); post != nil {
		go func() {
			node, err := spacegit.CommitAll(root, "", "", "", "")
			post(func() { finish(node, err) })
		}()
		return
	}
	node, err := spacegit.CommitAll(root, "", "", "", "")
	finish(node, err)
}

func (a *App) gitPush() {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() || sp.Root == "" || !a.gitPanel.snap.IsRepo {
		return
	}
	if a.gitPanel.anim.busy() {
		return
	}
	if a.gitPanel.snap.RemoteURL == "" {
		a.openGitRemoteModal()
		return
	}
	now := a.now
	if a.mainCtx != nil {
		now = a.mainCtx.Now()
	}
	a.gitPanel.anim = gitAnimState{phase: gitAnimPushing, startedAt: now}
	a.gitPanel.lastErr = ""
	a.requestGitScrollToBottom()
	a.gitPanel.revision++
	a.modelChanged()

	remCfg := a.loadGitRemoteConfig(sp)
	spaceID := sp.ID
	root := sp.Root
	ctx, opID := a.startGitCancelableOp()
	finish := func(res spacegit.PushResult, err error) {
		if a.gitPanel.opID != opID {
			return
		}
		if a.gitPanel.cancelOp != nil {
			a.gitPanel.cancelOp()
			a.gitPanel.cancelOp = nil
		}
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID {
			return
		}
		if err != nil {
			a.gitPanel.anim.phase = gitAnimIdle
			a.gitPanel.lastErr = err.Error()
			a.notify(i18n.T("推送失败：%v"), err)
			a.refreshGitPanel()
			return
		}
		a.refreshGitPanel()
		if res.UpToDate {
			a.gitPanel.anim.phase = gitAnimIdle
			a.notify(i18n.T("已是最新"))
		} else {
			a.triggerGitWave(a.gitPanel.snap.HeadHash, false)
			a.notify(i18n.T("已推送到 %s"), res.Branch)
		}
	}
	if post := a.gitAsyncPost(); post != nil {
		go func() {
			res, err := spacegit.Push(ctx, root, remCfg)
			post(func() { finish(res, err) })
		}()
		return
	}
	res, err := spacegit.Push(ctx, root, remCfg)
	finish(res, err)
}

func (a *App) gitPull() {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() || sp.Root == "" || !a.gitPanel.snap.IsRepo {
		return
	}
	if a.gitPanel.anim.busy() {
		return
	}
	if a.gitPanel.snap.RemoteURL == "" {
		a.openGitRemoteModal()
		return
	}
	a.flush()
	now := a.now
	if a.mainCtx != nil {
		now = a.mainCtx.Now()
	}
	a.gitPanel.anim = gitAnimState{phase: gitAnimPulling, startedAt: now}
	a.gitPanel.lastErr = ""
	a.requestGitScrollToBottom()
	a.gitPanel.revision++
	a.modelChanged()

	remCfg := a.loadGitRemoteConfig(sp)
	spaceID := sp.ID
	root := sp.Root
	ctx, opID := a.startGitCancelableOp()
	finish := func(res spacegit.PullResult, err error) {
		if a.gitPanel.opID != opID {
			return
		}
		if a.gitPanel.cancelOp != nil {
			a.gitPanel.cancelOp()
			a.gitPanel.cancelOp = nil
		}
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID {
			return
		}
		if err != nil {
			a.gitPanel.anim.phase = gitAnimIdle
			if errors.Is(err, spacegit.ErrDirtyWorktree) {
				a.gitPanel.lastErr = i18n.T("请先提交或清理未提交的修改后再拉取。")
				a.notify("%s", a.gitPanel.lastErr)
			} else {
				a.gitPanel.lastErr = err.Error()
				a.notify(i18n.T("拉取失败：%v"), err)
			}
			a.refreshGitPanel()
			return
		}
		a.reloadOpenDocsForSpace(cur)
		a.refreshTree()
		a.refreshGitPanel()
		switch {
		case len(res.Conflicts) > 0:
			a.gitPanel.anim = gitAnimState{
				phase:    gitAnimConflict,
				totalCnt: len(res.Conflicts),
			}
			a.requestGitScrollToBottom()
			a.notify(i18n.T("发现 %d 处冲突，请解决后完成合并"), len(res.Conflicts))
		case res.AutoMerged:
			a.triggerGitWave(res.CommitHash, true)
			a.notify(i18n.T("已自动合并远端变更"))
		case res.FastForwarded:
			a.triggerGitWave(res.CommitHash, false)
			a.notify(i18n.T("已拉取最新变更"))
		default:
			a.gitPanel.anim.phase = gitAnimIdle
			a.notify(i18n.T("已是最新"))
		}
		a.gitPanel.revision++
		a.modelChanged()
	}
	if post := a.gitAsyncPost(); post != nil {
		go func() {
			res, err := spacegit.Pull(ctx, root, remCfg)
			post(func() { finish(res, err) })
		}()
		return
	}
	res, err := spacegit.Pull(ctx, root, remCfg)
	finish(res, err)
}

func (a *App) gitAbortMerge() {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() || sp.Root == "" {
		return
	}
	spaceID := sp.ID
	root := sp.Root
	finish := func(err error) {
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID {
			return
		}
		if err != nil {
			a.gitPanel.lastErr = err.Error()
			a.notify(i18n.T("放弃合并失败：%v"), err)
			a.gitPanel.revision++
			a.modelChanged()
			return
		}
		a.gitPanel.anim.phase = gitAnimIdle
		a.gitPanel.conflictPop = false
		a.reloadOpenDocsForSpace(cur)
		a.refreshTree()
		a.refreshGitPanel()
		a.notify(i18n.T("已放弃合并"))
	}
	if post := a.gitAsyncPost(); post != nil {
		go func() {
			err := spacegit.AbortMerge(root)
			post(func() { finish(err) })
		}()
		return
	}
	finish(spacegit.AbortMerge(root))
}

func (a *App) gitResolveBinaryConflict(rel string, chooseRemote bool) {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() || sp.Root == "" {
		return
	}
	spaceID := sp.ID
	root := sp.Root
	finish := func(remaining []spacegit.MergeConflict, err error) {
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID {
			return
		}
		if err != nil {
			a.gitPanel.lastErr = err.Error()
			a.notify(i18n.T("保存合并结果失败：%v"), err)
			a.gitPanel.revision++
			a.modelChanged()
			return
		}
		if a.gitPanel.snap.PendingMerge != nil {
			a.gitPanel.snap.PendingMerge.Conflicts = remaining
		}
		a.reloadOpenDocsForSpace(cur)
		a.refreshTree()
		if len(remaining) > 0 {
			a.refreshGitPanel()
			a.notify(i18n.T("已解决「%s」，剩余 %d 处冲突"), path.Base(rel), len(remaining))
			return
		}
		a.finalizeGitMergeCommit(cur, rel)
	}
	if post := a.gitAsyncPost(); post != nil {
		go func() {
			rem, err := spacegit.ResolveBinaryConflict(root, rel, chooseRemote)
			post(func() { finish(rem, err) })
		}()
		return
	}
	rem, err := spacegit.ResolveBinaryConflict(root, rel, chooseRemote)
	finish(rem, err)
}

func (a *App) gitDiscardFile(rel string) {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() || sp.Root == "" {
		return
	}
	spaceID := sp.ID
	root := sp.Root
	finish := func(err error) {
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID {
			return
		}
		if err != nil {
			a.gitPanel.lastErr = err.Error()
			a.notify(i18n.T("放弃修改失败：%v"), err)
			a.gitPanel.revision++
			a.modelChanged()
			return
		}
		// Reload open buffer from restored disk state or retire deleted untracked doc.
		for _, d := range a.residentDocuments() {
			if d.space != nil && d.space.ID == cur.ID && d.rel == rel {
				a.withDocument(d, a.reload)
			}
		}
		a.refreshTree()
		a.refreshGitPanel()
		a.notify(i18n.T("已放弃「%s」的未提交修改"), path.Base(rel))
	}
	if post := a.gitAsyncPost(); post != nil {
		go func() {
			err := spacegit.DiscardFile(root, rel)
			post(func() { finish(err) })
		}()
		return
	}
	finish(spacegit.DiscardFile(root, rel))
}

func (a *App) gitRewind(commitHash string, commitFirst bool) {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() || sp.Root == "" {
		return
	}
	if a.gitPanelConflictCount() > 0 || a.gitPanel.anim.busy() {
		return
	}
	a.flush()
	if !commitFirst && len(a.gitPanel.snap.Changes) > 0 {
		a.gitPanel.rewindPending = commitHash
		a.gitPanel.revision++
		a.modelChanged()
		return
	}
	a.gitPanel.rewindPending = ""
	spaceID := sp.ID
	root := sp.Root
	run := func() (string, error) {
		if commitFirst {
			if _, err := spacegit.CommitAll(root, i18n.T("回退前自动检查点"), "", "", ""); err != nil && !errors.Is(err, spacegit.ErrNothingToCommit) {
				return "", err
			}
		}
		return spacegit.RewindToCommit(root, commitHash)
	}
	finish := func(newBranch string, err error) {
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID {
			return
		}
		if err != nil {
			if errors.Is(err, spacegit.ErrDirtyWorktree) {
				a.gitPanel.rewindPending = commitHash
				a.gitPanel.revision++
				a.modelChanged()
				return
			}
			a.gitPanel.lastErr = err.Error()
			a.notify(i18n.T("回退失败：%v"), err)
			a.gitPanel.revision++
			a.modelChanged()
			return
		}
		a.reloadOpenDocsForSpace(cur)
		a.refreshTree()
		a.refreshGitPanel()
		a.triggerGitWave(commitHash, false)
		a.notify(i18n.T("已切换到新分支 %s"), newBranch)
	}
	if post := a.gitAsyncPost(); post != nil {
		go func() {
			nb, err := run()
			post(func() { finish(nb, err) })
		}()
		return
	}
	nb, err := run()
	finish(nb, err)
}

func (a *App) gitSwitchBranch(name string) {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() || sp.Root == "" {
		return
	}
	a.flush()
	spaceID := sp.ID
	root := sp.Root
	finish := func(err error) {
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID {
			return
		}
		if err != nil {
			if errors.Is(err, spacegit.ErrDirtyWorktree) {
				a.notify(i18n.T("请先提交或清理未提交的修改后再切换分支。"))
			} else {
				a.notify(i18n.T("切换分支失败：%v"), err)
			}
			return
		}
		a.requestGitScrollToBottom()
		a.reloadOpenDocsForSpace(cur)
		a.refreshTree()
		a.refreshGitPanel()
		a.notify(i18n.T("已切换到分支 %s"), name)
	}
	if post := a.gitAsyncPost(); post != nil {
		go func() {
			err := spacegit.SwitchBranch(root, name)
			post(func() { finish(err) })
		}()
		return
	}
	finish(spacegit.SwitchBranch(root, name))
}

func (a *App) gitCreateBranch() {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() || sp.Root == "" {
		return
	}
	name := strings.TrimSpace(a.gitPanel.newBranchName)
	if name == "" {
		return
	}
	spaceID := sp.ID
	root := sp.Root
	finish := func(err error) {
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID {
			return
		}
		if err != nil {
			a.gitPanel.lastErr = err.Error()
			a.notify(i18n.T("新建分支失败：%v"), err)
			a.gitPanel.revision++
			a.modelChanged()
			return
		}
		a.gitPanel.newBranchOpen = false
		a.gitPanel.newBranchName = ""
		a.refreshGitPanel()
		a.notify(i18n.T("已创建并切换到分支 %s"), name)
	}
	if post := a.gitAsyncPost(); post != nil {
		go func() {
			err := spacegit.CreateBranch(root, name)
			post(func() { finish(err) })
		}()
		return
	}
	finish(spacegit.CreateBranch(root, name))
}

func (a *App) gitDeleteBranch(name string) {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() || sp.Root == "" {
		return
	}
	spaceID := sp.ID
	root := sp.Root
	finish := func(err error) {
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID {
			return
		}
		if err != nil {
			a.notify(i18n.T("删除分支失败：%v"), err)
			return
		}
		a.refreshGitPanel()
		a.notify(i18n.T("已删除分支 %s"), name)
	}
	if post := a.gitAsyncPost(); post != nil {
		go func() {
			err := spacegit.DeleteBranch(root, name)
			post(func() { finish(err) })
		}()
		return
	}
	finish(spacegit.DeleteBranch(root, name))
}

func (a *App) gitOpenNextConflict() {
	sp := a.state.ActiveSpace()
	if sp == nil || a.gitPanel.snap.PendingMerge == nil || len(a.gitPanel.snap.PendingMerge.Conflicts) == 0 {
		return
	}
	for _, cf := range a.gitPanel.snap.PendingMerge.Conflicts {
		if !cf.Binary {
			a.openMergeForGitConflict(sp, cf)
			return
		}
	}
	a.notify(i18n.T("二进制文件冲突请在版本控制面板中选择保留本地或采用远端"))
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

func (a *App) gitOpenWorkingDiff(rel string) {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.Root == "" {
		return
	}
	spaceID := sp.ID
	root := sp.Root
	st := merge.StatusModified
	for _, ch := range a.gitPanel.snap.Changes {
		if ch.Path == rel {
			st = mapGitFileStatus(ch.Status)
			break
		}
	}
	finish := func(oldText, newText string, err error) {
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID {
			return
		}
		if err != nil {
			a.notify(i18n.T("无法读取差异：%v"), err)
			return
		}
		a.openGitFileDiff(cur, rel, rel, oldText, newText, st)
	}
	if post := a.gitAsyncPost(); post != nil {
		go func() {
			oldText, newText, _, err := spacegit.WorkingFileDiff(root, rel)
			post(func() { finish(oldText, newText, err) })
		}()
		return
	}
	oldText, newText, _, err := spacegit.WorkingFileDiff(root, rel)
	finish(oldText, newText, err)
}

func (a *App) gitOpenAllWorkingDiffs() {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.Root == "" || len(a.gitPanel.snap.Changes) == 0 {
		return
	}
	spaceID := sp.ID
	spName := sp.Name
	root := sp.Root
	changes := append([]spacegit.FileChange(nil), a.gitPanel.snap.Changes...)
	run := func() []gitChangeEntry {
		var out []gitChangeEntry
		for _, ch := range changes {
			if ch.Binary {
				continue
			}
			oldText, newText, diff, err := spacegit.WorkingFileDiff(root, ch.Path)
			if err != nil {
				continue
			}
			out = append(out, gitChangeEntry{
				Key:           spaceID + ":wt:" + ch.Path,
				SpaceID:       spaceID,
				SpaceName:     spName,
				Path:          ch.Path,
				Status:        mapGitFileStatus(ch.Status),
				OldText:       oldText,
				NewText:       newText,
				Diff:          diff,
				ExpandedSkips: map[int]bool{},
			})
		}
		return out
	}
	finish := func(entries []gitChangeEntry) {
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID || len(entries) == 0 {
			return
		}
		a.openGitWorkingChangesModal(cur, entries)
	}
	if post := a.gitAsyncPost(); post != nil {
		go func() {
			entries := run()
			post(func() { finish(entries) })
		}()
		return
	}
	finish(run())
}

func (a *App) gitOpenCommitDiff(commitHash, rel string) {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.Root == "" {
		return
	}
	spaceID := sp.ID
	root := sp.Root
	short := commitHash
	if len(short) > 7 {
		short = short[:7]
	}
	finish := func(oldText, newText string, err error) {
		cur := a.state.ActiveSpace()
		if cur == nil || cur.ID != spaceID {
			return
		}
		if err != nil {
			a.notify(i18n.T("无法读取差异：%v"), err)
			return
		}
		a.openGitFileDiff(cur, rel+" · "+short, rel, oldText, newText, merge.StatusModified)
	}
	if post := a.gitAsyncPost(); post != nil {
		go func() {
			oldText, newText, _, err := spacegit.CommitFileDiff(root, commitHash, rel)
			post(func() { finish(oldText, newText, err) })
		}()
		return
	}
	oldText, newText, _, err := spacegit.CommitFileDiff(root, commitHash, rel)
	finish(oldText, newText, err)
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

func (a *App) gitToolbarTooltip() string {
	tip := a.withKey(i18n.T("版本控制"), "git")
	conflicts := a.gitPanelConflictCount()
	dirty := len(a.gitPanel.snap.Changes)
	if conflicts > 0 {
		tip = fmt.Sprintf(i18n.T("%d 处冲突"), conflicts) + " · " + tip
	} else if dirty > 0 && a.gitPanel.snap.IsRepo {
		tip = fmt.Sprintf(i18n.T("%d 个文件"), dirty) + " · " + tip
	}
	return tip
}

func (a *App) paintGitToolbarBadges(pal gitPanelPalette) {
	dirty := len(a.gitPanel.snap.Changes)
	conflicts := a.gitPanelConflictCount()
	if conflicts > 0 {
		ui.Box().Key("git-toolbar-dot").Style(
			s.Position(s.Absolute), s.Top(3), s.Right(3),
			s.Width(7), s.Height(7), s.Radius(4),
			s.Background(pal.conflict),
		).PassThrough(true)
	} else if dirty > 0 && a.gitPanel.snap.IsRepo {
		ui.Box().Key("git-toolbar-count").Style(
			s.Position(s.Absolute), s.Top(2), s.Right(1),
			s.MinWidth(14), s.Height(13), s.Padding(0, 3), s.Radius(7),
			s.Background(a.accentNow), s.Align(s.Center), s.Justify(s.Center),
		).PassThrough(true).Children(func() {
			lbl := fmt.Sprintf("%d", dirty)
			if dirty > 99 {
				lbl = "99+"
			}
			ui.Text(lbl).Style(s.FontSize(8.5), s.FontWeight(700), s.TextColor(white), s.SingleLine(true))
		})
	}
}

func (a *App) gitPanelToolbarButton(t *ui.Theme) {
	sp := a.state.ActiveSpace()
	pal := gitPanelColors(t.Dark, a.look)
	wrap := ui.Box().Key("git-panel-toolbar-btn-wrap").Style(s.Width(30), s.Height(30), s.Align(s.Center), s.Justify(s.Center))
	wrap.Children(func() {
		btn := iconButtonWithTheme(t, "git-panel", iconGitBranch, i18n.T("版本控制"), a.gitToolbarTooltip(), sp == nil || sp.IsExternal())
		if a.gitPanel.open {
			btn.Style(s.Background(glass(t)))
		}
		btn.OnClick(a.toggleGitPanel)
		a.paintGitToolbarBadges(pal)
	})
}

func (a *App) topGitToolbarButton(sp *space.Space) {
	pal := gitPanelColors(a.paperLook.Dark, a.look)
	wrap := ui.Box().Key("top-git-toolbar-btn-wrap").Style(s.Width(30), s.Height(30), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
	wrap.Children(func() {
		btn := a.navIconButton("top-git-panel", iconGitBranch, i18n.T("版本控制"), a.gitToolbarTooltip(), sp == nil || sp.IsExternal())
		if a.gitPanel.open {
			btn.Style(s.Background(a.navColor(glass)))
		}
		btn.OnClick(a.toggleGitPanel)
		a.paintGitToolbarBadges(pal)
	})
}

func (a *App) shouldShowGitSummon() bool {
	sp := a.state.ActiveSpace()
	return !a.gitPanel.open && !a.focus && !a.library.open &&
		!a.updates.whatsNewOpen &&
		!(a.spaceForm.open && a.spaceForm.id == "") &&
		sp != nil && !sp.IsExternal()
}

// gitEditorCornerAddonFor returns the inline bottom-right summon pill callback
// placed inside the editor's word-corner-row so it sits cleanly to the left of
// the word count regardless of selection or goal text width, and respects minimap insets.
func (a *App) gitEditorCornerAddonFor(d *document) func() {
	if d == nil || a.inWindow(d) {
		return nil
	}
	if a.split != nil && len(a.split.panes) > 1 && a.doc != d {
		return nil
	}
	return func() {
		ui.Show(func() bool {
			a.watchModel()
			return a.shouldShowGitSummon()
		}, func() {
			a.gitSummonPillContent(false)
		})
	}
}

// gitDeskSummonButton renders the bottom-right summon pill on Space Home (when no document is open),
// avoiding non-editor views (Whiteboard, Database, PDF, Source) where bottom-right zoom/status bars live.
func (a *App) gitDeskSummonButton() {
	ui.Show(func() bool {
		a.watchModel()
		return a.doc == nil && a.shouldShowGitSummon()
	}, func() {
		a.gitSummonPillContent(true)
	})
}

func (a *App) gitSummonPillContent(absolute bool) {
	ui.DynamicOn(func() string {
		a.watchModel()
		conflicts := a.gitPanelConflictCount()
		dirty := len(a.gitPanel.snap.Changes)
		return fmt.Sprintf("%v|%v|%s|%d|%d|%d|%d",
			a.paperDark || a.look.Dark,
			a.gitPanel.snap.IsRepo,
			a.gitPanel.snap.Branch,
			dirty,
			conflicts,
			a.gitPanel.snap.Ahead,
			a.gitPanel.snap.Behind,
		)
	}, func(string) {
		pal := gitPanelColors(a.paperDark || a.look.Dark, a.look)
		conflicts := a.gitPanelConflictCount()
		dirty := len(a.gitPanel.snap.Changes)
		btn := ui.Row().Key("git-bottom-summon").Style(
			s.Height(24), s.Padding(0, 9), s.Radius(12), s.Gap(5),
			s.Align(s.Center), s.Cursor(s.CursorPointer),
			s.Background(pal.pillBg.Alpha(0.92)),
			s.BorderWidth(1), s.BorderColor(pal.pillBorder),
			s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: -2, Color: pal.popoverShadow.Alpha(0.24)}),
			s.Hover(s.Background(pal.rowHover.Over(pal.pillBg))),
		).Role(ui.RoleButton).Label(i18n.T("版本控制")).Tooltip(a.gitToolbarTooltip())
		if absolute {
			btn.Style(s.Position(s.Absolute), s.Right(16), s.Bottom(10))
		}
		btn.Children(func() {
			ui.Icon(iconGitBranch).Style(s.FontSize(11.5), s.TextColor(pal.accent), s.NoShrink(true))
			ui.Text(i18n.T("版本控制")).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(pal.text), s.NoWrap(true))
			if a.gitPanel.snap.IsRepo && a.gitPanel.snap.Branch != "" {
				ui.Text(a.gitPanel.snap.Branch).Style(s.FontSize(10.5), s.TextColor(pal.muted), s.SingleLine(true), s.MaxWidth(110))
			}
			if conflicts > 0 {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(pal.conflict))
			} else if dirty > 0 && a.gitPanel.snap.IsRepo {
				ui.Box().Style(s.MinWidth(14), s.Height(14), s.Padding(0, 4), s.Radius(7), s.Background(pal.branchBadgeBg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Textf("%d", dirty).Style(s.FontSize(9), s.FontWeight(600), s.TextColor(pal.branchBadgeInk), s.NoWrap(true))
				})
			}
		})
		btn.OnClick(a.toggleGitPanel)
	})
}

// gitBottomDock renders the OpenIDEA-style bottom tool window spanning the
// document area width with a resizable top edge and a spacious 2-column layout.
// Its composer inputs stay permanently mounted across background Git refreshes
// so typing and IME preedit composition are never interrupted.
func (a *App) gitBottomDock() {
	c := ui.Current()
	a.ensureGitScrollStates()
	isOpen := func() bool {
		a.watchModel()
		return a.gitPanel.open && a.state.ActiveSpace() != nil && !a.focus && !a.library.open &&
			!(a.spaceForm.open && a.spaceForm.id == "")
	}
	progress := ui.AnimateTo(func() float32 { return b2f(isOpen()) }, ui.Animation{Duration: slide, Ease: ui.EaseOut})
	targetH := func() float32 {
		a.watchModel()
		return a.gitPanelTargetHeight(c.Size().Get().Height)
	}
	shownH := func() float32 { return targetH() * progress.Get() }

	wrap := ui.Column().Key("git-bottom-dock").Style(
		s.NoShrink(true), s.Overflow(s.Clip), s.Height(shownH),
	).Hidden(func() bool { return shownH() < 0.5 })

	wrap.Children(func() {
		ui.DynamicOn(func() string {
			a.watchModel()
			sp := a.state.ActiveSpace()
			if progress.Get() <= 0.001 || sp == nil {
				return ""
			}
			return fmt.Sprintf("%s|%v", sp.ID, a.paperDark || a.look.Dark)
		}, func(mountKey string) {
			if mountKey == "" {
				return
			}
			sp := a.state.ActiveSpace()
			if sp == nil {
				return
			}
			if (a.gitPanel.spaceID != sp.ID || len(a.gitPanel.timeline.Nodes) == 0 && a.gitPanel.snap.HasHead) && !sp.IsExternal() {
				a.refreshGitPanel()
			}
			a.gitBottomResizeBar(targetH)
			pal := gitPanelColors(a.paperDark || a.look.Dark, a.look)

			ui.Column().Key("git-card").Style(
				s.Grow(1), s.MinHeight(0), s.Radius(10),
				s.Background(pal.cardBg),
				s.BorderWidth(1), s.BorderColor(pal.cardBorder),
				s.Overflow(s.Clip),
			).Children(func() {
				ui.DynamicOn(func() uint64 {
					a.watchModel()
					return a.gitPanel.revision
				}, func(uint64) {
					a.gitBottomHeader(sp, pal)
				})

				ui.Show(func() bool {
					a.watchModel()
					return a.gitPanel.newBranchOpen && a.gitPanel.snap.IsRepo
				}, func() {
					a.gitNewBranchBar(pal)
				})

				ui.Show(func() bool {
					a.watchModel()
					return !a.gitPanel.snap.IsRepo
				}, func() {
					a.gitEmptyRepoView(sp, pal)
				})

				ui.Show(func() bool {
					a.watchModel()
					return a.gitPanel.snap.IsRepo
				}, func() {
					ui.Row().Key("git-bottom-body").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
						ui.Column().Key("git-timeline-pane").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
							ui.DynamicOn(func() uint64 {
								a.watchModel()
								return a.gitPanel.revision
							}, func(uint64) {
								if a.gitPanel.rewindPending != "" {
									a.gitRewindConfirmBanner(pal)
								}
								if a.gitPanel.lastErr != "" {
									a.gitErrorBanner(pal)
								}
								if a.gitPanel.loadErr != "" && a.gitPanel.lastErr == "" {
									a.gitLoadErrorBanner(pal)
								}
								if a.gitPanel.tab == gitTabCheckpoints {
									a.gitCheckpointsView(pal)
								} else {
									a.gitActivityView(pal)
								}
							})
						})
						a.gitCommitConsolePane(sp, pal)
					})
				})
			})
		})
	})
}

func (a *App) gitBottomResizeBar(targetH func() float32) {
	c := ui.Current()
	handle := ui.Box().Key("git-bottom-resize-handle").Style(
		s.Height(8), s.NoShrink(true), s.Cursor(s.CursorResizeNS),
	).Focusable().Role(ui.RoleSplitter).
		Label(i18n.T("调整版本控制面板高度")).
		Tooltip(i18n.T("拖动调整版本控制面板高度；双击恢复默认"))

	handle.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 0 && ev.Kind != ui.PointerCancel {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Clicks == 2 {
				a.setGitPanelPrefsHeight(prefs.DefaultGitPanelHeight)
				a.modelChanged()
				return
			}
			a.gitPanel.dragStartH = targetH()
			a.gitPanel.dragStartY = ev.Window.Y
			a.gitPanel.dragging = true
			a.modelChanged()
		case ui.PointerMove:
			if !a.gitPanel.dragging {
				return
			}
			minH, maxH := a.gitHeightBounds(c.Size().Get().Height)
			next := a.gitPanel.dragStartH + (a.gitPanel.dragStartY - ev.Window.Y)
			a.gitPanel.height = min(maxH, max(minH, next))
			a.modelChanged()
		case ui.PointerRelease, ui.PointerCancel:
			if a.gitPanel.dragging {
				a.gitPanel.dragging = false
				if ev.Kind == ui.PointerRelease {
					a.setGitPanelPrefsHeight(a.gitPanel.height)
				} else {
					a.gitPanel.height = a.gitPanel.dragStartH
				}
				a.modelChanged()
			}
		}
	})
	handle.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if !(a.gitPanel.dragging || p.Hovered() || handle.FocusVisible()) {
			return
		}
		acc := accentFill(a.look)
		cy := r.Y + r.H/2
		pillW := min(float32(44), max(0, r.W-24))
		if pillW > 0 {
			p.Fill(ui.Rect{X: r.X + (r.W-pillW)/2, Y: cy - 1.5, W: pillW, H: 3}, acc.Alpha(0.65), 1.5)
		}
	})
}

func (a *App) gitBottomHeader(sp *space.Space, pal gitPanelPalette) {
	snap := a.gitPanel.snap
	busy := a.gitPanel.anim.busy()

	ui.Row().Key("git-bottom-head").Style(
		s.Height(38), s.NoShrink(true),
		s.Padding(0, 8, 0, 12), s.Gap(8), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.line),
	).Children(func() {
		ui.Icon(iconGitBranch).Style(s.FontSize(14), s.TextColor(pal.accent), s.NoShrink(true))
		ui.Text(i18n.T("版本控制")).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(pal.text), s.NoWrap(true))

		if snap.IsRepo && snap.Branch != "" {
			a.gitBranchMenuButton(snap.Branch)
			ui.Row().Key("git-tab-seg").Style(
				s.Padding(2), s.Radius(7), s.Gap(2),
				s.Background(pal.segTrack), s.BorderWidth(1), s.BorderColor(pal.segTrackBorder),
			).Children(func() {
				mkTab := func(id string, tab uint8, label string) {
					active := a.gitPanel.tab == tab
					pill := ui.Row().Key(id).Style(
						s.Height(22), s.Padding(0, 10), s.Radius(5),
						s.Align(s.Center), s.Cursor(s.CursorPointer),
					).Role(ui.RoleTab).AccessSelected(func() bool { return active })
					if active {
						pill.Style(s.Background(pal.segActiveBg), s.BorderWidth(1), s.BorderColor(pal.segActiveRim))
					}
					pill.Children(func() {
						col := pal.muted
						w := 500
						if active {
							col = pal.text
							w = 600
						}
						ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(w), s.TextColor(col), s.NoWrap(true))
					})
					pill.OnClick(func() {
						a.gitPanel.tab = tab
						a.requestGitScrollToBottom()
						a.gitPanel.revision++
						a.modelChanged()
					})
				}
				mkTab("git-tab-checkpoints", gitTabCheckpoints, i18n.T("检查点"))
				mkTab("git-tab-activity", gitTabActivity, i18n.T("动态"))
			})
		}

		ui.Spacer()
		if snap.IsRepo {
			a.gitHeaderStatus(pal)
		}
		if busy && a.gitPanel.cancelOp != nil {
			a.button("git-cancel-op", i18n.T("取消"), sbtnGhost, false).Style(s.Height(24), s.Padding(0, 8)).OnClick(a.cancelGitOp)
		}

		pullTip := i18n.T("拉取 (Pull)")
		if snap.Behind > 0 {
			pullTip = fmt.Sprintf(i18n.T("拉取 (Pull) · 远端领先 %d 个提交"), snap.Behind)
		}
		a.gitSyncIconButton("git-pull", iconDownload, i18n.T("拉取 (Pull)"), pullTip, snap.Behind, pal, !snap.IsRepo || busy, a.gitPull)

		pushTip := i18n.T("推送 (Push)")
		if snap.Ahead > 0 {
			pushTip = fmt.Sprintf(i18n.T("推送 (Push) · 本地领先 %d 个提交"), snap.Ahead)
		}
		a.gitSyncIconButton("git-push", iconUpload, i18n.T("推送 (Push)"), pushTip, snap.Ahead, pal, !snap.IsRepo || busy, a.gitPush)

		iconButton("git-remote", iconSettings, i18n.T("远端设置…"), i18n.T("远端与作者设置"), sp.IsExternal()).Style(s.Width(26), s.Height(26)).OnClick(a.openGitRemoteModal)
		iconButton("git-refresh", iconRefresh, i18n.T("刷新 Git 状态"), i18n.T("刷新 Git 状态"), false).Style(s.Width(26), s.Height(26)).OnClick(a.refreshGitPanel)
		iconButton("git-close", iconChevronDown, i18n.T("收起版本控制面板"), a.withKey(i18n.T("收起版本控制面板"), "git"), false).Style(s.Width(26), s.Height(26)).OnClick(func() {
			a.gitPanel.open = false
			a.modelChanged()
		})
	})
}

func (a *App) gitSyncIconButton(key string, ico *ui.SVG, label, tip string, count int, pal gitPanelPalette, disabled bool, onClick func()) {
	if count <= 0 {
		iconButton(key, ico, label, tip, disabled).Style(s.Width(26), s.Height(26)).OnClick(onClick)
		return
	}
	btn := ui.Row().Key(key).Style(
		s.Height(24), s.Padding(0, 7), s.Radius(6), s.Gap(3),
		s.Align(s.Center), s.Background(pal.branchBadgeBg),
		s.Cursor(s.CursorPointer),
	).Role(ui.RoleButton).Label(label).Tooltip(tip)
	if disabled {
		btn.Style(s.Opacity(0.45))
	} else {
		btn.OnClick(onClick)
	}
	btn.Children(func() {
		ui.Icon(ico).Style(s.FontSize(12.5), s.TextColor(pal.branchBadgeInk))
		ui.Textf("%d", count).Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(600), s.TextColor(pal.branchBadgeInk), s.NoWrap(true))
	})
}

func (a *App) gitBranchMenuButton(branch string) {
	t := ui.Current().Theme()
	btn := a.menuButton(func(m *editor.PopupMenu) {
		var inactive []string
		for _, br := range a.gitPanel.snap.Branches {
			name := br.Name
			active := br.IsCurrent
			if !active {
				inactive = append(inactive, name)
			}
			editor.GlassCheckMenuItem(m, iconGitBranch, name, active).OnClick(func() {
				if !active {
					a.gitSwitchBranch(name)
				}
			})
		}
		m.Separator()
		editor.GlassMenuItem(m, iconPlus, i18n.T("新建分支…")).OnClick(func() {
			a.gitPanel.newBranchOpen = true
			a.gitPanel.newBranchName = ""
			a.modelChanged()
		})
		if len(inactive) > 0 {
			editor.GlassSubmenuItem(m, iconTrash, i18n.T("删除分支"), func(sub *editor.PopupMenu) {
				for _, name := range inactive {
					brName := name
					editor.GlassMenuItem(sub, iconTrash, brName).OnClick(func() {
						a.gitDeleteBranch(brName)
					})
				}
			})
		}
	}).Key("git-branch-btn").Style(
		s.Height(24), s.Padding(0, 7), s.Radius(6), s.Gap(4),
		s.Align(s.Center), s.Background(hoverFill(t).Alpha(0.7)), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(hoverFill(t))),
	).Role(ui.RoleButton).Label(i18n.T("切换分支")).Tooltip(i18n.T("切换分支"))
	btn.Children(func() {
		ui.Text(branch).Style(s.FontSize(11.5), s.FontWeight(500), s.SingleLine(true), s.MaxWidth(120))
		ui.Icon(iconChevronDown).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
}

func (a *App) gitNewBranchBar(pal gitPanelPalette) {
	ui.Row().Key("git-new-branch-bar").Style(
		s.Height(36), s.NoShrink(true), s.Padding(0, 12), s.Gap(8), s.Align(s.Center),
		s.Background(pal.noteBg), s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.line),
	).Children(func() {
		ui.Icon(iconGitBranch).Style(s.FontSize(13), s.TextColor(pal.accent), s.NoShrink(true))
		ui.Text(i18n.T("新分支名称")).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(pal.muted), s.NoWrap(true))
		in := a.textInput(&a.gitPanel.newBranchName).Placeholder("feature/notes").OnSubmit(a.gitCreateBranch)
		in.Key("git-new-branch-input").AutoFocus().
			Style(
				s.Width(200), s.Height(26), s.Padding(0, 8), s.Radius(6),
				s.FontSize(12), s.TextColor(pal.text), s.Background(pal.composerBg),
				s.BorderWidth(1), s.BorderColor(pal.composerBorder),
			)
		in.OnShortcut(0, ui.KeyEscape, func() {
			a.gitPanel.newBranchOpen = false
			a.gitPanel.newBranchName = ""
			a.modelChanged()
		})
		a.button("git-new-branch-ok", i18n.T("创建并切换"), sbtnPrimary, false).Style(s.Height(24), s.Padding(0, 10)).OnClick(a.gitCreateBranch)
		a.button("git-new-branch-cancel", i18n.T("取消"), sbtnGhost, false).Style(s.Height(24), s.Padding(0, 8)).OnClick(func() {
			a.gitPanel.newBranchOpen = false
			a.gitPanel.newBranchName = ""
			a.modelChanged()
		})
	})
}

func (a *App) gitEmptyRepoView(sp *space.Space, pal gitPanelPalette) {
	ui.Column().Key("git-empty").Style(s.Grow(1), s.Padding(20), s.Gap(10), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Box().Style(s.Width(40), s.Height(40), s.Radius(11), s.Background(pal.branchBadgeBg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Icon(iconGitBranch).Style(s.FontSize(20), s.TextColor(pal.accent))
		})
		ui.Text(sp.Name).Style(s.FontSize(14), s.FontWeight(600), s.TextColor(pal.text))
		ui.Text(i18n.T("将当前空间纳入 Git 版本控制，自动忽略 .arcmd/ 与系统临时文件，支持分支时间线回退与远端同步。")).
			Style(s.FontSize(12), s.TextColor(pal.muted), s.TextAlign(s.Center), s.MaxWidth(420))
		ui.Row().Style(s.Gap(8), s.MarginTop(2)).Children(func() {
			a.button("git-init-btn", i18n.T("初始化 Git 仓库"), sbtnPrimary, sp.IsExternal()).OnClick(a.gitInitRepo)
			a.button("git-empty-remote", i18n.T("远端设置…"), sbtnSecondary, sp.IsExternal()).OnClick(a.openGitRemoteModal)
		})
	})
}

func (a *App) gitHeaderStatus(pal gitPanelPalette) {
	anim := a.gitPanel.anim
	snap := a.gitPanel.snap
	conflicts := a.gitPanelConflictCount()
	dotCol := pal.muted
	label := fmt.Sprintf(i18n.T("%d 个提交"), len(a.gitPanel.timeline.Nodes))
	if a.gitPanel.timeline.BranchCount > 1 {
		label += " · " + fmt.Sprintf(i18n.T("%d 个分支"), a.gitPanel.timeline.BranchCount)
	}
	if snap.Ahead > 0 || snap.Behind > 0 {
		if snap.Ahead > 0 {
			label += fmt.Sprintf(" · ↑%d", snap.Ahead)
		}
		if snap.Behind > 0 {
			label += fmt.Sprintf(" · ↓%d", snap.Behind)
		}
	}
	switch {
	case anim.phase == gitAnimMergedWave:
		dotCol = pal.merged
		if anim.isMerge {
			label = i18n.T("已合并")
		} else {
			label = i18n.T("已提交")
		}
	case anim.phase == gitAnimConflict || conflicts > 0:
		dotCol = pal.conflict
		label = fmt.Sprintf(i18n.T("%d 处冲突"), conflicts)
	case anim.phase == gitAnimReady:
		dotCol = pal.ready
		label = i18n.T("准备合并")
	case anim.busy():
		dotCol = pal.accent
		label = i18n.T("同步中…")
	}
	ui.Row().Style(s.Gap(5), s.Align(s.Center), s.PaddingEnd(4)).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(dotCol))
		ui.Text(label).Style(s.FontSize(11), s.TextColor(pal.muted), s.NoWrap(true))
	})
}

func (a *App) gitRewindConfirmBanner(pal gitPanelPalette) {
	hash := a.gitPanel.rewindPending
	ui.Row().Key("git-rewind-guard").Style(
		s.Margin(8, 10, 0, 10), s.Padding(7, 10), s.Radius(8), s.Gap(8),
		s.Align(s.Center), s.Background(pal.conflictBg), s.BorderWidth(1), s.BorderColor(pal.conflictBorder),
	).Children(func() {
		ui.Icon(iconAlert).Style(s.FontSize(14), s.TextColor(pal.conflict), s.NoShrink(true))
		ui.Textf(i18n.T("有 %d 个未提交修改，是否先提交检查点再回退？"), len(a.gitPanel.snap.Changes)).
			Style(s.FontSize(11.5), s.TextColor(pal.text), s.Grow(1), s.SingleLine(true))
		a.button("git-rewind-commit-go", i18n.T("提交并回退"), sbtnPrimary, false).Style(s.Height(24), s.Padding(0, 10), s.NoShrink(true)).OnClick(func() {
			a.gitRewind(hash, true)
		})
		a.button("git-rewind-cancel", i18n.T("取消"), sbtnGhost, false).Style(s.Height(24), s.Padding(0, 8), s.NoShrink(true)).OnClick(func() {
			a.gitPanel.rewindPending = ""
			a.gitPanel.revision++
			a.modelChanged()
		})
	})
}

func (a *App) gitErrorBanner(pal gitPanelPalette) {
	ui.Row().Key("git-error-bar").Style(
		s.Margin(8, 10, 0, 10), s.Padding(7, 10), s.Radius(8), s.Gap(6),
		s.Align(s.Center), s.Background(pal.conflictBg), s.BorderWidth(1), s.BorderColor(pal.conflictBorder),
	).Children(func() {
		ui.Icon(iconAlert).Style(s.FontSize(13), s.TextColor(pal.conflict), s.NoShrink(true))
		ui.Text(a.gitPanel.lastErr).Style(s.FontSize(11), s.TextColor(pal.text), s.Grow(1), s.SingleLine(true))
		iconButton("git-err-close", iconX, i18n.T("关闭"), "", false).Style(s.Width(20), s.Height(20)).OnClick(func() {
			a.gitPanel.lastErr = ""
			a.gitPanel.revision++
			a.modelChanged()
		})
	})
}

func (a *App) gitLoadErrorBanner(pal gitPanelPalette) {
	ui.Row().Key("git-load-error-bar").Style(
		s.Margin(8, 10, 0, 10), s.Padding(7, 10), s.Radius(8), s.Gap(6),
		s.Align(s.Center), s.Background(pal.conflictBg), s.BorderWidth(1), s.BorderColor(pal.conflictBorder),
	).Children(func() {
		ui.Icon(iconAlert).Style(s.FontSize(13), s.TextColor(pal.conflict), s.NoShrink(true))
		ui.Text(a.gitPanel.loadErr).Style(s.FontSize(11), s.TextColor(pal.text), s.Grow(1), s.SingleLine(true))
	})
}

func (a *App) bindGitAutoScrollBottom(sc *ui.ScrollState) {
	if sc == nil {
		return
	}
	ui.Watch(sc.MaxY, func(maxY, _ float32) {
		if a.gitPanel.scrollToEnd && maxY > 0 {
			sc.ScrollTo(0, maxY)
			a.gitPanel.scrollToEnd = false
		}
	})
	if a.gitPanel.scrollToEnd && sc.MaxY() > 0 {
		sc.ScrollTo(0, sc.MaxY())
		a.gitPanel.scrollToEnd = false
	}
}

// gitCheckpointsView renders the wide OpenIDEA-friendly timeline with vector
// branch rails, branch badges, click-to-expand commit details, and guarded hover-to-Rewind.
func (a *App) gitCheckpointsView(pal gitPanelPalette) {
	c := ui.Current()
	a.ensureGitScrollStates()
	tl := a.gitPanel.timeline
	anim := a.gitPanel.anim
	now := c.Now()
	spin := anim.spinAngle(now)
	conflicts := a.gitPanelConflictCount()
	showPending := anim.busy() || conflicts > 0 || anim.phase == gitAnimReady
	railW := gitRailWidth(tl.MaxLane)

	scroll := ui.ScrollView().Key("git-checkpoints-scroll").TrackScroll(a.gitPanel.cpScroll).Style(s.Grow(1), s.MinHeight(0))
	a.bindGitAutoScrollBottom(a.gitPanel.cpScroll)
	scroll.Children(func() {
		ui.Column().Style(s.Padding(6, 10, 8, 6), s.Gap(0)).Children(func() {
			for i, node := range tl.Nodes {
				rowIdx := i
				nd := node
				expanded := a.gitPanel.expandedHash == nd.Hash
				row := ui.Row().Key("git-cp-"+nd.Hash).Style(
					s.Height(36), s.Radius(7), s.Align(s.Center), s.Gap(6), s.PaddingEnd(10),
					s.Cursor(s.CursorPointer),
				)
				hovered := hoverState(row)
				row.Style(s.Dynamic(func() s.Attr {
					if expanded || hovered.Get() || a.gitPanel.hoveredHash == nd.Hash {
						return s.Background(pal.rowHover)
					}
					return s.Of()
				}))
				row.Draw(func(p *ui.Painter, r ui.Rect) {
					liveAnim := a.gitPanel.anim
					liveNow := p.Now()
					if liveAnim.busy() || liveAnim.phase == gitAnimMergedWave {
						p.AnimationFrame()
					}
					paintGitRailRow(p, r, tl, rowIdx, nd, pal, liveAnim, false, showPending, liveAnim.waveProgress(liveNow, a.reduceMotion), liveAnim.spinAngle(liveNow))
				})
				canRewind := !nd.IsHead && conflicts == 0 && !anim.busy()
				row.Children(func() {
					ui.Box().Style(s.Width(railW), s.NoShrink(true))
					titleText := nd.Title
					if nd.Hash == anim.waveDoneHash && anim.phase == gitAnimMergedWave {
						titleText = scrambleText(nd.Title, anim.scrambleProgress(now, a.reduceMotion))
					}
					titleCol := pal.text
					if !nd.OnActiveBranch {
						titleCol = pal.muted
					}
					ui.Icon(iconGitCommit).Style(s.FontSize(13), s.TextColor(titleCol.Alpha(0.75)), s.NoShrink(true))
					ui.Text(titleText).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(titleCol), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
					for _, br := range nd.Branches {
						bg, ink := pal.branchBadgeSide, pal.muted
						if nd.OnActiveBranch {
							bg, ink = pal.branchBadgeBg, pal.branchBadgeInk
						}
						ui.Box().Style(s.Padding(1, 6), s.Radius(5), s.Background(bg), s.NoShrink(true)).Children(func() {
							ui.Text(br).Style(s.FontSize(10.5), s.FontWeight(500), s.TextColor(ink), s.NoWrap(true))
						})
					}
					ui.Spacer()
					ui.Show(func() bool {
						return canRewind && (hovered.Get() || a.gitPanel.hoveredHash == nd.Hash)
					}, func() {
						rew := ui.Row().Key("git-rewind-"+nd.ShortHash).Style(
							s.Height(24), s.Padding(0, 10), s.Radius(6), s.Gap(4),
							s.Align(s.Center), s.Background(pal.rewindBg),
							s.BorderWidth(1), s.BorderColor(pal.rewindBorder),
							s.Cursor(s.CursorPointer), s.NoShrink(true),
						).Role(ui.RoleButton).Label(i18n.T("回退"))
						rew.Children(func() {
							ui.Icon(iconRotateCcw).Style(s.FontSize(11.5), s.TextColor(pal.rewindInk))
							ui.Text(i18n.T("回退")).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(pal.rewindInk), s.NoWrap(true))
						})
						rew.OnClick(func() {
							a.gitRewind(nd.Hash, false)
						})
					})
					ui.Show(func() bool {
						return !canRewind || !(hovered.Get() || a.gitPanel.hoveredHash == nd.Hash)
					}, func() {
						ui.Row().Style(s.Gap(10), s.Align(s.Center), s.NoShrink(true)).Children(func() {
							ui.Text(nd.ShortHash).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.muted.Alpha(0.85)), s.NoWrap(true))
							if nd.FileCount > 0 {
								ui.Textf(i18n.T("%d 个文件"), nd.FileCount).Style(s.FontSize(11), s.TextColor(pal.muted), s.NoWrap(true))
							}
							ui.Text(nd.Author).Style(s.FontSize(11), s.TextColor(pal.muted), s.NoWrap(true))
							ui.Text(gitRelativeTime(nd.When, now)).Style(s.FontSize(11), s.TextColor(pal.muted), s.NoWrap(true))
						})
					})
				})
				row.OnClick(func() {
					if a.gitPanel.expandedHash == nd.Hash {
						a.gitPanel.expandedHash = ""
					} else {
						a.gitPanel.expandedHash = nd.Hash
					}
					a.gitPanel.revision++
					a.modelChanged()
				})
				row.OnHover(func(in bool) {
					if in {
						a.gitPanel.hoveredHash = nd.Hash
					} else if a.gitPanel.hoveredHash == nd.Hash {
						a.gitPanel.hoveredHash = ""
					}
					a.modelChanged()
				})

				if expanded && (nd.Body != "" || len(nd.Files) > 0) {
					detail := ui.Row().Key("git-cp-detail-"+nd.Hash).Style(s.Align(s.Stretch), s.Gap(6), s.PaddingEnd(10))
					detail.Draw(func(p *ui.Painter, r ui.Rect) {
						liveAnim := a.gitPanel.anim
						liveNow := p.Now()
						if liveAnim.busy() || liveAnim.phase == gitAnimMergedWave {
							p.AnimationFrame()
						}
						paintGitRailPassThrough(p, r, tl, rowIdx+1, pal, liveAnim, false, showPending, liveAnim.waveProgress(liveNow, a.reduceMotion))
					})
					detail.Children(func() {
						ui.Box().Style(s.Width(railW), s.NoShrink(true))
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Padding(4, 0, 8, 2), s.Gap(5)).Children(func() {
							if nd.Body != "" {
								ui.Box().Style(
									s.Padding(6, 9), s.Radius(7),
									s.Background(pal.noteBg),
									s.BorderWidth(1), s.BorderColor(pal.noteBorder),
								).Children(func() {
									ui.Text(nd.Body).Style(s.FontSize(11.5), s.TextColor(pal.subtle))
								})
							}
							if len(nd.Files) > 0 {
								ui.Row().Style(s.Wrap(true), s.Gap(4)).Children(func() {
									for _, f := range nd.Files {
										fc := f
										a.gitFileChip(fc, pal, func() { a.gitOpenCommitDiff(nd.Hash, fc.Path) })
									}
								})
							}
						})
					})
				}
			}

			if showPending {
				a.gitPendingRow(len(tl.Nodes) > 0, railW, pal, anim, spin, conflicts, now)
			}
			if len(tl.Nodes) == 0 && !showPending {
				ui.Box().Style(s.Padding(28, 12), s.Align(s.Center)).Children(func() {
					ui.Text(i18n.T("工作区干净，无未提交变更")).Style(s.FontSize(12.5), s.TextColor(pal.muted))
				})
			}
		})
	})
}

func (a *App) gitPendingRow(hasHistory bool, railW float32, pal gitPanelPalette, anim gitAnimState, spin float32, conflicts int, now time.Time) {
	_ = spin
	_ = now
	pRow := ui.Row().Key("git-pending-row").Style(
		s.MinHeight(38), s.Radius(7), s.Align(s.Center), s.Gap(6), s.PaddingEnd(10),
	)
	pRow.Draw(func(p *ui.Painter, r ui.Rect) {
		liveAnim := a.gitPanel.anim
		liveNow := p.Now()
		if liveAnim.busy() || liveAnim.phase == gitAnimMergedWave {
			p.AnimationFrame()
		}
		paintGitPendingRailRow(p, r, hasHistory, pal, liveAnim, liveAnim.spinAngle(liveNow), conflicts)
		if liveAnim.busy() {
			paintRowProgressBar(p, r, liveAnim.pendingProgress(liveNow), pal.progressBar)
		}
	})
	pRow.Children(func() {
		ui.Box().Style(s.Width(railW), s.NoShrink(true))
		label := anim.pendingTitle
		col := pal.text
		switch {
		case anim.phase == gitAnimConflict || conflicts > 0:
			label = fmt.Sprintf(i18n.T("待合并冲突 · %d 处冲突"), conflicts)
			col = pal.conflict
		case anim.phase == gitAnimReady:
			label = i18n.T("变更已就绪")
			col = pal.ready
		case anim.phase == gitAnimPulling:
			label = i18n.T("正在拉取…")
		case anim.phase == gitAnimPushing:
			label = i18n.T("正在推送…")
		case anim.phase == gitAnimResolving:
			label = i18n.T("正在合并…")
		case anim.phase == gitAnimCommitting:
			if label == "" {
				label = i18n.T("正在提交…")
			}
		}
		ui.Text(label).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(col), s.SingleLine(true), s.Grow(1))
		if conflicts > 0 {
			a.button("git-pending-abort", i18n.T("放弃合并"), sbtnGhost, false).Style(s.Height(24), s.Padding(0, 8), s.NoShrink(true)).OnClick(a.gitAbortMerge)
			a.button("git-pending-resolve", i18n.T("解决冲突"), sbtnPrimary, false).Style(s.Height(24), s.Padding(0, 10), s.NoShrink(true)).OnClick(a.gitOpenNextConflict)
		}
	})
}

// gitActivityView renders the grouped activity stream with continuous colored
// vector rails across day headers, clickable file chips (+N -M), and multiline commit notes.
func (a *App) gitActivityView(pal gitPanelPalette) {
	c := ui.Current()
	a.ensureGitScrollStates()
	tl := a.gitPanel.timeline
	anim := a.gitPanel.anim
	now := c.Now()
	spin := anim.spinAngle(now)
	conflicts := a.gitPanelConflictCount()
	showPending := anim.busy() || conflicts > 0 || anim.phase == gitAnimReady
	railW := gitRailWidth(tl.MaxLane)

	scroll := ui.ScrollView().Key("git-activity-scroll").TrackScroll(a.gitPanel.actScroll).Style(s.Grow(1), s.MinHeight(0))
	a.bindGitAutoScrollBottom(a.gitPanel.actScroll)
	scroll.Children(func() {
		ui.Column().Style(s.Padding(6, 12, 10, 6), s.Gap(0)).Children(func() {
			if conflicts > 0 && a.gitPanel.snap.PendingMerge != nil {
				a.gitGroupHeading(i18n.T("待合并冲突"), pal)
				for _, cf := range a.gitPanel.snap.PendingMerge.Conflicts {
					conflict := cf
					ui.Row().Key("git-cf-"+conflict.Path).Style(
						s.Margin(0, 0, 4, railW+6), s.Padding(6, 10), s.Radius(8), s.Gap(8), s.Align(s.Center),
						s.Background(pal.conflictBg), s.BorderWidth(1), s.BorderColor(pal.conflictBorder),
						s.Cursor(s.CursorPointer),
					).Children(func() {
						ui.Icon(iconAlert).Style(s.FontSize(13), s.TextColor(pal.conflict), s.NoShrink(true))
						ui.Text(path.Base(conflict.Path)).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(pal.text), s.Grow(1), s.SingleLine(true))
						if conflict.Binary {
							a.button("git-act-bin-local-"+conflict.Path, i18n.T("保留本地"), sbtnSecondary, false).Style(s.Height(22), s.Padding(0, 8)).OnClick(func() {
								a.gitResolveBinaryConflict(conflict.Path, false)
							})
							a.button("git-act-bin-rem-"+conflict.Path, i18n.T("采用远端"), sbtnPrimary, false).Style(s.Height(22), s.Padding(0, 8)).OnClick(func() {
								a.gitResolveBinaryConflict(conflict.Path, true)
							})
						} else {
							ui.Text(i18n.T("解决冲突")).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(pal.conflict), s.NoWrap(true))
						}
					}).OnClick(func() {
						if !conflict.Binary {
							if sp := a.state.ActiveSpace(); sp != nil {
								a.openMergeForGitConflict(sp, conflict)
							}
						}
					})
				}
			}

			lastGroup := ""
			for i, node := range tl.Nodes {
				rowIdx := i
				grp := gitDayGroup(node.When, now)
				if grp != lastGroup {
					lastGroup = grp
					a.gitActivityDayHeader(grp, rowIdx, railW, tl, pal, showPending)
				}
				nd := node
				item := ui.Row().Key("git-act-"+nd.Hash).Style(
					s.Align(s.Stretch), s.Gap(6), s.PaddingEnd(4),
				)
				item.Draw(func(p *ui.Painter, r ui.Rect) {
					liveAnim := a.gitPanel.anim
					liveNow := p.Now()
					if liveAnim.busy() || liveAnim.phase == gitAnimMergedWave {
						p.AnimationFrame()
					}
					paintGitRailRow(p, r, tl, rowIdx, nd, pal, liveAnim, true, showPending, liveAnim.waveProgress(liveNow, a.reduceMotion), liveAnim.spinAngle(liveNow))
				})
				item.Children(func() {
					ui.Box().Style(s.Width(railW), s.NoShrink(true))
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Padding(7, 0, 9, 0), s.Gap(5)).Children(func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(nd.Author).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(pal.text), s.NoWrap(true))
							ui.Text(nd.Title).Style(s.FontSize(12), s.TextColor(pal.subtle), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
							ui.Spacer()
							ui.Text(nd.ShortHash).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.muted), s.NoWrap(true))
							ui.Text(gitClockTime(nd.When)).Style(s.FontSize(10.5), s.TextColor(pal.muted), s.NoWrap(true))
						})
						if len(nd.Files) > 0 {
							ui.Row().Style(s.Wrap(true), s.Gap(4)).Children(func() {
								limit := min(8, len(nd.Files))
								for _, f := range nd.Files[:limit] {
									fc := f
									a.gitFileChip(fc, pal, func() { a.gitOpenCommitDiff(nd.Hash, fc.Path) })
								}
								if len(nd.Files) > limit {
									ui.Textf("+%d", len(nd.Files)-limit).Style(s.FontSize(10.5), s.TextColor(pal.muted), s.Padding(2, 4))
								}
							})
						}
						if nd.Body != "" {
							ui.Box().Style(
								s.Padding(7, 10), s.Radius(8),
								s.Background(pal.noteBg),
								s.BorderWidth(1), s.BorderColor(pal.noteBorder),
							).Children(func() {
								ui.Text(nd.Body).Style(s.FontSize(11.5), s.TextColor(pal.subtle))
							})
						}
					})
				})
			}

			if showPending {
				a.gitPendingRow(len(tl.Nodes) > 0, railW, pal, anim, spin, conflicts, now)
			}
		})
	})
}

func (a *App) gitActivityDayHeader(label string, beforeRow int, railW float32, tl spacegit.Timeline, pal gitPanelPalette, hasPendingBelow bool) {
	hdr := ui.Row().Style(s.Align(s.Center), s.Gap(6))
	if beforeRow > 0 {
		hdr.Draw(func(p *ui.Painter, r ui.Rect) {
			liveAnim := a.gitPanel.anim
			liveNow := p.Now()
			if liveAnim.busy() || liveAnim.phase == gitAnimMergedWave {
				p.AnimationFrame()
			}
			paintGitRailPassThrough(p, r, tl, beforeRow, pal, liveAnim, true, hasPendingBelow, liveAnim.waveProgress(liveNow, a.reduceMotion))
		})
	}
	hdr.Children(func() {
		if beforeRow > 0 {
			ui.Box().Style(s.Width(railW), s.NoShrink(true))
			ui.Text(label).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(pal.muted), s.Padding(6, 8, 3, 0))
		} else {
			ui.Text(label).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(pal.muted), s.Padding(6, 8, 3, 8))
		}
	})
}

func (a *App) gitGroupHeading(label string, pal gitPanelPalette) {
	ui.Text(label).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(pal.muted), s.Padding(6, 8, 3, 8))
}

func (a *App) gitFileChip(fc spacegit.FileChange, pal gitPanelPalette, onClick func()) {
	chip := ui.Row().Key("git-chip-"+fc.Path).Style(
		s.Height(22), s.Padding(0, 6), s.Radius(6), s.Gap(5),
		s.Align(s.Center), s.Background(pal.chipBg),
		s.BorderWidth(1), s.BorderColor(pal.chipBorder),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(pal.rowHover)),
	).Role(ui.RoleButton).Label(fc.Path).Tooltip(fc.Path)
	chip.Children(func() {
		ui.Icon(iconFileDiff).Style(s.FontSize(11), s.TextColor(pal.muted), s.NoShrink(true))
		ui.Text(filepath.Base(fc.Path)).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(pal.text), s.SingleLine(true), s.MaxWidth(150))
		if fc.Added > 0 {
			ui.Textf("+%d", fc.Added).Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(600), s.TextColor(pal.addInk))
		}
		if fc.Removed > 0 {
			ui.Textf("−%d", fc.Removed).Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(600), s.TextColor(pal.delInk))
		}
	})
	chip.OnClick(onClick)
}

func (a *App) gitWorkingFileChip(fc spacegit.FileChange, pal gitPanelPalette) {
	chip := ui.Row().Key("git-wt-chip-"+fc.Path).Style(
		s.Height(22), s.Padding(0, 6), s.Radius(6), s.Gap(5),
		s.Align(s.Center), s.Background(pal.chipBg),
		s.BorderWidth(1), s.BorderColor(pal.chipBorder),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(pal.rowHover)),
	).Role(ui.RoleButton).Label(fc.Path).Tooltip(fc.Path)
	chip.Children(func() {
		ui.Icon(iconFileDiff).Style(s.FontSize(11), s.TextColor(pal.muted), s.NoShrink(true))
		ui.Text(filepath.Base(fc.Path)).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(pal.text), s.SingleLine(true), s.MaxWidth(150))
		if fc.Added > 0 {
			ui.Textf("+%d", fc.Added).Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(600), s.TextColor(pal.addInk))
		}
		if fc.Removed > 0 {
			ui.Textf("−%d", fc.Removed).Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(600), s.TextColor(pal.delInk))
		}
	})
	chip.OnClick(func() { a.gitOpenWorkingDiff(fc.Path) })
	a.contextMenu(chip, func(m *editor.PopupMenu) {
		if !fc.Binary {
			editor.GlassMenuItem(m, iconFileDiff, i18n.T("查看文件差异")).OnClick(func() {
				a.gitOpenWorkingDiff(fc.Path)
			})
		}
		editor.GlassMenuItem(m, iconRotateCcw, i18n.T("放弃未提交修改")).OnClick(func() {
			a.gitDiscardFile(fc.Path)
		})
	})
}

func (a *App) gitWorkingFileRow(fc spacegit.FileChange, pal gitPanelPalette) {
	row := ui.Row().Key("git-wt-row-"+fc.Path).Style(
		s.MinHeight(26), s.Padding(2, 6), s.Radius(6), s.Gap(6),
		s.Align(s.Center), s.Background(pal.chipBg),
		s.BorderWidth(1), s.BorderColor(pal.chipBorder),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(pal.rowHover)),
	)
	row.Children(func() {
		stCol := pal.accent
		switch fc.Status {
		case spacegit.StatusAdded, spacegit.StatusUntracked:
			stCol = pal.addInk
		case spacegit.StatusDeleted:
			stCol = pal.delInk
		case spacegit.StatusConflicted:
			stCol = pal.conflict
		}
		ui.Text(fc.Status.String()).Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(700), s.TextColor(stCol), s.Width(12), s.NoShrink(true))
		ui.Text(fc.Path).Style(s.FontSize(11), s.TextColor(pal.text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		if fc.Added > 0 {
			ui.Textf("+%d", fc.Added).Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(600), s.TextColor(pal.addInk), s.NoShrink(true))
		}
		if fc.Removed > 0 {
			ui.Textf("−%d", fc.Removed).Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(600), s.TextColor(pal.delInk), s.NoShrink(true))
		}
		iconButton("git-discard-"+fc.Path, iconRotateCcw, i18n.T("放弃未提交修改"), i18n.T("放弃未提交修改"), false).
			Style(s.Width(20), s.Height(20), s.NoShrink(true)).
			OnClick(func() { a.gitDiscardFile(fc.Path) })
	})
	row.OnClick(func() {
		if !fc.Binary {
			a.gitOpenWorkingDiff(fc.Path)
		}
	})
}

// gitConflictSnippetCard renders the inline conflict preview card showing
// remote vs local conflicting lines with amber/blue vertical bars, binary
// conflict resolution buttons, and an Abort Merge escape hatch.
func (a *App) gitConflictSnippetCard(pal gitPanelPalette) {
	pm := a.gitPanel.snap.PendingMerge
	if pm == nil {
		return
	}
	remoteAuthor := pm.RemoteAuthor
	if remoteAuthor == "" {
		remoteAuthor = i18n.T("远端")
	}
	ui.Column().Key("git-conflict-popover").Style(
		s.Padding(9, 10), s.Radius(9), s.Gap(7),
		s.Background(pal.popoverBg),
		s.BorderWidth(1), s.BorderColor(pal.conflictBorder),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Icon(iconAlert).Style(s.FontSize(13), s.TextColor(pal.conflict))
			ui.Text(i18n.T("冲突详情")).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.text), s.Grow(1))
			ui.Textf(i18n.T("%d 处冲突"), len(pm.Conflicts)).Style(s.FontSize(10.5), s.TextColor(pal.conflict))
			a.button("git-card-abort-merge", i18n.T("放弃合并"), sbtnGhost, false).Style(s.Height(22), s.Padding(0, 7)).OnClick(a.gitAbortMerge)
		})
		for _, cf := range pm.Conflicts[:min(4, len(pm.Conflicts))] {
			conflict := cf
			ui.Column().Style(s.Gap(4)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Text(conflict.Path).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(600), s.TextColor(pal.text), s.Grow(1), s.SingleLine(true))
					if conflict.Binary {
						a.button("git-bin-local-"+conflict.Path, i18n.T("保留本地"), sbtnSecondary, false).Style(s.Height(21), s.Padding(0, 7)).OnClick(func() {
							a.gitResolveBinaryConflict(conflict.Path, false)
						})
						a.button("git-bin-remote-"+conflict.Path, i18n.T("采用远端"), sbtnPrimary, false).Style(s.Height(21), s.Padding(0, 7)).OnClick(func() {
							a.gitResolveBinaryConflict(conflict.Path, true)
						})
					} else {
						a.button("git-open-cf-"+conflict.Path, i18n.T("合并"), sbtnSecondary, false).Style(s.Height(21), s.Padding(0, 7)).OnClick(func() {
							if sp := a.state.ActiveSpace(); sp != nil {
								a.openMergeForGitConflict(sp, conflict)
							}
						})
					}
				})
				if conflict.Binary || len(conflict.Snippets) == 0 {
					ui.Text(i18n.T("二进制或整文件冲突")).Style(s.FontSize(10.5), s.TextColor(pal.muted))
				}
				for _, sn := range conflict.Snippets[:min(2, len(conflict.Snippets))] {
					ui.Row().Style(s.Gap(6), s.Align(s.Stretch)).Children(func() {
						ui.Box().Style(s.Width(2), s.Radius(1), s.Background(pal.conflict))
						ui.Text(remoteAuthor).Style(s.FontSize(10.5), s.TextColor(pal.conflict), s.Width(44), s.SingleLine(true))
						ui.Text(sn.RemoteLine).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.subtle), s.Grow(1), s.SingleLine(true))
					})
					ui.Row().Style(s.Gap(6), s.Align(s.Stretch)).Children(func() {
						ui.Box().Style(s.Width(2), s.Radius(1), s.Background(pal.accent))
						ui.Text(i18n.T("本地")).Style(s.FontSize(10.5), s.TextColor(pal.accent), s.Width(44), s.SingleLine(true))
						ui.Text(sn.LocalLine).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.subtle), s.Grow(1), s.SingleLine(true))
					})
				}
			})
		}
	})
}

// gitCommitConsolePane is the right-hand column of the OpenIDEA bottom dock.
// Upper status pills & file list react to gitPanel.revision, while the bottom
// composer card remains stably mounted to preserve focus and IME preedit state.
func (a *App) gitCommitConsolePane(sp *space.Space, pal gitPanelPalette) {
	ui.Column().Key("git-composer-wrap").Style(
		s.Width(gitSidePaneWidth), s.NoShrink(true), s.MinHeight(0),
		s.Padding(10, 10, 10, 10), s.Gap(8),
		s.BorderWidth(0, 0, 0, 1), s.BorderColor(pal.line),
	).Children(func() {
		// Upper reactive area: status pills + middle scrollable file tray / conflict details.
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Gap(8)).Children(func() {
			ui.DynamicOn(func() uint64 {
				a.watchModel()
				return a.gitPanel.revision
			}, func(uint64) {
				anim := a.gitPanel.anim
				snap := a.gitPanel.snap
				conflicts := a.gitPanelConflictCount()
				canCommitNow := !anim.busy() && conflicts == 0 && (len(snap.Changes) > 0 || snap.PendingMerge != nil)

				// Top floating status pill + diff count pill strip.
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
					pill := ui.Row().Key("git-action-pill").Style(
						s.Height(25), s.Padding(0, 9), s.Radius(13), s.Gap(6),
						s.Align(s.Center), s.Background(pal.pillBg),
						s.BorderWidth(1), s.BorderColor(pal.pillBorder),
					).Role(ui.RoleButton)

					pillLabel := i18n.T("提交变更")
					pillInk := pal.text
					pillInteractive := canCommitNow || conflicts > 0
					switch {
					case anim.busy():
						pillInteractive = false
						pillLabel = i18n.T("正在提交…")
						if anim.phase == gitAnimPushing {
							pillLabel = i18n.T("正在推送…")
						} else if anim.phase == gitAnimPulling {
							pillLabel = i18n.T("正在拉取…")
						} else if anim.phase == gitAnimResolving {
							pillLabel = i18n.T("正在合并…")
						}
					case anim.phase == gitAnimMergedWave:
						pillInteractive = false
						pillInk = pal.merged
						pill.Style(s.Background(pal.mergedBg), s.BorderColor(pal.mergedBorder))
						if anim.isMerge {
							pillLabel = i18n.T("已合并")
						} else {
							pillLabel = i18n.T("已提交")
						}
					case conflicts > 0:
						pillInk = pal.conflict
						pill.Style(s.Background(pal.conflictBg), s.BorderColor(pal.conflictBorder))
						pillLabel = fmt.Sprintf(i18n.T("%d 处冲突"), conflicts)
					case anim.phase == gitAnimReady:
						pillInk = pal.ready
						pill.Style(s.Background(pal.readyBg), s.BorderColor(pal.readyBorder))
						pillLabel = i18n.T("准备合并")
					case a.gitPanel.syncTarget == 1:
						pillLabel = i18n.T("提交并推送")
						if !canCommitNow {
							pillInk = pal.muted
						}
					default:
						if !canCommitNow {
							pillInk = pal.muted
						}
					}
					if pillInteractive {
						pill.Style(s.Cursor(s.CursorPointer))
					}

					pill.Children(func() {
						if anim.busy() {
							spin := ui.Box().Style(s.Width(12), s.Height(12))
							spin.Draw(func(p *ui.Painter, r ui.Rect) {
								liveAnim := a.gitPanel.anim
								p.AnimationFrame()
								paintSpinnerRing(p, r.X+r.W/2, r.Y+r.H/2, 4.6, liveAnim.spinAngle(p.Now()), pal.accent)
							})
						} else if conflicts > 0 || anim.phase == gitAnimMergedWave {
							ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(pillInk))
						} else if anim.phase == gitAnimReady {
							ui.Icon(iconCheck).Style(s.FontSize(11.5), s.TextColor(pillInk))
						}
						ui.Text(pillLabel).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(pillInk), s.NoWrap(true))
					})
					if pillInteractive {
						pill.OnClick(func() {
							if conflicts > 0 {
								a.gitOpenNextConflict()
								return
							}
							a.gitSubmitCommit()
						})
					}

					// Diff summary pill: +482 −37 ■■■■■ (toggles compact chips vs detailed per-file list with discard action).
					hasChanges := len(snap.Changes) > 0
					diffPill := ui.Row().Key("git-diff-pill").Style(
						s.Height(25), s.Padding(0, 9), s.Radius(13), s.Gap(6),
						s.Align(s.Center), s.Background(pal.pillBg),
						s.BorderWidth(1), s.BorderColor(pal.pillBorder),
					).Role(ui.RoleButton).Tooltip(i18n.T("切换文件列表视图"))
					if a.gitPanel.diffExpanded && hasChanges {
						diffPill.Style(s.BorderColor(pal.accent.Alpha(0.55)))
					}
					if hasChanges {
						diffPill.Style(s.Cursor(s.CursorPointer))
						diffPill.OnClick(func() {
							a.gitPanel.diffExpanded = !a.gitPanel.diffExpanded
							a.gitPanel.revision++
							a.modelChanged()
						})
					}
					diffPill.Children(func() {
						ui.Textf("+%d", snap.TotalAdded).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(600), s.TextColor(pal.addInk))
						ui.Textf("−%d", snap.TotalRemoved).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(600), s.TextColor(pal.delInk))
						sq := ui.Box().Style(s.Width(diffSquaresWidth()), s.Height(10), s.NoShrink(true))
						sq.Draw(func(p *ui.Painter, r ui.Rect) {
							paintDiffSquares(p, r.X, r.Y+r.H/2, snap.TotalAdded, snap.TotalRemoved, pal)
						})
					})

					ui.Spacer()
					if conflicts > 0 {
						a.button("git-resolve-btn", i18n.T("解决冲突"), sbtnPrimary, false).Style(s.Height(25), s.Padding(0, 10)).OnClick(a.gitOpenNextConflict)
					}
				})

				// Middle scrollable area: inline conflict snippet card or changed files list.
				mid := ui.ScrollView().Key("git-console-mid").Style(s.Grow(1), s.MinHeight(0))
				mid.Children(func() {
					ui.Column().Style(s.Gap(6), s.PaddingEnd(2)).Children(func() {
						if conflicts > 0 && snap.PendingMerge != nil {
							a.gitConflictSnippetCard(pal)
						} else if len(snap.Changes) > 0 {
							ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
								ui.Textf(i18n.T("待提交文件")+" (%d)", len(snap.Changes)).Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(pal.muted), s.Grow(1))
								diffAll := ui.Text(i18n.T("全部差异")).Style(s.FontSize(10.5), s.FontWeight(500), s.TextColor(pal.accent), s.Cursor(s.CursorPointer))
								diffAll.OnClick(a.gitOpenAllWorkingDiffs)
							})
							if a.gitPanel.diffExpanded {
								ui.Column().Key("git-diff-list").Style(s.Gap(4)).Children(func() {
									for _, ch := range snap.Changes {
										a.gitWorkingFileRow(ch, pal)
									}
								})
							} else {
								ui.Row().Key("git-diff-tray").Style(s.Wrap(true), s.Gap(4)).Children(func() {
									for _, ch := range snap.Changes {
										a.gitWorkingFileChip(ch, pal)
									}
								})
							}
						} else {
							ui.Box().Style(s.Padding(12, 4), s.Align(s.Center)).Children(func() {
								ui.Text(i18n.T("工作区干净，无未提交变更")).Style(s.FontSize(11.5), s.TextColor(pal.muted))
							})
						}
					})
				})
			})
		})

		// Stably mounted bottom rounded composer card: never recreated on gitPanel.revision!
		ui.Column().Key("git-composer-card").Style(
			s.Padding(9, 10, 8, 10), s.Radius(11), s.Gap(7), s.NoShrink(true),
			s.Background(pal.composerBg),
			s.BorderWidth(1), s.BorderColor(pal.composerBorder),
		).Children(func() {
			inp := a.textInput(&a.gitPanel.commitMsg).
				Placeholder(i18n.T("输入提交说明…")).
				OnSubmit(a.gitSubmitCommit)
			inp.Key("git-commit-input").
				Label(i18n.T("输入提交说明…")).
				Style(s.FontSize(12.5), s.TextColor(pal.text), s.Background(s.Transparent), s.BorderWidth(0), s.Height(24), s.Padding(0))
			inp.OnShortcut(ctrlCmd(), ui.KeyEnter, a.gitSubmitCommit)

			ui.Show(func() bool {
				a.watchModel()
				return a.gitPanel.showNoteInput
			}, func() {
				bodyArea := a.textArea(&a.gitPanel.commitBody).
					Lines(2, 4).
					Placeholder(i18n.T("可选备注…"))
				bodyArea.Key("git-commit-body").
					Label(i18n.T("可选备注…")).
					Style(s.FontSize(11.5), s.TextColor(pal.subtle), s.Background(s.Transparent), s.BorderWidth(0), s.Padding(2, 0))
				bodyArea.OnShortcut(ctrlCmd(), ui.KeyEnter, a.gitSubmitCommit)
			})

			ui.DynamicOn(func() [4]bool {
				a.watchModel()
				conflicts := a.gitPanelConflictCount()
				canSend := !a.gitPanel.anim.busy() && conflicts == 0 && (len(a.gitPanel.snap.Changes) > 0 || a.gitPanel.snap.PendingMerge != nil)
				return [4]bool{a.gitPanel.showNoteInput, a.gitPanel.syncTarget == 1, canSend, a.gitPanel.snap.RemoteURL != ""}
			}, func(state [4]bool) {
				noteOpen, isRemoteTarget, canSend, _ := state[0], state[1], state[2], state[3]
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					noteTip := i18n.T("添加备注")
					noteIco := iconPlus
					if noteOpen {
						noteTip = i18n.T("隐藏备注")
						noteIco = iconMinus
					}
					noteBtn := ui.Box().Key("git-note-toggle").Style(
						s.Width(24), s.Height(24), s.Radius(12),
						s.Background(pal.chipBg), s.BorderWidth(1), s.BorderColor(pal.chipBorder),
						s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
					).Role(ui.RoleButton).Label(noteTip).Tooltip(noteTip)
					noteBtn.Children(func() {
						ui.Icon(noteIco).Style(s.FontSize(12), s.TextColor(pal.subtle))
					})
					noteBtn.OnClick(func() {
						a.gitPanel.showNoteInput = !a.gitPanel.showNoteInput
						a.modelChanged()
					})

					ui.Row().Style(
						s.Height(24), s.Padding(0, 7), s.Radius(12), s.Gap(4),
						s.Align(s.Center), s.Background(pal.chipBg),
						s.BorderWidth(1), s.BorderColor(pal.chipBorder),
					).Children(func() {
						ui.Icon(iconFolder).Style(s.FontSize(11), s.TextColor(pal.muted))
						ui.Text(sp.Name).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(pal.subtle), s.SingleLine(true), s.MaxWidth(76))
					})

					ui.Row().Key("git-target-seg").Style(
						s.Padding(2), s.Radius(12), s.Gap(1),
						s.Background(pal.segTrack), s.BorderWidth(1), s.BorderColor(pal.segTrackBorder),
					).Children(func() {
						mkTarget := func(id string, target uint8, active bool, ico *ui.SVG, label string) {
							seg := ui.Row().Key(id).Style(
								s.Height(20), s.Padding(0, 7), s.Radius(10), s.Gap(4),
								s.Align(s.Center), s.Cursor(s.CursorPointer),
							).Role(ui.RoleButton).Label(label)
							if active {
								seg.Style(s.Background(pal.segActiveBg), s.BorderWidth(1), s.BorderColor(pal.segActiveRim))
							}
							seg.Children(func() {
								col := pal.muted
								if active {
									col = pal.text
								}
								ui.Icon(ico).Style(s.FontSize(10.5), s.TextColor(col))
								ui.Text(label).Style(s.FontSize(10.5), s.FontWeight(500), s.TextColor(col), s.NoWrap(true))
							})
							seg.OnClick(func() {
								a.gitPanel.syncTarget = target
								a.gitPanel.revision++
								a.modelChanged()
							})
						}
						mkTarget("git-target-local", 0, !isRemoteTarget, iconMonitor, i18n.T("本地"))
						mkTarget("git-target-remote", 1, isRemoteTarget, iconCloud, i18n.T("远端"))
					})

					ui.Spacer()

					sendBg := pal.sendMutedBg
					sendInk := pal.sendMutedInk
					if canSend {
						sendBg = pal.accent
						sendInk = pal.onAccent
					}
					sendLabel := i18n.T("提交变更")
					if isRemoteTarget {
						sendLabel = i18n.T("提交并推送")
					}
					send := ui.Box().Key("git-send-btn").Style(
						s.Width(28), s.Height(28), s.Radius(14),
						s.Background(sendBg), s.Align(s.Center), s.Justify(s.Center),
					).Role(ui.RoleButton).Label(sendLabel).Tooltip(sendLabel)
					send.Children(func() {
						ui.Icon(iconArrowUp).Style(s.FontSize(14), s.TextColor(sendInk))
					})
					if canSend {
						send.Style(s.Cursor(s.CursorPointer))
						send.OnClick(a.gitSubmitCommit)
					}
				})
			})
		})
	})
}

func gitDayGroup(t, now time.Time) string {
	ny, nm, nd := now.Date()
	ty, tm, td := t.Date()
	if ty == ny && tm == nm && td == nd {
		return i18n.T("今天")
	}
	yest := now.AddDate(0, 0, -1)
	yy, ym, yd := yest.Date()
	if ty == yy && tm == ym && td == yd {
		return i18n.T("昨天")
	}
	return i18n.T("更早")
}

func gitClockTime(t time.Time) string {
	return t.Format("15:04")
}

func gitRelativeTime(t, now time.Time) string {
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return i18n.T("刚刚")
	case d < time.Hour:
		return fmt.Sprintf(i18n.T("%d 分钟前"), int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf(i18n.T("%d 小时前"), int(d.Hours()))
	default:
		return fmt.Sprintf(i18n.T("%d 天前"), int(d.Hours()/24))
	}
}
