package editor

import mygostyle "github.com/egoist/mygo/style"

import (
	"bytes"
	"errors"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/canvasinput"
	"github.com/Ciao1019/ArcMD/internal/pdf"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo/ui"
)

func TestBoardViewDrawUndoRedoAndReveal(t *testing.T) {
	scene := whiteboard.NewScene()
	board := NewBoard(scene)
	var changed int
	tt := ui.NewTester(func() {
		c := ui.Current()
		BoardView(board, BoardOptions{
			Theme:    c.Theme(),
			OnChange: func() { changed++ },
		})
	}, 960, 640)
	board.Focus()
	tt.Frame()

	// Switch to Rectangle tool using shortcut 'R' and draw a rectangle.
	tt.Key(0, ui.KeyR)
	tt.Frame()
	if board.Tool != ToolRect {
		t.Fatalf("expected ToolRect after pressing R, got %v", board.Tool)
	}

	tt.Press(ui.Point{X: 260, Y: 180}, 0)
	tt.MoveTo(ui.Point{X: 460, Y: 300})
	tt.Release(ui.Point{X: 460, Y: 300})
	tt.Frame()

	if len(board.Scene.Elements) != 1 || board.Scene.Elements[0].Kind != whiteboard.KindRectangle {
		t.Fatalf("expected 1 drawn rectangle, got %+v", board.Scene.Elements)
	}
	if changed == 0 {
		t.Fatalf("expected OnChange callback after drawing")
	}

	// Tool returns to Select automatically unless locked; switch to Arrow ('A') and draw another shape.
	if board.Tool != ToolSelect {
		t.Fatalf("expected ToolSelect after shape creation, got %v", board.Tool)
	}
	tt.Key(0, ui.KeyA)
	tt.Frame()
	if board.Tool != ToolArrow {
		t.Fatalf("expected ToolArrow after pressing A, got %v", board.Tool)
	}
	tt.Press(ui.Point{X: 460, Y: 240}, 0)
	tt.MoveTo(ui.Point{X: 640, Y: 240})
	tt.Release(ui.Point{X: 640, Y: 240})
	tt.Frame()

	if len(board.Scene.Elements) != 2 || board.Scene.Elements[1].Kind != whiteboard.KindArrow {
		t.Fatalf("expected arrow as 2nd element, got %+v", board.Scene.Elements)
	}

	// Undo removes the arrow, Redo restores it.
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if len(board.Scene.Elements) != 1 {
		t.Fatalf("expected Undo to leave 1 element, got %d", len(board.Scene.Elements))
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	tt.Frame()
	if len(board.Scene.Elements) != 2 {
		t.Fatalf("expected Redo to restore 2 elements, got %d", len(board.Scene.Elements))
	}

	// RevealElement selects the target element and centers the viewport on it.
	rectID := board.Scene.Elements[0].ID
	board.RevealElement(rectID)
	tt.Frame()
	if !board.Selected[rectID] {
		t.Fatalf("expected RevealElement(%q) to select element", rectID)
	}
}

func TestMarkdownInlineWhiteboardRoundTripEditAndExport(t *testing.T) {
	s := whiteboard.NewScene()
	box := whiteboard.NewElement(whiteboard.KindRectangle, 40, 40, 180, 90)
	box.Text = "服务网关\n[[API 设计]]"
	box.StrokeColor = "blue"
	box.FillColor = "blue"
	box.FillStyle = whiteboard.FillHachure
	s.Elements = append(s.Elements, box)

	rawJSON, err := s.Encode()
	if err != nil {
		t.Fatalf("Encode scene: %v", err)
	}
	md := "# 技术方案\n\n```excalidraw\n" + rawJSON + "\n```\n\n结束说明。"

	e, tt := newTester(md)
	if len(e.Doc.Blocks) != 3 || !isWhiteboardBlock(e.Doc.Blocks[1]) {
		t.Fatalf("expected excalidraw code block at index 1, got %+v", e.Doc.Blocks)
	}
	if exported := ExportMarkdown(e.Doc); !strings.Contains(exported, "```excalidraw") || !strings.Contains(exported, "服务网关") {
		t.Fatalf("Markdown round-trip dropped excalidraw block: %q", exported)
	}

	// Hover the resting whiteboard preview and click its "编辑画布" pill to expand inline BoardView.
	r := e.rows[1]
	bounds, _ := tt.Find("文档")
	tt.MoveTo(ui.Point{X: bounds.X + r.rect.X + r.rect.W/2, Y: bounds.Y + r.rect.Y + r.rect.H/2})
	tt.Frame()
	editBtn := boardEditButtonRect(decoration{rect: r.boardRect})
	tt.ClickAt(ui.Point{X: bounds.X + editBtn.X + editBtn.W/2, Y: bounds.Y + editBtn.Y + editBtn.H/2})
	tt.Advance(20 * time.Millisecond)
	tt.Frame()
	if e.boardEditing != e.Doc.Blocks[1].ID {
		t.Fatalf("expected click on edit pill to open inline BoardView, boardEditing=%q", e.boardEditing)
	}

	// HTML export renders inline SVG instead of raw JSON code.
	htmlOut := ExportHTML(e.Doc)
	if !strings.Contains(htmlOut, "<svg") || !strings.Contains(htmlOut, "服务网关") {
		t.Fatalf("ExportHTML did not embed rendered whiteboard SVG: %s", htmlOut)
	}

	// Vector PDF export draws directly without error.
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, "wb")
	w.ReservePages(1)
	vp := w.NewVectorPage(pdf.A4Width, pdf.A4Height)
	ExportWhiteboardPDF(vp, s, Page{}, nil, 36, 36, pdf.A4Width-72, pdf.A4Height-72, 1)
	if err := w.FinishVectorPage(vp); err != nil {
		t.Fatalf("FinishVectorPage: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("pdf Close: %v", err)
	}
	if !bytes.HasPrefix(buf.Bytes(), []byte("%PDF-")) || buf.Len() < 400 {
		t.Fatalf("unexpected vector PDF output length %d", buf.Len())
	}
}

func TestAmphibiousSVGMarkdownEmbedInlineEdit(t *testing.T) {
	stored := map[string]*whiteboard.Scene{}
	revs := map[string]uint64{}
	var e *Editor
	opts := Options{
		Theme: nil,
		CreateWhiteboard: func(scene *whiteboard.Scene) (string, error) {
			url := "assets/test-board.excalidraw.svg"
			stored[url] = scene.Clone()
			revs[url] = 1
			return url, nil
		},
		LoadWhiteboard: func(url string) (*whiteboard.Scene, uint64, error) {
			return stored[url], revs[url], nil
		},
		SaveWhiteboard: func(url string, scene *whiteboard.Scene, _ uint64) uint64 {
			stored[url] = scene.Clone()
			revs[url]++
			return revs[url]
		},
	}
	e = New("# 文档标题\n\n")
	tt := ui.NewTester(func() {
		c := ui.Current()

		w := c.Size().Get().Width
		opts.Width = w
		opts.Theme = c.Theme()
		View(e, opts)
	}, 900, 650)
	focus(e, tt)
	e.SetSelection(e.Len(), e.Len())
	tt.Frame()

	e.InsertWhiteboard()
	tt.Frame()

	mdOut := ExportMarkdown(e.Doc)
	if !strings.Contains(mdOut, "![手绘白板](assets/test-board.excalidraw.svg)") || strings.Contains(mdOut, "```excalidraw") {
		t.Fatalf("expected standard Markdown image embed pointing to .excalidraw.svg, got:\n%s", mdOut)
	}
	if e.boardEditing == "" {
		t.Fatalf("expected newly inserted .excalidraw.svg embed to open inline BoardView")
	}

	// Simulate an edit inside the inline board and verify SaveWhiteboard received the update.
	board := e.boardForBlock(e.Doc.Blocks[1])
	extra := whiteboard.NewElement(whiteboard.KindRectangle, 20, 260, 110, 50)
	extra.Text = "Typora 可见"
	board.Scene.Elements = append(board.Scene.Elements, extra)
	e.commitBoardToBlock(e.Doc.Blocks[1].ID, board)
	tt.Frame()

	if len(stored["assets/test-board.excalidraw.svg"].Elements) != len(board.Scene.Elements) {
		t.Fatalf("SaveWhiteboard did not persist edited scene")
	}
}

func TestMathBlockPreservedAfterInsertWhiteboardAndSlashFocus(t *testing.T) {
	stored := map[string]*whiteboard.Scene{}
	opts := Options{
		CreateWhiteboard: func(scene *whiteboard.Scene) (string, error) {
			url := "assets/Ideas-Export-白板.excalidraw.svg"
			stored[url] = scene.Clone()
			return url, nil
		},
		LoadWhiteboard: func(url string) (*whiteboard.Scene, uint64, error) {
			return stored[url], 1, nil
		},
		SaveWhiteboard: func(url string, scene *whiteboard.Scene, _ uint64) uint64 {
			stored[url] = scene.Clone()
			return 2
		},
	}

	source := strings.Join([]string{
		"$$",
		`\int_0^\infty x^2 e^{-x} dx = a`,
		"$$",
		"",
		`<div class="arcmd-columns" style="display:flex;gap:24px">`,
		"",
		`<div class="arcmd-column" style="flex:1;min-width:0">`,
		"",
		"</div>",
		"",
		`<div class="arcmd-column" style="flex:1;min-width:0">`,
		"",
		"啊打算",
		"",
		"</div>",
		"",
		"</div>",
		"",
		"> [!WARNING]",
		"",
		"```go",
		"```",
		"",
	}, "\n")

	e := New(source)
	tt := ui.NewTester(func() {
		c := ui.Current()

		w := c.Size().Get().Width
		opts.Width = w
		opts.Theme = c.Theme()
		View(e, opts)
	}, 960, 720)
	focus(e, tt)
	e.SetSelection(e.Len(), e.Len())
	tt.Frame()

	// Insert via slash item path (which sets e.Focus() alongside InsertWhiteboard).
	e.insertItem(insertion{kind: "whiteboard"})
	tt.Frame()
	tt.Frame()

	if e.boardEditing == "" {
		t.Fatalf("expected inline whiteboard editing to be active after slash insertion")
	}
	var imgBlockID string
	for _, b := range e.Doc.Blocks {
		if b.Kind == "image" && strings.HasSuffix(b.URL, ".excalidraw.svg") {
			imgBlockID = b.ID
			break
		}
	}
	if imgBlockID == "" {
		t.Fatalf("expected inserted .excalidraw.svg image block, got %+v", e.Doc.Blocks)
	}

	// Pressing 'r' must select the Rectangle tool on BoardView instead of typing into the alt text.
	tt.Key(0, ui.KeyR)
	tt.Frame()
	board := e.boards[imgBlockID]
	if board == nil || board.Tool != ToolRect {
		t.Fatalf("expected keyboard focus on inline BoardView (ToolRect), got board=%v", board)
	}
	if got := e.blockByID(imgBlockID).Text(); got != "手绘白板" {
		t.Fatalf("expected image alt text untouched, got %q", got)
	}

	md := ExportMarkdown(e.Doc)
	if !strings.Contains(md, "$$\n\\int_0^\\infty x^2 e^{-x} dx = a\n$$") {
		t.Fatalf("ExportMarkdown dropped closing $$ after whiteboard insertion:\n%s", md)
	}
	round := ImportMarkdown(md)
	if len(round.Blocks) < 5 {
		t.Fatalf("expected at least 5 top-level blocks after round-trip, got %d: %+v\nmarkdown:\n%s", len(round.Blocks), round.Blocks, md)
	}
	if round.Blocks[0].Kind != "math" || round.Blocks[0].Text() != `\int_0^\infty x^2 e^{-x} dx = a` {
		t.Fatalf("unexpected first block after round-trip: %+v", round.Blocks[0])
	}
	if round.Blocks[1].Kind != "columns" || round.Blocks[2].Kind != "callout" || round.Blocks[3].Kind != "code" || round.Blocks[4].Kind != "image" {
		t.Fatalf("math block swallowed subsequent blocks on round-trip: kinds=[%s, %s, %s, %s]",
			round.Blocks[1].Kind, round.Blocks[2].Kind, round.Blocks[3].Kind, round.Blocks[4].Kind)
	}

	// Additional display-math edge variants must also survive untouched after appending a block.
	variants := []struct {
		name string
		src  string
		want string
	}{
		{name: "single-line-dollar", src: "$$ x^2 + 1 $$\n\n后继段落\n", want: "x^2 + 1"},
		{name: "bracket-multiline", src: "\\[\nx + y\n\\]\n\n后继段落\n", want: "x + y"},
		{name: "quoted-multiline", src: "> $$\n> x^2\n> $$\n\n后继段落\n", want: "x^2"},
	}
	for _, tc := range variants {
		t.Run(tc.name, func(t *testing.T) {
			ev := New(tc.src)
			ev.Engine.SetSelection(ev.Len(), ev.Len())
			ev.Engine.Insert(ev.Doc.Blocks[0].Clone()) // trigger partial export via structural change
			out := ExportMarkdown(ev.Doc)
			re := ImportMarkdown(out)
			if len(re.Blocks) < 3 {
				t.Fatalf("%s swallowed following blocks:\nout:\n%s\ngot %d blocks", tc.name, out, len(re.Blocks))
			}
			if re.Blocks[0].Kind != "math" || re.Blocks[0].Text() != tc.want {
				t.Fatalf("%s unexpected block[0]: kind=%q text=%q", tc.name, re.Blocks[0].Kind, re.Blocks[0].Text())
			}
			if re.Blocks[1].Kind != "paragraph" || re.Blocks[1].Text() != "后继段落" {
				t.Fatalf("%s swallowed paragraph block: %+v", tc.name, re.Blocks[1])
			}
		})
	}
}

func TestBoardModalAndLargeCanvasDrawingCoordinates(t *testing.T) {
	assertRectMatchesWindow := func(t *testing.T, label string, b *Board, el *whiteboard.Element, wantX0, wantY0, wantX1, wantY1 float32) {
		t.Helper()
		x0, y0 := b.sceneToScreen(b.lastRect, el.X, el.Y)
		x1, y1 := b.sceneToScreen(b.lastRect, el.X+el.W, el.Y+el.H)
		if math.Abs(float64(x0-wantX0)) >= 1 || math.Abs(float64(y0-wantY0)) >= 1 ||
			math.Abs(float64(x1-wantX1)) >= 1 || math.Abs(float64(y1-wantY1)) >= 1 {
			t.Fatalf("%s: screen rect mismatch got (%.2f,%.2f)-(%.2f,%.2f), want (%.2f,%.2f)-(%.2f,%.2f) [zoom=%.3f pan=(%.2f,%.2f) rect=%+v]",
				label, x0, y0, x1, y1, wantX0, wantY0, wantX1, wantY1, b.Zoom, b.PanX, b.PanY, b.lastRect)
		}
	}

	t.Run("modal-expand-from-inline", func(t *testing.T) {
		stored := map[string]*whiteboard.Scene{}
		opts := Options{
			CreateWhiteboard: func(scene *whiteboard.Scene) (string, error) {
				url := "assets/modal-coords.excalidraw.svg"
				stored[url] = scene.Clone()
				return url, nil
			},
			LoadWhiteboard: func(url string) (*whiteboard.Scene, uint64, error) {
				return stored[url], 1, nil
			},
			SaveWhiteboard: func(url string, scene *whiteboard.Scene, _ uint64) uint64 {
				stored[url] = scene.Clone()
				return 2
			},
		}

		e := New("# 标题\n\n")
		tt := ui.NewTester(func() {
			c := ui.Current()

			w := c.Size().Get().Width
			opts.Width = w
			opts.Theme = c.Theme()
			View(e, opts)
		}, 1280, 860)
		focus(e, tt)
		e.SetSelection(e.Len(), e.Len())
		tt.Frame()

		// Insert inline whiteboard first (small screen), then open enlarged modal ("放大画布").
		e.InsertWhiteboard()
		tt.Frame()
		var imgID string
		for _, b := range e.Doc.Blocks {
			if b.Kind == "image" && strings.HasSuffix(b.URL, ".excalidraw.svg") {
				imgID = b.ID
				break
			}
		}
		if imgID == "" {
			t.Fatalf("missing whiteboard embed block")
		}
		initialCount := len(e.boards[imgID].Scene.Elements)

		e.openBoardModal(imgID)
		tt.Frame()
		tt.Frame()

		board := e.boards[imgID]
		if board == nil {
			t.Fatalf("missing board instance")
		}
		if board.lastRect.W < 900 || board.lastRect.H < 600 {
			t.Fatalf("expected enlarged modal canvas bounds, got %+v", board.lastRect)
		}

		// Select Rectangle tool and drag across multiple frames.
		tt.Key(0, ui.KeyR)
		tt.Frame()
		tt.Press(ui.Point{X: 420, Y: 260}, 0)
		tt.Frame()
		tt.MoveTo(ui.Point{X: 520, Y: 330})
		tt.Frame()
		tt.MoveTo(ui.Point{X: 680, Y: 430})
		tt.Frame()
		tt.Release(ui.Point{X: 680, Y: 430})
		tt.Frame()

		if len(board.Scene.Elements) != initialCount+1 {
			t.Fatalf("expected 1 new rectangle in modal, got elements=%d (was %d)", len(board.Scene.Elements), initialCount)
		}
		created := board.Scene.Elements[len(board.Scene.Elements)-1]
		assertRectMatchesWindow(t, "modal-expand", board, created, 420, 260, 680, 430)
	})

	t.Run("empty-large-board-and-zoomed-stroke", func(t *testing.T) {
		scene := whiteboard.NewScene()
		board := NewBoard(scene)
		tt := ui.NewTester(func() {
			c := ui.Current()
			BoardView(board, BoardOptions{Theme: c.Theme()})
		}, 1280, 860)
		board.Focus()
		tt.Frame()
		tt.Frame()

		// First stroke on an initially empty large canvas must stay aligned to cursor.
		tt.Key(0, ui.KeyR)
		tt.Frame()
		tt.Press(ui.Point{X: 300, Y: 200}, 0)
		tt.Frame()
		tt.MoveTo(ui.Point{X: 430, Y: 290})
		tt.Frame()
		tt.MoveTo(ui.Point{X: 560, Y: 380})
		tt.Frame()
		tt.Release(ui.Point{X: 560, Y: 380})
		tt.Frame()

		if len(board.Scene.Elements) != 1 {
			t.Fatalf("expected 1 rectangle on empty large board, got %d", len(board.Scene.Elements))
		}
		assertRectMatchesWindow(t, "first-stroke-empty-large", board, board.Scene.Elements[0], 300, 200, 560, 380)

		// Zoom in significantly and draw another rectangle: coordinates must still match pointer 1:1.
		board.zoomAtCenter(1.8)
		tt.Frame()
		tt.Key(0, ui.KeyR)
		tt.Frame()
		tt.Press(ui.Point{X: 450, Y: 250}, 0)
		tt.Frame()
		tt.MoveTo(ui.Point{X: 580, Y: 345})
		tt.Frame()
		tt.MoveTo(ui.Point{X: 710, Y: 440})
		tt.Frame()
		tt.Release(ui.Point{X: 710, Y: 440})
		tt.Frame()

		if len(board.Scene.Elements) != 2 {
			t.Fatalf("expected 2 rectangles after zoomed stroke, got %d", len(board.Scene.Elements))
		}
		assertRectMatchesWindow(t, "zoomed-large-stroke", board, board.Scene.Elements[1], 450, 250, 710, 440)
	})
}

func TestConvertMermaidToWhiteboard(t *testing.T) {
	src := "flowchart LR\n  A([Start]) --> B{Auth?}\n  B -->|Yes| C[(User DB)]\n  B -->|No| D[Reject]"
	elems, err := ConvertMermaidToWhiteboard(src, 400, 260)
	if err != nil {
		t.Fatalf("ConvertMermaidToWhiteboard: %v", err)
	}
	if len(elems) < 7 {
		t.Fatalf("expected 4 node shapes + 3 arrows, got %d elements", len(elems))
	}
	kinds := map[whiteboard.ElementKind]int{}
	for _, el := range elems {
		kinds[el.Kind]++
	}
	for _, want := range []whiteboard.ElementKind{
		whiteboard.KindStadium,
		whiteboard.KindDiamond,
		whiteboard.KindCylinder,
		whiteboard.KindRectangle,
		whiteboard.KindArrow,
	} {
		if kinds[want] == 0 {
			t.Fatalf("expected %q elements in converted scene, got kinds=%+v", want, kinds)
		}
	}
}

func TestEmptyBoardHintIsCentered(t *testing.T) {
	board := NewBoard(whiteboard.NewScene())
	tt := ui.NewTester(func() {
		c := ui.Current()
		BoardView(board, BoardOptions{Theme: c.Theme()})
	}, 1100, 760)
	tt.Frame()
	tt.Frame()
	img := tt.Image()
	size := img.Bounds()
	left, right := size.Max.X, 0
	for y := size.Dy()/2 - 8; y < size.Dy()/2+8; y++ {
		for x := range size.Dx() {
			if r, _, _, _ := img.At(x, y).RGBA(); r>>8 < 180 {
				left, right = min(left, x), max(right, x)
			}
		}
	}
	if right == 0 || max(left-(size.Dx()-1-right), size.Dx()-1-right-left) > 8 {
		t.Fatalf("the hint goes from %d to %d of %d", left, right, size.Dx())
	}
}

func TestLaserPointerAndLibraryDrawer(t *testing.T) {
	scene := whiteboard.NewScene()
	board := NewBoard(scene)
	tt := ui.NewTester(func() {
		c := ui.Current()
		BoardView(board, BoardOptions{Theme: c.Theme()})
	}, 1100, 760)
	board.Focus()
	tt.Frame()
	tt.Frame()

	// Laser pointer ('K') leaves a transient glowing trail and records neither elements nor undo history.
	tt.Key(0, ui.KeyK)
	tt.Frame()
	if board.Tool != ToolLaser {
		t.Fatalf("expected ToolLaser after pressing K, got %v", board.Tool)
	}
	tt.Press(ui.Point{X: 240, Y: 220}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: 360, Y: 280})
	tt.Frame()
	tt.Release(ui.Point{X: 360, Y: 280})
	tt.Frame()
	if len(board.laserTrail) == 0 {
		t.Fatal("expected non-empty laserTrail during laser stroke")
	}
	if len(board.Scene.Elements) != 0 || board.History.CanUndo() {
		t.Fatalf("laser pointer must not mutate scene or history: elems=%d canUndo=%v", len(board.Scene.Elements), board.History.CanUndo())
	}

	// After > 1.5s, the laser trail fades cleanly.
	tt.Advance(1500 * time.Millisecond)
	tt.Frame()
	if len(board.laserTrail) != 0 {
		t.Fatalf("expected laserTrail to fade out after 1.5s, still has %d samples", len(board.laserTrail))
	}

	// Open Component Library drawer ('B') and stamp "数据库主从集群".
	tt.Key(0, ui.KeyB)
	tt.Frame()
	if !board.libraryOpen {
		t.Fatal("expected B shortcut to toggle libraryOpen")
	}
	bounds, ok := tt.Find("数据库主从集群")
	if !ok {
		t.Fatal("expected built-in library card '数据库主从集群' to be visible")
	}
	tt.ClickAt(ui.Point{X: bounds.X + bounds.W/2, Y: bounds.Y + bounds.H/2})
	tt.Frame()
	if len(board.Scene.Elements) != 3 {
		t.Fatalf("expected 3 stamped elements from '数据库主从集群', got %d", len(board.Scene.Elements))
	}
	if len(board.Selected) != 3 {
		t.Fatalf("expected all 3 stamped elements selected, got %+v", board.Selected)
	}
	var cylinders int
	for _, el := range board.Scene.Elements {
		if el.Kind == whiteboard.KindCylinder {
			cylinders++
		}
	}
	if cylinders != 2 {
		t.Fatalf("expected 2 cylinder elements stamped, got %d", cylinders)
	}
}

func TestQuickConnectPortsAndNoSelfBinding(t *testing.T) {
	scene := whiteboard.NewScene()
	boxA := whiteboard.NewElement(whiteboard.KindRectangle, 120, 180, 160, 80)
	boxA.ID = "box-a"
	boxB := whiteboard.NewElement(whiteboard.KindDiamond, 460, 170, 140, 100)
	boxB.ID = "box-b"
	scene.Elements = []*whiteboard.Element{boxA, boxB}

	board := NewBoard(scene)
	board.Selected = map[string]bool{boxA.ID: true}
	tt := ui.NewTester(func() {
		c := ui.Current()
		BoardView(board, BoardOptions{Theme: c.Theme()})
	}, 1100, 760)
	board.Focus()
	tt.Frame()
	tt.Frame()

	// Stay in ToolSelect: drag directly from boxA's Right quick-connect port to boxB's center.
	if board.Tool != ToolSelect {
		t.Fatalf("expected initial ToolSelect, got %v", board.Tool)
	}
	rightPort := whiteboard.ConnectPortPoints(boxA, board.Zoom)[1]
	sx0, sy0 := board.sceneToScreen(board.lastRect, rightPort[0], rightPort[1])
	bx, by := whiteboard.ElementBounds(boxB).Center()
	sx1, sy1 := board.sceneToScreen(board.lastRect, bx, by)

	tt.Press(ui.Point{X: sx0, Y: sy0}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: sx1, Y: sy1})
	tt.Frame()
	tt.Release(ui.Point{X: sx1, Y: sy1})
	tt.Frame()

	if len(board.Scene.Elements) != 3 {
		t.Fatalf("expected 3 elements after quick-connect drag, got %d", len(board.Scene.Elements))
	}
	arr := board.Scene.Elements[2]
	if arr.Kind != whiteboard.KindArrow {
		t.Fatalf("expected quick-connect to create KindArrow, got %q", arr.Kind)
	}
	if arr.StartBinding == nil || arr.StartBinding.ElementID != boxA.ID {
		t.Fatalf("expected StartBinding to %q, got %+v", boxA.ID, arr.StartBinding)
	}
	if arr.EndBinding == nil || arr.EndBinding.ElementID != boxB.ID {
		t.Fatalf("expected EndBinding to %q, got %+v", boxB.ID, arr.EndBinding)
	}

	// Arrow tool dragged out inside boxA without reaching another target must NOT self-bind both ends to boxA.
	tt.Key(0, ui.KeyA)
	tt.Frame()
	ax, ay := whiteboard.ElementBounds(boxA).Center()
	px0, py0 := board.sceneToScreen(board.lastRect, ax, ay)
	px1, py1 := board.sceneToScreen(board.lastRect, boxA.X+boxA.W+4, ay+2)

	tt.Press(ui.Point{X: px0, Y: py0}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: px1, Y: py1})
	tt.Frame()
	tt.Release(ui.Point{X: px1, Y: py1})
	tt.Frame()

	if len(board.Scene.Elements) != 4 {
		t.Fatalf("expected 4th element from ToolArrow drag, got %d", len(board.Scene.Elements))
	}
	selfArr := board.Scene.Elements[3]
	if selfArr.StartBinding == nil || selfArr.StartBinding.ElementID != boxA.ID {
		t.Fatalf("expected StartBinding to %q, got %+v", boxA.ID, selfArr.StartBinding)
	}
	if selfArr.EndBinding != nil && selfArr.EndBinding.ElementID == boxA.ID {
		t.Fatalf("arrow self-bound both ends to %q: %+v", boxA.ID, selfArr.EndBinding)
	}
}

func TestBoardCopyCutPasteAcrossBoardsAndPlainText(t *testing.T) {
	s1 := whiteboard.NewScene()
	boxA := whiteboard.NewElement(whiteboard.KindCylinder, 80, 140, 120, 90)
	boxA.ID = "b1-a"
	boxA.Text = "DB"
	boxB := whiteboard.NewElement(whiteboard.KindHexagon, 300, 145, 130, 80)
	boxB.ID = "b1-b"
	boxB.Text = "API"
	arr := whiteboard.NewElement(whiteboard.KindArrow, 200, 185, 100, 0)
	arr.ID = "b1-arr"
	arr.StartBinding = &whiteboard.Binding{ElementID: boxA.ID, Gap: 6}
	arr.EndBinding = &whiteboard.Binding{ElementID: boxB.ID, Gap: 6}
	s1.Elements = []*whiteboard.Element{boxA, boxB, arr}
	whiteboard.UpdateBindings(s1)

	b1 := NewBoard(s1)
	tt1 := ui.NewTester(func() {
		c := ui.Current()
		BoardView(b1, BoardOptions{Theme: c.Theme()})
	}, 960, 640)
	b1.Focus()
	tt1.Frame()
	tt1.Frame()

	// Select all (⌘A), copy (⌘C), then verify Excalidraw clipboard payload.
	tt1.Key(ui.Cmd, ui.KeyA)
	tt1.Frame()
	tt1.Key(ui.Cmd, ui.KeyC)
	tt1.Frame()
	clip := tt1.Clipboard()
	if !strings.Contains(clip, `"excalidraw/clipboard"`) {
		t.Fatalf("expected excalidraw/clipboard JSON after ⌘C, got %q", clip)
	}

	// Cut (⌘X) removes elements and Undo (⌘Z) restores them.
	tt1.Key(ui.Cmd, ui.KeyX)
	tt1.Frame()
	if len(b1.Scene.Elements) != 0 {
		t.Fatalf("expected empty scene after ⌘X, got %d elements", len(b1.Scene.Elements))
	}
	tt1.Key(ui.Cmd, ui.KeyZ)
	tt1.Frame()
	if len(b1.Scene.Elements) != 3 {
		t.Fatalf("expected Undo after ⌘X to restore 3 elements, got %d", len(b1.Scene.Elements))
	}

	// Paste into a separate whiteboard canvas (⌘V): fresh IDs + intact bindings.
	b2 := NewBoard(whiteboard.NewScene())
	tt2 := ui.NewTester(func() {
		c := ui.Current()
		BoardView(b2, BoardOptions{Theme: c.Theme()})
	}, 960, 640)
	b2.Focus()
	tt2.Frame()
	tt2.Frame()

	tt2.SetClipboard(clip)
	tt2.Key(ui.Cmd, ui.KeyV)
	tt2.Frame()

	if len(b2.Scene.Elements) != 3 {
		t.Fatalf("expected 3 pasted elements on board2, got %d", len(b2.Scene.Elements))
	}
	pA, pB, pArr := b2.Scene.Elements[0], b2.Scene.Elements[1], b2.Scene.Elements[2]
	if pA.ID == boxA.ID || pB.ID == boxB.ID || pArr.ID == arr.ID {
		t.Fatal("expected pasted elements on board2 to receive fresh IDs")
	}
	if pArr.StartBinding == nil || pArr.StartBinding.ElementID != pA.ID || pArr.EndBinding == nil || pArr.EndBinding.ElementID != pB.ID {
		t.Fatalf("expected cross-board pasted bindings remapped to new shapes: start=%+v end=%+v", pArr.StartBinding, pArr.EndBinding)
	}

	// Plain text clipboard pastes as a new KindText element.
	tt2.SetClipboard("新服务节点")
	tt2.Key(ui.Cmd, ui.KeyV)
	tt2.Frame()
	if len(b2.Scene.Elements) != 4 {
		t.Fatalf("expected 4th pasted plain-text element on board2, got %d", len(b2.Scene.Elements))
	}
	txtEl := b2.Scene.Elements[3]
	if txtEl.Kind != whiteboard.KindText || txtEl.Text != "新服务节点" {
		t.Fatalf("expected KindText '新服务节点', got kind=%q text=%q", txtEl.Kind, txtEl.Text)
	}
}

func TestBoardResizeLibraryComponentAndUndo(t *testing.T) {
	builtins := whiteboard.BuiltinLibrary()
	var browser whiteboard.LibraryItem
	for _, it := range builtins {
		if it.ID == "builtin-browser" {
			browser = it
			break
		}
	}
	if len(browser.Elements) == 0 {
		t.Fatal("missing builtin-browser library item")
	}

	scene := whiteboard.NewScene()
	compElems := whiteboard.InstantiateLibraryItem(browser, 420, 300)
	scene.Elements = append(scene.Elements, compElems...)

	// Add an external card bound to Card A inside the browser component to verify live rebinding.
	var cardA *whiteboard.Element
	for _, el := range compElems {
		if el.Text == "Card A" {
			cardA = el
			break
		}
	}
	if cardA == nil {
		t.Fatal("missing Card A inside desktop browser component")
	}
	extNode := whiteboard.NewElement(whiteboard.KindRectangle, 20, 320, 140, 72)
	extNode.ID = "ext-caller"
	extNode.Text = "核心想法"
	extNode.StrokeColor = "blue"
	extNode.FillColor = "blue"
	extArr := whiteboard.NewElement(whiteboard.KindArrow, 160, 356, 120, 0)
	extArr.ID = "ext-arrow"
	extArr.StartBinding = &whiteboard.Binding{ElementID: extNode.ID, Gap: 6}
	extArr.EndBinding = &whiteboard.Binding{ElementID: cardA.ID, Gap: 6}
	scene.Elements = append(scene.Elements, extNode, extArr)
	whiteboard.UpdateBindings(scene)

	board := NewBoard(scene)
	var changed int
	tt := ui.NewTester(func() {
		c := ui.Current()
		BoardView(board, BoardOptions{
			Theme:    c.Theme(),
			OnChange: func() { changed++ },
		})
	}, 1100, 760)
	board.Focus()
	tt.Frame()
	tt.Frame()

	// Click inside Card B to select the entire grouped browser component (6 elements, NOT extNode/extArr).
	var cardB *whiteboard.Element
	for _, el := range compElems {
		if el.Text == "Card B" {
			cardB = el
			break
		}
	}
	cbx, cby := whiteboard.ElementBounds(cardB).Center()
	clickX, clickY := board.sceneToScreen(board.lastRect, cbx, cby)
	tt.ClickAt(ui.Point{X: clickX, Y: clickY})
	tt.Frame()

	if len(board.Selected) != len(compElems) {
		t.Fatalf("expected all %d component elements selected on click, got %d (%+v)", len(compElems), len(board.Selected), board.Selected)
	}

	origBox := whiteboard.SelectionBounds(compElems)
	origArrEndX := extArr.X + extArr.Points[len(extArr.Points)-1][0]

	// Drag the SE outer group handle outward by (+120, +80) screen pixels to enlarge the component.
	se := whiteboard.BoxHandlePoints(origBox)[whiteboard.HandleSE]
	hx, hy := board.sceneToScreen(board.lastRect, se[0], se[1])
	tt.Press(ui.Point{X: hx, Y: hy}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: hx + 120, Y: hy + 80})
	tt.Frame()
	tt.Release(ui.Point{X: hx + 120, Y: hy + 80})
	tt.Frame()

	resizedBox := whiteboard.SelectionBounds(compElems)
	wantDW := 120 / board.Zoom
	wantDH := 80 / board.Zoom
	if math.Abs(float64(resizedBox.W-(origBox.W+wantDW))) > 2 || math.Abs(float64(resizedBox.H-(origBox.H+wantDH))) > 2 {
		t.Fatalf("component resize mismatch: got %.1fx%.1f, want %.1fx%.1f",
			resizedBox.W, resizedBox.H, origBox.W+wantDW, origBox.H+wantDH)
	}
	if math.Abs(float64(resizedBox.X-origBox.X)) > 0.5 || math.Abs(float64(resizedBox.Y-origBox.Y)) > 0.5 {
		t.Fatalf("HandleSE moved anchored top-left: got (%v,%v), want (%v,%v)", resizedBox.X, resizedBox.Y, origBox.X, origBox.Y)
	}
	if changed == 0 {
		t.Fatal("expected OnChange after resizing component")
	}

	// External bound arrow must follow resized Card A's left perimeter.
	newArrEndX := extArr.X + extArr.Points[len(extArr.Points)-1][0]
	if math.Abs(float64(newArrEndX-origArrEndX)) < 1 && math.Abs(float64(cardA.X-compElems[0].X)) < 0.1 {
		t.Fatal("expected bound arrow or card bounds to update")
	}
	if !(newArrEndX <= cardA.X+1 && newArrEndX >= cardA.X-12) {
		t.Fatalf("external arrow endX=%v not anchored near resized Card A left=%v", newArrEndX, cardA.X)
	}

	if path := os.Getenv("ARCMD_WB_RESIZE_SHOT"); path != "" {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if encErr := png.Encode(f, tt.Image()); encErr != nil {
			_ = f.Close()
			t.Fatal(encErr)
		}
		_ = f.Close()
	}

	// Undo (⌘Z) restores original component bounds as a single history step; Redo (⇧⌘Z) re-applies.
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	var afterUndo []*whiteboard.Element
	for _, el := range board.Scene.Elements {
		if len(el.GroupIDs) > 0 {
			afterUndo = append(afterUndo, el)
		}
	}
	undoBox := whiteboard.SelectionBounds(afterUndo)
	if math.Abs(float64(undoBox.W-origBox.W)) > 1 || math.Abs(float64(undoBox.H-origBox.H)) > 1 {
		t.Fatalf("Undo did not restore original component size: got %.1fx%.1f, want %.1fx%.1f", undoBox.W, undoBox.H, origBox.W, origBox.H)
	}

	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	tt.Frame()
	var afterRedo []*whiteboard.Element
	for _, el := range board.Scene.Elements {
		if len(el.GroupIDs) > 0 {
			afterRedo = append(afterRedo, el)
		}
	}
	redoBox := whiteboard.SelectionBounds(afterRedo)
	if math.Abs(float64(redoBox.W-resizedBox.W)) > 1 || math.Abs(float64(redoBox.H-resizedBox.H)) > 1 {
		t.Fatalf("Redo did not restore resized component size: got %.1fx%.1f, want %.1fx%.1f", redoBox.W, redoBox.H, resizedBox.W, resizedBox.H)
	}
}

func TestBoardEditInsideLibraryComponentGroup(t *testing.T) {
	builtins := whiteboard.BuiltinLibrary()
	var browser whiteboard.LibraryItem
	for _, it := range builtins {
		if it.ID == "builtin-browser" {
			browser = it
			break
		}
	}
	if len(browser.Elements) == 0 {
		t.Fatal("missing builtin-browser library item")
	}

	scene := whiteboard.NewScene()
	compElems := whiteboard.InstantiateLibraryItem(browser, 450, 310)
	scene.Elements = append(scene.Elements, compElems...)
	outside := whiteboard.NewElement(whiteboard.KindRectangle, 40, 260, 120, 72)
	outside.ID = "outside-note"
	outside.Text = "外部节点"
	outside.StrokeColor = "blue"
	outside.FillColor = "blue"
	scene.Elements = append(scene.Elements, outside)

	var cardA, cardB, hero *whiteboard.Element
	for _, el := range compElems {
		switch el.Text {
		case "Card A":
			cardA = el
		case "Card B":
			cardB = el
		case "Hero Section":
			hero = el
		}
	}
	if cardA == nil || cardB == nil || hero == nil || len(cardA.GroupIDs) == 0 {
		t.Fatalf("missing browser child elements or GroupIDs")
	}
	gid := cardA.GroupIDs[len(cardA.GroupIDs)-1]

	board := NewBoard(scene)
	var changed int
	opts := BoardOptions{OnChange: func() { changed++ }}
	tt := ui.NewTester(func() {
		c := ui.Current()
		o := opts
		o.Theme = c.Theme()
		BoardView(board, o)
	}, 1100, 760)
	board.Focus()
	tt.Frame()
	tt.Frame()

	saveShot := func(name string) {
		dir := os.Getenv("ARCMD_WB_ISOLATION_SHOT_DIR")
		if dir == "" {
			return
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Single click on Card A selects the entire 6-element component.
	ax, ay := whiteboard.ElementBounds(cardA).Center()
	cax, cay := board.sceneToScreen(board.lastRect, ax, ay)
	tt.ClickAt(ui.Point{X: cax, Y: cay})
	tt.Frame()
	if len(board.Selected) != len(compElems) || board.editingGroupID != "" {
		t.Fatalf("expected whole component selected outside isolation: sel=%d editingGroup=%q", len(board.Selected), board.editingGroupID)
	}
	if board.groupPill.groupID != gid || board.groupPill.exiting {
		t.Fatalf("expected floating '✎ 编辑内部' groupPill for %q, got %+v", gid, board.groupPill)
	}
	saveShot("group-selected.png")

	// 2. Click floating '✎ 编辑内部' pill to enter group isolation, then Esc to exit and reselect group.
	pill := board.groupPill.rect
	tt.Advance(600 * time.Millisecond)
	tt.ClickAt(ui.Point{X: pill.X + pill.W/2, Y: pill.Y + pill.H/2})
	tt.Frame()
	if board.editingGroupID != gid {
		t.Fatalf("expected clicking pill to enter group %q, got %q", gid, board.editingGroupID)
	}
	tt.Advance(600 * time.Millisecond)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if board.editingGroupID != "" || len(board.Selected) != len(compElems) {
		t.Fatalf("expected Esc to exit group and reselect group: group=%q sel=%d", board.editingGroupID, len(board.Selected))
	}

	// 3. Double-click Card A to drill into the group and select ONLY Card A.
	tt.Advance(600 * time.Millisecond)
	tt.ClickAt(ui.Point{X: cax, Y: cay})
	tt.Advance(80 * time.Millisecond)
	tt.ClickCount(ui.Point{X: cax, Y: cay}, 2)
	tt.Frame()
	if board.editingGroupID != gid || len(board.Selected) != 1 || !board.Selected[cardA.ID] {
		t.Fatalf("expected double-click to isolate %q and select only Card A: group=%q sel=%+v", gid, board.editingGroupID, board.Selected)
	}

	// 4. Resize Card A individually and change its color without touching Card B or Hero.
	origAW, origAH := cardA.W, cardA.H
	origBColor, origBW := cardB.StrokeColor, cardB.W
	origHeroColor := hero.StrokeColor
	se := whiteboard.HandlePoints(cardA)[whiteboard.HandleSE]
	hx, hy := board.sceneToScreen(board.lastRect, se[0], se[1])
	tt.Advance(600 * time.Millisecond)
	tt.Press(ui.Point{X: hx, Y: hy}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: hx + 36, Y: hy + 24})
	tt.Frame()
	tt.Release(ui.Point{X: hx + 36, Y: hy + 24})
	tt.Frame()
	board.setStrokeColor("purple", opts)
	board.setFillColor("purple", opts)
	tt.Frame()

	if cardA.W <= origAW+20 || cardA.H <= origAH+12 || cardA.StrokeColor != "purple" {
		t.Fatalf("expected Card A resized & purple, got w=%.1f h=%.1f color=%q", cardA.W, cardA.H, cardA.StrokeColor)
	}
	if cardB.StrokeColor != origBColor || cardB.W != origBW || hero.StrokeColor != origHeroColor {
		t.Fatalf("sibling shapes mutated during isolated Card A edit: cardB=(%q,%.1f) hero=%q", cardB.StrokeColor, cardB.W, hero.StrokeColor)
	}
	saveShot("group-editing-card-a.png")

	// 5. Single-click Card B inside the isolated group -> selects only Card B.
	bx, by := whiteboard.ElementBounds(cardB).Center()
	cbx, cby := board.sceneToScreen(board.lastRect, bx, by)
	tt.Advance(600 * time.Millisecond)
	tt.ClickAt(ui.Point{X: cbx, Y: cby})
	tt.Frame()
	if len(board.Selected) != 1 || !board.Selected[cardB.ID] {
		t.Fatalf("expected single-click inside group to select only Card B, got %+v", board.Selected)
	}

	// 6. Double-click Card B while already inside group -> opens inline text editing for Card B.
	tt.Advance(80 * time.Millisecond)
	tt.ClickCount(ui.Point{X: cbx, Y: cby}, 2)
	tt.Frame()
	if board.editingID != cardB.ID {
		t.Fatalf("expected 2nd double-click on Card B inside group to open text edit, editingID=%q", board.editingID)
	}
	tt.Type(" Edited")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if board.editingID != "" || cardB.Text != "Card B Edited" || board.editingGroupID != gid {
		t.Fatalf("expected text commit inside group: editingID=%q text=%q group=%q", board.editingID, cardB.Text, board.editingGroupID)
	}

	// 7. Esc exits group isolation and re-selects the whole browser group; 2nd Esc clears selection.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if board.editingGroupID != "" || len(board.Selected) != len(compElems) {
		t.Fatalf("expected Esc to exit group isolation and reselect component: group=%q sel=%d", board.editingGroupID, len(board.Selected))
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if len(board.Selected) != 0 {
		t.Fatalf("expected second Esc to clear selection, got %d", len(board.Selected))
	}

	// 8. ⌘ + Click directly isolates and selects Card A in one click.
	tt.Advance(600 * time.Millisecond)
	ax, ay = whiteboard.ElementBounds(cardA).Center()
	cax, cay = board.sceneToScreen(board.lastRect, ax, ay)
	tt.Press(ui.Point{X: cax, Y: cay}, ui.Cmd)
	tt.Release(ui.Point{X: cax, Y: cay})
	tt.Frame()
	if board.editingGroupID != gid || len(board.Selected) != 1 || !board.Selected[cardA.ID] {
		t.Fatalf("expected ⌘+Click to select Card A directly inside group %q: group=%q sel=%+v", gid, board.editingGroupID, board.Selected)
	}
	// Release completes any started dragMove cleanly.
	tt.Advance(200 * time.Millisecond)
	_ = outside
}

func TestBoardFreedrawContinuousWithoutSelectionBox(t *testing.T) {
	scene := whiteboard.NewScene()
	rect := whiteboard.NewElement(whiteboard.KindRectangle, 80, 80, 120, 70)
	rect.ID = "existing-rect"
	scene.Elements = append(scene.Elements, rect)

	board := NewBoard(scene)
	board.Selected = map[string]bool{rect.ID: true}
	tt := ui.NewTester(func() {
		c := ui.Current()
		BoardView(board, BoardOptions{Theme: c.Theme()})
	}, 960, 640)
	board.Focus()
	tt.Frame()
	tt.Frame()

	// Switching to Freedraw clears prior selection and stays unlocked.
	tt.Key(0, ui.KeyP)
	tt.Frame()
	if board.Tool != ToolFreedraw || board.ToolLocked {
		t.Fatalf("expected unlocked ToolFreedraw after pressing P, tool=%v locked=%v", board.Tool, board.ToolLocked)
	}
	if len(board.Selected) != 0 {
		t.Fatalf("expected switching to ToolFreedraw to clear selection, got %+v", board.Selected)
	}

	// First stroke: neither mid-drag nor release selects the stroke, and tool remains ToolFreedraw.
	sx0, sy0 := board.sceneToScreen(board.lastRect, 260, 220)
	sx1, sy1 := board.sceneToScreen(board.lastRect, 360, 220)
	tt.Press(ui.Point{X: sx0, Y: sy0}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: sx1, Y: sy1})
	tt.Frame()
	if board.dragMode != dragCreate || len(board.Selected) != 0 {
		t.Fatalf("expected freedraw dragCreate with no selection box, dragMode=%v selected=%+v", board.dragMode, board.Selected)
	}
	tt.Release(ui.Point{X: sx1, Y: sy1})
	tt.Frame()
	if board.Tool != ToolFreedraw {
		t.Fatalf("expected ToolFreedraw to remain active after first stroke when unlocked, got %v", board.Tool)
	}
	if len(board.Selected) != 0 {
		t.Fatalf("expected no selection box after freedraw stroke, got %+v", board.Selected)
	}
	if len(board.Scene.Elements) != 2 || board.Scene.Elements[1].Kind != whiteboard.KindFreedraw {
		t.Fatalf("expected first freedraw stroke added, got %+v", board.Scene.Elements)
	}
	stroke1 := board.Scene.Elements[1]

	// Second stroke directly without re-selecting tool or locking Q.
	sx2, sy2 := board.sceneToScreen(board.lastRect, 260, 320)
	sx3, sy3 := board.sceneToScreen(board.lastRect, 380, 360)
	tt.Press(ui.Point{X: sx2, Y: sy2}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: sx3, Y: sy3})
	tt.Frame()
	tt.Release(ui.Point{X: sx3, Y: sy3})
	tt.Frame()
	if board.Tool != ToolFreedraw || len(board.Selected) != 0 {
		t.Fatalf("expected continuous freedraw with no selection after 2nd stroke, tool=%v selected=%+v", board.Tool, board.Selected)
	}
	if len(board.Scene.Elements) != 3 || board.Scene.Elements[2].Kind != whiteboard.KindFreedraw {
		t.Fatalf("expected second freedraw stroke added continuously, got %+v", board.Scene.Elements)
	}

	// Esc exits back to ToolSelect, where clicking stroke1 selects it and shows its edit box.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if board.Tool != ToolSelect {
		t.Fatalf("expected Esc to return to ToolSelect, got %v", board.Tool)
	}
	cx, cy := board.sceneToScreen(board.lastRect, 310, 220)
	tt.ClickAt(ui.Point{X: cx, Y: cy})
	tt.Frame()
	if len(board.Selected) != 1 || !board.Selected[stroke1.ID] {
		t.Fatalf("expected clicking stroke1 in ToolSelect to select it, got %+v", board.Selected)
	}
}

func makeWhiteboardDocTester(t *testing.T, md string, stored map[string]*whiteboard.Scene, loadErr error, extraOpts func(*Options)) (*Editor, *ui.Tester) {
	t.Helper()
	e := New(md)
	opts := Options{
		LoadWhiteboard: func(url string) (*whiteboard.Scene, uint64, error) {
			if loadErr != nil {
				return nil, 0, loadErr
			}
			if s, ok := stored[url]; ok {
				return s, 1, nil
			}
			return nil, 0, os.ErrNotExist
		},
		SaveWhiteboard: func(url string, scene *whiteboard.Scene, _ uint64) uint64 {
			stored[url] = scene.Clone()
			return 2
		},
	}
	if extraOpts != nil {
		extraOpts(&opts)
	}
	tt := ui.NewTester(func() {
		c := ui.Current()

		w := c.Size().Get().Width
		opts.Width = w
		opts.Theme = c.Theme()
		View(e, opts)
	}, 900, 700)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	return e, tt
}

func TestWhiteboardEmbedClickBackspaceDeleteCutUndo(t *testing.T) {
	scene := whiteboard.StarterScene()
	stored := map[string]*whiteboard.Scene{"assets/diagram.excalidraw.svg": scene}
	e, tt := makeWhiteboardDocTester(t, "Before\n\n![手绘白板](assets/diagram.excalidraw.svg)\n\nAfter", stored, nil, nil)

	// Clicking resting .excalidraw.svg focuses it without opening image caption editing.
	if err := tt.Click("手绘白板: diagram.excalidraw.svg"); err != nil {
		t.Fatalf("Click whiteboard embed: %v", err)
	}
	tt.Frame()
	if e.imageCaptionID != "" {
		t.Fatalf("clicking whiteboard embed opened caption edit: %q", e.imageCaptionID)
	}
	if got := e.Engine.LeafAt(e.Caret).Block.ID; got != e.Doc.Blocks[1].ID {
		t.Fatalf("caret block after click = %q; want %q", got, e.Doc.Blocks[1].ID)
	}

	// Backspace deletes the embed in one step; Cmd+Z restores it.
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(e.Doc.Blocks) != 2 || e.Doc.Blocks[0].Text() != "Before" || e.Doc.Blocks[1].Text() != "After" {
		t.Fatalf("Backspace did not delete whiteboard embed: %+v", e.Doc.Blocks)
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if len(e.Doc.Blocks) != 3 || !isWhiteboardEmbed(e.Doc.Blocks[1]) {
		t.Fatalf("Cmd+Z did not restore whiteboard embed: %+v", e.Doc.Blocks)
	}

	// Click and press Delete key.
	tt.Advance(600 * time.Millisecond)
	if err := tt.Click("手绘白板: diagram.excalidraw.svg"); err != nil {
		t.Fatalf("Click whiteboard embed before Delete: %v", err)
	}
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	if len(e.Doc.Blocks) != 2 || e.Doc.Blocks[0].Text() != "Before" || e.Doc.Blocks[1].Text() != "After" {
		t.Fatalf("Delete did not remove whiteboard embed: %+v", e.Doc.Blocks)
	}

	// Restore, click, and Cmd+X cut removes the embed and copies Markdown to clipboard.
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	tt.Advance(600 * time.Millisecond)
	if err := tt.Click("手绘白板: diagram.excalidraw.svg"); err != nil {
		t.Fatalf("Click whiteboard embed before Cmd+X: %v", err)
	}
	tt.Key(ui.Cmd, ui.KeyX)
	tt.Frame()
	if len(e.Doc.Blocks) != 2 {
		t.Fatalf("Cmd+X did not delete whiteboard embed: %+v", e.Doc.Blocks)
	}
	if clip := tt.Clipboard(); !strings.Contains(clip, "assets/diagram.excalidraw.svg") {
		t.Fatalf("Cmd+X clipboard missing embed URL, got %q", clip)
	}
}

func TestWhiteboardSoleBlockAndInlineCodeBlockDelete(t *testing.T) {
	// Sole .excalidraw.svg embed deleted with Backspace leaves an empty paragraph.
	scene := whiteboard.StarterScene()
	stored := map[string]*whiteboard.Scene{"assets/sole.excalidraw.svg": scene}
	e, tt := makeWhiteboardDocTester(t, "![手绘白板](assets/sole.excalidraw.svg)", stored, nil, nil)
	if err := tt.Click("手绘白板: sole.excalidraw.svg"); err != nil {
		t.Fatalf("Click sole whiteboard embed: %v", err)
	}
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(e.Doc.Blocks) != 1 || e.Doc.Blocks[0].Kind != "paragraph" || e.Doc.Blocks[0].Text() != "" {
		t.Fatalf("sole embed Backspace left unexpected blocks: %+v", e.Doc.Blocks)
	}

	// Inline ```excalidraw block deleted via Backspace/Delete and restored with Cmd+Z without JSON corruption.
	rawJSON, err := scene.Encode()
	if err != nil {
		t.Fatalf("Encode scene: %v", err)
	}
	md := "Before\n\n```excalidraw\n" + rawJSON + "\n```\n\nAfter"
	e2, tt2 := makeWhiteboardDocTester(t, md, map[string]*whiteboard.Scene{}, nil, nil)
	if err := tt2.Click("手绘白板"); err != nil {
		t.Fatalf("Click inline whiteboard block: %v", err)
	}
	tt2.Key(0, ui.KeyBackspace)
	tt2.Frame()
	if len(e2.Doc.Blocks) != 2 || e2.Doc.Blocks[0].Text() != "Before" || e2.Doc.Blocks[1].Text() != "After" {
		t.Fatalf("Backspace did not delete inline whiteboard block: %+v", e2.Doc.Blocks)
	}
	tt2.Key(ui.Cmd, ui.KeyZ)
	tt2.Frame()
	if len(e2.Doc.Blocks) != 3 || !isWhiteboardBlock(e2.Doc.Blocks[1]) || e2.Doc.Blocks[1].Text() != rawJSON {
		t.Fatalf("Cmd+Z did not cleanly restore inline whiteboard block: %+v", e2.Doc.Blocks)
	}
	tt2.Advance(600 * time.Millisecond)
	if err := tt2.Click("手绘白板"); err != nil {
		t.Fatalf("Click inline whiteboard before Delete: %v", err)
	}
	tt2.Key(0, ui.KeyDelete)
	tt2.Frame()
	if len(e2.Doc.Blocks) != 2 {
		t.Fatalf("Delete did not delete inline whiteboard block: %+v", e2.Doc.Blocks)
	}
}

func TestWhiteboardSurfaceKeyboardStepEnterAndRangeDelete(t *testing.T) {
	scene := whiteboard.StarterScene()
	stored := map[string]*whiteboard.Scene{"assets/diagram.excalidraw.svg": scene}
	e, tt := makeWhiteboardDocTester(t, "Before\n\n![手绘白板](assets/diagram.excalidraw.svg)\n\nAfter", stored, nil, nil)
	focus(e, tt)

	// Surface Backspace from start of "After" steps onto embed, second Backspace deletes it.
	afterLeaf := e.Doc.Leaves()[2]
	e.SetSelection(afterLeaf.Start, afterLeaf.Start)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(e.Doc.Blocks) != 3 || e.Engine.LeafAt(e.Caret).Block.ID != e.Doc.Blocks[1].ID {
		t.Fatalf("first Backspace from After should step onto whiteboard: blocks=%d caretBlock=%s", len(e.Doc.Blocks), e.Engine.LeafAt(e.Caret).Block.ID)
	}
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(e.Doc.Blocks) != 2 || e.Doc.Blocks[0].Text() != "Before" || e.Doc.Blocks[1].Text() != "After" {
		t.Fatalf("second Backspace did not delete stepped whiteboard: %+v", e.Doc.Blocks)
	}

	// Undo, then surface Delete from end of "Before" steps onto embed, second Delete removes it.
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	beforeLeaf := e.Doc.Leaves()[0]
	e.SetSelection(beforeLeaf.End, beforeLeaf.End)
	tt.Frame()
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	if len(e.Doc.Blocks) != 3 || e.Engine.LeafAt(e.Caret).Block.ID != e.Doc.Blocks[1].ID {
		t.Fatalf("first Delete from Before should step onto whiteboard: blocks=%d caretBlock=%s", len(e.Doc.Blocks), e.Engine.LeafAt(e.Caret).Block.ID)
	}
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	if len(e.Doc.Blocks) != 2 || e.Doc.Blocks[0].Text() != "Before" || e.Doc.Blocks[1].Text() != "After" {
		t.Fatalf("second Delete did not delete stepped whiteboard: %+v", e.Doc.Blocks)
	}

	// Range drag from "Before" onto .excalidraw.svg + Backspace deletes cleanly without leaking "手绘白板".
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	r0, r1 := e.rows[0], e.rows[1]
	bounds, _ := tt.Find("文档")
	tt.Press(ui.Point{X: bounds.X + r0.x + 20, Y: bounds.Y + r0.y + 8}, 0)
	tt.MoveTo(ui.Point{X: bounds.X + r1.boardRect.X + r1.boardRect.W/2, Y: bounds.Y + r1.boardRect.Y + r1.boardRect.H/2})
	tt.Release(ui.Point{X: bounds.X + r1.boardRect.X + r1.boardRect.W/2, Y: bounds.Y + r1.boardRect.Y + r1.boardRect.H/2})
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(e.Doc.Blocks) != 2 || strings.Contains(e.Doc.Blocks[0].Text(), "手绘白板") || e.Doc.Blocks[1].Text() != "After" {
		t.Fatalf("drag selection delete leaked text or failed: %+v", e.Doc.Blocks)
	}

	// Enter and typing on a surface-focused inline excalidraw block insert a paragraph below without corrupting JSON.
	rawJSON, err := scene.Encode()
	if err != nil {
		t.Fatalf("Encode scene: %v", err)
	}
	e2, tt2 := makeWhiteboardDocTester(t, "```excalidraw\n"+rawJSON+"\n```", map[string]*whiteboard.Scene{}, nil, nil)
	focus(e2, tt2)
	e2.SetSelection(0, 0)
	tt2.Frame()
	tt2.Key(0, ui.KeyEnter)
	tt2.Frame()
	if len(e2.Doc.Blocks) != 2 || e2.Doc.Blocks[0].Text() != rawJSON || e2.Doc.Blocks[1].Kind != "paragraph" {
		t.Fatalf("Enter on inline excalidraw corrupted JSON: %+v", e2.Doc.Blocks)
	}

	e2.SetSelection(0, 0)
	tt2.Frame()
	typeKeys(tt2, "说明文字")
	tt2.Frame()
	if len(e2.Doc.Blocks) != 3 || e2.Doc.Blocks[0].Text() != rawJSON || e2.Doc.Blocks[1].Text() != "说明文字" {
		t.Fatalf("typing on inline excalidraw corrupted JSON: %+v", e2.Doc.Blocks)
	}

	// Range selection starting inside inline excalidraw + Backspace does not leak JSON.
	leaves := e2.Doc.Leaves()
	e2.SetSelection(leaves[0].Start+2, leaves[1].Start+2)
	tt2.Frame()
	tt2.Key(0, ui.KeyBackspace)
	tt2.Frame()
	if len(e2.Doc.Blocks) != 2 || e2.Doc.Blocks[0].Kind != "paragraph" || e2.Doc.Blocks[0].Text() != "文字" {
		t.Fatalf("range delete starting on inline excalidraw leaked JSON: %+v", e2.Doc.Blocks)
	}
}

func TestWhiteboardBrokenSVGRegularSVGColumnsReadOnlyAndMenu(t *testing.T) {
	// 1. Broken .excalidraw.svg error card can be clicked and deleted with Backspace / Delete.
	eErr, ttErr := makeWhiteboardDocTester(t, "Before\n\n![坏的白板](assets/broken.excalidraw.svg)\n\nAfter",
		map[string]*whiteboard.Scene{}, errors.New("invalid svg"), nil)
	if err := ttErr.Click("手绘白板: broken.excalidraw.svg"); err != nil {
		t.Fatalf("Click broken whiteboard card: %v", err)
	}
	ttErr.Key(0, ui.KeyBackspace)
	ttErr.Frame()
	if len(eErr.Doc.Blocks) != 2 {
		t.Fatalf("broken whiteboard Backspace failed: %+v", eErr.Doc.Blocks)
	}
	ttErr.Key(ui.Cmd, ui.KeyZ)
	ttErr.Frame()
	ttErr.Advance(600 * time.Millisecond)
	if err := ttErr.Click("手绘白板: broken.excalidraw.svg"); err != nil {
		t.Fatalf("Click broken whiteboard card before Delete: %v", err)
	}
	ttErr.Key(0, ui.KeyDelete)
	ttErr.Frame()
	if len(eErr.Doc.Blocks) != 2 {
		t.Fatalf("broken whiteboard Delete failed: %+v", eErr.Doc.Blocks)
	}

	// 2. Unsupported regular .svg image card can be clicked and deleted with Backspace / Delete.
	eSVG, ttSVG := imageTester("Before\n\n![图表](assets/chart.svg)\n\nAfter", 600,
		ImageResource{Problem: ImageUnsupported, Local: true}, nil, nil)
	ttSVG.SetLocale("zh-Hans")
	ttSVG.Frame()
	bounds, _ := ttSVG.Find("文档")
	pic := eSVG.rows[1].picture.bounds
	ttSVG.ClickAt(ui.Point{X: bounds.X + pic.X + pic.W/2, Y: bounds.Y + pic.Y + pic.H/2})
	ttSVG.Frame()
	ttSVG.Key(0, ui.KeyBackspace)
	ttSVG.Frame()
	if len(eSVG.Doc.Blocks) != 2 || eSVG.Doc.Blocks[0].Text() != "Before" || eSVG.Doc.Blocks[1].Text() != "After" {
		t.Fatalf("regular SVG Backspace failed: %+v", eSVG.Doc.Blocks)
	}
	ttSVG.Key(ui.Cmd, ui.KeyZ)
	ttSVG.Frame()
	ttSVG.Advance(600 * time.Millisecond)
	pic = eSVG.rows[1].picture.bounds
	ttSVG.ClickAt(ui.Point{X: bounds.X + pic.X + pic.W/2, Y: bounds.Y + pic.Y + pic.H/2})
	ttSVG.Frame()
	ttSVG.Key(0, ui.KeyDelete)
	ttSVG.Frame()
	if len(eSVG.Doc.Blocks) != 2 {
		t.Fatalf("regular SVG Delete failed: %+v", eSVG.Doc.Blocks)
	}

	// 3. .excalidraw.svg embed inside columns block can be clicked and deleted cleanly.
	scene := whiteboard.StarterScene()
	stored := map[string]*whiteboard.Scene{"assets/col.excalidraw.svg": scene}
	colMD := strings.Join([]string{
		`<div class="arcmd-columns" style="display:flex;gap:24px">`,
		`<div class="arcmd-column" style="flex:1;min-width:0">`,
		`![手绘白板](assets/col.excalidraw.svg)`,
		`</div>`,
		`<div class="arcmd-column" style="flex:1;min-width:0">`,
		`Right`,
		`</div>`,
		`</div>`,
	}, "\n\n")
	eCol, ttCol := makeWhiteboardDocTester(t, colMD, stored, nil, nil)
	if err := ttCol.Click("手绘白板: col.excalidraw.svg"); err != nil {
		t.Fatalf("Click whiteboard in column: %v", err)
	}
	ttCol.Key(0, ui.KeyBackspace)
	ttCol.Frame()
	col0 := eCol.Doc.Blocks[0].Children[0]
	if len(col0.Children) != 1 || col0.Children[0].Kind != "paragraph" || col0.Children[0].Text() != "" {
		t.Fatalf("column whiteboard Backspace left unexpected blocks: %+v", col0.Children)
	}
	if err := eCol.Doc.Validate(); err != nil {
		t.Fatalf("Validate after column whiteboard delete: %v", err)
	}

	// 4. Read-only mode refuses Backspace/Delete on focused whiteboard and sets e.refused/e.refusedAt.
	storedRO := map[string]*whiteboard.Scene{"assets/ro.excalidraw.svg": scene}
	eRO, ttRO := makeWhiteboardDocTester(t, "![手绘白板](assets/ro.excalidraw.svg)", storedRO, nil, nil)
	eRO.SetReadOnly(true)
	ttRO.Frame()
	if err := ttRO.Click("手绘白板: ro.excalidraw.svg"); err != nil {
		t.Fatalf("Click read-only whiteboard: %v", err)
	}
	ttRO.Key(0, ui.KeyBackspace)
	ttRO.Frame()
	if len(eRO.Doc.Blocks) != 1 || !isWhiteboardEmbed(eRO.Doc.Blocks[0]) || eRO.refusedAt.IsZero() {
		t.Fatalf("read-only Backspace modified doc or did not trigger refused notice: blocks=%+v refusedAt=%v", eRO.Doc.Blocks, eRO.refusedAt)
	}
	eRO.refusedAt = time.Time{}
	ttRO.Key(0, ui.KeyDelete)
	ttRO.Frame()
	if len(eRO.Doc.Blocks) != 1 || !isWhiteboardEmbed(eRO.Doc.Blocks[0]) || eRO.refusedAt.IsZero() {
		t.Fatalf("read-only Delete modified doc or did not trigger refused notice: blocks=%+v refusedAt=%v", eRO.Doc.Blocks, eRO.refusedAt)
	}

	// 5. Context menu on resting .excalidraw.svg offers "删除" and deletes the block.
	storedCtx := map[string]*whiteboard.Scene{"assets/ctx.excalidraw.svg": scene}
	eCtx, ttCtx := makeWhiteboardDocTester(t, "Before\n\n![手绘白板](assets/ctx.excalidraw.svg)\n\nAfter", storedCtx, nil, nil)
	if err := ttCtx.RightClick("手绘白板: ctx.excalidraw.svg"); err != nil {
		t.Fatalf("RightClick whiteboard embed: %v", err)
	}
	menu := ttCtx.Texts()
	if !slices.Contains(menu, "删除") {
		t.Fatalf("whiteboard context menu %v missing 删除", menu)
	}
	if err := choosePopoverItem(ttCtx, "删除"); err != nil {
		t.Fatalf("ChooseMenuItem 删除: %v", err)
	}
	ttCtx.Frame()
	if len(eCtx.Doc.Blocks) != 2 || eCtx.Doc.Blocks[0].Text() != "Before" || eCtx.Doc.Blocks[1].Text() != "After" {
		t.Fatalf("context menu 删除 did not delete whiteboard embed: %+v", eCtx.Doc.Blocks)
	}
}

// A board in a code block that cannot be read stays as it is, for the first
// stroke on an empty canvas would replace it.
func TestUnreadableBoardBlockDoesNotOpen(t *testing.T) {
	const src = `{"type": "excalidraw", "version": 99, "elements": []}`
	e, tt := makeWhiteboardDocTester(t, "```excalidraw\n"+src+"\n```\n", nil, nil, nil)
	id := e.Doc.Blocks[0].ID
	e.startBoardEditing(id)
	tt.Frame()
	e.openBoardModal(id)
	tt.Frame()
	if e.boardEditing != "" || e.boardModalID != "" || e.Doc.Blocks[0].Text() != src {
		t.Fatalf("the board opened: %q %q, its source is %q", e.boardEditing, e.boardModalID, e.Doc.Blocks[0].Text())
	}
}

func TestInlineBoardEditClickExpandModalDoesNotDoubleMount(t *testing.T) {
	scene := whiteboard.StarterScene()
	stored := map[string]*whiteboard.Scene{"assets/inline.excalidraw.svg": scene}
	e, tt := makeWhiteboardDocTester(t, "![手绘白板](assets/inline.excalidraw.svg)", stored, nil, nil)
	blockID := e.Doc.Blocks[0].ID

	e.startBoardEditing(blockID)
	tt.Frame()
	if e.boardEditing != blockID {
		t.Fatalf("expected inline whiteboard editing active, got %q", e.boardEditing)
	}

	doneRect, ok := tt.Find("完成")
	if !ok {
		t.Fatalf("expected inline whiteboard toolbar '完成' button, got %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: doneRect.X - 26, Y: doneRect.Y + doneRect.H/2})
	tt.Frame()
	if e.boardModalID != blockID {
		t.Fatalf("expected fullscreen whiteboard modal to open for %q, got %q", blockID, e.boardModalID)
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if e.boardModalID != "" || e.boardEditing != blockID {
		t.Fatalf("expected Escape to return to inline editing, modal=%q editing=%q", e.boardModalID, e.boardEditing)
	}
}

func TestBoardArrowBindingExcalidrawParity(t *testing.T) {
	scene := whiteboard.NewScene()
	// Keep shapes well right of the left floating style panel (x=14..216) and below top tool island.
	boxA := whiteboard.NewElement(whiteboard.KindRectangle, 340, 120, 220, 90)
	boxA.ID = "box-a"
	boxB := whiteboard.NewElement(whiteboard.KindRectangle, 340, 320, 220, 90)
	boxB.ID = "box-b"
	scene.Elements = []*whiteboard.Element{boxA, boxB}

	board := NewBoard(scene)
	board.Zoom = 1
	board.PanX = 0
	board.PanY = 0
	board.fitted = true
	board.userViewport = true

	tt := ui.NewTester(func() {
		c := ui.Current()
		BoardView(board, BoardOptions{Theme: c.Theme()})
	}, 1100, 720)
	board.Focus()
	tt.Frame()
	tt.Frame()

	toScr := func(sx, sy float32) (float32, float32) {
		return board.sceneToScreen(board.lastRect, sx, sy)
	}

	// 1. Starting inside boxA and dragging inside boxA must stay forward (BindInside) and never flip backwards,
	//    then smoothly switch to BindOrbit once dragged outside boxA.
	tt.Key(0, ui.KeyA)
	tt.Frame()
	x0, y0 := toScr(400, 165)
	xIn, yIn := toScr(480, 165)
	xOut, yOut := toScr(640, 165)
	tt.Press(ui.Point{X: x0, Y: y0}, 0)
	tt.MoveTo(ui.Point{X: xIn, Y: yIn})
	tt.Frame()
	arr1 := board.Scene.Elements[len(board.Scene.Elements)-1]
	if arr1.Kind != whiteboard.KindArrow {
		t.Fatalf("expected newly created arrow, got %q", arr1.Kind)
	}
	if arr1.StartBinding == nil || arr1.StartBinding.Mode != whiteboard.BindInside {
		t.Fatalf("expected BindInside while dragging within start shape, got %+v", arr1.StartBinding)
	}
	if arr1.W <= 0 || math.Abs(float64(arr1.X-400)) > 2 {
		t.Fatalf("arrow jumped or flipped backwards inside start shape: X=%v W=%v", arr1.X, arr1.W)
	}
	tt.MoveTo(ui.Point{X: xOut, Y: yOut})
	tt.Release(ui.Point{X: xOut, Y: yOut})
	tt.Frame()
	if arr1.StartBinding == nil || arr1.StartBinding.Mode != whiteboard.BindOrbit {
		t.Fatalf("expected BindOrbit once dragged outside start shape, got %+v", arr1.StartBinding)
	}
	if arr1.X < boxA.X+boxA.W {
		t.Fatalf("expected orbit start outside right edge of boxA, got X=%v (right=%v)", arr1.X, boxA.X+boxA.W)
	}

	// 2. Two parallel arrows from left & right sides of boxA bottom edge to boxB top edge stay separated.
	drawArrow := func(sx0, sy0, sx1, sy1 float32, mods ui.Modifiers) *whiteboard.Element {
		tt.Key(0, ui.KeyA)
		tt.Frame()
		p0x, p0y := toScr(sx0, sy0)
		p1x, p1y := toScr(sx1, sy1)
		if mods == 0 {
			tt.Press(ui.Point{X: p0x, Y: p0y}, 0)
			tt.MoveTo(ui.Point{X: p1x, Y: p1y})
			tt.Release(ui.Point{X: p1x, Y: p1y})
		} else {
			// Tester.Press/Move emit Mods:0, so feed modifier-bearing pointer events directly.
			board.handleInput(canvasinput.Event{Kind: canvasinput.PointerDown, X: p0x - board.lastRect.X, Y: p0y - board.lastRect.Y, Button: 0, Mods: mods}, board.lastRect, nil, nil, BoardOptions{})

			board.handleInput(canvasinput.Event{Kind: canvasinput.PointerMove, X: p1x - board.lastRect.X, Y: p1y - board.lastRect.Y, Button: 0, Mods: mods}, board.lastRect, nil, nil, BoardOptions{})
			board.handleInput(canvasinput.Event{Kind: canvasinput.PointerUp, X: p1x - board.lastRect.X, Y: p1y - board.lastRect.Y, Button: 0, Mods: mods}, board.lastRect, nil, nil, BoardOptions{})
		}
		tt.Frame()
		return board.Scene.Elements[len(board.Scene.Elements)-1]
	}

	arrLeft := drawArrow(380, 214, 380, 316, 0)
	arrRight := drawArrow(520, 214, 520, 316, 0)
	if arrLeft.StartBinding == nil || arrLeft.EndBinding == nil || arrRight.StartBinding == nil || arrRight.EndBinding == nil {
		t.Fatalf("expected both parallel arrows bound on both ends: L=(%v,%v) R=(%v,%v)",
			arrLeft.StartBinding, arrLeft.EndBinding, arrRight.StartBinding, arrRight.EndBinding)
	}
	if math.Abs(float64(arrRight.X-arrLeft.X)) < 100 {
		t.Fatalf("parallel arrows collapsed together: left.X=%v right.X=%v", arrLeft.X, arrRight.X)
	}

	// 3. Dragging HandleEnd along boxB's top edge moves the arrowhead freely instead of locking to center.
	board.Selected = map[string]bool{arrLeft.ID: true}
	tt.Frame()
	hEnd := whiteboard.HandlePoints(arrLeft)[whiteboard.HandleEnd]
	hx0, hy0 := toScr(hEnd[0], hEnd[1])
	// Drag toward top midpoint (450, 320) -> snaps cleanly to top midpoint [0.5, 0].
	hxMid, hyMid := toScr(452, 315)
	tt.Press(ui.Point{X: hx0, Y: hy0}, 0)
	tt.MoveTo(ui.Point{X: hxMid, Y: hyMid})
	tt.Release(ui.Point{X: hxMid, Y: hyMid})
	tt.Frame()
	if arrLeft.EndBinding == nil || arrLeft.EndBinding.FixedPoint == nil ||
		math.Abs(float64(arrLeft.EndBinding.FixedPoint[0]-0.5)) > 0.02 ||
		math.Abs(float64(arrLeft.EndBinding.FixedPoint[1]-0.0)) > 0.02 {
		t.Fatalf("expected HandleEnd near top midpoint to snap to [0.5, 0], got %+v", arrLeft.EndBinding)
	}
	// Drag clearly inside boxB -> BindInside follows cursor inside boxB.
	hEnd = whiteboard.HandlePoints(arrLeft)[whiteboard.HandleEnd]
	hx0, hy0 = toScr(hEnd[0], hEnd[1])
	hxIn, hyIn := toScr(490, 370)
	tt.Press(ui.Point{X: hx0, Y: hy0}, 0)
	tt.MoveTo(ui.Point{X: hxIn, Y: hyIn})
	tt.Release(ui.Point{X: hxIn, Y: hyIn})
	tt.Frame()
	if arrLeft.EndBinding == nil || arrLeft.EndBinding.Mode != whiteboard.BindInside {
		t.Fatalf("expected HandleEnd dragged inside boxB to switch to BindInside, got %+v", arrLeft.EndBinding)
	}
	tip := whiteboard.HandlePoints(arrLeft)[whiteboard.HandleEnd]
	if math.Abs(float64(tip[0]-490)) > 2 || math.Abs(float64(tip[1]-370)) > 2 {
		t.Fatalf("inside-bound arrowhead did not stay at cursor (490,370), got %v", tip)
	}

	// 4. Holding Cmd disables binding completely when drawing near shapes.
	arrNoBind := drawArrow(420, 214, 420, 316, ui.Cmd)
	if arrNoBind.StartBinding != nil || arrNoBind.EndBinding != nil {
		t.Fatalf("expected Cmd-drag arrow to disable binding, got start=%+v end=%+v", arrNoBind.StartBinding, arrNoBind.EndBinding)
	}

	// 5. Dragging a selected bound arrow body (away from HandleMid at 50%) unbinds it and moves it freely.
	board.Selected = map[string]bool{arrRight.ID: true}
	tt.Frame()
	shaftX := arrRight.X + arrRight.Points[len(arrRight.Points)-1][0]*0.25
	shaftY := arrRight.Y + arrRight.Points[len(arrRight.Points)-1][1]*0.25
	mx0, my0 := toScr(shaftX, shaftY)
	mx1, my1 := toScr(shaftX+120, shaftY)
	origRightX := arrRight.X
	tt.Press(ui.Point{X: mx0, Y: my0}, 0)
	tt.MoveTo(ui.Point{X: mx1, Y: my1})
	tt.Release(ui.Point{X: mx1, Y: my1})
	tt.Frame()
	if arrRight.StartBinding != nil || arrRight.EndBinding != nil {
		t.Fatalf("expected dragging bound arrow alone to unbind it, got start=%+v end=%+v", arrRight.StartBinding, arrRight.EndBinding)
	}
	if math.Abs(float64(arrRight.X-(origRightX+120))) > 8 {
		t.Fatalf("expected dragged arrow to move by +120, origX=%v gotX=%v", origRightX, arrRight.X)
	}

	// 6. Line tool (L) does not magnetically bind to shapes (matching Excalidraw).
	tt.Key(0, ui.KeyL)
	tt.Frame()
	lx0, ly0 := toScr(380, 214)
	lx1, ly1 := toScr(380, 316)
	tt.Press(ui.Point{X: lx0, Y: ly0}, 0)
	tt.MoveTo(ui.Point{X: lx1, Y: ly1})
	tt.Release(ui.Point{X: lx1, Y: ly1})
	tt.Frame()
	lineEl := board.Scene.Elements[len(board.Scene.Elements)-1]
	if lineEl.Kind != whiteboard.KindLine || lineEl.StartBinding != nil || lineEl.EndBinding != nil {
		t.Fatalf("expected KindLine not to auto-bind, got kind=%q start=%+v end=%+v", lineEl.Kind, lineEl.StartBinding, lineEl.EndBinding)
	}

	// 7. Shift locks arrow angle to 15-degree increments.
	arrShift := drawArrow(700, 150, 800, 157, ui.Shift)
	if math.Abs(float64(arrShift.H)) > 1 {
		t.Fatalf("expected Shift-locked near-horizontal arrow to snap to 0 deg (H≈0), got W=%v H=%v", arrShift.W, arrShift.H)
	}

	// Optional visual verification snapshot: Diamond contour + midpoint snap highlight.
	if shotPath := os.Getenv("ARCMD_WB_BIND_SHOT"); shotPath != "" {
		dia := whiteboard.NewElement(whiteboard.KindDiamond, 680, 260, 180, 120)
		dia.ID = "dia-shot"
		dia.Text = "菱形轮廓"
		dia.StrokeColor = "orange"
		dia.FillColor = "orange"
		board.Scene.Elements = append(board.Scene.Elements, dia)
		board.Selected = map[string]bool{}
		tt.Key(0, ui.KeyA)
		tt.Frame()
		// Hover right at Diamond's top vertex midpoint to inspect shape-accurate contour + single snap dot.
		hx, hy := toScr(770, 255)
		tt.MoveTo(ui.Point{X: hx, Y: hy})
		tt.Frame()
		f, err := os.Create(shotPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()
	}
}

func TestBoardGridModePersistence(t *testing.T) {
	board := NewBoard(whiteboard.NewScene())
	if !board.ShowGrid {
		t.Fatal("expected new board to show dotted grid by default")
	}
	if board.Scene.AppState.GridModeEnabled != nil {
		t.Fatalf("expected untouched new board GridModeEnabled to stay nil, got %v", *board.Scene.AppState.GridModeEnabled)
	}
	tt := ui.NewTester(func() {
		c := ui.Current()
		BoardView(board, BoardOptions{Theme: c.Theme()})
	}, 960, 640)
	tt.Frame()

	initialVersion := board.Version()
	gridNode, ok := tt.AccessNamed("切换点阵网格")
	if !ok {
		t.Fatal("expected grid button access node")
	}
	tt.ClickAt(ui.Point{X: gridNode.Bounds.X + gridNode.Bounds.W/2, Y: gridNode.Bounds.Y + gridNode.Bounds.H/2})
	tt.Frame()
	if board.ShowGrid {
		t.Fatal("expected clicking tool-grid to hide the dotted grid")
	}
	if board.Version() <= initialVersion {
		t.Fatalf("expected toggling grid to bump committed version (%d -> %d)", initialVersion, board.Version())
	}
	snap := board.SceneSnapshot()
	if snap.AppState.GridModeEnabled == nil || *snap.AppState.GridModeEnabled {
		t.Fatalf("expected SceneSnapshot to persist GridModeEnabled=false, got %v", snap.AppState.GridModeEnabled)
	}

	raw, err := whiteboard.ExportEmbeddedSVG(snap, whiteboard.DefaultLightPalette())
	if err != nil {
		t.Fatalf("ExportEmbeddedSVG failed: %v", err)
	}
	reloaded, err := whiteboard.Decode(raw)
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	reopened := NewBoard(reloaded)
	if reopened.ShowGrid {
		t.Fatal("expected reopened board to keep grid hidden")
	}

	// ReplaceScene should synchronize ShowGrid from the replacement scene.
	hidden := whiteboard.NewScene()
	hidden.AppState.GridModeEnabled = new(false)
	board2 := NewBoard(whiteboard.NewScene())
	board2.ReplaceScene(hidden, false)
	if board2.ShowGrid {
		t.Fatal("expected ReplaceScene to sync ShowGrid=false")
	}
	shown := whiteboard.NewScene()
	shown.AppState.GridModeEnabled = new(true)
	board2.ReplaceScene(shown, false)
	if !board2.ShowGrid {
		t.Fatal("expected ReplaceScene to sync ShowGrid=true")
	}
}

func TestPaintSceneFitCacheReuse(t *testing.T) {
	scene := whiteboard.StarterScene()
	tt := ui.NewTester(func() {
		c := ui.Current()
		ui.Box().Style(mygostyle.Width(240), mygostyle.Height(140)).Draw(func(p *ui.Painter, r ui.Rect) {
			PaintSceneFit(p, r, scene, WhiteboardStyle{}, c.Theme(), 6)
		})
	}, 260, 160)
	tt.Frame()

	entry := borrowFitSceneEntry(scene)
	entry.mu.Lock()
	firstPaths := len(entry.pathCache)
	entry.mu.Unlock()
	if firstPaths == 0 {
		t.Fatal("expected PaintSceneFit to populate pathCache")
	}

	// Second paint on the same scene reuses the cached primitives cleanly.
	tt.Frame()
	entry.mu.Lock()
	secondPaths := len(entry.pathCache)
	entry.mu.Unlock()
	if secondPaths != firstPaths {
		t.Fatalf("expected stable pathCache size (%d vs %d)", firstPaths, secondPaths)
	}
}

func TestBoardCanvasNativeEditCommands(t *testing.T) {
	scene := whiteboard.NewScene()
	el := whiteboard.NewElement(whiteboard.KindRectangle, 100, 100, 120, 80)
	el.ID = "cmd-rect"
	scene.Elements = append(scene.Elements, el)
	b := NewBoard(scene)
	tt := ui.NewTester(func() {
		c := ui.Current()
		BoardView(b, BoardOptions{Theme: c.Theme()})
	}, 900, 600)
	b.Focus()
	tt.Frame()
	tt.Frame()

	if !tt.Command("selectAll") {
		t.Fatal("selectAll Command failed on board canvas")
	}
	if !b.Selected["cmd-rect"] {
		t.Fatalf("expected cmd-rect selected after selectAll Command, got %+v", b.Selected)
	}
	if !tt.Command("copy") || !strings.Contains(tt.Clipboard(), "cmd-rect") {
		t.Fatalf("copy Command failed: clip=%q", tt.Clipboard())
	}
	if !tt.Command("delete") || len(b.Scene.Elements) != 0 {
		t.Fatalf("delete Command failed: elements=%d", len(b.Scene.Elements))
	}
	if !tt.Command("undo") || len(b.Scene.Elements) != 1 {
		t.Fatalf("undo Command failed: elements=%d", len(b.Scene.Elements))
	}
	if !tt.Command("redo") || len(b.Scene.Elements) != 0 {
		t.Fatalf("redo Command failed: elements=%d", len(b.Scene.Elements))
	}
}
