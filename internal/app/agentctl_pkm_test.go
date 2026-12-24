package app

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/mdz"
	"github.com/Ciao1019/ArcMD/internal/plugin"
	"github.com/Ciao1019/ArcMD/internal/vault"
)

func mustControlErr(t *testing.T, cfg Config, action string, params any) error {
	t.Helper()
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		raw = b
	}
	_, _, err := ExecuteControl(context.Background(), cfg, ControlRequest{
		Action: action,
		Params: raw,
	})
	if err == nil {
		t.Fatalf("expected ExecuteControl(%s) to return error, got nil", action)
	}
	return err
}

func makeTestPluginZip(t *testing.T, man plugin.Manifest) ([]byte, string) {
	t.Helper()
	manBytes, err := json.Marshal(man)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(plugin.ManifestFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(manBytes); err != nil {
		t.Fatal(err)
	}
	wMain, err := zw.Create(man.Main)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wMain.Write([]byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	sum := sha256.Sum256(b)
	return b, hex.EncodeToString(sum[:])
}

func TestAgentCtlDailyNotes(t *testing.T) {
	origToday := today
	fixedNow := time.Date(2026, 12, 4, 9, 30, 0, 0, time.Local)
	today = func() time.Time { return fixedNow }
	defer func() { today = origToday }()

	cfg := testControlConfig(t)
	spOut, _ := mustControl(t, cfg, "space.create", map[string]any{
		"name":   "日记测试",
		"switch": true,
	})
	spRoot := spOut["root"].(string)

	// Seed a daily template in .arcmd/templates/日记.md.
	if err := vault.Write(spRoot, ".arcmd/templates/日记.md", "# {{date}} {{weekday}}\n\n## 今日计划\n\n- [ ] 晨会\n\n## 随手记\n\n"); err != nil {
		t.Fatal(err)
	}

	// 1. daily.info before creation.
	info, _ := mustControl(t, cfg, "daily.info", map[string]any{"space": "日记测试"})
	if info["exists"] != false || info["date"] != "2026-12-04" {
		t.Fatalf("unexpected daily.info before create: %+v", info)
	}
	mustControlErr(t, cfg, "daily.read", map[string]any{"space": "日记测试"})

	// 2. daily.append creates from template and appends under heading.
	appRes, _ := mustControl(t, cfg, "daily.append", map[string]any{
		"space":   "日记测试",
		"heading": "## 随手记",
		"content": "- 完成了 PKM 控制层",
	})
	if appRes["created"] != true || appRes["date"] != "2026-12-04" {
		t.Fatalf("unexpected daily.append result: %+v", appRes)
	}

	// 3. daily.prepend inserts at top of heading.
	prepRes, _ := mustControl(t, cfg, "daily.prepend", map[string]any{
		"space":   "日记测试",
		"heading": "## 今日计划",
		"content": "- [ ] 优先项",
	})
	if prepRes["created"] != false {
		t.Fatalf("expected second daily write created=false, got %+v", prepRes)
	}

	// 4. daily.info now reports exists=true.
	info2, _ := mustControl(t, cfg, "daily.info", map[string]any{"space": "日记测试"})
	if info2["exists"] != true {
		t.Fatalf("expected daily.info exists=true, got %+v", info2)
	}

	// 5. daily.read with and without line numbers.
	readRes, _ := mustControl(t, cfg, "daily.read", map[string]any{
		"space":           "日记测试",
		"withLineNumbers": true,
	})
	content := readRes["content"].(string)
	if !strings.Contains(content, "L1: # 2026-12-04") ||
		!strings.Contains(content, "- [ ] 优先项") ||
		!strings.Contains(content, "- 完成了 PKM 控制层") {
		t.Fatalf("unexpected daily.read content:\n%s", content)
	}
	// Verify prepend placed 优先项 before 晨会.
	if strings.Index(content, "优先项") > strings.Index(content, "晨会") {
		t.Fatalf("expected prepended item before existing item:\n%s", content)
	}
}

func TestAgentCtlTasksHeadlessAndLiveIPC(t *testing.T) {
	origToday := today
	today = func() time.Time { return time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local) }
	defer func() { today = origToday }()

	cfg := testControlConfig(t)
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.prefs.TourSeen = true
	a.tour = tour{}

	var uiMu sync.Mutex
	a.controlExec = func(fn func() (any, error)) (any, error) {
		uiMu.Lock()
		defer uiMu.Unlock()
		return fn()
	}
	if err := a.startAgentIPC(); err != nil {
		t.Fatal(err)
	}
	defer a.stopAgentIPC()

	taskDoc := strings.Join([]string{
		"---",
		"owner: team",
		"---",
		"",
		"# Sprint",
		"",
		"## Backend",
		"",
		"- [ ] Write backend actions",
		"- [x] Design contract",
		"- [-] Dropped idea",
		"",
		"```markdown",
		"- [ ] Not a real task inside code fence",
		"```",
		"",
	}, "\n")

	mustControl(t, cfg, "doc.create", map[string]any{
		"path":    "Sprint.md",
		"content": taskDoc,
		"open":    true,
	})
	mustControl(t, cfg, "daily.append", map[string]any{
		"content": "- [ ] Daily inbox item",
	})

	// List all tasks across space (code fence task must be excluded; Welcome.md also contains starter checkboxes).
	allRes, live := mustControl(t, cfg, "tasks.list", map[string]any{})
	if !live {
		t.Fatal("expected live IPC mode")
	}
	var sprintTasks, dailyCount int
	for _, rawTask := range allRes["tasks"].([]any) {
		tm := rawTask.(map[string]any)
		switch {
		case tm["path"] == "Sprint.md":
			sprintTasks++
			if strings.Contains(tm["text"].(string), "Not a real task") {
				t.Fatalf("code-fenced task should be excluded: %+v", tm)
			}
		case strings.Contains(tm["path"].(string), "2026-12-04"):
			dailyCount++
		}
	}
	if sprintTasks != 3 || dailyCount != 1 {
		t.Fatalf("expected 3 tasks in Sprint.md and 1 in daily note, got sprint=%d daily=%d all=%+v", sprintTasks, dailyCount, allRes)
	}

	// Filter by file + status="todo" + query.
	todoRes, _ := mustControl(t, cfg, "tasks.list", map[string]any{
		"file":   "Sprint",
		"status": "todo",
		"query":  "backend",
	})
	tasks := todoRes["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("expected 1 filtered todo task, got %+v", todoRes)
	}
	first := tasks[0].(map[string]any)
	lineNo := int(first["line"].(float64))
	if first["heading"] != "Backend" || first["done"] != false {
		t.Fatalf("unexpected task metadata: %+v", first)
	}

	// Filter by custom status "-".
	cancelledRes, _ := mustControl(t, cfg, "tasks.list", map[string]any{
		"file":   "Sprint.md",
		"status": "-",
	})
	if int(cancelledRes["count"].(float64)) != 1 {
		t.Fatalf("expected 1 '-' task, got %+v", cancelledRes)
	}

	// Filter by daily=true.
	dailyTasks, _ := mustControl(t, cfg, "tasks.list", map[string]any{"daily": true})
	if int(dailyTasks["count"].(float64)) != 1 {
		t.Fatalf("expected 1 daily task, got %+v", dailyTasks)
	}

	// Update task via live IPC (toggle -> done -> set "/") and verify undo & conflict-free live editor.
	upd1, _ := mustControl(t, cfg, "tasks.update", map[string]any{
		"path": "Sprint.md",
		"line": lineNo,
		"op":   "toggle",
	})
	if upd1["status"] != "x" || upd1["done"] != true {
		t.Fatalf("expected toggled task done, got %+v", upd1)
	}
	uiMu.Lock()
	if a.doc == nil || a.doc.rel != "Sprint.md" || a.doc.conflict {
		uiMu.Unlock()
		t.Fatalf("expected live Sprint.md synced cleanly without conflict")
	}
	if !a.doc.ed.Engine.CanUndo() {
		uiMu.Unlock()
		t.Fatal("expected live tasks.update to preserve undo")
	}
	uiMu.Unlock()

	upd2, _ := mustControl(t, cfg, "tasks.update", map[string]any{
		"path":   "Sprint.md",
		"line":   lineNo,
		"op":     "set",
		"status": "/",
	})
	if upd2["status"] != "/" || upd2["done"] != false {
		t.Fatalf("expected status='/', got %+v", upd2)
	}

	// Attempting to update a code-fenced line must fail.
	mustControlErr(t, cfg, "tasks.update", map[string]any{
		"path": "Sprint.md",
		"line": 14,
		"op":   "done",
	})
}

func TestAgentCtlTagsAndLinksGraph(t *testing.T) {
	cfg := testControlConfig(t)
	mustControl(t, cfg, "space.create", map[string]any{
		"name":   "GraphSpace",
		"switch": true,
	})

	mustControl(t, cfg, "doc.create", map[string]any{
		"space": "GraphSpace",
		"path":  "Hub.md",
		"content": strings.Join([]string{
			"---",
			"tags:",
			"  - core",
			"  - design",
			"---",
			"# Hub",
			"",
			"Links to [[Alpha|First]], [[Beta#Intro]], ![[Alpha#Details]], and [[Ghost Note]].",
			"Tags: #arch/2026 and `#ignored-tag` and `[[IgnoredLink]]`.",
			"",
			"```",
			"#fenced-tag [[FencedLink]]",
			"```",
		}, "\n"),
	})
	mustControl(t, cfg, "doc.create", map[string]any{
		"space":   "GraphSpace",
		"path":    "Notes/Alpha.md",
		"content": "# Alpha\n\n## Details\n\nBack to [[Hub]] and #core #arch/2026.\n",
	})
	mustControl(t, cfg, "doc.create", map[string]any{
		"space":   "GraphSpace",
		"path":    "Beta.md",
		"content": "# Beta\n\n## Intro\n\nNo outgoing links here, only #core.\n",
	})
	mustControl(t, cfg, "doc.create", map[string]any{
		"space":   "GraphSpace",
		"path":    "Lonely.md",
		"content": "# Lonely\n\nSelf link [[Lonely]] and missing [[Ghost Note]].\n",
	})

	// 1. tags.list sorted by count.
	tagsRes, _ := mustControl(t, cfg, "tags.list", map[string]any{
		"space": "GraphSpace",
		"sort":  "count",
	})
	tags := tagsRes["tags"].([]any)
	if len(tags) != 3 {
		t.Fatalf("expected 3 unique tags (core, arch/2026, design), got %+v", tags)
	}
	topTag := tags[0].(map[string]any)
	if topTag["name"] != "core" || int(topTag["count"].(float64)) != 3 {
		t.Fatalf("expected top tag 'core' count=3, got %+v", topTag)
	}

	// Filter by hierarchical tag prefix.
	archTags, _ := mustControl(t, cfg, "tags.list", map[string]any{
		"space": "GraphSpace",
		"tag":   "arch",
	})
	if int(archTags["count"].(float64)) != 1 {
		t.Fatalf("expected 1 tag matching prefix 'arch', got %+v", archTags)
	}

	// 2. links.outgoing on Hub.md.
	outRes, _ := mustControl(t, cfg, "links.outgoing", map[string]any{
		"space": "GraphSpace",
		"file":  "Hub",
	})
	links := outRes["links"].([]any)
	if len(links) != 4 {
		t.Fatalf("expected 4 outgoing refs (3 links + 1 embed), got %+v", links)
	}

	// 3. links.backlinks on Alpha.md (by note title).
	blRes, _ := mustControl(t, cfg, "links.backlinks", map[string]any{
		"space": "GraphSpace",
		"file":  "Alpha",
	})
	if blRes["path"] != "Notes/Alpha.md" || int(blRes["count"].(float64)) != 1 {
		t.Fatalf("expected 1 backlink line from Hub.md to Notes/Alpha.md, got %+v", blRes)
	}

	// 4. links.unresolved.
	unres, _ := mustControl(t, cfg, "links.unresolved", map[string]any{"space": "GraphSpace"})
	uList := unres["unresolved"].([]any)
	if len(uList) != 1 {
		t.Fatalf("expected 1 unresolved target ('Ghost Note'), got %+v", uList)
	}
	ghost := uList[0].(map[string]any)
	if ghost["target"] != "Ghost Note" || int(ghost["count"].(float64)) != 2 {
		t.Fatalf("expected Ghost Note count=2, got %+v", ghost)
	}

	// 5. links.orphans (Lonely.md has only self-link -> 0 incoming from other docs).
	orphansRes, _ := mustControl(t, cfg, "links.orphans", map[string]any{"space": "GraphSpace"})
	orphans := orphansRes["files"].([]any)
	if len(orphans) != 1 || orphans[0] != "Lonely.md" {
		t.Fatalf("expected [Lonely.md] as orphan, got %+v", orphans)
	}

	// 6. links.deadends (Beta.md has 0 outgoing links).
	deadRes, _ := mustControl(t, cfg, "links.deadends", map[string]any{"space": "GraphSpace"})
	deadends := deadRes["files"].([]any)
	if len(deadends) != 1 || deadends[0] != "Beta.md" {
		t.Fatalf("expected [Beta.md] as deadend, got %+v", deadends)
	}
}

func TestAgentCtlPropertiesAndAliases(t *testing.T) {
	cfg := testControlConfig(t)
	mustControl(t, cfg, "space.create", map[string]any{
		"name":   "PropSpace",
		"switch": true,
	})
	mustControl(t, cfg, "doc.create", map[string]any{
		"space":   "PropSpace",
		"path":    "Spec.md",
		"content": "# Spec\n\nBody text.\n",
	})
	mustControl(t, cfg, "doc.create", map[string]any{
		"space":   "PropSpace",
		"path":    "Guide.md",
		"content": "---\nstatus: published\nalias: Handbook, Manual\n---\n\n# Guide\n",
	})

	// Set typed properties: text (numeric string forced quoted), number, boolean, list.
	mustControl(t, cfg, "prop.set", map[string]any{
		"space": "PropSpace", "path": "Spec.md", "name": "code", "value": "123", "type": "text",
	})
	mustControl(t, cfg, "prop.set", map[string]any{
		"space": "PropSpace", "path": "Spec.md", "name": "priority", "value": "2", "type": "number",
	})
	mustControl(t, cfg, "prop.set", map[string]any{
		"space": "PropSpace", "path": "Spec.md", "name": "published", "value": "true", "type": "boolean",
	})
	mustControl(t, cfg, "prop.set", map[string]any{
		"space": "PropSpace", "path": "Spec.md", "name": "aliases", "value": "RFC-1, Core Spec", "type": "list",
	})
	mustControl(t, cfg, "prop.set", map[string]any{
		"space": "PropSpace", "path": "Spec.md", "name": "status", "value": "draft",
	})

	// Read back each property and verify type preservation.
	codeRes, _ := mustControl(t, cfg, "prop.read", map[string]any{"space": "PropSpace", "path": "Spec.md", "name": "code"})
	if codeRes["exists"] != true || codeRes["type"] != "text" || codeRes["value"] != "123" {
		t.Fatalf("expected quoted text '123', got %+v", codeRes)
	}
	prioRes, _ := mustControl(t, cfg, "prop.read", map[string]any{"space": "PropSpace", "path": "Spec.md", "name": "priority"})
	if prioRes["type"] != "number" || prioRes["value"].(float64) != 2 {
		t.Fatalf("expected number 2, got %+v", prioRes)
	}
	pubRes, _ := mustControl(t, cfg, "prop.read", map[string]any{"space": "PropSpace", "path": "Spec.md", "name": "published"})
	if pubRes["type"] != "boolean" || pubRes["value"] != true {
		t.Fatalf("expected boolean true, got %+v", pubRes)
	}

	// Single-doc prop.list.
	docProps, _ := mustControl(t, cfg, "prop.list", map[string]any{"space": "PropSpace", "path": "Spec.md"})
	if int(docProps["count"].(float64)) != 5 {
		t.Fatalf("expected 5 properties on Spec.md, got %+v", docProps)
	}

	// Vault-wide prop.list ("status" appears in both Spec.md and Guide.md).
	vaultProps, _ := mustControl(t, cfg, "prop.list", map[string]any{"space": "PropSpace"})
	pList := vaultProps["properties"].([]any)
	firstProp := pList[0].(map[string]any)
	if firstProp["name"] != "status" || int(firstProp["count"].(float64)) != 2 {
		t.Fatalf("expected top vault property 'status' with count=2, got %+v", pList)
	}

	// aliases.list across space (2 from Spec.md + 2 from Guide.md).
	alRes, _ := mustControl(t, cfg, "aliases.list", map[string]any{"space": "PropSpace"})
	if int(alRes["count"].(float64)) != 4 {
		t.Fatalf("expected 4 aliases across space, got %+v", alRes)
	}

	// prop.remove.
	remRes, _ := mustControl(t, cfg, "prop.remove", map[string]any{
		"space": "PropSpace", "path": "Spec.md", "name": "priority",
	})
	if remRes["removed"] != true {
		t.Fatalf("expected removed=true, got %+v", remRes)
	}
	goneRes, _ := mustControl(t, cfg, "prop.read", map[string]any{
		"space": "PropSpace", "path": "Spec.md", "name": "priority",
	})
	if goneRes["exists"] != false {
		t.Fatalf("expected removed property exists=false, got %+v", goneRes)
	}
}

func TestAgentCtlTemplates(t *testing.T) {
	origToday := today
	today = func() time.Time { return time.Date(2026, 12, 4, 14, 15, 0, 0, time.Local) }
	defer func() { today = origToday }()

	cfg := testControlConfig(t)
	spOut, _ := mustControl(t, cfg, "space.create", map[string]any{
		"name":   "TmplSpace",
		"switch": true,
	})
	spRoot := spOut["root"].(string)

	if err := vault.Write(spRoot, ".arcmd/templates/Meeting.md", "# {{title}}\n\nDate: {{date}} {{time}}\n"); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(spRoot, ".arcmd/templates/RFC.md", "# RFC: {{title}}\n"); err != nil {
		t.Fatal(err)
	}

	listRes, _ := mustControl(t, cfg, "template.list", map[string]any{"space": "TmplSpace"})
	if int(listRes["count"].(float64)) != 2 {
		t.Fatalf("expected 2 templates, got %+v", listRes)
	}

	rawRes, _ := mustControl(t, cfg, "template.read", map[string]any{
		"space": "TmplSpace", "name": "Meeting", "resolve": false,
	})
	if !strings.Contains(rawRes["content"].(string), "{{title}}") {
		t.Fatalf("expected raw placeholders, got %q", rawRes["content"])
	}

	resolvedRes, _ := mustControl(t, cfg, "template.read", map[string]any{
		"space": "TmplSpace", "name": "Meeting", "resolve": true, "title": "Weekly Sync",
	})
	got := resolvedRes["content"].(string)
	if !strings.Contains(got, "# Weekly Sync") || !strings.Contains(got, "2026-12-04 14:15") {
		t.Fatalf("expected resolved template, got %q", got)
	}
}

func TestAgentCtlHistoryAndRestore(t *testing.T) {
	cfg := testControlConfig(t)
	spOut, _ := mustControl(t, cfg, "space.create", map[string]any{
		"name":   "HistSpace",
		"switch": true,
	})
	spRoot := spOut["root"].(string)

	mustControl(t, cfg, "doc.create", map[string]any{
		"space":   "HistSpace",
		"path":    "Draft.md",
		"content": "# Draft\n\nVersion one line.\n",
	})
	// Save a named milestone explicitly for testing milestone lookup.
	if _, err := history.SaveMilestone(spRoot, "Draft.md", "# Draft\n\nVersion one line.\n", "v1-baseline", time.Now().Add(-20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	// Edit document so a new version is recorded.
	mustControl(t, cfg, "doc.edit", map[string]any{
		"space":   "HistSpace",
		"path":    "Draft.md",
		"mode":    "replace",
		"content": "# Draft\n\nVersion two line.\nAdded line.\n",
	})

	listRes, _ := mustControl(t, cfg, "history.list", map[string]any{
		"space": "HistSpace", "path": "Draft.md",
	})
	versions := listRes["versions"].([]any)
	if len(versions) < 2 {
		t.Fatalf("expected at least 2 versions, got %+v", listRes)
	}

	// Read by milestone label.
	readRes, _ := mustControl(t, cfg, "history.read", map[string]any{
		"space": "HistSpace", "path": "Draft.md", "version": "v1-baseline",
	})
	if !strings.Contains(readRes["content"].(string), "Version one line.") || readRes["label"] != "v1-baseline" {
		t.Fatalf("unexpected history.read milestone: %+v", readRes)
	}

	// Default history.diff compares previous version against current.
	diffRes, _ := mustControl(t, cfg, "history.diff", map[string]any{
		"space": "HistSpace", "path": "Draft.md",
	})
	diffTxt := diffRes["diff"].(string)
	if !strings.Contains(diffTxt, "-Version one line.") || !strings.Contains(diffTxt, "+Version two line.") ||
		int(diffRes["added"].(float64)) < 1 || int(diffRes["removed"].(float64)) < 1 {
		t.Fatalf("unexpected unified diff: %+v", diffRes)
	}

	// Restore v1-baseline.
	restRes, _ := mustControl(t, cfg, "history.restore", map[string]any{
		"space": "HistSpace", "path": "Draft.md", "version": "v1-baseline",
	})
	if restRes["restoredID"] == "" {
		t.Fatalf("unexpected history.restore result: %+v", restRes)
	}
	after, err := vault.Read(spRoot, "Draft.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(after, "Version one line.") || strings.Contains(after, "Version two line.") {
		t.Fatalf("expected restored v1 content on disk, got:\n%s", after)
	}
	// What the document was before is still a version.
	kept, err := history.List(spRoot, "Draft.md")
	if err != nil || !slices.ContainsFunc(kept, func(v history.Version) bool {
		was, err := history.Read(spRoot, "Draft.md", v)
		return err == nil && strings.Contains(was, "Version two line.")
	}) {
		t.Fatalf("version two is gone: %+v, %v", kept, err)
	}
}

func TestAgentCtlExportHeadlessPDFMDZMD(t *testing.T) {
	cfg := testControlConfig(t)
	spOut, _ := mustControl(t, cfg, "space.create", map[string]any{
		"name":   "ExportSpace",
		"switch": true,
	})
	spRoot := spOut["root"].(string)

	// Place a real local PNG next to the document so PDF and MDZ bundle it.
	imgBytes := makeBookSnapshotPNG(t, 40, 20, color.RGBA{R: 220, A: 255}, color.RGBA{G: 180, A: 255}, color.RGBA{B: 240, A: 255})
	if err := os.MkdirAll(filepath.Join(spRoot, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(spRoot, "assets", "pic.png"), imgBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	mustControl(t, cfg, "doc.create", map[string]any{
		"space": "ExportSpace",
		"path":  "Report.md",
		"content": strings.Join([]string{
			"# Quarterly Report",
			"",
			"## Summary",
			"",
			"Inline math $E = mc^2$ and local image:",
			"",
			"![Chart](assets/pic.png)",
			"",
		}, "\n"),
	})

	outDir := t.TempDir()

	// 1. Headless PDF export (no GUI window!).
	pdfOut := filepath.Join(outDir, "nested", "report.pdf")
	pdfRes, live := mustControl(t, cfg, "export.doc", map[string]any{
		"space":  "ExportSpace",
		"path":   "Report.md",
		"format": "pdf",
		"out":    pdfOut,
	})
	if live {
		t.Fatal("expected headless mode")
	}
	if pdfRes["out"] != pdfOut || int(pdfRes["pages"].(float64)) < 1 || int(pdfRes["bytes"].(float64)) == 0 {
		t.Fatalf("unexpected pdf export result: %+v", pdfRes)
	}
	pdfData, err := os.ReadFile(pdfOut)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(pdfData, []byte("%PDF-1.4")) || !bytes.Contains(pdfData, []byte("/Subtype /Type3")) || !bytes.Contains(pdfData, []byte("/Subtype /Image")) {
		t.Fatalf("exported headless PDF missing vector text or embedded image markers")
	}

	// 2. Headless MDZ export.
	mdzOut := filepath.Join(outDir, "report.mdz")
	mdzRes, _ := mustControl(t, cfg, "export.doc", map[string]any{
		"space":  "ExportSpace",
		"path":   "Report.md",
		"format": "mdz",
		"out":    mdzOut,
	})
	if mdzRes["out"] != mdzOut || int(mdzRes["bytes"].(float64)) == 0 {
		t.Fatalf("unexpected mdz export result: %+v", mdzRes)
	}
	arc, err := mdz.Open(mdzOut)
	if err != nil {
		t.Fatalf("mdz.Open failed on exported archive: %v", err)
	}
	if !arc.HasFile("index.md") || !arc.HasFile("assets/pic.png") {
		_ = arc.Close()
		t.Fatalf("expected index.md and assets/pic.png inside exported .mdz")
	}
	_ = arc.Close()

	// 3. Headless MD export (format inferred from out extension).
	mdOut := filepath.Join(outDir, "copy.md")
	mdRes, _ := mustControl(t, cfg, "export.doc", map[string]any{
		"space": "ExportSpace",
		"path":  "Report.md",
		"out":   mdOut,
	})
	if mdRes["format"] != "md" {
		t.Fatalf("expected inferred format='md', got %+v", mdRes)
	}
	mdBytes, err := os.ReadFile(mdOut)
	if err != nil || !strings.Contains(string(mdBytes), "Quarterly Report") {
		t.Fatalf("unexpected exported markdown: %q %v", string(mdBytes), err)
	}

	// 4. Headless whiteboard PDF export.
	mustControl(t, cfg, "whiteboard.write", map[string]any{
		"space":   "ExportSpace",
		"path":    "Board.excalidraw.svg",
		"mermaid": "flowchart LR\n  A[CLI] --> B[PDF]",
	})
	boardPDF := filepath.Join(outDir, "board.pdf")
	mustControl(t, cfg, "export.doc", map[string]any{
		"space":  "ExportSpace",
		"path":   "Board.excalidraw.svg",
		"format": "pdf",
		"out":    boardPDF,
	})
	bData, err := os.ReadFile(boardPDF)
	if err != nil || !bytes.HasPrefix(bData, []byte("%PDF-1.4")) {
		t.Fatalf("expected valid whiteboard PDF, err=%v", err)
	}
}

func TestAgentCtlPluginsLifecycle(t *testing.T) {
	cfg := testControlConfig(t)

	man := plugin.Manifest{
		ID:          "dev.arcmd.test-cli-plugin",
		Name:        "Test CLI Plugin",
		Version:     "1.2.3",
		Description: "Plugin for control-layer tests",
		Author:      "ArcMD",
		Runtime:     plugin.RuntimeWASM,
		Main:        "plugin.wasm",
		Permissions: []plugin.Permission{plugin.PermSpaceRead},
		Contributes: plugin.Contributes{
			Commands: []plugin.Command{{ID: "hello", Title: "Say Hello"}},
		},
	}
	zipBytes, shaHex := makeTestPluginZip(t, man)
	zipPath := filepath.Join(t.TempDir(), "test-plugin.zip")
	if err := os.WriteFile(zipPath, zipBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. List initially empty.
	emptyRes, _ := mustControl(t, cfg, "plugin.list", nil)
	if int(emptyRes["count"].(float64)) != 0 {
		t.Fatalf("expected 0 installed plugins, got %+v", emptyRes)
	}

	// 2. Install from local zip.
	instRes, _ := mustControl(t, cfg, "plugin.install", map[string]any{"source": zipPath})
	if instRes["id"] != man.ID || instRes["version"] != "1.2.3" || instRes["enabled"] != true {
		t.Fatalf("unexpected plugin.install result: %+v", instRes)
	}

	// 3. Info & list.
	infoRes, _ := mustControl(t, cfg, "plugin.info", map[string]any{"id": man.ID})
	if infoRes["name"] != man.Name || len(infoRes["permissions"].([]any)) != 1 {
		t.Fatalf("unexpected plugin.info: %+v", infoRes)
	}

	// 4. Disable -> check filtered list -> Enable.
	disRes, _ := mustControl(t, cfg, "plugin.disable", map[string]any{"id": man.ID})
	if disRes["enabled"] != false {
		t.Fatalf("expected enabled=false, got %+v", disRes)
	}
	onlyEnabled, _ := mustControl(t, cfg, "plugin.list", map[string]any{"enabled": true})
	if int(onlyEnabled["count"].(float64)) != 0 {
		t.Fatalf("expected 0 enabled plugins, got %+v", onlyEnabled)
	}
	onlyDisabled, _ := mustControl(t, cfg, "plugin.list", map[string]any{"disabled": true})
	if int(onlyDisabled["count"].(float64)) != 1 {
		t.Fatalf("expected 1 disabled plugin, got %+v", onlyDisabled)
	}
	enRes, _ := mustControl(t, cfg, "plugin.enable", map[string]any{"id": man.ID})
	if enRes["enabled"] != true {
		t.Fatalf("expected enabled=true, got %+v", enRes)
	}

	// 5. Uninstall.
	unRes, _ := mustControl(t, cfg, "plugin.uninstall", map[string]any{"id": man.ID})
	if unRes["uninstalled"] != true {
		t.Fatalf("expected uninstalled=true, got %+v", unRes)
	}
	mustControlErr(t, cfg, "plugin.info", map[string]any{"id": man.ID})

	// 6. Install via catalog ID over HTTPS (mock TLS server + live App).
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			idx := plugin.Index{
				Version: 1,
				Plugins: []plugin.Listing{{
					ID:          man.ID,
					Name:        man.Name,
					Version:     man.Version,
					Description: man.Description,
					Download:    srv.URL + "/pkg.zip",
					SHA256:      shaHex,
				}},
			}
			_ = json.NewEncoder(w).Encode(idx)
		case "/pkg.zip":
			_, _ = w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	liveApp, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	liveApp.pluginsUI.httpClient = srv.Client()
	liveApp.pluginsUI.registryURL = srv.URL + "/index.json"
	pRaw, _ := json.Marshal(map[string]any{"source": man.ID})
	catRes, err := liveApp.handleControl(ControlRequest{Action: "plugin.install", Params: pRaw})
	if err != nil {
		t.Fatalf("catalog plugin.install failed: %v", err)
	}
	if catRes.(map[string]any)["id"] != man.ID || liveApp.findInstalledPlugin(man.ID) == nil {
		t.Fatalf("expected live App to reload installed catalog plugin, got %+v", catRes)
	}

	// 7. Check and apply plugin updates via plugin.update while preserving disabled state.
	if _, err := liveApp.handleControl(ControlRequest{Action: "plugin.disable", Params: func() []byte { b, _ := json.Marshal(map[string]any{"id": man.ID}); return b }()}); err != nil {
		t.Fatal(err)
	}
	manV2 := man
	manV2.Version = "1.2.4"
	manV2.Permissions = append(slices.Clone(man.Permissions), plugin.PermSecrets)
	manV2Bytes, _ := json.Marshal(manV2)
	var v2Buf bytes.Buffer
	zw2 := zip.NewWriter(&v2Buf)
	w2a, _ := zw2.Create("arcmd-plugin.json")
	_, _ = w2a.Write(manV2Bytes)
	w2b, _ := zw2.Create("plugin.wasm")
	_, _ = w2b.Write([]byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00})
	_ = zw2.Close()
	zipV2Bytes := v2Buf.Bytes()
	sumV2 := sha256.Sum256(zipV2Bytes)
	shaV2Hex := hex.EncodeToString(sumV2[:])

	var srv2 *httptest.Server
	srv2 = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			idx := plugin.Index{
				Version: 1,
				Plugins: []plugin.Listing{{
					ID:          manV2.ID,
					Name:        manV2.Name,
					Version:     manV2.Version,
					Description: manV2.Description,
					Permissions: manV2.Permissions,
					Download:    srv2.URL + "/pkg-v2.zip",
					SHA256:      shaV2Hex,
				}},
			}
			_ = json.NewEncoder(w).Encode(idx)
		case "/pkg-v2.zip":
			_, _ = w.Write(zipV2Bytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv2.Close()
	liveApp.pluginsUI.httpClient = srv2.Client()
	liveApp.pluginsUI.registryURL = srv2.URL + "/index.json"

	chkRaw, _ := json.Marshal(map[string]any{"check": true})
	chkRes, err := liveApp.dispatchControl(context.Background(), ControlRequest{Action: "plugin.update", Params: chkRaw})
	if err != nil {
		t.Fatalf("plugin.update check failed: %v", err)
	}
	chkMap := chkRes.(map[string]any)
	if chkMap["updatesAvailable"] != 1 || chkMap["updatedCount"] != 0 {
		t.Fatalf("unexpected plugin.update check summary: %+v", chkMap)
	}

	pending, err := liveApp.dispatchControl(context.Background(), ControlRequest{Action: "plugin.update"})
	if err != nil {
		t.Fatal(err)
	}
	pendingMap := pending.(map[string]any)
	items := pendingMap["plugins"].([]pluginUpdateItem)
	if pendingMap["confirmationCount"] != 1 || pendingMap["updatedCount"] != 0 || len(items) != 1 || items[0].Status != "requires_confirmation" || !slices.Equal(items[0].AddedPermissions, []plugin.Permission{plugin.PermSecrets}) {
		t.Fatalf("missing permission decision: %+v", pending)
	}
	if got := liveApp.findInstalledPlugin(man.ID); got.Manifest.Version != man.Version || got.Enabled {
		t.Fatalf("pending update changed installation: %+v", got)
	}
	grantAll, _ := json.Marshal(map[string]any{"allowPermissions": []string{"secrets"}})
	if _, err := liveApp.dispatchControl(context.Background(), ControlRequest{Action: "plugin.update", Params: grantAll}); err == nil {
		t.Fatal("unexpected permission grant across plugins")
	}
	updRaw, _ := json.Marshal(map[string]any{"id": man.ID, "allowPermissions": []string{"secrets"}})
	updRes, err := liveApp.dispatchControl(context.Background(), ControlRequest{Action: "plugin.update", Params: updRaw})
	if err != nil {
		t.Fatalf("plugin.update failed: %v", err)
	}
	updMap := updRes.(map[string]any)
	if updMap["updatedCount"] != 1 {
		t.Fatalf("expected updatedCount=1, got %+v", updMap)
	}
	updatedPlug := liveApp.findInstalledPlugin(man.ID)
	if updatedPlug == nil || updatedPlug.Manifest.Version != "1.2.4" || updatedPlug.Enabled {
		t.Fatalf("expected live App plugin at 1.2.4 preserving disabled state, got %+v", updatedPlug)
	}
}

func TestLivePluginUpdateCheckAllowsOtherRequestsAndCancelsFetch(t *testing.T) {
	cfg := testControlConfig(t)
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	man, archive, sum := buildMockPluginZip(t, testCloudSyncManifestJSON)
	if _, err := a.plugins.InstallArchive(archive, plugin.Listing{ID: man.ID, Version: man.Version, SHA256: sum}); err != nil {
		t.Fatal(err)
	}
	started, stopped, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	registry := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
			close(stopped)
		case <-release:
		}
	}))
	defer registry.Close()
	defer close(release)
	a.pluginsUI.httpClient, a.pluginsUI.registryURL = registry.Client(), registry.URL
	var uiMu sync.Mutex
	a.controlExec = func(fn func() (any, error)) (any, error) {
		uiMu.Lock()
		defer uiMu.Unlock()
		return fn()
	}
	if err := a.startAgentIPC(); err != nil {
		t.Fatal(err)
	}
	defer a.stopAgentIPC()
	deadline, end := context.WithTimeout(t.Context(), 5*time.Second)
	defer end()
	request, cancel := context.WithCancel(deadline)
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		_, _, err := ExecuteControl(request, cfg, ControlRequest{Action: "plugin.update", Params: json.RawMessage(`{"check":true}`)})
		finished <- err
	}()
	select {
	case <-started:
	case <-deadline.Done():
		t.Fatal("catalog request did not start")
	}
	if _, live, err := ExecuteControl(deadline, cfg, ControlRequest{Action: "plugin.list"}); err != nil || !live {
		t.Fatalf("catalog request blocked live plugin list: live=%v, err=%v", live, err)
	}
	cancel()
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled catalog check returned %v", err)
	}
	select {
	case <-stopped:
	case <-deadline.Done():
		t.Fatal("catalog fetch outlived its caller")
	}
}

func TestAgentCtlDocAndAppHelpers(t *testing.T) {
	cfg := testControlConfig(t)
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.prefs.TourSeen = true
	a.tour = tour{}

	var uiMu sync.Mutex
	a.controlExec = func(fn func() (any, error)) (any, error) {
		uiMu.Lock()
		defer uiMu.Unlock()
		return fn()
	}
	if err := a.startAgentIPC(); err != nil {
		t.Fatal(err)
	}
	defer a.stopAgentIPC()

	mustControl(t, cfg, "doc.create", map[string]any{
		"path":     "Projects/Alpha.md",
		"content":  "# Alpha Plan\n\n## Goals\n\nHello world 你好世界\n\n### Metrics\n\nDone.\n",
		"favorite": true,
		"open":     true,
	})
	mustControl(t, cfg, "doc.create", map[string]any{
		"path":    "Projects/Sub/Beta.md",
		"content": "# Beta\n",
		"pin":     true,
	})

	// 1. doc.active (live window has Projects/Alpha.md open).
	actRes, live := mustControl(t, cfg, "doc.active", nil)
	if !live || actRes["hasActive"] != true || actRes["path"] != "Projects/Alpha.md" {
		t.Fatalf("unexpected doc.active: %+v", actRes)
	}
	if int(actRes["wordCount"].(float64)) <= 0 {
		t.Fatalf("expected positive wordCount, got %+v", actRes)
	}

	// 2. doc.favorites (Welcome.md is favorited on first run + Projects/Alpha.md).
	favRes, _ := mustControl(t, cfg, "doc.favorites", nil)
	foundAlphaFav := false
	for _, item := range favRes["favorites"].([]any) {
		if item.(map[string]any)["path"] == "Projects/Alpha.md" {
			foundAlphaFav = true
		}
	}
	if !foundAlphaFav || int(favRes["count"].(float64)) < 1 {
		t.Fatalf("expected Projects/Alpha.md in favorites, got %+v", favRes)
	}

	// 3. doc.pinned.
	pinRes, _ := mustControl(t, cfg, "doc.pinned", nil)
	if int(pinRes["count"].(float64)) != 1 {
		t.Fatalf("expected 1 pinned item, got %+v", pinRes)
	}

	// 4. doc.folders.
	folRes, _ := mustControl(t, cfg, "doc.folders", nil)
	if int(folRes["count"].(float64)) < 2 {
		t.Fatalf("expected at least 2 folders (Projects, Projects/Sub), got %+v", folRes)
	}

	// 5. doc.outline (defaults to active doc Projects/Alpha.md!).
	olRes, _ := mustControl(t, cfg, "doc.outline", nil)
	headings := olRes["headings"].([]any)
	if olRes["path"] != "Projects/Alpha.md" || len(headings) != 3 {
		t.Fatalf("expected 3 headings on active doc, got %+v", olRes)
	}

	// 6. doc.random scoped to dir with read=true.
	randRes, _ := mustControl(t, cfg, "doc.random", map[string]any{
		"dir":  "Projects/Sub",
		"read": true,
	})
	if randRes["path"] != "Projects/Sub/Beta.md" || !strings.Contains(randRes["content"].(string), "# Beta") {
		t.Fatalf("unexpected doc.random: %+v", randRes)
	}

	// 7. app.version.
	verRes, _ := mustControl(t, cfg, "app.version", nil)
	if verRes["version"] != Version || verRes["liveWindow"] != true || verRes["configDir"] != cfg.ConfigDir {
		t.Fatalf("unexpected app.version: %+v", verRes)
	}

	// 8. app.reload.
	relRes, _ := mustControl(t, cfg, "app.reload", nil)
	if relRes["ok"] != true || relRes["liveWindow"] != true {
		t.Fatalf("unexpected app.reload: %+v", relRes)
	}
}
