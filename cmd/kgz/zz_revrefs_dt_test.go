//go:build darwin || cgo

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// rev-refs (R62): dt show --refs from a shell or an agent's script.

// R62: "one ref keeps the old behaviour (opens that file)". A script that
// runs dt show --refs "$@" works for two references and fails for one:
// one typed reference is read as a file of references, so b.go:5 is a
// usage error ("no such file"), and a whole-file reference b.go shows the
// references found inside b.go's text instead of b.go.
func TestZZRevRefsDtOneTypedRefOpensItsFile(t *testing.T) {
	x := startLive(t)
	env := map[string]string{sock.EnvSocket: x.sock, sock.EnvSession: "term-4"}
	var b strings.Builder
	for i := 1; i <= 9; i++ {
		fmt.Fprintf(&b, "b line %d\n", i)
	}
	os.WriteFile(filepath.Join(x.root, "b.go"), []byte(b.String()), 0o644)
	code, out, errs := x.dt(t, env, x.root, "show", "--refs", "b.go:5")
	if code != exitOK || x.l.W.Summary().File != "b.go" {
		t.Fatalf("one reference: exit %d, file %s, %q %q", code, x.l.W.Summary().File, out, errs)
	}
}

// DECISIONS ("dt show --refs"): "More than wire.MaxRefs references is
// refused, not cut", because a multibuffer with silent holes reads as
// "this is everything" (R48). dt show --refs FILE cuts: the client sends
// the first wire.MaxRefs, the editor shows them, and dt exits ok with a
// line on stdout an agent's script does not read.
func TestZZRevRefsDtFileOverMaxRefsIsCut(t *testing.T) {
	x := startLive(t)
	env := map[string]string{sock.EnvSocket: x.sock, sock.EnvSession: "term-5"}
	n := wire.MaxRefs + 1
	var f, refs strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&f, "line %d\n", i)
		fmt.Fprintf(&refs, "see big.go:%d\n", i)
	}
	os.WriteFile(filepath.Join(x.root, "big.go"), []byte(f.String()), 0o644)
	os.WriteFile(filepath.Join(x.root, "refs.txt"), []byte(refs.String()), 0o644)
	code, out, errs := x.dt(t, env, x.root, "show", "--refs", "refs.txt")
	if code == exitOK || x.l.W.Multibuffer() != nil {
		t.Fatalf("%d references: exit %d, multibuffer %v, %q %q", n, code, x.l.W.Multibuffer() != nil, firstLines(out, 3), errs)
	}
}

func firstLines(s string, n int) string {
	ls := strings.SplitN(s, "\n", n+1)
	if len(ls) > n {
		ls = ls[:n]
	}
	return strings.Join(ls, "\n")
}
