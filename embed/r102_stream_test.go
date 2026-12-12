package embed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
)

// composed says whether the review pane shows a built composite (not the
// loading note), read on the view's goroutine.
func (fr *freezeRig) composed() bool {
	ok := false
	fr.sf.on(func(port.Client, port.Host) {
		if ws := fr.ed.cl.ws.Load(); ws != nil {
			ok = ws.ReviewComposite().Doc != nil
		}
	})
	return ok
}

// TestR102ReviewAppearsUnderAReloadStream replaces the idle assertion of
// TestZZRevR102HReloadStreamStarvation (manager ruling 2026-11-26: Busy
// stays true while a load is always in flight, which is honest). Under the
// same stream (an agent writing a file every 15 ms, FileChanged each time,
// cmd-R every other time) the review appears (a built composite on screen)
// within streamAppears, its
// coverage line saying it was read while files changed; once the stream
// stops the workspace is idle within streamSettles. No UI-thread call goes
// over the budget meanwhile.
func TestR102ReviewAppearsUnderAReloadStream(t *testing.T) {
	loadbudget.Watch(t)
	const streamAppears, streamSettles = 8 * time.Second, 20 * time.Second
	root, head := freezeRepo(t, 800, 10)
	fr := newFreezeRig(t, Options{Root: root, Base: head})
	fr.openFile(t, "a.go")
	// a review not shown does no work (hidden-review gate, 2026-11-26): the
	// person looks at it, as this promise is about the review appearing
	fr.host("Run(review pane)", func() { _ = fr.ed.Run(CmdReviewPane) })
	target := filepath.Join(root, "pkg000", "sub00", "f00000.go")
	start := time.Now()
	appeared, cov := time.Duration(0), ""
	reloads := 0
	for i := 0; time.Since(start) < streamAppears+2*time.Second; i++ {
		if err := os.WriteFile(target, []byte(freezeGoFile(0, i+10, 10)), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = fr.ed.FileChanged("pkg000/sub00/f00000.go")
		if i%2 == 0 {
			fr.host("Run(reload)", func() { _ = fr.ed.Run(CmdReviewReload) })
			reloads++
		}
		fr.scroll(1, 0)
		if appeared == 0 && fr.composed() {
			appeared, cov = time.Since(start), fr.coverage()
		}
		if appeared > 0 && time.Since(start) > appeared+loadbudget.Budget(time.Second) {
			break // a second of the stream with the review shown
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Logf("reload stream: %d reloads; the review appeared after %v: %q", reloads, appeared.Round(time.Millisecond), cov)
	if appeared == 0 || appeared > loadbudget.Budget(streamAppears) {
		t.Fatalf("under the stream the review did not appear within %v (appeared after %v; coverage %q)", streamAppears, appeared, fr.coverage())
	}
	if !strings.Contains(cov, "read while files were changing") {
		t.Errorf("the review shown under the stream does not say it was read while files changed: %q", cov)
	}
	stopped := time.Now()
	for !fr.idle() {
		if time.Since(stopped) > loadbudget.Budget(streamSettles) {
			t.Fatalf("not idle %v after the stream stopped (coverage %q)", streamSettles, fr.coverage())
		}
		fr.scroll(1, 0)
		time.Sleep(20 * time.Millisecond)
	}
	t.Logf("idle %v after the stream stopped; coverage %q", time.Since(stopped).Round(time.Millisecond), fr.coverage())
	fr.requireUnder(t, "a reload stream", 0)
}
