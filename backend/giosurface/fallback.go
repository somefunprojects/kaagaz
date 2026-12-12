package giosurface

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	giofont "gioui.org/font"
	gioopentype "gioui.org/font/opentype"
	fontapi "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"
)

// Fallback fonts (fallbackPaths) are loaded lazily, file by file: a file is
// parsed only when a line to be shaped has a rune that the Go fonts lack
// and that file is the one pickFile chooses for it, or (the emoji file) a
// cluster that asks for emoji presentation. Until then only each file's
// character map is read (a few hundred KB in all), on the first rune the Go
// fonts lack.
//
// Why (view/DECISIONS.md, "Memory, 2026-11-20"): go-text copies every table
// it keeps onto the Go heap, so parsing all of them up front held about
// 600 MB of heap and 1 GB resident for a file with no fallback glyph at all;
// Apple Color Emoji alone was two faces with a 194 MB copy of its bitmap
// table each, plus the file's mapping left resident. Now a file is read
// through the file descriptor (no mapping to keep), closed after parsing
// (go-text's Font keeps no reference to its loader or source), and of the
// emoji collection only the first face is parsed.

// fbFile is one fallback font file.
type fbFile struct {
	path  string
	emoji bool           // the colour emoji collection: parse its first face only
	cell  bool           // a monospaced face drawn on a code cell (cellFile): first in code text
	cmaps []fontapi.Cmap // per face that would be parsed
	faces []giofont.FontFace
	tried bool // parsed (or failed to)
}

var fallback struct {
	sync.Mutex
	indexed bool
	files   []*fbFile
	goCmaps []fontapi.Cmap
	which   [2]map[rune]int16 // [mono]: index in files of the file a rune falls back to; -1: the Go fonts or none
}

// cellFile reports whether the fallback file at path is a monospaced face
// whose symbols are drawn for a code cell (Menlo: box drawing and block
// elements edge to edge, arrows, geometric shapes and dingbats one cell
// wide). Code text (a monospaced chain) takes a rune it has from it before
// any other text file: from STIX Two Math, the first text file with U+25B6,
// the triangle is 1.8 cells wide and hangs below the baseline. Menlo ships
// with every macOS since 10.6; what it draws is still fitted to the code
// face's cell (cellfit.go), as any fallback glyph is.
func cellFile(path string) bool { return strings.HasPrefix(filepath.Base(path), "Menlo") }

// fallbackFor is the index of the fallback file that draws r, or -1 when
// the Go fonts have r or no fallback file does; mono: for code text
// (pickFile). fallback must be locked.
func fallbackFor(r rune, mono bool) int {
	if r < 0x80 || len(fallbackPaths) == 0 {
		return -1
	}
	if !fallback.indexed {
		indexFallbacks()
	}
	m := 0
	if mono {
		m = 1
	}
	if i, ok := fallback.which[m][r]; ok {
		return int(i)
	}
	i := -1
	if !inCmaps(fallback.goCmaps, r) {
		i = pickFile(r, mono)
	}
	fallback.which[m][r] = int16(i)
	return i
}

// pickFile is the file a rune the Go fonts lack is drawn from: a rune
// whose default presentation is emoji from the emoji file, any other from
// the first text file that has it, and from the emoji file only when no
// text file does. The emoji file is first in fallbackPaths, but a symbol
// such as U+25B6 (▶) is text by default, and the emoji file draws it as
// the "play button" emoji, a grey rounded square that reads as an empty
// box in a line of code. Gio is made to follow this order by the family
// list renderer.params names (fallbackFaces). For code text (mono) a cell
// file (cellFile) that has r comes before the other text files. fallback
// must be locked.
func pickFile(r rune, mono bool) int {
	em, txt, cell := -1, -1, -1
	for j, f := range fallback.files {
		if f.emoji && em < 0 && inCmaps(f.cmaps, r) {
			em = j
		} else if !f.emoji && txt < 0 && inCmaps(f.cmaps, r) {
			txt = j
		}
		if mono && f.cell && cell < 0 && inCmaps(f.cmaps, r) {
			cell = j
		}
	}
	if cell >= 0 {
		txt = cell
	}
	if em >= 0 && (txt < 0 || emojiDefault(r)) {
		return em
	}
	return txt
}

// emojiDefault reports whether r has Emoji_Presentation=Yes (Unicode
// emoji-data.txt): drawn as an emoji without U+FE0F. In the BMP the list is
// exact; from U+1F000 to U+1FAFF every pictograph counts (a few there are
// text by default, but no text font here draws them better).
func emojiDefault(r rune) bool {
	if r >= 0x1F000 {
		return r <= 0x1FAFF
	}
	if r < 0x231A || r > 0x2B55 {
		return false
	}
	for _, g := range emojiBMP {
		if r >= g[0] && r <= g[1] {
			return true
		}
	}
	return false
}

// emojiPresentation reports whether the grapheme cluster g is drawn as one
// emoji (UTS #51): it is the one place a cluster's presentation is decided.
//
//   - U+FE0E right after the first rune asks for text;
//   - U+FE0F right after an emoji character (emojiChar: "1 FE0F 20E3",
//     "2764 FE0F 200D 1F525") asks for emoji (UTS #51 ED-9a; the bases of
//     emoji-variation-sequences.txt); after any other character ("x" FE0F,
//     a stray selector) it is ignored and the cluster stays text;
//   - the enclosing keycap U+20E3 on a keycap base (0-9, #, *) is emoji;
//   - a first rune that is emoji by default (emojiDefault; flags and tag
//     sequences start with one) is emoji;
//   - a pictographic first rune (extPict) followed by a skin-tone modifier
//     (an emoji modifier sequence, "261D 1F3FD") or joined by U+200D to
//     another pictograph (a ZWJ sequence, "2764 200D 1F525", "26F9 200D
//     2642") is emoji, though its first rune alone is text by default.
//
// Text with none of these, nearly all text, is never segmented (mayBeEmoji).
func emojiPresentation(g []rune) bool {
	if len(g) == 0 || (len(g) > 1 && g[1] == 0xFE0E) {
		return false
	}
	for i, r := range g[1:] {
		if r == 0xFE0F && emojiChar(g[i]) || r == 0x20E3 && keycapBase(g[0]) {
			return true
		}
	}
	if emojiDefault(g[0]) {
		return true
	}
	if !extPict(g[0]) {
		return false
	}
	for i, r := range g[1:] {
		if r >= 0x1F3FB && r <= 0x1F3FF { // Emoji_Modifier
			return true
		}
		if r == 0x200D && i+2 < len(g) && extPict(g[i+2]) {
			return true
		}
	}
	return false
}

// emojiChar reports whether r has the Emoji property (Unicode
// emoji-data.txt): emoji by default (emojiDefault) or text by default with
// an emoji variation sequence (emojiTextBMP, exact; in the supplementary
// planes emojiDefault already counts the whole pictograph range).
func emojiChar(r rune) bool {
	if emojiDefault(r) {
		return true
	}
	if r > 0x3299 {
		return false
	}
	for _, g := range emojiTextBMP {
		if r >= g[0] && r <= g[1] {
			return true
		}
	}
	return false
}

func keycapBase(r rune) bool { return r == '#' || r == '*' || r >= '0' && r <= '9' }

// emojiTextBMP is the code points below U+10000 with Emoji=Yes and
// Emoji_Presentation=No (Unicode emoji-data.txt): text by default, emoji
// with U+FE0F.
var emojiTextBMP = [...][2]rune{
	{0x0023, 0x0023}, {0x002A, 0x002A}, {0x0030, 0x0039}, {0x00A9, 0x00A9},
	{0x00AE, 0x00AE}, {0x203C, 0x203C}, {0x2049, 0x2049}, {0x2122, 0x2122},
	{0x2139, 0x2139}, {0x2194, 0x2199}, {0x21A9, 0x21AA}, {0x2328, 0x2328},
	{0x23CF, 0x23CF}, {0x23ED, 0x23EF}, {0x23F1, 0x23F2}, {0x23F8, 0x23FA},
	{0x24C2, 0x24C2}, {0x25AA, 0x25AB}, {0x25B6, 0x25B6}, {0x25C0, 0x25C0},
	{0x25FB, 0x25FC}, {0x2600, 0x2604}, {0x260E, 0x260E}, {0x2611, 0x2611},
	{0x2618, 0x2618}, {0x261D, 0x261D}, {0x2620, 0x2620}, {0x2622, 0x2623},
	{0x2626, 0x2626}, {0x262A, 0x262A}, {0x262E, 0x262F}, {0x2638, 0x263A},
	{0x2640, 0x2640}, {0x2642, 0x2642}, {0x265F, 0x2660}, {0x2663, 0x2663},
	{0x2665, 0x2666}, {0x2668, 0x2668}, {0x267B, 0x267B}, {0x267E, 0x267E},
	{0x2692, 0x2692}, {0x2694, 0x2697}, {0x2699, 0x2699}, {0x269B, 0x269C},
	{0x26A0, 0x26A0}, {0x26A7, 0x26A7}, {0x26B0, 0x26B1}, {0x26C8, 0x26C8},
	{0x26CF, 0x26CF}, {0x26D1, 0x26D1}, {0x26D3, 0x26D3}, {0x26E9, 0x26E9},
	{0x26F0, 0x26F1}, {0x26F4, 0x26F4}, {0x26F7, 0x26F9}, {0x2702, 0x2702},
	{0x2708, 0x2709}, {0x270C, 0x270D}, {0x270F, 0x270F}, {0x2712, 0x2712},
	{0x2714, 0x2714}, {0x2716, 0x2716}, {0x271D, 0x271D}, {0x2721, 0x2721},
	{0x2733, 0x2734}, {0x2744, 0x2744}, {0x2747, 0x2747}, {0x2763, 0x2764},
	{0x27A1, 0x27A1}, {0x2934, 0x2935}, {0x2B05, 0x2B07}, {0x3030, 0x3030},
	{0x303D, 0x303D}, {0x3297, 0x3297}, {0x3299, 0x3299},
}

// mayBeEmoji reports whether s has a code point that can make a cluster
// emojiPresentation: U+FE0F, U+20E3, U+200D or an emoji-by-default rune
// (the skin-tone modifiers are). Cheap: ASCII is skipped bytewise.
func mayBeEmoji(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			for _, r := range s[i:] {
				if r == 0xFE0F || r == 0x20E3 || r == 0x200D || emojiDefault(r) {
					return true
				}
			}
			return false
		}
	}
	return false
}

// extPict reports whether r is Extended_Pictographic (Unicode emoji-data.txt;
// the BMP part exact, the supplementary planes by block): what can start an
// emoji modifier or ZWJ sequence.
func extPict(r rune) bool {
	if r >= 0x1F000 {
		return r <= 0x1FAFF && (r < 0x1F3FB || r > 0x1F3FF) || r >= 0x1FC00 && r <= 0x1FFFD
	}
	if r < 0xA9 || r > 0x3299 {
		return false
	}
	for _, g := range extPictBMP {
		if r >= g[0] && r <= g[1] {
			return true
		}
	}
	return false
}

var extPictBMP = [...][2]rune{
	{0x00A9, 0x00A9}, {0x00AE, 0x00AE}, {0x203C, 0x203C}, {0x2049, 0x2049},
	{0x2122, 0x2122}, {0x2139, 0x2139}, {0x2194, 0x2199}, {0x21A9, 0x21AA},
	{0x231A, 0x231B}, {0x2328, 0x2328}, {0x2388, 0x2388}, {0x23CF, 0x23CF},
	{0x23E9, 0x23F3}, {0x23F8, 0x23FA}, {0x24C2, 0x24C2}, {0x25AA, 0x25AB},
	{0x25B6, 0x25B6}, {0x25C0, 0x25C0}, {0x25FB, 0x25FE}, {0x2600, 0x2605},
	{0x2607, 0x2612}, {0x2614, 0x2685}, {0x2690, 0x2705}, {0x2708, 0x2712},
	{0x2714, 0x2714}, {0x2716, 0x2716}, {0x271D, 0x271D}, {0x2721, 0x2721},
	{0x2728, 0x2728}, {0x2733, 0x2734}, {0x2744, 0x2744}, {0x2747, 0x2747},
	{0x274C, 0x274C}, {0x274E, 0x274E}, {0x2753, 0x2755}, {0x2757, 0x2757},
	{0x2763, 0x2767}, {0x2795, 0x2797}, {0x27A1, 0x27A1}, {0x27B0, 0x27B0},
	{0x27BF, 0x27BF}, {0x2934, 0x2935}, {0x2B05, 0x2B07}, {0x2B1B, 0x2B1C},
	{0x2B50, 0x2B50}, {0x2B55, 0x2B55}, {0x3030, 0x3030}, {0x303D, 0x303D},
	{0x3297, 0x3297}, {0x3299, 0x3299},
}

var emojiBMP = [...][2]rune{
	{0x231A, 0x231B}, {0x23E9, 0x23EC}, {0x23F0, 0x23F0}, {0x23F3, 0x23F3},
	{0x25FD, 0x25FE}, {0x2614, 0x2615}, {0x2648, 0x2653}, {0x267F, 0x267F},
	{0x2693, 0x2693}, {0x26A1, 0x26A1}, {0x26AA, 0x26AB}, {0x26BD, 0x26BE},
	{0x26C4, 0x26C5}, {0x26CE, 0x26CE}, {0x26D4, 0x26D4}, {0x26EA, 0x26EA},
	{0x26F2, 0x26F3}, {0x26F5, 0x26F5}, {0x26FA, 0x26FA}, {0x26FD, 0x26FD},
	{0x2705, 0x2705}, {0x270A, 0x270B}, {0x2728, 0x2728}, {0x274C, 0x274C},
	{0x274E, 0x274E}, {0x2753, 0x2755}, {0x2757, 0x2757}, {0x2795, 0x2797},
	{0x27B0, 0x27B0}, {0x27BF, 0x27BF}, {0x2B1B, 0x2B1C}, {0x2B50, 0x2B50},
	{0x2B55, 0x2B55},
}

func inCmaps(cs []fontapi.Cmap, r rune) bool {
	for _, c := range cs {
		if _, ok := c.Lookup(r); ok {
			return true
		}
	}
	return false
}

// emojiFile is the index of the emoji collection, or -1.
func emojiFile() int {
	if !fallback.indexed {
		indexFallbacks()
	}
	for i, f := range fallback.files {
		if f.emoji {
			return i
		}
	}
	return -1
}

// indexFallbacks reads the character maps of the Go fonts and of every
// fallback file. fallback must be locked.
func indexFallbacks() {
	fallback.indexed = true
	fallback.which = [2]map[rune]int16{{}, {}}
	for _, ff := range goFaces() {
		fallback.goCmaps = append(fallback.goCmaps, ff.Face.Face().Cmap)
	}
	for _, pat := range fallbackPaths {
		paths, _ := filepath.Glob(pat)
		for _, path := range paths {
			f := &fbFile{path: path, emoji: strings.Contains(filepath.Base(path), "Emoji"), cell: cellFile(path)}
			if f.cmaps = readCmaps(path, f.emoji); len(f.cmaps) > 0 {
				fallback.files = append(fallback.files, f)
			}
		}
	}
}

func readCmaps(path string, firstOnly bool) []fontapi.Cmap {
	fd, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer fd.Close()
	lds, err := opentype.NewLoaders(fd)
	if err != nil {
		return nil
	}
	var out []fontapi.Cmap
	for i, ld := range lds {
		if firstOnly && i > 0 {
			break
		}
		raw, err := ld.RawTable(opentype.MustNewTag("cmap"))
		if err != nil {
			continue
		}
		tb, _, err := tables.ParseCmap(raw)
		if err != nil {
			continue
		}
		if c, _, err := fontapi.ProcessCmap(tb, 0); err == nil {
			out = append(out, c)
		}
	}
	return out
}

// load parses the file once per process. fallback must be locked.
func (f *fbFile) load() []giofont.FontFace {
	if !f.tried {
		f.tried = true
		f.faces = readFaces(f.path, f.emoji)
	}
	return f.faces
}

// mapFaces parses the faces of a font file (of the emoji collection, the
// first only). The name is from when files were mapped; they are now read
// through the file descriptor, which go-text does anyway (it copies each
// table it keeps), and closed when parsed.
func mapFaces(path string) []giofont.FontFace {
	return readFaces(path, strings.Contains(filepath.Base(path), "Emoji"))
}

func readFaces(path string, firstOnly bool) []giofont.FontFace {
	fd, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer fd.Close()
	lds, err := opentype.NewLoaders(fd)
	if err != nil {
		return nil
	}
	var out []giofont.FontFace
	for i, ld := range lds {
		if firstOnly && i > 0 {
			break
		}
		ft, err := fontapi.NewFont(ld)
		if err != nil {
			continue
		}
		gf := gioopentype.DescriptionToFont(ft.Describe())
		gf.Typeface = fbFamily + gf.Typeface
		out = append(out, giofont.FontFace{Face: gtFace{ft}, Font: gf})
	}
	return out
}

// fbFamily prefixes the family of every face parsed here. Gio's system
// font index has most of these files too, and a family named in a query
// matches the system entry first: Gio then parses the file a second time
// itself (all of Apple Symbols, Hiragino or Apple Color Emoji on the heap
// again). A family only these faces carry matches only them.
const fbFamily = "kaagaz fallback: "

// emojiQuoted is our emoji family as a family list names it.
var emojiQuoted = quoteFamily(fbFamily + emojiFamily)

// gtFace is a parsed go-text font as Gio takes it (what gioopentype.Face
// is, for a face we parsed ourselves).
type gtFace struct{ f *fontapi.Font }

func (g gtFace) Face() *fontapi.Face { return fontapi.NewFace(g.f) }

// fallbackNeeds lists the fallback files str needs that have is missing:
// each rune's (fallbackFor) and, when a cluster of str is emoji
// (wantEmoji), the emoji file; mono: str is code text (pickFile). It takes
// the lock only for text that is not all ASCII.
func fallbackNeeds(str string, have []bool, wantEmoji, mono bool) []int {
	ascii := true
	for i := 0; i < len(str); i++ {
		if str[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii || len(fallbackPaths) == 0 {
		return nil
	}
	fallback.Lock()
	defer fallback.Unlock()
	var need []int
	add := func(i int) {
		if i < 0 || (i < len(have) && have[i]) {
			return
		}
		for _, j := range need {
			if j == i {
				return
			}
		}
		need = append(need, i)
	}
	if wantEmoji && emojiFamily != "" {
		add(emojiFile())
	}
	for _, r := range str {
		add(fallbackFor(r, mono))
	}
	return need
}

// fallbackTail is what a part of a line names after its primary chain
// (renderer.params: its own family, then Go): the families of the files its
// runes are drawn from (fallbackFor), in the order pickFile tries files
// (text files, then the emoji file). It only appends, so a rune the chain
// has is drawn from the same face on every line. In an emoji part (emoji)
// the emoji face comes first, so only runes it lacks add a file. A part
// every rune of which the Go fonts have names nothing more: its cost does
// not grow with the fallback files loaded. fams is the families of each
// loaded file by index (fallbackFaces), quoted for Gio's family list
// parser. mono: sub is code text, whose cell files (cellFile) come first.
func fallbackTail(sub string, emoji, mono bool, fams [][]string) string {
	if len(fams) == 0 {
		return ""
	}
	i := 0
	for i < len(sub) && sub[i] < 0x80 {
		i++
	}
	if i == len(sub) {
		return ""
	}
	fallback.Lock()
	var want [256]bool // about 130 files on macOS 15 (the Noto glob); one past is ignored
	var em []fontapi.Cmap
	if emoji {
		if e := emojiFile(); e >= 0 {
			em = fallback.files[e].cmaps
		}
	}
	any := false
	for _, r := range sub[i:] {
		j := fallbackFor(r, mono)
		if j < 0 || j >= len(want) || want[j] || (em != nil && inCmaps(em, r)) {
			continue
		}
		want[j], any = true, true
	}
	var order []int
	if any {
		// cell files (code text only), other text files, the emoji file
		rank := func(f *fbFile) int {
			switch {
			case f.emoji:
				return 2
			case mono && f.cell:
				return 0
			}
			return 1
		}
		for k := range 3 {
			for j, f := range fallback.files {
				if j < len(want) && want[j] && rank(f) == k {
					order = append(order, j)
				}
			}
		}
	}
	fallback.Unlock()
	if !any {
		return ""
	}
	var b strings.Builder
	for _, j := range order {
		if j >= len(fams) {
			continue
		}
		for _, fam := range fams[j] {
			if emoji && fam == emojiQuoted {
				continue
			}
			b.WriteString(", ")
			b.WriteString(fam)
		}
	}
	return b.String()
}

// fallbackFaces returns the faces of the files marked in have, in
// fallbackPaths order, parsing any not parsed yet, and the families of
// each file by index (nil for one not loaded).
//
// Gio resolves a rune not in the run's family by its own order (the
// collection's faces as it indexed them), not pickFile's, so it drew U+25B6
// from the emoji file even with a text file loaded that has it. Naming the
// families a part needs after its own (fallbackTail, renderer.params) makes
// Gio take the first of them that has the rune, which is pickFile's choice.
func fallbackFaces(have []bool) ([]giofont.FontFace, [][]string) {
	fallback.Lock()
	defer fallback.Unlock()
	var out []giofont.FontFace
	fams := make([][]string, len(fallback.files))
	for i, f := range fallback.files {
		if i < len(have) && have[i] {
			for _, ff := range f.load() {
				out = append(out, ff)
				fam := string(ff.Font.Typeface)
				if fam != "" && !slices.Contains(fams[i], fam) {
					fams[i] = append(fams[i], fam)
				}
			}
		}
	}
	return out, fams
}
