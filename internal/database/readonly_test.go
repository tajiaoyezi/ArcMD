package database

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/vault"
)

// locks is a guard that uses the store as it tells, as a host does.
type locks struct {
	st    *Store
	paths map[string]bool
	told  []string
}

func (l *locks) RecordReadOnly(path string) bool { return l.paths[path] }

func (l *locks) TellReadOnly(records []*Record) {
	l.st.Records()
	for _, rec := range records {
		l.told = append(l.told, rec.Title)
	}
}

func (l *locks) wantTold(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(l.told, want) {
		t.Fatalf("told %q, want %q", l.told, want)
	}
	l.told = nil
}

// guarded is a database of the records Alpha, Beta and Gamma, which nothing
// keeps from changing yet.
func guarded(t *testing.T, props ...Property) (*Store, *locks) {
	t.Helper()
	root := t.TempDir()
	db := NewDefault("Tasks", SourceConfig{Type: SourceFolder})
	db.Properties = append(db.Properties, Property{ID: "p_num", Key: "num", Name: "Number", Type: PropNumber})
	db.Properties = append(db.Properties, props...)
	text, err := EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{
		"Tasks.db.md": text,
		"Tasks/a.md":  "---\nstatus: 未开始\nnum: 1\n---\n\n# Alpha\n",
		"Tasks/b.md":  "---\nstatus: 未开始\nnum: 2\n---\n\n# Beta\n",
		"Tasks/c.md":  "---\nstatus: 未开始\nnum: 3\n---\n\n# Gamma\n",
	} {
		if err := vault.Write(root, path, text); err != nil {
			t.Fatal(err)
		}
	}
	st, err := Open(root, "Tasks.db.md", nil)
	if err != nil {
		t.Fatal(err)
	}
	l := &locks{st: st, paths: map[string]bool{}}
	st.SetRecordGuard(l)
	return st, l
}

func (s *Store) status(path string) string { return s.RecordByPath(path).Props["prop_status"].Text }

func TestReadOnlyRecordKeepsItsValues(t *testing.T) {
	st, l := guarded(t)
	l.paths["Tasks/a.md"] = true
	done := func(path string) CellEdit { return CellEdit{path, "prop_status", TextValue("已完成")} }

	affected, err := st.SetCellsBatch([]CellEdit{done("Tasks/a.md"), done("Tasks/b.md")})
	if err != nil || !slices.Equal(affected, []string{"Tasks/b.md"}) {
		t.Fatalf("changed %q, %v", affected, err)
	}
	if a, b := st.status("Tasks/a.md"), st.status("Tasks/b.md"); a != "未开始" || b != "已完成" {
		t.Fatalf("the values are %q and %q", a, b)
	}
	l.wantTold(t, "Alpha")

	steps, revision := st.History().Len(), st.Revision()
	for _, ed := range []CellEdit{done("Tasks/a.md"), {"Tasks/a.md", "prop_title", TextValue("Other")}, {"Tasks/a.md", "p_num", EmptyValue()}} {
		if affected, err := st.SetCell(ed.RecordID, ed.PropID, ed.Value); err != nil || len(affected) > 0 {
			t.Fatalf("%s changed %q, %v", ed.PropID, affected, err)
		}
		l.wantTold(t, "Alpha")
	}
	if rec := st.RecordByPath("Tasks/a.md"); rec.Title != "Alpha" || rec.Props["p_num"].Number != 1 {
		t.Fatalf("the record is %+v", rec)
	}
	if st.History().Len() != steps {
		t.Error("there is a step to undo for what did not change")
	}
	if st.Revision() == revision {
		t.Error("the views go on to show what was entered")
	}

	// What does not change a value needs no reason.
	if _, err := st.SetCell("Tasks/a.md", "prop_status", TextValue("未开始")); err != nil {
		t.Fatal(err)
	}
	l.wantTold(t)

	if !st.RecordReadOnly("Tasks/a.md") || st.RecordReadOnly("Tasks/b.md") || st.RecordReadOnly("nowhere") {
		t.Error("the wrong records are read-only")
	}
	l.wantTold(t)
	if !st.RefuseEdit("Tasks/a.md") || st.RefuseEdit("Tasks/b.md") || st.RefuseEdit("nowhere") {
		t.Error("the wrong records are refused")
	}
	l.wantTold(t, "Alpha")

	clear(l.paths)
	if affected, err := st.SetCell("Tasks/a.md", "prop_status", TextValue("已完成")); err != nil || len(affected) != 1 {
		t.Fatalf("the unlocked record changed %q, %v", affected, err)
	}
	l.wantTold(t)
}

// A step of the history waits for the record that it is about.
func TestUndoAroundReadOnlyRecords(t *testing.T) {
	st, l := guarded(t)
	set := func(status string, paths ...string) {
		t.Helper()
		var edits []CellEdit
		for _, p := range paths {
			edits = append(edits, CellEdit{p, "prop_status", TextValue(status)})
		}
		if _, err := st.SetCellsBatch(edits); err != nil {
			t.Fatal(err)
		}
	}
	want := func(a, b string) {
		t.Helper()
		if gotA, gotB := st.status("Tasks/a.md"), st.status("Tasks/b.md"); gotA != a || gotB != b {
			t.Fatalf("the values are %q and %q, want %q and %q", gotA, gotB, a, b)
		}
	}
	set("进行中", "Tasks/a.md")
	set("已完成", "Tasks/a.md", "Tasks/b.md")

	l.paths["Tasks/a.md"] = true
	if affected, ok := st.Undo(); !ok || !slices.Equal(affected, []string{"Tasks/b.md"}) {
		t.Fatalf("undid %q, %v", affected, ok)
	}
	want("已完成", "未开始")
	l.wantTold(t, "Alpha")
	for range 2 {
		if affected, _ := st.Undo(); len(affected) > 0 || !st.History().CanUndo() {
			t.Fatalf("undid %q, can undo %v", affected, st.History().CanUndo())
		}
		want("已完成", "未开始")
		l.wantTold(t, "Alpha")
	}
	clear(l.paths)
	if affected, ok := st.Undo(); !ok || !slices.Equal(affected, []string{"Tasks/a.md"}) {
		t.Fatalf("undid %q, %v", affected, ok)
	}
	want("未开始", "未开始")

	l.paths["Tasks/a.md"] = true
	if affected, _ := st.Redo(); len(affected) > 0 || !st.History().CanRedo() {
		t.Fatalf("did %q again, can redo %v", affected, st.History().CanRedo())
	}
	l.wantTold(t, "Alpha")
	clear(l.paths)
	for range 2 {
		if _, ok := st.Redo(); !ok {
			t.Fatal("nothing to do again")
		}
	}
	want("已完成", "已完成")
	l.wantTold(t)
}

// A two-way relation changes on the side that can change.
func TestReadOnlySideOfARelation(t *testing.T) {
	forth := Property{ID: "p_next", Key: "next", Name: "Next", Type: PropRelation, Relation: &RelationConfig{TargetDB: "Tasks.db.md", SyncedPropID: "p_prev"}}
	back := Property{ID: "p_prev", Key: "prev", Name: "Previous", Type: PropRelation, Relation: &RelationConfig{TargetDB: "Tasks.db.md", SyncedPropID: "p_next"}}
	goals := Property{ID: "p_goals", Key: "goals", Name: "Goals", Type: PropRelation, Relation: &RelationConfig{TargetDB: "Goals.db.md", SyncedPropID: "p_tasks"}}
	st, l := guarded(t, forth, back, goals)

	l.paths["Tasks/b.md"] = true
	affected, err := st.SetCell("Tasks/a.md", "p_next", ListValue("[[Tasks/b]]", "[[Tasks/c]]"))
	slices.Sort(affected)
	if err != nil || !slices.Equal(affected, []string{"Tasks/a.md", "Tasks/c.md"}) {
		t.Fatalf("changed %q, %v", affected, err)
	}
	if b, c := st.RecordByPath("Tasks/b.md").Props["p_prev"].List, st.RecordByPath("Tasks/c.md").Props["p_prev"].List; len(b) > 0 || len(c) != 1 {
		t.Fatalf("the other sides are %q and %q", b, c)
	}
	l.wantTold(t, "Beta")

	other := NewDefault("Goals", SourceConfig{Type: SourceFolder})
	other.Properties = append(other.Properties, Property{ID: "p_tasks", Key: "tasks", Name: "Tasks", Type: PropRelation, Relation: &RelationConfig{TargetDB: "Tasks.db.md", SyncedPropID: "p_goals"}})
	text, err := EncodeDatabaseMarkdown(other, nil)
	if err != nil {
		t.Fatal(err)
	}
	root := st.spaceRoot
	for path, text := range map[string]string{"Goals.db.md": text, "Goals/g.md": "# Locked goal\n", "Goals/h.md": "# Other goal\n"} {
		if err := vault.Write(root, path, text); err != nil {
			t.Fatal(err)
		}
	}
	l.paths["Goals/g.md"] = true
	if _, err := st.SetCell("Tasks/a.md", "p_goals", ListValue("[[Goals/g]]", "[[Goals/h]]")); err != nil {
		t.Fatal(err)
	}
	l.wantTold(t, "Locked goal")
	if got, _ := vault.Read(root, "Goals/g.md"); got != "# Locked goal\n" {
		t.Errorf("the locked goal is %q", got)
	}
	if got, _ := vault.Read(root, "Goals/h.md"); !strings.Contains(got, "[[") {
		t.Errorf("the other goal is %q", got)
	}
}

// Changing a property changes how a read-only record is shown, not its
// document.
func TestPropertiesChangeAroundReadOnlyRecords(t *testing.T) {
	st, l := guarded(t)
	l.paths["Tasks/a.md"] = true
	want := func(affected []string, ok bool, kind ValueKind) {
		t.Helper()
		slices.Sort(affected)
		if !ok || !slices.Equal(affected, []string{"Tasks/b.md", "Tasks/c.md"}) {
			t.Fatalf("changed %q, %v", affected, ok)
		}
		if got := st.RecordByPath("Tasks/a.md").Props["p_num"].Kind; got != kind {
			t.Fatalf("the read-only record has a value of kind %v, want %v", got, kind)
		}
		l.wantTold(t)
	}
	changed := func(affected []string, err error) ([]string, bool) { return affected, err == nil }

	affected, ok := changed(st.UpdateProperty(Property{ID: "p_num", Key: "num", Name: "Number", Type: PropText}))
	want(affected, ok, ValText)
	affected, ok = st.Undo()
	want(affected, ok, ValNumber)
	affected, ok = st.Redo()
	want(affected, ok, ValText)
	affected, ok = st.Undo()
	want(affected, ok, ValNumber)
	affected, ok = changed(st.DeleteProperty("p_num"))
	want(affected, ok, EmptyValue().Kind)
	affected, ok = st.Undo()
	want(affected, ok, ValNumber)
}

// A card that keeps its value also keeps its place.
func TestReadOnlyCardKeepsItsPlace(t *testing.T) {
	st, l := guarded(t)
	view := st.Database().Views[0].ID
	order := func() []string {
		v, _ := st.Database().ViewByID(view)
		return v.ManualOrder
	}
	first := []string{"Tasks/a.md", "Tasks/b.md", "Tasks/c.md"}
	if err := st.SetManualOrder(view, first); err != nil {
		t.Fatal(err)
	}
	drop := []CellEdit{{"Tasks/a.md", "prop_status", TextValue("已完成")}}
	second := []string{"Tasks/b.md", "Tasks/a.md", "Tasks/c.md"}

	l.paths["Tasks/a.md"] = true
	if affected, err := st.SetCellsAndManualOrder(drop, view, second); err != nil || len(affected) > 0 {
		t.Fatalf("changed %q, %v", affected, err)
	}
	if got := order(); !slices.Equal(got, first) {
		t.Fatalf("the order is %q", got)
	}
	l.wantTold(t, "Alpha")

	// Its place alone is not in its document.
	if _, err := st.SetCellsAndManualOrder(nil, view, second); err != nil || !slices.Equal(order(), second) {
		t.Fatalf("the order is %q, %v", order(), err)
	}
	l.wantTold(t)
	if _, ok := st.Undo(); !ok || !slices.Equal(order(), first) {
		t.Fatalf("the order is %q after undo", order())
	}

	clear(l.paths)
	if _, err := st.SetCellsAndManualOrder(drop, view, second); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		name  string
		do    func() ([]string, bool)
		value string
		order []string
	}{{"undo", st.Undo, "未开始", first}, {"redo", st.Redo, "已完成", second}} {
		value, was := st.status("Tasks/a.md"), order()
		l.paths["Tasks/a.md"] = true
		step.do()
		if st.status("Tasks/a.md") != value || !slices.Equal(order(), was) {
			t.Fatalf("%s: %q in %q", step.name, st.status("Tasks/a.md"), order())
		}
		l.wantTold(t, "Alpha")
		clear(l.paths)
		step.do()
		if st.status("Tasks/a.md") != step.value || !slices.Equal(order(), step.order) {
			t.Fatalf("%s: %q in %q", step.name, st.status("Tasks/a.md"), order())
		}
	}
}

// Whatever happens to a database, the document of a read-only record is not
// among those to write, and only a change of its properties changes its values.
func TestReadOnlyRecordsNeverChange(t *testing.T) {
	rnd := rand.New(rand.NewPCG(7, 11))
	for range 60 {
		st, l := guarded(t)
		paths := []string{"Tasks/a.md", "Tasks/b.md", "Tasks/c.md"}
		view := st.Database().Views[0].ID
		var log []string
		for range 40 {
			before := map[string]*Record{}
			for p, on := range l.paths {
				if on {
					before[p] = st.RecordByPath(p).Clone()
				}
			}
			var affected []string
			schema := false
			edit := func() CellEdit {
				p := paths[rnd.IntN(len(paths))]
				switch rnd.IntN(3) {
				case 0:
					return CellEdit{p, "prop_status", TextValue([]string{"未开始", "进行中", "已完成"}[rnd.IntN(3)])}
				case 1:
					return CellEdit{p, "p_num", NumberValue(float64(rnd.IntN(4)))}
				}
				return CellEdit{p, "prop_title", TextValue(fmt.Sprint("Title ", rnd.IntN(4)))}
			}
			var err error
			switch op := rnd.IntN(8); op {
			case 0:
				p := paths[rnd.IntN(len(paths))]
				l.paths[p] = !l.paths[p]
				log = append(log, fmt.Sprint("lock ", p, l.paths[p]))
				continue
			case 1, 2:
				affected, err = st.SetCellsBatch([]CellEdit{edit(), edit(), edit()})
			case 3:
				order := slices.Clone(paths)
				rnd.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
				affected, err = st.SetCellsAndManualOrder([]CellEdit{edit()}, view, order)
			case 4, 5:
				affected, _ = st.Undo()
				schema = true
			case 6:
				affected, _ = st.Redo()
				schema = true
			case 7:
				kind := []PropertyType{PropNumber, PropText}[rnd.IntN(2)]
				affected, err = st.UpdateProperty(Property{ID: "p_num", Key: "num", Name: "Number", Type: kind})
				schema = true
			}
			if err != nil {
				t.Fatal(err)
			}
			log = append(log, fmt.Sprintf("changed %q", affected))
			for p, was := range before {
				now := st.RecordByPath(p)
				if slices.Contains(affected, p) {
					t.Fatalf("%s is to be written after %q", p, log)
				}
				if schema {
					// Its number shows as the property now says.
					delete(was.Props, "p_num")
					now = now.Clone()
					delete(now.Props, "p_num")
				}
				if now.Title != was.Title || !maps.EqualFunc(now.Props, was.Props, Value.Equal) {
					t.Fatalf("%s was %+v and is %+v after %q", p, was, now, log)
				}
			}
		}
	}
}
