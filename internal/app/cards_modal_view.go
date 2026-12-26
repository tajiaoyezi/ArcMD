package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/cards"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uiscroll"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func cardCoverOverflows(bmp *ui.Bitmap, r ui.Rect) (overX, overY float32) {
	if bmp == nil || r.W <= 0 || r.H <= 0 {
		return 0, 0
	}
	place := editor.CardCoverRect(bmp, r, 0, 0)
	return max(0, place.W-r.W), max(0, place.H-r.H)
}

// cardCoverDisplayHeight returns the rendered height for a card's cover box.
// In crop mode (contain == false), it keeps maxH fixed; in full-fit mode
// (contain == true), it automatically fits the image's aspect ratio within
// cardW while strictly never exceeding maxH so the card's maximum cover height
// remains invariant.
func cardCoverDisplayHeight(bmp *ui.Bitmap, cardW, maxH float32, contain bool) float32 {
	if !contain || bmp == nil || cardW <= 0 {
		return maxH
	}
	iw, ih := bmp.Size()
	if iw <= 0 || ih <= 0 {
		return maxH
	}
	nat := cardW * float32(ih) / float32(iw)
	if nat < maxH {
		return max(min(72, maxH), nat)
	}
	return maxH
}

// attachCardCoverDrag lets a user drag a cover thumbnail directly to adjust
// its horizontal and vertical focal offsets (fx, fy in [-1, 1]).
func attachCardCoverDrag(box ui.Element, enabled func() bool, bmp func() *ui.Bitmap, getXY func() (float64, float64), setXY func(float64, float64), onChange func()) {
	var last ui.Point
	dragging := false
	box.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 0 || (enabled != nil && !enabled()) {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			last, dragging = ev.Window, true
		case ui.PointerMove:
			if !dragging {
				return
			}
			dx, dy := ev.Window.X-last.X, ev.Window.Y-last.Y
			last = ev.Window
			if dx == 0 && dy == 0 {
				return
			}
			// A size observer created on the first move is still zero until
			// the next frame. Even a one-event drag needs the laid-out box.
			overX, overY := cardCoverOverflows(bmp(), box.LayoutBounds())
			fx, fy := getXY()
			changed := false
			if overX > 1 && dx != 0 {
				next := cards.ClampCoverOffset(fx - 2*float64(dx/overX))
				if next != fx {
					fx = next
					changed = true
				}
			}
			if overY > 1 && dy != 0 {
				next := cards.ClampCoverOffset(fy - 2*float64(dy/overY))
				if next != fy {
					fy = next
					changed = true
				}
			}
			if changed {
				setXY(fx, fy)
				box.Repaint()
				if onChange != nil {
					onChange()
				}
			}
		case ui.PointerRelease, ui.PointerCancel:
			dragging = false
		}
	})
}

func (a *App) cardModalTagSuggestions() []string {
	idx := a.ensureCardIndex()
	existing := idx.Tags(a.cardModal.spaceID)
	q := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(a.cardModal.tagInput, "#")))
	var out []string
	for _, tag := range existing {
		if slices.ContainsFunc(a.cardModal.tags, func(x string) bool { return strings.EqualFold(x, tag) }) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(tag), q) {
			continue
		}
		out = append(out, tag)
		if len(out) >= 8 {
			break
		}
	}
	return out
}

// cardDeleteModalView asks the user whether to also remove local assets files
// referenced by a knowledge card when deleting it.
func (a *App) cardDeleteModalView() {
	m := &a.cardDeleteModal
	if !m.open {
		return
	}
	a.spaceModal("card-delete-modal", &m.open, func(mt *ui.Theme) {
		ink := libraryInk(mt)
		accInk := accentInk(mt)
		var totalSize int64
		eligible := 0
		selected := make([]*ui.Signal[bool], len(m.assets))
		for i, it := range m.assets {
			if !it.shared {
				totalSize += it.size
				eligible++
			}
			selected[i] = ui.NewSignal(false)
		}
		allSig := ui.NewSignal(false)
		countSelected := func() int {
			count := 0
			for _, sig := range selected {
				if sig.Get() {
					count++
				}
			}
			return count
		}
		ui.Column().Style(style.Width(460), style.Gap(12)).Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Icon(iconTrash).Style(style.FontSize(17), style.TextColor(mt.Danger))
				ui.Text(i18n.T("删除知识卡片")).Style(style.FontSize(15.5), style.FontWeight(style.Semibold), style.TextColor(ink.Alpha(0.92)))
			})

			ui.Text(fmt.Sprintf(i18n.T("将把卡片「%s」移到「最近删除」（30 天内可恢复）。"), m.card.Title)).
				Style(style.FontSize(13), style.LineHeight(1.5), style.TextColor(ink.Alpha(0.75)))

			// Master checkbox to opt into deleting associated assets files.
			ui.Column().Style(style.Padding(10, 12), style.Radius(10), style.Background(ink.Alpha(0.04)), style.BorderWidth(1), style.BorderColor(ink.Alpha(0.08)), style.Gap(8)).Children(func() {
				masterLabel := fmt.Sprintf(i18n.T("同时删除关联的附件文件（%d 个，共 %s）"), eligible, formatAttachmentBytes(totalSize))
				ui.Checkbox(allSig, masterLabel).Key("card-del-assets-all").Disabled(eligible == 0).OnChange(func() {
					on := allSig.Peek()

					for i := range m.assets {
						// When toggling master on, avoid auto-selecting assets still referenced elsewhere.
						pick := on && !m.assets[i].shared
						m.assets[i].selected = pick
						selected[i].Set(pick)
					}
					a.modelChanged()
				})

				uiscroll.Wrap("card-del-assets-list", uiscroll.Options{Vertical: true, Track: m.scroll.Track(), NoGutter: true},
					[]style.Attr{style.MaxHeight(168)},
					[]style.Attr{style.Padding(2, uiscroll.Gutter+2, 2, 2)},
					func() {
						ui.Column().Style(style.Gap(4)).Children(func() {
							for i := range m.assets {
								idx := i
								it := &m.assets[idx]
								ui.Row().Key("card-del-asset-row:"+it.rel).Style(style.MinHeight(26), style.Padding(2, 4), style.Radius(6), style.Align(style.Center), style.Gap(6)).Children(func() {
									ui.Checkbox(selected[idx], it.rel).Key("card-del-asset:"+it.rel).Disabled(it.shared).Style(style.Grow(1), style.MinWidth(0)).OnChange(func() {
										it.selected = selected[idx].Peek()
										allSig.Set(eligible > 0 && countSelected() == eligible)
										a.modelChanged()
									})
									if it.shared {
										ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(accInk.Alpha(0.16)), style.NoShrink(true)).Children(func() {
											ui.Text(i18n.T("其他文档引用")).Style(style.FontSize(10.5), style.TextColor(accInk), style.SingleLine(true))
										})
									}
									ui.Text(formatAttachmentBytes(it.size)).Style(style.FontSize(11), style.TextColor(ink.Alpha(0.65)), style.NoWrap(true), style.NoShrink(true))
								})
							}
						})
					},
				)
			})

			ui.Row().Style(style.Align(style.Center), style.Gap(8), style.MarginTop(2)).Children(func() {
				ui.Spacer()
				cancelBtn := a.button("card-del-cancel", i18n.T("取消"), sbtnSecondary, false)
				cancelBtn.OnClick(func() {
					m.open = false
					a.modelChanged()
				})
				ui.DynamicOn(countSelected, func(n int) {
					lbl := i18n.T("移到废纸篓")
					if n > 0 {
						lbl = fmt.Sprintf(i18n.T("删除卡片及 %d 个附件"), n)
					}
					confirmBtn := a.button("card-del-confirm", lbl, sbtnDanger, false)
					confirmBtn.OnClick(func() {
						a.confirmDeleteCardModal()
					})
				})
			})
		})
	})
}

// cardPickerView renders the keyboard-navigable modal for inserting a
// knowledge card into the active document (Enter = live embed, ⌘Enter = plain
// blocks). It shares the Library's header, faceted search/source/kind/tag
// filter bars, and read-only rich-text detail panel while preserving the list
// view and bottom insertion action row.
func (a *App) cardPickerView() {
	pk := &a.cardPicker
	dismiss := func() {
		if pk.detailEditing {
			a.exitPickerCardQuickEdit(false)
			return
		}
		a.releaseCardPickerEditors()
		pk.open = false
	}
	a.spaceModalWithDismiss("card-picker", &pk.open, dismiss, func(mt *ui.Theme) {
		ink := libraryInk(mt)
		accInk := accentInk(mt)

		activeSpaceID := func() string {
			if !pk.allSpaces && pk.target != nil && !pk.target.space.IsExternal() {
				return pk.target.space.ID
			}
			return ""
		}
		filtered := func() []cards.Card {
			return a.ensureCardIndex().Query(cards.Filter{
				SpaceID:   activeSpaceID(),
				Kind:      pk.kind,
				Tags:      pk.tags,
				SourceKey: pk.sourceKey,
				Query:     pk.query,
			})
		}
		var list *ui.ListElement[cards.Card, string]
		step := func(delta int) {
			if !a.canLeavePickerCardEdit() {
				return
			}
			if n := len(filtered()); n > 0 {
				pk.selected = (min(pk.selected, n-1) + delta + n) % n
				if pk.detailEd != nil {
					pk.detailEd.Scroll.SetY(0)
				}
				if list != nil {
					list.ScrollTo(pk.selected, 0)
				}
				a.modelChanged()
			}
		}
		insert := func(plain bool) {
			if !a.canLeavePickerCardEdit() {
				return
			}
			if items := filtered(); pk.open && len(items) > 0 {
				a.releaseCardPickerEditors()
				pk.open = false
				a.insertCardIntoDoc(pk.target, items[min(pk.selected, len(items)-1)], plain)
				a.modelChanged()
			}
		}
		newCard := func() {
			if !a.canLeavePickerCardEdit() {
				return
			}
			if a.openCardModal(cards.Card{}, true) {
				a.releaseCardPickerEditors()
				pk.open = false
				a.cardModal.insertInto = pk.target
			}
		}

		twoCol, modalW, modalH := cardDialogLayout()
		ui.Column().Key("card-picker-root").Style(style.Width(modalW), style.Height(modalH), style.MinHeight(0), style.Gap(12)).Children(func() {
			// Top header bar matching Library -> Cards: icon, title, count pill, space scope switch.
			type scopeKey struct {
				all        bool
				generation uint64
			}
			modelView(a, func() scopeKey { return scopeKey{pk.allSpaces, a.cardGen} }, func() {
				idx := a.ensureCardIndex()
				spID := activeSpaceID()
				ui.Row().Style(style.Align(style.Center), style.Gap(10), style.NoShrink(true)).Children(func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Grow(1), style.MinWidth(0)).Children(func() {
						ui.Icon(iconLayers).Style(style.FontSize(18), style.TextColor(accInk))
						ui.Text(i18n.T("插入知识卡片")).Style(style.FontSize(16.5), style.FontWeight(style.Semibold), style.TextColor(ink.Alpha(0.94)))
						total := len(idx.Query(cards.Filter{SpaceID: spID}))
						ui.Box().Style(style.Padding(2, 8), style.Radius(10), style.Background(ink.Alpha(0.08))).Children(func() {
							ui.Text(fmt.Sprintf("%d", total)).Style(style.FontSize(11.5), style.FontWeight(style.Medium), style.TextColor(ink.Alpha(0.76)))
						})
					})
					a.cardScopeToggle(mt, &pk.allSpaces, "picker-scope", a.modelChanged)
				})
			})

			// Search + Source filter row matching Library -> Cards.
			ui.Row().Style(style.Align(style.Center), style.Gap(8), style.NoShrink(true)).Children(func() {
				searchRow := ui.Row().Style(style.Grow(1), style.MinWidth(180), style.Height(36), style.Radius(10), style.Padding(0, 10), style.Gap(7), style.Align(style.Center), style.Background(librarySearch(mt)))
				searchRow.Children(func() {
					ui.Icon(iconSearch).Style(style.FontSize(14), style.TextColor(ink.Alpha(0.6)))
					inp := a.textInput(&pk.query).Placeholder(i18n.T("搜索知识卡片（支持拼音、标签、来源）…"))
					inp.Key("card-picker-search").
						Style(style.Grow(1), style.MinWidth(0), style.FontSize(13), style.Background(style.Transparent), style.BorderWidth(0), style.Padding(0, 0))
					a.glassInput(inp.Element)
					inp.AutoFocus()
					inp.OnTextKey(func(k ui.TextKey) bool {
						switch {
						case k.Key == ui.KeyDown && k.Mods == 0:
							step(1)
						case k.Key == ui.KeyUp && k.Mods == 0:
							step(-1)
						case k.Key == ui.KeyEnter && k.Mods == ui.Cmd:
							insert(true)
						default:
							return false
						}
						return true
					})
					inp.OnSubmit(func() { insert(false) })
					modelView(a, func() bool { return pk.query != "" }, func() {
						if pk.query != "" {
							clr := ui.ButtonBase().KeepFocus().Key("card-picker-search-clear").Style(style.Width(20), style.Height(20), style.Radius(10), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
								Style(style.Hover(style.Background(ink.Alpha(0.1)))).Label(i18n.T("清空搜索"))
							clr.Children(func() {
								ui.Icon(iconX).Style(style.FontSize(12), style.TextColor(ink.Alpha(0.68)))
							})
							clr.OnClick(func() {
								pk.query = ""
								pk.selected = 0
								a.modelChanged()
							})
						}
					})
				})

				type srcFilterKey struct {
					all        bool
					sourceKey  string
					generation uint64
				}
				modelView(a, func() srcFilterKey { return srcFilterKey{pk.allSpaces, pk.sourceKey, a.cardGen} }, func() {
					sources := a.ensureCardIndex().Sources(activeSpaceID())
					a.cardSourceFilterButton(mt, "picker-source-filter", sources, &pk.sourceKey, func() {
						pk.selected = 0
						a.modelChanged()
					}, true)
				})
			})

			// Kind pills + Clear filters + Tag filter chips matching Library -> Cards.
			type filterBarKey struct {
				kind, tags, sourceKey string
				all                   bool
				generation            uint64
			}
			modelView(a, func() filterBarKey {
				return filterBarKey{pk.kind, strings.Join(pk.tags, "\x00"), pk.sourceKey, pk.allSpaces, a.cardGen}
			}, func() {
				a.cardKindFilterBar(
					mt,
					"picker-kind",
					&pk.kind,
					func() bool {
						return pk.kind != "" || len(pk.tags) > 0 || pk.sourceKey != "" || pk.query != ""
					},
					func() {
						pk.kind = ""
						pk.tags = nil
						pk.sourceKey = ""
						pk.query = ""
						pk.selected = 0
						pk.listScroll.SetY(0)
						a.modelChanged()
					},
					func() {
						pk.selected = 0
						pk.listScroll.SetY(0)
						a.modelChanged()
					},
					true,
				)

				allTags := a.ensureCardIndex().Tags(activeSpaceID())
				a.cardTagFilterBar(mt, "picker", allTags, &pk.tags, pk.tagScroll.Track(), func() {
					pk.selected = 0
					a.modelChanged()
				}, true)
			})

			// Results list + right-side Library-style detail preview + bottom action bar.
			type results struct {
				query, kind, tags, sourceKey string
				all                          bool
				generation                   uint64
			}
			modelView(a, func() results {
				return results{pk.query, pk.kind, strings.Join(pk.tags, "\x00"), pk.sourceKey, pk.allSpaces, a.cardGen}
			}, func() {
				items := filtered()
				pk.selected = min(pk.selected, max(0, len(items)-1))
				list = nil
				modelView(a, func() bool { return pk.detailEditing }, func() {
					if !pk.detailEditing {
						ui.Shortcut(0, ui.KeyDown, func() { step(1) })
						ui.Shortcut(0, ui.KeyUp, func() { step(-1) })
						ui.Shortcut(0, ui.KeyEnter, func() { insert(false) })
						ui.Shortcut(ui.Cmd, ui.KeyEnter, func() { insert(true) })
					}
				})

				if len(items) == 0 {
					ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(10)).Children(func() {
						ui.Text(i18n.T("没有可插入的知识卡片")).Style(style.FontSize(13.5), style.TextColor(ink.Alpha(.68)))
						a.button("picker-empty-new", "+ "+i18n.T("新建并插入卡片"), sbtnPrimary, false).OnClick(newCard)
					})
				} else {
					ui.DynamicOn(twoCol, func(wide bool) {
						ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch), style.Gap(16)).Children(func() {
							listWrap := ui.Column().Key("card-picker-results:wrap").Label(i18n.T("待插入卡片列表")).Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0))
							listWrap.Children(func() {
								list = ui.List(items, func(c cards.Card) string { return c.SpaceID + ":" + c.RelPath }, func(c cards.Card, row ui.ListRow) {
									active := func() bool { a.watchModel(); return pk.selected == row.Index() }
									item := ui.ButtonBase().KeepFocus().Label(c.Title).Style(
										style.Direction(style.Vertical), style.Align(style.Stretch), style.Justify(style.Center), style.Height(62), style.Padding(9, 12), style.Gap(5), style.Radius(10), style.Cursor(style.CursorPointer),
										style.Background(cardSurfaceFill(mt, false)), style.BorderWidth(1), style.BorderColor(cardSurfaceBorder(mt, false)),
										style.Hover(style.Background(cardSurfaceHover(mt))),
										style.When(active, style.Background(cardSurfaceFill(mt, true)), style.BorderColor(cardSurfaceBorder(mt, true))))
									item.Children(func() {
										ui.Row().Style(style.Align(style.Center), style.Gap(7)).Children(func() {
											cardKindBadgePill(mt, c.Kind, false)
											ui.Text(c.Title).Style(style.FontSize(13.5), style.FontWeight(style.Semibold), style.TextColor(ink.Alpha(0.94)), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
											if pk.allSpaces {
												ui.Text(c.SpaceName).Style(style.FontSize(11), style.TextColor(ink.Alpha(.66)), style.SingleLine(true))
											}
										})
										excerpt := c.Excerpt
										if excerpt == "" {
											excerpt = c.Source.DisplayLabel()
										}
										ui.Text(excerpt).Style(style.FontSize(12), style.TextColor(ink.Alpha(.72)), style.SingleLine(true))
									})
									item.OnClick(func() {
										if !a.canLeavePickerCardEdit() {
											return
										}
										if pk.selected == row.Index() {
											insert(false)
											return
										}
										pk.selected = row.Index()
										if pk.detailEd != nil {
											pk.detailEd.Scroll.SetY(0)
										}
										a.modelChanged()
									})
								}).RowHeight(69).Overscan(3)
								list.Key("card-picker-results").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.PaddingEnd(uiscroll.Gutter))
								uiscroll.AttachHost(list.Element, listWrap, uiscroll.Options{Vertical: true, Track: pk.listScroll.Track()})
								size := list.Size()
								ui.Watch(size.Get, func(now, prev ui.Size) {
									if now.Height > 0 && now.Height != prev.Height {
										list.ScrollTo(pk.selected, 0)
									}
								})
							})
							if wide {
								type pickerDetailKey struct {
									selected   int
									editing    bool
									editKey    string
									generation uint64
								}
								modelView(a, func() pickerDetailKey {
									return pickerDetailKey{pk.selected, pk.detailEditing, pk.detailEditKey, a.cardGen}
								}, func() {
									a.cardPickerDetailPanel(mt, items[min(pk.selected, len(items)-1)], 340)
								})
							}
						})
					})
				}
				ui.Row().Style(style.Align(style.Center), style.Gap(8), style.NoShrink(true), style.Wrap(true)).Children(func() {
					a.button("picker-new-card", "+ "+i18n.T("新建卡片"), sbtnGhost, false).OnClick(newCard)
					ui.Spacer()
					disabled := len(items) == 0
					a.button("picker-insert-plain", i18n.T("普通内容 (⌘↩)"), sbtnSecondary, disabled).OnClick(func() { insert(true) })
					a.button("picker-insert-embed", i18n.T("引用嵌入 (↩)"), sbtnPrimary, disabled).OnClick(func() { insert(false) })
				})
			})
		})
	})
}
