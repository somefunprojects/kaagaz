package giosurface

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font/gofont/gomonoitalic"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestHostFaceFixedCost is TestZZMemorySystemFontsFixedCost with the code
// face handed over as bytes (R47(4)): a host face is one more face in the
// collection, and loading it loads no fallback file, so a file with no
// fallback glyph stays within the same budget and no fallback file is
// parsed. A child process, as the fallback files are loaded once per
// process.
func TestHostFaceFixedCost(t *testing.T) {
	if os.Getenv("DT_MEM_HOST_CHILD") != "" {
		ed := view.NewEditor(view.NewDocument(strings.Repeat("func f() { return nil }\n", 1000), buffer.Options{}), port.FontSpec{Family: "Host Mono", Weight: 400, Size: 14})
		o, err := NewOffscreen(ed, OffscreenOptions{Width: 1100, Height: 800, Scale: 2, SystemFonts: true})
		if err != nil {
			t.Skipf("no offscreen GPU target: %v", err)
		}
		defer o.Release()
		if err := o.r.LoadFont(port.FontFile{Family: "Host Mono", Data: string(gomonoitalic.TTF)}); err != nil {
			t.Fatal(err)
		}
		for range 10 {
			o.Frame(time.Now())
			if err := o.win.Frame(&o.ops); err != nil {
				t.Fatal(err)
			}
		}
		fallback.Lock()
		for _, f := range fallback.files {
			if f.tried {
				t.Errorf("fallback file %s parsed for a file of ASCII in a host face", f.path)
			}
		}
		fallback.Unlock()
		heap, rss := heapInuseMB(), rssMB(t)
		t.Logf("heap %.0f MB, rss %.0f MB", heap, rss)
		if raceEnabled {
			// The race detector's shadow memory is resident too (311 MB
			// against 106 MB without it, 2026-11-21) and the Go heap is
			// the same either way: only the heap bound holds under it.
			t.Logf("race detector on: rss %.0f MB not held to 250 MB; heap bound still applies", rss)
			rss = 0
		}
		if heap > 150 || rss > 250 {
			t.Errorf("a host face with system fonts costs heap %.0f MB (want <= 150), rss %.0f MB (want <= 250)", heap, rss)
		}
		return
	}
	if runtime.GOOS != "darwin" || testing.Short() {
		t.Skip("darwin fallback fonts; not in -short")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestHostFaceFixedCost$", "-test.v")
	cmd.Env = append(os.Environ(), "DT_MEM_HOST_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Errorf("child: %v\n%s", err, out)
	} else if strings.Contains(string(out), "SKIP") {
		t.Skipf("child skipped:\n%s", out)
	} else {
		t.Logf("%s", out)
	}
}
