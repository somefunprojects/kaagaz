package main

import (
	"flag"
	"fmt"
	"image/color"
	"os"
	"strings"
)

type screen struct {
	name string
	w, h float32
	draw func(g *G)
}

var screens []screen

func add(name string, w, h float32, draw func(g *G)) {
	screens = append(screens, screen{name, w, h, draw})
}

func main() {
	out := flag.String("out", "notes/design/14-pictures", "directory for the PNGs")
	only := flag.String("only", "", "render only screens whose name contains this")
	today := flag.String("today", "", "directory of `dt -demo -shots` pictures, for the before/after sheets")
	contrast := flag.Bool("contrast", false, "print the contrast table and exit")
	flag.Parse()
	if *contrast {
		printContrast()
		return
	}
	register()
	for _, s := range screens {
		if *only != "" && !strings.Contains(s.name, *only) {
			continue
		}
		img, err := Render(s.w, s.h, s.draw)
		if err != nil {
			fmt.Fprintln(os.Stderr, s.name, err)
			os.Exit(1)
		}
		if err := SavePNG(*out, s.name, img); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if *only != "" {
		return
	}
	gray := color.NRGBA{0x80, 0x80, 0x80, 0xff}
	o := *out
	must(sheet(o, "sheet-phone", gray, 1688, p(o, "file-phone-dark"), p(o, "review-phone-dark"), p(o, "tour-phone-dark"), p(o, "queue-phone-dark"), p(o, "summon-phone-dark"), p(o, "tour-phone-light")))
	for _, q := range [][3]string{{"q1-code-face", "q1-a-code-go-mono", "q1-b-code-menlo"}, {"q2-prose-face", "q2-a-prose-sans", "q2-b-prose-serif"},
		{"q3-syntax", "q3-a-syntax-quiet", "q3-b-syntax-vivid"}, {"q4-notes", "q4-a-notes-margin", "q4-b-notes-inline"}, {"q5-hints", "q5-a-no-hints", "q5-b-hint-line"}} {
		must(sheet(o, q[0], gray, 1120, p(o, q[1]), p(o, q[2])))
	}
	if *today != "" {
		must(sheet(o, "before-after-review", gray, 1640, *today+"/loop-10-answered.png", p(o, "review-dark")))
		must(sheet(o, "before-after-file", gray, 1640, *today+"/loop-04-tray.png", p(o, "file-dark")))
	}
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
