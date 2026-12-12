# testrig/vm: the Linux guest for real-window and risky tests

`scripts/vm up|down|status|sync|run CMD|destroy` gives one isolated Ubuntu 24.04 arm64
guest (4 CPUs, 8 GB) named `doctalk-testrig`. `scripts/check linux` syncs the tree in, runs `go test -short ./...`, builds `cmd/kgz`
and drives real windows under Xvfb + Mesa llvmpipe with xdotool (`smoke.sh`). Fresh image
build: about 6 min (5.6 min measured 2026-11-20).

- No host mounts, no host credentials. The tree goes in as a tar stream of tracked and
  untracked-not-ignored files (`.git` stays out), so nothing in the guest can write the Mac.
- Tests run as user `ubuntu` (Lima: your user); risky tests use passwordless `sudo`
  inside the guest. The container runs with `--cap-add ALL`: the VM is the boundary.
- One recipe for both runners: `provision.sh`. Changing it rebuilds the image
  (container) or re-provisions (Lima) on the next `up`.
- Parallel guests: `KAAGAZ_VM_NAME=doctalk-testrig-2 scripts/vm up`. Parallel windows in
  one guest: `smoke.sh N` puts each editor on its own display `:101..`.

## Embedded view: `embed.sh`, `scripts/check linux-embed`

`scripts/check linux-embed` builds `cmd/miniharness` (`-tags nowayland`) and runs
`miniharness -selftest` under three display setups, each with its own display, its own
`XDG_RUNTIME_DIR`/config/cache dirs and D-Bus session bus, stopped by recorded PID:

| config | display |
|---|---|
| `wm` | Xvfb `:121` + openbox (small, reparenting, EWMH: the window gets a frame and WM focus, as on a desktop) |
| `nowm` | Xvfb `:122` alone |
| `wayland` | headless sway 1.9 (wlroots, pixman, no GPU, no input devices) + XWayland; `DISPLAY` is XWayland's, `WAYLAND_DISPLAY` stays set, `FYNE_PLATFORM=x11` |

Any command, any subset (logs and `fail.png` per config under `-o`):

    scripts/vm run 'testrig/vm/embed.sh -c wayland -o /work/e "cd cmd/miniharness && go run . -selftest"'

Every config sets `GOFLAGS=-tags=nowayland`, so `go run` builds Gio X11-only.
Weston 13 headless was tried for `wayland` and dropped: its XWayland crashed on the first
XTEST pointer move (the headless seat has no pointer). Sway's screenshots use `grim`.

Result 2026-11-20 (spike, `stream-d@72c33ac`): `wm` and `nowm` 13/13 PASS; `wayland` 11/13:
click-to-focus and Gio focus tracking FAIL, X focus stays on GLFW's window. Likely wlroots'
X window manager resetting focus changes it did not make; real sway sessions would do the
same. GNOME/KDE (mutter, kwin) not covered.

## macOS guest: `scripts/macvm`

The Mac's own display exists only while Piyush is connected by screen sharing and locks
when he leaves, so AppKit tests that need a key window cannot run unattended there.
`scripts/macvm up|down|status|sync|run CMD|destroy` gives one macOS 26 guest
(`doctalk-macvm`, 4 CPUs, 8 GB) whose virtual display is always logged in and unlocked:

    scripts/macvm run 'cd cmd/miniharness && go build -o mh . && ./mh -selftest'
    scripts/macvm run 'go test -tags giosurface_display -count=1 -run "Display|Native" -v ./backend/giosurface'

`run` starts the guest if needed, syncs the tree, runs CMD as user `admin` in the
logged-in GUI (Aqua) session and returns CMD's exit code; it stops the guest again if it
started it (`KAAGAZ_MACVM_KEEP=1` keeps it up for a series). Stopped guest to first
command, sync included: about 30 s. Calls are serialised per guest (`lockf`).

- Runner: tart 2.42.0 (Apple Virtualization framework), the notarized release tarball
  from github.com/openai/tart linked as `~/.local/bin/tart`. Licence FSL-1.1-ALv2: free
  for internal use, education and research; not for offering it as a competing product;
  each release becomes Apache 2.0 after two years. No account.
- Image: `ghcr.io/cirruslabs/macos-tahoe-base` (built from Apple's IPSW; auto-login,
  tart guest agent, Homebrew, Xcode command line tools). 27 GB download, about 31 GB on
  disk in `~/.tart/vms/doctalk-macvm`; pinned by digest in the script. Every start
  (and the first pull) refuses unless the guest could grow to its full 50 GB and still
  leave the Mac 40 GB free. The pulled base is deleted from tart's cache after cloning,
  so only one image stays. Lock, PID and log: `~/.cache/doctalk-macvm/NAME/`; a `run`
  that started the guest stops it on any exit, Ctrl-C included.
- Provisioning (in the script, re-run when it changes): screen lock off, no sleep or
  screen saver, Go at the host's version from go.dev.
- Isolation: no shared folders, clipboard or audio; the tree goes in as a tar stream.
- The guest's GPU (Apple Paravirtual device) has Metal but no accelerated OpenGL, and
  GLFW asks only for accelerated formats, so Fyne windows panic ("NSGL: Failed to find a
  suitable pixel format"). `sync` therefore points every guest copy of a go.mod using
  go-gl/glfw v3.4 at a copy of the same version without `NSOpenGLPFAAccelerated` (Apple's
  software GL). Gio draws with Metal and needs nothing. `KAAGAZ_MACVM_GLFW_SHIM=0` skips it.

Result 2026-11-21 (`editor@715b91a`): synthesized input reaches the key window ("window
key true, first responder GioView"; no "screen locked" note). Selftest 32 PASS / 7 FAIL,
giosurface display 8 PASS / 3 FAIL, 3 of 3 runs.

Triage (branch `mactriage`, 2026-11-21): none of it was the guest. Selftest 40 PASS / 0 FAIL,
display 48 PASS / 0 FAIL (checks and tests), each twice.

- Product bug: AppKit's text input system answers a Cmd-Option chord with nothing, and Gio
  makes a Cmd key press only from that answer, so cmd-alt-C (the comment key) never reached
  the editor (M5; M6 had nothing to send). Fixed in `backend/giosurface/cmdchord_darwin.m`.
- Product bug: a click on the terminal then on the editor before the main loop read the
  first change (a busy loop: software GL makes it likely here) collapsed into no report, so
  the pane never claimed Fyne's focus ("zz2 quick click"). Fixed: `View.notePress`.
- Test: the four shortcut checks and "keys to the terminal" detect a probe by the editor
  going dirty, and M5's failure left it dirty: each probe now starts from a saved file.
- Test: "dialog: view hidden" waited 1 s for a report that takes ~1.4 s here: 3 s.
- Test (display): "backing change redraws" counted client paints, which a frame with the
  scale unchanged replays (R47.7); "window resigns and becomes key" faked the notification
  while AppKit still said key; "no leaks" and `ParentFreedWithoutClose` took AppKit keeping
  a shown window after close or drop (a plain window too) for ours (a control window is now
  the yardstick); `HostCodeGetsStandIn` failed by design (it now asserts the design).
- `TUINSWindow` is TextInputUI's, made when a text input client becomes active; it is not
  counted as ours.

`scripts/check full` runs both suites here when tart and the guest exist (section
`macos-guest` of CHECK.md in the private notes, when there is a checkout; logs in `~/.cache/doctalk-macvm/NAME/check-*.log`). A suite
that skips a test, runs none, or shows fewer PASS lines than its floor
(`KAAGAZ_MACOS_MIN_SELFTEST`, default 40; `KAAGAZ_MACOS_MIN_DISPLAY`, default 48) is NOT
RUN and fails `full` like a FAIL.

## Runner: Apple `container` (default), Lima kept as the alternative

Measured 2026-11-20, M-series, 24 GB, container 1.7.1 (Homebrew), Lima 2.2.0 (vz):

| | container | Lima |
|---|---|---|
| new guest to first command | 1.3 s | 37 s boot (+ 80 s provisioning, or 0.2 s clone of a provisioned guest) |
| stopped guest to first command | 0.6 s | 9.8 s |
| 10 new guests in parallel | 7.3 s | 22 s (clones) |
| host RSS per guest, 10 in parallel, one live editor each | 521 MB | 984 MB |
| tree sync (8 MB) | 0.18 s | 0.17 s |
| real windows, 10 parallel guests | 10/10 pass | 10/10 pass |
| guest kernel | 6.18, minimal: ext2/3/4, xfs, erofs, fuse; no vfat/btrfs, no modules | Ubuntu 6.8: vfat, btrfs, loadable modules |

Per editor inside a guest: `kgz` about 170 MB RSS plus Xvfb about 62 MB.

`KAAGAZ_VM_RUNNER=lima` switches everything to `lima.yaml` (plain mode: no mounts, no
port forwards). Use Lima when a test needs a filesystem the container kernel lacks
(vfat, btrfs), kernel modules, or a full systemd guest; otherwise the container is 15x
faster to start and half the memory. A container's root disk is not size-capped (it
is sparse; Lima's is 20 GB) and is lost on `destroy`; `down` keeps it for a warm start.

Known guest-specific results (2026-11-20): `review/changeset TestABASnapshotRefused`
fails in the Lima guest only (coarse ext4 timestamps: "the file's times did not move").
`wire TestImportRules` and `internal/display TestLogLinesGoThroughLogf` failed on the Mac
too at the time (they scanned `spikes/embed`, since tag-archived at `archive/spikes-embed-2026-11-27` and removed).
