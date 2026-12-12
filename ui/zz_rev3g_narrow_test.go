package ui

// rev3-fl12-g (third fresh reviewer of job G, R84): a refusal of a comment
// says what the person can do where they are looking, at 320 px and sizes
// 14 and 24. The key line keeps a refusal's to-do whole only for the heads
// it knows ("not sent", "no comment", "comment not", "nothing done", "...
// press a code line first"); these comment refusals have other heads.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

func TestZZRev3gNarrowOtherRefusals(t *testing.T) {
	for _, size := range []float32{14, 24} {
		w, _ := sizedWorkspace(t, size, nil)
		h := &testHost{}
		c := &testCanvas{keep: true}
		frame := func() {
			c.texts = c.texts[:0]
			w.Frame(h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 320, Y: 700}, Scale: 1}, c, testShaper{W: 0.6 * size})
		}
		frame()
		for _, s := range []string{
			"this excerpt is not the file now: comment in its tab", // mbcomments.go: a press on an excerpt's comment button
			"open its file to edit this draft",                     // comments.go: a draft's mark pressed where its file is not
			"no comment, several selections: select one",
		} {
			t.Run(fmt.Sprintf("%v/%s", size, s), func(t *testing.T) {
				w.say("%s", s)
				frame()
				frame()
				todo := s[strings.LastIndex(s, ": ")+1:]
				todo = strings.TrimSpace(todo)
				if screen := strings.Join(c.texts, "\n"); !strings.Contains(strings.ReplaceAll(screen, "\n", " "), todo) {
					t.Errorf("SMALL: the editor refuses with %q; what to do, %q, is not on the screen at 320 px:\n%s", s, todo, screen)
				}
			})
		}
	}
}
