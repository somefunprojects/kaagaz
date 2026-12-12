package giosurface

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"gioui.org/font"
	"gioui.org/font/opentype"
	"gioui.org/op"
	"gioui.org/text"
	"golang.org/x/image/math/fixed"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// rssMB is this process's resident set, as `ps -o rss` reports it.
func rssMB(t *testing.T) float64 {
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())).Output()
	if err != nil {
		t.Skipf("ps: %v", err)
	}
	kb, _ := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	return kb / 1024
}

// memRow is RSS next to the Go runtime's view of the same moment.
func memRow(t *testing.T, label string) string {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	mb := func(v uint64) float64 { return float64(v) / (1 << 20) }
	return fmt.Sprintf("%-16s rss %7.1f  heapInuse %6.1f  goSys %6.1f  (rss-goSys %7.1f)",
		label, rssMB(t), mb(m.HeapInuse), mb(m.Sys), rssMB(t)-mb(m.Sys))
}

// TestMemorySpin reproduces `dt -bare -spin view/editor.go` offscreen at the
// window's size (1100x800 logical, scale 2): every frame is built and
// submitted to the GPU, as the window does, without the read-back. Set
// DT_MEM=1 (and DT_MEM_SYS=1 for system fonts) to run it; it logs RSS against
// the Go heap at frame counts so growth and fixed cost can be told apart.
func TestMemorySpin(t *testing.T) {
	if os.Getenv("DT_MEM") == "" {
		t.Skip("set DT_MEM=1 to measure memory")
	}
	sys := os.Getenv("DT_MEM_SYS") != ""
	frames := 600
	if s := os.Getenv("DT_MEM_FRAMES"); s != "" {
		frames, _ = strconv.Atoi(s)
	}
	src, err := os.ReadFile("../../view/editor.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Log(memRow(t, "start"))
	ed := view.NewEditor(view.NewDocument(string(src), buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	ed.Continuous = true
	o, err := NewOffscreen(ed, OffscreenOptions{Width: 1100, Height: 800, Scale: 2, SystemFonts: sys})
	if err != nil {
		t.Skipf("no offscreen GPU target: %v", err)
	}
	defer o.Release()
	t.Log(memRow(t, "surface made"))
	for i := 1; i <= frames; i++ {
		o.Frame(time.Now())
		if os.Getenv("DT_MEM_NOGPU") == "" {
			if err := o.win.Frame(&o.ops); err != nil {
				t.Fatal(err)
			}
		}
		switch i {
		case 1, 2, 10, 60, 240, 600, 1200, 2400, 4800:
			t.Log(memRow(t, fmt.Sprintf("frame %d", i)))
		}
	}
	if p := os.Getenv("DT_MEM_PROF"); p != "" {
		f, _ := os.Create(p)
		defer f.Close()
		runtime.GC()
		if err := writeHeap(f); err != nil {
			t.Fatal(err)
		}
	}
}

func writeHeap(f *os.File) error { return pprof.WriteHeapProfile(f) }

// TestMemoryFallbackFiles logs what parsing each fallback font file holds on
// the Go heap and in RSS (DT_MEM=1).
func TestMemoryFallbackFiles(t *testing.T) {
	if os.Getenv("DT_MEM") == "" {
		t.Skip("set DT_MEM=1 to measure memory")
	}
	var keep []any
	heap := func() float64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return float64(m.HeapInuse) / (1 << 20)
	}
	for _, pat := range fallbackPaths {
		paths, _ := filepath.Glob(pat)
		for _, p := range paths {
			h0, r0 := heap(), rssMB(t)
			st, _ := os.Stat(p)
			faces := mapFaces(p)
			keep = append(keep, faces)
			t.Logf("%-62s file %6.1f MB  faces %2d  heap +%6.1f  rss +%6.1f", p, float64(st.Size())/(1<<20), len(faces), heap()-h0, rssMB(t)-r0)
		}
	}
	runtime.KeepAlive(keep)
}

// TestMemoryEmojiOneFace measures cheaper loads of the emoji collection
// (DT_MEM=1): go-text copies every table it keeps, so the mapping can be
// unmapped right after parsing, and only the first of its two faces kept.
// DT_MEM_READ=1 reads the file instead of mapping it.
func TestMemoryEmojiOneFace(t *testing.T) {
	if os.Getenv("DT_MEM") == "" {
		t.Skip("set DT_MEM=1 to measure memory")
	}
	const path = "/System/Library/Fonts/Apple Color Emoji.ttc"
	t.Log(memRow(t, "before"))
	var data []byte
	var err error
	if os.Getenv("DT_MEM_READ") != "" {
		data, err = os.ReadFile(path)
	} else {
		f, ferr := os.Open(path)
		if ferr != nil {
			t.Skip(ferr)
		}
		st, _ := f.Stat()
		data, err = syscall.Mmap(int(f.Fd()), 0, int(st.Size()), syscall.PROT_READ, syscall.MAP_PRIVATE)
		f.Close()
		defer func() {
			if data != nil {
				syscall.Munmap(data)
			}
		}()
	}
	if err != nil {
		t.Skip(err)
	}
	faces, err := opentype.ParseCollection(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(memRow(t, "both faces"))
	keep := faces[0]
	faces = nil
	if os.Getenv("DT_MEM_READ") == "" {
		syscall.Munmap(data)
	}
	data = nil
	debug.FreeOSMemory()
	t.Log(memRow(t, "first face, unmapped"))
	// The face must still draw with the mapping gone: shape an emoji and
	// record its bitmap (a fault here means go-text kept a slice of it).
	sh := text.NewShaper(text.NoSystemFonts(), text.WithCollection([]font.FontFace{keep}))
	sh.LayoutString(text.Parameters{Font: keep.Font, PxPerEm: fixed.I(28), MaxWidth: 1 << 20}, "\U0001F600")
	var gs []text.Glyph
	for g, ok := sh.NextGlyph(); ok; g, ok = sh.NextGlyph() {
		gs = append(gs, g)
	}
	var ops op.Ops
	if call := sh.Bitmaps(gs); call == (op.CallOp{}) {
		t.Error("no emoji bitmap after unmapping")
	} else {
		call.Add(&ops)
	}
	t.Log(memRow(t, "after drawing one"))
}
