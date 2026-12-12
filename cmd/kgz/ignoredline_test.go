package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/ui"
)

// R104 in `kgz review text`: a 10,000-file ignored tree is one count line,
// not a row per file (the host's round 2: a 9,799-file ignored tree listed
// every file with its content, and the text failed "larger than a frame").
func TestDtReviewTextIgnoredTree(t *testing.T) {
	x := startLive(t)
	write := func(p, s string) {
		full := filepath.Join(x.root, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "zzbuild/\n")
	for i := range 10000 {
		write(fmt.Sprintf("zzbuild/d%02d/o%05d.o", i%50, i), "obj\n")
	}
	write(ui.Sample, "changed\n")
	if code, _, errs := x.dt(t, nil, x.root, "review"); code != exitOK {
		t.Fatalf("dt review: %d %q", code, errs)
	}
	x.reviewBuilt(t)
	n := x.l.W.ReviewLoads()
	x.l.W.Run(x.off, ui.CmdReviewReload)
	for end := time.Now().Add(60 * time.Second); x.l.W.ReviewLoads() <= n || x.l.W.Busy(); {
		if time.Now().After(end) {
			t.Fatal("the reload did not land")
		}
		x.off.Frame(time.Now())
		time.Sleep(2 * time.Millisecond)
	}
	code, out, errs := x.dt(t, nil, x.root, "review", "text")
	if code != exitOK || out != display.Safe(x.l.W.ReviewText()) {
		t.Fatalf("exit %d, %q", code, errs)
	}
	if strings.Contains(out, "zzbuild/d") {
		t.Errorf("review text lists ignored files:\n%.2000s", out)
	}
	lines := regexp.MustCompile(`(?m)^.*ignored paths? (is|are) not shown.*$`).FindAllString(out, -1)
	if len(lines) != 1 || !strings.Contains(lines[0], "1 ignored path is not shown") || !strings.Contains(lines[0], "zzbuild/ (folder)") {
		t.Errorf("want one ignored line; got %q in:\n%.2000s", lines, out)
	}
	if n := strings.Count(out, "\n"); n > 300 {
		t.Errorf("review text is %d lines", n)
	}
}
