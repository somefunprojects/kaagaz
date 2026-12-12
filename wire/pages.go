package wire

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The review as text comes back in pages (ShowRequest.Page, ViewInfo.Page,
// ViewInfo.Pages, ViewInfo.Version; DECISIONS.md, "the review text in
// pages"): each page is as much of the text as fits one answer frame of the
// stream the request came on, so an answer is never refused as larger than
// a frame after the editor built it. Pages are byte ranges of the one text:
// pages 1..N of one version, put together, are the text byte for byte. A
// page ends after a newline when a line ends within its room, else (a line
// longer than a frame) at a character boundary.

// frameMaxKey carries the negotiated frame bound of the stream a request came
// on (Serve, and the remote peer's ctrl requests).
type frameMaxKey struct{}

// WithFrameMax is ctx for a request whose answer travels in frames of at most
// n bytes.
func WithFrameMax(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, frameMaxKey{}, n)
}

// ShowFrameMax is ctx for answering r: the stream's bound, or the bound of
// the caller a relay answers for (ShowRequest.FrameMax) when that is
// smaller.
func ShowFrameMax(ctx context.Context, r ShowRequest) context.Context {
	if n := r.FrameMax; n > 0 && n < FrameMax(ctx) {
		return WithFrameMax(ctx, n)
	}
	return ctx
}

// FrameMax is the frame bound of the stream ctx's request came on, MaxFrame
// when nothing says.
func FrameMax(ctx context.Context) int {
	if n, ok := ctx.Value(frameMaxKey{}).(int); ok && n > 0 {
		return n
	}
	return MaxFrame
}

// TextVersionLen is the length of a ViewInfo.Version.
const TextVersionLen = 16

// TextVersion is the version of a text (ViewInfo.Version): the first
// TextVersionLen hex digits of its SHA-256, so one text has one version
// however it was made. O(len(text)): off the UI goroutine.
func TextVersion(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])[:TextVersionLen]
}

// PageText fills v with page (1-based; 0 means 1) of text, whose version is
// version: v.Text, v.Page, v.Pages and v.Version. The page is sized so that
// v, answered on the stream of ctx (FrameMax), fits one frame. want, if not
// "", is the version the caller read its earlier pages of: a text that
// changed since is refused, so that pages of two versions are never put
// together. It does no I/O and touches no editor state: callers run it off
// the UI goroutine.
func PageText(ctx context.Context, v *ViewInfo, text, version string, page int, want string) error {
	if page < 0 {
		return Errorf(CodeBadRequest, "page %d: pages count from 1", page)
	}
	if page == 0 {
		page = 1
	}
	if err := CheckVersion(want, version); err != nil {
		return err
	}
	room, err := PageRoom(FrameMax(ctx), *v)
	if err != nil {
		return err
	}
	cuts := pageCuts(text, room)
	n := len(cuts) - 1
	if page > n {
		return PageOutOfRange(page, n, version)
	}
	v.Text = text[cuts[page-1]:cuts[page]]
	v.Page, v.Pages, v.Version = page, n, version
	return nil
}

// CheckVersion refuses want (the version a caller read its earlier pages
// of; "" for none) when the text is now of version: pages of two versions
// are never put together.
func CheckVersion(want, version string) error {
	if want != "" && want != version {
		return Errorf(CodeBadRequest, "the review changed since version %s was read (now %s): ask again from page 1", safeVersion(want), version)
	}
	return nil
}

// PageOutOfRange is the error for a page past the last of n.
func PageOutOfRange(page, n int, version string) error {
	return Errorf(CodeBadRequest, "page %d of the review text: it has %d page(s) (version %s)", page, n, version)
}

// safeVersion is a caller's version as it may be said back: hex digits only,
// at most TextVersionLen.
func safeVersion(s string) string {
	if len(s) > TextVersionLen {
		s = s[:TextVersionLen]
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return "(not a version)"
		}
	}
	return s
}

// PageRoom is how many bytes of JSON-encoded text one page may take: the
// frame bound less the frame's header and the answer around the text (v,
// whose Text, Page, Pages and Version it sizes at their most). Cut a text
// into pages of at most room with JSONCost, the last newline in reach, and
// ClusterCut, as PageText does.
func PageRoom(frameMax int, v ViewInfo) (int, error) {
	return pageRoom(frameMax, v, strings.Repeat("f", TextVersionLen))
}

func pageRoom(frameMax int, v ViewInfo, version string) (int, error) {
	v.Text = ""
	v.Page, v.Pages, v.Version = 1<<31-1, 1<<31-1, version
	ok, err := json.Marshal(v)
	if err != nil {
		return 0, Errorf(CodeInternal, "%v", err)
	}
	a, err := json.Marshal(answer{OK: ok})
	if err != nil {
		return 0, Errorf(CodeInternal, "%v", err)
	}
	// the frame: kind (1) and id (a uvarint, at most 10); the answer: a
	// `,"text":""` field (10) and the text's encoding; slack for the rest
	const header, field, slack = 1 + 10, 10, 64
	room := frameMax - header - len(a) - field - slack
	if room < 64 {
		return 0, Errorf(CodeUnsupported, "the review text cannot be sent in frames of %d bytes (the answer needs %d around the text)", frameMax, frameMax-room)
	}
	return room, nil
}

// pageCuts are the offsets where pages of text begin, and len(text) last:
// each page's JSON encoding takes at most room bytes (room >= 6, the most
// one character takes). An empty text is one empty page.
func pageCuts(text string, room int) []int {
	cuts := []int{0}
	start := 0
	for start < len(text) {
		cost, nl, i := 0, -1, start
		for i < len(text) {
			c, size := JSONCost(text, i)
			if cost+c > room {
				break
			}
			cost += c
			i += size
			if text[i-1] == '\n' {
				nl = i
			}
		}
		if i < len(text) {
			if nl > start {
				i = nl // a whole line where one ends within the room
			} else {
				i = ClusterCut(text, start, i)
			}
		}
		cuts = append(cuts, i)
		start = i
	}
	if len(cuts) == 1 {
		cuts = append(cuts, 0)
	}
	return cuts
}

// ClusterCut is cut, a cut inside a line longer than a page, moved back to
// where no character is split from what goes with it: never before a
// combining mark (its base rune is on the page before: an escaper such as
// display.Safe judges a mark by the rune before it, so a page printed alone
// must not begin with one), a zero-width joiner or a variation selector, and
// never between \r and \n. A cluster longer than the page from start is
// cut where it must be.
func ClusterCut(text string, start, cut int) int {
	for i := cut; i > start; {
		r, _ := utf8.DecodeRuneInString(text[i:])
		attached := unicode.Is(unicode.M, r) || r == '\u200d' || unicode.Is(unicode.Variation_Selector, r) ||
			r == '\n' && text[i-1] == '\r'
		if !attached {
			return i
		}
		_, size := utf8.DecodeLastRuneInString(text[start:i])
		i -= size
	}
	return cut
}

// JSONCost is how many bytes encoding/json (HTML-safe, as Marshal) takes for
// the character at text[i], and its width in text. It never says less than
// Marshal takes.
func JSONCost(text string, i int) (int, int) {
	b := text[i]
	if b < utf8.RuneSelf {
		switch {
		case b == '"' || b == '\\' || b == '\n' || b == '\r' || b == '\t':
			return 2, 1
		case b < 0x20 || b == '<' || b == '>' || b == '&':
			return 6, 1
		}
		return 1, 1
	}
	r, size := utf8.DecodeRuneInString(text[i:])
	if r == utf8.RuneError && size == 1 {
		return 6, 1 // �
	}
	if r == ' ' || r == ' ' {
		return 6, size
	}
	return size, size
}

// MaxAllPages is the most pages kgz review text --all prints: a text of
// more (about 1 MiB a page) is refused at once with its page count, and is
// read a page at a time (--page N --version V).
const MaxAllPages = 64

// PageFooter is the line kgz says after a page that is not the last.
func PageFooter(v ViewInfo) string {
	s := fmt.Sprintf("page %d of %d of the review text (version %s); the next: kgz review text --page %d --version %s", v.Page, v.Pages, v.Version, v.Page+1, v.Version)
	if v.Pages <= MaxAllPages {
		s += "; all of it: kgz review text --all"
	} else {
		s += fmt.Sprintf("; more than --all prints (%d): read it a page at a time, --page N --version %s", MaxAllPages, v.Version)
	}
	return s
}
