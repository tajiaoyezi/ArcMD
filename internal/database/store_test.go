package database

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/vault"
)

func TestStoreFolderSpaceLiveAndMtimeCache(t *testing.T) {
	root := t.TempDir()

	db := NewDefault("Roadmap", SourceConfig{Type: SourceFolder, Recursive: true})
	db.Properties = append(db.Properties,
		Property{ID: "p_uid", Key: "uid", Name: "ID", Type: PropUniqueID, UniqueID: &UniqueIDConfig{Prefix: "ROAD", Next: 1}},
	)
	dbText, err := EncodeDatabaseMarkdownRelative("Projects", db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root, "Projects/Roadmap.db.md", dbText); err != nil {
		t.Fatal(err)
	}

	// Non-markdown files (.db.md, .pdf, .excalidraw.svg) and hidden dirs must be ignored.
	if err := vault.Write(root, "Projects/Roadmap/Alpha.md", "---\nstatus: 进行中\ncustom_note: keep-me\n---\n\n# Alpha Task\n\nBody text.\n"); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root, "Projects/Roadmap/Sub/Beta.md", "---\nstatus: 未开始\n---\n\n# Beta Task\n"); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root, "Projects/Roadmap/Diagram.excalidraw.svg", "<svg/>"); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root, "Projects/Roadmap/.hidden.md", "# Hidden\n"); err != nil {
		t.Fatal(err)
	}

	st, err := Open(root, "Projects/Roadmap.db.md", nil)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if st.ResolveSourceDir() != "Projects/Roadmap" {
		t.Fatalf("ResolveSourceDir = %q, want Projects/Roadmap", st.ResolveSourceDir())
	}
	if len(st.Records()) != 2 {
		t.Fatalf("records = %d, want 2", len(st.Records()))
	}

	// Mtime cache verification: rewrite Alpha.md with identical length AND reset its mtime.
	alphaFull := filepath.Join(root, "Projects/Roadmap/Alpha.md")
	origStat, err := os.Stat(alphaFull)
	if err != nil {
		t.Fatal(err)
	}
	origBytes, err := os.ReadFile(alphaFull)
	if err != nil {
		t.Fatal(err)
	}
	tweaked := strings.Replace(string(origBytes), "进行中", "已完成", 1)
	if len(tweaked) != len(string(origBytes)) {
		t.Fatalf("test assumption: same byte len %d vs %d", len(tweaked), len(string(origBytes)))
	}
	if err := os.WriteFile(alphaFull, []byte(tweaked), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(alphaFull, origStat.ModTime(), origStat.ModTime()); err != nil {
		t.Fatal(err)
	}
	changed, err := st.Refresh(nil)
	if err != nil || changed {
		t.Fatalf("expected mtime cache hit (changed=false), got changed=%v err=%v", changed, err)
	}

	// LiveDoc overlay must update query results in memory without touching disk.
	liveText := strings.Replace(string(origBytes), "进行中", "已暂停", 1)
	changed, err = st.Refresh([]LiveDoc{{
		Path:      "Projects/Roadmap/Alpha.md",
		Text:      liveText,
		UpdatedAt: time.Now(),
	}})
	if err != nil || !changed {
		t.Fatalf("expected live overlay change, got changed=%v err=%v", changed, err)
	}
	alphaRec := st.RecordByPath("Projects/Roadmap/Alpha.md")
	if alphaRec.Props["prop_status"].Text != "已暂停" {
		t.Fatalf("live status = %q, want 已暂停", alphaRec.Props["prop_status"].Text)
	}
	// Disk file must remain untouched by Refresh.
	if onDisk, _ := os.ReadFile(alphaFull); string(onDisk) != tweaked {
		t.Fatalf("Refresh wrote to disk unexpectedly")
	}

	// Restore clean disk state before FlushRecord test.
	if err := os.WriteFile(alphaFull, origBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Refresh(nil); err != nil {
		t.Fatal(err)
	}

	// SetCell + FlushRecord preserves body and custom_note frontmatter.
	affected, err := st.SetCell("Projects/Roadmap/Alpha.md", "prop_status", TextValue("已完成"))
	if err != nil || !slices.Equal(affected, []string{"Projects/Roadmap/Alpha.md"}) {
		t.Fatalf("SetCell = %v, %v", affected, err)
	}
	if err := st.FlushRecord("Projects/Roadmap/Alpha.md"); err != nil {
		t.Fatalf("FlushRecord: %v", err)
	}
	flushed, err := os.ReadFile(alphaFull)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(flushed), "status: 已完成\n") ||
		!strings.Contains(string(flushed), "custom_note: keep-me\n") ||
		!strings.Contains(string(flushed), "# Alpha Task\n\nBody text.\n") {
		t.Fatalf("FlushRecord did not preserve frontmatter/body:\n%s", string(flushed))
	}

	// CreateRecord assigns UniqueID and creates .md file atomically.
	created, err := st.CreateRecord("Gamma", map[string]Value{"prop_status": TextValue("未开始")}, "Gamma notes")
	if err != nil {
		t.Fatalf("CreateRecord: %v", err)
	}
	if created.Props["p_uid"].Text != "ROAD-1" {
		t.Fatalf("UniqueID = %q, want ROAD-1", created.Props["p_uid"].Text)
	}
	if created.Path != "Projects/Roadmap/Gamma.md" {
		t.Fatalf("created path = %q", created.Path)
	}

	// DeleteRecord in folder mode returns path without deleting disk file.
	backing, err := st.DeleteRecord(created.ID)
	if err != nil || backing != "Projects/Roadmap/Gamma.md" {
		t.Fatalf("DeleteRecord = %q, %v", backing, err)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(backing))); err != nil {
		t.Fatalf("DeleteRecord unlinked file on disk: %v", err)
	}

	// Space source + TagFilter.
	spaceDB := NewDefault("AllNotes", SourceConfig{Type: SourceSpace, Recursive: true, TagFilter: []string{"#release"}})
	if err := vault.Write(root, "Inbox/Release Plan.md", "# Release\n\nTagged #release/v1 here.\n"); err != nil {
		t.Fatal(err)
	}
	spaceStore := NewStore(root, "AllNotes.db.md", spaceDB)
	if _, err := spaceStore.Refresh(nil); err != nil {
		t.Fatal(err)
	}
	if len(spaceStore.Records()) != 1 || spaceStore.Records()[0].Path != "Inbox/Release Plan.md" {
		t.Fatalf("TagFilter space records = %+v", spaceStore.Records())
	}
}

func TestStoreFollowRecord(t *testing.T) {
	db := NewDefault("Tasks", SourceConfig{Type: SourceFolder})
	db.Properties = append(db.Properties, Property{ID: "p_rel", Key: "rel", Name: "Rel", Type: PropRelation})
	db.Views[0].ManualOrder = []string{"Tasks/A.md", "Tasks/B.md"}

	st := NewStore("", "Tasks.db.md", db)
	recA := &Record{ID: "Tasks/A.md", Path: "Tasks/A.md", Title: "A", Props: map[string]Value{}}
	recB := &Record{ID: "Tasks/B.md", Path: "Tasks/B.md", Title: "B", Props: map[string]Value{"p_rel": ListValue("Tasks/A.md", "A")}}
	st.records = []*Record{recA, recB}
	st.byID = map[string]*Record{recA.ID: recA, recB.ID: recB}
	st.byPath = map[string]*Record{recA.Path: recA, recB.Path: recB}

	st.Follow("", Moved{Moves: vault.Moves{{From: "Tasks/A.md", To: "Tasks/Alpha.md"}}})
	if st.Record("Tasks/Alpha.md") == nil || st.Record("Tasks/A.md") != nil {
		t.Fatal("record ID/path map not updated")
	}
	if !slices.Equal(st.Database().Views[0].ManualOrder, []string{"Tasks/Alpha.md", "Tasks/B.md"}) {
		t.Fatalf("ManualOrder = %v", st.Database().Views[0].ManualOrder)
	}
	if got := recB.Props["p_rel"].List; !slices.Equal(got, []string{"Tasks/Alpha.md", "Alpha"}) {
		t.Fatalf("relation links = %v, want [Tasks/Alpha.md Alpha]", got)
	}
}

func TestStoreFollowFolderOfRecords(t *testing.T) {
	db := NewDefault("Tasks", SourceConfig{Type: SourceFolder, Recursive: true})
	db.Properties = append(db.Properties, Property{ID: "p_rel", Key: "rel", Name: "Rel", Type: PropRelation})
	db.Views[0].ManualOrder = []string{"Tasks/sub/B.md", "Tasks/A.md", "Tasks 2/C.md"}

	st := NewStore("", "Tasks.db.md", db)
	recA := &Record{ID: "Tasks/A.md", Path: "Tasks/A.md", Title: "A", Props: map[string]Value{"p_rel": ListValue("Tasks/sub/B.md", "Tasks", "Tasks 2/C.md")}}
	recB := &Record{ID: "Tasks/sub/B.md", Path: "Tasks/sub/B.md", Title: "B", Props: map[string]Value{}}
	recC := &Record{ID: "Tasks 2/C.md", Path: "Tasks 2/C.md", Title: "C", Props: map[string]Value{}}
	st.records = []*Record{recA, recB, recC}
	st.byID = map[string]*Record{recA.ID: recA, recB.ID: recB, recC.ID: recC}
	st.byPath = map[string]*Record{recA.Path: recA, recB.Path: recB, recC.Path: recC}

	st.Follow("", Moved{Moves: vault.Moves{{From: "Tasks", To: "Plan"}}})
	for from, to := range map[string]string{"Tasks/A.md": "Plan/A.md", "Tasks/sub/B.md": "Plan/sub/B.md", "Tasks 2/C.md": "Tasks 2/C.md"} {
		if st.Record(to) == nil || st.RecordByPath(to) == nil || from != to && (st.Record(from) != nil || st.RecordByPath(from) != nil) {
			t.Errorf("%s is not at %s", from, to)
		}
	}
	if got := st.Database().Views[0].ManualOrder; !slices.Equal(got, []string{"Plan/sub/B.md", "Plan/A.md", "Tasks 2/C.md"}) {
		t.Errorf("ManualOrder = %v", got)
	}
	// The name of a record that is the folder's too stays.
	if got := recA.Props["p_rel"].List; !slices.Equal(got, []string{"Plan/sub/B.md", "Tasks", "Tasks 2/C.md"}) {
		t.Errorf("relation links = %v", got)
	}
}

func TestStoreRandomizedUndoRedoInvariants(t *testing.T) {
	db := NewDefault("Invariants", SourceConfig{Type: SourceInline})
	db.Properties = append(db.Properties,
		Property{ID: "p_num", Key: "num", Name: "数值", Type: PropNumber},
		Property{ID: "p_chk", Key: "chk", Name: "完成", Type: PropCheckbox},
		Property{ID: "p_txt", Key: "txt", Name: "文本", Type: PropText},
	)
	for i := range 6 {
		db.InlineRows = append(db.InlineRows, &Record{
			ID:    fmt.Sprintf("row_%d", i),
			Title: fmt.Sprintf("Item %d", i),
			Props: map[string]Value{
				"prop_status": TextValue("未开始"),
				"p_num":       NumberValue(float64(i * 10)),
				"p_chk":       BoolValue(i%2 == 0),
				"p_txt":       TextValue(fmt.Sprintf("%d", i+1)),
			},
		})
	}

	st := NewStore("", "inv.db.md", db)
	initialDigest := st.Database().Digest()

	rng := rand.New(rand.NewPCG(42, 99))
	propCounter := 0
	viewCounter := 0

	// Perform 80 random reversible operations (within maxHistoryEntries = 100).
	for step := range 80 {
		op := rng.IntN(7)
		switch op {
		case 0: // SetCell
			recs := st.Records()
			if len(recs) == 0 {
				continue
			}
			r := recs[rng.IntN(len(recs))]
			curDB := st.Database()
			p := curDB.Properties[rng.IntN(len(curDB.Properties))]
			switch p.Type {
			case PropTitle, PropText:
				_, _ = st.SetCell(r.ID, p.ID, TextValue(fmt.Sprintf("v_%d", step)))
			case PropNumber:
				_, _ = st.SetCell(r.ID, p.ID, NumberValue(float64(rng.IntN(500))))
			case PropCheckbox:
				_, _ = st.SetCell(r.ID, p.ID, BoolValue(rng.IntN(2) == 1))
			case PropStatus:
				opts := []string{"未开始", "进行中", "已完成"}
				_, _ = st.SetCell(r.ID, p.ID, TextValue(opts[rng.IntN(len(opts))]))
			}

		case 1: // SetCellsBatch
			recs := st.Records()
			if len(recs) < 2 {
				continue
			}
			_, _ = st.SetCellsBatch([]CellEdit{
				{RecordID: recs[0].ID, PropID: "p_num", Value: NumberValue(float64(step))},
				{RecordID: recs[1].ID, PropID: "p_chk", Value: BoolValue(step%2 == 0)},
			})

		case 2: // AddProperty
			propCounter++
			pid := fmt.Sprintf("dyn_%d", propCounter)
			_ = st.AddProperty(Property{ID: pid, Key: pid, Name: pid, Type: PropText})

		case 3: // UpdateProperty (including type conversion!)
			curDB := st.Database()
			var candidates []Property
			for _, p := range curDB.Properties {
				if p.Type == PropText || p.Type == PropNumber {
					candidates = append(candidates, p)
				}
			}
			if len(candidates) == 0 {
				continue
			}
			p := candidates[rng.IntN(len(candidates))]
			if p.Type == PropText {
				p.Type = PropNumber
			} else {
				p.Type = PropText
			}
			_, _ = st.UpdateProperty(p)

		case 4: // DeleteProperty (only dynamic properties so core test columns stay busy)
			curDB := st.Database()
			for _, p := range curDB.Properties {
				if strings.HasPrefix(p.ID, "dyn_") {
					_, _ = st.DeleteProperty(p.ID)
					break
				}
			}

		case 5: // Add/Duplicate/ManualOrder views
			curDB := st.Database()
			if len(curDB.Views) < 5 {
				viewCounter++
				vid := fmt.Sprintf("v_dyn_%d", viewCounter)
				_ = st.AddView(ViewConfig{ID: vid, Name: vid, Type: ViewList}, false)
			} else {
				recs := st.Records()
				ids := make([]string, len(recs))
				for i, r := range recs {
					ids[i] = r.ID
				}
				rng.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
				_ = st.SetManualOrder(curDB.Views[0].ID, ids)
			}

		case 6: // Inline Create / Delete
			if rng.IntN(2) == 0 || len(st.Records()) < 3 {
				_, _ = st.CreateRecord(fmt.Sprintf("DynRow %d", step), nil, "")
			} else {
				recs := st.Records()
				_, _ = st.DeleteRecord(recs[rng.IntN(len(recs))].ID)
			}
		}
		if err := st.Database().Validate(); err != nil {
			t.Fatalf("step %d invalid database: %v", step, err)
		}
	}

	finalDigest := st.Database().Digest()

	undoCount := 0
	for st.History().CanUndo() {
		if _, ok := st.Undo(); !ok {
			t.Fatal("CanUndo true but Undo returned false")
		}
		undoCount++
		if err := st.Database().Validate(); err != nil {
			t.Fatalf("after undo %d invalid database: %v", undoCount, err)
		}
	}
	if undoCount == 0 {
		t.Fatal("expected at least one undo step")
	}
	if got := st.Database().Digest(); got != initialDigest {
		t.Fatalf("full undo did not restore exact initial database state")
	}

	for st.History().CanRedo() {
		if _, ok := st.Redo(); !ok {
			t.Fatal("CanRedo true but Redo returned false")
		}
	}
	if got := st.Database().Digest(); got != finalDigest {
		t.Fatalf("full redo did not restore exact final database state")
	}
}

func BenchmarkQuery10kRows(b *testing.B) {
	db := NewDefault("Bench", SourceConfig{Type: SourceInline})
	db.Properties = []Property{
		{ID: "p_title", Key: "title", Name: "名称", Type: PropTitle},
		{
			ID: "p_status", Key: "status", Name: "状态", Type: PropStatus,
			Options: []SelectOption{
				{ID: "s1", Name: "Todo", Group: StatusTodo},
				{ID: "s2", Name: "Doing", Group: StatusInProgress},
				{ID: "s3", Name: "Done", Group: StatusComplete},
			},
		},
		{ID: "p_num", Key: "num", Name: "分数", Type: PropNumber},
		{ID: "p_due", Key: "due", Name: "日期", Type: PropDate},
	}
	statuses := []string{"Todo", "Doing", "Done"}
	rows := make([]*Record, 10000)
	for i := range rows {
		rows[i] = &Record{
			ID:    fmt.Sprintf("r_%05d", i),
			Title: fmt.Sprintf("Task item %05d", i),
			Props: map[string]Value{
				"p_status": TextValue(statuses[i%3]),
				"p_num":    NumberValue(float64((i * 17) % 1000)),
				"p_due":    DateRangeValue(fmt.Sprintf("2026-%02d-%02d", (i%12)+1, (i%28)+1), "", false),
			},
		}
	}
	db.InlineRows = rows
	db.Views = []ViewConfig{
		{
			ID:   "v1",
			Name: "Table",
			Type: ViewTable,
			Filter: &FilterGroup{
				Conjunction: "and",
				Rules:       []FilterRule{{PropertyID: "p_num", Op: OpGTE, Value: NumberValue(200)}},
			},
			Sorts: []SortRule{
				{PropertyID: "p_status", Desc: false},
				{PropertyID: "p_num", Desc: true},
			},
			Group: &GroupConfig{PropertyID: "p_status"},
			Table: &TableViewConfig{
				Aggregations: map[string]AggregationType{
					"p_title": AggCountAll,
					"p_num":   AggSum,
				},
			},
		},
	}
	db.ActiveView = "v1"

	st := NewStore("", "bench.db.md", db)
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)

	b.Run("Uncached", func(b *testing.B) {
		adHoc := &FilterGroup{
			Conjunction: "and",
			Rules:       []FilterRule{{PropertyID: "p_num", Op: OpGTE, Value: NumberValue(200)}},
		}
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			res := st.Query("v1", QueryOptions{Now: now, AdHocFilter: adHoc})
			if res.TotalCount == 0 {
				b.Fatal("unexpected empty result")
			}
		}
	})

	b.Run("Cached", func(b *testing.B) {
		_ = st.Query("v1", QueryOptions{Now: now}) // warm cache
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			res := st.Query("v1", QueryOptions{Now: now})
			if res.TotalCount == 0 {
				b.Fatal("unexpected empty result")
			}
		}
	})
}

func TestFlushRecordTitleSync(t *testing.T) {
	root := t.TempDir()
	db := NewDefault("Roadmap", SourceConfig{Type: SourceFolder})
	rawDB, err := EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root, "Roadmap.db.md", rawDB); err != nil {
		t.Fatal(err)
	}
	origMD := "---\ncustom: keep-me\nstatus: 未开始\n---\n\n# Alpha\n\nBody paragraph.\n"
	if err := vault.Write(root, "Roadmap/alpha.md", origMD); err != nil {
		t.Fatal(err)
	}

	st, err := Open(root, "Roadmap.db.md", nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := st.RecordByPath("Roadmap/alpha.md")
	if rec == nil {
		t.Fatal("missing record Roadmap/alpha.md")
	}

	affected, err := st.SetCellsBatch([]CellEdit{
		{RecordID: rec.ID, PropID: "prop_title", Value: TextValue("Alpha Renamed")},
		{RecordID: rec.ID, PropID: "prop_status", Value: TextValue("进行中")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(affected) != 1 || affected[0] != "Roadmap/alpha.md" {
		t.Fatalf("affected = %v", affected)
	}
	if err := st.FlushRecord(rec.ID); err != nil {
		t.Fatal(err)
	}

	gotDisk, err := vault.Read(root, "Roadmap/alpha.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotDisk, "custom: keep-me") || !strings.Contains(gotDisk, "status: 进行中") ||
		!strings.Contains(gotDisk, "# Alpha Renamed") || !strings.Contains(gotDisk, "Body paragraph.") {
		t.Fatalf("unexpected flushed markdown:\n%s", gotDisk)
	}

	// Verify Refresh(nil) picks up the updated H1 cleanly, and Undo/Redo + FlushRecord round-trips.
	st2, err := Open(root, "Roadmap.db.md", nil)
	if err != nil {
		t.Fatal(err)
	}
	if r2 := st2.RecordByPath("Roadmap/alpha.md"); r2 == nil || r2.Title != "Alpha Renamed" {
		t.Fatalf("reopened record title = %#v", r2)
	}
	if paths, ok := st.Undo(); !ok || len(paths) != 1 {
		t.Fatalf("Undo = (%v, %v)", paths, ok)
	}
	if err := st.FlushRecord(rec.ID); err != nil {
		t.Fatal(err)
	}
	undoneDisk, err := vault.Read(root, "Roadmap/alpha.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(undoneDisk, "# Alpha\n") || !strings.Contains(undoneDisk, "status: 未开始") {
		t.Fatalf("unexpected undone markdown:\n%s", undoneDisk)
	}
	if paths, ok := st.Redo(); !ok || len(paths) != 1 {
		t.Fatalf("Redo = (%v, %v)", paths, ok)
	}
	if err := st.FlushRecord(rec.ID); err != nil {
		t.Fatal(err)
	}
	redoneDisk, err := vault.Read(root, "Roadmap/alpha.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(redoneDisk, "# Alpha Renamed") {
		t.Fatalf("unexpected redone markdown:\n%s", redoneDisk)
	}
}

func TestPrimaryViewProtectionAndMultiViewSyncScope(t *testing.T) {
	db := NewDefault("研发排期", SourceConfig{Type: SourceInline})
	if len(db.Views) != 1 || db.Views[0].Type != ViewTable || !db.IsPrimaryView(db.Views[0].ID) {
		t.Fatalf("expected 1 protected primary table view by default, got %+v", db.Views)
	}
	primaryID := db.Views[0].ID

	st := NewStore("", "schedule.db.md", db)
	r1, err := st.CreateRecord("核心引擎", map[string]Value{
		"prop_status": TextValue("进行中"),
		"prop_date":   DateRangeValue("2026-11-20", "2026-11-26", false),
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	r2, err := st.CreateRecord("收尾上线", map[string]Value{
		"prop_status": TextValue("已完成"),
		"prop_date":   DateRangeValue("2026-11-27", "2026-11-30", false),
	}, "")
	if err != nil {
		t.Fatal(err)
	}

	// Add a derived Gantt view with its own filter and timeline settings.
	gantt := ViewConfig{
		ID:       "view_gantt",
		Name:     "甘特视图",
		Type:     ViewTimeline,
		OpenMode: "side",
		Filter: &FilterGroup{
			Conjunction: "and",
			Rules: []FilterRule{
				{ID: "f1", PropertyID: "prop_status", Op: OpEquals, Value: TextValue("进行中")},
			},
		},
		Timeline: &TimelineViewConfig{
			StartPropID: "prop_date",
			Zoom:        "week",
			ShowTable:   true,
			TableProps:  []string{"prop_status", "prop_date"},
		},
	}
	if err := st.AddView(gantt, true); err != nil {
		t.Fatal(err)
	}

	// 1. Primary table view cannot be deleted even when derived views exist.
	if err := st.DeleteView(primaryID); err == nil {
		t.Fatal("expected DeleteView on primary table view to fail")
	}
	// Duplicating primary view clears Primary on the copy, so the copy can be deleted.
	dup, err := st.DuplicateView(primaryID)
	if err != nil {
		t.Fatal(err)
	}
	if dup.Primary || st.Database().IsPrimaryView(dup.ID) {
		t.Fatalf("duplicated primary view should not be marked primary: %+v", dup)
	}
	if err := st.DeleteView(dup.ID); err != nil {
		t.Fatalf("DeleteView on duplicated view failed: %v", err)
	}

	// 2. View config isolation: Gantt filter hides r2 in Gantt, while Primary Table still shows both.
	gRes := st.Query("view_gantt", QueryOptions{})
	tRes := st.Query(primaryID, QueryOptions{})
	if gRes.TotalCount != 1 || gRes.Rows[0].ID != r1.ID {
		t.Fatalf("Gantt view filter mismatch: count=%d rows=%+v", gRes.TotalCount, gRes.Rows)
	}
	if tRes.TotalCount != 2 {
		t.Fatalf("Primary table view should remain unfiltered (2 rows), got %d", tRes.TotalCount)
	}

	// 3. Data-layer sync: editing r1's date (e.g. Gantt bar drag) syncs immediately to Table view.
	if _, err := st.SetCell(r1.ID, "prop_date", DateRangeValue("2026-11-22", "2026-11-29", false)); err != nil {
		t.Fatal(err)
	}
	tRes = st.Query(primaryID, QueryOptions{})
	var gotDate DateValue
	for _, row := range tRes.Rows {
		if row.ID == r1.ID {
			gotDate = row.Props["prop_date"].Date
		}
	}
	if gotDate.Start != "2026-11-22" || gotDate.End != "2026-11-29" {
		t.Fatalf("Gantt date edit did not sync to Primary Table view: %+v", gotDate)
	}
	_ = r2

	// 4. Schema-layer sync: adding a property while on Primary Table shows it in Primary Table
	//    without cluttering unrelated derived Gantt view's visible columns.
	_ = st.SetActiveView(primaryID)
	if err := st.AddProperty(Property{ID: "prop_note", Key: "note", Name: "备注", Type: PropText}); err != nil {
		t.Fatal(err)
	}
	cur := st.Database()
	pv, _ := cur.ViewByID(primaryID)
	gv, _ := cur.ViewByID("view_gantt")
	findVis := func(v *ViewConfig, pid string) (bool, bool) {
		for _, vp := range v.Properties {
			if vp.PropertyID == pid {
				return vp.Visible, true
			}
		}
		return false, false
	}
	if vis, ok := findVis(pv, "prop_note"); !ok || !vis {
		t.Fatalf("expected prop_note visible in primary table view, ok=%v vis=%v", ok, vis)
	}
	if vis, ok := findVis(gv, "prop_note"); !ok || vis {
		t.Fatalf("expected prop_note hidden in unrelated Gantt view, ok=%v vis=%v", ok, vis)
	}

	// 5. Property type change & deletion clean up Gantt bindings cleanly and undo losslessly.
	dateProp, _ := cur.PropertyByID("prop_date")
	textProp := dateProp.Clone()
	textProp.Type = PropText
	textProp.Date = nil
	if _, err := st.UpdateProperty(textProp); err != nil {
		t.Fatal(err)
	}
	gv, _ = st.Database().ViewByID("view_gantt")
	if gv.Timeline.StartPropID != "" {
		t.Fatalf("expected Gantt StartPropID cleared when date prop became text, got %q", gv.Timeline.StartPropID)
	}
	if _, ok := st.Undo(); !ok {
		t.Fatal("expected Undo of property type change to succeed")
	}
	gv, _ = st.Database().ViewByID("view_gantt")
	if gv.Timeline.StartPropID != "prop_date" {
		t.Fatalf("expected Undo to restore Gantt StartPropID, got %q", gv.Timeline.StartPropID)
	}

	if _, err := st.DeleteProperty("prop_status"); err != nil {
		t.Fatal(err)
	}
	gv, _ = st.Database().ViewByID("view_gantt")
	if gv.Filter != nil {
		t.Fatalf("expected Gantt filter referencing deleted prop_status to be pruned, got %+v", gv.Filter)
	}
	if slices.Contains(gv.Timeline.TableProps, "prop_status") {
		t.Fatalf("expected prop_status removed from Gantt TableProps, got %v", gv.Timeline.TableProps)
	}
}

func TestSetCellsAndManualOrderAtMaxHistory(t *testing.T) {
	db := NewDefault("HistoryCap", SourceConfig{Type: SourceInline})
	db.Properties = append(db.Properties, Property{ID: "p_num", Key: "num", Name: "数值", Type: PropNumber})
	for _, id := range []string{"r1", "r2", "r3"} {
		db.InlineRows = append(db.InlineRows, &Record{
			ID:    id,
			Title: strings.ToUpper(id),
			Props: map[string]Value{
				"prop_status": TextValue("未开始"),
				"p_num":       NumberValue(0),
			},
		})
	}
	viewID := db.Views[0].ID
	db.Views[0].ManualOrder = []string{"r1", "r2", "r3"}

	st := NewStore("", "cap.db.md", db)
	for i := 1; i <= maxHistoryEntries+5; i++ {
		if _, err := st.SetCell("r1", "p_num", NumberValue(float64(i))); err != nil {
			t.Fatalf("SetCell %d: %v", i, err)
		}
	}
	if st.History().Len() != maxHistoryEntries {
		t.Fatalf("expected history capped at %d, got %d", maxHistoryEntries, st.History().Len())
	}

	// 1. Combined cell edit + manual order when history is full.
	wantOrder1 := []string{"r2", "r3", "r1"}
	if _, err := st.SetCellsAndManualOrder(
		[]CellEdit{{RecordID: "r2", PropID: "prop_status", Value: TextValue("已完成")}},
		viewID,
		wantOrder1,
	); err != nil {
		t.Fatalf("SetCellsAndManualOrder: %v", err)
	}
	if got := st.Record("r2").Props["prop_status"].Text; got != "已完成" {
		t.Fatalf("status after SetCellsAndManualOrder = %q, want 已完成", got)
	}
	if got := st.SchemaSnapshot().Views[0].ManualOrder; !slices.Equal(got, wantOrder1) {
		t.Fatalf("ManualOrder = %v, want %v", got, wantOrder1)
	}

	if _, ok := st.Undo(); !ok {
		t.Fatal("expected Undo to succeed")
	}
	if got := st.Record("r2").Props["prop_status"].Text; got != "未开始" {
		t.Fatalf("status after Undo = %q, want 未开始", got)
	}
	if got := st.SchemaSnapshot().Views[0].ManualOrder; !slices.Equal(got, []string{"r1", "r2", "r3"}) {
		t.Fatalf("ManualOrder after Undo = %v, want [r1 r2 r3]", got)
	}

	if _, ok := st.Redo(); !ok {
		t.Fatal("expected Redo to succeed")
	}
	if got := st.Record("r2").Props["prop_status"].Text; got != "已完成" {
		t.Fatalf("status after Redo = %q, want 已完成", got)
	}
	if got := st.SchemaSnapshot().Views[0].ManualOrder; !slices.Equal(got, wantOrder1) {
		t.Fatalf("ManualOrder after Redo = %v, want %v", got, wantOrder1)
	}

	// 2. Identical cell value (no-op SetCellsBatch) + manual order change when history is full.
	wantOrder2 := []string{"r3", "r2", "r1"}
	if _, err := st.SetCellsAndManualOrder(
		[]CellEdit{{RecordID: "r2", PropID: "prop_status", Value: TextValue("已完成")}},
		viewID,
		wantOrder2,
	); err != nil {
		t.Fatalf("SetCellsAndManualOrder (no-op cell): %v", err)
	}
	if _, ok := st.Undo(); !ok {
		t.Fatal("expected Undo of manual-order-only step to succeed")
	}
	if got := st.SchemaSnapshot().Views[0].ManualOrder; !slices.Equal(got, wantOrder1) {
		t.Fatalf("ManualOrder after Undo of no-op cell step = %v, want %v", got, wantOrder1)
	}
	if _, ok := st.Redo(); !ok {
		t.Fatal("expected Redo of manual-order-only step to succeed")
	}
	if got := st.SchemaSnapshot().Views[0].ManualOrder; !slices.Equal(got, wantOrder2) {
		t.Fatalf("ManualOrder after Redo of no-op cell step = %v, want %v", got, wantOrder2)
	}
}

func TestSpliceManualOrderPreservesFilteredRecords(t *testing.T) {
	db := NewDefault("FilteredOrder", SourceConfig{Type: SourceInline})
	var initOrder []string
	for i := range 10 {
		id := fmt.Sprintf("row_%02d", i)
		initOrder = append(initOrder, id)
		status := "未开始"
		if i == 2 || i == 7 {
			status = "进行中"
		}
		db.InlineRows = append(db.InlineRows, &Record{
			ID:    id,
			Title: fmt.Sprintf("Task %02d", i),
			Props: map[string]Value{"prop_status": TextValue(status)},
		})
	}
	viewID := db.Views[0].ID
	db.Views[0].ManualOrder = slices.Clone(initOrder)
	db.Views[0].Filter = &FilterGroup{
		Conjunction: "and",
		Rules:       []FilterRule{{ID: "f1", PropertyID: "prop_status", Op: OpEquals, Value: TextValue("进行中")}},
	}

	st := NewStore("", "filtered.db.md", db)
	filtered := st.Query(viewID, QueryOptions{})
	if len(filtered.Rows) != 2 || filtered.Rows[0].ID != "row_02" || filtered.Rows[1].ID != "row_07" {
		t.Fatalf("expected 2 visible rows [row_02 row_07], got %+v", filtered.Rows)
	}

	// Reorder the 2 visible rows (move row_07 before row_02) while 8 rows are filtered out.
	curView, _ := st.SchemaSnapshot().ViewByID(viewID)
	nextOrder := SpliceManualOrder(curView.ManualOrder, st.Records(), "row_07", "row_02", "")
	if err := st.SetManualOrder(viewID, nextOrder); err != nil {
		t.Fatal(err)
	}

	wantFull := []string{
		"row_00", "row_01", "row_07", "row_02", "row_03",
		"row_04", "row_05", "row_06", "row_08", "row_09",
	}
	if got := st.SchemaSnapshot().Views[0].ManualOrder; !slices.Equal(got, wantFull) {
		t.Fatalf("ManualOrder = %v, want %v", got, wantFull)
	}

	// Clear filter and verify all 10 rows appear in exact preserved order.
	unfilteredView := curView.Clone()
	unfilteredView.ManualOrder = slices.Clone(nextOrder)
	unfilteredView.Filter = nil
	if err := st.UpdateView(unfilteredView); err != nil {
		t.Fatal(err)
	}
	allRes := st.Query(viewID, QueryOptions{})
	gotIDs := make([]string, len(allRes.Rows))
	for i, r := range allRes.Rows {
		gotIDs[i] = r.ID
	}
	if !slices.Equal(gotIDs, wantFull) {
		t.Fatalf("unfiltered query rows = %v, want %v", gotIDs, wantFull)
	}
}

func TestCloneSchemaAndSchemaSnapshotOmitInlineRows(t *testing.T) {
	db := NewDefault("SchemaSnap", SourceConfig{Type: SourceInline, TagFilter: []string{"#work"}})
	db.Icon = "📦"
	db.Cover = "assets/cover.jpg"
	db.Templates = []Template{{
		ID:    "tpl_1",
		Name:  "Bug",
		Props: map[string]Value{"prop_status": TextValue("未开始")},
	}}
	db.InlineRows = []*Record{{
		ID:    "r1",
		Title: "Inline Row",
		Props: map[string]Value{"prop_status": TextValue("进行中")},
	}}

	st := NewStore("", "snap.db.md", db)
	snap := st.SchemaSnapshot()
	if snap == nil {
		t.Fatal("SchemaSnapshot returned nil")
	}
	if snap.InlineRows != nil {
		t.Fatalf("expected SchemaSnapshot InlineRows == nil, got %+v", snap.InlineRows)
	}
	if snap.Title != "SchemaSnap" || snap.Icon != "📦" || snap.Cover != "assets/cover.jpg" ||
		snap.Version != CurrentVersion || snap.ActiveView != db.ActiveView || len(snap.Templates) != 1 {
		t.Fatalf("unexpected SchemaSnapshot metadata: %+v", snap)
	}

	// Mutating snapshot slices/maps must not affect Store state.
	snap.Properties[0].Name = "Mutated"
	snap.Views[0].Name = "MutatedView"
	snap.Templates[0].Props["prop_status"] = TextValue("Mutated")
	snap.Source.TagFilter[0] = "#mutated"

	fresh := st.Database()
	if fresh.Properties[0].Name == "Mutated" || fresh.Views[0].Name == "MutatedView" ||
		fresh.Templates[0].Props["prop_status"].Text == "Mutated" || fresh.Source.TagFilter[0] == "#mutated" {
		t.Fatal("mutating SchemaSnapshot leaked into Store")
	}
	if len(fresh.InlineRows) != 1 {
		t.Fatalf("expected Store.Database() to still include InlineRows, got %d", len(fresh.InlineRows))
	}
}

func TestUnsortedQueryPreservesInsertionOrderOnCreateAndRename(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)

	t.Run("inline database", func(t *testing.T) {
		db := NewDefault("InlineOrder", SourceConfig{Type: SourceInline})
		db.InlineRows = []*Record{
			{ID: "r1", Title: "上线前检查", Props: map[string]Value{}},
			{ID: "r2", Title: "功能优化", Props: map[string]Value{}},
			{ID: "r3", Title: "需求评审", Props: map[string]Value{}},
		}
		st := NewStore("", "inline.db.md", db)
		viewID := db.ActiveView

		u1, err := st.CreateRecord("未命名记录", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		u2, err := st.CreateRecord("未命名记录", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		res := st.Query(viewID, QueryOptions{Now: now})
		want := []string{"r1", "r2", "r3", u1.ID, u2.ID}
		if got := rowIDs(res.Rows); !slices.Equal(got, want) {
			t.Fatalf("unsorted inline create order = %v, want %v", got, want)
		}

		// Renaming u1 must not cause it to jump to a different position.
		if _, err := st.SetCell(u1.ID, "prop_title", TextValue("AAA 置顶字符")); err != nil {
			t.Fatal(err)
		}
		res = st.Query(viewID, QueryOptions{Now: now})
		if got := rowIDs(res.Rows); !slices.Equal(got, want) {
			t.Fatalf("order jumped after rename = %v, want %v", got, want)
		}

		// With an explicit ManualOrder set, newly created rows append after ManualOrder in creation order.
		if err := st.SetManualOrder(viewID, []string{"r3", "r1", "r2"}); err != nil {
			t.Fatal(err)
		}
		u3, err := st.CreateRecord("未命名记录", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		res = st.Query(viewID, QueryOptions{Now: now})
		wantManual := []string{"r3", "r1", "r2", u1.ID, u2.ID, u3.ID}
		if got := rowIDs(res.Rows); !slices.Equal(got, wantManual) {
			t.Fatalf("order with manualOrder + new records = %v, want %v", got, wantManual)
		}

		// Explicit sort rules continue to sort alphabetically.
		sorted := st.Query(viewID, QueryOptions{
			Now:        now,
			AdHocSorts: []SortRule{{PropertyID: "prop_title", Desc: false}},
		})
		if sorted.Rows[0].ID != u1.ID {
			t.Fatalf("expected explicit title asc sort to place AAA first, got %q (%q)", sorted.Rows[0].ID, sorted.Rows[0].Title)
		}
	})

	t.Run("folder database persists bottom order across refresh and reopen", func(t *testing.T) {
		root := t.TempDir()
		db := NewDefault("FolderOrder", SourceConfig{Type: SourceFolder})
		raw, err := EncodeDatabaseMarkdown(db, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := vault.Write(root, "FolderOrder.db.md", raw); err != nil {
			t.Fatal(err)
		}
		for _, item := range []struct{ file, title string }{
			{"a.md", "需求评审"},
			{"b.md", "上线前检查"},
			{"c.md", "功能优化"},
		} {
			if err := vault.Write(root, filepath.ToSlash(filepath.Join("FolderOrder", item.file)), "# "+item.title+"\n"); err != nil {
				t.Fatal(err)
			}
		}

		st, err := Open(root, "FolderOrder.db.md", nil)
		if err != nil {
			t.Fatal(err)
		}
		viewID := st.SchemaSnapshot().ActiveView
		baseIDs := rowIDs(st.Query(viewID, QueryOptions{Now: now}).Rows)
		if len(baseIDs) != 3 {
			t.Fatalf("expected 3 baseline rows, got %v", baseIDs)
		}

		u1, err := st.CreateRecord("未命名记录", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		u2, err := st.CreateRecord("未命名记录", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		want := append(slices.Clone(baseIDs), u1.ID, u2.ID)
		if got := rowIDs(st.Query(viewID, QueryOptions{Now: now}).Rows); !slices.Equal(got, want) {
			t.Fatalf("folder create order = %v, want %v", got, want)
		}

		// Rename u1 title, flush, persist schema, Refresh, and reopen from disk.
		if _, err := st.SetCell(u1.ID, "prop_title", TextValue("AAA 接口压测")); err != nil {
			t.Fatal(err)
		}
		if err := st.FlushRecord(u1.ID); err != nil {
			t.Fatal(err)
		}
		encoded, err := EncodeDatabaseMarkdown(st.Database(), st.Query(viewID, QueryOptions{Now: now}))
		if err != nil {
			t.Fatal(err)
		}
		if err := vault.Write(root, "FolderOrder.db.md", encoded); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Refresh(nil); err != nil {
			t.Fatal(err)
		}
		if got := rowIDs(st.Query(viewID, QueryOptions{Now: now}).Rows); !slices.Equal(got, want) {
			t.Fatalf("order after Refresh = %v, want %v", got, want)
		}

		reopened, err := Open(root, "FolderOrder.db.md", nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := rowIDs(reopened.Query(viewID, QueryOptions{Now: now}).Rows); !slices.Equal(got, want) {
			t.Fatalf("order after Reopen = %v, want %v", got, want)
		}

		// Deleting u1 prunes it cleanly from ManualOrder.
		if _, err := reopened.DeleteRecord(u1.ID); err != nil {
			t.Fatal(err)
		}
		wantAfterDel := append(slices.Clone(baseIDs), u2.ID)
		if got := rowIDs(reopened.Query(viewID, QueryOptions{Now: now}).Rows); !slices.Equal(got, wantAfterDel) {
			t.Fatalf("order after DeleteRecord = %v, want %v", got, wantAfterDel)
		}
	})
}

func TestForkIsApart(t *testing.T) {
	for _, source := range []SourceType{SourceInline, SourceFolder} {
		t.Run(string(source), func(t *testing.T) {
			root := t.TempDir()
			st := NewStore(root, "任务.db.md", NewDefault("任务", SourceConfig{Type: source}))
			for _, name := range []string{"甲", "乙"} {
				if _, err := st.CreateRecord(name, map[string]Value{"prop_status": TextValue("未开始")}, ""); err != nil {
					t.Fatal(err)
				}
			}
			titles := func(s *Store) (out []string) {
				for _, r := range s.Query("", QueryOptions{}).Rows {
					out = append(out, r.Title+" "+r.Props["prop_status"].Text)
				}
				return out
			}
			was, rev := titles(st), st.Revision()

			fork := st.Fork()
			if got := titles(fork); len(got) != 2 || !slices.Equal(got, was) {
				t.Fatalf("the fork has %q, not %q", got, was)
			}
			view := fork.Database().Views[0]
			view.Sorts = []SortRule{{PropertyID: "prop_title", Desc: was[0] < was[1]}}
			if err := fork.UpdateView(view); err != nil {
				t.Fatal(err)
			}
			first := fork.Records()[0].ID
			if _, err := fork.SetCell(first, "prop_status", TextValue("已完成")); err != nil {
				t.Fatal(err)
			}
			if got := titles(fork); slices.Equal(got, was) {
				t.Fatal("nothing changed in the fork")
			}
			if got := titles(st); !slices.Equal(got, was) || st.Revision() != rev || len(st.Database().Views[0].Sorts) != 0 {
				t.Fatalf("the store changed with its fork: %q", got)
			}
			if fork.Record(first) == st.Record(first) {
				t.Fatal("both have the same record")
			}
		})
	}
}

// The table is written anew with the line endings the file has.
func TestRefreshSnapshotKeepsLineEndings(t *testing.T) {
	db := NewDefault("Tasks", SourceConfig{Type: SourceInline})
	db.InlineRows = []*Record{{ID: "1", Title: "Report"}}
	want := encoded(t, db)
	for _, le := range []string{"\n", "\r\n"} {
		old := strings.Replace(strings.ReplaceAll(want, "\n", le), "| Report |", "| Old |", 1)
		got, err := RefreshSnapshot(t.TempDir(), "Tasks.db.md", old, time.Now())
		if err != nil || got == old || got != strings.ReplaceAll(want, "\n", le) {
			t.Errorf("with %q: %v\n%q", le, err, got)
		}
	}
}

// The sync may write a file while the database changes something in it. Both
// changes are there after that.
func TestDatabaseTakesTurns(t *testing.T) {
	const alpha = "---\nstatus: 未开始\n---\n\n# Alpha\n\nBody.\n"
	for i := range 8 {
		root := t.TempDir()
		write := func(rel, text string) {
			t.Helper()
			if err := vault.Write(root, rel, text); err != nil {
				t.Fatal(err)
			}
		}
		tasks, err := EncodeDatabaseMarkdown(NewDefault("Tasks", SourceConfig{Type: SourceFolder}), nil)
		if err != nil {
			t.Fatal(err)
		}
		plan := NewDefault("Plan", SourceConfig{Type: SourceFolder})
		plan.Properties = append(plan.Properties, Property{ID: "p_tasks", Key: "tasks", Name: "Tasks", Type: PropRelation, Relation: &RelationConfig{TargetDB: "Tasks.db.md"}})
		planText, err := EncodeDatabaseMarkdown(plan, nil)
		if err != nil {
			t.Fatal(err)
		}
		write("Tasks.db.md", tasks)
		write("Plan.db.md", planText)
		write("Plan/alpha.md", alpha)
		st, err := Open(root, "Plan.db.md", nil)
		if err != nil {
			t.Fatal(err)
		}
		rec := st.RecordByPath("Plan/alpha.md")
		if _, err := st.SetCellsBatch([]CellEdit{{RecordID: rec.ID, PropID: "prop_status", Value: TextValue("进行中")}}); err != nil {
			t.Fatal(err)
		}

		for _, change := range []struct {
			rel, synced string
			by          func() error
			want        [2]string
		}{
			{"Plan/alpha.md", strings.Replace(alpha, "Body", "Synced body", 1), func() error { return st.FlushRecord(rec.ID) }, [2]string{"status: 进行中", "Synced body"}},
			{"Tasks.db.md", strings.Replace(tasks, `"title": "Tasks"`, `"title": "Synced"`, 1), func() error {
				_, err := st.SetupTwoWayRelation("p_tasks", "Tasks.db.md", "Back")
				return err
			}, [2]string{`"name": "Back"`, `"title": "Synced"`}},
		} {
			turn := fsutil.Exclusive()
			changed := make(chan error, 1)
			go func() { changed <- change.by() }()
			write(change.rel, change.synced)
			turn()
			if err := <-changed; err != nil {
				t.Fatal(err)
			}
			text, err := vault.Read(root, change.rel)
			if err != nil || !strings.Contains(text, change.want[0]) || !strings.Contains(text, change.want[1]) {
				t.Fatalf("round %d: %s lacks %q or %q: %v\n%s", i, change.rel, change.want[0], change.want[1], err, text)
			}
		}
	}
}

// The sync or Git may have written a document since the database read it. Only
// what the user enters into the table goes there then.
func TestFlushRecordKeepsTheRest(t *testing.T) {
	const (
		rel    = "Plan/alpha.md"
		synced = "---\nstatus: 已完成\nowner: Bob\ndate: 2026-12-24\ndate_end: 2026-12-26\n---\n\n# Synced\n\nSynced body.\n"
	)
	for _, c := range []struct {
		prop     string
		to       Value
		old, new string // what changes in the document
	}{
		{"prop_status", TextValue("进行中"), "已完成", "进行中"},
		{"p_owner", TextValue("Carol"), "Bob", "Carol"},
		{"p_owner", EmptyValue(), "owner: Bob\n", ""},
		{"prop_date", DateRangeValue("2026-12-31", "", false), "2026-12-24\ndate_end: 2026-12-26", "2026-12-31"},
		{"prop_title", TextValue("Entered"), "# Synced", "# Entered"},
	} {
		t.Run(c.prop+c.new, func(t *testing.T) {
			root := t.TempDir()
			write := func(rel, text string) {
				t.Helper()
				if err := vault.Write(root, rel, text); err != nil {
					t.Fatal(err)
				}
			}
			db := NewDefault("Plan", SourceConfig{Type: SourceFolder})
			db.Properties = append(db.Properties, Property{ID: "p_owner", Key: "owner", Name: "Owner", Type: PropText})
			text, err := EncodeDatabaseMarkdown(db, nil)
			if err != nil {
				t.Fatal(err)
			}
			write("Plan.db.md", text)
			write(rel, "---\nstatus: 未开始\nowner: Alice\n---\n\n# Alpha\n\nBody.\n")
			st, err := Open(root, "Plan.db.md", nil)
			if err != nil {
				t.Fatal(err)
			}
			was := st.RecordByPath(rel).Clone()
			title := *st.Database().TitleProperty()

			// check writes what the table has and looks at the document and at
			// the table, which have the synced values but for the one property.
			check := func(val Value) string {
				t.Helper()
				if err := st.FlushRecord(rel); err != nil {
					t.Fatal(err)
				}
				text, err := vault.Read(root, rel)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := st.Refresh(nil); err != nil {
					t.Fatal(err)
				}
				want := ExtractRecordFromMarkdown(db.Properties, rel, synced, time.Time{}, time.Time{})
				if c.prop == title.ID {
					want.Title = val.Text
				} else if delete(want.Props, c.prop); !val.IsEmpty() {
					want.Props[c.prop] = val
				}
				for where, got := range map[string]*Record{
					"document": ExtractRecordFromMarkdown(db.Properties, rel, text, time.Time{}, time.Time{}),
					"table":    st.RecordByPath(rel),
				} {
					if got.Title != want.Title || got.Excerpt != want.Excerpt || !maps.EqualFunc(got.Props, want.Props, Value.Equal) {
						t.Fatalf("the %s has %q %q %v, not %q %q %v", where, got.Title, got.Excerpt, got.Props, want.Title, want.Excerpt, want.Props)
					}
				}
				return text
			}

			write(rel, synced)
			if _, err := st.SetCell(rel, c.prop, c.to); err != nil {
				t.Fatal(err)
			}
			if got, want := check(c.to), strings.Replace(synced, c.old, c.new, 1); got != want {
				t.Fatalf("the document is\n%s\nnot\n%s", got, want)
			}

			write(rel, synced)
			if _, ok := st.Undo(); !ok {
				t.Fatal("there is nothing to undo")
			}
			val := was.Props[c.prop]
			if c.prop == title.ID {
				val = TextValue(was.Title)
			}
			check(val)

			write(rel, synced)
			if err := st.FlushRecord(rel); err != nil {
				t.Fatal(err)
			}
			if got, err := vault.Read(root, rel); err != nil || got != synced {
				t.Fatalf("writing nothing new changed the document: %v\n%s", err, got)
			}
		})
	}
}

// The other database gets the column for the way back. All that is in its file
// already stays, and so does what the user set for a column that is there.
func TestTwoWayRelationKeepsTheOtherFile(t *testing.T) {
	root := t.TempDir()
	write := func(rel, text string) {
		t.Helper()
		if err := vault.Write(root, rel, text); err != nil {
			t.Fatal(err)
		}
	}
	tasks := NewDefault("Tasks", SourceConfig{Type: SourceFolder})
	plain, err := EncodeDatabaseMarkdown(tasks, &QueryResult{Rows: []*Record{{Title: "Alpha", Path: "Tasks/alpha.md"}}})
	if err != nil {
		t.Fatal(err)
	}
	const yaml, note = "---\naliases: [Work]\n---\n\n", "\n## Mine\n\nWritten by hand.\n"
	write("Tasks.db.md", yaml+plain+note)
	write("Tasks/alpha.md", "# Alpha\n")
	plan := NewDefault("Plan", SourceConfig{Type: SourceFolder})
	plan.Properties = append(plan.Properties, Property{ID: "p_tasks", Key: "tasks", Name: "Tasks", Type: PropRelation, Relation: &RelationConfig{TargetDB: "Tasks.db.md"}})
	st := NewStore(root, "Plan.db.md", plan)

	setup := func() Property {
		t.Helper()
		back, err := st.SetupTwoWayRelation("p_tasks", "Tasks.db.md", "Plans")
		if err != nil {
			t.Fatal(err)
		}
		text, err := vault.Read(root, "Tasks.db.md")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(text, yaml+"# Tasks\n") || !strings.HasSuffix(text, note) || !strings.Contains(SnapshotMarkdown(text), "[Alpha](Tasks/alpha.md)") {
			t.Fatalf("the file is\n%s", text)
		}
		db, err := DecodeDatabaseMarkdown(text)
		if err != nil {
			t.Fatal(err)
		}
		prop, at := db.PropertyByID(back)
		if at < 0 || prop.Relation == nil || prop.Relation.TargetDB != "Plan.db.md" || prop.Relation.SyncedPropID != "p_tasks" {
			t.Fatalf("the column for the way back is %+v", prop)
		}
		return *prop
	}
	prop := setup()

	prop.Relation.LimitOne = true
	other, err := Open(root, "Tasks.db.md", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.UpdateProperty(prop); err != nil {
		t.Fatal(err)
	}
	text, err := other.EncodeMarkdown(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	write("Tasks.db.md", text)
	if got := setup(); got.ID != prop.ID || !got.Relation.LimitOne {
		t.Errorf("the column is %+v %+v now", got, got.Relation)
	}
}

// A database file may say null where a row should be: a merge or another
// program left it there. It is no row, and nothing trips over it.
func TestNullRowsAreNoRows(t *testing.T) {
	db := NewDefault("Tasks", SourceConfig{Type: SourceInline})
	db.InlineRows = []*Record{nil, {ID: "r1", Title: "One"}, nil, {ID: "r2", Title: "Two"}, nil}
	text, err := EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(text, "null") != 3 {
		t.Fatalf("the file has no null rows:\n%s", text)
	}
	for name, do := range map[string]func(t *testing.T, st *Store) error{
		"set": func(t *testing.T, st *Store) error {
			_, err := st.SetCell("r2", "prop_title", TextValue("Three"))
			return err
		},
		"create": func(t *testing.T, st *Store) error {
			_, err := st.CreateRecord("Three", nil, "")
			return err
		},
		"delete": func(t *testing.T, st *Store) error {
			_, err := st.DeleteRecord("r1")
			return err
		},
		"follow": func(t *testing.T, st *Store) error {
			st.db.Follow("Tasks.db.md", tasksToPlan)
			return nil
		},
		"delete a column": func(t *testing.T, st *Store) error {
			_, err := st.DeleteProperty("prop_status")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			st, err := OpenText(t.TempDir(), "Tasks.db.md", text, nil)
			if err != nil {
				t.Fatal(err)
			}
			check := func() {
				t.Helper()
				rows := len(st.Records())
				if res := st.Query(db.ActiveView, QueryOptions{Search: "T"}); slices.Contains(res.Rows, nil) {
					t.Error("a view has an empty row")
				}
				if now := st.Database(); slices.Contains(now.InlineRows, nil) || len(now.InlineRows) != rows || slices.Contains(st.Records(), nil) {
					t.Errorf("%d records, and in the file %v", rows, now.InlineRows)
				}
				if text, err := st.EncodeMarkdown(time.Now()); err != nil || strings.Contains(text, "null") {
					t.Errorf("encoded: %v\n%s", err, text)
				}
			}
			check()
			if err := do(t, st); err != nil {
				t.Fatal(err)
			}
			check()
			for st.History().CanUndo() {
				st.Undo()
				check()
			}
			for st.History().CanRedo() {
				st.Redo()
				check()
			}
		})
	}
}

// The key of a new column keeps the letters of its name, whatever the
// language, and stands in the documents of the records.
func TestKeysOfNewColumns(t *testing.T) {
	root := t.TempDir()
	st := NewStore(root, "Tasks.db.md", NewDefault("Tasks", SourceConfig{Type: SourceFolder}))
	add := func(name string, typ PropertyType) Property {
		t.Helper()
		p := Property{ID: "p_" + name, Key: UniquePropertyKey(st.Database(), name), Name: name, Type: typ}
		if _, dup := st.Database().propertyNamed(p.Key); dup >= 0 {
			t.Fatalf("the key %q of %s is taken", p.Key, name)
		}
		if typ == PropDate {
			p.Date = &DateConfig{EndKey: p.Key + "_end"}
		}
		if err := st.AddProperty(p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, c := range []struct {
		name, key string
		typ       PropertyType
		value     Value
	}{
		{"负责人", "负责人", PropText, TextValue("张三")},
		{"截止日期", "截止日期", PropDate, DateRangeValue("2026-12-01", "2026-12-05", false)},
		{"Q4 预算（元）", "q4_预算元", PropNumber, NumberValue(3)},
		{"Größe", "größe", PropMultiSelect, ListValue("a", "b")},
		{"Due Date", "due_date", PropText, TextValue("later")},
		{"date", "date_2", PropText, TextValue("again")},
	} {
		if p := add(c.name, c.typ); p.Key != c.key {
			t.Fatalf("the key of %s is %q", c.name, p.Key)
		}
		rec, err := st.CreateRecord(c.name, map[string]Value{"p_" + c.name: c.value}, "")
		if err != nil {
			t.Fatal(err)
		}
		if text, err := vault.Read(root, rec.Path); err != nil || !strings.Contains(text, c.key+":") {
			t.Fatalf("the record has %q, %v", text, err)
		}
		again := NewStore(root, "Tasks.db.md", st.Database())
		if _, err := again.Refresh(nil); err != nil {
			t.Fatal(err)
		}
		if got := again.RecordByPath(rec.Path).Props["p_"+c.name]; !got.Equal(c.value) {
			t.Fatalf("%s is read as %+v", c.name, got)
		}
	}
	if a, b := add("🎯", PropText), add("🚀", PropText); a.Key == "" || strings.TrimSuffix(b.Key, "_2") == a.Key {
		t.Fatalf("the keys of names without letters are %q and %q", a.Key, b.Key)
	}
}

// A renamed column keeps its key. A new column with the name it had is the one
// that is meant by it.
func TestColumnWithTheOldNameOfAnother(t *testing.T) {
	db := NewDefault("Tasks", SourceConfig{Type: SourceInline})
	db.Properties = append(db.Properties,
		Property{ID: "p_old", Key: "负责人", Name: "经办人", Type: PropText},
		Property{ID: "p_new", Key: "负责人_2", Name: "负责人", Type: PropText})
	st := NewStore(t.TempDir(), "Tasks.db.md", db)
	rec, err := st.CreateRecord("One", map[string]Value{"p_old": TextValue("old"), "p_new": TextValue("new")}, "")
	if err != nil {
		t.Fatal(err)
	}
	for expr, want := range map[string]string{`prop("负责人")`: "new", `prop("经办人")`: "old", `prop("负责人_2")`: "new", `prop("p_old")`: "old"} {
		if got := EvaluateFormula(st, rec, expr, time.Now()); got.PlainString() != want {
			t.Errorf("%s is %q, want %q", expr, got.PlainString(), want)
		}
	}
	if _, err := ImportCSVIntoStore(st, strings.NewReader("名称,负责人\nTwo,Ann\n")); err != nil {
		t.Fatal(err)
	}
	if recs := st.Records(); recs[len(recs)-1].Props["p_new"].Text != "Ann" {
		t.Errorf("the imported row has %+v", recs[len(recs)-1].Props)
	}
}

func TestFileBackedCreateAndDeleteRecordBlockUndo(t *testing.T) {
	root := t.TempDir()
	db := NewDefault("旅行计划", SourceConfig{Type: SourceFolder})
	rawDB, err := EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root, "旅行计划.db.md", rawDB); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root, "旅行计划/酒店.md", "---\nstatus: 未开始\ndate: 2026-12-20\n---\n\n# 酒店\n"); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root, "旅行计划/机票.md", "---\nstatus: 未开始\ndate: 2026-12-21\n---\n\n# 机票\n"); err != nil {
		t.Fatal(err)
	}

	st, err := Open(root, "旅行计划.db.md", nil)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Edit a record's date range (like stretching a Gantt bar).
	if _, err := st.SetCell("旅行计划/酒店.md", "prop_date", DateRangeValue("2026-12-20", "2026-12-25", false)); err != nil {
		t.Fatal(err)
	}

	// 2. Create a new file-backed record.
	created, err := st.CreateRecord("新记录", nil, "")
	if err != nil {
		t.Fatal(err)
	}

	// 3. Undo must NOT skip CreateRecord and revert the earlier date edit.
	if paths, ok := st.Undo(); ok || len(paths) > 0 {
		t.Fatalf("Undo after file-backed CreateRecord unexpectedly succeeded (ok=%v paths=%v)", ok, paths)
	}
	if msg := st.UndoBlockedMessage(); !strings.Contains(msg, "新建记录") {
		t.Fatalf("expected create-record undo barrier message, got %q", msg)
	}
	if got := st.Record("旅行计划/酒店.md").Props["prop_date"].Date.End; got != "2026-12-25" {
		t.Fatalf("earlier date edit was silently reverted: end=%q, want 2026-12-25", got)
	}
	// A second Undo must still stay blocked.
	if paths, ok := st.Undo(); ok || len(paths) > 0 {
		t.Fatalf("second Undo past CreateRecord barrier unexpectedly succeeded (ok=%v paths=%v)", ok, paths)
	}

	// 4. Subsequent edits after CreateRecord can still be undone and redone up to the barrier.
	if _, err := st.SetCell(created.ID, "prop_status", TextValue("进行中")); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.Undo(); !ok {
		t.Fatal("expected Undo to revert edit made after CreateRecord")
	}
	if got := st.Record(created.ID).Props["prop_status"].Text; got != "" {
		t.Fatalf("post-create edit not reverted: status=%q", got)
	}
	if _, ok := st.Redo(); !ok {
		t.Fatal("expected Redo to restore edit made after CreateRecord")
	}
	if got := st.Record(created.ID).Props["prop_status"].Text; got != "进行中" {
		t.Fatalf("post-create edit not redone: status=%q", got)
	}
	if _, ok := st.Undo(); !ok {
		t.Fatal("expected Undo to revert redone edit")
	}
	if _, ok := st.Undo(); ok {
		t.Fatal("Undo must stop again at CreateRecord barrier")
	}

	// 5. Edit another record, then DeleteRecord: Undo must NOT revert the earlier edit.
	if _, err := st.SetCell("旅行计划/酒店.md", "prop_status", TextValue("已完成")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteRecord("旅行计划/机票.md"); err != nil {
		t.Fatal(err)
	}
	if paths, ok := st.Undo(); ok || len(paths) > 0 {
		t.Fatalf("Undo after file-backed DeleteRecord unexpectedly succeeded (ok=%v paths=%v)", ok, paths)
	}
	if msg := st.UndoBlockedMessage(); !strings.Contains(msg, "最近删除") {
		t.Fatalf("expected delete-record undo barrier message, got %q", msg)
	}
	if got := st.Record("旅行计划/酒店.md").Props["prop_status"].Text; got != "已完成" {
		t.Fatalf("earlier status edit was silently reverted after DeleteRecord: status=%q, want 已完成", got)
	}

	// 6. Consecutive barriers coalesce instead of multiplying entries.
	lenBefore := st.History().Len()
	if _, err := st.DeleteRecord(created.ID); err != nil {
		t.Fatal(err)
	}
	if got := st.History().Len(); got != lenBefore {
		t.Fatalf("consecutive delete barriers did not coalesce: len %d -> %d", lenBefore, got)
	}
}
