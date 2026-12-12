package embed

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// failOneStore refuses every write of one file.
type failOneStore struct {
	*memStore
	fail string
}

func (s *failOneStore) Replace(ctx context.Context, name string, e filestore.Expect, hash filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	if strings.HasSuffix(name, "/"+s.fail) {
		return filestore.Result{}, errors.New("disk refuses " + s.fail)
	}
	return s.memStore.Replace(ctx, name, e, hash, b, o)
}

// h10 promise 1: Close saves every dirty file by its identity, Sleep names
// every one, whatever the window shows: a close prompt, the right-click
// menu, the find slot, a composition, the review side with the keys, a
// results tab, with 1, 2 and 5 dirty files; a save that fails for one is
// named and Err says so.
func TestH10CloseSavesByIdentityInEveryWindowState(t *testing.T) {
	states := []string{"plain", "prompt", "menu", "find", "composition", "review side", "results", "one fails"}
	for _, state := range states {
		for _, n := range []int{1, 2, 5} {
			t.Run(fmt.Sprintf("%s/%d", state, n), func(t *testing.T) {
				if state == "prompt" && n == 1 {
					t.Skip("one file: cmd-W says it is the only one, no prompt")
				}
				files := map[string]string{}
				var names []string
				for i := range n {
					name := fmt.Sprintf("f%d.go", i)
					names = append(names, name)
					files["/mem/ws/"+name] = fmt.Sprintf("package f\n\nvar F%d = 0\n", i)
				}
				st := &failOneStore{memStore: newMemStore(files)}
				if state == "one fails" {
					st.fail = names[0]
				}
				r := newRig(t, Options{Root: "/mem/ws", Store: st})
				for i, name := range names {
					r.open(name, Lines{From: 1, To: 1})
					r.sf.key(port.KeyUp, port.ModCmd)
					r.typeOK(fmt.Sprintf("// edit %d\n", i))
				}
				r.state("all dirty", func(s State) bool { return s.Unsaved == n })
				switch state {
				case "prompt":
					r.sf.spec("cmd-W")
					waitFor(t, "the close prompt", func() bool {
						var p string
						r.sf.on(func(port.Client, port.Host) { p = r.ed.cl.ws.Load().ModalText() }) // the close modal (R95)
						return p != ""
					})
				case "menu":
					r.sf.event(port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonSecondary, Pos: port.Point{X: 200, Y: 120}, Clicks: 1})
					r.sf.event(port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonSecondary, Pos: port.Point{X: 200, Y: 120}})
				case "find":
					r.ed.Run(CmdFind)
					r.typeOK("edit")
				case "composition":
					r.sf.on(func(c port.Client, _ port.Host) {
						ti := c.TextInput()
						a, _ := ti.Selection()
						ti.ReplaceText(a, a, "か")
						ti.SetMarkedRange(a, a+1)
					})
				case "review side":
					r.ed.Run(CmdReviewPane)
				case "results":
					r.sf.on(func(_ port.Client, h port.Host) {
						var specs []string
						for _, name := range names {
							specs = append(specs, name+":1-2")
						}
						r.ed.cl.ws.Load().OpenMultibuffer(h, specs)
					})
				}
				r.settle()
				if err := r.ed.Sleep(); !errors.Is(err, ErrNotAsleep) {
					t.Fatalf("Sleep with %d dirty: %v", n, err)
				} else {
					for _, name := range names {
						if !strings.Contains(err.Error(), name) {
							t.Fatalf("Sleep did not name %s: %v", name, err)
						}
					}
				}
				rep := r.saveAllClose() // R95: SaveAll, then Close
				for i, name := range names {
					got := st.get("/mem/ws/" + name)
					saved := strings.Contains(got, fmt.Sprintf("// edit %d\n", i))
					if strings.Count(got, "// edit") > 1 || saved && i != slices.Index(names, name) {
						t.Fatalf("%s holds another file's edit: %q", name, got)
					}
					switch {
					case name == st.fail:
						if saved || !slices.Contains(rep.unsaved, name) || !errors.Is(rep.err, ErrUnsaved) {
							t.Fatalf("%s's failed save: saved %v, Unsaved %v, Err %v", name, saved, rep.unsaved, rep.err)
						}
					case !saved:
						t.Fatalf("%s not saved: %q (Unsaved %v, Err %v)", name, got, rep.unsaved, rep.err)
					}
				}
				if st.fail == "" && (rep.err != nil || len(rep.unsaved) != 0) {
					t.Fatalf("Err %v Unsaved %v", rep.err, rep.unsaved)
				}
			})
		}
	}
}

// h10 promise 3: a host Open racing the session's reopen wins at any line
// (line 1 too, where the caret looks untouched); a Reveal without lines
// leaves the caret to the session.
func TestH10HostOpenBeatsReopenAtAnyLine(t *testing.T) {
	root, dir := stateRoot(t)
	for _, line := range []int{1, 2, 40, 41, 0} {
		t.Run(fmt.Sprint(line), func(t *testing.T) {
			putSession(t, dir, ui.SideState{Tabs: []ui.TabState{{Path: "b.go"}, {Path: "c.go", Line: 39, Text: "var c40 = 0"}}, Active: 0})
			r := newRig(t, Options{Root: root, StateDir: dir})
			lines, want := Lines{From: line, To: line}, line
			if line == 0 {
				lines, want = Lines{}, 40 // no lines: the session's caret
			}
			if err := r.ed.Reveal("c.go", lines); err != nil {
				t.Fatal(err)
			}
			r.reopened()
			r.state(fmt.Sprintf("c.go at line %d", want), func(s State) bool { return s.Path == "c.go" && s.Selection.From == want })
			r.settle()
			if s := r.ed.State(); s.Selection.From != want {
				t.Fatalf("c.go at line %d, want %d", s.Selection.From, want)
			}
			r.closeNow()
		})
	}
}

// h10 review SMALL: a Sleep that refuses never drops input. A key typed in
// the instant of its decision is let in (the decision and the admission
// are atomic to each other): the refusal never shuts the gate.
func TestH10RefusingSleepDropsNoInput(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("b.go", Lines{From: 1, To: 1})
	r.settle()
	cl := r.ed.cl
	n, ok := cl.look()
	if !ok {
		t.Fatal("input under way")
	}
	r.typeOK("1")                       // let in during the look: the shut will refuse
	shutHook = func() { r.typeOK("2") } // in the instant the gate stands shut
	defer func() { shutHook = nil }()
	if cl.shut(n) {
		t.Fatal("the shut held although input came in during the look")
	}
	waitFor(t, "both keys", func() bool { return strings.HasPrefix(r.text(), "12") })
	if g := cl.gate.Load(); g != 0 {
		t.Fatalf("gate %d after the refusal", g)
	}
}

// A Sleep that refuses while an input method composes: the composition's
// updates in the instant of the decision are let in (never dropped, held
// or replayed), and the person's text comes out exact.
func TestH10RefusingSleepDuringComposition(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("b.go", Lines{From: 3, To: 3})
	r.settle()
	before := r.text()
	var at int
	ime := func(fn func(ti port.TextInputClient)) {
		r.sf.on(func(c port.Client, _ port.Host) { fn(c.TextInput()) })
	}
	ime(func(ti port.TextInputClient) {
		a, b := ti.Selection()
		at = min(a, b)
		ti.SetSelection(at, at)
		ti.ReplaceText(at, at, "か")
		ti.SetMarkedRange(at, at+1)
	})
	cl := r.ed.cl
	n, ok := cl.look()
	if !ok {
		t.Fatal("input under way")
	}
	shutHook = func() { // the composition goes on in the instant of the decision
		ime(func(ti port.TextInputClient) { ti.ReplaceText(at, at+1, "かな"); ti.SetMarkedRange(at, at+2) })
	}
	defer func() { shutHook = nil }()
	if cl.shut(n) {
		t.Fatal("the shut held although the composition went on during the look")
	}
	shutHook = nil
	ime(func(ti port.TextInputClient) { ti.ReplaceText(at, at+2, "仮名"); ti.SetMarkedRange(-1, -1) })
	r.settle()
	runes := []rune(before)
	want := string(runes[:at]) + "仮名" + string(runes[at:])
	if got := r.text(); got != want {
		t.Fatalf("text %q, want %q", got, want)
	}
	if g := cl.gate.Load(); g != 0 {
		t.Fatalf("gate %d", g)
	}
}
