package serve

// Passing guard tests for hover send on a rest (89be0c609), end-to-end with
// real gopls and through hoverFunc's slot + front overlay refusal.

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// TestZZRev2HoverRealGoplsWriteBetweenRest2And3AndCols guards with real gopls:
//   - five rests with a write before rest 1 and a second write between rest 2
//     and rest 3 (2 walks total, answers track v1 then v2);
//   - tabs, non-ASCII prefix, CRLF, and last-column positions agree between
//     index.IdentAt and goplsclient UTF-16 conversion.
func TestZZRev2HoverRealGoplsWriteBetweenRest2And3AndCols(t *testing.T) {
	src1 := "package p\r\n" +
		"\r\n" +
		"// Hello v1 doc.\r\n" +
		"func Hello() int { return 1 }\r\n" +
		"\r\n" +
		"\tvar αβ = Hello()\r\n" // line 6: \t(1) v(2) a(3) r(4) ' '(5) α(6,7) β(8,9) ' '(10) =(11) ' '(12) H(13) e(14) l(15) l(16) o(17)
	src2 := strings.Replace(src1, "Hello v1 doc.", "Hello v2 doc.", 1)

	r := newFastRepo(t, map[string]string{"go.mod": afMod, "a.go": src1})
	hover := hoverFunc(r.l, func() []ui.Unsaved { return nil })
	h1 := filestore.Hash(sha256.Sum256([]byte(src1)))
	atStart := ui.DefRequest{Path: "a.go", Line: 6, Col: 13, Name: "Hello", Seen: h1}
	atLast := ui.DefRequest{Path: "a.go", Line: 6, Col: 17, Name: "Hello", Seen: h1}
	atNonASCII := ui.DefRequest{Path: "a.go", Line: 6, Col: 6, Name: "αβ", Seen: h1}

	warmRealHover(t, r, hover, atStart, "Hello v1 doc.")

	// Check tabs + non-ASCII prefix + CRLF + last column against real gopls.
	ctx := context.Background()
	if text, why, err := hover(ctx, atLast); err != nil || !strings.Contains(text, "Hello v1 doc.") {
		t.Fatalf("last col of Hello on CRLF+tab+non-ASCII line: text=%q why=%q err=%v", text, why, err)
	}
	if text, why, err := hover(ctx, atNonASCII); err != nil || !strings.Contains(text, "var αβ int") {
		t.Fatalf("non-ASCII ident αβ: text=%q why=%q err=%v", text, why, err)
	}

	// Write v1b before rest 1, check rests 1 & 2 (1 walk), write v2 between rest 2 and 3, check rests 3..5 (2 walks total).
	src1b := strings.Replace(src1, "Hello v1 doc.", "Hello v1b doc.", 1)
	r.put("a.go", src1b)
	atStart.Seen = filestore.Hash(sha256.Sum256([]byte(src1b)))
	walks0 := r.ws.Stats().Refreshes
	for i := range 2 {
		text, why, err := hover(ctx, atStart)
		if err != nil || !strings.Contains(text, "Hello v1b doc.") {
			t.Fatalf("rest %d after v1b: text=%q why=%q err=%v", i+1, text, why, err)
		}
	}
	if w := r.ws.Stats().Refreshes - walks0; w != 1 {
		t.Fatalf("rests 1..2 walked %d times, want 1", w)
	}

	r.put("a.go", src2)
	atStart.Seen = filestore.Hash(sha256.Sum256([]byte(src2)))
	for i := range 3 {
		text, why, err := hover(ctx, atStart)
		if err != nil || !strings.Contains(text, "Hello v2 doc.") {
			t.Fatalf("rest %d after v2: text=%q why=%q err=%v", i+3, text, why, err)
		}
	}
	if w := r.ws.Stats().Refreshes - walks0; w != 2 {
		t.Fatalf("rests 1..5 with write between 2 and 3 walked %d times, want 2", w)
	}
}

type hookHoverLookups struct {
	lookupwire.Lookups
	hv     lookupwire.Hover
	before func()
}

func (h hookHoverLookups) HoverAt(ctx context.Context, path string, line, col int, seen [32]byte) (string, string, error) {
	if h.before != nil {
		h.before()
	}
	return h.hv.HoverAt(ctx, path, line, col, seen)
}

// TestZZRev2HoverSlotDirtyAfterSecondCheckFrontRefuses guards that when an
// overlay opens in the front AFTER hoverFunc's post-slot dirty() check passes
// and BEFORE HoverSend reaches send, the front's own overlay check refuses
// "unsaved buffer" with 0 didChangeWatchedFiles sends and 0 textDocument/hover
// RPCs.
func TestZZRev2HoverSlotDirtyAfterSecondCheckFrontRefuses(t *testing.T) {
	r := newSlotRig(t)
	r.click(t)
	r.click(t)
	if err := <-r.rest(0); err != nil {
		t.Fatalf("ready: %v", err)
	}
	edited := hoverSrc + "// edited\n"
	if err := os.WriteFile(filepath.Join(r.root, "a.go"), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	opened := false
	wrapped := hookHoverLookups{
		Lookups: r.l,
		hv:      r.l.(lookupwire.Hover),
		before: func() {
			if !opened {
				opened = true
				if err := r.h.Open(filepath.Join(r.root, "b.go"), 1, "package p\n\nvar B = 1\n"); err != nil {
					t.Errorf("open overlay: %v", err)
				}
			}
		},
	}
	// hoverFunc sees clean before and after acquiring the slot; overlay opens
	// right before HoverAt reaches the front's send.
	hover := hoverFunc(wrapped, func() []ui.Unsaved { return nil })
	c0 := r.counts()
	at := slotAt
	at.Seen = filestore.Hash(sha256.Sum256([]byte(edited)))
	text, why, err := hover(context.Background(), at)
	if err != nil || text != "" || why != "unsaved buffer" {
		t.Fatalf("dirty after post-slot check: text=%q why=%q err=%v, want silent %q", text, why, err, "unsaved buffer")
	}
	d := sub(r.counts(), c0)
	if d[1] != 0 || d[2] != 0 {
		t.Fatalf("front sent despite overlay: sends=%d hovers=%d (walks=%d); want 0 sends and 0 hovers", d[1], d[2], d[0])
	}
}
