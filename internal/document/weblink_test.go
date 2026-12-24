package document

import (
	"strings"
	"testing"
)

func TestWebLinkFileVersions(t *testing.T) {
	d := New()
	d.Blocks[0].Runs = []Run{{Text: "label", Style: Style{Link: "https://example.org"}}}
	legacy, err := d.EncodeFile()
	if err != nil || strings.Contains(legacy, `"web"`) || !strings.Contains(legacy, `"version": 15`) {
		t.Fatal(legacy, err)
	}
	d, err = Decode(legacy)
	if err != nil {
		t.Fatal(err)
	}
	d.Blocks[0].Runs[0].Style.Web = LinkDisplay{Card: true, Summary: "text"}.WebLink()
	saved, err := d.EncodeFile()
	if err != nil || !strings.Contains(saved, `"version": 21`) {
		t.Fatal(saved, err)
	}
	again, err := Decode(saved)
	if err != nil || !SameDocument(d, again) {
		t.Fatal(saved, err)
	}
	for _, header := range []string{`"version": 19`, `"version": 20`} {
		if _, err := Decode(strings.Replace(saved, `"version": 21`, header, 1)); err == nil {
			t.Fatalf("card accepted with %s", header)
		}
	}

	again.Blocks[0].Runs[0].Style.Web = WebLink{}
	if saved, err := again.EncodeFile(); err != nil || saved != legacy {
		t.Fatal("removed card requires newer version", err, saved)
	}
	d.Blocks[0].Runs[0].Style.Link = ""
	if err := d.Validate(); err == nil {
		t.Fatal("accepted card without link")
	}
}

func TestWebLinkInStructuredCalloutFileVersion(t *testing.T) {
	d := New()
	paragraph := d.Blocks[0]
	d.Blocks = []*Block{{ID: NewID(), Kind: "callout", Children: d.Blocks}}
	const url = "https://example.org"
	paragraph.Runs = []Run{{Text: url, Style: Style{Link: url}}}

	// Removing the last saved label must restore the callout's v20 header.
	for _, label := range []string{"", "Example", ""} {
		paragraph.Runs[0].Style.Web = LinkDisplay{Label: label}.WebLink()
		want := `"version": 20`
		if label != "" {
			want = `"version": 21`
		}
		saved, err := d.EncodeFile()
		if err != nil || !strings.Contains(saved, want) {
			t.Fatalf("want %s for label %q, got %s, %v", want, label, saved, err)
		}
		again, err := Decode(saved)
		if err != nil || !SameDocument(d, again) {
			t.Fatalf("callout failed to round-trip: %s, %v", saved, err)
		}
	}
}
