package document

import "slices"

// MapLinks changes link URLs (Run.Style.Link) without touching text, styles
// or selection. Callers decide which URLs change, so document links stay put
// unless the caller maps them too: attachments are the only links they mean.
func (d *Document) MapLinks(change func(string) string) {
	var walk func([]*Block)
	walk = func(blocks []*Block) {
		for _, b := range blocks {
			for i := range b.Runs {
				if b.Runs[i].Style.Link != "" {
					b.Runs[i].Style.Link = change(b.Runs[i].Style.Link)
				}
			}
			walk(b.Children)
		}
	}
	walk(d.Blocks)
}

// LinkURLs includes links reachable through undo and redo, so moving a
// document does not strand an attachment that an earlier edit can restore.
func (e *Engine) LinkURLs() []string {
	var urls []string
	addURL := func(url string) {
		if url != "" && !slices.Contains(urls, url) {
			urls = append(urls, url)
		}
	}
	collect := func(d *Document) {
		if d == nil {
			return
		}
		d.MapLinks(func(url string) string {
			addURL(url)
			return url
		})
	}
	collectRuns := func(runs []Run) {
		for _, r := range runs {
			addURL(r.Style.Link)
		}
	}
	collect(e.Doc)
	for _, h := range e.undo {
		collect(h.state.Doc)
		collectRuns(h.runs)
	}
	for _, h := range e.redo {
		collect(h.state.Doc)
		collectRuns(h.runs)
	}
	return urls
}

// RelocateSource changes the Markdown that all retained states keep of their
// file, as the host does the file itself. Undo goes on from the new one.
func (e *Engine) RelocateSource(change func(string) string) {
	known := map[string]string{}
	relocate := func(d *Document) {
		if d == nil || d.ImportSource == "" {
			return
		}
		next, ok := known[d.ImportSource]
		if !ok {
			next = change(d.ImportSource)
			known[d.ImportSource] = next
		}
		d.ImportSource = next
	}
	relocate(e.Doc)
	for _, entries := range [][]historyEntry{e.undo, e.redo} {
		for i := range entries {
			relocate(entries[i].state.Doc)
		}
	}
}

// RelocateLinks rebases all retained states as a file-system operation, not
// an editing step, for the attachment links the host moved with the document.
// Undo must never restore links relative to the old folder.
func (e *Engine) RelocateLinks(urls map[string]string) {
	change := func(url string) string {
		if to, ok := urls[url]; ok {
			return to
		}
		return url
	}
	e.notifyBeforeChange()
	e.Doc.MapLinks(change)
	for _, entries := range [][]historyEntry{e.undo, e.redo} {
		for ei := range entries {
			h := &entries[ei]
			if h.state.Doc != nil {
				h.state.Doc.MapLinks(change)
			}
			for ri := range h.runs {
				if h.runs[ri].Style.Link != "" {
					h.runs[ri].Style.Link = change(h.runs[ri].Style.Link)
				}
			}
		}
	}
	e.changed()
}
