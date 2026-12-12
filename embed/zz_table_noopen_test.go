package embed

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// How TestZZTableNoOpen enumerates wire request kinds from package wire:
//  1. Interface method sets via reflect: every method of wire.Editor (Ack,
//     Comment, Files, Resolve, Show, Subscribe, Taken) and wire.Lookups (Def,
//     Refs, Search).
//  2. Source AST of ../wire/*.go (non-test): every exported ShowKind constant
//     (ShowFile, ShowRefs, ShowReview), every exported *Request struct type
//     (CommentRequest, FilesRequest, ResolveRequest, SearchRequest,
//     ShowRequest, SubscribeRequest, SymbolRequest, TakenRequest), and every
//     wire op string dispatched in wire/server.go.
//
// If a new method, ShowKind, *Request type, or server op is added to package
// wire, TestZZTableNoOpen fails until a matching row is added here.

type tableNoOpenFixture struct {
	root       string
	outsideDir string
}

func newTableNoOpenFixture(t *testing.T) tableNoOpenFixture {
	t.Helper()
	root := localRoot(t) // writes a.go (9 lines) and b.go (3 lines)
	outsideDir := t.TempDir()

	if err := os.WriteFile(filepath.Join(root, "MixedCase.go"), []byte("package a\n\nvar Mixed = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin.dat"), []byte{0, 1, 2, 3, '\n', 0xff, 0xfe}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "subdir", "sub.go"), []byte("package subdir\n\nvar Sub = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secret, []byte("top-secret\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "a.go"), filepath.Join(root, "link_in.go")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "escape.go")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}

	gitInit(t, root)
	// Leave one clean unstaged change so ShowReview (AsText: true) has a real diff.
	if err := os.WriteFile(filepath.Join(root, "b.go"), []byte("package a\n\nvar B = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return tableNoOpenFixture{root: root, outsideDir: outsideDir}
}

type diskReads struct {
	open   []string
	read   []string
	openat []string
	pread  int
}

func observeReads(fn func()) diskReads {
	var mu sync.Mutex
	var dr diskReads
	stop := diskguard.Observe(func(op, path string) {
		mu.Lock()
		defer mu.Unlock()
		switch op {
		case "open":
			dr.open = append(dr.open, path)
		case "read":
			dr.read = append(dr.read, path)
		case "openat":
			dr.openat = append(dr.openat, path)
		case "pread":
			dr.pread++
		}
	})
	fn()
	stop()
	return dr
}

type tableNoOpenRow struct {
	name     string
	method   string        // wire.Editor / wire.Lookups method name
	reqType  string        // wire request struct name (e.g. "ShowRequest", or "Ack" for Ack)
	showKind wire.ShowKind // non-empty for Show rows

	lookups LookupMode // defaults to LookupIndex in ServeOptions so lookup rows need no gopls binary

	// openFileDependence is non-empty when Control's answer legitimately
	// depends on an open file/workspace and therefore differs from no-open.
	openFileDependence string
	// loadReviewInControl shows the review pane in (b) and waits for it to
	// finish loading so Control's AsText review matches lateControl's text.
	loadReviewInControl bool

	// expectRefusedInA marks rows expected to return a non-nil error in (a).
	expectRefusedInA bool
	// allowLineCountOrReviewRead marks refused rows in (a) that legitimately
	// open/read files via resolveLocal line counting or review changeset load
	// before refusing (still must never call filestore openat/pread to open a tab).
	allowLineCountOrReviewRead bool
	// expectNoWorkspaceInA asserts (a) leaves ws == nil and no tab open even if
	// the request succeeded (read-only / hub / review-text / lookup calls).
	expectNoWorkspaceInA bool

	run func(ctx context.Context, c *wire.Client) (any, error)
}

func TestZZTableNoOpen(t *testing.T) {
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
			name:     "Show/ShowFile/plain",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowFile,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.go"}})
			},
		},
		{
			name:     "Show/ShowFile/plain_lines",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowFile,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 3}}})
			},
		},
		{
			name:     "Show/ShowFile/with_id",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowFile,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{ID: "view-1", Kind: wire.ShowFile, Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 2, To: 2}}})
			},
		},
		{
			name:     "Show/ShowFile/symlink_inside",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowFile,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "link_in.go", Lines: &wire.LineRange{From: 1, To: 2}}})
			},
		},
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
			name:     "Show/ShowFile/case_spelled_a",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowFile,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "A.go", Lines: &wire.LineRange{From: 1, To: 1}}})
			},
		},
		{
			name:     "Show/ShowFile/case_spelled_mixed",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowFile,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "mixedcase.go", Lines: &wire.LineRange{From: 1, To: 1}}})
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
			name:     "Show/ShowFile/binary",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowFile,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "bin.dat", Lines: &wire.LineRange{From: 1, To: 1}}})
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
			name:     "Show/ShowRefs/single_plain",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowRefs,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 2}}}})
			},
		},
		{
			name:     "Show/ShowRefs/single_text",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowRefs,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Text: "see a.go:1-2"})
			},
		},
		{
			name:     "Show/ShowRefs/single_symlink_inside",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowRefs,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{{Path: "link_in.go", Lines: &wire.LineRange{From: 1, To: 1}}}})
			},
		},
		{
			name:     "Show/ShowRefs/single_case_spelled",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowRefs,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{{Path: "A.go", Lines: &wire.LineRange{From: 1, To: 1}}}})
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
			name:     "Show/ShowRefs/single_binary",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowRefs,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{{Path: "bin.dat", Lines: &wire.LineRange{From: 1, To: 1}}}})
			},
		},
		{
			name:     "Show/ShowRefs/multi_plain",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowRefs,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{
					Kind:  wire.ShowRefs,
					Title: "Custom",
					Refs: []wire.Ref{
						{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 1}},
						{Path: "b.go", Lines: &wire.LineRange{From: 1, To: 2}},
					},
				})
			},
		},
		{
			name:     "Show/ShowRefs/multi_hits",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowRefs,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{
					Kind: wire.ShowRefs,
					Hits: true,
					Refs: []wire.Ref{
						{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 1}},
						{Path: "b.go", Lines: &wire.LineRange{From: 1, To: 1}},
					},
				})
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
		// ---- Show: ShowTour (added with tours-1; this table asks a row per kind; refusals: embed/tour_noopen_test.go) ----
		{
			name:     "Show/ShowTour/plain",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowTour,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowTour, Title: "T", Tour: []wire.TourPart{
					{Lines: []string{"the answer"}},
					{Text: "why a", Stop: &wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 2}}},
					{Text: "why b", Stop: &wire.Ref{Path: "b.go", Lines: &wire.LineRange{From: 1, To: 1}}},
				}})
			},
		},
		{
			name:     "Show/ShowTour/one_stop",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowTour,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowTour, Title: "T", Tour: []wire.TourPart{
					{Text: "why", Stop: &wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 3, To: 4}}},
				}})
			},
		},
		// ---- Show: ShowReviewPlaces, ShowReviewOrder (agent order of the review; ui/agentorder.go) ----
		{
			name:     "Show/ShowReviewPlaces/plain",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowReviewPlaces,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReviewPlaces})
			},
		},
		{
			name:     "Show/ShowReviewOrder/one_stop",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowReviewOrder,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReviewOrder, Tour: []wire.TourPart{
					{Stop: &wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 2}}},
				}})
			},
		},
		{
			name:     "Show/ShowReviewOrder/clear",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowReviewOrder,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReviewOrder})
			},
		},
		{
			name:     "Show/ShowRefs/text_duplicate_dedup",
			method:   "Show",
			reqType:  "ShowRequest",
			showKind: wire.ShowRefs,
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Text: "a.go:1 and a.go:1"})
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
			openFileDependence:   "Control shows the review pane when a workspace/file is open; with no file open lateControl refuses with errNoFileYet (CodeBusy)",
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
			name:    "Comment/plain",
			method:  "Comment",
			reqType: "CommentRequest",
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Comment(ctx, wire.CommentRequest{Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 2}}, Body: "note"})
			},
		},
		{
			name:    "Comment/with_id",
			method:  "Comment",
			reqType: "CommentRequest",
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Comment(ctx, wire.CommentRequest{ID: "c1", Ref: wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 2}}, Body: "note"})
			},
		},
		{
			name:    "Comment/symlink_inside",
			method:  "Comment",
			reqType: "CommentRequest",
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Comment(ctx, wire.CommentRequest{Ref: wire.Ref{Path: "link_in.go", Lines: &wire.LineRange{From: 1, To: 2}}, Body: "note"})
			},
		},
		{
			name:    "Comment/case_spelled",
			method:  "Comment",
			reqType: "CommentRequest",
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Comment(ctx, wire.CommentRequest{Ref: wire.Ref{Path: "A.go", Lines: &wire.LineRange{From: 1, To: 1}}, Body: "note"})
			},
		},
		{
			name:    "Comment/binary",
			method:  "Comment",
			reqType: "CommentRequest",
			run: func(ctx context.Context, c *wire.Client) (any, error) {
				return c.Comment(ctx, wire.CommentRequest{Ref: wire.Ref{Path: "bin.dat", Lines: &wire.LineRange{From: 1, To: 1}}, Body: "note"})
			},
		},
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
			// The Subscribe RPC answer itself matches (nil error); only an initial
			// EvFocus replay depends on whether a workspace/file is open.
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

	assertWireKindsCovered(t, rows)

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			// (a) Editor with no file open.
			rA := newRig(t, Options{Root: fix.root})
			lA := inproc.Listen("noopen-a")
			if err := rA.ed.Serve(context.Background(), lA, ServeOptions{Workspace: "ws-1", Lookups: row.lookups}); err != nil {
				t.Fatal(err)
			}
			cA, err := dial(t, lA, "ws-1", kgzWait)
			if err != nil {
				t.Fatal(err)
			}

			var resA any
			var errA error
			readsA := observeReads(func() {
				resA, errA = answersWithin(t, "no-open "+row.name, func(ctx context.Context) (any, error) {
					return row.run(ctx, cA)
				})
			})

			// (b) Editor with a file open (the Control).
			rB := newRig(t, Options{Root: fix.root})
			lB := inproc.Listen("noopen-b")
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
					return err == nil && strings.Contains(v.Text, "b.go")
				})
			}
			resB, errB := answersWithin(t, "open "+row.name, func(ctx context.Context) (any, error) {
				return row.run(ctx, cB)
			})

			// 1. Refused-in-(a) invariants: nothing changed — no tab, no workspace, no file read.
			if row.expectRefusedInA {
				if errA == nil {
					t.Errorf("expected error in no-open (a), got nil (res=%+v)", resA)
				}
				if rA.ed.cl.ws.Load() != nil {
					t.Errorf("refused request in (a) created a workspace")
				}
				if p := rA.ed.State().Path; p != "" || len(rA.h.seen(EvOpened)) != 0 {
					t.Errorf("refused request in (a) opened tab %q (EvOpened=%d)", p, len(rA.h.seen(EvOpened)))
				}
				if len(readsA.openat) != 0 || readsA.pread != 0 {
					t.Errorf("refused request in (a) read files via filestore (openat=%v pread=%d)", readsA.openat, readsA.pread)
				}
				if !row.allowLineCountOrReviewRead && (len(readsA.open) != 0 || len(readsA.read) != 0) {
					t.Errorf("refused request in (a) read files via diskguard (open=%v read=%v)", readsA.open, readsA.read)
				}
			} else if row.expectNoWorkspaceInA {
				if rA.ed.cl.ws.Load() != nil {
					t.Errorf("non-opening request in (a) created a workspace")
				}
				if p := rA.ed.State().Path; p != "" || len(rA.h.seen(EvOpened)) != 0 {
					t.Errorf("non-opening request in (a) opened tab %q (EvOpened=%d)", p, len(rA.h.seen(EvOpened)))
				}
			}

			// 2. Compare (a) vs (b), unless Control's answer depends on an open file.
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

var zeroTime = wire.LookupResult{}.Checked

func assertSameAnswer(t *testing.T, method string, resA any, errA error, resB any, errB error) {
	t.Helper()
	if (errA == nil) != (errB == nil) {
		t.Fatalf("error mismatch:\n  no-open (a): res=%+v err=%v\n  open    (b): res=%+v err=%v", resA, errA, resB, errB)
	}
	if errA != nil {
		var weA, weB *wire.Error
		if !errors.As(errA, &weA) || !errors.As(errB, &weB) {
			if errA.Error() != errB.Error() {
				t.Fatalf("non-wire error mismatch:\n  no-open (a): %v\n  open    (b): %v", errA, errB)
			}
			return
		}
		if weA.Code != weB.Code || weA.Msg != weB.Msg {
			t.Fatalf("wire error mismatch:\n  no-open (a): code=%q msg=%q\n  open    (b): code=%q msg=%q", weA.Code, weA.Msg, weB.Code, weB.Msg)
		}
		return
	}
	if method == "Comment" {
		ciA, okA := resA.(wire.CommentInfo)
		ciB, okB := resB.(wire.CommentInfo)
		if !okA || !okB || (ciA.ID == "") != (ciB.ID == "") || ciA.Drafts != ciB.Drafts {
			t.Fatalf("CommentInfo mismatch:\n  no-open (a): %+v\n  open    (b): %+v", resA, resB)
		}
		return
	}
	if !reflect.DeepEqual(resA, resB) {
		t.Fatalf("result mismatch:\n  no-open (a): %#v\n  open    (b): %#v", resA, resB)
	}
}

func assertWireKindsCovered(t *testing.T, rows []tableNoOpenRow) {
	t.Helper()

	coveredMethods := map[string]bool{}
	coveredShowKinds := map[wire.ShowKind]bool{}
	coveredReqTypes := map[string]bool{}
	for _, r := range rows {
		coveredMethods[r.method] = true
		if r.showKind != "" {
			coveredShowKinds[r.showKind] = true
		}
		if r.reqType != "" {
			coveredReqTypes[r.reqType] = true
		}
	}

	// 1. Interface method sets: wire.Editor and wire.Lookups.
	for _, iface := range []reflect.Type{
		reflect.TypeOf((*wire.Editor)(nil)).Elem(),
		reflect.TypeOf((*wire.Lookups)(nil)).Elem(),
	} {
		for i := range iface.NumMethod() {
			name := iface.Method(i).Name
			if !coveredMethods[name] {
				t.Errorf("wire.%s method %q has no rows in TestZZTableNoOpen", iface.Name(), name)
			}
		}
	}

	// 2. AST enumeration from ../wire/*.go: ShowKind constants, *Request types, server ops.
	wireDir := filepath.Join("..", "wire")
	ents, err := os.ReadDir(wireDir)
	if err != nil {
		t.Fatalf("read %s: %v", wireDir, err)
	}
	fset := token.NewFileSet()
	var astShowKinds []wire.ShowKind
	var astReqTypes []string
	var astServerOps []string

	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(wireDir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gd.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					// wire.Request (peer.go) is the generic PeerHandler RPC envelope, not a request kind.
					if st, ok := s.Type.(*ast.StructType); ok && st != nil && s.Name.IsExported() && s.Name.Name != "Request" && strings.HasSuffix(s.Name.Name, "Request") {
						astReqTypes = append(astReqTypes, s.Name.Name)
					}
				case *ast.ValueSpec:
					if id, ok := s.Type.(*ast.Ident); ok && id.Name == "ShowKind" {
						for _, v := range s.Values {
							if lit, ok := v.(*ast.BasicLit); ok && lit.Kind == token.STRING {
								astShowKinds = append(astShowKinds, wire.ShowKind(strings.Trim(lit.Value, `"`)))
							}
						}
					}
				}
			}
		}
		if name == "server.go" {
			ast.Inspect(f, func(n ast.Node) bool {
				fd, ok := n.(*ast.FuncDecl)
				if !ok || fd.Name.Name != "dispatch" {
					return true
				}
				ast.Inspect(fd.Body, func(inner ast.Node) bool {
					cc, ok := inner.(*ast.CaseClause)
					if !ok {
						return true
					}
					for _, expr := range cc.List {
						if lit, ok := expr.(*ast.BasicLit); ok && lit.Kind == token.STRING {
							astServerOps = append(astServerOps, strings.Trim(lit.Value, `"`))
						}
					}
					return true
				})
				return false
			})
		}
	}

	if len(astShowKinds) == 0 || len(astReqTypes) == 0 || len(astServerOps) == 0 {
		t.Fatalf("AST enumeration incomplete: showKinds=%v reqTypes=%v serverOps=%v", astShowKinds, astReqTypes, astServerOps)
	}
	for _, k := range astShowKinds {
		if !coveredShowKinds[k] {
			t.Errorf("wire.ShowKind constant %q has no rows in TestZZTableNoOpen", k)
		}
	}
	for _, rt := range astReqTypes {
		if !coveredReqTypes[rt] {
			t.Errorf("wire request struct %q has no rows in TestZZTableNoOpen", rt)
		}
	}
	lowerCovered := make([]string, 0, len(coveredMethods))
	for m := range coveredMethods {
		lowerCovered = append(lowerCovered, strings.ToLower(m))
	}
	for _, op := range astServerOps {
		if !slices.Contains(lowerCovered, op) {
			t.Errorf("wire/server.go op %q has no rows in TestZZTableNoOpen", op)
		}
	}
}
