package bytetext

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"testing"
)

// naiveLines is the reference splitter: a byte-at-a-time reading of the rule
// "a line ends after \n, after \r\n, or after a \r not followed by \n".
func naiveLines(b []byte) [][]byte {
	var lines [][]byte
	start := 0
	for i := 0; i < len(b); i++ {
		switch {
		case b[i] == '\n':
		case b[i] == '\r' && (i+1 == len(b) || b[i+1] != '\n'):
		default:
			continue
		}
		lines = append(lines, b[start:i+1])
		start = i + 1
	}
	if start < len(b) {
		lines = append(lines, b[start:])
	}
	return lines
}

func linesOf(t *Text) [][]byte {
	var out [][]byte
	for i := range t.Lines() {
		out = append(out, t.Line(i))
	}
	return out
}

func TestLines(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"a", []string{"a"}},
		{"a\n", []string{"a\n"}},
		{"\n", []string{"\n"}},
		{"\n\n", []string{"\n", "\n"}},
		{"a\r\n", []string{"a\r\n"}},
		{"a\r", []string{"a\r"}},
		{"\r", []string{"\r"}},
		{"\r\r\n", []string{"\r", "\r\n"}},
		{"\n\r", []string{"\n", "\r"}},
		{"a\rb\nc\r\nd", []string{"a\r", "b\n", "c\r\n", "d"}},
		{"a\r\r\rb", []string{"a\r", "\r", "\r", "b"}},
		{UTF8BOM + "x\n", []string{UTF8BOM + "x\n"}},
		{"\x00\xff\n\xfe", []string{"\x00\xff\n", "\xfe"}},
	}
	for _, tt := range tests {
		got := linesOf(New([]byte(tt.in)))
		var want [][]byte
		for _, s := range tt.want {
			want = append(want, []byte(s))
		}
		if !slices.EqualFunc(got, want, bytes.Equal) {
			t.Errorf("lines of %q = %q, want %q", tt.in, got, want)
		}
	}
}

// checkText checks every property of a Text's line index against b.
func checkText(t *testing.T, b []byte) {
	t.Helper()
	tx := New(b)
	got := linesOf(tx)
	if want := naiveLines(b); !slices.EqualFunc(got, want, bytes.Equal) {
		t.Fatalf("lines of %q = %q, want %q", b, got, want)
	}
	if !bytes.Equal(bytes.Join(got, nil), b) {
		t.Fatalf("lines of %q do not concatenate back to the input", b)
	}
	if tx.LineStart(tx.Lines()) != len(b) {
		t.Fatalf("LineStart(Lines()) = %d, want %d", tx.LineStart(tx.Lines()), len(b))
	}
	for i, line := range got {
		if len(line) == 0 {
			t.Fatalf("line %d of %q is empty", i, b)
		}
		content := TrimEOL(line)
		if bytes.ContainsAny(content, "\r\n") {
			t.Fatalf("line %d of %q has a terminator inside: %q", i, b, line)
		}
		if tx.EOL(i) == NoEOL && i != len(got)-1 {
			t.Fatalf("line %d of %q is unterminated but not last", i, b)
		}
	}
}

func TestLinesRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	alphabet := []byte("ab \t\r\n\x00\xff")
	for range 20000 {
		b := make([]byte, r.IntN(40))
		for i := range b {
			b[i] = alphabet[r.IntN(len(alphabet))]
		}
		checkText(t, b)
	}
}

func FuzzNew(f *testing.F) {
	for _, s := range []string{"", "\r", "\r\n", "a\rb", "\n\r\n\r", UTF8BOM, "\x00\xff\xfe"} {
		f.Add([]byte(s))
	}
	f.Fuzz(checkText)
}

func TestEOLCounts(t *testing.T) {
	tx := New([]byte("a\nb\r\nc\rd\ne"))
	want := EOLCounts{LF: 2, CRLF: 1, CR: 1, Unterminated: true}
	if got := tx.EOLCounts(); got != want {
		t.Errorf("EOLCounts = %+v, want %+v", got, want)
	}
	if !want.Mixed() {
		t.Error("Mixed() = false for a text with LF, CRLF and CR")
	}
	if (EOLCounts{CRLF: 3, Unterminated: true}).Mixed() {
		t.Error("Mixed() = true for a CRLF-only text")
	}
}

func TestBOM(t *testing.T) {
	if !New([]byte(UTF8BOM + "x")).HasBOM() {
		t.Error("HasBOM() = false with a BOM")
	}
	if New([]byte("\xEF\xBB")).HasBOM() {
		t.Error("HasBOM() = true for a truncated BOM")
	}
}

func TestAlignKey(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", ""},
		{"\n", ""},
		{"  \t\r\n", ""},
		{"\tfoo(x) \r\n", "foo(x)"},
		{"foo", "foo"},
		{" a b \r", "a b"},
		{" x", " x"}, // NBSP stays significant
	}
	for _, tt := range tests {
		if got := AlignKey([]byte(tt.in)); string(got) != tt.want {
			t.Errorf("AlignKey(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestInterner(t *testing.T) {
	var in Interner
	seen := map[string]uint32{}
	r := rand.New(rand.NewPCG(3, 4))
	for range 50000 {
		s := []byte{byte(r.IntN(256)), byte(r.IntN(64))}[:r.IntN(3)]
		id := in.Intern(s)
		if prev, ok := seen[string(s)]; ok {
			if id != prev {
				t.Fatalf("Intern(%q) = %d, earlier %d", s, id, prev)
			}
			continue
		}
		if int(id) != len(seen) {
			t.Fatalf("new string %q got id %d, want next id %d", s, id, len(seen))
		}
		seen[string(s)] = id
	}
	if in.Len() != len(seen) {
		t.Fatalf("Len() = %d, want %d", in.Len(), len(seen))
	}
}
