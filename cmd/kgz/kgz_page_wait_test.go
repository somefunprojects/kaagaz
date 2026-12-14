package main

import (
	"testing"
	"time"
	_ "unsafe" // go:linkname: read ui's unexported one-shot limit, as embed/zz_rev_stage0_test.go reads reviewdoc's hook
)

//go:linkname uiOneshotLimit github.com/somefunprojects/kaagaz/ui.reviewTextOnceLimit
var uiOneshotLimit time.Duration

// The client's wait for a page of kgz review text outlives the editor's
// one-shot limit, with room for cutting the text into pages and the wire, so
// a load that used the whole limit reaches the agent as its NOT CHECKED
// answer, not "page 1 ... was not answered". Equal values fail, as either
// side moving past the other does. kgz review places keeps its 60 s.
func TestKgzPageWaitOutlivesOneshotLimit(t *testing.T) {
	const room = 10 * time.Second
	if uiOneshotLimit != 60*time.Second {
		t.Fatalf("ui's one-shot limit read as %v, want its production 60s (is the linkname right?)", uiOneshotLimit)
	}
	if reviewTextPageWait < uiOneshotLimit+room {
		t.Fatalf("kgz review text waits %v for a page; the editor's one-shot may take %v: want at least %v", reviewTextPageWait, uiOneshotLimit, uiOneshotLimit+room)
	}
	if reviewPlacesPageWait != 60*time.Second {
		t.Fatalf("kgz review places waits %v for a page, want its own 60s, unchanged", reviewPlacesPageWait)
	}
}
