package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/fsutil"
)

// What the user decided about conflicts that are not settled yet is written to
// merges.json in the configuration folder as ArcMD closes. It is taken up when
// they come back to the conflict.

// keptMerge is what was decided about one file.
type keptMerge struct {
	Source mergeSource `json:"source"`
	Space  string      `json:"space"`
	Rel    string      `json:"path"`
	Copy   string      `json:"copy,omitempty"`   // the copy it is merged with
	Base   string      `json:"base"`             // what both sides began with: another text is another conflict
	Texts  [3]string   `json:"texts"`            // what it was read from
	Found  *[3]string  `json:"found,omitempty"`  // what the places were found in, if that is something else
	Places []keptPlace `json:"places,omitempty"` // all of them, in order
	Undone []bool      `json:"undone,omitempty"` // of all that was taken without asking
}

type keptPlace struct {
	Choice mergeChoice `json:"choice,omitempty"`
	Own    []string    `json:"own,omitempty"`   // the lines the user wrote, as they were used
	Draft  string      `json:"draft,omitempty"` // the document they wrote them in
	Began  string      `json:"began,omitempty"`
}

const keptMergesVersion = 1

type keptMergesFile struct {
	Version int         `json:"version"`
	Merges  []keptMerge `json:"merges"`
}

func (a *App) keptMergesPath() string { return filepath.Join(a.cfg.ConfigDir, "merges.json") }

// readKeptMerges reads what an earlier run left, once.
func (a *App) readKeptMerges() {
	if a.keptRead {
		return
	}
	a.keptRead = true
	raw, err := os.ReadFile(a.keptMergesPath())
	var file keptMergesFile
	if err == nil && json.Unmarshal(raw, &file) == nil && file.Version == keptMergesVersion {
		a.keptMerges = file.Merges
	}
}

// keepMerges writes down what was decided about the conflicts that are not
// settled, also about those the user did not come back to in this run.
func (a *App) keepMerges() error {
	a.readKeptMerges()
	a.dropKeptMerges()
	all := slices.Clone(a.keptMerges)
	for _, m := range a.merges {
		if k, ok := m.kept(); ok {
			all = append(all, k)
		}
	}
	if len(all) == 0 {
		if err := os.Remove(a.keptMergesPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	raw, err := json.Marshal(keptMergesFile{keptMergesVersion, all})
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(a.keptMergesPath(), raw, 0o600)
}

// dropKeptMerges forgets what is about conflicts that are over.
func (a *App) dropKeptMerges() {
	a.keptMerges = slices.DeleteFunc(a.keptMerges, func(k keptMerge) bool {
		m := &docMerge{a: a, source: k.Source, space: a.state.Get(k.Space), rel: k.Rel}
		m.cloud.ConflictCopyPath = k.Copy
		return m.space == nil || m.known() && !m.waits()
	})
}

// kept is what was decided in m. It reports false when that is nothing, or m
// is over with this run: what another program wrote is saved or asked about
// before ArcMD closes.
func (m *docMerge) kept() (keptMerge, bool) {
	if m.ended || m.mergeText == nil || m.source == mergeDisk {
		return keptMerge{}, false
	}
	k := keptMerge{Source: m.source, Space: m.space.ID, Rel: m.rel, Copy: m.cloud.ConflictCopyPath, Base: m.from[0], Texts: m.mergeText.texts}
	if m.found != k.Texts {
		k.Found = &m.found
	}
	any := false
	for _, p := range m.places {
		at := keptPlace{Choice: p.choice}
		if p.choice == chooseOwn {
			at.Own = p.own.lines
		}
		if p.writes() {
			if text, err := p.draft.Committed().EncodeFile(); err == nil {
				at.Draft, at.Began = text, p.began
			}
		}
		k.Places = append(k.Places, at)
		any = any || at.Choice != chooseNone || at.Draft != ""
	}
	for _, auto := range m.autos {
		k.Undone = append(k.Undone, auto.undone)
		any = any || auto.undone
	}
	return k, any
}

// keptAt is the index of what was decided about c in an earlier run, or -1.
func (a *App) keptAt(c conflict) int {
	if a.readKeptMerges(); c.space == nil {
		return -1
	}
	return slices.IndexFunc(a.keptMerges, func(k keptMerge) bool {
		return k.Source == c.source && k.Space == c.space.ID && k.Rel == c.rel && k.Copy == c.cloud.ConflictCopyPath
	})
}

// decided is how many places have a choice.
func (k keptMerge) decided() int {
	n := 0
	for _, p := range k.Places {
		if p.Choice != chooseNone {
			n++
		}
	}
	return n
}

// takeKept has m go on from what was decided in an earlier run. base is what
// both sides began with.
func (m *docMerge) takeKept(base string) {
	i := m.a.keptAt(m.conflict())
	if i < 0 {
		return
	}
	k := m.a.keptMerges[i]
	m.a.keptMerges = slices.Delete(m.a.keptMerges, i, i+1)
	if k.Base != base {
		return
	}
	found := k.Texts
	if k.Found != nil {
		found = *k.Found
	}
	was := newMergeText(found[0], found[1], found[2], fileName(m.rel))
	if len(was.places) != len(k.Places) || len(was.autos) != len(k.Undone) {
		return // another version of ArcMD found other places
	}
	was.texts = k.Texts
	for i, p := range was.places {
		at := k.Places[i]
		p.choice, p.own.lines = at.Choice, at.Own
		if doc, err := model.Decode(at.Draft); at.Draft != "" && err == nil {
			p.draft, p.began = editor.FromOwnedDocument(doc), at.Began
		}
	}
	for i, auto := range was.autos {
		auto.undone = k.Undone[i]
	}
	for _, p := range was.places {
		if p.choice == chooseOwn {
			was.useOwn(p, p.own.lines)
		}
	}
	m.mergeText = was
}
