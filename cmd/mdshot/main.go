// Command mdshot renders one file as the file tab shows it (markdown in
// Prose Mode, soft wrap on) into a PNG, offscreen: no window. It is the
// one render path for before/after pictures of view changes.
//
//	go run ./cmd/mdshot -w 1000 -h 700 -line 57 -o out.png notes/design/ARCHITECTURE.md
//
// -line scrolls (the wheel, not the caret) until that 0-based line is the
// first one painted; -raw shows markdown as source; -fold folds every
// top-level declaration of a Go file (R116).
package main

import (
	"flag"
	"fmt"
	"image/png"
	"os"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/syntax"
	"github.com/somefunprojects/kaagaz/view/syntax/goscan"
)

func main() {
	w := flag.Float64("w", 1000, "width in logical px")
	h := flag.Float64("h", 700, "height in logical px")
	scale := flag.Float64("scale", 2, "device px per logical px")
	line := flag.Int("line", 0, "scroll until this 0-based line is the first painted")
	size := flag.Float64("size", 14, "text size")
	family := flag.String("family", "Go Mono", "code font family")
	raw := flag.Bool("raw", false, "markdown as source (Prose off)")
	fold := flag.Bool("fold", false, "fold every top-level declaration of a Go file")
	out := flag.String("o", "shot.png", "output PNG")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: mdshot [flags] FILE")
		os.Exit(2)
	}
	if err := run(flag.Arg(0), *out, float32(*w), float32(*h), float32(*scale), float32(*size), *family, *line, *raw, *fold); err != nil {
		fmt.Fprintln(os.Stderr, "mdshot:", err)
		os.Exit(1)
	}
}

func run(path, out string, w, h, scale, size float32, family string, line int, raw, fold bool) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	doc := view.NewDocument(string(b), buffer.Options{})
	doc.Path = path
	ed := view.NewEditor(doc, port.FontSpec{Family: family, Weight: 400, Size: size})
	ed.Markdown, ed.Wrap, ed.Prose = true, true, !raw
	ed.Sticky = true                               // a file tab's: the sticky header and folds of a Go file
	ed.Syntax = syntax.NewService(goscan.Source{}) // as the file tab: Go files get the scan's colours
	o, err := giosurface.NewOffscreen(ed, giosurface.OffscreenOptions{Width: w, Height: h, Scale: scale, SystemFonts: true})
	if err != nil {
		return err
	}
	defer o.Release()
	now := time.Now()
	o.Frame(now)
	ed.Syntax.Wait(doc.Buf)
	o.Frame(now)
	if fold {
		ed.FoldAll()
		o.Frame(now)
	}
	for range 10000 {
		_, pl := ed.PaintedRows()
		if len(pl) == 0 || pl[0].Line >= line {
			break
		}
		o.Send(port.ScrollEvent{Delta: port.Point{Y: 8}, Pos: port.Point{X: w / 2, Y: h / 2}, Precise: true})
		now = now.Add(time.Millisecond)
		o.Frame(now)
	}
	img, _, err := o.Render()
	if err != nil {
		return err
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	fmt.Println(out)
	return f.Close()
}
