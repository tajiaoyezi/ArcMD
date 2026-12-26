package dbview

import (
	"strings"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func isDateLikePropType(pt database.PropertyType) bool {
	return pt == database.PropDate || pt == database.PropCreatedTime || pt == database.PropEditedTime
}

func isColorablePropType(pt database.PropertyType) bool {
	return pt == database.PropStatus || pt == database.PropSelect
}

func isAssigneePropType(pt database.PropertyType) bool {
	return pt == database.PropPerson || pt == database.PropMultiSelect || pt == database.PropSelect
}

func virtualDateProp(bindID string) database.Property {
	if bindID == database.PropBindCreatedTime {
		return database.Property{
			ID:   database.PropBindCreatedTime,
			Key:  database.PropBindCreatedTime,
			Name: i18n.T("创建时间"),
			Type: database.PropCreatedTime,
		}
	}
	return database.Property{
		ID:   database.PropBindEditedTime,
		Key:  database.PropBindEditedTime,
		Name: i18n.T("修改时间"),
		Type: database.PropEditedTime,
	}
}

// resolveDateBinding resolves a view's date property binding. When no explicit or
// schema date property exists, it falls back cleanly to each record's built-in
// modified time (PropBindEditedTime) so views remain usable instead of blocking.
func resolveDateBinding(db *database.Database, propID string) (prop database.Property, isBuiltin bool, explicitBuiltin bool) {
	switch propID {
	case database.PropBindEditedTime, database.PropBindCreatedTime:
		return virtualDateProp(propID), true, true
	}
	if propID != "" && db != nil {
		if p, idx := db.PropertyByID(propID); idx >= 0 && isDateLikePropType(p.Type) {
			return *p, p.Type != database.PropDate, true
		}
	}
	if dp := defaultDateProp(db); dp != nil {
		return *dp, dp.Type != database.PropDate, false
	}
	return virtualDateProp(database.PropBindEditedTime), true, false
}

func colorablePropertiesOf(db *database.Database) []database.Property {
	if db == nil {
		return nil
	}
	var out []database.Property
	for _, p := range db.Properties {
		if isColorablePropType(p.Type) {
			out = append(out, p)
		}
	}
	return out
}

func defaultColorPropID(db *database.Database) string {
	if props := colorablePropertiesOf(db); len(props) > 0 {
		for _, p := range props {
			if p.Type == database.PropStatus {
				return p.ID
			}
		}
		return props[0].ID
	}
	return ""
}

func resolveColorProp(db *database.Database, propID string) *database.Property {
	if propID == database.PropBindNone || db == nil {
		return nil
	}
	if propID != "" {
		if p, idx := db.PropertyByID(propID); idx >= 0 && isColorablePropType(p.Type) {
			return p
		}
	}
	for i := range db.Properties {
		if db.Properties[i].Type == database.PropStatus {
			return &db.Properties[i]
		}
	}
	for i := range db.Properties {
		if db.Properties[i].Type == database.PropSelect {
			return &db.Properties[i]
		}
	}
	return nil
}

func assigneePropertiesOf(db *database.Database) []database.Property {
	if db == nil {
		return nil
	}
	var out []database.Property
	for _, p := range db.Properties {
		if isAssigneePropType(p.Type) {
			out = append(out, p)
		}
	}
	return out
}

func isLikelyAssigneeName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return strings.Contains(lower, "负责") ||
		strings.Contains(lower, "成员") ||
		strings.Contains(lower, "人员") ||
		strings.Contains(lower, "assign") ||
		strings.Contains(lower, "owner") ||
		strings.Contains(lower, "member")
}

func resolveBoardAssigneeProp(db *database.Database, bcfg database.BoardViewConfig) *database.Property {
	if bcfg.AssigneePropID == database.PropBindNone || db == nil {
		return nil
	}
	if bcfg.AssigneePropID != "" {
		if p, idx := db.PropertyByID(bcfg.AssigneePropID); idx >= 0 && isAssigneePropType(p.Type) {
			return p
		}
	}
	for i := range db.Properties {
		if db.Properties[i].Type == database.PropPerson {
			return &db.Properties[i]
		}
	}
	for i := range db.Properties {
		p := db.Properties[i]
		if (p.Type == database.PropMultiSelect || p.Type == database.PropSelect) && isLikelyAssigneeName(p.Name) {
			return &db.Properties[i]
		}
	}
	return nil
}

func defaultBoardAssigneePropID(db *database.Database) string {
	if p := resolveBoardAssigneeProp(db, database.BoardViewConfig{}); p != nil {
		return p.ID
	}
	return ""
}

func extractAssigneeNames(rec *database.Record, prop *database.Property) []string {
	if rec == nil || prop == nil {
		return nil
	}
	val := rec.ValueFor(*prop)
	if val.IsEmpty() {
		return nil
	}
	var out []string
	if len(val.List) > 0 {
		for _, item := range val.List {
			if n := strings.TrimSpace(item); n != "" {
				out = append(out, n)
			}
		}
		return out
	}
	if n := strings.TrimSpace(val.Text); n != "" {
		out = append(out, n)
	}
	return out
}

func resolveBoardPriorityProp(db *database.Database, bcfg database.BoardViewConfig, cardProps []database.Property) *database.Property {
	if bcfg.PriorityPropID == database.PropBindNone || db == nil {
		return nil
	}
	if bcfg.PriorityPropID != "" {
		if p, idx := db.PropertyByID(bcfg.PriorityPropID); idx >= 0 && isColorablePropType(p.Type) {
			return p
		}
	}
	for i := range cardProps {
		if isPriorityProperty(cardProps[i]) {
			cp := cardProps[i]
			return &cp
		}
	}
	return nil
}

func defaultBoardPriorityPropID(db *database.Database) string {
	if db == nil {
		return ""
	}
	for _, p := range db.Properties {
		if isPriorityProperty(p) {
			return p.ID
		}
	}
	return ""
}

func resolveBoardDateProp(db *database.Database, bcfg database.BoardViewConfig, cardProps []database.Property) *database.Property {
	if bcfg.DatePropID == database.PropBindNone || db == nil {
		return nil
	}
	if bcfg.DatePropID == database.PropBindEditedTime || bcfg.DatePropID == database.PropBindCreatedTime {
		vp := virtualDateProp(bcfg.DatePropID)
		return &vp
	}
	if bcfg.DatePropID != "" {
		if p, idx := db.PropertyByID(bcfg.DatePropID); idx >= 0 && isDateLikePropType(p.Type) {
			return p
		}
	}
	for i := range cardProps {
		if cardProps[i].Type == database.PropDate {
			cp := cardProps[i]
			return &cp
		}
	}
	return nil
}

func resolveFeedStatusProp(db *database.Database, fcfg database.FeedViewConfig) *database.Property {
	return resolveColorProp(db, fcfg.StatusPropID)
}

func resolveFeedDateProp(db *database.Database, fcfg database.FeedViewConfig) *database.Property {
	if fcfg.DatePropID == database.PropBindNone || db == nil {
		return nil
	}
	if fcfg.DatePropID == database.PropBindEditedTime || fcfg.DatePropID == database.PropBindCreatedTime {
		vp := virtualDateProp(fcfg.DatePropID)
		return &vp
	}
	if fcfg.DatePropID != "" {
		if p, idx := db.PropertyByID(fcfg.DatePropID); idx >= 0 && isDateLikePropType(p.Type) {
			return p
		}
	}
	for i := range db.Properties {
		if db.Properties[i].Type == database.PropDate {
			return &db.Properties[i]
		}
	}
	return nil
}

func makeViewPropVisible(vc *database.ViewConfig, db *database.Database, propID string) {
	if vc == nil || propID == "" {
		return
	}
	for i := range vc.Properties {
		if vc.Properties[i].PropertyID == propID {
			vc.Properties[i].Visible = true
			return
		}
	}
	if db != nil {
		if p, idx := db.PropertyByID(propID); idx >= 0 {
			vc.Properties = append(vc.Properties, database.ViewProperty{
				PropertyID: p.ID,
				Visible:    true,
				Width:      p.Width,
				Wrap:       p.Wrap,
			})
		}
	}
}

func addDefaultDateProperty(st *State, db *database.Database, view database.ViewConfig, opts Options) {
	if st == nil || st.Store == nil || db == nil || opts.ReadOnly {
		return
	}
	key := database.UniquePropertyKey(db, "date")
	p := database.Property{
		ID:   "prop_" + database.NewID()[:8],
		Key:  key,
		Name: i18n.T("排期"),
		Type: database.PropDate,
		Date: &database.DateConfig{EndKey: key + "_end"},
	}
	if err := st.Store.AddProperty(p); err != nil {
		if opts.OnNotify != nil {
			opts.OnNotify(err.Error())
		}
		return
	}
	vc := view.Clone()
	switch vc.Type {
	case database.ViewCalendar:
		ensureCalendarConfig(&vc, db).DatePropID = p.ID
	case database.ViewTimeline:
		ensureTimelineConfig(&vc, db).StartPropID = p.ID
	case database.ViewBoard:
		ensureBoardConfig(&vc).DatePropID = p.ID
	case database.ViewFeed:
		ensureFeedConfig(&vc).DatePropID = p.ID
	}
	makeViewPropVisible(&vc, st.Store.SchemaSnapshot(), p.ID)
	saveViewAndNotify(st, vc, opts)
}

func addDefaultStatusProperty(st *State, db *database.Database, view database.ViewConfig, opts Options) {
	if st == nil || st.Store == nil || db == nil || opts.ReadOnly {
		return
	}
	key := database.UniquePropertyKey(db, "status")
	p := database.Property{
		ID:   "prop_" + database.NewID()[:8],
		Key:  key,
		Name: i18n.T("状态"),
		Type: database.PropStatus,
		Options: []database.SelectOption{
			{ID: "opt_" + database.NewID()[:6], Name: i18n.T("待处理"), Color: "gray", Group: database.StatusTodo},
			{ID: "opt_" + database.NewID()[:6], Name: i18n.T("进行中"), Color: "blue", Group: database.StatusInProgress},
			{ID: "opt_" + database.NewID()[:6], Name: i18n.T("已完成"), Color: "green", Group: database.StatusComplete},
		},
	}
	if err := st.Store.AddProperty(p); err != nil {
		if opts.OnNotify != nil {
			opts.OnNotify(err.Error())
		}
		return
	}
	vc := view.Clone()
	switch vc.Type {
	case database.ViewBoard:
		vc.Group = &database.GroupConfig{PropertyID: p.ID, StatusBy: "option"}
	case database.ViewCalendar:
		ensureCalendarConfig(&vc, db).ColorPropID = p.ID
	case database.ViewTimeline:
		ensureTimelineConfig(&vc, db).ColorPropID = p.ID
	case database.ViewFeed:
		ensureFeedConfig(&vc).StatusPropID = p.ID
	}
	makeViewPropVisible(&vc, st.Store.SchemaSnapshot(), p.ID)
	saveViewAndNotify(st, vc, opts)
}

func renderFieldBindingPill(key, slotLabel, valueLabel string, muted bool, pal Palette) ui.Element {
	btn := ui.Row().Key(key).Style(s.Height(26), s.Padding(0, 8), s.Radius(6), s.Gap(4), s.Background(pal.Paper), s.BorderWidth(1), s.BorderColor(pal.Border), s.Align(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleMenuButton).
		Label(slotLabel + ": " + valueLabel)
	btn.Style(s.Hover(s.Background(pal.RowHover)))
	valCol := pal.Text
	if muted {
		valCol = pal.TextMuted
	}
	btn.Children(func() {
		ui.Text(slotLabel+":").Style(s.FontSize(11.5), s.TextColor(pal.TextMuted), s.NoWrap(true))
		ui.Text(valueLabel).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(valCol), s.SingleLine(true))
		ui.Icon(iconChevronDown).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
	})
	return btn
}

func renderFallbackBindingBanner(key, message, actionLabel string, pal Palette, onAction func()) {
	ui.Row().Key(key).Style(s.Height(32), s.Padding(0, 14), s.Gap(8), s.Align(s.Center), s.Background(pal.AccentSoft.Alpha(0.5)), s.BorderColor(pal.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Icon(iconClock).Style(s.FontSize(12.5), s.TextColor(pal.Accent))
		ui.Text(message).Style(s.FontSize(12), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		if actionLabel != "" && onAction != nil {
			act := ui.Row().Key(key+"-act").Style(s.Height(22), s.Padding(0, 8), s.Radius(5), s.Background(pal.Paper), s.BorderWidth(1), s.BorderColor(pal.Accent.Alpha(0.35)), s.Align(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label(actionLabel)
			act.Style(s.Hover(s.Background(pal.AccentSoft)))
			act.Children(func() {
				ui.Text(actionLabel).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(pal.Accent), s.NoWrap(true))
			})
			act.OnClick(func() {
				onAction()
			})
		}
	})
}

func appendDatePropMenuItems(
	m *ui.Menu,
	db *database.Database,
	curPropID string,
	allowNone bool,
	readOnly bool,
	onSelect func(propID string),
	onAddNew func(),
) {
	if allowNone {
		m.Item(i18n.T("关闭")).Checked(curPropID == database.PropBindNone).OnClick(func() {
			onSelect(database.PropBindNone)
		})
		m.Separator()
	}
	dateProps := datePropertiesOf(db)
	for _, p := range dateProps {
		cand := p
		m.Item(cand.Name).Checked(cand.ID == curPropID).OnClick(func() {
			onSelect(cand.ID)
		})
	}
	if len(dateProps) > 0 {
		m.Separator()
	}
	m.Item(i18n.T("修改时间")).Checked(curPropID == database.PropBindEditedTime).OnClick(func() {
		onSelect(database.PropBindEditedTime)
	})
	m.Item(i18n.T("创建时间")).Checked(curPropID == database.PropBindCreatedTime).OnClick(func() {
		onSelect(database.PropBindCreatedTime)
	})
	if !readOnly && onAddNew != nil {
		m.Separator()
		m.Item("+ " + i18n.T("添加「排期」字段")).OnClick(func() {
			onAddNew()
		})
	}
}

func appendColorPropMenuItems(
	m *ui.Menu,
	db *database.Database,
	curProp *database.Property,
	explicitID string,
	noneLabel string,
	readOnly bool,
	onSelect func(propID string),
	onAddNew func(),
) {
	isNone := explicitID == database.PropBindNone || (curProp == nil && explicitID == "")
	m.Item(noneLabel).Checked(isNone).OnClick(func() {
		onSelect(database.PropBindNone)
	})
	props := colorablePropertiesOf(db)
	if len(props) > 0 {
		m.Separator()
		for _, p := range props {
			cand := p
			checked := curProp != nil && curProp.ID == cand.ID && explicitID != database.PropBindNone
			m.Item(cand.Name).Checked(checked).OnClick(func() {
				onSelect(cand.ID)
			})
		}
	}
	if !readOnly && onAddNew != nil {
		m.Separator()
		m.Item("+ " + i18n.T("新建状态列")).OnClick(func() {
			onAddNew()
		})
	}
}
