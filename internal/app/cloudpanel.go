package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/merge"
	"github.com/Ciao1019/ArcMD/internal/plugin"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
)

// This file has the state of the changes panel and what its buttons do: what
// changed on this device since the spaces were last synced, or without a sync
// since older versions, and which documents the user has to decide about.
// cloudview.go draws the panel, and gitmerge.go reads what the sync keeps
// between two runs.

// cloudFile is a file that is not as it was when its space was last synced.
type cloudFile struct {
	path           string
	status         merge.FileStatus
	added, removed int
	counted        bool // added and removed are known
	edited         time.Time
}

// cloudSpace is what is known about a space. When it was never synced, its
// documents are compared with their older versions.
type cloudSpace struct {
	read   bool // what changed is known
	files  []cloudFile
	synced time.Time           // when it was last synced
	copies []persistedConflict // all conflict copies the sync does not list
	places map[conflictID]int  // where the user has to decide
	failed string              // why it could not be read; the rest is older
}

// conflictID names a file two sides changed.
type conflictID struct {
	source mergeSource
	place
}

func (c conflict) id() conflictID { return conflictID{c.source, place{c.space.ID, c.rel}} }

type cloudPanelState struct {
	open     bool
	space    string                // the current one, as onCloudSpace knows
	spaces   map[string]cloudSpace // as they were read last
	looked   map[string]bool       // those findCloudCopies went through
	complete bool                  // all were read since the panel opened
	checked  bool                  // the conflict copies are still there

	reading *cloudReading
	again   cloudExtent          // what to read once that is done
	queued  cloudExtent          // what to read in a moment
	asks    int                  // how often the user asked to read again
	writes  *plugin.FolderSpaces // what a sync under way writes

	failed   string            // why the last sync did not work
	offs     int               // grows while the plugin is off or removed
	synced   bool              // a sync ended, and what it left is still to be read
	syncedTo map[string]string // what cloudSyncedToFile holds, nil until it is read
	// sent are the files it took. Their rows leave one after another, and
	// sending says that they do.
	sent    []cloudSent
	sending bool
	sends   int

	unfolded map[string]bool // the other spaces that show their files
	all      map[string]bool // the spaces that show all of them
	merged   []conflictID    // files whose cards say for a moment that they are
}

type cloudSent struct {
	cloudFile
	at time.Time // when a band crosses its row
}

// cloudExtent is how much is read again: the current space changes most often.
type cloudExtent uint8

const (
	cloudNone cloudExtent = iota
	cloudHere
	cloudAll
)

// cloudReading is what is being read in the background.
type cloudReading struct {
	space  string // the current one
	synced bool   // it began after a sync ended
	stop   context.CancelFunc
}

func (a *App) toggleCloudPanel() {
	if a.cloud.open && !a.focus && !a.library.open {
		a.closeCloudPanel()
		return
	}
	a.openCloudPanel()
}

func (a *App) openCloudPanel() {
	if a.state.ActiveSpace() == nil || a.cfg.Phone {
		return
	}
	a.leaveToSidePanel()
	if a.gitPanel.open {
		a.closeGitPanel()
	}
	if p := &a.cloud; !p.open {
		p.open, p.complete = true, false
	}
	a.makeRoomBeside()
	a.refreshCloud(cloudAll)
	a.modelChanged()
}

func (a *App) closeCloudPanel() {
	a.cloud.open = false
	a.stopReadingCloud()
	a.cloudSettles()
	a.modelChanged()
}

// cloudReadAgain reads everything again because the user asked to.
func (a *App) cloudReadAgain() {
	a.cloud.asks++
	a.invalidateConflictsCache()
	a.refreshCloud(cloudAll)
	a.modelChanged()
}

// onCloudFilesChanged is told that files of a space changed. More of them
// often follow at once.
func (a *App) onCloudFilesChanged(spaceID string) {
	p := &a.cloud
	extent := cloudAll
	if sp := a.state.ActiveSpace(); sp != nil && sp.ID == spaceID {
		extent = cloudHere
	}
	waits := p.queued != cloudNone
	p.queued = max(p.queued, extent)
	if waits {
		return
	}
	run := func() {
		extent := p.queued
		p.queued = cloudNone
		if a.cloudRuns() {
			return // it writes files of its own, and all is read when it ends
		}
		a.refreshReviews(true)
		a.refreshCloud(extent)
	}
	if a.mainCtx == nil {
		run()
		return
	}
	a.mainCtx.After(180*time.Millisecond, run)
}

// cloudFollows has the panel show what the user typed into d, once they pause.
// It is for a document that is not saved by itself: a save tells the panel.
func (a *App) cloudFollows(d *document, now time.Time) {
	if !a.cloud.open || d.isPDF() || d.isBook() {
		return
	}
	if d.noteEdits(); !d.typed {
		return
	}
	if wait := autosaveDelay - now.Sub(d.edited); wait > 0 {
		a.wakeModelAfter(wait)
		return
	}
	d.typed = false
	a.onCloudFilesChanged(d.space.ID)
}

// onCloudSpace is told that another space is the current one, or that other
// spaces are synced.
func (a *App) onCloudSpace() {
	a.cloud.space = a.state.Active
	a.cloudSettles()
	a.refreshReviews(true)
	a.refreshCloud(cloudAll)
	a.findCloudCopies()
}

// findCloudCopies looks once through each synced space for conflict copies that
// wait since ArcMD ran before. The panel finds them when it opens, but the
// button in the toolbar and the strip over a document tell of them without it.
// It does nothing before the window is there, for the start waits for no files.
func (a *App) findCloudCopies() {
	p := &a.cloud
	if p.open || a.cfg.Phone || !a.search.async {
		return
	}
	var roots []cloudRoot
	for _, sp := range a.state.Spaces {
		if a.cloudSyncs(sp.ID) && !p.looked[sp.ID] {
			root := cloudRoot{Space: *sp}
			root.ExternalFiles = maps.Clone(sp.ExternalFiles)
			roots = append(roots, root)
		}
	}
	if len(roots) == 0 {
		return
	}
	if p.looked == nil {
		p.looked = map[string]bool{}
	}
	for _, r := range roots {
		p.looked[r.ID] = true
	}
	a.inBackground(func() func() {
		var found []plugin.SpaceFileKey
		var failed []string
		for _, r := range roots {
			files, err := r.files()
			if err != nil {
				failed = append(failed, r.ID)
			}
			for _, f := range files {
				if _, ok := parseConflictCopyPath(f.Path); ok {
					found = append(found, plugin.SpaceFileKey{SpaceID: r.ID, Path: f.Path})
				}
			}
		}
		return func() {
			for _, id := range failed {
				delete(p.looked, id) // its folder may be back when it is opened next
			}
			a.cloudCopied(found)
			a.modelChanged()
		}
	})
}

// refreshCloud reads what changed on this device. The current space shows
// first, and then the others when all are asked for. What was read for a space
// that is no longer the current one is dropped.
func (a *App) refreshCloud(extent cloudExtent) {
	p := &a.cloud
	if !p.open {
		return
	}
	here := ""
	if sp := a.state.ActiveSpace(); sp != nil {
		here = sp.ID
	}
	if p.reading != nil && p.reading.space == here {
		p.again = max(p.again, extent)
		return
	}
	if p.reading != nil {
		extent = cloudAll // the others may not have been read yet
	}
	synced := p.synced
	a.stopReadingCloud()
	if _, ok := p.spaces[here]; !ok && a.cloudSyncs(here) {
		p.spaces[here] = cloudSpace{synced: a.cloudSyncedAt(here)}
	}
	ctx, stop := context.WithCancel(context.Background())
	r := &cloudReading{space: here, synced: synced, stop: stop}
	p.reading = r
	read := func(roots []cloudRoot, then func()) {
		a.inBackground(func() func() {
			got := map[string]cloudSpace{}
			for _, root := range roots {
				got[root.ID] = root.read(ctx)
			}
			return func() {
				if p.reading != r {
					return
				}
				for id, now := range got {
					a.cloudArrives(id, now)
				}
				then()
				a.modelChanged()
			}
		})
	}
	end := func() {
		stop()
		again := p.again
		p.reading, p.again = nil, cloudNone
		if again != cloudNone {
			a.refreshCloud(again)
		}
	}
	roots := a.cloudRoots(extent)
	first := slices.IndexFunc(roots, func(root cloudRoot) bool { return root.current }) + 1
	read(roots[:first], func() {
		if extent != cloudAll {
			end()
			return
		}
		read(roots[first:], func() {
			p.complete = true
			end()
		})
	})
}

// stopReadingCloud drops what is being read, and what still moves.
func (a *App) stopReadingCloud() {
	p := &a.cloud
	if p.reading != nil {
		p.reading.stop()
		p.reading, p.again = nil, cloudNone
	}
	if p.spaces == nil {
		p.spaces = map[string]cloudSpace{}
	}
	p.synced = false
}

// cloudArrives has the panel show what was read of a space.
func (a *App) cloudArrives(id string, now cloudSpace) {
	p := &a.cloud
	was := p.spaces[id]
	if now.failed != "" {
		was.failed = now.failed
		p.spaces[id] = was
		return
	}
	p.spaces[id] = now
	if r := p.reading; r.synced && r.space == id {
		r.synced = false
		a.cloudSend(was.files, now)
	}
}

// cloudSend has the rows of the files a sync took leave one after another.
func (a *App) cloudSend(was []cloudFile, now cloudSpace) {
	p := &a.cloud
	left := map[string]bool{}
	for _, f := range now.files {
		left[f.path] = true
	}
	for id := range now.places {
		left[id.rel] = true
	}
	was = slices.DeleteFunc(slices.Clone(was), func(f cloudFile) bool { return left[f.path] })
	if len(was) == 0 || a.reduceMotion || a.mainCtx == nil {
		return
	}
	const most = 12 // of them leave on their own, many go together
	each := (len(was) + most - 1) / most
	step := min(620, 1500*float32(each)/float32(len(was)))
	p.sends++
	id, at := p.sends, a.clockNow()
	p.sent, p.sending = nil, true
	ms := float32(0)
	for files := range slices.Chunk(was, each) {
		for _, f := range files {
			p.sent = append(p.sent, cloudSent{f, at.Add(millis(ms))})
		}
		a.after(ms+420, func() {
			if p.sends == id {
				p.sent = p.sent[len(files):]
				a.modelChanged()
			}
		})
		ms += step
	}
	a.after(ms-step+420+500, func() {
		if p.sends == id {
			p.sending = false
			a.modelChanged()
		}
	})
}

// cloudSettles has the panel show what is, without the rows that still leave.
func (a *App) cloudSettles() {
	p := &a.cloud
	p.sends++
	p.sent, p.sending = nil, false
}

// cloudPlugin is the cloud sync, nil while it is off.
func (a *App) cloudPlugin() *plugin.Installed {
	if p := a.findInstalledPlugin(cloudSyncPluginID); p != nil && p.Enabled {
		return p
	}
	return nil
}

// cloudSyncs reports whether the cloud sync takes the space id.
func (a *App) cloudSyncs(id string) bool {
	p := a.cloudPlugin()
	return p != nil && slices.Contains(stringSliceValue(a.pluginConfig(p)["spaces"]), id)
}

// cloudPlace tells where settings have the space id synced to: the server and
// the folder on it.
func cloudPlace(settings map[string]any, id string) string {
	c := cloudConnectionOf(settings).files()
	return textSum(fmt.Sprintf("%q", []string{c.provider, c.endpoint, c.root, c.bucket, c.user, pluginSpaceBindingsMap(settings)[id].RemoteFolder}))
}

// cloudSyncedToFile holds, beside what the sync keeps, the place each space was
// last synced to: what the sync keeps of a space is about that place. A space
// that is missing in it was synced before ArcMD wrote this file, to where it is
// synced now.
const cloudSyncedToFile = "synced_to.json"

func (a *App) cloudSyncedTo() map[string]string {
	p := &a.cloud
	if p.syncedTo == nil {
		if data, err := os.ReadFile(filepath.Join(a.cloudSyncStateDir(), cloudSyncedToFile)); err == nil {
			_ = json.Unmarshal(data, &p.syncedTo)
		}
		if p.syncedTo == nil {
			p.syncedTo = map[string]string{}
		}
	}
	return p.syncedTo
}

func (a *App) keepCloudSyncedTo(places map[string]string) {
	now := maps.Clone(a.cloudSyncedTo())
	maps.Copy(now, places)
	maps.DeleteFunc(now, func(id, _ string) bool { return a.state.Get(id) == nil })
	if maps.Equal(now, a.cloud.syncedTo) {
		return
	}
	a.cloud.syncedTo = now
	if data, err := json.Marshal(now); err == nil {
		_ = fsutil.WriteFileAtomic(filepath.Join(a.cloudSyncStateDir(), cloudSyncedToFile), data, 0o600)
	}
}

// cloudMayMove is told that the user changes settings, which were in force
// when the spaces that are missing in the file were synced.
func (a *App) cloudMayMove(settings map[string]any) {
	known, places := a.cloudSyncedTo(), map[string]string{}
	for _, sp := range a.state.Spaces {
		if _, ok := known[sp.ID]; !ok && !lastCloudSync(a.cloudSyncStateDir(), sp.ID).IsZero() {
			places[sp.ID] = cloudPlace(settings, sp.ID)
		}
	}
	a.keepCloudSyncedTo(places)
}

// cloudSyncBegins notes where a sync takes the spaces, for the user may change
// that before it is over. The result is to be called then with the spaces the
// plugin says it synced, and reports whether the plugin has been off since,
// which ended the sync. A plugin that says nothing, for it is an older one or
// was stopped, has written what it keeps of a space it synced.
func (a *App) cloudSyncBegins() (over func(synced []string) (gone bool)) {
	dir, settings, offs := a.cloudSyncStateDir(), a.pluginConfig(a.cloudPlugin()), a.cloud.offs
	was, to := map[string]time.Time{}, map[string]string{}
	for _, sp := range a.state.Spaces {
		was[sp.ID], to[sp.ID] = lastCloudSync(dir, sp.ID), cloudPlace(settings, sp.ID)
	}
	return func(synced []string) bool {
		maps.DeleteFunc(to, func(id, _ string) bool {
			at := lastCloudSync(dir, id)
			return at.IsZero() || at.Equal(was[id]) && !slices.Contains(synced, id)
		})
		a.keepCloudSyncedTo(to)
		return a.cloud.offs != offs
	}
}

// cloudElsewhere reports whether the space id was last synced to another place
// than it is synced to now.
func (a *App) cloudElsewhere(id string) bool {
	p := a.cloudPlugin()
	to, known := a.cloudSyncedTo()[id]
	return p != nil && known && to != cloudPlace(a.pluginConfig(p), id)
}

// cloudSyncedAt is when the space id was last synced to where it is synced now.
func (a *App) cloudSyncedAt(id string) time.Time {
	if a.cloudElsewhere(id) {
		return time.Time{}
	}
	return lastCloudSync(a.cloudSyncStateDir(), id)
}

// cloudSync syncs all spaces now.
func (a *App) cloudSync() {
	if p := a.cloudPlugin(); p != nil {
		a.runPluginCommand(p, "sync-now", nil, false)
	}
}

// cloudTells reports whether ArcMD tells how a sync ended, and leaves out what
// the plugin says: the panel shows it, or there is something to decide about.
// What the sync left out, only the plugin knows. A phone has neither the panel
// nor the pages on which one decides.
func (a *App) cloudTells(trigger, said string, quiet, failed bool) bool {
	a.invalidateConflictsCache()
	return !a.cfg.Phone && (trigger == "post-merge" || !failed && len(a.syncedConflicts()) > 0 ||
		a.sideShows() == sideCloud && (quiet || !strings.Contains(said, "跳过")))
}

// cloudSyncEnds is told that a sync of all spaces ended. reason is why it did
// not work, no news when the plugin has gone since: the panel then tells of
// another one. A sync the user did not ask for leaves it at the number on the
// toolbar's button.
func (a *App) cloudSyncEnds(reason, trigger string, quiet, gone bool) {
	p := &a.cloud
	works := reason == ""
	reason = cloudReason(reason)
	if gone || a.cloudPlugin() == nil {
		reason = ""
	}
	if !gone {
		p.failed, p.synced = reason, p.open
	}
	a.invalidateConflictsCache()
	a.refreshReviews(true)
	a.refreshCloud(cloudAll)
	a.modelChanged()
	if a.cfg.Phone {
		return
	}

	merged, waits, shows := trigger == "post-merge", a.syncedConflicts(), a.sideShows() == sideCloud
	see, look := i18n.T("查看"), func() {
		a.pluginsUI.settings.open = false
		a.openCloudPanel()
	}
	if shows {
		see, look = "", nil
	}
	switch {
	case !works:
		if merged && !shows {
			a.gitToast(i18n.T("合并结果已经保存，还没有上传"), reason, see, look)
		}
	case len(waits) > 0:
		if merged || !quiet {
			says := "同步完成，%d 篇文档需要你决定"
			if !a.cloudDocuments() {
				says = "同步完成，%d 个文件需要你决定"
			}
			a.gitToast(gitPlural(says, len(waits)), cloudNames(waits), see, look)
		}
	case merged:
		a.gitToast(i18n.T("合并完成，已经上传到云端"), "", "", nil)
	}
}

// cloudReason says in plain words why the cloud could not be reached: the
// plugin passes on what the network said, with the whole address in it. What a
// server answered, the plugin says well enough.
func cloudReason(said string) string {
	has := func(parts ...string) bool {
		return slices.ContainsFunc(parts, func(part string) bool { return strings.Contains(said, part) })
	}
	switch {
	case has("requires https"):
		return i18n.T("服务器地址没有加密。请换成 https 开头的地址，或者在云端同步设置里打开「允许非加密 HTTP」。")
	case has("x509: "):
		return i18n.T("云端的安全证书没有通过检查，所以没有连接。")
	case has("module closed with context deadline exceeded"): // runPluginCommand gives it no more time
		return i18n.T("同步用了 10 分钟还没有完成，已经停下来，请再同步一次。")
	case has("Client.Timeout", "deadline exceeded", "i/o timeout", "handshake timeout"):
		return i18n.T("云端没有回应，请检查网络，稍后再试一次。")
	case has("dial tcp", ": EOF", "connection reset", "forcibly closed", "server gave HTTP response"):
		return i18n.T("连接不上云端，请检查网络和服务器地址。")
	case has("module closed"): // the plugin got a new version meanwhile
		return i18n.T("同步到一半时插件停止了运行，请再试一次。")
	}
	return said
}

// cloudNames names the first files of waits.
func cloudNames(waits []persistedConflict) string {
	var names []string
	for _, cf := range waits {
		if len(names) == 3 {
			return strings.Join(names, i18n.T("、")) + "…"
		}
		names = append(names, gitFileName(cf.Path))
	}
	return strings.Join(names, i18n.T("、"))
}

// cloudDocuments reports whether what the user has to decide about are all
// documents.
func (a *App) cloudDocuments() bool {
	return !slices.ContainsFunc(a.cloudConflicts(), func(c conflict) bool { return !vault.IsDocument(c.rel) })
}

// cloudRuns reports whether a sync is under way.
func (a *App) cloudRuns() bool {
	st := a.pluginRunState(cloudSyncPluginID)
	return st.busy && st.busyCmd == "sync-now"
}

// cloudSyncing reports whether a sync is under way, or what it did still
// shows.
func (a *App) cloudSyncing() bool {
	p := &a.cloud
	return a.cloudRuns() || p.synced || p.reading != nil && p.reading.synced || p.sending
}

// cloudHere is what is known about the current space.
func (a *App) cloudHere() cloudSpace {
	if sp := a.state.ActiveSpace(); sp != nil {
		return a.cloud.spaces[sp.ID]
	}
	return cloudSpace{}
}

// cloudRows are the changed files of a space as its card lists them.
func (a *App) cloudRows(id string) []cloudFile {
	p := &a.cloud
	rows := p.spaces[id].files
	if sp := a.state.ActiveSpace(); sp != nil && sp.ID == id && len(p.sent) > 0 {
		rows = slices.Clone(rows)
		for _, f := range p.sent {
			if !slices.ContainsFunc(rows, func(row cloudFile) bool { return row.path == f.path }) {
				rows = append(rows, f.cloudFile)
			}
		}
		slices.SortFunc(rows, cloudFile.compare)
	}
	if waits := a.cloudConflicts(); len(waits) > 0 {
		rows = slices.DeleteFunc(slices.Clone(rows), func(f cloudFile) bool {
			return slices.ContainsFunc(waits, func(c conflict) bool { return c.space.ID == id && c.rel == f.path })
		})
	}
	return rows
}

// compare puts what was written last first, for the user is at it, and what
// is gone last.
func (f cloudFile) compare(other cloudFile) int {
	return cmp.Or(other.edited.Compare(f.edited), strings.Compare(f.path, other.path))
}

// cloudOthers are the other spaces with files that wait for the next sync.
func (a *App) cloudOthers() []string {
	var ids []string
	for _, sp := range a.state.Spaces {
		if sp != a.state.ActiveSpace() && !a.cloud.spaces[sp.ID].synced.IsZero() && len(a.cloudRows(sp.ID)) > 0 && a.cloudSyncs(sp.ID) {
			ids = append(ids, sp.ID)
		}
	}
	return ids
}

// cloudRoot is a space to be read in the background: a copy of it, and what
// only the window knows.
type cloudRoot struct {
	space.Space
	current   bool
	syncs     bool
	elsewhere bool   // what the sync did was with another place
	stateDir  string // where the sync keeps what it did
	versions  string // where the older versions of its documents are

	writes    *plugin.FolderSpaces
	unsaved   map[string][]byte // what the open documents would write
	disk      map[string][3]string
	conflicts []persistedConflict
}

// cloudRoots are the spaces to be read, the current one first.
func (a *App) cloudRoots(extent cloudExtent) []cloudRoot {
	var roots []cloudRoot
	for _, sp := range a.state.Spaces {
		switch {
		case sp == a.state.ActiveSpace():
			roots = slices.Insert(roots, 0, a.cloudRoot(sp))
		case extent == cloudAll:
			roots = append(roots, a.cloudRoot(sp))
		}
	}
	return roots
}

func (a *App) cloudRoot(sp *space.Space) cloudRoot {
	r := cloudRoot{
		Space: *sp, current: sp == a.state.ActiveSpace(), syncs: a.cloudSyncs(sp.ID), elsewhere: a.cloudElsewhere(sp.ID), stateDir: a.cloudSyncStateDir(), versions: a.historyRoot(sp),
		writes: a.cloud.writes, unsaved: map[string][]byte{}, disk: map[string][3]string{},
	}
	r.ExternalFiles = maps.Clone(sp.ExternalFiles)
	for _, d := range a.residentDocuments() {
		if d.space != sp {
			continue
		}
		if text := a.unsavedFile(sp, d.rel); text != nil {
			r.unsaved[d.rel] = text
		}
		if d.conflict && d.supportsThreeWayMerge() {
			r.disk[d.rel] = [3]string{d.diskText, d.text(), d.diskNow}
		}
	}
	for _, cf := range a.loadPersistedConflicts() {
		if cf.SpaceID == sp.ID {
			r.conflicts = append(r.conflicts, cf)
		}
	}
	return r
}

// read finds out what changed in the space. A stopped ctx ends it early.
func (r *cloudRoot) read(ctx context.Context) cloudSpace {
	out := cloudSpace{places: map[conflictID]int{}}
	files, err := r.files()
	if err != nil {
		switch {
		case errors.Is(err, errOtherFolder{}):
			out.failed = err.Error()
		case errors.Is(err, fs.ErrNotExist):
			out.failed = i18n.T("找不到这个空间的文件夹，它可能被移走了。")
		case errors.Is(err, fs.ErrPermission):
			out.failed = i18n.T("没有权限读取这个空间的文件夹。")
		default:
			out.failed = saveProblem(err)
		}
		return out
	}
	waits := map[string]bool{} // the user has to decide about them
	for rel, texts := range r.disk {
		waits[rel] = true
		out.places[conflictID{mergeDisk, place{r.ID, rel}}] = placesIn(rel, texts, 1)
	}
	decide := func(cf persistedConflict) {
		known := cf.names()
		for _, name := range []string{cf.Path, cf.ConflictCopyPath, known[0], known[1]} {
			waits[name] = true
		}
		id := conflictID{mergeCloud, place{r.ID, cf.Path}}
		if _, counted := out.places[id]; !counted && !cf.whole() {
			out.places[id] = placesIn(cf.Path, r.texts(cf))
		}
	}
	for _, cf := range r.conflicts {
		decide(cf)
	}
	listed := map[string]bool{}
	for _, f := range files {
		listed[f.Path] = true
	}
	for _, f := range files {
		if rel, ok := copiedFrom(&r.Space, f.Path); ok && listed[rel] && !waits[f.Path] {
			cf := persistedConflict{SpaceID: r.ID, SpaceName: r.Name, Path: rel, ConflictCopyPath: f.Path}
			out.copies = append(out.copies, cf)
			decide(cf)
		}
	}
	files = slices.DeleteFunc(files, func(f plugin.SpaceFileEntry) bool { return waits[f.Path] })

	add := func(f cloudFile) { out.files = append(out.files, f) }
	last, synced := r.baseline()
	if synced {
		out.synced = lastCloudSync(r.stateDir, r.ID)
	}
	out.read = synced || r.current
	switch {
	case synced:
		for _, f := range files {
			if ctx.Err() != nil {
				return out
			}
			if change, ok := r.sinceSync(f, last); ok {
				add(change)
			}
		}
		for rel := range last.Files {
			if !listed[rel] && !waits[rel] {
				add(cloudFile{path: rel, status: merge.StatusDeleted})
			}
		}
	case r.current:
		for _, f := range files {
			if ctx.Err() != nil {
				return out
			}
			if change, ok := r.sinceVersion(f); ok {
				add(change)
			}
		}
	}
	if r.writes != nil {
		// What a sync under way got from the cloud did not change here.
		wrote := map[plugin.SpaceFileKey]bool{}
		for _, f := range r.writes.Touched() {
			wrote[f] = true
		}
		out.files = slices.DeleteFunc(out.files, func(f cloudFile) bool { return wrote[plugin.SpaceFileKey{SpaceID: r.ID, Path: f.path}] })
	}
	slices.SortFunc(out.files, cloudFile.compare)
	return out
}

// baseline is how the files of the space were when it was last synced. ok is
// false when it never was, or not to where it is synced now.
func (r *cloudRoot) baseline() (last persistedBaseline, ok bool) {
	if !r.syncs || r.elsewhere || folderReplaced(r.stateDir, r.ID, r.Root) {
		return persistedBaseline{}, false
	}
	return readCloudBaseline(r.stateDir, r.ID)
}

// lastCloudSync is when the space id was last synced.
func lastCloudSync(stateDir, id string) time.Time {
	if stateDir == "" {
		return time.Time{}
	}
	info, err := os.Stat(cloudBaselineFile(stateDir, id))
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// files lists the files of the space the sync takes.
func (r *cloudRoot) files() ([]plugin.SpaceFileEntry, error) {
	if r.IsExternal() {
		var files []plugin.SpaceFileEntry
		for rel := range r.ExternalFiles {
			if full, err := resolveFile(&r.Space, rel); err == nil {
				if info, err := os.Stat(full); err == nil {
					files = append(files, plugin.SpaceFileEntry{Path: rel, Size: info.Size(), ModTimeUnixNano: info.ModTime().UnixNano()})
				}
			}
		}
		return files, nil
	}
	if r.Root == "" {
		return nil, nil
	}
	folder := plugin.NewFolderSpaces([]plugin.SpaceSnapshot{{ID: r.ID, Root: r.Root, AttachmentsDir: r.AttachmentsDir, AssetsDirName: r.AssetsDirName, LastSynced: func() (map[string]bool, error) {
		if !r.syncs || r.elsewhere {
			return nil, nil
		}
		return filesLastSynced(r.stateDir, r.ID, r.Root)
	}}}, nil, nil)
	return folder.ListFiles(r.ID)
}

// text is the file rel with what its open document has not written yet.
func (r *cloudRoot) text(rel string) ([]byte, bool) {
	if text, ok := r.unsaved[rel]; ok {
		return text, true
	}
	full, err := resolveFile(&r.Space, rel)
	if err != nil {
		return nil, false
	}
	data, err := os.ReadFile(full)
	return data, err == nil
}

// texts are the three versions of a document two devices changed.
func (r *cloudRoot) texts(cf persistedConflict) [3]string {
	mine, _ := r.text(cf.Path)
	out := [3]string{cf.BaseText, string(mine), cf.RemoteText}
	if cf.ConflictCopyPath != "" {
		if theirs, ok := r.text(cf.ConflictCopyPath); ok {
			out[2] = string(theirs)
		}
		if text, ok := readCloudBaseSnapshot(r.stateDir, r.ID, beforeCopy(cf.ConflictCopyPath)); ok {
			out[0] = text
		}
	}
	return out
}

// sinceSync is what is different about f from when it was last synced.
func (r *cloudRoot) sinceSync(f plugin.SpaceFileEntry, last persistedBaseline) (cloudFile, bool) {
	out := cloudFile{path: f.Path, status: merge.StatusModified, edited: time.Unix(0, f.ModTimeUnixNano)}
	was, ok := last.Files[f.Path]
	if !ok {
		out.status = merge.StatusAdded
		return out, true
	}
	_, typing := r.unsaved[f.Path]
	if !typing && was.LocalSize == f.Size && was.LocalModNano == f.ModTimeUnixNano {
		return cloudFile{}, false
	}
	now, ok := r.text(f.Path)
	if !ok {
		return cloudFile{}, false
	}
	if textSum(string(now)) == was.LocalSHA256 {
		return cloudFile{}, false
	}
	if old, ok := lastSynced(r.stateDir, r.ID, f.Path, was); ok {
		out.added, out.removed, out.counted = changedLines([]byte(old), now)
	}
	return out, true
}

// sinceVersion is what is different about the document f from an older version.
func (r *cloudRoot) sinceVersion(f plugin.SpaceFileEntry) (cloudFile, bool) {
	if !isDiffableDocPath(f.Path) {
		return cloudFile{}, false
	}
	old, ok := openedVersion(r.versions, f.Path)
	if !ok {
		return cloudFile{}, false
	}
	now, ok := r.text(f.Path)
	if !ok || string(now) == old {
		return cloudFile{}, false
	}
	out := cloudFile{path: f.Path, status: merge.StatusModified, edited: time.Unix(0, f.ModTimeUnixNano)}
	out.added, out.removed, out.counted = changedLines([]byte(old), now)
	return out, true
}

// openedVersion is the document rel as it was before it was last worked on, or
// as the user named it since.
func openedVersion(root, rel string) (string, bool) {
	versions, err := history.List(root, rel)
	if err != nil || len(versions) == 0 {
		return "", false
	}
	at := max(0, slices.IndexFunc(versions, func(v history.Version) bool { return v.Kept }))
	text, err := history.Read(root, rel, versions[at])
	return text, err == nil
}

// lineChanges keeps how many lines changed between two texts, by the texts:
// they are compared again after every save.
var lineChanges sync.Map

// changedLines counts the lines that are new and those that are gone. What is
// no text has none.
func changedLines(old, now []byte) (added, removed int, ok bool) {
	if !isReviewedText(old) || !isReviewedText(now) {
		return 0, 0, false
	}
	key := [2][sha256.Size]byte{sha256.Sum256(old), sha256.Sum256(now)}
	if n, ok := lineChanges.Load(key); ok {
		n := n.([2]int)
		return n[0], n[1], true
	}
	d := merge.UnifiedDiff(string(old), string(now), 0)
	lineChanges.Store(key, [2]int{d.Added, d.Removed})
	return d.Added, d.Removed, true
}

// cloudConflicts lists what the user has to decide about in all spaces, the
// current one first: files that changed on disk while they were written here,
// and what the sync left.
func (a *App) cloudConflicts() []conflict {
	var out []conflict
	seen := map[place]bool{}
	add := func(c conflict) {
		if at := (place{c.space.ID, c.rel}); !seen[at] {
			seen[at] = true
			out = append(out, c)
		}
	}
	for _, d := range a.residentDocuments() {
		if d.conflict {
			add(conflict{source: mergeDisk, space: d.space, rel: d.rel, whole: !d.supportsThreeWayMerge()})
		}
	}
	for _, cf := range a.syncedConflicts() {
		add(conflict{source: mergeCloud, space: a.state.Get(cf.SpaceID), rel: cf.Path, whole: a.cloudTakenWhole(cf), cloud: cf})
	}
	slices.SortFunc(out, func(x, y conflict) int { return a.compareConflicts(x.id(), y.id()) })
	return out
}

// cloudTakenWhole reports whether the user takes one side of cf whole: its file
// is no text, or as far as it was read its sides cannot be put together.
func (a *App) cloudTakenWhole(cf persistedConflict) bool {
	n, counted := a.cloud.spaces[cf.SpaceID].places[conflictID{mergeCloud, place{cf.SpaceID, cf.Path}}]
	return cf.whole() || counted && n < 0
}

func (a *App) compareConflicts(x, y conflictID) int {
	at := func(id conflictID) int {
		if sp := a.state.ActiveSpace(); sp != nil && sp.ID == id.space {
			return -1
		}
		return slices.IndexFunc(a.state.Spaces, func(sp *space.Space) bool { return sp.ID == id.space })
	}
	return cmp.Or(at(x)-at(y), strings.Compare(x.rel, y.rel))
}

// cloudCardIDs are the files with a card: the user has to decide about them,
// or did so a moment ago.
func (a *App) cloudCardIDs() []conflictID {
	var ids []conflictID
	for _, c := range a.cloudConflicts() {
		ids = append(ids, c.id())
	}
	for _, id := range a.cloud.merged {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	slices.SortStableFunc(ids, a.compareConflicts)
	return ids
}

var changedElsewhere = conflictSays{"文件在别处改过 · %d 处冲突", "文件在别处改过 · 都决定好了", "文件在别处改过 · 还剩 %d 处", "文件在别处改过"}

// cloudConflictCards is what the cards of the files tell.
func (a *App) cloudConflictCards() map[conflictID]sideConflict {
	cards := map[conflictID]sideConflict{}
	for _, id := range a.cloud.merged {
		cards[id] = sideConflict{done: true, says: i18n.T("已合并")}
	}
	for _, c := range a.cloudConflicts() {
		id := c.id()
		n, counted := a.cloud.spaces[id.space].places[id]
		if !counted {
			n = -1
		}
		switch {
		case c.whole && c.source == mergeCloud:
			cards[id] = sideConflict{says: i18n.T(bothReplaced(c.rel))}
		case c.whole:
			cards[id] = sideConflict{says: i18n.T(changedElsewhere[3])}
		case c.source == mergeDisk:
			cards[id] = a.placesLeft(c, n, changedElsewhere)
		default:
			cards[id] = a.placesLeft(c, n, bothChanged)
		}
	}
	return cards
}

// cloudResolve has the user decide about a file.
func (a *App) cloudResolve(id conflictID) {
	for _, c := range a.cloudConflicts() {
		if c.id() != id {
			continue
		}
		if c.whole && c.source == mergeDisk {
			a.openAnywhere(id.space, id.rel) // the strip over it has both buttons
			return
		}
		a.openConflict(c)
		return
	}
}

// cloudMerged has the card of a file say for a moment that it is merged.
func (a *App) cloudMerged(id conflictID) {
	p := &a.cloud
	if !p.open || slices.Contains(p.merged, id) {
		return
	}
	p.merged = append(p.merged, id)
	a.after(420, func() {
		p.merged = slices.DeleteFunc(p.merged, func(other conflictID) bool { return other == id })
		a.modelChanged()
	})
}

// cloudUploadsAfter reports whether what the user decides is uploaded at
// once, with n changes waiting too.
func (a *App) cloudUploadsAfter(n int) bool {
	waits, begun := a.syncedConflicts(), false
	for _, cf := range waits {
		if !cf.remoteKnown() || !a.cloudSyncs(cf.SpaceID) || a.cloudTakenWhole(cf) {
			return false // only the next sync takes it, or none
		}
		m := a.mergeAt(conflict{source: mergeCloud, space: a.state.Get(cf.SpaceID), rel: cf.Path, cloud: cf})
		begun = begun || m != nil && m.open && !m.ended
	}
	return len(waits) > 0 && (n == 0 || begun)
}

// openSpaceFile opens a file of the space id: a document here, and anything
// else in the app that the system has for it.
func (a *App) openSpaceFile(id, rel string) {
	sp := a.state.Get(id)
	if sp == nil {
		return
	}
	if vault.IsDocument(rel) {
		a.openAnywhere(id, rel)
	} else if full, err := resolveFile(sp, rel); err == nil {
		a.openWithDefaultApp(full)
	}
}

// syncedConflicts lists what the sync left to decide, and the conflict copies
// that were found beside their files, one after another when a file has more.
// They are in the order the panel lists them.
func (a *App) syncedConflicts() []persistedConflict {
	p := &a.cloud
	if !p.checked {
		p.checked = true
		for _, sp := range a.state.Spaces {
			if known, ok := p.spaces[sp.ID]; ok && len(known.copies) > 0 {
				was := known.copies
				known.copies = nil
				for _, cf := range was {
					if rel, ok := copiedFrom(sp, cf.ConflictCopyPath); ok {
						cf.Path = rel
						known.copies = append(known.copies, cf.on(sp))
					}
				}
				p.spaces[sp.ID] = known
			}
		}
	}
	out := slices.Clone(a.loadPersistedConflicts())
	for _, sp := range a.state.Spaces {
		for _, cf := range p.spaces[sp.ID].copies {
			if !slices.ContainsFunc(out, func(it persistedConflict) bool { return it.SpaceID == sp.ID && it.Path == cf.Path }) {
				out = append(out, cf)
			}
		}
	}
	at := func(cf persistedConflict) conflictID { return conflictID{mergeCloud, place{cf.SpaceID, cf.Path}} }
	slices.SortStableFunc(out, func(x, y persistedConflict) int { return a.compareConflicts(at(x), at(y)) })
	return out
}

// cloudCopied notes the conflict copies among files, such as those a sync
// wrote. It makes one of a file whose sides it does not put together, or gets
// the one that another device made.
func (a *App) cloudCopied(files []plugin.SpaceFileKey) {
	p := &a.cloud
	for _, f := range files {
		sp := a.state.Get(f.SpaceID)
		if sp == nil {
			continue
		}
		rel, ok := copiedFrom(sp, f.Path)
		if !ok {
			continue
		}
		known := p.spaces[sp.ID]
		if slices.ContainsFunc(known.copies, func(cf persistedConflict) bool { return cf.ConflictCopyPath == f.Path }) {
			continue
		}
		known.copies = append(slices.Clone(known.copies), persistedConflict{SpaceID: sp.ID, SpaceName: sp.Name, Path: rel, ConflictCopyPath: f.Path})
		known.synced = a.cloudSyncedAt(sp.ID)
		if p.spaces == nil {
			p.spaces = map[string]cloudSpace{}
		}
		p.spaces[sp.ID] = known
	}
}

// copiedFrom returns the file of sp that the file rel is a conflict copy of,
// while both are there. Its case may have changed since: it is returned as the
// disk spells it. The external space is in no sync, which makes the copies.
func copiedFrom(sp *space.Space, rel string) (string, bool) {
	from, ok := parseConflictCopyPath(rel)
	if !ok || sp.IsExternal() {
		return "", false
	}
	for _, rel := range []string{rel, from} {
		full, err := vault.Resolve(sp.Root, rel)
		if err != nil {
			return "", false
		}
		if info, err := os.Stat(full); err != nil || !info.Mode().IsRegular() {
			return "", false
		}
	}
	return vault.Spelling(sp.Root, from), true
}
