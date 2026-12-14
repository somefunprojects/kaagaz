package ui

import (
	"context"
	"errors"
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

// Passing guards for Attacks 1-6 that held on b3d4a7bb2.

// Attack 1 guards: deadline interleavings (lost post + same-token move,
// look-now post queued before new arm, duplicated posts, early Reset when timer
// was stopped, left==0 and left<0, and real *time.Timer end-to-end).
func TestZZRev2HoverRestGuardDeadlineInterleavingsAndClock(t *testing.T) {
	t.Run("lost_post_same_token_move_rearms_and_asks_once", func(t *testing.T) {
		var panics atomic.Int32
		r, _ := newRevHovRig(t, nil, func(c *Config) {
			c.Strict = false
			c.OnPanic = func(string, any, []byte) { panics.Add(1) }
		})
		r.instant = true
		p0 := r.on("Helper()", 1)
		p1 := r.on("Helper()", 3) // same token, different pixel
		r.move(p0)
		cb := r.ft.expire(r.w)
		if cb == nil {
			t.Fatal("premise: timer not active")
		}
		r.w.post(func(port.Host) { panic("earlier job panic drops hoverRested") })
		cb()
		r.hframe()
		if panics.Load() == 0 {
			t.Fatal("premise: expected caught panic")
		}
		r.noAsk("lost post costs that one rest")

		// Moving within the same token (without leaving!) must re-arm and ask once.
		r.move(p1)
		if !r.w.hov.armed {
			t.Fatal("same-token move after lost post did not re-arm")
		}
		r.fire()
		r.settled()
		if a := r.asked(); a.q.Name != "Helper" {
			t.Fatalf("asked %q, want Helper", a.q.Name)
		}
		r.noAsk("second ask")
	})

	t.Run("queued_look_now_post_before_new_arm_asks_at_new_due", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.instant = true
		pa, pb := r.on("Helper()", 1), r.on("Other", 1)
		// Arm A, expire A, and queue A's look-now post BEFORE draining.
		r.move(pa)
		cbA := r.ft.expire(r.w)
		cbA() // hoverRested is now queued in w.jobs
		// Before frame drains w.jobs, pointer moves to B and arms B.
		r.move(pb)
		dueB := r.w.hov.due
		// Frame drains A's queued look-now post: must NOT ask at A's time, must
		// keep B armed and aim timer at dueB.
		r.hframe()
		r.noAsk("queued old look-now post must not ask early for B")
		if !r.w.hov.armed || !r.ft.active || !r.ft.due.Equal(dueB) {
			t.Fatalf("after queued post: armed=%v active=%v timerDue=%v wantDue=%v",
				r.w.hov.armed, r.ft.active, r.ft.due, dueB)
		}
		// Expire at B's due: asks Other once.
		r.fire()
		r.settled()
		if a := r.asked(); a.q.Name != "Other" {
			t.Fatalf("asked %q, want Other", a.q.Name)
		}
		r.noAsk("second ask")
	})

	t.Run("duplicated_posts_before_and_after_due", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.instant = true
		pa, pb := r.on("Helper()", 1), r.on("Other", 1)
		r.move(pa)
		cb := r.ft.expire(r.w)
		r.move(pb)
		dueB := r.w.hov.due
		// Duplicate the same older post twice before dueB.
		cb()
		cb()
		r.hframe()
		r.noAsk("duplicated early posts")
		if !r.w.hov.armed || !r.ft.due.Equal(dueB) {
			t.Fatalf("armed=%v timerDue=%v wantDue=%v", r.w.hov.armed, r.ft.due, dueB)
		}
		// Advance to dueB and deliver duplicated posts after due: asks once.
		r.ft.now = dueB
		cb()
		cb()
		r.hframe()
		r.settled()
		if a := r.asked(); a.q.Name != "Other" {
			t.Fatalf("asked %q, want Other", a.q.Name)
		}
		r.noAsk("duplicated post after due asked twice")
	})

	t.Run("early_branch_resets_stopped_timer_for_remainder", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.instant = true
		r.move(r.on("Helper()", 1))
		due := r.w.hov.due
		// Simulate timer stopped while armed (e.g. callback already ran) before due.
		r.ft.active = false
		r.ft.now = r.ft.now.Add(200 * time.Millisecond)
		r.w.hoverFired()
		r.hframe()
		r.noAsk("300ms still left")
		if !r.w.hov.armed || !r.ft.active || !r.ft.due.Equal(due) {
			t.Fatalf("early branch did not restart stopped timer: armed=%v active=%v timerDue=%v wantDue=%v",
				r.w.hov.armed, r.ft.active, r.ft.due, due)
		}
		r.fire()
		r.settled()
		if a := r.asked(); a.q.Name != "Helper" {
			t.Fatalf("asked %q, want Helper", a.q.Name)
		}
	})

	t.Run("left_zero_and_negative_ask_immediately", func(t *testing.T) {
		for _, extra := range []time.Duration{0, 250 * time.Millisecond} {
			r := newHovRig(t, nil)
			r.instant = true
			r.move(r.on("Helper()", 1))
			r.ft.now = r.w.hov.due.Add(extra)
			r.w.hoverFired()
			r.hframe()
			r.settled()
			if a := r.asked(); a.q.Name != "Helper" {
				t.Fatalf("extra=%v: asked %q, want Helper", extra, a.q.Name)
			}
			r.noAsk("second ask")
		}
	})

	t.Run("real_timer_first_arm_dwell_asks_once", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.w.hov.timer = nil // production path: time.AfterFunc on first arm, wall/monotonic clock
		r.instant = true
		r.move(r.on("Helper()", 1))
		if _, ok := r.w.hov.timer.(*time.Timer); !ok {
			t.Fatalf("expected *time.Timer after first arm, got %T", r.w.hov.timer)
		}
		// Pump frames until the real 500ms timer posts and asks.
		r.until("real timer asks", func() bool {
			r.hframe()
			select {
			case a := <-r.asks:
				if a.q.Name != "Helper" {
					t.Errorf("asked %q, want Helper", a.q.Name)
				}
				return true
			default:
				time.Sleep(15 * time.Millisecond)
				return false
			}
		})
		r.settled()
		r.noAsk("real timer asked twice")
	})
}

// Attack 2 guards: PastLineEnd edges that hold across all four callers.
func TestZZRev2HoverRestGuardPastLineEndEdges(t *testing.T) {
	t.Run("mid_word_wrapped_last_char_still_accepted_by_all_four_callers", func(t *testing.T) {
		// One identifier wider than the pane wraps mid-word with no trailing blank:
		// row 0 ends on a real identifier character. Right half of row 0's last char
		// must NOT be reported as PastLineEnd.
		longIdent := "VeryLongIdentifierName" + strings.Repeat("X", 60)
		src := "package a\n\nfunc A() {\n\t" + longIdent + "()\n}\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		r.size = port.Point{X: 320, Y: 400}
		r.w.cur.ed.Wrap = true
		r.hframe()

		startOff := strings.Index(src, longIdent)
		endOff := startOff + len(longIdent)
		pStart := r.pointAt(startOff)
		pEnd := r.pointAt(endOff - 1)
		if pEnd.Y <= pStart.Y+4 {
			t.Fatalf("premise: expected long identifier to wrap mid-word (startY=%v endY=%v)", pStart.Y, pEnd.Y)
		}
		// Find the last byte of longIdent still painted on row 0.
		lastOnRow0 := startOff
		for off := startOff + 1; off < endOff; off++ {
			if r.pointAt(off).Y > pStart.Y+4 {
				lastOnRow0 = off - 1
				break
			}
		}
		// Point on the RIGHT half of that last character on row 0 (charW=8 -> +5px from left edge).
		pLeft := r.pointAt(lastOnRow0) // left edge + 1
		pRightHalf := port.Point{X: pLeft.X + 4, Y: pLeft.Y}
		loc := port.Point{X: pRightHalf.X - r.w.fileRect().Min.X, Y: pRightHalf.Y - r.w.fileRect().Min.Y}
		if _, _, ok := r.w.cur.ed.CharAt(loc); !ok {
			t.Fatalf("PastLineEnd returned true on right half of wrapped row 0's last char (off=%d)", lastOnRow0)
		}
		// 1. Hover on rest accepts it.
		r.instant = true
		r.move(pRightHalf)
		if !r.w.hov.armed {
			t.Fatal("hover-on-rest refused last char of wrapped row 0")
		}
		r.fire()
		r.settled()
		if a := r.asked(); a.q.Name != longIdent {
			t.Fatalf("hover asked %q, want %q", a.q.Name, longIdent)
		}
		// 2. Cmd-hover accepts it.
		r.w.SetDef(func(context.Context, DefRequest) (wire.LookupResult, error) { return wire.LookupResult{}, nil })
		r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: pRightHalf, Mods: port.ModCmd})
		if r.w.defHover.ed == nil {
			t.Fatal("cmd-hover refused last char of wrapped row 0")
		}
		// 3. Cmd-click accepts it.
		var looked atomic.Int32
		r.w.SetDef(func(context.Context, DefRequest) (wire.LookupResult, error) {
			looked.Add(1)
			return wire.LookupResult{}, nil
		})
		r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: pRightHalf, Button: port.ButtonPrimary, Clicks: 1, Mods: port.ModCmd})
		r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: pRightHalf, Button: port.ButtonPrimary, Mods: port.ModCmd})
		r.w.loaders.Wait()
		if looked.Load() != 1 {
			t.Fatalf("cmd-click looked up %d times, want 1 (msg=%q)", looked.Load(), r.w.Message())
		}
		// 4. Right-click menu offers Go to definition.
		r.rpress(pRightHalf)
		if !r.w.dropdown.isMenu() {
			t.Fatal("premise: expected right-click menu")
		}
		hasDef := false
		for _, row := range r.w.dropdown.rows {
			if row.name == CmdDefinition {
				hasDef = true
			}
		}
		if !hasDef {
			t.Fatal("right-click menu omitted Go to definition on last char of wrapped row 0")
		}
	})

	t.Run("far_blank_right_of_wrapped_row_refused_by_hover_cmdhover_cmdclick", func(t *testing.T) {
		const src = "package a\n\nfunc A() {\n\t_ = 1 + VeryLongIdentifierNameThatForcesSoftWrapOntoTheNextVisualRow\n}\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		r.size = port.Point{X: 900, Y: 400}
		r.w.cur.ed.Wrap = true
		r.hframe()

		plusPos := r.on("+ VeryLong", 0)
		farBlank := port.Point{X: r.w.fileRect().Max.X - 24, Y: plusPos.Y}
		// Cmd-hover
		r.w.SetDef(func(context.Context, DefRequest) (wire.LookupResult, error) { return wire.LookupResult{}, nil })
		r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: farBlank, Mods: port.ModCmd})
		if r.w.defHover.ed != nil {
			t.Fatal("cmd-hover resolved token in far blank of wrapped row 0")
		}
		// Cmd-click
		var looked atomic.Int32
		r.w.SetDef(func(context.Context, DefRequest) (wire.LookupResult, error) {
			looked.Add(1)
			return wire.LookupResult{}, nil
		})
		r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: farBlank, Button: port.ButtonPrimary, Clicks: 1, Mods: port.ModCmd})
		r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: farBlank, Button: port.ButtonPrimary, Mods: port.ModCmd})
		r.w.loaders.Wait()
		if looked.Load() != 0 || r.w.Message() != "No symbol at cursor to find the definition of" {
			t.Fatalf("cmd-click in far blank: looked=%d msg=%q", looked.Load(), r.w.Message())
		}
		// Right-click menu has no definition/references/implementations
		r.rpress(farBlank)
		if !r.w.dropdown.isMenu() {
			t.Fatal("premise: expected right-click menu")
		}
		for _, row := range r.w.dropdown.rows {
			if row.name == CmdDefinition || row.name == CmdReferences || row.name == CmdImplementations {
				t.Fatalf("right-click menu in far blank offered %q", row.name)
			}
		}
	})

	t.Run("empty_line_and_last_wrapped_row_and_horizontal_scroll_and_fold", func(t *testing.T) {
		const src = "package a\n\nfunc A() {\n\tHelper()\n\t_ = \"long " +
			"012345678901234567890123456789012345678901234567890123456789012345678901234567890123456789\"\n}\n"
		r := newHovRig(t, map[string]string{"a.go": src})
		// Empty line (line 1, between package a and func A)
		pPkg := r.on("package a", 0)
		pFunc := r.on("func A()", 0)
		pEmpty := port.Point{X: pPkg.X + 40, Y: (pPkg.Y + pFunc.Y) / 2}
		r.move(pEmpty)
		if r.ft.resets != 0 || r.w.hov.armed {
			t.Fatal("armed on empty line")
		}
		// Horizontal scroll with wrap off: scroll past Helper() so Helper's line is blank in view.
		r.w.cur.ed.Wrap = false
		r.ev(port.ScrollEvent{Delta: port.Point{X: 200}, Pos: r.on("Helper()", 1)})
		r.hframe()
		pBlankScrolled := port.Point{X: r.w.fileRect().Min.X + 120, Y: pFunc.Y + (pFunc.Y-pPkg.Y)/2}
		r.move(pBlankScrolled)
		if r.ft.resets != 0 || r.w.hov.armed {
			t.Fatal("armed in horizontally scrolled blank past line end")
		}
		// Reset scroll, fold func A(), check blank/fold-pill right of header refuses.
		r.ev(port.ScrollEvent{Delta: port.Point{X: -400}, Pos: pPkg})
		r.hframe()
		off := strings.Index(src, "Helper()")
		r.w.cur.ed.SelectRange(r.h, off, off)
		r.hframe()
		if !r.w.cur.ed.Fold() {
			t.Fatal("premise: Fold failed")
		}
		r.hframe()
		pHeader := r.on("func A()", 5) // 'A'
		pPill := port.Point{X: pHeader.X + 80, Y: pHeader.Y}
		r.move(pPill)
		if r.ft.resets != 0 || r.w.hov.armed {
			t.Fatal("armed on fold pill past folded header line end")
		}
	})
}

// Attack 3 guards: deferred post on normal, error, panic, ctx cancelled first,
// and Close first: cancel always called, hov.cancel cleared, no post after Close.
func TestZZRev2HoverRestGuardDeferredPost(t *testing.T) {
	t.Run("normal_error_panic_each_post_once_and_clear_cancel", func(t *testing.T) {
		for _, mode := range []string{"normal", "error", "panic"} {
			t.Run(mode, func(t *testing.T) {
				var panics atomic.Int32
				r, _ := newRevHovRig(t, nil, func(c *Config) {
					c.Strict = false
					c.OnPanic = func(string, any, []byte) { panics.Add(1) }
				})
				ctxCh := make(chan context.Context, 1)
				r.w.SetHover(func(ctx context.Context, _ DefRequest) (string, string, error) {
					ctxCh <- ctx
					switch mode {
					case "normal":
						return "func Helper()", "", nil
					case "error":
						return "ignored", "", errors.New("boom")
					default:
						panic("provider panic")
					}
				})
				msg := r.w.Message()
				r.move(r.on("Helper()", 1))
				r.fire()
				ctx := <-ctxCh
				r.w.loaders.Wait()
				if got := r.jobs(); got != 1 {
					t.Fatalf("mode=%s: queued jobs=%d, want 1", mode, got)
				}
				r.hframe()
				if ctx.Err() == nil {
					t.Fatalf("mode=%s: ctx not cancelled", mode)
				}
				if r.w.hov.cancel != nil {
					t.Fatalf("mode=%s: hov.cancel not cleared", mode)
				}
				if r.w.Message() != msg {
					t.Fatalf("mode=%s: strip Message changed to %q", mode, r.w.Message())
				}
				if mode == "normal" && r.w.hoverShown() != "func Helper()" {
					t.Fatalf("normal: hoverShown=%q", r.w.hoverShown())
				}
				if mode != "normal" && r.w.hoverShown() != "" {
					t.Fatalf("mode=%s: hoverShown=%q, want silence", mode, r.w.hoverShown())
				}
				if mode == "panic" && panics.Load() == 0 {
					t.Fatal("premise: panic not caught")
				}
			})
		}
	})

	t.Run("cancelled_first_then_panic_and_Close_first_then_panic", func(t *testing.T) {
		for _, closeFirst := range []bool{false, true} {
			var panics atomic.Int32
			r, _ := newRevHovRig(t, nil, func(c *Config) {
				c.Strict = false
				c.OnPanic = func(string, any, []byte) { panics.Add(1) }
			})
			entered := make(chan context.Context, 1)
			release := make(chan struct{})
			r.w.SetHover(func(ctx context.Context, _ DefRequest) (string, string, error) {
				entered <- ctx
				<-release
				panic("late panic after cancel/close")
			})
			r.move(r.on("Helper()", 1))
			r.fire()
			ctx := <-entered
			if closeFirst {
				r.w.Close()
			} else {
				r.w.hoverEnd()
			}
			if ctx.Err() == nil || r.w.hov.cancel != nil {
				t.Fatalf("closeFirst=%v: ctx.Err=%v cancel=%v", closeFirst, ctx.Err(), r.w.hov.cancel != nil)
			}
			close(release)
			r.w.loaders.Wait()
			if closeFirst {
				if r.jobs() != 0 {
					t.Fatalf("post queued after Close: jobs=%d", r.jobs())
				}
			} else {
				r.hframe()
				if r.w.hov.text != "" || r.w.hov.cancel != nil {
					t.Fatalf("late panic post mutated state: %+v", r.w.hov)
				}
			}
		}
	})
}

// Attack 4 guards: provider key (SetHover same func, SetHover(nil) during
// dwell/ask/shown, non-nil *HoverFunc holding nil func).
func TestZZRev2HoverRestGuardProviderKey(t *testing.T) {
	t.Run("SetHover_same_func_drops_kept_and_reasks", func(t *testing.T) {
		r := newHovRig(t, nil)
		var calls atomic.Int32
		fn := func(context.Context, DefRequest) (string, string, error) {
			calls.Add(1)
			return "func Helper()", "", nil
		}
		r.w.SetHover(fn)
		p := r.on("Helper()", 1)
		r.move(p)
		r.fire()
		r.settled()
		if r.w.hoverShown() != "func Helper()" || calls.Load() != 1 {
			t.Fatalf("initial: shown=%q calls=%d", r.w.hoverShown(), calls.Load())
		}
		// Re-install the same func: new *HoverFunc drops kept answer cleanly.
		r.w.SetHover(fn)
		if r.w.hoverShown() != "" {
			t.Fatalf("after SetHover(same): hoverShown=%q, want empty", r.w.hoverShown())
		}
		r.hframe()
		r.move(p)
		r.fire()
		r.settled()
		if r.w.hoverShown() != "func Helper()" || calls.Load() != 2 {
			t.Fatalf("after re-rest: shown=%q calls=%d", r.w.hoverShown(), calls.Load())
		}
	})

	t.Run("SetHover_nil_during_dwell_ask_shown", func(t *testing.T) {
		// During dwell
		r := newHovRig(t, nil)
		r.move(r.on("Helper()", 1))
		r.w.SetHover(nil)
		r.fire()
		r.noAsk("SetHover(nil) during dwell")
		// During ask
		r2 := newHovRig(t, nil)
		r2.deaf = true
		r2.move(r2.on("Helper()", 1))
		r2.fire()
		a := r2.asked()
		r2.w.SetHover(nil)
		a.reply <- hovReply{text: "stale"}
		r2.settled()
		if r2.w.hoverShown() != "" || r2.w.hov.text != "" {
			t.Fatalf("SetHover(nil) during ask kept %q", r2.w.hov.text)
		}
		// While shown
		r3 := newHovRig(t, nil)
		r3.shown(r3.on("Helper()", 1), "func Helper()")
		r3.w.SetHover(HoverFunc(nil))
		if r3.w.hoverShown() != "" {
			t.Fatalf("SetHover(HoverFunc(nil)) while shown kept %q", r3.w.hoverShown())
		}
		r3.hframe()
		if r3.w.hov.text != "" || r3.w.hov.key != (hoverKey{}) {
			t.Fatalf("hoverCheck did not clear after SetHover(nil): %+v", r3.w.hov)
		}
	})
}

// Attack 5 & 6 guards: goUnsaved with Pending during normal save on .go vs
// non-.go, hoverText on real gopls v0.24.0 link lines, revision check before
// OffsetToPoint, and standing rules.
func TestZZRev2HoverRestGuardPendingTextFormatAndRules(t *testing.T) {
	t.Run("goUnsaved_Pending_save_in_flight_on_other_go_vs_non_go", func(t *testing.T) {
		r, rs := newRevHovRig(t, nil, nil)
		r.showTab("b.go")
		r.showTab("notes.txt")
		r.showTab("a.go")

		// Save in flight on notes.txt (non-.go): must NOT block hover on a.go.
		gateTxt := make(chan struct{})
		rs.mu.Lock()
		rs.saveGate = gateTxt
		rs.mu.Unlock()
		if !r.w.tabs["notes.txt"].doc.Save(true) {
			t.Fatal("premise: notes.txt Save(true) did not start")
		}
		<-rs.saveEntered
		r.instant = true
		r.move(r.on("Helper()", 1))
		r.fire()
		r.settled()
		if a := r.asked(); a.q.Name != "Helper" {
			t.Fatalf("non-.go save blocked hover on a.go: asked %q", a.q.Name)
		}
		close(gateTxt)
		r.w.tabs["notes.txt"].doc.WaitSave()

		// Save in flight on b.go (.go): Pending() is true -> must suppress hover on a.go.
		gateGo := make(chan struct{})
		rs.mu.Lock()
		rs.saveGate = gateGo
		rs.mu.Unlock()
		if !r.w.tabs["b.go"].doc.Save(true) {
			t.Fatal("premise: b.go Save(true) did not start")
		}
		if got := <-rs.saveEntered; filepath.Base(got) != "b.go" {
			t.Fatalf("premise: entered %q, want b.go", got)
		}
		r.move(r.on("Other", 1))
		r.fire()
		r.noAsk("b.go save in flight (Pending) must suppress hover ask on a.go")
		close(gateGo)
		r.w.tabs["b.go"].doc.WaitSave()

		// Once b.go's save finishes, a fresh rest on Helper asks normally.
		r.move(r.on("Helper()", 1))
		r.fire()
		r.settled()
		if a := r.asked(); a.q.Name != "Helper" {
			t.Fatalf("after b.go save finished: asked %q, want Helper", a.q.Name)
		}
	})

	t.Run("hoverText_real_gopls_v0_24_0_outputs_and_edges", func(t *testing.T) {
		// Exact plaintext hover lines produced by gopls v0.24.0 (with %20 and %5B1%5D
		// in workspace path, pointer doc link [*Box], and user prose links).
		raw := "type Box[T any] struct{ V T }\n" +
			"See [*Box] and [Box.Get] and [the box getter].\n\n" +
			"[the box getter]: https://example.com/box\n" +
			"[local ref]: file:///tmp/x\n\n" +
			"[*Box]: file:///var/folders/x/my%20proj/dir%5B1%5D/a.go#6,6\n" +
			"[Box.Get]: file:///var/folders/x/my%20proj/dir%5B1%5D/a.go#8,18\n" +
			"[fmt.Println]: file:///usr/local/go/src/fmt/print.go#314,6\n\n" +
			"func (b *Box[T]) Get() T"
		got := hoverText(raw)
		if strings.Contains(got, "my%20proj") || strings.Contains(got, "print.go#314,6") {
			t.Fatalf("hoverText leaked gopls file:// link target:\n%s", got)
		}
		if !strings.Contains(got, "[the box getter]: https://example.com/box") ||
			!strings.Contains(got, "[local ref]: file:///tmp/x") ||
			!strings.Contains(got, "func (b *Box[T]) Get() T") {
			t.Fatalf("hoverText dropped non-gopls content:\n%s", got)
		}
		// Label containing ']', target containing spaces, CRLF link line, whitespace CRLF.
		for _, c := range []struct{ in, want string }{
			{"[a]b]: file:///a.go", "[a]b]: file:///a.go"},
			{"[x]: file:///path with spaces/a.go", "[x]: file:///path with spaces/a.go"},
			{"sig\r\n[Box]: file:///a.go\r\n", `sig\x0d` + "\n"},
			{" \r\n\t\r\n ", ""},
		} {
			if got := hoverText(c.in); got != c.want {
				t.Errorf("hoverText(%q) = %q, want %q", c.in, got, c.want)
			}
		}
	})

	t.Run("rev_checked_before_OffsetToPoint_no_panic_on_shortened_buffer", func(t *testing.T) {
		r := newHovRig(t, nil)
		r.move(r.on("Other", 1))
		// Shorten buffer via agent edit so k.from > new text len, then fire without Frame.
		b := r.w.cur.doc.Buf
		s := b.Snapshot()
		cs, err := change.New(s.Text().Len(), change.Replace{Start: 0, End: s.Text().Len(), Text: "package a\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		r.fire()
		r.noAsk("shortened buffer rev mismatch must refuse without panic")
	})
}
