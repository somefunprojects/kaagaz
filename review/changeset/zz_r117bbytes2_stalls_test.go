package changeset_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// R117 B review 2, question 1: gitguard.Stall bounds one cat-file
// process, but readAll asks each object store (the top's, each
// submodule's) in turn. A repository whose top and four submodules each
// hold a FIFO at objects/info/alternates holds the load 3 s per store:
// about 15 s, where the promise is "never a stall longer than about 3 s
// from a hostile repository" and the object reader alone is not held.
func TestZZR117BBytes2StallsAddUpPerStore(t *testing.T) {
	needGit(t)
	dir := t.TempDir()
	top := filepath.Join(dir, "top")
	r117bGit(t, dir, "init", "-q", "-b", "main", top)
	write := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const subs = 4
	write(filepath.Join(top, "a.txt"), "top one\n")
	for k := range subs {
		lib := filepath.Join(dir, fmt.Sprintf("lib%d", k))
		r117bGit(t, dir, "init", "-q", "-b", "main", lib)
		write(filepath.Join(lib, "l.txt"), "lib one\n")
		r117bGit(t, lib, "add", "-A")
		r117bGit(t, lib, "commit", "-q", "-m", "lib")
		r117bGit(t, top, "-c", "protocol.file.allow=always", "submodule", "add", "-q", lib, fmt.Sprintf("lib%d", k))
	}
	r117bGit(t, top, "add", "-A")
	r117bGit(t, top, "commit", "-q", "-m", "base")
	write(filepath.Join(top, "a.txt"), "top two\n")
	fifos := []string{filepath.Join(top, ".git", "objects", "info", "alternates")}
	for k := range subs {
		write(filepath.Join(top, fmt.Sprintf("lib%d", k), "l.txt"), "lib two\n")
		fifos = append(fifos, filepath.Join(top, ".git", "modules", fmt.Sprintf("lib%d", k), "objects", "info", "alternates"))
	}
	for _, f := range fifos {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(f, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	load := func(o changeset.Options) (time.Duration, map[string]string) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		start := time.Now()
		o.Git = gitsource.Git
		cs, err := changeset.Load(ctx, top, "HEAD", "", o)
		took := time.Since(start)
		if err != nil {
			t.Fatalf("load: %v (after %v)", err, took)
		}
		old := map[string]string{}
		for _, fc := range cs.Files {
			if fc.OldPath != "" {
				old[fc.OldPath] = string(fc.Old.Data)
			}
		}
		return took, old
	}
	objTook, objOld := load(changeset.Options{})
	if objOld["lib0/l.txt"] != "lib one\n" || objOld["a.txt"] != "top one\n" {
		t.Skipf("the object reader's load does not read through these FIFOs (%q, %v)", objOld, objTook)
	}
	gitTook, gitOld := load(changeset.Options{BaseBlobs: gitguard.Blobs})
	if fmt.Sprint(gitOld) != fmt.Sprint(objOld) {
		t.Errorf("base bytes %q with git's reader, %q without", gitOld, objOld)
	}
	if gitTook > objTook+gitguard.Stall+2*time.Second {
		t.Errorf("load with git's reader took %v (%d stores, each with a FIFO); without it %v: stalls add up store by store", gitTook, len(fifos), objTook)
	}
}
