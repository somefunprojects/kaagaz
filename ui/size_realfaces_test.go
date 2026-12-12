//go:build darwin || cgo

package ui

import (
	"testing"
)

// R77's sentences in two panes of a 320 px window, in the real faces: what
// the fake shaper's cases stand for (rev12b ChangedSinceLoadedStays,
// R77FailuresHoldInThePane).
func TestR77SentencesHoldInTwoPanesAt320(t *testing.T) {
	for _, kind := range []string{"changed since", "not reloaded", "both"} {
		t.Run(kind, func(t *testing.T) {
			r := rev12bOpen(t, rev12bFiles, nil)
			w := r.w
			r.change(1)
			w.setFocus(r.s.h, paneRight)
			r.s.settle()
			var want []string
			if kind != "changed since" {
				w.rv.err = "the disk is gone"
				want = append(want, "not reloaded")
			}
			if kind != "not reloaded" {
				w.rv.moved = "changed"
				want = append(want, "changed since")
			}
			k, frame := rev12dWindow(t, w, 320)
			frame()
			if !visible(w.fileRect()) || !visible(w.reviewRect()) {
				t.Fatal("premise: two panes at 14 in 320 px")
			}
			for _, s := range want {
				if !k.says(s) {
					t.Errorf("the window does not say %q: %q", s, k.shown)
				}
			}
		})
	}
}
