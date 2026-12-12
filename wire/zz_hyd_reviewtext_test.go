package wire

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestHydPageTextBoundariesAndErrors attacks pageCuts and PageText at exact
// multi-byte UTF-8 and CRLF boundaries, out-of-range pages, and malformed
// version strings.
func TestHydPageTextBoundariesAndErrors(t *testing.T) {
	const fm = 4096
	ctx := WithFrameMax(context.Background(), fm)
	base := ViewInfo{ID: "hyd-req", Kind: ShowReview}
	room, err := pageRoom(fm, base, strings.Repeat("0", TextVersionLen))
	if err != nil {
		t.Fatalf("pageRoom: %v", err)
	}

	cases := []struct {
		name      string
		text      string
		validUTF8 bool
	}{
		{
			name:      "4byte-utf8-at-room-boundary",
			text:      strings.Repeat("a", room-2) + "😀" + strings.Repeat("b", room),
			validUTF8: true,
		},
		{
			name:      "3byte-u2028-at-room-boundary",
			text:      strings.Repeat("a", room-2) + "\u2028" + strings.Repeat("c", room),
			validUTF8: true,
		},
		{
			name:      "crlf-at-room-boundary",
			text:      strings.Repeat("a", room-2) + "\r\n" + strings.Repeat("d", room),
			validUTF8: true,
		},
		{
			name:      "invalid-utf8-mixed-with-valid",
			text:      strings.Repeat("a", room-1) + "\xff\xfe" + "日" + strings.Repeat("e", room),
			validUTF8: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ver := TextVersion(tc.text)
			var joined strings.Builder
			pages := -1
			for page := 1; pages < 0 || page <= pages; page++ {
				v := base
				if err := PageText(ctx, &v, tc.text, ver, page, ver); err != nil {
					t.Fatalf("page %d: %v", page, err)
				}
				pages = v.Pages
				if tc.validUTF8 && !utf8.ValidString(v.Text) {
					t.Fatalf("page %d split a UTF-8 rune: %q", page, v.Text)
				}
				ok, err := json.Marshal(v)
				if err != nil {
					t.Fatalf("marshal v: %v", err)
				}
				body, err := json.Marshal(answer{OK: ok})
				if err != nil {
					t.Fatalf("marshal answer: %v", err)
				}
				if _, err := encodeFrame(fm, KindRes, 1, body); err != nil {
					t.Fatalf("page %d exceeds frame %d: %v", page, fm, err)
				}
				joined.WriteString(v.Text)
			}
			if joined.String() != tc.text {
				t.Fatalf("joined %d bytes != original %d bytes", joined.Len(), len(tc.text))
			}

			// Page N+1 past the last page must be refused.
			past := base
			if err := PageText(ctx, &past, tc.text, ver, pages+1, ver); err == nil {
				t.Fatalf("page %d past %d succeeded", pages+1, pages)
			}

			// Page 0 must equal Page 1.
			p0 := base
			if err := PageText(ctx, &p0, tc.text, ver, 0, ""); err != nil || p0.Page != 1 {
				t.Fatalf("page 0: err=%v page=%d", err, p0.Page)
			}
		})
	}

	// Malformed and stale version strings must be refused cleanly.
	text := strings.Repeat("line\n", 1000)
	ver := TextVersion(text)
	for _, badVer := range []string{
		"0000000000000000",
		"short",
		strings.Repeat("a", 64),
		"zzzzzzzzzzzzzzzz",
		"abc\x1b[31m\n",
		"deadbeef\x00",
	} {
		v := base
		err := PageText(ctx, &v, text, ver, 1, badVer)
		if err == nil {
			t.Errorf("version %q unexpectedly succeeded", badVer)
			continue
		}
		if strings.ContainsAny(err.Error(), "\x1b\x00\n") {
			t.Errorf("error for %q leaked control char: %q", badVer, err.Error())
		}
	}
}
