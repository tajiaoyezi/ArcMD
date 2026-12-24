package dbview

import (
	"fmt"
	"slices"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uiscroll"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func galleryView(
	st *State,
	view database.ViewConfig,
	db *database.Database,
	res *database.QueryResult,
	opts Options,
	pal Palette,
) {
	gcfg := database.GalleryViewConfig{
		CardSize:    "medium",
		CoverSource: "cover",
		ShowIcon:    true,
	}
	if view.Gallery != nil {
		gcfg = *view.Gallery
		if gcfg.CoverSource == "" {
			gcfg.CoverSource = "cover"
		}
	}
	minCardW, coverH := galleryCardDimensions(gcfg.CardSize)

	var scroller ui.Element
	ui.Column().Key("gallery-scroll-wrap").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		scroller = ui.ScrollView().Key("gallery-scroll").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.PaddingEnd(uiscroll.Gutter))
		uiscroll.Attach(scroller, uiscroll.Options{Vertical: true, Track: st.GalleryScroll})
	})
	padX := float32(22)
	gap := float32(14)
	props := visibleNonTitleProps(db, &view)
	size := scroller.Size()

	scroller.Children(func() {
		ui.DynamicOn(func() float32 { return st.rememberWidth("gallery:"+view.ID, size.Get().Width) }, func(measuredW float32) {
			availW := measuredW - 2*padX
			if availW <= 120 {
				availW = 860
			}
			cols := max(1, int((availW+gap)/(minCardW+gap)))
			cardW := (availW - float32(cols-1)*gap) / float32(cols)
			animatePos := measuredW > 120

			ui.Column().Key("gallery-body").Style(s.Padding(14, padX, 24, padX), s.Gap(16)).Children(func() {
				if len(res.Groups) == 0 {
					renderGalleryGrid(st, &view, db, res, res.Rows, cols, cardW, coverH, gap, animatePos, gcfg, props, "", database.EmptyValue(), opts, pal)
					return
				}
				for i := range res.Groups {
					g := res.Groups[i]
					ui.Column().Key("gg:" + g.Key).Style(s.Gap(10)).Children(func() {
						renderGalleryGroupHeader(st, &view, db, g, opts, pal)
						if !g.Collapsed {
							gPropID := ""
							if view.Group != nil {
								gPropID = view.Group.PropertyID
							}
							renderGalleryGrid(st, &view, db, res, g.Rows, cols, cardW, coverH, gap, animatePos, gcfg, props, gPropID, g.Value, opts, pal)
						}
					})
				}
			})
		})
	})
}

func galleryCardDimensions(cardSize string) (minW, coverH float32) {
	switch cardSize {
	case "small":
		return 196, 112
	case "large":
		return 340, 192
	default:
		return 264, 148
	}
}

func renderGalleryGroupHeader(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	g database.RecordGroup,
	opts Options,
	pal Palette,
) {
	hdr := ui.Row().Key("ggh:"+g.Key).Style(s.Height(32), s.Padding(0, 8), s.Radius(8), s.Gap(8), s.Align(s.Center), s.Cursor(s.CursorPointer), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true})).Role(ui.RoleButton).Label(g.Label)

	hdr.Style(s.Hover(s.Background(pal.RowHover)))
	hdr.Children(func() {
		renderAnimatedChevron("ggh-chev:"+g.Key, g.Collapsed, 13, pal.TextMuted)
		if g.Color != "" && g.Color != "default" {
			isStatus := false
			if view.Group != nil {
				if gp, idx := db.PropertyByID(view.Group.PropertyID); idx >= 0 && gp.Type == database.PropStatus {
					isStatus = true
				}
			}
			renderTagPill(g.Label, g.Color, isStatus, pal)
		} else {
			ui.Text(g.Label).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.Text), s.SingleLine(true))
		}
		ui.Textf("%d", g.Count).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.SingleLine(true))
	})
	hdr.OnClick(func() {
		if view.Group != nil {
			vc := view.Clone()
			vc.Group.Collapsed = toggleStringInSlice(slices.Clone(vc.Group.Collapsed), g.Key)
			saveViewAndNotify(st, vc, opts)
		}
	})
}

func renderGalleryGrid(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	res *database.QueryResult,
	rows []*database.Record,
	cols int,
	cardW, coverH, gap float32,
	animatePos bool,
	gcfg database.GalleryViewConfig,
	props []database.Property,
	groupPropID string,
	groupVal database.Value,
	opts Options,
	pal Palette,
) {
	type gridEntry struct {
		rec   *database.Record
		isAdd bool
	}
	entries := make([]gridEntry, 0, len(rows)+1)
	for _, r := range rows {
		if r != nil {
			entries = append(entries, gridEntry{rec: r})
		}
	}
	if !opts.ReadOnly {
		entries = append(entries, gridEntry{isAdd: true})
	}

	minCardH := coverH + 64
	if gcfg.CoverSource == "none" {
		minCardH = 88
	}

	for start := 0; start < len(entries); start += cols {
		end := min(len(entries), start+cols)
		ui.Row().Key(fmt.Sprintf("grow:%s:%d", groupPropID+groupVal.PlainString(), start)).Style(s.Gap(gap), s.Align(s.Stretch)).Children(func() {
			for i := start; i < end; i++ {
				ent := entries[i]
				if ent.isAdd {
					renderGalleryAddCard(st, db, minCardH, groupPropID, groupVal, opts, pal)
					continue
				}
				renderGalleryCard(st, view, db, res, ent.rec, coverH, animatePos, gcfg, props, opts, pal)
			}
			for pad := end - start; pad < cols; pad++ {
				ui.Box().Style(s.Grow(1), s.MinWidth(0))
			}
		})
	}
	_ = cardW
}

func renderGalleryCard(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	res *database.QueryResult,
	rec *database.Record,
	coverH float32,
	animatePos bool,
	gcfg database.GalleryViewConfig,
	props []database.Property,
	opts Options,
	pal Palette,
) {
	cardBg := pal.Paper
	tintBg, tintAccent, tinted := tintedRowBackground(pal, res, rec.ID)
	if tinted {
		cardBg = tintBg
	}
	card := ui.Column().Key("gcard:"+rec.ID).Style(s.Grow(1), s.MinWidth(0), s.Radius(12), s.Background(cardBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 4, Spread: 0, Color: pal.ShadowEdge}), s.Cursor(s.CursorPointer), s.Overflow(s.Clip)).Focusable().Role(ui.RoleListItem).Label(rec.Title)

	cardDragging := false
	cardSettling := st.Motion.isSettling(dragKindCard, rec.ID)
	if !opts.ReadOnly && len(view.Sorts) == 0 {
		card.Drag(rowDrag{recordID: rec.ID})
		cardDragging = st.Motion.trackDrag(card, dragKindCard, rec.ID, rec.Title, "", pal.Accent, false)
	}
	if cardDragging {
		card.Style(ui.LiveOpacity(0.28))
		card.DrawOver(func(p *ui.Painter, r ui.Rect) {
			paintDashedGhost(p, r, 12, pal.Accent)
		})
	} else if cardSettling {
		card.Style(ui.LiveOpacity(0.16))
	} else {
		cardTrans := ui.Animate(&ui.Transition{Animation: dbSpringCard, Position: animatePos, Colors: true, Shadow: true, ExitDuration: 150 * time.Millisecond, Opacity: true, Pose: true})
		if st.Motion.IsRecentlyCreated(rec.ID, ui.Current().Now()) {
			card.Style(s.Of(cardTrans, s.Enter(s.Y(-8), s.Scale(0.96), s.Opacity(0.78)), s.Exit(s.Scale(0.94), s.Opacity(0))))
		} else {
			card.Style(s.Of(cardTrans, s.Exit(s.Scale(0.94), s.Opacity(0))))
		}
	}
	if tinted {
		card.DrawOver(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: 3, H: r.H}, tintAccent, 0)
		})
	}
	st.Motion.drawPulse(card, rec.ID, 12, pal.Accent)

	if !cardDragging {
		card.Style(s.Hover(s.BorderWidth(1), s.BorderColor(pal.BorderStrong), s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 20, Spread: -4, Color: pal.ShadowEdge})))
	}
	applyCardHoverLift(card, cardDragging)

	if !opts.ReadOnly && len(view.Sorts) == 0 {
		card.OnDrop(func(d rowDrag, _ ui.Point) {
			if d.recordID != rec.ID {
				reorderRecordRow(st, view, res, d.recordID, rec.ID, opts)
			}
		})
		dropOver := ui.NewSignal(false)
		card.OnDragOver(func(d rowDrag, over bool) { dropOver.Set(over && d.recordID != rec.ID) })
		card.Style(s.When(dropOver, s.BorderWidth(1.5), s.BorderColor(pal.Accent)))
	}

	attachRecordContextMenu(card, st, rec, opts)

	childClicked := new(bool)
	card.Children(func() {
		renderCardPreview(db, rec, gcfg.CoverSource, gcfg.FitImage, coverH, true, opts, pal)
		ui.Column().Key("gcard-body").Style(s.Padding(10, 12), s.Gap(6), s.MinWidth(0)).Children(func() {
			renderCardTitleRow(st, db, rec, gcfg.ShowIcon, true, opts, pal, childClicked)
			renderCardProperties(st, rec, props, false, opts, pal, childClicked)
		})
	})

	card.OnClick(func() {
		if *childClicked {
			*childClicked = false
			return
		}
		if opts.OnOpenRecord != nil {
			opts.OnOpenRecord(rec, resolveCardOpenMode(*view))
		}
	})
}

func renderGalleryAddCard(
	st *State,
	db *database.Database,
	minH float32,
	groupPropID string,
	groupVal database.Value,
	opts Options,
	pal Palette,
) {
	box := ui.Column().Key("gadd:"+groupPropID+":"+groupVal.PlainString()).
		Style(s.Grow(1), s.MinWidth(0), s.MinHeight(minH), s.Radius(12), s.Align(s.Center), s.Justify(s.Center), s.Gap(6), s.Cursor(s.CursorPointer), ui.Animate(&ui.Transition{Animation: dbSpringCard, Position: true, Colors: true})).Focusable().Role(ui.RoleButton).Label(i18n.T("新建页面"))

	box.Style(s.Hover(s.Background(pal.RowHover)))
	applyPressSpring(box, false)
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		col := pal.BorderStrong
		if p.Hovered() {
			col = pal.Accent.Alpha(0.6)
		}
		p.StrokeDashed(rectInset(r, 0.5), col, 12, 1.2)
	})
	box.Children(func() {
		ui.Icon(iconPlus).Style(s.FontSize(18), s.TextColor(pal.TextMuted))
		ui.Text(i18n.T("新建页面")).Style(s.FontSize(13), s.TextColor(pal.TextMuted), s.SingleLine(true))
	})
	box.OnClick(func() {
		var initial map[string]database.Value
		if groupPropID != "" && !groupVal.IsEmpty() {
			initial = map[string]database.Value{groupPropID: groupVal}
			if gp, idx := db.PropertyByID(groupPropID); idx >= 0 {
				if view := st.ActiveView(); view != nil && view.Group != nil {
					if v, ok := resolveGroupDropValue(*gp, *view.Group, nil, "", groupVal.PlainString(), groupVal, opts.Now); ok {
						initial[groupPropID] = v
					}
				}
			}
		}
		createRecordWithInitial(st, db, initial, opts)
	})
}
