package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
)

// TestZZXfamR2RenameOmittedReasonAndRefusedClose: when a rename request omits
// unsaved files for frame budget (Omitted > 0), updateWith emits both
// noteUnsavedUnknown and NoteUnfed (plus any refused-close warning).
// handleLookupRename ignores noteUnsavedUnknown and matches NoteUnfed first:
//   - With no large file at all, it falsely tells the user "an unsaved file is
//     too large to feed to gopls" instead of "the editor's unsaved edits are
//     not known".
//   - When gopls also refused to close a previously fed buffer, the refused
//     close is hidden behind the false "too large" error.
func TestZZXfamR2RenameOmittedReasonAndRefusedClose(t *testing.T) {
	zzNoGopls(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	t.Run("omitted_says_unsaved_unknown_not_too_large", func(t *testing.T) {
		repo := zzFeedRepo(t, []string{"fa"})
		s := zzFeedServer(t, repo, &zzFeedOpener{})

		_, err := zzCall(ctx, s, remote.OpLookupRename, remote.LookupRenameReq{
			Path:        "fa.go",
			Line:        3,
			Col:         6,
			NewName:     "Bar",
			HasOverlays: true,
			Omitted:     2,
		})
		if err == nil {
			t.Fatal("Rename with Omitted=2 unexpectedly succeeded")
		}
		msg := err.Error()
		if strings.Contains(msg, "too large") || !strings.Contains(msg, noteUnsavedUnknown) {
			t.Errorf("Rename with Omitted=2 (no large file) err = %q; want %q, not \"too large\"", msg, noteUnsavedUnknown)
		}
	})

	t.Run("omitted_refused_close_is_said", func(t *testing.T) {
		repo := zzFeedRepo(t, []string{"fa"})
		s := zzFeedServer(t, repo, &zzFeedOpener{})
		o := &zzRefuseCloseOpener{}
		s.lkMu.Lock()
		s.lkFeed.ov = o
		s.lkMu.Unlock()

		// Feed fa.go so gopls holds it; next Omitted=1 request tries to close
		// it and gopls refuses.
		zzSearchRaw(t, ctx, s, "Foofa", zzOverlay("fa", 3, "package zzfeed\n\n// unsaved\nfunc Foofa() {}\n"), true, 0)

		_, err := zzCall(ctx, s, remote.OpLookupRename, remote.LookupRenameReq{
			Path:        "fa.go",
			Line:        3,
			Col:         6,
			NewName:     "Bar",
			HasOverlays: true,
			Omitted:     1,
		})
		if err == nil {
			t.Fatal("Rename with Omitted=1 and refused close unexpectedly succeeded")
		}
		msg := err.Error()
		if !strings.Contains(msg, "could not be cleared from gopls") && !strings.Contains(msg, "still open in gopls") {
			t.Errorf("Rename with Omitted=1 and refused close err = %q; refused close was hidden", msg)
		}
	})
}
