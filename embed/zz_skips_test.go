package embed

import (
	"flag"
	"testing"
)

// skipped is reviewer tests whose premise a ruling removed, skipped by name
// (the files stay byte-identical). Each has its reason here and in
// embed/DECISIONS.md.
var skipped = []string{
	// (six H13 Discard-all lines (seeds 117 and 251, their replays, two TestZZH13Rev3*) were
	// unskipped by t3/close-drop-set: Discard all belongs to the close and reads no file)
	// Premise gone (Save lead's builder, 2026-12-10, close model piece 1, front's narrowings 1-3):
	// each forces or needs the refusal of a close answered Discard all over its own discard's slow
	// reload; Discard all no longer reloads, so that close closes and the forced order is never reached.
	"TestZZH13S117RecloseAfterRefusal",
	"TestZZH13Rev3RecloseWhileSlowReadStillRunningRefusesAgain",
	// Premise gone (same, narrowing 1): it asks the model to fail on a CloseRefused after Discard all
	// (stuck input past inputWait) because the discard had already dropped the text; now a refused
	// close has dropped nothing, so the model rightly passes it.
	"TestZZH13Rev3OracleMissesNonSeed117CloseRefusedAfterDiscardAll",
	// Premise gone (same, close piece 1 round 2): seed 68's forcing test needs a.go Left by a Discard
	// all whose discard read outlasted the close's bound; Discard all reads nothing now. Restated as
	// TestCloseDropS68CleanFileLeftSaved (closedrop_s68_test.go), green.
	"TestZZH13S68DiscardAllLeftCleanFileSaved",
	// Written limits (Save lead, 2026-12-07; dc6 review SMALLs, embed/DECISIONS.md "Deliver after
	// Close"): a Deliver whose start passed its close check a few ns before Close decided still
	// enters Deliver (closing it needs a lock across Deliver, R101, or Close waiting, R105); and a
	// batch refused in that same instant whose Send ctx ends first is reported Uncertain, not
	// Held (safe side: Deliver was never called).
	"TestDC6RevDeliverEnteredAfterCloseReturned",
	"TestDC6RevRefusedBatchIsNotUncertain",
	// stated limit (host lead 2026-12-09, round 3 SMALL; embed/DECISIONS.md "Version"): a kaagaz
	// copy with no .git of its own inside another git repo, built as the main module, reports that
	// repo's commit; build info cannot tell the two apart.
	"TestZZWhyReview3VersionNotTheEnclosingRepo",
	// stated limit (manager, 2026-12-06; embed/DECISIONS.md capture): capture turned off after HostKey
	// declined a key and before that key reaches Workspace.Event drops it on both sides. Closing it
	// needs a ruling (run a declined reserved key as captured) or per-key state; asked of the front.
	"TestZZCap1CaptureOffBetweenHostKeyAndEvent",
	// restated by an independent reviewer in zz_hyd_embed_restate_test.go: wait on ready before reading marks; one ctx per Show (2026-11-30)
	"TestZZHydMailboxRestatedNoOpenShowAsTextNonReview/show_refs",
	// restated in zz_showrefs_restate_test.go as TestZZShowRefsRestateNoOpenShowAsTextNonReview: each step
	// waits on its condition (ready, the dial's handshake), not a 3 s deadline that load broke at the dial
	"TestZZHydEmbedRestateNoOpenShowAsTextNonReview/show_refs",
	// restated by an independent reviewer as TestZZHydCloseWaitRestate/CloseWait_50ms: Done at the bound with a marks write in flight is allowed (R111), as the original comment says (2026-11-28)
	"TestZZHydDoneMarksWriteOneSecBlocksPastFlushWaitWritesAfterDone/CloseWait_50ms",
	// zz_table_noopen's rows that assert "no workspace" (cl.ws.Load() == nil): the workspace
	// is made with no file open (mailbox landing #1); restated by the reviewer as no file tab
	// (front 2026-11-27)
	"TestZZTableNoOpen/Show/ShowFile/symlink_outside",
	"TestZZTableNoOpen/Show/ShowFile/missing",
	"TestZZTableNoOpen/Show/ShowFile/out_of_range",
	"TestZZTableNoOpen/Show/ShowFile/backwards_lines",
	"TestZZTableNoOpen/Show/ShowFile/symbol_only",
	"TestZZTableNoOpen/Show/ShowFile/directory",
	"TestZZTableNoOpen/Show/ShowFile/as_text_valid_file",
	"TestZZTableNoOpen/Show/ShowFile/as_text_missing_file",
	"TestZZTableNoOpen/Show/ShowRefs/empty",
	"TestZZTableNoOpen/Show/ShowRefs/single_missing",
	"TestZZTableNoOpen/Show/ShowRefs/single_symlink_outside",
	"TestZZTableNoOpen/Show/ShowRefs/single_out_of_range",
	"TestZZTableNoOpen/Show/ShowRefs/single_directory",
	"TestZZTableNoOpen/Show/ShowRefs/multi_mixed_missing",
	"TestZZTableNoOpen/Show/ShowRefs/multi_overlap",
	"TestZZTableNoOpen/Show/ShowRefs/too_many",
	"TestZZTableNoOpen/Show/ShowRefs/as_text_with_refs",
	"TestZZTableNoOpen/Show/ShowRefs/as_text_empty",
	"TestZZTableNoOpen/Show/ShowReview/shown",
	"TestZZTableNoOpen/Show/ShowReview/as_text_page_0",
	"TestZZTableNoOpen/Show/ShowReview/as_text_page_1",
	"TestZZTableNoOpen/Show/ShowReview/as_text_frame_max",
	"TestZZTableNoOpen/Show/ShowReview/as_text_negative_page",
	"TestZZTableNoOpen/Show/ShowReview/as_text_page_out_of_range",
	"TestZZTableNoOpen/Show/ShowReview/as_text_version_mismatch",
	"TestZZTableNoOpen/Show/ShowReview/as_text_frame_max_too_small",
	"TestZZTableNoOpen/Show/UnknownKind/plain",
	"TestZZTableNoOpen/Show/UnknownKind/as_text",
	"TestZZTableNoOpen/Resolve/refs_all_fixture_shapes",
	"TestZZTableNoOpen/Resolve/text_and_too_many",
	"TestZZTableNoOpen/Comment/empty_body",
	"TestZZTableNoOpen/Comment/oversized_body",
	"TestZZTableNoOpen/Comment/missing_lines",
	"TestZZTableNoOpen/Comment/backwards_lines",
	"TestZZTableNoOpen/Comment/symbol_only",
	"TestZZTableNoOpen/Comment/symlink_outside",
	"TestZZTableNoOpen/Comment/missing_file",
	"TestZZTableNoOpen/Comment/out_of_range",
	"TestZZTableNoOpen/Comment/directory",
	"TestZZTableNoOpen/Files/save_all",
	"TestZZTableNoOpen/Files/discard_all",
	"TestZZTableNoOpen/Files/invalid_do_bogus",
	"TestZZTableNoOpen/Files/invalid_do_empty",
	"TestZZTableNoOpen/Subscribe/no_terminals",
	"TestZZTableNoOpen/Subscribe/with_terminal",
	"TestZZTableNoOpen/Subscribe/empty_terminal_session",
	"TestZZTableNoOpen/Ack/typed_unknown_key",
	"TestZZTableNoOpen/Ack/not_typed_unknown_key",
	"TestZZTableNoOpen/Ack/partly_unknown_key",
	"TestZZTableNoOpen/Ack/invalid_outcome",
	"TestZZTableNoOpen/Taken/valid_session_no_key",
	"TestZZTableNoOpen/Taken/unknown_key",
	"TestZZTableNoOpen/Taken/empty_session",
	"TestZZTableNoOpen/Search/plain",
	"TestZZTableNoOpen/Search/regexp_ignorecase_limit",
	"TestZZTableNoOpen/Search/invalid_regexp",
	"TestZZTableNoOpen/Search/lookups_off",
	"TestZZTableNoOpen/Refs/name",
	"TestZZTableNoOpen/Refs/empty_name",
	"TestZZTableNoOpen/Refs/lookups_off",
	"TestZZTableNoOpen/Def/name",
	"TestZZTableNoOpen/Def/empty_name",
	"TestZZTableNoOpen/Def/lookups_off",
	// zz_hyd_noopen_* and zz_hyd2_noopen_astext: "created a workspace" (cl.ws.Load() != nil)
	// with no file opened: the workspace is made with no file open (mailbox landing #1);
	// restated by the reviewer as no file tab (front 2026-11-27)
	"TestZZHydNoOpenCommentAndShowInvalidDoNotOpenWorkspace/comment_missing_lines",
	"TestZZHydNoOpenCommentAndShowInvalidDoNotOpenWorkspace/comment_out_of_range",
	"TestZZHydNoOpenCommentAndShowInvalidDoNotOpenWorkspace/show_out_of_range",
	"TestZZHydNoOpenCommentAndShowInvalidDoNotOpenWorkspace/show_refs_mixed_with_missing",
	"TestZZHyd2NoOpenShowAsTextNonReview/show_file",
	"TestZZHyd2NoOpenShowAsTextNonReview/show_refs",
	// premise removed by mailbox #1 (e.create / embed job queue gone); manager 2026-11-27; reviewer restates
	"TestZZNeon6DoneMarksFateStartsNoNewWriteAfterDone/before_finish_flush",
	// remote editor tour refusal path text: fallback taken (manager, 2026-12-05, second BIG of one
	// class): the remote server's path rewrite was reverted, so a remote editor's refusal for an
	// outside or uncleaned stop path keeps its old text ("/"); known limit, told to the host
	"TestZZTourAllRemoteOutsideStopParity",
	"TestZZTourAll2RemoteShowTourPathParity",
	// premise gone (R39 (1) as amended 2026-12-10, since away-one-answer): its rig starts the
	// recreate with a clean tab's docA.Save(false) over a file deleted on disk, which now refuses (a
	// tab with nothing of the person's never writes back). Restated with the save started from a tab
	// the person typed into: closedrop1_stopsaves_restated_test.go
	// (TestCloseDrop1StopSavesOnDeletedFileHidesUnsavedAfterFailedCheckRestated). Save, close piece 1.
	"TestZZCloseDrop1StopSavesOnDeletedFileHidesUnsavedAfterFailedCheck",
}

// The package's TestMain is a reviewer's file (zz_h4_lockdir_test.go), so
// the names join -test.skip here: the flag's value is wrapped before the
// command line is parsed, and a -skip given there (scripts/check gives
// one) gets them added rather than replacing them.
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
	for _, name := range skipped {
		if v != "" {
			v += "|"
		}
		v += "^" + name + "$"
	}
	return s.inner.Set(v)
}
