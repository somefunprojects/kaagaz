package buffer

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Encoding is a file's character encoding. The text itself is always
// UTF-8; other encodings are transcoded on Open and Save.
type Encoding uint8

const (
	UTF8 Encoding = iota
	UTF16LE
	UTF16BE
)

// LineEnding is a line terminator.
type LineEnding uint8

const (
	LF   LineEnding = iota // "\n"
	CRLF                   // "\r\n"
)

// String returns the terminator's bytes.
func (l LineEnding) String() string {
	if l == CRLF {
		return "\r\n"
	}
	return "\n"
}

// Format describes how a text is stored on disk. Line endings are stored
// raw in the text, byte for byte; EOL only tells an editor what to insert
// for a new line.
type Format struct {
	Encoding Encoding
	BOM      bool       // the file starts with a byte order mark
	EOL      LineEnding // the more common terminator (LF on a tie)
	MixedEOL bool       // both LF and CRLF terminators occur
	LoneCR   bool       // a '\r' not followed by '\n' occurs (not a line break)
}

var (
	bomUTF8    = []byte{0xEF, 0xBB, 0xBF}
	bomUTF16LE = []byte{0xFF, 0xFE}
	bomUTF16BE = []byte{0xFE, 0xFF}
)

// Open reads a file's bytes and returns a buffer holding its text.
//
// A byte order mark decides the encoding and is remembered; without one
// the bytes are decoded as opts.Encoding. If they do not decode losslessly
// (invalid UTF-8, an odd UTF-16 length, an unpaired surrogate), the
// buffer opens read-only: its text shows each undecodable byte (or unit)
// as U+FFFD, and Save writes the original bytes back unchanged. The
// caller can offer to reopen it with another encoding.
func Open(r io.Reader, opts Options) (*Buffer, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return newBuffer(decode(data, opts.Encoding), opts), nil
}

// OpenFile is Open on the named file.
func OpenFile(name string, opts Options) (*Buffer, error) {
	f, err := diskguard.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Open(f, opts)
}

func decode(data []byte, enc Encoding) *Snapshot {
	file := data
	bom := false
	switch {
	case bytes.HasPrefix(data, bomUTF8):
		enc, bom, data = UTF8, true, data[len(bomUTF8):]
	case bytes.HasPrefix(data, bomUTF16LE):
		enc, bom, data = UTF16LE, true, data[len(bomUTF16LE):]
	case bytes.HasPrefix(data, bomUTF16BE):
		enc, bom, data = UTF16BE, true, data[len(bomUTF16BE):]
	}
	var text string
	ok := true
	if enc == UTF8 {
		ok = utf8.Valid(data)
		if ok {
			text = string(data)
		} else {
			text = replaceInvalid(data)
		}
	} else {
		text, ok = decodeUTF16(data, enc)
	}
	r := rope.FromString(text)
	s := &Snapshot{text: r, format: detectFormat(r, enc, bom)}
	if !ok {
		s.readOnly, s.raw = roBytes, string(file)
	}
	return s
}

func bomFor(enc Encoding) []byte {
	switch enc {
	case UTF16LE:
		return bomUTF16LE
	case UTF16BE:
		return bomUTF16BE
	}
	return bomUTF8
}

// replaceInvalid returns data with every byte that is not part of a valid
// UTF-8 sequence replaced by U+FFFD, one per byte, so the display keeps
// the file's shape.
func replaceInvalid(data []byte) string {
	var b strings.Builder
	b.Grow(len(data))
	for len(data) > 0 {
		r, n := utf8.DecodeRune(data)
		if r == utf8.RuneError && n == 1 {
			b.WriteRune(utf8.RuneError)
		} else {
			b.Write(data[:n])
		}
		data = data[n:]
	}
	return b.String()
}

// decodeUTF16 transcodes data to UTF-8. ok is false if data has an odd
// length or an unpaired surrogate; the text then has U+FFFD in their place.
func decodeUTF16(data []byte, enc Encoding) (string, bool) {
	ok := len(data)%2 == 0
	unit := func(i int) uint16 {
		if enc == UTF16LE {
			return uint16(data[i]) | uint16(data[i+1])<<8
		}
		return uint16(data[i])<<8 | uint16(data[i+1])
	}
	var b strings.Builder
	b.Grow(len(data))
	n := len(data) &^ 1
	for i := 0; i < n; i += 2 {
		u := rune(unit(i))
		switch {
		case utf16.IsSurrogate(u) && u < 0xDC00 && i+3 < n:
			if r := utf16.DecodeRune(u, rune(unit(i+2))); r != utf8.RuneError {
				b.WriteRune(r)
				i += 2
				continue
			}
			fallthrough
		case utf16.IsSurrogate(u):
			ok = false
			b.WriteRune(utf8.RuneError)
		default:
			b.WriteRune(u)
		}
	}
	if !ok && n < len(data) {
		b.WriteRune(utf8.RuneError)
	}
	return b.String(), ok
}

// FormatAs returns the format of the snapshot's text written in f's
// encoding and byte order mark: its line endings scanned now.
func (s *Snapshot) FormatAs(f Format) Format { return detectFormat(s.text, f.Encoding, f.BOM) }

// detectFormat scans the line endings of r.
func detectFormat(r rope.Rope, enc Encoding, bom bool) Format {
	f := Format{Encoding: enc, BOM: bom}
	var lf, crlf int
	prevCR := false
	for c := range r.Chunks(0, r.Len()) {
		for i := 0; i < len(c); i++ {
			switch c[i] {
			case '\n':
				if prevCR {
					crlf++
				} else {
					lf++
				}
			default:
				if prevCR {
					f.LoneCR = true
				}
			}
			prevCR = c[i] == '\r'
		}
	}
	if prevCR {
		f.LoneCR = true
	}
	if crlf > lf {
		f.EOL = CRLF
	}
	f.MixedEOL = lf > 0 && crlf > 0
	return f
}

// Encode writes the snapshot as its file: re-encoded, with its byte order
// mark if it had one. A read-only snapshot writes the bytes it was opened
// from.
func (s *Snapshot) Encode(w io.Writer) error {
	if s.readOnly != roNone {
		_, err := io.WriteString(w, s.raw)
		return err
	}
	if s.format.BOM {
		if _, err := w.Write(bomFor(s.format.Encoding)); err != nil {
			return err
		}
	}
	if s.format.Encoding == UTF8 {
		_, err := s.text.WriteTo(w)
		return err
	}
	bw := bufio.NewWriter(w)
	var unit [4]byte
	put := func(u uint16) {
		if s.format.Encoding == UTF16LE {
			unit[0], unit[1] = byte(u), byte(u>>8)
		} else {
			unit[0], unit[1] = byte(u>>8), byte(u)
		}
		bw.Write(unit[:2])
	}
	for c := range s.text.Chunks(0, s.text.Len()) {
		for _, r := range c {
			if r1, r2 := utf16.EncodeRune(r); r1 != utf8.RuneError {
				put(uint16(r1))
				put(uint16(r2))
			} else {
				put(uint16(r))
			}
		}
		if _, err := bw.Write(nil); err != nil { // a writer that stops early (a head sample) ends the walk
			return err
		}
	}
	return bw.Flush()
}

// Save writes the current snapshot to w (see Snapshot.Encode) and records
// its revision as the last saved one, which stays pinned until the next
// save. It returns that revision.
//
// Save takes a successful write to w as the file being saved. When the
// write is only a step (to a temporary file that is then renamed, say),
// encode the snapshot with Snapshot.Encode and call MarkSaved once the
// last step has succeeded; SaveFile does that.
func (b *Buffer) Save(w io.Writer) (Rev, error) {
	b.saveMu.Lock()
	defer b.saveMu.Unlock()
	s := b.Snapshot()
	if err := s.Encode(w); err != nil {
		return 0, err
	}
	b.recordSave(s)
	return s.rev, nil
}

// MarkSaved records s, a snapshot of this buffer that the caller has
// written to disk, as the last saved revision (pinned until the next save).
// Call it after the write has fully succeeded, so a failed rename never
// leaves the buffer claiming a save. It reports ErrRev for a snapshot of
// another buffer, or one older than the revision already recorded.
func (b *Buffer) MarkSaved(s *Snapshot) error {
	head := b.Snapshot()
	if s == nil || s.log.cache != head.log.cache || s.rev > head.rev {
		return fmt.Errorf("%w: snapshot is not of this buffer", ErrRev)
	}
	b.saveMu.Lock()
	defer b.saveMu.Unlock()
	if s.rev < b.Saved() {
		return fmt.Errorf("%w: revision %d is older than the saved %d", ErrRev, s.rev, b.Saved())
	}
	b.recordSave(s)
	return nil
}

func (b *Buffer) recordSave(s *Snapshot) {
	b.mu.Lock()
	unpin := b.pinLocked(s)
	old := b.unpinSave
	b.saved, b.unpinSave = s.rev, unpin
	b.mu.Unlock()
	old()
}

// Saved returns the revision last saved, or 0 (the revision opened).
func (b *Buffer) Saved() Rev {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.saved
}

// SaveFile saves to the named file atomically: it writes a temporary file
// in the same directory, syncs it and renames it over name, so a crash
// leaves either the old file or the new one. The new file gets the old
// one's permissions, or 0644.
func (b *Buffer) SaveFile(name string) (Rev, error) {
	b.saveMu.Lock()
	defer b.saveMu.Unlock()
	mode := os.FileMode(0o644)
	if fi, err := diskguard.Stat(name); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := diskguard.CreateTemp(filepath.Dir(name), "."+filepath.Base(name)+".*")
	if err != nil {
		return 0, err
	}
	defer diskguard.Remove(tmp.Name()) // fails harmlessly after the rename
	s := b.Snapshot()
	bw := bufio.NewWriterSize(tmp, 1<<16)
	err = s.Encode(bw)
	if err == nil {
		err = bw.Flush()
	}
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = diskguard.Rename(tmp.Name(), name)
	}
	if err != nil {
		return 0, fmt.Errorf("buffer: saving %s: %w", name, err)
	}
	b.recordSave(s)
	return s.rev, nil
}
