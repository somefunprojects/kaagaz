package wire

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Magic is the first thing each side writes: not text a shell or a terminal
// would produce, so a stream that is something else is refused at once.
const Magic = "\x00dtw\r\n\x1a\n"

// Kind is a frame's kind. The numbers are note 09's where the meaning is the
// same, so the file protocol can later share the frame layer.
type Kind uint8

const (
	KindHello  Kind = 1  // handshake, each direction once
	KindReq    Kind = 2  // a request; ids chosen by the side that asks, increasing
	KindRes    Kind = 3  // exactly one answer per request
	KindData   Kind = 4  // raw bytes of one transfer (file content); the control channel takes none
	KindEnd    Kind = 5  // end of a bulk transfer (JSON: size + sha256)
	KindCredit Kind = 6  // link-wide byte credit grant for bulk DATA (JSON: bytes)
	KindCancel Kind = 7  // advisory: stop the request or subscription with this id
	KindEvent  Kind = 8  // an event of the subscription whose request had this id
	KindPing   Kind = 9  // liveness probe / reply (JSON: seq, pong)
	KindGoaway Kind = 10 // the sender is closing; the body says why
)

func (k Kind) known() bool {
	switch k {
	case KindHello, KindReq, KindRes, KindData, KindEnd, KindCredit, KindCancel, KindEvent, KindPing, KindGoaway:
		return true
	}
	return false
}

// Frame errors.
var (
	// ErrTooLarge: a frame's stated length is over the bound. Nothing of
	// its body was read.
	ErrTooLarge = errors.New("wire: frame larger than the bound")
	// ErrTruncated: the stream ended inside a frame.
	ErrTruncated = errors.New("wire: stream ended inside a frame")
	// ErrNotDT: the stream does not start with Magic.
	ErrNotDT = errors.New("wire: the other end does not speak the kgz control protocol")
)

// A frame on the stream:
//
//	len:u32le  kind:u8  id:uvarint  body      len counts kind+id+body
//
// One frame layer (DECISIONS 2): the body is JSON in every kind but DATA,
// whose body is raw bytes; content always travels as DATA.

// WriteFrame writes one frame. It refuses a frame over max without writing
// anything.
func WriteFrame(w io.Writer, max int, k Kind, id uint64, body []byte) error {
	buf, err := encodeFrame(max, k, id, body)
	if err != nil {
		return err
	}
	_, err = w.Write(buf)
	return err
}

// encodeFrame is one frame as bytes, or ErrTooLarge.
func encodeFrame(max int, k Kind, id uint64, body []byte) ([]byte, error) {
	var idb [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(idb[:], id)
	size := 1 + n + len(body)
	if size > max {
		return nil, fmt.Errorf("%w: %d bytes, the bound is %d", ErrTooLarge, size, max)
	}
	buf := make([]byte, 0, 4+size)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(size))
	buf = append(buf, byte(k))
	buf = append(buf, idb[:n]...)
	return append(buf, body...), nil
}

// ReadFrame reads one frame. A clean end of stream before the first byte of
// a frame is io.EOF; anywhere else it is ErrTruncated. A length over max is
// ErrTooLarge and an unknown kind or a malformed header ErrProtocol: the
// caller closes the stream, since what follows cannot be trusted to be
// aligned.
func ReadFrame(r *bufio.Reader, max int) (Kind, uint64, []byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		if err == io.EOF {
			return 0, 0, nil, io.EOF
		}
		return 0, 0, nil, truncated(err)
	}
	size := int64(binary.LittleEndian.Uint32(hdr[:]))
	if size > int64(max) {
		return 0, 0, nil, fmt.Errorf("%w: %d bytes, the bound is %d", ErrTooLarge, size, max)
	}
	if size < 2 {
		return 0, 0, nil, Errorf(CodeProtocol, "wire: a frame of %d bytes cannot hold a kind and an id", size)
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(r, data); err != nil {
		return 0, 0, nil, truncated(err)
	}
	k := Kind(data[0])
	if !k.known() {
		return 0, 0, nil, Errorf(CodeProtocol, "wire: unknown frame kind %d", k)
	}
	id, n := binary.Uvarint(data[1:])
	if n <= 0 {
		return 0, 0, nil, Errorf(CodeProtocol, "wire: malformed frame id")
	}
	return k, id, data[1+n:], nil
}

func truncated(err error) error {
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return ErrTruncated
	}
	return err
}

// readMagic reads the peer's Magic.
func readMagic(r *bufio.Reader) error {
	var got [len(Magic)]byte
	n, err := io.ReadFull(r, got[:])
	if string(got[:n]) != Magic[:n] {
		return ErrNotDT
	}
	if err != nil {
		return truncated(err)
	}
	return nil
}
