package ui

import (
	"regexp"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

// gopls-keep (c): while a Go lookup waits, its line says what gopls does
// and for how long, counted from the question at the earliest; the answer
// replaces it as before.
func TestKeepWaitLineSaysWhatGoplsDoes(t *testing.T) {
	r := newRefsRig(t, landFiles())
	r.w.SetDoing(func() (string, time.Time) { return "loading packages", time.Now().Add(-time.Hour) })
	a := r.run(CmdReferences, "Helper")
	want := regexp.MustCompile(`^finding references to Helper \(gopls: loading packages [1-9][0-9]?s\)… \(esc cancels\)$`)
	for end := time.Now().Add(10 * time.Second); !want.MatchString(r.w.Message()); time.Sleep(20 * time.Millisecond) {
		if !time.Now().Before(end) {
			t.Fatalf("not in 10 s: %q", r.w.Message())
		}
		r.frame()
	}
	a.answer <- wire.LookupResult{}
	r.settle()
	if msg := r.w.Message(); msg != "no references found to Helper" {
		t.Fatalf("after the answer: %q", msg)
	}
}
