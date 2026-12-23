package app

import (
	"runtime"

	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	windowButtonSize   = 30
	windowButtonGap    = 2
	windowDividerPad   = 6
	windowDividerWidth = 1
	windowButtonsLead  = windowDividerPad*2 + windowDividerWidth
	windowButtonsWidth = windowButtonsLead + 3*windowButtonSize + 2*windowButtonGap
	windowCaptionInset = 8
	splitPaneBarInset  = 5
)

type captionWindow interface {
	IsFullScreen() bool
	IsMaximized() bool
	Minimize()
	ToggleMaximize()
	Close()
}

var _ captionWindow = (*mygo.Window)(nil)

func (a *App) splitViewActive() bool {
	return a.split != nil && !(a.spaceForm.open && a.spaceForm.id == "") && !a.updates.whatsNewOpen
}

func (a *App) captionWindow() captionWindow {
	if a.testCaptionWindow != nil {
		return a.testCaptionWindow
	}
	if a.win != nil && hasAppWindowControls() {
		return a.win
	}
	return nil
}

func (a *App) docCaptionWindow(w *docWindow) captionWindow {
	if a.testCaptionWindow != nil {
		return a.testCaptionWindow
	}
	if w != nil {
		if win, ok := w.win.(*mygo.Window); ok && hasAppWindowControls() {
			return win
		}
	}
	return nil
}

func (a *App) captionWidth() float32 {
	if win := a.captionWindow(); win != nil && !win.IsFullScreen() {
		return windowButtonsWidth
	}
	return 0
}

func docHasFullscreenModal(d *document) bool {
	return d != nil && d.ed != nil && d.ed.HasFullscreenModal()
}

func (a *App) mainDocHasFullscreenModal() bool {
	if a.splitViewActive() {
		for _, p := range a.split.panes {
			if docHasFullscreenModal(p.doc) {
				return true
			}
		}
		return false
	}
	return docHasFullscreenModal(a.doc)
}

// captionBlocked reports whether a modal backdrop or top-right menu covers
// the main window's caption controls, so Windows 11 Snap Layouts are not
// surfaced over occluded UI.
func (a *App) captionBlocked() bool {
	return a.palette.open || a.newModal.open || a.settingsOpen || a.toolbarModal.open ||
		a.replace.open || a.tagRename.open || a.versions.open || a.cleanupModal.open ||
		a.updates.window || a.updates.communityOpen || a.updates.sponsorOpen ||
		a.pdfExport != nil || a.imgExport != nil || a.docxExport != nil ||
		a.pluginModalOpen() || a.gitChanges.open || a.gitPanel.remote.open || (a.mergeUI.open && a.mergeUI.session != nil) ||
		a.unsaved.open || a.tour.open ||
		(a.dbPeek.open && a.dbPeek.mode == dbview.OpenCenterPeek) ||
		a.mainDocHasFullscreenModal() ||
		a.moreMenuOpen
}

func (a *App) docCaptionBlocked(d *document) bool {
	return (a.dbPeek.open && a.dbPeek.mode == dbview.OpenCenterPeek) ||
		(a.unsaved.open && len(a.unsaved.docs) == 1 && a.unsaved.docs[0] == d) ||
		docHasFullscreenModal(d)
}

func (a *App) mainWindowButtons() {
	c := ui.Current()
	type appearance struct {
		win                                                              captionWindow
		maximize, fullscreen, blocked, split, folded, panel, focus, dark bool
		bar                                                              ui.TitleBar
	}
	ui.DynamicOn(func() appearance {
		a.watchModel()
		win := a.captionWindow()
		return appearance{win, win != nil && win.IsMaximized(), win == nil || win.IsFullScreen(), a.captionBlocked(), a.splitViewActive(), a.folded(), a.rightPanelShown > .5, a.focus, a.paperDark, c.TitleBar().Get()}
	}, func(k appearance) {
		if !k.fullscreen {
			a.mainCaption()
		}
	})
}
func (a *App) mainCaption() {
	c := ui.Current()
	if a.captionWidth() == 0 {
		return
	}
	bar := c.TitleBar().Get()
	top := (max(bar.Height, 46) - windowButtonSize) / 2
	right := float32(windowCaptionInset)
	theme := c.Theme()
	splitActive := a.splitViewActive()
	switch {
	case a.focus, splitActive && a.folded() && a.rightPanelShown <= 0.5:
		top = (max(bar.Height, 36) - windowButtonSize) / 2
	case splitActive && !a.folded() && a.rightPanelShown <= 0.5:
		top = windowCaptionInset + (36-windowButtonSize)/2
		right = windowCaptionInset + splitPaneBarInset
		theme = a.documentTheme(a.paperDark)
	}
	ui.Row().Key("caption-host").Style(s.Position(s.Absolute), s.Right(right), s.Top(top)).Children(func() {
		windowButtons(a.captionWindow(), theme, !a.captionBlocked())
	})
}

// windowButtons adds client-owned controls to an existing toolbar, rather
// than creating a title row above the application.
func windowButtons(win captionWindow, t *ui.Theme, allowSnap bool) {
	if win == nil || win.IsFullScreen() {
		return
	}
	ui.Row().Key("window-controls").Style(s.NoShrink(true), s.Align(s.Center)).Children(func() {
		ui.Box().Style(s.Width(windowDividerWidth), s.Height(14), s.Margin(0, windowDividerPad, 0, windowDividerPad), s.Background(separator(t))).IgnoreInput(true)
		ui.Row().Style(s.NoShrink(true), s.Gap(windowButtonGap), s.Align(s.Center)).Children(func() {
			caption := func(key string, icon *ui.SVG, fontSize float32, label string, danger, maximize bool, action func()) {
				label = i18n.T(label)
				b := ui.Box().Key(key).Style(s.Width(windowButtonSize), s.Height(windowButtonSize)).Style(s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer)).Focusable().Role(ui.RoleButton).Label(label)
				if maximize && allowSnap {
					b.MaximizeButton()
				}
				if !(runtime.GOOS == "windows" && maximize) {
					b.Tooltip(label)
				}
				hover, pressed := hoverFill(t), hoverFill(t)
				hoverInk, pressedInk := t.Text, t.Text
				if danger {
					hover, hoverInk = captionCloseColors(t, false)
					pressed, pressedInk = captionCloseColors(t, true)
				}
				b.Style(s.TextColor(t.Text.Alpha(.72)), s.Hover(s.Background(hover), s.TextColor(hoverInk)), s.Pressed(s.Background(pressed), s.TextColor(pressedInk)))
				b.Children(func() { ui.Icon(icon).Style(s.FontSize(fontSize)) })
				b.OnClick(func() {
					action()
				})
			}
			caption("minimize", iconMinus, 15, "最小化窗口", false, false, win.Minimize)
			if win.IsMaximized() {
				caption("maximize", lucideIcons["copy"], 13, "还原窗口", false, true, win.ToggleMaximize)
			} else {
				caption("maximize", lucideIcons["square"], 13, "最大化窗口", false, true, win.ToggleMaximize)
			}
			caption("close", iconX, 16, "关闭窗口", true, false, win.Close)
		})
	})
}
