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
		"moved on both sides":           {"a b c", "b a c", "a c b", ""},
		"another order from the start":  {"", "a b", "b a", ""},
		"all deleted there, one more":   {"a b", "a b c", "", "c"},
		"nothing left on either of two": {"a b", "b", "a", ""},
	} {
		got, ok := mergeOrders(strings.Fields(c.base), strings.Fields(c.local), strings.Fields(c.remote))
		if text := strings.Join(got, " "); text != c.want {
			t.Errorf("%s: got %q %v, want %q", name, text, ok, c.want)
		}
		if asks := strings.HasSuffix(name, "moved on both sides") || strings.HasPrefix(name, "another order"); ok == asks {
			t.Errorf("%s: decided = %v", name, ok)
		}
	}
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
	base, local, remote := MergeTexts(version("Todo", "a"), version("Doing", "a", "b"), version("Done", "a", "c"))
	if want := version("Doing", "a", "b", "c"); base != want || local != want || remote != want {
		t.Fatalf("something is left to merge:\n%s\n---\n%s\n---\n%s", base, local, remote)
	}

	// Where nobody knows what both sides started from, no record counts as
	// deleted, and the order of the rows is asked about once it differs.
	base, local, remote = MergeTexts("", version("Doing", "a", "b"), version("Done", "a", "c"))
	if want := version("Doing", "a", "b", "c"); base != "" || local != want || remote != want {
		t.Fatalf("something is left to merge:\n%s\n---\n%s\n---\n%s", base, local, remote)
	}
	if _, local, remote = MergeTexts("", version("Doing", "a", "b"), version("Doing", "b", "a")); local == remote {
		t.Fatal("one of two orders was taken")
	}

	// Only the table is made alike in a file that is not as ArcMD writes it,
	// and nothing in one without a table or with half of one.
	byHand := func(text string) string { return strings.Replace(text, `"title": "Tasks"`, `"title":"Tasks"`, 1) }
	was, here, there := byHand(version("Todo", "a")), byHand(version("Doing", "a", "b")), byHand(version("Done", "a", "c"))
	base, local, remote = MergeTexts(was, here, there)
	if local != here || base != byHand(version("Doing", "a")) || remote != byHand(version("Doing", "a", "c")) {
		t.Fatalf("got\n%s\n---\n%s\n---\n%s", base, local, remote)
	}
	half := strings.Replace(version("Done", "a"), snapshotEndMarker, "", 1)
	for _, other := range []string{"", "# Tasks\n", half} {
		if _, local, remote := MergeTexts("", here, other); local != here || remote != other {
			t.Fatalf("%q became %q", other, remote)
		}
		if _, local, remote := MergeTexts("", other, here); local != other || remote != here {
			t.Fatalf("%q became %q", here, remote)
		}
	}
}
