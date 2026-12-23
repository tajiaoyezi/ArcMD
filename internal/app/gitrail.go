package app

import (
	"maps"
	"math"
	"slices"
	"time"

	"github.com/Ciao1019/ArcMD/internal/spacegit"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type gitKind uint8

const (
	gitCommitRow gitKind = iota
	gitOlderRow          // stands for what is not read yet
	gitFoldRow           // stands for the commits of a branch left behind
	gitStartRow          // a branch begun at an older version, without commits yet
	gitMergeRow          // a merge with the remote that still needs decisions
	gitEventRow
)

// gitDot is how the dot of a row looks.
type gitDot uint8

const (
	gitDotPlain gitDot = iota
	gitDotCurrent
	gitDotOff
	gitDotWarn
	gitDotFailed
)

type gitTone uint8

const (
	gitToneNone gitTone = iota
	gitToneOK
	gitToneWarn
	gitToneFailed
)

// gitRow is a row of one of the two timelines: what it tells, the rows its
// lines come from, and how far its motions are.
type gitRow struct {
	key    string
	kind   gitKind
	title  string
	icon   *ui.SVG // nil shows the author's mark
	author string
	tag    string // the branch that ends here
	more   int    // how many others do
	count  int    // its files; for a fold its commits
	when   time.Time
	up     bool // the remote does not have it yet
	dot    gitDot
	stop   bool   // where a branch left behind ends
	to     string // the branch that has it when the current version does not
	can    bool   // its version can be gone to
	open   bool   // a fold that shows its commits
	node   spacegit.CommitNode

	parents []string
	lane    int

	// What a row of the activity tells.
	day   string // at the first row of a day
	says  []gitWord
	badge string
	tone  gitTone
	note  string
	work  bool

	m gitMotion
}

// gitWord is a piece of what a row tells.
type gitWord struct {
	text string
	kind uint8
	icon *ui.SVG
}

const (
	gitWordPlain uint8 = iota
	gitWordChip
	gitWordTitle
	gitWordNumber
	gitWordPerson
)

// gitMotion holds when the motions of a row begin. The zero time is long ago.
type gitMotion struct {
	born, gone time.Time // it shows from and until then
	grow       float32
	rise       gitRise

	dotAt                      time.Time
	dotDelay, dotTime, dotFrom float32
	was                        gitDot
	wasStop                    bool
	looked                     time.Time

	sweep, sheen   time.Time
	raised, pushed time.Time // its arrow comes, and leaves
	turned         time.Time // it became another version
	badged         time.Time
	settled        time.Time // until then it is at work
}

// gitEntry is how a new row comes in, in milliseconds.
type gitEntry struct {
	grow, rise, y, blur float32
	line, lineTime      float32
	comet               bool
	ease                ui.Easing
	dot, dotTime, from  float32
	sweep, sheen        float32
}

const gitLeave = float32(150)

var (
	gitEase = ui.CubicBezier(.25, .46, .45, .94)

	gitCommitIn = gitEntry{grow: 100, rise: 95, y: 8, line: 5, lineTime: 75, ease: sideEase, dot: 10, dotTime: 85, from: .3, sweep: 60, sheen: 310}
	gitMergeIn  = gitEntry{grow: 100, rise: 95, y: 8, line: 30, lineTime: 170, comet: true, dot: 260, dotTime: 85, from: .3, sweep: 200, sheen: 450}
	gitStartIn  = gitEntry{grow: 110, rise: 120, y: 8, lineTime: 215, ease: gitEase, dot: 5, dotTime: 85, from: .3, sweep: 85, sheen: 320}
	gitUnfoldIn = gitEntry{grow: 130, rise: 130, y: 6, blur: 4, line: 30, lineTime: 170, ease: sideEase, dotTime: 85, from: .3}
	gitEventIn  = gitEntry{grow: 80, rise: 130, y: 2, blur: 4, line: 40, lineTime: 150, comet: true, dot: 264, dotTime: 100, from: .2, sweep: 80}
)

// gitEdge is the line from a row to one that came out of it.
type gitEdge struct {
	from, to  string
	merge     bool // it arrives from another lane
	off, warn bool

	wasOff, wasWarn bool
	looked, gone    time.Time

	trace       time.Time
	delay, time float32
	comet       bool
	ease        ui.Easing
}

// gitCue tells how rows that changed together come and go.
type gitCue struct {
	quiet bool
	// gap and drop are the milliseconds between rows that come in, or leave,
	// one after another.
	gap, drop float32
}

// gitList is a timeline as it shows. Rows are kept while what they tell
// changes, so that a line of text keeps the focus and a motion its place.
type gitList struct {
	events bool
	rows   map[string]*gitRow
	order  []string
	edges  []*gitEdge
	// shown are the rows that are in by now, gone ones until they left.
	shown []string
	// alias has a commit take the row of what it came from.
	alias map[string]string
	at    map[string]ui.Element

	rev    *ui.Signal[uint64]
	scroll *ui.ScrollState
	view   ui.Element
	column ui.Element
	filled bool

	// placed says that the list is at its end, or where the user scrolled it.
	placed bool
	// held is where the list stays scrolled until heldUntil, while a row
	// that is not the last one shows more.
	held      float32
	heldUntil time.Time
	// older says that rows are to come in above the first one, which
	// stays where it is.
	older bool
}

func newGitList(events bool) *gitList {
	return &gitList{
		events: events, rows: map[string]*gitRow{}, alias: map[string]string{}, at: map[string]ui.Element{},
		rev: ui.NewSignal(uint64(0)), scroll: ui.NewScrollState(),
	}
}

// row returns the row of key for a binding, which runs again when any
// changes. A row that left is empty.
func (l *gitList) row(key string) *gitRow {
	l.rev.Get()
	if r := l.rows[key]; r != nil {
		return r
	}
	return &gitRow{key: key}
}

func (l *gitList) keyOf(key string) string {
	if k, ok := l.alias[key]; ok {
		return k
	}
	return key
}

// gitMaxIndent is how far lanes push what the rows tell to the right at most.
// More of them stand closer together.
const gitMaxIndent = float32(48)

// indent is how far n lanes push what the rows tell to the right. The activity
// has room for three without that.
func (l *gitList) indent(n int) float32 {
	if l.events {
		return min(gitMaxIndent, 13*float32(max(0, n-3)))
	}
	return min(gitMaxIndent, 16*float32(n-1))
}

// laneX is the middle of one of n lanes.
func (l *gitList) laneX(lane, n int) float32 {
	left, gap, room := float32(22), float32(16), l.indent(n)
	if l.events {
		left, gap, room = 20, 13, room+26
	}
	return left + min(gap, room/float32(max(1, n-1)))*float32(lane)
}

// quiet says that a row tells about others: no line leads to it.
func (k gitKind) quiet() bool { return k == gitFoldRow || k == gitOlderRow }

// lanes is how many lanes the rows that show take.
func (l *gitList) lanes() int {
	l.rev.Get()
	n := 1
	for _, k := range l.shown {
		if r := l.rows[k]; !r.kind.quiet() {
			n = max(n, r.lane+1)
		}
	}
	return n
}

// update has the list show rows, and has what is new, gone or different move.
func (l *gitList) update(fx *gitFX, rows []gitRow, cue gitCue) {
	quiet := cue.quiet || !l.filled || fx.still()
	l.filled = true
	var now time.Time
	if !quiet {
		now = fx.now()
	}
	was := map[string]int{}
	if !quiet {
		for k, r := range l.rows {
			if !r.kind.quiet() && r.m.gone.IsZero() {
				was[k] = r.lane
			}
		}
	}
	lanes := gitLanes(rows, was)

	next := make(map[string]*gitRow, len(rows))
	order := make([]string, 0, len(rows))
	entries := map[string]gitEntry{}
	come, pushed := float32(0), float32(0)
	last := 0 // the last row that was there before
	for i, r := range rows {
		if o := l.rows[r.key]; o != nil && o.m.gone.IsZero() {
			last = i
		}
	}
	for i := range rows {
		r := &rows[i]
		r.lane = lanes[i]
		old := l.rows[r.key]
		switch {
		case quiet:
		case old == nil || !old.m.gone.IsZero():
			in := gitCommitIn
			switch {
			case l.events:
				in = gitEventIn
				if len(r.parents) == 0 {
					in.dot = 60
				}
			case r.kind == gitStartRow:
				in = gitStartIn
			case i < last:
				in = gitUnfoldIn
			case len(r.parents) > 1:
				in = gitMergeIn
			}
			entries[r.key] = in
			m := &r.m
			m.born = now.Add(millis(come))
			come += cue.gap
			if m.grow = in.grow; l.older {
				m.grow = 0 // the list scrolls by the room it takes
			}
			m.rise = gitRise{m.born, 0, in.rise, in.y, in.blur}
			m.dotAt, m.dotDelay, m.dotTime, m.dotFrom = m.born, in.dot, in.dotTime, in.from
			if in.sweep > 0 {
				m.sweep = m.born.Add(millis(in.sweep))
			}
			if in.sheen > 0 {
				m.sheen = m.born.Add(millis(in.sheen))
			}
			if r.badge != "" {
				m.badged = m.born.Add(millis(480))
			}
			if l.events && cue.gap > 0 {
				m.settled = m.born.Add(millis(cue.gap))
			}
			fx.until(m.born, max(900, cue.gap))
		default:
			m := &r.m
			*m = old.m
			if old.up && !r.up {
				m.pushed = now.Add(millis(pushed))
				pushed += cue.drop
				fx.until(m.pushed, 300)
			} else if !old.up && r.up {
				m.raised, m.pushed = now, time.Time{}
				fx.until(now, 160)
			}
			if old.dot != r.dot || old.stop != r.stop {
				m.was, m.wasStop, m.looked = old.dot, old.stop, now
				fx.until(now, 200)
				if old.dot == gitDotOff && r.dot == gitDotCurrent {
					m.sheen = now.Add(millis(420))
					fx.until(m.sheen, 310)
				}
			}
			if old.kind == gitMergeRow && r.kind == gitCommitRow {
				m.looked = now.Add(millis(240))
				m.sweep, m.sheen = now.Add(millis(200)), now.Add(millis(700))
				fx.until(now, 1100)
			} else if old.kind == gitStartRow && r.kind == gitCommitRow {
				m.turned = now
				m.sweep, m.sheen = now.Add(millis(60)), now.Add(millis(520))
				fx.until(now, 1000)
			}
			if old.badge != r.badge {
				m.badged = now
				fx.until(now, 120)
			}
		}
		next[r.key] = r
		order = append(order, r.key)
	}

	// A row that leaves keeps its place behind the one it followed.
	behind := map[string][]string{}
	if !quiet {
		prev, gone := "", []string{}
		for _, k := range l.order {
			if next[k] != nil {
				prev = k
				continue
			}
			behind[prev] = append(behind[prev], k)
			next[k] = l.rows[k]
			if next[k].m.gone.IsZero() {
				gone = append(gone, k)
			}
		}
		slices.Reverse(gone)
		for i, k := range gone {
			next[k].m.gone = now.Add(millis(cue.drop * float32(i)))
			fx.until(next[k].m.gone, gitLeave+40)
		}
	}
	arranged := slices.Clone(behind[""])
	for _, k := range order {
		arranged = append(append(arranged, k), behind[k]...)
	}

	l.link(fx, next, order, entries, quiet, now)
	l.rows, l.order = next, arranged
	l.show(now)
	l.rev.Set(l.rev.Peek() + 1)
}

// link has the lines follow the rows.
func (l *gitList) link(fx *gitFX, rows map[string]*gitRow, order []string, entries map[string]gitEntry, quiet bool, now time.Time) {
	old := map[[2]string]*gitEdge{}
	for _, e := range l.edges {
		old[[2]string{e.from, e.to}] = e
	}
	edges := make([]*gitEdge, 0, len(order))
	fresh := float32(0)
	for _, k := range order {
		r := rows[k]
		for n, p := range r.parents {
			from := rows[p]
			if from == nil {
				continue
			}
			id := [2]string{p, k}
			e := &gitEdge{from: p, to: k, merge: n > 0 && from.lane != r.lane,
				off: from.dot == gitDotOff || r.dot == gitDotOff, warn: r.dot == gitDotWarn}
			was := old[id]
			delete(old, id)
			in, entered := entries[k]
			switch {
			case quiet:
			case was == nil || !was.gone.IsZero() || entered:
				if entered {
					e.trace, e.delay, e.time, e.comet, e.ease = r.m.born, in.line, in.lineTime, in.comet, in.ease
					fx.until(e.trace, e.delay+2*e.time)
				}
			default:
				e.trace, e.delay, e.time, e.comet, e.ease = was.trace, was.delay, was.time, was.comet, was.ease
				e.looked, e.wasOff, e.wasWarn = was.looked, was.wasOff, was.wasWarn
				if was.off != e.off || was.warn != e.warn {
					e.looked, e.wasOff, e.wasWarn = now, was.off, was.warn
				}
				if was.warn && !e.warn {
					e.trace, e.delay, e.time, e.comet = now, 0, 260, true
				} else if was.off && !e.off {
					e.trace, e.delay, e.time, e.comet = now, fresh, 130, true
					fresh += 70
				}
				if e.trace.Equal(now) {
					fx.until(now, e.delay+2*e.time)
				}
			}
			edges = append(edges, e)
		}
	}
	if !quiet {
		for _, e := range l.edges {
			if old[[2]string{e.from, e.to}] == nil {
				continue
			}
			if e.gone.IsZero() {
				e.gone = now
				if r := rows[e.to]; r != nil && r.m.gone.After(now) {
					e.gone = r.m.gone
				}
			}
			edges = append(edges, e)
		}
	}
	l.edges = edges
}

// show brings shown up to date and reports whether it changed.
func (l *gitList) show(now time.Time) bool {
	shown := make([]string, 0, len(l.order))
	left := false
	for _, k := range l.order {
		m := &l.rows[k].m
		if !m.gone.IsZero() && !now.Before(m.gone.Add(millis(gitLeave))) {
			delete(l.rows, k)
			left = true
			continue
		}
		if m.born.IsZero() || !now.Before(m.born) {
			shown = append(shown, k)
		}
	}
	if left {
		l.order = slices.DeleteFunc(l.order, func(k string) bool { return l.rows[k] == nil })
		maps.DeleteFunc(l.at, func(k string, _ ui.Element) bool { return l.rows[k] == nil })
	}
	l.edges = slices.DeleteFunc(l.edges, func(e *gitEdge) bool {
		return !e.gone.IsZero() && !now.Before(e.gone.Add(millis(90)))
	})
	if slices.Equal(shown, l.shown) {
		return false
	}
	l.shown = shown
	return true
}

// step runs before every frame while something moves.
func (l *gitList) step(now time.Time) {
	if now.Before(l.heldUntil) {
		l.scroll.ScrollTo(0, l.held)
	}
	if l.show(now) {
		l.rev.Set(l.rev.Peek() + 1)
	}
}

// settle ends every motion, for a list that is made anew. One that shows
// already takes it over as rev changes.
func (l *gitList) settle() {
	for k, r := range l.rows {
		if !r.m.gone.IsZero() {
			delete(l.rows, k)
			continue
		}
		r.m = gitMotion{}
	}
	l.order = slices.DeleteFunc(l.order, func(k string) bool { return l.rows[k] == nil })
	l.edges = slices.DeleteFunc(l.edges, func(e *gitEdge) bool { return !e.gone.IsZero() })
	for _, e := range l.edges {
		*e = gitEdge{from: e.from, to: e.to, merge: e.merge, off: e.off, warn: e.warn}
	}
	l.at = map[string]ui.Element{}
	l.show(time.Time{})
}

// greet has light pass over the row of key, where something new begins.
func (l *gitList) greet(fx *gitFX, key string) {
	r := l.rows[key]
	if r == nil || fx.still() {
		return
	}
	now := fx.now()
	r.m.sweep, r.m.sheen = now.Add(millis(60)), now.Add(millis(520))
	fx.until(now, 1000)
	l.rev.Set(l.rev.Peek() + 1)
}

// hold keeps the rows where they are while one of them shows more. A list
// that shows its end would keep that in view instead.
func (l *gitList) hold(fx *gitFX, ms float32) {
	now := fx.now()
	l.held, l.heldUntil = ui.Untrack(l.scroll.Y), now.Add(millis(ms))
	fx.until(now, ms)
}

// reveal scrolls as little as shows el, a row with what is below it.
func (l *gitList) reveal(el ui.Element, a ui.Animation) {
	const room = 6
	b, top := el.LayoutBounds(), l.column.LayoutBounds().Y
	y, h := ui.Untrack(l.scroll.Y), l.view.LayoutBounds().H
	to := y
	if end := b.Y + b.H - top + room; end > to+h {
		to = end - h
	}
	to = min(to, max(0, b.Y-top-room))
	if to != y {
		l.scroll.ScrollTo(0, to, a)
	}
}

// ups counts the versions the remote does not have.
func (l *gitList) ups() int {
	n := 0
	for _, r := range l.rows {
		if r.up {
			n++
		}
	}
	return n
}

// done counts what happened and is over.
func (l *gitList) done() int {
	n := 0
	for _, r := range l.rows {
		if r.kind == gitEventRow && r.m.gone.IsZero() && !r.work && r.dot != gitDotWarn {
			n++
		}
	}
	return n
}

// arrive has the last rows come in one after another, as when the other
// timeline takes the place of this one.
func (l *gitList) arrive(fx *gitFX) {
	if fx.still() {
		return
	}
	now := fx.now()
	first := max(0, len(l.shown)-14)
	place := map[string]int{}
	for i, k := range l.shown {
		place[k] = i
		if i >= first {
			l.rows[k].m.rise = gitRise{now, float32(i-first) * 18, 130, 6, 3}
		}
	}
	for _, e := range l.edges {
		i := place[e.to]
		e.trace, e.delay, e.time, e.comet, e.ease = now, 40+14*float32(max(0, i-first)), 160, false, sideEase
	}
	fx.until(now, 60+14*18+320)
}

// gitLanes gives every row a lane. The line to a row runs down the row's
// lane, except that what a merge brings in stays in its own until it arrives:
// a row needs its lane from below its first parent to above the last merge
// that takes it in. Rows keep the lane they had where nothing else needs it,
// so that the picture does not jump. Any other takes the lane of the row it
// came from when that is free all the way, and the first free one when it is
// not.
func gitLanes(rows []gitRow, was map[string]int) []int {
	at := make(map[string]int, len(rows))
	parent, end := make([]int, len(rows)), make([]int, len(rows))
	for i, r := range rows {
		at[r.key], parent[i], end[i] = i, -1, i
	}
	for i, r := range rows {
		for n, p := range r.parents {
			switch from, ok := at[p]; {
			case !ok || from >= i:
			case n == 0:
				parent[i] = from
			default:
				end[from] = max(end[from], i-1)
			}
		}
	}
	begin := func(i int) int {
		if parent[i] < 0 {
			return i
		}
		return parent[i] + 1
	}
	taken := map[int][]int{}
	free := func(i, lane int) bool {
		return !slices.ContainsFunc(taken[lane], func(k int) bool {
			a, b := min(i, k), max(i, k)
			// Two lines may only begin together, at the row both come from.
			return begin(b) <= a || end[a] >= b || end[a] >= begin(b) && parent[b] != a
		})
	}
	lanes, placed := make([]int, len(rows)), make([]bool, len(rows))
	put := func(i, lane int) {
		lanes[i], placed[i] = lane, true
		taken[lane] = append(taken[lane], i)
	}
	keep := func(i int) {
		if lane, ok := was[rows[i].key]; ok && free(i, lane) {
			put(i, lane)
		}
	}
	place := func(i int) {
		if from := parent[i]; from >= 0 && placed[from] && free(i, lanes[from]) {
			put(i, lanes[from])
			return
		}
		lane := 0
		for !free(i, lane) {
			lane++
		}
		put(i, lane)
	}
	// The way to the current version comes first, so that it is straight.
	order := make([]int, 0, 2*len(rows))
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].dot == gitDotCurrent {
			for ; i >= 0; i = parent[i] {
				order = append(order, i)
			}
			slices.Reverse(order)
			break
		}
	}
	for i := range rows {
		order = append(order, i)
	}
	for _, put := range []func(int){keep, place} {
		for _, i := range order {
			if !placed[i] && !rows[i].kind.quiet() {
				put(i)
			}
		}
	}
	return lanes
}

// gitLine is the way of a line as points close enough to look round, each
// with the length up to it.
type gitLine struct {
	pts []ui.Point
	at  []float32
}

func (g *gitLine) add(x, y float32) {
	at := float32(0)
	if n := len(g.pts); n > 0 {
		at = g.at[n-1] + float32(math.Hypot(float64(x-g.pts[n-1].X), float64(y-g.pts[n-1].Y)))
	}
	g.pts, g.at = append(g.pts, ui.Point{X: x, Y: y}), append(g.at, at)
}

// bend goes from x1 to x2 within h.
func (g *gitLine) bend(x1, x2, y, h float32) {
	const n = 16
	for i := 1; i <= n; i++ {
		t := float32(i) / n
		u := 1 - t
		g.add(u*u*u*x1+3*u*u*t*x1+3*u*t*t*x2+t*t*t*x2,
			u*u*u*y+3*u*u*t*(y+.56*h)+3*u*t*t*(y+.44*h)+t*t*t*(y+h))
	}
}

// gitWay is the line between two dots: a branch bends where it leaves, a
// merge where it arrives.
func gitWay(x1, y1, x2, y2 float32, merge bool, turn float32) gitLine {
	var g gitLine
	y1 += 5
	y2 = max(y1, y2-5)
	g.add(x1, y1)
	switch {
	case x1 == x2:
	case merge:
		h := min(18, (y2-y1)*.7)
		g.add(x1, y2-5-h)
		g.bend(x1, x2, y2-5-h, h)
	default:
		g.bend(x1, x2, y1, min(turn, y2-y1))
	}
	g.add(x2, y2)
	return g
}

func (g gitLine) length() float32 { return g.at[len(g.at)-1] }

func (g gitLine) point(d float32) ui.Point {
	for i := 1; i < len(g.pts); i++ {
		if d <= g.at[i] {
			t := (d - g.at[i-1]) / max(g.at[i]-g.at[i-1], 1e-4)
			return ui.Point{X: lerp(g.pts[i-1].X, g.pts[i].X, t), Y: lerp(g.pts[i-1].Y, g.pts[i].Y, t)}
		}
	}
	return g.pts[len(g.pts)-1]
}

// part returns the path from one length to another.
func (g gitLine) part(from, to float32) *ui.Path {
	path := &ui.Path{}
	p := g.point(from)
	path.MoveTo(p.X, p.Y)
	for i, d := range g.at {
		if d > from && d < to {
			path.LineTo(g.pts[i].X, g.pts[i].Y)
		}
	}
	p = g.point(to)
	path.LineTo(p.X, p.Y)
	return path.Cap(ui.ButtCap)
}

func (g gitLine) straight() bool { return len(g.pts) == 2 }

func (g gitLine) stroke(p *ui.Painter, from, to, width float32, c s.Color) {
	if to-from < .1 {
		return
	}
	if g.straight() {
		p.Fill(ui.Rect{X: g.pts[0].X - width/2, Y: g.pts[0].Y + from, W: width, H: to - from}, c, 0)
		return
	}
	p.StrokePath(g.part(from, to), width, c)
}

// glow draws the piece of a comet: it fades in from its tail and glows.
func (g gitLine) glow(p *ui.Painter, from, to float32, c s.Color, opacity float32) {
	if to-from < .1 {
		return
	}
	path := g.part(from, to)
	for _, w := range []struct{ width, alpha float32 }{{7, .1}, {4.5, .18}, {2, 1}} {
		p.StrokePathGradient(path, w.width, ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
			{Color: c.Alpha(0)}, {Color: c.Alpha(w.alpha * opacity), At: .8}, {Color: c.Alpha(w.alpha * opacity), At: 1},
		}})
	}
}

// paint draws the lines and the dots of n lanes over the rows.
func (l *gitList) paint(p *ui.Painter, r ui.Rect, fx *gitFX, pal gitPalette, n int) {
	now := p.Now()
	if now.Before(fx.end) {
		p.AnimationFrame()
	}
	origin := l.column.LayoutBounds()
	half := float32(17.5)
	if l.events {
		half = 18
	}
	at := map[string]ui.Point{}
	for _, k := range l.shown {
		if b := l.at[k].LayoutBounds(); b.W > 0 {
			at[k] = ui.Point{X: r.X + l.laneX(l.rows[k].lane, n), Y: r.Y + b.Y - origin.Y + half}
		}
	}
	width, turn := float32(2), float32(22)
	if l.events {
		width, turn = 1.5, 20
	}
	still := p.ReduceMotion()
	color := func(off, warn bool) s.Color {
		switch {
		case warn:
			return pal.warnDot
		case off:
			return pal.left
		}
		return pal.rail
	}
	// What was left behind lies under the way to the current version.
	for _, off := range []bool{true, false} {
		for _, e := range l.edges {
			a, okA := at[e.from]
			b, okB := at[e.to]
			if e.off != off || !okA || !okB {
				continue
			}
			g := gitWay(a.X, a.Y, b.X, b.Y, e.merge, turn)
			c := color(e.off, e.warn)
			if !e.looked.IsZero() && !still {
				c = color(e.wasOff, e.wasWarn).Mix(c, sideEase(gitPart(now, e.looked, 0, 120)))
			}
			if !e.gone.IsZero() {
				c = c.Alpha(1 - gitPart(now, e.gone, 0, 90))
			}
			n := g.length()
			if e.warn {
				if !e.trace.IsZero() && !still {
					c = c.Alpha(sideEase(gitPart(now, e.trace, e.delay, e.time)))
				}
				p.StrokePath(g.part(0, n).Dash(0, 3, 4), width, c)
				continue
			}
			if e.trace.IsZero() || still {
				g.stroke(p, 0, n, width, c)
				continue
			}
			t := gitPart(now, e.trace, e.delay, e.time)
			ease := e.ease
			if e.comet {
				ease = gitCometEase
			}
			g.stroke(p, 0, n*ease(t), width, c)
			if t = 2 * gitPart(now, e.trace, e.delay, 2*e.time); e.comet && t > 0 && t < 2 {
				head := min(1, t)
				tail := float32(0)
				if t >= 1 {
					tail = 1 - .5*float32(math.Exp(float64((1-t)*1.9)))
				} else if t > .4 {
					tail = .5 * float32(math.Pow(float64((t-.4)/.6), 1.4))
				}
				g.glow(p, n*tail, n*head, pal.current, min(1, 2-t))
			}
		}
	}
	for _, k := range l.shown {
		if c, ok := at[k]; ok && !l.rows[k].kind.quiet() {
			l.paintDot(p, c, l.rows[k], pal, now, still)
		}
	}
}

// gitCometEase is how the pale line runs ahead of a comet.
var gitCometEase = ui.CubicBezier(.15, .3, .6, .85)

type gitDotShape struct {
	size       float32
	fill, ring s.Color
}

func (l *gitList) dotShape(d gitDot, pal gitPalette) gitDotShape {
	small := gitDotShape{.65, pal.rail, pal.rail.Alpha(0)}
	switch d {
	case gitDotCurrent:
		small = gitDotShape{.9, pal.current, pal.current.Alpha(0)}
	case gitDotOff:
		small = gitDotShape{1, pal.card, pal.left}
	case gitDotWarn:
		small = gitDotShape{1, pal.card, pal.warnDot}
	case gitDotFailed:
		small.fill, small.ring = pal.failed, pal.failed.Alpha(0)
	}
	if l.events {
		small.size = .62
	}
	return small
}

func (l *gitList) paintDot(p *ui.Painter, at ui.Point, r *gitRow, pal gitPalette, now time.Time, still bool) {
	m := &r.m
	shape := l.dotShape(r.dot, pal)
	opacity := float32(1)
	if !still {
		if q := sideEase(gitPart(now, m.looked, 0, 140)); q < 1 && !m.looked.IsZero() {
			was := l.dotShape(m.was, pal)
			shape = gitDotShape{lerp(was.size, shape.size, q), was.fill.Mix(shape.fill, q), was.ring.Mix(shape.ring, q)}
		}
		if q := sideEase(gitPart(now, m.dotAt, m.dotDelay, m.dotTime)); q < 1 && !m.dotAt.IsZero() {
			shape.size, opacity = lerp(m.dotFrom, shape.size, q), q
		}
		if !m.gone.IsZero() {
			opacity *= max(0, 1-gitPart(now, m.gone, 0, gitLeave*.7))
		}
	}
	if opacity == 0 {
		return
	}
	circle := func(radius float32) ui.Rect {
		return ui.Rect{X: at.X - radius, Y: at.Y - radius, W: 2 * radius, H: 2 * radius}
	}
	if l.working(r, now) {
		grow, alpha := float32(1.7), float32(.24)
		if !still {
			p.AnimationFrame()
			t := float32(now.UnixMilli()%1400) / 1400
			wave := (1 - float32(math.Cos(2*math.Pi*float64(t)))) / 2
			grow, alpha = lerp(1.7, 3.5, wave), lerp(.24, .14, wave)
		}
		p.Fill(circle(5+grow), pal.current.Alpha(alpha*opacity), 5+grow)
		p.Fill(circle(5), pal.card, 5)
	}
	radius := 5 * shape.size
	p.Fill(circle(radius), shape.fill.Alpha(opacity), radius)
	if shape.ring.A > 0 {
		p.Border(circle(radius), shape.ring.Alpha(opacity), 2*shape.size, radius)
	}
	if q := gitPart(now, m.sheen, 0, 310); !still && !m.sheen.IsZero() && q > 0 && q < 1 {
		var path ui.Path
		path.Circle(at.X, at.Y, radius)
		c := lerp(-.7, 1.7, q)
		stops := []ui.GradientStop{}
		for _, x := range []float32{0, c - .55, c, c + .55, 1} {
			x = min(1, max(0, x))
			stops = append(stops, ui.GradientStop{Color: white.Alpha(.5 * max(0, 1-float32(math.Abs(float64(x-c)))/.55)), At: x})
		}
		slices.SortStableFunc(stops, func(a, b ui.GradientStop) int { return int((a.At - b.At) * 1000) })
		p.FillPathGradient(&path, ui.LinearGradient{Angle: 108, Stops: stops})
	}
}

func (l *gitList) working(r *gitRow, now time.Time) bool {
	return r.work || !r.m.settled.IsZero() && now.Before(r.m.settled) && !now.Before(r.m.born)
}
