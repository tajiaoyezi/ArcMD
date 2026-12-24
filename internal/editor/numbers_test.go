package editor

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
)

// openCompared lays out the page that compares two versions, as it opens.
func openCompared(old, new string) *Editor {
	c := compareMarkdown(old, new)
	e := FromOwnedDocument(c.Doc)
	e.SetReadOnly(true)
	e.ContentHeight(Options{Theme: ui.LightTheme(), Changes: c.Changes}, 900)
	return e
}

// numbered are the headings and list items of e with their numbers.
func numbered(e *Editor) (out []string) {
	for _, r := range e.rows {
		b := r.leaf.Block
		if n := e.layoutInputs.headingNumbers[b.ID]; n != "" {
			out = append(out, n+" "+b.Text())
		}
		if b.Kind == "numbered" {
			out = append(out, e.numberedMarkerLabel(r)+" "+b.Text())
		}
	}
	return out
}

func TestComparedPageHasTheNumbersOfItsVersions(t *testing.T) {
	const on = "---\narcmd-heading-numbering: true\narcmd-list-numbering: true\n---\n"
	page := func(gone, last string) string {
		var b strings.Builder
		b.WriteString(on + "# 手册\n\n")
		for i := 1; i <= 5; i++ {
			fmt.Fprintf(&b, "## 第 %d 章\n\n这一章的第一段。\n\n这一章的第二段。\n\n这一章的第三段。\n\n", i)
			if i == 3 {
				b.WriteString(gone)
			}
		}
		b.WriteString("## 步骤\n\n1. 准备\n")
		for i := 1; i <= 6; i++ {
			fmt.Fprintf(&b, "   1. 第 %d 项\n", i)
		}
		return b.String() + "   1. " + last + "\n\n结束。\n"
	}
	e := openCompared(page("## 旧章\n\n只有一段。\n\n", "归档"), page("", "归档并上锁"))
	want := []string{"3 第 3 章", "4 旧章", "6 步骤", "1. 准备", "1.6 第 6 项", "1.7 归档并上锁"}
	if got := numbered(e); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}

	var before, notes strings.Builder
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&before, "第 %d 段正文[^n%d]。\n\n", i, i)
		fmt.Fprintf(&notes, "[^n%d]: 脚注 %d\n\n", i, i)
	}
	text := before.String() + notes.String()
	e = openCompared(text, strings.Replace(text, "第 6 段正文", "第 6 段文字", 1))
	for i := range 8 {
		if n := e.notes[fmt.Sprintf("n%d", i+1)].number; n != i+1 {
			t.Fatalf("footnote %d has the number %d", i+1, n)
		}
	}
	if e.Doc.HasKind("footnote") {
		t.Fatal("the footnotes show")
	}
	i := slices.IndexFunc(e.rows, func(r row) bool { return strings.Contains(r.leaf.Block.Text(), "第 6 段") })
	r := e.rows[i]
	if len(r.layout.objects) == 0 {
		t.Fatal("the reference shows as it is written")
	}
	e.Caret = r.leaf.Start + document.Len(r.leaf.Block.Text()) - 2
	if at := e.Caret; e.FollowFootnote() || e.Caret != at {
		t.Fatal("went to a footnote that is not on the page")
	}
}

func TestOutlineOfAComparedPageHasTheNewTitles(t *testing.T) {
	e := openCompared("# 方案\n\n## 旧的标题\n\n一。\n\n## 风险和应对 $x^2$\n\n二。\n", "# 方案\n\n## 新的标题\n\n一。\n\n## 风险和应对 $x^3$\n\n二。\n")
	var got []string
	for _, item := range e.outline {
		got = append(got, item.text)
	}
	if want := []string{"方案", "新的标题", "风险和应对 $x^3$"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if m := e.outlineMathRow(e.outline[2], 400); m == nil || len(m.objects) != 1 {
		t.Fatalf("the formula of the title: %+v", m)
	}
}
