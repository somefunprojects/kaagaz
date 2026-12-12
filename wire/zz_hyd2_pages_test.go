package wire

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/display"
)

func TestHyd2PageTextMaxAllPagesAndBoundaries(t *testing.T) {
	if MaxAllPages != 64 {
		t.Fatalf("MaxAllPages = %d, want 64", MaxAllPages)
	}

	const fm = 4096
	ctx := WithFrameMax(context.Background(), fm)
	base := ViewInfo{ID: "hyd2-wire", Kind: ShowReview}
	room, err := PageRoom(fm, base)
	if err != nil {
		t.Fatalf("PageRoom: %v", err)
	}

	// Build lines where binary-line-shaped entries, ZWJ/variation selectors,
	// combining marks, and CRLF land right at room boundaries.
	binLine := fmt.Sprintf("-binary, 123456 bytes, sha256 0123456789ab\n")
	pad := strings.Repeat(binLine, room/len(binLine))
	texts := map[string]string{
		"binary-line-boundary": pad + "+binary, 654321 bytes, sha256 fedcba987654\n" + pad,
		"zwj-and-vs-boundary":  strings.Repeat("a", room-1) + "\u200d\ufe0f" + strings.Repeat("b", room),
		"combining-at-cut":     strings.Repeat("a", room-1) + "\u0301" + strings.Repeat("c", room),
		"crlf-split-check":     strings.Repeat("x", room-2) + "\r\n" + strings.Repeat("y", room),
	}

	for name, text := range texts {
		t.Run(name, func(t *testing.T) {
			ver := TextVersion(text)
			var joined, safe strings.Builder
			pages := 0
			for p := 1; pages == 0 || p <= pages; p++ {
				v := base
				if err := PageText(ctx, &v, text, ver, p, ver); err != nil {
					t.Fatalf("page %d: %v", p, err)
				}
				pages = v.Pages
				if p > 1 {
					r, _ := utf8.DecodeRuneInString(v.Text)
					prev := joined.String()
					if unicode.Is(unicode.M, r) || r == '\u200d' || unicode.Is(unicode.Variation_Selector, r) || (r == '\n' && strings.HasSuffix(prev, "\r")) {
						t.Fatalf("page %d started with split cluster %U after %q", p, r, prev[max(0, len(prev)-4):])
					}
				}
				ok, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				body, err := json.Marshal(answer{OK: ok})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := encodeFrame(fm, KindRes, 1, body); err != nil {
					t.Fatalf("page %d exceeded frame %d: %v", p, fm, err)
				}
				joined.WriteString(v.Text)
				safe.WriteString(display.Safe(v.Text))
			}
			if joined.String() != text || safe.String() != display.Safe(text) {
				t.Fatalf("pages concatenated or escaped did not match whole text")
			}
		})
	}

	// ShowFrameMax picks the smaller of stream FrameMax and r.FrameMax.
	smallCtx := ShowFrameMax(ctx, ShowRequest{FrameMax: 1024})
	if got := FrameMax(smallCtx); got != 1024 {
		t.Fatalf("ShowFrameMax = %d, want 1024", got)
	}
	if got := FrameMax(ShowFrameMax(ctx, ShowRequest{FrameMax: 8192})); got != fm {
		t.Fatalf("ShowFrameMax larger than stream bound = %d, want %d", got, fm)
	}
}
