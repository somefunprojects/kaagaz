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
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// headFaceAyu is the demo host's ayu-dark look (cmd/miniharness/look.go),
// copied: that is package main.
var headFaceAyu = view.Theme{
	Code:   port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14},
	Canvas: 0x0D1017FF, Panel: 0x0B0E14FF, Floating: 0x141821FF, Hairline: 0x1B1F29FF, ControlBorder: 0x3D424DFF,
	Text: 0xBFBDB6FF, Secondary: 0x8A9199FF, Tertiary: 0x6C7380FF, LineNumber: 0x5A6378FF,
	You: 0x59C2FFFF, Agent: 0xD2A6FFFF, NeedsYou: 0xE6B450FF, Added: 0x7FD962FF, Removed: 0xF26D78FF,
	Syntax: view.Syntax{
		Keyword: 0xFF8F40FF, String: 0xAAD94CFF, Comment: 0x656C76FF, Number: 0xD2A6FFFF, Type: 0x59C2FFFF,
		Punct: 0xF29668FF, Func: 0xFFB454FF, Field: 0xF07178FF,
	},
}

// The review item heading's PNGs (offscreen, no window), when
// KGZ_HEADFACE_SHOTS names a folder: a file head, item heads over code with
// added and removed rows and one folded item, in the default dark look and
// in ayu-dark, and the dark look after cmd-= twice. KGZ_HEADFACE_TAG
// prefixes the names.
func TestHeadingFaceShots(t *testing.T) {
	dir := os.Getenv("KGZ_HEADFACE_SHOTS")
	if dir == "" {
		t.Skip("KGZ_HEADFACE_SHOTS not set")
	}
	tag := os.Getenv("KGZ_HEADFACE_TAG")
	if tag == "" {
		tag = "headface"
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
	write("diff.go", "package diff\n\n// Item is a change.\ntype Item struct{ Lines []string }\n\n"+
		"// Sum is the total of xs.\nfunc Sum(xs []int) int {\n\tt := 0\n\tfor i := 0; i < len(xs); i++ {\n\t\tt += xs[i]\n\t}\n\treturn t\n}\n\n"+
		"// Max is the larger of a and b.\nfunc Max(a, b int) int {\n\tif a > b {\n\t\treturn a\n\t}\n\treturn b\n}\n")
	git("add", ".")
	git("commit", "-qm", "one")
	head, err := testgit.Command(repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	write("diff.go", "package diff\n\n// Item is a change.\ntype Item struct{ Lines []string }\n\n"+
		"// Sum is the total of xs.\nfunc Sum(xs []int) int {\n\tt := 0\n\tfor _, x := range xs {\n\t\tt += x\n\t}\n\treturn t\n}\n\n"+
		"// Max is the larger of a and b.\nfunc Max(a, b int) int {\n\treturn max(a, b)\n}\n\n"+
		"// ChangedLines is the lines it adds and removes.\nfunc (it *Item) ChangedLines() (added, removed int) {\n"+
		"\tfor _, l := range it.Lines {\n\t\tswitch {\n\t\tcase strings.HasPrefix(l, \"+\"):\n\t\t\tadded++\n"+
		"\t\tcase strings.HasPrefix(l, \"-\"):\n\t\t\tremoved++\n\t\t}\n\t}\n\treturn added, removed\n}\n")
	w := emptyWorkspace(t, nil, func(c *Config) {
		c.Root, c.Store = repo, filestore.Local{Poll: 300 * time.Millisecond}
		c.Base, c.BaseRef = strings.TrimSpace(string(head)), "HEAD"
	})
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 1200, Height: 820, Scale: 2, SystemFonts: true})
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
		f, err := os.Create(filepath.Join(dir, tag+"-"+name+".png"))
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
	// fold the first item
	var first view.ItemID
	snap := w.ReviewComposite()
	for i := 0; i < snap.Len(); i++ {
		if x := snap.Item(i); x.Head != nil && x.Head.Kind == view.HeadItem && first == 0 {
			first = x.ID
		}
	}
	w.codeAction(h, first, reviewcomp.ActFold)
	pump(laidOut)
	shot("dark")
	w.SetTheme(headFaceAyu)
	pump(laidOut)
	shot("ayu")
	w.SetTheme(view.Theme{})
	for range 2 {
		o.Send(port.KeyEvent{Key: port.KeyRune, Rune: '=', Text: "=", Mods: port.ModCmd})
		pump(laidOut)
	}
	shot("dark-zoom2")
}
