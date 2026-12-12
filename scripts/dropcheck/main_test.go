package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// plant writes a throwaway module example.com/plant whose package p has a type Ed with
// Close and Sleep that return errors (the stand-in for embed.Editor), and returns its
// directory. files maps a path to its text.
func plant(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	all := map[string]string{
		"go.mod": "module example.com/plant\n\ngo 1.22\n",
		"p/p.go": `package p

type Ed struct{}

func (*Ed) Close() error { return nil }
func (*Ed) Sleep() error { return nil }

// Other is not watched: its Close may be dropped.
type Other struct{}

func (*Other) Close() error { return nil }

// Wrapper reaches Ed's methods by promotion.
type Wrapper struct{ *Ed }
`,
	}
	for k, v := range files {
		all[k] = v
	}
	for rel, text := range all {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func scan(t *testing.T, dir string, extra ...string) (string, int) {
	t.Helper()
	var out bytes.Buffer
	args := append([]string{"-root", dir, "-watch", "example.com/plant/p.Ed", "-strict"}, extra...)
	rc := run(args, &out)
	return out.String(), rc
}

// Every way of dropping the error is found, each at its line; checked uses, other
// types and the allow comment are not.
func TestPlantedDropsAreFound(t *testing.T) {
	dir := plant(t, map[string]string{"use/use.go": `package use

import "example.com/plant/p"

func f(e *p.Ed, o *p.Other, w p.Wrapper) error {
	e.Close()                       // line 6: statement
	defer e.Sleep()                 // line 7: defer
	go e.Close()                    // line 8: go
	_ = e.Close()                   // line 9: blank
	w.Close()                       // line 10: promoted method
	func() { e.Close() }()          // line 11: inside a closure
	o.Close()                       // fine: not a watched type
	if err := e.Close(); err != nil { // fine
		return err
	}
	e.Close() // close error checked elsewhere: the caller's defer reports it
	return e.Sleep()
}
`})
	out, rc := scan(t, dir)
	if rc != 1 {
		t.Fatalf("exit %d, want 1\n%s", rc, out)
	}
	for _, line := range []int{6, 7, 8, 9, 10, 11} {
		if !strings.Contains(out, "use/use.go:"+strconv.Itoa(line)+":") {
			t.Errorf("drop at line %d not reported:\n%s", line, out)
		}
	}
	for _, line := range []int{12, 13, 16} {
		if strings.Contains(out, "use/use.go:"+strconv.Itoa(line)+":") {
			t.Errorf("line %d reported but is fine:\n%s", line, out)
		}
	}
	if !strings.Contains(out, "6 new drops") || !strings.Contains(out, "1 allowed by comment") {
		t.Errorf("summary wrong:\n%s", out)
	}
}

// A comment with no reason does not allow anything.
func TestAllowCommentNeedsAReason(t *testing.T) {
	dir := plant(t, map[string]string{"use/use.go": `package use

import "example.com/plant/p"

func f(e *p.Ed) {
	e.Close() // close error checked elsewhere:
	e.Close() // checked elsewhere
}
`})
	out, rc := scan(t, dir)
	if rc != 1 || !strings.Contains(out, "2 new drops") {
		t.Fatalf("exit %d, want 1 with 2 drops\n%s", rc, out)
	}
}

// A drop in a doc snippet that imports the watched package is found; a fragment and a
// snippet that does not import it are not looked at.
func TestPlantedDropInADocSnippet(t *testing.T) {
	dir := plant(t, map[string]string{
		"doc.md":     "# Doc\n\ntext\n\n```go\npackage main\n\nimport \"example.com/plant/p\"\n\nfunc main() {\n\te := &p.Ed{}\n\te.Close()\n}\n```\n\n```go\ne.Close() // a fragment\n```\n",
		"use/use.go": "package use\n\nimport \"example.com/plant/p\"\n\nfunc f(e *p.Ed) error { return e.Close() }\n",
	})
	out, rc := scan(t, dir)
	if rc != 1 || !strings.Contains(out, "doc.md:12:") || !strings.Contains(out, "1 doc snippets") {
		t.Fatalf("exit %d; want 1 with a finding at doc.md:12\n%s", rc, out)
	}
	if got := strings.Count(out, "is dropped"); got != 1 {
		t.Errorf("%d findings, want 1:\n%s", got, out)
	}
}

// Test files are held to a baseline: old drops pass, one more fails, and a file the
// baseline does not name fails.
func TestTestFilesAreARatchet(t *testing.T) {
	dir := plant(t, map[string]string{
		"use/use_test.go": `package use

import (
	"example.com/plant/p"
	"testing"
)

func TestX(t *testing.T) {
	e := &p.Ed{}
	e.Close()
	e.Sleep()
}
`})
	out, rc := scan(t, dir)
	if rc != 1 || !strings.Contains(out, "2 new drops") {
		t.Fatalf("no baseline: exit %d, want 1\n%s", rc, out)
	}
	base := filepath.Join(dir, "base")
	os.WriteFile(base, []byte("use/use_test.go TestX p.Ed.Close 1\nuse/use_test.go TestX p.Ed.Sleep 1\n"), 0o644)
	if out, rc = scan(t, dir, "-baseline", base); rc != 0 {
		t.Fatalf("baseline of 2: exit %d, want 0\n%s", rc, out)
	}
	os.WriteFile(base, []byte("use/use_test.go TestX p.Ed.Close 1\n"), 0o644)
	if out, rc = scan(t, dir, "-baseline", base); rc != 1 || !strings.Contains(out, "1 new drops") {
		t.Fatalf("baseline of 1: exit %d, want 1 with one new drop\n%s", rc, out)
	}
}

// A watched type that nothing calls (renamed, moved) fails the run instead of passing
// it empty.
func TestRenamedTypeFailsTheScan(t *testing.T) {
	dir := plant(t, map[string]string{"use/use.go": "package use\n\nimport \"example.com/plant/p\"\n\nfunc f(o *p.Other) { o.Close() }\n"})
	out, rc := scan(t, dir)
	if rc != 1 || !strings.Contains(out, "no call of Close or Sleep on example.com/plant/p.Ed was seen") {
		t.Fatalf("exit %d; want the empty-scan failure\n%s", rc, out)
	}
}

// The scan of this repository with the real watch list: the two types are found (so
// the scan is not empty) and nothing outside test files drops an error.
func TestRepoHasNoNewDrops(t *testing.T) {
	if testing.Short() {
		t.Skip("scripts/check fast runs the scan itself; this is the same run")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if rc := run([]string{"-root", root}, &out); rc != 0 {
		t.Fatalf("exit %d\n%s", rc, out.String())
	}
}

// An error that is assigned and then not read (also through a copy, or only compared by an if
// with an empty body, or assigned to _) is dropped; one that is returned, passed on, or
// checked by an if that does something is not; an io.Closer the watched type never flows into
// is not looked at.
func TestAssignedErrorsAreFollowed(t *testing.T) {
	dir := plant(t, map[string]string{"use/use.go": `package use

import (
	"io"
	"os"
	"log"

	"example.com/plant/p"
)

func dropped(e *p.Ed) {
	err := e.Close() // line 12: assigned, never read
	_ = err
}

func copied(e *p.Ed) {
	err := e.Close() // line 17: copied, the copy dropped
	e2 := err
	_ = e2
}

func emptyCheck(e *p.Ed) {
	err := e.Close() // line 23: compared by an empty if
	if err != nil {
	}
}

func overwritten(e *p.Ed) error {
	err := e.Close() // line 29: overwritten before any read
	err = e.Sleep()
	return err
}

func returned(e *p.Ed) error {
	err := e.Close()
	return err
}

func checked(e *p.Ed) {
	err := e.Close()
	if err != nil {
		log.Println("close:", err)
	}
}

func passedOn(e *p.Ed, sink func(error)) {
	err := e.Close()
	sink(err)
}

func copiedAndRead(e *p.Ed) error {
	err := e.Close()
	e2 := err
	return e2
}

func namedResult(e *p.Ed) (err error) {
	defer func() { err = e.Close() }()
	return nil
}

func otherCloser(f *os.File, c io.Closer) {
	f.Close()
	c.Close()
}
`})
	out, rc := scan(t, dir)
	if rc != 1 {
		t.Fatalf("exit %d, want 1\n%s", rc, out)
	}
	for _, line := range []int{12, 17, 23, 29} {
		if !strings.Contains(out, "use/use.go:"+strconv.Itoa(line)+":") {
			t.Errorf("the drop at line %d is not reported:\n%s", line, out)
		}
	}
	if got := strings.Count(out, "is dropped"); got != 4 {
		t.Errorf("%d findings, want 4:\n%s", got, out)
	}
}
