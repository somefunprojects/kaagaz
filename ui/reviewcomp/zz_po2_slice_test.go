package reviewcomp

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZPO2CopyBadgeWorkIsInTheSlice: copyBadge runs for every unpainted
// past-cap file head on every build, on the UI goroutine, and its bytes are
// no build ticks. 8dd26522a made it diff mixed-ending files (eolKind 3 on
// both sides: before, both "contain CR-LF" and it returned at once) and
// diff CR-LF flips with edits past tintSyncMax (before, skipped). So one
// frame's slice (codeStep ticks) of past-cap mixed-ending files does
// O(bytes) work per file head: ~4 ms per MiB, ~70 ms per 20 MiB file.
// R102: a frame's work is bounded by ticks, not by the files' sizes.
//
// Promise: the longest build slice over N past-cap 1 MiB mixed-ending files
// costs about what it costs over the same files with LF endings.
func TestZZPO2CopyBadgeWorkIsInTheSlice(t *testing.T) {
	const files, size = 24, 1 << 20
	capOld := "package cap\n\nfunc Cap() int { return 1 }\n"
	capNew := "package cap\n\nfunc Cap() int { return 2 } //nolint\n"
	slice := func(mixed bool) time.Duration {
		oldF := map[string]string{"a_cap.go": capOld}
		newF := map[string]string{"a_cap.go": capNew}
		for f := range files {
			var o, n strings.Builder
			for i := 0; o.Len() < size; i++ {
				eol := "\n"
				if mixed && i%2 == 0 {
					eol = "\r\n"
				}
				fmt.Fprintf(&o, "line %07d padding padding padding%s", i, eol)
				if i == 100 {
					fmt.Fprintf(&n, "EDIT %07d padding padding padding%s", i, eol)
				} else {
					fmt.Fprintf(&n, "line %07d padding padding padding%s", i, eol)
				}
			}
			name := fmt.Sprintf("z_%02d.txt", f)
			oldF[name], newF[name] = o.String(), n.String()
		}
		doc := buildReviewDocWithDeletes(t, oldF, newF)
		dCap := view.NewDocument(capNew, buffer.Options{})
		defer dCap.Close()
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
		defer src.Close()
		opts := tintOpts(tintTheme())
		opts.MaxFiles = 1
		src.Begin(doc, opts)
		var longest time.Duration
		for done := false; !done; {
			st := time.Now()
			done = src.Step(512*64, 0) // ui.codeStep
			longest = max(longest, time.Since(st))
		}
		if got := ownedCopyCount(src); got != 0 {
			t.Fatalf("premise: build made %d copies", got)
		}
		return longest
	}
	lf := min(slice(false), slice(false))
	mixed := min(slice(true), slice(true))
	if mixed > 2*lf+20*time.Millisecond {
		t.Fatalf("longest build slice over %d past-cap 1 MiB mixed-ending files: %v, with LF endings: %v (copyBadge diffs every head's bytes in the slice, unticked)", files, mixed, lf)
	}
}
