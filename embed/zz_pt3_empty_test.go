package embed

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

var pt3ServeSeq atomic.Int64

func pt3Pump(t *testing.T, r *rig) {
	t.Helper()
	for range 3 {
		capFrame(t, r, 900, 700)
	}
}

func pt3CheckEmpty(t *testing.T, r *rig, emptyDoc *view.Document, emptyEd *view.Editor, ctx string) {
	t.Helper()
	if err := r.ed.Err(); err != nil {
		t.Fatalf("%s: Editor.Err: %v", ctx, err)
	}
	var (
		panics     int
		panicMsg   string
		hasFile    bool
		emptyShown bool
		focus      string
		caretIn    string
		sum        ui.Summary
		tabs       []ui.SideState
	)
	var gotWS bool
	r.onWS(func(ws *ui.Workspace, _ port.Host) {
		gotWS = true
		panics, panicMsg = ws.Panics()
		hasFile = ws.HasFile()
		emptyShown = ws.EmptyShown()
		focus = ws.Focus()
		caretIn = ws.CaretIn()
		sum = ws.Summary()
		tabs = ws.TabsState()
	})
	if !gotWS {
		t.Fatalf("%s: workspace unavailable", ctx)
	}
	docText := emptyDoc.Buf.Snapshot().Text().String()
	docMod := emptyDoc.Modified()
	docSaveErr := emptyDoc.SaveFailure()
	docSaveSt, _ := emptyDoc.Status()
	docClose := emptyDoc.CloseState()
	edSel := emptyEd.Selections()
	edFocused := emptyEd.Focused()

	if panics > 0 {
		t.Fatalf("%s: workspace panicked (%d): %s", ctx, panics, panicMsg)
	}
	if docText != "" || docMod {
		t.Fatalf("%s: hidden emptyTab edited: text=%q modified=%v", ctx, docText, docMod)
	}
	if len(edSel.Ranges()) != 1 || edSel.Main().Anchor != 0 || edSel.Main().Head != 0 {
		t.Fatalf("%s: hidden emptyTab selected in: %+v", ctx, edSel.Ranges())
	}
	if edFocused {
		t.Fatalf("%s: hidden emptyTab gained focus", ctx)
	}
	if docSaveErr != "" || docSaveSt != view.SaveIdle || docClose.Owed() || docClose.Asks() {
		t.Fatalf("%s: hidden emptyTab saved/owed: err=%q status=%v close=%+v", ctx, docSaveErr, docSaveSt, docClose)
	}

	var fileTabCount int
	for si, side := range tabs {
		for ti, tab := range side.Tabs {
			if tab.Path == "" {
				t.Fatalf("%s: emptyTab became a tab in side %d[%d]: %+v", ctx, si, ti, tabs)
			}
			fileTabCount++
		}
	}
	if hasFile != (fileTabCount > 0) {
		t.Fatalf("%s: HasFile()=%v disagrees with tab list (count=%d, tabs=%+v)", ctx, hasFile, fileTabCount, tabs)
	}
	if hasFile && sum.File == "" {
		t.Fatalf("%s: HasFile()=true but Summary.File is empty (tabs=%+v)", ctx, tabs)
	}
	if !hasFile && sum.File != "" {
		t.Fatalf("%s: HasFile()=false but Summary.File=%q", ctx, sum.File)
	}

	st := r.ed.State()
	if !hasFile && (st.Path != "" || st.CaretIn == "file" || st.Selection != (Lines{}) || caretIn == "file") {
		t.Fatalf("%s: empty state leaked file state: state=%+v caretIn=%q", ctx, st, caretIn)
	}
	if (focus == "review" || focus == "results" || focus == "keys") && emptyShown {
		t.Fatalf("%s: emptyShown=true while focus=%q", ctx, focus)
	}
}

type pt3Baseline struct {
	focus        string
	reviewClosed bool
	keysSide     int
}

func pt3Snapshot(r *rig) pt3Baseline {
	var b pt3Baseline
	r.onWS(func(ws *ui.Workspace, _ port.Host) {
		b.focus = ws.Focus()
		b.reviewClosed = ws.LayoutState().ReviewClosed
		b.keysSide = ws.KeysSide()
	})
	return b
}

func pt3SetupEmpty(t *testing.T, root string, layout Layout, preset Preset, withReview, reviewFocused, withServe bool) (*rig, *view.Document, *view.Editor, pt3Baseline) {
	t.Helper()
	r := newRig(t, Options{Root: root, Layout: layout, Keymap: Keymap{Preset: preset}})
	<-r.ed.ready
	if withServe {
		addr := fmt.Sprintf("zz-pt3-%d", pt3ServeSeq.Add(1))
		if err := r.ed.Serve(context.Background(), inproc.Listen(addr), ServeOptions{Lookups: LookupIndex}); err != nil {
			t.Fatal(err)
		}
	}
	r.sf.SetFrame(0, 0, 1200, 600)
	r.sf.Focus()
	waitFor(t, "workspace ready", func() bool {
		var ok bool
		r.onWS(func(ws *ui.Workspace, _ port.Host) { ok = ws.EmptyShown() })
		return ok
	})
	pt3Pump(t, r)

	if withReview {
		if !reviewFocused && layout == LayoutSplit {
			waitFor(t, "review open in split", func() bool {
				var closed bool
				r.onWS(func(ws *ui.Workspace, _ port.Host) { closed = ws.LayoutState().ReviewClosed })
				return !closed
			})
			pt3Pump(t, r)
		} else {
			if err := r.ed.Run(CmdReviewPane); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "review focused", func() bool {
				pt3Pump(t, r)
				var focus string
				r.onWS(func(ws *ui.Workspace, _ port.Host) { focus = ws.Focus() })
				return focus == "review" && r.ed.State().Pane == "review"
			})
			pt3Pump(t, r)
		}
	} else {
		var revOpen bool
		r.onWS(func(ws *ui.Workspace, _ port.Host) { revOpen = !ws.LayoutState().ReviewClosed })
		if revOpen {
			if err := r.ed.Run(CmdReviewPane); err != nil {
				t.Fatal(err)
			}
			pt3Pump(t, r)
			if err := r.ed.Run(CmdTabClose); err != nil {
				t.Fatal(err)
			}
			pt3Pump(t, r)
		}
	}

	var emptyDoc *view.Document
	var emptyEd *view.Editor
	r.onWS(func(ws *ui.Workspace, _ port.Host) {
		if ws.HasFile() {
			t.Fatalf("setup: expected no file open")
		}
		emptyDoc = ws.Document()
		emptyEd = ws.FileEditor()
	})
	return r, emptyDoc, emptyEd, pt3Snapshot(r)
}

func TestZZPt3CommandsFromEmptyState(t *testing.T) {
	root := pieceTRoot(t, true)
	cmds := ui.Commands()

	type mode struct {
		name          string
		layout        Layout
		withReview    bool
		reviewFocused bool
	}
	modes := []mode{
		{"one-pane/alone", LayoutFile, false, false},
		{"one-pane/with-review", LayoutFile, true, true},
		{"two-pane/alone", LayoutSplit, false, false},
		{"two-pane/with-review-empty-focused", LayoutSplit, true, false},
		{"two-pane/with-review-focused", LayoutSplit, true, true},
	}

	for _, m := range modes {
		t.Run(m.name, func(t *testing.T) {
			var (
				r        *rig
				emptyDoc *view.Document
				emptyEd  *view.Editor
				base     pt3Baseline
			)
			reset := func() {
				if r != nil {
					r95Close(r.ed)
					<-r.ed.Done()
				}
				r, emptyDoc, emptyEd, base = pt3SetupEmpty(t, root, m.layout, PresetJetBrains, m.withReview, m.reviewFocused, true)
			}
			reset()

			for _, cmd := range cmds {
				t.Run(cmd.ID, func(t *testing.T) {
					if r == nil {
						reset()
					}
					if err := r.ed.Run(cmd.ID); err != nil {
						t.Fatalf("Run(%q): %v", cmd.ID, err)
					}
					pt3Pump(t, r)
					pt3CheckEmpty(t, r, emptyDoc, emptyEd, fmt.Sprintf("%s Run(%q)", m.name, cmd.ID))
					if pt3Snapshot(r) != base {
						r95Close(r.ed)
						<-r.ed.Done()
						r = nil // state changed (e.g. opened input/review/keys); fresh rig for next command
					}
				})
			}
		})
	}
}

func pt3ViewToKey(v string) string {
	if strings.HasSuffix(v, "escape") {
		return strings.TrimSuffix(v, "ape")
	}
	return v
}

func TestZZPt3PresetKeysFromEmptyState(t *testing.T) {
	root := pieceTRoot(t, true)
	presets := []Preset{PresetJetBrains, PresetVSCode}
	layouts := []struct {
		name          string
		layout        Layout
		withReview    bool
		reviewFocused bool
	}{
		{"one-pane/alone", LayoutFile, false, false},
		{"one-pane/with-review", LayoutFile, true, true},
		{"two-pane/alone", LayoutSplit, false, false},
		{"two-pane/with-review-empty-focused", LayoutSplit, true, false},
		{"two-pane/with-review-focused", LayoutSplit, true, true},
	}

	for _, l := range layouts {
		for _, p := range presets {
			t.Run(fmt.Sprintf("%s/%s", l.name, p), func(t *testing.T) {
				km := ui.PresetKeymap(p)
				type keyCase struct {
					label   string
					strokes []port.Stroke
				}
				var cases []keyCase
				for _, cmd := range ui.Commands() {
					for _, st := range km.Keys(cmd.ID) {
						cases = append(cases, keyCase{
							label:   fmt.Sprintf("cmd:%s(%s)", cmd.ID, ui.KeyString(st)),
							strokes: []port.Stroke{st},
						})
					}
				}
				for _, b := range km.Text().Bindings {
					fields := strings.Fields(b.Keys)
					var seq []port.Stroke
					ok := true
					for _, f := range fields {
						st, parsed := ui.ParseKey(pt3ViewToKey(f))
						if !parsed {
							ok = false
							break
						}
						seq = append(seq, st)
					}
					if ok && len(seq) > 0 {
						cases = append(cases, keyCase{
							label:   fmt.Sprintf("text:%s(%s)", b.Command, b.Keys),
							strokes: seq,
						})
					}
				}
				for _, spec := range []string{"A", "space", "enter", "shift-enter", "esc", "tab", "backspace", "delete", "left", "right", "up", "down", "home", "end", "pageup", "pagedown", "F1", "F2", "F3", "F4", "F5", "F6", "F7", "F8", "F9", "F10", "F11", "F12"} {
					st, ok := ui.ParseKey(spec)
					if ok {
						cases = append(cases, keyCase{
							label:   fmt.Sprintf("essential:%s", spec),
							strokes: []port.Stroke{st},
						})
					}
				}

				var (
					r        *rig
					emptyDoc *view.Document
					emptyEd  *view.Editor
					base     pt3Baseline
				)
				reset := func() {
					if r != nil {
						r95Close(r.ed)
						<-r.ed.Done()
					}
					r, emptyDoc, emptyEd, base = pt3SetupEmpty(t, root, l.layout, p, l.withReview, l.reviewFocused, true)
				}
				reset()

				for _, tc := range cases {
					t.Run(tc.label, func(t *testing.T) {
						if r == nil {
							reset()
						}
						for _, st := range tc.strokes {
							r.sf.stroke(port.KeyEvent{Key: st.Key, Rune: st.Rune, Mods: st.Mods})
						}
						pt3Pump(t, r)
						pt3CheckEmpty(t, r, emptyDoc, emptyEd, fmt.Sprintf("%s/%s %s", l.name, p, tc.label))
						if pt3Snapshot(r) != base {
							r95Close(r.ed)
							<-r.ed.Done()
							r = nil
						}
					})
				}
			})
		}
	}
}

// SMALL: From Review with no file open (!w.onEmpty()), opening Search (or
// QuickOpen / WorkspaceSymbol in two-pane) opens w.inp with inp.pane==paneLeft
// (over emptyTab) while w.kside stays on Review. CmdFind, CmdReplace, and
// CmdGoToLine are allowed by emptyCmd (!w.onEmpty()) and kept by slotKeeps,
// so they open Find / Replace / GoToLine targeting the hidden emptyTab.
func TestZZPt3OverlayFromReviewTargetsEmptyTabWithFileCommands(t *testing.T) {
	root := pieceTRoot(t, true)
	for _, tc := range []struct {
		name   string
		layout Layout
	}{
		{"one-pane", LayoutFile},
		{"two-pane", LayoutSplit},
	} {
		for _, cmd := range []string{CmdFind, ui.CmdReplace, CmdGoToLine} {
			t.Run(tc.name+"/"+cmd, func(t *testing.T) {
				r, emptyDoc, emptyEd, _ := pt3SetupEmpty(t, root, tc.layout, PresetJetBrains, true, true, false)

				if err := r.ed.Run(CmdSearch); err != nil {
					t.Fatal(err)
				}
				r.state("search open", func(s State) bool { return s.Pane == "search" })
				pt3Pump(t, r)

				if err := r.ed.Run(cmd); err != nil {
					t.Fatal(err)
				}
				pt3Pump(t, r)

				pt3CheckEmpty(t, r, emptyDoc, emptyEd, tc.name+" "+cmd)
				st := r.ed.State()
				if st.Pane == "find" || st.Pane == "replace" || st.Pane == "goto" {
					t.Fatalf("SMALL: %s from Search over emptyTab while Review focused opened %q on hidden emptyTab (state=%+v)", cmd, st.Pane, st)
				}
			})
		}
	}
}

func TestZZPt3CommandsFromEmptyOverlay(t *testing.T) {
	root := pieceTRoot(t, true)
	cmds := ui.Commands()
	for _, tc := range []struct {
		name          string
		layout        Layout
		withReview    bool
		reviewFocused bool
	}{
		{"one-pane/alone/search", LayoutFile, false, false},
		{"one-pane/with-review/search", LayoutFile, true, true},
		{"two-pane/with-review-focused/search", LayoutSplit, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var (
				r        *rig
				emptyDoc *view.Document
				emptyEd  *view.Editor
				base     pt3Baseline
			)
			reset := func() {
				if r != nil {
					r95Close(r.ed)
					<-r.ed.Done()
				}
				r, emptyDoc, emptyEd, _ = pt3SetupEmpty(t, root, tc.layout, PresetJetBrains, tc.withReview, tc.reviewFocused, true)
				if err := r.ed.Run(CmdSearch); err != nil {
					t.Fatal(err)
				}
				r.state("search open", func(s State) bool { return s.Pane == "search" })
				pt3Pump(t, r)
				base = pt3Snapshot(r)
			}
			reset()

			for _, cmd := range cmds {
				t.Run(cmd.ID, func(t *testing.T) {
					if r == nil {
						reset()
					}
					if err := r.ed.Run(cmd.ID); err != nil {
						t.Fatalf("Run(%q): %v", cmd.ID, err)
					}
					pt3Pump(t, r)
					pt3CheckEmpty(t, r, emptyDoc, emptyEd, fmt.Sprintf("%s Run(%q)", tc.name, cmd.ID))
					if pt3Snapshot(r) != base {
						r95Close(r.ed)
						<-r.ed.Done()
						r = nil
					}
				})
			}
		})
	}
}
