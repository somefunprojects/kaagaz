package remote_test

// Reviewer tests (feed review 1): with lookups off nothing reads the editor's
// unsaved buffers (lookup/serve.feed: "lookups off: no buffer is read,
// nothing goes anywhere"). The branch gates the client on the mode the
// client itself set (SetLookupMode); the mode can also be off on the server
// alone: the host starts it so (server.Options.LookupMode), or an earlier
// editor turned it off and this one never set a mode.

import (
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/wire"
)

// TestZZServerOffClientReadsNoUnsaved: the server's lookups are off from the
// start and the editor never sets a mode. Every lookup answers "lookups off",
// yet each one first reads every unsaved buffer and sends its text over the
// link, where the server drops it.
func TestZZServerOffClientReadsNoUnsaved(t *testing.T) {
	root := driftRepo(t, map[string]string{"a.go": "package a\n\nfunc OffNeedle() {}\n"})
	ctx, _, client := driftRemote(t, root, front.ModeOff)
	var reads atomic.Int64
	clear := client.SetUnsaved(func() []remote.DirtyOverlay {
		reads.Add(1)
		return []remote.DirtyOverlay{{Path: "a.go", Rev: 2, Text: "package a\n\n// unsaved\nfunc OffNeedle() {}\n"}}
	})
	defer clear()

	res, err := client.Search(ctx, wire.SearchRequest{Pattern: "OffNeedle"})
	if err != nil || res.Fallback != lookup.NoteLookupsOff {
		t.Fatalf("the reference does not hold: search with the server's lookups off answered %+v, %v; want Fallback %q", res, err, lookup.NoteLookupsOff)
	}
	_, _ = client.Refs(ctx, wire.SymbolRequest{Name: "OffNeedle"})
	_, _ = client.Def(ctx, wire.SymbolRequest{Name: "OffNeedle"})
	_, _ = client.At(ctx, remote.LookupKindDef, "a.go", 3, 6, "OffNeedle")
	_, _ = client.Rename(ctx, "a.go", 3, 6, "Other")
	if n := reads.Load(); n != 0 {
		t.Errorf("lookups off on the server: search, refs, def, at and rename read the editor's unsaved buffers %d times and sent them; want none (nothing would use them)", n)
	}
}
