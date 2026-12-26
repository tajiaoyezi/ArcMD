package database_test

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/vault"
)

func TestCSVExportAndSchemaInferenceImport(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)

	csvInput := strings.Join([]string{
		"\xEF\xBB\xBF名称,状态,预算,完成,截止日期,标签,链接",
		"\"Alpha 研发\",进行中,\"$1,250.50\",Yes,2026-11-30,\"核心, 前端\",https://example.com/a",
		"\"Beta, 压测\",已完成,$800,No,\"December 1, 2026 → December 5, 2026\",测试,https://example.com/b",
		"\"Gamma 发布\",未开始,¥500,是,2026-12-10,发布,https://example.com/c",
	}, "\n")

	dbRel, res, err := database.ImportCSVAsNewDatabase(root, "", "项目预算表", strings.NewReader(csvInput))
	if err != nil {
		t.Fatalf("ImportCSVAsNewDatabase: %v", err)
	}
	if dbRel != "项目预算表.db.md" {
		t.Fatalf("unexpected dbRel %q", dbRel)
	}
	if res.CreatedRecords != 3 {
		t.Fatalf("expected 3 created records, got %+v", res)
	}

	store, err := database.Open(root, dbRel, nil)
	if err != nil {
		t.Fatalf("Open imported db: %v", err)
	}
	db := store.Database()
	wantTypes := map[string]database.PropertyType{
		"名称":   database.PropTitle,
		"状态":   database.PropStatus,
		"预算":   database.PropNumber,
		"完成":   database.PropCheckbox,
		"截止日期": database.PropDate,
		"标签":   database.PropMultiSelect,
		"链接":   database.PropURL,
	}
	for name, wantType := range wantTypes {
		var found *database.Property
		for i := range db.Properties {
			if db.Properties[i].Name == name {
				found = &db.Properties[i]
				break
			}
		}
		if found == nil || found.Type != wantType {
			t.Fatalf("property %q inferred as %+v, want %q", name, found, wantType)
		}
	}

	// Verify Formula evaluation flows through ExportViewCSV with BOM and sort order.
	if err := store.AddProperty(database.Property{
		ID:      "p_double",
		Key:     "double_budget",
		Name:    "双倍预算",
		Type:    database.PropFormula,
		Formula: &database.FormulaConfig{Expression: `prop("预算") * 2`},
	}); err != nil {
		t.Fatal(err)
	}
	csvBytes, err := store.ExportViewCSV("", database.QueryOptions{Now: now}, database.CSVExportOptions{IncludeBOM: true})
	if err != nil {
		t.Fatalf("ExportViewCSV: %v", err)
	}
	if !bytes.HasPrefix(csvBytes, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("expected UTF-8 BOM prefix on exported CSV")
	}
	parsedRows, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(csvBytes, []byte{0xEF, 0xBB, 0xBF}))).ReadAll()
	if err != nil {
		t.Fatalf("parse exported CSV: %v", err)
	}
	if len(parsedRows) != 4 {
		t.Fatalf("expected header + 3 rows, got %d", len(parsedRows))
	}
	joined := string(csvBytes)
	for _, want := range []string{"Beta, 压测", "2026-12-01 → 2026-12-05", "2501"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in exported CSV:\n%s", want, joined)
		}
	}

	// Test appending additional CSV rows into an existing store (including new column inference).
	addRes, err := database.ImportCSVIntoStore(store, strings.NewReader("名称,负责人\n\"Delta 收尾\",alice@example.com\n"))
	if err != nil {
		t.Fatalf("ImportCSVIntoStore: %v", err)
	}
	if addRes.CreatedRecords != 1 || addRes.AddedProperties != 1 {
		t.Fatalf("unexpected ImportCSVIntoStore result: %+v", addRes)
	}
	if len(store.Records()) != 4 {
		t.Fatalf("expected 4 total records after append, got %d", len(store.Records()))
	}
}

func TestNotionZIPImportAndZipSlipProtection(t *testing.T) {
	spaceRoot := t.TempDir()
	zipDir := t.TempDir()

	// Build a Notion-style export archive (nested ZIP inside outer ZIP) with UUID suffixes,
	// both summary CSV and _all CSV, per-row Markdown body + local image asset, and standalone note.
	innerBuf := &bytes.Buffer{}
	innerZip := zip.NewWriter(innerBuf)
	files := map[string]string{
		"Tasks 0123456789abcdef0123456789abcdef.csv": "Name,Status,Related\nOldSummary,Todo,\n",
		"Tasks 0123456789abcdef0123456789abcdef_all.csv": strings.Join([]string{
			"Name,Status,Related,Due Date",
			"Ship V2,In Progress,\"Parent Task (https://www.notion.so/abcdef0123456789abcdef0123456789)\",January 15, 2027",
		}, "\n"),
		"Tasks 0123456789abcdef0123456789abcdef/Ship V2 11111111222222223333333344444444.md": strings.Join([]string{
			"# Ship V2",
			"",
			"Status: In Progress",
			"Related: Parent Task (https://www.notion.so/abcdef0123456789abcdef0123456789)",
			"Due Date: January 15, 2027",
			"",
			"Detailed launch checklist:",
			"",
			"![Arch Diagram](Ship%20V2%2011111111222222223333333344444444/arch.png)",
		}, "\n"),
		"Tasks 0123456789abcdef0123456789abcdef/Ship V2 11111111222222223333333344444444/arch.png": "PNGDATA",
		"Meeting Notes 99999999888888887777777766666666.md":                                        "# Meeting Notes\n\nDiscussed roadmap.\n",
	}
	for name, content := range files {
		w, err := innerZip.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := innerZip.Close(); err != nil {
		t.Fatal(err)
	}

	outerZipPath := filepath.Join(zipDir, "notion-export.zip")
	outerFile, err := os.Create(outerZipPath)
	if err != nil {
		t.Fatal(err)
	}
	outerZip := zip.NewWriter(outerFile)
	w, err := outerZip.Create("Export-0000.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(innerBuf.Bytes()); err != nil {
		t.Fatal(err)
	}
	_ = outerZip.Close()
	_ = outerFile.Close()

	res, err := database.ImportNotionZIP(spaceRoot, "", outerZipPath)
	if err != nil {
		t.Fatalf("ImportNotionZIP: %v", err)
	}
	if len(res.Databases) != 1 || res.Databases[0] != "Tasks.db.md" {
		t.Fatalf("expected [Tasks.db.md] from _all.csv, got %+v", res)
	}
	if res.Records != 1 || res.Assets < 1 || len(res.StandaloneNotes) != 1 {
		t.Fatalf("unexpected notion import counts: %+v", res)
	}

	store, err := database.Open(spaceRoot, "Tasks.db.md", nil)
	if err != nil {
		t.Fatal(err)
	}
	recs := store.Records()
	if len(recs) != 1 || recs[0].Title != "Ship V2" {
		t.Fatalf("expected Ship V2 record, got %+v", recs)
	}
	mdRaw, err := vault.Read(spaceRoot, recs[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(mdRaw, "Status: In Progress\nRelated:") {
		t.Fatalf("expected Notion duplicate page metadata stripped from body:\n%s", mdRaw)
	}
	if !strings.Contains(mdRaw, "![Arch Diagram](assets/arch.png)") {
		t.Fatalf("expected local asset link rewritten to assets/arch.png:\n%s", mdRaw)
	}
	if !strings.Contains(mdRaw, "related: Parent Task") {
		t.Fatalf("expected stripped Notion relation title in frontmatter:\n%s", mdRaw)
	}
	if _, err := os.Stat(filepath.Join(spaceRoot, "Tasks", "assets", "arch.png")); err != nil {
		t.Fatalf("expected copied asset at Tasks/assets/arch.png: %v", err)
	}

	// Verify zip-slip rejection.
	evilPath := filepath.Join(zipDir, "evil.zip")
	ef, _ := os.Create(evilPath)
	ez := zip.NewWriter(ef)
	ew, _ := ez.Create("../../evil.md")
	_, _ = ew.Write([]byte("pwn"))
	_ = ez.Close()
	_ = ef.Close()
	if _, err := database.ImportNotionZIP(spaceRoot, "", evilPath); err == nil {
		t.Fatal("expected zip-slip archive to be rejected")
	}

	// Verify symlink entry rejection.
	symZipPath := filepath.Join(zipDir, "symlink.zip")
	sf, err := os.Create(symZipPath)
	if err != nil {
		t.Fatal(err)
	}
	sz := zip.NewWriter(sf)
	hdr := &zip.FileHeader{
		Name:   "secret-link.md",
		Method: zip.Store,
	}
	hdr.SetMode(os.ModeSymlink | 0o777)
	sw, err := sz.CreateHeader(hdr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sw.Write([]byte("/etc/hosts")); err != nil {
		t.Fatal(err)
	}
	if err := sz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := sf.Close(); err != nil {
		t.Fatal(err)
	}
	symSpace := t.TempDir()
	if _, err := database.ImportNotionZIP(symSpace, "", symZipPath); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink zip entry to be rejected, got err=%v", err)
	}
}

func TestCSVInferencePreservesCommaProseAndDetectsTagColumns(t *testing.T) {
	t.Run("prose with commas stays text", func(t *testing.T) {
		root := t.TempDir()
		csvInput := strings.Join([]string{
			"名称,备注,自由列",
			"任务一,\"先订票,再订酒店\",\"先订票,再订酒店\"",
			"任务二,\"带护照,身份证,充电器\",普通文字",
			"任务三,\"妈妈说\"\"早点到\"\"\",普通文字",
			"任务四,\"第一行\n第二行\",普通文字",
			"任务五,没有逗号的一句话,普通文字",
		}, "\n")

		dbRel, res, err := database.ImportCSVAsNewDatabase(root, "", "备注导入", strings.NewReader(csvInput))
		if err != nil {
			t.Fatalf("ImportCSVAsNewDatabase: %v", err)
		}
		if res.CreatedRecords != 5 {
			t.Fatalf("expected 5 records, got %+v", res)
		}
		store, err := database.Open(root, dbRel, nil)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		db := store.Database()
		for _, colName := range []string{"备注", "自由列"} {
			var found *database.Property
			for i := range db.Properties {
				if db.Properties[i].Name == colName {
					found = &db.Properties[i]
					break
				}
			}
			if found == nil || found.Type != database.PropText {
				t.Fatalf("column %q inferred as %+v, want PropText", colName, found)
			}
		}

		var noteProp database.Property
		for _, p := range db.Properties {
			if p.Name == "备注" {
				noteProp = p
				break
			}
		}
		gotByTitle := map[string]string{}
		for _, rec := range store.Records() {
			gotByTitle[rec.Title] = rec.ValueFor(noteProp).Text
		}
		wantByTitle := map[string]string{
			"任务一": "先订票,再订酒店",
			"任务二": "带护照,身份证,充电器",
			"任务三": `妈妈说"早点到"`,
			"任务四": "第一行\n第二行",
			"任务五": "没有逗号的一句话",
		}
		for title, want := range wantByTitle {
			if got := gotByTitle[title]; got != want {
				t.Fatalf("record %q 备注 = %q, want %q", title, got, want)
			}
		}
	})

	t.Run("exported CSV round-trip keeps notes text and tags multi-select", func(t *testing.T) {
		root := t.TempDir()
		csvInput := strings.Join([]string{
			"名称,状态,标签,优先级,备注",
			"滑雪课,进行中,\"重要, 交通\",高,\"有,逗号\"",
			"订机票,进行中,\"重要, 交通\",高,\"出发, 返程 \"\"直飞\"\"\"",
			"酒店 B,进行中,灵感,中,\"有,逗号\"",
			"机场接送,未开始,交通,低,普通文字",
			"买保险,未开始,\"重要, 交通\",高,\"第一行\n第二行\"",
			"打印行程单,未开始,灵感,中,普通文字",
			"换外币,进行中,交通,低,\"有,逗号\"",
		}, "\n")

		dbRel, _, err := database.ImportCSVAsNewDatabase(root, "", "导出结果", strings.NewReader(csvInput))
		if err != nil {
			t.Fatalf("ImportCSVAsNewDatabase: %v", err)
		}
		store, err := database.Open(root, dbRel, nil)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		db := store.Database()
		wantTypes := map[string]database.PropertyType{
			"名称":  database.PropTitle,
			"状态":  database.PropStatus,
			"标签":  database.PropMultiSelect,
			"优先级": database.PropSelect,
			"备注":  database.PropText,
		}
		for name, want := range wantTypes {
			var found *database.Property
			for i := range db.Properties {
				if db.Properties[i].Name == name {
					found = &db.Properties[i]
					break
				}
			}
			if found == nil || found.Type != want {
				t.Fatalf("column %q inferred as %+v, want %q", name, found, want)
			}
		}

		var noteProp, tagProp database.Property
		for _, p := range db.Properties {
			if p.Name == "备注" {
				noteProp = p
			}
			if p.Name == "标签" {
				tagProp = p
			}
		}
		for _, rec := range store.Records() {
			if rec.Title == "滑雪课" {
				if got := rec.ValueFor(noteProp).Text; got != "有,逗号" {
					t.Fatalf("滑雪课 备注 = %q, want %q", got, "有,逗号")
				}
				tags := rec.ValueFor(tagProp).List
				if len(tags) != 2 || tags[0] != "重要" || tags[1] != "交通" {
					t.Fatalf("滑雪课 标签 = %v, want [重要 交通]", tags)
				}
			}
			if rec.Title == "订机票" {
				want := `出发, 返程 "直飞"`
				if got := rec.ValueFor(noteProp).Text; got != want {
					t.Fatalf("订机票 备注 = %q, want %q", got, want)
				}
			}
		}
	})

	t.Run("InferPropertyType edge cases", func(t *testing.T) {
		if p := database.InferPropertyType("Tags", []string{"Go, Rust", "Go", "Python"}, false); p.Type != database.PropMultiSelect {
			t.Fatalf("Tags inferred as %q, want PropMultiSelect", p.Type)
		}
		if p := database.InferPropertyType("分类", []string{"工作, 紧急", "生活"}, false); p.Type != database.PropMultiSelect {
			t.Fatalf("分类 with commas inferred as %q, want PropMultiSelect", p.Type)
		}
		if p := database.InferPropertyType("Stage", []string{"Plan", "Build", "Ship"}, false); p.Type != database.PropStatus {
			t.Fatalf("Stage inferred as %q, want PropStatus", p.Type)
		}
		if p := database.InferPropertyType("说明", []string{"简单", "简单", "简单", "简单"}, false); p.Type != database.PropText {
			t.Fatalf("说明 (text header) inferred as %q, want PropText", p.Type)
		}
		if p := database.InferPropertyType("句子", []string{"甲", "乙", "丙"}, false); p.Type != database.PropText {
			t.Fatalf("all-unique 3-row column inferred as %q, want PropText", p.Type)
		}
	})
}
