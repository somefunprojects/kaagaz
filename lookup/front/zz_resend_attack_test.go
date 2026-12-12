package front

// Review (Opus 5.5, t3/sent-resend-review-opus) of recheck (query.go).
// The order is forced as recheck_test forces it: the disk is changed at
// the hand-off the test names, and gopls's read is taken to happen there.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

// A file only on the other branch. The walk lists the tree on branch A;
// the tree is switched to B (z.go added) while gopls loads, so gopls's own
// listing holds z.go; then back to A. z.go was never in the table, so the
// sweep (over the table) never names it and gopls is never told it is
// gone. Same on editor: a known limit of the table, not of this piece; the
// piece's notes say a branch switched during the load and back is sent
// again, which holds only for files both branches have.
func TestZZResendLoadFileOnlyOnOtherBranch(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	write(t, filepath.Join(root, "x.go"), srcW)
	z := filepath.Join(root, "z.go")
	h := newHooked(t, fk.options()).Handle(root, ModeGopls, nil)
	r := &sentRig{t: t, fk: fk, root: root, h: h, reqs: fk.watchRequests()}
	if err := r.held(context.Background(), r.snap(), func() {
		write(t, z, "package a\n\nfunc Z() {}\n") // branch B, while gopls loads
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(z); err != nil { // back to A
		t.Fatal(err)
	}
	snap := r.snap()
	if got := r.asIs(snap); got == "" {
		t.Errorf("answer-first trusts the table though gopls may hold z.go, gone from disk: no refusal")
	}
	r.def(snap)
	if got := r.lastBatch(); got != "z.go:3" {
		t.Errorf("walk-first after B's z.go came and went during the load: last batch %q, want z.go:3 (deleted)", got)
	}
}

// gopls answered the question after a batch with "no identifier found"
// (find references on a comment or a keyword; real gopls says so for
// References, TestRealGopls): it has read the batch, as for any answer. recheck counts it as not answered and sends the whole batch
// again, though the disk never moved. After a branch switch that is the
// whole tree again, and the next click waits for gopls to take it again.
func TestZZResendNoIdentAnswerSendsBatchAgain(t *testing.T) {
	r := newSentRig(t)
	write(t, r.x(), srcW)
	snap := r.snap()
	r.fk.set("refs.json", "ERR:no identifier found")
	_, err := r.h.References(context.Background(), atCall(r.root), snap)
	if !errors.Is(err, lookup.ErrNoIdent) {
		t.Fatalf("References on a non-identifier: %v, want ErrNoIdent", err)
	}
	r.fk.unset("refs.json")
	n := r.batches()
	if got := r.asIs(snap); got != "" {
		t.Errorf("answer-first after gopls's no-identifier answer, the disk unchanged: refusal %q, want none", got)
	}
	r.def(snap)
	if r.batches() != n {
		t.Errorf("a batch gopls answered after (no identifier) went again, the disk unchanged: %q", r.lastBatch())
	}
}
