package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/merge"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/Ciao1019/ArcMD/internal/trashbin"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

// A file that two sides both changed is settled on the page of its document:
// the text both agree on, and a card for each side wherever they do not. What
// the user decided stays while the document itself shows again, or another.

// mergeSource is where the other side of a conflict comes from.
type mergeSource uint8

const (
	mergeGit   mergeSource = iota // the commits of the remote
	mergeCloud                    // what another device synced
	mergeDisk                     // the file, which another app wrote
)

// mergeWords are what the page says about a side.
type mergeWords struct {
	icon         *ui.SVG
	name         string
	take         string // its text, on a button
	rest, taken  string // its text taken wherever nothing was decided, and in one place
	gone, cut    string // it has nothing in a place any more, and that was taken
	none         string // it has nothing there, and maybe never had
	goneFile     string
	from         string // its change was taken without asking
	emptied      string // and that took something out
	auto, autoAt string // the same in more words, autoAt with the time
	undone       string // and taken back
}

var (
	mergeLocalWords = mergeWords{
		icon: iconLaptop, name: "本机", take: "采用本机",
		rest: "剩下的都采用本机的写法", taken: "已采用本机的写法",
		gone: "本机已经没有这一段", none: "本机没有这一段", cut: "已按本机删掉这段", goneFile: "本机已经删除这个文件",
		from: "来自本机，已自动合并", emptied: "本机删掉了这里的内容，已自动合并", auto: "本机的改动，已自动合并", autoAt: "本机%s的改动，已自动合并", undone: "已撤销本机的改动",
	}
	mergeSides = map[mergeSource][2]mergeWords{
		mergeGit: {mergeLocalWords, {
			icon: iconCloud, name: "远端", take: "采用远端",
			rest: "剩下的都采用远端的写法", taken: "已采用远端的写法",
			gone: "远端已经没有这一段", none: "远端没有这一段", cut: "已按远端删掉这段", goneFile: "远端已经删除这个文件",
			from: "来自远端，已自动合并", emptied: "远端删掉了这里的内容，已自动合并", auto: "远端的改动，已自动合并", autoAt: "远端%s的改动，已自动合并", undone: "已撤销远端的改动",
		}},
		mergeCloud: {mergeLocalWords, {
			icon: iconCloud, name: "云端", take: "采用云端",
			rest: "剩下的都采用云端的写法", taken: "已采用云端的写法",
			gone: "云端已经没有这一段", none: "云端没有这一段", cut: "已按云端删掉这段", goneFile: "云端已经删除这个文件",
			from: "来自云端，已自动合并", emptied: "云端删掉了这里的内容，已自动合并", auto: "云端的改动，已自动合并", autoAt: "云端%s的改动，已自动合并", undone: "已撤销云端的改动",
		}},
		mergeDisk: {{
			icon: iconPencil, name: "这里的修改", take: "采用这里的修改",
			rest: "剩下的都采用这里的修改", taken: "已采用这里的修改",
			gone: "这里已经删掉这一段", none: "这里没有这一段", cut: "已按这里的修改删掉这段",
			from: "来自这里的修改，已自动合并", emptied: "这里的修改删掉了这段内容，已自动合并", auto: "这里的改动，已自动合并", undone: "已撤销这里的改动",
		}, {
			icon: iconFile, name: "磁盘上的文件", take: "采用磁盘上的文件",
			rest: "剩下的都采用磁盘上的文件", taken: "已采用磁盘上的文件",
			gone: "磁盘上的文件已经没有这一段", none: "磁盘上的文件没有这一段", cut: "已按磁盘上的文件删掉这段",
			from: "来自磁盘上的文件，已自动合并", emptied: "磁盘上的文件删掉了这段内容，已自动合并", auto: "磁盘上的改动，已自动合并", autoAt: "磁盘上%s的改动，已自动合并", undone: "已撤销磁盘上的改动",
		}},
	}
)

// oldLabel names the text both sides started from.
func (src mergeSource) oldLabel() string {
	switch src {
	case mergeCloud:
		return i18n.T("上次同步时")
	case mergeDisk:
		return i18n.T("上次保存时")
	}
	return i18n.T("改动之前")
}

// conflict is a file two sides changed.
type conflict struct {
	source mergeSource
	space  *space.Space
	rel    string // what is decided goes there
	copy   bool   // it was found for the copy of the other side
	whole  bool   // its sides cannot be put together: one of them is taken
	cloud  persistedConflict
}

// conflictOf finds what two sides changed about the document d.
func (a *App) conflictOf(d *document) (conflict, bool) {
	if d == nil || d.space == nil {
		return conflict{}, false
	}
	if d.conflict {
		return conflict{source: mergeDisk, space: d.space, rel: d.rel}, true
	}
	if d.space.IsExternal() {
		return conflict{}, false
	}
	if d.space == a.gitSpace() {
		if c, ok := a.gitConflictAt(d.rel); ok {
			return c, true
		}
	}
	if cf, ok := a.cloudConflictOf(d); ok {
		return conflict{source: mergeCloud, space: d.space, rel: cf.Path, copy: cf.ConflictCopyPath != "" && cf.ConflictCopyPath == d.rel, whole: a.cloudTakenWhole(cf), cloud: cf}, true
	}
	return conflict{}, false
}

// gitConflictAt is the conflict of a pull about the file rel.
func (a *App) gitConflictAt(rel string) (conflict, bool) {
	pm, sp := a.gitPanel.snap.PendingMerge, a.gitSpace()
	if pm == nil || sp == nil {
		return conflict{}, false
	}
	for _, cf := range pm.Conflicts {
		if cf.Path == rel {
			return conflict{source: mergeGit, space: sp, rel: rel, whole: a.gitTakenWhole(cf)}, true
		}
	}
	return conflict{}, false
}

// takenWhole reports whether the sides of a file cannot be put together: its
// text would not be the drawing or the picture of either of them.
func takenWhole(cf spacegit.MergeConflict) bool {
	return cf.Binary || !cf.LocalExists || !cf.RemoteExists || vault.IsWhiteboard(cf.Path) || vault.IsPDF(cf.Path)
}

// gitTakenWhole is takenWhole for a conflict that waits. Its file may have
// gone since the pull.
func (a *App) gitTakenWhole(cf spacegit.MergeConflict) bool {
	return takenWhole(cf) || a.gitPanel.pending != nil && a.gitPanel.pending.Gone[cf.Path]
}

// cloudConflictOf is what the cloud sync left to decide about d: it changed on
// two devices, or it is the copy of a document that did.
func (a *App) cloudConflictOf(d *document) (persistedConflict, bool) {
	for _, it := range a.syncedConflicts() {
		if it.SpaceID == d.space.ID && (it.Path == d.rel || it.ConflictCopyPath != "" && it.ConflictCopyPath == d.rel) {
			return it, true
		}
	}
	rel, ok := copiedFrom(d.space, d.rel)
	if !ok {
		return persistedConflict{}, false
	}
	return persistedConflict{SpaceID: d.space.ID, SpaceName: d.space.Name, Path: rel, ConflictCopyPath: d.rel}, true
}

// mergesText reports whether two versions of the file rel are put together as
// a document, and not line by line.
func mergesText(rel string) bool { return vault.IsMarkdown(rel) || isArcmdFile(rel) }

// docMerge settles a conflict. While it is open it takes the place of the
// document's page, whose own editor keeps its text, its caret and its scroll.
type docMerge struct {
	a      *App
	source mergeSource
	space  *space.Space
	rel    string
	cloud  persistedConflict
	doc    place // the document, which may have been moved since
	onto   place // the document whose page it takes, none for the space's home
	open   bool
	came   bool // another page showed before
	begun  bool // both sides show, and not only the text as it was
	saving bool // what was decided is saved, and Git takes it now
	ended  bool // it is saved, and what tells of the merge goes away

	*mergeText // nil while one side is taken whole
	from       [3]string
	whole      *mergeWhole
	changed    [2]mergeBy

	files    *document      // loads the pictures
	ed       *editor.Editor // shows page
	page     mergePage
	passages map[string]*passage
	wrote    map[*mergePlace]int // how often the user's own text was used
	writing  *mergePlace
	at       *mergePlace // where ↑ and ↓ went last
	took     map[*mergePlace]time.Time
	spots    map[*mergePlace]*mergeSpot
	held     int    // how many places the strip counts while they are decided at once
	rest     int    // grows as that begins or ends
	failed   string // why it could not be saved
	reads    int    // how often the versions were put together
	lost     int    // which time something that was decided did not fit any more
	pictures int    // grows as one of them comes in
	gen      int    // grows as the page changes
}

// mergeAt is the merge that settles c, open or not. A file can have a conflict
// of its own and one with every copy of it, and the next one while the last
// folds away.
func (a *App) mergeAt(c conflict) *docMerge {
	for _, m := range a.merges {
		if !m.ended && m.source == c.source && m.space == c.space && m.rel == c.rel && m.cloud.ConflictCopyPath == c.cloud.ConflictCopyPath {
			return m
		}
	}
	return nil
}

// openMerge is the merge that shows in the place of the page of d, or without
// a document of the space's home.
func (a *App) openMerge(d *document) *docMerge {
	onto := placeOfDoc(d)
	for _, m := range a.merges {
		switch {
		case !m.open || m.onto != onto || m.source == mergeGit && m.space != a.gitSpace():
		case d == nil:
			if m.space == a.state.ActiveSpace() {
				return m
			}
		case !m.own() || !d.missing && (m.ended || d.conflict == (m.source == mergeDisk)):
			return m // else the strip says what happened to the file of d
		}
	}
	return nil
}

// placeOfDoc is where d is, or for the home of a space nowhere.
func placeOfDoc(d *document) place {
	if d == nil {
		return place{}
	}
	return place{d.space.ID, d.rel}
}

// known reports whether the app knows what is left to decide about the file.
// What a pull left is known once the current space was read.
func (m *docMerge) known() bool {
	return m.source != mergeGit || m.space == m.a.gitSpace() && m.a.gitPanel.snap.IsRepo
}

// dropMerges forgets the merges that have nothing left to decide.
func (a *App) dropMerges() {
	a.merges = slices.DeleteFunc(a.merges, func(m *docMerge) bool {
		switch {
		case a.state.Get(m.space.ID) != m.space:
			m.gone(false)
			return true
		case !m.known():
			return false // it goes on when its space shows again
		case m.stays():
			return a.mergeNote == nil || a.conflictsLeft(m.source) == 0
		case m.ended || m.waits():
			return false
		}
		m.gone(false)
		return true
	})
}

// gone tells what became of the text the user wrote for a conflict that is
// over without it, or with say that it is over.
func (m *docMerge) gone(say bool) {
	title := i18n.T("「%s」的冲突已经不在了")
	if m.hasOwn() {
		m.keepOwn(title)
	} else if say {
		m.a.gitToast(fmt.Sprintf(title, vault.Title(m.rel)), "", "", nil)
	}
}

// hasOwn reports whether the user wrote a part of m's file.
func (m *docMerge) hasOwn() bool {
	return m.mergeText != nil && slices.ContainsFunc(m.places, (*mergePlace).wantsOwn)
}

// document is where the document of m is by now.
func (m *docMerge) document() (*space.Space, string) {
	return cmp.Or(m.a.state.Get(m.doc.space), m.space), m.doc.rel
}

// followMerges has the merges go with what moved from one name to another. A
// pull and the cloud still know a document by its old name, so that something
// else is left to decide about it, or nothing: unless the disk ignores case,
// and only that changed.
func (a *App) followMerges(fromID, from, toID, to string) {
	sp := a.state.Get(toID)
	if sp == nil || fromID == toID && from == to {
		return
	}
	a.gitNameConflicts(sp)
	if len(a.merges) == 0 {
		return
	}
	goes := func(p *place) bool {
		if p.space != fromID || !within(p.rel, from) {
			return false
		}
		*p = place{toID, to + p.rel[len(from):]}
		return true
	}
	for _, m := range a.merges {
		own := m.own()
		goes(&m.onto)
		if m.source == mergeCloud {
			m.cloud = m.cloud.on(m.space)
		}
		switch {
		case !goes(&m.doc):
		case m.source == mergeDisk, m.space == sp && vault.Spelling(sp.Root, m.rel) == m.doc.rel:
			m.space, m.rel = sp, m.doc.rel
			if m.files != nil {
				m.files.space, m.files.rel = m.space, m.rel
			}
		case own:
			m.open = false
		}
	}
	a.invalidateConflictsCache()
	a.dropMerges()
}

// recordOwn puts the file as the user wanted it into its versions, and gives
// the text that went there. Nothing is decided by that, for the merge may go
// on.
func (m *docMerge) recordOwn() (string, error) {
	var undo []func()
	for _, p := range m.places {
		if p.choice == chooseNone && p.writes() {
			own := p.own
			undo = append(undo, func() { p.choice, p.own = chooseNone, own })
			m.write(p, p.draft.Committed())
		}
	}
	own := m.text()
	for _, fn := range undo {
		fn()
	}
	sp, rel := m.document()
	text, err := m.asFile(sp, rel, own)
	if err != nil {
		text = own // a database that is no longer one, as the user is not done
	}
	return text, history.Retain(m.a.historyRoot(sp), rel, text, time.Now())
}

// recordMerges keeps what the user decided about conflicts that are not settled
// yet, as ArcMD closes. What they wrote is in the versions of the file as well,
// should the conflict be settled in another way.
func (a *App) recordMerges() {
	for _, m := range a.merges {
		if !m.ended && m.hasOwn() {
			_, _ = m.recordOwn() // nothing can be told any more
		}
	}
	_ = a.keepMerges()
}

// keepOwn keeps the file as the user wanted it, for they wrote a part of it
// that is not used. title says why, with a %s for the name.
func (m *docMerge) keepOwn(title string) {
	a := m.a
	text, err := m.recordOwn()
	if err != nil {
		a.notify("你写的内容没有存进版本历史。%v", saveProblem(err))
		return
	}
	sp, rel := m.document()
	a.tellKept(sp, rel, fmt.Sprintf(title, vault.Title(m.rel)), i18n.T("你写的内容已经存进版本历史"), text)
}

// tellKept says that the versions of the file rel have text, which is not in
// it, and offers to show that version.
func (a *App) tellKept(sp *space.Space, rel, title, kept, text string) {
	show := func() { a.openAnywhere(sp.ID, rel, func(d *document) { a.showVersion(d, text) }) }
	d := a.residentDocument(sp.ID, rel)
	if a.cfg.Phone || a.state.Get(sp.ID) != sp || !vault.IsDocument(rel) || !inSpace(sp, rel) || d != nil && d.loadErr != nil {
		show = nil
	}
	a.toastKept(sp, rel, title, kept, show)
}

func (a *App) toastKept(sp *space.Space, rel, title, kept string, show func()) {
	action := ""
	if show != nil {
		action = i18n.T("查看")
	}
	a.undos = append(a.undos, ui.Toast{
		ID: "kept:" + sp.ID + ":" + rel, Title: title, Description: kept,
		Timeout: undoTimeout, Action: action, OnAction: show,
	})
	a.modelChanged()
}

// stays reports whether m, which is over, keeps the page until the user goes
// on. A picture has no page of its own that could tell what was taken.
func (m *docMerge) stays() bool { return m.ended && m.whole != nil && !m.own() }

// closeVisitors ends what shows of other files in the place of the page of d,
// which the user opened, and of the home.
func (a *App) closeVisitors(d *document) {
	for _, m := range a.merges {
		if !m.own() && (m.onto == placeOfDoc(d) || m.onto == place{}) {
			m.open = false
		}
	}
}

// host is the document whose page m takes.
func (m *docMerge) host() *document {
	if m.onto == (place{}) {
		return nil
	}
	return m.a.residentDocument(m.onto.space, m.onto.rel)
}

// covered is the editor of the page that m takes the place of, if any.
func (m *docMerge) covered() *editor.Editor {
	if d := m.host(); d != nil {
		return d.ed
	}
	return nil
}

// waits reports whether there still is something to decide.
func (m *docMerge) waits() bool {
	a := m.a
	switch m.source {
	case mergeGit:
		_, ok := a.gitConflictAt(m.rel)
		return ok && m.space == a.gitSpace()
	case mergeDisk:
		// It is another one when both sides began with another text.
		d := a.residentDocument(m.space.ID, m.rel)
		return d != nil && d.conflict && (m.mergeText == nil || m.mergeText.texts[0] == mergeSourceText(m.rel, d.diskText))
	}
	if copy := m.cloud.ConflictCopyPath; copy != "" {
		return inSpace(m.space, copy) && inSpace(m.space, m.rel)
	}
	return slices.ContainsFunc(a.loadPersistedConflicts(), m.about)
}

// about reports whether it is the conflict of m, by now maybe with another
// version of the cloud's.
func (m *docMerge) about(it persistedConflict) bool {
	return it.SpaceID == m.space.ID && it.Path == m.rel && it.ConflictCopyPath == m.cloud.ConflictCopyPath
}

// inSpace reports whether the folder of sp has the file rel, as far as that is
// known. Many disks also find one there whose name differs in case, which is
// open under the name it has.
func inSpace(sp *space.Space, rel string) bool {
	full, err := resolveFile(sp, rel)
	if err != nil {
		return false
	}
	_, err = os.Stat(full)
	return !os.IsNotExist(err) && (sp.IsExternal() || vault.Spelling(sp.Root, rel) == rel)
}

// settleOn has the user settle the conflict the strip over d offers to.
func (a *App) settleOn(d *document) {
	switch c, ok := a.conflictOf(d); {
	case !ok || c.source == mergeDisk && !d.supportsThreeWayMerge():
	case c.copy:
		a.openConflict(c)
	default:
		a.settle(c, d, false)
	}
}

// openConflict opens the file of c and has the user settle it.
func (a *App) openConflict(c conflict) {
	if c.source != mergeDisk { // its name may have changed in case since
		c.rel, c.cloud = vault.Spelling(c.space.Root, c.rel), c.cloud.on(c.space)
	}
	switch {
	case inSpace(c.space, c.rel):
		if vault.IsDocument(c.rel) {
			was := a.doc
			a.openAnywhere(c.space.ID, c.rel, func(d *document) { a.settle(c, d, d != was) })
			return
		}
	case c.source == mergeGit:
		c.whole = true
	}
	if a.pageInFront() == nil && c.space != a.state.ActiveSpace() {
		// It takes the place of a page, and there is none but the home of
		// its own space.
		if a.switchSpace(c.space.ID); c.space != a.state.ActiveSpace() {
			return
		}
	}
	a.closeWhatsNew()
	a.settle(c, a.doc, true)
}

// settle has the user settle c in the place of the page of d. came tells that
// another page showed there.
func (a *App) settle(c conflict, d *document, came bool) {
	a.mergeNote = nil
	a.reviewAsked++ // what is still being read does not come over it
	if c.source == mergeGit && !a.gitKnowsMerge() {
		a.refreshGitPanel() // the page says who changed the sides, and when
	}
	a.dropMerges()
	own := d != nil && d.space == c.space && d.rel == c.rel
	if own && c.source != mergeDisk && a.conflictLocked(c) {
		if _, known := a.conflictOf(d); !known { // or the strip says so
			a.notify("两边都改过，但这篇文档已锁定，解锁后才能合并")
		}
		a.modelChanged()
		return
	}
	m := a.mergeAt(c)
	if m == nil {
		m = &docMerge{a: a, source: c.source, space: c.space, rel: c.rel, doc: place{c.space.ID, c.rel}}
		a.merges = append(a.merges, m)
	}
	m.cloud, m.failed, m.onto, m.came = c.cloud, "", placeOfDoc(d), came
	m.changed = m.by()
	if !c.whole && own && d.source {
		a.withDocument(d, a.toggleSource)
	}
	if c.whole || !m.read() {
		m.readWhole(m.show)
		return
	}
	m.whole = nil
	if len(m.places) == 0 && (c.source == mergeGit || len(m.autos) == 0) && m.ready() {
		m.finish()
		return
	}
	m.show()
}

// show puts m in the place of the page. A text shows as the document had it,
// and then its places open.
func (m *docMerge) show() {
	a, d := m.a, m.host()
	for _, other := range a.merges {
		if other != m && other.onto == m.onto {
			other.open = false
		}
	}
	m.open, m.ended, m.at, m.writing = true, false, nil, nil
	m.stopRest()
	m.begun = m.whole != nil
	if m.own() && m.ed != nil && d != nil && d.ed != nil {
		m.ed.SetScrollYImmediate(d.ed.Scroll.Y())
	}
	a.setReview(d, nil)
	if m.begun {
		return
	}
	a.after(60, func() {
		m.begun = true
		m.gen++
		a.modelChanged()
		a.after(120, func() {
			m.goOn(.5)
			m.keepKeys(nil)
		})
	})
}

// texts are the three versions as Markdown: what both sides started from, this
// one's and the other's. Without ok they cannot be put together.
func (m *docMerge) texts() (_ [3]string, ok bool) {
	texts, open := m.versions()
	return mergeTexts(m.rel, texts, open...)
}

// versions are the three texts as they are, and which of them an editor has.
func (m *docMerge) versions() (out [3]string, open []int) {
	a := m.a
	now := func(i int, rel string) {
		if text, typed, ok := a.currentDocumentText(m.space, rel); ok {
			out[i] = text
			if typed {
				open = append(open, i)
			}
		}
	}
	now(1, m.rel)
	switch m.source {
	case mergeGit:
		if pm := a.gitPanel.snap.PendingMerge; pm != nil {
			for _, cf := range pm.Conflicts {
				if cf.Path == m.rel {
					out[0], out[2] = cf.BaseText, cf.RemoteText
				}
			}
		}
	case mergeCloud:
		out[0], out[2] = m.cloud.BaseText, m.cloud.RemoteText
		if copy := m.cloud.ConflictCopyPath; copy != "" {
			now(2, copy)
			if text, ok := readCloudBaseSnapshot(a.cloudSyncStateDir(), m.space.ID, beforeCopy(copy)); ok {
				out[0] = text
			}
		}
	case mergeDisk:
		if d := a.residentDocument(m.space.ID, m.rel); d != nil {
			out[0], out[2] = d.diskText, d.diskNow
		}
	}
	return out, open
}

// mergeTexts are three versions of the file rel as they are merged. Those at
// open are what an editor has, which is Markdown whatever it looks like.
// Without ok one of them has to be taken whole.
func mergeTexts(rel string, texts [3]string, open ...int) (_ [3]string, ok bool) {
	file := func(i int) bool { return !isArcmdFile(rel) || !slices.Contains(open, i) }
	if file(1) && unread(rel, texts[1]) || file(2) && unread(rel, texts[2]) {
		return texts, false
	}
	if unread(rel, texts[0]) {
		texts[0] = "" // as if nothing were known of it
	}
	for i, text := range texts {
		if file(i) {
			texts[i] = mergeSourceText(rel, text)
		}
	}
	if ok = true; vault.IsDatabase(rel) {
		texts[0], texts[1], texts[2], ok = database.MergeTexts(texts[0], texts[1], texts[2])
	}
	return texts, ok
}

// arcmdHead is how the file of every .arcmd document begins. The text of an
// open one, which is Markdown, may begin with a brace as well.
var arcmdHead = regexp.MustCompile(`^\s*\{[^{}]*"format"\s*:\s*"arcmd"`)

// unread reports whether text is a document that this ArcMD cannot read, as a
// newer one wrote it. Its lines are JSON, and nothing to choose among.
func unread(rel, text string) bool {
	if !isArcmdFile(rel) || !arcmdHead.MatchString(text) {
		return false
	}
	_, err := model.Decode(text)
	return err != nil
}

// mergeSourceText is the text of the file rel as it is merged: Markdown for a
// document.
func mergeSourceText(rel, text string) string {
	if isArcmdFile(rel) {
		if doc, err := model.Decode(text); err == nil {
			return editor.ExportMarkdown(doc)
		}
	}
	if vault.IsMarkdown(rel) {
		// Some programs put a mark before the first line. It hides the YAML, and
		// makes two of what both sides have.
		text = strings.TrimPrefix(text, "\ufeff")
	}
	return text
}

// placeCounts keeps how many places a conflict has, by its texts.
var placeCounts sync.Map

// countPlaces counts where the user has to decide in each file.
func countPlaces(conflicts []spacegit.MergeConflict) map[string]int {
	counts := map[string]int{}
	for _, cf := range conflicts {
		if !takenWhole(cf) {
			counts[cf.Path] = placesIn(cf.Path, [3]string{cf.BaseText, cf.LocalText, cf.RemoteText})
		}
	}
	return counts
}

// placesIn counts where the user has to decide in the file rel, by the version
// both sides started from, this device's and the other one's, and those of them
// that an editor has. It is -1 when they cannot be put together.
func placesIn(rel string, texts [3]string, open ...int) int {
	key := sha256.Sum256([]byte(rel + "\x00" + fmt.Sprint(open) + "\x00" + strings.Join(texts[:], "\x00")))
	if n, ok := placeCounts.Load(key); ok {
		return n.(int)
	}
	n := -1
	if texts, ok := mergeTexts(rel, texts, open...); ok {
		n = 0
		parts, _ := mergeParts(fileName(rel), texts)
		for _, part := range parts {
			if part.Conflict {
				n++
			}
		}
	}
	placeCounts.Store(key, n)
	return n
}

// read puts the versions together, unless they are as they were. What the user
// decided stays. Where it is about something else by now, they are told. It
// reports false, and changes nothing, when that is not possible.
func (m *docMerge) read() bool {
	texts, ok := m.texts()
	if !ok || m.mergeText != nil && texts == m.from {
		return ok
	}
	if m.mergeText == nil {
		m.takeKept(texts[0])
	}
	var next mergeAgain
	if m.mergeText != nil {
		next = m.again(texts)
	} else {
		next.mergeText = newMergeText(texts[0], texts[1], texts[2], fileName(m.rel))
	}
	if vault.IsDatabase(m.rel) {
		was, _ := m.versions()
		next.tellColumns(database.DeletedColumns(was[0], was[1], was[2]))
		next.tellNames()
	}
	m.reads++
	if len(next.lost)+next.redone > 0 {
		m.lost = m.reads
		m.tellLost(next)
	}
	typing := m.writing != nil && m.writing.draft.Focused()
	m.mergeText, m.from, m.at, m.writing = next.mergeText, texts, next.now[m.at], next.now[m.writing]
	m.passages = map[string]*passage{}
	m.spots = map[*mergePlace]*mergeSpot{}
	m.wrote, m.took = map[*mergePlace]int{}, map[*mergePlace]time.Time{}
	m.files = &document{space: m.space, rel: m.rel, onImageChange: m.pictureCame}
	m.changed = m.by()
	m.put()
	if typing && m.writing != nil {
		m.writing.draft.Focus()
	}
	return true
}

// tellLost says that the file was changed under what the user decided, and
// where the text is that they wrote.
func (m *docMerge) tellLost(next mergeAgain) {
	title, own := i18n.T("「%s」刚才又被改过，请再看一遍"), ""
	for _, p := range next.lost {
		switch {
		case !p.wantsOwn() || p == m.writing && next.now[p] != nil:
		case next.now[p] == nil:
			m.keepOwn(title)
			return
		default:
			own = i18n.T("你写的内容还在，点「自己改」就能看到")
		}
	}
	m.a.gitToast(fmt.Sprintf(title, vault.Title(m.rel)), own, "", nil)
}

func (m *docMerge) pictureCame() {
	m.ed.InvalidateImage("")
	m.pictures++
	m.gen++
	m.a.modelChanged()
}

// put has the page show what was decided.
func (m *docMerge) put() {
	page := m.mergeText.page()
	if reflect.DeepEqual(m.page.marks.Numbers, page.marks.Numbers) {
		page.marks.Numbers = m.page.marks.Numbers // the texts in the places need not be laid out again
	}
	switch {
	case m.ed == nil:
		m.ed = editor.FromOwnedDocument(page.doc)
		m.ed.SetReadOnly(true)
	case !reflect.DeepEqual(m.page.doc, page.doc):
		m.ed.SetReadOnly(false)
		m.ed.Engine.ReplaceDocument(page.doc)
		m.ed.SetReadOnly(true)
	}
	m.page = page
	m.gen++
}

// left are the places without a decision.
func (m *docMerge) left() []*mergePlace {
	if m.mergeText == nil {
		return nil
	}
	var left []*mergePlace
	for _, p := range m.places {
		if p.choice == chooseNone {
			left = append(left, p)
		}
	}
	return left
}

// slotKey names a slot. Texts that were read again have slots of their own.
func (m *docMerge) slotKey(sl mergeSlot) string { return fmt.Sprintf("%s@%d", sl.key, m.reads) }

func (m *docMerge) slotOf(p *mergePlace) string {
	for _, sl := range m.page.slots {
		if sl.place == p {
			return m.slotKey(sl)
		}
	}
	return ""
}

func (m *docMerge) placeOf(p *mergePlace) editor.Place {
	return editor.Place{Slots: []string{m.slotOf(p)}}
}

// choose takes a text for p, or with chooseNone has the user choose again.
func (m *docMerge) choose(p *mergePlace, choice mergeChoice) {
	if m.saving {
		return // it would be in no file
	}
	wrote := m.writing != nil
	m.writing, m.failed = nil, ""
	m.decide(p, choice)
	if wrote {
		m.a.refreshMerges() // the page stayed as it was until now
	}
	m.a.after(380, func() {
		if choice != chooseNone {
			m.goOn(.55)
		}
		m.keepKeys(p)
	})
}

func (m *docMerge) decide(p *mergePlace, choice mergeChoice) {
	p.choice = choice
	if choice != chooseNone {
		m.took[p] = m.a.clockNow()
	}
	m.put()
	m.a.modelChanged()
}

// goOn goes to the first place left, unless it stands in the upper part of
// what one sees.
func (m *docMerge) goOn(part float32) {
	left := m.left()
	if len(left) == 0 || !m.open || m.ended || m.writing != nil {
		return
	}
	at := m.placeOf(left[0])
	if y, h, view, ok := m.ed.PlaceView(at); !ok || !placeSeen(y, h, view) || y > view*part {
		m.ed.GlideToPlace(at)
	}
}

// mergeSpot is what takes the keyboard in a place once its buttons are gone.
type mergeSpot struct{ box, again ui.Element }

// focus gives the keyboard to the link that takes the choice back, and reports
// whether the place has it. After a click, or without a choice, only the place
// itself has it: Tab goes on from there, and Space scrolls as before.
func (sp *mergeSpot) focus() bool {
	// The page goes on to the next place by itself.
	sp.again.Focus(ui.FocusOptions{PreventScroll: true})
	if !sp.again.FocusVisible() {
		sp.box.Focus(ui.FocusOptions{PreventScroll: true, NoRing: true})
	}
	return sp.box.FocusWithin()
}

// keepKeys gives the keyboard to p, or without one to the page, when the button
// that had it is gone, so that Tab goes on from there and not from the top of
// the window.
func (m *docMerge) keepKeys(p *mergePlace) {
	c := m.a.mainCtx
	if c == nil {
		return
	}
	// Without motion the button is still there until the next frame.
	c.After(gitFrame, func() {
		if !m.open || m.ended || m.writing != nil || m.whole != nil || m.host() != m.a.doc {
			return
		}
		if m.a.sideHasFocus() || c.FocusTakesText() || c.FocusInOverlay() {
			return
		}
		if p != nil {
			p = m.same(p) // the texts may have been read again
		}
		if spot := m.spots[p]; spot == nil || !spot.focus() {
			m.ed.Focus()
		}
	})
}

// others are the places left but for the one the user writes a text for.
func (m *docMerge) others() []*mergePlace {
	return slices.DeleteFunc(m.left(), func(p *mergePlace) bool { return p == m.writing })
}

// chooseRest takes the text of a side in all the others, one after another. The
// strip counts them when that is done, within 3 seconds however many there are.
func (m *docMerge) chooseRest(side int) {
	left := m.others()
	m.stopRest()
	if len(left) > 0 {
		m.held = len(m.left())
	}
	run := m.rest
	step := min(170, 3000/float32(max(len(left), 1)))
	for i, p := range left {
		m.a.after(float32(i)*step, func() {
			if m.rest != run {
				return
			}
			if i == len(left)-1 {
				m.held = 0
				m.a.modelChanged()
			}
			// The texts may have been read again, or the user was faster.
			if p := m.same(p); p != nil && p.choice == chooseNone && p != m.writing {
				m.ed.GlideToPlace(m.placeOf(p))
				m.decide(p, chooseLocal+mergeChoice(side))
			}
			if i == len(left)-1 {
				if m.writing != nil {
					m.ed.GlideToPlace(m.placeOf(m.writing))
				}
				m.keepKeys(nil)
			}
		})
	}
}

func (m *docMerge) stopRest() {
	m.held = 0
	m.rest++
}

func (a *App) clockNow() time.Time {
	if a.mainCtx == nil {
		return time.Time{}
	}
	return a.mainCtx.Now()
}

// after runs fn ms from now, or at once when nothing moves.
func (a *App) after(ms float32, fn func()) {
	if ms <= 0 || a.reduceMotion || a.mainCtx == nil {
		fn()
		return
	}
	a.mainCtx.After(millis(ms), fn)
}

// undo takes back a change that was taken without asking, or takes it again.
func (m *docMerge) undo(auto *mergeAuto, undone bool) {
	if m.saving {
		return
	}
	auto.undone = undone
	m.put()
	m.a.modelChanged()
}

// step goes to the next place left, or with -1 to the one before.
func (m *docMerge) step(by int) {
	left := m.left()
	if len(left) == 0 {
		return
	}
	i := slices.Index(left, m.at)
	switch {
	case i >= 0:
		i = (i + by + len(left)) % len(left)
	case by < 0:
		i = len(left) - 1
	default:
		i = 0
	}
	m.goTo(left[i])
}

func (m *docMerge) goTo(p *mergePlace) {
	m.at = p
	m.ed.GlideToPlace(m.placeOf(p))
	m.ed.FlashPlace(m.placeOf(p))
}

// visit goes to p from outside of the page.
func (m *docMerge) visit(p *mergePlace) {
	a, d := m.a, m.host()
	if d == nil || a.activateDocument(d) {
		m.goTo(p)
		return
	}
	a.openAnywhere(d.space.ID, d.rel, func(*document) { m.goTo(p) })
}

// leavesOut reports whether to take side k where it has nothing leaves out what
// this device may never have had, and does not delete it.
func (m *docMerge) leavesOut(k int) bool { return k == 0 && m.apart() }

// cutName says what it is to take side k where it has nothing.
func (m *docMerge) cutName(k int) string {
	if m.leavesOut(k) {
		return i18n.T("不要这段")
	}
	return i18n.T("删掉这段")
}

// placeName is what p is called in the side panel: the heading it stands
// under, or how it begins where others stand there too. It is empty for a
// file without either.
func (m *docMerge) placeName(p *mergePlace) string {
	if p.page {
		return m.a.propertyName(m.space, m.rel, p.name)
	}
	if m.name != "" || !slices.ContainsFunc(m.places, func(q *mergePlace) bool { return q != p && !q.page && q.name == p.name }) {
		return p.name
	}
	for _, side := range p.sides {
		if len(side.blocks) > 0 {
			return editor.BlockExcerpt(side.blocks[0])
		}
	}
	return p.name
}

// choiceName says in few words what was decided in p.
func (m *docMerge) choiceName(p *mergePlace) string {
	switch p.choice {
	case chooseLocal, chooseRemote:
		k := int(p.choice - chooseLocal)
		if p.sides[k].gone() {
			return m.cutName(k)
		}
		return i18n.T(m.words()[k].take)
	case chooseBoth:
		return i18n.T("两段都保留")
	case chooseOwn:
		return i18n.T("自己写的")
	}
	return i18n.T("未决定")
}

// taken counts by side the changes that were taken without asking.
func (m *docMerge) taken() (n [2]int) {
	if m.mergeText == nil {
		return n
	}
	for _, auto := range m.autos {
		switch {
		case auto.undone:
		case auto.origin == merge.OriginRemote:
			n[1]++
		default:
			n[0]++
		}
	}
	return n
}

// leave gives the page back to the document, for the user to go on later.
// What was decided stays. From the text the user writes it leads back to both
// sides first.
func (m *docMerge) leave() {
	if m.writing != nil {
		m.choose(m.writing, chooseNone)
		return
	}
	m.close()
}

func (m *docMerge) close() {
	if d := m.host(); m.own() && d != nil && d.ed != nil && m.ed != nil {
		if id, y := m.passage(d); m.ed.Scroll.Y() == 0 {
			d.ed.SetScrollYImmediate(0)
		} else if id != "" {
			d.ed.LocateAnchorAt(editor.SourceAnchor{BlockID: id}, 0, y, false)
		}
	}
	m.open = false
	m.stopRest()
	m.a.modelChanged()
}

// passage is the block of d that stands topmost on the page, and how far down.
func (m *docMerge) passage(d *document) (string, float32) {
	for i, b := range m.page.doc.Blocks {
		y, h, view, ok := m.ed.PlaceView(editor.Place{Blocks: []string{b.ID}})
		if !ok || y+h <= 0 || y >= view || b.Text() == "" {
			continue
		}
		if live := sameBlock(d.ed.Doc.Blocks, i, b.Text()); live != "" {
			return live, max(0, y)
		}
	}
	return "", 0
}

// own reports whether m is about the document whose page it takes.
func (m *docMerge) own() bool                    { return m.onto == place{m.space.ID, m.rel} }
func (m *docMerge) file() (*space.Space, string) { return m.space, m.rel }
func (m *docMerge) pageEditor() *editor.Editor   { return m.ed }
func (m *docMerge) words() [2]mergeWords         { return mergeSides[m.source] }

func (m *docMerge) editors() []*editor.Editor {
	if m.mergeText == nil {
		return nil
	}
	all := []*editor.Editor{m.ed}
	for _, ps := range m.passages {
		all = append(all, ps.ed)
	}
	if m.writing != nil {
		all = append(all, m.writing.draft)
	}
	return all
}

// mergeBy is who changed a side last, and when.
type mergeBy struct {
	who  string
	when time.Time
	note string
}

func (b mergeBy) String(now time.Time) string {
	parts := slices.DeleteFunc([]string{b.who, gitWhen(b.when, now), b.note}, func(s string) bool { return s == "" })
	return strings.Join(parts, " · ")
}

// by tells of both sides who changed them last.
func (m *docMerge) by() (by [2]mergeBy) {
	a := m.a
	written := func(rel string) time.Time {
		if full, err := vault.Resolve(m.space.Root, rel); err == nil {
			if info, err := os.Stat(full); err == nil {
				return info.ModTime()
			}
		}
		return time.Time{}
	}
	switch m.source {
	case mergeGit:
		by[0], by[1] = a.gitChangedBy(m.rel, false), a.gitChangedBy(m.rel, true)
	case mergeCloud:
		by[0].when = written(m.rel)
		switch {
		case m.cloud.RemoteModUnix > 0:
			by[1].when = time.Unix(m.cloud.RemoteModUnix, 0)
		case m.cloud.ConflictCopyPath != "":
			by[1].when = written(m.cloud.ConflictCopyPath)
		}
	case mergeDisk:
		by[0].note = i18n.T("还没保存")
		by[1].when = written(m.rel)
	}
	return by
}

// ---- the strips

const (
	stripDoSettle   = "settle"
	stripDoUnlock   = "unlock"
	stripDoDisk     = "use-disk"
	stripDoMine     = "keep-mine"
	stripDoRest     = "rest"
	stripDoLater    = "later"
	stripDoFinish   = "finish"
	stripDoNextFile = "next-file"
)

func (m *docMerge) strip() docStrip {
	if m.stays() {
		return m.a.nextStrip(m.onto)
	}
	st := m.says()
	if m.ended {
		for i := range st.buttons {
			st.buttons[i].off = true
		}
	}
	return st
}

func (m *docMerge) says() docStrip {
	later := stripButton{do: stripDoLater, label: i18n.T("以后再说")}
	finish := stripButton{do: stripDoFinish, label: i18n.T("完成合并"), primary: true, off: !m.ready()}
	switch {
	case m.whole == nil && m.failed != "":
		return docStrip{tone: stripFailed, icon: iconAlert, text: fmt.Sprintf(i18n.T("没有保存成功：%s。你的选择都还在"), m.failed),
			buttons: [3]stripButton{{do: stripDoFinish, label: i18n.T("重试"), primary: true, off: !m.ready()}}}
	case m.locked():
		return lockedStrip()
	case m.whole != nil:
		return docStrip{tone: stripWarn, icon: iconAlert, text: m.whole.text(m), buttons: [3]stripButton{later}}
	}
	left := max(m.held, len(m.left()))
	switch {
	case left > 0:
		finish.off = true
		return docStrip{tone: stripWarn, icon: iconAlert, text: gitPlural("还有 **%d** 处需要你决定", left), steps: true,
			buttons: [3]stripButton{{do: stripDoRest, label: i18n.T("全部采用"), menu: true, off: m.held == 0 && len(m.others()) == 0}, later, finish}}
	case len(m.places) == 0:
		return docStrip{tone: stripOK, icon: iconCheck, text: i18n.T("两边改的地方不重叠，已经合到一起"), buttons: [3]stripButton{later, finish}}
	}
	text := gitPlural("%d 处都决定好了", len(m.places))
	if len(m.places) == 1 {
		text = i18n.T("已经决定好了")
	}
	return docStrip{tone: stripOK, icon: iconCheck, text: text, buttons: [3]stripButton{later, finish}}
}

// locked reports whether m is to change the document of the page, and that is
// locked.
func (m *docMerge) locked() bool { return m.own() && !m.ended && m.a.conflictLocked(m.conflict()) }

func lockedStrip() docStrip {
	return docStrip{tone: stripWarn, icon: iconLock, text: i18n.T("两边都改过，但这篇文档已锁定，解锁后才能合并"),
		buttons: [3]stripButton{{do: stripDoUnlock, label: i18n.T("解锁并解决"), primary: true}}}
}

func (m *docMerge) conflict() conflict {
	return conflict{source: m.source, space: m.space, rel: m.rel, whole: m.whole != nil, cloud: m.cloud}
}

func (m *docMerge) do(what string, from ui.Element) {
	switch what {
	case stripDoPrev:
		m.step(-1)
	case stripDoNext:
		m.step(1)
	case stripDoLater:
		m.close()
	case stripDoFinish:
		m.finish()
	}
}

func (m *docMerge) menu(what string, menu *editor.PopupMenu) {
	for side, w := range m.words() {
		menuItem(menu, w.icon, i18n.T(w.rest)).OnClick(func() { m.chooseRest(side) })
	}
}

func (m *docMerge) commands(cmd func(title, hint string, run func())) {
	if m.whole == nil {
		if left := len(m.left()); left > 0 {
			cmd(i18n.T("上一处冲突"), m.a.keyLabel("change-prev"), func() { m.step(-1) })
			cmd(i18n.T("下一处冲突"), m.a.keyLabel("change-next"), func() { m.step(1) })
			for side, w := range m.words() {
				if len(m.others()) > 0 {
					cmd(i18n.T(w.rest), "", func() { m.chooseRest(side) })
				}
			}
		} else if m.ready() {
			cmd(i18n.T("完成合并"), "", m.finish)
		}
		cmd(i18n.T("查找"), m.a.keyLabel("find"), func() { m.ed.OpenFind(false) })
	}
	cmd(i18n.T("以后再说"), "Esc", m.close)
}

// offerStrip says over the page of d that the user has to decide about it.
func (a *App) offerStrip(d *document) docStrip {
	settle := stripButton{do: stripDoSettle, label: i18n.T("解决冲突"), primary: true}
	c, ok := a.conflictOf(d)
	switch {
	case !ok:
		return docStrip{}
	case c.source == mergeDisk:
		st := docStrip{tone: stripWarn, icon: iconAlert, text: i18n.T("文件在别处改过，这里还有没保存的修改")}
		can := d.supportsThreeWayMerge()
		if can && a.mergeAt(c) != nil {
			st.buttons[0] = settle // the user put it off
			return st
		}
		if text := d.notKept(); text != "" {
			st.text = text
		}
		st.buttons = [3]stripButton{{do: stripDoDisk, label: i18n.T("用磁盘上的版本")}, {do: stripDoMine, label: i18n.T("保留我的修改")}}
		if can {
			st.buttons[2] = stripButton{do: stripDoSettle, label: i18n.T("逐处选择"), primary: true}
		} else {
			st.buttons[1].primary = true
		}
		return st
	case c.copy:
		if !c.whole {
			settle.label = i18n.T("合并到原文档")
		}
		return docStrip{tone: stripWarn, icon: iconAlert, text: fmt.Sprintf(i18n.T("这是「%s」的冲突副本，内容来自云端"), vault.Title(c.rel)), buttons: [3]stripButton{settle}}
	case a.conflictLocked(c):
		return lockedStrip()
	}
	text := i18n.T("这篇文档在本机和远端都改过")
	if c.source == mergeCloud {
		text = i18n.T("这篇文档在本机和云端都改过")
	}
	return docStrip{tone: stripWarn, icon: iconAlert, text: text, buttons: [3]stripButton{settle}}
}

func missingStrip() docStrip {
	return docStrip{tone: stripWarn, icon: iconAlert, text: i18n.T("文件已被移动或删除，这里还有没保存的修改"),
		buttons: [3]stripButton{{do: stripDoDisk, label: i18n.T("放弃修改并关闭")}, {do: stripDoMine, label: i18n.T("重新保存到原位置"), primary: true}}}
}

// conflictLocked reports whether the document of c is locked, open or not. Its
// editor would drop the merged text.
func (a *App) conflictLocked(c conflict) bool {
	if d := a.residentDocument(c.space.ID, c.rel); d != nil {
		return d.locked()
	}
	return c.space.IsReadOnly(c.rel)
}

// unlockAndSettle takes the lock off the document of d's conflict and starts.
func (a *App) unlockAndSettle(d *document) {
	c, ok := a.conflictOf(d)
	if !ok {
		return
	}
	if at := a.residentDocument(c.space.ID, c.rel); at != nil {
		a.setDocumentReadOnly(at, false)
	} else {
		c.space.SetReadOnly(c.rel, false)
		a.saveState()
	}
	if a.openMerge(d) == nil {
		a.settleOn(d)
	}
}

// onPage runs fn with d as the document it is about, which may be in a pane or
// in a window of its own.
func (a *App) onPage(d *document, fn func()) {
	if a.activateDocument(d) {
		fn()
		return
	}
	a.withDocument(d, fn)
}

// ---- when all is decided

// mergeNote tells over the document that was merged last that others wait.
type mergeNote struct {
	onto   place
	source mergeSource
	name   string
	file   bool     // it is no document
	was    docStrip // what the strip said, while the panel tells it first
	ready  bool
	keys   bool // the button that goes on is to have the keyboard, as no page to write in shows
}

func (a *App) conflictsLeft(source mergeSource) int {
	if source == mergeGit {
		return a.gitPanelConflictCount()
	}
	return len(a.syncedConflicts())
}

// nextStrip says over the page that showed the last merge what waits next.
func (a *App) nextStrip(onto place) docStrip {
	n := a.mergeNote
	if n == nil || n.onto != onto {
		return docStrip{}
	}
	left := a.conflictsLeft(n.source)
	switch {
	case left == 0:
		return docStrip{}
	case !n.ready:
		return n.was
	}
	st := docStrip{tone: stripOK, icon: iconCheck}
	next := stripButton{do: stripDoNextFile, primary: true}
	if n.source == mergeGit || n.file || !a.cloudDocuments() {
		st.text, next.label = gitPlural("「%s」已合并，还有 %d 个文件需要你决定", n.name, left), i18n.T("下一个")
	} else {
		st.text, next.label = gitPlural("这篇已合并并保存，还有 %d 篇需要你决定", left), i18n.T("下一篇")
	}
	st.buttons[0] = next
	return st
}

// settleNext opens the next file that waits.
func (a *App) settleNext(source mergeSource) {
	a.mergeNote = nil
	if source == mergeGit {
		if pm := a.gitPanel.snap.PendingMerge; pm != nil && len(pm.Conflicts) > 0 {
			if c, ok := a.gitConflictAt(pm.Conflicts[0].Path); ok {
				a.openConflict(c)
			}
		}
		return
	}
	for _, c := range a.cloudConflicts() {
		if c.source == source {
			a.openConflict(c)
			return
		}
	}
}

// ready reports whether nothing else that is done with the repository keeps
// what was decided from being saved.
func (m *docMerge) ready() bool { return m.source != mergeGit || m.ended || m.a.gitReady() != nil }

// finish saves what was decided.
func (m *docMerge) finish() {
	a := m.a
	if m.mergeText == nil || m.ended || a.conflictLocked(m.conflict()) || len(m.left()) > 0 || !m.ready() {
		return
	}
	if copy := a.residentDocument(m.space.ID, m.cloud.ConflictCopyPath); copy != nil && !a.flushDocs([]*document{copy}) {
		return // it goes away, with all that was written in it
	}
	if files := a.cloud.writes; files != nil && m.source == mergeCloud {
		// The sync on its way has the texts from before.
		files.Hold(m.space.ID, m.rel, true)
		defer func() {
			if !m.ended {
				files.Hold(m.space.ID, m.rel, false)
			}
		}()
	}
	for tries := 0; ; tries++ {
		if m.outdated() {
			return
		}
		err := m.save(m.text())
		if err == nil {
			break
		}
		if errors.Is(err, errConflict) && tries < 3 {
			continue // it changed just now
		}
		m.failed = saveProblem(err)
		if !m.open {
			m.show()
		}
		a.modelChanged()
		return
	}
	m.failed = ""
	m.from, _ = m.texts() // what it wrote itself is no change to it
	switch m.source {
	case mergeGit:
		m.tellGit(func(root string) ([]spacegit.MergeConflict, error) { return spacegit.MarkConflictResolved(root, m.rel) }, nil)
	case mergeCloud:
		m.ended = true
		m.tellCloud()
		left := a.conflictsLeft(mergeCloud)
		m.settled(left)
		if p := a.cloudPlugin(); left == 0 && m.cloud.remoteKnown() && a.cloudSyncs(m.space.ID) {
			// The other devices get the merged text at once.
			a.runPluginCommand(p, "sync-now", map[string]any{"trigger": "post-merge"}, true)
		} else if left == 0 {
			a.gitToast(fmt.Sprintf(i18n.T("「%s」已合并并保存"), vault.Title(m.rel)), "", "", nil)
		}
	default:
		m.ended = true
		a.refreshTree()
		m.settled(0)
	}
	m.told()
}

// told has the panels know that the merge is over.
func (m *docMerge) told() {
	a := m.a
	if m.source != mergeGit {
		a.cloudMerged(m.conflict().id())
	}
	a.onCloudFilesChanged(m.space.ID)
	a.modelChanged()
}

// outdated takes in what was written to the file since, which its watch may not
// have told yet, and reports whether the user has to look before the merge is
// saved.
func (m *docMerge) outdated() bool {
	a, reads := m.a, m.reads
	if d := a.residentDocument(m.space.ID, m.rel); d != nil {
		a.withDocument(d, a.checkDisk)
	}
	if !m.waits() {
		a.merges = slices.DeleteFunc(a.merges, func(other *docMerge) bool { return other == m })
		m.gone(true)
		return true
	}
	if d := a.residentDocument(m.space.ID, m.rel); d != nil && (d.missing || d.conflict && m.source != mergeDisk) {
		a.modelChanged()
		return true // the strip of the document tells what happened
	}
	if !m.read() {
		m.open = false // one side is to be taken whole by now, as the strip offers
		a.modelChanged()
		return true
	}
	if m.lost <= reads && (m.reads == reads || m.open && len(m.left()) == 0) {
		return false
	}
	m.show()
	return true
}

// save writes text to the file, by way of its document where that is open.
func (m *docMerge) save(text string) error {
	a := m.a
	if d := a.residentDocument(m.space.ID, m.rel); d != nil && d.loadErr == nil && (mergesText(m.rel) || d.isDatabase()) {
		var err error
		a.withDocument(d, func() { err = d.saveMerged(text) })
		return err
	}
	text, err := m.asFile(m.space, m.rel, text)
	if err != nil {
		return err
	}
	defer fsutil.Exclusive()()
	if texts, _ := m.texts(); texts != m.from {
		return errConflict
	}
	was, _ := vault.Read(m.space.Root, m.rel)
	if err := vault.Write(m.space.Root, m.rel, text); err != nil {
		return err
	}
	versions, now := a.historyRoot(m.space), time.Now()
	if was != "" {
		_ = history.Retain(versions, m.rel, was, now.Add(-time.Second))
	}
	_ = history.Record(versions, m.rel, text, now, false)
	return nil
}

// asFile is text as the file rel of sp has it.
func (m *docMerge) asFile(sp *space.Space, rel, text string) (string, error) {
	switch {
	case isArcmdFile(rel):
		return editor.ImportMarkdown(text).EncodeFile()
	case vault.IsDatabase(rel):
		return database.RefreshSnapshot(sp.Root, rel, text, time.Now())
	}
	was, _ := vault.Read(sp.Root, rel)
	return editor.NormalizeLineEndings(text, editor.ResolveLineEnding(m.a.lineEndingPref(), was)), nil
}

// saveProblem says why a file could not be written. The strip is over the
// document it is about, so its path is left out.
func saveProblem(err error) string {
	var file *fs.PathError
	var move *os.LinkError
	var code syscall.Errno
	switch {
	case errors.Is(err, errNoDatabase):
		return i18n.T("云端的数据库文件已损坏，或来自更新版本的 ArcMD")
	case errors.Is(err, syscall.ENOSPC), runtime.GOOS == "windows" && errors.As(err, &code) && (code == 39 || code == 112):
		return i18n.T("磁盘空间不足")
	case runtime.GOOS == "windows" && errors.As(err, &code) && (code == 32 || code == 33):
		return i18n.T("别的程序正在使用这个文件")
	case errors.Is(err, fs.ErrPermission):
		return i18n.T("没有权限写入这个文件")
	case errors.As(err, &move):
		err = move.Err
	case errors.As(err, &file):
		err = file.Err
	}
	return strings.TrimRight(err.Error(), "。.")
}

// settled ends m: what told of the merge folds away, and the document shows
// again. The strip tells of the files left a moment after the panel did.
func (m *docMerge) settled(left int) {
	a := m.a
	m.ended, m.failed, a.mergeNote = true, "", nil
	m.gen++
	if m.whole != nil && m.hasOwn() { // from when there were places to decide
		m.keepOwn(i18n.T("「%s」没有用上你写的内容"))
	}
	was := m.says()
	if left > 0 {
		for i := range was.buttons {
			was.buttons[i].off = true
		}
		n := &mergeNote{onto: m.onto, source: m.source, name: gitFileName(m.rel), file: !vault.IsDocument(m.rel), was: was}
		if m.deletes() && m.own() && m.host() == nil {
			n.onto = placeOfDoc(a.pageInFront())
		}
		d := m.host()
		n.keys = m.open && (m.stays() || d == nil || d.isDatabase() || d.isWhiteboard() || d.isPDF() || d.isBook())
		a.mergeNote = n
		a.after(420, func() {
			n.ready = true
			a.modelChanged()
		})
	}
	end := func() {
		defer a.modelChanged()
		if m.open && m.stays() && left > 0 {
			return
		}
		a.merges = slices.DeleteFunc(a.merges, func(other *docMerge) bool { return other == m })
		if m.open {
			m.close()
			if !a.sideHasFocus() {
				a.focusUncovered(m.host())
			}
		}
	}
	if m.whole != nil || !m.open {
		end()
	} else {
		a.after(230, end)
	}
}

// tellGit takes the file off what the pull left to decide, and runs done. When
// it was the last one the merge is committed.
func (m *docMerge) tellGit(resolve func(root string) ([]spacegit.MergeConflict, error), done func()) {
	a := m.a
	type result struct {
		left []spacegit.MergeConflict
		err  error
	}
	m.saving = true
	fails := func(err error, away bool) {
		m.failed = gitWhy(err)
		if m.whole != nil {
			m.whole.chosen = 0
		}
		if m.whole != nil || away { // else the strip over the page tells
			a.notify("保存合并结果失败。%v", m.failed)
		}
	}
	gitRun(a, gitWorking, func(_ context.Context, root string) result {
		left, err := resolve(root)
		return result{left, err}
	}, func(r result, d gitData) {
		m.saving = false
		if r.err == nil {
			if m.deletes() {
				a.reloadOpenDocsForSpace(m.space) // the note goes to the page that shows then
			}
			m.settled(len(r.left))
		}
		delete(a.pageTrees, m.space.ID)
		a.reloadOpenDocsForSpace(m.space)
		a.refreshTree()
		a.refreshSearch()
		a.gitEnd(d, gitCue{})
		if r.err != nil {
			fails(r.err, false)
			a.modelChanged()
			return
		}
		if done != nil {
			done()
		}
		if len(r.left) == 0 {
			a.gitFinishMerge()
		}
		a.modelChanged()
	}, func(r result) { // while another space shows
		m.saving = false
		if r.err != nil {
			fails(r.err, true)
			return
		}
		m.open = false
		m.settled(0)
		if done != nil {
			done()
		}
	})
}

// tellCloud has the next sync take the merged text for the newer one, and
// takes the copy of the other side away. kept tells whether 最近删除 has it.
func (m *docMerge) tellCloud() (kept bool) {
	a, sp := m.a, m.space
	if copy := m.cloud.ConflictCopyPath; copy != "" && copy != m.rel {
		viewed := a.doc != nil && a.doc.space == sp && a.doc.rel == copy
		for _, d := range a.residentDocuments() {
			if d.space == sp && d.rel == copy {
				a.replaceReferences(d, nil)
			}
		}
		a.state.Forget(sp.ID, copy)
		if full, err := vault.Resolve(sp.Root, copy); err == nil {
			if _, err := os.Stat(full); err == nil {
				item, err := a.bin.Add(sp.ID, sp.Name, sp.Root, copy, time.Now())
				kept = err == nil
				if failed := a.trashItem(full); failed != nil {
					if kept {
						_, kept = a.bin.Forget(item), false
					}
					a.notify("将 %s 移到废纸篓失败。%v", path.Base(copy), saveProblem(failed))
				} else {
					_ = os.Remove(cloudBaseTextFile(a.cloudSyncStateDir(), sp.ID, beforeCopy(copy)))
				}
			}
		}
		if viewed {
			a.openIn(sp, m.rel)
		}
	}
	a.settledUntold = append(a.settledUntold, m.cloud)
	a.tellSettled()
	delete(a.pageTrees, sp.ID)
	a.saveState()
	a.refreshTree()
	a.refreshSearch()
	return kept
}

// tellSettled takes what was merged off the records of the cloud sync. A sync
// on its way read them before and writes them once more at its end, so it
// waits for that.
func (a *App) tellSettled() {
	a.invalidateConflictsCache()
	if a.pluginRunState(cloudSyncPluginID).busy {
		return
	}
	settled := a.settledUntold
	a.settledUntold = nil
	for _, cf := range settled {
		left := a.recordedConflicts()
		if !slices.ContainsFunc(left, cf.sameAs) {
			continue // the sync has settled it too, or the cloud has another version by now
		}
		a.savePersistedConflicts(slices.DeleteFunc(left, cf.sameAs))
		if cf.remoteKnown() {
			had := cf.RemoteText
			if cf.ConflictCopyPath != "" {
				had = "" // a sync that made a copy may have uploaded this side since
			}
			markBaselineResolvedAgainstRemote(a.cloudSyncStateDir(), cf.SpaceID, cf.names()[0], had, cf.RemoteSize, cf.RemoteETag, cf.RemoteModUnix)
		}
	}
}

// refreshMerges reads the texts of the open merges again after something wrote
// one of them, and forgets those that are over.
func (a *App) refreshMerges() {
	a.dropKeptMerges()
	if len(a.merges) == 0 {
		return
	}
	a.dropMerges()
	for _, m := range a.merges {
		if m.source == mergeGit && !m.ended && m.known() {
			m.changed = m.by() // the history may have come only now
		}
		there := true
		if m.whole != nil {
			there = m.whole.sides[0].exists
		}
		switch {
		case !m.open || m.ended || !m.known() || m.whole != nil && m.whole.chosen != 0 || m.whole == nil && (m.mergeText == nil || m.writing != nil):
			continue
		case m.source == mergeGit && there != inSpace(m.space, m.rel):
			m.open = false // what is left to decide is another question by now
			continue
		case m.whole != nil:
			continue
		}
		if m.source == mergeCloud {
			for _, cf := range a.loadPersistedConflicts() {
				if m.about(cf) {
					m.cloud = cf
				}
			}
		}
		if !m.read() {
			m.open = false // one of them has to be taken whole by now
		}
	}
}

// ---- files whose sides cannot be put together

// mergeWhole is a file of which the user takes one side whole.
type mergeWhole struct {
	sides  [2]wholeSide
	chosen int // 1 for this device's and 2 for the other one
}

type wholeSide struct {
	data    []byte
	exists  bool
	picture editor.ImageResource
}

// deletes reports whether the user chose the side that has the file no more.
func (m *docMerge) deletes() bool {
	return m.whole != nil && m.whole.chosen != 0 && !m.whole.sides[m.whole.chosen-1].exists
}

// deletedByChoice reports whether the file of d goes because the user chose so.
func (a *App) deletedByChoice(d *document) bool {
	return slices.ContainsFunc(a.merges, func(m *docMerge) bool { return m.deletes() && m.space == d.space && m.rel == d.rel })
}

func (w *mergeWhole) text(m *docMerge) string {
	name := gitFileName(m.rel)
	switch {
	case !w.sides[0].exists:
		return fmt.Sprintf(i18n.T("「%s」在本机已经删除，在远端改过"), name)
	case !w.sides[1].exists:
		return fmt.Sprintf(i18n.T("「%s」在远端已经删除，在本机改过"), name)
	}
	return fmt.Sprintf(i18n.T("两边都换过「%s」"), name)
}

// readWhole reads both sides: this device's as the file is by now, and the
// other one's from its commit, or as the sync kept it. done runs unless the
// user has gone elsewhere since.
func (m *docMerge) readWhole(done func()) {
	a, cloud, asked := m.a, m.cloud, m.a.reviewAsked
	root, rel, copy, hash := m.space.Root, m.rel, cloud.ConflictCopyPath, ""
	if m.source == mergeGit {
		pm := a.gitPanel.snap.PendingMerge
		if pm == nil {
			return
		}
		hash = pm.RemoteHash
	}
	if !a.flushDocs([]*document{a.residentDocument(m.space.ID, rel), a.residentDocument(m.space.ID, copy)}) {
		return
	}
	theirs := rel
	if m.source == mergeGit {
		for _, cf := range a.gitPanel.snap.PendingMerge.Conflicts {
			if cf.Path == rel && cf.RemotePath != "" {
				theirs = cf.RemotePath
			}
		}
	}
	in := a.state.Active
	a.inBackground(func() func() {
		w := &mergeWhole{}
		err := w.sides[0].read(root, rel)
		switch {
		case err != nil:
		case hash != "":
			var v *spacegit.Versions
			if v, err = spacegit.OpenVersions(root, hash); err == nil {
				w.sides[1].data, w.sides[1].exists, err = v.New(theirs)
			}
		case copy != "":
			err = w.sides[1].read(root, copy)
		default:
			w.sides[1].data, w.sides[1].exists = []byte(cloud.RemoteText), true
		}
		for i := range w.sides {
			if side := &w.sides[i]; side.exists && (vault.IsWhiteboard(rel) || isDisplayImageExt(rel)) {
				side.picture = versionImage(rel, side.data)
			}
		}
		return func() {
			if a.state.Active != in || asked != a.reviewAsked {
				return
			}
			if err != nil {
				a.notify("无法读取差异：%v", err)
				return
			}
			m.whole = w
			done()
			a.modelChanged()
		}
	})
}

// read reads the file rel of the folder root as a side, unless it is gone.
func (side *wholeSide) read(root, rel string) error {
	full, err := vault.Resolve(root, rel)
	if err != nil {
		return err
	}
	side.data, err = os.ReadFile(full)
	if side.exists = err == nil; fsutil.IsMissingFile(full, err) {
		return nil
	}
	return err
}

// take takes a side whole.
func (m *docMerge) take(side int) {
	a := m.a
	if m.whole == nil || m.whole.chosen != 0 || !m.ready() || m.locked() {
		return
	}
	whole := m.whole
	whole.chosen = side + 1
	m.a.modelChanged()
	a.after(700, func() {
		if !m.open || m.whole != whole || !m.ready() || !m.waits() || m.locked() {
			whole.chosen = 0
			a.modelChanged()
			return
		}
		if m.source == mergeCloud {
			m.takeCopy(side)
			return
		}
		kept, keep := a.gitKeeps(m.space)
		m.tellGit(func(root string) ([]spacegit.MergeConflict, error) {
			return spacegit.ResolveBinaryConflict(root, m.rel, side == 1, keep)
		}, func() {
			if len(kept) > 0 {
				a.notify("「%s」后来改过的内容在「最近删除」里。", gitFileName(m.rel))
			}
		})
	})
}

// takeCopy leaves this device's file as it is, or has it hold what the cloud
// has. 最近删除 gets the side that is not taken, or the versions of the file
// when it is a text the sync kept.
func (m *docMerge) takeCopy(side int) {
	a, sp, root, rel, cloud := m.a, m.space, m.space.Root, m.rel, m.cloud
	copy, versions, whole := cloud.ConflictCopyPath, a.historyRoot(sp), m.whole
	undecided := func() {
		whole.chosen = 0
		a.modelChanged()
	}
	d := a.residentDocument(sp.ID, rel)
	if !a.flushDocs([]*document{d, a.residentDocument(sp.ID, copy)}) {
		undecided()
		return
	}
	_, keep := a.gitKeeps(sp)
	bin, id, name := a.bin, sp.ID, sp.Name
	shows := d == nil || d.loadErr == nil // its versions do, too
	a.inBackground(func() func() {
		var err error
		switch {
		case side == 1:
			err = replaceBy(root, rel, cloud, keep)
		case copy != "":
		case shows:
			err = history.Retain(versions, rel, cloud.RemoteText, time.Now())
		default:
			err = keepAsDeleted(bin, id, name, rel, cloud.RemoteText)
		}
		return func() {
			if err != nil {
				m.failed = saveProblem(err)
				a.notify("保存合并结果失败。%v", m.failed)
				undecided()
				return
			}
			a.reloadOpenDocsForSpace(sp)
			m.ended = true
			kept, says := m.tellCloud(), ""
			switch {
			case kept || side == 1 || copy == "" && !shows:
				says = i18n.T("没有采用的那份在「最近删除」里")
			case copy == "":
				says = i18n.T("没有采用的那份在版本历史里")
			}
			m.settled(a.conflictsLeft(mergeCloud))
			a.gitToast(fmt.Sprintf(i18n.T("「%s」已合并并保存"), gitFileName(rel)), says, "", nil)
			a.onDocumentSaved(sp.ID)
			m.told()
		}
	})
}

var errNoDatabase = errors.New("no database that this ArcMD reads")

// keepAsDeleted puts text among the deleted files, as if the file rel of the
// space had held it.
func keepAsDeleted(bin trashbin.Bin, spaceID, space, rel, text string) error {
	root, err := os.MkdirTemp("", "arcmd-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err = os.MkdirAll(filepath.Dir(full), 0o700); err == nil {
		err = os.WriteFile(full, []byte(text), 0o600)
	}
	if err == nil {
		_, err = bin.AddFile(spaceID, space, root, rel, time.Now())
	}
	return err
}

// replaceBy has the file rel of the folder root hold what the cloud has. keep
// copies what it held first.
func replaceBy(root, rel string, cloud persistedConflict, keep func(rel string) error) (err error) {
	defer fsutil.Exclusive()()
	text := cloud.RemoteText
	if copy := cloud.ConflictCopyPath; copy != "" {
		text, err = vault.Read(root, copy)
	}
	if err == nil && vault.IsDatabase(rel) {
		if _, bad := database.DecodeDatabaseMarkdown(text); bad != nil {
			err = errNoDatabase
		}
	}
	if err == nil {
		err = keep(rel)
	}
	if err == nil {
		err = vault.Write(root, rel, text)
	}
	return err
}
