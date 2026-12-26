package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/cards"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uiscroll"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func cardKindName(kind string) string {
	if kind == "" {
		return i18n.T("全部")
	}
	return editor.CardKindLabel(kind)
}

func cardKindIcon(kind string) *ui.SVG {
	switch kind {
	case cards.KindQuote:
		return iconTextQuote
	case cards.KindImage:
		return iconImage
	case cards.KindMixed:
		return iconLayoutTemplate
	case cards.KindLink:
		return iconLink
	default:
		return iconFile
	}
}

func cardSourceIcon(kind string) *ui.SVG {
	switch kind {
	case cards.SourceEPUB, cards.SourceHTML:
		return iconBookOpen
	case cards.SourcePDF:
		return iconFilePDF
	case cards.SourceURL:
		return iconExternalLink
	default:
		return iconFile
	}
}

func cardSurfaceFill(t *ui.Theme, selected bool) style.Color {
	if selected {
		return pick(t, white.Alpha(0.94), white.Alpha(0.14))
	}
	return pick(t, white.Alpha(0.76), white.Alpha(0.08))
}

func cardSurfaceHover(t *ui.Theme) style.Color {
	return pick(t, white.Alpha(0.92), white.Alpha(0.12))
}

func cardSurfaceBorder(t *ui.Theme, selected bool) style.Color {
	if selected {
		return t.Accent.Alpha(0.85)
	}
	return libraryInk(t).Alpha(0.1)
}

// libraryCards renders the Knowledge Cards page inside ArcMD's Library mode:
// a responsive masonry grid (or tag-grouped photo album when viewing image
// cards), faceted search & filters, and a slide-out detail panel.
func (a *App) libraryCards() {
	ui.OnCleanup(func() {
		for _, holder := range a.cardImgDocs {
			if holder != nil && holder.cardViewport != nil {
				clear(holder.cardViewport.visible)
				holder.trimImages(nil)
			}
		}
	})
	type filters struct {
		space, kind, tags, source string
		all                       bool
		generation                uint64
	}
	modelView(a, func() filters {
		st := &a.cardUI
		return filters{a.state.Active, st.kind, strings.Join(st.tags, "\x00"), st.sourceKey, st.allSpaces, a.cardGen}
	}, a.libraryCardFilters)
}

func cardKindBadgePill(t *ui.Theme, kind string, withIcon bool) {
	b := cardColors.Badge(kind, t)
	if withIcon {
		ui.Row().Style(
			style.Padding(3, 8), style.Radius(6),
			style.Background(b.Fill), style.BorderWidth(1), style.BorderColor(b.Border),
			style.Align(style.Center), style.Gap(4), style.NoShrink(true),
		).Children(func() {
			ui.Icon(cardKindIcon(kind)).Style(style.FontSize(12), style.TextColor(b.Text))
			ui.Text(cardKindName(kind)).Style(style.FontSize(11.5), style.FontWeight(style.Semibold), style.TextColor(b.Text))
		})
		return
	}
	ui.Box().Style(
		style.Padding(1.5, 6), style.Radius(5),
		style.Background(b.Fill), style.BorderWidth(1), style.BorderColor(b.Border),
		style.NoShrink(true),
	).Children(func() {
		ui.Text(cardKindName(kind)).Style(style.FontSize(10.5), style.FontWeight(style.Semibold), style.TextColor(b.Text))
	})
}

func (a *App) cardSourceFilterButton(t *ui.Theme, key string, sources []cards.SourceSummary, selected *string, onChange func(), keepFocus bool) {
	ink := libraryInk(t)
	srcLabel := i18n.T("全部来源")
	if *selected != "" {
		for _, s := range sources {
			if strings.EqualFold(s.Key, *selected) {
				srcLabel = s.Label
				break
			}
		}
	}
	srcBtn := a.menuButton(func(m *editor.PopupMenu) {
		menuChoiceItem(m, i18n.T("全部来源"), *selected == "").OnClick(func() {
			*selected = ""
			if onChange != nil {
				onChange()
			}
		})
		if len(sources) > 0 {
			m.Separator()
			for _, src := range sources {
				src := src
				lbl := fmt.Sprintf("%s (%d)", src.Label, src.Count)
				menuCheckItem(m, cardSourceIcon(src.Kind), lbl, strings.EqualFold(*selected, src.Key)).OnClick(func() {
					*selected = src.Key
					if onChange != nil {
						onChange()
					}
				})
			}
		}
	})
	if keepFocus {
		srcBtn.KeepFocus()
	}
	srcBtn.Key(key).Style(style.Height(36), style.Padding(0, 11), style.Radius(10), style.Align(style.Center), style.Gap(6), style.Background(librarySearch(t)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
		Style(style.Hover(style.Background(hoverFill(t)))).Label(i18n.T("按来源筛选"))
	srcBtn.Children(func() {
		ui.Icon(iconBookOpen).Style(style.FontSize(13.5), style.TextColor(ink.Alpha(0.72)))
		ui.Text(srcLabel).Style(style.FontSize(12.5), style.TextColor(ink.Alpha(0.90)), style.MaxWidth(130), style.SingleLine(true))
		ui.Icon(iconChevronDown).Style(style.FontSize(12), style.TextColor(ink.Alpha(0.6)))
	})
}

func (a *App) cardKindFilterBar(t *ui.Theme, keyPrefix string, kind *string, hasFilters func() bool, onClear, onChange func(), keepFocus bool) {
	ink := libraryInk(t)
	accInk := accentInk(t)
	ui.Row().Style(style.Align(style.Center), style.Gap(6), style.Wrap(true), style.NoShrink(true)).Children(func() {
		kinds := append([]string{""}, cards.AllKinds...)
		for _, k := range kinds {
			k := k
			active := *kind == k
			pill := ui.ButtonBase().Key(keyPrefix+":"+k).
				Style(style.Height(28), style.Padding(0, 10), style.Radius(8), style.Align(style.Center), style.Gap(5), style.Cursor(style.CursorPointer), style.NoShrink(true)).
				Label(cardKindName(k))
			if keepFocus {
				pill.KeepFocus()
			}
			if active {
				pill.Style(style.Background(accentFill(a.look)))
			} else {
				pill.Style(style.Background(ink.Alpha(0.06)), style.Hover(style.Background(ink.Alpha(0.11))))
			}
			pill.Children(func() {
				fg := ink.Alpha(0.84)
				if active {
					fg = white
				}
				if k != "" {
					ui.Icon(cardKindIcon(k)).Style(style.FontSize(12.5), style.TextColor(fg))
				}
				ui.Text(cardKindName(k)).Style(style.FontSize(12), style.FontWeight(style.Medium), style.TextColor(fg))
			})
			pill.OnClick(func() {
				*kind = k
				if onChange != nil {
					onChange()
				}
			})
		}

		// Clear all filters button if any filter is active.
		modelView(a, hasFilters, func() {
			if hasFilters() {
				ui.Spacer()
				clr := ui.ButtonBase().Key(keyPrefix+"-clear-filters").
					Style(style.Height(26), style.Padding(0, 8), style.Radius(6), style.Align(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true)).
					Style(style.Hover(style.Background(ink.Alpha(0.08)))).Label(i18n.T("清除筛选"))
				if keepFocus {
					clr.KeepFocus()
				}
				clr.Children(func() {
					ui.Text(i18n.T("清除筛选")).Style(style.FontSize(11.5), style.FontWeight(style.Medium), style.TextColor(accInk))
				})
				clr.OnClick(func() {
					if onClear != nil {
						onClear()
					}
				})
			}
		})
	})
}

func (a *App) cardTagFilterBar(t *ui.Theme, keyPrefix string, allTags []string, selected *[]string, track *ui.ScrollState, onChange func(), keepFocus bool) {
	if len(allTags) == 0 {
		return
	}
	ink := libraryInk(t)
	accInk := accentInk(t)
	uiscroll.Wrap(
		keyPrefix+"-tags",
		uiscroll.Options{Horizontal: true, Track: track},
		[]style.Attr{style.Height(36), style.NoShrink(true)},
		[]style.Attr{style.Padding(2, 2, 0, 2)},
		func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				for _, tag := range allTags {
					tag := tag
					on := slices.ContainsFunc(*selected, func(x string) bool { return strings.EqualFold(x, tag) })
					chip := ui.ButtonBase().Key(keyPrefix+":tag:"+tag).
						Style(style.Height(24), style.Padding(0, 9), style.Radius(12), style.Align(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true)).
						FocusRingOffset(-1.5).
						Label("#" + tag)
					if keepFocus {
						chip.KeepFocus()
					}
					if on {
						chip.Style(style.Background(accInk.Alpha(0.16)), style.BorderWidth(1), style.BorderColor(accInk.Alpha(0.48)))
					} else {
						chip.Style(style.Background(ink.Alpha(0.06)), style.Hover(style.Background(ink.Alpha(0.11))))
					}
					chip.Children(func() {
						fg := ink.Alpha(0.78)
						if on {
							fg = accInk
						}
						ui.Text("#"+tag).Style(style.FontSize(11.5), style.TextColor(fg), style.SingleLine(true))
					})
					chip.OnClick(func() {
						if on {
							*selected = slices.DeleteFunc(*selected, func(x string) bool { return strings.EqualFold(x, tag) })
						} else {
							*selected = append(*selected, tag)
						}
						if onChange != nil {
							onChange()
						}
					})
				}
			})
		},
	)
}

func (a *App) libraryCardFilters() {
	c := ui.Current()
	t := spaceTheme(a.baseTheme(c), a.look)
	ink := libraryInk(t)
	accInk := accentInk(t)
	idx := a.ensureCardIndex()

	activeSpaceID := ""
	if !a.cardUI.allSpaces {
		if sp := a.state.ActiveSpace(); sp != nil {
			activeSpaceID = sp.ID
		}
	}

	// After a filter is chosen the next letters are searched for.
	filtered := func() {
		a.library.takeKeys()
		a.modelChanged()
	}
	root := ui.Column().Key("library-cards").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Padding(20, 20, 16, 20), style.Gap(12))
	root.Children(func() {
		// Top header bar: title, count, space scope switch, "+ 新建卡片".
		ui.Row().Style(style.Align(style.Center), style.Gap(10), style.NoShrink(true)).Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Grow(1), style.MinWidth(0)).Children(func() {
				ui.Icon(iconLayers).Style(style.FontSize(18), style.TextColor(accInk))
				ui.Text(i18n.T("知识卡片")).Style(style.FontSize(17), style.FontWeight(style.Semibold), style.TextColor(ink.Alpha(0.94)))
				total := len(idx.Query(cards.Filter{SpaceID: activeSpaceID}))
				ui.Box().Style(style.Padding(2, 8), style.Radius(10), style.Background(ink.Alpha(0.08))).Children(func() {
					ui.Text(fmt.Sprintf("%d", total)).Style(style.FontSize(11.5), style.FontWeight(style.Medium), style.TextColor(ink.Alpha(0.76)))
				})
			})

			// Current space / All spaces segmented toggle.
			a.cardScopeToggle(t, &a.cardUI.allSpaces, "lib-card-scope", filtered)

			newBtn := a.button("lib-card-new", "+ "+i18n.T("新建卡片"), sbtnPrimary, false)
			newBtn.OnClick(func() {
				a.openNewCardModal()
			})
		})

		// Search + Source filter row.
		ui.Row().Style(style.Align(style.Center), style.Gap(8), style.NoShrink(true)).Children(func() {
			// Search input.
			searchWrap := ui.Row().Style(style.Grow(1), style.MinWidth(180), style.Height(36), style.Radius(10), style.Padding(0, 10), style.Gap(7), style.Align(style.Center), style.Background(librarySearch(t)))
			searchWrap.Children(func() {
				ui.Icon(iconSearch).Style(style.FontSize(14), style.TextColor(ink.Alpha(0.6)))
				inp := a.textInput(&a.cardUI.query).
					Placeholder(i18n.T("搜索卡片标题、内容、标签或来源…")).
					Key("lib-card-search").
					Style(style.Grow(1), style.MinWidth(0), style.FontSize(13), style.Background(style.Transparent), style.BorderWidth(0), style.Padding(0, 0))
				a.glassInput(inp)
				a.librarySearchKeys(inp)
				modelView(a, func() bool { return a.cardUI.query != "" }, func() {
					if a.cardUI.query != "" {
						clr := ui.ButtonBase().Key("lib-card-search-clear").Style(style.Width(20), style.Height(20), style.Radius(10), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
							Style(style.Hover(style.Background(ink.Alpha(0.1)))).Label(i18n.T("清空搜索"))
						clr.Children(func() {
							ui.Icon(iconX).Style(style.FontSize(12), style.TextColor(ink.Alpha(0.68)))
						})
						clr.OnClick(func() {
							a.cardUI.query = ""
							filtered()
						})
					}
				})
			})

			// Source filter dropdown.
			a.cardSourceFilterButton(t, "lib-card-source-filter", idx.Sources(activeSpaceID), &a.cardUI.sourceKey, filtered, false)
		})

		// Kind pills + Clear filters bar.
		a.cardKindFilterBar(
			t,
			"lib-card-kind",
			&a.cardUI.kind,
			func() bool {
				return a.cardUI.kind != "" || len(a.cardUI.tags) > 0 || a.cardUI.sourceKey != "" || a.cardUI.query != ""
			},
			func() {
				a.cardUI.kind = ""
				a.cardUI.tags = nil
				a.cardUI.sourceKey = ""
				a.cardUI.query = ""
				filtered()
			},
			filtered,
			false,
		)

		// Horizontally scrollable tag filter chips.
		a.cardTagFilterBar(t, "lib-card", idx.Tags(activeSpaceID), &a.cardUI.tags, a.cardUI.tagScroll.Track(), filtered, false)

		type gridKey struct {
			query string
			width float32
		}
		modelView(a, func() gridKey {
			st := &a.cardUI
			return gridKey{st.query, c.Size().Get().Width}
		}, func() { a.libraryCardResults(t, activeSpaceID) })
	})
}

func (a *App) libraryCardResults(t *ui.Theme, activeSpaceID string) {
	c := ui.Current()
	idx := a.ensureCardIndex()
	// Main body: card grid / photo album + independent right detail panel so
	// switching between cards updates ONLY the detail column and tile borders
	// without rebuilding or re-shaping the entire masonry grid.
	filtered := idx.Query(cards.Filter{
		SpaceID:   activeSpaceID,
		Kind:      a.cardUI.kind,
		Tags:      a.cardUI.tags,
		SourceKey: a.cardUI.sourceKey,
		Query:     a.cardUI.query,
	})

	byKey := make(map[string]int, len(filtered))
	for i, c := range filtered {
		byKey[cardSelectionKey(c)] = i
	}
	st := &a.cardUI
	selected := func() *cards.Card {
		if st.detailEditing {
			return &st.detailEditOrig
		}
		if i, ok := byKey[cardSelectionKey(cards.Card{ID: st.selectedID, SpaceID: st.selectedSp})]; ok {
			return &filtered[i]
		}
		return nil
	}
	ui.DynamicOn(func() bool {
		a.watchModel()
		return st.detailOpen && selected() != nil
	}, func(showDetail bool) {
		const detailWidth = 340
		ui.Row().Key("lib-card-body").Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0), style.Gap(16), style.Align(style.Stretch)).Children(func() {
			if len(filtered) == 0 && !showDetail {
				a.libraryCardsEmpty(t, len(idx.Query(cards.Filter{SpaceID: activeSpaceID})) == 0)
				return
			}
			totalW := a.libraryWidth(c.Size().Peek().Width) - libraryRail - 40
			if showDetail && totalW < 2*detailWidth {
				a.libraryCardDetail(t, totalW, selected)
				return
			}
			if showDetail {
				totalW -= detailWidth + 16
			}
			cols := max(1, min(4, int((totalW+12)/224)))
			cardW := max(180, (totalW-uiscroll.Gutter-4-float32(cols-1)*12)/float32(cols))

			uiscroll.Wrap(
				"lib-card-scroll",
				uiscroll.Options{Vertical: true, Track: a.cardUI.scroll.Track()},
				[]style.Attr{style.Grow(1), style.MinHeight(0), style.MinWidth(0)},
				[]style.Attr{style.Padding(2, 2, 2, 2)},
				func() {
					if a.cardUI.kind == cards.KindImage {
						a.libraryCardsAlbum(t, filtered, max(2, cols))
					} else {
						a.libraryCardsMasonry(t, filtered, cols, cardW)
					}
				},
			)

			if showDetail {
				a.libraryCardDetail(t, detailWidth, selected)
			}
		})
	})
}

func (a *App) libraryCardDetail(t *ui.Theme, width float32, selected func() *cards.Card) {
	a.libraryCardDetailShell(t, width, func() {
		type detailState struct {
			space, id            string
			editing, coverMoving bool
		}
		st := &a.cardUI
		modelView(a, func() detailState {
			return detailState{st.selectedSp, st.selectedID, st.detailEditing, st.detailCoverMoving}
		}, func() {
			if card := selected(); card != nil {
				a.libraryCardDetailContent(t, *card, width)
			}
		})
	})
}

func (a *App) cardScopeToggle(t *ui.Theme, allSpaces *bool, keyPrefix string, chosen func()) {
	ink := libraryInk(t)
	ui.Row().Style(style.Height(30), style.Padding(3, 3), style.Radius(9), style.Background(ink.Alpha(0.06)), style.Gap(2), style.NoShrink(true)).Children(func() {
		opt := func(key, label string, all bool) {
			active := *allSpaces == all
			b := ui.ButtonBase().Key(key).Style(style.Height(24), style.Padding(0, 9), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Label(label)
			if active {
				b.Style(style.Background(pick(t, white.Alpha(0.9), white.Alpha(0.16))))
			} else {
				b.Style(style.Hover(style.Background(ink.Alpha(0.06))))
			}
			b.Children(func() {
				alpha := float32(0.70)
				if active {
					alpha = 0.94
				}
				ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(style.Medium), style.TextColor(ink.Alpha(alpha)))
			})
			b.OnClick(func() {
				*allSpaces = all
				chosen()
			})
		}
		opt(keyPrefix+":cur", i18n.T("当前空间"), false)
		opt(keyPrefix+":all", i18n.T("全部空间"), true)
	})
}

func (a *App) libraryCardsEmpty(t *ui.Theme, trulyEmpty bool) {
	ink := libraryInk(t)
	ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(10), style.Padding(32, 24)).Children(func() {
		ui.Box().Style(style.Width(48), style.Height(48), style.Radius(14), style.Background(ink.Alpha(0.06)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Icon(iconLayers).Style(style.FontSize(22), style.TextColor(ink.Alpha(0.45)))
		})
		title := i18n.T("没有匹配的卡片")
		sub := i18n.T("尝试调整搜索关键词或清除筛选条件")
		if trulyEmpty {
			title = i18n.T("还没有知识卡片")
			sub = i18n.T("选中文章或电子书内容右键即可整理为卡片，便于随时引入写作")
		}
		ui.Text(title).Style(style.FontSize(15), style.FontWeight(style.Semibold), style.TextColor(ink.Alpha(0.82)))
		ui.Text(sub).Style(style.FontSize(12.5), style.TextColor(ink.Alpha(0.55)), style.TextAlign(style.Center), style.MaxWidth(320))
		if trulyEmpty {
			ui.Box().Style(style.Height(4))
			btn := a.button("lib-card-empty-new", "+ "+i18n.T("新建卡片"), sbtnPrimary, false)
			btn.OnClick(func() { a.openNewCardModal() })
		}
	})
}

const (
	// Modular 3:2 Swiss card grid constants:
	//   3 compact cards + 2 gaps = 3*186 + 2*12 = 582 DIP
	//   2 media cards   + 1 gap  = 2*285 + 1*12 = 582 DIP
	// Every card of the same visual kind shares an exact fixed height, and
	// mixed columns snap back onto the same horizontal baseline every 582 DIP.
	cardGridGap           float32 = 12
	cardTileHeightCompact float32 = 186
	cardTileHeightMedia   float32 = 285
	cardTileCoverHeight   float32 = 126
)

// cardTileHeight returns the standardized modular height for a card tile so
// cards of the same type always share identical min/max height and mixed-type
// columns align on a shared 582 DIP vertical rhythm.
func cardTileHeight(c cards.Card) float32 {
	if c.Kind == cards.KindImage {
		return cardTileHeightCompact
	}
	if c.Kind == cards.KindMixed || c.CoverImage != "" {
		return cardTileHeightMedia
	}
	return cardTileHeightCompact
}

func cardTileTagsRow(tags []string, ink style.Color) {
	if len(tags) == 0 {
		return
	}
	const maxShown = 3
	shown := tags
	extra := 0
	if len(tags) > maxShown {
		shown = tags[:maxShown]
		extra = len(tags) - maxShown
	}
	ui.Row().Style(style.Gap(5), style.Align(style.Center), style.Overflow(style.Clip), style.NoShrink(true)).Children(func() {
		for _, tag := range shown {
			ui.Box().Style(style.Padding(1, 6), style.Radius(6), style.Background(ink.Alpha(0.07)), style.NoShrink(true)).Children(func() {
				ui.Text("#"+tag).Style(style.FontSize(11), style.TextColor(ink.Alpha(0.72)), style.SingleLine(true), style.MaxWidth(96))
			})
		}
		if extra > 0 {
			ui.Box().Style(style.Padding(1, 5), style.Radius(6), style.Background(ink.Alpha(0.06)), style.NoShrink(true)).Children(func() {
				ui.Text(fmt.Sprintf("+%d", extra)).Style(style.FontSize(10.5), style.TextColor(ink.Alpha(0.62)), style.SingleLine(true))
			})
		}
	})
}

// libraryCardsMasonry lays out cards into N equal-width columns using each
// card's exact modular height (186 DIP compact / 285 DIP media, 12 DIP gap) so
// same-type cards align identically and mixed-type columns synchronize on a
// 582 DIP 3:2 grid rhythm.
func (a *App) libraryCardsMasonry(t *ui.Theme, items []cards.Card, cols int, cardW float32) {
	buckets := make([][]cards.Card, cols)
	heights := make([]float32, cols)
	for _, c := range items {
		best := 0
		for i := 1; i < cols; i++ {
			if heights[i] < heights[best] {
				best = i
			}
		}
		buckets[best] = append(buckets[best], c)
		heights[best] += cardTileHeight(c) + cardGridGap
	}

	ui.Row().Style(style.Gap(cardGridGap), style.Align(style.Start), style.Padding(2, 2, 16, 2)).Children(func() {
		for ci := 0; ci < cols; ci++ {
			colItems := buckets[ci]
			ui.Column().Key(fmt.Sprintf("card-col:%d", ci)).Style(style.Grow(1), style.MinWidth(0), style.Gap(cardGridGap)).Children(func() {
				ui.For(func() []cards.Card { return colItems }, func(c cards.Card) string { return c.SpaceID + ":" + c.ID }, func(c cards.Card) {
					a.libraryCardTile(t, c, cardW)
				})
			})
		}
	})
}

func (a *App) libraryCardTile(t *ui.Theme, c cards.Card, cardW float32) {
	ink := libraryInk(t)
	accInk := accentInk(t)
	isSel := func() bool {
		return a.cardUI.detailOpen && a.cardUI.selectedID == c.ID && a.cardUI.selectedSp == c.SpaceID
	}
	contain := c.IsCoverContain()
	tileH := cardTileHeight(c)

	card := ui.Column().Key("card-tile:"+c.ID).
		Style(
			style.Height(tileH),
			style.Radius(12),
			style.Background(func() style.Color { a.watchModel(); return cardSurfaceFill(t, isSel()) }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { a.watchModel(); return cardSurfaceBorder(t, isSel()) }),
			style.Overflow(style.Clip),
			style.Cursor(style.CursorPointer),
		).
		Style(style.Hover(style.Background(cardSurfaceHover(t)), style.Y(-1.5)), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true, Pose: true})).
		FocusRingOffset(-1.5).
		Focusable().Role(ui.RoleButton).Label(c.Title)

	card.Children(func() {
		hasMetaStrip := c.Kind != cards.KindImage || contain || len(c.Tags) > 0 || !c.Source.Empty() || c.ParseError != ""

		// Cover stage: strictly fixed 126 DIP for mixed/media cards so cover
		// baselines line up horizontally across rows; flexible fill inside the
		// standardized 186 DIP frame for pure image cards.
		if c.CoverImage != "" {
			cover := a.gridCover(c)
			imgBox := ui.Box().Style(style.AlignSelf(style.Stretch), style.Background(ink.Alpha(0.05)), style.Overflow(style.Clip))
			if c.Kind == cards.KindImage {
				imgBox.Style(style.Grow(1), style.MinHeight(112))
			} else {
				imgBox.Style(style.Height(cardTileCoverHeight), style.NoShrink(true))
			}
			imgBox.Draw(func(p *ui.Painter, r ui.Rect) {
				if bitmap := cover(p, r); bitmap != nil {
					editor.PaintCardCover(p, bitmap, r, 0, contain, c.CoverX, c.CoverY)
				}
				if c.Kind == cards.KindImage && !contain {
					p.FillGradient(ui.Rect{X: r.X, Y: r.Y + r.H - 46, W: r.W, H: 46}, ui.LinearGradient{
						Angle: 180,
						Stops: []ui.GradientStop{{Color: black.Alpha(0), At: 0}, {Color: black.Alpha(0.62), At: 1}},
					}, 0)
				}
			})
			if c.Kind == cards.KindImage && !contain {
				imgBox.Style(style.Justify(style.End), style.Padding(8, 10))
			}
			extraImgs := c.ImageCount - 1
			if (c.Kind == cards.KindImage && !contain) || extraImgs > 0 {
				imgBox.Children(func() {
					if extraImgs > 0 {
						cardExtraImagesBadge(extraImgs)
					}
					if c.Kind == cards.KindImage && !contain {
						ui.Text(c.Title).Style(style.FontSize(13), style.FontWeight(style.Semibold), style.TextColor(white), style.SingleLine(true))
					}
				})
			}
		}

		// Text & metadata content area.
		if hasMetaStrip {
			var inner ui.Element
			if c.Kind == cards.KindImage {
				inner = ui.Column().Style(style.Padding(8, 12), style.Gap(5), style.NoShrink(true))
			} else {
				inner = ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Padding(11, 12), style.Gap(6))
			}
			inner.Children(func() {
				if c.Kind != cards.KindImage || contain {
					// Kind badge + single-line title.
					ui.Row().Style(style.Align(style.Center), style.Gap(6), style.NoShrink(true)).Children(func() {
						cardKindBadgePill(t, c.Kind, false)
						ui.Text(c.Title).Style(style.FontSize(13.5), style.FontWeight(style.Semibold), style.TextColor(ink.Alpha(0.94)), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
					})
				}
				if c.Kind != cards.KindImage {
					lines := 4
					if c.CoverImage != "" {
						lines = 3
					} else if c.Kind == cards.KindMixed {
						lines = 8
					}
					// Flexible body slot pushes footer metadata cleanly to the bottom
					// edge so cards with short/empty excerpts keep identical proportions.
					ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip)).Children(func() {
						a.cardBodyPreview(t, c, 12.5, 1.48, ink.Alpha(0.76), cardPreviewOptions{lines: lines, separateCover: true, digest: true})
						if c.ParseError != "" {
							ui.Text(i18n.T("元数据无法读取")).Style(style.FontSize(11), style.TextColor(t.Danger))
						}
					})
				} else if c.ParseError != "" {
					ui.Text(i18n.T("元数据无法读取")).Style(style.FontSize(11), style.TextColor(t.Danger))
				}

				if len(c.Tags) > 0 || !c.Source.Empty() || a.cardUI.allSpaces {
					ui.Column().Style(style.Gap(4), style.NoShrink(true)).Children(func() {
						cardTileTagsRow(c.Tags, ink)
						if !c.Source.Empty() || a.cardUI.allSpaces {
							ui.Row().Style(style.Align(style.Center), style.Gap(5)).Children(func() {
								if !c.Source.Empty() {
									ui.Icon(cardSourceIcon(c.Source.Kind)).Style(style.FontSize(11.5), style.TextColor(accInk), style.NoShrink(true))
									ui.Text(cardSourceFooterLabel(c.Source)).Style(style.FontSize(11), style.TextColor(ink.Alpha(0.68)), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
								} else {
									ui.Spacer()
								}
								if a.cardUI.allSpaces && c.SpaceName != "" {
									ui.Text(c.SpaceName).Style(style.FontSize(10.5), style.TextColor(ink.Alpha(0.60)), style.NoShrink(true))
								}
							})
						}
					})
				}
			})
		}
	})

	card.OnClick(func() {
		a.selectLibraryCard(c)
	})
	a.attachCardContextMenu(card, c)
}

func (a *App) attachCardContextMenu(el ui.Element, c cards.Card) {
	a.contextMenu(el, func(m *editor.PopupMenu) {
		menuItem(m, iconPlus, i18n.T("引用嵌入到当前文章")).OnClick(func() {
			a.closeLibrary()
			a.insertCardIntoActiveDoc(c, false)
		})
		menuItem(m, iconFile, i18n.T("作为普通内容插入")).OnClick(func() {
			a.closeLibrary()
			a.insertCardIntoActiveDoc(c, true)
		})
		m.Separator()
		menuItem(m, iconPencil, i18n.T("编辑卡片…")).OnClick(func() {
			a.openCardModal(c, false)
		})
		if !c.Source.Empty() {
			menuItem(m, iconExternalLink, i18n.T("打开出处")).OnClick(func() {
				a.openCardSource(c)
			})
		}
		menuItem(m, iconFolderOpen, i18n.T("打开文件位置")).OnClick(func() {
			a.revealCardFile(c)
		})
		m.Separator()
		menuDangerItem(m, iconTrash, i18n.T("移到废纸篓")).OnClick(func() {
			a.requestDeleteCard(c)
		})
	})
}

// libraryCardsAlbum renders image cards as a tight photo album grouped by tag.
func (a *App) libraryCardsAlbum(t *ui.Theme, items []cards.Card, cols int) {
	ink := libraryInk(t)
	type albumGroup struct {
		name  string
		cards []cards.Card
	}
	byName := map[string]int{}
	var groups []albumGroup
	for _, c := range items {
		album := i18n.T("未分类相册")
		if len(c.Tags) > 0 {
			album = c.Tags[0]
		}
		idx, ok := byName[album]
		if !ok {
			idx = len(groups)
			byName[album] = idx
			groups = append(groups, albumGroup{name: album})
		}
		groups[idx].cards = append(groups[idx].cards, c)
	}

	ui.Column().Style(style.Gap(18), style.Padding(2, 2, 16, 2)).Children(func() {
		for _, g := range groups {
			g := g
			ui.Column().Key("album:" + g.name).Style(style.Gap(10)).Children(func() {
				ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
					ui.Icon(iconImage).Style(style.FontSize(14), style.TextColor(ink.Alpha(0.6)))
					ui.Text(g.name).Style(style.FontSize(13.5), style.FontWeight(style.Semibold), style.TextColor(ink.Alpha(0.85)))
					ui.Text(fmt.Sprintf("· %d", len(g.cards))).Style(style.FontSize(12), style.TextColor(ink.Alpha(0.5)))
				})
				// Chunk into rows of `cols`.
				for i := 0; i < len(g.cards); i += cols {
					end := min(len(g.cards), i+cols)
					rowCards := g.cards[i:end]
					ui.Row().Style(style.Gap(10)).Children(func() {
						for _, c := range rowCards {
							c := c
							isSel := func() bool {
								return a.cardUI.detailOpen && a.cardUI.selectedID == c.ID && a.cardUI.selectedSp == c.SpaceID
							}
							cover := a.gridCover(c)
							tile := ui.Box().Key("album-tile:"+c.ID).
								Style(style.Grow(1), style.MinWidth(0), style.Height(cardTileHeightCompact), style.Radius(12), style.Overflow(style.Clip), style.Background(ink.Alpha(0.06)), style.BorderWidth(1.5), style.BorderColor(func() style.Color { a.watchModel(); return cardSurfaceBorder(t, isSel()) }), style.Cursor(style.CursorPointer), style.Justify(style.End), style.Padding(8, 10)).
								Style(style.Hover(style.Y(-1.5)), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Pose: true})).
								FocusRingOffset(-1.5).
								Focusable().Role(ui.RoleButton).Label(c.Title)
							tile.Draw(func(p *ui.Painter, r ui.Rect) {
								if bitmap := cover(p, r); bitmap != nil {
									editor.PaintCardCover(p, bitmap, r, 0, c.IsCoverContain(), c.CoverX, c.CoverY)
								}
								p.FillGradient(ui.Rect{X: r.X, Y: r.Y + r.H - 42, W: r.W, H: 42}, ui.LinearGradient{
									Angle: 180,
									Stops: []ui.GradientStop{{Color: black.Alpha(0), At: 0}, {Color: black.Alpha(0.62), At: 1}},
								}, 0)
							})
							tile.Children(func() {
								if extraImgs := c.ImageCount - 1; extraImgs > 0 {
									cardExtraImagesBadge(extraImgs)
								}
								ui.Text(c.Title).Style(style.FontSize(12.5), style.FontWeight(style.Medium), style.TextColor(white), style.SingleLine(true))
							})
							tile.OnClick(func() {
								a.selectLibraryCard(c)
							})
							a.attachCardContextMenu(tile, c)
						}
						for pad := len(rowCards); pad < cols; pad++ {
							ui.Box().Style(style.Grow(1), style.MinWidth(0))
						}
					})
				}
			})
		}
	})
}

func cardExtraImagesBadge(extra int) {
	if extra <= 0 {
		return
	}
	ui.Box().Style(style.Position(style.Absolute), style.Top(8), style.Right(8), style.Height(20), style.Padding(0, 7), style.Radius(10), style.Background(black.Alpha(0.58)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Text(fmt.Sprintf(i18n.T("+%d 图"), extra)).Style(style.FontSize(10.5), style.FontWeight(style.Medium), style.TextColor(white), style.NoWrap(true))
	})
}

type cardPreviewOptions struct {
	lines         int
	separateCover bool
	digest        bool
	draftAssets   cardDraftAssets
}

func (a *App) cardBodyPreview(t *ui.Theme, c cards.Card, size, line float32, ink style.Color, preview cardPreviewOptions) {
	maxLines := preview.lines
	body := strings.TrimSpace(c.Body)
	if body == "" {
		return
	}
	label := body
	if maxLines > 0 {
		label = c.Excerpt
	}
	if preview.digest {
		var digestDoc *model.Document
		cacheKey := ""
		if c.ID != "" {
			cacheKey = c.SpaceID + "\x00" + c.ID
			if cached, ok := a.cardUI.digestCache[cacheKey]; ok && cached.body == body {
				if cached.isPlain {
					ui.Text(label).Style(style.FontSize(size), style.LineHeight(line), style.TextColor(ink), style.MaxLines(maxLines))
					return
				}
				digestDoc = cached.doc
			}
		}
		if digestDoc == nil {
			parsed := editor.ImportMarkdown(body)
			isPlain := len(parsed.Blocks) == 1 && parsed.Blocks[0].Kind == "paragraph" && parsed.Blocks[0].Text() == body && !strings.ContainsAny(body, "$\\")
			if !isPlain {
				digestDoc = editor.DigestCardDocument(parsed)
			}
			if cacheKey != "" {
				if a.cardUI.digestCache == nil {
					a.cardUI.digestCache = map[string]cardDigestCacheEntry{}
				}
				a.cardUI.digestCache[cacheKey] = cardDigestCacheEntry{body: body, doc: digestDoc, isPlain: isPlain}
			}
			if isPlain {
				ui.Text(label).Style(style.FontSize(size), style.LineHeight(line), style.TextColor(ink), style.MaxLines(maxLines))
				return
			}
		}
		if len(digestDoc.Blocks) == 0 {
			return
		}
		pt := *t
		pt.Text = ink
		// Match card ink across plain-text and lightweight-Markdown cards, and allow
		// tiny 4px inter-block gaps without spilling onto an extra line of a paragraph.
		maxH := float32(0)
		if maxLines > 0 {
			slack := min(float32(max(0, maxLines-1))*4, size*line*0.65)
			maxH = float32(maxLines)*size*line + slack
		}
		options := editor.Options{Theme: &pt, FontSize: size, LineHeight: line, FontFamily: a.prefs.BodyBaseFamily(), LatinFontFamily: a.prefs.BodyLatinFamily(), LatinXHeightRatio: a.latinXHeightRatio(), CodeFontFamily: a.prefs.CodeFamily(), FontRevision: a.fonts.revision, NoVisualAutoSpace: !a.prefs.VisualAutoSpace(), NoSmartWrap: !a.prefs.SmartWrap(),
			LoadImage: func(url string) editor.ImageResource {
				if data, staged := preview.draftAssets[url]; staged {
					return decodeImageBytes(data, true)
				}
				return a.cardImageResource(c, url, maxLines == 0)
			}}
		editor.CardDigestPreview(digestDoc, options, maxH).Role(ui.RoleText).Label(label)
		return
	}
	doc := editor.ImportMarkdown(body)
	if len(doc.Blocks) == 1 && doc.Blocks[0].Kind == "paragraph" && doc.Blocks[0].Text() == body && !strings.ContainsAny(body, "$\\") {
		ui.Text(label).Style(style.FontSize(size), style.LineHeight(line), style.TextColor(ink), style.MaxLines(maxLines))
		return
	}
	// The cover is presented separately from the body text.
	for i, block := range doc.Blocks {
		if preview.separateCover && block.Kind == "image" && block.URL == c.CoverImage {
			doc.Blocks = slices.Delete(doc.Blocks, i, i+1)
			break
		}
	}
	if len(doc.Blocks) == 0 {
		return
	}
	options := editor.Options{Theme: t, FontSize: size, LineHeight: line, FontFamily: a.prefs.BodyBaseFamily(), LatinFontFamily: a.prefs.BodyLatinFamily(), LatinXHeightRatio: a.latinXHeightRatio(), CodeFontFamily: a.prefs.CodeFamily(), FontRevision: a.fonts.revision, NoVisualAutoSpace: !a.prefs.VisualAutoSpace(), NoSmartWrap: !a.prefs.SmartWrap(),
		LoadImage: func(url string) editor.ImageResource {
			if data, staged := preview.draftAssets[url]; staged {
				return decodeImageBytes(data, true)
			}
			return a.cardImageResource(c, url, maxLines == 0)
		}}
	editor.MarkdownPreview(doc, options, float32(maxLines)*size*line).Role(ui.RoleText).Label(label)
}
