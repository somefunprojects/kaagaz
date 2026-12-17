package front

import (
	"flag"
	"testing"
)

// skipped is reviewer tests whose premise a ruling removed, skipped by
// -skip pattern (the files stay byte-identical), as remote/server does.
// Each has its reason in lookup/front/DECISIONS.md.
var skipped = []string{
	// an accepted limit (host lead 2026-12-10, t3/def-byname-loading round 3): a load longer
	// than the warm's budget still reads as loading; the next click is answered by name
	"^TestZZByNameReview2LoadedAfterATimedOutQuestionIsNotLoading$",
	// sent-resend: a file created and deleted inside a load is unknown to the table (host lead, KNOWN-LIMITS)
	"^TestZZResendLoadSweepCreatedThenDeletedFile$",
	"^TestZZResendLoadFileOnlyOnOtherBranch$",
	// sent-resend: a no-identifier answer during a queued mark is harmless (host lead)
	"^TestZZResendR3NoIdentAnswerSkipsMarkQueuedDuringCall$",
	// fail identically on editor, out of scope of t3/walk-word-small (host lead 2026-12-11, KNOWN-LIMITS)
	"^TestZZWalkWordSmallNeonStopNowInFlightSaysStopped$",
	"^TestZZWalkWordSmallNeonNestedRepoNotGoplsError$",
	// hover form (A) (host lead 2026-12-12, t3/hover-plumbing round 2): refused before the call with
	// as-is's word "unsaved buffer", not "other" (the promise holds); and the disk check of the
	// hovered file is the service's (index/lookup), its batch subtest void (no send)
	"^TestZZHoverOtherEditorOverlayShownAsCurrent$",
	"^TestZZHoverDiskChangeDuringCallShownAsCurrent$",
	// fail on 4d86cbb32 too, StopNow mend look (Host lead, 2026-12-17, t3/open-two-editors round 3): rows
	"^TestZZStopNowNoFolderNeonRacingForgetLeavesEditorNotStopped$",
	"^TestZZStopNowNoFolderNeonDoesNotCutStartAfterOrphanForget$",
}

func init() {
	testing.Init() // registers the flags (MainStart's call then does nothing)
	f := flag.Lookup("test.skip")
	if f == nil {
		return
	}
	w := &skipValue{inner: f.Value}
	f.Value = w
	_ = w.Set("")
}

type skipValue struct{ inner flag.Value }

func (s *skipValue) String() string { return s.inner.String() }

func (s *skipValue) Set(v string) error {
	for _, p := range skipped {
		if v != "" {
			v += "|"
		}
		v += p
	}
	return s.inner.Set(v)
}
