package app

import (
	"hash/fnv"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// gitFX is the clock of what moves in the side panel. Every motion is a
// function of the time since it began, so a frame at one time always looks
// the same, and with less motion everything is where it ends at once.
type gitFX struct {
	a    *App
	c    *ui.Context
	tick *ui.Signal[int64]
	end  time.Time
	loop *ui.FrameLoop
}

// newGitFX makes the clock for the view being made. step runs before every
// frame while something moves.
func newGitFX(a *App, step func(now time.Time)) *gitFX {
	fx := &gitFX{a: a, c: ui.Current(), tick: ui.NewSignal(int64(0))}
	fx.loop = ui.OnFrame(func(f ui.Frame) bool {
		step(f.Now)
		fx.tick.Set(f.Now.UnixNano())
		return f.Now.Before(fx.end)
	})
	return fx
}

func (fx *gitFX) still() bool { return fx == nil || fx.a.reduceMotion }

func (fx *gitFX) now() time.Time { return fx.c.Now() }

func millis(ms float32) time.Duration { return time.Duration(ms * float32(time.Millisecond)) }

// until keeps the clock running ms after start.
func (fx *gitFX) until(start time.Time, ms float32) {
	if fx == nil {
		return
	}
	if end := start.Add(millis(ms)); end.After(fx.end) {
		fx.end = end
	}
	fx.loop.Start()
}

// part is how much of a motion is done, from 0 to 1: it takes ms and begins
// delay after start. Without a start it was done long ago. A binding calling
// it runs again in every frame until then.
func (fx *gitFX) part(start time.Time, delay, ms float32) float32 {
	if fx.still() || start.IsZero() {
		return 1
	}
	q := gitPart(fx.now(), start, delay, ms)
	if q < 1 {
		fx.tick.Get()
	}
	return q
}

func gitPart(now, start time.Time, delay, ms float32) float32 {
	return min(1, max(0, (float32(now.Sub(start).Microseconds())/1000-delay)/ms))
}

// gitRise is how something comes in: from y below, out of focus by blur.
type gitRise struct {
	start     time.Time
	delay, ms float32
	y, blur   float32
}

// rises has an element come in as rise says.
func (fx *gitFX) rises(rise func() gitRise) s.Attr {
	at := func() float32 {
		r := rise()
		return sideEase(fx.part(r.start, r.delay, r.ms))
	}
	return s.Of(
		ui.LiveOpacity(at),
		ui.LivePose(func() s.Transform { return s.Transform{Y: rise().y * (1 - at())} }),
		s.Blur(func() float32 { return rise().blur * (1 - at()) }),
	)
}

// comes has an element made now come in after delay.
func (fx *gitFX) comes(delay, ms, y, blur float32) s.Attr {
	if fx.still() {
		return s.Attr{}
	}
	r := gitRise{fx.now(), delay, ms, y, blur}
	fx.until(r.start, delay+ms)
	return fx.rises(func() gitRise { return r })
}

// gitBand is a mask that lets low through at the middle, a fraction of the
// width, and everything half away from it.
func gitBand(at, half, low float32) ui.Mask {
	black := s.RGB(0, 0, 0)
	stops := []ui.GradientStop{}
	add := func(x float32) {
		d := min(1, float32(math.Abs(float64(x-at)))/half)
		stops = append(stops, ui.GradientStop{Color: black.Alpha(low + (1-low)*d), At: x})
	}
	add(0)
	for _, x := range []float32{at - half, at, at + half} {
		if x > 0 && x < 1 {
			add(x)
		}
	}
	add(1)
	return ui.Mask{Image: ui.LinearGradient{Angle: 90, Stops: stops}}
}

// sweeps has a band of lower opacity cross el from its left to its right. It
// begins at start and is about four letters wide at one speed for a name; a
// whole row takes a wider one, as faint as row says at its middle, in the same
// time whatever its width.
func (fx *gitFX) sweeps(el ui.Element, start func() time.Time, delay, row float32) {
	on := false
	ui.Effect(func() {
		at := start()
		if fx.still() || at.IsZero() {
			if on {
				on = false
				el.Mask()
			}
			return
		}
		w := el.LayoutBounds().W
		ms, half, low := w*4.8, 16.8/max(w, 1), float32(.36)
		from, to := float32(-.1), float32(1.1)
		if row > 0 {
			ms, half, low, from, to = 355, .165, row, -.14, 1.14
		}
		if w == 0 { // not laid out yet
			fx.tick.Get()
			return
		}
		q := fx.part(at, delay, ms)
		if q < 1 {
			fx.until(at, delay+ms) // a long name takes longer than its row
		}
		if q <= 0 || q >= 1 {
			if on {
				on = false
				el.Mask()
			}
			return
		}
		on = true
		el.Mask(gitBand(lerp(from, to, q), half, low))
	})
}

// shimmers has bands cross el one after another for as long as it is there.
func (fx *gitFX) shimmers(el ui.Element) {
	ui.OnFrame(func(f ui.Frame) bool {
		if fx.still() {
			el.Mask()
			return false
		}
		q := float32(f.Now.UnixMilli()%950) / 950
		el.Mask(gitBand(lerp(-.18, 1.18, q), .18, .42))
		return true
	})
}

// gitMarks are the marks of people: which of three times three squares show.
var gitMarks = [...]string{
	"101111010", "010111101", "101010101", "111101010", "010101111", "110011110",
	"011110011", "101111101", "111010111", "010111010", "110111011", "101101111",
}

// gitMark returns the mark and the color of a person, always the same ones for
// a name.
func gitMark(author string, pal gitPalette) (string, s.Color) {
	h := fnv.New32a()
	h.Write([]byte(author))
	n := h.Sum32()
	return gitMarks[n%uint32(len(gitMarks))], pal.people[(n/16)%uint32(len(pal.people))]
}

// gitAvatar is a person's mark. While work is under way its squares take
// turns fading.
func (a *App) gitAvatar(author string, pal gitPalette, work func() bool) ui.Element {
	const size, gap = float32(3), float32(1.6)
	mark, color := gitMark(author, pal)
	side := 3*size + 2*gap
	box := ui.Box().Style(s.Width(side), s.Height(side), s.NoShrink(true)).PassThrough(true)
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		busy := work != nil && ui.Untrack(work) && !p.ReduceMotion()
		if busy {
			p.AnimationFrame()
		}
		for i := range 9 {
			if mark[i] != '1' {
				continue
			}
			x, y, c := i%3, i/3, color
			if busy {
				t := float32((p.Now().UnixMilli()+800-int64(x+y)*85)%800) / 800
				c = c.Alpha(lerp(1, .18, max(0, 1-float32(math.Abs(float64(t-.28)))/.275)))
			}
			p.Fill(ui.Rect{X: r.X + float32(x)*(size+gap), Y: r.Y + float32(y)*(size+gap), W: size, H: size}, c, .5)
		}
	})
	if work != nil {
		ui.Watch(work, func(bool, bool) { box.Repaint() })
	}
	return box
}
