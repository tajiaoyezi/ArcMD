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
		if db.Icon != "" {
			fm.Set("icon", FMValue{Kind: FMScalar, Scalar: db.Icon})
		}
		if db.Cover != "" {
			fm.Set("cover", FMValue{Kind: FMScalar, Scalar: db.Cover})
			if db.CoverY != 0 {
				fm.Set("coverY", FMValue{Kind: FMNumber, Number: db.CoverY})
			}
		}
		out.WriteString("---\n")
		out.WriteString(fm.Format())
		out.WriteString("\n---\n\n")
	}

	out.WriteString("# ")
	out.WriteString(db.Title)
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

// SnapshotMarkdown returns the generated GFM table between the snapshot markers.
func SnapshotMarkdown(raw string) string {
	from, to := snapshotSpan(raw)
	return strings.TrimSpace(raw[from:to])
}

// snapshotSpan is where the table between the snapshot markers stands in raw,
// empty when there is none.
func snapshotSpan(raw string) (from, to int) {
	start := strings.LastIndex(raw, snapshotStartMarker)
	if start < 0 {
		return 0, 0
	}
	from = start + len(snapshotStartMarker)
	size := strings.Index(raw[from:], snapshotEndMarker)
	if size < 0 {
		return 0, 0
	}
	return from, from + size
}

// withSnapshotOf returns text with the table of other, another version of the
// same file.
func withSnapshotOf(text, other string) string {
	from, to := snapshotSpan(text)
	otherFrom, otherTo := snapshotSpan(other)
	if to == 0 || otherTo == 0 {
		return text
	}
	return text[:from] + other[otherFrom:otherTo] + text[to:]
}

// MergeTexts returns three versions of a database file as they are merged:
// alike in what ArcMD writes there for the records. The table is made from them
// and never read back, and that a record came or went on both sides is nothing
// to ask about the order of the rows. base is empty when nobody knows what both
// sides started from.
func MergeTexts(base, local, remote string) (string, string, string) {
	base, remote = withSnapshotOf(base, local), withSnapshotOf(remote, local)
	texts := [3]string{base, local, remote}
	var dbs [3]*Database
	var schemas [3]string
	for i, text := range texts {
		if i == 0 && text == "" {
			continue
		}
		var err error
		if dbs[i], err = DecodeDatabaseMarkdown(text); err != nil {
			return base, local, remote
		}
		if schemas[i], err = encodeSchema(dbs[i]); err != nil || !strings.Contains(text, schemas[i]) {
			return base, local, remote // written by hand
		}
	}
	for i := range dbs[1].Views {
		view := &dbs[1].Views[i]
		was, _ := dbs[0].ViewByID(view.ID)
		other, _ := dbs[2].ViewByID(view.ID)
		if was == nil {
			was = &ViewConfig{} // it is new on both sides
		}
		if other == nil {
			continue
		}
		if order, ok := mergeOrders(was.ManualOrder, view.ManualOrder, other.ManualOrder); ok {
			was.ManualOrder, view.ManualOrder, other.ManualOrder = order, order, order
		}
	}
	for i := range texts {
		if dbs[i] == nil {
			continue
		}
		schema, err := encodeSchema(dbs[i])
		if err != nil {
			return base, local, remote
		}
		texts[i] = strings.Replace(texts[i], schemas[i], schema, 1)
	}
	return texts[0], texts[1], texts[2]
}

// mergeOrders puts the rows of two views in one order: as the side has them
// that moved some, with those the other one added, and without those it
// deleted. Where both moved rows, that is not for ArcMD to decide.
func mergeOrders(base, local, remote []string) ([]string, bool) {
	set := func(ids []string) map[string]bool {
		in := make(map[string]bool, len(ids))
		for _, id := range ids {
			in[id] = true
		}
		return in
	}
	inBase, inLocal, inRemote := set(base), set(local), set(remote)
	common := func(ids []string, other map[string]bool) []string {
		return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !other[id] })
	}
	order, other, inOrder, inOther := local, remote, inLocal, inRemote
	switch {
	case slices.Equal(common(local, inRemote), common(remote, inLocal)):
	case len(base) > 0 && slices.Equal(common(remote, inBase), common(base, inRemote)):
	case len(base) > 0 && slices.Equal(common(local, inBase), common(base, inLocal)):
		order, other, inOrder, inOther = remote, local, inRemote, inLocal
	default:
		return nil, false
	}
	added := map[string][]string{} // by the row before
	before := ""
	for _, id := range other {
		if inOrder[id] {
			before = id
		} else if !inBase[id] {
			added[before] = append(added[before], id)
		}
	}
	var out []string
	next := added[""]
	for _, id := range order {
		if inOther[id] {
			out = append(out, next...)
			next = added[id]
		} else if inBase[id] {
			continue
		}
		out = append(out, id)
	}
	return append(out, next...), true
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
