//go:build darwin || cgo

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// kgz review places and kgz review order against a live editor: a place
// printed is citable as is, an order is set and cleared, a bad stop is
// refused with its reason, and kgz review and kgz review text say what
// they said before, byte for byte.
func TestKgzReviewOrder(t *testing.T) {
	x := startLive(t)
	// a change to order: lines appended to the sample file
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
	code, places, errs := x.dt(t, nil, x.root, "review", "places")
	if code != exitOK || places == "" {
		t.Fatalf("places: %d %q %q", code, places, errs)
	}
	var stop string
	for _, l := range strings.Split(places, "\n") {
		f := strings.Split(l, "\t")
		if len(f) >= 3 && !strings.HasSuffix(f[2], "not a stop") {
			stop = f[0]
			break
		}
	}
	if stop == "" {
		t.Fatalf("no citable place in:\n%s", places)
	}
	file := filepath.Join(t.TempDir(), "order.txt")
	if err := os.WriteFile(file, []byte("# flow\nStart here.\n"+stop+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs := x.dt(t, nil, x.root, "review", "order", file)
	if code != exitOK || !strings.HasPrefix(out, "order set: 1 stops, 0 context\n") {
		t.Fatalf("order: %d %q %q", code, out, errs)
	}
	if _, textAfter, _ := x.dt(t, nil, x.root, "review", "text"); textAfter != textBefore {
		t.Fatal("kgz review text changed with an order set")
	}
	if code, out, _ := x.dt(t, nil, x.root, "review"); code != exitOK || out != "review shown\n" {
		t.Fatalf("kgz review: %d %q", code, out)
	}
	if err := os.WriteFile(file, []byte("nosuch/file.go:1-2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errs = x.dt(t, nil, x.root, "review", "order", file)
	if code != exitEditor || !strings.Contains(errs, "the order was not set (1 problem(s)):") || !strings.Contains(errs, "stop 1 (nosuch/file.go:1-2): ") {
		t.Fatalf("refusal: %d %q", code, errs)
	}
	if code, out, errs := x.dt(t, nil, x.root, "review", "order", "-"); code != exitOK || out != "order cleared\n" {
		t.Fatalf("clear: %d %q %q", code, out, errs)
	}
	if code, _, errs := x.dt(t, nil, x.root, "review", "order"); code != exitUsage || !strings.Contains(errs, "expects one FILE") {
		t.Fatalf("usage: %d %q", code, errs)
	}
}
