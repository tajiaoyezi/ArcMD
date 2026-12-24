package database

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"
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
// the views and the records say about it goes with it.
func TestMergeTextsOfAColumn(t *testing.T) {
	version := func(column bool, value string) string {
		store := NewStore(t.TempDir(), "Tasks.db.md", NewDefault("Tasks", SourceConfig{Type: SourceInline}))
		store.db.ID = "db"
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
		if got := MergedText(without, local, remote); got != withSnapshotOf(version(false, "Todo"), version(here, "Todo")) {
			t.Errorf("without the column it is\n%s", got)
		}
		if got := MergedText(with, local, remote); got != withSnapshotOf(version(true, "Todo"), version(here, "Todo")) {
			t.Errorf("with the column it is\n%s", got)
		}
	}

	// A value there can be chosen though the column was deleted here.
	_, _, remote, _ := MergeTexts(version(true, "Todo"), version(false, "Todo"), strings.Replace(version(true, "Todo"), `"text": "Ann"`, `"text": "Bob"`, 1))
	if !strings.Contains(remote, "Bob") || strings.Contains(MergedText(remote, version(true, "Todo"), remote), "Bob") {
		t.Errorf("the value stays without its column:\n%s", remote)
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
		for _, id := range ids {
			db.Properties = append(db.Properties, Property{ID: id, Key: "owner", Name: "Owner", Type: PropText})
		}
		return encoded(t, db)
	}
	for _, base := range []string{version(), ""} {
		if _, local, remote, ok := mergeTexts(base, version("a"), version("b")); ok || local != version("a") || remote != version("b") {
			t.Fatalf("got %v\n%s\n---\n%s", ok, local, remote)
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
