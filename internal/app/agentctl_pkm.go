package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"math"
	"math/big"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/bookdoc"
	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/fontlib"
	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/mdz"
	"github.com/Ciao1019/ArcMD/internal/pdf"
	"github.com/Ciao1019/ArcMD/internal/pdfdoc"
	"github.com/Ciao1019/ArcMD/internal/plugin"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/templates"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/Ciao1019/ArcMD/internal/wiki"
	"github.com/egoist/mygo/ui"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// ---------------------------------------------------------------------------
// Shared helpers for PKM control actions
// ---------------------------------------------------------------------------

// resolveDocForControl resolves a document path from either "path" or "file"
// parameters. When both are empty and defaultActive is true, it falls back to
// the live active document (or the space's LastOpen document when headless).
// It also supports Obsidian-style title lookup (e.g. file="Architecture").
func (a *App) resolveDocForControl(spaceArg, pathArg, fileArg string, defaultActive bool) (*space.Space, string, error) {
	raw := strings.TrimSpace(pathArg)
	if raw == "" {
		raw = strings.TrimSpace(fileArg)
	}
	if raw == "" {
		if !defaultActive {
			return nil, "", errors.New("document path is required")
		}
		if strings.TrimSpace(spaceArg) == "" && a.doc != nil && a.doc.loadErr == nil && a.doc.space != nil {
			return a.doc.space, a.doc.rel, nil
		}
		sp, err := a.resolveTargetSpace(spaceArg)
		if err != nil {
			return nil, "", err
		}
		if a.doc != nil && a.doc.loadErr == nil && a.doc.space != nil && a.doc.space.ID == sp.ID {
			return sp, a.doc.rel, nil
		}
		if sp.LastOpen != "" && a.exists(sp, sp.LastOpen) {
			return sp, sp.LastOpen, nil
		}
		return nil, "", errors.New("no active document (specify path or file)")
	}

	sp, err := a.resolveTargetSpace(spaceArg)
	if err != nil {
		return nil, "", err
	}
	rel, normErr := normalizeDocRel(sp, raw)
	if normErr == nil && (a.exists(sp, rel) || a.residentDocument(sp.ID, rel) != nil) {
		return sp, rel, nil
	}

	// Obsidian-style lookup by note title or filename when no directory slash is given.
	cleanedRaw := strings.TrimPrefix(strings.ReplaceAll(raw, `\`, "/"), "/")
	if !strings.Contains(cleanedRaw, "/") {
		docs := allDocPathsInSpace(sp)
		var baseMatch, titleMatch string
		for _, p := range docs {
			if strings.EqualFold(path.Base(p), cleanedRaw) || strings.EqualFold(path.Base(p), cleanedRaw+".md") {
				if baseMatch == "" {
					baseMatch = p
				}
			}
			if wiki.Same(vault.Title(p), cleanedRaw) {
				if titleMatch == "" {
					titleMatch = p
				}
			}
		}
		if baseMatch != "" {
			return sp, baseMatch, nil
		}
		if titleMatch != "" {
			return sp, titleMatch, nil
		}
	}

	if normErr != nil {
		return nil, "", normErr
	}
	return sp, rel, nil
}

func allDocPathsInSpace(sp *space.Space) []string {
	if sp == nil {
		return nil
	}
	if sp.IsExternal() {
		out := make([]string, 0, len(sp.ExternalFiles))
		for rel := range sp.ExternalFiles {
			out = append(out, rel)
		}
		slices.Sort(out)
		return out
	}
	docs, err := vault.List(sp.Root)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(docs))
	for _, d := range docs {
		out = append(out, d.Path)
	}
	slices.Sort(out)
	return out
}

func markdownDocPathsInSpace(sp *space.Space) []string {
	all := allDocPathsInSpace(sp)
	out := make([]string, 0, len(all))
	for _, rel := range all {
		if docKind(rel) == "markdown" {
			out = append(out, rel)
		}
	}
	return out
}

func splitNormalizedLines(source string) []string {
	norm := strings.ReplaceAll(strings.ReplaceAll(source, "\r\n", "\n"), "\r", "\n")
	if norm == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(norm, "\n"), "\n")
}

// walkMarkdownBodyLines iterates over 1-based line numbers outside YAML
// frontmatter and fenced code/math blocks, tracking the active ATX heading.
func walkMarkdownBodyLines(source string, fn func(lineNum int, line string, heading string)) {
	lines := splitNormalizedLines(source)
	if len(lines) == 0 {
		return
	}
	startIdx := 0
	if strings.TrimSpace(lines[0]) == "---" {
		for i := 1; i < len(lines); i++ {
			t := strings.TrimSpace(lines[i])
			if t == "---" || t == "..." {
				startIdx = i + 1
				break
			}
		}
	}
	fence := ""
	currentHeading := ""
	for i := startIdx; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if f := fenceMarker(trimmed); f != "" {
			if fence == "" {
				fence = f
			} else if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, string(fence[0])) == "" {
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		if _, title, ok := parseATXHeading(trimmed); ok {
			currentHeading = title
		}
		fn(i+1, line, currentHeading)
	}
}

func countMarkdownWords(text string) int {
	_, body, _, _ := database.SplitFrontmatter(text)
	han, words := 0, 0
	inWord := false
	for _, r := range body {
		switch {
		case unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r):
			han++
			inWord = false
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if !inWord {
				words++
				inWord = true
			}
		default:
			inWord = false
		}
	}
	return han + words
}

// ---------------------------------------------------------------------------
// 1. Daily Notes: daily.info, daily.read, daily.append, daily.prepend
// ---------------------------------------------------------------------------

func (a *App) dailyNotePath(sp *space.Space, now time.Time) (rel string, exists bool) {
	templates.English = i18n.English()
	templates.Traditional = i18n.Traditional()
	canonical := templates.PathFor(now)
	candidates := []string{canonical, strings.TrimSuffix(canonical, ".md") + ".arcmd"}
	for _, cand := range candidates {
		if a.residentDocument(sp.ID, cand) != nil {
			return cand, true
		}
		if full, err := vault.Resolve(sp.Root, cand); err == nil {
			if info, stErr := os.Stat(full); stErr == nil && info.Mode().IsRegular() {
				return cand, true
			}
		}
	}
	return canonical, false
}

func (a *App) ensureDailyForControl(sp *space.Space, now time.Time) (rel string, created bool, err error) {
	if sp.IsExternal() {
		return "", false, errors.New("daily notes are not supported in External space")
	}
	if existing, ok := a.dailyNotePath(sp, now); ok {
		return existing, false, nil
	}
	templates.English = i18n.English()
	templates.Traditional = i18n.Traditional()
	rel = templates.PathFor(now)

	var tmplDoc *model.Document
	if t, ok := templates.FindDaily(a.spaceTemplates(sp)); ok {
		tmplDoc, _ = readTemplate(sp, t)
	}
	doc := templates.Daily(tmplDoc, now)
	if err := doc.Validate(); err != nil {
		return "", false, err
	}
	initial := a.formatNewMarkdown(editor.ExportMarkdown(doc))
	full, err := vault.Resolve(sp.Root, rel)
	if err != nil {
		return "", false, err
	}
	if err := fsutil.CreateFileAtomic(full, []byte(initial), 0o644); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return rel, false, nil
		}
		return "", false, err
	}
	_ = history.Record(a.historyRoot(sp), rel, initial, now, false)
	a.noteExternalWrite(sp, rel)
	return rel, true, nil
}

func (a *App) ctlDailyInfo(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, err := a.resolveTargetSpace(p.Space)
	if err != nil {
		return nil, err
	}
	if sp.IsExternal() {
		return nil, errors.New("daily notes are not supported in External space")
	}
	now := today()
	rel, exists := a.dailyNotePath(sp, now)
	return map[string]any{
		"space":  sp.Name,
		"path":   rel,
		"date":   templates.DailyName(now),
		"exists": exists,
	}, nil
}

func (a *App) ctlDailyRead(raw []byte) (any, error) {
	var p struct {
		Space           string `json:"space"`
		StartLine       int    `json:"startLine"`
		EndLine         int    `json:"endLine"`
		WithLineNumbers bool   `json:"withLineNumbers"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, err := a.resolveTargetSpace(p.Space)
	if err != nil {
		return nil, err
	}
	if sp.IsExternal() {
		return nil, errors.New("daily notes are not supported in External space")
	}
	now := today()
	rel, exists := a.dailyNotePath(sp, now)
	if !exists {
		return nil, fmt.Errorf("today's daily note does not exist: %s", rel)
	}
	text, dirty, err := a.readMarkdownForControl(sp, rel)
	if err != nil {
		return nil, err
	}
	totalLines, sliced := sliceTextLines(text, p.StartLine, p.EndLine, p.WithLineNumbers)
	return map[string]any{
		"space":      sp.Name,
		"path":       rel,
		"date":       templates.DailyName(now),
		"title":      vault.Title(rel),
		"dirty":      dirty,
		"totalLines": totalLines,
		"content":    sliced,
	}, nil
}

func (a *App) ctlDailyWrite(raw []byte, prepend bool) (any, error) {
	var p struct {
		Space   string `json:"space"`
		Content string `json:"content"`
		Heading string `json:"heading"`
		Open    bool   `json:"open"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, err := a.resolveTargetSpace(p.Space)
	if err != nil {
		return nil, err
	}
	now := today()
	rel, created, err := a.ensureDailyForControl(sp, now)
	if err != nil {
		return nil, err
	}
	cur, _, err := a.readMarkdownForControl(sp, rel)
	if err != nil {
		return nil, err
	}
	next := cur
	if strings.TrimSpace(p.Content) != "" {
		next, err = insertMarkdownChunk(cur, p.Content, p.Heading, prepend)
		if err != nil {
			return nil, err
		}
		if err := a.commitMarkdownForControl(sp, rel, next); err != nil {
			return nil, err
		}
	}
	if created || p.Open {
		a.finishDocPostActions(sp, rel, false, false, p.Open)
	}
	return map[string]any{
		"space":      sp.Name,
		"path":       rel,
		"date":       templates.DailyName(now),
		"created":    created,
		"totalLines": len(splitNormalizedLines(next)),
	}, nil
}

// ---------------------------------------------------------------------------
// 2. Tasks: tasks.list, tasks.update
// ---------------------------------------------------------------------------

type taskItem struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Text    string `json:"text"`
	Status  string `json:"status"`
	Done    bool   `json:"done"`
	Heading string `json:"heading,omitempty"`
}

func parseTaskLine(line string) (status rune, text string, statusStart, statusEnd int, ok bool) {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	// Optional blockquote markers (`> `).
	for i < len(line) && line[i] == '>' {
		i++
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
	}
	if i >= len(line) {
		return 0, "", 0, 0, false
	}
	// Unordered list marker (-, *, +) or ordered list marker (1. / 1)).
	if line[i] == '-' || line[i] == '*' || line[i] == '+' {
		i++
	} else if line[i] >= '0' && line[i] <= '9' {
		for i < len(line) && line[i] >= '0' && line[i] <= '9' {
			i++
		}
		if i >= len(line) || (line[i] != '.' && line[i] != ')') {
			return 0, "", 0, 0, false
		}
		i++
	} else {
		return 0, "", 0, 0, false
	}
	if i >= len(line) || (line[i] != ' ' && line[i] != '\t') {
		return 0, "", 0, 0, false
	}
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) || line[i] != '[' {
		return 0, "", 0, 0, false
	}
	statusStart = i + 1
	if statusStart >= len(line) {
		return 0, "", 0, 0, false
	}
	r, w := utf8.DecodeRuneInString(line[statusStart:])
	if r == utf8.RuneError && w == 1 || r == ']' || r == '\n' || r == '\r' {
		return 0, "", 0, 0, false
	}
	statusEnd = statusStart + w
	if statusEnd >= len(line) || line[statusEnd] != ']' {
		return 0, "", 0, 0, false
	}
	after := statusEnd + 1
	if after < len(line) && line[after] != ' ' && line[after] != '\t' {
		return 0, "", 0, 0, false
	}
	return r, strings.TrimSpace(line[after:]), statusStart, statusEnd, true
}

func isTaskDoneStatus(r rune) bool {
	return r == 'x' || r == 'X'
}

func matchesTaskFilter(r rune, filter string) bool {
	f := strings.TrimSpace(filter)
	if f == "" || strings.EqualFold(f, "all") {
		return true
	}
	switch strings.ToLower(f) {
	case "todo", "open", "unchecked":
		return r == ' '
	case "done", "completed", "checked":
		return isTaskDoneStatus(r)
	}
	if utf8.RuneCountInString(f) == 1 {
		want, _ := utf8.DecodeRuneInString(f)
		if want == 'x' || want == 'X' {
			return isTaskDoneStatus(r)
		}
		return r == want
	}
	return false
}

func (a *App) ctlTasksList(raw []byte) (any, error) {
	var p struct {
		Space  string `json:"space"`
		Path   string `json:"path"`
		File   string `json:"file"`
		Daily  bool   `json:"daily"`
		Status string `json:"status"`
		Query  string `json:"query"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, err := a.resolveTargetSpace(p.Space)
	if err != nil {
		return nil, err
	}

	var targets []string
	if p.Daily {
		if sp.IsExternal() {
			return nil, errors.New("daily notes are not supported in External space")
		}
		rel, exists := a.dailyNotePath(sp, today())
		if exists {
			targets = []string{rel}
		}
	} else if strings.TrimSpace(p.Path) != "" || strings.TrimSpace(p.File) != "" {
		var rel string
		sp, rel, err = a.resolveDocForControl(p.Space, p.Path, p.File, false)
		if err != nil {
			return nil, err
		}
		targets = []string{rel}
	} else {
		targets = markdownDocPathsInSpace(sp)
	}

	q := strings.ToLower(strings.TrimSpace(p.Query))
	tasks := make([]taskItem, 0)
	doneCount := 0
	todoCount := 0

	for _, rel := range targets {
		src, _, rErr := a.readMarkdownForControl(sp, rel)
		if rErr != nil {
			if len(targets) == 1 {
				return nil, rErr
			}
			continue
		}
		walkMarkdownBodyLines(src, func(lineNum int, line string, heading string) {
			st, txt, _, _, ok := parseTaskLine(line)
			if !ok {
				return
			}
			if !matchesTaskFilter(st, p.Status) {
				return
			}
			if q != "" {
				hay := strings.ToLower(txt + " " + heading + " " + rel)
				if !strings.Contains(hay, q) {
					return
				}
			}
			done := isTaskDoneStatus(st)
			if done {
				doneCount++
			} else if st == ' ' {
				todoCount++
			}
			tasks = append(tasks, taskItem{
				Path:    rel,
				Line:    lineNum,
				Text:    txt,
				Status:  string(st),
				Done:    done,
				Heading: heading,
			})
		})
	}

	return map[string]any{
		"space":     sp.Name,
		"count":     len(tasks),
		"doneCount": doneCount,
		"todoCount": todoCount,
		"tasks":     tasks,
	}, nil
}

func (a *App) ctlTasksUpdate(raw []byte) (any, error) {
	var p struct {
		Space  string `json:"space"`
		Path   string `json:"path"`
		File   string `json:"file"`
		Daily  bool   `json:"daily"`
		Line   int    `json:"line"`
		Op     string `json:"op"`
		Status string `json:"status"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.Line <= 0 {
		return nil, errors.New("line (1-based) is required")
	}

	var sp *space.Space
	var rel string
	var err error
	if p.Daily {
		sp, err = a.resolveTargetSpace(p.Space)
		if err != nil {
			return nil, err
		}
		if sp.IsExternal() {
			return nil, errors.New("daily notes are not supported in External space")
		}
		var exists bool
		rel, exists = a.dailyNotePath(sp, today())
		if !exists {
			return nil, fmt.Errorf("today's daily note does not exist: %s", rel)
		}
	} else {
		sp, rel, err = a.resolveDocForControl(p.Space, p.Path, p.File, true)
		if err != nil {
			return nil, err
		}
	}
	if docKind(rel) != "markdown" {
		return nil, fmt.Errorf("%s is not a markdown document", rel)
	}

	src, _, err := a.readMarkdownForControl(sp, rel)
	if err != nil {
		return nil, err
	}
	lines := splitNormalizedLines(src)
	if p.Line > len(lines) {
		return nil, fmt.Errorf("line %d out of range (document has %d lines)", p.Line, len(lines))
	}

	// Verify target line is a task outside frontmatter and code fences.
	var found bool
	var curStatus rune
	var taskText string
	var stStart, stEnd int
	walkMarkdownBodyLines(src, func(lineNum int, line string, _ string) {
		if lineNum != p.Line {
			return
		}
		st, txt, s0, s1, ok := parseTaskLine(line)
		if ok {
			found = true
			curStatus = st
			taskText = txt
			stStart = s0
			stEnd = s1
		}
	})
	if !found {
		return nil, fmt.Errorf("line %d of %s is not a markdown task item", p.Line, rel)
	}

	op := strings.ToLower(strings.TrimSpace(p.Op))
	if op == "" {
		if p.Status != "" {
			op = "set"
		} else {
			op = "toggle"
		}
	}

	var nextStatus rune
	switch op {
	case "toggle":
		if isTaskDoneStatus(curStatus) {
			nextStatus = ' '
		} else {
			nextStatus = 'x'
		}
	case "done":
		nextStatus = 'x'
	case "todo":
		nextStatus = ' '
	case "set":
		if p.Status == "" {
			nextStatus = ' '
		} else if utf8.RuneCountInString(p.Status) != 1 {
			return nil, fmt.Errorf("status must be a single character, got %q", p.Status)
		} else {
			nextStatus, _ = utf8.DecodeRuneInString(p.Status)
			if nextStatus == ']' || nextStatus == '\n' || nextStatus == '\r' {
				return nil, fmt.Errorf("invalid task status character %q", p.Status)
			}
		}
	default:
		return nil, fmt.Errorf("unknown task op %q (use toggle, done, todo, or set)", p.Op)
	}

	origLine := lines[p.Line-1]
	lines[p.Line-1] = origLine[:stStart] + string(nextStatus) + origLine[stEnd:]
	nextText := ensureTrailingNewlineStr(strings.Join(lines, "\n"))
	if err := a.commitMarkdownForControl(sp, rel, nextText); err != nil {
		return nil, err
	}

	return map[string]any{
		"space":  sp.Name,
		"path":   rel,
		"line":   p.Line,
		"text":   taskText,
		"status": string(nextStatus),
		"done":   isTaskDoneStatus(nextStatus),
	}, nil
}

// ---------------------------------------------------------------------------
// 3. Tags & Wiki Links / Graph Health
// ---------------------------------------------------------------------------

type tagSummary struct {
	Name  string   `json:"name"`
	Count int      `json:"count"`
	Files []string `json:"files"`
}

func extractDocTags(source string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(raw string) {
		name := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
		if name == "" {
			return
		}
		key := strings.ToLower(name)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, name)
	}
	fm, _, hasFM, _ := database.SplitFrontmatter(source)
	if hasFM {
		for _, k := range []string{"tags", "tag"} {
			if fv, ok := fm.Get(k); ok {
				if fv.Kind == database.FMList {
					for _, item := range fv.List {
						add(item)
					}
				} else if fv.Scalar != "" {
					for _, item := range strings.Split(fv.Scalar, ",") {
						add(item)
					}
				}
			}
		}
	}
	walkMarkdownBodyLines(source, func(_ int, line string, _ string) {
		stripped := stripInlineCodeSpans(line)
		for _, t := range wiki.Tags(stripped) {
			add(t.Name)
		}
	})
	return out
}

func stripInlineCodeSpans(line string) string {
	if !strings.ContainsRune(line, '`') {
		return line
	}
	var b strings.Builder
	b.Grow(len(line))
	for i := 0; i < len(line); {
		if line[i] != '`' {
			b.WriteByte(line[i])
			i++
			continue
		}
		j := i
		for j < len(line) && line[j] == '`' {
			j++
		}
		ticks := j - i
		closeIdx := strings.Index(line[j:], strings.Repeat("`", ticks))
		if closeIdx < 0 {
			b.WriteString(line[i:])
			break
		}
		b.WriteByte(' ')
		i = j + closeIdx + ticks
	}
	return b.String()
}

func (a *App) ctlTagsList(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
		Path  string `json:"path"`
		File  string `json:"file"`
		Tag   string `json:"tag"`
		Sort  string `json:"sort"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, err := a.resolveTargetSpace(p.Space)
	if err != nil {
		return nil, err
	}
	var docs []string
	if strings.TrimSpace(p.Path) != "" || strings.TrimSpace(p.File) != "" {
		var rel string
		sp, rel, err = a.resolveDocForControl(p.Space, p.Path, p.File, false)
		if err != nil {
			return nil, err
		}
		docs = []string{rel}
	} else {
		docs = markdownDocPathsInSpace(sp)
	}

	filterTag := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(p.Tag), "#")))
	type acc struct {
		name  string
		files []string
	}
	byKey := map[string]*acc{}
	for _, rel := range docs {
		src, _, rErr := a.readMarkdownForControl(sp, rel)
		if rErr != nil {
			if len(docs) == 1 {
				return nil, rErr
			}
			continue
		}
		for _, tag := range extractDocTags(src) {
			low := strings.ToLower(tag)
			if filterTag != "" && low != filterTag && !strings.HasPrefix(low, filterTag+"/") {
				continue
			}
			entry := byKey[low]
			if entry == nil {
				entry = &acc{name: tag}
				byKey[low] = entry
			}
			entry.files = append(entry.files, rel)
		}
	}

	tags := make([]tagSummary, 0, len(byKey))
	for _, entry := range byKey {
		slices.Sort(entry.files)
		tags = append(tags, tagSummary{
			Name:  entry.name,
			Count: len(entry.files),
			Files: entry.files,
		})
	}
	sortMode := strings.ToLower(strings.TrimSpace(p.Sort))
	if sortMode == "name" {
		slices.SortFunc(tags, func(x, y tagSummary) int {
			return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
		})
	} else {
		slices.SortFunc(tags, func(x, y tagSummary) int {
			if d := y.Count - x.Count; d != 0 {
				return d
			}
			return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
		})
	}

	return map[string]any{
		"space": sp.Name,
		"count": len(tags),
		"tags":  tags,
	}, nil
}

type outgoingLinkItem struct {
	Target   string `json:"target"`
	Label    string `json:"label"`
	Heading  string `json:"heading,omitempty"`
	Embed    bool   `json:"embed"`
	Line     int    `json:"line"`
	Resolved string `json:"resolved,omitempty"`
	Exists   bool   `json:"exists"`
}

func extractWikiRefsFromSource(source string) []outgoingLinkItem {
	var out []outgoingLinkItem
	walkMarkdownBodyLines(source, func(lineNum int, line string, _ string) {
		clean := stripInlineCodeSpans(line)
		// Parse all [[...]] and ![[...]] occurrences in order.
		for i := 0; i < len(clean); {
			at := strings.Index(clean[i:], "[[")
			if at < 0 {
				break
			}
			start := i + at
			rest := clean[start+2:]
			end := strings.Index(rest, "]]")
			if end < 0 {
				break
			}
			inner := rest[:end]
			if strings.ContainsAny(inner, "[]\n") {
				i = start + 1
				continue
			}
			embed := start > 0 && clean[start-1] == '!'
			targetPart, aliasPart, hasAlias := strings.Cut(inner, "|")
			target, heading, _ := strings.Cut(targetPart, "#")
			target = strings.TrimSpace(target)
			heading = strings.TrimSpace(heading)
			label := target
			if hasAlias && strings.TrimSpace(aliasPart) != "" {
				label = strings.TrimSpace(aliasPart)
			}
			if target != "" {
				out = append(out, outgoingLinkItem{
					Target:  target,
					Label:   label,
					Heading: heading,
					Embed:   embed,
					Line:    lineNum,
				})
			}
			i = start + 2 + end + 2
		}
	})
	return out
}

type spaceDocIndex struct {
	sp       *space.Space
	allPaths []string
	mdPaths  []string
	pages    wiki.Catalog
}

func buildSpaceDocIndex(sp *space.Space) *spaceDocIndex {
	all := allDocPathsInSpace(sp)
	md := make([]string, 0, len(all))
	idx := &spaceDocIndex{
		sp:       sp,
		allPaths: all,
		pages:    wiki.Catalog{},
	}
	for _, p := range all {
		if docKind(p) == "markdown" {
			md = append(md, p)
		}
		idx.pages.Add(wiki.Page{Space: sp.ID, Path: p, Title: vault.Title(p)})
	}
	idx.mdPaths = md
	return idx
}

func (idx *spaceDocIndex) resolve(fromRel, target string, isEmbed bool) (resolved string, exists bool) {
	// CLI input historically accepts Windows separators. Embeds retain
	// their root-first lookup, independent of bare wikilink title ranking.
	target = strings.ReplaceAll(strings.TrimSpace(target), `\`, "/")
	t := strings.TrimPrefix(target, "/")
	if t == "" {
		return "", false
	}
	if isEmbed && !strings.HasPrefix(target, "/") {
		if p, ok := idx.pages.Resolve(idx.sp.ID, fromRel, "/"+target); ok {
			return p.Path, true
		}
	}
	if p, ok := idx.pages.Resolve(idx.sp.ID, fromRel, target); ok {
		return p.Path, true
	}
	if isEmbed && idx.sp != nil {
		if full, err := resolveSpaceImage(idx.sp, fromRel, t); err == nil {
			if info, stErr := os.Stat(full); stErr == nil && !info.IsDir() {
				if !idx.sp.IsExternal() {
					if rel, relErr := filepath.Rel(idx.sp.Root, full); relErr == nil && filepath.IsLocal(rel) {
						return filepath.ToSlash(rel), true
					}
				}
				return t, true
			}
		}
	}
	return "", false
}

func (a *App) ctlLinksOutgoing(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
		Path  string `json:"path"`
		File  string `json:"file"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, rel, err := a.resolveDocForControl(p.Space, p.Path, p.File, true)
	if err != nil {
		return nil, err
	}
	src, _, err := a.readMarkdownForControl(sp, rel)
	if err != nil {
		return nil, err
	}
	idx := buildSpaceDocIndex(sp)
	refs := extractWikiRefsFromSource(src)
	for i := range refs {
		res, ok := idx.resolve(rel, refs[i].Target, refs[i].Embed)
		refs[i].Resolved = res
		refs[i].Exists = ok
	}
	if refs == nil {
		refs = []outgoingLinkItem{}
	}
	return map[string]any{
		"space": sp.Name,
		"path":  rel,
		"count": len(refs),
		"links": refs,
	}, nil
}

type backlinkItem struct {
	Path    string `json:"path"`
	Title   string `json:"title"`
	Line    int    `json:"line"`
	Snippet string `json:"snippet"`
}

func (a *App) ctlLinksBacklinks(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
		Path  string `json:"path"`
		File  string `json:"file"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, rel, err := a.resolveDocForControl(p.Space, p.Path, p.File, true)
	if err != nil {
		return nil, err
	}
	idx := buildSpaceDocIndex(sp)
	backlinks := make([]backlinkItem, 0)
	for _, docPath := range idx.mdPaths {
		if docPath == rel {
			continue
		}
		src, _, rErr := a.readMarkdownForControl(sp, docPath)
		if rErr != nil {
			continue
		}
		lines := splitNormalizedLines(src)
		seenLine := map[int]bool{}
		for _, ref := range extractWikiRefsFromSource(src) {
			if resolved, ok := idx.resolve(docPath, ref.Target, ref.Embed); ok && resolved == rel {
				seenLine[ref.Line] = true
			}
		}
		if !sp.IsExternal() && strings.Contains(src, "](") {
			walkMarkdownBodyLines(src, func(lineNum int, line, _ string) {
				editor.VisitMarkdownLineLinks(line, func(_, _ int, href string) {
					if dest, _, ok := (&document{space: sp, rel: docPath}).resolveLink(href); ok && dest == rel {
						seenLine[lineNum] = true
					}
				})
			})
		}
		for i, line := range lines {
			if seenLine[i+1] {
				backlinks = append(backlinks, backlinkItem{Path: docPath, Title: vault.Title(docPath), Line: i + 1, Snippet: strings.TrimSpace(line)})
			}
		}
	}
	return map[string]any{
		"space":     sp.Name,
		"path":      rel,
		"title":     vault.Title(rel),
		"count":     len(backlinks),
		"backlinks": backlinks,
	}, nil
}

type unresolvedLinkItem struct {
	Target string   `json:"target"`
	Count  int      `json:"count"`
	Files  []string `json:"files"`
}

func (a *App) ctlLinksUnresolved(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, err := a.resolveTargetSpace(p.Space)
	if err != nil {
		return nil, err
	}
	idx := buildSpaceDocIndex(sp)
	type acc struct {
		target string
		count  int
		files  map[string]bool
	}
	missing := map[string]*acc{}
	for _, docPath := range idx.mdPaths {
		src, _, rErr := a.readMarkdownForControl(sp, docPath)
		if rErr != nil {
			continue
		}
		for _, ref := range extractWikiRefsFromSource(src) {
			if _, ok := idx.resolve(docPath, ref.Target, ref.Embed); ok {
				continue
			}
			key := strings.ToLower(ref.Target)
			entry := missing[key]
			if entry == nil {
				entry = &acc{target: ref.Target, files: map[string]bool{}}
				missing[key] = entry
			}
			entry.count++
			entry.files[docPath] = true
		}
	}
	out := make([]unresolvedLinkItem, 0, len(missing))
	for _, entry := range missing {
		files := make([]string, 0, len(entry.files))
		for f := range entry.files {
			files = append(files, f)
		}
		slices.Sort(files)
		out = append(out, unresolvedLinkItem{
			Target: entry.target,
			Count:  entry.count,
			Files:  files,
		})
	}
	slices.SortFunc(out, func(x, y unresolvedLinkItem) int {
		if d := y.Count - x.Count; d != 0 {
			return d
		}
		return strings.Compare(strings.ToLower(x.Target), strings.ToLower(y.Target))
	})
	return map[string]any{
		"space":      sp.Name,
		"count":      len(out),
		"unresolved": out,
	}, nil
}

func (a *App) ctlLinksOrphans(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, err := a.resolveTargetSpace(p.Space)
	if err != nil {
		return nil, err
	}
	idx := buildSpaceDocIndex(sp)
	incoming := make(map[string]int, len(idx.mdPaths))
	for _, docPath := range idx.mdPaths {
		src, _, rErr := a.readMarkdownForControl(sp, docPath)
		if rErr != nil {
			continue
		}
		for _, ref := range extractWikiRefsFromSource(src) {
			resolved, ok := idx.resolve(docPath, ref.Target, ref.Embed)
			if ok && resolved != docPath {
				incoming[resolved]++
			}
		}
	}
	orphans := make([]string, 0)
	for _, docPath := range idx.mdPaths {
		if incoming[docPath] == 0 {
			orphans = append(orphans, docPath)
		}
	}
	return map[string]any{
		"space": sp.Name,
		"count": len(orphans),
		"files": orphans,
	}, nil
}

func (a *App) ctlLinksDeadends(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, err := a.resolveTargetSpace(p.Space)
	if err != nil {
		return nil, err
	}
	idx := buildSpaceDocIndex(sp)
	deadends := make([]string, 0)
	for _, docPath := range idx.mdPaths {
		src, _, rErr := a.readMarkdownForControl(sp, docPath)
		if rErr != nil {
			continue
		}
		if len(extractWikiRefsFromSource(src)) == 0 {
			deadends = append(deadends, docPath)
		}
	}
	return map[string]any{
		"space": sp.Name,
		"count": len(deadends),
		"files": deadends,
	}, nil
}

// ---------------------------------------------------------------------------
// 4. Frontmatter Properties & Aliases
// ---------------------------------------------------------------------------

type docPropertyItem struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value any    `json:"value"`
}

type vaultPropertySummary struct {
	Name  string   `json:"name"`
	Type  string   `json:"type"`
	Count int      `json:"count"`
	Files []string `json:"files"`
}

func fmValueTypeAndAny(v database.FMValue) (string, any) {
	switch v.Kind {
	case database.FMBool:
		return "boolean", v.Bool
	case database.FMNumber:
		return "number", v.Number
	case database.FMList:
		if v.List == nil {
			return "list", []string{}
		}
		return "list", slices.Clone(v.List)
	default:
		return "text", v.Scalar
	}
}

func extractFrontmatterKeys(fm *database.FrontmatterDoc) []string {
	if fm == nil || fm.IsEmpty() {
		return nil
	}
	formatted := fm.Format()
	if formatted == "" {
		return nil
	}
	var keys []string
	seen := map[string]bool{}
	for _, line := range strings.Split(formatted, "\n") {
		if len(line) == 0 || line[0] == ' ' || line[0] == '\t' || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		rawKey, after, ok := strings.Cut(line, ":")
		if !ok || (after != "" && after[0] != ' ' && after[0] != '\t') {
			continue
		}
		key := strings.TrimSpace(rawKey)
		if len(key) >= 2 && ((key[0] == '"' && key[len(key)-1] == '"') || (key[0] == '\'' && key[len(key)-1] == '\'')) {
			if key[0] == '"' {
				if u, err := strconv.Unquote(key); err == nil {
					key = u
				} else {
					key = key[1 : len(key)-1]
				}
			} else {
				key = strings.ReplaceAll(key[1:len(key)-1], "''", "'")
			}
		}
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}
	return keys
}

func listDocProperties(source string) []docPropertyItem {
	fm, _, hasFM, _ := database.SplitFrontmatter(source)
	if !hasFM || fm.IsEmpty() {
		return []docPropertyItem{}
	}
	keys := extractFrontmatterKeys(fm)
	out := make([]docPropertyItem, 0, len(keys))
	for _, k := range keys {
		if fv, ok := fm.Get(k); ok {
			typ, val := fmValueTypeAndAny(fv)
			out = append(out, docPropertyItem{Name: k, Type: typ, Value: val})
		}
	}
	return out
}

func (a *App) ctlPropList(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
		Path  string `json:"path"`
		File  string `json:"file"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.Path) != "" || strings.TrimSpace(p.File) != "" {
		sp, rel, err := a.resolveDocForControl(p.Space, p.Path, p.File, false)
		if err != nil {
			return nil, err
		}
		src, _, err := a.readMarkdownForControl(sp, rel)
		if err != nil {
			return nil, err
		}
		props := listDocProperties(src)
		return map[string]any{
			"space":      sp.Name,
			"path":       rel,
			"count":      len(props),
			"properties": props,
		}, nil
	}

	sp, err := a.resolveTargetSpace(p.Space)
	if err != nil {
		return nil, err
	}
	type acc struct {
		name      string
		typeCount map[string]int
		files     []string
	}
	byKey := map[string]*acc{}
	for _, rel := range markdownDocPathsInSpace(sp) {
		src, _, rErr := a.readMarkdownForControl(sp, rel)
		if rErr != nil {
			continue
		}
		for _, item := range listDocProperties(src) {
			entry := byKey[item.Name]
			if entry == nil {
				entry = &acc{name: item.Name, typeCount: map[string]int{}}
				byKey[item.Name] = entry
			}
			entry.typeCount[item.Type]++
			entry.files = append(entry.files, rel)
		}
	}
	props := make([]vaultPropertySummary, 0, len(byKey))
	for _, entry := range byKey {
		slices.Sort(entry.files)
		bestType := "text"
		bestN := -1
		for t, n := range entry.typeCount {
			if n > bestN || (n == bestN && t < bestType) {
				bestType = t
				bestN = n
			}
		}
		props = append(props, vaultPropertySummary{
			Name:  entry.name,
			Type:  bestType,
			Count: len(entry.files),
			Files: entry.files,
		})
	}
	slices.SortFunc(props, func(x, y vaultPropertySummary) int {
		if d := y.Count - x.Count; d != 0 {
			return d
		}
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	return map[string]any{
		"space":      sp.Name,
		"count":      len(props),
		"properties": props,
	}, nil
}

func (a *App) ctlPropRead(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
		Path  string `json:"path"`
		File  string `json:"file"`
		Name  string `json:"name"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return nil, errors.New("property name is required")
	}
	sp, rel, err := a.resolveDocForControl(p.Space, p.Path, p.File, true)
	if err != nil {
		return nil, err
	}
	src, _, err := a.readMarkdownForControl(sp, rel)
	if err != nil {
		return nil, err
	}
	fm, _, hasFM, _ := database.SplitFrontmatter(src)
	if !hasFM {
		return map[string]any{
			"space":  sp.Name,
			"path":   rel,
			"name":   name,
			"exists": false,
			"type":   "",
			"value":  nil,
		}, nil
	}
	fv, ok := fm.Get(name)
	if !ok {
		return map[string]any{
			"space":  sp.Name,
			"path":   rel,
			"name":   name,
			"exists": false,
			"type":   "",
			"value":  nil,
		}, nil
	}
	typ, val := fmValueTypeAndAny(fv)
	return map[string]any{
		"space":  sp.Name,
		"path":   rel,
		"name":   name,
		"exists": true,
		"type":   typ,
		"value":  val,
	}, nil
}

func coerceToFMValue(rawVal any, typ string) (database.FMValue, error) {
	t := strings.ToLower(strings.TrimSpace(typ))
	switch t {
	case "":
		return anyToFMValue(rawVal), nil
	case "text", "string":
		var s string
		if rawVal != nil {
			s = fmt.Sprint(rawVal)
		}
		quoted := false
		low := strings.ToLower(strings.TrimSpace(s))
		if low == "true" || low == "false" || low == "null" || low == "~" {
			quoted = true
		} else if _, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			quoted = true
		}
		return database.FMValue{Kind: database.FMScalar, Scalar: s, Quoted: quoted}, nil
	case "number", "float", "int":
		switch v := rawVal.(type) {
		case float64:
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return database.FMValue{}, errors.New("invalid number value")
			}
			return database.FMValue{Kind: database.FMNumber, Number: v}, nil
		case int:
			return database.FMValue{Kind: database.FMNumber, Number: float64(v)}, nil
		default:
			s := strings.TrimSpace(fmt.Sprint(rawVal))
			n, err := strconv.ParseFloat(s, 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return database.FMValue{}, fmt.Errorf("invalid number %q", s)
			}
			return database.FMValue{Kind: database.FMNumber, Number: n}, nil
		}
	case "boolean", "bool", "checkbox":
		switch v := rawVal.(type) {
		case bool:
			return database.FMValue{Kind: database.FMBool, Bool: v}, nil
		default:
			s := strings.ToLower(strings.TrimSpace(fmt.Sprint(rawVal)))
			switch s {
			case "true", "1", "yes", "on":
				return database.FMValue{Kind: database.FMBool, Bool: true}, nil
			case "false", "0", "no", "off", "":
				return database.FMValue{Kind: database.FMBool, Bool: false}, nil
			default:
				return database.FMValue{}, fmt.Errorf("invalid boolean %q", s)
			}
		}
	case "list", "array":
		switch v := rawVal.(type) {
		case []string:
			return database.FMValue{Kind: database.FMList, List: slices.Clone(v)}, nil
		case []any:
			list := make([]string, 0, len(v))
			for _, item := range v {
				list = append(list, fmt.Sprint(item))
			}
			return database.FMValue{Kind: database.FMList, List: list}, nil
		default:
			s := strings.TrimSpace(fmt.Sprint(rawVal))
			if s == "" || s == "[]" {
				return database.FMValue{Kind: database.FMList, List: []string{}}, nil
			}
			if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
				var parsed []string
				if json.Unmarshal([]byte(s), &parsed) == nil {
					return database.FMValue{Kind: database.FMList, List: parsed}, nil
				}
			}
			parts := strings.Split(s, ",")
			list := make([]string, 0, len(parts))
			for _, part := range parts {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					list = append(list, trimmed)
				}
			}
			return database.FMValue{Kind: database.FMList, List: list}, nil
		}
	default:
		return database.FMValue{}, fmt.Errorf("unknown property type %q (use text, number, boolean, or list)", typ)
	}
}

func (a *App) ctlPropSet(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
		Path  string `json:"path"`
		File  string `json:"file"`
		Name  string `json:"name"`
		Value any    `json:"value"`
		Type  string `json:"type"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return nil, errors.New("property name is required")
	}
	if strings.ContainsAny(name, "\n\r:") {
		return nil, fmt.Errorf("invalid property name %q", name)
	}
	sp, rel, err := a.resolveDocForControl(p.Space, p.Path, p.File, true)
	if err != nil {
		return nil, err
	}
	if docKind(rel) != "markdown" {
		return nil, fmt.Errorf("%s is not a markdown document", rel)
	}
	fmVal, err := coerceToFMValue(p.Value, p.Type)
	if err != nil {
		return nil, err
	}
	src, _, err := a.readMarkdownForControl(sp, rel)
	if err != nil {
		return nil, err
	}
	next := database.ApplyFrontmatter(src, func(fm *database.FrontmatterDoc) {
		fm.Set(name, fmVal)
	})
	if err := a.commitMarkdownForControl(sp, rel, next); err != nil {
		return nil, err
	}
	outType, outVal := fmValueTypeAndAny(fmVal)
	return map[string]any{
		"space": sp.Name,
		"path":  rel,
		"name":  name,
		"type":  outType,
		"value": outVal,
	}, nil
}

func (a *App) ctlPropRemove(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
		Path  string `json:"path"`
		File  string `json:"file"`
		Name  string `json:"name"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return nil, errors.New("property name is required")
	}
	sp, rel, err := a.resolveDocForControl(p.Space, p.Path, p.File, true)
	if err != nil {
		return nil, err
	}
	if docKind(rel) != "markdown" {
		return nil, fmt.Errorf("%s is not a markdown document", rel)
	}
	src, _, err := a.readMarkdownForControl(sp, rel)
	if err != nil {
		return nil, err
	}
	removed := false
	next := database.ApplyFrontmatter(src, func(fm *database.FrontmatterDoc) {
		if _, ok := fm.Get(name); ok {
			removed = true
		}
		fm.Delete(name)
	})
	if next != src {
		removed = true
		if err := a.commitMarkdownForControl(sp, rel, next); err != nil {
			return nil, err
		}
	}
	return map[string]any{
		"space":   sp.Name,
		"path":    rel,
		"name":    name,
		"removed": removed,
	}, nil
}

type aliasItem struct {
	Alias string `json:"alias"`
	Path  string `json:"path"`
	Title string `json:"title"`
}

func extractDocAliases(source string) []string {
	fm, _, hasFM, _ := database.SplitFrontmatter(source)
	if !hasFM || fm.IsEmpty() {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		low := strings.ToLower(s)
		if seen[low] {
			return
		}
		seen[low] = true
		out = append(out, s)
	}
	for _, k := range []string{"aliases", "alias"} {
		if fv, ok := fm.Get(k); ok {
			if fv.Kind == database.FMList {
				for _, item := range fv.List {
					add(item)
				}
			} else if fv.Scalar != "" {
				for _, item := range strings.Split(fv.Scalar, ",") {
					add(item)
				}
			}
		}
	}
	return out
}

func (a *App) ctlAliasesList(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
		Path  string `json:"path"`
		File  string `json:"file"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, err := a.resolveTargetSpace(p.Space)
	if err != nil {
		return nil, err
	}
	var docs []string
	if strings.TrimSpace(p.Path) != "" || strings.TrimSpace(p.File) != "" {
		var rel string
		sp, rel, err = a.resolveDocForControl(p.Space, p.Path, p.File, false)
		if err != nil {
			return nil, err
		}
		docs = []string{rel}
	} else {
		docs = markdownDocPathsInSpace(sp)
	}
	aliases := make([]aliasItem, 0)
	for _, rel := range docs {
		src, _, rErr := a.readMarkdownForControl(sp, rel)
		if rErr != nil {
			if len(docs) == 1 {
				return nil, rErr
			}
			continue
		}
		title := vault.Title(rel)
		for _, al := range extractDocAliases(src) {
			aliases = append(aliases, aliasItem{
				Alias: al,
				Path:  rel,
				Title: title,
			})
		}
	}
	return map[string]any{
		"space":   sp.Name,
		"count":   len(aliases),
		"aliases": aliases,
	}, nil
}

// ---------------------------------------------------------------------------
// 5. Templates: template.list, template.read
// ---------------------------------------------------------------------------

type templateItem struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func (a *App) ctlTemplateList(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, err := a.resolveTargetSpace(p.Space)
	if err != nil {
		return nil, err
	}
	if sp.IsExternal() {
		return map[string]any{
			"space":     sp.Name,
			"count":     0,
			"templates": []templateItem{},
		}, nil
	}
	list, err := templates.List(sp.Root)
	if err != nil {
		return nil, err
	}
	items := make([]templateItem, 0, len(list))
	for _, t := range list {
		items = append(items, templateItem{Name: t.Name, Path: t.Path})
	}
	return map[string]any{
		"space":     sp.Name,
		"count":     len(items),
		"templates": items,
	}, nil
}

func (a *App) ctlTemplateRead(raw []byte) (any, error) {
	var p struct {
		Space   string `json:"space"`
		Name    string `json:"name"`
		Resolve bool   `json:"resolve"`
		Title   string `json:"title"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return nil, errors.New("template name is required")
	}
	sp, err := a.resolveTargetSpace(p.Space)
	if err != nil {
		return nil, err
	}
	if sp.IsExternal() {
		return nil, errors.New("templates are not supported in External space")
	}
	list, err := templates.List(sp.Root)
	if err != nil {
		return nil, err
	}
	tmpl, ok := templates.Find(list, name)
	if !ok {
		stripped := strings.TrimSuffix(strings.TrimSuffix(name, ".md"), ".arcmd")
		tmpl, ok = templates.Find(list, stripped)
	}
	if !ok {
		return nil, fmt.Errorf("template %q not found in .arcmd/templates", name)
	}

	var content string
	if p.Resolve {
		doc, rErr := readTemplate(sp, tmpl)
		if rErr != nil {
			return nil, rErr
		}
		inst := templates.Instantiate(doc, today(), strings.TrimSpace(p.Title))
		content = editor.ExportMarkdown(inst)
	} else {
		rawText, rErr := vault.Read(sp.Root, tmpl.Path)
		if rErr != nil {
			return nil, rErr
		}
		if strings.EqualFold(path.Ext(tmpl.Path), ".arcmd") {
			doc, dErr := model.Decode(rawText)
			if dErr != nil {
				return nil, dErr
			}
			content = editor.ExportMarkdown(doc)
		} else {
			content = rawText
		}
	}
	return map[string]any{
		"space":    sp.Name,
		"name":     tmpl.Name,
		"path":     tmpl.Path,
		"resolved": p.Resolve,
		"content":  content,
	}, nil
}

// ---------------------------------------------------------------------------
// 6. History & Diff: history.list, history.read, history.diff, history.restore
// ---------------------------------------------------------------------------

type historyVersionItem struct {
	Index     int    `json:"index"`
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	Size      int64  `json:"size"`
	Kept      bool   `json:"kept"`
	Label     string `json:"label,omitempty"`
}

func resolveHistoryVersion(versions []history.Version, spec string) (history.Version, int, error) {
	s := strings.TrimSpace(spec)
	if len(versions) == 0 {
		return history.Version{}, 0, errors.New("document has no recorded history versions")
	}
	if s == "" {
		return versions[0], 1, nil
	}
	if idx, err := strconv.Atoi(s); err == nil {
		if idx >= 1 && idx <= len(versions) {
			return versions[idx-1], idx, nil
		}
		return history.Version{}, 0, fmt.Errorf("version index %d out of range (1..%d)", idx, len(versions))
	}
	// A version that came to stay since it was listed has a ~ in its name now.
	bare := func(file string) string { return strings.Replace(file, "~", "", 1) }
	for i, v := range versions {
		if bare(v.File) == bare(s) || strings.TrimSuffix(v.File, vault.FileExt(v.File)) == s {
			return v, i + 1, nil
		}
	}
	for i, v := range versions {
		if v.Label != "" && strings.EqualFold(v.Label, s) {
			return v, i + 1, nil
		}
	}
	for i, v := range versions {
		if strings.HasPrefix(v.File, s) {
			return v, i + 1, nil
		}
	}
	return history.Version{}, 0, fmt.Errorf("history version %q not found", s)
}

func decodeHistoryText(verFile, raw string) (string, error) {
	if strings.EqualFold(path.Ext(verFile), ".arcmd") {
		d, err := model.Decode(raw)
		if err != nil {
			return "", err
		}
		return editor.ExportMarkdown(d), nil
	}
	return raw, nil
}

func (a *App) ctlHistoryList(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
		Path  string `json:"path"`
		File  string `json:"file"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, rel, err := a.resolveDocForControl(p.Space, p.Path, p.File, true)
	if err != nil {
		return nil, err
	}
	if sp.IsExternal() {
		return nil, errors.New("version history is not supported in External space")
	}
	versions, err := history.List(a.historyRoot(sp), rel)
	if err != nil {
		return nil, err
	}
	items := make([]historyVersionItem, 0, len(versions))
	for i, v := range versions {
		items = append(items, historyVersionItem{
			Index:     i + 1,
			ID:        v.File,
			Timestamp: v.Time.Format(time.RFC3339),
			Size:      v.Size,
			Kept:      v.Kept,
			Label:     v.Label,
		})
	}
	return map[string]any{
		"space":    sp.Name,
		"path":     rel,
		"count":    len(items),
		"versions": items,
	}, nil
}

func (a *App) ctlHistoryRead(raw []byte) (any, error) {
	var p struct {
		Space   string `json:"space"`
		Path    string `json:"path"`
		File    string `json:"file"`
		Version string `json:"version"`
		ID      string `json:"id"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, rel, err := a.resolveDocForControl(p.Space, p.Path, p.File, true)
	if err != nil {
		return nil, err
	}
	if sp.IsExternal() {
		return nil, errors.New("version history is not supported in External space")
	}
	histRoot := a.historyRoot(sp)
	versions, err := history.List(histRoot, rel)
	if err != nil {
		return nil, err
	}
	spec := strings.TrimSpace(p.Version)
	if spec == "" {
		spec = strings.TrimSpace(p.ID)
	}
	ver, idx, err := resolveHistoryVersion(versions, spec)
	if err != nil {
		return nil, err
	}
	rawContent, err := history.Read(histRoot, rel, ver)
	if err != nil {
		return nil, err
	}
	content, err := decodeHistoryText(ver.File, rawContent)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"space":     sp.Name,
		"path":      rel,
		"index":     idx,
		"id":        ver.File,
		"timestamp": ver.Time.Format(time.RFC3339),
		"label":     ver.Label,
		"content":   content,
	}, nil
}

func formatUnifiedDiff(fromLabel, toLabel string, diff []history.Line) (string, int, int) {
	added, removed := 0, 0
	for _, l := range diff {
		switch l.Op {
		case history.Added:
			added++
		case history.Removed:
			removed++
		}
	}
	if added == 0 && removed == 0 {
		return "", 0, 0
	}

	const ctxLines = 3
	// Compute 1-based old/new line numbers at each diff index.
	oldNum := make([]int, len(diff))
	newNum := make([]int, len(diff))
	o, n := 1, 1
	for i, l := range diff {
		oldNum[i] = o
		newNum[i] = n
		switch l.Op {
		case history.Same:
			o++
			n++
		case history.Removed:
			o++
		case history.Added:
			n++
		}
	}

	// Collect hunk ranges [start, end) covering changed lines + context.
	type span struct{ start, end int }
	var hunks []span
	for i, l := range diff {
		if l.Op == history.Same {
			continue
		}
		s := max(0, i-ctxLines)
		e := min(len(diff), i+ctxLines+1)
		if len(hunks) > 0 && s <= hunks[len(hunks)-1].end {
			hunks[len(hunks)-1].end = max(hunks[len(hunks)-1].end, e)
		} else {
			hunks = append(hunks, span{s, e})
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "--- %s\n+++ %s\n", fromLabel, toLabel)
	for _, h := range hunks {
		oldStart := oldNum[h.start]
		newStart := newNum[h.start]
		oldCount, newCount := 0, 0
		for i := h.start; i < h.end; i++ {
			switch diff[i].Op {
			case history.Same:
				oldCount++
				newCount++
			case history.Removed:
				oldCount++
			case history.Added:
				newCount++
			}
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for i := h.start; i < h.end; i++ {
			switch diff[i].Op {
			case history.Same:
				b.WriteString(" " + diff[i].Text + "\n")
			case history.Removed:
				b.WriteString("-" + diff[i].Text + "\n")
			case history.Added:
				b.WriteString("+" + diff[i].Text + "\n")
			}
		}
	}
	return b.String(), added, removed
}

func (a *App) readCurrentTextForHistory(sp *space.Space, rel string) (string, error) {
	if docKind(rel) == "markdown" {
		txt, _, err := a.readMarkdownForControl(sp, rel)
		return txt, err
	}
	if res := a.residentDocument(sp.ID, rel); res != nil && res.loadErr == nil {
		return res.text(), nil
	}
	return readDocSource(sp, rel)
}

func (a *App) ctlHistoryDiff(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
		Path  string `json:"path"`
		File  string `json:"file"`
		From  string `json:"from"`
		To    string `json:"to"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, rel, err := a.resolveDocForControl(p.Space, p.Path, p.File, true)
	if err != nil {
		return nil, err
	}
	if sp.IsExternal() {
		return nil, errors.New("version history is not supported in External space")
	}
	histRoot := a.historyRoot(sp)
	versions, err := history.List(histRoot, rel)
	if err != nil {
		return nil, err
	}
	curText, err := a.readCurrentTextForHistory(sp, rel)
	if err != nil {
		return nil, err
	}

	resolveSide := func(spec string) (label string, text string, err error) {
		s := strings.TrimSpace(spec)
		if s == "" || strings.EqualFold(s, "current") || strings.EqualFold(s, "now") {
			return "current", curText, nil
		}
		v, _, vErr := resolveHistoryVersion(versions, s)
		if vErr != nil {
			return "", "", vErr
		}
		rawV, rErr := history.Read(histRoot, rel, v)
		if rErr != nil {
			return "", "", rErr
		}
		decoded, dErr := decodeHistoryText(v.File, rawV)
		if dErr != nil {
			return "", "", dErr
		}
		return v.File, decoded, nil
	}

	fromSpec := strings.TrimSpace(p.From)
	toSpec := strings.TrimSpace(p.To)

	var fromLabel, fromText, toLabel, toText string
	if fromSpec == "" && toSpec == "" {
		if len(versions) == 0 {
			return nil, errors.New("document has no recorded history versions")
		}
		// Pick latest snapshot; if it matches current exactly and an older snapshot exists, compare against the older one.
		chosen := versions[0]
		rawFirst, rErr := history.Read(histRoot, rel, chosen)
		if rErr != nil {
			return nil, rErr
		}
		decodedFirst, dErr := decodeHistoryText(chosen.File, rawFirst)
		if dErr != nil {
			return nil, dErr
		}
		if decodedFirst == curText && len(versions) >= 2 {
			chosen = versions[1]
			rawPrev, rErr := history.Read(histRoot, rel, chosen)
			if rErr != nil {
				return nil, rErr
			}
			decodedFirst, dErr = decodeHistoryText(chosen.File, rawPrev)
			if dErr != nil {
				return nil, dErr
			}
		}
		fromLabel, fromText = chosen.File, decodedFirst
		toLabel, toText = "current", curText
	} else {
		if fromSpec == "" {
			fromSpec = "1"
		}
		fromLabel, fromText, err = resolveSide(fromSpec)
		if err != nil {
			return nil, err
		}
		toLabel, toText, err = resolveSide(toSpec)
		if err != nil {
			return nil, err
		}
	}

	diffLines := history.Diff(splitNormalizedLines(fromText), splitNormalizedLines(toText))
	unified, added, removed := formatUnifiedDiff(fromLabel, toLabel, diffLines)
	return map[string]any{
		"space":   sp.Name,
		"path":    rel,
		"from":    fromLabel,
		"to":      toLabel,
		"added":   added,
		"removed": removed,
		"diff":    unified,
	}, nil
}

func (a *App) ctlHistoryRestore(raw []byte) (any, error) {
	var p struct {
		Space   string `json:"space"`
		Path    string `json:"path"`
		File    string `json:"file"`
		Version string `json:"version"`
		ID      string `json:"id"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	spec := strings.TrimSpace(p.Version)
	if spec == "" {
		spec = strings.TrimSpace(p.ID)
	}
	if spec == "" {
		return nil, errors.New("version or id is required for history.restore")
	}
	sp, rel, err := a.resolveDocForControl(p.Space, p.Path, p.File, true)
	if err != nil {
		return nil, err
	}
	if sp.IsExternal() {
		return nil, errors.New("version history is not supported in External space")
	}
	histRoot := a.historyRoot(sp)
	versions, err := history.List(histRoot, rel)
	if err != nil {
		return nil, err
	}
	ver, idx, err := resolveHistoryVersion(versions, spec)
	if err != nil {
		return nil, err
	}
	rawTarget, err := history.Read(histRoot, rel, ver)
	if err != nil {
		return nil, err
	}

	if err := a.documentForControl(sp, rel).refusesControl(); err != nil {
		return nil, err
	}

	k := docKind(rel)
	// Snapshot current state before restoring so no data is ever lost.
	// commitMarkdownForControl does that for a page.
	if cur, cErr := a.readCurrentTextForHistory(sp, rel); k != "markdown" && cErr == nil && cur != "" {
		_ = history.Retain(histRoot, rel, cur, time.Now())
	}

	switch k {
	case "markdown":
		restoredText, dErr := decodeHistoryText(ver.File, rawTarget)
		if dErr != nil {
			return nil, dErr
		}
		if err := a.commitMarkdownForControl(sp, rel, restoredText); err != nil {
			return nil, err
		}
	case "whiteboard":
		scene, dErr := whiteboard.Decode(rawTarget)
		if dErr != nil {
			return nil, dErr
		}
		if res := a.residentDocument(sp.ID, rel); res != nil && res.isWhiteboard() && res.loadErr == nil {
			res.board.ReplaceScene(scene.Clone(), true)
			if err := res.saveForControl(); err != nil {
				return nil, err
			}
		} else {
			if err := vault.Write(sp.Root, rel, rawTarget); err != nil {
				return nil, err
			}
			a.noteExternalWrite(sp, rel)
		}
	case "database":
		if _, dErr := database.DecodeDatabaseMarkdown(rawTarget); dErr != nil {
			return nil, dErr
		}
		if err := vault.Write(sp.Root, rel, rawTarget); err != nil {
			return nil, err
		}
		if res := a.residentDocument(sp.ID, rel); res != nil && res.isDatabase() && res.loadErr == nil {
			a.withDocument(res, func() { a.replaceDoc(rawTarget) })
		}
		a.noteExternalWrite(sp, rel)
	default:
		return nil, fmt.Errorf("cannot restore history for read-only %s document", k)
	}

	return map[string]any{
		"space":             sp.Name,
		"path":              rel,
		"restoredID":        ver.File,
		"restoredIndex":     idx,
		"restoredTimestamp": ver.Time.Format(time.RFC3339),
	}, nil
}

// ---------------------------------------------------------------------------
// 7. Export: export.doc (pdf, mdz, md) — works both live & headless
// ---------------------------------------------------------------------------

func (a *App) ctlExportDoc(raw []byte) (any, error) {
	var p struct {
		Space  string `json:"space"`
		Path   string `json:"path"`
		File   string `json:"file"`
		Format string `json:"format"`
		Out    string `json:"out"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, rel, err := a.resolveDocForControl(p.Space, p.Path, p.File, true)
	if err != nil {
		return nil, err
	}
	format := strings.ToLower(strings.TrimSpace(p.Format))
	if format == "markdown" {
		format = "md"
	}
	if format == "" && strings.TrimSpace(p.Out) != "" {
		switch strings.ToLower(filepath.Ext(strings.TrimSpace(p.Out))) {
		case ".pdf":
			format = "pdf"
		case ".mdz":
			format = "mdz"
		case ".md", ".markdown":
			format = "md"
		}
	}
	if format == "" {
		return nil, errors.New("format is required (pdf, mdz, or md)")
	}
	if format != "pdf" && format != "mdz" && format != "md" {
		return nil, fmt.Errorf("unsupported export format %q (use pdf, mdz, or md)", p.Format)
	}

	k := docKind(rel)
	if k != "markdown" && !(k == "whiteboard" && format == "pdf") {
		return nil, fmt.Errorf("exporting %s documents as %s is not supported", k, format)
	}

	// Obtain live resident document or open an ephemeral in-memory document handle.
	var d *document
	if res := a.residentDocument(sp.ID, rel); res != nil && res.loadErr == nil {
		d = res
	} else {
		rawSrc, rErr := readDocSource(sp, rel)
		if rErr != nil {
			return nil, rErr
		}
		d = a.openDoc(sp, rel, rawSrc, false)
		if d == nil || d.loadErr != nil {
			if d != nil && d.loadErr != nil {
				return nil, d.loadErr
			}
			return nil, fmt.Errorf("failed to load %s for export", rel)
		}
	}

	var data []byte
	var pages int
	var missingAssets int

	switch format {
	case "md":
		if d.ed != nil {
			doc := a.documentForExport(d)
			data = []byte(editor.ExportMarkdown(doc))
		} else {
			txt, _, rErr := a.readMarkdownForControl(sp, rel)
			if rErr != nil {
				return nil, rErr
			}
			data = []byte(txt)
		}
	case "mdz":
		data, missingAssets, err = a.buildMDZArchiveForControl(d)
		if err != nil {
			return nil, err
		}
	case "pdf":
		if k == "whiteboard" {
			data, err = a.buildWhiteboardPDFBytes(d)
			pages = 1
		} else {
			data, pages, err = a.buildMarkdownPDFBytes(d)
		}
		if err != nil {
			return nil, err
		}
	}

	outPath, err := a.writeExportOutput(sp, rel, d.title(), "."+format, strings.TrimSpace(p.Out), data)
	if err != nil {
		return nil, err
	}
	res := map[string]any{
		"space":  sp.Name,
		"path":   rel,
		"format": format,
		"out":    outPath,
		"bytes":  len(data),
	}
	if format == "pdf" {
		res["pages"] = pages
	}
	if format == "mdz" && missingAssets > 0 {
		res["missingAssets"] = missingAssets
	}
	return res, nil
}

func (a *App) writeExportOutput(sp *space.Space, rel, title, ext, explicitOut string, data []byte) (string, error) {
	if explicitOut != "" {
		abs, err := filepath.Abs(explicitOut)
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return "", err
		}
		if err := fsutil.WriteFileAtomic(abs, data, 0o644); err != nil {
			return "", err
		}
		if !sp.IsExternal() && sp.Root != "" && isInsideDir(sp.Root, abs) {
			delete(a.pageTrees, sp.ID)
			if a.state.ActiveSpace() == sp {
				a.refreshTree()
			}
		}
		return abs, nil
	}
	root, nameOnDisk, err := fileLocation(sp, rel)
	if err != nil {
		return "", err
	}
	dir := path.Dir(nameOnDisk)
	if dir == "." {
		dir = ""
	}
	createdRel, err := createNumbered(root, dir, title, ext, data)
	if err != nil {
		return "", err
	}
	full, err := vault.Resolve(root, createdRel)
	if err != nil {
		return "", err
	}
	if !sp.IsExternal() {
		delete(a.pageTrees, sp.ID)
		if a.state.ActiveSpace() == sp {
			a.refreshTree()
		}
	}
	return full, nil
}

func (a *App) buildMarkdownPDFBytes(d *document) ([]byte, int, error) {
	if d == nil || d.ed == nil {
		return nil, 0, errors.New("markdown document unavailable for PDF export")
	}
	d.ed.LeavePreedit()
	d.ed.FlushNoteSection()
	doc := a.documentForExport(d)
	if doc == nil {
		return nil, 0, errors.New("document content unavailable for PDF export")
	}

	tmp, err := os.CreateTemp("", ".arcmd-ctl-export-*.pdf")
	if err != nil {
		return nil, 0, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	w := pdf.NewWriter(tmp, d.title())
	editor.RegisterMathPDFFonts(w)
	assets := slices.Clone(a.fonts.assets)
	latinFont, bodyFont, codeFont := normalizePDFFontSelection(a.prefs.LatinFontFamily, a.prefs.FontFamily, a.prefs.CodeFontFamily)
	if families := missingPDFFontFamilies(assets, latinFont, bodyFont, codeFont); len(families) > 0 {
		if faces, ferr := fontlib.FindSystemFaces(families, filepath.Join(a.cfg.ConfigDir, "font-cache")); ferr == nil {
			registerSelectedPDFFonts(w, assets, faces, latinFont, bodyFont, codeFont)
		} else {
			registerSelectedPDFFonts(w, assets, nil, latinFont, bodyFont, codeFont)
		}
	} else {
		registerSelectedPDFFonts(w, assets, nil, latinFont, bodyFont, codeFont)
	}
	ed := editor.FromDocument(doc)
	latinFamily := a.prefs.BodyLatinFamily()
	opts := editor.Options{
		Width:             paperWidth,
		Theme:             documentTheme(false),
		Page:              pageStyle(false),
		FontSize:          a.prefs.ReadingSize(),
		LineHeight:        a.prefs.ReadingLine(),
		FontFamily:        a.prefs.BodyBaseFamily(),
		LatinFontFamily:   latinFamily,
		LatinXHeightRatio: a.latinXHeightRatio(),
		CodeFontFamily:    a.prefs.CodeFamily(),
		PDFBodyFont:       a.prefs.FontFamily != "",
		PDFBodyLatinFont:  latinFamily != "",
		PDFCodeFont:       a.prefs.CodeFontFamily != "",
		NoVisualAutoSpace: !a.prefs.VisualAutoSpace(),
		NoSmartWrap:       !a.prefs.SmartWrap(),
		ParagraphIndent:   a.prefs.ParagraphIndent,
		LoadImage:         func(url string) editor.ImageResource { return a.pdfImageResource(d, url) },
		LoadRawImage:      func(url string) image.Image { return a.pdfRawImage(d, url) },
		LoadNoteSection:   func(ref string) (editor.NoteSection, error) { return a.loadNoteSectionForPDF(d, ref) },
		LoadWhiteboard:    func(url string) (*whiteboard.Scene, uint64, error) { return a.loadWhiteboardFor(d, url) },
		LoadPDF:           func(url string) (*pdfdoc.Document, uint64, error) { return a.loadPDFFor(d, url) },
		LoadBook:          func(url string) (*bookdoc.Document, uint64, error) { return a.loadBookFor(d, url) },
		LoadDatabase: func(target string) (*database.Store, dbview.Options, uint64, error) {
			return a.loadDatabaseFor(d, target)
		},
		DatabaseSnapshot: func(target, viewID string) string { return a.databaseSnapshotFor(d, target, viewID) },
	}

	var tops []float32
	ui.Render(func() {
		tops = ed.Paginate(opts, paperHeight-2*paperMargin)
	}, 1, 1, 1)
	if len(tops) == 0 {
		tops = []float32{0}
	}
	w.ReservePages(len(tops))
	w.SetOutlines(ed.ExportOutlines(tops, paperHeight, paperMargin, pdf.A4Height))

	body := float32(paperHeight - 2*paperMargin)
	for i, top := range tops {
		bottom := top + body
		if i+1 < len(tops) {
			bottom = tops[i+1]
		}
		vp := w.NewVectorPage(pdf.A4Width, pdf.A4Height)
		ed.ExportVectorPage(vp, opts, top, bottom, i, len(tops), tops, paperWidth, paperHeight, paperMargin)
		if err := w.FinishVectorPage(vp); err != nil {
			_ = tmp.Close()
			return nil, 0, err
		}
	}
	if err := w.Close(); err != nil {
		_ = tmp.Close()
		return nil, 0, err
	}
	if err := tmp.Close(); err != nil {
		return nil, 0, err
	}
	data, err := os.ReadFile(tmpPath)
	if err != nil {
		return nil, 0, err
	}
	return data, len(tops), nil
}

func (a *App) buildWhiteboardPDFBytes(d *document) ([]byte, error) {
	if d == nil || !d.isWhiteboard() || d.board == nil {
		return nil, errors.New("whiteboard unavailable for PDF export")
	}
	tmp, err := os.CreateTemp("", ".arcmd-ctl-board-*.pdf")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	w := pdf.NewWriter(tmp, d.title())
	w.ReservePages(1)
	vp := w.NewVectorPage(pdf.A4Width, pdf.A4Height)
	margin := float64(36)
	theme := documentTheme(false)
	pg := pageStyle(false)
	vp.FillRect(0, 0, vp.Width, vp.Height, 0, [4]uint8{255, 255, 255, 255})
	editor.ExportWhiteboardPDF(vp, d.board.SceneSnapshot(), pg, theme, margin, margin, vp.Width-2*margin, vp.Height-2*margin, 1)
	if err := w.FinishVectorPage(vp); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := w.Close(); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	return os.ReadFile(tmpPath)
}

func (a *App) buildMDZArchiveForControl(d *document) ([]byte, int, error) {
	if d == nil || d.ed == nil {
		return nil, 0, errors.New("markdown document unavailable for MDZ export")
	}
	d.ed.LeavePreedit()
	root, nameOnDisk, err := fileLocation(d.space, d.rel)
	if err != nil {
		return nil, 0, err
	}
	docFull, err := vault.Resolve(root, nameOnDisk)
	if err != nil {
		return nil, 0, err
	}
	canonDocDir := canonicalPath(filepath.Dir(docFull))
	srcDoc := a.documentForExport(d)
	if srcDoc == nil {
		return nil, 0, errors.New("document content unavailable for MDZ export")
	}
	cloned := srcDoc.Clone()

	byDisk := make(map[string]string)
	usedNFC := map[string]bool{mdz.ManifestPath: true, "index.md": true}
	usedFold := map[string]bool{mdz.ManifestPath: true, "index.md": true}
	usedDirs := make(map[string]bool)
	recordArchivePath := func(archPath string) {
		nfc := norm.NFC.String(archPath)
		usedNFC[nfc] = true
		usedFold[cases.Fold().String(nfc)] = true
		for idx := strings.IndexByte(nfc, '/'); idx >= 0; {
			usedDirs[nfc[:idx]] = true
			next := strings.IndexByte(nfc[idx+1:], '/')
			if next < 0 {
				break
			}
			idx += 1 + next
		}
	}
	conflictsPath := func(archPath string) bool {
		nfc := norm.NFC.String(archPath)
		if usedNFC[nfc] || usedFold[cases.Fold().String(nfc)] || usedDirs[nfc] {
			return true
		}
		for idx := strings.IndexByte(nfc, '/'); idx >= 0; {
			if usedNFC[nfc[:idx]] {
				return true
			}
			next := strings.IndexByte(nfc[idx+1:], '/')
			if next < 0 {
				break
			}
			idx += 1 + next
		}
		return false
	}

	var files []mdz.File
	missing := 0
	anyRewritten := false

	allocAssetsPath := func(origBase string) string {
		dir := assetsDir
		for n := 2; usedNFC[dir] || usedFold[cases.Fold().String(dir)]; n++ {
			dir = fmt.Sprintf("%s-%d", assetsDir, n)
		}
		cleanBase := sanitizeMDZFilename(origBase)
		ext := vault.FileExt(cleanBase)
		stem := strings.TrimSuffix(cleanBase, ext)
		if stem == "" {
			stem = "asset"
		}
		for i := 1; ; i++ {
			cand := cleanBase
			if i > 1 {
				cand = fmt.Sprintf("%s %d%s", stem, i, ext)
			}
			archPath := path.Join(dir, cand)
			if mdz.ValidateEntryPath(archPath, false) == nil && !conflictsPath(archPath) {
				return norm.NFC.String(archPath)
			}
		}
	}

	addAsset := func(rawRef string, isInlineLink bool) (string, string, bool) {
		trimmed := strings.TrimSpace(rawRef)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "data:") || strings.HasPrefix(trimmed, "gradient:") || hasSchemePrefix(trimmed) {
			return rawRef, "", false
		}
		pathAndQuery, frag, hasFrag := strings.Cut(trimmed, "#")
		cleanBase, query, hasQuery := strings.Cut(pathAndQuery, "?")
		if cleanBase == "" {
			return rawRef, "", false
		}
		if isInlineLink {
			decodedBase := unescapeImagePath(cleanBase)
			if vault.IsMarkdown(decodedBase) || mdz.IsMarkdownPath(decodedBase) || vault.IsMDZ(decodedBase) || strings.HasSuffix(decodedBase, "/") {
				return rawRef, "", false
			}
		}
		full, rErr := resolveSpaceImage(d.space, d.rel, cleanBase)
		if rErr != nil {
			if !isInlineLink {
				missing++
			}
			return rawRef, "", false
		}
		info, stErr := os.Stat(full)
		if stErr != nil || info.IsDir() {
			if !isInlineLink {
				missing++
			}
			return rawRef, "", false
		}
		canon := canonicalPath(full)
		archPath, exists := byDisk[canon]
		if !exists {
			data, readErr := os.ReadFile(full)
			if readErr != nil {
				if !isInlineLink {
					missing++
				}
				return rawRef, "", false
			}
			relFromDoc, relErr := filepath.Rel(canonDocDir, canon)
			relSlash := norm.NFC.String(filepath.ToSlash(relFromDoc))
			decodedClean := norm.NFC.String(strings.TrimPrefix(unescapeImagePath(cleanBase), "./"))
			if relErr == nil && filepath.IsLocal(relFromDoc) &&
				mdz.ValidateEntryPath(relSlash, false) == nil &&
				!conflictsPath(relSlash) &&
				decodedClean == relSlash {
				archPath = relSlash
			} else {
				archPath = allocAssetsPath(filepath.Base(full))
			}
			recordArchivePath(archPath)
			byDisk[canon] = archPath
			files = append(files, mdz.File{Path: archPath, Data: data})
		}
		decodedClean := norm.NFC.String(strings.TrimPrefix(unescapeImagePath(cleanBase), "./"))
		if decodedClean == archPath && !hasQuery && !strings.HasPrefix(cleanBase, "./") {
			return rawRef, archPath, false
		}
		rewrittenURL := encodeArchiveRelURL(archPath)
		if hasQuery && query != "" {
			rewrittenURL += "?" + query
		}
		if hasFrag {
			rewrittenURL += "#" + frag
		}
		return rewrittenURL, archPath, rewrittenURL != rawRef
	}

	var manifestCover string
	if cloned.Cover != "" && !strings.HasPrefix(cloned.Cover, "gradient:") {
		nextCover, archCover, changed := addAsset(cloned.Cover, false)
		if archCover != "" {
			manifestCover = archCover
		}
		if changed {
			cloned.Cover = nextCover
			anyRewritten = true
		}
	}
	var walk func([]*model.Block)
	walk = func(blocks []*model.Block) {
		for _, b := range blocks {
			if b == nil {
				continue
			}
			if b.Kind == "image" && b.URL != "" {
				if _, _, isSection := wiki.ParseSectionRef(b.URL); !isSection {
					if nextURL, _, changed := addAsset(b.URL, false); changed {
						b.URL = nextURL
						anyRewritten = true
					}
				}
			}
			for i := range b.Runs {
				if b.Runs[i].Image.URL != "" {
					if nextURL, _, changed := addAsset(b.Runs[i].Image.URL, false); changed {
						b.Runs[i].Image.URL = nextURL
						anyRewritten = true
					}
				}
				if b.Runs[i].Style.Link != "" {
					if nextURL, _, changed := addAsset(b.Runs[i].Style.Link, true); changed {
						b.Runs[i].Style.Link = nextURL
						anyRewritten = true
					}
				}
			}
			if len(b.Children) > 0 {
				walk(b.Children)
			}
		}
	}
	walk(cloned.Blocks)
	if anyRewritten {
		cloned.ImportSource = ""
	}
	mdContent := editor.ExportMarkdown(cloned)
	allFiles := make([]mdz.File, 0, len(files)+1)
	allFiles = append(allFiles, mdz.File{Path: "index.md", Data: []byte(mdContent)})
	allFiles = append(allFiles, files...)

	now := time.Now().UTC()
	archiveBytes, err := mdz.Build(mdz.WriteOptions{
		Manifest: mdz.Manifest{
			Spec: &mdz.SpecInfo{Name: mdz.SpecName, Version: mdz.SpecVersion},
			Producer: &mdz.ProducerInfo{
				Application: &mdz.ToolInfo{
					Name:    "ArcMD",
					Version: Version,
					URL:     "https://github.com/Ciao1019/ArcMD",
				},
			},
			Title:      docName(d.title()),
			Mode:       mdz.ModeDocument,
			EntryPoint: "index.md",
			Language:   htmlLang(),
			Cover:      manifestCover,
			Created:    &mdz.Timestamp{When: now.Format(time.RFC3339)},
			Modified:   &mdz.Timestamp{When: now.Format(time.RFC3339)},
		},
		Files:   allFiles,
		ModTime: now,
	})
	return archiveBytes, missing, err
}

// ---------------------------------------------------------------------------
// 8. Plugins: plugin.list, plugin.info, plugin.enable/disable, install, uninstall
// ---------------------------------------------------------------------------

func (a *App) pluginManagerForControl() *plugin.Manager {
	if a.plugins != nil {
		return a.plugins
	}
	return plugin.NewManager(filepath.Join(a.cfg.ConfigDir, "plugins"))
}

func (a *App) syncPluginsAfterControl(id string, closeInstance bool) {
	if a.plugins == nil {
		return
	}
	if closeInstance && id != "" {
		a.closePluginInstance(id)
	}
	a.reloadPlugins()
}

type pluginSummaryItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Enabled     bool   `json:"enabled"`
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	Runtime     string `json:"runtime,omitempty"`
	Dir         string `json:"dir,omitempty"`
}

func (a *App) ctlPluginList(raw []byte) (any, error) {
	var p struct {
		Enabled  bool `json:"enabled"`
		Disabled bool `json:"disabled"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	mgr := a.pluginManagerForControl()
	installed, _, err := mgr.Scan()
	if err != nil {
		return nil, err
	}
	items := make([]pluginSummaryItem, 0, len(installed))
	for _, inst := range installed {
		if p.Enabled && !p.Disabled && !inst.Enabled {
			continue
		}
		if p.Disabled && !p.Enabled && inst.Enabled {
			continue
		}
		m := inst.Manifest
		items = append(items, pluginSummaryItem{
			ID:          m.ID,
			Name:        m.Name,
			Version:     m.Version,
			Enabled:     inst.Enabled,
			Description: m.Description,
			Author:      m.Author,
			Runtime:     string(m.Runtime),
			Dir:         inst.Dir,
		})
	}
	return map[string]any{
		"count":   len(items),
		"plugins": items,
	}, nil
}

func (a *App) ctlPluginInfo(raw []byte) (any, error) {
	var p struct {
		ID string `json:"id"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(p.ID)
	if id == "" {
		return nil, errors.New("plugin id is required")
	}
	mgr := a.pluginManagerForControl()
	installed, _, err := mgr.Scan()
	if err != nil {
		return nil, err
	}
	for _, inst := range installed {
		if inst.Manifest.ID != id {
			continue
		}
		m := inst.Manifest
		perms := make([]string, 0, len(m.Permissions))
		for _, perm := range m.Permissions {
			perms = append(perms, string(perm))
		}
		cmds := make([]map[string]string, 0, len(m.Contributes.Commands))
		for _, cmd := range m.Contributes.Commands {
			cmds = append(cmds, map[string]string{"id": cmd.ID, "title": cmd.Title})
		}
		return map[string]any{
			"id":          m.ID,
			"name":        m.Name,
			"version":     m.Version,
			"enabled":     inst.Enabled,
			"description": m.Description,
			"author":      m.Author,
			"homepage":    m.Homepage,
			"runtime":     string(m.Runtime),
			"permissions": perms,
			"commands":    cmds,
			"dir":         inst.Dir,
		}, nil
	}
	return nil, fmt.Errorf("plugin %q is not installed", id)
}

func (a *App) ctlPluginSetEnabled(raw []byte, on bool) (any, error) {
	var p struct {
		ID string `json:"id"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(p.ID)
	if id == "" {
		return nil, errors.New("plugin id is required")
	}
	mgr := a.pluginManagerForControl()
	installed, _, err := mgr.Scan()
	if err != nil {
		return nil, err
	}
	var found *plugin.Installed
	for _, inst := range installed {
		if inst.Manifest.ID == id {
			found = inst
			break
		}
	}
	if found == nil {
		return nil, fmt.Errorf("plugin %q is not installed", id)
	}
	if err := mgr.SetEnabled(id, on); err != nil {
		return nil, err
	}
	a.syncPluginsAfterControl(id, !on)
	return map[string]any{
		"id":      found.Manifest.ID,
		"name":    found.Manifest.Name,
		"enabled": on,
	}, nil
}

func (a *App) ctlPluginInstall(raw []byte) (any, error) {
	var p struct {
		Source string `json:"source"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	source := strings.TrimSpace(p.Source)
	if source == "" {
		return nil, errors.New("plugin source (local .zip path, https URL, or catalog id) is required")
	}
	mgr := a.pluginManagerForControl()
	client := a.pluginsUI.httpClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}

	var inst *plugin.Installed
	var err error

	// 1. Local .zip file path.
	if info, stErr := os.Stat(source); stErr == nil && info.Mode().IsRegular() {
		data, rErr := os.ReadFile(source)
		if rErr != nil {
			return nil, rErr
		}
		man, shaHex, iErr := plugin.InspectArchive(data)
		if iErr != nil {
			return nil, iErr
		}
		listing := plugin.Listing{
			ID:          man.ID,
			Name:        man.Name,
			Version:     man.Version,
			Description: man.Description,
			Author:      man.Author,
			Icon:        man.Icon,
			Permissions: man.Permissions,
			SHA256:      shaHex,
		}
		inst, err = mgr.InstallArchive(data, listing)
	} else if strings.HasPrefix(strings.ToLower(source), "https://") {
		// 2. Direct https:// zip archive URL (keep TLS on every redirect hop).
		guarded := *client
		guarded.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" || req.URL.Hostname() == "" {
				return fmt.Errorf("plugin: redirect target %q is not an https URL", req.URL.Redacted())
			}
			if len(via) >= 10 {
				return errors.New("plugin: stopped after 10 redirects")
			}
			return nil
		}
		req, rErr := http.NewRequestWithContext(context.Background(), http.MethodGet, source, nil)
		if rErr != nil {
			return nil, rErr
		}
		resp, dErr := guarded.Do(req)
		if dErr != nil {
			return nil, dErr
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, plugin.MaxPackageSize+1))
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("download plugin %s: %s", source, resp.Status)
		}
		if int64(len(data)) > plugin.MaxPackageSize {
			return nil, fmt.Errorf("plugin archive exceeds %d bytes", plugin.MaxPackageSize)
		}
		man, shaHex, iErr := plugin.InspectArchive(data)
		if iErr != nil {
			return nil, iErr
		}
		listing := plugin.Listing{
			ID:          man.ID,
			Name:        man.Name,
			Version:     man.Version,
			Description: man.Description,
			Author:      man.Author,
			Icon:        man.Icon,
			Permissions: man.Permissions,
			SHA256:      shaHex,
		}
		inst, err = mgr.InstallArchive(data, listing)
	} else {
		// 3. Catalog plugin ID lookup.
		regURL := a.pluginRegistryURL()
		if regURL == "" {
			regURL = defaultPluginRegistryURL
		}
		idx, fErr := plugin.FetchIndex(context.Background(), client, regURL)
		if fErr != nil {
			return nil, fmt.Errorf("fetch plugin catalog: %w", fErr)
		}
		var chosen *plugin.Listing
		for i := range idx.Plugins {
			if strings.EqualFold(idx.Plugins[i].ID, source) {
				chosen = &idx.Plugins[i]
				break
			}
		}
		if chosen == nil {
			return nil, fmt.Errorf("plugin %q not found in local path or catalog", source)
		}
		inst, err = mgr.Install(context.Background(), client, *chosen)
	}
	if err != nil {
		return nil, err
	}
	if err := mgr.SetEnabled(inst.Manifest.ID, true); err != nil {
		return nil, err
	}
	inst.Enabled = true
	a.syncPluginsAfterControl(inst.Manifest.ID, true)
	return map[string]any{
		"id":      inst.Manifest.ID,
		"name":    inst.Manifest.Name,
		"version": inst.Manifest.Version,
		"enabled": inst.Enabled,
		"dir":     inst.Dir,
	}, nil
}

type pluginUpdateItem struct {
	ID               string              `json:"id"`
	Name             string              `json:"name"`
	FromVersion      string              `json:"fromVersion"`
	ToVersion        string              `json:"toVersion,omitempty"`
	Status           string              `json:"status"`
	Enabled          bool                `json:"enabled"`
	AddedPermissions []plugin.Permission `json:"addedPermissions,omitempty"`
	Error            string              `json:"error,omitempty"`
}

func (a *App) ctlPluginUpdate(ctx context.Context, raw []byte) (any, error) {
	var p struct {
		ID    string              `json:"id"`
		Check bool                `json:"check"`
		Allow []plugin.Permission `json:"allowPermissions"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(p.ID)
	if len(p.Allow) > 0 && (id == "" || p.Check) {
		return nil, errors.New("grant permissions only when updating one named plugin")
	}
	for _, perm := range p.Allow {
		if _, ok := plugin.Permissions[perm]; !ok {
			return nil, fmt.Errorf("unknown plugin permission %q", perm)
		}
	}
	type source struct {
		manager   *plugin.Manager
		client    *http.Client
		url       string
		installed []*plugin.Installed
	}
	setup, err := a.invokeOnMain(ctx, func() (any, error) {
		mgr := a.pluginManagerForControl()
		installed, _, err := mgr.Scan()
		url := a.pluginRegistryURL()
		if url == "" {
			url = defaultPluginRegistryURL
		}
		return source{mgr, a.pluginHTTPClient(60 * time.Second), url, installed}, err
	})
	if err != nil {
		return nil, err
	}
	src := setup.(source)
	targets := src.installed
	if id != "" {
		i := slices.IndexFunc(targets, func(inst *plugin.Installed) bool { return strings.EqualFold(inst.Manifest.ID, id) })
		if i < 0 {
			return nil, fmt.Errorf("plugin %q is not installed", id)
		}
		targets = targets[i : i+1]
	}
	byID := make(map[string]plugin.Listing)
	if len(targets) > 0 {
		idx, err := plugin.FetchIndex(ctx, src.client, src.url)
		if err != nil {
			return nil, fmt.Errorf("fetch plugin catalog: %w", err)
		}
		for _, l := range idx.Plugins {
			byID[l.ID] = l
		}
	}

	results := make([]pluginUpdateItem, 0, len(targets))
	updatesAvailable := 0
	updatedCount := 0
	failedCount := 0
	confirmationCount := 0
	for _, inst := range targets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m := inst.Manifest
		item := pluginUpdateItem{
			ID:          m.ID,
			Name:        m.Name,
			FromVersion: m.Version,
			Enabled:     inst.Enabled,
		}
		listing, ok := byID[m.ID]
		if !ok {
			if id != "" {
				return nil, fmt.Errorf("plugin %q not found in catalog", m.ID)
			}
			item.Status = "not_in_catalog"
			results = append(results, item)
			continue
		}
		item.ToVersion = listing.Version
		if !plugin.IsNewerVersion(listing.Version, m.Version) {
			item.Status = "up_to_date"
			results = append(results, item)
			continue
		}
		updatesAvailable++
		if p.Check {
			item.Status = "available"
			item.AddedPermissions = plugin.AddedPermissions(m.Permissions, listing.Permissions)
			results = append(results, item)
			continue
		}
		item, err = a.applyControlPluginUpdate(ctx, src.manager, src.client, listing, item, p.Allow)
		if err != nil {
			if id != "" {
				return nil, err
			}
			item.Status = "failed"
			item.Error = err.Error()
			failedCount++
		} else if item.Status == "requires_confirmation" {
			confirmationCount++
		} else if item.Status == "updated" {
			updatedCount++
		}
		results = append(results, item)
	}
	return map[string]any{
		"checked":           len(targets),
		"updatesAvailable":  updatesAvailable,
		"updatedCount":      updatedCount,
		"failedCount":       failedCount,
		"confirmationCount": confirmationCount,
		"check":             p.Check,
		"plugins":           results,
	}, nil
}

func (a *App) applyControlPluginUpdate(ctx context.Context, mgr *plugin.Manager, client *http.Client, listing plugin.Listing, item pluginUpdateItem, allow []plugin.Permission) (pluginUpdateItem, error) {
	_, staged, err := mgr.PrepareDownload(ctx, client, listing)
	if err != nil {
		return item, err
	}
	defer staged.Discard()
	out, err := a.invokeOnMain(ctx, func() (any, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		installed, _, err := mgr.Scan()
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(installed, func(p *plugin.Installed) bool { return p.Manifest.ID == listing.ID })
		if i < 0 {
			return nil, fmt.Errorf("plugin %q is no longer installed", listing.ID)
		}
		current := installed[i]
		result := item
		result.FromVersion, result.Enabled = current.Manifest.Version, current.Enabled
		if !plugin.IsNewerVersion(listing.Version, current.Manifest.Version) {
			result.Status = "up_to_date"
			return result, nil
		}
		result.AddedPermissions = plugin.AddedPermissions(current.Manifest.Permissions, staged.Manifest.Permissions)
		processChange := staged.Manifest.Runtime == plugin.RuntimeProcess && current.Manifest.Runtime != plugin.RuntimeProcess
		if processChange || len(plugin.AddedPermissions(allow, result.AddedPermissions)) > 0 {
			result.Status = "requires_confirmation"
			return result, nil
		}
		if a.isPluginUpdating(listing.ID) || a.pluginRunState(listing.ID).busy {
			return nil, fmt.Errorf("plugin %q is busy, retry after it finishes", listing.ID)
		}
		updated, err := staged.CommitUpdate(current.Manifest)
		if err != nil {
			return nil, err
		}
		a.syncPluginsAfterControl(listing.ID, true)
		result.Enabled, result.Status = updated.Enabled, "updated"
		return result, nil
	})
	if err != nil {
		return item, err
	}
	return out.(pluginUpdateItem), nil
}

func (a *App) ctlPluginUninstall(raw []byte) (any, error) {
	var p struct {
		ID string `json:"id"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(p.ID)
	if id == "" {
		return nil, errors.New("plugin id is required")
	}
	mgr := a.pluginManagerForControl()
	installed, _, err := mgr.Scan()
	if err != nil {
		return nil, err
	}
	found := false
	for _, inst := range installed {
		if inst.Manifest.ID == id {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("plugin %q is not installed", id)
	}
	if a.plugins != nil {
		a.closePluginInstance(id)
	}
	if err := mgr.Uninstall(id); err != nil {
		return nil, err
	}
	if a.plugins != nil {
		if a.pluginsUI.settings.open && a.pluginsUI.settings.pluginID == id {
			a.pluginsUI.settings = pluginSettingsState{}
		}
		delete(a.pluginsUI.status, id)
		a.reloadPlugins()
	}
	return map[string]any{
		"id":          id,
		"uninstalled": true,
	}, nil
}

// ---------------------------------------------------------------------------
// 9. Extra Doc / Space / App Helpers
// ---------------------------------------------------------------------------

func (a *App) ctlDocActive() (any, error) {
	live := a.isLiveWindow()
	if a.doc != nil && a.doc.loadErr == nil && a.doc.space != nil {
		wc := 0
		if docKind(a.doc.rel) == "markdown" {
			if txt, _, err := a.readMarkdownForControl(a.doc.space, a.doc.rel); err == nil {
				wc = countMarkdownWords(txt)
			}
		}
		return map[string]any{
			"liveWindow": live,
			"hasActive":  true,
			"space":      a.doc.space.Name,
			"spaceID":    a.doc.space.ID,
			"path":       a.doc.rel,
			"title":      vault.Title(a.doc.rel),
			"kind":       docKind(a.doc.rel),
			"dirty":      a.doc.dirty(),
			"wordCount":  wc,
		}, nil
	}
	sp := a.state.ActiveSpace()
	if sp != nil && sp.LastOpen != "" && a.exists(sp, sp.LastOpen) {
		wc := 0
		if docKind(sp.LastOpen) == "markdown" {
			if txt, _, err := a.readMarkdownForControl(sp, sp.LastOpen); err == nil {
				wc = countMarkdownWords(txt)
			}
		}
		return map[string]any{
			"liveWindow":   live,
			"hasActive":    true,
			"fromLastOpen": true,
			"space":        sp.Name,
			"spaceID":      sp.ID,
			"path":         sp.LastOpen,
			"title":        vault.Title(sp.LastOpen),
			"kind":         docKind(sp.LastOpen),
			"dirty":        false,
			"wordCount":    wc,
		}, nil
	}
	spName, spID := "", ""
	if sp != nil {
		spName, spID = sp.Name, sp.ID
	}
	return map[string]any{
		"liveWindow": live,
		"hasActive":  false,
		"space":      spName,
		"spaceID":    spID,
		"path":       "",
		"title":      "",
		"kind":       "",
		"dirty":      false,
		"wordCount":  0,
	}, nil
}

type favoriteEntry struct {
	Space   string `json:"space"`
	SpaceID string `json:"spaceID"`
	Path    string `json:"path"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`
}

func (a *App) ctlDocFavorites() (any, error) {
	items := make([]favoriteEntry, 0, len(a.state.Favorites))
	for _, f := range a.state.Favorites {
		spName := f.Space
		if sp := a.state.Get(f.Space); sp != nil {
			spName = sp.Name
		}
		items = append(items, favoriteEntry{
			Space:   spName,
			SpaceID: f.Space,
			Path:    f.Path,
			Title:   vault.Title(f.Path),
			Kind:    docKind(f.Path),
		})
	}
	return map[string]any{
		"count":     len(items),
		"favorites": items,
	}, nil
}

type pinnedEntry struct {
	Path  string `json:"path"`
	Title string `json:"title"`
	Dir   bool   `json:"dir,omitempty"`
	Kind  string `json:"kind,omitempty"`
}

func (a *App) ctlDocPinned(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, err := a.resolveTargetSpace(p.Space)
	if err != nil {
		return nil, err
	}
	items := make([]pinnedEntry, 0, len(sp.Pins))
	for _, rel := range sp.Pins {
		isDir := false
		if full, rErr := resolveFile(sp, rel); rErr == nil {
			if info, stErr := os.Stat(full); stErr == nil && info.IsDir() {
				isDir = true
			}
		}
		entry := pinnedEntry{
			Path:  rel,
			Title: vault.Title(rel),
			Dir:   isDir,
		}
		if isDir {
			entry.Title = path.Base(rel)
		} else {
			entry.Kind = docKind(rel)
		}
		items = append(items, entry)
	}
	return map[string]any{
		"space":  sp.Name,
		"count":  len(items),
		"pinned": items,
	}, nil
}

type folderEntry struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	DocCount int    `json:"docCount"`
}

func countVaultFolderDocs(nodes []*vault.Node) int {
	n := 0
	for _, node := range nodes {
		if node.Dir {
			n += countVaultFolderDocs(node.Children)
		} else {
			n++
		}
	}
	return n
}

func (a *App) ctlDocFolders(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, err := a.resolveTargetSpace(p.Space)
	if err != nil {
		return nil, err
	}
	tree, err := readTree(sp)
	if err != nil {
		return nil, err
	}
	folders := make([]folderEntry, 0)
	var walk func(nodes []*vault.Node)
	walk = func(nodes []*vault.Node) {
		for _, n := range nodes {
			if !n.Dir {
				continue
			}
			folders = append(folders, folderEntry{
				Path:     n.Path,
				Name:     n.Name,
				DocCount: countVaultFolderDocs(n.Children),
			})
			walk(n.Children)
		}
	}
	walk(tree)
	return map[string]any{
		"space":   sp.Name,
		"count":   len(folders),
		"folders": folders,
	}, nil
}

func (a *App) ctlDocRandom(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
		Dir   string `json:"dir"`
		Open  bool   `json:"open"`
		Read  bool   `json:"read"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, err := a.resolveTargetSpace(p.Space)
	if err != nil {
		return nil, err
	}
	subDir := strings.Trim(strings.ReplaceAll(strings.TrimSpace(p.Dir), `\`, "/"), "/")
	if subDir == "." {
		subDir = ""
	}
	all := allDocPathsInSpace(sp)
	candidates := make([]string, 0, len(all))
	for _, rel := range all {
		if subDir != "" && !strings.HasPrefix(rel, subDir+"/") {
			continue
		}
		candidates = append(candidates, rel)
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("no documents found in space %q", sp.Name)
	}
	nBig, err := rand.Int(rand.Reader, big.NewInt(int64(len(candidates))))
	if err != nil {
		return nil, err
	}
	chosen := candidates[nBig.Int64()]
	if p.Open {
		a.finishDocPostActions(sp, chosen, false, false, true)
	}
	res := map[string]any{
		"space":  sp.Name,
		"path":   chosen,
		"title":  vault.Title(chosen),
		"kind":   docKind(chosen),
		"opened": p.Open,
	}
	if p.Read && docKind(chosen) == "markdown" {
		if txt, _, rErr := a.readMarkdownForControl(sp, chosen); rErr == nil {
			res["content"] = txt
		}
	}
	return res, nil
}

type outlineHeading struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
	Line  int    `json:"line"`
}

func (a *App) ctlDocOutline(raw []byte) (any, error) {
	var p struct {
		Space string `json:"space"`
		Path  string `json:"path"`
		File  string `json:"file"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	sp, rel, err := a.resolveDocForControl(p.Space, p.Path, p.File, true)
	if err != nil {
		return nil, err
	}
	headings := make([]outlineHeading, 0)
	if docKind(rel) == "markdown" {
		src, _, rErr := a.readMarkdownForControl(sp, rel)
		if rErr != nil {
			return nil, rErr
		}
		walkMarkdownBodyLines(src, func(lineNum int, line string, _ string) {
			if lvl, title, ok := parseATXHeading(strings.TrimSpace(line)); ok {
				headings = append(headings, outlineHeading{
					Level: lvl,
					Text:  title,
					Line:  lineNum,
				})
			}
		})
	} else if vfs := a.qaSpace(sp.ID); vfs != nil {
		if rawOL, oErr := vfs.Outline(rel); oErr == nil {
			for _, line := range strings.Split(rawOL, "\n") {
				trimmed := strings.TrimSpace(line)
				if trimmed == "" || strings.HasPrefix(trimmed, "(") || strings.HasSuffix(trimmed, "lines.") {
					continue
				}
				fields := strings.SplitN(trimmed, " ", 2)
				if len(fields) == 2 {
					if ln, convErr := strconv.Atoi(fields[0]); convErr == nil {
						indent := len(fields[1]) - len(strings.TrimLeft(fields[1], " "))
						headings = append(headings, outlineHeading{
							Level: max(1, indent/2+1),
							Text:  strings.TrimSpace(fields[1]),
							Line:  ln,
						})
					}
				}
			}
		}
	}
	return map[string]any{
		"space":    sp.Name,
		"path":     rel,
		"count":    len(headings),
		"headings": headings,
	}, nil
}

func (a *App) ctlAppVersion() (any, error) {
	commit, buildTime := "", ""
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				commit = s.Value
				if len(commit) > 12 {
					commit = commit[:12]
				}
			case "vcs.time":
				buildTime = s.Value
			}
		}
	}
	return map[string]any{
		"version":      Version,
		"commit":       commit,
		"buildTime":    buildTime,
		"goVersion":    runtime.Version(),
		"os":           runtime.GOOS,
		"arch":         runtime.GOARCH,
		"configDir":    a.cfg.ConfigDir,
		"documentsDir": a.defaultSpacesDir(),
		"liveWindow":   a.isLiveWindow(),
	}, nil
}

func (a *App) ctlAppReload() (any, error) {
	live := a.isLiveWindow()
	if live {
		clear(a.pageTrees)
		a.invalidateResolvedImages()
		a.invalidateConflictsCache()
		if a.state != nil {
			for _, sp := range a.state.Spaces {
				a.invalidatePageDBCache(sp.ID)
				a.refreshOpenDatabases(sp.ID)
			}
		}
		a.refreshTree()
		a.refreshSearch()
		if a.plugins != nil {
			a.reloadPlugins()
		}
		a.syncWatches()
	} else {
		if st, err := a.store.Load(); err == nil {
			a.state = st
		}
		a.syncTree()
	}
	activeName := ""
	if sp := a.state.ActiveSpace(); sp != nil {
		activeName = sp.Name
	}
	return map[string]any{
		"ok":          true,
		"liveWindow":  live,
		"activeSpace": activeName,
		"spaceCount":  len(a.state.Spaces),
	}, nil
}
