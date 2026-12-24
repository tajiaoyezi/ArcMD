package dbview

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/uimenu"
	"github.com/Ciao1019/ArcMD/internal/uiscroll"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func feedView(
	st *State,
	view database.ViewConfig,
	db *database.Database,
	res *database.QueryResult,
	opts Options,
	pal Palette,
) {
	fcfg := database.FeedViewConfig{ShowExcerpt: true, ShowImage: true}
	if view.Feed != nil {
		fcfg = *view.Feed
	}

	statusProp := resolveFeedStatusProp(db, fcfg)
	dateProp := resolveFeedDateProp(db, fcfg)
	excludeIDs := make([]string, 0, 2)
	if statusProp != nil && statusProp.ID != "" {
		excludeIDs = append(excludeIDs, statusProp.ID)
	}
	if dateProp != nil && dateProp.ID != "" && dateProp.Type == database.PropDate {
		excludeIDs = append(excludeIDs, dateProp.ID)
	}
	cardProps := visibleNonTitleProps(db, &view, excludeIDs...)

	var scroller ui.Element
	ui.Column().Key("feed-scroll-wrap").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		scroller = ui.ScrollView().Key("feed-scroll").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.PaddingEnd(uiscroll.Gutter))
		uiscroll.Attach(scroller, uiscroll.Options{Vertical: true, Track: st.FeedScroll})
	})
	scroller.Children(func() {
		ui.Column().Key("feed-center").Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(16, 20, 28, 20)).Children(func() {
			ui.Column().Key("feed-stream").Style(s.Width(720), s.MaxWidth(s.Percent(100)), s.Gap(12)).Children(func() {
				if !opts.ReadOnly {
					renderFeedQuickCompose(st, db, opts, pal)
				}

				if res == nil || len(res.Rows) == 0 {
					ui.Column().Key("feed-empty").Style(s.Padding(40), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
						ui.Icon(iconViewFeed).Style(s.FontSize(26), s.TextColor(pal.TextMuted.Alpha(0.45)))
						ui.Text(i18n.T("暂无条目")).Style(s.FontSize(13.5), s.TextColor(pal.TextMuted))
					})
					return
				}

				if len(res.Groups) > 0 {
					for i := range res.Groups {
						g := res.Groups[i]
						renderGalleryGroupHeader(st, &view, db, g, opts, pal)
						if !g.Collapsed {
							for _, r := range g.Rows {
								if r != nil {
									renderFeedCard(st, view, db, res, r, statusProp, dateProp, cardProps, fcfg, opts, pal)
								}
							}
						}
					}
					return
				}

				for _, r := range res.Rows {
					if r != nil {
						renderFeedCard(st, view, db, res, r, statusProp, dateProp, cardProps, fcfg, opts, pal)
					}
				}
			})
		})
	})
}

func renderFeedQuickCompose(
	st *State,
	db *database.Database,
	opts Options,
	pal Palette,
) {
	draft := ui.NewSignal(st.FeedQuickDraft)
	post := func() {
		title := strings.TrimSpace(st.FeedQuickDraft)
		if title == "" {
			return
		}
		rec, err := st.Store.CreateRecord(title, nil, "")
		if err != nil {
			if opts.OnNotify != nil {
				opts.OnNotify(err.Error())
			}
			return
		}
		draft.Set("")
		st.FeedQuickDraft = ""
		st.Motion.TrackCreated(rec.ID)
		if opts.OnAfterCreate != nil {
			opts.OnAfterCreate(rec)
		}
		if opts.OnChanged != nil {
			var affected []string
			if rec.Path != "" {
				affected = []string{rec.Path}
			}
			opts.OnChanged(affected)
		}
	}

	ui.Row().Key("feed-compose").Style(s.Padding(10, 12), s.Radius(11), s.Background(pal.Paper), s.BorderWidth(1), s.BorderColor(pal.Border), s.Gap(8), s.Align(s.Center), s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: pal.ShadowEdge})).Children(func() {
		in := uimenu.BoundTextInput(draft)
		in.OnChange(func() { st.FeedQuickDraft = draft.Peek() })
		in.
			Placeholder(i18n.T("快速发布一条动态，回车创建…")).Label(i18n.T("快速发布")).
			Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.Padding(4, 10), s.Radius(7), s.Background(pal.Surface), s.TextColor(pal.Text))
		in.OnSubmit(post)
		empty := func() bool { return strings.TrimSpace(draft.Get()) == "" }
		btn := ui.PrimaryButton(i18n.T("发布")).Key("feed-quick-btn").Style(s.Height(32), s.Padding(0, 14)).Disabled(empty)
		btn.OnClick(post)
	})
	_ = db
}

func renderFeedCard(
	st *State,
	view database.ViewConfig,
	db *database.Database,
	res *database.QueryResult,
	rec *database.Record,
	statusProp *database.Property,
	dateProp *database.Property,
	cardProps []database.Property,
	fcfg database.FeedViewConfig,
	opts Options,
	pal Palette,
) {
	padY, padX := float32(14), float32(16)
	gap := float32(9)
	covH := float32(196)
	if fcfg.Compact {
		padY, padX = 10, 14
		gap = 6
		covH = 128
	}

	cardBg := pal.Paper
	tintBg, tintAccent, tinted := tintedRowBackground(pal, res, rec.ID)
	if tinted {
		cardBg = tintBg
	}
	card := ui.Column().Key("fcard:"+rec.ID).Style(s.Radius(12), s.Background(cardBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 4, Spread: 0, Color: pal.ShadowEdge}), s.Padding(padY, padX), s.Gap(gap), s.Cursor(s.CursorPointer), s.Overflow(s.Clip)).
		Focusable().Role(ui.RoleArticle).Label(rec.Title)
	cardTrans := ui.Animate(&ui.Transition{Animation: dbSpringCard, Position: true, Colors: true, Shadow: true, ExitDuration: 150 * time.Millisecond, Opacity: true, Pose: true})
	if st.Motion.IsRecentlyCreated(rec.ID, ui.Current().Now()) {
		card.Style(s.Of(cardTrans, s.Enter(s.Y(-8), s.Scale(0.97), s.Opacity(0.78)), s.Exit(s.Scale(0.95), s.Opacity(0))))
	} else {
		card.Style(s.Of(cardTrans, s.Exit(s.Scale(0.95), s.Opacity(0))))
	}
	if tinted {
		card.DrawOver(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: 3, H: r.H}, tintAccent, 0)
		})
	}
	st.Motion.drawPulse(card, rec.ID, 12, pal.Accent)
	card.Style(s.Hover(s.BorderWidth(1), s.BorderColor(pal.BorderStrong), s.Shadow(s.BoxShadow{X: 0, Y: 6, Blur: 16, Spread: -3, Color: pal.ShadowEdge})))
	applyCardHoverLift(card, false)
	attachRecordContextMenu(card, st, rec, opts)

	childClicked := new(bool)
	card.Children(func() {
		// Header meta row: timestamp + status badge.
		dateStr := ""
		if dateProp != nil {
			if dv := rec.ValueFor(*dateProp); !dv.IsEmpty() {
				dateStr = database.FormatValue(*dateProp, dv)
			}
		}
		if dateStr == "" && !rec.UpdatedAt.IsZero() {
			dateStr = rec.UpdatedAt.Format("2006-01-02")
		}

		hasStatus := false
		var statusVal string
		var statusOpt database.SelectOption
		if statusProp != nil {
			if sv := rec.ValueFor(*statusProp); !sv.IsEmpty() {
				hasStatus = true
				statusVal = sv.Text
				statusOpt = findOption(*statusProp, statusVal)
			}
		}

		if dateStr != "" || hasStatus {
			ui.Row().Key("fmeta").Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				if dateStr != "" {
					ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
						ui.Icon(iconViewCalendar).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
						ui.Text(dateStr).Style(s.FontSize(11.5), s.TextColor(pal.TextMuted), s.SingleLine(true))
					})
				} else {
					ui.Box()
				}
				if hasStatus {
					renderTagPill(statusVal, statusOpt.Color, true, pal)
				}
			})
		}

		// Title.
		renderCardTitleRow(st, db, rec, true, true, opts, pal, childClicked)

		// Optional Cover thumbnail when the record specifies an image.
		if fcfg.ShowImage && rec.Cover != "" && opts.LoadImage != nil {
			if bmp := opts.LoadImage(rec.Path, rec.Cover); bmp != nil {
				ui.Box().Key("fcov:"+rec.ID).Style(s.Height(covH), s.Radius(8), s.Background(pal.Surface), s.BorderWidth(1), s.BorderColor(pal.Border), s.Overflow(s.Clip)).Children(func() {
					ui.Image(bmp).Fit(ui.Cover).Key("fimg:"+rec.ID).Style(s.Width(s.Percent(100)), s.Height(covH))
				})
			}
		}

		// Optional Markdown Excerpt.
		if fcfg.ShowExcerpt {
			txt := strings.TrimSpace(rec.Excerpt)
			if txt == "" {
				txt = strings.TrimSpace(rec.Body)
			}
			if runes := []rune(txt); len(runes) > 240 {
				txt = string(runes[:240]) + "…"
			}
			if txt != "" && !fcfg.Compact {
				ui.Text(txt).Style(s.FontSize(13), s.LineHeight(1.55), s.TextColor(pal.TextMuted))
			} else if txt != "" && fcfg.Compact {
				ui.Text(txt).Style(s.FontSize(12.5), s.TextColor(pal.TextMuted), s.SingleLine(true))
			}
		}

		// Property pills / quick checkbox footer.
		if len(cardProps) > 0 {
			renderCardProperties(st, rec, cardProps, true, opts, pal, childClicked)
		}
	})

	card.OnClick(func() {
		if *childClicked {
			*childClicked = false
			return
		}
		if opts.OnOpenRecord != nil {
			opts.OnOpenRecord(rec, resolveCardOpenMode(view))
		}
	})
	_ = fmt.Sprint
	_ = slices.Clip([]string{})
}
