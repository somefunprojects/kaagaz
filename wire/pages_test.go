package wire

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/display"
)

// TestPageTextEveryAnswerFitsItsFrame: for texts of every kind of character
// JSON escapes (HTML-safe <>&, quotes, controls, U+2028, invalid UTF-8,
// multi-byte runes, CRLF) and lines longer than a page, at frames from the
// least a HELLO accepts to the default: every page's answer, encoded as the
// server sends it, fits one frame; the pages put together are the text
// byte for byte; a page ends after a newline when one is in reach, and
// never inside a character.
func TestPageTextEveryAnswerFitsItsFrame(t *testing.T) {
	long := strings.Repeat("é<&>\"\\\t\x01 日", 3000) // one line of ~60 KB
	texts := map[string]string{
		"empty":   "",
		"short":   "one line\n",
		"lines":   strings.Repeat("a line of the review text, CRLF\r\n", 5000),
		"escapes": strings.Repeat("x <tag> & \"q\" \\ \t \x01   ünï 日本 \xff\xfe bad\n", 2000),
		"long":    "head\n" + long + "\ntail\n",
		"no nl":   strings.Repeat("z", 200000),
	}
	for name, text := range texts {
		for _, fm := range []int{MinMaxFrame, 4096, 65536, MaxFrame} {
			ctx := WithFrameMax(context.Background(), fm)
			var whole strings.Builder
			pages := -1
			for page := 1; pages < 0 || page <= pages; page++ {
				v := ViewInfo{ID: "an id the caller chose", Kind: ShowReview}
				if err := PageText(ctx, &v, text, TextVersion(text), page, ""); err != nil {
					if fm == MinMaxFrame && strings.Contains(err.Error(), "cannot be sent in frames") {
						pages = 0
						break // a stated limit, said at once
					}
					t.Fatalf("%s, frame %d, page %d: %v", name, fm, page, err)
				}
				pages = v.Pages
				ok, _ := json.Marshal(v)
				body, _ := json.Marshal(answer{OK: ok})
				if _, err := encodeFrame(fm, KindRes, 1<<62, body); err != nil {
					t.Fatalf("%s, frame %d, page %d of %d: %v", name, fm, page, pages, err)
				}
				if !utf8.ValidString(text) {
					// a cut inside a valid character would make two �
				} else if !utf8.ValidString(v.Text) {
					t.Fatalf("%s, frame %d, page %d: cut inside a character", name, fm, page)
				}
				if page < pages && strings.Contains(text[whole.Len():whole.Len()+len(v.Text)+1], "\n") && !strings.HasSuffix(v.Text, "\n") && strings.Contains(v.Text, "\n") {
					t.Fatalf("%s, frame %d, page %d: a line ended within reach, yet the page does not end after it", name, fm, page)
				}
				whole.WriteString(v.Text)
			}
			if pages == 0 {
				continue
			}
			if whole.String() != text {
				t.Fatalf("%s, frame %d: %d pages put together are not the text (%d vs %d bytes)", name, fm, pages, whole.Len(), len(text))
			}
		}
	}
}

// TestPageTextRefusesAtOnce: a page past the last, a page below 1 and a
// version that is not the text's are refused, each with what to ask.
func TestPageTextRefusesAtOnce(t *testing.T) {
	text := strings.Repeat("line\n", 100000)
	ctx := WithFrameMax(context.Background(), 65536)
	v := ViewInfo{Kind: ShowReview}
	if err := PageText(ctx, &v, text, TextVersion(text), 1, ""); err != nil || v.Pages < 2 {
		t.Fatalf("page 1: %v, %d pages", err, v.Pages)
	}
	n := v.Pages
	for _, c := range []struct {
		page    int
		version string
		want    string
	}{
		{n + 1, "", "page(s)"},
		{-1, "", "pages count from 1"},
		{2, "0000000000000000", "ask again from page 1"},
		{2, "not\x1bhex", "(not a version)"},
	} {
		w := ViewInfo{Kind: ShowReview}
		err := PageText(ctx, &w, text, TextVersion(text), c.page, c.version)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("page %d version %q: %v, want %q", c.page, c.version, err, c.want)
		}
	}
	if FrameMax(context.Background()) != MaxFrame {
		t.Error("a request with no stream bound is of MaxFrame")
	}
}

// TestPageTextNeverSplitsACluster: in lines longer than a page, a page
// never begins with a combining mark, a zero-width joiner or a variation
// selector (their base is on the page before), nor with the \n of a \r\n;
// so each page escaped alone (display.Safe) is the whole text escaped.
func TestPageTextNeverSplitsACluster(t *testing.T) {
	texts := []string{
		strings.Repeat("/́\\̸é‍️", 20000),
		strings.Repeat("ab\r\n", 1) + strings.Repeat("x\r", 30000) + "\n",
		strings.Repeat("á̂̃", 30000),
	}
	for k, text := range texts {
		for _, fm := range []int{1024, 1500, 4096, 4097, 4099} {
			ctx := WithFrameMax(context.Background(), fm)
			var whole, safe strings.Builder
			for page, pages := 1, 1; page <= pages; page++ {
				v := ViewInfo{Kind: ShowReview}
				if err := PageText(ctx, &v, text, TextVersion(text), page, ""); err != nil {
					t.Fatalf("text %d, frame %d, page %d: %v", k, fm, page, err)
				}
				pages = v.Pages
				if page > 1 {
					r, _ := utf8.DecodeRuneInString(v.Text)
					prev := whole.String()
					if unicode.Is(unicode.M, r) || r == '‍' || unicode.Is(unicode.Variation_Selector, r) || r == '\n' && strings.HasSuffix(prev, "\r") {
						t.Fatalf("text %d, frame %d: page %d begins with %U after %q", k, fm, page, r, prev[len(prev)-3:])
					}
				}
				whole.WriteString(v.Text)
				safe.WriteString(display.Safe(v.Text))
			}
			if whole.String() != text || safe.String() != display.Safe(text) {
				t.Fatalf("text %d, frame %d: pages put together, or escaped one by one, are not the text's", k, fm)
			}
		}
	}
}

// TestPageFooterNamesWhatWorks: the footer offers --all only for a text
// --all prints (MaxAllPages or fewer pages); past that, --page N --version V.
func TestPageFooterNamesWhatWorks(t *testing.T) {
	small := PageFooter(ViewInfo{Page: 1, Pages: MaxAllPages, Version: "00000000000000aa"})
	big := PageFooter(ViewInfo{Page: 1, Pages: MaxAllPages + 1, Version: "00000000000000aa"})
	if !strings.Contains(small, "--all") || strings.Contains(big, "kgz review text --all") || !strings.Contains(big, "--page N --version 00000000000000aa") {
		t.Fatalf("footers:\n%s\n%s", small, big)
	}
}
