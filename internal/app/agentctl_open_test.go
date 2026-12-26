package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo/ui"
)

// askWindow runs an action the way arcmd ctl and MCP clients do while the
// window is open.
func askWindow(t *testing.T, a *App, action string, params map[string]any) (any, error) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	a.controlExec = func(fn func() (any, error)) (any, error) { return fn() }
	defer func() { a.controlExec = nil }()
	return a.dispatchControl(context.Background(), ControlRequest{Action: action, Params: raw})
}

// versionsWith counts the versions of rel that have want in them.
func versionsWith(t *testing.T, a *App, sp *space.Space, rel, want string) (n int) {
	t.Helper()
	versions, err := history.List(a.historyRoot(sp), rel)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range versions {
		if text, _ := history.Read(a.historyRoot(sp), rel, v); strings.Contains(text, want) {
			n++
		}
	}
	return n
}

// What the user writes as Markdown source is what an agent reads and adds to,
// saved or not.
func TestAgentAddsToADocumentShownAsSource(t *testing.T) {
	for _, saved := range []bool{true, false} {
		a, tt := newTestApp(t)
		sp := a.state.ActiveSpace()
		writeSpaceFiles(t, sp, map[string]string{"Note.md": "# Note\n\nOne\n"})
		a.refreshTree()
		a.open("Note.md")
		tt.Key(ui.Cmd|ui.Shift, ui.KeyM)
		tt.Frame()
		if err := tt.Click("Markdown 源码编辑器"); err != nil {
			t.Fatal(err)
		}
		tt.Key(ui.Cmd, ui.KeyDown)
		tt.Type("\nTyped as source.\n")
		tt.Frame()
		if saved {
			saveSettle(tt)
		}
		if a.doc.dirty() == saved {
			t.Fatalf("saved %v: dirty %v", saved, a.doc.dirty())
		}

		got, err := askWindow(t, a, "doc.read", map[string]any{"path": "Note.md"})
		if err != nil {
			t.Fatal(err)
		}
		if text := got.(map[string]any)["content"].(string); !strings.Contains(text, "Typed as source.") {
			t.Errorf("saved %v: the agent reads %q", saved, text)
		}
		if _, err := askWindow(t, a, "doc.edit", map[string]any{"path": "Note.md", "mode": "append", "content": "From the agent."}); err != nil {
			t.Fatal(err)
		}
		settle(tt)
		want := "# Note\n\nOne\n\nTyped as source.\n\nFrom the agent.\n"
		if text, _ := vault.Read(sp.Root, "Note.md"); text != want {
			t.Errorf("saved %v: the file has %q", saved, text)
		}
		if a.doc.preview != want {
			t.Errorf("saved %v: the source shows %q", saved, a.doc.preview)
		}
		if a.doc.dirty() {
			t.Errorf("saved %v: not saved", saved)
		}
	}
}

// An agent writes to a document that is open, and another program wrote to its
// file a moment ago, which the watch has not told of. The agent works on what
// the file has now. Where the user has edits as well, they choose first, and
// the agent is told so.
func TestAgentKeepsWhatAnotherProgramWrote(t *testing.T) {
	const (
		note  = "Note.md"
		board = "Board.excalidraw.svg"
		db    = "Tasks.db.md"
		other = "otherprogram"
	)
	scene := func(texts ...string) *whiteboard.Scene {
		s := whiteboard.NewScene()
		for i, text := range texts {
			el := whiteboard.NewElement(whiteboard.KindNote, 100, float32(100+200*i), 220, 130)
			el.Text = text
			s.Elements = append(s.Elements, el)
		}
		return s
	}
	property := func(name string) database.Property {
		return database.Property{ID: "p_" + name, Key: name, Name: name, Type: database.PropText}
	}
	text := func(t *testing.T, rel string, more ...string) string {
		t.Helper()
		switch rel {
		case board:
			s, err := encodeWhiteboardFile(rel, scene(append([]string{"one"}, more...)...))
			if err != nil {
				t.Fatal(err)
			}
			return s
		case db:
			d := database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder})
			for _, name := range more {
				d.Properties = append(d.Properties, property(name))
			}
			return encodedDatabase(t, "", d)
		}
		return "# Note\n\nOne\n" + strings.Join(append([]string{""}, more...), "\n")
	}
	added := map[string]any{"id": "agent", "type": "rectangle", "x": 500, "y": 100, "text": "fromagent"}
	for _, c := range []struct {
		name, rel, action string
		params            map[string]any
	}{
		{"edit", note, "doc.edit", map[string]any{"mode": "append", "content": "fromagent"}},
		{"add to a board", board, "whiteboard.write", map[string]any{"append": true, "elements": []any{added}}},
		{"replace a board", board, "whiteboard.write", map[string]any{"elements": []any{added}}},
		{"add a column", db, "database.schema", map[string]any{"op": "add_property", "property": map[string]any{"name": "fromagent", "type": "text"}}},
		{"add a record", db, "database.records", map[string]any{"op": "add", "title": "fromagent"}},
		{"replace a database", db, "database.schema", map[string]any{"op": "create", "title": "fromagent", "overwrite": true}},
		{"restore a note", note, "history.restore", nil},
		{"restore a board", board, "history.restore", nil},
		{"restore a database", db, "history.restore", nil},
	} {
		for _, edited := range []bool{false, true} {
			name := c.name
			if edited {
				name += ", with edits"
			}
			t.Run(name, func(t *testing.T) {
				a, tt := newTestApp(t)
				sp := a.state.ActiveSpace()
				writeSpaceFiles(t, sp, map[string]string{c.rel: text(t, c.rel)})
				a.refreshTree()
				a.open(c.rel)
				settle(tt)
				params := map[string]any{"path": c.rel}
				for k, v := range c.params {
					params[k] = v
				}
				if c.action == "history.restore" {
					if err := history.Record(a.historyRoot(sp), c.rel, text(t, c.rel, "earlier"), time.Now().Add(-time.Hour), true); err != nil {
						t.Fatal(err)
					}
					params["version"] = "1"
				}
				if edited {
					switch d := a.doc; {
					case d.isWhiteboard():
						d.board.ReplaceScene(scene("one", "mine"), true)
					case d.isDatabase():
						if err := d.dbView.Store.AddProperty(property("mine")); err != nil {
							t.Fatal(err)
						}
					default:
						caretAtEnd(a, tt)
						tt.Type(" mine")
					}
				}
				if a.doc.hasUnsavedChanges() != edited {
					t.Fatalf("unsaved: %v", !edited)
				}
				theirs := text(t, c.rel, other)
				writeSpaceFiles(t, sp, map[string]string{c.rel: theirs})

				_, err := askWindow(t, a, c.action, params)
				now, _ := vault.Read(sp.Root, c.rel)
				if edited {
					if err == nil || !strings.Contains(err.Error(), "解决文件冲突") {
						t.Errorf("the agent is told %v", err)
					}
					if now != theirs {
						t.Errorf("the file is overwritten with %q", now)
					}
					if d := a.doc; !d.conflict || !d.hasUnsavedChanges() || !strings.Contains(d.text(), "mine") || strings.Contains(d.text(), "fromagent") {
						t.Errorf("conflict %v, the document has %q", d.conflict, d.text())
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				want := "fromagent"
				if c.action == "history.restore" {
					want = "earlier"
				}
				if !strings.Contains(now, want) && c.name != "add a record" {
					t.Errorf("the file has %q", now)
				}
				replaced := strings.HasPrefix(c.name, "re")
				if kept := strings.Contains(now, other); kept == replaced {
					t.Errorf("what the other program wrote is in the file: %v, %q", kept, now)
				}
				if versionsWith(t, a, sp, c.rel, other) == 0 {
					t.Error("no version has what the other program wrote")
				}
				if d := a.doc; d.conflict || d.hasUnsavedChanges() || d.diskText != now {
					t.Errorf("conflict %v, unsaved %v, the document knows its file as %q", d.conflict, d.hasUnsavedChanges(), d.diskText)
				}
			})
		}
	}
}

// An agent replaces what the user wrote a moment ago, which is saved, while the
// document is open and after it was closed. The user's stays a version, no
// matter how often the agent writes.
func TestAgentKeepsWhatTheUserJustWrote(t *testing.T) {
	const board, db = "Board.excalidraw.svg", "Tasks.db.md"
	element := map[string]any{"id": "agent", "type": "rectangle", "x": 500, "y": 100, "text": "fromagent"}
	for _, c := range []struct {
		rel, action string
		params      map[string]any
	}{
		{"Note.md", "doc.create", map[string]any{"overwrite": true, "content": "fromagent"}},
		{"Note.arcmd", "doc.create", map[string]any{"overwrite": true, "content": "fromagent"}},
		{board, "whiteboard.write", map[string]any{"elements": []any{element}}},
		{db, "database.schema", map[string]any{"op": "create", "title": "fromagent", "overwrite": true}},
	} {
		for _, open := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, open %v", c.rel, open), func(t *testing.T) {
				a, tt := newTestApp(t)
				sp := a.state.ActiveSpace()
				switch c.rel {
				case board:
					text, err := encodeWhiteboardFile(board, whiteboard.NewScene())
					if err != nil {
						t.Fatal(err)
					}
					writeSpaceFiles(t, sp, map[string]string{board: text})
				case db:
					writeSpaceFiles(t, sp, map[string]string{db: encodedDatabase(t, "", database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder}))})
				default:
					if err := writeNative(sp.Root, c.rel, "# Note\n\nOne\n"); err != nil {
						t.Fatal(err)
					}
				}
				a.refreshTree()
				a.open(c.rel)
				settle(tt)
				switch d := a.doc; {
				case d.isWhiteboard():
					scene := whiteboard.NewScene()
					note := whiteboard.NewElement(whiteboard.KindNote, 100, 100, 220, 130)
					note.Text = "mine"
					scene.Elements = append(scene.Elements, note)
					d.board.ReplaceScene(scene, true)
				case d.isDatabase():
					if err := d.dbView.Store.AddProperty(database.Property{ID: "p_mine", Key: "mine", Name: "mine", Type: database.PropText}); err != nil {
						t.Fatal(err)
					}
				default:
					caretAtEnd(a, tt)
					tt.Type(" mine")
				}
				tt.Key(ui.Cmd, ui.KeyS)
				settle(tt)
				if now, _ := vault.Read(sp.Root, c.rel); !strings.Contains(now, "mine") {
					t.Fatalf("not saved: %q", now)
				}
				if !open {
					a.open("Welcome.md")
					settle(tt)
				}
				params := map[string]any{"path": c.rel}
				for k, v := range c.params {
					params[k] = v
				}
				for range 2 {
					if _, err := askWindow(t, a, c.action, params); err != nil {
						t.Fatal(err)
					}
					settle(tt)
				}
				if now, _ := vault.Read(sp.Root, c.rel); strings.Contains(now, "mine") || !strings.Contains(now, "fromagent") {
					t.Fatalf("the file has %q", now)
				}
				if n := versionsWith(t, a, sp, c.rel, "mine"); n != 1 {
					t.Errorf("%d versions have what the user wrote", n)
				}
			})
		}
	}
}

// A version can be asked for by the name it was listed with, also when it came
// to stay since.
func TestAgentRestoresTheVersionItListed(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	a.open("Welcome.md")
	caretAtEnd(a, tt)
	tt.Type(" mine")
	saveSettle(tt)
	listed, err := history.List(a.historyRoot(sp), "Welcome.md")
	if err != nil || len(listed) == 0 {
		t.Fatal(listed, err)
	}
	for _, text := range []string{"one", "two"} {
		if _, err := askWindow(t, a, "doc.create", map[string]any{"path": "Welcome.md", "overwrite": true, "content": text}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := askWindow(t, a, "history.restore", map[string]any{"path": "Welcome.md", "version": listed[0].File}); err != nil {
		t.Fatal(err)
	}
	if now, _ := vault.Read(sp.Root, "Welcome.md"); !strings.Contains(now, "mine") {
		t.Errorf("the file has %q", now)
	}
}

// The same with the page of a record that an agent changes in its database.
func TestAgentChangesARecordWhosePageChangedElsewhere(t *testing.T) {
	for _, edited := range []bool{false, true} {
		a, tt := newTestApp(t)
		sp := a.state.ActiveSpace()
		db := database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder})
		db.Properties = append(db.Properties, database.Property{ID: "p_score", Key: "score", Name: "Score", Type: database.PropNumber})
		writeSpaceFiles(t, sp, map[string]string{
			"Tasks.db.md": encodedDatabase(t, "", db),
			"Tasks/a.md":  "---\nscore: 1\n---\n\n# a\n\nText\n",
		})
		a.refreshTree()
		a.open("Tasks/a.md")
		settle(tt)
		if edited {
			caretAtEnd(a, tt)
			tt.Type(" mine")
		}
		theirs := "---\nscore: 1\n---\n\n# a\n\nText\n\nWritten elsewhere.\n"
		writeSpaceFiles(t, sp, map[string]string{"Tasks/a.md": theirs})
		_, err := askWindow(t, a, "database.records", map[string]any{"path": "Tasks.db.md", "op": "update", "record": "a", "fields": map[string]any{"Score": 5}})
		if (err != nil) != edited {
			t.Errorf("edited %v: the agent is told %v", edited, err)
		}
		want := strings.Replace(theirs, "score: 1", "score: 5", 1)
		if edited {
			want = theirs
		}
		if now, _ := vault.Read(sp.Root, "Tasks/a.md"); now != want {
			t.Errorf("edited %v: the page has %q", edited, now)
		}
		if a.doc.conflict != edited || edited && strings.Contains(a.doc.text(), "score: 5") {
			t.Errorf("edited %v: conflict %v, the document has %q", edited, a.doc.conflict, a.doc.text())
		}
	}
}

// Adding to a board that cannot be read does not make a new one of it.
func TestAgentAddsToABoardItCannotRead(t *testing.T) {
	a, _ := newTestApp(t)
	sp := a.state.ActiveSpace()
	const broken = `{"type": "excalidraw", "version": 99, "elements": []}`
	writeSpaceFiles(t, sp, map[string]string{"Board.excalidraw.svg": broken})
	params := map[string]any{"path": "Board.excalidraw.svg", "append": true, "elements": []any{map[string]any{"type": "rectangle", "x": 1, "y": 1}}}
	if _, err := askWindow(t, a, "whiteboard.write", params); err == nil {
		t.Error("the agent is told that it was added")
	}
	if now, _ := vault.Read(sp.Root, "Board.excalidraw.svg"); now != broken {
		t.Errorf("the board is overwritten with %q", now)
	}
	params["path"] = "New.excalidraw.svg"
	if _, err := askWindow(t, a, "whiteboard.write", params); err != nil {
		t.Errorf("a board that is not there yet: %v", err)
	}
}
