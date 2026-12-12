package embed

// The four surfaces through cmd/miniharness's typing route: its
// internal/host Terminal runs in a process of its own over a fake terminal
// (zz_ev12_reach_helper_test.go there), and Deliver is main.go's.

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

type ev12Ask struct {
	Op, Mode, Text string
}

type ev12Told struct {
	Typed, Clip        string
	Waiting, Took      bool
	NotRunning, Failed bool
}

type ev12Route struct {
	t   *testing.T
	mu  sync.Mutex
	enc *json.Encoder
	dec *json.Decoder
}

func (r *ev12Route) ask(a ev12Ask) ev12Told {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out ev12Told
	if err := r.enc.Encode(a); err != nil {
		r.t.Error(err)
	} else if err := r.dec.Decode(&out); err != nil {
		r.t.Error(err)
	}
	return out
}

func ev12StartRoute(t *testing.T) *ev12Route {
	t.Helper()
	if testing.Short() {
		t.Skip("builds cmd/miniharness/internal/host's test binary")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command")
	}
	bin := filepath.Join(t.TempDir(), "host.test")
	build := exec.Command(goBin, "test", "-c", "-o", bin, "./internal/host")
	build.Dir = filepath.Join("..", "cmd", "miniharness")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the typing route: %v\n%s", err, out)
	}
	askR, askW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	toldR, toldW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "-test.run=^TestEv12TypingRouteHelper$", "-test.timeout=5m")
	cmd.Env = append(os.Environ(), "EV12_TYPING_ROUTE=1")
	cmd.ExtraFiles = []*os.File{askR, toldW}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	askR.Close()
	toldW.Close()
	t.Cleanup(func() {
		askW.Close() // the helper ends at the end of its input
		if err := cmd.Wait(); err != nil {
			t.Errorf("the typing route: %v", err)
		}
		toldR.Close()
	})
	return &ev12Route{t: t, enc: json.NewEncoder(askW), dec: json.NewDecoder(toldR)}
}

func TestEv12ReachMiniharnessTypingRoute(t *testing.T) {
	r := ev12StartRoute(t)
	for _, mode := range []string{"paste", "submit", "clipboard", "oneline"} {
		for _, s := range ev12Surfaces {
			t.Run(mode+"/"+string(s), func(t *testing.T) {
				r.ask(ev12Ask{Op: "mode", Mode: mode})
				var p *ev12
				var mu sync.Mutex
				var last ev12Told
				deliver := func(ctx context.Context, b Batch) (Reach, error) { // main.go's
					p.deliver(ctx, b)
					told := r.ask(ev12Ask{Op: "type", Text: b.Text})
					mu.Lock()
					last = told
					mu.Unlock()
					switch {
					case told.NotRunning:
						return 0, ErrNotSent
					case told.Failed:
						return 0, context.Canceled
					}
					if told.Waiting {
						return HandedOverWait, nil
					}
					return HandedOver, nil
				}
				root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
				p = ev12New(t, root, head, "", ev12With(func(o *Options) {
					o.Deliver, o.SessionTitle = deliver, "the terminal"
				}))
				p.comment12(s, 10, "please look at this")
				p.send()
				g := p.wantOne(ev12At(s, 10, "please look at this"))
				p.settle()
				mu.Lock()
				told := last
				mu.Unlock()

				got, want := told.Typed, g.Text
				switch mode {
				case "paste", "submit":
					body, ok := strings.CutPrefix(got, "\x1b[200~")
					body, end, ok2 := strings.Cut(body, "\x1b[201~")
					if !ok || !ok2 || strings.Contains(end, "\x1b") {
						t.Fatalf("not one paste: %q", got)
					}
					if entered := end == "\r"; entered != (mode == "submit") {
						t.Errorf("enter pressed %v in mode %s", entered, mode)
					}
					got = strings.ReplaceAll(body, "\r", "\n")
				case "clipboard":
					if got != "" {
						t.Errorf("typed %q beside the clipboard", got)
					}
					got = told.Clip
				case "oneline":
					if strings.ContainsAny(got, "\r\n") {
						t.Errorf("a line break was typed outside a paste: %q", got)
					}
					want = strings.NewReplacer("\n", " ", "\t", " ").Replace(want)
				}
				if got != want {
					t.Errorf("the terminal got\n%q\nwant Batch.Text\n%q", got, want)
				}
				for _, w := range []string{`file="` + ev12Path + `"`, `lines="10"`, "please look at this", strings.TrimSpace(ev12At(s, 10, "").quote)} {
					if !strings.Contains(got, w) {
						t.Errorf("the terminal's text lacks %q", w)
					}
				}
				if s == ev12Removed && !strings.Contains(got, head[:12]) {
					t.Error("the terminal's text does not name the base")
				}

				// the next batch waits for the person's enter, then goes, once
				p.open("other.go", Lines{})
				p.settle()
				at, _ := p.seeLine(3, "var unrelated")
				p.press(port.Point{X: at.X + 3, Y: at.Y}, 1, 0)
				p.commentKey()
				p.say("the next")
				p.send()
				p.quiet()
				if told.Waiting {
					if n := len(p.deliveries()); n != 1 {
						t.Fatalf("REACH: %d batches typed before the person took the first", n)
					}
					key := "\r"
					if mode == "clipboard" {
						key = "" // the Taken button
					}
					if !r.ask(ev12Ask{Op: "input", Text: key}).Took {
						t.Fatal("the person's enter did not take the batch")
					}
					p.ed.Ready() // main.go: tty.Taken = ed.Ready
				}
				waitFor(t, "the next batch", func() bool { return len(p.deliveries()) >= 2 })
				p.quiet()
				if n := len(p.deliveries()); n != 2 {
					t.Fatalf("REACH: %d deliveries, want 2", n)
				}
			})
		}
	}
	t.Run("terminal not running, then running", func(t *testing.T) {
		r.ask(ev12Ask{Op: "mode", Mode: "down"})
		var p *ev12
		root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
		p = ev12New(t, root, head, "", ev12With(func(o *Options) {
			o.Deliver = func(ctx context.Context, b Batch) (Reach, error) {
				if r.ask(ev12Ask{Op: "type", Text: b.Text}).NotRunning {
					return 0, ErrNotSent
				}
				p.deliver(ctx, b)
				return HandedOverWait, nil
			}
		}))
		p.comment12(ev12Review, 10, "words")
		p.send()
		if len(p.deliveries()) != 0 {
			t.Fatal("typed with no terminal")
		}
		r.ask(ev12Ask{Op: "mode", Mode: "paste"})
		p.ed.Ready()
		p.wantOne(ev12At(ev12Review, 10, "words"))
	})
}
