package editor

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/wiki"
)

// The parts name plan.md and pic.png, which get other names. Nothing else in
// them may change, also what the document has no place for.
var relocatedParts = []string{
	"[Plan](plan.md \"The plan\") and [site](https://a.example/plan.md 'Its title') <a id=\"top\"></a>",
	"A [b [c]](<plan.md>) d, `[Plan](plan.md)` and \\[Plan](plan.md) with <ruby>漢<rt>かん</rt></ruby> [Plan](plan.md#Goals)",
	"![A picture](pic.png \"Its title\") in a [![line](pic.png)](plan.md) of text",
	"[Plan][1], [the plan] and [Plan]( plan.md )\n\n[1]: plan.md \"The plan\"\n[the plan]: <plan.md>",
	"* one [Plan](plan.md 'p')\n* two\n\n  ```md\n  [Plan](plan.md)\n  ```\n* three",
	"~~~md\n[Plan](plan.md)\n~~~",
	"Code:\n\n    [Plan](plan.md)",
	"<table>\n<caption>All plans</caption>\n<tr><td><a class=x href='plan.md'>Plan</a></td><td><ul><li>1</li><li>2</li></ul></td></tr>\n</table>",
	"| a | b |\n|:-:|---|\n| [Plan](plan.md \"p\") | x \\| y |",
	"> [!NOTE]\n> Look at [Plan](plan.md \"p\")",
	"<!-- [Plan](plan.md) -->",
	"Title\n=====",
	"$$\nx](plan.md)\n$$",
	"<img src=\"pic.png\" alt=\"a\" title=\"t\" width=\"40\">",
}

func TestRelocateSourceChangesOnlyAddresses(t *testing.T) {
	links, images := map[string]string{"plan.md": "old/plan%202.md", "plan.md#Goals": "old/plan%202.md#Goals"}, map[string]string{"pic.png": "../pic (1).png"}
	keep := strings.NewReplacer("`[Plan](plan.md)`", "\x01", "\\[Plan](plan.md)", "\x02", "```md\n  [Plan](plan.md)", "\x03", "~~~md\n[Plan](plan.md)", "\x04", "    [Plan](plan.md)", "\x05", "<!-- [Plan](plan.md) -->", "\x06", "x](plan.md)", "\x07", "example/plan.md", "\x0e")
	back := strings.NewReplacer("\x01", "`[Plan](plan.md)`", "\x02", "\\[Plan](plan.md)", "\x03", "```md\n  [Plan](plan.md)", "\x04", "~~~md\n[Plan](plan.md)", "\x05", "    [Plan](plan.md)", "\x06", "<!-- [Plan](plan.md) -->", "\x07", "x](plan.md)", "\x0e", "example/plan.md")
	relocated := func(part string) string {
		part = strings.NewReplacer("plan.md", "old/plan%202.md", "](pic.png", "](<../pic (1).png>", "\"pic.png\"", "\"../pic (1).png\"").Replace(keep.Replace(part))
		return back.Replace(part)
	}
	r := rand.New(rand.NewSource(1))
	for n := range len(relocatedParts) + 300 {
		var parts, want []string
		if n < len(relocatedParts) {
			parts = relocatedParts[n : n+1]
		} else {
			for range 1 + r.Intn(5) {
				parts = append(parts, relocatedParts[r.Intn(len(relocatedParts))])
			}
		}
		for _, part := range parts {
			want = append(want, relocated(part))
		}
		front, end := "", "\n"
		if r.Intn(2) == 0 {
			front = "---\nurl: plan.md\n---\n\n"
		}
		source, now := front+strings.Join(parts, "\n\n")+end, front+strings.Join(want, "\n\n")+end
		if r.Intn(3) == 0 {
			source, now = strings.ReplaceAll(source, "\n", "\r\n"), strings.ReplaceAll(now, "\n", "\r\n")
		}
		ed := New(source)
		ed.RelocateLinks(links)
		ed.RelocateImages(images)
		if got := ExportMarkdown(ed.Doc); got != now {
			t.Fatalf("document %d is\n%s\nwant\n%s\nit was\n%s", n, got, now, source)
		}
	}
}

func TestRenameInProseKeepsTheRest(t *testing.T) {
	source := "* [[Plan]], [site](https://a.example \"Its title\")\n* `[[Plan]]`\n\n<ruby>漢<rt>かん</rt></ruby> [[Plan|p]]\n\n~~~\n[[Plan]]\n~~~\n"
	ed := New(source)
	rename := func(s string) string { s, _ = wiki.Rename(s, "Plan", "Goal"); return s }
	if !ed.RenameInProse(rename) {
		t.Fatal("nothing changed")
	}
	want := "* [[Goal]], [site](https://a.example \"Its title\")\n* `[[Plan]]`\n\n<ruby>漢<rt>かん</rt></ruby> [[Goal|p]]\n\n~~~\n[[Plan]]\n~~~\n"
	if got := ExportMarkdown(ed.Doc); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	ed.Engine.Undo()
	if got := ExportMarkdown(ed.Doc); got != source {
		t.Errorf("after an undo it is\n%s", got)
	}
	ed.Engine.Redo()
	if got := ExportMarkdown(ed.Doc); got != want {
		t.Errorf("after a redo it is\n%s", got)
	}
}
