package mindmap

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSingleSideDefaultAndBothSides(t *testing.T) {
	var s State
	var clicked string
	selected := ui.NewSignal("")
	dual := ui.NewSignal(false)
	reveal := ui.NewSignal(false)
	items := ui.NewSignalFunc([]Item{{ID: "a", Text: "Alpha"}, {ID: "leaf", Text: "Leaf", Depth: 1}, {ID: "b", Text: "Beta"}}, nil)
	tt := ui.NewTester(func() {
		ui.ScrollView().Style(style.Overflow(style.ScrollBoth), style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Dynamic(func() {
				View(&s, Item{ID: "r", Text: "Root"}, items.Get(), Options{Zoom: 1, BothSides: dual.Get(), Selected: selected.Get(), Reveal: reveal.Get(),
					FoldLabel: "Fold", UnfoldLabel: "Unfold", Chosen: func(id string) { clicked = id }})
			})
		})
	}, 1000, 550)
	tt.Frame()
	x := func(name string) float32 {
		t.Helper()
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("missing %s", name)
		}
		return r.X + r.W/2
	}
	if x("Alpha") <= x("Root") || x("Beta") <= x("Root") {
		t.Fatal("expected right-sided branches")
	}
	if err := tt.Click("Fold"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.Find("Leaf"); ok {
		t.Fatal("branch did not fold")
	}
	dual.Set(true)
	tt.Frame()
	if x("Alpha") <= x("Root") || x("Beta") >= x("Root") {
		t.Fatal("expected two-sided branches")
	}
	items.Set(append([]Item{{ID: "new", Text: "New"}}, items.Peek()...))
	tt.Frame()
	if _, ok := tt.Find("Leaf"); ok {
		t.Fatal("insertion or layout change lost the fold")
	}
	selected.Set("leaf")
	reveal.Set(true)
	tt.Frame()
	if _, ok := tt.Find("Leaf"); !ok {
		t.Fatal("moving the caret did not unfold its branch")
	}
	if err := tt.Click("Leaf"); err != nil || clicked != "leaf" {
		t.Fatalf("click got %q: %v", clicked, err)
	}
}

func TestShowDepthFoldSubtreeAndExportSVG(t *testing.T) {
	var s State
	items := []Item{
		{ID: "a", Text: "Alpha", Depth: 0},
		{ID: "a1", Text: "Alpha-1", Depth: 1},
		{ID: "a1a", Text: "Alpha-1-a", Depth: 2},
		{ID: "b", Text: "Beta", Depth: 0},
	}
	var svg string
	tt := ui.NewTester(func() {
		View(&s, Item{ID: "r", Text: "Root"}, items, Options{Zoom: 1, FoldLabel: "Fold", UnfoldLabel: "Unfold"})
		if svg == "" {
			svg = ExportSVG(&s, Item{ID: "r", Text: "Root"}, items, Options{Zoom: 1})
		}
	}, 1000, 600)
	tt.Frame()

	if !s.HasChildren("a") || !s.HasFoldableDescendant("a") {
		t.Fatal("expected Alpha to have foldable descendants")
	}
	s.FoldSubtree(items, "a", true)
	tt.Frame()
	if !s.HasFoldedDescendant(items, "a") || !s.IsFolded("a1") {
		t.Fatal("FoldSubtree(true) did not fold Alpha-1")
	}
	s.FoldSubtree(items, "a", false)
	tt.Frame()
	if s.HasFoldedDescendant(items, "a") || s.IsFolded("a1") {
		t.Fatal("FoldSubtree(false) did not unfold Alpha-1")
	}

	s.ShowDepth(items, 1)
	tt.Frame()
	if !s.IsFolded("a") {
		t.Fatal("ShowDepth(1) did not fold depth-0 branch")
	}
	s.ShowDepth(items, 2)
	tt.Frame()
	if s.IsFolded("a") || !s.IsFolded("a1") {
		t.Fatalf("ShowDepth(2) folded a=%v a1=%v; want false, true", s.IsFolded("a"), s.IsFolded("a1"))
	}
	s.ShowDepth(items, 0)
	tt.Frame()
	if s.HasFolded() {
		t.Fatal("ShowDepth(0) left folded branches")
	}

	if !strings.HasPrefix(svg, "<svg ") || !strings.Contains(svg, "Alpha-1-a") || !strings.Contains(svg, "<path ") {
		t.Fatalf("unexpected SVG output: %.120s", svg)
	}
}

func TestUnfoldAncestorsHighlightsAndOnNodeKey(t *testing.T) {
	var s State
	items := []Item{
		{ID: "a", Text: "Alpha", Depth: 0},
		{ID: "a1", Text: "Alpha-1", Depth: 1},
		{ID: "a1a", Text: "Alpha-1-a", Depth: 2},
		{ID: "b", Text: "Beta", Depth: 0},
	}
	var gotNode string
	var gotKey ui.Key
	focusID := ui.NewSignal("a")
	highlights := ui.NewSignalFunc(map[string]bool{"a1a": true}, nil)
	tt := ui.NewTester(func() {
		ui.Dynamic(func() {
			View(&s, Item{ID: "r", Text: "Root"}, items, Options{
				Zoom:       1,
				Selected:   "a",
				FocusID:    focusID.Get(),
				Highlights: highlights.Get(),
				FoldLabel:  "Fold", UnfoldLabel: "Unfold",
				OnNodeKey: func(id string, ev ui.KeyEvent) bool {
					gotNode = id
					gotKey = ev.Key
					return ev.Key == ui.KeyTab
				},
			})
		})
	}, 1000, 600)
	tt.Frame()

	s.FoldSubtree(items, "a", true)
	s.SetFolded("a", true)
	tt.Frame()
	if !s.IsFolded("a") || !s.IsFolded("a1") {
		t.Fatal("expected ancestors to be folded")
	}
	s.UnfoldAncestors(items, "a1a")
	tt.Frame()
	if s.IsFolded("a") || s.IsFolded("a1") {
		t.Fatalf("UnfoldAncestors left folded ancestors: a=%v a1=%v", s.IsFolded("a"), s.IsFolded("a1"))
	}
	if _, ok := tt.Find("Alpha-1-a"); !ok {
		t.Fatal("expected unfolded highlighted leaf to be visible")
	}

	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if gotNode != "a" || gotKey != ui.KeyTab {
		t.Fatalf("OnNodeKey got (%q, %v); want (%q, %v)", gotNode, gotKey, "a", ui.KeyTab)
	}
}

// spreadMap lays out a map whose branches are further apart, at a zoom of 3, than a
// small view is long.
func spreadMap(bothSides bool) *State {
	var items []Item
	for i := range 6 {
		items = append(items, Item{ID: fmt.Sprint("b", i), Text: "A branch"})
		for j := range 5 * (i % 3) {
			items = append(items, Item{ID: fmt.Sprint("l", i, "-", j), Text: "A leaf", Depth: 1})
		}
	}
	s := &State{}
	ui.NewTester(func() {
		View(s, Item{ID: "r", Text: "Root"}, items, Options{Zoom: 1, BothSides: bothSides})
	}, 800, 600).Frame()
	return s
}

// around returns a small view at a zoom of 3 with a node in its middle.
func around(s *State, nd node) ui.Rect {
	return ui.Rect{X: (s.ox+nd.x+nd.w/2)*3 - 165, Y: (s.oy+nd.y+nd.h/2)*3 - 165, W: 330, H: 330}
}

// Moving straight toward a node gets there, across whatever gaps are between.
func TestPanReachesEveryNode(t *testing.T) {
	for _, bothSides := range []bool{false, true} {
		s := spreadMap(bothSides)
		for from := range s.nodes {
			for to := range s.nodes {
				v, want := around(s, s.nodes[from]), around(s, s.nodes[to])
				for n := 0; v != want; n++ {
					if n == 1000 {
						t.Fatalf("both sides %v: on the way from node %d to %d the view stays at %v, not %v", bothSides, from, to, v, want)
					}
					dx, dy := v.X-want.X, v.Y-want.Y
					if far := float32(math.Hypot(float64(dx), float64(dy))); far > 40 {
						dx, dy = dx*40/far, dy*40/far
					} else if far < .1 {
						break
					}
					d := s.Pan(v, 3, dx, dy)
					v.X, v.Y = v.X-d.X, v.Y-d.Y
				}
			}
		}
	}
}

// Moving on and on in one direction ends with a part of the map in view.
func TestPanStopsAtTheEndOfTheMap(t *testing.T) {
	for _, bothSides := range []bool{false, true} {
		s := spreadMap(bothSides)
		for from := range s.nodes {
			for turn := range 16 {
				for _, step := range []float64{10, 150} {
					dy, dx := math.Sincos(float64(turn) * math.Pi / 8)
					v := around(s, s.nodes[from])
					for range 400 {
						d := s.Pan(v, 3, float32(dx*step), float32(dy*step))
						v.X, v.Y = v.X-d.X, v.Y-d.Y
					}
					if d := s.Reach(v, 3); math.Hypot(float64(d.X), float64(d.Y)) > 1 {
						t.Fatalf("both sides %v: from node %d in steps of %.0f,%.0f the view gets to %v, %v from the map", bothSides, from, dx*step, dy*step, v, d)
					}
				}
			}
		}
	}
}

// A map that is out of view, as after a change that made it smaller, comes back and
// goes no further away.
func TestPanBringsTheMapBack(t *testing.T) {
	s := spreadMap(false)
	w, h := s.Width*3, s.Height*3
	for _, side := range []ui.Point{{X: -1}, {X: 1}, {Y: -1}, {Y: 1}, {X: -1, Y: -1}, {X: 1, Y: 1}} {
		start := ui.Rect{X: w/2 - 165 + side.X*(w/2+200), Y: h/2 - 165 + side.Y*(h/2+200), W: 330, H: 330}
		for _, dir := range []ui.Point{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}} {
			v := start
			for range 400 {
				d := s.Pan(v, 3, -dir.X*40, -dir.Y*40)
				v.X, v.Y = v.X-d.X, v.Y-d.Y
			}
			if v.X < min(start.X, -330) || v.X > max(start.X, w) || v.Y < min(start.Y, -330) || v.Y > max(start.Y, h) {
				t.Fatalf("a map out of view at %v went further, to %v", start, v)
			}
			if d := s.Pan(start, 3, side.X*40, side.Y*40); d != (ui.Point{X: side.X * 40, Y: side.Y * 40}) {
				t.Fatalf("a map out of view at %v came back by %v only", start, d)
			}
		}
	}
}

// Next to the root there are only lines, which lead up and down to the branches.
func TestPanFollowsLines(t *testing.T) {
	s := spreadMap(false)
	root, last := s.nodes[len(s.nodes)-1], s.nodes[s.nodeIndex["b5"]]
	v := around(s, root)
	v.X = (s.ox+root.x+root.w)*3 - 170
	down := (last.y + last.h/2 - root.y - root.h/2) * 3
	if d := s.Pan(v, 3, 0, -down); math.Abs(float64(d.Y+down)) > .1 {
		t.Fatalf("moved %v along the lines; want %v", d.Y, -down)
	}
}

// Each leaf has its line, as thick as all others, wherever it is between the pixels
// of the display.
func TestLeafLinesAreEven(t *testing.T) {
	items := []Item{{ID: "b", Text: "Branch"}}
	for i := range 20 {
		items = append(items, Item{ID: fmt.Sprint("l", i), Text: fmt.Sprintf("Leaf %02d", i), Depth: 1, Width: 80, Height: 24.05})
	}
	var s State
	tt := ui.NewTester(func() {
		View(&s, Item{ID: "r", Text: "Root"}, items, Options{Zoom: 1})
	}, 600, 700)
	for scale, want := range map[float32]int{1: 1, 1.25: 1, 1.5: 1, 1.75: 1, 2: 2, 3: 3} {
		tt.SetScale(scale)
		tt.Frame()
		img := tt.Image()
		for _, item := range items[1:] {
			r, ok := tt.Find(item.Text)
			if !ok {
				t.Fatalf("%s is not on the map", item.Text)
			}
			// Near its end the line is alone, for the text is shorter.
			x, y, rows := int((r.X+r.W-3)*scale), int((r.Y+r.H)*scale), 0
			paper := img.RGBAAt(x, y+6)
			for dy := -5; dy <= 5; dy++ {
				if img.RGBAAt(x, y+dy) != paper {
					rows++
				}
			}
			if rows != want {
				t.Errorf("at %v the line under %s is %d pixels thick; want %d", scale, item.Text, rows, want)
			}
		}
	}
}

// However large the map is drawn, the lines to its nodes are curves, without corners
// between straight pieces: both edges of a line are where those of its curve are, to
// about a pixel of the display.
func TestConnectorsAreSmooth(t *testing.T) {
	var items []Item
	for i := range 6 {
		items = append(items, Item{ID: fmt.Sprint("b", i), Text: fmt.Sprintf("Branch %d", i)})
		for j := range 5 {
			items = append(items, Item{ID: fmt.Sprint("l", i, "-", j), Text: "Leaf", Depth: 1})
		}
	}
	for _, zoom := range []float64{.5, 1, 3} {
		var s State
		tt := ui.NewTester(func() {
			View(&s, Item{ID: "r", Text: "Root"}, items, Options{Zoom: float32(zoom)})
		}, float32(400*zoom), float32(800*zoom))
		tt.SetScale(2)
		tt.Frame()
		img := tt.Image()
		root, ok := tt.Find("Root")
		if !ok {
			t.Fatal("the root is not on the map")
		}
		for i := range 6 {
			name := fmt.Sprintf("Branch %d", i)
			kid, ok := tt.Find(name)
			if !ok {
				t.Fatalf("%s is not on the map", name)
			}
			x0, y0 := float64(root.X+root.W)*2, float64(root.Y+root.H/2)*2
			w, h := float64(kid.X)*2-x0, float64(kid.Y+kid.H/2)*2-y0
			inside := max(0, 1.75*zoom-1.25)
			// The first half of the line is among the others.
			for u := .6; u < .99; u += .002 {
				v := 1 - u
				x, y := x0+w*(3*v*v*u*.58+3*v*u*u*.42+u*u*u), y0+h*(3*v*u*u+u*u*u)
				dx, dy := w*(3*v*v*.58-6*v*u*.16+3*u*u*.58), h*6*v*u
				nx, ny := -dy/math.Hypot(dx, dy)*inside, dx/math.Hypot(dx, dy)*inside
				if paper := img.RGBAAt(1, 1); img.RGBAAt(int(x+nx), int(y+ny)) == paper || img.RGBAAt(int(x-nx), int(y-ny)) == paper {
					t.Errorf("at a zoom of %v the line to %s is off its curve at %.3f", zoom, name, u)
					break
				}
			}
		}
	}
}

func BenchmarkPanMap(b *testing.B) {
	items := make([]Item, 600)
	for i := range items {
		label := fmt.Sprintf("Node %d", i)
		depth := 1
		if i%12 == 0 {
			depth = 0
		}
		items[i] = Item{ID: label, Text: label, Depth: depth}
	}
	var s State
	scroll := ui.NewSignal(float32(0))
	tt := ui.NewTester(func() {
		ui.DynamicOn(scroll.Get, func(y float32) {
			View(&s, Item{ID: "r", Text: "Root"}, items, Options{LayoutRevision: 1, Viewport: func() ui.Rect { return ui.Rect{X: 70, Y: y, W: 600, H: 460} }, Zoom: 1}).Style(style.Position(style.Absolute), style.Left(-70), style.Top(-y))
		})
	}, 600, 460)
	tt.Frame()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		scroll.Set(float32(5000 + i%120))
		tt.Frame()
	}
}
