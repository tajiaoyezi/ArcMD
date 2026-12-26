package app

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo/ui"
)

// embeddedBoard is the board at rel, shown in the document Note.md, which is
// open.
type embeddedBoard struct {
	t         *testing.T
	a         *App
	tt        *ui.Tester
	w         *fakeWatches
	sp        *space.Space
	rel, full string
	at        ui.Point
}

const boardFile = "Board.excalidraw.svg"

// embedBoard shows a document with a board at url. Its file at rel has content,
// or there is none if that is empty.
func embedBoard(t *testing.T, url, rel, content string) *embeddedBoard {
	t.Helper()
	a, tt, w := watchApp(t)
	b := &embeddedBoard{t: t, a: a, tt: tt, w: w, sp: a.state.ActiveSpace(), rel: rel}
	b.full = filepath.Join(b.sp.Root, filepath.FromSlash(rel))
	if content != "" {
		b.write(content)
	}
	if err := os.WriteFile(filepath.Join(b.sp.Root, "Note.md"), []byte("# Note\n\nText.\n\n![手绘白板]("+url+")\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("Note.md")
	settle(tt)
	return b
}

func (b *embeddedBoard) write(content string) {
	b.t.Helper()
	if err := os.WriteFile(b.full, []byte(content), 0o600); err != nil {
		b.t.Fatal(err)
	}
}

// boardWith is the file of a board with a note for each of the texts.
func boardWith(t *testing.T, texts ...string) string {
	t.Helper()
	scene := whiteboard.NewScene()
	for i, text := range texts {
		note := whiteboard.NewElement(whiteboard.KindNote, 100, float32(100+200*i), 220, 130)
		note.Text = text
		scene.Elements = append(scene.Elements, note)
	}
	out, err := encodeWhiteboardFile(boardFile, scene)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// open double clicks the board and reports whether it can be drawn on.
func (b *embeddedBoard) open() bool {
	b.t.Helper()
	at, ok := b.tt.Find("手绘白板: " + filepath.Base(b.full))
	if !ok {
		b.t.Fatalf("the page shows no board: %q", b.tt.Texts())
	}
	b.at = ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2}
	b.tt.ClickCount(b.at, 1)
	b.tt.ClickCount(b.at, 2)
	settle(b.tt)
	return b.tt.HasText("完成")
}

// draw draws a rectangle on the open board. During runs while the pointer is
// still down.
func (b *embeddedBoard) draw(dy float32, during func()) {
	b.tt.Key(0, ui.KeyR)
	b.tt.Frame()
	b.tt.Press(ui.Point{X: b.at.X + 120, Y: b.at.Y + dy}, 0)
	b.tt.MoveTo(ui.Point{X: b.at.X + 240, Y: b.at.Y + dy + 40})
	if during != nil {
		during()
	}
	b.tt.Release(ui.Point{X: b.at.X + 240, Y: b.at.Y + dy + 40})
	settle(b.tt)
}

// has describes what the board in the file has: the texts of its notes, and
// the kinds of the rest.
func (b *embeddedBoard) has() (has []string) {
	b.t.Helper()
	data, err := os.ReadFile(b.full)
	if err != nil {
		return []string{"no file"}
	}
	scene, err := whiteboard.Decode(string(data))
	if err != nil {
		return []string{"unreadable"}
	}
	for _, el := range scene.Elements {
		if el.Kind == whiteboard.KindNote {
			has = append(has, el.Text)
		} else {
			has = append(has, string(el.Kind))
		}
	}
	return has
}

func (b *embeddedBoard) want(want ...string) {
	b.t.Helper()
	if has := b.has(); !slices.Equal(has, want) {
		b.t.Errorf("the board has %q, want %q", has, want)
	}
}

// changed has another program write the board.
func (b *embeddedBoard) changed(content string) {
	b.t.Helper()
	b.write(content)
	b.w.fire(b.t, b.a, b.tt, written(b.rel))
	b.tt.Frame()
}

// Another program writes the file of a board that the user draws on inside a
// document. The canvas takes the change in, and drawing on keeps it.
func TestEmbeddedBoardTakesInAChangeOfItsFile(t *testing.T) {
	before := boardWith(t, "one")
	b := embedBoard(t, boardFile, boardFile, before)
	if !b.open() {
		t.Fatal("the board does not open")
	}
	b.draw(-20, nil)
	b.want("one", "rectangle")
	b.changed(boardWith(t, "one", "theirs"))
	b.draw(40, nil)
	b.want("one", "theirs", "rectangle")
	if versionsWith(t, b.a, b.sp, boardFile, before) == 0 {
		t.Error("no version has the board as it was before the user drew")
	}
}

// The file changes while the user is in the middle of a stroke, which cannot
// be put into the other's board. The file gets the user's, a version the
// other's, and the user is told.
func TestEmbeddedBoardKeepsWhatItReplaces(t *testing.T) {
	theirs := boardWith(t, "one", "theirs")
	for _, pane := range []bool{false, true} {
		name := "only in the document"
		if pane {
			name = "in a pane as well"
		}
		t.Run(name, func(t *testing.T) {
			b := embedBoard(t, boardFile, boardFile, boardWith(t, "one"))
			if pane {
				b.sp.Pins = append(b.sp.Pins, boardFile)
				b.a.open(boardFile)
				settle(b.tt)
				b.a.open("Note.md")
				settle(b.tt)
				if b.a.residentDocument(b.sp.ID, boardFile) == nil {
					t.Fatal("the board is not open")
				}
			}
			if !b.open() {
				t.Fatal("the board does not open")
			}
			b.draw(-20, func() { b.changed(theirs) })
			b.want("one", "rectangle")
			if versionsWith(t, b.a, b.sp, boardFile, theirs) == 0 {
				t.Error("no version has what the other program wrote")
			}
			if !b.tt.HasText("保留了你的修改") {
				t.Errorf("the user is not told: %q", b.tt.Texts())
			}
			b.draw(40, nil)
			b.want("one", "rectangle", "rectangle")
		})
	}
}

// Drawing on in a document is one version, besides what the board was before.
// The next time the document is open, that one stays as well.
func TestEmbeddedBoardVersions(t *testing.T) {
	b := embedBoard(t, boardFile, boardFile, boardWith(t, "one"))
	for _, want := range []int{2, 3} {
		b.a.open("Welcome.md")
		settle(b.tt)
		b.a.open("Note.md")
		settle(b.tt)
		if !b.open() {
			t.Fatal("the board does not open")
		}
		for _, dy := range []float32{-20, 40} {
			b.draw(dy, nil)
		}
		versions, err := history.List(b.a.historyRoot(b.sp), boardFile)
		if err != nil || len(versions) != want {
			t.Errorf("%d versions, want %d, %v", len(versions), want, err)
		}
	}
}

// newerBoard is a board as a later version of the format may write it.
func newerBoard(t *testing.T, board string) string {
	t.Helper()
	const start, end = "<!-- payload-start -->", "<!-- payload-end -->"
	head, rest, _ := strings.Cut(board, start)
	payload, tail, _ := strings.Cut(rest, end)
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(payload))
	if err != nil {
		t.Fatal(err)
	}
	newer := strings.Replace(string(raw), `"version": 2`, `"version": 3`, 1)
	if newer == string(raw) {
		t.Fatalf("no version in %.200s", raw)
	}
	return head + start + base64.StdEncoding.EncodeToString([]byte(newer)) + end + tail
}

// A board that cannot be read keeps the card that says so, and opens once its
// file can be read.
func TestEmbeddedBoardThatCannotBeRead(t *testing.T) {
	board := boardWith(t, "one", "two")
	newer := newerBoard(t, board)
	b := embedBoard(t, boardFile, boardFile, newer)
	if b.open() {
		t.Error("a board that cannot be read opens")
	}
	b.draw(40, nil)
	if data, err := os.ReadFile(b.full); err != nil || string(data) != newer {
		t.Fatalf("the board is replaced: it has %q", b.has())
	}
	b.changed(board)
	if !b.open() {
		t.Fatal("the board does not open now that it can be read")
	}
	b.draw(40, nil)
	b.want("one", "two", "rectangle")
}

// Drawing on a board without a file creates it, where the document looks for
// it. If that fails the user is told, and it is tried again with the next
// stroke.
func TestEmbeddedBoardWithoutAFile(t *testing.T) {
	t.Run("created", func(t *testing.T) {
		b := embedBoard(t, "assets/"+boardFile, "assets/"+boardFile, "")
		if !b.open() {
			t.Fatal("the board does not open")
		}
		if err := b.tt.Click("完成"); err != nil {
			t.Fatal(err)
		}
		settle(b.tt)
		b.want("no file")
		b.open()
		b.draw(40, nil)
		b.want("rectangle")
	})
	t.Run("not created", func(t *testing.T) {
		b := embedBoard(t, "assets/"+boardFile, "assets/"+boardFile, "")
		b.open()
		folder := filepath.Dir(b.full)
		if err := os.WriteFile(folder, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		b.draw(60, nil)
		if !b.tt.HasText("保存白板失败") {
			t.Errorf("the user is not told: %q", b.tt.Texts())
		}
		if err := os.Remove(folder); err != nil {
			t.Fatal(err)
		}
		b.draw(140, nil)
		b.want("rectangle", "rectangle")
	})
	t.Run("written by another program", func(t *testing.T) {
		b := embedBoard(t, boardFile, boardFile, "")
		b.changed(boardWith(t, "one"))
		if b.tt.HasText("没有文件") {
			t.Error("the card still says that there is no file")
		}
		b.open()
		b.draw(40, nil)
		b.want("one", "rectangle")
	})
	t.Run("outside the space", func(t *testing.T) {
		b := embedBoard(t, "../"+boardFile, "../"+boardFile, "")
		if b.open() {
			t.Error("a board that has no place opens")
		}
	})
}

// A locked board does not open for drawing inside a document that is not
// locked: what the user would draw could not be saved.
func TestEmbeddedBoardThatIsLocked(t *testing.T) {
	b := embedBoard(t, boardFile, boardFile, boardWith(t, "one"))
	b.sp.SetReadOnly(boardFile, true)
	if b.open() {
		t.Error("a locked board opens")
	}
	if !b.tt.HasText("已锁定，解锁后才能修改。") {
		t.Errorf("the user is not told: %q", b.tt.Texts())
	}
	b.sp.SetReadOnly(boardFile, false)
	if !b.open() {
		t.Fatal("the board does not open now that it is unlocked")
	}
	b.draw(40, nil)
	b.want("one", "rectangle")
}
