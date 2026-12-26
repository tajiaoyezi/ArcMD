package app

import (
	"fmt"
	"slices"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/uimenu"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// unsavedPrompt asks what to do with modified documents before an action
// that would close or replace them while background autosave is turned off.
type unsavedPrompt struct {
	open    bool
	docs    []*document
	proceed func()
}

func (a *App) autosaveEnabled() bool {
	return a.prefs == nil || !a.prefs.NoAutosave
}

func (a *App) toggleAutosave() {
	a.prefs.NoAutosave = !a.prefs.NoAutosave
	a.savePrefs()
}

// saveNow explicitly saves resident documents (⌘S or the command bar).
func (a *App) saveNow() {
	a.finishEdits()
	a.flush()
}

// finishEdits keeps what is typed in the title of a database, in a cell or as
// another name, before the page it is on goes or everything is saved.
func (a *App) finishEdits() {
	uimenu.FinishEdit(a.mainCtx)
	for _, w := range a.windows {
		uimenu.FinishEdit(w.ctx)
	}
}

// discardEdits drops in-memory edits on d, restoring what is on disk without
// touching the file.
func (a *App) discardEdits(d *document) {
	if d == nil {
		return
	}
	d.waitAsyncSave()
	clean := a.openDoc(d.space, d.rel, d.diskText, d.source)
	if d.isWhiteboard() && clean.isWhiteboard() {
		clean.board.PreserveViewport(d.board)
	} else if d.isMDZ() && clean.isMDZ() {
		clean.mdz.preserveFrom(d.mdz)
	} else if d.isDatabase() && clean.isDatabase() {
		if v := d.dbView.Store.Database().ActiveView; v != "" {
			clean.dbView.SetActiveView(v)
		}
	} else {
		clean.ed.Scroll = d.ed.Scroll
		if d.source {
			clean.previewScroll.SetY(d.previewScroll.Y())
		}
	}
	a.replaceReferences(d, clean)
	d.close()
}

func (a *App) discardCurrentEdits() {
	if a.doc == nil || !a.doc.hasUnsavedChanges() {
		return
	}
	a.discardEdits(a.doc)
}

func (a *App) flushDocs(docs []*document) bool { return a.saveEach(docs, a.flushCurrent) }

func (a *App) saveEach(docs []*document, save func() bool) bool {
	for _, d := range docs {
		if d == nil {
			continue
		}
		ok := false
		a.withDocument(d, func() { ok = save() })
		if !ok {
			a.showSaveFailure(d)
			return false
		}
	}
	return true
}

// relOr is where the document that was at rel is now. Saving one may name it
// for its title. At rel there may also be a folder, or a file that is not open.
func (d *document) relOr(rel string) string {
	if d != nil {
		return d.rel
	}
	return rel
}

// following tells later on where the files and folders are that are at rels now.
func (a *App) following(sp *space.Space, rels []string) func() []string {
	docs := make([]*document, len(rels))
	for i, rel := range rels {
		docs[i] = a.residentDocument(sp.ID, rel)
	}
	return func() []string {
		now := make([]string, len(rels))
		for i, rel := range rels {
			now[i] = docs[i].relOr(rel)
		}
		return now
	}
}

// flushFor is flushIn, and returns where the files and folders at rels are then.
func (a *App) flushFor(sp *space.Space, rels ...string) ([]string, bool) {
	now := a.following(sp, rels)
	if !a.flushIn(sp, rels...) {
		return nil, false
	}
	return now(), true
}

// flushIn saves what is open. Without autosave these are only the documentsIn.
func (a *App) flushIn(sp *space.Space, rels ...string) bool {
	if a.autosaveEnabled() {
		return a.flush()
	}
	return a.flushDocs(a.documentsIn(sp, rels...))
}

// documentsIn lists the open documents that go along with the files and folders
// at rels, or with the whole space when there are none.
func (a *App) documentsIn(sp *space.Space, rels ...string) []*document {
	return slices.DeleteFunc(a.residentDocuments(), func(d *document) bool {
		return d.space != sp || len(rels) > 0 && !slices.ContainsFunc(rels, func(rel string) bool { return within(d.rel, rel) })
	})
}

// confirmLeaveDocs flushes immediately when autosave is enabled, or opens the
// Save / Don't Save / Cancel dialog when autosave is disabled and any of docs
// has unsaved edits. Either way a document may have another name afterwards,
// for its title.
func (a *App) confirmLeaveDocs(docs []*document, proceed func()) bool {
	return a.confirmLeave(a.withPeekDoc(docs), proceed)
}

// withPeekDoc adds the record in the panel beside a database to docs when the
// database is one of them, because the panel goes with it.
func (a *App) withPeekDoc(docs []*document) []*document {
	if a.dbPeek.open && a.dbPeek.dbDoc != nil && slices.Contains(docs, a.dbPeek.dbDoc) && a.onlyInPeek() {
		return append(slices.Clone(docs), a.dbPeek.doc)
	}
	return docs
}

func (a *App) confirmLeave(docs []*document, proceed func()) bool {
	a.finishEdits()
	if a.autosaveEnabled() {
		return a.flush()
	}
	var dirty []*document
	seen := make(map[*document]bool, len(docs))
	for _, d := range docs {
		if d != nil && !seen[d] && d.loadErr == nil && d.hasUnsavedChanges() {
			seen[d] = true
			dirty = append(dirty, d)
		}
	}
	if len(dirty) == 0 {
		return true
	}
	a.modelChanged()
	a.unsaved = unsavedPrompt{
		open:    true,
		docs:    dirty,
		proceed: proceed,
	}
	return false
}

// confirmNavigation keeps a link in its original pane if a save decision
// postpones opening or creating its destination. Nothing is asked about a
// document in the places to: it is what will be shown, with its text.
func (a *App) confirmNavigation(proceed func(), to ...place) bool {
	leaving := slices.DeleteFunc(slices.Clone(a.withPeekDoc(a.leavingCurrentDoc())), func(d *document) bool {
		return slices.Contains(to, place{d.space.ID, d.rel})
	})
	if a.paneNavigation && a.split != nil {
		pane := a.split.panes[a.split.active]
		return a.confirmLeave(leaving, func() {
			if a.split != nil && slices.Contains(a.split.panes, pane) {
				a.navigateInPane(pane.doc, proceed)
			}
		})
	}
	return a.confirmLeave(leaving, proceed)
}

// showDraft shows the document the active space was left with when only its
// editor has what was written there. Opening the document rel of sp in its
// place then asks about that first.
func (a *App) showDraft(sp *space.Space, rel string) {
	active := a.state.ActiveSpace()
	if a.doc != nil || active == nil || a.documentContext > 0 {
		return
	}
	if d := a.draftIn(active); d != nil && (d.space != sp || d.rel != rel) {
		a.doc, a.session(active.ID).doc = d, nil
	}
}

// draftIn is the document that sp was left with when only its editor has what
// was written there, and nothing else keeps that open.
func (a *App) draftIn(sp *space.Space) *document {
	session := a.sessions[sp.ID]
	if session == nil || session.doc == nil || !session.doc.hasUnsavedChanges() || inPins(session.doc.space, session.doc.rel) {
		return nil
	}
	if group := session.split; group != nil && slices.ContainsFunc(group.panes, func(p *splitPane) bool { return p.doc == session.doc }) {
		return nil
	}
	return session.doc
}

// confirmFollow asks about the draftIn dst when the window is to go there with
// the document it shows, which is among rels in src and takes its place.
func (a *App) confirmFollow(src, dst *space.Space, rels []string, proceed func()) bool {
	draft := a.draftIn(dst)
	if draft == nil || a.split != nil || a.doc == nil || a.doc.space != src || a.state.ActiveSpace() == dst || a.state.IsFavorite(src.ID, a.doc.rel) ||
		!slices.ContainsFunc(rels, func(rel string) bool { return within(a.doc.rel, rel) }) {
		return true
	}
	return a.confirmLeaveDocs([]*document{draft}, proceed)
}

// leftBehind has the space with the ID forget the document it showed last when
// that went to dst. A favorite shows in every space.
func (a *App) leftBehind(id string, dst *space.Space) {
	if session := a.sessions[id]; session != nil && session.doc != nil && session.doc.space == dst && !a.state.IsFavorite(dst.ID, session.doc.rel) {
		session.doc = nil
	}
}

// leavingCurrentDoc returns the currently shown document if navigating away in
// place would retire it from memory (unpinned and not held by a split group).
func (a *App) leavingCurrentDoc() []*document {
	d := a.doc
	if d == nil || inPins(d.space, d.rel) {
		return nil
	}
	if a.split != nil && !a.paneNavigation {
		return nil
	}
	return []*document{d}
}

// unsavedModal shows the question while it is one to be asked here. The answer
// to one can lead to the next at once, so every list of documents gets a dialog
// of its own.
func (a *App) unsavedModal(here func() bool) {
	modelView(a, func() **document {
		if !a.unsaved.open || len(a.unsaved.docs) == 0 || !here() {
			return nil
		}
		return &a.unsaved.docs[0]
	}, a.unsavedPromptView)
}

// asksIn reports whether the question belongs in the window of d: it is about
// d, or the record in the panel beside it, and nothing else.
func (a *App) asksIn(d *document) bool {
	return a.unsaved.open && len(a.unsaved.docs) > 0 && !slices.ContainsFunc(a.unsaved.docs, func(asked *document) bool {
		return asked != d && (asked != a.dbPeek.doc || a.dbPeek.dbDoc != d)
	})
}

func (a *App) unsavedPromptView() {
	if !a.unsaved.open || len(a.unsaved.docs) == 0 {
		return
	}
	docs := a.unsaved.docs
	proceed := a.unsaved.proceed
	title := fmt.Sprintf(i18n.T("保存对「%s」的修改吗？"), docs[0].title())
	if len(docs) > 1 {
		title = fmt.Sprintf(i18n.T("保存对「%s」等 %d 篇文档的修改吗？"), docs[0].title(), len(docs))
	}
	a.spaceModal("unsaved-prompt", &a.unsaved.open, func(t *ui.Theme) {
		body := ui.Column().Key("unsaved-body").Style(s.Width(390), s.Gap(14))
		if a.cfg.Phone {
			size := ui.Current().Size()
			body.Style(s.Width(s.Fill), s.MaxWidth(func() float32 { return min(390, max(0, size.Get().Width-82)) }))
		}
		body.Children(func() {
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.Text(title).Style(s.FontSize(16), s.FontWeight(600))
				ui.Text(i18n.T("已关闭自动保存，如果不保存，未保存的修改将会丢失。")).Style(s.FontSize(13), s.LineHeight(1.5), s.TextColor(t.TextMuted))
			})
			actions := ui.Row().Style(s.Gap(8), s.Align(s.Center))
			if a.cfg.Phone {
				actions.Style(s.Wrap(true))
			}
			actions.Children(func() {
				discardBtn := a.button("discard", i18n.T("不保存"), sbtnSecondary, false).OnClick(func() {
					a.unsaved = unsavedPrompt{}
					for _, d := range docs {
						a.discardEdits(d)
					}
					if proceed != nil {
						proceed()
					}
				})
				if !a.cfg.Phone {
					ui.Spacer()
				}
				cancelBtn := a.button("cancel", i18n.T("取消"), sbtnSecondary, false).OnClick(func() {
					a.unsaved = unsavedPrompt{}
				})
				saveBtn := a.button("save", i18n.T("保存"), sbtnPrimary, false).OnClick(func() {
					a.unsaved = unsavedPrompt{}
					if a.flushDocs(docs) && proceed != nil {
						proceed()
					}
				})
				if a.cfg.Phone {
					discardBtn.Style(s.MinHeight(44))
					cancelBtn.Style(s.MinHeight(44))
					saveBtn.Style(s.MinHeight(44))
				}
			})
		})
	})
}

func (a *App) retryCloseMain(w mainWindow, goos string, quitting bool) {
	if quitting && a.win != nil {
		mygo.App.Quit()
		return
	}
	if a.win != nil {
		a.win.Close()
		return
	}
	a.quitting = quitting
	a.closeMain(w, goos)
}
