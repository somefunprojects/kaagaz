package giosurface

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	giofont "gioui.org/font"
	gioopentype "gioui.org/font/opentype"
	"gioui.org/text"
	fontapi "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"

	"github.com/somefunprojects/kaagaz/port"
)

// Faces a host hands over as bytes (port.FontLoader, ruling R47(4)): the
// theme's code or interface face from the host's own files, Fyne's
// monospace font for one (embed/fyne).
//
// A host face is a face of the shaper's collection, after the Go fonts and
// before the fallback files, under the family hostFamily(family): the name
// the host chose, prefixed so that it never matches a system face of the
// same name (as fbFamily does for the fallback files). params maps a
// FontSpec naming the host's family to it, inside the same primary chain as
// any family (chain): a rune the host face lacks is Go Mono's (or Go's,
// after a proportional face), then the fallback files'. So loading a host
// face loads no fallback file: the files stay lazy (fallback.go), and the
// memory budget (zz_memory_test.go) holds.

// maxFontFile bounds the bytes a host may hand over. go-text copies every
// table it keeps onto the heap, so a file is about its size in heap; a
// colour emoji collection (180 MB) would take the editor past its budget.
const maxFontFile = 32 << 20

// hostFace is one font file a host handed over.
type hostFace struct {
	data  string // as given, to tell the same file from another
	faces []giofont.FontFace
}

// hostPrefix prefixes the family of every host face (hostFamily).
const hostPrefix = "kaagaz host: "

// hostFamily is the family Gio knows the host's family by. A host family
// is its exact name (LoadFont's map, view.Theme.LoadFonts' guard), but Gio
// matches family names folded (go-text font.NormalizeFamily: lower case,
// spaces and tabs dropped), so "Case" and "case", or "Code Font" and
// "CodeFont", would be one family to it and text in one drawn from the
// other's bytes. The name is therefore escaped so that folding leaves it
// as it is: every rune folding would change (an upper-case letter, a
// space, a tab), every '%' and every byte of invalid UTF-8 is written
// %xx, byte by byte. Two exact names give two names folding keeps apart
// (TestHostFamilySurvivesGioFolding).
func hostFamily(family string) string {
	var b strings.Builder
	b.WriteString(hostPrefix)
	for i := 0; i < len(family); {
		r, n := utf8.DecodeRuneInString(family[i:])
		if r == utf8.RuneError && n <= 1 || r == '%' || r == ' ' || r == '\t' || unicode.ToLower(r) != r {
			for _, c := range []byte(family[i : i+n]) {
				fmt.Fprintf(&b, "%%%02x", c)
			}
		} else {
			b.WriteString(family[i : i+n])
		}
		i += n
	}
	return b.String()
}

// unhostFamily is the host's family name a hostFamily name stands for.
func unhostFamily(fam string) string {
	fam = strings.TrimPrefix(fam, hostPrefix)
	if out, err := url.PathUnescape(fam); err == nil {
		return out
	}
	return fam
}

// LoadFont implements port.FontLoader.
func (s *renderer) LoadFont(f port.FontFile) error {
	if f.Family == "" {
		return errors.New("font file has no family name to be known by")
	}
	if old, ok := s.host[f.Family]; ok && old.data == f.Data {
		return nil
	}
	faces, err := parseFontFile(f)
	if err != nil {
		if _, ok := s.host[f.Family]; ok {
			delete(s.host, f.Family)
			s.fontsChanged()
		}
		return fmt.Errorf("font %q: %w", f.Family, err)
	}
	if s.host == nil {
		s.host = map[string]hostFace{}
	}
	s.host[f.Family] = hostFace{data: f.Data, faces: faces}
	s.fontsChanged()
	return nil
}

// CheckFont reports whether a view would take f (port.FontLoader), and if
// not why, without loading it anywhere: for a host that wants the answer
// before it sets a look (the view reports it later, at its next frame).
func CheckFont(f port.FontFile) error {
	if f.Family == "" {
		return errors.New("font file has no family name to be known by")
	}
	if _, err := parseFontFile(f); err != nil {
		return fmt.Errorf("font %q: %w", f.Family, err)
	}
	return nil
}

// fontsChanged rebuilds the shaper and forgets what was measured with the
// faces before: a family's chain, metrics and space advance.
func (s *renderer) fontsChanged() {
	clear(s.metrics)
	clear(s.spaceAdv)
	clear(s.chains)
	s.newShaper()
}

// parseFontFile reads every face of a font file (or collection), for the
// family f.Family. It never panics: a parser panic on hostile bytes is an
// error like any other.
func parseFontFile(f port.FontFile) (faces []giofont.FontFace, err error) {
	if len(f.Data) == 0 {
		return nil, errors.New("font file is empty")
	}
	if len(f.Data) > maxFontFile {
		return nil, fmt.Errorf("font file is %d MB, over the %d MB the editor takes", len(f.Data)>>20, maxFontFile>>20)
	}
	defer func() {
		if p := recover(); p != nil {
			faces, err = nil, fmt.Errorf("font file is malformed (the parser failed: %v)", p)
		}
	}()
	lds, err := opentype.NewLoaders(strings.NewReader(f.Data))
	if err != nil {
		return nil, fmt.Errorf("not a TrueType or OpenType font: %v", err)
	}
	var first error
	for _, ld := range lds {
		ft, err := fontapi.NewFont(ld)
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		gf := gioopentype.DescriptionToFont(ft.Describe())
		gf.Typeface = giofont.Typeface(hostFamily(f.Family))
		faces = append(faces, giofont.FontFace{Face: gtFace{ft}, Font: gf})
	}
	if len(faces) == 0 {
		if first == nil {
			first = errors.New("no face in it")
		}
		return nil, fmt.Errorf("no usable face: %v", first)
	}
	// A face that maps no character draws nothing: it would turn every
	// rune over to the fallback while seeming to work.
	if _, ok := faces[0].Face.Face().Cmap.Lookup('a'); !ok {
		any := false
		for _, r := range []rune{'0', ' ', 0x4E00, 0x3042, 0x0410, 0x05D0, 0x0627} {
			if _, ok := faces[0].Face.Face().Cmap.Lookup(r); ok {
				any = true
				break
			}
		}
		if !any {
			return nil, errors.New("its character map has none of the common characters (Latin, digits, CJK, Cyrillic, Hebrew, Arabic)")
		}
	}
	return faces, nil
}

// hostFaces is every host face, by family name in a fixed order (so equal
// registrations build equal shapers).
func (s *renderer) hostFaces() []giofont.FontFace {
	if len(s.host) == 0 {
		return nil
	}
	fams := make([]string, 0, len(s.host))
	for f := range s.host {
		fams = append(fams, f)
	}
	slices.Sort(fams)
	var out []giofont.FontFace
	for _, f := range fams {
		out = append(out, s.host[f].faces...)
	}
	return out
}

// family is the family Gio is asked for when a FontSpec names fam: the
// host's face when one is registered under fam, quoted for Gio's family
// list parser; fam itself otherwise.
func (s *renderer) family(fam string) string {
	if _, ok := s.host[fam]; ok {
		return quoteFamily(hostFamily(fam))
	}
	return fam
}

// ---------------------------------------------------------------- which face

// faceIndex is the index, in the shaper's faces, of the face that drew g:
// Gio packs it into the top 16 bits of a glyph id (text/shaper.go,
// newGlyphID, Gio v0.10.3; TestFaceAtPinsGioGlyphID fails if that moves).
// The faces we hand Gio come first, in our order (newShaperImpl loads the
// collection in order); faces Gio finds itself in the system follow.
func faceIndex(id text.GlyphID) int { return int(uint64(id) >> 48) }

// FaceAt implements port.FaceReporter.
func (s *renderer) FaceAt(l *port.ShapedLine, off int) port.Face {
	gg, ok := l.Glyphs.(*gioGlyphs)
	if !ok || len(gg.glyphs) == 0 || off < 0 || off >= len(l.Text) {
		return port.Face{}
	}
	// the glyph of the cluster holding off: the last whose cluster starts at or before it
	// (glyphs are in logical order, so byteOf does not decrease)
	k := sort.Search(len(gg.byteOf), func(i int) bool { return int(gg.byteOf[i]) > off }) - 1
	if k < 0 {
		return port.Face{}
	}
	i := faceIndex(gg.glyphs[k].ID)
	if i < len(gg.faces) {
		return gg.faces[i]
	}
	return port.Face{Source: port.FaceSystem}
}

// faceNames names each face of a collection as FaceAt reports it.
func faceNames(faces []giofont.FontFace, builtin int) []port.Face {
	out := make([]port.Face, len(faces))
	for i, ff := range faces {
		fam := string(ff.Font.Typeface)
		switch {
		case i < builtin:
			out[i] = port.Face{Family: fam, Source: port.FaceBuiltin}
		case strings.HasPrefix(fam, hostPrefix):
			out[i] = port.Face{Family: unhostFamily(fam), Source: port.FaceHost}
		default:
			out[i] = port.Face{Family: strings.TrimPrefix(fam, fbFamily), Source: port.FaceFallback}
		}
	}
	return out
}
