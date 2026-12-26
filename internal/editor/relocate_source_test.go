package editor

import (
	"math/rand"
	"slices"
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

// oddParts have links to plan.md and pictures of pic.png beside text that a
// search for addresses can take for something else, and text that only looks
// like a link.
var oddParts = []string{
	"[Plan](plan.md \"The plan\") and <a id=\"x\"></a>",
	"when a<b, it is c", "n<max and [Plan](plan.md 't')", "$a<b$ [Plan](plan.md \"t\")", "$$\na<b\n$$",
	"a single ` backtick", "it's `code` and `[Plan](plan.md)`", "``a ` b`` [Plan](plan.md 't')", "\\` \\[a](plan.md) \\\\[Plan](plan.md)", "\\<b [Plan](plan.md 't')",
	"See [^1], [^2].\n\n[^1]: A note [Plan](plan.md 't')\n[^2]: plan.md", "[^3]: plan.md",
	"- [ ] task [Plan](plan.md)\n- [x] done\n  - inner [Plan](plan.md \"t\")\n\n    more\n- three",
	"1. one\n2. [Plan](plan.md 't')\n   ```js\n   const a = `x`; if (a<b) {}\n   ```\n3. three",
	"```\n[Plan](plan.md)\n```", "    [Plan](plan.md)", "~~~\n` <a href=\"plan.md\">\n~~~",
	"| a | b |\n|---|---|\n| [Plan](plan.md \"t\") | `a\\|b` |\n| ![p](pic.png) | x < y |",
	"![A picture](pic.png \"t\")", "![A picture|300](pic.png)", "![[pic.png]]", "![[pic.png|A picture|300]]",
	"<p align=\"center\">\n<a href=\"plan.md\"><img src='pic.png' width=\"40\"></a>\n</p>",
	"<details>\n<summary>More [Plan](plan.md)</summary>\n\n[Plan](plan.md \"t\")\n\n</details>",
	"<table>\n<caption>All</caption>\n<tr><td rowspan=2>[Plan](plan.md)</td><td><a title=t href='plan.md'>Plan</a></td></tr>\n</table>",
	"<!-- [Plan](plan.md) -->", "<!-- a\n\n[Plan](plan.md) -->", "<!-- [Plan](plan.md)", "<div>\n\n[Plan](plan.md \"t\")\n\n</div>",
	"[Plan]\n\n[plan]: plan.md\n  \"on the next line\"", "[**a** `b`][a b]\n\n[A  B]: <plan.md> (t)", "[unused]: plan.md 't'", "[Plan][no such]",
	"Heading [Plan](plan.md 't')\n=====", "## Heading [Plan](plan.md) ##",
	"<https://a.example/plan.md> [site](https://a.example/plan.md \"t\")", "[![p](pic.png \"p\")](plan.md \"l\") and ![q](pic.png)",
	"a  \nb [Plan](plan.md 't')\\\nc", "<kbd>Ctrl</kbd> [Plan](plan.md 't') H<sub>2</sub>O <mark>a</mark>",
	"> [!TIP]\n> [Plan](plan.md \"t\")\n> - one\n> - two", "> a [Plan](plan.md \"t\")\n> > b [Plan](plan.md)\n>\n> ```\n> c\n> ```",
	"[a [b] c](plan.md) [x\\]y](plan.md \"a \\\"b\\\" c\")", "[Plan](plan.md\n\"t\")", "[Plan]( <plan.md> 'it's' )",
	"![a](pic.png)\n![b](pic.png \"t\")\n[Plan](plan.md)", "&copy; &lt; [Plan](plan.md \"&quot;t&quot;\")", "***", "<br>", "](plan.md) href=plan.md src=\"pic.png\"",
}

func TestRelocateSourceKeepsPictureWithSpaces(t *testing.T) {
	got := RelocateSource("![a](my pic.png \"t\") ![b]( my pic.png )\n", nil, map[string]string{"my pic.png": "old/my pic.png"})
	if want := "![a](<old/my pic.png> \"t\") ![b]( <old/my pic.png> )\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRelocateSourceAmongOddText(t *testing.T) {
	links, images := map[string]string{"plan.md": "old/goal.md"}, map[string]string{"pic.png": "old/photo.png"}
	back := strings.NewReplacer("old/goal.md", "plan.md", "old/photo.png", "pic.png")
	addresses := func(source string) (urls []string) {
		doc := ImportMarkdown(source)
		doc.MapLinks(func(url string) string { urls = append(urls, "link "+url); return url })
		doc.MapImages(func(url string) string { urls = append(urls, "image "+url); return url })
		return urls
	}
	r := rand.New(rand.NewSource(1))
	for n := range len(oddParts) + 3000 {
		source := ""
		if n < len(oddParts) {
			source = oddParts[n]
		} else {
			for i := range 2 + r.Intn(4) {
				if i > 0 {
					source += []string{"\n\n", "\n\n", "\n\n", "\n", " "}[r.Intn(5)]
				}
				source += oddParts[r.Intn(len(oddParts))]
			}
		}
		source += "\n"
		if r.Intn(4) == 0 {
			source = strings.ReplaceAll(source, "\n", "\r\n")
		}
		ed := New(source)
		if r.Intn(2) == 0 {
			ed.RelocateLinks(links)
			ed.RelocateImages(images)
		} else {
			ed.RelocateImages(images)
			ed.RelocateLinks(links)
		}
		got := ExportMarkdown(ed.Doc)
		if back.Replace(got) != source {
			t.Fatalf("document %d is\n%s\nit was\n%s", n, got, source)
		}
		want := addresses(source)
		for i, url := range want {
			kind, url, _ := strings.Cut(url, " ")
			next, ok := links[url]
			if kind == "image" {
				next, ok = images[url]
			}
			if ok {
				want[i] = kind + " " + next
			}
		}
		if now := addresses(got); !slices.Equal(now, want) {
			t.Fatalf("document %d has %q, want %q:\n%s", n, now, want, got)
		}
	}
}

func TestRenameInProseAmongOddText(t *testing.T) {
	parts := []string{
		"* [[Plan]] [site](https://a.example 't')", "a single ` backtick [[Plan]]", "when a<b [[Plan#Goals|p]] <a id=\"x\"></a>", "`[[Plan]]` and [[Plan]]", "~~~\n[[Plan]]\n~~~",
		"<!-- [[Plan]] -->", "<!-- [[Plan]]", "$$\n[[Plan]]\n$$", "$a$ [[Plan]] [b](c.md 't')", "    [[Plan]]", "![[Plan]]", "[[Planned]] [[plan]] [Plan]",
		"<table>\n<caption>All</caption>\n<tr><td rowspan=2>[[Plan]]</td><td>a</td></tr>\n</table>", "| a | b |\n|:-:|---|\n| [[Plan\\|p]] | [[Plan]] `a\\|b` |",
	}
	rename := func(s string) string { s, _ = wiki.Rename(s, "Plan", "Goal"); return s }
	prose := func(source string, change func(string) string) (texts []string) {
		ImportMarkdown(source).MapProse(func(text string) string { texts = append(texts, change(text)); return text })
		return texts
	}
	same := func(s string) string { return s }
	r := rand.New(rand.NewSource(1))
	for n := range len(parts) + 1000 {
		source := parts[n%len(parts)]
		for i := 0; n >= len(parts) && i < 1+r.Intn(4); i++ {
			source += []string{"\n\n", "\n\n", "\n", " "}[r.Intn(4)] + parts[r.Intn(len(parts))]
		}
		source += "\n"
		ed := New(source)
		ed.RenameInProse(rename)
		got := ExportMarkdown(ed.Doc)
		if !strings.EqualFold(strings.ReplaceAll(got, "[[Goal", "[[Plan"), source) {
			t.Fatalf("document %d is\n%s\nit was\n%s", n, got, source)
		}
		if now, want := prose(got, same), prose(source, rename); !slices.Equal(now, want) {
			t.Fatalf("document %d has %q, want %q:\n%s", n, now, want, got)
		}
	}
}
