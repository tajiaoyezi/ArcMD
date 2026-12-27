package editor

import (
	"encoding/json"
	"html"
	"maps"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/pdf"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	dbDefaultInlineH = float32(380)
	dbMinInlineH     = float32(220)
	dbMaxInlineH     = float32(760)
	dbMargin         = float32(14)

	dbViewOpenPrefix = "<!-- " + DatabaseEmbedMark
	dbViewCloseTag   = "<!-- /" + DatabaseEmbedMark + " -->"

	// DatabaseEmbedMark is in the source of every page that shows a database.
	DatabaseEmbedMark = "arcmd-db:view"
)

// DatabaseEmbedSpec describes an amphibious database Linked View embedded in Markdown.
type DatabaseEmbedSpec struct {
	Target string  `json:"target,omitempty"`
	ViewID string  `json:"view,omitempty"`
	Height float32 `json:"height,omitempty"`
}

// FormatDatabaseEmbed serializes spec and snapshotMD into the amphibious Markdown block.
func FormatDatabaseEmbed(spec DatabaseEmbedSpec, snapshotMD string) string {
	rawJSON, _ := json.Marshal(spec)
	safeJSON := strings.ReplaceAll(string(rawJSON), "-->", `--\u003e`)
	safeJSON = strings.ReplaceAll(safeJSON, "<!--", `\u003c!--`)
	openLine := dbViewOpenPrefix + " " + safeJSON + " -->"
	snap := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(snapshotMD, "\r\n", "\n"), "\r", "\n"))
	if snap == "" {
		return openLine + "\n\n" + dbViewCloseTag
	}
	return openLine + "\n\n" + snap + "\n\n" + dbViewCloseTag
}

func parseDatabaseOpenComment(s string) (DatabaseEmbedSpec, bool) {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, dbViewOpenPrefix) || !strings.HasSuffix(trimmed, "-->") {
		return DatabaseEmbedSpec{}, false
	}
	if strings.Contains(trimmed, dbViewCloseTag) {
		return DatabaseEmbedSpec{}, false
	}
	payload := strings.TrimSpace(trimmed[len(dbViewOpenPrefix) : len(trimmed)-3])
	if payload == "" {
		return DatabaseEmbedSpec{}, true
	}
	var spec DatabaseEmbedSpec
	if err := json.Unmarshal([]byte(payload), &spec); err != nil {
		return DatabaseEmbedSpec{}, false
	}
	return spec, true
}

func isDatabaseOpenComment(s string) bool {
	_, ok := parseDatabaseOpenComment(s)
	return ok
}

func isDatabaseCloseComment(s string) bool {
	return strings.TrimSpace(s) == dbViewCloseTag
}

// ParseDatabaseEmbed parses a complete amphibious Linked View raw block.
func ParseDatabaseEmbed(raw string) (DatabaseEmbedSpec, string, bool) {
	norm := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n"))
	if !strings.HasPrefix(norm, dbViewOpenPrefix) {
		return DatabaseEmbedSpec{}, "", false
	}
	endOpenRel := strings.Index(norm[len(dbViewOpenPrefix):], "-->")
	if endOpenRel < 0 {
		return DatabaseEmbedSpec{}, "", false
	}
	openEnd := len(dbViewOpenPrefix) + endOpenRel + 3
	closeIdx := strings.LastIndex(norm, dbViewCloseTag)
	if closeIdx < openEnd || strings.TrimSpace(norm[closeIdx+len(dbViewCloseTag):]) != "" {
		return DatabaseEmbedSpec{}, "", false
	}
	payload := strings.TrimSpace(norm[len(dbViewOpenPrefix) : openEnd-3])
	var spec DatabaseEmbedSpec
	if payload != "" {
		if err := json.Unmarshal([]byte(payload), &spec); err != nil {
			return DatabaseEmbedSpec{}, "", false
		}
	}
	snap := strings.TrimSpace(norm[openEnd:closeIdx])
	return spec, snap, true
}

func isDatabaseEmbedText(s string) bool {
	_, _, ok := ParseDatabaseEmbed(s)
	return ok
}

func isDatabaseBlock(b *document.Block) bool {
	return b != nil && b.Kind == "raw" && isDatabaseEmbedText(b.Text())
}

// InsertDatabaseEmbed inserts an amphibious Linked View block at the caret as
// one undoable editing step.
func (e *Editor) InsertDatabaseEmbed(target, viewID, snapshotMD string, height float32) {
	if e.ReadOnly {
		return
	}
	if height <= 0 {
		height = dbDefaultInlineH
	}
	spec := DatabaseEmbedSpec{Target: target, ViewID: viewID, Height: height}
	text := FormatDatabaseEmbed(spec, snapshotMD)
	e.Engine.Edit(func() {
		b := document.NewBlock("raw", text)
		e.Engine.Insert(b)
		p := document.NewBlock("paragraph", "")
		e.Engine.Insert(p)
	})
	e.sync()
	e.reveal = true
}

func (e *Editor) updateDatabaseBlockSpec(id string, spec DatabaseEmbedSpec, snapshotMD string) {
	if e.ReadOnly || id == "" {
		return
	}
	b := e.blockByID(id)
	if b == nil || !isDatabaseBlock(b) {
		return
	}
	next := FormatDatabaseEmbed(spec, snapshotMD)
	if b.Text() == next {
		return
	}
	anchor, caret := e.Anchor, e.Caret
	e.Engine.ReplaceBlockRuns(id, []document.Run{{Text: next}}, anchor, caret, e.Engine.Typing, e.Engine.Explicit)
	e.sync()
	e.ready = false
}

func databaseEmbedDisplayTitle(target, liveTitle string) string {
	if strings.TrimSpace(liveTitle) != "" {
		return strings.TrimSpace(liveTitle)
	}
	if strings.TrimSpace(target) != "" {
		base := path.Base(strings.ReplaceAll(target, `\`, "/"))
		base = strings.TrimSuffix(base, ".db.md")
		base = strings.TrimSuffix(base, ".md")
		if base != "" && base != "." {
			return base
		}
	}
	return i18n.T("未绑定数据库")
}

func (e *Editor) layoutDatabaseBlock(r *row, o Options, gap float32) float32 {
	b := r.leaf.Block
	spec, snapMD, _ := ParseDatabaseEmbed(b.Text())
	availW := r.rect.W
	if spec.Target != "" && (o.DatabaseSnapshot != nil || o.LoadDatabase != nil) {
		if e.databaseSnapshots == nil {
			e.databaseSnapshots = map[string]databaseResourceState{}
		}
		key := spec.Target + "\x00" + spec.ViewID
		state := databaseResourceState{target: spec.Target, viewID: spec.ViewID}
		if o.DatabaseSnapshot != nil {
			state.snapshot = o.DatabaseSnapshot(spec.Target, spec.ViewID)
		}
		if o.LoadDatabase != nil {
			_, _, state.revision, _ = o.LoadDatabase(spec.Target)
		}
		e.databaseSnapshots[key] = state
	}

	if e.printing {
		title, rows := resolveDatabasePrintTable(spec, snapMD, o)
		r.dbEmbed = true
		e.hasDBEmbeds = true
		r.dbPrint = &databasePrintTable{title: title, rows: rows}
		rowCount := max(1, len(rows))
		const headerH = float32(34)
		const tableRowH = float32(28)
		h := headerH + float32(rowCount)*tableRowH + 8
		r.dbRect = ui.Rect{X: r.rect.X, Y: r.rect.Y + dbMargin, W: availW, H: h}
		r.rect.H = 2*dbMargin + h + gap
		return r.rect.H
	}

	h := dbDefaultInlineH
	if custom, ok := e.dbHeights[b.ID]; ok {
		h = custom
	} else if spec.Height > 0 {
		h = spec.Height
	}
	h = max(dbMinInlineH, min(dbMaxInlineH, h))

	r.dbEmbed = true
	e.hasDBEmbeds = true
	r.dbRect = ui.Rect{X: r.rect.X, Y: r.rect.Y + dbMargin, W: availW, H: h}
	r.rect.H = 2*dbMargin + h + gap
	return r.rect.H
}

// databasePrintTable is what a printed page shows of an embedded database.
type databasePrintTable struct {
	title string
	rows  [][]string
}

func resolveDatabasePrintTable(spec DatabaseEmbedSpec, snapMD string, o Options) (string, [][]string) {
	liveTitle := ""
	liveSnap := snapMD
	if spec.Target != "" {
		if o.DatabaseSnapshot != nil {
			if s := strings.TrimSpace(o.DatabaseSnapshot(spec.Target, spec.ViewID)); s != "" {
				liveSnap = s
			}
		}
		if o.LoadDatabase != nil {
			if st, _, _, err := o.LoadDatabase(spec.Target); err == nil && st != nil {
				if db := st.Database(); db != nil {
					liveTitle = db.Title
					if liveSnap == snapMD && o.DatabaseSnapshot == nil {
						liveSnap = database.RenderGFMSnapshot("", db, st.Query(spec.ViewID, database.QueryOptions{}))
					}
				}
			}
		}
	}
	title := databaseEmbedDisplayTitle(spec.Target, liveTitle)
	rows := parseGFMTableCells(liveSnap)
	return title, rows
}

func (e *Editor) paintDatabaseRow(p *ui.Painter, bounds ui.Rect, r row, t *ui.Theme) bool {
	if !r.dbEmbed {
		return false
	}
	if !e.printing || r.dbPrint == nil {
		return true // interactive view rendered by databaseControls
	}
	box := r.dbRect
	box.X += bounds.X
	box.Y += bounds.Y
	p.Fill(box, t.Background, 8)
	p.Border(box, e.page.TableLine, 1, 8)

	const hdrH = float32(34)
	hdrFill := e.page.TableHeader
	if hdrFill.A == 0 {
		hdrFill = t.Background.Mix(t.Text, 0.04)
	}
	p.Clip(box, 8, func() {
		p.Fill(ui.Rect{X: box.X, Y: box.Y, W: box.W, H: hdrH}, hdrFill, 0)
		p.Line(box.X, box.Y+hdrH, box.X+box.W, box.Y+hdrH, 1, e.page.TableLine)
		p.Icon(iconDatabase, ui.Rect{X: box.X + 12, Y: box.Y + 10, W: 14, H: 14}, t.Accent)
		titleSpan := ui.Span{Text: r.dbPrint.title, Style: mygostyle.Of(mygostyle.Font("system-ui"), mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text))}
		p.RichText(box.X+32, box.Y+9, 0, titleSpan)

		rows := r.dbPrint.rows
		if len(rows) == 0 {
			p.RichText(box.X+14, box.Y+hdrH+10, 0, ui.Span{Text: i18n.T("暂无记录"), Style: mygostyle.Of(mygostyle.Font("system-ui"), mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))})
			return
		}
		cols := len(rows[0])
		if cols == 0 {
			return
		}
		colW := box.W / float32(cols)
		const rowH = float32(28)
		for ri, tr := range rows {
			ry := box.Y + hdrH + float32(ri)*rowH
			if ri > 0 {
				p.Line(box.X, ry, box.X+box.W, ry, 0.75, e.page.TableLine)
			}
			for ci := 0; ci < cols; ci++ {
				cx := box.X + float32(ci)*colW
				if ci > 0 {
					p.Line(cx, ry, cx, ry+rowH, 0.75, e.page.TableLine)
				}
				val := ""
				if ci < len(tr) {
					val = tr[ci]
				}
				sp := ui.Span{Text: val, Style: mygostyle.Of(mygostyle.Font("system-ui"), mygostyle.FontSize(11.5), mygostyle.TextColor(t.Text))}
				if ri == 0 {
					sp.Style = mygostyle.Of(sp.Style, mygostyle.FontWeight(mygostyle.Weight(600)))
					sp.Style = mygostyle.Of(sp.Style, mygostyle.TextColor(t.TextMuted))
				}
				p.Clip(ui.Rect{X: cx + 6, Y: ry + 2, W: max(4, colW-12), H: rowH - 4}, 0, func() {
					p.RichText(cx+8, ry+7, 0, sp)
				})
			}
		}
	})
	return true
}

// DatabaseViews are the views of the databases that the page shows.
func (e *Editor) DatabaseViews() []*dbview.State {
	return slices.Collect(maps.Values(e.dbStates))
}

// Keep the embedded list and its popup menus mounted while the editor receives pointer input.
// frame is told of each step of a motion.
func (e *Editor) mountDatabaseControls(o *Options, layout, frame *ui.Signal[uint64], grips *ui.Signal[[]embedGrip]) {
	type card struct {
		id, raw  string
		rect     ui.Rect
		readOnly bool
		revision uint64
	}
	cards := func() []card {
		layout.Get()
		if !e.hasDBEmbeds {
			return nil
		}
		var out []card
		for i := range e.visibleRows(1) {
			r := e.indexedRow(i)
			if !r.dbEmbed || r.dbRect.W <= 0 {
				continue
			}
			out = append(out, card{r.leaf.Block.ID, r.leaf.Block.Text(), r.dbRect, e.ReadOnly, e.resourceGeneration})
		}
		return out
	}
	var revision = ui.NewSignal(uint64(0))
	ui.WatchFunc(cards, func(_, _ []card) {
		revision.Set(revision.Peek() + 1)
		grips.Set(e.databaseEmbedGrips(*o))
	}, slices.Equal)
	ui.DynamicOn(revision.Get, func(uint64) { e.databaseControls(*o, layout, frame) })
}

func (e *Editor) databaseEmbedGrips(o Options) []embedGrip {
	if e.printing || e.ReadOnly {
		return nil
	}
	t := o.Theme
	var out []embedGrip
	for i := range e.visibleRows(1) {
		r := *e.indexedRow(i)
		if !r.dbEmbed || r.dbRect.W <= 0 {
			continue
		}
		b := r.leaf.Block
		id := b.ID
		spec, snapMD, _ := ParseDatabaseEmbed(b.Text())
		out = append(out, embedGrip{key: "db-resize:" + id, label: "拖动调整视图高度", block: id, box: r.dbRect, minHeight: dbMinInlineH, maxHeight: dbMaxInlineH, accent: t.Accent.Alpha(0.35), heights: &e.dbHeights, commit: func(height float32) {
			if math.Abs(float64(height-spec.Height)) >= 1 {
				nextSpec := spec
				nextSpec.Height = height
				e.updateDatabaseBlockSpec(id, nextSpec, snapMD)
			}
		}})
	}
	return out
}

func (e *Editor) databaseControls(o Options, layout, frame *ui.Signal[uint64]) {
	c := ui.Current()
	if e.printing {
		return
	}
	t := o.Theme

	rows := ui.Untrack(func() []int {
		var out []int
		for i := range e.visibleRows(1) {
			out = append(out, i)
		}
		return out
	})
	for _, i := range rows {
		r := *e.indexedRow(i)
		if !r.dbEmbed || r.dbRect.W <= 0 {
			continue
		}
		b := r.leaf.Block
		id := b.ID
		spec, snapMD, _ := ParseDatabaseEmbed(b.Text())
		owner, box := r.leaf.Owner, r.dbRect

		var store *database.Store
		var dbOpts dbview.Options
		var loadErr error
		if spec.Target != "" && e.loadDatabase != nil {
			store, dbOpts, _, loadErr = e.loadDatabase(spec.Target)
		}

		var db *database.Database
		if store != nil {
			db = store.Database()
		}
		liveTitle := ""
		if db != nil {
			liveTitle = db.Title
		}
		displayTitle := databaseEmbedDisplayTitle(spec.Target, liveTitle)

		var st *dbview.State
		if store != nil {
			if e.dbStates == nil {
				e.dbStates = map[string]*dbview.State{}
			}
			if e.dbSyncedView == nil {
				e.dbSyncedView = map[string]string{}
			}
			syncKey := id + "\x00" + spec.Target
			st = e.dbStates[id]
			if st != nil && st.Store != store && db != nil && db.ID != "" && st.Store.Database().ID == db.ID {
				// Another program changed the database, which was read anew.
				// What the user is doing in the table goes on.
				st.Store = store
			}
			if st == nil || st.Store != store {
				st = dbview.NewState(store)
				st.LocalView = true
				e.dbStates[id] = st
				delete(e.dbSyncedView, syncKey)
			}
			synced, ok := e.dbSyncedView[syncKey]
			if !ok || (spec.ViewID != "" && synced != spec.ViewID) {
				if spec.ViewID != "" && db != nil {
					if _, idx := db.ViewByID(spec.ViewID); idx >= 0 {
						st.SetActiveView(spec.ViewID)
					}
				}
				e.dbSyncedView[syncKey] = st.ActiveViewID()
			}
		}

		curViewID := spec.ViewID
		if st != nil {
			if avid := st.ActiveViewID(); avid != "" {
				curViewID = avid
			}
		}

		var boundView *database.ViewConfig
		if db != nil {
			if v, idx := db.ViewByID(curViewID); idx >= 0 {
				boundView = v
			} else if len(db.Views) > 0 {
				boundView = &db.Views[0]
				curViewID = boundView.ID
			}
		}

		refreshSnapshot := func() {
			if e.ReadOnly || spec.Target == "" {
				return
			}
			nextSnap := snapMD
			if e.databaseSnapshot != nil {
				if s := strings.TrimSpace(e.databaseSnapshot(spec.Target, curViewID)); s != "" {
					nextSnap = s
				}
			} else if db != nil && store != nil {
				nextSnap = database.RenderGFMSnapshot("", db, store.Query(curViewID, database.QueryOptions{}))
			}
			e.updateDatabaseBlockSpec(id, spec, nextSnap)
		}

		selectEmbeddedView := func(target, viewID string) {
			if e.ReadOnly || target == "" {
				return
			}
			nextSpec := spec
			nextSpec.Target = target
			nextSpec.ViewID = viewID
			nextSnap := ""
			if e.databaseSnapshot != nil {
				nextSnap = strings.TrimSpace(e.databaseSnapshot(target, viewID))
			} else if target == spec.Target && db != nil && store != nil {
				nextSnap = database.RenderGFMSnapshot("", db, store.Query(viewID, database.QueryOptions{}))
			}
			if target == spec.Target && st != nil {
				if viewID != "" {
					st.SetActiveView(viewID)
				}
				if e.dbSyncedView == nil {
					e.dbSyncedView = map[string]string{}
				}
				e.dbSyncedView[id+"\x00"+target] = st.ActiveViewID()
				if nextSpec.ViewID == "" {
					nextSpec.ViewID = st.ActiveViewID()
				}
			} else {
				if e.dbStates != nil {
					delete(e.dbStates, id)
				}
				if e.dbSyncedView != nil {
					delete(e.dbSyncedView, id+"\x00"+spec.Target)
				}
			}
			e.updateDatabaseBlockSpec(id, nextSpec, nextSnap)
		}

		card := ui.Column().Key("inline-db:"+id).Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(box.X), mygostyle.Top(box.Y), mygostyle.Radius(10), mygostyle.Background(t.Background), mygostyle.BorderWidth(1), mygostyle.BorderColor(t.Border), mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 2, Blur: 12, Spread: 0, Color: e.page.MathShadow}), mygostyle.Overflow(mygostyle.Clip)).Style(mygostyle.Width(box.W), mygostyle.Height(box.H), ui.LivePose(func() mygostyle.Transform {
			layout.Get()
			frame.Get()
			return mygostyle.Transform{Y: e.ownerVisualDY(owner)}
		}))

		card.Children(func() {
			// Compact card header bound to a single linked view.
			hdr := ui.Row().Key("hdr").Style(mygostyle.Height(34), mygostyle.Padding(0, 8, 0, 12), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), mygostyle.Background(t.Background.Mix(t.Text, 0.025)), mygostyle.BorderColor(t.Border), mygostyle.BorderWidth(0, 0, 1, 0))
			glassContextMenu(hdr, t, e.page, func(m *PopupMenu) {
				if !e.ReadOnly && spec.Target != "" {
					GlassMenuItem(m, iconRefreshCW, i18n.T("刷新快照")).OnClick(func() {
						refreshSnapshot()
					})
				}
				if e.openDatabase != nil && spec.Target != "" {
					GlassMenuItem(m, iconMaximize, i18n.T("全屏打开")).OnClick(func() {
						e.openDatabase(spec.Target, curViewID, false)
					})
					GlassMenuItem(m, iconExternalSplit, i18n.T("分屏打开")).OnClick(func() {
						e.openDatabase(spec.Target, curViewID, true)
					})
				}
				if !e.ReadOnly {
					m.Separator()
					GlassDangerMenuItem(m, iconTrash, i18n.T("删除")).OnClick(func() {
						e.DeleteBlock(id)
					})
				}
			})
			hdr.Children(func() {
				ui.Icon(iconDatabase).Style(mygostyle.FontSize(13.5), mygostyle.TextColor(t.Accent))
				ui.Text(displayTitle).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true), mygostyle.MinWidth(0))
				if boundView != nil {
					ui.Text("/").Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.NoWrap(true))
					ui.Icon(dbview.ViewIcon(boundView.Type)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
					ui.Text(embeddedViewDisplayName(boundView.Name, boundView.Type)).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(500), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true), mygostyle.MinWidth(0))
				}
				ui.Box().Style(mygostyle.Padding(2, 6), mygostyle.Radius(4), mygostyle.Background(t.Accent.Alpha(0.10)), mygostyle.NoShrink(true)).Children(func() {
					ui.Text(i18n.T("关联视图")).Style(mygostyle.FontSize(10.5), mygostyle.FontWeight(500), mygostyle.TextColor(t.Accent), mygostyle.SingleLine(true))
				})
				ui.Spacer()

				if !e.ReadOnly && (db != nil || e.listDatabases != nil) {
					dbHeaderMenuBtn("src", nil, i18n.T("切换视图"), "", t, e.page, func(m *PopupMenu) {
						hasCurViews := db != nil && len(db.Views) > 0
						if hasCurViews {
							for _, v := range db.Views {
								vc := v
								GlassChoiceItem(m, embeddedViewDisplayName(vc.Name, vc.Type), vc.ID == curViewID).OnClick(func() {
									selectEmbeddedView(spec.Target, vc.ID)
								})
							}
						}
						if e.listDatabases != nil {
							dbs := e.listDatabases()
							var otherDBs []database.SpaceDBInfo
							for _, cand := range dbs {
								if hasCurViews && cand.RelPath == spec.Target {
									continue
								}
								otherDBs = append(otherDBs, cand)
							}
							if len(otherDBs) > 0 {
								renderDBItems := func(targetMenu *PopupMenu) {
									for _, cand := range otherDBs {
										dbi := cand
										if len(dbi.Views) > 0 {
											targetMenu.Submenu(dbi.Title, func(vm *PopupMenu) {
												for _, v := range dbi.Views {
													vv := v
													GlassChoiceItem(vm, embeddedViewDisplayName(vv.Name, vv.Type), dbi.RelPath == spec.Target && vv.ID == curViewID).OnClick(func() {
														selectEmbeddedView(dbi.RelPath, vv.ID)
													})
												}
											})
										} else {
											label := dbi.Title
											if dbi.RelPath != "" {
												label = dbi.Title + " · " + dbi.RelPath
											}
											GlassChoiceItem(targetMenu, label, dbi.RelPath == spec.Target).OnClick(func() {
												selectEmbeddedView(dbi.RelPath, "")
											})
										}
									}
								}
								if hasCurViews {
									m.Separator()
									m.Submenu(i18n.T("其他数据库"), renderDBItems)
								} else {
									renderDBItems(m)
								}
							} else if !hasCurViews {
								m.Item(i18n.T("空间中暂无其他数据库")).Disabled(true)
							}
						}
					})
				}

				if !e.ReadOnly && spec.Target != "" {
					refBtn := dbHeaderBtn("refresh", iconRefreshCW, "", i18n.T("刷新快照"), t, e.page)
					refBtn.OnClick(func() {
						refreshSnapshot()
					})
				}
				if e.openDatabase != nil && spec.Target != "" {
					splitBtn := dbHeaderBtn("split", iconExternalSplit, "", i18n.T("在分屏中打开"), t, e.page)
					splitBtn.OnClick(func() {
						e.openDatabase(spec.Target, curViewID, true)
					})
					fullBtn := dbHeaderBtn("full", iconMaximize, "", i18n.T("全屏打开"), t, e.page)
					fullBtn.OnClick(func() {
						e.openDatabase(spec.Target, curViewID, false)
					})
				}
			})

			// Live embedded dbview body (single linked view without multi-view tab bar) or recovery empty state.
			if store != nil && st != nil {
				embOpts := dbOpts
				embOpts.Embedded = true
				embOpts.HideViewTabs = true
				if e.ReadOnly {
					embOpts.ReadOnly = true
				}
				if embOpts.Now.IsZero() {
					embOpts.Now = c.Now()
				}
				ui.Column().Key("body").Style(mygostyle.Grow(1), mygostyle.MinHeight(0), mygostyle.MinWidth(0)).Children(func() {
					dbview.View(st, embOpts)
				})
				nextViewID := st.ActiveViewID()
				syncKey := id + "\x00" + spec.Target
				if !e.ReadOnly && nextViewID != "" && e.dbSyncedView[syncKey] != nextViewID {
					e.dbSyncedView[syncKey] = nextViewID
					nextSpec := spec
					nextSpec.ViewID = nextViewID
					nextSnap := snapMD
					if e.databaseSnapshot != nil {
						if s := strings.TrimSpace(e.databaseSnapshot(spec.Target, nextViewID)); s != "" {
							nextSnap = s
						}
					} else if db != nil {
						nextSnap = database.RenderGFMSnapshot("", db, store.Query(nextViewID, database.QueryOptions{}))
					}
					e.updateDatabaseBlockSpec(id, nextSpec, nextSnap)
				}
			} else {
				ui.Column().Key("missing").Style(mygostyle.Grow(1), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Gap(8), mygostyle.Padding(16)).Children(func() {
					ui.Icon(iconDatabase).Style(mygostyle.FontSize(22), mygostyle.TextColor(t.TextMuted))
					msg := i18n.T("尚未关联数据库")
					if spec.Target != "" {
						msg = i18n.T("找不到关联数据库：") + spec.Target
					}
					if loadErr != nil {
						msg = loadErr.Error()
					}
					ui.Text(msg).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
					if !e.ReadOnly {
						ui.Row().Style(mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
							if e.listDatabases != nil {
								dbHeaderMenuBtn("pick-missing", nil, i18n.T("选择数据库…"), "", t, e.page, func(m *PopupMenu) {
									for _, cand := range e.listDatabases() {
										dbi := cand
										if len(dbi.Views) > 0 {
											m.Submenu(dbi.Title, func(vm *PopupMenu) {
												for _, v := range dbi.Views {
													vv := v
													GlassChoiceItem(vm, embeddedViewDisplayName(vv.Name, vv.Type), false).OnClick(func() {
														selectEmbeddedView(dbi.RelPath, vv.ID)
													})
												}
											})
										} else {
											GlassChoiceItem(m, dbi.Title+" · "+dbi.RelPath, false).OnClick(func() {
												selectEmbeddedView(dbi.RelPath, "")
											})
										}
									}
								})
							}
							delBtn := dbHeaderBtn("del-missing", nil, i18n.T("删除"), "", t, e.page)
							delBtn.OnClick(func() {
								e.DeleteBlock(id)
							})
						})
					}
				})
			}
		})
	}
}

func dbHeaderBtn(key string, icon *ui.SVG, label, tip string, t *ui.Theme, pg Page) ui.Element {
	return styleDBHeaderBtn(ui.ButtonBase().Role(ui.RoleButton), key, icon, label, tip, t, pg)
}

func dbHeaderMenuBtn(key string, icon *ui.SVG, label, tip string, t *ui.Theme, pg Page, build func(*PopupMenu)) ui.Element {
	parts := ui.MenuBase(ui.NewSignal(false))
	styleDBHeaderBtn(parts.Trigger, key, icon, label, tip, t, pg)
	GlassPopupPage(parts, GlassPopoverMenuButtonOptions(t, pg), func() Page { return pg }, nil, nil, build)
	return parts.Trigger
}

func styleDBHeaderBtn(btn ui.Element, key string, icon *ui.SVG, label, tip string, t *ui.Theme, pg Page) ui.Element {
	btn.Key(key).Style(mygostyle.Height(24), mygostyle.Padding(0, 7, 0, 7), mygostyle.Radius(5), mygostyle.Gap(4), mygostyle.Align(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer))
	if label != "" {
		btn.Label(label)
	} else if tip != "" {
		btn.Label(tip)
	}
	if tip != "" {
		btn.Tooltip(tip)
	}
	hover := hoverSignal(btn)
	btn.Style(mygostyle.Hover(mygostyle.Background(pg.Hover)))
	fg := func() mygostyle.Color {
		if hover.Get() {
			return t.Text
		}
		return pg.Caption
	}
	btn.Children(func() {
		if icon != nil {
			ui.Icon(icon).Style(mygostyle.FontSize(12), mygostyle.TextColor(fg))
		}
		if label != "" {
			ui.Text(label).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(500), mygostyle.TextColor(fg), mygostyle.SingleLine(true))
		}
	})
	return btn
}

func embeddedViewDisplayName(name string, vt database.ViewType) string {
	if s := strings.TrimSpace(name); s != "" {
		return s
	}
	if spec, ok := dbview.ViewSpecFor(vt); ok {
		return spec.Label()
	}
	return string(vt)
}

func (e *Editor) databasePickerControl(surface ui.Element, o Options) {
	c := ui.Current()
	if !e.dbPickerOpen || e.ReadOnly {
		return
	}
	t := o.Theme
	bounds := e.surfaceBounds(surface)
	caret, _, _ := e.BoundsForRange(e.Selection().Range)

	windowW, windowH := c.Size().Get().Width, c.Size().Get().Height
	anchor := ui.Rect{X: bounds.X + caret.X, Y: bounds.Y + caret.Y, W: caret.W, H: caret.H}
	const pickerW = float32(320)
	x, y, maxH := placeMenu(anchor, pickerW, 320, 4, windowW, windowH)

	var dbs []database.SpaceDBInfo
	if e.listDatabases != nil {
		dbs = e.listDatabases()
	}

	themedOverlay(func() {
		backdrop := ui.Box().Key("db-picker-backdrop").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill))
		backdrop.OnClick(func() {
			e.dbPickerOpen = false
			e.Focus()
			return
		})
		panel := ui.Column().Key("db-picker").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(x), mygostyle.Top(y), mygostyle.Width(pickerW), mygostyle.MaxHeight(maxH), mygostyle.Padding(8), mygostyle.Gap(6))
		e.popover(panel).Children(func() {
			in := e.textInput(&e.dbPickerQuery)
			in.
				Placeholder(i18n.T("搜索要关联的数据库或视图…")).Label(i18n.T("搜索要关联的数据库或视图")).
				Style(mygostyle.Height(30), mygostyle.Padding(4, 8), mygostyle.Radius(6), mygostyle.Background(t.Background), mygostyle.TextColor(t.Text)).AutoFocus()
			in.OnShortcut(0, ui.KeyEscape, func() {
				e.dbPickerOpen = false
				e.Focus()
				return
			})

			type pickEntry struct {
				dbi    database.SpaceDBInfo
				viewID string
			}
			type pickGroup struct {
				dbi   database.SpaceDBInfo
				views []database.SpaceDBViewInfo
			}
			q := strings.ToLower(strings.TrimSpace(e.dbPickerQuery))
			var groups []pickGroup
			var flatFirst *pickEntry
			for _, cand := range dbs {
				dbMatch := q == "" || strings.Contains(strings.ToLower(cand.Title+" "+cand.RelPath), q)
				if len(cand.Views) > 0 {
					var matched []database.SpaceDBViewInfo
					for _, v := range cand.Views {
						vn := embeddedViewDisplayName(v.Name, v.Type)
						if dbMatch || strings.Contains(strings.ToLower(vn), q) {
							matched = append(matched, v)
						}
					}
					if len(matched) > 0 {
						groups = append(groups, pickGroup{dbi: cand, views: matched})
						if flatFirst == nil {
							flatFirst = &pickEntry{dbi: cand, viewID: matched[0].ID}
						}
					}
				} else if dbMatch {
					groups = append(groups, pickGroup{dbi: cand})
					if flatFirst == nil {
						flatFirst = &pickEntry{dbi: cand}
					}
				}
			}

			insertTarget := func(relPath, viewID string) {
				e.dbPickerOpen = false
				e.dbPickerQuery = ""
				snap := ""
				if e.databaseSnapshot != nil {
					snap = e.databaseSnapshot(relPath, viewID)
				}
				e.InsertDatabaseEmbed(relPath, viewID, snap, dbDefaultInlineH)
				e.Focus()
			}

			in.OnSubmit(func() {
				if flatFirst != nil {
					insertTarget(flatFirst.dbi.RelPath, flatFirst.viewID)
					e.invalidate()
				}
			})

			ui.ScrollView().Key("db-pick-scroll").Style(mygostyle.MaxHeight(216), mygostyle.MinWidth(0)).Children(func() {
				ui.Column().Style(mygostyle.Gap(2)).Children(func() {
					if len(groups) == 0 {
						ui.Text(i18n.T("没有匹配的视图")).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(6, 4))
						return
					}
					for _, grp := range groups {
						dbi := grp.dbi
						if len(grp.views) > 0 {
							ui.Row().Key("pick-hdr:"+dbi.RelPath).Style(mygostyle.Height(24), mygostyle.Padding(2, 8, 0, 8), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
								ui.Icon(iconDatabase).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.Accent))
								ui.Text(dbi.Title).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(600), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.Grow(1), mygostyle.MinWidth(0))
							})
							for _, v := range grp.views {
								vv := v
								vName := embeddedViewDisplayName(vv.Name, vv.Type)
								row := ui.Row().Key("pick:"+dbi.RelPath+"/"+vv.ID).Style(mygostyle.Height(28), mygostyle.Padding(0, 8, 0, 22), mygostyle.Radius(6), mygostyle.Gap(7), mygostyle.Align(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).
									Role(ui.RoleOption).Label(dbi.Title + " / " + vName)
								row.Style(mygostyle.Hover(mygostyle.Background(e.page.Hover)))
								row.Children(func() {
									ui.Icon(dbview.ViewIcon(vv.Type)).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted))
									ui.Text(vName).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true), mygostyle.Grow(1), mygostyle.MinWidth(0))
								})
								row.OnClick(func() {
									insertTarget(dbi.RelPath, vv.ID)
									return
								})
							}
							continue
						}

						row := ui.Row().Key("pick:"+dbi.RelPath).Style(mygostyle.Height(30), mygostyle.Padding(0, 8), mygostyle.Radius(6), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).
							Role(ui.RoleOption).Label(dbi.Title)
						row.Style(mygostyle.Hover(mygostyle.Background(e.page.Hover)))
						row.Children(func() {
							ui.Icon(iconDatabase).Style(mygostyle.FontSize(13.5), mygostyle.TextColor(t.Accent))
							ui.Text(dbi.Title).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true), mygostyle.Grow(1), mygostyle.MinWidth(0))
							ui.Text(dbi.RelPath).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
						})
						row.OnClick(func() {
							insertTarget(dbi.RelPath, "")
							return
						})
					}
				})
			})

			if e.createDatabase != nil {
				menuSeparator()
				newRow := e.menuRow("db-pick-new", iconPlus, t.Accent, i18n.T("新建并嵌入数据库"), "", false)
				newRow.OnClick(func() {
					e.dbPickerOpen = false
					e.dbPickerQuery = ""
					if targetRel, viewID, snapMD, err := e.createDatabase(i18n.T("未命名数据库")); err == nil && targetRel != "" {
						e.InsertDatabaseEmbed(targetRel, viewID, snapMD, dbDefaultInlineH)
					}
					e.Focus()
				})
			}
		})
	})
}

func parseGFMTableCells(snapMD string) [][]string {
	norm := strings.ReplaceAll(strings.ReplaceAll(snapMD, "\r\n", "\n"), "\r", "\n")
	var rows [][]string
	for _, line := range strings.Split(norm, "\n") {
		tr := strings.TrimSpace(line)
		if !strings.HasPrefix(tr, "|") {
			continue
		}
		trimmed := strings.TrimSuffix(strings.TrimPrefix(tr, "|"), "|")
		parts := splitEscapedPipeCells(trimmed)
		if len(parts) == 0 || isSeparatorPipeRow(parts) {
			continue
		}
		for i := range parts {
			parts[i] = stripSimpleMarkdownLinkText(strings.ReplaceAll(strings.TrimSpace(parts[i]), "<br>", " "))
		}
		rows = append(rows, parts)
	}
	return rows
}

func splitEscapedPipeCells(s string) []string {
	var out []string
	var cur strings.Builder
	escaped := false
	for _, r := range s {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		if r == '|' {
			out = append(out, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteRune(r)
	}
	out = append(out, cur.String())
	return out
}

func isSeparatorPipeRow(cells []string) bool {
	if len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		t := strings.TrimSpace(c)
		if t == "" || strings.Trim(t, "-:") != "" || !strings.Contains(t, "-") {
			return false
		}
	}
	return true
}

func stripSimpleMarkdownLinkText(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "[") {
		if mid := strings.Index(s, "]("); mid > 0 && strings.HasSuffix(s, ")") {
			return s[1:mid]
		}
	}
	return s
}

func exportDatabaseHTML(spec DatabaseEmbedSpec, snapMD string) string {
	title := databaseEmbedDisplayTitle(spec.Target, "")
	var out strings.Builder
	out.WriteString(`<figure class="arcmd-database"><figcaption><strong>`)
	out.WriteString(html.EscapeString(title))
	out.WriteString(`</strong></figcaption>`)

	norm := strings.ReplaceAll(strings.ReplaceAll(snapMD, "\r\n", "\n"), "\r", "\n")
	var rawRows [][]string
	for _, line := range strings.Split(norm, "\n") {
		tr := strings.TrimSpace(line)
		if !strings.HasPrefix(tr, "|") {
			continue
		}
		trimmed := strings.TrimSuffix(strings.TrimPrefix(tr, "|"), "|")
		parts := splitEscapedPipeCells(trimmed)
		if len(parts) == 0 || isSeparatorPipeRow(parts) {
			continue
		}
		rawRows = append(rawRows, parts)
	}
	if len(rawRows) == 0 {
		out.WriteString(`<p><em>`)
		out.WriteString(html.EscapeString(i18n.T("暂无记录")))
		out.WriteString(`</em></p></figure>`)
		return out.String()
	}
	out.WriteString("<table><thead><tr>")
	for _, cell := range rawRows[0] {
		out.WriteString("<th>")
		out.WriteString(renderPipeCellHTML(cell))
		out.WriteString("</th>")
	}
	out.WriteString("</tr></thead>")
	if len(rawRows) > 1 {
		out.WriteString("<tbody>")
		for _, row := range rawRows[1:] {
			out.WriteString("<tr>")
			for i := 0; i < len(rawRows[0]); i++ {
				cell := ""
				if i < len(row) {
					cell = row[i]
				}
				out.WriteString("<td>")
				out.WriteString(renderPipeCellHTML(cell))
				out.WriteString("</td>")
			}
			out.WriteString("</tr>")
		}
		out.WriteString("</tbody>")
	}
	out.WriteString("</table></figure>")
	return out.String()
}

func renderPipeCellHTML(raw string) string {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "<br>", " "))
	if strings.HasPrefix(s, "[") {
		if mid := strings.Index(s, "]("); mid > 0 && strings.HasSuffix(s, ")") {
			label := s[1:mid]
			href := strings.TrimSpace(s[mid+2 : len(s)-1])
			if safeHTMLURL(href) {
				return `<a href="` + html.EscapeString(href) + `">` + html.EscapeString(label) + `</a>`
			}
			return html.EscapeString(label)
		}
	}
	return html.EscapeString(s)
}

// ExportDatabaseEmbedToVectorPage writes the embedded database Linked View
// card and table grid cleanly into a vector PDF export page.
func ExportDatabaseEmbedToVectorPage(
	vp *pdf.VectorPage,
	title string,
	rows [][]string,
	pg Page,
	t *ui.Theme,
	dstX, dstY, dstW, dstH, sc float64,
) {
	if vp == nil || dstW <= 0 || dstH <= 0 {
		return
	}
	vp.FillRect(dstX, dstY, dstW, dstH, 8*sc, pdfRGBA(t.Background))
	vp.StrokeRect(dstX, dstY, dstW, dstH, 8*sc, max(0.75, 1*sc), pdfRGBA(pg.TableLine), false)

	hdrH := 34.0 * sc
	hdrFill := pg.TableHeader
	if hdrFill.A == 0 {
		hdrFill = t.Background.Mix(t.Text, 0.04)
	}
	vp.PushClip(dstX, dstY, dstW, dstH, 8*sc)
	defer vp.PopClip()

	vp.FillRect(dstX, dstY, dstW, min(hdrH, dstH), 0, pdfRGBA(hdrFill))
	vp.Line(dstX, dstY+hdrH, dstX+dstW, dstY+hdrH, max(0.75, 1*sc), pdfRGBA(pg.TableLine), false)

	displayTitle := strings.TrimSpace(title)
	if displayTitle == "" {
		displayTitle = i18n.T("关联视图")
	}
	vp.DrawText(displayTitle, dstX+12*sc, dstY+21*sc, 0, 12.5*sc, pdf.TextStyle{Family: pdf.FontSans, Bold: true}, pdfRGBA(t.Text))

	if len(rows) == 0 || len(rows[0]) == 0 {
		vp.DrawText(i18n.T("暂无记录"), dstX+12*sc, dstY+hdrH+20*sc, 0, 11.5*sc, pdf.TextStyle{Family: pdf.FontSans}, pdfRGBA(t.TextMuted))
		return
	}

	cols := len(rows[0])
	colW := dstW / float64(cols)
	rowH := 28.0 * sc
	for ri, tr := range rows {
		ry := dstY + hdrH + float64(ri)*rowH
		if ry >= dstY+dstH {
			break
		}
		if ri > 0 {
			vp.Line(dstX, ry, dstX+dstW, ry, max(0.5, 0.75*sc), pdfRGBA(pg.TableLine), false)
		}
		for ci := 0; ci < cols; ci++ {
			cx := dstX + float64(ci)*colW
			if ci > 0 {
				vp.Line(cx, ry, cx, min(dstY+dstH, ry+rowH), max(0.5, 0.75*sc), pdfRGBA(pg.TableLine), false)
			}
			val := ""
			if ci < len(tr) {
				val = tr[ci]
			}
			style := pdf.TextStyle{Family: pdf.FontSans}
			col := pdfRGBA(t.Text)
			if ri == 0 {
				style.Bold = true
				col = pdfRGBA(t.TextMuted)
			}
			vp.PushClip(cx+4*sc, ry+2*sc, max(4, colW-8*sc), rowH-4*sc, 0)
			vp.DrawText(val, cx+8*sc, ry+18*sc, 0, 11*sc, style, col)
			vp.PopClip()
		}
	}
}
