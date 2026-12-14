package front

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

// A cmd-click in a file gopls's build leaves out is answered "no package
// metadata for file" by a loaded gopls: the worktree must not stay
// "loading" (hover silent until a lookup in another file).
func TestNoMetaAnswerIsReady(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	fk.set("def.json", "ERR:no package metadata for file file:///x/a.go")
	h0 := newHooked(t, fk.options())
	h := h0.Handle(root, ModeGopls, nil)
	t.Cleanup(h.Release)
	if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, filepath.Join(root, "a.go"))); err == nil {
		t.Fatal("Definition answered; want gopls's error")
	}
	if st, hr := h.Status(), h.HoverReady(); st != StatusReady || hr != "" {
		t.Fatalf("after a no-metadata answer: status %q, HoverReady %q; want ready, \"\"", st, hr)
	}
}

// The same with stock gopls (not in -short), for each way a file is left
// out: a build tag in GOFLAGS, cgo off, another GOOS's file name.
func TestRealGoplsNoMetaAnswerIsReady(t *testing.T) {
	bin := realGopls(t)
	for _, c := range []struct {
		name, file, src string
		env             []string
	}{
		{"GOFLAGS tags", "t.go", "//go:build !mytag\n\npackage p\n\nfunc T() {}\n", []string{"GOFLAGS=-tags=mytag"}},
		{"cgo off", "c.go", "package p\n\nimport \"C\"\n\nfunc CF() {}\n", []string{"CGO_ENABLED=0"}},
		{"another GOOS", "x_plan9.go", "package p\n\nfunc W() {}\n", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := realTemp(t)
			write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
			write(t, filepath.Join(root, "go.mod"), "module example.com/p\n\ngo 1.21\n")
			write(t, filepath.Join(root, "a.go"), "package p\n\nfunc A() int { return 1 }\n")
			write(t, filepath.Join(root, c.file), c.src)
			h0 := newHooked(t, Options{Binary: bin, Env: append(os.Environ(), c.env...)})
			h := h0.Handle(root, ModeGopls, nil)
			t.Cleanup(h.Release)
			line := 1
			if c.file == "t.go" {
				line = 3
			}
			at := lookup.Loc{Path: filepath.Join(root, c.file), Line: line, Col: 9}
			_, err := h.Definition(context.Background(), at, snapOf(t, at.Path))
			t.Logf("Definition in %s: %v", c.file, err)
			if err == nil {
				t.Fatal("premise: gopls answered a file its build leaves out")
			}
			if st, hr := h.Status(), h.HoverReady(); st != StatusReady || hr != "" {
				t.Fatalf("status %q, HoverReady %q after gopls's answer %v; want ready, \"\"", st, hr, err)
			}
		})
	}
}

// Rename's copy of the same: a rename asked first, in a file the build
// leaves out, must not leave the worktree "loading" either.
func TestRealGoplsNoMetaRenameIsReady(t *testing.T) {
	bin := realGopls(t)
	root := realTemp(t)
	write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(root, "go.mod"), "module example.com/p\n\ngo 1.21\n")
	write(t, filepath.Join(root, "a.go"), "package p\n\nfunc A() int { return 1 }\n")
	write(t, filepath.Join(root, "x_plan9.go"), "package p\n\nfunc W() {}\n")
	h0 := newHooked(t, Options{Binary: bin})
	h := h0.Handle(root, ModeGopls, nil)
	t.Cleanup(h.Release)
	at := lookup.Loc{Path: filepath.Join(root, "x_plan9.go"), Line: 3, Col: 6}
	_, err := h.Rename(context.Background(), at, snapOf(t, at.Path), "W2")
	t.Logf("Rename in x_plan9.go: %v", err)
	if err == nil || !noMeta(errors.Unwrap(err)) {
		t.Skipf("premise: gopls did not answer the rename \"no package metadata\": %v", err)
	}
	if st, hr := h.Status(), h.HoverReady(); st != StatusReady || hr != "" {
		t.Fatalf("status %q, HoverReady %q after gopls's answer %v; want ready, \"\"", st, hr, err)
	}
}
