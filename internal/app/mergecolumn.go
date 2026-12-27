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
		p.columns = true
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
