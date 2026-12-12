package main

import (
	"bytes"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// An answer dropped for another request's feed prints its own reason, not
// the footer's "the worktree changed", and has nothing for --show.
func TestR75DtPrintsTheMovedFeed(t *testing.T) {
	const why = "the unsaved text fed to gopls changed while it answered: ask again"
	v := wire.LookupResult{Changed: true, Fallback: why, Notes: []string{why},
		Groups: []wire.HitGroup{{Group: "code"}, {Group: "tests"}, {Group: "strings and comments"}}}
	var b bytes.Buffer
	printLookup(&b, v)
	refs, said := wire.HitRefs(v)
	if b.String() != why+"\n" || len(refs)+len(said) != 0 {
		t.Fatalf("%q, refs %v, said %v", b.String(), refs, said)
	}
}
