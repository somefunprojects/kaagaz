package server

// Reviewer tests, round 2 of remote search p1: a request without overlays
// (kgz with the client out of reach) now skips the feed and answers with
// the last Dirty.

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/remote"
)

type refuseCloseOv struct{ opens, closes int }

func (c *refuseCloseOv) Open(string, int64, string) error { c.opens++; return nil }
func (c *refuseCloseOv) Close(string) error {
	c.closes++
	return errors.New("gopls refused the close")
}

// lookup/serve.feed tries a refused close again before every request and
// says so while it fails ("still open in gopls"); rename refuses on that
// note. Here the client said a.go is clean (saved or closed) and gopls
// refused the close. A later request with no overlays returns the last
// Dirty, where a.go is absent, with no note and no retry: gopls answers
// from a.go's old unsaved text and its hits read as disk (Fed 0).
func TestZZFeedNoOverlaysStillSaysUnclosed(t *testing.T) {
	ov := &refuseCloseOv{}
	f := &remoteFeed{ov: ov, root: t.TempDir()}
	run := func(ovs []remote.DirtyOverlay, has bool) (map[string]int64, []string) {
		end := f.begin(ovs, has, 0)
		defer end()
		dirty, _, notes := f.update()
		return dirty, notes
	}
	unclosed := func(notes []string) bool {
		return slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, "still open in gopls") })
	}
	run([]remote.DirtyOverlay{{Path: "a.go", Rev: 3, Text: "package a\n\n// unsaved\n"}}, true)
	if _, notes := run(nil, true); !unclosed(notes) {
		t.Fatalf("the reference does not hold: a refused close is not said: %q", notes)
	}
	before := ov.closes
	dirty, notes := run(nil, false)
	if !unclosed(notes) || ov.closes == before {
		t.Errorf("no overlays after a refused close: dirty %v, notes %q, close tried again %v; want the note and a retry, as local",
			dirty, notes, ov.closes > before)
	}
}
