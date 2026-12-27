package wiki

import "testing"

func TestResolvePaths(t *testing.T) {
	pages := []Page{
		{"other", "X/Report.md", "Report"},
		{"home", "Team/B/Report.md", "Report"},
		{"home", "B/Report.md", "Report"},
		{"home", "A/Report.md", "Report"},
		{"home", "A/Report.arcmd", "Report"},
		{"home", "Report.md", "Report"},
	}
	for _, tc := range []struct {
		source, target string
		want           int
	}{
		{"home", "Report", 4}, {"other", "Report", 0}, {"third", "Report", 0},
		{"home", "B/Report", 1}, {"home", "/B/Report", 2}, {"home", "../B/Report.md", 2},
		{"home", "/Report", 5}, {"home", "//other/X/Report", 0}, {"home", "/A/Report.md", 3},
		{"home", "X/Report", -1}, {"home", "../../B/Report", -1}, {"home", "//missing/A/Report", -1},
	} {
		got, ok := Resolve(pages, tc.source, "Team/Source.md", tc.target)
		if ok != (tc.want >= 0) || ok && got != pages[tc.want] {
			t.Errorf("%s from %s: %+v (%v)", tc.target, tc.source, got, ok)
		}
	}
	for _, p := range pages {
		target := p.Reference(pages, "home", "Team/Source.md")
		if got, ok := Resolve(pages, "home", "Team/Source.md", target); !ok || got != p {
			t.Errorf("%+v -> %q -> %+v", p, target, got)
		}
	}
}

func TestSameWhateverTheEncodingOfAccents(t *testing.T) {
	const composed, decomposed = "Caf\u00e9 \u304c", "cafe\u0301 \u304b\u3099"
	if !Same(composed, decomposed) || Key(composed) != Key(decomposed) {
		t.Error("two encodings of one name are two names")
	}
	if Same("café", "cafe") {
		t.Error("an accent makes no difference")
	}
	c := Catalog{}
	c.Add(Page{Space: "s", Path: decomposed + ".md", Title: decomposed})
	if p, ok := c.Resolve("s", "a.md", composed); !ok || p.Title != decomposed {
		t.Errorf("Resolve = %v, %v", p, ok)
	}
}
