package server

// Test-only adapter: the round-2 search p1 test (zz_searchp1r2_test.go)
// drives the feed as begin(overlays, has, omitted) then update(). Production
// has no shared slot any more (each request's overlays travel in its own
// feed, feedOf); this keeps that test's calls, one feed per begin, unedited.

import (
	"sync"

	"github.com/somefunprojects/kaagaz/remote"
)

type zzBegun struct {
	ovs     []remote.DirtyOverlay
	has     bool
	omitted int
}

var zzBegunFeeds sync.Map // *remoteFeed -> zzBegun

func (f *remoteFeed) begin(ovs []remote.DirtyOverlay, has bool, omitted int) func() {
	zzBegunFeeds.Store(f, zzBegun{ovs, has, omitted})
	return func() { zzBegunFeeds.Delete(f) }
}

func (f *remoteFeed) update() (map[string]int64, uint64, []string) {
	b, _ := zzBegunFeeds.Load(f)
	p, _ := b.(zzBegun)
	feed, _ := f.feedOf(p.ovs, p.has, p.omitted)
	return feed()
}
