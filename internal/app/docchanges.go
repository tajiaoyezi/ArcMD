package app

import (
	"bytes"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/merge"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo/ui"
)

// docReview shows what changed about a file: since the last commit, in one
// commit, or since the last sync. It takes the place of a document's page,
// whose own editor keeps its text, its caret and its scroll in the meantime.
type docReview struct {
	a     *App
	space *space.Space
	rel   string
	cloud bool                // it is about what the cloud sync takes, and not about commits
	home  *space.Space        // the current one while it shows
	hash  string              // the commit; "" compares the last one with the file as it is
	node  spacegit.CommitNode // the commit as it was then
	by    string              // who made the commit, and when
	over  *document           // whose page it takes: the file's own, or what showed before
	mine  bool                // over is the file's own
	*fileVersions

	files  *document      // loads the pictures the folder has
	ed     *editor.Editor // shows cmp; nil shows both files side by side
	open   map[string]bool
	at     int        // the place the strip counts
	stop   int        // how much of it was seen, when it is taller than the page
	since  time.Time  // when the marks begin to show
	came   bool       // another page showed before
	seen   bool       // the first place was brought into view
	glided bool       // the page went to the first place by itself
	gen    int        // grows as the page is put together again
	nth    int        // which of the app's readings it shows
	next   *docReview // took its place when the file was read again
}

// fileVersions is a file before and after, and what to show of the two.
type fileVersions struct {
	before, after   []byte
	existed, exists bool
	here            bool // the folder has the file, whatever the versions say
	added, removed  int
	base            versionBase
	lost            bool  // what the file was is not kept
	size            int64 // but how long it was

	git      *spacegit.Versions
	old, new *model.Document    // the versions of a document
	cmp      *editor.Comparison // of a document or another text
	unfolded map[string]bool    // the rows of cmp that show what they stood for
	oldOnly  map[string]bool    // the pictures only the old version shows
	pictures map[versionPicture]editor.ImageResource
	boards   map[versionPicture]versionBoard
	err      error
}

// versionBoard is a whiteboard in the text, as the old or the new version has
// it.
type versionBoard struct {
	scene *whiteboard.Scene
	rev   uint64
	err   error
}

// versionBase is where the old version of a file is from.
type versionBase uint8

const (
	sinceCommit  versionBase = iota
	sinceSync                // the last sync
	sinceVersion             // the space's older versions
)

// versionPicture is a picture as the old or the new version has it.
type versionPicture struct {
	url string
	old bool
}

// maxReviewedText is how long a text may be to be compared line by line.
const maxReviewedText = 2 << 20

// readVersions reads the file rel before and after the commit hash, or in the
// last commit and as it is, and puts the two on one page. It runs in the
// background, so sp is a copy. unsaved is what an open document has that the
// folder does not.
func readVersions(sp space.Space, hash, rel string, unsaved []byte, open map[string]bool) *fileVersions {
	v := &fileVersions{pictures: map[versionPicture]editor.ImageResource{}, boards: map[versionPicture]versionBoard{}}
	if v.git, v.err = spacegit.OpenVersions(sp.Root, hash); v.err != nil {
		return v
	}
	if v.before, v.existed, v.err = v.git.Old(rel); v.err != nil {
		return v
	}
	if v.after, v.exists, v.err = v.git.New(rel); v.err != nil {
		return v
	}
	if unsaved != nil && v.exists {
		v.after = unsaved
	}
	if full, err := vault.Resolve(sp.Root, rel); err == nil {
		info, err := os.Stat(full)
		v.here = err == nil && info.Mode().IsRegular()
	}
	v.pair(sp, rel, hash == "", open)
	return v
}

// pair puts the two versions on one page, or finds what to show side by side.
// working says that the new one is the file as it is.
func (v *fileVersions) pair(sp space.Space, rel string, working bool, open map[string]bool) {
	v.size = int64(len(v.before))
	switch {
	case v.lost, vault.IsWhiteboard(rel), isDisplayImageExt(rel), !isReviewedText(v.before), !isReviewedText(v.after):
		if v.existed && !v.lost {
			v.pictures[versionPicture{old: true}] = versionImage(rel, v.before)
		}
		if v.exists {
			v.pictures[versionPicture{}] = versionImage(rel, v.after)
		}
		return
	case mergesText(rel):
		v.old, v.new = readVersion(rel, v.before, v.existed), readVersion(rel, v.after, v.exists)
	}
	d := merge.UnifiedDiff(string(v.before), string(v.after), 0)
	v.added, v.removed = d.Added, d.Removed
	v.compare(rel, open)
	v.readPictures(sp, rel, working)
}

// fileVersions reads the file rel as the last sync left it, or as an older
// version has it, and as it is, and puts the two on one page. It runs in the
// background.
func (r *cloudRoot) fileVersions(rel string, open map[string]bool) *fileVersions {
	v := &fileVersions{base: sinceVersion, pictures: map[versionPicture]editor.ImageResource{}, boards: map[versionPicture]versionBoard{}}
	last, synced := r.baseline()
	var old string
	if synced {
		v.base = sinceSync
		var was persistedBaselineRow
		if was, v.existed = last.Files[rel]; v.existed {
			old, synced = lastSynced(r.stateDir, r.ID, rel, was)
			v.lost = !synced
		}
	} else {
		old, v.existed = openedVersion(r.versions, rel)
	}
	v.before = []byte(old)
	full, err := resolveFile(&r.Space, rel)
	if err != nil {
		v.err = err
		return v
	}
	if info, err := os.Stat(full); err == nil && info.Mode().IsRegular() {
		v.here, v.exists = true, true
		if v.after, v.err = os.ReadFile(full); v.err != nil {
			return v
		}
		if text, ok := r.unsaved[rel]; ok {
			v.after = text
		}
		if v.lost && textSum(string(v.after)) == last.Files[rel].LocalSHA256 {
			v.before, v.lost = v.after, false // it is what the sync took
		}
	}
	v.pair(r.Space, rel, true, open)
	if v.lost {
		v.size = last.Files[rel].LocalSize
	}
	return v
}

func isArcmdFile(rel string) bool { return strings.EqualFold(path.Ext(rel), ".arcmd") }

func isReviewedText(data []byte) bool {
	return len(data) <= maxReviewedText && bytes.IndexByte(data, 0) < 0 && utf8.Valid(data)
}

// readVersion is a version of a document, nil when there is none.
func readVersion(rel string, data []byte, exists bool) *model.Document {
	if !exists {
		return nil
	}
	if isArcmdFile(rel) {
		if doc, err := model.Decode(string(data)); err == nil {
			return doc
		}
	}
	return editor.ImportMarkdown(string(data))
}

// compare puts the versions on one page. open has the rows that show what
// they stood for.
func (v *fileVersions) compare(rel string, open map[string]bool) {
	v.unfolded = maps.Clone(open)
	o := editor.CompareOptions{Open: v.unfolded}
	if v.cmp != nil {
		v.cmp = v.cmp.With(o)
		return
	}
	if v.old != nil || v.new != nil {
		v.cmp = editor.Compare(v.old, v.new, o)
		return
	}
	before, after := string(v.before), string(v.after)
	if vault.IsDatabase(rel) {
		from, to := readableLinks(before), readableLinks(after)
		if d := merge.UnifiedDiff(from, to, 0); d.Added == v.added && d.Removed == v.removed {
			before, after = from, to
		}
	}
	v.cmp = editor.CompareLines(before, after, path.Base(rel), o)
}

var escapedText = regexp.MustCompile(`(?:%[89A-Fa-f][0-9A-Fa-f])+`)

// readableLinks shows the links of text as their files are named. The table of
// a database has every character outside ASCII escaped in them.
func readableLinks(text string) string {
	return escapedText.ReplaceAllStringFunc(text, func(escaped string) string {
		name, err := url.PathUnescape(escaped)
		if err != nil || !utf8.ValidString(name) || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
			return escaped
		}
		return name
	})
}

// readPictures finds the pictures only the old version shows, and reads those
// that show at once. The folder has the ones of the file as it is.
func (v *fileVersions) readPictures(sp space.Space, rel string, working bool) {
	v.oldOnly = map[string]bool{}
	if v.old != nil {
		eachPicture(v.old.Blocks, func(url string) { v.oldOnly[url] = true })
	}
	if v.new != nil {
		eachPicture(v.new.Blocks, func(url string) { delete(v.oldOnly, url) })
	}
	want := func(url string, old bool) {
		key := versionPicture{url, old}
		if _, ok := v.pictures[key]; !ok && !isRemoteImageURL(url) {
			v.pictures[key] = v.readPicture(sp, rel, url, old)
			if vault.IsWhiteboard(unescapeImagePath(url)) {
				v.boards[key] = v.readBoard(sp, rel, url, old)
			}
		}
	}
	eachPicture(v.cmp.Doc.Blocks, func(url string) {
		if old := v.oldOnly[url]; old || !working {
			want(url, old)
		}
	})
	for _, slot := range v.cmp.Slots {
		if slot.New != nil && slot.New.Kind == "image" {
			want(slot.Old.URL, true)
			want(slot.New.URL, false)
		}
	}
}

func eachPicture(blocks []*model.Block, do func(url string)) {
	for _, b := range blocks {
		if b.Kind == "image" && b.URL != "" {
			do(b.URL)
		}
		for _, r := range b.Runs {
			if r.Image.URL != "" {
				do(r.Image.URL)
			}
		}
		eachPicture(b.Children, do)
	}
}

// readPicture reads the picture at url as the old or the new version has it.
func (v *fileVersions) readPicture(sp space.Space, rel, url string, old bool) editor.ImageResource {
	full, err := resolveDisplayImage(&sp, rel, url)
	if err != nil {
		return editor.ImageResource{Problem: editor.ImageInvalid}
	}
	if data, ok := v.readEmbedded(sp, full, old); ok {
		return versionImage(full, data)
	}
	return decodeLocalImageSync(full) // not in the repository
}

// readBoard does the same with a whiteboard.
func (v *fileVersions) readBoard(sp space.Space, rel, url string, old bool) versionBoard {
	full, err := resolveDisplayImage(&sp, rel, unescapeImagePath(url))
	if err != nil {
		return versionBoard{err: err}
	}
	data, ok := v.readEmbedded(sp, full, old)
	if !ok {
		if data, err = os.ReadFile(full); errors.Is(err, os.ErrNotExist) {
			err = errors.New(i18n.T("这个路径下没有文件。"))
		}
		if err != nil {
			return versionBoard{err: err}
		}
	}
	scene, err := whiteboard.Decode(string(data))
	sum := fnv.New64a()
	_, _ = sum.Write(data)
	return versionBoard{scene, sum.Sum64(), err}
}

// readEmbedded is what the old or the new version has of the file at full. It
// reports false for a file that is not in the repository.
func (v *fileVersions) readEmbedded(sp space.Space, full string, old bool) ([]byte, bool) {
	in, err := filepath.Rel(sp.Root, full)
	if v.git == nil || err != nil || !filepath.IsLocal(in) {
		return nil, false
	}
	read := v.git.New
	if old {
		read = v.git.Old
	}
	data, ok, err := read(in)
	return data, ok && err == nil
}

// versionImage is the picture in the file rel, a whiteboard's drawing too.
func versionImage(rel string, data []byte) editor.ImageResource {
	if vault.IsWhiteboard(rel) && !vault.IsWhiteboardSVG(rel) {
		scene, err := whiteboard.Decode(string(data))
		if err == nil {
			var svg string
			if svg, err = encodeWhiteboardFile("board"+vault.ExtWhiteboard, scene); err == nil {
				data = []byte(svg)
			}
		}
		if err != nil {
			return editor.ImageResource{Problem: editor.ImageUnsupported, Local: true}
		}
	}
	return decodeImageBytes(data, true)
}

// gitReview shows what changed about the file rel since the last commit, or
// in the commit hash.
func (a *App) gitReview(rel, hash string) {
	sp := a.gitSpace()
	if sp == nil {
		return
	}
	r := &docReview{a: a, space: sp, rel: rel, hash: hash, open: map[string]bool{}}
	if n := a.gitPanel.node(hash); n != nil {
		r.node = *n
		r.by = n.Author + " · " + gitWhen(n.When, a.gitNow())
	}
	a.startReview(r)
}

// cloudReview shows what changed about a file since the last sync, or without
// one since an older version. That of another space shows in this one.
func (a *App) cloudReview(id, rel string) {
	if sp := a.state.Get(id); sp != nil {
		a.startReview(&docReview{a: a, space: sp, rel: rel, cloud: true, open: map[string]bool{}})
	}
}

// forgotten reports whether v are those of the document rel, and nobody knows
// any more what it was at the last sync.
func (v *fileVersions) forgotten(rel string) bool {
	return v.lost && v.exists && isReviewedText(v.after) && vault.IsDocument(rel)
}

func (a *App) startReview(r *docReview) {
	sp, rel := r.space, r.rel
	a.reviewAsked++
	asked := a.reviewAsked
	r.read(func(v *fileVersions, nth int) {
		if asked != a.reviewAsked {
			return // the user has gone elsewhere since
		}
		if v.err != nil {
			a.notify("无法读取差异：%v", v.err)
			return
		}
		if v.forgotten(rel) {
			a.openAnywhere(sp.ID, rel)
			a.notify("没有保留上次同步时的内容，看不到改了哪里。")
			return
		}
		r.fileVersions, r.nth = v, nth
		here := sp == a.state.ActiveSpace() || a.doc != nil && a.doc.space == sp && a.doc.rel == rel
		if v.here && here && vault.IsDocument(rel) {
			was := a.doc
			a.openIn(sp, rel, func(d *document) { r.cover(d, d != was) })
			return
		}
		a.closeWhatsNew()
		r.cover(a.pageInFront(), true)
	})
}

// cover shows the review in the place of the page of d. A conflict that shows
// there waits until the user goes on with it.
func (r *docReview) cover(d *document, came bool) {
	if m := r.a.openMerge(d); m != nil {
		m.close()
		came = true
	}
	r.show(d, came)
	if r.nth <= r.a.reviewsOld {
		r.a.refreshReviews(r.cloud) // this one was still being read then
	}
}

// read reads the versions in the background and gives them to done, with the
// number of this reading.
func (r *docReview) read(done func(v *fileVersions, nth int)) {
	r.a.reviewReads++
	nth := r.a.reviewReads
	rel, open := r.rel, maps.Clone(r.open)
	if r.cloud {
		root := r.a.cloudRoot(r.space)
		r.a.inBackground(func() func() {
			v := root.fileVersions(rel, open)
			return func() {
				done(v, nth)
				r.a.modelChanged()
			}
		})
		return
	}
	sp, hash := *r.space, r.hash
	var unsaved []byte
	if hash == "" {
		unsaved = r.a.unsavedFile(r.space, rel)
	}
	gitDo(r.a, func() *fileVersions { return readVersions(sp, hash, rel, unsaved, open) }, func(v *fileVersions) { done(v, nth) })
}

// unsavedFile is what the file rel would be if its open document were saved
// now, nil when that is what it is.
func (a *App) unsavedFile(sp *space.Space, rel string) []byte {
	d := a.residentDocument(sp.ID, rel)
	if d == nil || d.loadErr != nil || !d.hasUnsavedChanges() || d.isPDF() || d.isBook() || d.isMDZ() {
		return nil
	}
	if !d.isArcmd() {
		return []byte(d.text())
	}
	doc := d.ed.Committed()
	if d.source {
		doc = editor.ImportMarkdown(d.text())
	}
	text, err := doc.EncodeFile()
	if err != nil {
		return nil
	}
	return []byte(text)
}

// show puts the review in the place of the page of d, or without one of the
// space's home.
func (r *docReview) show(d *document, came bool) {
	a := r.a
	r.over, r.came, r.home = d, came, a.state.ActiveSpace()
	r.mine = r.own()
	r.files = &document{space: r.space, rel: r.rel, onImageChange: func() {
		if r.ed != nil {
			r.ed.InvalidateImage("")
		}
	}}
	if r.cmp != nil {
		r.ed = editor.FromOwnedDocument(r.cmp.Doc)
		r.ed.SetReadOnly(true)
	}
	if a.mainCtx != nil {
		// The marks come once the page is there.
		wait := 30 * time.Millisecond
		if came {
			wait = 170 * time.Millisecond
		}
		r.since = a.mainCtx.Now().Add(wait)
	}
	a.setReview(d, r)
}

// shownReview is the review that shows in the place of the page of d. A
// document the user has to decide about shows itself and not what changed
// about it.
func (d *document) shownReview() *docReview {
	if d == nil || d.review != nil && d.review.mine && (d.conflict || d.missing) {
		return nil
	}
	return d.review
}

// reviewFor is the review that shows in the place of the page of d, or
// without a document of the space's home.
func (a *App) reviewFor(d *document) *docReview {
	if d != nil {
		return d.shownReview()
	}
	if r := a.homeReview; r != nil && r.home == a.state.ActiveSpace() {
		return r
	}
	return nil
}

func (a *App) setReview(d *document, r *docReview) {
	if d != nil {
		d.review = r
	} else {
		a.homeReview = r
	}
	a.modelChanged()
}

// own reports whether the review is about the document whose page it takes.
func (r *docReview) own() bool {
	return r.over != nil && r.over.space == r.space && r.over.rel == r.rel
}

// pageShows reports whether the page is that of the document rel of a space,
// and not of the release notes or of what changed about another file.
func (a *App) pageShows(space, rel string) bool {
	d := a.doc
	if d == nil || a.updates.whatsNewOpen || d.space.ID != space || d.rel != rel {
		return false
	}
	c := a.coverFor(d)
	return c == nil || c.own()
}

// reviewing reports whether the page shows what changed about the file rel:
// since the last commit, or in the commit hash.
func (a *App) reviewing(rel, hash string) bool {
	r := a.reviewFor(a.doc)
	return r != nil && !r.cloud && r.space == a.gitSpace() && r.rel == rel && r.hash == hash
}

// cloudReviewing reports whether the page shows what changed about a file
// since the last sync.
func (a *App) cloudReviewing(id, rel string) bool {
	r := a.reviewFor(a.doc)
	return r != nil && r.cloud && r.space.ID == id && r.rel == rel
}

// writes reports whether the review leads back to a page the user writes on.
func (r *docReview) writes() bool {
	return r.own() && !r.over.isPDF() && !r.over.isBook() && !r.over.isMDZ()
}

func (r *docReview) strip() docStrip {
	st := docStrip{added: r.added, removed: r.removed}
	leave := stripButton{do: stripDoBack, label: i18n.T("返回编辑")}
	if !r.writes() {
		leave.label = i18n.T("关闭")
	}
	st.buttons[0] = leave
	doc := vault.IsDocument(r.rel)
	switch {
	case r.hash != "":
		st.icon, st.text = iconHistory, r.by
		if r.canRewind() {
			st.buttons[1] = stripButton{do: stripDoRewind, label: i18n.T("回到这个版本"), primary: true}
		}
	case !r.existed:
		st.tone, st.icon, st.added = stripOK, iconFilePlus, 0
		switch {
		case r.cloud && doc:
			st.text = i18n.T("新建的文档，还没有上传")
		case r.cloud:
			st.text = i18n.T("新加的文件，还没有上传")
		case doc:
			st.text = i18n.T("新建的文档，还没有提交")
		default:
			st.text = i18n.T("新加的文件，还没有提交")
		}
	case !r.exists:
		st.tone, st.icon, st.removed = stripGone, iconTrash, 0
		st.text = i18n.T("已经删除，提交以后其他人那里也会删除")
		if r.cloud {
			st.text = i18n.T("已经在本机删除，下次同步时云端也会删除")
		}
	default:
		st.text = i18n.T([...]string{sinceCommit: "和上次提交相比", sinceSync: "和上次同步时相比", sinceVersion: "和版本历史里的旧版本相比"}[r.base])
	}
	if r.cmp == nil || !r.existed || !r.exists {
		return st
	}
	if n := len(r.cmp.Places); n > 0 {
		st.steps, st.place = true, fmt.Sprintf(i18n.T("第 %d 处，共 %d 处"), r.at+1, n)
	} else {
		st.place = i18n.T("正文内容没有变化")
	}
	return st
}

// commit is the commit of r as it stands now. The list may not reach back to
// it any more.
func (r *docReview) commit() spacegit.CommitNode {
	if n := r.a.gitPanel.node(r.hash); n != nil {
		return *n
	}
	return r.node
}

// canRewind reports whether the space can go back to the commit of r.
func (r *docReview) canRewind() bool {
	p, n := &r.a.gitPanel, r.commit()
	return n.Reachable && n.Hash != p.snap.HeadHash && p.snap.PendingMerge == nil && r.a.gitSpace() == r.space
}

func (r *docReview) do(what string, from ui.Element) {
	switch what {
	case stripDoBack:
		r.leave()
	case stripDoPrev:
		r.step(-1)
	case stripDoNext:
		r.step(1)
	case stripDoRewind:
		r.rewind(from)
	}
}

// rewind goes back to the commit of r. The panel may have to ask first, at
// the button from when it is there beside it.
func (r *docReview) rewind(from ui.Element) {
	a := r.a
	if a.gitPanel.open && !a.focus && !a.library.open && !a.inWindow(r.over) {
		a.gitRewindTo(r.commit(), from)
		return
	}
	if a.win != nil && a.inWindow(r.over) {
		a.win.Focus()
	}
	a.gitCommand(func() { a.gitRewindTo(r.commit(), ui.Element{}) })
}

// step goes to the next place, or with -1 to the one before, around the ends.
func (r *docReview) step(by int) {
	if r.cmp == nil || len(r.cmp.Places) == 0 {
		return
	}
	n := len(r.cmp.Places)
	if stop := r.stop + by; stop >= 0 && stop < r.ed.PlaceStops(r.cmp.Places[r.at]) {
		r.stop = stop
	} else {
		r.at, r.stop = (r.at+by+n)%n, 0
		if by < 0 {
			r.stop = r.ed.PlaceStops(r.cmp.Places[r.at]) - 1
		}
	}
	to := r.cmp.Places[r.at]
	to.Stop = r.stop
	r.ed.GlideToPlace(to)
	r.ed.FlashPlace(to)
	r.a.modelChanged()
}

// leave gives the page back to its document. When the user went somewhere in
// the review, the document shows the same there.
func (r *docReview) leave() {
	d := r.over
	if r.own() && r.moved() {
		if id, y := r.passage(); id != "" {
			d.ed.LocateAnchorAt(editor.SourceAnchor{BlockID: id}, 0, y, false)
		}
	}
	r.a.setReview(d, nil)
}

// moved reports whether the user went anywhere in the review.
func (r *docReview) moved() bool {
	if r.ed == nil {
		return false
	}
	y := r.ed.Scroll.Y()
	if y != 0 && r.glided && r.at == 0 && len(r.cmp.Places) > 0 {
		to, _ := r.ed.PlaceScroll(r.cmp.Places[0])
		return y != to
	}
	return y != 0
}

// leaveCover has the page of d show the document again.
func (a *App) leaveCover(d *document) {
	if c := a.coverFor(d); c != nil {
		c.leave()
	}
}

// stepPlace goes to the next place that changed on the page of d, or that the
// user has to decide about.
func (a *App) stepPlace(d *document, by int) {
	if c := a.coverFor(d); c != nil {
		c.step(by)
	}
}

func (r *docReview) menu(string, *editor.PopupMenu) {}

func (r *docReview) file() (*space.Space, string) { return r.space, r.rel }

func (r *docReview) pageEditor() *editor.Editor { return r.ed }

func (r *docReview) editors() []*editor.Editor {
	if r.ed == nil {
		return nil
	}
	return []*editor.Editor{r.ed}
}

// commands lists in the command bar what a page of changes can do.
func (r *docReview) commands(cmd func(title, hint string, run func())) {
	a := r.a
	if r.cmp != nil && len(r.cmp.Places) > 0 {
		cmd(i18n.T("上一处改动"), a.keyLabel("change-prev"), func() { r.step(-1) })
		cmd(i18n.T("下一处改动"), a.keyLabel("change-next"), func() { r.step(1) })
	}
	if r.ed != nil {
		cmd(i18n.T("查找"), a.keyLabel("find"), func() { r.ed.OpenFind(false) })
	}
	leave := i18n.T("关闭这一页")
	if r.writes() {
		leave = i18n.T("返回编辑")
	}
	cmd(leave, "Esc", r.leave)
}

// closeReviews has every page about the commits of the space sp show its
// document again.
func (a *App) closeReviews(sp *space.Space) {
	for _, d := range append(a.residentDocuments(), nil) {
		if r := a.reviewFor(d); r != nil && !r.cloud && r.space == sp {
			r.leave()
		}
	}
}

// passage is the block of the document that stands topmost in the review, the
// place gone to first, and how far down it stands.
func (r *docReview) passage() (string, float32) {
	if r.new == nil || r.over.ed == nil {
		return "", 0
	}
	at := func(id string) (string, float32) {
		var i int
		if n, _ := fmt.Sscanf(id, "n%d", &i); n != 1 || i >= len(r.new.Blocks) {
			return "", 0
		}
		y, h, view, ok := r.ed.PlaceView(editor.Place{Blocks: []string{id}})
		if !ok || y+h <= 0 || y >= view {
			return "", 0
		}
		return sameBlock(r.over.ed.Doc.Blocks, i, r.new.Blocks[i].Text()), max(0, y)
	}
	if len(r.cmp.Places) > 0 {
		for _, id := range r.cmp.Places[r.at].Blocks {
			if live, y := at(id); live != "" {
				return live, y
			}
		}
	}
	for _, b := range r.cmp.Doc.Blocks {
		if live, y := at(b.ID); live != "" {
			return live, y
		}
	}
	return "", 0
}

// sameBlock is the block with text nearest to where it was among blocks.
func sameBlock(blocks []*model.Block, at int, text string) string {
	for off := range len(blocks) + at {
		for _, i := range [2]int{at + off, at - off} {
			if i >= 0 && i < len(blocks) && blocks[i].Text() == text {
				return blocks[i].ID
			}
		}
	}
	return ""
}

// unfold shows what the row key stands for.
func (r *docReview) unfold(key string) {
	r.open[key] = true
	r.unfoldAll()
	r.a.modelChanged()
}

// unfoldAll has the page show what every row stands for that the user opened.
func (r *docReview) unfoldAll() {
	r.compare(r.rel, r.open)
	r.ed.SetReadOnly(false)
	r.ed.Engine.ReplaceDocument(r.cmp.Doc)
	r.ed.SetReadOnly(true)
	r.since = time.Time{}
	r.at, r.stop = min(r.at, max(0, len(r.cmp.Places)-1)), 0
	r.gen++
}

// translateReviews has the pages of changes say in the language of now what
// changed: a comparison is made with its words.
func (a *App) translateReviews() {
	for _, r := range a.reviews() {
		if r.cmp != nil {
			r.cmp = nil
			r.unfoldAll()
		}
	}
}

// picture is a picture of the page: the folder's, or one a version has.
func (r *docReview) picture(url string, probe bool) editor.ImageResource {
	old := r.oldOnly[url]
	if isRemoteImageURL(url) || r.hash == "" && !old {
		if probe {
			return r.a.probeImageResourceFor(r.files, url)
		}
		return r.a.imageResourceFor(r.files, url)
	}
	key := versionPicture{url, old}
	if res, ok := r.pictures[key]; ok {
		return res
	}
	sp, v, post := *r.space, r.fileVersions, r.a.asyncPost()
	if post == nil {
		v.pictures[key] = v.readPicture(sp, r.rel, url, old)
		return v.pictures[key]
	}
	v.pictures[key] = editor.ImageResource{Loading: true, Local: true}
	go func() {
		res := v.readPicture(sp, r.rel, url, old)
		post(func() {
			v.pictures[key] = res
			r.ed.InvalidateImage(url)
		})
	}()
	return v.pictures[key]
}

// board is a whiteboard in the text: the folder's, or one a version has.
func (r *docReview) board(url string) (*whiteboard.Scene, uint64, error) {
	old := r.oldOnly[url]
	if r.hash == "" && !old {
		return r.a.loadWhiteboardFor(r.files, url)
	}
	key := versionPicture{url, old}
	b, ok := r.boards[key]
	if !ok {
		sp, v, post := *r.space, r.fileVersions, r.a.asyncPost()
		if post == nil {
			b = v.readBoard(sp, r.rel, url, old)
		} else {
			b.err = errors.New(i18n.T("正在读取…"))
			go func() {
				b := v.readBoard(sp, r.rel, url, old)
				post(func() {
					v.boards[key] = b
					r.ed.RefreshResources()
				})
			}()
		}
		v.boards[key] = b
	}
	return b.scene, b.rev, b.err
}

// reviews are the pages of changes there are.
func (a *App) reviews() []*docReview {
	all := []*docReview{a.homeReview}
	for _, d := range a.residentDocuments() {
		all = append(all, d.review)
	}
	return slices.DeleteFunc(all, func(r *docReview) bool { return r == nil })
}

// refreshReviews reads the files whose changes since the last commit show
// again, or those since the last sync, as after a save, a commit or a sync. A
// file without changes shows as itself.
func (a *App) refreshReviews(cloud bool) {
	a.reviewsOld = a.reviewReads
	sp, same := a.gitSpace(), spacegit.SameFile
	if cloud {
		same = bytes.Equal // the sync takes other line endings too
	}
	for _, r := range a.reviews() {
		if r.cloud != cloud || !cloud && (r.hash != "" || r.space != sp) {
			continue
		}
		if r.mine && (!r.own() || r.over.shownReview() == nil) {
			r.leave() // it has another name now, or the user has to decide about it
			continue
		}
		r.read(func(v *fileVersions, nth int) {
			// Another reading may have ended before this one, older or newer.
			now := r
			for now.next != nil {
				now = now.next
			}
			switch {
			case a.reviewFor(now.over) != now || now.nth > nth || v.err != nil:
			case !v.lost && v.existed == v.exists && same(v.before, v.after),
				v.base == sinceVersion && !v.existed: // nothing older is known by now
				now.leave()
			case v.forgotten(r.rel): // a sync was cut off
				now.leave()
				a.notify("没有保留上次同步时的内容，看不到改了哪里。")
			case v.base != now.base || v.lost != now.lost || v.existed != now.existed || v.exists != now.exists ||
				!bytes.Equal(v.before, now.before) || !bytes.Equal(v.after, now.after):
				now.replace(v, nth)
			default:
				now.nth = nth
			}
		})
	}
}

// replace shows v where r showed what the file was a moment ago.
func (r *docReview) replace(v *fileVersions, nth int) {
	next := &docReview{a: r.a, space: r.space, rel: r.rel, cloud: r.cloud, open: r.open, fileVersions: v, seen: true, nth: nth}
	r.next = next
	next.show(r.over, false)
	if next.since = (time.Time{}); v.cmp != nil && !maps.Equal(v.unfolded, r.open) {
		next.unfoldAll() // the user opened a row while the file was read
	}
	if v.cmp != nil {
		next.at = min(r.at, max(0, len(v.cmp.Places)-1))
		if r.ed != nil {
			next.ed.SetScrollYImmediate(r.ed.Scroll.Y())
			next.glided = r.glided
		}
	}
}
