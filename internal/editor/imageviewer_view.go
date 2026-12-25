package editor

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/canvasinput"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	uiglass "github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// View renders the full-viewport image viewer dialog with Gaussian blur
// backdrop, native Liquid Glass floating pill controls, and unified
// View / Crop / Transform / Caption / Annotation modes.
func (v *ImageViewer) View(page Page, cache map[string]ImageResource) {
	c := ui.Current()
	if !v.open || !v.hasVisual() {
		*v = ImageViewer{}
		return
	}

	ww, wh := c.Size().Get().Width, c.Size().Get().Height
	ww, wh = max(320, ww), max(240, wh)
	open := ui.NewSignal(true)
	updates := ui.NewSignal(uint64(0))
	changed := func() { updates.Set(updates.Peek() + 1) }

	ui.Watch(open.Get, func(on, _ bool) {
		if !on {
			// Escape unwinds confirm dialog, sub-panels, and edit modes cleanly before closing.
			if v.pendingConfirm != nil {
				v.pendingConfirm = nil
				changed()
				open.Set(true)
				return
			}
			if v.captionOpen {
				v.captionOpen = false
				changed()
				open.Set(true)
				return
			}
			if v.transformOpen {
				v.transformOpen = false
				changed()
				open.Set(true)
				return
			}
			if v.mode == viewerModeAnnotate {
				if v.ann.textEditing {
					v.ann.cancelText()
				} else {
					v.exitAnnotate()
				}
				changed()
				open.Set(true)
				return
			}
			if v.mode == viewerModeCrop && !v.crop.direct {
				v.exitCrop()
				changed()
				open.Set(true)
				return
			}
			v.Close()
		}
	})

	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		t := c.Theme()
		panel.Key("image-preview")
		backdropTint := s.RGBA(0, 0, 0, 0.20)
		if t.Dark {
			backdropTint = s.RGBA(0, 0, 0, 0.30)
		}
		backdrop.
			Style(s.Background(s.Transparent), s.Padding(0)).
			Material(uiglass.Blur{Radius: 12}).
			Draw(func(pt *ui.Painter, r ui.Rect) {
				pt.Fill(r, backdropTint, 0)
			})

		panel.
			Style(s.Width(ww), s.Height(wh), s.Padding(0), s.Radius(0), s.Background(s.Transparent), s.Position(s.Relative)).
			Label(i18n.T("图片预览"))

		// Stage switches seamlessly between View/Annotate stage and interactive Crop stage.
		ui.DynamicOn(func() bool { updates.Get(); return v.mode == viewerModeCrop }, func(cropping bool) {
			if cropping {
				v.renderCropStage(ww, wh, updates)
			} else {
				v.renderStage(ww, wh, updates, open, cache)
			}
		})

		// Top floating Liquid Glass title pill (shows filename/caption, or crop dimensions).
		ui.Box().Key("image-viewer-title-host").
			Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(18), s.Align(s.Center), s.Justify(s.Center)).
			PassThrough(true).
			Children(func() {
				look := ImageHUDLookOf(c.Theme(), page)
				pill := ui.Row().Key("image-viewer-name-pill").
					Style(s.Height(28), s.Padding(0, 12), s.Gap(8), s.MaxWidth(min(float32(520), ww-48)), s.Align(s.Center), s.Justify(s.Center))
				styleImageHUDGlass(pill, look, 14, false)
				pill.Children(func() {
					ui.Text(func() string {
						updates.Get()
						if v.mode == viewerModeCrop {
							r := v.crop.nativeCropRect()
							return fmt.Sprintf("%s · %d × %d", i18n.T("裁剪图片"), r.Dx(), r.Dy())
						}
						cur := v.currentItem()
						capText := strings.TrimSpace(cur.Caption)
						if capText != "" && !isDefaultImageAlt(capText, cur.Src) {
							return v.name + " · " + capText
						}
						return v.name
					}).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(look.MutedInk), s.SingleLine(true))
				})
			})

		// Inline text editor positioned over the image when placing a text annotation.
		type inlineTextKey struct {
			editing  bool
			color    s.Color
			fontSize float32
		}
		ui.DynamicOn(func() inlineTextKey {
			updates.Get()
			return inlineTextKey{
				editing:  v.mode == viewerModeAnnotate && v.ann.textEditing,
				color:    v.ann.textColor,
				fontSize: v.ann.textFontSize,
			}
		}, func(k inlineTextKey) {
			if !k.editing {
				return
			}
			v.renderInlineTextInput(ww, wh, updates)
		})

		// Floating bottom Liquid Glass capsule toolbar: automatically switches
		// between View (+ inline Transform/Caption sub-bars), Crop, and Annotate.
		ui.Box().Key("image-viewer-bar-host").
			Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(28), s.Align(s.Center), s.Justify(s.Center)).
			PassThrough(true).
			Children(func() {
				ui.DynamicOn(func() viewerMode { updates.Get(); return v.mode }, func(m viewerMode) {
					switch m {
					case viewerModeAnnotate:
						v.renderAnnotateBars(page, ww, wh, updates)
					case viewerModeCrop:
						v.renderCropBars(page, updates, open, cache)
					default:
						v.renderViewBars(page, ww, wh, updates, open, cache)
					}
				})
			})

		// Multi-reference overwrite secondary confirmation modal.
		ui.DynamicOn(func() bool { updates.Get(); return v.pendingConfirm != nil }, func(show bool) {
			if !show || v.pendingConfirm == nil {
				return
			}
			v.renderOverwriteConfirm(page, ww, wh, updates)
		})
	})
}

func (v *ImageViewer) renderOverwriteConfirm(page Page, w, h float32, updates *ui.Signal[uint64]) {
	c := ui.Current()
	changed := func() { updates.Set(updates.Peek() + 1) }
	t := c.Theme()
	look := ImageHUDLookOf(t, page)
	pal := glassMenuColors(t, page)
	st := v.pendingConfirm
	if st == nil {
		return
	}

	scrim := ui.Box().Key("image-overwrite-confirm-scrim").
		Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(w), s.Height(h),
			s.Background(s.RGBA(0, 0, 0, 0.28)),
			s.Align(s.Center), s.Justify(s.Center),
		)
	scrim.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerRelease && ev.Button == 0 {
			v.pendingConfirm = nil
			changed()
		}
	})
	scrim.Children(func() {
		card := ui.Column().Key("image-overwrite-confirm-card").
			Style(s.Width(min(float32(456), w-40)), s.Padding(18, 20), s.Gap(12)).
			Role(ui.RoleDialog).Label(i18n.T("多处引用确认"))
		styleImageHUDGlass(card, look, 16, false)
		card.OnPointer(func(ui.PointerEvent) {}) // stop backdrop click propagation
		card.Children(func() {
			title := fmt.Sprintf(i18n.T("该图片在当前空间中有 %d 处引用"), max(2, st.refCount))
			ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(look.Ink))

			if len(st.refs) > 0 {
				listBg := s.RGBA(0, 0, 0, 0.035)
				curBadgeBg := look.Accent.Alpha(0.14)
				curBadgeFg := look.Accent
				if t.Dark {
					listBg = s.RGBA(255, 255, 255, 0.045)
					curBadgeBg = look.Accent.Alpha(0.30)
					curBadgeFg = look.Ink
				}
				listBox := ui.Box().Key("image-overwrite-confirm-refbox").
					Style(
						s.Width(s.Percent(100)), s.Padding(6, 6), s.Radius(10),
						s.Background(listBg), s.BorderWidth(1), s.BorderColor(pal.sep),
						s.Overflow(s.Clip),
					)
				listBox.Children(func() {
					ui.ScrollView().Key("image-overwrite-confirm-refs").
						Style(s.Width(s.Percent(100)), s.MaxHeight(188)).
						Children(func() {
							ui.Column().Style(s.Width(s.Percent(100)), s.Gap(2)).Children(func() {
								for i, ref := range st.refs {
									row := ui.Row().Key(fmt.Sprintf("ref-row-%d", i)).
										Style(s.Width(s.Percent(100)), s.Height(30), s.Padding(0, 8), s.Radius(7), s.Gap(8), s.Align(s.Center))
									if ref.IsCurrent {
										row.Style(s.Background(pal.hoverBg))
									}
									row.Children(func() {
										ic := iconFileDoc
										if ref.IsCard {
											ic = iconLayers
										}
										ui.Icon(ic).Style(s.FontSize(14), s.TextColor(look.MutedInk), s.Shrink(0))
										ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip)).Children(func() {
											ui.Text(ref.Title).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(look.Ink), s.SingleLine(true))
										})
										if ref.Subtext != "" || ref.Count > 1 || ref.IsCurrent {
											ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Shrink(0)).Children(func() {
												if ref.Subtext != "" {
													ui.Text(ref.Subtext).Style(s.FontSize(11), s.TextColor(look.MutedInk), s.NoWrap(true))
												}
												if ref.Count > 1 {
													ui.Box().Style(s.Padding(1, 6), s.Radius(8), s.Background(pal.hoverBg)).Children(func() {
														ui.Text(fmt.Sprintf("×%d", ref.Count)).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(look.MutedInk), s.NoWrap(true))
													})
												}
												if ref.IsCurrent {
													ui.Box().Key("ref-current-badge").Style(s.Padding(1, 6), s.Radius(6), s.Background(curBadgeBg)).Children(func() {
														ui.Text(i18n.T("当前")).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(curBadgeFg), s.NoWrap(true))
													})
												}
											})
										}
									})
								}
							})
						})
				})
			}

			ui.Row().Style(s.Width(s.Percent(100)), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Padding(4, 0, 0, 0)).Children(func() {
				cancelBtn := ui.ButtonBase().Key("confirm-overwrite-cancel").
					Style(s.Height(32), s.Padding(0, 12), s.Radius(16), s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(1), s.BorderColor(pal.sep), s.Cursor(s.CursorPointer)).
					Style(s.Hover(s.Background(pal.hoverBg))).
					Label(i18n.T("取消")).KeepFocus()
				cancelBtn.Children(func() {
					ui.Text(i18n.T("取消")).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(look.Ink), s.NoWrap(true))
				})
				cancelBtn.OnClick(func() {
					v.pendingConfirm = nil
					changed()
				})

				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					curBtn := ui.ButtonBase().Key("confirm-overwrite-current").
						Style(s.Height(32), s.Padding(0, 12), s.Radius(16), s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(1), s.BorderColor(pal.sep), s.Background(pal.hoverBg), s.Cursor(s.CursorPointer)).
						Style(s.Hover(s.Background(pal.quickActiveBg))).
						Label(i18n.T("仅覆盖当前引用")).KeepFocus()
					curBtn.Children(func() {
						ui.Text(i18n.T("仅覆盖当前引用")).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(look.Ink), s.NoWrap(true))
					})
					curBtn.OnClick(func() {
						if st.onChoice != nil {
							st.onChoice(ImageOverwriteCurrent)
						}
					})

					allBtn := ui.ButtonBase().Key("confirm-overwrite-all").
						Style(s.Height(32), s.Padding(0, 14), s.Radius(16), s.Align(s.Center), s.Justify(s.Center), s.Background(look.Accent), s.Hover(s.Background(look.AccentHover)), s.Cursor(s.CursorPointer)).
						Label(i18n.T("覆盖全部引用")).KeepFocus()
					allBtn.Children(func() {
						ui.Text(i18n.T("覆盖全部引用")).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(look.OnAccent), s.NoWrap(true))
					})
					allBtn.OnClick(func() {
						if st.onChoice != nil {
							st.onChoice(ImageOverwriteAll)
						}
					})
				})
			})
		})
	})
}

func (v *ImageViewer) renderCropStage(w, h float32, updates *ui.Signal[uint64]) {
	changed := func() { updates.Set(updates.Peek() + 1) }
	k := &v.crop
	if k.bitmap == nil {
		return
	}
	iw, ih := k.bitmap.Size()
	areaW, areaH := max(80, w-80), max(80, h-220)
	scale := min(float32(1), areaW/float32(max(1, iw)), areaH/float32(max(1, ih)))
	pw, ph := float32(iw)*scale, float32(ih)*scale
	ox, oy := (w-pw)/2, (h-ph)/2-14

	root := ui.Box().Key("crop-stage-host").
		Style(s.Width(w), s.Height(h), s.Position(s.Relative), s.Overflow(s.Clip))

	root.Children(func() {
		stage := ui.Box().Key("crop-stage").
			Style(s.Position(s.Absolute), s.Left(ox), s.Top(oy), s.Width(pw), s.Height(ph))
		stage.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Shadow(r, 6, 0, 12, 34, 0, s.RGBA(0, 0, 0, 0.28))
			p.Image(k.bitmap, r, ui.Contain)
			f := ui.Rect{
				X: r.X + k.x0*scale,
				Y: r.Y + k.y0*scale,
				W: (k.x1 - k.x0) * scale,
				H: (k.y1 - k.y0) * scale,
			}
			shade := s.RGBA(0, 0, 0, 0.52)
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: f.Y - r.Y}, shade, 0)
			p.Fill(ui.Rect{X: r.X, Y: f.Y + f.H, W: r.W, H: r.Y + r.H - f.Y - f.H}, shade, 0)
			p.Fill(ui.Rect{X: r.X, Y: f.Y, W: f.X - r.X, H: f.H}, shade, 0)
			p.Fill(ui.Rect{X: f.X + f.W, Y: f.Y, W: r.X + r.W - f.X - f.W, H: f.H}, shade, 0)
			cropWhite := s.RGB(255, 255, 255)
			p.Border(f, cropWhite, 1.5, 0)
			for i := float32(1); i < 3; i++ {
				p.Line(f.X+f.W*i/3, f.Y, f.X+f.W*i/3, f.Y+f.H, 1, cropWhite.Alpha(0.42))
				p.Line(f.X, f.Y+f.H*i/3, f.X+f.W, f.Y+f.H*i/3, 1, cropWhite.Alpha(0.42))
			}
		})
		ui.Effect(func() { updates.Get(); stage.Repaint() })

		stage.Children(func() {
			inside := ui.Box().Key("crop-move").
				Style(s.Position(s.Absolute), s.Cursor(s.CursorMove)).
				Label(i18n.T("移动裁剪框")).Focusable()
			ui.Effect(func() {
				updates.Get()
				inside.Style(
					s.Left(k.x0*scale),
					s.Top(k.y0*scale),
					s.Width((k.x1-k.x0)*scale),
					s.Height((k.y1-k.y0)*scale),
				)
			})
			dragBy(inside, func(dx, dy float32) {
				k.move(dx/scale, dy/scale)
				changed()
			}, nil)
			inside.OnKey(func(ev ui.KeyEvent) bool {
				step := float32(10)
				switch ev.Key {
				case ui.KeyLeft:
					k.move(-step, 0)
				case ui.KeyRight:
					k.move(step, 0)
				case ui.KeyUp:
					k.move(0, -step)
				case ui.KeyDown:
					k.move(0, step)
				default:
					return false
				}
				changed()
				return true
			})

			cropWhite := s.RGB(255, 255, 255)
			for i := range 4 {
				idx := i
				cursor := s.CursorResizeNWSE
				if idx == 1 || idx == 3 {
					cursor = s.CursorResizeNESW
				}
				handle := ui.Box().Key(fmt.Sprintf("crop-corner-%d", idx)).
					Style(
						s.Position(s.Absolute), s.Width(14), s.Height(14), s.Radius(4),
						s.Background(cropWhite), s.BorderWidth(1.5), s.BorderColor(s.Palette.Accent),
						s.Cursor(cursor),
					).
					Label(i18n.T("调整裁剪框"))
				ui.Effect(func() {
					updates.Get()
					x, y := k.x0, k.y0
					if idx == 1 || idx == 2 {
						x = k.x1
					}
					if idx >= 2 {
						y = k.y1
					}
					handle.Style(s.Left(x*scale-7), s.Top(y*scale-7))
				})
				dragBy(handle, func(dx, dy float32) {
					k.resize(idx, dx/scale, dy/scale)
					changed()
				}, nil)
			}
		})
	})
}

func (v *ImageViewer) renderCropBars(page Page, updates *ui.Signal[uint64], open *ui.Signal[bool], cache map[string]ImageResource) {
	c := ui.Current()
	changed := func() { updates.Set(updates.Peek() + 1) }
	t := c.Theme()
	look := ImageHUDLookOf(t, page)
	pal := glassMenuColors(t, page)

	ui.Column().Key("image-crop-bars").Style(s.Align(s.Center), s.Gap(8)).Children(func() {
		// Upper Liquid Glass pill: aspect ratio presets.
		ratioBar := ui.Row().Key("image-crop-ratio-bar").
			Style(s.Height(36), s.Padding(0, 8), s.Gap(3), s.Align(s.Center))
		styleImageHUDGlass(ratioBar, look, 18, false)
		ratioBar.Children(func() {
			ui.DynamicOn(func() string { updates.Get(); return v.crop.aspectKey }, func(activeKey string) {
				for _, preset := range cropAspectPresets {
					p := preset
					active := activeKey == p.key
					lbl := p.label
					if p.key == "" || p.key == "orig" {
						lbl = i18n.T(p.label)
					}
					btn := ui.ButtonBase().Key("crop-ratio-"+p.key).
						Style(s.Height(26), s.Padding(0, 9), s.Radius(13), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
						Label(lbl).KeepFocus()
					if active {
						btn.Style(s.Background(pal.quickActiveBg))
					}
					btn.Style(s.Hover(s.Background(pal.hoverBg)))
					ink := look.Ink
					if active {
						ink = pal.quickActiveInk
					}
					btn.Children(func() {
						ui.Text(lbl).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(ink), s.NoWrap(true))
					})
					btn.OnClick(func() {
						v.crop.setAspect(p.key, p.ratio)
						changed()
					})
				}
			})
		})

		// Lower Liquid Glass pill: Reset, Overwrite Original toggle, Cancel, Crop.
		mainBar := ui.Row().Key("image-crop-bar").
			Style(s.Height(48), s.Padding(0, 10), s.Gap(6), s.Align(s.Center)).
			Role(ui.RoleToolbar).Label(i18n.T("裁剪工具"))
		styleImageHUDGlass(mainBar, look, 24, false)
		mainBar.Children(func() {
			resetBtn := ui.ButtonBase().Key("crop-reset").
				Style(s.Height(32), s.Padding(0, 10), s.Radius(16), s.Gap(5), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
				Style(s.Hover(s.Background(pal.hoverBg))).
				Label(i18n.T("重置")).KeepFocus()
			resetBtn.Children(func() {
				ui.Icon(iconFit).Style(s.FontSize(15), s.TextColor(look.Ink))
				ui.Text(i18n.T("重置")).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(look.Ink), s.NoWrap(true))
			})
			resetBtn.OnClick(func() {
				v.crop.reset()
				changed()
			})

			viewerDivider(pal, 22)

			type cropControlState struct {
				canOver   bool
				overwrite bool
				whole     bool
			}
			ui.DynamicOn(func() cropControlState {
				updates.Get()
				return cropControlState{
					canOver:   v.crop.canOverwrite,
					overwrite: v.crop.overwrite,
					whole:     v.crop.isWhole(),
				}
			}, func(st cropControlState) {
				if v.refInfo.Draft {
					ui.Text(i18n.T("应用到草稿")).Style(s.FontSize(12), s.TextColor(look.MutedInk), s.NoWrap(true))
				} else if st.canOver {
					ovBtn := ui.ButtonBase().Key("crop-overwrite").
						Style(s.Height(32), s.Padding(0, 11), s.Radius(16), s.Gap(5), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
						Label(i18n.T("覆盖原图")).Tooltip(i18n.T("原图将保留在「最近删除」和系统废纸篓中")).KeepFocus()
					if st.overwrite {
						ovBtn.Style(s.Background(pal.quickActiveBg), s.Hover(s.Background(pal.hoverBg)))
					} else {
						ovBtn.Style(s.BorderWidth(1), s.BorderColor(pal.sep), s.Hover(s.Background(pal.hoverBg)))
					}
					ink := look.Ink
					if st.overwrite {
						ink = pal.quickActiveInk
					}
					ovBtn.Children(func() {
						if st.overwrite {
							ui.Icon(iconCheck).Style(s.FontSize(14), s.TextColor(ink))
						}
						ui.Text(i18n.T("覆盖原图")).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(ink), s.NoWrap(true))
					})
					ovBtn.OnClick(func() {
						v.crop.overwrite = !v.crop.overwrite
						changed()
					})
				} else if v.lightboxOpts.ImageRefStatus != nil {
					ui.Text(i18n.T("多处引用或外部图片，将另存为副本")).
						Style(s.FontSize(12), s.TextColor(look.MutedInk), s.Padding(0, 4), s.NoWrap(true))
				}

				viewerDivider(pal, 22)

				cancelBtn := ui.ButtonBase().Key("crop-cancel").
					Style(s.Height(32), s.Padding(0, 12), s.Radius(16), s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(1), s.BorderColor(pal.sep), s.Cursor(s.CursorPointer)).
					Style(s.Hover(s.Background(pal.hoverBg))).
					Label(i18n.T("取消")).Tooltip(i18n.T("取消 (Esc)")).KeepFocus()
				cancelBtn.Children(func() {
					ui.Text(i18n.T("取消")).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(look.Ink), s.NoWrap(true))
				})
				cancelBtn.OnClick(func() {
					if v.crop.direct {
						open.Set(false)
					} else {
						v.exitCrop()
						changed()
					}
				})

				applyBtn := ui.ButtonBase().Key("crop-apply").
					Style(s.Height(32), s.Padding(0, 14), s.Radius(16), s.Gap(5), s.Align(s.Center), s.Justify(s.Center)).
					Label(i18n.T("裁剪")).Disabled(st.whole).KeepFocus()
				if !st.whole {
					applyBtn.Style(s.Background(look.Accent), s.Hover(s.Background(look.AccentHover)), s.Cursor(s.CursorPointer))
				} else {
					applyBtn.Style(s.Background(pal.hoverBg), s.Cursor(s.CursorDefault))
				}
				applyInk := look.OnAccent
				if st.whole {
					applyInk = pal.disabled
				}
				applyBtn.Children(func() {
					ui.Icon(iconCrop).Style(s.FontSize(14), s.TextColor(applyInk))
					ui.Text(i18n.T("裁剪")).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(applyInk), s.NoWrap(true))
				})
				if !st.whole {
					applyBtn.OnClick(func() {
						v.requestCrop(open, cache, changed)
					})
				}
			})
		})
	})
}

func (v *ImageViewer) renderStage(w, h float32, updates *ui.Signal[uint64], open *ui.Signal[bool], cache map[string]ImageResource) {
	c := ui.Current()
	dark := c.Theme().Dark
	changed := func() { updates.Set(updates.Peek() + 1) }

	canvas := ui.Box().Key("preview-canvas").
		Style(s.Width(w), s.Height(h), s.Overflow(s.Clip)).
		Focusable().Role(ui.RoleImage).Label(i18n.T("图片预览画布：滚轮缩放，拖动平移"))

	winActive := c.WindowActive()
	winHidden := c.WindowHidden()
	ui.Effect(func() {
		updates.Get()
		_ = winActive.Get()
		_ = winHidden.Get()
		_ = c.Theme()
		_ = c.Preferences().ReduceMotion
		if v.mode == viewerModeAnnotate {
			if v.ann.tool == annotateToolText {
				canvas.Style(s.Cursor(s.CursorText))
			} else {
				canvas.Style(s.Cursor(s.CursorCrosshair))
			}
		} else {
			canvas.Style(s.Cursor(s.CursorGrab), s.Pressed(s.Cursor(s.CursorGrabbing)))
		}
		canvas.Repaint()
	})

	var (
		panning   bool
		panMoved  bool
		panLast   ui.Point
		pressPt   ui.Point
		pressInIm bool
	)
	stageLocal := func(winPt ui.Point) ui.Point {
		b := canvas.Bounds()
		return ui.Point{X: winPt.X - b.X, Y: winPt.Y - b.Y}
	}
	screenToImage := func(pt ui.Point) ui.Point {
		sc := v.scaleFor(w, h)
		pan := v.pan
		if v.shownScale > 0 {
			sc = v.shownScale
			pan = v.shownPan
		}
		imgRect := v.imageRectOnStage(ui.Rect{W: w, H: h}, sc, pan)
		return ui.Point{
			X: (pt.X - imgRect.X) / max(0.0001, sc),
			Y: (pt.Y - imgRect.Y) / max(0.0001, sc),
		}
	}

	canvas.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 0 {
			return
		}
		local := stageLocal(ev.Window)
		if v.mode == viewerModeAnnotate {
			switch ev.Kind {
			case ui.PointerPress:
				if v.ann.textEditing {
					v.ann.commitText()
					changed()
					return
				}
				sc := v.scaleFor(w, h)
				imgRect := v.imageRectOnStage(ui.Rect{W: w, H: h}, sc, v.pan)
				if local.X < imgRect.X || local.X > imgRect.X+imgRect.W || local.Y < imgRect.Y || local.Y > imgRect.Y+imgRect.H {
					return
				}
				imgPt := screenToImage(local)
				fitSc := v.fitScaleFor(w, h)
				if v.ann.tool == annotateToolText {
					v.ann.textEditing = true
					v.ann.textPos = imgPt
					v.ann.textDraft = ""
					v.ann.textFontSize = v.ann.textSizePx(fitSc)
					v.ann.textColor = v.ann.currentColor()
					changed()
					return
				}
				v.ann.beginStroke(imgPt, fitSc)
				canvas.Repaint()
			case ui.PointerMove:
				if !v.ann.drawing {
					return
				}
				imgPt := screenToImage(local)
				constrain := c.Modifiers()&ui.Shift != 0
				v.ann.updateStroke(imgPt, constrain)
				canvas.Repaint()
			case ui.PointerRelease:
				if v.ann.finishStroke() {
					changed()
				}
			case ui.PointerCancel:
				if v.ann.drawing {
					v.ann.drawing = false
					v.ann.draft = annotationItem{}
					canvas.Repaint()
				}
			}
			return
		}

		// View mode pointer handling: double-click toggles zoom, drag pans, quick click outside closes.
		switch ev.Kind {
		case ui.PointerPress:
			sc := v.scaleFor(w, h)
			inImg := v.pointInDisplayedImage(ui.Rect{W: w, H: h}, local, sc, v.pan)
			if ev.Clicks == 2 && inImg {
				fit := v.fitScaleFor(w, h)
				if sc > fit*1.25 {
					v.zoom, v.actual, v.pan = 0, false, ui.Point{}
				} else {
					v.zoom = min(viewerMaxScale, max(fit*2, 1.5))
					v.actual = math.Abs(float64(v.zoom-1)) < 0.005
					v.pan = ui.Point{}
				}
				changed()
				return
			}
			panning = true
			panMoved = false
			panLast = ev.Window
			pressPt = local
			pressInIm = inImg
		case ui.PointerMove:
			if !panning {
				return
			}
			dx, dy := ev.Window.X-panLast.X, ev.Window.Y-panLast.Y
			panLast = ev.Window
			if abs32(local.X-pressPt.X) > 3 || abs32(local.Y-pressPt.Y) > 3 {
				panMoved = true
			}
			if (pressInIm || panMoved) && (dx != 0 || dy != 0) {
				v.pan.X += dx
				v.pan.Y += dy
				v.clampPan(w, h)
				v.shownPan = v.pan
				canvas.Repaint()
			}
		case ui.PointerRelease:
			wasMoved, wasInImg := panMoved, pressInIm
			panning, panMoved, pressInIm = false, false, false
			if !wasInImg && !wasMoved {
				if v.transformOpen || v.captionOpen {
					v.transformOpen = false
					v.captionOpen = false
					changed()
				} else {
					open.Set(false)
				}
			}
		case ui.PointerCancel:
			panning, panMoved, pressInIm = false, false, false
		}
	})

	handleCanvasInput := canvasinput.Handler(func(ev canvasinput.Event) bool {
		defer changed()
		if ev.Kind == canvasinput.Zoom {
			v.zoomAt(v.scaleFor(w, h)*ev.Scale, ev.X, ev.Y, w, h)
			v.shownScale = v.scaleFor(w, h)
			v.shownPan = v.pan
			return true
		}
		if ev.Kind == canvasinput.Scroll {
			v.zoomAt(v.scaleFor(w, h)*float32(math.Exp(-float64(ev.DY)*.0022)), ev.X, ev.Y, w, h)
			return true
		}
		if ev.Kind == canvasinput.KeyDown {
			if v.mode == viewerModeAnnotate {
				if ev.Key == ui.KeyZ && (ev.Mods == ui.Cmd || ev.Mods == ui.Ctrl) {
					return v.ann.undo()
				}
				if (ev.Key == ui.KeyZ && (ev.Mods == ui.Cmd|ui.Shift || ev.Mods == ui.Ctrl|ui.Shift)) ||
					(ev.Key == ui.KeyY && (ev.Mods == ui.Cmd || ev.Mods == ui.Ctrl)) {
					return v.ann.redo()
				}
				if ev.Key == ui.KeyEscape {
					if v.ann.textEditing {
						v.ann.cancelText()
					} else {
						v.exitAnnotate()
					}
					return true
				}
				return false
			}
			switch ev.Key {
			case ui.KeyEqual:
				v.zoomAt(viewerZoomStepIn(v.scaleFor(w, h)), w/2, h/2, w, h)
			case ui.KeyMinus:
				minSc := min(viewerMinScale, v.fitScaleFor(w, h))
				v.zoomAt(viewerZoomStepOut(v.scaleFor(w, h), minSc), w/2, h/2, w, h)
			case ui.KeyLeft:
				if len(v.gallery) > 1 && v.zoom == 0 && !v.actual {
					v.switchImage(-1, updates, cache)
					return true
				}
				v.pan.X += 32
			case ui.KeyRight:
				if len(v.gallery) > 1 && v.zoom == 0 && !v.actual {
					v.switchImage(1, updates, cache)
					return true
				}
				v.pan.X -= 32
			case ui.KeyUp:
				v.pan.Y += 32
			case ui.KeyDown:
				v.pan.Y -= 32
			case ui.Key0:
				v.resetTransform()
			case ui.KeyR:
				v.requestTransform(ImageRotateCW, cache, changed)
			case ui.KeyC:
				if v.canCropCurrent() {
					v.enterCrop(false)
				}
			case ui.KeyA:
				v.enterAnnotate(dark)
			default:
				return false
			}
			v.clampPan(w, h)
			return true
		}
		return false
	})
	handleCanvasInput.Keys(canvas)
	handleCanvasInput.Gestures(canvas)

	canvas.Draw(func(p *ui.Painter, r ui.Rect) {
		awake := winActive.Peek() && !winHidden.Peek()
		v.clampPan(w, h)
		targetScale := v.scaleFor(w, h)
		targetPan := v.pan
		targetRot := float32(v.rotation)
		now := p.Now()
		if v.openedAt.IsZero() {
			v.openedAt = now
		}
		reduceMotion := c.Preferences().ReduceMotion
		annotating := v.mode == viewerModeAnnotate
		if v.shownScale <= 0 || reduceMotion || annotating {
			v.shownScale, v.shownPan, v.shownRotation, v.zoomAtTime = targetScale, targetPan, targetRot, now
		} else {
			dt := now.Sub(v.zoomAtTime).Seconds()
			v.zoomAtTime = now
			if dt > 0 && dt < 0.25 {
				alpha := 1 - float32(math.Exp(-dt/0.036))
				v.shownScale += (targetScale - v.shownScale) * alpha
				v.shownPan.X += (targetPan.X - v.shownPan.X) * alpha
				v.shownPan.Y += (targetPan.Y - v.shownPan.Y) * alpha
				rotDiff := targetRot - v.shownRotation
				for rotDiff > 180 {
					rotDiff -= 360
				}
				for rotDiff < -180 {
					rotDiff += 360
				}
				v.shownRotation += rotDiff * alpha
			}
			if math.Abs(float64(targetScale-v.shownScale)) < 0.0015 &&
				math.Abs(float64(targetPan.X-v.shownPan.X)) < 0.35 &&
				math.Abs(float64(targetPan.Y-v.shownPan.Y)) < 0.35 &&
				math.Abs(float64(targetRot-v.shownRotation)) < 0.25 {
				v.shownScale, v.shownPan, v.shownRotation = targetScale, targetPan, targetRot
			} else if awake {
				p.RepaintNext()
			}
		}
		if awake && !reduceMotion && !v.openedAt.IsZero() && v.origin.W > 0 && v.origin.H > 0 {
			if elapsed := now.Sub(v.openedAt); elapsed >= 0 && elapsed < 160*time.Millisecond {
				p.RepaintNext()
			}
		}

		scale, pan, rot := v.shownScale, v.shownPan, v.shownRotation
		if scale <= 0 {
			scale = targetScale
		}
		dst := v.imageRectOnStage(r, scale, pan)
		if !annotating && !reduceMotion && !v.openedAt.IsZero() && v.origin.W > 0 && v.origin.H > 0 {
			const heroDur = 160 * time.Millisecond
			if elapsed := p.Now().Sub(v.openedAt); elapsed >= 0 && elapsed < heroDur {
				u := float32(elapsed) / float32(heroDur)
				inv := 1 - u
				k := 1 - inv*inv*inv
				dst = ui.Rect{
					X: v.origin.X + (dst.X-v.origin.X)*k,
					Y: v.origin.Y + (dst.Y-v.origin.Y)*k,
					W: v.origin.W + (dst.W-v.origin.W)*k,
					H: v.origin.H + (dst.H-v.origin.H)*k,
				}
			}
		}

		drawImage := func() {
			p.Shadow(dst, 6, 0, 12, 34, 0, s.RGBA(0, 0, 0, 0.26))
			if bitmap := v.bitmapFor(p.Theme().Dark); bitmap != nil {
				if !annotating && awake && !reduceMotion {
					res := ImageResource{Bitmap: bitmap, Frames: v.frames, Delays: v.delays, LoopCount: v.loopCount, LoadedAt: v.openedAt}
					bitmap = res.playbackBitmap(p, bitmap)
				}
				p.Image(bitmap, dst, ui.Contain)
			} else if svg := v.svgFor(p.Theme().Dark); svg != nil {
				p.Image(svg, snapSVGRect(dst), ui.Contain)
			}
			if annotating {
				p.Clip(dst, 0, func() {
					paintAnnotations(p, v.ann.items, ui.Point{X: dst.X, Y: dst.Y}, scale)
					if v.ann.drawing {
						paintAnnotationItem(p, v.ann.draft, ui.Point{X: dst.X, Y: dst.Y}, scale)
					}
				})
				p.Border(dst, p.Theme().Accent.Alpha(0.55), 1, 2)
			}
		}

		if !annotating && math.Abs(float64(rot)) > 0.05 {
			cx, cy := dst.X+dst.W/2, dst.Y+dst.H/2
			p.Transform(ui.Rotation(rot).Around(cx, cy), drawImage)
		} else {
			drawImage()
		}
	})
}

func (v *ImageViewer) renderInlineTextInput(w, h float32, updates *ui.Signal[uint64]) {
	c := ui.Current()
	changed := func() { updates.Set(updates.Peek() + 1) }
	sc := v.scaleFor(w, h)
	imgRect := v.imageRectOnStage(ui.Rect{W: w, H: h}, sc, v.pan)
	fs := max(14, min(36, v.ann.textFontSize*sc))
	minW := max(float32(220), fs*9)
	x := imgRect.X + v.ann.textPos.X*sc - 6
	y := imgRect.Y + v.ann.textPos.Y*sc - 6
	x = max(12, min(w-minW-16, x))
	y = max(12, min(h-120, y))

	col := v.ann.textColor
	if col.A == 0 {
		col = v.ann.currentColor()
	}

	it := *c.Theme()
	it.Text = col
	it.TextMuted = col.Alpha(0.58)
	it.Accent = col
	it.Background = s.Transparent

	ui.Themed(&it).Key("annotate-text-theme").Style(s.Position(s.Absolute), s.Left(x), s.Top(y), s.Background(s.Transparent)).Children(func() {
		box := ui.Row().Key("annotate-text-box").
			Style(
				s.MinWidth(minW), s.MaxWidth(max(minW, w-x-20)),
				s.Padding(3, 6), s.Radius(6),
				s.Background(s.Transparent),
				s.BorderWidth(1), s.BorderColor(col.Alpha(0.72)),
			)
		box.Children(func() {
			draftSig := ui.NewSignal(v.ann.textDraft)
			ui.Watch(draftSig.Get, func(val, _ string) {
				v.ann.textDraft = val
			})
			inp := ui.TextInputBase(draftSig).Placeholder(i18n.T("输入批注文字…"))
			inp.Key("annotate-text-input").
				Label(i18n.T("批注文字输入框")).
				FocusRing(false).
				AutoFocus()
			inp.Style(
				s.Grow(1), s.MinWidth(minW-14), s.Height(max(28, fs+10)),
				s.Padding(0, 2), s.FontSize(fs), s.FontWeight(600),
				s.TextColor(col),
				s.Background(s.Transparent), s.BorderWidth(0),
			)
			inp.OnSubmit(func() {
				v.ann.textDraft = draftSig.Peek()
				v.ann.commitText()
				changed()
			})
			inp.OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEscape {
					v.ann.cancelText()
					changed()
					return true
				}
				return false
			})
		})
	})
}

func viewerIconBtn(key string, icon *ui.SVG, label, tip string, look ImageHUDLook, pal glassMenuPalette, active, disabled bool, onClick func()) {
	btn := ui.ButtonBase().Key(key).
		Style(s.Width(34), s.Height(34), s.Radius(17), s.Align(s.Center), s.Justify(s.Center)).
		Label(label).Tooltip(tip).Disabled(disabled).KeepFocus()
	if disabled {
		btn.Style(s.Cursor(s.CursorDefault))
	} else {
		btn.Style(s.Cursor(s.CursorPointer))
		if active {
			btn.Style(s.Background(pal.quickActiveBg))
		}
		btn.Style(s.Hover(s.Background(pal.hoverBg)))
	}
	btn.Style(s.FocusVisible(s.BorderWidth(2), s.BorderColor(s.Palette.Accent)))
	ink := look.Ink
	if disabled {
		ink = pal.disabled
	} else if active {
		ink = pal.quickActiveInk
	}
	btn.Children(func() {
		ui.Icon(icon).Style(s.FontSize(17), s.TextColor(ink))
	})
	if !disabled && onClick != nil {
		btn.OnClick(onClick)
	}
}

func viewerDivider(pal glassMenuPalette, height float32) {
	ui.Box().Style(s.Width(1), s.Height(height), s.Margin(0, 4), s.Background(pal.sep), s.NoShrink(true))
}

func (v *ImageViewer) renderViewBars(page Page, w, h float32, updates *ui.Signal[uint64], open *ui.Signal[bool], cache map[string]ImageResource) {
	c := ui.Current()
	changed := func() { updates.Set(updates.Peek() + 1) }
	t := c.Theme()
	look := ImageHUDLookOf(t, page)
	pal := glassMenuColors(t, page)

	ui.Column().Key("image-viewer-bars").Style(s.Align(s.Center), s.Gap(8)).Children(func() {
		// Contextual upper Liquid Glass sub-bar for Rotate & Flip or Edit Caption.
		type subBarKind uint8
		const (
			subNone subBarKind = iota
			subTransform
			subCaption
		)
		ui.DynamicOn(func() subBarKind {
			updates.Get()
			if v.captionOpen {
				return subCaption
			}
			if v.transformOpen {
				return subTransform
			}
			return subNone
		}, func(kind subBarKind) {
			switch kind {
			case subTransform:
				canPersist := v.canPersistTransform()
				sub := ui.Row().Key("image-viewer-transform-bar").
					Style(s.Height(40), s.Padding(0, 10), s.Gap(4), s.Align(s.Center)).
					Role(ui.RoleToolbar).Label(i18n.T("旋转与翻转"))
				styleImageHUDGlass(sub, look, 20, false)
				sub.Children(func() {
					viewerIconBtn("viewer-rot-cw", iconRotateCw, i18n.T("顺时针旋转 90°"), i18n.T("顺时针旋转 90°"), look, pal, false, false, func() {
						v.requestTransform(ImageRotateCW, cache, changed)
					})
					viewerIconBtn("viewer-rot-ccw", iconRotateCcw, i18n.T("逆时针旋转 90°"), i18n.T("逆时针旋转 90°"), look, pal, false, false, func() {
						v.requestTransform(ImageRotateCCW, cache, changed)
					})
					viewerIconBtn("viewer-rot-180", iconRefreshCW, i18n.T("旋转 180°"), i18n.T("旋转 180°"), look, pal, false, false, func() {
						v.requestTransform(ImageRotate180, cache, changed)
					})
					viewerDivider(pal, 18)
					flipTip := ""
					if !canPersist {
						flipTip = i18n.T("仅本地静态图片支持翻转")
					}
					viewerIconBtn("viewer-flip-h", iconFlipHorizontal, i18n.T("水平翻转"), firstNonEmpty(flipTip, i18n.T("水平翻转")), look, pal, false, !canPersist, func() {
						v.requestTransform(ImageFlipH, cache, changed)
					})
					viewerIconBtn("viewer-flip-v", iconFlipVertical, i18n.T("垂直翻转"), firstNonEmpty(flipTip, i18n.T("垂直翻转")), look, pal, false, !canPersist, func() {
						v.requestTransform(ImageFlipV, cache, changed)
					})
				})
			case subCaption:
				sub := ui.Row().Key("image-viewer-caption-bar").
					Style(s.Height(42), s.Padding(0, 10), s.Gap(8), s.Align(s.Center)).
					Label(i18n.T("编辑图片说明"))
				styleImageHUDGlass(sub, look, 21, false)
				sub.Children(func() {
					ui.Icon(iconMessageSquareText).Style(s.FontSize(15), s.TextColor(look.MutedInk))
					draftSig := ui.NewSignal(v.captionDraft)
					ui.Watch(draftSig.Get, func(val, _ string) {
						v.captionDraft = val
					})
					saveCaption := func() {
						cur := v.currentItem()
						val := strings.TrimSpace(draftSig.Peek())
						if v.setCaption != nil && cur.BlockID != "" && v.setCaption(cur.BlockID, val) {
							if v.galleryIndex >= 0 && v.galleryIndex < len(v.gallery) {
								v.gallery[v.galleryIndex].Caption = val
							}
						}
						v.captionOpen = false
						changed()
					}
					it := *t
					it.Text = look.Ink
					it.TextMuted = look.MutedInk
					it.Accent = look.Accent
					it.Background = s.Transparent
					ui.Themed(&it).Key("viewer-caption-theme").Style(s.Background(s.Transparent)).Children(func() {
						inp := ui.TextInputBase(draftSig).Placeholder(i18n.T("输入图片说明…"))
						inp.Key("viewer-caption-input").Label(i18n.T("图片说明输入框")).FocusRing(false).AutoFocus()
						inp.Style(
							s.Width(min(float32(260), max(float32(140), w-240))), s.Height(28),
							s.Padding(0, 6), s.Radius(6), s.FontSize(13),
							s.TextColor(look.Ink), s.Background(s.Transparent),
							s.BorderWidth(1), s.BorderColor(pal.sep),
						)
						inp.OnSubmit(saveCaption)
						inp.OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEscape {
								v.captionOpen = false
								changed()
								return true
							}
							return false
						})
					})
					cancelBtn := ui.ButtonBase().Key("viewer-caption-cancel").
						Style(s.Height(28), s.Padding(0, 10), s.Radius(14), s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(1), s.BorderColor(pal.sep), s.Cursor(s.CursorPointer)).
						Style(s.Hover(s.Background(pal.hoverBg))).
						Label(i18n.T("取消")).KeepFocus()
					cancelBtn.Children(func() {
						ui.Text(i18n.T("取消")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(look.Ink), s.NoWrap(true))
					})
					cancelBtn.OnClick(func() {
						v.captionOpen = false
						changed()
					})
					saveBtn := ui.ButtonBase().Key("viewer-caption-save").
						Style(s.Height(28), s.Padding(0, 12), s.Radius(14), s.Align(s.Center), s.Justify(s.Center), s.Background(look.Accent), s.Hover(s.Background(look.AccentHover)), s.Cursor(s.CursorPointer)).
						Label(i18n.T("保存")).KeepFocus()
					saveBtn.Children(func() {
						ui.Text(i18n.T("保存")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(look.OnAccent), s.NoWrap(true))
					})
					saveBtn.OnClick(saveCaption)
				})
			}
		})

		// Primary bottom Liquid Glass capsule bar.
		bar := ui.Row().Key("image-viewer-bar").
			Style(s.Height(48), s.Padding(0, 10), s.Gap(4), s.Align(s.Center)).
			Role(ui.RoleToolbar).Label(i18n.T("图片工具"))
		styleImageHUDGlass(bar, look, 24, false)

		bar.Children(func() {
			// Navigation group (Previous / Count / Next).
			canNav := len(v.gallery) > 1
			viewerIconBtn("viewer-prev", iconChevronLeft, i18n.T("上一张"), i18n.T("上一张")+" (←)", look, pal, false, !canNav, func() {
				v.switchImage(-1, updates, cache)
			})
			ui.Text(func() string {
				updates.Get()
				count := max(len(v.gallery), 1)
				if v.pending != nil {
					return fmt.Sprintf("%d / %d…", v.pending.index+1, count)
				}
				return fmt.Sprintf("%d / %d", v.galleryIndex+1, count)
			}).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(look.Ink), s.MinWidth(42), s.TextAlign(s.Center), s.NoWrap(true))
			viewerIconBtn("viewer-next", iconChevronRight, i18n.T("下一张"), i18n.T("下一张")+" (→)", look, pal, false, !canNav, func() {
				v.switchImage(1, updates, cache)
			})

			viewerDivider(pal, 22)

			// Zoom & Reset group.
			ui.DynamicOn(func() int {
				updates.Get()
				sc := v.scaleFor(w, h)
				minSc := min(viewerMinScale, v.fitScaleFor(w, h))
				state := 0
				if sc <= minSc+0.002 {
					state |= 1
				}
				if sc >= viewerMaxScale-0.002 {
					state |= 2
				}
				return state
			}, func(bounds int) {
				atMin := bounds&1 != 0
				atMax := bounds&2 != 0
				viewerIconBtn("viewer-zoom-out", iconZoomOut, i18n.T("缩小图片"), i18n.T("缩小")+" (-)", look, pal, false, atMin, func() {
					defer changed()
					minSc := min(viewerMinScale, v.fitScaleFor(w, h))
					v.zoomAt(viewerZoomStepOut(v.scaleFor(w, h), minSc), w/2, h/2, w, h)
				})
				ui.Text(func() string {
					updates.Get()
					return fmt.Sprintf("%.0f%%", v.scaleFor(w, h)*100)
				}).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(look.Ink), s.MinWidth(46), s.TextAlign(s.Center), s.NoWrap(true))
				viewerIconBtn("viewer-zoom-in", iconZoomIn, i18n.T("放大图片"), i18n.T("放大")+" (+)", look, pal, false, atMax, func() {
					defer changed()
					v.zoomAt(viewerZoomStepIn(v.scaleFor(w, h)), w/2, h/2, w, h)
				})
			})
			viewerIconBtn("viewer-reset", iconFit, i18n.T("重置"), i18n.T("重置")+" (0)", look, pal, false, false, func() {
				defer changed()
				v.resetTransform()
			})

			viewerDivider(pal, 22)

			// Unified image editing group: Rotate & Flip, Crop, Annotate, Edit Caption.
			type toolCaps struct {
				canCrop       bool
				canCaption    bool
				transformOpen bool
				captionOpen   bool
			}
			ui.DynamicOn(func() toolCaps {
				updates.Get()
				return toolCaps{
					canCrop:       v.canCropCurrent(),
					canCaption:    v.canEditCaption(),
					transformOpen: v.transformOpen,
					captionOpen:   v.captionOpen,
				}
			}, func(caps toolCaps) {
				viewerIconBtn("viewer-rotate", iconRotateCw, i18n.T("旋转与翻转"), i18n.T("旋转与翻转")+" (R)", look, pal, caps.transformOpen, false, func() {
					v.transformOpen = !v.transformOpen
					if v.transformOpen {
						v.captionOpen = false
					}
					changed()
				})
				if caps.canCrop {
					viewerIconBtn("viewer-crop", iconCrop, i18n.T("裁剪图片"), i18n.T("裁剪图片")+" (C)", look, pal, false, false, func() {
						if v.enterCrop(false) {
							changed()
						}
					})
				}
				viewerIconBtn("viewer-annotate", iconPencil, i18n.T("批注"), i18n.T("批注")+" (A)", look, pal, false, false, func() {
					if v.enterAnnotate(t.Dark) {
						changed()
					}
				})
				if caps.canCaption {
					viewerIconBtn("viewer-caption", iconMessageSquareText, i18n.T("编辑图片说明"), i18n.T("编辑图片说明"), look, pal, caps.captionOpen, false, func() {
						if v.captionOpen {
							v.captionOpen = false
						} else {
							cur := v.currentItem()
							v.captionDraft = cur.Caption
							if isDefaultImageAlt(strings.TrimSpace(v.captionDraft), cur.Src) {
								v.captionDraft = ""
							}
							v.pending = nil
							v.captionOpen = true
							v.transformOpen = false
						}
						changed()
					})
				}
			})

			viewerDivider(pal, 22)

			// File & Close group (no download button).
			ui.DynamicOn(func() bool { updates.Get(); return v.canRevealSource() }, func(canReveal bool) {
				revealTip := i18n.T("打开源文件")
				if !canReveal {
					revealTip = i18n.T("仅本地图片支持打开源文件")
				}
				viewerIconBtn("viewer-reveal", iconFolderOpen, i18n.T("打开源文件"), revealTip, look, pal, false, !canReveal, func() {
					if v.lightboxOpts.RevealImage != nil {
						v.lightboxOpts.RevealImage(v.src)
					}
				})
			})
			viewerIconBtn("viewer-close", iconClose, i18n.T("关闭"), i18n.T("关闭 (Esc)"), look, pal, false, false, func() {
				open.Set(false)
			})
		})
	})
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (v *ImageViewer) renderAnnotateBars(page Page, w, h float32, updates *ui.Signal[uint64]) {
	c := ui.Current()
	changed := func() { updates.Set(updates.Peek() + 1) }
	t := c.Theme()
	look := ImageHUDLookOf(t, page)
	pal := glassMenuColors(t, page)

	ui.Column().Key("image-annotate-bars").Style(s.Align(s.Center), s.Gap(8)).Children(func() {
		// Upper compact Liquid Glass style pill: color swatches & stroke/text sizes.
		styleBar := ui.Row().Key("image-annotate-style-bar").
			Style(s.Height(36), s.Padding(0, 10), s.Gap(4), s.Align(s.Center))
		styleImageHUDGlass(styleBar, look, 18, false)
		styleBar.Children(func() {
			ui.DynamicOn(func() [2]int {
				updates.Get()
				return [2]int{v.ann.colorIdx, v.ann.sizeIdx}
			}, func(sel [2]int) {
				for idx, sw := range annotateSwatches {
					i := idx
					col := sw.color
					active := sel[0] == i
					btn := ui.ButtonBase().Key(fmt.Sprintf("ann-color-%d", i)).
						Style(s.Width(24), s.Height(24), s.Radius(12), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
						Label(i18n.T(sw.name)).Tooltip(i18n.T(sw.name)).KeepFocus()
					btn.Draw(func(p *ui.Painter, r ui.Rect) {
						cx, cy := r.X+r.W/2, r.Y+r.H/2
						if active {
							var ring ui.Path
							ring.Circle(cx, cy, 10)
							p.StrokePath(&ring, 1.8, pal.ringColor)
						}
						var dot ui.Path
						dot.Circle(cx, cy, 7)
						p.FillPath(&dot, col)
						if col.R > 230 && col.G > 230 && col.B > 230 {
							var rim ui.Path
							rim.Circle(cx, cy, 7)
							p.StrokePath(&rim, 1, s.RGBA(0, 0, 0, 0.22))
						}
					})
					btn.OnClick(func() {
						v.ann.colorIdx = i
						if v.ann.textEditing {
							v.ann.textColor = v.ann.currentColor()
						}
						changed()
					})
				}

				viewerDivider(pal, 16)

				sizeMeta := [3]struct {
					label string
					rad   float32
				}{
					{"细", 3.0},
					{"中", 4.8},
					{"粗", 6.8},
				}
				for idx, sm := range sizeMeta {
					i := idx
					rad := sm.rad
					active := sel[1] == i
					btn := ui.ButtonBase().Key(fmt.Sprintf("ann-size-%d", i)).
						Style(s.Width(26), s.Height(26), s.Radius(13), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
						Label(i18n.T(sm.label)).Tooltip(i18n.T(sm.label)).KeepFocus()
					if active {
						btn.Style(s.Background(pal.quickActiveBg))
					}
					btn.Style(s.Hover(s.Background(pal.hoverBg)))
					btn.Draw(func(p *ui.Painter, r ui.Rect) {
						var dot ui.Path
						dot.Circle(r.X+r.W/2, r.Y+r.H/2, rad)
						dotColor := look.Ink
						if active {
							dotColor = pal.quickActiveInk
						}
						p.FillPath(&dot, dotColor)
					})
					btn.OnClick(func() {
						v.ann.sizeIdx = i
						if v.ann.textEditing {
							v.ann.textFontSize = v.ann.textSizePx(v.fitScaleFor(w, h))
						}
						changed()
					})
				}
			})
		})

		// Lower main Liquid Glass annotation pill: tools, history, Save Copy, Overwrite Original, Exit.
		mainBar := ui.Row().Key("image-annotate-bar").
			Style(s.Height(48), s.Padding(0, 10), s.Gap(4), s.Align(s.Center)).
			Role(ui.RoleToolbar).Label(i18n.T("批注工具"))
		styleImageHUDGlass(mainBar, look, 24, false)
		mainBar.Children(func() {
			type annBarState struct {
				tool     annotateTool
				canUndo  bool
				canRedo  bool
				canClear bool
			}
			ui.DynamicOn(func() annBarState {
				updates.Get()
				return annBarState{
					tool:     v.ann.tool,
					canUndo:  len(v.ann.undoStack) > 0,
					canRedo:  len(v.ann.redoStack) > 0,
					canClear: len(v.ann.items) > 0 || v.ann.textEditing,
				}
			}, func(st annBarState) {
				tools := []struct {
					tool  annotateTool
					key   string
					icon  *ui.SVG
					label string
					tip   string
				}{
					{annotateToolPen, "ann-tool-pen", iconPencil, i18n.T("画笔"), i18n.T("自由画笔")},
					{annotateToolArrow, "ann-tool-arrow", iconArrowUpRight, i18n.T("箭头"), i18n.T("箭头")},
					{annotateToolRect, "ann-tool-rect", iconSquare, i18n.T("矩形"), i18n.T("矩形")},
					{annotateToolEllipse, "ann-tool-ellipse", iconCircle, i18n.T("椭圆"), i18n.T("椭圆")},
					{annotateToolLine, "ann-tool-line", iconMinusLine, i18n.T("直线"), i18n.T("直线")},
					{annotateToolText, "ann-tool-text", iconType, i18n.T("文字"), i18n.T("文字")},
				}
				for _, tm := range tools {
					tl := tm.tool
					viewerIconBtn(tm.key, tm.icon, tm.label, tm.tip, look, pal, st.tool == tl, false, func() {
						if v.ann.textEditing {
							v.ann.commitText()
						}
						v.ann.tool = tl
						changed()
					})
				}

				viewerDivider(pal, 22)

				viewerIconBtn("ann-undo", iconUndo, i18n.T("撤销"), i18n.T("撤销"), look, pal, false, !st.canUndo, func() {
					if v.ann.undo() {
						changed()
					}
				})
				viewerIconBtn("ann-redo", iconRedo, i18n.T("重做"), i18n.T("重做"), look, pal, false, !st.canRedo, func() {
					if v.ann.redo() {
						changed()
					}
				})
				viewerIconBtn("ann-clear", iconTrash, i18n.T("清空"), i18n.T("清空批注"), look, pal, false, !st.canClear, func() {
					if v.ann.clear() {
						changed()
					}
				})

				viewerDivider(pal, 22)

				canSaveCopy := v.lightboxOpts.EditImage != nil
				canOverwrite := canSaveCopy && v.canOverwriteSource()

				saveCopyBtn := ui.ButtonBase().Key("ann-save-copy").
					Style(s.Height(32), s.Padding(0, 12), s.Radius(16), s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(1), s.BorderColor(pal.sep)).
					Label(i18n.T("保存副本")).Tooltip(i18n.T("在源文件附近保存批注副本")).Disabled(!canSaveCopy).KeepFocus()
				if canSaveCopy {
					saveCopyBtn.Style(s.Cursor(s.CursorPointer), s.Hover(s.Background(pal.hoverBg)))
				} else {
					saveCopyBtn.Style(s.Cursor(s.CursorDefault))
				}
				copyInk := look.Ink
				if !canSaveCopy {
					copyInk = pal.disabled
				}
				saveCopyBtn.Children(func() {
					ui.Text(i18n.T("保存副本")).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(copyInk), s.NoWrap(true))
				})
				if canSaveCopy {
					saveCopyBtn.OnClick(func() {
						v.requestSaveAnnotated(t.Dark, false, changed)
					})
				}

				overwriteLabel := i18n.T("覆盖原图")
				overwriteTip := i18n.T("将批注结果覆盖原图")
				if v.refInfo.Draft {
					overwriteLabel = i18n.T("应用到草稿")
					overwriteTip = i18n.T("保存卡片时写入图片，取消编辑会丢弃修改")
				}
				if !canOverwrite {
					if v.effectiveReadOnly() {
						overwriteTip = i18n.T("只读文档不支持覆盖原图，可保存副本")
					} else {
						overwriteTip = i18n.T("外部或网络图片不支持覆盖原图，可保存副本")
					}
				}
				overwriteBtn := ui.ButtonBase().Key("ann-overwrite-original").
					Style(s.Height(32), s.Padding(0, 12), s.Radius(16), s.Align(s.Center), s.Justify(s.Center)).
					Label(overwriteLabel).Tooltip(overwriteTip).Disabled(!canOverwrite).KeepFocus()
				if canOverwrite {
					overwriteBtn.Style(s.Background(look.Accent), s.Hover(s.Background(look.AccentHover)), s.Cursor(s.CursorPointer))
				} else {
					overwriteBtn.Style(s.Background(pal.hoverBg), s.Cursor(s.CursorDefault))
				}
				ovInk := look.OnAccent
				if !canOverwrite {
					ovInk = pal.disabled
				}
				overwriteBtn.Children(func() {
					ui.Text(overwriteLabel).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(ovInk), s.NoWrap(true))
				})
				if canOverwrite {
					overwriteBtn.OnClick(func() {
						v.requestSaveAnnotated(t.Dark, true, changed)
					})
				}

				viewerIconBtn("ann-exit", iconClose, i18n.T("退出批注"), i18n.T("退出批注 (Esc)"), look, pal, false, false, func() {
					v.exitAnnotate()
					changed()
				})
			})
		})
	})
}
