package goscan

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view/syntax"
)

func denseUnderMaxBytes(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("package gen\nfunc f(a, b, c, d int) int {\n")
	for b.Len() < syntax.MaxBytes-1000 {
		b.WriteString("\ta = f(a, b) + g(c, d) + x.y + z.w\n")
	}
	b.WriteString("\treturn a\n}\n")
	src := b.String()
	if len(src) > syntax.MaxBytes {
		t.Fatalf("premise: %d > MaxBytes %d", len(src), syntax.MaxBytes)
	}
	return src
}

// Restatement of TestZZGC_UnderMaxBytesKeepsColours on a fake clock: even when
// machine load pushes two consecutive scans of a valid Go file below
// syntax.MaxBytes (1 MiB) over syntax.SlowScan, colours are only paused with
// backoff and return once a retry scan completes under budget.
func TestUnderMaxBytesRecoversAfterSlowScans(t *testing.T) {
	src := denseUnderMaxBytes(t)

	var mu sync.Mutex
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	scanDur := syntax.SlowScan + 10*time.Millisecond

	buf := buffer.New(rope.FromString(src), buffer.Options{})
	svc := syntax.NewService(Source{})
	svc.SetClock(
		func() time.Time { mu.Lock(); defer mu.Unlock(); return now },
		func() time.Duration { mu.Lock(); defer mu.Unlock(); return scanDur },
	)
	svc.SetAfter(func(time.Duration, func()) func() { return func() {} })
	defer svc.Forget(buf)

	// Two slow scans under simulated load pause colours.
	svc.Tokens(buf, "gen.go")
	svc.Wait(buf)
	if tk := svc.Tokens(buf, "gen.go"); tk == nil {
		t.Fatalf("paused after one slow scan: %q", svc.Note(buf))
	}

	snap := buf.Snapshot()
	n := snap.Text().Len()
	cs, err := change.New(n, change.Replace{Start: n, End: n, Text: "// edit\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buf.Apply(buffer.Tx{Actor: 1, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}

	svc.Tokens(buf, "gen.go")
	svc.Wait(buf)

	if tk := svc.Tokens(buf, "gen.go"); tk != nil {
		t.Fatalf("expected pause after two slow scans, got %v", tk)
	}
	if got, want := svc.Note(buf), "colours paused · retry in 5s"; got != want {
		t.Fatalf("note = %q, want %q", got, want)
	}

	// After the 5s pause and load subsiding, retry restores real goscan tokens.
	mu.Lock()
	now = now.Add(5 * time.Second)
	scanDur = 10 * time.Millisecond
	mu.Unlock()

	svc.Tokens(buf, "gen.go")
	svc.Wait(buf)

	tk := svc.Tokens(buf, "gen.go")
	if tk == nil || tk.Rev() != buf.Snapshot().Rev() {
		t.Fatalf("colours did not return after retry for valid %d-byte Go file: tk=%v note=%q",
			len(src), tk, svc.Note(buf))
	}
	if got := svc.Note(buf); got != NoteLexical {
		t.Fatalf("note = %q, want %q", got, NoteLexical)
	}
	var kw bool
	tk.Spans(0, len("package"), func(sp syntax.Span) {
		if sp.From == 0 && sp.To == len("package") && sp.Class == syntax.Keyword {
			kw = true
		}
	})
	if !kw {
		t.Fatal("restored tokens missing 'package' keyword span")
	}
}

// Speed promise from TestZZGC_UnderMaxBytesKeepsColours, isolated from
// colours on/off: scanning a dense valid Go file just under syntax.MaxBytes
// (1 MiB, lexical-only above ClassBytes) stays under syntax.SlowScan scaled by
// internal/loadbudget. Listed in scripts/check.serial so it runs alone.
func TestScanUnderMaxBytesSpeed(t *testing.T) {
	if raceEnabled {
		t.Skip("wall-clock speed budget does not apply under -race")
	}
	loadbudget.Watch(t)
	src := denseUnderMaxBytes(t)
	buf := buffer.New(rope.FromString(src), buffer.Options{})
	snap := buf.Snapshot()

	t0 := time.Now()
	tk, err := (Source{}).Scan(context.Background(), snap, nil)
	took := time.Since(t0)
	if err != nil || tk == nil {
		t.Fatalf("Scan failed: tk=%v err=%v", tk, err)
	}
	budget := loadbudget.Budget(syntax.SlowScan)
	t.Logf("scan of %d bytes: %v (budget %v, factor %.2fx)", len(src), took, budget, loadbudget.Factor())
	if took > budget {
		t.Fatalf("scan of %d bytes took %v, over load-calibrated budget %v (factor %.2fx)",
			len(src), took, budget, loadbudget.Factor())
	}
}
