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
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// The pinned file header's PNGs (offscreen, no window), when
// KGZ_STICKY_SHOTS names a folder: mid-file in a big generated file, and at
// the moment the next file's header pushes the pin out.
func TestStickyFileHeadShots(t *testing.T) {
	dir := os.Getenv("KGZ_STICKY_SHOTS")
	if dir == "" {
		t.Skip("KGZ_STICKY_SHOTS not set")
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
	funcs := func(pkg, body string, n int) string {
		var b strings.Builder
		b.WriteString("package " + pkg + "\n")
		for i := range n {
			b.WriteString("\nfunc F" + string(rune('A'+i)) + "() int {\n\treturn " + body + "\n}\n")
		}
		return b.String()
	}
	write("main.go", funcs("main", "1", 6))
	write("util/util.go", funcs("util", "1", 6))
	write("api/api.pb.go", r114Gen("Old", 300))
	git("add", ".")
	git("commit", "-qm", "one")
	head, err := testgit.Command(repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	write("main.go", funcs("main", "2 + 2", 6))
	write("util/util.go", funcs("util", "3 * 3", 6))
	write("api/api.pb.go", r114Gen("New", 400))
	w := emptyWorkspace(t, nil, func(c *Config) {
		c.Root, c.Store = repo, filestore.Local{Poll: 300 * time.Millisecond}
		c.Base, c.BaseRef = strings.TrimSpace(string(head)), "HEAD"
	})
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 900, Height: 640, Scale: 2, SystemFonts: true})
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
		return w.reviewShown() && w.rv.shown != nil && len(w.rv.shown.Items) >= 3 && !w.codeBuilding() &&
			!strings.Contains(cov, "laying out") && !strings.Contains(strings.Join(w.ReviewList().Dump(), "\n"), "loading")
	}
	pump(laidOut)
	w.Run(h, CmdShowGenerated) // hidden at first (hidesections.go): the shots are in a generated file
	pump(func() bool {
		snap := w.ReviewComposite()
		for i := 0; i < snap.Len(); i++ {
			if x := snap.Item(i); x.Head != nil && x.Head.Kind == view.HeadFile && snap.ItemOf(x.ID).Header.Title == "api/api.pb.go" {
				return laidOut()
			}
		}
		return false
	})
	snap := w.ReviewComposite()
	headOf := func(title string) (view.ItemID, int) {
		for i := 0; i < snap.Len(); i++ {
			if x := snap.Item(i); x.Head != nil && x.Head.Kind == view.HeadFile && snap.ItemOf(x.ID).Header.Title == title {
				return x.ID, i
			}
		}
		t.Fatalf("no head of %s", title)
		return 0, 0
	}
	l := w.ReviewList()
	pinned := func() bool { _, _, ok := l.PinnedHead(); return ok }

	// mid-file: an item halfway down the generated file at the top
	_, ai := headOf("api/api.pb.go")
	l.ScrollToItem(snap.Item(ai + (snap.Len()-ai)/2).ID)
	pump(func() bool { return pinned() && laidOut() }) // and the read-only copies there read
	shot("sticky-mid-file.png")

	// further in: the item's heading scrolled up under the file's, pinned below it
	l.Event(paneHost{h}, port.ScrollEvent{Delta: port.Point{Y: 60}})
	pump(func() bool { _, _, ok := l.PinnedCard(); return ok && laidOut() })
	shot("sticky-item-heading.png")

	// the push: util.go's header a few rows below the top, main.go's pinned header going up and out
	uh, _ := headOf("util/util.go")
	l.ScrollToItem(uh)
	pump(func() bool { return true })
	l.Event(paneHost{h}, port.ScrollEvent{Delta: port.Point{Y: -22}})
	pump(pinned)
	if id, r, ok := l.PinnedHead(); !ok || r.Dy() >= 40 {
		t.Logf("the push: pin %v %v %v", id, r, ok)
	}
	shot("sticky-push-up.png")
}
