package ui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

// SMALL: ui/reviewtext.go:206 sets in.headed = true when an UNSAVED head is
// inserted, reusing the flag whose refusal at ui/reviewtext.go:272-274 says
// "the review changed or could not be checked since it was loaded (page 1
// says which): ask again from page 1, or ask page %d with page 1's version".
// Added by 5e06f0682 (before it, in.headed was only set for WITHDRAWN or NOT
// CHECKED, so the refusal reason was always true).
// What a person or agent sees: on a multi-page one-shot review whose working
// tree did not change and whose look succeeded, asking for page 2 without a
// version (e.g. `kgz review text --page 2`) while an open tab has unsaved
// edits fails with a false diagnosis claiming the review changed or could not
// be checked since it was loaded, and pointing to page 1 which says neither
// (only UNSAVED).
func TestZZOth1UnsavedOnlyLaterPageNoVersionRefusalReason(t *testing.T) {
	r := threeItems(t, -1)
	w := r.w
	r.mark(0, 1, 2)
	tlEdit(t, r, "// Point is", "/*unsaved*/ ")

	files, _ := w.UnsavedNow()
	if len(files) != 1 {
		t.Fatalf("premise: unsaved files %q, want 1", files)
	}

	w.SetFrameLive(false)
	defer w.SetFrameLive(true)

	ctl := NewControl(w, wire.NewHub(nil))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	p1, err := ctl.Show(ctx, wire.ShowRequest{
		Kind: wire.ShowReview, AsText: true, FrameMax: 600, Page: 1,
	})
	if err != nil {
		t.Fatalf("premise: page 1 failed: %v", err)
	}
	if p1.Pages < 2 {
		t.Fatalf("premise: want >= 2 pages, got %d", p1.Pages)
	}
	first := oneshotFirst(p1.Text)
	if !strings.HasPrefix(first, "UNSAVED (edits in "+files[0]+" are not in this answer):") {
		t.Fatalf("premise: page 1 first line %q, want UNSAVED head", first)
	}
	if strings.Contains(p1.Text, "WITHDRAWN") || strings.Contains(p1.Text, "NOT CHECKED") {
		t.Fatalf("premise: tree did not change and look succeeded, got:\n%s", p1.Text)
	}

	// Asking page 2 without a version while UNSAVED is active should still be
	// refused (so page 1's UNSAVED warning is not bypassed), but must not
	// falsely claim the review changed or could not be checked since it was
	// loaded.
	_, err = ctl.Show(ctx, wire.ShowRequest{
		Kind: wire.ShowReview, AsText: true, FrameMax: 600, Page: 2,
	})
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != wire.CodeBadRequest {
		t.Fatalf("page 2 without version: err=%v, want CodeBadRequest", err)
	}
	if strings.Contains(we.Msg, "the review changed or could not be checked since it was loaded") {
		t.Errorf("page 2 without version with UNSAVED-only head gave false look-failure reason: %q", we.Msg)
	}
}
