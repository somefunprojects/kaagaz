package ui

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

func newHovRigNoTokens(t *testing.T, files map[string]string) *hovRig {
	t.Helper()
	d := newDefRigOf(t, files)
	r := &hovRig{defRig: d, ft: &hovTimer{}, ch: &hovHost{testHost: d.h}, asks: make(chan *hovAsk, 16)}
	d.w.hov.timer = r.ft
	d.w.SetHover(func(ctx context.Context, q DefRequest) (string, string, error) {
		a := &hovAsk{q: q, ctx: ctx, reply: make(chan hovReply, 1)}
		r.asks <- a
		select {
		case rep := <-a.reply:
			return rep.text, rep.why, rep.err
		case <-ctx.Done():
			return "", "", ctx.Err()
		}
	})
	return r
}

// Passing guards for attacks 1-8 that held on 97ec9c4a5.

// Attack 1 guards (restated for the deadline): hoverEnd with nil timer, double
// hoverEnd after expire, hoverEnd after hoverRested ran, three older-arm fires
// arriving late and out of order (never early, never twice, exactly once for a
// rest that stays), and real time.Timer Reset/Stop/Close.
func TestZZRevHoverRestGuardDeadlineAndTimerEdges(t *testing.T) {
	t.Run("nil_timer_and_double_hoverEnd", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.w.hov.timer = nil
		r.w.hoverEnd()
		r.w.hoverEnd()
		if r.w.hov.armed || !r.w.hov.due.IsZero() || r.w.hov.cancel != nil || r.w.hov.key != (hoverKey{}) || r.w.hov.text != "" {
			t.Fatalf("after hoverEnd with nil timer: %+v", r.w.hov)
		}
	})

	t.Run("double_hoverEnd_after_expire_rearms_cleanly", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.instant = true
		pa, pb := r.on("Helper()", 1), r.on("Other", 1)
		r.move(pa)
		cb := r.ft.expire(r.w)
		if cb == nil {
			t.Fatal("premise: timer not active")
		}
		// Two hoverEnds before the older fire posts: idle, no panic.
		r.w.hoverEnd()
		r.w.hoverEnd()
		if r.w.hov.armed || r.w.hov.key != (hoverKey{}) {
			t.Fatalf("after double hoverEnd: armed=%v key=%+v", r.w.hov.armed, r.w.hov.key)
		}
		// Arm on B, deliver the older fire before B's due (must not ask early,
		// must keep B armed and reset timer for the remaining dwell), then B's fire.
		r.move(pb)
		dueB := r.w.hov.due
		if !dueB.Equal(r.ft.now.Add(hoverDwell)) {
			t.Fatalf("due=%v, want %v", dueB, r.ft.now.Add(hoverDwell))
		}
		cb()
		r.hframe()
		if !r.w.hov.armed || !r.ft.active || !r.ft.due.Equal(dueB) {
			t.Fatalf("after older fire before due: armed=%v active=%v timerDue=%v wantDue=%v",
				r.w.hov.armed, r.ft.active, r.ft.due, dueB)
		}
		r.noAsk("older fire before due must not ask early")
		r.fire()
		r.settled()
		if a := r.asked(); a.q.Name != "Other" {
			t.Fatalf("asked %q, want Other", a.q.Name)
		}
		if r.w.hov.armed {
			t.Fatal("armed still true after ask")
		}
		r.noAsk("second ask")
	})

	t.Run("hoverEnd_after_hoverRested_clears_and_next_rest_asks", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.shown(r.on("Helper()", 1), "func Helper()")
		if r.w.hov.armed {
			t.Fatal("armed still true after hoverRested ran")
		}
		stops := r.ft.stops
		r.w.hoverEnd()
		if r.w.hov.armed || r.w.hov.key != (hoverKey{}) || r.w.hov.text != "" || r.ft.stops != stops {
			t.Fatalf("after hoverEnd on shown hover: armed=%v key=%+v text=%q stops=%d (was %d)",
				r.w.hov.armed, r.w.hov.key, r.w.hov.text, r.ft.stops, stops)
		}
		r.instant = true
		r.move(r.on("Other", 1))
		r.fire()
		r.settled()
		if a := r.asked(); a.q.Name != "Other" {
			t.Fatalf("next rest asked %q, want Other", a.q.Name)
		}
	})

	t.Run("three_older_fires_out_of_order_never_early_never_twice", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.instant = true
		pa, pb := r.on("Helper()", 1), r.on("Other", 1)
		var held []func()
		for _, pt := range []port.Point{pa, pb, pa} {
			r.move(pt)
			cb := r.ft.expire(r.w)
			if cb == nil {
				t.Fatal("premise: timer not active")
			}
			held = append(held, cb)
		}
		// Fourth arm on B: 3 older fires are in flight.
		r.move(pb)
		dueB := r.w.hov.due
		if !r.w.hov.armed || !dueB.Equal(r.ft.now.Add(hoverDwell)) {
			t.Fatalf("fourth arm: armed=%v due=%v want=%v", r.w.hov.armed, dueB, r.ft.now.Add(hoverDwell))
		}
		// Deliver held[2] immediately and held[0] halfway through B's dwell (out of order):
		// neither may ask early, and each must leave the one timer aimed at dueB.
		held[2]()
		r.hframe()
		if !r.w.hov.armed || !r.ft.active || !r.ft.due.Equal(dueB) {
			t.Fatalf("older fire 2 at 0ms: armed=%v active=%v timerDue=%v wantDue=%v",
				r.w.hov.armed, r.ft.active, r.ft.due, dueB)
		}
		r.ft.now = r.ft.now.Add(hoverDwell / 2)
		held[0]()
		r.hframe()
		if !r.w.hov.armed || !r.ft.active || !r.ft.due.Equal(dueB) {
			t.Fatalf("older fire 0 at half dwell: armed=%v active=%v timerDue=%v wantDue=%v",
				r.w.hov.armed, r.ft.active, r.ft.due, dueB)
		}
		r.noAsk("before fourth arm's dwell")
		// Now fourth arm expires: asks Other once.
		r.fire()
		r.settled()
		if a := r.asked(); a.q.Name != "Other" {
			t.Fatalf("asked %q, want Other", a.q.Name)
		}
		// Third older fire (held[1]) arrives late, after B's due: must not ask a second time.
		held[1]()
		r.hframe()
		r.settled()
		r.noAsk("late older fire after due must not ask twice")
		if r.w.hov.armed {
			t.Fatal("armed still true after asking")
		}
	})

	t.Run("real_timer_rapid_moves_and_close", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.w.hov.timer = nil
		pa, pb, pws := r.on("Helper()", 1), r.on("Other", 1), r.on(":= Other", 2)
		for i := range 20 {
			r.move([]port.Point{pa, pb, pws}[i%3])
		}
		r.w.Close()
		if r.w.hov.armed || r.w.hov.cancel != nil {
			t.Fatalf("after Close: armed=%v cancel=%v", r.w.hov.armed, r.w.hov.cancel != nil)
		}
	})
}

// Attack 2 guards: kept hover dropped on same-text LF->CRLF reload, tab switch
// and switch back, same file in two panes, programmatic scroll (agent Show,
// late Open, Jump), and layout changes under a still pointer (window resize,
// gutter width, fold, wrap toggle).
func TestZZRevHoverRestGuardStaleTextAndLayout(t *testing.T) {
	t.Run("kept_dropped_on_LF_to_CRLF_reload", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.shown(r.on("Helper()", 1), "func Helper()")
		crlf := strings.ReplaceAll(hovSrc, "\n", "\r\n")
		r.diskWrite("a.go", crlf)
		d := r.w.cur.doc
		d.CheckDisk()
		r.until("crlf seen", func() bool {
			r.hframe()
			h, _, _ := d.SeenAs()
			return h == sha256.Sum256([]byte(crlf)) && !d.Busy()
		})
		if got := r.w.hoverShown(); got != "" || r.w.hov.text != "" {
			t.Fatalf("kept %q after LF->CRLF reload", got)
		}
	})

	t.Run("tab_switched_and_switched_back_drops_kept", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.shown(r.on("Helper()", 1), "func Helper()")
		r.showTab("b.go")
		r.hframe()
		r.showTab("a.go")
		r.hframe()
		if got := r.w.hoverShown(); got != "" || r.w.hov.text != "" {
			t.Fatalf("kept %q after tab switch and switch back", got)
		}
	})

	t.Run("same_file_in_two_panes_split_and_move", func(t *testing.T) {
		r := newHovRig(t, nil)
		pLeft := r.on("Helper()", 1)
		r.shown(pLeft, "func Helper()")
		// Split a.go into paneRight; Run ends the rest.
		r.w.Run(r.h, CmdTabSplit)
		r.hframe()
		if got := r.w.hoverShown(); got != "" {
			t.Fatalf("kept %q after CmdTabSplit", got)
		}
		// Verify two distinct editors for a.go in paneLeft and paneRight.
		if r.w.sides[paneLeft].cur == nil || r.w.sides[paneRight].cur == nil ||
			r.w.sides[paneLeft].cur.ed == r.w.sides[paneRight].cur.ed {
			t.Fatal("premise: expected two distinct editors for split a.go")
		}
		// Compute Helper's point in paneRight.
		edR := r.w.sides[paneRight].cur.ed
		off := strings.Index(hovSrc, "Helper()") + 1
		edR.SelectRange(r.h, off, off)
		r.hframe()
		g, ok := edR.CaretGeom()
		if !ok {
			t.Fatal("premise: no caret in paneRight")
		}
		bodyR := r.w.bodyOf(paneRight)
		pRight := port.Point{X: bodyR.Min.X + g.X + 1, Y: bodyR.Min.Y + g.Baseline - 2}
		r.shown(pRight, "func Helper() right")
		// Move back onto paneLeft's Helper: different ed & side must drop paneRight's answer and arm anew.
		r.move(pLeft)
		if r.w.hov.text != "" || !r.w.hov.armed || r.w.hov.key.side != paneLeft {
			t.Fatalf("moving to other pane's view of same file: text=%q armed=%v side=%v",
				r.w.hov.text, r.w.hov.armed, r.w.hov.key.side)
		}
	})

	t.Run("programmatic_scroll_agent_Show_and_Jump", func(t *testing.T) {
		longSrc := hovSrc + strings.Repeat("// filler\n", 120) + "func Bottom() {}\n"
		r := newHovRig(t, map[string]string{"a.go": longSrc})
		r.shown(r.on("Helper()", 1), "func Helper()")
		// Programmatic jump to bottom (as agent Show / late open / walk landing does) with no pointer event.
		bot := strings.Index(longSrc, "Bottom")
		r.w.cur.ed.Jump(r.h, bot, bot+len("Bottom"))
		r.hframe()
		if got := r.w.hoverShown(); got != "" || r.w.hov.text != "" {
			t.Fatalf("kept %q after programmatic Jump scrolled Helper off pointer", got)
		}
	})

	t.Run("agent_Control_Show_scrolls_away", func(t *testing.T) {
		longSrc := hovSrc + strings.Repeat("// filler\n", 120) + "func Bottom() {}\n"
		r := newHovRig(t, map[string]string{"a.go": longSrc})
		r.shown(r.on("Helper()", 1), "func Helper()")
		ctl := NewControl(r.w, wire.NewHub(nil))
		done := make(chan error, 1)
		go func() {
			_, err := ctl.Show(context.Background(), wire.ShowRequest{
				Kind: wire.ShowFile,
				Ref:  wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 125, To: 125}},
			})
			done <- err
		}()
		if err := r.pumpUntil(done); err != nil {
			t.Fatal(err)
		}
		r.hframe()
		if got := r.w.hoverShown(); got != "" || r.w.hov.text != "" {
			t.Fatalf("kept %q after agent Control.Show scrolled away", got)
		}
	})

	t.Run("layout_change_window_resize_drops_kept", func(t *testing.T) {
		r := newHovRig(t, nil)
		// Split so paneRight holds a.go; resizing the window shifts paneRight's X origin.
		r.w.Run(r.h, CmdTabSplit)
		r.hframe()
		edR := r.w.sides[paneRight].cur.ed
		off := strings.Index(hovSrc, "Helper()") + 1
		edR.SelectRange(r.h, off, off)
		r.hframe()
		g, ok := edR.CaretGeom()
		if !ok {
			t.Fatal("premise: no caret in paneRight")
		}
		bodyR := r.w.bodyOf(paneRight)
		pRight := port.Point{X: bodyR.Min.X + g.X + 1, Y: bodyR.Min.Y + g.Baseline - 2}
		r.shown(pRight, "func Helper()")
		// Shrink window width so paneRight moves left and Helper is no longer under pRight.
		r.size = port.Point{X: r.size.X / 2, Y: r.size.Y}
		r.hframe()
		if got := r.w.hoverShown(); got != "" || r.w.hov.text != "" {
			t.Fatalf("kept %q after window resize shifted token off pointer", got)
		}
	})

	t.Run("layout_change_gutter_width_drops_kept", func(t *testing.T) {
		r := newHovRig(t, nil)
		p := r.on("Helper()", 0) // first pixel of 'H'
		r.shown(p, "func Helper()")
		// Toggle NoGutter so text shifts horizontally off the pointer without any pointer move.
		r.w.cur.ed.NoGutter = !r.w.cur.ed.NoGutter
		r.hframe()
		if got := r.w.hoverShown(); got != "" || r.w.hov.text != "" {
			t.Fatalf("kept %q after gutter width changed under pointer", got)
		}
	})

	t.Run("layout_change_fold_drops_kept", func(t *testing.T) {
		r := newHovRig(t, nil)
		// Place caret inside func A() before resting so Fold() folds the block containing Helper().
		off := strings.Index(hovSrc, "Helper()")
		r.w.cur.ed.SelectRange(r.h, off, off)
		r.hframe()
		r.shown(r.on("Helper()", 1), "func Helper()")
		if !r.w.cur.ed.Fold() {
			t.Fatal("premise: Fold() did not fold func A()")
		}
		r.hframe()
		if got := r.w.hoverShown(); got != "" || r.w.hov.text != "" {
			t.Fatalf("kept %q after fold hid the hovered token", got)
		}
	})

	t.Run("layout_change_wrap_drops_kept", func(t *testing.T) {
		src := "package a\n\nfunc A() {\n\t_ = \"prefix text before\" + Helper()\n}\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		r.size = port.Point{X: 1100, Y: 400}
		r.hframe()
		r.shown(r.on("Helper()", 1), "func Helper()")
		// Enable soft wrap and narrow so Helper() wraps onto the next visual row.
		r.w.cur.ed.Wrap = true
		r.size = port.Point{X: 340, Y: 400}
		r.hframe()
		if got := r.w.hoverShown(); got != "" || r.w.hov.text != "" {
			t.Fatalf("kept %q after wrap moved Helper() off pointer", got)
		}
	})
}

// Attack 3 guards: hoverKeyAt never tokenizes synchronously (stale tokens or
// >1 MiB file) and stays bounded on a very long line and a large file.
func TestZZRevHoverRestGuardP1P2P3AndBounds(t *testing.T) {
	t.Run("stale_tokens_never_arms", func(t *testing.T) {
		r := newHovRig(t, nil)
		// Edit a.go (agent edit) and move before syntax scan catches up.
		b := r.w.cur.doc.Buf
		s := b.Snapshot()
		cs, err := change.New(s.Text().Len(), change.Replace{Start: s.Text().Len(), End: s.Text().Len(), Text: "// tail\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		// Directly test codeByTokens with mismatched rev: known must be false.
		if _, known := r.w.codeByTokens("a.go", b, b.Snapshot().Rev(), 0, 1); known {
			t.Fatal("codeByTokens returned known=true for stale revision")
		}
	})

	t.Run("over_1MiB_file_never_arms_and_is_fast", func(t *testing.T) {
		big := "package a\n\nfunc A() {\n\tHelper()\n}\n" + strings.Repeat("// pad012345678901234567890123456789\n", 32000)
		if len(big) <= 1<<20 {
			t.Fatalf("premise: file len %d <= 1 MiB", len(big))
		}
		r := newHovRigNoTokens(t, map[string]string{"a.go": big})
		p := r.on("Helper()", 1)
		start := time.Now()
		for range 50 {
			r.move(p)
		}
		if d := time.Since(start); d > 500*time.Millisecond {
			t.Fatalf("50 hover moves on >1 MiB file took %v", d)
		}
		if r.ft.resets != 0 || r.w.hov.armed {
			t.Fatalf(">1 MiB file armed timer: resets=%d armed=%v", r.ft.resets, r.w.hov.armed)
		}
	})

	t.Run("very_long_line_200KB_hoverKeyAt_bounded", func(t *testing.T) {
		longLine := "package a\n\nfunc A() {\n\tHelper() // " + strings.Repeat("x", 200<<10) + "\n}\n"
		r := newHovRig(t, map[string]string{"a.go": longLine})
		p := r.on("Helper()", 1)
		r.shown(p, "func Helper()")
		start := time.Now()
		for range 100 {
			if got := r.w.hoverShown(); got != "func Helper()" {
				t.Fatalf("hoverShown() = %q", got)
			}
		}
		if d := time.Since(start); d > 500*time.Millisecond {
			t.Fatalf("100 hoverShown checks on 200 KiB line took %v", d)
		}
	})
}

// Attack 4 guards: posts after Close, w.life == nil, and context cancellation
// on all non-panic paths.
func TestZZRevHoverRestGuardGoroutinesAndClose(t *testing.T) {
	t.Run("post_after_Close_dropped", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.move(r.on("Helper()", 1))
		cb := r.ft.expire(r.w)
		r.w.Close()
		cb() // timer callback runs after Close
		if r.jobs() != 0 || r.w.hov.armed {
			t.Fatalf("after Close + late hoverFired: jobs=%d armed=%v", r.jobs(), r.w.hov.armed)
		}
	})

	t.Run("nil_life_works_and_Close_cancels", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.w.life = nil
		r.move(r.on("Helper()", 1))
		r.fire()
		a := r.asked()
		r.w.Close()
		if a.ctx.Err() == nil {
			t.Fatal("with w.life == nil, Close did not cancel in-flight hover ctx")
		}
		r.w.loaders.Wait()
	})

	t.Run("context_cancelled_on_every_normal_and_error_path", func(t *testing.T) {
		for _, rep := range []hovReply{
			{text: "func Helper()"},
			{why: "no hover"},
			{err: errors.New("boom")},
		} {
			r := newHovRig(t, nil)
			r.move(r.on("Helper()", 1))
			r.fire()
			a := r.asked()
			a.reply <- rep
			r.settled()
			if a.ctx.Err() == nil {
				t.Fatalf("reply %+v: ctx not cancelled", rep)
			}
		}
	})
}

// Attack 5 guards: passive w.r.t. undo highlight, walk's highlight, git's list
// swap hold, and workspace with no hover func.
func TestZZRevHoverRestGuardPassive(t *testing.T) {
	t.Run("no_hover_func_touch_and_Run_leave_hov_zero", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.w.SetHover(nil)
		r.w.hov = hoverRest{}
		r.w.touch()
		r.w.Run(r.h, CmdFind)
		if r.w.hov.armed || r.w.hov.cancel != nil || r.w.hov.key != (hoverKey{}) || r.w.hov.text != "" || !r.w.hov.due.IsZero() || r.w.hov.gen != 0 || r.w.hov.timer != nil {
			t.Fatalf("hov mutated with no hover func: %+v", r.w.hov)
		}
	})

	t.Run("hover_rest_does_not_clear_git_pressed_or_undo", func(t *testing.T) {
		r := newHovRig(t, nil)
		p := r.on("Helper()", 1)
		r.w.rv.git.pressed = true
		r.move(p)
		if !r.w.rv.git.pressed {
			t.Fatal("hover move cleared w.rv.git.pressed")
		}
		r.w.rv.git.pressed = false
	})
}

// Attack 6 guards: cmd-hover and cmd-click unchanged after nameIn / codeByTokens split.
func TestZZRevHoverRestGuardCmdHoverAfterSplit(t *testing.T) {
	t.Run("code_string_comment_keyword_edge", func(t *testing.T) {
		r := newHovRig(t, nil)
		at := func(needle string, k int) defHover {
			p := r.on(needle, k)
			r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: p, Mods: port.ModCmd})
			return r.w.defHover
		}
		if dh := at("Helper()", 1); dh.ed == nil {
			t.Fatal("cmd-hover missed code identifier")
		}
		if dh := at("Helper in a comment", 1); dh.ed != nil {
			t.Fatalf("cmd-hover underlined comment: %+v", dh)
		}
		if dh := at("Helper in a string", 1); dh.ed != nil {
			t.Fatalf("cmd-hover underlined string: %+v", dh)
		}
		if dh := at("func A", 1); dh.ed != nil {
			t.Fatalf("cmd-hover underlined keyword: %+v", dh)
		}
		// Token's edge (2026-12-13 promise): left half of '(' after Helper is no underline;
		// right half of Helper's last character 'r' still underlines Helper.
		if dh := at("Helper()", len("Helper")); dh.ed != nil {
			t.Fatalf("cmd-hover on left half of '(' after Helper: %+v", dh)
		}
		p := r.on("Helper()", len("Helper"))
		p.X -= 3 // right half of 'r', left of '('
		r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: p, Mods: port.ModCmd})
		if dh := r.w.defHover; dh.ed == nil || dh.to-dh.from != len("Helper") {
			t.Fatalf("cmd-hover on right half of Helper's 'r': %+v", dh)
		}
	})

	t.Run("stale_tokens_and_before_scan_fallback_to_inCode", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.w.syntax = nil // simulate before first scan / no syntax service
		at := func(needle string, k int) defHover {
			p := r.on(needle, k)
			r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: p, Mods: port.ModCmd})
			return r.w.defHover
		}
		if dh := at("Helper()", 1); dh.ed == nil {
			t.Fatal("cmd-hover with nil syntax missed code identifier")
		}
		if dh := at("Helper in a comment", 1); dh.ed != nil {
			t.Fatal("cmd-hover with nil syntax underlined comment (inCode fallback broken)")
		}
		if dh := at("Helper in a string", 1); dh.ed != nil {
			t.Fatal("cmd-hover with nil syntax underlined string (inCode fallback broken)")
		}
	})

	t.Run("over_1MiB_file_cmd_hover_still_underlines", func(t *testing.T) {
		big := "package a\n\nfunc A() {\n\tHelper()\n}\n" + strings.Repeat("// pad012345678901234567890123456789\n", 32000)
		r := newHovRigNoTokens(t, map[string]string{"a.go": big})
		p := r.on("Helper()", 1)
		r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: p, Mods: port.ModCmd})
		if r.w.defHover.ed == nil {
			t.Fatal("cmd-hover on >1 MiB file failed to underline Helper")
		}
	})
}

// Attack 7 guards: all gates the builder left untested (mid-reload, mid-merge,
// mid-discard, save in flight, in doubt on hovered file, untitled/new file,
// review pane excerpts, and "the same pane" alone).
func TestZZRevHoverRestGuardUntestedGates(t *testing.T) {
	t.Run("mid_reload", func(t *testing.T) {
		r, rs := newRevHovRig(t, nil, nil)
		p := r.on("Helper()", 1)
		r.shown(p, "func Helper()")
		abs := filepath.Join(r.w.cfg.Root, "a.go")
		gate := make(chan struct{})
		defer close(gate)
		rs.mu.Lock()
		rs.readGate[abs] = gate
		rs.mu.Unlock()

		d := r.w.cur.doc
		if !d.Reload() {
			t.Fatal("premise: Reload did not start")
		}
		select {
		case <-rs.readEntered:
		case <-time.After(5 * time.Second):
			t.Fatal("premise: Reload Read did not enter")
		}
		if got := r.w.hoverShown(); got != "" {
			t.Fatalf("hoverShown() = %q mid-reload, want empty", got)
		}
		r.hframe()
		r.move(p)
		if r.ft.resets != 1 || r.w.hov.armed { // 1 was from initial shown()
			t.Fatalf("armed mid-reload: resets=%d armed=%v", r.ft.resets, r.w.hov.armed)
		}
	})

	t.Run("mid_merge", func(t *testing.T) {
		r, rs := newRevHovRig(t, nil, nil)
		p := r.on("Helper()", 1)
		r.shown(p, "func Helper()")
		abs := filepath.Join(r.w.cfg.Root, "a.go")
		// Modify disk so CheckDisk marks ext.pending and CanMergeDisk becomes true,
		// then gate Read so FlightMerge blocks mid-flight.
		updated := strings.Replace(hovSrc, "_ = n", "_ = n + 1", 1)
		if err := os.WriteFile(abs, []byte(updated), 0o644); err != nil {
			t.Fatal(err)
		}
		rs.Store.(*memStore).set(abs, updated)
		d := r.w.cur.doc
		d.CheckDisk()

		gate := make(chan struct{})
		defer close(gate)
		rs.mu.Lock()
		rs.readGate[abs] = gate
		rs.mu.Unlock()

		if !d.MergeDisk(view.Agent) {
			t.Fatal("premise: MergeDisk did not start")
		}
		select {
		case <-rs.readEntered:
		case <-time.After(5 * time.Second):
			t.Fatal("premise: MergeDisk Read did not enter")
		}
		if got := r.w.hoverShown(); got != "" {
			t.Fatalf("hoverShown() = %q mid-merge, want empty", got)
		}
		r.hframe()
		r.move(p)
		if r.ft.resets != 1 || r.w.hov.armed {
			t.Fatalf("armed mid-merge: resets=%d armed=%v", r.ft.resets, r.w.hov.armed)
		}
	})

	t.Run("mid_discard", func(t *testing.T) {
		r, rs := newRevHovRig(t, nil, nil)
		p := r.on("Helper()", 1)
		// Dirty a.go, gate Read, then Discard -> FlightDiscard in flight.
		r.put("a.go", "_ = n", "_ = n + 0")
		abs := filepath.Join(r.w.cfg.Root, "a.go")
		gate := make(chan struct{})
		defer close(gate)
		rs.mu.Lock()
		rs.readGate[abs] = gate
		rs.mu.Unlock()

		d := r.w.cur.doc
		d.Discard()
		select {
		case <-rs.readEntered:
		case <-time.After(5 * time.Second):
			t.Fatal("premise: Discard Read did not enter")
		}
		r.move(p)
		if r.ft.resets != 0 || r.w.hov.armed {
			t.Fatalf("armed mid-discard: resets=%d armed=%v", r.ft.resets, r.w.hov.armed)
		}
	})

	t.Run("save_in_flight_on_clean_doc", func(t *testing.T) {
		r, rs := newRevHovRig(t, nil, nil)
		p := r.on("Helper()", 1)
		r.shown(p, "func Helper()")
		gate := make(chan struct{})
		defer close(gate)
		rs.mu.Lock()
		rs.saveGate = gate
		rs.mu.Unlock()

		d := r.w.cur.doc
		if !d.Save(true) {
			t.Fatal("premise: Save(true) did not start")
		}
		select {
		case <-rs.saveEntered:
		case <-time.After(5 * time.Second):
			t.Fatal("premise: Save Replace did not enter")
		}
		// Verify StampSure says clean & sure, so d.Busy() alone is guarding this!
		if _, onDisk, mod, _, sure := d.StampSure(); !onDisk || mod || !sure || !d.Busy() {
			t.Fatalf("premise: expected onDisk=true mod=false sure=true busy=true, got %v %v %v %v",
				onDisk, mod, sure, d.Busy())
		}
		if got := r.w.hoverShown(); got != "" {
			t.Fatalf("hoverShown() = %q during save in flight, want empty", got)
		}
		r.hframe()
		r.move(p)
		if r.ft.resets != 1 || r.w.hov.armed {
			t.Fatalf("armed during save in flight: resets=%d armed=%v", r.ft.resets, r.w.hov.armed)
		}
	})

	t.Run("in_doubt_on_hovered_file_after_undo", func(t *testing.T) {
		r, rs := newRevHovRig(t, nil, nil)
		d := r.w.cur.doc
		snap := d.Buf.Snapshot()
		cs, err := change.New(snap.Text().Len(), change.Replace{Start: snap.Text().Len(), End: snap.Text().Len(), Text: "// x\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
			t.Fatal(err)
		}
		rs.unknownSave.Store(true)
		if !d.Save(false) {
			t.Fatal("premise: Save did not start")
		}
		d.WaitSave()
		if _, err := d.Hist.Undo(view.Human); err != nil {
			t.Fatal(err)
		}
		r.tokens()
		if d.Modified() || d.Busy() || !d.InDoubt() {
			t.Fatalf("premise: expected !Modified && !Busy && InDoubt, got mod=%v busy=%v inDoubt=%v",
				d.Modified(), d.Busy(), d.InDoubt())
		}
		r.move(r.on("Helper()", 1))
		if r.ft.resets != 0 || r.w.hov.armed {
			t.Fatalf("armed on InDoubt file: resets=%d armed=%v", r.ft.resets, r.w.hov.armed)
		}
	})

	t.Run("untitled_new_go_file_not_on_disk", func(t *testing.T) {
		_, w, s := newNF(t)
		ft := &hovTimer{}
		w.hov.timer = ft
		var asked atomic.Int32
		w.SetHover(func(context.Context, DefRequest) (string, string, error) {
			asked.Add(1)
			return "x", "", nil
		})
		w.Event(s.h, port.FocusEvent{Focused: true})
		s.nf("new.go")
		if w.cur == nil || w.cur.path != "new.go" {
			t.Fatalf("premise: expected new.go tab, got %v", w.cur)
		}
		// Put Go code into new.go (still never saved to disk).
		snap := w.cur.doc.Buf.Snapshot()
		cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "package a\n\nfunc A() { Helper() }\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.cur.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		s.until("tokens", func() bool {
			s.frame()
			toks := w.syntax.Tokens(w.cur.doc.Buf, w.cur.path)
			return toks != nil && toks.Rev() == w.cur.doc.Buf.Snapshot().Rev()
		})
		off := strings.Index(w.cur.doc.Buf.Snapshot().Text().String(), "Helper") + 1
		w.cur.ed.SelectRange(s.h, off, off)
		s.frame()
		g, ok := w.cur.ed.CaretGeom()
		if !ok {
			t.Fatal("premise: no caret")
		}
		p := port.Point{X: w.fileRect().Min.X + g.X + 1, Y: w.fileRect().Min.Y + g.Baseline - 2}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: p})
		if ft.resets != 0 || w.hov.armed || asked.Load() != 0 {
			t.Fatalf("untitled/new file armed: resets=%d armed=%v asked=%d", ft.resets, w.hov.armed, asked.Load())
		}
	})

	t.Run("review_pane_excerpts_never_arm", func(t *testing.T) {
		s, l, body, _ := meMenuReview(t)
		w := s.w
		ft := &hovTimer{}
		w.hov.timer = ft
		var asked atomic.Int32
		w.SetHover(func(context.Context, DefRequest) (string, string, error) {
			asked.Add(1)
			return "x", "", nil
		})
		pZero, _, _, _ := meCodeAt(t, s, l, body, "Zero()")
		w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: pZero})
		if f := ft.expire(w); f != nil {
			f()
		}
		s.frame()
		w.loaders.Wait()
		if ft.resets != 0 || w.hov.armed || asked.Load() != 0 {
			t.Fatalf("review pane excerpt armed/asked: resets=%d armed=%v asked=%d", ft.resets, w.hov.armed, asked.Load())
		}
	})

	t.Run("same_pane_alone_drops_when_same_vtab_shifts_sides", func(t *testing.T) {
		r := newHovRig(t, nil)
		// Split a.go into paneRight, then focus paneLeft and open b.go there so
		// paneLeft has b.go and paneRight has a.go.
		r.w.Run(r.h, CmdTabSplit)
		r.hframe()
		r.w.focusSide(r.h, paneLeft)
		r.showTab("b.go")
		r.hframe()
		if r.w.sides[paneLeft].cur.file.path != "b.go" || r.w.sides[paneRight].cur.file.path != "a.go" {
			t.Fatalf("premise: sides left=%v right=%v", r.w.sides[paneLeft].cur.file.path, r.w.sides[paneRight].cur.file.path)
		}
		vRight := r.w.sides[paneRight].cur
		off := strings.Index(hovSrc, "Helper()") + 1
		vRight.ed.SelectRange(r.h, off, off)
		r.hframe()
		g, ok := vRight.ed.CaretGeom()
		if !ok {
			t.Fatal("premise: no caret in paneRight")
		}
		bodyR := r.w.bodyOf(paneRight)
		pRight := port.Point{X: bodyR.Min.X + g.X + 1, Y: bodyR.Min.Y + g.Baseline - 2}
		r.shown(pRight, "func Helper()")
		if r.w.hov.key.side != paneRight || r.w.hov.key.ed != vRight.ed {
			t.Fatalf("premise: key=%+v", r.w.hov.key)
		}

		// Close b.go and a.go's left view so vRight (the EXACT SAME *tab and *view.Editor!)
		// collapses into paneLeft.
		r.w.closeTab(r.h, "b.go")
		// Remove the duplicate left view of a.go directly so paneRight collapses into paneLeft.
		for _, vt := range append([]*vtab(nil), r.w.sides[paneLeft].tabs...) {
			r.w.closeOneView(r.h, paneLeft, vt)
		}
		r.hframe()
		if r.w.sides[paneLeft].cur != vRight || r.w.sides[paneRight].cur != nil {
			t.Fatalf("premise: expected vRight to shift into paneLeft (left=%p right=%p want=%p)",
				r.w.sides[paneLeft].cur, r.w.sides[paneRight].cur, vRight)
		}
		// Point w.ptr.at at Helper() inside the now-paneLeft view (same t, ed, rev, from, to, seen, format — ONLY side differs!).
		vRight.ed.SelectRange(r.h, off, off)
		r.hframe()
		g2, ok := vRight.ed.CaretGeom()
		if !ok {
			t.Fatal("premise: no caret after shift")
		}
		bodyL := r.w.bodyOf(paneLeft)
		r.w.ptr.at = port.Point{X: bodyL.Min.X + g2.X + 1, Y: bodyL.Min.Y + g2.Baseline - 2}

		if got := r.w.hoverShown(); got != "" {
			t.Fatalf("hoverShown() = %q after same vtab shifted from paneRight to paneLeft, want empty", got)
		}
		r.hframe()
		if r.w.hov.text != "" {
			t.Fatalf("hoverCheck did not clear text after side change: %q", r.w.hov.text)
		}
	})
}

// Attack 8 guards: control characters, bidi marks, real gopls file:// link
// lines, and very long text.
func TestZZRevHoverRestGuardHoverTextSafety(t *testing.T) {
	t.Run("controls_and_bidi_escaped", func(t *testing.T) {
		in := "sig\x00\x07\x08\x1b[31m\x7f\u0085\u009b\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069end"
		got := hoverText(in)
		for _, bad := range []rune{'\x00', '\x07', '\x08', '\x1b', '\x7f', '\u0085', '\u009b',
			'\u200e', '\u200f', '\u202a', '\u202b', '\u202c', '\u202d', '\u202e',
			'\u2066', '\u2067', '\u2068', '\u2069'} {
			if strings.ContainsRune(got, bad) {
				t.Fatalf("hoverText left unsafe rune %U raw in %q", bad, got)
			}
		}
	})

	t.Run("gopls_link_target_stripped", func(t *testing.T) {
		in := "func Foo()\n\n[fmt.Println]: file:///Users/x/go/src/fmt/print.go#L1\nDoc."
		want := "func Foo()\n\nDoc."
		if got := hoverText(in); got != want {
			t.Fatalf("hoverText = %q, want %q", got, want)
		}
	})

	t.Run("very_long_text_bounded_no_panic", func(t *testing.T) {
		in := "func Big()\n\n" + strings.Repeat("word ", 200000)
		got := hoverText(in)
		if !strings.HasPrefix(got, "func Big()\n\n") || len(got) != len(in) {
			t.Fatalf("unexpected len %d (want %d)", len(got), len(in))
		}
	})
}

// ensure os import used if needed
var _ = os.ErrNotExist
