package dbview

import (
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

type tableRowKind uint8

const (
	itemGroupHeader tableRowKind = iota
	itemRecord
	itemEmptyState
	itemAddRow
)

type tableItem struct {
	key        string
	kind       tableRowKind
	group      *database.RecordGroup
	record     *database.Record
	groupProp  string
	groupValue database.Value
}

type tableCol struct {
	prop  database.Property
	vp    database.ViewProperty
	width float32
	wrap  bool
}

type colDrag struct{ propID string }
type rowDrag struct{ recordID string }

const (
	tableGutterW = float32(46)
	tableHeaderH = float32(42)
	tableFooterH = float32(36)
	tableAddColW = float32(40)
)

func tableView(
	st *State,
	view database.ViewConfig,
	db *database.Database,
	res *database.QueryResult,
	opts Options,
	pal Palette,
) {
	ui.DynamicOn(st.selectionRevision.Get, func(uint64) {

		c := ui.Current()
		items := buildTableItems(view, res)
		cols := visibleTableColumns(db, &view)
		if len(cols) == 0 {
			return
		}
		be := beTablePalette(pal)
		rowH := tableRowMinH(view)

		freezeFirst := view.Table == nil || view.Table.FreezeFirst
		frozenCol := cols[0]
		var rightCols []tableCol
		if freezeFirst {
			rightCols = cols[1:]
		} else {
			rightCols = cols
		}

		// Build flat list of record indices inside items for keyboard navigation.
		var recordItemIndices []int
		recIdxByID := make(map[string]int, len(items))
		for i, it := range items {
			if it.kind == itemRecord {
				if it.record != nil {
					recIdxByID[it.record.ID] = len(recordItemIndices)
				}
				recordItemIndices = append(recordItemIndices, i)
			}
		}

		setFocusAt := func(row, col int) {
			recID := ""
			if row >= 0 && row < len(recordItemIndices) && items[recordItemIndices[row]].record != nil {
				recID = items[recordItemIndices[row]].record.ID
			}
			st.SetTableFocusRecord(row, col, recID)
		}

		var pendingScrollItemIdx = -1
		if st.PendingFocusRecordID != "" {
			if rIdx, ok := recIdxByID[st.PendingFocusRecordID]; ok {
				titleCol := 0
				for ci, col := range cols {
					if col.prop.Type == database.PropTitle {
						titleCol = ci
						break
					}
				}
				st.FocusRow = rIdx
				st.FocusCol = titleCol
				st.FocusRecordID = st.PendingFocusRecordID
				st.focusRowTracked = rIdx
				pendingScrollItemIdx = recordItemIndices[rIdx]
			}
			st.PendingFocusRecordID = ""
		} else if st.FocusRecordID != "" && st.FocusRow == st.focusRowTracked {
			// Follow the focused record across grouping, ungrouping, sorting, or
			// reordering when row indices shift.
			if rIdx, ok := recIdxByID[st.FocusRecordID]; ok {
				if rIdx != st.FocusRow {
					st.FocusRow = rIdx
					st.focusRowTracked = rIdx
					pendingScrollItemIdx = recordItemIndices[rIdx]
				}
			} else {
				st.FocusRecordID = ""
			}
		}
		// A row about to be edited has to be on screen: its input is built, and
		// takes the keys, only there. The table may be built again before that.
		revealEdited := false
		if st.EditFocusPending && st.Editing.Peek() {
			if rIdx, ok := recIdxByID[st.EditRecordID.Peek()]; ok {
				pendingScrollItemIdx = recordItemIndices[rIdx]
				first, last := 0, 0
				if st.RowScroll != nil {
					first, last = st.RowScroll.Visible()
				}
				revealEdited = pendingScrollItemIdx <= first || pendingScrollItemIdx >= last-1
			}
		}
		if len(recordItemIndices) == 0 {
			st.FocusRow, st.FocusCol = -1, -1
			st.FocusRecordID = ""
			st.focusRowTracked = -1
		} else {
			if st.FocusRow >= len(recordItemIndices) {
				st.FocusRow = len(recordItemIndices) - 1
			}
			if st.FocusCol >= len(cols) {
				st.FocusCol = len(cols) - 1
			}
			if st.FocusRow >= 0 {
				if rec := items[recordItemIndices[st.FocusRow]].record; rec != nil {
					st.FocusRecordID = rec.ID
				}
				st.focusRowTracked = st.FocusRow
			}
		}

		// Handle keyboard navigation when table has focus and no editor/popover is open.
		st.tableCellHandles = make(map[tableCellKey]ui.Element)
		tableArea := ui.Column().Key("table-area").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).
			Focusable().Role(ui.RoleGrid).Label(db.Title).Ref(&st.TableHandle)
		imeClient := &tableIMEClient{
			st:                st,
			c:                 c,
			tableArea:         tableArea,
			items:             items,
			recordItemIndices: recordItemIndices,
			cols:              cols,
			opts:              opts,
		}
		tableArea.TextInputClient(imeClient)
		tableArea.OnFocus(func(focused bool) {
			if !focused {
				st.commitTableIMEOnBlur(opts)
			}
		})
		if st.tableFocusPending && !st.Editing.Peek() && !st.EditPopoverOpen.Peek() {
			st.tableFocusPending = false
			tableArea.Focus(ui.FocusOptions{PreventScroll: true})
		}
		tableArea.OnClick(func() {
			tableArea.Focus(ui.FocusOptions{PreventScroll: true})
		})
		ui.Watch(st.EditPopoverOpen.Get, func(open, prev bool) {
			if prev && !open && !st.Editing.Peek() && !c.FocusTakesText() && !c.FocusInOverlay() &&
				!st.FilterOpen.Peek() && !st.SortOpen.Peek() && !st.GroupOpen.Peek() && !st.PropsOpen.Peek() &&
				!st.LayoutOpen.Peek() && !st.NewViewOpen.Peek() && !st.AddPropOpen.Peek() && !st.ColorRulesOpen.Peek() &&
				!st.TemplatesOpen.Peek() && !st.EditPropOpen.Peek() && !tableArea.FocusWithin() {
				st.ReturnFocusToTable()
			}
		})

		var scrollerW func() float32
		scrollColIntoView := func(colIdx int) {
			if st.TableScrollX == nil || colIdx < 0 || colIdx >= len(cols) {
				return
			}
			if freezeFirst && colIdx == 0 {
				return
			}
			start := 0
			if freezeFirst {
				start = 1
			}
			var colLeft float32
			for i := start; i < colIdx; i++ {
				colLeft += liveColWidth(st, cols[i])
			}
			colRight := colLeft + liveColWidth(st, cols[colIdx])
			vw := float32(0)
			if scrollerW != nil {
				vw = scrollerW()
			}
			fw := float32(tableGutterW)
			if freezeFirst {
				fw += liveColWidth(st, frozenCol)
			}
			visibleW := max(0, vw-fw)
			if visibleW <= 0 {
				return
			}
			curX := st.TableScrollX.X()
			if colLeft < curX {
				st.TableScrollX.ScrollTo(colLeft, 0)
			} else if colRight > curX+visibleW {
				st.TableScrollX.ScrollTo(colRight-visibleW, 0)
			}
		}

		tableArea.OnKey(func(ev ui.KeyEvent) bool {
			canNav := tableArea.FocusWithin() && (!c.FocusTakesText() || tableArea.Focused()) &&
				!st.isTableIMEComposing() &&
				!st.Editing.Peek() && !st.EditPopoverOpen.Peek() && !st.FilterOpen.Peek() && !st.SortOpen.Peek() &&
				!st.GroupOpen.Peek() && !st.PropsOpen.Peek() && !st.NewViewOpen.Peek() && !st.AddPropOpen.Peek() &&
				!st.ColorRulesOpen.Peek() && !st.TemplatesOpen.Peek() && !st.EditPropOpen.Peek() &&
				!st.TableColMenuOpen && !st.TableRowMenuOpen

			if !canNav || len(recordItemIndices) == 0 || st.RowScroll == nil {
				return false
			}
			if st.FocusRow < 0 || st.FocusRow >= len(recordItemIndices) {
				if tableArea.Focused() {
					st.FocusRow = 0
					if st.FocusCol < 0 {
						st.FocusCol = 0
					}
				}
			}
			switch {
			case ev.Mods == 0 && ev.Key == ui.KeyDown:
				nextRow := st.FocusRow
				nextCol := st.FocusCol
				if nextRow < 0 {
					nextRow = 0
				} else if nextRow+1 < len(recordItemIndices) {
					nextRow++
				}
				if nextCol < 0 {
					nextCol = 0
				}
				setFocusAt(nextRow, nextCol)
				st.RowScroll.ScrollTo(recordItemIndices[st.FocusRow], 0)
			case ev.Mods == 0 && ev.Key == ui.KeyUp:
				nextRow := st.FocusRow
				nextCol := st.FocusCol
				if nextRow < 0 {
					nextRow = 0
				} else if nextRow > 0 {
					nextRow--
				}
				if nextCol < 0 {
					nextCol = 0
				}
				setFocusAt(nextRow, nextCol)
				st.RowScroll.ScrollTo(recordItemIndices[st.FocusRow], 0)
			case ev.Mods == 0 && ev.Key == ui.KeyRight:
				nextRow := st.FocusRow
				if nextRow < 0 {
					nextRow = 0
				}
				nextCol := st.FocusCol
				if nextCol < 0 {
					nextCol = 0
				} else if nextCol+1 < len(cols) {
					nextCol++
				}
				setFocusAt(nextRow, nextCol)
				scrollColIntoView(st.FocusCol)
			case ev.Mods == 0 && ev.Key == ui.KeyLeft:
				nextRow := st.FocusRow
				if nextRow < 0 {
					nextRow = 0
				}
				nextCol := st.FocusCol
				if nextCol > 0 {
					nextCol--
				} else if nextCol < 0 {
					nextCol = 0
				}
				setFocusAt(nextRow, nextCol)
				scrollColIntoView(st.FocusCol)
			case ev.Mods == 0 && ev.Key == ui.KeyHome:
				nextRow := max(st.FocusRow, 0)
				setFocusAt(nextRow, 0)
				if st.TableScrollX != nil {
					st.TableScrollX.ScrollTo(0, 0)
				}
			case ev.Mods == 0 && ev.Key == ui.KeyEnd:
				nextRow := max(st.FocusRow, 0)
				setFocusAt(nextRow, len(cols)-1)
				scrollColIntoView(st.FocusCol)
			case ev.Mods == ui.Shift && ev.Key == ui.KeyTab:
				nextRow, nextCol := st.FocusRow, st.FocusCol
				moveTableFocus(&nextRow, &nextCol, len(recordItemIndices), len(cols), -1)
				setFocusAt(nextRow, nextCol)
				if st.FocusRow >= 0 && st.FocusRow < len(recordItemIndices) {
					st.RowScroll.ScrollTo(recordItemIndices[st.FocusRow], 0)
					scrollColIntoView(st.FocusCol)
				}
			case ev.Mods == 0 && ev.Key == ui.KeyTab:
				nextRow, nextCol := st.FocusRow, st.FocusCol
				moveTableFocus(&nextRow, &nextCol, len(recordItemIndices), len(cols), 1)
				setFocusAt(nextRow, nextCol)
				if st.FocusRow >= 0 && st.FocusRow < len(recordItemIndices) {
					st.RowScroll.ScrollTo(recordItemIndices[st.FocusRow], 0)
					scrollColIntoView(st.FocusCol)
				}
			case ev.Mods == 0 && ev.Key == ui.KeyEnter, ev.Mods == 0 && ev.Key == ui.KeyF2:
				if st.FocusRow >= 0 && st.FocusRow < len(recordItemIndices) && st.FocusCol >= 0 && st.FocusCol < len(cols) {
					rec := items[recordItemIndices[st.FocusRow]].record
					prop := cols[st.FocusCol].prop
					activateCellEdit(st, rec, prop, opts)
				}
			case ev.Mods == 0 && ev.Key == ui.KeySpace:
				if st.FocusRow >= 0 && st.FocusRow < len(recordItemIndices) && st.FocusCol >= 0 && st.FocusCol < len(cols) {
					rec := items[recordItemIndices[st.FocusRow]].record
					prop := cols[st.FocusCol].prop
					if prop.Type == database.PropCheckbox || isPopoverProp(prop.Type) {
						activateCellEdit(st, rec, prop, opts)
						return true
					}
					if !opts.ReadOnly && isInlineTextProp(prop.Type) {
						// Do not let bare Space wipe an inline text cell via WM_CHAR/insertText
						// while idle in cell-selection mode; active IME compositions handle Space
						// before OnKey runs on every platform.
						return true
					}
				}
				return false
			default:
				return false
			}
			return true
		})

		rowTotal := 0
		if res != nil {
			rowTotal = len(res.Rows)
		}
		selectedCount := countSelectedInResult(st, res)

		tableArea.Children(func() {
			wrap := ui.Column().Key("table-wrap").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0))
			if opts.Embedded {
				wrap.Style(s.Padding(4, 0, 8, 0)).Style(s.Gap(6))
			} else {
				wrap.Style(s.Padding(8, 22, 16, 22)).Style(s.Gap(6))
			}

			wrap.Children(func() {
				// Quiet meta strip with the record and selection counts.
				ui.Row().Key("table-meta").Style(s.Height(18), s.Padding(0, 2), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Textf(i18n.T("%d 条记录"), rowTotal).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(be.metaInk), s.NoWrap(true))
					if selectedCount > 0 {
						ui.Textf(i18n.T("已选 %d 项"), selectedCount).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(be.primary), s.NoWrap(true))
					}
				})

				// Refined Arc/Linear rounded card container with subtle hairline border & ambient shadow.
				card := ui.Column().Key("table-card").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Radius(12), s.Background(be.cardBg), s.BorderWidth(1), s.BorderColor(be.border), s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: pal.ShadowEdge}), s.Overflow(s.Clip))

				card.Children(func() {
					scroller := ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Align(s.Stretch), s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Key("table-x")
					uiscroll.Attach(scroller, uiscroll.Options{Horizontal: true, Track: st.TableScrollX})
					scrollerW = func() float32 { return st.rememberWidth("table:"+view.ID, scroller.Size().Get().Width) }

					frozenWFn := func() float32 {
						if freezeFirst {
							return tableGutterW + liveColWidth(st, frozenCol)
						}
						return tableGutterW
					}
					contentWFn := func() float32 {
						vw := scrollerW()
						tw := frozenWFn() + tableAddColW
						for _, col := range rightCols {
							tw += liveColWidth(st, col)
						}
						return max(vw, tw)
					}

					scroller.Children(func() {
						ui.Column().Key("table-inner").Style(s.Width(contentWFn), s.Grow(1), s.MinHeight(0)).Children(func() {
							// 1. Sticky Header Row.
							renderTableHeaderRow(st, &view, db, frozenCol, rightCols, freezeFirst, frozenWFn, contentWFn, st.TableScrollX.X, selectedCount, rowTotal, res, be, opts, pal)

							// 2. Virtualized Rows Body.
							st.RowScroll = ui.List(items, func(it tableItem) string { return it.key }, func(it tableItem, row ui.ListRow) {
								switch it.kind {
								case itemGroupHeader:
									renderTableGroupHeaderRow(st, &view, it.group, contentWFn, st.TableScrollX.X, be, opts, pal)
								case itemEmptyState:
									renderEmptyTableRow(contentWFn, st.TableScrollX.X, be, pal)
								case itemAddRow:
									renderAddRow(st, &view, db, it.groupProp, it.groupValue, contentWFn, st.TableScrollX.X, be, opts)
								case itemRecord:
									rIdx := recIdxByID[it.record.ID]
									renderRecordRow(st, &view, db, it, cols, frozenCol, rightCols, freezeFirst, frozenWFn, contentWFn, st.TableScrollX.X, rowH, rIdx, res, be, opts, pal, func(tabDir int) {
										nextRow, nextCol := st.FocusRow, st.FocusCol
										moveTableFocus(&nextRow, &nextCol, len(recordItemIndices), len(cols), tabDir)
										setFocusAt(nextRow, nextCol)
										if st.FocusRow >= 0 && st.FocusRow < len(recordItemIndices) {
											st.RowScroll.ScrollTo(recordItemIndices[st.FocusRow], 0)
											scrollColIntoView(st.FocusCol)
											nextRec := items[recordItemIndices[st.FocusRow]].record
											nextProp := cols[st.FocusCol].prop
											if isInlineTextProp(nextProp.Type) {
												activateCellEdit(st, nextRec, nextProp, opts)
											}
										}
									})
								}
							}).Style(s.Grow(1), s.MinHeight(0)).MoveAnimation(dbSpringList)
							align := s.Alignment(0)
							if revealEdited {
								// The place kept from before would win over ScrollTo. Rows not
								// measured yet are taken for lower than they are, so that a row
								// just below the view would pass for one in it: End measures.
								st.RowScrollPosition = ui.NewScrollState()
								align = s.End
							}
							st.RowScroll.Key("table-rows").TrackScroll(st.RowScrollPosition)
							if pendingScrollItemIdx >= 0 {
								st.RowScroll.ScrollTo(pendingScrollItemIdx, align)
							}

							// 3. Sticky Aggregation Footer Row.
							renderTableFooterRow(st, &view, db, frozenCol, rightCols, freezeFirst, frozenWFn, contentWFn, st.TableScrollX.X, res, be, opts, pal)
						})
					})
				})
			})
		})
	})
}

func countSelectedInResult(st *State, res *database.QueryResult) int {
	if st == nil || res == nil || len(st.SelectedIDs) == 0 {
		return 0
	}
	count := 0
	for _, r := range res.Rows {
		if r != nil && st.SelectedIDs[r.ID] {
			count++
		}
	}
	return count
}

func liveColWidth(st *State, col tableCol) float32 {
	if st != nil && st.colResizeProp.Get() == col.prop.ID && st.colResizeW.Get() > 0 {
		return st.colResizeW.Get()
	}
	return col.width
}

func frozenEdgeStyle(be beTableColors, pal Palette) s.Attr {
	return s.Of(s.BorderWidth(0, 1, 0, 0), s.BorderColor(be.border), s.Shadow(s.BoxShadow{X: 2, Y: 0, Blur: 8, Spread: 0, Color: pal.ShadowEdge}))
}

func renderTableHeaderRow(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	frozenCol tableCol,
	rightCols []tableCol,
	freezeFirst bool,
	frozenW, contentW, scrollX func() float32,
	selectedCount, rowTotal int,
	res *database.QueryResult,
	be beTableColors,
	opts Options,
	pal Palette,
) {
	head := ui.Box().Key("table-head").Style(s.Width(contentW), s.Height(tableHeaderH), s.NoShrink(true), s.Background(be.headerBg), s.BorderColor(be.border), s.Overflow(s.Clip), s.BorderWidth(0, 0, 1, 0))
	head.Children(func() {
		// Right scrollable column headers.
		ui.Row().Style(s.PaddingStart(frozenW), s.Height(tableHeaderH), s.Align(s.Stretch)).Children(func() {
			for _, col := range rightCols {
				renderColumnHeaderCell(st, view, db, col, be, opts, pal)
			}
			// Add property "+" header button.
			addCol := ui.Box().Key("add-col-hdr").Style(s.Width(tableAddColW), s.Height(tableHeaderH), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label(i18n.T("新建属性")).Tooltip(i18n.T("新建属性"))
			addCol.Style(s.Hover(s.Background(be.rowHover)))
			addCol.Children(func() {
				ui.Icon(iconPlus).Style(s.FontSize(14), s.TextColor(pal.TextMuted))
			})
			addCol.OnClick(func() {
				if !opts.ReadOnly {
					st.CloseToolbarPopovers()
					st.AddPropOpen.Set(true)
					st.NewPropName = ""
				}
			})
			ui.Show(func() bool { return st.AddPropOpen.Get() && !opts.ReadOnly }, func() {
				addPropertyPopover(addCol, st, db, opts, pal)
			})
		})

		// Frozen left gutter + first column header.
		frozen := ui.Row().Key("frozen-head").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Width(frozenW), s.Background(be.headerBg), s.Align(s.Stretch), s.X(scrollX))
		frozen.Style(s.When(func() bool { return scrollX() > 0.5 }, frozenEdgeStyle(be, pal)))
		frozen.Children(func() {
			renderSelectAllGutter(st, res, selectedCount, rowTotal, be)
			if freezeFirst {
				renderColumnHeaderCell(st, view, db, frozenCol, be, opts, pal)
			}
		})
	})
}

func renderSelectAllGutter(
	st *State,
	res *database.QueryResult,
	selectedCount, rowTotal int,
	be beTableColors,
) {
	allSelected := rowTotal > 0 && selectedCount == rowTotal
	indeterminate := !allSelected && selectedCount > 0

	gut := ui.Row().Key("gutter-all").Style(s.Width(tableGutterW), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center))
	gutterHover := hoverState(gut)
	gutVis := fadeOn(func() bool { return gutterHover.Get() || allSelected || indeterminate }, .5, 1)
	gut.Style(ui.LiveOpacity(gutVis)).Children(func() {
		cb := renderBeuiCheckbox("sel-all", &allSelected, indeterminate, 18, 5.5, rowTotal == 0, i18n.T("全选"), be)
		cb.OnChange(func() {
			if res != nil {
				if allSelected {
					for _, r := range res.Rows {
						if r != nil {
							st.selectRecord(r.ID, true)
						}
					}
				} else {
					st.ClearSelection()
				}
			}
		})
	})
}

func renderColumnHeaderCell(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	col tableCol,
	be beTableColors,
	opts Options,
	pal Palette,
) {
	prop := col.prop
	sortDesc, isSorted := sortDirectionFor(view, prop.ID)
	colOpen := ui.NewSignal(st.TableColMenuOpen && st.TableColMenuPropID == prop.ID)
	colW := func() float32 { return liveColWidth(st, col) }

	cell := ui.Box().Key("hdr:"+prop.ID).Style(s.Width(colW), s.NoShrink(true), s.Height(tableHeaderH), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}))
	colHovered := hoverState(cell)
	hovered := func() bool { return colHovered.Get() || colOpen.Get() }
	colDragging := st.Motion.isDragging(dragKindCol, prop.ID)
	if colDragging {
		cell.Style(ui.LiveOpacity(0.35))
	} else {
		cell.Style(s.When(hovered, s.Background(be.rowHover)))
	}

	if prop.Type != database.PropTitle && !opts.ReadOnly {
		cell.OnDrop(func(d colDrag, _ ui.Point) {
			if d.propID != prop.ID {
				reorderViewColumn(st, view, db, d.propID, prop.ID, opts)
			}
		})
		dropOver := ui.NewSignal(false)
		cell.OnDragOver(func(d colDrag, over bool) { dropOver.Set(over && d.propID != prop.ID); cell.Repaint() })
		cell.DrawOver(func(p *ui.Painter, r ui.Rect) {
			if !dropOver.Peek() {
				return
			}
			paintDropRail(p, r, be.primary, true)
		})
	}

	buildColMenu := func(m *columnMenu) {
		if !opts.ReadOnly {
			m.item(iconPlus, i18n.T("在左侧插入列")).OnClick(func() {
				insertColumnRelative(st, view, db, prop.ID, -1, opts)
			})
			m.item(iconPlus, i18n.T("在右侧插入列")).OnClick(func() {
				insertColumnRelative(st, view, db, prop.ID, 1, opts)
			})
			m.separator()
			m.item(iconViewForm, i18n.T("重命名属性…")).OnClick(func() {
				st.RenamingPropID.Set(prop.ID)
				st.RenamingPropText = prop.Name
				st.RenamingPropPending = true
			})
			if prop.Type == database.PropRelation || prop.Type == database.PropRollup || prop.Type == database.PropFormula || prop.Type == database.PropNumber {
				m.item(iconSliders, i18n.T("编辑属性配置…")).OnClick(func() {
					st.OpenPropertyConfig(prop)
				})
			}
			if prop.Type != database.PropTitle {
				m.submenu(iconSettings, i18n.T("修改属性类型"), func(sub *columnMenu) {
					for _, pt := range creatablePropertyTypes() {
						cand := pt
						sub.item(PropertyIcon(cand), propertyTypeLabel(cand), prop.Type == cand).OnClick(func() {
							updated := prop.Clone()
							updated.Type = cand
							if cand == database.PropDate && updated.Date == nil {
								updated.Date = &database.DateConfig{EndKey: updated.Key + "_end"}
							}
							affected, err := st.Store.UpdateProperty(updated)
							if err == nil && opts.OnChanged != nil {
								opts.OnChanged(affected)
							}
						})
					}
				})
			}
			m.separator()
		}
		m.item(iconArrowUp, i18n.T("升序排序"), isSorted && !sortDesc).OnClick(func() {
			vc := view.Clone()
			vc.Sorts = []database.SortRule{{PropertyID: prop.ID, Desc: false}}
			saveViewAndNotify(st, vc, opts)
			if st.FocusRow >= 0 {
				st.ReturnFocusToTable()
			}
		})
		m.item(iconArrowDown, i18n.T("降序排序"), isSorted && sortDesc).OnClick(func() {
			vc := view.Clone()
			vc.Sorts = []database.SortRule{{PropertyID: prop.ID, Desc: true}}
			saveViewAndNotify(st, vc, opts)
			if st.FocusRow >= 0 {
				st.ReturnFocusToTable()
			}
		})
		if isSorted {
			m.item(iconX, i18n.T("清除排序")).OnClick(func() {
				vc := view.Clone()
				vc.Sorts = nil
				saveViewAndNotify(st, vc, opts)
				if st.FocusRow >= 0 {
					st.ReturnFocusToTable()
				}
			})
		}
		isGroupedByThis := view.Group != nil && view.Group.PropertyID == prop.ID
		hasAnyGroup := view.Group != nil && view.Group.PropertyID != ""
		m.item(iconGroup, i18n.T("按此列分组"), isGroupedByThis).OnClick(func() {
			vc := view.Clone()
			vc.Group = &database.GroupConfig{PropertyID: prop.ID}
			if prop.Type == database.PropStatus {
				vc.Group.StatusBy = "option"
			} else if prop.Type == database.PropDate || prop.Type == database.PropCreatedTime || prop.Type == database.PropEditedTime {
				vc.Group.DateBy = "month"
			}
			saveViewAndNotify(st, vc, opts)
			if st.FocusRow >= 0 {
				st.ReturnFocusToTable()
			}
		})
		if hasAnyGroup {
			m.item(iconX, i18n.T("取消分组")).OnClick(func() {
				vc := view.Clone()
				vc.Group = nil
				saveViewAndNotify(st, vc, opts)
				if st.FocusRow >= 0 {
					st.ReturnFocusToTable()
				}
			})
		}
		if prop.Type != database.PropTitle && !opts.ReadOnly {
			m.separator()
			wrapLabel := i18n.T("开启列内容换行")
			if col.wrap {
				wrapLabel = i18n.T("关闭列内容换行")
			}
			m.item(iconPropText, wrapLabel).OnClick(func() {
				toggleViewColumnWrap(st, view, db, prop.ID, opts)
			})
			m.item(iconEyeOff, i18n.T("隐藏此列")).OnClick(func() {
				hideViewColumn(st, view, db, prop.ID, opts)
			})
			m.dangerItem(iconTrash, i18n.T("删除属性")).OnClick(func() {
				affected, err := st.Store.DeleteProperty(prop.ID)
				if err == nil && opts.OnChanged != nil {
					opts.OnChanged(affected)
				}
			})
		}
	}

	cell.Children(func() {
		ui.DynamicOn(func() bool { return st.RenamingPropID.Get() == prop.ID }, func(renaming bool) {
			narrow := col.width < 100
			innerPadL, innerPadR, innerGap := float32(4), float32(8), float32(2)
			gripW, gripIconSize := float32(18), float32(12.5)
			sortPadX, sortGap := float32(6), float32(4)
			if narrow {
				innerPadL, innerPadR, innerGap = 2, 4, 0
				gripW, gripIconSize = 13, 11
				sortPadX, sortGap = 3, 2
			}

			inner := ui.Row().Style(s.Height(tableHeaderH), s.Padding(0, innerPadR, 0, innerPadL), s.Gap(innerGap), s.Align(s.Center))
			inner.Children(func() {
				// Quiet drag grip: fades in cleanly on column hover (keeps header clutter-free).
				canDragCol := prop.Type != database.PropTitle && !opts.ReadOnly
				grip := ui.Box().Key("cgrip").Style(s.Width(gripW), s.Height(tableHeaderH), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center))
				if canDragCol {
					grip.Style(s.Cursor(s.CursorGrab)).Drag(colDrag{propID: prop.ID})
					st.Motion.trackDrag(grip, dragKindCol, prop.ID, prop.Name, "", be.primary, true)
					gripHover := hoverState(grip)
					grip.Style(ui.LiveOpacity(fadeOn(func() bool { return hovered() || gripHover.Get() || colDragging }, 0, 1))).Children(func() {
						ui.Icon(iconGrip).Style(s.FontSize(gripIconSize), s.TextColor(be.grip), s.When(gripHover, s.TextColor(pal.Text)))
					})
				} else {
					grip.Style(s.Opacity(0))
				}
				if renaming {

					in := uimenu.InlineInput(&st.RenamingPropText, func() {
						nextName := strings.TrimSpace(st.RenamingPropText)
						st.RenamingPropID.Set("")
						if nextName != "" && nextName != prop.Name {
							updated := prop.Clone()
							updated.Name = nextName
							_, _ = st.Store.UpdateProperty(updated)
							if opts.OnChanged != nil {
								opts.OnChanged(nil)
							}
						}
					}, func() { st.RenamingPropID.Set("") }, nil)
					in.Style(s.Grow(1)).Style(s.MinWidth(0)).Style(s.Height(28)).
						Style(s.Padding(2, 6)).Style(s.Radius(6)).Style(s.Background(be.cardBg)).Style(s.BorderWidth(1), s.BorderColor(be.primary)).
						Style(s.TextColor(pal.Text)).AutoFocus().Label(i18n.T("属性名称"))
					st.RenamingPropPending = false
				} else {
					sortBtn := ui.Row().Key("sort").Style(s.Grow(1), s.MinWidth(0), s.Height(tableHeaderH), s.Padding(0, sortPadX), s.Gap(sortGap), s.Align(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label(prop.Name)
					if prop.Type == database.PropNumber {
						sortBtn.Style(s.Justify(s.End))
					}
					sortHover := hoverState(sortBtn)
					titleInk := func() s.Color {
						if isSorted || hovered() || sortHover.Get() {
							return pal.Text
						}
						return pal.TextMuted
					}
					sortBtn.Children(func() {
						ui.Text(prop.Name).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(titleInk), s.SingleLine(true))
						chevWrap := ui.Box().Key("chev").Style(s.Width(13), s.Height(13)).Style(s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center))
						rot := float32(0)
						if isSorted && sortDesc {
							rot = 180
						}
						chevWrap.Style(s.Pose(s.Transform{Rotate: rot}), ui.Animate(&ui.Transition{Animation: ui.Animation{
							Duration: 180 * time.Millisecond,
							Ease:     dbEaseOut,
						}, Pose: true}))
						chevVis := ui.AnimateTo(func() float32 {
							if isSorted {
								return 1
							}
							if hovered() || sortHover.Get() {
								return .6
							}
							return 0
						}, ui.Animation{Duration: 120 * time.Millisecond, Ease: dbEaseOut, NonMotion: true})
						chevCol := be.chevronMuted
						if isSorted {
							chevCol = be.primary
						}

						chevWrap.Style(ui.LiveOpacity(chevVis)).Children(func() {
							ui.Icon(iconChevronUp).Style(s.FontSize(12.5), s.TextColor(chevCol))
						})

					})
					sortBtn.OnClick(func() {
						cycleColumnSort(st, view, prop.ID, opts)
					})
				}
			})

			// Top-edge centered floating blue pill menu handle matching beUI ColumnHandle.
			if !renaming {
				menu := ui.MenuBase(colOpen)
				colHandle := menu.Trigger.Key("chnd:"+prop.ID).Style(s.Position(s.Absolute), s.Left(func() float32 { return max(4, (colW()-24)/2) }), s.Top(1), s.Radius(999), s.Background(be.primary), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Style(s.Width(24), s.Height(10)).
					Role(ui.RoleMenuButton).Label(i18n.T("列选项") + ": " + prop.Name)
				vis := fadeOn(func() bool { return hovered() }, 0, 1)
				colHandle.Style(ui.LiveOpacity(vis)).IgnoreInput(func() bool { return !(hovered()) })
				colHandle.Style(s.Hover(s.Background(be.primaryHover)), s.When(colOpen, s.Background(be.primaryHover)))
				colHandle.Children(func() {
					ui.Icon(iconMoreHoriz).Style(s.FontSize(10), s.TextColor(be.primaryFg))
				})
				columnMenuPopup(menu, pal, buildColMenu)
				ui.Watch(colOpen.Get, func(open, _ bool) {
					if open {
						st.TableColMenuPropID = prop.ID
						st.TableColMenuOpen = true
					} else if st.TableColMenuPropID == prop.ID {
						st.TableColMenuOpen = false
						st.TableColMenuPropID = ""
					}
				})
			}

			// Right-edge column width resize grip.
			resizeGrip := ui.Box().Key("resize:"+prop.ID).Style(s.Position(s.Absolute), s.Right(0), s.Top(0), s.Width(6), s.Height(tableHeaderH), s.Cursor(s.CursorResizeEW))
			resizeGrip.DrawOver(func(p *ui.Painter, r ui.Rect) {
				color := be.resizeHover
				if p.Pressed() {
					color = be.primary
				} else if !p.Hovered() {
					return
				}
				p.Fill(ui.Rect{X: r.X + r.W - 2, Y: r.Y + 8, W: 2, H: r.H - 16}, color, 1)
			})
			width := col.width
			onPointerDrag(resizeGrip, func(kind ui.PointerEventKind, dx, _ float32) {
				switch kind {
				case ui.PointerPress:
					width = colW()
					st.colResizeProp.Set(prop.ID)
					st.colResizeW.Set(width)
				case ui.PointerMove:
					if dx != 0 {
						width = min(max(width+dx, 72), 600)
						st.colResizeProp.Set(prop.ID)
						st.colResizeW.Set(width)
					}
				case ui.PointerRelease:
					finalW := width
					st.colResizeProp.Set("")
					st.colResizeW.Set(0)
					if finalW != col.width {
						setViewColumnWidth(st, view, db, prop.ID, finalW, opts)
					}
				case ui.PointerCancel:
					st.colResizeProp.Set("")
					st.colResizeW.Set(0)
				}
			})
		})
	})

	columnMenuPopup(ui.ContextMenuBase(cell, ui.NewSignal(false)), pal, buildColMenu)
}

func renderGroupHeaderRow(
	st *State,
	view *database.ViewConfig,
	g *database.RecordGroup,
	contentW, scrollX func() float32,
	opts Options,
	pal Palette,
) {
	renderTableGroupHeaderRow(st, view, g, contentW, scrollX, beTablePalette(pal), opts, pal)
}

func renderTableGroupHeaderRow(
	st *State,
	view *database.ViewConfig,
	g *database.RecordGroup,
	contentW, scrollX func() float32,
	be beTableColors,
	opts Options,
	pal Palette,
) {
	if g == nil {
		return
	}
	row := ui.Box().Key("gh:"+g.Key).Style(s.Width(contentW), s.Height(38), s.Background(be.headerBg), s.BorderColor(be.rowBorder), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}), s.BorderWidth(0, 0, 1, 0))
	row.Children(func() {
		inner := ui.Row().Key("gh-in").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Width(420), s.Padding(0, 14), s.Gap(8), s.Align(s.Center), s.Cursor(s.CursorPointer), s.X(scrollX))
		row.Style(s.When(hoverState(inner), s.Background(be.rowHover)))
		inner.Children(func() {
			renderAnimatedChevron("gh-chev:"+g.Key, g.Collapsed, 13, pal.TextMuted)
			if g.Color != "" && g.Color != "default" {
				renderBeuiPill(g.Label, g.Color, nil, pal)
			} else {
				ui.Text(g.Label).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.Text), s.SingleLine(true))
			}
			ui.Textf("%d", g.Count).Style(s.FontSize(12), s.TextColor(be.metaInk), s.SingleLine(true))
		})
		inner.OnClick(func() {
			if view.Group != nil {
				vc := view.Clone()
				vc.Group.Collapsed = toggleStringInSlice(slices.Clone(vc.Group.Collapsed), g.Key)
				saveViewAndNotify(st, vc, opts)
			}
		})
	})
}

func renderEmptyTableRow(
	contentW, scrollX func() float32,
	be beTableColors,
	pal Palette,
) {
	row := ui.Box().Key("table-empty").Style(s.Width(contentW), s.Padding(36, 16), s.Background(be.cardBg), s.BorderColor(be.rowBorder), s.BorderWidth(0, 0, 1, 0))
	row.Children(func() {
		ui.Row().Style(s.X(scrollX), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(i18n.T("暂无记录")).Style(s.FontSize(13.5), s.TextColor(pal.TextMuted))
		})
	})
}

func renderAddRow(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	groupProp string,
	groupVal database.Value,
	contentW, scrollX func() float32,
	be beTableColors,
	opts Options,
) {
	if opts.ReadOnly {
		return
	}
	row := ui.Box().Key("add-row:"+groupProp+":"+groupVal.PlainString()).
		Style(s.Width(contentW), s.Height(40), s.Background(be.cardBg), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}))
	addHovered := hoverState(row)
	row.Style(s.When(addHovered, s.Background(be.rowHover)))
	row.Children(func() {
		inner := ui.Row().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Width(200), s.Padding(0, 16), s.Gap(6), s.Align(s.Center), s.Cursor(s.CursorPointer), s.X(scrollX))

		ink := func() s.Color {
			if addHovered.Get() {
				return be.primary
			}
			return be.metaInk
		}
		inner.Children(func() {
			ui.Icon(iconPlus).Style(s.FontSize(13), s.TextColor(ink))
			ui.Text(i18n.T("新建")).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(ink), s.SingleLine(true))
		})
		row.OnClick(func() {
			createRecordWithDefaults(st, db, groupProp, groupVal, opts)
		})
	})
}

func renderRecordRow(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	it tableItem,
	cols []tableCol,
	frozenCol tableCol,
	rightCols []tableCol,
	freezeFirst bool,
	frozenW, contentW, scrollX func() float32,
	rowH float32,
	rIdx int,
	res *database.QueryResult,
	be beTableColors,
	opts Options,
	pal Palette,
	onTab func(int),
) {
	c := ui.Current()
	rec := it.record
	if rec == nil {
		return
	}
	selected := st.SelectedIDs[rec.ID]
	tintBg, tintAccent, tinted := tintedRowBackground(pal, res, rec.ID)
	rowOpen := ui.NewSignal(st.TableRowMenuOpen && st.TableRowMenuRecordID == rec.ID)

	rowBg := be.cardBg
	if tinted {
		rowBg = tintBg
	}
	if selected {
		rowBg = be.rowSelected
	}

	row := ui.Box().Key("r:"+rec.ID).Style(s.Width(contentW), s.MinHeight(rowH), s.Background(rowBg), s.BorderColor(be.rowBorder), s.BorderWidth(0, 0, 1, 0))
	rowHovered := hoverState(row)
	hovered := func() bool { return rowHovered.Get() || rowOpen.Get() }
	rowDragging := st.Motion.isDragging(dragKindRow, rec.ID)
	rowSettling := st.Motion.isSettling(dragKindRow, rec.ID)
	if rowDragging {
		row.Style(ui.LiveOpacity(0.28))
	} else if rowSettling {
		row.Style(ui.LiveOpacity(0.18))
	}
	hoverBg := be.rowHover
	if tinted {
		hoverBg = tintBg.Mix(pal.Text, .03)
	}
	background := func() s.Color {
		if hovered() && !selected && !rowDragging {
			return hoverBg
		}
		return rowBg
	}
	row.Style(s.Background(background))
	st.Motion.drawPulse(row, rec.ID, 0, be.primary)
	if st.Motion.IsRecentlyCreated(rec.ID, c.Now()) {
		row.Style(s.Of(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: dbEaseOut}, Colors: !tinted, Opacity: true, Pose: true}), s.Enter(s.Y(-6), s.Opacity(0.72))))
	} else if !tinted {
		row.Style(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}))
	}

	// Support drag-to-reorder rows when view has no active Sort rules.
	if len(view.Sorts) == 0 && !opts.ReadOnly {
		row.OnDrop(func(d rowDrag, _ ui.Point) {
			if d.recordID != rec.ID {
				reorderRecordRow(st, view, res, d.recordID, rec.ID, opts)
			}
		})
		dropOver := ui.NewSignal(false)
		row.OnDragOver(func(d rowDrag, over bool) { dropOver.Set(over && d.recordID != rec.ID); row.Repaint() })
		row.DrawOver(func(p *ui.Painter, r ui.Rect) {
			if !dropOver.Peek() {
				return
			}
			paintDropRail(p, r, be.primary, false)
		})
	}

	openMode := view.OpenMode
	if openMode == "" {
		openMode = OpenSidePeek
	}

	buildRowMenu := func(m *ui.Menu) {
		if !opts.ReadOnly {
			dbMenuItem(m, iconPlus, i18n.T("在上方插入行")).OnClick(func() {
				insertRecordRelative(st, view, db, res, rec, it.groupProp, it.groupValue, -1, opts)
			})
			dbMenuItem(m, iconPlus, i18n.T("在下方插入行")).OnClick(func() {
				insertRecordRelative(st, view, db, res, rec, it.groupProp, it.groupValue, 1, opts)
			})
			m.Separator()
		}
		if opts.OnOpenRecord != nil {
			dbMenuItem(m, iconPanelRight, i18n.T("在侧边栏预览")).OnClick(func() {
				opts.OnOpenRecord(rec, OpenSidePeek)
			})
			dbMenuItem(m, iconLayout, i18n.T("居中弹窗打开")).OnClick(func() {
				opts.OnOpenRecord(rec, OpenCenterPeek)
			})
			if rec.Path != "" {
				dbMenuItem(m, iconFileDoc, i18n.T("整页打开")).OnClick(func() {
					opts.OnOpenRecord(rec, OpenFullPage)
				})
			}
			m.Separator()
		}
		title := recordCopyTitle(st, rec)
		dbMenuItem(m, iconCopy, i18n.T("复制标题")).Disabled(title == "").OnClick(func() {
			copyRecordTitle(st, rec, opts)
		})
		if !opts.ReadOnly {
			m.Separator()
			dbDangerMenuItem(m, iconTrash, i18n.T("删除行")).OnClick(func() {
				trashSingleRecord(st, rec, opts)
			})
		}
	}
	uimenu.Context(row, buildRowMenu)

	row.Children(func() {
		// Right scrollable columns (borderless vertical columns matching beUI).
		ui.Row().Style(s.PaddingStart(frozenW), s.MinHeight(rowH), s.Align(s.Stretch)).Children(func() {
			colOffset := 0
			if freezeFirst {
				colOffset = 1
			}
			for j, c := range rightCols {
				col := c
				cIdx := colOffset + j
				focusedFn := func() bool {
					if st.focusRevision != nil {
						_ = st.focusRevision.Get()
					}
					return st.FocusRow == rIdx && st.FocusCol == cIdx
				}
				wrap := col.wrap || (view.Table != nil && view.Table.WrapAll)
				cellBox := ui.Row().Key("rc:"+col.prop.ID).Style(s.Width(func() float32 { return liveColWidth(st, col) }), s.NoShrink(true), s.MinHeight(rowH), s.Align(s.Stretch), s.Overflow(s.Clip))
				cellBox.Children(func() {
					tableCellView(st, rec, col.prop, focusedFn, wrap, false, rowH, be, opts, pal, func() { st.SetTableFocusRecord(rIdx, cIdx, rec.ID) }, st.ReturnFocusToTable, onTab)
				})
			}
			// Spacer under "+" header column.
			ui.Box().Style(s.Width(tableAddColW), s.NoShrink(true))
		})

		// Frozen gutter + Title cell.
		frozen := ui.Row().Key("fz").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Width(frozenW), s.Background(background), s.Align(s.Stretch), s.X(scrollX))
		if !tinted {
			frozen.Style(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}))
		}
		frozen.Style(s.When(func() bool { return scrollX() > 0.5 }, frozenEdgeStyle(be, pal)))
		if tinted && !selected {
			frozen.DrawOver(func(p *ui.Painter, r ui.Rect) {
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: 3, H: r.H}, tintAccent, 0)
			})
		}
		frozen.Children(func() {
			// Gutter: subtle quiet checkbox (fades to full contrast on hover/select) + vertical row pill handle.
			gut := ui.Box().Key("gut").Style(s.Width(tableGutterW), s.Height(rowH), s.NoShrink(true))
			gut.Children(func() {
				cbWrap := ui.Box().Key("cbw").Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center))
				cbVis := fadeOn(func() bool { return hovered() || selected || len(st.SelectedIDs) > 0 }, 0.42, 1)
				cbWrap.Style(ui.LiveOpacity(cbVis)).Children(func() {
					cb := renderBeuiCheckbox("sel", &selected, false, 18, 5.5, false, rec.Title, be)
					cb.OnChange(func() {
						if selected {
							st.selectRecord(rec.ID, true)
						} else {
							st.selectRecord(rec.ID, false)
						}
					})
				})

				if !opts.ReadOnly {
					rowHandle := ui.Box().Key("rhnd").Style(s.Position(s.Absolute), s.Left(2), s.Top((rowH-22)/2), s.Radius(999), s.Background(be.primary), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorGrab)).Style(s.Width(8), s.Height(22)).
						Role(ui.RoleMenuButton).Label(i18n.T("行选项") + ": " + rec.Title)
					rVis := fadeOn(func() bool { return hovered() || rowDragging }, 0, 1)
					rowHandle.Style(ui.LiveOpacity(rVis)).IgnoreInput(func() bool { return !(hovered() || rowDragging) })
					rowHandle.Style(s.Hover(s.Background(be.primaryHover)), s.When(rowOpen, s.Background(be.primaryHover)))
					if len(view.Sorts) == 0 {
						rowHandle.Drag(rowDrag{recordID: rec.ID})
						st.Motion.trackDrag(rowHandle, dragKindRow, rec.ID, rec.Title, "", be.primary, true)
					}
					rowHandle.Children(func() {
						ui.Icon(iconMoreVert).Style(s.FontSize(10), s.TextColor(be.primaryFg))
					})
					rowHandle.PopoverMenuButton(buildRowMenu, dbGlassMenuBtnOptions(ui.PopoverMenuButtonOptions{Open: rowOpen}))
					ui.Watch(rowOpen.Get, func(open, _ bool) {
						if open {
							st.TableRowMenuRecordID = rec.ID
							st.TableRowMenuOpen = true
						} else if st.TableRowMenuRecordID == rec.ID {
							st.TableRowMenuOpen = false
							st.TableRowMenuRecordID = ""
						}
					})
				}
			})

			if freezeFirst {
				focusedFn := func() bool {
					if st.focusRevision != nil {
						_ = st.focusRevision.Get()
					}
					return st.FocusRow == rIdx && st.FocusCol == 0
				}
				wrap := frozenCol.wrap || (view.Table != nil && view.Table.WrapAll)
				titleWrap := ui.Row().Key("title-cell").Style(s.Width(func() float32 { return liveColWidth(st, frozenCol) }), s.NoShrink(true), s.Align(s.Center), s.Padding(0, 6, 0, 0), s.Overflow(s.Clip))
				if rowSettling {
					st.Motion.trackDrag(titleWrap, dragKindRow, rec.ID, rec.Title, "", be.primary, true)
				}
				titleWrap.Children(func() {
					if (view.Table == nil || view.Table.ShowIcon) && rec.Icon != "" {
						ui.Text(rec.Icon).Style(s.FontSize(14), s.Padding(0, 0, 0, 12))
					}
					tableCellView(st, rec, frozenCol.prop, focusedFn, wrap, false, rowH, be, opts, pal, func() { st.SetTableFocusRecord(rIdx, 0, rec.ID) }, st.ReturnFocusToTable, onTab)
					if opts.OnOpenRecord != nil {
						ui.Show(func() bool {
							editingTitle := st.Editing.Get() && st.EditRecordID.Get() == rec.ID && st.EditPropID.Get() == frozenCol.prop.ID
							composingTitle := st.imeCompose != nil && func() bool {
								p := st.imeCompose.Get()
								return p.active() && p.recordID == rec.ID && p.propID == frozenCol.prop.ID
							}()
							return !editingTitle && !composingTitle && (hovered() || focusedFn())
						}, func() {
							openBtn := ui.ButtonBase().Key("open-rec").Style(s.Height(24), s.Padding(0, 8), s.Radius(6), s.Background(be.headerBg), s.BorderWidth(1), s.BorderColor(be.border), s.Cursor(s.CursorPointer), s.Align(s.Center)).Role(ui.RoleButton).Label(i18n.T("打开")).
								Tooltip(i18n.T("打开记录")).
								Style(s.Of(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 130 * time.Millisecond, Ease: dbEaseOut}, Colors: true, Opacity: true, Pose: true}), s.Enter(s.X(4), s.Opacity(0))))
							openBtn.Style(s.Hover(s.Background(be.rowSelected), s.BorderWidth(1), s.BorderColor(be.primary.Alpha(0.45))))
							applyPressSpring(openBtn, false)
							openBtn.Children(func() {
								ui.Text(i18n.T("打开")).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(pal.Text), s.SingleLine(true))
							})
							openBtn.OnClick(func() {
								opts.OnOpenRecord(rec, openMode)
							})
						})
					}
				})
			}
		})
	})

}

func renderTableFooterRow(
	st *State,
	view *database.ViewConfig,
	db *database.Database,
	frozenCol tableCol,
	rightCols []tableCol,
	freezeFirst bool,
	frozenW, contentW, scrollX func() float32,
	res *database.QueryResult,
	be beTableColors,
	opts Options,
	pal Palette,
) {
	foot := ui.Box().Key("table-foot").Style(s.Width(contentW), s.Height(tableFooterH), s.NoShrink(true), s.Background(be.footerBg), s.BorderColor(be.border), s.Overflow(s.Clip), s.BorderWidth(1, 0, 0, 0))
	foot.Children(func() {
		ui.Row().Style(s.PaddingStart(frozenW), s.Height(tableFooterH), s.Align(s.Stretch)).Children(func() {
			for _, col := range rightCols {
				renderAggFooterCell(st, view, col, res, be, opts, pal)
			}
			ui.Box().Style(s.Width(tableAddColW), s.NoShrink(true))
		})

		frozen := ui.Row().Key("frozen-foot").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Width(frozenW), s.Background(be.footerBg), s.Align(s.Stretch), s.X(scrollX))
		frozen.Style(s.When(func() bool { return scrollX() > 0.5 }, frozenEdgeStyle(be, pal)))
		frozen.Children(func() {
			ui.Box().Style(s.Width(tableGutterW), s.NoShrink(true))
			if freezeFirst {
				renderAggFooterCell(st, view, frozenCol, res, be, opts, pal)
			}
		})
	})
}

func renderAggFooterCell(
	st *State,
	view *database.ViewConfig,
	col tableCol,
	res *database.QueryResult,
	be beTableColors,
	opts Options,
	pal Palette,
) {
	prop := col.prop
	curAgg := database.AggNone
	if view.Table != nil && view.Table.Aggregations != nil {
		if a, ok := view.Table.Aggregations[prop.ID]; ok {
			curAgg = a
		}
	}

	label := ""
	if res != nil {
		if aggRes, ok := res.Aggregations[prop.ID]; ok && aggRes.HasValue {
			label = aggregationShortPrefix(curAgg) + aggRes.Display
		}
	}

	cell := ui.Row().Key("agg:"+prop.ID).Style(s.Width(func() float32 { return liveColWidth(st, col) }), s.NoShrink(true), s.Height(tableFooterH), s.Padding(0, 14), s.Align(s.Center), s.Cursor(s.CursorPointer)).
		Role(ui.RoleMenuButton).Label(i18n.T("列统计"))
	cell.Style(s.Hover(s.Background(be.rowHover)))
	cell.Children(func() {
		if label != "" {
			ui.Spacer()
			ui.Text(label).Style(s.FontSize(12), s.TextColor(be.metaInk), s.SingleLine(true))
		} else {
			ui.Show(hoverState(cell), func() {
				ui.Spacer()
				ui.Text(i18n.T("计算")).Style(s.FontSize(11.5), s.TextColor(be.metaInk), s.SingleLine(true))
			})
		}
	})
	cell.PopoverMenuButton(func(m *ui.Menu) {
		for _, agg := range aggregationsForType(prop.Type) {
			cand := agg
			m.Item(aggregationLabel(cand)).Checked(curAgg == cand || (cand == database.AggNone && curAgg == "")).OnClick(func() {
				vc := view.Clone()
				if vc.Table == nil {
					vc.Table = &database.TableViewConfig{FreezeFirst: true, ShowIcon: true}
				}
				if vc.Table.Aggregations == nil {
					vc.Table.Aggregations = make(map[string]database.AggregationType)
				}
				if cand == database.AggNone {
					delete(vc.Table.Aggregations, prop.ID)
				} else {
					vc.Table.Aggregations[prop.ID] = cand
				}
				saveViewAndNotify(st, vc, opts)
			})
		}
	}, dbGlassMenuBtnOptions())
}

func aggregationShortPrefix(agg database.AggregationType) string {
	switch agg {
	case database.AggCountAll:
		return i18n.T("共 ")
	case database.AggSum:
		return i18n.T("和 ")
	case database.AggAverage:
		return i18n.T("均 ")
	case database.AggMedian:
		return i18n.T("中位 ")
	case database.AggMin:
		return i18n.T("最小 ")
	case database.AggMax:
		return i18n.T("最大 ")
	case database.AggRange:
		return i18n.T("差 ")
	case database.AggChecked:
		return i18n.T("已选 ")
	case database.AggUnchecked:
		return i18n.T("未选 ")
	default:
		return ""
	}
}

func aggregationsForType(pt database.PropertyType) []database.AggregationType {
	common := []database.AggregationType{
		database.AggNone,
		database.AggCountAll,
		database.AggCountValues,
		database.AggCountUnique,
		database.AggCountEmpty,
		database.AggCountNotEmpty,
		database.AggPercentEmpty,
		database.AggPercentNotEmpty,
	}
	switch pt {
	case database.PropNumber:
		return append(common, database.AggSum, database.AggAverage, database.AggMedian, database.AggMin, database.AggMax, database.AggRange)
	case database.PropCheckbox:
		return append(common, database.AggChecked, database.AggUnchecked, database.AggPercentChecked, database.AggPercentUnchecked)
	case database.PropDate, database.PropCreatedTime, database.PropEditedTime:
		return append(common, database.AggEarliestDate, database.AggLatestDate, database.AggDateRange)
	default:
		return common
	}
}

func buildTableItems(view database.ViewConfig, res *database.QueryResult) []tableItem {
	if res == nil {
		return nil
	}
	if len(res.Groups) == 0 {
		out := make([]tableItem, 0, len(res.Rows)+2)
		for _, r := range res.Rows {
			if r != nil {
				out = append(out, tableItem{key: "rec:" + r.ID, kind: itemRecord, record: r})
			}
		}
		if len(out) == 0 {
			out = append(out, tableItem{key: "empty:root", kind: itemEmptyState})
		}
		out = append(out, tableItem{key: "add:root", kind: itemAddRow})
		return out
	}

	groupPropID := ""
	if view.Group != nil {
		groupPropID = view.Group.PropertyID
	}
	var out []tableItem
	for i := range res.Groups {
		g := &res.Groups[i]
		out = append(out, tableItem{key: "grp:" + g.Key, kind: itemGroupHeader, group: g})
		if !g.Collapsed {
			for _, r := range g.Rows {
				if r != nil {
					out = append(out, tableItem{
						key:        "rec:" + g.Key + ":" + r.ID,
						kind:       itemRecord,
						group:      g,
						record:     r,
						groupProp:  groupPropID,
						groupValue: g.Value,
					})
				}
			}
			out = append(out, tableItem{
				key:        "add:" + g.Key,
				kind:       itemAddRow,
				groupProp:  groupPropID,
				groupValue: g.Value,
			})
		}
	}
	return out
}

func visibleTableColumns(db *database.Database, view *database.ViewConfig) []tableCol {
	if db == nil {
		return nil
	}
	var cols []tableCol
	seen := make(map[string]bool, len(db.Properties))
	if view != nil {
		for _, vp := range view.Properties {
			if !vp.Visible {
				continue
			}
			if p, idx := db.PropertyByID(vp.PropertyID); idx >= 0 && !seen[p.ID] {
				seen[p.ID] = true
				cols = append(cols, makeTableCol(*p, vp))
			}
		}
	}
	if len(cols) == 0 {
		for _, p := range db.Properties {
			seen[p.ID] = true
			cols = append(cols, makeTableCol(p, database.ViewProperty{
				PropertyID: p.ID,
				Visible:    true,
				Width:      p.Width,
				Wrap:       p.Wrap,
			}))
		}
	} else if tp := db.TitleProperty(); tp != nil && !seen[tp.ID] {
		cols = append([]tableCol{makeTableCol(*tp, database.ViewProperty{
			PropertyID: tp.ID,
			Visible:    true,
			Width:      tp.Width,
			Wrap:       tp.Wrap,
		})}, cols...)
	}
	return cols
}

func makeTableCol(prop database.Property, vp database.ViewProperty) tableCol {
	w := vp.Width
	if w <= 0 {
		w = prop.Width
	}
	if w <= 0 {
		w = defaultColumnWidth(prop.Type)
	}
	return tableCol{
		prop:  prop,
		vp:    vp,
		width: w,
		wrap:  vp.Wrap || prop.Wrap,
	}
}

func defaultColumnWidth(pt database.PropertyType) float32 {
	switch pt {
	case database.PropTitle:
		return 260
	case database.PropCheckbox:
		return 96
	case database.PropNumber:
		return 112
	case database.PropSelect, database.PropStatus, database.PropUniqueID:
		return 128
	case database.PropDate, database.PropCreatedTime, database.PropEditedTime:
		return 216
	case database.PropMultiSelect, database.PropPerson, database.PropRelation, database.PropFiles:
		return 176
	default:
		return 180
	}
}

func sortDirectionFor(view *database.ViewConfig, propID string) (desc, active bool) {
	if view == nil {
		return false, false
	}
	for _, sr := range view.Sorts {
		if sr.PropertyID == propID {
			return sr.Desc, true
		}
	}
	return false, false
}

func moveTableFocus(row, col *int, nRows, nCols, dir int) {
	if nRows <= 0 || nCols <= 0 {
		return
	}
	if *row < 0 {
		*row, *col = 0, 0
		return
	}
	if *col < 0 {
		*col = 0
	}
	*col += dir
	if *col >= nCols {
		if *row+1 < nRows {
			*row++
			*col = 0
		} else {
			*col = nCols - 1
		}
	} else if *col < 0 {
		if *row > 0 {
			*row--
			*col = nCols - 1
		} else {
			*col = 0
		}
	}
}

func activateCellEdit(st *State, rec *database.Record, prop database.Property, opts Options) {
	if st == nil || rec == nil || opts.ReadOnly {
		return
	}
	switch {
	case prop.Type == database.PropCheckbox:
		val := rec.ValueFor(prop)
		cur := val.Kind == database.ValBool && val.Bool
		st.setCellAndNotify(rec.ID, prop.ID, database.BoolValue(!cur), opts)
		st.ReturnFocusToTable()
	case isInlineTextProp(prop.Type):
		val := rec.ValueFor(prop)
		initial := ""
		if prop.Type == database.PropNumber && val.Kind == database.ValNumber {
			initial = database.FormatValue(database.Property{Type: database.PropText}, val)
		} else if !val.IsEmpty() {
			initial = val.PlainString()
		}
		st.StartEditCell(rec.ID, prop.ID, initial)
	case isPopoverProp(prop.Type):
		st.OpenCellPopover(rec, prop, opts.Now)
	}
}

func setViewColumnWidth(st *State, view *database.ViewConfig, db *database.Database, propID string, width float32, opts Options) {
	vc := view.Clone()
	if len(vc.Properties) == 0 {
		vc.Properties = extractViewProps(orderedViewProperties(db, &vc))
	}
	for i := range vc.Properties {
		if vc.Properties[i].PropertyID == propID {
			vc.Properties[i].Width = width
			break
		}
	}
	saveViewAndNotify(st, vc, opts)
}

func toggleViewColumnWrap(st *State, view *database.ViewConfig, db *database.Database, propID string, opts Options) {
	vc := view.Clone()
	if len(vc.Properties) == 0 {
		vc.Properties = extractViewProps(orderedViewProperties(db, &vc))
	}
	for i := range vc.Properties {
		if vc.Properties[i].PropertyID == propID {
			vc.Properties[i].Wrap = !vc.Properties[i].Wrap
			break
		}
	}
	saveViewAndNotify(st, vc, opts)
}

func hideViewColumn(st *State, view *database.ViewConfig, db *database.Database, propID string, opts Options) {
	vc := view.Clone()
	if len(vc.Properties) == 0 {
		vc.Properties = extractViewProps(orderedViewProperties(db, &vc))
	}
	for i := range vc.Properties {
		if vc.Properties[i].PropertyID == propID {
			vc.Properties[i].Visible = false
			break
		}
	}
	saveViewAndNotify(st, vc, opts)
}

func reorderViewColumn(st *State, view *database.ViewConfig, db *database.Database, fromPropID, toPropID string, opts Options) {
	vc := view.Clone()
	if len(vc.Properties) == 0 {
		vc.Properties = extractViewProps(orderedViewProperties(db, &vc))
	}
	fromIdx := slices.IndexFunc(vc.Properties, func(vp database.ViewProperty) bool { return vp.PropertyID == fromPropID })
	toIdx := slices.IndexFunc(vc.Properties, func(vp database.ViewProperty) bool { return vp.PropertyID == toPropID })
	if fromIdx < 0 || toIdx < 0 || fromIdx == toIdx {
		return
	}
	item := vc.Properties[fromIdx]
	vc.Properties = slices.Delete(vc.Properties, fromIdx, fromIdx+1)
	vc.Properties = slices.Insert(vc.Properties, toIdx, item)
	saveViewAndNotify(st, vc, opts)
}

func reorderRecordRow(st *State, view *database.ViewConfig, res *database.QueryResult, fromID, toID string, opts Options) {
	if view == nil || res == nil || len(res.Rows) == 0 || fromID == "" || toID == "" || fromID == toID {
		return
	}
	fromIdx := slices.IndexFunc(res.Rows, func(r *database.Record) bool { return r != nil && r.ID == fromID })
	toIdx := slices.IndexFunc(res.Rows, func(r *database.Record) bool { return r != nil && r.ID == toID })
	if fromIdx < 0 || toIdx < 0 || fromIdx == toIdx {
		return
	}
	var beforeID, afterID string
	if fromIdx > toIdx {
		beforeID = toID
	} else {
		afterID = toID
	}
	var allRecords []*database.Record
	if st != nil && st.Store != nil {
		allRecords = st.Store.Records()
	} else {
		allRecords = res.Rows
	}
	ids := database.SpliceManualOrder(view.ManualOrder, allRecords, fromID, beforeID, afterID)
	if st == nil || st.Store == nil || len(ids) == 0 {
		return
	}
	if err := st.Store.SetManualOrder(view.ID, ids); err == nil && opts.OnChanged != nil {
		opts.OnChanged(nil)
	}
}
