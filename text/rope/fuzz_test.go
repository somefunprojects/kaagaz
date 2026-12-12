package rope

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// FuzzReplace applies a fuzzer-chosen sequence of replacements and checks
// R1-R4 against the string model, with an O(n) oracle (checkEveryOffset)
// so that the fuzzer runs fast enough to explore.
func FuzzReplace(f *testing.F) {
	f.Add("hello\r\nworld", []byte{3, 0, 1, 7, 2, 9, 0, 200, 1})
	f.Add(strings.Repeat("😀\r", 100), []byte{255, 4, 2, 13, 99, 0, 1, 1, 1, 8})
	f.Fuzz(func(t *testing.T, init string, ops []byte) {
		model := strings.ToValidUTF8(init[:min(len(init), 2048)], "\uFFFD")
		r := FromString(model)
		src := bytesSource(ops)
		for len(src) > 0 && len(model) < 2048 {
			start := floorRuneModel(model, src.IntN(len(model)+1))
			end := floorRuneModel(model, start+src.IntN(len(model)-start+1))
			text := strings.Repeat(atoms[src.IntN(len(atoms))], 1+src.IntN(150))
			if src.IntN(3) == 0 {
				text = ""
			}
			r = r.Replace(start, end, text)
			model = model[:start] + text + model[end:]
		}
		checkRope(t, r, model)
		checkEveryOffset(t, r, model)
	})
}

// checkEveryOffset checks R3 and the offset conversions at every offset of
// s against values computed in one pass over s.
func checkEveryOffset(t *testing.T, r Rope, s string) {
	t.Helper()
	line, col, col16, units, runes := 0, 0, 0, 0, 0
	for off := 0; off <= len(s); off++ {
		clean := off == len(s) || utf8.RuneStart(s[off])
		if clean {
			if p := r.OffsetToPoint(off); p != (Point{line, col}) {
				t.Fatalf("OffsetToPoint(%d) = %v, want %d:%d", off, p, line, col)
			}
			if p := r.OffsetToPointUTF16(off); p != (PointUTF16{line, col16}) {
				t.Fatalf("OffsetToPointUTF16(%d) = %v, want %d:%d", off, p, line, col16)
			}
			if u := r.OffsetToUTF16(off); u != units || r.UTF16ToOffset(u, Left) != off {
				t.Fatalf("OffsetToUTF16(%d) = %d, want %d", off, u, units)
			}
			if n := r.OffsetToRune(off); n != runes || r.RuneToOffset(n) != off {
				t.Fatalf("OffsetToRune(%d) = %d, want %d", off, n, runes)
			}
			if !(off > 0 && off < len(s) && s[off-1] == '\r' && s[off] == '\n') {
				if got := r.PointToOffset(Point{line, col}, Left); got != off {
					t.Fatalf("PointToOffset(%d:%d) = %d, want %d", line, col, got, off)
				}
				if got := r.PointUTF16ToOffset(PointUTF16{line, col16}, Left); got != off {
					t.Fatalf("PointUTF16ToOffset(%d:%d) = %d, want %d", line, col16, got, off)
				}
			}
		}
		if off == len(s) {
			break
		}
		col++
		if clean {
			_, size := utf8.DecodeRuneInString(s[off:])
			col16 += size/4 + 1 // 4-byte runes are two UTF-16 units
			units += size/4 + 1
			runes++
		}
		if s[off] == '\n' {
			line, col, col16 = line+1, 0, 0
		}
	}
	if r.LineCount() != line+1 {
		t.Fatalf("LineCount() = %d, want %d", r.LineCount(), line+1)
	}
}

var fuzzAtoms = []string{"\r", "\n", "😀", "中", "é", "x", "\r\n"}

func FuzzEditor(f *testing.F) {
	f.Add(uint16(500), []byte{1, 2, 3, 4, 5, 6, 7, 8, 9})
	f.Fuzz(func(t *testing.T, n0 uint16, data []byte) {
		src := bytesSource(data)
		var b strings.Builder
		for i := 0; i < int(n0%3000); i++ {
			b.WriteString(fuzzAtoms[(i*7+int(n0))%len(fuzzAtoms)])
		}
		model := b.String()
		ed := NewEditor(FromString(model))
		type snap struct {
			r Rope
			s string
		}
		var snaps []snap
		for len(src) > 0 && len(model) < 20000 {
			cur := ed.Rope()
			ss := seams(cur)
			var start int
			if len(ss) > 0 && src.IntN(2) == 0 {
				start = ss[src.IntN(len(ss))] - src.IntN(4)
			} else {
				start = src.IntN(len(model) + 1)
			}
			start = floorB(model, start)
			end := floorB(model, start+src.IntN(300))
			if src.IntN(3) == 0 {
				end = start
			}
			text := strings.Repeat(fuzzAtoms[src.IntN(len(fuzzAtoms))], src.IntN(140))
			ed.Replace(start, end, text)
			model = model[:start] + text + model[end:]
			if src.IntN(2) == 0 {
				snaps = append(snaps, snap{ed.Rope(), model})
			}
		}
		r := ed.Rope()
		checkRope(t, r, model)
		for _, s := range snaps {
			if s.r.String() != s.s {
				t.Fatal("snapshot changed")
			}
			checkChunks(t, s.r)
		}
	})
}
