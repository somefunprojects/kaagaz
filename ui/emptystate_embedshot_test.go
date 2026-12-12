package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// The embed one-pane case's PNGs (embed's VS Code keymap, LayoutFile, a
// git repository with a change), when KGZ_EMPTY_SHOTS names a folder.
func TestEmptyStateEmbedShots(t *testing.T) {
	dir := os.Getenv("KGZ_EMPTY_SHOTS")
	if dir == "" {
		t.Skip("KGZ_EMPTY_SHOTS not set")
	}
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		cmd := testgit.Command(repo, append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.go", "package main\n\nfunc main() {\n\tprintln(\"one\")\n}\n")
	git("add", ".")
	git("commit", "-qm", "one")
	head, err := testgit.Command(repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	write("main.go", "package main\n\nfunc main() {\n\tprintln(\"two\")\n\tprintln(\"three\")\n}\n")
	keys := PresetKeymap(PresetVSCode)
	w := emptyWorkspace(t, nil, func(c *Config) {
		c.Root, c.Store, c.Keys, c.Layout = repo, filestore.Local{Poll: 300 * time.Millisecond}, &keys, LayoutFile
		c.Base, c.BaseRef = strings.TrimSpace(string(head)), "HEAD" // embed pins its base so (pinnedBase)
	})
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 900, Height: 560, Scale: 2, SystemFonts: true})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()
	pump := func(until func() bool) {
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			o.Frame(time.Now())
			if until() {
				break
			}
		}
		for range 5 {
			o.Frame(time.Now())
		}
	}
	shot := func(name string) {
		img, _, err := o.Render()
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	pump(func() bool { return w.lay.fileHeads[paneLeft].Button.W > 0 })
	shot("embed-empty.png")
	b, hr := w.lay.fileHeads[paneLeft].Button, w.lay.head[paneLeft]
	if b.W == 0 {
		t.Fatal("no Review cap in the one-pane empty state")
	}
	at := port.Point{X: hr.Min.X + b.X + b.W/2, Y: hr.Min.Y + hr.Dy()/2}
	o.Send(port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
	o.Send(port.PointerEvent{Kind: port.PointerRelease, Pos: at})
	pump(func() bool { return w.reviewShown() && w.rv.shown != nil && !w.codeBuilding() })
	shot("embed-after-review.png")
	if !w.reviewShown() {
		t.Fatal("the review is not shown after the press")
	}
}

// R113's PNG: embed one pane with a file, the review and results open.
func TestOnePaneStripShot(t *testing.T) {
	dir := os.Getenv("KGZ_EMPTY_SHOTS")
	if dir == "" {
		t.Skip("KGZ_EMPTY_SHOTS not set")
	}
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		cmd := testgit.Command(repo, append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.go", "package main\n\nfunc main() {\n\tprintln(\"one\")\n}\n")
	git("add", ".")
	git("commit", "-qm", "one")
	head, err := testgit.Command(repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	write("main.go", "package main\n\nfunc main() {\n\tprintln(\"two\")\n\tprintln(\"three\")\n}\n")
	keys := PresetKeymap(PresetVSCode)
	w := emptyWorkspace(t, nil, func(c *Config) {
		c.Root, c.Store, c.Keys, c.Layout = repo, filestore.Local{Poll: 300 * time.Millisecond}, &keys, LayoutFile
		c.Base, c.BaseRef = strings.TrimSpace(string(head)), "HEAD" // embed pins its base so (pinnedBase)
	})
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 900, Height: 560, Scale: 2, SystemFonts: true})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()
	frames := func(n int) {
		for range n {
			o.Frame(time.Now())
			time.Sleep(10 * time.Millisecond)
		}
	}
	frames(3)
	h := nopHost{}
	w.Run(h, CmdReviewPane)
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end) && (w.rv.shown == nil || w.codeBuilding()); {
		frames(1)
	}
	if err := w.OpenMultibuffer(h, []string{"main.go:3-5"}); err != nil {
		t.Fatal(err)
	}
	frames(5)
	if err := w.Open(h, "main.go", nil); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && !w.HasFile(); {
		frames(1)
	}
	frames(10)
	img, _, err := o.Render()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "onepane-strip.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	if !w.lay.onePane || len(w.lay.strips[w.kside].tabsOf) != 3 {
		t.Fatalf("one pane %v, strip of %d", w.lay.onePane, len(w.lay.strips[w.kside].tabsOf))
	}
}
