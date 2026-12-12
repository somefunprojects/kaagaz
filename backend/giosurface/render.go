package giosurface

import (
	"image"
	"image/color"
	"math"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"github.com/go-text/typesetting/segmenter"
	"golang.org/x/image/math/fixed"

	"github.com/somefunprojects/kaagaz/port"
)

// renderer is the part of the backend that both the windowed surface and the
// offscreen surface share: it implements port.Shaper and port.Canvas by
// shaping with Gio's text.Shaper and recording Gio ops. It knows nothing
// about windows, input or the GPU, so a frame recorded offscreen is the same
// op list the window would submit.
type renderer struct {
	sh    *text.Shaper
	ops   *op.Ops     // the frame being recorded
	scale float32     // device px per logical px
	cur   port.Affine // logical -> physical
	stack []stackEntry

	metrics  map[port.FontSpec]port.Metrics
	spaceAdv map[port.FontSpec]fixed.Int26_6 // advance of ' ' in the font itself, device px
	glyphs   []text.Glyph                    // scratch for Glyphs()
	sysFonts bool
	fbHave   []bool                     // fallback files (fallback.go) in sh, by index
	fbFams   [][]string                 // families of each file in sh, by index, quoted (fallbackTail)
	goFam    string                     // the Go fonts' proportional family, quoted, second in a proportional family's list (params)
	goMono   string                     // "Go Mono", quoted, second in a monospaced family's list (params)
	chains   map[string]font.Typeface   // family -> its primary chain, "family, Go" or "family, Go Mono" (params)
	monoFam  map[string]bool            // family -> monospaced, as chain decided: code text (cellfit.go)
	cells    map[port.FontSpec]*cellFit // code text's grid by font, nil for other text (cellOf)
	axes     map[int]float64            // box-drawing line of each face by index, per em (faceAxis)
	faceList []font.FontFace            // sh's collection
	emojiIn  bool                       // the emoji file is in sh (an emoji cluster is an emoji part only then)
	host     map[string]hostFace        // faces the host handed over, by its family name (hostfont.go)
	names    []port.Face                // each face of sh's collection, by index, as FaceAt names it
	seg      segmenter.Segmenter
}

type stackKind uint8

const (
	stackTransform stackKind = iota
	stackClip
)

type stackEntry struct {
	kind stackKind
	prev port.Affine
	clip clip.Stack
}

func newRenderer(systemFonts bool) *renderer {
	s := &renderer{
		sysFonts: systemFonts,
		metrics:  map[port.FontSpec]port.Metrics{}, spaceAdv: map[port.FontSpec]fixed.Int26_6{},
		chains: map[string]font.Typeface{}, monoFam: map[string]bool{},
		cells: map[port.FontSpec]*cellFit{}, axes: map[int]float64{},
	}
	s.newShaper()
	return s
}

func goFaces() []font.FontFace { return gofont.Collection() }

// newShaper builds the shaper: the Go fonts, the faces the host handed
// over (hostfont.go), then, with system fonts, the fallback files loaded so
// far (fbHave) and Gio's own system font scan.
func (s *renderer) newShaper() {
	faces := goFaces()
	builtin := len(faces)
	faces = append(faces[:len(faces):len(faces)], s.hostFaces()...)
	var opts []text.ShaperOption
	s.fbFams, s.emojiIn = nil, false
	s.goFam, s.goMono = string(faces[0].Font.Typeface), goMonoFamily
	if s.sysFonts {
		fb, fams := fallbackFaces(s.fbHave)
		faces = append(faces[:len(faces):len(faces)], fb...)
		for i, ff := range fams {
			if len(ff) > 0 {
				s.fbFams = fams
			}
			if slices.Contains(ff, fbFamily+emojiFamily) {
				s.emojiIn = true
			}
			for j := range ff { // quoted once here, not per line (fallbackTail)
				fams[i][j] = quoteFamily(ff[j])
			}
		}
		s.goFam, s.goMono = quoteFamily(s.goFam), quoteFamily(s.goMono)
	} else {
		opts = append(opts, text.NoSystemFonts())
	}
	s.sh = text.NewShaper(append(opts, text.WithCollection(faces))...)
	s.names = faceNames(faces, builtin)
	s.faceList = faces
	clear(s.cells)
	clear(s.axes)
}

// quoteFamily quotes a family name for Gio's family list parser.
func quoteFamily(f string) string { return `"` + familyEscaper.Replace(f) + `"` }

var familyEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

// shaperFor makes sure the shaper has the fallback files str needs: when
// it lacks one, the shaper is rebuilt with it. Lines shaped before keep the
// shaper they were shaped with (gioGlyphs.sh): a glyph's id names a face of
// that shaper.
func (s *renderer) shaperFor(str string, runs []port.FontRun) {
	if !s.sysFonts {
		return
	}
	wantEmoji := emojiFamily != "" && s.hasEmoji(str)
	var need []int
	base := 0
	for _, run := range runs { // code text takes some runes from other files (pickFile)
		if base+run.Len > len(str) {
			break
		}
		need = append(need, fallbackNeeds(str[base:base+run.Len], s.fbHave, wantEmoji, s.isCode(run.Font))...)
		wantEmoji, base = false, base+run.Len
	}
	if base < len(str) {
		need = append(need, fallbackNeeds(str[base:], s.fbHave, wantEmoji, false)...)
	}
	if len(need) == 0 {
		return
	}
	for _, i := range need {
		for len(s.fbHave) <= i {
			s.fbHave = append(s.fbHave, false)
		}
		s.fbHave[i] = true
	}
	s.newShaper()
}

// setScale changes the device scale; cached metrics are per scale.
func (s *renderer) setScale(sc float32) {
	if sc != s.scale {
		s.scale = sc
		clear(s.metrics)
		clear(s.spaceAdv)
		clear(s.cells)
	}
}

// begin starts recording a frame into ops.
func (s *renderer) begin(ops *op.Ops) {
	s.ops = ops
	s.cur, s.stack = port.Scale(s.scale), s.stack[:0]
}

// end closes anything the client left open.
func (s *renderer) end() {
	for len(s.stack) > 0 { // tolerate unbalanced pushes
		s.Pop()
	}
}

// ---------------------------------------------------------------- port.Shaper

// gioGlyphs is the backend-private payload of a port.ShapedLine.
type gioGlyphs struct {
	glyphs []text.Glyph // X in physical px, relative to the line origin
	byteOf []int32      // byte offset of the HarfBuzz cluster each glyph belongs to
	scale  float32      // device scale it was shaped at
	sh     *text.Shaper // the shaper that made them: glyph ids are its faces'
	faces  []port.Face  // sh's faces by index (FaceAt)
	// synth, per glyph, the weight or slant asked of a face that has none
	// (a host's single-file font): synthBold, synthItalic; nil if none.
	synth []uint8
}

const (
	synthBold uint8 = 1 << iota
	synthItalic
)

func gioFont(f port.FontSpec) font.Font {
	ff := font.Font{Typeface: font.Typeface(f.Family), Weight: font.Weight(f.Weight - 400)}
	if f.Weight == 0 {
		ff.Weight = font.Normal
	}
	if f.Italic {
		ff.Style = font.Italic
	}
	return ff
}

// params is the Gio parameters for f. With system fonts, every family
// list starts with the same primary chain, f's family then the Go fonts
// (chain), so a rune's face never depends on the rest of the line: a rune
// f lacks and Go has is Go's (fallbackFor counts on it), and a family that
// is not installed is Go for every line, not a system face Gio substitutes
// on lines that name nothing more. tail (fallbackTail) only appends the
// families of the fallback files the text needs, in pickFile's order.
// Metrics and the space advance use the chain alone.
//
// A family the host handed a file for (hostfont.go) is that file's face,
// in the same chain, with system fonts or without.
func (s *renderer) params(f port.FontSpec, tail string) text.Parameters {
	gf := gioFont(f)
	_, hosted := s.host[f.Family]
	if f.Family != "" && (s.sysFonts || hosted) {
		gf.Typeface = s.chain(s.family(f.Family))
		if tail != "" {
			gf.Typeface += font.Typeface(tail)
		}
	}
	return text.Parameters{
		Font:             gf,
		PxPerEm:          fixed.Int26_6(math.Round(float64(f.Size * s.scale * 64))),
		MaxWidth:         1 << 24, // never wrap: wrapping is a pipeline stage above the port
		DisableSpaceTrim: true,
	}
}

// chain is family's primary chain: family, then the Go fonts, Go Mono when
// family is monospaced (monospaced) and Go otherwise, so in a code font a
// rune it lacks and Go Mono has takes a cell, and a code font that is not
// installed still draws on a grid. Constant per family (cached), so Gio's
// font map keeps hitting its face cache on lines that need no fallback
// file.
func (s *renderer) chain(family string) font.Typeface {
	c, ok := s.chains[family]
	if !ok {
		second := s.goFam
		if s.monospaced(family) {
			second = s.goMono
		}
		c = font.Typeface(family + ", " + second)
		s.chains[family] = c
		s.monoFam[family] = second == s.goMono
	}
	return c
}

// goMonoFamily is the monospaced face of the Go collection.
const goMonoFamily = "Go Mono"

// monospaced reports whether family is a monospaced family. "i" and "m"
// are shaped with family first, once followed by Go and once by Go Mono:
// the same advances mean family drew both (it is installed) and it is
// monospaced when they are equal; different advances mean it is not
// installed, and then only its name can say (monoName). Called once per
// family (chain caches).
func (s *renderer) monospaced(family string) bool {
	adv := func(second string) [2]fixed.Int26_6 {
		var a [2]fixed.Int26_6
		s.sh.LayoutString(text.Parameters{
			Font:    font.Font{Typeface: font.Typeface(family + ", " + second)},
			PxPerEm: 64 * 64, MaxWidth: 1 << 24, DisableSpaceTrim: true,
		}, "im")
		for i := 0; ; i++ {
			g, ok := s.sh.NextGlyph()
			if !ok {
				break
			}
			if i < 2 {
				a[i] = g.Advance
			}
		}
		return a
	}
	withGo, withMono := adv(s.goFam), adv(s.goMono)
	if withGo != withMono {
		return monoName(family)
	}
	return withGo[0] == withGo[1]
}

// monoFamilies are well-known monospaced families, lower case, matched as
// whole names or as a leading whole-word run ("iosevka term" starts with
// iosevka) unless the rest says proportional (Input Sans, Hack Sans).
var monoFamilies = []string{
	"iosevka", "hack", "pragmatapro", "anonymous pro", "terminus", "hasklig",
	"input", "courier", "consolas", "menlo", "monaco", "lucida console",
	"fira code", "source code pro", "cascadia", "inconsolata", "fixedsys",
	"fixed", "proggy", "proggyclean", "envy code r", "dina", "gohufont",
	"unifont", "profont", "cousine", "luculent", "agave",
}

// proportionalWords after a curated family name mean a proportional sibling.
var proportionalWords = map[string]bool{"sans": true, "serif": true, "text": true, "display": true, "condensed": true, "narrow": true}

// monoName reports whether a family name says monospaced, for a family that
// is not installed (a theme or config from another machine). It is a guess:
// the name has the whole word mono or monospace, or is, or starts with a
// whole-word run that is, a curated monospaced family. Substrings do not
// count (Encode Sans, Monotype Corsiva, Monoton, Codec Pro).
func monoName(family string) bool {
	words := strings.FieldsFunc(strings.ToLower(family), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '+'
	})
	for _, w := range words {
		if w == "mono" || w == "code" || w == "monospace" || w == "monospaced" {
			return true
		}
	}
	joined := strings.Join(words, " ")
	for _, m := range monoFamilies {
		if joined == m {
			return true
		}
		if rest, ok := strings.CutPrefix(joined, m+" "); ok {
			prop := false
			for _, w := range strings.Fields(rest) {
				prop = prop || proportionalWords[w]
			}
			if !prop {
				return true
			}
		}
	}
	return false
}

// tail is the family list text shaped in f names after f's family
// (fallbackTail); "" with no fallback file loaded.
func (s *renderer) tail(text string, f port.FontSpec, emoji, code bool) string {
	if f.Family == "" || s.fbFams == nil {
		return ""
	}
	return fallbackTail(text, emoji, code, s.fbFams)
}

func (s *renderer) FontMetrics(f port.FontSpec) port.Metrics {
	if m, ok := s.metrics[f]; ok {
		return m
	}
	s.sh.LayoutString(s.params(f, ""), "Mg")
	var m port.Metrics
	if g, ok := s.sh.NextGlyph(); ok {
		m = port.Metrics{Ascent: fx(g.Ascent) / s.scale, Descent: fx(g.Descent) / s.scale}
	}
	for _, ok := s.sh.NextGlyph(); ok; _, ok = s.sh.NextGlyph() {
	}
	s.metrics[f] = m
	return m
}

func fx(v fixed.Int26_6) float32 { return float32(v) / 64 }

// spaceAdvance is the advance of a space in f itself. Gio resolves a face
// per rune and gives a space the face of the text before it, so a space
// after CJK, an emoji or a combining mark comes out in the fallback font's
// width; in a monospace editor every space must be one cell.
func (s *renderer) spaceAdvance(f port.FontSpec) fixed.Int26_6 {
	if a, ok := s.spaceAdv[f]; ok {
		return a
	}
	s.sh.LayoutString(s.params(f, ""), " ")
	var a fixed.Int26_6
	if g, ok := s.sh.NextGlyph(); ok {
		a = g.Advance
	}
	for _, ok := s.sh.NextGlyph(); ok; _, ok = s.sh.NextGlyph() {
	}
	s.spaceAdv[f] = a
	return a
}

// ShapeLine shapes each font run with one Gio Layout call (Gio takes one
// font per call) and concatenates. Gio returns glyphs in logical order with
// visual X; text.Glyph carries only a rune count per cluster, so byte
// offsets are recovered by walking the runes. Clusters are then re-cut at
// grapheme boundaries so a caret can stop inside a ligature ("->", "fi")
// but never inside a grapheme (emoji ZWJ sequence, combining marks).
func (s *renderer) ShapeLine(str string, runs []port.FontRun) *port.ShapedLine {
	out := &port.ShapedLine{Text: str}
	s.shaperFor(str, runs)
	gg := &gioGlyphs{scale: s.scale, sh: s.sh, faces: s.names}
	var penX fixed.Int26_6
	base := 0
	for _, run := range runs {
		sub := str[base : base+run.Len]
		from := len(gg.glyphs)
		// The text parts of a run share one family list (fallbackTail over
		// the run): Gio's font map rebuilds its candidates whenever the
		// list changes, so parts that differ only by needing less would
		// each pay that again.
		textTail, tailDone := "", false
		code, fit := s.isCode(run.Font), s.cellOf(run.Font)
		for _, p := range s.emojiParts(sub) {
			f, tail := run.Font, ""
			switch {
			case p.emoji:
				f.Family = fbFamily + emojiFamily // ours, not Gio's own copy (fbFamily)
				tail = s.tail(sub[p.a:p.b], f, true, code)
			case !tailDone:
				textTail, tailDone = s.tail(sub, f, false, code), true
				fallthrough
			default:
				tail = textTail
			}
			s.shapeRun(sub[p.a:p.b], base+p.a, f, tail, penX, gg, out, fit, p.emoji)
			for _, g := range gg.glyphs[from:] {
				penX = max(penX, g.X+g.Advance)
			}
			from = len(gg.glyphs)
		}
		base += run.Len
	}
	out.Width = fx(penX) / s.scale
	out.Glyphs = gg
	if len(gg.glyphs) > 0 {
		var asc, desc fixed.Int26_6
		for _, g := range gg.glyphs {
			asc = max(asc, g.Ascent)
			desc = max(desc, g.Descent)
		}
		out.Metrics = port.Metrics{Ascent: fx(asc) / s.scale, Descent: fx(desc) / s.scale}
	} else if len(runs) > 0 {
		var m port.Metrics
		for _, r := range runs {
			rm := s.FontMetrics(r.Font)
			m.Ascent = max(m.Ascent, rm.Ascent)
			m.Descent = max(m.Descent, rm.Descent)
		}
		out.Metrics = m
	}
	return out
}

type emojiPart struct {
	a, b  int
	emoji bool
}

// emojiParts cuts sub where the font has to change for emoji. Gio picks a
// face per rune, so in "1" + U+FE0F + U+20E3 the digit comes from the text
// font and the keycap from another, side by side, a heart with U+FE0F stays
// a text glyph, and a text-default base with a skin tone ("261D 1F3FD")
// comes out as an outline next to a colour swatch. A grapheme cluster that
// is emoji (emojiPresentation, the one rule) is therefore shaped on its own
// with the emoji font named as its font, which forms the sequence. Text
// with no code point that can make a cluster emoji (mayBeEmoji), nearly all
// text, is one part and is not segmented here.
func (s *renderer) emojiParts(sub string) []emojiPart {
	whole := []emojiPart{{0, len(sub), false}}
	if emojiFamily == "" || !s.sysFonts || !s.emojiIn || !mayBeEmoji(sub) {
		return whole
	}
	var parts []emojiPart
	off := 0
	s.seg.Init([]rune(sub))
	for it := s.seg.GraphemeIterator(); it.Next(); {
		g := it.Grapheme().Text
		n := 0
		for _, r := range g {
			n += utf8.RuneLen(r)
		}
		em := emojiPresentation(g)
		if k := len(parts); k > 0 && parts[k-1].emoji == em {
			parts[k-1].b = off + n
		} else {
			parts = append(parts, emojiPart{off, off + n, em})
		}
		off += n
	}
	if off != len(sub) || len(parts) == 0 {
		return whole
	}
	return parts
}

// hasEmoji reports whether a grapheme cluster of str is emoji
// (emojiPresentation): the emoji file is then loaded (shaperFor).
func (s *renderer) hasEmoji(str string) bool {
	if !mayBeEmoji(str) {
		return false
	}
	s.seg.Init([]rune(str))
	for it := s.seg.GraphemeIterator(); it.Next(); {
		if emojiPresentation(it.Grapheme().Text) {
			return true
		}
	}
	return false
}

// fit is the run's code grid (cellfit.go), nil for other text; emoji: sub
// is an emoji part (emojiParts).
func (s *renderer) shapeRun(sub string, base int, f port.FontSpec, tail string, penX fixed.Int26_6, gg *gioGlyphs, out *port.ShapedLine, fit *cellFit, emoji bool) {
	if sub == "" {
		return
	}
	// rune -> byte offsets
	runeByte := make([]int32, 0, len(sub)+1)
	for i := range sub {
		runeByte = append(runeByte, int32(i))
	}
	nr := len(runeByte)
	runeByte = append(runeByte, int32(len(sub)))
	// per-rune visual extent, filled from HarfBuzz clusters
	x0 := make([]float32, nr)
	x1 := make([]float32, nr)
	rtl := make([]bool, nr)

	// grapheme clusters (UAX #29), as rune ranges: code text takes cells by
	// grapheme (cellfit.go), and the line's clusters are its graphemes
	type grapheme struct{ a, b int }
	var graphemes []grapheme
	s.seg.Init([]rune(sub))
	for it := s.seg.GraphemeIterator(); it.Next(); {
		gr := it.Grapheme()
		if gr.Offset >= nr {
			break
		}
		graphemes = append(graphemes, grapheme{gr.Offset, min(gr.Offset+len(gr.Text), nr)})
	}
	// gEnd[r] is the end of the grapheme r is in; gStart[r], r starts one
	var gEnd []int
	var gStart []bool
	if fit != nil {
		gEnd, gStart = make([]int, nr), make([]bool, nr)
		for _, gr := range graphemes {
			gStart[gr.a] = true
			for r := gr.a; r < gr.b; r++ {
				gEnd[r] = gr.b
			}
		}
	}
	// the extent of the grapheme being fitted so far, when the last cluster
	// was a left-to-right one that a later cluster of its grapheme attaches to
	var gLo, gHi fixed.Int26_6
	gOpen := false

	spaceAdv := s.spaceAdvance(f)
	var shift fixed.Int26_6 // accumulated correction of space advances
	s.sh.LayoutString(s.params(f, tail), sub)
	runeAt := 0
	var cMin, cMax fixed.Int26_6 = math.MaxInt32, math.MinInt32
	clusterFirstGlyph := len(gg.glyphs)
	for {
		g, ok := s.sh.NextGlyph()
		if !ok {
			break
		}
		g.X += penX + shift
		gg.glyphs = append(gg.glyphs, g)
		s.noteSynth(gg, f, g)
		gg.byteOf = append(gg.byteOf, int32(base)+runeByte[min(runeAt, nr)])
		cMin, cMax = min(cMin, g.X), max(cMax, g.X+g.Advance)
		if g.Flags&text.FlagClusterBreak == 0 || g.Runes == 0 {
			continue
		}
		n := int(g.Runes)
		isRTL := g.Flags&text.FlagTowardOrigin != 0
		if n == 1 && !isRTL && runeAt < nr && sub[runeByte[runeAt]] == ' ' &&
			len(gg.glyphs)-clusterFirstGlyph == 1 && g.Advance != spaceAdv && spaceAdv > 0 {
			d := spaceAdv - g.Advance
			gg.glyphs[len(gg.glyphs)-1].Advance = spaceAdv
			shift += d
			cMax += d
		}
		attached := false
		if fit != nil && !isRTL && runeAt < nr {
			gs := gg.glyphs[clusterFirstGlyph:]
			if !gStart[runeAt] && gOpen {
				// a later cluster of the grapheme (a combining mark drawn by
				// another face than its base): no cells of its own, drawn
				// over the grapheme's
				s.attachCluster(gs, fit, emoji, cMin, gLo, gHi)
				shift -= cMax - cMin
				cMin, cMax = gLo, gHi
				attached = true
			} else {
				// the grapheme's cells, from all of its runes (the cluster
				// and what of its last grapheme follows it)
				a, b := runeByte[runeAt], runeByte[gEnd[min(runeAt+n, nr)-1]]
				if w, ok := s.fitCluster(gs, sub[runeByte[runeAt]:runeByte[min(runeAt+n, nr)]], sub[a:b], fit, emoji, cMin, cMax-cMin); ok {
					shift += w - (cMax - cMin)
					cMax = cMin + w
				}
				gLo, gHi, gOpen = cMin, cMax, true
			}
		} else {
			gOpen = false
		}
		w := fx(cMax-cMin) / s.scale / float32(n)
		if attached {
			w = 0
		}
		for i := 0; i < n && runeAt+i < nr; i++ {
			k := float32(i)
			if isRTL {
				k = float32(n - 1 - i)
			}
			x0[runeAt+i] = fx(cMin)/s.scale + k*w
			x1[runeAt+i] = x0[runeAt+i] + w
			if attached {
				x1[runeAt+i] = fx(cMax) / s.scale
			}
			rtl[runeAt+i] = isRTL
		}
		// every glyph of this cluster maps to the cluster's first byte
		for j := clusterFirstGlyph; j < len(gg.glyphs); j++ {
			gg.byteOf[j] = int32(base) + runeByte[min(runeAt, nr)]
		}
		runeAt += n
		clusterFirstGlyph = len(gg.glyphs)
		cMin, cMax = math.MaxInt32, math.MinInt32
	}
	// grapheme clusters = union of their runes' extents
	for _, gr := range graphemes {
		a, b := gr.a, gr.b
		lo, hi := x0[a], x1[a]
		for r := a + 1; r < b; r++ {
			lo, hi = min(lo, x0[r]), max(hi, x1[r])
		}
		out.Clusters = append(out.Clusters, port.Cluster{
			Byte: int32(base) + runeByte[a], Len: runeByte[b] - runeByte[a],
			X: lo, Adv: hi - lo, RTL: rtl[a],
		})
	}
}

// ---------------------------------------------------------------- port.Canvas

func toNRGBA(c port.Color) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 24), G: uint8(c >> 16), B: uint8(c >> 8), A: uint8(c)}
}

func (s *renderer) axisAligned() bool { return s.cur.B == 0 && s.cur.D == 0 }

// devRect maps a logical rect to device pixels, snapped to whole pixels so
// carets, selections and rules stay crisp at fractional scales.
func (s *renderer) devRect(r port.Rect) image.Rectangle {
	a, b := s.cur.Apply(r.Min), s.cur.Apply(r.Max)
	return image.Rect(int(math.Round(float64(a.X))), int(math.Round(float64(a.Y))),
		int(math.Round(float64(b.X))), int(math.Round(float64(b.Y)))).Canon()
}

func (s *renderer) path(poly []port.Point) clip.PathSpec {
	var p clip.Path
	p.Begin(s.ops)
	for i, pt := range poly {
		d := s.cur.Apply(pt)
		if i == 0 {
			p.MoveTo(f32.Pt(d.X, d.Y))
		} else {
			p.LineTo(f32.Pt(d.X, d.Y))
		}
	}
	p.Close()
	return p.End()
}

func rectPoly(r port.Rect) []port.Point {
	return []port.Point{r.Min, {X: r.Max.X, Y: r.Min.Y}, r.Max, {X: r.Min.X, Y: r.Max.Y}}
}

func (s *renderer) Fill(r port.Rect, c port.Color) {
	if s.axisAligned() {
		paint.FillShape(s.ops, toNRGBA(c), clip.Rect(s.devRect(r)).Op())
		return
	}
	s.FillPath(rectPoly(r), c)
}

func (s *renderer) FillPath(poly []port.Point, c port.Color) {
	if len(poly) < 3 {
		return
	}
	paint.FillShape(s.ops, toNRGBA(c), clip.Outline{Path: s.path(poly)}.Op())
}

func (s *renderer) Glyphs(l *port.ShapedLine, from, to int, origin port.Point, c port.Color) {
	gg, ok := l.Glyphs.(*gioGlyphs)
	if !ok || len(gg.glyphs) == 0 {
		return
	}
	// glyphs are in logical order, so byteOf is non-decreasing: binary search
	// the start instead of scanning the line once per colour span.
	i := sort.Search(len(gg.byteOf), func(i int) bool { return int(gg.byteOf[i]) >= from })
	buf := s.glyphs[:0]
	for ; i < len(gg.glyphs) && int(gg.byteOf[i]) < to; i++ {
		buf = append(buf, gg.glyphs[i])
	}
	s.glyphs = buf
	if len(buf) == 0 {
		return
	}
	if gg.synth != nil {
		s.drawSynth(gg, i0(gg, from), buf, origin, c)
		return
	}
	s.drawGlyphs(gg, buf, origin, c, 0)
}

func i0(gg *gioGlyphs, from int) int {
	return sort.Search(len(gg.byteOf), func(i int) bool { return int(gg.byteOf[i]) >= from })
}

// noteSynth records that glyph g, the last of gg, was asked in f's weight
// or slant and drawn from a face that has neither: it is then drawn
// emboldened or slanted (drawSynth), never silently plain.
func (s *renderer) noteSynth(gg *gioGlyphs, f port.FontSpec, g text.Glyph) {
	idx, k := faceIndex(g.ID), len(gg.glyphs)-1
	if (f.Weight < 600 && !f.Italic) || idx >= len(s.faceList) || idx < len(s.names) && s.names[idx].Family == emojiFamily {
		return
	}
	var v uint8
	ff := s.faceList[idx].Font
	if f.Weight >= 600 && ff.Weight < font.SemiBold {
		v |= synthBold
	}
	if f.Italic && ff.Style != font.Italic {
		v |= synthItalic
	}
	if v != 0 && gg.synth == nil {
		gg.synth = make([]uint8, k, k+1)
	}
	if gg.synth != nil {
		gg.synth = append(gg.synth[:k], v)
	}
}

// drawSynth draws buf, the glyphs of gg from index i, in runs of the same
// synthesis.
func (s *renderer) drawSynth(gg *gioGlyphs, i int, buf []text.Glyph, origin port.Point, c port.Color) {
	at := func(k int) uint8 {
		if i+k < len(gg.synth) {
			return gg.synth[i+k]
		}
		return 0
	}
	for a := 0; a < len(buf); {
		b := a + 1
		for b < len(buf) && at(b) == at(a) {
			b++
		}
		s.drawGlyphs(gg, buf[a:b], origin, c, at(a))
		a = b
	}
}

// drawGlyphs draws buf; synthBold draws it twice, a hair apart, and
// synthItalic slants it.
func (s *renderer) drawGlyphs(gg *gioGlyphs, buf []text.Glyph, origin port.Point, c port.Color, v uint8) {
	// Shape() paths are relative to the first glyph's dot, in the physical
	// px they were shaped at. Place that dot, then apply any extra scale the
	// view's transforms added on top of the device scale (canvas zoom).
	dot := port.Point{X: origin.X + fx(buf[0].X)/gg.scale, Y: origin.Y}
	d := s.cur.Apply(dot)
	extra := float32(math.Hypot(float64(s.cur.A), float64(s.cur.D))) / gg.scale
	if s.axisAligned() && extra == 1 {
		// Baselines on whole device pixels: every line then rasterises the
		// same way, with crisp horizontal strokes. X stays fractional, as
		// the advances are.
		d.Y = float32(math.Round(float64(d.Y)))
	}
	aff := f32.AffineId().Scale(f32.Point{}, f32.Pt(extra, extra))
	if v&synthItalic != 0 {
		aff = aff.Shear(f32.Point{}, -0.2, 0)
	}
	path := gg.sh.Shape(buf)
	for k := range 1 + int(v&synthBold) {
		dx := float32(k) * max(1, fx(glyphPpem(buf[0].ID))/20) // emboldened: a second pass to the right
		t := op.Affine(aff.Offset(f32.Pt(d.X+dx, d.Y))).Push(s.ops)
		outline := clip.Outline{Path: path}.Op().Push(s.ops)
		paint.ColorOp{Color: toNRGBA(c)}.Add(s.ops)
		paint.PaintOp{}.Add(s.ops)
		outline.Pop()
		if call := gg.sh.Bitmaps(buf); call != (op.CallOp{}) {
			call.Add(s.ops)
		}
		t.Pop()
	}
}

func (s *renderer) PushClip(r port.Rect) {
	var st clip.Stack
	if s.axisAligned() {
		st = clip.Rect(s.devRect(r)).Push(s.ops)
	} else {
		st = clip.Outline{Path: s.path(rectPoly(r))}.Op().Push(s.ops)
	}
	s.stack = append(s.stack, stackEntry{kind: stackClip, prev: s.cur, clip: st})
}

func (s *renderer) PushTransform(a port.Affine) {
	s.stack = append(s.stack, stackEntry{kind: stackTransform, prev: s.cur})
	s.cur = s.cur.Mul(a)
}

func (s *renderer) Pop() {
	n := len(s.stack)
	if n == 0 {
		return
	}
	e := s.stack[n-1]
	s.stack = s.stack[:n-1]
	if e.kind == stackClip {
		e.clip.Pop()
	}
	s.cur = e.prev
}
