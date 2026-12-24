package editor

import (
	"fmt"
	"html"
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/textlayout"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Palette hex values mirror internal/app/theme.go's light document theme so
// Markdown files opened in Typora, Obsidian, VS Code or browsers show the
// same colors ArcMD draws natively.
var (
	textColorHex = map[string]string{
		"gray":   "#8F959E",
		"red":    "#D83931",
		"orange": "#DE7802",
		"yellow": "#DC9B04",
		"green":  "#2EA121",
		"blue":   "#245BDB",
		"purple": "#6425D0",
	}

	highlightHex = map[string]string{
		"light-gray":   "#F2F3F5",
		"light-red":    "#FBBFBC",
		"light-orange": "#FFE4C4",
		"light-yellow": "#FFF67A",
		"light-green":  "#CCF3C8",
		"light-blue":   "#D8E4FF",
		"light-purple": "#E2D2FC",
		"medium-gray":  "#E5E6E8",
		"gray":         "#BBBFC4",
		"red":          "#F76964",
		"orange":       "#FFA53D",
		"yellow":       "#FFE928",
		"green":        "#62D256",
		"blue":         "#9EBEFE",
		"purple":       "#C3A3FA",
	}

	cellFillHex = map[string]string{
		"light-gray":   "#F5F6F7",
		"light-red":    "#FEF1F1",
		"light-orange": "#FFF5EB",
		"light-yellow": "#FEFFF0",
		"light-green":  "#F0FBEF",
		"light-blue":   "#F0F4FF",
		"light-purple": "#F6F1FE",
		"medium-gray":  "#F2F3F5",
		"gray":         "#EFF0F1",
		"red":          "#FDE2E2",
		"orange":       "#FEEAD2",
		"yellow":       "#FFFFCC",
		"green":        "#D9F5D6",
		"blue":         "#E1EAFF",
		"purple":       "#ECE2FE",
	}
)

// inlineCSS only emits validated literals or known palette entries.
func inlineCSS(value string, palette map[string]string) string {
	if _, ok := document.ParseInlineHex(value); ok {
		return value
	}
	return palette[value]
}

func validStyleName(name string, allowed []string) bool {
	for _, item := range allowed {
		if item == name {
			return true
		}
	}
	return false
}

// spanTagAndAttrs formats a Style's color, highlight and hand-drawn annotation
// as either a standard <mark> element or a <span> with both inline CSS (for
// external Markdown viewers) and lossless data-* attributes (for ArcMD).
func spanTagAndAttrs(s document.Style) (tag, attrs string) {
	if s.Color == "" && s.Background == "" && s.Highlight == "light-yellow" && s.Annotation == "" {
		return "mark", ""
	}
	if s.Color == "" && s.Background == "" && s.Highlight == "" && s.Annotation == "" {
		return "", ""
	}
	var css []string
	var data []string
	if hex := inlineCSS(s.Color, textColorHex); hex != "" {
		css = append(css, "color:"+hex)
		data = append(data, `data-color="`+s.Color+`"`)
	}
	if hex := inlineCSS(s.Background, highlightHex); hex != "" {
		data = append(data, `data-text-bg="`+s.Background+`"`)
		if s.Highlight == "" {
			css = append(css, "background-color:"+hex)
		}
	}
	if hex := highlightHex[s.Highlight]; hex != "" {
		css = append(css, "background-color:"+hex)
		data = append(data, `data-highlight="`+s.Highlight+`"`)
	}
	if s.Annotation != "" {
		markHex := textColorHex[s.AnnotationColor]
		if markHex == "" {
			markHex = "#D83931"
		}
		switch s.Annotation {
		case "wavy":
			css = append(css, "text-decoration:underline wavy "+markHex)
		case "underline", "line":
			css = append(css, "text-decoration:underline "+markHex)
		case "dotted":
			css = append(css, "text-decoration:underline dotted "+markHex)
		case "double":
			css = append(css, "text-decoration:underline double "+markHex)
		case "strike", "cross":
			css = append(css, "text-decoration:line-through "+markHex)
		case "highlight":
			if s.Highlight == "" && s.Background == "" {
				bg := "#FFF67A"
				if s.AnnotationColor != "" {
					if h := highlightHex["light-"+s.AnnotationColor]; h != "" {
						bg = h
					}
				}
				css = append(css, "background-color:"+bg)
			}
		case "box", "circle", "bracket":
			css = append(css, "border-bottom:1.5px solid "+markHex)
		}
		data = append(data, `data-mark="`+s.Annotation+`"`)
		if s.AnnotationColor != "" {
			data = append(data, `data-mark-color="`+s.AnnotationColor+`"`)
		}
	}
	var parts []string
	if len(css) > 0 {
		parts = append(parts, `style="`+strings.Join(css, ";")+`"`)
	}
	parts = append(parts, data...)
	return "span", strings.Join(parts, " ")
}

// parseCSSProps splits an inline CSS style attribute into lowercase property pairs.
func parseCSSProps(raw string) map[string]string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	out := map[string]string{}
	for _, decl := range strings.Split(raw, ";") {
		k, v, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			out[k] = v
		}
	}
	return out
}

func parseHexRGB(s string) (r, g, b uint8, ok bool) {
	s = strings.TrimSpace(strings.ToLower(s))
	if strings.HasPrefix(s, "#") {
		hex := s[1:]
		switch len(hex) {
		case 3, 4:
			rv, e1 := strconv.ParseUint(strings.Repeat(string(hex[0]), 2), 16, 8)
			gv, e2 := strconv.ParseUint(strings.Repeat(string(hex[1]), 2), 16, 8)
			bv, e3 := strconv.ParseUint(strings.Repeat(string(hex[2]), 2), 16, 8)
			if e1 == nil && e2 == nil && e3 == nil {
				return uint8(rv), uint8(gv), uint8(bv), true
			}
		case 6, 8:
			rv, e1 := strconv.ParseUint(hex[0:2], 16, 8)
			gv, e2 := strconv.ParseUint(hex[2:4], 16, 8)
			bv, e3 := strconv.ParseUint(hex[4:6], 16, 8)
			if e1 == nil && e2 == nil && e3 == nil {
				return uint8(rv), uint8(gv), uint8(bv), true
			}
		}
		return 0, 0, 0, false
	}
	for _, prefix := range []string{"rgba(", "rgb("} {
		if strings.HasPrefix(s, prefix) && strings.HasSuffix(s, ")") {
			inner := s[len(prefix) : len(s)-1]
			parts := strings.Split(inner, ",")
			if len(parts) < 3 {
				return 0, 0, 0, false
			}
			if len(parts) == 4 {
				if a, err := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64); err == nil && a <= 0.05 {
					return 0, 0, 0, false
				}
			}
			rv, e1 := strconv.Atoi(strings.TrimSpace(parts[0]))
			gv, e2 := strconv.Atoi(strings.TrimSpace(parts[1]))
			bv, e3 := strconv.Atoi(strings.TrimSpace(parts[2]))
			if e1 == nil && e2 == nil && e3 == nil {
				return uint8(max(0, min(255, rv))), uint8(max(0, min(255, gv))), uint8(max(0, min(255, bv))), true
			}
		}
	}
	return 0, 0, 0, false
}

var namedTextColors = map[string]string{
	"gray": "gray", "grey": "gray", "slategray": "gray", "darkgray": "gray",
	"red": "red", "crimson": "red", "firebrick": "red", "darkred": "red",
	"orange": "orange", "darkorange": "orange", "coral": "orange",
	"yellow": "yellow", "gold": "yellow", "goldenrod": "yellow",
	"green": "green", "forestgreen": "green", "seagreen": "green", "teal": "green",
	"blue": "blue", "royalblue": "blue", "dodgerblue": "blue", "navy": "blue",
	"purple": "purple", "violet": "purple", "indigo": "purple", "magenta": "purple",
}

var namedHighlights = map[string]string{
	"yellow": "light-yellow", "lightyellow": "light-yellow", "gold": "yellow",
	"red": "light-red", "pink": "light-red", "mistyrose": "light-red",
	"orange": "light-orange", "peachpuff": "light-orange", "moccasin": "light-orange",
	"green": "light-green", "lightgreen": "light-green", "honeydew": "light-green",
	"blue": "light-blue", "lightblue": "light-blue", "aliceblue": "light-blue",
	"purple": "light-purple", "lavender": "light-purple", "plum": "light-purple",
	"gray": "light-gray", "grey": "light-gray", "lightgray": "light-gray", "lightgrey": "light-gray",
}

// Explicit Markdown colors allow lighter grays without changing
// the default-ink filtering used for imported rich text.
func matchTextColorCSS(val string, allowLightGray bool) string {
	v := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(val, "!important")))
	if name := namedTextColors[v]; name != "" {
		return name
	}
	for name, hex := range textColorHex {
		if strings.EqualFold(v, hex) {
			return name
		}
	}
	r, g, b, ok := parseHexRGB(v)
	if !ok {
		return ""
	}
	// Ignore near-black and near-white default body ink from pasted rich text.
	hi, lo := max(r, max(g, b)), min(r, min(g, b))
	if hi < 75 && hi-lo < 24 || lo > 235 {
		return ""
	}
	if hi-lo < 20 {
		grayCap := uint8(200)
		if allowLightGray {
			grayCap = 235
		}
		if hi >= 90 && hi <= grayCap {
			return "gray"
		}
		return ""
	}
	return nearestPaletteColor(r, g, b, textColorHex, document.TextColors)
}

func matchHighlightCSS(val string) string {
	v := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(val, "!important")))
	if v == "" || v == "transparent" || v == "none" || v == "inherit" || v == "initial" {
		return ""
	}
	if name := namedHighlights[v]; name != "" {
		return name
	}
	for _, table := range []map[string]string{highlightHex, cellFillHex} {
		for name, hex := range table {
			if strings.EqualFold(v, hex) {
				return name
			}
		}
	}
	r, g, b, ok := parseHexRGB(v)
	if !ok {
		return ""
	}
	// Ignore white page backgrounds.
	if r > 248 && g > 248 && b > 248 {
		return ""
	}
	return nearestPaletteColor(r, g, b, highlightHex, document.TextHighlights)
}

func nearestPaletteColor(r, g, b uint8, palette map[string]string, order []string) string {
	best, bestDist := "", math.MaxFloat64
	for _, name := range order {
		pr, pg, pb, ok := parseHexRGB(palette[name])
		if !ok {
			continue
		}
		dr, dg, db := float64(r)-float64(pr), float64(g)-float64(pg), float64(b)-float64(pb)
		d := dr*dr + dg*dg + db*db
		if d < bestDist {
			bestDist, best = d, name
		}
	}
	return best
}

// applyNodeRichStyle enriches style from an HTML element's tag, data-*
// attributes and inline CSS.
func applyNodeRichStyle(n *xhtml.Node, style document.Style, allowLightGray bool) document.Style {
	if n.DataAtom == atom.Mark {
		style.Highlight = "light-yellow"
	}
	if n.DataAtom == atom.Font && style.Color == "" {
		if c := matchTextColorCSS(attr(n, "color"), allowLightGray); c != "" {
			style.Color = c
		}
	}
	if c := attr(n, "data-color"); document.ValidInlineColor(c, document.TextColors) {
		style.Color = c
	}
	if bg := attr(n, "data-text-bg"); document.ValidInlineColor(bg, document.TextHighlights) {
		style.Background = bg
	}
	if h := attr(n, "data-highlight"); validStyleName(h, document.TextHighlights) {
		style.Highlight = h
	}
	if m := attr(n, "data-mark"); validStyleName(m, document.Annotations) {
		style.Annotation = m
		if mc := attr(n, "data-mark-color"); validStyleName(mc, document.TextColors) {
			style.AnnotationColor = mc
		} else {
			style.AnnotationColor = ""
		}
	}
	if attr(n, "data-nomath") == "1" {
		style.NoMath = true
	}
	props := parseCSSProps(attr(n, "style"))
	if style.Color == "" {
		if c := matchTextColorCSS(props["color"], allowLightGray); c != "" {
			style.Color = c
		}
	}
	if style.Highlight == "" && style.Background == "" {
		bg := props["background-color"]
		if bg == "" {
			bg = props["background"]
		}
		if h := matchHighlightCSS(bg); h != "" && style.Annotation != "highlight" {
			style.Highlight = h
		}
	}
	return style
}

// canUseMarkdownDelim checks CommonMark §6.2 left/right-flanking delimiter rules
// so emphasis markers touching HTML tags or intraword text never fail to parse;
// when false, the exporter falls back to semantic HTML (<strong>, <em>, <del>).
func canUseMarkdownDelim(inner string, before, after rune, delim string) bool {
	if inner == "" || strings.Contains(inner, "\n\n") {
		return false
	}
	if strings.HasSuffix(inner, `\`) || strings.HasSuffix(inner, strings.Repeat(delim[:1], 1)) && strings.HasSuffix(inner, `\`+delim[:1]) {
		return false
	}
	if delim == "~~" && (strings.HasPrefix(inner, "~") || strings.HasSuffix(inner, "~")) {
		return false
	}
	var first, last rune
	for _, r := range inner {
		first = r
		break
	}
	for _, r := range inner {
		last = r
	}
	isWS := func(r rune) bool { return r == 0 || unicode.IsSpace(r) }
	isPunct := func(r rune) bool { return r != 0 && (unicode.IsPunct(r) || unicode.IsSymbol(r)) }
	leftFlanking := !isWS(first) && (!isPunct(first) || isWS(before) || isPunct(before))
	rightFlanking := !isWS(last) && (!isPunct(last) || isWS(after) || isPunct(after))
	return leftFlanking && rightFlanking
}

// exportHTMLRuns renders runs as semantic HTML (for HTML blocks in Markdown and
// clipboard HTML export), merging shared outer marks across adjacent runs.
func exportHTMLRuns(runs []document.Run, preserveNoMath bool) string {
	return exportHTMLRunsWithLatin(runs, preserveNoMath, false)
}

func exportHTMLRunsWithLatin(runs []document.Run, preserveNoMath, wrapLatin bool) string {
	runs = document.Compact(runs)
	return renderHTMLRunSliceWithLatin(runs, preserveNoMath, wrapLatin)
}

func htmlEscapeWithLatin(text string) string {
	segs := textlayout.SplitLatinSegments(text)
	if len(segs) == 0 {
		return ""
	}
	br := strings.NewReplacer("\u2028", "<br>", "\n", "<br>")
	var out strings.Builder
	for _, seg := range segs {
		part := br.Replace(html.EscapeString(text[seg.Start:seg.End]))
		if seg.Latin {
			out.WriteString(`<span class="arcmd-latin">`)
			out.WriteString(part)
			out.WriteString(`</span>`)
		} else {
			out.WriteString(part)
		}
	}
	return out.String()
}

func formatHTMLImgTag(img document.InlineImage) string {
	if !safeImageURL(img.URL) {
		return ""
	}
	return buildHTMLImgTag(img)
}

func formatMarkdownHTMLImgTag(img document.InlineImage) string {
	if !validImportedImageSrc(img.URL) {
		return ""
	}
	return buildHTMLImgTag(img)
}

func buildHTMLImgTag(img document.InlineImage) string {
	var out strings.Builder
	out.WriteString(`<img src="` + html.EscapeString(img.URL) + `" alt="` + html.EscapeString(img.Alt) + `"`)
	if img.Width > 0 {
		fmt.Fprintf(&out, ` width="%.0f"`, img.Width)
	}
	if img.Height > 0 {
		fmt.Fprintf(&out, ` height="%.0f"`, img.Height)
	}
	out.WriteString(">")
	return out.String()
}

func renderHTMLRunSlice(runs []document.Run, preserveNoMath bool) string {
	return renderHTMLRunSliceWithLatin(runs, preserveNoMath, false)
}

func renderHTMLRunSliceWithLatin(runs []document.Run, preserveNoMath, wrapLatin bool) string {
	var out strings.Builder
	for i := 0; i < len(runs); {
		r := runs[i]
		kind, val := outerHTMLMark(r.Style)
		if kind == "" {
			if r.IsImage() {
				out.WriteString(formatHTMLImgTag(r.Image))
				i++
				continue
			}
			var s string
			if wrapLatin && !r.Style.Code {
				s = htmlEscapeWithLatin(r.Text)
			} else {
				s = html.EscapeString(r.Text)
				s = strings.NewReplacer("\u2028", "<br>", "\n", "<br>").Replace(s)
			}
			if r.Style.Code {
				s = "<code>" + s + "</code>"
			}
			if preserveNoMath && r.Style.NoMath && strings.Contains(r.Text, "$") {
				s = `<span data-nomath="1">` + s + "</span>"
			}
			out.WriteString(s)
			i++
			continue
		}
		j := i + 1
		for j < len(runs) {
			k2, v2 := hasHTMLMark(runs[j].Style, kind)
			if !k2 || v2 != val {
				break
			}
			j++
		}
		sub := make([]document.Run, j-i)
		for k := i; k < j; k++ {
			sub[k-i] = clearHTMLMark(runs[k], kind)
		}
		childLatin := wrapLatin && kind != "kbd"
		inner := renderHTMLRunSliceWithLatin(sub, preserveNoMath, childLatin)
		switch kind {
		case "link":
			if safeHTMLURL(val) {
				out.WriteString(webLinkHTML(val, r.Style.Web.Display(), inner))
			} else {
				out.WriteString(inner)
			}
		case "kbd":
			out.WriteString("<kbd>" + inner + "</kbd>")
		case "bold":
			out.WriteString("<strong>" + inner + "</strong>")
		case "italic":
			out.WriteString("<em>" + inner + "</em>")
		case "strike":
			out.WriteString("<del>" + inner + "</del>")
		case "underline":
			out.WriteString("<u>" + inner + "</u>")
		case "script":
			out.WriteString("<" + val + ">" + inner + "</" + val + ">")
		case "span":
			tag, attrs := spanTagAndAttrs(r.Style)
			if attrs != "" {
				out.WriteString("<" + tag + " " + attrs + ">" + inner + "</" + tag + ">")
			} else {
				out.WriteString("<" + tag + ">" + inner + "</" + tag + ">")
			}
		}
		i = j
	}
	return out.String()
}

func outerHTMLMark(s document.Style) (kind, val string) {
	switch {
	case s.Link != "":
		return "link", s.Link
	case s.Kbd:
		return "kbd", "1"
	case s.Bold:
		return "bold", "1"
	case s.Italic:
		return "italic", "1"
	case s.Strike:
		return "strike", "1"
	case s.Underline:
		return "underline", "1"
	case s.Script != "":
		return "script", s.Script
	case s.Color != "" || s.Background != "" || s.Highlight != "" || s.Annotation != "":
		_, val := hasHTMLMark(s, "span")
		return "span", val
	}
	return "", ""
}

func hasHTMLMark(s document.Style, kind string) (bool, string) {
	switch kind {
	case "link":
		return s.Link != "", s.Link
	case "kbd":
		return s.Kbd, "1"
	case "bold":
		return s.Bold, "1"
	case "italic":
		return s.Italic, "1"
	case "strike":
		return s.Strike, "1"
	case "underline":
		return s.Underline, "1"
	case "script":
		return s.Script != "", s.Script
	case "span":
		on := s.Color != "" || s.Background != "" || s.Highlight != "" || s.Annotation != ""
		return on, fmt.Sprintf("%s|%s|%s|%s|%s", s.Color, s.Background, s.Highlight, s.Annotation, s.AnnotationColor)
	}
	return false, ""
}

func clearHTMLMark(r document.Run, kind string) document.Run {
	switch kind {
	case "link":
		r.Style.Link = ""
		r.Style.Web = document.WebLink{}
	case "kbd":
		r.Style.Kbd = false
	case "bold":
		r.Style.Bold = false
	case "italic":
		r.Style.Italic = false
	case "strike":
		r.Style.Strike = false
	case "underline":
		r.Style.Underline = false
	case "script":
		r.Style.Script = ""
	case "span":
		r.Style.Color, r.Style.Background, r.Style.Highlight = "", "", ""
		r.Style.Annotation, r.Style.AnnotationColor = "", ""
	}
	return r
}

// parseInlineHTMLNodesExact converts children of an exact-whitespace HTML cell
// (such as an ArcMD-exported <td>) into document.Runs and preserved inline
// comments without collapsing or trimming spaces, keeping <br> as '\n'.
func parseInlineHTMLNodesExact(parent *xhtml.Node, base document.Style) ([]document.Run, []document.InlineComment) {
	var children []*xhtml.Node
	for c := parent.FirstChild; c != nil; c = c.NextSibling {
		children = append(children, c)
	}
	return parseInlineHTMLNodeSlice(children, base, "\n", true)
}

// parseInlineHTMLNodesWithBreak converts children of an HTML block container
// into document.Runs and preserved inline comments, normalizing HTML source
// newlines/whitespace and emitting softBreak for <br> elements.
func parseInlineHTMLNodesWithBreak(parent *xhtml.Node, base document.Style, softBreak string) ([]document.Run, []document.InlineComment) {
	var children []*xhtml.Node
	for c := parent.FirstChild; c != nil; c = c.NextSibling {
		children = append(children, c)
	}
	return parseInlineHTMLNodeSlice(children, base, softBreak, false)
}

func parseInlineHTMLNodeSlice(nodes []*xhtml.Node, base document.Style, softBreak string, exactWhitespace bool) ([]document.Run, []document.InlineComment) {
	var runs []document.Run
	var comments []document.InlineComment
	u16Len := 0
	appendRun := func(text string, style document.Style) {
		if text == "" {
			return
		}
		runs = append(runs, document.Run{Text: text, Style: style})
		u16Len += document.Len(text)
	}
	appendImage := func(img document.InlineImage, style document.Style) {
		runs = append(runs, document.InlineImageRun(img, style))
		u16Len += document.Len(document.InlineImagePlaceholder)
	}
	var walk func(*xhtml.Node, document.Style)
	walk = func(c *xhtml.Node, style document.Style) {
		switch c.Type {
		case xhtml.TextNode:
			if c.Data == "" {
				return
			}
			txt := c.Data
			if !exactWhitespace {
				txt = collapseInlineHTMLSpace(c.Data, style.Code)
			}
			appendRun(txt, style)
		case xhtml.CommentNode:
			raw := "<!--" + c.Data + "-->"
			if document.ValidInlineComment(raw) {
				comments = append(comments, document.InlineComment{Offset: u16Len, Text: raw})
			}
		case xhtml.ElementNode:
			next := applyNodeRichStyle(c, styled(c, style), true)
			next = applyElementTagStyle(c, next)
			switch c.DataAtom {
			case atom.Br:
				appendRun(softBreak, style)
			case atom.Img:
				if img, _, ok := parseHTMLInlineImage(c); ok {
					appendImage(img, style)
				}
			case atom.Picture:
				if img, _, ok := parsePictureInlineImage(c); ok {
					appendImage(img, style)
				}
			case atom.Script, atom.Style:
			case atom.Q:
				appendRun("“", next)
				for child := c.FirstChild; child != nil; child = child.NextSibling {
					walk(child, next)
				}
				appendRun("”", next)
			default:
				for child := c.FirstChild; child != nil; child = child.NextSibling {
					walk(child, next)
				}
			}
		}
	}
	for _, n := range nodes {
		walk(n, base)
	}
	runs = document.Compact(runs)
	if exactWhitespace {
		return runs, comments
	}
	return trimInlineHTMLRuns(runs, comments, softBreak)
}

func collapseInlineHTMLSpace(s string, keepCodeSpaces bool) string {
	if keepCodeSpaces {
		return strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			if !space {
				b.WriteByte(' ')
				space = true
			}
			continue
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

func runsU16Len(runs []document.Run) int {
	n := 0
	for _, r := range runs {
		n += document.Len(r.Text)
	}
	return n
}

func trimInlineHTMLRuns(runs []document.Run, comments []document.InlineComment, softBreak string) ([]document.Run, []document.InlineComment) {
	if len(runs) == 0 {
		return nil, document.ShiftComments(comments, 0, 0, 0, 0)
	}
	// Strip whitespace immediately touching a soft break emitted from <br>\n  next.
	if softBreak != "" {
		sbLen := document.Len(softBreak)
		pos := 0
		for i := range runs {
			for {
				idx := strings.Index(runs[i].Text, " "+softBreak)
				if idx < 0 {
					break
				}
				at := pos + document.Len(runs[i].Text[:idx])
				runs[i].Text = runs[i].Text[:idx] + runs[i].Text[idx+1:]
				comments = document.ShiftComments(comments, at, at+1, 0, runsU16Len(runs))
			}
			for {
				idx := strings.Index(runs[i].Text, softBreak+" ")
				if idx < 0 {
					break
				}
				at := pos + document.Len(runs[i].Text[:idx]) + sbLen
				runs[i].Text = runs[i].Text[:idx+len(softBreak)] + runs[i].Text[idx+len(softBreak)+1:]
				comments = document.ShiftComments(comments, at, at+1, 0, runsU16Len(runs))
			}
			pos += document.Len(runs[i].Text)
		}
		pos = 0
		for i := 0; i < len(runs)-1; i++ {
			runEnd := pos + document.Len(runs[i].Text)
			if strings.HasSuffix(runs[i].Text, softBreak) {
				trimmed := strings.TrimLeft(runs[i+1].Text, " ")
				if diff := document.Len(runs[i+1].Text) - document.Len(trimmed); diff > 0 {
					runs[i+1].Text = trimmed
					comments = document.ShiftComments(comments, runEnd, runEnd+diff, 0, runsU16Len(runs))
				}
			}
			if strings.HasPrefix(runs[i+1].Text, softBreak) {
				trimmed := strings.TrimRight(runs[i].Text, " ")
				if diff := document.Len(runs[i].Text) - document.Len(trimmed); diff > 0 {
					runs[i].Text = trimmed
					newEnd := pos + document.Len(trimmed)
					comments = document.ShiftComments(comments, newEnd, runEnd, 0, runsU16Len(runs))
					runEnd = newEnd
				}
			}
			pos = runEnd
		}
		runs = document.Compact(runs)
	}
	for len(runs) > 0 {
		trimmed := strings.TrimLeft(runs[0].Text, " ")
		if diff := document.Len(runs[0].Text) - document.Len(trimmed); diff > 0 {
			runs[0].Text = trimmed
			comments = document.ShiftComments(comments, 0, diff, 0, runsU16Len(runs))
		}
		if runs[0].Text == "" {
			runs = runs[1:]
			continue
		}
		break
	}
	for len(runs) > 0 {
		last := len(runs) - 1
		trimmed := strings.TrimRight(runs[last].Text, " ")
		if diff := document.Len(runs[last].Text) - document.Len(trimmed); diff > 0 {
			totalBefore := runsU16Len(runs)
			runs[last].Text = trimmed
			comments = document.ShiftComments(comments, totalBefore-diff, totalBefore, 0, totalBefore-diff)
		}
		if runs[last].Text == "" {
			runs = runs[:last]
			continue
		}
		break
	}
	runs = document.Compact(runs)
	total := runsU16Len(runs)
	for i := range comments {
		comments[i].Offset = max(0, min(total, comments[i].Offset))
	}
	return runs, comments
}

func applyElementTagStyle(n *xhtml.Node, style document.Style) document.Style {
	switch n.DataAtom {
	case atom.B, atom.Strong:
		style.Bold = true
	case atom.I, atom.Em, atom.Cite, atom.Var, atom.Dfn:
		style.Italic = true
	case atom.U, atom.Ins:
		style.Underline = true
	case atom.S, atom.Del, atom.Strike:
		style.Strike = true
	case atom.Sup:
		style.Script = "sup"
	case atom.Sub:
		style.Script = "sub"
	case atom.Kbd:
		style.Kbd = true
		style.Code = false
	case atom.Code, atom.Samp, atom.Tt:
		style.Code = true
		style.Kbd = false
	case atom.A:
		if href := strings.TrimSpace(attr(n, "href")); safeLinkURL(href) {
			style.Link = href
			style.Web = readLinkDisplay(n, href).WebLink()
		}
	}
	return style
}

func parseInlineHTMLFragment(fragment string) ([]document.Run, []document.InlineComment) {
	ctx := &xhtml.Node{Type: xhtml.ElementNode, DataAtom: atom.Span, Data: "span"}
	nodes, err := xhtml.ParseFragment(strings.NewReader(fragment), ctx)
	if err != nil {
		return document.Compact([]document.Run{{Text: html.UnescapeString(stripTags(fragment))}}), nil
	}
	runs, comments := parseInlineHTMLNodeSlice(nodes, document.Style{}, "\u2028", false)
	if len(runs) == 0 {
		return []document.Run{{Text: ""}}, comments
	}
	return runs, comments
}

type htmlStyleFrame struct {
	tag   string
	style document.Style
}

// applyInlineHTMLToken handles an inline HTML tag inside Markdown text,
// maintaining a tag stack so nested <span>, <mark>, <strong>, <u>, <sup>, <a>
// open and close cleanly. It reports whether raw was consumed as markup (with
// optional replacement text such as hardBreak for <br>, or preserved comment text).
func applyInlineHTMLToken(raw string, stack *[]htmlStyleFrame, style *document.Style, hardBreak string) (handled bool, emit, comment string) {
	z := xhtml.NewTokenizer(strings.NewReader(raw))
	tt := z.Next()
	switch tt {
	case xhtml.CommentToken:
		trimmed := strings.TrimSpace(raw)
		if document.ValidInlineComment(trimmed) {
			return true, "", trimmed
		}
	case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
		tok := z.Token()
		name := strings.ToLower(tok.Data)
		if tok.DataAtom == atom.Br {
			return true, hardBreak, ""
		}
		node := &xhtml.Node{Type: xhtml.ElementNode, DataAtom: tok.DataAtom, Data: name, Attr: tok.Attr}
		if tok.DataAtom == atom.Span && (attr(node, "data-emoji") != "" || attr(node, "data-align") != "") {
			return false, "", ""
		}
		switch tok.DataAtom {
		case atom.Span, atom.Mark, atom.Font,
			atom.B, atom.Strong, atom.I, atom.Em, atom.Cite, atom.Var, atom.Dfn,
			atom.U, atom.Ins, atom.S, atom.Del, atom.Strike,
			atom.Sup, atom.Sub, atom.Code, atom.Kbd, atom.Samp, atom.Tt, atom.A,
			atom.Small, atom.Abbr, atom.Q:
			if tt == xhtml.StartTagToken {
				*stack = append(*stack, htmlStyleFrame{tag: name, style: *style})
				next := applyNodeRichStyle(node, styled(node, *style), true)
				next = applyElementTagStyle(node, next)
				*style = next
				if tok.DataAtom == atom.Q {
					return true, "“", ""
				}
			}
			return true, "", ""
		}
	case xhtml.EndTagToken:
		tok := z.Token()
		name := strings.ToLower(tok.Data)
		switch tok.DataAtom {
		case atom.Span, atom.Mark, atom.Font,
			atom.B, atom.Strong, atom.I, atom.Em, atom.Cite, atom.Var, atom.Dfn,
			atom.U, atom.Ins, atom.S, atom.Del, atom.Strike,
			atom.Sup, atom.Sub, atom.Code, atom.Kbd, atom.Samp, atom.Tt, atom.A,
			atom.Small, atom.Abbr, atom.Q:
			for idx := len(*stack) - 1; idx >= 0; idx-- {
				if (*stack)[idx].tag == name {
					*style = (*stack)[idx].style
					*stack = (*stack)[:idx]
					if tok.DataAtom == atom.Q {
						return true, "”", ""
					}
					return true, "", ""
				}
			}
			// Unmatched closing tag still clears its own mark rather than leaking markup.
			switch tok.DataAtom {
			case atom.Sup, atom.Sub:
				style.Script = ""
			case atom.U, atom.Ins:
				style.Underline = false
			case atom.B, atom.Strong:
				style.Bold = false
			case atom.I, atom.Em, atom.Cite, atom.Var, atom.Dfn:
				style.Italic = false
			case atom.S, atom.Del, atom.Strike:
				style.Strike = false
			case atom.Mark:
				style.Highlight = ""
			case atom.Span, atom.Font:
				style.Color, style.Background, style.Highlight = "", "", ""
				style.Annotation, style.AnnotationColor = "", ""
			case atom.A:
				style.Link = ""
				style.Web = document.WebLink{}
			case atom.Kbd:
				style.Kbd = false
			case atom.Code, atom.Samp, atom.Tt:
				style.Code = false
			case atom.Small, atom.Abbr, atom.Q:
			}
			return true, "", ""
		}
	}
	return false, "", ""
}
