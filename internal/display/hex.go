package display

// HexWidth is the number of bytes on one line of a hex dump (HexLine).
const HexWidth = 16

// HexLine is one line of a hex dump of bytes that are not text (not valid
// UTF-8): the offset of b's first byte, then each byte of b (at most
// HexWidth) as two lowercase hex digits, then b again between bars with
// every byte outside printable ASCII (0x20-0x7e) as a dot, the layout of
// hexdump -C:
//
//	00000010  89 50 4e 47 0d 0a 1a 0a  00 01 02 ff fe 07 00 01  |.PNG............|
//
// The hex digits are the bytes; the printable column only helps to read
// them, so it need not be injective. Every byte of the line is printable
// ASCII: nothing in it can move a terminal or draw as nothing. It is the
// one hex dump of the repository: review/reviewdoc shows a side of whole
// content that is not valid UTF-8 as these lines (ruling R16: every byte
// the review holds is shown).
func HexLine(off int, b []byte) string {
	const digits = "0123456789abcdef"
	if len(b) > HexWidth {
		b = b[:HexWidth]
	}
	out := make([]byte, 0, 80)
	o := uint64(off)
	n := 8
	for v := o >> 32; v > 0; v >>= 4 {
		n++
	}
	for i := n - 1; i >= 0; i-- {
		out = append(out, digits[(o>>(4*uint(i)))&0xf])
	}
	out = append(out, ' ')
	for i := range HexWidth {
		if i == HexWidth/2 {
			out = append(out, ' ')
		}
		if i < len(b) {
			out = append(out, ' ', digits[b[i]>>4], digits[b[i]&0xf])
		} else {
			out = append(out, ' ', ' ', ' ')
		}
	}
	out = append(out, ' ', ' ', '|')
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			c = '.'
		}
		out = append(out, c)
	}
	return string(append(out, '|'))
}
