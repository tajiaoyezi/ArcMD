package app

import (
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/database"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
)

func writeSpaceFiles(t *testing.T, sp *space.Space, files map[string]string) {
	t.Helper()
	for rel, text := range files {
		if err := vault.Write(sp.Root, rel, text); err != nil {
			t.Fatal(err)
		}
	}
}

func encodedDatabase(t *testing.T, dir string, db *database.Database) string {
	t.Helper()
	text, err := database.EncodeDatabaseMarkdownRelative(dir, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func readDatabase(t *testing.T, sp *space.Space, rel string) *database.Database {
	t.Helper()
	text, err := vault.Read(sp.Root, rel)
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.DecodeDatabaseMarkdown(text)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// Pages that show a database, and databases that relate to its records, still
// find it and them when it, or a folder it is in, gets another name or place.
// The order of its rows and its title come along even when it is not open.
func TestWhatNamesADatabaseFollowsIt(t *testing.T) {
	for _, shown := range []string{"open", "closed"} {
		for _, how := range []string{"title", "sidebar", "outside", "folder", "parent"} {
			if shown == "closed" && how == "title" {
				continue // the title is edited in the open database
			}
			t.Run(shown+" "+how, func(t *testing.T) {
				a, tt := newTestApp(t)
				sp := a.state.ActiveSpace()
				from, to := "Work/Tasks", "Work/Plan"
				switch how {
				case "folder":
					to = "Journal/Tasks"
				case "parent":
					to = "Job/Tasks"
				}
				tasks := database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder})
				tasks.Properties = append(tasks.Properties,
					database.Property{ID: "p_goals", Key: "goals", Name: "Goals", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: "Goals.db.md", SyncedPropID: "p_tasks"}},
					database.Property{ID: "p_next", Key: "next", Name: "Next", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: from + ".db.md"}},
				)
				tasks.Views[0].ManualOrder = []string{from + "/c.md", from + "/a.md", from + "/b.md"}
				goals := database.NewDefault("Goals", database.SourceConfig{Type: database.SourceFolder})
				goals.Properties = append(goals.Properties, database.Property{ID: "p_tasks", Key: "tasks", Name: "Tasks", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: from + ".db.md", SyncedPropID: "p_goals"}})
				rows := database.NewDefault("Rows", database.SourceConfig{Type: database.SourceInline})
				rows.Properties = append(rows.Properties, database.Property{ID: "p_task", Key: "task", Name: "Task", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: from}})
				rows.InlineRows = []*database.Record{{ID: "r1", Title: "One", Props: map[string]database.Value{"p_task": database.ListValue(from + "/b")}}}
				all := database.NewDefault("All", database.SourceConfig{Type: database.SourceFolder, Dir: from})
				embed := func(target string) string {
					return "# Page\n\n" + editor.FormatDatabaseEmbed(editor.DatabaseEmbedSpec{Target: target, ViewID: tasks.Views[0].ID, Height: 300}, "| Name |\n| --- |\n| [Task a](Tasks/a.md) |") + "\n\nAfter.\n"
				}
				writeSpaceFiles(t, sp, map[string]string{
					"Work/Tasks.db.md":     encodedDatabase(t, "Work", tasks),
					"Work/Tasks/a.md":      "---\nnext:\n  - \"[[Work/Tasks/b]]\"\n---\n\n# Task a\n",
					"Work/Tasks/b.md":      "---\ngoals:\n  - \"[[Goals/g]]\"\n---\n\n# Task b\n",
					"Work/Tasks/c.md":      "# Task c\n",
					"Goals.db.md":          encodedDatabase(t, "", goals),
					"Goals/g.md":           "---\ntasks:\n  - \"[[Work/Tasks/b]]\"\n---\n\n# Goal g\n",
					"Rows.db.md":           encodedDatabase(t, "", rows),
					"All.db.md":            encodedDatabase(t, "", all),
					"Pages/root.md":        embed(from + ".db.md"),
					"Pages/relative.md":    embed("../" + from + ".db.md"),
					"Work/beside.md":       embed("Tasks.db.md"),
					"Pages/elsewhere.md":   "# Other\n\n[[Tasks]]\n",
					"Pages/unchanged.md":   "# Other\n\nTasks.db.md\n",
					"Pages/withouttype.md": embed(from),
				})
				a.refreshTree()
				a.open("Pages/root.md")
				tt.Frame()
				if shown == "open" {
					a.openSplit(sp, "Goals.db.md", false, false)
					a.openSplit(sp, from+".db.md", false, false)
					tt.Frame()
				}
				unchanged, _ := vault.Read(sp.Root, "Pages/unchanged.md")

				rename := func(rel, name string) {
					a.startRename(rel)
					a.newName = name
					a.commitRename()
				}
				switch how {
				case "title":
					if err := a.renameDatabaseTitle(sp, a.residentDocument(sp.ID, from+".db.md"), "Plan"); err != nil {
						t.Fatal(err)
					}
				case "sidebar":
					rename(from+".db.md", "Plan")
				case "outside":
					if err := os.Rename(filepath.Join(sp.Root, "Work", "Tasks.db.md"), filepath.Join(sp.Root, "Work", "Plan.db.md")); err != nil {
						t.Fatal(err)
					}
					a.filesChanged(sp.ID, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: from + ".db.md", Path: to + ".db.md"}})
				case "folder":
					a.moveInto(from+".db.md", "Journal")
				case "parent":
					rename("Work", "Job")
				}
				tt.Frame()
				if !a.flush() {
					t.Fatalf("not saved: %v", a.notices)
				}
				tt.Frame()

				db := readDatabase(t, sp, to+".db.md")
				if want := vault.Title(to + ".db.md"); db.Title != want {
					t.Errorf("the title is %q", db.Title)
				}
				if got, want := db.Views[0].ManualOrder, []string{to + "/c.md", to + "/a.md", to + "/b.md"}; !slices.Equal(got, want) {
					t.Errorf("the order is %q", got)
				}
				if got := db.Properties[len(db.Properties)-1].Relation.TargetDB; got != to+".db.md" {
					t.Errorf("the relation to itself has %q", got)
				}
				if got := readDatabase(t, sp, "Goals.db.md"); got.Properties[len(got.Properties)-1].Relation.TargetDB != to+".db.md" {
					t.Errorf("the relation has %q", got.Properties[len(got.Properties)-1].Relation.TargetDB)
				}
				if got := readDatabase(t, sp, "Rows.db.md"); got.Properties[len(got.Properties)-1].Relation.TargetDB != to || !slices.Equal(got.InlineRows[0].Props["p_task"].List, []string{to + "/b"}) {
					t.Errorf("the rows have %q and %q", got.Properties[len(got.Properties)-1].Relation.TargetDB, got.InlineRows[0].Props["p_task"].List)
				}
				if got := readDatabase(t, sp, "All.db.md").Source.Dir; got != to {
					t.Errorf("the other database reads %q", got)
				}
				for rel, link := range map[string]string{to + "/a.md": "next:\n  - \"[[" + to + "/b]]\"", "Goals/g.md": "tasks:\n  - \"[[" + to + "/b]]\""} {
					if text, err := vault.Read(sp.Root, rel); err != nil || !strings.Contains(text, link) {
						t.Errorf("%s has %q, %v", rel, text, err)
					}
				}
				beside := "Work/beside.md"
				if how == "parent" {
					beside = "Job/beside.md"
				}
				for _, rel := range []string{"Pages/root.md", "Pages/relative.md", "Pages/withouttype.md", beside} {
					text, err := vault.Read(sp.Root, rel)
					if err != nil {
						t.Fatal(err)
					}
					d := a.openDoc(sp, rel, text, false)
					shows := false
					for _, b := range d.ed.Doc.Blocks {
						if spec, snap, ok := editor.ParseDatabaseEmbed(b.Text()); ok {
							_, target, found := a.resolveDatabaseRef(d, spec.Target)
							shows = found && target == to+".db.md" && spec.ViewID == tasks.Views[0].ID && spec.Height == 300
							if link := docRelativeURL(path.Dir(rel), to+"/a.md"); !strings.Contains(snap, "("+link+")") {
								t.Errorf("the table in %s is %q, without %s", rel, snap, link)
							}
						}
					}
					if !shows || !strings.Contains(text, "After.") {
						t.Errorf("%s has %q", rel, text)
					}
				}
				if text, _ := vault.Read(sp.Root, "Pages/unchanged.md"); text != unchanged {
					t.Errorf("the page without a database has %q", text)
				}
			})
		}
	}
}

// A database takes the folder of its records along to another space, whatever
// the names there, and brings it back.
func TestRecordsFollowTheirDatabaseToAnotherSpace(t *testing.T) {
	for _, shown := range []string{"open", "closed"} {
		for _, how := range []string{"menu", "group", "library", "taken", "folder taken"} {
			t.Run(shown+" "+how, func(t *testing.T) {
				a, tt := newTestApp(t)
				src := a.state.ActiveSpace()
				dst := a.state.Add("Other", t.TempDir())
				from, to := "Work/Tasks", "Tasks"
				tasks := database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder})
				tasks.Properties = append(tasks.Properties, database.Property{ID: "p_next", Key: "next", Name: "Next", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: from + ".db.md"}})
				tasks.Views[0].ManualOrder = []string{from + "/c.md", from + "/a.md", from + "/b.md"}
				writeSpaceFiles(t, src, map[string]string{
					"Work/Tasks.db.md": encodedDatabase(t, "Work", tasks),
					"Work/Tasks/a.md":  "---\nnext:\n  - \"[[Work/Tasks/b]]\"\n---\n\n# Task a\n\n![Shot](../shot.png)\n",
					"Work/Tasks/b.md":  "# Task b\n",
					"Work/Tasks/c.md":  "# Task c\n",
					"Work/shot.png":    "a picture",
					"Work/Notes.md":    "# Notes\n",
				})
				switch how {
				case "taken":
					to = "Tasks 2"
					writeSpaceFiles(t, dst, map[string]string{"Tasks.db.md": encodedDatabase(t, "", database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder})), "Tasks/other.md": "# Other\n"})
				case "folder taken":
					to = "Tasks 2"
					writeSpaceFiles(t, dst, map[string]string{"Tasks/other.md": "# Other\n"})
				}
				a.refreshTree()
				a.state.ToggleFavorite(src.ID, from+"/b.md")
				var db, record *document
				if shown == "open" {
					a.open(from + ".db.md")
					db = a.doc
					a.openSplit(src, from+"/a.md", false, false)
					record = a.doc
				}
				tt.Frame()

				switch how {
				case "group":
					a.moveGroupAcross(src.ID, []string{from + ".db.md", "Work/Notes.md"}, dst.ID, "")
				case "library":
					a.dropInLibrary(cardDragged{space: src.ID, rel: from + ".db.md"}, dst, "")
				default:
					a.moveAcross(src.ID, from+".db.md", dst.ID, "")
				}
				tt.Frame()
				check := func(sp, was *space.Space, now, before string) {
					t.Helper()
					if !a.flush() {
						t.Fatalf("not saved: %v", a.notices)
					}
					for _, rel := range []string{before + ".db.md", before + "/a.md", before} {
						if _, err := os.Stat(filepath.Join(was.Root, rel)); !os.IsNotExist(err) {
							t.Errorf("%s still is there: %v", rel, err)
						}
					}
					store, err := database.Open(sp.Root, now+".db.md", nil)
					if err != nil {
						t.Fatal(err)
					}
					if got := len(store.Records()); got != 3 {
						t.Errorf("there are %d records", got)
					}
					got := store.Database()
					if want := []string{now + "/c.md", now + "/a.md", now + "/b.md"}; !slices.Equal(got.Views[0].ManualOrder, want) {
						t.Errorf("the order is %q", got.Views[0].ManualOrder)
					}
					if target := got.Properties[len(got.Properties)-1].Relation.TargetDB; target != now+".db.md" {
						t.Errorf("the relation to itself has %q", target)
					}
					text, err := vault.Read(sp.Root, now+"/a.md")
					if err != nil || !strings.Contains(text, "[["+now+"/b]]") {
						t.Errorf("the record has %q, %v", text, err)
					}
					d := a.openDoc(sp, now+"/a.md", text, false)
					for _, url := range d.ed.ImageURLs() {
						full, err := resolveSpaceImage(sp, d.rel, url)
						if err != nil {
							t.Errorf("the picture %s: %v", url, err)
						} else if data, err := os.ReadFile(full); err != nil || string(data) != "a picture" {
							t.Errorf("the picture %s has %q, %v", url, data, err)
						}
					}
					if a.state.FavoriteIndex(sp.ID, now+"/b.md") < 0 {
						t.Errorf("the favorites are %+v", a.state.Favorites)
					}
					if db != nil {
						if db.space != sp || db.rel != now+".db.md" || record.space != sp || record.rel != now+"/a.md" {
							t.Fatalf("%s and %s are open", db.rel, record.rel)
						}
						if got := len(db.dbView.Store.Records()); got != 3 {
							t.Errorf("the open database has %d records", got)
						}
						rec := db.dbView.Store.RecordByPath(now + "/c.md")
						if rec == nil {
							t.Fatal("no record c")
						}
						affected, err := db.dbView.Store.SetCell(rec.ID, "prop_status", database.TextValue("进行中"))
						if err != nil {
							t.Fatal(err)
						}
						a.syncDatabaseEditsToDocs(sp, db, db.dbView.Store, affected)
						if text, err := vault.Read(sp.Root, now+"/c.md"); err != nil || !strings.Contains(text, "进行中") {
							t.Errorf("the edited record has %q, %v", text, err)
						}
					}
				}
				check(dst, src, to, from)
				if err := tt.Click("撤销"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				back := from
				if to != "Tasks" {
					back = "Work/" + to
				}
				check(src, dst, back, to)
			})
		}
	}
}

// The pictures of the records still show when their database moves to another
// folder.
func TestRecordPicturesFollowTheirDatabase(t *testing.T) {
	for _, shown := range []string{"open", "closed"} {
		t.Run(shown, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			_, dbRel := seedAppDatabase(t, a, "Tasks")
			writeSpaceFiles(t, sp, map[string]string{
				"assets/shared.png":       "shared",
				"Tasks/assets/beside.png": "beside",
				"Tasks/a.md":              "# Task a\n\n![One](../assets/shared.png)\n\n![Two](assets/beside.png)\n",
			})
			if err := os.MkdirAll(filepath.Join(sp.Root, "Work", "Deep"), 0o755); err != nil {
				t.Fatal(err)
			}
			a.refreshTree()
			if shown == "open" {
				a.open(dbRel)
				a.openSplit(sp, "Tasks/a.md", false, false)
			}
			tt.Frame()
			a.moveInto(dbRel, "Work/Deep")
			tt.Frame()
			text, err := vault.Read(sp.Root, "Work/Deep/Tasks/a.md")
			if err != nil {
				t.Fatal(err)
			}
			d := a.openDoc(sp, "Work/Deep/Tasks/a.md", text, false)
			if urls := d.ed.ImageURLs(); len(urls) != 2 {
				t.Fatalf("the pictures are %q", urls)
			}
			for i, want := range []string{"shared", "beside"} {
				url := d.ed.ImageURLs()[i]
				full, err := resolveSpaceImage(sp, d.rel, url)
				if err != nil {
					t.Errorf("the picture %s: %v", url, err)
				} else if data, err := os.ReadFile(full); err != nil || string(data) != want {
					t.Errorf("the picture %s has %q, %v", url, data, err)
				}
			}
			if live := a.residentDocument(sp.ID, "Work/Deep/Tasks/a.md"); shown == "open" && (live == nil || !slices.Equal(live.ed.ImageURLs(), d.ed.ImageURLs()) || live.hasUnsavedChanges()) {
				t.Errorf("the open record has %v", live)
			}
		})
	}
}

// relatedDatabases writes two databases whose records relate to each other. It
// returns what a page says that shows one of them, with a table that has a link
// to its record a.
func relatedDatabases(t *testing.T, sp *space.Space, one, two string) (page func(target, link string) string) {
	t.Helper()
	related := func(name, other string) string {
		db := database.NewDefault(path.Base(name), database.SourceConfig{Type: database.SourceFolder})
		db.Properties = append(db.Properties, database.Property{ID: "p_other", Key: "other", Name: "Other", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: other + ".db.md", SyncedPropID: "p_other"}})
		db.Views[0].ManualOrder = []string{name + "/b.md", name + "/a.md"}
		return encodedDatabase(t, parentDir(name), db)
	}
	files := map[string]string{one + ".db.md": related(one, two), two + ".db.md": related(two, one)}
	for name, other := range map[string]string{one: two, two: one} {
		files[name+"/a.md"] = "---\nother:\n  - \"[[" + other + "/a]]\"\n---\n\n# Record a\n"
		files[name+"/b.md"] = "# Record b\n"
	}
	writeSpaceFiles(t, sp, files)
	return func(target, link string) string {
		return "# Page\n\n" + editor.FormatDatabaseEmbed(editor.DatabaseEmbedSpec{Target: target, Height: 300}, "| Name |\n| --- |\n| [Record a]("+link+") |") + "\n\nAfter.\n"
	}
}

// checkRelated has the databases of relatedDatabases, which are at one and two
// now, still know each other, their records and the order of these.
func checkRelated(t *testing.T, sp *space.Space, one, two string) {
	t.Helper()
	for name, other := range map[string]string{one: two, two: one} {
		db := readDatabase(t, sp, name+".db.md")
		if got := db.Properties[len(db.Properties)-1].Relation.TargetDB; got != other+".db.md" {
			t.Errorf("%s relates to %q, not to %s", name, got, other)
		}
		if got := db.Views[0].ManualOrder; !slices.Equal(got, []string{name + "/b.md", name + "/a.md"}) {
			t.Errorf("the order of %s is %q", name, got)
		}
		if db.Title != path.Base(name) {
			t.Errorf("the title of %s is %q", name, db.Title)
		}
		if text, err := vault.Read(sp.Root, name+"/a.md"); err != nil || !strings.Contains(text, "[["+other+"/a]]") {
			t.Errorf("the record of %s has %q, %v", name, text, err)
		}
	}
}

func spaceFiles(t *testing.T, sp *space.Space) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(sp.Root, func(full string, e os.DirEntry, err error) error {
		rel, _ := filepath.Rel(sp.Root, full)
		if err != nil || e.IsDir() || strings.HasPrefix(rel, ".arcmd") {
			return err
		}
		data, err := os.ReadFile(full)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func checkSpaceFiles(t *testing.T, sp *space.Space, want map[string]string) {
	t.Helper()
	got := spaceFiles(t, sp)
	for rel, text := range want {
		if now, ok := got[rel]; !ok || now != text {
			t.Errorf("%s has %q, before %q", rel, now, text)
		}
	}
	for rel := range got {
		if _, ok := want[rel]; !ok {
			t.Errorf("%s is new", rel)
		}
	}
}

func renameInList(a *App, rel, name string) {
	a.startRename(rel)
	a.newName = name
	a.commitRename()
}

// A locked document stays as it is, open or not, when a database gets another
// name. What moves along follows all the same.
func TestLockedDocumentsDoNotFollowADatabase(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	page := relatedDatabases(t, sp, "Work/Tasks", "Goals")
	for _, rel := range []string{"Pages/open.md", "Pages/closed.md", "Pages/free.md"} {
		writeSpaceFiles(t, sp, map[string]string{rel: page("Work/Tasks.db.md", "../Work/Tasks/a.md")})
	}
	locked := []string{"Pages/open.md", "Pages/closed.md", "Goals.db.md", "Goals/a.md", "Work/Tasks/a.md"}
	for _, rel := range locked {
		sp.SetReadOnly(rel, true)
	}
	a.refreshTree()
	a.open("Pages/open.md")
	tt.Frame()
	before, shown := spaceFiles(t, sp), a.doc.text()
	renameInList(a, "Work/Tasks.db.md", "Plan")
	tt.Frame()
	if !a.flush() {
		t.Fatalf("not saved: %v", a.notices)
	}
	now := spaceFiles(t, sp)
	for _, rel := range locked[:4] {
		if now[rel] != before[rel] {
			t.Errorf("the locked %s has %q", rel, now[rel])
		}
	}
	if a.doc.text() != shown || a.doc.hasUnsavedChanges() {
		t.Errorf("the open page has %q", a.doc.text())
	}
	if !strings.Contains(now["Pages/free.md"], "Work/Plan.db.md") {
		t.Errorf("the free page has %q", now["Pages/free.md"])
	}
	if !strings.Contains(now["Work/Plan/a.md"], "[[Goals/a]]") || !sp.IsReadOnly("Work/Plan/a.md") {
		t.Errorf("the locked record that went along has %q", now["Work/Plan/a.md"])
	}
}

// Undoing in an open page does not bring back the former name of a database.
func TestUndoKeepsTheNameOfADatabase(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	page := relatedDatabases(t, sp, "Work/Tasks", "Goals")
	writeSpaceFiles(t, sp, map[string]string{"Pages/page.md": page("Work/Tasks.db.md", "../Work/Tasks/a.md")})
	a.refreshTree()
	a.open("Pages/page.md")
	tt.Frame()
	a.doc.ed.SetSelection(0, 0)
	a.doc.ed.ReplaceText(nil, "Typed ")
	renameInList(a, "Work/Tasks.db.md", "Plan")
	tt.Frame()
	for _, step := range []struct {
		do    func()
		typed bool
	}{{func() {}, true}, {a.doc.ed.Undo, false}, {a.doc.ed.Redo, true}} {
		step.do()
		if !a.flush() {
			t.Fatalf("not saved: %v", a.notices)
		}
		text, err := vault.Read(sp.Root, "Pages/page.md")
		if err != nil || strings.Contains(text, "Typed ") != step.typed || !strings.Contains(text, `"target":"Work/Plan.db.md"`) || strings.Contains(text, "Tasks") {
			t.Errorf("the page has %q, %v", text, err)
		}
	}
}

// Records that relate to one that gets another name still do, and it keeps its
// place among the others.
func TestRelationsFollowTheNameOfARecord(t *testing.T) {
	for _, shown := range []string{"open", "closed"} {
		t.Run(shown, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			relatedDatabases(t, sp, "Work/Tasks", "Goals")
			// A value may be the path alone, in a document and in a table.
			plan := database.NewDefault("Plan", database.SourceConfig{Type: database.SourceInline})
			plan.Properties = append(plan.Properties, database.Property{ID: "p_other", Key: "other", Name: "Other", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: "Work/Tasks.db.md"}})
			plan.InlineRows = []*database.Record{{ID: "r1", Title: "One", Props: map[string]database.Value{"p_other": database.ListValue("Work/Tasks/a", "Work/Tasks/b")}}}
			writeSpaceFiles(t, sp, map[string]string{
				"Plan.db.md": encodedDatabase(t, "", plan),
				"Goals/c.md": "---\nother:\n  - Work/Tasks/a\n---\n\n# Record c\n",
			})
			a.refreshTree()
			if shown == "open" {
				a.open("Work/Tasks.db.md")
				a.openSplit(sp, "Goals/a.md", false, false)
				a.openSplit(sp, "Plan.db.md", false, false)
			}
			tt.Frame()
			renameInList(a, "Work/Tasks/a.md", "done")
			tt.Frame()
			if !a.flush() {
				t.Fatalf("not saved: %v", a.notices)
			}
			if got := readDatabase(t, sp, "Work/Tasks.db.md").Views[0].ManualOrder; !slices.Equal(got, []string{"Work/Tasks/b.md", "Work/Tasks/done.md"}) {
				t.Errorf("the order is %q", got)
			}
			for rel, want := range map[string]string{"Goals/a.md": "[[Work/Tasks/done]]", "Goals/c.md": "- Work/Tasks/done\n"} {
				if text, err := vault.Read(sp.Root, rel); err != nil || !strings.Contains(text, want) {
					t.Errorf("%s has %q, %v", rel, text, err)
				}
			}
			if got := readDatabase(t, sp, "Plan.db.md").InlineRows[0].Props["p_other"].List; !slices.Equal(got, []string{"Work/Tasks/done", "Work/Tasks/b"}) {
				t.Errorf("the row in the table relates to %q", got)
			}
		})
	}
}

// A database that cannot go somewhere with its records stays with them.
func TestDatabaseStaysWithItsRecords(t *testing.T) {
	for name, try := range map[string]func(a *App) (told string){
		"name of another folder": func(a *App) string {
			renameInList(a, "Work/Tasks.db.md", "Plan")
			return "重命名 Tasks.db.md 失败"
		},
		"title of another folder": func(a *App) string {
			_ = a.renameDatabaseTitle(a.state.ActiveSpace(), a.doc, "Plan")
			return "重命名 Tasks.db.md 失败"
		},
		"place with such a folder": func(a *App) string {
			a.moveInto("Work/Tasks.db.md", "Journal")
			return "移动 Tasks.db.md 失败"
		},
		"its own folder": func(a *App) string {
			a.placeEntry("Work/Tasks.db.md", "Work/Tasks", 0)
			return "数据库不能移到存放自己记录的文件夹里。"
		},
		"folder in its own": func(a *App) string {
			a.placeEntries([]string{"Work/Tasks.db.md", "Goals.db.md"}, "Work/Tasks/Done", 0)
			return "数据库不能移到存放自己记录的文件夹里。"
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			relatedDatabases(t, sp, "Work/Tasks", "Goals")
			writeSpaceFiles(t, sp, map[string]string{"Work/Plan/other.md": "# Other\n", "Journal/Tasks/other.md": "# Other\n", "Work/Tasks/Done/old.md": "# Old\n"})
			a.refreshTree()
			a.open("Work/Tasks.db.md")
			tt.Frame()
			a.flush()
			tt.Frame()
			before := spaceFiles(t, sp)
			told := try(a)
			tt.Frame()
			if !tt.HasText(told) {
				t.Errorf("told %q", tt.Texts())
			}
			a.flush()
			if name == "folder in its own" { // where the other one can go
				checkRelated(t, sp, "Work/Tasks", "Work/Tasks/Done/Goals")
			} else {
				checkSpaceFiles(t, sp, before)
			}
			if a.doc == nil || a.doc.rel != "Work/Tasks.db.md" || len(a.doc.dbView.Store.Records()) != 2 || a.doc.dbView.Store.Database().Title != "Tasks" {
				t.Errorf("the open document is %s with %d records", a.doc.rel, len(a.doc.dbView.Store.Records()))
			}
		})
	}
}

// Another program gives a database another name and place at once. The records
// follow, with their pictures.
func TestRecordsFollowADatabaseMovedElsewhere(t *testing.T) {
	for _, autosave := range []bool{true, false} {
		a, tt := newTestApp(t)
		a.prefs.NoAutosave = !autosave
		sp := a.state.ActiveSpace()
		relatedDatabases(t, sp, "Work/Tasks", "Goals")
		writeSpaceFiles(t, sp, map[string]string{"Work/shot.png": "a picture", "Work/Tasks/b.md": "# Record b\n\n![Shot](../shot.png)\n", "Journal/Later/x.md": "# X\n"})
		a.refreshTree()
		tt.Frame()
		if err := os.Rename(filepath.Join(sp.Root, "Work", "Tasks.db.md"), filepath.Join(sp.Root, "Journal", "Later", "Plan.db.md")); err != nil {
			t.Fatal(err)
		}
		a.filesChanged(sp.ID, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: "Work/Tasks.db.md", Path: "Journal/Later/Plan.db.md"}})
		tt.Frame()
		checkRelated(t, sp, "Journal/Later/Plan", "Goals")
		if !autosave {
			continue // moving pictures takes that all is saved
		}
		text, err := vault.Read(sp.Root, "Journal/Later/Plan/b.md")
		if err != nil {
			t.Fatal(err)
		}
		d := a.openDoc(sp, "Journal/Later/Plan/b.md", text, false)
		for _, url := range d.ed.ImageURLs() {
			if full, err := resolveSpaceImage(sp, d.rel, url); err != nil {
				t.Errorf("the picture %s: %v", url, err)
			} else if data, err := os.ReadFile(full); err != nil || string(data) != "a picture" {
				t.Errorf("the picture %s has %q, %v", url, data, err)
			}
		}
	}
}

// Where the disk takes Tasks and tasks for the same, another program that only
// writes the name of a database with other letters leaves the folder as it was.
// What is kept by path stays with the records either way.
func TestRecordsOfADatabaseWrittenWithOtherLetters(t *testing.T) {
	for how, rename := range map[string]func(a *App, sp *space.Space){
		"by ArcMD": func(a *App, _ *space.Space) { renameInList(a, "Tasks.db.md", "tasks") },
		"elsewhere": func(a *App, sp *space.Space) {
			if err := os.Rename(filepath.Join(sp.Root, "Tasks.db.md"), filepath.Join(sp.Root, "tasks.db.md")); err != nil {
				t.Fatal(err)
			}
			a.filesChanged(sp.ID, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: "Tasks.db.md", Path: "tasks.db.md"}})
		},
	} {
		t.Run(how, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			relatedDatabases(t, sp, "Tasks", "Goals")
			a.refreshTree()
			a.open("Tasks/a.md")
			a.togglePin(sp, "Tasks/a.md")
			a.open("Tasks.db.md")
			tt.Frame()
			rename(a, sp)
			tt.Frame()
			files := spaceFiles(t, sp)
			if files["tasks.db.md"] == "" || len(sp.Pins) != 1 || files[sp.Pins[0]] == "" || a.residentDocument(sp.ID, sp.Pins[0]) == nil {
				t.Errorf("pinned are %q; the space has %q", sp.Pins, slices.Sorted(maps.Keys(files)))
			}
		})
	}
}

// ArcMD hears of its own renaming when there is another database at the old
// place already. That one stays as it is.
func TestLateNewsOfADatabaseChangesNothing(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	page := relatedDatabases(t, sp, "Work/Tasks", "Goals")
	a.refreshTree()
	renameInList(a, "Work/Tasks.db.md", "Plan")
	tt.Frame()
	checkRelated(t, sp, "Work/Plan", "Goals")
	relatedDatabases(t, sp, "Work/Tasks", "Again")
	writeSpaceFiles(t, sp, map[string]string{"Pages/page.md": page("Work/Tasks.db.md", "../Work/Tasks/a.md")})
	a.refreshTree()
	tt.Frame()
	before := spaceFiles(t, sp)
	a.filesChanged(sp.ID, []mygo.FileEvent{
		{Op: mygo.FileRename, OldPath: "Work/Tasks.db.md", Path: "Work/Plan.db.md"},
		{Op: mygo.FileRename, OldPath: "Work/Tasks", Path: "Work/Plan"},
	})
	tt.Frame()
	checkSpaceFiles(t, sp, before)
}

// Databases that relate to each other move to another space together, and back,
// also when one gets the name that the other had.
func TestRelatedDatabasesMoveTogether(t *testing.T) {
	for _, c := range []struct{ name, one, two, oneThere, twoThere, oneBack, twoBack string }{
		{"free", "Work/Tasks", "Goals", "Tasks", "Goals", "Work/Tasks", "Goals"},
		{"taken", "Work/Tasks", "Goals", "Tasks 2", "Goals", "Work/Tasks 2", "Goals"},
		{"same", "Work/Tasks", "Tasks", "Tasks", "Tasks 2", "Work/Tasks", "Tasks 2"},
	} {
		for _, shown := range []string{"open", "closed"} {
			t.Run(c.name+" "+shown, func(t *testing.T) {
				a, tt := newTestApp(t)
				src := a.state.ActiveSpace()
				dst := a.state.Add("Other", t.TempDir())
				page := relatedDatabases(t, src, c.one, c.two)
				writeSpaceFiles(t, src, map[string]string{"Work/page.md": page("Tasks.db.md", "Tasks/a.md")})
				if c.name == "taken" {
					writeSpaceFiles(t, dst, map[string]string{"Tasks.db.md": encodedDatabase(t, "", database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder}))})
				}
				a.refreshTree()
				if shown == "open" {
					a.open(c.one + ".db.md")
					a.openSplit(src, c.two+"/a.md", false, false)
					a.openSplit(src, "Work/page.md", false, false)
				}
				tt.Frame()
				check := func(sp *space.Space, one, two, page string) {
					t.Helper()
					tt.Frame()
					if !a.flush() {
						t.Fatalf("not saved: %v", a.notices)
					}
					checkRelated(t, sp, one, two)
					text, err := vault.Read(sp.Root, page)
					if err != nil {
						t.Fatal(err)
					}
					d := a.openDoc(sp, page, text, false)
					i := slices.IndexFunc(d.ed.Doc.Blocks, func(b *model.Block) bool { return strings.Contains(b.Text(), "arcmd-db:view") })
					if i < 0 {
						t.Fatalf("the page has %q", text)
					}
					spec, table, _ := editor.ParseDatabaseEmbed(d.ed.Doc.Blocks[i].Text())
					if _, target, _ := a.resolveDatabaseRef(d, spec.Target); target != one+".db.md" || !strings.Contains(table, "("+docRelativeURL(path.Dir(page), one+"/a.md")+")") {
						t.Errorf("the page has %q and finds %q", text, target)
					}
				}
				a.moveGroupAcross(src.ID, []string{c.one + ".db.md", c.two + ".db.md", c.one + "/a.md", c.one, "Work/page.md"}, dst.ID, "")
				check(dst, c.oneThere, c.twoThere, "page.md")
				if err := tt.Click("撤销"); err != nil {
					t.Fatal(err)
				}
				check(src, c.oneBack, c.twoBack, "Work/page.md")
				if len(a.notices) > 0 {
					t.Errorf("told %q", a.notices)
				}
			})
		}
	}
}

// A page that moves still shows its database, and the links to its records
// lead there.
func TestMovedPagesFindTheirDatabase(t *testing.T) {
	for _, shown := range []string{"open", "closed"} {
		for _, c := range []struct{ name, from, target, link, to string }{
			{"beside", "Work/page.md", "Tasks.db.md", "Tasks/a.md", "Pages/page.md"},
			{"from the root", "Work/page.md", "Work/Tasks.db.md", "Tasks/a.md", "Pages/page.md"},
			{"another of the same name", "Work/page.md", "Tasks.db.md", "Tasks/a.md", "Copy/page.md"},
			{"into its folder", "Pages/page.md", "../Work/Tasks.db.md", "../Work/Tasks/a.md", "Work/page.md"},
			{"with its folder", "Pages/In/page.md", "../../Work/Tasks.db.md", "../../Work/Tasks/a.md", "In/page.md"},
		} {
			t.Run(shown+" "+c.name, func(t *testing.T) {
				a, tt := newTestApp(t)
				sp := a.state.ActiveSpace()
				page := relatedDatabases(t, sp, "Work/Tasks", "Goals")
				relatedDatabases(t, sp, "Copy/Tasks", "Copy/Goals")
				writeSpaceFiles(t, sp, map[string]string{c.from: page(c.target, c.link), "Pages/other.md": "# Other\n"})
				a.refreshTree()
				if shown == "open" {
					a.open(c.from)
				}
				tt.Frame()
				if c.name == "with its folder" {
					a.placeEntry("Pages/In", "", 0)
				} else {
					a.moveInto(c.from, path.Dir(c.to))
				}
				tt.Frame()
				if !a.flush() {
					t.Fatalf("not saved: %v", a.notices)
				}
				text, err := vault.Read(sp.Root, c.to)
				if err != nil {
					t.Fatal(err)
				}
				d := a.openDoc(sp, c.to, text, false)
				i := slices.IndexFunc(d.ed.Doc.Blocks, func(b *model.Block) bool { return strings.Contains(b.Text(), "arcmd-db:view") })
				if i < 0 {
					t.Fatalf("the page has %q", text)
				}
				spec, table, _ := editor.ParseDatabaseEmbed(d.ed.Doc.Blocks[i].Text())
				if _, target, _ := a.resolveDatabaseRef(d, spec.Target); target != "Work/Tasks.db.md" || !strings.Contains(table, "("+docRelativeURL(path.Dir(c.to), "Work/Tasks/a.md")+")") {
					t.Errorf("the page has %q and finds %q", text, target)
				}
				checkRelated(t, sp, "Work/Tasks", "Goals")
				checkRelated(t, sp, "Copy/Tasks", "Copy/Goals")
			})
		}
	}
}

// A database gets the name of another one but for the case of a letter, or a
// page has its name with other letters, which a disk may take for the same. The
// page goes on showing it, and keeps the addresses of its links.
func TestPagesFindADatabaseWrittenWithOtherLetters(t *testing.T) {
	for _, c := range []struct{ name, target, to string }{
		{"as another one", "Goals.db.md", "tasks"},
		{"in the page", "goals.db.md", "Aims"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			page := relatedDatabases(t, sp, "Goals", "Else/Other")
			relatedDatabases(t, sp, "Work/Tasks", "Work/Others")
			const end = "\nSee [plan].\n\n[plan]: ../plan.md\n"
			writeSpaceFiles(t, sp, map[string]string{"Work/page.md": page(c.target, "../Goals/a.md") + end})
			if statBelow(sp.Root, "goals.db.md") == nil && c.target != "Goals.db.md" {
				t.Skip("the disk does not take the two for the same")
			}
			a.refreshTree()
			tt.Frame()
			renameInList(a, "Goals.db.md", c.to)
			tt.Frame()
			text, err := vault.Read(sp.Root, "Work/page.md")
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(text, end) {
				t.Errorf("the page ends with %q", text)
			}
			d := a.openDoc(sp, "Work/page.md", text, false)
			i := slices.IndexFunc(d.ed.Doc.Blocks, func(b *model.Block) bool { return strings.Contains(b.Text(), "arcmd-db:view") })
			if i < 0 {
				t.Fatalf("the page has %q", text)
			}
			spec, _, _ := editor.ParseDatabaseEmbed(d.ed.Doc.Blocks[i].Text())
			if _, target, _ := a.resolveDatabaseRef(d, spec.Target); vault.Spelling(sp.Root, target) != c.to+".db.md" {
				t.Errorf("the page has %q and finds %q", spec.Target, target)
			}
		})
	}
}

// A database of the external space has its records in the folder beside it, in
// the list or not. They go along with it.
func TestRecordsFollowAnExternalDatabase(t *testing.T) {
	for _, how := range []string{"name", "space"} {
		t.Run(how, func(t *testing.T) {
			a, tt := newExternalTestApp(t)
			dst := a.state.ActiveSpace()
			outside := &space.Space{Root: canonicalPath(t.TempDir())}
			relatedDatabases(t, outside, "Tasks", "Goals")
			for _, rel := range []string{"Tasks/a.md", "Tasks.db.md"} {
				if !a.openSystemFile(filepath.Join(outside.Root, rel)) {
					t.Fatal("it does not open")
				}
			}
			tt.Frame()
			sp := a.state.Get(space.ExternalID)
			record := a.residentDocument(sp.ID, "a.md")
			if how == "name" {
				renameInList(a, "Tasks.db.md", "Plan")
				tt.Frame()
				if !a.flush() {
					t.Fatalf("not saved: %v", a.notices)
				}
				db := readDatabase(t, outside, "Plan.db.md")
				if got := db.Views[0].ManualOrder; db.Title != "Plan" || !slices.Equal(got, []string{"Plan/b.md", "Plan/a.md"}) {
					t.Errorf("the database has the title %q and the order %q", db.Title, got)
				}
				if got := sp.ExternalFiles["a.md"]; got != filepath.Join(outside.Root, "Plan", "a.md") {
					t.Errorf("the record is at %s", got)
				}
			} else {
				if a.moveAcross(sp.ID, "Tasks.db.md", dst.ID, "Journal") != "Journal/Tasks.db.md" {
					t.Fatalf("it did not move: %v", a.notices)
				}
				tt.Frame()
				if !a.flush() {
					t.Fatalf("not saved: %v", a.notices)
				}
				db := readDatabase(t, dst, "Journal/Tasks.db.md")
				if got := db.Views[0].ManualOrder; !slices.Equal(got, []string{"Journal/Tasks/b.md", "Journal/Tasks/a.md"}) {
					t.Errorf("the order is %q", got)
				}
				for _, rel := range []string{"Journal/Tasks/a.md", "Journal/Tasks/b.md"} {
					if !a.exists(dst, rel) {
						t.Errorf("no %s", rel)
					}
				}
				if len(sp.ExternalFiles) != 0 || record != nil && record.rel != "Journal/Tasks/a.md" {
					t.Errorf("the list has %v", sp.ExternalFiles)
				}
			}
			if record == nil {
				return
			}
			record.ed.SetSelection(0, 0)
			record.ed.ReplaceText(nil, "Typed ")
			if err := record.save(); err != nil {
				t.Fatal(err)
			}
			full, err := resolveFile(record.space, record.rel)
			if err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(full); err != nil || !strings.Contains(string(data), "Typed Record a") || !strings.Contains(filepath.ToSlash(full), "/a.md") {
				t.Errorf("%s has %q, %v", full, data, err)
			}
		})
	}
}

// The command line renames and moves a database with its records, too.
func TestControlTakesRecordsAlong(t *testing.T) {
	cfg := testControlConfig(t)
	made := func(name string) *space.Space {
		sp, _ := mustControl(t, cfg, "space.create", map[string]any{"name": name})
		return &space.Space{Name: name, Root: sp["root"].(string)}
	}
	src, dst := made("From"), made("To")
	relatedDatabases(t, src, "Work/Tasks", "Goals")
	mustControl(t, cfg, "doc.organize", map[string]any{"space": "From", "op": "rename", "path": "Work/Tasks.db.md", "newName": "Plan"})
	checkRelated(t, src, "Work/Plan", "Goals")
	mustControl(t, cfg, "doc.organize", map[string]any{"space": "From", "op": "move", "path": "Work/Plan.db.md", "toDir": "Later/Still"})
	checkRelated(t, src, "Later/Still/Plan", "Goals")
	mustControl(t, cfg, "doc.organize", map[string]any{"space": "From", "op": "move", "path": "Later/Still", "toSpace": "To", "toDir": "Old"})
	db := readDatabase(t, dst, "Old/Still/Plan.db.md")
	if got := db.Views[0].ManualOrder; !slices.Equal(got, []string{"Old/Still/Plan/b.md", "Old/Still/Plan/a.md"}) {
		t.Errorf("the order is %q", got)
	}
	mustControl(t, cfg, "doc.organize", map[string]any{"space": "To", "op": "move", "path": "Old/Still/Plan.db.md", "toSpace": "From", "toDir": "Later/Still"})
	checkRelated(t, src, "Later/Still/Plan", "Goals") // which had not heard of its journey
}

// A deleted database leaves its records behind for when it is restored. A new
// one does not begin with them, however it is made.
func TestNewDatabaseBesideTheRecordsOfADeletedOne(t *testing.T) {
	for how, create := range map[string]func(t *testing.T, a *App) string{
		"new": func(t *testing.T, a *App) string {
			a.newDatabaseNamed("", "Tasks")
			return a.doc.rel
		},
		"in a page": func(t *testing.T, a *App) string {
			rel, _, _, err := a.createEmbeddedDatabaseFor(a.doc, "Tasks")
			if err != nil {
				t.Fatal(err)
			}
			return rel
		},
		"from CSV": func(t *testing.T, a *App) string {
			rel, _, err := database.ImportCSVAsNewDatabase(a.state.ActiveSpace().Root, "", "Tasks", strings.NewReader("Name,Score\n"))
			if err != nil {
				t.Fatal(err)
			}
			return rel
		},
	} {
		t.Run(how, func(t *testing.T) {
			a, tt := newTestApp(t)
			a.trashFile = os.RemoveAll
			sp := a.state.ActiveSpace()
			writeSpaceFiles(t, sp, map[string]string{
				"Tasks.db.md": encodedDatabase(t, "", database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder})),
				"Tasks/a.md":  "# First\n",
				"Page.md":     "# Page\n",
			})
			a.refreshTree()
			a.open("Page.md")
			settle(tt)
			a.trash("Tasks.db.md")
			undo := a.undos[len(a.undos)-1].OnAction
			rel := create(t, a)
			undo()
			settle(tt)
			for rel, want := range map[string]int{rel: 0, "Tasks.db.md": 1} {
				st, err := database.Open(sp.Root, rel, nil)
				if err != nil {
					t.Fatal(err)
				}
				if got := len(st.Records()); got != want {
					t.Errorf("%s has %d records, want %d", rel, got, want)
				}
			}
		})
	}
}

// A database and the folder of its records that are copied together stay
// together, whichever comes first, and get no records of another database.
func TestCopiedDatabaseKeepsItsRecords(t *testing.T) {
	for _, picked := range [][]string{{"Tasks", "Tasks.db.md"}, {"Tasks.db.md", "Tasks"}} {
		for _, how := range []string{"pasted", "dropped"} {
			t.Run(how+" "+picked[0]+" first", func(t *testing.T) {
				a, tt := newTestApp(t)
				sp := a.state.ActiveSpace()
				files := map[string]string{
					"Tasks.db.md": encodedDatabase(t, "", database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder})),
					"Tasks/a.md":  "# First\n",
				}
				writeSpaceFiles(t, sp, files)
				writeSpaceFiles(t, sp, map[string]string{"Tasks 2/old.md": "# Of a deleted one\n"})
				a.refreshTree()
				if how == "pasted" {
					for _, rel := range picked {
						a.copied = append(a.copied, place{sp.ID, rel})
					}
					a.pasteInto(sp, "", "")
				} else {
					from := &space.Space{Root: t.TempDir()}
					writeSpaceFiles(t, from, files)
					var paths []string
					for _, rel := range picked {
						paths = append(paths, filepath.Join(from.Root, rel))
					}
					a.importDroppedFiles(sp, "", paths)
				}
				settle(tt)
				st, err := database.Open(sp.Root, "Tasks 3.db.md", nil)
				if err != nil {
					t.Fatal(err)
				}
				if recs := st.Records(); len(recs) != 1 || recs[0].Path != "Tasks 3/a.md" {
					t.Fatalf("the copy has %d records", len(recs))
				}
			})
		}
	}
}

// Links to a record by its title follow the file of the record. They stay when
// a page of that name gets another one that is no record of the database the
// relation goes to, in values as in filters, templates and forms.
func TestLinksByTitleFollowTheirRecord(t *testing.T) {
	inline, folder := database.SourceConfig{Type: database.SourceInline}, database.SourceConfig{Type: database.SourceFolder}
	for _, tc := range []struct {
		name, rename, want string
		goals              database.SourceConfig
	}{
		{"a page called like a row", "Journal/Reading.md", "Reading", inline},
		{"a page called like a record", "Journal/Reading.md", "Reading", folder},
		{"the record", "Goals/Reading.md", "Books", folder},
	} {
		for _, rows := range []bool{true, false} {
			for _, open := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/rows %v/open %v", tc.name, rows, open), func(t *testing.T) {
					a, tt := newTestApp(t)
					sp := a.state.ActiveSpace()
					goal := database.ListValue("Reading")
					source := folder
					if rows {
						source = inline
					}
					tasks, goals := relationDatabase("Tasks", source, "Goals.db.md"), relationDatabase("Goals", tc.goals, "")
					files := map[string]string{"Journal/Reading.md": "Text\n", "Tasks/One.md": "---\ngoals:\n  - \"[[Reading]]\"\n---\n\n# One\n"}
					if tc.goals.Type == database.SourceInline {
						goals.InlineRows = []*database.Record{{ID: "g1", Title: "Reading"}}
					} else {
						files["Goals/Reading.md"] = "Text\n"
					}
					if rows {
						tasks.InlineRows = []*database.Record{{ID: "t1", Title: "One", Props: map[string]database.Value{"p_rel": goal.Clone()}}}
					}
					byDefault := goal.Clone()
					view := &tasks.Views[0]
					view.Filter = &database.FilterGroup{Rules: []database.FilterRule{{PropertyID: "p_rel", Op: database.OpContains, Value: goal.Clone()}}}
					view.Group = &database.GroupConfig{PropertyID: "p_rel", Order: []string{"Reading"}}
					view.Form = &database.FormViewConfig{Fields: []database.FormFieldConfig{{PropertyID: "p_rel", Default: &byDefault}}}
					tasks.Templates = []database.Template{{ID: "new", Name: "New", Props: map[string]database.Value{"p_rel": goal.Clone()}}}
					files["Tasks.db.md"], files["Goals.db.md"] = encodedDatabase(t, "", tasks), encodedDatabase(t, "", goals)
					writeSpaceFiles(t, sp, files)
					a.refreshTree()
					if open {
						a.open("Tasks.db.md")
						settle(tt)
					}
					renameInList(a, tc.rename, "Books")
					settle(tt)
					if !a.flush() {
						t.Fatal(a.notices)
					}
					st, err := database.Open(sp.Root, "Tasks.db.md", nil)
					if err != nil {
						t.Fatal(err)
					}
					stores := []*database.Store{st}
					if open {
						stores = append(stores, a.doc.dbView.Store)
					}
					for _, st := range stores {
						db := st.Database()
						view := db.Views[0]
						for where, got := range map[string][]string{
							"value":    st.Records()[0].Props["p_rel"].List,
							"filter":   view.Filter.Rules[0].Value.List,
							"group":    view.Group.Order,
							"form":     view.Form.Fields[0].Default.List,
							"template": db.Templates[0].Props["p_rel"].List,
						} {
							if !slices.Equal(got, []string{tc.want}) {
								t.Errorf("the %s has %q, not %q", where, got, tc.want)
							}
						}
					}
				})
			}
		}
	}
}
