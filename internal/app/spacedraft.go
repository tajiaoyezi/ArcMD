package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uimenu"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// spaceNameField occupies the title's original bounds. Enter or blur
// commits a nonempty name; Escape restores the saved name.
func (a *App) spaceNameField(f *spaceForm) {
	in := uimenu.RenameInput(&f.name, a.submitSpace, a.finishSpaceEdit, a.cancelSpaceForm)
	in.AutoFocus().Key("space-name-input").Label(i18n.T("空间名称")).Style(s.Grow(1), s.MinWidth(0), s.Height(30), s.Margin(0, 0, 0, 5), s.Padding(2, 0), s.FontSize(13), s.FontWeight(600), s.Radius(5), s.Background(fieldTone), s.BorderWidth(0))
	in.SetTextSelection(0, utf8.RuneCountInString(f.name))
}

// spaceDraft fills the sidebar while a new space is made, as Arc's
// "create space" pane: a title, a field holding the icon button and the
// name, the folder with a button to change it, a button that opens the
// theme card, and at the foot the buttons that create the space or give it
// up. The whole column anchors the theme card, which floats beside the
// sidebar at its middle, so presses in the column do not dismiss it.
func (a *App) spaceDraft(f *spaceForm) {
	ui.Shortcut(0, ui.KeyEscape, func() {
		if !f.iconsOpen {
			a.cancelSpaceForm()
			return
		}
	})
	const fieldH, fieldR = 36, 10
	// tile is a filled box of the draft's fields, a little brighter under
	// the pointer when it acts.
	tile := func(e ui.Element, acts bool) ui.Element {
		e.Style(s.Height(fieldH)).Style(s.Radius(fieldR)).Style(s.Background(fieldTone))
		if acts {
			e.Style(s.Hover(s.Background(fieldHoverTone)))
		}
		return e
	}
	form := ui.Column().Key("space-form").Style(s.Grow(1), s.MinHeight(0), s.Gap(8), s.Padding(14, 0, 0, 0))
	form.Children(func() {
		subtitle := i18n.T("空间用于整理文档和文件夹。")
		if f.root != "" {
			subtitle = i18n.T("就地使用已有文件夹，不拷贝文件。")
		}
		ui.Column().Style(s.Align(s.Center), s.Gap(4), s.Margin(0, 0, 14, 0)).Children(func() {
			ui.Text(i18n.T("新建空间")).Style(s.FontSize(17), s.FontWeight(600), s.TextColor(s.Palette.Text))
			ui.Text(subtitle).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center))
		})

		tile(ui.Row().Key("space-form-header"), false).Style(s.Padding(0, 6)).Style(s.Gap(6)).Style(s.Align(s.Center)).Children(func() {
			icon := ui.Box().Key("space-icon").Style(s.Width(26), s.Height(26)).Style(s.NoShrink(true), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
				Focusable().Role(ui.RolePopUpButton).Label(i18n.T("空间图标")).Tooltip(i18n.T("选择图标")).Expanded(func() bool { a.watchModel(); return f.iconsOpen })
			icon.Style(s.Dynamic(func() s.Attr {
				a.watchModel()
				if f.iconsOpen {
					return s.Background(hoverTone)
				}
				return s.Hover(s.Background(hoverTone))
			}))
			icon.Draw(func(p *ui.Painter, r ui.Rect) {
				if f.icon == "" && f.symbol == "" {
					p.StrokeDashed(ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: r.W - 1, H: r.H - 1}, s.Palette.TextMuted.Alpha(0.7), 7, 1)
				}
			})
			type draftIconState struct {
				icon, symbol, name string
			}
			icon.Children(func() {
				ui.DynamicOn(func() draftIconState { a.watchModel(); return draftIconState{f.icon, f.symbol, f.name} }, func(st draftIconState) {
					if st.icon != "" || st.symbol != "" {
						spaceGlyph(st.icon, st.symbol, st.name, 15, s.Palette.Accent)
					}
				})
			})
			icon.OnClick(func() {
				if f.iconsOpen {
					f.setPickerOpen(false)
				} else {
					f.openIconPicker()
				}
			})
			a.iconPicker(f, icon)

			name := a.textInput(&f.name).Placeholder(i18n.T("空间名称"))
			name.Style(s.Grow(1), s.MinWidth(0), s.Height(fieldH), s.Padding(0, 2), s.FontSize(13), s.Background(s.Transparent), s.BorderWidth(0), s.BorderColor(s.Transparent)).Label(i18n.T("名称")).AutoFocus()
			name.OnSubmit(func() {
				a.submitSpace()
			})
		})

		type folderField struct {
			root, name string
			external   bool
		}
		ui.DynamicOn(func() folderField { a.watchModel(); return folderField{f.root, f.name, f.externalHistory} }, func(folderField) {
			root := f.root
			if root == "" {
				root = a.defaultRoot(strings.TrimSpace(f.name))
			}
			tile(ui.Row().Key("draft-folder-row"), false).Style(s.Padding(0, 5, 0, 12)).Style(s.Gap(8)).Style(s.Align(s.Center)).Children(func() {
				ui.Text(i18n.T("文件夹")).Style(s.FontSize(13), s.TextColor(s.Palette.Text), s.NoShrink(true))
				ui.Spacer()
				pill := ui.Row().Key("draft-folder").Style(s.Height(fieldH-12), s.MinWidth(0), s.Shrink(1), s.Padding(0, 10, 0, 10), s.Gap(5), s.Radius(8), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Background(hoverTone)).Focusable().Role(ui.RoleButton).
					Label(i18n.T("选择文件夹…")).Tooltip(shortPath(root) + " · " + i18n.T("点击更改或选择已有文件夹"))
				pill.Style(s.Hover(s.Background(pillHoverTone)))
				pill.Children(func() {
					ui.Icon(iconFolder).Style(s.FontSize(13), s.TextColor(s.Palette.Accent), s.NoShrink(true))
					ui.Text(filepath.Base(root)).Style(s.FontSize(12), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
					ui.Icon(iconChevronsUpDown).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
				})
				pill.OnClick(func() {
					a.chooseFolder()
				})
			})

			if f.root == "" {
				openExisting := tile(ui.Row().Key("draft-open-existing"), true).Style(s.Padding(0, 12)).Style(s.Gap(7)).
					Style(s.Align(s.Center)).Style(s.Justify(s.Center)).Style(s.Cursor(s.CursorPointer)).Focusable().
					Role(ui.RoleButton).Label(i18n.T("打开已有文件夹…")).
					Tooltip(i18n.T("就地使用本地或共享文件夹作为空间，不拷贝文件"))
				openExisting.Children(func() {
					ui.Icon(iconFolderOpen).Style(s.FontSize(14), s.TextColor(s.Palette.Accent), s.NoShrink(true))
					ui.Text(i18n.T("打开已有文件夹…")).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(s.Palette.Text), s.SingleLine(true))
				})
				openExisting.OnClick(func() {
					a.chooseFolder()
				})
			} else {
				info := f.folderInfo
				ui.Column().Key("draft-folder-info").Style(s.Radius(fieldR), s.Background(fieldTone), s.Padding(9, 11), s.Gap(6)).Children(func() {
					ui.Text(shortPath(root)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip(root)
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						if info.existingSpace != nil {
							ui.Icon(iconAlert).Style(s.FontSize(13), s.TextColor(s.Palette.Warning), s.NoShrink(true))
							ui.Textf(i18n.T("已是空间「%s」"), info.existingSpace.Name).
								Style(s.FontSize(12), s.FontWeight(500), s.TextColor(s.Palette.Warning), s.SingleLine(true), s.MinWidth(0))
						} else {
							ui.Icon(iconLink).Style(s.FontSize(12.5), s.TextColor(s.Palette.Accent), s.NoShrink(true))
							status := i18n.T("就地打开 · 不拷贝文件")
							if info.docCount > 0 {
								countStr := fmt.Sprintf("%d", info.docCount)
								if info.docTruncated {
									countStr += "+"
								}
								status = fmt.Sprintf(i18n.T("就地打开 · 含 %s 篇文档"), countStr)
							}
							ui.Text(status).Style(s.FontSize(12), s.TextColor(s.Palette.Text), s.SingleLine(true), s.MinWidth(0))
						}
					})
					if info.existingSpace == nil && info.overlapSpace != nil {
						ui.Textf(i18n.T("与空间「%s」目录重叠"), info.overlapSpace.Name).
							Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					}
					if info.existingSpace == nil && !a.isManagedSpaceRoot(root) {
						extRow := ui.Row().Key("draft-external-history").Style(s.Padding(4, 2), s.Gap(7), s.Radius(6), s.Align(s.Center), s.Cursor(s.CursorPointer)).Focusable().
							Role(ui.RoleCheckBox).Checked(f.externalHistory).
							Label(i18n.T("历史记录外置（不写入 .arcmd）")).
							Tooltip(i18n.T("版本历史保存在 ArcMD 数据目录，不修改共享文件夹或 Git 仓库"))
						extRow.Style(s.Hover(s.Background(hoverTone)))
						extRow.Children(func() {
							box := ui.Box().Style(s.Width(15), s.Height(15)).Style(s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
							if f.externalHistory {
								box.Style(s.Background(s.Palette.Accent)).Children(func() {
									ui.Icon(iconCheck).Style(s.FontSize(10), s.TextColor(white))
								})
							} else {
								box.Style(s.BorderWidth(1), s.BorderColor(s.Palette.TextMuted.Alpha(0.55)))
							}
							ui.Text(i18n.T("历史记录外置（不写入 .arcmd）")).Style(s.FontSize(11.5), s.TextColor(s.Palette.Text), s.SingleLine(true), s.MinWidth(0))
						})
						extRow.OnClick(func() {
							f.externalHistory = !f.externalHistory
							f.externalHistoryTouched = true
						})
					}
				})
			}

		})
		theme := tile(ui.Box().Key("space-theme"), true).Style(s.Align(s.Center), s.Justify(s.Center)).Style(s.Cursor(s.CursorPointer)).Focusable().
			Role(ui.RoleButton).Label(i18n.T("编辑主题")).Expanded(func() bool { a.watchModel(); return f.cardOpen })
		theme.Style(s.Background(func() s.Color {
			a.watchModel()
			if t := a.chromeTheme; f.cardOpen && t != nil {
				return field(t).Mix(t.Accent, 0.12)
			}
			return fieldTone
		}))
		theme.Children(func() { ui.Text(i18n.T("编辑主题")).Style(s.FontSize(13), s.TextColor(s.Palette.Text)) })
		theme.OnClick(func() {
			f.cardOpen = !f.cardOpen
		})

		ui.Spacer()
		submitDisabled := func() bool {
			a.watchModel()
			return strings.TrimSpace(f.name) == "" && f.folderInfo.existingSpace == nil
		}
		ui.PrimaryButton(func() string {
			a.watchModel()
			if f.folderInfo.existingSpace != nil {
				return i18n.T("切换到此空间")
			}
			return i18n.T("创建空间")
		}).Key("space-submit").Style(s.Height(fieldH), s.Radius(fieldR), s.FontSize(13)).
			Tooltip("Enter").Disabled(submitDisabled).OnClick(func() {
			a.submitSpace()
		})
		cancel := tile(ui.Box().Key("space-cancel"), true).Style(s.Align(s.Center), s.Justify(s.Center)).Style(s.Cursor(s.CursorPointer)).Focusable().
			Role(ui.RoleButton).Label(i18n.T("取消")).Tooltip("Esc")
		cancel.Children(func() { ui.Text(i18n.T("取消")).Style(s.FontSize(13), s.TextColor(s.Palette.Text)) })
		cancel.OnClick(func() {
			a.cancelSpaceForm()
		})
	})
	a.modalView(func() bool { return f.open && f.cardOpen }, func() { a.themeCard(f, form) })
}

// cancelSpaceForm gives up the space being made or edited; the window goes
// back to the space's saved look.
func (a *App) cancelSpaceForm() { a.spaceForm = spaceForm{knob: -1}; a.modelChanged() }

// shortPath writes the home folder as ~.
func shortPath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home) {
		return "~" + p[len(home):]
	}
	return p
}

// draftState fills the content card while a new space is made.
func (a *App) draftState() {
	f := &a.spaceForm
	name := strings.TrimSpace(f.name)
	if name == "" {
		name = i18n.T("新空间")
	}
	if f.cardOpen {
		// The theme card stands over the content; the card stays blank.
		ui.Spacer()
		return
	}
	ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
		spaceGlyph(f.icon, f.symbol, name, 40, s.Palette.Accent)
		ui.Text(name).Style(s.FontSize(20), s.FontWeight(s.Bold))
		if f.root != "" {
			ui.Text(shortPath(f.root)).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.MaxWidth(440), s.SingleLine(true))
			if f.folderInfo.existingSpace != nil {
				ui.Text(i18n.T("此文件夹已关联空间，按 Enter 直接切换。")).Style(s.TextColor(s.Palette.TextMuted))
			} else {
				ui.Text(i18n.T("就地使用此文件夹，不拷贝文件；按 Enter 创建。")).Style(s.TextColor(s.Palette.TextMuted))
			}
		} else {
			ui.Text(i18n.T("命名空间、挑选颜色，按 Enter 创建。")).Style(s.TextColor(s.Palette.TextMuted))
		}
	})
}
