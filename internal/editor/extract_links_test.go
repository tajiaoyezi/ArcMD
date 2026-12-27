package editor

import "testing"

// The index finds a link whose text or address has brackets without a partner,
// so the document it is to lists it as a backlink.
func TestIndexedLinksWithUnpairedBrackets(t *testing.T) {
	for source, want := range map[string]struct{ text, label, href string }{
		"[x (](<C%23%20(b.md>) z":             {"x ( z", "x (", "C%23%20(b.md"},
		"[C# \\[v2&#93; 100%](C%23.md) z":     {"C# [v2] 100% z", "C# [v2] 100%", "C%23.md"},
		"[C [v2] 100%](C.md) z":               {"C [v2] 100% z", "C [v2] 100%", "C.md"},
		"[C \\] d](e.md)":                     {"C ] d", "C ] d", "e.md"},
		"[a](one.md) and [b](<two three.md>)": {"a and b", "b", "two three.md"},
	} {
		var label, href string
		var spans [2]int
		text, _, _ := ExtractMarkdownWithLinks(source+"\n", func(start, end int, to string) {
			spans, href = [2]int{start, end}, to
		})
		if spans[1] <= len(text) {
			label = text[spans[0]:spans[1]]
		}
		if text != want.text || label != want.label || href != want.href {
			t.Errorf("%q reads %q with %q to %q, want %+v", source, text, label, href, want)
		}
	}
}
