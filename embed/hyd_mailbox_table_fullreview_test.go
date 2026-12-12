package embed

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// TestHydMailboxTableNoOpenFullReview is TestZZHydMailboxRestatedTableNoOpen
// (zz_hyd_mailbox_restated_test.go) with one change: the open side waits for
// the review's full document, not git's list stage. Since 0f19d6a90 (git's list
// is the review's source) the list stage often shows first and contains b.go,
// so the old wait compared it with the no-open side's full one-shot answer.
//
// Job A (front's ruling 2): restated versions of all tests skipped by name for
// mailbox landing #1 in zz_skips_test.go (63 TestZZTableNoOpen rows, 7 zz
// subtests, and 3 e.create / embed-queue tests).

// TestZZHydMailboxRestatedTableNoOpen restates the 63 skipped rows of
// TestZZTableNoOpen (every row with expectNoWorkspaceInA or expectRefusedInA),
// asserting "no file tab" (ws != nil && !ws.HasFile()) instead of "no
// workspace" (cl.ws.Load() == nil).
func TestHydMailboxTableNoOpenFullReview(t *testing.T) {
	fix := newTableNoOpenFixture(t)

	manyRefs := make([]wire.Ref, wire.MaxRefs+1)
	var manyText strings.Builder
	for i := range manyRefs {
		manyRefs[i] = wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 1}}
		fmt.Fprintf(&manyText, "sub/f%d.go:1\n", i)
	}

	rows := []tableNoOpenRow{
		// ---- Show: ShowFile ----
		{
			name:                 "Show/ShowFile/symlink_outside",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowFile,
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "escape.go"}})
			},
		},
		{
			name:                 "Show/ShowFile/missing",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowFile,
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "missing.go"}})
			},
		},
		{
			name:                       "Show/ShowFile/out_of_range",
			method:                     "Show",
			reqType:                    "ShowRequest",
			showKind:                   wire.ShowFile,
			expectRefusedInA:           true,
			allowLineCountOrReviewRead: true,
			expectNoWorkspaceInA:       true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 9999, To: 9999}}})
			},
		},
		{
			name:                 "Show/ShowFile/backwards_lines",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowFile,
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 5, To: 2}}})
			},
		},
		{
			name:                 "Show/ShowFile/symbol_only",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowFile,
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Symbol: "One"}})
			},
		},
		{
			name:                 "Show/ShowFile/directory",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowFile,
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "subdir"}})
			},
		},
		{
			name:                 "Show/ShowFile/as_text_valid_file",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowFile,
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, AsText: true, Ref: wire.Ref{Path: "a.go"}})
			},
		},
		{
			name:                 "Show/ShowFile/as_text_missing_file",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowFile,
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, AsText: true, Ref: wire.Ref{Path: "missing.go"}})
			},
		},

		// ---- Show: ShowRefs ----
		{
			name:                 "Show/ShowRefs/empty",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowRefs,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Text: "plain prose without refs"})
			},
		},
		{
			name:                 "Show/ShowRefs/single_missing",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowRefs,
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{{Path: "missing.go", Lines: &wire.LineRange{From: 1, To: 1}}}})
			},
		},
		{
			name:                 "Show/ShowRefs/single_symlink_outside",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowRefs,
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{{Path: "escape.go", Lines: &wire.LineRange{From: 1, To: 1}}}})
			},
		},
		{
			name:                       "Show/ShowRefs/single_out_of_range",
			method:                     "Show",
			reqType:                    "ShowRequest",
			showKind:                   wire.ShowRefs,
			expectRefusedInA:           true,
			allowLineCountOrReviewRead: true,
			expectNoWorkspaceInA:       true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{{Path: "a.go", Lines: &wire.LineRange{From: 9999, To: 9999}}}})
			},
		},
		{
			name:                 "Show/ShowRefs/single_directory",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowRefs,
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{{Path: "subdir", Lines: &wire.LineRange{From: 1, To: 1}}}})
			},
		},
		{
			name:                       "Show/ShowRefs/multi_mixed_missing",
			method:                     "Show",
			reqType:                    "ShowRequest",
			showKind:                   wire.ShowRefs,
			expectRefusedInA:           true,
			allowLineCountOrReviewRead: true,
			expectNoWorkspaceInA:       true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{
					Kind: wire.ShowRefs,
					Refs: []wire.Ref{
						{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 1}},
						{Path: "missing.go", Lines: &wire.LineRange{From: 1, To: 1}},
					},
				})
			},
		},
		{
			name:                       "Show/ShowRefs/multi_overlap",
			method:                     "Show",
			reqType:                    "ShowRequest",
			showKind:                   wire.ShowRefs,
			expectRefusedInA:           true,
			allowLineCountOrReviewRead: true,
			expectNoWorkspaceInA:       true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{
					Kind: wire.ShowRefs,
					Refs: []wire.Ref{
						{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 3}},
						{Path: "a.go", Lines: &wire.LineRange{From: 2, To: 4}},
					},
				})
			},
		},
		{
			name:                 "Show/ShowRefs/too_many",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowRefs,
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Refs: manyRefs})
			},
		},
		{
			name:                 "Show/ShowRefs/as_text_with_refs",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowRefs,
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, AsText: true, Refs: []wire.Ref{{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 1}}}})
			},
		},
		{
			name:                 "Show/ShowRefs/as_text_empty",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowRefs,
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, AsText: true})
			},
		},

		// ---- Show: ShowReview ----
		{
			name:                 "Show/ShowReview/shown",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowReview,
			openFileDependence:   "Control shows the review pane when a file is open; with no file open lateControl refuses with errNoFileYet (CodeBusy)",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{ID: "review", Kind: wire.ShowReview})
			},
		},
		{
			name:                 "Show/ShowReview/as_text_page_0",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowReview,
			loadReviewInControl:  true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
			},
		},
		{
			name:                 "Show/ShowReview/as_text_page_1",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowReview,
			loadReviewInControl:  true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 1})
			},
		},
		{
			name:                 "Show/ShowReview/as_text_frame_max",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowReview,
			loadReviewInControl:  true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 1, FrameMax: 1536})
			},
		},
		{
			name:                 "Show/ShowReview/as_text_negative_page",
			method:               "Show",
			reqType:              "ShowRequest",
			showKind:             wire.ShowReview,
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: -1})
			},
		},
		{
			name:                       "Show/ShowReview/as_text_page_out_of_range",
			method:                     "Show",
			reqType:                    "ShowRequest",
			showKind:                   wire.ShowReview,
			loadReviewInControl:        true,
			expectRefusedInA:           true,
			allowLineCountOrReviewRead: true,
			expectNoWorkspaceInA:       true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 9999})
			},
		},
		{
			name:                       "Show/ShowReview/as_text_version_mismatch",
			method:                     "Show",
			reqType:                    "ShowRequest",
			showKind:                   wire.ShowReview,
			loadReviewInControl:        true,
			expectRefusedInA:           true,
			allowLineCountOrReviewRead: true,
			expectNoWorkspaceInA:       true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 1, Version: "0000000000000000"})
			},
		},
		{
			name:                       "Show/ShowReview/as_text_frame_max_too_small",
			method:                     "Show",
			reqType:                    "ShowRequest",
			showKind:                   wire.ShowReview,
			loadReviewInControl:        true,
			expectRefusedInA:           true,
			allowLineCountOrReviewRead: true,
			expectNoWorkspaceInA:       true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 100})
			},
		},

		// ---- Show: unknown ShowKind ----
		{
			name:                 "Show/UnknownKind/plain",
			method:               "Show",
			reqType:              "ShowRequest",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowKind("bogus"), Ref: wire.Ref{Path: "a.go"}})
			},
		},
		{
			name:                 "Show/UnknownKind/as_text",
			method:               "Show",
			reqType:              "ShowRequest",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowKind("bogus"), AsText: true, Ref: wire.Ref{Path: "a.go"}})
			},
		},

		// ---- Resolve ----
		{
			name:                 "Resolve/refs_all_fixture_shapes",
			method:               "Resolve",
			reqType:              "ResolveRequest",
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Resolve(ctx, wire.ResolveRequest{
					Refs: []wire.Ref{
						{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 2}},
						{Path: "link_in.go", Lines: &wire.LineRange{From: 1, To: 1}},
						{Path: "escape.go"},
						{Path: "A.go", Lines: &wire.LineRange{From: 1, To: 1}},
						{Path: "mixedcase.go", Lines: &wire.LineRange{From: 1, To: 1}},
						{Path: "missing.go"},
						{Path: "a.go", Lines: &wire.LineRange{From: 9999, To: 9999}},
						{Path: "a.go", Lines: &wire.LineRange{From: 5, To: 2}},
						{Symbol: "One"},
						{Path: "subdir"},
						{Path: "bin.dat", Lines: &wire.LineRange{From: 1, To: 1}},
						{Path: "b.go", Lines: &wire.LineRange{From: 1, To: 999}},
					},
				})
			},
		},
		{
			name:                 "Resolve/text_and_too_many",
			method:               "Resolve",
			reqType:              "ResolveRequest",
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Resolve(ctx, wire.ResolveRequest{Text: "check a.go:1 and missing.go:2\n" + manyText.String()})
			},
		},

		// ---- Comment ----
		{
			name:                 "Comment/empty_body",
			method:               "Comment",
			reqType:              "CommentRequest",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Comment(ctx, wire.CommentRequest{Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 1}}, Body: "   \n"})
			},
		},
		{
			name:                 "Comment/oversized_body",
			method:               "Comment",
			reqType:              "CommentRequest",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Comment(ctx, wire.CommentRequest{Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 1}}, Body: strings.Repeat("x", (64<<10)+1)})
			},
		},
		{
			name:                 "Comment/missing_lines",
			method:               "Comment",
			reqType:              "CommentRequest",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Comment(ctx, wire.CommentRequest{Ref: wire.Ref{Path: "a.go"}, Body: "note"})
			},
		},
		{
			name:                 "Comment/backwards_lines",
			method:               "Comment",
			reqType:              "CommentRequest",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Comment(ctx, wire.CommentRequest{Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 5, To: 2}}, Body: "note"})
			},
		},
		{
			name:                 "Comment/symbol_only",
			method:               "Comment",
			reqType:              "CommentRequest",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Comment(ctx, wire.CommentRequest{Ref: wire.Ref{Symbol: "One", Lines: &wire.LineRange{From: 1, To: 1}}, Body: "note"})
			},
		},
		{
			name:                 "Comment/symlink_outside",
			method:               "Comment",
			reqType:              "CommentRequest",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Comment(ctx, wire.CommentRequest{Ref: wire.Ref{Path: "escape.go", Lines: &wire.LineRange{From: 1, To: 1}}, Body: "note"})
			},
		},
		{
			name:                 "Comment/missing_file",
			method:               "Comment",
			reqType:              "CommentRequest",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Comment(ctx, wire.CommentRequest{Ref: wire.Ref{Path: "missing.go", Lines: &wire.LineRange{From: 1, To: 1}}, Body: "note"})
			},
		},
		{
			name:                       "Comment/out_of_range",
			method:                     "Comment",
			reqType:                    "CommentRequest",
			expectRefusedInA:           true,
			allowLineCountOrReviewRead: true,
			expectNoWorkspaceInA:       true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Comment(ctx, wire.CommentRequest{Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 9999, To: 9999}}, Body: "note"})
			},
		},
		{
			name:                 "Comment/directory",
			method:               "Comment",
			reqType:              "CommentRequest",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Comment(ctx, wire.CommentRequest{Ref: wire.Ref{Path: "subdir", Lines: &wire.LineRange{From: 1, To: 1}}, Body: "note"})
			},
		},

		// ---- Files ----
		{
			name:                 "Files/save_all",
			method:               "Files",
			reqType:              "FilesRequest",
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Files(ctx, wire.FilesRequest{Do: "save-all"})
			},
		},
		{
			name:                 "Files/discard_all",
			method:               "Files",
			reqType:              "FilesRequest",
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Files(ctx, wire.FilesRequest{Do: "discard-all"})
			},
		},
		{
			name:                 "Files/invalid_do_bogus",
			method:               "Files",
			reqType:              "FilesRequest",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Files(ctx, wire.FilesRequest{Do: "bogus"})
			},
		},
		{
			name:                 "Files/invalid_do_empty",
			method:               "Files",
			reqType:              "FilesRequest",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Files(ctx, wire.FilesRequest{Do: ""})
			},
		},

		// ---- Subscribe ----
		{
			name:                 "Subscribe/no_terminals",
			method:               "Subscribe",
			reqType:              "SubscribeRequest",
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				cancel, err := c.Subscribe(ctx, wire.SubscribeRequest{}, func(wire.Event) {})
				if cancel != nil {
					cancel()
				}
				return struct{}{}, err
			},
		},
		{
			name:                 "Subscribe/with_terminal",
			method:               "Subscribe",
			reqType:              "SubscribeRequest",
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				cancel, err := c.Subscribe(ctx, wire.SubscribeRequest{
					Terminals: []wire.Terminal{{Session: "term-1", Title: "t1", Root: fix.root}},
				}, func(wire.Event) {})
				if cancel != nil {
					cancel()
				}
				return struct{}{}, err
			},
		},
		{
			name:                 "Subscribe/empty_terminal_session",
			method:               "Subscribe",
			reqType:              "SubscribeRequest",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				cancel, err := c.Subscribe(ctx, wire.SubscribeRequest{
					Terminals: []wire.Terminal{{Session: ""}},
				}, func(wire.Event) {})
				if cancel != nil {
					cancel()
				}
				return struct{}{}, err
			},
		},

		// ---- Ack ----
		{
			name:                 "Ack/typed_unknown_key",
			method:               "Ack",
			reqType:              "Ack",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return struct{}{}, c.Ack(ctx, wire.Ack{Key: "missing", Outcome: wire.Typed, Submitted: true})
			},
		},
		{
			name:                 "Ack/not_typed_unknown_key",
			method:               "Ack",
			reqType:              "Ack",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return struct{}{}, c.Ack(ctx, wire.Ack{Key: "missing", Outcome: wire.NotTyped})
			},
		},
		{
			name:                 "Ack/partly_unknown_key",
			method:               "Ack",
			reqType:              "Ack",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return struct{}{}, c.Ack(ctx, wire.Ack{Key: "missing", Outcome: wire.Partly})
			},
		},
		{
			name:                 "Ack/invalid_outcome",
			method:               "Ack",
			reqType:              "Ack",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return struct{}{}, c.Ack(ctx, wire.Ack{Key: "missing", Outcome: wire.Outcome("bogus")})
			},
		},

		// ---- Taken ----
		{
			name:                 "Taken/valid_session_no_key",
			method:               "Taken",
			reqType:              "TakenRequest",
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return struct{}{}, c.Taken(ctx, wire.TakenRequest{Session: "term-1"})
			},
		},
		{
			name:                 "Taken/unknown_key",
			method:               "Taken",
			reqType:              "TakenRequest",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return struct{}{}, c.Taken(ctx, wire.TakenRequest{Session: "term-1", Key: "unknown"})
			},
		},
		{
			name:                 "Taken/empty_session",
			method:               "Taken",
			reqType:              "TakenRequest",
			expectRefusedInA:     true,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return struct{}{}, c.Taken(ctx, wire.TakenRequest{})
			},
		},

		// ---- Lookups: Search ----
		{
			name:                 "Search/plain",
			method:               "Search",
			reqType:              "SearchRequest",
			lookups:              LookupIndex,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				res, err := c.Search(ctx, wire.SearchRequest{Pattern: "func One"})
				res.Checked = zeroTime
				return res, err
			},
		},
		{
			name:                 "Search/regexp_ignorecase_limit",
			method:               "Search",
			reqType:              "SearchRequest",
			lookups:              LookupIndex,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				res, err := c.Search(ctx, wire.SearchRequest{Pattern: "FUNC (ONE|TWO)", Regexp: true, IgnoreCase: true, Limit: 1})
				res.Checked = zeroTime
				return res, err
			},
		},
		{
			name:                 "Search/invalid_regexp",
			method:               "Search",
			reqType:              "SearchRequest",
			lookups:              LookupIndex,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				res, err := c.Search(ctx, wire.SearchRequest{Pattern: "[", Regexp: true})
				res.Checked = zeroTime
				return res, err
			},
		},
		{
			name:                 "Search/lookups_off",
			method:               "Search",
			reqType:              "SearchRequest",
			lookups:              LookupOff,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				res, err := c.Search(ctx, wire.SearchRequest{Pattern: "func One"})
				res.Checked = zeroTime
				return res, err
			},
		},

		// ---- Lookups: Refs ----
		{
			name:                 "Refs/name",
			method:               "Refs",
			reqType:              "SymbolRequest",
			lookups:              LookupIndex,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				res, err := c.Refs(ctx, wire.SymbolRequest{Name: "One", Limit: 5})
				res.Checked = zeroTime
				return res, err
			},
		},
		{
			name:                 "Refs/empty_name",
			method:               "Refs",
			reqType:              "SymbolRequest",
			lookups:              LookupIndex,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				res, err := c.Refs(ctx, wire.SymbolRequest{})
				res.Checked = zeroTime
				return res, err
			},
		},
		{
			name:                 "Refs/lookups_off",
			method:               "Refs",
			reqType:              "SymbolRequest",
			lookups:              LookupOff,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				res, err := c.Refs(ctx, wire.SymbolRequest{Name: "One"})
				res.Checked = zeroTime
				return res, err
			},
		},

		// ---- Lookups: Def ----
		{
			name:                 "Def/name",
			method:               "Def",
			reqType:              "SymbolRequest",
			lookups:              LookupIndex,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				res, err := c.Def(ctx, wire.SymbolRequest{Name: "One", Limit: 5})
				res.Checked = zeroTime
				return res, err
			},
		},
		{
			name:                 "Def/empty_name",
			method:               "Def",
			reqType:              "SymbolRequest",
			lookups:              LookupIndex,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				res, err := c.Def(ctx, wire.SymbolRequest{})
				res.Checked = zeroTime
				return res, err
			},
		},
		{
			name:                 "Def/lookups_off",
			method:               "Def",
			reqType:              "SymbolRequest",
			lookups:              LookupOff,
			expectNoWorkspaceInA: true,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				res, err := c.Def(ctx, wire.SymbolRequest{Name: "One"})
				res.Checked = zeroTime
				return res, err
			},
		},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			rA := newRig(t, Options{Root: fix.root})
			lA := inproc.Listen("restated-noopen-a")
			if err := rA.ed.Serve(context.Background(), lA, ServeOptions{Workspace: "ws-1", Lookups: row.lookups}); err != nil {
				t.Fatal(err)
			}
			cA, err := dial(t, lA, "ws-1", kgzWait)
			if err != nil {
				t.Fatal(err)
			}
			// Wait for NewEmpty's gitTop loader so background root checks do not
			// mix with the wire request's own reads.
			waitFor(t, "gitTop loader settled", func() bool {
				ws := rA.ed.cl.ws.Load()
				return ws != nil
			})

			var resA any
			var errA error
			readsA := observeReads(func() {
				resA, errA = answersWithin(t, "no-open "+row.name, func(ctx context.Context) (any, error) {
					return row.run(ctx, cA)
				})
			})

			rB := newRig(t, Options{Root: fix.root})
			lB := inproc.Listen("restated-noopen-b")
			if err := rB.ed.Serve(context.Background(), lB, ServeOptions{Workspace: "ws-1", Lookups: row.lookups}); err != nil {
				t.Fatal(err)
			}
			rB.open("a.go", Lines{})
			cB, err := dial(t, lB, "ws-1", kgzWait)
			if err != nil {
				t.Fatal(err)
			}
			if row.loadReviewInControl {
				if _, err := answersWithin(t, "show review", func(ctx context.Context) (wire.ViewInfo, error) {
					return cB.Show(ctx, wire.ShowRequest{ID: "review", Kind: wire.ShowReview})
				}); err != nil {
					t.Fatal(err)
				}
				waitFor(t, "control review loaded", func() bool {
					v, err := answersWithin(t, "poll review text", func(ctx context.Context) (wire.ViewInfo, error) {
						return cB.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
					})
					// the full document, not git's list stage ("list only, diffs still
					// building") nor "being built": both are on the way to it
					return err == nil && strings.Contains(v.Text, "b.go") && !strings.HasPrefix(v.Text, "list only") && !strings.HasPrefix(v.Text, "The review document is being built")
				})
			}
			resB, errB := answersWithin(t, "open "+row.name, func(ctx context.Context) (any, error) {
				return row.run(ctx, cB)
			})

			noFileTab := func(what string) {
				t.Helper()
				if ws := rA.ed.cl.ws.Load(); ws == nil || ws.HasFile() {
					t.Errorf("%s opened a file tab (ws=%v HasFile=%v)", what, ws != nil, ws != nil && ws.HasFile())
				}
				if p := rA.ed.State().Path; p != "" || len(rA.h.seen(EvOpened)) != 0 {
					t.Errorf("%s opened tab %q (EvOpened=%d)", what, p, len(rA.h.seen(EvOpened)))
				}
			}
			if row.expectRefusedInA {
				if errA == nil {
					t.Errorf("expected error in no-open (a), got nil (res=%+v)", resA)
				}
				noFileTab("refused request in (a)")
				if len(readsA.openat) != 0 || readsA.pread != 0 {
					t.Errorf("refused request in (a) read files via filestore (openat=%v pread=%d)", readsA.openat, readsA.pread)
				}
				if !row.allowLineCountOrReviewRead && (len(readsA.open) != 0 || len(readsA.read) != 0) {
					t.Errorf("refused request in (a) read files via diskguard (open=%v read=%v)", readsA.open, readsA.read)
				}
			} else if row.expectNoWorkspaceInA {
				noFileTab("non-opening request in (a)")
			}

			if row.openFileDependence != "" {
				if errB != nil {
					t.Errorf("Control (b) failed on open-file-dependent row (%s): %v", row.openFileDependence, errB)
				}
				return
			}
			assertSameAnswer(t, row.method, resA, errA, resB, errB)
		})
	}
}

// Restated from TestZZHydNoOpenCommentAndShowInvalidDoNotOpenWorkspace (4 skipped subtests).
