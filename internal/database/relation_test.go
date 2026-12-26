package database

import (
	"slices"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/vault"
)

// linked is a relation of the column id to target, with back as its other side.
func linked(id, target, back string) Property {
	return Property{ID: id, Key: id, Name: id, Type: PropRelation, Relation: &RelationConfig{TargetDB: target, SyncedPropID: back}}
}

// links are the links of the rows of s in the column prop.
func links(s *Store, prop string) [][]string {
	var out [][]string
	for _, r := range s.Records() {
		out = append(out, r.Props[prop].List)
	}
	return out
}

func wantLinks(t *testing.T, what string, s *Store, prop string, want ...[]string) {
	t.Helper()
	if got := links(s, prop); !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("%s: %s has %q, not %q", what, prop, got, want)
	}
}

// rowsStore is a database with rows that have the titles.
func rowsStore(rel string, props []Property, titles ...string) *Store {
	db := NewDefault("Rows", SourceConfig{Type: SourceInline})
	db.Properties = append(db.Properties, props...)
	db.InlineRows = nil
	for _, title := range titles {
		db.InlineRows = append(db.InlineRows, &Record{ID: "id-" + title, Title: title})
	}
	return NewStore("", rel, db)
}

func TestRelationWithItselfThatWentElsewhere(t *testing.T) {
	s := rowsStore("Rows.db.md", []Property{linked("next", "Rows.db.md", "prev"), linked("prev", "", "next")}, "a", "b")
	if _, err := s.SetCell("id-a", "prev", ListValue("b")); err != nil {
		t.Fatal(err)
	}
	wantLinks(t, "both ways", s, "next", nil, []string{"a"})
	s.Undo()
	if _, err := s.UpdateProperty(linked("next", "Else.db.md", "")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCell("id-a", "prev", ListValue("b")); err != nil {
		t.Fatal(err)
	}
	wantLinks(t, "one way", s, "prev", []string{"b"}, nil)
	wantLinks(t, "one way", s, "next", nil, nil)
}

func TestOtherSideOfARelation(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"Goals.db.md", "Tasks.db.md"} {
		if err := vault.Write(root, rel, "# "+rel+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name string
		back Property
		want bool
	}{
		{"the pair", linked("back", "Work/Tasks.db.md", "forth"), true},
		{"the pair by title", linked("back", "Tasks", "forth"), true},
		{"another column", linked("back", "Work/Tasks.db.md", "other"), false},
		{"no pair", linked("back", "Work/Tasks.db.md", ""), false},
		{"itself", linked("back", "", "forth"), false},
		{"no relation", Property{ID: "back", Type: PropText}, false},
		// It was locked when Tasks got its name.
		{"the pair by its former name", linked("back", "Work/Jobs.db.md", "forth"), true},
		{"the original of a copy", linked("back", "Tasks.db.md", "forth"), false},
	} {
		if got := isOtherSide(root, "Goals.db.md", tc.back, "Work/Tasks.db.md", "forth"); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

// A record that has room for one link loses the one it had to the record that
// links to it now, on both sides and in one step.
func TestTakingALinkOver(t *testing.T) {
	owns, owner := linked("owns", "", "owner"), linked("owner", "", "owns")
	owner.Relation.LimitOne = true
	set := func(id string, titles ...string) CellEdit {
		return CellEdit{RecordID: "id-" + id, PropID: "owns", Value: ListValue(titles...)}
	}
	for name, tc := range map[string]struct {
		edits       []CellEdit
		owns, owner [][]string
	}{
		"one":         {[]CellEdit{set("b", "x")}, [][]string{{"y"}, {"x"}, nil, nil}, [][]string{nil, nil, {"b"}, {"a"}}},
		"all":         {[]CellEdit{set("b", "x", "y")}, [][]string{nil, {"x", "y"}, nil, nil}, [][]string{nil, nil, {"b"}, {"b"}}},
		"the same":    {[]CellEdit{set("a", "y", "x")}, [][]string{{"y", "x"}, nil, nil, nil}, [][]string{nil, nil, {"a"}, {"a"}}},
		"by another":  {[]CellEdit{set("b", "X")}, [][]string{{"y"}, {"X"}, nil, nil}, [][]string{nil, nil, {"b"}, {"a"}}},
		"two at once": {[]CellEdit{set("a", "y"), set("b", "x")}, [][]string{{"y"}, {"x"}, nil, nil}, [][]string{nil, nil, {"b"}, {"a"}}},
		"both take":   {[]CellEdit{set("b", "x"), set("y", "x")}, [][]string{{"y"}, {"x"}, nil, nil}, [][]string{nil, nil, {"b"}, {"a"}}},
	} {
		t.Run(name, func(t *testing.T) {
			s := rowsStore("Rows.db.md", []Property{owns, owner}, "a", "b", "x", "y")
			if _, err := s.SetCell("id-a", "owns", ListValue("x", "y")); err != nil {
				t.Fatal(err)
			}
			if _, err := s.SetCellsBatch(tc.edits); err != nil {
				t.Fatal(err)
			}
			wantLinks(t, "taken", s, "owns", tc.owns...)
			wantLinks(t, "taken", s, "owner", tc.owner...)
			s.Undo()
			wantLinks(t, "undone", s, "owns", []string{"x", "y"}, nil, nil, nil)
			wantLinks(t, "undone", s, "owner", nil, nil, []string{"a"}, []string{"a"})
			s.Redo()
			wantLinks(t, "done again", s, "owns", tc.owns...)
			wantLinks(t, "done again", s, "owner", tc.owner...)
		})
	}
}

// Records that link to the same one in one edit all are among its links back.
func TestLinksOfSeveralRecordsToOne(t *testing.T) {
	s := rowsStore("Rows.db.md", []Property{linked("next", "", "prev"), linked("prev", "", "next")}, "a", "b", "x")
	edit := func(id string, titles ...string) CellEdit {
		return CellEdit{RecordID: "id-" + id, PropID: "next", Value: ListValue(titles...)}
	}
	if _, err := s.SetCellsBatch([]CellEdit{edit("a", "x"), edit("b", "x")}); err != nil {
		t.Fatal(err)
	}
	wantLinks(t, "both", s, "prev", nil, nil, []string{"a", "b"})
	if _, err := s.SetCellsBatch([]CellEdit{edit("a"), edit("b")}); err != nil {
		t.Fatal(err)
	}
	wantLinks(t, "none", s, "prev", nil, nil, nil)
	s.Undo()
	wantLinks(t, "undone", s, "prev", nil, nil, []string{"a", "b"})
}

// A row that comes or goes changes the links of the rows it is related to, in
// one step with itself.
func TestLinksOfARowThatComesOrGoes(t *testing.T) {
	owns, owner := linked("owns", "", "owner"), linked("owner", "", "owns")
	owner.Relation.LimitOne = true
	s := rowsStore("Rows.db.md", []Property{owns, owner}, "a", "x", "y")
	if _, err := s.SetCell("id-a", "owns", ListValue("x", "y")); err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateRecord("b", map[string]Value{"owns": ListValue("x")}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Props["owns"].List; !slices.Equal(got, []string{"x"}) {
		t.Fatalf("the new row has the links %q", got)
	}
	created := func(when string) {
		t.Helper()
		wantLinks(t, when, s, "owns", []string{"y"}, nil, nil, []string{"x"})
		wantLinks(t, when, s, "owner", nil, []string{"b"}, []string{"a"}, nil)
	}
	created("created")
	s.Undo()
	wantLinks(t, "creation undone", s, "owns", []string{"x", "y"}, nil, nil)
	wantLinks(t, "creation undone", s, "owner", nil, []string{"a"}, []string{"a"})
	s.Redo()
	created("created again")

	if _, err := s.DeleteRecord("id-a"); err != nil {
		t.Fatal(err)
	}
	wantLinks(t, "deleted", s, "owner", []string{"b"}, nil, nil)
	s.Undo()
	created("deletion undone")
	s.Redo()
	wantLinks(t, "deleted again", s, "owner", []string{"b"}, nil, nil)
	s.Undo()
	s.Undo()
	s.Undo()
	wantLinks(t, "all undone", s, "owner", nil, nil, nil)
}

// The links to a row stay with it when another one comes that has its title in
// other letters.
func TestDropFormerLinksOfOtherLetters(t *testing.T) {
	for title, kept := range map[string]bool{"API": true, "api": true, "gone": false} {
		s := rowsStore("Rows.db.md", []Property{linked("next", "", "prev"), linked("prev", "", "next")}, "api", "b")
		if _, err := s.SetCell("id-b", "next", ListValue("api", "Gone")); err != nil {
			t.Fatal(err)
		}
		rec, err := s.CreateRecord(title, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		s.DropFormerLinks(rec.ID)
		want := []string{"api", "Gone"}
		if !kept {
			want = want[:1]
		}
		wantLinks(t, title, s, "next", nil, want, nil)
	}
}
