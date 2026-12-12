package main

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"

	xdraw "golang.org/x/image/draw"
)

// sheet places PNGs side by side (scaled to a common height) with a gap, for
// before/after pairs and for the pictures Piyush chooses between.
func sheet(dir, name string, bg color.Color, height int, files ...string) error {
	const gap = 48
	var ims []image.Image
	w := gap
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			return err
		}
		im, err := png.Decode(fh)
		fh.Close()
		if err != nil {
			return err
		}
		ims = append(ims, im)
		w += im.Bounds().Dx()*height/im.Bounds().Dy() + gap
	}
	out := image.NewRGBA(image.Rect(0, 0, w, height+2*gap))
	draw.Draw(out, out.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)
	x := gap
	for _, im := range ims {
		iw := im.Bounds().Dx() * height / im.Bounds().Dy()
		xdraw.CatmullRom.Scale(out, image.Rect(x, gap, x+iw, gap+height), im, im.Bounds(), draw.Over, nil)
		x += iw + gap
	}
	return SavePNG(dir, name, out)
}

func p(dir, name string) string { return filepath.Join(dir, name+".png") }
