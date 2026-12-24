package database

import (
	"cmp"
	"reflect"
	"slices"
	"strings"
	"time"
)

// MergeTexts returns three versions of a database file as they are merged.
// They differ only in what is left for the user to decide, and what one side
// changed is in all of them. Columns, views and records are told apart by
// their ids for that, as many of their lines are the same. The heading and the
// table are made from the rest and never read back, so they are alike too.
// base is empty where the two sides have no version in common. Without ok they
// cannot be put together, and one of them has to be taken whole.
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
	mergeDatabases(was, here, there)
	texts := [3]string{base, local, remote}
	for i, db := range []*Database{was, here, there} {
		if texts[i] == "" {
			continue
		}
		schema, err := encodeSchema(db)
		if err != nil || i > 0 && db.Validate() != nil {
			return "", local, remote, false
		}
		from := strings.Index(texts[i], schemaStartMarker) + len(schemaStartMarker)
		size := strings.Index(texts[i][from:], schemaEndMarker)
		texts[i] = withHeading(texts[i][:from]+"\n"+schema+"\n"+texts[i][from+size:], here.Title)
	}
	return withSnapshotOf(texts[0], local), texts[1], withSnapshotOf(texts[2], local), true
}

// withHeading returns text with title in its first heading.
func withHeading(text, title string) string {
	_, body, _, _ := SplitFrontmatter(text)
	at, was := findFirstH1Line(body)
	if was == "" || was == title || title == "" {
		return text
	}
	lines := strings.Split(body, "\n")
	lines[at] = "# " + title
	return strings.TrimSuffix(text, body) + strings.Join(lines, "\n")
}

// mergeDatabases makes what is decided alike in the three versions.
func mergeDatabases(base, local, remote *Database) {
	open := local.ActiveView
	mergeValues(reflect.ValueOf(base).Elem(), reflect.ValueOf(local).Elem(), reflect.ValueOf(remote).Elem())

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

// mergeValues makes a part of a database alike in the three versions where
// that is decided: one side changed it, or both did in the same way.
func mergeValues(base, local, remote reflect.Value) {
	switch {
	case sameValue(local, remote):
		base.Set(local)
	case sameValue(base, local):
		base.Set(remote)
		local.Set(remote)
	case sameValue(base, remote):
		base.Set(local)
		remote.Set(local)
	default:
		mergeParts(base, local, remote)
	}
}

func sameValue(a, b reflect.Value) bool { return reflect.DeepEqual(a.Interface(), b.Interface()) }

// mergeParts looks into what both sides changed.
func mergeParts(base, local, remote reflect.Value) {
	switch local.Kind() {
	case reflect.Pointer:
		if local.IsNil() || remote.IsNil() || base.IsNil() && local.Elem().Kind() != reflect.Struct {
			return
		}
		if base.IsNil() {
			base.Set(reflect.New(base.Type().Elem()))
		}
		mergeValues(base.Elem(), local.Elem(), remote.Elem())
	case reflect.Struct:
		mergeFields(base, local, remote)
	case reflect.Map:
		mergeMaps(base, local, remote)
	case reflect.Slice:
		if local.Type().Elem().Kind() != reflect.String {
			mergeLists(base, local, remote)
			return
		}
		order := reflect.ValueOf(mergeOrders(base.Interface().([]string), local.Interface().([]string), remote.Interface().([]string)))
		base.Set(order)
		local.Set(order)
		remote.Set(order)
	}
}

func mergeFields(base, local, remote reflect.Value) {
	switch here := local.Interface().(type) {
	case Value: // a part of it means nothing without the others
		return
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
		mergeValues(b, l, r)
		switch local.Type().Field(i).Name {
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

func mergeMaps(base, local, remote reflect.Value) {
	for _, m := range []reflect.Value{base, local, remote} {
		if m.IsNil() {
			m.Set(reflect.MakeMap(m.Type()))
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

// mergeLists merges two lists item by item. An item that one side deleted and
// the other one changed is left to the user.
func mergeLists(base, local, remote reflect.Value) {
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
	for _, id := range ids[1] {
		if at := items[id]; at[2].IsValid() {
			if !at[0].IsValid() {
				at[0] = reflect.New(local.Type().Elem()).Elem()
			}
			mergeValues(at[0], at[1], at[2])
		} else if !at[0].IsValid() {
			at[0], at[2] = at[1], at[1]
		}
	}
	for _, id := range ids[2] {
		if at := items[id]; !at[0].IsValid() && !at[1].IsValid() {
			at[0], at[1] = at[2], at[2]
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
	added := map[string][]string{} // by the one before
	before := ""
	for _, id := range other {
		if inOrder[id] {
			before = id
		} else if !inBase[id] {
			added[before] = append(added[before], id)
		}
	}
	var out []string
	next := added[""]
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
