package app

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// modalTransition is how every dialog's panel comes in, as the settings'.
var modalTransition = style.Of(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true, Opacity: true, Pose: true}), style.Enter(style.Opacity(0.92), style.Scale(0.97), style.Y(6)))

// styleModalBackdrop dims the window behind every dialog (modalScrim)
// without a full-window realtime backdrop blur, so hover and typing inside
// dialogs do not trigger full-window backdrop re-blurring every frame.
func styleModalBackdrop(backdrop ui.Element, t *ui.Theme, l spaceLook) {
	backdrop.Style(style.Background(modalScrim(l.Dark || t.Dark)))
}

// button is every dialog's and toolbar's text button, as the settings
// draw theirs: sbtnSecondary is a raised face, sbtnPrimary the space's
// accent, sbtnGhost a quiet one and sbtnDanger a red one. It follows the
// lightness of the surface it is on.
func (a *App) button(key, label string, variant int, disabled bool) ui.Element {
	c := ui.Current()
	t := c.Theme()
	l := a.paperLook // the space's own already while the window pages to it
	l.Dark = t.Dark
	return settingsBtn(settingsColors(t, l), key, label, variant, disabled)
}

// modelChanged wakes bindings that project the app's document and window state.
func (a *App) modelChanged() {
	for loop := range a.modelFrames {
		loop.Start()
	}
}

// A detached document can be edited while the main window is hidden. Each
// visible window can deliver an update to the shared model bindings.
func (a *App) bindWindowModel(c *ui.Context, main bool) {
	if a.modelRevision == nil {
		a.modelRevision = ui.NewSignal(uint64(0))
	}
	if a.modelFrames == nil {
		a.modelFrames = make(map[*ui.FrameLoop]bool)
	}
	loop := ui.OnFrame(func(f ui.Frame) bool {
		measureLanding := main && a.syncSidebarDrag(f.Now)
		a.modelRevision.Set(a.modelRevision.Peek() + 1)
		return measureLanding || main && a.pager.spring != nil
	})
	a.modelFrames[loop] = true
	a.observeWindowInput(c.Root())
	ui.OnCleanup(func() { delete(a.modelFrames, loop) })
}

func (a *App) watchModel() uint64 {
	if a.modelRevision == nil {
		a.modelRevision = ui.NewSignal(uint64(0))
	}
	return a.modelRevision.Get()
}

// modelView retains the controls in a region until its model projection changes.
func modelView[T comparable](a *App, state func() T, build func()) {
	ui.DynamicOn(func() T { a.watchModel(); return state() }, func(T) { build() })
}

// A dialog stays mounted throughout typing and focus changes. Its shell is
// recreated only when its open state changes.
func (a *App) modalView(open func() bool, render func()) {
	ui.DynamicOn(func() bool { a.watchModel(); return open() }, func(show bool) {
		if show {
			if d := a.doc; d != nil && (d.sourceFocused || d.ed != nil && d.ed.Focused()) {
				a.underModal, a.underModalNew = d, false
			}
			render()
		} else if !a.modalOwnsKeyboard() {
			a.returnFromModal()
		}
	})
}

// returnFromModal gives the keys back to the document that had them when a
// dialog opened, if it was read again since. MyGo gives them back to the element
// that had them, and that went with the document as it was before.
func (a *App) returnFromModal() {
	d, isNew := a.underModal, a.underModalNew
	a.underModal, a.underModalNew = nil, false
	if isNew && d != nil && d == a.doc {
		a.focusActiveDocument(false)
	}
}

// Input is observed in capture order. Publish model mutations after the widget
// has handled the event, including a command handled by a focused text field.
func (a *App) observeModel(el ui.Element) {
	el.ObserveInput(func(ui.InputEvent) { a.modelChanged() })
}

func (a *App) hasActiveOverlay() bool {
	return a.modalOrOverlayBlocksEsc() || a.qa.open || a.dbPeek.open || a.cleanupModal.open ||
		a.assetsNameModal.open || a.gitPanel.remote.open ||
		a.dragGrab.active || a.dragSettle.active || a.moreMenuOpen || a.recording != ""
}

func (a *App) isImageViewerActive() bool {
	if a.cardLightbox.IsOpen() {
		return true
	}
	if a.doc != nil && a.doc.ed != nil && a.doc.ed.ImageViewerOpen() {
		return true
	}
	if a.cardUI.detailEd != nil && a.cardUI.detailEd.ImageViewerOpen() {
		return true
	}
	if a.cardPicker.detailEd != nil && a.cardPicker.detailEd.ImageViewerOpen() {
		return true
	}
	if a.split != nil {
		for _, pane := range a.split.panes {
			if pane != nil && pane.doc != nil && pane.doc.ed != nil && pane.doc.ed.ImageViewerOpen() {
				return true
			}
		}
	}
	return false
}

func (a *App) observeWindowInput(el ui.Element) {
	el.ObserveInput(func(ev ui.InputEvent) {
		if a.heapTrim.cancel != nil && a.mainCtx != nil {
			a.heapTrim.lastInput = a.mainCtx.Now()
		}
		if a.isImageViewerActive() || a.isDirectEditorTypingEvent(ev) {
			return
		}
		a.modelChanged()
	})
}

func (a *App) isDirectEditorTypingEvent(ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputText, ui.InputCompose:
	case ui.InputKeyDown, ui.InputKeyUp:
		if ev.Mods&(ui.Cmd|ui.Ctrl|ui.Alt) != 0 || ev.Key == ui.KeyEscape || ev.Key == ui.KeyTab {
			return false
		}
	default:
		return false
	}
	if a.doc == nil || a.doc.ed == nil || a.doc.source ||
		a.doc.isDatabase() || a.doc.isWhiteboard() || a.doc.isPDF() || a.doc.isBook() ||
		!a.doc.ed.Focused() || !a.doc.dirtyKnown || !a.doc.dirtyNow ||
		len(a.state.Bookmarks) > 0 || a.doc.ed.ByteLen() < footerLong {
		return false
	}
	return !a.hasActiveOverlay()
}

// wakeModelAfter coalesces work that depends on the window clock. Each
// pass rechecks current documents and preferences before saving or syncing.
func (a *App) wakeModelAfter(d time.Duration) {
	c := a.mainCtx
	if c == nil {
		c = ui.Current()
	}
	due := c.Now().Add(d)
	if a.cancelMaintenance != nil {
		if !due.Before(a.nextMaintenance) {
			return
		}
		a.cancelMaintenance()
	}
	a.nextMaintenance = due
	a.cancelMaintenance = c.After(d, func() { a.cancelMaintenance = nil; a.modelChanged() })
}

func (a *App) dialog(key string, modelOpen *bool, dismiss func(), build func(ui.Element, ui.Element)) {
	opened := ui.NewSignal(true)
	ui.Watch(opened.Get, func(open, wasOpen bool) {
		if wasOpen && !open {
			dismiss()
			if *modelOpen {
				opened.Set(true) // Saving can fail while the dialog is being dismissed.
			}
			a.modelChanged()
		}
	})
	ui.DialogBase(opened, func(back, panel ui.Element) {
		panel.Key(key)
		a.observeModel(panel)
		build(back, panel)
	})
}
