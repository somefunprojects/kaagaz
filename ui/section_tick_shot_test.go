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
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// The section rows' boxes as PNGs (offscreen, no window), when
// KGZ_SECTION_SHOTS names a folder: a review of a code file and a test
// file as it loads, and after the Code section's box is pressed.
func TestSectionTickShots(t *testing.T) {
	dir := os.Getenv("KGZ_SECTION_SHOTS")
	if dir == "" {
		t.Skip("KGZ_SECTION_SHOTS not set")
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
	write("main_test.go", "package main\n\nimport \"testing\"\n\nfunc TestMain(t *testing.T) {}\n")
	git("add", ".")
	git("commit", "-qm", "one")
	head, err := testgit.Command(repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	write("main.go", "package main\n\nfunc main() {\n\tprintln(\"two\")\n\tprintln(\"three\")\n}\n")
	write("main_test.go", "package main\n\nimport \"testing\"\n\nfunc TestMain(t *testing.T) { main() }\n")
	w := emptyWorkspace(t, nil, func(c *Config) {
		c.Root, c.Store = repo, filestore.Local{Poll: 300 * time.Millisecond}
		c.Base, c.BaseRef = strings.TrimSpace(string(head)), "HEAD"
	})
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 900, Height: 520, Scale: 2, SystemFonts: true})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()
	pump := func(until func() bool) {
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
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
	h := nopHost{}
	w.Run(h, CmdReviewPane)
	laidOut := func() bool {
		cov, _ := w.Coverage()
		return w.reviewShown() && w.rv.shown != nil && len(w.rv.shown.Items) >= 2 && !w.codeBuilding() &&
			!strings.Contains(cov, "laying out") && !strings.Contains(strings.Join(w.ReviewList().Dump(), "\n"), "loading")
	}
	pump(laidOut)
	shot("section-tick-on-load.png")
	snap := w.ReviewComposite()
	for i := 0; i < snap.Len(); i++ {
		if x := snap.Item(i); x.Head != nil && x.Head.Kind == view.HeadLane && x.Head.Cells[0].Role == view.CellMark {
			w.codeAction(h, x.ID, x.Head.Cells[0].Action)
			break
		}
	}
	pump(func() bool {
		return laidOut() && strings.Contains(strings.Join(w.ReviewList().Dump(), "\n"), "lane: (done)")
	})
	shot("section-tick-code-ticked.png")
	t.Log(strings.Join(w.ReviewList().Dump(), "\n"))
}
