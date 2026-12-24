package editor

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestStickyLinks(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		for i, want := range []string{"https://example.org", "Example", "example"} {
			e, tt := newTester("| [LinkExample](https://example.org) | [[Example]] | #example |\n|---|---|---|\n" + strings.Repeat("| [Other](https://other.org) | [[Other]] | #other |\n", 100))
			var got []string
			open := func(s string) { got = append(got, s) }
			changeOptions(e, func(o *Options) { o.OpenLink = open; o.OpenWiki = open; o.OpenTag = open })
			focus(e, tt)
			d, _ := e.tableDecoration(e.Doc.Blocks[0].ID)
			y := (d.rows[0] + d.rows[1]) / 2
			if pinned {
				e.Scroll.SetY(d.rows[40] - 300)
				tt.Frame()
				top, h := e.stickyTableTop(d)
				if h == 0 {
					t.Fatal("not pinned")
				}
				y = top + h/2
			}
			before := e.Scroll.Y()
			b, _ := tt.Find("文档")
			p := ui.Point{X: b.X + d.cols[i] + 35, Y: b.Y + y}
			tt.HoldModifiers(ui.Cmd)
			tt.MoveTo(p)
			tt.Frame()
			tt.ClickAt(p)
			tt.HoldModifiers(0)
			tt.Advance(time.Second)
			t.Logf("pinned=%t want=%s got=%q scroll=%v->%v", pinned, want, got, before, e.Scroll.Y())
			if len(got) != 1 || got[0] != want || e.Scroll.Y() != before {
				t.Fail()
			}
		}
	}
}
func TestStickyLinkHover(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		e, tt := newTester("| [[Example]] | B |\n|---|---|\n" + strings.Repeat("| [[Other]] | b |\n", 100))
		changeOptions(e, func(o *Options) {
			o.PreviewWiki = func(s string) WikiPreview { return WikiPreview{Title: s, Text: "sample"} }
		})
		focus(e, tt)
		d, _ := e.tableDecoration(e.Doc.Blocks[0].ID)
		y := (d.rows[0] + d.rows[1]) / 2
		if pinned {
			e.Scroll.SetY(d.rows[40] - 300)
			tt.Frame()
			top, h := e.stickyTableTop(d)
			y = top + h/2
		}
		b, _ := tt.Find("文档")
		tt.MoveTo(ui.Point{X: b.X + d.cols[0] + 35, Y: b.Y + y})
		tt.Frame()
		tt.Advance(time.Second)
		t.Logf("pinned=%v open=%v title=%q y=%v anchor=%v", pinned, e.wikiHover.open, e.wikiHover.preview.Title, y, e.wikiHover.at)
		if !e.wikiHover.open || e.wikiHover.preview.Title != "Example" {
			t.Fail()
		}
	}
}

func TestStickyLinkTargets(t *testing.T) {
	for _, source := range []string{"[[Example\\|Alias]]", "[[Example#Heading]]"} {
		for _, pinned := range []bool{false, true} {
			e, tt := newTester("| " + source + " | B |\n|---|---|\n" + strings.Repeat("| [[Other]] | b |\n", 100))
			var got []string
			changeOptions(e, func(o *Options) { o.OpenWiki = func(s string) { got = append(got, s) } })
			focus(e, tt)
			d, _ := e.tableDecoration(e.Doc.Blocks[0].ID)
			y := (d.rows[0] + d.rows[1]) / 2
			if pinned {
				e.Scroll.SetY(d.rows[40] - 300)
				tt.Frame()
				top, h := e.stickyTableTop(d)
				y = top + h/2
			}
			b, _ := tt.Find("文档")
			tt.HoldModifiers(ui.Cmd)
			tt.ClickAt(ui.Point{X: b.X + d.cols[0] + 35, Y: b.Y + y})
			tt.HoldModifiers(0)
			tt.Frame()
			if len(got) != 1 || got[0] != "Example" {
				t.Errorf("%s pinned=%v text=%q opened %q", source, pinned, e.Doc.Blocks[0].Children[0].Children[0].Text(), got)
			}
		}
	}
}

func TestStickyObjects(t *testing.T) {
	for _, kind := range []string{"image", "openImage", "math"} {
		for _, pinned := range []bool{false, true} {
			source := "$x^2$"
			if kind != "math" {
				source = "[![Badge](badge.svg)](https://example.org)"
			}
			e, tt := newTester("| A | " + source + " |\n|---|---|\n" + strings.Repeat("| a | b |\n", 100))
			var opened []string
			svg := ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="84" height="24"><rect width="84" height="24"/></svg>`))
			changeOptions(e, func(o *Options) {
				o.LoadImage = func(string) ImageResource { return ImageResource{SVG: svg, Width: 84, Height: 24} }
				o.OpenLink = func(s string) { opened = append(opened, s) }
			})
			focus(e, tt)
			tab := e.Doc.Blocks[0]
			d, _ := e.tableDecoration(tab.ID)
			l, _ := e.Engine.LeafByID(tab.Children[0].Children[1].ID)
			r := e.rowAt(l.Start)
			if len(r.layout.objects) == 0 {
				t.Fatalf("%s not laid out", kind)
			}
			obj := r.layout.objects[0].rect
			x, y := r.x+obj.X+obj.W/2, r.y+obj.Y+obj.H/2
			if pinned {
				e.Scroll.SetY(d.rows[40] - 300)
				tt.Frame()
				top, h := e.stickyTableTop(d)
				if h == 0 {
					t.Fatal("not pinned")
				}
				y += top - d.rows[0]
			}
			scroll := e.Scroll.Y()
			b, _ := tt.Find("文档")
			if kind == "openImage" {
				tt.HoldModifiers(ui.Cmd)
			}
			tt.ClickAt(ui.Point{X: b.X + x, Y: b.Y + y})
			tt.HoldModifiers(0)
			tt.Advance(time.Second)
			if kind == "image" && (!e.linkOpen || !e.linkImage || e.linkURL != "https://example.org" || len(opened) != 0) {
				t.Errorf("pinned=%v image editor=%v url=%q", pinned, e.linkImage, e.linkURL)
			}
			if kind == "openImage" && (len(opened) != 1 || opened[0] != "https://example.org") {
				t.Errorf("pinned=%v opened=%q link editor=%v", pinned, opened, e.linkOpen)
			}
			if kind == "math" && (e.inlineEditing == "" || e.Engine.LeafAt(e.Caret).Block.ID != l.Block.ID) {
				t.Errorf("pinned=%v math editor=%q", pinned, e.inlineEditing)
			}
			if scroll != e.Scroll.Y() {
				t.Errorf("%s scrolled %v -> %v", kind, scroll, e.Scroll.Y())
			}
		}
	}
}

func TestStickyScrollWithLinkEditor(t *testing.T) {
	e, tt := newTester("| [LinkExample](https://example.org) | B |\n|---|---|\n" + strings.Repeat("| [Other](https://other.org) | b |\n", 100))
	var opened string
	changeOptions(e, func(o *Options) { o.OpenLink = func(url string) { opened = url } })
	focus(e, tt)
	tab := e.Doc.Blocks[0]
	d, _ := e.tableDecoration(tab.ID)
	e.Scroll.SetY(d.rows[40] - 300)
	tt.Frame()
	top, h := e.stickyTableTop(d)
	b, _ := tt.Find("文档")
	p := ui.Point{X: b.X + d.cols[0] + 35, Y: b.Y + top + h/2}
	before := e.Scroll.Y()
	tt.ClickAt(p)
	tt.Frame()
	if opened != "https://example.org" || e.linkOpen || e.Scroll.Y() != before {
		t.Fatalf("pinned link opened %q, editing=%v, scroll=%v", opened, e.linkOpen, e.Scroll.Y())
	}
	tt.MoveTo(p)
	tt.Advance(450 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("编辑链接"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !e.linkOpen || e.linkURL != "https://example.org" || e.Scroll.Y() != before {
		t.Fatalf("wrong pinned link editor: open=%v URL=%q scroll=%v", e.linkOpen, e.linkURL, e.Scroll.Y())
	}
	y := d.rows[60] - 300
	e.Scroll.SetY(y)
	tt.Advance(time.Second)
	if e.Scroll.Y() != y || e.linkOpen && e.linkURL != "https://example.org" {
		t.Fatal("scroll changed link target or jumped")
	}
	e.Engine.SetTableHeader(tab.ID, false)
	e.sync()
	tt.Advance(time.Second)
	d, _ = e.tableDecoration(tab.ID)
	_, h = e.stickyTableTop(d)
	if h != 0 || e.Scroll.Y() != y || e.Doc.Blocks[0].Children[0].Children[0].Runs[0].Style.Link != "https://example.org" {
		t.Fatal("stale header, scroll jump or lost link")
	}
	if e.linkOpen {
		tt.Key(0, ui.KeyEscape)
		tt.Advance(time.Second)
	}
	if e.linkOpen {
		t.Fatal("link editor did not dismiss")
	}
}
