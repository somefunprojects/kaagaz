package ui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/wire"
)

func osl3RefusalFor(page int) string {
	return fmt.Sprintf("the review changed or could not be checked since it was loaded (page 1 says which): ask again from page 1, or ask page %d with page 1's version", page)
}

func osl3SmallFrameMax(t *testing.T) int {
	t.Helper()
	for fm := 180; fm <= 512; fm += 4 {
		if rm, err := wire.PageRoom(fm, wire.ViewInfo{Kind: wire.ShowReview}); err == nil && rm >= 64 {
			return fm
		}
	}
	t.Fatal("could not find small valid FrameMax")
	return 0
}

func osl3RequireBadRequest(t *testing.T, err error, desc string) *wire.Error {
	t.Helper()
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != wire.CodeBadRequest {
		t.Fatalf("%s: got err=%v, want CodeBadRequest", desc, err)
	}
	return we
}

// Attack 1: Paging matrix — every combination of page 1 / page 2+ / beyond-last,
// no version / clean version / headed version / stale or bogus version, small
// room where the head spans pages, --all loop, shown pane vs hidden pane, and
// verifying headed never leaks into w.rtext.
func TestZZOsl3PagingMatrix(t *testing.T) {
	t.Run("versions_pages_and_all_loop", func(t *testing.T) {
		root := rt3Repo(t)
		var mode atomic.Int32 // 0: clean, 1: moved, 2: error, 3: panic
		w, ctl := newEmptyGitWorkspace(t, root, func(c *Config) {
			c.Strict = false
			c.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
				switch mode.Load() {
				case 1:
					return "a.go", nil
				case 2:
					return "", errors.New("disk unreadable")
				case 3:
					panic("look exploded")
				default:
					return "", nil
				}
			}
		})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ask := func(page int, version string) (wire.ViewInfo, error) {
			return ctl.Show(ctx, wire.ShowRequest{
				Kind: wire.ShowReview, AsText: true, FrameMax: 1536, Page: page, Version: version,
			})
		}

		// Clean baseline (multi-page).
		mode.Store(0)
		cleanP1, err := ask(1, "")
		if err != nil {
			t.Fatalf("clean p1: %v", err)
		}
		if cleanP1.Pages < 3 {
			t.Fatalf("premise: want >=3 pages at FrameMax=1536, got %d", cleanP1.Pages)
		}
		if first := oneshotFirst(cleanP1.Text); strings.HasPrefix(first, "WITHDRAWN") || strings.HasPrefix(first, "NOT CHECKED") {
			t.Fatalf("clean p1 headed: %q", first)
		}
		// Clean page 2 with no version succeeds (refusal must not fire on clean look).
		cleanP2NoVer, err := ask(2, "")
		if err != nil || cleanP2NoVer.Version != cleanP1.Version {
			t.Fatalf("clean p2 no version: err=%v ver=%q want=%q", err, cleanP2NoVer.Version, cleanP1.Version)
		}
		// Clean page beyond last with no version -> PageOutOfRange.
		we := osl3RequireBadRequest(t, func() error { _, e := ask(cleanP1.Pages+1, ""); return e }(), "clean beyond last")
		if !strings.Contains(we.Msg, "it has ") {
			t.Fatalf("clean beyond last msg = %q, want PageOutOfRange", we.Msg)
		}
		// Clean page 2 with stale/bogus versions -> CheckVersion.
		for _, badVer := range []string{"0123456789abcdef", "not-a-hex-version"} {
			we := osl3RequireBadRequest(t, func() error { _, e := ask(2, badVer); return e }(), "clean stale ver "+badVer)
			if !strings.HasPrefix(we.Msg, "the review changed since version ") {
				t.Fatalf("clean stale ver %q msg = %q, want CheckVersion", badVer, we.Msg)
			}
		}

		// Headed baselines: WITHDRAWN (mode 1), NOT CHECKED error (mode 2), NOT CHECKED panic (mode 3).
		mode.Store(1)
		wdP1, err := ask(1, "")
		if err != nil || oneshotFirst(wdP1.Text) != oneshotHead(w, false) {
			t.Fatalf("withdrawn p1: err=%v first=%q", err, oneshotFirst(wdP1.Text))
		}
		mode.Store(2)
		ncP1, err := ask(1, "")
		if err != nil || oneshotFirst(ncP1.Text) != oneshotHead(w, true) {
			t.Fatalf("not-checked p1: err=%v first=%q", err, oneshotFirst(ncP1.Text))
		}
		if wdP1.Version == cleanP1.Version || ncP1.Version == cleanP1.Version || wdP1.Version == ncP1.Version {
			t.Fatalf("versions collided: clean=%q wd=%q nc=%q", cleanP1.Version, wdP1.Version, ncP1.Version)
		}

		// For each headed mode (moved, error, panic):
		for _, hc := range []struct {
			name    string
			m       int32
			headVer string
			otherV  string
		}{
			{"moved", 1, wdP1.Version, ncP1.Version},
			{"error", 2, ncP1.Version, wdP1.Version},
			{"panic", 3, ncP1.Version, wdP1.Version},
		} {
			mode.Store(hc.m)
			// Page 0 and Page 1 with no version succeed with the head.
			for _, p := range []int{0, 1} {
				v, err := ask(p, "")
				if err != nil {
					t.Fatalf("%s page %d no ver: %v", hc.name, p, err)
				}
				wantHead := oneshotHead(w, hc.m != 1)
				if oneshotFirst(v.Text) != wantHead {
					t.Fatalf("%s page %d first=%q want %q", hc.name, p, oneshotFirst(v.Text), wantHead)
				}
			}
			// Page 2 and Page 3 with NO version -> exact refusal naming that page.
			for _, p := range []int{2, 3} {
				_, err := ask(p, "")
				we := osl3RequireBadRequest(t, err, fmt.Sprintf("%s page %d no ver", hc.name, p))
				if want := osl3RefusalFor(p); we.Msg != want {
					t.Fatalf("%s page %d no ver msg=%q, want %q", hc.name, p, we.Msg, want)
				}
			}
			// Page beyond last with NO version -> headed refusal (checked before PageOutOfRange).
			beyond := wdP1.Pages + 5
			_, err := ask(beyond, "")
			we := osl3RequireBadRequest(t, err, hc.name+" beyond last no ver")
			if want := osl3RefusalFor(beyond); we.Msg != want {
				t.Fatalf("%s beyond last no ver msg=%q, want %q", hc.name, we.Msg, want)
			}
			// Page 2 with clean page 1's version -> CheckVersion refusal.
			_, err = ask(2, cleanP1.Version)
			we = osl3RequireBadRequest(t, err, hc.name+" page 2 clean ver")
			if !strings.HasPrefix(we.Msg, "the review changed since version ") {
				t.Fatalf("%s page 2 clean ver msg=%q, want CheckVersion", hc.name, we.Msg)
			}
			// Page 2 with the OTHER head's version -> CheckVersion refusal.
			_, err = ask(2, hc.otherV)
			we = osl3RequireBadRequest(t, err, hc.name+" page 2 other head ver")
			if !strings.HasPrefix(we.Msg, "the review changed since version ") {
				t.Fatalf("%s page 2 other head ver msg=%q, want CheckVersion", hc.name, we.Msg)
			}
			// Page 2 with stale/bogus version -> CheckVersion refusal.
			for _, badVer := range []string{"fedcba9876543210", "bogus!"} {
				_, err = ask(2, badVer)
				we = osl3RequireBadRequest(t, err, hc.name+" page 2 bad ver "+badVer)
				if !strings.HasPrefix(we.Msg, "the review changed since version ") {
					t.Fatalf("%s page 2 bad ver %q msg=%q, want CheckVersion", hc.name, badVer, we.Msg)
				}
			}
			// Page beyond last with matching headed version -> PageOutOfRange.
			_, err = ask(beyond, hc.headVer)
			we = osl3RequireBadRequest(t, err, hc.name+" beyond last headed ver")
			if !strings.Contains(we.Msg, "it has ") {
				t.Fatalf("%s beyond last headed ver msg=%q, want PageOutOfRange", hc.name, we.Msg)
			}
			// Page 2 with matching headed version succeeds (continuation of headed page 1).
			p2, err := ask(2, hc.headVer)
			if err != nil || p2.Version != hc.headVer {
				t.Fatalf("%s page 2 matching headed ver: err=%v ver=%q", hc.name, err, p2.Version)
			}
		}

		// Reverse direction: clean look on page 2 when caller passes HEADED page 1's version -> CheckVersion refuses!
		mode.Store(0)
		for _, hv := range []struct {
			name string
			ver  string
		}{{"withdrawn", wdP1.Version}, {"not_checked", ncP1.Version}} {
			_, err := ask(2, hv.ver)
			we := osl3RequireBadRequest(t, err, "clean page 2 with "+hv.name+" p1 ver")
			if !strings.HasPrefix(we.Msg, "the review changed since version ") {
				t.Fatalf("clean page 2 with %s p1 ver msg=%q, want CheckVersion", hv.name, we.Msg)
			}
		}

		// --all loop (as cmd/kgz/client.go drives it):
		// 1) Clean on page 1, moved on page 2 -> refused on page 2 by CheckVersion.
		var callN atomic.Int32
		w2, ctl2 := newEmptyGitWorkspace(t, root, func(c *Config) {
			c.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
				if callN.Add(1) == 1 {
					return "", nil
				}
				return "a.go", nil
			}
		})
		_ = w2
		p1, err := ctl2.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 1536, Page: 1})
		if err != nil || p1.Pages < 2 {
			t.Fatalf("--all p1 clean: err=%v pages=%d", err, p1.Pages)
		}
		_, err = ctl2.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 1536, Page: 2, Version: p1.Version})
		we = osl3RequireBadRequest(t, err, "--all p2 after clean p1 when p2 moved")
		if !strings.HasPrefix(we.Msg, "the review changed since version ") {
			t.Fatalf("--all p2 msg=%q, want CheckVersion", we.Msg)
		}

		// 2) Moved on page 1, clean on page 2 -> refused on page 2 by CheckVersion.
		callN.Store(0)
		_, ctl3 := newEmptyGitWorkspace(t, root, func(c *Config) {
			c.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
				if callN.Add(1) == 1 {
					return "a.go", nil
				}
				return "", nil
			}
		})
		p1, err = ctl3.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 1536, Page: 1})
		if err != nil || !strings.HasPrefix(p1.Text, "WITHDRAWN (") {
			t.Fatalf("--all p1 moved: err=%v first=%q", err, oneshotFirst(p1.Text))
		}
		_, err = ctl3.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 1536, Page: 2, Version: p1.Version})
		we = osl3RequireBadRequest(t, err, "--all p2 after moved p1 when p2 clean")
		if !strings.HasPrefix(we.Msg, "the review changed since version ") {
			t.Fatalf("--all p2 msg=%q, want CheckVersion", we.Msg)
		}
	})

	t.Run("small_room_head_spans_pages", func(t *testing.T) {
		const vroot = "/remote/osl3-tiny-room"
		var mode atomic.Int32 // 0: clean, 1: withdrawn, 2: not_checked
		w, ctl, _ := remoteOneshot(t, vroot, func(int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			cs, f := makeSyntheticRemoteCS(vroot)
			return cs, f, nil
		}, func(context.Context, *changeset.ChangeSet) (string, error) {
			switch mode.Load() {
			case 1:
				return "main.go", nil
			case 2:
				return "", errors.New("look failed")
			default:
				return "", nil
			}
		})
		fm := osl3SmallFrameMax(t)
		ctx := context.Background()
		mode.Store(0)
		cleanP1, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: fm, Page: 1})
		if err != nil {
			t.Fatalf("clean p1: %v", err)
		}

		for _, tc := range []struct {
			name string
			m    int32
			want string
		}{
			{"withdrawn", 1, oneshotHead(w, false)},
			{"not_checked", 2, oneshotHead(w, true)},
		} {
			mode.Store(tc.m)
			// Page 1 begins the head (truncated at room boundary because len(head) > 64).
			p1, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: fm, Page: 1})
			if err != nil {
				t.Fatalf("%s p1: %v", tc.name, err)
			}
			if !strings.HasPrefix(tc.want, p1.Text) || len(p1.Text) >= len(tc.want) {
				t.Fatalf("%s premise: expected head to span pages (p1=%q, want=%q)", tc.name, p1.Text, tc.want)
			}
			// Page 2 with no version -> refused with headed message.
			_, err = ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: fm, Page: 2})
			we := osl3RequireBadRequest(t, err, tc.name+" small-room p2 no ver")
			if we.Msg != osl3RefusalFor(2) {
				t.Fatalf("%s small-room p2 no ver msg=%q, want %q", tc.name, we.Msg, osl3RefusalFor(2))
			}
			// Page 2 with clean page 1's version -> refused by CheckVersion.
			_, err = ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: fm, Page: 2, Version: cleanP1.Version})
			we = osl3RequireBadRequest(t, err, tc.name+" small-room p2 clean ver")
			if !strings.HasPrefix(we.Msg, "the review changed since version ") {
				t.Fatalf("%s small-room p2 clean ver msg=%q", tc.name, we.Msg)
			}
			// Walking all pages with headed page 1's version reconstructs the full head intact.
			var full strings.Builder
			full.WriteString(p1.Text)
			for p := 2; p <= p1.Pages; p++ {
				v, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: fm, Page: p, Version: p1.Version})
				if err != nil {
					t.Fatalf("%s small-room p%d with p1 ver: %v", tc.name, p, err)
				}
				full.WriteString(v.Text)
			}
			if first := oneshotFirst(full.String()); first != tc.want {
				t.Fatalf("%s joined first line=%q, want %q", tc.name, first, tc.want)
			}
		}
	})

	t.Run("shown_pane_not_refused_and_rtext_cache_never_headed", func(t *testing.T) {
		base, wk := rtFiles(4)
		g := rtOpen(t, base, wk)
		// First hide the review tab and run a HEADED one-shot.
		g.w.Run(g.h, CmdReviewPane)
		g.frame()
		g.w.Run(g.h, CmdTabClose)
		g.frame()
		g.rest()
		g.settle(t)
		if g.w.reviewShown() {
			t.Fatal("premise: review tab must be hidden")
		}
		g.w.cfg.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
			return "f00.go", nil
		}
		ctl := NewControl(g.w, wire.NewHub(nil))
		fm := osl3SmallFrameMax(t)
		_, _, err := g.serve(t, func() error {
			v, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: fm, Page: 1})
			if err != nil {
				return err
			}
			if !strings.HasPrefix(v.Text, "WITHDRAWN (") {
				return fmt.Errorf("hidden one-shot p1=%q, want WITHDRAWN", v.Text)
			}
			if _, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: fm, Page: 2}); err == nil {
				return errors.New("hidden one-shot p2 no version unexpectedly succeeded")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		// One-shot must NOT have populated w.rtext.
		g.w.rtext.mu.Lock()
		cachedAfterOnce := g.w.rtext.done
		g.w.rtext.mu.Unlock()
		if cachedAfterOnce != nil {
			t.Fatalf("one-shot polluted w.rtext.done (headed=%v)", cachedAfterOnce.in.headed)
		}

		// Now show the review pane with a WITHDRAWN head on the pane itself:
		// page 2 with NO version must NOT be refused (useTab == true -> headed == false).
		g.w.Run(g.h, CmdReviewPane)
		g.frame()
		g.rest()
		g.settle(t)
		if !g.w.reviewShown() {
			t.Fatal("premise: review pane must be shown")
		}
		g.w.rv.moved = "f00.go"
		g.w.rv.textDirty = true
		g.frame()

		_, _, err = g.serve(t, func() error {
			p1, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: fm, Page: 1})
			if err != nil {
				return fmt.Errorf("shown p1: %w", err)
			}
			if !strings.HasPrefix(p1.Text, "WITHDRAWN (") {
				return fmt.Errorf("premise: shown pane p1=%q want WITHDRAWN", p1.Text)
			}
			p2, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: fm, Page: 2})
			if err != nil {
				return fmt.Errorf("shown pane p2 with no version refused: %w", err)
			}
			if p2.Version != p1.Version {
				return fmt.Errorf("shown pane p2 ver=%q != p1 ver=%q", p2.Version, p1.Version)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		g.w.rtext.mu.Lock()
		cachedAfterTab := g.w.rtext.done
		g.w.rtext.mu.Unlock()
		if cachedAfterTab == nil || cachedAfterTab.in.headed {
			t.Fatalf("w.rtext.done after shown pane: nil=%v headed=%v", cachedAfterTab == nil, cachedAfterTab != nil && cachedAfterTab.in.headed)
		}
	})
}

// Attack 2 (local & synthetic paths): every path where lookErr could falsely
// remain "the look did not finish" and emit NOT CHECKED, or where a real git
// look (no mock) runs on clean / changed / zero-change / unborn / torn /
// kept-coarse / off / baseGone / no-session loads.
func TestZZOsl3HeadRulePaths(t *testing.T) {
	t.Run("real_local_git_clean_then_write_during_load_then_clean", func(t *testing.T) {
		root, _ := makeGitNoFileRepo(t)
		w, ctl := newEmptyGitWorkspace(t, root, nil) // real reviewMoved, no mock!

		// 1. Unchanged tree -> plain review, NO head.
		v1, err := oneshotAsk(t, ctl)
		if err != nil {
			t.Fatalf("clean local ask: %v", err)
		}
		if first := oneshotFirst(v1.Text); strings.HasPrefix(first, "WITHDRAWN") || strings.HasPrefix(first, "NOT CHECKED") {
			t.Fatalf("clean local ask unexpectedly headed: %q", first)
		}

		// 2. Write a file right after changeset.Load reads the tree (before look runs).
		var wrote atomic.Bool
		wasHook := testHookTreeRead
		testHookTreeRead = func() {
			if wrote.CompareAndSwap(false, true) {
				writeFile(t, root, "a.go", "package main\n\nfunc A() int { return 999 }\n")
			}
		}
		t.Cleanup(func() { testHookTreeRead = wasHook })

		v2, err := oneshotAsk(t, ctl)
		if err != nil {
			t.Fatalf("write-during-load ask: %v", err)
		}
		if first := oneshotFirst(v2.Text); first != oneshotHead(w, false) {
			t.Fatalf("write-during-load first=%q, want %q", first, oneshotHead(w, false))
		}

		// 3. Same write-during-load on page 2 with no version -> refused!
		wrote.Store(false)
		testHookTreeRead = func() {
			if wrote.CompareAndSwap(false, true) {
				writeFile(t, root, "a.go", "package main\n\nfunc A() int { return 1000 }\n")
			}
		}
		_, err = ctl.Show(context.Background(), wire.ShowRequest{
			Kind: wire.ShowReview, AsText: true, FrameMax: osl3SmallFrameMax(t), Page: 2,
		})
		we := osl3RequireBadRequest(t, err, "real local git page 2 no ver after write during load")
		if we.Msg != osl3RefusalFor(2) {
			t.Fatalf("msg=%q, want %q", we.Msg, osl3RefusalFor(2))
		}

		// 4. Next ask without concurrent write -> fresh load + clean real look -> plain review!
		testHookTreeRead = nil
		v4, err := oneshotAsk(t, ctl)
		if err != nil {
			t.Fatalf("recovery local ask: %v", err)
		}
		if first := oneshotFirst(v4.Text); strings.HasPrefix(first, "WITHDRAWN") || strings.HasPrefix(first, "NOT CHECKED") {
			t.Fatalf("recovery local ask unexpectedly headed: %q", first)
		}
	})

	t.Run("zero_changes_repo_clean_and_new_file_during_load", func(t *testing.T) {
		gitIsolate(t)
		root := filepath.Join(t.TempDir(), "clean-ws")
		all := ScratchFiles("")
		all["a.go"] = "package main\n\nfunc A() int { return 1 }\n"
		if _, err := NewScratchWorkspace(root, all); err != nil {
			t.Fatal(err)
		}
		w, ctl := newEmptyGitWorkspace(t, root, nil) // real reviewMoved

		// Clean repo with 0 changes -> plain, NO head.
		v1, err := oneshotAsk(t, ctl)
		if err != nil {
			t.Fatalf("zero-change clean ask: %v", err)
		}
		if first := oneshotFirst(v1.Text); strings.HasPrefix(first, "WITHDRAWN") || strings.HasPrefix(first, "NOT CHECKED") {
			t.Fatalf("zero-change clean ask headed: %q", first)
		}

		// New untracked file created right after load reads tree -> WITHDRAWN on 0-item doc!
		var wrote atomic.Bool
		wasHook := testHookTreeRead
		testHookTreeRead = func() {
			if wrote.CompareAndSwap(false, true) {
				writeFile(t, root, "brand_new.txt", "appeared during load\n")
			}
		}
		t.Cleanup(func() { testHookTreeRead = wasHook })

		v2, err := oneshotAsk(t, ctl)
		if err != nil {
			t.Fatalf("zero-change write-during-load ask: %v", err)
		}
		if first := oneshotFirst(v2.Text); first != oneshotHead(w, false) {
			t.Fatalf("zero-change write-during-load first=%q, want %q\nfull:\n%s", first, oneshotHead(w, false), v2.Text)
		}
	})

	t.Run("unborn_repo_clean_no_false_not_checked", func(t *testing.T) {
		gitIsolate(t)
		root := t.TempDir()
		cmd := testgit.Command(root, "init", "-b", "main")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git init: %v\n%s", err, out)
		}
		if err := os.WriteFile(filepath.Join(root, "first.go"), []byte("package main\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, ctl := newEmptyGitWorkspace(t, root, nil) // real reviewMoved
		v, err := oneshotAsk(t, ctl)
		if err != nil {
			t.Fatalf("unborn repo ask: %v", err)
		}
		if first := oneshotFirst(v.Text); strings.HasPrefix(first, "WITHDRAWN") || strings.HasPrefix(first, "NOT CHECKED") {
			t.Fatalf("unborn repo false alarm head: %q", first)
		}
		if !strings.Contains(v.Text, "first.go") {
			t.Fatalf("unborn repo answer missing first.go:\n%s", v.Text)
		}
	})

	t.Run("torn_final_load_clean_look_not_headed", func(t *testing.T) {
		const vroot = "/remote/osl3-torn-clean"
		var looks atomic.Int32
		_, ctl, loads := remoteOneshot(t, vroot, func(int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			cs, f := makeSyntheticRemoteCS(vroot)
			cs.Torn = true
			return cs, f, nil
		}, func(context.Context, *changeset.ChangeSet) (string, error) {
			looks.Add(1)
			return "", nil
		})
		v, err := oneshotAsk(t, ctl)
		if err != nil {
			t.Fatalf("torn clean ask: %v", err)
		}
		if loads.Load() != 1 || looks.Load() != 1 {
			t.Fatalf("loads=%d looks=%d, want 1 and 1", loads.Load(), looks.Load())
		}
		if first := oneshotFirst(v.Text); strings.HasPrefix(first, "WITHDRAWN") || strings.HasPrefix(first, "NOT CHECKED") {
			t.Fatalf("torn final load with clean look got false head: %q", first)
		}
	})

	t.Run("coarse_ladder_ends_clean_look_not_headed", func(t *testing.T) {
		const vroot = "/remote/osl3-coarse-clean"
		var looks atomic.Int32
		_, ctl, loads := remoteOneshot(t, vroot, func(int32) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			cs, f := coarseRemoteCS(vroot)
			return cs, f, nil
		}, func(context.Context, *changeset.ChangeSet) (string, error) {
			looks.Add(1)
			return "", nil
		})
		v, err := oneshotAsk(t, ctl)
		if err != nil {
			t.Fatalf("coarse clean ask: %v", err)
		}
		if loads.Load() != coarseTries+1 || looks.Load() != 1 {
			t.Fatalf("loads=%d looks=%d, want %d and 1", loads.Load(), looks.Load(), coarseTries+1)
		}
		if first := oneshotFirst(v.Text); strings.HasPrefix(first, "WITHDRAWN") || strings.HasPrefix(first, "NOT CHECKED") {
			t.Fatalf("coarse ladder that ended clean got false head: %q", first)
		}
	})

	t.Run("no_base_off_and_base_gone_and_nil_session", func(t *testing.T) {
		// 1. NoBase != "" (rv.off != "") -> "Review unavailable: ..." with 0 looks, no head.
		root, _ := makeGitNoFileRepo(t)
		var looks atomic.Int32
		_, ctlOff := newEmptyGitWorkspace(t, root, func(c *Config) {
			c.AutoBase = false
			c.NoBase = "not a git repo"
			c.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
				looks.Add(1)
				return "a.go", nil
			}
		})
		vOff, err := oneshotAsk(t, ctlOff)
		if err != nil {
			t.Fatalf("NoBase ask: %v", err)
		}
		if looks.Load() != 0 || !strings.HasPrefix(vOff.Text, "Review unavailable: ") {
			t.Fatalf("NoBase: looks=%d text=%q", looks.Load(), vOff.Text)
		}

		// 2. Deleted/missing explicit base commit (res.baseGone != "") -> fixed line, 0 looks, no head.
		const bogusBase = "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
		_, ctlGone := newEmptyGitWorkspace(t, root, func(c *Config) {
			c.AutoBase = false
			c.Base = bogusBase
			c.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
				looks.Add(1)
				return "a.go", nil
			}
		})
		vGone, err := oneshotAsk(t, ctlGone)
		if err != nil {
			t.Fatalf("baseGone ask: %v", err)
		}
		if looks.Load() != 0 || !strings.HasPrefix(vGone.Text, "Base commit "+claim.ShortID(bogusBase)+" is gone") {
			t.Fatalf("baseGone: looks=%d text=%q", looks.Load(), vGone.Text)
		}

		// 3. finishOnceResult with res.sess == nil and non-empty head -> reviewEmpty, headed=false.
		w, _ := newEmptyGitWorkspace(t, root, nil)
		b, err := w.finishOnceResult(context.Background(), &rvResult{}, reviewLoadSpec{}, 4096, claim.NotCheckedReload("ctrl-alt-L"))
		if err != nil {
			t.Fatalf("finishOnceResult(nil sess): %v", err)
		}
		if b.in.headed || b.pageText(1) != reviewEmpty {
			t.Fatalf("nil sess: headed=%v text=%q, want false and %q", b.in.headed, b.pageText(1), reviewEmpty)
		}
	})
}

// Attack 5: Real wire.Serve/wire.Client with small MaxFrame, SetFrameLive(false)
// hiding an open review pane, and custom host keymap (Config.Keys) with capture
// flipping across pages and unbound CmdReviewReload.
func TestZZOsl3WireHiddenFrameAndHostKeymap(t *testing.T) {
	t.Run("real_wire_stream_and_kgz_all_pattern", func(t *testing.T) {
		root := rt3Repo(t)
		var mode atomic.Int32 // 0: clean, 1: moved, 2: error
		w, ctl := newEmptyGitWorkspace(t, root, func(c *Config) {
			c.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
				switch mode.Load() {
				case 1:
					return "a.go", nil
				case 2:
					return "", errors.New("wire look error")
				default:
					return "", nil
				}
			}
		})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		c1, c2 := net.Pipe()
		srvDone := make(chan error, 1)
		go func() {
			srvDone <- wire.Serve(ctx, c2, ctl, wire.Options{Peer: "ed", MaxFrame: 1536})
		}()
		cl, err := wire.NewClient(ctx, c1, wire.Options{Peer: "kgz", MaxFrame: 1536})
		if err != nil {
			t.Fatalf("wire.NewClient: %v", err)
		}
		t.Cleanup(func() {
			cl.Close()
			cancel()
			<-srvDone
		})

		// Clean page 1 over wire.
		mode.Store(0)
		p1, err := cl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 1})
		if err != nil || p1.Pages < 2 {
			t.Fatalf("wire clean p1: err=%v pages=%d", err, p1.Pages)
		}
		// Moved on page 2 with p1.Version -> wire returns ErrBadRequest (CheckVersion).
		mode.Store(1)
		_, err = cl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 2, Version: p1.Version})
		if !errors.Is(err, wire.ErrBadRequest) {
			t.Fatalf("wire p2 with clean ver when moved: err=%v, want ErrBadRequest", err)
		}
		// Error on page 2 with no version -> wire returns ErrBadRequest with headed refusal.
		mode.Store(2)
		_, err = cl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 2})
		we := osl3RequireBadRequest(t, err, "wire p2 no ver when errored")
		if we.Msg != osl3RefusalFor(2) {
			t.Fatalf("wire p2 no ver msg=%q, want %q", we.Msg, osl3RefusalFor(2))
		}
		// Page 1 when errored -> NOT CHECKED over the wire.
		ep1, err := cl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: 1})
		if err != nil || oneshotFirst(ep1.Text) != oneshotHead(w, true) {
			t.Fatalf("wire errored p1: err=%v first=%q", err, oneshotFirst(ep1.Text))
		}
	})

	t.Run("frame_live_false_uses_oneshot_even_when_review_tab_is_shown", func(t *testing.T) {
		base, wk := rtFiles(4)
		g := rtOpen(t, base, wk)
		g.w.Run(g.h, CmdReviewPane)
		g.frame()
		g.rest()
		g.settle(t)
		if !g.w.HasFile() || !g.w.reviewShown() {
			t.Fatal("premise: file open and review tab shown")
		}

		var looks atomic.Int32
		g.w.cfg.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
			looks.Add(1)
			return "f00.go", nil
		}
		ctl := NewControl(g.w, wire.NewHub(nil))
		fm := osl3SmallFrameMax(t)

		// Host hides the view -> canFrame() == false -> serveReviewText takes reviewTextOnce!
		g.w.SetFrameLive(false)
		p1, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: fm, Page: 1})
		if err != nil {
			t.Fatalf("SetFrameLive(false) p1: %v", err)
		}
		if looks.Load() != 1 || !strings.HasPrefix(p1.Text, "WITHDRAWN (") {
			t.Fatalf("SetFrameLive(false) p1: looks=%d text=%q", looks.Load(), p1.Text)
		}
		_, err = ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: fm, Page: 2})
		we := osl3RequireBadRequest(t, err, "SetFrameLive(false) p2 no ver")
		if we.Msg != osl3RefusalFor(2) {
			t.Fatalf("SetFrameLive(false) p2 msg=%q, want %q", we.Msg, osl3RefusalFor(2))
		}

		// Host shows the view again -> back to live tab (reviewPages), p2 no version succeeds!
		g.w.SetFrameLive(true)
		looksBefore := looks.Load()
		_, _, err = g.serve(t, func() error {
			_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: fm, Page: 2})
			return err
		})
		if err != nil {
			t.Fatalf("SetFrameLive(true) restored p2 no ver: %v", err)
		}
		if looks.Load() != looksBefore {
			t.Fatalf("restored live tab unexpectedly called one-shot look (%d -> %d)", looksBefore, looks.Load())
		}
	})

	t.Run("custom_host_keymap_capture_flip_and_unbound_reload", func(t *testing.T) {
		root := rt3Repo(t)
		customKey, ok := ParseKey("ctrl-alt-shift-R")
		if !ok {
			t.Fatal("ParseKey failed")
		}
		km, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{
			CmdReviewReload: {customKey},
		}, nil)
		if err != nil {
			t.Fatalf("HostKeymap custom: %v", err)
		}
		w, ctl := newEmptyGitWorkspace(t, root, func(c *Config) {
			c.Keys = &km
			c.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
				return "a.go", nil
			}
		})
		ctx := context.Background()

		// Capture off -> host keymap's key ("ctrl-alt-shift-R").
		w.SetCapture(false)
		p1, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 1536, Page: 1})
		if err != nil {
			t.Fatalf("host key p1: %v", err)
		}
		wantHost := claim.WithdrawnReload(KeyString(customKey))
		if oneshotFirst(p1.Text) != wantHost {
			t.Fatalf("capture=false first=%q, want %q", oneshotFirst(p1.Text), wantHost)
		}

		// Flip capture on -> standalone keymap ("ctrl-alt-L"): page 2 with capture-off p1's version MUST be refused!
		w.SetCapture(true)
		_, err = ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 1536, Page: 2, Version: p1.Version})
		we := osl3RequireBadRequest(t, err, "p2 after capture flip changed head key")
		if !strings.HasPrefix(we.Msg, "the review changed since version ") {
			t.Fatalf("p2 after capture flip msg=%q, want CheckVersion", we.Msg)
		}
		p1Cap, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, FrameMax: 1536, Page: 1})
		if err != nil {
			t.Fatalf("capture=true p1: %v", err)
		}
		wantStandalone := claim.WithdrawnReload("ctrl-alt-L")
		if oneshotFirst(p1Cap.Text) != wantStandalone {
			t.Fatalf("capture=true first=%q, want %q", oneshotFirst(p1Cap.Text), wantStandalone)
		}

		// Unbound CmdReviewReload -> falls back to command ID ("review.reload").
		kmUnbound, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{
			CmdReviewReload: nil,
		}, nil)
		if err != nil {
			t.Fatalf("HostKeymap unbound: %v", err)
		}
		_, ctlUnbound := newEmptyGitWorkspace(t, root, func(c *Config) {
			c.Keys = &kmUnbound
			c.ReviewMoved = func(context.Context, *changeset.ChangeSet) (string, error) {
				return "", errors.New("boom")
			}
		})
		vUnb, err := oneshotAsk(t, ctlUnbound)
		if err != nil {
			t.Fatalf("unbound ask: %v", err)
		}
		wantUnb := claim.NotCheckedReload(CmdReviewReload)
		if oneshotFirst(vUnb.Text) != wantUnb {
			t.Fatalf("unbound first=%q, want %q", oneshotFirst(vUnb.Text), wantUnb)
		}
	})
}
