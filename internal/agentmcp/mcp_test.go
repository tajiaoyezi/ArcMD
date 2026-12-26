package agentmcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestFormatGuideTopics(t *testing.T) {
	all := FormatGuide("all")
	for _, needle := range []string{
		"data-mark=",
		"data-highlight=",
		"arcmd-columns",
		"<colgroup>",
		".excalidraw.svg",
		"arcmd-db:view",
		"erDiagram",
	} {
		if !strings.Contains(all, needle) {
			t.Fatalf("FormatGuide(all) missing %q", needle)
		}
	}
	for _, topic := range FormatTopics {
		if got := FormatGuide(topic); len(got) < 120 {
			t.Fatalf("FormatGuide(%q) unexpectedly short: %d", topic, len(got))
		}
	}
}

func TestInstallSkillsAndMCPConfig(t *testing.T) {
	home := t.TempDir()
	// Fallback when no agent folders exist yet.
	paths, err := InstallSkills(home, "/usr/local/bin/arcmd")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || !strings.HasSuffix(paths[0], filepath.Join(".agents", "skills", "arcmd", "SKILL.md")) {
		t.Fatalf("unexpected fallback paths: %v", paths)
	}
	raw, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "name: arcmd") || !strings.Contains(string(raw), "/usr/local/bin/arcmd") {
		t.Fatalf("unexpected SKILL.md content: %s", raw)
	}

	// Detected Claude Code & Antigravity folders.
	home2 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home2, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home2, ".gemini", "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	paths2, err := InstallSkills(home2, "arcmd")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths2) != 2 {
		t.Fatalf("expected 2 detected skill paths, got %v", paths2)
	}

	cfgJSON := MCPConfigJSON("/Applications/ArcMD.app/Contents/MacOS/arcmd")
	var parsed map[string]any
	if err := json.Unmarshal([]byte(cfgJSON), &parsed); err != nil {
		t.Fatalf("invalid MCPConfigJSON: %v\n%s", err, cfgJSON)
	}
}

func TestMCPServerLineAndFramedTransport(t *testing.T) {
	caller := func(_ context.Context, action string, params json.RawMessage) (any, bool, error) {
		if action == "space.list" {
			return map[string]any{"spaces": []string{"Personal"}}, true, nil
		}
		return nil, false, fmt.Errorf("boom: %s", action)
	}

	// 1. Newline-delimited JSON-RPC (standard MCP stdio).
	reqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"arcmd_format_guide","arguments":{"topic":"inline"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"space_list","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"arcmd://skill"}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(reqs), &out, "0.3.0", caller); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 replies (notification skipped), got %d:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[1], `"whiteboard_write"`) || !strings.Contains(lines[1], `"database_records"`) {
		t.Fatalf("tools/list missing expected tools: %s", lines[1])
	}
	if !strings.Contains(lines[2], `data-mark`) {
		t.Fatalf("arcmd_format_guide reply missing data-mark: %s", lines[2])
	}
	if !strings.Contains(lines[3], `\"liveWindow\": true`) {
		t.Fatalf("space_list reply missing liveWindow: %s", lines[3])
	}

	// 2. Content-Length header-framed JSON-RPC.
	pingBody := `{"jsonrpc":"2.0","id":99,"method":"ping"}`
	framedIn := fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(pingBody), pingBody)
	var framedOut bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(framedIn), &framedOut, "0.3.0", caller); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(framedOut.String(), "Content-Length:") || !strings.Contains(framedOut.String(), `"id":99`) {
		t.Fatalf("unexpected framed reply: %q", framedOut.String())
	}
}

func TestResolveBinaryPathFallback(t *testing.T) {
	if got := ResolveBinaryCommand(); got != "arcmd" {
		t.Fatalf("expected ResolveBinaryCommand() under go test to fall back to 'arcmd', got %q", got)
	}
	cases := []struct {
		exe  string
		want string
	}{
		{"", "arcmd"},
		{"/var/folders/xx/go-build123456/b001/exe/arcmd", "arcmd"},
		{`C:\Users\dev\AppData\Local\Temp\go-build999\b001\exe\arcmd.exe`, "arcmd"},
		{"/private/var/folders/xx/AppTranslocation/ABCD/d/ArcMD.app/Contents/MacOS/arcmd", "arcmd"},
		{"/tmp/arcmd.test", "arcmd"},
		{"/usr/local/bin/arcmd", "/usr/local/bin/arcmd"},
		{"/Applications/ArcMD.app/Contents/MacOS/arcmd", "/Applications/ArcMD.app/Contents/MacOS/arcmd"},
	}
	for _, tc := range cases {
		if got := resolveBinaryPath(tc.exe); got != tc.want {
			t.Errorf("resolveBinaryPath(%q) = %q, want %q", tc.exe, got, tc.want)
		}
	}
}

type repeatByteReader struct {
	b   byte
	rem int64
}

func (r *repeatByteReader) Read(p []byte) (int, error) {
	if r.rem <= 0 {
		return 0, io.EOF
	}
	n := len(p)
	if int64(n) > r.rem {
		n = int(r.rem)
	}
	for i := 0; i < n; i++ {
		p[i] = r.b
	}
	r.rem -= int64(n)
	return n, nil
}

func TestReadRPCFrameRejectsOversizedNewlineLine(t *testing.T) {
	stream := io.MultiReader(
		strings.NewReader(`{"jsonrpc":"2.0","method":"`),
		&repeatByteReader{b: 'a', rem: maxRPCFrameBytes + 4096},
		strings.NewReader("\"}\n"),
	)
	_, framed, err := readRPCFrame(bufio.NewReaderSize(stream, 64*1024))
	if err == nil || !strings.Contains(err.Error(), "exceeds maximum size") {
		t.Fatalf("expected oversized line error, got framed=%v err=%v", framed, err)
	}
}

func TestResolveBinaryCommandPrefersPATHWhenMatching(t *testing.T) {
	dir := t.TempDir()
	realBin := filepath.Join(dir, "opt", "arcmd", "arcmd")
	linkBin := filepath.Join(dir, "bin", "arcmd")
	otherBin := filepath.Join(dir, "other", "arcmd")
	for _, p := range []string{realBin, otherBin} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(linkBin), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Run("symlink on PATH", func(t *testing.T) {
		symlinkOrSkip(t, realBin, linkBin)

		got := resolveBinaryCommand(realBin, func(name string) (string, error) {
			if name != "arcmd" {
				t.Fatalf("unexpected LookPath arg %q", name)
			}
			return linkBin, nil
		}, filepath.EvalSymlinks)
		if got != "arcmd" {
			t.Fatalf("expected PATH symlink match to return %q, got %q", "arcmd", got)
		}
	})

	gotDiff := resolveBinaryCommand(realBin, func(string) (string, error) {
		return otherBin, nil
	}, filepath.EvalSymlinks)
	if gotDiff != realBin {
		t.Fatalf("expected different PATH binary to keep %q, got %q", realBin, gotDiff)
	}

	gotMissing := resolveBinaryCommand(realBin, func(string) (string, error) {
		return "", fmt.Errorf("not found")
	}, filepath.EvalSymlinks)
	if gotMissing != realBin {
		t.Fatalf("expected LookPath failure to keep %q, got %q", realBin, gotMissing)
	}
}

func TestSkillMarkdownAvoidsHardcodedCLIPaths(t *testing.T) {
	md := SkillMarkdown("/opt/arcmd/arcmd")
	if strings.Contains(md, "/opt/arcmd/arcmd status -json") {
		t.Fatalf("expected CLI examples to use 'arcmd' instead of hardcoded '/opt/arcmd/arcmd'")
	}
	if !strings.Contains(md, "command -v arcmd") || !strings.Contains(md, "\narcmd status -json\n") {
		t.Fatalf("expected Binary Resolution block and portable 'arcmd status -json' example")
	}

	spaced := SkillMarkdown("/Applications/My ArcMD.app/Contents/MacOS/arcmd")
	if !strings.Contains(spaced, `"/Applications/My ArcMD.app/Contents/MacOS/arcmd"`) {
		t.Fatalf("expected quoted custom fallback path in Binary Resolution")
	}
	if !strings.Contains(spaced, "\narcmd status -json\n") {
		t.Fatalf("expected portable 'arcmd status -json' even when binPath has spaces")
	}
}

func TestAggregatedMCPToolsListingAndSchema(t *testing.T) {
	tools := Tools()
	byName := make(map[string]Tool, len(tools))
	for _, tool := range tools {
		byName[tool.Name] = tool
		_, inDirect := toolAction[tool.Name]
		_, inAgg := aggregatedToolOps[tool.Name]
		if !inDirect && !inAgg {
			t.Fatalf("tool %q exposed in Tools() but missing from toolAction and aggregatedToolOps", tool.Name)
		}
	}

	wantTools := []string{"doc_daily", "doc_tasks", "doc_graph", "doc_properties", "doc_history_export"}
	for _, name := range wantTools {
		tool, ok := byName[name]
		if !ok {
			t.Fatalf("expected aggregated tool %q in Tools()", name)
		}
		req, _ := tool.InputSchema["required"].([]string)
		if len(req) != 1 || req[0] != "op" {
			t.Fatalf("tool %q required = %v, want [op]", name, req)
		}
		props, _ := tool.InputSchema["properties"].(map[string]any)
		opProp, _ := props["op"].(map[string]any)
		enumVals, _ := opProp["enum"].([]string)
		ops := aggregatedToolOps[name]
		if len(enumVals) != len(ops) {
			t.Fatalf("tool %q schema op enum (%d) != aggregatedToolOps (%d)", name, len(enumVals), len(ops))
		}
		for _, ev := range enumVals {
			if _, ok := ops[ev]; !ok {
				t.Fatalf("tool %q schema op %q not mapped in aggregatedToolOps", name, ev)
			}
		}
	}

	// Verify SkillMarkdown mentions all 5 aggregated MCP tools.
	skill := SkillMarkdown("arcmd")
	for _, name := range wantTools {
		if !strings.Contains(skill, name) {
			t.Fatalf("SkillMarkdown missing MCP tool %q", name)
		}
	}
}

func TestAggregatedMCPToolsDispatchAllOps(t *testing.T) {
	type callRecord struct {
		action string
		params map[string]any
	}
	var last callRecord
	caller := func(_ context.Context, action string, raw json.RawMessage) (any, bool, error) {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, false, err
		}
		last = callRecord{action: action, params: m}
		return map[string]any{"dispatched": action}, false, nil
	}

	cases := []struct {
		tool       string
		argsJSON   string
		wantAction string
		check      func(t *testing.T, p map[string]any)
	}{
		// doc_daily (4 ops)
		{"doc_daily", `{"op":"info","space":"Work"}`, "daily.info", func(t *testing.T, p map[string]any) {
			if _, hasOp := p["op"]; hasOp {
				t.Fatalf("outer op leaked into daily.info: %v", p)
			}
			if p["space"] != "Work" {
				t.Fatalf("space = %v, want Work", p["space"])
			}
		}},
		{"doc_daily", `{"op":"read","withLineNumbers":true,"startLine":1,"endLine":5}`, "daily.read", func(t *testing.T, p map[string]any) {
			if p["withLineNumbers"] != true {
				t.Fatalf("withLineNumbers = %v", p["withLineNumbers"])
			}
		}},
		{"doc_daily", `{"op":"append","content":"- [ ] Ship","heading":"## Tasks","open":true}`, "daily.append", func(t *testing.T, p map[string]any) {
			if p["content"] != "- [ ] Ship" || p["heading"] != "## Tasks" || p["open"] != true {
				t.Fatalf("unexpected daily.append params: %v", p)
			}
		}},
		{"doc_daily", `{"op":"prepend","content":"> Focus"}`, "daily.prepend", nil},

		// doc_tasks (2 ops + action/taskOp/default inner op mapping)
		{"doc_tasks", `{"op":"list","space":"Work","daily":true,"status":"todo","query":"ship"}`, "tasks.list", func(t *testing.T, p map[string]any) {
			if _, hasOp := p["op"]; hasOp {
				t.Fatalf("outer op leaked into tasks.list: %v", p)
			}
			if p["daily"] != true || p["status"] != "todo" || p["query"] != "ship" {
				t.Fatalf("unexpected tasks.list params: %v", p)
			}
		}},
		{"doc_tasks", `{"op":"update","path":"Sprint.md","line":7,"action":"done"}`, "tasks.update", func(t *testing.T, p map[string]any) {
			if p["op"] != "done" || p["path"] != "Sprint.md" || p["line"] != float64(7) {
				t.Fatalf("expected inner op='done' for tasks.update, got %v", p)
			}
			if _, hasAction := p["action"]; hasAction {
				t.Fatalf("action key should be stripped after rewriting to op: %v", p)
			}
		}},
		{"doc_tasks", `{"op":"update","daily":true,"line":3,"taskOp":"set","status":"-"}`, "tasks.update", func(t *testing.T, p map[string]any) {
			if p["op"] != "set" || p["status"] != "-" || p["daily"] != true {
				t.Fatalf("expected taskOp fallback to rewrite into op='set', got %v", p)
			}
			if _, has := p["taskOp"]; has {
				t.Fatalf("taskOp should be stripped: %v", p)
			}
		}},
		{"doc_tasks", `{"op":"update","path":"Sprint.md","line":9}`, "tasks.update", func(t *testing.T, p map[string]any) {
			if _, hasOp := p["op"]; hasOp {
				t.Fatalf("expected omitted inner op when neither action nor taskOp given, got %v", p)
			}
		}},

		// doc_graph (7 ops)
		{"doc_graph", `{"op":"tags","space":"Work","tag":"cli","sort":"name"}`, "tags.list", func(t *testing.T, p map[string]any) {
			if p["tag"] != "cli" || p["sort"] != "name" {
				t.Fatalf("unexpected tags.list params: %v", p)
			}
		}},
		{"doc_graph", `{"op":"links","path":"Index.md"}`, "links.outgoing", nil},
		{"doc_graph", `{"op":"backlinks","path":"Index.md"}`, "links.backlinks", nil},
		{"doc_graph", `{"op":"unresolved","space":"Work"}`, "links.unresolved", nil},
		{"doc_graph", `{"op":"orphans","space":"Work"}`, "links.orphans", nil},
		{"doc_graph", `{"op":"deadends","space":"Work"}`, "links.deadends", nil},
		{"doc_graph", `{"op":"outline","path":"Index.md"}`, "doc.outline", nil},

		// doc_properties (5 ops)
		{"doc_properties", `{"op":"list","path":"Spec.md"}`, "prop.list", nil},
		{"doc_properties", `{"op":"read","path":"Spec.md","name":"status"}`, "prop.read", nil},
		{"doc_properties", `{"op":"set","path":"Spec.md","name":"tags","value":["a","b"],"type":"list"}`, "prop.set", func(t *testing.T, p map[string]any) {
			if p["name"] != "tags" || p["type"] != "list" {
				t.Fatalf("unexpected prop.set params: %v", p)
			}
		}},
		{"doc_properties", `{"op":"remove","path":"Spec.md","name":"draft"}`, "prop.remove", nil},
		{"doc_properties", `{"op":"aliases","space":"Work"}`, "aliases.list", nil},

		// doc_history_export (7 ops)
		{"doc_history_export", `{"op":"history_list","path":"Spec.md"}`, "history.list", nil},
		{"doc_history_export", `{"op":"history_read","path":"Spec.md","version":"1"}`, "history.read", nil},
		{"doc_history_export", `{"op":"history_diff","path":"Spec.md","from":"2","to":"current"}`, "history.diff", func(t *testing.T, p map[string]any) {
			if p["from"] != "2" || p["to"] != "current" {
				t.Fatalf("unexpected history.diff params: %v", p)
			}
		}},
		{"doc_history_export", `{"op":"history_restore","path":"Spec.md","version":"2"}`, "history.restore", nil},
		{"doc_history_export", `{"op":"template_list","space":"Work"}`, "template.list", nil},
		{"doc_history_export", `{"op":"template_read","name":"Meeting","resolve":true,"title":"Sync"}`, "template.read", func(t *testing.T, p map[string]any) {
			if p["name"] != "Meeting" || p["resolve"] != true || p["title"] != "Sync" {
				t.Fatalf("unexpected template.read params: %v", p)
			}
		}},
		{"doc_history_export", `{"op":"export","path":"Spec.md","format":"pdf","out":"/tmp/spec.pdf"}`, "export.doc", func(t *testing.T, p map[string]any) {
			if p["format"] != "pdf" || p["out"] != "/tmp/spec.pdf" {
				t.Fatalf("unexpected export.doc params: %v", p)
			}
		}},
	}

	for i, tc := range cases {
		last = callRecord{}
		req := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`+"\n", i+1, tc.tool, tc.argsJSON)
		var out bytes.Buffer
		if err := Serve(context.Background(), strings.NewReader(req), &out, "0.6.0", caller); err != nil {
			t.Fatalf("case %d (%s): Serve error: %v", i, tc.tool, err)
		}
		var rep struct {
			Result map[string]any `json:"result"`
			Error  *rpcError      `json:"error"`
		}
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("case %d (%s): unmarshal reply: %v\n%s", i, tc.tool, err, out.String())
		}
		if rep.Error != nil {
			t.Fatalf("case %d (%s): unexpected rpc error: %+v", i, tc.tool, rep.Error)
		}
		if isErr, _ := rep.Result["isError"].(bool); isErr {
			t.Fatalf("case %d (%s): unexpected tool error: %v", i, tc.tool, rep.Result)
		}
		if last.action != tc.wantAction {
			t.Fatalf("case %d (%s): dispatched action = %q, want %q", i, tc.tool, last.action, tc.wantAction)
		}
		if tc.check != nil {
			tc.check(t, last.params)
		}
	}

	// Missing / invalid op returns isError=true without calling backend.
	called := false
	errCaller := func(_ context.Context, _ string, _ json.RawMessage) (any, bool, error) {
		called = true
		return nil, false, nil
	}
	badReqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":100,"method":"tools/call","params":{"name":"doc_daily","arguments":{"op":"bogus"}}}`,
		`{"jsonrpc":"2.0","id":101,"method":"tools/call","params":{"name":"doc_graph","arguments":{}}}`,
	}, "\n") + "\n"
	var badOut bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(badReqs), &badOut, "0.6.0", errCaller); err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("backend caller must not be invoked on invalid/missing op")
	}
	for _, line := range strings.Split(strings.TrimSpace(badOut.String()), "\n") {
		if !strings.Contains(line, `"isError":true`) {
			t.Fatalf("expected isError:true for invalid op, got: %s", line)
		}
	}
}

// symlinkOrSkip creates link pointing at target. It skips the test when Windows
// denies this user the privilege to create symlinks; any other error fails it.
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	const errorPrivilegeNotHeld = syscall.Errno(1314)
	err := os.Symlink(target, link)
	if runtime.GOOS == "windows" && errors.Is(err, errorPrivilegeNotHeld) {
		t.Skipf("symlinks need a privilege this user does not hold: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
}
