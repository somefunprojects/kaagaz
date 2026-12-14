package serve

// Round-4 review guard tests for hover hash send (25fd34b12) in lookup/serve,
// including real-gopls v0.24.0 coordinate and lifecycle checks.

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// TestZZRev4HoverRealGoplsCRLFAndUTF8BOMAndEmoji guards that with real gopls:
//   - CRLF (\r\n) disk bytes match Seen and Line/Col coordinates;
//   - UTF-8 BOM on line 1 matches Seen and answers the hovered symbol when Col
//     includes the 3-byte BOM offset (as ui/definition.go diskCol adds);
//   - multi-byte UTF-8 and surrogate-pair emoji before the identifier on the
//     same line convert byte Col to UTF-16 accurately;
//   - deleting and recreating a file with identical bytes still answers cleanly.
func TestZZRev4HoverRealGoplsCRLFAndUTF8BOMAndEmoji(t *testing.T) {
	crlfSrc := "package p\r\n\r\n// AlphaDoc says alpha.\r\nfunc Alpha() int { return 1 }\r\n\r\nvar A = Alpha()\r\n"
	bomLine1Src := "\xef\xbb\xbfpackage p; /* BetaDoc */ func Beta() string { return \"b\" }; var B = Beta()\n"
	emojiSrc := "package p\n\n// GammaDoc says gamma.\nfunc Gamma() bool { return true }\n\nvar G = /* 😀日本語 */ Gamma()\n"

	r := newFastRepo(t, map[string]string{
		"go.mod":   afMod,
		"crlf.go":  crlfSrc,
		"bom.go":   bomLine1Src,
		"emoji.go": emojiSrc,
	})
	l := lookupwire.NewFedTracked(offGate{lookup.New(r.ws, r.h), r.h}, &lookupwire.FedTracker{}, nil)
	hover := hoverFunc(l, func() []ui.Unsaved { return nil })
	ctx := context.Background()

	// Warm gopls with two clicks (load + sweep).
	for range 2 {
		if _, err := l.DefAt(ctx, "crlf.go", 6, 9, "Alpha"); err != nil {
			t.Fatal(err)
		}
	}

	// 1. CRLF file: "Alpha" on line 6, 1-based byte col 9 ("var A = ").
	if text, why, err := hover(ctx, ui.DefRequest{
		Path: "crlf.go", Line: 6, Col: 9,
		Seen: filestore.Hash(sha256.Sum256([]byte(crlfSrc))),
	}); err != nil || !strings.Contains(text, "AlphaDoc says alpha.") {
		t.Fatalf("CRLF hover: text=%q why=%q err=%v", text, why, err)
	}

	// 2. UTF-8 BOM on line 1: disk byte offset of "Beta()" at the end of line 1.
	bomCol := strings.LastIndex(bomLine1Src, "Beta") + 1 // 1-based disk byte offset (includes 3-byte BOM)
	if text, why, err := hover(ctx, ui.DefRequest{
		Path: "bom.go", Line: 1, Col: bomCol,
		Seen: filestore.Hash(sha256.Sum256([]byte(bomLine1Src))),
	}); err != nil || !strings.Contains(text, "func Beta() string") {
		t.Fatalf("BOM line 1 hover (disk col %d): text=%q why=%q err=%v", bomCol, text, why, err)
	}

	// 3. Emoji + CJK before identifier on same line: 1-based UTF-8 byte offset.
	emojiLine6 := "var G = /* 😀日本語 */ Gamma()"
	emojiCol := strings.Index(emojiLine6, "Gamma") + 1
	if text, why, err := hover(ctx, ui.DefRequest{
		Path: "emoji.go", Line: 6, Col: emojiCol,
		Seen: filestore.Hash(sha256.Sum256([]byte(emojiSrc))),
	}); err != nil || !strings.Contains(text, "GammaDoc says gamma.") {
		t.Fatalf("emoji/CJK hover (col %d): text=%q why=%q err=%v", emojiCol, text, why, err)
	}

	// 4. Delete and recreate crlf.go with identical bytes: still answers cleanly.
	p := filepath.Join(r.root, "crlf.go")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(crlfSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if text, why, err := hover(ctx, ui.DefRequest{
		Path: "crlf.go", Line: 6, Col: 9,
		Seen: filestore.Hash(sha256.Sum256([]byte(crlfSrc))),
	}); err != nil || !strings.Contains(text, "AlphaDoc says alpha.") {
		t.Fatalf("delete+recreate same bytes hover: text=%q why=%q err=%v", text, why, err)
	}
}

// TestZZRev4HoverSlotFallthroughNeverRunsConcurrentWithActiveHover guards
// hoverFunc's slot: when a waiting rest cancels at `case <-ctx.Done():` and
// falls through to hv.HoverAt without holding the slot, the production
// lookupwire + offGate + lookup.Service chain returns ctx.Err() immediately
// without running concurrently with the active hover or walking/sending.
func TestZZRev4HoverSlotFallthroughNeverRunsConcurrentWithActiveHover(t *testing.T) {
	r := newSlotRig(t)
	r.click(t)
	r.click(t)
	if err := <-r.rest(0); err != nil {
		t.Fatalf("ready: %v", err)
	}
	v2 := hoverSrc + "// edit for slot\n"
	if err := os.WriteFile(filepath.Join(r.root, "a.go"), []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	r.setHold(t, true)
	c0 := r.counts()
	first := r.rest(0)
	r.waitCount(t, 2, c0[2]+1)
	c1 := r.counts()

	// Fire 5 concurrent rests whose contexts cancel while waiting on the slot.
	var wg sync.WaitGroup
	var bad atomic.Int32
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
			defer cancel()
			at := slotAt
			at.Seen = filestore.Hash(sha256.Sum256([]byte(v2)))
			text, why, err := r.hover(ctx, at)
			if !errors.Is(err, context.DeadlineExceeded) || text != "" || why != "" {
				bad.Add(1)
			}
		}()
	}
	wg.Wait()
	if bad.Load() != 0 {
		r.setHold(t, false)
		<-first
		t.Fatalf("%d cancelled waiters did not return DeadlineExceeded cleanly", bad.Load())
	}
	if d := sub(r.counts(), c1); d != [3]int{} {
		r.setHold(t, false)
		<-first
		t.Fatalf("cancelled waiters walked/sent/hovered %v; want [0 0 0]", d)
	}
	r.setHold(t, false)
	if err := <-first; err != nil {
		t.Fatalf("first rest: %v", err)
	}
}

// TestZZRev4HoverSlotAndWithoutCancelDropsAnswerOnCancel guards that when a
// rest's context cancels after its HoverSend began (running on WithoutCancel),
// the rest receives ctx.Err() and never a non-empty hover answer, while the
// send finishes cleanly and a subsequent rest answers as-is with 0 extra walks.
func TestZZRev4HoverSlotAndWithoutCancelDropsAnswerOnCancel(t *testing.T) {
	r := newSlotRig(t)
	r.click(t)
	r.click(t)
	if err := <-r.rest(0); err != nil {
		t.Fatalf("ready: %v", err)
	}
	v2 := hoverSrc + "// edit cancel\n"
	if err := os.WriteFile(filepath.Join(r.root, "a.go"), []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	r.setHold(t, true)
	c0 := r.counts()

	ctx, cancel := context.WithCancel(context.Background())
	type out struct {
		text, why string
		err       error
	}
	ch := make(chan out, 1)
	go func() {
		at := slotAt
		at.Seen = filestore.Hash(sha256.Sum256([]byte(v2)))
		tx, why, err := r.hover(ctx, at)
		ch <- out{tx, why, err}
	}()
	r.waitCount(t, 2, c0[2]+1)
	cancel()
	r.setHold(t, false)
	got := <-ch
	if !errors.Is(got.err, context.Canceled) || got.text != "" || got.why != "" {
		t.Fatalf("cancelled after send begun: got %+v; want Canceled with empty text", got)
	}
	c1 := r.counts()
	if err := <-r.rest(0); err != nil {
		t.Fatalf("follow-up rest: %v", err)
	}
	if d := sub(r.counts(), c1); d != [3]int{0, 0, 1} {
		t.Fatalf("follow-up rest walks/sends/hovers = %v; want [0 0 1]", d)
	}
}
