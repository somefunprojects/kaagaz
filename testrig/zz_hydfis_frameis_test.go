package testrig

import (
	"fmt"
	"strings"
	"testing"
)

// A scenario whose wrapped review item has <= 64 lines (one frame of measureWraps)
// and a tick below it: frame-is returns while ticks/heights are still unsettled.
func TestZZHydFisFrameIsSettlesShortWrappedReview(t *testing.T) {
	var file strings.Builder
	file.WriteString("package a\n\nfunc f() {\n")
	long := "\t// " + strings.Repeat("word ", 25)
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&file, "%s %d\n", long, i)
	}
	file.WriteString("}\n")
	text := "size 150 30\nloop a.go\n\ngoto \"}\"\nkey end\ntype \" // tail\"\nkey cmd-s\nwait modified == false\nwait idle\nwait items == 1\n" +
		"code-goto \"// tail\"\nkey cmd-alt-=\nframe-is check\n\n-- a.go --\n" + file.String()
	sc, err := ParseText("short-wrap-settle.txt", text)
	if err != nil {
		t.Fatal(err)
	}
	r := &run{t: t, sc: sc, o: Options{WaitFor: 20e9}, dir: t.TempDir(), cols: 100, rows: 30, gate: newReadGate()}
	defer r.close()
	for _, l := range sc.Lines {
		if l.Words[0] == "frame-is" {
			if err := r.settle(); err != nil {
				t.Fatalf("settle: %v", err)
			}
			before := r.dump()
			r.frame()
			after := r.dump()
			if before != after {
				t.Fatalf("frame-is settled prematurely: frame changed on next paint:\n%s", Diff(before, after))
			}
			return
		}
		if err := r.do(l); err != nil {
			t.Fatalf("%s: %v", l.Raw, err)
		}
	}
}

// A scenario with > settleFrames*64 wrapped lines in an open kept editor:
// measureWraps makes 64-line progress every frame, yet settle() aborts at 256
// frames saying "they never settle".
func TestZZHydFisFrameIsLargeWrappedListDoesNotAbortAt256(t *testing.T) {
	var file strings.Builder
	file.WriteString("package a\n")
	long := "// " + strings.Repeat("word ", 20)
	for i := 0; i < 17000; i++ {
		fmt.Fprintf(&file, "%s %d\n", long, i)
	}
	text := "size 120 30\nloop a.go\n\ngoto \"package a\"\nkey end\ntype \" \"\nkey cmd-s\nwait modified == false\nwait idle\nwait items == 1\ncode-goto \"package a\"\nkey cmd-alt-=\nframe-is check\n\n-- a.go --\n" + file.String()
	sc, err := ParseText("large-wrap-settle.txt", text)
	if err != nil {
		t.Fatal(err)
	}
	r := &run{t: t, sc: sc, o: Options{WaitFor: 20e9}, dir: t.TempDir(), cols: 100, rows: 30, gate: newReadGate()}
	defer r.close()
	for _, l := range sc.Lines {
		err := r.do(l)
		if l.Words[0] == "frame-is" {
			if err != nil && strings.Contains(err.Error(), "never settle") {
				t.Fatalf("frame-is aborted a converging wrapped list at settleFrames: %v", err)
			}
			return
		}
		if err != nil {
			t.Fatalf("%s: %v", l.Raw, err)
		}
	}
}
