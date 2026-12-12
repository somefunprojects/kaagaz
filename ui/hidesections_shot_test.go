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
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// The hidden sections' PNGs (offscreen, no window), when KGZ_HIDE_SHOTS
// names a folder: a review of a small code change, a test and a
// regenerated file, as it loads (generated hidden) and after Show
// Generated Files and Hide Test Files.
func TestHideSectionsShots(t *testing.T) {
	dir := os.Getenv("KGZ_HIDE_SHOTS")
	if dir == "" {
		t.Skip("KGZ_HIDE_SHOTS not set")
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
		p := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.go", "package main\n\nfunc main() {\n\tprintln(\"one\")\n}\n")
	write("main_test.go", "package main\n\nimport \"testing\"\n\nfunc TestMain(t *testing.T) {\n\tmain()\n}\n")
	write("api/api.pb.go", r114Gen("Old", 300))
	write("api/types_gen.go", r114Gen("T", 40))
	git("add", ".")
	git("commit", "-qm", "one")
	head, err := testgit.Command(repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	write("main.go", "package main\n\nfunc main() {\n\tprintln(\"two\")\n\tprintln(\"three\")\n}\n")
	write("main_test.go", "package main\n\nimport \"testing\"\n\nfunc TestMain(t *testing.T) {\n\tmain()\n\tmain()\n}\n")
	write("api/api.pb.go", r114Gen("New", 400))
	write("api/types_gen.go", r114Gen("U", 40))
	w := emptyWorkspace(t, nil, func(c *Config) {
		c.Root, c.Store = repo, filestore.Local{Poll: 300 * time.Millisecond}
		c.Base, c.BaseRef = strings.TrimSpace(string(head)), "HEAD"
	})
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 900, Height: 1000, Scale: 2, SystemFonts: true})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()
	pump := func(until func() bool) { // until it holds for 10 frames in a row
		for n, end := 0, time.Now().Add(30*time.Second); n < 10 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			o.Frame(time.Now())
			if n++; !until() {
				n = 0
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
		return w.reviewShown() && w.rv.shown != nil && len(w.rv.shown.Items) >= 3 && !w.codeBuilding() && w.rv.code.doc == w.rv.shown &&
			!strings.Contains(cov, "laying out") && !strings.Contains(strings.Join(w.ReviewList().Dump(), "\n"), "loading")
	}
	pump(laidOut)
	shot("hide-generated-hidden.png")
	w.Run(h, CmdShowGenerated)
	w.Run(h, CmdHideTests)
	pump(laidOut)
	shot("hide-generated-shown-tests-hidden.png")
}
