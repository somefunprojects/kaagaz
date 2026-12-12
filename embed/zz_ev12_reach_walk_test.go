package embed

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// TestEv12Walk takes random walks over the four surfaces, the agent's edits,
// the person's, reloads, commits and sends. Whatever the order, every
// comment whose line is still there is delivered once, on that line as the
// disk has it then, and no comment is delivered twice.
func TestEv12Walk(t *testing.T) {
	seeds := 80
	if testing.Short() {
		seeds = 6
	}
	for seed := range seeds {
		t.Run(strconv.Itoa(seed), func(t *testing.T) { ev12Walk(t, uint64(seed)) })
	}
}

func ev12Walk(t *testing.T, seed uint64) {
	rnd := rand.New(rand.NewPCG(seed, 12))
	root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
	p := ev12New(t, root, head, "", ev12Size([]float32{900, 900, 480}[rnd.IntN(3)], 700))
	type made struct {
		body    string
		removed bool
	}
	var all []made
	var log []string
	target := func() int {
		n, text := 10, ""
		p.ui(func(ws *ui.Workspace) {
			if d := ws.DocumentOf(ev12Path); d != nil {
				text = d.Buf.Snapshot().Text().String()
			}
		})
		if text == "" {
			data, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(ev12Path)))
			text = string(data)
		}
		if i := strings.Index(text, ev12Fresh); i >= 0 {
			n = strings.Count(text[:i], "\n") + 1
		}
		return n
	}
	agentLines := 0
	step := func(what string) {
		log = append(log, what)
	}
	defer func() {
		if t.Failed() {
			t.Logf("seed %d: %s", seed, strings.Join(log, ", "))
		}
	}()
	open := map[ev12Surface]bool{} // a draft is on that line of that side
	for range 4 + rnd.IntN(5) {
		switch op := rnd.IntN(10); op {
		case 0, 1, 2, 3:
			s := ev12Surfaces[op]
			side := ev12File
			if s == ev12Removed {
				side = ev12Removed
			}
			if open[side] {
				continue // the line gesture would open that draft (R56a)
			}
			if s == ev12Review || s == ev12Removed {
				// a multibuffer takes the review's place until it is closed
				p.sf.on(func(_ port.Client, h port.Host) {
					if ws := p.ed.cl.ws.Load(); ws.Multibuffer() != nil {
						ws.CloseMultibuffer(h)
					}
				})
				p.settle()
			}
			body := fmt.Sprintf("remark %d", len(all))
			step("comment, " + string(s))
			p.comment12(s, target(), body)
			all = append(all, made{body, s == ev12Removed})
			open[side] = true
		case 4:
			step("agent edit above")
			p.settle()
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(ev12Path)))
			if err != nil {
				t.Fatal(err)
			}
			if p.ed.State().Dirty {
				step("(skipped: unsaved)")
				continue
			}
			agentLines++
			p.agent(ev12Path, fmt.Sprintf("agent %d\n", agentLines)+string(data))
		case 5:
			step("reload")
			p.ed.Run(CmdReviewReload)
			p.settle()
		case 6:
			step("type above and save")
			p.into(ev12File, ev12Path)
			_, end := p.see("bodyE", 0)
			p.press(end, 1, 0)
			p.sf.key(port.KeyRight, port.ModCmd) // the line's end
			p.typeOK(fmt.Sprintf("\ntyped %d", len(log)))
			if rnd.IntN(2) == 0 {
				p.sf.chord('S', 0)
			}
			p.settle()
		case 7:
			step("agent commits")
			baseGit(t, root, "add", "-A")
			baseGit(t, root, "commit", "-q", "--allow-empty", "-m", "agent")
		case 8, 9:
			step("send")
			p.send()
			clear(open)
		}
	}
	step("send")
	p.send()
	p.quiet()
	times := map[string]int{}
	for _, g := range p.deliveries() {
		for _, it := range g.Items {
			times[it.Body]++
			i := 0
			for i < len(all) && all[i].body != it.Body {
				i++
			}
			if i == len(all) {
				t.Fatalf("WORDS: nobody wrote %q", it.Body)
			}
			if it.Path != ev12Path {
				t.Errorf("FILE: %+v", it)
			}
			if all[i].removed {
				if it.Lines != (Lines{10, 10}) || it.Quote != ev12Old+"\n" {
					t.Errorf("BASE: %+v", it)
				}
				continue
			}
			if it.Quote != ev12Fresh {
				t.Errorf("QUOTE: %+v", it)
			}
			p.onDisk(g, it)
		}
	}
	for _, m := range all {
		if times[m.body] != 1 {
			t.Errorf("REACH: %q delivered %d times; the editor says %q", m.body, times[m.body], p.note())
		}
	}
}
