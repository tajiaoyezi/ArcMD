package app

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// docShot is a picture of a page that shows changes.
type docShot struct {
	name string
	do   func(d *gitDemo)
}

var docShots = []docShot{
	{"diff", func(d *gitDemo) { d.a.gitReview(gitDemoMinutes, "") }},
	{"new", func(d *gitDemo) { d.a.gitReview(gitDemoCheck, "") }},
	{"del", func(d *gitDemo) { d.a.gitReview(gitDemoOld, "") }},
	{"old", func(d *gitDemo) {
		// A later commit, so that there is a version to go back to.
		hash := d.at("放大灰度范围")
		d.commit("补充想法", "", "林夏", d.a.gitNow().Add(-time.Hour))
		d.a.refreshGitPanel()
		d.settle()
		d.a.gitReview(gitDemoRoadmap, hash)
	}},
	{"kinds", func(d *gitDemo) { d.a.gitReview(docDemoKinds, "") }},
	{"kinds2", func(d *gitDemo) {
		d.a.gitReview(docDemoKinds, "")
		d.settle()
		d.a.doc.review.ed.SetScrollYImmediate(560)
	}},
	{"kinds3", func(d *gitDemo) {
		d.a.gitReview(docDemoKinds, "")
		d.settle()
		d.a.doc.review.ed.SetScrollYImmediate(1120)
	}},
	{"table", func(d *gitDemo) { d.a.gitReview(docDemoTasks, "") }},
	{"file", func(d *gitDemo) { d.a.gitReview(gitDemoPicture, "") }},
	{"narrow", func(d *gitDemo) {
		d.tt.Resize(860, 820)
		d.settle()
		d.a.gitReview(gitDemoMinutes, "")
	}},
	{"split", func(d *gitDemo) {
		d.a.openSplit(d.a.state.ActiveSpace(), gitDemoRoadmap, false, false)
		d.settle()
		d.a.gitReview(gitDemoMinutes, "")
	}},
	{"focus", func(d *gitDemo) {
		d.a.gitReview(gitDemoMinutes, "")
		d.settle()
		d.a.toggleFocus()
	}},
}

func eachDocShot(fn func(name string, dark bool, shot docShot)) {
	for _, dark := range []bool{false, true} {
		for _, shot := range docShots {
			fn("doc-"+shot.name+"-"+map[bool]string{false: "light", true: "dark"}[dark], dark, shot)
		}
	}
}

func TestDocChangesSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render the pages that show changes")
	eachDocShot(func(name string, dark bool, shot docShot) {
		t.Run(name, func(t *testing.T) {
			d := newDocDemo(t)
			d.tt.Resize(1360, 820)
			d.tt.SetScale(2)
			d.tt.SetDark(dark)
			d.settle()
			shot.do(d)
			d.settle()
			savePNG(t, filepath.Join(dir, name+".png"), d.tt)
		})
	})
}

func TestDocShotNames(t *testing.T) {
	eachDocShot(func(name string, _ bool, _ docShot) { fmt.Println(name) })
}
