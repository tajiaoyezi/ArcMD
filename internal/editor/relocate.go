package editor

import (
	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
)

// RelocateImages keeps compositions and undo history attached to the same
// pictures after the host moves a document. No user edit is introduced.
func (e *Editor) RelocateImages(urls map[string]string) {
	e.relocateSource(nil, urls)
	e.Engine.RelocateImages(urls)
	if e.composition != nil {
		e.composition.Doc.MapImages(func(url string) string {
			if to, ok := urls[url]; ok {
				return to
			}
			return url
		})
	}
	if e.leafComp != nil {
		for i := range e.leafComp.state.Runs {
			if url := e.leafComp.state.Runs[i].Image.URL; url != "" {
				if to, ok := urls[url]; ok {
					e.leafComp.state.Runs[i].Image.URL = to
				}
			}
		}
		e.leafComp.committedDoc = nil
	}
	clear(e.images)
	e.ready = false
	e.sync()
}

// RelocateLinks keeps compositions and undo history attached to the same
// attachment links after the host moves a document. No user edit is
// introduced.
func (e *Editor) RelocateLinks(urls map[string]string) {
	if len(urls) == 0 {
		return
	}
	e.relocateSource(urls, nil)
	e.Engine.RelocateLinks(urls)
	if e.composition != nil {
		e.composition.Doc.MapLinks(func(url string) string {
			if to, ok := urls[url]; ok {
				return to
			}
			return url
		})
	}
	if e.leafComp != nil {
		for i := range e.leafComp.state.Runs {
			if url := e.leafComp.state.Runs[i].Style.Link; url != "" {
				if to, ok := urls[url]; ok {
					e.leafComp.state.Runs[i].Style.Link = to
				}
			}
		}
		e.leafComp.committedDoc = nil
	}
	e.sync()
}

// relocateSource has the blocks that links and images name others in keep the
// text of the author.
func (e *Editor) relocateSource(links, images map[string]string) {
	change := func(source string) string { return RelocateSource(source, links, images) }
	e.Engine.RelocateSource(change)
	if e.composition != nil {
		e.composition.Doc.ImportSource = change(e.composition.Doc.ImportSource)
	}
}

// RenameInProse is Engine.MapProse for names that others gave something new,
// so the blocks with them keep the text of the author otherwise.
func (e *Editor) RenameInProse(rename func(string) string) bool {
	if !e.Engine.MapProse(rename) {
		return false
	}
	e.Doc.ImportSource = renameInSource(e.Doc.ImportSource, rename)
	return true
}

// LinkInProse is Engine.LinkProse for names that others gave something new, so
// the blocks with them keep the text of the author otherwise.
func (e *Editor) LinkInProse(find func(string) []document.ProseLink) bool {
	if !e.Engine.LinkProse(find) {
		return false
	}
	e.Doc.ImportSource = linkInSource(e.Doc.ImportSource, find)
	return true
}

// RelocateRaw keeps compositions and undo history attached to the same files
// after the host moves what raw blocks and the front matter name. No user edit
// is introduced.
func (e *Editor) RelocateRaw(raw, frontmatter func(string) string) bool {
	leafStart := func() int {
		if e.leafComp == nil {
			return 0
		}
		leaf, _ := e.Engine.LeafByID(e.leafComp.state.BlockID)
		return leaf.Start
	}
	caret, start := e.Engine.Caret, leafStart()
	if !e.Engine.RelocateRaw(raw, frontmatter) {
		return false
	}
	if e.mark != nil {
		by := e.Engine.Caret - caret
		e.mark = &ui.TextInputRange{Start: e.mark.Start + by, End: e.mark.End + by}
	}
	if e.composition != nil {
		e.composition.RelocateRaw(raw, frontmatter)
	}
	if e.leafComp != nil {
		by := leafStart() - start
		e.leafComp.state.Anchor += by
		e.leafComp.state.Caret += by
		e.leafComp.committedDoc = nil
	}
	clear(e.databaseSnapshots)
	e.ready = false
	e.sync()
	return true
}
