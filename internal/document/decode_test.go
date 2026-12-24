package document

import (
	"fmt"
	"testing"
)

func TestHeadingNumberingFormatMigration(t *testing.T) {
	const blocks = `"blocks":[{"id":"h","kind":"heading","level":2,"runs":[{"text":"Section"}]}]`
	for _, numbered := range []bool{false, true} {
		field := ""
		if numbered {
			field = `"headingNumbering":true,`
		}
		doc, err := Decode(`{"format":"arcmd","version":11,` + field + blocks + `}`)
		if err != nil {
			t.Fatal(err)
		}
		if doc.Version != CurrentVersion || doc.HeadingNumbering != numbered {
			t.Fatalf("v11 migration: version=%d numbering=%v", doc.Version, doc.HeadingNumbering)
		}
		encoded, err := doc.Encode()
		if err != nil {
			t.Fatal(err)
		}
		again, err := Decode(encoded)
		if err != nil || !SameDocument(doc, again) {
			t.Fatalf("migrated document failed to round-trip: %s, %v", encoded, err)
		}
	}
	if _, err := Decode(`{"format":"arcmd","version":10,"headingNumbering":true,` + blocks + `}`); err == nil {
		t.Fatal("accepted heading numbering in a document that predates it")
	}
}

func TestStructuredCalloutFormatMigration(t *testing.T) {
	const legacy = `{"format":"arcmd","version":19,"blocks":[{"id":"a","kind":"callout","runs":[{"text":"old"}]}]}`
	doc, err := Decode(legacy)
	if err != nil || doc.Version != CurrentVersion || doc.PlainText() != "old" {
		t.Fatalf("legacy callout failed to migrate: %v", err)
	}
	const children = `"children":[{"id":"p","kind":"paragraph"}]`
	for _, raw := range []string{
		`{"format":"arcmd","version":19,"blocks":[{"id":"a","kind":"callout",` + children + `}]}`,
		`{"format":"arcmd","version":20,"blocks":[{"id":"a","kind":"callout","runs":[{"text":"lost"}],` + children + `}]}`,
	} {
		if _, err := Decode(raw); err == nil {
			t.Fatalf("accepted invalid callout %s", raw)
		}
	}
}

func TestBlockquoteFormatMigration(t *testing.T) {
	const structured = `{"id":"q","kind":"blockquote","children":[{"id":"n","kind":"numbered"}]}`
	doc, err := Decode(`{"format":"arcmd","version":12,"blocks":[{"id":"q","kind":"quote","runs":[{"text":"old"}]}]}`)
	if err != nil || doc.Version != CurrentVersion || doc.PlainText() != "old" {
		t.Fatalf("legacy quote failed to migrate: %v", err)
	}
	if _, err := Decode(`{"format":"arcmd","version":12,"blocks":[` + structured + `]}`); err == nil {
		t.Fatal("accepted a structured quote in a document that predates it")
	}
	for _, b := range []string{`{"id":"q","kind":"blockquote"}`, `{"id":"q","kind":"blockquote","runs":[{"text":"lost"}],"children":[{"id":"p","kind":"paragraph"}]}`} {
		if _, err := Decode(fmt.Sprintf(`{"format":"arcmd","version":%d,"blocks":[%s]}`, CurrentVersion, b)); err == nil {
			t.Fatalf("accepted malformed quote %s", b)
		}
	}
}

func TestDecodeRejectsMalformedTableCells(t *testing.T) {
	for version := 1; version <= CurrentVersion; version++ {
		for _, cells := range []string{
			`null`,
			`{"id":"a","kind":"cell"},null`,
			`{"id":"a","kind":"cell","colspan":2},null`,
			`{"id":"a","kind":"paragraph"}`,
			`{"id":"a","kind":"cell","colspan":9223372036854775807}`,
		} {
			t.Run(fmt.Sprintf("v%d/%s", version, cells), func(t *testing.T) {
				text := fmt.Sprintf(`{"format":"arcmd","version":%d,"blocks":[{"id":"table","kind":"table","children":[{"id":"row","kind":"row","children":[%s]}]}]}`, version, cells)
				if _, err := Decode(text); err == nil {
					t.Fatal("accepted a malformed table")
				}
			})
		}
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(`{"format":"arcmd","version":6,"blocks":[{"id":"p","kind":"paragraph"}]}`)
	f.Add(`{"format":"arcmd","version":6,"blocks":[{"id":"t","kind":"table","children":[{"id":"r","kind":"row","children":[null]}]}]}`)
	f.Fuzz(func(t *testing.T, text string) {
		if len(text) > 1<<20 {
			t.Skip("input exceeds the fuzz corpus size limit")
		}
		doc, err := Decode(text)
		if err != nil {
			return
		}
		encoded, err := doc.Encode()
		if err != nil {
			t.Fatal("decoded document cannot be encoded", err)
		}
		again, err := Decode(encoded)
		if err != nil {
			t.Fatal("encoded document cannot be decoded", err)
		}
		if roundTrip, err := again.Encode(); err != nil || roundTrip != encoded {
			t.Fatal("native round trip changed the document", err)
		}
	})
}

func TestDecodeLegacyChapterPreservesBlockID(t *testing.T) {
	doc := New()
	marker := NewBlock("raw", `<!-- arcmd:chapter {"id":"old","level":1,"title":"Section"} -->`)
	doc.Blocks = []*Block{marker, NewBlock("paragraph", "Body")}
	raw, err := doc.Encode()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	b := decoded.Blocks[0]
	if b.Kind != "heading" || b.Level != 1 || b.Text() != "Section" || b.ID != marker.ID {
		t.Fatalf("legacy block after reopening: %+v", b)
	}
}
