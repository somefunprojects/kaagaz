package ui

// A rest answered "gopls loading" asks once more when gopls's load is swept
// (Control.HoverAgain; lookup/front Handle.SetLoaded): once per rest at most,
// only while the pointer still rests on the same name in the same text of
// the tab shown, and never for any other refusal.

import (
	"context"
	"errors"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// again is the load's sweep told to the window (any goroutine), its post run.
func (r *hovRig) again() {
	(&Control{w: r.w}).HoverAgain()
	r.settled()
}

// noMore: no ask sent beyond those taken (one may be in flight).
func (r *hovRig) noMore(why string) {
	r.t.Helper()
	select {
	case a := <-r.asks:
		r.t.Fatalf("%s: asked %+v", why, a.q)
	default:
	}
}

// loading rests on Helper and answers "gopls loading": silence.
func (r *hovRig) loading() {
	r.t.Helper()
	r.move(r.on("Helper()", 1))
	r.fire()
	r.asked().reply <- hovReply{why: "gopls loading"}
	r.settled()
	if r.w.hoverShown() != "" {
		r.t.Fatalf("loading showed %q", r.w.hoverShown())
	}
	r.noAsk("loading, before the sweep")
}

func TestHoverAgainAfterLoadingAsksOnceMore(t *testing.T) {
	r := newHovRig(t, nil)
	r.loading()
	r.again()
	r.asked().reply <- hovReply{text: "func Helper()"}
	r.settled()
	if got := r.w.hoverShown(); got != "func Helper()" {
		t.Fatalf("shown %q after the sweep's ask", got)
	}
	r.again()
	r.noAsk("a second sweep")
	if got := r.w.hoverShown(); got != "func Helper()" {
		t.Fatalf("a second sweep took the box: %q", got)
	}
}

// The ask once more is answered "gopls loading" again (a later load): the
// next sweep asks nothing; one more ask per rest, never a loop.
func TestHoverAgainNeverAThirdAsk(t *testing.T) {
	r := newHovRig(t, nil)
	r.loading()
	r.again()
	r.asked().reply <- hovReply{why: "gopls loading"}
	r.settled()
	for range 3 {
		r.again()
		r.noAsk("a sweep after the ask once more")
	}
	r.move(r.on("Other", 1)) // a new rest may ask again
	r.move(r.on("Helper()", 1))
	r.fire()
	r.asked()
}

// The sweep comes while the ask is in flight (it was refused under the
// load the sweep cleared): one ask after its answer; none if the answer was
// not "gopls loading".
func TestHoverAgainDuringTheAsk(t *testing.T) {
	for _, c := range []struct {
		rep  hovReply
		more bool
	}{
		{hovReply{why: "gopls loading"}, true},
		{hovReply{text: "func Helper()"}, false},
		{hovReply{why: "no hover"}, false},
	} {
		t.Run(c.rep.why+c.rep.text, func(t *testing.T) {
			r := newHovRig(t, nil)
			r.move(r.on("Helper()", 1))
			r.fire()
			a := r.asked()
			(&Control{w: r.w}).HoverAgain()
			r.w.runJobs(r.ch) // the sweep's post runs before the answer's
			r.noMore("the sweep during the ask")
			a.reply <- c.rep
			r.settled()
			if !c.more {
				r.noAsk("answered, not loading")
				return
			}
			r.asked().reply <- hovReply{text: "func Helper()"}
			r.settled()
			if got := r.w.hoverShown(); got != "func Helper()" {
				t.Fatalf("shown %q", got)
			}
			r.again()
			r.noAsk("a sweep after the ask once more")
		})
	}
}

// The sweep finds the rest gone or no longer what it was: no ask.
func TestHoverAgainOnlyWhileTheRestHolds(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(r *hovRig)
	}{
		{"pointer off the token", func(r *hovRig) { r.move(r.on("Other", 1)) }},
		{"pointer left the window", func(r *hovRig) { r.ev(port.PointerEvent{Kind: port.PointerLeave}) }},
		{"focus lost", func(r *hovRig) { r.ev(port.FocusEvent{Focused: false}) }},
		{"an agent's edit, a frame", func(r *hovRig) { r.put("a.go", "_ = n", "_ = n + 0"); r.hframe() }},
		{"an agent's edit, no frame", func(r *hovRig) { r.put("a.go", "_ = n", "_ = n + 0") }},
		{"a host shows another tab", func(r *hovRig) { r.showTab("b.go") }},
		{"hover turned off", func(r *hovRig) { r.w.SetHover(nil) }},
		{"the tab closed", func(r *hovRig) {
			if err := r.w.CloseFile(r.h, "a.go"); err != nil {
				r.t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newHovRig(t, nil)
			r.loading()
			c.do(r)
			(&Control{w: r.w}).HoverAgain()
			r.w.runJobs(r.ch) // the sweep's post alone, no frame first
			r.noAsk("the sweep after " + c.name)
			r.settled()
			r.noAsk("the sweep after " + c.name + ", a frame")
		})
	}
}

// Any refusal but "gopls loading" stays silent at the sweep.
func TestHoverAgainNotForOtherRefusals(t *testing.T) {
	for _, rep := range []hovReply{
		{why: "unsaved buffer"}, {why: "gopls not running"}, {why: "no hover"}, {why: "not the text shown"},
		{err: errors.New("gopls: broken")}, {err: context.DeadlineExceeded}, {text: "\n \n"},
	} {
		t.Run(rep.why+errString(rep.err)+rep.text, func(t *testing.T) {
			r := newHovRig(t, nil)
			r.move(r.on("Helper()", 1))
			r.fire()
			r.asked().reply <- rep
			r.settled()
			r.again()
			r.noAsk("a sweep after " + rep.why + errString(rep.err))
		})
	}
}

// Close with a rest answered "gopls loading": a sweep told after, or one
// posted and not yet run, asks nothing and does not panic.
func TestHoverAgainAfterClose(t *testing.T) {
	for _, posted := range []bool{false, true} {
		r := newHovRig(t, nil)
		r.loading()
		ctl := &Control{w: r.w}
		if posted {
			ctl.HoverAgain()
		}
		r.w.Close()
		ctl.HoverAgain()
		r.w.runJobs(r.ch)
		r.noAsk("after Close")
		if r.jobs() != 0 {
			t.Fatalf("posted %v: jobs %d after Close", posted, r.jobs())
		}
	}
}
