package app

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/merge"
)

// columnValues is how many values of a column show where the user decides about
// it.
const columnValues = 5

// tellColumns has the places about columns that one side deleted say in words
// what they are, and what the other side wrote in them. Their lines, which are
// what the file gets, stay as they are.
func (m *mergeText) tellColumns(columns []database.DeletedColumn) {
	if len(columns) == 0 {
		return
	}
	for _, p := range m.places {
		k := 0
		if p.sides[0].gone() {
			k = 1
		}
		found := columnsIn(p.sides[k].lines, columns)
		if len(found) == 0 || !p.sides[1-k].gone() {
			continue
		}
		p.inWords = true
		kept := &p.sides[k]
		kept.blocks, kept.starts, kept.source = nil, nil, false
		p.old.blocks, p.old.starts, p.old.source = nil, nil, false
		tell := func(v *mergeVersion, prefix, text string) {
			v.add(model.NewBlock("paragraph", text), prefix+strconv.Itoa(len(v.blocks)))
		}
		for _, c := range found {
			if c.Was != nil {
				tell(&p.old, "o", columnTitle(c.Was))
			}
			for _, line := range columnLines(c) {
				tell(kept, [2]string{"a", "b"}[k], line)
			}
		}
		if len(p.old.blocks) > 0 {
			p.before = p.old
		}
		kept.marks = editor.AddedTo(p.old.blocks, kept.blocks)
	}
}

// nameKinds are what in a schema has a name of its own, by the list it is in.
var nameKinds = map[string]string{"views": "视图名称", "properties": "属性名称", "options": "选项名称"}

// tellNames has the places where both sides gave something in a database
// another name say in words what it is called.
func (m *mergeText) tellNames() {
	var whole *mergeParse
	for _, p := range m.places {
		versions := [...]*mergeVersion{&p.old, &p.sides[0], &p.sides[1]}
		var names [len(versions)]string
		ok := true
		for i, v := range versions {
			names[i] = nameIn(v.lines)
			ok = ok && (names[i] != "" || i == 0 && v.gone())
		}
		if !ok {
			continue
		}
		if whole == nil {
			parsed := m.parse(func(p *mergePlace) []string { return p.sides[0].lines }, nothingUndone)
			whole = &parsed
		}
		kind := nameKinds[listAround(whole.lines, whole.at[p.part][0])]
		if kind == "" {
			continue
		}
		p.inWords = true
		for i, v := range versions {
			v.blocks, v.starts, v.source = nil, nil, false
			if names[i] != "" {
				v.add(model.NewBlock("paragraph", fmt.Sprintf(i18n.T("%s：%s"), i18n.T(kind), names[i])), [...]string{"o", "a", "b"}[i]+"0")
			}
		}
		before := p.old.blocks
		if len(before) > 0 {
			p.before = p.old
		}
		for k := range p.sides {
			if len(p.old.blocks) == 0 {
				before = p.sides[1-k].blocks
			}
			p.sides[k].marks = editor.AddedTo(before, p.sides[k].blocks)
		}
	}
}

// nameIn is the name that lines of a schema give, "" when they are anything
// else as well.
func nameIn(lines []string) (name string) {
	if len(lines) == 1 {
		if value, ok := strings.CutPrefix(strings.TrimSpace(lines[0]), `"name": `); ok {
			_ = json.Unmarshal([]byte(strings.TrimSuffix(value, ",")), &name)
		}
	}
	return name
}

// listAround is the name of the list with the item that line at of a schema is
// a field of.
func listAround(lines []string, at int) string {
	in := len(lineIndent(lines[at]))
	for i := at - 1; i >= 0 && in > 0; i-- {
		if n := len(lineIndent(lines[i])); n < in {
			in = n
			if name, ok := strings.CutSuffix(strings.TrimSpace(lines[i]), ": ["); ok {
				return strings.Trim(name, `"`)
			}
		}
	}
	return ""
}

// askForColumns makes a place of each column where a side deleted one and the
// other side one next to it. Side by side they are one conflict, which keeps
// only the columns of one side.
func askForColumns(parts []merge.Part) []merge.Part {
	var out []merge.Part
	for _, part := range parts {
		if places := columnPlaces(part); places != nil {
			out = append(out, places...)
		} else {
			out = append(out, part)
		}
	}
	return out
}

// columnPlaces are the places for the columns of part, nil unless each side
// has some that the other one has not, and nothing else.
func columnPlaces(part merge.Part) (places []merge.Part) {
	was, ok := itemsOf(part.Base)
	if !ok || !part.Conflict || len(part.Local) == 0 || len(part.Remote) == 0 {
		return nil
	}
	var has [2]map[string][]string
	for k, lines := range [2][]string{part.Local, part.Remote} {
		items, ok := itemsOf(lines)
		if !ok {
			return nil
		}
		has[k] = map[string][]string{}
		for _, item := range items {
			if itemField(item, "key") == "" {
				return nil // it is a record or a view
			}
			has[k][itemField(item, "id")] = item
		}
	}
	var local, remote []string
	for _, item := range was {
		id := itemField(item, "id")
		p := merge.Part{Conflict: true, Base: item, Local: has[0][id], Remote: has[1][id]}
		if p.Local != nil && p.Remote != nil {
			return nil
		}
		if p.Local != nil || p.Remote != nil {
			places = append(places, p)
			local, remote = append(local, p.Local...), append(remote, p.Remote...)
		}
	}
	if !slices.Equal(local, part.Local) || !slices.Equal(remote, part.Remote) {
		return nil // a side has one that is new, or has them in another order
	}
	return places
}

// columnsIn are those of columns that lines of a schema are, nil when they are
// anything else as well.
func columnsIn(lines []string, columns []database.DeletedColumn) (found []database.DeletedColumn) {
	items, ok := itemsOf(lines)
	if !ok {
		return nil
	}
	for _, item := range items {
		id := itemField(item, "id")
		i := slices.IndexFunc(columns, func(c database.DeletedColumn) bool { return c.Kept.ID == id })
		if i < 0 {
			return nil
		}
		found = append(found, columns[i])
	}
	return found
}

// itemField is a text of an item of a schema, "" when it has none of that name.
func itemField(item []string, field string) (text string) {
	for _, l := range item {
		if value, ok := strings.CutPrefix(l, lineIndent(item[0])+"  "+strconv.Quote(field)+": "); ok {
			_ = json.Unmarshal([]byte(strings.TrimSuffix(value, ",")), &text)
		}
	}
	return text
}

func columnTitle(p *database.Property) string {
	return p.Name + " · " + dbview.PropertyTypeLabel(p.Type)
}

func columnLines(c database.DeletedColumn) []string {
	lines := []string{columnTitle(c.Kept)}
	for i, w := range c.Written {
		if i == columnValues {
			lines = append(lines, fmt.Sprintf(i18n.T("还有 %d 条"), len(c.Written)-i))
			break
		}
		value := cmp.Or(w.Value, i18n.T("（空）"))
		if c.Kept.Type == database.PropCheckbox {
			value = i18n.T("未勾选")
			if w.Value == "[x]" {
				value = i18n.T("已勾选")
			}
		}
		lines = append(lines, fmt.Sprintf(i18n.T("%s：%s"), cmp.Or(w.Record, i18n.T("未命名")), value))
	}
	return lines
}
