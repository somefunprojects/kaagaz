package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Pressing a key (including Esc) while the right-click context menu is open
// must still drop a pending definition lookup.
func TestZZNeonRightClickMenuKeyDropsPendingDef(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  port.Stroke
	}{
		{"esc", port.Stroke{Key: port.KeyEscape}},
		{"down", port.Stroke{Key: port.KeyDown}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newDefRig(t)
			a := r.click("Helper")

			// Right-click on the file text to open the context menu.
			pt := r.point("Other")
			r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: pt, Button: port.ButtonSecondary, Clicks: 1})
			r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: pt, Button: port.ButtonSecondary})
			r.frame()
			if !r.w.dropdown.isMenu() {
				t.Fatal("setup: right-click menu did not open")
			}

			// Press a key: closes the menu, and must drop the pending definition.
			r.w.Event(r.h, tc.key)
			r.frame()

			a.answer <- defAt("b.go")
			r.settle()
			if r.w.cur.path != "a.go" {
				t.Fatalf("pending definition landed in %q after pressing %s while context menu was open (msg: %q)", r.w.cur.path, tc.name, r.w.Message())
			}
		})
	}
}

// Closing the file tab where a definition was asked (via pointer/CloseFile, no
// key pressed) when it is the only tab on its side shows the other side's file
// instead; the pending definition from the closed file must be dropped.
func TestZZNeonCloseSourceTabOnlyOnSideDropsPendingDef(t *testing.T) {
	r := newDefRig(t)
	// Open c.go and move it to the second side so side 0 has only a.go and side 1 has c.go.
	if err := r.w.Open(r.h, "c.go", nil); err != nil {
		t.Fatal(err)
	}
	r.until("c.go", func() bool { r.frame(); return r.w.cur.path == "c.go" })
	r.w.moveTab(r.h, paneRight)
	r.frame()
	// Focus back on a.go in side 0 without pressing a key.
	r.w.focusSide(r.h, paneLeft)
	r.frame()
	if r.w.cur.path != "a.go" || !r.w.twoSides() {
		t.Fatalf("setup: cur=%q twoSides=%v", r.w.cur.path, r.w.twoSides())
	}

	a := r.click("Helper")

	// Close a.go (no key pressed, e.g. tab × or CloseFile): c.go becomes the shown file.
	if err := r.w.CloseFile(r.h, "a.go"); err != nil {
		t.Fatalf("CloseFile(a.go): %v", err)
	}
	r.frame()
	if r.w.cur.path != "c.go" {
		t.Fatalf("setup: expected c.go after closing a.go, got %q", r.w.cur.path)
	}

	a.answer <- defAt("b.go")
	r.settle()
	if r.w.cur.path != "c.go" {
		t.Fatalf("pending definition from closed a.go landed in %q over c.go (msg: %q)", r.w.cur.path, r.w.Message())
	}
}

// Clicking the already-shown tab in the tab strip while a definition is
// pending is a click (not a key, not a newer file shown), so the pending
// answer must still land.
func TestZZNeonClickCurrentTabKeepsPendingDef(t *testing.T) {
	r := newDefRig(t)
	// Open a second tab so the tab strip is visible, then return to a.go.
	if err := r.w.Open(r.h, "d.go", nil); err != nil {
		t.Fatal(err)
	}
	r.until("d.go", func() bool { r.frame(); return r.w.cur.path == "d.go" })
	if err := r.w.Open(r.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	r.until("a.go", func() bool { r.frame(); return r.w.cur.path == "a.go" })
	r.frame()

	sl := &r.w.lay.strips[paneLeft]
	if len(sl.tabStrip.Tabs) < 2 {
		t.Fatalf("setup: expected tab strip with >=2 tabs, got %d", len(sl.tabStrip.Tabs))
	}
	var aTab port.Point
	found := false
	for _, tb := range sl.tabStrip.Tabs {
		if v := sl.tabsOf[tb.Of]; v.kind == kindFile && v.file.path == "a.go" {
			aTab = port.Point{X: sl.tabs.Min.X + tb.Name.X + 4, Y: sl.tabs.Min.Y + sl.tabs.Dy()/2}
			found = true
			break
		}
	}
	if !found {
		t.Fatal("setup: could not find a.go tab in strip")
	}

	a := r.click("Helper")
	// Click a.go's own tab in the strip while the lookup is pending.
	r.press(aTab, 0)
	r.frame()

	a.answer <- defAt("b.go")
	r.settle()
	if r.w.cur.path != "b.go" {
		t.Fatalf("pending definition did not land after clicking current tab: cur=%q msg=%q", r.w.cur.path, r.w.Message())
	}
}

// Jumping to a definition on a line that is already wholly on screen (top
// visible row, with no sticky header covering it) must not scroll.
func TestZZNeonJumpToVisibleTopRowDoesNotScroll(t *testing.T) {
	var b strings.Builder
	b.WriteString("package a\n\n")
	for range 47 {
		b.WriteString("// pad\n")
	}
	// Line 50 (1-based): top-level declaration.
	b.WriteString("func Helper() {}\n\n\n\n\n")
	// Line 55 (1-based): call to Helper.
	b.WriteString("func Caller() {\n\tHelper()\n}\n")
	for range 100 {
		b.WriteString("// tail\n")
	}
	src := b.String()

	r := newDefRigOf(t, map[string]string{"a.go": src})
	// Scroll so line 50 (0-based 49) is the top visible row.
	callOff := strings.Index(src, "\tHelper()") + 1
	r.w.cur.ed.PutBack(callOff, 49)
	r.frame()
	r.frame()

	defOff := strings.Index(src, "func Helper()") + len("func ")
	top, bot, viewH, ok := r.w.cur.ed.RowInView(defOff)
	if !ok || top < 0 || bot > viewH {
		t.Fatalf("setup: definition row not wholly in view: top=%v bot=%v viewH=%v ok=%v", top, bot, viewH, ok)
	}
	if _, _, stickyOK := r.w.cur.ed.StickyBand(); stickyOK {
		t.Fatal("setup: unexpected sticky header over top-level decl on top row")
	}
	beforeTop := r.w.cur.ed.TopLine()

	if !r.w.Run(r.h, CmdDefinition) {
		t.Fatal("CmdDefinition did not run")
	}
	r.frame()
	a := r.ask()
	a.answer <- wire.LookupResult{
		Layer:  wire.LayerGopls,
		Groups: []wire.HitGroup{{Hits: []wire.LookupHit{{Path: "a.go", Line: 50, Col: 6}}}},
	}
	r.settle()
	r.frame()

	if got := r.w.cur.ed.TopLine(); got != beforeTop {
		t.Fatalf("jump to definition wholly on screen scrolled: TopLine %d -> %d", beforeTop, got)
	}
}
