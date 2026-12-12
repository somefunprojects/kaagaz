package rope

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
)

// The first tests are ported from the AVL rope of an earlier prototype,
// adapted to this API.

func TestNewAndLineMetrics(t *testing.T) {
	r := FromString("alpha\nbravo\n")
	if r.Len() != len("alpha\nbravo\n") || r.LineCount() != 3 {
		t.Fatalf("Len %d LineCount %d", r.Len(), r.LineCount())
	}
	if p := r.OffsetToPoint(6); p != (Point{1, 0}) {
		t.Fatalf("OffsetToPoint(6) = %v", p)
	}
	if off := r.PointToOffset(Point{1, 5}, Left); off != len("alpha\nbravo") {
		t.Fatalf("PointToOffset(1:5) = %d", off)
	}
}

func TestReplacePreservesSnapshot(t *testing.T) {
	r := FromString("hello world")
	snapshot := r
	edited := r.Replace(5, 11, " rope")
	if edited.String() != "hello rope" || snapshot.String() != "hello world" || r.String() != "hello world" {
		t.Fatalf("edited %q snapshot %q original %q", edited, snapshot, r)
	}
}

func TestChunkIterationAndWriteTo(t *testing.T) {
	text := strings.Repeat("0123456789abcdef\n", 700)
	r := FromString(text)
	var got strings.Builder
	for c := range r.Chunks(10, r.Len()-10) {
		got.WriteString(c)
	}
	if got.String() != text[10:len(text)-10] {
		t.Fatal("chunk range mismatch")
	}
	var all bytes.Buffer
	n, err := r.WriteTo(&all)
	if err != nil || n != int64(len(text)) || all.String() != text {
		t.Fatalf("WriteTo = %d, %v", n, err)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestWriteToReturnsWriterError(t *testing.T) {
	n, err := FromString("hello").WriteTo(failingWriter{})
	if !errors.Is(err, io.ErrClosedPipe) || n != 0 {
		t.Fatalf("WriteTo = %d, %v", n, err)
	}
}

func TestUTF16Coordinates(t *testing.T) {
	r := FromString("a🙂b\né𐐀")
	if p := r.OffsetToPointUTF16(len("a🙂")); p != (PointUTF16{0, 3}) {
		t.Fatalf("OffsetToPointUTF16(after emoji) = %v", p)
	}
	if off := r.PointUTF16ToOffset(PointUTF16{0, 3}, Left); off != len("a🙂") {
		t.Fatalf("PointUTF16ToOffset(0:3) = %d", off)
	}
	// Column 2 is between the halves of the surrogate pair: the old rope
	// rejected it, this one clips by bias.
	if off := r.PointUTF16ToOffset(PointUTF16{0, 2}, Left); off != len("a") {
		t.Fatalf("mid-pair, Left = %d", off)
	}
	if off := r.PointUTF16ToOffset(PointUTF16{0, 2}, Right); off != len("a🙂") {
		t.Fatalf("mid-pair, Right = %d", off)
	}
	if off := r.PointUTF16ToOffset(PointUTF16{1, 3}, Left); off != len("a🙂b\né𐐀") {
		t.Fatalf("PointUTF16ToOffset(1:3) = %d", off)
	}
}

func TestRejectsInvalidUTF8AndMidRuneEdits(t *testing.T) {
	mustPanic := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s did not panic", name)
			}
		}()
		f()
	}
	mustPanic("FromString(invalid)", func() { FromString("\xff") })
	r := FromString("a🙂b")
	mustPanic("mid-rune start", func() { r.Replace(2, 2, "x") })
	mustPanic("mid-rune end", func() { r.Replace(0, 3, "x") })
	mustPanic("invalid insert", func() { r.Replace(1, 1, "\xff") })
	mustPanic("out of range", func() { r.Replace(0, r.Len()+1, "") })
	mustPanic("bad line", func() { r.LineStart(1) })
	mustPanic("bad offset", func() { r.OffsetToPoint(-1) })
	if _, err := FromReader(strings.NewReader("ok\xffok")); !errors.Is(err, ErrInvalidUTF8) {
		t.Errorf("FromReader(invalid) error = %v", err)
	}
}

func TestCRLFLineLookup(t *testing.T) {
	r := FromString("a\r\nb")
	if r.LineCount() != 2 || r.LineStart(1) != 3 || r.LineEnd(0) != 1 || r.LineLen(0) != 1 {
		t.Fatalf("LineCount %d LineStart(1) %d LineEnd(0) %d", r.LineCount(), r.LineStart(1), r.LineEnd(0))
	}
	// Positions between '\r' and '\n' clip by bias, and points never land
	// there.
	if r.ClipOffset(2, Left) != 1 || r.ClipOffset(2, Right) != 3 {
		t.Fatal("ClipOffset inside CRLF")
	}
	if off := r.PointToOffset(Point{0, 2}, Right); off != 1 {
		t.Fatalf("PointToOffset(0:2) = %d, want line end 1", off)
	}
}

func TestRandomASCIIEdits(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 42))
	model := strings.Repeat("abcdef\n", 300)
	r := FromString(model)
	for i := range 300 {
		start := rng.IntN(len(model) + 1)
		end := start + rng.IntN(len(model)-start+1)
		var ins strings.Builder
		for range rng.IntN(20) {
			ins.WriteByte("abcdefghijklmnopqrstuvwxyz\n"[rng.IntN(27)])
		}
		r = r.Replace(start, end, ins.String())
		model = model[:start] + ins.String() + model[end:]
		if r.String() != model {
			t.Fatalf("iteration %d model mismatch", i)
		}
	}
}

// End of ported tests.

func TestEmpty(t *testing.T) {
	var r Rope
	checkRope(t, r, "")
	if r.LineCount() != 1 || r.LineStart(0) != 0 || r.LineEnd(0) != 0 {
		t.Fatal("empty rope lines")
	}
	if r.OffsetToPoint(0) != (Point{}) || r.PointToOffset(Point{3, 3}, Right) != 0 ||
		r.UTF16ToOffset(5, Right) != 0 || r.RuneToOffset(5) != 0 || r.ClipOffset(4, Right) != 0 {
		t.Fatal("empty rope conversions")
	}
	if b, ok := r.Cursor(0).NextByte(); ok {
		t.Fatalf("NextByte on empty rope = %q", b)
	}
	for range r.Chunks(0, 0) {
		t.Fatal("Chunks on empty rope yielded")
	}
	checkRope(t, r.Replace(0, 0, "x"), "x")
	checkRope(t, FromString("x").Replace(0, 1, ""), "")
}

// TestFromReader feeds input in awkward pieces: one byte at a time, and
// with a block boundary inside a rune and inside "\r\n".
func TestFromReader(t *testing.T) {
	rng := newRand(t)
	cases := []string{
		"",
		"x",
		strings.Repeat("a", readBlock-1) + "\r\n" + strings.Repeat("b", 1000),
		strings.Repeat("a", readBlock-2) + "😀" + "tail",
		strings.Repeat("😀", readBlock),
		randText(rng, atoms, 100_000),
	}
	for i, s := range cases {
		for _, rd := range []io.Reader{strings.NewReader(s), iotest.OneByteReader(strings.NewReader(s)), iotest.HalfReader(strings.NewReader(s))} {
			r, err := FromReader(rd)
			if err != nil {
				t.Fatalf("case %d: %v", i, err)
			}
			checkRope(t, r, s)
		}
	}
	for _, s := range []string{
		"\xff", // in the final block
		"\xff" + strings.Repeat("a", 2*readBlock),                 // in a full block
		strings.Repeat("a", readBlock-1) + "\x80\x80\x80\x80\x80", // no boundary near a block end
		strings.Repeat("a", 3*readBlock) + "\xc3",                 // truncated rune at EOF
	} {
		if _, err := FromReader(strings.NewReader(s)); !errors.Is(err, ErrInvalidUTF8) {
			t.Errorf("invalid input of %d bytes: err = %v", len(s), err)
		}
	}
	errBoom := errors.New("boom")
	if _, err := FromReader(iotest.ErrReader(errBoom)); !errors.Is(err, errBoom) {
		t.Errorf("read error = %v", err)
	}
}

func TestZeroEditor(t *testing.T) {
	var e Editor
	if e.Len() != 0 || e.Rope().Len() != 0 {
		t.Fatal("zero Editor is not empty")
	}
	e.Replace(0, 0, "hello")
	e.Replace(5, 5, " world")
	checkRope(t, e.Rope(), "hello world")
}

// TestRetainedMemory is the regression test for chunks pinning the 64 KB
// blocks FromReader read them from: after most of a large text is deleted
// in scattered pieces, the heap the rope holds must track the live text.
//
// The ratio does not vary (1.23 in every run measured, loaded or not), but
// one loaded fast (-short) check read 2.48: the first read was over by
// exactly one rope's size, as if garbage of the edits was still counted
// (cause not found; rope and sumtree start no goroutine and hold no
// finalizer or pool). Two collections come before that read, and the test
// fails when two of three builds are over the limit: a rope that retains
// blocks does so on every build.
func TestRetainedMemory(t *testing.T) {
	over := 0
	for range 3 {
		if retainedPerLiveByte(t) > 1.6 {
			over++
		}
		if over == 2 {
			t.Fatal("rope holds over 1.6 bytes of heap per live byte in two builds")
		}
	}
}

func retainedPerLiveByte(t *testing.T) float64 {
	const size = 16 << 20
	r, err := FromReader(strings.NewReader(strings.Repeat("0123456789abcde\n", size/16)))
	if err != nil {
		t.Fatal(err)
	}
	// Keep the first 1 KB of every 16 KB: every 64 KB block keeps live
	// chunks, but 15/16 of the text goes.
	e := NewEditor(r)
	for off := size - 16<<10; off >= 0; off -= 16 << 10 {
		e.Replace(off+1<<10, off+16<<10, "")
	}
	r, e = e.Rope(), nil
	var before, after runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&before)
	live := r.Len()
	r = Rope{}
	runtime.GC()
	runtime.ReadMemStats(&after)
	held := float64(int64(before.HeapAlloc)-int64(after.HeapAlloc)) / float64(live)
	t.Logf("%d live bytes held %.2f bytes of heap per byte", live, held)
	if held > 1.6 {
		t.Logf("over: HeapAlloc %d -> %d, HeapObjects %d -> %d, NumGC %d -> %d",
			before.HeapAlloc, after.HeapAlloc, before.HeapObjects, after.HeapObjects, before.NumGC, after.NumGC)
	}
	return held
}

func TestLine(t *testing.T) {
	r := FromString("one\r\ntwo\nthree")
	for i, want := range []string{"one", "two", "three"} {
		if got := r.Line(i).String(); got != want {
			t.Errorf("Line(%d) = %q, want %q", i, got, want)
		}
	}
}

func ExampleRope_Replace() {
	r := FromString("hello world")
	s := r.Replace(6, 11, "rope")
	fmt.Println(r)
	fmt.Println(s)
	// Output:
	// hello world
	// hello rope
}

func ExampleRope_PointUTF16ToOffset() {
	// An LSP position on the second line, after an emoji (2 UTF-16 units).
	r := FromString("package main\r\n😀 := 1\r\n")
	off := r.PointUTF16ToOffset(PointUTF16{Line: 1, Col: 2}, Left)
	fmt.Println(off, r.OffsetToPoint(off))
	// Output: 18 {1 4}
}
