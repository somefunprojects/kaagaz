package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// kgz save-all (the control interface's Files) waits for a multi-file
// apply that holds the close gate (R98), as embed's SaveAll does (R105):
// when it answers, the rename is on disk whole or not at all. Here a.go is
// open (its rename is in the buffer) and b.go is not (the rename writes it
// under the gate's hold, held in its store write). A save-all that answers
// then has written a.go renamed while b.go still calls the old name.
func TestSaveAllControlWaitsForARenameAcrossFiles(t *testing.T) {
	const a = "package p\n\nfunc Foo() int {\n\treturn 1\n}\n"
	var entered chan struct{}
	var wrote func()
	w, m, s := newMemWorkspace(t, map[string]string{"a.go": a, "b.go": renameSampleB}, "a.go", func(c *Config) {
		c.Store, entered, wrote = blockStore(t, c.Store.(*memStore), "b.go", false)
	})
	asked, release := make(chan struct{}, 1), make(chan struct{})
	close(release)
	w.SetRename(renameOnly(map[string]string{"a.go": a, "b.go": renameSampleB}, asked, release))
	caretOn(t, w, s, "Foo() int")
	press(t, w, s.h, "F2")
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	for deadline := time.Now().Add(5 * time.Second); ; {
		select {
		case <-entered:
		default:
			if time.Now().After(deadline) {
				t.Fatal("premise: the rename never wrote b.go")
			}
			s.frame() // the answer lands at a frame
			time.Sleep(time.Millisecond)
			continue
		}
		break
	}
	if !w.DocumentOf("a.go").Modified() || len(w.gate.Holding()) == 0 {
		t.Fatalf("premise: a.go renamed in its buffer and the gate held: modified %v, holding %q", w.DocumentOf("a.go").Modified(), w.gate.Holding())
	}

	ctl := NewControl(w, wire.NewHub(nil))
	type answer struct {
		res []wire.FileResult
		err error
	}
	done := make(chan answer, 1)
	go func() {
		res, err := ctl.Files(context.Background(), wire.FilesRequest{Do: "save-all"})
		done <- answer{res, err}
	}()
	renamed := func(p string) bool { return strings.Contains(m.get(memRoot+"/"+p), "Bar()") }
	var got answer
	answered := false
	select {
	case got = <-done:
		answered = true
		if ra, rb := renamed("a.go"), renamed("b.go"); ra != rb {
			t.Errorf("kgz save-all answered with the rename half on disk: a.go renamed %v, b.go renamed %v (it did not wait for the rename holding the gate)", ra, rb)
		}
	case <-time.After(time.Second): // still waiting for the rename: as it should
	}
	wrote()
	if !answered {
		select {
		case got = <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("kgz save-all never answered after the rename ended")
		}
	}
	if got.err != nil {
		t.Fatalf("save-all: %v", got.err)
	}
	s.until("the rename to end", func() bool { return len(w.gate.Holding()) == 0 && renamed("b.go") })
	if len(got.res) != 1 || got.res[0].Path != "a.go" || got.res[0].Outcome != FileSaved.String() {
		t.Errorf("kgz save-all's answer does not name a.go saved: %+v", got.res)
	}
	if !renamed("a.go") || !renamed("b.go") {
		t.Errorf("after kgz save-all and the rename, not both renamed on disk: a.go %q, b.go %q", m.get(memRoot+"/a.go"), m.get(memRoot+"/b.go"))
	}
}
