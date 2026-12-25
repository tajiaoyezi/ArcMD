package database

import (
	"strings"
	"testing"
	"time"
)

func TestAmphibiousRoundTripAndEscaping(t *testing.T) {
	db := NewDefault("产品路线图", SourceConfig{Type: SourceFolder, Dir: "产品路线图"})
	db.Description = "包含 --> 注释闭合符与 <!-- 注释起始符的说明"
	db.Icon = "🗺️"
	db.Cover = "gradient:dawn"
	db.CoverY = -0.2
	db.Properties = append(db.Properties,
		Property{ID: "p_done", Key: "done", Name: "完成", Type: PropCheckbox},
		Property{ID: "p_score", Key: "score", Name: "评分", Type: PropNumber, Number: &NumberConfig{Format: "percent"}},
		Property{
			ID:      "p_formula",
			Key:     "summary",
			Name:    "摘要",
			Type:    PropFormula,
			Formula: &FormulaConfig{Expression: `"a --> b"`},
		},
	)
	db.Views[0].Properties = append(db.Views[0].Properties,
		ViewProperty{PropertyID: "p_done", Visible: true},
		ViewProperty{PropertyID: "p_score", Visible: true},
	)

	now := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	snap := &QueryResult{
		ViewID: db.ActiveView,
		Rows: []*Record{
			{
				ID:    "Projects/Task 1.md",
				Path:  "Projects/Task 1.md",
				Title: "Pipe | & Line\nBreak",
				Props: map[string]Value{
					"prop_status": TextValue("进行中"),
					"prop_tags":   ListValue("UI", "核心"),
					"prop_date":   DateRangeValue("2026-11-30", "2026-12-05", false),
					"p_done":      BoolValue(true),
					"p_score":     NumberValue(0.85),
				},
				CreatedAt: now,
				UpdatedAt: now,
			},
			{
				ID:    "Other/Sibling Note.md",
				Path:  "Other/Sibling Note.md",
				Title: "Plain Row",
				Props: map[string]Value{
					"prop_status": TextValue("未开始"),
					"p_done":      BoolValue(false),
				},
			},
		},
	}

	encoded, err := EncodeDatabaseMarkdownRelative("Projects", db, snap)
	if err != nil {
		t.Fatalf("EncodeDatabaseMarkdownRelative: %v", err)
	}

	// Ensure schema comment never broke prematurely on literal "-->" inside description/formula.
	if strings.Contains(encoded, `"a --> b"`) {
		t.Fatalf("literal --> was not escaped inside schema block:\n%s", encoded)
	}
	if !strings.Contains(encoded, "# 产品路线图\n") {
		t.Fatalf("missing heading:\n%s", encoded)
	}

	// Check GFM snapshot table formatting & relative URL-encoded links.
	if !strings.Contains(encoded, `[Pipe \| & Line<br>Break](Task%201.md)`) {
		t.Fatalf("missing escaped relative link for Task 1.md:\n%s", encoded)
	}
	if !strings.Contains(encoded, `[Plain Row](../Other/Sibling%20Note.md)`) {
		t.Fatalf("missing ../ relative link for Sibling Note.md:\n%s", encoded)
	}
	if !strings.Contains(encoded, "| [x] | 85% |") {
		t.Fatalf("missing formatted checkbox/percent cells:\n%s", encoded)
	}
	if !strings.Contains(encoded, "2026-11-30 → 2026-12-05") {
		t.Fatalf("missing formatted date range:\n%s", encoded)
	}

	decoded, err := DecodeDatabaseMarkdown(encoded)
	if err != nil {
		t.Fatalf("DecodeDatabaseMarkdown: %v", err)
	}
	if decoded.Digest() != db.Digest() {
		t.Fatalf("decoded database digest mismatch:\ngot:  %+v\nwant: %+v", decoded, db)
	}
	if decoded.Description != db.Description {
		t.Fatalf("description = %q, want %q", decoded.Description, db.Description)
	}
}

func TestAmphibiousDecodeRejectsCorruptAndFutureVersions(t *testing.T) {
	db := NewDefault("Valid", SourceConfig{Type: SourceInline})
	encoded, err := EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}

	future := strings.Replace(encoded, `"version": 1`, `"version": 99`, 1)
	if _, err := DecodeDatabaseMarkdown(future); err == nil {
		t.Fatal("expected error for future schema version")
	}

	unknownField := strings.Replace(encoded, `"version": 1`, `"version": 1, "unknownField": true`, 1)
	if _, err := DecodeDatabaseMarkdown(unknownField); err == nil {
		t.Fatal("expected error for unknown JSON field")
	}

	if _, err := DecodeDatabaseMarkdown("# Just Markdown\n\nNo schema here.\n"); err == nil {
		t.Fatal("expected error when schema block is missing")
	}

	unterminated := "<!-- arcmd-db:schema\n{\"version\":1}"
	if _, err := DecodeDatabaseMarkdown(unterminated); err == nil {
		t.Fatal("expected error when schema block is unterminated")
	}

	bad := NewDefault("Bad", SourceConfig{Type: SourceFolder, Dir: "../outside"})
	if err := bad.Validate(); err == nil {
		t.Fatal("expected unsafe Source.Dir to fail validation")
	}
}

// What others wrote into the file of a database stays when ArcMD writes it,
// wherever it stands. The rest is what ArcMD writes into a new file.
func TestEncodeKeepsWhatOthersWrote(t *testing.T) {
	const marker = "<!-- arcmd-db:snapshot:start -->\n"
	base := NewDefault("Tasks", SourceConfig{Type: SourceInline})
	base.Description = "What is to be done."
	base.InlineRows = []*Record{{ID: "r1", Title: "One", Props: map[string]Value{"prop_status": TextValue("未开始")}}}
	pictured := base.Clone()
	pictured.Title, pictured.Icon = "Two\nlines", "🗺️"
	pictured.InlineRows = append(pictured.InlineRows, &Record{ID: "r2", Title: snapshotEndMarker + snapshotStartMarker})
	covered := pictured.Clone()
	covered.Title, covered.Cover, covered.CoverY = "C#", "gradient:dawn", 0.5
	covered.Properties = append(covered.Properties, Property{ID: "p_note", Key: "note", Name: "Note <!-- | -->", Type: PropText})
	covered.InlineRows = nil
	databases := []*Database{base, pictured, covered}

	insert := func(at, what string) func(string) string {
		return func(text string) string { return strings.Replace(text, at, what, 1) }
	}
	for name, with := range map[string]func(text string) string{
		"nothing": func(text string) string { return text },
		"yaml": func(text string) string {
			if rest, ok := strings.CutPrefix(text, "---\n"); ok {
				return "---\naliases: [Work]\nowner: # who?\n  - Ann\n" + rest
			}
			return "---\naliases: [Work]\nowner: # who?\n  - Ann\n---\n\n" + text
		},
		"under the heading": insert("\nWhat is to be done.\n", "\nWhat is to be done.\nAnd by whom.\n\n```\n# No heading\n```\n"),
		"no heading": func(text string) string {
			below := strings.Index(text, "What")
			return text[:strings.LastIndex(text[:below], "# ")] + text[below:] + "\n# Not the title\n"
		},
		"above the table": insert(marker, "The table:\n\n"+marker),
		"below the table": func(text string) string { return text + "\n## Below\n\n# Not the title\n\nMore | here.\n" },
		"table first": func(text string) string {
			from, to := strings.Index(text, schemaStartMarker), strings.LastIndex(text, "\n"+marker)
			return text[:from] + text[to+1:] + "\n" + text[from:to]
		},
		"windows": func(text string) string { return strings.ReplaceAll(text+"\nMore.\n", "\n", "\r\n") },
	} {
		t.Run(name, func(t *testing.T) {
			fresh := func(db *Database) string {
				t.Helper()
				text, err := EncodeDatabaseMarkdown(db, nil)
				if err != nil {
					t.Fatal(err)
				}
				return with(text)
			}
			for i, was := range databases {
				for j, db := range databases {
					st := NewStoreOf(fresh(was), "", "Tasks.db.md", db)
					if got, err := st.EncodeMarkdown(time.Now()); err != nil || got != fresh(db) {
						t.Errorf("%d to %d: %v\n%s\nis not\n%s", i, j, err, got, fresh(db))
					}
				}
			}
		})
	}

	// The table comes back where someone deleted it.
	text, err := EncodeDatabaseMarkdown(base, nil)
	if err != nil {
		t.Fatal(err)
	}
	deleted := text[:strings.Index(text, "\n"+marker)] + "\nMore.\n"
	got, err := NewStoreOf(deleted, "", "Tasks.db.md", base).EncodeMarkdown(time.Now())
	if err != nil || got != text+"\nMore.\n" {
		t.Errorf("without a table: %v\n%s", err, got)
	}
}
