//go:build darwin || cgo

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// kgz review order --all: the flag before or after FILE, the order set as
// without it; kgz review text stays as it was, byte for byte; --all alone
// is a usage error.
func TestKgzReviewOrderAll(t *testing.T) {
	x := startLive(t)
	g := filepath.Join(x.root, "geometry.go")
	b, err := os.ReadFile(g)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(g, append(b, "\n// Ordered is new.\nfunc Ordered() {}\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := x.dt(t, nil, x.root, "review"); code != exitOK || out != "review shown\n" {
		t.Fatalf("kgz review: %d %q", code, out)
	}
	for end := time.Now().Add(20 * time.Second); len(x.l.W.ReviewItems()) == 0 || x.l.W.Busy(); {
		if time.Now().After(end) {
			t.Fatal("no review of the change")
		}
		x.off.Frame(time.Now())
		time.Sleep(2 * time.Millisecond)
	}
	_, textBefore, _ := x.dt(t, nil, x.root, "review", "text")
	file := filepath.Join(t.TempDir(), "order.txt")
	if err := os.WriteFile(file, []byte("geometry.go:1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"review", "order", "--all", file}, {"review", "order", file, "--all"}} {
		code, out, errs := x.dt(t, nil, x.root, args...)
		if code != exitOK || !strings.HasPrefix(out, "order set: 1 stops, 1 context\n") || strings.Contains(out, " more: ") {
			t.Fatalf("%v: %d %q %q", args, code, out, errs)
		}
	}
	if _, textAfter, _ := x.dt(t, nil, x.root, "review", "text"); textAfter != textBefore {
		t.Fatal("kgz review text changed with an order set")
	}
	if code, _, errs := x.dt(t, nil, x.root, "review", "order", "--all"); code != exitUsage || !strings.Contains(errs, "expects one FILE") {
		t.Fatalf("usage: %d %q", code, errs)
	}
}
