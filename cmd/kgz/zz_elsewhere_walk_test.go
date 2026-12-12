package main

// kgz def and kgz refs in a second process on the repo (R49a,
// ErrElsewhere): the index's answer by name, its notes and footer, exit 0.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/wire"
)

type elsewhereAnswerer struct{}

func (elsewhereAnswerer) Definition(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, lookup.ErrElsewhere
}

func (elsewhereAnswerer) References(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, lookup.ErrElsewhere
}

func TestZZElsewhereDefRefsOutput(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"go.mod": "module p\n", "a.go": "package p\n\nfunc use() { Helper() }\n", "b.go": "package p\n\nfunc Helper() {}\n"} {
		if err := os.WriteFile(filepath.Join(top, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	lk := lookupwire.New(lookup.New(ws, elsewhereAnswerer{}), nil)
	const def = "code (1)\nb.go:3:6: func Helper() {}\nnote: definitions from Go files only (go/parser), matched by name\n"
	for cmd, want := range map[string]string{
		"def":  def + "answered by index: lookup is served by the other window on this repo\n",
		"refs": def + "answered by index: " + lookup.NoteRefsElsewhere + "\n",
	} {
		ask := lk.Def
		if cmd == "refs" {
			ask = lk.Refs
		}
		res, err := ask(context.Background(), wire.SymbolRequest{Name: "Helper"})
		if err != nil {
			t.Fatal(err)
		}
		env, dir := serveFake(t, &lookupEditor{Hub: wire.NewHub(nil), res: res})
		code, out, errs := runDt(env, dir, cmd, "Helper")
		if code != exitOK || out != want {
			t.Fatalf("kgz %s: exit %d\n%q\nwant\n%q\nstderr %q", cmd, code, out, want, errs)
		}
	}
}
