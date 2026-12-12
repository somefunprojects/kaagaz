package main

// Reviewer tests (rev-mech). Each case is a way a host's code drops the error of a
// watched Close/Sleep that the scan's promise covers ("fails on a dropped error ... in any
// module's Go code"); each line marked WANT must be reported.

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const zzRevMechCases = `package c

import (
	"io"

	"example.com/plant/p"
)

func ifaceDrop(e *p.Ed) {
	var c io.Closer = e
	c.Close() // WANT interface
}

func closeAny[T interface{ Close() error }](x T) {
	x.Close() // WANT generic (closeAny(&p.Ed{}) below)
}

func useGeneric() { closeAny(&p.Ed{}) }

func methodValue(e *p.Ed) {
	cl := e.Close
	cl() // WANT method value
}

func varBlank(e *p.Ed) {
	var _ = e.Close() // WANT var _ =
}

func multiBlank(e *p.Ed) {
	_, _ = e.Close(), e.Sleep() // WANT multi-assign to _
}

func emptyIf(e *p.Ed) {
	if err := e.Close(); err != nil { // WANT compared, then ignored
	}
}
`

func TestZZRevMechDropShapes(t *testing.T) {
	dir := plant(t, map[string]string{"c/c.go": zzRevMechCases})
	out, _ := scan(t, dir)
	for i, line := range strings.Split(zzRevMechCases, "\n") {
		_, what, ok := strings.Cut(line, "// WANT ")
		if !ok {
			continue
		}
		if !strings.Contains(out, fmt.Sprintf("c.go:%d:", i+1)) {
			t.Errorf("c/c.go:%d: a dropped error (%s) is not reported", i+1, what)
		}
	}
	if t.Failed() {
		t.Logf("scan output:\n%s", out)
	}
}

// A file for another OS (the host's harness builds for more than darwin) drops the error.
func TestZZRevMechOtherOSFileIsScanned(t *testing.T) {
	other := "linux"
	if runtime.GOOS == "linux" {
		other = "darwin"
	}
	src := "//go:build " + other + "\n\npackage q\n\nimport \"example.com/plant/p\"\n\nfunc quit(e *p.Ed) {\n\te.Close()\n}\n"
	dir := plant(t, map[string]string{
		"q/q.go":       "package q\n\nimport \"example.com/plant/p\"\n\nfunc ok(e *p.Ed) error { return e.Close() }\n",
		"q/q_other.go": src,
	})
	out, rc := scan(t, dir)
	if rc != 1 || !strings.Contains(out, "q_other.go:8:") {
		t.Fatalf("a drop in a //go:build %s file: exit %d, want 1 with q_other.go:8\n%s", other, rc, out)
	}
}

// The test-file ratchet counts per file, so a new drop hides behind an old one that was
// fixed in the same change: the file still has 1.
func TestZZRevMechRatchetSwapIsCaught(t *testing.T) {
	before := "package use\n\nimport (\n\t\"example.com/plant/p\"\n\t\"testing\"\n)\n\nfunc TestOld(t *testing.T) {\n\te := &p.Ed{}\n\te.Close()\n}\n"
	dir := plant(t, map[string]string{"use/use_test.go": before})
	base := filepath.Join(dir, "base")
	os.WriteFile(base, []byte("use/use_test.go TestOld p.Ed.Close 1\n"), 0o644)
	if out, rc := scan(t, dir, "-baseline", base); rc != 0 {
		t.Fatalf("setup: baseline of 1 should pass the old drop: exit %d\n%s", rc, out)
	}
	after := strings.Replace(before, "\te.Close()\n}\n", "\tif err := e.Close(); err != nil {\n\t\tt.Fatal(err)\n\t}\n}\n\nfunc TestNew(t *testing.T) {\n\te := &p.Ed{}\n\te.Sleep()\n}\n", 1)
	os.WriteFile(filepath.Join(dir, "use/use_test.go"), []byte(after), 0o644)
	out, rc := scan(t, dir, "-baseline", base)
	if rc != 1 {
		t.Fatalf("the old drop fixed and a new one added in another test: exit %d, want 1 (the new drop at use_test.go:17 is not the baselined one)\n%s", rc, out)
	}
}

// A whole-file snippet in a ```golang fence is a Go block too.
func TestZZRevMechGolangFence(t *testing.T) {
	dir := plant(t, map[string]string{
		"doc.md": "# Doc\n\n```golang\npackage main\n\nimport \"example.com/plant/p\"\n\nfunc main() {\n\te := &p.Ed{}\n\te.Close()\n}\n```\n",
	})
	out, rc := scan(t, dir, "-strict=false")
	if rc != 1 || !strings.Contains(out, "doc.md:10:") {
		t.Fatalf("a drop in a ```golang block: exit %d, want 1 with doc.md:10\n%s", rc, out)
	}
}
