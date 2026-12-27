package database

import (
	"cmp"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// MergeTexts returns three versions of a database file as they are merged.
// They differ only in what is left for the user to decide, and what one side
// changed is in all of them. Columns, views and records are told apart by
// their ids for that, as many of their lines are the same. What stands above
// the schema and the table are made from it, so they are alike too, and the
// icon and the cover, which are read back, are left out. Records that both
// sides gave the same number have different ones.
// base is empty where the two sides have no version in common. Then what only
// one of them has is in that one alone: it may have been added there, or
// deleted on the other side.
// Without ok they cannot be put together, and one of them has to be taken whole.
//
// Each line of a schema that ends something has a comma, whether anything
// follows or not, so that a part can be taken or left out without a change to
// the one before it. A value and a filter stand on one line each, as half of one
// and half of another make neither. MergedText puts that right in what comes of
// them.
func MergeTexts(base, local, remote string) (_, _, _ string, ok bool) {
	was, err := DecodeDatabaseMarkdown(base)
	if err != nil {
		base, was = "", &Database{}
	}
	here, err := DecodeDatabaseMarkdown(local)
	if err != nil {
		return "", local, remote, false
	}
	there, err := DecodeDatabaseMarkdown(remote)
	if err != nil {
		return "", local, remote, false
	}
	apart := base == ""
	if here.Source.Type != SourceInline || there.Source.Type != SourceInline {
		// The records are files, which have their values by the keys.
		here, there, ok = joinColumns(was, here, there, local, remote)
		if !ok {
			return "", local, remote, false
		}
	} else {
		giveKeys(was, here, there)
	}
	if apart && !fit(here, there) {
		return "", local, remote, false
	}
	said := [3]string{was.Description, here.Description, there.Description}
	numbers := [3]map[numbered]string{numbersIn(was), numbersIn(here), numbersIn(there)}
	if !apart {
		keepColumns(was, here, there, base, local, remote)
	}
	merger{apart: apart}.databases(was, here, there)
	renumber([3]*Database{was, here, there}, numbers)
	texts := [3]string{base, local, remote}
	for i, db := range []*Database{was, here, there} {
		if texts[i] == "" {
			continue
		}
		schema, err := encodeSchema(db)
		if err != nil || i > 0 && db.Validate() != nil {
			return "", local, remote, false
		}
		text := withDescription(withHeading(texts[i], here.Title), said[i], here.Description)
		texts[i] = withSchema(withPage(text, &Database{}), withCommas(oneLineValues(schema), true))
	}
	return withSpanOf(texts[0], local, snapshotSpan), texts[1], withSpanOf(texts[2], local, snapshotSpan), true
}

// joinColumns makes one column of two that the sides added alike: the files of
// the records have the values of both by the same key. It has the first of the
// two ids, so it does not matter which device merges. Without ok they are two
// different columns, and the values of one would stand in the other.
func joinColumns(was, here, there *Database, local, remote string) (_, _ *Database, ok bool) {
	plain := []PropertyType{PropText, PropNumber, PropSelect, PropMultiSelect, PropStatus, PropDate, PropCheckbox, PropURL, PropEmail, PropPhone, PropFiles, PropPerson}
	added := func(p Property) bool {
		had, _ := was.PropertyByID(p.ID)
		return had == nil
	}
	for _, p := range here.Properties {
		for _, q := range there.Properties {
			if p.Key != q.Key || p.ID == q.ID || !added(p) || !added(q) {
				continue
			}
			if p.Name != q.Name || p.Type != q.Type || !slices.Contains(plain, p.Type) {
				return nil, nil, false
			}
			as := func(text, id, to string) string {
				before, schema, _ := strings.Cut(text, schemaStartMarker)
				return before + schemaStartMarker + strings.ReplaceAll(schema, strconv.Quote(id), strconv.Quote(to))
			}
			if p.ID < q.ID {
				remote = as(remote, q.ID, p.ID)
			} else {
				local = as(local, p.ID, q.ID)
			}
		}
	}
	here, err := DecodeDatabaseMarkdown(local)
	if err != nil {
		return nil, nil, false
	}
	there, err = DecodeDatabaseMarkdown(remote)
	return here, there, err == nil
}

// giveKeys gives a column another key that has the one of a column of the other
// side, which both of them made from the same name. The one that both began with
// keeps it, and else the one with the first id, so it does not matter which
// device merges. The new key has a part of the id: when three devices do this,
// each of them comes to the same one, and no other column has it.
func giveKeys(was, here, there *Database) {
	of := map[string]string{} // the column that has a key
	for _, p := range was.Properties {
		key := p.Key
		for _, db := range []*Database{there, here} {
			if in, _ := db.PropertyByID(p.ID); in != nil && in.Key != p.Key {
				key = in.Key
			}
		}
		of[key] = p.ID
	}
	added := slices.DeleteFunc(slices.Concat(here.Properties, there.Properties), func(p Property) bool {
		had, _ := was.PropertyByID(p.ID)
		return had != nil
	})
	slices.SortStableFunc(added, func(a, b Property) int { return strings.Compare(a.ID, b.ID) })
	for _, p := range added {
		key := p.Key
		own := strings.TrimPrefix(p.ID, "prop_")
		for n := min(4, len(own)); ; n++ {
			if id, taken := of[key]; !taken || id == p.ID {
				break
			}
			key = p.Key + "_" + own[:min(n, len(own))]
			if n > len(own) {
				key += strings.Repeat("_", n-len(own))
			}
		}
		of[key] = p.ID
		for _, db := range []*Database{here, there} {
			if in, _ := db.PropertyByID(p.ID); in != nil && in.Key == p.Key {
				in.Key = key
			}
		}
	}
}

// keepColumns leaves a column to the user that one side deleted, when the other
// one wrote values in it. All three versions have its values, and what the views
// say about it, as the side that kept it has them: that goes with the column
// when it is left out. Where the records are files, the table in the database
// file tells what was written.
func keepColumns(was, here, there *Database, base, local, remote string) {
	for side, text := range []string{remote, local} {
		without, with := here, there
		if side == 1 {
			without, with = there, here
		}
		for i := range was.Properties {
			p := &was.Properties[i]
			gone, _ := without.PropertyByID(p.ID)
			kept, _ := with.PropertyByID(p.ID)
			if gone != nil || kept == nil {
				continue
			}
			before, now := propsOf(was), propsOf(with)
			if reflect.DeepEqual(*p, *kept) {
				if p.Type == PropUniqueID || !slices.ContainsFunc(slices.Collect(maps.Keys(now)), func(item string) bool {
					value := now[item][p.ID]
					return !value.IsEmpty() && !reflect.DeepEqual(value, before[item][p.ID])
				}) && !(with.Source.Type != SourceInline && writtenInTable(base, text, with, *p)) {
					continue
				}
				p.Width = kept.Width + 1 // it counts as changed
			}
			for _, db := range []*Database{without, was} {
				for item, props := range propsOf(db) {
					value, ok := now[item][p.ID]
					if now[item] == nil {
						value, ok = before[item][p.ID]
					}
					if ok {
						props[p.ID] = value.Clone()
					} else {
						delete(props, p.ID)
					}
				}
				for _, v := range with.Views {
					in, _ := db.ViewByID(v.ID)
					at := slices.IndexFunc(v.Properties, func(p ViewProperty) bool { return p.PropertyID == kept.ID })
					if in == nil || at < 0 {
						continue
					}
					in.Properties = slices.DeleteFunc(in.Properties, func(p ViewProperty) bool { return p.PropertyID == kept.ID })
					in.Properties = slices.Insert(in.Properties, min(at, len(in.Properties)), v.Properties[at])
				}
			}
		}
	}
}

// writtenInTable reports whether the table in the file of db has a value in the
// column p that the one in base does not have.
func writtenInTable(base, text string, db *Database, p Property) bool {
	before := map[string]string{} // by the records
	for _, cell := range tableColumn(base, db, p) {
		before[cell.Record] = cell.Value
	}
	return slices.ContainsFunc(tableColumn(text, db, p), func(cell WrittenValue) bool {
		return cell.Value != "" && cell.Value != "[ ]" && cell.Value != before[cell.Record] && strings.Trim(cell.Value, "-") != ""
	})
}

// tableColumn are the cells of the column p of db in the table of text, its
// file, each with the one that has the title of its record.
func tableColumn(text string, db *Database, p Property) []WrittenValue {
	title := db.TitleProperty()
	if title == nil {
		return nil
	}
	head := func(p Property) string { return " " + strings.ReplaceAll(escapeGFMCell(p.Name), `\|`, "\x00") + " " }
	var out []WrittenValue
	record, column := -1, -1
	for line := range strings.Lines(SnapshotMarkdown(text)) {
		cells := strings.Split(strings.ReplaceAll(strings.TrimSpace(line), `\|`, "\x00"), "|")
		if record < 0 {
			if record, column = slices.Index(cells, head(*title)), slices.Index(cells, head(p)); record < 0 || column < 0 {
				break
			}
			continue
		}
		if record < len(cells) && column < len(cells) && cells[record] != " --- " {
			out = append(out, WrittenValue{cells[record], strings.TrimSpace(cells[column])})
		}
	}
	return out
}

// DeletedColumn is a column that only one of two sides still has.
type DeletedColumn struct {
	Was     *Property // as both sides began with it, nil when that is not known
	Kept    *Property // as the side that has it does
	Written []WrittenValue
}

// WrittenValue is what a side wrote in a column for a record, both as they are
// read. It is "" where the side took a value out.
type WrittenValue struct{ Record, Value string }

// DeletedColumns are the columns that one side deleted and the other one did
// not, with what that wrote in them since. MergeTexts leaves such a column to
// the user, but what it returns no longer tells what was written.
func DeletedColumns(base, local, remote string) []DeletedColumn {
	was, err := DecodeDatabaseMarkdown(base)
	if err != nil {
		base, was = "", &Database{}
	}
	here, err := DecodeDatabaseMarkdown(local)
	if err != nil {
		return nil
	}
	there, err := DecodeDatabaseMarkdown(remote)
	if err != nil {
		return nil
	}
	var out []DeletedColumn
	for side, text := range []string{local, remote} {
		with, without := here, there
		if side == 1 {
			with, without = there, here
		}
		for i := range with.Properties {
			kept := &with.Properties[i]
			had, _ := was.PropertyByID(kept.ID)
			if in, _ := without.PropertyByID(kept.ID); in != nil || had == nil && base != "" {
				continue
			}
			c := DeletedColumn{Was: had, Kept: kept}
			if with.Source.Type == SourceInline {
				c.Written = writtenValues(was, with, *kept)
			} else {
				c.Written = writtenCells(base, text, was, with, had, *kept)
			}
			out = append(out, c)
		}
	}
	return out
}

// writtenValues are the values of the column p that the records and the
// templates of with have and those of was do not.
func writtenValues(was, with *Database, p Property) (out []WrittenValue) {
	before, now := propsOf(was), propsOf(with)
	add := func(item, name string) {
		old, value := before[item][p.ID], now[item][p.ID]
		if old.IsEmpty() && value.IsEmpty() || reflect.DeepEqual(old, value) {
			return
		}
		out = append(out, WrittenValue{name, strings.ReplaceAll(FormatValue(p, value), "\n", " ")})
	}
	for _, r := range with.InlineRows {
		if r != nil {
			add("record "+r.ID, r.Title)
		}
	}
	for _, t := range with.Templates {
		add("template "+t.ID, t.Name)
	}
	return out
}

// writtenCells is writtenValues for records that are files, by the tables in
// the two versions of the database file.
func writtenCells(base, text string, was, with *Database, had *Property, p Property) (out []WrittenValue) {
	empty := func(value string) bool { return value == "" || value == "[ ]" }
	before := map[string]string{}
	if had != nil {
		for _, cell := range tableColumn(base, was, *had) {
			before[cell.Record] = cell.Value
		}
	}
	read := strings.NewReplacer("\x00", "|", "<br>", " ")
	for _, cell := range tableColumn(text, with, p) {
		old := before[cell.Record]
		if old == cell.Value || empty(old) && empty(cell.Value) {
			continue
		}
		name := strings.TrimSpace(cell.Record)
		if at := strings.LastIndex(name, "]("); at > 0 { // it leads to the file
			name = name[1:at]
		}
		out = append(out, WrittenValue{read.Replace(name), read.Replace(cell.Value)})
	}
	return out
}

// propsOf are the values of the records and of the templates in db.
func propsOf(db *Database) map[string]map[string]Value {
	out := map[string]map[string]Value{}
	for _, r := range db.InlineRows {
		if r != nil {
			if r.Props == nil {
				r.Props = map[string]Value{}
			}
			out["record "+r.ID] = r.Props
		}
	}
	for i := range db.Templates {
		if db.Templates[i].Props == nil {
			db.Templates[i].Props = map[string]Value{}
		}
		out["template "+db.Templates[i].ID] = db.Templates[i].Props
	}
	return out
}

// numbered is a record and a column of numbers.
type numbered struct{ record, column string }

// numbersIn are the numbers of the records in db.
func numbersIn(db *Database) map[numbered]string {
	out := map[numbered]string{}
	for _, p := range db.Properties {
		for _, r := range db.InlineRows {
			if p.Type == PropUniqueID && r != nil {
				out[numbered{r.ID, p.ID}] = r.Props[p.ID].Text
			}
		}
	}
	return out
}

// renumber gives records new numbers that have the same one only since they
// were merged, as each side gave the next number to what it added. before are
// the numbers that the versions had. A record that both sides began with keeps
// its number, and else the one that was made first, so it does not matter which
// device merges.
func renumber(dbs [3]*Database, before [3]map[numbered]string) {
	rows := map[string][]*Record{} // as the versions have them
	for _, db := range dbs {
		for _, r := range db.InlineRows {
			if r != nil {
				rows[r.ID] = append(rows[r.ID], r)
			}
		}
	}
	ids := slices.Collect(maps.Keys(rows))
	for _, p := range slices.Concat(dbs[1].Properties, dbs[2].Properties) {
		if p.Type != PropUniqueID || p.UniqueID == nil {
			continue
		}
		began := func(id string) int { return min(len(before[0][numbered{id, p.ID}]), 1) }
		slices.SortFunc(ids, func(a, b string) int {
			return cmp.Or(began(b)-began(a), rows[a][0].CreatedAt.Compare(rows[b][0].CreatedAt), strings.Compare(a, b))
		})
		// Numbers that one side had twice itself, as an import may have them, stay.
		had := func(a, b, no string) bool {
			return slices.ContainsFunc(before[:], func(in map[numbered]string) bool {
				return in[numbered{a, p.ID}] == no && in[numbered{b, p.ID}] == no
			})
		}
		numbers, next := apart(ids, *p.UniqueID, func(id string) string { return rows[id][len(rows[id])-1].Props[p.ID].Text }, had, func() map[string]bool {
			taken := map[string]bool{}
			for _, id := range ids {
				for _, r := range rows[id] {
					taken[r.Props[p.ID].Text] = true
				}
			}
			return taken
		})
		for id, no := range numbers {
			for _, r := range rows[id] {
				if r.Props[p.ID].Text != "" {
					r.Props[p.ID] = TextValue(no)
				}
			}
		}
		for _, db := range dbs {
			if in, _ := db.PropertyByID(p.ID); next > 0 && in != nil && in.UniqueID != nil {
				in.UniqueID.Next = next
			}
		}
	}
}

// fit reports whether there is a database with all that a and b have, as the
// user may want.
func fit(a, b *Database) bool {
	a, b = a.Clone(), b.Clone()
	merger{}.databases(&Database{}, a, b)
	return a.Validate() == nil && b.Validate() == nil
}

// MergedText returns the file for text, which was put together from the lines
// of local and remote as MergeTexts returned them. What belongs to a column
// that was left out goes with it, as it does when the user deletes one.
func MergedText(text, local, remote string) string {
	text, db := readMerged(text)
	if db == nil {
		return text
	}
	for i, side := range []string{local, remote} {
		_, had := readMerged(side)
		if had == nil {
			continue
		}
		if i == 0 {
			text = withDescription(text, had.Description, db.Description)
		}
		for _, p := range had.Properties {
			if kept, _ := db.PropertyByID(p.ID); kept != nil {
				continue
			}
			for i := range db.Views {
				pruneDeletedPropertyFromView(&db.Views[i], p.ID)
			}
			for i := range db.Templates {
				delete(db.Templates[i].Props, p.ID)
			}
			for _, r := range db.InlineRows {
				if r != nil {
					delete(r.Props, p.ID)
				}
			}
		}
	}
	if schema, err := encodeSchema(db); err == nil {
		text = withPage(withHeading(withSchema(text, schema), db.Title), db)
	}
	return text
}

// readMerged returns text, the lines of which are from MergeTexts, as a file,
// and the database in it if there is one.
func readMerged(text string) (string, *Database) {
	_, rest, _ := strings.Cut(text, schemaStartMarker)
	schema, _, _ := strings.Cut(rest, schemaEndMarker)
	text = withSchema(text, withCommas(strings.TrimSpace(schema), false))
	db, _ := DecodeDatabaseMarkdown(text)
	return text, db
}

// withSchema returns text, a database file, with another schema.
func withSchema(text, schema string) string {
	before, rest, _ := strings.Cut(text, schemaStartMarker)
	_, after, found := strings.Cut(rest, schemaEndMarker)
	if !found {
		return text
	}
	_, _, _, le := SplitFrontmatter(text)
	return before + schemaStartMarker + le + strings.ReplaceAll(schema, "\n", le) + le + schemaEndMarker + after
}

// withCommas returns schema, which has a value or a bracket on each line that is
// not empty, with a comma wherever something follows, or with all wherever
// something ends.
func withCommas(schema string, all bool) string {
	lines := slices.DeleteFunc(strings.Split(schema, "\n"), func(l string) bool { return strings.TrimSpace(l) == "" })
	for i := range len(lines) - 1 {
		line := strings.TrimRight(lines[i], ", \t\r")
		next := strings.TrimSpace(lines[i+1])
		if ends := strings.HasPrefix(next, "}") || strings.HasPrefix(next, "]"); !strings.HasSuffix(line, "{") && !strings.HasSuffix(line, "[") && (all || !ends) {
			line += ","
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// oneLineValues returns schema with each value of a record, a template or a
// form, and each filter, on a line of its own.
func oneLineValues(schema string) string {
	var out []string
	in, value := "", "" // how far in the values stand, and how the one that has begun ends
	for line := range strings.SplitSeq(schema, "\n") {
		text := strings.TrimLeft(line, " ")
		indent := line[:len(line)-len(text)]
		switch {
		case value != "":
			out[len(out)-1] += text
			if strings.HasPrefix(line, value) {
				value = ""
			} else if strings.HasSuffix(text, ",") {
				out[len(out)-1] += " "
			}
			continue
		case in != "" && len(indent) < len(in):
			in = ""
		case in == "" && text == `"props": {`:
			in = indent + "  "
		case strings.HasSuffix(text, ": {") && (in != "" || text == `"filter": {` || text == `"default": {`):
			value = indent + "}"
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// withDescription returns text with now between its heading and its schema,
// where was stands there as EncodeDatabaseMarkdown writes it. Anything else
// was written there by hand and stays.
func withDescription(text, was, now string) string {
	_, body, _, le := SplitFrontmatter(text)
	at, title := findFirstH1Line(body)
	schema := strings.Index(body, schemaStartMarker)
	if title == "" || schema < 0 {
		return text
	}
	from := 0
	for range at + 1 {
		from += strings.Index(body[from:], "\n") + 1
	}
	plain := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
	if from > schema || plain(body[from:schema]) != plain(was) {
		return text
	}
	between := "\n"
	if now = plain(now); now != "" {
		between += now + "\n\n"
	}
	return strings.TrimSuffix(text, body) + body[:from] + strings.ReplaceAll(between, "\n", le) + body[schema:]
}

// merger makes what is decided alike in three versions of a database.
type merger struct {
	apart bool // what only one side has stays there
	fresh bool // both sides made this part, so base does not tell what changed
	// The columns that only one side has then. What belongs to one is nothing
	// to ask about, as it goes with it.
	columns map[string]bool
}

func (m merger) databases(base, local, remote *Database) {
	if m.apart {
		m.columns = map[string]bool{}
		for _, p := range slices.Concat(local.Properties, remote.Properties) {
			here, _ := local.PropertyByID(p.ID)
			there, _ := remote.PropertyByID(p.ID)
			m.columns[p.ID] = here == nil || there == nil
		}
	}
	open := local.ActiveView
	m.values(reflect.ValueOf(base).Elem(), reflect.ValueOf(local).Elem(), reflect.ValueOf(remote).Elem())

	// Which view is open is nothing to ask about, but it has to be one that is
	// there whatever the user decides.
	views := []string{local.ActiveView, open}
	for _, v := range local.Views {
		views = append(views, v.ID)
	}
	open = ""
	for _, id := range views {
		here, _ := local.ViewByID(id)
		there, _ := remote.ViewByID(id)
		if here != nil && there != nil {
			open = id
			break
		}
	}
	base.ActiveView, local.ActiveView, remote.ActiveView = open, open, open
}

// values makes a part of a database alike in the three versions where that is
// decided: one side changed it, or both did in the same way.
func (m merger) values(base, local, remote reflect.Value) {
	known := !m.apart && !m.fresh
	switch {
	case sameValue(local, remote):
		base.Set(local)
	case known && sameValue(base, local):
		base.Set(remote)
		local.Set(remote)
	case known && sameValue(base, remote):
		base.Set(local)
		remote.Set(local)
	default:
		m.parts(base, local, remote)
	}
}

// made merges a part that both sides made, and reports whether they are alike
// then. A setting that only one of them has is off on the other, which the user
// may have wanted as well, so it is left to them.
func (m merger) made(local, remote reflect.Value) bool {
	m.fresh = true
	m.values(reflect.New(local.Type()).Elem(), local, remote)
	return sameValue(local, remote)
}

func sameValue(a, b reflect.Value) bool { return reflect.DeepEqual(a.Interface(), b.Interface()) }

// parts looks into what is not decided as a whole.
func (m merger) parts(base, local, remote reflect.Value) {
	switch local.Kind() {
	case reflect.Pointer:
		switch {
		case local.IsNil() || remote.IsNil():
		case !base.IsNil():
			m.values(base.Elem(), local.Elem(), remote.Elem())
		case m.made(local.Elem(), remote.Elem()):
			base.Set(local)
		}
	case reflect.Struct:
		m.fields(base, local, remote)
	case reflect.Map:
		m.maps(base, local, remote)
	case reflect.Slice:
		if local.Type().Elem().Kind() != reflect.String {
			m.lists(base, local, remote)
			return
		}
		order := reflect.ValueOf(mergeOrders(base.Interface().([]string), local.Interface().([]string), remote.Interface().([]string)))
		base.Set(order)
		local.Set(order)
		remote.Set(order)
	}
}

func (m merger) fields(base, local, remote reflect.Value) {
	switch here := local.Interface().(type) {
	case Value, FilterGroup: // a part of it means nothing without the others
		return
	case GroupConfig: // all of it is about the column
		was, there := base.Interface().(GroupConfig), remote.Interface().(GroupConfig)
		switch known := !m.apart && !m.fresh; {
		case known && here.PropertyID == was.PropertyID && there.PropertyID != was.PropertyID:
			base.Set(remote)
			local.Set(remote)
			return
		case known && there.PropertyID == was.PropertyID && here.PropertyID != was.PropertyID:
			base.Set(local)
			remote.Set(local)
			return
		case here.PropertyID != there.PropertyID:
			return
		case known && here.PropertyID != was.PropertyID:
			if m.made(local, remote) {
				base.Set(local)
			}
			return
		}
	case time.Time:
		if there := remote.Interface().(time.Time); there.After(here) {
			local.Set(remote)
		}
		base.Set(local)
		remote.Set(local)
		return
	}
	for i := range local.NumField() {
		b, l, r := base.Field(i), local.Field(i), remote.Field(i)
		name := local.Type().Field(i).Name
		if m.apart && (name == "Tags" || name == "TagFilter" || name == "TableProps") {
			continue // one that only one side has may have been taken out on the other
		}
		m.values(b, l, r)
		switch name {
		case "Width": // of a column, which suits the screen it was set on
			b.Set(l)
			r.Set(l)
		case "Next": // the number the next record gets
			l.SetInt(max(l.Int(), r.Int()))
			b.Set(l)
			r.Set(l)
		}
	}
}

func (m merger) maps(base, local, remote reflect.Value) {
	for _, in := range []reflect.Value{base, local, remote} {
		if in.IsNil() {
			in.Set(reflect.MakeMap(in.Type()))
		}
	}
	same := func(a, b reflect.Value) bool {
		return a.IsValid() == b.IsValid() && (!a.IsValid() || sameValue(a, b))
	}
	for _, key := range slices.Concat(base.MapKeys(), local.MapKeys(), remote.MapKeys()) {
		was, here, there := base.MapIndex(key), local.MapIndex(key), remote.MapIndex(key)
		switch {
		case same(here, there):
			base.SetMapIndex(key, here)
		case m.apart && !m.columns[key.String()]:
		case same(was, here):
			base.SetMapIndex(key, there)
			local.SetMapIndex(key, there)
		case same(was, there):
			base.SetMapIndex(key, here)
			remote.SetMapIndex(key, here)
		}
	}
}

// itemID is what tells an item of a list from the others, "" for what has no
// name of its own.
func itemID(item reflect.Value) string {
	item = reflect.Indirect(item)
	if item.Kind() == reflect.Struct {
		for _, name := range []string{"ID", "PropertyID"} {
			if id := item.FieldByName(name); id.IsValid() {
				return id.String()
			}
		}
	}
	return ""
}

// lists merges two lists item by item. An item that one side deleted and the
// other one changed is left to the user.
func (m merger) lists(base, local, remote reflect.Value) {
	lists := [3]reflect.Value{base, local, remote}
	items := map[string]*[3]reflect.Value{}
	var ids [3][]string
	for k, list := range lists {
		for i := range list.Len() {
			item := list.Index(i)
			id := itemID(item)
			at := items[id]
			if at == nil {
				at = &[3]reflect.Value{}
				items[id] = at
			}
			if id == "" || at[k].IsValid() {
				return // the items cannot be told apart
			}
			at[k] = item
			ids[k] = append(ids[k], id)
		}
	}
	// added puts what one side added into the others.
	added := func(id string, item reflect.Value) {
		if !m.apart || m.columns[id] && reflect.Indirect(item).FieldByName("PropertyID").IsValid() {
			*items[id] = [3]reflect.Value{item, item, item}
		}
	}
	for _, id := range ids[1] {
		switch at := items[id]; {
		case at[0].IsValid() && at[2].IsValid():
			m.values(at[0], at[1], at[2])
		case at[2].IsValid():
			if m.made(at[1], at[2]) {
				at[0] = at[1]
			}
		case !at[0].IsValid():
			added(id, at[1])
		}
	}
	for _, id := range ids[2] {
		if at := items[id]; !at[0].IsValid() && !at[1].IsValid() {
			added(id, at[2])
		}
	}
	for _, id := range ids[0] {
		at := items[id]
		for k := 1; k < 3; k++ {
			if kept := at[3-k]; !at[k].IsValid() && kept.IsValid() && !sameValue(at[0], kept) {
				ids[k] = putAfter(ids[k], id, ids[0])
			}
		}
	}
	order := mergeOrders(ids[0], ids[1], ids[2])
	for k, list := range lists {
		merged := reflect.MakeSlice(list.Type(), 0, len(order))
		for _, id := range order {
			if item := items[id][k]; item.IsValid() {
				merged = reflect.Append(merged, item)
			}
		}
		list.Set(merged)
	}
}

// putAfter returns ids with id where like has it: after the one before it
// there.
func putAfter(ids []string, id string, like []string) []string {
	for i := slices.Index(like, id) - 1; i >= 0; i-- {
		if at := slices.Index(ids, like[i]); at >= 0 {
			return slices.Insert(ids, at+1, id)
		}
	}
	return slices.Insert(ids, 0, id)
}

// mergeOrders puts what two versions of a list have in one order: as the side
// has it that moved some, with those the other one added, and without those it
// deleted. Where both moved some, each stands where it was moved to, and what
// both moved stands where local has it.
func mergeOrders(base, local, remote []string) []string {
	set := func(ids []string) map[string]bool {
		in := make(map[string]bool, len(ids))
		for _, id := range ids {
			in[id] = true
		}
		return in
	}
	base, local, remote = onlyOnce(base), onlyOnce(local), onlyOnce(remote)
	inBase, inLocal, inRemote := set(base), set(local), set(remote)
	common := func(ids []string, other map[string]bool) []string {
		return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !other[id] })
	}
	order, other, inOrder, inOther := local, remote, inLocal, inRemote
	switch {
	case slices.Equal(common(local, inRemote), common(remote, inLocal)):
	case slices.Equal(common(remote, inBase), common(base, inRemote)):
	case slices.Equal(common(local, inBase), common(base, inLocal)):
		order, other, inOrder, inOther = remote, local, inRemote, inLocal
	default:
		mine := moved(base, common(local, inBase))
		order = slices.Clone(local)
		theirs := moved(base, common(remote, inBase))
		for _, id := range common(remote, inLocal) {
			if theirs[id] && !mine[id] {
				at := slices.Index(order, id)
				order = putAfter(slices.Delete(order, at, at+1), id, remote)
			}
		}
	}
	// An empty string is one of them as well: rows without a value are a group.
	var next []string
	added := map[string][]string{} // by the one before
	before, any := "", false
	for _, id := range other {
		switch {
		case inOrder[id]:
			before, any = id, true
		case inBase[id]:
		case any:
			added[before] = append(added[before], id)
		default:
			next = append(next, id)
		}
	}
	var out []string
	for _, id := range order {
		if inOther[id] {
			out = append(out, next...)
			next = added[id]
		} else if inBase[id] {
			continue
		}
		out = append(out, id)
	}
	return append(out, next...)
}

func onlyOnce(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool {
		again := seen[id]
		seen[id] = true
		return again
	})
}

// moved are those of ids, which base has too, that do not stand as they do
// there: all but the most that are still in the same order.
func moved(base, ids []string) map[string]bool {
	at := make(map[string]int, len(base))
	for i, id := range base {
		at[id] = i
	}
	out := make(map[string]bool, len(ids))
	var last []int // the last one of the best run of each length
	before := make([]int, len(ids))
	for i, id := range ids {
		out[id] = true
		n, _ := slices.BinarySearchFunc(last, at[id], func(j, pos int) int { return cmp.Compare(at[ids[j]], pos) })
		before[i] = -1
		if n > 0 {
			before[i] = last[n-1]
		}
		if n == len(last) {
			last = append(last, i)
		} else {
			last[n] = i
		}
	}
	if len(last) > 0 {
		for i := last[len(last)-1]; i >= 0; i = before[i] {
			delete(out, ids[i])
		}
	}
	return out
}
