package main

import "fmt"

// fontProbe draws every candidate family so we can see which ones the shaper
// really finds (a missing family silently falls back).
func fontProbe(g *G) {
	g.Fill(0, 0, g.W, g.H, 0x16171AFF)
	fams := []string{"Go", "Go Mono", ".SF NS", "SF Pro", "SF Pro Text", ".AppleSystemUIFont", "system-ui", "Helvetica Neue", "Avenir Next", "Seravek",
		".SF NS Mono", "SF Mono", "Menlo", "Monaco", "PT Mono", ".New York", "New York", "Charter", "Iowan Old Style", "Georgia", "PT Serif"}
	y := float32(30)
	ref := g.Tw("The quick brown fox 0123 fn(x) {}", Font{Family: "No Such Family", Size: 15, Weight: 400})
	for _, fam := range fams {
		x := float32(20)
		g.T(x, y, fam, Font{Family: "Go", Size: 11, Weight: 400}, 0x9A9B98FF)
		x = 170
		for _, w := range []int{400, 500, 600, 700} {
			f := Font{Family: fam, Size: 15, Weight: w}
			s := "The quick brown fox 0123 fn(x) {}"
			wd := g.Tw(s, f)
			g.T(x, y, s, f, 0xE6E6E3FF)
			if w == 400 {
				note := ""
				if wd == ref {
					note = "= fallback"
				}
				g.T(20, y+13, fmt.Sprintf("%.0f %s", wd, note), Font{Family: "Go", Size: 10, Weight: 400}, 0x6F716FFF)
			}
			x += 300
		}
		y += 38
	}
}
