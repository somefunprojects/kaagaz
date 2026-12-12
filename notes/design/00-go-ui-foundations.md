# 00 - Go UI foundations survey (as of 2026-11-18)

Method: GitHub API (stars, pushed_at, contributors, commits since 2026-05-18, releases), shallow clones read on 2026-11-18 (in the session scratchpad), pkg.go.dev, project changelogs/newsletters, awesome-go. "Verified by reading" = I opened the source; "claimed" = README/docs only; "not run" = I did not launch any GUI (a runtime launch was denied by the sandbox classifier; I only compiled).
Counts of "commits in 6 months" = commits on default branch since 2026-05-18.

## Summary (10 lines)

1. The landscape moved a lot in 2026. Three pure-Go (no-cgo-on-Linux/Windows or fully cgo-free) native toolkits appeared or matured: **go-gui** (Mar 2026), **MyGo `ui`** (Sep 2026), **Unison** (rewritten pure Go, Oct-Nov 2026). Cogent Core got an IME and a real editor. Gio keeps shipping (v0.10.3).
2. Nothing existing is a drop-in for "best-in-class editor with own text engine". The closest *existing editors*: MyGo `ui/editor` (~20K LOC, rope, multi-cursor, folds, LSP hooks, IME, claims Zed parity; 7 weeks old, ~92 of ~1,100 commits by an AI bot), go-edit (12K LOC, per-line buffer), Cogent Code (monospace-only `lines` model).
3. Every candidate is single-maintainer-dominated except Cogent Core (2 core devs) and Gio (77 contributors but Elias Naur wrote ~74% of commits; 13 of 93 commits in 6 months).
4. IME on macOS exists in: Gio, Cogent Core (cgo .m), go-gui (ObjC cgo), Unison (purego), MyGo (purego), gogpu (purego/goffi). Linux/Windows IME is patchier (Gio got Linux IME only in v0.10.3, Sep 2026).
5. Accessibility: Gio none found; Unison, go-gui, MyGo, gogpu/ui all hand-rolled native a11y bridges. **No Go AccessKit binding exists**; GPUI itself now uses AccessKit.
6. A fully cgo-free macOS stack is demonstrably possible today: purego + ObjC runtime + CAMetalLayer. MyGo, Unison and gogpu do it; MyGo's native `ui` + editor builds in 3 s to a 17.5 MB binary with `CGO_ENABLED=0` (I compiled it).
7. Text stack of record is `go-text/typesetting` (HarfBuzz port, bidi, line break, font scan; shared by Fyne, Gio, Ebiten; 3 maintainers from 3 projects). Alternative on macOS: CoreText via purego (MyGo does this).
8. No maintained Skia or Vello binding for Go was found. Unison dropped Skia for its own pure-Go Skia re-implementation (`richardwilkes/canvas`).
9. GPUI's architecture is replicable in Go in roughly 35-55K new LOC for a macOS-first editor-grade core (estimate, section 5); hardest parts are IME, text quality/hit-testing, and the renderer, not the element tree.
10. Recommendation: build our own thin layer on purego + Metal + go-text (option B), using MyGo/go-gui/Unison/gogpu platform code as MIT/MPL reference, and run a 2-week spike on MyGo `ui/editor` and Gio as measuring sticks before committing. Details in sections 6-7.

---

## 1. Comparison table (toolkits)

All "last push" values are GitHub `pushed_at`; dates are 2026 unless noted.

| Project | Licence | Last release / push | Commits last 6 mo | Contributors (top share) | cgo? | Text engine | IME | A11y | Transforms | Platforms | Editor built on it |
|---|---|---|---|---|---|---|---|---|---|---|---|
| **Gio** [gioui/gio](https://github.com/gioui/gio) | Unlicense OR MIT ([LICENSE](https://github.com/gioui/gio/blob/main/LICENSE)) | v0.10.3 (Sep; [newsletter](https://gioui.org/news)), push 11-17 | 93 | 77 (eliasnaur 2341/3162) | mac & Linux yes (os_darwin.m, os_wayland.c); Windows no | go-text shaper, `text.Shaper`, own glyph render | mac, Windows, Android, JS, Linux (v0.10.3) | none found | `op.Affine` | mac, win, linux, iOS, Android, wasm | widget.Editor (plain) |
| **Cogent Core** [cogentcore/core](https://github.com/cogentcore/core) | BSD-3 | v0.5.0 (10-24), push 11-17 | 864 | 32 (kkoreilly 68%, rcoreilly 29%) | yes (glfw, objc IME) | own `text/*` on cogentcore/typesetting fork (go-text); `lines` = monospaced runes | yes, `ime_darwin.m`, win, linux, web (2026 files) | not found | SVG/gradient transforms, 3D (xyz) | mac, win, linux, iOS, Android, web | **Cogent Code** ([cogent](https://github.com/cogentcore/cogent), v0.2.0 10-25) |
| **Unison** [richardwilkes/unison](https://github.com/richardwilkes/unison) | MPL-2.0 | v0.124.0 (11-14) | 191 | 6 (richardwilkes 99%) | **no** (purego) | own text.go, go-text indirect | mac only found (`internal/cocoa/view_darwin.go` markedText) | yes, all 3 OS (accessibility_*.go) | via canvas matrix (not studied) | mac, win, linux (X11 only, XWayland) | GCS ([278 stars](https://github.com/richardwilkes/gcs)) |
| **go-gui** [go-gui-org/go-gui](https://github.com/go-gui-org/go-gui) | MIT | v0.97.0 (11-17); created 03-01 | 1205 | 5 (mike-ward 87%) | mac only (ObjC Metal backend); Linux/Windows none | go-glyph (go-text + x/image/vector) | yes mac, win, linux (ibus) | yes (a11y_darwin.m, atspi, win) | 3D `ContainerCfg.Transform`, hit-testing follows | mac, win, linux (X11+Wayland), iOS, Android, wasm | **go-edit** (12K LOC, 5 stars) |
| **MyGo `ui`** [egoist/mygo](https://github.com/egoist/mygo) | MIT | v0.10.0 (11-17); created 09-26; 6.5k stars | ~1,100 total since creation | 30 (egoist 942, `claude` bot 92) | **no** (purego); iOS/Android use cgo | CoreText/DirectWrite/Pango via purego; go-text for others | yes, `TextInputClient` | yes (ui/access*.go, internal/darwin/access.go) | Translate/Scale/Rotate; pointer follows ([docs](https://github.com/egoist/mygo/blob/main/docs/ui/transforms.md)) | mac, win, linux, wasm, mobile | `ui/editor` 19.9K LOC (code editor + diff view) |
| **gogpu/ui** [gogpu/ui](https://github.com/gogpu/ui) | MIT | v0.1.55 (11-08); created 2025-12-05 | 91 (ui) / 447 (wgpu) | 9 (kolkov 89%) | **no** (goffi, pure Go) | gogpu/gg own font stack (own cmap/GSUB/GPOS, MSDF + glyph mask) | gogpu has IME on Windows/mac/Linux (CHANGELOG) | claims 35+ ARIA roles | gg affine; claimed | win, mac (Metal), linux X11/Wayland, wasm | [gogpu/editor](https://github.com/gogpu/editor): **README only, 4 KB, last push 09-10** |
| **Fyne** [fyne-io/fyne](https://github.com/fyne-io/fyne) | BSD-3 | v2.8.2 (10-12) | 1012 | 100+ (andydotxyz 53%) | yes | go-text | no desktop composition (prior check) | limited | no (prior check) | all | none editor-grade |
| **cimgui-go** [AllenDang/cimgui-go](https://github.com/AllenDang/cimgui-go) | MIT | v1.6.1 (10-07) | 96 | 24 (gucio321 70%) | yes | Dear ImGui (no shaping/bidi) | weak | none | no | all | - |
| **miqt (Qt)** [mappu/miqt](https://github.com/mappu/miqt) | MIT (Qt itself LGPL/commercial) | push 10-31 | 107 | 18 (mappu 85%) | yes, heavy | Qt (QTextDocument/QPlainTextEdit) | yes (Qt) | yes (Qt) | yes | all | none known |
| **gotk4 (GTK4)** [diamondburned/gotk4](https://github.com/diamondburned/gotk4) | **AGPL-3.0** | v0.4.1 (08-09) | 13 | 10 (1 person 95%) | yes | Pango | yes (GTK) | yes (GTK) | CSS | Linux first; mac/win poor | - |
| **Shirei** [hasenj/go-shirei](https://github.com/hasenj/go-shirei) | Zlib | v0.9.0 (11-12) | 53 | 1 main | not checked | not checked | not checked | not checked | no | win, mac, Linux, iOS, Android | git-history, find-in-files demos |
| **DarwinKit** [progrium/darwinkit](https://github.com/progrium/darwinkit) | MIT | v0.5.0 **2024-07**, last push **2025-03** | 0 | 20 | yes | AppKit | AppKit | AppKit | AppKit | macOS only | - |
| **tmc/apple** [tmc/apple](https://github.com/tmc/apple) | MIT | push 10-19 | 86 | 1 (tmc) | **no** (purego) | n/a (bindings to all Apple frameworks incl. Metal, AppKit) | n/a | n/a | n/a | macOS/iOS | - |

Not Go-native UI, listed for completeness: go-flutter ([go-flutter-desktop/go-flutter](https://github.com/go-flutter-desktop/go-flutter), 5.9k stars) is a Flutter embedder (UI in Dart); Wails/qui/gowd/GOUI-style HTML are excluded by the owner constraint. Spot, andlabs/ui, walk, gotk3, go-gtk: legacy/OS-native-widget wrappers, not relevant to a custom text engine. No Slint, Iced or egui Go bindings found on GitHub (search by language:go returned nothing relevant on 2026-11-18).

### GPUI ports/bindings in Go (found, all tiny)

| Repo | What | Verdict |
|---|---|---|
| [hoangvu12/gpui-go](https://github.com/hoangvu12/gpui-go) (0 stars, created 2026-10-05, v0.1.0) | "Go port of GPUI-CE", **Windows AMD64 only**; native text/layout/render/a11y live in one embedded DLL (so not pure-Go; what builds that DLL not verified) | not usable for macOS-first |
| [moriyoshi/gpui-go](https://github.com/moriyoshi/gpui-go) (2 stars, 2026-11-09) | protobuf bridge to Rust GPUI over "Sable"; optional Zed editor component is GPL-3 | Rust dependency, GPL |
| [tolaniverse/gpui-go](https://github.com/tolaniverse/gpui-go) (0 stars, 2026-11-07) | GPUI-inspired Go experiment on Ebitengine, no text measurement/IME | toy |
| [gpui-ce/gpui-ce](https://github.com/gpui-ce/gpui-ce) (1.6k stars, created 2025-12-12) | community fork of GPUI (Rust) | reference only |

---

## 2. Per-project assessment

### 2.1 Gio (public information only; depth is covered elsewhere)
- Repo: [gioui/gio](https://github.com/gioui/gio) (mirror of [sr.ht](https://git.sr.ht/~eliasnaur/gio)); tags v0.9.0 then v0.10.x (v0.10.3 Sep 2026 per [gioui.org/news](https://gioui.org/news)); last 6 months: 93 commits on the mirror, authors qiannian 27, Elias Naur 13, Chris Waldon 11 (my git query, 2026-11-18). Bus factor is medium: very recent activity is shared (file drops macOS/Windows added 2026-11-11).
- Size: ~49.7K non-test LOC in total; `app` 13.7K, `gpu` 2.6K, `text` 2.0K, `widget` 4.4K, `layout` 1.3K (my wc of the shallow clone).
- IME: v0.10.0 added JS IME (May), Windows composition underline (Jun), v0.10.2 candidate-window fixes (Aug), v0.10.3 Linux X11+Wayland IME (Sep) ([news](https://gioui.org/news/2026-05), [2026-06](https://gioui.org/news/2026-06), [2026-08](https://gioui.org/news/2026-08)). `app/ime.go` and `wayland_text_input.c` exist in the tree.
- Using only `app` + `op` + `gpu` (+`text`): possible and clean (separate packages); GPU backends Metal, D3D11, Vulkan, OpenGL under `gpu/internal`. Per-glyph geometry via `text.Shaper` layout iteration (public info; not studied here).
- Weak spots for us: a11y (none found in 2026 changelogs), cgo on macOS/Linux (`app/os_darwin.m`), immediate-mode op model means layout caching and retained element state are ours to build.

### 2.2 Cogent Core + Cogent Code
- [cogentcore/core](https://github.com/cogentcore/core): v0.5.0 on 2026-10-24 ([release notes](https://github.com/cogentcore/core/releases)): web target now via GoScript (JS), ~4x faster download. 864 commits since 2026-05-18, 32 contributors but two people wrote 97% (kkoreilly 11,242, rcoreilly 4,798 of 16,448). 277K non-test LOC. Go 1.27, BSD-3.
- Text engine (verified by reading `text/`): `lines` package "manages multi-line **monospaced** text" as runes plus `rich` markup, protected by one mutex, with per-view wrapping ([text/lines/README.md](https://github.com/cogentcore/core/blob/main/text/lines/README.md)); `textcore` is 6.4K LOC, `lines` 6.0K LOC. Rendering path: `paint/renderers/{rasterx,svgrender,pdfrender,htmlcanvas}`, windowing through go-gl/glfw (cgo) and WebGPU via oliverbestmann/webgpu prebuilt libs (go.mod). No rope, no proportional-font editing model, no decorations API beyond highlighting and virtual "layers" (IME composition is shown as a virtual text layer, `textcore/ime.go`, copyright 2026).
- IME: new in 2026 (`system/driver/desktop/ime_darwin.m`, `ime_windows.c`, `ime_linux.go`). Young; I did not test.
- Cogent Code: [cogentcore/cogent](https://github.com/cogentcore/cogent), 240 stars, v0.2.0 (2026-10-25), "very stable and reasonably feature-complete" per the v0.5.0 notes. Quality of its text engine for our needs: adequate for a monospace code editor, structurally unsuited to a block-document/rich-text surface or to our own rope/display-map design. It is a framework to adopt wholesale or not at all (its widget/style system is Core-specific).

### 2.3 Unison (richardwilkes)
- [richardwilkes/unison](https://github.com/richardwilkes/unison): v0.124.0 on 2026-11-14; MPL-2.0 (file-level copyleft). Repo history is a single squashed commit (git log shows 1 commit) so activity can only be read from releases (30 releases) and the 191 commits GitHub reports.
- Big 2026 change (verified by reading AGENTS.md/README): **no cgo, no Skia, no bundled native libs**; uses purego, loads libX11/libGL at runtime; Go 1.27 required; own pure-Go Skia re-implementation [richardwilkes/canvas](https://github.com/richardwilkes/canvas) (created 2026-10-24, "tailored to my projects") with CPU rasterizer + OpenGL renderer, optional SIMD via `GOEXPERIMENT=simd`. On macOS it renders with OpenGL (`glcontext_darwin.go`), which Apple deprecated; CPU blit fallback exists (`cpurender_darwin.go`).
- Accessibility files for darwin/linux/windows plus a headless accessibility test sweep; IME only found in `internal/cocoa` (mac). Linux is X11-only.
- Fit: solid desktop widgets (docking, tables), proven by GCS. No editor-grade text component; text input is ordinary-field class. Single maintainer; MPL. Not a base for a custom editor, but a good reference for purego Cocoa/Win32/X11 plumbing and a11y.

### 2.4 go-gui, go-glyph, go-edit, go-term (go-gui-org)
- [go-gui-org/go-gui](https://github.com/go-gui-org/go-gui): created 2026-03-01, v0.97.0 on 2026-11-17, MIT, 1,205 commits in the last 6 months, mike-ward 1,650 of 1,892 total. ~204K non-test LOC in `gui/`. Hybrid immediate/retained, per-frame view function, layout (Fit/Fixed/Fill), render to Metal (ObjC via cgo on macOS), cgo-free OpenGL on Linux/Windows, WebGL/wasm, iOS/Android. 50+ widgets, virtualised lists, view transforms, a11y (macOS NSAccessibility, AT-SPI, Win), IME contract documented in `gui/backend/CLAUDE.md` and `docs/specs/ime-text-context.md`. Only downside for a macOS-first editor: Metal backend needs cgo ([README Installation](https://github.com/go-gui-org/go-gui#installation)).
- [go-glyph](https://github.com/go-gui-org/go-glyph) (text, same author, 21K LOC): go-text/HarfBuzz shaping on every OS, x/image/vector rasteriser, glyph atlas with sub-pixel bins, bidi, CJK breaks, colour emoji (CBDT/sbix, COLR v0), affine transforms, **hit testing, cursor geometry, selection rects, IME preedit state with transformed variants** (per README). This is the closest "text layer for an editor" in Go I found.
- [go-edit](https://github.com/go-gui-org/go-edit): 5 stars, created 2026-04-08, 12K LOC; per-line byte store buffer (not a rope), chroma highlighting, multi-cursor, folding, sticky scroll, diagnostics decorations API, IME preedit, undo coalescing, a11y role; npad demo needs the cgo backend (SDL2/Freetype per README). 32 MiB file-size limit stated.
- [go-term](https://github.com/go-gui-org/go-term) terminal widget (7 stars) and [go-kite](https://github.com/go-gui-org/go-kite) (Bluesky client, v0.3.0 2026-10-23) are the only real apps seen.
- Risks: bus factor 1, very high velocity (~7 commits/day) suggests heavy AI assistance (the repo ships `CLAUDE.md` and `llms.txt`); API still v0.x.

### 2.5 MyGo native `ui` (the biggest surprise)
- [egoist/mygo](https://github.com/egoist/mygo): created 2026-09-26, v0.10.0 on 2026-11-17, MIT, 6.5k stars. 638K Go LOC in the tree (incl. tests); `ui/` 119K non-test; commits: egoist 942, an AI account "claude" 92, 28 others. Go 1.27.3 required.
- Primary product is an Electron-like shell with an optional system webview; **native `ui` windows start no webview and an app of only native UI "needs no webview at all"** ([docs/architecture.md](https://github.com/egoist/mygo/blob/main/docs/architecture.md)). Still, the toolkit is entangled with the `mygo` App/Window API and shell, so adopting `ui` means adopting MyGo's runtime (webview code stays in the module even if unused). Owner's no-webview constraint holds only if we never create a web window; this needs a policy decision.
- Architecture facts (read): CGO_ENABLED=0 everywhere on desktop (purego + syscall); renderers Metal (`internal/gpu/metal`, 14.6K LOC), D3D11, OpenGL, CPU; text via CoreText / DirectWrite / Pango through purego (`internal/text`, 12.8K LOC, with caret stops, affinity, clusters, bidi), go-text as dependency; `internal/rope` 623 LOC plus `ui.TextBuffer` "balanced tree of bounded UTF-8 chunks" with length/version summaries; `TextInputClient` API lets a custom widget own its buffer/marked text and wire into platform IME ([docs/ui/text-input-client.md](https://github.com/egoist/mygo/blob/main/docs/ui/text-input-client.md)); transforms (pointer follows) ([docs/ui/transforms.md](https://github.com/egoist/mygo/blob/main/docs/ui/transforms.md)); `zoom.go`, `canvas.go`, `shader/`, a11y tree.
- `ui/editor` (19.9K LOC): [docs/ui/code-editor.md](https://github.com/egoist/mygo/blob/main/docs/ui/code-editor.md) lists multi-cursor, soft wrap, folding, find/replace, completions with snippets, hovers, diagnostics, inlay hints, LSP hooks, "ranges shown as something else", diff viewer, and "a file of a million lines scrolls and edits as one of ten" (**claimed**, I did not measure).
- I compiled `./examples/code-editor` with `CGO_ENABLED=0 go build` on this Mac (Go 1.27.3, darwin/arm64): 2.9 s warm, 17.6 MB binary, exit 0. Not launched, so rendering quality/IME/latency are unverified.
- Risks: age (7 weeks), AI-driven velocity (docs and code ~600K LOC in two months; quality/consistency unknown), single human maintainer, API churn (v0.2.12 to v0.10.0 within weeks per pkg.go.dev), scope creep (audio, updater, mobile, webview).

### 2.6 gogpu ecosystem (kolkov)
- [gogpu/wgpu](https://github.com/gogpu/wgpu) pure-Go WebGPU (Vulkan, Metal, DX12, GLES, software), v0.35.1 (11-17); [gogpu/gogpu](https://github.com/gogpu/gogpu) v0.54.1 windowing; [gogpu/gg](https://github.com/gogpu/gg) 2D with MSDF/glyph-mask text and an own font stack; [gogpu/naga](https://github.com/gogpu/naga) WGSL to SPIR-V/MSL/HLSL; [gogpu/ui](https://github.com/gogpu/ui) v0.1.55. All MIT; kolkov wrote 677/751 commits of wgpu, 361/428 of gogpu, 183/206 of ui. wgpu has 447 commits in 6 months.
- macOS windowing is pure Go (Cocoa through goffi Objective-C runtime, CAMetalLayer, text_input.go, IME controller) per [gogpu README](https://github.com/gogpu/gogpu#macos) and file listing. Darwin platform dir 7.9K LOC.
- The marketing is large (ROADMAP: "1.14M+ LOC across the ecosystem", "enterprise-grade") against a one-person team. The `editor` repo, which would be our entire problem, is an empty README with an ADR list "(internal)". gogpu/ui showcases 27 widgets/4 design systems, not editor primitives.
- Takeaway: a credible "own GPU stack in Go" prior art (Metal via pure-Go WebGPU), worth reading, risky to depend on.

### 2.7 Fyne, cimgui-go, miqt, GTK4 (brief)
- Fyne v2.8.2 (10-12-2026), healthy and popular, already ruled out (no glyph/hit-test API, no IME composition, no transforms).
- cimgui-go v1.6.1: immediate-mode ImGui, no shaping, IME/a11y weak: not for an editor.
- miqt ([mappu/miqt](https://github.com/mappu/miqt), MIT): Qt6 from Go, cgo, huge build/distribution cost, LGPL obligations. Would give production IME/a11y and `QTextDocument` but our "fully custom text engine" would be a custom QQuickItem/QWidget painter anyway, with Go-to-C++ call overhead on the hot path.
- gotk4: AGPL-3.0 (viral), Linux-first. No.

---

## 3. Lower layers (for building our own)

| Layer | Option | State on 2026-11-18 | Notes |
|---|---|---|---|
| FFI | [ebitengine/purego](https://github.com/ebitengine/purego) v0.11.3 | 4.1k stars, push 11-10, Apache-2.0 | Used by Unison, MyGo, go-gui (Linux/Win). dlopen + asm trampolines; callbacks supported (needed for ObjC method implementations/IME). Foundation of the cgo-free approach. |
| FFI | gogpu `goffi` | same author as gogpu | Alternative FFI incl. ObjC runtime; less proven. |
| Apple bindings | [tmc/apple](https://github.com/tmc/apple) | single author, 34 stars, 86 commits/6 mo, MIT; auto-generated cgo-free bindings (AppKit, Metal, CoreText, ...) | Could save weeks of hand-written ObjC glue, but a young dependency; DarwinKit is stale (2025-03). MyGo/Unison hand-roll their own `objc.go` (Unison `internal/cocoa` 9.5K LOC; MyGo `internal/darwin` 18K). |
| Windowing | Gio `app` | 13.7K LOC, cgo on mac/linux | Usable alone (separate package). |
| Windowing | [go-gl/glfw](https://github.com/go-gl/glfw) 3.4 | push 08-23, cgo | No IME preedit API exposed in GLFW 3.4; Cogent patches around it with its own drivers. Not suitable for an editor. |
| Windowing | [Zyko0/go-sdl3](https://github.com/Zyko0/go-sdl3) v0.1.3 (10-24), [JupiterRider/purego-sdl3](https://github.com/JupiterRider/purego-sdl3) (05-14) | cgo-free SDL3 bindings (need libSDL3 shipped) | SDL3 has text-input/IME APIs with candidate/marked text events; decent portability layer but adds a native lib to ship and a C-ish event model. veandco/go-sdl2 last push 2025-02. |
| Windowing | hand-rolled purego platform layer | MyGo, Unison, gogpu, go-gui (Win/Linux) all do this | Best control; most work (section 5). |
| GPU | Metal via purego | [MyGo internal/gpu/metal](https://github.com/egoist/mygo/tree/main/internal/gpu/metal) (14.6K LOC incl. shaders), [go-gui metal backend](https://github.com/go-gui-org/go-gui/tree/main/gui/backend/metal) (9.2K, ObjC cgo) | Direct Metal is the lowest-risk macOS path. |
| GPU | WebGPU bindings | [oliverbestmann/webgpu](https://github.com/oliverbestmann/webgpu) (Apache-2.0, push 11-13; used by Cogent Core v0.5.0 go.mod; prebuilt libs per OS), [cogentcore/webgpu](https://github.com/cogentcore/webgpu) (older fork, push 06-18), [go-webgpu/webgpu](https://github.com/go-webgpu/webgpu) v0.5.5 (08-02, kolkov), rajveermalviya/go-webgpu (**archived**, 2024-08) | wgpu-native needs shipping a per-OS binary blob; WGSL one shader language across OSes. Pure-Go [gogpu/wgpu](https://github.com/gogpu/wgpu) is the only no-blob option but single-maintainer. |
| GPU | Gio `gpu` + `op` | usable without widgets; Metal/D3D11/Vulkan/GL | Only 2.6K LOC of renderer API, which is small and well-tested; text and paths are drawn through its own pipelines. |
| 2D renderer | Skia | no maintained Go binding found (search 2026-11-18: only a 2020 repo). Unison replaced Skia with pure-Go [richardwilkes/canvas](https://github.com/richardwilkes/canvas) | |
| 2D renderer | Vello | no Go binding found; gogpu/gg advertises a Vello-style compute tier (claimed) | |
| 2D renderer | [tdewolff/canvas](https://github.com/tdewolff/canvas) | 1.8k stars, push 11-16, MIT | Vector output to SVG/PDF/raster; not a real-time GPU renderer. Good for export. |
| 2D renderer | x/image/vector | stdlib-adjacent CPU rasteriser, used by go-glyph | Fine for glyph masks and an atlas. |
| Shaping | [go-text/typesetting](https://github.com/go-text/typesetting) v0.3.x | push 11-10, 100 commits in 6 months, ~72K non-test LOC, Unlicense OR BSD-3, rule: always 3 maintainers (Fyne, Gio, independent) | HarfBuzz port (shaping, OpenType features, variable fonts), bidi, UAX#14 segmenter, font scanning/fallback, COLR/CBDT/sbix table parsing exists; does not do glyph rasterisation or hinting at the level of FreeType/CoreText (see unverified list). Still v0.x: breaking changes by minor bump. |
| Shaping | CoreText via purego | MyGo does this for macOS | Best fidelity (hinting-free macOS look, font fallback, emoji, vertical, system font features) but triples platform code (CoreText, DirectWrite, Pango). |
| Shaping | HarfBuzz C bindings | none checked; cgo | Not needed given go-text. |
| IME | per OS | mac: NSTextInputClient implemented via purego in MyGo/Unison/gogpu; Win: IMM32/TSF (gogpu has IMM32 per CHANGELOG, MyGo/go-gui have it); Linux: ibus (go-gui), Wayland text-input-v3 (Gio `wayland_text_input.c`), xkbcommon (gogpu) | Mac is the tractable one; see section 5.3. |
| A11y | AccessKit | [AccessKit/accesskit](https://github.com/AccessKit/accesskit) 1.5k stars, push 11-15; **no Go binding found**. GPUI itself depends on it (Cargo.toml in `gpui`, `gpui_macos` via `accesskit_macos`) | Candidate: accesskit-c + purego (not verified feasible). Others hand-roll NSAccessibility/UIA/AT-SPI (Unison, go-gui, MyGo). |
| Distribution | cgo vs pure Go | cgo-free: single-command cross-compile, no Xcode/Clang on CI mac for linux/win builds, faster builds (MyGo build 2.9 s), but purego has no static types for ObjC, callbacks cost, and ObjC runtime subclassing is hand-written. cgo: fewer FFI surprises, C debuggers, but need the toolchain per target and slower, awkward cross-compile. | go-gui and Gio need cgo on macOS; MyGo, Unison, gogpu do not. |

---

## 4. What GPUI actually is (architecture, from the source tree and docs)

Sources: [gpui README](https://github.com/zed-industries/zed/blob/main/crates/gpui/README.md), shallow sparse clone of zed main on 2026-11-18, [Zed blog on the Metal UI renderer](https://zed.dev/blog/videogame), [PR 46758 blade to wgpu](https://github.com/zed-industries/zed/pull/46758), [A Critique of GPUI](https://blog.zortax.de/posts/a-critique-of-gpui).

- **Three registers.** (1) State = `Entity<T>` owned by the App (like `Rc`, with `cx.notify()`); (2) Views = entities implementing `Render`, building a Tailwind-style declarative element tree each frame; (3) Elements = low-level `Element` trait (`request_layout` / `prepaint` / `paint`) for custom things such as Zed's editor, lists, canvases. Hybrid immediate/retained. Actions + keymaps map keystrokes to commands; async executor integrated with the platform loop; `#[gpui::test]` with simulated input.
- **Platform layer.** `gpui_platform` picks `gpui_macos` (10.3K LOC, AppKit + Metal + CoreText via font-kit), `gpui_windows` (13.4K, Win32 + DirectComposition + DX11 + DirectWrite; also HLSL shaders), `gpui_linux` (17.5K, X11 + Wayland + portals), and `gpui_wgpu` (6.3K, wgpu + WGSL shaders + cosmic-text for Linux; **Linux switched from Blade to wgpu in Feb 2026**, PR 46758). A software-render PR is open (63936).
- **Scene and renderer.** Elements emit primitives into a `Scene` (quads, shadows, underlines, monochrome and polychrome sprites, paths, surfaces; `scene.rs` 1.3K LOC); the platform renderer batches them by type and draws with a few SDF-style shaders, using atlases for glyphs/SVG. Text drawn as atlas glyph sprites (not paths). Fully GPU, with damage by frame, not by region.
- **Layout.** [taffy](https://github.com/DioxusLabs/taffy) (flexbox/grid) wrapped in `taffy.rs` (787 LOC), driven by the element tree; the **editor bypasses it**: per the critique and Zed practice the code editor is a custom Element that does its own layout/paint, since flex layout cannot model a 1M-line scrolling text surface (confirmed by the Critique: "Zed avoids this by implementing its text editor as a custom element").
- **Text system** (`text_system/` 6.6K LOC): font resolution/fallback, `LineLayout` cache keyed by text+font+runs, `LineWrapper`, glyph rasterisation per platform (CoreText on macOS, DirectWrite on Windows, cosmic-text/swash on Linux), shaping per platform (CoreText on mac). Text is therefore **not** portable code: three rasterisers.
- **Accessibility.** GPUI now integrates AccessKit (docs in `crates/gpui/src/_accessibility.rs`, `accesskit_macos/_windows/_unix` in platform crates).
- **Size and status.** `crates/gpui` 106.8K LOC including tests (`window.rs` 11.6K, `elements/` 16.2K, `app.rs` 4.6K, `platform.rs` 4.9K, `style.rs` 1.5K); with platform crates ~155K. Pre-1.0 with "breaking changes between versions" (README). One secondary source says Zed paused community-facing GPUI work in Feb 2026 (unverified; zortax blog and Runyte issue [#86](https://github.com/runyte/runyte/issues/86)). Known criticisms: coarse `notify` invalidation re-renders whole view trees, cost scales with tree size not change size ([critique](https://blog.zortax.de/posts/a-critique-of-gpui)).

---

## 5. What a minimal Go "GPUI" would take

LOC figures are **my estimates** informed by measured prior art in the same codebases I cloned (cited per row). "New Go LOC" excludes tests (add ~40-60%).

### 5.1 Option 1: on Gio's `app` + `op` + `gpu` + `text`

| Component | Reuse from Gio | New work | New LOC |
|---|---|---|---|
| Window/event loop, HiDPI, multi-window | `app` (13.7K) | fork to add what's missing (NSAccessibility hooks, richer NSTextInputClient queries, drag source, native menus) | 3-6K patches |
| Renderer | `gpu` + `op` (2.8K) | add LCD/sub-pixel glyph path, glyph atlas tuning, per-primitive damage, custom shader hooks | 2-4K (or accept Gio's look) |
| Text shaping/layout | `text` (2.0K) + go-text | own layout cache keyed per line, line-wrap, fallback policy, caret stops, bidi hit-testing (go-glyph is 21K, MyGo text 12.8K for comparison) | 5-8K |
| Element tree, retained state, focus/actions, layout | Gio `layout` (1.3K, immediate flex) | retained entity/element model with keyed state and invalidation (GPUI's `elements/` 16K, `window.rs` 11.6K as upper bound) | 6-10K |
| Editor engine (rope, selections, display map with folds/inlays/wrap, decorations, undo, virtualised painting) | none | all of it (MyGo `ui/editor` 19.9K LOC as a scale marker) | 12-20K |
| IME glue per OS | Gio `ime.go` | richer marked-text protocol | 1-2K |
| A11y bridge | none | semantic tree + AccessKit-c or native bridges | 3-5K per OS |
| **Total new** | ~35K reused | | **~30-50K + a Gio fork to maintain** |

Hardest: you inherit Gio's architecture decisions (immediate-mode ops, cgo on mac, its text rendering look) and must fork `app` for anything deep; upstream is thinly staffed. Fastest path to a visible prototype (weeks).

### 5.2 Option 2: raw window + Metal (then wgpu/D3D/Vulkan later) + go-text (or CoreText)

| Component | Prior art to crib (licence) | New LOC (macOS first) | Later per OS |
|---|---|---|---|
| Platform mac: purego ObjC runtime, NSApplication/NSWindow, NSView subclass with NSTextInputClient + NSAccessibility, CAMetalLayer + CVDisplayLink, events, menus, clipboard, drag/drop, cursors, appearance, fullscreen/tabs | gogpu darwin 7.9K, Unison cocoa 9.5K, MyGo darwin 18K, go-gui metal 9.2K (all MIT/MPL) | 8-12K | Win32+DX11/IMM32/UIA 8-12K; X11+Wayland+ibus+AT-SPI 10-15K |
| Renderer: Metal quad/SDF-rect/shadow/path/image/sprite batches, clip stack, glyph atlas (R8 mask, optional LCD), damage tracking, offscreen layers (for zoomable canvas) | MyGo metal 14.6K, go-gui, gogpu/gg tiers | 8-14K | WebGPU/wgpu or per-API backends 8-15K each |
| Text: go-text shaping + own rasteriser (x/image/vector atlas, or CoreText `CGContext` glyph masks for macOS fidelity), font fallback, caret/hit-test, bidi, cluster-safe selection, per-run style, inline objects | go-glyph 21K, MyGo text 12.8K | 6-10K | DirectWrite/Pango alternatives or one go-text path |
| Element tree, layout (flex/grid subset, or port taffy semantics; custom elements bypass it), retained entity model, focus, actions/keymap, hit-testing, hover/drag, scroll, animation | GPUI 30K+, go-gui 204K (oversized) | 8-14K | - |
| Editor engine (as in 5.1) | MyGo ui/editor 19.9K, Cogent lines+textcore 12.4K, go-edit 12K | 12-20K | - |
| Accessibility: semantic tree + AccessKit-c via purego or hand NSAccessibility | Unison accessibility_*.go, MyGo access*.go | 3-5K | 3-5K each |
| **Total (mac, to a usable editor core)** | | **~45-75K** | **+25-40K per additional OS** |

Zed total for comparison: ~155K LOC across gpui + platforms (includes tests; 3 OSes). A Go equivalent for mac-first minimal is therefore plausibly **35-55K production LOC** if the element/layout layer stays small and the editor bypasses it as Zed does; tests double that.

### 5.3 Hardest parts (both options)
1. **IME.** macOS `NSTextInputClient` needs the full protocol (`setMarkedText`, `markedRange`, `selectedRange`, `attributedSubstringForProposedRange`, `firstRectForCharacterRange`, `insertText:replacementRange:`, `doCommandBySelector`) and a **document-model-aware** text store; Option+key dead-key and press-and-hold accent picker behaviours bite (go-gui's `CLAUDE.md` documents issue #393 for exactly that; Unison/MyGo/gogpu have working examples to port). Windows (TSF/IMM32 composition window and candidate placement) and Linux (ibus + Wayland text-input-v3, two protocols) are each separate projects; Gio only got Linux IME in Sep 2026.
2. **Text rendering quality.** Subpixel positioning, no-hinting macOS look vs Windows ClearType, gamma/contrast, stem darkening, colour emoji (sbix on mac; COLR v1 on Windows/Linux needs a paint-graph renderer), variable fonts, font fallback tied to the OS (CoreText cascade lists vs go-text `fontscan`), ligature/cluster-aware caret. go-text ships shaping but leaves rasterisation to you.
3. **Hit-testing & selection correctness** in bidi, ligatures, wrapped lines, tabs, inline decorations/inlays/folds: that is the display-map design, not the framework.
4. **Renderer for big documents:** virtualised painting, damage rects, glyph-run caches, 120 Hz frame pacing (CVDisplayLink on mac), CPU-GC-free hot path in Go (allocation discipline matters more here than in Rust).
5. **Accessibility** for a custom-drawn text surface: macOS `NSAccessibilityTextArea` needs line/range/rect queries without exposing the whole file; AccessKit's text-run model fits but has no Go binding.
6. **HiDPI / multi-monitor / multi-window:** per-window `CAMetalLayer` scale changes and moving windows between displays with different scale; frame-pacing per display; all done in other stacks but fiddly.
7. **purego ObjC mechanics:** defining ObjC subclasses/callbacks from Go, thread discipline (UI on main thread, `runtime.LockOSThread`), crash surfaces without type safety (MyGo's and go-gui's docs both stress this).

### 5.4 What can be deferred
Windows/Linux backends and their IME/a11y; theming/design systems; widget zoo (use only a handful: button, list, tabs, splitter, menu); rich animation; GPU compute path rendering (use CPU glyph/path atlases at first); mobile; printing; the zoomable canvas (design the compositor with offscreen layers + transform stack from day one, build the surface later); block-document surface (it reuses the text engine's layout cache); LSP/tree-sitter integration (but plan the decoration API).

---

## 6. Ranked shortlist

| Rank | Foundation | Fit | Key trade-offs |
|---|---|---|---|
| **1** | **Own thin layer: purego platform + Metal first, go-text shaping (optionally CoreText), custom editor engine; borrow code patterns from MyGo/Unison/go-gui/gogpu** (Option 2) | Highest ceiling, no ceiling set by a toolkit's text model; matches the owner's openness; cgo-free; ends with transform stack, offscreen layers and a11y designed in | Most work (est. 45-75K LOC for mac-first, 9-15 person-months by my rough judgement for a strong dev; unmeasured); must own IME, a11y, rendering quality; Windows/Linux each +25-40K; licences of donor code need review (MIT mostly, Unison MPL). |
| **2** | **Gio `app`+`op`+`gpu`+`text` as base** (Option 1) | Quickest to first pixels; permissive licence; mature GPU/windowing, multi-window, mobile; active IME work; 49.7K LOC you can read | cgo on macOS and Linux; no a11y; immediate-mode core; text look not tuned for editor-grade (unverified); upstream throughput low and Elias-centric; any deep change means a fork; "owning the UI layer" later means rewriting away from it. Good as a de-risking prototype or as the rendering back end of option 1. |
| **3** | **Adopt MyGo `ui` (or go-gui + go-glyph + go-edit) and co-own it** | Already has an editor, rope-ish buffer, IME, a11y, transforms, wasm, builds cgo-free (MyGo) in 3 s; could reach a demo in days | Young (weeks to months), AI-heavy codebases of 200-640K LOC that we would have to audit; one maintainer each; MyGo drags the webview/updater/audio shell and its runtime; go-gui needs cgo on mac; API churn; we would be downstream of a rapidly moving target, yet MIT lets us vendor/fork. |

Also-rans: Cogent Core (monospace `lines` model, cgo/glfw, whole-framework adoption; superb momentum but wrong text model for block documents), Unison (pure Go and polished, but no editor text component, GL on mac, MPL, X11 only), gogpu (editor empty, one-person scale claims), Fyne (rejected earlier), Qt/GTK/ImGui (cgo/licence/model mismatch).

## 7. Recommendation

Go with **#1, but de-risk it with a two-week bake-off first**:
1. Spike A (own layer): purego + CAMetalLayer window, NSTextInputClient wired to a toy rope, go-text shaping, glyph atlas, 100K-line scroll at 120 Hz, IME composition (Japanese + Pinyin + press-and-hold) on a 2x display. Use gogpu `internal/platform/darwin`, Unison `internal/cocoa`, MyGo `internal/darwin` as reading material.
2. Spike B (measuring stick): run MyGo `examples/code-editor` and go-gui `npad` on this Mac, record latency, memory, 1M-line scroll, IME correctness, a11y tree in Accessibility Inspector; also build the same toy on Gio to compare quality and effort.
3. Decision gates: if A reaches parity on the checklist in <3 weeks, commit to #1; if text/IME costs blow past estimates, vendor MyGo `ui` or the go-gui trio (#3) and replace parts incrementally.
Design rule either way: our editor/text engine is a package with **no toolkit imports** (like Cogent's `lines` and go-glyph), so the surface can move between foundations, and expose semantic text-run data for a11y from day one.

---

## 8. Could not verify
- **Runtime behaviour of any candidate.** I compiled MyGo's code-editor example only; all rendering quality, IME correctness, latency and memory numbers are claims from READMEs/docs. A GUI launch + screenshot was denied by the sandbox.
- Gio: no 2026 a11y changelog found, but not exhaustively searched; text rendering quality/subpixel and exact glyph-hit-test API not read; Gio's changelogs came via search snippets of gioui.org/news.
- go-text: whether COLR v1 / sbix colour glyphs get *rendered* (tables parse; go-glyph claims COLR v0 + sbix/CBDT); macOS system-font coverage (Apple Color Emoji `.ttc`) in `fontscan`; hinting quality vs CoreText.
- MyGo: age and AI-generation make correctness claims (million-line editing, a11y, IME) unproven; how separable `ui` is from `mygo.App` (the module is one Go module with webview code; compiled with CGO_ENABLED=0 only).
- Unison Linux/Windows IME (my grep found only the cocoa one); Shirei internals; Cogent Core macOS text quality; GOUI ([golang-gui/goui](https://github.com/golang-gui/goui), 100 stars, created 2026-02) not studied beyond a search snippet claiming X11/GL/Pango dependencies on Linux.
- gogpu claims (LOC, widget counts, ClearType, Vello tier, a11y roles) are self-reported, inconsistent across sources (22/24/27 widgets, 3/4 design systems); gogpu/ui IME wiring into widgets not found (gogpu core has IME).
- AccessKit via purego/accesskit-c feasibility: no existing Go binding found, not prototyped.
- Whether Zed truly paused community-facing GPUI work (secondary source only), and the current gpui crates.io version.
- hoangvu12/gpui-go: what is in its embedded DLL and its provenance.
- Star counts/commit stats are GitHub API values on 2026-11-18; Gio numbers are for the github mirror, not sr.ht (the canonical repo).
- r/golang and Hacker News threads: my search returned none directly; community sentiment is not captured.

## Appendix: key URLs
- Gio: https://gioui.org/news , https://github.com/gioui/gio
- Cogent: https://github.com/cogentcore/core , https://github.com/cogentcore/cogent , https://github.com/cogentcore/core/releases
- Unison: https://github.com/richardwilkes/unison , https://github.com/richardwilkes/canvas
- go-gui: https://github.com/go-gui-org/go-gui , https://github.com/go-gui-org/go-glyph , https://github.com/go-gui-org/go-edit , https://github.com/go-gui-org/go-term
- MyGo: https://github.com/egoist/mygo (docs/ui/code-editor.md, text-input-client.md, transforms.md, docs/architecture.md)
- gogpu: https://github.com/gogpu , https://dev.to/kolkov/pure-go-gui-toolkit-2026-425k-loc-ecosystem-zero-cgo-webgpu-gogpuui-5aop
- go-text: https://github.com/go-text/typesetting
- purego: https://github.com/ebitengine/purego ; tmc/apple: https://github.com/tmc/apple
- GPUI: https://github.com/zed-industries/zed/tree/main/crates/gpui , https://zed.dev/blog/videogame , https://github.com/zed-industries/zed/pull/46758 , https://blog.zortax.de/posts/a-critique-of-gpui
- AccessKit: https://github.com/AccessKit/accesskit
- awesome-go GUI: https://awesome-go.com/gui/
