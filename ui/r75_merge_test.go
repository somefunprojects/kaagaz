package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// R75: never a false NOT PROVED for a state the app makes. An agent's edit
// is merged off the UI goroutine (Document.merge), so one can land while a
// build is being checked.
func TestR75AMergeDuringABuildIsNotAFailedProof(t *testing.T) {
	r := threeItems(t, -1)
	r.mark(0, 1, 2)
	buf := r.w.Document().Buf
	at := strings.Index(buf.Snapshot().Text().String(), "// a line\n// Point is")
	if at < 0 {
		t.Fatal("premise: no such line")
	}
	took := time.Millisecond
	on := false
	for n := range 800 {
		landed := make(chan error, 1)
		delay := took * time.Duration(n%40) / 40 // somewhere inside the build
		go func() {
			for t0 := time.Now(); time.Since(t0) < delay; {
			}
			s := buf.Snapshot()
			edit := change.Replace{Start: at, End: at, Text: "X"}
			if on {
				edit = change.Replace{Start: at, End: at + 1}
			}
			cs, err := change.New(s.Text().Len(), edit)
			if err == nil {
				_, err = buf.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs, HeadOnly: true})
			}
			landed <- err
		}()
		t0 := time.Now()
		r.w.setFolds(false)
		took = min(time.Since(t0), 20*time.Millisecond)
		if err := <-landed; err != nil {
			t.Fatal(err)
		}
		on = !on
		if err := r.w.ReviewComposite().Doc.Covered(); err != nil {
			t.Fatalf("build %d, one edit during it: %v", n, err)
		}
	}
}
