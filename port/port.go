// Package port is the "surface port": the narrow boundary between the
// toolkit-free view logic and a rendering/input backend (Gio today, a
// Cocoa+Metal layer later). Nothing in this package imports a UI toolkit,
// and nothing above it may import one either.
//
// Units: all geometry is in LOGICAL pixels (1 logical px = 1 dp/pt). The
// backend owns the device scale: it shapes at device ppem, snaps rects to
// device pixels and converts input coordinates back to logical pixels.
package port

import (
	"strings"
	"time"
	"unicode"
)

// Point and Rect are logical-pixel geometry.
type Point struct{ X, Y float32 }

type Rect struct{ Min, Max Point }

func R(x0, y0, x1, y1 float32) Rect { return Rect{Point{x0, y0}, Point{x1, y1}} }

func (r Rect) Dx() float32 { return r.Max.X - r.Min.X }
func (r Rect) Dy() float32 { return r.Max.Y - r.Min.Y }

// Color is 0xRRGGBBAA, non-premultiplied sRGB.
type Color uint32

// Affine is a 2x3 matrix: x' = A*x + B*y + C, y' = D*x + E*y + F.
type Affine struct{ A, B, C, D, E, F float32 }

var Identity = Affine{A: 1, E: 1}

func Translate(x, y float32) Affine { return Affine{A: 1, C: x, E: 1, F: y} }
func Scale(s float32) Affine        { return Affine{A: s, E: s} }

// Mul returns m∘n (apply n first, then m).
func (m Affine) Mul(n Affine) Affine {
	return Affine{
		A: m.A*n.A + m.B*n.D, B: m.A*n.B + m.B*n.E, C: m.A*n.C + m.B*n.F + m.C,
		D: m.D*n.A + m.E*n.D, E: m.D*n.B + m.E*n.E, F: m.D*n.C + m.E*n.F + m.F,
	}
}

func (m Affine) Apply(p Point) Point {
	return Point{m.A*p.X + m.B*p.Y + m.C, m.D*p.X + m.E*p.Y + m.F}
}

// ---------------------------------------------------------------- text

// FontSpec names a face. Fallback for missing glyphs is the backend's job.
type FontSpec struct {
	Family string  // e.g. "Go Mono", "SF Mono", "Menlo"
	Weight int     // 400 regular, 700 bold
	Italic bool    //
	Size   float32 // logical px per em
}

// FontRun applies a font to Len bytes of the shaped text. Colour is NOT part
// of shaping: recolouring a line never reshapes it.
type FontRun struct {
	Len  int
	Font FontSpec
}

// Metrics of a shaped line, logical px.
type Metrics struct{ Ascent, Descent float32 }

// Cluster is the smallest caret-indivisible unit (grapheme cluster or
// ligature component the shaper refuses to split), in LOGICAL order.
type Cluster struct {
	Byte, Len int32   // byte range within ShapedLine.Text
	X, Adv    float32 // visual left edge and advance, logical px from line origin
	RTL       bool    // inside a right-to-left run
}

// ShapedLine is one shaped piece of a visual line (no wrapping inside): a
// whole line, or one segment of it when the view cuts a line at tabs and
// word starts so that an edit reshapes only the segment it touches. The
// shaper never sees a tab; tab stops are the view's. The view owns
// it; Glyphs is backend-private (e.g. []text.Glyph for Gio, a CTLine ref for
// CoreText) and is only meaningful to the backend that produced it.
type ShapedLine struct {
	Text     string
	Width    float32
	Metrics  Metrics
	Clusters []Cluster
	Glyphs   any
}

// Shaper turns one line of text into positioned glyphs. Implementations must
// be deterministic for equal inputs (the view caches by input).
type Shaper interface {
	ShapeLine(text string, runs []FontRun) *ShapedLine
	FontMetrics(f FontSpec) Metrics
}

// FontFile is a face a host hands over as the bytes of a TrueType or
// OpenType file (or a collection): a FontSpec whose Family is Family draws
// from it. Family is a name of the host's choosing, not read from the file.
// Data is the whole file; a string, so that it cannot change under the
// shaper and a struct holding it stays comparable (string(bytes) copies
// once).
type FontFile struct {
	Family string
	Data   string
}

// FontLoader is implemented by a Shaper that can draw from font files.
// LoadFont registers f under f.Family, replacing a file registered under
// that family before (the same bytes again change nothing). Bytes it
// cannot use are refused with the reason, never a panic: the family then
// has no file of its own (one registered before is dropped), and text
// asking for it is drawn by the shaper's fallback as for any family it
// lacks. Lines shaped before a change keep what they were shaped with; a
// view reshapes when its theme changes (view.Theme.Fonts).
type FontLoader interface {
	LoadFont(f FontFile) error
}

// FaceSource says where a face came from.
type FaceSource uint8

const (
	FaceUnknown  FaceSource = iota // the shaper cannot say (or no glyph there)
	FaceBuiltin                    // a face the backend ships (the Go fonts)
	FaceHost                       // a FontFile the host handed over
	FaceFallback                   // a fallback file the backend chose for a rune its faces lack
	FaceSystem                     // a system face found by the toolkit's own search
)

func (s FaceSource) String() string {
	switch s {
	case FaceBuiltin:
		return "builtin"
	case FaceHost:
		return "host"
	case FaceFallback:
		return "fallback"
	case FaceSystem:
		return "system"
	}
	return "unknown"
}

// Face names the face that drew a glyph. Family is the FontFile's family
// for FaceHost, the face's own family otherwise ("" when unknown).
type Face struct {
	Family string
	Source FaceSource
}

// FaceReporter is implemented by a Shaper that can say which face drew the
// glyphs of a cluster: FaceAt is the face of the cluster of l holding byte
// off. For tests and hosts asking why a rune looks as it does.
type FaceReporter interface {
	FaceAt(l *ShapedLine, off int) Face
}

// ---------------------------------------------------------------- drawing

// ControlNamer is implemented by a Canvas that shows a frame in words, not
// pixels (the text frames of backend/textsurface): a control drawn of
// paths names itself there, so that a test reads which control stands
// where and in which colour, not a box of fills. The fills between
// BeginControl and EndControl are the control's picture; such a canvas
// may leave them out and write name, with the class of the colour c, where
// they fall. name is "role:shape" ("mark:ring", "checkbox:done"). A canvas
// that paints pixels does not implement it, and nothing above the port
// depends on it.
type ControlNamer interface {
	BeginControl(name string, c Color)
	EndControl()
}

// Canvas is an immediate-mode recorder for one frame. Push* calls nest and
// are undone by Pop in LIFO order.
type Canvas interface {
	Fill(r Rect, c Color)
	FillPath(poly []Point, c Color) // closed polygon, non-zero winding; poly is not kept after the call
	// Glyphs draws the glyphs of l whose cluster starts in [from, to) bytes,
	// with the line's origin (left, baseline) at origin.
	Glyphs(l *ShapedLine, from, to int, origin Point, c Color)
	PushClip(r Rect)
	PushTransform(a Affine)
	Pop()
}

// ---------------------------------------------------------------- input

type Mods uint8

const (
	ModShift Mods = 1 << iota
	ModCtrl
	ModAlt
	ModCmd
)

type Key uint16

const (
	KeyNone Key = iota
	KeyLeft
	KeyRight
	KeyUp
	KeyDown
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyBackspace
	KeyDelete
	KeyEnter
	KeyTab
	KeyEscape
	KeyRune // a shortcut chord; Rune holds the base key, e.g. 'V' with ModCmd
	KeyF2
	KeyF3
	KeyF4
	// appended after F2..F4, which came first: the values above keep theirs
	KeyF1
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
)

// FKeys is the function keys F1..F12, in order: FKeys[n-1] is Fn.
var FKeys = [12]Key{KeyF1, KeyF2, KeyF3, KeyF4, KeyF5, KeyF6, KeyF7, KeyF8, KeyF9, KeyF10, KeyF11, KeyF12}

// FNumber is n for function key Fn (1..12), else 0.
func (k Key) FNumber() int {
	for i, f := range FKeys {
		if f == k {
			return i + 1
		}
	}
	return 0
}

type Event interface{ isEvent() }

// KeyCode is a physical key position, named after the key there on a US
// keyboard. Zero means unknown. No backend fills it yet: Gio on macOS reads
// only the characters of a key press, never its key code.
type KeyCode uint16

// Stroke is one key press. Bindings match on the logical key (Key, with
// Rune for KeyRune) and Mods; Code lets a binding name a position instead,
// once a backend can report it.
//
// Typed text still arrives through TextInputClient, so that IME, dead keys
// and dictation share one path: with today's backend a Stroke is a named
// key or a shortcut chord, and Text is never set (Gio does not pass the
// text a press would insert), and Repeat is never set (Gio does not tell a
// held key's repeats).
type Stroke struct {
	Code   KeyCode
	Key    Key
	Rune   rune   // for KeyRune: the base key, upper case, e.g. 'V' with ModCmd
	Text   string // what the OS would insert for this press, if the backend knows
	Mods   Mods
	Repeat bool // an auto-repeat of a held key
}

// KeyEvent is the event a Stroke arrives as.
type KeyEvent = Stroke

type PointerKind uint8

const (
	PointerPress PointerKind = iota
	PointerDrag
	PointerRelease
	PointerMove  // a move with no button held (hover); a touch screen sends none
	PointerLeave // the pointer left the view (Pos is meaningless)
)

// PointerEvent is a button press, a move with the button held, a release,
// a move with no button held, or the pointer leaving the view.
// Clicks, on a press, counts presses in quick succession at one place (1,
// 2 for a double click, 3 for a triple); the backend counts them, as the
// platform's double-click time and distance are its to know.
type PointerEvent struct {
	Kind   PointerKind
	Pos    Point
	Mods   Mods
	Clicks int
	Time   time.Duration
	Button PointerButton // of a press or release: the primary (the zero value) unless told
}

// PointerButton is the button of a press or release.
type PointerButton uint8

const (
	ButtonPrimary   PointerButton = iota
	ButtonSecondary               // the right button: a context menu's
	ButtonTertiary                // the middle button: X11's paste
)

// ScrollEvent deltas are logical px (positive = content moves up / left).
// Precise is true for trackpads (pixel deltas, OS momentum already applied).
type ScrollEvent struct {
	Delta   Point
	Pos     Point
	Precise bool
}

type FocusEvent struct{ Focused bool }

type PasteEvent struct{ Text string }

func (Stroke) isEvent()       {}
func (PointerEvent) isEvent() {}
func (ScrollEvent) isEvent()  {}
func (FocusEvent) isEvent()   {}
func (KeyRelease) isEvent()   {}

// KeyRelease is a key let go, told for the keys the backend takes as
// strokes: Key and Rune as its press had them. One may never come (a key
// let go elsewhere): a client never waits on it (ui: enter that closed a
// box, find.go).
type KeyRelease struct {
	Key  Key
	Rune rune
}

func (PasteEvent) isEvent() {}

// TextInputClient is the IME contract, pull-shaped like NSTextInputClient
// because that is where we end up. A push-shaped backend (Gio) adapts to it.
// Offsets are in the backend's IME unit (runes for Gio, UTF-16 for Cocoa),
// counted from the start of the document the client exposes.
type TextInputClient interface {
	Len() int
	TextForRange(start, end int) string
	Selection() (start, end int)
	SetSelection(start, end int)
	MarkedRange() (start, end int, ok bool)
	SetMarkedRange(start, end int) // start==end clears
	ReplaceText(start, end int, text string)
	// CaretGeom is the caret in view coordinates, for candidate windows.
	CaretGeom() (g CaretGeom, visible bool)
}

type CaretGeom struct{ X, Baseline, Ascent, Descent float32 }

// ---------------------------------------------------------------- host

type Cursor uint8

const (
	CursorDefault Cursor = iota
	CursorText
	CursorPointer
)

// Host is what the backend offers the view.
type Host interface {
	Invalidate()              // draw a new frame as soon as possible
	InvalidateAt(t time.Time) // draw a frame no earlier than t (blink, animation)
	WriteClipboard(text string)
	RequestPaste() // answered later by a PasteEvent
	SetCursor(c Cursor)
	RequestFocus()
}

// FrameInfo describes the frame being built.
type FrameInfo struct {
	Now   time.Time
	Size  Point   // logical px
	Scale float32 // device px per logical px (2 on Retina, 1.5 on some displays)
	// PrevSubmit is how long the backend spent submitting the previous frame
	// (Gio: e.Frame(ops), which includes GPU encode), for the stats overlay.
	PrevSubmit time.Duration
}

// Client is implemented by the view. In one frame the backend calls Event for
// each pending input event, then Frame exactly once. Frame is called from the
// host's UI goroutine only, the same one every frame: the client takes the
// goroutine of the last Frame for the host's, and a call outside Frame and
// Event from it as the UI thread's (ui: Workspace.onUI, R102 names). Event may
// come from another goroutine; it is the UI goroutine's for that call only.
//
// Before the first Frame the client cannot know the host's thread. A host
// that calls the client's own methods outside Frame and Event before its
// first Frame (ui: Open, DocumentOf, CheckDisk, CloseFile, Opening.Show)
// either made the client on that thread and said so (ui.Config.MadeOnHost)
// or makes those calls inside the client's EnterUI (embed's view jobs).
// Anything else is out of contract (manager ruling 2026-11-27): such a call
// names its file on the disk, on what may be the host's thread; with the
// test guard armed it is reported as "host thread unknown".
type Client interface {
	Event(h Host, e Event)
	Frame(h Host, f FrameInfo, c Canvas, s Shaper)
	TextInput() TextInputClient
}

// OffscreenFramer is a Host whose frame is drawn for a picture
// (giosurface's View.Snapshot), not shown: it runs on the goroutine of
// whoever asked for the picture, not the host's UI goroutine. A client
// that remembers which goroutine its frames come on (its UI goroutine)
// marks that goroutine as the UI's for this frame only.
type OffscreenFramer interface {
	OffscreenFrame() bool
}

// Offscreen reports whether h's frame is drawn for a picture
// (OffscreenFramer).
func Offscreen(h Host) bool {
	o, ok := h.(OffscreenFramer)
	return ok && o.OffscreenFrame()
}

// Wakeable is implemented by a client that changes state off the frame
// path (a save finishing, an agent's edit arriving). The backend hands it a
// function, safe to call from any goroutine, that asks for a frame.
type Wakeable interface {
	SetWake(wake func())
}

// shiftedUS pairs each character Shift types on a US keyboard with the key
// that types it unshifted.
const shiftedUS, baseUS = "~!@#$%^&*()_+{}|:\"<>?", "`1234567890-=[]\\;',./"

// BaseKey is the one form a chord's key takes (R86, keys-text): the
// unshifted key with Shift among the modifiers. A KeyRune stroke with Shift
// whose rune is a shifted symbol ("+" for shift-=, as macOS and X11 name
// it) becomes that key's base ('='); a spelt chord without Shift naming a
// shifted symbol ("ctrl-+") gains Shift. Letters are upper case. Every
// other stroke is unchanged. Shifted symbols are read on the US layout: on
// another layout a chord's shifted symbol may be another key's.
func BaseKey(s Stroke) Stroke {
	if s.Key != KeyRune {
		return s
	}
	if i := strings.IndexRune(shiftedUS, s.Rune); i >= 0 {
		s.Rune, s.Mods = rune(baseUS[i]), s.Mods|ModShift
	}
	s.Rune = unicode.ToUpper(s.Rune)
	return s
}
