package dbview

import (
	"slices"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/uimenu"
	"github.com/egoist/mygo/ui"
)

// Record open modes matching ViewConfig.OpenMode.
const (
	OpenSidePeek   = "side"
	OpenCenterPeek = "center"
	OpenFullPage   = "full"
)

// Options wires the database view to host app persistence, record opening,
// trash handling, and notifications without coupling dbview to app/editor.
type Options struct {
	ReadOnly             bool
	Embedded             bool
	HideViewTabs         bool
	Compact              bool
	Now                  time.Time
	NowFn                func() time.Time
	LoadImage            func(recPath, imgURL string) *ui.Bitmap
	OnChanged            func(affectedPaths []string)
	OnRenameTitle        func(newTitle string) error
	OnOpenRecord         func(rec *database.Record, mode string)
	OnOpenRelationTarget func(targetDB, ref string)
	ListSpaceDBs         func() []database.SpaceDBInfo
	OnTrashRecords       func(backingPaths []string)
	OnOpenURL            func(rawURL string)
	OnNotify             func(msg string)
	OnAfterCreate        func(rec *database.Record)
	OnPropsToggle        func(collapsed bool)
}

func (o Options) currentNow() time.Time {
	if o.NowFn != nil {
		if t := o.NowFn(); !t.IsZero() {
			return t
		}
	}
	if !o.Now.IsZero() {
		return o.Now
	}
	return time.Now()
}

// State holds all transient UI state for one open database view or page
// properties panel.
type State struct {
	Store             *database.Store
	selectionRevision *ui.Signal[uint64]
	categoryRevision  *ui.Signal[uint64]
	formValidation    *ui.Signal[uint64]
	formReset         *ui.Signal[uint64]

	LocalView   bool
	LocalViewID *ui.Signal[string]

	SearchOpen *ui.Signal[bool]

	SearchQuery *ui.Signal[string]

	searchFocusPending bool

	FilterOpen *ui.Signal[bool]

	SortOpen *ui.Signal[bool]

	GroupOpen *ui.Signal[bool]

	PropsOpen *ui.Signal[bool]

	LayoutOpen *ui.Signal[bool]

	NewViewOpen *ui.Signal[bool]

	AddPropOpen *ui.Signal[bool]

	NewPropName  string
	NewPropType  database.PropertyType
	NewViewName  string
	NewViewType  database.ViewType
	RenameViewID *ui.Signal[string]

	RenameViewText    string
	RenameViewPending bool

	EditingTitle *ui.Signal[bool]

	TitleDraft        string
	TitleFocusPending bool

	FocusRow int
	FocusCol int

	FocusRecordID        string
	focusRowTracked      int
	focusRevision        *ui.Signal[uint64]
	TableHandle          ui.Element
	tableCellHandles     map[tableCellKey]ui.Element
	focusedCellRect      ui.Rect
	focusedCellRectKey   tableCellKey
	tableFocusPending    bool
	tableIME             tableIMEState
	imeCompose           *ui.Signal[tableIMEPreview]
	renderedRevision     uint64
	PendingFocusRecordID string

	Editing *ui.Signal[bool]

	EditRecordID *ui.Signal[string]

	EditPropID *ui.Signal[string]

	EditText         string
	EditFocusPending bool
	EditWasFocused   bool
	EditCaretEnd     bool
	EditSelectAll    bool

	EditPopoverOpen *ui.Signal[bool]

	ActivePopoverRecordID *ui.Signal[string]

	ActivePopoverPropID *ui.Signal[string]

	EditOptionQuery     string
	EditDateCursor      time.Time
	EditDateStart       string
	EditDateEnd         string
	EditDateHasEnd      bool
	EditDateIncludeTime bool
	EditDateEditingEnd  bool
	EditListItemDraft   string

	SelectedIDs map[string]bool

	RowScroll            *ui.ListElement[tableItem, string]
	RowScrollPosition    *ui.ScrollState
	TableScrollX         *ui.ScrollState
	TableColMenuPropID   string
	TableColMenuOpen     bool
	TableRowMenuRecordID string
	TableRowMenuOpen     bool
	TabScroll            *ui.ScrollState
	BoardScrollX         *ui.ScrollState
	BoardScrollY         *ui.ScrollState
	boardColScrolls      map[string]*ui.ScrollState
	viewWidths           map[string]float32
	lastChartKey         string
	rebuildingSameView   bool
	ListScroll           *ui.ListElement[tableItem, string]
	ListScrollPosition   *ui.ScrollState
	GalleryScroll        *ui.ScrollState

	AddingGroup *ui.Signal[bool]

	NewGroupName         string
	NewGroupFocusPending bool

	BoardAssigneeFilter *ui.Signal[string]

	BoardFocusedCardID  string
	boardFocusSig       *ui.Signal[string]
	BoardFocusPending   bool
	BoardRenamingColKey *ui.Signal[string]

	BoardRenamingColDraft   string
	BoardRenamingColPending bool

	CalendarCursor *ui.Signal[time.Time]

	CalendarMiniMonth *ui.Signal[time.Time]

	CalendarHiddenCats        map[string]bool
	CalendarAutoUnschedViewID string
	calZeroWidthRetriedKey    string
	CalendarUnscheduledOpen   *ui.Signal[bool]

	CalendarOverflowDay  string
	CalendarOverflowOpen *ui.Signal[bool]

	CalendarScroll          *ui.ScrollState
	CalendarTimeScroll      *ui.ScrollState
	CalendarTimeScrolledKey string
	CalendarYearScroll      *ui.ScrollState
	CalendarAgendaScroll    *ui.ScrollState
	CalendarUnschedScroll   *ui.ScrollState
	CalendarDetailOpen      *ui.Signal[bool]

	CalendarDetailRecordID    string
	calAnchors                map[string][]calendarAnchor
	calAnchorRevision         *ui.Signal[uint64]
	CalendarDetailAnchorKey   *ui.Signal[string]
	CalendarDetailTitleDraft  string
	CalendarDetailPickerOpen  *ui.Signal[bool]
	CalendarDetailEditingEnd  *ui.Signal[bool]
	CalendarDetailPickerMonth *ui.Signal[time.Time]
	CalendarDetailHourScroll  *ui.ScrollState
	CalendarDetailMinScroll   *ui.ScrollState

	CalendarDragActive    bool
	CalendarDragRecordID  string
	CalendarDragMode      uint8
	CalendarDragDX        float32
	CalendarDragDY        float32
	CalendarDragMoved     bool
	CalendarDragOrigStart time.Time
	CalendarDragOrigEnd   time.Time
	CalendarDragOrigVal   database.DateValue

	TimelineScrollX           *ui.ScrollState
	TimelineRowScroll         *ui.ListElement[tableItem, string]
	TimelineRowScrollPosition *ui.ScrollState
	TimelineTableWidth        float32
	TimelineCenteredKey       string
	TimelineUnscheduledOpen   *ui.Signal[bool]

	TimelineDragActive     bool
	TimelineDragRecordID   string
	TimelineDragMode       uint8
	TimelineDragDX         float32
	TimelineDragMoved      bool
	TimelineDragOrigStart  time.Time
	TimelineDragOrigEnd    time.Time
	TimelineDragOrigVal    database.DateValue
	TimelineDragOrigEndVal database.DateValue

	FeedScroll     *ui.ScrollState
	FeedQuickDraft string

	FormScroll   *ui.ScrollState
	FormEditMode *ui.Signal[bool]

	FormViewID         string
	FormDraft          map[string]database.Value
	FormTextDrafts     map[string]*string
	FormDateEndDrafts  map[string]*string
	FormErrors         map[string]string
	FormSubmittedTitle *ui.Signal[string]

	FormLastRecordID    string
	FormTitleDraft      string
	FormDescDraft       string
	FormSubmitTextDraft string

	RenamingPropID *ui.Signal[string]

	RenamingPropText    string
	RenamingPropPending bool

	FilterDrafts map[string]string

	ColorRulesOpen *ui.Signal[bool]

	ColorRuleDrafts map[string]*string

	TemplatesOpen *ui.Signal[bool]

	EditingTemplateID *ui.Signal[string]

	TplNameDraft   string
	TplIconDraft   string
	TplBodyDraft   string
	TplStatusDraft string
	TplPropDrafts  map[string]*string

	EditPropOpen *ui.Signal[bool]

	ConfigPropID *ui.Signal[string]

	EditFormulaExpr      *ui.Signal[string]
	EditRelationBackName string
	RelationQuery        *ui.Signal[string]

	colResizeProp *ui.Signal[string]
	colResizeW    *ui.Signal[float32]
	dragRev       *ui.Signal[uint64]
	RootHandle    ui.Element
	focusPending  bool
	Motion        dbMotionState
	BoardDrag     boardDragState
}

// NewState initializes UI state backed by store.
func NewState(store *database.Store) *State {
	return &State{
		selectionRevision: ui.NewSignal(uint64(0)), categoryRevision: ui.NewSignal(uint64(0)), formValidation: ui.NewSignal(uint64(0)), formReset: ui.NewSignal(uint64(0)),
		focusRevision:             ui.NewSignal(uint64(0)),
		imeCompose:                ui.NewSignal(tableIMEPreview{}),
		CalendarMiniMonth:         ui.NewSignal(time.Time{}),
		CalendarCursor:            ui.NewSignal(time.Time{}),
		TimelineUnscheduledOpen:   ui.NewSignal(false),
		CalendarUnscheduledOpen:   ui.NewSignal(false),
		FormSubmittedTitle:        ui.NewSignal(""),
		FormEditMode:              ui.NewSignal(false),
		AddingGroup:               ui.NewSignal(false),
		BoardRenamingColKey:       ui.NewSignal(""),
		boardFocusSig:             ui.NewSignal(""),
		colResizeProp:             ui.NewSignal(""),
		colResizeW:                ui.NewSignal(float32(0)),
		dragRev:                   ui.NewSignal(uint64(0)),
		BoardAssigneeFilter:       ui.NewSignal(""),
		ConfigPropID:              ui.NewSignal(""),
		EditingTemplateID:         ui.NewSignal(""),
		LocalViewID:               ui.NewSignal(""),
		RenameViewID:              ui.NewSignal(""),
		RenamingPropID:            ui.NewSignal(""),
		ActivePopoverPropID:       ui.NewSignal(""),
		ActivePopoverRecordID:     ui.NewSignal(""),
		EditPropID:                ui.NewSignal(""),
		EditRecordID:              ui.NewSignal(""),
		Editing:                   ui.NewSignal(false),
		CalendarOverflowOpen:      ui.NewSignal(false),
		CalendarDetailOpen:        ui.NewSignal(false),
		EditPopoverOpen:           ui.NewSignal(false),
		EditPropOpen:              ui.NewSignal(false),
		TemplatesOpen:             ui.NewSignal(false),
		ColorRulesOpen:            ui.NewSignal(false),
		AddPropOpen:               ui.NewSignal(false),
		NewViewOpen:               ui.NewSignal(false),
		LayoutOpen:                ui.NewSignal(false),
		PropsOpen:                 ui.NewSignal(false),
		GroupOpen:                 ui.NewSignal(false),
		SortOpen:                  ui.NewSignal(false),
		FilterOpen:                ui.NewSignal(false),
		EditingTitle:              ui.NewSignal(false),
		EditFormulaExpr:           ui.NewSignal(""),
		RelationQuery:             ui.NewSignal(""),
		CalendarDetailPickerOpen:  ui.NewSignal(false),
		CalendarDetailEditingEnd:  ui.NewSignal(false),
		CalendarDetailPickerMonth: ui.NewSignal(time.Time{}),
		calAnchors:                make(map[string][]calendarAnchor),
		calAnchorRevision:         ui.NewSignal(uint64(0)),
		CalendarDetailAnchorKey:   ui.NewSignal(""),
		SearchQuery:               ui.NewSignal(""),
		SearchOpen:                ui.NewSignal(false),
		Store:                     store,
		TableScrollX:              ui.NewScrollState(),
		TabScroll:                 ui.NewScrollState(),
		BoardScrollX:              ui.NewScrollState(),
		BoardScrollY:              ui.NewScrollState(),
		boardColScrolls:           make(map[string]*ui.ScrollState),
		GalleryScroll:             ui.NewScrollState(),
		CalendarScroll:            ui.NewScrollState(),
		CalendarTimeScroll:        ui.NewScrollState(),
		CalendarYearScroll:        ui.NewScrollState(),
		CalendarAgendaScroll:      ui.NewScrollState(),
		CalendarUnschedScroll:     ui.NewScrollState(),
		CalendarDetailHourScroll:  ui.NewScrollState(),
		CalendarDetailMinScroll:   ui.NewScrollState(),
		TimelineScrollX:           ui.NewScrollState(),
		FeedScroll:                ui.NewScrollState(),
		FormScroll:                ui.NewScrollState(),
		RowScrollPosition:         ui.NewScrollState(),
		ListScrollPosition:        ui.NewScrollState(),
		TimelineRowScrollPosition: ui.NewScrollState(),
		FocusRow:                  -1,
		FocusCol:                  -1,
		focusRowTracked:           -1,
		NewPropType:               database.PropText,
		NewViewType:               database.ViewTable,
		SelectedIDs:               make(map[string]bool),
		CalendarHiddenCats:        make(map[string]bool),
		FilterDrafts:              make(map[string]string),
		FormDraft:                 make(map[string]database.Value),
		FormTextDrafts:            make(map[string]*string),
		FormDateEndDrafts:         make(map[string]*string),
		FormErrors:                make(map[string]string),
		ColorRuleDrafts:           make(map[string]*string),
		TplPropDrafts:             make(map[string]*string),
	}
}

// Focus gives the database its shortcuts, including when its tab mounts next.
func (s *State) Focus() {
	if s.RootHandle.Valid() {
		s.RootHandle.Focus()
		return
	}
	s.focusPending = true
}

// RequestFocus schedules focus for the next View mount, e.g. when a mode switch
// (such as entering or leaving focus mode) remounts the database subtree.
func (s *State) RequestFocus() {
	s.focusPending = true
}

// ClearPendingFocus cancels a deferred focus request, e.g. when another mode
// such as the Library takes focus before the next mount runs.
func (s *State) ClearPendingFocus() {
	s.focusPending = false
	s.tableFocusPending = false
}

// BumpTableFocus notifies table cells to re-evaluate the focused cell highlight.
func (s *State) BumpTableFocus() {
	if s == nil || s.focusRevision == nil {
		return
	}
	s.focusRevision.Set(s.focusRevision.Peek() + 1)
}

// SetTableFocus moves the active table cell coordinates and triggers a reactive
// highlight update.
func (s *State) SetTableFocus(row, col int) {
	s.SetTableFocusRecord(row, col, "")
}

var dismissTableNativeIME = uimenu.DismissNativeIME

func (s *State) syncTableIMEPreview() {
	if s == nil || s.imeCompose == nil {
		return
	}
	s.imeCompose.Set(s.tableIME.preview())
}

func (s *State) clearTableIME() {
	if s == nil {
		return
	}
	hadMarked := s.tableIME.hasMarked()
	s.tableIME.reset()
	if s.imeCompose != nil && s.imeCompose.Peek() != (tableIMEPreview{}) {
		s.imeCompose.Set(tableIMEPreview{})
	}
	if hadMarked && dismissTableNativeIME != nil {
		dismissTableNativeIME()
	}
}

// commitTableIMEOnBlur persists any already-committed segments from an in-flight
// table-level IME session when the grid loses focus before handoff, while
// discarding unconfirmed preedit text so the original cell value stays intact.
func (s *State) commitTableIMEOnBlur(opts Options) {
	if s == nil {
		return
	}
	recID := s.tableIME.recordID
	propID := s.tableIME.propID
	raw := s.tableIME.committed
	s.clearTableIME()
	if raw == "" || recID == "" || propID == "" || opts.ReadOnly || s.Store == nil || s.Editing.Peek() {
		return
	}
	db := s.Store.SchemaSnapshot()
	if db == nil {
		return
	}
	prop, idx := db.PropertyByID(propID)
	if idx < 0 {
		return
	}
	val := database.CoerceValue(*prop, database.TextValue(raw))
	if prop.Type == database.PropTitle {
		val = database.TextValue(strings.TrimSpace(raw))
	}
	affected, err := s.Store.SetCell(recID, propID, val)
	if err != nil {
		if opts.OnNotify != nil {
			opts.OnNotify(err.Error())
		}
		return
	}
	if opts.OnChanged != nil {
		opts.OnChanged(affected)
	}
}

func (s *State) isTableIMEComposing() bool {
	if s == nil {
		return false
	}
	return s.tableIME.hasMarked()
}

// SetTableFocusRecord moves the active table cell coordinates and records the
// focused record ID so the selection ring follows the same record when grouping,
// ungrouping, or sorting changes row indices.
func (s *State) SetTableFocusRecord(row, col int, recID string) {
	if s == nil {
		return
	}
	if s.FocusRow != row || s.FocusCol != col || s.FocusRecordID != recID {
		s.clearTableIME()
	}
	s.FocusRow = row
	s.FocusCol = col
	s.FocusRecordID = recID
	s.focusRowTracked = row
	s.BumpTableFocus()
}

// ReturnFocusToTable returns keyboard focus to the table grid after committing
// or cancelling an edit so arrow keys immediately navigate between cells.
// If the store revision has already advanced past the last rendered frame,
// tableFocusPending ensures the remounted table grid re-acquires focus.
func (s *State) ReturnFocusToTable() {
	if s == nil {
		return
	}
	s.BumpTableFocus()
	if s.Store != nil && s.Store.Revision() > s.renderedRevision {
		s.tableFocusPending = true
	} else {
		s.tableFocusPending = false
	}
	if s.TableHandle.Valid() {
		s.TableHandle.Focus(ui.FocusOptions{PreventScroll: true})
	}
}

// CloseCellPopoverToTable dismisses the active cell popover and returns
// keyboard focus to the table grid.
func (s *State) CloseCellPopoverToTable() {
	if s == nil {
		return
	}
	s.EditPopoverOpen.Set(false)
	s.ActivePopoverRecordID.Set("")
	s.ActivePopoverPropID.Set("")
	s.ReturnFocusToTable()
}

// Version returns the store's revision so autosave can track database changes.
func (s *State) Version() uint64 {
	if s == nil || s.Store == nil {
		return 0
	}
	return s.Store.Revision()
}

// Revision returns the store's revision.
func (s *State) Revision() uint64 { return s.Version() }

// ActiveView returns a copy of the currently active ViewConfig, or nil.
func (s *State) ActiveView() *database.ViewConfig {
	if s == nil || s.Store == nil {
		return nil
	}
	return s.activeViewFrom(s.Store.SchemaSnapshot())
}

func (s *State) activeViewFrom(db *database.Database) *database.ViewConfig {
	if s == nil || db == nil {
		return nil
	}
	if s.LocalView && s.LocalViewID.Peek() != "" {
		if v, idx := db.ViewByID(s.LocalViewID.Peek()); idx >= 0 {
			cp := v.Clone()
			return &cp
		}
	}
	if db.ActiveView != "" {
		if v, idx := db.ViewByID(db.ActiveView); idx >= 0 {
			cp := v.Clone()
			return &cp
		}
	}
	if len(db.Views) > 0 {
		cp := db.Views[0].Clone()
		return &cp
	}
	return nil
}

// ActiveViewID returns the ID of the currently active view, or "".
func (s *State) ActiveViewID() string {
	if v := s.ActiveView(); v != nil {
		return v.ID
	}
	return ""
}

// SetActiveView switches the active view tab and cancels active inline editing.
func (s *State) SetActiveView(viewID string) {
	if s == nil || s.Store == nil {
		return
	}
	s.CancelEdit()
	s.CloseToolbarPopovers()
	s.tableFocusPending = false
	s.PendingFocusRecordID = ""
	s.SetTableFocus(-1, -1)
	s.FormSubmittedTitle.Set("")
	s.calZeroWidthRetriedKey = ""
	s.Motion.drag = dbDragPreview{}
	s.Motion.settle = dbDragSettle{}
	s.Motion.suppressOverlay = false
	s.BoardDrag.reset()
	if s.LocalView {
		s.LocalViewID.Set(viewID)
		return
	}
	_ = s.Store.SetActiveView(viewID)
}

// CloseToolbarPopovers dismisses all toolbar popovers.
func (s *State) CloseToolbarPopovers() {
	s.FilterOpen.Set(false)
	s.SortOpen.Set(false)
	s.GroupOpen.Set(false)
	s.PropsOpen.Set(false)
	s.LayoutOpen.Set(false)
	s.NewViewOpen.Set(false)
	s.AddPropOpen.Set(false)
	s.ColorRulesOpen.Set(false)
	s.TemplatesOpen.Set(false)
	s.EditPropOpen.Set(false)
	s.AddingGroup.Set(false)
	s.BoardRenamingColKey.Set("")
	s.TableColMenuOpen = false
	s.TableColMenuPropID = ""
	s.TableRowMenuOpen = false
	s.TableRowMenuRecordID = ""
	s.CalendarOverflowOpen.Set(false)
	s.CalendarDetailOpen.Set(false)
	s.CalendarDetailPickerOpen.Set(false)
	s.CalendarDragActive = false
	s.TimelineDragActive = false
}

// OpenPropertyConfig opens the configuration popover for prop.
func (s *State) OpenPropertyConfig(prop database.Property) {
	s.CloseToolbarPopovers()
	s.EditPopoverOpen.Set(false)
	s.EditPropOpen.Set(true)
	s.ConfigPropID.Set(prop.ID)
	if prop.Formula != nil {
		s.EditFormulaExpr.Set(prop.Formula.Expression)
	} else {
		s.EditFormulaExpr.Set("")
	}
	s.EditRelationBackName = ""
}

// Busy reports whether the user is writing in the view, has a panel or menu of a
// record open, or is dragging something.
func (s *State) Busy() bool {
	return s.Editing.Peek() || s.EditPopoverOpen.Peek() || s.CalendarDetailOpen.Peek() || s.TableRowMenuOpen || s.tableIME.hasSession() ||
		s.CalendarDragActive || s.TimelineDragActive || s.Motion.drag.active || s.BoardDrag.grab.active
}

// FollowRecords has what the view keeps by the ID of a record go on with that
// record when it gets the ID that now returns.
func (s *State) FollowRecords(now func(id string) string) {
	for _, id := range []*string{
		&s.FocusRecordID, &s.PendingFocusRecordID, &s.TableRowMenuRecordID, &s.BoardFocusedCardID,
		&s.CalendarDetailRecordID, &s.CalendarDragRecordID, &s.TimelineDragRecordID, &s.FormLastRecordID, &s.tableIME.recordID,
	} {
		*id = now(*id)
	}
	for _, id := range []*ui.Signal[string]{s.EditRecordID, s.ActivePopoverRecordID, s.boardFocusSig} {
		id.Set(now(id.Peek()))
	}
	selected := map[string]bool{}
	for id := range s.SelectedIDs {
		selected[now(id)] = true
	}
	s.SelectedIDs = selected
	for id, at := range s.Motion.created {
		if to := now(id); to != id {
			delete(s.Motion.created, id)
			s.Motion.created[to] = at
		}
	}
}

// refuseEdit reports whether the document of recordID is read-only, after
// telling the user: no field opens whose text could not be saved.
func (s *State) refuseEdit(recordID string) bool {
	return s.Store != nil && s.Store.RefuseEdit(recordID)
}

// StartEditCell opens inline text editing for (recordID, propID). It reports
// whether that record can be edited.
func (s *State) StartEditCell(recordID, propID, initial string) bool {
	if s.refuseEdit(recordID) {
		return false
	}
	s.clearTableIME()
	s.CloseToolbarPopovers()
	s.tableFocusPending = false
	s.EditPopoverOpen.Set(false)
	s.ActivePopoverRecordID.Set("")
	s.ActivePopoverPropID.Set("")
	s.EditText = initial
	s.EditFocusPending = true
	s.EditWasFocused = false
	s.EditCaretEnd = false
	s.EditSelectAll = false
	s.EditRecordID.Set(recordID)
	s.EditPropID.Set(propID)
	s.Editing.Set(true)
	return true
}

// selectEditText selects the whole text of in, the input of the inline edit, when
// the edit names a new record: what is typed then takes the place of the name it
// was given. It reports whether it did. The view may be built again before the
// input shows, so the selection holds until the revision shown is the latest.
func (s *State) selectEditText(in *ui.TextInputElement) bool {
	if !s.EditSelectAll {
		return false
	}
	if s.Store == nil || s.Store.Revision() == s.renderedRevision {
		s.EditSelectAll = false
	}
	in.SetTextSelection(0, len([]rune(s.EditText)))
	return true
}

// OpenCellPopover opens the anchored property popover for (recordID, propID).
// It reports whether that record can be edited.
func (s *State) OpenCellPopover(rec *database.Record, prop database.Property, now time.Time) bool {
	if rec == nil || s.refuseEdit(rec.ID) {
		return false
	}
	s.clearTableIME()
	s.CloseToolbarPopovers()
	s.tableFocusPending = false
	s.Editing.Set(false)
	s.EditRecordID.Set("")
	s.EditPropID.Set("")
	s.EditWasFocused = false
	s.EditPopoverOpen.Set(true)
	s.ActivePopoverRecordID.Set(rec.ID)
	s.ActivePopoverPropID.Set(prop.ID)
	s.EditOptionQuery = ""
	s.EditListItemDraft = ""
	s.EditDateEditingEnd = false

	if prop.Type == database.PropDate {
		if now.IsZero() {
			now = time.Now()
		}
		v := rec.ValueFor(prop)
		s.EditDateStart = v.Date.Start
		s.EditDateEnd = v.Date.End
		s.EditDateHasEnd = v.Date.End != ""
		s.EditDateIncludeTime = v.Date.IncludeTime
		if t, _, ok := database.ParseDateString(v.Date.Start, now.Location()); ok {
			s.EditDateCursor = t
		} else {
			s.EditDateCursor = now
		}
	}
	return true
}

// CancelEdit aborts any active inline text edit or cell popover without saving.
func (s *State) CancelEdit() {
	s.clearTableIME()
	s.Editing.Set(false)
	s.EditRecordID.Set("")
	s.EditPropID.Set("")
	s.EditText = ""
	s.EditFocusPending = false
	s.EditWasFocused = false
	s.EditCaretEnd = false
	s.EditSelectAll = false
	s.EditPopoverOpen.Set(false)
	s.ActivePopoverRecordID.Set("")
	s.ActivePopoverPropID.Set("")
	s.EditOptionQuery = ""
	s.EditListItemDraft = ""
}

// CommitTextEdit saves the active inline text edit into Store and notifies Options.
func (s *State) CommitTextEdit(opts Options) {
	s.clearTableIME()
	if !s.Editing.Peek() || s.Store == nil {
		s.CancelEdit()
		return
	}
	recID := s.EditRecordID.Peek()
	propID := s.EditPropID.Peek()
	raw := s.EditText
	s.Editing.Set(false)
	s.EditRecordID.Set("")
	s.EditPropID.Set("")
	s.EditFocusPending = false
	s.EditWasFocused = false
	s.EditCaretEnd = false
	s.EditSelectAll = false

	db := s.Store.SchemaSnapshot()
	if db == nil {
		return
	}
	prop, idx := db.PropertyByID(propID)
	if idx < 0 {
		return
	}
	val := database.CoerceValue(*prop, database.TextValue(raw))
	if prop.Type == database.PropTitle {
		val = database.TextValue(strings.TrimSpace(raw))
	}
	affected, err := s.Store.SetCell(recID, propID, val)
	if err != nil {
		if opts.OnNotify != nil {
			opts.OnNotify(err.Error())
		}
		return
	}
	if opts.OnChanged != nil {
		opts.OnChanged(affected)
	}
}

func (s *State) selectRecord(id string, selected bool) {
	if selected == s.SelectedIDs[id] {
		return
	}
	if selected {
		s.SelectedIDs[id] = true
	} else {
		delete(s.SelectedIDs, id)
	}
	s.selectionRevision.Set(s.selectionRevision.Peek() + 1)
}

// ClearSelection clears multi-row selection.
func (s *State) ClearSelection() {
	if len(s.SelectedIDs) > 0 {
		clear(s.SelectedIDs)
		s.selectionRevision.Set(s.selectionRevision.Peek() + 1)
	}
}

// SelectedRecords returns the currently checked records in display order.
func (s *State) SelectedRecords(rows []*database.Record) []*database.Record {
	if len(s.SelectedIDs) == 0 {
		return nil
	}
	var out []*database.Record
	for _, r := range rows {
		if r != nil && s.SelectedIDs[r.ID] {
			out = append(out, r)
		}
	}
	return out
}

func (s *State) setCellAndNotify(recID, propID string, val database.Value, opts Options) bool {
	if s == nil || s.Store == nil || opts.ReadOnly {
		return false
	}
	affected, err := s.Store.SetCell(recID, propID, val)
	if err != nil {
		if opts.OnNotify != nil {
			opts.OnNotify(err.Error())
		}
		return false
	}
	if opts.OnChanged != nil {
		opts.OnChanged(affected)
	}
	return true
}

func (s *State) boardColScroll(key string) *ui.ScrollState {
	if s.boardColScrolls == nil {
		s.boardColScrolls = make(map[string]*ui.ScrollState)
	}
	sc, ok := s.boardColScrolls[key]
	if !ok {
		sc = ui.NewScrollState()
		s.boardColScrolls[key] = sc
	}
	return sc
}

// rememberWidth returns w when measured (> 0) and caches it by key so a
// same-view rebuild does not flash a hardcoded fallback width on frame 0
// before layout measures the freshly mounted container.
func (s *State) rememberWidth(key string, w float32) float32 {
	if w > 0 {
		if s.viewWidths == nil {
			s.viewWidths = make(map[string]float32)
		}
		s.viewWidths[key] = w
		return w
	}
	return s.viewWidths[key]
}

func ensureOptionColor(idx int) string {
	colors := database.OptionColors[1:] // skip "default" for new colorful tags
	return colors[idx%len(colors)]
}

func toggleStringInSlice(xs []string, item string) []string {
	if i := slices.Index(xs, item); i >= 0 {
		return slices.Delete(xs, i, i+1)
	}
	return append(xs, item)
}
