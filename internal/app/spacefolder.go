package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
)

const draftDocCountLimit = 200

type draftFolderInfo struct {
	dir           string
	exists        bool
	empty         bool
	docCount      int
	docTruncated  bool
	existingSpace *space.Space
	overlapSpace  *space.Space
	overlapRel    string // "inside" or "contains"
}

func (a *App) isManagedSpaceRoot(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	baseDir := a.defaultSpacesDir()
	if strings.TrimSpace(baseDir) == "" {
		return false
	}
	base := canonicalPath(baseDir)
	target := canonicalPath(dir)
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		if strings.EqualFold(base, target) {
			return false
		}
	}
	return rel != "" && rel != "." && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)) &&
		!filepath.IsAbs(rel)
}

func pathsReferToSameDir(aPath, bPath string) bool {
	if strings.TrimSpace(aPath) == "" || strings.TrimSpace(bPath) == "" {
		return false
	}
	ca := canonicalPath(aPath)
	cb := canonicalPath(bPath)
	if ca == cb {
		return true
	}
	ia, errA := os.Stat(ca)
	ib, errB := os.Stat(cb)
	if errA == nil && errB == nil && ia.IsDir() && ib.IsDir() {
		return os.SameFile(ia, ib)
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return false
}

func isStrictSubpath(parent, child string) bool {
	if strings.TrimSpace(parent) == "" || strings.TrimSpace(child) == "" {
		return false
	}
	cp := canonicalPath(parent)
	cc := canonicalPath(child)
	rel, err := filepath.Rel(cp, cc)
	if err != nil {
		return false
	}
	if (runtime.GOOS == "darwin" || runtime.GOOS == "windows") && strings.EqualFold(cp, cc) {
		return false
	}
	return rel != "" && rel != "." && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)) &&
		!filepath.IsAbs(rel)
}

func (a *App) findSpaceByRoot(dir string) *space.Space {
	if a == nil || a.state == nil || strings.TrimSpace(dir) == "" {
		return nil
	}
	for _, s := range a.state.Spaces {
		if s == nil || s.IsExternal() {
			continue
		}
		if pathsReferToSameDir(s.Root, dir) {
			return s
		}
	}
	return nil
}

func (a *App) findOverlappingSpace(dir string) (*space.Space, string) {
	if a == nil || a.state == nil || strings.TrimSpace(dir) == "" {
		return nil, ""
	}
	for _, s := range a.state.Spaces {
		if s == nil || s.IsExternal() || pathsReferToSameDir(s.Root, dir) {
			continue
		}
		if isStrictSubpath(s.Root, dir) {
			return s, "inside"
		}
		if isStrictSubpath(dir, s.Root) {
			return s, "contains"
		}
	}
	return nil, ""
}

func countFolderDocs(root string, limit int) (count int, truncated bool) {
	walkRoot := root
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		walkRoot = resolved
	}
	_ = filepath.WalkDir(walkRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p == walkRoot {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") || (d.IsDir() && name == "node_modules") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			info, statErr := os.Stat(p)
			if statErr != nil || !info.Mode().IsRegular() {
				return nil
			}
		}
		if vault.IsDocument(name) {
			count++
			if count > limit {
				count = limit
				truncated = true
				return fs.SkipAll
			}
		}
		return nil
	})
	return count, truncated
}

func (a *App) inspectDraftFolder(dir string) draftFolderInfo {
	info := draftFolderInfo{dir: dir}
	if strings.TrimSpace(dir) == "" {
		return info
	}
	st, err := os.Stat(dir)
	if err == nil && st.IsDir() {
		info.exists = true
		if entries, rerr := os.ReadDir(dir); rerr == nil {
			info.empty = len(entries) == 0
		}
		if !info.empty {
			info.docCount, info.docTruncated = countFolderDocs(dir, draftDocCountLimit)
		}
	} else {
		info.empty = true
	}
	info.existingSpace = a.findSpaceByRoot(dir)
	if info.existingSpace == nil {
		info.overlapSpace, info.overlapRel = a.findOverlappingSpace(dir)
	}
	return info
}

// historyRoot returns the root directory passed to the history package for sp.
// When ExternalHistory is enabled, snapshots live under ConfigDir/history/<id>
// so shared folders and Git repositories stay completely free of .arcmd files.
func (a *App) historyRoot(sp *space.Space) string {
	if sp == nil {
		return ""
	}
	if a != nil && sp.ExternalHistory && !sp.IsExternal() && a.cfg.ConfigDir != "" {
		return filepath.Join(a.cfg.ConfigDir, "history", sp.ID)
	}
	return sp.Root
}

func (a *App) setSpaceExternalHistory(sp *space.Space, on bool) {
	if sp == nil || sp.IsExternal() || sp.ExternalHistory == on {
		return
	}
	sp.ExternalHistory = on
	hr := a.historyRoot(sp)
	for _, d := range a.residentDocuments() {
		if d.space == sp {
			d.historyRoot = hr
		}
	}
	if a.versions.open && a.versions.for_ != nil && a.versions.for_.space == sp {
		a.versions.versions, a.versions.err = history.List(hr, a.versions.for_.rel)
		a.versions.sel = 0
		a.versions.shown = ""
	}
	a.invalidateConflictsCache()
	a.saveState()
	if on {
		a.notify("版本历史已设为保存在 ArcMD 数据目录。")
	} else {
		a.notify("版本历史已设为保存在空间文件夹内。")
	}
}

// openFolderPathAsSpace mounts an existing directory as a space, or switches to
// the existing space if that folder is already mounted.
func (a *App) openFolderPathAsSpace(dir string) bool {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "" {
		return false
	}
	info, err := os.Stat(clean)
	if err != nil {
		a.notify("无法打开文件夹：%v", err)
		return false
	}
	if !info.IsDir() {
		a.notify("所选路径不是文件夹：%s", shortPath(clean))
		return false
	}
	if existing := a.findSpaceByRoot(clean); existing != nil {
		a.cancelSpaceForm()
		if a.library.open {
			a.library.open, a.library.frames = false, 0
		}
		a.focus = false
		if a.state.ActiveSpace() != existing {
			a.switchSpace(existing.ID)
		}
		a.notify("已切换到空间「%s」。", existing.Name)
		return true
	}
	a.newSpaceForm()
	a.setDraftFolder(clean)
	return true
}

func (a *App) openDroppedFoldersAsSpaces(paths []string) {
	var dirs []string
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			dirs = append(dirs, p)
		}
	}
	if len(dirs) == 0 {
		a.notify("请将文件夹拖到空间栏以作为空间打开。")
		return
	}
	a.openFolderPathAsSpace(dirs[0])
}

func (a *App) refreshSpaceFolder(sp *space.Space, notify bool) {
	if sp == nil {
		return
	}
	delete(a.pageTrees, sp.ID)
	a.invalidateResolvedImages()
	a.invalidateConflictsCache()
	a.invalidatePageDBCache(sp.ID)
	a.home.indexDirty = true
	if sp.IsExternal() {
		a.refreshExternalTree(sp)
	} else if a.state.ActiveSpace() == sp {
		a.refreshTree()
	}
	for _, d := range a.residentDocuments() {
		if d.space == sp {
			a.withDocument(d, a.checkDisk)
		}
	}
	a.refreshOpenDatabases(sp.ID)
	a.refreshSearch()
	a.syncWatches()
	if a.settingsOpen && a.settingsTab == tabSpaces {
		a.refreshSettingsSpacesCache()
	}
	if notify {
		if a.state.ActiveSpace() == sp && a.treeErr != nil {
			a.notify("读取空间文件夹失败。%v", a.treeErr)
		} else {
			a.notify("已刷新空间「%s」。", sp.Name)
		}
	}
}

func (a *App) onWindowFocus() {
	now := time.Now()
	if !a.lastFocusSync.IsZero() && now.Sub(a.lastFocusSync) < 1500*time.Millisecond {
		return
	}
	a.lastFocusSync = now
	if a.state == nil {
		return
	}
	sp := a.state.ActiveSpace()
	if sp == nil {
		return
	}
	a.syncWatches()
	for _, d := range a.residentDocuments() {
		if d.space == sp {
			a.withDocument(d, a.checkDisk)
		}
	}
	if !sp.IsExternal() && (!a.isManagedSpaceRoot(sp.Root) || a.treeErr != nil) {
		a.refreshTree()
		a.refreshOpenDatabases(sp.ID)
		a.invalidateResolvedImages()
		a.invalidateConflictsCache()
		a.home.indexDirty = true
		a.refreshSearch()
	}
	a.onGitSpaceChanged(sp.ID) // another program may have committed
	if a.settingsOpen && a.settingsTab == tabSpaces {
		a.refreshSettingsSpacesCache()
	}
}

func (a *App) relocateSpaceFolder(sp *space.Space) {
	if sp == nil || sp.IsExternal() || a.win == nil {
		return
	}
	spaceID := sp.ID
	win := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:    win,
			Title:     i18n.T("选择新的空间文件夹"),
			Directory: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		chosen := paths[0]
		win.Update(func() { a.applySpaceFolderRelocation(spaceID, chosen) })
	}()
}

func (a *App) applySpaceFolderRelocation(spaceID, dir string) bool {
	sp := a.state.Get(spaceID)
	if sp == nil || sp.IsExternal() {
		return false
	}
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "" {
		return false
	}
	info, err := os.Stat(clean)
	if err != nil {
		a.notify("无法打开文件夹：%v", err)
		return false
	}
	if !info.IsDir() {
		a.notify("所选路径不是文件夹：%s", shortPath(clean))
		return false
	}
	if pathsReferToSameDir(sp.Root, clean) {
		a.folderChosenAgain(sp)
		a.refreshSpaceFolder(sp, true)
		return true
	}
	if other := a.findSpaceByRoot(clean); other != nil && other.ID != sp.ID {
		a.notify("该文件夹已作为空间「%s」打开。", other.Name)
		return false
	}
	var spaceDocs []*document
	for _, d := range a.residentDocuments() {
		if d.space.ID == spaceID {
			spaceDocs = append(spaceDocs, d)
		}
	}
	if !a.confirmLeaveDocs(spaceDocs, func() { a.applySpaceFolderRelocation(spaceID, clean) }) {
		return false
	}
	a.releasePDFHandles(sp, "")
	for _, d := range spaceDocs {
		a.replaceReferences(d, nil)
	}
	a.beforeFolderChange(sp)
	sp.Root = clean
	if !sp.ExternalHistory && !a.isManagedSpaceRoot(clean) {
		if _, statErr := os.Stat(filepath.Join(clean, filepath.FromSlash(history.Dir))); errors.Is(statErr, os.ErrNotExist) {
			sp.ExternalHistory = true
		}
	}
	delete(a.pageTrees, sp.ID)
	a.invalidateConflictsCache()
	a.invalidateResolvedImages()
	a.invalidatePageDBCache(sp.ID)
	a.home.indexDirty = true
	if a.versions.open && a.versions.for_ != nil && a.versions.for_.space == sp {
		a.versions.open = false
	}
	a.saveState()
	a.syncWatches()
	a.onGitSpaceChanged(sp.ID)
	a.onCloudFilesChanged(sp.ID)
	if a.state.ActiveSpace() == sp {
		a.refreshTree()
		if a.treeErr == nil && sp.LastOpen != "" {
			if _, err := resolveFile(sp, sp.LastOpen); err == nil {
				a.open(sp.LastOpen)
			}
		}
	}
	if a.settingsOpen && a.settingsTab == tabSpaces {
		a.refreshSettingsSpacesCache()
	}
	a.refreshSearch()
	a.notify("已将「%s」的文件夹更改为 %s。", sp.Name, shortPath(clean))
	return true
}

func (a *App) refreshSettingsSpacesCache() {
	if a.state == nil {
		return
	}
	offline := make(map[string]bool, len(a.state.Spaces))
	for _, sp := range a.state.Spaces {
		if sp == nil || sp.IsExternal() {
			continue
		}
		info, err := os.Stat(sp.Root)
		if err != nil || !info.IsDir() {
			offline[sp.ID] = true
		}
	}
	a.settingsSpaceOffline = offline
}
