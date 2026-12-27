package database

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/merge"
)

func TestMergeOrders(t *testing.T) {
	for name, c := range map[string]struct{ base, local, remote, want string }{
		"one more on both sides":        {"a b", "a b c", "a b d", "a b c d"},
		"the first on both sides":       {"", "a b c", "a b d", "a b c d"},
		"the same one on both sides":    {"a", "a b", "a b", "a b"},
		"in the middle":                 {"a b c", "a x b c", "a b y c", "a x b y c"},
		"at the start":                  {"a b", "a b c", "x a b", "x a b c"},
		"one more, one less":            {"a b c", "a c", "a b c d", "a c d"},
		"moved here, one more there":    {"a b c", "c a b", "a b x c", "c a b x"},
		"moved there, one more here":    {"a b c", "a b c x", "b a c", "b a c x"},
		"moved and deleted":             {"a b c", "c b a", "a c", "c a"},
		"moved to the same place":       {"a b c", "c a b x", "c a b", "c a b x"},
		"all deleted there, one more":   {"a b", "a b c", "", "c"},
		"nothing left on either of two": {"a b", "b", "a", ""},
		"others moved on each side":     {"a b c d e", "b c d e a", "e a b c d", "e b c d a"},
		"the same moved on both sides":  {"a b c d e", "b c a d e", "b c d e a", "b c a d e"},
		"moved after one that is gone":  {"a b c d e", "b d e a", "a b c e d", "b e d a"},
		"another order from the start":  {"", "a b", "b a", "a b"},
		"a row that stood there twice":  {"a b", "a b a c", "b a b", "b c a"},
	} {
		if got := strings.Join(mergeOrders(strings.Fields(c.base), strings.Fields(c.local), strings.Fields(c.remote)), " "); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
	// Rows without a value are a group as well, whose name is the empty string.
	if got := mergeOrders([]string{""}, []string{"", "doing"}, []string{"new", "", "done"}); !slices.Equal(got, []string{"new", "", "doing", "done"}) {
		t.Errorf("groups with one without a value: got %q", got)
	}
}

// encoded is db as its file has it.
func encoded(t *testing.T, db *Database) string {
	t.Helper()
	text, err := EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// mergeTexts returns the three versions as files.
func mergeTexts(base, local, remote string) (_, _, _ string, ok bool) {
	base, local, remote, ok = MergeTexts(base, local, remote)
	return MergedText(base, "", ""), MergedText(local, "", ""), MergedText(remote, "", ""), ok
}

func TestMergeTexts(t *testing.T) {
	version := func(status string, order ...string) string {
		t.Helper()
		db := NewDefault("Tasks", SourceConfig{Type: SourceFolder})
		db.ID = "db"
		db.Views[0].ManualOrder = order
		text, err := EncodeDatabaseMarkdown(db, &QueryResult{ViewID: db.ActiveView, Rows: []*Record{{ID: "a", Title: "a", Props: map[string]Value{"prop_status": TextValue(status)}}}})
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	want := version("Doing", "a", "b", "c")
	nothingLeft := func(was, base, local, remote string) {
		t.Helper()
		base, local, remote, ok := mergeTexts(base, local, remote)
		if !ok || base != was || strings.ReplaceAll(local, "\r\n", "\n") != want || remote != local {
			t.Fatalf("something is left to merge: %v\n%s\n---\n%s\n---\n%s", ok, base, local, remote)
		}
	}
	nothingLeft(want, version("Todo", "a"), version("Doing", "a", "b"), version("Done", "a", "c"))

	// It does not matter how the file was written, or whether there is one both
	// began with.
	nothingLeft("", "", version("Doing", "a", "b"), version("Done", "a", "c"))
	nothingLeft("", "# Tasks\n", version("Doing", "a", "b"), version("Done", "a", "c"))
	byHand := func(text string) string {
		return strings.ReplaceAll(strings.Replace(text, `"title": "Tasks"`, `"title":"Tasks"`, 1), "\n", "\r\n")
	}
	nothingLeft("", "", byHand(version("Doing", "a", "b")), byHand(version("Done", "a", "c")))

	// A file that is no database is taken whole.
	here := version("Doing", "a", "b")
	for _, other := range []string{"", "# Tasks\n"} {
		for _, sides := range [][2]string{{here, other}, {other, here}} {
			if _, local, remote, ok := mergeTexts(version("Todo", "a"), sides[0], sides[1]); ok || local != sides[0] || remote != sides[1] {
				t.Fatalf("%q became %v\n%s\n---\n%s", sides, ok, local, remote)
			}
		}
	}
}

// Records are told apart by their ids. Their lines are mostly the same.
func TestMergeTextsOfRecords(t *testing.T) {
	when := time.Date(2026, 10, 12, 9, 0, 0, 0, time.UTC)
	record := func(id, title, owner string, day int) *Record {
		return &Record{ID: id, Title: title, Props: map[string]Value{"prop_owner": TextValue(owner), "prop_status": TextValue("Todo")}, CreatedAt: when, UpdatedAt: when.AddDate(0, 0, day)}
	}
	version := func(rows ...*Record) string {
		db := NewDefault("Tasks", SourceConfig{Type: SourceInline})
		db.ID, db.InlineRows = "db", rows
		return encoded(t, db)
	}
	rows := func(text string) string {
		t.Helper()
		db, err := DecodeDatabaseMarkdown(text)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range db.InlineRows {
			out = append(out, r.Title+" "+r.Props["prop_owner"].Text)
		}
		return strings.Join(out, ", ")
	}
	report, shop, wash := record("1", "Report", "Ann", 0), record("2", "Shop", "Ann", 0), record("3", "Wash", "Ann", 3)
	for name, c := range map[string]struct {
		base, local, remote   []*Record
		wasRows, mine, theirs string
	}{
		"each changes one":         {[]*Record{report, shop}, []*Record{record("1", "Report", "Bob", 1), shop}, []*Record{report, record("2", "Shop", "Cy", 2)}, "Report Bob, Shop Cy", "Report Bob, Shop Cy", "Report Bob, Shop Cy"},
		"each adds one":            {[]*Record{report}, []*Record{report, shop}, []*Record{report, wash}, "Report Ann, Shop Ann, Wash Ann", "Report Ann, Shop Ann, Wash Ann", "Report Ann, Shop Ann, Wash Ann"},
		"one deletes, one adds":    {[]*Record{report, shop}, []*Record{report}, []*Record{report, shop, wash}, "Report Ann, Wash Ann", "Report Ann, Wash Ann", "Report Ann, Wash Ann"},
		"one deletes what changed": {[]*Record{report, shop}, []*Record{report, wash}, []*Record{report, record("2", "Shop", "Cy", 1)}, "Report Ann, Shop Ann, Wash Ann", "Report Ann, Wash Ann", "Report Ann, Shop Cy, Wash Ann"},
		"both change the same":     {[]*Record{report, shop}, []*Record{report, record("2", "Shop", "Bob", 1)}, []*Record{report, record("2", "Shopping", "Cy", 2)}, "Report Ann, Shopping Ann", "Report Ann, Shopping Bob", "Report Ann, Shopping Cy"},
	} {
		base, local, remote, _ := mergeTexts(version(c.base...), version(c.local...), version(c.remote...))
		if got := [3]string{rows(base), rows(local), rows(remote)}; got != [3]string{c.wasRows, c.mine, c.theirs} {
			t.Errorf("%s: got %q", name, got)
		}
	}

	// Without a version both began with, what only one side has may have been
	// deleted on the other one. It stays apart, by itself.
	was, local, remote, ok := MergeTexts("", version(report, shop), version(report, wash))
	if !ok || was != "" || rows(MergedText(local, local, remote)) != "Report Ann, Shop Ann" || rows(MergedText(remote, local, remote)) != "Report Ann, Wash Ann" {
		t.Fatalf("got %v, %q\n%s\n---\n%s", ok, was, local, remote)
	}
	if withoutItem(remote, "    ", "3") != withoutItem(local, "    ", "2") {
		t.Fatalf("they differ in more than two records:\n%s\n---\n%s", local, remote)
	}
	// So does what only one side says about a record.
	bare := record("1", "", "", 0)
	delete(bare.Props, "prop_owner")
	_, local, remote, ok = MergeTexts("", version(bare), version(report))
	if mine, theirs := rows(MergedText(local, local, remote)), rows(MergedText(remote, local, remote)); !ok || mine != " " || theirs != "Report Ann" {
		t.Fatalf("got %v, %q and %q", ok, mine, theirs)
	}
}

// withoutItem returns text, which MergeTexts returned, without the item id that
// stands as far in as in.
func withoutItem(text, in, id string) string {
	from := strings.Index(text, in+"{\n"+in+"  \"id\": \""+id+"\"")
	size := strings.Index(text[max(from, 0):], "\n"+in+"},\n") + len("\n"+in+"},\n")
	return text[:max(from, 0)] + text[max(from, 0)+size:]
}

// A column that may have been added there or deleted here is one question. What
// the views, the templates and the records say about it goes with it.
func TestMergeTextsOfAColumn(t *testing.T) {
	version := func(column bool, value string) string {
		store := NewStore(t.TempDir(), "Tasks.db.md", NewDefault("Tasks", SourceConfig{Type: SourceInline}))
		store.db.ID = "db"
		store.db.Templates = []Template{{ID: "template", Name: "Bug", Props: map[string]Value{"prop_status": TextValue("Todo")}}}
		store.db.Views = append(store.db.Views, ViewConfig{ID: "view_list", Name: "List", Type: ViewList})
		for _, id := range []string{"1", "2", "3"} {
			store.db.InlineRows = append(store.db.InlineRows, &Record{ID: id, Title: "Row " + id, Props: map[string]Value{"left": TextValue("over")}})
		}
		store.db.InlineRows[0].Props["prop_status"] = TextValue(value)
		if column {
			if err := store.AddProperty(Property{ID: "prop_owner", Key: "owner", Name: "Owner", Type: PropText}); err != nil {
				t.Fatal(err)
			}
			for _, r := range store.db.InlineRows {
				r.Props["prop_owner"] = TextValue("Ann")
			}
			store.db.Templates[0].Props["prop_owner"] = TextValue("Ann")
		}
		return encoded(t, store.db)
	}
	for _, here := range []bool{false, true} {
		_, local, remote, ok := MergeTexts("", version(here, "Todo"), version(!here, "Todo"))
		without, with := local, remote
		if here {
			without, with = remote, local
		}
		if !ok || withoutItem(with, "    ", "prop_owner") != without {
			t.Fatalf("got %v, they differ in more than a column:\n%s\n---\n%s", ok, local, remote)
		}
		if got := MergedText(without, local, remote); got != withSpanOf(version(false, "Todo"), version(here, "Todo"), snapshotSpan) {
			t.Errorf("without the column it is\n%s", got)
		}
		if got := MergedText(with, local, remote); got != withSpanOf(version(true, "Todo"), version(here, "Todo"), snapshotSpan) {
			t.Errorf("with the column it is\n%s", got)
		}
	}

	// So does a value that was written there though the column was deleted here.
	_, _, remote, _ := MergeTexts(version(true, "Todo"), version(false, "Todo"), strings.Replace(version(true, "Todo"), `"text": "Ann"`, `"text": "Bob"`, 1))
	if !strings.Contains(remote, "Bob") || strings.Contains(MergedText(withoutItem(remote, "    ", "prop_owner"), version(true, "Todo"), remote), "Bob") {
		t.Errorf("the value stays without its column:\n%s", remote)
	}

	// A file written by hand may have a row that is nothing.
	broken := func(text string) string {
		return strings.Replace(text, `"inlineRows": [`, `"inlineRows": [null,`, 1)
	}
	if got := MergedText(broken(version(false, "Todo")), broken(version(false, "Todo")), broken(version(true, "Todo"))); !strings.Contains(got, "Row 1") || strings.Contains(got, "Ann") {
		t.Errorf("with a row that is nothing it is\n%s", got)
	}
}

// decided merges three versions and has pick answer each question, with true for
// what remote says. It returns the file, what it holds and how many there were.
func decided(t *testing.T, base, local, remote string, pick func() bool) (text string, db *Database, asked int) {
	t.Helper()
	base, local, remote, ok := MergeTexts(base, local, remote)
	if !ok {
		t.Fatalf("they are not merged:\n%s\n---\n%s", local, remote)
	}
	parts, newline := merge.Places(base, local, remote, nil)
	var lines []string
	for _, p := range parts {
		switch {
		case !p.Conflict:
			lines = append(lines, p.Lines...)
			continue
		case pick():
			lines = append(lines, p.Remote...)
		default:
			lines = append(lines, p.Local...)
		}
		asked++
	}
	text = MergedText(merge.JoinLines(lines, newline), local, remote)
	db, err := DecodeDatabaseMarkdown(text)
	if err != nil {
		t.Fatalf("%v in\n%s", err, text)
	}
	return text, db, asked
}

func mine() bool   { return false }
func theirs() bool { return true }

// Each side gives what it adds the next number. When they are merged no two
// records have the same one, and it does not matter which side merges.
func TestMergeTextsOfNumbers(t *testing.T) {
	when := time.Date(2026, 10, 12, 9, 0, 0, 0, time.UTC)
	version := func(next int, rows ...string) string {
		db := NewDefault("Tasks", SourceConfig{Type: SourceInline})
		db.ID = "db"
		db.Properties = append(db.Properties, Property{ID: "p_no", Key: "no", Name: "No", Type: PropUniqueID, UniqueID: &UniqueIDConfig{Prefix: "T", Next: next}})
		for _, row := range rows {
			title, no, _ := strings.Cut(row, " ")
			// They were made in the order of their names.
			db.InlineRows = append(db.InlineRows, &Record{ID: "r" + title, Title: title, Props: map[string]Value{"p_no": TextValue(no)}, CreatedAt: when.Add(time.Duration(title[0]) * time.Minute)})
		}
		return encoded(t, db)
	}
	for name, c := range map[string]struct {
		base, local, remote string
		want                string
		next                int
	}{
		"each adds one":               {version(2, "a T-1"), version(3, "a T-1", "c T-2"), version(3, "a T-1", "b T-2"), "a T-1, b T-2, c T-3", 4},
		"each adds two":               {version(1), version(3, "a T-1", "d T-2"), version(3, "b T-1", "c T-2"), "a T-1, b T-3, c T-2, d T-4", 5},
		"one adds more":               {version(1), version(4, "b T-1", "c T-2", "d T-3"), version(2, "a T-1"), "a T-1, b T-4, c T-2, d T-3", 5},
		"one has merged already":      {version(2, "b T-1"), version(3, "b T-1", "a T-2"), version(3, "c T-1", "b T-2"), "a T-3, b T-2, c T-1", 4},
		"what both had keeps its own": {version(2, "z T-1"), version(3, "z T-1", "a T-2"), version(4, "z T-2", "b T-3"), "a T-4, b T-3, z T-2", 5},
		"one side had it twice":       {version(1), version(1, "a X", "b X"), version(2, "c T-1"), "a X, b X, c T-1", 2},
		"only one side adds":          {version(2, "a T-1"), version(3, "a T-1", "b T-2"), version(2, "a T-1"), "a T-1, b T-2", 3},
		"one is deleted":              {version(3, "a T-1", "b T-2"), version(3, "a T-1"), version(4, "a T-1", "b T-2", "c T-3"), "a T-1, c T-3", 4},
	} {
		for i, sides := range [][2]string{{c.local, c.remote}, {c.remote, c.local}} {
			_, db, asked := decided(t, c.base, sides[0], sides[1], mine)
			var got []string
			for _, r := range db.InlineRows {
				got = append(got, r.Title+" "+r.Props["p_no"].Text)
			}
			slices.Sort(got)
			if no, _ := db.PropertyByID("p_no"); strings.Join(got, ", ") != c.want || no.UniqueID.Next != c.next || asked > 0 {
				t.Errorf("%s, side %d: %q, then %d, after %d questions", name, i, got, no.UniqueID.Next, asked)
			}
		}
	}
	// Without a version both began with, each side has only its own.
	_, local, remote, ok := MergeTexts("", version(2, "a T-1"), version(2, "b T-1"))
	if !ok || !strings.Contains(local, "T-1") || !strings.Contains(remote, "T-2") {
		t.Fatalf("got %v\n%s\n---\n%s", ok, local, remote)
	}
}

// What both sides made is not in the version both began with, which does not
// say that a setting was off there.
func TestMergeTextsOfWhatBothMade(t *testing.T) {
	version := func(made, on bool) string {
		db := NewDefault("Tasks", SourceConfig{Type: SourceFolder})
		db.ID = "db"
		if made {
			db.Views[0].Sorts = []SortRule{{PropertyID: "prop_status", Desc: on}}
			db.Views[0].Group = &GroupConfig{PropertyID: "prop_status", HideEmpty: on}
			db.Views = append(db.Views, ViewConfig{ID: "view_list", Name: "List", Type: ViewList, Primary: on})
		}
		return encoded(t, db)
	}
	for base, places := range map[string]int{version(false, false): 2, "": 3} {
		for _, here := range []bool{false, true} {
			for _, pick := range []func() bool{mine, theirs} {
				_, db, asked := decided(t, base, version(true, here), version(true, !here), pick)
				want := here != pick()
				if v := db.Views[0]; asked != places || v.Sorts[0].Desc != want || v.Group.HideEmpty != want || db.Views[1].Primary != want {
					t.Errorf("%v here, answered %v: asked %d times, got %+v", here, pick(), asked, db.Views)
				}
			}
		}
		// What they made alike is nothing to ask about.
		if _, db, asked := decided(t, base, version(true, true), version(true, true), mine); asked != 0 || len(db.Views) != 2 || !db.Views[0].Sorts[0].Desc {
			t.Errorf("both made the same: asked %d times, got %+v", asked, db.Views)
		}
	}
}

// What a view shows is one thing, and so is what it is grouped by. The user has
// it as one side made it, never as neither of them did.
func TestMergeTextsOfFiltersAndGroups(t *testing.T) {
	where := func(conjunction string, rules ...string) *FilterGroup {
		g := &FilterGroup{Conjunction: conjunction}
		for _, r := range rules {
			prop, value, _ := strings.Cut(r, "=")
			g.Rules = append(g.Rules, FilterRule{ID: "of " + prop, PropertyID: prop, Op: OpEquals, Value: TextValue(value)})
		}
		return g
	}
	named := func(id string, g *FilterGroup) *FilterGroup {
		for i := range g.Rules {
			g.Rules[i].ID += id
		}
		return g
	}
	by := func(prop string, order, folded []string) *GroupConfig {
		return &GroupConfig{PropertyID: prop, HideEmpty: true, Order: order, Collapsed: folded}
	}
	filter := func(g *FilterGroup) func(*ViewConfig) { return func(v *ViewConfig) { v.Filter = g } }
	group := func(g *GroupConfig) func(*ViewConfig) { return func(v *ViewConfig) { v.Group = g } }
	lane := func(g *GroupConfig) func(*ViewConfig) {
		return func(v *ViewConfig) { v.Board = &BoardViewConfig{ShowCount: true, SubGroup: g} }
	}
	tint := func(g *FilterGroup) func(*ViewConfig) {
		return func(v *ViewConfig) { v.Colors = []ColorRule{{ID: "red", Color: "red", Filter: *g}} }
	}
	none := func(*ViewConfig) {}
	ann, todo, doing := "prop_owner=Ann", "prop_status=Todo", "prop_status=Doing"
	status, owner := []string{"Todo", "Done"}, []string{"Ann", "Bob"}

	version := func(edit func(*ViewConfig)) string {
		db := NewDefault("Tasks", SourceConfig{Type: SourceFolder})
		db.ID = "db"
		db.Properties = append(db.Properties, Property{ID: "prop_owner", Key: "owner", Name: "Owner", Type: PropSelect})
		edit(&db.Views[0])
		return encoded(t, db)
	}
	for name, c := range map[string]struct {
		base, local, remote func(*ViewConfig)
		merged              func(*ViewConfig) // nil where the user is asked
	}{
		"both filter":                        {none, filter(named("a", where("and", todo))), filter(named("b", where("and", doing))), nil},
		"both filter, by other columns":      {none, filter(named("a", where("and", todo))), filter(named("b", where("or", ann, doing))), nil},
		"both filter alike":                  {none, filter(where("and", todo)), filter(where("and", todo)), filter(where("and", todo))},
		"both add a condition":               {filter(where("and", ann)), filter(where("and", ann, todo)), filter(named("b", where("and", ann, doing))), nil},
		"another value, another column":      {filter(where("and", todo)), filter(where("and", doing)), filter(func() *FilterGroup { g := where("and", ann); g.Rules[0].ID = "of prop_status"; return g }()), nil},
		"one filters, one groups":            {none, filter(where("and", todo)), group(by("prop_status", status, nil)), func(v *ViewConfig) { filter(where("and", todo))(v); group(by("prop_status", status, nil))(v) }},
		"both color rows":                    {tint(where("and", ann)), tint(where("and", todo)), tint(named("b", where("and", doing))), nil},
		"both group":                         {none, group(by("prop_status", status, status[1:])), group(by("prop_owner", owner, owner[1:])), nil},
		"both group by another column":       {group(by("prop_title", []string{"A", "B"}, nil)), group(by("prop_status", status, status[1:])), group(by("prop_owner", owner, owner[1:])), nil},
		"both group by the same column":      {group(by("prop_title", []string{"A", "B"}, []string{"A"})), group(by("prop_status", status, status[1:])), group(by("prop_status", status, status[:1])), group(by("prop_status", status, []string{"Done", "Todo"}))},
		"both do, one shows empty ones":      {group(by("prop_title", status, status)), group(by("prop_status", status, status)), group(&GroupConfig{PropertyID: "prop_status", Order: status, Collapsed: status}), nil},
		"folded here, by another one there":  {group(by("prop_status", status, nil)), group(by("prop_status", status, status[1:])), group(by("prop_owner", owner, owner[1:])), group(by("prop_owner", owner, owner[1:]))},
		"by another one here, folded there":  {group(by("prop_status", status, nil)), group(by("prop_owner", owner, nil)), group(by("prop_status", status, status[1:])), group(by("prop_owner", owner, nil))},
		"no groups here, folded there":       {group(by("prop_status", status, nil)), none, group(by("prop_status", status, status[1:])), nil},
		"others folded":                      {group(by("prop_status", status, nil)), group(by("prop_status", status, status[1:])), group(by("prop_status", status, status[:1])), group(by("prop_status", status, []string{"Done", "Todo"}))},
		"both have lanes":                    {none, lane(by("prop_status", status, nil)), lane(by("prop_owner", owner, nil)), nil},
		"both have lanes, by another column": {lane(by("prop_title", nil, nil)), lane(by("prop_status", status, status[1:])), lane(by("prop_owner", owner, owner[1:])), nil},
	} {
		view := func(edit func(*ViewConfig)) ViewConfig {
			db, err := DecodeDatabaseMarkdown(version(edit))
			if err != nil {
				t.Fatal(err)
			}
			return db.Views[0]
		}
		for i, pick := range []func() bool{mine, theirs} {
			want, places := c.merged, 0
			if want == nil {
				want, places = []func(*ViewConfig){c.local, c.remote}[i], 1
			}
			for _, known := range []bool{true, false} {
				base := ""
				if known {
					base = version(c.base)
				} else if c.merged != nil && !reflect.DeepEqual(view(c.local), view(c.remote)) {
					continue // what only one side has is asked about then
				}
				if _, db, asked := decided(t, base, version(c.local), version(c.remote), pick); asked != places || !reflect.DeepEqual(db.Views[0], view(want)) {
					t.Errorf("%s, known %v, side %d: asked %d times, got filter %+v, group %+v, board %+v, colors %+v", name, known, i, asked, db.Views[0].Filter, db.Views[0].Group, db.Views[0].Board, db.Views[0].Colors)
				}
			}
		}
	}
}

// Without a version both began with, a tag that only one side has may have been
// taken out on the other.
func TestMergeTextsOfTagsWithoutABase(t *testing.T) {
	version := func(tags ...string) string {
		db := NewDefault("Tasks", SourceConfig{Type: SourceInline, TagFilter: tags})
		db.ID = "db"
		db.InlineRows = []*Record{{ID: "1", Title: "Report", Tags: tags}}
		return encoded(t, db)
	}
	for _, c := range [][2][]string{{{"work"}, nil}, {{"work", "draft"}, {"work"}}, {{"work"}, {"home"}}} {
		for _, turned := range []bool{false, true} {
			if turned {
				c[0], c[1] = c[1], c[0]
			}
			for i, pick := range []func() bool{mine, theirs} {
				_, db, asked := decided(t, "", version(c[0]...), version(c[1]...), pick)
				if asked != 2 || !slices.Equal(db.Source.TagFilter, c[i]) || !slices.Equal(db.InlineRows[0].Tags, c[i]) {
					t.Errorf("%q: asked %d times, side %d gives %q and %q", c, asked, i, db.Source.TagFilter, db.InlineRows[0].Tags)
				}
			}
		}
	}
}

// What the user writes there by hand may have empty lines and end its lines as
// Windows does, and the heading says what the database is called.
func TestMergedTextByHand(t *testing.T) {
	db := NewDefault("Tasks", SourceConfig{Type: SourceFolder})
	db.ID, db.Description = "db", "What it is for"
	text := encoded(t, db)
	_, side, _, _ := MergeTexts(text, text, text)
	for name, edit := range map[string]func(string) string{
		"an empty line at each": func(s string) string { return strings.ReplaceAll(s, "\n", "\n\n") },
		"empty lines with tabs": func(s string) string { return strings.ReplaceAll(s, "\n", "\n\t \n") },
		"Windows":               func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") },
		"both":                  func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n\r\n") },
	} {
		head, rest, _ := strings.Cut(side, schemaStartMarker)
		schema, tail, _ := strings.Cut(rest, schemaEndMarker)
		got := MergedText(head+schemaStartMarker+edit(schema)+schemaEndMarker+tail, side, side)
		if strings.ReplaceAll(got, "\r\n", "\n") != text {
			t.Errorf("%s:\n%s", name, got)
		}
	}
	if got := MergedText(strings.ReplaceAll(side, "\n", "\r\n"), side, side); got != strings.ReplaceAll(text, "\n", "\r\n") {
		t.Errorf("a file of Windows became\n%q", got)
	}
	if got := MergedText(strings.Replace(side, `"title": "Tasks"`, `"title": "Plan"`, 1), side, side); !strings.HasPrefix(got, "# Plan\n") {
		t.Errorf("a database called Plan became\n%s", got)
	}
}

// The icon, the cover and the description stand in a database file twice. They
// are asked about once, and are alike in both places after that.
func TestMergeTextsAskOnce(t *testing.T) {
	version := func(set func(*Database)) string {
		db := NewDefault("Tasks", SourceConfig{Type: SourceFolder})
		db.ID, db.Icon = "db", "X"
		set(db)
		text := encoded(t, db)
		if yaml, ok := strings.CutPrefix(text, "---\n"); ok {
			return "---\ntags: [mine]\n" + yaml // which someone wrote there by hand
		}
		return "---\ntags: [mine]\n---\n\n" + text
	}
	for name, set := range map[string]func(*Database, string){
		"icon":        func(db *Database, to string) { db.Icon = to },
		"cover":       func(db *Database, to string) { db.Cover = to },
		"description": func(db *Database, to string) { db.Description = to },
	} {
		for _, c := range []struct {
			versions [3]string
			asked    int
			want     [2]string // whether mine or theirs is taken
		}{
			{[3]string{"A", "B", "A"}, 0, [2]string{"B", "B"}},
			{[3]string{"A", "A", "B"}, 0, [2]string{"B", "B"}},
			{[3]string{"A", "B", "C"}, 1, [2]string{"B", "C"}},
			{[3]string{"", "A", "B"}, 1, [2]string{"A", "B"}},
			{[3]string{"A", "", "B"}, 1, [2]string{"", "B"}},
		} {
			at := func(to string) string { return version(func(db *Database) { set(db, to) }) }
			for i, pick := range []func() bool{mine, theirs} {
				text, _, asked := decided(t, at(c.versions[0]), at(c.versions[1]), at(c.versions[2]), pick)
				if asked != c.asked || text != at(c.want[i]) {
					t.Errorf("%s %q: asked %d times, side %d gives\n%s", name, c.versions, asked, i, text)
				}
			}
		}
	}

	// Text above the schema that ArcMD did not write stays.
	byHand := strings.Replace(version(func(*Database) {}), "\n\n<!--", "\n\nRead this first.\n\n<!--", 1)
	if text, _, asked := decided(t, version(func(*Database) {}), byHand, version(func(db *Database) { db.Icon = "Y" }), mine); asked != 0 || text != strings.ReplaceAll(strings.ReplaceAll(byHand, "icon: X", "icon: Y"), `"icon": "X"`, `"icon": "Y"`) {
		t.Errorf("asked %d times, the text above the schema is\n%s", asked, text)
	}
}

// Both changed another part of one value. Half of each makes a value that
// nobody entered.
func TestMergeTextsKeepValuesWhole(t *testing.T) {
	version := func(list ...string) string {
		db := NewDefault("Tasks", SourceConfig{Type: SourceInline})
		db.ID = "db"
		db.InlineRows = []*Record{{ID: "1", Title: "Report", Props: map[string]Value{"prop_status": ListValue(list...)}}}
		db.Templates = []Template{{ID: "template", Name: "Bug", Props: map[string]Value{"prop_status": ListValue(list...)}}}
		return encoded(t, db)
	}
	lists := [2][]string{{"{", "b", "c"}, {"a", "b", "}"}}
	for i, pick := range []func() bool{mine, theirs} {
		_, db, asked := decided(t, version("a", "b", "c"), version(lists[0]...), version(lists[1]...), pick)
		if got := db.InlineRows[0].Props["prop_status"].List; asked != 2 || !slices.Equal(got, lists[i]) || !slices.Equal(db.Templates[0].Props["prop_status"].List, lists[i]) {
			t.Errorf("asked %d times, side %d gives %q", asked, i, got)
		}
	}
}

// The view that is open is there whatever the user decides about the views.
func TestMergeTextsKeepAViewOpen(t *testing.T) {
	version := func(open string, edit func(*Database)) string {
		db := NewDefault("Tasks", SourceConfig{Type: SourceFolder})
		db.ID = "db"
		db.Views = append(db.Views, ViewConfig{ID: "view_board", Name: "Board", Type: ViewBoard}, ViewConfig{ID: "view_list", Name: "List", Type: ViewList})
		if edit != nil {
			edit(db)
		}
		db.ActiveView = open
		return encoded(t, db)
	}
	without := func(db *Database) { db.Views = db.Views[:len(db.Views)-1] }
	renamed := func(db *Database) { db.Views[len(db.Views)-1].Name = "Plain" }
	for name, c := range map[string]struct {
		local, remote string
		views         [2]int
		open          string
	}{
		"deleted here, open there":             {version("view_table", without), version("view_list", nil), [2]int{2, 2}, "view_table"},
		"open here, deleted there":             {version("view_list", nil), version("view_table", without), [2]int{2, 2}, "view_table"},
		"deleted here, changed and open there": {version("view_board", without), version("view_list", renamed), [2]int{2, 3}, "view_board"},
		"another one is open on each":          {version("view_board", nil), version("view_list", nil), [2]int{3, 3}, "view_board"},
		"open there":                           {version("view_table", nil), version("view_list", nil), [2]int{3, 3}, "view_list"},
	} {
		_, local, remote, _ := mergeTexts(version("view_table", nil), c.local, c.remote)
		for k, text := range []string{local, remote} {
			db, err := DecodeDatabaseMarkdown(text)
			if err != nil || len(db.Views) != c.views[k] || db.ActiveView != c.open {
				t.Errorf("%s: side %d has %+v, %v", name, k, db, err)
			}
		}
	}
}

// Two columns with one key are no database.
func TestMergeTextsThatDoNotGoTogether(t *testing.T) {
	version := func(ids ...string) string {
		db := NewDefault("Tasks", SourceConfig{Type: SourceFolder})
		db.ID = "db"
		for _, id := range ids { // the column of the titles
			db.Properties[0].ID = id
		}
		return encoded(t, db)
	}
	for _, base := range []string{version(), ""} {
		if _, local, remote, ok := mergeTexts(base, version("a"), version("b")); ok || local != version("a") || remote != version("b") {
			t.Fatalf("got %v\n%s\n---\n%s", ok, local, remote)
		}
	}
}

// Two sides may add a column of the same name, which makes the same key.
func TestMergeTextsOfColumnsWithOneKey(t *testing.T) {
	version := func(row string, ids ...string) string {
		db := NewDefault("Tasks", SourceConfig{Type: SourceInline})
		db.ID = "db"
		for _, id := range ids {
			db.Properties = append(db.Properties, Property{ID: id, Key: "优先级", Name: "优先级", Type: PropText})
		}
		if row != "" {
			db.InlineRows = []*Record{{ID: row, Title: row, Props: map[string]Value{ids[len(ids)-1]: TextValue("高")}}}
		}
		return encoded(t, db)
	}
	keys := func(db *Database) (out []string) {
		for _, p := range db.Properties[len(NewDefault("", SourceConfig{}).Properties):] {
			out = append(out, p.ID+" "+p.Key)
		}
		slices.Sort(out)
		return out
	}
	for _, sides := range [][2]string{{version("mine", "prop_a"), version("theirs", "prop_b")}, {version("theirs", "prop_b"), version("mine", "prop_a")}} {
		_, db, asked := decided(t, version(""), sides[0], sides[1], mine)
		if got := keys(db); asked > 0 || !slices.Equal(got, []string{"prop_a 优先级", "prop_b 优先级_b"}) {
			t.Errorf("asked %d times, the columns are %q", asked, got)
		}
		for _, r := range db.InlineRows {
			if id := map[string]string{"mine": "prop_a", "theirs": "prop_b"}[r.ID]; r.Props[id].Text != "高" {
				t.Errorf("the row %s has %v", r.ID, r.Props)
			}
		}
		if len(db.InlineRows) != 2 {
			t.Errorf("there are %d rows", len(db.InlineRows))
		}
	}
	// Without a version in common, each column is a question.
	for pick, want := range map[bool]string{false: "prop_a 优先级", true: "prop_b 优先级_b"} {
		if _, db, _ := decided(t, "", version("mine", "prop_a"), version("theirs", "prop_b"), func() bool { return pick }); !slices.Equal(keys(db), []string{want}) {
			t.Errorf("the columns are %q, want %q", keys(db), want)
		}
	}
}

// Three devices add a column of the same name, and two of them take in what the
// third one has before they get to know of each other.
func TestMergeTextsOfColumnsWithOneKeyOnThreeDevices(t *testing.T) {
	version := func(id string) string {
		db := NewDefault("Tasks", SourceConfig{Type: SourceInline})
		db.ID = "db"
		if id != "" {
			db.Properties = append(db.Properties, Property{ID: id, Key: "优先级", Name: "优先级", Type: PropText})
			db.InlineRows = []*Record{{ID: "of " + id, Title: id, Props: map[string]Value{id: TextValue(id)}}}
		}
		return encoded(t, db)
	}
	for _, ids := range [][3]string{{"prop_a", "prop_b", "prop_c"}, {"prop_a", "prop_c", "prop_b"}, {"prop_b", "prop_a", "prop_c"}, {"prop_b", "prop_c", "prop_a"}, {"prop_c", "prop_a", "prop_b"}, {"prop_c", "prop_b", "prop_a"}} {
		a, b, c := version(ids[0]), version(ids[1]), version(ids[2])
		ab, _, askedA := decided(t, version(""), a, b, mine)
		cb, _, askedC := decided(t, version(""), c, b, mine)
		_, db, asked := decided(t, b, cb, ab, mine)
		if asked+askedA+askedC > 0 || len(db.InlineRows) != 3 {
			t.Errorf("%q: asked %d, %d and %d times, there are %d rows", ids, askedA, askedC, asked, len(db.InlineRows))
		}
		for _, r := range db.InlineRows {
			if r.Props[r.Title].Text != r.Title {
				t.Errorf("%q: the row of %s has %v", ids, r.Title, r.Props)
			}
		}
		if err := db.Validate(); err != nil {
			t.Error(err)
		}
	}
}

// A column that one side deleted is a question when the other one wrote in it,
// and it comes with all its values.
func TestMergeTextsOfADeletedColumnWithNewValues(t *testing.T) {
	store := func(edit func(s *Store) error) string {
		t.Helper()
		db := NewDefault("Tasks", SourceConfig{Type: SourceInline})
		db.ID = "db"
		db.Properties = append(db.Properties, Property{ID: "prop_owner", Key: "owner", Name: "Owner", Type: PropText})
		db.Views[0].Properties = append(db.Views[0].Properties, ViewProperty{PropertyID: "prop_owner", Visible: true})
		db.InlineRows = []*Record{{ID: "1", Title: "Ship"}, {ID: "2", Title: "Hire", Props: map[string]Value{"prop_owner": TextValue("Ann")}}, {ID: "3", Title: "Wash"}}
		s := NewStore(t.TempDir(), "Tasks.db.md", db)
		if _, err := s.Refresh(nil); err != nil {
			t.Fatal(err)
		}
		if err := edit(s); err != nil {
			t.Fatal(err)
		}
		return encoded(t, s.Database())
	}
	owners := func(db *Database) string {
		if p, _ := db.PropertyByID("prop_owner"); p == nil {
			for _, r := range db.InlineRows {
				if v, ok := r.Props["prop_owner"]; ok {
					return "without a column " + v.Text
				}
			}
			return "no column"
		} else if p.Width != 0 {
			return "another width"
		}
		if !slices.ContainsFunc(db.Views[0].Properties, func(p ViewProperty) bool { return p.PropertyID == "prop_owner" }) {
			return "not in the view"
		}
		var out []string
		for _, r := range db.InlineRows {
			out = append(out, r.Title+" "+r.Props["prop_owner"].Text)
		}
		return strings.Join(out, ", ")
	}
	set := func(id string, value Value) func(s *Store) error {
		return func(s *Store) error { _, err := s.SetCell(id, "prop_owner", value); return err }
	}
	base := store(func(*Store) error { return nil })
	without := store(func(s *Store) error { _, err := s.DeleteProperty("prop_owner"); return err })
	for name, c := range map[string]struct {
		edit func(s *Store) error
		kept string // "" if it is not a question
	}{
		"an empty one is filled in": {set("1", TextValue("Bob")), "Ship Bob, Hire Ann, Wash "},
		"another value":             {set("2", TextValue("Bob")), "Ship , Hire Bob, Wash "},
		"another name": {func(s *Store) error {
			_, err := s.UpdateProperty(Property{ID: "prop_owner", Key: "owner", Name: "Who", Type: PropText})
			return err
		}, "Ship , Hire Ann, Wash "},
		"nothing":              {func(*Store) error { return nil }, ""},
		"a value is taken out": {set("2", EmptyValue()), ""},
		"another column":       {func(s *Store) error { _, err := s.SetCell("1", "prop_status", TextValue("Done")); return err }, ""},
	} {
		with := store(c.edit)
		for _, sides := range [][2]string{{without, with}, {with, without}} {
			for _, pick := range []func() bool{mine, theirs} {
				_, db, asked := decided(t, base, sides[0], sides[1], pick)
				want := "no column"
				if c.kept != "" && (sides[0] == with) != pick() {
					want = c.kept
				}
				if got := owners(db); got != want || (asked == 1) != (c.kept != "") {
					t.Errorf("%s: asked %d times, got %q, want %q", name, asked, got, want)
				}
			}
		}
	}
}

// What a side wrote in a column that the other one deleted is told by the
// records, which are in the database file or files of their own.
func TestDeletedColumns(t *testing.T) {
	version := func(source SourceType, edit func(s *Store, id func(string) string) error) string {
		t.Helper()
		root := t.TempDir()
		db := NewDefault("Tasks", SourceConfig{Type: source})
		db.ID = "db"
		db.Properties = append(db.Properties, Property{ID: "prop_owner", Key: "owner", Name: "Owner", Type: PropText})
		db.Views[0].Properties = append(db.Views[0].Properties, ViewProperty{PropertyID: "prop_owner", Visible: true})
		s := NewStore(root, "Tasks.db.md", db)
		ids := map[string]string{}
		for _, title := range []string{"Ship | sail", "Hire (two)", "Wash"} {
			props := map[string]Value{}
			if title != "Ship | sail" {
				props["prop_owner"] = TextValue("Ann")
			}
			r, err := s.CreateRecord(title, props, "")
			if err != nil {
				t.Fatal(err)
			}
			ids[title] = r.ID
		}
		if err := edit(s, func(title string) string { return ids[title] }); err != nil {
			t.Fatal(err)
		}
		text, err := s.EncodeMarkdown(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	for _, source := range []SourceType{SourceInline, SourceFolder} {
		base := version(source, func(*Store, func(string) string) error { return nil })
		without := version(source, func(s *Store, _ func(string) string) error { _, err := s.DeleteProperty("prop_owner"); return err })
		with := version(source, func(s *Store, id func(string) string) error {
			for title, owner := range map[string]string{"Ship | sail": "Bob | Eve", "Hire (two)": "", "Wash": "Ann"} {
				if _, err := s.SetCell(id(title), "prop_owner", TextValue(owner)); err != nil {
					return err
				}
			}
			_, err := s.UpdateProperty(Property{ID: "prop_owner", Key: "owner", Name: "Who", Type: PropText})
			return err
		})
		if source == SourceInline { // each version made records of its own
			ids := func(text string) string {
				db, err := DecodeDatabaseMarkdown(text)
				if err != nil {
					t.Fatal(err)
				}
				for i, r := range db.InlineRows {
					text = strings.ReplaceAll(text, r.ID, fmt.Sprint("record", i))
				}
				return text
			}
			base, without, with = ids(base), ids(without), ids(with)
		}
		tell := func(base, local, remote string) string {
			var out []string
			for _, c := range DeletedColumns(base, local, remote) {
				was := "?"
				if c.Was != nil {
					was = c.Was.Name
				}
				out = append(out, fmt.Sprint(was, " ", c.Kept.Name, " ", c.Written))
			}
			return strings.Join(out, "; ")
		}
		const want = "Owner Who [{Ship | sail Bob | Eve} {Hire (two) }]"
		if got := tell(base, without, with); got != want {
			t.Errorf("%s, deleted here: %q", source, got)
		}
		if got := tell(base, with, without); got != want {
			t.Errorf("%s, deleted there: %q", source, got)
		}
		if got := tell("", with, without); got != "? Who [{Ship | sail Bob | Eve} {Wash Ann}]" {
			t.Errorf("%s, nothing known of before: %q", source, got)
		}
		if got := tell(base, with, base) + tell(base, without, without) + tell(without, with, without); got != "" {
			t.Errorf("%s: nothing was deleted by one side alone, but got %q", source, got)
		}
	}
}

// Whatever two sides do, nothing one of them did goes missing where the other
// one did not touch it, and what both changed is as each has it.
func TestRandomMergesOfDatabases(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	pick := func(n int) int { return rng.Intn(n) }
	for round := range 3000 {
		base := NewDefault("Tasks", SourceConfig{Type: SourceInline})
		for i := range pick(5) {
			base.InlineRows = append(base.InlineRows, &Record{ID: fmt.Sprint("r", i), Title: "Row", Props: map[string]Value{"prop_status": TextValue("Todo")}})
		}
		type change struct{ item, value string } // "" for one that is gone
		var did [2]map[string]string
		edit := func(k int) *Database {
			db := base.Clone()
			did[k] = map[string]string{}
			for i := range pick(4) {
				value := fmt.Sprint(k, i)
				switch n := pick(6); {
				case n == 0 && len(db.InlineRows) > 0:
					at := pick(len(db.InlineRows))
					did[k][db.InlineRows[at].ID] = ""
					db.InlineRows = slices.Delete(db.InlineRows, at, at+1)
				case n == 1:
					id := "n" + value
					did[k][id] = value
					db.InlineRows = slices.Insert(db.InlineRows, pick(len(db.InlineRows)+1), &Record{ID: id, Title: value})
				case n == 2 && len(db.InlineRows) > 1:
					from := pick(len(db.InlineRows))
					row := db.InlineRows[from]
					db.InlineRows = slices.Delete(db.InlineRows, from, from+1)
					db.InlineRows = slices.Insert(db.InlineRows, pick(len(db.InlineRows)+1), row)
				case n == 3:
					at := 1 + pick(len(db.Properties)-1)
					did[k][db.Properties[at].ID] = value
					db.Properties[at].Name = value
				case len(db.InlineRows) > 0:
					row := db.InlineRows[pick(len(db.InlineRows))]
					did[k][row.ID] = value
					row.Title = value
				}
			}
			return db
		}
		mine, theirs := edit(0), edit(1)
		_, local, remote, _ := mergeTexts(encoded(t, base), encoded(t, mine), encoded(t, theirs))
		for k, text := range []string{local, remote} {
			db, err := DecodeDatabaseMarkdown(text)
			if err != nil {
				t.Fatal(err)
			}
			has := map[string]string{}
			for _, r := range db.InlineRows {
				if _, twice := has[r.ID]; twice {
					t.Fatalf("round %d: %s is there twice", round, r.ID)
				}
				has[r.ID] = r.Title
			}
			for _, p := range db.Properties {
				has[p.ID] = p.Name
			}
			for j, side := range did {
				for item, value := range side {
					if _, both := did[1-j][item]; (!both || j == k) && has[item] != value {
						t.Fatalf("round %d: side %d has %q as %q, want %q (%v)", round, k, item, has[item], value, did)
					}
				}
			}
		}
	}
}

// Whatever the user answers, each value is as one side has it, and what stands
// in the file twice is alike.
func TestRandomAnswersAboutDatabases(t *testing.T) {
	rng := rand.New(rand.NewSource(12))
	pick := func(n int) int { return rng.Intn(n) }
	// The values of a column begin with the first letter of its name.
	of := func(prop string) (out []string) {
		for _, i := range rng.Perm(3)[:pick(4)] {
			out = append(out, fmt.Sprint(prop[len("prop_"):][:1], i))
		}
		return out
	}
	list := func() Value {
		items := []string{"a", "b", "c", "d"}
		for range pick(3) {
			items[pick(4)] = string(rune('p' + pick(4)))
		}
		return ListValue(items...)
	}
	for round := range 1500 {
		base := NewDefault("Tasks", SourceConfig{Type: SourceInline})
		base.ID, base.Icon, base.Description = "db", "X", "What it is for"
		for i := range 3 {
			base.InlineRows = append(base.InlineRows, &Record{ID: fmt.Sprint("r", i), Title: "Row", Props: map[string]Value{"prop_tags": list(), "prop_status": TextValue("Todo")}})
		}
		base.Templates = []Template{{ID: "template", Name: "Bug", Props: map[string]Value{"prop_tags": list()}}}
		limit := func(db *Database) {
			g := &FilterGroup{Conjunction: []string{"and", "or"}[pick(2)]}
			for i := range 1 + pick(2) {
				prop := []string{"prop_status", "prop_title"}[pick(2)]
				g.Rules = append(g.Rules, FilterRule{ID: fmt.Sprint("f", i+pick(2)*pick(9)), PropertyID: prop, Op: OpEquals, Value: TextValue(prop)})
			}
			db.Views[0].Filter = g
		}
		group := func(db *Database) {
			prop := []string{"prop_status", "prop_title"}[pick(2)]
			db.Views[0].Group = &GroupConfig{PropertyID: prop, HideEmpty: pick(2) == 0, Order: of(prop), Collapsed: of(prop)}
		}
		if pick(2) == 0 {
			limit(base)
			group(base)
		}
		edit := func() *Database {
			db := base.Clone()
			for range pick(5) {
				switch pick(9) {
				case 7:
					limit(db)
				case 8:
					group(db)
				case 0:
					db.Icon = []string{"", "Y", "Z"}[pick(3)]
				case 1:
					db.Description = []string{"", "One line", "Two\n\nlines"}[pick(3)]
				case 2:
					db.Templates[0].Props["prop_tags"] = list()
				case 3:
					db.Views[0].Sorts = []SortRule{{PropertyID: "prop_status", Desc: pick(2) == 0}}
				case 4:
					delete(db.InlineRows[pick(3)].Props, "prop_status")
				default:
					db.InlineRows[pick(3)].Props["prop_tags"] = list()
				}
			}
			return db
		}
		sides := [2]*Database{edit(), edit()}
		was := encoded(t, base)
		if pick(3) == 0 {
			was = ""
		}
		text, db, _ := decided(t, was, encoded(t, sides[0]), encoded(t, sides[1]), func() bool { return pick(2) == 0 })
		if want := encoded(t, db); withSpanOf(text, want, snapshotSpan) != want {
			t.Fatalf("round %d: the file is\n%s\nthough ArcMD writes\n%s", round, text, want)
		}
		either := func(what string, of func(*Database) any) {
			t.Helper()
			if got := of(db); !reflect.DeepEqual(got, of(sides[0])) && !reflect.DeepEqual(got, of(sides[1])) {
				t.Fatalf("round %d: %s is %v, neither %v nor %v", round, what, got, of(sides[0]), of(sides[1]))
			}
		}
		either("the icon", func(db *Database) any { return db.Icon })
		either("the description", func(db *Database) any { return db.Description })
		either("the order", func(db *Database) any { return db.Views[0].Sorts })
		either("the filter", func(db *Database) any { return db.Views[0].Filter })
		if g := db.Views[0].Group; g != nil {
			either("the group", func(db *Database) any {
				if db.Views[0].Group == nil {
					return ""
				}
				return db.Views[0].Group.PropertyID
			})
			for _, value := range slices.Concat(g.Order, g.Collapsed) {
				if value[0] != g.PropertyID[len("prop_")] {
					t.Fatalf("round %d: grouped by %s it has %q", round, g.PropertyID, value)
				}
			}
		}
		either("a value of the template", func(db *Database) any { return db.Templates[0].Props["prop_tags"] })
		for i := range 3 {
			either("a list", func(db *Database) any { return db.InlineRows[i].Props["prop_tags"] })
			either("a status", func(db *Database) any { return db.InlineRows[i].Props["prop_status"] })
		}
	}
}
