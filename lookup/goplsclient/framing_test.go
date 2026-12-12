package goplsclient

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

type oneByteReader struct {
	data []byte
}

func (r *oneByteReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	p[0] = r.data[0]
	r.data = r.data[1:]
	return 1, nil
}

func TestFramingRoundTrip(t *testing.T) {
	payloads := [][]byte{
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`),
		[]byte(`{"jsonrpc":"2.0","result":{"msg":"café 日本語 😀"}}`),
		[]byte(`{}`),
		[]byte(``),
	}

	var wire bytes.Buffer
	for _, p := range payloads {
		wire.Write(encodeFrame(p))
	}

	// Verify both normal buffered reading and 1-byte chunked delivery.
	for _, useOneByte := range []bool{false, true} {
		var src io.Reader = bytes.NewReader(wire.Bytes())
		if useOneByte {
			src = &oneByteReader{data: wire.Bytes()}
		}
		r := bufio.NewReader(src)
		for i, want := range payloads {
			got, err := readFrame(r)
			if err != nil {
				t.Fatalf("oneByte=%v frame %d: unexpected error: %v", useOneByte, i, err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("oneByte=%v frame %d: got %q, want %q", useOneByte, i, got, want)
			}
		}
		if _, err := readFrame(r); !errors.Is(err, io.EOF) {
			t.Fatalf("oneByte=%v after last frame: got err=%v, want io.EOF", useOneByte, err)
		}
	}
}

func TestReadFrameExtraAndCaseInsensitiveHeaders(t *testing.T) {
	body := `{"hello":"world"}`
	raw := fmt.Sprintf("Content-Type: application/vscode-jsonrpc; charset=utf-8\r\ncontent-length:   %d  \r\nX-Custom: ignored\r\n\r\n%s", len(body), body)
	got, err := readFrame(bufio.NewReader(strings.NewReader(raw)))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(got) != body {
		t.Fatalf("got %q, want %q", got, body)
	}
}

func TestReadFrameErrors(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantEOF bool
	}{
		{
			name:    "empty stream returns io.EOF",
			raw:     "",
			wantEOF: false,
		},
		{
			name:    "truncated inside header",
			raw:     "Content-Length: 10\r\n",
			wantEOF: true,
		},
		{
			name:    "truncated zero body bytes",
			raw:     "Content-Length: 5\r\n\r\n",
			wantEOF: true,
		},
		{
			name:    "truncated partial body",
			raw:     "Content-Length: 10\r\n\r\nhello",
			wantEOF: true,
		},
		{
			name: "missing Content-Length",
			raw:  "Content-Type: application/json\r\n\r\n{}",
		},
		{
			name: "empty headers",
			raw:  "\r\n{}",
		},
		{
			name: "negative Content-Length",
			raw:  "Content-Length: -1\r\n\r\n",
		},
		{
			name: "non-numeric Content-Length",
			raw:  "Content-Length: abc\r\n\r\n",
		},
		{
			name: "duplicate Content-Length",
			raw:  "Content-Length: 2\r\nContent-Length: 2\r\n\r\n{}",
		},
		{
			name: "oversized Content-Length",
			raw:  fmt.Sprintf("Content-Length: %d\r\n\r\n", maxFrameBytes+1),
		},
		{
			name: "missing colon",
			raw:  "Content-Length 2\r\n\r\n{}",
		},
		{
			name: "empty header name",
			raw:  ": 2\r\n\r\n{}",
		},
		{
			name: "LF without CR",
			raw:  "Content-Length: 2\n\n{}",
		},
		{
			name: "oversized header line",
			raw:  "X-Huge: " + strings.Repeat("a", maxHeaderLineBytes) + "\r\nContent-Length: 2\r\n\r\n{}",
		},
		{
			name: "too many headers",
			raw:  strings.Repeat("X-A: b\r\n", maxHeaders+1) + "Content-Length: 2\r\n\r\n{}",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := bufio.NewReader(strings.NewReader(tc.raw))
			_, err := readFrame(r)
			if tc.name == "empty stream returns io.EOF" {
				if !errors.Is(err, io.EOF) {
					t.Fatalf("got err=%v, want io.EOF", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			if tc.wantEOF {
				if !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Fatalf("got err=%v, want io.ErrUnexpectedEOF", err)
				}
			} else if errors.Is(err, io.EOF) {
				t.Fatalf("expected non-EOF error, got io.EOF")
			}
		})
	}
}
