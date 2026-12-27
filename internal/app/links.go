package app

import (
	"cmp"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Ciao1019/ArcMD/internal/cards"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/fuzzy"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/search"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/wiki"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Links between documents are [[Name]] in their text (package wiki): ⌘-click
// opens a resolved page, or creates a missing bare name. Typing [[
// offers the documents; below each document are the ones linking to it;
// renaming a document renames the links to it.

func (a *App) spacesActiveFirst() []*space.Space {
	active := a.state.ActiveSpace()
	order := slices.Clone(a.state.Spaces)
	slices.SortStableFunc(order, func(x, y *space.Space) int {
		return b2i(y == active) - b2i(x == active)
	})
	return order
}

// eachDoc calls fn with every document of every space, the active space's
// first, until fn returns false.
func (a *App) eachDoc(fn func(sp *space.Space, n *vault.Node) bool) {
	active := a.state.ActiveSpace()
	for _, sp := range a.spacesActiveFirst() {
		var nodes []*vault.Node
		if sp == active {
			nodes = a.tree
		} else {
			nodes, _ = a.treeOf(sp)
		}
		if !visitDocNodes(nodes, func(n *vault.Node) bool { return fn(sp, n) }) {
			return
		}
	}
}

func visitDocNodes(nodes []*vault.Node, visit func(*vault.Node) bool) bool {
	for _, n := range nodes {
		if n.Dir {
			if !visitDocNodes(n.Children, visit) {
				return false
			}
		} else if !visit(n) {
			return false
		}
	}
	return true
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// findNamed resolves relative to the document's own space, even when a
// favorite is displayed in another space. Other spaces keep their saved order.
func (a *App) findNamed(name string) (*space.Space, string, bool) {
	if a.doc != nil {
		return a.findWiki(a.doc.space.ID, a.doc.rel, name)
	}
	return a.findNamedFrom(a.state.ActiveSpace().ID, name)
}

func (a *App) findNamedFrom(id, name string) (*space.Space, string, bool) {
	return a.findWiki(id, "", name)
}

func (a *App) wikiCandidates(name string) []wiki.Page {
	base := path.Base(strings.TrimSpace(name))
	var pages []wiki.Page
	for _, sp := range a.state.Spaces {
		nodes, _ := a.treeOf(sp)
		visitDocNodes(nodes, func(n *vault.Node) bool {
			if wiki.Same(n.Title(), base) || wiki.Same(path.Base(n.Path), base) {
				pages = append(pages, wiki.Page{Space: sp.ID, Path: n.Path, Title: n.Title()})
			}
			return true
		})
	}
	return pages
}

func (a *App) findWiki(id, sourcePath, name string) (*space.Space, string, bool) {
	p, ok := wiki.Resolve(a.wikiCandidates(name), id, sourcePath, name)
	if !ok {
		return nil, "", false
	}
	return a.state.Get(p.Space), p.Path, true
}

// renameSources captures resolution before the file name changes. Identical
// labels in another space must keep referring to that space's own document.
func (a *App) renameSources(sp *space.Space, rel string) map[string]bool {
	allowed := map[string]bool{}
	for _, source := range a.state.Spaces {
		target, file, ok := a.findNamedFrom(source.ID, vault.Title(rel))
		allowed[source.ID] = ok && target == sp && file == rel
	}
	return allowed
}

// Only a bare link can create a document. A missing path must never be
// sanitized into an unrelated filename beside the current document.
func (a *App) openWiki(name string) {
	if sp, rel, ok := a.findNamed(name); ok {
		a.openAnywhere(sp.ID, rel)
		return
	}
	if strings.ContainsAny(name, `/\`) {
		a.notify("找不到文档「%s」。", name)
		return
	}
	a.newDocNamed(a.currentDir(), name)
}

// newDocNamed makes a document titled name in the folder dir of the active
// space and opens it, its title written.
func (a *App) newDocNamed(dir, name string) {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() || !a.confirmNavigation(func() { a.newDocNamed(dir, name) }) {
		return
	}
	doc := model.New()
	title := model.NewBlock("heading", strings.TrimSpace(name))
	title.Level = 1
	doc.Blocks = []*model.Block{title, model.NewBlock("paragraph", "")}
	err := doc.Validate()
	if err == nil {
		text := a.exportNewMarkdown(doc)
		var rel string
		if rel, err = vault.CreateFile(sp.Root, dir, name, ".md", text); err == nil {
			a.refreshTree()
			a.open(rel)
			if a.doc != nil && a.doc.rel == rel {
				a.doc.ensureBodyParagraph()
				end := a.doc.ed.Len()
				a.doc.ed.SetSelection(end, end)
				a.doc.ed.Focus()
			}
			return
		}
	}
	a.notify("新建「%s」失败。%v", name, err)
}

// wikiSuggest lists the documents whose names match what is typed of a
// [[link]], the best first.
func (a *App) wikiSuggest(typed string) []editor.WikiItem {
	return a.wikiSuggestFor(a.doc, typed)
}

func (a *App) wikiSuggestFor(d *document, typed string) []editor.WikiItem {
	type scored struct {
		page      wiki.Page
		spaceName string
		score     int
	}
	sourceID, sourcePath := a.state.ActiveSpace().ID, ""
	if d != nil {
		sourceID, sourcePath = d.space.ID, d.rel
	}
	var out []scored
	var exactCandidates []wiki.Page
	groups := map[string][]wiki.Page{}
	priority := map[string]int{}
	for i, sp := range a.state.Spaces {
		priority[sp.ID] = i
	}
	priority[sourceID] = -1
	byPath := strings.Contains(typed, "/")
	base := path.Base(typed)
	query := strings.TrimPrefix(typed, "/")
	if strings.HasPrefix(typed, "//") {
		query = typed
	}
	if strings.HasPrefix(typed, "./") || strings.HasPrefix(typed, "../") {
		query = path.Join(path.Dir(sourcePath), typed)
	}
	a.eachDoc(func(sp *space.Space, n *vault.Node) bool {
		p := wiki.Page{Space: sp.ID, Path: n.Path, Title: n.Title()}
		score := 0
		subject := p.Title
		switch {
		case strings.HasPrefix(typed, "//"):
			subject = "//" + p.Space + "/" + p.Path
		case byPath || wiki.Same(typed, path.Base(p.Path)):
			subject = p.Path
		}
		if query != "" {
			var ok bool
			score, ok = fuzzy.Score(query, subject)
			if !ok {
				return true
			}
		}
		if (byPath && wiki.Same(base, p.Title)) || wiki.Same(base, path.Base(p.Path)) {
			exactCandidates = append(exactCandidates, p)
		}
		key := wiki.Key(p.Title)
		groups[key] = append(groups[key], p)
		if typed == "" && p.Space == sourceID && p.Path == sourcePath {
			return true
		}
		out = append(out, scored{p, sp.Name, score})
		return true
	})
	exact, _ := wiki.Resolve(exactCandidates, sourceID, sourcePath, typed)
	slices.SortStableFunc(out, func(x, y scored) int {
		if d := b2i(y.page == exact) - b2i(x.page == exact); d != 0 {
			return d
		}
		if x.score != y.score {
			return y.score - x.score
		}
		if x.page.Space == y.page.Space {
			return strings.Compare(x.page.Path, y.page.Path)
		}
		return priority[x.page.Space] - priority[y.page.Space]
	})
	items := make([]editor.WikiItem, 0, 8)
	for _, s := range out[:min(len(out), 8)] {
		p := s.page
		item := editor.WikiItem{Name: p.Title, Hint: s.spaceName}
		if dir := path.Dir(p.Path); dir != "." {
			item.Hint += " / " + dir
		}
		group := groups[wiki.Key(p.Title)]
		if len(group) > 1 || byPath || wiki.Same(typed, path.Base(p.Path)) {
			item.Target = p.Reference(group, sourceID, sourcePath)
			if p == exact {
				item.Target = typed
			}
			if slices.ContainsFunc(group, func(other wiki.Page) bool {
				return other != p && other.Space == p.Space && wiki.Same(other.Stem(), p.Stem())
			}) {
				item.Hint += " / " + path.Base(p.Path)
			}
		}
		if p.Space == sourceID && !wiki.Holds(item.LinkTarget()) {
			item.URL = docRelativeURL(parentDir(sourcePath), p.Path)
		}
		items = append(items, item)
	}
	return items
}

// openTag shows the documents of a #tag in the command bar.
func (a *App) openTag(tag string) {
	a.openPalette()
	if a.split != nil {
		a.palette.pane = a.split.panes[a.split.active]
	}
	a.palette.query = "#" + tag
}

// live is the open document as search sees it.
func (a *App) live() *search.Live {
	if d := a.doc; d != nil && d.loadErr == nil {
		live := d.searchLive()
		return &live
	}
	return nil
}

// tagResults are the command bar's results for a query starting with #:
// the documents of the tag typed, then the tags matching it.
func (a *App) tagResults(q string) []action {
	name := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(q), "#"))
	var out []action
	if name != "" && a.tagCount(name) > 0 {
		tag := name
		out = append(out, action{kind: i18n.T("命令"), title: i18n.T("重命名或合并标签 #") + tag + "…", run: func() { a.openTagRename(tag) }})
	}
	if name != "" {
		for _, h := range a.liveIndex().Tagged(name, nil) {
			id, rel := h.Space, h.Path
			hint := a.docHint(id, rel)
			out = append(out, action{kind: i18n.T("标签"), title: vault.Title(rel), hint: hint, doc: place{id, rel},
				snippet: h.Snippet, match: h.Match, run: func() { a.openAnywhere(id, rel) }})
		}
	}
	for _, tc := range a.liveIndex().Tags(nil) {
		if name != "" {
			if _, ok := fuzzy.Score(name, tc.Name); !ok || strings.EqualFold(tc.Name, name) {
				continue
			}
		}
		tag := tc.Name
		out = append(out, action{kind: i18n.T("标签"), title: "#" + tag, hint: fmt.Sprintf(i18n.T("%d 篇文档"), tc.Count), run: func() {
			a.clearPendingDocumentFocus()
			a.palette.open = true
			a.palette.query = "#" + tag
		}})
	}
	return out[:min(len(out), paletteLimit+searchLimit)]
}

// Footer content follows document/index revisions, not redraws or pane widths.
type pageFooterCache struct {
	ready            bool
	liveRevision     uint64
	location         place
	withoutBacklinks bool
	tags             []string
	hits             []search.Hit
}

// footerSettle is how long footers wait for typing on a long page to
// pause before they reread it: the page's tags and the live search index
// both need its whole text, which on a long page costs more than a frame.
const footerSettle = 400 * time.Millisecond

// footerLong is how many bytes of text make a page long enough for the
// footers to wait for it; a shorter page is reread at each keystroke.
const footerLong = 8 << 10

// settledFooter is footerData, except that while a long page is being
// typed in, footers keep what they last read until the typing pauses.
func (a *App) settledFooter(d *document) *pageFooterCache {
	cache := &d.footer
	if cache.ready && cache.location == (place{d.space.ID, d.rel}) {
		if wait := a.liveTyping(); wait > 0 {
			a.wakeModelAfter(wait)
			return cache
		}
	}
	return a.footerData(d)
}

// liveTyping is how long until a long page whose edits the live index
// has not read yet has gone unchanged for footerSettle; 0 when none has.
func (a *App) liveTyping() time.Duration {
	c := ui.Current()
	var wait time.Duration
	for _, d := range a.residentDocuments() {
		if d.loadErr != nil || d.isWhiteboard() || d.isDatabase() || d.isMDZ() || d.ed.ByteLen() < footerLong {
			continue
		}
		rev := d.ed.Revision()
		if rev != d.typedRev {
			typedAt := c.Now()
			if d.editInputRev == rev && !d.editInputAt.IsZero() && !d.editInputAt.After(typedAt) {
				typedAt = d.editInputAt
			}
			d.typedRev, d.typedAt = rev, typedAt
		}
		if stamp, ok := a.search.liveDocs[d]; ok && stamp.revision == rev || !ok && !d.dirty() && d.savedSeq <= a.search.indexedSeq {
			continue
		}
		wait = max(wait, footerSettle-c.Now().Sub(d.typedAt))
	}
	return wait
}

func (a *App) footerData(d *document) *pageFooterCache {
	ix := a.liveIndex()
	location := place{d.space.ID, d.rel}
	cache := &d.footer
	stale := d.savedSeq > a.search.indexedSeq
	hideBacklinks := a.prefs != nil && a.prefs.HideBacklinks
	if !cache.ready || cache.liveRevision != a.search.liveRevision || cache.location != location || cache.withoutBacklinks != hideBacklinks {
		var tags []string
		hasTags := false
		if !d.dirty() && !stale {
			tags, hasTags = ix.TagsOf(location.space, location.rel)
		}
		if !hasTags {
			text, spans := d.plainTextAndCodeSpans()
			tags = wiki.TagNamesExcluding(text, spans)
		}
		var hits []search.Hit
		if !hideBacklinks {
			hits = ix.Backlinks(d.title(), search.Live{Space: location.space, Path: location.rel}, nil)
		}
		*cache = pageFooterCache{ready: true, liveRevision: a.search.liveRevision, location: location,
			withoutBacklinks: hideBacklinks,
			tags:             tags,
			hits:             hits}
	}
	return cache
}

// pageFooter is drawn below the open document: its tags and the documents
// linking to it.
func (a *App) pageFooter() {
	a.pageFooterFor(a.doc)
}

func (a *App) pageFooterFor(d *document) {
	if d == nil || d.isWhiteboard() || d.isDatabase() {
		return
	}

	type footer struct {
		rev                      uint64
		location                 place
		blank, dark, noBacklinks bool
		shade                    shade
	}
	ui.DynamicOn(func() footer {
		a.watchModel()
		data := a.settledFooter(d)
		return footer{data.liveRevision, data.location, d.ed.Blank(), a.paperDarkForDoc(d), a.prefs != nil && a.prefs.HideBacklinks, a.paperShade}
	}, func(footer) { a.drawPageFooter(d) })
}

func (a *App) drawPageFooter(d *document) {
	dark := a.paperDarkForDoc(d)
	pg := pageStyle(dark)
	data := &d.footer
	tags, hits := data.tags, data.hits
	hideBacklinks := a.prefs != nil && a.prefs.HideBacklinks
	if hideBacklinks && len(tags) == 0 {
		return
	}
	if !hideBacklinks && len(hits) == 0 && len(tags) == 0 && d.ed.Blank() {
		return // a blank page shows its starter alone
	}
	ui.Column().Style(style.Gap(10)).Children(func() {
		ui.Box().Style(style.Height(1), style.Background(style.Palette.Border.Alpha(0.6)))
		if len(tags) > 0 {
			ui.Row().Key("page-tags").Style(style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
				ui.Icon(iconHash).Style(style.FontSize(14), style.TextColor(style.Palette.TextMuted))
				for _, tag := range tags {
					bs := a.tagBadgeFor(d, tag, dark)
					bg := bs.Fill
					chip := ui.ButtonBase().Key("tag:"+tag).Style(style.Height(24), style.PaddingStart(9), style.PaddingEnd(10), style.Gap(5), style.Radius(6), style.Align(style.Center), style.Cursor(style.CursorPointer)).Label(i18n.T("标签 ") + tag)
					chip.Style(style.Hover(style.Background(bs.HoverFill)))
					chip.Style(style.Background(bg))
					chip.Children(func() {
						ui.Box().Style(style.Width(6), style.Height(6)).Style(style.Radius(3), style.NoShrink(true), style.Background(bs.Dot))
						ui.Text(tag).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(bs.Text), style.SingleLine(true))
					})
					chip.OnClick(func() {
						a.activateDocument(d)
						a.openTag(tag)
					})
					a.contextMenu(chip, func(m *editor.PopupMenu) {
						menuItem(m, iconHash, i18n.T("查看使用此标签的文档")).OnClick(func() {
							a.activateDocument(d)
							a.openTag(tag)
						})
						menuItem(m, iconPencil, i18n.T("重命名或合并标签…")).OnClick(func() {
							a.openTagRename(tag)
						})
					})
				}
			})
		}
		if hideBacklinks {
			return
		}
		hideBacklinksAction := func() {
			a.toggleBacklinks()
			a.notify("已隐藏底部反向链接，可在「外观设置」或命令栏中重新开启。")
		}
		headerRow := ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Icon(iconLink).Style(style.FontSize(14), style.TextColor(style.Palette.TextMuted))
			label := i18n.T("反向链接")
			if len(hits) > 0 {
				label = fmt.Sprintf(i18n.T("反向链接 · %d"), len(hits))
			}
			ui.Text(label).Style(style.FontSize(13), style.FontWeight(500), style.TextColor(style.Palette.TextMuted), style.Grow(1))
			hideBtn := ui.ButtonBase().Key("hide-backlinks").Style(style.Width(24), style.Height(24), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer), style.Hover(style.Background(pg.Hover))).Label(i18n.T("隐藏底部反向链接")).Tooltip(i18n.T("隐藏底部反向链接"))
			hideBtn.Children(func() {
				ui.Icon(iconEyeOff).Style(style.FontSize(13.5), style.TextColor(style.Palette.TextMuted.Alpha(0.65)))
			})
			hideBtn.OnClick(hideBacklinksAction)
		})
		a.contextMenu(headerRow, func(m *editor.PopupMenu) {
			menuItem(m, iconEyeOff, i18n.T("隐藏底部反向链接")).OnClick(hideBacklinksAction)
		})
		if len(hits) == 0 {
			ui.Text(fmt.Sprintf(i18n.T("还没有文档链接到这里。在其他文档中输入 [[ 即可链接到「%s」。"), d.title())).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted.Alpha(0.8)))
			return
		}
		for _, h := range hits {
			id, rel := h.Space, h.Path
			row := ui.ButtonBase().Key("backlink:"+id+"/"+rel).Style(style.Padding(8, 10), style.Radius(8), style.Gap(4), style.Cursor(style.CursorPointer), style.Align(style.Stretch)).Label(i18n.T("打开 ") + vault.Title(rel))

			row.Style(style.Hover(style.Background(pg.Hover)))
			row.Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						fileIcon(rel, a.iconTitle(id, rel), 16)
						ui.Text(docName(vault.Title(rel))).Style(style.FontSize(14), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
						if hint := a.docHint(id, rel); hint != "" {
							ui.Text(hint).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
						}
					})
					s, m := h.Snippet, h.Match
					ui.RichText(func() {
						ui.Text(s[:m[0]])
						ui.Text(s[m[0]:m[1]]).Style(style.TextColor(style.Palette.Accent))
						ui.Text(s[m[1]:])
					}).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
				})
			})
			row.OnClick(func() {
				a.navigateInPane(d, func() { a.openAnywhere(id, rel) })
			})
		}
	})
}

// iconTitle is a document's title with its page icon before it, which
// docIcon shows in place of the letter.
func (a *App) iconTitle(spaceID, rel string) string {
	title := vault.Title(rel)
	icon := ""
	if d := a.residentDocument(spaceID, rel); d != nil && d.loadErr == nil && !d.isWhiteboard() && !d.isDatabase() {
		icon = d.ed.Doc.Icon
	} else {
		icon = a.search.index.Icon(spaceID, rel)
	}
	if icon == "" || leadingEmoji(title) != "" {
		return title
	}
	return icon + " " + title
}

// relink renames the links to the document titled from in every document
// linking to it to to, the open one through its editor, and says how many
// changed.
func (a *App) relink(from, to string, allowed map[string]bool) {
	if wiki.Same(from, to) || from == "" || to == "" {
		return
	}
	a.relinkReferences(func(file place, targets []string) ([][2]string, []ordinaryLink) {
		if allowed[file.space] && slices.ContainsFunc(targets, func(target string) bool { return wiki.Same(target, from) }) {
			return [][2]string{{from, to}}, nil
		}
		return nil, nil
	}, nil, to)
}

// relinkDoc resolves references against the tree before the move. The same
// spelling can refer to different files depending on the source directory.
// With relocated, the ordinary links in what moved follow already.
func (a *App) relinkDoc(sp *space.Space, fromRel, toRel string, titleAllowed map[string]bool, relocated bool) {
	if sp == nil || fromRel == "" || toRel == "" || fromRel == toRel {
		return
	}
	moves := vault.Moves{{From: fromRel, To: toRel}}
	moved := newMovedFiles(sp, sp.Root, sp, sp.Root, moves)
	folder := false
	if info := statBelow(sp.Root, toRel); info != nil && info.IsDir() {
		folder = allWent(sp.Root, moves)
	}
	previous := func(id, rel string) string {
		if id == sp.ID && within(rel, toRel) {
			return fromRel + rel[len(toRel):]
		}
		return rel
	}
	before, after := wiki.Catalog{}, wiki.Catalog{}
	for _, space := range a.state.Spaces {
		nodes, _ := a.treeOf(space)
		visitDocNodes(nodes, func(n *vault.Node) bool {
			old := previous(space.ID, n.Path)
			before.Add(wiki.Page{Space: space.ID, Path: old, Title: vault.Title(old)})
			after.Add(wiki.Page{Space: space.ID, Path: n.Path, Title: n.Title()})
			return true
		})
	}
	a.relinkReferences(func(file place, targets []string) (pairs [][2]string, ordinary []ordinaryLink) {
		source := previous(file.space, file.rel)
		for _, target := range targets {
			old, ok := before.Resolve(file.space, source, target)
			if !ok {
				continue
			}
			dest := old
			if old.Space == sp.ID && within(old.Path, fromRel) {
				dest.Path = toRel + old.Path[len(fromRel):]
				dest.Title = vault.Title(dest.Path)
			} else if source == file.rel {
				continue
			}
			bare := !strings.Contains(target, "/") && wiki.Same(target, old.Title)
			if bare && (!titleAllowed[file.space] || wiki.Same(old.Title, dest.Title)) {
				continue
			}
			// Keep relative paths intact when both endpoints moved together.
			resolves := func(t string) bool {
				p, ok := after.Resolve(file.space, file.rel, t)
				return ok && p == dest
			}
			if resolves(target) {
				continue
			}
			next := dest.Title
			if !bare {
				next = dest.Stem()
				if wiki.Same(path.Base(target), path.Base(old.Path)) {
					next = dest.Path
				}
				switch {
				case strings.HasPrefix(target, "//"):
					next = "//" + dest.Space + "/" + next
				case strings.HasPrefix(target, "/"):
					next = "/" + next
				case path.Dir(old.Path) == path.Dir(dest.Path):
					next = target[:len(target)-len(path.Base(target))] + path.Base(next)
				}
			}
			if !resolves(next) {
				next = dest.Reference(after.Candidates(dest.Title), file.space, file.rel)
			}
			switch {
			case wiki.Holds(next):
				pairs = append(pairs, [2]string{target, next})
			case dest.Space == file.space:
				ordinary = append(ordinary, ordinaryLink{target, dest.Title, docRelativeURL(parentDir(file.rel), dest.Path)})
			}
			// An ordinary link has no address in another space. The name stays
			// then, rather than mean another document.
		}
		return pairs, ordinary
	}, func(file place, links, images []string) (map[string]string, map[string]string) {
		source := previous(file.space, file.rel)
		if file.space != sp.ID || sp.IsExternal() || relocated && source != file.rel {
			return nil, nil
		}
		if !folder {
			// A single file that a document shows is up to relinkShown, or to
			// relinkAttachments.
			images = nil
		}
		return moved.links(source, file.rel, links), moved.images(source, file.rel, images)
	}, vault.Title(toRel))
}

// ordinaryLink is what [[name]] is to be when no [[link]] can hold the name
// that its document has now.
type ordinaryLink struct{ name, title, url string }

// ordinaryIn finds the [[names]] in text that links has ordinary ones for.
// They keep their label and their heading.
func ordinaryIn(text string, links []ordinaryLink) (found []model.ProseLink) {
	for _, l := range wiki.Links(text) {
		i := slices.IndexFunc(links, func(o ordinaryLink) bool { return wiki.Same(o.name, l.Target) })
		if i < 0 {
			continue
		}
		name, label, _ := strings.Cut(text[l.Start+2:l.End-2], "|")
		_, heading, _ := strings.Cut(name, "#")
		url := links[i].url
		if heading = strings.TrimSpace(heading); heading != "" {
			url += "#" + escapeImagePath(heading)
		}
		found = append(found, model.ProseLink{Start: l.Start, End: l.End, Text: cmp.Or(strings.TrimSpace(label), links[i].title), URL: url})
	}
	return found
}

// renameLinks gives the [[links]] of d the names in pairs, and has ordinary
// ones in place of others. It reports whether there were any.
func (d *document) renameLinks(pairs [][2]string, ordinary []ordinaryLink) bool {
	renamed := len(pairs) > 0 && d.ed.RenameInProse(func(s string) string {
		out, _ := wiki.RenameMany(s, pairs)
		return out
	})
	linked := len(ordinary) > 0 && d.ed.LinkInProse(func(s string) []model.ProseLink { return ordinaryIn(s, ordinary) })
	return renamed || linked
}

// wikiTargets are the names that the links and embeds in text give.
func wikiTargets(text string) (targets []string) {
	if !strings.Contains(text, "[[") {
		return nil
	}
	for _, l := range wiki.Links(text) {
		targets = append(targets, l.Target)
	}
	for _, e := range wiki.Embeds(text) {
		targets = append(targets, e.Target)
	}
	return targets
}

// relinkReferences changes the names that namesFor gives for those a document
// has, or has ordinary links in their place, and the addresses that urlsFor
// gives for those of its ordinary links and of its pictures. Without displayTo
// it does not tell the user.
func (a *App) relinkReferences(namesFor func(file place, targets []string) ([][2]string, []ordinaryLink), urlsFor func(file place, links, images []string) (map[string]string, map[string]string), displayTo string) {
	if namesFor == nil {
		namesFor = func(place, []string) ([][2]string, []ordinaryLink) { return nil, nil }
	}
	if urlsFor == nil {
		urlsFor = func(place, []string, []string) (map[string]string, map[string]string) { return nil, nil }
	}
	stays := func(file place, refs noteReferences) bool {
		links, images := urlsFor(file, refs.links, refs.images)
		return len(links)+len(images) == 0
	}
	keeps := func(file place, names []string) bool {
		pairs, ordinary := namesFor(file, names)
		return len(pairs)+len(ordinary) == 0
	}
	relocate := func(d *document, links, images map[string]string) {
		d.ed.RelocateLinks(links)
		if len(images) > 0 {
			validCover(d.rel, d.ed.Doc.Cover, images)
			d.ed.RelocateImages(images)
		}
	}
	changed := 0
	resident := map[place]bool{}
	for _, d := range a.residentDocuments() {
		resident[place{d.space.ID, d.rel}] = true
		if d.loadErr != nil || d.isDatabase() || d.isPDF() || d.isBook() || d.isMDZ() {
			continue
		}
		var links, images map[string]string
		if !d.isWhiteboard() && !d.ed.ReadOnly {
			has, shows := d.fileURLs()
			links, images = urlsFor(place{d.space.ID, d.rel}, has, shows)
		}
		if pairs, ordinary := namesFor(place{d.space.ID, d.rel}, wikiTargets(d.plainText())); len(pairs)+len(ordinary)+len(links)+len(images) > 0 {
			if d.isWhiteboard() {
				if !d.boardReadOnly && d.board.RewriteWikiLinkPairs(pairs) {
					changed++
				}
			} else {
				if d.sourceHasPendingEdits() {
					d.syncSourceToModel()
				}
				renamed := d.renameLinks(pairs, ordinary)
				relocate(d, links, images)
				if renamed || len(links)+len(images) > 0 {
					if d.source {
						d.refreshSourceFromModel()
					}
					changed++
				}
			}
		}
	}
	var files []place
	seenFile := map[place]bool{}
	a.eachDoc(func(sp *space.Space, n *vault.Node) bool {
		p := place{sp.ID, n.Path}
		seenFile[p] = true
		files = append(files, p)
		return true
	})
	known := map[string]map[string]noteReferences{}
	for _, sp := range a.state.Spaces {
		if sp.IsExternal() {
			continue
		}
		if docs, err := vault.ListStat(sp.Root); err == nil {
			known[sp.ID] = a.referencesOf(sp, docs)
			for _, d := range docs {
				p := place{sp.ID, d.Path}
				if !seenFile[p] {
					seenFile[p] = true
					files = append(files, p)
				}
			}
		}
	}
	var unsaved []*document
	save := func() {
		for i, err := range saveTogether(unsaved) {
			if err != nil {
				a.notify("更新 %s 的双链失败。%v", unsaved[i].rel, err)
				continue
			}
			changed++
		}
		unsaved = unsaved[:0]
	}
	for _, file := range files {
		if resident[file] || !vault.IsDocument(file.rel) || vault.IsPDF(file.rel) || vault.IsBook(file.rel) || vault.IsMDZ(file.rel) || vault.IsDatabase(file.rel) {
			continue
		}
		sp := a.state.Get(file.space)
		if sp.IsReadOnly(file.rel) {
			continue
		}
		if refs, ok := known[file.space][file.rel]; ok && keeps(file, refs.names) && stays(file, refs) {
			continue
		}
		text, err := readFile(sp, file.rel)
		if err != nil {
			continue
		}
		if !vault.IsWhiteboard(file.rel) && keeps(file, wikiTargets(text)) && stays(file, known[file.space][file.rel]) {
			continue
		}
		d := a.openDoc(sp, file.rel, text, false)
		if d.loadErr != nil {
			continue
		}
		var ok bool
		if d.isWhiteboard() {
			pairs, _ := namesFor(file, wikiTargets(d.plainText()))
			ok = d.board.RewriteWikiLinkPairs(pairs)
		} else {
			pairs, ordinary := namesFor(file, wikiTargets(text))
			links, images := urlsFor(file, d.ed.LinkURLs(), d.ed.ImageURLs())
			ok = d.renameLinks(pairs, ordinary) || len(links)+len(images) > 0
			relocate(d, links, images)
		}
		if !ok {
			continue
		}
		if unsaved = append(unsaved, d); len(unsaved) == 128 {
			save()
		}
	}
	save()

	if changed > 0 {
		a.refreshSearch()
	}
	if changed > 0 && displayTo != "" {
		a.notify("已更新 %d 篇文档中指向「%s」的链接。", changed, displayTo)
	}
}

// saveTogether saves documents that are not open anywhere, and returns an error
// for each that could not be saved. Nearly all the time goes into waiting for
// the disk, which takes many files at once: a thousand documents may link to
// one that gets another name, and the window waits.
func saveTogether(docs []*document) []error {
	errs := make([]error, len(docs))
	defer fsutil.Exclusive()()
	var wg sync.WaitGroup
	slots := make(chan struct{}, 16)
	for i, d := range docs {
		slots <- struct{}{}
		wg.Go(func() {
			d.hasTurn = true
			errs[i] = d.save()
			d.hasTurn = false
			<-slots
		})
	}
	wg.Wait()
	return errs
}

// relinkShown has the documents that show the PDF, the book or the board that
// went along moves below root name it as it is called now.
func (a *App) relinkShown(sp *space.Space, root string, moves vault.Moves) {
	if len(moves) == 0 || !allWent(root, moves) {
		return
	}
	moved := newMovedFiles(sp, root, sp, root, moves)
	a.relinkReferences(nil, func(file place, _, images []string) (map[string]string, map[string]string) {
		if file.space != sp.ID {
			return nil, nil
		}
		rel := file.rel
		if sp.IsExternal() {
			var err error
			if rel, err = filepath.Rel(root, sp.ExternalFiles[rel]); err != nil || !filepath.IsLocal(rel) {
				return nil, nil
			}
			rel = filepath.ToSlash(rel)
		}
		return nil, moved.images(rel, rel, images)
	}, "")
}

// relinkAttached has the documents of sp follow attachments that went along
// files with another document. That one, which moving is of, does already.
func (a *App) relinkAttached(sp *space.Space, files, moving vault.Moves) {
	if len(files) == 0 {
		return
	}
	moved := newMovedFiles(sp, sp.Root, sp, sp.Root, files)
	a.relinkReferences(nil, func(file place, links, images []string) (map[string]string, map[string]string) {
		_, was := moving.Path(file.rel)
		_, is := moving.Back().Path(file.rel)
		if file.space != sp.ID || was || is {
			return nil, nil
		}
		return moved.links(file.rel, file.rel, links), moved.images(file.rel, file.rel, images)
	}, "")
}

type noteSectionMove struct {
	src, dst *space.Space
	from, to string
}

func noteSectionURL(raw string, targetSpace *space.Space, targetRel string, hostSpace *space.Space) string {
	target, _, ok := wiki.ParseSectionRef(raw)
	if !ok {
		return raw
	}
	if wiki.IsCardEmbedRef(raw) && targetSpace == hostSpace {
		return cards.EmbedRef(targetRel)
	}
	if !vault.IsMarkdown(target) && strings.EqualFold(path.Ext(targetRel), ".md") {
		stripped := strings.TrimSuffix(targetRel, path.Ext(targetRel))
		if _, _, valid := wiki.ParseSectionRef(stripped + "#h"); valid {
			targetRel = stripped
		}
	}
	if !wiki.Holds(targetRel) {
		return raw // as relinkDoc has it
	}
	if targetSpace == hostSpace {
		targetRel = "/" + targetRel
	} else {
		targetRel = path.Base(targetRel)
	}
	_, suffix, hasSuffix := strings.Cut(raw, "#")
	if !hasSuffix {
		return targetRel
	}
	return targetRel + "#" + suffix
}

func (a *App) rebaseNoteSection(raw string, src *space.Space, hostRel string, dst *space.Space, move noteSectionMove) string {
	sp, rel, _, err := a.resolveNoteSection(&document{space: src, rel: hostRel}, raw)
	if err != nil {
		return raw
	}
	if sp == move.src && within(rel, move.from) {
		sp, rel = move.dst, move.to+rel[len(move.from):]
	}
	return noteSectionURL(raw, sp, rel, dst)
}

func (a *App) noteSectionBeforeMove(source *document, raw string, move noteSectionMove, spaceDocs func(*space.Space) []vault.DocStat) (*space.Space, string, bool) {
	target, heading, ok := wiki.ParseSectionRef(raw)
	if !ok {
		return nil, "", false
	}
	if heading == "" {
		target = "/" + strings.TrimPrefix(target, "/")
	}
	exists := func(sp *space.Space, rel string) bool {
		if !isNoteSectionDocument(rel) {
			return false
		}
		physicalSpace, physicalRel := sp, rel
		if sp == move.src && within(rel, move.from) {
			physicalSpace, physicalRel = move.dst, move.to+rel[len(move.from):]
		} else if sp == move.dst && within(rel, move.to) {
			return false
		}
		full, err := resolveFile(physicalSpace, physicalRel)
		if err != nil {
			return false
		}
		info, err := os.Stat(full)
		return err == nil && !info.IsDir()
	}
	if !source.space.IsExternal() {
		docDir := path.Dir(source.rel)
		if docDir == "." {
			docDir = ""
		}
		var candidates []string
		rootRel := strings.TrimPrefix(target, "/")
		if !strings.HasPrefix(target, "/") && docDir != "" {
			candidates = append(candidates, path.Join(docDir, target))
		}
		if len(candidates) == 0 || candidates[0] != rootRel {
			candidates = append(candidates, rootRel)
		}
		for _, candidate := range candidates {
			for _, rel := range noteTargetCandidates(candidate) {
				if exists(source.space, rel) {
					return source.space, rel, true
				}
			}
		}
	}
	if strings.Contains(target, "/") {
		return nil, "", false
	}
	lookup := noteLookupName(target)
	var candidates []place
	for _, sp := range a.state.Spaces {
		for _, doc := range spaceDocs(sp) {
			id, rel := sp.ID, doc.Path
			if sp == move.dst && within(rel, move.to) {
				id, rel = move.src.ID, move.from+rel[len(move.to):]
			}
			if wiki.Same(vault.Title(rel), lookup) {
				candidates = append(candidates, place{id, rel})
			}
		}
	}
	priority := func(id string) int {
		if id == source.space.ID {
			return -1
		}
		return slices.IndexFunc(a.state.Spaces, func(sp *space.Space) bool { return sp.ID == id })
	}
	slices.SortFunc(candidates, func(first, second place) int {
		if diff := priority(first.space) - priority(second.space); diff != 0 {
			return diff
		}
		return strings.Compare(first.rel, second.rel)
	})
	if len(candidates) == 0 {
		return nil, "", false
	}
	first := candidates[0]
	if !isNoteSectionDocument(first.rel) {
		return nil, "", false
	}
	return a.state.Get(first.space), first.rel, true
}

// mayMean reports whether an embed of raw may be of a file that went along with
// the move. It does not look at the disk.
func (move noteSectionMove) mayMean(raw string) bool {
	target, _, ok := wiki.ParseSectionRef(raw)
	if !ok || !vault.IsDocument(move.from) {
		return ok
	}
	name := path.Base(target)
	return wiki.Same(name, path.Base(move.from)) || wiki.Same(noteLookupName(name), vault.Title(move.from))
}

// noteReferences is what a file names that has this size and was written then.
type noteReferences struct {
	size     int64
	modified time.Time
	embeds   []string // as Engine.ImageURLs has them
	names    []string // of its [[links]] and embeds
	links    []string // the addresses of its other links
	images   []string // of its pictures, and maybe some more
}

// referencesOf returns what these documents of sp name. A file is read again
// only after it changed: when many files move, this is asked for each of them.
func (a *App) referencesOf(sp *space.Space, docs []vault.DocStat) map[string]noteReferences {
	was, now := a.noteRefs[sp.ID], make(map[string]noteReferences, len(docs))
	for _, info := range docs {
		isArcmd, isBoard := strings.EqualFold(path.Ext(info.Path), ".arcmd"), vault.IsWhiteboard(info.Path)
		if !isArcmd && !isBoard && !vault.IsMarkdown(info.Path) || vault.IsDatabase(info.Path) {
			continue
		}
		known, ok := was[info.Path]
		if !ok || known.size != info.Size || !known.modified.Equal(info.Modified) {
			text, err := readFile(sp, info.Path)
			if err != nil {
				continue
			}
			known = noteReferences{size: info.Size, modified: info.Modified}
			if !isArcmd && !isBoard {
				known.links = linksInMarkdown(text)
				known.images = append(imagesInMarkdown(text), known.links...)
			}
			shown := !isArcmd && strings.Contains(text, "![[")
			if isBoard || isArcmd && (strings.Contains(text, `"image"`) || strings.Contains(text, `"link"`) || strings.Contains(text, `"cover"`)) || shown || !isArcmd && spacedPicture.MatchString(text) {
				switch d := a.openDoc(sp, info.Path, text, false); {
				case d.loadErr != nil:
					text = ""
				case isBoard:
					text = d.plainText()
				default:
					known.images = d.ed.ImageURLs()
					if isArcmd || shown {
						known.embeds = known.images
					}
					if isArcmd {
						known.links = d.ed.LinkURLs()
					}
				}
			}
			known.names = wikiTargets(text)
		}
		now[info.Path] = known
	}
	if a.noteRefs == nil {
		a.noteRefs = map[string]map[string]noteReferences{}
	}
	a.noteRefs[sp.ID] = now
	return now
}

func (a *App) relinkNoteSectionFiles(move noteSectionMove, skipMoving bool) {
	if move.src == nil || move.dst == nil || move.src.IsExternal() || move.dst.IsExternal() || vault.IsDocument(move.from) && !vault.IsMarkdown(move.from) {
		return
	}
	cachedDocs := map[string][]vault.DocStat{}
	spaceDocs := func(sp *space.Space) []vault.DocStat {
		if docs, ok := cachedDocs[sp.ID]; ok {
			return docs
		}
		var docs []vault.DocStat
		if sp.IsExternal() {
			for rel := range sp.ExternalFiles {
				docs = append(docs, vault.DocStat{Doc: vault.Doc{Path: rel}})
			}
		} else if list, err := vault.ListStat(sp.Root); err == nil {
			docs = list
		}
		cachedDocs[sp.ID] = docs
		return docs
	}
	resident := map[place]bool{}
	// follow returns what embeds in the document at rel of in become.
	follow := func(in *space.Space, rel string, references []string) map[string]string {
		before := &document{space: in, rel: rel}
		if in == move.dst && within(rel, move.to) {
			before.space, before.rel = move.src, move.from+rel[len(move.to):]
		}
		urls := map[string]string{}
		for _, raw := range references {
			if !move.mayMean(raw) {
				continue
			}
			sp, rel, ok := a.noteSectionBeforeMove(before, raw, move, spaceDocs)
			if !ok || sp != move.src || !within(rel, move.from) {
				continue
			}
			next := noteSectionURL(raw, move.dst, move.to+rel[len(move.from):], in)
			if next != raw {
				urls[raw] = next
			}
		}
		return urls
	}
	rewrite := func(d *document) bool {
		if d.loadErr != nil || d.isWhiteboard() || d.isPDF() || d.isBook() || d.isMDZ() || d.isDatabase() || d.ed.ReadOnly {
			return false
		}
		references := d.ed.ImageURLs()
		if d.sourceHasPendingEdits() {
			doc := editor.ImportMarkdown(d.preview)
			doc.MapImages(func(raw string) string {
				if !slices.Contains(references, raw) {
					references = append(references, raw)
				}
				return raw
			})
		}
		urls := follow(d.space, d.rel, references)
		if len(urls) == 0 {
			return false
		}
		if d.sourceHasPendingEdits() {
			d.syncSourceToModel()
		}
		d.ed.RelocateImages(urls)
		if d.source {
			d.refreshSourceFromModel()
		}
		return true
	}
	for _, d := range a.residentDocuments() {
		resident[place{d.space.ID, d.rel}] = true
		if skipMoving && (d.space == move.src && within(d.rel, move.from) || d.space == move.dst && within(d.rel, move.to)) {
			continue
		}
		rewrite(d)
	}
	for _, sp := range a.state.Spaces {
		if sp.IsExternal() {
			continue
		}
		known := a.referencesOf(sp, spaceDocs(sp))
		for _, info := range spaceDocs(sp) {
			if resident[place{sp.ID, info.Path}] || skipMoving && sp == move.dst && within(info.Path, move.to) || len(follow(sp, info.Path, known[info.Path].embeds)) == 0 {
				continue
			}
			text, err := readFile(sp, info.Path)
			if err != nil {
				continue
			}
			d := a.openDoc(sp, info.Path, text, false)
			if rewrite(d) {
				if err := d.save(); err != nil {
					a.notify("更新 %s 的双链失败。%v", info.Path, err)
				}
			}
		}
	}
}

// previewWikiFor resolves in the source note's space and prefers live editors,
// so previews include unsaved changes without changing navigation or selection.
func (a *App) previewWikiFor(source *document, name string) editor.WikiPreview {
	p := editor.WikiPreview{Title: name, Missing: true}
	if source == nil {
		return p
	}
	sp, rel, ok := a.findWiki(source.space.ID, source.rel, name)
	if !ok {
		return p
	}
	p.Location = sp.Name + " / " + rel
	var plain string
	if d := a.residentDocument(sp.ID, rel); d != nil {
		if d.loadErr != nil {
			p.Text = i18n.T("无法读取这篇笔记")
			p.Missing = false
			return p
		}
		if d.isWhiteboard() {
			plain = d.board.Scene.PlainText()
		} else if d.isDatabase() {
			plain = d.plainText()
		} else {
			plain = d.ed.Committed().PlainText()
		}
	} else if indexed, ok := a.liveIndex().TextOf(sp.ID, rel); ok {
		plain = indexed
	} else {
		raw, err := readFile(sp, rel)
		if err != nil {
			p.Text = i18n.T("无法读取这篇笔记")
			p.Missing = false
			return p
		}
		extracted, err := extractText(rel, raw)
		if err != nil {
			p.Text = i18n.T("无法读取这篇笔记")
			p.Missing = false
			return p
		}
		plain = extracted.Text
	}
	text := []rune(plain)
	if len(text) > 500 {
		text = append(text[:500], '…')
	}
	p.Text, p.Missing = string(text), false
	return p
}
