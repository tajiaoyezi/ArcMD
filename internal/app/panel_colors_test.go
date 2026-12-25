package app

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The panels beside a document, what changed in it and its conflicts look in a
// window whose desktop turns dark as they do in one that opens in the dark.
func TestPanelsTakeNewColors(t *testing.T) {
	same := func(name string, shown image.Rectangle, make func(t *testing.T) *gitDemo, do func(d *gitDemo)) {
		t.Run(name, func(t *testing.T) {
			picture := func(dark bool) image.Image {
				d := make(t)
				d.tt.Resize(1360, 820)
				d.tt.SetDark(dark)
				settleMerge(d.tt)
				if do != nil {
					do(d)
				}
				d.tt.MoveTo(ui.Point{X: -9, Y: -9}) // for no tooltip
				d.tt.SetFocused(false)              // nor a caret, which blinks
				settleMerge(d.tt)
				if !dark {
					d.tt.SetDark(true)
				}
				settleMerge(d.tt)
				return d.tt.Image().SubImage(shown)
			}
			samePicture(t, "dark", picture(false), picture(true))
		})
	}
	window := image.Rect(0, 0, 1360, 820)
	for _, shot := range gitShots {
		switch shot.name {
		case "conf", "confact", "empty", "open", "side", "newbranch", "askdrop", "manyall", "failed":
			same("git "+shot.name, window, shot.make, shot.do)
		}
	}
	for _, shot := range cloudShots {
		switch shot.name {
		case "conf", "review", "never", "failed":
			var cloud *cloudDemo
			same("cloud "+shot.name, window, func(t *testing.T) *gitDemo {
				cloud = shot.make(t)
				return cloud.gitDemo
			}, func(*gitDemo) { shot.do(cloud) })
		}
	}
	for _, shot := range docShots {
		switch shot.name {
		case "kinds", "kinds2", "table", "file":
			// The panel lists the files in the order they happened to be written.
			same("changes "+shot.name, image.Rect(0, 0, 930, 820), newDocDemo, shot.do)
		}
	}
	for _, shot := range mergeShots {
		switch shot.name {
		case "conf", "edit", "undone", "image", "disk-taken", "copy":
			same("merge "+shot.name, window, shot.open, shot.do)
		}
	}
}
