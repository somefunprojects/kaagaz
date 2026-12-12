package view

import (
	"reflect"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// R78 2: no length that holds or surrounds text is a fixed number of px.
func TestEveryLengthScalesWithTheSize(t *testing.T) {
	base := reflect.ValueOf(defaultSpace(DensityNormal, noteSize))
	for size := float32(10); size <= 32; size++ {
		got := reflect.ValueOf(Theme{Code: port.FontSpec{Size: size}}.Resolve().Space)
		for i := range base.NumField() {
			switch name := base.Type().Field(i).Name; name {
			case "Leading", "at":
			case "Divider":
				if got.Field(i).Float() != 1 {
					t.Errorf("at %v the hairline is %v", size, got.Field(i).Float())
				}
			default:
				want, slack := float32(base.Field(i).Float())*size/noteSize, float32(0.51)
				if name == "BoxHeader" {
					want, slack = float32(int(size*1.5+0.5))-1, 1.01 // a row of code less the px under a box
				}
				if v := float32(got.Field(i).Float()); v < want-slack && !(v == 1 && want < 1) || v > want+slack {
					t.Errorf("at %v %s is %v, want %v", size, name, v, want)
				}
			}
		}
	}
}

func TestRoomFollowsTheLargerFace(t *testing.T) {
	th := Theme{Code: port.FontSpec{Size: 12}, Interface: port.FontSpec{Size: 26}}.Resolve()
	if th.Space.ItemHead != 64 || th.Space.KeyStrip != 52 {
		t.Fatalf("a 26 px interface in rows of %v and %v", th.Space.ItemHead, th.Space.KeyStrip)
	}
	if h := th.RowHeight(th.Code); h != 18 {
		t.Fatalf("12 px code on rows of %v", h)
	}
	if th.Resolve() != th {
		t.Fatal("resolving again changed it")
	}
}

// A wrapped view too narrow for four characters painted no line whole (R36).
func TestRowsWiderThanTheViewAreNotPaintedWhole(t *testing.T) {
	ed := NewEditor(NewDocument("abcdefgh\n", buffer.Options{}), port.FontSpec{Family: "Mono", Size: 32})
	defer ed.Close()
	ed.Wrap, ed.NoStatus = true, true
	for _, w := range []float32{600, 110} {
		ed.Frame(&nopHost{}, port.FrameInfo{Size: port.Point{X: w, Y: 400}, Scale: 2}, &recCanvas{}, fakeShaper{W: 19})
		_, lines := ed.PaintedRows()
		if len(lines) == 0 || (lines[0].SeenFrom == 0 && lines[0].SeenTo == 8 && len(lines[0].SeenMore) == 0) == (w < 200) { // R115: was PaintedLine.Cut; now the bytes seen whole (R93)
			t.Fatalf("%v wide: painted %+v", w, lines)
		}
	}
}

func TestFitCutsToWholeCharacters(t *testing.T) {
	width := func(s string) float32 { return float32(len([]rune(s)) * 10) }
	for _, c := range []struct {
		s    string
		room float32
		want string
	}{{"hello", 50, "hello"}, {"hello", 40, "hel…"}, {"naïve 中文", 70, "naïve …"}, {"hello", 10, "…"}, {"hello", 5, ""}, {"", 50, ""}} {
		if got := Fit(c.s, c.room, width); got != c.want {
			t.Errorf("%q in %v: %q, want %q", c.s, c.room, got, c.want)
		}
	}
}
