package docx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/document"
	"golang.org/x/image/bmp"
)

// xmlNode is a lightweight DOM tree built by encoding/xml for strict structural OOXML assertions.
type xmlNode struct {
	Name     xml.Name
	Attrs    []xml.Attr
	Children []*xmlNode
	Text     string
}

func (n *xmlNode) attr(space, local string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Name.Local == local && (space == "" || a.Name.Space == space) {
			return a.Value, true
		}
	}
	return "", false
}

func (n *xmlNode) findChildren(space, local string) []*xmlNode {
	var out []*xmlNode
	for _, c := range n.Children {
		if c.Name.Local == local && (space == "" || c.Name.Space == space) {
			out = append(out, c)
		}
	}
	return out
}

func (n *xmlNode) walk(fn func(*xmlNode)) {
	fn(n)
	for _, c := range n.Children {
		c.walk(fn)
	}
}

func parseXMLTree(data []byte) (*xmlNode, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	var stack []*xmlNode
	var root *xmlNode
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			node := &xmlNode{
				Name:  t.Name,
				Attrs: append([]xml.Attr(nil), t.Attr...),
			}
			if len(stack) == 0 {
				root = node
			} else {
				parent := stack[len(stack)-1]
				parent.Children = append(parent.Children, node)
			}
			stack = append(stack, node)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, fmt.Errorf("unexpected end element %v", t.Name)
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].Text += string(t)
			}
		}
	}
	if len(stack) != 0 {
		return nil, fmt.Errorf("unclosed XML elements: %d", len(stack))
	}
	if root == nil {
		return nil, errors.New("empty XML document")
	}
	return root, nil
}

// Strict ECMA-376 CT_RPr child element rank table for order validation.
var rPrOrderRank = map[string]int{
	"rStyle":    10,
	"rFonts":    20,
	"b":         30,
	"bCs":       31,
	"i":         40,
	"iCs":       41,
	"caps":      50,
	"smallCaps": 51,
	"strike":    60,
	"dstrike":   61,
	"noProof":   70,
	"color":     80,
	"spacing":   90,
	"sz":        100,
	"szCs":      101,
	"highlight": 110,
	"u":         120,
	"bdr":       130,
	"shd":       140,
	"vertAlign": 150,
	"em":        160,
	"lang":      170,
}

// Strict ECMA-376 CT_PPr child element rank table for order validation.
var pPrOrderRank = map[string]int{
	"pStyle":       10,
	"keepNext":     20,
	"keepLines":    21,
	"widowControl": 30,
	"numPr":        40,
	"pBdr":         50,
	"shd":          60,
	"tabs":         70,
	"spacing":      80,
	"ind":          90,
	"jc":           100,
	"outlineLvl":   110,
	"rPr":          120,
}

// validateDOCXArchive performs a comprehensive OPC + WordprocessingML structural
// audit on an in-memory .docx ZIP archive.
func validateDOCXArchive(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("zip.NewReader failed: %v", err)
	}

	files := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		if _, dup := files[f.Name]; dup {
			t.Fatalf("duplicate ZIP entry: %s", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		raw, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", f.Name, err)
		}
		files[f.Name] = raw
	}

	required := []string{
		"[Content_Types].xml",
		"_rels/.rels",
		"docProps/core.xml",
		"docProps/app.xml",
		"word/document.xml",
		"word/_rels/document.xml.rels",
		"word/styles.xml",
		"word/numbering.xml",
		"word/settings.xml",
		"word/fontTable.xml",
	}
	for _, req := range required {
		if _, ok := files[req]; !ok {
			t.Fatalf("missing required OOXML entry %s", req)
		}
	}

	// 1. Parse and validate well-formedness & legal XML 1.0 characters in EVERY XML/.rels entry.
	trees := make(map[string]*xmlNode)
	for name, raw := range files {
		if strings.HasSuffix(name, ".xml") || strings.HasSuffix(name, ".rels") {
			for idx, r := range string(raw) {
				if isIllegalXMLRune(r) {
					t.Fatalf("entry %s contains illegal XML 1.0 rune U+%04X at byte %d", name, r, idx)
				}
				if r == '\ufffc' {
					t.Fatalf("entry %s leaked InlineImagePlaceholder U+FFFC at byte %d", name, idx)
				}
			}
			tree, err := parseXMLTree(raw)
			if err != nil {
				t.Fatalf("XML parse error in %s: %v\n%s", name, err, string(raw))
			}
			trees[name] = tree
		}
	}

	// 2. Validate [Content_Types].xml coverage (every Override exists; every ZIP entry covered).
	ctRoot := trees["[Content_Types].xml"]
	defaultExts := make(map[string]string)
	overrideParts := make(map[string]string)
	for _, ch := range ctRoot.Children {
		switch ch.Name.Local {
		case "Default":
			ext, _ := ch.attr("", "Extension")
			ct, _ := ch.attr("", "ContentType")
			if ext == "" || ct == "" {
				t.Fatalf("invalid Default in [Content_Types].xml")
			}
			defaultExts[strings.ToLower(ext)] = ct
		case "Override":
			pn, _ := ch.attr("", "PartName")
			ct, _ := ch.attr("", "ContentType")
			if !strings.HasPrefix(pn, "/") || ct == "" {
				t.Fatalf("invalid Override PartName=%q ContentType=%q", pn, ct)
			}
			zipKey := strings.TrimPrefix(pn, "/")
			if _, exists := files[zipKey]; !exists {
				t.Fatalf("[Content_Types].xml Override %s points to missing ZIP entry %s", pn, zipKey)
			}
			overrideParts[zipKey] = ct
		}
	}
	for name := range files {
		if name == "[Content_Types].xml" {
			continue
		}
		if _, ok := overrideParts[name]; ok {
			continue
		}
		ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
		if _, ok := defaultExts[ext]; !ok {
			t.Fatalf("ZIP entry %s (ext %q) is not covered by [Content_Types].xml", name, ext)
		}
	}

	// 3. Validate all .rels files and build ID lookup maps.
	parseRelsFor := func(relsPath, baseDir string) map[string]relEntry {
		root, ok := trees[relsPath]
		if !ok {
			t.Fatalf("missing rels file %s", relsPath)
		}
		byID := make(map[string]relEntry)
		for _, ch := range root.Children {
			if ch.Name.Local != "Relationship" {
				continue
			}
			id, _ := ch.attr("", "Id")
			typ, _ := ch.attr("", "Type")
			target, _ := ch.attr("", "Target")
			mode, _ := ch.attr("", "TargetMode")
			if id == "" || typ == "" || target == "" {
				t.Fatalf("incomplete Relationship in %s", relsPath)
			}
			if _, dup := byID[id]; dup {
				t.Fatalf("duplicate Relationship Id %q in %s", id, relsPath)
			}
			byID[id] = relEntry{id: id, relType: typ, target: target, targetMode: mode}
			if mode != "External" {
				resolved := target
				if baseDir != "" {
					resolved = path.Clean(baseDir + "/" + target)
				} else {
					resolved = path.Clean(target)
				}
				if _, exists := files[resolved]; !exists {
					t.Fatalf("dangling Relationship %s -> %s (resolved %s) in %s", id, target, resolved, relsPath)
				}
			}
		}
		return byID
	}

	_ = parseRelsFor("_rels/.rels", "")
	docRels := parseRelsFor("word/_rels/document.xml.rels", "word")
	var fnRels map[string]relEntry
	if _, hasFN := files["word/footnotes.xml"]; hasFN {
		if _, hasFNRels := files["word/_rels/footnotes.xml.rels"]; !hasFNRels {
			t.Fatalf("word/footnotes.xml present without word/_rels/footnotes.xml.rels")
		}
		fnRels = parseRelsFor("word/_rels/footnotes.xml.rels", "word")
	}

	// 4. Validate WordprocessingML trees (document.xml, footnotes.xml, styles.xml, footer1.xml).
	docPrIDs := make(map[int]string)
	bookmarkStarts := make(map[string]string)
	bookmarkEnds := make(map[string]bool)
	bookmarkNames := make(map[string]bool)
	var referencedFootnoteIDs []string

	validateWordPart := func(partName string, root *xmlNode, partRels map[string]relEntry) {
		root.walk(func(n *xmlNode) {
			// Check relationship references (r:id, r:embed)
			for _, attrName := range []string{"id", "embed"} {
				if rID, ok := n.attr(nsR, attrName); ok {
					if partRels == nil {
						t.Fatalf("%s has r:%s=%q on <%s> without .rels table", partName, attrName, rID, n.Name.Local)
					}
					if _, exists := partRels[rID]; !exists {
						t.Fatalf("%s references missing r:%s=%q on <%s>", partName, attrName, rID, n.Name.Local)
					}
				}
			}

			// Check <w:t> xml:space="preserve" and absence of raw tabs/newlines inside <w:t>
			if n.Name.Space == nsW && n.Name.Local == "t" {
				if strings.ContainsAny(n.Text, "\r\n\t") {
					t.Fatalf("%s has raw control whitespace inside <w:t>: %q", partName, n.Text)
				}
				if needsPreserveSpace(n.Text) {
					sp, _ := n.attr("http://www.w3.org/XML/1998/namespace", "space")
					if sp != "preserve" {
						t.Fatalf("%s has <w:t>%q</w:t> without xml:space=\"preserve\"", partName, n.Text)
					}
				}
			}

			// Check <w:rPr> XSD element ordering and strike/dstrike mutual exclusion
			if n.Name.Space == nsW && n.Name.Local == "rPr" {
				lastRank := 0
				hasStrike, hasDStrike := false, false
				for _, ch := range n.Children {
					if rank, ok := rPrOrderRank[ch.Name.Local]; ok {
						if rank < lastRank {
							t.Fatalf("%s <w:rPr> out-of-order child <%s> (rank %d after %d)", partName, ch.Name.Local, rank, lastRank)
						}
						lastRank = rank
					}
					if ch.Name.Local == "strike" {
						hasStrike = true
					}
					if ch.Name.Local == "dstrike" {
						hasDStrike = true
					}
				}
				if hasStrike && hasDStrike {
					t.Fatalf("%s <w:rPr> has both <w:strike/> and <w:dstrike/>", partName)
				}
			}

			// Check <w:pPr> XSD element ordering
			if n.Name.Space == nsW && n.Name.Local == "pPr" {
				lastRank := 0
				for _, ch := range n.Children {
					if rank, ok := pPrOrderRank[ch.Name.Local]; ok {
						if rank < lastRank {
							t.Fatalf("%s <w:pPr> out-of-order child <%s> (rank %d after %d)", partName, ch.Name.Local, rank, lastRank)
						}
						lastRank = rank
					}
				}
			}

			// Check <wp:docPr> positive unique ID
			if n.Name.Space == nsWP && n.Name.Local == "docPr" {
				idStr, _ := n.attr("", "id")
				idVal, err := strconv.Atoi(idStr)
				if err != nil || idVal < 1 {
					t.Fatalf("%s invalid wp:docPr id=%q", partName, idStr)
				}
				if prev, dup := docPrIDs[idVal]; dup {
					t.Fatalf("duplicate wp:docPr id=%d in %s and %s", idVal, prev, partName)
				}
				docPrIDs[idVal] = partName
			}

			// Check bookmarks in document.xml
			if partName == "word/document.xml" && n.Name.Space == nsW {
				switch n.Name.Local {
				case "bookmarkStart":
					id, _ := n.attr(nsW, "id")
					name, _ := n.attr(nsW, "name")
					if id == "" || name == "" {
						t.Fatalf("bookmarkStart missing id or name")
					}
					if _, dup := bookmarkStarts[id]; dup {
						t.Fatalf("duplicate bookmarkStart w:id=%q", id)
					}
					if bookmarkNames[name] {
						t.Fatalf("duplicate bookmarkStart w:name=%q", name)
					}
					bookmarkStarts[id] = name
					bookmarkNames[name] = true
				case "bookmarkEnd":
					id, _ := n.attr(nsW, "id")
					bookmarkEnds[id] = true
				case "footnoteReference":
					id, _ := n.attr(nsW, "id")
					referencedFootnoteIDs = append(referencedFootnoteIDs, id)
				}
			}

			// Check every <w:tbl>: tblGrid vs tr gridSpan & tcW sums, plus <w:tc> last-child <w:p> rule!
			if n.Name.Space == nsW && n.Name.Local == "tbl" {
				grids := n.findChildren(nsW, "tblGrid")
				if len(grids) != 1 {
					t.Fatalf("%s <w:tbl> has %d <w:tblGrid>, want 1", partName, len(grids))
				}
				gridCols := grids[0].findChildren(nsW, "gridCol")
				if len(gridCols) == 0 {
					t.Fatalf("%s <w:tblGrid> has 0 <w:gridCol>", partName)
				}
				gridSumDxa := 0
				for _, gc := range gridCols {
					wStr, _ := gc.attr(nsW, "w")
					wVal, err := strconv.Atoi(wStr)
					if err != nil || wVal <= 0 {
						t.Fatalf("%s invalid <w:gridCol w:w=%q>", partName, wStr)
					}
					gridSumDxa += wVal
				}

				rows := n.findChildren(nsW, "tr")
				if len(rows) == 0 {
					t.Fatalf("%s <w:tbl> has 0 <w:tr>", partName)
				}
				for rIdx, tr := range rows {
					cells := tr.findChildren(nsW, "tc")
					if len(cells) == 0 {
						t.Fatalf("%s <w:tr>[%d] has 0 <w:tc>", partName, rIdx)
					}
					spanSum := 0
					rowWidthDxa := 0
					for cIdx, tc := range cells {
						span := 1
						tcPrs := tc.findChildren(nsW, "tcPr")
						if len(tcPrs) > 0 {
							if gs := tcPrs[0].findChildren(nsW, "gridSpan"); len(gs) > 0 {
								vStr, _ := gs[0].attr(nsW, "val")
								v, err := strconv.Atoi(vStr)
								if err != nil || v < 1 {
									t.Fatalf("%s invalid gridSpan=%q", partName, vStr)
								}
								span = v
							}
							if tw := tcPrs[0].findChildren(nsW, "tcW"); len(tw) > 0 {
								wStr, _ := tw[0].attr(nsW, "w")
								wVal, err := strconv.Atoi(wStr)
								if err != nil || wVal <= 0 {
									t.Fatalf("%s invalid tcW=%q", partName, wStr)
								}
								rowWidthDxa += wVal
							}
						}
						spanSum += span

						// Enforce <w:tc> MUST contain <w:p> and its LAST child element MUST be <w:p>
						pCount := 0
						lastContentTag := ""
						for _, ch := range tc.Children {
							if ch.Name.Space == nsW && ch.Name.Local == "tcPr" {
								continue
							}
							lastContentTag = ch.Name.Local
							if ch.Name.Space == nsW && ch.Name.Local == "p" {
								pCount++
							}
						}
						if pCount == 0 {
							t.Fatalf("%s <w:tr>[%d]<w:tc>[%d] contains zero <w:p> elements", partName, rIdx, cIdx)
						}
						if lastContentTag != "p" {
							t.Fatalf("%s <w:tr>[%d]<w:tc>[%d] last child element is <%s>, MUST be <w:p>", partName, rIdx, cIdx, lastContentTag)
						}
					}
					if spanSum != len(gridCols) {
						t.Fatalf("%s <w:tr>[%d] gridSpan sum = %d, want len(tblGrid.gridCol) = %d", partName, rIdx, spanSum, len(gridCols))
					}
					if rowWidthDxa != gridSumDxa {
						t.Fatalf("%s <w:tr>[%d] tcW sum = %d dxa, want tblGrid sum = %d dxa", partName, rIdx, rowWidthDxa, gridSumDxa)
					}
				}
			}
		})
	}

	validateWordPart("word/document.xml", trees["word/document.xml"], docRels)
	validateWordPart("word/styles.xml", trees["word/styles.xml"], nil)
	if fnTree, ok := trees["word/footnotes.xml"]; ok {
		validateWordPart("word/footnotes.xml", fnTree, fnRels)
		fnIDs := make(map[string]string)
		for _, fn := range fnTree.findChildren(nsW, "footnote") {
			id, _ := fn.attr(nsW, "id")
			typ, _ := fn.attr(nsW, "type")
			fnIDs[id] = typ
		}
		if fnIDs["-1"] != "separator" {
			t.Fatalf("word/footnotes.xml missing w:id=\"-1\" separator (got %q)", fnIDs["-1"])
		}
		if fnIDs["0"] != "continuationSeparator" {
			t.Fatalf("word/footnotes.xml missing w:id=\"0\" continuationSeparator (got %q)", fnIDs["0"])
		}
		for _, refID := range referencedFootnoteIDs {
			if _, ok := fnIDs[refID]; !ok {
				t.Fatalf("footnoteReference w:id=%q missing from word/footnotes.xml", refID)
			}
		}
	} else if len(referencedFootnoteIDs) > 0 {
		t.Fatalf("document.xml has footnoteReference IDs %v without word/footnotes.xml", referencedFootnoteIDs)
	}
	if ftrTree, ok := trees["word/footer1.xml"]; ok {
		validateWordPart("word/footer1.xml", ftrTree, nil)
	}

	for id := range bookmarkStarts {
		if !bookmarkEnds[id] {
			t.Fatalf("bookmarkStart w:id=%q has no matching bookmarkEnd", id)
		}
	}

	return files
}

func makeSolidPNG(w, h int, c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func makeSolidJPEG(w, h int, c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func makeSolidGIF(w, h int, c color.RGBA) []byte {
	pal := color.Palette{c, color.RGBA{255, 255, 255, 255}}
	img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func makeSolidBMP(w, h int, c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := bmp.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func runMacOSTextutil(t *testing.T, docxBytes []byte) string {
	t.Helper()
	if _, err := os.Stat("/usr/bin/textutil"); err != nil {
		t.Skip("/usr/bin/textutil not available")
	}
	tmpDir := t.TempDir()
	docxPath := filepath.Join(tmpDir, "export.docx")
	if err := os.WriteFile(docxPath, docxBytes, 0o644); err != nil {
		t.Fatalf("write temp docx: %v", err)
	}
	cmd := exec.Command("/usr/bin/textutil", "-convert", "html", "-stdout", docxPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("textutil failed: %v\noutput: %s", err, string(out))
	}
	htmlStr := string(out)
	if !strings.Contains(htmlStr, "<html") {
		t.Fatalf("textutil produced unexpected HTML: %s", htmlStr)
	}
	return htmlStr
}

func TestComprehensiveKitchenSinkDOCX(t *testing.T) {
	doc := document.New()
	doc.Icon = "🚀"
	doc.Cover = "gradient:dawn"
	doc.CoverY = 0.25
	doc.Blocks = nil

	add := func(b *document.Block) {
		doc.Blocks = append(doc.Blocks, b)
	}

	// 1. Headings H1..H6 (including duplicate slug test, Folded heading, Align, Background)
	h1 := document.NewBlock("heading", "ArcMD DOCX Master Architecture")
	h1.Level = 1
	add(h1)

	h2 := document.NewBlock("heading", "Folded Section Still Exported")
	h2.Level = 2
	h2.Folded = true
	h2.Background = "light-blue"
	add(h2)

	h2Dup := document.NewBlock("heading", "Folded Section Still Exported")
	h2Dup.Level = 3
	h2Dup.Align = "center"
	add(h2Dup)

	for lvl := 4; lvl <= 6; lvl++ {
		h := document.NewBlock("heading", fmt.Sprintf("Heading Level %d", lvl))
		h.Level = lvl
		add(h)
	}

	// 2. Rich inline paragraph: Bold, Italic, Underline, Strike, sup, sub, Code, Kbd,
	//    inline math across runs ($a + b$), NoMath ($100), inline image (\ufffc),
	//    wikilinks ([[folder/Target.md]] and [[Target|Custom Wiki Alias]]),
	//    external link, internal #anchor link, footnote [^fn1], inline comment,
	//    leading/trailing/multiple spaces, and illegal XML control chars!
	richPara := &document.Block{
		ID:         document.NewID(),
		Kind:       "paragraph",
		Background: "light-yellow",
		Comments: []document.InlineComment{
			{Offset: 2, Text: "<!-- hidden-inline-comment -->"},
		},
		Runs: []document.Run{
			{Text: "  Leading & <escaped>\x00\x07\ufffe spaces  "},
			{Text: "Bold", Style: document.Style{Bold: true}},
			{Text: " "},
			{Text: "Italic", Style: document.Style{Italic: true}},
			{Text: " "},
			{Text: "Under", Style: document.Style{Underline: true}},
			{Text: " "},
			{Text: "Struck", Style: document.Style{Strike: true}},
			{Text: " x"},
			{Text: "2", Style: document.Style{Script: "sup"}},
			{Text: " H"},
			{Text: "2", Style: document.Style{Script: "sub"}},
			{Text: "O "},
			{Text: "fmt.Println($literal$)", Style: document.Style{Code: true}},
			{Text: " press "},
			{Text: "⌘K", Style: document.Style{Kbd: true}},
			{Text: " price "},
			{Text: "$99", Style: document.Style{NoMath: true}},
			{Text: " formula $E = "},
			{Text: "mc^2$", Style: document.Style{Italic: true}},
			{Text: " pngMath $fallback_math$ textMath $raw_math$ "},
			document.InlineImageRun(document.InlineImage{URL: "inline-badge.png", Alt: "Badge", Width: 900, Height: 300}, document.Style{}),
			{Text: " see [[notes/Design Spec.md]] or [[Roadmap|Q4 Plan]] and "},
			{Text: "ArcMD Website", Style: document.Style{Link: "https://arcmd.dev/docs?a=1&b=2"}},
			{Text: " jump to "},
			{Text: "Architecture Top", Style: document.Style{Link: "#arcmd-docx-master-architecture"}},
			{Text: " ref[^fn1] and repeated[^fn1] plus undefined[^missing]."},
		},
	}
	add(richPara)

	// 3. All 7 TextColors, all 15 Highlights, and ALL 12 Annotations (with contiguous stretches)
	var colorRuns []document.Run
	for _, tc := range document.TextColors {
		colorRuns = append(colorRuns, document.Run{Text: "[" + tc + "] ", Style: document.Style{Color: tc}})
	}
	for _, hl := range document.TextHighlights {
		colorRuns = append(colorRuns, document.Run{Text: "{" + hl + "} ", Style: document.Style{Highlight: hl}})
	}
	add(&document.Block{ID: document.NewID(), Kind: "paragraph", Runs: colorRuns})

	var annotRuns []document.Run
	for i, an := range document.Annotations {
		customCol := ""
		if i%2 == 1 {
			customCol = document.TextColors[i%len(document.TextColors)]
		}
		if an == "bracket" || an == "arrow" {
			// Multi-run contiguous stretch to prove single 【...】 / → wrapper
			annotRuns = append(annotRuns,
				document.Run{Text: an + "-part1-", Style: document.Style{Annotation: an, AnnotationColor: customCol}},
				document.Run{Text: "part2", Style: document.Style{Bold: true, Annotation: an, AnnotationColor: customCol}},
				document.Run{Text: " "},
			)
		} else {
			annotRuns = append(annotRuns,
				document.Run{Text: "annot-" + an, Style: document.Style{Annotation: an, AnnotationColor: customCol}},
				document.Run{Text: " "},
			)
		}
	}
	add(&document.Block{ID: document.NewID(), Kind: "paragraph", Runs: annotRuns})

	// 4. Multi-level bullet, numbered (with Start: 5 & nested & restart), and task lists
	b0 := document.NewBlock("bullet", "Bullet L0")
	b0.Folded = true
	b1 := document.NewBlock("bullet", "Bullet L1")
	b1.Indent = 1
	b2 := document.NewBlock("bullet", "Bullet L2")
	b2.Indent = 2
	add(b0)
	add(b1)
	add(b2)

	n1 := document.NewBlock("numbered", "Ordered Start 5")
	n1.Start = 5
	n2 := document.NewBlock("numbered", "Ordered Next 6")
	nSub := document.NewBlock("numbered", "Ordered Nested 1")
	nSub.Indent = 1
	add(n1)
	add(n2)
	add(nSub)

	t1 := document.NewBlock("task", "Completed Task Item")
	t1.Checked = true
	t1.Background = "light-green"
	t2 := document.NewBlock("task", "Pending Task Item")
	t2.Checked = false
	t2.Indent = 1
	add(t1)
	add(t2)

	// Separate restarted ordered list after task list
	nRestart := document.NewBlock("numbered", "Restarted Ordered 1")
	add(nRestart)

	// 5. Quote and all 5 Callout tones (including grouped multi-paragraph callout)
	q := document.NewBlock("quote", "Quiet craftsmanship in native Go.")
	q.Background = "light-gray"
	add(q)

	for _, tone := range document.CalloutColors {
		c1 := document.NewBlock("callout", "Callout primary line for tone="+tone)
		c1.Color = tone
		if tone == "purple" {
			c1.Emoji = "🔥"
		}
		add(c1)
		if tone == "" {
			c2 := document.NewBlock("callout", "Grouped second paragraph inside default callout")
			c2.Color = tone
			add(c2)
		}
	}

	// 6. Folded Toggle block consuming indented children (stopping before next heading)
	tog := document.NewBlock("toggle", "Expandable Toggle Summary")
	tog.Folded = true
	tog.Background = "light-orange"
	togChild1 := document.NewBlock("paragraph", "Hidden Toggle Child Paragraph 1")
	togChild1.Indent = 1
	togChild2 := document.NewBlock("bullet", "Hidden Toggle Child Bullet")
	togChild2.Indent = 2
	add(tog)
	add(togChild1)
	add(togChild2)

	// 7. Code blocks: Whiteboard, Mermaid (ok), Mermaid (fallback to code card), Normal Go Code
	wbCode := document.NewBlock("code", `{"type":"excalidraw","elements":[]}`)
	wbCode.Language = "arcmd-whiteboard"
	add(wbCode)

	mmOK := document.NewBlock("code", "graph TD\nA-->B")
	mmOK.Language = "mermaid"
	add(mmOK)

	mmFail := document.NewBlock("code", "invalid mermaid syntax")
	mmFail.Language = "mermaid"
	add(mmFail)

	goCode := document.NewBlock("code", "package main\n\nfunc add(a, b int) int {\n\treturn a + b\n}")
	goCode.Language = "go"
	goCode.Folded = true // Must still export full code!
	add(goCode)

	// 8. Display Math blocks: OMML, PNG fallback, Monospace fallback
	mOMML := document.NewBlock("math", `\int_0^\infty e^{-x^2} dx = \frac{\sqrt{\pi}}{2}`)
	add(mOMML)
	mPNG := document.NewBlock("math", `png_display_formula`)
	add(mPNG)
	mRaw := document.NewBlock("math", `raw_display_formula`)
	add(mRaw)

	// 9. Complex 4x4 Merged Table (horizontal ColSpan, vertical RowSpan, 2x2 block merge, Widths, Fills, Align)
	tbl := document.Table(4, 4)
	tbl.Widths = []float32{1.5, 2.0, 2.0, 1.5}
	tbl.Children[0].Children[0].Runs = []document.Run{{Text: "Region"}}
	tbl.Children[0].Children[1].Runs = []document.Run{{Text: "Merged Metrics Header (2 cols)"}}
	tbl.Children[0].Children[1].ColSpan = 2
	tbl.Children[0].Children[1].Align = "center"
	tbl.Children[0].Children[3].Runs = []document.Run{{Text: "Notes"}}

	// Row 1: col 0 spans 3 rows vertically; cols 1..2 form a 2x2 merged block!
	tbl.Children[1].Children[0].Runs = []document.Run{{Text: "APAC (3 rows)"}}
	tbl.Children[1].Children[0].RowSpan = 3
	tbl.Children[1].Children[0].Background = "light-purple"
	tbl.Children[1].Children[1].Runs = []document.Run{{Text: "2x2 Combined Block"}}
	tbl.Children[1].Children[1].ColSpan = 2
	tbl.Children[1].Children[1].RowSpan = 2
	tbl.Children[1].Children[1].Background = "light-green"
	tbl.Children[1].Children[1].Align = "center"
	tbl.Children[1].Children[3].Runs = []document.Run{{Text: "R1C3"}}
	tbl.Children[1].Children[3].Align = "right"

	// Row 2: col 0 covered vertically, cols 1..2 covered by 2x2, col 3 normal
	tbl.Children[2].Children[3].Runs = []document.Run{{Text: "R2C3"}}

	// Row 3: col 0 still covered vertically, cols 1..3 normal
	tbl.Children[3].Children[1].Runs = []document.Run{{Text: "R3C1"}}
	tbl.Children[3].Children[2].Runs = []document.Run{{Text: "R3C2"}}
	tbl.Children[3].Children[3].Runs = []document.Run{{Text: "R3C3"}}
	add(tbl)

	// 10. Multi-Column Layout (3 columns, each ending in a nested <w:tbl> to stress-test <w:tc> ends-with-<w:p> rule!)
	nestedTbl := document.Table(2, 2)
	nestedTbl.Children[0].Children[0].Runs = []document.Run{{Text: "Nested K"}}
	nestedTbl.Children[0].Children[1].Runs = []document.Run{{Text: "Nested V"}}
	nestedTbl.Children[1].Children[0].Runs = []document.Run{{Text: "A"}}
	nestedTbl.Children[1].Children[1].Runs = []document.Run{{Text: "1"}}

	nestedCode := document.NewBlock("code", "echo hello")
	nestedCode.Language = "sh"

	nestedCallout := document.NewBlock("callout", "Column 3 ends with callout table")
	nestedCallout.Color = "green"

	colsBlock := &document.Block{
		ID:     document.NewID(),
		Kind:   "columns",
		Widths: []float32{2, 3, 2},
		Children: []*document.Block{
			{ID: document.NewID(), Kind: "column", Children: []*document.Block{
				document.NewBlock("paragraph", "Col 1 intro"),
				nestedTbl,
			}},
			{ID: document.NewID(), Kind: "column", Children: []*document.Block{
				nestedCode,
			}},
			{ID: document.NewID(), Kind: "column", Children: []*document.Block{
				nestedCallout,
			}},
		},
	}
	add(colsBlock)

	// 11. All 5 Image block variants: ![[note#sec]], .excalidraw.svg, .pdf, .epub/.html, standard JPEG/GIF/BMP
	imgSec := document.NewBlock("image", "")
	imgSec.URL = "Architecture#Overview"
	add(imgSec)

	imgWB := document.NewBlock("image", "System Sketch Caption")
	imgWB.URL = "assets/sketch.excalidraw.svg"
	add(imgWB)

	imgPDF := document.NewBlock("image", "")
	imgPDF.URL = "papers/whitepaper.pdf#page=2"
	add(imgPDF)

	imgEPUB := document.NewBlock("image", "Designing Data-Intensive Applications")
	imgEPUB.URL = "books/ddia.epub"
	add(imgEPUB)

	imgHTML := document.NewBlock("image", "")
	imgHTML.URL = "https://example.com/saved-page.html"
	add(imgHTML)

	imgJPG := document.NewBlock("image", "JPEG Photo Caption")
	imgJPG.URL = "photos/sunset.jpg"
	imgJPG.ImageWidth = 320
	imgJPG.Align = "left"
	add(imgJPG)

	imgGIF := document.NewBlock("image", "")
	imgGIF.URL = "anim/demo.gif"
	add(imgGIF)

	imgBMP := document.NewBlock("image", "Transcoded BMP")
	imgBMP.URL = "legacy/diagram.bmp"
	add(imgBMP)

	// 12. Raw blocks: <!-- arcmd-database -->, <!-- arcmd-db:view -->, and skipped HTML comment
	rawDB1 := document.NewBlock("raw", "<!-- arcmd-database {\"title\":\"Sprint Backlog\"} -->\n\n| Task | Owner | Link |\n| --- | --- | --- |\n| DOCX Core | Alice \\| Bob | [Spec](https://arcmd.dev/spec) |\n| QA Audit | Charlie | Done |\n\n<!-- /arcmd-database -->")
	add(rawDB1)

	rawDB2 := document.NewBlock("raw", "<!-- arcmd-db:view {\"target\":\"projects/Milestones.db.md\",\"view\":\"v1\"} -->\n\n| Milestone | Status |\n| :--- | :---: |\n| v1.0 | Shipped |\n\n<!-- /arcmd-db:view -->")
	add(rawDB2)

	rawComment := document.NewBlock("raw", "<!-- SECRET_STANDALONE_COMMENT_MUST_BE_SKIPPED -->")
	add(rawComment)

	// 13. Horizontal Rule + Referenced & Unreferenced Footnotes
	add(document.NewBlock("rule", ""))

	fnReferenced := &document.Block{
		ID:        document.NewID(),
		Kind:      "footnote",
		NoteLabel: "fn1",
		Runs: []document.Run{
			{Text: "Footnote body with "},
			{Text: "Footnote Link", Style: document.Style{Link: "https://arcmd.dev/footnote"}},
			{Text: " and inline image "},
			document.InlineImageRun(document.InlineImage{URL: "fn-icon.png", Alt: "fn-img", Width: 16, Height: 16}, document.Style{}),
		},
	}
	add(fnReferenced)

	fnUnreferenced := &document.Block{
		ID:         document.NewID(),
		Kind:       "footnote",
		NoteLabel:  "orphan-note",
		Background: "light-red",
		Runs:       []document.Run{{Text: "Unreferenced footnote preserved at document end."}},
	}
	add(fnUnreferenced)

	if err := doc.Validate(); err != nil {
		t.Fatalf("fixture doc failed document.Validate(): %v", err)
	}

	pngBytes := makeSolidPNG(120, 60, color.RGBA{51, 109, 244, 255})
	jpgBytes := makeSolidJPEG(200, 120, color.RGBA{220, 120, 40, 255})
	gifBytes := makeSolidGIF(48, 48, color.RGBA{46, 161, 33, 255})
	bmpBytes := makeSolidBMP(64, 32, color.RGBA{100, 37, 208, 255})

	opts := Options{
		Title:           "Master Export Test",
		Author:          "ArcMD Test Suite",
		Now:             time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC),
		Palette:         DefaultLightPalette(),
		ShowPageNumbers: true,
		MathOMML: func(src string, display bool) (string, error) {
			if strings.Contains(src, "fallback") || strings.Contains(src, "png_") || strings.Contains(src, "raw_") {
				return "", errors.New("unsupported math in mock")
			}
			if display {
				return `<m:oMathPara><m:oMath><m:r><m:rPr><m:nor/></m:rPr><m:t xml:space="preserve">` + xmlEscape(src) + `</m:t></m:r></m:oMath></m:oMathPara>`, nil
			}
			return `<m:oMath><m:r><m:t>` + xmlEscape(src) + `</m:t></m:r></m:oMath>`, nil
		},
		RenderMathPNG: func(src string, display bool) (*RenderedMedia, error) {
			if strings.Contains(src, "raw_") {
				return nil, errors.New("render math png disabled for raw")
			}
			return &RenderedMedia{Data: pngBytes, WidthDIP: 80, HeightDIP: 28, Alt: src}, nil
		},
		RenderMermaidPNG: func(src string) (*RenderedMedia, error) {
			if strings.Contains(src, "invalid") {
				return nil, errors.New("mermaid syntax error")
			}
			return &RenderedMedia{Data: pngBytes, WidthDIP: 360, HeightDIP: 180, Alt: "Mermaid Diagram"}, nil
		},
		RenderWhiteboardPNG: func(raw string, isURL bool) (*RenderedMedia, error) {
			return &RenderedMedia{Data: pngBytes, WidthDIP: 420, HeightDIP: 210, Alt: "Whiteboard"}, nil
		},
		RenderPDFPreviewPNG: func(url string) (*RenderedMedia, string, error) {
			return &RenderedMedia{Data: pngBytes, WidthDIP: 400, HeightDIP: 520}, "whitepaper.pdf · Page 2", nil
		},
		LoadImage: func(u string) (*RenderedMedia, error) {
			switch {
			case strings.HasSuffix(u, ".jpg"):
				return &RenderedMedia{Data: jpgBytes, WidthDIP: 200, HeightDIP: 120}, nil
			case strings.HasSuffix(u, ".gif"):
				return &RenderedMedia{Data: gifBytes, WidthDIP: 48, HeightDIP: 48}, nil
			case strings.HasSuffix(u, ".bmp"):
				return &RenderedMedia{Data: bmpBytes, WidthDIP: 64, HeightDIP: 32}, nil
			default:
				return &RenderedMedia{Data: pngBytes, WidthDIP: 120, HeightDIP: 60}, nil
			}
		},
		LoadCoverPNG: func(cover string, coverY float64) (*RenderedMedia, error) {
			return &RenderedMedia{Data: pngBytes, WidthDIP: 800, HeightDIP: 180}, nil
		},
		LoadNoteSection: func(ref string) (*document.Document, string, error) {
			sec := document.New()
			secTbl := document.Table(2, 2)
			secTbl.Children[0].Children[0].Runs = []document.Run{{Text: "SecCol1"}}
			secTbl.Children[0].Children[1].Runs = []document.Run{{Text: "SecCol2"}}
			secTbl.Children[1].Children[0].Runs = []document.Run{{Text: "Val1"}}
			secTbl.Children[1].Children[1].Runs = []document.Run{{Text: "Val2"}}
			// End note section with a table to verify <w:tc> ends-with-<w:p> inside noteSection card!
			sec.Blocks = []*document.Block{
				document.NewBlock("paragraph", "Embedded section prose from Architecture."),
				secTbl,
			}
			return sec, "Architecture › Overview", nil
		},
		LexCode: func(code, lang string) [][]CodeToken {
			lines := strings.Split(code, "\n")
			out := make([][]CodeToken, len(lines))
			for i, l := range lines {
				if strings.HasPrefix(l, "package ") || strings.HasPrefix(l, "func ") {
					out[i] = []CodeToken{
						{Text: l[:4], Color: [3]uint8{0xCF, 0x22, 0x2E}, HasCol: true, Bold: true},
						{Text: l[4:], Color: [3]uint8{0x24, 0x29, 0x2F}, HasCol: true},
					}
				} else {
					out[i] = []CodeToken{{Text: l, Italic: strings.Contains(l, "return")}}
				}
			}
			return out
		},
	}

	docxBytes, err := Export(doc, opts)
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	files := validateDOCXArchive(t, docxBytes)
	docXML := string(files["word/document.xml"])
	fnXML := string(files["word/footnotes.xml"])
	settingsXML := string(files["word/settings.xml"])

	// Verify key OOXML structural content
	mustContain := []string{
		`<m:oMath>`,
		`<m:oMathPara>`,
		`$raw_math$`,
		`raw_display_formula`,
		`<w:outlineLvl w:val="0"/>`,
		`bm_arcmd-docx-master-architecture`,
		`w:anchor="bm_arcmd-docx-master-architecture"`,
		`Design Spec`,
		`Q4 Plan`,
		`<!-- hidden-inline-comment -->`, // Wait: must NOT be present! Checked below.
		`☑ `,
		`☐ `,
		`▾ `,
		`Hidden Toggle Child Paragraph 1`,
		`invalid mermaid syntax`,
		`<w:vMerge w:val="restart"/>`,
		`<w:vMerge/>`,
		`<w:gridSpan w:val="2"/>`,
		`<w:tblHeader/>`,
		`Sprint Backlog`,
		`Alice | Bob`,
		`Milestones`,
		`Embedded section prose from Architecture.`,
		`whitepaper.pdf · Page 2`,
		`Designing Data-Intensive Applications`,
		`[orphan-note] `,
		`Unreferenced footnote preserved at document end.`,
		`【`,
		`】`,
		`→`,
		`w:val="wave"`,
		`w:val="double"`,
		`w:val="dotted"`,
		`w:val="thick"`,
		`w:val="dashLongHeavy"`,
		`<w:dstrike/>`,
		`<w:em w:val="circle"/>`,
	}
	for _, needle := range mustContain {
		if needle == `<!-- hidden-inline-comment -->` {
			continue
		}
		if !strings.Contains(docXML, needle) {
			t.Errorf("word/document.xml missing expected fragment %q", needle)
		}
	}

	mustNotContain := []string{
		"hidden-inline-comment",
		"SECRET_STANDALONE_COMMENT_MUST_BE_SKIPPED",
		"[[notes/Design Spec.md]]",
		"[[Roadmap|Q4 Plan]]",
		"\ufffc",
	}
	for _, forbidden := range mustNotContain {
		if strings.Contains(docXML, forbidden) {
			t.Errorf("word/document.xml unexpectedly contained %q", forbidden)
		}
	}

	if !strings.Contains(fnXML, "Footnote body with ") {
		t.Errorf("word/footnotes.xml missing referenced footnote text")
	}
	if !strings.Contains(settingsXML, `w:name="compatibilityMode"`) || !strings.Contains(settingsXML, `w:val="15"`) {
		t.Errorf("word/settings.xml missing compatibilityMode=15")
	}
	if _, ok := files["word/footer1.xml"]; !ok {
		t.Errorf("expected word/footer1.xml when ShowPageNumbers=true")
	}

	// Verify macOS native WordprocessingML parser (/usr/bin/textutil) converts without error!
	convertedHTML := runMacOSTextutil(t, docxBytes)
	for _, textCheck := range []string{
		"ArcMD DOCX Master Architecture",
		"Folded Section Still Exported",
		"Completed Task Item",
		"Hidden Toggle Child Paragraph 1",
		"2x2 Combined Block",
		"Sprint Backlog",
		"Unreferenced footnote preserved at document end.",
	} {
		if !strings.Contains(convertedHTML, textCheck) {
			t.Errorf("textutil HTML missing expected rendered text %q", textCheck)
		}
	}
}

func TestDarkPaletteAndNoOptionalParts(t *testing.T) {
	doc := document.New()
	doc.Blocks = []*document.Block{
		document.NewBlock("heading", "Dark Mode Minimal Doc"),
		document.NewBlock("paragraph", "Simple paragraph without footnotes or page numbers."),
	}
	doc.Blocks[0].Level = 1

	data, err := Export(doc, Options{
		Palette:         Palette{Dark: true},
		ShowPageNumbers: false,
	})
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	files := validateDOCXArchive(t, data)
	if _, hasFN := files["word/footnotes.xml"]; hasFN {
		t.Fatalf("unexpected word/footnotes.xml when document has no footnotes")
	}
	if _, hasFtr := files["word/footer1.xml"]; hasFtr {
		t.Fatalf("unexpected word/footer1.xml when ShowPageNumbers=false")
	}
	_ = runMacOSTextutil(t, data)
}

func TestNoteSectionCycleGuardAndNilDocument(t *testing.T) {
	// 1. Nil document should export cleanly without panicking
	nilBytes, err := Export(nil, Options{})
	if err != nil {
		t.Fatalf("Export(nil) failed: %v", err)
	}
	validateDOCXArchive(t, nilBytes)
	_ = runMacOSTextutil(t, nilBytes)

	// 2. Recursive cycle in ![[Self#Sec]] must terminate cleanly
	cycDoc := document.New()
	cycEmbed := document.NewBlock("image", "")
	cycEmbed.URL = "Self#Loop"
	cycDoc.Blocks = []*document.Block{cycEmbed}

	cycBytes, err := Export(cycDoc, Options{
		LoadNoteSection: func(ref string) (*document.Document, string, error) {
			return cycDoc, "Self › Loop", nil
		},
	})
	if err != nil {
		t.Fatalf("Export with cyclic note section failed: %v", err)
	}
	validateDOCXArchive(t, cycBytes)
}

func TestCancellation(t *testing.T) {
	doc := document.New()
	for i := 0; i < 20; i++ {
		doc.Blocks = append(doc.Blocks, document.NewBlock("paragraph", fmt.Sprintf("Line %d", i)))
	}

	// Immediate cancellation
	_, err := Export(doc, Options{
		Cancelled: func() bool { return true },
	})
	if !errors.Is(err, ErrCancelled) {
		t.Fatalf("expected ErrCancelled on immediate cancel, got %v", err)
	}

	// Mid-flight cancellation
	calls := 0
	_, err = Export(doc, Options{
		Cancelled: func() bool {
			calls++
			return calls >= 5
		},
	})
	if !errors.Is(err, ErrCancelled) {
		t.Fatalf("expected ErrCancelled on mid-flight cancel, got %v", err)
	}
}

func TestLexCodeNewlineNormalizationAndOrderedRestarts(t *testing.T) {
	doc := document.New()
	codeBlk := document.NewBlock("code", "line1\n\tline2\n\nline4")
	codeBlk.Language = "python"

	// Ordered list 1: 1, 2 -> paragraph -> Ordered list 2: 1, then Start=10
	o1 := document.NewBlock("numbered", "First A")
	o2 := document.NewBlock("numbered", "Second A")
	sep := document.NewBlock("paragraph", "Break between ordered lists")
	o3 := document.NewBlock("numbered", "First B (must get distinct numId)")
	o4 := document.NewBlock("numbered", "Jump to 10")
	o4.Start = 10

	doc.Blocks = []*document.Block{codeBlk, o1, o2, sep, o3, o4}

	data, err := Export(doc, Options{
		// Simulate a lexer that leaves trailing '\n' on per-line spans
		LexCode: func(code, lang string) [][]CodeToken {
			return [][]CodeToken{
				{{Text: "line1\n", Color: [3]uint8{200, 0, 0}, HasCol: true}},
				{{Text: "\tline2\n"}},
				{{Text: "\n"}},
				{{Text: "line4"}},
			}
		},
	})
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	files := validateDOCXArchive(t, data)
	numXML := string(files["word/numbering.xml"])
	if strings.Count(numXML, `<w:startOverride `) != 3 {
		t.Fatalf("expected 3 distinct ordered list <w:startOverride> instances (list1=1, list2=1, jump=10), got:\n%s", numXML)
	}
	if !strings.Contains(numXML, `<w:startOverride w:val="10"/>`) {
		t.Fatalf("missing startOverride=10 in word/numbering.xml")
	}
	_ = runMacOSTextutil(t, data)
}

func TestCalloutKeepsParagraphsAndListInOneCell(t *testing.T) {
	doc := document.New()
	doc.Blocks = []*document.Block{{ID: "alert", Kind: "callout", Emoji: "💡", Children: []*document.Block{
		document.NewBlock("paragraph", "Start here"),
		document.NewBlock("bullet", "Check results"),
	}}, document.NewBlock("paragraph", "After")}
	data, err := Export(doc, Options{})
	if err != nil {
		t.Fatal(err)
	}
	xml := string(validateDOCXArchive(t, data)["word/document.xml"])
	table, after, ok := strings.Cut(xml, "</w:tbl>")
	if !ok || strings.Count(table, "💡") != 1 || !strings.Contains(table, "<w:numPr>") ||
		!strings.Contains(table, "Start here") || !strings.Contains(table, "Check results") || !strings.Contains(after, "After") {
		t.Fatal("callout content or shared icon missing from DOCX")
	}
}

func TestBlockquoteKeepsListInBorderedCell(t *testing.T) {
	doc := document.New()
	doc.Blocks = []*document.Block{{ID: "quote", Kind: "blockquote", Children: []*document.Block{
		document.NewBlock("paragraph", "Intro"),
		document.NewBlock("numbered", "First option"),
		document.NewBlock("numbered", "Second option"),
	}}, document.NewBlock("paragraph", "After")}
	data, err := Export(doc, Options{})
	if err != nil {
		t.Fatal(err)
	}
	xml := string(validateDOCXArchive(t, data)["word/document.xml"])
	table, after, ok := strings.Cut(xml, "</w:tbl>")
	if !ok || !strings.Contains(table, `<w:left w:val="single"`) || strings.Count(table, "<w:numPr>") != 2 ||
		!strings.Contains(table, "Intro") || !strings.Contains(table, "Second option") || !strings.Contains(after, "After") {
		t.Fatalf("quoted list was not contained in one bordered cell: %s", xml)
	}
}

func TestEastAsiaLanguage(t *testing.T) {
	doc := document.New()
	doc.Blocks = []*document.Block{document.NewBlock("paragraph", "繁體中文")}
	for _, tc := range []struct{ lang, want, font, alt string }{
		{"", `w:eastAsia="zh-CN"`, "PingFang SC", "Microsoft YaHei"},
		{"zh-TW", `w:eastAsia="zh-TW"`, "PingFang TC", "Microsoft JhengHei"},
		{"zh-Hant-HK", `w:eastAsia="zh-Hant-HK"`, "PingFang TC", "Microsoft JhengHei"},
		{"zh-Hans-HK", `w:eastAsia="zh-Hans-HK"`, "PingFang SC", "Microsoft YaHei"},
	} {
		data, err := Export(doc, Options{EastAsiaLang: tc.lang})
		if err != nil {
			t.Fatal(err)
		}
		files := validateDOCXArchive(t, data)
		styles, fonts := string(files["word/styles.xml"]), string(files["word/fontTable.xml"])
		if !strings.Contains(styles, `<w:lang w:val="en-US" `+tc.want) {
			t.Errorf("EastAsiaLang %q: styles.xml lacks %s", tc.lang, tc.want)
		}
		if !strings.Contains(styles, `w:eastAsia="`+tc.font+`"`) {
			t.Errorf("EastAsiaLang %q: default font is not %s", tc.lang, tc.font)
		}
		if !strings.Contains(fonts, `<w:font w:name="`+tc.font+`"><w:altName w:val="`+tc.alt+`"/>`) {
			t.Errorf("EastAsiaLang %q: fontTable lacks %s with %s in its place", tc.lang, tc.font, tc.alt)
		}
		for name, part := range files {
			if strings.Contains(string(part), "PingFang") && name != "word/styles.xml" && name != "word/fontTable.xml" {
				t.Errorf("%s names a Chinese font; it should inherit the default", name)
			}
		}
	}
}

func TestImageBlockDefaultLeftAlignment(t *testing.T) {
	doc := document.New()
	leftImg := document.NewBlock("image", "Default Left")
	leftImg.URL = "assets/left.png"
	centerImg := document.NewBlock("image", "Explicit Center")
	centerImg.URL = "assets/center.png"
	centerImg.Align = "center"
	filenameAltImg := document.NewBlock("image", "a.png")
	filenameAltImg.URL = "assets/a.png"
	stemAltImg := document.NewBlock("image", "b")
	stemAltImg.URL = "assets/b.png"
	pastedAltImg := document.NewBlock("image", "粘贴的图片")
	pastedAltImg.URL = "assets/c.png"
	doc.Blocks = []*document.Block{leftImg, centerImg, filenameAltImg, stemAltImg, pastedAltImg}

	pngBytes := makeSolidPNG(120, 60, color.RGBA{51, 109, 244, 255})
	data, err := Export(doc, Options{
		LoadImage: func(u string) (*RenderedMedia, error) {
			return &RenderedMedia{Data: pngBytes, Ext: "png", WidthDIP: 120, HeightDIP: 60}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	xml := string(validateDOCXArchive(t, data)["word/document.xml"])
	if got := strings.Count(xml, `<w:jc w:val="left"/>`); got < 5 {
		t.Fatalf("expected default left images and caption (>=5 left jc), got %d in:\n%s", got, xml)
	}
	if got := strings.Count(xml, `<w:jc w:val="center"/>`); got < 2 {
		t.Fatalf("expected explicit centered image and caption (>=2 center jc), got %d in:\n%s", got, xml)
	}
	if !strings.Contains(xml, "Default Left") || !strings.Contains(xml, "Explicit Center") {
		t.Fatalf("real captions missing from DOCX:\n%s", xml)
	}
	if got := strings.Count(xml, `<w:pStyle w:val="Caption"/>`); got != 2 {
		t.Fatalf("expected only 2 caption paragraphs (default filename/pasted alts omitted), got %d in:\n%s", got, xml)
	}
}

func TestCustomInlineColorFlattening(t *testing.T) {
	e := exporter{}
	st := document.Style{Color: "#7A0D00", Background: "#00000080"}
	rp := e.styleToRunProps(st, false, false, inlineContext{})
	if rp.shdFill != "7F7F7F" || rp.colorHex != "7A0D00" {
		t.Fatal(rp)
	}
	st.Color = "#FF000000"
	if rp = e.styleToRunProps(st, false, false, inlineContext{}); rp.colorHex != rp.shdFill {
		t.Fatal(rp)
	}
}
