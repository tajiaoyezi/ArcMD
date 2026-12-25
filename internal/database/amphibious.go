package database

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
)

const (
	schemaStartMarker   = "<!-- arcmd-db:schema"
	schemaEndMarker     = "-->"
	snapshotStartMarker = "<!-- arcmd-db:snapshot:start -->"
	snapshotEndMarker   = "<!-- arcmd-db:snapshot:end -->"
)

// EncodeDatabaseMarkdown serializes db and a GFM snapshot table into the
// amphibious .db.md Markdown format, assuming the database sits at the space root.
func EncodeDatabaseMarkdown(db *Database, snapshot *QueryResult) (string, error) {
	return EncodeDatabaseMarkdownRelative("", db, snapshot)
}

// RenderGFMSnapshot renders a clean GFM snapshot table for view links written
// relative to docDir. Used by full-page .db.md files and embedded Linked Views.
func RenderGFMSnapshot(docDir string, db *Database, snapshot *QueryResult) string {
	if db == nil {
		return ""
	}
	return renderGFMSnapshot(docDir, db, snapshot)
}

// EncodeDatabaseMarkdownRelative serializes db and a GFM snapshot table into
// the amphibious .db.md Markdown format, writing relative record links from dbDir.
func EncodeDatabaseMarkdownRelative(dbDir string, db *Database, snapshot *QueryResult) (string, error) {
	if err := db.Validate(); err != nil {
		return "", err
	}

	var out strings.Builder

	// Keep YAML frontmatter minimal so external tools (GitHub, Obsidian) stay uncluttered.
	if db.Icon != "" || db.Cover != "" {
		fm := &FrontmatterDoc{}
		setPage(fm, db)
		out.WriteString("---\n")
		out.WriteString(fm.Format())
		out.WriteString("\n---\n\n")
	}

	out.WriteString(headingLine(db.Title))
	out.WriteByte('\n')

	if desc := strings.TrimSpace(db.Description); desc != "" {
		out.WriteByte('\n')
		out.WriteString(desc)
		out.WriteByte('\n')
	}

	safeJSON, err := encodeSchema(db)
	if err != nil {
		return "", err
	}

	out.WriteByte('\n')
	out.WriteString(schemaStartMarker)
	out.WriteByte('\n')
	out.WriteString(safeJSON)
	out.WriteByte('\n')
	out.WriteString(schemaEndMarker)
	out.WriteByte('\n')

	out.WriteByte('\n')
	out.WriteString(snapshotStartMarker)
	out.WriteByte('\n')
	out.WriteString(renderGFMSnapshot(dbDir, db, snapshot))
	out.WriteString(snapshotEndMarker)
	out.WriteByte('\n')

	return out.String(), nil
}

// setPage has fm say what icon and what cover db has.
func setPage(fm *FrontmatterDoc, db *Database) {
	set := func(key string, there bool, val FMValue) {
		if there {
			fm.Set(key, val)
		} else {
			fm.Delete(key)
		}
	}
	set("icon", db.Icon != "", FMValue{Kind: FMScalar, Scalar: db.Icon})
	set("cover", db.Cover != "", FMValue{Kind: FMScalar, Scalar: db.Cover})
	set("coverY", db.Cover != "" && db.CoverY != 0, FMValue{Kind: FMNumber, Number: db.CoverY})
}

// encodeSchema writes db down as it stands in the comment of its file.
func encodeSchema(db *Database) (string, error) {
	rawJSON, err := json.MarshalIndent(db, "", "  ")
	if err != nil {
		return "", fmt.Errorf("database: encode schema: %w", err)
	}
	// Escape HTML comment sequences inside JSON string literals so the outer comment cannot close prematurely.
	safeJSON := strings.ReplaceAll(string(rawJSON), "-->", `--\u003e`)
	return strings.ReplaceAll(safeJSON, "<!--", `\u003c!--`), nil
}

// encodeInto is EncodeDatabaseMarkdownRelative for a database that has a file
// already, which says text. What else others have written there stays.
func encodeInto(text, dbDir string, db *Database, snapshot *QueryResult) (string, error) {
	fresh, err := EncodeDatabaseMarkdownRelative(dbDir, db, snapshot)
	if err != nil {
		return "", err
	}
	_, end := schemaSpan(text)
	if end == 0 {
		return fresh, nil
	}
	if _, _, _, le := SplitFrontmatter(text); le != "\n" {
		fresh = strings.ReplaceAll(fresh, "\n", le)
	}
	if _, to := snapshotSpan(text); to == 0 {
		_, freshEnd := schemaSpan(fresh)
		text = text[:end] + strings.TrimRight(fresh[freshEnd:], "\r\n") + text[end:]
	}
	text = withSpanOf(withSpanOf(text, fresh, schemaSpan), fresh, snapshotSpan)
	return withPage(withHeading(text, db.Title), db), nil
}

// headingLine is the heading of a database file.
func headingLine(title string) string {
	return "# " + strings.NewReplacer("\r", " ", "\n", " ").Replace(title)
}

// withHeading returns text, a database file, with title in its heading, which
// is the first one above the schema.
func withHeading(text, title string) string {
	_, body, _, _ := SplitFrontmatter(text)
	head, _, _ := strings.Cut(body, schemaStartMarker)
	at, was := findFirstH1Line(head)
	if was == "" || was == title || title == "" {
		return text
	}
	lines := strings.Split(body, "\n")
	end := ""
	if strings.HasSuffix(lines[at], "\r") {
		end = "\r"
	}
	lines[at] = headingLine(title) + end
	return strings.TrimSuffix(text, body) + strings.Join(lines, "\n")
}

// withPage returns text with the icon and the cover of db in its YAML.
func withPage(text string, db *Database) string {
	return ApplyFrontmatter(text, func(fm *FrontmatterDoc) { setPage(fm, db) })
}

// withSpanOf returns text with what other, another version of the same file,
// has in the span.
func withSpanOf(text, other string, span func(raw string) (from, to int)) string {
	from, to := span(text)
	otherFrom, otherTo := span(other)
	if to == 0 || otherTo == 0 {
		return text
	}
	return text[:from] + other[otherFrom:otherTo] + text[to:]
}

// schemaSpan is where the comment with the schema stands in raw, empty when
// there is none.
func schemaSpan(raw string) (from, to int) {
	from = strings.Index(raw, schemaStartMarker)
	if from < 0 {
		return 0, 0
	}
	size := strings.Index(raw[from:], schemaEndMarker)
	if size < 0 {
		return 0, 0
	}
	return from, from + size + len(schemaEndMarker)
}

// SnapshotMarkdown returns the generated GFM table between the snapshot markers.
func SnapshotMarkdown(raw string) string {
	from, to := snapshotSpan(raw)
	return strings.TrimSpace(raw[from:to])
}

// snapshotSpan is where the table between the snapshot markers stands in raw,
// empty when there is none. A marker begins a line, unlike the same words in
// a cell.
func snapshotSpan(raw string) (from, to int) {
	for end := len(raw); ; end = from {
		if from = strings.LastIndex(raw[:end], snapshotStartMarker); from < 0 {
			return 0, 0
		}
		if from == 0 || raw[from-1] == '\n' {
			break
		}
	}
	from += len(snapshotStartMarker)
	size := strings.Index(raw[from:], "\n"+snapshotEndMarker)
	if size < 0 {
		return 0, 0
	}
	return from, from + size + 1
}

// DecodeDatabaseMarkdown parses an amphibious .db.md document into a validated Database.
func DecodeDatabaseMarkdown(text string) (*Database, error) {
	fm, body, _, _ := SplitFrontmatter(text)

	startIdx := strings.Index(body, schemaStartMarker)
	if startIdx < 0 {
		return nil, errors.New("database: missing arcmd-db:schema block")
	}
	payloadStart := startIdx + len(schemaStartMarker)
	endRel := strings.Index(body[payloadStart:], schemaEndMarker)
	if endRel < 0 {
		return nil, errors.New("database: unterminated arcmd-db:schema block")
	}
	jsonText := strings.TrimSpace(body[payloadStart : payloadStart+endRel])
	if jsonText == "" {
		return nil, errors.New("database: empty arcmd-db:schema block")
	}

	var db Database
	dec := json.NewDecoder(bytes.NewBufferString(jsonText))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&db); err != nil {
		return nil, fmt.Errorf("database: decode schema: %w", err)
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("database: trailing data in schema block")
	}
	// A merge or another program may have left null where a row was.
	db.InlineRows = slices.DeleteFunc(db.InlineRows, func(r *Record) bool { return r == nil })

	if db.Title == "" {
		if h1 := extractFirstH1(body); h1 != "" {
			db.Title = h1
		}
	}
	if db.Icon == "" {
		if v, ok := fm.Get("icon"); ok && v.Scalar != "" {
			db.Icon = v.Scalar
		}
	}
	if db.Cover == "" {
		if v, ok := fm.Get("cover"); ok && v.Scalar != "" {
			db.Cover = v.Scalar
		}
		if db.Cover != "" {
			if v, ok := fm.Get("coverY"); ok {
				if y, err := strconv.ParseFloat(v.Scalar, 64); err == nil && y >= -1 && y <= 1 {
					db.CoverY = y
				}
			}
		}
	}

	if err := db.Validate(); err != nil {
		return nil, err
	}
	return &db, nil
}

func renderGFMSnapshot(dbDir string, db *Database, snapshot *QueryResult) string {
	cols := snapshotColumns(db, snapshot)
	rows := snapshotRows(db, snapshot)

	var b strings.Builder
	b.WriteByte('|')
	for _, col := range cols {
		b.WriteByte(' ')
		b.WriteString(escapeGFMCell(col.Name))
		b.WriteString(" |")
	}
	b.WriteByte('\n')

	b.WriteByte('|')
	for range cols {
		b.WriteString(" --- |")
	}
	b.WriteByte('\n')

	for _, rec := range rows {
		if rec == nil {
			continue
		}
		b.WriteByte('|')
		for _, col := range cols {
			b.WriteByte(' ')
			if col.Type == PropTitle {
				title := rec.Title
				if title == "" {
					title = "Untitled"
				}
				cell := escapeGFMCell(title)
				if rec.Path != "" {
					rel := relSlashPath(dbDir, rec.Path)
					cell = fmt.Sprintf("[%s](%s)", cell, encodeMarkdownLinkPath(rel))
				}
				b.WriteString(cell)
			} else {
				val := rec.ValueFor(col)
				b.WriteString(escapeGFMCell(FormatValue(col, val)))
			}
			b.WriteString(" |")
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func snapshotColumns(db *Database, snapshot *QueryResult) []Property {
	var view *ViewConfig
	if snapshot != nil && snapshot.ViewID != "" {
		view, _ = db.ViewByID(snapshot.ViewID)
	}
	if view == nil && db.ActiveView != "" {
		view, _ = db.ViewByID(db.ActiveView)
	}
	if view == nil && len(db.Views) > 0 {
		view = &db.Views[0]
	}

	if view == nil || len(view.Properties) == 0 {
		return slices.Clone(db.Properties)
	}

	var cols []Property
	seen := make(map[string]bool, len(view.Properties))
	for _, vp := range view.Properties {
		if !vp.Visible {
			continue
		}
		if p, idx := db.PropertyByID(vp.PropertyID); idx >= 0 && !seen[p.ID] {
			seen[p.ID] = true
			cols = append(cols, *p)
		}
	}
	if tp := db.TitleProperty(); tp != nil && !seen[tp.ID] {
		cols = append([]Property{*tp}, cols...)
	}
	if len(cols) == 0 {
		return slices.Clone(db.Properties)
	}
	return cols
}

func snapshotRows(db *Database, snapshot *QueryResult) []*Record {
	if snapshot == nil {
		return db.InlineRows
	}
	if len(snapshot.Rows) > 0 {
		return snapshot.Rows
	}
	if len(snapshot.Groups) == 0 {
		return nil
	}
	var rows []*Record
	seen := make(map[string]bool)
	var walk func([]RecordGroup)
	walk = func(groups []RecordGroup) {
		for _, g := range groups {
			for _, r := range g.Rows {
				if r != nil && !seen[r.ID] {
					seen[r.ID] = true
					rows = append(rows, r)
				}
			}
			if len(g.SubGroups) > 0 {
				walk(g.SubGroups)
			}
		}
	}
	walk(snapshot.Groups)
	return rows
}

func escapeGFMCell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "|", `\|`)
	s = strings.ReplaceAll(s, "\n", "<br>")
	return s
}

func relSlashPath(fromDir, targetPath string) string {
	fromDir = path.Clean(strings.TrimPrefix(strings.ReplaceAll(fromDir, `\`, "/"), "/"))
	targetPath = path.Clean(strings.TrimPrefix(strings.ReplaceAll(targetPath, `\`, "/"), "/"))
	if fromDir == "" || fromDir == "." {
		return targetPath
	}
	fromParts := strings.Split(fromDir, "/")
	toParts := strings.Split(targetPath, "/")
	common := 0
	for common < len(fromParts) && common < len(toParts) && fromParts[common] == toParts[common] {
		common++
	}
	var rel []string
	for i := common; i < len(fromParts); i++ {
		rel = append(rel, "..")
	}
	rel = append(rel, toParts[common:]...)
	if len(rel) == 0 {
		return "."
	}
	return strings.Join(rel, "/")
}

func encodeMarkdownLinkPath(rel string) string {
	parts := strings.Split(rel, "/")
	for i, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		parts[i] = url.PathEscape(seg)
	}
	return strings.Join(parts, "/")
}
