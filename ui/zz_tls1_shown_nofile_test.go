package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/wire"
)

// tls1KgzText fetches the complete review text through Control.Show
// (the path `kgz review text` takes) while frames run on the UI goroutine.
func tls1KgzText(t *testing.T, w *Workspace, s *surface) string {
	t.Helper()
	ctl := NewControl(w, wire.NewHub(nil))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	type res struct {
		text string
		err  error
	}
	done := make(chan res, 1)
	go func() {
		var b strings.Builder
		ver := ""
		for page := 1; ; page++ {
			v, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: page, Version: ver})
			if err != nil {
				done <- res{err: err}
				return
			}
			if ver != "" && v.Version != ver {
				done <- res{err: fmt.Errorf("version changed mid-stream: %q -> %q", ver, v.Version)}
				return
			}
			ver = v.Version
			b.WriteString(v.Text)
			if v.Page == v.Pages {
				done <- res{text: b.String()}
				return
			}
		}
	}()
	for end := time.Now().Add(30 * time.Second); ; {
		s.frame()
		select {
		case r := <-done:
			if r.err != nil {
				t.Fatalf("kgz review text: %v", r.err)
			}
			return r.text
		default:
		}
		if time.Now().After(end) {
			t.Fatal("kgz review text did not finish in 30 s")
		}
		time.Sleep(200 * time.Microsecond)
	}
}

// BIG: serveReviewText (ui/reviewtext.go:238, 240) gates the shown-pane path on
// c.w.HasFile() && c.w.canFrame(). Closing the last file tab while the Review
// tab stays open leaves w.reviewShown() == true and w.canFrame() == true with
// w.HasFile() == false. Editing a ticked item's live excerpt directly in the
// shown Review pane marks it lapsed in the pane (MarkChanged, "changed since
// loaded", progressNow counts it lapsed), yet `kgz review text` falls through
// to the one-shot disk loader and prints "[x]" and "3 of 3 items reviewed".
func TestZZTls1CloseLastFileEditInReviewPaneKgzSaysReviewed(t *testing.T) {
	t.Skip("front ruling 2026-12-14: known limit (notes/KNOWN-LIMITS.md): with no file tab open, kgz review text answers for what is saved on disk, so an unsaved edit made in the review pane is not in it")
	r := threeItems(t, -1)
	w, s := r.w, r.s
	r.mark(0, 1, 2)
	// Unfold item 1 so we can edit its live excerpt directly in the review pane.
	w.setFolds(false, r.content(1))
	r.frames()

	// Close the last file tab (clean): Review stays shown and frames stay live.
	w.setFocus(s.h, paneLeft)
	s.key("cmd-W")
	s.settle()
	r.frames()
	if !w.reviewShown() || !w.canFrame() || w.HasFile() {
		t.Fatalf("premise: expected reviewShown=true canFrame=true HasFile=false, got reviewShown=%v canFrame=%v HasFile=%v",
			w.reviewShown(), w.canFrame(), w.HasFile())
	}

	// Edit item 1 directly in the shown review pane's live excerpt.
	w.setFocus(s.h, paneRight)
	r.caret(1, true)
	s.driver().Type("/*in-review-edit*/ ")
	r.frames()

	truth := tlLapsedTruth(w)
	p := w.progressNow()
	if len(truth) != 1 || p.LapsedItems != 1 || p.Reviewed != 2 {
		t.Fatalf("premise: pane did not mark edited item lapsed (truth=%d, progressNow=%+v)", len(truth), p)
	}

	text := tls1KgzText(t, w, s)
	if got := strings.Count(text, "\n[x] "); got != p.Reviewed {
		t.Errorf("pane is shown with live frames and says %d reviewed / %d lapsed, but kgz review text has %d [x] lines:\n%s",
			p.Reviewed, p.LapsedItems, got, text)
	}
	if !strings.Contains(text, "\n[!] ") || !strings.Contains(text, "\n    "+claim.ChangedShort+"\n") {
		t.Errorf("kgz review text missing [!] and %q for item shown lapsed in the review pane:\n%s",
			claim.ChangedShort, text)
	}
	if !strings.Contains(text, "== Code: 2 of 3 items reviewed ") {
		t.Errorf("kgz review text section header does not match 2 of 3 reviewed:\n%s", text)
	}
}
