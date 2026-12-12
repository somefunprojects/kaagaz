package embed

// rev2-fl12-g (second fresh reviewer of job G, R84): a refusal says what
// the person can do where they are looking, at 320 px too, for the longer
// sentences the first review did not try.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rev2gTodo is what a refusal tells the person to do: after its last ": ".
func rev2gTodo(note string) string {
	said, _, _ := strings.Cut(note, " · ")
	sep, i := ": ", strings.LastIndex(said, ": ")
	if j := strings.LastIndex(said, " — "); j > i {
		sep, i = " — ", j
	}
	if i >= 0 {
		return said[i+len(sep):]
	}
	return said
}

func TestZZRev2gNarrowRefusalSaysWhatToDo(t *testing.T) {
	cases := map[string]func(t *testing.T, p *ev12){
		"the file deleted on disk": func(t *testing.T, p *ev12) {
			p.comment12(ev12File, 10, "w")
			if err := os.Remove(filepath.Join(p.root, filepath.FromSlash(ev12Path))); err != nil {
				t.Fatal(err)
			}
			p.send()
		},
	}
	for _, w := range []float32{320} {
		for _, size := range []float32{14, 24} {
			for name, do := range cases {
				t.Run(fmt.Sprintf("%s/%v/%v", name, w, size), func(t *testing.T) {
					root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
					p := ev12New(t, root, head, "", ev12Size(w, 700), ev12With(func(o *Options) { o.Font.Size = size }), g84Still())
					do(t, p)
					note := p.note()
					if p.composing() || len(p.deliveries()) > 0 || note == "" {
						t.Skipf("not a refusal here: %q", note)
					}
					todo := rev2gTodo(note)
					p.frame()
					if screen := p.scr.String(); !strings.Contains(screen, todo) {
						t.Errorf("SMALL, UNSEEN: the editor says %q; what to do, %q, is not on the screen:\n%s", note, todo, screen)
					}
				})
			}
		}
	}
}
