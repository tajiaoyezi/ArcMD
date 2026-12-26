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
