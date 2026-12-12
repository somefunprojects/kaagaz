# Proposal: minimal CI for the public kaagaz repository

This is a text-only proposal for the smallest GitHub Actions CI that keeps the public repository green on Linux (X11) and macOS. No `.github/` directory is created here.

## 1. Smallest workflow that works

One workflow file (`.github/workflows/ci.yml`), triggered on `push` to `main` and on `pull_request`, with two jobs:

### Job 1: `linux` (`ubuntu-latest`)

1. Checkout (`actions/checkout@v4`).
2. Install Go `1.26.x` (`actions/setup-go@v5`, module + build caching enabled by default).
3. Install C/X11/OpenGL development headers required by `backend/giosurface`, `embed/fyne`, Gio, Fyne/GLFW, and `cmd/miniharness` tests:
   ```sh
   sudo apt-get update -q
   sudo apt-get install -y --no-install-recommends \
     pkg-config libx11-dev libxi-dev libxkbcommon-dev libxkbcommon-x11-dev \
     libx11-xcb-dev libxcursor-dev libxfixes-dev libxrandr-dev libxinerama-dev \
     libxxf86vm-dev libxtst-dev libegl-dev libgles-dev libgl-dev \
     libvulkan-dev libwayland-dev
   ```
   (`xvfb` is **not** required for `go test -short ./...`, which runs headless; add `xvfb xauth` only if a second optional step runs a real-window `kgz` or `miniharness -selftest` smoke check.)
4. Static and repo checks:
   - `gofmt -l` over all non-`testdata` Go files (fail if non-empty).
   - Merge-conflict marker grep (`git grep -nIE '^(<<<<<<< |=======$|>>>>>>> )' -- ':!**/testdata/**'`).
   - `scripts/rulings check` and `scripts/retired`.
   - `go run ./scripts/dropcheck` and `go run ./scripts/clockscan`.
5. For each of the five Go modules (`.`, `embed/fyne`, `cmd/miniharness`, `testrig/resizelag/host`, `view/mdstyle/oracle`):
   - `go vet -tags nowayland ./...`
   - `go test -short -tags nowayland -skip "<serial-list>" -timeout 10m ./...`
     (where `<serial-list>` is built from `scripts/check.serial` so shared-runner CPU jitter does not flake wall-clock budget tests).
6. Build both binaries (`go build -tags nowayland ./cmd/kgz` and `cd cmd/miniharness && go build -tags nowayland .`).

### Job 2: `macos` (`macos-latest`)

1. Checkout (`actions/checkout@v4`).
2. Install Go `1.26.x` (`actions/setup-go@v5`). Xcode Command Line Tools are preinstalled on `macos-latest`.
3. For each of the five Go modules:
   - `go vet ./...`
   - `go test -short -skip "<serial-list>" -timeout 10m ./...`
4. Build both binaries (`go build ./cmd/kgz` and `cd cmd/miniharness && go build .`).

Why keep `macos` in the smallest CI: `backend/giosurface/*_darwin.*`, `backend/giosurface/keyhook/keyhook_darwin.*`, `embed/fyne/native_darwin.*`, and `cmd/kgz/*_darwin_test.go` only compile and test on Darwin. A Linux-only workflow would let Objective-C/AppKit cgo breaks merge undetected.

## 2. Coverage vs. `scripts/check fast`

| `scripts/check fast` step | Covered in minimal CI? | Notes |
| --- | --- | --- |
| `go test -short ./...` across all 5 modules (layers A, B, C; incl. `TestOnlyThisPackageImportsGio`) | **Yes** (both Linux X11 and macOS) | Covers both platform cgo layers; `check fast` locally only runs on the host OS. |
| `go vet ./...` across all 5 modules | **Yes** | Runs on both OSes. |
| `gofmt -l` across all Go files | **Yes** | Runs on Linux job. |
| Merge-conflict marker scan | **Yes** | One `git grep` line. |
| `scripts/rulings check` | **Yes** | Keeps `notes/RULINGS-IN-FORCE.md` in sync. |
| `scripts/retired` | **Yes** | Guards against stale command/path names in standing docs. |
| `scripts/dropcheck` and `scripts/clockscan` | **Yes** | Pure Go tools; run in a few seconds. |
| Serial wall-clock tests (`scripts/check.serial`, 256 tests) | **No** (skipped in CI) | Shared GitHub runners have variable CPU steal; timing budgets flake even with `loadbudget`. Could be added later as a non-blocking job. |
| Private coordination checks (`scripts/nowcheck`, `scripts/nextrows`, `claim_test.sh`, `land_*_test.sh`, `bprobe_test.sh`) | **No** (not applicable) | Guard internal files (`notes/NOW.md`, `notes/NEXT.md`) and local landing scripts that do not belong in public CI. |
| Sharding (`ui`/`embed` × 6) and `notes/CHECK.md` recording | **No** (not needed) | Standard `go test` parallelism fits 2–4 core runners; CI does not commit `CHECK.md`. |
| `scripts/check full` (`-count=1`, soaks, fuzz/mutation, `-race`) | **No** | Too slow for per-PR CI (~25+ min); optional nightly/scheduled workflow later. |
| Layer D real-window suites (`scripts/check linux`, `linux-embed`, `macos-guest` AppKit display tests, `miniharness -selftest`) | **No** | Needs Xvfb + openbox + Mesa llvmpipe (Linux) or an unlocked GUI session (macOS); optional second Linux job with `xvfb-run` if desired later. |

## 3. Cost

- **Public GitHub repository:** `$0`. Standard GitHub-hosted `ubuntu-latest` and `macos-latest` runners are free and unlimited for public repositories (concurrency limits: 20 total concurrent jobs, 5 concurrent macOS jobs).
- **Wall-clock time per run (estimated):**
  - `linux`: ~20–30 s `apt-get` + ~3–6 min cached `go vet` / `go test -short` across 5 modules (~1–2 min more if optional `xvfb-run` window smoke is added later).
  - `macos`: ~3–5 min cached on Apple Silicon (`macos-latest`).
  - Jobs run in parallel, so total PR turnaround is ~5–7 min once caches are warm.
- **If ever run on a private repo:** macOS runners consume minutes at 10× the Linux multiplier (`$0.08/min` vs `$0.008/min` past the free quota), so a 5-minute macOS job equals 50 billed minutes. Not an issue once the repository is public.
- **Maintenance:** one ~70-line YAML file. Only needs edits when Go is bumped, a new `go.mod` module is added, or a Linux `#cgo pkg-config` dependency changes.
