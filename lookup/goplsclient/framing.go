package goplsclient

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	maxFrameBytes      = 64 << 20
	maxHeaders         = 64
	maxHeaderLineBytes = 8 << 10
)

// encodeFrame formats a JSON-RPC payload using LSP Content-Length framing.
func encodeFrame(body []byte) []byte {
	header := "Content-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n"
	out := make([]byte, len(header)+len(body))
	copy(out, header)
	copy(out[len(header):], body)
	return out
}

// readFrame reads a single LSP Content-Length framed payload from r.
// It returns io.EOF only when EOF occurs cleanly at the boundary before a frame.
func readFrame(r *bufio.Reader) ([]byte, error) {
	contentLength := -1
	headersRead := 0

	for {
		line, cleanEOF, err := readHeaderLine(r, headersRead == 0)
		if err != nil {
			if cleanEOF {
				return nil, io.EOF
			}
			return nil, err
		}
		if !strings.HasSuffix(line, "\r\n") {
			return nil, errors.New("goplsclient: header line missing CRLF")
		}
		line = line[:len(line)-2]
		if line == "" {
			break
		}

		headersRead++
		if headersRead > maxHeaders {
			return nil, fmt.Errorf("goplsclient: too many headers (> %d)", maxHeaders)
		}

		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("goplsclient: malformed header line %q", line)
		}
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, fmt.Errorf("goplsclient: empty header name in %q", line)
		}
		if strings.EqualFold(name, "Content-Length") {
			if contentLength >= 0 {
				return nil, errors.New("goplsclient: duplicate Content-Length header")
			}
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || n < 0 {
				return nil, fmt.Errorf("goplsclient: invalid Content-Length %q", strings.TrimSpace(value))
			}
			if n > maxFrameBytes {
				return nil, fmt.Errorf("goplsclient: Content-Length %d exceeds limit %d", n, maxFrameBytes)
			}
			contentLength = n
		}
	}

	if contentLength < 0 {
		return nil, errors.New("goplsclient: missing Content-Length header")
	}

	body := make([]byte, contentLength)
	if _, err := io.ReadFull(r, body); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return body, nil
}

func readHeaderLine(r *bufio.Reader, allowCleanEOF bool) (string, bool, error) {
	var buf []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(buf)+len(frag) > maxHeaderLineBytes {
			return "", false, fmt.Errorf("goplsclient: header line exceeds %d bytes", maxHeaderLineBytes)
		}
		if len(buf) == 0 && err == nil {
			return string(frag), false, nil
		}
		buf = append(buf, frag...)
		if err == nil {
			return string(buf), false, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if allowCleanEOF && len(buf) == 0 {
				return "", true, io.EOF
			}
			return "", false, io.ErrUnexpectedEOF
		}
		return "", false, err
	}
}
